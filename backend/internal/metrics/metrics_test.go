package metrics_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pitercoding/aktenlens/backend/internal/metrics"
)

// scrape returns the /metrics text, as Prometheus would read it.
func scrape(t *testing.T, m *metrics.Metrics) string {
	t.Helper()

	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("scrape: %d", rec.Code)
	}

	return rec.Body.String()
}

func requireLine(t *testing.T, text, line string) {
	t.Helper()

	if !strings.Contains(text, line+"\n") {
		t.Errorf("missing %q", line)
	}
}

func TestObserveRequest(t *testing.T) {
	m := metrics.New()

	m.ObserveRequest(context.Background(), "GET", "GET /x/{id}", 200, 20*time.Millisecond)
	m.ObserveRequest(context.Background(), "GET", "GET /x/{id}", 200, 40*time.Second)
	m.ObserveRequest(context.Background(), "GET", "GET /x/{id}", 404, time.Millisecond)

	text := scrape(t, m)

	requireLine(t, text, `aktenlens_http_requests_total{method="GET",route="GET /x/{id}",status="200"} 2`)
	requireLine(t, text, `aktenlens_http_requests_total{method="GET",route="GET /x/{id}",status="404"} 1`)
	requireLine(t, text, `aktenlens_http_request_duration_seconds_count{method="GET",route="GET /x/{id}"} 3`)
	// A question to the AI can take most of a minute: there is a bucket for it.
	requireLine(t, text, `aktenlens_http_request_duration_seconds_bucket{method="GET",route="GET /x/{id}",le="30"} 2`)
	requireLine(t, text, `aktenlens_http_request_duration_seconds_bucket{method="GET",route="GET /x/{id}",le="60"} 3`)
}

// The method is chosen by the client. If each new word made a new series, anyone
// could fill the memory.
func TestUnknownMethodsShareOneLabel(t *testing.T) {
	m := metrics.New()

	m.ObserveRequest(context.Background(), "AAAA", "unmatched", 405, time.Millisecond)
	m.ObserveRequest(context.Background(), "BBBB", "unmatched", 405, time.Millisecond)

	text := scrape(t, m)

	requireLine(t, text, `aktenlens_http_requests_total{method="other",route="unmatched",status="405"} 2`)
}

func TestRuntimeMetrics(t *testing.T) {
	if text := scrape(t, metrics.New()); !strings.Contains(text, "go_goroutines ") {
		t.Error("expected the Go runtime metrics")
	}
}

func TestLoadAddr(t *testing.T) {
	for _, tt := range []struct {
		value, want string
		wantErr     bool
	}{
		{value: "", want: ""},
		{value: " :9090 ", want: ":9090"},
		{value: "127.0.0.1:9090", want: "127.0.0.1:9090"},
		{value: "9090", wantErr: true},
		{value: ":http", wantErr: true},
		{value: ":70000", wantErr: true},
	} {
		got, err := metrics.LoadAddr(func(string) string { return tt.value })

		if tt.wantErr {
			if err == nil || !strings.Contains(err.Error(), "METRICS_ADDR") {
				t.Errorf("%q: expected an error naming METRICS_ADDR, got %v", tt.value, err)
			}

			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("%q: got %q, %v", tt.value, got, err)
		}
	}
}

func TestStart(t *testing.T) {
	t.Run("an empty address starts nothing", func(t *testing.T) {
		addr, stop, err := metrics.New().Start("")
		if err != nil || addr != nil {
			t.Fatalf("got %v, %v", addr, err)
		}
		stop()
	})

	t.Run("serves only /metrics, until stopped", func(t *testing.T) {
		addr, stop, err := metrics.New().Start("127.0.0.1:0")
		if err != nil {
			t.Fatalf("start: %v", err)
		}
		base := "http://" + addr.String()

		for path, want := range map[string]int{"/metrics": http.StatusOK, "/healthz": http.StatusNotFound} {
			res, err := http.Get(base + path)
			if err != nil {
				t.Fatalf("get %s: %v", path, err)
			}
			_, _ = io.Copy(io.Discard, res.Body)
			_ = res.Body.Close()

			if res.StatusCode != want {
				t.Errorf("%s: %d, want %d", path, res.StatusCode, want)
			}
		}

		stop()

		if res, err := http.Get(base + "/metrics"); err == nil {
			_ = res.Body.Close()
			t.Error("the server must be closed after stop")
		}
	})

	t.Run("a port in use is an error at startup", func(t *testing.T) {
		addr, stop, err := metrics.New().Start("127.0.0.1:0")
		if err != nil {
			t.Fatalf("start: %v", err)
		}
		defer stop()

		if _, _, err := metrics.New().Start(addr.String()); err == nil {
			t.Error("expected an error")
		}
	})
}
