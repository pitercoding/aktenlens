package worker_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
	"github.com/pitercoding/aktenlens/backend/internal/document"
	"github.com/pitercoding/aktenlens/backend/internal/extract"
	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/tenant"
	"github.com/pitercoding/aktenlens/backend/internal/worker"
)

// budgetFor is a daily budget of 20 calls per tenant, on the world's database.
func budgetFor(t *testing.T, w *world) *analyze.Budget {
	t.Helper()

	budget, err := analyze.NewBudget(w.pool, 20)
	if err != nil {
		t.Fatalf("new budget: %v", err)
	}

	return budget
}

// The whole path of a document: the upload saves it and queues a job, the
// worker takes the job, extracts the text, analyzes it, makes the embeddings and
// moves the document forward to "ready".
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

	p, err := worker.New(worker.Config{Concurrency: 2, PollInterval: 10 * time.Millisecond},
		w.pool, w.files, w.extractor, analyze.NewFake(), analyze.NewFakeEmbedder(), budgetFor(t, w))
	if err != nil {
		t.Fatalf("new: %v", err)
	}

	cancel, done := run(p)
	defer cancel()

	eventually(t, "the document to reach ready", func() bool {
		return w.status(t, doc.ID) == "ready"
	})

	text, err := w.q.GetDocumentText(ctx, store.GetDocumentTextParams{TenantID: w.tenantID, DocumentID: doc.ID})
	if err != nil || text.Content != "SERVICE AGREEMENT Müller GmbH" {
		t.Fatalf("expected the text to be saved, got %+v (err %v)", text, err)
	}

	got, err := w.q.GetExtraction(ctx, store.GetExtractionParams{TenantID: w.tenantID, DocumentID: doc.ID})
	if err != nil || got.DocType != "contract" || got.Model != "fake-model" {
		t.Fatalf("expected the extraction to be saved, got %+v (err %v)", got, err)
	}

	var chunks int
	err = w.pool.QueryRow(ctx, `SELECT count(*) FROM chunks WHERE document_id = $1 AND tenant_id = $2`, doc.ID, w.tenantID).Scan(&chunks)
	if err != nil || chunks != 1 {
		t.Fatalf("expected 1 chunk, got %d (err %v)", chunks, err)
	}

	// The three jobs of the document are finished.
	var succeeded int
	err = w.pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE document_id = $1 AND status = 'succeeded'`, doc.ID).Scan(&succeeded)
	if err != nil || succeeded != 3 {
		t.Fatalf("expected 3 succeeded jobs, got %d (err %v)", succeeded, err)
	}

	cancel()
	waitDone(t, done)
}

// A bad answer from the AI ends the document as failed, and the text that was
// already extracted stays (a reprocess does not need to read the PDF again).
func TestAWorkerFailsTheDocumentWhenTheAnswerIsBad(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)

	doc, err := document.NewService(w.pool, w.files).Upload(ctx, document.UploadInput{
		TenantID: w.tenantID, UserID: w.userID, Filename: "contract.pdf",
		Content: strings.NewReader("%PDF-1.4 fictional contract"),
	})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}

	ai := analyze.NewFake()
	ai.Err = analyze.ErrInvalidResult

	p, err := worker.New(worker.Config{Concurrency: 1, PollInterval: 10 * time.Millisecond},
		w.pool, w.files, w.extractor, ai, analyze.NewFakeEmbedder(), budgetFor(t, w))
	if err != nil {
		t.Fatalf("new: %v", err)
	}

	cancel, done := run(p)
	defer cancel()

	eventually(t, "the document to fail", func() bool { return w.status(t, doc.ID) == "failed" })
	cancel()
	waitDone(t, done)

	if _, ok := w.text(t, doc.ID); !ok {
		t.Fatal("the extracted text must stay")
	}
	var status string
	err = w.pool.QueryRow(ctx, `SELECT status FROM jobs WHERE document_id = $1 AND kind = $2`, doc.ID, jobs.KindAnalyze).Scan(&status)
	if err != nil || status != "dead" {
		t.Fatalf("expected the analyze job to be dead, got %q (err %v)", status, err)
	}
}

// The worker reads files from the storage. Without one, it cannot do its job,
// so it must refuse to start instead of failing every job later.
func TestNewNeedsStorage(t *testing.T) {
	w := newWorld(t)

	_, err := worker.New(worker.Config{Concurrency: 1, PollInterval: time.Second},
		w.pool, nil, &extract.Fake{}, analyze.NewFake(), analyze.NewFakeEmbedder(), budgetFor(t, w))

	if err == nil {
		t.Fatal("expected an error")
	}
}

// Without the AI or its budget, every analyze job would fail. The worker must
// refuse to start, like it does without a storage.
func TestNewNeedsTheAnalysisParts(t *testing.T) {
	w := newWorld(t)
	cfg := worker.Config{Concurrency: 1, PollInterval: time.Second}

	if _, err := worker.New(cfg, w.pool, w.files, &extract.Fake{}, nil, analyze.NewFakeEmbedder(), budgetFor(t, w)); err == nil {
		t.Fatal("expected an error without an AI extractor")
	}
	if _, err := worker.New(cfg, w.pool, w.files, &extract.Fake{}, analyze.NewFake(), nil, budgetFor(t, w)); err == nil {
		t.Fatal("expected an error without an embedder")
	}
	if _, err := worker.New(cfg, w.pool, w.files, &extract.Fake{}, analyze.NewFake(), analyze.NewFakeEmbedder(), nil); err == nil {
		t.Fatal("expected an error without a budget")
	}
}

// NewAnalysis is the one place that builds the AI parts from the settings, so
// the API and the worker program cannot drift apart.
func TestNewAnalysis(t *testing.T) {
	w := newWorld(t)

	t.Run("the fake provider", func(t *testing.T) {
		ai, embedder, budget, err := worker.NewAnalysis(analyze.Config{Provider: analyze.ProviderFake, DailyCallLimit: 5}, w.pool)
		if err != nil || budget == nil {
			t.Fatalf("unexpected result: budget %v, err %v", budget, err)
		}
		if _, ok := ai.(*analyze.Fake); !ok {
			t.Fatalf("expected a *Fake, got %T", ai)
		}
		if _, ok := embedder.(*analyze.FakeEmbedder); !ok {
			t.Fatalf("expected a *FakeEmbedder, got %T", embedder)
		}
	})

	t.Run("OpenAI", func(t *testing.T) {
		cfg := analyze.Config{
			Provider: analyze.ProviderOpenAI, OpenAIKey: "k", Model: "m",
			BaseURL: "https://example.test", Timeout: time.Second, MaxInputChars: 1000, DailyCallLimit: 5,
			EmbeddingModel: "e",
		}

		ai, _, _, err := worker.NewAnalysis(cfg, w.pool)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if _, ok := ai.(*analyze.OpenAI); !ok {
			t.Fatalf("expected a *OpenAI, got %T", ai)
		}
	})

	t.Run("a setting that cannot work is refused at startup", func(t *testing.T) {
		if _, _, _, err := worker.NewAnalysis(analyze.Config{Provider: analyze.ProviderOpenAI}, w.pool); err == nil {
			t.Fatal("expected an error for OpenAI with no key")
		}
		if _, _, _, err := worker.NewAnalysis(analyze.Config{Provider: analyze.ProviderFake, DailyCallLimit: -1}, w.pool); err == nil {
			t.Fatal("expected an error for a negative limit")
		}
	})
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
	broken, err := worker.New(cfg, w.pool, w.files, &extract.Fake{Err: extract.ErrUnreadablePDF}, analyze.NewFake(), analyze.NewFakeEmbedder(), budgetFor(t, w))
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
	fixed, err := worker.New(cfg, w.pool, w.files, &extract.Fake{Text: "SERVICE AGREEMENT"}, analyze.NewFake(), analyze.NewFakeEmbedder(), budgetFor(t, w))
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	cancel, done = run(fixed)
	defer cancel()
	eventually(t, "the document to be ready", func() bool { return w.status(t, doc.ID) == "ready" })
	cancel()
	waitDone(t, done)

	text, err := w.q.GetDocumentText(ctx, store.GetDocumentTextParams{TenantID: w.tenantID, DocumentID: doc.ID})
	if err != nil || text.Content != "SERVICE AGREEMENT" {
		t.Fatalf("expected the text of the second run, got %+v (err %v)", text, err)
	}
}

// The repair loop of the analysis: the AI gave a bad answer, the document
// failed, an admin reprocesses it, and the next worker finishes it WITHOUT
// reading the PDF again (the text is already saved).
func TestReprocessAfterABadAnalysisSkipsTheExtraction(t *testing.T) {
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

	// First run: the PDF is read, but the AI gives a bad answer.
	bad := analyze.NewFake()
	bad.Err = analyze.ErrInvalidResult
	first, err := worker.New(cfg, w.pool, w.files, w.extractor, bad, analyze.NewFakeEmbedder(), budgetFor(t, w))
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	cancel, done := run(first)
	eventually(t, "the document to fail", func() bool { return w.status(t, doc.ID) == "failed" })
	cancel()
	waitDone(t, done)

	// An admin asks again. The document goes back to where the text is saved.
	if _, err := document.NewService(w.pool, w.files).Reprocess(ctx, document.ReprocessInput{
		TenantID: w.tenantID, UserID: w.userID, Role: tenant.RoleAdmin, ID: doc.ID,
	}); err != nil {
		t.Fatalf("reprocess: %v", err)
	}
	if got := w.status(t, doc.ID); got != "text_extracted" {
		t.Fatalf("expected text_extracted, got %q", got)
	}

	// Second run: the AI works. The PDF extractor must not be used at all.
	pdfTool := &extract.Fake{Err: errors.New("the PDF must not be read again")}
	second, err := worker.New(cfg, w.pool, w.files, pdfTool, analyze.NewFake(), analyze.NewFakeEmbedder(), budgetFor(t, w))
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	cancel, done = run(second)
	defer cancel()
	eventually(t, "the document to be ready", func() bool { return w.status(t, doc.ID) == "ready" })
	cancel()
	waitDone(t, done)

	if pdfTool.Calls() != 0 {
		t.Fatalf("the PDF was read again (%d calls)", pdfTool.Calls())
	}
}

// The repair loop of the embeddings: they failed, an admin reprocesses, and the
// next worker finishes the document WITHOUT analyzing it (and paying) again.
func TestReprocessAfterFailedEmbeddingsSkipsTheAnalysis(t *testing.T) {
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

	broken := analyze.NewFakeEmbedder()
	broken.Err = analyze.ErrRejected
	first, err := worker.New(cfg, w.pool, w.files, w.extractor, analyze.NewFake(), broken, budgetFor(t, w))
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	cancel, done := run(first)
	eventually(t, "the document to fail", func() bool { return w.status(t, doc.ID) == "failed" })
	cancel()
	waitDone(t, done)

	if _, err := document.NewService(w.pool, w.files).Reprocess(ctx, document.ReprocessInput{
		TenantID: w.tenantID, UserID: w.userID, Role: tenant.RoleAdmin, ID: doc.ID,
	}); err != nil {
		t.Fatalf("reprocess: %v", err)
	}
	if got := w.status(t, doc.ID); got != "analyzed" {
		t.Fatalf("expected analyzed, got %q", got)
	}

	ai := analyze.NewFake()
	second, err := worker.New(cfg, w.pool, w.files, w.extractor, ai, analyze.NewFakeEmbedder(), budgetFor(t, w))
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	cancel, done = run(second)
	defer cancel()
	eventually(t, "the document to be ready", func() bool { return w.status(t, doc.ID) == "ready" })
	cancel()
	waitDone(t, done)

	if ai.Calls() != 0 {
		t.Fatalf("the document was analyzed again (%d calls)", ai.Calls())
	}
}
