package gitcatalog

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
)

type sourceInput struct {
	Name          *string `json:"name"`
	Kind          *string `json:"source_type"`
	BaseURL       *string `json:"base_url"`
	Token         *string `json:"access_token"`
	WebhookSecret *string `json:"webhook_secret"`
	Active        *bool   `json:"is_active"`
	Sync          *bool   `json:"sync_enabled"`
}

type sourceView struct {
	ID               int64  `json:"id,string"`
	Name             string `json:"name"`
	Kind             string `json:"source_type"`
	BaseURL          string `json:"base_url"`
	Active           bool   `json:"is_active"`
	Sync             bool   `json:"sync_enabled"`
	HasToken         bool   `json:"has_access_token"`
	HasWebhookSecret bool   `json:"has_webhook_secret"`
	WebhookPath      string `json:"webhook_path"`
}

func sourceJSON(row dbsql.GitSource) sourceView {
	return sourceView{
		ID: row.ID, Name: row.Name, Kind: row.SourceType, BaseURL: row.BaseUrl,
		Active: row.IsActive, Sync: row.SyncEnabled, HasToken: len(row.AccessToken) != 0,
		HasWebhookSecret: len(row.WebhookSecret) != 0,
		WebhookPath:      fmt.Sprintf("/webhooks/%s/%d/", row.SourceType, row.ID),
	}
}

func (s *Catalog) listSources(c *gin.Context) {
	page, ok := web.ParsePagination(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	rows, err := s.queries.ListGitSources(ctx, dbsql.ListGitSourcesParams{Limit: page.Size, Offset: page.Offset()})
	if err != nil {
		fail(c, err)
		return
	}
	page.Total, err = s.queries.CountGitSources(ctx)
	if err != nil {
		fail(c, err)
		return
	}
	items := make([]sourceView, 0, len(rows))
	for _, row := range rows {
		items = append(items, sourceView{
			ID: row.ID, Name: row.Name, Kind: row.SourceType, BaseURL: row.BaseUrl,
			Active: row.IsActive, Sync: row.SyncEnabled, HasToken: row.HasAccessToken,
			HasWebhookSecret: row.HasWebhookSecret, WebhookPath: fmt.Sprintf("/webhooks/%s/%d/", row.SourceType, row.ID),
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "page": page})
}

func (s *Catalog) getSource(c *gin.Context) {
	id, ok := id(c)
	if !ok {
		return
	}
	row, err := s.queries.GetGitSource(c.Request.Context(), id)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, sourceJSON(row))
}

func (s *Catalog) createSource(c *gin.Context) { s.saveSource(c, 0) }

func (s *Catalog) editSource(c *gin.Context) {
	id, ok := id(c)
	if ok {
		s.saveSource(c, id)
	}
}

func (s *Catalog) saveSource(c *gin.Context, id int64) {
	input, ok := web.ReadJSON[sourceInput](c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var saved dbsql.GitSource
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		before := dbsql.GitSource{IsActive: true, SyncEnabled: true, ConnectionVersion: 1}
		if id != 0 {
			var err error
			before, err = q.LockGitSource(ctx, id)
			if err != nil {
				return err
			}
		}
		candidate, err := input.apply(before)
		if err != nil {
			return err
		}
		rebound := candidate.BaseUrl != before.BaseUrl || candidate.SourceType != before.SourceType
		if id == 0 {
			created, err := q.CreateGitSource(ctx, dbsql.CreateGitSourceParams{
				Name: candidate.Name, SourceType: candidate.SourceType, BaseUrl: candidate.BaseUrl,
				IsActive: candidate.IsActive, SyncEnabled: candidate.SyncEnabled,
			})
			if err != nil {
				return err
			}
			candidate.ID = created.ID
		} else if rebound {
			attached, err := q.HasGitProjects(ctx, id)
			if err != nil {
				return err
			}
			if attached {
				return conflict{"source_has_projects", "Create a new source for a different Git destination."}
			}
		}
		if rebound {
			candidate.AccessToken, candidate.WebhookSecret = nil, nil
		}
		if input.Token != nil {
			candidate.AccessToken = s.secrets.Seal(*input.Token, binding(candidate, "access_token"))
		}
		if input.WebhookSecret != nil {
			candidate.WebhookSecret = s.secrets.Seal(*input.WebhookSecret, binding(candidate, "webhook_secret"))
		}
		if id != 0 && (rebound || input.Token != nil || candidate.IsActive != before.IsActive) {
			candidate.ConnectionVersion++
		}
		saved, err = q.UpdateGitSource(ctx, dbsql.UpdateGitSourceParams(candidate))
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
	c.JSON(status, sourceJSON(saved))
}

func (input sourceInput) apply(row dbsql.GitSource) (dbsql.GitSource, error) {
	set(&row.Name, input.Name)
	set(&row.SourceType, input.Kind)
	set(&row.BaseUrl, input.BaseURL)
	set(&row.IsActive, input.Active)
	set(&row.SyncEnabled, input.Sync)
	row.Name = strings.TrimSpace(row.Name)
	fields := make(invalidFields)
	if !gitremote.ValidText(row.Name, 255) {
		fields["name"] = "Enter a name of at most 255 bytes."
	}
	if row.SourceType != "github" && row.SourceType != "gitlab" {
		fields["source_type"] = "Choose github or gitlab."
	}
	endpoint, err := gitremote.Endpoint(row.BaseUrl)
	if err != nil {
		fields["base_url"] = err.Error()
	} else {
		row.BaseUrl = endpoint.String()
	}
	for field, value := range map[string]*string{"access_token": input.Token, "webhook_secret": input.WebhookSecret} {
		if value != nil && (len(*value) > 4096 || strings.ContainsFunc(*value, func(r rune) bool { return r < 33 || r > 126 })) {
			fields[field] = "Use at most 4096 printable ASCII characters without spaces."
		}
	}
	if len(fields) != 0 {
		return row, fields
	}
	return row, nil
}

func binding(row dbsql.GitSource, purpose string) string {
	return fmt.Sprintf("git-source:%d:%s:%s:%s", row.ID, purpose, row.SourceType, row.BaseUrl)
}

// ClientForSource binds the decrypted token to the stored provider and API base.
func (s *Catalog) ClientForSource(row dbsql.GitSource) (*gitremote.Client, error) {
	token, err := s.secrets.Open(row.AccessToken, binding(row, "access_token"))
	if err != nil {
		return nil, errors.New("Git access token could not be decrypted")
	}
	return s.remote.Client(row.SourceType, row.BaseUrl, token)
}

func (s *Catalog) testSource(c *gin.Context) {
	id, ok := id(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	row, err := s.queries.GetGitSource(ctx, id)
	if err != nil {
		fail(c, err)
		return
	}
	client, err := s.ClientForSource(row)
	if err == nil {
		err = client.Test(ctx)
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
