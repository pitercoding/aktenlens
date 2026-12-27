package document

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/platform"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/tenant"
)

// Audit log actions. The log keeps ids only, never a file name.
const (
	ActionUpload = "document.upload"
	ActionDelete = "document.delete"

	// ActionReprocess is written when an admin sends a document through the
	// pipeline again.
	ActionReprocess = "document.reprocess"
)

// ErrNotFound means there is no such document in the caller's tenant. A
// document of another tenant gives the same error: the caller must not be able
// to tell the two cases apart.
var ErrNotFound = errors.New("document: not found")

// DownloadURLTTL is how long a download link works. It is short on purpose: the
// link needs no login, so anyone who gets it can download until it expires.
const DownloadURLTTL = 2 * time.Minute

// Paging and search limits for List.
const (
	DefaultPageSize = 20
	MaxPageSize     = 100
	MaxQueryLength  = 100
)

// MaxDocuments is how many documents one tenant may keep. Sign-up is open, so
// without a cap one account could fill the storage and the database, which the
// daily AI budget does not prevent.
const MaxDocuments = 50

// ErrDocumentLimit means the tenant already keeps the most documents allowed.
var ErrDocumentLimit = errors.New("document: document limit reached")

// Errors for a List request that breaks the rules. The handler turns them into
// messages about the field.
var (
	ErrInvalidLimit  = errors.New("document: limit must be between 1 and 100")
	ErrInvalidStatus = errors.New("document: unknown status")
	ErrInvalidQuery  = errors.New("document: search text is too long")
	ErrInvalidType   = errors.New("document: unknown document type")
)

// validStatuses are the values allowed by the CHECK in migration 00003.
var validStatuses = []string{"uploaded", "text_extracted", "analyzed", "ready", "failed"}

// ErrDownloadUnsupported means the storage cannot give out download links (the
// local development storage). Only R2 can.
var ErrDownloadUnsupported = errors.New("document: this storage cannot give out download links")

// ErrForbidden means the caller may not do this to a document of their own
// tenant: a member deleting someone else's upload.
var ErrForbidden = errors.New("document: not allowed")

// Reprocess refusals. Both are for a document of the caller's own tenant, so
// the handler answers 409 Conflict.
var (
	// ErrInProgress means the document is already waiting for a worker or being
	// processed. Asking again is harmless, and it does nothing.
	ErrInProgress = errors.New("document: already being processed")

	// ErrNotReprocessable means the document is not stuck: it is ready, so there
	// is nothing to repair.
	ErrNotReprocessable = errors.New("document: cannot be reprocessed in its current status")
)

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

// Extraction is what the AI found in a document. It has only what a client may
// see: the raw answer of the model stays in the database, for us.
type Extraction struct {
	DocType string
	Parties []string
	// AmountCents and Currency come together, or are both nil.
	AmountCents *int64
	Currency    *string
	// The dates are "YYYY-MM-DD", or nil when the document does not say.
	StartDate        *string
	EndDate          *string
	NoticePeriodDays *int
	// Model is the AI model that answered.
	Model     string
	CreatedAt time.Time
}

// Detail is a document with its extraction. Extraction is nil until the
// document has been analyzed.
type Detail struct {
	Document
	Extraction *Extraction
}

// Service holds the document use cases.
type Service struct {
	pool         *pgxpool.Pool
	storage      storage.Storage
	tempDir      string
	maxDocuments int64
}

// Option customizes a Service.
type Option func(*Service)

// WithTempDir sets the folder for temporary upload files. The default is the
// system folder. Tests use it to check that nothing is left behind.
func WithTempDir(dir string) Option {
	return func(s *Service) { s.tempDir = dir }
}

// WithMaxDocuments replaces MaxDocuments. Tests use it to reach the limit with
// a few files.
func WithMaxDocuments(n int) Option {
	return func(s *Service) { s.maxDocuments = int64(n) }
}

