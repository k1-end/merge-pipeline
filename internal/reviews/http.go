package reviews

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/riverqueue/river"
)

func (s *Service) Register(api *gin.RouterGroup, queue *river.Client[pgx.Tx]) {
	api.GET("/dashboard", s.dashboard)
	api.GET("/merge-requests", s.listRequests)
	api.POST("/merge-requests/review-filtered", func(c *gin.Context) { enqueueBatch(c, queue) })
	api.GET("/reviews", s.listReviews)
	api.GET("/jobs", s.listJobs)
	api.GET("/jobs/:id", s.job)
	api.POST("/jobs/:id/cancel", func(c *gin.Context) { s.cancelJob(c, queue) })
	api.POST("/merge-requests/:id/review", func(c *gin.Context) {
		id, ok := pathID(c)
		if !ok {
			return
		}
		row, err := s.reserve(c.Request.Context(), queue, id)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusAccepted, gin.H{"job_id": idString(row.JobID.Int64), "review_id": idString(row.ID)})
	})
	api.GET("/reviews/:id", s.detail)
	api.GET("/reviews/:id/execution-log", s.logs)
	api.POST("/reviews/:id/comments", s.requestPublication(queue, false))
	api.POST("/merge-requests/:id/comments", s.requestPublication(queue, true))
	api.PATCH("/reviews/:id/findings/:finding/resolution", s.resolveFinding)
	api.POST("/reviews/:id/rerun", func(c *gin.Context) {
		id, ok := pathID(c)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		previous, err := s.queries.GetGitReview(ctx, id)
		if err != nil {
			fail(c, err)
			return
		}
		if previous.Status == "queued" || previous.Status == "running" {
			fail(c, conflict{"review_exists", "Wait for the active review to finish or cancel it before rerunning."})
			return
		}
		row, err := s.reserve(ctx, queue, previous.MergeRequestID)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusAccepted, gin.H{"job_id": idString(row.JobID.Int64), "review_id": idString(row.ID)})
	})
}

func idString(id int64) string { return strconv.FormatInt(id, 10) }

func pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 || idString(id) != raw {
		fail(c, pgx.ErrNoRows)
		return 0, false
	}
	return id, true
}

func fail(c *gin.Context, err error) {
	var issue conflict
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		web.Fail(c, http.StatusNotFound, "not_found", "Review resource not found.")
	case errors.As(err, &issue):
		web.Fail(c, http.StatusConflict, issue.code, issue.message)
	default:
		web.Fail(c, http.StatusServiceUnavailable, "review_unavailable", "The review operation is unavailable.")
	}
}

func (s *Service) detail(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	review, err := s.queries.GetGitReview(ctx, id)
	if err != nil {
		fail(c, err)
		return
	}
	mr, err := s.queries.GetGitMergeRequestDetail(ctx, review.MergeRequestID)
	if err != nil {
		fail(c, err)
		return
	}
	revision, err := s.queries.GetGitRevision(ctx, review.RevisionID)
	if err != nil {
		fail(c, err)
		return
	}
	findings, err := s.queries.ListGitReviewFindings(ctx, id)
	if err != nil {
		fail(c, err)
		return
	}
	items := make([]gin.H, 0, len(findings))
	for _, finding := range findings {
		items = append(items, gin.H{"id": idString(finding.ID), "file_path": finding.FilePath, "line_number": finding.LineNumber, "side": finding.Side,
			"comment_type": finding.CommentType, "severity": finding.Severity, "content": finding.Content, "resolved": finding.Resolved,
			"publication_status": finding.PublicationStatus, "publication_error": finding.PublicationError, "anchor": json.RawMessage(finding.Anchor)})
	}
	c.JSON(http.StatusOK, gin.H{"id": idString(review.ID), "job_id": idString(review.JobID.Int64), "merge_request_id": idString(review.MergeRequestID), "title": mr.GitMergeRequest.Title,
		"head_sha": revision.HeadSha, "base_sha": revision.BaseSha, "start_sha": revision.StartSha, "provider": review.ProviderName, "model": review.Model,
		"status": review.Status, "input_tokens": review.InputTokens, "output_tokens": review.OutputTokens, "cost_usd": review.CostUsd, "duration_ms": review.DurationMs,
		"summary": review.Summary, "error_message": review.ErrorMessage, "created_at": review.CreatedAt, "completed_at": review.CompletedAt, "findings": items})
}

func (s *Service) logs(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	after, err := strconv.ParseInt(c.DefaultQuery("after_sequence", "0"), 10, 64)
	if err != nil || after < 0 {
		web.Fail(c, http.StatusUnprocessableEntity, "validation_failed", "Use a nonnegative log sequence.")
		return
	}
	ctx := c.Request.Context()
	review, err := s.queries.GetGitReview(ctx, id)
	if err != nil {
		fail(c, err)
		return
	}
	rows, err := s.queries.ListGitReviewLogs(ctx, dbsql.ListGitReviewLogsParams{ReviewID: id, Sequence: after})
	if err != nil {
		fail(c, err)
		return
	}
	more := len(rows) > 100
	if more {
		rows = rows[:100]
	}
	items := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		items = append(items, gin.H{"sequence": row.Sequence, "stream": row.Stream, "text": row.Text})
		after = row.Sequence
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "next_sequence": after, "has_more": more, "status": review.Status})
}
