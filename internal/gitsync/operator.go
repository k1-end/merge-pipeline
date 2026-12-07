package gitsync

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
)

func (s *Service) Prune(ctx context.Context) (int64, error) {
	return s.queries.PruneGitDeliveries(ctx)
}

type ReplayResult struct {
	Updated int32 `json:"updated"`
	Failed  int   `json:"failed"`
}

func (s *Service) Replay(ctx context.Context, from, through time.Time) (ReplayResult, error) {
	var result ReplayResult
	if from.IsZero() || through.Before(from) || through.Sub(from) > 30*24*time.Hour {
		return result, errors.New("provide an ordered replay window of at most 30 days")
	}
	projects, err := s.queries.ListSyncProjects(ctx, dbsql.ListSyncProjectsParams{})
	if err != nil {
		return result, err
	}
	for _, project := range projects {
		counts, err := s.projectSync(ctx, project, false, replayWindow{from: from, through: through})
		result.Updated += counts.New + counts.Updated
		if err != nil {
			result.Failed++
		}
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
	}
	if result.Failed != 0 {
		return result, errors.New("replay failed for one or more projects; inspect sync logs and rerun the same window")
	}
	return result, nil
}

type ReconcileProject struct {
	ID           int64    `json:"id,string"`
	WouldRefresh []string `json:"would_refresh"`
	Updated      int32    `json:"updated"`
}

type ReconcileResult struct {
	DryRun   bool               `json:"dry_run"`
	Projects []ReconcileProject `json:"projects"`
}

func (s *Service) Reconcile(ctx context.Context, projectID int64, dryRun bool) (ReconcileResult, error) {
	result := ReconcileResult{DryRun: dryRun, Projects: []ReconcileProject{}}
	projects, err := s.queries.ListSyncProjects(ctx, dbsql.ListSyncProjectsParams{ProjectID: projectID})
	if err != nil {
		return result, err
	}
	if projectID != 0 && len(projects) == 0 {
		return result, errors.New("active Git project not found")
	}
	var reconcileErr error
	for _, row := range projects {
		started := time.Now().UTC()
		item, err := s.reconcileProject(ctx, row, dryRun)
		result.Projects = append(result.Projects, item)
		reconcileErr = errors.Join(reconcileErr, err)
		if !dryRun {
			reconcileErr = errors.Join(reconcileErr, s.finishProject(ctx, row, "reconcile", started, syncCounts{Updated: item.Updated}, err, nil))
		}
	}
	return result, reconcileErr
}

func (s *Service) reconcileProject(ctx context.Context, row dbsql.ListSyncProjectsRow, dryRun bool) (ReconcileProject, error) {
	project, source := row.GitProject, row.GitSource
	result := ReconcileProject{ID: project.ID, WouldRefresh: []string{}}
	client, err := s.catalog.ClientForSource(source)
	if err != nil {
		return result, err
	}
	open := make(map[int64]bool)
	for item, err := range client.Requests(ctx, project.ExternalID, project.FullName, time.Time{}) {
		if err != nil {
			return result, err
		}
		open[item.IID] = true
	}
	targets, err := s.queries.ListGitDiscussionTargets(ctx, project.ID)
	if err != nil {
		return result, err
	}
	for _, target := range targets {
		if open[target.ExternalIid] || (target.State != "opened" && target.State != "draft") {
			continue
		}
		if dryRun {
			snapshot, err := client.MergeRequestSnapshot(ctx, project.ExternalID, project.FullName, target.ExternalIid)
			if err != nil {
				return result, err
			}
			if snapshot.Request.State == "closed" || snapshot.Request.State == "merged" {
				result.WouldRefresh = append(result.WouldRefresh, strconv.FormatInt(target.ID, 10))
			}
			continue
		}
		var counts syncCounts
		if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.queries.WithTx(tx)
			if err := q.LockGitProjectSync(ctx, project.ID); err != nil {
				return err
			}
			var err error
			counts, err = s.importRequest(ctx, tx, q, project, sourceBinding(source), target.ExternalIid, false, false)
			return err
		}); err != nil {
			return result, err
		}
		result.Updated += counts.Updated
	}
	return result, nil
}
