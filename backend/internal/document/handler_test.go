package document_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/auth"
	"github.com/pitercoding/aktenlens/backend/internal/document"
	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/tenant"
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

	return newAPIWorldWith(t, storage.NewMemory())
}

// newAPIWorldWith is newAPIWorld with the given storage.
func newAPIWorldWith(t *testing.T, st storage.Storage) apiWorld {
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

	svc := document.NewService(pool, st, document.WithTempDir(t.TempDir()))

	mux := http.NewServeMux()
	document.NewHandler(authSvc, svc).RegisterRoutes(mux)

	return apiWorld{mux: mux, pool: pool, storage: st, account: account, token: session.Token}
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

func (failingService) GetDetail(context.Context, uuid.UUID, uuid.UUID) (document.Detail, error) {
	return document.Detail{}, errors.New(secretDetail)
}

func (failingService) Delete(context.Context, document.DeleteInput) error {
	return errors.New(secretDetail)
}

func (failingService) Reprocess(context.Context, document.ReprocessInput) (document.Document, error) {
	return document.Document{}, errors.New(secretDetail)
}

func (failingService) DownloadURL(context.Context, uuid.UUID, uuid.UUID) (document.Download, error) {
	return document.Download{}, errors.New(secretDetail)
}

func (failingService) List(context.Context, document.ListInput) (document.Page, error) {
	return document.Page{}, errors.New(secretDetail)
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

// uploadAs uploads a PDF called contract.pdf and returns the id of the new document.
func (a apiWorld) uploadAs(t *testing.T, token, content string) string {
	t.Helper()

	return a.uploadNamed(t, token, "contract.pdf", content)
}

// uploadNamed uploads a PDF with the given file name and returns its id.
func (a apiWorld) uploadNamed(t *testing.T, token, filename, content string) string {
	t.Helper()

	body, ct := buildForm(t, formPart{"file", filename, content})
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
		// The 7 fields of the upload answer (no storage key, no tenant), plus the
		// extraction, which is null until the AI has read the document.
		if len(got) != 8 {
			t.Fatalf("expected 8 fields, got %v", got)
		}
		if value, present := got["extraction"]; !present || value != nil {
			t.Fatalf("expected an extraction that is present and null, got %v (present %v)", value, present)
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

// analyzed gives a document the extraction that the worker would save. The
// parties are given as JSON, so a test can put anything in them.
func (a apiWorld) analyzed(t *testing.T, id, partiesJSON string) {
	t.Helper()

	exec(t, a.pool, `INSERT INTO extractions
		(document_id, tenant_id, doc_type, parties, amount_cents, currency, start_date, end_date, notice_period_days, raw, model)
		SELECT id, tenant_id, 'contract', $2::jsonb, 1250000, 'EUR', '2026-01-01', '2026-12-31', 90,
			'{"internal":"raw-answer-of-the-model"}', 'fake-model'
		FROM documents WHERE id = $1`, uuid.MustParse(id), partiesJSON)
	exec(t, a.pool, `UPDATE documents SET status = 'analyzed' WHERE id = $1`, uuid.MustParse(id))
}

func TestGetEndpointShowsTheExtraction(t *testing.T) {
	t.Run("an analyzed document shows what the AI found", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("contract"))
		a.analyzed(t, id, `["Acme GmbH","Beta AG"]`)

		rec := a.get(id, a.token)

		requireStatus(t, rec, http.StatusOK)
		body := decode(t, rec)
		if body["status"] != "analyzed" {
			t.Fatalf("expected analyzed, got %v", body["status"])
		}

		got, ok := body["extraction"].(map[string]any)
		if !ok {
			t.Fatalf("expected an extraction object, got %v", body["extraction"])
		}
		parties, _ := got["parties"].([]any)
		if got["doc_type"] != "contract" || len(parties) != 2 || parties[0] != "Acme GmbH" ||
			got["amount_cents"] != float64(1250000) || got["currency"] != "EUR" ||
			got["start_date"] != "2026-01-01" || got["end_date"] != "2026-12-31" ||
			got["notice_period_days"] != float64(90) || got["model"] != "fake-model" {
			t.Fatalf("unexpected extraction: %v", got)
		}
		if _, err := time.Parse(time.RFC3339, got["created_at"].(string)); err != nil {
			t.Fatalf("created_at must be a date-time, got %v", got["created_at"])
		}
	})

	// The raw answer of the model is for us (to audit and to improve the
	// prompt), not for the client: it is the least filtered thing we hold.
	t.Run("the raw answer of the model is never shown", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("contract"))
		a.analyzed(t, id, `["Acme GmbH"]`)

		rec := a.get(id, a.token)

		if strings.Contains(rec.Body.String(), "raw-answer-of-the-model") || strings.Contains(rec.Body.String(), `"raw"`) {
			t.Fatalf("the raw answer leaked: %s", rec.Body.String())
		}
		got := decode(t, rec)["extraction"].(map[string]any)
		for _, internal := range []string{"raw", "tenant_id", "document_id"} {
			if _, present := got[internal]; present {
				t.Fatalf("the extraction must not show %q", internal)
			}
		}
	})

	t.Run("fields the AI did not find are null, not missing", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("report"))
		exec(t, a.pool, `INSERT INTO extractions (document_id, tenant_id, doc_type, parties, raw, model)
			SELECT id, tenant_id, 'report', '[]', '{}', 'fake-model' FROM documents WHERE id = $1`, uuid.MustParse(id))

		got := decode(t, a.get(id, a.token))["extraction"].(map[string]any)

		for _, field := range []string{"amount_cents", "currency", "start_date", "end_date", "notice_period_days"} {
			if value, present := got[field]; !present || value != nil {
				t.Fatalf("expected %s to be present and null, got %v (present %v)", field, value, present)
			}
		}
		if parties, ok := got["parties"].([]any); !ok || len(parties) != 0 {
			t.Fatalf("expected an empty list of parties, got %v", got["parties"])
		}
	})

	// The names come from the AI, which read a stranger's document. They are
	// data, and the JSON encoding keeps them from being read as HTML.
	t.Run("text from the document is JSON data, never markup", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("evil"))
		a.analyzed(t, id, `["<script>alert(1)</script> Acme"]`)

		rec := a.get(id, a.token)

		if strings.Contains(rec.Body.String(), "<script>") {
			t.Fatalf("a raw tag in the body: %s", rec.Body.String())
		}
		parties := decode(t, rec)["extraction"].(map[string]any)["parties"].([]any)
		if parties[0] != "<script>alert(1)</script> Acme" {
			t.Fatalf("the name must come back unchanged once decoded, got %v", parties[0])
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Fatalf("expected JSON, got %q", ct)
		}
	})

	// The extraction is looked up with the tenant of the session, after the
	// document itself: another tenant gets the same 404 as for an unknown id.
	t.Run("another tenant cannot read the extraction", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("secret"))
		a.analyzed(t, id, `["Secret GmbH"]`)
		bob := a.signInAs(t, "bob@example.com")

		foreign := a.get(id, bob)
		unknown := a.get(uuid.NewString(), bob)

		requireStatus(t, foreign, http.StatusNotFound)
		if foreign.Body.String() != unknown.Body.String() {
			t.Fatalf("answers differ: %q vs %q", foreign.Body.String(), unknown.Body.String())
		}
		if strings.Contains(foreign.Body.String(), "Secret GmbH") {
			t.Fatalf("the extraction leaked: %s", foreign.Body.String())
		}
	})

	// The list stays light: one page can have many documents, so the extraction
	// is only on the detail. The upload and reprocess answers are unchanged too.
	t.Run("the list does not carry the extraction", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("contract"))
		a.analyzed(t, id, `["Acme GmbH"]`)

		rec := a.list("", a.token)

		requireStatus(t, rec, http.StatusOK)
		item := decode(t, rec)["items"].([]any)[0].(map[string]any)
		if _, present := item["extraction"]; present {
			t.Fatalf("the list must not show the extraction: %v", item)
		}
		if len(item) != 7 {
			t.Fatalf("expected the 7 usual fields, got %v", item)
		}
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

