package document_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/auth"
	"github.com/pitercoding/aktenlens/backend/internal/document"
	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
)

// formPart is one part of a multipart form. A part with a filename is a file;
// without one, it is a plain field.
type formPart struct {
	name     string
	filename string
	content  string
}

// buildForm writes the parts as a multipart body and returns it with the
// matching Content-Type (which carries the boundary).
func buildForm(t *testing.T, parts ...formPart) (io.Reader, string) {
	t.Helper()

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)

	for _, p := range parts {
		if p.filename == "" {
			if err := w.WriteField(p.name, p.content); err != nil {
				t.Fatalf("write field: %v", err)
			}

			continue
		}

		fw, err := w.CreateFormFile(p.name, p.filename)
		if err != nil {
			t.Fatalf("create file part: %v", err)
		}
		if _, err := io.WriteString(fw, p.content); err != nil {
			t.Fatalf("write file part: %v", err)
		}
	}

	if err := w.Close(); err != nil {
		t.Fatalf("close form: %v", err)
	}

	return &buf, w.FormDataContentType()
}

// apiWorld is the document endpoint behind the real session middleware, with a
// signed-in user.
type apiWorld struct {
	mux     http.Handler
	pool    *pgxpool.Pool
	storage storage.Storage
	account auth.Account
	token   string
}

func newAPIWorld(t *testing.T) apiWorld {
	t.Helper()
	ctx := context.Background()

	pool := testdb.NewPool(t)
	authSvc := auth.NewService(pool)

	account, err := authSvc.Register(ctx, auth.RegisterInput{
		TenantName: "Acme GmbH",
		Email:      "alice@example.com",
		Password:   "correct-horse-battery",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	session, err := authSvc.Login(ctx, auth.LoginInput{Email: "alice@example.com", Password: "correct-horse-battery"})
	if err != nil {
		t.Fatalf("login: %v", err)
	}

	mem := storage.NewMemory()
	svc := document.NewService(pool, mem, document.WithTempDir(t.TempDir()))

	mux := http.NewServeMux()
	document.NewHandler(authSvc, svc).RegisterRoutes(mux)

	return apiWorld{mux: mux, pool: pool, storage: mem, account: account, token: session.Token}
}

// post sends the form to POST /api/v1/documents. An empty token means no cookie.
func (a apiWorld) post(body io.Reader, contentType, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/documents", body)
	req.Header.Set("Content-Type", contentType)
	if token != "" {
		req.Header.Set("Cookie", auth.SessionCookieName+"="+token)
	}

	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)

	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("the body is not JSON: %v (%q)", err, rec.Body.String())
	}

	return body
}

func requireStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()

	if rec.Code != want {
		t.Fatalf("expected %d, got %d: %s", want, rec.Code, rec.Body.String())
	}
}

