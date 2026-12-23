package worker_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/worker"
)

const storedText = "SERVICE AGREEMENT between Acme GmbH and Beta AG"

// today is the day of the fixed clock of the budget.
var (
	budgetNow = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	today     = time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
)

// analyzeWorld is a world (one tenant, one user) with an Analyze handler wired
// to a fake extractor and a budget with a fixed clock.
type analyzeWorld struct {
	*world
	ai      *analyze.Fake
	budget  *analyze.Budget
	handler *worker.Analyze
}

func newAnalyzeWorld(t *testing.T, dailyLimit int) *analyzeWorld {
	t.Helper()

	w := newWorld(t)
	ai := analyze.NewFake()

	budget, err := analyze.NewBudget(w.pool, dailyLimit, analyze.WithBudgetClock(func() time.Time { return budgetNow }))
	if err != nil {
		t.Fatalf("new budget: %v", err)
	}

	return &analyzeWorld{world: w, ai: ai, budget: budget, handler: worker.NewAnalyze(w.pool, ai, budget)}
}

// textExtracted makes a document that is ready for the analysis: its text is
// saved and its status is text_extracted, like the extract_text job leaves it.
func (w *analyzeWorld) textExtracted(t *testing.T, text string) store.Document {
	t.Helper()
	ctx := context.Background()

	doc := w.upload(t)

	if _, err := w.q.UpsertDocumentText(ctx, store.UpsertDocumentTextParams{
		DocumentID: doc.ID, TenantID: w.tenantID, Content: text,
	}); err != nil {
		t.Fatalf("save text: %v", err)
	}
	if n, err := w.q.MarkDocumentTextExtracted(ctx, store.MarkDocumentTextExtractedParams{TenantID: w.tenantID, ID: doc.ID}); err != nil || n != 1 {
		t.Fatalf("mark text_extracted: %d rows, err %v", n, err)
	}

	return doc
}

// claimAnalyze queues the analyze job of the document and takes it.
func (w *analyzeWorld) claimAnalyze(t *testing.T, doc store.Document) jobs.Job {
	t.Helper()
	ctx := context.Background()

	if _, err := jobs.Enqueue(ctx, w.q, jobs.EnqueueInput{
		TenantID: w.tenantID, DocumentID: doc.ID, Kind: jobs.KindAnalyze,
	}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	job, err := jobs.NewQueue(w.pool).Claim(ctx)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}

	return job
}

// usage returns the AI usage of the tenant today, and false when there is none.
func (w *analyzeWorld) usage(t *testing.T) (store.LlmUsage, bool) {
	t.Helper()

	u, err := w.q.GetLLMUsage(context.Background(), store.GetLLMUsageParams{TenantID: w.tenantID, Day: today})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.LlmUsage{}, false
	}
	if err != nil {
		t.Fatalf("get usage: %v", err)
	}

	return u, true
}

