package jobs

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

// ProbeArgs is an operator smoke job with no payload and no remote effects.
type ProbeArgs struct{}

func (ProbeArgs) Kind() string { return "queue_probe" }

type probeWorker struct {
	river.WorkerDefaults[ProbeArgs]
}

func (probeWorker) Timeout(*river.Job[ProbeArgs]) time.Duration { return 5 * time.Second }

func (probeWorker) Work(ctx context.Context, job *river.Job[ProbeArgs]) error {
	if job.Queue != DefaultQueue && job.Queue != SizeQueue {
		return Permanent("unsupported probe queue")
	}
	return ctx.Err()
}

func NewWorkers() *river.Workers {
	workers := river.NewWorkers()
	river.AddWorker(workers, probeWorker{})
	return workers
}

// InsertProbes uses the caller's transaction; the jobs are invisible to the
// worker until it commits and both disappear if it rolls back.
func InsertProbes(ctx context.Context, client *river.Client[pgx.Tx], tx pgx.Tx) ([]int64, error) {
	ids := make([]int64, 0, 2)
	for _, queue := range []string{DefaultQueue, SizeQueue} {
		result, err := client.InsertTx(ctx, tx, ProbeArgs{}, &river.InsertOpts{Queue: queue})
		if err != nil {
			return nil, fmt.Errorf("insert probe on %s: %w", queue, err)
		}
		ids = append(ids, result.Job.ID)
	}
	return ids, nil
}
