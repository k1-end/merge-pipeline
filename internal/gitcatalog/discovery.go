package gitcatalog

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/jobs"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
)

type discoveryArgs struct {
	SourceID int64 `json:"source_id"`
	Version  int64 `json:"connection_version"`
}

func (discoveryArgs) Kind() string { return "git_discover_projects" }

func (s *Catalog) enqueueDiscovery(queue *river.Client[pgx.Tx]) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := id(c)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		var jobID int64
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			source, err := s.queries.WithTx(tx).LockGitSource(ctx, id)
			if err != nil {
				return err
			}
			if err := checkDiscoverable(source); err != nil {
				return err
			}
			result, err := queue.InsertTx(ctx, tx, discoveryArgs{SourceID: id, Version: source.ConnectionVersion}, nil)
			if err == nil {
				jobID = result.Job.ID
			}
			return err
		})
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusAccepted, gin.H{"job_id": strconv.FormatInt(jobID, 10)})
	}
}

func checkDiscoverable(source dbsql.GitSource) error {
	if !source.IsActive {
		return conflict{"source_inactive", "The Git source is inactive."}
	}
	if len(source.AccessToken) == 0 {
		return conflict{"source_token_required", "Set an access token before discovering projects."}
	}
	return nil
}

type DiscoveredProjectSync func(context.Context, pgx.Tx, *river.Client[pgx.Tx], int64) error

func (s *Catalog) RegisterWorkers(workers *river.Workers, enqueueSync DiscoveredProjectSync) {
	river.AddWorker(workers, &discoverWorker{catalog: s, enqueueSync: enqueueSync})
}

type discoverWorker struct {
	river.WorkerDefaults[discoveryArgs]
	catalog     *Catalog
	enqueueSync DiscoveredProjectSync
}

func (*discoverWorker) Timeout(*river.Job[discoveryArgs]) time.Duration { return 5 * time.Minute }

func (w *discoverWorker) Work(ctx context.Context, job *river.Job[discoveryArgs]) error {
	s := w.catalog
	source, err := s.queries.GetGitSource(ctx, job.Args.SourceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return jobs.Permanent("Git source no longer exists.")
	}
	if err != nil {
		return errors.New("Git source could not be loaded.")
	}
	if source.ConnectionVersion != job.Args.Version || checkDiscoverable(source) != nil {
		return jobs.Permanent("Git source changed since discovery was queued.")
	}
	client, err := s.ClientForSource(source)
	if err != nil {
		return jobs.Permanent(err.Error())
	}
	// Fetch before taking database locks. Cap total retained metadata as well
	// as response sizes so a very large source cannot grow memory unbounded.
	var discovered []gitremote.Project
	var totalBytes int
	for project, err := range client.Projects(ctx) {
		if err != nil {
			var failure *gitremote.Failure
			if errors.As(err, &failure) && !failure.Retryable {
				return jobs.Permanent(failure.Message)
			}
			return err
		}
		totalBytes += len(project.Name) + len(project.FullName) + len(project.WebURL) + len(project.CloneURL) + len(project.DefaultBranch)
		if totalBytes > 32<<20 {
			return jobs.Permanent("Git project discovery exceeded the metadata limit.")
		}
		discovered = append(discovered, project)
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		current, err := q.LockGitSource(ctx, source.ID)
		if err != nil {
			return err
		}
		if current.ConnectionVersion != source.ConnectionVersion {
			return jobs.Permanent("Git source changed during discovery.")
		}
		for _, project := range discovered {
			stored, err := q.UpsertDiscoveredGitProject(ctx, dbsql.UpsertDiscoveredGitProjectParams{
				SourceID: source.ID, ExternalID: project.ID, Name: project.Name, FullName: project.FullName,
				WebUrl: project.WebURL, CloneUrl: project.CloneURL, DefaultBranch: project.DefaultBranch,
			})
			if err != nil {
				return err
			}
			if stored.IsActive && w.enqueueSync != nil {
				if err := w.enqueueSync(ctx, tx, river.ClientFromContext[pgx.Tx](ctx), stored.ID); err != nil {
					return err
				}
			}
		}
		_, err = river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
	if err != nil {
		var cancelled *river.JobCancelError
		if errors.As(err, &cancelled) {
			return cancelled
		}
		return errors.New("Git project discovery could not be committed.")
	}
	return nil
}