// list sends GET /api/v1/documents with a raw query string, for example
// "limit=2&status=ready". An empty token means no cookie.
func (a apiWorld) list(query, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/documents?"+query, nil)
	if token != "" {
		req.Header.Set("Cookie", auth.SessionCookieName+"="+token)
	}

	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)

	return rec
}

// items returns the "items" array of a list answer as a slice of file names.
func items(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()

	raw, ok := decode(t, rec)["items"].([]any)
	if !ok {
		t.Fatalf("items is not an array: %s", rec.Body.String())
	}

	names := make([]string, 0, len(raw))
	for _, item := range raw {
		names = append(names, item.(map[string]any)["filename"].(string))
	}

	return names
}

func TestListEndpoint(t *testing.T) {
	t.Run("lists the documents of the tenant, newest first", func(t *testing.T) {
		a := newAPIWorld(t)
		a.uploadNamed(t, a.token, "first.pdf", pdf("1"))
		a.uploadNamed(t, a.token, "second.pdf", pdf("2"))

		rec := a.list("", a.token)

		requireStatus(t, rec, http.StatusOK)
		if got := items(t, rec); !slices.Equal(got, []string{"second.pdf", "first.pdf"}) {
			t.Fatalf("unexpected items: %v", got)
		}
		body := decode(t, rec)
		if body["next_cursor"] != nil {
			t.Fatalf("expected no next_cursor, got %v", body["next_cursor"])
		}
		// Each item has the same 7 fields as the other endpoints.
		first := body["items"].([]any)[0].(map[string]any)
		if len(first) != 7 {
			t.Fatalf("expected 7 fields per item, got %v", first)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("expected Cache-Control no-store, got %q", cc)
		}
	})

	t.Run("next_cursor walks through the pages", func(t *testing.T) {
		a := newAPIWorld(t)
		for i, name := range []string{"a.pdf", "b.pdf", "c.pdf"} {
			a.uploadNamed(t, a.token, name, pdf(fmt.Sprint(i)))
		}

		page1 := a.list("limit=2", a.token)
		requireStatus(t, page1, http.StatusOK)
		cursor, ok := decode(t, page1)["next_cursor"].(string)
		if !ok || cursor == "" {
			t.Fatalf("expected a next_cursor, got %s", page1.Body.String())
		}

		page2 := a.list("limit=2&cursor="+url.QueryEscape(cursor), a.token)

		requireStatus(t, page2, http.StatusOK)
		if got := items(t, page2); !slices.Equal(got, []string{"a.pdf"}) {
			t.Fatalf("unexpected second page: %v", got)
		}
		if decode(t, page2)["next_cursor"] != nil {
			t.Fatalf("the last page must have no next_cursor: %s", page2.Body.String())
		}
	})

	t.Run("an empty list is an empty array", func(t *testing.T) {
		a := newAPIWorld(t)

		rec := a.list("", a.token)

		requireStatus(t, rec, http.StatusOK)
		// null would break clients that loop over items.
		if !strings.Contains(rec.Body.String(), `"items":[]`) {
			t.Fatalf("expected an empty array, got %s", rec.Body.String())
		}
	})

	t.Run("filters by file name and by status", func(t *testing.T) {
		a := newAPIWorld(t)
		a.uploadNamed(t, a.token, "invoice.pdf", pdf("1"))
		a.uploadNamed(t, a.token, "notes.pdf", pdf("2"))

		byName := a.list("q=INVOICE", a.token)
		requireStatus(t, byName, http.StatusOK)
		if got := items(t, byName); !slices.Equal(got, []string{"invoice.pdf"}) {
			t.Fatalf("unexpected result for q: %v", got)
		}

		ready := a.list("status=ready", a.token)
		requireStatus(t, ready, http.StatusOK)
		if got := items(t, ready); len(got) != 0 {
			t.Fatalf("nothing is ready yet, got %v", got)
		}
	})

	t.Run("without a session it is unauthorized", func(t *testing.T) {
		a := newAPIWorld(t)

		requireStatus(t, a.list("", ""), http.StatusUnauthorized)
	})

	t.Run("another tenant sees nothing", func(t *testing.T) {
		a := newAPIWorld(t)
		a.uploadNamed(t, a.token, "secret.pdf", pdf("1"))
		bob := a.signInAs(t, "bob@example.com")

		rec := a.list("", bob)

		requireStatus(t, rec, http.StatusOK)
		if got := items(t, rec); len(got) != 0 {
			t.Fatalf("Bob must not see Alice's documents, got %v", got)
		}
	})

	t.Run("a bad parameter answers 422 and names the field", func(t *testing.T) {
		a := newAPIWorld(t)

		cases := []struct {
			name  string
			query string
			field string
		}{
			{"limit is not a number", "limit=abc", "limit"},
			{"limit is zero", "limit=0", "limit"},
			{"limit is negative", "limit=-5", "limit"},
			{"limit is above the maximum", "limit=101", "limit"},
			{"cursor is garbage", "cursor=not-a-cursor", "cursor"},
			{"cursor is too long", "cursor=" + strings.Repeat("a", 600), "cursor"},
			{"status is unknown", "status=bogus", "status"},
			{"search is too long", "q=" + strings.Repeat("a", 101), "q"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rec := a.list(tc.query, a.token)

				requireStatus(t, rec, http.StatusUnprocessableEntity)
				fields, _ := decode(t, rec)["errors"].(map[string]any)
				if _, ok := fields[tc.field]; !ok {
					t.Fatalf("expected an error for %q, got %s", tc.field, rec.Body.String())
				}
			})
		}
	})
}

