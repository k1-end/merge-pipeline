package gitsync

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
)

type discussionFailure struct {
	requestID int64
	err       error
}

func (e discussionFailure) Error() string { return "Could not refresh remote discussion." }
func (e discussionFailure) Unwrap() error { return e.err }

func (s *Service) recordDiscussionFailure(ctx context.Context, err error) error {
	var failure discussionFailure
	if errors.As(err, &failure) && failure.requestID != 0 {
		return s.queries.SetGitDiscussionError(ctx, failure.requestID)
	}
	return nil
}

func saveDiscussions(ctx context.Context, q *dbsql.Queries, requestID int64, items []gitremote.Discussion) error {
	// The project sync lock serializes complete refreshes. All changes roll
	// back together, so a failed page cannot make existing comments disappear.
	if err := q.MarkGitDiscussionsDeleted(ctx, requestID); err != nil {
		return err
	}
	for _, item := range items {
		details, err := json.Marshal(item)
		if err != nil {
			return err
		}
		if err := q.UpsertGitDiscussion(ctx, dbsql.UpsertGitDiscussionParams{MergeRequestID: requestID, ProviderKind: item.Kind, ExternalID: item.ExternalID, Details: details}); err != nil {
			return err
		}
	}
	return q.FinishGitDiscussionRefresh(ctx, requestID)
}
