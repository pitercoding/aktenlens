package worker_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pitercoding/aktenlens/backend/internal/document"
	"github.com/pitercoding/aktenlens/backend/internal/extract"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/tenant"
	"github.com/pitercoding/aktenlens/backend/internal/worker"
)

// The whole path of a document: the upload saves it and queues a job, the
// worker takes the job, extracts the text and moves the document forward.
func TestNewBuildsAWorkerThatProcessesAnUpload(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)

	// The upload goes through the real service, so the job is created the way
	// production creates it.
	doc, err := document.NewService(w.pool, w.files).Upload(ctx, document.UploadInput{
		TenantID: w.tenantID,
		UserID:   w.userID,
		Filename: "contract.pdf",
		Content:  strings.NewReader("%PDF-1.4 fictional contract"),
	})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if doc.Status != "uploaded" {
		t.Fatalf("a new document is uploaded, got %q", doc.Status)
	}

	p, err := worker.New(worker.Config{Concurrency: 2, PollInterval: 10 * time.Millisecond}, w.pool, w.files, w.extractor)
	if err != nil {
		t.Fatalf("new: %v", err)
	}

	cancel, done := run(p)
	defer cancel()

	eventually(t, "the document to reach text_extracted", func() bool {
		return w.status(t, doc.ID) == "text_extracted"
	})

	text, err := w.q.GetDocumentText(ctx, store.GetDocumentTextParams{TenantID: w.tenantID, DocumentID: doc.ID})
	if err != nil || text.Content != "SERVICE AGREEMENT Müller GmbH" {
		t.Fatalf("expected the text to be saved, got %+v (err %v)", text, err)
	}

	cancel()
	waitDone(t, done)
}

// The worker reads files from the storage. Without one, it cannot do its job,
// so it must refuse to start instead of failing every job later.
func TestNewNeedsStorage(t *testing.T) {
	w := newWorld(t)

	_, err := worker.New(worker.Config{Concurrency: 1, PollInterval: time.Second}, w.pool, nil, &extract.Fake{})

	if err == nil {
		t.Fatal("expected an error")
	}
}

// With no memory limit the extractor is the plain one. A limit needs prlimit,
// and a machine without it must stop at startup, not on the first document.
func TestNewPDFExtractor(t *testing.T) {
	t.Run("no limit", func(t *testing.T) {
		_, err := worker.NewPDFExtractor(worker.Config{})
		if errors.Is(err, extract.ErrToolNotFound) {
			if os.Getenv("CI") != "" {
				t.Fatalf("pdftotext is required in CI: %v", err)
			}
			t.Skip("pdftotext is not installed")
		}
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("a limit needs prlimit to exist", func(t *testing.T) {
		_, err := worker.NewPDFExtractor(worker.Config{PDFMemoryMB: 128})

		// Where the tools exist (Linux with poppler) it works. Anywhere else
		// the only acceptable failure is a missing tool.
		if err != nil && !errors.Is(err, extract.ErrToolNotFound) {
			t.Fatalf("expected success or ErrToolNotFound, got %v", err)
		}
	})
}

// The full repair loop: a document the worker gave up on is reprocessed by an
// admin, and a worker (here with a PDF that can be read this time) finishes it.
func TestReprocessedDocumentIsProcessedAgain(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	cfg := worker.Config{Concurrency: 1, PollInterval: 10 * time.Millisecond}

	doc, err := document.NewService(w.pool, w.files).Upload(ctx, document.UploadInput{
		TenantID: w.tenantID, UserID: w.userID, Filename: "contract.pdf",
		Content: strings.NewReader("%PDF-1.4 fictional contract"),
	})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}

	// First run: the PDF cannot be read, so the job is dead and the document failed.
	broken, err := worker.New(cfg, w.pool, w.files, &extract.Fake{Err: extract.ErrUnreadablePDF})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	cancel, done := run(broken)
	eventually(t, "the document to fail", func() bool { return w.status(t, doc.ID) == "failed" })
	cancel()
	waitDone(t, done)

	// An admin asks again.
	if _, err := document.NewService(w.pool, w.files).Reprocess(ctx, document.ReprocessInput{
		TenantID: w.tenantID, UserID: w.userID, Role: tenant.RoleAdmin, ID: doc.ID,
	}); err != nil {
		t.Fatalf("reprocess: %v", err)
	}
	if got := w.status(t, doc.ID); got != "uploaded" {
		t.Fatalf("a reprocessed document starts again at uploaded, got %q", got)
	}

	// Second run: it works this time.
	fixed, err := worker.New(cfg, w.pool, w.files, &extract.Fake{Text: "SERVICE AGREEMENT"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	cancel, done = run(fixed)
	defer cancel()
	eventually(t, "the document to be extracted", func() bool { return w.status(t, doc.ID) == "text_extracted" })
	cancel()
	waitDone(t, done)

	text, err := w.q.GetDocumentText(ctx, store.GetDocumentTextParams{TenantID: w.tenantID, DocumentID: doc.ID})
	if err != nil || text.Content != "SERVICE AGREEMENT" {
		t.Fatalf("expected the text of the second run, got %+v (err %v)", text, err)
	}
}
