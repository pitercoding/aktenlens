package metrics_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/metrics"
)

func TestObserveJob(t *testing.T) {
	m := metrics.New()

	m.ObserveJob("analyze", "succeeded", 3*time.Second)
	m.ObserveJob("analyze", "dead", time.Second)

	text := scrape(t, m)

	requireLine(t, text, `aktenlens_jobs_processed_total{kind="analyze",result="succeeded"} 1`)
	requireLine(t, text, `aktenlens_jobs_processed_total{kind="analyze",result="dead"} 1`)
	requireLine(t, text, `aktenlens_job_duration_seconds_count{kind="analyze"} 2`)
}

func TestRegisterQueue(t *testing.T) {
	t.Run("the queue is read at each scrape, with a time limit", func(t *testing.T) {
		m := metrics.New()
		var queued int64

		m.RegisterQueue(func(ctx context.Context) ([]jobs.Count, error) {
			if _, ok := ctx.Deadline(); !ok {
				t.Error("a scrape must not wait forever for the database")
			}
			queued++

			return []jobs.Count{{Kind: "analyze", Status: "queued", Total: queued}}, nil
		})

		requireLine(t, scrape(t, m), `aktenlens_jobs{kind="analyze",status="queued"} 1`)
		requireLine(t, scrape(t, m), `aktenlens_jobs{kind="analyze",status="queued"} 2`)
	})

	t.Run("a database problem hides the queue, not the other metrics", func(t *testing.T) {
		m := metrics.New()
		m.RegisterQueue(func(context.Context) ([]jobs.Count, error) {
			return nil, errors.New("database is down")
		})

		text := scrape(t, m)

		if strings.Contains(text, "aktenlens_jobs{") {
			t.Error("no queue numbers were expected")
		}
		if !strings.Contains(text, "go_goroutines ") {
			t.Error("the other metrics must still be there")
		}
	})
}
