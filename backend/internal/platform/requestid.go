package platform

import (
	"context"
	"net/http"

	"github.com/google/uuid"
)

// requestIDHeader tells the client which id its request got.
const requestIDHeader = "X-Request-ID"

// requestInfo is what the logger knows about one request. The context holds a
// pointer to it: values added to a context only travel inwards, but filling in
// this struct (SetIdentity) is also seen by the middlewares outside.
type requestInfo struct {
	id       string
	tenantID string
	userID   string
}

// requestInfoKey is the context key. It is an unexported type, so no other
// package can read or overwrite the value by accident.
type requestInfoKey struct{}

func requestInfoFrom(ctx context.Context) *requestInfo {
	info, _ := ctx.Value(requestInfoKey{}).(*requestInfo)

	return info
}

// RequestID gives every request a new id: it is put in the context, so that the
// logger can add it to every line, and in the X-Request-ID response header.
//
// The id is always created here. A header sent by the client is ignored:
// otherwise anyone could repeat an id and mix their lines with someone else's.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := &requestInfo{id: uuid.NewString()}

		// Before next: headers cannot change after the response starts.
		w.Header().Set(requestIDHeader, info.id)

		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestInfoKey{}, info)))
	})
}

// RequestIDFrom returns the id that RequestID stored in the context, or "" when
// ctx does not come from a request (startup, the worker).
func RequestIDFrom(ctx context.Context) string {
	if info := requestInfoFrom(ctx); info != nil {
		return info.id
	}

	return ""
}

// SetIdentity records who is making the request, so that the following log
// lines say it. It takes ids only, never the e-mail. It must be called before
// the handler starts other goroutines. Outside a request it does nothing.
func SetIdentity(ctx context.Context, tenantID, userID string) {
	if info := requestInfoFrom(ctx); info != nil {
		info.tenantID, info.userID = tenantID, userID
	}
}

// IdentityFrom returns what SetIdentity recorded, or two empty strings.
func IdentityFrom(ctx context.Context) (tenantID, userID string) {
	if info := requestInfoFrom(ctx); info != nil {
		return info.tenantID, info.userID
	}

	return "", ""
}
