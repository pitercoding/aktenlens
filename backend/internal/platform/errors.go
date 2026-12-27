package platform

import (
	"math"
	"net/http"
	"strconv"
	"time"
)

// The error answers that more than one feature gives. Logging the cause stays
// with the caller, which knows what it was doing.

// WriteUnauthorized answers 401: there is no valid session.
func WriteUnauthorized(w http.ResponseWriter) {
	WriteProblem(w, http.StatusUnauthorized, "authentication required")
}

// WriteInternalError answers 500 and tells the client nothing about the cause.
func WriteInternalError(w http.ResponseWriter) {
	WriteProblem(w, http.StatusInternalServerError, "an unexpected error occurred")
}

// WriteTooManyRequests answers 429 with a Retry-After header. The header is in
// whole seconds, rounded up, and never 0.
func WriteTooManyRequests(w http.ResponseWriter, retryAfter time.Duration, detail string) {
	seconds := max(int(math.Ceil(retryAfter.Seconds())), 1)
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	WriteProblem(w, http.StatusTooManyRequests, detail)
}
