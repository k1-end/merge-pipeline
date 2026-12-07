package reviews

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/k1-end/merge-pipeline/internal/ai"
	"github.com/k1-end/merge-pipeline/internal/gitcatalog"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/jobs"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
)

type Runner interface {
	ReviewRepository(context.Context, dbsql.AiProvider, dbsql.GitMergeRequest, dbsql.GitProject, dbsql.GitRevision) (ai.Result, error)
	Review(context.Context, dbsql.AiProvider, dbsql.GitMergeRequest, []dbsql.GitRevisionChange) (ai.Result, error)
}

// CompletedIntent can enqueue downstream jobs using the result transaction.
type CompletedIntent func(context.Context, pgx.Tx, dbsql.GitReview) error

type Service struct {
	pool      *pgxpool.Pool
	queries   *dbsql.Queries
	runner    Runner
	catalog   *gitcatalog.Catalog
	completed CompletedIntent
}

func New(pool *pgxpool.Pool, runner Runner, catalog *gitcatalog.Catalog, completed CompletedIntent) *Service {
	return &Service{pool: pool, queries: dbsql.New(pool), runner: runner, catalog: catalog, completed: completed}
}

type reviewJob struct {
	ReviewID int64 `json:"review_id"`
}

func (reviewJob) Kind() string { return "review" }

type conflict struct{ code, message string }

func (e conflict) Error() string { return e.message }

func (s *Service) reserve(ctx context.Context, queue *river.Client[pgx.Tx], mrID int64) (dbsql.GitReview, error) {
	var result dbsql.GitReview
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		result, err = s.reserveManual(ctx, tx, queue, mrID)
		return err
	})
	return result, err
}

func (s *Service) reserveManual(ctx context.Context, tx pgx.Tx, queue *river.Client[pgx.Tx], mrID int64) (dbsql.GitReview, error) {
	q := s.queries.WithTx(tx)
	mr, err := q.LockGitMergeRequest(ctx, mrID)
	if err != nil {
		return dbsql.GitReview{}, err
	}
	project, err := q.GetGitProject(ctx, mr.ProjectID)
	if err != nil {
		return dbsql.GitReview{}, err
	}
	source, err := q.GetGitSource(ctx, project.GitProject.SourceID)
	if err != nil {
		return dbsql.GitReview{}, err
	}
	if !project.GitProject.IsActive || !source.IsActive || !mr.CurrentRevisionID.Valid {
		return dbsql.GitReview{}, conflict{"review_ineligible", "The request needs an active source, project, and imported revision."}
	}
	return reserveRevision(ctx, tx, q, queue, project.GitProject, mr, false)
}

func reserveRevision(ctx context.Context, tx pgx.Tx, q *dbsql.Queries, queue *river.Client[pgx.Tx], project dbsql.GitProject, mr dbsql.GitMergeRequest, automatic bool) (dbsql.GitReview, error) {
	var provider dbsql.AiProvider
	var err error
	if project.AiProviderID.Valid {
		provider, err = q.GetAIProvider(ctx, project.AiProviderID.Int64)
	} else {
		provider, err = q.GetDefaultAIProvider(ctx)
	}
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !provider.IsActive) {
		return dbsql.GitReview{}, conflict{"provider_not_configured", "Configure an active AI provider for this project."}
	}
	if err != nil {
		return dbsql.GitReview{}, err
	}
	row, err := q.ReserveGitReview(ctx, dbsql.ReserveGitReviewParams{MergeRequestID: mr.ID, RevisionID: mr.CurrentRevisionID.Int64,
		ProviderID: provider.ID, ProviderVersion: provider.ConfigVersion, ProviderName: provider.Name, Model: provider.ModelName,
		InputPrice: provider.InputCostPerMillion, OutputPrice: provider.OutputCostPerMillion, Automatic: automatic})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, conflict{"review_exists", "A review has already been reserved."}
	}
	if err != nil {
		return row, err
	}
	inserted, err := queue.InsertTx(ctx, tx, reviewJob{ReviewID: row.ID}, nil)
	if err != nil {
		return row, err
	}
	row.JobID = bigint(inserted.Job.ID)
	return row, q.SetGitReviewJob(ctx, dbsql.SetGitReviewJobParams{ID: row.ID, JobID: row.JobID})
}

func bigint(id int64) pgtype.Int8 { return pgtype.Int8{Int64: id, Valid: true} }

func (s *Service) RegisterWorkers(workers *river.Workers) {
	river.AddWorker(workers, &publicationWorker{service: s})
	river.AddWorker(workers, &reviewWorker{service: s})
	river.AddWorker(workers, &automaticWorker{service: s})
	river.AddWorker(workers, &batchWorker{service: s})
	river.AddWorker(workers, &recoveryWorker{service: s})
}

type reviewWorker struct {
	river.WorkerDefaults[reviewJob]
	service *Service
}

