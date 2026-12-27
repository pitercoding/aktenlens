package document_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/document"
	"github.com/pitercoding/aktenlens/backend/internal/platform"
	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/tenant"
)

// recordingStorage wraps a real storage and remembers what happened to it, so
// tests can see which files exist and which were removed.
type recordingStorage struct {
	inner      storage.Storage
	failPut    error // when set, every Put fails with it
	failDelete error // when set, every Delete fails with it

	mu   sync.Mutex
	puts int
	keys map[string]bool // objects that exist right now
}

func newRecordingStorage() *recordingStorage {
	return &recordingStorage{inner: storage.NewMemory(), keys: make(map[string]bool)}
}

func (s *recordingStorage) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if s.failPut != nil {
		return s.failPut
	}
	if err := s.inner.Put(ctx, key, r, size); err != nil {
		return err
	}

	s.mu.Lock()
	s.puts++
	s.keys[key] = true
	s.mu.Unlock()

	return nil
}

func (s *recordingStorage) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	return s.inner.Open(ctx, key)
}

func (s *recordingStorage) Delete(ctx context.Context, key string) error {
	if s.failDelete != nil {
		return s.failDelete
	}
	if err := s.inner.Delete(ctx, key); err != nil {
		return err
	}

	s.mu.Lock()
	delete(s.keys, key)
	s.mu.Unlock()

	return nil
}

// Puts is how many files were stored in total.
func (s *recordingStorage) Puts() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.puts
}

// Count is how many files exist now.
func (s *recordingStorage) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.keys)
}

// world is a service on a fresh database, with one tenant and one user.
type world struct {
	svc      *document.Service
	pool     *pgxpool.Pool
	storage  *recordingStorage
	tempDir  string
	tenantID uuid.UUID
	userID   uuid.UUID
}

func newWorld(t *testing.T, opts ...document.Option) world {
	t.Helper()
	ctx := context.Background()

	pool := testdb.NewPool(t)
	q := store.New(pool)

	tenant, err := q.CreateTenant(ctx, "Acme GmbH")
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	user, err := q.CreateUser(ctx, store.CreateUserParams{Email: "alice@example.com", PasswordHash: "hash"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	st := newRecordingStorage()
	tempDir := t.TempDir()

	return world{
		svc:      document.NewService(pool, st, append([]document.Option{document.WithTempDir(tempDir)}, opts...)...),
		pool:     pool,
		storage:  st,
		tempDir:  tempDir,
		tenantID: tenant.ID,
		userID:   user.ID,
	}
}

// upload sends content as a file named filename, from this world's user.
func (w world) upload(content, filename string) (document.Document, error) {
	return w.svc.Upload(context.Background(), document.UploadInput{
		TenantID: w.tenantID,
		UserID:   w.userID,
		Filename: filename,
		Content:  strings.NewReader(content),
	})
}

// pdf returns the start of a PDF. A different seed is a different file.
func pdf(seed string) string { return "%PDF-1.4 " + seed }

func count(t *testing.T, pool *pgxpool.Pool, table string) int {
	t.Helper()

	// table is always a literal from this file, never outside input.
	var n int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}

	return n
}

func requireNoTempFiles(t *testing.T, dir string) {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read temp dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected the temporary folder to be empty, found %d file(s)", len(entries))
	}
}