func (w *analyzeWorld) extraction(t *testing.T, id uuid.UUID) (store.Extraction, bool) {
	t.Helper()

	row, err := w.q.GetExtraction(context.Background(), store.GetExtractionParams{TenantID: w.tenantID, DocumentID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Extraction{}, false
	}
	if err != nil {
		t.Fatalf("get extraction: %v", err)
	}

	return row, true
}

func TestAnalyzeSuccess(t *testing.T) {
	ctx := context.Background()

	t.Run("saves the extraction, moves the document forward and records it", func(t *testing.T) {
		w := newAnalyzeWorld(t, 20)
		doc := w.textExtracted(t, storedText)

		if err := w.handler.Handle(ctx, w.claimAnalyze(t, doc)); err != nil {
			t.Fatalf("handle: %v", err)
		}

		got, ok := w.extraction(t, doc.ID)
		if !ok {
			t.Fatal("expected the extraction to be saved")
		}
		if got.DocType != "contract" || got.Model != "fake-model" ||
			got.AmountCents == nil || *got.AmountCents != 1250000 ||
			got.Currency == nil || *got.Currency != "EUR" ||
			got.StartDate == nil || got.StartDate.Format("2006-01-02") != "2026-01-01" ||
			got.EndDate == nil || got.EndDate.Format("2006-01-02") != "2026-12-31" ||
			got.NoticePeriodDays == nil || *got.NoticePeriodDays != 90 {
			t.Fatalf("unexpected extraction: %+v", got)
		}

		var parties []string
		if err := json.Unmarshal(got.Parties, &parties); err != nil || len(parties) != 2 || parties[0] != "Acme GmbH" {
			t.Fatalf("unexpected parties %s (err %v)", got.Parties, err)
		}
		// raw is the answer of the model, exactly as it came.
		if !jsonEqual(t, got.Raw, w.ai.Out.Raw) {
			t.Fatalf("raw must be the answer of the model, got %s", got.Raw)
		}

		if status := w.status(t, doc.ID); status != "analyzed" {
			t.Fatalf("expected analyzed, got %q", status)
		}
		if n := w.audit(t, worker.ActionAnalyzed, doc.ID); n != 1 {
			t.Fatalf("expected 1 audit entry by the system, got %d", n)
		}
	})

	t.Run("the extractor receives the saved text, once", func(t *testing.T) {
		w := newAnalyzeWorld(t, 20)
		doc := w.textExtracted(t, storedText)

		if err := w.handler.Handle(ctx, w.claimAnalyze(t, doc)); err != nil {
			t.Fatalf("handle: %v", err)
		}

		if w.ai.Calls() != 1 || w.ai.LastText() != storedText {
			t.Fatalf("expected 1 call with the saved text, got %d calls and %q", w.ai.Calls(), w.ai.LastText())
		}
	})

	t.Run("counts the call and the tokens in the budget of the tenant", func(t *testing.T) {
		w := newAnalyzeWorld(t, 20)
		doc := w.textExtracted(t, storedText)

		if err := w.handler.Handle(ctx, w.claimAnalyze(t, doc)); err != nil {
			t.Fatalf("handle: %v", err)
		}

		u, ok := w.usage(t)
		if !ok || u.Calls != 1 || u.InputTokens != 1200 || u.OutputTokens != 150 {
			t.Fatalf("expected 1 call, 1200 in and 150 out, got %+v (found %v)", u, ok)
		}
	})

	// A job can run twice (a crash after the work but before "done"). The
	// second run must not pay for the same document again.
	t.Run("running the same job twice does not call the AI twice", func(t *testing.T) {
		w := newAnalyzeWorld(t, 20)
		doc := w.textExtracted(t, storedText)
		job := w.claimAnalyze(t, doc)

		if err := w.handler.Handle(ctx, job); err != nil {
			t.Fatalf("first run: %v", err)
		}
		if err := w.handler.Handle(ctx, job); err != nil {
			t.Fatalf("second run: %v", err)
		}

		if w.ai.Calls() != 1 {
			t.Fatalf("expected 1 call, got %d", w.ai.Calls())
		}
		if u, _ := w.usage(t); u.Calls != 1 {
			t.Fatalf("expected 1 call in the budget, got %d", u.Calls)
		}
		if n := w.audit(t, worker.ActionAnalyzed, doc.ID); n != 1 {
			t.Fatalf("expected 1 audit entry, got %d", n)
		}
	})

	// The extraction exists but the document did not move forward (an older
	// run was cut before the status changed): finish it without paying again.
	t.Run("an existing extraction is reused, with no AI call", func(t *testing.T) {
		w := newAnalyzeWorld(t, 20)
		doc := w.textExtracted(t, storedText)

		if _, err := w.q.UpsertExtraction(ctx, store.UpsertExtractionParams{
			DocumentID: doc.ID, TenantID: w.tenantID, DocType: "invoice",
			Parties: []byte(`[]`), Raw: []byte(`{}`), Model: "older-model",
		}); err != nil {
			t.Fatalf("seed extraction: %v", err)
		}

		if err := w.handler.Handle(ctx, w.claimAnalyze(t, doc)); err != nil {
			t.Fatalf("handle: %v", err)
		}

		if w.ai.Calls() != 0 {
			t.Fatalf("expected no AI call, got %d", w.ai.Calls())
		}
		if got, _ := w.extraction(t, doc.ID); got.Model != "older-model" {
			t.Fatalf("the old extraction must be kept, got %+v", got)
		}
		if status := w.status(t, doc.ID); status != "analyzed" {
			t.Fatalf("expected analyzed, got %q", status)
		}
	})
}

// A failure that will be retried must leave the document alone: it is still
// waiting. Only the last failure marks it as failed.
func TestAnalyzeProviderFailures(t *testing.T) {
	ctx := context.Background()

	t.Run("a bad answer is permanent, fails the document and still counts the call", func(t *testing.T) {
		w := newAnalyzeWorld(t, 20)
		w.ai.Err = fmt.Errorf("%w: the document type is not one we know", analyze.ErrInvalidResult)
		doc := w.textExtracted(t, storedText)

		err := w.handler.Handle(ctx, w.claimAnalyze(t, doc)) // attempt 1 of 5

		if !errors.Is(err, jobs.ErrPermanent) || !errors.Is(err, analyze.ErrInvalidResult) {
			t.Fatalf("expected a permanent error that keeps its cause, got %v", err)
		}
		if status := w.status(t, doc.ID); status != "failed" {
			t.Fatalf("expected failed, got %q", status)
		}
		if n := w.audit(t, worker.ActionFailed, doc.ID); n != 1 {
			t.Fatalf("expected 1 audit entry, got %d", n)
		}
		if _, ok := w.extraction(t, doc.ID); ok {
			t.Fatal("no extraction may be saved")
		}
		// The provider did the work (and charged for it), so the call counts.
		if u, _ := w.usage(t); u.Calls != 1 {
			t.Fatalf("expected the call to count, got %d", u.Calls)
		}
	})

	t.Run("a request the provider rejected is permanent", func(t *testing.T) {
		w := newAnalyzeWorld(t, 20)
		w.ai.Err = fmt.Errorf("%w (status 400)", analyze.ErrRejected)
		doc := w.textExtracted(t, storedText)

		err := w.handler.Handle(ctx, w.claimAnalyze(t, doc))

		if !errors.Is(err, jobs.ErrPermanent) {
			t.Fatalf("expected a permanent error, got %v", err)
		}
	})

	// The provider is down or refuses our key: the call cost nothing, so the
	// place in the budget goes back, and the job is tried again later.
	for name, cause := range map[string]error{
		"the provider is not available": fmt.Errorf("%w (status 503)", analyze.ErrUnavailable),
		"the key was refused":           fmt.Errorf("%w (status 401)", analyze.ErrConfig),
	} {
		t.Run(name+": retried, document untouched, budget given back", func(t *testing.T) {
			w := newAnalyzeWorld(t, 20)
			w.ai.Err = cause
			doc := w.textExtracted(t, storedText)

			err := w.handler.Handle(ctx, w.claimAnalyze(t, doc)) // attempt 1 of 5

			if err == nil || errors.Is(err, jobs.ErrPermanent) || !errors.Is(err, cause) {
				t.Fatalf("expected a plain error with its cause, got %v", err)
			}
			if status := w.status(t, doc.ID); status != "text_extracted" {
				t.Fatalf("the document must stay text_extracted, got %q", status)
			}
			if n := w.audit(t, worker.ActionFailed, doc.ID); n != 0 {
				t.Fatalf("no failure entry yet, got %d", n)
			}
			if u, ok := w.usage(t); !ok || u.Calls != 0 {
				t.Fatalf("the place must be given back, got %+v (found %v)", u, ok)
			}
		})
	}

	t.Run("the same outage on the last attempt fails the document", func(t *testing.T) {
		w := newAnalyzeWorld(t, 20)
		w.ai.Err = analyze.ErrUnavailable
		doc := w.textExtracted(t, storedText)
		job := w.claimAnalyze(t, doc)
		job.Attempt = job.MaxAttempts

		err := w.handler.Handle(ctx, job)

		if !errors.Is(err, analyze.ErrUnavailable) {
			t.Fatalf("expected the cause, got %v", err)
		}
		if status := w.status(t, doc.ID); status != "failed" {
			t.Fatalf("expected failed, got %q", status)
		}
	})

	// We do not know if the call reached the provider, so the place is kept:
	// better to count a call too much than to pay for one that was not counted.
	t.Run("an unknown error is retried and keeps the place in the budget", func(t *testing.T) {
		w := newAnalyzeWorld(t, 20)
		w.ai.Err = errors.New("something odd")
		doc := w.textExtracted(t, storedText)

		err := w.handler.Handle(ctx, w.claimAnalyze(t, doc))

		if err == nil || errors.Is(err, jobs.ErrPermanent) {
			t.Fatalf("expected a plain error, got %v", err)
		}
		if u, _ := w.usage(t); u.Calls != 1 {
			t.Fatalf("expected the call to stay counted, got %d", u.Calls)
		}
	})

	// The extractor is trusted to return a checked answer, but the handler
	// checks the raw answer again: what is saved must pass Parse.
	t.Run("an answer that does not pass the check is never saved", func(t *testing.T) {
		w := newAnalyzeWorld(t, 20)
		w.ai.Out.Raw = []byte(`{"doc_type":"hack","parties":[],"amount_cents":null,"currency":null,` +
			`"start_date":null,"end_date":null,"notice_period_days":null}`)
		doc := w.textExtracted(t, storedText)

		err := w.handler.Handle(ctx, w.claimAnalyze(t, doc))

		if !errors.Is(err, jobs.ErrPermanent) || !errors.Is(err, analyze.ErrInvalidResult) {
			t.Fatalf("expected a permanent invalid-result error, got %v", err)
		}
		if _, ok := w.extraction(t, doc.ID); ok {
			t.Fatal("nothing may be saved")
		}
	})

	t.Run("a canceled context never fails the document", func(t *testing.T) {
		w := newAnalyzeWorld(t, 20)
		doc := w.textExtracted(t, storedText)
		job := w.claimAnalyze(t, doc)
		job.Attempt = job.MaxAttempts

		canceled, cancel := context.WithCancel(ctx)
		cancel()

		err := w.handler.Handle(canceled, job)

		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if status := w.status(t, doc.ID); status != "text_extracted" {
			t.Fatalf("the document must stay text_extracted, got %q", status)
		}
	})
}

func TestAnalyzeBudget(t *testing.T) {
	ctx := context.Background()

	t.Run("a tenant over its daily limit is refused without calling the AI", func(t *testing.T) {
		w := newAnalyzeWorld(t, 1)
		if _, err := w.budget.Reserve(ctx, w.tenantID); err != nil { // uses the only place
			t.Fatalf("reserve: %v", err)
		}
		doc := w.textExtracted(t, storedText)

		err := w.handler.Handle(ctx, w.claimAnalyze(t, doc))

		if !errors.Is(err, jobs.ErrPermanent) || !errors.Is(err, analyze.ErrBudgetExceeded) {
			t.Fatalf("expected a permanent budget error, got %v", err)
		}
		if w.ai.Calls() != 0 {
			t.Fatalf("the AI must not be called, got %d calls", w.ai.Calls())
		}
		if status := w.status(t, doc.ID); status != "failed" {
			t.Fatalf("expected failed (it can be reprocessed tomorrow), got %q", status)
		}
	})

	t.Run("a limit of zero turns the AI off", func(t *testing.T) {
		w := newAnalyzeWorld(t, 0)
		doc := w.textExtracted(t, storedText)

		err := w.handler.Handle(ctx, w.claimAnalyze(t, doc))

		if !errors.Is(err, analyze.ErrBudgetExceeded) || w.ai.Calls() != 0 {
			t.Fatalf("expected a budget error and no call, got %v (%d calls)", err, w.ai.Calls())
		}
	})

	t.Run("another tenant does not use up this tenant's budget", func(t *testing.T) {
		w := newAnalyzeWorld(t, 1)
		other, err := w.q.CreateTenant(ctx, "Other GmbH")
		if err != nil {
			t.Fatalf("create tenant: %v", err)
		}
		if _, err := w.budget.Reserve(ctx, other.ID); err != nil {
			t.Fatalf("reserve: %v", err)
		}
		doc := w.textExtracted(t, storedText)

		if err := w.handler.Handle(ctx, w.claimAnalyze(t, doc)); err != nil {
			t.Fatalf("handle: %v", err)
		}
	})
}

func TestAnalyzeRefusesWhatCannotBeAnalyzed(t *testing.T) {
	ctx := context.Background()

	// A scan has no text. Asking the AI about nothing would cost money and
	// invent an answer.
	t.Run("a document with no text is permanent and costs nothing", func(t *testing.T) {
		for _, text := range []string{"", "   \n\t "} {
			w := newAnalyzeWorld(t, 20)
			doc := w.textExtracted(t, text)

			err := w.handler.Handle(ctx, w.claimAnalyze(t, doc))

			if !errors.Is(err, jobs.ErrPermanent) {
				t.Fatalf("text %q: expected a permanent error, got %v", text, err)
			}
			if w.ai.Calls() != 0 {
				t.Fatalf("text %q: the AI must not be called", text)
			}
			if _, ok := w.usage(t); ok {
				t.Fatalf("text %q: no place may be taken from the budget", text)
			}
			if status := w.status(t, doc.ID); status != "failed" {
				t.Fatalf("text %q: expected failed, got %q", text, status)
			}
		}
	})

	t.Run("a missing text is permanent", func(t *testing.T) {
		w := newAnalyzeWorld(t, 20)
		doc := w.textExtracted(t, storedText)
		if _, err := w.pool.Exec(ctx, `DELETE FROM document_texts WHERE document_id = $1`, doc.ID); err != nil {
			t.Fatalf("delete text: %v", err)
		}

		err := w.handler.Handle(ctx, w.claimAnalyze(t, doc))

		if !errors.Is(err, jobs.ErrPermanent) || w.ai.Calls() != 0 {
			t.Fatalf("expected a permanent error and no call, got %v (%d calls)", err, w.ai.Calls())
		}
	})

	t.Run("a document deleted meanwhile is permanent", func(t *testing.T) {
		w := newAnalyzeWorld(t, 20)
		doc := w.textExtracted(t, storedText)
		job := w.claimAnalyze(t, doc)
		if _, err := w.q.DeleteDocument(ctx, store.DeleteDocumentParams{TenantID: w.tenantID, ID: doc.ID}); err != nil {
			t.Fatalf("delete document: %v", err)
		}

		err := w.handler.Handle(ctx, job)

		if !errors.Is(err, jobs.ErrPermanent) || w.ai.Calls() != 0 {
			t.Fatalf("expected a permanent error and no call, got %v (%d calls)", err, w.ai.Calls())
		}
	})

	// The job is for a document whose text was not extracted: something is
	// wrong, and we must not spend money to find out.
	t.Run("a document that is not ready is permanent", func(t *testing.T) {
		w := newAnalyzeWorld(t, 20)
		doc := w.upload(t) // status uploaded, no text
		if _, err := w.q.UpsertDocumentText(ctx, store.UpsertDocumentTextParams{
			DocumentID: doc.ID, TenantID: w.tenantID, Content: storedText,
		}); err != nil {
			t.Fatalf("save text: %v", err)
		}

		err := w.handler.Handle(ctx, w.claimAnalyze(t, doc))

		if !errors.Is(err, jobs.ErrPermanent) || w.ai.Calls() != 0 {
			t.Fatalf("expected a permanent error and no call, got %v (%d calls)", err, w.ai.Calls())
		}
	})

	t.Run("a document that is already ready is a success with no call", func(t *testing.T) {
		w := newAnalyzeWorld(t, 20)
		doc := w.textExtracted(t, storedText)
		if _, err := w.pool.Exec(ctx, `UPDATE documents SET status = 'ready' WHERE id = $1`, doc.ID); err != nil {
			t.Fatalf("set status: %v", err)
		}

		if err := w.handler.Handle(ctx, w.claimAnalyze(t, doc)); err != nil {
			t.Fatalf("handle: %v", err)
		}
		if w.ai.Calls() != 0 {
			t.Fatalf("expected no call, got %d", w.ai.Calls())
		}
		if status := w.status(t, doc.ID); status != "ready" {
			t.Fatalf("the document must stay ready, got %q", status)
		}
	})
}

// A job always names its tenant. With the wrong tenant, the document does not
// exist, so the text of another tenant never reaches the AI.
func TestAnalyzeIsScopedByTenant(t *testing.T) {
	ctx := context.Background()
	w := newAnalyzeWorld(t, 20)
	doc := w.textExtracted(t, storedText)

	other, err := w.q.CreateTenant(ctx, "Other GmbH")
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}

	job := w.claimAnalyze(t, doc)
	job.TenantID = other.ID

	err = w.handler.Handle(ctx, job)

	if !errors.Is(err, jobs.ErrPermanent) {
		t.Fatalf("expected a permanent error, got %v", err)
	}
	if w.ai.Calls() != 0 {
		t.Fatal("the text of another tenant must never be sent to the AI")
	}
	if status := w.status(t, doc.ID); status != "text_extracted" {
		t.Fatalf("the document of the real tenant must be untouched, got %q", status)
	}
}

