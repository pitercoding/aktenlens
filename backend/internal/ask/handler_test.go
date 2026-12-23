package ask_test

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
	"github.com/pitercoding/aktenlens/backend/internal/ask"
	"github.com/pitercoding/aktenlens/backend/internal/auth"
)

// serve builds the real route on top of the world, signed in as a new user
// whose tenant is the world's "alice".
func (w *world) serve(t *testing.T) func(body, token string) *httptest.ResponseRecorder {
	t.Helper()

	mux := http.NewServeMux()
	ask.NewHandler(fakeAuth{w}, w.svc).RegisterRoutes(mux)

	return func(body, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/ask", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Cookie", auth.SessionCookieName+"="+token)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		return rec
	}
}

// fakeAuth signs in any token as alice.
type fakeAuth struct{ w *world }

func (f fakeAuth) Authenticate(context.Context, string) (auth.Account, error) {
	return auth.Account{UserID: f.w.alice.userID, TenantID: f.w.alice.tenantID}, nil
}

func requireStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()

	if rec.Code != want {
		t.Fatalf("expected %d, got %d: %s", want, rec.Code, rec.Body.String())
	}
}

func TestAskEndpoint(t *testing.T) {
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	t.Run("answers with citations", func(t *testing.T) {
		w := newWorld(t, 20, 20)
		doc := w.document(t, w.alice, "contract.pdf", "The notice period is 90 days.")

		rec := w.serve(t)(`{"question":"notice period?"}`, "token")

		requireStatus(t, rec, http.StatusOK)
		var got struct {
			Answered  bool   `json:"answered"`
			Answer    string `json:"answer"`
			Citations []struct {
				DocumentID string `json:"document_id"`
				Filename   string `json:"filename"`
				Excerpt    string `json:"excerpt"`
			} `json:"citations"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if !got.Answered || len(got.Citations) != 1 || got.Citations[0].DocumentID != doc.String() ||
			got.Citations[0].Filename != "contract.pdf" || got.Citations[0].Excerpt == "" {
			t.Fatalf("unexpected body: %s", rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("expected no-store")
		}
	})

	t.Run("no answer is an empty list, not null", func(t *testing.T) {
		w := newWorld(t, 20, 20)

		rec := w.serve(t)(`{"question":"anything?"}`, "token")

		requireStatus(t, rec, http.StatusOK)
		if body := rec.Body.String(); !strings.Contains(body, `"answered":false`) || !strings.Contains(body, `"citations":[]`) {
			t.Fatalf("unexpected body: %s", body)
		}
	})

	t.Run("needs a session", func(t *testing.T) {
		w := newWorld(t, 20, 20)

		requireStatus(t, w.serve(t)(`{"question":"q?"}`, ""), http.StatusUnauthorized)
	})

	t.Run("checks the body", func(t *testing.T) {
		w := newWorld(t, 20, 20)
		post := w.serve(t)

		requireStatus(t, post(`{"question":""}`, "token"), http.StatusUnprocessableEntity)
		requireStatus(t, post(`{}`, "token"), http.StatusUnprocessableEntity)
		// The tenant cannot be chosen by the client.
		requireStatus(t, post(`{"question":"q","tenant_id":"x"}`, "token"), http.StatusBadRequest)
		requireStatus(t, post(`not json`, "token"), http.StatusBadRequest)
	})

	t.Run("maps the errors and leaks nothing", func(t *testing.T) {
		cases := []struct {
			name   string
			err    error
			status int
		}{
			{"provider down", analyze.ErrUnavailable, http.StatusServiceUnavailable},
			{"useless answer", analyze.ErrInvalidResult, http.StatusBadGateway},
			{"unexpected", context.DeadlineExceeded, http.StatusInternalServerError},
		}
		for _, tc := range cases {
			w := newWorld(t, 20, 20)
			w.document(t, w.alice, "a.pdf", "text")
			w.answerer.Err = tc.err

			rec := w.serve(t)(`{"question":"q?"}`, "token")

			requireStatus(t, rec, tc.status)
			if strings.Contains(rec.Body.String(), "analyze:") {
				t.Fatalf("%s: internal message leaked: %s", tc.name, rec.Body.String())
			}
		}
	})

	t.Run("the daily limit answers 429", func(t *testing.T) {
		w := newWorld(t, 20, 0)
		w.document(t, w.alice, "a.pdf", "text")

		requireStatus(t, w.serve(t)(`{"question":"q?"}`, "token"), http.StatusTooManyRequests)
	})

	t.Run("limits how fast one user may ask", func(t *testing.T) {
		w := newWorld(t, 20, 100)
		post := w.serve(t)

		for range ask.RequestsPerMinute {
			requireStatus(t, post(`{"question":"q?"}`, "token"), http.StatusOK)
		}
		rec := post(`{"question":"q?"}`, "token")

		requireStatus(t, rec, http.StatusTooManyRequests)
		if rec.Header().Get("Retry-After") == "" {
			t.Fatal("expected Retry-After")
		}
	})
}