func TestUpload(t *testing.T) {
	ctx := context.Background()

	t.Run("stores the file, the row and the audit entry", func(t *testing.T) {
		w := newWorld(t)
		content := pdf("contract")

		doc, err := w.upload(content, `C:\Users\me\contract.pdf`)
		if err != nil {
			t.Fatalf("upload: %v", err)
		}

		if doc.Filename != "contract.pdf" || doc.Status != "uploaded" ||
			doc.SizeBytes != int64(len(content)) || doc.UploadedBy != w.userID || len(doc.SHA256) != 32 {
			t.Fatalf("unexpected document: %+v", doc)
		}

		// The file is in the storage, under tenant/document, with the same bytes.
		rc, err := w.storage.Open(ctx, storage.Key(w.tenantID, doc.ID))
		if err != nil {
			t.Fatalf("the file must be stored: %v", err)
		}
		defer func() { _ = rc.Close() }()
		if got, _ := io.ReadAll(rc); !bytes.Equal(got, []byte(content)) {
			t.Fatalf("stored bytes differ: %q", got)
		}

		// The row is there, for this tenant.
		if _, err := store.New(w.pool).GetDocument(ctx, store.GetDocumentParams{TenantID: w.tenantID, ID: doc.ID}); err != nil {
			t.Fatalf("the row must exist: %v", err)
		}

		// One audit entry says who uploaded what (ids only).
		var action string
		var userID, targetID uuid.UUID
		err = w.pool.QueryRow(ctx, `SELECT action, user_id, target_id FROM audit_log`).Scan(&action, &userID, &targetID)
		if err != nil {
			t.Fatalf("the audit entry must exist: %v", err)
		}
		if action != "document.upload" || userID != w.userID || targetID != doc.ID {
			t.Fatalf("unexpected audit entry: %s %s %s", action, userID, targetID)
		}

		requireNoTempFiles(t, w.tempDir)
	})

	// The job is what tells the worker "this document needs its text extracted".
	t.Run("queues one extract_text job for the new document", func(t *testing.T) {
		w := newWorld(t)

		doc, err := w.upload(pdf("job"), "job.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}

		var tenantID, documentID uuid.UUID
		var kind, status string
		err = w.pool.QueryRow(ctx, `SELECT tenant_id, document_id, kind, status FROM jobs`).
			Scan(&tenantID, &documentID, &kind, &status)
		if err != nil {
			t.Fatalf("the job must exist (and be the only one): %v", err)
		}
		if tenantID != w.tenantID || documentID != doc.ID || kind != "extract_text" || status != "queued" {
			t.Fatalf("unexpected job: %s %s %s %s", tenantID, documentID, kind, status)
		}
	})

	t.Run("cleans the file name", func(t *testing.T) {
		w := newWorld(t)

		doc, err := w.upload(pdf("a"), "../../evil")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}

		if doc.Filename != "evil.pdf" {
			t.Fatalf("expected evil.pdf, got %q", doc.Filename)
		}
	})

	t.Run("the same file twice in one tenant is a duplicate", func(t *testing.T) {
		w := newWorld(t)
		if _, err := w.upload(pdf("same"), "first.pdf"); err != nil {
			t.Fatalf("first upload: %v", err)
		}

		_, err := w.upload(pdf("same"), "other-name.pdf") // same content, new name

		if !errors.Is(err, document.ErrDuplicate) {
			t.Fatalf("expected ErrDuplicate, got %v", err)
		}
		if n := count(t, w.pool, "documents"); n != 1 {
			t.Fatalf("expected 1 row, got %d", n)
		}
		if n := count(t, w.pool, "audit_log"); n != 1 {
			t.Fatalf("a refused upload must not write an audit entry, got %d entries", n)
		}
		if n := count(t, w.pool, "jobs"); n != 1 {
			t.Fatalf("a refused upload must not queue a job, got %d jobs", n)
		}
		// Both files were stored, but the second one was removed again.
		if w.storage.Puts() != 2 || w.storage.Count() != 1 {
			t.Fatalf("expected 2 puts and 1 file left, got %d puts and %d files", w.storage.Puts(), w.storage.Count())
		}
		requireNoTempFiles(t, w.tempDir)
	})

	t.Run("another tenant can upload the same file", func(t *testing.T) {
		w := newWorld(t)
		q := store.New(w.pool)
		other, err := q.CreateTenant(ctx, "Other GmbH")
		if err != nil {
			t.Fatalf("create tenant: %v", err)
		}

		if _, err := w.upload(pdf("shared"), "a.pdf"); err != nil {
			t.Fatalf("tenant A: %v", err)
		}
		_, err = w.svc.Upload(ctx, document.UploadInput{
			TenantID: other.ID, UserID: w.userID, Filename: "a.pdf", Content: strings.NewReader(pdf("shared")),
		})
		if err != nil {
			t.Fatalf("tenant B must be able to upload the same content: %v", err)
		}
	})

	t.Run("a file that is not valid never reaches the storage", func(t *testing.T) {
		w := newWorld(t)

		bad := map[string]struct {
			content string
			want    error
		}{
			"not a PDF": {"just some text", document.ErrNotPDF},
			"empty":     {"", document.ErrEmptyFile},
			"too large": {"%PDF-" + strings.Repeat("x", document.MaxFileSize), document.ErrTooLarge},
		}
		for name, tc := range bad {
			if _, err := w.upload(tc.content, "file.pdf"); !errors.Is(err, tc.want) {
				t.Errorf("%s: expected %v, got %v", name, tc.want, err)
			}
		}

		if w.storage.Puts() != 0 || count(t, w.pool, "documents") != 0 || count(t, w.pool, "audit_log") != 0 {
			t.Fatal("nothing may be stored, saved or logged for an invalid file")
		}
		requireNoTempFiles(t, w.tempDir)
	})

	// The row, the audit entry and the job are saved in one transaction. If the
	// job cannot be saved, none of them may stay: a document without its job
	// would sit as "uploaded" forever. Here the jobs table is removed to make
	// the enqueue fail for real.
	t.Run("a job failure saves no row and no audit entry, and removes the file", func(t *testing.T) {
		w := newWorld(t)
		if _, err := w.pool.Exec(ctx, `DROP TABLE jobs`); err != nil {
			t.Fatalf("drop jobs: %v", err)
		}

		_, err := w.upload(pdf("x"), "a.pdf")

		if err == nil {
			t.Fatal("the upload must fail when the job cannot be queued")
		}
		if errors.Is(err, document.ErrDuplicate) {
			t.Fatal("a job failure is not a duplicate")
		}
		if count(t, w.pool, "documents") != 0 || count(t, w.pool, "audit_log") != 0 {
			t.Fatal("no row and no audit entry may exist")
		}
		if w.storage.Count() != 0 {
			t.Fatalf("the stored file must be removed, %d left", w.storage.Count())
		}
		requireNoTempFiles(t, w.tempDir)
	})

	t.Run("a storage failure saves no row and no audit entry", func(t *testing.T) {
		w := newWorld(t)
		boom := errors.New("disk full")
		w.storage.failPut = boom

		_, err := w.upload(pdf("x"), "a.pdf")

		if !errors.Is(err, boom) {
			t.Fatalf("expected the storage error, got %v", err)
		}
		if errors.Is(err, document.ErrDuplicate) {
			t.Fatal("a storage failure is not a duplicate")
		}
		if count(t, w.pool, "documents") != 0 || count(t, w.pool, "audit_log") != 0 {
			t.Fatal("no row and no audit entry may exist")
		}
		requireNoTempFiles(t, w.tempDir)
	})

	// Two requests with the same file at the same time. The database decides:
	// one wins, the others get a duplicate, and their files are removed.
	t.Run("simultaneous uploads of one file save it only once", func(t *testing.T) {
		w := newWorld(t)
		const attempts = 5

		var wg sync.WaitGroup
		results := make(chan error, attempts)
		for range attempts {
			wg.Add(1)
			go func() {
				defer wg.Done()

				_, err := w.upload(pdf("race"), "race.pdf")
				results <- err
			}()
		}
		wg.Wait()
		close(results)

		succeeded, duplicates := 0, 0
		for err := range results {
			switch {
			case err == nil:
				succeeded++
			case errors.Is(err, document.ErrDuplicate):
				duplicates++
			default:
				t.Fatalf("unexpected error: %v", err)
			}
		}

		if succeeded != 1 || duplicates != attempts-1 {
			t.Fatalf("expected 1 success and %d duplicates, got %d and %d", attempts-1, succeeded, duplicates)
		}
		if count(t, w.pool, "documents") != 1 || count(t, w.pool, "audit_log") != 1 || w.storage.Count() != 1 {
			t.Fatalf("expected 1 row, 1 audit entry and 1 file, got %d, %d and %d",
				count(t, w.pool, "documents"), count(t, w.pool, "audit_log"), w.storage.Count())
		}
		requireNoTempFiles(t, w.tempDir)
	})
}

