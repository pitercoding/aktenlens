package document

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/storage"
	"github.com/pitercoding/aktenlens/backend/internal/store"
)

// ActionUpload is the audit log action for an upload.
const ActionUpload = "document.upload"

// ErrNotFound means there is no such document in the caller's tenant. A
// document of another tenant gives the same error: the caller must not be able
// to tell the two cases apart.
var ErrNotFound = errors.New("document: not found")

// ErrDuplicate means the tenant already has a document with the same content
// (same SHA-256). To upload again, the other one must be deleted first.
var ErrDuplicate = errors.New("document: this file was already uploaded")

// Postgres error code for unique_violation, and the constraint that refuses
// the same content twice in one tenant (migration 00003).
const (
	uniqueViolation  = "23505"
	duplicateContent = "documents_tenant_sha256_key"
)

// Document is what the rest of the program sees. It has no storage key: that
// is an internal detail and must never reach the API.
type Document struct {
	ID         uuid.UUID
	Filename   string
	SizeBytes  int64
	SHA256     []byte
	Status     string
	UploadedBy uuid.UUID
	CreatedAt  time.Time
}

func fromRow(row store.Document) Document {
	return Document{
		ID:         row.ID,
		Filename:   row.Filename,
		SizeBytes:  row.SizeBytes,
		SHA256:     row.Sha256,
		Status:     row.Status,
		UploadedBy: row.UploadedBy,
		CreatedAt:  row.CreatedAt,
	}
}

// Service holds the document use cases.
type Service struct {
	pool    *pgxpool.Pool
	storage storage.Storage
	tempDir string
}

// Option customizes a Service.
type Option func(*Service)

// WithTempDir sets the folder for temporary upload files. The default is the
// system folder. Tests use it to check that nothing is left behind.
func WithTempDir(dir string) Option {
	return func(s *Service) { s.tempDir = dir }
}

func NewService(pool *pgxpool.Pool, st storage.Storage, opts ...Option) *Service {
	s := &Service{pool: pool, storage: st}
	for _, opt := range opts {
		opt(s)
	}

	return s
}

// UploadInput is one uploaded file. TenantID and UserID come from the
// authenticated session, never from the request.
type UploadInput struct {
	TenantID uuid.UUID
	UserID   uuid.UUID
	Filename string // as sent by the client, it is cleaned here
	Content  io.Reader
}

// Upload checks the file, stores it and saves its row, in this order:
//
//  1. Spool: nothing invalid goes further (not a PDF, empty, too large).
//  2. Put the file in the storage.
//  3. Insert the row and the audit entry in one transaction.
//
// The storage is not part of the database transaction, so if step 3 fails the
// file from step 2 is removed again. The worst case, a crash between the two,
// leaves a file with no row, which is harmless. The opposite (a row with no
// file) would be a broken document, and that cannot happen.
func (s *Service) Upload(ctx context.Context, in UploadInput) (Document, error) {
	spooled, err := Spool(in.Content, MaxFileSize, s.tempDir)
	if err != nil {
		return Document{}, err
	}
	defer func() { _ = spooled.Close() }()

	id := uuid.New()
	key := storage.Key(in.TenantID, id)

	content, err := spooled.Reader()
	if err != nil {
		return Document{}, err
	}
	if err := s.storage.Put(ctx, key, content, spooled.Size); err != nil {
		return Document{}, fmt.Errorf("document: store the file: %w", err)
	}

	row, err := s.save(ctx, store.CreateDocumentParams{
		ID:         id,
		TenantID:   in.TenantID,
		UploadedBy: in.UserID,
		Filename:   SanitizeFilename(in.Filename),
		StorageKey: key,
		Sha256:     spooled.SHA256,
		SizeBytes:  spooled.Size,
	})
	if err != nil {
		s.removeOrphan(ctx, key)

		if isDuplicate(err) {
			return Document{}, ErrDuplicate
		}

		return Document{}, fmt.Errorf("document: save: %w", err)
	}

	return fromRow(row), nil
}

// Get returns one document of the tenant. The query filters by tenant_id, so
// a document of another tenant is simply not found.
func (s *Service) Get(ctx context.Context, tenantID, id uuid.UUID) (Document, error) {
	row, err := store.New(s.pool).GetDocument(ctx, store.GetDocumentParams{TenantID: tenantID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Document{}, ErrNotFound
	}
	if err != nil {
		return Document{}, fmt.Errorf("document: get: %w", err)
	}

	return fromRow(row), nil
}

// save inserts the document and its audit entry in one transaction: both
// exist or neither does.
func (s *Service) save(ctx context.Context, params store.CreateDocumentParams) (store.Document, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return store.Document{}, err
	}
	// After a successful Commit, Rollback does nothing.
	defer func() { _ = tx.Rollback(ctx) }()

	q := store.New(tx)

	row, err := q.CreateDocument(ctx, params)
	if err != nil {
		return store.Document{}, err
	}

	err = q.CreateAuditEntry(ctx, store.CreateAuditEntryParams{
		TenantID: params.TenantID,
		UserID:   &params.UploadedBy,
		Action:   ActionUpload,
		TargetID: &row.ID,
	})
	if err != nil {
		return store.Document{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return store.Document{}, err
	}

	return row, nil
}

// removeOrphan deletes a file that has no row. It uses a fresh context: the
// request may have been canceled, and the cleanup still has to happen.
func (s *Service) removeOrphan(ctx context.Context, key string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()

	if err := s.storage.Delete(ctx, key); err != nil {
		// The key is two random ids, so it is safe to log.
		log.Printf("document: could not remove the orphan file %s: %v", key, err)
	}
}

func isDuplicate(err error) bool {
	var pgErr *pgconn.PgError

	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolation && pgErr.ConstraintName == duplicateContent
}
