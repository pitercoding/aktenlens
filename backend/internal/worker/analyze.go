package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/tracing"
)

// ActionAnalyzed is the audit log action written when a document is analyzed.
// Like the other actions of the worker, it has no user: the system did it.
const ActionAnalyzed = "document.analyzed"

// budgetTimeout is how long the bookkeeping of the budget may take after a call,
// even when the worker is shutting down.
const budgetTimeout = 5 * time.Second

// Analyze does the analyze job: it reads the saved text, asks the AI what the
// document says, checks the answer and saves it.
type Analyze struct {
	pool      *pgxpool.Pool
	extractor analyze.Extractor
	budget    *analyze.Budget
}

// NewAnalyze builds the handler. The extractor is an interface, so tests use a
// fake and production uses the real provider. The budget limits the calls of
// each tenant per day.
func NewAnalyze(pool *pgxpool.Pool, extractor analyze.Extractor, budget *analyze.Budget) *Analyze {
	return &Analyze{pool: pool, extractor: extractor, budget: budget}
}

// Handle does the job. It returns nil when the document is analyzed (or already
// was).
//
// On an error it tells the pool what kind it is, through the error itself, like
// ExtractText.Handle:
//
//   - wraps jobs.ErrPermanent: trying again cannot help (the document is gone,
//     it has no text, the answer was bad, the daily limit was reached);
//   - any other error: it may work next time (the provider was down).
//
// When the failure is the last one (jobs.IsFinal), the document is also marked
// as failed, so the user can see it. A failure that will be retried leaves the
// document as it was.
func (h *Analyze) Handle(ctx context.Context, job jobs.Job) error {
	err := h.run(ctx, job)
	if err == nil {
		return nil
	}

	// If the context ended, the worker is shutting down and the work was cut
	// short. That says nothing about the document, so it is left alone.
	if ctx.Err() == nil && jobs.IsFinal(job, err) {
		if markErr := markFailed(ctx, h.pool, job); markErr != nil {
			return errors.Join(err, markErr)
		}
	}

	return err
}

func (h *Analyze) run(ctx context.Context, job jobs.Job) error {
	q := store.New(h.pool)

	// The job names its tenant, and every query uses it: a document of another
	// tenant is "not found", and its text never reaches the AI.
	doc, err := q.GetDocument(ctx, store.GetDocumentParams{TenantID: job.TenantID, ID: job.DocumentID})
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("the document was not found: %w", jobs.ErrPermanent)
	}
	if err != nil {
		return fmt.Errorf("read the document: %w", err)
	}

	switch doc.Status {
	case "analyzed", "ready":
		// A repeated job: the work is done, and it must not be paid for again.
		return nil
	case "text_extracted":
	default:
		return fmt.Errorf("the document is not ready to be analyzed (status %s): %w", doc.Status, jobs.ErrPermanent)
	}

	// An extraction already exists (a run that was cut before the status
	// changed): finish the step with no new call.
	_, err = q.GetExtraction(ctx, store.GetExtractionParams{TenantID: job.TenantID, DocumentID: job.DocumentID})
	if err == nil {
		return h.save(ctx, job, nil)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read the extraction: %w", err)
	}

	saved, err := q.GetDocumentText(ctx, store.GetDocumentTextParams{TenantID: job.TenantID, DocumentID: job.DocumentID})
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("the text of the document is missing: %w", jobs.ErrPermanent)
	}
	if err != nil {
		return fmt.Errorf("read the text: %w", err)
	}

	// A scan has no text. The AI would be paid to answer about nothing.
	if strings.TrimSpace(saved.Content) == "" {
		return fmt.Errorf("the document has no text to analyze: %w", jobs.ErrPermanent)
	}

	// Take a place in the budget BEFORE the call (see Budget.Reserve).
	reservation, err := h.budget.Reserve(ctx, job.TenantID)
	if errors.Is(err, analyze.ErrBudgetExceeded) {
		return fmt.Errorf("%w: %w", jobs.ErrPermanent, err)
	}
	if err != nil {
		return fmt.Errorf("reserve a call: %w", err)
	}

	spanCtx, span := tracing.Start(ctx, "ai extract")
	out, err := h.extractor.Extract(spanCtx, saved.Content)
	span.SetAttributes(tracing.ModelUsage(out.Model, out.Usage.InputTokens, out.Usage.OutputTokens)...)
	tracing.End(span, err)
	if err != nil {
		return h.providerError(ctx, reservation, err)
	}

	// The call is paid for, whatever happens next, so count the tokens now.
	h.record(ctx, job, reservation, out.Usage)

	// The extractor is trusted to return a checked answer, but this is the last
	// door before the database: check the raw answer again. What is saved is
	// exactly what passed.
	result, err := analyze.Parse(out.Raw)
	if err != nil {
		return fmt.Errorf("%w: %w", jobs.ErrPermanent, err)
	}

	return h.save(ctx, job, &extraction{result: result, raw: out.Raw, model: out.Model})
}

