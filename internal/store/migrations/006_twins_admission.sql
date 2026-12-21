ALTER TABLE twins_windows ADD COLUMN admission_mode TEXT CHECK(admission_mode IN ('local','live'));
ALTER TABLE twins_windows ADD COLUMN admission_sha256 TEXT;
ALTER TABLE twins_windows ADD COLUMN admitted_at TEXT;
ALTER TABLE twins_windows ADD COLUMN opened_at TEXT;
CREATE TABLE twins_window_incidents (
    window_id TEXT PRIMARY KEY REFERENCES twins_windows(id),
    reason TEXT NOT NULL CHECK(reason IN ('release-drift','asymmetric-opening','intake-loss','measurement-outage','operator-stop')),
    occurred_at TEXT NOT NULL
) WITHOUT ROWID;

