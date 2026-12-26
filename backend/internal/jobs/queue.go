package jobs

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/store"
)

// The kinds of job. They match the CHECK in migration 00005.
const (
	KindExtractText = "extract_text"
	KindAnalyze     = "analyze"
	KindEmbed       = "embed"
)

var validKinds = []string{KindExtractText, KindAnalyze, KindEmbed}

// Kinds returns every kind of job.
func Kinds() []string { return slices.Clone(validKinds) }

// countedStatuses are the statuses that Counts reports: what is waiting, what is
// being done and what gave up.
var countedStatuses = []string{"queued", "running", "dead"}

// maxReasonLength is the size limit of jobs.last_error (migration 00005).
const maxReasonLength = 500

// defaultStaleAfter is how long a job may stay "running" before we decide its
// worker died. It is much longer than any real job (the text extraction has a
// timeout of seconds), so a slow but alive worker is not mistaken for a dead one.
const defaultStaleAfter = 10 * time.Minute

var (
	// ErrEmpty means no job is ready to run. It is the normal answer of an idle
	// queue, not a failure.
	ErrEmpty = errors.New("jobs: no job ready to run")

	// ErrNotRunning means the job is not running anymore, so it cannot be
	// completed or failed. It happens when the queue gave it to someone else
	// after this worker was thought dead.
	ErrNotRunning = errors.New("jobs: the job is not running")

	// ErrInvalidKind means the kind of job is not one we know.
	ErrInvalidKind = errors.New("jobs: unknown kind of job")

	// ErrPermanent marks an error that trying again cannot fix, such as a
	// corrupt PDF. Wrap it (fmt.Errorf("...: %w", jobs.ErrPermanent)) and pass
	// the result to Fail: the job goes straight to dead.
	ErrPermanent = errors.New("jobs: permanent failure")
)

// Key is the idempotency key of "this kind of work on this document". The same
// work always has the same key, so the table can never hold it twice.
func Key(kind string, documentID uuid.UUID) string {
	return kind + ":" + documentID.String()
}

// EnqueueInput describes the work to put in the queue.
type EnqueueInput struct {
	TenantID   uuid.UUID
	DocumentID uuid.UUID
	Kind       string
}

