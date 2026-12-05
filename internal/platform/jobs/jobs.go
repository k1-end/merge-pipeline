package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/k1-end/merge-pipeline/internal/platform/limits"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
)

const (
	DefaultQueue       = river.QueueDefault
	SizeQueue          = "size-labeling"
	DefaultMaxAttempts = 3
	RescueAfter        = 20 * time.Minute
	ShutdownTimeout    = limits.ReviewTimeout + 15*time.Second
)

// NewClient with nil workers is insert-only. Only the worker process starts a
// client with queues, and the two queues have independent concurrency slots.
func NewClient(pool *pgxpool.Pool, workers *river.Workers, logger *slog.Logger) (*river.Client[pgx.Tx], error) {
	config := &river.Config{
		JobTimeout:           limits.ReviewTimeout,
		Logger:               logger,
		MaxAttempts:          DefaultMaxAttempts,
		RescueStuckJobsAfter: RescueAfter,
		SoftStopTimeout:      limits.ReviewTimeout,
		Workers:              workers,
	}
	if workers != nil {
		config.Queues = map[string]river.QueueConfig{
			DefaultQueue: {MaxWorkers: 1},
			SizeQueue:    {MaxWorkers: 1},
		}
	}
	return river.NewClient(riverpgxv5.New(pool), config)
}

// Run drains work on shutdown rather than passing the signal context into
// River (which would cancel the running job immediately).
func Run(ctx context.Context, client *river.Client[pgx.Tx]) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	workCtx, cancelWork := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelWork()
	if err := client.Start(workCtx); err != nil {
		return fmt.Errorf("start River worker: %w", err)
	}
	select {
	case <-ctx.Done():
	case <-client.Stopped():
		return nil
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), ShutdownTimeout)
	defer cancel()
	// River escalates to cancellation after SoftStopTimeout.
	if err := client.Stop(stopCtx); err != nil {
		return fmt.Errorf("drain River worker: %w", err)
	}
	return nil
}

// Permanent records a safe error on the River job and prevents a retry.
// Workers should finalize any domain state before returning this error.
func Permanent(safeMessage string) error {
	return river.JobCancel(errors.New(safeMessage))
}