func TestUploadEndpoint(t *testing.T) {
	ctx := context.Background()
	content := pdf("contract")

	t.Run("accepts a PDF with 202 and describes it without secrets", func(t *testing.T) {
		a := newAPIWorld(t)
		body, ct := buildForm(t, formPart{"file", "contract.pdf", content})

		rec := a.post(body, ct, a.token)

		requireStatus(t, rec, http.StatusAccepted)
		got := decode(t, rec)

		hash := sha256.Sum256([]byte(content))
		if got["filename"] != "contract.pdf" || got["status"] != "uploaded" ||
			got["size_bytes"] != float64(len(content)) || got["sha256"] != hex.EncodeToString(hash[:]) ||
			got["uploaded_by"] != a.account.UserID.String() {
			t.Fatalf("unexpected body: %v", got)
		}
		id, err := uuid.Parse(got["id"].(string))
		if err != nil {
			t.Fatalf("id is not a UUID: %v", err)
		}
		if _, err := time.Parse(time.RFC3339, got["created_at"].(string)); err != nil {
			t.Fatalf("created_at is not a date: %v", err)
		}
		// Exactly these fields: no storage key, no tenant.
		if len(got) != 7 {
			t.Fatalf("expected 7 fields, got %v", got)
		}
		if ct := rec.Header().Get("Cache-Control"); ct != "no-store" {
			t.Fatalf("expected Cache-Control no-store, got %q", ct)
		}

		// The file really is in the storage, under the tenant of the session.
		rc, err := a.storage.Open(ctx, storage.Key(a.account.TenantID, id))
		if err != nil {
			t.Fatalf("the file must be stored: %v", err)
		}
		_ = rc.Close()
	})

	t.Run("without a session it is unauthorized and nothing is read", func(t *testing.T) {
		a := newAPIWorld(t)
		body, ct := buildForm(t, formPart{"file", "contract.pdf", content})

		for _, token := range []string{"", "not-a-real-token"} {
			requireStatus(t, a.post(body, ct, token), http.StatusUnauthorized)
		}
	})

	t.Run("a body that is not multipart answers 415", func(t *testing.T) {
		a := newAPIWorld(t)

		rec := a.post(strings.NewReader(`{"file":"x"}`), "application/json", a.token)

		requireStatus(t, rec, http.StatusUnsupportedMediaType)
	})

	t.Run("a form without a file answers 400", func(t *testing.T) {
		a := newAPIWorld(t)

		cases := map[string][]formPart{
			"only a text field":              {{"note", "", "hello"}},
			"the file is a plain field":      {{"file", "", content}},
			"a file with another field name": {{"attachment", "contract.pdf", content}},
		}
		for name, parts := range cases {
			t.Run(name, func(t *testing.T) {
				body, ct := buildForm(t, parts...)

				requireStatus(t, a.post(body, ct, a.token), http.StatusBadRequest)
			})
		}
	})

	// A browser sends this when the user submits the form without picking a file:
	// the field exists, but the file name is empty.
	t.Run("a file field with no file chosen answers 400", func(t *testing.T) {
		a := newAPIWorld(t)

		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", `form-data; name="file"; filename=""`)
		header.Set("Content-Type", "application/octet-stream")
		if _, err := mw.CreatePart(header); err != nil {
			t.Fatalf("create part: %v", err)
		}
		if err := mw.Close(); err != nil {
			t.Fatalf("close form: %v", err)
		}

		requireStatus(t, a.post(&buf, mw.FormDataContentType(), a.token), http.StatusBadRequest)
	})

	t.Run("a file that is not a PDF answers 415", func(t *testing.T) {
		a := newAPIWorld(t)
		// A real extension and a lying content type do not matter: only the bytes count.
		body, ct := buildForm(t, formPart{"file", "contract.pdf", "this is plain text"})

		requireStatus(t, a.post(body, ct, a.token), http.StatusUnsupportedMediaType)
	})

	t.Run("an empty file answers 422 and names the field", func(t *testing.T) {
		a := newAPIWorld(t)
		body, ct := buildForm(t, formPart{"file", "empty.pdf", ""})

		rec := a.post(body, ct, a.token)

		requireStatus(t, rec, http.StatusUnprocessableEntity)
		errs, _ := decode(t, rec)["errors"].(map[string]any)
		if _, ok := errs["file"]; !ok {
			t.Fatalf("expected an error for the field file, got %v", errs)
		}
	})

	t.Run("a file over 10 MiB answers 413", func(t *testing.T) {
		a := newAPIWorld(t)
		big := "%PDF-" + strings.Repeat("x", document.MaxFileSize)
		body, ct := buildForm(t, formPart{"file", "big.pdf", big})

		requireStatus(t, a.post(body, ct, a.token), http.StatusRequestEntityTooLarge)
	})

	t.Run("a huge field before the file answers 413 too", func(t *testing.T) {
		a := newAPIWorld(t)
		junk := strings.Repeat("x", document.MaxFileSize+2<<20)
		body, ct := buildForm(t, formPart{"note", "", junk}, formPart{"file", "contract.pdf", content})

		requireStatus(t, a.post(body, ct, a.token), http.StatusRequestEntityTooLarge)
	})

	t.Run("the same file twice answers 409", func(t *testing.T) {
		a := newAPIWorld(t)

		first, ct := buildForm(t, formPart{"file", "a.pdf", content})
		requireStatus(t, a.post(first, ct, a.token), http.StatusAccepted)

		second, ct := buildForm(t, formPart{"file", "b.pdf", content})
		requireStatus(t, a.post(second, ct, a.token), http.StatusConflict)
	})

	// The tenant is the one of the session. A field named tenant_id is just
	// another field, and it is ignored.
	t.Run("a tenant_id sent in the form is ignored", func(t *testing.T) {
		a := newAPIWorld(t)
		otherTenant := uuid.NewString()
		body, ct := buildForm(t,
			formPart{"tenant_id", "", otherTenant},
			formPart{"file", "contract.pdf", content},
		)

		rec := a.post(body, ct, a.token)

		requireStatus(t, rec, http.StatusAccepted)
		var tenantID uuid.UUID
		err := a.pool.QueryRow(ctx, `SELECT tenant_id FROM documents WHERE id = $1`, decode(t, rec)["id"]).Scan(&tenantID)
		if err != nil {
			t.Fatalf("read the row: %v", err)
		}
		if tenantID != a.account.TenantID {
			t.Fatalf("the document must belong to the tenant of the session, got %s", tenantID)
		}
	})

	t.Run("only the first file is used", func(t *testing.T) {
		a := newAPIWorld(t)
		body, ct := buildForm(t,
			formPart{"file", "first.pdf", pdf("first")},
			formPart{"file", "second.pdf", pdf("second")},
		)

		rec := a.post(body, ct, a.token)

		requireStatus(t, rec, http.StatusAccepted)
		var n int
		if err := a.pool.QueryRow(ctx, `SELECT count(*) FROM documents`).Scan(&n); err != nil || n != 1 {
			t.Fatalf("expected exactly 1 document, got %d (err %v)", n, err)
		}
	})
}

