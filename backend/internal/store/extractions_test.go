package store_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
	"github.com/pitercoding/aktenlens/backend/internal/store"
)

func date(year int, month time.Month, day int) *time.Time {
	d := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)

	return &d
}

func TestExtractions(t *testing.T) {
	ctx := context.Background()
	pool := testdb.NewPool(t)
	q := store.New(pool)

	tenantA := newTenant(t, q, "Tenant A")
	tenantB := newTenant(t, q, "Tenant B")
	alice := newMember(t, q, tenantA.ID, "alice@example.com", "owner")
	doc := newDocument(t, q, tenantA.ID, alice.ID, "contract.pdf", 1)

	amount := int64(1250000)
	currency := "EUR"
	notice := int32(90)

	params := func(tenantID uuid.UUID, model string) store.UpsertExtractionParams {
		return store.UpsertExtractionParams{
			DocumentID:       doc.ID,
			TenantID:         tenantID,
			DocType:          "contract",
			Parties:          []byte(`["Acme GmbH","Beta AG"]`),
			AmountCents:      &amount,
			Currency:         &currency,
			StartDate:        date(2026, 1, 1),
			EndDate:          date(2026, 12, 31),
			NoticePeriodDays: &notice,
			Raw:              []byte(`{"doc_type":"contract"}`),
			Model:            model,
		}
	}

	t.Run("a new extraction of another tenant is refused by the foreign key", func(t *testing.T) {
		_, err := q.UpsertExtraction(ctx, params(tenantB.ID, "stolen"))

		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23503" {
			t.Fatalf("expected a foreign key violation (23503), got %v", err)
		}
	})

	t.Run("the extraction is saved and read back", func(t *testing.T) {
		if n, err := q.UpsertExtraction(ctx, params(tenantA.ID, "model-1")); err != nil || n != 1 {
			t.Fatalf("save: %d rows, err %v", n, err)
		}

		got, err := q.GetExtraction(ctx, store.GetExtractionParams{TenantID: tenantA.ID, DocumentID: doc.ID})
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if got.DocType != "contract" || got.Model != "model-1" ||
			got.AmountCents == nil || *got.AmountCents != 1250000 ||
			got.Currency == nil || *got.Currency != "EUR" ||
			got.EndDate == nil || !got.EndDate.Equal(*date(2026, 12, 31)) ||
			got.NoticePeriodDays == nil || *got.NoticePeriodDays != 90 {
			t.Fatalf("unexpected extraction: %+v", got)
		}
	})

	// Reprocessing analyzes again: the new answer replaces the old one.
	t.Run("saving again replaces the extraction", func(t *testing.T) {
		if n, err := q.UpsertExtraction(ctx, params(tenantA.ID, "model-2")); err != nil || n != 1 {
			t.Fatalf("save again: %d rows, err %v", n, err)
		}

		got, err := q.GetExtraction(ctx, store.GetExtractionParams{TenantID: tenantA.ID, DocumentID: doc.ID})
		if err != nil || got.Model != "model-2" {
			t.Fatalf("expected the new extraction, got %+v (err %v)", got, err)
		}
	})

	t.Run("reading with the wrong tenant finds nothing", func(t *testing.T) {
		_, err := q.GetExtraction(ctx, store.GetExtractionParams{TenantID: tenantB.ID, DocumentID: doc.ID})

		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("expected pgx.ErrNoRows, got %v", err)
		}
	})

	// The row already exists here, so the foreign key is not checked: the WHERE
	// in the query is what protects it (same lesson as UpsertDocumentText).
	t.Run("overwriting an existing extraction of another tenant changes nothing", func(t *testing.T) {
		n, err := q.UpsertExtraction(ctx, params(tenantB.ID, "stolen"))
		if err != nil || n != 0 {
			t.Fatalf("expected 0 rows changed, got %d (err %v)", n, err)
		}

		got, err := q.GetExtraction(ctx, store.GetExtractionParams{TenantID: tenantA.ID, DocumentID: doc.ID})
		if err != nil || got.Model != "model-2" {
			t.Fatalf("the extraction of tenant A must be untouched, got %+v (err %v)", got, err)
		}
	})

	t.Run("optional fields can be NULL", func(t *testing.T) {
		other := newDocument(t, q, tenantA.ID, alice.ID, "report.pdf", 2)

		_, err := q.UpsertExtraction(ctx, store.UpsertExtractionParams{
			DocumentID: other.ID,
			TenantID:   tenantA.ID,
			DocType:    "report",
			Parties:    []byte(`[]`),
			Raw:        []byte(`{}`),
			Model:      "model-1",
		})
		if err != nil {
			t.Fatalf("save: %v", err)
		}

		got, err := q.GetExtraction(ctx, store.GetExtractionParams{TenantID: tenantA.ID, DocumentID: other.ID})
		if err != nil || got.AmountCents != nil || got.Currency != nil || got.StartDate != nil ||
			got.EndDate != nil || got.NoticePeriodDays != nil {
			t.Fatalf("expected NULL optional fields, got %+v (err %v)", got, err)
		}
	})
}

