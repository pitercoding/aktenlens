package store_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/pitercoding/aktenlens/backend/internal/store"
)

func TestHasDocumentText(t *testing.T) {
	ctx := context.Background()
	q, _, tenantID, userID := documentsWorld(t)
	other := newTenant(t, q, "Other tenant")
	doc := newDocument(t, q, tenantID, userID, "a.pdf", 1)

	has := func(tenant uuid.UUID) bool {
		t.Helper()

		got, err := q.HasDocumentText(ctx, store.HasDocumentTextParams{TenantID: tenant, DocumentID: doc.ID})
		if err != nil {
			t.Fatalf("has text: %v", err)
		}

		return got
	}

	if has(tenantID) {
		t.Fatal("a document with no text must say false")
	}

	if _, err := q.UpsertDocumentText(ctx, store.UpsertDocumentTextParams{DocumentID: doc.ID, TenantID: tenantID, Content: ""}); err != nil {
		t.Fatalf("save text: %v", err)
	}

	// An empty text is still a text: the extraction ran (a scan has none).
	if !has(tenantID) {
		t.Fatal("a saved text, even an empty one, must say true")
	}
	if has(other.ID) {
		t.Fatal("another tenant must not see that the text exists")
	}
}

func TestResetFailedAnalysis(t *testing.T) {
	ctx := context.Background()
	q, pool, tenantID, userID := documentsWorld(t)
	other := newTenant(t, q, "Other tenant")

	statusOf := func(id uuid.UUID) string {
		t.Helper()

		doc, err := q.GetDocument(ctx, store.GetDocumentParams{TenantID: tenantID, ID: id})
		if err != nil {
			t.Fatalf("get document: %v", err)
		}

		return doc.Status
	}
	reset := func(tenant, id uuid.UUID) int64 {
		t.Helper()

		n, err := q.ResetFailedAnalysis(ctx, store.ResetFailedAnalysisParams{TenantID: tenant, ID: id})
		if err != nil {
			t.Fatalf("reset: %v", err)
		}

		return n
	}

	t.Run("a failed document goes back to text_extracted", func(t *testing.T) {
		doc := newDocument(t, q, tenantID, userID, "a.pdf", 1)
		if _, err := pool.Exec(ctx, `UPDATE documents SET status = 'failed' WHERE id = $1`, doc.ID); err != nil {
			t.Fatalf("set status: %v", err)
		}

		if n := reset(tenantID, doc.ID); n != 1 || statusOf(doc.ID) != "text_extracted" {
			t.Fatalf("expected 1 row and text_extracted, got %d and %q", n, statusOf(doc.ID))
		}
	})

	// Only a failed document is sent back: one that is moving forward, or
	// done, must never be pulled backwards.
	t.Run("any other status is left alone", func(t *testing.T) {
		for i, status := range []string{"uploaded", "text_extracted", "analyzed", "ready"} {
			doc := newDocument(t, q, tenantID, userID, status+".pdf", byte(10+i))
			if _, err := pool.Exec(ctx, `UPDATE documents SET status = $2 WHERE id = $1`, doc.ID, status); err != nil {
				t.Fatalf("set status: %v", err)
			}

			if n := reset(tenantID, doc.ID); n != 0 || statusOf(doc.ID) != status {
				t.Fatalf("status %q must stay, got %d rows and %q", status, n, statusOf(doc.ID))
			}
		}
	})

	t.Run("the wrong tenant changes nothing", func(t *testing.T) {
		doc := newDocument(t, q, tenantID, userID, "b.pdf", 3)
		if _, err := pool.Exec(ctx, `UPDATE documents SET status = 'failed' WHERE id = $1`, doc.ID); err != nil {
			t.Fatalf("set status: %v", err)
		}

		if n := reset(other.ID, doc.ID); n != 0 || statusOf(doc.ID) != "failed" {
			t.Fatalf("expected no change, got %d rows and %q", n, statusOf(doc.ID))
		}
	})
}
