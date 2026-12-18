package document_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/document"
	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
	"github.com/pitercoding/aktenlens/backend/internal/store"
)

// recordingStorage wraps a real storage and remembers what happened to it, so
// tests can see which files exist and which were removed.
type recordingStorage struct {
	inner   storage.Storage
	failPut error // when set, every Put fails with it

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

func newWorld(t *testing.T) world {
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
		svc:      document.NewService(pool, st, document.WithTempDir(tempDir)),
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
