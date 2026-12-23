package analyze_test

import (
	"strings"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
)

func TestLoadConfigDailyAskLimit(t *testing.T) {
	load := func(value string) (analyze.Config, error) {
		return analyze.LoadConfig(func(name string) string {
			if name == "LLM_DAILY_ASK_LIMIT" {
				return value
			}

			return ""
		})
	}

	for value, want := range map[string]int{"": 20, "0": 0, "10": 10} {
		if cfg, err := load(value); err != nil || cfg.DailyAskLimit != want {
			t.Errorf("%q: got %d (err %v), want %d", value, cfg.DailyAskLimit, err, want)
		}
	}
	for _, bad := range []string{"-1", "many", "1000000"} {
		if _, err := load(bad); err == nil || !strings.Contains(err.Error(), "LLM_DAILY_ASK_LIMIT") {
			t.Errorf("%q must be refused, got %v", bad, err)
		}
	}
}

func TestBudgetRefusesABadAskLimit(t *testing.T) {
	if _, err := analyze.NewBudget(nil, 20, analyze.WithAskLimit(-1)); err == nil {
		t.Fatal("expected an error")
	}
}
