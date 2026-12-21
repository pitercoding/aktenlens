package analyze_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
)

// Both the Fake and the real client are an Extractor.
var _ analyze.Extractor = (*analyze.Fake)(nil)

func TestNewFakeAnswersWithTheGoldenContract(t *testing.T) {
	f := analyze.NewFake()

	out, err := f.Extract(context.Background(), "any text")
	if err != nil {
		t.Fatalf("extract: %v", err)
	}

	if out.Result.DocType != analyze.DocContract || len(out.Result.Parties) == 0 {
		t.Fatalf("unexpected result: %+v", out.Result)
	}
	if out.Model == "" {
		t.Fatal("the model name must be filled: the database refuses an empty one")
	}
	if out.Usage.InputTokens <= 0 || out.Usage.OutputTokens <= 0 {
		t.Fatalf("the usage must have tokens, got %+v", out.Usage)
	}

	// Raw is what goes to extractions.raw: it must be the same answer, and valid.
	parsed, err := analyze.Parse(out.Raw)
	if err != nil {
		t.Fatalf("raw must be a valid answer: %v", err)
	}
	if !reflect.DeepEqual(parsed, out.Result) {
		t.Fatalf("raw and result disagree: %+v and %+v", parsed, out.Result)
	}
}

func TestFakeRemembersWhatItWasAsked(t *testing.T) {
	f := analyze.NewFake()

	if _, err := f.Extract(context.Background(), "first"); err != nil {
		t.Fatalf("extract: %v", err)
	}
	if _, err := f.Extract(context.Background(), "second"); err != nil {
		t.Fatalf("extract: %v", err)
	}

	if f.Calls() != 2 || f.LastText() != "second" {
		t.Fatalf("expected 2 calls and the last text %q, got %d and %q", "second", f.Calls(), f.LastText())
	}
}

func TestFakeCanFail(t *testing.T) {
	boom := errors.New("provider down")
	f := analyze.NewFake()
	f.Err = boom

	_, err := f.Extract(context.Background(), "x")

	if !errors.Is(err, boom) {
		t.Fatalf("expected the configured error, got %v", err)
	}
	if f.Calls() != 1 {
		t.Fatalf("a failed call is still a call, got %d", f.Calls())
	}
}

func TestFakeStopsWhenTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := analyze.NewFake().Extract(ctx, "x")

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}
