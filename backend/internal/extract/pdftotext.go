package extract

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// Defaults of the limits. Each can be changed with an Option.
const (
	defaultBinary    = "pdftotext"
	defaultPrlimit   = "prlimit"
	defaultTimeout   = 30 * time.Second
	defaultMaxPages  = 200
	defaultMaxOutput = 4 * MaxTextChars // up to 4 bytes per character in UTF-8

	// How long to wait for the tool to stop after we kill it.
	killWaitDelay = 2 * time.Second
)

// Exit codes of pdftotext that mean "this file cannot be read":
// 1 = could not open the PDF (corrupt, wrong password), 3 = copying the text
// is not allowed by the file's permissions.
const (
	exitCannotOpen   = 1
	exitNotPermitted = 3
)

// Pdftotext extracts text with the pdftotext program (from Poppler).
type Pdftotext struct {
	binary    string // full path found by NewPdftotext
	timeout   time.Duration
	maxPages  int
	maxOutput int
	maxInput  int64
	tempDir   string

	// prlimit is the full path of the prlimit program, or "" when there is no
	// memory limit. memoryLimit is in bytes.
	prlimit     string
	memoryLimit int64
}

// Option customizes a Pdftotext.
type Option func(*settings)

type settings struct {
	binary      string
	timeout     time.Duration
	maxPages    int
	maxOutput   int
	maxInput    int64
	tempDir     string
	prlimit     string
	memoryLimit int64
}

// WithBinary sets the name or path of the program. Tests use it.
func WithBinary(name string) Option { return func(s *settings) { s.binary = name } }

// WithTimeout sets how long the program may run before it is stopped.
func WithTimeout(d time.Duration) Option { return func(s *settings) { s.timeout = d } }

// WithMaxPages sets how many pages are read. Pages after it are ignored.
func WithMaxPages(n int) Option { return func(s *settings) { s.maxPages = n } }

// WithMaxOutput sets how many bytes of text are read from the program. When
// the limit is reached the program is stopped and the text so far is used.
func WithMaxOutput(n int) Option { return func(s *settings) { s.maxOutput = n } }

// WithMaxInput sets the largest PDF, in bytes, that is accepted.
func WithMaxInput(n int64) Option { return func(s *settings) { s.maxInput = n } }

// WithTempDir sets the folder for the temporary copy of the PDF. The default
// is the system folder. Tests use it to check that nothing is left behind.
func WithTempDir(dir string) Option { return func(s *settings) { s.tempDir = dir } }

// WithMemoryLimit sets the most memory, in bytes, that the program may use for
// its data. 0 (the default) means no limit. The program then runs under the
// prlimit program (Linux), and one that needs more is stopped by the system.
// That stops a heavy PDF from using up the memory of the process around it.
func WithMemoryLimit(bytes int64) Option { return func(s *settings) { s.memoryLimit = bytes } }

// WithPrlimit sets the name or path of the prlimit program. Tests use it.
func WithPrlimit(name string) Option { return func(s *settings) { s.prlimit = name } }

// NewPdftotext looks for the program and builds the extractor. It returns
// ErrToolNotFound if the program is not installed, so a missing tool is
// noticed when the worker starts, not on the first document.
func NewPdftotext(opts ...Option) (*Pdftotext, error) {
	s := settings{
		binary:    defaultBinary,
		timeout:   defaultTimeout,
		maxPages:  defaultMaxPages,
		maxOutput: defaultMaxOutput,
		maxInput:  MaxInputBytes,
		prlimit:   defaultPrlimit,
	}
	for _, opt := range opts {
		opt(&s)
	}

	if s.timeout <= 0 || s.maxPages < 1 || s.maxOutput < 1 || s.maxInput < 1 {
		return nil, errors.New("extract: every limit must be greater than zero")
	}
	if s.memoryLimit < 0 {
		return nil, errors.New("extract: the memory limit cannot be negative")
	}

	path, err := exec.LookPath(s.binary)
	if err != nil {
		return nil, fmt.Errorf("%w: %q: %w", ErrToolNotFound, s.binary, err)
	}

	p := &Pdftotext{
		binary:      path,
		timeout:     s.timeout,
		maxPages:    s.maxPages,
		maxOutput:   s.maxOutput,
		maxInput:    s.maxInput,
		tempDir:     s.tempDir,
		memoryLimit: s.memoryLimit,
	}

	// The prlimit program is only needed when there is a limit to set.
	if s.memoryLimit > 0 {
		if p.prlimit, err = exec.LookPath(s.prlimit); err != nil {
			return nil, fmt.Errorf("%w: %q (needed for the memory limit): %w", ErrToolNotFound, s.prlimit, err)
		}
	}

	return p, nil
}

