-- name: GetSizePolicy :one
SELECT * FROM size_label_policy WHERE singleton;

-- name: ReadSizePolicyForWrite :one
SELECT * FROM size_label_policy WHERE singleton FOR SHARE;

-- name: LockSizePolicy :one
SELECT * FROM size_label_policy WHERE singleton FOR UPDATE;

-- name: UpdateSizePolicy :one
UPDATE size_label_policy SET enabled = $1, xs_max = $2, s_max = $3, m_max = $4, l_max = $5, revision = revision + 1
WHERE singleton RETURNING *;

-- name: CountAppliedSizes :one
SELECT count(*) FROM git_size_results WHERE status = 'completed';

-- name: GetSizeResult :one
SELECT * FROM git_size_results WHERE merge_request_id = $1;

-- name: SaveSizeResult :exec
INSERT INTO git_size_results (merge_request_id, revision_id, policy_revision, status, label, additions, deletions, error_message, labeled_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,CASE WHEN $4 = 'completed' THEN now() ELSE NULL END)
ON CONFLICT (merge_request_id) DO UPDATE SET revision_id = excluded.revision_id, policy_revision = excluded.policy_revision,
    status = excluded.status,label = excluded.label,additions = excluded.additions,deletions = excluded.deletions,
    error_message = excluded.error_message,labeled_at = excluded.labeled_at;

-- name: LastSizeCandidate :one
SELECT coalesce(max(id),0)::bigint FROM git_merge_requests;

-- name: SelectSizeCandidates :many
SELECT m.id, m.current_revision_id FROM git_merge_requests m
JOIN git_projects p ON p.id = m.project_id JOIN git_sources s ON s.id = p.source_id
LEFT JOIN git_size_results r ON r.merge_request_id = m.id
WHERE m.id > sqlc.arg(after_id)::bigint AND m.id <= sqlc.arg(through_id)::bigint
  AND m.current_revision_id IS NOT NULL AND p.is_active AND s.is_active AND m.state IN ('opened','draft')
  AND (sqlc.arg(force)::boolean OR r.status IS DISTINCT FROM 'completed' OR r.revision_id <> m.current_revision_id OR r.policy_revision <> sqlc.arg(policy_revision)::bigint)
ORDER BY m.id LIMIT 100;
