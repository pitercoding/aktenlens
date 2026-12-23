package analyze

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/store"
)

// ErrBudgetExceeded means the tenant has used all its AI calls for today. It is
// not a problem of the document or of the provider: it is a limit that we set.
// Trying again today is useless, so the worker treats it as a permanent failure
// (the document can be reprocessed tomorrow).
var ErrBudgetExceeded = errors.New("analyze: the daily limit of AI calls was reached")

// Budget limits how many AI calls each tenant may make per day. It is what
// keeps one tenant (or a bug, or an attacker who uploads many files) from
// spending the whole bill.
//
// The numbers live in the database (llm_usage), not in memory, so the limit
// holds with many workers, many processes and after a restart.
type Budget struct {
	q     *store.Queries
	limit int32
	// askLimit is the number of questions per tenant per day.
	askLimit int
	now      func() time.Time
}

// BudgetOption customizes a Budget.
type BudgetOption func(*Budget)

// WithBudgetClock sets where the budget reads the current time. Tests use it.
func WithBudgetClock(now func() time.Time) BudgetOption {
	return func(b *Budget) { b.now = now }
}

// WithAskLimit sets how many questions each tenant may ask per day. Without it
// there are none. Questions have their own counter, so asking never stops
// documents from being processed.
func WithAskLimit(limit int) BudgetOption {
	return func(b *Budget) { b.askLimit = limit }
}

// NewBudget builds a Budget on the database pool. dailyLimit is the number of
// calls per tenant per day; 0 means none (the AI is off).
func NewBudget(pool *pgxpool.Pool, dailyLimit int, opts ...BudgetOption) (*Budget, error) {
	if dailyLimit < 0 || dailyLimit > maxDailyCallLimit {
		return nil, fmt.Errorf("analyze: the daily limit must be from 0 to %d", maxDailyCallLimit)
	}

	b := &Budget{q: store.New(pool), limit: int32(dailyLimit), now: time.Now} //nolint:gosec // G115: checked above
	for _, opt := range opts {
		opt(b)
	}
	if b.askLimit < 0 || b.askLimit > maxDailyCallLimit {
		return nil, fmt.Errorf("analyze: the daily limit of questions must be from 0 to %d", maxDailyCallLimit)
	}

	return b, nil
}

// Reservation is a place taken in the budget of a tenant, on one day. It
// remembers the day, so the tokens are counted on the day of the reservation
// even if the call ends after midnight.
type Reservation struct {
	TenantID uuid.UUID
	// Day is the UTC day, at midnight.
	Day time.Time
}

// Reserve takes one call from the budget of the tenant, before the call is
// made. It returns ErrBudgetExceeded when the limit of today was reached.
//
// It is counted BEFORE the call on purpose. If it were counted after, many
// workers could all see "there is room" and all call the provider, and the limit
// would be passed. The database does the check and the count in one statement
// (ReserveLLMCall), so exactly "limit" workers win.
//
// It runs on its own, not inside the caller's transaction: the reservation must
// be saved even if the work that follows fails and rolls back.
func (b *Budget) Reserve(ctx context.Context, tenantID uuid.UUID) (Reservation, error) {
	r := Reservation{TenantID: tenantID, Day: utcDay(b.now())}

	n, err := b.q.ReserveLLMCall(ctx, store.ReserveLLMCallParams{
		TenantID:  r.TenantID,
		Day:       r.Day,
		CallLimit: b.limit,
	})
	if err != nil {
		return Reservation{}, fmt.Errorf("analyze: reserve a call: %w", err)
	}
	if n == 0 {
		return Reservation{}, ErrBudgetExceeded
	}

	return r, nil
}

// Record adds the tokens that the provider reported to the day of the
// reservation. Call it after a call that reached the provider.
func (b *Budget) Record(ctx context.Context, r Reservation, usage Usage) error {
	if r.TenantID == uuid.Nil {
		return errors.New("analyze: record: the reservation is empty")
	}

	n, err := b.q.AddLLMTokens(ctx, store.AddLLMTokensParams{
		TenantID:     r.TenantID,
		Day:          r.Day,
		InputTokens:  max(usage.InputTokens, 0),
		OutputTokens: max(usage.OutputTokens, 0),
	})
	if err != nil {
		return fmt.Errorf("analyze: record the tokens: %w", err)
	}
	if n == 0 {
		return errors.New("analyze: record: there is no reservation for that tenant and day")
	}

	return nil
}

// Release gives a place back. Use it when the call never reached the provider
// (it was down, or refused our key): that call cost nothing, and without this a
// provider outage would use up the whole day of a tenant in a few retries.
// Do not release a call that reached the provider: it cost money.
func (b *Budget) Release(ctx context.Context, r Reservation) error {
	if r.TenantID == uuid.Nil {
		return errors.New("analyze: release: the reservation is empty")
	}

	if _, err := b.q.ReleaseLLMCall(ctx, store.ReleaseLLMCallParams{TenantID: r.TenantID, Day: r.Day}); err != nil {
		return fmt.Errorf("analyze: release a call: %w", err)
	}

	return nil
}

// utcDay is the UTC day of t, at midnight. The budget counts in UTC, so it does
// not depend on the time zone of the server.
func utcDay(t time.Time) time.Time {
	y, m, d := t.UTC().Date()

	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Enabled tells if the AI may be used at all (a daily limit of 0 turns it off).
func (b *Budget) Enabled() bool { return b.limit > 0 }

// RecordEmbedding counts the tokens of an embedding call, today. Embeddings have
// no limit of calls of their own, so there is no reservation.
func (b *Budget) RecordEmbedding(ctx context.Context, tenantID uuid.UUID, usage Usage) error {
	if tenantID == uuid.Nil {
		return errors.New("analyze: record the embedding: the tenant is empty")
	}

	err := b.q.AddEmbeddingTokens(ctx, store.AddEmbeddingTokensParams{
		TenantID: tenantID,
		Day:      utcDay(b.now()),
		Tokens:   max(usage.InputTokens, 0),
	})
	if err != nil {
		return fmt.Errorf("analyze: record the embedding tokens: %w", err)
	}

	return nil
}

// ReserveAsk is like Reserve, for one question. A daily limit of 0 for the calls
// turns the whole AI off, so it refuses questions too.
func (b *Budget) ReserveAsk(ctx context.Context, tenantID uuid.UUID) (Reservation, error) {
	if !b.Enabled() {
		return Reservation{}, ErrBudgetExceeded
	}

	r := Reservation{TenantID: tenantID, Day: utcDay(b.now())}

	n, err := b.q.ReserveAskCall(ctx, store.ReserveAskCallParams{
		TenantID:  r.TenantID,
		Day:       r.Day,
		CallLimit: int32(b.askLimit), //nolint:gosec // G115: checked in NewBudget
	})
	if err != nil {
		return Reservation{}, fmt.Errorf("analyze: reserve a question: %w", err)
	}
	if n == 0 {
		return Reservation{}, ErrBudgetExceeded
	}

	return r, nil
}

// ReleaseAsk is like Release, for a question.
func (b *Budget) ReleaseAsk(ctx context.Context, r Reservation) error {
	if r.TenantID == uuid.Nil {
		return errors.New("analyze: release a question: the reservation is empty")
	}

	if _, err := b.q.ReleaseAskCall(ctx, store.ReleaseAskCallParams{TenantID: r.TenantID, Day: r.Day}); err != nil {
		return fmt.Errorf("analyze: release a question: %w", err)
	}

	return nil
}
