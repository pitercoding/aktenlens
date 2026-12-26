package metrics

import (
	"context"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/pitercoding/aktenlens/backend/internal/jobs"
)

// queueTimeout limits the query of one scrape: a slow database must not make
// Prometheus give up on every other metric.
const queueTimeout = 2 * time.Second

// ObserveJob records one attempt of a job. It has the shape of a
// worker.JobObserver.
func (m *Metrics) ObserveJob(kind, result string, duration time.Duration) {
	m.jobs.WithLabelValues(kind, result).Inc()
	m.jobDuration.WithLabelValues(kind).Observe(duration.Seconds())
}

// RegisterQueue adds the size of the queue (aktenlens_jobs). count is called at
// every scrape: the truth is in the database, so nothing is kept in memory. It
// must be called only once.
func (m *Metrics) RegisterQueue(count func(context.Context) ([]jobs.Count, error)) {
	m.registry.MustRegister(queueCollector{
		count: count,
		desc: prometheus.NewDesc(namespace+"_jobs",
			"Background jobs waiting, running or dead.", []string{"kind", "status"}, nil),
	})
}

// queueCollector is a prometheus.Collector: it produces its values when asked.
type queueCollector struct {
	count func(context.Context) ([]jobs.Count, error)
	desc  *prometheus.Desc
}

// Describe says which metric Collect produces.
func (c queueCollector) Describe(ch chan<- *prometheus.Desc) { ch <- c.desc }

// Collect reads the queue. On failure it only logs: the gap in the graph shows
// the problem, and the rest of the scrape still works.
func (c queueCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), queueTimeout)
	defer cancel()

	counts, err := c.count(ctx)
	if err != nil {
		slog.WarnContext(ctx, "metrics: could not count the jobs", "error", err)

		return
	}

	for _, n := range counts {
		ch <- prometheus.MustNewConstMetric(c.desc, prometheus.GaugeValue, float64(n.Total), n.Kind, n.Status)
	}
}
