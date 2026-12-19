package store_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
	"github.com/pitercoding/aktenlens/backend/internal/store"
)

// newDocument inserts a document. The content hash comes from seed, so each
// seed is a different file.
func newDocument(
	t *testing.T,
	q *store.Queries,
	tenantID, userID uuid.UUID,
	filename string,
	seed byte,
) store.Document {
	t.Helper()

	id := uuid.New()

	doc, err := q.CreateDocument(context.Background(), store.CreateDocumentParams{
		ID:         id,
		TenantID:   tenantID,
		UploadedBy: userID,
		Filename:   filename,
		StorageKey: tenantID.String() + "/" + id.String(),
		Sha256:     bytes.Repeat([]byte{seed}, 32),
		SizeBytes:  1024,
	})
	if err != nil {
		t.Fatalf("create document %s: %v", filename, err)
	}

	return doc
}

// setCreatedAt moves a document in time, so tests control the order exactly.
func setCreatedAt(t *testing.T, pool *pgxpool.Pool, id uuid.UUID, at time.Time) {
	t.Helper()

	_, err := pool.Exec(context.Background(), `UPDATE documents SET created_at = $1 WHERE id = $2`, at, id)
	if err != nil {
		t.Fatalf("set created_at: %v", err)
	}
}

// documentsWorld is one tenant with one uploader, in a fresh database.
func documentsWorld(t *testing.T) (*store.Queries, *pgxpool.Pool, uuid.UUID, uuid.UUID) {
	t.Helper()

	pool := testdb.NewPool(t)
	q := store.New(pool)
	tenant := newTenant(t, q, "Acme GmbH")
	user := newMember(t, q, tenant.ID, "alice@example.com", "owner")

	return q, pool, tenant.ID, user.ID
}

func TestCreateAndGetDocument(t *testing.T) {
	ctx := context.Background()
	q, _, tenantID, userID := documentsWorld(t)

	created := newDocument(t, q, tenantID, userID, "contract.pdf", 1)

	if created.Status != "uploaded" {
		t.Fatalf("a new document must be uploaded, got %q", created.Status)
	}
	if created.CreatedAt.IsZero() {
		t.Fatal("created_at must be filled")
	}

	got, err := q.GetDocument(ctx, store.GetDocumentParams{TenantID: tenantID, ID: created.ID})
	if err != nil {
		t.Fatalf("get document: %v", err)
	}
	if got.ID != created.ID || got.Filename != "contract.pdf" || got.UploadedBy != userID ||
		got.SizeBytes != 1024 || !bytes.Equal(got.Sha256, created.Sha256) {
		t.Fatalf("expected %+v, got %+v", created, got)
	}
}

// The core of multi-tenancy at the SQL level: with the wrong tenant, a
// document does not exist.
func TestDocumentsAreScopedByTenant(t *testing.T) {
	ctx := context.Background()
	pool := testdb.NewPool(t)
	q := store.New(pool)

	tenantA := newTenant(t, q, "Tenant A")
	tenantB := newTenant(t, q, "Tenant B")
	alice := newMember(t, q, tenantA.ID, "alice@example.com", "owner")
	bob := newMember(t, q, tenantB.ID, "bob@example.com", "owner")

	docA := newDocument(t, q, tenantA.ID, alice.ID, "secret-of-A.pdf", 1)
	docB := newDocument(t, q, tenantB.ID, bob.ID, "secret-of-B.pdf", 2)

	t.Run("get with the wrong tenant finds nothing", func(t *testing.T) {
		_, err := q.GetDocument(ctx, store.GetDocumentParams{TenantID: tenantB.ID, ID: docA.ID})

		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("expected pgx.ErrNoRows, got %v", err)
		}
	})

	t.Run("the list shows only the own tenant", func(t *testing.T) {
		rows, err := q.ListDocuments(ctx, store.ListDocumentsParams{TenantID: tenantB.ID, RowLimit: 100})
		if err != nil {
			t.Fatalf("list: %v", err)
		}

		if len(rows) != 1 || rows[0].ID != docB.ID {
			t.Fatalf("tenant B must see only its own document, got %+v", rows)
		}
	})

	t.Run("delete with the wrong tenant removes nothing", func(t *testing.T) {
		_, err := q.DeleteDocument(ctx, store.DeleteDocumentParams{TenantID: tenantB.ID, ID: docA.ID})
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("expected pgx.ErrNoRows, got %v", err)
		}

		// The document of tenant A is still there.
		if _, err := q.GetDocument(ctx, store.GetDocumentParams{TenantID: tenantA.ID, ID: docA.ID}); err != nil {
			t.Fatalf("the document of tenant A must survive: %v", err)
		}
	})
}

