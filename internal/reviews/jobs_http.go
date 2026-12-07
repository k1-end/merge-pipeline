package reviews

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/k1-end/merge-pipeline/internal/ai"
	"github.com/k1-end/merge-pipeline/internal/gitsync"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/k1-end/merge-pipeline/internal/repocache"
	"github.com/k1-end/merge-pipeline/internal/sizelabels"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

type jobView struct {
	ID          int64   `json:"id,string"`
	Kind        string  `json:"kind"`
	Queue       string  `json:"queue"`
	State       string  `json:"state"`
	Attempt     int     `json:"attempt"`
	MaxAttempts int     `json:"max_attempts"`
	ReviewID    *string `json:"review_id"`
	Cancellable bool    `json:"cancellable"`
}

var applicationKinds = []string{"review", "review_batch", "git_ingest_webhook", "git_discover_projects", "git_sync_project", "git_sync_all", ai.ConnectionJobKind, repocache.JobKind, gitsync.StateJobKind, publicationJobKind, sizelabels.BackfillKind, sizelabels.LabelKind}

const jobQuery = `SELECT j.id, j.kind, j.queue, j.state, j.attempt, j.max_attempts, r.id, coalesce(r.status, '')
FROM river_job j LEFT JOIN git_reviews r ON r.job_id = j.id WHERE j.kind = ANY($1::text[])`

func scanJob(row pgx.Row) (jobView, error) {
	var job jobView
	var reviewID pgtype.Int8
	var status string
	err := row.Scan(&job.ID, &job.Kind, &job.Queue, &job.State, &job.Attempt, &job.MaxAttempts, &reviewID, &status)
	if reviewID.Valid {
		id := idString(reviewID.Int64)
		job.ReviewID = &id
		job.Cancellable = canCancel(status, job.State)
		if status == "cancelled" {
			job.State = "cancelled"
		}
	}
	return job, err
}

func canCancel(status, state string) bool {
	return (status == "queued" || status == "running") && state != "cancelled" && state != "completed" && state != "discarded"
}

func (s *Service) jobRows(ctx context.Context, limit, offset int32, active bool) ([]jobView, error) {
	rows, err := s.pool.Query(ctx, jobQuery+`
		AND (NOT $2::boolean OR (j.finalized_at IS NULL AND coalesce(r.status, '') NOT IN ('completed','failed','cancelled')))
		ORDER BY j.id DESC LIMIT $3 OFFSET $4`, applicationKinds, active, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]jobView, 0)
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, job)
	}
	return items, rows.Err()
}

func (s *Service) listJobs(c *gin.Context) {
	page, ok := web.ParsePagination(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	items, err := s.jobRows(ctx, page.Size, page.Offset(), false)
	if err == nil {
		err = s.pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind = ANY($1::text[])`, applicationKinds).Scan(&page.Total)
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "page": page})
}

func (s *Service) job(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	job, err := scanJob(s.pool.QueryRow(c.Request.Context(), jobQuery+` AND j.id = $2`, applicationKinds, id))
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, job)
}

func (s *Service) cancelJob(c *gin.Context, queue *river.Client[pgx.Tx]) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var reviewID int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		review, err := q.GetGitReviewByJob(ctx, bigint(id))
		if err != nil {
			return err
		}
		review, err = q.LockGitReview(ctx, review.ID)
		if err != nil {
			return err
		}
		job, err := queue.JobGetTx(ctx, tx, id)
		if errors.Is(err, rivertype.ErrNotFound) {
			return pgx.ErrNoRows
		}
		if err != nil {
			return err
		}
		if !canCancel(review.Status, string(job.State)) {
			return conflict{"job_not_cancellable", "This review job can no longer be cancelled."}
		}
		const message = "Review cancelled by staff."
		if _, err := queue.JobCancelTx(ctx, tx, id); err != nil {
			return err
		}
		reviewID = review.ID
		if err := q.FinishGitReview(ctx, dbsql.FinishGitReviewParams{ID: review.ID, Status: "cancelled", ErrorMessage: pgtype.Text{String: message, Valid: true}}); err != nil {
			return err
		}
		return appendLog(ctx, q, review.ID, message+"\n")
	})
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": idString(id), "state": "cancelled", "review_id": idString(reviewID), "cancellable": false})
}
