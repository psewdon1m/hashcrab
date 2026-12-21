package twins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestExternalInspectionResumesAndScopesStaySeparate(t *testing.T) {
	cfg, root, m := fixture(t)
	st := testDB(t, cfg, root)
	ctx := context.Background()
	w, err := loadWindow(ctx, st.DB, "test")
	if err != nil {
		t.Fatal(err)
	}
	urls := map[string]bool{}
	props := map[string]string{}
	for _, p := range m.Pages {
		if p.Variant == "" || p.Kind != "article" {
			continue
		}
		urls[p.URL()] = true
		props[p.Host] = "sc-domain:hashcrab.example"
	}
	if len(urls) != 144 || len(props) != 2 {
		t.Fatal("two climate URL sets required")
	}
	u := m.Pairs[0].Path
	target := ""
	for address := range urls {
		if strings.Contains(address, "climate-a.") && strings.HasSuffix(address, u) {
			target = address
		}
	}
	prior, err := Measure(ctx, st.DB, "test")
	if err != nil {
		t.Fatal(err)
	}
	var lock sync.Mutex
	seen := map[string]int{}
	quotaHit := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/inspect" {
			var request map[string]string
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			address := request["inspectionUrl"]
			if !urls[address] || request["siteUrl"] != "sc-domain:hashcrab.example" {
				t.Error("out-of-scope inspection")
				w.WriteHeader(400)
				return
			}
			lock.Lock()
			if len(seen) == 60 && !quotaHit {
				quotaHit = true
				lock.Unlock()
				w.WriteHeader(429)
				return
			}
			seen[address]++
			lock.Unlock()
			value := map[string]any{"inspectionResult": map[string]any{"indexStatusResult": map[string]string{"verdict": "PASS", "coverageState": "Indexed", "userCanonical": address, "googleCanonical": address}}}
			_ = json.NewEncoder(w).Encode(value)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/searchAnalytics/query") {
			var request map[string]any
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			clicks := 12
			if request["scope"] == "generativeAi" {
				clicks = 0
			}
			row := map[string]any{"keys": []string{target}, "clicks": clicks, "impressions": clicks * 2}
			_ = json.NewEncoder(w).Encode(map[string]any{"responseAggregationType": "byPage", "rows": []any{row}})
			return
		}
		w.WriteHeader(404)
	}))
	defer server.Close()
	args := GoogleExternal{InspectionEndpoint: server.URL + "/inspect", AnalyticsBase: server.URL + "/analytics", Properties: props, Quota: 144}
	s := ExternalSnapshot{Source: "google-inspection", From: w.Start.Format("2006-01-02"), Until: w.Start.AddDate(0, 0, 2).Format("2006-01-02"),
		Timezone: "UTC", Received: w.Start.AddDate(0, 0, 3)}
	first, _, err := ReadGoogle(ctx, st.DB, w.ID, s, args, server.Client())
	if err != nil || first.State != "partial" || first.Issue != "quota" || len(first.Rows) != 60 {
		t.Fatalf("partial import: %+v %v", first, err)
	}
	s.Received = s.Received.AddDate(0, 0, 1)
	complete, _, err := ReadGoogle(ctx, st.DB, w.ID, s, args, server.Client())
	if err != nil || complete.State != "available" || len(complete.Rows) != 144 {
		t.Fatalf("queue did not resume: %s %d %v", complete.State, len(complete.Rows), err)
	}
	lock.Lock()
	for address, count := range seen {
		if count != 1 {
			t.Errorf("inspection for %s took %d successful calls", address, count)
		}
	}
	lock.Unlock()
	for _, source := range []string{"google-search", "google-generative"} {
		s.Source = source
		_, _, err = ReadGoogle(ctx, st.DB, w.ID, s, args, server.Client())
		if err != nil {
			t.Fatal(err)
		}
	}
	zero := int64(0)
	bing := ExternalSnapshot{Schema: "twins-external.v1", Source: "bing-ai", Scope: "site", State: "available", From: s.From, Until: s.Until, Timezone: s.Timezone, Received: s.Received,
		Rows: []ExternalRow{{Site: "climate-a.hashcrab.example", Citations: &zero}}}
	h1, err := importExternal(ctx, st.DB, w, bing)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := importExternal(ctx, st.DB, w, bing)
	if err != nil || h1 != h2 {
		t.Fatal("site rollup replay changed identity")
	}
	snapshots, err := ExternalStatus(ctx, st.DB, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if *snapshots["google-search"].Rows[0].Clicks != 12 || *snapshots["google-generative"].Rows[0].Clicks != 0 ||
		snapshots["bing-ai"].Rows[0].URL != "" || *snapshots["bing-ai"].Rows[0].Citations != 0 {
		t.Fatal("mixed source or address scopes")
	}
	after, err := Measure(ctx, st.DB, w.ID)
	if err != nil || after.Hash != prior.Hash {
		t.Fatal("external data changed the primary HTTP report")
	}
}
