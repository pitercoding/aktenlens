package worker_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/extract"
	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/worker"
)

const pdfContent = "%PDF-1.4 fictional contract"

// failingStorage is a storage whose Open always fails with a given error.
type failingStorage struct {
	storage.Storage
	openErr error
}

func (s failingStorage) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	return nil, s.openErr
}

// world is one tenant with one user and a handler wired to fakes, in a fresh
// database.
type world struct {
	pool      *pgxpool.Pool
	q         *store.Queries
	files     *storage.Memory
	extractor *extract.Fake
	handler   *worker.ExtractText
	tenantID  uuid.UUID
	userID    uuid.UUID
	seed      byte
}

func newWorld(t *testing.T) *world {
	t.Helper()
	ctx := context.Background()

	pool := testdb.NewPool(t)
	q := store.New(pool)

	tenant, err := q.CreateTenant(ctx, "Acme GmbH")
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	user, err := q.CreateUser(ctx, store.CreateUserParams{Email: "alice@example.com", PasswordHash: "hash"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	files := storage.NewMemory()
	extractor := &extract.Fake{Text: "SERVICE AGREEMENT Müller GmbH"}

	return &world{
		pool:      pool,
		q:         q,
		files:     files,
		extractor: extractor,
		handler:   worker.NewExtractText(pool, files, extractor),
		tenantID:  tenant.ID,
		userID:    user.ID,
	}
}

// upload creates a document row and its file, like the upload does.
func (w *world) upload(t *testing.T) store.Document {
	t.Helper()
	ctx := context.Background()

	w.seed++
	id := uuid.New()
	key := storage.Key(w.tenantID, id)

	if err := w.files.Put(ctx, key, strings.NewReader(pdfContent), int64(len(pdfContent))); err != nil {
		t.Fatalf("put file: %v", err)
	}

	doc, err := w.q.CreateDocument(ctx, store.CreateDocumentParams{
		ID:         id,
		TenantID:   w.tenantID,
		UploadedBy: w.userID,
		Filename:   "contract.pdf",
		StorageKey: key,
		Sha256:     bytes.Repeat([]byte{w.seed}, 32),
		SizeBytes:  int64(len(pdfContent)),
	})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}

	return doc
}

// claimJob queues the job of the document and takes it, like a worker would.
func (w *world) claimJob(t *testing.T, doc store.Document) jobs.Job {
	t.Helper()
	ctx := context.Background()

	_, err := jobs.Enqueue(ctx, w.q, jobs.EnqueueInput{
		TenantID: w.tenantID, DocumentID: doc.ID, Kind: jobs.KindExtractText,
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	job, err := jobs.NewQueue(w.pool).Claim(ctx)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}

	return job
}

func (w *world) status(t *testing.T, id uuid.UUID) string {
	t.Helper()

	doc, err := w.q.GetDocument(context.Background(), store.GetDocumentParams{TenantID: w.tenantID, ID: id})
	if err != nil {
		t.Fatalf("get document: %v", err)
	}

	return doc.Status
}

// text returns the saved text, and false when there is none.
func (w *world) text(t *testing.T, id uuid.UUID) (string, bool) {
	t.Helper()

	row, err := w.q.GetDocumentText(context.Background(), store.GetDocumentTextParams{TenantID: w.tenantID, DocumentID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false
	}
	if err != nil {
		t.Fatalf("get text: %v", err)
	}

	return row.Content, true
}

// audit counts the entries of one action on one document, made by the system
// (no user).
func (w *world) audit(t *testing.T, action string, id uuid.UUID) int {
	t.Helper()

	var n int
	err := w.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_log WHERE action = $1 AND target_id = $2 AND user_id IS NULL`,
		action, id).Scan(&n)
	if err != nil {
		t.Fatalf("count audit entries: %v", err)
	}

	return n
}

func TestExtractTextSuccess(t *testing.T) {
	ctx := context.Background()

	t.Run("saves the text, moves the document forward and records it", func(t *testing.T) {
		w := newWorld(t)
		doc := w.upload(t)
		job := w.claimJob(t, doc)

		if err := w.handler.Handle(ctx, job); err != nil {
			t.Fatalf("handle: %v", err)
		}

		if got, ok := w.text(t, doc.ID); !ok || got != "SERVICE AGREEMENT Müller GmbH" {
			t.Fatalf("expected the text to be saved, got %q (found %v)", got, ok)
		}
		if got := w.status(t, doc.ID); got != "text_extracted" {
			t.Fatalf("expected text_extracted, got %q", got)
		}
		if n := w.audit(t, worker.ActionTextExtracted, doc.ID); n != 1 {
			t.Fatalf("expected 1 audit entry by the system, got %d", n)
		}
	})

	t.Run("the extractor receives the stored file", func(t *testing.T) {
		w := newWorld(t)
		doc := w.upload(t)

		if err := w.handler.Handle(ctx, w.claimJob(t, doc)); err != nil {
			t.Fatalf("handle: %v", err)
		}

		if string(w.extractor.Input()) != pdfContent {
			t.Fatalf("the extractor read %q", w.extractor.Input())
		}
	})

	// A scanned PDF has no text. That is a result: the document moves on.
	t.Run("a PDF without text is a success", func(t *testing.T) {
		w := newWorld(t)
		w.extractor.Text = ""
		doc := w.upload(t)

		if err := w.handler.Handle(ctx, w.claimJob(t, doc)); err != nil {
			t.Fatalf("handle: %v", err)
		}

		if got, ok := w.text(t, doc.ID); !ok || got != "" {
			t.Fatalf("expected an empty text to be saved, got %q (found %v)", got, ok)
		}
		if got := w.status(t, doc.ID); got != "text_extracted" {
			t.Fatalf("expected text_extracted, got %q", got)
		}
	})

	// A job can run twice (a crash after the work but before "done"). The
	// second run must change nothing that matters.
	t.Run("running the same job twice is safe", func(t *testing.T) {
		w := newWorld(t)
		doc := w.upload(t)
		job := w.claimJob(t, doc)

		if err := w.handler.Handle(ctx, job); err != nil {
			t.Fatalf("first run: %v", err)
		}
		w.extractor.Text = "a newer text"
		if err := w.handler.Handle(ctx, job); err != nil {
			t.Fatalf("second run: %v", err)
		}

		if got, _ := w.text(t, doc.ID); got != "a newer text" {
			t.Fatalf("the text must be replaced, got %q", got)
		}
		if got := w.status(t, doc.ID); got != "text_extracted" {
			t.Fatalf("expected text_extracted, got %q", got)
		}
		if n := w.audit(t, worker.ActionTextExtracted, doc.ID); n != 1 {
			t.Fatalf("the step happened once, so 1 audit entry, got %d", n)
		}
	})
}

// A failure that will be retried must leave the document alone: it is still
// waiting. Only the last failure marks it as failed.
func TestExtractTextFailures(t *testing.T) {
	ctx := context.Background()

	t.Run("an unreadable PDF is permanent and fails the document", func(t *testing.T) {
		w := newWorld(t)
		w.extractor.Err = extract.ErrUnreadablePDF
		doc := w.upload(t)

		err := w.handler.Handle(ctx, w.claimJob(t, doc)) // attempt 1 of 5

		if !errors.Is(err, jobs.ErrPermanent) || !errors.Is(err, extract.ErrUnreadablePDF) {
			t.Fatalf("expected a permanent error that keeps its cause, got %v", err)
		}
		if got := w.status(t, doc.ID); got != "failed" {
			t.Fatalf("expected failed, got %q", got)
		}
		if n := w.audit(t, worker.ActionFailed, doc.ID); n != 1 {
			t.Fatalf("expected 1 audit entry, got %d", n)
		}
		if _, ok := w.text(t, doc.ID); ok {
			t.Fatal("no text may be saved")
		}
	})

	t.Run("a file that is too large is permanent", func(t *testing.T) {
		w := newWorld(t)
		w.extractor.Err = extract.ErrInputTooLarge
		doc := w.upload(t)

		err := w.handler.Handle(ctx, w.claimJob(t, doc))

		if !errors.Is(err, jobs.ErrPermanent) {
			t.Fatalf("expected a permanent error, got %v", err)
		}
	})

	t.Run("a timeout will be retried and leaves the document alone", func(t *testing.T) {
		w := newWorld(t)
		w.extractor.Err = extract.ErrTimeout
		doc := w.upload(t)

		err := w.handler.Handle(ctx, w.claimJob(t, doc)) // attempt 1 of 5

		if err == nil || errors.Is(err, jobs.ErrPermanent) {
			t.Fatalf("expected a plain error, got %v", err)
		}
		if got := w.status(t, doc.ID); got != "uploaded" {
			t.Fatalf("the document must stay uploaded, got %q", got)
		}
		if n := w.audit(t, worker.ActionFailed, doc.ID); n != 0 {
			t.Fatalf("no failure entry yet, got %d", n)
		}
	})

	t.Run("the same timeout on the last attempt fails the document", func(t *testing.T) {
		w := newWorld(t)
		w.extractor.Err = extract.ErrTimeout
		doc := w.upload(t)
		job := w.claimJob(t, doc)
		job.Attempt = job.MaxAttempts

		err := w.handler.Handle(ctx, job)

		if !errors.Is(err, extract.ErrTimeout) {
			t.Fatalf("expected the timeout, got %v", err)
		}
		if got := w.status(t, doc.ID); got != "failed" {
			t.Fatalf("expected failed, got %q", got)
		}
	})

	t.Run("a missing file is permanent", func(t *testing.T) {
		w := newWorld(t)
		doc := w.upload(t)
		if err := w.files.Delete(ctx, doc.StorageKey); err != nil {
			t.Fatalf("delete file: %v", err)
		}

		err := w.handler.Handle(ctx, w.claimJob(t, doc))

		if !errors.Is(err, jobs.ErrPermanent) {
			t.Fatalf("expected a permanent error, got %v", err)
		}
	})

	t.Run("a storage failure will be retried", func(t *testing.T) {
		w := newWorld(t)
		boom := errors.New("storage is down")
		handler := worker.NewExtractText(w.pool, failingStorage{Storage: w.files, openErr: boom}, w.extractor)
		doc := w.upload(t)

		err := handler.Handle(ctx, w.claimJob(t, doc))

		if !errors.Is(err, boom) || errors.Is(err, jobs.ErrPermanent) {
			t.Fatalf("expected the plain storage error, got %v", err)
		}
		if got := w.status(t, doc.ID); got != "uploaded" {
			t.Fatalf("the document must stay uploaded, got %q", got)
		}
	})

	t.Run("a document deleted meanwhile is permanent", func(t *testing.T) {
		w := newWorld(t)
		doc := w.upload(t)
		job := w.claimJob(t, doc)
		if _, err := w.q.DeleteDocument(ctx, store.DeleteDocumentParams{TenantID: w.tenantID, ID: doc.ID}); err != nil {
			t.Fatalf("delete document: %v", err)
		}

		err := w.handler.Handle(ctx, job)

		if !errors.Is(err, jobs.ErrPermanent) {
			t.Fatalf("expected a permanent error, got %v", err)
		}
	})

	// The worker is being shut down, so the work stopped. That says nothing
	// about the document, even on the last attempt.
	t.Run("a canceled context never fails the document", func(t *testing.T) {
		w := newWorld(t)
		doc := w.upload(t)
		job := w.claimJob(t, doc)
		job.Attempt = job.MaxAttempts

		canceled, cancel := context.WithCancel(ctx)
		cancel()

		err := w.handler.Handle(canceled, job)

		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if got := w.status(t, doc.ID); got != "uploaded" {
			t.Fatalf("the document must stay uploaded, got %q", got)
		}
	})
}

// A job always names its tenant. With the wrong tenant, the document does not
// exist, so nothing of the other tenant can be read or changed.
func TestExtractTextIsScopedByTenant(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	doc := w.upload(t)

	other, err := w.q.CreateTenant(ctx, "Other GmbH")
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	foreign := jobs.Job{
		ID: uuid.New(), TenantID: other.ID, DocumentID: doc.ID,
		Kind: jobs.KindExtractText, Attempt: 1, MaxAttempts: 5,
	}

	err = w.handler.Handle(ctx, foreign)

	if !errors.Is(err, jobs.ErrPermanent) {
		t.Fatalf("expected a permanent \"not found\", got %v", err)
	}
	if w.extractor.Calls() != 0 {
		t.Fatal("the file of another tenant must never be read")
	}
	if got := w.status(t, doc.ID); got != "uploaded" {
		t.Fatalf("the document must stay uploaded, got %q", got)
	}
	if _, ok := w.text(t, doc.ID); ok {
		t.Fatal("no text may be saved")
	}
}
