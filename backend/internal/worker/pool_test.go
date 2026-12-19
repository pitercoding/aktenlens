package worker_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/worker"
)

// quiet is a logger that prints nothing, so test output stays readable.
var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// enqueue puts a job of the given kind for the document in the queue.
func (w *world) enqueue(t *testing.T, doc store.Document, kind string) {
	t.Helper()

	created, err := jobs.Enqueue(context.Background(), w.q, jobs.EnqueueInput{
		TenantID: w.tenantID, DocumentID: doc.ID, Kind: kind,
	})
	if err != nil || !created {
		t.Fatalf("enqueue: created=%v err=%v", created, err)
	}
}

// jobOf reads the (only) job of a document.
func (w *world) jobOf(t *testing.T, documentID uuid.UUID) store.Job {
	t.Helper()
	ctx := context.Background()

	var id uuid.UUID
	if err := w.pool.QueryRow(ctx, `SELECT id FROM jobs WHERE document_id = $1`, documentID).Scan(&id); err != nil {
		t.Fatalf("find the job: %v", err)
	}

	job, err := w.q.GetJob(ctx, store.GetJobParams{TenantID: w.tenantID, ID: id})
	if err != nil {
		t.Fatalf("get job: %v", err)
	}

	return job
}

// newPool builds a fast pool for tests, with the extract_text kind handled by h.
func (w *world) newPool(t *testing.T, h worker.Handler, opts ...worker.PoolOption) *worker.Pool {
	t.Helper()

	opts = append([]worker.PoolOption{
		worker.WithPollInterval(10 * time.Millisecond),
		worker.WithReapInterval(20 * time.Millisecond),
		worker.WithLogger(quiet),
	}, opts...)

	pool, err := worker.NewPool(jobs.NewQueue(w.pool), map[string]worker.Handler{jobs.KindExtractText: h}, opts...)
	if err != nil {
		t.Fatalf("new pool: %v", err)
	}

	return pool
}

// run starts the pool in the background. cancel asks it to stop; done closes
// when Run has returned.
func run(pool *worker.Pool) (cancel func(), done <-chan struct{}) {
	ctx, cancelCtx := context.WithCancel(context.Background())
	finished := make(chan struct{})

	go func() {
		defer close(finished)
		pool.Run(ctx)
	}()

	return cancelCtx, finished
}

// eventually waits until cond is true, or fails the test.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("timed out waiting for: %s", what)
}

// waitDone fails the test if the pool does not stop in time.
func waitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the pool did not stop")
	}
}

// recorder is a handler that remembers how many times each document was handled.
type recorder struct {
	mu    sync.Mutex
	calls map[uuid.UUID]int
}

func newRecorder() *recorder { return &recorder{calls: map[uuid.UUID]int{}} }

func (r *recorder) Handle(_ context.Context, job jobs.Job) error {
	r.mu.Lock()
	r.calls[job.DocumentID]++
	r.mu.Unlock()

	return nil
}

func (r *recorder) count(id uuid.UUID) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.calls[id]
}

func (r *recorder) total() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	return len(r.calls)
}

func TestPoolProcessesTheQueue(t *testing.T) {
	const documents = 12

	w := newWorld(t)
	var docs []store.Document
	for range documents {
		doc := w.upload(t)
		w.enqueue(t, doc, jobs.KindExtractText)
		docs = append(docs, doc)
	}

	rec := newRecorder()
	cancel, done := run(w.newPool(t, rec, worker.WithConcurrency(4)))
	defer cancel()

	eventually(t, "every job to be done", func() bool {
		for _, doc := range docs {
			if w.jobOf(t, doc.ID).Status != "succeeded" {
				return false
			}
		}

		return true
	})
	cancel()
	waitDone(t, done)

	// Four workers fought for twelve jobs: each was handled exactly once.
	for _, doc := range docs {
		if n := rec.count(doc.ID); n != 1 {
			t.Fatalf("document %s was handled %d times", doc.ID, n)
		}
	}
}

