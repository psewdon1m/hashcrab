CREATE TABLE twins_windows (
    id TEXT PRIMARY KEY,
    experiment TEXT NOT NULL,
    snapshot TEXT NOT NULL,
    manifest_hash TEXT NOT NULL,
    manifest_json TEXT NOT NULL,
    policy_version TEXT NOT NULL,
    registry_version TEXT NOT NULL,
    registry_hash TEXT NOT NULL,
    classifier_version TEXT NOT NULL,
    calculation_version TEXT NOT NULL,
    starts_at TEXT NOT NULL,
    ends_at TEXT NOT NULL,
    state TEXT NOT NULL DEFAULT 'LOCAL_PLANNED'
        CHECK(state IN ('LOCAL_PLANNED','OBSERVING','CLOSED','INVALID')),
    frozen_report TEXT,
    frozen_hash TEXT,
    UNIQUE(experiment,snapshot)
);
CREATE TABLE twins_pairs (
    window_id TEXT NOT NULL REFERENCES twins_windows(id),
    pair_id TEXT NOT NULL,
    source_id TEXT NOT NULL,
    hub TEXT NOT NULL,
    path TEXT NOT NULL,
    v1_id TEXT NOT NULL,
    v0_id TEXT NOT NULL,
    PRIMARY KEY(window_id,pair_id),
    UNIQUE(window_id,source_id),
    UNIQUE(window_id,v1_id),
    UNIQUE(window_id,v0_id)
) WITHOUT ROWID;
CREATE TABLE twins_index_queue (
    window_id TEXT NOT NULL REFERENCES twins_windows(id),
    mode TEXT NOT NULL CHECK(mode IN ('dry-run','live')),
    event_id TEXT NOT NULL,
    url TEXT NOT NULL,
    revision TEXT NOT NULL,
    kind TEXT NOT NULL CHECK(kind IN ('start','update','delete')),
    state TEXT NOT NULL CHECK(state IN ('pending','sending','retry','accepted','awaiting_key','rejected','exhausted','uncertain')),
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt TEXT NOT NULL,
    attempted_at TEXT,
    last_status INTEGER,
    PRIMARY KEY(window_id,mode,event_id)
) WITHOUT ROWID;
CREATE INDEX twins_index_pending ON twins_index_queue(window_id,mode,state,next_attempt);
CREATE TABLE twins_external_snapshots (
    window_id TEXT NOT NULL REFERENCES twins_windows(id),
    payload_hash TEXT NOT NULL,
    source TEXT NOT NULL,
    received_at TEXT NOT NULL,
    payload_json TEXT NOT NULL,
    PRIMARY KEY(window_id,payload_hash)
) WITHOUT ROWID;
CREATE INDEX twins_external_latest ON twins_external_snapshots(window_id,source,received_at);
CREATE TABLE twins_probe_states (
    probe TEXT PRIMARY KEY,
    last_failure_at TEXT NOT NULL,
    consecutive_failures INTEGER NOT NULL
) WITHOUT ROWID;

