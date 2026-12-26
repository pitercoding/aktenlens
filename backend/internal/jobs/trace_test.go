package jobs_test

import (
	"context"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/trace"

	"github.com/pitercoding/aktenlens/backend/internal/jobs"
)

const (
	traceA = "4bf92f3577b34da6a3ce929d0e0e4736"
	traceB = "0af7651916cd43dd8448eb211c80319c"
)

// inTrace is a context that is inside a span of the given trace.
func inTrace(t *testing.T, traceID string) context.Context {
	t.Helper()

	ctx := jobs.ContextWithTraceParent(context.Background(), "00-"+traceID+"-00f067aa0ba902b7-01")
	if got := trace.SpanContextFromContext(ctx).TraceID().String(); got != traceID {
		t.Fatalf("trace id %s", got)
	}

	return ctx
}

func TestTheQueueCarriesTheTrace(t *testing.T) {
	w := newWorld(t)
	queue := jobs.NewQueue(w.pool)
	docID := w.newDocument(t)
	in := jobs.EnqueueInput{TenantID: w.tenantID, DocumentID: docID, Kind: jobs.KindExtractText}

	// run claims the job, checks its trace and finishes it.
	run := func(wantTrace string) {
		t.Helper()

		job, err := queue.Claim(context.Background())
		if err != nil {
			t.Fatalf("claim: %v", err)
		}
		if wantTrace == "" && job.TraceParent != "" {
			t.Errorf("expected no trace, got %q", job.TraceParent)
		}
		if wantTrace != "" && !strings.Contains(job.TraceParent, wantTrace) {
			t.Errorf("trace %q, want %s", job.TraceParent, wantTrace)
		}
		if err := queue.Complete(context.Background(), job); err != nil {
			t.Fatalf("complete: %v", err)
		}
	}
	requeue := func(ctx context.Context) {
		t.Helper()

		restarted, err := jobs.Requeue(ctx, w.q, in)
		if err != nil || !restarted {
			t.Fatalf("requeue: restarted=%v err=%v", restarted, err)
		}
	}

	if _, err := jobs.Enqueue(inTrace(t, traceA), w.q, in); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	run(traceA)

	// A reprocess belongs to the request that asked for it, not to the first one.
	requeue(inTrace(t, traceB))
	run(traceB)

	// Outside any trace, the old one must not stay.
	requeue(context.Background())
	run("")
}

func TestContextWithTraceParentIgnoresRubbish(t *testing.T) {
	for _, value := range []string{"", "not a trace", "00-" + strings.Repeat("0", 32) + "-00f067aa0ba902b7-01"} {
		ctx := jobs.ContextWithTraceParent(context.Background(), value)

		if trace.SpanContextFromContext(ctx).IsValid() {
			t.Errorf("%q was accepted", value)
		}
	}
}

func TestTheTableLimitsTheTraceParent(t *testing.T) {
	w := newWorld(t)
	w.enqueue(t)

	_, err := w.pool.Exec(context.Background(), `UPDATE jobs SET traceparent = $1`, strings.Repeat("a", 56))
	if err == nil {
		t.Error("a value longer than a traceparent must be refused")
	}
}
