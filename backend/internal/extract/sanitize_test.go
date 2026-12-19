package extract

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitize(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain text is unchanged", "Hello, Müller GmbH!", "Hello, Müller GmbH!"},
		{"empty stays empty", "", ""},
		{"NUL bytes are removed", "a\x00b", "ab"},
		{"control characters are removed", "a\x07b\x1bc", "abc"},
		{"C1 control characters are removed", "a\u0085b", "ab"},
		{"newline and tab are kept", "a\n\tb", "a\n\tb"},
		{"CRLF becomes LF", "a\r\nb", "a\nb"},
		{"a lone CR becomes LF", "a\rb", "a\nb"},
		{"a form feed becomes LF", "a\fb", "a\nb"},
		{"invalid UTF-8 is replaced", "a\xffb", "a\uFFFDb"},
		{"surrounding whitespace is trimmed", "  \n a \n ", "a"},
		{"only whitespace becomes empty", " \n\t ", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Sanitize(tt.in); got != tt.want {
				t.Fatalf("Sanitize(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSanitizeTruncates(t *testing.T) {
	t.Run("cuts at the character limit", func(t *testing.T) {
		got := Sanitize(strings.Repeat("a", MaxTextChars+10))

		if n := utf8.RuneCountInString(got); n != MaxTextChars {
			t.Fatalf("expected %d characters, got %d", MaxTextChars, n)
		}
	})

	// The limit counts characters, not bytes, and never cuts a character in half.
	t.Run("counts characters, not bytes", func(t *testing.T) {
		got := Sanitize(strings.Repeat("ü", MaxTextChars+5))

		if n := utf8.RuneCountInString(got); n != MaxTextChars {
			t.Fatalf("expected %d characters, got %d", MaxTextChars, n)
		}
		if !utf8.ValidString(got) {
			t.Fatal("the result must be valid UTF-8")
		}
	})

	t.Run("a text at the limit is kept whole", func(t *testing.T) {
		in := strings.Repeat("a", MaxTextChars)

		if got := Sanitize(in); got != in {
			t.Fatal("a text exactly at the limit must not change")
		}
	})
}
