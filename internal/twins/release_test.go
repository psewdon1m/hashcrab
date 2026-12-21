package twins

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/corpus"
)

func TestPublishedPairRejectsEditedInventoryAndBindings(t *testing.T) {
	cfg, root, m := fixture(t)
	first := m.Pairs[0]
	var target Route
	for _, r := range m.Routes {
		if r.Page == first.V1ID && r.Class == "content_html" {
			target = r
			break
		}
	}
	file := filepath.Join(root, target.File)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func([]byte) []byte{
		"visible value": func(b []byte) []byte { return bytes.Replace(b, []byte("78.9"), []byte("78.8"), 1) },
		"source":        func(b []byte) []byte { return bytes.Replace(b, []byte("NOAA"), []byte("USGS"), 1) },
		"relative link": func(b []byte) []byte { return bytes.Replace(b, []byte("/methodology/"), []byte("/another-guide/"), 1) },
	} {
		t.Run(name, func(t *testing.T) {
			altered := edit(data)
			if bytes.Equal(altered, data) {
				t.Fatal("fixture did not exercise a change")
			}
			if err = os.WriteFile(file, altered, 0640); err != nil {
				t.Fatal(err)
			}
			if _, err = Verify(cfg, root); err == nil {
				t.Fatal("edited release accepted")
			}
			if err = os.WriteFile(file, data, 0640); err != nil {
				t.Fatal(err)
			}
		})
	}
	for name, edit := range map[string]func(*Manifest){
		"page ID":             func(x *Manifest) { x.Pairs[0].V0ID = "foreign-id" },
		"pair ID":             func(x *Manifest) { x.Pairs[1].PairID = x.Pairs[0].PairID },
		"content hash":        func(x *Manifest) { x.Pairs[0].ArticleHash = "foreign-hash" },
		"duplicate source":    func(x *Manifest) { x.Pairs[1].SourceID = x.Pairs[0].SourceID },
		"calculation version": func(x *Manifest) { x.Calculation = "unknown.v1" },
	} {
		t.Run(name, func(t *testing.T) {
			var altered Manifest
			raw, _ := json.Marshal(m)
			if err := json.Unmarshal(raw, &altered); err != nil {
				t.Fatal(err)
			}
			edit(&altered)
			altered.Hash, err = sign(altered)
			if err != nil {
				t.Fatal(err)
			}
			manifestPath := filepath.Join(root, ManifestFile)
			orig, err := os.ReadFile(manifestPath)
			if err != nil {
				t.Fatal(err)
			}
			updates, _ := json.Marshal(altered)
			if err = os.WriteFile(manifestPath, updates, 0640); err != nil {
				t.Fatal(err)
			}
			if _, err = Verify(cfg, root); err == nil {
				t.Fatal("invalid signed manifest accepted")
			}
			if err = os.WriteFile(manifestPath, orig, 0640); err != nil {
				t.Fatal(err)
			}
		})
	}
	if _, err = Verify(cfg, root); err != nil {
		t.Fatal(err)
	}
	if _, err = Generate(cfg, root); err == nil {
		t.Fatal("attempted activation over intact release")
	}
	final, err := ReadManifest(root)
	if err != nil || final.Hash != m.Hash {
		t.Fatalf("last snapshot changed: %v", err)
	}
}

