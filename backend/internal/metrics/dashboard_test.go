package metrics_test

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/metrics"
)

const dashboardPath = "../../../deploy/observability/grafana/dashboards/aktenlens.json"

// A renamed metric does not break any build: its panel just stays empty. This
// test is what notices.
func TestDashboardOnlyUsesMetricsThatExist(t *testing.T) {
	raw, err := os.ReadFile(dashboardPath)
	if err != nil {
		t.Fatalf("read the dashboard: %v", err)
	}

	var dashboard struct {
		Panels []struct {
			Title   string `json:"title"`
			Targets []struct {
				Expr string `json:"expr"`
			} `json:"targets"`
		} `json:"panels"`
	}
	if err := json.Unmarshal(raw, &dashboard); err != nil {
		t.Fatalf("the dashboard is not valid JSON: %v", err)
	}
	if len(dashboard.Panels) == 0 {
		t.Fatal("the dashboard has no panels")
	}

	// One observation of each kind, so that every metric shows up in a scrape.
	m := metrics.New()
	m.ObserveRequest(context.Background(), "GET", "GET /x", 200, time.Millisecond)
	m.ObserveJob("embed", "succeeded", time.Second)
	m.RegisterQueue(func(context.Context) ([]jobs.Count, error) {
		return []jobs.Count{{Kind: "embed", Status: "queued"}}, nil
	})
	exposed := scrape(t, m)

	name := regexp.MustCompile(`aktenlens_[a-z_]+`)

	for _, panel := range dashboard.Panels {
		if len(panel.Targets) == 0 {
			t.Errorf("%q has no query", panel.Title)
		}
		for _, target := range panel.Targets {
			for _, metric := range name.FindAllString(target.Expr, -1) {
				if !strings.Contains(exposed, "\n"+metric+"{") {
					t.Errorf("%q uses %s, which the application does not expose", panel.Title, metric)
				}
			}
		}
	}
}

// A series that is born with the value 1 hides that first increment from
// rate() and increase(). Starting at zero keeps it.
func TestJobCountersStartAtZero(t *testing.T) {
	text := scrape(t, metrics.New())

	for _, kind := range []string{"extract_text", "analyze", "embed"} {
		for _, result := range []string{"succeeded", "retried", "dead"} {
			requireLine(t, text, `aktenlens_jobs_processed_total{kind="`+kind+`",result="`+result+`"} 0`)
		}
	}
}
