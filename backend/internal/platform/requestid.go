package platform

import (
	"context"
	"net/http"

	"github.com/google/uuid"
)

// requestIDHeader tells the client which id its request got.
const requestIDHeader = "X-Request-ID"

// requestIDKey is the context key. It is an unexported type, so no other
// package can read or overwrite the value by accident.
type requestIDKey struct{}

// RequestID gives every request a new id: it is put in the context, so that the
// logger can add it to every line, and in the X-Request-ID response header.
//
// The id is always created here. A header sent by the client is ignored:
// otherwise anyone could repeat an id and mix their lines with someone else's.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := uuid.NewString()

		// Before next: headers cannot change after the response starts.
		w.Header().Set(requestIDHeader, id)

		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
	})
}

// RequestIDFrom returns the id that RequestID stored in the context, or "" when
// ctx does not come from a request (startup, the worker).
func RequestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)

	return id
}
