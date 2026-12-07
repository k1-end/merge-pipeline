-- name: HasAutomaticGitReview :one
SELECT EXISTS (SELECT 1 FROM git_reviews WHERE merge_request_id = $1 AND revision_id = $2 AND automatic);

-- name: ListGitRequestReviews :many
SELECT id, provider_name, status, created_at FROM git_reviews WHERE merge_request_id = $1 ORDER BY id DESC;

-- name: ListReviewRequests :many
SELECT listed.*, coalesce((SELECT label FROM git_size_results WHERE merge_request_id = listed.id AND status = 'completed'), '')::text AS size_label
FROM git_request_review_list listed
WHERE (sqlc.arg(project_filter)::bigint = 0 OR project_id = sqlc.arg(project_filter))
  AND (sqlc.arg(author_filter)::text = '' OR author_username ILIKE '%' || sqlc.arg(author_filter) || '%')
  AND (sqlc.arg(name_filter)::text = '' OR title ILIKE '%' || sqlc.arg(name_filter) || '%')
  AND state = sqlc.arg(state_filter)::text
  AND (sqlc.arg(review_filter)::text = '' OR review_status = sqlc.arg(review_filter))
ORDER BY external_updated_at DESC, id DESC LIMIT $1 OFFSET $2;

-- name: CountReviewRequests :one
SELECT count(*) FROM git_request_review_list
WHERE (sqlc.arg(project_filter)::bigint = 0 OR project_id = sqlc.arg(project_filter))
  AND (sqlc.arg(author_filter)::text = '' OR author_username ILIKE '%' || sqlc.arg(author_filter) || '%')
  AND (sqlc.arg(name_filter)::text = '' OR title ILIKE '%' || sqlc.arg(name_filter) || '%')
  AND state = sqlc.arg(state_filter)::text
  AND (sqlc.arg(review_filter)::text = '' OR review_status = sqlc.arg(review_filter));

-- name: ListReviewBatchCandidates :many
SELECT id FROM git_request_review_list
WHERE (sqlc.arg(project_filter)::bigint = 0 OR project_id = sqlc.arg(project_filter))
  AND (sqlc.arg(author_filter)::text = '' OR author_username ILIKE '%' || sqlc.arg(author_filter) || '%')
  AND (sqlc.arg(name_filter)::text = '' OR title ILIKE '%' || sqlc.arg(name_filter) || '%')
  AND state = sqlc.arg(state_filter)::text
  AND (sqlc.arg(review_filter)::text = '' OR review_status = sqlc.arg(review_filter))
  AND id > sqlc.arg(after_id)::bigint AND id <= sqlc.arg(through_id)::bigint
ORDER BY id LIMIT 100;

-- name: InitReviewBatch :exec
INSERT INTO git_review_batches (job_id, through_id)
SELECT $1, coalesce(max(id), 0) FROM git_merge_requests ON CONFLICT DO NOTHING;

-- name: LockReviewBatch :one
SELECT * FROM git_review_batches WHERE job_id = $1 FOR UPDATE;

-- name: AdvanceReviewBatch :exec
UPDATE git_review_batches SET after_id = $2 WHERE job_id = $1;

-- name: DeleteReviewBatch :exec
DELETE FROM git_review_batches WHERE job_id = $1;

-- name: ListReviews :many
SELECT r.id, r.merge_request_id, m.title, r.provider_name, r.status, r.cost_usd, r.created_at
FROM git_reviews r JOIN git_merge_requests m ON m.id = r.merge_request_id
ORDER BY r.id DESC LIMIT $1 OFFSET $2;

-- name: CountReviews :one
SELECT count(*) FROM git_reviews;

-- name: DashboardMetrics :one
SELECT (SELECT count(*) FROM git_projects WHERE is_active) AS active,
       (SELECT count(*) FROM git_merge_requests WHERE state = 'opened') AS open,
       (SELECT count(*) FROM git_reviews WHERE status = 'queued') AS pending,
       (SELECT count(*) FROM git_review_findings WHERE NOT resolved) AS unresolved;

-- name: DashboardRecent :many
SELECT id, title, project, state, opened_at FROM git_request_review_list ORDER BY opened_at DESC, id DESC LIMIT 8;
