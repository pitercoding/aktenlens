package extract

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSplitChunksSmall(t *testing.T) {
	tests := []struct {
		name          string
		in            string
		size, overlap int
		want          []string
	}{
		{"empty text has no chunks", "", 20, 5, nil},
		{"only whitespace has no chunks", " \n\n \t ", 20, 5, nil},
		{"short text is one chunk, trimmed", "  Hello GmbH \n", 20, 5, []string{"Hello GmbH"}},
		{
			"prefers the end of a paragraph",
			"Alpha beta gamma.\n\nDelta epsilon zeta eta theta.", 30, 0,
			[]string{"Alpha beta gamma.", "Delta epsilon zeta eta theta."},
		},
		{"then the end of a line", "alpha beta\ngamma delta epsilon", 20, 0, []string{"alpha beta", "gamma delta epsilon"}},
		{"then the end of a word", "alpha beta gamma delta", 14, 0, []string{"alpha beta", "gamma delta"}},
		{"a huge word is cut at the limit", "abcdefghij", 4, 1, []string{"abcd", "defg", "ghij"}},
		{"umlauts are never cut in half", "äöüäöüäöü", 4, 0, []string{"äöüä", "öüäö", "ü"}},
		{
			"the overlap starts on a word",
			"one two three four five", 14, 6,
			[]string{"one two three", "three four", "four five"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := splitChunks(tt.in, tt.size, tt.overlap, 100)

			if !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSplitChunksStopsAtTheLimit(t *testing.T) {
	got := splitChunks("abcdefghij", 4, 0, 2)

	if want := []string{"abcd", "efgh"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSplitChunksWithTheRealLimits(t *testing.T) {
	t.Run("no chunk is too big and no word is lost", func(t *testing.T) {
		var words []string
		for i := range 2000 {
			words = append(words, fmt.Sprintf("wörd%04d", i))
		}

		chunks := SplitChunks(strings.Join(words, " "))

		for _, c := range chunks {
			if n := utf8.RuneCountInString(c); n > ChunkSize {
				t.Fatalf("a chunk has %d characters", n)
			}
		}
		all := strings.Join(chunks, " ")
		for _, w := range words {
			if !strings.Contains(all, w) {
				t.Fatalf("the word %s is in no chunk", w)
			}
		}
	})

	t.Run("a huge document is limited", func(t *testing.T) {
		chunks := SplitChunks(strings.Repeat("word ", 100_000))

		if len(chunks) != MaxChunks {
			t.Fatalf("got %d chunks, want %d", len(chunks), MaxChunks)
		}
	})
}
