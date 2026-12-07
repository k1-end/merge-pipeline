package database

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
)

var ErrWriteFenceClosed = errors.New("Upstream Git writes are fenced off.")

// WriteEpoch keeps the installation fence locked through the caller's
// transaction. Once close returns, no guarded request can still be in flight.
func WriteEpoch(ctx context.Context, tx pgx.Tx) (int64, error) {
	row, err := dbsql.New(tx).LockUpstreamWriteFence(ctx)
	if err != nil {
		return 0, err
	}
	if !row.UpstreamWritesEnabled {
		return 0, ErrWriteFenceClosed
	}
	return row.UpstreamWriteEpoch, nil
}

func GuardUpstreamWrite(tx pgx.Tx, expected int64) func(context.Context, func() error) error {
	return func(ctx context.Context, send func() error) error {
		epoch, err := WriteEpoch(ctx, tx)
		if err != nil {
			return err
		}
		if epoch != expected {
			return ErrWriteFenceClosed
		}
		return send()
	}
}