func NewService(pool *pgxpool.Pool, st storage.Storage, opts ...Option) *Service {
	s := &Service{pool: pool, storage: st, maxDocuments: MaxDocuments}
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
//  3. Insert the row, the audit entry and the extract_text job in one transaction.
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

// GetDetail returns a document of the tenant with its extraction (nil if it has
// none yet). The document is read first with the tenant: for another tenant it
// is ErrNotFound, and the extraction is never looked up.
func (s *Service) GetDetail(ctx context.Context, tenantID, id uuid.UUID) (Detail, error) {
	doc, err := s.Get(ctx, tenantID, id)
	if err != nil {
		return Detail{}, err
	}

	// The extraction is tenant-scoped too, a second barrier.
	row, err := store.New(s.pool).GetExtraction(ctx, store.GetExtractionParams{TenantID: tenantID, DocumentID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Detail{Document: doc}, nil
	}
	if err != nil {
		return Detail{}, fmt.Errorf("document: get extraction: %w", err)
	}

	extraction, err := extractionFromRow(row)
	if err != nil {
		return Detail{}, err
	}

	return Detail{Document: doc, Extraction: &extraction}, nil
}

func extractionFromRow(row store.Extraction) (Extraction, error) {
	// An empty list stays an empty list ([]), never null.
	parties := []string{}
	if err := json.Unmarshal(row.Parties, &parties); err != nil {
		return Extraction{}, fmt.Errorf("document: read the parties: %w", err)
	}

	var notice *int
	if row.NoticePeriodDays != nil {
		n := int(*row.NoticePeriodDays)
		notice = &n
	}

	return Extraction{
		DocType:          row.DocType,
		Parties:          parties,
		AmountCents:      row.AmountCents,
		Currency:         row.Currency,
		StartDate:        formatDate(row.StartDate),
		EndDate:          formatDate(row.EndDate),
		NoticePeriodDays: notice,
		Model:            row.Model,
		CreatedAt:        row.CreatedAt,
	}, nil
}

// formatDate shows a date column as "YYYY-MM-DD", or nil for NULL.
func formatDate(t *time.Time) *string {
	if t == nil {
		return nil
	}

	s := t.Format("2006-01-02")

	return &s
}

// ListInput says which documents to list. Zero values mean "no filter" (and
// the default page size).
type ListInput struct {
	TenantID uuid.UUID
	Limit    int              // 0 means DefaultPageSize
	After    *platform.Cursor // nil means the first page
	Status   string           // "" means any status
	Query    string           // part of the file name, "" means any name

	// The filters below look at what the AI found, so a document that was not
	// analyzed yet never matches them.
	DocType       string     // one of analyze.DocTypes, "" means any type
	ExpiresAfter  *time.Time // the end date is later than this day
	ExpiresBefore *time.Time // the end date is earlier than this day
}

// Page is one page of documents, newest first. Next is nil on the last page.
type Page struct {
	Documents []Document
	Next      *platform.Cursor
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
	params := store.ListDocumentsParams{
		TenantID:      in.TenantID,
		RowLimit:      int32(limit) + 1,
		ExpiresAfter:  in.ExpiresAfter,
		ExpiresBefore: in.ExpiresBefore,
	}

	if in.DocType != "" {
		if !slices.Contains(analyze.DocTypes, in.DocType) {
			return Page{}, ErrInvalidType
		}
		params.DocType = &in.DocType
	}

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
		page.Next = &platform.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}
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

// Download is a temporary link to the file, straight from the storage.
type Download struct {
	URL       string
	ExpiresAt time.Time
}

// DownloadURL checks that the document belongs to the tenant and returns a
// short-lived link to its file. Any member of the tenant may download any of its
// documents, like they may read and list them.
//
// The file itself never passes through this server: the browser downloads it
// from the storage with the link.
func (s *Service) DownloadURL(ctx context.Context, tenantID, id uuid.UUID) (Download, error) {
	// Tenant-scoped: another tenant's document is ErrNotFound, and no link is made.
	doc, err := s.Get(ctx, tenantID, id)
	if err != nil {
		return Download{}, err
	}

	presigner, ok := s.storage.(storage.Presigner)
	if !ok {
		return Download{}, ErrDownloadUnsupported
	}

	// The key is always <tenant>/<document>: a CHECK in migration 00003 enforces
	// it, so there is no need to read it from the database.
	expires := time.Now().Add(DownloadURLTTL)

	link, err := presigner.PresignGet(ctx, storage.Key(tenantID, doc.ID), doc.Filename, DownloadURLTTL)
	if err != nil {
		return Download{}, fmt.Errorf("document: download link: %w", err)
	}

	return Download{URL: link, ExpiresAt: expires.UTC()}, nil
}

// DeleteInput says who deletes which document. All of it comes from the
// session and the URL, never from the request body.
type DeleteInput struct {
	TenantID uuid.UUID
	UserID   uuid.UUID
	Role     tenant.Role
	ID       uuid.UUID
}

// Delete removes a document. A member may delete their own uploads; an admin or
// an owner may delete any document of the tenant.
//
// The row goes first (in a transaction with its audit entry), then the file.
// If removing the file fails, the file is left without a row: that is logged
// and the delete still succeeds, because for the user the document is gone.
// The opposite order could leave a row whose file is missing, a broken document.
func (s *Service) Delete(ctx context.Context, in DeleteInput) error {
	// Fail closed: an unknown role can do nothing.
	if !in.Role.AtLeast(tenant.RoleMember) {
		return ErrForbidden
	}

	// Tenant-scoped, so another tenant's document is ErrNotFound, never
	// ErrForbidden: the caller must not learn that it exists.
	doc, err := s.Get(ctx, in.TenantID, in.ID)
	if err != nil {
		return err
	}

	if doc.UploadedBy != in.UserID && !in.Role.AtLeast(tenant.RoleAdmin) {
		return ErrForbidden
	}

	key, err := s.deleteRow(ctx, in)
	if err != nil {
		return err
	}

	s.removeOrphan(ctx, key)

	return nil
}

// deleteRow deletes the row and writes the audit entry in one transaction. It
// returns the storage key so the caller can delete the file.
func (s *Service) deleteRow(ctx context.Context, in DeleteInput) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("document: delete: %w", err)
	}
	// After a successful Commit, Rollback does nothing.
	defer func() { _ = tx.Rollback(ctx) }()

	q := store.New(tx)

	key, err := q.DeleteDocument(ctx, store.DeleteDocumentParams{TenantID: in.TenantID, ID: in.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		// Someone else deleted it between our check and now.
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("document: delete: %w", err)
	}

	err = q.CreateAuditEntry(ctx, store.CreateAuditEntryParams{
		TenantID: in.TenantID,
		UserID:   &in.UserID,
		Action:   ActionDelete,
		TargetID: &in.ID,
	})
	if err != nil {
		return "", fmt.Errorf("document: delete: audit: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("document: delete: %w", err)
	}

	return key, nil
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

	// Lock first, count after: otherwise two uploads could both see room for
	// one more document.
	if _, err := q.LockTenant(ctx, params.TenantID); err != nil {
		return store.Document{}, fmt.Errorf("lock tenant: %w", err)
	}
	kept, err := q.CountDocuments(ctx, params.TenantID)
	if err != nil {
		return store.Document{}, fmt.Errorf("count documents: %w", err)
	}
	if kept >= s.maxDocuments {
		return store.Document{}, ErrDocumentLimit
	}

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

	// The job that tells a worker to extract the text. It is created in the same
	// transaction: if it fails, the document and the audit entry are not saved
	// either, so a document never waits for a job that does not exist. The id is
	// new, so "already queued" cannot happen here and the answer is ignored.
	_, err = jobs.Enqueue(ctx, q, jobs.EnqueueInput{
		TenantID:   params.TenantID,
		DocumentID: row.ID,
		Kind:       jobs.KindExtractText,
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
		// The key is two random ids from our own database, so it is safe to log.
		// The file has to be removed by hand, so the key must be there.
		slog.ErrorContext(ctx, "document: could not remove the orphan file", "key", key, "error", err)
	}
}

func isDuplicate(err error) bool {
	var pgErr *pgconn.PgError

	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolation && pgErr.ConstraintName == duplicateContent
}

// ReprocessInput says who asks to reprocess which document. All of it comes from
// the session and the URL, never from the request body.
type ReprocessInput struct {
	TenantID uuid.UUID
	UserID   uuid.UUID
	Role     tenant.Role
	ID       uuid.UUID
}

// Reprocess sends a stuck document through the pipeline again. Only an admin or
// an owner may do it. It works from the step that is broken:
//
//   - "uploaded": the text extraction restarts (the job gave up, or the document
//     is older than the queue);
//   - "text_extracted": the analysis restarts (its job was given up on, or the
//     document reached this status before the analysis existed);
//   - "analyzed": the embeddings restart, for the same two reasons;
//   - "failed": it depends on where it failed, so that finished (and paid) work
//     is not done again. With an extraction saved, the embeddings failed: back to
//     "analyzed". With only the text, the analysis failed: back to
//     "text_extracted". With nothing, the extraction failed: back to "uploaded".
//
// The job row is restarted, not duplicated, so a document always has one job
// per kind and "its job is dead" is never about an older run. Everything
// happens in one transaction with the audit entry. Two simultaneous requests are
// safe: the second one waits for the row lock of the first, finds the job queued
// and answers ErrInProgress.
func (s *Service) Reprocess(ctx context.Context, in ReprocessInput) (Document, error) {
	// Fail closed: an unknown role can do nothing.
	if !in.Role.AtLeast(tenant.RoleMember) {
		return Document{}, ErrForbidden
	}

	// Tenant-scoped, so another tenant's document is ErrNotFound, never
	// ErrForbidden, and a member cannot use the 403 to find out what exists.
	if _, err := s.Get(ctx, in.TenantID, in.ID); err != nil {
		return Document{}, err
	}

	if !in.Role.AtLeast(tenant.RoleAdmin) {
		return Document{}, ErrForbidden
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Document{}, fmt.Errorf("document: reprocess: %w", err)
	}
	// After a successful Commit, Rollback does nothing.
	defer func() { _ = tx.Rollback(ctx) }()

	q := store.New(tx)

	// Read again inside the transaction: the status may have changed since Get.
	row, err := q.GetDocument(ctx, store.GetDocumentParams{TenantID: in.TenantID, ID: in.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Document{}, ErrNotFound
	}
	if err != nil {
		return Document{}, fmt.Errorf("document: reprocess: %w", err)
	}

	kind, err := reprocessKind(ctx, q, in, row.Status)
	if err != nil {
		return Document{}, err
	}

	if err := requeueJob(ctx, q, in, kind); err != nil {
		return Document{}, err
	}

	// Only a failed document changes status: one that is waiting stays where it is.
	if row.Status == "failed" {
		if err := resetFailed(ctx, q, in, kind); err != nil {
			return Document{}, err
		}
	}

	err = q.CreateAuditEntry(ctx, store.CreateAuditEntryParams{
		TenantID: in.TenantID,
		UserID:   &in.UserID,
		Action:   ActionReprocess,
		TargetID: &in.ID,
	})
	if err != nil {
		return Document{}, fmt.Errorf("document: reprocess: audit: %w", err)
	}

	row, err = q.GetDocument(ctx, store.GetDocumentParams{TenantID: in.TenantID, ID: in.ID})
	if err != nil {
		return Document{}, fmt.Errorf("document: reprocess: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Document{}, fmt.Errorf("document: reprocess: %w", err)
	}

	return fromRow(row), nil
}

// reprocessKind says which job a reprocess restarts, from the status of the
// document and (for a failed one) from whether its text was already saved.
// ErrNotReprocessable means the document is not stuck.
func reprocessKind(ctx context.Context, q *store.Queries, in ReprocessInput, status string) (string, error) {
	switch status {
	case "uploaded":
		return jobs.KindExtractText, nil
	case "text_extracted":
		return jobs.KindAnalyze, nil
	case "analyzed":
		return jobs.KindEmbed, nil
	case "failed":
		_, err := q.GetExtraction(ctx, store.GetExtractionParams{TenantID: in.TenantID, DocumentID: in.ID})
		if err == nil {
			return jobs.KindEmbed, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", fmt.Errorf("document: reprocess: %w", err)
		}

		hasText, err := q.HasDocumentText(ctx, store.HasDocumentTextParams{TenantID: in.TenantID, DocumentID: in.ID})
		if err != nil {
			return "", fmt.Errorf("document: reprocess: %w", err)
		}
		if hasText {
			return jobs.KindAnalyze, nil
		}

		return jobs.KindExtractText, nil
	default:
		return "", ErrNotReprocessable
	}
}

// resetFailed takes a failed document back to the step of the job that restarts.
func resetFailed(ctx context.Context, q *store.Queries, in ReprocessInput, kind string) error {
	var err error

	switch kind {
	case jobs.KindEmbed:
		_, err = q.ResetFailedEmbedding(ctx, store.ResetFailedEmbeddingParams{TenantID: in.TenantID, ID: in.ID})
	case jobs.KindAnalyze:
		_, err = q.ResetFailedAnalysis(ctx, store.ResetFailedAnalysisParams{TenantID: in.TenantID, ID: in.ID})
	default:
		_, err = q.ResetFailedDocument(ctx, store.ResetFailedDocumentParams{TenantID: in.TenantID, ID: in.ID})
	}
	if err != nil {
		return fmt.Errorf("document: reprocess: reset: %w", err)
	}

	return nil
}

// requeueJob makes sure the document has a queued job of this kind: it restarts
// a finished one, or creates one if there is none (a document from before the
// queue, or from before the analysis). A job that is already queued or running
// is ErrInProgress.
func requeueJob(ctx context.Context, q *store.Queries, in ReprocessInput, kind string) error {
	job := jobs.EnqueueInput{TenantID: in.TenantID, DocumentID: in.ID, Kind: kind}

	restarted, err := jobs.Requeue(ctx, q, job)
	if err != nil {
		return fmt.Errorf("document: reprocess: %w", err)
	}
	if restarted {
		return nil
	}

	created, err := jobs.Enqueue(ctx, q, job)
	if err != nil {
		return fmt.Errorf("document: reprocess: %w", err)
	}
	if !created {
		// The job exists and is not finished: someone else is on it.
		return ErrInProgress
	}

	return nil
}
