package platform_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/platform"
)

func TestSecurityHeaders(t *testing.T) {
	handler := platform.SecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusTeapot {
		t.Fatalf("the wrapped handler must still answer, got %d", rec.Code)
	}

	want := map[string]string{
		"X-Content-Type-Options":    "nosniff",
		"Strict-Transport-Security": "max-age=31536000",
		"Content-Security-Policy":   "default-src 'none'; frame-ancestors 'none'",
	}
	for name, value := range want {
		if got := rec.Header().Get(name); got != value {
			t.Errorf("%s: expected %q, got %q", name, value, got)
		}
	}
}
