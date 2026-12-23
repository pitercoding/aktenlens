package document_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/document"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/tenant"
)

// reprocessAs asks to reprocess a document of this world's tenant.
func (w world) reprocessAs(userID uuid.UUID, role tenant.Role, id uuid.UUID) (document.Document, error) {
	return w.svc.Reprocess(context.Background(), document.ReprocessInput{
		TenantID: w.tenantID,
		UserID:   userID,
		Role:     role,
		ID:       id,
	})
}

// exec runs one SQL statement that sets up a situation (a dead job, a failed
// document). The statement is always a literal from this file.
func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()

	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// jobState is the job of a document, as the database has it.
type jobState struct {
	Status    string
	Attempts  int
	LastError *string
	Count     int
}

func jobOf(t *testing.T, pool *pgxpool.Pool, docID uuid.UUID) jobState {
	t.Helper()

	var s jobState
	err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM jobs WHERE document_id = $1`, docID).Scan(&s.Count)
	if err != nil {
		t.Fatalf("count jobs: %v", err)
	}
	if s.Count == 0 {
		return s
	}

	err = pool.QueryRow(context.Background(),
		`SELECT status, attempts, last_error FROM jobs WHERE document_id = $1`, docID).
		Scan(&s.Status, &s.Attempts, &s.LastError)
	if err != nil {
		t.Fatalf("read job: %v", err)
	}

	return s
}

func statusOf(t *testing.T, w world, id uuid.UUID) string {
	t.Helper()

	doc, err := w.svc.Get(context.Background(), w.tenantID, id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}

	return doc.Status
}

// failedDocument uploads a document and puts it where a permanent failure
// leaves it: the document failed and its job is dead.
func failedDocument(t *testing.T, w world, seed string) document.Document {
	t.Helper()

	doc, err := w.upload(pdf(seed), seed+".pdf")
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	exec(t, w.pool, `UPDATE documents SET status = 'failed' WHERE id = $1`, doc.ID)
	exec(t, w.pool, `UPDATE jobs SET status = 'dead', attempts = 5, last_error = 'boom' WHERE document_id = $1`, doc.ID)

	return doc
}

// jobOfKind is the job of one kind of a document, or a zero value (Count 0) if
// there is none.
func jobOfKind(t *testing.T, pool *pgxpool.Pool, docID uuid.UUID, kind string) jobState {
	t.Helper()

	var s jobState
	err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM jobs WHERE document_id = $1 AND kind = $2`, docID, kind).Scan(&s.Count)
	if err != nil {
		t.Fatalf("count jobs: %v", err)
	}
	if s.Count == 0 {
		return s
	}

	err = pool.QueryRow(context.Background(),
		`SELECT status, attempts, last_error FROM jobs WHERE document_id = $1 AND kind = $2`, docID, kind).
		Scan(&s.Status, &s.Attempts, &s.LastError)
	if err != nil {
		t.Fatalf("read job: %v", err)
	}

	return s
}

// withText saves the extracted text of a document, like the extract_text job
// does, and marks that job as done.
func withText(t *testing.T, w world, doc document.Document) {
	t.Helper()

	exec(t, w.pool, `INSERT INTO document_texts (document_id, tenant_id, content)
		SELECT id, tenant_id, 'SERVICE AGREEMENT' FROM documents WHERE id = $1`, doc.ID)
	exec(t, w.pool, `UPDATE jobs SET status = 'succeeded' WHERE document_id = $1 AND kind = 'extract_text'`, doc.ID)
}

// withAnalyzeJob adds the analyze job of a document in the given status.
func withAnalyzeJob(t *testing.T, w world, doc document.Document, status string) {
	t.Helper()

	locked := "NULL"
	if status == "running" {
		locked = "NOW()"
	}

	exec(t, w.pool, `INSERT INTO jobs (tenant_id, document_id, kind, status, idempotency_key, attempts, locked_at, last_error)
		SELECT tenant_id, id, 'analyze', $2, 'analyze:' || id::text, 5, `+locked+`, 'boom' FROM documents WHERE id = $1`,
		doc.ID, status)
}

