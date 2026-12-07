-- +goose Up
CREATE TABLE git_webhook_deliveries (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    source_id bigint NOT NULL REFERENCES git_sources(id),
    source_binding text NOT NULL,
    dedup_key text NOT NULL,
    event_type text NOT NULL,
    project_external_id bigint,
    request_iid bigint,
    job_id bigint,
    received_at timestamptz NOT NULL DEFAULT now(),
    processed_at timestamptz,
    UNIQUE (source_id, source_binding, dedup_key),
    CHECK ((project_external_id IS NULL) = (request_iid IS NULL))
);
CREATE INDEX git_webhook_processed_idx ON git_webhook_deliveries (processed_at) WHERE processed_at IS NOT NULL;

CREATE TABLE git_merge_requests (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint NOT NULL REFERENCES git_projects(id),
    external_id bigint NOT NULL CHECK (external_id > 0),
    external_iid bigint NOT NULL CHECK (external_iid > 0),
    title text NOT NULL,
    description text NOT NULL,
    state text NOT NULL CHECK (state IN ('opened', 'draft', 'closed', 'merged')),
    author_username text NOT NULL,
    source_branch text NOT NULL,
    target_branch text NOT NULL,
    web_url text NOT NULL,
    opened_at timestamptz NOT NULL,
    external_updated_at timestamptz NOT NULL,
    closed_at timestamptz,
    merged_at timestamptz,
    current_revision_id bigint,
    UNIQUE (project_id, external_iid),
    UNIQUE (project_id, external_id)
);

CREATE TABLE git_revisions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    merge_request_id bigint NOT NULL REFERENCES git_merge_requests(id),
    base_sha text NOT NULL,
    start_sha text NOT NULL,
    head_sha text NOT NULL,
    imported_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (merge_request_id, base_sha, start_sha, head_sha),
    UNIQUE (merge_request_id, id)
);

ALTER TABLE git_merge_requests ADD CONSTRAINT git_merge_requests_current_revision_fk
    FOREIGN KEY (id, current_revision_id) REFERENCES git_revisions (merge_request_id, id);

CREATE TABLE git_revision_changes (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    revision_id bigint NOT NULL REFERENCES git_revisions(id),
    file_path text NOT NULL,
    old_path text NOT NULL,
    change_type text NOT NULL CHECK (change_type IN ('added', 'deleted', 'renamed', 'modified')),
    diff text NOT NULL,
    UNIQUE (revision_id, file_path)
);

-- +goose Down
DROP TABLE git_revision_changes;
ALTER TABLE git_merge_requests DROP CONSTRAINT git_merge_requests_current_revision_fk;
DROP TABLE git_revisions;
DROP TABLE git_merge_requests;
DROP TABLE git_webhook_deliveries;
