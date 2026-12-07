package gitsync

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
)

const pollInterval = 15 * time.Minute

type projectJob struct {
	ProjectID int64 `json:"project_id"`
	Automatic bool  `json:"automatic"`
}

func (projectJob) Kind() string { return "git_sync_project" }

type fanoutJob struct {
	Stale bool `json:"stale"`
}

func (fanoutJob) Kind() string { return "git_sync_all" }

type scheduleJob struct{}

func (scheduleJob) Kind() string { return "git_sync_schedule" }

func EnqueueDiscovered(ctx context.Context, tx pgx.Tx, queue *river.Client[pgx.Tx], projectID int64) error {
	_, err := queue.InsertTx(ctx, tx, projectJob{ProjectID: projectID}, nil)
	return err
}

func EnqueueSync(ctx context.Context, queue *river.Client[pgx.Tx], projectID int64, stale bool) (int64, error) {
	var args river.JobArgs = fanoutJob{Stale: stale}
	if projectID != 0 {
		args = projectJob{ProjectID: projectID}
	}
	result, err := queue.Insert(ctx, args, nil)
	if err != nil {
		return 0, err
	}
	return result.Job.ID, nil
}

type projectWorker struct {
	river.WorkerDefaults[projectJob]
	sync *Service
}

func (w *projectWorker) Work(ctx context.Context, job *river.Job[projectJob]) error {
	s := w.sync
	rows, err := s.queries.ListSyncProjects(ctx, dbsql.ListSyncProjectsParams{ProjectID: job.Args.ProjectID, Automatic: job.Args.Automatic})
	if err != nil {
		return errors.New("Git project could not be loaded for sync.")
	}
	if len(rows) == 0 {
		return nil
	}
	started := time.Now().UTC()
	counts, syncErr := s.refreshProject(ctx, rows[0], job.Args.Automatic, replayWindow{})
	if err := s.finishProject(ctx, rows[0], "poll", started, counts, syncErr, func(tx pgx.Tx) error {
		_, err := river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	}); err != nil {
		return errors.New("Git project sync result could not be committed.")
	}
	if syncErr != nil {
		return errors.New("Git project synchronization failed.")
	}
	return nil
}

type fanoutWorker struct {
	river.WorkerDefaults[fanoutJob]
	sync *Service
}

func (w *fanoutWorker) Work(ctx context.Context, job *river.Job[fanoutJob]) error {
	queue := river.ClientFromContext[pgx.Tx](ctx)
	return pgx.BeginFunc(ctx, w.sync.pool, func(tx pgx.Tx) error {
		if err := w.sync.enqueueProjects(ctx, tx, queue, false, job.Args.Stale); err != nil {
			return err
		}
		_, err := river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
}

type scheduleWorker struct {
	river.WorkerDefaults[scheduleJob]
	sync *Service
}

type utcSchedule time.Duration

func (d utcSchedule) Next(now time.Time) time.Time {
	return now.UTC().Truncate(time.Duration(d)).Add(time.Duration(d))
}

func RegisterSchedule(queue *river.Client[pgx.Tx]) {
	queue.PeriodicJobs().Add(river.NewPeriodicJob(utcSchedule(time.Minute), func() (river.JobArgs, *river.InsertOpts) {
		return scheduleJob{}, &river.InsertOpts{UniqueOpts: river.UniqueOpts{ByPeriod: time.Minute}}
	}, &river.PeriodicJobOpts{RunOnStart: true}))
}

func (w *scheduleWorker) Work(ctx context.Context, job *river.Job[scheduleJob]) error {
	queue := river.ClientFromContext[pgx.Tx](ctx)
	s := w.sync
	now := time.Now().UTC()
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		for _, schedule := range []struct {
			kind     string
			interval time.Duration
		}{
			{"stale", 6 * time.Hour}, {"poll", pollInterval}, {"prune", 24 * time.Hour},
		} {
			slot := now.Truncate(schedule.interval)
			_, err := q.AdvanceGitSyncCheckpoint(ctx, dbsql.AdvanceGitSyncCheckpointParams{Kind: schedule.kind, Slot: timestamp(&slot)})
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if schedule.kind == "prune" {
				_, err = q.PruneGitDeliveries(ctx)
			} else {
				err = s.enqueueProjects(ctx, tx, queue, true, schedule.kind == "stale")
			}
			if err != nil {
				return err
			}
		}
		_, err := river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
}

func (s *Service) enqueueProjects(ctx context.Context, tx pgx.Tx, queue *river.Client[pgx.Tx], automatic, stale bool) error {
	q := s.queries.WithTx(tx)
	projects, err := q.ListSyncProjects(ctx, dbsql.ListSyncProjectsParams{Automatic: automatic, Stale: stale})
	if err != nil {
		return err
	}
	var opts *river.InsertOpts
	if automatic {
		opts = &river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true, ByPeriod: pollInterval}}
	}
	params := make([]river.InsertManyParams, 0, len(projects))
	for _, row := range projects {
		params = append(params, river.InsertManyParams{Args: projectJob{ProjectID: row.GitProject.ID, Automatic: automatic}, InsertOpts: opts})
	}
	if len(params) == 0 {
		return nil
	}
	_, err = queue.InsertManyTx(ctx, tx, params)
	return err
}
