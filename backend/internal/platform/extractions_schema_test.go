package platform

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
)

// extractionRow holds the values of one extraction. Zero values mean "a good
// value", so each test changes only the field it wants to break. Pointers and
// empty strings mean "NULL" for the optional fields.
type extractionRow struct {
	TenantID   string
	DocumentID string
	DocType    string // "" = contract
	Parties    string // "" = a list with one party
	AmountCent *int64
	Currency   string // "" = NULL
	StartDate  string // "" = NULL, otherwise YYYY-MM-DD
	EndDate    string // "" = NULL, otherwise YYYY-MM-DD
	NoticeDays *int
	Raw        string // "" = an empty object
	Model      string // "" = a model name
}

// insertExtraction inserts e and returns the database error (nil when it worked).
func insertExtraction(pool *pgxpool.Pool, e extractionRow) error {
	_, err := pool.Exec(context.Background(),
		`INSERT INTO extractions
		     (document_id, tenant_id, doc_type, parties, amount_cents, currency,
		      start_date, end_date, notice_period_days, raw, model)
		 VALUES ($1, $2,
		     COALESCE(NULLIF($3, ''), 'contract'),
		     COALESCE(NULLIF($4, ''), '["Acme GmbH"]')::jsonb,
		     $5,
		     NULLIF($6, ''),
		     NULLIF($7, '')::date,
		     NULLIF($8, '')::date,
		     $9,
		     COALESCE(NULLIF($10, ''), '{}')::jsonb,
		     COALESCE(NULLIF($11, ''), 'test-model'))`,
		e.DocumentID, e.TenantID, e.DocType, e.Parties, e.AmountCent, e.Currency,
		e.StartDate, e.EndDate, e.NoticeDays, e.Raw, e.Model)

	return err
}

func ptr[T any](v T) *T { return &v }

