package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/hashcrab/hashcrab/internal/classify"
	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/events"
	"github.com/hashcrab/hashcrab/internal/ingest"
	"github.com/hashcrab/hashcrab/internal/privacy"
	"github.com/hashcrab/hashcrab/internal/store"
	"github.com/hashcrab/hashcrab/internal/twins"
)

type EdgeIntake struct {
	Public            int     `json:"public"`
	Accepted          int64   `json:"accepted"`
	Classified        int     `json:"classified"`
	Rejected          int64   `json:"rejected"`
	Public404         int     `json:"public404"`
	Control200        int     `json:"control200"`
	RejectedHost      int     `json:"rejectedHost"`
	Scope             string  `json:"scope"`
	Decision          string  `json:"decision"`
	Delta             float64 `json:"deltaPp"`
	ObserverRecovered bool    `json:"observerRecovered"`
}

func checkEdgeIntake(cfg config.Config, release, work, logfile, opsfile string, m twins.Manifest) (EdgeIntake, error) {
	out := EdgeIntake{}
	ops, err := os.ReadFile(opsfile)
	if err != nil {
		return out, err
	}
	for _, line := range bytes.Split(bytes.TrimSpace(ops), []byte("\n")) {
		var entry struct {
			Schema, Role, Operation string
			Status                  int
			Timestamp               string
		}
		d := json.NewDecoder(bytes.NewReader(line))
		d.DisallowUnknownFields()
		if err = d.Decode(&entry); err != nil || entry.Schema != "twins-edge-operations.v1" {
			return out, errors.New("invalid operations log contract")
		}
		if entry.Role == "control" && entry.Operation == "control" && entry.Status == 200 {
			out.Control200++
		}
		if entry.Operation == "host-mismatch" && entry.Status == 421 {
			out.RejectedHost++
		}
	}
	if out.Control200 < 1 || out.RejectedHost < 1 {
		return out, errors.New("control and misdirected cases missing from isolated operations log")
	}
	original, err := os.Open(logfile)
	if err != nil {
		return out, err
	}
	defer original.Close()
	staged := filepath.Join(work, "synthetic-window.ndjson")
	input, err := os.Create(staged)
	if err != nil {
		return out, err
	}
	defer input.Close()
	enc := json.NewEncoder(input)
	lines := bufio.NewScanner(original)
	lines.Buffer(make([]byte, 4096), cfg.Limits.MaxEventBytes)
	public := map[string]string{}
	for _, r := range m.Hosts {
		if r.Role != "control" {
			public[r.Host] = r.SiteID
		}
	}
	for lines.Scan() {
		parsed, e := events.ParseRaw(lines.Bytes(), cfg.Limits.MaxEventBytes)
		if e != nil {
			return out, e
		}
		item := parsed.Event
		if site, ok := public[item.Hostname]; !ok || site != item.SiteID || item.Status == 421 || item.RouteClass == "admin" {
			return out, errors.New("an operations event entered the observation stream")
		}
		if item.Status == 404 {
			out.Public404++
		}
		item.Timestamp = m.Published
		if err = enc.Encode(item); err != nil {
			return out, err
		}
		out.Public++
	}
	if err = errors.Join(lines.Err(), input.Close()); err != nil {
		return out, err
	}
	if out.Public404 == 0 {
		return out, errors.New("public 404 missing from observation stream")
	}
	ctx := context.Background()
	payload, err := os.ReadFile(staged)
	if err != nil {
		return out, err
	}
	middle := len(payload) / 2
	boundary := bytes.IndexByte(payload[middle:], '\n')
	if boundary < 0 {
		return out, errors.New("could not bisect the captured source")
	}
	middle += boundary + 1
	replay := filepath.Join(work, "replay-window.ndjson")
	if err = os.WriteFile(replay, payload[:middle], 0600); err != nil {
		return out, err
	}
	database := filepath.Join(work, "edge-probe.sqlite")
	db, err := store.Open(database, 5000)
	if err != nil {
		return out, err
	}
	defer func() { db.Close() }()
	if err = db.Migrate(ctx); err != nil {
		return out, err
	}
	if err = twins.ImportWindow(ctx, db.DB, cfg, release, "edge-https-fixture"); err != nil {
		return out, err
	}
	protection, err := privacy.New(bytes.Repeat([]byte{31}, 32), bytes.Repeat([]byte{73}, 32), nil, "fixture", "", "edge-fixture")
	if err != nil {
		return out, err
	}
	clock := func() time.Time { t, _ := time.Parse(time.RFC3339, m.Published); return t }
	receiver := ingest.Ingestor{DB: db.DB, Protector: protection, MaxEventBytes: cfg.Limits.MaxEventBytes, Now: clock}
	first, err := receiver.RunOnce(ctx, replay)
	if err != nil {
		return out, err
	}
	if err = db.Close(); err != nil {
		return out, err
	}
	appendAfter, err := os.OpenFile(replay, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return out, err
	}
	_, err = appendAfter.Write(payload[middle:])
	if err = errors.Join(err, appendAfter.Close()); err != nil {
		return out, err
	}
	reopened, err := store.Open(database, 5000)
	if err != nil {
		return out, err
	}
	db = reopened
	restarted := ingest.Ingestor{DB: db.DB, Protector: protection, MaxEventBytes: cfg.Limits.MaxEventBytes, Now: clock}
	observed, err := restarted.RunOnce(ctx, replay)
	if err != nil {
		return out, err
	}
	out.Accepted, out.Rejected = first.Inserted+observed.Inserted, first.DeadLetters+observed.DeadLetters
	out.ObserverRecovered = first.FileID == observed.FileID && first.Generation == observed.Generation && first.Inserted > 0 && observed.Inserted > 0
	sorter, err := classify.New(db.DB, protection, cfg.Registry)
	if err != nil {
		return out, err
	}
	sorter.Resolver = nil
	sorter.Now = clock
	out.Classified, err = sorter.RunPending(ctx, out.Public+1)
	if err != nil {
		return out, err
	}
	report, err := twins.Measure(ctx, db.DB, "edge-https-fixture")
	if err != nil {
		return out, err
	}
	out.Scope, out.Decision, out.Delta = report.Quality.Scope, report.Coverage.Decision, report.Coverage.Delta
	if out.Accepted != int64(out.Public) || out.Rejected != 0 || out.Classified != out.Public || !out.ObserverRecovered || out.Scope != "OBSERVED" || out.Decision != "INSUFFICIENT_DATA" || report.Coverage.Union != 0 {
		return out, errors.New("captured HTTPS events changed the synthetic window unexpectedly")
	}
	return out, nil
}
