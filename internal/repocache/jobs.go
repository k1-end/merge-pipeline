package repocache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/k1-end/merge-pipeline/internal/gitcatalog"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/jobs"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
)

const JobKind = "git_clone_cache"

type Service struct {
	pool    *pgxpool.Pool
	queries *dbsql.Queries
	catalog *gitcatalog.Catalog
	root    string
}

func New(pool *pgxpool.Pool, catalog *gitcatalog.Catalog, root string) *Service {
	return &Service{pool: pool, queries: dbsql.New(pool), catalog: catalog, root: root}
}

type cacheJob struct {
	ProjectID int64  `json:"project_id"`
	Binding   string `json:"binding"`
}

func (cacheJob) Kind() string { return JobKind }

func cacheBinding(project dbsql.GitProject, source dbsql.GitSource) string {
	sum := sha256.Sum256([]byte(project.CloneUrl + "\x00" + project.FullName + "\x00" + strconv.FormatInt(source.ConnectionVersion, 10)))
	return hex.EncodeToString(sum[:])
}

func (s *Service) Register(api *gin.RouterGroup, queue *river.Client[pgx.Tx]) {
	api.POST("/projects/:id/clone-cache", func(c *gin.Context) { s.enqueue(c, queue) })
}

var errUnavailable = errors.New("The project requires an active Git source and a clone URL.")

func (s *Service) enqueue(c *gin.Context, queue *river.Client[pgx.Tx]) {
	projectID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || projectID <= 0 || strconv.FormatInt(projectID, 10) != c.Param("id") {
		web.Fail(c, http.StatusNotFound, "not_found", "Git project not found.")
		return
	}
	ctx := c.Request.Context()
	var jobID int64
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		project, err := q.LockGitProject(ctx, projectID)
		if err != nil {
			return err
		}
		source, err := q.GetGitSource(ctx, project.SourceID)
		if err != nil {
			return err
		}
		if !project.IsActive || !source.IsActive || project.CloneUrl == "" {
			return errUnavailable
		}
		insert, err := queue.InsertTx(ctx, tx, cacheJob{ProjectID: projectID, Binding: cacheBinding(project, source)}, &river.InsertOpts{
			UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
				rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable, rivertype.JobStateRunning, rivertype.JobStateScheduled,
			}},
		})
		if err != nil {
			return err
		}
		jobID = insert.Job.ID
		return q.QueueRepositoryCache(ctx, dbsql.QueueRepositoryCacheParams{ID: projectID, CacheJobID: jobReference(jobID)})
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		web.Fail(c, http.StatusNotFound, "not_found", "Git project not found.")
	case errors.Is(err, errUnavailable):
		web.Fail(c, http.StatusConflict, "cache_unavailable", errUnavailable.Error())
	case err != nil:
		web.Fail(c, http.StatusServiceUnavailable, "cache_unavailable", "The cache job could not be queued.")
	default:
		c.JSON(http.StatusAccepted, gin.H{"job_id": strconv.FormatInt(jobID, 10)})
	}
}

func jobReference(id int64) pgtype.Int8 { return pgtype.Int8{Int64: id, Valid: true} }

func (s *Service) RegisterWorkers(workers *river.Workers) {
	river.AddWorker(workers, &cacheWorker{service: s})
}

type cacheWorker struct {
	river.WorkerDefaults[cacheJob]
	service *Service
}

func (w *cacheWorker) Work(ctx context.Context, job *river.Job[cacheJob]) error {
	s := w.service
	row, err := s.queries.GetGitProject(ctx, job.Args.ProjectID)
	if err != nil {
		return errors.New("Git project is unavailable.")
	}
	project := row.GitProject
	if project.CacheJobID != jobReference(job.ID) {
		return jobs.Permanent("A newer cache operation replaced this job.")
	}
	source, err := s.queries.GetGitSource(ctx, project.SourceID)
	if err != nil {
		return errors.New("Git source is unavailable.")
	}
	var refreshErr error
	if !project.IsActive || !source.IsActive || cacheBinding(project, source) != job.Args.Binding {
		refreshErr = errors.New("Git source or project changed before cache refresh.")
	} else {
		remote, err := s.catalog.ClientForSource(source)
		if err != nil {
			refreshErr = err
		} else {
			refreshErr = s.refresh(ctx, project, remote)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	finish := dbsql.FinishRepositoryCacheParams{ID: project.ID, CacheJobID: project.CacheJobID, CacheStatus: "ready"}
	if refreshErr != nil {
		finish.CacheStatus = "failed"
		finish.CacheError = pgtype.Text{String: refreshErr.Error(), Valid: true}
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.queries.WithTx(tx).FinishRepositoryCache(ctx, finish); err != nil {
			return err
		}
		if refreshErr != nil {
			return nil
		}
		_, err := river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
	if err != nil {
		return errors.New("Cache status could not be saved.")
	}
	if refreshErr != nil {
		return jobs.Permanent(finish.CacheError.String)
	}
	return nil
}
