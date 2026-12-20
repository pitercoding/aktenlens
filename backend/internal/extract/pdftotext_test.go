package extract_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/pitercoding/aktenlens/backend/internal/extract"
)

// The extractors satisfy the interface.
var (
	_ extract.TextExtractor = (*extract.Pdftotext)(nil)
	_ extract.TextExtractor = (*extract.Fake)(nil)
)

// samplePDF returns a fictional PDF from the testdata folder at the repo root.
func samplePDF(t *testing.T, name string) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", name)) //nolint:gosec // G304: name is a literal written in this test file
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}

	return data
}

// newExtractor builds the real extractor. These tests need the pdftotext
// program. On a developer machine without it they are skipped; in CI (where
// the CI variable is set) a missing tool is a failure, so the tests can never
// be skipped by accident.
func newExtractor(t *testing.T, opts ...extract.Option) *extract.Pdftotext {
	t.Helper()

	// Every extraction in these tests uses its own temporary folder, and the
	// test checks at the end that nothing was left in it.
	tempDir := t.TempDir()
	opts = append([]extract.Option{extract.WithTempDir(tempDir)}, opts...)

	e, err := extract.NewPdftotext(opts...)
	if errors.Is(err, extract.ErrToolNotFound) {
		if os.Getenv("CI") != "" {
			t.Fatalf("pdftotext is required in CI: %v", err)
		}
		t.Skip("pdftotext is not installed")
	}
	if err != nil {
		t.Fatalf("new extractor: %v", err)
	}

	t.Cleanup(func() {
		entries, err := os.ReadDir(tempDir)
		if err != nil || len(entries) != 0 {
			t.Errorf("the temporary folder must be empty, found %d file(s) (err %v)", len(entries), err)
		}
	})

	return e
}

func extractFrom(e *extract.Pdftotext, data []byte) (string, error) {
	return e.Extract(context.Background(), bytes.NewReader(data))
}

func TestPdftotextExtractsText(t *testing.T) {
	e := newExtractor(t)

	text, err := extractFrom(e, samplePDF(t, "contract.pdf"))
	if err != nil {
		t.Fatalf("extract: %v", err)
	}

	// Umlauts prove that the text comes back as UTF-8.
	for _, want := range []string{"SERVICE AGREEMENT", "Müller Software GmbH", "München", "EUR 1.500,00", "Notice period: 60 days"} {
		if !strings.Contains(text, want) {
			t.Errorf("the text must contain %q, got:\n%s", want, text)
		}
	}
	if !utf8.ValidString(text) {
		t.Error("the text must be valid UTF-8")
	}
}

func TestPdftotextPageLimit(t *testing.T) {
	data := samplePDF(t, "two-pages.pdf")

	t.Run("reads every page by default", func(t *testing.T) {
		text, err := extractFrom(newExtractor(t), data)
		if err != nil {
			t.Fatalf("extract: %v", err)
		}
		if !strings.Contains(text, "alpha") || !strings.Contains(text, "omega") {
			t.Fatalf("expected both pages, got %q", text)
		}
	})

	t.Run("stops at the page limit", func(t *testing.T) {
		text, err := extractFrom(newExtractor(t, extract.WithMaxPages(1)), data)
		if err != nil {
			t.Fatalf("extract: %v", err)
		}
		if !strings.Contains(text, "alpha") || strings.Contains(text, "omega") {
			t.Fatalf("expected only the first page, got %q", text)
		}
	})
}

// A scanned PDF is only pictures. No text is a valid result, not an error.
func TestPdftotextBlankPDFGivesEmptyText(t *testing.T) {
	text, err := extractFrom(newExtractor(t), samplePDF(t, "blank.pdf"))

	if err != nil || text != "" {
		t.Fatalf("expected an empty text and no error, got %q (err %v)", text, err)
	}
}

// These files cannot be read, and trying again never helps. The error says so,
// so the worker can send the job straight to dead.
func TestPdftotextUnreadableFiles(t *testing.T) {
	tests := map[string][]byte{
		"a corrupt PDF":            nil, // filled below
		"a password-protected PDF": nil,
		"a file that is not a PDF": []byte("just some text, not a PDF at all"),
	}
	tests["a corrupt PDF"] = samplePDF(t, "corrupt.pdf")
	tests["a password-protected PDF"] = samplePDF(t, "encrypted.pdf")

	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := extractFrom(newExtractor(t), data)

			if !errors.Is(err, extract.ErrUnreadablePDF) {
				t.Fatalf("expected ErrUnreadablePDF, got %v", err)
			}
		})
	}
}

