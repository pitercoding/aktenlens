package member_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/auth"
	"github.com/pitercoding/aktenlens/backend/internal/member"
)

const membersPath = "/api/v1/members"

func post(h http.Handler, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, membersPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Cookie", auth.SessionCookieName+"="+token)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	return rec
}

func memberJSON(email, role string) string {
	return fmt.Sprintf(`{"email":%q,"password":%q,"role":%q}`, email, password, role)
}

func TestAddMemberEndpoint(t *testing.T) {
	t.Run("an owner adds a member of their own tenant", func(t *testing.T) {
		w := newWorld(t)

		rec := post(w.mux, w.alice, memberJSON("erin@example.com", "member"))

		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}
		if len(body) != 4 || body["email"] != "erin@example.com" || body["role"] != "member" {
			t.Fatalf("unexpected body: %v", body)
		}
		if strings.Contains(rec.Body.String(), password) {
			t.Fatal("the password leaked into the response")
		}

		if got := rolesByEmail(t, get(w.mux, membersPath, w.alice, nil)); got["erin@example.com"] != "member" {
			t.Fatalf("tenant A does not list the new member: %v", got)
		}
		if got := rolesByEmail(t, get(w.mux, membersPath, w.bob, nil)); got["erin@example.com"] != "" {
			t.Fatalf("tenant B sees a member of tenant A: %v", got)
		}
	})

	t.Run("statuses", func(t *testing.T) {
		w := newWorld(t)

		tests := []struct {
			name, token, body string
			want              int
		}{
			{"no session", "", memberJSON("n@example.com", "member"), http.StatusUnauthorized},
			{"a member cannot add", w.carol, memberJSON("n@example.com", "member"), http.StatusForbidden},
			{"an admin cannot add an admin", w.dave, memberJSON("n@example.com", "admin"), http.StatusForbidden},
			{"nobody adds an owner", w.alice, memberJSON("n@example.com", "owner"), http.StatusUnprocessableEntity},
			{"e-mail taken", w.alice, memberJSON("bob@example.com", "member"), http.StatusConflict},
			{
				"the tenant cannot be chosen",
				w.alice,
				`{"email":"n@example.com","password":"correct-horse-battery","role":"member","tenant_id":"` + w.tenantB.String() + `"}`,
				http.StatusBadRequest,
			},
		}

		for _, tt := range tests {
			if rec := post(w.mux, tt.token, tt.body); rec.Code != tt.want {
				t.Fatalf("%s: expected %d, got %d: %s", tt.name, tt.want, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("one user cannot add without end", func(t *testing.T) {
		mux := http.NewServeMux()
		member.NewHandler(adminAuthenticator{fixed: true}, failingMembers{}, stubAdder{err: auth.ErrEmailTaken}).RegisterRoutes(mux)

		for range member.AddsPerHour {
			post(mux, "any-token", memberJSON("n@example.com", "member"))
		}
		rec := post(mux, "any-token", memberJSON("n@example.com", "member"))

		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
			t.Fatalf("expected 429 with Retry-After, got %d", rec.Code)
		}
	})

	t.Run("errors of the service", func(t *testing.T) {
		log.SetOutput(io.Discard)
		t.Cleanup(func() { log.SetOutput(os.Stderr) })

		tests := []struct {
			err  error
			want int
		}{
			{auth.ErrMemberLimit, http.StatusConflict},
			{errors.New(secretDetail), http.StatusInternalServerError},
		}

		for _, tt := range tests {
			mux := http.NewServeMux()
			member.NewHandler(adminAuthenticator{}, failingMembers{}, stubAdder{err: tt.err}).RegisterRoutes(mux)

			rec := post(mux, "any-token", memberJSON("n@example.com", "member"))

			if rec.Code != tt.want {
				t.Fatalf("%v: expected %d, got %d", tt.err, tt.want, rec.Code)
			}
			if strings.Contains(rec.Body.String(), "10.0.0.5") {
				t.Fatalf("internal error leaked: %s", rec.Body.String())
			}
		}
	})
}

// stubAdder fails in the way a test asks for.
type stubAdder struct{ err error }

func (s stubAdder) AddMember(context.Context, auth.Account, auth.AddMemberInput) (auth.Member, error) {
	return auth.Member{}, s.err
}