// Extract reads the PDF from r and returns its cleaned text.
//
// The program needs a file, so the PDF is first copied to a temporary file
// (at most the input limit), which is always removed at the end. The program
// then runs with:
//
//   - no shell: the arguments go straight to the program, so a file name or
//     content can never be read as a command;
//   - a time limit, and a limit on how much output it may produce;
//   - an environment with no secrets (see childEnv).
func (p *Pdftotext) Extract(ctx context.Context, r io.Reader) (string, error) {
	path, cleanup, err := p.spool(r)
	if err != nil {
		return "", err
	}
	defer cleanup()

	// runCtx ends by timeout, by the caller giving up, or by stop() when the
	// output is too big.
	runCtx, cancelTimeout := context.WithTimeout(ctx, p.timeout)
	defer cancelTimeout()

	runCtx, stop := context.WithCancel(runCtx)
	defer stop()

	out := &limitedBuffer{limit: p.maxOutput, stop: stop}

	// The only variable argument is the path of the temporary file that we
	// created ourselves. The numbers come from our own settings.
	args := []string{
		"-q",            // no messages: they could echo the content
		"-enc", "UTF-8", // always UTF-8, whatever the machine's language is
		"-nopgbrk",                     // no page-break characters between pages
		"-l", strconv.Itoa(p.maxPages), // last page to read
		path,
		"-", // write the text to the standard output
	}

	name := p.binary
	if p.prlimit != "" {
		// "prlimit --data=N -- pdftotext ..." sets the limit and then runs the
		// tool in its place. A tool that needs more memory is stopped by the
		// system, and the error is an ordinary one: the job is tried again.
		args = append([]string{"--data=" + strconv.FormatInt(p.memoryLimit, 10), "--", p.binary}, args...)
		name = p.prlimit
	}

	cmd := exec.CommandContext(runCtx, name, args...) //nolint:gosec // G204: see above, there is no shell and no user input in the arguments
	cmd.Env = childEnv()
	cmd.Stdout = out
	cmd.WaitDelay = killWaitDelay // do not wait forever for a stuck program

	runErr := cmd.Run()

	switch {
	case out.full:
		// We stopped the program ourselves because the text was too big. The
		// beginning is kept; the "killed" error is expected.
	case ctx.Err() != nil:
		return "", fmt.Errorf("extract: %w", ctx.Err())
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		return "", ErrTimeout
	case runErr != nil:
		return "", classify(runErr)
	}

	return Sanitize(out.buf.String()), nil
}

// spool copies the PDF into a temporary file and returns its absolute path and
// a function that removes it. It refuses a PDF above the input limit.
func (p *Pdftotext) spool(r io.Reader) (path string, cleanup func(), err error) {
	f, err := os.CreateTemp(p.tempDir, "aktenlens-extract-*.pdf")
	if err != nil {
		return "", nil, fmt.Errorf("extract: create the temporary file: %w", err)
	}

	cleanup = func() {
		_ = f.Close()
		// The name was made by CreateTemp in a folder we chose. The user
		// controls the content of the file, never its path.
		_ = os.Remove(f.Name()) //nolint:gosec // G703: see above
	}

	// One byte more than the limit, only to know the file is too large.
	n, err := io.Copy(f, io.LimitReader(r, p.maxInput+1))
	if err != nil {
		cleanup()

		return "", nil, fmt.Errorf("extract: copy the PDF: %w", err)
	}
	if n > p.maxInput {
		cleanup()

		return "", nil, ErrInputTooLarge
	}
	if err := f.Close(); err != nil {
		cleanup()

		return "", nil, fmt.Errorf("extract: write the temporary file: %w", err)
	}

	// An absolute path never starts with "-", so the program cannot read it
	// as an option.
	abs, err := filepath.Abs(f.Name())
	if err != nil {
		cleanup()

		return "", nil, fmt.Errorf("extract: resolve the temporary file: %w", err)
	}

	return abs, cleanup, nil
}

// classify turns the error of the program into one of ours.
func classify(err error) error {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		switch exitErr.ExitCode() {
		case exitCannotOpen, exitNotPermitted:
			return ErrUnreadablePDF
		default:
			return fmt.Errorf("extract: pdftotext failed with exit code %d", exitErr.ExitCode())
		}
	}

	return fmt.Errorf("extract: run pdftotext: %w", err)
}

// childEnv is the environment of the program: only what it needs to run, and
// none of our secrets (DATABASE_URL, R2 keys...). A program that reads files
// from strangers must not be able to find them.
func childEnv() []string {
	var env []string

	for _, key := range []string{"PATH", "SYSTEMROOT", "TMPDIR", "TEMP", "TMP"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}

	return env
}

// limitedBuffer keeps at most limit bytes. When more arrives, it keeps what
// fits, calls stop (to kill the program) and drops the rest.
type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
	full  bool
	stop  func()
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.full {
		return len(p), nil
	}

	if room := b.limit - b.buf.Len(); len(p) > room {
		b.buf.Write(p[:room])
		b.full = true
		b.stop()

		return len(p), nil
	}

	return b.buf.Write(p)
}
