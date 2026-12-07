-- name: LockGitMergeRequest :one
SELECT * FROM git_merge_requests WHERE id=$1 FOR UPDATE;

-- name: GetGitRevision :one
SELECT * FROM git_revisions WHERE id=$1;

-- name: ReserveGitReview :one
INSERT INTO git_reviews (merge_request_id, revision_id, provider_id, provider_version, provider_name, model, input_price, output_price, automatic)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
ON CONFLICT DO NOTHING RETURNING *;

-- name: SetGitReviewJob :exec
UPDATE git_reviews SET job_id=$2 WHERE id=$1;

-- name: GetGitReview :one
SELECT * FROM git_reviews WHERE id=$1;

-- name: GetGitReviewByJob :one
SELECT * FROM git_reviews WHERE job_id=$1;

-- name: StartGitReview :one
UPDATE git_reviews SET status='running',attempt=$3,error_message=NULL
WHERE id=$1 AND job_id=$2 AND status IN ('queued','running') AND attempt < $3 RETURNING *;

-- name: LockGitReview :one
SELECT * FROM git_reviews WHERE id=$1 FOR UPDATE;

-- name: FinishGitReview :exec
UPDATE git_reviews SET status=$2,error_message=$3,duration_ms=$4,summary=$5,input_tokens=$6,output_tokens=$7,cost_usd=$8,
 completed_at=CASE WHEN $2 IN ('completed','failed','cancelled') THEN now() ELSE NULL END WHERE id=$1;

-- name: InsertGitReviewFinding :exec
INSERT INTO git_review_findings (review_id,file_path,line_number,side,comment_type,severity,content) VALUES ($1,$2,$3,$4,$5,$6,$7);

-- name: ListGitReviewFindings :many
SELECT * FROM git_review_findings WHERE review_id=$1 ORDER BY id;

-- name: AppendGitReviewLog :exec
INSERT INTO git_review_logs (review_id,stream,text) VALUES ($1,$2,$3);

-- name: ListGitReviewLogs :many
SELECT sequence,stream,text FROM git_review_logs WHERE review_id=$1 AND sequence>$2 ORDER BY sequence LIMIT 101;
