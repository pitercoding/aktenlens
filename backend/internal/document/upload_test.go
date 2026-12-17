package document_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/pitercoding/aktenlens/backend/internal/document"
)

// pdfBytes is the start of a real PDF file.
const pdfBytes = "%PDF-1.4\n1 0 obj\n<< >>\nendobj\n%%EOF\n"

// requireEmpty fails if the temporary folder still has files in it.
func requireEmpty(t *testing.T, dir string) {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no temporary files left, found %d", len(entries))
	}
}

func TestSpool(t *testing.T) {
	const limit = 100

	t.Run("a PDF is kept with its size and SHA-256", func(t *testing.T) {
		dir := t.TempDir()

		spooled, err := document.Spool(strings.NewReader(pdfBytes), limit, dir)
		if err != nil {
			t.Fatalf("spool: %v", err)
		}
		defer func() { _ = spooled.Close() }()

		if spooled.Size != int64(len(pdfBytes)) {
			t.Fatalf("expected size %d, got %d", len(pdfBytes), spooled.Size)
		}

		want := sha256.Sum256([]byte(pdfBytes))
		if !bytes.Equal(spooled.SHA256, want[:]) {
			t.Fatalf("expected SHA-256 %x, got %x", want, spooled.SHA256)
		}

		// The content can be read back, and more than once.
		for range 2 {
			r, err := spooled.Reader()
			if err != nil {
				t.Fatalf("reader: %v", err)
			}
			got, err := io.ReadAll(r)
			if err != nil || string(got) != pdfBytes {
				t.Fatalf("expected the same bytes, got %q (err %v)", got, err)
			}
		}
	})

	t.Run("closing removes the temporary file", func(t *testing.T) {
		dir := t.TempDir()

		spooled, err := document.Spool(strings.NewReader(pdfBytes), limit, dir)
		if err != nil {
			t.Fatalf("spool: %v", err)
		}
		if err := spooled.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}

		requireEmpty(t, dir)
	})

	t.Run("a file exactly at the limit is accepted", func(t *testing.T) {
		dir := t.TempDir()
		data := "%PDF-" + strings.Repeat("x", limit-5)

		spooled, err := document.Spool(strings.NewReader(data), limit, dir)
		if err != nil {
			t.Fatalf("a file of exactly %d bytes must be accepted: %v", limit, err)
		}
		defer func() { _ = spooled.Close() }()

		if spooled.Size != limit {
			t.Fatalf("expected size %d, got %d", limit, spooled.Size)
		}
	})

	// A "PDF" that is only its header is still accepted: we check what the file
	// says it is, not whether it can be opened. The worker does the real parsing.
	t.Run("only the PDF header is accepted", func(t *testing.T) {
		spooled, err := document.Spool(strings.NewReader("%PDF-"), limit, t.TempDir())
		if err != nil {
			t.Fatalf("spool: %v", err)
		}
		_ = spooled.Close()
	})

	failures := []struct {
		name string
		data string
		want error
	}{
		{"an empty file", "", document.ErrEmptyFile},
		{"a text file", "hello world, I am not a PDF", document.ErrNotPDF},
		{"a file shorter than the PDF header", "%PDF", document.ErrNotPDF},
		{"a PDF header that does not start the file", " %PDF-1.4", document.ErrNotPDF},
		{"a PDF header in lower case", "%pdf-1.4", document.ErrNotPDF},
		{"a ZIP file", "PK\x03\x04 rest of a zip", document.ErrNotPDF},
		{"a file one byte over the limit", "%PDF-" + strings.Repeat("x", limit-4), document.ErrTooLarge},
		{"a file far over the limit", "%PDF-" + strings.Repeat("x", 10*limit), document.ErrTooLarge},
	}
	for _, tc := range failures {
		t.Run("refuses "+tc.name+" and leaves nothing behind", func(t *testing.T) {
			dir := t.TempDir()

			spooled, err := document.Spool(strings.NewReader(tc.data), limit, dir)

			if !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
			if spooled != nil {
				t.Fatal("no result is expected on error")
			}
			requireEmpty(t, dir)
		})
	}

	t.Run("a read error in the middle fails and leaves nothing behind", func(t *testing.T) {
		dir := t.TempDir()
		boom := errors.New("connection reset")
		r := io.MultiReader(strings.NewReader("%PDF-1.4 start"), iotest.ErrReader(boom))

		_, err := document.Spool(r, limit, dir)

		if !errors.Is(err, boom) {
			t.Fatalf("expected the read error, got %v", err)
		}
		requireEmpty(t, dir)
	})

	t.Run("an invalid limit is a programming error", func(t *testing.T) {
		if _, err := document.Spool(strings.NewReader(pdfBytes), 3, t.TempDir()); err == nil {
			t.Fatal("expected an error for a limit smaller than the PDF header")
		}
	})
}
