package analyze

import (
	"context"
	"slices"
	"sync"
)

// FakeAnswerer is an Answerer with no network and no cost: it answers with Out,
// or fails with Err, and remembers what it was asked.
type FakeAnswerer struct {
	Out AnswerOutput
	Err error

	mu       sync.Mutex
	calls    int
	question string
	excerpts []string
}

// NewFakeAnswerer builds a fake that answers from the first excerpt.
func NewFakeAnswerer() *FakeAnswerer {
	return &FakeAnswerer{Out: AnswerOutput{
		Answer: Answer{Answered: true, Text: "This is a fake answer from the first excerpt.", Sources: []int{1}},
		Usage:  Usage{InputTokens: 900, OutputTokens: 60},
		Model:  "fake-model",
	}}
}

// Answer counts the call, then returns the configured answer or error.
func (f *FakeAnswerer) Answer(ctx context.Context, question string, excerpts []string) (AnswerOutput, error) {
	f.mu.Lock()
	f.calls++
	f.question, f.excerpts = question, slices.Clone(excerpts)
	f.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return AnswerOutput{}, err
	}
	if f.Err != nil {
		return AnswerOutput{}, f.Err
	}
	if err := checkAnswerInput(question, excerpts); err != nil {
		return AnswerOutput{}, err
	}

	return f.Out, nil
}

// Calls is how many times Answer was called.
func (f *FakeAnswerer) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.calls
}

// LastRequest is what the last call asked.
func (f *FakeAnswerer) LastRequest() (string, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.question, slices.Clone(f.excerpts)
}
