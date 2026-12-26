package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/pitercoding/aktenlens/backend/internal/jobs"
)

// Defaults of the pool. Each can be changed with a PoolOption.
const (
	// defaultReapInterval is how often stuck jobs are taken back.
	defaultReapInterval = time.Minute

	// defaultGrace is how long a running job may take to finish after the stop
	// signal. Render stops a service 30 s after SIGTERM, so we stay below that.
	defaultGrace = 25 * time.Second
)

// How an attempt ended, as told to a JobObserver.
const (
	ResultSucceeded = "succeeded"
	ResultRetried   = "retried"
	ResultDead      = "dead"
)

// JobObserver is told about every attempt that ran to its end. result is one of
// the Result constants and duration is the time of the handler.
type JobObserver func(kind, result string, duration time.Duration)

// Handler does the work of one kind of job. It returns nil on success. An error
// that wraps jobs.ErrPermanent means "never try again"; any other error means
// "try again later".
type Handler interface {
	Handle(ctx context.Context, job jobs.Job) error
}

// HandlerFunc lets a plain function be a Handler.
type HandlerFunc func(ctx context.Context, job jobs.Job) error

// Handle calls f.
func (f HandlerFunc) Handle(ctx context.Context, job jobs.Job) error { return f(ctx, job) }

// Pool is a group of workers. Each worker takes a job from the queue, runs the
// handler of its kind and reports the result. A separate loop takes back the
// jobs of workers that died.
type Pool struct {
	queue        *jobs.Queue
	handlers     map[string]Handler
	concurrency  int
	pollInterval time.Duration
	reapInterval time.Duration
	grace        time.Duration
	logger       *slog.Logger
	observe      JobObserver
	tracer       trace.Tracer
}

// PoolOption customizes a Pool.
type PoolOption func(*Pool)

// WithConcurrency sets how many workers run at the same time.
func WithConcurrency(n int) PoolOption { return func(p *Pool) { p.concurrency = n } }

// WithPollInterval sets how long an idle worker waits before asking the queue again.
func WithPollInterval(d time.Duration) PoolOption { return func(p *Pool) { p.pollInterval = d } }

// WithReapInterval sets how often stuck jobs are taken back.
func WithReapInterval(d time.Duration) PoolOption { return func(p *Pool) { p.reapInterval = d } }

// WithGrace sets how long running jobs may take to finish after the stop signal.
func WithGrace(d time.Duration) PoolOption { return func(p *Pool) { p.grace = d } }

// WithLogger sets the logger. The default is slog.Default().
func WithLogger(l *slog.Logger) PoolOption { return func(p *Pool) { p.logger = l } }

// WithJobObserver sets who is told how each job ended (the metrics).
func WithJobObserver(o JobObserver) PoolOption { return func(p *Pool) { p.observe = o } }

// WithTracer records each job as a span, child of the one that queued it. nil
// leaves tracing off.
func WithTracer(provider trace.TracerProvider) PoolOption {
	return func(p *Pool) {
		if provider != nil {
			p.tracer = provider.Tracer("github.com/pitercoding/aktenlens/backend")
		}
	}
}

// NewPool checks the settings and builds the pool. handlers maps a job kind to
// the Handler that does it.
func NewPool(queue *jobs.Queue, handlers map[string]Handler, opts ...PoolOption) (*Pool, error) {
	p := &Pool{
		queue:        queue,
		concurrency:  defaultConcurrency,
		pollInterval: defaultPollInterval,
		reapInterval: defaultReapInterval,
		grace:        defaultGrace,
		logger:       slog.Default(),
		observe:      func(string, string, time.Duration) {},
		tracer:       noop.NewTracerProvider().Tracer(""),
		handlers:     make(map[string]Handler, len(handlers)),
	}
	for _, opt := range opts {
		opt(p)
	}

	switch {
	case queue == nil:
		return nil, errors.New("worker: the queue is required")
	case len(handlers) == 0:
		return nil, errors.New("worker: at least one handler is required")
	case p.concurrency < 1:
		return nil, errors.New("worker: the concurrency must be at least 1")
	case p.pollInterval <= 0 || p.reapInterval <= 0:
		return nil, errors.New("worker: the intervals must be greater than zero")
	case p.grace < 0:
		return nil, errors.New("worker: the grace time cannot be negative")
	}

	// A copy, so the caller changing its map later changes nothing here.
	for kind, h := range handlers {
		if h == nil {
			return nil, fmt.Errorf("worker: the handler of %q is nil", kind)
		}

		p.handlers[kind] = h
	}

	return p, nil
}

// Run starts the workers and returns when they have all stopped. It stops when
// ctx ends (Ctrl+C, SIGTERM), like this:
//
//  1. the workers stop taking new jobs;
//  2. a job already running is allowed to finish, for at most the grace time;
//  3. after that, it is cut. It is not reported as failed: it stays "running"
//     and the stale job recovery takes it back. Running it again is safe.
func (p *Pool) Run(ctx context.Context) {
	// Work uses its own context, which ends only after the grace time. ctx only
	// decides whether to take more jobs.
	workCtx, cancelWork := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelWork()

	finished := make(chan struct{})
	go p.cutAfterGrace(ctx, cancelWork, finished)

	var wg sync.WaitGroup
	for range p.concurrency {
		wg.Go(func() { p.work(ctx, workCtx) })
	}
	wg.Go(func() { p.reap(ctx, workCtx) })
	wg.Wait()

	close(finished)
}

