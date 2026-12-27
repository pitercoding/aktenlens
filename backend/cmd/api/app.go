package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
	"github.com/pitercoding/aktenlens/backend/internal/ask"
	"github.com/pitercoding/aktenlens/backend/internal/auth"
	"github.com/pitercoding/aktenlens/backend/internal/document"
	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/member"
	"github.com/pitercoding/aktenlens/backend/internal/platform"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/tracing"
	"github.com/pitercoding/aktenlens/backend/internal/worker"
)

// newHandler assembles the whole API: every route, wrapped in the middlewares
// (security headers, request id, tracing, access log, panic recovery and CSRF
// protection). This is the only place that knows all the parts and connects
// them (the "composition root"). Keeping it out of main() lets a test drive
// the real, complete API with httptest.
//
// st is where uploaded files are kept. nil means "documents are disabled":
// the document routes are then not registered at all (they answer 404).
func newHandler(cfg config, pool *pgxpool.Pool, st storage.Storage, version string) (http.Handler, error) {
	protect, err := platform.CSRFProtection(cfg.TrustedOrigins...)
	if err != nil {
		return nil, err
	}

	authService := auth.NewService(pool)

	mux := http.NewServeMux()
	platform.RegisterRoutes(mux, pool, version)
	auth.NewHandler(authService, cfg.SecureCookies,
		auth.WithTrustedProxyHops(cfg.TrustedProxyHops),
		auth.WithProxySecret(cfg.ProxySecret),
	).RegisterRoutes(mux)
	member.NewHandler(authService, store.New(pool), authService).RegisterRoutes(mux)

	if st != nil {
		documents := document.NewService(pool, st)
		document.NewHandler(authService, documents).RegisterRoutes(mux)

		// Questions are about documents, so they exist only with them.
		questions, err := newAskService(cfg.LLM, pool)
		if err != nil {
			return nil, err
		}
		ask.NewHandler(authService, questions).RegisterRoutes(mux)
	}

	// The protection wraps the whole mux, not each route: a route added later
	// cannot forget it.
	// From the outside in: the request id is first, so every line has it; the
	// access log is outside the recovery, so a panic is logged with its 500; both
	// are outside the CSRF protection, so rejected requests are logged too.
	logger := slog.Default()

	var observers []platform.RequestObserver
	if cfg.Metrics != nil {
		observers = append(observers, cfg.Metrics.ObserveRequest)
		// Registered by the API and not by the worker: the queue must still be
		// visible when the worker is the thing that stopped.
		cfg.Metrics.RegisterQueue(jobs.NewQueue(pool).Counts)
	}

	if cfg.Tracer != nil {
		observers = append(observers, tracing.ObserveRequest)
	}

	handler := platform.AccessLog(logger,
		platform.Recover(logger, protect(mux)),
		observers...)

	// Outside the access log, so that its line has the trace_id.
	if cfg.Tracer != nil {
		handler = tracing.Middleware(cfg.Tracer, handler)
	}

	// The headers go on every answer, whoever writes it.
	return platform.SecurityHeaders(platform.RequestID(handler)), nil
}

// newAskService builds the parts that answer questions. A setting that cannot
// work is noticed now, at startup.
func newAskService(llm analyze.Config, pool *pgxpool.Pool) (*ask.Service, error) {
	embedder, err := analyze.OpenEmbedder(llm)
	if err != nil {
		return nil, err
	}
	answerer, err := analyze.OpenAnswerer(llm)
	if err != nil {
		return nil, err
	}
	budget, err := analyze.NewBudget(pool, llm.DailyCallLimit, analyze.WithAskLimit(llm.DailyAskLimit))
	if err != nil {
		return nil, err
	}

	return ask.NewService(pool, embedder, answerer, budget), nil
}

// serve runs the HTTP server and, when pool is not nil, the worker in the same
// process (the embedded worker, for hosting with a single service). Both stop
// together: when ctx ends (Ctrl+C, SIGTERM), or when the server fails by itself,
// in which case the worker is stopped too and does not keep running alone.
//
// The two shutdowns run at the same time, not one after the other: the HTTP
// server needs a few seconds and the worker up to its grace time, and the
// platform kills the process 30 seconds after SIGTERM.
func serve(ctx context.Context, srv *http.Server, ln net.Listener, pool *worker.Pool) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	if pool != nil {
		wg.Go(func() { pool.Run(runCtx) })
	}

	err := platform.Serve(runCtx, srv, ln)

	// Serve has returned: stop the worker (a no-op when ctx already ended) and
	// wait for its running jobs, so the caller can close the database after.
	cancel()
	wg.Wait()

	return err
}
