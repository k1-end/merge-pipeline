package gitcatalog

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
)

type projectInput struct {
	SourceID      *string         `json:"source_id"`
	ExternalID    *string         `json:"external_id"`
	Name          *string         `json:"name"`
	FullName      *string         `json:"full_name"`
	WebURL        *string         `json:"web_url"`
	CloneURL      *string         `json:"clone_url"`
	DefaultBranch *string         `json:"default_branch"`
	ProviderID    json.RawMessage `json:"ai_provider_id"`
	Active        *bool           `json:"is_active"`
	AutoReview    *bool           `json:"auto_review_enabled"`
	ReviewDrafts  *bool           `json:"review_on_draft"`
	AutoPublish   *bool           `json:"auto_post_comments_enabled"`
}

type projectView struct {
	ID            int64      `json:"id,string"`
	SourceID      int64      `json:"source_id,string"`
	Source        string     `json:"source"`
	ExternalID    int64      `json:"external_id,string"`
	Name          string     `json:"name"`
	FullName      string     `json:"full_name"`
	WebURL        string     `json:"web_url"`
	CloneURL      string     `json:"clone_url"`
	DefaultBranch string     `json:"default_branch"`
	ProviderID    *string    `json:"ai_provider_id"`
	Provider      *string    `json:"provider"`
	Active        bool       `json:"is_active"`
	AutoReview    bool       `json:"auto_review_enabled"`
	ReviewDrafts  bool       `json:"review_on_draft"`
	AutoPublish   bool       `json:"auto_post_comments_enabled"`
	CacheStatus   string     `json:"cache_status"`
	CacheError    *string    `json:"cache_error"`
	LastSynced    *time.Time `json:"last_synced_at"`
}

func projectJSON(row dbsql.GitProject, source, provider string) projectView {
	view := projectView{
		ID: row.ID, SourceID: row.SourceID, Source: source, ExternalID: row.ExternalID,
		Name: row.Name, FullName: row.FullName, WebURL: row.WebUrl, CloneURL: row.CloneUrl,
		DefaultBranch: row.DefaultBranch, Active: row.IsActive, AutoReview: row.AutoReviewEnabled,
		ReviewDrafts: row.ReviewOnDraft, AutoPublish: row.AutoPostCommentsEnabled, CacheStatus: row.CacheStatus,
	}
	if row.CacheError.Valid {
		view.CacheError = &row.CacheError.String
	}
	if row.AiProviderID.Valid {
		id := strconv.FormatInt(row.AiProviderID.Int64, 10)
		view.ProviderID, view.Provider = &id, &provider
	}
	if row.LastSyncedAt.Valid {
		timestamp := row.LastSyncedAt.Time.UTC()
		view.LastSynced = &timestamp
	}
	return view
}

func (s *Catalog) listProjects(c *gin.Context) {
	page, ok := web.ParsePagination(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	rows, err := s.queries.ListGitProjects(ctx, dbsql.ListGitProjectsParams{Limit: page.Size, Offset: page.Offset()})
	if err != nil {
		fail(c, err)
		return
	}
	page.Total, err = s.queries.CountGitProjects(ctx)
	if err != nil {
		fail(c, err)
		return
	}
	items := make([]projectView, 0, len(rows))
	for _, row := range rows {
		items = append(items, projectJSON(row.GitProject, row.SourceName, row.ProviderName))
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "page": page})
}

func (s *Catalog) getProject(c *gin.Context) {
	id, ok := id(c)
	if !ok {
		return
	}
	row, err := s.queries.GetGitProject(c.Request.Context(), id)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, projectJSON(row.GitProject, row.SourceName, row.ProviderName))
}

func (s *Catalog) createProject(c *gin.Context) { s.saveProject(c, 0) }

func (s *Catalog) editProject(c *gin.Context) {
	id, ok := id(c)
	if ok {
		s.saveProject(c, id)
	}
}

func (s *Catalog) saveProject(c *gin.Context, id int64) {
	input, ok := web.ReadJSON[projectInput](c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var view projectView
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row := dbsql.GitProject{DefaultBranch: "main", IsActive: true}
		if id != 0 {
			var err error
			row, err = q.LockGitProject(ctx, id)
			if err != nil {
				return err
			}
		}
		row, err := input.apply(row)
		if err != nil {
			return err
		}
		view, err = persistProject(ctx, q, row)
		return err
	})
	if err != nil {
		fail(c, err)
		return
	}
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	c.JSON(status, view)
}

