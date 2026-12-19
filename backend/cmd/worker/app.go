package main

import (
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/extract"
	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
	"github.com/pitercoding/aktenlens/backend/internal/worker"
)

// newPool assembles the worker: the queue, the handler of every kind of job and
// the pool that runs them. This is the only place that knows all the parts and
// connects them (the "composition root", like newHandler in cmd/api). Keeping it
// out of main() lets a test run the real worker with fakes.
func newPool(
	cfg worker.Config,
	pool *pgxpool.Pool,
	files storage.Storage,
	extractor extract.TextExtractor,
) (*worker.Pool, error) {
	if files == nil {
		// The handlers read the uploaded files. With no storage every job would
		// fail, so it is better to stop at startup.
		return nil, errors.New("the worker needs a storage: set STORAGE_DRIVER")
	}

	handlers := map[string]worker.Handler{
		jobs.KindExtractText: worker.NewExtractText(pool, files, extractor),
	}

	return worker.NewPool(jobs.NewQueue(pool), handlers,
		worker.WithConcurrency(cfg.Concurrency),
		worker.WithPollInterval(cfg.PollInterval),
	)
}
