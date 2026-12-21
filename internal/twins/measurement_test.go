package twins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/classify"
	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/events"
	"github.com/hashcrab/hashcrab/internal/ingest"
	"github.com/hashcrab/hashcrab/internal/privacy"
	"github.com/hashcrab/hashcrab/internal/store"
)

func fixture(t *testing.T) (config.Config, string, Manifest) {
	t.Helper()
	cfg, err := config.Load("../../config/lab.twins.yaml")
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "release")
	m, err := Generate(cfg, root)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, root, m
}
func testDB(t *testing.T, cfg config.Config, root string) *store.Store {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "twins.sqlite"), 2000)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err = st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = ImportWindow(ctx, st.DB, cfg, root, "test"); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err = st.DB.QueryRow("SELECT COUNT(*) FROM twins_pairs").Scan(&n); err != nil || n != 72 {
		t.Fatalf("pair count %d, %v", n, err)
	}
	return st
}

func TestPersistedPairDriftRejectsReplayMeasurementAndFreeze(t *testing.T) {
	cfg, root, _ := fixture(t)
	st := testDB(t, cfg, root)
	ctx := context.Background()
	w, err := loadWindow(ctx, st.DB, "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, modify := range []string{
		"UPDATE twins_pairs SET v0_id='wrong-local-id' WHERE window_id='test' AND pair_id=(SELECT MIN(pair_id) FROM twins_pairs)",
		"DELETE FROM twins_pairs WHERE window_id='test' AND pair_id=(SELECT MIN(pair_id) FROM twins_pairs)",
	} {
		t.Run(modify[:6], func(t *testing.T) {
			tx := testDB(t, cfg, root)
			if _, err := tx.DB.Exec(modify); err != nil {
				t.Fatal(err)
			}
			if err := ImportWindow(ctx, tx.DB, cfg, root, "test"); err == nil {
				t.Fatal("conflicting replay accepted")
			}
			if _, err := Measure(ctx, tx.DB, "test"); err == nil {
				t.Fatal("conflicting pairs measured")
			}
			if _, err := Freeze(ctx, tx.DB, "test", w.End); err == nil {
				t.Fatal("conflicting pairs frozen")
			}
			var n int
			err := tx.DB.QueryRow("SELECT COUNT(*) FROM twins_pairs WHERE v0_id='wrong-local-id'").Scan(&n)
			if err != nil || strings.HasPrefix(modify, "UPDATE") && n != 1 {
				t.Fatal("conflict was changed by rejected replay")
			}
		})
	}
}

