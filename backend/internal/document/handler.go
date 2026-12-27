package document

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/pitercoding/aktenlens/backend/internal/auth"
	"github.com/pitercoding/aktenlens/backend/internal/platform"
)

const (
	// maxRequestBytes is the most we read from one upload request: the file
	// plus 1 MiB for the multipart boundaries and the other fields. The exact
	// 10 MiB limit of the file itself is checked by Spool.
	maxRequestBytes = MaxFileSize + 1<<20

	// maxFormParts stops a request with thousands of tiny fields from keeping
	// us busy while we look for the file.
	maxFormParts = 20

	// uploadTimeout is how long a client has to send the file. The server-wide
	// limits (15 s to read, 30 s to answer) are too short for 10 MiB on a slow
	// connection.
	uploadTimeout = 2 * time.Minute

	// fileField is the name of the form field that holds the file.
	fileField = "file"
)

// UploadsPerMinute is how many files one user may send in a minute. The tenant
// cap (MaxDocuments) protects the storage; this one stops a loop that uploads
// and deletes. Every attempt counts.
const UploadsPerMinute = 10

var errTooManyParts = errors.New("document: too many form fields")

// documentService is the part of Service the handler needs.
type documentService interface {
	Upload(ctx context.Context, in UploadInput) (Document, error)
	GetDetail(ctx context.Context, tenantID, id uuid.UUID) (Detail, error)
	List(ctx context.Context, in ListInput) (Page, error)
	Delete(ctx context.Context, in DeleteInput) error
	Reprocess(ctx context.Context, in ReprocessInput) (Document, error)
	DownloadURL(ctx context.Context, tenantID, id uuid.UUID) (Download, error)
}

// authenticator is what RequireAuth needs. *auth.Service satisfies it.
type authenticator interface {
	Authenticate(ctx context.Context, token string) (auth.Account, error)
}

// Handler serves the document endpoints.
type Handler struct {
	authn   authenticator
	docs    documentService
	uploads *platform.Limiter
}

func NewHandler(authn authenticator, docs documentService) *Handler {
	return &Handler{authn: authn, docs: docs, uploads: platform.NewLimiter(UploadsPerMinute, time.Minute)}
}

// RegisterRoutes attaches the document routes to mux. Every route needs a
// session. Any member may upload; reprocessing is for admins and owners.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	signedIn := func(next http.HandlerFunc) http.Handler {
		return auth.RequireAuth(h.authn)(next)
	}

	mux.Handle("POST /api/v1/documents", signedIn(h.handleUpload))
	mux.Handle("GET /api/v1/documents", signedIn(h.handleList))
	mux.Handle("GET /api/v1/documents/{id}", signedIn(h.handleGet))
	mux.Handle("DELETE /api/v1/documents/{id}", signedIn(h.handleDelete))
	mux.Handle("GET /api/v1/documents/{id}/download", signedIn(h.handleDownload))
	mux.Handle("POST /api/v1/documents/{id}/reprocess", signedIn(h.handleReprocess))
}

// documentResponse is what the API shows about a document. There is no storage
// key and no tenant: the first is internal, the second is the caller's own.
type documentResponse struct {
	ID         uuid.UUID `json:"id"`
	Filename   string    `json:"filename"`
	SizeBytes  int64     `json:"size_bytes"`
	SHA256     string    `json:"sha256"`
	Status     string    `json:"status"`
	UploadedBy uuid.UUID `json:"uploaded_by"`
	CreatedAt  time.Time `json:"created_at"`
}

// extractionResponse is what the AI found. A field it did not find is null, so
// the client can tell "not in the document" from a field that is missing. There
// is no raw answer, no tenant and no document id (it is the one in the URL).
type extractionResponse struct {
	DocType          string    `json:"doc_type"`
	Parties          []string  `json:"parties"`
	AmountCents      *int64    `json:"amount_cents"`
	Currency         *string   `json:"currency"`
	StartDate        *string   `json:"start_date"`
	EndDate          *string   `json:"end_date"`
	NoticePeriodDays *int      `json:"notice_period_days"`
	Model            string    `json:"model"`
	CreatedAt        time.Time `json:"created_at"`
}

