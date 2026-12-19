package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
	"github.com/pitercoding/aktenlens/backend/internal/store"
)

// enqueue puts an extract_text job for the document in the queue.
func enqueue(t *testing.T, q *store.Queries, tenantID, documentID uuid.UUID) store.Job {
	t.Helper()

	job, err := q.EnqueueJob(context.Background(), store.EnqueueJobParams{
		TenantID:       tenantID,
		DocumentID:     documentID,
		Kind:           "extract_text",
		IdempotencyKey: "extract_text:" + documentID.String(),
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	return job
}

// claim takes the next job and fails the test if there is none.
func claim(t *testing.T, q *store.Queries) store.Job {
	t.Helper()

	job, err := q.ClaimJob(context.Background())
	if err != nil {
		t.Fatalf("claim: %v", err)
	}

	return job
}

// setJobColumn changes one column of a job directly, so a test controls time
// and counters exactly. The column name is always a literal written in a test.
func setJobColumn(t *testing.T, pool *pgxpool.Pool, id uuid.UUID, column string, value any) {
	t.Helper()

	_, err := pool.Exec(context.Background(), `UPDATE jobs SET `+column+` = $1 WHERE id = $2`, value, id)
	if err != nil {
		t.Fatalf("set %s: %v", column, err)
	}
}

func countJobs(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()

	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM jobs`).Scan(&n); err != nil {
		t.Fatalf("count jobs: %v", err)
	}

	return n
}

func TestEnqueueJob(t *testing.T) {
	ctx := context.Background()
	q, pool, tenantID, userID := documentsWorld(t)
	doc := newDocument(t, q, tenantID, userID, "contract.pdf", 1)

	t.Run("a new job is queued, with no attempts yet", func(t *testing.T) {
		job := enqueue(t, q, tenantID, doc.ID)

		if job.Status != "queued" || job.Attempts != 0 || job.LockedAt != nil {
			t.Fatalf("expected a fresh queued job, got %+v", job)
		}
		if job.TenantID != tenantID || job.DocumentID != doc.ID || job.Kind != "extract_text" {
			t.Fatalf("job points to the wrong things: %+v", job)
		}
		if job.RunAfter.After(time.Now().Add(time.Second)) {
			t.Fatalf("a new job must be ready to run now, run_after is %s", job.RunAfter)
		}
	})

	// Idempotency: asking twice for the same work creates one job. The second
	// call returns no row, which is how the caller knows "it already exists".
	t.Run("the same idempotency key does not create a second job", func(t *testing.T) {
		_, err := q.EnqueueJob(ctx, store.EnqueueJobParams{
			TenantID:       tenantID,
			DocumentID:     doc.ID,
			Kind:           "extract_text",
			IdempotencyKey: "extract_text:" + doc.ID.String(),
		})

		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("expected pgx.ErrNoRows, got %v", err)
		}
		if n := countJobs(t, pool); n != 1 {
			t.Fatalf("expected 1 job, got %d", n)
		}
	})

	t.Run("a document of another tenant is refused", func(t *testing.T) {
		other := newTenant(t, q, "Other GmbH")

		_, err := q.EnqueueJob(ctx, store.EnqueueJobParams{
			TenantID:       other.ID,
			DocumentID:     doc.ID,
			Kind:           "extract_text",
			IdempotencyKey: "extract_text:other",
		})

		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23503" {
			t.Fatalf("expected a foreign key violation (23503), got %v", err)
		}
	})
}

func TestClaimJob(t *testing.T) {
	ctx := context.Background()

	t.Run("an empty queue gives no row", func(t *testing.T) {
		q, _, _, _ := documentsWorld(t)

		_, err := q.ClaimJob(ctx)

		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("expected pgx.ErrNoRows, got %v", err)
		}
	})

	t.Run("claiming marks the job running, locked, with one more attempt", func(t *testing.T) {
		q, _, tenantID, userID := documentsWorld(t)
		doc := newDocument(t, q, tenantID, userID, "contract.pdf", 1)
		queued := enqueue(t, q, tenantID, doc.ID)

		got := claim(t, q)

		if got.ID != queued.ID || got.Status != "running" || got.Attempts != 1 || got.LockedAt == nil {
			t.Fatalf("expected the job running with 1 attempt and a lock, got %+v", got)
		}
	})

	t.Run("a claimed job is not given to anyone else", func(t *testing.T) {
		q, _, tenantID, userID := documentsWorld(t)
		doc := newDocument(t, q, tenantID, userID, "contract.pdf", 1)
		enqueue(t, q, tenantID, doc.ID)
		claim(t, q)

		_, err := q.ClaimJob(ctx)

		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("expected pgx.ErrNoRows, got %v", err)
		}
	})

	t.Run("a job is not taken before its run_after", func(t *testing.T) {
		q, pool, tenantID, userID := documentsWorld(t)
		doc := newDocument(t, q, tenantID, userID, "contract.pdf", 1)
		job := enqueue(t, q, tenantID, doc.ID)
		setJobColumn(t, pool, job.ID, "run_after", time.Now().Add(time.Hour))

		_, err := q.ClaimJob(ctx)

		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("expected pgx.ErrNoRows, got %v", err)
		}
	})

	t.Run("the job that has waited the longest goes first", func(t *testing.T) {
		q, pool, tenantID, userID := documentsWorld(t)
		first := enqueue(t, q, tenantID, newDocument(t, q, tenantID, userID, "a.pdf", 1).ID)
		second := enqueue(t, q, tenantID, newDocument(t, q, tenantID, userID, "b.pdf", 2).ID)

		// Make "second" older than "first", so the creation order is not the answer.
		setJobColumn(t, pool, second.ID, "run_after", time.Now().Add(-time.Hour))
		setJobColumn(t, pool, first.ID, "run_after", time.Now().Add(-time.Minute))

		if got := claim(t, q); got.ID != second.ID {
			t.Fatalf("expected the oldest job %s first, got %s", second.ID, got.ID)
		}
		if got := claim(t, q); got.ID != first.ID {
			t.Fatalf("expected %s next, got %s", first.ID, got.ID)
		}
	})

	// The worker serves every tenant, so this query is the one that does not
	// filter by tenant_id. It returns the tenant_id inside the job, and every
	// other query then uses it.
	t.Run("jobs of every tenant are claimed", func(t *testing.T) {
		pool := testdb.NewPool(t)
		q := store.New(pool)

		tenantA := newTenant(t, q, "Tenant A")
		tenantB := newTenant(t, q, "Tenant B")
		alice := newMember(t, q, tenantA.ID, "alice@example.com", "owner")
		bob := newMember(t, q, tenantB.ID, "bob@example.com", "owner")

		enqueue(t, q, tenantA.ID, newDocument(t, q, tenantA.ID, alice.ID, "a.pdf", 1).ID)
		enqueue(t, q, tenantB.ID, newDocument(t, q, tenantB.ID, bob.ID, "b.pdf", 2).ID)

		seen := map[uuid.UUID]bool{}
		seen[claim(t, q).TenantID] = true
		seen[claim(t, q).TenantID] = true

		if !seen[tenantA.ID] || !seen[tenantB.ID] {
			t.Fatalf("expected one job of each tenant, got %v", seen)
		}
	})
}

func TestJobTransitions(t *testing.T) {
	ctx := context.Background()

	// runningJob returns a job that a worker has just claimed.
	runningJob := func(t *testing.T) (*store.Queries, store.Job) {
		t.Helper()

		q, _, tenantID, userID := documentsWorld(t)
		doc := newDocument(t, q, tenantID, userID, "contract.pdf", 1)
		enqueue(t, q, tenantID, doc.ID)

		return q, claim(t, q)
	}

	t.Run("complete marks the job succeeded and removes the lock", func(t *testing.T) {
		q, job := runningJob(t)

		n, err := q.CompleteJob(ctx, store.CompleteJobParams{TenantID: job.TenantID, ID: job.ID})
		if err != nil || n != 1 {
			t.Fatalf("expected 1 row changed, got %d (err %v)", n, err)
		}

		got, err := q.GetJob(ctx, store.GetJobParams{TenantID: job.TenantID, ID: job.ID})
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if got.Status != "succeeded" || got.LockedAt != nil || got.LastError != nil {
			t.Fatalf("expected succeeded and unlocked, got %+v", got)
		}
	})

	t.Run("only a running job can be completed", func(t *testing.T) {
		q, _, tenantID, userID := documentsWorld(t)
		doc := newDocument(t, q, tenantID, userID, "contract.pdf", 1)
		queued := enqueue(t, q, tenantID, doc.ID)

		n, err := q.CompleteJob(ctx, store.CompleteJobParams{TenantID: tenantID, ID: queued.ID})

		if err != nil || n != 0 {
			t.Fatalf("expected 0 rows changed, got %d (err %v)", n, err)
		}
	})

	t.Run("retry puts the job back in the queue for later, keeping the attempts", func(t *testing.T) {
		q, job := runningJob(t)
		later := time.Now().Add(time.Hour)

		n, err := q.RetryJob(ctx, store.RetryJobParams{
			TenantID:  job.TenantID,
			ID:        job.ID,
			RunAfter:  later,
			LastError: "pdftotext timed out",
		})
		if err != nil || n != 1 {
			t.Fatalf("expected 1 row changed, got %d (err %v)", n, err)
		}

		got, err := q.GetJob(ctx, store.GetJobParams{TenantID: job.TenantID, ID: job.ID})
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if got.Status != "queued" || got.LockedAt != nil || got.Attempts != 1 {
			t.Fatalf("expected queued, unlocked, 1 attempt, got %+v", got)
		}
		if got.LastError == nil || *got.LastError != "pdftotext timed out" {
			t.Fatalf("expected the error to be saved, got %v", got.LastError)
		}
		if !got.RunAfter.Equal(later) && got.RunAfter.Sub(later).Abs() > time.Second {
			t.Fatalf("expected run_after near %s, got %s", later, got.RunAfter)
		}

		// It is waiting for its time: nobody can claim it now.
		if _, err := q.ClaimJob(ctx); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("a job waiting for run_after must not be claimed, got %v", err)
		}
	})

	t.Run("kill marks the job dead with the reason", func(t *testing.T) {
		q, job := runningJob(t)

		n, err := q.KillJob(ctx, store.KillJobParams{
			TenantID:  job.TenantID,
			ID:        job.ID,
			LastError: "the PDF is corrupt",
		})
		if err != nil || n != 1 {
			t.Fatalf("expected 1 row changed, got %d (err %v)", n, err)
		}

		got, err := q.GetJob(ctx, store.GetJobParams{TenantID: job.TenantID, ID: job.ID})
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if got.Status != "dead" || got.LockedAt != nil || got.LastError == nil || *got.LastError != "the PDF is corrupt" {
			t.Fatalf("expected dead with the reason, got %+v", got)
		}
	})
}

// The core of multi-tenancy at the SQL level: with the wrong tenant, a job does
// not exist and cannot be changed.
func TestJobsAreScopedByTenant(t *testing.T) {
	ctx := context.Background()
	pool := testdb.NewPool(t)
	q := store.New(pool)

	tenantA := newTenant(t, q, "Tenant A")
	tenantB := newTenant(t, q, "Tenant B")
	alice := newMember(t, q, tenantA.ID, "alice@example.com", "owner")

	enqueue(t, q, tenantA.ID, newDocument(t, q, tenantA.ID, alice.ID, "a.pdf", 1).ID)
	job := claim(t, q) // a running job of tenant A

	t.Run("get with the wrong tenant finds nothing", func(t *testing.T) {
		_, err := q.GetJob(ctx, store.GetJobParams{TenantID: tenantB.ID, ID: job.ID})

		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("expected pgx.ErrNoRows, got %v", err)
		}
	})

	t.Run("complete, retry and kill with the wrong tenant change nothing", func(t *testing.T) {
		completed, err1 := q.CompleteJob(ctx, store.CompleteJobParams{TenantID: tenantB.ID, ID: job.ID})
		retried, err2 := q.RetryJob(ctx, store.RetryJobParams{
			TenantID: tenantB.ID, ID: job.ID, RunAfter: time.Now(), LastError: "x",
		})
		killed, err3 := q.KillJob(ctx, store.KillJobParams{TenantID: tenantB.ID, ID: job.ID, LastError: "x"})

		if err1 != nil || err2 != nil || err3 != nil {
			t.Fatalf("unexpected errors: %v %v %v", err1, err2, err3)
		}
		if completed != 0 || retried != 0 || killed != 0 {
			t.Fatalf("expected 0 rows changed, got %d %d %d", completed, retried, killed)
		}

		got, err := q.GetJob(ctx, store.GetJobParams{TenantID: tenantA.ID, ID: job.ID})
		if err != nil || got.Status != "running" {
			t.Fatalf("the job must still be running, got %+v (err %v)", got, err)
		}
	})
}

func TestReapStaleJobs(t *testing.T) {
	ctx := context.Background()
	q, pool, tenantID, userID := documentsWorld(t)

	// Three running jobs: one stuck, one fresh, one stuck with no attempts left.
	stuck := enqueue(t, q, tenantID, newDocument(t, q, tenantID, userID, "stuck.pdf", 1).ID)
	fresh := enqueue(t, q, tenantID, newDocument(t, q, tenantID, userID, "fresh.pdf", 2).ID)
	exhausted := enqueue(t, q, tenantID, newDocument(t, q, tenantID, userID, "exhausted.pdf", 3).ID)

	claim(t, q)
	claim(t, q)
	claim(t, q)

	longAgo := time.Now().Add(-time.Hour)
	setJobColumn(t, pool, stuck.ID, "locked_at", longAgo)
	setJobColumn(t, pool, exhausted.ID, "locked_at", longAgo)
	setJobColumn(t, pool, exhausted.ID, "attempts", 5) // max_attempts is 5

	n, err := q.ReapStaleJobs(ctx, time.Now().Add(-10*time.Minute))
	if err != nil {
		t.Fatalf("reap: %v", err)
	}
	if n != 2 {
		t.Fatalf("expected 2 jobs reaped, got %d", n)
	}

	status := func(id uuid.UUID) store.Job {
		job, err := q.GetJob(ctx, store.GetJobParams{TenantID: tenantID, ID: id})
		if err != nil {
			t.Fatalf("get: %v", err)
		}

		return job
	}

	if got := status(stuck.ID); got.Status != "queued" || got.LockedAt != nil || got.LastError == nil {
		t.Fatalf("a stuck job goes back to the queue with a reason, got %+v", got)
	}
	if got := status(fresh.ID); got.Status != "running" {
		t.Fatalf("a job locked a moment ago must be left alone, got %+v", got)
	}
	if got := status(exhausted.ID); got.Status != "dead" {
		t.Fatalf("a stuck job with no attempts left is dead, got %+v", got)
	}
}

func TestDocumentTexts(t *testing.T) {
	ctx := context.Background()
	pool := testdb.NewPool(t)
	q := store.New(pool)

	tenantA := newTenant(t, q, "Tenant A")
	tenantB := newTenant(t, q, "Tenant B")
	alice := newMember(t, q, tenantA.ID, "alice@example.com", "owner")
	doc := newDocument(t, q, tenantA.ID, alice.ID, "contract.pdf", 1)

	save := func(documentID, tenantID uuid.UUID, content string) (int64, error) {
		return q.UpsertDocumentText(ctx, store.UpsertDocumentTextParams{
			DocumentID: documentID,
			TenantID:   tenantID,
			Content:    content,
		})
	}

	t.Run("a new text of another tenant is refused by the foreign key", func(t *testing.T) {
		_, err := save(doc.ID, tenantB.ID, "stolen")

		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23503" {
			t.Fatalf("expected a foreign key violation (23503), got %v", err)
		}
	})

	t.Run("the text is saved and read back", func(t *testing.T) {
		if n, err := save(doc.ID, tenantA.ID, "first version"); err != nil || n != 1 {
			t.Fatalf("save: %d rows, err %v", n, err)
		}

		got, err := q.GetDocumentText(ctx, store.GetDocumentTextParams{TenantID: tenantA.ID, DocumentID: doc.ID})
		if err != nil || got.Content != "first version" {
			t.Fatalf("expected the text back, got %+v (err %v)", got, err)
		}
	})

	// Reprocessing runs the extraction again: the new text replaces the old one.
	t.Run("saving again replaces the text", func(t *testing.T) {
		if n, err := save(doc.ID, tenantA.ID, "second version"); err != nil || n != 1 {
			t.Fatalf("save again: %d rows, err %v", n, err)
		}

		got, err := q.GetDocumentText(ctx, store.GetDocumentTextParams{TenantID: tenantA.ID, DocumentID: doc.ID})
		if err != nil || got.Content != "second version" {
			t.Fatalf("expected the new text, got %+v (err %v)", got, err)
		}
	})

	t.Run("reading with the wrong tenant finds nothing", func(t *testing.T) {
		_, err := q.GetDocumentText(ctx, store.GetDocumentTextParams{TenantID: tenantB.ID, DocumentID: doc.ID})

		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("expected pgx.ErrNoRows, got %v", err)
		}
	})

	// The text already exists here, so the foreign key is not checked: the WHERE
	// in the query is what protects it.
	t.Run("overwriting an existing text of another tenant changes nothing", func(t *testing.T) {
		n, err := save(doc.ID, tenantB.ID, "stolen")
		if err != nil || n != 0 {
			t.Fatalf("expected 0 rows changed, got %d (err %v)", n, err)
		}

		got, err := q.GetDocumentText(ctx, store.GetDocumentTextParams{TenantID: tenantA.ID, DocumentID: doc.ID})
		if err != nil || got.Content != "second version" {
			t.Fatalf("the text must be untouched, got %+v (err %v)", got, err)
		}
	})
}
