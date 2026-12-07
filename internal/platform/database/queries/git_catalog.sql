-- name: CreateGitSource :one
INSERT INTO git_sources (name, source_type, base_url, is_active, sync_enabled)
VALUES ($1, $2, $3, $4, $5) RETURNING *;

-- name: GetGitSource :one
SELECT * FROM git_sources WHERE id = $1;

-- name: LockGitSource :one
SELECT * FROM git_sources WHERE id = $1 FOR UPDATE;

-- name: UpdateGitSource :one
UPDATE git_sources SET name = $2, source_type = $3, base_url = $4,
access_token = $5, webhook_secret = $6, is_active = $7, sync_enabled = $8,
connection_version = $9 WHERE id = $1 RETURNING *;

-- name: ListGitSources :many
SELECT id, name, source_type, base_url, is_active, sync_enabled,
    (access_token IS NOT NULL)::boolean AS has_access_token,
    (webhook_secret IS NOT NULL)::boolean AS has_webhook_secret
FROM git_sources ORDER BY name, id LIMIT $1 OFFSET $2;

-- name: CountGitSources :one
SELECT count(*) FROM git_sources;

-- name: HasGitProjects :one
SELECT EXISTS(SELECT 1 FROM git_projects WHERE source_id = $1);

-- name: CreateGitProject :one
INSERT INTO git_projects (source_id, external_id, name, full_name, web_url, clone_url,
    default_branch, is_active, auto_review_enabled, review_on_draft, auto_post_comments_enabled, ai_provider_id)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING *;

-- name: UpsertDiscoveredGitProject :one
INSERT INTO git_projects (source_id, external_id, name, full_name, web_url, clone_url, default_branch)
VALUES ($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT (source_id, external_id) DO UPDATE SET
    name = excluded.name, full_name = excluded.full_name, web_url = excluded.web_url,
    cache_status = CASE WHEN git_projects.full_name <> excluded.full_name OR (excluded.clone_url <> '' AND git_projects.clone_url <> excluded.clone_url) THEN 'missing' ELSE git_projects.cache_status END,
    cache_error = CASE WHEN git_projects.full_name <> excluded.full_name OR (excluded.clone_url <> '' AND git_projects.clone_url <> excluded.clone_url) THEN NULL ELSE git_projects.cache_error END,
    cache_job_id = CASE WHEN git_projects.full_name <> excluded.full_name OR (excluded.clone_url <> '' AND git_projects.clone_url <> excluded.clone_url) THEN NULL ELSE git_projects.cache_job_id END,
    clone_url = COALESCE(NULLIF(excluded.clone_url, ''), git_projects.clone_url),
    default_branch = excluded.default_branch
RETURNING id, is_active;

-- name: LockGitProject :one
SELECT * FROM git_projects WHERE id = $1 FOR UPDATE;

-- name: GetGitProject :one
SELECT sqlc.embed(git_projects), git_sources.name AS source_name, coalesce(ai_providers.name, '') AS provider_name
FROM git_projects JOIN git_sources ON git_sources.id = git_projects.source_id
LEFT JOIN ai_providers ON ai_providers.id = git_projects.ai_provider_id WHERE git_projects.id = $1;

-- name: UpdateGitProject :one
UPDATE git_projects SET name = $2, full_name = $3, web_url = $4, clone_url = $5,
 cache_status = CASE WHEN full_name <> $3 OR clone_url <> $5 THEN 'missing' ELSE cache_status END,
 cache_error = CASE WHEN full_name <> $3 OR clone_url <> $5 THEN NULL ELSE cache_error END,
 cache_job_id = CASE WHEN full_name <> $3 OR clone_url <> $5 THEN NULL ELSE cache_job_id END,
default_branch = $6, is_active = $7, auto_review_enabled = $8, review_on_draft = $9,
 auto_post_comments_enabled = $10, ai_provider_id = $11 WHERE id = $1 RETURNING *;

-- name: ListGitProjects :many
SELECT sqlc.embed(git_projects), git_sources.name AS source_name, coalesce(ai_providers.name, '') AS provider_name
FROM git_projects JOIN git_sources ON git_sources.id = git_projects.source_id
LEFT JOIN ai_providers ON ai_providers.id = git_projects.ai_provider_id
ORDER BY git_projects.full_name, git_projects.id LIMIT $1 OFFSET $2;

-- name: CountGitProjects :one
SELECT count(*) FROM git_projects;
