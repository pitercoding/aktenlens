// Package worker does the background work of the queue. A handler knows how to
// do one kind of job (this file: extract_text). It does not take jobs from the
// queue and does not say if a job is done or failed: that is the job of the
// worker pool, which calls the handler and reports the result.
package worker

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/extract"
	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/tracing"
)

// Audit log actions written by the worker. They have no user: the system did
// them. Like all audit entries, they hold ids only.
const (
	ActionTextExtracted = "document.text_extracted"
	ActionFailed        = "document.failed"
)

// ExtractText does the extract_text job: it reads the stored PDF, extracts its
// text and saves it.
type ExtractText struct {
	pool      *pgxpool.Pool
	files     storage.Storage
	extractor extract.TextExtractor
}

// NewExtractText builds the handler. The extractor is an interface, so tests
// use a fake and production uses pdftotext.
func NewExtractText(pool *pgxpool.Pool, files storage.Storage, extractor extract.TextExtractor) *ExtractText {
	return &ExtractText{pool: pool, files: files, extractor: extractor}
}

// Handle does the job. It returns nil when the text was saved.
//
// On an error it tells the pool what kind it is, through the error itself:
//
//   - wraps jobs.ErrPermanent: trying again cannot help (the document is gone,
//     the file is gone, the PDF is unreadable);
//   - any other error: it may work next time (the storage was down, the tool
//     took too long).
//
// When the failure is the last one (jobs.IsFinal), the document is also marked
// as failed, so the user can see it. A failure that will be retried leaves the
// document as it was. Handle never reports the result to the queue: the pool
// does that with the error it returns.
func (h *ExtractText) Handle(ctx context.Context, job jobs.Job) error {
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

func (h *ExtractText) run(ctx context.Context, job jobs.Job) error {
	// The job names its tenant, and every query uses it: a document of another
	// tenant is "not found", exactly like a document that does not exist.
	doc, err := store.New(h.pool).GetDocument(ctx, store.GetDocumentParams{
		TenantID: job.TenantID,
		ID:       job.DocumentID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("the document was not found: %w", jobs.ErrPermanent)
	}
	if err != nil {
		return fmt.Errorf("read the document: %w", err)
	}

	file, err := h.files.Open(ctx, doc.StorageKey)
	if errors.Is(err, storage.ErrNotFound) {
		return fmt.Errorf("the stored file is missing: %w", jobs.ErrPermanent)
	}
	if err != nil {
		return fmt.Errorf("open the stored file: %w", err)
	}
	defer func() { _ = file.Close() }()

	spanCtx, span := tracing.Start(ctx, "pdf extract text")
	text, err := h.extractor.Extract(spanCtx, file)
	tracing.End(span, err)
	if errors.Is(err, extract.ErrUnreadablePDF) || errors.Is(err, extract.ErrInputTooLarge) {
		// The same file will fail the same way every time.
		return fmt.Errorf("%w: %w", jobs.ErrPermanent, err)
	}
	if err != nil {
		return fmt.Errorf("extract the text: %w", err)
	}

	return h.save(ctx, job, text)
}

// save writes the text and moves the document forward, in one transaction: a
// document is "text_extracted" only if its text is saved.
func (h *ExtractText) save(ctx context.Context, job jobs.Job, text string) error {
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	// After a successful Commit, Rollback does nothing.
	defer func() { _ = tx.Rollback(ctx) }()

	q := store.New(tx)

	// Saving again replaces the text, so a job that runs twice is harmless.
	saved, err := q.UpsertDocumentText(ctx, store.UpsertDocumentTextParams{
		DocumentID: job.DocumentID,
		TenantID:   job.TenantID,
		Content:    text,
	})
	if err != nil {
		return fmt.Errorf("save the text: %w", err)
	}
	if saved == 0 {
		// Cannot happen: the document was just read with this tenant.
		return errors.New("save the text: the text belongs to another tenant")
	}

	moved, err := q.MarkDocumentTextExtracted(ctx, store.MarkDocumentTextExtractedParams{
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
			Action:   ActionTextExtracted,
			TargetID: &job.DocumentID,
		})
		if err != nil {
			return fmt.Errorf("write the audit entry: %w", err)
		}

		// The next step. It is queued in this same transaction: the text is saved
		// and the analysis is queued, or neither. Only when the step really
		// happened, so a repeated run does not queue the analysis again.
		if err := queueNext(ctx, q, job, jobs.KindAnalyze); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	return nil
}

// queueNext puts the job of the next step of the document in the queue. If a job
// of that kind already exists (an earlier run that finished or gave up), it is
// started again: its input is new, so the step must run again. A job that is
// queued or running is left alone.
func queueNext(ctx context.Context, q *store.Queries, job jobs.Job, kind string) error {
	next := jobs.EnqueueInput{TenantID: job.TenantID, DocumentID: job.DocumentID, Kind: kind}

	created, err := jobs.Enqueue(ctx, q, next)
	if err != nil {
		return fmt.Errorf("queue the %s job: %w", kind, err)
	}
	if created {
		return nil
	}

	if _, err := jobs.Requeue(ctx, q, next); err != nil {
		return fmt.Errorf("queue the %s job again: %w", kind, err)
	}

	return nil
}

// markFailed sets the document as failed and records it. Both handlers use it
// when their job fails for good.
func markFailed(ctx context.Context, pool *pgxpool.Pool, job jobs.Job) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("mark failed: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := store.New(tx)

	changed, err := q.MarkDocumentFailed(ctx, store.MarkDocumentFailedParams{
		TenantID: job.TenantID,
		ID:       job.DocumentID,
	})
	if err != nil {
		return fmt.Errorf("mark failed: %w", err)
	}

	// 0 rows: the document does not exist (or is already failed). Nothing to
	// record.
	if changed == 1 {
		err = q.CreateAuditEntry(ctx, store.CreateAuditEntryParams{
			TenantID: job.TenantID,
			Action:   ActionFailed,
			TargetID: &job.DocumentID,
		})
		if err != nil {
			return fmt.Errorf("mark failed: audit entry: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("mark failed: commit: %w", err)
	}

	return nil
}
