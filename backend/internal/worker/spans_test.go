package worker_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/pitercoding/aktenlens/backend/internal/jobs"
)

// spanNames runs handle inside a recorded span, like the one of a job, and
// returns the names and attributes of the spans it opened.
func spanNames(t *testing.T, handle func(context.Context) error) (names []string, values string) {
	t.Helper()

	spans := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	ctx, root := provider.Tracer("test").Start(context.Background(), "job")

	if err := handle(ctx); err != nil {
		t.Fatalf("handle: %v", err)
	}
	root.End()

	var b strings.Builder
	for _, s := range spans.Ended() {
		names = append(names, s.Name())
		for _, a := range s.Attributes() {
			b.WriteString(string(a.Key) + "=" + a.Value.String() + " ")
		}
	}

	return names, b.String()
}

func require(t *testing.T, names []string, values, span string) {
	t.Helper()

	if !slices.Contains(names, span) {
		t.Errorf("no %q span in %v", span, names)
	}
	// The text of the documents used here.
	for _, secret := range []string{"Müller", "AGREEMENT"} {
		if strings.Contains(values, secret) {
			t.Errorf("text of the document in a span: %s", values)
		}
	}
}

func TestHandlersTraceTheSlowSteps(t *testing.T) {
	t.Run("reading the PDF", func(t *testing.T) {
		w := newWorld(t)
		job := w.claimJob(t, w.upload(t))

		names, values := spanNames(t, func(ctx context.Context) error { return w.handler.Handle(ctx, job) })

		require(t, names, values, "pdf extract text")
	})

	t.Run("asking the AI about the text", func(t *testing.T) {
		w := newAnalyzeWorld(t, 20)
		job := w.claimAnalyze(t, w.textExtracted(t, "SERVICE AGREEMENT Müller GmbH"))

		names, values := spanNames(t, func(ctx context.Context) error { return w.handler.Handle(ctx, job) })

		require(t, names, values, "ai extract")
		if !strings.Contains(values, "gen_ai.request.model=fake") {
			t.Errorf("no model in %s", values)
		}
	})

	t.Run("making the embeddings", func(t *testing.T) {
		w := newEmbedWorld(t, 20)
		job := w.claimEmbed(t, w.analyzed(t, "SERVICE AGREEMENT Müller GmbH"))

		var handler interface {
			Handle(context.Context, jobs.Job) error
		} = w.embed
		names, values := spanNames(t, func(ctx context.Context) error { return handler.Handle(ctx, job) })

		require(t, names, values, "ai embed")
	})
}
