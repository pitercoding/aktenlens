package platform

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
)

// jobRow holds the values of one job row. Zero values mean "use the column
// default", so each test changes only the field it wants to break.
type jobRow struct {
	TenantID    string
	DocumentID  string
	Kind        string // "" = extract_text
	Status      string // "" = queued
	Key         string
	Attempts    int
	MaxAttempts int  // 0 = the column default (5)
	Locked      bool // true sets locked_at to now
	LastError   string
}

// insertJob inserts j and returns the database error (nil when it worked).
func insertJob(pool *pgxpool.Pool, j jobRow) error {
	_, err := pool.Exec(context.Background(),
		`INSERT INTO jobs
		     (tenant_id, document_id, kind, status, idempotency_key,
		      attempts, max_attempts, locked_at, last_error)
		 VALUES ($1, $2,
		     COALESCE(NULLIF($3, ''), 'extract_text'),
		     COALESCE(NULLIF($4, ''), 'queued'),
		     $5, $6,
		     COALESCE(NULLIF($7::int, 0), 5),
		     CASE WHEN $8::boolean THEN NOW() END,
		     NULLIF($9, ''))`,
		j.TenantID, j.DocumentID, j.Kind, j.Status, j.Key,
		j.Attempts, j.MaxAttempts, j.Locked, j.LastError)

	return err
}

// insertDocument inserts a document with its own content hash (from seed) and
// returns its id. Jobs need a document to point to.
func insertDocument(t *testing.T, pool *pgxpool.Pool, tenantID, userID string, seed byte) string {
	t.Helper()

	doc := validDoc(tenantID, userID)
	doc.SHA256 = bytes.Repeat([]byte{seed}, 32)

	if err := insertDoc(pool, doc); err != nil {
		t.Fatalf("insert document: %v", err)
	}

	return doc.ID
}

