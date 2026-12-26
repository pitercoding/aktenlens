package tracing_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/pitercoding/aktenlens/backend/internal/platform"
	"github.com/pitercoding/aktenlens/backend/internal/tracing"
)

// serve runs one request through the middlewares, wired like newHandler, and
// returns the finished spans and the access log line.
func serve(t *testing.T, req *http.Request, pattern string, h http.HandlerFunc) ([]sdktrace.ReadOnlySpan, *httptest.ResponseRecorder, map[string]any) {
	t.Helper()

	spans := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))

	mux := http.NewServeMux()
	mux.Handle(pattern, h)

	var out bytes.Buffer
	logger := platform.NewLogger(&out, platform.LogConfig{Format: "json"})

	rec := httptest.NewRecorder()
	platform.RequestID(
		tracing.Middleware(provider,
			platform.AccessLog(logger, mux, tracing.ObserveRequest))).ServeHTTP(rec, req)

	var line map[string]any
	if out.Len() > 0 {
		if err := json.Unmarshal(out.Bytes(), &line); err != nil {
			t.Fatalf("not one JSON line: %q", out.String())
		}
	}

	return spans.Ended(), rec, line
}

func attributes(span sdktrace.ReadOnlySpan) map[string]string {
	got := map[string]string{}
	for _, a := range span.Attributes() {
		got[string(a.Key)] = a.Value.String()
	}

	return got
}

func status(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

func TestMiddleware(t *testing.T) {
	t.Run("one server span, named by the route and tied to the log line", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/things/secret-id?q=private+words", nil)
		req.Header.Set("User-Agent", "secret-agent")

		spans, rec, line := serve(t, req, "GET /things/{id}", status(http.StatusOK))

		if len(spans) != 1 {
			t.Fatalf("expected one span, got %d", len(spans))
		}
		span := spans[0]
		if span.Name() != "GET /things/{id}" || span.SpanKind() != trace.SpanKindServer {
			t.Errorf("name %q kind %s", span.Name(), span.SpanKind())
		}

		got := attributes(span)
		want := map[string]string{
			"http.request.method":       "GET",
			"http.route":                "GET /things/{id}",
			"http.response.status_code": "200",
			"request_id":                rec.Header().Get("X-Request-ID"),
		}
		// Exactly these: no path, query, address or user agent.
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("attributes %v, want %v", got, want)
		}

		if line["trace_id"] != span.SpanContext().TraceID().String() {
			t.Errorf("trace_id %v, span %s", line["trace_id"], span.SpanContext().TraceID())
		}
	})

	t.Run("a server error marks the span, a client error does not", func(t *testing.T) {
		for code, want := range map[int]codes.Code{500: codes.Error, 404: codes.Unset} {
			spans, _, _ := serve(t, httptest.NewRequest(http.MethodGet, "/x", nil), "GET /x", status(code))

			if got := spans[0].Status().Code; got != want {
				t.Errorf("%d: status %v, want %v", code, got, want)
			}
		}
	})

	t.Run("a method chosen by the client is not copied", func(t *testing.T) {
		spans, _, _ := serve(t, httptest.NewRequest("AAAA", "/nowhere", nil), "GET /x", status(200))

		if got := attributes(spans[0])["http.request.method"]; got != "_OTHER" {
			t.Errorf("method %q", got)
		}
		if strings.Contains(spans[0].Name(), "AAAA") {
			t.Errorf("name %q", spans[0].Name())
		}
	})

	// The API is public: a client must not choose our trace ids.
	t.Run("a traceparent sent by the client is ignored", func(t *testing.T) {
		const theirs = "4bf92f3577b34da6a3ce929d0e0e4736"
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.Header.Set("traceparent", "00-"+theirs+"-00f067aa0ba902b7-01")

		spans, _, _ := serve(t, req, "GET /x", status(200))

		if got := spans[0].SpanContext().TraceID().String(); got == theirs {
			t.Error("the trace id of the client was used")
		}
		if spans[0].Parent().IsValid() {
			t.Error("the span must be a root")
		}
	})

	// The platform calls them all the time: they would only be noise.
	t.Run("health checks have no span", func(t *testing.T) {
		for _, path := range []string{"/healthz", "/readyz"} {
			spans, _, _ := serve(t, httptest.NewRequest(http.MethodGet, path, nil), "GET "+path, status(200))

			if len(spans) != 0 {
				t.Errorf("%s: %d spans", path, len(spans))
			}
		}
	})
}

func TestLoadEndpoint(t *testing.T) {
	for _, tt := range []struct {
		value, want string
		wantErr     bool
	}{
		{value: "", want: ""},
		{value: " http://jaeger:4318 ", want: "http://jaeger:4318"},
		{value: "https://otlp.example.com/otlp", want: "https://otlp.example.com/otlp"},
		{value: "jaeger:4318", wantErr: true},
		{value: "grpc://jaeger:4317", wantErr: true},
		{value: "http://", wantErr: true},
		{value: "http://user:hunter2@jaeger:4318", wantErr: true}, //nolint:gosec // G101: a fake password, the test checks it is refused and not shown
	} {
		got, err := tracing.LoadEndpoint(func(string) string { return tt.value })

		if tt.wantErr {
			if err == nil || !strings.Contains(err.Error(), "OTEL_EXPORTER_OTLP_ENDPOINT") {
				t.Errorf("%q: expected an error naming the variable, got %v", tt.value, err)
			} else if strings.Contains(err.Error(), "hunter2") {
				t.Error("the error shows a password")
			}

			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("%q: got %q, %v", tt.value, got, err)
		}
	}
}

func TestSetup(t *testing.T) {
	t.Run("no endpoint means no tracing", func(t *testing.T) {
		provider, shutdown, err := tracing.Setup(context.Background(), "", "test", "dev")
		if err != nil || provider != nil {
			t.Fatalf("got %v, %v", provider, err)
		}
		if err := shutdown(context.Background()); err != nil {
			t.Fatalf("shutdown: %v", err)
		}
	})

	t.Run("shutdown sends the pending spans to the collector", func(t *testing.T) {
		var mu sync.Mutex
		var paths []string
		collector := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			paths = append(paths, r.URL.Path)
		}))
		defer collector.Close()

		provider, shutdown, err := tracing.Setup(context.Background(), collector.URL, "test", "dev")
		if err != nil {
			t.Fatalf("setup: %v", err)
		}
		_, span := provider.Tracer("test").Start(context.Background(), "work")
		span.End()

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := shutdown(ctx); err != nil {
			t.Fatalf("shutdown: %v", err)
		}

		mu.Lock()
		defer mu.Unlock()
		if len(paths) != 1 || paths[0] != "/v1/traces" {
			t.Errorf("requests to the collector: %v", paths)
		}
	})
}
