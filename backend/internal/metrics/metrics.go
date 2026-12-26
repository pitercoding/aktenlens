// Package metrics keeps the numbers of the program (how many requests, how
// slow) and serves them to Prometheus on a port of their own.
package metrics

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/platform"
	"github.com/pitercoding/aktenlens/backend/internal/worker"
)

// namespace starts the name of every metric of this application.
const namespace = "aktenlens"

// durationBuckets are the upper limits, in seconds, of the histogram of the
// request durations. The last ones are for uploads and questions to the AI.
var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

// jobDurationBuckets are longer: a job reads a PDF or waits for the AI.
var jobDurationBuckets = []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300}

// knownMethods are the values the "method" label may have.
var knownMethods = []string{
	http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
	http.MethodPatch, http.MethodDelete, http.MethodOptions,
}

// Metrics holds the metrics of one program. It has its own registry instead of
// the global one of the library, so each test starts from zero.
//
// A label is never made from text that a client chooses, nor from a tenant,
// user or document id: each new value is a new series that stays in memory.
type Metrics struct {
	registry *prometheus.Registry

	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec

	jobs        *prometheus.CounterVec
	jobDuration *prometheus.HistogramVec
}

// New creates the metrics, including the ones of the Go runtime and of the
// process (goroutines, memory, CPU).
func New() *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "http_requests_total",
			Help:      "HTTP requests answered.",
		}, []string{"method", "route", "status"}),
		// No status here: a histogram already makes many series per label.
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "http_request_duration_seconds",
			Help:      "Time to answer an HTTP request.",
			Buckets:   durationBuckets,
		}, []string{"method", "route"}),
		jobs: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "jobs_processed_total",
			Help:      "Attempts of background jobs, by how they ended.",
		}, []string{"kind", "result"}),
		jobDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "job_duration_seconds",
			Help:      "Time to run one attempt of a background job.",
			Buckets:   jobDurationBuckets,
		}, []string{"kind"}),
	}

	m.registry.MustRegister(
		m.requests,
		m.duration,
		m.jobs,
		m.jobDuration,
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	// Every series of the job counter exists from the start, with zero: a series
	// born at 1 would hide that first job from rate() and increase().
	for _, kind := range jobs.Kinds() {
		for _, result := range []string{worker.ResultSucceeded, worker.ResultRetried, worker.ResultDead} {
			m.jobs.WithLabelValues(kind, result)
		}
	}

	return m
}

// ObserveRequest records one answered request. It has the shape of a
// platform.RequestObserver. route is the pattern of the router, never the path.
func (m *Metrics) ObserveRequest(_ context.Context, method, route string, status int, duration time.Duration) {
	if !slices.Contains(knownMethods, method) {
		method = "other"
	}

	m.requests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
	m.duration.WithLabelValues(method, route).Observe(duration.Seconds())
}

// Handler serves the metrics in the text format of Prometheus.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// LoadAddr reads METRICS_ADDR, like ":9090" or "127.0.0.1:9090". Empty means
// that no metrics are served.
func LoadAddr(getenv func(string) string) (string, error) {
	addr := strings.TrimSpace(getenv("METRICS_ADDR"))
	if addr == "" {
		return "", nil
	}

	_, port, err := net.SplitHostPort(addr)
	if err == nil {
		_, err = strconv.ParseUint(port, 10, 16)
	}
	if err != nil {
		return "", fmt.Errorf("METRICS_ADDR: must be host:port or :port (got %q)", addr)
	}

	return addr, nil
}

// Start serves GET /metrics on addr, a port apart from the public API, until
// stop is called. stop waits for the server to close. With an empty addr
// nothing starts and the returned address is nil.
//
// It does not follow the stop signal of the program on purpose: the metrics
// stay up while the last requests and jobs finish.
//
// It listens before returning, so a port in use stops the program at startup.
func (m *Metrics) Start(addr string) (net.Addr, func(), error) {
	if addr == "" {
		return nil, func() {}, nil
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, fmt.Errorf("listen for the metrics on %s: %w", addr, err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /metrics", m.Handler())
	srv := platform.NewServer(addr, mux)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	go func() {
		defer close(done)

		// A broken metrics server is reported and does not take the API down.
		if err := platform.Serve(ctx, srv, ln); err != nil {
			slog.ErrorContext(ctx, "the metrics server failed", "error", err)
		}
	}()

	stop := func() {
		cancel()
		<-done
	}

	return ln.Addr(), stop, nil
}
