package platform

import (
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
)

// Recover turns a panic of a handler into a logged 500. Without it, net/http
// drops the connection and the client gets no answer at all.
//
// The panic value is not logged, only its type: it could carry text of a
// document. The stack says where it happened.
func Recover(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := newResponseRecorder(w)

		defer func() {
			value := recover()
			if value == nil {
				return
			}

			// The standard way to abort a response on purpose: not a bug.
			if value == http.ErrAbortHandler {
				panic(value)
			}

			logger.ErrorContext(r.Context(), "a request handler panicked",
				"route", r.Pattern,
				"panic_type", fmt.Sprintf("%T", value),
				"stack", string(debug.Stack()),
			)

			// Part of the response is already sent: cut the connection, so the
			// client does not take half an answer for a whole one.
			if rec.wroteHeader {
				panic(http.ErrAbortHandler)
			}

			WriteProblem(rec, http.StatusInternalServerError, "an unexpected error occurred")
		}()

		next.ServeHTTP(rec, r)
	})
}