// documentDetailResponse is a document plus its extraction, which is null until
// the document is analyzed. Only the detail has it: a list page can have many
// documents, and the list stays light.
type documentDetailResponse struct {
	documentResponse
	Extraction *extractionResponse `json:"extraction"`
}

func toDetailResponse(d Detail) documentDetailResponse {
	out := documentDetailResponse{documentResponse: toResponse(d.Document)}

	if e := d.Extraction; e != nil {
		out.Extraction = &extractionResponse{
			DocType:          e.DocType,
			Parties:          e.Parties,
			AmountCents:      e.AmountCents,
			Currency:         e.Currency,
			StartDate:        e.StartDate,
			EndDate:          e.EndDate,
			NoticePeriodDays: e.NoticePeriodDays,
			Model:            e.Model,
			CreatedAt:        e.CreatedAt,
		}
	}

	return out
}

func toResponse(d Document) documentResponse {
	return documentResponse{
		ID:         d.ID,
		Filename:   d.Filename,
		SizeBytes:  d.SizeBytes,
		SHA256:     hex.EncodeToString(d.SHA256),
		Status:     d.Status,
		UploadedBy: d.UploadedBy,
		CreatedAt:  d.CreatedAt,
	}
}

// handleUpload receives one PDF in a multipart form (field "file") and answers
// 202 Accepted: the document is saved, and later phases process it.
func (h *Handler) handleUpload(w http.ResponseWriter, r *http.Request) {
	account, ok := auth.AccountFrom(r.Context())
	if !ok {
		// Cannot happen behind RequireAuth: fail closed.
		platform.WriteProblem(w, http.StatusUnauthorized, "authentication required")

		return
	}

	// Checked before the body is read, which is cheaper.
	if allowed, retryAfter := h.uploads.Allow(account.UserID.String()); !allowed {
		// Whole seconds, rounded up, never 0.
		w.Header().Set("Retry-After", strconv.Itoa(int(retryAfter/time.Second)+1))
		platform.WriteProblem(w, http.StatusTooManyRequests, "too many uploads, try again in a moment")

		return
	}

	extendDeadlines(r.Context(), w)

	// Never read more than the limit, whatever the client sends.
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)

	// MultipartReader streams the body: the file is never held in memory.
	reader, err := r.MultipartReader()
	if err != nil {
		platform.WriteProblem(w, http.StatusUnsupportedMediaType, "Content-Type must be multipart/form-data")

		return
	}

	part, err := nextFilePart(reader)
	if err != nil {
		writeFormError(w, err)

		return
	}

	doc, err := h.docs.Upload(r.Context(), UploadInput{
		// Who and where come from the session. Never from the form.
		TenantID: account.TenantID,
		UserID:   account.UserID,
		Filename: part.FileName(),
		Content:  part,
	})
	if err != nil {
		writeUploadError(r.Context(), w, err)

		return
	}

	platform.WriteJSON(w, http.StatusAccepted, toResponse(doc))
}

// handleGet shows one document of the caller's tenant. Every "no" is the same
// 404: a document that does not exist, one that belongs to another tenant and
// an id that is not even a UUID look identical from outside.
func (h *Handler) handleGet(w http.ResponseWriter, r *http.Request) {
	account, ok := auth.AccountFrom(r.Context())
	if !ok {
		// Cannot happen behind RequireAuth: fail closed.
		platform.WriteProblem(w, http.StatusUnauthorized, "authentication required")

		return
	}

	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		platform.WriteProblem(w, http.StatusNotFound, "document not found")

		return
	}

	// The tenant comes from the session, never from the request.
	doc, err := h.docs.GetDetail(r.Context(), account.TenantID, id)
	switch {
	case errors.Is(err, ErrNotFound):
		platform.WriteProblem(w, http.StatusNotFound, "document not found")

		return
	case err != nil:
		slog.ErrorContext(r.Context(), "document: get failed", "error", err)
		platform.WriteProblem(w, http.StatusInternalServerError, "an unexpected error occurred")

		return
	}

	platform.WriteJSON(w, http.StatusOK, toDetailResponse(doc))
}

