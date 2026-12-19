// Package extract turns a PDF into plain text.
//
// Every PDF is untrusted: anyone can upload a file made to break the program
// that reads it. So the real extractor (Pdftotext) runs an external tool with
// a time limit, a size limit, no shell and no secrets, and the text it returns
// is cleaned (Sanitize) before anyone uses it.
package extract

import (
	"context"
	"errors"
	"io"
	"sync"
)

const (
	// MaxTextChars is the largest text we keep, in characters. It matches the
	// CHECK on document_texts.content (migration 00006).
	MaxTextChars = 1 << 20

	// MaxInputBytes is the largest PDF the extractor reads. It is the same as
	// the upload limit (10 MiB), checked again here because this package does
	// not trust its caller.
	MaxInputBytes = 10 << 20
)

var (
	// ErrUnreadablePDF means the file cannot be read as a PDF: it is corrupt,
	// protected by a password, or not a PDF at all. Trying again never helps,
	// so the worker treats it as a permanent failure.
	ErrUnreadablePDF = errors.New("extract: the PDF cannot be read")

	// ErrTimeout means the tool took too long and was stopped.
	ErrTimeout = errors.New("extract: the extraction took too long")

	// ErrInputTooLarge means the file is bigger than the input limit.
	ErrInputTooLarge = errors.New("extract: the file is too large")

	// ErrToolNotFound means the pdftotext program is not installed.
	ErrToolNotFound = errors.New("extract: pdftotext was not found")
)

// TextExtractor reads a PDF and returns its text. The text is already cleaned
// (see Sanitize). An empty text and no error means "a PDF without text", such
// as a scan: that is a result, not a failure.
//
// It is an interface so the worker can be tested with a Fake instead of
// running a real program.
type TextExtractor interface {
	Extract(ctx context.Context, pdf io.Reader) (string, error)
}

// Fake is a TextExtractor for tests: it returns the Text and Err it was given,
// and counts the calls. It is safe to use from several goroutines.
type Fake struct {
	Text string
	Err  error

	mu    sync.Mutex
	calls int
	input []byte
}

// Extract reads the whole PDF (like a real extractor would), remembers it, then
// returns the configured answer.
func (f *Fake) Extract(_ context.Context, pdf io.Reader) (string, error) {
	data, _ := io.ReadAll(pdf)

	f.mu.Lock()
	f.calls++
	f.input = data
	f.mu.Unlock()

	return f.Text, f.Err
}

// Calls is how many times Extract was called.
func (f *Fake) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.calls
}

// Input is the PDF that the last call read.
func (f *Fake) Input() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.input
}
