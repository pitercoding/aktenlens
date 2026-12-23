package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
)

// The question route is wired into the real API, behind login and CSRF.
func TestNewHandlerAsk(t *testing.T) {
	h, err := newHandler(config{
		SecureCookies: true,
		LLM:           analyze.Config{Provider: analyze.ProviderFake, DailyCallLimit: 5, DailyAskLimit: 5},
	}, testdb.NewPool(t), storage.NewMemory(), "test")
	if err != nil {
		t.Fatalf("assemble the API: %v", err)
	}
	token := registerAndLogin(t, h)

	post := func(token, site string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/ask", strings.NewReader(`{"question":"anything?"}`))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Cookie", "aktenlens_session="+token)
		}
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
			req.Header.Set("Origin", "https://evil.example")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		return rec
	}

	requireStatus(t, post(token, ""), http.StatusOK)
	requireStatus(t, post("", ""), http.StatusUnauthorized)
	requireStatus(t, post(token, "cross-site"), http.StatusForbidden)
}
