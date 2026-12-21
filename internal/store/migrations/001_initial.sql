CREATE TABLE IF NOT EXISTS schema_migrations (
    version TEXT PRIMARY KEY,
    applied_at TEXT NOT NULL
);

CREATE TABLE sites (
    id TEXT PRIMARY KEY,
    public_hostname TEXT NOT NULL UNIQUE,
    agent_hostname TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    topic_type TEXT NOT NULL,
    language TEXT NOT NULL,
    status TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE pages (
    id TEXT PRIMARY KEY,
    site_id TEXT NOT NULL REFERENCES sites(id),
    stable_id TEXT NOT NULL,
    canonical_path TEXT NOT NULL,
    hub_id TEXT,
    page_type TEXT NOT NULL,
    complexity_tier TEXT,
    publication_batch TEXT,
    published_at TEXT,
    content_modified_at TEXT,
    UNIQUE(site_id, stable_id),
    UNIQUE(site_id, canonical_path)
);
CREATE INDEX idx_pages_site_published ON pages(site_id, published_at);

CREATE TABLE experiments (
    id TEXT PRIMARY KEY,
    protocol_version TEXT NOT NULL,
    seed_version TEXT NOT NULL,
    publication_batch TEXT NOT NULL,
    status TEXT NOT NULL,
    starts_at TEXT,
    ends_at TEXT,
    created_at TEXT NOT NULL
);

CREATE TABLE treatments (
    experiment_id TEXT NOT NULL REFERENCES experiments(id),
    id TEXT NOT NULL,
    name TEXT NOT NULL,
    ordinal INTEGER NOT NULL,
    capabilities_json TEXT NOT NULL,
    PRIMARY KEY(experiment_id, id)
);

CREATE TABLE experiment_assignments (
    experiment_id TEXT NOT NULL REFERENCES experiments(id),
    page_id TEXT NOT NULL REFERENCES pages(id),
    stratum_id TEXT NOT NULL,
    treatment_id TEXT NOT NULL,
    randomization_seed_version TEXT NOT NULL,
    assigned_at TEXT NOT NULL,
    assignment_hash TEXT NOT NULL,
    PRIMARY KEY(experiment_id, page_id),
    FOREIGN KEY(experiment_id, treatment_id) REFERENCES treatments(experiment_id, id)
);

CREATE TABLE content_snapshots (
    id TEXT PRIMARY KEY,
    version TEXT NOT NULL UNIQUE,
    generator_version TEXT NOT NULL,
    manifest_hash TEXT NOT NULL,
    created_at TEXT NOT NULL,
    activated_at TEXT,
    status TEXT NOT NULL
);

CREATE TABLE content_snapshot_pages (
    snapshot_id TEXT NOT NULL REFERENCES content_snapshots(id),
    page_id TEXT NOT NULL REFERENCES pages(id),
    treatment_id TEXT,
    published_at TEXT NOT NULL,
    canonical_hash TEXT NOT NULL,
    artifacts_json TEXT NOT NULL,
    PRIMARY KEY(snapshot_id, page_id)
);

CREATE TABLE observation_windows (
    id TEXT PRIMARY KEY,
    experiment_id TEXT NOT NULL REFERENCES experiments(id),
    starts_at TEXT NOT NULL,
    ends_at TEXT NOT NULL,
    frozen_at TEXT,
    classifier_version TEXT NOT NULL,
    registry_version TEXT NOT NULL,
    aggregation_version TEXT NOT NULL,
    status TEXT NOT NULL
);

CREATE TABLE observation_window_pages (
    window_id TEXT NOT NULL REFERENCES observation_windows(id),
    page_id TEXT NOT NULL REFERENCES pages(id),
    eligible INTEGER NOT NULL CHECK(eligible IN (0, 1)),
    published_at_snapshot TEXT NOT NULL,
    PRIMARY KEY(window_id, page_id)
);

CREATE TABLE ingestion_files (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    device_id TEXT NOT NULL,
    inode TEXT NOT NULL,
    generation INTEGER NOT NULL,
    path TEXT NOT NULL,
    first_seen_at TEXT NOT NULL,
    last_committed_offset INTEGER NOT NULL DEFAULT 0,
    checkpoint_hash TEXT,
    checkpoint_bytes INTEGER NOT NULL DEFAULT 0,
    prefix_hash TEXT,
    prefix_bytes INTEGER NOT NULL DEFAULT 0,
    eof_hash TEXT,
    eof_seen INTEGER NOT NULL DEFAULT 0 CHECK(eof_seen IN (0, 1)),
    fully_ingested_at TEXT,
    lines_seen INTEGER NOT NULL DEFAULT 0,
    events_inserted INTEGER NOT NULL DEFAULT 0,
    duplicates_seen INTEGER NOT NULL DEFAULT 0,
    dead_lettered INTEGER NOT NULL DEFAULT 0,
    collisions_seen INTEGER NOT NULL DEFAULT 0,
    UNIQUE(device_id, inode, generation)
);

CREATE TABLE request_facts (
    request_id TEXT PRIMARY KEY,
    timestamp TEXT NOT NULL,
    ingested_at TEXT NOT NULL,
    site_id TEXT NOT NULL,
    page_id TEXT,
    hostname TEXT NOT NULL,
    method TEXT NOT NULL,
    http_version TEXT NOT NULL,
    path_normalized TEXT NOT NULL,
    route_class TEXT NOT NULL,
    representation TEXT NOT NULL,
    status INTEGER NOT NULL,
    response_bytes INTEGER NOT NULL,
    latency_ms INTEGER NOT NULL,
    normalized_user_agent TEXT NOT NULL,
    traffic_origin TEXT NOT NULL CHECK(traffic_origin IN ('external','internal','synthetic')),
    origin_reason TEXT NOT NULL,
    origin_policy_version TEXT NOT NULL,
    experiment_id TEXT,
    treatment_id TEXT,
    edge_policy_version TEXT NOT NULL,
    content_snapshot_version TEXT NOT NULL,
    endpoint_fingerprint TEXT NOT NULL,
    previous_bridge_fingerprint TEXT,
    fingerprint_version TEXT NOT NULL,
    key_epoch TEXT NOT NULL,
    payload_hash TEXT NOT NULL,
    ingestion_file_id INTEGER NOT NULL REFERENCES ingestion_files(id),
    ending_byte_offset INTEGER NOT NULL
);
CREATE INDEX idx_request_timestamp ON request_facts(timestamp);
CREATE INDEX idx_request_site_timestamp ON request_facts(site_id, timestamp);
CREATE INDEX idx_request_page_timestamp ON request_facts(page_id, timestamp);
CREATE INDEX idx_request_route_timestamp ON request_facts(route_class, timestamp);
CREATE INDEX idx_request_experiment_treatment_timestamp ON request_facts(experiment_id, treatment_id, timestamp);
CREATE INDEX idx_request_origin_timestamp ON request_facts(traffic_origin, timestamp);

CREATE TABLE request_private (
    request_id TEXT PRIMARY KEY REFERENCES request_facts(request_id) ON DELETE CASCADE,
    encrypted_source_ip TEXT NOT NULL,
    encryption_nonce TEXT NOT NULL,
    encryption_key_epoch TEXT NOT NULL,
    endpoint_fingerprint TEXT NOT NULL,
    previous_bridge_fingerprint TEXT,
    fingerprint_version TEXT NOT NULL,
    key_epoch TEXT NOT NULL,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL
);
CREATE INDEX idx_private_expiry ON request_private(expires_at);

CREATE TABLE ingestion_dead_letters (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    ingestion_file_id INTEGER NOT NULL REFERENCES ingestion_files(id),
    byte_offset INTEGER NOT NULL,
    raw_hash TEXT NOT NULL,
    request_id TEXT,
    error_code TEXT NOT NULL,
    sanitized_error_message TEXT NOT NULL,
    created_at TEXT NOT NULL,
    resolved_at TEXT,
    UNIQUE(ingestion_file_id, byte_offset)
);

CREATE TABLE ingestion_reconciliations (
    ingestion_file_id INTEGER PRIMARY KEY REFERENCES ingestion_files(id),
    generation INTEGER NOT NULL,
    lines_seen INTEGER NOT NULL,
    events_inserted INTEGER NOT NULL,
    duplicates_seen INTEGER NOT NULL,
    dead_lettered INTEGER NOT NULL,
    collisions_seen INTEGER NOT NULL,
    last_checked_at TEXT NOT NULL,
    status TEXT NOT NULL
);

CREATE TABLE providers (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL
);

CREATE TABLE agents (
    id TEXT PRIMARY KEY,
    provider_id TEXT NOT NULL REFERENCES providers(id),
    canonical_name TEXT NOT NULL,
    purpose TEXT NOT NULL,
    user_agent_pattern TEXT NOT NULL,
    status TEXT NOT NULL,
    UNIQUE(provider_id, canonical_name)
);

CREATE TABLE registry_versions (
    id TEXT PRIMARY KEY,
    version TEXT NOT NULL UNIQUE,
    source_set_hash TEXT NOT NULL,
    created_at TEXT NOT NULL,
    activated_at TEXT,
    status TEXT NOT NULL
);

CREATE TABLE provider_registry_sources (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    registry_version_id TEXT NOT NULL REFERENCES registry_versions(id),
    provider_id TEXT NOT NULL REFERENCES providers(id),
    agent_id TEXT REFERENCES agents(id),
    source_url TEXT NOT NULL,
    source_hash TEXT NOT NULL,
    retrieved_at TEXT NOT NULL,
    valid_from TEXT NOT NULL,
    valid_to TEXT,
    http_status INTEGER NOT NULL,
    schema_version TEXT NOT NULL,
    status TEXT NOT NULL
);

CREATE TABLE provider_network_ranges (
    registry_version_id TEXT NOT NULL REFERENCES registry_versions(id),
    provider_id TEXT NOT NULL REFERENCES providers(id),
    agent_id TEXT REFERENCES agents(id),
    cidr TEXT NOT NULL,
    ip_version INTEGER NOT NULL,
    PRIMARY KEY(registry_version_id, cidr, agent_id)
);

CREATE TABLE dns_verification_cache (
    endpoint_fingerprint TEXT NOT NULL,
    provider_id TEXT NOT NULL REFERENCES providers(id),
    agent_id TEXT NOT NULL REFERENCES agents(id),
    verified INTEGER NOT NULL CHECK(verified IN (0,1)),
    verified_hostname TEXT,
    checked_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    PRIMARY KEY(endpoint_fingerprint, provider_id, agent_id)
);
CREATE INDEX idx_dns_cache_expiry ON dns_verification_cache(expires_at);

CREATE TABLE classification_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    request_id TEXT NOT NULL,
    classifier_version TEXT NOT NULL,
    registry_version TEXT NOT NULL,
    claimed_agent TEXT,
    provider_id TEXT REFERENCES providers(id),
    agent_id TEXT REFERENCES agents(id),
    automation_class TEXT NOT NULL,
    verification_method TEXT NOT NULL,
    identity_confidence TEXT NOT NULL,
    endpoint_fingerprint TEXT NOT NULL,
    fingerprint_version TEXT NOT NULL,
    key_epoch TEXT NOT NULL,
    classified_at TEXT NOT NULL,
    UNIQUE(request_id, classifier_version, registry_version)
);
CREATE INDEX idx_classification_snapshot ON classification_events(classifier_version, registry_version, classified_at);