func TestCreateDocumentRefusesDuplicates(t *testing.T) {
	q, _, tenantID, userID := documentsWorld(t)
	newDocument(t, q, tenantID, userID, "contract.pdf", 1)

	id := uuid.New()
	_, err := q.CreateDocument(context.Background(), store.CreateDocumentParams{
		ID:         id,
		TenantID:   tenantID,
		UploadedBy: userID,
		Filename:   "same-content-new-name.pdf",
		StorageKey: tenantID.String() + "/" + id.String(),
		Sha256:     bytes.Repeat([]byte{1}, 32), // same content as the first one
		SizeBytes:  1024,
	})

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != "documents_tenant_sha256_key" {
		t.Fatalf("expected the unique violation of documents_tenant_sha256_key, got %v", err)
	}
}

func TestListDocuments(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	t.Run("newest first, and limit is respected", func(t *testing.T) {
		q, pool, tenantID, userID := documentsWorld(t)

		old := newDocument(t, q, tenantID, userID, "old.pdf", 1)
		mid := newDocument(t, q, tenantID, userID, "mid.pdf", 2)
		recent := newDocument(t, q, tenantID, userID, "recent.pdf", 3)
		setCreatedAt(t, pool, old.ID, base)
		setCreatedAt(t, pool, mid.ID, base.Add(time.Hour))
		setCreatedAt(t, pool, recent.ID, base.Add(2*time.Hour))

		rows, err := q.ListDocuments(ctx, store.ListDocumentsParams{TenantID: tenantID, RowLimit: 100})
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		if len(rows) != 3 || rows[0].ID != recent.ID || rows[1].ID != mid.ID || rows[2].ID != old.ID {
			t.Fatalf("expected recent, mid, old, got %+v", rows)
		}

		rows, err = q.ListDocuments(ctx, store.ListDocumentsParams{TenantID: tenantID, RowLimit: 2})
		if err != nil || len(rows) != 2 {
			t.Fatalf("expected 2 rows, got %d (err %v)", len(rows), err)
		}
	})

	// Walk all pages with limit 2. Two documents share the same created_at, so
	// this also proves that the id breaks the tie and no row is skipped or repeated.
	t.Run("keyset pagination visits every document exactly once", func(t *testing.T) {
		q, pool, tenantID, userID := documentsWorld(t)

		times := []time.Duration{0, time.Second, 2 * time.Second, 2 * time.Second, 3 * time.Second}
		want := make(map[uuid.UUID]bool)
		for i, offset := range times {
			doc := newDocument(t, q, tenantID, userID, "doc.pdf", byte(i+1))
			setCreatedAt(t, pool, doc.ID, base.Add(offset))
			want[doc.ID] = true
		}

		seen := make(map[uuid.UUID]bool)
		var cursorTime *time.Time
		var cursorID *uuid.UUID
		pages := 0

		for {
			rows, err := q.ListDocuments(ctx, store.ListDocumentsParams{
				TenantID:       tenantID,
				AfterCreatedAt: cursorTime,
				AfterID:        cursorID,
				RowLimit:       2,
			})
			if err != nil {
				t.Fatalf("list page %d: %v", pages+1, err)
			}
			if len(rows) == 0 {
				break
			}

			pages++
			for _, row := range rows {
				if seen[row.ID] {
					t.Fatalf("document %s appeared twice", row.ID)
				}
				seen[row.ID] = true
			}

			last := rows[len(rows)-1]
			cursorTime, cursorID = &last.CreatedAt, &last.ID
		}

		if len(seen) != len(want) {
			t.Fatalf("expected %d documents, saw %d", len(want), len(seen))
		}
		if pages != 3 {
			t.Fatalf("expected 3 pages (2+2+1), got %d", pages)
		}
	})

	t.Run("filters by status", func(t *testing.T) {
		q, pool, tenantID, userID := documentsWorld(t)
		newDocument(t, q, tenantID, userID, "a.pdf", 1)
		ready := newDocument(t, q, tenantID, userID, "b.pdf", 2)

		if _, err := pool.Exec(ctx, `UPDATE documents SET status = 'ready' WHERE id = $1`, ready.ID); err != nil {
			t.Fatalf("set status: %v", err)
		}

		status := "ready"
		rows, err := q.ListDocuments(ctx, store.ListDocumentsParams{TenantID: tenantID, Status: &status, RowLimit: 100})
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		if len(rows) != 1 || rows[0].ID != ready.ID {
			t.Fatalf("expected only the ready document, got %+v", rows)
		}
	})

	// The caller sends a ready-made pattern (with its own % signs), so the SQL
	// only has to match it, ignoring upper and lower case.
	t.Run("filters by file name pattern, ignoring case", func(t *testing.T) {
		q, _, tenantID, userID := documentsWorld(t)
		newDocument(t, q, tenantID, userID, "Contract_2025.pdf", 1)
		newDocument(t, q, tenantID, userID, "other-CONTRACT.pdf", 2)
		newDocument(t, q, tenantID, userID, "invoice.pdf", 3)

		pattern := "%contract%"
		rows, err := q.ListDocuments(ctx, store.ListDocumentsParams{TenantID: tenantID, FilenamePattern: &pattern, RowLimit: 100})
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		if len(rows) != 2 {
			t.Fatalf("expected 2 documents matching, got %d", len(rows))
		}
	})
}

