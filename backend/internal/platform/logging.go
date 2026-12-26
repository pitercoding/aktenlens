package platform

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"go.opentelemetry.io/otel/trace"
)

// The two log formats.
const (
	logFormatJSON = "json"
	logFormatText = "text"
)

// LogConfig says how the program writes its logs. The zero value is JSON at
// info level.
type LogConfig struct {
	// Format is "json" (for machines, the default) or "text" (for a terminal).
	Format string

	// Level is the lowest level that is written.
	Level slog.Level
}

// LoadLogConfig reads LOG_FORMAT and LOG_LEVEL. getenv is os.Getenv in
// production and a fake in tests. A wrong value is an error: a typo must not
// silently hide the logs.
func LoadLogConfig(getenv func(string) string) (LogConfig, error) {
	var cfg LogConfig

	switch value := strings.ToLower(strings.TrimSpace(getenv("LOG_FORMAT"))); value {
	case "", logFormatJSON:
		cfg.Format = logFormatJSON
	case logFormatText:
		cfg.Format = logFormatText
	default:
		return LogConfig{}, fmt.Errorf("LOG_FORMAT: must be json or text (got %q)", value)
	}

	switch value := strings.ToLower(strings.TrimSpace(getenv("LOG_LEVEL"))); value {
	case "debug":
		cfg.Level = slog.LevelDebug
	case "", "info":
		cfg.Level = slog.LevelInfo
	case "warn":
		cfg.Level = slog.LevelWarn
	case "error":
		cfg.Level = slog.LevelError
	default:
		return LogConfig{}, fmt.Errorf("LOG_LEVEL: must be debug, info, warn or error (got %q)", value)
	}

	return cfg, nil
}

// NewLogger builds the logger that writes to w. Both formats escape the values,
// so data from a user (a file name, an error message) cannot forge a log line.
//
// A line written with a request context (slog.ErrorContext and friends) also
// gets the request_id and, after authentication, the tenant_id and user_id.
// Inside a span it also gets the trace_id, to find the trace of that line.
func NewLogger(w io.Writer, cfg LogConfig) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.Level}

	var handler slog.Handler = slog.NewJSONHandler(w, opts)
	if cfg.Format == logFormatText {
		handler = slog.NewTextHandler(w, opts)
	}

	return slog.New(contextHandler{handler})
}

// contextHandler adds to each line what the context of the call knows about the
// request. Everything else is done by the handler it wraps.
type contextHandler struct{ slog.Handler }

// Handle writes one line.
func (h contextHandler) Handle(ctx context.Context, record slog.Record) error {
	if id := RequestIDFrom(ctx); id != "" {
		record.AddAttrs(slog.String("request_id", id))
	}
	if tenantID, userID := IdentityFrom(ctx); tenantID != "" {
		record.AddAttrs(slog.String("tenant_id", tenantID), slog.String("user_id", userID))
	}

	if span := trace.SpanContextFromContext(ctx); span.IsValid() {
		record.AddAttrs(slog.String("trace_id", span.TraceID().String()))
	}

	return h.Handler.Handle(ctx, record)
}

// WithAttrs and WithGroup wrap the result again. Without them, logger.With(...)
// would return the inner handler and the request_id would be lost.
func (h contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return contextHandler{h.Handler.WithAttrs(attrs)}
}

// WithGroup is like WithAttrs.
func (h contextHandler) WithGroup(name string) slog.Handler {
	return contextHandler{h.Handler.WithGroup(name)}
}