func TestPoolReportsFailures(t *testing.T) {
	t.Run("a plain error is retried later", func(t *testing.T) {
		w := newWorld(t)
		doc := w.upload(t)
		w.enqueue(t, doc, jobs.KindExtractText)

		h := worker.HandlerFunc(func(context.Context, jobs.Job) error { return errors.New("storage is down") })
		cancel, done := run(w.newPool(t, h))
		defer cancel()

		eventually(t, "the job to be put back in the queue", func() bool {
			j := w.jobOf(t, doc.ID)
			return j.Status == "queued" && j.Attempts == 1
		})
		cancel()
		waitDone(t, done)

		got := w.jobOf(t, doc.ID)
		if got.LastError == nil || *got.LastError != "storage is down" {
			t.Fatalf("expected the reason to be saved, got %v", got.LastError)
		}
		if !got.RunAfter.After(time.Now()) {
			t.Fatalf("the retry must wait for the backoff, run_after is %s", got.RunAfter)
		}
	})

	t.Run("a permanent error kills the job", func(t *testing.T) {
		w := newWorld(t)
		doc := w.upload(t)
		w.enqueue(t, doc, jobs.KindExtractText)

		h := worker.HandlerFunc(func(context.Context, jobs.Job) error {
			return fmt.Errorf("corrupt: %w", jobs.ErrPermanent)
		})
		cancel, done := run(w.newPool(t, h))
		defer cancel()

		eventually(t, "the job to be dead", func() bool { return w.jobOf(t, doc.ID).Status == "dead" })
		cancel()
		waitDone(t, done)
	})

	t.Run("a kind with no handler kills the job", func(t *testing.T) {
		w := newWorld(t)
		doc := w.upload(t)
		w.enqueue(t, doc, jobs.KindAnalyze) // the pool only handles extract_text

		cancel, done := run(w.newPool(t, newRecorder()))
		defer cancel()

		eventually(t, "the job to be dead", func() bool { return w.jobOf(t, doc.ID).Status == "dead" })
		cancel()
		waitDone(t, done)

		if got := w.jobOf(t, doc.ID); got.LastError == nil || *got.LastError == "" {
			t.Fatalf("the reason must say what is missing, got %v", got.LastError)
		}
	})

	// A bug in one handler must not take the whole worker down.
	t.Run("a panic fails that job and the pool keeps working", func(t *testing.T) {
		w := newWorld(t)
		bad := w.upload(t)
		good := w.upload(t)
		w.enqueue(t, bad, jobs.KindExtractText)
		w.enqueue(t, good, jobs.KindExtractText)

		h := worker.HandlerFunc(func(_ context.Context, job jobs.Job) error {
			if job.DocumentID == bad.ID {
				panic("something unexpected")
			}

			return nil
		})
		cancel, done := run(w.newPool(t, h, worker.WithConcurrency(1)))
		defer cancel()

		eventually(t, "the good job to be done and the bad one retried", func() bool {
			b := w.jobOf(t, bad.ID)
			return w.jobOf(t, good.ID).Status == "succeeded" && b.Status == "queued" && b.Attempts == 1
		})
		cancel()
		waitDone(t, done)
	})
}

