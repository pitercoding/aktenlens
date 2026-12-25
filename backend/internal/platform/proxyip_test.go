package platform_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/platform"
)

func TestProxiedClientIP(t *testing.T) {
	secret := strings.Repeat("s", 32)

	cases := []struct {
		name       string
		configured string
		sent       string
		ip         string
		want       string // "" means "not trusted"
	}{
		{"the right secret", secret, secret, "203.0.113.7", "203.0.113.7"},
		{"IPv6", secret, secret, "2001:db8::1", "2001:db8::1"},
		{"IPv4 written as IPv6", secret, secret, "::ffff:203.0.113.7", "203.0.113.7"},
		{"wrong secret", secret, strings.Repeat("x", 32), "203.0.113.7", ""},
		{"no secret sent", secret, "", "203.0.113.7", ""},
		// An API with no secret must not accept an empty one as a match.
		{"no secret configured", "", "", "203.0.113.7", ""},
		{"not an address", secret, secret, "attacker", ""},
		{"no address", secret, secret, "", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			req.Header.Set(platform.ProxySecretHeader, tc.sent)
			req.Header.Set(platform.ClientIPHeader, tc.ip)

			got, ok := platform.ProxiedClientIP(req, tc.configured)

			if got != tc.want || ok != (tc.want != "") {
				t.Fatalf("expected %q, got %q (ok=%v)", tc.want, got, ok)
			}
		})
	}
}
