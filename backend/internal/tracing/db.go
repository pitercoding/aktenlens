package tracing

import (
	"context"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// DBTracer records one span for each query of a traced request or job. It is a
// pgx.QueryTracer. The span holds the name of the query, never the SQL or its
// arguments.
type DBTracer struct{}

// dbSpanKey keeps the span of a query apart from the span of its parent.
type dbSpanKey struct{}

// TraceQueryStart is called by pgx before a query.
func (DBTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	ctx, span := Start(ctx, "db "+queryName(data.SQL), attribute.String("db.system.name", "postgresql"))

	return context.WithValue(ctx, dbSpanKey{}, span)
}

// TraceQueryEnd is called by pgx when the query is over.
func (DBTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if span, ok := ctx.Value(dbSpanKey{}).(trace.Span); ok {
		End(span, data.Err)
	}
}

// queryName is the name that sqlc writes above each query
// ("-- name: GetDocument :one"). Other statements, such as BEGIN, are known by
// their first word.
func queryName(sql string) string {
	if rest, ok := strings.CutPrefix(sql, "-- name: "); ok {
		if fields := strings.Fields(rest); len(fields) > 0 {
			return fields[0]
		}
	}

	fields := strings.FieldsFunc(sql, func(r rune) bool { return !unicode.IsLetter(r) })
	if len(fields) == 0 {
		return "query"
	}

	return strings.ToUpper(fields[0])
}
