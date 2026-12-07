-- name: ListSyncProjects :many
SELECT sqlc.embed(git_projects), sqlc.embed(git_sources)
FROM git_projects JOIN git_sources ON git_sources.id = git_projects.source_id
WHERE git_projects.is_active AND git_sources.is_active
    AND (NOT sqlc.arg(automatic)::boolean OR git_sources.sync_enabled)
    AND (NOT sqlc.arg(stale)::boolean OR git_projects.last_synced_at IS NULL OR git_projects.last_synced_at <= now() - interval '6 hours')
    AND (sqlc.arg(project_id)::bigint = 0 OR git_projects.id = sqlc.arg(project_id))
ORDER BY git_projects.id;

-- name: AdvanceGitProjectCursor :exec
UPDATE git_projects SET last_synced_at = greatest(last_synced_at, sqlc.arg(cursor)::timestamptz)
WHERE id = $1;

-- name: ListGitDiscussionTargets :many
SELECT id, external_iid, state FROM git_merge_requests
WHERE project_id = $1 AND (state IN ('opened', 'draft') OR discussion_synced_at IS NULL OR discussion_error IS NOT NULL)
ORDER BY id;

-- name: MarkGitDiscussionsDeleted :exec
UPDATE git_discussions SET deleted_at = now() WHERE merge_request_id = $1 AND deleted_at IS NULL;

-- name: UpsertGitDiscussion :exec
INSERT INTO git_discussions (merge_request_id, provider_kind, external_id, details) VALUES ($1, $2, $3, $4)
ON CONFLICT (merge_request_id, provider_kind, external_id) DO UPDATE SET details = excluded.details, deleted_at = NULL;

-- name: ListGitDiscussions :many
SELECT id, details FROM git_discussions WHERE merge_request_id = $1 AND deleted_at IS NULL ORDER BY id;

-- name: FinishGitDiscussionRefresh :exec
UPDATE git_merge_requests SET discussion_synced_at = now(), discussion_error = NULL WHERE id = $1;

-- name: SetGitDiscussionError :exec
UPDATE git_merge_requests SET discussion_error = 'Could not refresh remote discussion.' WHERE id = $1;

-- name: InsertGitSyncLog :exec
INSERT INTO git_sync_logs (project_id, operation, status, new_count, updated_count, errors, started_at)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: CountGitSyncLogs :one
SELECT count(*) FROM git_sync_logs;

-- name: ListGitSyncLogs :many
SELECT * FROM git_sync_logs ORDER BY id DESC LIMIT $1 OFFSET $2;

-- name: AdvanceGitSyncCheckpoint :one
INSERT INTO git_sync_checkpoints (kind, slot) VALUES ($1, $2)
ON CONFLICT (kind) DO UPDATE SET slot = excluded.slot WHERE git_sync_checkpoints.slot < excluded.slot
RETURNING slot;

-- name: PruneGitDeliveries :execrows
DELETE FROM git_webhook_deliveries WHERE processed_at < now() - interval '30 days';
