package extract

import (
	"strings"
	"unicode"
)

// lineBreaks turns every kind of line break into a plain "\n".
var lineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\f", "\n")

// Sanitize cleans text that came out of an untrusted file:
//
//   - invalid UTF-8 is replaced (a database text column refuses it);
//   - line breaks become "\n";
//   - control characters are removed, except "\n" and "\t" (this includes the
//     NUL byte, which PostgreSQL cannot store, and escape codes that could mess
//     up a terminal or a log);
//   - the text is cut at MaxTextChars characters, never in the middle of one;
//   - spaces at the start and at the end are trimmed.
//
// The text is only ever stored and read. It is never executed or used to build
// a command or a query.
func Sanitize(text string) string {
	text = strings.ToValidUTF8(text, "\uFFFD")
	text = lineBreaks.Replace(text)

	var b strings.Builder

	kept := 0

	for _, r := range text {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			continue
		}
		if kept == MaxTextChars {
			break
		}

		b.WriteRune(r)

		kept++
	}

	return strings.TrimSpace(b.String())
}