// failingService simulates a broken service, with details that must never
// reach the client.
type failingService struct{}

const secretDetail = "pq: password authentication failed for user app at 10.0.0.5"

func (failingService) Upload(context.Context, document.UploadInput) (document.Document, error) {
	return document.Document{}, errors.New(secretDetail)
}

func (failingService) Get(context.Context, uuid.UUID, uuid.UUID) (document.Document, error) {
	return document.Document{}, errors.New(secretDetail)
}

// alwaysSignedIn accepts any token.
type alwaysSignedIn struct{}

func (alwaysSignedIn) Authenticate(context.Context, string) (auth.Account, error) {
	return auth.Account{UserID: uuid.New(), TenantID: uuid.New(), Email: "x@example.com", Role: "member"}, nil
}

func TestUploadEndpointHidesInternalErrors(t *testing.T) {
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	mux := http.NewServeMux()
	document.NewHandler(alwaysSignedIn{}, failingService{}).RegisterRoutes(mux)

	body, ct := buildForm(t, formPart{"file", "a.pdf", pdf("x")})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/documents", body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Cookie", auth.SessionCookieName+"=any")
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, req)

	requireStatus(t, rec, http.StatusInternalServerError)
	if strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Fatalf("an internal error leaked to the client: %s", rec.Body.String())
	}
}

