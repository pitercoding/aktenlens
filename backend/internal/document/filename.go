package document

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// maxFilenameLength is in characters, like the CHECK on documents.filename.
	maxFilenameLength = 255

	defaultFilename = "document.pdf"
	pdfExtension    = ".pdf"
)

// SanitizeFilename turns the name sent by the client into a name that is safe
// to store and show.
//
// The name is only a label. It never becomes part of a file path (the storage
// key is built from two UUIDs), but it is stored, shown and later used in a
// download header, so it is cleaned anyway:
//
//   - only the last part of a path is kept (browsers may send "C:\dir\a.pdf");
//   - control characters and invisible "format" characters are removed. That
//     includes the text direction marks used to make "invoice.exe" look like
//     a PDF;
//   - a name that ends up empty becomes "document.pdf";
//   - it always ends with ".pdf", because every stored document is a PDF;
//   - it is at most 255 characters (not bytes), keeping the ".pdf" at the end.
func SanitizeFilename(name string) string {
	// Browsers differ on the separator, and a Linux server only splits on "/".
	name = strings.ReplaceAll(name, `\`, "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}

	name = strings.Map(func(r rune) rune {
		// Cc: control characters. Cf: invisible format characters (zero width
		// spaces, left-to-right and right-to-left marks and overrides).
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) {
			return -1
		}

		return r
	}, name)

	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return defaultFilename
	}

	if !strings.HasSuffix(strings.ToLower(name), pdfExtension) {
		name += pdfExtension
	}

	return truncate(name)
}

// truncate shortens name to maxFilenameLength characters, cutting the part
// before the extension so the name still ends with ".pdf".
func truncate(name string) string {
	if utf8.RuneCountInString(name) <= maxFilenameLength {
		return name
	}

	stem := []rune(name[:len(name)-len(pdfExtension)])

	return string(stem[:maxFilenameLength-len(pdfExtension)]) + name[len(name)-len(pdfExtension):]
}
