-- +goose Up
ALTER TABLE git_review_findings
    ADD COLUMN anchor jsonb,
    ADD COLUMN external_comment_id bigint,
    ADD COLUMN external_comment_kind text,
    ADD COLUMN resolved_at timestamptz;
CREATE INDEX git_findings_remote_comment ON git_review_findings(external_comment_kind, external_comment_id) WHERE external_comment_id IS NOT NULL;

-- +goose Down
DROP INDEX git_findings_remote_comment;
ALTER TABLE git_review_findings DROP COLUMN resolved_at, DROP COLUMN external_comment_kind, DROP COLUMN external_comment_id, DROP COLUMN anchor;