func TestExtractionsSchema(t *testing.T) {
	ctx := context.Background()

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
	good := func(w world) extractionRow {
		return extractionRow{TenantID: w.tenantID, DocumentID: w.docID}
	}

	t.Run("a complete extraction is accepted", func(t *testing.T) {
		w := newWorld(t)
		e := good(w)
		e.AmountCent = ptr(int64(1250000))
		e.Currency = "EUR"
		e.StartDate = "2026-01-01"
		e.EndDate = "2026-12-31"
		e.NoticeDays = ptr(90)

		if err := insertExtraction(w.pool, e); err != nil {
			t.Fatalf("insert: %v", err)
		}

		var docType string
		var amount int64
		err := w.pool.QueryRow(ctx,
			`SELECT doc_type, amount_cents FROM extractions WHERE document_id = $1`, w.docID).Scan(&docType, &amount)
		if err != nil || docType != "contract" || amount != 1250000 {
			t.Fatalf("expected the values back, got %q %d (err %v)", docType, amount, err)
		}
	})

	// A document may have no amount, no dates and no notice period (a report).
	t.Run("the optional fields can be empty", func(t *testing.T) {
		w := newWorld(t)

		if err := insertExtraction(w.pool, good(w)); err != nil {
			t.Fatalf("insert: %v", err)
		}
	})

	t.Run("a document has at most one extraction", func(t *testing.T) {
		w := newWorld(t)

		if err := insertExtraction(w.pool, good(w)); err != nil {
			t.Fatalf("first insert: %v", err)
		}

		requireSQLState(t, insertExtraction(w.pool, good(w)), uniqueViolation)
	})

	t.Run("the document type must be one we know", func(t *testing.T) {
		w := newWorld(t)

		// Each type goes on its own document (an extraction is one per document).
		for i, ok := range []string{"contract", "invoice", "employment", "insurance", "report", "other"} {
			e := extractionRow{
				TenantID:   w.tenantID,
				DocumentID: insertDocument(t, w.pool, w.tenantID, w.userID, byte(i+2)),
				DocType:    ok,
			}
			if err := insertExtraction(w.pool, e); err != nil {
				t.Fatalf("type %q must be accepted: %v", ok, err)
			}
		}

		bad := good(w)
		bad.DocType = "love-letter"
		requireSQLState(t, insertExtraction(w.pool, bad), checkViolation)
	})

	t.Run("the amount cannot be negative", func(t *testing.T) {
		w := newWorld(t)
		bad := good(w)
		bad.AmountCent = ptr(int64(-1))
		bad.Currency = "EUR"

		requireSQLState(t, insertExtraction(w.pool, bad), checkViolation)
	})

	// An amount without a currency (or the other way round) is a number nobody
	// can use.
	t.Run("amount and currency come together", func(t *testing.T) {
		w := newWorld(t)

		onlyAmount := good(w)
		onlyAmount.AmountCent = ptr(int64(100))
		requireSQLState(t, insertExtraction(w.pool, onlyAmount), checkViolation)

		onlyCurrency := good(w)
		onlyCurrency.Currency = "EUR"
		requireSQLState(t, insertExtraction(w.pool, onlyCurrency), checkViolation)
	})

	t.Run("the currency is three capital letters", func(t *testing.T) {
		w := newWorld(t)

		for _, currency := range []string{"eur", "EU", "EURO", "E1R"} {
			bad := good(w)
			bad.AmountCent = ptr(int64(100))
			bad.Currency = currency

			requireSQLState(t, insertExtraction(w.pool, bad), checkViolation)
		}
	})

	t.Run("the contract cannot end before it starts", func(t *testing.T) {
		w := newWorld(t)
		bad := good(w)
		bad.StartDate = "2026-06-01"
		bad.EndDate = "2026-05-31"

		requireSQLState(t, insertExtraction(w.pool, bad), checkViolation)
	})

	t.Run("the notice period cannot be negative", func(t *testing.T) {
		w := newWorld(t)
		bad := good(w)
		bad.NoticeDays = ptr(-1)

		requireSQLState(t, insertExtraction(w.pool, bad), checkViolation)
	})

	t.Run("the parties are a list with at most 20 names", func(t *testing.T) {
		w := newWorld(t)

		notAList := good(w)
		notAList.Parties = `{"name": "Acme"}`
		requireSQLState(t, insertExtraction(w.pool, notAList), checkViolation)

		names := make([]string, 21)
		for i := range names {
			names[i] = `"Party"`
		}
		tooMany := good(w)
		tooMany.Parties = "[" + strings.Join(names, ",") + "]"
		requireSQLState(t, insertExtraction(w.pool, tooMany), checkViolation)
	})

	t.Run("raw must be an object and not too big", func(t *testing.T) {
		w := newWorld(t)

		notObject := good(w)
		notObject.Raw = `["x"]`
		requireSQLState(t, insertExtraction(w.pool, notObject), checkViolation)

		tooBig := good(w)
		tooBig.Raw = `{"x": "` + strings.Repeat("a", 70000) + `"}`
		requireSQLState(t, insertExtraction(w.pool, tooBig), checkViolation)
	})

	t.Run("the model name cannot be empty", func(t *testing.T) {
		w := newWorld(t)

		_, err := w.pool.Exec(ctx,
			`INSERT INTO extractions (document_id, tenant_id, doc_type, parties, raw, model)
			 VALUES ($1, $2, 'contract', '[]', '{}', '')`, w.docID, w.tenantID)

		requireSQLState(t, err, checkViolation)
	})

	t.Run("the document must exist", func(t *testing.T) {
		w := newWorld(t)
		e := good(w)
		e.DocumentID = uuid.NewString()

		requireSQLState(t, insertExtraction(w.pool, e), foreignKeyViolation)
	})

	t.Run("an extraction cannot be saved under another tenant", func(t *testing.T) {
		w := newWorld(t)
		e := good(w)
		e.TenantID = insertTenant(t, w.pool)

		requireSQLState(t, insertExtraction(w.pool, e), foreignKeyViolation)
	})

	t.Run("deleting a document deletes its extraction", func(t *testing.T) {
		w := newWorld(t)

		if err := insertExtraction(w.pool, good(w)); err != nil {
			t.Fatalf("insert: %v", err)
		}
		if _, err := w.pool.Exec(ctx, `DELETE FROM documents WHERE id = $1`, w.docID); err != nil {
			t.Fatalf("delete document: %v", err)
		}

		if n := countRows(t, w.pool, "extractions"); n != 0 {
			t.Fatalf("expected 0 extractions, got %d", n)
		}
	})
}

func TestLLMUsageSchema(t *testing.T) {
	ctx := context.Background()

	insert := func(pool *pgxpool.Pool, tenantID string, day string, calls, in, out int) error {
		_, err := pool.Exec(ctx,
			`INSERT INTO llm_usage (tenant_id, day, calls, input_tokens, output_tokens)
			 VALUES ($1, $2::date, $3, $4, $5)`, tenantID, day, calls, in, out)

		return err
	}

	t.Run("one row per tenant and day", func(t *testing.T) {
		pool := testdb.NewPool(t)
		tenantID := insertTenant(t, pool)

		if err := insert(pool, tenantID, "2026-12-21", 1, 100, 20); err != nil {
			t.Fatalf("first insert: %v", err)
		}
		if err := insert(pool, tenantID, "2026-12-22", 1, 100, 20); err != nil {
			t.Fatalf("another day must be accepted: %v", err)
		}

		requireSQLState(t, insert(pool, tenantID, "2026-12-21", 1, 0, 0), uniqueViolation)
	})

	t.Run("the counters cannot be negative", func(t *testing.T) {
		pool := testdb.NewPool(t)
		tenantID := insertTenant(t, pool)

		requireSQLState(t, insert(pool, tenantID, "2026-12-21", -1, 0, 0), checkViolation)
		requireSQLState(t, insert(pool, tenantID, "2026-12-21", 0, -1, 0), checkViolation)
		requireSQLState(t, insert(pool, tenantID, "2026-12-21", 0, 0, -1), checkViolation)
	})

	t.Run("the tenant must exist", func(t *testing.T) {
		pool := testdb.NewPool(t)

		requireSQLState(t, insert(pool, uuid.NewString(), "2026-12-21", 1, 0, 0), foreignKeyViolation)
	})
}
