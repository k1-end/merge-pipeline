package gitsync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/riverqueue/river"
)

const maxWebhookBody = 2 << 20

type ingestError struct {
	status        int
	code, message string
}

func (e ingestError) Error() string { return e.message }

type hookHeaders struct{ signature, event, delivery string }

var githubHeaders = hookHeaders{"X-Hub-Signature-256", "X-GitHub-Event", "X-GitHub-Delivery"}
var gitlabHeaders = hookHeaders{"X-Gitlab-Token", "X-Gitlab-Event", "X-Gitlab-Event-UUID"}

func (s *Service) RegisterWebhooks(router *gin.Engine, queue *river.Client[pgx.Tx]) {
	github := s.receive(queue, "github", githubHeaders)
	gitlab := s.receive(queue, "gitlab", gitlabHeaders)
	router.POST("/webhooks/github/:source_id/", github)
	router.POST("/webhooks/github/:source_id", github)
	router.POST("/webhooks/gitlab/:source_id/", gitlab)
	router.POST("/webhooks/gitlab/:source_id", gitlab)
}

func (s *Service) receive(queue *river.Client[pgx.Tx], provider string, headers hookHeaders) gin.HandlerFunc {
	return func(c *gin.Context) {
		sourceID, ok := decimalID(c.Param("source_id"))
		if !ok {
			web.Fail(c, http.StatusNotFound, "not_found", "Git source not found.")
			return
		}
		reader := http.MaxBytesReader(c.Writer, c.Request.Body, maxWebhookBody)
		body, err := io.ReadAll(reader)
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				web.Fail(c, http.StatusRequestEntityTooLarge, "body_too_large", "Webhook payload exceeds 2 MiB.")
			} else {
				web.Fail(c, http.StatusBadRequest, "unreadable_body", "Webhook payload could not be read.")
			}
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
		defer cancel()
		var jobID int64
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.queries.WithTx(tx)
			// The same lock used by source updates makes acceptance atomic with
			// checking the current provider, active flag, and webhook credential.
			source, err := q.LockGitSource(ctx, sourceID)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && (source.SourceType != provider || !source.IsActive) {
				return ingestError{http.StatusNotFound, "not_found", "Git source not found."}
			}
			if err != nil {
				return err
			}
			signatures := c.Request.Header.Values(headers.signature)
			if len(signatures) != 1 {
				return ingestError{http.StatusUnauthorized, "invalid_signature", "Invalid webhook signature."}
			}
			valid, err := s.catalog.VerifyWebhook(source, signatures[0], body)
			if err != nil {
				return err
			}
			if !valid {
				return ingestError{http.StatusUnauthorized, "invalid_signature", "Invalid webhook signature."}
			}
			args, err := deliveryMetadata(c.Request.Header, headers, provider, body)
			if err != nil {
				return err
			}
			args.SourceID, args.SourceBinding = source.ID, sourceBinding(source)
			jobID, err = insertDelivery(ctx, tx, q, queue, args)
			return err
		})
		if err != nil {
			var expected ingestError
			if errors.As(err, &expected) {
				web.Fail(c, expected.status, expected.code, expected.message)
			} else {
				web.Fail(c, http.StatusServiceUnavailable, "webhook_unavailable", "Webhook could not be queued.")
			}
			return
		}
		c.JSON(http.StatusAccepted, gin.H{"job_id": strconv.FormatInt(jobID, 10)})
	}
}

func deliveryMetadata(headers http.Header, names hookHeaders, provider string, body []byte) (dbsql.CreateGitDeliveryParams, error) {
	event, delivery := headers.Values(names.event), headers.Values(names.delivery)
	if len(event) > 1 || len(delivery) > 1 || (len(event) == 1 && !printable(event[0], 100, ' ')) ||
		(len(delivery) == 1 && !printable(delivery[0], 255, '!')) {
		return dbsql.CreateGitDeliveryParams{}, ingestError{http.StatusBadRequest, "invalid_delivery", "Invalid webhook delivery metadata."}
	}
	args := dbsql.CreateGitDeliveryParams{EventType: "unknown"}
	if len(event) == 1 {
		args.EventType = event[0]
	}
	if len(delivery) == 1 {
		args.DedupKey = "id:" + delivery[0]
	} else {
		hash := sha256.New()
		io.WriteString(hash, args.EventType)
		hash.Write([]byte{0})
		hash.Write(body)
		args.DedupKey = "body:" + hex.EncodeToString(hash.Sum(nil))
	}
	project, iid, err := normalizeDelivery(provider, args.EventType, body)
	if err != nil {
		return dbsql.CreateGitDeliveryParams{}, err
	}
	if project != 0 {
		args.ProjectExternalID = pgtype.Int8{Int64: project, Valid: true}
		args.RequestIid = pgtype.Int8{Int64: iid, Valid: true}
	}
	return args, nil
}

