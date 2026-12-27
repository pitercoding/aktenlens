package platform_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pitercoding/aktenlens/backend/internal/platform"
)

func TestCommonErrorAnswers(t *testing.T) {
	cases := []struct {
		name   string
		write  func(w http.ResponseWriter)
		status int
		detail string
	}{
		{"unauthorized", platform.WriteUnauthorized, http.StatusUnauthorized, "authentication required"},
		{"internal error", platform.WriteInternalError, http.StatusInternalServerError, "an unexpected error occurred"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()

			tc.write(rec)

			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.detail) {
				t.Fatalf("got %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestWriteTooManyRequests(t *testing.T) {
	// Retry-After is in whole seconds: rounded up, and never 0.
	for wait, want := range map[time.Duration]string{
		0:                       "1",
		200 * time.Millisecond:  "1",
		time.Minute:             "60",
		1500 * time.Millisecond: "2",
	} {
		rec := httptest.NewRecorder()

		platform.WriteTooManyRequests(rec, wait, "slow down")

		if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "slow down") {
			t.Fatalf("got %d %s", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Retry-After"); got != want {
			t.Errorf("Retry-After for %v = %q, want %q", wait, got, want)
		}
	}
}
