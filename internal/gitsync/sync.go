package gitsync

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/k1-end/merge-pipeline/internal/gitcatalog"
	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/jobs"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
)

// RevisionIntent runs only when an active merge request's revision is first
// imported. Any downstream jobs must be inserted using the supplied tx.
type RevisionIntent func(context.Context, pgx.Tx, dbsql.GitProject, dbsql.GitMergeRequest, dbsql.GitRevision) error

type Service struct {
	pool    *pgxpool.Pool
	queries *dbsql.Queries
	catalog *gitcatalog.Catalog
	intent  RevisionIntent
}

func New(pool *pgxpool.Pool, catalog *gitcatalog.Catalog, intent RevisionIntent) *Service {
	return &Service{pool: pool, queries: dbsql.New(pool), catalog: catalog, intent: intent}
}

type deliveryJob struct {
	DeliveryID int64 `json:"delivery_id"`
}

func (deliveryJob) Kind() string { return "git_ingest_webhook" }

type deliveryWorker struct {
	river.WorkerDefaults[deliveryJob]
	sync *Service
}

func (s *Service) RegisterWorkers(workers *river.Workers) {
	river.AddWorker(workers, &deliveryWorker{sync: s})
}

func (*deliveryWorker) Timeout(*river.Job[deliveryJob]) time.Duration { return 5 * time.Minute }

func (w *deliveryWorker) Work(ctx context.Context, job *river.Job[deliveryJob]) error {
	s := w.sync
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		delivery, err := q.LockGitDelivery(ctx, job.Args.DeliveryID)
		if errors.Is(err, pgx.ErrNoRows) {
			return jobs.Permanent("Git webhook delivery no longer exists.")
		}
		if err != nil {
			return err
		}
		if !delivery.JobID.Valid || delivery.JobID.Int64 != job.ID {
			return jobs.Permanent("Git webhook job does not own this delivery.")
		}
		if !delivery.ProcessedAt.Valid {
			if err := s.importDelivery(ctx, tx, q, delivery); err != nil {
				return err
			}
			if err := q.FinishGitDelivery(ctx, delivery.ID); err != nil {
				return err
			}
		}
		_, err = river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
	if err == nil {
		return nil
	}
	var cancelled *river.JobCancelError
	var remote *gitremote.Failure
	switch {
	case errors.As(err, &cancelled):
		return cancelled
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &remote) && remote.Retryable:
		return remote
	case errors.As(err, &remote):
		return jobs.Permanent(remote.Message)
	default:
		return errors.New("Git webhook import could not be committed.")
	}
}

