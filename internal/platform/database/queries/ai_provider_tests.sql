-- name: RecordAIProviderTest :exec
INSERT INTO ai_provider_tests (job_id, provider_id, config_version) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING;

-- name: GetLatestAIProviderTest :one
SELECT * FROM ai_provider_tests WHERE provider_id = $1 AND config_version = $2 ORDER BY job_id DESC LIMIT 1;

-- name: FinishAIProviderTest :exec
UPDATE ai_provider_tests SET status = $2, error_message = $3, completed_at = now() WHERE job_id = $1 AND status = 'queued';
