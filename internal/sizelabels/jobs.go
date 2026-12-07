package sizelabels

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/platform/database"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/jobs"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
)

const BackfillKind = "size_backfill"
const LabelKind = "size_label"
const interval = 15 * time.Minute

type scheduleJob struct{}

func (scheduleJob) Kind() string { return "size_schedule" }

type backfillJob struct {
	Policy  int64 `json:"policy_revision"`
	Epoch   int64 `json:"write_epoch"`
	Force   bool  `json:"force"`
	Through int64 `json:"through_id"`
	After   int64 `json:"after_id"`
}

func (backfillJob) Kind() string { return BackfillKind }

type labelJob struct {
	Request  int64 `json:"merge_request_id"`
	Revision int64 `json:"revision_id"`
	Policy   int64 `json:"policy_revision"`
	Epoch    int64 `json:"write_epoch"`
}

func (labelJob) Kind() string { return LabelKind }

func sizeOptions() *river.InsertOpts {
	return &river.InsertOpts{Queue: jobs.SizeQueue, UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
		rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable, rivertype.JobStateRunning, rivertype.JobStateScheduled,
	}}}
}

func enqueueBackfill(ctx context.Context, tx pgx.Tx, queue *river.Client[pgx.Tx], policy dbsql.SizeLabelPolicy, force bool) (int64, error) {
	epoch, err := database.WriteEpoch(ctx, tx)
	if err != nil {
		return 0, err
	}
	through, err := dbsql.New(tx).LastSizeCandidate(ctx)
	if err != nil {
		return 0, err
	}
	result, err := queue.InsertTx(ctx, tx, backfillJob{Policy: policy.Revision, Epoch: epoch, Force: force, Through: through}, sizeOptions())
	if err != nil {
		return 0, err
	}
	return result.Job.ID, nil
}

func (s *Service) RegisterWorkers(workers *river.Workers) {
	river.AddWorker(workers, &scheduleWorker{service: s})
	river.AddWorker(workers, &backfillWorker{service: s})
	river.AddWorker(workers, &labelWorker{service: s})
}

func RegisterSchedule(queue *river.Client[pgx.Tx]) {
	queue.PeriodicJobs().Add(river.NewPeriodicJob(river.PeriodicInterval(time.Minute), func() (river.JobArgs, *river.InsertOpts) {
		return scheduleJob{}, &river.InsertOpts{Queue: jobs.SizeQueue, UniqueOpts: river.UniqueOpts{ByPeriod: time.Minute}}
	}, &river.PeriodicJobOpts{RunOnStart: true}))
}

type scheduleWorker struct {
	river.WorkerDefaults[scheduleJob]
	service *Service
}

