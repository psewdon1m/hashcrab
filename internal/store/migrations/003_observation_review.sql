ALTER TABLE observation_windows ADD COLUMN active_run_id INTEGER REFERENCES aggregation_runs(id);

UPDATE observation_windows AS w
SET active_run_id = (
    SELECT MAX(r.id) FROM aggregation_runs r
    JOIN observation_results o ON o.run_id = r.id
    WHERE r.window_id = w.id AND r.status = 'COMPLETED' AND r.version = w.aggregation_version
      AND r.registry_version = w.registry_version AND r.classifier_version = w.classifier_version
);

ALTER TABLE ingestion_reconciliations ADD COLUMN observed_source TEXT;

CREATE TABLE ingestion_coverage (
    ingestion_file_id INTEGER NOT NULL REFERENCES ingestion_files(id),
    source_path TEXT NOT NULL,
    starts_at TEXT NOT NULL,
    ends_at TEXT NOT NULL,
    CHECK (starts_at <= ends_at),
    PRIMARY KEY (ingestion_file_id, source_path, starts_at)
);
CREATE INDEX idx_ingestion_coverage_source ON ingestion_coverage(source_path, ends_at, starts_at);
