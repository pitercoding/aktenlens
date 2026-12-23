package extract

import (
	"strings"
	"unicode"
)

const (
	// ChunkSize is the most characters in one chunk. Small enough to be about one
	// subject, big enough to keep a whole clause together.
	ChunkSize = 1500
	// ChunkOverlap is how many characters a chunk repeats from the one before,
	// so a sentence cut at the edge is still whole in one of the two.
	ChunkOverlap = 200
	// MaxChunks limits the cost of one document (about 130,000 characters).
	// The rest of a longer document is not searchable.
	MaxChunks = 100
)

// SplitChunks cuts the text of a document into pieces for the search.
func SplitChunks(text string) []string {
	return splitChunks(text, ChunkSize, ChunkOverlap, MaxChunks)
}

// splitChunks has the limits as parameters, so tests can use tiny ones. overlap
// must be at most half of size: that guarantees that every turn moves forward.
func splitChunks(text string, size, overlap, maxChunks int) []string {
	// Runes, not bytes: a cut must never split a character such as "ü".
	runes := []rune(strings.TrimSpace(text))

	var chunks []string

	start := 0
	for start < len(runes) && len(chunks) < maxChunks {
		end := len(runes)
		if start+size < len(runes) {
			end = cutPoint(runes, start+size/2, start+size)
		}

		if chunk := strings.TrimSpace(string(runes[start:end])); chunk != "" {
			chunks = append(chunks, chunk)
		}
		if end == len(runes) {
			break
		}

		start = wordStart(runes, end-overlap, end)
	}

	return chunks
}

// cutPoint chooses where a chunk ends, after lowest and at most at limit. It
// prefers the end of a paragraph, then of a line, then of a word. With none of
// them (one huge word), it cuts at the limit.
func cutPoint(runes []rune, lowest, limit int) int {
	for i := limit; i > lowest; i-- {
		if runes[i-1] == '\n' && runes[i-2] == '\n' {
			return i
		}
	}
	for i := limit; i > lowest; i-- {
		if runes[i-1] == '\n' {
			return i
		}
	}
	for i := limit; i > lowest; i-- {
		if unicode.IsSpace(runes[i-1]) {
			return i
		}
	}

	return limit
}

// wordStart is the first beginning of a word from "from" on, so the overlap does
// not start in the middle of one. With none before end, it returns from.
func wordStart(runes []rune, from, end int) int {
	for i := from; i < end; i++ {
		if i == 0 || unicode.IsSpace(runes[i-1]) {
			return i
		}
	}

	return from
}
