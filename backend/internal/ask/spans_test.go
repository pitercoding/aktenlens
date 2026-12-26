package ask_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/pitercoding/aktenlens/backend/internal/ask"
)

func TestAskTracesTheAICalls(t *testing.T) {
	w := newWorld(t, 20, 20)
	w.document(t, w.alice, "lease.pdf", "the rent is 900 euros per month")

	spans := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	ctx, root := provider.Tracer("test").Start(context.Background(), "request")

	_, err := w.svc.Ask(ctx, ask.Input{
		TenantID: w.alice.tenantID, UserID: w.alice.userID, Question: "what is the rent?",
	})
	if err != nil {
		t.Fatalf("ask: %v", err)
	}
	root.End()

	var names []string
	for _, s := range spans.Ended() {
		names = append(names, s.Name())
		for _, a := range s.Attributes() {
			if v := a.Value.String(); strings.Contains(v, "rent") {
				t.Errorf("the question or the text is in a span: %s", v)
			}
		}
	}

	for _, want := range []string{"ai embed", "ai answer"} {
		if !slices.Contains(names, want) {
			t.Errorf("no %q span in %v", want, names)
		}
	}
}
