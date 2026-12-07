-- +goose Up
ALTER TABLE git_merge_requests
    ADD COLUMN discussion_synced_at timestamptz,
    ADD COLUMN discussion_error text;

CREATE TABLE git_discussions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    merge_request_id bigint NOT NULL REFERENCES git_merge_requests(id),
    provider_kind text NOT NULL,
    external_id bigint NOT NULL CHECK (external_id > 0),
    details jsonb NOT NULL,
    deleted_at timestamptz,
    UNIQUE (merge_request_id, provider_kind, external_id)
);

CREATE TABLE git_sync_logs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint NOT NULL REFERENCES git_projects(id),
    operation text NOT NULL,
    status text NOT NULL CHECK (status IN ('completed', 'failed')),
    new_count integer NOT NULL,
    updated_count integer NOT NULL,
    errors text[] NOT NULL,
    started_at timestamptz NOT NULL,
    completed_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE git_sync_checkpoints (
    kind text PRIMARY KEY,
    slot timestamptz NOT NULL
);

-- +goose Down
DROP TABLE git_sync_checkpoints;
DROP TABLE git_sync_logs;
DROP TABLE git_discussions;
ALTER TABLE git_merge_requests DROP COLUMN discussion_synced_at, DROP COLUMN discussion_error;
