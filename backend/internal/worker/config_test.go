package worker_test

import (
	"strings"
	"testing"
	"time"

	"github.com/pitercoding/aktenlens/backend/internal/worker"
)

func fakeEnv(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

func TestLoadConfig(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want worker.Config
	}{
		{"defaults", nil, worker.Config{Concurrency: 2, PollInterval: 2 * time.Second}},
		// make exports unset variables as empty strings, which must mean "default".
		{"empty values mean the defaults", map[string]string{
			"WORKER_CONCURRENCY": "", "WORKER_POLL_INTERVAL": "",
		}, worker.Config{Concurrency: 2, PollInterval: 2 * time.Second}},
		{"concurrency", map[string]string{"WORKER_CONCURRENCY": "8"}, worker.Config{Concurrency: 8, PollInterval: 2 * time.Second}},
		{"the smallest concurrency", map[string]string{"WORKER_CONCURRENCY": "1"}, worker.Config{Concurrency: 1, PollInterval: 2 * time.Second}},
		{"the largest concurrency", map[string]string{"WORKER_CONCURRENCY": "32"}, worker.Config{Concurrency: 32, PollInterval: 2 * time.Second}},
		{"spaces are ignored", map[string]string{"WORKER_CONCURRENCY": " 4 ", "WORKER_POLL_INTERVAL": " 500ms "},
			worker.Config{Concurrency: 4, PollInterval: 500 * time.Millisecond}},
		{"poll interval in seconds", map[string]string{"WORKER_POLL_INTERVAL": "10s"}, worker.Config{Concurrency: 2, PollInterval: 10 * time.Second}},
		{"the smallest poll interval", map[string]string{"WORKER_POLL_INTERVAL": "100ms"}, worker.Config{Concurrency: 2, PollInterval: 100 * time.Millisecond}},
		{"the largest poll interval", map[string]string{"WORKER_POLL_INTERVAL": "1m"}, worker.Config{Concurrency: 2, PollInterval: time.Minute}},

		{"embedded", map[string]string{"WORKER_EMBEDDED": "true"}, worker.Config{Concurrency: 2, PollInterval: 2 * time.Second, Embedded: true}},
		{"not embedded", map[string]string{"WORKER_EMBEDDED": "false"}, worker.Config{Concurrency: 2, PollInterval: 2 * time.Second}},
		{"memory limit", map[string]string{"WORKER_PDF_MEMORY_MB": "128"}, worker.Config{Concurrency: 2, PollInterval: 2 * time.Second, PDFMemoryMB: 128}},
		{"memory limit off", map[string]string{"WORKER_PDF_MEMORY_MB": "0"}, worker.Config{Concurrency: 2, PollInterval: 2 * time.Second}},
		{"the largest memory limit", map[string]string{"WORKER_PDF_MEMORY_MB": "2048"}, worker.Config{Concurrency: 2, PollInterval: 2 * time.Second, PDFMemoryMB: 2048}},
		{"empty embedded and memory mean the defaults", map[string]string{"WORKER_EMBEDDED": "", "WORKER_PDF_MEMORY_MB": ""},
			worker.Config{Concurrency: 2, PollInterval: 2 * time.Second}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := worker.LoadConfig(fakeEnv(tc.env))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("expected %+v, got %+v", tc.want, got)
			}
		})
	}
}

// A wrong value stops the program at startup, and the error names the variable.
func TestLoadConfigRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name     string
		variable string
		value    string
	}{
		{"concurrency: zero", "WORKER_CONCURRENCY", "0"},
		{"concurrency: negative", "WORKER_CONCURRENCY", "-1"},
		{"concurrency: too many", "WORKER_CONCURRENCY", "33"},
		{"concurrency: not a number", "WORKER_CONCURRENCY", "many"},
		{"concurrency: decimal", "WORKER_CONCURRENCY", "1.5"},

		{"poll interval: not a duration", "WORKER_POLL_INTERVAL", "fast"},
		{"poll interval: a bare number has no unit", "WORKER_POLL_INTERVAL", "2"},
		{"poll interval: too short", "WORKER_POLL_INTERVAL", "10ms"},
		{"poll interval: too long", "WORKER_POLL_INTERVAL", "2m"},
		{"poll interval: negative", "WORKER_POLL_INTERVAL", "-1s"},

		// Strict on purpose: "yes" or "1" silently meaning false would leave
		// production with no worker and nobody would notice.
		{"embedded: yes", "WORKER_EMBEDDED", "yes"},
		{"embedded: a number", "WORKER_EMBEDDED", "1"},
		{"embedded: wrong case", "WORKER_EMBEDDED", "TRUE"},

		{"memory: negative", "WORKER_PDF_MEMORY_MB", "-1"},
		{"memory: too large", "WORKER_PDF_MEMORY_MB", "2049"},
		{"memory: not a number", "WORKER_PDF_MEMORY_MB", "lots"},
		{"memory: decimal", "WORKER_PDF_MEMORY_MB", "1.5"},
		{"memory: with a unit", "WORKER_PDF_MEMORY_MB", "128MB"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := worker.LoadConfig(fakeEnv(map[string]string{tc.variable: tc.value}))

			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tc.variable) {
				t.Fatalf("the error should name %s, got %q", tc.variable, err)
			}
		})
	}
}
