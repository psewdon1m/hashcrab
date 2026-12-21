package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/aggregate"
	"github.com/hashcrab/hashcrab/internal/classify"
	"github.com/hashcrab/hashcrab/internal/control"
	"github.com/hashcrab/hashcrab/internal/corpus"
	"github.com/hashcrab/hashcrab/internal/events"
	"github.com/hashcrab/hashcrab/internal/report"
	"github.com/hashcrab/hashcrab/internal/store"
)

func TestReusedRunBecomesCurrentAndFreezes(t *testing.T) {
	ctx := context.Background()
	s := testSuite(t)
	l, err := s.open(ctx, "recovered")
	must(t, err)
	defer l.db.Close()
	_, err = l.ingest(ctx, []events.RawEdgeEvent{s.event(1, 0, 1, s.pages("site-a", "machine")[0], "content_html")})
	must(t, err)
	must(t, l.classify(ctx))
	good, err := aggregate.Run(ctx, l.db.DB, l.window)
	must(t, err)
	exec(t, l, "UPDATE ingestion_reconciliations SET status='MISMATCH'")
	bad, err := aggregate.Run(ctx, l.db.DB, l.window)
	must(t, err)
	exec(t, l, "UPDATE ingestion_reconciliations SET status='OK'")
	// Recovery still requires an explicit successful calculation before freezing.
	if err := aggregate.Seal(ctx, l.db.DB, l.window, l.now); err == nil {
		t.Fatal("stale selected result froze before recalculation")
	}
	for range 2 {
		current, err := aggregate.Run(ctx, l.db.DB, l.window)
		must(t, err)
		if current.RunID != good.RunID || current.InputWatermark != good.InputWatermark || bad.RunID == good.RunID {
			t.Fatalf("recovery lost idempotence: %+v %+v %+v", good, bad, current)
		}
	}
	h, cookie := regressionServer(t, l)
	path := "/api/control/v1/experiments?window=" + l.window
	page, err := decodePage(h, path, cookie)
	must(t, err)
	if page.Observation.RunID != good.RunID || page.Observation.Quality.Mismatches != 0 {
		t.Fatal("default dashboard uses stale calculation")
	}
	history, err := decodePage(h, path+fmt.Sprintf("&run=%d", bad.RunID), cookie)
	must(t, err)
	if history.Observation.RunID != bad.RunID || history.Observation.Quality.Mismatches != 1 {
		t.Fatal("the prior degraded result was lost")
	}
	preview, err := report.Build(ctx, l.db.DB, l.window, false)
	must(t, err)
	if preview.Observation.RunID != good.RunID || preview.Observation.Quality.Mismatches != 0 {
		t.Fatal("preview uses stale calculation")
	}
	must(t, aggregate.Seal(ctx, l.db.DB, l.window, l.now))
	final, err := report.Build(ctx, l.db.DB, l.window, true)
	must(t, err)
	same, err := report.Build(ctx, l.db.DB, l.window, true)
	must(t, err)
	if final.Observation.Window.FrozenRun != good.RunID || same.PayloadHash != final.PayloadHash || same.GeneratedAt != final.GeneratedAt {
		t.Fatal("freeze did not pin the recovered result")
	}
	var count int
	must(t, l.db.DB.QueryRow("SELECT COUNT(*) FROM aggregation_runs").Scan(&count))
	if count != 2 {
		t.Fatalf("idempotent recovery left %d runs", count)
	}
}

