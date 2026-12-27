package auth_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/auth"
)

// Behind RequireAuth this cannot happen, so a handler that was wired without it
// must refuse the request.
func TestCallerWithoutRequireAuth(t *testing.T) {
	rec := httptest.NewRecorder()

	_, ok := auth.Caller(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if ok || rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected a refusal with 401, got ok=%v status=%d", ok, rec.Code)
	}
}
