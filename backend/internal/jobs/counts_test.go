package jobs_test

import (
	"context"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/jobs"
)

// totals turns the counts into a map, to look one up.
func totals(t *testing.T, w *world) map[string]int64 {
	t.Helper()

	counts, err := jobs.NewQueue(w.pool).Counts(context.Background())
	if err != nil {
		t.Fatalf("counts: %v", err)
	}

	got := make(map[string]int64, len(counts))
	for _, c := range counts {
		got[c.Kind+" "+c.Status] = c.Total
	}

	return got
}

func TestQueueCounts(t *testing.T) {
	w := newWorld(t)
	queue := jobs.NewQueue(w.pool)
	ctx := context.Background()

	// Every pair is there from the start, with zero: a graph must show "0", not
	// "no data".
	empty := totals(t, w)
	if len(empty) != 9 {
		t.Fatalf("expected 3 kinds x 3 statuses, got %v", empty)
	}

	for range 3 {
		w.enqueue(t)
	}
	job, err := queue.Claim(ctx)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}

	got := totals(t, w)
	if got["extract_text queued"] != 2 || got["extract_text running"] != 1 || got["analyze queued"] != 0 {
		t.Errorf("unexpected counts: %v", got)
	}

	// Finished jobs are not counted: they only pile up.
	if err := queue.Complete(ctx, job); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if got := totals(t, w); got["extract_text running"] != 0 || got["extract_text succeeded"] != 0 {
		t.Errorf("unexpected counts: %v", got)
	}
}