func TestSharedPhysicalFileKeepsWindowScope(t *testing.T) {
	ctx := context.Background()
	s := testSuite(t)
	l, err := s.open(ctx, "one")
	must(t, err)
	defer l.db.Close()
	m, cfg := s.manifest, l.cfg
	m.ExperimentID, m.SnapshotVersion = "experiment-two", "snapshot-two"
	cfg.Experiment.ID, cfg.Experiment.SnapshotVersion = m.ExperimentID, m.SnapshotVersion
	must(t, rehashManifest(&m))
	must(t, corpus.Import(ctx, l.db.DB, cfg, m))
	must(t, corpus.PrepareWindow(ctx, l.db.DB, cfg, "two", classify.Version, aggregate.Version))
	// A second unfinished window for the first experiment exposes uncertainty after a lost line.
	must(t, corpus.PrepareWindow(ctx, l.db.DB, l.cfg, "shared-loss", classify.Version, aggregate.Version))
	p := s.pages("site-a", "machine")[0]
	robots1 := s.event(3, 0, 1, corpus.Page{SiteID: p.SiteID}, "discovery_robots")
	robots2 := s.event(4, 0, 1, corpus.Page{SiteID: p.SiteID}, "discovery_robots")
	robots2.ContentSnapshotVersion = m.SnapshotVersion
	foreign := s.event(2, 0, 1, p, "content_html")
	foreign.ExperimentID, foreign.ContentSnapshotVersion = m.ExperimentID, m.SnapshotVersion
	a, err := l.ingest(ctx, []events.RawEdgeEvent{s.event(1, 0, 1, p, "content_html"), robots1})
	must(t, err)
	must(t, l.classify(ctx))
	first, err := aggregate.Run(ctx, l.db.DB, l.window)
	must(t, err)
	_, err = aggregate.Run(ctx, l.db.DB, "shared-loss")
	must(t, err)
	b, err := l.ingest(ctx, []events.RawEdgeEvent{foreign, robots2})
	must(t, err)
	if a.FileID != b.FileID {
		t.Fatal("fixture must use a single physical log generation")
	}
	must(t, l.classify(ctx))
	current, err := aggregate.Run(ctx, l.db.DB, l.window)
	must(t, err)
	if current.RunID != first.RunID || current.InputWatermark != first.InputWatermark {
		t.Fatal("unrelated clean input changed the window")
	}
	must(t, aggregate.Seal(ctx, l.db.DB, l.window, l.now))
	h, cookie := regressionServer(t, l)
	for _, window := range []string{"one", "two"} {
		base := "/api/control/v1/traffic?range=window&site=site-a&purpose=ai_search&window=" + window
		for _, route := range []string{"content_html", "discovery_robots"} {
			page, err := decodePage(h, base+"&route="+route, cookie)
			must(t, err)
			if page.Traffic.Requests != 1 {
				t.Fatalf("%s / %s includes unrelated requests: %d", window, route, page.Traffic.Requests)
			}
		}
	}
	q := url.Values{"window": {l.window}, "from": {l.start.Format(time.RFC3339Nano)}, "to": {l.start.Add(time.Hour).Format(time.RFC3339Nano)}}
	global, err := decodePage(h, "/api/control/v1/traffic?"+q.Encode(), cookie)
	must(t, err)
	if global.Traffic.Requests != 4 {
		t.Fatal("general traffic view lost raw requests")
	}
	// A physical loss with no attributable experiment remains uncertain for the shared feed.
	exec(t, l, "UPDATE ingestion_reconciliations SET status='MISMATCH'")
	if err := aggregate.Seal(ctx, l.db.DB, "shared-loss", l.now); err == nil {
		t.Fatal("unattributed loss did not invalidate current run")
	}
	_, err = aggregate.Run(ctx, l.db.DB, "shared-loss")
	must(t, err)
	r, err := report.Build(ctx, l.db.DB, "shared-loss", false)
	must(t, err)
	if r.Observation.Quality.Uncertain != 1 || r.Observation.Quality.Mismatches != 1 || r.Observation.Quality.Inserted != 2 {
		t.Fatalf("shared loss or scoped counters were lost: %+v", r.Observation.Quality)
	}
}

