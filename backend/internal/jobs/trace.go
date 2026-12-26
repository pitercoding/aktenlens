package jobs

import (
	"context"

	"go.opentelemetry.io/otel/propagation"
)

// traceParentHeader is the name the W3C standard gives to the value that
// identifies a trace and a span.
const traceParentHeader = "traceparent"

// traceParent is the trace of ctx, to be saved with a job. nil (NULL in the
// table) when ctx is not inside a trace.
func traceParent(ctx context.Context) *string {
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)

	if value := carrier.Get(traceParentHeader); value != "" {
		return &value
	}

	return nil
}

// ContextWithTraceParent returns ctx inside the trace saved with a job, so that
// the next span is a child of the one that queued it. A value that is empty or
// not valid is ignored: the next span then starts a new trace.
func ContextWithTraceParent(ctx context.Context, value string) context.Context {
	return propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{traceParentHeader: value})
}
