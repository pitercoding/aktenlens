package analyze

import (
	"context"
	_ "embed"
	"fmt"
	"sync"
)

// contractJSON is the golden answer of the Fake. It is a file (testdata/) so a
// person can read and edit it, and a test checks that it is valid.
//
//go:embed testdata/contract.json
var contractJSON []byte

// Fake is an Extractor for tests (and for running the system with no provider):
// it answers with Out, or fails with Err, and remembers what it was asked. It
// never touches the network. It is safe to use from several goroutines.
type Fake struct {
	// Out is the answer. NewFake fills it with the golden contract.
	Out Output
	// Err, when set, is returned instead of the answer.
	Err error

	mu    sync.Mutex
	calls int
	last  string
}

// NewFake builds a Fake that answers with the golden contract
// (testdata/contract.json).
func NewFake() *Fake {
	result, err := Parse(contractJSON)
	if err != nil {
		// A test (TestGoldenAnswersAreValid) catches this before it ships.
		panic(fmt.Sprintf("analyze: the golden contract is invalid: %v", err))
	}

	return &Fake{Out: Output{
		Result: result,
		Raw:    contractJSON,
		Usage:  Usage{InputTokens: 1200, OutputTokens: 150},
		Model:  "fake-model",
	}}
}

// Extract counts the call, then returns the configured answer or error.
func (f *Fake) Extract(ctx context.Context, text string) (Output, error) {
	f.mu.Lock()
	f.calls++
	f.last = text
	f.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if f.Err != nil {
		return Output{}, f.Err
	}

	return f.Out, nil
}

// Calls is how many times Extract was called.
func (f *Fake) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.calls
}

// LastText is the text of the last call.
func (f *Fake) LastText() string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.last
}