// providerError decides what a failed call means for the job and for the
// budget.
func (h *Analyze) providerError(ctx context.Context, reservation analyze.Reservation, err error) error {
	switch {
	case ctx.Err() != nil:
		// The worker is stopping. We do not know how far the call went, so the
		// place is kept, and the error says the context ended.
		return err

	case errors.Is(err, analyze.ErrUnavailable), errors.Is(err, analyze.ErrConfig):
		// The call did not reach the AI (it was down, or refused our key): it
		// cost nothing, so the place goes back, and the job is tried again later.
		h.release(ctx, reservation)

		return err

	case errors.Is(err, analyze.ErrInvalidResult), errors.Is(err, analyze.ErrRejected):
		// The AI answered (and charged), but the answer is useless, or the
		// request was refused. The same document will give the same result.
		return fmt.Errorf("%w: %w", jobs.ErrPermanent, err)

	default:
		// Unknown. It may have reached the AI, so the place is kept: better to
		// count a call too many than to pay for one that was not counted.
		return fmt.Errorf("ask the AI: %w", err)
	}
}

// record counts the tokens of a paid call. If it fails, it is logged and not
// returned: failing the job would make the next attempt pay for the same
// document again.
func (h *Analyze) record(ctx context.Context, job jobs.Job, reservation analyze.Reservation, usage analyze.Usage) {
	bg, cancel := budgetContext(ctx)
	defer cancel()

	if err := h.budget.Record(bg, reservation, usage); err != nil {
		slog.WarnContext(ctx, "could not count the tokens of an AI call",
			"tenant_id", job.TenantID, "document_id", job.DocumentID, "error", err)
	}
}

// release gives a place back to the budget. A failure is only logged: the worst
// that happens is one call counted too many.
func (h *Analyze) release(ctx context.Context, reservation analyze.Reservation) {
	bg, cancel := budgetContext(ctx)
	defer cancel()

	if err := h.budget.Release(bg, reservation); err != nil {
		slog.WarnContext(ctx, "could not give a place back to the AI budget",
			"tenant_id", reservation.TenantID, "error", err)
	}
}

// budgetContext is a context that outlives ctx (a worker shutting down must
// still finish the bookkeeping of a call that was made) but not for long.
func budgetContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), budgetTimeout)
}

// extraction is an answer that passed the check, with what is saved next to it.
type extraction struct {
	result analyze.Result
	raw    []byte
	model  string
}

// save writes the extraction (when there is one to write) and moves the document
// forward, in one transaction: a document is "analyzed" only if its extraction
// is saved.
func (h *Analyze) save(ctx context.Context, job jobs.Job, e *extraction) error {
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	// After a successful Commit, Rollback does nothing.
	defer func() { _ = tx.Rollback(ctx) }()

	q := store.New(tx)

	if e != nil {
		if err := saveExtraction(ctx, q, job, e); err != nil {
			return err
		}
	}

	moved, err := q.MarkDocumentAnalyzed(ctx, store.MarkDocumentAnalyzedParams{
		TenantID: job.TenantID,
		ID:       job.DocumentID,
	})
	if err != nil {
		return fmt.Errorf("update the status: %w", err)
	}

	// Only when the step really happened, so a second run adds no second entry.
	if moved == 1 {
		err = q.CreateAuditEntry(ctx, store.CreateAuditEntryParams{
			TenantID: job.TenantID,
			Action:   ActionAnalyzed,
			TargetID: &job.DocumentID,
		})
		if err != nil {
			return fmt.Errorf("write the audit entry: %w", err)
		}

		// The next step, queued in this same transaction. Only when the step
		// really happened, so a repeated run does not queue it again.
		if err := queueNext(ctx, q, job, jobs.KindEmbed); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	return nil
}

func saveExtraction(ctx context.Context, q *store.Queries, job jobs.Job, e *extraction) error {
	parties, err := json.Marshal(e.result.Parties)
	if err != nil {
		return fmt.Errorf("save the extraction: %w", err)
	}

	var notice *int32
	if e.result.NoticePeriodDays != nil {
		n := int32(*e.result.NoticePeriodDays) //nolint:gosec // G115: Parse limits it to 0..3650
		notice = &n
	}

	// Saving again replaces the extraction, so a job that runs twice is harmless.
	saved, err := q.UpsertExtraction(ctx, store.UpsertExtractionParams{
		DocumentID:       job.DocumentID,
		TenantID:         job.TenantID,
		DocType:          e.result.DocType,
		Parties:          parties,
		AmountCents:      e.result.AmountCents,
		Currency:         e.result.Currency,
		StartDate:        e.result.StartTime(),
		EndDate:          e.result.EndTime(),
		NoticePeriodDays: notice,
		Raw:              e.raw,
		Model:            e.model,
	})
	if err != nil {
		return fmt.Errorf("save the extraction: %w", err)
	}
	if saved == 0 {
		// Cannot happen: the document was just read with this tenant.
		return errors.New("save the extraction: it belongs to another tenant")
	}

	return nil
}
