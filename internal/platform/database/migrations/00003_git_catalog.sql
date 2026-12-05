-- +goose Up
CREATE TABLE git_sources (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL UNIQUE,
    source_type text NOT NULL CHECK (source_type IN ('github', 'gitlab')),
    base_url text NOT NULL,
    access_token bytea,
    webhook_secret bytea,
    is_active boolean NOT NULL DEFAULT true,
    sync_enabled boolean NOT NULL DEFAULT true,
    connection_version bigint NOT NULL DEFAULT 1
);

CREATE TABLE git_projects (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    source_id bigint NOT NULL REFERENCES git_sources(id),
    external_id bigint NOT NULL CHECK (external_id > 0),
    name text NOT NULL,
    full_name text NOT NULL,
    web_url text NOT NULL DEFAULT '',
    clone_url text NOT NULL DEFAULT '',
    default_branch text NOT NULL DEFAULT 'main',
    is_active boolean NOT NULL DEFAULT true,
    auto_review_enabled boolean NOT NULL DEFAULT false,
    review_on_draft boolean NOT NULL DEFAULT false,
    auto_post_comments_enabled boolean NOT NULL DEFAULT false,
    last_synced_at timestamptz,
    UNIQUE (source_id, external_id)
);

-- +goose Down
DROP TABLE git_projects;
DROP TABLE git_sources;
