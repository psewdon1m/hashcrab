ALTER TABLE content_snapshots ADD COLUMN experiment_id TEXT REFERENCES experiments(id);
ALTER TABLE content_snapshots ADD COLUMN manifest_json TEXT;
ALTER TABLE observation_windows ADD COLUMN content_snapshot_id TEXT REFERENCES content_snapshots(id);
ALTER TABLE observation_windows ADD COLUMN manifest_hash TEXT;
ALTER TABLE observation_windows ADD COLUMN frozen_run_id INTEGER REFERENCES aggregation_runs(id);
ALTER TABLE observation_windows ADD COLUMN test_data INTEGER NOT NULL DEFAULT 0 CHECK(test_data IN (0,1));
ALTER TABLE request_facts ADD COLUMN timestamp_utc TEXT GENERATED ALWAYS AS (
    substr(timestamp,1,19) || '.' ||
    substr(CASE WHEN substr(timestamp,20,1)='.' THEN substr(timestamp,21,length(timestamp)-21) ELSE '' END || '000000000',1,9)
) VIRTUAL;
CREATE INDEX idx_request_utc ON request_facts(timestamp_utc, request_id);
CREATE INDEX idx_request_origin_utc ON request_facts(traffic_origin, timestamp_utc, request_id);

CREATE TABLE registry_agents (
    registry_version TEXT NOT NULL REFERENCES registry_versions(version),
    provider_id TEXT NOT NULL REFERENCES providers(id),
    agent_id TEXT NOT NULL REFERENCES agents(id),
    provider_name TEXT NOT NULL,
    agent_name TEXT NOT NULL,
    purpose TEXT NOT NULL,
    user_agent_pattern TEXT NOT NULL,
    dns_suffixes_json TEXT NOT NULL,
    PRIMARY KEY(registry_version, agent_id)
);

CREATE TABLE observation_results (
    run_id INTEGER PRIMARY KEY REFERENCES aggregation_runs(id),
    payload_json TEXT NOT NULL
);
CREATE UNIQUE INDEX idx_observation_input ON aggregation_runs(window_id, version, input_watermark)
    WHERE version='aggregate.v2' AND status='COMPLETED';

CREATE TABLE observation_gateway (
    run_id INTEGER NOT NULL REFERENCES aggregation_runs(id),
    site_id TEXT NOT NULL,
    provider_id TEXT NOT NULL,
    agent_id TEXT NOT NULL,
    path TEXT NOT NULL,
    attempts INTEGER NOT NULL,
    deliveries INTEGER NOT NULL,
    PRIMARY KEY(run_id,site_id,provider_id,agent_id,path)
);

CREATE TABLE observation_host_health (
    endpoint TEXT PRIMARY KEY,
    checked_at TEXT NOT NULL,
    state TEXT NOT NULL,
    status_code INTEGER NOT NULL
);
