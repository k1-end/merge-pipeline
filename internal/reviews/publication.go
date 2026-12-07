package reviews

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/platform/database"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
)

const publicationJobKind = "review_publish"

type publicationJob struct {
	ReviewID  int64 `json:"review_id"`
	Epoch     int64 `json:"write_epoch"`
	Automatic bool  `json:"automatic"`
}

func (publicationJob) Kind() string { return publicationJobKind }

func enqueuePublication(ctx context.Context, tx pgx.Tx, queue *river.Client[pgx.Tx], review dbsql.GitReview, automatic bool) (int64, error) {
	q := dbsql.New(tx)
	if review.Status != "completed" {
		return 0, conflict{"publication_unavailable", "Complete the review before publishing findings."}
	}
	request, err := q.GetGitMergeRequestDetail(ctx, review.MergeRequestID)
	if err != nil {
		return 0, err
	}
	project, err := q.GetGitProject(ctx, request.GitMergeRequest.ProjectID)
	if err != nil {
		return 0, err
	}
	if automatic && !project.GitProject.AutoPostCommentsEnabled {
		return 0, nil
	}
	epoch, err := database.WriteEpoch(ctx, tx)
	if errors.Is(err, database.ErrWriteFenceClosed) {
		if automatic {
			return 0, nil
		}
		return 0, conflict{"upstream_writes_fenced", err.Error()}
	}
	if err != nil {
		return 0, err
	}
	pending, err := q.HasUnpublishedFindings(ctx, review.ID)
	if err != nil {
		return 0, err
	}
	if !pending {
		if automatic {
			return 0, nil
		}
		return 0, conflict{"publication_unavailable", "This review has no unpublished findings."}
	}
	result, err := queue.InsertTx(ctx, tx, publicationJob{ReviewID: review.ID, Epoch: epoch, Automatic: automatic}, &river.InsertOpts{
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable, rivertype.JobStateRunning, rivertype.JobStateScheduled}},
	})
	if err != nil {
		return 0, err
	}
	return result.Job.ID, nil
}

func PublicationIntent(queue *river.Client[pgx.Tx]) CompletedIntent {
	return func(ctx context.Context, tx pgx.Tx, review dbsql.GitReview) error {
		_, err := enqueuePublication(ctx, tx, queue, review, true)
		return err
	}
}

func (s *Service) requestPublication(queue *river.Client[pgx.Tx], latest bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := pathID(c)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		var review dbsql.GitReview
		var jobID int64
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.queries.WithTx(tx)
			var err error
			if latest {
				review, err = q.GetLatestCompletedGitReview(ctx, id)
			} else {
				review, err = q.GetGitReview(ctx, id)
			}
			if err != nil {
				return err
			}
			jobID, err = enqueuePublication(ctx, tx, queue, review, false)
			return err
		})
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusAccepted, gin.H{"job_id": idString(jobID), "review_id": idString(review.ID)})
	}
}

func (s *Service) resolveFinding(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	raw := c.Param("finding")
	finding, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || finding <= 0 || idString(finding) != raw {
		fail(c, pgx.ErrNoRows)
		return
	}
	var input struct {
		Resolved *bool `json:"resolved"`
	}
	if c.ShouldBindJSON(&input) != nil || input.Resolved == nil {
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, web.ErrorBody{Code: "validation_failed", Message: "Check the highlighted fields.", Fields: map[string]string{"resolved": "Enter a boolean."}})
		return
	}
	result, err := s.queries.SetFindingResolution(c.Request.Context(), dbsql.SetFindingResolutionParams{ReviewID: id, ID: finding, Resolved: *input.Resolved})
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": idString(result.ID), "resolved": result.Resolved, "resolved_at": result.ResolvedAt})
}

type publicationWorker struct {
	river.WorkerDefaults[publicationJob]
	service *Service
}

