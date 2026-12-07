-- +goose Up
CREATE TABLE git_review_batches (
    job_id bigint PRIMARY KEY,
    after_id bigint NOT NULL DEFAULT 0,
    through_id bigint NOT NULL
);

CREATE VIEW git_request_review_list AS
SELECT mr.id, mr.external_iid, mr.title, mr.author_username, mr.state, mr.project_id,
    p.full_name AS project, mr.external_updated_at, mr.opened_at,
    coalesce(r.id, 0) AS review_id, coalesce(r.status, 'none') AS review_status
FROM git_merge_requests mr JOIN git_projects p ON p.id = mr.project_id
LEFT JOIN LATERAL (
    SELECT id, status FROM git_reviews WHERE merge_request_id = mr.id ORDER BY id DESC LIMIT 1
) r ON true;

-- +goose Down
DROP VIEW git_request_review_list;
DROP TABLE git_review_batches;
