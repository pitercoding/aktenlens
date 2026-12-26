// Package tracing records the path of a request as spans and sends them, in the
// OTLP format of OpenTelemetry, to a collector such as Jaeger.
package tracing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// flushTimeout limits Flush: the platform does not wait forever for a program
// to stop.
const flushTimeout = 5 * time.Second

// Flush sends the spans still in memory, with the shutdown that Setup returned.
// It is called when the program ends, so it has a context of its own.
func Flush(shutdown func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), flushTimeout)
	defer cancel()

	if err := shutdown(ctx); err != nil {
		slog.WarnContext(ctx, "tracing: could not send the last spans", "error", err)
	}
}

// tracerName identifies who created a span.
const tracerName = "github.com/pitercoding/aktenlens/backend"

// LoadEndpoint reads OTEL_EXPORTER_OTLP_ENDPOINT, the base URL of the
// collector, like "http://jaeger:4318". Empty means that nothing is traced.
func LoadEndpoint(getenv func(string) string) (string, error) {
	value := strings.TrimSpace(getenv("OTEL_EXPORTER_OTLP_ENDPOINT"))
	if value == "" {
		return "", nil
	}

	// The value is not put in the error: a URL can carry a password.
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", errors.New("OTEL_EXPORTER_OTLP_ENDPOINT: must be an http or https URL, with no user or password")
	}

	return value, nil
}

// Setup creates the provider of tracers of a program, which sends the spans to
// endpoint in the background: a collector that is down does not slow the
// requests. shutdown sends what is still pending and must be called before the
// program ends. With an empty endpoint the provider is nil: tracing is off.
func Setup(ctx context.Context, endpoint, service, version string) (trace.TracerProvider, func(context.Context) error, error) {
	if endpoint == "" {
		return nil, func(context.Context) error { return nil }, nil
	}

	target, err := url.JoinPath(endpoint, "v1/traces")
	if err != nil {
		return nil, nil, fmt.Errorf("tracing: %w", err)
	}

	exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(target))
	if err != nil {
		return nil, nil, fmt.Errorf("tracing: %w", err)
	}

	provider := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(resource.NewSchemaless(
			attribute.String("service.name", service),
			attribute.String("service.version", version),
		)),
	)

	// Failures to send are reported by the library through this hook.
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		slog.WarnContext(ctx, "tracing: could not send spans", "error", err)
	}))

	return provider, provider.Shutdown, nil
}
