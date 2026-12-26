// Package member exposes the members of the caller's tenant over HTTP.
//
// It lives apart from package tenant on purpose: auth already imports tenant
// (for Role), so tenant cannot import auth without an import cycle. Feature
// packages like this one sit on top of auth and use its middleware.
package member

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/pitercoding/aktenlens/backend/internal/auth"
	"github.com/pitercoding/aktenlens/backend/internal/platform"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/tenant"
)

// authenticator is what RequireAuth needs. *auth.Service satisfies it.
type authenticator interface {
	Authenticate(ctx context.Context, token string) (auth.Account, error)
}

// memberLister is the query this package uses. *store.Queries satisfies it.
type memberLister interface {
	ListMembersByTenant(ctx context.Context, arg store.ListMembersByTenantParams) ([]store.ListMembersByTenantRow, error)
}

// Page sizes of the list.
const (
	DefaultPageSize = 10
	MaxPageSize     = 100
)

// memberAdder is the use case behind POST. *auth.Service satisfies it.
type memberAdder interface {
	AddMember(ctx context.Context, actor auth.Account, in auth.AddMemberInput) (auth.Member, error)
}

// AddsPerHour is how many members one user may try to add in an hour. Each try
// costs a password hash and can reveal that an e-mail has an account.
const AddsPerHour = 20

// Handler serves the member endpoints.
type Handler struct {
	authn   authenticator
	members memberLister
	adder   memberAdder
	limiter *platform.Limiter
}

// NewHandler builds the handler.
func NewHandler(authn authenticator, members memberLister, adder memberAdder) *Handler {
	return &Handler{
		authn:   authn,
		members: members,
		adder:   adder,
		limiter: platform.NewLimiter(AddsPerHour, time.Hour),
	}
}

// RegisterRoutes attaches the member routes to mux. Every route needs a
// session (401 otherwise) and at least the admin role (403 otherwise).
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	adminOnly := func(next http.HandlerFunc) http.Handler {
		return auth.RequireAuth(h.authn)(auth.RequireRole(tenant.RoleAdmin)(next))
	}

	mux.Handle("GET /api/v1/members", adminOnly(h.list))
	mux.Handle("POST /api/v1/members", adminOnly(h.add))
}

type memberResponse struct {
	UserID   uuid.UUID   `json:"user_id"`
	Email    string      `json:"email"`
	Role     tenant.Role `json:"role"`
	JoinedAt time.Time   `json:"joined_at"`
}

// listResponse is one page. NextCursor is null on the last one.
type listResponse struct {
	Members    []memberResponse `json:"members"`
	NextCursor *string          `json:"next_cursor"`
}

// parsePage reads ?limit= and ?cursor=. It returns the query parameters (still
// without the tenant) and the page size, or one message per bad parameter.
func parsePage(values url.Values) (store.ListMembersByTenantParams, int, map[string]string) {
	var params store.ListMembersByTenantParams

	limit := DefaultPageSize
	problems := make(map[string]string)

	if raw := values.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > MaxPageSize {
			problems["limit"] = fmt.Sprintf("must be a whole number from 1 to %d", MaxPageSize)
		} else {
			limit = n
		}
	}

	if raw := values.Get("cursor"); raw != "" {
		cursor, err := platform.ParseCursor(raw)
		if err != nil {
			problems["cursor"] = "is not a valid cursor"
		} else {
			params.AfterCreatedAt = &cursor.CreatedAt
			params.AfterID = &cursor.ID
		}
	}

	// One row more than asked tells whether there is a next page.
	params.RowLimit = int32(limit) + 1 //nolint:gosec // G115: limit is at most MaxPageSize.

	return params, limit, problems
}

// list answers with one page of the members of the caller's own tenant.
//
// The tenant ID comes from the authenticated account, which RequireAuth
// loaded from the database. This handler never reads a tenant from the URL,
// the query string, a header or the body, so a client cannot ask for another
// tenant's data.
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	account, ok := auth.AccountFrom(r.Context())
	if !ok {
		// Cannot happen behind RequireAuth: fail closed.
		platform.WriteProblem(w, http.StatusUnauthorized, "authentication required")

		return
	}

	params, limit, problems := parsePage(r.URL.Query())
	if len(problems) > 0 {
		platform.WriteValidationProblem(w, problems)

		return
	}
	params.TenantID = account.TenantID

	rows, err := h.members.ListMembersByTenant(r.Context(), params)
	if err != nil {
		writeInternalError(r.Context(), w, "list members", err)

		return
	}

	var next *string

	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		cursor := platform.Cursor{CreatedAt: last.JoinedAt, ID: last.UserID}.String()
		next = &cursor
	}

	members := make([]memberResponse, 0, len(rows))

	for _, row := range rows {
		role, ok := tenant.ParseRole(row.Role)
		if !ok {
			// The CHECK constraint makes this impossible: corrupted data.
			writeInternalError(r.Context(), w, "list members", fmt.Errorf("unknown membership role %q", row.Role))

			return
		}

		members = append(members, memberResponse{
			UserID:   row.UserID,
			Email:    row.Email,
			Role:     role,
			JoinedAt: row.JoinedAt,
		})
	}

	platform.WriteJSON(w, http.StatusOK, listResponse{Members: members, NextCursor: next})
}

type addRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

// add creates a member in the caller's own tenant. As in list, the tenant
// comes only from the session: a tenant_id in the body is rejected as an
// unknown field.
func (h *Handler) add(w http.ResponseWriter, r *http.Request) {
	account, ok := auth.AccountFrom(r.Context())
	if !ok {
		// Cannot happen behind RequireAuth: fail closed.
		platform.WriteProblem(w, http.StatusUnauthorized, "authentication required")

		return
	}

	if allowed, retryAfter := h.limiter.Allow(account.UserID.String()); !allowed {
		// Whole seconds, rounded up, never 0.
		w.Header().Set("Retry-After", strconv.Itoa(int(retryAfter/time.Second)+1))
		platform.WriteProblem(w, http.StatusTooManyRequests, "too many attempts, try again later")

		return
	}

	var req addRequest
	if !platform.DecodeJSON(w, r, &req) {
		return
	}

	added, err := h.adder.AddMember(r.Context(), account, auth.AddMemberInput(req))

	var validationErr *auth.ValidationError

	switch {
	case errors.As(err, &validationErr):
		platform.WriteValidationProblem(w, validationErr.Fields)

	case errors.Is(err, auth.ErrRoleNotAllowed):
		platform.WriteProblem(w, http.StatusForbidden, "you do not have permission to do this")

	case errors.Is(err, auth.ErrEmailTaken):
		platform.WriteProblem(w, http.StatusConflict, "an account with this e-mail already exists")

	case errors.Is(err, auth.ErrMemberLimit):
		platform.WriteProblem(w, http.StatusConflict,
			fmt.Sprintf("a company can have at most %d members", auth.MaxMembers))

	case err != nil:
		writeInternalError(r.Context(), w, "add member", err)

	default:
		platform.WriteJSON(w, http.StatusCreated, memberResponse(added))
	}
}

// writeInternalError logs the real error and tells the client nothing about it.
// auth has the same helper; when a third package needs it, it moves to platform.
func writeInternalError(ctx context.Context, w http.ResponseWriter, action string, err error) {
	slog.ErrorContext(ctx, "member: request failed", "action", action, "error", err)

	platform.WriteProblem(w, http.StatusInternalServerError, "an unexpected error occurred")
}