func normalizeDelivery(provider, event string, body []byte) (int64, int64, error) {
	invalid := ingestError{http.StatusBadRequest, "invalid_json", "Expected a webhook JSON object."}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(body) {
		return 0, 0, invalid
	}
	var project, iid json.Number
	switch {
	case provider == "github" && (event == "pull_request" || event == "pull_request_review" || event == "pull_request_review_comment" || event == "issue_comment"):
		var payload struct {
			Repository struct {
				ID json.Number `json:"id"`
			} `json:"repository"`
			PullRequest struct {
				Number json.Number `json:"number"`
			} `json:"pull_request"`
			Issue struct {
				Number      json.Number `json:"number"`
				PullRequest *struct{}   `json:"pull_request"`
			} `json:"issue"`
		}
		if json.Unmarshal(trimmed, &payload) != nil {
			return 0, 0, invalid
		}
		project, iid = payload.Repository.ID, payload.PullRequest.Number
		if event == "issue_comment" {
			if payload.Issue.PullRequest == nil {
				return 0, 0, nil
			}
			iid = payload.Issue.Number
		}
	case provider == "gitlab" && (event == "Merge Request Hook" || event == "Note Hook"):
		var payload struct {
			Project struct {
				ID json.Number `json:"id"`
			} `json:"project"`
			Attributes struct {
				IID json.Number `json:"iid"`
			} `json:"object_attributes"`
			MergeRequest *struct {
				IID json.Number `json:"iid"`
			} `json:"merge_request"`
		}
		if json.Unmarshal(trimmed, &payload) != nil {
			return 0, 0, invalid
		}
		project, iid = payload.Project.ID, payload.Attributes.IID
		if event == "Note Hook" {
			if payload.MergeRequest == nil {
				return 0, 0, nil
			}
			iid = payload.MergeRequest.IID
		}
	default:
		return 0, 0, nil
	}
	projectID, validProject := decimalID(project.String())
	requestIID, validIID := decimalID(iid.String())
	if !validProject || !validIID {
		return 0, 0, ingestError{http.StatusBadRequest, "invalid_delivery", "Missing or invalid merge request identity."}
	}
	return projectID, requestIID, nil
}

func insertDelivery(ctx context.Context, tx pgx.Tx, q *dbsql.Queries, queue *river.Client[pgx.Tx], args dbsql.CreateGitDeliveryParams) (int64, error) {
	deliveryID, err := q.CreateGitDelivery(ctx, args)
	if errors.Is(err, pgx.ErrNoRows) {
		prior, err := q.GetGitDeliveryJob(ctx, dbsql.GetGitDeliveryJobParams{
			SourceID: args.SourceID, SourceBinding: args.SourceBinding, DedupKey: args.DedupKey,
		})
		if err == nil && !prior.Valid {
			return 0, errors.New("delivery does not have a job")
		}
		return prior.Int64, err
	}
	if err != nil {
		return 0, err
	}
	job, err := queue.InsertTx(ctx, tx, deliveryJob{DeliveryID: deliveryID}, nil)
	if err != nil {
		return 0, err
	}
	jobID := job.Job.ID
	err = q.SetGitDeliveryJob(ctx, dbsql.SetGitDeliveryJobParams{ID: deliveryID, JobID: pgtype.Int8{Int64: jobID, Valid: true}})
	return jobID, err
}

func decimalID(value string) (int64, bool) {
	id, err := strconv.ParseInt(value, 10, 64)
	return id, err == nil && id > 0 && strconv.FormatInt(id, 10) == value
}

func printable(value string, max int, first rune) bool {
	return value != "" && len(value) <= max && !strings.ContainsFunc(value, func(r rune) bool { return r < first || r > '~' })
}

func sourceBinding(source dbsql.GitSource) string { return source.SourceType + ":" + source.BaseUrl }