func TestListEndpointHidesInternalErrors(t *testing.T) {
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	mux := http.NewServeMux()
	document.NewHandler(alwaysSignedIn{}, failingService{}).RegisterRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/documents", nil)
	req.Header.Set("Cookie", auth.SessionCookieName+"=any")
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, req)

	requireStatus(t, rec, http.StatusInternalServerError)
	if strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Fatalf("an internal error leaked to the client: %s", rec.Body.String())
	}
}

// addMember adds a user with the given role to the tenant of the signed-in
// user and returns their session token. The service has no "invite" yet, so
// the user is created directly.
func (a apiWorld) addMember(t *testing.T, email string, role tenant.Role) string {
	t.Helper()
	ctx := context.Background()

	hash, err := auth.HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	q := store.New(a.pool)
	user, err := q.CreateUser(ctx, store.CreateUserParams{Email: email, PasswordHash: hash})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	err = q.CreateMembership(ctx, store.CreateMembershipParams{
		UserID: user.ID, TenantID: a.account.TenantID, Role: string(role),
	})
	if err != nil {
		t.Fatalf("create membership: %v", err)
	}

	session, err := auth.NewService(a.pool).Login(ctx, auth.LoginInput{Email: email, Password: "correct-horse-battery"})
	if err != nil {
		t.Fatalf("login: %v", err)
	}

	return session.Token
}

