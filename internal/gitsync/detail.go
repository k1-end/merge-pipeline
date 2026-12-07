package gitsync

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
)

func (s *Service) registerDetail(api *gin.RouterGroup) {
	api.GET("/merge-requests/:id", s.detail)
}

type changeView struct {
	ID      int64  `json:"id,string"`
	Kind    string `json:"change_type"`
	Path    string `json:"file_path"`
	OldPath string `json:"old_path"`
	Diff    string `json:"diff"`
}

func (s *Service) detail(c *gin.Context) {
	id, ok := decimalID(c.Param("id"))
	if !ok {
		web.Fail(c, http.StatusNotFound, "not_found", "Merge request not found.")
		return
	}
	ctx := c.Request.Context()
	row, err := s.queries.GetGitMergeRequestDetail(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		web.Fail(c, http.StatusNotFound, "not_found", "Merge request not found.")
		return
	}
	if err != nil || !row.GitMergeRequest.CurrentRevisionID.Valid {
		web.Fail(c, http.StatusServiceUnavailable, "sync_unavailable", "Merge request details are unavailable.")
		return
	}
	mr := row.GitMergeRequest
	files, err := s.queries.ListGitRevisionChanges(ctx, mr.CurrentRevisionID.Int64)
	if err != nil {
		web.Fail(c, http.StatusServiceUnavailable, "sync_unavailable", "Merge request changes are unavailable.")
		return
	}
	changes := make([]changeView, 0, len(files))
	for _, file := range files {
		changes = append(changes, changeView{file.ID, file.ChangeType, file.FilePath, file.OldPath, file.Diff})
	}
	rows, err := s.queries.ListGitDiscussions(ctx, mr.ID)
	if err != nil {
		web.Fail(c, http.StatusServiceUnavailable, "sync_unavailable", "Merge request discussions are unavailable.")
		return
	}
	type discussionView struct {
		ID              int64   `json:"id,string"`
		LinkedFindingID *string `json:"linked_finding_id"`
		gitremote.Discussion
	}
	discussions := make([]discussionView, 0, len(rows))
	for _, row := range rows {
		var item gitremote.Discussion
		if err := json.Unmarshal(row.Details, &item); err != nil {
			web.Fail(c, http.StatusServiceUnavailable, "sync_unavailable", "Merge request discussions are unavailable.")
			return
		}
		var finding *string
		if row.LinkedFindingID != 0 {
			id := strconv.FormatInt(row.LinkedFindingID, 10)
			finding = &id
		}
		discussions = append(discussions, discussionView{ID: row.ID, Discussion: item, LinkedFindingID: finding})
	}
	reviewRows, err := s.queries.ListGitRequestReviews(ctx, mr.ID)
	if err != nil {
		web.Fail(c, http.StatusServiceUnavailable, "sync_unavailable", "Merge request reviews are unavailable.")
		return
	}
	reviews := make([]gin.H, 0, len(reviewRows))
	for _, row := range reviewRows {
		reviews = append(reviews, gin.H{"id": strconv.FormatInt(row.ID, 10), "provider": row.ProviderName, "status": row.Status, "created_at": row.CreatedAt.Time.UTC()})
	}
	var size *string
	result, err := s.queries.GetSizeResult(ctx, mr.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		web.Fail(c, http.StatusServiceUnavailable, "sync_unavailable", "Merge request size is unavailable.")
		return
	}
	if result.Status == "completed" {
		size = &result.Label
	}
	c.JSON(http.StatusOK, gin.H{
		"id": strconv.FormatInt(mr.ID, 10), "external_iid": strconv.FormatInt(mr.ExternalIid, 10),
		"project_id": strconv.FormatInt(mr.ProjectID, 10), "project": row.ProjectName, "title": mr.Title,
		"description": mr.Description, "author_username": mr.AuthorUsername, "state": mr.State,
		"source_branch": mr.SourceBranch, "target_branch": mr.TargetBranch, "web_url": mr.WebUrl,
		"updated_at": mr.ExternalUpdatedAt.Time.UTC(), "size": size, "discussion_error": mr.DiscussionError,
		"changes": changes, "reviews": reviews, "discussions": discussions,
	})
}
