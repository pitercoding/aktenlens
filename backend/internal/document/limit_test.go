package document_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/document"
	"github.com/pitercoding/aktenlens/backend/internal/store"
)

func TestUploadDocumentLimit(t *testing.T) {
	ctx := context.Background()

	t.Run("refuses a document above the limit and keeps nothing of it", func(t *testing.T) {
		w := newWorld(t, document.WithMaxDocuments(2))
		for _, seed := range []string{"one", "two"} {
			if _, err := w.upload(pdf(seed), seed+".pdf"); err != nil {
				t.Fatalf("upload %s: %v", seed, err)
			}
		}

		_, err := w.upload(pdf("three"), "three.pdf")

		if !errors.Is(err, document.ErrDocumentLimit) {
			t.Fatalf("expected ErrDocumentLimit, got %v", err)
		}
		if w.storage.Count() != 2 || count(t, w.pool, "documents") != 2 || count(t, w.pool, "jobs") != 2 {
			t.Fatalf("the refused upload left something behind: %d file(s)", w.storage.Count())
		}
		requireNoTempFiles(t, w.tempDir)
	})

	t.Run("deleting a document makes room again", func(t *testing.T) {
		w := newWorld(t, document.WithMaxDocuments(1))
		first, err := w.upload(pdf("one"), "one.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		err = w.svc.Delete(ctx, document.DeleteInput{TenantID: w.tenantID, UserID: w.userID, Role: "owner", ID: first.ID})
		if err != nil {
			t.Fatalf("delete: %v", err)
		}

		if _, err := w.upload(pdf("two"), "two.pdf"); err != nil {
			t.Fatalf("there must be room after a delete: %v", err)
		}
	})

	t.Run("the documents of another tenant do not count", func(t *testing.T) {
		w := newWorld(t, document.WithMaxDocuments(1))
		other, err := store.New(w.pool).CreateTenant(ctx, "Other AG")
		if err != nil {
			t.Fatalf("create tenant: %v", err)
		}
		full := w
		full.tenantID = other.ID
		if _, err := full.upload(pdf("theirs"), "theirs.pdf"); err != nil {
			t.Fatalf("upload of the other tenant: %v", err)
		}

		if _, err := w.upload(pdf("ours"), "ours.pdf"); err != nil {
			t.Fatalf("another tenant used our limit: %v", err)
		}
	})

	t.Run("uploads at the same time never pass the limit", func(t *testing.T) {
		w := newWorld(t, document.WithMaxDocuments(3))

		var wg sync.WaitGroup
		for i := range 10 {
			wg.Go(func() {
				_, err := w.upload(pdf(strconv.Itoa(i)), "a.pdf")
				if err != nil && !errors.Is(err, document.ErrDocumentLimit) {
					t.Errorf("upload: %v", err)
				}
			})
		}
		wg.Wait()

		if n := count(t, w.pool, "documents"); n != 3 {
			t.Fatalf("expected 3 documents, got %d", n)
		}
	})
}

func TestUploadEndpointLimits(t *testing.T) {
	upload := func(t *testing.T, a apiWorld, seed string) int {
		t.Helper()
		body, ct := buildForm(t, formPart{"file", "a.pdf", pdf(seed)})

		return a.post(body, ct, a.token).Code
	}

	t.Run("too many uploads in a minute get 429 with Retry-After", func(t *testing.T) {
		a := newAPIWorld(t)
		for i := range document.UploadsPerMinute {
			if code := upload(t, a, strconv.Itoa(i)); code != http.StatusAccepted {
				t.Fatalf("upload %d: expected 202, got %d", i+1, code)
			}
		}

		body, ct := buildForm(t, formPart{"file", "a.pdf", pdf("one too many")})
		rec := a.post(body, ct, a.token)

		requireStatus(t, rec, http.StatusTooManyRequests)
		if seconds, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || seconds < 1 {
			t.Fatalf("expected Retry-After in seconds, got %q", rec.Header().Get("Retry-After"))
		}
	})

	t.Run("a full tenant gets 409 that says why", func(t *testing.T) {
		a := newAPIWorld(t)
		// Filled straight in the database: 50 uploads would hit the rate limit.
		_, err := a.pool.Exec(context.Background(), `
			WITH new AS (SELECT gen_random_uuid() AS id, n FROM generate_series(1, $3::int) AS n)
			INSERT INTO documents (id, tenant_id, uploaded_by, filename, storage_key, sha256, size_bytes)
			SELECT id, $1, $2, 'a.pdf', $1::uuid::text || '/' || id::text, sha256(n::text::bytea), 1 FROM new`,
			a.account.TenantID, a.account.UserID, document.MaxDocuments)
		if err != nil {
			t.Fatalf("fill the tenant: %v", err)
		}

		body, ct := buildForm(t, formPart{"file", "a.pdf", pdf("new")})
		rec := a.post(body, ct, a.token)

		requireStatus(t, rec, http.StatusConflict)
		want := fmt.Sprintf("a company can keep at most %d documents, delete one first", document.MaxDocuments)
		if got := decode(t, rec)["detail"]; got != want {
			t.Fatalf("expected %q, got %q", want, got)
		}
	})
}