CREATE TABLE experiment_exposure_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    request_id TEXT NOT NULL,
    experiment_id TEXT NOT NULL,
    page_id TEXT,
    treatment_id TEXT NOT NULL,
    exposure_kind TEXT NOT NULL,
    exposed_at TEXT NOT NULL,
    UNIQUE(request_id, experiment_id, exposure_kind)
);

CREATE TABLE safety_action_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    action_key TEXT NOT NULL UNIQUE,
    action TEXT NOT NULL,
    started_at TEXT NOT NULL,
    ended_at TEXT,
    reason TEXT NOT NULL,
    policy_version TEXT NOT NULL,
    affected_routes_json TEXT NOT NULL,
    affected_classes_json TEXT NOT NULL
);

CREATE TABLE aggregation_runs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    aggregation_type TEXT NOT NULL,
    window_id TEXT NOT NULL REFERENCES observation_windows(id),
    window_start TEXT NOT NULL,
    window_end TEXT NOT NULL,
    classifier_version TEXT NOT NULL,
    registry_version TEXT NOT NULL,
    input_watermark TEXT NOT NULL,
    started_at TEXT NOT NULL,
    completed_at TEXT,
    status TEXT NOT NULL,
    version TEXT NOT NULL
);

CREATE TABLE provider_page_observations (
    window_id TEXT NOT NULL REFERENCES observation_windows(id),
    provider_id TEXT NOT NULL REFERENCES providers(id),
    agent_id TEXT NOT NULL REFERENCES agents(id),
    page_id TEXT NOT NULL REFERENCES pages(id),
    treatment_id TEXT NOT NULL,
    first_seen_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    request_count INTEGER NOT NULL,
    content_request_count INTEGER NOT NULL,
    machine_rep_request_count INTEGER NOT NULL,
    distinct_active_days INTEGER NOT NULL,
    machine_rep_seen INTEGER NOT NULL CHECK(machine_rep_seen IN (0,1)),
    gateway_seen INTEGER NOT NULL CHECK(gateway_seen IN (0,1)),
    offer_seen INTEGER NOT NULL CHECK(offer_seen IN (0,1)),
    aggregation_run_id INTEGER NOT NULL REFERENCES aggregation_runs(id),
    PRIMARY KEY(window_id, provider_id, agent_id, page_id, aggregation_run_id)
);

