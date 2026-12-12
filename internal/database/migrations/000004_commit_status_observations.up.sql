CREATE TABLE commit_status_observations (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    repository_id INTEGER NOT NULL CHECK (repository_id > 0),
    status_id INTEGER NOT NULL CHECK (status_id > 0),
    commit_sha TEXT NOT NULL,
    context_key TEXT NOT NULL,
    delivery_id TEXT NOT NULL CHECK (length(delivery_id) > 0),
    created_at TEXT NOT NULL,
    received_at_ms INTEGER NOT NULL,
    snapshot TEXT NOT NULL,
    UNIQUE (repository_id, status_id)
);

CREATE INDEX idx_commit_status_stream ON commit_status_observations
    (repository_id, commit_sha, context_key, created_at DESC, status_id DESC);

CREATE INDEX idx_commit_status_anchor ON commit_status_observations
    (repository_id, commit_sha, context_key, id);