// del sends DELETE /api/v1/documents/{id}. An empty token means no cookie.
func (a apiWorld) del(id, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/documents/"+id, nil)
	if token != "" {
		req.Header.Set("Cookie", auth.SessionCookieName+"="+token)
	}

	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)

	return rec
}

func TestDeleteEndpoint(t *testing.T) {
	ctx := context.Background()

	t.Run("the uploader deletes their document: 204, and it is gone", func(t *testing.T) {
		a := newAPIWorld(t)
		carol := a.addMember(t, "carol@example.com", tenant.RoleMember)
		id := a.uploadAs(t, carol, pdf("carol"))
		docID := uuid.MustParse(id)

		rec := a.del(id, carol)

		requireStatus(t, rec, http.StatusNoContent)
		if rec.Body.Len() != 0 {
			t.Fatalf("a 204 has no body, got %q", rec.Body.String())
		}
		requireStatus(t, a.get(id, carol), http.StatusNotFound)
		if got := items(t, a.list("", carol)); len(got) != 0 {
			t.Fatalf("the list must be empty, got %v", got)
		}
		// The file is gone from the storage too.
		_, err := a.storage.Open(ctx, storage.Key(a.account.TenantID, docID))
		if !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("the file must be gone, got %v", err)
		}
	})

	t.Run("a member cannot delete someone else's document: 403", func(t *testing.T) {
		a := newAPIWorld(t)
		carol := a.addMember(t, "carol@example.com", tenant.RoleMember)
		id := a.uploadAs(t, a.token, pdf("alice"))

		rec := a.del(id, carol)

		requireStatus(t, rec, http.StatusForbidden)
		// Still there.
		requireStatus(t, a.get(id, a.token), http.StatusOK)
	})

	t.Run("an admin deletes a member's document", func(t *testing.T) {
		a := newAPIWorld(t)
		carol := a.addMember(t, "carol@example.com", tenant.RoleMember)
		dave := a.addMember(t, "dave@example.com", tenant.RoleAdmin)
		id := a.uploadAs(t, carol, pdf("carol"))

		requireStatus(t, a.del(id, dave), http.StatusNoContent)
		requireStatus(t, a.get(id, a.token), http.StatusNotFound)
	})

	t.Run("the owner deletes a member's document", func(t *testing.T) {
		a := newAPIWorld(t)
		carol := a.addMember(t, "carol@example.com", tenant.RoleMember)
		id := a.uploadAs(t, carol, pdf("carol"))

		requireStatus(t, a.del(id, a.token), http.StatusNoContent)
	})

	t.Run("without a session it is unauthorized", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("alice"))

		requireStatus(t, a.del(id, ""), http.StatusUnauthorized)
		requireStatus(t, a.get(id, a.token), http.StatusOK)
	})

	t.Run("another tenant gets 404, the same as for an unknown id", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("secret"))
		bob := a.signInAs(t, "bob@example.com")

		foreign := a.del(id, bob)
		unknown := a.del(uuid.NewString(), bob)

		requireStatus(t, foreign, http.StatusNotFound)
		requireStatus(t, unknown, http.StatusNotFound)
		if foreign.Body.String() != unknown.Body.String() {
			t.Fatalf("answers differ: %q vs %q", foreign.Body.String(), unknown.Body.String())
		}
		// Bob (an owner of another tenant) deleted nothing.
		requireStatus(t, a.get(id, a.token), http.StatusOK)
	})

	t.Run("an id that is not a UUID gets 404", func(t *testing.T) {
		a := newAPIWorld(t)

		requireStatus(t, a.del("not-a-uuid", a.token), http.StatusNotFound)
	})

	t.Run("the same file can be uploaded again after a delete", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("again"))
		requireStatus(t, a.del(id, a.token), http.StatusNoContent)

		a.uploadAs(t, a.token, pdf("again"))
	})
}

