-- +goose Up
CREATE TABLE ai_provider_tests (
    job_id bigint PRIMARY KEY,
    provider_id bigint NOT NULL REFERENCES ai_providers(id),
    config_version bigint NOT NULL,
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'completed', 'failed', 'cancelled')),
    error_message text,
    created_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz
);
CREATE INDEX ai_provider_tests_latest ON ai_provider_tests (provider_id, config_version, job_id DESC);

-- +goose Down
DROP TABLE ai_provider_tests;
