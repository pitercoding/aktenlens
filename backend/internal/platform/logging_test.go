package platform_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/platform"
)

// env returns a fake os.Getenv backed by a map.
func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestLoadLogConfig(t *testing.T) {
	tests := []struct {
		name   string
		format string
		level  string
		want   platform.LogConfig
		// wantErr is the variable the error must name. Empty means no error.
		wantErr string
	}{
		{
			name: "defaults to JSON at info",
			want: platform.LogConfig{Format: "json", Level: slog.LevelInfo},
		},
		{
			name:   "text and debug, in any case and with spaces",
			format: " TEXT ",
			level:  "Debug",
			want:   platform.LogConfig{Format: "text", Level: slog.LevelDebug},
		},
		{
			name:  "warn",
			level: "warn",
			want:  platform.LogConfig{Format: "json", Level: slog.LevelWarn},
		},
		{
			name:  "error",
			level: "error",
			want:  platform.LogConfig{Format: "json", Level: slog.LevelError},
		},
		{name: "unknown format", format: "xml", wantErr: "LOG_FORMAT"},
		{name: "unknown level", level: "loud", wantErr: "LOG_LEVEL"},
		// slog would accept "info+2". We do not: it is a typo more than a choice.
		{name: "level with an offset", level: "info+2", wantErr: "LOG_LEVEL"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := platform.LoadLogConfig(env(map[string]string{
				"LOG_FORMAT": tt.format,
				"LOG_LEVEL":  tt.level,
			}))

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected an error naming %s, got %v", tt.wantErr, err)
				}

				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestNewLogger(t *testing.T) {
	t.Run("writes one JSON object per line, with the attributes as fields", func(t *testing.T) {
		var out bytes.Buffer
		logger := platform.NewLogger(&out, platform.LogConfig{Format: "json"})

		// A value with a line break must not be able to forge a second line.
		logger.Info("hello", "file", "a\n{\"level\":\"ERROR\"}")

		if lines := strings.Count(out.String(), "\n"); lines != 1 {
			t.Fatalf("expected 1 line, got %d: %q", lines, out.String())
		}

		var line map[string]any
		if err := json.Unmarshal(out.Bytes(), &line); err != nil {
			t.Fatalf("the line is not JSON: %v", err)
		}
		if line["msg"] != "hello" || line["level"] != "INFO" || line["file"] != "a\n{\"level\":\"ERROR\"}" {
			t.Errorf("unexpected line: %v", line)
		}
		if _, ok := line["time"]; !ok {
			t.Error("the line must have a time")
		}
	})

	t.Run("writes key=value lines in text format", func(t *testing.T) {
		var out bytes.Buffer
		logger := platform.NewLogger(&out, platform.LogConfig{Format: "text"})

		logger.Info("hello", "count", 2)

		if got := out.String(); !strings.Contains(got, "msg=hello") || !strings.Contains(got, "count=2") {
			t.Errorf("unexpected line: %q", got)
		}
	})

	t.Run("drops what is below the level", func(t *testing.T) {
		var out bytes.Buffer
		logger := platform.NewLogger(&out, platform.LogConfig{Format: "json", Level: slog.LevelWarn})

		logger.Info("ignored")
		logger.Warn("kept")

		if got := out.String(); strings.Contains(got, "ignored") || !strings.Contains(got, "kept") {
			t.Errorf("unexpected output: %q", got)
		}
	})
}
