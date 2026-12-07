-- name: QueueRepositoryCache :exec
UPDATE git_projects SET cache_job_id = $2, cache_status = 'queued', cache_error = NULL WHERE id = $1;

-- name: FinishRepositoryCache :exec
UPDATE git_projects SET cache_status = $3, cache_error = $4 WHERE id = $1 AND cache_job_id = $2;
