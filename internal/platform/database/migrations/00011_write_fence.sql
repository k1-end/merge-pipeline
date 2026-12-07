-- +goose Up
ALTER TABLE installation ADD COLUMN upstream_write_epoch bigint NOT NULL DEFAULT 1;

-- +goose Down
ALTER TABLE installation DROP COLUMN upstream_write_epoch;
