package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/metrics"
	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
)

func TestNewHandlerMetrics(t *testing.T) {
	m := metrics.New()

	h, err := newHandler(config{Metrics: m}, testdb.NewPool(t), nil, "test-version")
	if err != nil {
		t.Fatalf("assemble the API: %v", err)
	}

	requireStatus(t, send(h, http.MethodGet, "/healthz", "", "", nil), http.StatusOK)

	// The numbers of the service are never served on the public port.
	requireStatus(t, send(h, http.MethodGet, "/metrics", "", "", nil), http.StatusNotFound)

	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	want := `aktenlens_http_requests_total{method="GET",route="GET /healthz",status="200"} 1`
	if !strings.Contains(rec.Body.String(), want) {
		t.Errorf("missing %q", want)
	}

	// The queue is in the database: the API reports it even with no worker.
	if want := `aktenlens_jobs{kind="analyze",status="queued"} 0`; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("missing %q", want)
	}
}