func persistProject(ctx context.Context, q *dbsql.Queries, row dbsql.GitProject) (projectView, error) {
	var provider string
	if row.AiProviderID.Valid {
		selected, err := q.GetAIProvider(ctx, row.AiProviderID.Int64)
		if errors.Is(err, pgx.ErrNoRows) {
			return projectView{}, invalidFields{"ai_provider_id": "Select an existing AI provider."}
		}
		if err != nil {
			return projectView{}, err
		}
		provider = selected.Name
	}
	if row.ID == 0 {
		// Prevent a concurrent source rebind from changing what the new ID identifies.
		source, err := q.LockGitSource(ctx, row.SourceID)
		if errors.Is(err, pgx.ErrNoRows) {
			return projectView{}, invalidFields{"source_id": "Select an existing Git source."}
		}
		if err != nil {
			return projectView{}, err
		}
		created, err := q.CreateGitProject(ctx, dbsql.CreateGitProjectParams{
			SourceID: row.SourceID, ExternalID: row.ExternalID, Name: row.Name, FullName: row.FullName,
			WebUrl: row.WebUrl, CloneUrl: row.CloneUrl, DefaultBranch: row.DefaultBranch, IsActive: row.IsActive,
			AutoReviewEnabled: row.AutoReviewEnabled, ReviewOnDraft: row.ReviewOnDraft,
			AutoPostCommentsEnabled: row.AutoPostCommentsEnabled, AiProviderID: row.AiProviderID,
		})
		return projectJSON(created, source.Name, provider), err
	}
	_, err := q.UpdateGitProject(ctx, dbsql.UpdateGitProjectParams{
		ID: row.ID, Name: row.Name, FullName: row.FullName, WebUrl: row.WebUrl, CloneUrl: row.CloneUrl,
		DefaultBranch: row.DefaultBranch, IsActive: row.IsActive, AutoReviewEnabled: row.AutoReviewEnabled,
		ReviewOnDraft: row.ReviewOnDraft, AutoPostCommentsEnabled: row.AutoPostCommentsEnabled, AiProviderID: row.AiProviderID,
	})
	if err != nil {
		return projectView{}, err
	}
	updated, err := q.GetGitProject(ctx, row.ID)
	return projectJSON(updated.GitProject, updated.SourceName, updated.ProviderName), err
}

func (input projectInput) apply(row dbsql.GitProject) (dbsql.GitProject, error) {
	set(&row.Name, input.Name)
	set(&row.FullName, input.FullName)
	set(&row.WebUrl, input.WebURL)
	set(&row.CloneUrl, input.CloneURL)
	set(&row.DefaultBranch, input.DefaultBranch)
	set(&row.IsActive, input.Active)
	set(&row.AutoReviewEnabled, input.AutoReview)
	set(&row.ReviewOnDraft, input.ReviewDrafts)
	set(&row.AutoPostCommentsEnabled, input.AutoPublish)
	fields := make(invalidFields)
	for _, identity := range []struct {
		field string
		input *string
		value *int64
	}{
		{"source_id", input.SourceID, &row.SourceID}, {"external_id", input.ExternalID, &row.ExternalID},
	} {
		if identity.input != nil {
			n, ok := positiveID(*identity.input)
			switch {
			case !ok:
				fields[identity.field] = "Enter a positive decimal ID."
			case row.ID != 0 && n != *identity.value:
				fields[identity.field] = "A project's upstream identity cannot be changed."
			default:
				*identity.value = n
			}
		} else if *identity.value == 0 {
			fields[identity.field] = "Enter a positive decimal ID."
		}
	}
	row.Name, row.FullName, row.DefaultBranch = strings.TrimSpace(row.Name), strings.TrimSpace(row.FullName), strings.TrimSpace(row.DefaultBranch)
	for _, field := range []struct {
		name, value string
		limit       int
	}{
		{"name", row.Name, 255}, {"full_name", row.FullName, 1024}, {"default_branch", row.DefaultBranch, 255},
	} {
		if !gitremote.ValidText(field.value, field.limit) {
			fields[field.name] = "Enter a valid value for this field."
		}
	}
	for field, value := range map[string]string{"web_url": row.WebUrl, "clone_url": row.CloneUrl} {
		if value != "" && gitremote.SafeLink(value) == "" {
			fields[field] = "Use an HTTP(S) URL without credentials, query, or fragment."
		}
	}
	if input.ProviderID != nil {
		var value *string
		if json.Unmarshal(input.ProviderID, &value) != nil {
			fields["ai_provider_id"] = "Use a decimal ID or null."
		} else if value == nil || *value == "" {
			row.AiProviderID = pgtype.Int8{}
		} else if id, ok := positiveID(*value); ok {
			row.AiProviderID = pgtype.Int8{Int64: id, Valid: true}
		} else {
			fields["ai_provider_id"] = "Use a decimal ID or null."
		}
	}
	if len(fields) != 0 {
		return row, fields
	}
	return row, nil
}