func (w *publicationWorker) Work(ctx context.Context, job *river.Job[publicationJob]) error {
	var retry bool
	err := pgx.BeginFunc(ctx, w.service.pool, func(tx pgx.Tx) error {
		var err error
		retry, err = w.service.publish(ctx, tx, job.Args)
		if err != nil || retry {
			return err
		}
		_, err = river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
	if err != nil || retry {
		return errors.New("Some findings could not be published.")
	}
	return nil
}

func (s *Service) publish(ctx context.Context, tx pgx.Tx, args publicationJob) (bool, error) {
	q := s.queries.WithTx(tx)
	review, err := q.LockGitReview(ctx, args.ReviewID)
	if err != nil || review.Status != "completed" {
		return false, err
	}
	findings, err := q.ListGitReviewFindings(ctx, review.ID)
	if err != nil {
		return false, err
	}
	request, err := q.GetGitMergeRequestDetail(ctx, review.MergeRequestID)
	if err != nil {
		return false, err
	}
	mr := request.GitMergeRequest
	if err := q.LockGitProjectSync(ctx, mr.ProjectID); err != nil {
		return false, err
	}
	request, err = q.GetGitMergeRequestDetail(ctx, review.MergeRequestID)
	if err != nil {
		return false, err
	}
	mr = request.GitMergeRequest
	projectRow, err := q.GetGitProject(ctx, mr.ProjectID)
	if err != nil {
		return false, err
	}
	source, err := q.LockGitSource(ctx, projectRow.GitProject.SourceID)
	if err != nil {
		return false, err
	}
	project, err := q.LockGitProject(ctx, mr.ProjectID)
	if err != nil {
		return false, err
	}
	if args.Automatic && !project.AutoPostCommentsEnabled {
		return false, nil
	}
	if !project.IsActive || !source.IsActive {
		return false, recordPublicationFailure(ctx, q, findings, "blocked", "The Git source or project is inactive.")
	}
	epoch, err := database.WriteEpoch(ctx, tx)
	if errors.Is(err, database.ErrWriteFenceClosed) || err == nil && epoch != args.Epoch {
		return false, recordPublicationFailure(ctx, q, findings, "blocked", database.ErrWriteFenceClosed.Error())
	}
	if err != nil {
		return false, err
	}
	client, err := s.catalog.ClientForSource(source)
	if err != nil {
		return false, recordPublicationFailure(ctx, q, findings, "blocked", "The Git credential is unavailable.")
	}
	installation, err := q.GetInstallation(ctx)
	if err != nil {
		return false, err
	}
	revision, err := q.GetGitRevision(ctx, review.RevisionID)
	if err != nil {
		return false, err
	}
	files, err := q.ListGitRevisionChanges(ctx, revision.ID)
	if err != nil {
		return false, err
	}
	changes := make([]gitremote.Change, 0, len(files))
	for _, file := range files {
		changes = append(changes, gitremote.Change{Path: file.FilePath, OldPath: file.OldPath, Kind: file.ChangeType, Diff: file.Diff})
	}
	discussions, err := client.Discussions(ctx, project.ExternalID, project.FullName, mr.ExternalIid)
	if err != nil {
		status, message, retry := publicationError(err)
		return retry, recordPublicationFailure(ctx, q, findings, status, message)
	}
	markerPrefix := "<!-- merge-pipeline: " + installation.Namespace.String() + ":review-comment:"
	posted := make(map[string]gitremote.Discussion)
	for _, d := range discussions {
		if (d.Kind == "github_review_comment" || d.Kind == "gitlab_note") && d.Line != nil {
			_, last, ok := strings.Cut(d.Body, "\n\n"+markerPrefix)
			if ok && strings.HasSuffix(last, " -->") {
				posted[markerPrefix+last] = d
			}
		}
	}
	refs := gitremote.Refs{Base: revision.BaseSha, Start: revision.StartSha, Head: revision.HeadSha}
	var observationErr error
	observed := false
	retry := false
	for _, finding := range findings {
		if finding.ExternalCommentID.Valid {
			continue
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		marker := markerPrefix + idString(finding.ID) + " -->"
		anchor, anchored := findAnchor(changes, finding.FilePath, int(finding.LineNumber.Int32), finding.Side)
		result := dbsql.SetFindingPublicationParams{ID: finding.ID, PublicationStatus: "posted"}
		if anchored {
			result.Anchor, _ = json.Marshal(map[string]any{"path": anchor.NewPath, "line": anchor.Line(), "side": anchor.Side, "fallback": anchor.Fallback})
		}
		discussion, exists := posted[marker]
		var postErr error
		if !exists {
			if !observed {
				observed = true
				observationErr = observedRevision(ctx, client, project, mr, revision.ID, refs, changes)
			}
			postErr = observationErr
			if postErr == nil && !anchored {
				postErr = &gitremote.Failure{Message: "No commentable lines in the reviewed diff."}
			}
			if postErr == nil {
				_, current, err := client.RequestRevision(ctx, project.ExternalID, project.FullName, mr.ExternalIid, mr.ExternalID)
				if err == nil && current != refs {
					err = stalePublication
				}
				postErr = err
			}
			if postErr == nil {
				body := finding.Content
				if anchor.Fallback {
					body = "**File-level finding for `" + strings.ReplaceAll(finding.FilePath, "`", "") + "`; no usable specific line was provided.**\n\n" + body
				}
				discussion, postErr = client.PostInlineComment(ctx, database.GuardUpstreamWrite(tx, args.Epoch), project.ExternalID, project.FullName, mr.ExternalIid, refs, anchor, body+"\n\n"+marker)
			}
		}
		if postErr != nil {
			status, message, again := publicationError(postErr)
			result.PublicationStatus, result.PublicationError = status, pgtype.Text{String: message, Valid: true}
			retry = retry || again
		} else {
			result.ExternalCommentID = pgtype.Int8{Int64: discussion.ExternalID, Valid: true}
			result.ExternalCommentKind = pgtype.Text{String: discussion.Kind, Valid: true}
		}
		if err := q.SetFindingPublication(ctx, result); err != nil {
			return false, err
		}
	}
	return retry, nil
}

var stalePublication = &gitremote.Failure{Message: "The reviewed diff is stale or unavailable. Run a fresh review."}

func observedRevision(ctx context.Context, client *gitremote.Client, project dbsql.GitProject, mr dbsql.GitMergeRequest, revisionID int64, refs gitremote.Refs, changes []gitremote.Change) error {
	if mr.CurrentRevisionID.Int64 != revisionID {
		return stalePublication
	}
	snapshot, err := client.MergeRequestSnapshot(ctx, project.ExternalID, project.FullName, mr.ExternalIid)
	if err != nil {
		return err
	}
	if snapshot.Request.ID != mr.ExternalID || snapshot.Refs != refs || len(snapshot.Changes) != len(changes) {
		return stalePublication
	}
	byPath := make(map[string]gitremote.Change, len(changes))
	for _, change := range changes {
		byPath[change.Path] = change
	}
	for _, change := range snapshot.Changes {
		if byPath[change.Path] != change {
			return stalePublication
		}
	}
	return nil
}

func publicationError(err error) (status, message string, retry bool) {
	var remote *gitremote.Failure
	switch {
	case errors.Is(err, database.ErrWriteFenceClosed):
		return "blocked", database.ErrWriteFenceClosed.Error(), false
	case errors.As(err, &remote) && !remote.Retryable:
		return "blocked", remote.Message, false
	case errors.As(err, &remote):
		return "failed", remote.Message, true
	default:
		return "failed", "Could not publish the inline comment.", true
	}
}

func recordPublicationFailure(ctx context.Context, q *dbsql.Queries, findings []dbsql.GitReviewFinding, status, message string) error {
	for _, finding := range findings {
		if finding.ExternalCommentID.Valid {
			continue
		}
		if err := q.SetFindingPublication(ctx, dbsql.SetFindingPublicationParams{ID: finding.ID, PublicationStatus: status, PublicationError: pgtype.Text{String: message, Valid: true}, Anchor: finding.Anchor}); err != nil {
			return err
		}
	}
	return nil
}
