package gitsync

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
)

const cursorOverlap = time.Minute

type syncCounts struct {
	New     int32 `json:"new"`
	Updated int32 `json:"updated"`
}

type replayWindow struct{ from, through time.Time }

func (w replayWindow) includes(request gitremote.RequestSummary) bool {
	for _, value := range []*time.Time{&request.UpdatedAt, &request.OpenedAt, request.ClosedAt, request.MergedAt} {
		if value != nil && !value.Before(w.from) && !value.After(w.through) {
			return true
		}
	}
	return false
}

func (s *Service) projectSync(ctx context.Context, project dbsql.ListSyncProjectsRow, automatic bool, window replayWindow) (syncCounts, error) {
	started := time.Now().UTC()
	counts, err := s.refreshProject(ctx, project, automatic, window)
	operation := "poll"
	if !window.from.IsZero() {
		operation = "replay"
	}
	if logErr := s.finishProject(ctx, project, operation, started, counts, err, nil); logErr != nil {
		return counts, errors.New("Git project sync result could not be recorded.")
	}
	return counts, err
}

func (s *Service) finishProject(ctx context.Context, row dbsql.ListSyncProjectsRow, operation string, started time.Time, counts syncCounts, syncErr error, complete func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if syncErr == nil && operation == "poll" {
			// Advance to when scanning began rather than its end. An updated
			// row that moves to a visited page is caught by the next scan.
			if err := q.AdvanceGitProjectCursor(ctx, dbsql.AdvanceGitProjectCursorParams{ID: row.GitProject.ID, Cursor: timestamp(&started)}); err != nil {
				return err
			}
		}
		if err := recordSync(ctx, q, row.GitProject.ID, operation, started, counts, syncErr); err != nil {
			return err
		}
		if syncErr == nil && complete != nil {
			return complete(tx)
		}
		return nil
	})
}

func (s *Service) refreshProject(ctx context.Context, row dbsql.ListSyncProjectsRow, automatic bool, window replayWindow) (syncCounts, error) {
	var counts syncCounts
	project, source := row.GitProject, row.GitSource
	client, err := s.catalog.ClientForSource(source)
	if err != nil {
		return counts, err
	}
	var since time.Time
	if project.LastSyncedAt.Valid {
		since = project.LastSyncedAt.Time.Add(-cursorOverlap)
	}
	if !window.from.IsZero() {
		since = window.from.Add(-cursorOverlap)
	}
	visited := make(map[int64]bool)
	var syncErr error
	importOne := func(iid int64, discussionOnly bool) {
		if visited[iid] || ctx.Err() != nil {
			return
		}
		visited[iid] = true
		var result syncCounts
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.queries.WithTx(tx)
			if err := q.LockGitProjectSync(ctx, project.ID); err != nil {
				return err
			}
			var err error
			result, err = s.importRequest(ctx, tx, q, project, sourceBinding(source), iid, automatic, discussionOnly)
			return err
		})
		if err != nil {
			syncErr = errors.Join(syncErr, err, s.recordDiscussionFailure(ctx, err))
			return
		}
		counts.New += result.New
		counts.Updated += result.Updated
	}
	for item, err := range client.Requests(ctx, project.ExternalID, project.FullName, since) {
		if err != nil {
			return counts, err
		}
		if window.from.IsZero() || window.includes(item) {
			importOne(item.IID, false)
		}
		if ctx.Err() != nil {
			return counts, ctx.Err()
		}
	}
	targets, err := s.queries.ListGitDiscussionTargets(ctx, project.ID)
	if err != nil {
		return counts, err
	}
	for _, target := range targets {
		// Known open requests can close without any accepted webhook. On
		// replay, also refresh known discussions outside the timestamp window.
		isActive := target.State == "opened" || target.State == "draft"
		importOne(target.ExternalIid, !window.from.IsZero() || !isActive)
	}
	current, err := s.queries.GetGitSource(ctx, source.ID)
	if err == nil && (current.ConnectionVersion != source.ConnectionVersion || !current.IsActive || (automatic && !current.SyncEnabled)) {
		err = errors.New("Git source changed during synchronization.")
	}
	return counts, errors.Join(syncErr, err, ctx.Err())
}

func recordSync(ctx context.Context, q *dbsql.Queries, projectID int64, operation string, started time.Time, counts syncCounts, syncErr error) error {
	status, messages := "completed", []string{}
	if syncErr != nil {
		status, messages = "failed", []string{"Git project synchronization failed."}
	}
	return q.InsertGitSyncLog(ctx, dbsql.InsertGitSyncLogParams{ProjectID: projectID, Operation: operation, Status: status,
		NewCount: counts.New, UpdatedCount: counts.Updated, Errors: messages, StartedAt: timestamp(&started)})
}
