// Package document holds the rules of uploaded documents. This file checks and
// keeps an uploaded file; the service and the HTTP handlers come next.
package document

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
)

// MaxFileSize is the largest file we accept: 10 MiB.
const MaxFileSize = 10 << 20

// pdfMagic is how every PDF file starts.
const pdfMagic = "%PDF-"

var (
	// ErrEmptyFile means the upload has no bytes.
	ErrEmptyFile = errors.New("document: the file is empty")

	// ErrNotPDF means the file does not start with the PDF header, whatever
	// its name or declared type says.
	ErrNotPDF = errors.New("document: the file is not a PDF")

	// ErrTooLarge means the file is bigger than the limit.
	ErrTooLarge = errors.New("document: the file is too large")
)

// Spooled is an uploaded file that passed the checks and now lives in a
// temporary file. Close must be called to delete that file.
type Spooled struct {
	// Size is the number of bytes in the file.
	Size int64

	// SHA256 is the 32-byte hash of the content.
	SHA256 []byte

	file *os.File
}

// Spool reads the upload from r into a temporary file, checking it on the way:
//
//   - it must not be empty and must start with "%PDF-" (the type is decided by
//     the content, never by the file name);
//   - it must have at most maxBytes (a bigger one is cut off, not read to the end);
//   - its size and SHA-256 are computed while it is written.
//
// Why a temporary file first: the storage needs the size before it starts, and
// we only know it after reading everything. It also means nothing invalid ever
// reaches the storage. dir is the folder for the temporary file; "" uses the
// system one. On any error nothing is left behind.
func Spool(r io.Reader, maxBytes int64, dir string) (*Spooled, error) {
	if maxBytes < int64(len(pdfMagic)) {
		return nil, fmt.Errorf("document: the limit %d is smaller than the PDF header", maxBytes)
	}

	// Look at the first bytes before writing anything.
	header := make([]byte, len(pdfMagic))
	n, err := io.ReadFull(r, header)
	if n == 0 && errors.Is(err, io.EOF) {
		return nil, ErrEmptyFile
	}
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("document: read the upload: %w", err)
	}
	if string(header[:n]) != pdfMagic {
		return nil, ErrNotPDF
	}

	tmp, err := os.CreateTemp(dir, "aktenlens-upload-*")
	if err != nil {
		return nil, fmt.Errorf("document: create the temporary file: %w", err)
	}

	hasher := sha256.New()
	out := io.MultiWriter(tmp, hasher)

	size, err := copyLimited(out, header, r, maxBytes)
	if err != nil {
		discard(tmp)

		return nil, err
	}

	return &Spooled{Size: size, SHA256: hasher.Sum(nil), file: tmp}, nil
}

// copyLimited writes the header and then the rest of r to out. It reads one
// byte more than the limit, only to know that the file is too large.
func copyLimited(out io.Writer, header []byte, r io.Reader, maxBytes int64) (int64, error) {
	if _, err := out.Write(header); err != nil {
		return 0, fmt.Errorf("document: write the temporary file: %w", err)
	}

	rest, err := io.Copy(out, io.LimitReader(r, maxBytes-int64(len(header))+1))
	if err != nil {
		return 0, fmt.Errorf("document: read the upload: %w", err)
	}

	size := int64(len(header)) + rest
	if size > maxBytes {
		return 0, ErrTooLarge
	}

	return size, nil
}

// Reader returns the content from the start. It can be called more than once.
func (s *Spooled) Reader() (io.Reader, error) {
	if _, err := s.file.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("document: rewind the temporary file: %w", err)
	}

	return s.file, nil
}

// Close deletes the temporary file.
func (s *Spooled) Close() error {
	return discardErr(s.file)
}

func discard(f *os.File) { _ = discardErr(f) }

// discardErr closes and removes a temporary file. Both steps always run.
func discardErr(f *os.File) error {
	name := f.Name()
	closeErr := f.Close()

	// The path is the name of a temporary file that this package created in a
	// folder we chose. The user only controls the content, never the path.
	if err := os.Remove(name); err != nil { //nolint:gosec // G703: see above
		return err
	}

	return closeErr
}
