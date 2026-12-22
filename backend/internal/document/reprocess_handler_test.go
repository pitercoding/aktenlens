package document_test

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/pitercoding/aktenlens/backend/internal/auth"
	"github.com/pitercoding/aktenlens/backend/internal/document"
	"github.com/pitercoding/aktenlens/backend/internal/tenant"
)

// reprocess sends POST /api/v1/documents/{id}/reprocess. An empty token means no cookie.
func (a apiWorld) reprocess(id, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/documents/"+id+"/reprocess", nil)
	if token != "" {
		req.Header.Set("Cookie", auth.SessionCookieName+"="+token)
	}

	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)

	return rec
}

// fail puts a document where a permanent failure leaves it.
func (a apiWorld) fail(t *testing.T, id string) {
	t.Helper()

	exec(t, a.pool, `UPDATE documents SET status = 'failed' WHERE id = $1`, uuid.MustParse(id))
	exec(t, a.pool, `UPDATE jobs SET status = 'dead', attempts = 5, last_error = 'boom' WHERE document_id = $1`, uuid.MustParse(id))
}

func TestReprocessEndpoint(t *testing.T) {
	t.Run("an admin gets 202 and the document back at the start", func(t *testing.T) {
		a := newAPIWorld(t)
		carol := a.addMember(t, "carol@example.com", tenant.RoleMember)
		dave := a.addMember(t, "dave@example.com", tenant.RoleAdmin)
		id := a.uploadAs(t, carol, pdf("carol"))
		a.fail(t, id)

		rec := a.reprocess(id, dave)

		requireStatus(t, rec, http.StatusAccepted)
		got := decode(t, rec)
		if got["id"] != id || got["status"] != "uploaded" {
			t.Fatalf("expected the document, uploaded again: %v", got)
		}
		// Same seven fields as everywhere else, and nothing internal.
		if len(got) != 7 {
			t.Fatalf("expected 7 fields, got %v", got)
		}
		// And the stored document agrees.
		if decode(t, a.get(id, a.token))["status"] != "uploaded" {
			t.Fatal("the stored status must be uploaded")
		}
	})

	t.Run("the owner can reprocess", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("alice"))
		a.fail(t, id)

		requireStatus(t, a.reprocess(id, a.token), http.StatusAccepted)
	})

	t.Run("a member gets 403, and the document stays failed", func(t *testing.T) {
		a := newAPIWorld(t)
		carol := a.addMember(t, "carol@example.com", tenant.RoleMember)
		id := a.uploadAs(t, carol, pdf("carol")) // her own upload does not matter
		a.fail(t, id)

		requireStatus(t, a.reprocess(id, carol), http.StatusForbidden)

		if decode(t, a.get(id, a.token))["status"] != "failed" {
			t.Fatal("the document must stay failed")
		}
	})

	t.Run("without a session it is unauthorized", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("alice"))
		a.fail(t, id)

		requireStatus(t, a.reprocess(id, ""), http.StatusUnauthorized)
	})

	t.Run("another tenant gets 404, the same as for an unknown id", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("secret"))
		a.fail(t, id)
		bob := a.signInAs(t, "bob@example.com") // owner of another tenant

		foreign := a.reprocess(id, bob)
		unknown := a.reprocess(uuid.NewString(), bob)

		requireStatus(t, foreign, http.StatusNotFound)
		requireStatus(t, unknown, http.StatusNotFound)
		if foreign.Body.String() != unknown.Body.String() {
			t.Fatalf("answers differ: %q vs %q", foreign.Body.String(), unknown.Body.String())
		}
		if decode(t, a.get(id, a.token))["status"] != "failed" {
			t.Fatal("the other tenant must not have touched the document")
		}
	})

	t.Run("an id that is not a UUID gets 404", func(t *testing.T) {
		a := newAPIWorld(t)

		requireStatus(t, a.reprocess("not-a-uuid", a.token), http.StatusNotFound)
	})

	t.Run("a document that is already waiting gets 409", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("alice")) // uploaded, job queued

		rec := a.reprocess(id, a.token)

		requireStatus(t, rec, http.StatusConflict)
		if !strings.Contains(rec.Body.String(), "already being processed") {
			t.Fatalf("the message should say why: %s", rec.Body.String())
		}
	})

	t.Run("a document that is not stuck gets 409 with another message", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("alice"))
		exec(t, a.pool, `UPDATE documents SET status = 'analyzed' WHERE id = $1`, uuid.MustParse(id))
		exec(t, a.pool, `UPDATE jobs SET status = 'succeeded' WHERE document_id = $1`, uuid.MustParse(id))

		rec := a.reprocess(id, a.token)

		requireStatus(t, rec, http.StatusConflict)
		if !strings.Contains(rec.Body.String(), "cannot be reprocessed") {
			t.Fatalf("the message should say why: %s", rec.Body.String())
		}
	})

	t.Run("a document whose analysis failed answers 202 with text_extracted", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("alice"))
		docID := uuid.MustParse(id)
		exec(t, a.pool, `INSERT INTO document_texts (document_id, tenant_id, content)
			SELECT id, tenant_id, 'SERVICE AGREEMENT' FROM documents WHERE id = $1`, docID)
		exec(t, a.pool, `UPDATE jobs SET status = 'succeeded' WHERE document_id = $1`, docID)
		exec(t, a.pool, `INSERT INTO jobs (tenant_id, document_id, kind, status, idempotency_key, attempts)
			SELECT tenant_id, id, 'analyze', 'dead', 'analyze:' || id::text, 5 FROM documents WHERE id = $1`, docID)
		exec(t, a.pool, `UPDATE documents SET status = 'failed' WHERE id = $1`, docID)

		rec := a.reprocess(id, a.token)

		requireStatus(t, rec, http.StatusAccepted)
		if got := decode(t, rec)["status"]; got != "text_extracted" {
			t.Fatalf("expected text_extracted in the answer, got %v", got)
		}
	})

	t.Run("asking twice: the second answer is 409", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("alice"))
		a.fail(t, id)

		requireStatus(t, a.reprocess(id, a.token), http.StatusAccepted)
		requireStatus(t, a.reprocess(id, a.token), http.StatusConflict)
	})

	t.Run("the request is audited in the database", func(t *testing.T) {
		a := newAPIWorld(t)
		id := a.uploadAs(t, a.token, pdf("alice"))
		a.fail(t, id)

		requireStatus(t, a.reprocess(id, a.token), http.StatusAccepted)

		if n := auditCount(t, a.pool, document.ActionReprocess, uuid.MustParse(id)); n != 1 {
			t.Fatalf("expected 1 audit entry, got %d", n)
		}
	})
}

func TestReprocessEndpointHidesInternalErrors(t *testing.T) {
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	// alwaysSignedIn is a member, and the fake service fails whatever the role.
	mux := http.NewServeMux()
	document.NewHandler(alwaysSignedIn{}, failingService{}).RegisterRoutes(mux)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/documents/"+uuid.NewString()+"/reprocess", nil)
	req.Header.Set("Cookie", auth.SessionCookieName+"=any")
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, req)

	requireStatus(t, rec, http.StatusInternalServerError)
	if strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Fatalf("an internal error leaked to the client: %s", rec.Body.String())
	}
}
