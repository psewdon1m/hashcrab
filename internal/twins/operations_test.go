package twins

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/hashcrab/hashcrab/internal/events"
	"github.com/hashcrab/hashcrab/internal/ingest"
	"github.com/hashcrab/hashcrab/internal/privacy"
)

func TestRejectedPublicEventIsVisibleWithoutItsMarker(t *testing.T) {
	cfg, root, m := fixture(t)
	st := testDB(t, cfg, root)
	ctx := context.Background()
	var p Page
	for _, page := range m.Pages {
		if page.ID == m.Pairs[0].V1ID {
			p = page
			break
		}
	}
	good := events.RawEdgeEvent{Schema: events.RawSchema, RequestID: "approved-synthetic-row", Timestamp: m.Published, SiteID: p.SiteID, Hostname: p.Host, Method: "GET", HTTPVersion: "HTTP/1.1",
		Path: p.Path, RouteClass: "content_html", Representation: "html", Status: 200, ResponseBytes: 10, UserAgent: "local fixture", SourceIP: "127.0.0.1",
		TrafficOrigin: "internal", OriginReason: "loopback", OriginPolicyVersion: "fixture", PageID: p.ID, ExperimentID: m.Experiment, EdgePolicyVersion: m.Policy, ContentSnapshotVersion: m.Snapshot}
	bad := good
	const marker = "private-routing-marker-local-2736"
	bad.RequestID, bad.RouteClass = marker, marker
	file, err := os.Create(filepath.Join(t.TempDir(), "edge.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(file)
	for _, row := range []events.RawEdgeEvent{good, bad} {
		if err = enc.Encode(row); err != nil {
			t.Fatal(err)
		}
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	protect, err := privacy.New(bytes.Repeat([]byte{2}, 32), bytes.Repeat([]byte{3}, 32), nil, "fixture", "", "probe")
	if err != nil {
		t.Fatal(err)
	}
	tail := ingest.Ingestor{DB: st.DB, Protector: protect}
	result, err := tail.RunOnce(ctx, file.Name())
	if err != nil || result.Inserted != 1 || result.DeadLetters != 1 {
		t.Fatalf("public error was dropped or accepted: %+v %v", result, err)
	}
	var requestID, message string
	if err = st.DB.QueryRow(`SELECT COALESCE(request_id,''),sanitized_error_message FROM ingestion_dead_letters`).Scan(&requestID, &message); err != nil || requestID != "" || message != "INVALID_ROUTE_CLASS" {
		t.Fatalf("unexpected diagnostics for rejected event: id=%t code=%q %v", requestID != "", message, err)
	}
	report, err := Measure(ctx, st.DB, "test")
	if err != nil || report.Quality.Scope != "DEGRADED" || report.Coverage.Decision != "INVALID" {
		t.Fatalf("real input loss was ignored: %+v %v", report.Quality, err)
	}
}
