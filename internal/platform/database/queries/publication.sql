-- name: GetLatestCompletedGitReview :one
SELECT * FROM git_reviews WHERE merge_request_id = $1 AND status = 'completed' ORDER BY id DESC LIMIT 1;

-- name: HasUnpublishedFindings :one
SELECT EXISTS (SELECT 1 FROM git_review_findings WHERE review_id = $1 AND external_comment_id IS NULL);

-- name: SetFindingPublication :exec
UPDATE git_review_findings SET publication_status = $2, publication_error = $3, anchor = $4,
    external_comment_id = $5, external_comment_kind = $6 WHERE id = $1 AND external_comment_id IS NULL;

-- name: SetFindingResolution :one
UPDATE git_review_findings SET resolved = $3,
    resolved_at = CASE WHEN NOT $3 THEN NULL WHEN resolved THEN coalesce(resolved_at, now()) ELSE now() END
WHERE review_id = $1 AND id = $2 RETURNING id, resolved, resolved_at;
