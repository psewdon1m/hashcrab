package corpus

import (
	"encoding/json"
	"html"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hashcrab/hashcrab/internal/config"
)

func editorialFixture(t *testing.T) ([]EditorialArticle, map[string]EditorialSource) {
	t.Helper()
	dir := filepath.Join("..", "..", "content", "fixture", "six")
	var records []EditorialArticle
	var loaded []EditorialSource
	if err := readStrictJSON(filepath.Join(dir, "records.json"), &records); err != nil {
		t.Fatal(err)
	}
	if err := readStrictJSON(filepath.Join(dir, "sources.json"), &loaded); err != nil {
		t.Fatal(err)
	}
	sources := map[string]EditorialSource{}
	for _, src := range loaded {
		sources[src.ID] = src
	}
	return records, sources
}

func hasIssue(issues []QualityIssue, code string) bool {
	return slices.ContainsFunc(issues, func(i QualityIssue) bool { return i.Code == code })
}

func TestArticleRejectsQualityRegressions(t *testing.T) {
	records, sources := editorialFixture(t)
	article := records[0]
	if issues := verifyArticle(article, sources); len(issues) != 0 {
		t.Fatalf("positive fixture: %+v", issues)
	}
	t.Run("missing source", func(t *testing.T) {
		if issues := verifyArticle(article, map[string]EditorialSource{}); !hasIssue(issues, "missing-source") {
			t.Fatal(issues)
		}
	})
	t.Run("wrong locator", func(t *testing.T) {
		changed := article
		changed.Claims = slices.Clone(article.Claims)
		changed.Claims[0].Inputs = []SourceRef{{"fixture-latency", "missing"}}
		if issues := verifyArticle(changed, sources); !hasIssue(issues, "bad-locator") {
			t.Fatal(issues)
		}
	})
	t.Run("stale review", func(t *testing.T) {
		changed := article
		changed.Answer = "Revised answer from unreviewed data."
		if issues := verifyArticle(changed, sources); !hasIssue(issues, "stale-review") {
			t.Fatal(issues)
		}
	})
	t.Run("author assigns treatment", func(t *testing.T) {
		fields := map[string]any{}
		if err := json.Unmarshal(stableJSON(article), &fields); err != nil {
			t.Fatal(err)
		}
		fields["treatmentId"] = "gateway"
		file := filepath.Join(t.TempDir(), "records.json")
		if err := os.WriteFile(file, stableJSON([]any{fields}), 0o600); err != nil {
			t.Fatal(err)
		}
		var destination []EditorialArticle
		err := readStrictJSON(file, &destination)
		if err == nil || !strings.Contains(err.Error(), "treatmentId") {
			t.Fatalf("unexpected result %v", err)
		}
	})
	t.Run("figure substitution", func(t *testing.T) {
		a := article
		b := article
		b.ID = "site-a-other"
		b.Answer = strings.ReplaceAll(article.Answer, "25", "48")
		got := inspectSimilarity([]EditorialArticle{a, b}, nil, sources)
		if len(got.Flagged) != 1 || got.Flagged[0].Exact || got.Flagged[0].Masked != 1 {
			t.Fatalf("unexpected result %+v", got)
		}
	})
	t.Run("copy with different title", func(t *testing.T) {
		copy := article
		copy.ID = "site-a-other"
		copy.Title = "A title that conceals the duplicate"
		got := inspectSimilarity([]EditorialArticle{article, copy}, nil, sources)
		if len(got.Flagged) != 1 || !got.Flagged[0].Exact {
			t.Fatalf("unexpected result %+v", got)
		}
	})
	t.Run("old fixture field notes", func(t *testing.T) {
		var fixture []EditorialArticle
		for _, tier := range []string{"low", "medium", "high"} {
			a := article
			a.ID = "site-a-field-" + tier
			a.Title = "Field note " + tier + " complexity"
			a.Answer = "This note defines a bounded concept and records the conditions under which it is useful."
			fixture = append(fixture, a)
		}
		got := inspectSimilarity(fixture, nil, sources)
		if len(got.Flagged) != 3 || !got.Flagged[0].Exact {
			t.Fatalf("unexpected result %+v", got)
		}
	})
}

