package jobs_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
	"github.com/pitercoding/aktenlens/backend/internal/store"
)

// world is one tenant with one user, in a fresh database.
type world struct {
	pool     *pgxpool.Pool
	q        *store.Queries
	tenantID uuid.UUID
	userID   uuid.UUID
	seed     byte
}

func newWorld(t *testing.T) *world {
	t.Helper()

	pool := testdb.NewPool(t)
	q := store.New(pool)
	ctx := context.Background()

	tenant, err := q.CreateTenant(ctx, "Acme GmbH")
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	user, err := q.CreateUser(ctx, store.CreateUserParams{Email: "alice@example.com", PasswordHash: "hash"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	return &world{pool: pool, q: q, tenantID: tenant.ID, userID: user.ID}
}

// newDocument inserts a document (each one with its own content hash).
func (w *world) newDocument(t *testing.T) uuid.UUID {
	t.Helper()

	w.seed++
	id := uuid.New()

	_, err := w.q.CreateDocument(context.Background(), store.CreateDocumentParams{
		ID:         id,
		TenantID:   w.tenantID,
		UploadedBy: w.userID,
		Filename:   "contract.pdf",
		StorageKey: w.tenantID.String() + "/" + id.String(),
		Sha256:     bytes.Repeat([]byte{w.seed}, 32),
		SizeBytes:  1024,
	})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}

	return id
}

// enqueue creates an extract_text job for a new document.
func (w *world) enqueue(t *testing.T) uuid.UUID {
	t.Helper()

	docID := w.newDocument(t)

	created, err := jobs.Enqueue(context.Background(), w.q, jobs.EnqueueInput{
		TenantID:   w.tenantID,
		DocumentID: docID,
		Kind:       jobs.KindExtractText,
	})
	if err != nil || !created {
		t.Fatalf("enqueue: created=%v err=%v", created, err)
	}

	return docID
}

// stored reads the job straight from the table, to check what the queue wrote.
func (w *world) stored(t *testing.T, id uuid.UUID) store.Job {
	t.Helper()

	job, err := w.q.GetJob(context.Background(), store.GetJobParams{TenantID: w.tenantID, ID: id})
	if err != nil {
		t.Fatalf("get job: %v", err)
	}

	return job
}

func TestEnqueue(t *testing.T) {
	ctx := context.Background()

	t.Run("creates a queued job for the document", func(t *testing.T) {
		w := newWorld(t)
		docID := w.newDocument(t)

		created, err := jobs.Enqueue(ctx, w.q, jobs.EnqueueInput{
			TenantID: w.tenantID, DocumentID: docID, Kind: jobs.KindExtractText,
		})
		if err != nil || !created {
			t.Fatalf("expected a new job, got created=%v err=%v", created, err)
		}

		job, err := jobs.NewQueue(w.pool).Claim(ctx)
		if err != nil {
			t.Fatalf("claim: %v", err)
		}
		if job.DocumentID != docID || job.TenantID != w.tenantID || job.Kind != jobs.KindExtractText {
			t.Fatalf("the job points to the wrong things: %+v", job)
		}
	})

	// Idempotency: asking twice for the same work is not an error and does not
	// create a second job.
	t.Run("the same work twice creates one job", func(t *testing.T) {
		w := newWorld(t)
		docID := w.newDocument(t)
		in := jobs.EnqueueInput{TenantID: w.tenantID, DocumentID: docID, Kind: jobs.KindExtractText}

		if created, err := jobs.Enqueue(ctx, w.q, in); err != nil || !created {
			t.Fatalf("first call: created=%v err=%v", created, err)
		}

		created, err := jobs.Enqueue(ctx, w.q, in)
		if err != nil || created {
			t.Fatalf("second call must say \"already exists\", got created=%v err=%v", created, err)
		}

		var n int
		if err := w.pool.QueryRow(ctx, `SELECT count(*) FROM jobs`).Scan(&n); err != nil || n != 1 {
			t.Fatalf("expected 1 job, got %d (err %v)", n, err)
		}
	})

	t.Run("an unknown kind is refused", func(t *testing.T) {
		w := newWorld(t)

		_, err := jobs.Enqueue(ctx, w.q, jobs.EnqueueInput{
			TenantID: w.tenantID, DocumentID: w.newDocument(t), Kind: "delete_everything",
		})

		if !errors.Is(err, jobs.ErrInvalidKind) {
			t.Fatalf("expected ErrInvalidKind, got %v", err)
		}
	})

	// The upload (next PR) will enqueue inside its own transaction: if the
	// transaction is rolled back, the job must disappear with it.
	t.Run("inside a transaction, a rollback removes the job", func(t *testing.T) {
		w := newWorld(t)
		docID := w.newDocument(t)

		tx, err := w.pool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		created, err := jobs.Enqueue(ctx, w.q.WithTx(tx), jobs.EnqueueInput{
			TenantID: w.tenantID, DocumentID: docID, Kind: jobs.KindExtractText,
		})
		if err != nil || !created {
			t.Fatalf("enqueue in tx: created=%v err=%v", created, err)
		}
		if err := tx.Rollback(ctx); err != nil {
			t.Fatalf("rollback: %v", err)
		}

		var n int
		if err := w.pool.QueryRow(ctx, `SELECT count(*) FROM jobs`).Scan(&n); err != nil || n != 0 {
			t.Fatalf("expected no job after the rollback, got %d (err %v)", n, err)
		}
	})
}

func TestClaim(t *testing.T) {
	ctx := context.Background()

	t.Run("an empty queue gives ErrEmpty", func(t *testing.T) {
		w := newWorld(t)

		_, err := jobs.NewQueue(w.pool).Claim(ctx)

		if !errors.Is(err, jobs.ErrEmpty) {
			t.Fatalf("expected ErrEmpty, got %v", err)
		}
	})

	t.Run("the claimed job knows its attempt", func(t *testing.T) {
		w := newWorld(t)
		w.enqueue(t)

		job, err := jobs.NewQueue(w.pool).Claim(ctx)
		if err != nil {
			t.Fatalf("claim: %v", err)
		}
		if job.Attempt != 1 || job.MaxAttempts != 5 {
			t.Fatalf("expected attempt 1 of 5, got %d of %d", job.Attempt, job.MaxAttempts)
		}
	})
}

// The central test of the phase: many workers fight for the same jobs, and
// each job must be taken by exactly one of them. Run it with -race.
func TestClaimNeverGivesTheSameJobTwice(t *testing.T) {
	const (
		totalJobs = 40
		workers   = 8
	)

	ctx := context.Background()
	w := newWorld(t)
	for range totalJobs {
		w.enqueue(t)
	}

	queue := jobs.NewQueue(w.pool)

	var (
		mu      sync.Mutex
		claimed = map[uuid.UUID]int{} // job id -> how many times it was taken
		wg      sync.WaitGroup
	)

	for range workers {
		wg.Go(func() {
			for {
				job, err := queue.Claim(ctx)
				if errors.Is(err, jobs.ErrEmpty) {
					return
				}
				if err != nil {
					t.Errorf("claim: %v", err)

					return
				}

				mu.Lock()
				claimed[job.ID]++
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	if len(claimed) != totalJobs {
		t.Fatalf("expected %d different jobs taken, got %d", totalJobs, len(claimed))
	}
	for id, times := range claimed {
		if times != 1 {
			t.Fatalf("job %s was taken %d times", id, times)
		}
	}
}

func TestComplete(t *testing.T) {
	ctx := context.Background()

	t.Run("marks the job succeeded", func(t *testing.T) {
		w := newWorld(t)
		w.enqueue(t)
		queue := jobs.NewQueue(w.pool)
		job, _ := queue.Claim(ctx)

		if err := queue.Complete(ctx, job); err != nil {
			t.Fatalf("complete: %v", err)
		}

		if got := w.stored(t, job.ID); got.Status != "succeeded" || got.LockedAt != nil {
			t.Fatalf("expected succeeded and unlocked, got %+v", got)
		}
	})

	t.Run("a job that is no longer running gives ErrNotRunning", func(t *testing.T) {
		w := newWorld(t)
		w.enqueue(t)
		queue := jobs.NewQueue(w.pool)
		job, _ := queue.Claim(ctx)
		if err := queue.Complete(ctx, job); err != nil {
			t.Fatalf("first complete: %v", err)
		}

		err := queue.Complete(ctx, job)

		if !errors.Is(err, jobs.ErrNotRunning) {
			t.Fatalf("expected ErrNotRunning, got %v", err)
		}
	})
}

func TestFail(t *testing.T) {
	ctx := context.Background()

	t.Run("a first failure retries after the backoff", func(t *testing.T) {
		w := newWorld(t)
		w.enqueue(t)

		now := time.Now()
		queue := jobs.NewQueue(w.pool,
			jobs.WithClock(func() time.Time { return now }),
			jobs.WithRandom(func() float64 { return 1 }), // the longest wait
		)
		job, _ := queue.Claim(ctx)

		if err := queue.Fail(ctx, job, errors.New("pdftotext timed out")); err != nil {
			t.Fatalf("fail: %v", err)
		}

		got := w.stored(t, job.ID)
		if got.Status != "queued" || got.LockedAt != nil {
			t.Fatalf("expected queued and unlocked, got %+v", got)
		}
		if got.LastError == nil || *got.LastError != "pdftotext timed out" {
			t.Fatalf("expected the reason to be saved, got %v", got.LastError)
		}

		want := now.Add(jobs.Backoff(1, 1))
		if diff := got.RunAfter.Sub(want).Abs(); diff > time.Millisecond {
			t.Fatalf("expected run_after %s, got %s", want, got.RunAfter)
		}
	})

	t.Run("after the last attempt the job is dead", func(t *testing.T) {
		w := newWorld(t)
		w.enqueue(t)

		// The clock is in the past, so every retry is ready to run at once.
		past := time.Now().Add(-time.Hour)
		queue := jobs.NewQueue(w.pool, jobs.WithClock(func() time.Time { return past }))

		var job jobs.Job
		for attempt := 1; attempt <= 5; attempt++ {
			var err error
			if job, err = queue.Claim(ctx); err != nil {
				t.Fatalf("claim %d: %v", attempt, err)
			}
			if job.Attempt != attempt {
				t.Fatalf("expected attempt %d, got %d", attempt, job.Attempt)
			}
			if err := queue.Fail(ctx, job, errors.New("boom")); err != nil {
				t.Fatalf("fail %d: %v", attempt, err)
			}

			want := "queued"
			if attempt == 5 {
				want = "dead"
			}
			if got := w.stored(t, job.ID); got.Status != want {
				t.Fatalf("after failure %d expected %s, got %s", attempt, want, got.Status)
			}
		}

		if _, err := queue.Claim(ctx); !errors.Is(err, jobs.ErrEmpty) {
			t.Fatalf("a dead job must never be claimed again, got %v", err)
		}
	})

	// Some errors can never get better by trying again (a corrupt PDF). Those
	// go straight to dead.
	t.Run("a permanent error kills the job at once", func(t *testing.T) {
		w := newWorld(t)
		w.enqueue(t)
		queue := jobs.NewQueue(w.pool)
		job, _ := queue.Claim(ctx)

		err := queue.Fail(ctx, job, fmt.Errorf("the PDF is corrupt: %w", jobs.ErrPermanent))
		if err != nil {
			t.Fatalf("fail: %v", err)
		}

		got := w.stored(t, job.ID)
		if got.Status != "dead" || got.Attempts != 1 {
			t.Fatalf("expected dead after 1 attempt, got %+v", got)
		}
		if got.LastError == nil || !strings.Contains(*got.LastError, "the PDF is corrupt") {
			t.Fatalf("expected the reason, got %v", got.LastError)
		}
	})

	// The reason comes from outside code (tools, libraries). The table accepts
	// at most 500 characters and no NUL byte, so Fail must clean it instead of
	// failing and losing the job.
	t.Run("a long or odd error message is cleaned, not rejected", func(t *testing.T) {
		w := newWorld(t)
		w.enqueue(t)
		queue := jobs.NewQueue(w.pool)
		job, _ := queue.Claim(ctx)

		err := queue.Fail(ctx, job, errors.New("bad\x00byte "+strings.Repeat("é", 800)))
		if err != nil {
			t.Fatalf("fail: %v", err)
		}

		got := w.stored(t, job.ID)
		if got.LastError == nil || len([]rune(*got.LastError)) > 500 || strings.ContainsRune(*got.LastError, 0) {
			t.Fatalf("expected a clean message of at most 500 characters, got %v", got.LastError)
		}
	})

	t.Run("a job that is no longer running gives ErrNotRunning", func(t *testing.T) {
		w := newWorld(t)
		w.enqueue(t)
		queue := jobs.NewQueue(w.pool)
		job, _ := queue.Claim(ctx)
		if err := queue.Complete(ctx, job); err != nil {
			t.Fatalf("complete: %v", err)
		}

		err := queue.Fail(ctx, job, errors.New("late"))

		if !errors.Is(err, jobs.ErrNotRunning) {
			t.Fatalf("expected ErrNotRunning, got %v", err)
		}
	})
}

func TestReapStale(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	w.enqueue(t)
	w.enqueue(t)

	queue := jobs.NewQueue(w.pool, jobs.WithStaleAfter(10*time.Minute))
	stuck, _ := queue.Claim(ctx) // its worker "died": nobody finishes it
	fresh, _ := queue.Claim(ctx) // still being worked on

	_, err := w.pool.Exec(ctx, `UPDATE jobs SET locked_at = $1 WHERE id = $2`, time.Now().Add(-time.Hour), stuck.ID)
	if err != nil {
		t.Fatalf("age the lock: %v", err)
	}

	n, err := queue.ReapStale(ctx)
	if err != nil || n != 1 {
		t.Fatalf("expected 1 job recovered, got %d (err %v)", n, err)
	}

	if got := w.stored(t, stuck.ID); got.Status != "queued" {
		t.Fatalf("the stuck job must go back to the queue, got %s", got.Status)
	}
	if got := w.stored(t, fresh.ID); got.Status != "running" {
		t.Fatalf("the fresh job must be left alone, got %s", got.Status)
	}

	again, err := queue.Claim(ctx)
	if err != nil || again.ID != stuck.ID {
		t.Fatalf("expected the recovered job to be claimable, got %+v (err %v)", again, err)
	}
}
