-- Store typed observations, not entire webhook payloads. Delivery receipt
-- order is not authoritative check lifecycle order.
CREATE TABLE check_run_observations (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    repository_id INTEGER NOT NULL CHECK (repository_id > 0),
    check_run_id INTEGER NOT NULL CHECK (check_run_id > 0),
    delivery_id TEXT NOT NULL CHECK (length(delivery_id) > 0),
    received_at_ms INTEGER NOT NULL,
    snapshot TEXT NOT NULL,
    event_time TEXT,
    UNIQUE (repository_id, check_run_id, delivery_id)
);

CREATE INDEX idx_check_run_observations_identity
    ON check_run_observations (repository_id, check_run_id, id);

CREATE INDEX idx_check_run_observations_received_at
    ON check_run_observations (received_at_ms);
