package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/auth"
	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
)

const (
	registerBody = `{"tenant_name":"Acme GmbH","email":"alice@example.com","password":"correct-horse-battery"}`
	loginBody    = `{"email":"alice@example.com","password":"correct-horse-battery"}`
)

// send makes a request to the assembled API. token "" means no cookie.
func send(h http.Handler, method, path, body, token string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Cookie", auth.SessionCookieName+"="+token)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	return rec
}

// sessionToken reads the session cookie that a response set.
func sessionToken(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()

	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName && c.Value != "" {
			return c.Value
		}
	}

	t.Fatal("the response did not set a session cookie")

	return ""
}

func requireStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()

	if rec.Code != want {
		t.Fatalf("expected %d, got %d: %s", want, rec.Code, rec.Body.String())
	}
}

// This drives the complete API, wired the way main() wires it.
func TestNewHandlerFullFlow(t *testing.T) {
	pool := testdb.NewPool(t)

	h, err := newHandler(config{SecureCookies: true}, pool, nil, "test-version")
	if err != nil {
		t.Fatalf("assemble the API: %v", err)
	}

	t.Run("health checks are wired", func(t *testing.T) {
		rec := send(h, http.MethodGet, "/healthz", "", "", nil)
		requireStatus(t, rec, http.StatusOK)
		if !strings.Contains(rec.Body.String(), "test-version") {
			t.Fatalf("expected the version in /healthz, got %s", rec.Body.String())
		}

		requireStatus(t, send(h, http.MethodGet, "/readyz", "", "", nil), http.StatusOK)
	})

	// register -> login -> me -> members -> logout, in order.
	requireStatus(t, send(h, http.MethodPost, "/api/v1/auth/register", registerBody, "", nil), http.StatusCreated)

	login := send(h, http.MethodPost, "/api/v1/auth/login", loginBody, "", nil)
	requireStatus(t, login, http.StatusNoContent)
	token := sessionToken(t, login)

	t.Run("me returns the logged-in account", func(t *testing.T) {
		rec := send(h, http.MethodGet, "/api/v1/me", "", token, nil)
		requireStatus(t, rec, http.StatusOK)

		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}
		if body["email"] != "alice@example.com" || body["role"] != "owner" {
			t.Fatalf("unexpected account: %v", body)
		}
	})

	t.Run("the owner can list the members", func(t *testing.T) {
		rec := send(h, http.MethodGet, "/api/v1/members", "", token, nil)

		requireStatus(t, rec, http.StatusOK)
		if !strings.Contains(rec.Body.String(), "alice@example.com") {
			t.Fatalf("expected alice in the list, got %s", rec.Body.String())
		}
	})

	t.Run("protected routes need a session", func(t *testing.T) {
		requireStatus(t, send(h, http.MethodGet, "/api/v1/me", "", "", nil), http.StatusUnauthorized)
		requireStatus(t, send(h, http.MethodGet, "/api/v1/members", "", "", nil), http.StatusUnauthorized)
	})

	t.Run("the CSRF protection wraps every route", func(t *testing.T) {
		crossSite := map[string]string{"Sec-Fetch-Site": "cross-site"}

		// A cross-site logout is blocked, and the session survives.
		rec := send(h, http.MethodPost, "/api/v1/auth/logout", "", token, crossSite)
		requireStatus(t, rec, http.StatusForbidden)
		requireStatus(t, send(h, http.MethodGet, "/api/v1/me", "", token, nil), http.StatusOK)

		// The same request from our own origin works.
		sameOrigin := map[string]string{"Sec-Fetch-Site": "same-origin"}
		requireStatus(t, send(h, http.MethodPost, "/api/v1/auth/logout", "", token, sameOrigin), http.StatusNoContent)
	})

	t.Run("after logout the session is dead", func(t *testing.T) {
		requireStatus(t, send(h, http.MethodGet, "/api/v1/me", "", token, nil), http.StatusUnauthorized)
	})
}

func TestNewHandlerTrustedOrigins(t *testing.T) {
	const frontend = "https://app.aktenlens.example"

	t.Run("a trusted frontend on another origin may register", func(t *testing.T) {
		h, err := newHandler(config{SecureCookies: true, TrustedOrigins: []string{frontend}}, testdb.NewPool(t), nil, "test")
		if err != nil {
			t.Fatalf("assemble the API: %v", err)
		}

		headers := map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": frontend}
		rec := send(h, http.MethodPost, "/api/v1/auth/register", registerBody, "", headers)
		requireStatus(t, rec, http.StatusCreated)

		// Another origin is still blocked.
		other := map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}
		rec = send(h, http.MethodPost, "/api/v1/auth/login", loginBody, "", other)
		requireStatus(t, rec, http.StatusForbidden)
	})

	t.Run("an invalid trusted origin stops the API at startup", func(t *testing.T) {
		// The pool is not used before the origin is validated.
		_, err := newHandler(config{TrustedOrigins: []string{"https://app.example.com/path"}}, nil, nil, "test")

		if err == nil {
			t.Fatal("expected an error")
		}
	})
}

// registerAndLogin creates the test account and returns its session token.
func registerAndLogin(t *testing.T, h http.Handler) string {
	t.Helper()

	requireStatus(t, send(h, http.MethodPost, "/api/v1/auth/register", registerBody, "", nil), http.StatusCreated)

	return sessionToken(t, send(h, http.MethodPost, "/api/v1/auth/login", loginBody, "", nil))
}