// downloadResponse is a temporary link to the file. Browsers open it to
// download: it does not need the session cookie.
type downloadResponse struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// handleDownload answers with a short-lived link to the file. As in handleGet,
// a document of another tenant, an unknown id and a bad id are the same 404.
func (h *Handler) handleDownload(w http.ResponseWriter, r *http.Request) {
	account, ok := auth.AccountFrom(r.Context())
	if !ok {
		// Cannot happen behind RequireAuth: fail closed.
		platform.WriteProblem(w, http.StatusUnauthorized, "authentication required")

		return
	}

	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		platform.WriteProblem(w, http.StatusNotFound, "document not found")

		return
	}

	// The tenant comes from the session, never from the request.
	download, err := h.docs.DownloadURL(r.Context(), account.TenantID, id)

	switch {
	case err == nil:
		platform.WriteJSON(w, http.StatusOK, downloadResponse(download))
	case errors.Is(err, ErrNotFound):
		platform.WriteProblem(w, http.StatusNotFound, "document not found")
	case errors.Is(err, ErrDownloadUnsupported):
		platform.WriteProblem(w, http.StatusNotImplemented, "downloads are not available on this server")
	default:
		slog.ErrorContext(r.Context(), "document: download link failed", "error", err)
		platform.WriteProblem(w, http.StatusInternalServerError, "an unexpected error occurred")
	}
}

// handleDelete removes a document. It answers 204 with no body. As in handleGet,
// a document of another tenant, an unknown id and a bad id are all the same 404.
// Only a document of the caller's own tenant can answer 403.
func (h *Handler) handleDelete(w http.ResponseWriter, r *http.Request) {
	account, ok := auth.AccountFrom(r.Context())
	if !ok {
		// Cannot happen behind RequireAuth: fail closed.
		platform.WriteProblem(w, http.StatusUnauthorized, "authentication required")

		return
	}

	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		platform.WriteProblem(w, http.StatusNotFound, "document not found")

		return
	}

	// Who and where come from the session. Never from the request.
	err = h.docs.Delete(r.Context(), DeleteInput{
		TenantID: account.TenantID,
		UserID:   account.UserID,
		Role:     account.Role,
		ID:       id,
	})

	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, ErrNotFound):
		platform.WriteProblem(w, http.StatusNotFound, "document not found")
	case errors.Is(err, ErrForbidden):
		platform.WriteProblem(w, http.StatusForbidden, "you do not have permission to do this")
	default:
		slog.ErrorContext(r.Context(), "document: delete failed", "error", err)
		platform.WriteProblem(w, http.StatusInternalServerError, "an unexpected error occurred")
	}
}

// handleReprocess sends a stuck document through the pipeline again and answers
// 202 Accepted with the document: the work happens later, in the worker. As in
// handleGet, a document of another tenant, an unknown id and a bad id are all
// the same 404; only a document of the caller's own tenant can answer 403 or 409.
func (h *Handler) handleReprocess(w http.ResponseWriter, r *http.Request) {
	account, ok := auth.AccountFrom(r.Context())
	if !ok {
		// Cannot happen behind RequireAuth: fail closed.
		platform.WriteProblem(w, http.StatusUnauthorized, "authentication required")

		return
	}

	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		platform.WriteProblem(w, http.StatusNotFound, "document not found")

		return
	}

	// Who and where come from the session. Never from the request.
	doc, err := h.docs.Reprocess(r.Context(), ReprocessInput{
		TenantID: account.TenantID,
		UserID:   account.UserID,
		Role:     account.Role,
		ID:       id,
	})

	switch {
	case err == nil:
		platform.WriteJSON(w, http.StatusAccepted, toResponse(doc))
	case errors.Is(err, ErrNotFound):
		platform.WriteProblem(w, http.StatusNotFound, "document not found")
	case errors.Is(err, ErrForbidden):
		platform.WriteProblem(w, http.StatusForbidden, "you do not have permission to do this")
	case errors.Is(err, ErrInProgress):
		platform.WriteProblem(w, http.StatusConflict, "the document is already being processed")
	case errors.Is(err, ErrNotReprocessable):
		platform.WriteProblem(w, http.StatusConflict, "the document cannot be reprocessed in its current status")
	default:
		slog.ErrorContext(r.Context(), "document: reprocess failed", "error", err)
		platform.WriteProblem(w, http.StatusInternalServerError, "an unexpected error occurred")
	}
}

