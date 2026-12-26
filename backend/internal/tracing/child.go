package tracing

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// Start opens a span under the one in ctx, the span of a request or of a job.
// It never starts a trace: without a parent nothing is recorded, so background
// work such as the worker asking for the next job does not fill the collector.
//
// Attributes must not hold document text, questions or answers.
func Start(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	parent := trace.SpanFromContext(ctx)
	if !parent.IsRecording() {
		// A span that does nothing, not the parent: End must not end it.
		return ctx, trace.SpanFromContext(context.Background())
	}

	return parent.TracerProvider().Tracer(tracerName).Start(ctx, name, trace.WithAttributes(attrs...))
}

// End closes a span of Start. A failure only marks the span: the message of an
// error can quote the data that caused it.
func End(span trace.Span, err error) {
	if err != nil {
		span.SetStatus(codes.Error, "")
	}
	span.End()
}

// ModelUsage describes a call to an AI model: which one and how much it cost.
// A failed call has no values, so they are left out.
func ModelUsage(model string, inputTokens, outputTokens int64) []attribute.KeyValue {
	var attrs []attribute.KeyValue
	if model != "" {
		attrs = append(attrs, attribute.String("gen_ai.request.model", model))
	}
	if inputTokens > 0 {
		attrs = append(attrs, attribute.Int64("gen_ai.usage.input_tokens", inputTokens))
	}
	if outputTokens > 0 {
		attrs = append(attrs, attribute.Int64("gen_ai.usage.output_tokens", outputTokens))
	}

	return attrs
}
