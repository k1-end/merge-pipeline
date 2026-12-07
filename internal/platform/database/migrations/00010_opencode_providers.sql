-- +goose Up
ALTER TABLE ai_providers
    ADD COLUMN opencode_transport text NOT NULL DEFAULT '' CHECK (opencode_transport IN ('', 'chat', 'responses')),
    ADD COLUMN opencode_reasoning_effort text NOT NULL DEFAULT '' CHECK (opencode_reasoning_effort IN ('', 'none', 'minimal', 'low', 'medium', 'high', 'xhigh')),
    ADD COLUMN opencode_headers bytea;

-- +goose Down
ALTER TABLE ai_providers DROP COLUMN opencode_headers, DROP COLUMN opencode_reasoning_effort, DROP COLUMN opencode_transport;
