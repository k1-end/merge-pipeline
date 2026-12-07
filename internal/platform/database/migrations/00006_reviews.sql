-- +goose Up
CREATE TABLE ai_providers (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL UNIQUE,
    provider_type text NOT NULL,
    api_base_url text NOT NULL,
    api_key bytea,
    model_name text NOT NULL,
    max_tokens_per_request integer NOT NULL CHECK (max_tokens_per_request BETWEEN 1 AND 1000000),
    temperature double precision NOT NULL CHECK (temperature BETWEEN 0 AND 2),
    input_cost_per_million double precision NOT NULL CHECK (input_cost_per_million BETWEEN 0 AND 1000000),
    output_cost_per_million double precision NOT NULL CHECK (output_cost_per_million BETWEEN 0 AND 1000000),
    system_prompt text NOT NULL DEFAULT '',
    review_prompt_template text NOT NULL DEFAULT '',
    is_active boolean NOT NULL,
    is_default boolean NOT NULL,
    config_version bigint NOT NULL DEFAULT 1,
    CHECK (NOT is_default OR is_active)
);
CREATE UNIQUE INDEX ai_providers_one_default ON ai_providers (is_default) WHERE is_default;

ALTER TABLE git_projects ADD COLUMN ai_provider_id bigint REFERENCES ai_providers(id);

CREATE TABLE git_reviews (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    merge_request_id bigint NOT NULL REFERENCES git_merge_requests(id),
    revision_id bigint NOT NULL,
    provider_id bigint NOT NULL REFERENCES ai_providers(id),
    provider_version bigint NOT NULL,
    provider_name text NOT NULL,
    model text NOT NULL,
    input_price double precision NOT NULL,
    output_price double precision NOT NULL,
    job_id bigint UNIQUE,
    automatic boolean NOT NULL DEFAULT false,
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','completed','failed','cancelled')),
    attempt integer NOT NULL DEFAULT 0,
    input_tokens integer NOT NULL DEFAULT 0,
    output_tokens integer NOT NULL DEFAULT 0,
    duration_ms bigint NOT NULL DEFAULT 0,
    cost_usd double precision NOT NULL DEFAULT 0,
    summary text NOT NULL DEFAULT '',
    error_message text,
    created_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    FOREIGN KEY (merge_request_id, revision_id) REFERENCES git_revisions(merge_request_id, id)
);
CREATE UNIQUE INDEX git_reviews_one_active ON git_reviews (merge_request_id) WHERE status IN ('queued', 'running');
CREATE UNIQUE INDEX git_reviews_auto_once ON git_reviews (merge_request_id, revision_id) WHERE automatic;
CREATE INDEX git_reviews_latest ON git_reviews (merge_request_id, id DESC);

CREATE TABLE git_review_findings (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    review_id bigint NOT NULL REFERENCES git_reviews(id),
    file_path text NOT NULL,
    line_number integer CHECK (line_number > 0),
    side text NOT NULL CHECK (side IN ('old','new')),
    comment_type text NOT NULL,
    severity text NOT NULL,
    content text NOT NULL,
    publication_status text NOT NULL DEFAULT 'pending',
    publication_error text,
    resolved boolean NOT NULL DEFAULT false
);
CREATE INDEX git_findings_review ON git_review_findings (review_id, id);

CREATE TABLE git_review_logs (
    sequence bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    review_id bigint NOT NULL REFERENCES git_reviews(id),
    stream text NOT NULL,
    text text NOT NULL
);
CREATE INDEX git_review_logs_order ON git_review_logs (review_id, sequence);

-- +goose Down
DROP TABLE git_review_logs;
DROP TABLE git_review_findings;
DROP TABLE git_reviews;
ALTER TABLE git_projects DROP COLUMN ai_provider_id;
DROP TABLE ai_providers;
