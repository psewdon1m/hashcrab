package control

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/hashcrab/hashcrab/internal/classify"
	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/twins"
	"net/url"
	"os"
	"testing"
	"time"
)

func TestTrafficHistoricalSlice(t *testing.T) {
	s, store := testServer(t)
	defer store.Close()
	ctx := context.Background()
	cfg, err := config.Load("../../config/lab.twins.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Registry = classify.WithReflection(cfg.Registry)
	s.Config = cfg
	root := t.TempDir() + "/release"
	m, err := twins.Generate(cfg, root)
	if err != nil {
		t.Fatal(err)
	}
	if err = twins.ImportWindow(ctx, s.DB, cfg, root, "slice"); err != nil {
		t.Fatal(err)
	}
	start, err := time.Parse(time.RFC3339, m.Published)
	if err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return start.Add(10 * time.Hour) }
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err = s.DB.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO ingestion_files(device_id,inode,generation,path,first_seen_at) VALUES('test','test',1,'fixture','test')")
	var articles []twins.Route
	var home, section twins.Route
	for _, r := range m.Routes {
		if r.Site != "site-c" || r.Format != "html" || r.Page == "" {
			continue
		}
		if r.Path == "/" {
			home = r
			continue
		}
		for _, p := range m.Pages {
			if p.ID != r.Page {
				continue
			}
			if p.Kind == "article" {
				articles = append(articles, r)
			} else {
				section = r
			}
		}
	}
	if len(articles) != 72 || home.Page == "" || section.Page == "" {
		t.Fatalf("routes %d %v %v", len(articles), home, section)
	}
	add := func(id string, sec int, r twins.Route, ua, source string, status int) {
		t.Helper()
		stamp := start.Add(time.Duration(sec) * time.Second).Format(time.RFC3339Nano)
		exec(`INSERT INTO request_facts(request_id,timestamp,ingested_at,site_id,hostname,method,http_version,path_normalized,route_class,representation,status,response_bytes,latency_ms,normalized_user_agent,traffic_origin,origin_reason,origin_policy_version,experiment_id,edge_policy_version,content_snapshot_version,endpoint_fingerprint,fingerprint_version,key_epoch,payload_hash,ingestion_file_id,ending_byte_offset)
 VALUES(?,?,?,?,?,'GET','HTTP/2',?,?,?,?,1,1,?,'external','test','test',?,?,?,?, 'v1','test','test',1,1)`, id, stamp, stamp, r.Site, r.Host, r.Path, r.Class, r.Format, status, ua, m.Experiment, m.Policy, m.Snapshot, source)
		if ua == "Reflectionbot" {
			exec(`INSERT INTO classification_events(request_id,classifier_version,registry_version,claimed_agent,provider_id,agent_id,automation_class,verification_method,identity_confidence,endpoint_fingerprint,fingerprint_version,key_epoch,classified_at)
 VALUES(?,?,?,'Reflectionbot','reflection','reflection:reflectionbot','verified_training_bot','official_cidr','VERIFIED_CIDR',?,'v1','test',?)`, id, classify.Version, cfg.Registry.Version, source, stamp)
		}
	}
	for n := 0; n < 281; n++ {
		r := home
		if n < 28 {
			r = articles[n]
		}
		add(fmt.Sprintf("probe-%d", n), n, r, "HashCrab-ReadOnly-Duty/1.0", "probe", 200)
	}
	key := home
	key.Class = "indexnow_key"
	key.Path = "/indexnow-key"
	add("key", 400, key, "Go-http-client/1.1", "container", 200)
	exec("UPDATE twins_windows SET state='INVALID' WHERE id='slice'")
	exec(`INSERT INTO twins_index_queue(window_id,mode,event_id,url,revision,kind,state,next_attempt,attempted_at,attempts,last_status)
 VALUES('slice','live','notification','https://example.test/','fixture','start','awaiting_key',?,?,1,202)`, start.Format(time.RFC3339), start.Add(400*time.Second).Format(time.RFC3339))
	if _, err = twins.RecordProbe(ctx, s.DB, "slice", twins.Probe{Side: "key-check", Reason: "key"}, s.Now()); err != nil {
		t.Fatal(err)
	}
	for b := 0; b < 5; b++ {
		for n := 0; n < 277; n++ {
			status := 404
			if b >= 2 && n < 6 {
				status = 403
				if n < 2 {
					status = 200
				}
			}
			add(fmt.Sprintf("burst-%d-%d", b, n), 600+b*300+n/4, home, "unlisted", fmt.Sprint(b%3), status)
		}
	}
	for n := 0; n < 152; n++ {
		add(fmt.Sprintf("residual-%d", n), 2500+n, home, "client", fmt.Sprint(n), 200)
	}
	data, err := s.readTraffic(ctx, url.Values{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if data.Requests != 1819 || data.Split != (TrafficSplit{Own: 282, OwnArticles: 28, Scanning: 1385, Other: 152}) {
		t.Fatalf("%d %+v", data.Requests, data.Split)
	}
	for n := 0; n < 102; n++ {
		add(fmt.Sprintf("agent-%d", n), 3200+n, articles[n%67], "Reflectionbot", "fixture", 200)
	}
	add("section", 3900, section, "browser", "other", 200)
	invalid := home
	invalid.Path = "/unknown"
	add("unknown", 3901, invalid, "browser", "other", 404)
	invalid = home
	invalid.Host = cfg.Sites[0].PublicHostname
	invalid.Site = cfg.Sites[0].ID
	invalid.Path = articles[0].Path
	add("foreign", 3902, invalid, "browser", "other", 404)
	add("unconfirmed", 3903, key, "Go-http-client/1.1", "browser", 200)
	data, err = s.readTraffic(ctx, url.Values{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if data.Split.Agents != 102 || data.Split.Own != 282 || data.Rows[0].Category != "other" || data.Rows[1].Page != "" || data.Rows[2].Page != "" || data.Rows[3].Page != section.Page || data.Rows[4].Page == "" {
		t.Fatalf("bad split or page binding %+v %+v", data.Split, data.Rows[:5])
	}
	var verified bool
	for _, a := range data.Agents {
		if a.Name == "Reflectionbot" && a.Site == "site-c" && a.Articles == 67 && a.Purpose == "ai_training" {
			verified = true
		}
	}
	if !verified {
		t.Fatal(data.Agents)
	}
	add("bing-key", 4000, key, "bingbot", "agent", 200)
	exec(`INSERT INTO classification_events(request_id,classifier_version,registry_version,claimed_agent,provider_id,agent_id,automation_class,verification_method,identity_confidence,endpoint_fingerprint,fingerprint_version,key_epoch,classified_at)
 VALUES('bing-key',?,?,'bingbot','microsoft','microsoft:bingbot','verified_search_bot','official_cidr','VERIFIED_CIDR','agent','v1','test',?)`, classify.Version, cfg.Registry.Version, start.Format(time.RFC3339))
	visit, err := twins.IndexKeyEvidence(ctx, s.DB, "slice")
	if err != nil || visit.Visited != 1 {
		t.Fatalf("key evidence %v %v", visit, err)
	}
	queue, err := twins.IndexQueueStatus(ctx, s.DB, "slice")
	if err != nil || len(queue) != 1 || queue[0].State != "live: awaiting_key" || queue[0].Attempts != 1 {
		t.Fatalf("queue changed %v %v", queue, err)
	}
	snapshots, err := twins.ExternalStatus(ctx, s.DB, "slice")
	if err != nil || len(snapshots["google-inspection"].Rows) != 0 {
		t.Fatal("key visit must not imply indexing")
	}
	report, err := twins.Measure(ctx, s.DB, "slice")
	if err != nil || len(report.Pairs) != 72 || report.Coverage.V1 != 0 || report.Coverage.V0 != 0 {
		t.Fatalf("coverage %+v, %v", report.Coverage, err)
	}

	yes, no := true, false
	pair := report.Pairs[0]
	day := start.Format(time.DateOnly)
	payload := twins.ExternalSnapshot{Schema: "twins-external.v1", Source: "google-inspection", State: "partial", Received: start.Add(time.Hour), From: day, Until: day, Timezone: "UTC", Scope: "url", Rows: []twins.ExternalRow{
		{URL: pair.V1.URL, Indexed: &yes, Selected: pair.V1.URL}, {URL: pair.V0.URL, Indexed: &no, Selected: pair.V1.URL},
	}}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	file := t.TempDir() + "/partial.json"
	if err = os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err = twins.ImportExternal(ctx, s.DB, "slice", file); err != nil {
			t.Fatal(err)
		}
	}
	snapshots, err = twins.ExternalStatus(ctx, s.DB, "slice")
	source := operatorSources(start, start.Add(4*24*time.Hour), snapshots)["google-inspection"]
	if err != nil || !source.Stale || len(source.Rows) != 2 || !*source.Rows[0].Indexed || *source.Rows[1].Indexed || source.Rows[1].Selected != pair.V1.URL {
		t.Fatalf("inspection %+v %v", source, err)
	}
	var count int
	if err = s.DB.QueryRow("SELECT count(*) FROM twins_external_snapshots").Scan(&count); err != nil || count != 1 {
		t.Fatal("external replay")
	}
}
