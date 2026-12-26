package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
	"github.com/pitercoding/aktenlens/backend/internal/extract"
	"github.com/pitercoding/aktenlens/backend/internal/metrics"
	"github.com/pitercoding/aktenlens/backend/internal/platform"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
	"github.com/pitercoding/aktenlens/backend/internal/tracing"
	"github.com/pitercoding/aktenlens/backend/internal/worker"
)

// version is set at build time with -ldflags "-X main.version=<commit>".
// Without it (go run, local builds) it stays "dev".
var version = "dev"

func main() {
	// os.Exit skips deferred calls. Keeping the work in run() lets the deferred
	// cleanups execute before the process ends.
	if err := run(); err != nil {
		slog.Error("the worker stopped with an error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	// ctx ends on Ctrl+C (os.Interrupt) or when Docker or Render stops the
	// service (SIGTERM). The pool then finishes the running jobs and returns.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The logger comes before everything else, so every other line, including a
	// wrong setting, is written in the chosen format.
	logCfg, err := platform.LoadLogConfig(os.Getenv)
	if err != nil {
		return err
	}
	slog.SetDefault(platform.NewLogger(os.Stderr, logCfg))

	// Settings first: a wrong value stops the worker before it touches the database.
	cfg, err := worker.LoadConfig(os.Getenv)
	if err != nil {
		return err
	}

	storageCfg, err := storage.LoadConfig(os.Getenv)
	if err != nil {
		return err
	}

	llmCfg, err := analyze.LoadConfig(os.Getenv)
	if err != nil {
		return err
	}

	metricsAddr, err := metrics.LoadAddr(os.Getenv)
	if err != nil {
		return err
	}

	endpoint, err := tracing.LoadEndpoint(os.Getenv)
	if err != nil {
		return err
	}
	tracer, shutdownTracing, err := tracing.Setup(ctx, endpoint, "aktenlens-worker", version)
	if err != nil {
		return err
	}
	// Deferred early, so it runs last: the spans of the last jobs are sent.
	defer tracing.Flush(shutdownTracing)

	pool, err := platform.NewDBPool(ctx, os.Getenv("DATABASE_URL"), platform.WithQueryTracer(tracing.DBTracer{}))
	if err != nil {
		return err
	}
	// Deferred calls run in reverse order: Run returns first (every job is
	// finished), and only then the pool closes.
	defer pool.Close()

	files, closeStorage, err := storage.Open(storageCfg)
	if err != nil {
		return err
	}
	defer closeStorage()

	// A missing pdftotext is noticed now, not on the first document.
	extractor, err := worker.NewPDFExtractor(cfg)
	if errors.Is(err, extract.ErrToolNotFound) {
		return fmt.Errorf("%w (install poppler-utils; a memory limit also needs prlimit from util-linux)", err)
	}
	if err != nil {
		return err
	}

	analyzer, embedder, budget, err := worker.NewAnalysis(llmCfg, pool)
	if err != nil {
		return err
	}

	m := metrics.New()
	p, err := worker.New(cfg, pool, files, extractor, analyzer, embedder, budget,
		worker.WithJobObserver(m.ObserveJob), worker.WithTracer(tracer))
	if err != nil {
		return err
	}

	metricsListener, stopMetrics, err := m.Start(metricsAddr)
	if err != nil {
		return err
	}
	// Deferred, so the metrics stay up while the last jobs finish.
	defer stopMetrics()
	if metricsListener != nil {
		slog.Info("serving metrics", "address", metricsListener.String())
	}

	// Only the name of the provider: never the whole config (it has the key).
	slog.Info("Aktenlens worker started", "version", version, "workers", cfg.Concurrency, "ai_provider", llmCfg.Provider)

	p.Run(ctx)

	slog.Info("Aktenlens worker stopped")

	return nil
}
