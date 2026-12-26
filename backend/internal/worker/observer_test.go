package worker_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/worker"
)

func TestPoolTellsTheObserverHowEachJobEnded(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		want string
	}{
		{"success", nil, worker.ResultSucceeded},
		{"a failure that will be tried again", errors.New("storage is down"), worker.ResultRetried},
		{"a failure that kills the job", fmt.Errorf("corrupt file: %w", jobs.ErrPermanent), worker.ResultDead},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.enqueue(t, w.upload(t), jobs.KindExtractText)

			var mu sync.Mutex
			var seen []string
			observe := func(kind, result string, duration time.Duration) {
				mu.Lock()
				defer mu.Unlock()

				if duration <= 0 {
					t.Errorf("duration = %s", duration)
				}
				seen = append(seen, kind+" "+result)
			}

			h := worker.HandlerFunc(func(context.Context, jobs.Job) error {
				// So that the duration is above the resolution of the clock.
				time.Sleep(2 * time.Millisecond)

				return tt.err
			})
			cancel, done := run(w.newPool(t, h, worker.WithJobObserver(observe)))
			defer cancel()

			eventually(t, "the observer to be told", func() bool {
				mu.Lock()
				defer mu.Unlock()

				return len(seen) > 0
			})
			cancel()
			waitDone(t, done)

			if want := jobs.KindExtractText + " " + tt.want; len(seen) != 1 || seen[0] != want {
				t.Errorf("got %v, want [%s]", seen, want)
			}
		})
	}
}