// Stopping the pool must not lose work: the job in progress is finished, and no
// new job is started.
func TestPoolGracefulShutdown(t *testing.T) {
	t.Run("the running job is finished before the pool stops", func(t *testing.T) {
		w := newWorld(t)
		doc := w.upload(t)
		w.enqueue(t, doc, jobs.KindExtractText)

		started, release := make(chan struct{}), make(chan struct{})
		h := worker.HandlerFunc(func(context.Context, jobs.Job) error {
			close(started)
			<-release

			return nil
		})
		cancel, done := run(w.newPool(t, h))
		defer cancel()

		<-started
		cancel() // shutdown while the job is running

		select {
		case <-done:
			t.Fatal("the pool stopped while a job was still running")
		case <-time.After(200 * time.Millisecond):
		}

		close(release)
		waitDone(t, done)

		if got := w.jobOf(t, doc.ID).Status; got != "succeeded" {
			t.Fatalf("the job must be reported as done, got %q", got)
		}
	})

	t.Run("no new job is started after the stop", func(t *testing.T) {
		w := newWorld(t)
		first, second := w.upload(t), w.upload(t)
		w.enqueue(t, first, jobs.KindExtractText)
		w.enqueue(t, second, jobs.KindExtractText)

		started, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		rec := newRecorder()
		h := worker.HandlerFunc(func(ctx context.Context, job jobs.Job) error {
			once.Do(func() { close(started) })
			<-release

			return rec.Handle(ctx, job)
		})
		cancel, done := run(w.newPool(t, h, worker.WithConcurrency(1)))
		defer cancel()

		<-started
		cancel()
		close(release)
		waitDone(t, done)

		if rec.total() != 1 {
			t.Fatalf("expected exactly 1 job handled, got %d", rec.total())
		}
		queued := 0
		for _, doc := range []store.Document{first, second} {
			if w.jobOf(t, doc.ID).Status == "queued" {
				queued++
			}
		}
		if queued != 1 {
			t.Fatalf("expected 1 job left in the queue, got %d", queued)
		}
	})

	// Past the grace time the job is cut. It is not reported as failed: it stays
	// "running" and the stale job recovery takes it back later.
	t.Run("a job that outlives the grace time is cut and left for the recovery", func(t *testing.T) {
		w := newWorld(t)
		doc := w.upload(t)
		w.enqueue(t, doc, jobs.KindExtractText)

		started := make(chan struct{})
		h := worker.HandlerFunc(func(ctx context.Context, _ jobs.Job) error {
			close(started)
			<-ctx.Done() // never finishes by itself

			return ctx.Err()
		})
		cancel, done := run(w.newPool(t, h, worker.WithGrace(50*time.Millisecond)))
		defer cancel()

		<-started
		cancel()
		waitDone(t, done)

		if got := w.jobOf(t, doc.ID).Status; got != "running" {
			t.Fatalf("a cut job must stay running for the recovery, got %q", got)
		}
	})

	t.Run("an idle pool stops at once", func(t *testing.T) {
		w := newWorld(t)
		cancel, done := run(w.newPool(t, newRecorder()))

		cancel()
		waitDone(t, done)
	})
}

// A worker that dies leaves its job "running" forever. The pool takes it back.
func TestPoolRecoversStuckJobs(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	doc := w.upload(t)
	w.enqueue(t, doc, jobs.KindExtractText)

	// Another worker takes the job and dies: nobody finishes it.
	if _, err := jobs.NewQueue(w.pool).Claim(ctx); err != nil {
		t.Fatalf("claim: %v", err)
	}
	_, err := w.pool.Exec(ctx, `UPDATE jobs SET locked_at = $1`, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("age the lock: %v", err)
	}

	rec := newRecorder()
	cancel, done := run(w.newPool(t, rec))
	defer cancel()

	eventually(t, "the stuck job to be recovered and done", func() bool {
		return w.jobOf(t, doc.ID).Status == "succeeded"
	})
	cancel()
	waitDone(t, done)

	if n := rec.count(doc.ID); n != 1 {
		t.Fatalf("expected the job to be handled once, got %d", n)
	}
}

func TestNewPoolRefusesBadSettings(t *testing.T) {
	w := newWorld(t)
	queue := jobs.NewQueue(w.pool)
	handlers := map[string]worker.Handler{jobs.KindExtractText: newRecorder()}

	tests := []struct {
		name     string
		queue    *jobs.Queue
		handlers map[string]worker.Handler
		opts     []worker.PoolOption
	}{
		{"no queue", nil, handlers, nil},
		{"no handlers", queue, nil, nil},
		{"a nil handler", queue, map[string]worker.Handler{jobs.KindExtractText: nil}, nil},
		{"zero workers", queue, handlers, []worker.PoolOption{worker.WithConcurrency(0)}},
		{"no poll interval", queue, handlers, []worker.PoolOption{worker.WithPollInterval(0)}},
		{"no reap interval", queue, handlers, []worker.PoolOption{worker.WithReapInterval(0)}},
		{"a negative grace time", queue, handlers, []worker.PoolOption{worker.WithGrace(-time.Second)}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := worker.NewPool(tt.queue, tt.handlers, tt.opts...); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}