func TestPublishedPairsThroughEventIntake(t *testing.T) {
	cfg, root, manifest := fixture(t)
	for i := range cfg.Registry.Providers {
		p := &cfg.Registry.Providers[i]
		if p.ID == "openai" {
			p.Networks = append(p.Networks, config.NetworkConfig{CIDR: "192.0.2.0/28", AgentID: "openai:oai-searchbot"})
		}
		if p.ID == "perplexity" {
			p.Networks = append(p.Networks, config.NetworkConfig{CIDR: "198.51.100.0/28", AgentID: "perplexity:bot"})
		}
		if p.ID == "anthropic" {
			p.Networks = append(p.Networks, config.NetworkConfig{CIDR: "203.0.113.128/28"})
		}
	}
	var cases struct {
		Cases []struct {
			ID        string `json:"id"`
			Cells     [4]int `json:"cells"`
			Providers int    `json:"providers"`
			Valid     bool   `json:"valid"`
			Expected  struct {
				V1, V0, Union int
				Delta         float64 `json:"deltaPp"`
				Ratio         *float64
				Saturated     bool
				Decision      string
			}
		}
	}
	file, err := os.ReadFile("../../docs/stage-04/metric-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(file, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases.Cases) != 14 {
		t.Fatal("missing reference cases")
	}
	for _, tc := range cases.Cases {
		if tc.ID == "example" {
			tc.ID = "provider_dependency"
			cases.Cases = append(cases.Cases, tc)
			break
		}
	}
	pages := map[string]Page{}
	for _, p := range manifest.Pages {
		pages[p.ID] = p
	}
	for _, tc := range cases.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			ctx := context.Background()
			st := testDB(t, cfg, root)
			w, err := loadWindow(ctx, st.DB, "test")
			if err != nil {
				t.Fatal(err)
			}
			protect, err := privacy.New(bytes.Repeat([]byte{13}, 32), bytes.Repeat([]byte{27}, 32), nil, "fixture", "", "fixture")
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			logFile, err := os.Create(filepath.Join(dir, "events.ndjson"))
			if err != nil {
				t.Fatal(err)
			}
			enc := json.NewEncoder(logFile)
			n := 0
			example := func(id string) events.RawEdgeEvent {
				p := pages[id]
				n++
				event := events.RawEdgeEvent{Schema: events.RawSchema, RequestID: fmt.Sprintf("stage04-%d", n), Timestamp: w.Start.Format(time.RFC3339Nano),
					SiteID: p.SiteID, Hostname: p.Host, Method: "GET", HTTPVersion: "HTTP/2.0", Path: p.Path + "?ignored=synthetic",
					PageID: p.ID, RouteClass: "content_html", Representation: "html", Status: 200, ResponseBytes: 900,
					UserAgent: "OAI-SearchBot", SourceIP: "192.0.2.2", TrafficOrigin: "external", OriginReason: "fixture", OriginPolicyVersion: "twins-origin.v1",
					EdgePolicyVersion: PolicyVersion, ContentSnapshotVersion: manifest.Snapshot, ExperimentID: manifest.Experiment}
				return event
			}
			writeEvent := func(e events.RawEdgeEvent) {
				t.Helper()
				if err := enc.Encode(e); err != nil {
					t.Fatal(err)
				}
			}
			firstKnown := events.RawEdgeEvent{}
			record := func(id string) {
				v := example(id)
				secondProvider := tc.Providers == 2 && n%2 == 0
				if tc.ID == "provider_dependency" {
					secondProvider = n <= 2*tc.Cells[0]
				}
				if secondProvider {
					v.UserAgent = "PerplexityBot"
					v.SourceIP = "198.51.100.2"
				}
				if firstKnown.RequestID == "" {
					firstKnown = v
				}
				writeEvent(v)
			}
			start := 0
			for cell, count := range tc.Cells {
				for _, p := range manifest.Pairs[start : start+count] {
					if cell == 0 || cell == 1 {
						record(p.V1ID)
					}
					if cell == 0 || cell == 2 {
						record(p.V0ID)
					}
				}
				start += count
			}
			if firstKnown.RequestID != "" {
				writeEvent(firstKnown)
			}
			rejected := func(change func(*events.RawEdgeEvent)) {
				p := manifest.Pairs[71]
				v := example(p.V1ID)
				change(&v)
				writeEvent(v)
			}
			rejected(func(v *events.RawEdgeEvent) { v.UserAgent = "Unknown"; v.SourceIP = "203.0.113.1" })
			rejected(func(v *events.RawEdgeEvent) { v.SourceIP = "203.0.113.1" })
			rejected(func(v *events.RawEdgeEvent) {
				v.SourceIP = "203.0.113.130"
				v.UserAgent = "Unknown on shared provider network"
			})
			rejected(func(v *events.RawEdgeEvent) {
				v.SourceIP = "203.0.113.130"
				v.UserAgent = "Claude-SearchBot Claude-User"
			})
			rejected(func(v *events.RawEdgeEvent) { v.Timestamp = w.End.Format(time.RFC3339Nano) })
			rejected(func(v *events.RawEdgeEvent) { v.Timestamp = w.Start.Add(-time.Nanosecond).Format(time.RFC3339Nano) })
			rejected(func(v *events.RawEdgeEvent) { v.Method = "HEAD" })
			rejected(func(v *events.RawEdgeEvent) { v.Status = 304 })
			rejected(func(v *events.RawEdgeEvent) { v.Status = 206 })
			rejected(func(v *events.RawEdgeEvent) { v.Status = 404 })
			rejected(func(v *events.RawEdgeEvent) { v.Hostname = pages[manifest.Pairs[71].V0ID].Host })
			rejected(func(v *events.RawEdgeEvent) { v.Path = "/about/" })
			rejected(func(v *events.RawEdgeEvent) { v.ResponseBytes = 0 })
			rejected(func(v *events.RawEdgeEvent) { v.Representation = "json" })
			rejected(func(v *events.RawEdgeEvent) { v.ExperimentID = "other" })
			rejected(func(v *events.RawEdgeEvent) { v.TrafficOrigin = "synthetic" })
			rejected(func(v *events.RawEdgeEvent) { v.TrafficOrigin = "internal" })
			if !tc.Valid {
				v := firstKnown
				v.ResponseBytes++
				writeEvent(v)
			}
			if err = logFile.Close(); err != nil {
				t.Fatal(err)
			}
			i := ingest.Ingestor{DB: st.DB, Protector: protect}
			result, err := i.RunOnce(ctx, logFile.Name())
			if err != nil {
				t.Fatal(err)
			}
			expectedDuplicate := int64(0)
			if firstKnown.RequestID != "" {
				expectedDuplicate = 1
			}
			if result.Duplicates != expectedDuplicate || !tc.Valid && result.Collisions != 1 {
				t.Fatalf("unexpected ingestion counts: %+v", result)
			}
			c, err := classify.New(st.DB, protect, cfg.Registry)
			if err != nil {
				t.Fatal(err)
			}
			c.Resolver = nil
			if _, err = c.RunPending(ctx, 10000); err != nil {
				t.Fatal(err)
			}
			m, err := Measure(ctx, st.DB, "test")
			if err != nil {
				t.Fatal(err)
			}
			x, want := m.Coverage, tc.Expected
			if tc.ID == "provider_dependency" {
				if !m.ProviderDependent || len(m.Providers) != 2 || m.Providers[0].Provider != "openai" || m.Providers[0].Without.Delta != 0 ||
					m.Providers[1].Provider != "perplexity" || m.Providers[1].Without.Delta != m.Coverage.Delta {
					t.Fatalf("unexpected leave-one-provider coverage: %+v", m.Providers)
				}
			}
			a := x.Cells
			if [4]int{a.Both, a.V1, a.V0, a.Neither} != tc.Cells || x.Providers != tc.Providers || x.V1 != want.V1 || x.V0 != want.V0 || x.Union != want.Union || math.Abs(x.Delta-want.Delta) > 0.005 || x.Saturated != want.Saturated || x.Decision != want.Decision {
				t.Fatalf("unexpected coverage: %+v; expected %+v", x, want)
			}
			if (x.Ratio == nil) != (want.Ratio == nil) || x.Ratio != nil && math.Abs(*x.Ratio-*want.Ratio) > 0.00005 {
				t.Fatalf("ratio mismatch %+v", x)
			}
			var csv bytes.Buffer
			if err = m.CSV(&csv); err != nil {
				t.Fatal(err)
			}
			if bytes.Count(csv.Bytes(), []byte("\n")) != 73 {
				t.Fatal("CSV missing pair data")
			}
			checkRenderedSurfaces(t, st, cfg, m, csv.Bytes())
			if tc.ID == "example" {
				if _, err = Freeze(ctx, st.DB, "test", w.End); err == nil {
					t.Fatal("locally planned window was finalized")
				}
				a := Admission{Manifest: manifest.Hash, Hosts: manifest.Hosts, Mode: "local", CheckedAt: w.Start.Add(-time.Minute), TLS: true, Intake: true, Isolation: true, Barrier: true}
				admission, err := Admit(ctx, st.DB, "test", a, a.CheckedAt)
				if err != nil {
					t.Fatal(err)
				}
				if err = OpenWindow(ctx, st.DB, "test", admission, true, w.Start.Add(-time.Second)); err == nil {
					t.Fatal("window opened before T0")
				}
				if err = OpenWindow(ctx, st.DB, "test", admission, false, w.Start); err == nil {
					t.Fatal("fixture opened with the production clock")
				}
				if err = OpenWindow(ctx, st.DB, "test", admission, true, w.Start); err != nil {
					t.Fatal(err)
				}
				if _, err = Freeze(ctx, st.DB, "test", w.End.Add(-time.Nanosecond)); err == nil {
					t.Fatal("window closed before the exclusive end")
				}
				closed, err := Freeze(ctx, st.DB, "test", w.End)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = st.DB.ExecContext(ctx, "DELETE FROM classification_events WHERE request_id=?", firstKnown.RequestID); err != nil {
					t.Fatal(err)
				}
				frozen, err := Measure(ctx, st.DB, "test")
				if err != nil || frozen.Preliminary || frozen.Coverage.Cells != x.Cells {
					t.Fatalf("frozen report changed: %v", err)
				}
				if repeat, err := Freeze(ctx, st.DB, "test", w.End.Add(time.Hour)); err != nil || repeat != closed {
					t.Fatalf("freeze was not idempotent: %v", err)
				}
			}
		})
	}
	for _, cells := range []Cells{{Neither: 71}, {Neither: 73}, {V1: -1, Neither: 73}} {
		if _, err := Calculate(cells, 2, true); err == nil {
			t.Fatalf("unexpected valid cells %+v", cells)
		}
	}
}