// Messages for the list parameters that can be wrong.
const (
	limitMessage  = "must be a whole number from 1 to 100"
	cursorMessage = "is not valid"
	statusMessage = "must be one of: uploaded, text_extracted, analyzed, ready, failed"
	queryMessage  = "must be at most 100 characters"
	typeMessage   = "must be one of: contract, invoice, employment, insurance, report, other"
	dateMessage   = "must be a date like 2027-01-31"
)

// listErrors maps the service's validation errors to the parameter and message
// the client sees.
var listErrors = []struct {
	err     error
	field   string
	message string
}{
	{ErrInvalidLimit, "limit", limitMessage},
	{ErrInvalidStatus, "status", statusMessage},
	{ErrInvalidQuery, "q", queryMessage},
	{ErrInvalidType, "type", typeMessage},
}

// handleList shows one page of the caller's documents, newest first. The query
// string is untrusted input: every wrong parameter answers 422 with its name.
func (h *Handler) handleList(w http.ResponseWriter, r *http.Request) {
	account, ok := auth.AccountFrom(r.Context())
	if !ok {
		// Cannot happen behind RequireAuth: fail closed.
		platform.WriteProblem(w, http.StatusUnauthorized, "authentication required")

		return
	}

	input, problems := parseListQuery(r.URL.Query())
	if len(problems) > 0 {
		platform.WriteValidationProblem(w, problems)

		return
	}

	// The tenant comes from the session, never from the request.
	input.TenantID = account.TenantID

	page, err := h.docs.List(r.Context(), input)
	if err != nil {
		for _, known := range listErrors {
			if errors.Is(err, known.err) {
				platform.WriteValidationProblem(w, map[string]string{known.field: known.message})

				return
			}
		}

		slog.ErrorContext(r.Context(), "document: list failed", "error", err)
		platform.WriteProblem(w, http.StatusInternalServerError, "an unexpected error occurred")

		return
	}

	platform.WriteJSON(w, http.StatusOK, toListResponse(page))
}

// parseListQuery reads limit, cursor and the dates. status, type and q are
// passed on as they are: the service validates them.
func parseListQuery(values url.Values) (ListInput, map[string]string) {
	var input ListInput

	problems := make(map[string]string)

	if raw := values.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			problems["limit"] = limitMessage
		} else {
			input.Limit = n
		}
	}

	if raw := values.Get("cursor"); raw != "" {
		cursor, err := platform.ParseCursor(raw)
		if err != nil {
			problems["cursor"] = cursorMessage
		} else {
			input.After = &cursor
		}
	}

	dates := []struct {
		name string
		into **time.Time
	}{
		{"expires_after", &input.ExpiresAfter},
		{"expires_before", &input.ExpiresBefore},
	}
	for _, d := range dates {
		raw := values.Get(d.name)
		if raw == "" {
			continue
		}
		// DateOnly is strict: "2027-02-30" and "2027-1-5" are refused.
		day, err := time.Parse(time.DateOnly, raw)
		if err != nil {
			problems[d.name] = dateMessage

			continue
		}
		*d.into = &day
	}

	input.Status = values.Get("status")
	input.DocType = values.Get("type")
	input.Query = values.Get("q")

	return input, problems
}