func (s *Service) importDelivery(ctx context.Context, tx pgx.Tx, q *dbsql.Queries, delivery dbsql.GitWebhookDelivery) error {
	if !delivery.ProjectExternalID.Valid {
		return nil
	}
	project, err := q.GetGitProjectByExternalID(ctx, dbsql.GetGitProjectByExternalIDParams{
		SourceID: delivery.SourceID, ExternalID: delivery.ProjectExternalID.Int64,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// Future polling and reconciliation acquire this same per-project lock
	// before observation. Concurrent imports cannot race on coarse timestamps.
	if err := q.LockGitProjectSync(ctx, project.ID); err != nil {
		return err
	}
	return s.importRequest(ctx, tx, q, project, delivery.SourceBinding, delivery.RequestIid.Int64)
}

// importRequest is called with the project sync lock held. Explicit operator
// and webhook reads are independent of the source's scheduled sync flag.
func (s *Service) importRequest(ctx context.Context, tx pgx.Tx, q *dbsql.Queries, project dbsql.GitProject, binding string, iid int64) error {
	projectRow, err := q.GetGitProject(ctx, project.ID)
	if err != nil {
		return err
	}
	project = projectRow.GitProject
	source, err := q.GetGitSource(ctx, project.SourceID)
	if err != nil {
		return err
	}
	if !project.IsActive || !source.IsActive || sourceBinding(source) != binding {
		return nil
	}
	client, err := s.catalog.ClientForSource(source)
	if err != nil {
		return err
	}
	snapshot, err := client.MergeRequestSnapshot(ctx, project.ExternalID, project.FullName, iid)
	if err != nil {
		return err
	}
	// Check configuration again without holding catalog row locks across HTTP.
	currentSource, err := q.LockGitSource(ctx, source.ID)
	if err != nil {
		return err
	}
	currentProject, err := q.LockGitProject(ctx, project.ID)
	if err != nil {
		return err
	}
	if !currentSource.IsActive || !currentProject.IsActive || sourceBinding(currentSource) != binding {
		return nil
	}
	if currentSource.ConnectionVersion != source.ConnectionVersion || currentProject.FullName != project.FullName {
		return &gitremote.Failure{Message: "Git source or project changed during import.", Retryable: true}
	}
	return s.applySnapshot(ctx, tx, q, currentProject, snapshot)
}

func (s *Service) applySnapshot(ctx context.Context, tx pgx.Tx, q *dbsql.Queries, project dbsql.GitProject, snapshot gitremote.Snapshot) error {
	mr := snapshot.Request
	request, err := q.UpsertGitMergeRequest(ctx, dbsql.UpsertGitMergeRequestParams{
		ProjectID: project.ID, ExternalID: mr.ID, ExternalIid: mr.IID, Title: mr.Title, Description: mr.Description,
		State: mr.State, AuthorUsername: mr.Author, SourceBranch: mr.SourceBranch, TargetBranch: mr.TargetBranch,
		WebUrl: mr.WebURL, OpenedAt: timestamp(&mr.OpenedAt), ExternalUpdatedAt: timestamp(&mr.UpdatedAt),
		ClosedAt: timestamp(mr.ClosedAt), MergedAt: timestamp(mr.MergedAt),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		stored, err := q.GetGitMergeRequestIdentity(ctx, dbsql.GetGitMergeRequestIdentityParams{ProjectID: project.ID, ExternalIid: mr.IID})
		if err != nil {
			return err
		}
		if stored.ExternalID != mr.ID {
			return jobs.Permanent("Git merge request ID no longer matches the stored request.")
		}
		return nil // A newer observation has already been committed.
	}
	if err != nil {
		return err
	}
	refs := snapshot.Refs
	key := dbsql.CreateGitRevisionParams{MergeRequestID: request.ID, BaseSha: refs.Base, StartSha: refs.Start, HeadSha: refs.Head}
	revision, err := q.CreateGitRevision(ctx, key)
	newRevision := err == nil
	if errors.Is(err, pgx.ErrNoRows) {
		revision, err = q.GetGitRevisionByRefs(ctx, dbsql.GetGitRevisionByRefsParams(key))
	}
	if err != nil {
		return err
	}
	if newRevision && len(snapshot.Changes) != 0 {
		rows := make([]dbsql.InsertGitRevisionChangesParams, 0, len(snapshot.Changes))
		for _, change := range snapshot.Changes {
			rows = append(rows, dbsql.InsertGitRevisionChangesParams{
				RevisionID: revision.ID, FilePath: change.Path, OldPath: change.OldPath, ChangeType: change.Kind, Diff: change.Diff,
			})
		}
		if _, err := q.InsertGitRevisionChanges(ctx, rows); err != nil {
			return err
		}
	}
	request.CurrentRevisionID = pgtype.Int8{Int64: revision.ID, Valid: true}
	if err := q.SetCurrentGitRevision(ctx, dbsql.SetCurrentGitRevisionParams{ID: request.ID, CurrentRevisionID: request.CurrentRevisionID}); err != nil {
		return err
	}
	if newRevision && s.intent != nil && (request.State == "opened" || request.State == "draft") {
		return s.intent(ctx, tx, project, request, revision)
	}
	return nil
}

func timestamp(value *time.Time) pgtype.Timestamptz {
	if value == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: value.UTC(), Valid: true}
}
