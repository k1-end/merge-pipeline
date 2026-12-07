-- +goose Up
ALTER TABLE git_projects
    ADD COLUMN cache_status text NOT NULL DEFAULT 'missing' CHECK (cache_status IN ('missing','queued','ready','failed')),
    ADD COLUMN cache_error text,
    ADD COLUMN cache_job_id bigint;

-- +goose Down
ALTER TABLE git_projects DROP COLUMN cache_job_id, DROP COLUMN cache_error, DROP COLUMN cache_status;
