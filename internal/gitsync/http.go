package gitsync

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/riverqueue/river"
)

func (s *Service) Register(api *gin.RouterGroup, queue *river.Client[pgx.Tx]) {
	s.registerDetail(api)
	api.POST("/sync", s.requestSync(queue, false))
	api.POST("/projects/:id/sync", s.requestSync(queue, true))
	api.GET("/sync-logs", s.syncLogs)
	api.POST("/merge-requests/:id/state", func(c *gin.Context) { s.enqueueState(c, queue) })
}

func (s *Service) requestSync(queue *river.Client[pgx.Tx], single bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		var id int64
		if single {
			var ok bool
			id, ok = decimalID(c.Param("id"))
			if !ok {
				web.Fail(c, http.StatusNotFound, "not_found", "Git project not found.")
				return
			}
			row, err := s.queries.GetGitProject(ctx, id)
			if errors.Is(err, pgx.ErrNoRows) {
				web.Fail(c, http.StatusNotFound, "not_found", "Git project not found.")
				return
			}
			if err != nil {
				web.Fail(c, http.StatusServiceUnavailable, "sync_unavailable", "Git project could not be loaded.")
				return
			}
			if !row.GitProject.IsActive {
				web.Fail(c, http.StatusConflict, "project_inactive", "Git project is inactive.")
				return
			}
		}
		jobID, err := EnqueueSync(ctx, queue, id, false)
		if err != nil {
			web.Fail(c, http.StatusServiceUnavailable, "sync_unavailable", "Git sync could not be queued.")
			return
		}
		c.JSON(http.StatusAccepted, gin.H{"job_id": strconv.FormatInt(jobID, 10)})
	}
}

func (s *Service) syncLogs(c *gin.Context) {
	page, ok := web.ParsePagination(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	rows, err := s.queries.ListGitSyncLogs(ctx, dbsql.ListGitSyncLogsParams{Limit: page.Size, Offset: page.Offset()})
	if err == nil {
		page.Total, err = s.queries.CountGitSyncLogs(ctx)
	}
	if err != nil {
		web.Fail(c, http.StatusServiceUnavailable, "sync_unavailable", "Git sync logs are unavailable.")
		return
	}
	type logView struct {
		ID        int64  `json:"id,string"`
		ProjectID int64  `json:"project_id,string"`
		Operation string `json:"operation"`
		Status    string `json:"status"`
		syncCounts
		Errors      []string  `json:"errors"`
		StartedAt   time.Time `json:"started_at"`
		CompletedAt time.Time `json:"completed_at"`
	}
	items := make([]logView, 0, len(rows))
	for _, row := range rows {
		items = append(items, logView{ID: row.ID, ProjectID: row.ProjectID, Operation: row.Operation, Status: row.Status,
			syncCounts: syncCounts{New: row.NewCount, Updated: row.UpdatedCount}, Errors: row.Errors, StartedAt: row.StartedAt.Time.UTC(), CompletedAt: row.CompletedAt.Time.UTC()})
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "page": page})
}
