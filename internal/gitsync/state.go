package gitsync

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/platform/database"
	"github.com/k1-end/merge-pipeline/internal/platform/jobs"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
)

const StateJobKind = "git_update_state"

type stateJob struct {
	RequestID     int64  `json:"merge_request_id"`
	RevisionID    int64  `json:"revision_id"`
	SourceVersion int64  `json:"source_version"`
	Epoch         int64  `json:"write_epoch"`
	Action        string `json:"action"`
}

func (stateJob) Kind() string { return StateJobKind }

var targets = map[string]string{"close": "closed", "reopen": "opened", "merge": "merged"}

var errStateUnavailable = errors.New("The requested action is unavailable for this merge request.")

func (s *Service) enqueueState(c *gin.Context, queue *river.Client[pgx.Tx]) {
	id, ok := decimalID(c.Param("id"))
	if !ok {
		web.Fail(c, http.StatusNotFound, "not_found", "Git merge request not found.")
		return
	}
	var input struct {
		Action string `json:"action"`
	}
	if c.ShouldBindJSON(&input) != nil || targets[input.Action] == "" {
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, web.ErrorBody{Code: "validation_failed", Message: "Check the highlighted fields.", Fields: map[string]string{"action": "Choose close, reopen, or merge."}})
		return
	}
	ctx := c.Request.Context()
	var jobID int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := q.GetGitMergeRequestDetail(ctx, id)
		if err != nil {
			return err
		}
		mr := row.GitMergeRequest
		project, err := q.GetGitProject(ctx, mr.ProjectID)
		if err != nil {
			return err
		}
		source, err := q.GetGitSource(ctx, project.GitProject.SourceID)
		if err != nil {
			return err
		}
		epoch, err := database.WriteEpoch(ctx, tx)
		if err != nil {
			return err
		}
		if !project.GitProject.IsActive || !source.IsActive || !mr.CurrentRevisionID.Valid || !eligibleState(mr.State, input.Action) {
			return errStateUnavailable
		}
		result, err := queue.InsertTx(ctx, tx, stateJob{RequestID: id, RevisionID: mr.CurrentRevisionID.Int64, SourceVersion: source.ConnectionVersion, Epoch: epoch, Action: input.Action}, nil)
		if err != nil {
			return err
		}
		jobID = result.Job.ID
		return nil
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		web.Fail(c, http.StatusNotFound, "not_found", "Git merge request not found.")
	case errors.Is(err, database.ErrWriteFenceClosed):
		web.Fail(c, http.StatusConflict, "upstream_writes_fenced", err.Error())
	case errors.Is(err, errStateUnavailable):
		web.Fail(c, http.StatusConflict, "state_unavailable", err.Error())
	case err != nil:
		web.Fail(c, http.StatusServiceUnavailable, "state_unavailable", "The Git state action could not be queued.")
	default:
		c.JSON(http.StatusAccepted, gin.H{"job_id": strconv.FormatInt(jobID, 10)})
	}
}

func eligibleState(state, action string) bool {
	return (action == "reopen" && state == "closed") || (action == "close" && (state == "opened" || state == "draft")) || (action == "merge" && state == "opened")
}

type stateWorker struct {
	river.WorkerDefaults[stateJob]
	sync *Service
}

func (w *stateWorker) Work(ctx context.Context, job *river.Job[stateJob]) error {
	s := w.sync
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := q.GetGitMergeRequestDetail(ctx, job.Args.RequestID)
		if err != nil {
			return err
		}
		if err := q.LockGitProjectSync(ctx, row.GitMergeRequest.ProjectID); err != nil {
			return err
		}
		row, err = q.GetGitMergeRequestDetail(ctx, job.Args.RequestID)
		if err != nil {
			return err
		}
		mr := row.GitMergeRequest
		projectRow, err := q.GetGitProject(ctx, mr.ProjectID)
		if err != nil {
			return err
		}
		source, err := q.LockGitSource(ctx, projectRow.GitProject.SourceID)
		if err != nil {
			return err
		}
		project, err := q.LockGitProject(ctx, mr.ProjectID)
		if err != nil {
			return err
		}
		if !project.IsActive || !source.IsActive || source.ConnectionVersion != job.Args.SourceVersion || mr.CurrentRevisionID.Int64 != job.Args.RevisionID {
			return errStateUnavailable
		}
		epoch, err := database.WriteEpoch(ctx, tx)
		if err != nil {
			return err
		}
		if epoch != job.Args.Epoch {
			return database.ErrWriteFenceClosed
		}
		client, err := s.catalog.ClientForSource(source)
		if err != nil {
			return jobs.Permanent("Git source is unavailable for the state action.")
		}
		state, head, err := client.RequestState(ctx, project.ExternalID, project.FullName, mr.ExternalIid, mr.ExternalID)
		if err != nil {
			return err
		}
		if targets[job.Args.Action] != state {
			if !eligibleState(state, job.Args.Action) {
				return errStateUnavailable
			}
			revision, err := q.GetGitRevision(ctx, job.Args.RevisionID)
			if err != nil {
				return err
			}
			if job.Args.Action == "merge" && revision.HeadSha != head {
				return errStateUnavailable
			}
			guard := database.GuardUpstreamWrite(tx, job.Args.Epoch)
			if err := client.UpdateState(ctx, guard, project.ExternalID, project.FullName, mr.ExternalIid, job.Args.Action, revision.HeadSha); err != nil {
				return err
			}
		}
		started := time.Now().UTC()
		counts, err := s.importRequest(ctx, tx, q, project, sourceBinding(source), mr.ExternalIid, false, false)
		if err != nil {
			return err
		}
		if err := recordSync(ctx, q, project.ID, "state", started, counts, nil); err != nil {
			return err
		}
		_, err = river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
	var remote *gitremote.Failure
	switch {
	case err == nil:
		return nil
	case errors.Is(err, database.ErrWriteFenceClosed), errors.Is(err, errStateUnavailable):
		return jobs.Permanent(err.Error())
	case errors.As(err, &remote):
		if remote.Retryable {
			return remote
		}
		return jobs.Permanent(remote.Message)
	default:
		return errors.New("Git state action or refresh could not be completed.")
	}
}
