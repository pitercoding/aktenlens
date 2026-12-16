package platform

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
)

// Another SQLSTATE code, used by the documents table.
const foreignKeyViolation = "23503"

// docRow holds the values of one document row. validDoc fills a good one and
// each test changes only the field it wants to break.
type docRow struct {
	ID         string
	TenantID   string
	UploadedBy string
	Filename   string
	StorageKey string
	SHA256     []byte
	Size       int64
	Status     string // "" means "use the column default"
}

func validDoc(tenantID, userID string) docRow {
	id := uuid.NewString()

	return docRow{
		ID:         id,
		TenantID:   tenantID,
		UploadedBy: userID,
		Filename:   "contract.pdf",
		StorageKey: tenantID + "/" + id,
		SHA256:     bytes.Repeat([]byte{0x01}, 32),
		Size:       1024,
	}
}

// insertDoc inserts d and returns the database error (nil when it worked).
func insertDoc(pool *pgxpool.Pool, d docRow) error {
	_, err := pool.Exec(context.Background(),
		`INSERT INTO documents
		     (id, tenant_id, uploaded_by, filename, storage_key, sha256, size_bytes, status)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, COALESCE(NULLIF($8, ''), 'uploaded'))`,
		d.ID, d.TenantID, d.UploadedBy, d.Filename, d.StorageKey, d.SHA256, d.Size, d.Status)

	return err
}

func TestDocumentsSchema(t *testing.T) {
	ctx := context.Background()

	// newTenantAndUser gives each test its own database with one tenant and one user.
	newTenantAndUser := func(t *testing.T) (*pgxpool.Pool, string, string) {
		t.Helper()

		pool := testdb.NewPool(t)

		return pool, insertTenant(t, pool), insertUser(t, pool, "alice@example.com")
	}

	t.Run("a valid document is accepted and starts as uploaded", func(t *testing.T) {
		pool, tenantID, userID := newTenantAndUser(t)
		doc := validDoc(tenantID, userID)

		if err := insertDoc(pool, doc); err != nil {
			t.Fatalf("insert: %v", err)
		}

		var status string
		err := pool.QueryRow(ctx, `SELECT status FROM documents WHERE id = $1`, doc.ID).Scan(&status)
		if err != nil {
			t.Fatalf("read status: %v", err)
		}
		if status != "uploaded" {
			t.Fatalf("expected the default status uploaded, got %q", status)
		}
	})

	t.Run("filename must have 1 to 255 characters", func(t *testing.T) {
		pool, tenantID, userID := newTenantAndUser(t)

		for _, name := range []string{"", strings.Repeat("a", 256)} {
			doc := validDoc(tenantID, userID)
			doc.Filename = name

			requireSQLState(t, insertDoc(pool, doc), checkViolation)
		}
	})

	t.Run("sha256 must be exactly 32 bytes", func(t *testing.T) {
		pool, tenantID, userID := newTenantAndUser(t)
		doc := validDoc(tenantID, userID)
		doc.SHA256 = bytes.Repeat([]byte{0x01}, 31)

		requireSQLState(t, insertDoc(pool, doc), checkViolation)
	})

	t.Run("size must be greater than zero", func(t *testing.T) {
		pool, tenantID, userID := newTenantAndUser(t)

		for _, size := range []int64{0, -1} {
			doc := validDoc(tenantID, userID)
			doc.Size = size

			requireSQLState(t, insertDoc(pool, doc), checkViolation)
		}
	})

	t.Run("status must be one of the known values", func(t *testing.T) {
		pool, tenantID, userID := newTenantAndUser(t)

		for _, status := range []string{"uploaded", "text_extracted", "analyzed", "ready", "failed"} {
			doc := validDoc(tenantID, userID)
			doc.Status = status
			doc.SHA256 = bytes.Repeat([]byte(status[:1]), 32) // a different hash for each row

			if err := insertDoc(pool, doc); err != nil {
				t.Fatalf("status %q should be accepted: %v", status, err)
			}
		}

		bad := validDoc(tenantID, userID)
		bad.Status = "done"
		bad.SHA256 = bytes.Repeat([]byte{0x7f}, 32)

		requireSQLState(t, insertDoc(pool, bad), checkViolation)
	})

	// The key is built from two UUIDs we generate, never from user text. The
	// database checks it too, so a bug cannot point a row at another tenant's
	// folder or at a path like ../../etc/passwd.
	t.Run("storage key must be tenant_id/document_id", func(t *testing.T) {
		pool, tenantID, userID := newTenantAndUser(t)
		otherTenant := insertTenant(t, pool)

		wrongKeys := map[string]string{
			"path traversal":       "../../etc/passwd",
			"another tenant":       otherTenant + "/" + uuid.NewString(),
			"missing the document": tenantID,
			"empty":                "",
		}

		for name, key := range wrongKeys {
			doc := validDoc(tenantID, userID)
			doc.StorageKey = key

			if err := insertDoc(pool, doc); err == nil {
				t.Fatalf("%s: the key %q was accepted", name, key)
			} else {
				requireSQLState(t, err, checkViolation)
			}
		}
	})

	t.Run("the same file twice in one tenant is refused", func(t *testing.T) {
		pool, tenantID, userID := newTenantAndUser(t)

		if err := insertDoc(pool, validDoc(tenantID, userID)); err != nil {
			t.Fatalf("first insert: %v", err)
		}

		// Same content (same sha256), new id and key.
		requireSQLState(t, insertDoc(pool, validDoc(tenantID, userID)), uniqueViolation)
	})

	t.Run("the same file in two tenants is fine", func(t *testing.T) {
		pool, tenantID, userID := newTenantAndUser(t)
		otherTenant := insertTenant(t, pool)

		if err := insertDoc(pool, validDoc(tenantID, userID)); err != nil {
			t.Fatalf("tenant A: %v", err)
		}
		if err := insertDoc(pool, validDoc(otherTenant, userID)); err != nil {
			t.Fatalf("tenant B must be able to upload the same content: %v", err)
		}
	})

	t.Run("deleting a tenant deletes its documents", func(t *testing.T) {
		pool, tenantID, userID := newTenantAndUser(t)

		if err := insertDoc(pool, validDoc(tenantID, userID)); err != nil {
			t.Fatalf("insert: %v", err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM tenants WHERE id = $1`, tenantID); err != nil {
			t.Fatalf("delete tenant: %v", err)
		}

		if n := countRows(t, pool, "documents"); n != 0 {
			t.Fatalf("expected 0 documents, got %d", n)
		}
	})

	// There is no "delete account" feature yet. Until it exists, the database
	// refuses to orphan documents instead of silently losing the uploader.
	t.Run("a user who uploaded documents cannot be deleted", func(t *testing.T) {
		pool, tenantID, userID := newTenantAndUser(t)

		if err := insertDoc(pool, validDoc(tenantID, userID)); err != nil {
			t.Fatalf("insert: %v", err)
		}

		_, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID)

		requireSQLState(t, err, foreignKeyViolation)
	})
}
