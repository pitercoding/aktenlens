package main

import (
	"net/http"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
)

func TestNewHandlerTracing(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))

	h, err := newHandler(config{Tracer: provider}, testdb.NewPool(t), nil, "test-version")
	if err != nil {
		t.Fatalf("assemble the API: %v", err)
	}

	requireStatus(t, send(h, http.MethodGet, "/api/v1/me", "", "", nil), http.StatusUnauthorized)

	ended := spans.Ended()
	if len(ended) != 1 || ended[0].Name() != "GET /api/v1/me" {
		t.Errorf("unexpected spans: %v", ended)
	}
}