func TestMarkDocumentAnalyzed(t *testing.T) {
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
	setStatus := func(id uuid.UUID, status string) {
		t.Helper()

		if _, err := pool.Exec(ctx, `UPDATE documents SET status = $1 WHERE id = $2`, status, id); err != nil {
			t.Fatalf("set status: %v", err)
		}
	}
	mark := func(tenant, id uuid.UUID) int64 {
		t.Helper()

		n, err := q.MarkDocumentAnalyzed(ctx, store.MarkDocumentAnalyzedParams{TenantID: tenant, ID: id})
		if err != nil {
			t.Fatalf("mark analyzed: %v", err)
		}

		return n
	}

	t.Run("a document with extracted text becomes analyzed", func(t *testing.T) {
		doc := newDocument(t, q, tenantID, userID, "a.pdf", 1)
		setStatus(doc.ID, "text_extracted")

		if n := mark(tenantID, doc.ID); n != 1 || statusOf(doc.ID) != "analyzed" {
			t.Fatalf("expected 1 row and status analyzed, got %d and %q", n, statusOf(doc.ID))
		}
	})

	// The same job can run twice. The second run must not change anything.
	t.Run("a document that is already analyzed is not changed again", func(t *testing.T) {
		doc := newDocument(t, q, tenantID, userID, "b.pdf", 2)
		setStatus(doc.ID, "analyzed")

		if n := mark(tenantID, doc.ID); n != 0 {
			t.Fatalf("expected 0 rows, got %d", n)
		}
	})

	// Only text_extracted moves forward: a document that never had its text
	// extracted, or already failed, is never pulled into analyzed.
	t.Run("only text_extracted moves forward", func(t *testing.T) {
		for i, status := range []string{"uploaded", "failed", "ready"} {
			doc := newDocument(t, q, tenantID, userID, status+".pdf", byte(10+i))
			setStatus(doc.ID, status)

			if n := mark(tenantID, doc.ID); n != 0 || statusOf(doc.ID) != status {
				t.Fatalf("status %q must stay, got %d rows and %q", status, n, statusOf(doc.ID))
			}
		}
	})

	t.Run("the wrong tenant changes nothing", func(t *testing.T) {
		doc := newDocument(t, q, tenantID, userID, "c.pdf", 3)
		setStatus(doc.ID, "text_extracted")

		if n := mark(other.ID, doc.ID); n != 0 || statusOf(doc.ID) != "text_extracted" {
			t.Fatalf("expected no change, got %d rows and %q", n, statusOf(doc.ID))
		}
	})
}

func TestLLMUsage(t *testing.T) {
	ctx := context.Background()
	pool := testdb.NewPool(t)
	q := store.New(pool)

	tenantA := newTenant(t, q, "Tenant A")
	tenantB := newTenant(t, q, "Tenant B")

	monday := *date(2026, 12, 21)
	tuesday := *date(2026, 12, 22)

	reserve := func(tenantID uuid.UUID, day time.Time, limit int32) int64 {
		t.Helper()

		n, err := q.ReserveLLMCall(ctx, store.ReserveLLMCallParams{TenantID: tenantID, Day: day, CallLimit: limit})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}

		return n
	}
	usage := func(tenantID uuid.UUID, day time.Time) store.LlmUsage {
		t.Helper()

		u, err := q.GetLLMUsage(ctx, store.GetLLMUsageParams{TenantID: tenantID, Day: day})
		if err != nil {
			t.Fatalf("get usage: %v", err)
		}

		return u
	}

	t.Run("calls are reserved until the limit, then refused", func(t *testing.T) {
		for i := 1; i <= 3; i++ {
			if n := reserve(tenantA.ID, monday, 3); n != 1 {
				t.Fatalf("reservation %d must work, got %d rows", i, n)
			}
		}

		if n := reserve(tenantA.ID, monday, 3); n != 0 {
			t.Fatalf("the 4th reservation must be refused, got %d rows", n)
		}
		if u := usage(tenantA.ID, monday); u.Calls != 3 {
			t.Fatalf("a refused reservation must not count, got %d calls", u.Calls)
		}
	})

	t.Run("a new day starts from zero", func(t *testing.T) {
		if n := reserve(tenantA.ID, tuesday, 3); n != 1 {
			t.Fatalf("a new day must accept calls, got %d rows", n)
		}
	})

	t.Run("each tenant has its own budget", func(t *testing.T) {
		if n := reserve(tenantB.ID, monday, 3); n != 1 {
			t.Fatalf("tenant B must not be blocked by tenant A, got %d rows", n)
		}
	})

	// A limit of zero means "no AI for this tenant", even on the first call of
	// the day, when there is no row yet.
	t.Run("a limit of zero refuses even the first call", func(t *testing.T) {
		wednesday := *date(2026, 12, 23)

		if n := reserve(tenantA.ID, wednesday, 0); n != 0 {
			t.Fatalf("expected 0 rows, got %d", n)
		}
	})

	t.Run("tokens are added to the day of the tenant", func(t *testing.T) {
		for range 2 {
			n, err := q.AddLLMTokens(ctx, store.AddLLMTokensParams{
				TenantID: tenantA.ID, Day: monday, InputTokens: 1000, OutputTokens: 200,
			})
			if err != nil || n != 1 {
				t.Fatalf("add tokens: %d rows, err %v", n, err)
			}
		}

		if u := usage(tenantA.ID, monday); u.InputTokens != 2000 || u.OutputTokens != 400 {
			t.Fatalf("expected 2000 in and 400 out, got %+v", u)
		}
		if u := usage(tenantB.ID, monday); u.InputTokens != 0 {
			t.Fatalf("tokens of tenant A must not reach tenant B, got %+v", u)
		}
	})

	t.Run("tokens for a day with no reservation change nothing", func(t *testing.T) {
		n, err := q.AddLLMTokens(ctx, store.AddLLMTokensParams{
			TenantID: tenantB.ID, Day: *date(2026, 1, 1), InputTokens: 1, OutputTokens: 1,
		})
		if err != nil || n != 0 {
			t.Fatalf("expected 0 rows, got %d (err %v)", n, err)
		}
	})

	t.Run("an unknown day or tenant finds nothing", func(t *testing.T) {
		_, err := q.GetLLMUsage(ctx, store.GetLLMUsageParams{TenantID: tenantB.ID, Day: *date(2026, 1, 1)})

		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("expected pgx.ErrNoRows, got %v", err)
		}
	})
}

