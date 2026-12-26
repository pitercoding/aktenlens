package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/attribute"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
	"github.com/pitercoding/aktenlens/backend/internal/extract"
	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/tracing"
)

// ActionEmbedded is the audit log action written when a document can be
// searched. It has no user: the system did it.
const ActionEmbedded = "document.embedded"

// Embed does the embed job: it cuts the saved text into chunks, asks for the
// embedding of each one and saves them, so the document can be searched.
type Embed struct {
	pool     *pgxpool.Pool
	embedder analyze.Embedder
	budget   *analyze.Budget
}

// NewEmbed builds the handler. The budget does not limit the number of embed
// calls (only the tokens are counted), but a limit of 0 turns all AI off.
func NewEmbed(pool *pgxpool.Pool, embedder analyze.Embedder, budget *analyze.Budget) *Embed {
	return &Embed{pool: pool, embedder: embedder, budget: budget}
}

// Handle does the job. It returns nil when the document is ready (or already
// was). The errors work like those of Analyze.Handle.
func (h *Embed) Handle(ctx context.Context, job jobs.Job) error {
	err := h.run(ctx, job)
	if err == nil {
		return nil
	}

	if ctx.Err() == nil && jobs.IsFinal(job, err) {
		if markErr := markFailed(ctx, h.pool, job); markErr != nil {
			return errors.Join(err, markErr)
		}
	}

	return err
}

func (h *Embed) run(ctx context.Context, job jobs.Job) error {
	q := store.New(h.pool)

	// The job names its tenant, and every query uses it.
	doc, err := q.GetDocument(ctx, store.GetDocumentParams{TenantID: job.TenantID, ID: job.DocumentID})
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("the document was not found: %w", jobs.ErrPermanent)
	}
	if err != nil {
		return fmt.Errorf("read the document: %w", err)
	}

	switch doc.Status {
	case "ready":
		// A repeated job: the work is done, and it must not be paid for again.
		return nil
	case "analyzed":
	default:
		return fmt.Errorf("the document is not ready to be embedded (status %s): %w", doc.Status, jobs.ErrPermanent)
	}

	saved, err := q.GetDocumentText(ctx, store.GetDocumentTextParams{TenantID: job.TenantID, DocumentID: job.DocumentID})
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("the text of the document is missing: %w", jobs.ErrPermanent)
	}
	if err != nil {
		return fmt.Errorf("read the text: %w", err)
	}

	chunks := extract.SplitChunks(saved.Content)
	if len(chunks) == 0 {
		return fmt.Errorf("the document has no text to search: %w", jobs.ErrPermanent)
	}

	if !h.budget.Enabled() {
		return fmt.Errorf("%w: %w", jobs.ErrPermanent, analyze.ErrBudgetExceeded)
	}

	spanCtx, span := tracing.Start(ctx, "ai embed", attribute.Int("aktenlens.ai.texts", len(chunks)))
	out, err := h.embedder.Embed(spanCtx, chunks)
	span.SetAttributes(tracing.ModelUsage(h.embedder.Model(), out.Usage.InputTokens, out.Usage.OutputTokens)...)
	tracing.End(span, err)
	if errors.Is(err, analyze.ErrInvalidResult) || errors.Is(err, analyze.ErrRejected) {
		// The same text will give the same result.
		return fmt.Errorf("%w: %w", jobs.ErrPermanent, err)
	}
	if err != nil {
		return fmt.Errorf("make the embeddings: %w", err)
	}

	// Paid for, whatever happens next.
	h.record(ctx, job, out.Usage)

	if len(out.Vectors) != len(chunks) {
		return fmt.Errorf("%w: %w", jobs.ErrPermanent, analyze.ErrInvalidResult)
	}

	return h.save(ctx, job, chunks, out.Vectors)
}

// record counts the tokens. A failure is only logged: failing the job would
// make the next attempt pay for the same document again.
func (h *Embed) record(ctx context.Context, job jobs.Job, usage analyze.Usage) {
	bg, cancel := budgetContext(ctx)
	defer cancel()

	if err := h.budget.RecordEmbedding(bg, job.TenantID, usage); err != nil {
		slog.WarnContext(ctx, "could not count the tokens of the embeddings",
			"tenant_id", job.TenantID, "document_id", job.DocumentID, "error", err)
	}
}

// save replaces the chunks of the document and moves it to ready, in one
// transaction: a document is "ready" only if all its chunks are saved.
func (h *Embed) save(ctx context.Context, job jobs.Job, chunks []string, vectors [][]float32) error {
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	// After a successful Commit, Rollback does nothing.
	defer func() { _ = tx.Rollback(ctx) }()

	q := store.New(tx)

	// First, because it locks the document: two runs of the same job cannot
	// write its chunks at the same time.
	moved, err := q.MarkDocumentReady(ctx, store.MarkDocumentReadyParams{TenantID: job.TenantID, ID: job.DocumentID})
	if err != nil {
		return fmt.Errorf("update the status: %w", err)
	}
	if moved == 0 {
		// Someone else finished it (or deleted it) in the meantime.
		return nil
	}

	if _, err := q.DeleteChunks(ctx, store.DeleteChunksParams{TenantID: job.TenantID, DocumentID: job.DocumentID}); err != nil {
		return fmt.Errorf("delete the old chunks: %w", err)
	}
	for i, content := range chunks {
		err := q.InsertChunk(ctx, store.InsertChunkParams{
			TenantID:   job.TenantID,
			DocumentID: job.DocumentID,
			Position:   int32(i), //nolint:gosec // G115: at most extract.MaxChunks
			Content:    content,
			Embedding:  store.VectorLiteral(vectors[i]),
			Model:      h.embedder.Model(),
		})
		if err != nil {
			return fmt.Errorf("save a chunk: %w", err)
		}
	}

	err = q.CreateAuditEntry(ctx, store.CreateAuditEntryParams{
		TenantID: job.TenantID,
		Action:   ActionEmbedded,
		TargetID: &job.DocumentID,
	})
	if err != nil {
		return fmt.Errorf("write the audit entry: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	return nil
}
