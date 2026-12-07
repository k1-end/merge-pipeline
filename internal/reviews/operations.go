package reviews

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/gitsync"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
)

type automaticJob struct {
	RequestID  int64 `json:"request_id"`
	RevisionID int64 `json:"revision_id"`
}

func (automaticJob) Kind() string { return "review_automatic" }

func automaticEligible(project dbsql.GitProject, request dbsql.GitMergeRequest) bool {
	return project.IsActive && project.AutoReviewEnabled && (request.State == "opened" || (request.State == "draft" && project.ReviewOnDraft))
}

func AutomaticIntent(queue *river.Client[pgx.Tx]) gitsync.RevisionIntent {
	return func(ctx context.Context, tx pgx.Tx, project dbsql.GitProject, request dbsql.GitMergeRequest, revision dbsql.GitRevision) error {
		if !automaticEligible(project, request) {
			return nil
		}
		_, err := queue.InsertTx(ctx, tx, automaticJob{RequestID: request.ID, RevisionID: revision.ID}, nil)
		return err
	}
}

type automaticWorker struct {
	river.WorkerDefaults[automaticJob]
	service *Service
}

func (w *automaticWorker) Work(ctx context.Context, job *river.Job[automaticJob]) error {
	return pgx.BeginFunc(ctx, w.service.pool, func(tx pgx.Tx) error {
		q := w.service.queries.WithTx(tx)
		if err := w.reserve(ctx, tx, q, job.Args); err != nil {
			return err
		}
		_, err := river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
}

func (w *automaticWorker) reserve(ctx context.Context, tx pgx.Tx, q *dbsql.Queries, args automaticJob) error {
	request, err := q.LockGitMergeRequest(ctx, args.RequestID)
	if err != nil || request.CurrentRevisionID != bigint(args.RevisionID) {
		return err
	}
	project, err := q.GetGitProject(ctx, request.ProjectID)
	if err != nil || !automaticEligible(project.GitProject, request) {
		return err
	}
	source, err := q.GetGitSource(ctx, project.GitProject.SourceID)
	if err != nil || !source.IsActive {
		return err
	}
	already, err := q.HasAutomaticGitReview(ctx, dbsql.HasAutomaticGitReviewParams{MergeRequestID: request.ID, RevisionID: args.RevisionID})
	if err != nil || already {
		return err
	}
	queue := river.ClientFromContext[pgx.Tx](ctx)
	_, err = reserveRevision(ctx, tx, q, queue, project.GitProject, request, true)
	var issue conflict
	if errors.As(err, &issue) {
		if issue.code == "review_exists" {
			return river.JobSnooze(time.Minute)
		}
		return nil
	}
	return err
}

type batchJob struct {
	Filter requestFilter `json:"filter"`
}

func (batchJob) Kind() string { return "review_batch" }

type batchWorker struct {
	river.WorkerDefaults[batchJob]
	service *Service
}

func (w *batchWorker) Work(ctx context.Context, job *river.Job[batchJob]) error {
	s := w.service
	queue := river.ClientFromContext[pgx.Tx](ctx)
	f := job.Args.Filter
	for {
		done := false
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.queries.WithTx(tx)
			if err := q.InitReviewBatch(ctx, job.ID); err != nil {
				return err
			}
			batch, err := q.LockReviewBatch(ctx, job.ID)
			if err != nil {
				return err
			}
			ids, err := q.ListReviewBatchCandidates(ctx, dbsql.ListReviewBatchCandidatesParams{
				ProjectFilter: f.projectID(), AuthorFilter: f.Author, NameFilter: f.Name, StateFilter: f.State, ReviewFilter: f.Review,
				AfterID: batch.AfterID, ThroughID: batch.ThroughID,
			})
			if err != nil {
				return err
			}
			for _, id := range ids {
				_, err := s.reserveManual(ctx, tx, queue, id)
				var issue conflict
				if err != nil && !errors.As(err, &issue) {
					return err
				}
			}
			if len(ids) != 0 {
				return q.AdvanceReviewBatch(ctx, dbsql.AdvanceReviewBatchParams{JobID: job.ID, AfterID: ids[len(ids)-1]})
			}
			done = true
			if err := q.DeleteReviewBatch(ctx, job.ID); err != nil {
				return err
			}
			_, err = river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
			return err
		})
		if err != nil || done {
			return err
		}
	}
}

type recoveryJob struct{}

func (recoveryJob) Kind() string { return "review_recovery" }

type recoveryWorker struct {
	river.WorkerDefaults[recoveryJob]
	service *Service
}

func RegisterSchedule(queue *river.Client[pgx.Tx]) {
	queue.PeriodicJobs().Add(river.NewPeriodicJob(river.PeriodicInterval(time.Minute), func() (river.JobArgs, *river.InsertOpts) {
		return recoveryJob{}, &river.InsertOpts{UniqueOpts: river.UniqueOpts{ByPeriod: time.Minute}}
	}, &river.PeriodicJobOpts{RunOnStart: true}))
}

func (w *recoveryWorker) Work(ctx context.Context, _ *river.Job[recoveryJob]) error {
	// River rescues running jobs itself; only release a reservation after its
	// job is terminal or gone. Skip rows being settled by a worker or staff.
	_, err := w.service.pool.Exec(ctx, `
		WITH orphan AS (
		    SELECT r.id, CASE WHEN j.state = 'cancelled' THEN 'cancelled' ELSE 'failed' END AS status
		    FROM git_reviews r LEFT JOIN river_job j ON j.id = r.job_id
		    WHERE r.status IN ('queued','running') AND (j.id IS NULL OR j.finalized_at IS NOT NULL)
		    FOR UPDATE OF r SKIP LOCKED
		), recovered AS (
		    UPDATE git_reviews r SET status = orphan.status, completed_at = now(), error_message = 'Review job ended without a result.'
		    FROM orphan WHERE r.id = orphan.id RETURNING r.id, r.error_message
		)
		INSERT INTO git_review_logs (review_id, stream, text)
		SELECT id, 'system', error_message || chr(10) FROM recovered`)
	return err
}