func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()

	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("not JSON: %v", err)
	}

	xb, _ := json.Marshal(x)
	yb, _ := json.Marshal(y)

	return string(xb) == string(yb)
}

// The next step of the pipeline is queued together with the result.
func TestAnalyzeQueuesTheEmbeddings(t *testing.T) {
	ctx := context.Background()
	w := newAnalyzeWorld(t, 20)
	doc := w.textExtracted(t, storedText)
	job := w.claimAnalyze(t, doc)

	embedJobs := func() (n int) {
		t.Helper()

		err := w.pool.QueryRow(ctx,
			`SELECT count(*) FROM jobs WHERE document_id = $1 AND kind = 'embed' AND status = 'queued'`, doc.ID).Scan(&n)
		if err != nil {
			t.Fatalf("count: %v", err)
		}

		return n
	}

	if err := w.handler.Handle(ctx, job); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if n := embedJobs(); n != 1 {
		t.Fatalf("expected 1 queued embed job, got %d", n)
	}

	// A repeated run must not start a finished embed job again.
	if _, err := w.pool.Exec(ctx, `UPDATE jobs SET status = 'succeeded' WHERE kind = 'embed'`); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if err := w.handler.Handle(ctx, job); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if n := embedJobs(); n != 0 {
		t.Fatalf("the embeddings were queued again (%d)", n)
	}
}