func TestGet(t *testing.T) {
	ctx := context.Background()

	t.Run("returns a document of the tenant", func(t *testing.T) {
		w := newWorld(t)
		uploaded, err := w.upload(pdf("contract"), "contract.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}

		got, err := w.svc.Get(ctx, w.tenantID, uploaded.ID)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if got.ID != uploaded.ID || got.Filename != "contract.pdf" || got.Status != "uploaded" {
			t.Fatalf("unexpected document: %+v", got)
		}
	})

	t.Run("a document of another tenant is not found", func(t *testing.T) {
		w := newWorld(t)
		uploaded, err := w.upload(pdf("secret"), "secret.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		other, err := store.New(w.pool).CreateTenant(ctx, "Other GmbH")
		if err != nil {
			t.Fatalf("create tenant: %v", err)
		}

		// The id is right, but the tenant is not the owner's.
		_, err = w.svc.Get(ctx, other.ID, uploaded.ID)

		if !errors.Is(err, document.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("an unknown id is not found", func(t *testing.T) {
		w := newWorld(t)

		_, err := w.svc.Get(ctx, w.tenantID, uuid.New())

		if !errors.Is(err, document.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})
}

// uploadN uploads n different PDFs named doc-00.pdf, doc-01.pdf, ... in this
// order, so the last one is the newest.
func (w world) uploadN(t *testing.T, n int) []document.Document {
	t.Helper()

	docs := make([]document.Document, 0, n)
	for i := range n {
		d, err := w.upload(pdf(fmt.Sprint(i)), fmt.Sprintf("doc-%02d.pdf", i))
		if err != nil {
			t.Fatalf("upload %d: %v", i, err)
		}
		docs = append(docs, d)
	}

	return docs
}

func filenames(docs []document.Document) []string {
	names := make([]string, 0, len(docs))
	for _, d := range docs {
		names = append(names, d.Filename)
	}

	return names
}

func TestList(t *testing.T) {
	ctx := context.Background()

	t.Run("newest first, and the cursor walks to the end", func(t *testing.T) {
		w := newWorld(t)
		w.uploadN(t, 5)

		var (
			got   []string
			after *platform.Cursor
			pages int
		)
		for {
			page, err := w.svc.List(ctx, document.ListInput{TenantID: w.tenantID, Limit: 2, After: after})
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			pages++
			got = append(got, filenames(page.Documents)...)

			if page.Next == nil {
				break
			}
			after = page.Next

			if pages > 10 {
				t.Fatal("the cursor never ends")
			}
		}

		want := []string{"doc-04.pdf", "doc-03.pdf", "doc-02.pdf", "doc-01.pdf", "doc-00.pdf"}
		if !slices.Equal(got, want) {
			t.Fatalf("expected %v, got %v", want, got)
		}
		if pages != 3 {
			t.Fatalf("expected 3 pages (2+2+1), got %d", pages)
		}
	})

	t.Run("a full last page has no next cursor", func(t *testing.T) {
		w := newWorld(t)
		w.uploadN(t, 2)

		page, err := w.svc.List(ctx, document.ListInput{TenantID: w.tenantID, Limit: 2})
		if err != nil {
			t.Fatalf("list: %v", err)
		}

		if len(page.Documents) != 2 || page.Next != nil {
			t.Fatalf("expected 2 documents and no cursor, got %d and %v", len(page.Documents), page.Next)
		}
	})

	t.Run("an empty list is empty, not nil", func(t *testing.T) {
		w := newWorld(t)

		page, err := w.svc.List(ctx, document.ListInput{TenantID: w.tenantID})
		if err != nil {
			t.Fatalf("list: %v", err)
		}

		if page.Documents == nil || len(page.Documents) != 0 || page.Next != nil {
			t.Fatalf("expected an empty, non-nil list, got %+v", page)
		}
	})

	t.Run("the default page size is 20", func(t *testing.T) {
		w := newWorld(t)
		w.uploadN(t, document.DefaultPageSize+1)

		page, err := w.svc.List(ctx, document.ListInput{TenantID: w.tenantID})
		if err != nil {
			t.Fatalf("list: %v", err)
		}

		if len(page.Documents) != document.DefaultPageSize || page.Next == nil {
			t.Fatalf("expected %d documents and a cursor, got %d and %v",
				document.DefaultPageSize, len(page.Documents), page.Next)
		}
	})

	t.Run("another tenant sees nothing", func(t *testing.T) {
		w := newWorld(t)
		w.uploadN(t, 3)
		other, err := store.New(w.pool).CreateTenant(ctx, "Other GmbH")
		if err != nil {
			t.Fatalf("create tenant: %v", err)
		}

		page, err := w.svc.List(ctx, document.ListInput{TenantID: other.ID})
		if err != nil {
			t.Fatalf("list: %v", err)
		}

		if len(page.Documents) != 0 {
			t.Fatalf("expected nothing, got %v", filenames(page.Documents))
		}
	})

	t.Run("filters by status", func(t *testing.T) {
		w := newWorld(t)
		docs := w.uploadN(t, 3)
		if _, err := w.pool.Exec(ctx, "UPDATE documents SET status = 'ready' WHERE id = $1", docs[1].ID); err != nil {
			t.Fatalf("set status: %v", err)
		}

		ready, err := w.svc.List(ctx, document.ListInput{TenantID: w.tenantID, Status: "ready"})
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		uploaded, err := w.svc.List(ctx, document.ListInput{TenantID: w.tenantID, Status: "uploaded"})
		if err != nil {
			t.Fatalf("list: %v", err)
		}

		if !slices.Equal(filenames(ready.Documents), []string{"doc-01.pdf"}) {
			t.Fatalf("unexpected ready documents: %v", filenames(ready.Documents))
		}
		if !slices.Equal(filenames(uploaded.Documents), []string{"doc-02.pdf", "doc-00.pdf"}) {
			t.Fatalf("unexpected uploaded documents: %v", filenames(uploaded.Documents))
		}
	})

	t.Run("searches the file name, ignoring case", func(t *testing.T) {
		w := newWorld(t)
		for _, name := range []string{"Invoice-2026.pdf", "notes.pdf"} {
			if _, err := w.upload(pdf(name), name); err != nil {
				t.Fatalf("upload: %v", err)
			}
		}

		page, err := w.svc.List(ctx, document.ListInput{TenantID: w.tenantID, Query: " INVOICE "})
		if err != nil {
			t.Fatalf("list: %v", err)
		}

		if !slices.Equal(filenames(page.Documents), []string{"Invoice-2026.pdf"}) {
			t.Fatalf("unexpected result: %v", filenames(page.Documents))
		}
	})

	// In LIKE, % and _ are wildcards. A user who types them means the characters.
	t.Run("wildcards in the search are plain characters", func(t *testing.T) {
		w := newWorld(t)
		for _, name := range []string{"100%.pdf", "1000.pdf", "a_b.pdf", "axb.pdf"} {
			if _, err := w.upload(pdf(name), name); err != nil {
				t.Fatalf("upload: %v", err)
			}
		}

		for query, want := range map[string]string{"100%": "100%.pdf", "a_b": "a_b.pdf"} {
			page, err := w.svc.List(ctx, document.ListInput{TenantID: w.tenantID, Query: query})
			if err != nil {
				t.Fatalf("list %q: %v", query, err)
			}

			if !slices.Equal(filenames(page.Documents), []string{want}) {
				t.Fatalf("query %q: expected only %s, got %v", query, want, filenames(page.Documents))
			}
		}
	})

	t.Run("rejects bad input", func(t *testing.T) {
		w := newWorld(t)

		cases := []struct {
			name string
			in   document.ListInput
			want error
		}{
			{"negative limit", document.ListInput{Limit: -1}, document.ErrInvalidLimit},
			{"limit above the maximum", document.ListInput{Limit: document.MaxPageSize + 1}, document.ErrInvalidLimit},
			{"unknown status", document.ListInput{Status: "bogus"}, document.ErrInvalidStatus},
			{"search too long", document.ListInput{Query: strings.Repeat("a", document.MaxQueryLength+1)}, document.ErrInvalidQuery},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tc.in.TenantID = w.tenantID

				_, err := w.svc.List(ctx, tc.in)

				if !errors.Is(err, tc.want) {
					t.Fatalf("expected %v, got %v", tc.want, err)
				}
			})
		}
	})
}

// deleteAs deletes a document of this world's tenant as the given user and role.
func (w world) deleteAs(userID uuid.UUID, role tenant.Role, id uuid.UUID) error {
	return w.svc.Delete(context.Background(), document.DeleteInput{
		TenantID: w.tenantID,
		UserID:   userID,
		Role:     role,
		ID:       id,
	})
}

// otherUser creates a second user. Only the id matters: the role is passed to
// Delete directly.
func (w world) otherUser(t *testing.T) uuid.UUID {
	t.Helper()

	user, err := store.New(w.pool).CreateUser(context.Background(),
		store.CreateUserParams{Email: "bob@example.com", PasswordHash: "hash"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	return user.ID
}

// auditCount counts the audit entries for one action on one document.
func auditCount(t *testing.T, pool *pgxpool.Pool, action string, target uuid.UUID) int {
	t.Helper()

	var n int
	err := pool.QueryRow(context.Background(),
		"SELECT count(*) FROM audit_log WHERE action = $1 AND target_id = $2", action, target).Scan(&n)
	if err != nil {
		t.Fatalf("count audit entries: %v", err)
	}

	return n
}

func TestDelete(t *testing.T) {
	ctx := context.Background()

	t.Run("a member deletes their own upload: row, file and an audit entry", func(t *testing.T) {
		w := newWorld(t)
		doc, err := w.upload(pdf("mine"), "mine.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}

		if err := w.deleteAs(w.userID, tenant.RoleMember, doc.ID); err != nil {
			t.Fatalf("delete: %v", err)
		}

		if _, err := w.svc.Get(ctx, w.tenantID, doc.ID); !errors.Is(err, document.ErrNotFound) {
			t.Fatalf("the document must be gone, got %v", err)
		}
		if w.storage.Count() != 0 {
			t.Fatalf("the file must be gone, %d left", w.storage.Count())
		}
		if n := auditCount(t, w.pool, document.ActionDelete, doc.ID); n != 1 {
			t.Fatalf("expected 1 audit entry, got %d", n)
		}
	})

	// The right to erasure: nothing about the document may stay, and that
	// includes its job.
	t.Run("deleting a document also removes its job", func(t *testing.T) {
		w := newWorld(t)
		doc, err := w.upload(pdf("gone"), "gone.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		if n := count(t, w.pool, "jobs"); n != 1 {
			t.Fatalf("expected 1 job before the delete, got %d", n)
		}

		if err := w.deleteAs(w.userID, tenant.RoleMember, doc.ID); err != nil {
			t.Fatalf("delete: %v", err)
		}

		if n := count(t, w.pool, "jobs"); n != 0 {
			t.Fatalf("expected no job after the delete, got %d", n)
		}
	})

	t.Run("a member cannot delete someone else's upload", func(t *testing.T) {
		w := newWorld(t)
		doc, err := w.upload(pdf("alice"), "alice.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		bob := w.otherUser(t)

		err = w.deleteAs(bob, tenant.RoleMember, doc.ID)

		if !errors.Is(err, document.ErrForbidden) {
			t.Fatalf("expected ErrForbidden, got %v", err)
		}
		// Nothing changed.
		if _, err := w.svc.Get(ctx, w.tenantID, doc.ID); err != nil {
			t.Fatalf("the document must survive: %v", err)
		}
		if w.storage.Count() != 1 {
			t.Fatalf("the file must survive, %d stored", w.storage.Count())
		}
		if n := auditCount(t, w.pool, document.ActionDelete, doc.ID); n != 0 {
			t.Fatalf("a refused delete must leave no audit entry, got %d", n)
		}
	})

	for _, role := range []tenant.Role{tenant.RoleAdmin, tenant.RoleOwner} {
		t.Run(string(role)+" deletes any upload of the tenant", func(t *testing.T) {
			w := newWorld(t)
			doc, err := w.upload(pdf("alice"), "alice.pdf")
			if err != nil {
				t.Fatalf("upload: %v", err)
			}
			boss := w.otherUser(t)

			if err := w.deleteAs(boss, role, doc.ID); err != nil {
				t.Fatalf("delete: %v", err)
			}

			if _, err := w.svc.Get(ctx, w.tenantID, doc.ID); !errors.Is(err, document.ErrNotFound) {
				t.Fatalf("the document must be gone, got %v", err)
			}
		})
	}

	t.Run("an unknown role deletes nothing, not even its own upload", func(t *testing.T) {
		w := newWorld(t)
		doc, err := w.upload(pdf("mine"), "mine.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}

		err = w.deleteAs(w.userID, tenant.Role("hacker"), doc.ID)

		if !errors.Is(err, document.ErrForbidden) {
			t.Fatalf("expected ErrForbidden, got %v", err)
		}
	})

	t.Run("a document of another tenant is not found, even for an owner", func(t *testing.T) {
		w := newWorld(t)
		doc, err := w.upload(pdf("secret"), "secret.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		other, err := store.New(w.pool).CreateTenant(ctx, "Other GmbH")
		if err != nil {
			t.Fatalf("create tenant: %v", err)
		}

		err = w.svc.Delete(ctx, document.DeleteInput{
			TenantID: other.ID, UserID: uuid.New(), Role: tenant.RoleOwner, ID: doc.ID,
		})

		if !errors.Is(err, document.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
		if _, err := w.svc.Get(ctx, w.tenantID, doc.ID); err != nil {
			t.Fatalf("the document must survive: %v", err)
		}
		if w.storage.Count() != 1 {
			t.Fatalf("the file must survive, %d stored", w.storage.Count())
		}
	})

	t.Run("an unknown id is not found", func(t *testing.T) {
		w := newWorld(t)

		err := w.deleteAs(w.userID, tenant.RoleOwner, uuid.New())

		if !errors.Is(err, document.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("a storage failure is logged and the delete still succeeds", func(t *testing.T) {
		var logs bytes.Buffer
		log.SetOutput(&logs)
		t.Cleanup(func() { log.SetOutput(os.Stderr) })

		w := newWorld(t)
		doc, err := w.upload(pdf("mine"), "mine.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		w.storage.failDelete = errors.New("disk on fire")

		if err := w.deleteAs(w.userID, tenant.RoleMember, doc.ID); err != nil {
			t.Fatalf("the delete must succeed, got %v", err)
		}

		// The row is gone: the document no longer exists for the user.
		if _, err := w.svc.Get(ctx, w.tenantID, doc.ID); !errors.Is(err, document.ErrNotFound) {
			t.Fatalf("the document must be gone, got %v", err)
		}
		// The orphan file is in the log, by key (two ids, no personal data).
		if !strings.Contains(logs.String(), storage.Key(w.tenantID, doc.ID)) {
			t.Fatalf("expected the orphan key in the log, got %q", logs.String())
		}
	})

	t.Run("the same file can be uploaded again after a delete", func(t *testing.T) {
		w := newWorld(t)
		doc, err := w.upload(pdf("again"), "again.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		if err := w.deleteAs(w.userID, tenant.RoleMember, doc.ID); err != nil {
			t.Fatalf("delete: %v", err)
		}

		if _, err := w.upload(pdf("again"), "again.pdf"); err != nil {
			t.Fatalf("a deleted file must be uploadable again, got %v", err)
		}
	})
}

// presigningStorage is a storage that can give out download links. The link is
// fake, and the call is recorded so tests can see what the service asked for.
type presigningStorage struct {
	storage.Storage
	err error // when set, PresignGet fails with it

	calls    int
	key      string
	filename string
	ttl      time.Duration
}

func (p *presigningStorage) PresignGet(_ context.Context, key, filename string, ttl time.Duration) (string, error) {
	p.calls++
	p.key, p.filename, p.ttl = key, filename, ttl

	if p.err != nil {
		return "", p.err
	}

	return "https://files.example/" + key + "?sig=abc", nil
}

func TestDownloadURL(t *testing.T) {
	ctx := context.Background()

	// newPresigning returns a service on this world's database that uses a
	// storage with download links, and a document already uploaded through it.
	newPresigning := func(t *testing.T) (w world, svc *document.Service, ps *presigningStorage, doc document.Document) {
		t.Helper()

		w = newWorld(t)
		ps = &presigningStorage{Storage: storage.NewMemory()}
		svc = document.NewService(w.pool, ps, document.WithTempDir(w.tempDir))

		doc, err := svc.Upload(ctx, document.UploadInput{
			TenantID: w.tenantID, UserID: w.userID, Filename: "contract.pdf", Content: strings.NewReader(pdf("x")),
		})
		if err != nil {
			t.Fatalf("upload: %v", err)
		}

		return w, svc, ps, doc
	}

	t.Run("gives a short-lived link for a document of the tenant", func(t *testing.T) {
		w, svc, ps, doc := newPresigning(t)

		before := time.Now()
		got, err := svc.DownloadURL(ctx, w.tenantID, doc.ID)
		after := time.Now()
		if err != nil {
			t.Fatalf("download url: %v", err)
		}

		key := storage.Key(w.tenantID, doc.ID)
		if got.URL != "https://files.example/"+key+"?sig=abc" {
			t.Fatalf("unexpected link: %q", got.URL)
		}
		if ps.key != key || ps.filename != "contract.pdf" || ps.ttl != document.DownloadURLTTL {
			t.Fatalf("the storage was asked for %q %q %v", ps.key, ps.filename, ps.ttl)
		}
		// The expiry is announced as "now plus the lifetime".
		if got.ExpiresAt.Before(before.Add(document.DownloadURLTTL)) || got.ExpiresAt.After(after.Add(document.DownloadURLTTL)) {
			t.Fatalf("unexpected expiry %v", got.ExpiresAt)
		}
	})

	t.Run("a document of another tenant is not found and no link is made", func(t *testing.T) {
		w, svc, ps, doc := newPresigning(t)
		other, err := store.New(w.pool).CreateTenant(ctx, "Other GmbH")
		if err != nil {
			t.Fatalf("create tenant: %v", err)
		}

		_, err = svc.DownloadURL(ctx, other.ID, doc.ID)

		if !errors.Is(err, document.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
		if ps.calls != 0 {
			t.Fatalf("no link must be made, the storage was called %d times", ps.calls)
		}
	})

	t.Run("an unknown id is not found", func(t *testing.T) {
		w, svc, _, _ := newPresigning(t)

		_, err := svc.DownloadURL(ctx, w.tenantID, uuid.New())

		if !errors.Is(err, document.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("a storage without links says so", func(t *testing.T) {
		w := newWorld(t) // its storage cannot presign
		doc, err := w.upload(pdf("x"), "contract.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}

		_, err = w.svc.DownloadURL(ctx, w.tenantID, doc.ID)

		if !errors.Is(err, document.ErrDownloadUnsupported) {
			t.Fatalf("expected ErrDownloadUnsupported, got %v", err)
		}
	})

	t.Run("a storage failure is an error, not a 404", func(t *testing.T) {
		w, svc, ps, doc := newPresigning(t)
		ps.err = errors.New("signing failed")

		_, err := svc.DownloadURL(ctx, w.tenantID, doc.ID)

		if err == nil || errors.Is(err, document.ErrNotFound) || errors.Is(err, document.ErrDownloadUnsupported) {
			t.Fatalf("expected a plain error, got %v", err)
		}
	})
}

func TestGetDetail(t *testing.T) {
	ctx := context.Background()

	t.Run("a document with no extraction has none", func(t *testing.T) {
		w := newWorld(t)
		doc, err := w.upload(pdf("plain"), "plain.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}

		got, err := w.svc.GetDetail(ctx, w.tenantID, doc.ID)
		if err != nil || got.ID != doc.ID || got.Extraction != nil {
			t.Fatalf("expected the document and no extraction, got %+v (err %v)", got, err)
		}
	})

	t.Run("an analyzed document has its extraction, with the dates as text", func(t *testing.T) {
		w := newWorld(t)
		doc, err := w.upload(pdf("analyzed"), "analyzed.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		exec(t, w.pool, `INSERT INTO extractions
			(document_id, tenant_id, doc_type, parties, amount_cents, currency, start_date, end_date, notice_period_days, raw, model)
			SELECT id, tenant_id, 'invoice', '["Acme GmbH"]', 5000, 'EUR', '2026-03-01', NULL, NULL, '{}', 'fake-model'
			FROM documents WHERE id = $1`, doc.ID)

		got, err := w.svc.GetDetail(ctx, w.tenantID, doc.ID)
		if err != nil || got.Extraction == nil {
			t.Fatalf("expected an extraction, got %+v (err %v)", got, err)
		}

		e := got.Extraction
		if e.DocType != "invoice" || len(e.Parties) != 1 || e.Parties[0] != "Acme GmbH" ||
			e.AmountCents == nil || *e.AmountCents != 5000 || e.Currency == nil || *e.Currency != "EUR" ||
			e.StartDate == nil || *e.StartDate != "2026-03-01" || e.EndDate != nil || e.NoticePeriodDays != nil ||
			e.Model != "fake-model" || e.CreatedAt.IsZero() {
			t.Fatalf("unexpected extraction: %+v", e)
		}
	})

	t.Run("another tenant finds nothing", func(t *testing.T) {
		w := newWorld(t)
		doc, err := w.upload(pdf("mine"), "mine.pdf")
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		other := newWorld(t)

		if _, err := other.svc.GetDetail(ctx, other.tenantID, doc.ID); !errors.Is(err, document.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("an unknown id is not found", func(t *testing.T) {
		w := newWorld(t)

		if _, err := w.svc.GetDetail(ctx, w.tenantID, uuid.New()); !errors.Is(err, document.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})
}