func TestDeleteDocument(t *testing.T) {
	ctx := context.Background()
	q, _, tenantID, userID := documentsWorld(t)
	doc := newDocument(t, q, tenantID, userID, "contract.pdf", 1)

	key, err := q.DeleteDocument(ctx, store.DeleteDocumentParams{TenantID: tenantID, ID: doc.ID})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if want := tenantID.String() + "/" + doc.ID.String(); key != want {
		t.Fatalf("expected the storage key %q, got %q", want, key)
	}

	// Gone: neither readable nor deletable again.
	if _, err := q.GetDocument(ctx, store.GetDocumentParams{TenantID: tenantID, ID: doc.ID}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expected pgx.ErrNoRows after delete, got %v", err)
	}
	if _, err := q.DeleteDocument(ctx, store.DeleteDocumentParams{TenantID: tenantID, ID: doc.ID}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("a second delete must find nothing, got %v", err)
	}
}

func TestCreateAuditEntry(t *testing.T) {
	ctx := context.Background()
	q, pool, tenantID, userID := documentsWorld(t)
	target := uuid.New()

	// With a user and a target.
	err := q.CreateAuditEntry(ctx, store.CreateAuditEntryParams{
		TenantID: tenantID,
		UserID:   &userID,
		Action:   "document.upload",
		TargetID: &target,
	})
	if err != nil {
		t.Fatalf("create entry: %v", err)
	}

	// Done by the system: no user, no target.
	err = q.CreateAuditEntry(ctx, store.CreateAuditEntryParams{
		TenantID: tenantID,
		Action:   "document.delete",
	})
	if err != nil {
		t.Fatalf("create system entry: %v", err)
	}

	var withUser, withoutUser int
	err = pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE user_id IS NOT NULL AND target_id IS NOT NULL),
		       count(*) FILTER (WHERE user_id IS NULL AND target_id IS NULL)
		FROM audit_log WHERE tenant_id = $1`, tenantID).Scan(&withUser, &withoutUser)
	if err != nil {
		t.Fatalf("read entries: %v", err)
	}
	if withUser != 1 || withoutUser != 1 {
		t.Fatalf("expected one complete and one system entry, got %d and %d", withUser, withoutUser)
	}
}

// documentStatus reads the status of a document of the tenant.
func documentStatus(t *testing.T, q *store.Queries, tenantID, id uuid.UUID) string {
	t.Helper()

	doc, err := q.GetDocument(context.Background(), store.GetDocumentParams{TenantID: tenantID, ID: id})
	if err != nil {
		t.Fatalf("get document: %v", err)
	}

	return doc.Status
}

// The worker moves a document forward one step. The step only happens from the
// right status, so running the same job twice cannot move a document back or
// jump over a stage.
func TestMarkDocumentTextExtracted(t *testing.T) {
	ctx := context.Background()
	q, pool, tenantID, userID := documentsWorld(t)
	doc := newDocument(t, q, tenantID, userID, "contract.pdf", 1)
	params := store.MarkDocumentTextExtractedParams{TenantID: tenantID, ID: doc.ID}

	t.Run("an uploaded document becomes text_extracted", func(t *testing.T) {
		n, err := q.MarkDocumentTextExtracted(ctx, params)
		if err != nil || n != 1 {
			t.Fatalf("expected 1 row changed, got %d (err %v)", n, err)
		}
		if got := documentStatus(t, q, tenantID, doc.ID); got != "text_extracted" {
			t.Fatalf("expected text_extracted, got %q", got)
		}
	})

	t.Run("a second call changes nothing", func(t *testing.T) {
		n, err := q.MarkDocumentTextExtracted(ctx, params)

		if err != nil || n != 0 {
			t.Fatalf("expected 0 rows changed, got %d (err %v)", n, err)
		}
	})

	t.Run("a document further along is never moved back", func(t *testing.T) {
		if _, err := pool.Exec(ctx, `UPDATE documents SET status = 'ready' WHERE id = $1`, doc.ID); err != nil {
			t.Fatalf("set status: %v", err)
		}

		n, err := q.MarkDocumentTextExtracted(ctx, params)

		if err != nil || n != 0 {
			t.Fatalf("expected 0 rows changed, got %d (err %v)", n, err)
		}
		if got := documentStatus(t, q, tenantID, doc.ID); got != "ready" {
			t.Fatalf("the status must stay ready, got %q", got)
		}
	})

	t.Run("the wrong tenant changes nothing", func(t *testing.T) {
		other := newTenant(t, q, "Other GmbH")
		fresh := newDocument(t, q, tenantID, userID, "other.pdf", 2)

		n, err := q.MarkDocumentTextExtracted(ctx, store.MarkDocumentTextExtractedParams{TenantID: other.ID, ID: fresh.ID})

		if err != nil || n != 0 {
			t.Fatalf("expected 0 rows changed, got %d (err %v)", n, err)
		}
		if got := documentStatus(t, q, tenantID, fresh.ID); got != "uploaded" {
			t.Fatalf("the document must stay uploaded, got %q", got)
		}
	})
}

func TestMarkDocumentFailed(t *testing.T) {
	ctx := context.Background()
	q, pool, tenantID, userID := documentsWorld(t)

	t.Run("a document in any stage can fail", func(t *testing.T) {
		for i, status := range []string{"uploaded", "text_extracted", "analyzed", "ready"} {
			doc := newDocument(t, q, tenantID, userID, status+".pdf", byte(10+i))
			if _, err := pool.Exec(ctx, `UPDATE documents SET status = $1 WHERE id = $2`, status, doc.ID); err != nil {
				t.Fatalf("set status: %v", err)
			}

			n, err := q.MarkDocumentFailed(ctx, store.MarkDocumentFailedParams{TenantID: tenantID, ID: doc.ID})

			if err != nil || n != 1 {
				t.Fatalf("%s: expected 1 row changed, got %d (err %v)", status, n, err)
			}
			if got := documentStatus(t, q, tenantID, doc.ID); got != "failed" {
				t.Fatalf("%s: expected failed, got %q", status, got)
			}
		}
	})

	t.Run("a failed document is not changed again", func(t *testing.T) {
		doc := newDocument(t, q, tenantID, userID, "again.pdf", 50)
		params := store.MarkDocumentFailedParams{TenantID: tenantID, ID: doc.ID}
		if _, err := q.MarkDocumentFailed(ctx, params); err != nil {
			t.Fatalf("first call: %v", err)
		}

		n, err := q.MarkDocumentFailed(ctx, params)

		if err != nil || n != 0 {
			t.Fatalf("expected 0 rows changed, got %d (err %v)", n, err)
		}
	})

	t.Run("the wrong tenant changes nothing", func(t *testing.T) {
		other := newTenant(t, q, "Other GmbH")
		doc := newDocument(t, q, tenantID, userID, "safe.pdf", 51)

		n, err := q.MarkDocumentFailed(ctx, store.MarkDocumentFailedParams{TenantID: other.ID, ID: doc.ID})

		if err != nil || n != 0 {
			t.Fatalf("expected 0 rows changed, got %d (err %v)", n, err)
		}
		if got := documentStatus(t, q, tenantID, doc.ID); got != "uploaded" {
			t.Fatalf("the document must stay uploaded, got %q", got)
		}
	})
}
