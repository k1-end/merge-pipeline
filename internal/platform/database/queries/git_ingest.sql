-- name: CreateGitDelivery :one
INSERT INTO git_webhook_deliveries (source_id, source_binding, dedup_key, event_type, project_external_id, request_iid)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (source_id, source_binding, dedup_key) DO NOTHING RETURNING id;

-- name: GetGitDeliveryJob :one
SELECT job_id FROM git_webhook_deliveries WHERE source_id = $1 AND source_binding = $2 AND dedup_key = $3;

-- name: SetGitDeliveryJob :exec
UPDATE git_webhook_deliveries SET job_id = $2 WHERE id = $1;

-- name: LockGitDelivery :one
SELECT * FROM git_webhook_deliveries WHERE id = $1 FOR UPDATE;

-- name: FinishGitDelivery :exec
UPDATE git_webhook_deliveries SET processed_at = now() WHERE id = $1;

-- name: GetGitProjectByExternalID :one
SELECT * FROM git_projects WHERE source_id = $1 AND external_id = $2;

-- name: LockGitProjectSync :exec
SELECT pg_advisory_xact_lock(-sqlc.arg(project_id)::bigint);

-- name: UpsertGitMergeRequest :one
INSERT INTO git_merge_requests (
    project_id, external_id, external_iid, title, description, state, author_username,
    source_branch, target_branch, web_url, opened_at, external_updated_at, closed_at, merged_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
ON CONFLICT (project_id, external_iid) DO UPDATE SET
    title = excluded.title, description = excluded.description, state = excluded.state,
    author_username = excluded.author_username, source_branch = excluded.source_branch,
    target_branch = excluded.target_branch, web_url = excluded.web_url, opened_at = excluded.opened_at,
    external_updated_at = excluded.external_updated_at, closed_at = excluded.closed_at, merged_at = excluded.merged_at
WHERE git_merge_requests.external_id = excluded.external_id
    AND git_merge_requests.external_updated_at <= excluded.external_updated_at
RETURNING *;

-- name: GetGitMergeRequestIdentity :one
SELECT external_id, external_updated_at FROM git_merge_requests WHERE project_id = $1 AND external_iid = $2;

-- name: CreateGitRevision :one
INSERT INTO git_revisions (merge_request_id, base_sha, start_sha, head_sha) VALUES ($1, $2, $3, $4)
ON CONFLICT (merge_request_id, base_sha, start_sha, head_sha) DO NOTHING RETURNING *;

-- name: GetGitRevisionByRefs :one
SELECT * FROM git_revisions WHERE merge_request_id = $1 AND base_sha = $2 AND start_sha = $3 AND head_sha = $4;

-- name: SetCurrentGitRevision :exec
UPDATE git_merge_requests SET current_revision_id = $2 WHERE id = $1;

-- name: InsertGitRevisionChanges :copyfrom
INSERT INTO git_revision_changes (revision_id, file_path, old_path, change_type, diff) VALUES ($1, $2, $3, $4, $5);

-- name: GetGitMergeRequestDetail :one
SELECT sqlc.embed(git_merge_requests), git_projects.full_name AS project_name
FROM git_merge_requests JOIN git_projects ON git_projects.id = git_merge_requests.project_id
WHERE git_merge_requests.id = $1;

-- name: ListGitRevisionChanges :many
SELECT * FROM git_revision_changes WHERE revision_id = $1 ORDER BY id;
