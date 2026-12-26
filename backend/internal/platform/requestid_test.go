package platform_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/pitercoding/aktenlens/backend/internal/platform"
)

// call runs one request through RequestID and returns the response and the id
// that the handler found in its context.
func call(t *testing.T, header string) (*httptest.ResponseRecorder, string) {
	t.Helper()

	var seen string
	h := platform.RequestID(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = platform.RequestIDFrom(r.Context())
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if header != "" {
		req.Header.Set("X-Request-ID", header)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	return rec, seen
}

func TestRequestID(t *testing.T) {
	t.Run("the handler and the client see the same id", func(t *testing.T) {
		rec, seen := call(t, "")

		if _, err := uuid.Parse(seen); err != nil {
			t.Fatalf("expected a UUID, got %q", seen)
		}
		if got := rec.Header().Get("X-Request-ID"); got != seen {
			t.Errorf("header %q, context %q", got, seen)
		}
	})

	t.Run("every request has its own id", func(t *testing.T) {
		_, first := call(t, "")
		_, second := call(t, "")

		if first == second {
			t.Errorf("the id was repeated: %q", first)
		}
	})

	t.Run("an id sent by the client is ignored", func(t *testing.T) {
		rec, seen := call(t, "chosen-by-the-client")

		if seen == "chosen-by-the-client" || rec.Header().Get("X-Request-ID") == "chosen-by-the-client" {
			t.Error("the client must not choose the id")
		}
	})

	t.Run("a context without a request has no id", func(t *testing.T) {
		if got := platform.RequestIDFrom(context.Background()); got != "" {
			t.Errorf("expected no id, got %q", got)
		}
	})
}

func TestLoggerAddsTheRequestID(t *testing.T) {
	var out bytes.Buffer
	logger := platform.NewLogger(&out, platform.LogConfig{Format: "json"})

	// lastLine decodes the line that was just written and empties the buffer.
	lastLine := func() map[string]any {
		t.Helper()

		var line map[string]any
		if err := json.Unmarshal(out.Bytes(), &line); err != nil {
			t.Fatalf("not one JSON line: %q", out.String())
		}
		out.Reset()

		return line
	}

	var id string
	platform.RequestID(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		id = platform.RequestIDFrom(r.Context())

		logger.InfoContext(r.Context(), "direct")
		if got := lastLine()["request_id"]; got != id {
			t.Errorf("request_id = %v, want %q", got, id)
		}

		// A logger made with With must not lose the behavior.
		logger.With("component", "test").InfoContext(r.Context(), "derived")
		line := lastLine()
		if line["request_id"] != id || line["component"] != "test" {
			t.Errorf("unexpected line: %v", line)
		}
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	logger.InfoContext(context.Background(), "no request")
	if _, ok := lastLine()["request_id"]; ok {
		t.Error("a line outside a request must not have a request_id")
	}
}
