package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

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
		slog.Error("the API stopped with an error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	// ctx is canceled on Ctrl+C (os.Interrupt) or when Docker stops the
	// container (SIGTERM).
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The logger comes before everything else, so every other line, including a
	// wrong setting, is written in the chosen format.
	logCfg, err := platform.LoadLogConfig(os.Getenv)
	if err != nil {
		return err
	}
	slog.SetDefault(platform.NewLogger(os.Stderr, logCfg))

	// Settings first: a wrong value stops the API before it touches the database.
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	if !cfg.SecureCookies {
		slog.Warn("COOKIE_SECURE=false: session cookies travel over plain HTTP, never do this in production")
	}

	workerCfg, err := worker.LoadConfig(os.Getenv)
	if err != nil {
		return err
	}

	if cfg.LLM, err = analyze.LoadConfig(os.Getenv); err != nil {
		return err
	}

	metricsAddr, err := metrics.LoadAddr(os.Getenv)
	if err != nil {
		return err
	}
	cfg.Metrics = metrics.New()

	endpoint, err := tracing.LoadEndpoint(os.Getenv)
	if err != nil {
		return err
	}
	tracer, shutdownTracing, err := tracing.Setup(ctx, endpoint, "aktenlens-api", version)
	if err != nil {
		return err
	}
	cfg.Tracer = tracer
	// Deferred early, so it runs last: the spans of the last requests are sent.
	defer flushTraces(shutdownTracing)

	pool, err := platform.NewDBPool(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	// Deferred calls run in reverse order: the HTTP server stops first (Serve
	// returns), and only then the pool closes, so in-flight requests can still
	// use the database.
	defer pool.Close()

	st, closeStorage, err := storage.Open(cfg.Storage)
	if err != nil {
		return err
	}
	defer closeStorage()

	handler, err := newHandler(cfg, pool, st, version)
	if err != nil {
		return err
	}

	// The worker runs inside this process only when asked (WORKER_EMBEDDED=true).
	// Otherwise cmd/worker runs it, as a separate program.
	var jobPool *worker.Pool
	if workerCfg.Embedded {
		if jobPool, err = newEmbeddedWorker(workerCfg, cfg.LLM, pool, st, worker.WithJobObserver(cfg.Metrics.ObserveJob)); err != nil {
			return err
		}
		// Only the name of the provider: never the whole config (it has the key).
		slog.Info("embedded worker enabled", "workers", workerCfg.Concurrency, "ai_provider", cfg.LLM.Provider)
	}

	// PORT is set by hosting platforms (Render); locally it falls back to 8080.
	addr, err := platform.ListenAddr(os.Getenv("PORT"))
	if err != nil {
		return err
	}

	// The metrics have a port of their own, which is never published.
	metricsListener, stopMetrics, err := cfg.Metrics.Start(metricsAddr)
	if err != nil {
		return err
	}
	defer stopMetrics()
	if metricsListener != nil {
		slog.Info("serving metrics", "address", metricsListener.String())
	}

	srv := platform.NewServer(addr, handler)

	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", srv.Addr, err)
	}

	slog.Info("Aktenlens API listening", "version", version, "address", ln.Addr().String())

	return serve(ctx, srv, ln, jobPool)
}

// flushTraces sends the spans still in memory. It has its own context, because
// the one of the program has already ended, and a limit, because the platform
// does not wait forever.
func flushTraces(shutdown func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := shutdown(ctx); err != nil {
		slog.WarnContext(ctx, "tracing: could not send the last spans", "error", err)
	}
}

// newEmbeddedWorker builds the worker that runs inside the API. Everything that
// can be wrong is noticed now, at startup, and not on the first document.
func newEmbeddedWorker(cfg worker.Config, llm analyze.Config, db *pgxpool.Pool, st storage.Storage, opts ...worker.PoolOption) (*worker.Pool, error) {
	if st == nil {
		return nil, errors.New("WORKER_EMBEDDED=true needs a storage: set STORAGE_DRIVER")
	}

	analyzer, embedder, budget, err := worker.NewAnalysis(llm, db)
	if err != nil {
		return nil, err
	}

	extractor, err := worker.NewPDFExtractor(cfg)
	if errors.Is(err, extract.ErrToolNotFound) {
		return nil, fmt.Errorf("%w (install poppler-utils; a memory limit also needs prlimit from util-linux)", err)
	}
	if err != nil {
		return nil, err
	}

	return worker.New(cfg, db, st, extractor, analyzer, embedder, budget, opts...)
}
