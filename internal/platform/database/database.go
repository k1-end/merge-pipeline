package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
)

// Open accepts a PostgreSQL connection string or pgx's native PG* environment
// variables. The caller must require explicit configuration before calling it.
// Connections are lazy so liveness remains available across a database outage.
func Open(ctx context.Context, connString string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(connString)
	if err != nil {
		// A malformed connection string can contain credentials.
		return nil, errors.New("invalid PostgreSQL connection configuration")
	}
	if config.ConnConfig.ConnectTimeout <= 0 {
		config.ConnConfig.ConnectTimeout = 5 * time.Second
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("create PostgreSQL pool: %w", err)
	}
	return pool, nil
}

func Readiness(pool *pgxpool.Pool) func(context.Context) error {
	queries := dbsql.New(pool)
	return func(ctx context.Context) error {
		ready, err := queries.Ready(ctx)
		if err != nil {
			return fmt.Errorf("check PostgreSQL readiness: %w", err)
		}
		if !ready.Valid || !ready.Bool {
			return errors.New("PostgreSQL schema is not ready")
		}
		return nil
	}
}