// A PDF can be made to produce far more text than it weighs. The output is cut
// at a limit, and the tool is stopped instead of being waited for.
func TestPdftotextOutputLimit(t *testing.T) {
	e := newExtractor(t, extract.WithMaxOutput(40))

	text, err := extractFrom(e, samplePDF(t, "contract.pdf"))
	if err != nil {
		t.Fatalf("a cut output is a result, not an error: %v", err)
	}
	if len(text) == 0 || len(text) > 40 || !strings.HasPrefix(text, "SERVICE AGREEMENT") {
		t.Fatalf("expected the first 40 bytes at most, got %q", text)
	}
}

func TestPdftotextInputLimit(t *testing.T) {
	e := newExtractor(t, extract.WithMaxInput(100))

	_, err := extractFrom(e, samplePDF(t, "contract.pdf")) // 988 bytes

	if !errors.Is(err, extract.ErrInputTooLarge) {
		t.Fatalf("expected ErrInputTooLarge, got %v", err)
	}
}

func TestPdftotextTimeout(t *testing.T) {
	e := newExtractor(t, extract.WithTimeout(time.Nanosecond))

	_, err := extractFrom(e, samplePDF(t, "contract.pdf"))

	if !errors.Is(err, extract.ErrTimeout) {
		t.Fatalf("expected ErrTimeout, got %v", err)
	}
}

// When the caller gives up (for example, the worker is shutting down), that is
// not our timeout, and the error must say so.
func TestPdftotextCallerCancel(t *testing.T) {
	e := newExtractor(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := e.Extract(ctx, bytes.NewReader(samplePDF(t, "contract.pdf")))

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if errors.Is(err, extract.ErrTimeout) {
		t.Fatal("a cancel is not a timeout")
	}
}

func TestNewPdftotextWithoutTheTool(t *testing.T) {
	_, err := extract.NewPdftotext(extract.WithBinary("this-tool-does-not-exist-aktenlens"))

	if !errors.Is(err, extract.ErrToolNotFound) {
		t.Fatalf("expected ErrToolNotFound, got %v", err)
	}
}

func TestFake(t *testing.T) {
	ctx := context.Background()

	t.Run("returns its text and counts the calls", func(t *testing.T) {
		f := &extract.Fake{Text: "hello"}

		text, err := f.Extract(ctx, strings.NewReader("%PDF-1.4"))

		if err != nil || text != "hello" || f.Calls() != 1 {
			t.Fatalf("got %q, err %v, calls %d", text, err, f.Calls())
		}
	})

	t.Run("returns its error", func(t *testing.T) {
		boom := errors.New("boom")
		f := &extract.Fake{Err: boom}

		_, err := f.Extract(ctx, strings.NewReader("%PDF-1.4"))

		if !errors.Is(err, boom) {
			t.Fatalf("expected the error, got %v", err)
		}
	})
}

// A PDF can make the tool use a lot of memory. Inside the API process (which
// shares 512 MB with the tool) that could kill everything, so the tool runs
// under a memory limit set with the prlimit program.
func TestPdftotextMemoryLimit(t *testing.T) {
	data := samplePDF(t, "contract.pdf")

	t.Run("a generous limit still extracts", func(t *testing.T) {
		e := newExtractor(t, extract.WithMemoryLimit(256<<20))

		text, err := extractFrom(e, data)
		if err != nil {
			t.Fatalf("extract: %v", err)
		}
		if !strings.Contains(text, "SERVICE AGREEMENT") {
			t.Fatalf("expected the text, got %q", text)
		}
	})

	// 1 MiB is too little even to start the tool. The error is an ordinary
	// one, so the job is tried again, not killed as if the PDF were bad.
	t.Run("a limit that is too small stops the tool with a plain error", func(t *testing.T) {
		e := newExtractor(t, extract.WithMemoryLimit(1<<20))

		_, err := extractFrom(e, data)

		if err == nil {
			t.Fatal("expected an error")
		}
		if errors.Is(err, extract.ErrUnreadablePDF) || errors.Is(err, extract.ErrTimeout) {
			t.Fatalf("a memory limit is neither a bad PDF nor a timeout, got %v", err)
		}
	})

	t.Run("a negative limit is refused", func(t *testing.T) {
		_, err := extract.NewPdftotext(extract.WithMemoryLimit(-1))

		if err == nil || errors.Is(err, extract.ErrToolNotFound) {
			t.Fatalf("expected a settings error, got %v", err)
		}
	})

	t.Run("without the prlimit program the constructor says so", func(t *testing.T) {
		_, err := extract.NewPdftotext(extract.WithMemoryLimit(1<<20), extract.WithPrlimit("no-such-limiter-aktenlens"))

		if !errors.Is(err, extract.ErrToolNotFound) {
			t.Fatalf("expected ErrToolNotFound, got %v", err)
		}
	})
}
