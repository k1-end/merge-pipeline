//go:build integration

package integration_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/k1-end/merge-pipeline/internal/platform/database"
	"github.com/k1-end/merge-pipeline/internal/platform/jobs"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

type holdDefaultArgs struct{}

func (holdDefaultArgs) Kind() string { return "test_hold_default" }

type holdDefaultWorker struct {
	river.WorkerDefaults[holdDefaultArgs]
	started chan<- struct{}
	release <-chan struct{}
}

func (w holdDefaultWorker) Work(ctx context.Context, _ *river.Job[holdDefaultArgs]) error {
	w.started <- struct{}{}
	select {
	case <-w.release:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

type failSizeArgs struct{}

func (failSizeArgs) Kind() string { return "test_fail_size" }

type failSizeWorker struct {
	river.WorkerDefaults[failSizeArgs]
}

func (failSizeWorker) Work(context.Context, *river.Job[failSizeArgs]) error {
	return jobs.Permanent("terminal fixture error")
}

func TestQueueIsolationAndPermanentFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool := newDatabase(t, ctx)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	workers := jobs.NewWorkers()
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	river.AddWorker(workers, holdDefaultWorker{started: started, release: release})
	river.AddWorker(workers, failSizeWorker{})
	client, err := jobs.NewClient(pool, workers, nil)
	if err != nil {
		t.Fatal(err)
	}
	events, unsubscribe := client.Subscribe(river.EventKindJobCancelled, river.EventKindJobCompleted)
	defer unsubscribe()
	runCtx, stop := context.WithCancel(ctx)
	runDone := make(chan error, 1)
	go func() { runDone <- jobs.Run(runCtx, client) }()
	defer func() {
		stop()
		select {
		case err := <-runDone:
			if err != nil {
				t.Errorf("worker run: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("worker did not shut down")
		}
	}()
	// The deferred release runs before the worker shutdown wait, even on failure.
	defer close(release)
	hold, err := client.Insert(ctx, holdDefaultArgs{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("default queue did not start")
	}

	// A fixture job on the other queue can finish while the default slot is busy.
	fail, err := client.Insert(ctx, failSizeArgs{}, &river.InsertOpts{Queue: jobs.SizeQueue})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-events:
		if event == nil || event.Job.ID != fail.Job.ID || event.Kind != river.EventKindJobCancelled {
			t.Fatalf("unexpected terminal event: %+v", event)
		}
	case <-ctx.Done():
		t.Fatal("size queue did not progress while the default queue was busy")
	}
	failedJob, err := client.JobGet(ctx, fail.Job.ID)
	if err != nil || failedJob.State != rivertype.JobStateCancelled || failedJob.Attempt != 1 ||
		len(failedJob.Errors) != 1 || !strings.Contains(failedJob.Errors[0].Error, "terminal fixture error") {
		t.Fatalf("permanent failure was not recorded without retry: %+v, %v", failedJob, err)
	}
	heldJob, err := client.JobGet(ctx, hold.Job.ID)
	if err != nil || heldJob.State != rivertype.JobStateRunning {
		t.Fatalf("default job was not still running: %+v, %v", heldJob, err)
	}
}
