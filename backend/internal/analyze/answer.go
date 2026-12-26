package analyze

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// This file answers a question from excerpts of documents (RAG: retrieval
// augmented generation). The excerpts are found by the search; the model only
// reads them. It never sees the database, and what it answers is only shown.

// Limits of a question and of its answer.
const (
	MaxQuestionChars = 500
	// MaxExcerpts is how many pieces of documents go with one question. More
	// pieces cost more and add noise.
	MaxExcerpts    = 8
	MaxAnswerChars = 4000
)

// Answer is what the model said, after the checks.
type Answer struct {
	// Answered is false when the excerpts do not hold the answer. Then Text and
	// Sources are empty.
	Answered bool
	Text     string
	// Sources are the numbers (from 1) of the excerpts the answer comes from.
	Sources []int
}

// AnswerOutput is everything one call gives back.
type AnswerOutput struct {
	Answer Answer
	Usage  Usage
	// Model is the model that answered.
	Model string
}

// Answerer answers a question using only the excerpts. Like Extractor, it is an
// interface so that tests never call a real provider.
type Answerer interface {
	Answer(ctx context.Context, question string, excerpts []string) (AnswerOutput, error)
}

var answerFields = []string{"answered", "answer", "sources"}

// ParseAnswer checks the answer of the model. excerpts is how many were sent.
// An answer that points at no real excerpt may be invented, so it counts as
// "not answered". Every error wraps ErrInvalidResult.
func ParseAnswer(raw []byte, excerpts int) (Answer, error) {
	var parsed struct {
		Answered bool   `json:"answered"`
		Answer   string `json:"answer"`
		Sources  []int  `json:"sources"`
	}
	if err := decodeExact(raw, answerFields, &parsed); err != nil {
		return Answer{}, err
	}
	if parsed.Sources == nil {
		return Answer{}, invalid("the sources must be a list")
	}
	if !parsed.Answered {
		return Answer{}, nil
	}

	var sources []int
	for _, n := range parsed.Sources {
		if n >= 1 && n <= excerpts && !slices.Contains(sources, n) {
			sources = append(sources, n)
		}
	}
	if len(sources) == 0 {
		return Answer{}, nil
	}

	text := strings.TrimSpace(parsed.Answer)
	if text == "" || utf8.RuneCountInString(text) > MaxAnswerChars {
		return Answer{}, invalid("the answer is empty or too long")
	}
	if strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
		return Answer{}, invalid("the answer has a control character")
	}

	return Answer{Answered: true, Text: text, Sources: sources}, nil
}

// checkAnswerInput refuses a call that should never be made.
func checkAnswerInput(question string, excerpts []string) error {
	if strings.TrimSpace(question) == "" || utf8.RuneCountInString(question) > MaxQuestionChars {
		return fmt.Errorf("%w: the question is empty or too long", ErrRejected)
	}
	if len(excerpts) == 0 || len(excerpts) > MaxExcerpts {
		return fmt.Errorf("%w: from 1 to %d excerpts per question", ErrRejected, MaxExcerpts)
	}

	return nil
}
