CREATE TABLE twins_probes (
    window_id TEXT NOT NULL REFERENCES twins_windows(id),
    side TEXT NOT NULL CHECK(side IN ('host','external')),
    checked_at TEXT NOT NULL,
    state TEXT NOT NULL CHECK(state IN ('ok','failed','unknown')),
    reason TEXT NOT NULL,
    consecutive INTEGER NOT NULL,
    PRIMARY KEY(window_id, side)
);
CREATE TABLE twins_gaps (
    window_id TEXT NOT NULL REFERENCES twins_windows(id),
    side TEXT NOT NULL,
    started_at TEXT NOT NULL,
    detected_at TEXT NOT NULL,
    ended_at TEXT,
    reason TEXT NOT NULL,
    PRIMARY KEY(window_id, side, started_at)
);
CREATE UNIQUE INDEX twins_gap_open ON twins_gaps(window_id, side) WHERE ended_at IS NULL;
CREATE TABLE classifier_runs (
    id INTEGER PRIMARY KEY CHECK(id=1),
    started_at TEXT NOT NULL,
    finished_at TEXT,
    state TEXT NOT NULL CHECK(state IN ('running','failed','success')),
    processed INTEGER NOT NULL
);

CREATE TABLE twins_routes (
    experiment TEXT NOT NULL,
    snapshot TEXT NOT NULL,
    site TEXT NOT NULL,
    host TEXT NOT NULL,
    path TEXT NOT NULL,
    class TEXT NOT NULL,
    representation TEXT NOT NULL,
    page TEXT NOT NULL,
    kind TEXT NOT NULL,
    PRIMARY KEY(experiment,snapshot,site,host,path,class,representation)
);
INSERT INTO twins_routes
WITH pages AS MATERIALIZED (
 SELECT w.id, p.value->>'pageId' page, p.value->>'siteId' site, p.value->>'kind' kind
 FROM twins_windows w, json_each(w.manifest_json,'$.pages') p
)
SELECT DISTINCT w.experiment,w.snapshot,r.value->>'siteId',r.value->>'host',r.value->>'path',
       r.value->>'routeClass',r.value->>'representation',r.value->>'pageId',p.kind
FROM twins_windows w, json_each(w.manifest_json,'$.routes') r JOIN pages p ON p.id=w.id AND r.value->>'pageId'=p.page AND r.value->>'siteId'=p.site;

CREATE TABLE twins_confirmed_key_checks (
    request_id TEXT PRIMARY KEY REFERENCES request_facts(request_id),
    window_id TEXT NOT NULL REFERENCES twins_windows(id),
    confirmed_at TEXT NOT NULL
);
