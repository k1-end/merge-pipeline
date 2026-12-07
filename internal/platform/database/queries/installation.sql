-- name: GetInstallation :one
SELECT namespace, upstream_writes_enabled
FROM installation
WHERE singleton;

-- name: LockUpstreamWriteFence :one
SELECT upstream_writes_enabled, upstream_write_epoch FROM installation WHERE singleton FOR SHARE;

-- name: SetUpstreamWriteFence :exec
UPDATE installation SET upstream_writes_enabled = $1, upstream_write_epoch = upstream_write_epoch + 1
WHERE singleton AND upstream_writes_enabled <> $1;

-- name: Ready :one
SELECT EXISTS (SELECT upstream_write_epoch FROM installation WHERE singleton)
    AND to_regclass('app_user') IS NOT NULL
    AND to_regclass('staff_session') IS NOT NULL
    AND to_regclass('staff_login_attempt') IS NOT NULL
    AND to_regclass('git_sources') IS NOT NULL
    AND to_regclass('git_projects') IS NOT NULL
    AND to_regclass('git_webhook_deliveries') IS NOT NULL
    AND to_regclass('git_merge_requests') IS NOT NULL
    AND to_regclass('git_revisions') IS NOT NULL
    AND to_regclass('git_revision_changes') IS NOT NULL
    AND to_regclass('git_discussions') IS NOT NULL
    AND to_regclass('git_sync_logs') IS NOT NULL
    AND to_regclass('git_sync_checkpoints') IS NOT NULL
    AND to_regclass('ai_providers') IS NOT NULL
    AND to_regclass('git_reviews') IS NOT NULL
    AND to_regclass('git_review_findings') IS NOT NULL
    AND to_regclass('git_review_logs') IS NOT NULL
    AND to_regclass('git_review_batches') IS NOT NULL
    AND to_regclass('git_request_review_list') IS NOT NULL
    AND to_regclass('ai_provider_tests') IS NOT NULL
    AND to_regclass('size_label_policy') IS NOT NULL
    AND to_regclass('git_size_results') IS NOT NULL
    AND to_regclass('river_job') IS NOT NULL
    AND to_regclass('river_queue') IS NOT NULL AS ready;
