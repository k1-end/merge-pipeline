-- name: GetInstallation :one
SELECT namespace, upstream_writes_enabled
FROM installation
WHERE singleton;

-- name: Ready :one
SELECT EXISTS (SELECT 1 FROM installation WHERE singleton)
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
    AND to_regclass('river_job') IS NOT NULL
    AND to_regclass('river_queue') IS NOT NULL AS ready;