func (w *scheduleWorker) Work(ctx context.Context, job *river.Job[scheduleJob]) error {
	queue := river.ClientFromContext[pgx.Tx](ctx)
	return pgx.BeginFunc(ctx, w.service.pool, func(tx pgx.Tx) error {
		q := dbsql.New(tx)
		policy, err := q.ReadSizePolicyForWrite(ctx)
		if err != nil {
			return err
		}
		if policy.Enabled {
			slot := pgtype.Timestamptz{Time: time.Now().UTC().Truncate(interval), Valid: true}
			_, err := q.AdvanceGitSyncCheckpoint(ctx, dbsql.AdvanceGitSyncCheckpointParams{Kind: "size", Slot: slot})
			switch {
			case errors.Is(err, pgx.ErrNoRows):
			case err != nil:
				return err
			default:
				if _, err := enqueueBackfill(ctx, tx, queue, policy, false); err != nil && !errors.Is(err, database.ErrWriteFenceClosed) {
					return err
				}
			}
		}
		_, err = river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
}

type backfillWorker struct {
	river.WorkerDefaults[backfillJob]
	service *Service
}

func (w *backfillWorker) Work(ctx context.Context, job *river.Job[backfillJob]) error {
	queue := river.ClientFromContext[pgx.Tx](ctx)
	return pgx.BeginFunc(ctx, w.service.pool, func(tx pgx.Tx) error {
		q := dbsql.New(tx)
		args := job.Args
		policy, err := q.ReadSizePolicyForWrite(ctx)
		if err != nil {
			return err
		}
		epoch, err := database.WriteEpoch(ctx, tx)
		if err != nil && !errors.Is(err, database.ErrWriteFenceClosed) {
			return err
		}
		if err == nil && epoch == args.Epoch && policy.Enabled && policy.Revision == args.Policy {
			candidates, err := q.SelectSizeCandidates(ctx, dbsql.SelectSizeCandidatesParams{AfterID: args.After, ThroughID: args.Through, Force: args.Force, PolicyRevision: args.Policy})
			if err != nil {
				return err
			}
			for _, candidate := range candidates {
				_, err := queue.InsertTx(ctx, tx, labelJob{Request: candidate.ID, Revision: candidate.CurrentRevisionID.Int64, Policy: args.Policy, Epoch: args.Epoch}, sizeOptions())
				if err != nil {
					return err
				}
			}
			if len(candidates) == 100 {
				args.After = candidates[len(candidates)-1].ID
				if _, err := queue.InsertTx(ctx, tx, args, sizeOptions()); err != nil {
					return err
				}
			}
		}
		_, err = river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
}

type labelWorker struct {
	river.WorkerDefaults[labelJob]
	service *Service
}

func (w *labelWorker) Work(ctx context.Context, job *river.Job[labelJob]) error {
	var retry error
	err := pgx.BeginFunc(ctx, w.service.pool, func(tx pgx.Tx) error {
		var err error
		retry, err = w.service.apply(ctx, tx, job.Args)
		if err != nil || retry != nil {
			return err
		}
		_, err = river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
	if err != nil {
		return errors.New("Could not persist the size label result.")
	}
	return retry
}

func (s *Service) apply(ctx context.Context, tx pgx.Tx, args labelJob) (retry, err error) {
	q := dbsql.New(tx)
	row, err := q.GetGitMergeRequestDetail(ctx, args.Request)
	if err != nil {
		return nil, err
	}
	if err := q.LockGitProjectSync(ctx, row.GitMergeRequest.ProjectID); err != nil {
		return nil, err
	}
	row, err = q.GetGitMergeRequestDetail(ctx, args.Request)
	if err != nil {
		return nil, err
	}
	mr := row.GitMergeRequest
	if mr.CurrentRevisionID.Int64 != args.Revision || (mr.State != "opened" && mr.State != "draft") {
		return nil, nil
	}
	projectRow, err := q.GetGitProject(ctx, mr.ProjectID)
	if err != nil {
		return nil, err
	}
	source, err := q.LockGitSource(ctx, projectRow.GitProject.SourceID)
	if err != nil {
		return nil, err
	}
	project, err := q.LockGitProject(ctx, mr.ProjectID)
	if err != nil {
		return nil, err
	}
	if !source.IsActive || !project.IsActive {
		return nil, nil
	}
	policy, err := q.ReadSizePolicyForWrite(ctx)
	if err != nil {
		return nil, err
	}
	if !policy.Enabled || policy.Revision != args.Policy {
		return nil, nil
	}
	epoch, err := database.WriteEpoch(ctx, tx)
	if errors.Is(err, database.ErrWriteFenceClosed) || err == nil && epoch != args.Epoch {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rev, err := q.GetGitRevision(ctx, args.Revision)
	if err != nil {
		return nil, err
	}
	result := dbsql.SaveSizeResultParams{MergeRequestID: mr.ID, RevisionID: rev.ID, PolicyRevision: policy.Revision, Status: "completed"}
	client, remoteErr := s.catalog.ClientForSource(source)
	if remoteErr != nil {
		remoteErr = &gitremote.Failure{Message: "The Git credential is unavailable."}
	} else {
		refs := gitremote.Refs{Base: rev.BaseSha, Start: rev.StartSha, Head: rev.HeadSha}
		result.Additions, result.Deletions, remoteErr = client.RequestSize(ctx, project.ExternalID, project.FullName, mr.ExternalIid, mr.ExternalID, refs)
		if remoteErr == nil {
			result.Label = sizeLabel(result.Additions+result.Deletions, policy)
			remoteErr = client.ReplaceSizeLabel(ctx, database.GuardUpstreamWrite(tx, args.Epoch), project.ExternalID, project.FullName, mr.ExternalIid, mr.ExternalID, refs, result.Label)
		}
	}
	if remoteErr != nil {
		result.Status, result.Label = "failed", ""
		message := "The size label could not be applied."
		var failure *gitremote.Failure
		switch {
		case errors.Is(remoteErr, gitremote.ErrSizeRevisionMoved):
			result.Status, message = "pending", remoteErr.Error()
		case errors.As(remoteErr, &failure):
			message = failure.Message
			if failure.Retryable {
				retry = errors.New(message)
			}
		default:
			retry = errors.New(message)
		}
		result.ErrorMessage = pgtype.Text{String: message, Valid: true}
	}
	return retry, q.SaveSizeResult(ctx, result)
}

func sizeLabel(lines int64, policy dbsql.SizeLabelPolicy) string {
	switch {
	case lines <= policy.XsMax:
		return "size/XS"
	case lines <= policy.SMax:
		return "size/S"
	case lines <= policy.MMax:
		return "size/M"
	case lines <= policy.LMax:
		return "size/L"
	default:
		return "size/XL"
	}
}
