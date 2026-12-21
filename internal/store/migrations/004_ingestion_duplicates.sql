-- The physical counters predate this ledger. Missing historical attribution
-- remains unknown because those counters do not identify individual requests.
CREATE TABLE ingestion_duplicates (
    ingestion_file_id INTEGER NOT NULL REFERENCES ingestion_files(id),
    ending_byte_offset INTEGER NOT NULL CHECK (ending_byte_offset > 0),
    timestamp_utc TEXT NOT NULL,
    site_id TEXT NOT NULL,
    hostname TEXT NOT NULL,
    experiment_id TEXT,
    content_snapshot_version TEXT NOT NULL,
    PRIMARY KEY (ingestion_file_id, ending_byte_offset)
) WITHOUT ROWID;

CREATE INDEX idx_ingestion_duplicate_time ON ingestion_duplicates(timestamp_utc);
