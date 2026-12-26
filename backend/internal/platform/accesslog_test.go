package platform_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pitercoding/aktenlens/backend/internal/platform"
)

// logged serves one request through the middlewares, wired like newHandler, and
// returns the response and the log lines.
func logged(t *testing.T, req *http.Request, routes map[string]http.HandlerFunc) (*httptest.ResponseRecorder, []map[string]any) {
	t.Helper()

	mux := http.NewServeMux()
	for pattern, h := range routes {
		mux.Handle(pattern, h)
	}

	var out bytes.Buffer
	logger := platform.NewLogger(&out, platform.LogConfig{Format: "json", Level: -4}) // debug
	h := platform.RequestID(platform.AccessLog(logger, platform.Recover(logger, mux)))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var lines []map[string]any
	for _, raw := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var line map[string]any
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			t.Fatalf("not a JSON line: %q", raw)
		}
		lines = append(lines, line)
	}

	return rec, lines
}

func get(path string) *http.Request { return httptest.NewRequest(http.MethodGet, path, nil) }

func TestAccessLog(t *testing.T) {
	t.Run("logs the route pattern and never the path or the query", func(t *testing.T) {
		rec, lines := logged(t, get("/things/secret-id?q=private+words"), map[string]http.HandlerFunc{
			"GET /things/{id}": func(w http.ResponseWriter, r *http.Request) {
				platform.SetIdentity(r.Context(), "tenant-1", "user-1")
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte("hello"))
			},
		})

		if len(lines) != 1 {
			t.Fatalf("expected one line, got %v", lines)
		}
		line := lines[0]

		for field, want := range map[string]any{
			"level": "INFO", "msg": "http request", "method": "GET", "route": "GET /things/{id}",
			"status": float64(201), "bytes": float64(5), "tenant_id": "tenant-1", "user_id": "user-1",
			"request_id": rec.Header().Get("X-Request-ID"),
		} {
			if line[field] != want {
				t.Errorf("%s = %v, want %v", field, line[field], want)
			}
		}
		if _, ok := line["duration_ms"].(float64); !ok {
			t.Errorf("expected a duration, got %v", line["duration_ms"])
		}

		raw, _ := json.Marshal(line)
		if strings.Contains(string(raw), "secret-id") || strings.Contains(string(raw), "private") {
			t.Errorf("the path or the query leaked: %s", raw)
		}
	})

	t.Run("a handler that writes nothing answered 200", func(t *testing.T) {
		_, lines := logged(t, get("/x"), map[string]http.HandlerFunc{
			"GET /x": func(http.ResponseWriter, *http.Request) {},
		})

		if lines[0]["status"] != float64(200) {
			t.Errorf("status = %v", lines[0]["status"])
		}
	})

	t.Run("levels", func(t *testing.T) {
		status := func(code int) http.HandlerFunc {
			return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
		}

		for _, tt := range []struct {
			pattern, path string
			code          int
			want          string
		}{
			{"GET /healthz", "/healthz", 200, "DEBUG"},
			{"GET /readyz", "/readyz", 200, "DEBUG"},
			{"GET /readyz", "/readyz", 503, "WARN"},
			{"GET /x", "/x", 404, "INFO"},
			{"GET /x", "/x", 500, "WARN"},
		} {
			_, lines := logged(t, get(tt.path), map[string]http.HandlerFunc{tt.pattern: status(tt.code)})

			if got := lines[len(lines)-1]["level"]; got != tt.want {
				t.Errorf("%s %d: level %v, want %s", tt.pattern, tt.code, got, tt.want)
			}
		}
	})

	t.Run("a path with no route", func(t *testing.T) {
		_, lines := logged(t, get("/nothing/here"), nil)

		if lines[0]["route"] != "unmatched" || lines[0]["status"] != float64(404) {
			t.Errorf("unexpected line: %v", lines[0])
		}
	})

	// http.NewResponseController must still reach the real writer: the upload and
	// the questions use it to extend their deadlines.
	t.Run("the deadlines of a real server can still be changed", func(t *testing.T) {
		var deadlineErr error
		h := platform.AccessLog(platform.NewLogger(io.Discard, platform.LogConfig{}),
			platform.Recover(platform.NewLogger(io.Discard, platform.LogConfig{}),
				http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					deadlineErr = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Minute))
				})))

		srv := httptest.NewServer(h)
		defer srv.Close()

		res, err := http.Get(srv.URL)
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		_ = res.Body.Close()

		if deadlineErr != nil {
			t.Errorf("SetWriteDeadline: %v", deadlineErr)
		}
	})
}

func TestRecover(t *testing.T) {
	t.Run("a panic becomes a 500 and its message stays out of the log", func(t *testing.T) {
		rec, lines := logged(t, get("/boom"), map[string]http.HandlerFunc{
			"GET /boom": func(http.ResponseWriter, *http.Request) {
				panic(errors.New("text of a private document"))
			},
		})

		if rec.Code != http.StatusInternalServerError ||
			rec.Header().Get("Content-Type") != "application/problem+json" {
			t.Fatalf("got %d %s", rec.Code, rec.Header().Get("Content-Type"))
		}
		if len(lines) != 2 {
			t.Fatalf("expected the panic and the request lines, got %v", lines)
		}
		if lines[0]["level"] != "ERROR" || lines[0]["panic_type"] != "*errors.errorString" || lines[0]["stack"] == "" {
			t.Errorf("unexpected panic line: %v", lines[0])
		}
		if lines[1]["status"] != float64(500) {
			t.Errorf("status = %v", lines[1]["status"])
		}

		raw, _ := json.Marshal(lines)
		if strings.Contains(string(raw), "private document") || strings.Contains(rec.Body.String(), "private") {
			t.Error("the panic message leaked")
		}
	})

	// The status is already on the wire: the only honest answer is to cut the
	// connection, which is what http.ErrAbortHandler asks the server to do.
	t.Run("a panic after the response started aborts the connection", func(t *testing.T) {
		logger := platform.NewLogger(io.Discard, platform.LogConfig{})
		h := platform.Recover(logger, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			panic("late")
		}))

		defer func() {
			if got := recover(); got != http.ErrAbortHandler {
				t.Errorf("expected ErrAbortHandler, got %v", got)
			}
		}()

		h.ServeHTTP(httptest.NewRecorder(), get("/"))
	})
}
