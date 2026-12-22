package analyze_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
	"github.com/pitercoding/aktenlens/backend/internal/store"
)

// clock is a time that a test moves by hand.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

func (c *clock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = t
}

// budgetWorld is a fresh database with two tenants and a Budget whose clock the
// test controls.
type budgetWorld struct {
	pool    *pgxpool.Pool
	q       *store.Queries
	clock   *clock
	budget  *analyze.Budget
	tenantA uuid.UUID
	tenantB uuid.UUID
}

func newBudgetWorld(t *testing.T, limit int) budgetWorld {
	t.Helper()

	pool := testdb.NewPool(t)
	q := store.New(pool)
	ctx := context.Background()

	a, err := q.CreateTenant(ctx, "Tenant A")
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	b, err := q.CreateTenant(ctx, "Tenant B")
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}

	clk := &clock{now: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)}
	budget, err := analyze.NewBudget(pool, limit, analyze.WithBudgetClock(clk.Now))
	if err != nil {
		t.Fatalf("new budget: %v", err)
	}

	return budgetWorld{pool, q, clk, budget, a.ID, b.ID}
}

func (w budgetWorld) usage(t *testing.T, tenantID uuid.UUID, day time.Time) store.LlmUsage {
	t.Helper()

	u, err := w.q.GetLLMUsage(context.Background(), store.GetLLMUsageParams{TenantID: tenantID, Day: day})
	if err != nil {
		t.Fatalf("get usage: %v", err)
	}

	return u
}

func utcDay(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func TestBudgetAllowsCallsUntilTheLimit(t *testing.T) {
	ctx := context.Background()
	w := newBudgetWorld(t, 3)

	for i := 1; i <= 3; i++ {
		if _, err := w.budget.Reserve(ctx, w.tenantA); err != nil {
			t.Fatalf("reservation %d must work: %v", i, err)
		}
	}

	_, err := w.budget.Reserve(ctx, w.tenantA)
	if !errors.Is(err, analyze.ErrBudgetExceeded) {
		t.Fatalf("the 4th reservation must be refused with ErrBudgetExceeded, got %v", err)
	}
}

func TestBudgetIsPerTenant(t *testing.T) {
	ctx := context.Background()
	w := newBudgetWorld(t, 1)

	if _, err := w.budget.Reserve(ctx, w.tenantA); err != nil {
		t.Fatalf("tenant A: %v", err)
	}
	if _, err := w.budget.Reserve(ctx, w.tenantA); !errors.Is(err, analyze.ErrBudgetExceeded) {
		t.Fatalf("tenant A is over its limit, got %v", err)
	}
	if _, err := w.budget.Reserve(ctx, w.tenantB); err != nil {
		t.Fatalf("tenant B must not pay for tenant A: %v", err)
	}
}

func TestBudgetStartsAgainEachUTCDay(t *testing.T) {
	ctx := context.Background()
	w := newBudgetWorld(t, 1)

	if _, err := w.budget.Reserve(ctx, w.tenantA); err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := w.budget.Reserve(ctx, w.tenantA); !errors.Is(err, analyze.ErrBudgetExceeded) {
		t.Fatalf("expected the limit to be reached, got %v", err)
	}

	w.clock.Set(time.Date(2026, 12, 22, 0, 0, 1, 0, time.UTC))

	if _, err := w.budget.Reserve(ctx, w.tenantA); err != nil {
		t.Fatalf("a new day must start from zero: %v", err)
	}
}

// The day is the UTC day, whatever time zone the clock is in: the budget must not
// depend on where the server runs.
func TestBudgetCountsInUTC(t *testing.T) {
	ctx := context.Background()
	w := newBudgetWorld(t, 5)

	// 00:30 on the 22nd in a UTC+2 zone is 22:30 on the 21st in UTC.
	plusTwo := time.FixedZone("UTC+2", 2*60*60)
	w.clock.Set(time.Date(2026, 12, 22, 0, 30, 0, 0, plusTwo))

	r, err := w.budget.Reserve(ctx, w.tenantA)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}

	if !r.Day.Equal(utcDay(2026, 12, 21)) {
		t.Fatalf("expected the UTC day 2026-12-21, got %v", r.Day)
	}
	if got := w.usage(t, w.tenantA, utcDay(2026, 12, 21)).Calls; got != 1 {
		t.Fatalf("expected the call on 2026-12-21, got %d", got)
	}
}

func TestBudgetRecordAddsTheTokens(t *testing.T) {
	ctx := context.Background()
	w := newBudgetWorld(t, 5)

	r, err := w.budget.Reserve(ctx, w.tenantA)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}

	if err := w.budget.Record(ctx, r, analyze.Usage{InputTokens: 1000, OutputTokens: 200}); err != nil {
		t.Fatalf("record: %v", err)
	}

	u := w.usage(t, w.tenantA, r.Day)
	if u.Calls != 1 || u.InputTokens != 1000 || u.OutputTokens != 200 {
		t.Fatalf("unexpected usage: %+v", u)
	}
}