func TestFixtureSixRendersOneRecordAcrossPackages(t *testing.T) {
	records, sources := editorialFixture(t)
	ids := []string{}
	for _, record := range records {
		ids = append(ids, record.ID)
	}
	assignments, err := Assign("test-seed", "fixture/six", ids)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	site := testConfig(t).Sites[0]
	for _, a := range assignments {
		counts[a.TreatmentID]++
		p := slices.IndexFunc(records, func(rec EditorialArticle) bool { return rec.ID == a.PageID })
		record := records[p]
		page := Page{ID: record.ID, Title: record.Title, CanonicalURL: "https://web.hashcrab.example" + record.Path,
			PageType: "article", TreatmentID: a.TreatmentID, PublishedAt: "2027-01-15T00:00:00Z"}
		body := renderEditorialArticle(site, page, record, sources)
		page.TreatmentID = "base"
		if body != renderEditorialArticle(site, page, record, sources) {
			t.Fatal("canonical content changed with package")
		}
		formats := renderEditorialFormats(page, record, sources)
		for kind, rendered := range formats {
			if !strings.Contains(string(rendered), record.Answer) {
				t.Errorf("%s lacks %s", kind, record.Answer)
			}
		}
	}
	if counts["base"] != 2 || counts["machine"] != 2 || counts["gateway"] != 2 {
		t.Fatal(counts)
	}
}

func TestEditorialPilotRenderBeforeAssignment(t *testing.T) {
	file := filepath.Join("..", "..", "docs", "stage-03", "pilot-records.json")
	if _, err := os.Stat(file); os.IsNotExist(err) {
		t.Skip("fixture-only checkout")
	}
	cfg, err := config.Load(filepath.Join("..", "..", "config", "lab.editorial.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	input, err := loadEditorial(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var pilot []EditorialArticle
	if err := readStrictJSON(file, &pilot); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	hubs := map[string]bool{}
	for _, a := range pilot {
		if a.Review.ContentHash != input.Articles[a.ID].Review.ContentHash {
			t.Fatalf("pilot %s differs from accepted revision", a.ID)
		}
		site, known := findSite(cfg, a.SiteID)
		if !known {
			t.Fatal(a.SiteID)
		}
		counts[a.SiteID]++
		hubs[a.SiteID+"/"+a.HubID] = true
		page := Page{ID: a.ID, PageType: "article", CanonicalURL: "https://" + site.PublicHostname + a.Path,
			PublishedAt: cfg.Experiment.PlannedPublishedAt}
		body := renderEditorialArticle(site, page, a, input.Sources)
		if !strings.Contains(string(body), html.EscapeString(a.Answer)) {
			t.Fatalf("HTML differs for %s", a.ID)
		}
		formats := renderEditorialFormats(page, a, input.Sources)
		for kind, body := range formats {
			if kind == "markdown" && !strings.Contains(string(body), a.Answer) {
				t.Fatalf("Markdown differs for %s", a.ID)
			}
			if kind != "markdown" {
				var parsed any
				if !json.Valid(body) || json.Unmarshal(body, &parsed) != nil ||
					!strings.Contains(string(stableJSON(parsed)), a.Answer) {
					t.Fatalf("%s differs for %s", kind, a.ID)
				}
			}
		}
	}
	if len(hubs) != 12 || len(pilot) != 18 || counts["site-a"] != 6 || counts["site-b"] != 6 || counts["site-c"] != 6 {
		t.Fatalf("pilot counts: %+v in %d sections", counts, len(hubs))
	}
}

func TestReleaseRejectsSpecificTampering(t *testing.T) {
	cfg := testConfig(t)
	root := filepath.Join(t.TempDir(), "release")
	m, err := Generate(cfg, root)
	if err != nil {
		t.Fatal(err)
	}
	base := m.Pages[slices.IndexFunc(m.Pages, func(p Page) bool { return p.TreatmentID == "base" })]
	machine := m.Pages[slices.IndexFunc(m.Pages, func(p Page) bool { return p.TreatmentID == "machine" })]
	baseSite, _ := manifestSite(m, base.SiteID)
	machineSite, _ := manifestSite(m, machine.SiteID)
	paths := machinePaths(machine.ID)
	for _, tc := range []struct{ name, path, data, expect string }{
		{"markdown", "hosts/" + machineSite.PublicHostname + "/" + paths["markdown"], "# edited", "artifact markdown failed"},
		{"json", "hosts/" + machineSite.PublicHostname + "/" + paths["json"], "{\"number\":1}", "artifact json failed"},
		{"evidence", "hosts/" + machineSite.PublicHostname + "/" + paths["evidence"], "{\"anchor\":\"absent\"}", "artifact evidence failed"},
		{"base extra", "hosts/" + baseSite.PublicHostname + "/" + machinePaths(base.ID)["markdown"], "extra", "base page"},
		{"gateway list", "hosts/" + machineSite.AgentHostname + "/.well-known/c4c.json", "{\"mode\": \"OFF\", \"eligiblePages\": []}", "invalid Gateway manifest"},
		{"snapshot", "content-snapshot.json", "{\"manifestHash\":\"bogus\"}", "content snapshot does not match"},
		{"broken link", "hosts/" + machineSite.PublicHostname + "/" + fileForCanonical(machine.CanonicalPath), "<a href=\"/broken/\">Bad link</a>", "canonical content hash mismatch"},
		{"extra public file", "hosts/" + machineSite.PublicHostname + "/extra.html", "unexpected", "unexpected release file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(root, filepath.FromSlash(tc.path))
			old, readErr := os.ReadFile(p)
			if err = os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(p, []byte(tc.data), 0o640); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if readErr == nil {
					_ = os.WriteFile(p, old, 0o640)
				} else {
					_ = os.Remove(p)
				}
			})
			_, err := PreflightRelease(cfg, root)
			if err == nil || !strings.Contains(err.Error(), tc.expect) {
				t.Fatalf("wanted %s, got %v", tc.expect, err)
			}
		})
	}
}

