-- +goose Up
CREATE TABLE size_label_policy (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    revision bigint NOT NULL DEFAULT 1,
    enabled boolean NOT NULL DEFAULT true,
    xs_max bigint NOT NULL DEFAULT 10,
    s_max bigint NOT NULL DEFAULT 50,
    m_max bigint NOT NULL DEFAULT 150,
    l_max bigint NOT NULL DEFAULT 400,
    CHECK (xs_max >= 0 AND xs_max < s_max AND s_max < m_max AND m_max < l_max AND l_max <= 4294967295)
);
INSERT INTO size_label_policy DEFAULT VALUES;

CREATE TABLE git_size_results (
    merge_request_id bigint PRIMARY KEY REFERENCES git_merge_requests(id),
    revision_id bigint NOT NULL,
    policy_revision bigint NOT NULL,
    status text NOT NULL CHECK (status IN ('pending','completed','failed')),
    label text NOT NULL DEFAULT '',
    additions bigint NOT NULL DEFAULT 0,
    deletions bigint NOT NULL DEFAULT 0,
    error_message text,
    labeled_at timestamptz,
    FOREIGN KEY (merge_request_id,revision_id) REFERENCES git_revisions(merge_request_id,id)
);

-- +goose Down
DROP TABLE git_size_results;
DROP TABLE size_label_policy;