func TestImportRejectsConflictingConfigBeforeAndAfterSnapshot(t *testing.T) {
	ctx := context.Background()
	s := testSuite(t)
	db, err := store.Open(filepath.Join(t.TempDir(), "import.sqlite"), 1000)
	must(t, err)
	defer db.Close()
	must(t, db.Migrate(ctx))
	m := s.manifest
	m.Pages = append([]corpus.Page(nil), m.Pages...)
	for i := range m.Pages {
		if m.Pages[i].PageType == "article" {
			m.Pages[i].AssignmentHash = "altered"
			break
		}
	}
	must(t, rehashManifest(&m))
	if err := corpus.Import(ctx, db.DB, s.cfg, m); err == nil {
		t.Fatal("accepted a forged assignment")
	}
	for pass := range 2 {
		host, batch, seed := s.cfg, s.cfg, s.cfg
		host.Sites = append(host.Sites[:0:0], host.Sites...)
		host.Sites[0].AgentHostname = "renamed.example"
		batch.Experiment.PublicationBatch = "incorrect"
		seed.Experiment.Seed = "incorrect"
		for i, cfg := range []struct {
			mismatch string
			run      func() error
		}{
			{"site", func() error { return corpus.Import(ctx, db.DB, host, s.manifest) }},
			{"batch", func() error { return corpus.Import(ctx, db.DB, batch, s.manifest) }},
			{"seed", func() error { return corpus.Import(ctx, db.DB, seed, s.manifest) }},
		} {
			err := cfg.run()
			if err == nil || !strings.Contains(err.Error(), cfg.mismatch) {
				t.Fatalf("pass %d case %d: %v", pass, i, err)
			}
		}
		for _, item := range []struct {
			table     string
			populated int
		}{{"sites", 3}, {"experiments", 1}, {"experiment_assignments", 216}, {"content_snapshots", 1}} {
			var n int
			must(t, db.DB.QueryRow("SELECT COUNT(*) FROM "+item.table).Scan(&n))
			if n != pass*item.populated {
				t.Fatalf("incompatible import wrote %d rows to %s", n, item.table)
			}
		}
		must(t, corpus.Import(ctx, db.DB, s.cfg, s.manifest))
	}
}

func TestCleanIdleBucketsAndObservationGaps(t *testing.T) {
	ctx := context.Background()
	s := testSuite(t)
	l, err := s.open(ctx, "uptime")
	must(t, err)
	defer l.db.Close()
	from := l.start.Add(time.Hour)
	for offset := time.Duration(0); offset <= 5*time.Minute; offset += 10 * time.Second {
		l.now = from.Add(offset)
		_, err = l.ingest(ctx, nil)
		must(t, err)
	}
	l.now = from.Add(7 * time.Minute)
	_, err = l.ingest(ctx, nil)
	must(t, err)
	l.now = from.Add(7*time.Minute + 10*time.Second)
	_, err = l.ingest(ctx, nil)
	must(t, err)
	h, cookie := regressionServer(t, l)
	check := func(from, to time.Time) (*control.Traffic, string) {
		t.Helper()
		query := url.Values{"from": {from.Format(time.RFC3339Nano)}, "to": {to.Format(time.RFC3339Nano)}}.Encode()
		page, err := decodePage(h, "/api/control/v1/traffic?"+query, cookie)
		must(t, err)
		html := get(h, "/traffic?"+query, cookie)
		if html.Code != 200 {
			t.Fatalf("traffic HTML: HTTP %d", html.Code)
		}
		return page.Traffic, html.Body.String()
	}
	covered, html := check(from, from.Add(5*time.Minute))
	if !covered.Available || covered.Coverage != "observed" || len(covered.Series) != 1 || covered.Series[0].Requests == nil ||
		*covered.Series[0].Requests != 0 || !strings.Contains(html, "value=\"0\"") {
		t.Fatalf("confirmed idle interval missing: %+v", covered)
	}
	mixed, html := check(from, from.Add(15*time.Minute))
	if mixed.Coverage != "partial" || len(mixed.Series) != 3 || mixed.Series[1].Coverage != "partial" ||
		mixed.Series[1].Requests != nil || mixed.Series[2].Coverage != "unobserved" || mixed.Series[2].Requests != nil ||
		!strings.Contains(html, "Partial traffic observations") || strings.Count(html, "<meter") != 1 {
		t.Fatalf("coverage gap incorrectly counted: %+v", mixed)
	}
	none, html := check(from.Add(48*time.Hour), from.Add(49*time.Hour))
	if none.Available || none.Coverage != "unobserved" || len(none.Series) != 0 ||
		!strings.Contains(html, "No traffic observations in this period.") || strings.Contains(html, "<meter") {
		t.Fatalf("unobserved period incorrectly counted: %+v", none)
	}
}

