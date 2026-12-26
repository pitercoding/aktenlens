package platform

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrMissingDatabaseURL is returned when DATABASE_URL is empty, so the API
// stops at startup with a clear message instead of failing later.
var ErrMissingDatabaseURL = errors.New("DATABASE_URL is not set")

// DBOption changes the settings of the pool.
type DBOption func(*pgxpool.Config)

// WithQueryTracer calls tracer before and after each query.
func WithQueryTracer(tracer pgx.QueryTracer) DBOption {
	return func(cfg *pgxpool.Config) { cfg.ConnConfig.Tracer = tracer }
}

// NewDBPool creates the PostgreSQL connection pool. It does not connect:
// connections are opened on first use (see the /readyz handler).
func NewDBPool(ctx context.Context, databaseURL string, opts ...DBOption) (*pgxpool.Pool, error) {
	if databaseURL == "" {
		return nil, ErrMissingDatabaseURL
	}

	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		// Wrap the error without printing databaseURL: it contains the password.
		return nil, fmt.Errorf("create database pool: %w", err)
	}
	for _, opt := range opts {
		opt(cfg)
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create database pool: %w", err)
	}

	return pool, nil
}
