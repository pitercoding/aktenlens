// Package jobs is the work queue. A job says "do this to that document"; a
// worker takes it, does it, and reports success or failure. The queue lives in
// the "jobs" table of PostgreSQL: there is no other broker.
package jobs

import "time"

const (
	// baseDelay is the longest wait after the first failure.
	baseDelay = 30 * time.Second

	// maxDelay stops the wait from growing without limit.
	maxDelay = 30 * time.Minute
)

// Backoff says how long to wait before trying a failed job again.
//
// The wait doubles on each failure (30 s, 1 min, 2 min, 4 min...) up to
// maxDelay. Why wait longer each time: if something is broken (a tool, the
// storage), trying again at once only makes it worse.
//
// rnd is a number from 0 to 1 that adds "jitter": the real wait is somewhere
// between half and the whole of the doubled value. Without it, many jobs that
// failed together would all come back at the same second. The caller passes
// the number, so a test can fix it and get an exact answer.
//
// attempt is the number of the attempt that just failed, starting at 1.
func Backoff(attempt int, rnd float64) time.Duration {
	attempt = max(attempt, 1)
	rnd = min(max(rnd, 0), 1)

	// Double step by step and stop at the cap, so a huge attempt number
	// cannot overflow the Duration.
	base := baseDelay
	for i := 1; i < attempt && base < maxDelay; i++ {
		base *= 2
	}
	base = min(base, maxDelay)

	half := base / 2

	return half + time.Duration(float64(half)*rnd)
}