// A call can start at 23:59 and end after midnight. Its tokens belong to the day
// of the reservation, not to the day it ended.
func TestBudgetRecordUsesTheDayOfTheReservation(t *testing.T) {
	ctx := context.Background()
	w := newBudgetWorld(t, 5)

	w.clock.Set(time.Date(2026, 12, 21, 23, 59, 59, 0, time.UTC))
	r, err := w.budget.Reserve(ctx, w.tenantA)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}

	w.clock.Set(time.Date(2026, 12, 22, 0, 0, 5, 0, time.UTC))
	if err := w.budget.Record(ctx, r, analyze.Usage{InputTokens: 10, OutputTokens: 5}); err != nil {
		t.Fatalf("record: %v", err)
	}

	if got := w.usage(t, w.tenantA, utcDay(2026, 12, 21)); got.InputTokens != 10 {
		t.Fatalf("the tokens must go to the 21st, got %+v", got)
	}
}

func TestBudgetRecordIgnoresNegativeTokens(t *testing.T) {
	ctx := context.Background()
	w := newBudgetWorld(t, 5)

	r, _ := w.budget.Reserve(ctx, w.tenantA)

	if err := w.budget.Record(ctx, r, analyze.Usage{InputTokens: -50, OutputTokens: -1}); err != nil {
		t.Fatalf("record: %v", err)
	}

	if u := w.usage(t, w.tenantA, r.Day); u.InputTokens != 0 || u.OutputTokens != 0 {
		t.Fatalf("negative tokens must count as zero, got %+v", u)
	}
}

func TestBudgetRecordNeedsARealReservation(t *testing.T) {
	ctx := context.Background()
	w := newBudgetWorld(t, 5)

	if err := w.budget.Record(ctx, analyze.Reservation{}, analyze.Usage{InputTokens: 1}); err == nil {
		t.Fatal("expected an error for an empty reservation")
	}

	// A made-up reservation (right tenant, a day with no row) finds nothing to update.
	fake := analyze.Reservation{TenantID: w.tenantA, Day: utcDay(2020, 1, 1)}
	if err := w.budget.Record(ctx, fake, analyze.Usage{InputTokens: 1}); err == nil {
		t.Fatal("expected an error when there is no reservation for that day")
	}
}

func TestBudgetReleaseGivesThePlaceBack(t *testing.T) {
	ctx := context.Background()
	w := newBudgetWorld(t, 1)

	r, err := w.budget.Reserve(ctx, w.tenantA)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if _, err := w.budget.Reserve(ctx, w.tenantA); !errors.Is(err, analyze.ErrBudgetExceeded) {
		t.Fatalf("expected the limit to be reached, got %v", err)
	}

	if err := w.budget.Release(ctx, r); err != nil {
		t.Fatalf("release: %v", err)
	}

	if _, err := w.budget.Reserve(ctx, w.tenantA); err != nil {
		t.Fatalf("after a release there is room again: %v", err)
	}
}

// A call that was released and then released again (a bug) must not open a
// second place.
func TestBudgetReleaseTwiceDoesNotGoBelowZero(t *testing.T) {
	ctx := context.Background()
	w := newBudgetWorld(t, 2)

	r, _ := w.budget.Reserve(ctx, w.tenantA)

	for range 3 {
		if err := w.budget.Release(ctx, r); err != nil {
			t.Fatalf("release: %v", err)
		}
	}

	if got := w.usage(t, w.tenantA, r.Day).Calls; got != 0 {
		t.Fatalf("expected 0 calls, got %d", got)
	}
}

func TestBudgetWithLimitZeroIsOff(t *testing.T) {
	w := newBudgetWorld(t, 0)

	_, err := w.budget.Reserve(context.Background(), w.tenantA)

	if !errors.Is(err, analyze.ErrBudgetExceeded) {
		t.Fatalf("a limit of 0 must refuse every call, got %v", err)
	}
}

func TestNewBudgetRefusesANegativeLimit(t *testing.T) {
	pool := testdb.NewPool(t)

	if _, err := analyze.NewBudget(pool, -1); err == nil {
		t.Fatal("expected an error")
	}
}

// Many workers asking at once: the database decides, so exactly "limit" win.
func TestBudgetUnderConcurrency(t *testing.T) {
	ctx := context.Background()
	w := newBudgetWorld(t, 5)

	var (
		wg      sync.WaitGroup
		granted atomic.Int64
		refused atomic.Int64
	)

	for range 40 {
		wg.Add(1)

		go func() {
			defer wg.Done()

			_, err := w.budget.Reserve(ctx, w.tenantA)

			switch {
			case err == nil:
				granted.Add(1)
			case errors.Is(err, analyze.ErrBudgetExceeded):
				refused.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}

	wg.Wait()

	if granted.Load() != 5 || refused.Load() != 35 {
		t.Fatalf("expected 5 granted and 35 refused, got %d and %d", granted.Load(), refused.Load())
	}
}
