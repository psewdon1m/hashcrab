package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/events"
	"github.com/hashcrab/hashcrab/internal/privacy"
	"github.com/hashcrab/hashcrab/internal/store"
)

func testEvent(id string) events.RawEdgeEvent {
	return events.RawEdgeEvent{
		Schema: events.RawSchema, RequestID: id, Timestamp: "2026-08-19T12:00:00Z",
		SiteID: "site-a", Hostname: "web.hashcrab.example", Method: "GET", HTTPVersion: "HTTP/2.0",
		Path: "/articles/page-1/", RouteClass: "content_html", Representation: "html",
		Status: 200, ResponseBytes: 100, LatencyMS: 3, UserAgent: "ExampleSearchBot/1.0",
		SourceIP: "192.0.2.10", TrafficOrigin: "external", OriginReason: "public-edge",
		OriginPolicyVersion: "origin.v1", PageID: "page-1", ExperimentID: "exp",
		TreatmentID: "machine", EdgePolicyVersion: "edge.v1", ContentSnapshotVersion: "snapshot.v1",
	}
}

func testIngestor(t *testing.T) (*store.Store, *Ingestor) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "test.db"), 100)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	p, err := privacy.New(bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32), nil, "epoch-1", "", "fp.v1")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 19, 12, 5, 0, 0, time.UTC)
	return s, &Ingestor{DB: s.DB, Protector: p, MaxEventBytes: 64 * 1024, PrivateDays: 30, Now: func() time.Time { return now }}
}

func line(t *testing.T, e events.RawEdgeEvent) []byte {
	t.Helper()
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestIngestDuplicateCollisionDeadLetterAndPartial(t *testing.T) {
	s, ing := testIngestor(t)
	defer s.Close()
	path := filepath.Join(t.TempDir(), "edge.jsonl")
	first := line(t, testEvent("req-1"))
	collisionEvent := testEvent("req-1")
	collisionEvent.Status = 204
	partial := line(t, testEvent("req-2"))
	payload := append([]byte{}, first...)
	payload = append(payload, '\n')
	payload = append(payload, first...)
	payload = append(payload, '\n')
	payload = append(payload, line(t, collisionEvent)...)
	payload = append(payload, '\n')
	payload = append(payload, []byte("{not-json}\n")...)
	payload = append(payload, partial...)
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := ing.RunOnce(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if result.Inserted != 1 || result.Duplicates != 1 || result.DeadLetters != 2 || result.Collisions != 1 || !result.PartialLine {
		t.Fatalf("unexpected result: %+v", result)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	file.Write([]byte{'\n'})
	file.Close()
	result, err = ing.RunOnce(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if result.Inserted != 1 || result.PartialLine {
		t.Fatalf("partial completion failed: %+v", result)
	}
	var facts, privateRows, exposures, offers, dead, collisions int
	s.DB.QueryRow("SELECT COUNT(*) FROM request_facts").Scan(&facts)
	s.DB.QueryRow("SELECT COUNT(*) FROM request_private").Scan(&privateRows)
	s.DB.QueryRow("SELECT COUNT(*) FROM experiment_exposure_events WHERE exposure_kind='content_response'").Scan(&exposures)
	s.DB.QueryRow("SELECT COUNT(*) FROM experiment_exposure_events WHERE exposure_kind='machine_rep_link'").Scan(&offers)
	s.DB.QueryRow("SELECT COUNT(*) FROM ingestion_dead_letters").Scan(&dead)
	s.DB.QueryRow("SELECT COUNT(*) FROM alerts WHERE code='REQUEST_ID_COLLISION'").Scan(&collisions)
	if facts != 2 || privateRows != 2 || exposures != 2 || offers != 2 || dead != 2 || collisions != 1 {
		t.Fatalf("facts=%d private=%d exposures=%d offers=%d dead=%d alerts=%d", facts, privateRows, exposures, offers, dead, collisions)
	}
	var ciphertext string
	s.DB.QueryRow("SELECT encrypted_source_ip FROM request_private WHERE request_id='req-1'").Scan(&ciphertext)
	if ciphertext == "" || ciphertext == net.ParseIP("192.0.2.10").String() {
		t.Fatal("private IP was not encrypted")
	}
	var status string
	s.DB.QueryRow("SELECT status FROM ingestion_reconciliations LIMIT 1").Scan(&status)
	if status != "OK" {
		t.Fatalf("reconciliation=%s", status)
	}
}

func TestCopytruncateCreatesGeneration(t *testing.T) {
	s, ing := testIngestor(t)
	defer s.Close()
	path := filepath.Join(t.TempDir(), "edge.jsonl")
	if err := os.WriteFile(path, append(line(t, testEvent("req-a")), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := ing.RunOnce(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(line(t, testEvent("r")), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := ing.RunOnce(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if b.Generation != a.Generation+1 {
		t.Fatalf("generation did not advance: %d -> %d", a.Generation, b.Generation)
	}
}