func TestSEOPageMetadataUsesThePublishedInputs(t *testing.T) {
	cfg, root, manifest := fixture(t)
	articles, _, err := corpus.ReadEditorialInputs(cfg.TwinsSource())
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, p := range manifest.Pages {
		if p.Kind != "article" || p.Variant == "v0" {
			continue
		}
		record := articles[p.SourceID]
		counts[p.SiteID]++
		if p.SiteID == "site-a" || p.SiteID == "site-b" {
			if p.Title == record.Title || p.Description != record.Answer {
				t.Fatalf("missing record-specific metadata for %s", p.ID)
			}
			found := 0
			for _, claim := range record.Claims {
				for _, ref := range claim.Inputs {
					if p.SiteID == "site-a" {
						fields := strings.Split(ref.Locator, ".")
						if len(fields) > 1 && strings.Contains(p.Title, fields[len(fields)-1]) {
							found++
						}
						continue
					}
					fields := strings.Split(ref.Locator, "-")
					if len(fields) < 4 || fields[0] != "claude" {
						continue
					}
					expected := "Claude " + strings.ToUpper(fields[1][:1]) + fields[1][1:] + " " + fields[2] + "." + fields[3]
					if !strings.Contains(p.Title, expected) {
						t.Fatalf("%s omits model %s", p.ID, expected)
					}
					found++
				}
			}
			if found == 0 {
				t.Fatalf("record-specific names missing for %s", p.ID)
			}
		}
		f, err := os.ReadFile(filepath.Join(root, "hosts", p.Host, fileForPath(p.Path)))
		if err != nil {
			t.Fatal(err)
		}
		_, data, ok := bytes.Cut(f, []byte(`<script type="application/ld+json">`))
		if !ok {
			t.Fatal("missing JSON-LD")
		}
		value, _, _ := bytes.Cut(data, []byte("</script>"))
		var graph struct {
			Graph []map[string]any `json:"@graph"`
		}
		if err = json.Unmarshal(value, &graph); err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, entry := range graph.Graph {
			kind, _ := entry["@type"].(string)
			seen[kind] = true
			if kind == "Article" && (entry["identifier"] != p.ID || entry["version"] != record.Revision || entry["url"] != p.URL() || entry["datePublished"] != manifest.Published || entry["inLanguage"] != record.Language) {
				t.Fatalf("JSON-LD mismatch for %s", p.ID)
			}
		}
		for _, kind := range []string{"Article", "BreadcrumbList", "WebPage", "WebSite", "Organization"} {
			if !seen[kind] {
				t.Fatalf("missing %s on %s", kind, p.ID)
			}
		}
	}
	for _, id := range []string{"site-a", "site-b", "site-c"} {
		if counts[id] != 72 {
			t.Fatalf("metadata coverage for %s: %d", id, counts[id])
		}
	}
}
func TestExplicitTwinsHostRolesRejectMisconfigurations(t *testing.T) {
	for kind, edit := range map[string]func(*config.Config){
		"missing":   func(c *config.Config) { c.Sites = c.Sites[:3] },
		"mixed":     func(c *config.Config) { c.Sites[0].PublicHostname = "web.other.test" },
		"unlisted":  func(c *config.Config) { c.Sites[3].AgentHostname = "agent-climate-b.hashcrab.example" },
		"duplicate": func(c *config.Config) { c.Sites[3].ID = c.Sites[2].ID },
	} {
		t.Run(kind, func(t *testing.T) {
			cfg, err := config.Load("../../config/lab.twins.yaml")
			if err != nil {
				t.Fatal(err)
			}
			edit(&cfg)
			if _, err = cfg.HostRoles(); err == nil {
				t.Fatal("invalid roles accepted")
			}
		})
	}
}
func TestExternalInspectionFixtureAndLocalImport(t *testing.T) {
	cfg, root, m := fixture(t)
	st := testDB(t, cfg, root)
	ctx := context.Background()
	var a, b Page
	for _, p := range m.Pages {
		if p.ID == m.Pairs[0].V1ID {
			a = p
		}
		if p.ID == m.Pairs[0].V0ID {
			b = p
		}
	}
	expectedURL := a.URL()
	status := 200
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]string
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req["siteUrl"] != "sc-domain:example.test" {
			t.Error("invalid inspection request")
		}
		if req["inspectionUrl"] != expectedURL {
			t.Error("unexpected inspected URL")
		}
		w.WriteHeader(status)
		if status == 200 {
			_ = json.NewEncoder(w).Encode(map[string]any{"inspectionResult": map[string]any{"indexStatusResult": map[string]any{
				"googleCanonical": expectedURL, "userCanonical": expectedURL, "verdict": "PASS", "lastCrawlTime": "2027-01-15T03:00:00-03:00", "coverageState": "Indexed",
			}}})
		}
	}))
	defer server.Close()
	property := map[string]string{a.Host: "sc-domain:example.test"}
	rows, state, err := InspectURLs(ctx, server.Client(), server.URL, property, []string{a.URL(), a.URL()}, 1)
	if err != nil || state != "quota" || len(rows) != 1 {
		t.Fatalf("unexpected inspection: %v %s %v", rows, state, err)
	}
	if rows[0].LastCrawl.UTC().Hour() != 6 {
		t.Fatal("offset lost")
	}
	for code, want := range map[int]string{403: "permission", 429: "quota", 502: "delayed"} {
		status = code
		_, got, err := InspectURLs(ctx, server.Client(), server.URL, property, []string{a.URL()}, 1)
		if got != want || code != 502 && err != nil {
			t.Fatalf("%d: %s %v", code, got, err)
		}
	}
	empty, err := ExternalStatus(ctx, st.DB, "test")
	if err != nil || empty["google-inspection"].State != "unavailable" {
		t.Fatalf("invalid default state: %v", err)
	}
	w, err := loadWindow(ctx, st.DB, "test")
	if err != nil {
		t.Fatal(err)
	}
	snapshot := ExternalSnapshot{Schema: "twins-external.v1", Source: "google-inspection", State: "available", Scope: "url", From: "2027-01-15", Until: "2027-01-22", Timezone: "America/Los_Angeles", Received: time.Date(2027, 1, 25, 1, 0, 0, 0, time.UTC), Rows: rows}
	first, err := importExternal(ctx, st.DB, w, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	second, err := importExternal(ctx, st.DB, w, snapshot)
	if err != nil || first != second {
		t.Fatal("non-idempotent external import")
	}
	out, err := ExternalStatus(ctx, st.DB, "test")
	if err != nil || len(out["google-inspection"].Rows) != 1 {
		t.Fatalf("missing external result: %v", err)
	}
	yes, no := true, false
	for _, test := range []struct {
		a, b ExternalRow
		want string
	}{
		{ExternalRow{Selected: a.URL()}, ExternalRow{Selected: a.URL()}, "v1_selected"},
		{ExternalRow{Selected: b.URL()}, ExternalRow{Selected: b.URL()}, "v0_selected"},
		{ExternalRow{Selected: a.URL()}, ExternalRow{Selected: b.URL()}, "independent"},
		{ExternalRow{Selected: b.URL()}, ExternalRow{Selected: a.URL()}, "conflict"},
		{ExternalRow{Selected: a.URL()}, ExternalRow{}, "partial"},
		{ExternalRow{Indexed: &no}, ExternalRow{Indexed: &no}, "both_excluded"},
		{ExternalRow{Indexed: &yes, Selected: "https://third.example/a"}, ExternalRow{Selected: "https://third.example/a"}, "third_party"},
	} {
		if got := CanonicalState(test.a, test.b, a.URL(), b.URL()); got != test.want {
			t.Fatalf("want %s got %s", test.want, got)
		}
	}
	report, err := Measure(ctx, st.DB, "test")
	if err != nil || report.Coverage.Union != 0 || report.Quality.Scope != "UNOBSERVED" {
		t.Fatalf("external source altered HTTP results: %v", err)
	}
}