func TestEditorialInputOrderAndFixtureGuard(t *testing.T) {
	cfg, err := config.Load(filepath.Join("..", "..", "config", "lab.editorial.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cfg.Content.Directory, "records.json")); os.IsNotExist(err) {
		t.Skip("fixture-only checkout")
	}
	current, err := loadEditorial(cfg)
	if err != nil {
		t.Fatal(err)
	}
	reordered := filepath.Join(t.TempDir(), "editorial")
	if err := os.Mkdir(reordered, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"directions.json", "sources.json", "records.json", "review-receipts.json", "similarity-decisions.json"} {
		data, err := os.ReadFile(filepath.Join(cfg.Content.Directory, name))
		if err != nil {
			t.Fatal(err)
		}
		if name != "directions.json" && name != "review-receipts.json" {
			var rows []json.RawMessage
			if err := json.Unmarshal(data, &rows); err != nil {
				t.Fatal(err)
			}
			slices.Reverse(rows)
			data, err = json.Marshal(rows)
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(reordered, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a, err := Generate(cfg, filepath.Join(t.TempDir(), "release"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Content.Directory = reordered
	b, err := Generate(cfg, filepath.Join(t.TempDir(), "release"))
	if err != nil {
		t.Fatal(err)
	}
	if a.ManifestHash != b.ManifestHash {
		t.Fatalf("order changed manifest: %s %s", a.ManifestHash, b.ManifestHash)
	}
	recordsPath := filepath.Join(reordered, "records.json")
	var records []EditorialArticle
	if err = readStrictJSON(recordsPath, &records); err != nil {
		t.Fatal(err)
	}
	records = append(records, records[0])
	if err = os.WriteFile(recordsPath, stableJSON(records), 0o600); err != nil {
		t.Fatal(err)
	}
	bad, err := CheckContent(cfg)
	if err == nil || !hasIssue(bad.Issues, "duplicate-id") {
		t.Fatal("duplicate record did not block release")
	}
	if current.Report.Mode != "editorial" || !current.Report.Publishable {
		t.Fatal("editorial corpus not accepted")
	}
	cfg.Content = config.ContentConfig{Mode: "editorial", Directory: filepath.Join("..", "..", "content", "fixture", "six")}
	if _, err := Generate(cfg, filepath.Join(t.TempDir(), "invalid")); err == nil {
		t.Fatal("fixture passed as editorial")
	}
}
