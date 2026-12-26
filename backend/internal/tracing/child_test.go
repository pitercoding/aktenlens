package tracing_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/pitercoding/aktenlens/backend/internal/platform"
	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/tracing"
)

// parent starts a recorded span, like the one of a request or of a job.
func parent(t *testing.T) (context.Context, *tracetest.SpanRecorder, func()) {
	t.Helper()

	spans := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	ctx, span := provider.Tracer("test").Start(context.Background(), "parent")

	return ctx, spans, func() { span.End() }
}

// everything joins all the text a span carries, to look for leaks.
func everything(spans []sdktrace.ReadOnlySpan) string {
	var b strings.Builder
	for _, s := range spans {
		b.WriteString(s.Name() + " " + s.Status().Description)
		for _, a := range s.Attributes() {
			b.WriteString(" " + a.Value.String())
		}
		for _, e := range s.Events() {
			b.WriteString(" " + e.Name)
			for _, a := range e.Attributes {
				b.WriteString(" " + a.Value.String())
			}
		}
	}

	return b.String()
}

func TestStart(t *testing.T) {
	t.Run("without a span in the context there is no new trace", func(t *testing.T) {
		ctx, span := tracing.Start(context.Background(), "work")
		defer tracing.End(span, nil)

		if span.SpanContext().IsValid() || ctx != context.Background() {
			t.Error("expected nothing to be traced")
		}
	})

	t.Run("a failure marks the span without its message", func(t *testing.T) {
		ctx, spans, end := parent(t)
		defer end()

		_, span := tracing.Start(ctx, "work")
		tracing.End(span, errors.New("text of a private document"))

		got := spans.Ended()
		if len(got) != 1 || got[0].Name() != "work" || got[0].Status().Code != codes.Error {
			t.Fatalf("unexpected spans: %v", got)
		}
		if strings.Contains(everything(got), "private") {
			t.Error("the message leaked")
		}
	})
}

func TestDBTracer(t *testing.T) {
	db := testdb.NewPool(t)
	pool, err := platform.NewDBPool(context.Background(), db.Config().ConnString(),
		platform.WithQueryTracer(tracing.DBTracer{}))
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)

	ctx, spans, end := parent(t)
	q := store.New(pool)

	if _, err := q.CreateTenant(ctx, "Secret Company GmbH"); err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	if _, err := pool.Exec(ctx, "SELECT 'secret-literal' FROM no_such_table"); err == nil {
		t.Fatal("expected an error")
	}
	// Outside a trace, like the worker asking for the next job.
	if _, err := q.CreateTenant(context.Background(), "Other GmbH"); err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	end()

	got := spans.Ended()
	var names []string
	for _, s := range got {
		names = append(names, s.Name())
	}
	// The parent ends last: the end of a query must not end it.
	if want := "db CreateTenant,db SELECT,parent"; strings.Join(names, ",") != want {
		t.Fatalf("spans %v, want %s", names, want)
	}
	if got[0].Parent().SpanID() != got[2].SpanContext().SpanID() {
		t.Error("the query must be a child of the parent")
	}
	if got[1].Status().Code != codes.Error {
		t.Error("the failed query must be marked")
	}
	for _, secret := range []string{"Secret", "secret-literal", "INSERT", "no_such_table"} {
		if strings.Contains(everything(got), secret) {
			t.Errorf("%q leaked: %s", secret, everything(got))
		}
	}
}