CREATE TABLE site_summary (
    window_id TEXT NOT NULL,
    site_id TEXT NOT NULL,
    provider_agents INTEGER NOT NULL,
    provider_page_observations INTEGER NOT NULL,
    reached_pages INTEGER NOT NULL,
    machine_representation_pairs INTEGER NOT NULL,
    requests INTEGER NOT NULL,
    aggregation_run_id INTEGER NOT NULL,
    PRIMARY KEY(window_id, site_id, aggregation_run_id)
);

CREATE TABLE experiment_summary (
    window_id TEXT NOT NULL,
    site_id TEXT NOT NULL,
    treatment_id TEXT NOT NULL,
    provider_page_observations INTEGER NOT NULL,
    reached_pages INTEGER NOT NULL,
    request_count INTEGER NOT NULL,
    machine_pairs INTEGER NOT NULL,
    aggregation_run_id INTEGER NOT NULL,
    PRIMARY KEY(window_id, site_id, treatment_id, aggregation_run_id)
);

CREATE TABLE config_versions (
    version TEXT PRIMARY KEY,
    config_hash TEXT NOT NULL,
    actor TEXT NOT NULL,
    reason TEXT NOT NULL,
    previous_version TEXT,
    validation_result TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE audit_events (
    id TEXT PRIMARY KEY,
    occurred_at TEXT NOT NULL,
    severity TEXT NOT NULL,
    outcome TEXT NOT NULL,
    action TEXT NOT NULL,
    actor_type TEXT NOT NULL,
    actor_id TEXT NOT NULL,
    target_type TEXT NOT NULL,
    target_id TEXT NOT NULL,
    summary TEXT NOT NULL,
    correlation_id TEXT,
    context_json TEXT NOT NULL,
    estimated_bytes INTEGER NOT NULL
);
CREATE INDEX idx_audit_time ON audit_events(occurred_at);

CREATE TABLE alerts (
    id TEXT PRIMARY KEY,
    severity TEXT NOT NULL,
    code TEXT NOT NULL,
    opened_at TEXT NOT NULL,
    closed_at TEXT,
    message TEXT NOT NULL,
    details_json TEXT NOT NULL
);

CREATE TABLE report_snapshots (
    id TEXT PRIMARY KEY,
    report_type TEXT NOT NULL,
    analysis_version TEXT NOT NULL,
    classifier_version TEXT NOT NULL,
    registry_version TEXT NOT NULL,
    aggregation_version TEXT NOT NULL,
    observation_window_id TEXT NOT NULL REFERENCES observation_windows(id),
    generated_at TEXT NOT NULL,
    payload_json TEXT NOT NULL,
    payload_hash TEXT NOT NULL
);

CREATE TABLE request_fact_archives (
    id TEXT PRIMARY KEY,
    created_at TEXT NOT NULL,
    cutoff_at TEXT NOT NULL,
    path TEXT NOT NULL UNIQUE,
    sha256 TEXT NOT NULL,
    record_count INTEGER NOT NULL,
    first_event_at TEXT,
    last_event_at TEXT,
    status TEXT NOT NULL
);