func TestDeleteEndpointHidesInternalErrors(t *testing.T) {
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	mux := http.NewServeMux()
	document.NewHandler(alwaysSignedIn{}, failingService{}).RegisterRoutes(mux)

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/documents/"+uuid.NewString(), nil)
	req.Header.Set("Cookie", auth.SessionCookieName+"=any")
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, req)

	requireStatus(t, rec, http.StatusInternalServerError)
	if strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Fatalf("an internal error leaked to the client: %s", rec.Body.String())
	}
}

// download sends GET /api/v1/documents/{id}/download. An empty token means no cookie.
func (a apiWorld) download(id, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/documents/"+id+"/download", nil)
	if token != "" {
		req.Header.Set("Cookie", auth.SessionCookieName+"="+token)
	}

	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)

	return rec
}

func TestDownloadEndpoint(t *testing.T) {
	newWorld := func(t *testing.T) apiWorld {
		t.Helper()

		return newAPIWorldWith(t, &presigningStorage{Storage: storage.NewMemory()})
	}

	t.Run("any member of the tenant gets a short-lived link", func(t *testing.T) {
		a := newWorld(t)
		carol := a.addMember(t, "carol@example.com", tenant.RoleMember)
		id := a.uploadAs(t, a.token, pdf("alice")) // uploaded by Alice, read by Carol

		before := time.Now()
		rec := a.download(id, carol)

		requireStatus(t, rec, http.StatusOK)
		got := decode(t, rec)
		wantKey := storage.Key(a.account.TenantID, uuid.MustParse(id))
		if got["url"] != "https://files.example/"+wantKey+"?sig=abc" {
			t.Fatalf("unexpected link: %v", got["url"])
		}
		expires, err := time.Parse(time.RFC3339, got["expires_at"].(string))
		if err != nil {
			t.Fatalf("expires_at is not a date: %v", err)
		}
		if expires.Before(before) || expires.After(before.Add(document.DownloadURLTTL+time.Minute)) {
			t.Fatalf("unexpected expiry %v", expires)
		}
		if len(got) != 2 {
			t.Fatalf("expected only url and expires_at, got %v", got)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("a link must not be cached, got Cache-Control %q", cc)
		}
	})

	t.Run("without a session it is unauthorized", func(t *testing.T) {
		a := newWorld(t)
		id := a.uploadAs(t, a.token, pdf("alice"))

		requireStatus(t, a.download(id, ""), http.StatusUnauthorized)
	})

	t.Run("another tenant gets 404, the same as for an unknown id", func(t *testing.T) {
		a := newWorld(t)
		id := a.uploadAs(t, a.token, pdf("secret"))
		bob := a.signInAs(t, "bob@example.com")

		foreign := a.download(id, bob)
		unknown := a.download(uuid.NewString(), bob)

		requireStatus(t, foreign, http.StatusNotFound)
		requireStatus(t, unknown, http.StatusNotFound)
		if foreign.Body.String() != unknown.Body.String() {
			t.Fatalf("answers differ: %q vs %q", foreign.Body.String(), unknown.Body.String())
		}
		if strings.Contains(foreign.Body.String(), "files.example") {
			t.Fatalf("a link leaked to another tenant: %s", foreign.Body.String())
		}
	})

	t.Run("an id that is not a UUID gets 404", func(t *testing.T) {
		a := newWorld(t)

		requireStatus(t, a.download("not-a-uuid", a.token), http.StatusNotFound)
	})

	t.Run("a storage without links answers 501", func(t *testing.T) {
		a := newAPIWorld(t) // memory storage: cannot presign
		id := a.uploadAs(t, a.token, pdf("alice"))

		requireStatus(t, a.download(id, a.token), http.StatusNotImplemented)
	})
}

func TestDownloadEndpointHidesInternalErrors(t *testing.T) {
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	mux := http.NewServeMux()
	document.NewHandler(alwaysSignedIn{}, failingService{}).RegisterRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/documents/"+uuid.NewString()+"/download", nil)
	req.Header.Set("Cookie", auth.SessionCookieName+"=any")
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, req)

	requireStatus(t, rec, http.StatusInternalServerError)
	if strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Fatalf("an internal error leaked to the client: %s", rec.Body.String())
	}
}
