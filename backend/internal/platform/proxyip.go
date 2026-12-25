package platform

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"net/netip"
)

// Headers that our frontend proxy adds (see frontend/src/proxy.ts).
const (
	ClientIPHeader    = "X-Client-Ip"
	ProxySecretHeader = "X-Proxy-Secret"
)

// ProxiedClientIP returns the visitor's address as told by our frontend proxy.
// It is used only when the request carries the shared secret: anyone can call
// the API directly and write any header, so without the secret the address
// they claim is ignored. An empty secret turns this off.
func ProxiedClientIP(r *http.Request, secret string) (string, bool) {
	if secret == "" {
		return "", false
	}

	// Comparing hashes in constant time leaks neither the content nor the
	// length of the secret through how long the answer takes.
	sent := sha256.Sum256([]byte(r.Header.Get(ProxySecretHeader)))
	want := sha256.Sum256([]byte(secret))
	if subtle.ConstantTimeCompare(sent[:], want[:]) != 1 {
		return "", false
	}

	addr, err := netip.ParseAddr(r.Header.Get(ClientIPHeader))
	if err != nil {
		return "", false
	}

	return addr.Unmap().String(), true
}