// The server has short timeouts (15 s to read a request). A 10 MiB upload on a
// slow connection needs more, so the handler extends them. Here the server has
// a 300 ms limit and the body takes about 800 ms to arrive.
func TestUploadEndpointAllowsSlowUploads(t *testing.T) {
	a := newAPIWorld(t)

	srv := httptest.NewUnstartedServer(a.mux)
	srv.Config.ReadTimeout = 300 * time.Millisecond
	srv.Config.WriteTimeout = 300 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)

	form, ct := buildForm(t, formPart{"file", "slow.pdf", pdf("slow")})
	all, _ := io.ReadAll(form)
	half := len(all) / 2

	// Send half of the body, wait, then send the rest.
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write(all[:half])
		time.Sleep(800 * time.Millisecond)
		_, _ = pw.Write(all[half:])
		_ = pw.Close()
	}()

	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/v1/documents", pr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Cookie", auth.SessionCookieName+"="+a.token)

	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("the slow upload failed (are the deadlines extended?): %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusAccepted {
		got, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 202, got %d: %s", resp.StatusCode, got)
	}
}

// signInAs registers a user in a new tenant and returns the session token.
func (a apiWorld) signInAs(t *testing.T, email string) string {
	t.Helper()
	ctx := context.Background()

	authSvc := auth.NewService(a.pool)
	if _, err := authSvc.Register(ctx, auth.RegisterInput{
		TenantName: "Other GmbH",
		Email:      email,
		Password:   "correct-horse-battery",
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	session, err := authSvc.Login(ctx, auth.LoginInput{Email: email, Password: "correct-horse-battery"})
	if err != nil {
		t.Fatalf("login: %v", err)
	}

	return session.Token
}

// get sends GET /api/v1/documents/{id}. An empty token means no cookie.
func (a apiWorld) get(id, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/documents/"+id, nil)
	if token != "" {
		req.Header.Set("Cookie", auth.SessionCookieName+"="+token)
	}

	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)

	return rec
}

// uploadAs uploads a PDF and returns the id of the new document.
func (a apiWorld) uploadAs(t *testing.T, token, content string) string {
	t.Helper()

	body, ct := buildForm(t, formPart{"file", "contract.pdf", content})
	rec := a.post(body, ct, token)
	requireStatus(t, rec, http.StatusAccepted)

	return decode(t, rec)["id"].(string)
}

func TestGetEndpoint(t *testing.T) {
	t.Run("shows a document of the tenant", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("contract"))

		rec := a.get(id, a.token)

		requireStatus(t, rec, http.StatusOK)
		got := decode(t, rec)
		if got["id"] != id || got["filename"] != "contract.pdf" || got["status"] != "uploaded" {
			t.Fatalf("unexpected body: %v", got)
		}
		// Same 7 fields as the upload answer: no storage key, no tenant.
		if len(got) != 7 {
			t.Fatalf("expected 7 fields, got %v", got)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("expected Cache-Control no-store, got %q", cc)
		}
	})

	t.Run("without a session it is unauthorized", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("contract"))

		requireStatus(t, a.get(id, ""), http.StatusUnauthorized)
	})

	t.Run("another tenant gets 404, the same as for an unknown id", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("secret"))
		bob := a.signInAs(t, "bob@example.com")

		foreign := a.get(id, bob)
		unknown := a.get(uuid.NewString(), bob)

		requireStatus(t, foreign, http.StatusNotFound)
		requireStatus(t, unknown, http.StatusNotFound)
		// Same answer: Bob cannot learn that the document exists.
		if foreign.Body.String() != unknown.Body.String() {
			t.Fatalf("answers differ: %q vs %q", foreign.Body.String(), unknown.Body.String())
		}
	})

	t.Run("an id that is not a UUID gets 404", func(t *testing.T) {
		a := newAPIWorld(t)

		requireStatus(t, a.get("not-a-uuid", a.token), http.StatusNotFound)
	})
}

func TestGetEndpointHidesInternalErrors(t *testing.T) {
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	mux := http.NewServeMux()
	document.NewHandler(alwaysSignedIn{}, failingService{}).RegisterRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/documents/"+uuid.NewString(), nil)
	req.Header.Set("Cookie", auth.SessionCookieName+"=any")
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, req)

	requireStatus(t, rec, http.StatusInternalServerError)
	if strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Fatalf("an internal error leaked to the client: %s", rec.Body.String())
	}
}
