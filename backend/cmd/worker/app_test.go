package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/pitercoding/aktenlens/backend/internal/document"
	"github.com/pitercoding/aktenlens/backend/internal/extract"
	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/worker"
)

// The whole path of a document: the upload saves it and queues a job, the
// worker takes the job, extracts the text and moves the document forward.
func TestWorkerProcessesAnUpload(t *testing.T) {
	ctx := context.Background()
	pool := testdb.NewPool(t)
	q := store.New(pool)
	files := storage.NewMemory()
	fake := &extract.Fake{Text: "SERVICE AGREEMENT Müller GmbH"}

	tenant, err := q.CreateTenant(ctx, "Acme GmbH")
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	user, err := q.CreateUser(ctx, store.CreateUserParams{Email: "alice@example.com", PasswordHash: "hash"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	// The upload goes through the real service, so the job is created the way
	// production creates it.
	doc, err := document.NewService(pool, files).Upload(ctx, document.UploadInput{
		TenantID: tenant.ID,
		UserID:   user.ID,
		Filename: "contract.pdf",
		Content:  strings.NewReader("%PDF-1.4 fictional contract"),
	})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if doc.Status != "uploaded" {
		t.Fatalf("a new document is uploaded, got %q", doc.Status)
	}

	p, err := newPool(worker.Config{Concurrency: 2, PollInterval: 10 * time.Millisecond}, pool, files, fake)
	if err != nil {
		t.Fatalf("new pool: %v", err)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		p.Run(runCtx)
	}()

	deadline := time.Now().Add(10 * time.Second)
	for status(t, q, tenant.ID, doc.ID) != "text_extracted" {
		if time.Now().After(deadline) {
			t.Fatal("the document never reached text_extracted")
		}
		time.Sleep(10 * time.Millisecond)
	}

	text, err := q.GetDocumentText(ctx, store.GetDocumentTextParams{TenantID: tenant.ID, DocumentID: doc.ID})
	if err != nil || text.Content != "SERVICE AGREEMENT Müller GmbH" {
		t.Fatalf("expected the text to be saved, got %+v (err %v)", text, err)
	}

	cancel()
	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		t.Fatal("the pool did not stop")
	}
}

func status(t *testing.T, q *store.Queries, tenantID, id uuid.UUID) string {
	t.Helper()

	doc, err := q.GetDocument(context.Background(), store.GetDocumentParams{TenantID: tenantID, ID: id})
	if err != nil {
		t.Fatalf("get document: %v", err)
	}

	return doc.Status
}

// The worker reads files from the storage. Without one, it cannot do its job,
// so it must refuse to start instead of failing every job later.
func TestNewPoolNeedsStorage(t *testing.T) {
	pool := testdb.NewPool(t)

	_, err := newPool(worker.Config{Concurrency: 1, PollInterval: time.Second}, pool, nil, &extract.Fake{})

	if err == nil {
		t.Fatal("expected an error")
	}
}