// The database, not the Go code, decides who gets the last reservation: with
// many goroutines at once, exactly "limit" of them win. Run it with -race.
func TestReserveLLMCallUnderConcurrency(t *testing.T) {
	ctx := context.Background()
	pool := testdb.NewPool(t)
	q := store.New(pool)
	tenant := newTenant(t, q, "Tenant A")

	const (
		limit     = 5
		attempts  = 40
		dayNumber = 21
	)
	day := *date(2026, 12, dayNumber)

	var (
		wg      sync.WaitGroup
		granted atomic.Int64
	)

	for range attempts {
		wg.Add(1)

		go func() {
			defer wg.Done()

			n, err := q.ReserveLLMCall(ctx, store.ReserveLLMCallParams{TenantID: tenant.ID, Day: day, CallLimit: limit})
			if err != nil {
				t.Errorf("reserve: %v", err)

				return
			}

			granted.Add(n)
		}()
	}

	wg.Wait()

	if got := granted.Load(); got != limit {
		t.Fatalf("expected exactly %d reservations, got %d", limit, got)
	}
}

// A call that never reached the provider (it was down) cost nothing, so the
// place it took is given back.
func TestReleaseLLMCall(t *testing.T) {
	ctx := context.Background()
	pool := testdb.NewPool(t)
	q := store.New(pool)

	tenantA := newTenant(t, q, "Tenant A")
	tenantB := newTenant(t, q, "Tenant B")
	day := *date(2026, 12, 21)

	reserve := func(tenantID uuid.UUID) {
		t.Helper()

		n, err := q.ReserveLLMCall(ctx, store.ReserveLLMCallParams{TenantID: tenantID, Day: day, CallLimit: 10})
		if err != nil || n != 1 {
			t.Fatalf("reserve: %d rows, err %v", n, err)
		}
	}
	release := func(tenantID uuid.UUID) int64 {
		t.Helper()

		n, err := q.ReleaseLLMCall(ctx, store.ReleaseLLMCallParams{TenantID: tenantID, Day: day})
		if err != nil {
			t.Fatalf("release: %v", err)
		}

		return n
	}
	calls := func(tenantID uuid.UUID) int32 {
		t.Helper()

		u, err := q.GetLLMUsage(ctx, store.GetLLMUsageParams{TenantID: tenantID, Day: day})
		if err != nil {
			t.Fatalf("get usage: %v", err)
		}

		return u.Calls
	}

	reserve(tenantA.ID)
	reserve(tenantA.ID)
	reserve(tenantB.ID)

	t.Run("a release gives one place back, to that tenant only", func(t *testing.T) {
		if n := release(tenantA.ID); n != 1 {
			t.Fatalf("expected 1 row, got %d", n)
		}
		if got := calls(tenantA.ID); got != 1 {
			t.Fatalf("expected 1 call left for tenant A, got %d", got)
		}
		if got := calls(tenantB.ID); got != 1 {
			t.Fatalf("tenant B must be untouched, got %d", got)
		}
	})

	// A bug that releases twice must not make the counter negative: the CHECK
	// would refuse it and the worker would fail.
	t.Run("the counter never goes below zero", func(t *testing.T) {
		release(tenantA.ID)
		release(tenantA.ID)
		release(tenantA.ID)

		if got := calls(tenantA.ID); got != 0 {
			t.Fatalf("expected 0 calls, got %d", got)
		}
	})

	t.Run("a day with no reservation changes nothing", func(t *testing.T) {
		n, err := q.ReleaseLLMCall(ctx, store.ReleaseLLMCallParams{TenantID: tenantA.ID, Day: *date(2026, 1, 1)})
		if err != nil || n != 0 {
			t.Fatalf("expected 0 rows, got %d (err %v)", n, err)
		}
	})
}