// listResponse is one page. next_cursor is null on the last page.
type listResponse struct {
	Items      []documentResponse `json:"items"`
	NextCursor *string            `json:"next_cursor"`
}

func toListResponse(page Page) listResponse {
	// make, not nil: an empty page must be [] in JSON, not null.
	out := listResponse{Items: make([]documentResponse, 0, len(page.Documents))}

	for _, d := range page.Documents {
		out.Items = append(out.Items, toResponse(d))
	}
	if page.Next != nil {
		next := page.Next.String()
		out.NextCursor = &next
	}

	return out
}

// extendDeadlines gives this request more time than the server-wide limits.
// The write deadline must grow too: it counts from the start of the request,
// so a slow upload would otherwise leave no time to answer.
func extendDeadlines(ctx context.Context, w http.ResponseWriter) {
	rc := http.NewResponseController(w)

	// ErrNotSupported happens with test recorders. A real server supports it.
	if err := rc.SetReadDeadline(time.Now().Add(uploadTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		slog.WarnContext(ctx, "document: could not extend the read deadline", "error", err)
	}
	if err := rc.SetWriteDeadline(time.Now().Add(uploadTimeout + 30*time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		slog.WarnContext(ctx, "document: could not extend the write deadline", "error", err)
	}
}

// nextFilePart skips the other fields (their content is discarded) and returns
// the first part that is a file named "file". Only that part is used.
func nextFilePart(reader *multipart.Reader) (*multipart.Part, error) {
	for range maxFormParts {
		part, err := reader.NextPart()
		if err != nil {
			return nil, err // io.EOF here means there was no file
		}

		// A form that was sent with no file chosen has an empty file name.
		if part.FormName() == fileField && part.FileName() != "" {
			return part, nil
		}
	}

	return nil, errTooManyParts
}

// writeFormError answers for a problem found while looking for the file.
func writeFormError(w http.ResponseWriter, err error) {
	var tooBig *http.MaxBytesError

	switch {
	case errors.As(err, &tooBig):
		platform.WriteProblem(w, http.StatusRequestEntityTooLarge, "the request is too large")
	case errors.Is(err, io.EOF):
		platform.WriteProblem(w, http.StatusBadRequest, `the form must have a file in the field "file"`)
	case errors.Is(err, errTooManyParts):
		platform.WriteProblem(w, http.StatusBadRequest, "the form has too many fields")
	default:
		platform.WriteProblem(w, http.StatusBadRequest, "the multipart body is not valid")
	}
}

// writeUploadError turns what Upload returned into an HTTP answer. Internal
// errors are logged and never shown.
func writeUploadError(ctx context.Context, w http.ResponseWriter, err error) {
	var tooBig *http.MaxBytesError

	switch {
	case errors.Is(err, ErrDuplicate):
		platform.WriteProblem(w, http.StatusConflict, "this file was already uploaded")
	case errors.Is(err, ErrDocumentLimit):
		platform.WriteProblem(w, http.StatusConflict,
			fmt.Sprintf("a company can keep at most %d documents, delete one first", MaxDocuments))
	case errors.Is(err, ErrNotPDF):
		platform.WriteProblem(w, http.StatusUnsupportedMediaType, "the file must be a PDF")
	case errors.Is(err, ErrTooLarge), errors.As(err, &tooBig):
		platform.WriteProblem(w, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("the file must not exceed %d bytes", MaxFileSize))
	case errors.Is(err, ErrEmptyFile):
		platform.WriteValidationProblem(w, map[string]string{"file": "must not be empty"})
	case errors.Is(err, io.ErrUnexpectedEOF):
		platform.WriteProblem(w, http.StatusBadRequest, "the upload was cut off")
	default:
		slog.ErrorContext(ctx, "document: upload failed", "error", err)
		platform.WriteProblem(w, http.StatusInternalServerError, "an unexpected error occurred")
	}
}
