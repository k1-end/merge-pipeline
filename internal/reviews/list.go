package reviews

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/riverqueue/river"
)

type requestFilter struct {
	Project string `json:"project"`
	Author  string `json:"author"`
	Name    string `json:"name"`
	State   string `json:"status"`
	Review  string `json:"review_status"`
}

func (f requestFilter) projectID() int64 {
	id, _ := strconv.ParseInt(f.Project, 10, 64)
	return id
}

func (f *requestFilter) validate(c *gin.Context) bool {
	fields := make(map[string]string)
	if f.Project != "" && (f.projectID() <= 0 || idString(f.projectID()) != f.Project) {
		fields["project"] = "Select a valid project ID."
	}
	for name, value := range map[string]string{"author": f.Author, "name": f.Name} {
		if len(value) > 255 || strings.ContainsRune(value, 0) {
			fields[name] = "Enter search text of up to 255 bytes."
		}
	}
	switch f.State {
	case "":
		f.State = "opened"
	case "opened", "draft", "closed", "merged":
	default:
		fields["status"] = "Select a supported request state."
	}
	switch f.Review {
	case "pending":
		f.Review = "queued"
	case "processing":
		f.Review = "running"
	case "", "none", "failed", "completed", "cancelled":
	default:
		fields["review_status"] = "Select a supported review state."
	}
	if len(fields) != 0 {
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, web.ErrorBody{Code: "validation_failed", Message: "Check the highlighted fields.", Fields: fields})
		return false
	}
	return true
}

func (s *Service) listRequests(c *gin.Context) {
	page, ok := web.ParsePagination(c)
	if !ok {
		return
	}
	f := requestFilter{Project: c.Query("project"), Author: c.Query("author"), Name: c.Query("name"), State: c.Query("status"), Review: c.Query("review_status")}
	if !f.validate(c) {
		return
	}
	ctx := c.Request.Context()
	rows, err := s.queries.ListReviewRequests(ctx, dbsql.ListReviewRequestsParams{Limit: page.Size, Offset: page.Offset(), ProjectFilter: f.projectID(),
		AuthorFilter: f.Author, NameFilter: f.Name, StateFilter: f.State, ReviewFilter: f.Review})
	if err == nil {
		page.Total, err = s.queries.CountReviewRequests(ctx, dbsql.CountReviewRequestsParams{ProjectFilter: f.projectID(),
			AuthorFilter: f.Author, NameFilter: f.Name, StateFilter: f.State, ReviewFilter: f.Review})
	}
	if err != nil {
		fail(c, err)
		return
	}
	items := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		var latest gin.H
		var size *string
		if row.SizeLabel != "" {
			size = &row.SizeLabel
		}
		if row.ReviewID != 0 {
			latest = gin.H{"id": idString(row.ReviewID), "status": row.ReviewStatus}
		}
		items = append(items, gin.H{"id": idString(row.ID), "external_iid": idString(row.ExternalIid), "title": row.Title, "author_username": row.AuthorUsername,
			"state": row.State, "project_id": idString(row.ProjectID), "project": row.Project, "size": size, "latest_review": latest, "updated_at": row.ExternalUpdatedAt.Time.UTC()})
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "page": page})
}

func enqueueBatch(c *gin.Context, queue *river.Client[pgx.Tx]) {
	f, ok := web.ReadJSON[requestFilter](c)
	if !ok || !f.validate(c) {
		return
	}
	inserted, err := queue.Insert(c.Request.Context(), batchJob{Filter: *f}, nil)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"job_id": idString(inserted.Job.ID)})
}

func (s *Service) listReviews(c *gin.Context) {
	page, ok := web.ParsePagination(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	rows, err := s.queries.ListReviews(ctx, dbsql.ListReviewsParams{Limit: page.Size, Offset: page.Offset()})
	if err == nil {
		page.Total, err = s.queries.CountReviews(ctx)
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": reviewSummaries(rows), "page": page})
}

func reviewSummaries(rows []dbsql.ListReviewsRow) []gin.H {
	items := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		items = append(items, gin.H{"id": idString(row.ID), "merge_request_id": idString(row.MergeRequestID), "title": row.Title,
			"provider": row.ProviderName, "status": row.Status, "cost_usd": row.CostUsd, "created_at": row.CreatedAt.Time.UTC()})
	}
	return items
}

func (s *Service) dashboard(c *gin.Context) {
	ctx := c.Request.Context()
	metrics, err := s.queries.DashboardMetrics(ctx)
	if err != nil {
		fail(c, err)
		return
	}
	recent, err := s.queries.DashboardRecent(ctx)
	if err != nil {
		fail(c, err)
		return
	}
	reviews, err := s.queries.ListReviews(ctx, dbsql.ListReviewsParams{Limit: 6})
	if err != nil {
		fail(c, err)
		return
	}
	jobs, err := s.jobRows(ctx, 30, 0, true)
	if err != nil {
		fail(c, err)
		return
	}
	items := make([]gin.H, 0, len(recent))
	for _, row := range recent {
		items = append(items, gin.H{"id": idString(row.ID), "title": row.Title, "project": row.Project, "state": row.State, "opened_at": row.OpenedAt.Time.UTC()})
	}
	c.JSON(http.StatusOK, gin.H{"metrics": gin.H{"active": metrics.Active, "open": metrics.Open, "pending": metrics.Pending, "unresolved": metrics.Unresolved},
		"recent": items, "reviews": reviewSummaries(reviews), "jobs": jobs})
}
