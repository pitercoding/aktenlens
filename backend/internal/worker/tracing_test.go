package worker_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/worker"
)

// runOne processes the one queued job with a traced pool and returns its span.
func runOne(t *testing.T, w *world, spans *tracetest.SpanRecorder, h worker.HandlerFunc) sdktrace.ReadOnlySpan {
	t.Helper()

	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	cancel, done := run(w.newPool(t, h, worker.WithTracer(provider)))
	defer cancel()

	eventually(t, "the span of the job", func() bool { return len(spans.Ended()) > 0 })
	cancel()
	waitDone(t, done)

	return spans.Ended()[0]
}

func TestPoolContinuesTheTraceOfTheJob(t *testing.T) {
	const parent = "4bf92f3577b34da6a3ce929d0e0e4736"

	w := newWorld(t)
	doc := w.upload(t)
	ctx := jobs.ContextWithTraceParent(context.Background(), "00-"+parent+"-00f067aa0ba902b7-01")
	if _, err := jobs.Enqueue(ctx, w.q, jobs.EnqueueInput{
		TenantID: w.tenantID, DocumentID: doc.ID, Kind: jobs.KindExtractText,
	}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	var inHandler trace.SpanContext
	span := runOne(t, w, tracetest.NewSpanRecorder(), func(ctx context.Context, _ jobs.Job) error {
		inHandler = trace.SpanContextFromContext(ctx)

		return nil
	})

	if span.Name() != "job extract_text" || span.SpanKind() != trace.SpanKindConsumer {
		t.Errorf("name %q kind %s", span.Name(), span.SpanKind())
	}
	if span.SpanContext().TraceID().String() != parent || span.Parent().SpanID().String() != "00f067aa0ba902b7" {
		t.Errorf("the span must be a child of the request: %s / %s", span.SpanContext().TraceID(), span.Parent().SpanID())
	}
	// What the handler queues or logs belongs to the same span.
	if inHandler.SpanID() != span.SpanContext().SpanID() {
		t.Error("the handler did not get the span of the job")
	}
}

func TestPoolMarksAFailedJobWithoutItsMessage(t *testing.T) {
	w := newWorld(t)
	w.enqueue(t, w.upload(t), jobs.KindExtractText)

	span := runOne(t, w, tracetest.NewSpanRecorder(), func(context.Context, jobs.Job) error {
		return errors.New("text of a private document")
	})

	if span.Status().Code.String() != "Error" {
		t.Errorf("status %v", span.Status())
	}
	everything := span.Status().Description
	for _, a := range span.Attributes() {
		everything += " " + a.Value.String()
	}
	for _, e := range span.Events() {
		everything += " " + e.Name
	}
	if strings.Contains(everything, "private") {
		t.Errorf("the message of the error leaked: %q", everything)
	}
}

// The column is data like any other: rubbish in it must not stop the job.
func TestPoolStartsANewTraceWhenTheColumnIsRubbish(t *testing.T) {
	w := newWorld(t)
	doc := w.upload(t)
	w.enqueue(t, doc, jobs.KindExtractText)
	if _, err := w.pool.Exec(context.Background(), `UPDATE jobs SET traceparent = 'rubbish'`); err != nil {
		t.Fatalf("update: %v", err)
	}

	span := runOne(t, w, tracetest.NewSpanRecorder(), func(context.Context, jobs.Job) error { return nil })

	if span.Parent().IsValid() || !span.SpanContext().TraceID().IsValid() {
		t.Errorf("expected a new trace, parent %v", span.Parent())
	}
}
