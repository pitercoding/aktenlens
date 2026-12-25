package auth_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pitercoding/aktenlens/backend/internal/auth"
	"github.com/pitercoding/aktenlens/backend/internal/platform"
)

// Behind the frontend every request comes from the same few addresses of the
// host. The limit must count visitors, not the proxy.
func TestRateLimitBehindTheFrontendProxy(t *testing.T) {
	secret := strings.Repeat("s", 32)

	// viaProxy is one visitor seen through the proxy, which has one address.
	viaProxy := func(sentSecret, visitor string) func(*http.Request) {
		return func(r *http.Request) {
			r.RemoteAddr = "198.51.100.1:4000"
			r.Header.Set(platform.ProxySecretHeader, sentSecret)
			r.Header.Set(platform.ClientIPHeader, visitor)
		}
	}
	newLimitedEnv := func(t *testing.T) env {
		return newEnv(t, true,
			auth.WithProxySecret(secret),
			auth.WithRateLimits(auth.RateLimits{LoginIP: platform.NewLimiter(1, time.Hour)}),
		)
	}
	body := loginJSON("alice@example.com", "wrong-password-123")

	t.Run("two visitors do not share a limit", func(t *testing.T) {
		e := newLimitedEnv(t)

		requireStatus(t, postWith(e.mux, loginPath, body, viaProxy(secret, "203.0.113.1")), http.StatusUnauthorized)
		requireStatus(t, postWith(e.mux, loginPath, body, viaProxy(secret, "203.0.113.2")), http.StatusUnauthorized)
		requireStatus(t, postWith(e.mux, loginPath, body, viaProxy(secret, "203.0.113.1")), http.StatusTooManyRequests)
	})

	t.Run("without the secret an invented address changes nothing", func(t *testing.T) {
		e := newLimitedEnv(t)
		forged := strings.Repeat("x", 32)

		requireStatus(t, postWith(e.mux, loginPath, body, viaProxy(forged, "203.0.113.1")), http.StatusUnauthorized)
		requireStatus(t, postWith(e.mux, loginPath, body, viaProxy(forged, "203.0.113.2")), http.StatusTooManyRequests)
	})
}
