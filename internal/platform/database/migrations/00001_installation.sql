-- +goose Up
CREATE TABLE installation (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    namespace uuid NOT NULL DEFAULT gen_random_uuid(),
    upstream_writes_enabled boolean NOT NULL DEFAULT false
);

INSERT INTO installation DEFAULT VALUES;

-- +goose Down
DROP TABLE installation;
