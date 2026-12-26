package tracing

import (
	"context"
	"net/http"
	"slices"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/pitercoding/aktenlens/backend/internal/platform"
)

// knownMethods are the HTTP methods a span may name; any other is "_OTHER".
var knownMethods = []string{
	http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
	http.MethodPatch, http.MethodDelete, http.MethodOptions,
}

// Middleware opens one span for each request. It runs inside RequestID and
// outside AccessLog, so the access log line has the trace_id; the name and the
// result of the span are set by ObserveRequest.
//
// It is our own, and not otelhttp, because otelhttp always records the address
// of the client, the user agent and the raw path.
//
// A traceparent header from the client is never read: the API is public, and
// nobody outside chooses our trace ids.
func Middleware(provider trace.TracerProvider, next http.Handler) http.Handler {
	tracer := provider.Tracer(tracerName)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The platform calls the health checks all the time.
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			next.ServeHTTP(w, r)

			return
		}

		ctx, span := tracer.Start(r.Context(), "HTTP request",
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(attribute.String("request_id", platform.RequestIDFrom(r.Context()))),
		)
		defer span.End()

		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// ObserveRequest names the span of a request after its route and records how it
// ended. It has the shape of a platform.RequestObserver.
func ObserveRequest(ctx context.Context, method, route string, status int, _ time.Duration) {
	if !slices.Contains(knownMethods, method) {
		method = "_OTHER"
	}

	span := trace.SpanFromContext(ctx)

	name := route
	if route == "unmatched" {
		name = method + " unmatched"
	}
	span.SetName(name)

	span.SetAttributes(
		attribute.String("http.request.method", method),
		attribute.String("http.route", route),
		attribute.Int("http.response.status_code", status),
	)

	// A 4xx is the mistake of the client, not a failure of the server.
	if status >= http.StatusInternalServerError {
		span.SetStatus(codes.Error, "")
	}
}
