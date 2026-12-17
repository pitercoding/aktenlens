package document_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/pitercoding/aktenlens/backend/internal/document"
)

func TestSanitizeFilename(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"a normal name is kept", "contract.pdf", "contract.pdf"},
		{"letters from other languages are kept", "Arbeitsvertrag_Müller.pdf", "Arbeitsvertrag_Müller.pdf"},
		{"non latin letters are kept", "日本語.pdf", "日本語.pdf"},
		{"the extension is checked ignoring case", "REPORT.PDF", "REPORT.PDF"},
		{"surrounding spaces are removed", "  report.pdf  ", "report.pdf"},

		// Browsers may send a whole path. Only the last part is a file name.
		{"a unix path keeps only the name", "dir/sub/file.pdf", "file.pdf"},
		{"a windows path keeps only the name", `C:\Users\me\file.pdf`, "file.pdf"},
		{"path traversal keeps only the name", "../../etc/passwd", "passwd.pdf"},
		{"mixed separators", `..\..\dir/file.pdf`, "file.pdf"},

		// Characters that hide or fake things.
		{"control characters are removed", "a\x00b\nc\td.pdf", "abcd.pdf"},
		{"an invisible text direction mark is removed", "invoice\u202Efdp.exe", "invoicefdp.exe.pdf"},
		{"a zero width space is removed", "con\u200Btract.pdf", "contract.pdf"},

		// Nothing usable left.
		{"empty", "", "document.pdf"},
		{"only spaces", "   ", "document.pdf"},
		{"only control characters", "\x00\x01\x02", "document.pdf"},
		{"a single dot", ".", "document.pdf"},
		{"two dots", "..", "document.pdf"},
		{"only a path", "some/dir/", "document.pdf"},

		// Every stored document is a PDF, so the name ends with .pdf.
		{"a missing extension is added", "contract", "contract.pdf"},
		{"another extension is kept and .pdf is added", "contract.docx", "contract.docx.pdf"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := document.SanitizeFilename(tc.in); got != tc.want {
				t.Fatalf("SanitizeFilename(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// The database accepts 1 to 255 characters (not bytes), and the name must still
// end with .pdf after being shortened.
func TestSanitizeFilenameLength(t *testing.T) {
	t.Run("a long name is shortened to 255 characters and keeps .pdf", func(t *testing.T) {
		got := document.SanitizeFilename(strings.Repeat("a", 300) + ".pdf")

		if utf8.RuneCountInString(got) != 255 || !strings.HasSuffix(got, ".pdf") {
			t.Fatalf("expected 255 characters ending in .pdf, got %d: %q", utf8.RuneCountInString(got), got)
		}
	})

	t.Run("characters are counted, not bytes", func(t *testing.T) {
		got := document.SanitizeFilename(strings.Repeat("ü", 300) + ".pdf")

		if utf8.RuneCountInString(got) != 255 || !strings.HasSuffix(got, ".pdf") || !utf8.ValidString(got) {
			t.Fatalf("expected 255 valid characters ending in .pdf, got %d", utf8.RuneCountInString(got))
		}
	})

	t.Run("a name that is exactly 255 characters is kept", func(t *testing.T) {
		in := strings.Repeat("a", 251) + ".pdf"

		if got := document.SanitizeFilename(in); got != in {
			t.Fatalf("a name of exactly 255 characters must not change, got %d characters", utf8.RuneCountInString(got))
		}
	})
}
