package worker

import (
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/extract"
	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
)

// New assembles the worker: the queue, the handler of every kind of job and
// the pool that runs them. It is the only place that knows all the parts and
// connects them (the "composition root", like newHandler in cmd/api). Both
// programs that run a worker, cmd/worker and cmd/api (embedded), call it, so
// they cannot drift apart.
func New(cfg Config, db *pgxpool.Pool, files storage.Storage, extractor extract.TextExtractor) (*Pool, error) {
	if files == nil {
		// The handlers read the uploaded files. With no storage every job would
		// fail, so it is better to stop at startup.
		return nil, errors.New("the worker needs a storage: set STORAGE_DRIVER")
	}

	handlers := map[string]Handler{
		jobs.KindExtractText: NewExtractText(db, files, extractor),
	}

	return NewPool(jobs.NewQueue(db), handlers,
		WithConcurrency(cfg.Concurrency),
		WithPollInterval(cfg.PollInterval),
	)
}

// NewPDFExtractor builds the real PDF extractor with the limits of cfg. A missing
// tool (pdftotext, or prlimit when a memory limit is set) is noticed now, at
// startup, and not on the first document: the error wraps extract.ErrToolNotFound.
func NewPDFExtractor(cfg Config) (*extract.Pdftotext, error) {
	var opts []extract.Option

	if cfg.PDFMemoryMB > 0 {
		opts = append(opts, extract.WithMemoryLimit(int64(cfg.PDFMemoryMB)<<20))
	}

	return extract.NewPdftotext(opts...)
}
