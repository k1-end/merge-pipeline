package database

import (
	"context"
	"embed"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
)

//go:embed migrations/*.sql
var migrations embed.FS

// A database-scoped lock serializes instances of this command, including the
// River phase. Neither the web process nor the worker runs migrations.
const migrationLock int64 = 0x4d65726765506970 // "MergePip"

func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	migrationFS, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return fmt.Errorf("read embedded migrations: %w", err)
	}
	// The lock reserves one connection while Goose and River use the pool.
	if pool.Config().MaxConns < 2 {
		return fmt.Errorf("migrations require at least two PostgreSQL connections")
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", migrationLock); err != nil {
			return fmt.Errorf("acquire migration lock: %w", err)
		}
		db := stdlib.OpenDBFromPool(pool)
		defer db.Close()
		app, err := goose.NewProvider(goose.DialectPostgres, db, migrationFS)
		if err != nil {
			return fmt.Errorf("configure app migrator: %w", err)
		}
		if _, err := app.Up(ctx); err != nil {
			return fmt.Errorf("app migrations: %w", err)
		}

		river, err := rivermigrate.New(riverpgxv5.New(pool), nil)
		if err != nil {
			return fmt.Errorf("configure River migrator: %w", err)
		}
		if _, err := river.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
			return fmt.Errorf("River migrations: %w", err)
		}
		return nil
	})
}