func TestJobsSchema(t *testing.T) {
	ctx := context.Background()

	// newWorld gives each test its own database with one tenant, one user and
	// one document.
	type world struct {
		pool     *pgxpool.Pool
		tenantID string
		userID   string
		docID    string
	}
	newWorld := func(t *testing.T) world {
		t.Helper()

		pool := testdb.NewPool(t)
		tenantID := insertTenant(t, pool)
		userID := insertUser(t, pool, "alice@example.com")

		return world{pool, tenantID, userID, insertDocument(t, pool, tenantID, userID, 1)}
	}

	// valid returns a good job for the world, with a fresh idempotency key.
	valid := func(w world) jobRow {
		return jobRow{TenantID: w.tenantID, DocumentID: w.docID, Key: "extract_text:" + uuid.NewString()}
	}

	t.Run("a valid job is accepted and starts queued, without attempts or lock", func(t *testing.T) {
		w := newWorld(t)

		if err := insertJob(w.pool, valid(w)); err != nil {
			t.Fatalf("insert: %v", err)
		}

		var (
			status      string
			attempts    int
			maxAttempts int
			hasRunAfter bool
			unlocked    bool
		)
		err := w.pool.QueryRow(ctx,
			`SELECT status, attempts, max_attempts, run_after IS NOT NULL, locked_at IS NULL FROM jobs`).
			Scan(&status, &attempts, &maxAttempts, &hasRunAfter, &unlocked)
		if err != nil {
			t.Fatalf("read job: %v", err)
		}
		if status != "queued" || attempts != 0 || maxAttempts != 5 || !hasRunAfter || !unlocked {
			t.Fatalf("unexpected defaults: %s attempts=%d max=%d run_after=%v unlocked=%v",
				status, attempts, maxAttempts, hasRunAfter, unlocked)
		}
	})

	t.Run("kind must be one of the known values", func(t *testing.T) {
		w := newWorld(t)

		for _, kind := range []string{"extract_text", "analyze", "embed"} {
			j := valid(w)
			j.Kind = kind

			if err := insertJob(w.pool, j); err != nil {
				t.Fatalf("kind %q should be accepted: %v", kind, err)
			}
		}

		bad := valid(w)
		bad.Kind = "delete_everything"

		requireSQLState(t, insertJob(w.pool, bad), checkViolation)
	})

	t.Run("status must be one of the known values", func(t *testing.T) {
		w := newWorld(t)

		for _, status := range []string{"queued", "running", "succeeded", "dead"} {
			j := valid(w)
			j.Status = status
			j.Locked = status == "running" // a running job must be locked

			if err := insertJob(w.pool, j); err != nil {
				t.Fatalf("status %q should be accepted: %v", status, err)
			}
		}

		bad := valid(w)
		bad.Status = "failed"

		requireSQLState(t, insertJob(w.pool, bad), checkViolation)
	})

	// locked_at is the proof that a worker owns the job. A running job without
	// it could never be recovered, and a lock on a finished job is a bug.
	t.Run("a job is locked exactly when it is running", func(t *testing.T) {
		w := newWorld(t)

		runningWithoutLock := valid(w)
		runningWithoutLock.Status = "running"

		queuedWithLock := valid(w)
		queuedWithLock.Locked = true

		requireSQLState(t, insertJob(w.pool, runningWithoutLock), checkViolation)
		requireSQLState(t, insertJob(w.pool, queuedWithLock), checkViolation)
	})

	t.Run("attempts cannot be negative and max_attempts is at least 1", func(t *testing.T) {
		w := newWorld(t)

		negative := valid(w)
		negative.Attempts = -1

		noRetries := valid(w)
		noRetries.MaxAttempts = -1 // 0 means "default", so -1 is the invalid case

		requireSQLState(t, insertJob(w.pool, negative), checkViolation)
		requireSQLState(t, insertJob(w.pool, noRetries), checkViolation)
	})

	t.Run("last_error has at most 500 characters", func(t *testing.T) {
		w := newWorld(t)

		ok := valid(w)
		ok.LastError = strings.Repeat("e", 500)

		tooLong := valid(w)
		tooLong.LastError = strings.Repeat("e", 501)

		if err := insertJob(w.pool, ok); err != nil {
			t.Fatalf("500 characters should be accepted: %v", err)
		}

		requireSQLState(t, insertJob(w.pool, tooLong), checkViolation)
	})

	// Idempotency: the same key can never create two jobs. The database decides,
	// so two simultaneous requests cannot both win.
	t.Run("the same idempotency key twice is refused", func(t *testing.T) {
		w := newWorld(t)
		j := valid(w)

		if err := insertJob(w.pool, j); err != nil {
			t.Fatalf("first insert: %v", err)
		}

		requireSQLState(t, insertJob(w.pool, j), uniqueViolation)
	})

	t.Run("the idempotency key cannot be empty", func(t *testing.T) {
		w := newWorld(t)
		j := valid(w)
		j.Key = ""

		requireSQLState(t, insertJob(w.pool, j), checkViolation)
	})

	t.Run("the document must exist", func(t *testing.T) {
		w := newWorld(t)
		j := valid(w)
		j.DocumentID = uuid.NewString()

		requireSQLState(t, insertJob(w.pool, j), foreignKeyViolation)
	})

	// The foreign key covers (document, tenant) together, so a job can never
	// point to a document of another tenant, even if the code has a bug.
	t.Run("a job cannot point to a document of another tenant", func(t *testing.T) {
		w := newWorld(t)
		otherTenant := insertTenant(t, w.pool)

		j := valid(w)
		j.TenantID = otherTenant

		requireSQLState(t, insertJob(w.pool, j), foreignKeyViolation)
	})

	t.Run("deleting a document deletes its jobs", func(t *testing.T) {
		w := newWorld(t)

		if err := insertJob(w.pool, valid(w)); err != nil {
			t.Fatalf("insert: %v", err)
		}
		if _, err := w.pool.Exec(ctx, `DELETE FROM documents WHERE id = $1`, w.docID); err != nil {
			t.Fatalf("delete document: %v", err)
		}

		if n := countRows(t, w.pool, "jobs"); n != 0 {
			t.Fatalf("expected 0 jobs, got %d", n)
		}
	})

	t.Run("deleting a tenant deletes its jobs", func(t *testing.T) {
		w := newWorld(t)

		if err := insertJob(w.pool, valid(w)); err != nil {
			t.Fatalf("insert: %v", err)
		}
		if _, err := w.pool.Exec(ctx, `DELETE FROM tenants WHERE id = $1`, w.tenantID); err != nil {
			t.Fatalf("delete tenant: %v", err)
		}

		if n := countRows(t, w.pool, "jobs"); n != 0 {
			t.Fatalf("expected 0 jobs, got %d", n)
		}
	})
}