func TestRouteAndWireRepresentationMustAgree(t *testing.T) {
	ctx := context.Background()
	s := testSuite(t)
	l, err := s.open(ctx, "wire")
	must(t, err)
	defer l.db.Close()
	p := s.pages("site-a", "machine")[0]
	routes := []string{"content_html", "content_markdown", "content_json", "evidence_api", "c4c_manifest", "c4c_manifest", "discovery_robots"}
	var invalid, valid []events.RawEdgeEvent
	for i, route := range routes {
		page := p
		if i >= 4 {
			page = corpus.Page{SiteID: p.SiteID}
		}
		e := s.event(i+1, 0, 1, page, route)
		if i == 5 {
			e.Path = aggregate.GatewayPaths[1]
		}
		malformed := e
		e.RequestID = fmt.Sprintf("valid-%d", i)
		if i == 0 {
			malformed.Representation = "json"
		} else {
			malformed.Representation = "html"
		}
		invalid = append(invalid, malformed)
		valid = append(valid, e)
	}
	_, err = l.ingest(ctx, invalid)
	must(t, err)
	must(t, l.classify(ctx))
	_, err = aggregate.Run(ctx, l.db.DB, l.window)
	must(t, err)
	preview, err := report.Build(ctx, l.db.DB, l.window, false)
	must(t, err)
	if preview.Observation.Total.Pairs != 0 || preview.Observation.Quality.Inconsistent != len(routes) ||
		len(preview.Observation.GatewayAgents) != 0 {
		t.Fatalf("represented invalid events as deliveries: %+v", preview.Observation)
	}
	_, err = l.ingest(ctx, valid)
	must(t, err)
	must(t, l.classify(ctx))
	run, err := aggregate.Run(ctx, l.db.DB, l.window)
	must(t, err)
	w, err := aggregate.ReadWindow(ctx, l.db.DB, l.window)
	must(t, err)
	o, err := aggregate.ReadObservationRun(ctx, l.db.DB, w, run.RunID)
	must(t, err)
	want := aggregate.Representations{HTML: 1, Markdown: 1, JSON: 1, Evidence: 1}
	if o.Total.Formats != want || o.Total.Machine.Numerator != 1 || len(o.GatewayAgents) != 2 || o.Quality.Inconsistent != len(routes) ||
		o.GatewayAgents[0].Deliveries != 1 || o.GatewayAgents[1].Deliveries != 1 {
		t.Fatalf("valid and invalid representations mixed: %+v", o)
	}
	h, cookie := regressionServer(t, l)
	raw := get(h, "/api/control/v1/traffic?window=wire", cookie)
	if raw.Code != 200 || !bytes.Contains(raw.Body.Bytes(), []byte(`"requests":14`)) {
		t.Fatal("HTTP traffic hid inconsistent events")
	}
}

func regressionServer(t *testing.T, l *lab) (http.Handler, *http.Cookie) {
	t.Helper()
	auth, err := demoAuth(l.db.DB, "regression-fixture")
	must(t, err)
	server, err := control.NewServer(l.db.DB, l.cfg, auth)
	must(t, err)
	server.Now = func() time.Time { return l.now }
	session, err := session(auth, "Owner", time.Now().Add(time.Hour))
	must(t, err)
	return server.Handler(), session
}