// countingStorage counts successful Put calls, so a test can tell whether a
// file was stored. The embedded Storage does the real work.
type countingStorage struct {
	storage.Storage
	puts int
}

func (c *countingStorage) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if err := c.Storage.Put(ctx, key, r, size); err != nil {
		return err
	}
	c.puts++

	return nil
}

// uploadPDF sends a multipart upload with a minimal PDF in the "file" field.
func uploadPDF(h http.Handler, token string, headers map[string]string) *httptest.ResponseRecorder {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, _ := w.CreateFormFile("file", "invoice.pdf")
	_, _ = part.Write([]byte("%PDF-1.7\n%fake but valid start\n"))
	_ = w.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/documents", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Cookie", auth.SessionCookieName+"="+token)
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	return rec
}

func TestNewHandlerDocuments(t *testing.T) {
	t.Run("without storage the document routes do not exist", func(t *testing.T) {
		h, err := newHandler(config{SecureCookies: true}, testdb.NewPool(t), nil, "test")
		if err != nil {
			t.Fatalf("assemble the API: %v", err)
		}

		requireStatus(t, uploadPDF(h, "any-token", nil), http.StatusNotFound)
	})

	t.Run("with storage a signed-in user can upload a PDF", func(t *testing.T) {
		mem := &countingStorage{Storage: storage.NewMemory()}
		h, err := newHandler(config{SecureCookies: true}, testdb.NewPool(t), mem, "test")
		if err != nil {
			t.Fatalf("assemble the API: %v", err)
		}

		token := registerAndLogin(t, h)

		requireStatus(t, uploadPDF(h, token, nil), http.StatusAccepted)
		if mem.puts != 1 {
			t.Fatalf("expected 1 stored file, got %d", mem.puts)
		}

		// The upload endpoint is behind login.
		requireStatus(t, uploadPDF(h, "", nil), http.StatusUnauthorized)
	})

	t.Run("the CSRF protection also covers uploads", func(t *testing.T) {
		mem := &countingStorage{Storage: storage.NewMemory()}
		h, err := newHandler(config{SecureCookies: true}, testdb.NewPool(t), mem, "test")
		if err != nil {
			t.Fatalf("assemble the API: %v", err)
		}

		token := registerAndLogin(t, h)

		cross := map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}
		requireStatus(t, uploadPDF(h, token, cross), http.StatusForbidden)
		if mem.puts != 0 {
			t.Fatalf("a blocked upload must not store anything, got %d files", mem.puts)
		}
	})
}

func TestNewHandlerDeleteIsProtectedAgainstCSRF(t *testing.T) {
	h, err := newHandler(config{SecureCookies: true}, testdb.NewPool(t), storage.NewMemory(), "test")
	if err != nil {
		t.Fatalf("assemble the API: %v", err)
	}

	token := registerAndLogin(t, h)

	var doc struct {
		ID string `json:"id"`
	}
	rec := uploadPDF(h, token, nil)
	requireStatus(t, rec, http.StatusAccepted)
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("read the upload answer: %v", err)
	}
	path := "/api/v1/documents/" + doc.ID

	// A request started by another website is blocked, and nothing is deleted.
	cross := map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}
	requireStatus(t, send(h, http.MethodDelete, path, "", token, cross), http.StatusForbidden)
	requireStatus(t, send(h, http.MethodGet, path, "", token, nil), http.StatusOK)

	// The same request from our own site works.
	requireStatus(t, send(h, http.MethodDelete, path, "", token, nil), http.StatusNoContent)
}

func TestOpenStorage(t *testing.T) {
	t.Run("documents disabled gives no storage", func(t *testing.T) {
		st, closeStorage, err := openStorage(config{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		defer closeStorage()

		// A plain == nil check: a nil *Local wrapped in the interface would fail it.
		if st != nil {
			t.Fatalf("expected a nil storage, got %T", st)
		}
	})

	t.Run("local gives a working storage", func(t *testing.T) {
		st, closeStorage, err := openStorage(config{StorageDriver: "local", StorageDir: t.TempDir()})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		defer closeStorage()

		if st == nil {
			t.Fatal("expected a storage")
		}
	})

	t.Run("r2 gives a storage without calling the network", func(t *testing.T) {
		st, closeStorage, err := openStorage(config{
			StorageDriver: "r2", R2Endpoint: "https://abc.eu.r2.cloudflarestorage.com", R2Bucket: "docs",
			R2AccessKeyID: "key", R2SecretAccessKey: "secret",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		defer closeStorage()

		if st == nil {
			t.Fatal("expected a storage")
		}
		// It can give out download links, which the document service needs.
		if _, ok := st.(storage.Presigner); !ok {
			t.Fatalf("the r2 storage must be a storage.Presigner, got %T", st)
		}
	})

	t.Run("a bad r2 endpoint is an error that does not leak the secret", func(t *testing.T) {
		_, _, err := openStorage(config{
			StorageDriver: "r2", R2Endpoint: "ftp://nope", R2Bucket: "docs",
			R2AccessKeyID: "key", R2SecretAccessKey: "super-secret-value",
		})

		if err == nil {
			t.Fatal("expected an error")
		}
		if strings.Contains(err.Error(), "super-secret-value") {
			t.Fatalf("the error leaks the secret: %q", err)
		}
	})

	t.Run("an unknown driver is an error", func(t *testing.T) {
		if _, _, err := openStorage(config{StorageDriver: "tape"}); err == nil {
			t.Fatal("expected an error")
		}
	})
}
