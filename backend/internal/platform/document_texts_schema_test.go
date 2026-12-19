package platform

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
)

// insertText inserts the extracted text of a document and returns the database
// error (nil when it worked).
func insertText(pool *pgxpool.Pool, tenantID, documentID, content string) error {
	_, err := pool.Exec(context.Background(),
		`INSERT INTO document_texts (document_id, tenant_id, content) VALUES ($1, $2, $3)`,
		documentID, tenantID, content)

	return err
}

func TestDocumentTextsSchema(t *testing.T) {
	ctx := context.Background()

	type world struct {
		pool     *pgxpool.Pool
		tenantID string
		docID    string
	}
	newWorld := func(t *testing.T) world {
		t.Helper()

		pool := testdb.NewPool(t)
		tenantID := insertTenant(t, pool)
		userID := insertUser(t, pool, "alice@example.com")

		return world{pool, tenantID, insertDocument(t, pool, tenantID, userID, 1)}
	}

	t.Run("a valid text is accepted", func(t *testing.T) {
		w := newWorld(t)

		if err := insertText(w.pool, w.tenantID, w.docID, "Hello from the contract"); err != nil {
			t.Fatalf("insert: %v", err)
		}

		var content string
		err := w.pool.QueryRow(ctx, `SELECT content FROM document_texts WHERE document_id = $1`, w.docID).Scan(&content)
		if err != nil || content != "Hello from the contract" {
			t.Fatalf("expected the text back, got %q (err %v)", content, err)
		}
	})

	// A PDF without text (a scan) gives an empty string. That is a result, not
	// an error: "we looked and found no text".
	t.Run("an empty text is accepted", func(t *testing.T) {
		w := newWorld(t)

		if err := insertText(w.pool, w.tenantID, w.docID, ""); err != nil {
			t.Fatalf("insert: %v", err)
		}
	})

	t.Run("a document has at most one text", func(t *testing.T) {
		w := newWorld(t)

		if err := insertText(w.pool, w.tenantID, w.docID, "first"); err != nil {
			t.Fatalf("first insert: %v", err)
		}

		requireSQLState(t, insertText(w.pool, w.tenantID, w.docID, "second"), uniqueViolation)
	})

	// Safety net. The worker cuts the text earlier, this stops a bug from
	// filling the database.
	t.Run("the text has at most 1 MiB of characters", func(t *testing.T) {
		w := newWorld(t)

		requireSQLState(t,
			insertText(w.pool, w.tenantID, w.docID, strings.Repeat("a", (1<<20)+1)),
			checkViolation)
	})

	t.Run("the document must exist", func(t *testing.T) {
		w := newWorld(t)

		requireSQLState(t, insertText(w.pool, w.tenantID, uuid.NewString(), "x"), foreignKeyViolation)
	})

	t.Run("a text cannot be saved under another tenant", func(t *testing.T) {
		w := newWorld(t)
		otherTenant := insertTenant(t, w.pool)

		requireSQLState(t, insertText(w.pool, otherTenant, w.docID, "x"), foreignKeyViolation)
	})

	t.Run("deleting a document deletes its text", func(t *testing.T) {
		w := newWorld(t)

		if err := insertText(w.pool, w.tenantID, w.docID, "text"); err != nil {
			t.Fatalf("insert: %v", err)
		}
		if _, err := w.pool.Exec(ctx, `DELETE FROM documents WHERE id = $1`, w.docID); err != nil {
			t.Fatalf("delete document: %v", err)
		}

		if n := countRows(t, w.pool, "document_texts"); n != 0 {
			t.Fatalf("expected 0 texts, got %d", n)
		}
	})
}
