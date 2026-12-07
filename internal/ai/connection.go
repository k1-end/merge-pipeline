package ai

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/jobs"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
)

const ConnectionJobKind = "ai_provider_test"

type testJob struct {
	ProviderID int64 `json:"provider_id"`
	Version    int64 `json:"config_version"`
}

func (testJob) Kind() string { return ConnectionJobKind }

var errInactiveProvider = errors.New("Activate the provider before testing it.")

func (s *Service) enqueueTest(c *gin.Context, queue *river.Client[pgx.Tx]) {
	id, ok := providerID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var jobID int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		provider, err := q.GetAIProvider(ctx, id)
		if err != nil {
			return err
		}
		if !provider.IsActive {
			return errInactiveProvider
		}
		result, err := queue.InsertTx(ctx, tx, testJob{ProviderID: id, Version: provider.ConfigVersion}, &river.InsertOpts{
			UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
				rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable, rivertype.JobStateRunning, rivertype.JobStateScheduled,
			}},
		})
		if err != nil {
			return err
		}
		jobID = result.Job.ID
		return q.RecordAIProviderTest(ctx, dbsql.RecordAIProviderTestParams{JobID: jobID, ProviderID: id, ConfigVersion: provider.ConfigVersion})
	})
	if errors.Is(err, errInactiveProvider) {
		web.Fail(c, http.StatusConflict, "provider_inactive", errInactiveProvider.Error())
		return
	}
	if err != nil {
		providerError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"job_id": strconv.FormatInt(jobID, 10)})
}

func (s *Service) RegisterWorkers(workers *river.Workers) {
	river.AddWorker(workers, &testWorker{service: s})
}

type testWorker struct {
	river.WorkerDefaults[testJob]
	service *Service
}

func (w *testWorker) Work(ctx context.Context, job *river.Job[testJob]) error {
	s := w.service
	provider, err := s.queries.GetAIProvider(ctx, job.Args.ProviderID)
	if err != nil {
		return errors.New("AI provider settings are unavailable.")
	}
	status := "completed"
	var message pgtype.Text
	if !provider.IsActive || provider.ConfigVersion != job.Args.Version {
		status = "cancelled"
		message = pgtype.Text{String: "AI provider settings changed before the connection test.", Valid: true}
	} else if err := s.checkConnection(ctx, provider); err != nil {
		status = "failed"
		message = pgtype.Text{String: err.Error(), Valid: true}
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := q.FinishAIProviderTest(ctx, dbsql.FinishAIProviderTestParams{JobID: job.ID, Status: status, ErrorMessage: message}); err != nil {
			return err
		}
		if status != "completed" {
			return nil
		}
		_, err := river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
	if err != nil {
		return errors.New("AI provider test result could not be saved.")
	}
	if message.Valid {
		return jobs.Permanent(message.String)
	}
	return nil
}

func (s *Service) checkConnection(ctx context.Context, provider dbsql.AiProvider) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	provider.MaxTokensPerRequest = min(provider.MaxTokensPerRequest, 32)
	_, err := s.complete(ctx, provider, "This is a connection test.", "Reply with a short acknowledgement.")
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &Failure{Message: "AI provider connection test timed out."}
	}
	return err
}
