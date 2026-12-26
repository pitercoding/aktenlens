package ask

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/pitercoding/aktenlens/backend/internal/auth"
	"github.com/pitercoding/aktenlens/backend/internal/platform"
)

// RequestsPerMinute is how many questions one user may send in a minute. The
// daily limit protects the bill; this one stops a loop from using it up at once.
const RequestsPerMinute = 10

const (
	// askTimeout is how long a question may take: two calls to the AI. The
	// server-wide limit (30 s to answer) is too short for that.
	askTimeout = 50 * time.Second
	// writeTimeout leaves time to send the answer after askTimeout.
	writeTimeout = askTimeout + 10*time.Second
)

// asker is the part of Service the handler needs.
type asker interface {
	Ask(ctx context.Context, in Input) (Result, error)
}

// authenticator is what RequireAuth needs. *auth.Service satisfies it.
type authenticator interface {
	Authenticate(ctx context.Context, token string) (auth.Account, error)
}

// Handler serves POST /api/v1/ask.
type Handler struct {
	authn   authenticator
	asker   asker
	limiter *platform.Limiter
}

// NewHandler builds the handler.
func NewHandler(authn authenticator, service asker) *Handler {
	return &Handler{authn: authn, asker: service, limiter: platform.NewLimiter(RequestsPerMinute, time.Minute)}
}

// RegisterRoutes attaches the route to mux. Every member may ask.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/ask", auth.RequireAuth(h.authn)(http.HandlerFunc(h.handleAsk)))
}

type askRequest struct {
	Question string `json:"question"`
}

type citationResponse struct {
	DocumentID uuid.UUID `json:"document_id"`
	Filename   string    `json:"filename"`
	Excerpt    string    `json:"excerpt"`
}

type askResponse struct {
	Answered  bool               `json:"answered"`
	Answer    string             `json:"answer"`
	Citations []citationResponse `json:"citations"`
}

func (h *Handler) handleAsk(w http.ResponseWriter, r *http.Request) {
	account, ok := auth.AccountFrom(r.Context())
	if !ok {
		// Cannot happen behind RequireAuth: fail closed.
		platform.WriteProblem(w, http.StatusUnauthorized, "authentication required")

		return
	}

	if allowed, retryAfter := h.limiter.Allow(account.UserID.String()); !allowed {
		// Whole seconds, rounded up, never 0.
		w.Header().Set("Retry-After", strconv.Itoa(int(retryAfter/time.Second)+1))
		platform.WriteProblem(w, http.StatusTooManyRequests, "too many questions, try again in a moment")

		return
	}

	var req askRequest
	if !platform.DecodeJSON(w, r, &req) {
		return
	}

	// ErrNotSupported happens with test recorders. A real server supports it.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		slog.WarnContext(r.Context(), "ask: could not extend the write deadline", "error", err)
	}
	ctx, cancel := context.WithTimeout(r.Context(), askTimeout)
	defer cancel()

	// Who and where come from the session. Never from the request.
	result, err := h.asker.Ask(ctx, Input{TenantID: account.TenantID, UserID: account.UserID, Question: req.Question})
	if err != nil {
		writeError(ctx, w, err)

		return
	}

	// make, not nil: no citation must be [] in JSON, not null.
	out := askResponse{Answered: result.Answered, Answer: result.Answer, Citations: make([]citationResponse, 0, len(result.Citations))}
	for _, c := range result.Citations {
		out.Citations = append(out.Citations, citationResponse(c))
	}

	platform.WriteJSON(w, http.StatusOK, out)
}

// writeError answers with a fixed message. The details, which never hold the
// question or the text, only go to the log.
func writeError(ctx context.Context, w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidQuestion):
		platform.WriteValidationProblem(w, map[string]string{"question": "must have from 1 to 500 characters"})

		return
	case errors.Is(err, ErrLimitReached):
		platform.WriteProblem(w, http.StatusTooManyRequests, "the daily limit of questions was reached")

		return
	}

	slog.ErrorContext(ctx, "ask: failed", "error", err)

	switch {
	case errors.Is(err, ErrUnavailable), errors.Is(ctx.Err(), context.DeadlineExceeded):
		platform.WriteProblem(w, http.StatusServiceUnavailable, "the AI is not available, try again later")
	case errors.Is(err, ErrNoAnswer):
		platform.WriteProblem(w, http.StatusBadGateway, "the AI gave no usable answer, try again")
	default:
		platform.WriteProblem(w, http.StatusInternalServerError, "an unexpected error occurred")
	}
}