// Enqueue puts a job in the queue, with the trace of ctx. It reports false (and no error) when the
// same work was already queued: asking twice is safe.
//
// It takes a *store.Queries, not the pool, so the caller chooses where it runs.
// With q.WithTx(tx) the job is created inside the caller's transaction: if the
// transaction is rolled back, the job disappears with it. The upload uses this
// to save the document and its job together or not at all.
func Enqueue(ctx context.Context, q *store.Queries, in EnqueueInput) (created bool, err error) {
	if !slices.Contains(validKinds, in.Kind) {
		return false, ErrInvalidKind
	}

	_, err = q.EnqueueJob(ctx, store.EnqueueJobParams{
		TenantID:       in.TenantID,
		DocumentID:     in.DocumentID,
		Kind:           in.Kind,
		IdempotencyKey: Key(in.Kind, in.DocumentID),
		Traceparent:    traceParent(ctx),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// The key already existed, so nothing was inserted.
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("jobs: enqueue: %w", err)
	}

	return true, nil
}

// Requeue starts a finished job over (succeeded or dead), now with the trace of
// ctx. It reports false when there is no such job to restart: it does not exist,
// or it is queued or running. Like Enqueue, it runs where the caller chooses.
func Requeue(ctx context.Context, q *store.Queries, in EnqueueInput) (restarted bool, err error) {
	if !slices.Contains(validKinds, in.Kind) {
		return false, ErrInvalidKind
	}

	n, err := q.RequeueJob(ctx, store.RequeueJobParams{
		TenantID:    in.TenantID,
		DocumentID:  in.DocumentID,
		Kind:        in.Kind,
		Traceparent: traceParent(ctx),
	})
	if err != nil {
		return false, fmt.Errorf("jobs: requeue: %w", err)
	}

	return n > 0, nil
}

// Job is a job that a worker has taken. It is everything the worker needs to
// do the work and to report the result.
type Job struct {
	ID         uuid.UUID
	TenantID   uuid.UUID
	DocumentID uuid.UUID
	Kind       string

	// Attempt is the number of this attempt, starting at 1. MaxAttempts is the
	// limit: failing on the last attempt kills the job.
	Attempt     int
	MaxAttempts int

	// TraceParent is the trace of whoever queued the job, or "".
	TraceParent string
}

// Queue is the worker's side of the queue: take a job, then complete it or
// fail it.
type Queue struct {
	q          *store.Queries
	now        func() time.Time
	rnd        func() float64
	staleAfter time.Duration
}

// Option customizes a Queue.
type Option func(*Queue)

// WithClock sets where the queue reads the current time. Tests use it.
func WithClock(now func() time.Time) Option {
	return func(q *Queue) { q.now = now }
}

// WithRandom sets the source of the jitter number (0 to 1) used by Backoff.
// Tests use it to get exact times.
func WithRandom(rnd func() float64) Option {
	return func(q *Queue) { q.rnd = rnd }
}

// WithStaleAfter sets how long a job may stay running before ReapStale takes
// it back.
func WithStaleAfter(d time.Duration) Option {
	return func(q *Queue) { q.staleAfter = d }
}

// NewQueue builds a Queue on the database pool.
func NewQueue(pool *pgxpool.Pool, opts ...Option) *Queue {
	q := &Queue{
		q:          store.New(pool),
		now:        time.Now,
		rnd:        rand.Float64, //nolint:gosec // G404: only spreads the retries in time, it is not a secret
		staleAfter: defaultStaleAfter,
	}
	for _, opt := range opts {
		opt(q)
	}

	return q
}

// Claim takes the next job that is ready to run and marks it as running. It
// returns ErrEmpty when there is none.
//
// It is safe to call from many workers at once: the database gives each job
// to exactly one of them (see ClaimJob in db/queries/jobs.sql).
func (q *Queue) Claim(ctx context.Context) (Job, error) {
	row, err := q.q.ClaimJob(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrEmpty
	}
	if err != nil {
		return Job{}, fmt.Errorf("jobs: claim: %w", err)
	}

	var parent string
	if row.Traceparent != nil {
		parent = *row.Traceparent
	}

	return Job{
		TraceParent: parent,
		ID:          row.ID,
		TenantID:    row.TenantID,
		DocumentID:  row.DocumentID,
		Kind:        row.Kind,
		Attempt:     int(row.Attempts),
		MaxAttempts: int(row.MaxAttempts),
	}, nil
}

// Complete marks the job as done.
func (q *Queue) Complete(ctx context.Context, job Job) error {
	n, err := q.q.CompleteJob(ctx, store.CompleteJobParams{TenantID: job.TenantID, ID: job.ID})
	if err != nil {
		return fmt.Errorf("jobs: complete: %w", err)
	}
	if n == 0 {
		return ErrNotRunning
	}

	return nil
}

// Fail reports that an attempt failed. What happens next:
//
//   - IsFinal is true (the error wraps ErrPermanent, or this was the last
//     attempt): the job is dead and never runs again;
//   - otherwise: the job goes back to the queue and runs again after the
//     backoff.
//
// cause is saved as the reason, cut to 500 characters. It must not contain
// the content of a document: the table is for diagnosis, not for data.
func (q *Queue) Fail(ctx context.Context, job Job, cause error) error {
	reason := cleanReason(cause)

	var (
		n   int64
		err error
	)

	if IsFinal(job, cause) {
		n, err = q.q.KillJob(ctx, store.KillJobParams{
			TenantID:  job.TenantID,
			ID:        job.ID,
			LastError: reason,
		})
	} else {
		n, err = q.q.RetryJob(ctx, store.RetryJobParams{
			TenantID:  job.TenantID,
			ID:        job.ID,
			RunAfter:  q.now().Add(Backoff(job.Attempt, q.rnd())),
			LastError: reason,
		})
	}
	if err != nil {
		return fmt.Errorf("jobs: fail: %w", err)
	}
	if n == 0 {
		return ErrNotRunning
	}

	return nil
}

// IsFinal says if a failure kills the job: the error is permanent, or this was
// the last attempt. Fail uses this rule, and the worker uses it too, to mark the
// document as failed at the right moment (a failure that will be retried must
// not mark it).
func IsFinal(job Job, cause error) bool {
	return errors.Is(cause, ErrPermanent) || job.Attempt >= job.MaxAttempts
}

// ReapStale takes back the jobs that have been "running" for too long, because
// their worker died. Each goes back to the queue, or to dead if it has no
// attempts left. It returns how many jobs it changed.
func (q *Queue) ReapStale(ctx context.Context) (int64, error) {
	n, err := q.q.ReapStaleJobs(ctx, q.now().Add(-q.staleAfter))
	if err != nil {
		return 0, fmt.Errorf("jobs: reap stale jobs: %w", err)
	}

	return n, nil
}

// Count is how many jobs of a kind are in a status.
type Count struct {
	Kind   string
	Status string
	Total  int64
}

// Counts returns the size of the queue, of every tenant together. Every pair of
// kind and status is there, with zero when no job is in it.
func (q *Queue) Counts(ctx context.Context) ([]Count, error) {
	rows, err := q.q.CountJobsByStatus(ctx)
	if err != nil {
		return nil, fmt.Errorf("jobs: count: %w", err)
	}

	totals := make(map[[2]string]int64, len(rows))
	for _, row := range rows {
		totals[[2]string{row.Kind, row.Status}] = row.Total
	}

	counts := make([]Count, 0, len(validKinds)*len(countedStatuses))
	for _, kind := range validKinds {
		for _, status := range countedStatuses {
			counts = append(counts, Count{Kind: kind, Status: status, Total: totals[[2]string{kind, status}]})
		}
	}

	return counts, nil
}

// cleanReason turns an error into text that the table accepts: valid UTF-8,
// no NUL byte (PostgreSQL text cannot hold it) and at most 500 characters.
// An error from a tool or a library is outside input: it must never make the
// failure report itself fail.
func cleanReason(cause error) string {
	if cause == nil {
		return "unknown error"
	}

	text := strings.ToValidUTF8(cause.Error(), "?")
	text = strings.ReplaceAll(text, "\x00", "")

	if runes := []rune(text); len(runes) > maxReasonLength {
		text = string(runes[:maxReasonLength])
	}
	if text == "" {
		return "unknown error"
	}

	return text
}