func (w *reviewWorker) Work(ctx context.Context, job *river.Job[reviewJob]) error {
	s := w.service
	var review dbsql.GitReview
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var err error
		review, err = q.StartGitReview(ctx, dbsql.StartGitReviewParams{ID: job.Args.ReviewID, JobID: bigint(job.ID), Attempt: int32(job.Attempt)})
		if err != nil {
			return err
		}
		return appendLog(ctx, q, review.ID, "Review attempt started.\n")
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return jobs.Permanent("Review is no longer pending for this job.")
	}
	if err != nil {
		return errors.New("Review attempt could not be started.")
	}
	started := time.Now()
	result, runErr := s.runReview(ctx, review)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	status := "completed"
	var message pgtype.Text
	var providerFailure *ai.Failure
	var skipped conflict
	if runErr != nil {
		status = "queued"
		message = pgtype.Text{String: "Review attempt failed.", Valid: true}
		if errors.As(runErr, &providerFailure) {
			message.String = providerFailure.Message
			if !providerFailure.Retryable {
				status = "failed"
			}
		}
		if job.Attempt >= job.MaxAttempts {
			status = "failed"
		}
		if errors.As(runErr, &skipped) {
			status = "cancelled"
			message.String = skipped.message
		}
	}
	finish := dbsql.FinishGitReviewParams{ID: review.ID, Status: status, ErrorMessage: message, DurationMs: time.Since(started).Milliseconds(),
		Summary: result.Summary, InputTokens: result.InputTokens, OutputTokens: result.OutputTokens,
		CostUsd: (float64(result.InputTokens)*review.InputPrice + float64(result.OutputTokens)*review.OutputPrice) / 1e6}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		current, err := q.LockGitReview(ctx, review.ID)
		if err != nil {
			return err
		}
		if current.Status != "running" || current.Attempt != review.Attempt || current.JobID != review.JobID {
			return jobs.Permanent("Review attempt is no longer current.")
		}
		if err := q.FinishGitReview(ctx, finish); err != nil {
			return err
		}
		if runErr != nil {
			return appendLog(ctx, q, review.ID, message.String+"\n")
		}
		for _, finding := range result.Findings {
			line := pgtype.Int4{}
			if finding.Line != nil {
				line = pgtype.Int4{Int32: *finding.Line, Valid: true}
			}
			if err := q.InsertGitReviewFinding(ctx, dbsql.InsertGitReviewFindingParams{ReviewID: review.ID, FilePath: finding.Path, LineNumber: line,
				Side: finding.Side, CommentType: finding.Type, Severity: finding.Severity, Content: finding.Message}); err != nil {
				return err
			}
		}
		if err := appendLog(ctx, q, review.ID, "Review completed.\n"); err != nil {
			return err
		}
		if s.completed != nil {
			finished, err := q.GetGitReview(ctx, review.ID)
			if err != nil {
				return err
			}
			if err := s.completed(ctx, tx, finished); err != nil {
				return err
			}
		}
		_, err = river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
	var cancelled *river.JobCancelError
	if errors.As(err, &cancelled) {
		return cancelled
	}
	if err != nil {
		return errors.New("Review result could not be committed.")
	}
	if status == "failed" && providerFailure != nil && !providerFailure.Retryable {
		return jobs.Permanent(message.String)
	}
	if status == "cancelled" {
		return jobs.Permanent(message.String)
	}
	if runErr != nil {
		return errors.New(message.String)
	}
	return nil
}

func (s *Service) runReview(ctx context.Context, review dbsql.GitReview) (ai.Result, error) {
	mr, err := s.queries.GetGitMergeRequestDetail(ctx, review.MergeRequestID)
	if err != nil {
		return ai.Result{}, err
	}
	project, err := s.queries.GetGitProject(ctx, mr.GitMergeRequest.ProjectID)
	if err != nil {
		return ai.Result{}, err
	}
	source, err := s.queries.GetGitSource(ctx, project.GitProject.SourceID)
	if err != nil {
		return ai.Result{}, err
	}
	if !project.GitProject.IsActive || !source.IsActive {
		return ai.Result{}, &ai.Failure{Message: "The Git source or project is inactive."}
	}
	if review.Automatic && (!automaticEligible(project.GitProject, mr.GitMergeRequest) || mr.GitMergeRequest.CurrentRevisionID != bigint(review.RevisionID)) {
		return ai.Result{}, conflict{"review_ineligible", "The automatic review no longer matches the current request or settings."}
	}
	provider, err := s.queries.GetAIProvider(ctx, review.ProviderID)
	if err != nil {
		return ai.Result{}, err
	}
	if !provider.IsActive || provider.ConfigVersion != review.ProviderVersion {
		return ai.Result{}, &ai.Failure{Message: "AI provider settings changed since the review was queued."}
	}
	current, err := s.queries.GetGitReview(ctx, review.ID)
	if err != nil {
		return ai.Result{}, err
	}
	if current.Status != "running" || current.Attempt != review.Attempt {
		return ai.Result{}, conflict{"review_ineligible", "This review attempt is no longer active."}
	}
	if provider.ProviderType == "opencode" {
		revision, err := s.queries.GetGitRevision(ctx, review.RevisionID)
		if err != nil {
			return ai.Result{}, err
		}
		return s.runner.ReviewRepository(ctx, provider, mr.GitMergeRequest, project.GitProject, revision)
	}
	changes, err := s.queries.ListGitRevisionChanges(ctx, review.RevisionID)
	if err != nil {
		return ai.Result{}, err
	}
	return s.runner.Review(ctx, provider, mr.GitMergeRequest, changes)
}

func appendLog(ctx context.Context, q *dbsql.Queries, reviewID int64, text string) error {
	return q.AppendGitReviewLog(ctx, dbsql.AppendGitReviewLogParams{ReviewID: reviewID, Stream: "system", Text: text})
}