// analysisFailedDocument is where a permanent failure of the analysis leaves a
// document: its text is saved, the document failed and the analyze job is dead.
func analysisFailedDocument(t *testing.T, w world, seed string) document.Document {
	t.Helper()

	doc, err := w.upload(pdf(seed), seed+".pdf")
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	withText(t, w, doc)
	withAnalyzeJob(t, w, doc, "dead")
	exec(t, w.pool, `UPDATE documents SET status = 'failed' WHERE id = $1`, doc.ID)

	return doc
}

func TestReprocess(t *testing.T) {
	t.Run("an admin or owner puts a failed document back in the queue", func(t *testing.T) {
		for _, role := range []tenant.Role{tenant.RoleAdmin, tenant.RoleOwner} {
			t.Run(string(role), func(t *testing.T) {
				w := newWorld(t)
				doc := failedDocument(t, w, "failed")
				boss := w.otherUser(t)

				got, err := w.reprocessAs(boss, role, doc.ID)
				if err != nil {
					t.Fatalf("reprocess: %v", err)
				}

				// The answer shows the document as it is now.
				if got.ID != doc.ID || got.Status != "uploaded" {
					t.Fatalf("expected the document back to uploaded, got %+v", got)
				}
				if s := statusOf(t, w, doc.ID); s != "uploaded" {
					t.Fatalf("the stored status must be uploaded, got %q", s)
				}

				// The same job row starts over, with a clean slate. There is never
				// a second job for the same work.
				job := jobOf(t, w.pool, doc.ID)
				if job.Count != 1 || job.Status != "queued" || job.Attempts != 0 || job.LastError != nil {
					t.Fatalf("expected one clean queued job, got %+v", job)
				}

				if n := auditCount(t, w.pool, document.ActionReprocess, doc.ID); n != 1 {
					t.Fatalf("expected 1 audit entry, got %d", n)
				}
			})
		}
	})

	t.Run("the audit entry names the user who asked", func(t *testing.T) {
		w := newWorld(t)
		doc := failedDocument(t, w, "failed")

		if _, err := w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID); err != nil {
			t.Fatalf("reprocess: %v", err)
		}

		var n int
		err := w.pool.QueryRow(context.Background(),
			`SELECT count(*) FROM audit_log WHERE action = $1 AND target_id = $2 AND user_id = $3 AND tenant_id = $4`,
			document.ActionReprocess, doc.ID, w.userID, w.tenantID).Scan(&n)
		if err != nil || n != 1 {
			t.Fatalf("expected one entry with the user and the tenant, got %d (err %v)", n, err)
		}
	})

	t.Run("a member cannot reprocess, and nothing changes", func(t *testing.T) {
		w := newWorld(t)
		doc := failedDocument(t, w, "failed")

		// Even the member's own upload: reprocessing is for admins.
		_, err := w.reprocessAs(w.userID, tenant.RoleMember, doc.ID)

		if !errors.Is(err, document.ErrForbidden) {
			t.Fatalf("expected ErrForbidden, got %v", err)
		}
		if s := statusOf(t, w, doc.ID); s != "failed" {
			t.Fatalf("the document must stay failed, got %q", s)
		}
		if job := jobOf(t, w.pool, doc.ID); job.Status != "dead" {
			t.Fatalf("the job must stay dead, got %+v", job)
		}
		if n := auditCount(t, w.pool, document.ActionReprocess, doc.ID); n != 0 {
			t.Fatalf("a refused request must leave no audit entry, got %d", n)
		}
	})

	t.Run("an unknown role can do nothing", func(t *testing.T) {
		w := newWorld(t)
		doc := failedDocument(t, w, "failed")

		_, err := w.reprocessAs(w.userID, tenant.Role("superuser"), doc.ID)

		if !errors.Is(err, document.ErrForbidden) {
			t.Fatalf("expected ErrForbidden, got %v", err)
		}
	})

	// A document of another tenant is "not found", never "forbidden": the
	// caller must not learn that it exists (ADR 0017).
	t.Run("a document of another tenant is not found, even for an admin", func(t *testing.T) {
		w := newWorld(t)
		doc := failedDocument(t, w, "failed")

		_, err := w.svc.Reprocess(context.Background(), document.ReprocessInput{
			TenantID: uuid.New(), // somebody else's tenant
			UserID:   w.userID,
			Role:     tenant.RoleOwner,
			ID:       doc.ID,
		})

		if !errors.Is(err, document.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
		if s := statusOf(t, w, doc.ID); s != "failed" {
			t.Fatalf("the document must stay failed, got %q", s)
		}
	})

	t.Run("a document that does not exist is not found", func(t *testing.T) {
		w := newWorld(t)

		_, err := w.reprocessAs(w.userID, tenant.RoleAdmin, uuid.New())

		if !errors.Is(err, document.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	// The 403 appears only for a document that exists in the caller's tenant.
	t.Run("a member asking about a missing document gets not found, not forbidden", func(t *testing.T) {
		w := newWorld(t)

		_, err := w.reprocessAs(w.userID, tenant.RoleMember, uuid.New())

		if !errors.Is(err, document.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("a document that is still waiting is already in progress", func(t *testing.T) {
		w := newWorld(t)
		doc, err := w.upload(pdf("new"), "new.pdf") // uploaded, with a queued job
		if err != nil {
			t.Fatalf("upload: %v", err)
		}

		_, err = w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID)

		if !errors.Is(err, document.ErrInProgress) {
			t.Fatalf("expected ErrInProgress, got %v", err)
		}
		if n := auditCount(t, w.pool, document.ActionReprocess, doc.ID); n != 0 {
			t.Fatalf("a refused request must leave no audit entry, got %d", n)
		}
	})

	t.Run("a document being processed right now is in progress", func(t *testing.T) {
		w := newWorld(t)
		doc, err := w.upload(pdf("busy"), "busy.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		exec(t, w.pool, `UPDATE jobs SET status = 'running', locked_at = NOW(), attempts = 1 WHERE document_id = $1`, doc.ID)

		_, err = w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID)

		if !errors.Is(err, document.ErrInProgress) {
			t.Fatalf("expected ErrInProgress, got %v", err)
		}
		// The running job was not touched.
		if job := jobOf(t, w.pool, doc.ID); job.Status != "running" || job.Attempts != 1 {
			t.Fatalf("the running job must be left alone, got %+v", job)
		}
	})

	// There is nothing to repair here: the pipeline is done, and a finished
	// result must not be thrown away (it cost money).
	t.Run("a document that is not stuck cannot be reprocessed", func(t *testing.T) {
		for _, status := range []string{"ready"} {
			t.Run(status, func(t *testing.T) {
				w := newWorld(t)
				doc, err := w.upload(pdf(status), status+".pdf")
				if err != nil {
					t.Fatalf("upload: %v", err)
				}
				exec(t, w.pool, `UPDATE documents SET status = $2 WHERE id = $1`, doc.ID, status)
				exec(t, w.pool, `UPDATE jobs SET status = 'succeeded' WHERE document_id = $1`, doc.ID)

				_, err = w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID)

				if !errors.Is(err, document.ErrNotReprocessable) {
					t.Fatalf("expected ErrNotReprocessable, got %v", err)
				}
				if s := statusOf(t, w, doc.ID); s != status {
					t.Fatalf("the status must stay %q, got %q", status, s)
				}
			})
		}
	})

	// The recovery path of a job that the stale-job reaper gave up on: the
	// document is still "uploaded" but its job is dead.
	t.Run("an uploaded document with a dead job is put back in the queue", func(t *testing.T) {
		w := newWorld(t)
		doc, err := w.upload(pdf("reaped"), "reaped.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		exec(t, w.pool, `UPDATE jobs SET status = 'dead', attempts = 5 WHERE document_id = $1`, doc.ID)

		if _, err := w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID); err != nil {
			t.Fatalf("reprocess: %v", err)
		}

		if job := jobOf(t, w.pool, doc.ID); job.Count != 1 || job.Status != "queued" || job.Attempts != 0 {
			t.Fatalf("expected one clean queued job, got %+v", job)
		}
	})

	// Documents uploaded before the queue existed (Phase 3, PR 3) have no job.
	t.Run("an uploaded document with no job gets one", func(t *testing.T) {
		w := newWorld(t)
		doc, err := w.upload(pdf("old"), "old.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		exec(t, w.pool, `DELETE FROM jobs WHERE document_id = $1`, doc.ID)

		if _, err := w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID); err != nil {
			t.Fatalf("reprocess: %v", err)
		}

		if job := jobOf(t, w.pool, doc.ID); job.Count != 1 || job.Status != "queued" {
			t.Fatalf("expected one queued job, got %+v", job)
		}
		if n := auditCount(t, w.pool, document.ActionReprocess, doc.ID); n != 1 {
			t.Fatalf("expected 1 audit entry, got %d", n)
		}
	})

	t.Run("a document that was reprocessed can fail and be reprocessed again", func(t *testing.T) {
		w := newWorld(t)
		doc := failedDocument(t, w, "again")

		for i := 1; i <= 2; i++ {
			if _, err := w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID); err != nil {
				t.Fatalf("reprocess %d: %v", i, err)
			}
			// The worker gave up again.
			exec(t, w.pool, `UPDATE documents SET status = 'failed' WHERE id = $1`, doc.ID)
			exec(t, w.pool, `UPDATE jobs SET status = 'dead', attempts = 5 WHERE document_id = $1`, doc.ID)
		}

		if n := auditCount(t, w.pool, document.ActionReprocess, doc.ID); n != 2 {
			t.Fatalf("expected 2 audit entries, got %d", n)
		}
		if job := jobOf(t, w.pool, doc.ID); job.Count != 1 {
			t.Fatalf("there must still be one job, got %d", job.Count)
		}
	})

	// The analysis failed (a bad answer, the daily limit) and the text is
	// already saved. Reading the PDF again would only repeat work.
	t.Run("a document whose analysis failed restarts the analysis, not the extraction", func(t *testing.T) {
		w := newWorld(t)
		doc := analysisFailedDocument(t, w, "analysis-failed")

		got, err := w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID)
		if err != nil {
			t.Fatalf("reprocess: %v", err)
		}

		if got.Status != "text_extracted" || statusOf(t, w, doc.ID) != "text_extracted" {
			t.Fatalf("expected text_extracted, got %q", got.Status)
		}
		analysis := jobOfKind(t, w.pool, doc.ID, "analyze")
		if analysis.Count != 1 || analysis.Status != "queued" || analysis.Attempts != 0 || analysis.LastError != nil {
			t.Fatalf("expected one clean queued analyze job, got %+v", analysis)
		}
		if extraction := jobOfKind(t, w.pool, doc.ID, "extract_text"); extraction.Status != "succeeded" {
			t.Fatalf("the extraction job must be left alone, got %+v", extraction)
		}
		if n := auditCount(t, w.pool, document.ActionReprocess, doc.ID); n != 1 {
			t.Fatalf("expected 1 audit entry, got %d", n)
		}
	})

	t.Run("asking twice for a failed analysis: the second answer is in progress", func(t *testing.T) {
		w := newWorld(t)
		doc := analysisFailedDocument(t, w, "twice")

		if _, err := w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID); err != nil {
			t.Fatalf("first: %v", err)
		}
		_, err := w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID)

		if !errors.Is(err, document.ErrInProgress) {
			t.Fatalf("expected ErrInProgress, got %v", err)
		}
	})

	// The recovery path of an analyze job that the stale-job reaper gave up on:
	// the document is still "text_extracted" but its job is dead.
	t.Run("a text_extracted document with a dead analyze job is put back in the queue", func(t *testing.T) {
		w := newWorld(t)
		doc, err := w.upload(pdf("reaped-analysis"), "reaped.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		withText(t, w, doc)
		withAnalyzeJob(t, w, doc, "dead")
		exec(t, w.pool, `UPDATE documents SET status = 'text_extracted' WHERE id = $1`, doc.ID)

		got, err := w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID)
		if err != nil {
			t.Fatalf("reprocess: %v", err)
		}

		if got.Status != "text_extracted" {
			t.Fatalf("the status must stay text_extracted, got %q", got.Status)
		}
		if analysis := jobOfKind(t, w.pool, doc.ID, "analyze"); analysis.Count != 1 || analysis.Status != "queued" || analysis.Attempts != 0 {
			t.Fatalf("expected one clean queued analyze job, got %+v", analysis)
		}
	})

	// Documents that reached text_extracted before the analysis existed (Phase 3)
	// have no analyze job, and nothing would ever move them.
	t.Run("a text_extracted document with no analyze job gets one", func(t *testing.T) {
		w := newWorld(t)
		doc, err := w.upload(pdf("before-phase-4"), "old.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		withText(t, w, doc)
		exec(t, w.pool, `UPDATE documents SET status = 'text_extracted' WHERE id = $1`, doc.ID)

		if _, err := w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID); err != nil {
			t.Fatalf("reprocess: %v", err)
		}

		if analysis := jobOfKind(t, w.pool, doc.ID, "analyze"); analysis.Count != 1 || analysis.Status != "queued" {
			t.Fatalf("expected one queued analyze job, got %+v", analysis)
		}
		if n := auditCount(t, w.pool, document.ActionReprocess, doc.ID); n != 1 {
			t.Fatalf("expected 1 audit entry, got %d", n)
		}
	})

	for _, status := range []string{"queued", "running"} {
		t.Run("a text_extracted document with a "+status+" analyze job is in progress", func(t *testing.T) {
			w := newWorld(t)
			doc, err := w.upload(pdf("waiting-"+status), "waiting.pdf")
			if err != nil {
				t.Fatalf("upload: %v", err)
			}
			withText(t, w, doc)
			withAnalyzeJob(t, w, doc, status)
			exec(t, w.pool, `UPDATE documents SET status = 'text_extracted' WHERE id = $1`, doc.ID)

			_, err = w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID)

			if !errors.Is(err, document.ErrInProgress) {
				t.Fatalf("expected ErrInProgress, got %v", err)
			}
			if analysis := jobOfKind(t, w.pool, doc.ID, "analyze"); analysis.Status != status {
				t.Fatalf("the job must not be touched, got %+v", analysis)
			}
		})
	}

	// The status decides, not the presence of text: an "uploaded" document is
	// waiting for its text, and the analysis cannot run before that.
	t.Run("an uploaded document restarts the extraction even if a text exists", func(t *testing.T) {
		w := newWorld(t)
		doc, err := w.upload(pdf("uploaded-with-text"), "u.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		withText(t, w, doc)
		exec(t, w.pool, `UPDATE jobs SET status = 'dead', attempts = 5 WHERE document_id = $1 AND kind = 'extract_text'`, doc.ID)

		if _, err := w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID); err != nil {
			t.Fatalf("reprocess: %v", err)
		}

		if extraction := jobOfKind(t, w.pool, doc.ID, "extract_text"); extraction.Status != "queued" || extraction.Attempts != 0 {
			t.Fatalf("expected the extraction to restart, got %+v", extraction)
		}
		if analysis := jobOfKind(t, w.pool, doc.ID, "analyze"); analysis.Count != 0 {
			t.Fatalf("no analyze job may be created, got %+v", analysis)
		}
	})

	t.Run("a failed analysis of another tenant is left alone", func(t *testing.T) {
		w := newWorld(t)
		doc := analysisFailedDocument(t, w, "other-tenant")
		other := newWorld(t)

		_, err := other.svc.Reprocess(context.Background(), document.ReprocessInput{
			TenantID: other.tenantID, UserID: other.userID, Role: tenant.RoleOwner, ID: doc.ID,
		})

		if !errors.Is(err, document.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	// Two admins click at the same moment: one wins, the other is told that
	// the work is already queued. Never two runs, never two audit entries.
	t.Run("two simultaneous requests: exactly one wins", func(t *testing.T) {
		w := newWorld(t)
		doc := failedDocument(t, w, "race")

		const n = 8
		results := make(chan error, n)
		var wg sync.WaitGroup
		for range n {
			wg.Go(func() {
				_, err := w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID)
				results <- err
			})
		}
		wg.Wait()
		close(results)

		var won, inProgress int
		for err := range results {
			switch {
			case err == nil:
				won++
			case errors.Is(err, document.ErrInProgress):
				inProgress++
			default:
				t.Fatalf("unexpected error: %v", err)
			}
		}
		if won != 1 || inProgress != n-1 {
			t.Fatalf("expected 1 winner and %d refused, got %d and %d", n-1, won, inProgress)
		}
		if got := auditCount(t, w.pool, document.ActionReprocess, doc.ID); got != 1 {
			t.Fatalf("expected 1 audit entry, got %d", got)
		}
		if job := jobOf(t, w.pool, doc.ID); job.Count != 1 || job.Status != "queued" {
			t.Fatalf("expected one queued job, got %+v", job)
		}
	})
}

// Reprocessing must go through the tenant filter of the queries: a document id
// of another tenant never reaches the job table.
func TestReprocessLeavesOtherTenantsAlone(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	mine := failedDocument(t, w, "mine")

	// A second tenant with its own failed document.
	q := store.New(w.pool)
	other, err := q.CreateTenant(ctx, "Other GmbH")
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	otherSvc := document.NewService(w.pool, w.storage, document.WithTempDir(t.TempDir()))
	theirs, err := otherSvc.Upload(ctx, document.UploadInput{
		TenantID: other.ID, UserID: w.userID, Filename: "theirs.pdf", Content: strings.NewReader(pdf("theirs")),
	})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	exec(t, w.pool, `UPDATE documents SET status = 'failed' WHERE id = $1`, theirs.ID)
	exec(t, w.pool, `UPDATE jobs SET status = 'dead', attempts = 5 WHERE document_id = $1`, theirs.ID)

	if _, err := w.reprocessAs(w.userID, tenant.RoleAdmin, mine.ID); err != nil {
		t.Fatalf("reprocess: %v", err)
	}

	if s := statusOf(t, w, mine.ID); s != "uploaded" {
		t.Fatalf("my document must be reprocessed, got %q", s)
	}
	if job := jobOf(t, w.pool, theirs.ID); job.Status != "dead" || job.Attempts != 5 {
		t.Fatalf("the other tenant's job must not change, got %+v", job)
	}
}

// analyzedDocument has its text and its extraction, like a document whose
// embeddings are still missing.
func analyzedDocument(t *testing.T, w world, seed, status string) document.Document {
	t.Helper()

	doc, err := w.upload(pdf(seed), seed+".pdf")
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	withText(t, w, doc)
	exec(t, w.pool, `INSERT INTO extractions (document_id, tenant_id, doc_type, parties, raw, model)
		SELECT id, tenant_id, 'report', '[]', '{}', 'fake-model' FROM documents WHERE id = $1`, doc.ID)
	exec(t, w.pool, `UPDATE documents SET status = $2 WHERE id = $1`, doc.ID, status)

	return doc
}

func withEmbedJob(t *testing.T, w world, doc document.Document, status string) {
	t.Helper()

	exec(t, w.pool, `INSERT INTO jobs (tenant_id, document_id, kind, status, idempotency_key, attempts)
		SELECT tenant_id, id, 'embed', $2, 'embed:' || id::text, 5 FROM documents WHERE id = $1`, doc.ID, status)
}

func TestReprocessEmbeddings(t *testing.T) {
	// Documents analyzed before the search existed have no embed job.
	t.Run("an analyzed document with no embed job gets one", func(t *testing.T) {
		w := newWorld(t)
		doc := analyzedDocument(t, w, "old", "analyzed")

		got, err := w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID)
		if err != nil || got.Status != "analyzed" {
			t.Fatalf("reprocess: %+v, %v", got, err)
		}

		if job := jobOfKind(t, w.pool, doc.ID, "embed"); job.Count != 1 || job.Status != "queued" {
			t.Fatalf("expected one queued embed job, got %+v", job)
		}
		if job := jobOfKind(t, w.pool, doc.ID, "analyze"); job.Count != 0 {
			t.Fatalf("the analysis must not run again, got %+v", job)
		}
	})

	t.Run("an analyzed document with a queued embed job is in progress", func(t *testing.T) {
		w := newWorld(t)
		doc := analyzedDocument(t, w, "waiting", "analyzed")
		withEmbedJob(t, w, doc, "queued")

		if _, err := w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID); !errors.Is(err, document.ErrInProgress) {
			t.Fatalf("expected ErrInProgress, got %v", err)
		}
	})

	t.Run("a failed document with an extraction restarts only the embeddings", func(t *testing.T) {
		w := newWorld(t)
		doc := analyzedDocument(t, w, "failed-embed", "failed")
		withEmbedJob(t, w, doc, "dead")

		got, err := w.reprocessAs(w.userID, tenant.RoleAdmin, doc.ID)
		if err != nil || got.Status != "analyzed" {
			t.Fatalf("reprocess: %+v, %v", got, err)
		}

		if job := jobOfKind(t, w.pool, doc.ID, "embed"); job.Count != 1 || job.Status != "queued" || job.Attempts != 0 {
			t.Fatalf("expected one clean queued embed job, got %+v", job)
		}
	})
}
