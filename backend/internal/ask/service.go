// Package ask answers a question about the documents of a tenant: it finds the
// pieces of text closest to the question and lets the AI answer from them only
// (retrieval augmented generation).
//
// The tenant always comes from the session. The question and the text of the
// documents are untrusted, and neither is ever written to a log or to the audit
// log.
package ask

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/attribute"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/tracing"
)

// ActionAsked is the audit log action of a question that reached the AI.
const ActionAsked = "question.asked"

// bookkeepingTimeout is how long counting may take after a call, even when the
// client already gave up.
const bookkeepingTimeout = 5 * time.Second

// What can go wrong. The handler turns each into an HTTP answer.
var (
	ErrInvalidQuestion = errors.New("ask: the question is not valid")
	// ErrLimitReached means no more questions today (or the AI is off).
	ErrLimitReached = errors.New("ask: the daily limit of questions was reached")
	// ErrUnavailable means the AI cannot be used now.
	ErrUnavailable = errors.New("ask: the AI is not available")
	// ErrNoAnswer means the AI gave something we cannot use.
	ErrNoAnswer = errors.New("ask: the AI gave no usable answer")
)

// Input is one question. TenantID and UserID come from the session.
type Input struct {
	TenantID uuid.UUID
	UserID   uuid.UUID
	Question string
}

// Citation is a piece of a document that the answer comes from. It is built from
// our own rows, never from what the model wrote.
type Citation struct {
	DocumentID uuid.UUID
	Filename   string
	Excerpt    string
}

// Result is the answer. When Answered is false, the documents do not say, and
// there is no text and no citation.
type Result struct {
	Answered  bool
	Answer    string
	Citations []Citation
}

// Service answers questions.
type Service struct {
	pool     *pgxpool.Pool
	embedder analyze.Embedder
	answerer analyze.Answerer
	budget   *analyze.Budget
}

// NewService builds a Service.
func NewService(pool *pgxpool.Pool, embedder analyze.Embedder, answerer analyze.Answerer, budget *analyze.Budget) *Service {
	return &Service{pool: pool, embedder: embedder, answerer: answerer, budget: budget}
}

// Ask answers one question from the documents of the tenant.
func (s *Service) Ask(ctx context.Context, in Input) (Result, error) {
	question, err := cleanQuestion(in.Question)
	if err != nil {
		return Result{}, err
	}

	q := store.New(s.pool)

	// Before any money is spent: is there anything to search?
	found, err := q.HasSearchableChunks(ctx, store.HasSearchableChunksParams{
		TenantID: in.TenantID, Model: s.embedder.Model(),
	})
	if err != nil {
		return Result{}, fmt.Errorf("ask: look for documents: %w", err)
	}
	if !found {
		return Result{}, nil
	}

	reservation, err := s.budget.ReserveAsk(ctx, in.TenantID)
	if errors.Is(err, analyze.ErrBudgetExceeded) {
		return Result{}, ErrLimitReached
	}
	if err != nil {
		return Result{}, fmt.Errorf("ask: reserve a question: %w", err)
	}

	spanCtx, span := tracing.Start(ctx, "ai embed", attribute.Int("aktenlens.ai.texts", 1))
	embedded, err := s.embedder.Embed(spanCtx, []string{question})
	span.SetAttributes(tracing.ModelUsage(s.embedder.Model(), embedded.Usage.InputTokens, embedded.Usage.OutputTokens)...)
	tracing.End(span, err)
	if err != nil {
		return Result{}, s.providerError(ctx, reservation, err)
	}
	s.book(ctx, "count the embedding tokens", func(bg context.Context) error {
		return s.budget.RecordEmbedding(bg, in.TenantID, embedded.Usage)
	})
	if len(embedded.Vectors) != 1 {
		return Result{}, ErrNoAnswer
	}

	rows, err := q.SearchChunks(ctx, store.SearchChunksParams{
		TenantID:  in.TenantID,
		Embedding: store.VectorLiteral(embedded.Vectors[0]),
		Model:     s.embedder.Model(),
		RowLimit:  analyze.MaxExcerpts,
	})
	if err != nil {
		s.release(ctx, reservation)

		return Result{}, fmt.Errorf("ask: search: %w", err)
	}
	if len(rows) == 0 {
		// The documents were deleted a moment ago.
		s.release(ctx, reservation)

		return Result{}, nil
	}

	excerpts := make([]string, len(rows))
	for i, row := range rows {
		excerpts[i] = row.Content
	}

	spanCtx, span = tracing.Start(ctx, "ai answer")
	out, err := s.answerer.Answer(spanCtx, question, excerpts)
	span.SetAttributes(tracing.ModelUsage(out.Model, out.Usage.InputTokens, out.Usage.OutputTokens)...)
	tracing.End(span, err)
	if err != nil {
		return Result{}, s.providerError(ctx, reservation, err)
	}
	s.book(ctx, "count the answer tokens", func(bg context.Context) error {
		return s.budget.Record(bg, reservation, out.Usage)
	})
	s.book(ctx, "write the audit entry", func(bg context.Context) error {
		return q.CreateAuditEntry(bg, store.CreateAuditEntryParams{
			TenantID: in.TenantID, UserID: &in.UserID, Action: ActionAsked,
		})
	})

	if !out.Answer.Answered {
		return Result{}, nil
	}

	result := Result{Answered: true, Answer: out.Answer.Text}
	for _, n := range out.Answer.Sources {
		// ParseAnswer checks the range; an Answerer is still not trusted here.
		if n < 1 || n > len(rows) {
			return Result{}, ErrNoAnswer
		}
		row := rows[n-1]
		result.Citations = append(result.Citations, Citation{
			DocumentID: row.DocumentID, Filename: row.Filename, Excerpt: row.Content,
		})
	}

	return result, nil
}

// cleanQuestion checks the question, which is outside input.
func cleanQuestion(question string) (string, error) {
	question = strings.TrimSpace(question)

	switch {
	case !utf8.ValidString(question),
		question == "",
		utf8.RuneCountInString(question) > analyze.MaxQuestionChars,
		strings.ContainsFunc(question, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }):
		return "", ErrInvalidQuestion
	}

	return question, nil
}

// providerError decides what a failed call means for the caller and for the
// budget.
func (s *Service) providerError(ctx context.Context, reservation analyze.Reservation, err error) error {
	switch {
	case ctx.Err() != nil:
		// We do not know how far the call went: the question stays counted.
		return fmt.Errorf("ask: %w", err)

	case errors.Is(err, analyze.ErrUnavailable), errors.Is(err, analyze.ErrConfig):
		// The call cost nothing: the question goes back.
		s.release(ctx, reservation)

		return fmt.Errorf("%w: %w", ErrUnavailable, err)

	case errors.Is(err, analyze.ErrInvalidResult), errors.Is(err, analyze.ErrRejected):
		return fmt.Errorf("%w: %w", ErrNoAnswer, err)

	default:
		return fmt.Errorf("ask: %w", err)
	}
}

func (s *Service) release(ctx context.Context, reservation analyze.Reservation) {
	s.book(ctx, "give a question back to the budget", func(bg context.Context) error {
		return s.budget.ReleaseAsk(bg, reservation)
	})
}

// book does bookkeeping that must happen even if the client gave up. A failure
// is only logged: the answer is more useful to the user than an error.
func (s *Service) book(ctx context.Context, what string, do func(context.Context) error) {
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
	defer cancel()

	if err := do(bg); err != nil {
		slog.WarnContext(ctx, "could not "+what, "error", err)
	}
}