func TestDryRunIndexQueueUsesOnlyPublishedV1(t *testing.T) {
	cfg, root, m := fixture(t)
	st := testDB(t, cfg, root)
	ctx := context.Background()
	host := ""
	allow := map[string]bool{}
	for _, p := range m.Pages {
		if p.Variant == "v1" {
			allow[p.URL()] = true
			host = p.Host
		}
	}
	calls := 0
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var packet struct {
			Host, Key, KeyLocation string
			URLList                []string
		}
		if err := json.NewDecoder(r.Body).Decode(&packet); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		seen := map[string]bool{}
		if packet.Host != host || packet.KeyLocation != "https://"+host+"/"+packet.Key+".txt" || len(packet.URLList) != 81 {
			t.Error("incorrect start packet")
		}
		for _, u := range packet.URLList {
			if !allow[u] || seen[u] {
				t.Error("unexpected queued URL")
			}
			seen[u] = true
		}
		w.WriteHeader(200)
	}))
	defer sink.Close()
	now := time.Now().UTC()
	for _, mode := range []string{"off", "dry-run", "dry-run"} {
		if _, err := IndexNow(ctx, st.DB, "test", mode, sink.URL, "local-test-key", true, now); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("unexpected index requests %d", calls)
	}
	for code, want := range map[int]string{200: "accepted", 202: "awaiting_key", 400: "rejected", 403: "rejected", 422: "rejected", 429: "retry", 500: "retry", 0: "retry"} {
		state, retry := indexTransition(1, code, "600", now)
		if state != want || code == 429 && retry.Sub(now) < 10*time.Minute {
			t.Fatalf("status %d: %s", code, state)
		}
	}
	if state, _ := indexTransition(5, 500, "", now); state != "exhausted" {
		t.Fatal(state)
	}
	if _, err := IndexNow(ctx, st.DB, "test", "dry-run", "http://outside.test/index", "local-test-key", true, now); err == nil {
		t.Fatal("external receiver accepted")
	}
}
