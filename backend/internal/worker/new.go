package worker

import (
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
	"github.com/pitercoding/aktenlens/backend/internal/extract"
	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
)

// New assembles the worker: the queue, the handler of every kind of job and
// the pool that runs them. It is the only place that knows all the parts and
// connects them (the "composition root", like newHandler in cmd/api). Both
// programs that run a worker, cmd/worker and cmd/api (embedded), call it, so
// they cannot drift apart.
//
// extractor reads PDFs, analyzer asks the AI about the text and embedder makes
// the vectors of the search, both limited by the budget. All are interfaces, so
// tests use fakes. opts customize the pool (for example WithJobObserver).
func New(
	cfg Config,
	db *pgxpool.Pool,
	files storage.Storage,
	extractor extract.TextExtractor,
	analyzer analyze.Extractor,
	embedder analyze.Embedder,
	budget *analyze.Budget,
	opts ...PoolOption,
) (*Pool, error) {
	if files == nil {
		// The handlers read the uploaded files. With no storage every job would
		// fail, so it is better to stop at startup.
		return nil, errors.New("the worker needs a storage: set STORAGE_DRIVER")
	}
	if analyzer == nil || embedder == nil || budget == nil {
		// Without them every analyze or embed job would fail.
		return nil, errors.New("the worker needs an AI extractor, an embedder and a budget for them")
	}

	handlers := map[string]Handler{
		jobs.KindExtractText: NewExtractText(db, files, extractor),
		jobs.KindAnalyze:     NewAnalyze(db, analyzer, budget),
		jobs.KindEmbed:       NewEmbed(db, embedder, budget),
	}

	// The options of the caller come last, so they win.
	opts = append([]PoolOption{
		WithConcurrency(cfg.Concurrency),
		WithPollInterval(cfg.PollInterval),
	}, opts...)

	return NewPool(jobs.NewQueue(db), handlers, opts...)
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

// NewAnalysis builds the AI parts of the worker from the settings: the extractor
// and the embedder (fake or real) and the budget that limits their use. A setting
// that cannot work (OpenAI with no key, a negative limit) is noticed now, at
// startup, and not on the first document. Like NewPDFExtractor, both programs
// that run a worker call it.
func NewAnalysis(cfg analyze.Config, db *pgxpool.Pool) (analyze.Extractor, analyze.Embedder, *analyze.Budget, error) {
	extractor, err := analyze.Open(cfg)
	if err != nil {
		return nil, nil, nil, err
	}

	embedder, err := analyze.OpenEmbedder(cfg)
	if err != nil {
		return nil, nil, nil, err
	}

	budget, err := analyze.NewBudget(db, cfg.DailyCallLimit)
	if err != nil {
		return nil, nil, nil, err
	}

	return extractor, embedder, budget, nil
}
