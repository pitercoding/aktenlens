package platform

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
)

// chunkRow holds the values of one chunk. Zero values mean "a good value", so
// each test changes only the field it wants to break.
type chunkRow struct {
	TenantID   string
	DocumentID string
	Position   int
	Content    string // "" = a short text
	Dims       int    // 0 = 1536
	Model      string // "" = a model name
}

func insertChunk(pool *pgxpool.Pool, c chunkRow) error {
	if c.Dims == 0 {
		c.Dims = 1536
	}
	vector := "[1" + strings.Repeat(",0", c.Dims-1) + "]"

	_, err := pool.Exec(context.Background(),
		`INSERT INTO chunks (tenant_id, document_id, position, content, embedding, model)
		 VALUES ($1, $2, $3,
		     COALESCE(NULLIF($4, ''), 'the notice period is 90 days'),
		     $5::vector,
		     COALESCE(NULLIF($6, ''), 'test-model'))`,
		c.TenantID, c.DocumentID, c.Position, c.Content, vector, c.Model)

	return err
}

func TestChunksSchema(t *testing.T) {
	type world struct {
		pool     *pgxpool.Pool
		tenantID string
		userID   string
		docID    string
	}
	newWorld := func(t *testing.T) world {
		t.Helper()

		pool := testdb.NewPool(t)
		tenantID := insertTenant(t, pool)
		userID := insertUser(t, pool, "alice@example.com")

		return world{pool, tenantID, userID, insertDocument(t, pool, tenantID, userID, 1)}
	}
	good := func(w world) chunkRow {
		return chunkRow{TenantID: w.tenantID, DocumentID: w.docID}
	}
	count := func(t *testing.T, w world) int {
		t.Helper()

		var n int
		if err := w.pool.QueryRow(context.Background(), `SELECT count(*) FROM chunks`).Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}

		return n
	}

	t.Run("a good chunk is accepted", func(t *testing.T) {
		w := newWorld(t)

		if err := insertChunk(w.pool, good(w)); err != nil {
			t.Fatalf("insert: %v", err)
		}
	})

	t.Run("a chunk cannot belong to another tenant", func(t *testing.T) {
		w := newWorld(t)
		bad := good(w)
		bad.TenantID = insertTenant(t, w.pool)

		requireSQLState(t, insertChunk(w.pool, bad), foreignKeyViolation)
	})

	t.Run("a document has one chunk per position", func(t *testing.T) {
		w := newWorld(t)

		if err := insertChunk(w.pool, good(w)); err != nil {
			t.Fatalf("first insert: %v", err)
		}

		requireSQLState(t, insertChunk(w.pool, good(w)), uniqueViolation)
	})

	t.Run("bad values are refused", func(t *testing.T) {
		w := newWorld(t)

		negative := good(w)
		negative.Position = -1
		requireSQLState(t, insertChunk(w.pool, negative), checkViolation)

		huge := good(w)
		huge.Content = strings.Repeat("a", 2001)
		requireSQLState(t, insertChunk(w.pool, huge), checkViolation)

		longModel := good(w)
		longModel.Model = strings.Repeat("m", 101)
		requireSQLState(t, insertChunk(w.pool, longModel), checkViolation)
	})

	// A vector of another size cannot be compared with the others.
	t.Run("the vector must have 1536 numbers", func(t *testing.T) {
		w := newWorld(t)
		bad := good(w)
		bad.Dims = 3

		if err := insertChunk(w.pool, bad); err == nil {
			t.Fatal("a 3-number vector must be refused")
		}
	})

	// The right to erasure (DSGVO): nothing of the text stays behind.
	t.Run("deleting the document deletes its chunks", func(t *testing.T) {
		w := newWorld(t)

		if err := insertChunk(w.pool, good(w)); err != nil {
			t.Fatalf("insert: %v", err)
		}
		if _, err := w.pool.Exec(context.Background(), `DELETE FROM documents WHERE id = $1`, w.docID); err != nil {
			t.Fatalf("delete: %v", err)
		}

		if n := count(t, w); n != 0 {
			t.Fatalf("expected no chunks, got %d", n)
		}
	})
}
