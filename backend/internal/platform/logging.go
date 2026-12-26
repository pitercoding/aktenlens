package platform

import (
	"fmt"
	"io"
	"log/slog"
	"strings"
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
func NewLogger(w io.Writer, cfg LogConfig) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.Level}

	if cfg.Format == logFormatText {
		return slog.New(slog.NewTextHandler(w, opts))
	}

	return slog.New(slog.NewJSONHandler(w, opts))
}