// cutAfterGrace calls cut when ctx has ended and the grace time has passed,
// unless the pool finished first.
func (p *Pool) cutAfterGrace(ctx context.Context, cut func(), finished <-chan struct{}) {
	select {
	case <-finished:
		return
	case <-ctx.Done():
	}

	timer := time.NewTimer(p.grace)
	defer timer.Stop()

	select {
	case <-finished:
	case <-timer.C:
		cut()
	}
}

// work is the loop of one worker.
func (p *Pool) work(ctx, workCtx context.Context) {
	for ctx.Err() == nil {
		// Claiming uses workCtx, not ctx: a stop in the middle of the claim
		// must not leave a job locked by a worker that never saw it.
		job, err := p.queue.Claim(workCtx)
		if err != nil {
			if workCtx.Err() != nil {
				return
			}
			if !errors.Is(err, jobs.ErrEmpty) {
				p.logger.ErrorContext(workCtx, "could not take a job", "error", err)
			}

			if !sleep(ctx, p.pollInterval) {
				return
			}

			continue
		}

		p.process(workCtx, job)
	}
}

// process runs one job and reports the result to the queue.
func (p *Pool) process(ctx context.Context, job jobs.Job) {
	// Continue the trace of whoever queued the job. From here on, ctx carries
	// the span: the logs get its trace_id and the next job inherits it.
	ctx, span := p.tracer.Start(jobs.ContextWithTraceParent(ctx, job.TraceParent), "job "+job.Kind,
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("job.id", job.ID.String()),
			attribute.String("job.kind", job.Kind),
			attribute.Int("job.attempt", job.Attempt),
		),
	)
	defer span.End()

	log := p.logger.With(
		"job_id", job.ID,
		"kind", job.Kind,
		"attempt", job.Attempt,
		"tenant_id", job.TenantID,
		"document_id", job.DocumentID,
	)
	started := time.Now()

	err := p.handle(ctx, job)

	// The work was cut by the end of the grace time. The result is not known,
	// so nothing is reported: the stale job recovery will take the job back.
	if ctx.Err() != nil {
		log.WarnContext(ctx, "the job was cut at shutdown and is left for the recovery")

		return
	}

	result := ResultSucceeded
	switch {
	case err == nil:
	case jobs.IsFinal(job, err):
		result = ResultDead
	default:
		result = ResultRetried
	}
	p.observe(job.Kind, result, time.Since(started))

	// Only the fact of the failure: the message could carry data of a document.
	span.SetAttributes(attribute.String("job.result", result))
	if err != nil {
		span.SetStatus(codes.Error, "")
	}

	if err == nil {
		if err := p.queue.Complete(ctx, job); err != nil {
			log.ErrorContext(ctx, "could not mark the job as done", "error", err)

			return
		}

		log.InfoContext(ctx, "job done", "duration", time.Since(started))

		return
	}

	if reportErr := p.queue.Fail(ctx, job, err); reportErr != nil {
		log.ErrorContext(ctx, "could not report the failure", "error", reportErr, "cause", err)

		return
	}

	log.WarnContext(ctx, "job failed", "error", err, "final", jobs.IsFinal(job, err))
}

// handle finds the handler of the job and runs it. A kind with no handler, or a
// panic, becomes an error: a bug in one job must not stop the worker.
func (p *Pool) handle(ctx context.Context, job jobs.Job) (err error) {
	h, ok := p.handlers[job.Kind]
	if !ok {
		// Retrying cannot create a handler that does not exist.
		return fmt.Errorf("no handler for the job kind %q: %w", job.Kind, jobs.ErrPermanent)
	}

	defer func() {
		if r := recover(); r != nil {
			// Only the type is kept: the panic message could carry data from a
			// document, and logs must not.
			p.logger.ErrorContext(ctx, "a handler panicked", "job_id", job.ID, "panic_type", fmt.Sprintf("%T", r))

			err = errors.New("the handler panicked")
		}
	}()

	return h.Handle(ctx, job)
}

// reap takes back stuck jobs now and then. It runs once at the start too, to
// recover the jobs of a worker that died before this one started.
func (p *Pool) reap(ctx, workCtx context.Context) {
	for {
		n, err := p.queue.ReapStale(workCtx)

		switch {
		case err != nil && workCtx.Err() == nil:
			p.logger.ErrorContext(workCtx, "could not take back stuck jobs", "error", err)
		case n > 0:
			p.logger.WarnContext(workCtx, "took back stuck jobs", "count", n)
		}

		if !sleep(ctx, p.reapInterval) {
			return
		}
	}
}

// sleep waits for d or for ctx to end. It returns false if ctx ended.
func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
