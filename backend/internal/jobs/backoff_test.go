package jobs

import (
	"testing"
	"time"
)

func TestBackoff(t *testing.T) {
	// rnd is the "dice": 0 gives the shortest wait, a value just below 1 the
	// longest. The wait is always between half of the base and the full base.
	tests := []struct {
		name    string
		attempt int
		rnd     float64
		want    time.Duration
	}{
		{"first failure, shortest", 1, 0, 15 * time.Second},
		{"first failure, longest", 1, 1, 30 * time.Second},
		{"first failure, middle", 1, 0.5, 22500 * time.Millisecond},
		{"second failure doubles", 2, 1, time.Minute},
		{"third failure doubles again", 3, 1, 2 * time.Minute},
		{"fourth failure", 4, 1, 4 * time.Minute},
		{"grows until the cap", 8, 1, 30 * time.Minute},
		{"never goes above the cap", 20, 1, 30 * time.Minute},
		{"a huge attempt does not overflow", 1000, 1, 30 * time.Minute},
		{"attempt 0 is treated as the first", 0, 1, 30 * time.Second},
		{"a negative attempt is treated as the first", -3, 1, 30 * time.Second},
		{"a dice below 0 is treated as 0", 1, -5, 15 * time.Second},
		{"a dice above 1 is treated as 1", 1, 7, 30 * time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Backoff(tt.attempt, tt.rnd); got != tt.want {
				t.Fatalf("Backoff(%d, %v) = %s, want %s", tt.attempt, tt.rnd, got, tt.want)
			}
		})
	}
}

// The wait never shrinks as the attempts grow (with the same dice).
func TestBackoffNeverShrinks(t *testing.T) {
	previous := time.Duration(0)

	for attempt := 1; attempt <= 30; attempt++ {
		got := Backoff(attempt, 1)
		if got < previous {
			t.Fatalf("attempt %d waits %s, less than the %s before it", attempt, got, previous)
		}

		previous = got
	}
}
