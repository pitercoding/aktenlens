package document

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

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

// Paging and search limits for List.
const (
	DefaultPageSize = 20
	MaxPageSize     = 100
	MaxQueryLength  = 100
)

// Errors for a List request that breaks the rules. The handler turns them into
// messages about the field.
var (
	ErrInvalidLimit  = errors.New("document: limit must be between 1 and 100")
	ErrInvalidStatus = errors.New("document: unknown status")
	ErrInvalidQuery  = errors.New("document: search text is too long")
)

// validStatuses are the values allowed by the CHECK in migration 00003.
var validStatuses = []string{"uploaded", "text_extracted", "analyzed", "ready", "failed"}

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

// ListInput says which documents to list. Zero values mean "no filter" (and
// the default page size).
type ListInput struct {
	TenantID uuid.UUID
	Limit    int     // 0 means DefaultPageSize
	After    *Cursor // nil means the first page
	Status   string  // "" means any status
	Query    string  // part of the file name, "" means any name
}

// Page is one page of documents, newest first. Next is nil on the last page.
type Page struct {
	Documents []Document
	Next      *Cursor
}

// List returns one page of the tenant's documents, newest first.
func (s *Service) List(ctx context.Context, in ListInput) (Page, error) {
	limit := in.Limit
	switch {
	case limit == 0:
		limit = DefaultPageSize
	case limit < 0 || limit > MaxPageSize:
		return Page{}, ErrInvalidLimit
	}

	// One extra row tells us whether there is a next page, without a COUNT.
	params := store.ListDocumentsParams{TenantID: in.TenantID, RowLimit: int32(limit) + 1}

	if in.Status != "" {
		if !slices.Contains(validStatuses, in.Status) {
			return Page{}, ErrInvalidStatus
		}
		params.Status = &in.Status
	}

	if query := strings.TrimSpace(in.Query); query != "" {
		if utf8.RuneCountInString(query) > MaxQueryLength {
			return Page{}, ErrInvalidQuery
		}
		pattern := containsPattern(query)
		params.FilenamePattern = &pattern
	}

	if in.After != nil {
		params.AfterCreatedAt = &in.After.CreatedAt
		params.AfterID = &in.After.ID
	}

	rows, err := store.New(s.pool).ListDocuments(ctx, params)
	if err != nil {
		return Page{}, fmt.Errorf("document: list: %w", err)
	}

	page := Page{Documents: make([]Document, 0, len(rows))}

	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		page.Next = &Cursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	for _, row := range rows {
		page.Documents = append(page.Documents, fromRow(row))
	}

	return page, nil
}

// likeEscaper escapes the three characters that mean something in a LIKE
// pattern. Postgres uses the backslash as the escape character by default.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// containsPattern turns the user's text into a "contains" pattern where
// everything is a plain character.
func containsPattern(text string) string {
	return "%" + likeEscaper.Replace(text) + "%"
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
