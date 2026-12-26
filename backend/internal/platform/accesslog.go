package platform

import (
	"context"
	"log/slog"
	"net/http"
	"time"
)

// responseRecorder remembers what was sent through a ResponseWriter, which the
// writer itself cannot tell.
type responseRecorder struct {
	http.ResponseWriter

	status      int
	bytes       int
	wroteHeader bool
}

func newResponseRecorder(w http.ResponseWriter) *responseRecorder {
	// A handler that writes nothing answers 200.
	return &responseRecorder{ResponseWriter: w, status: http.StatusOK}
}

// WriteHeader keeps the first final status. The 1xx ones are only notices.
func (r *responseRecorder) WriteHeader(status int) {
	if !r.wroteHeader && status >= http.StatusOK {
		r.status, r.wroteHeader = status, true
	}

	r.ResponseWriter.WriteHeader(status)
}

func (r *responseRecorder) Write(body []byte) (int, error) {
	r.wroteHeader = true

	n, err := r.ResponseWriter.Write(body)
	r.bytes += n

	return n, err
}

// Unwrap lets http.NewResponseController reach the real writer, to flush or to
// change the deadlines.
func (r *responseRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// RequestObserver is told about every answered request. route is the pattern of
// the router, or "unmatched". ctx is the one of the request.
type RequestObserver func(ctx context.Context, method, route string, status int, duration time.Duration)

// AccessLog writes one line when each request ends. It must run inside
// RequestID, which gives the line its request_id, tenant_id and user_id.
//
// The line has the route pattern ("GET /api/v1/documents/{id}"), never the path
// or the query: a search text is personal data. The observers get the same
// numbers, so that the metrics do not measure a second time.
func AccessLog(logger *slog.Logger, next http.Handler, observers ...RequestObserver) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		rec := newResponseRecorder(w)

		// Deferred, so that an aborted request (see Recover) is logged too.
		defer func() {
			// The mux fills r.Pattern while it serves the request.
			route := r.Pattern
			if route == "" {
				route = "unmatched"
			}

			duration := time.Since(started)

			for _, observe := range observers {
				observe(r.Context(), r.Method, route, rec.status, duration)
			}

			logger.LogAttrs(r.Context(), accessLevel(route, rec.status), "http request",
				slog.String("method", r.Method),
				slog.String("route", route),
				slog.Int("status", rec.status),
				slog.Int("bytes", rec.bytes),
				slog.Float64("duration_ms", float64(duration.Microseconds())/1000),
			)
		}()

		next.ServeHTTP(rec, r)
	})
}

// accessLevel makes failures stand out and keeps the health checks, which the
// platform calls all the time, out of the normal logs.
func accessLevel(route string, status int) slog.Level {
	switch {
	case status >= http.StatusInternalServerError:
		return slog.LevelWarn
	case (route == "GET /healthz" || route == "GET /readyz") && status < http.StatusBadRequest:
		return slog.LevelDebug
	default:
		return slog.LevelInfo
	}
}
