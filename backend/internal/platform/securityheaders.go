package platform

import "net/http"

// securityHeaders are sent with every answer of the API.
var securityHeaders = map[string]string{
	// The browser must use the Content-Type we send, never guess another.
	"X-Content-Type-Options": "nosniff",
	// HTTPS only, for one year. Browsers ignore it over plain HTTP (local
	// development), so it needs no setting.
	"Strict-Transport-Security": "max-age=31536000",
	// The API answers JSON, never a page: nothing may be loaded from an answer,
	// and no site may put one in a frame.
	"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
}

// SecurityHeaders adds the security headers to every response. It must be
// outside the other middlewares, so that their errors have them too.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Before next: headers cannot change after the response starts.
		for name, value := range securityHeaders {
			w.Header().Set(name, value)
		}

		next.ServeHTTP(w, r)
	})
}
