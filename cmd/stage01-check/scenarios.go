package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/aggregate"
	"github.com/hashcrab/hashcrab/internal/classify"
	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/control"
	"github.com/hashcrab/hashcrab/internal/corpus"
	"github.com/hashcrab/hashcrab/internal/events"
	"github.com/hashcrab/hashcrab/internal/ingest"
	"github.com/hashcrab/hashcrab/internal/privacy"
	"github.com/hashcrab/hashcrab/internal/report"
	"github.com/hashcrab/hashcrab/internal/store"
	"golang.org/x/crypto/bcrypt"
)

type scenarioSuite struct {
	cfg      config.Config
	manifest corpus.Manifest
	work     string
}

type scenario struct {
	name     string
	events   []events.RawEdgeEvent
	expected map[string]any
}

type lab struct {
	db         *store.Store
	cfg        config.Config
	window     string
	start, now time.Time
	log        string
	ingestor   ingest.Ingestor
	classifier *classify.Classifier
}

var identities = []struct{ name, ip string }{
	{"DemoSearch", "192.0.2.11"}, {"DemoFetch", "192.0.2.12"}, {"DemoTraining", "192.0.2.13"},
	{"DemoClassic", "192.0.2.14"}, {"DemoArchive", "192.0.2.15"}, {"DemoOther", "192.0.2.16"}, {"DemoBatch", "192.0.2.17"},
}

const missingIP = "192.0.2.250"
const hiddenMarker = "stage01-secret-sentinel"

func testRegistry() config.RegistryConfig {
	var providers []config.ProviderConfig
	for _, spec := range []struct {
		id     string
		agents []int
	}{{"p", []int{0, 1}}, {"q", []int{2, 6}}, {"r", []int{3}}, {"s", []int{4}}, {"v", []int{5}}} {
		p := config.ProviderConfig{ID: spec.id, Name: "Fixture " + strings.ToUpper(spec.id)}
		for _, i := range spec.agents {
			id := identities[i]
			agent := config.AgentConfig{ID: spec.id + ":" + strings.ToLower(id.name), CanonicalName: id.name, Purpose: aggregate.Purposes[i%5], UserAgentPattern: "^" + id.name + "$"}
			if i == 5 {
				agent.Purpose = "user_triggered_fetch"
			}
			p.Agents = append(p.Agents, agent)
			p.Networks = append(p.Networks, config.NetworkConfig{CIDR: id.ip + "/32", AgentID: agent.ID})
		}
		providers = append(providers, p)
	}
	return config.RegistryConfig{Version: "stage01-registry.v1", Providers: providers}
}

func (suite scenarioSuite) open(ctx context.Context, name string) (*lab, error) {
	dir, err := os.MkdirTemp(suite.work, "scenario-"+name+"-")
	if err != nil {
		return nil, err
	}
	cfg := suite.cfg
	cfg.Registry = testRegistry()
	db, err := store.Open(filepath.Join(dir, "stage01.sqlite"), 5000)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			db.Close()
		}
	}()
	if err = db.Migrate(ctx); err != nil {
		return nil, err
	}
	if err = corpus.Import(ctx, db.DB, cfg, suite.manifest); err != nil {
		return nil, err
	}
	if err = classify.SeedRegistry(ctx, db.DB, cfg.Registry); err != nil {
		return nil, err
	}
	if err = corpus.PrepareWindow(ctx, db.DB, cfg, name, classify.Version, aggregate.Version); err != nil {
		return nil, err
	}
	if _, err = db.DB.ExecContext(ctx, `UPDATE observation_windows SET test_data=1 WHERE id=?`, name); err != nil {
		return nil, err
	}
	start, err := time.Parse(time.RFC3339Nano, suite.manifest.PlannedPublishedAt)
	if err != nil {
		return nil, err
	}
	l := &lab{db: db, cfg: cfg, window: name, start: start, now: start.Add(29 * 24 * time.Hour), log: filepath.Join(dir, "synthetic.jsonl")}
	key, fp := make([]byte, 32), make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		return nil, err
	}
	if _, err = rand.Read(fp); err != nil {
		return nil, err
	}
	p, err := privacy.New(key, fp, nil, "fixture", "", "fixture-fp.v1")
	if err != nil {
		return nil, err
	}
	l.cfg.Paths.RawLog = l.log
	l.ingestor = ingest.Ingestor{DB: db.DB, Protector: p, MaxEventBytes: 65536, PrivateDays: 30, Now: func() time.Time { return l.now }}
	l.classifier, err = classify.New(db.DB, p, cfg.Registry)
	if err != nil {
		return nil, err
	}
	l.classifier.Now = func() time.Time { return l.now }
	success = true
	return l, nil
}

func (suite scenarioSuite) pages(site, pkg string) []corpus.Page {
	var pages []corpus.Page
	for _, p := range suite.manifest.Pages {
		if p.SiteID == site && p.TreatmentID == pkg && p.PageType == "article" {
			pages = append(pages, p)
		}
	}
	slices.SortFunc(pages, func(a, b corpus.Page) int { return strings.Compare(a.ID, b.ID) })
	return pages
}

func (suite scenarioSuite) event(i, agent, day int, page corpus.Page, route string) events.RawEdgeEvent {
	start, _ := time.Parse(time.RFC3339Nano, suite.manifest.PlannedPublishedAt)
	e := events.RawEdgeEvent{Schema: events.RawSchema, RequestID: fmt.Sprintf("test-%07d", i),
		Timestamp: start.Add(time.Duration(day-1)*24*time.Hour + time.Duration(i)*time.Millisecond).Format(time.RFC3339Nano),
		SiteID:    page.SiteID, Method: "GET", HTTPVersion: "HTTP/2.0", Path: page.CanonicalPath, RouteClass: route, Representation: "html",
		Status: 200, ResponseBytes: 100, LatencyMS: int64(i % 200), TrafficOrigin: "external",
		OriginReason: "stage01", OriginPolicyVersion: "origin.v1", EdgePolicyVersion: "edge.v1", ContentSnapshotVersion: suite.manifest.SnapshotVersion,
		UserAgent: identities[agent].name, SourceIP: identities[agent].ip,
		PageID: page.ID, TreatmentID: page.TreatmentID, ExperimentID: suite.manifest.ExperimentID,
	}
	for _, s := range suite.manifest.Sites {
		if s.ID == page.SiteID {
			e.Hostname = s.PublicHostname
			if route == "c4c_manifest" {
				e.Hostname = s.AgentHostname
			}
		}
	}
	switch route {
	case "content_markdown":
		e.Path, e.Representation = "/machine/"+page.ID+".md", "markdown"
	case "content_json":
		e.Path, e.Representation = "/machine/"+page.ID+".json", "json"
	case "evidence_api":
		e.Path, e.Representation = "/api/evidence/"+page.ID+".json", "json"
	case "c4c_manifest":
		e.Path, e.Representation = aggregate.GatewayPaths[0]+"?trace="+hiddenMarker, "json"
	case "discovery_robots":
		e.Path, e.Representation, e.ExperimentID = "/robots.txt", "text", ""
	}
	return e
}

func (s scenarioSuite) scenarioA() scenario {
	m, b, g := s.pages("site-a", "machine")[0], s.pages("site-a", "base")[0], s.pages("site-b", "gateway")[0]
	e := []events.RawEdgeEvent{
		s.event(1, 0, 1, m, "content_html"), s.event(2, 0, 1, m, "content_markdown"), s.event(3, 0, 2, m, "content_json"),
		s.event(4, 5, 1, g, "content_html"), s.event(5, 0, 1, b, "content_html"),
		s.event(6, 5, 1, corpus.Page{SiteID: "site-b"}, "c4c_manifest"), s.event(7, 5, 1, corpus.Page{SiteID: "site-b"}, "c4c_manifest"),
		s.event(8, 5, 1, corpus.Page{SiteID: "site-b"}, "c4c_manifest"), s.event(9, 0, 1, m, "content_html"),
		s.event(10, 5, 1, g, "evidence_api"), s.event(11, 5, 1, g, "content_json"),
		s.event(12, 0, 1, corpus.Page{SiteID: "site-a"}, "discovery_robots"),
		s.event(13, 5, 1, g, "content_html"), s.event(14, 5, 1, g, "content_html"), s.event(15, 0, 1, m, "content_html"), s.event(16, 0, 1, m, "content_html"),
	}
	e[7].Path = aggregate.GatewayPaths[1]
	e[8].Method, e[8].ResponseBytes = "HEAD", 0
	e[9].Status = 503
	e[10].Status, e[10].ResponseBytes = 304, 0
	e[12].SourceIP = missingIP
	e[13].UserAgent, e[13].SourceIP = hiddenMarker, missingIP
	e[14].TrafficOrigin, e[15].TrafficOrigin = "internal", "synthetic"
	e = append(e, e[1])
	return scenario{"A", e, map[string]any{"lines": 17, "facts": 16, "duplicates": 1, "deadLetters": 0, "external": 14, "verified": 12, "claimed": 1, "unknown": 1,
		"2xx": 12, "3xx": 1, "4xx": 0, "5xx": 1, "assigned": 216, "deliveries": 5, "providers": 2, "agents": 2, "pairs": 3, "reached": 3, "reachedSites": 2,
		"machine": "1/2", "returns": "1/3", "repeatCoverage": "1/3", "gatewayManifest": 2, "gatewayCapabilities": 1, "packages": 9, "purposes": 15, "status": "INSUFFICIENT_DATA",
		"machineAssigned": 72, "machinePairCount": 1, "machineReached": 1, "machineUsing": 1, "machineDeliveries": 3,
		"AIMachine": "1/1", "FetchCoverage": "1/72", "siteBReached": 1}}
}

func (s scenarioSuite) samplePages(sites []string, each int) []corpus.Page {
	var pages []corpus.Page
	for _, site := range sites {
		for _, pkg := range aggregate.Treatments {
			pages = append(pages, s.pages(site, pkg)[:each]...)
		}
	}
	return pages
}

func (s scenarioSuite) bEvents(pages []corpus.Page, agents []int, bonus int) []events.RawEdgeEvent {
	var out []events.RawEdgeEvent
	for _, ag := range agents {
		for _, page := range pages {
			out = append(out, s.event(len(out)+1, ag, 1, page, "content_html"))
		}
	}
	if bonus >= 0 {
		for _, page := range pages {
			if page.TreatmentID == "base" {
				out = append(out, s.event(len(out)+1, bonus, 1, page, "content_html"))
			}
		}
	}
	return out
}

func (s scenarioSuite) scenarios() []scenario {
	a := s.scenarioA()
	noGateway := scenario{"A_without_gateway", append(slices.Clone(a.events[:5]), a.events[8:]...), map[string]any{"external": 11, "pairs": 3, "deliveries": 5, "gatewayManifest": 0, "gatewayCapabilities": 0}}
	onlyMachine := scenario{"A_only_machine", slices.Clone(a.events[:3]), map[string]any{"pairs": 1, "machineAssigned": 72, "machinePairCount": 1, "machineReached": 1,
		"machineUsing": 1, "SQLMachinePairCount": 1, "HTMLMachineRow": true}}
	pages := s.samplePages([]string{"site-a", "site-b"}, 5)
	b := s.bEvents(pages, []int{0, 2, 3}, 1)
	page29 := slices.DeleteFunc(slices.Clone(pages), func(p corpus.Page) bool { return p.ID == pages[1].ID })
	b29 := s.bEvents(page29, []int{0, 2, 3, 1}, -1)
	oneSite := s.bEvents(s.samplePages([]string{"site-a"}, 10), []int{0, 2, 3}, 1)
	x, y := s.pages("site-c", "machine")[0], s.pages("site-c", "base")[0]
	c := []events.RawEdgeEvent{
		s.event(1, 0, 1, x, "content_html"), s.event(2, 0, 1, x, "content_markdown"), s.event(3, 0, 2, x, "content_json"),
		s.event(4, 1, 1, y, "content_html"), s.event(5, 2, 2, x, "content_html"), s.event(6, 3, 2, y, "content_html"), s.event(7, 4, 1, x, "content_html"),
	}
	c[6].SourceIP = missingIP
	return []scenario{
		a, noGateway, onlyMachine,
		{"B", b, map[string]any{"providers": 3, "agents": 4, "pairs": 100, "reached": 30, "reachedSites": 2, "machine": "0/60", "gatewayManifest": 0, "gatewayCapabilities": 0, "packages": 9, "status": "SUFFICIENT"}},
		{"B_providers_2", s.bEvents(pages, []int{0, 1, 2}, 6), map[string]any{"providers": 2, "reached": 30, "reachedSites": 2, "status": "INSUFFICIENT_DATA", "failed": "independent_providers"}},
		{"B_pairs_99", b[:99], map[string]any{"providers": 3, "reached": 30, "pairs": 99, "reachedSites": 2, "status": "INSUFFICIENT_DATA", "failed": "observations"}},
		{"B_pages_29", b29, map[string]any{"providers": 3, "reached": 29, "reachedSites": 2, "status": "INSUFFICIENT_DATA", "failed": "reached_articles"}},
		{"B_site_1", oneSite, map[string]any{"providers": 3, "pairs": 100, "reached": 30, "reachedSites": 1, "status": "INSUFFICIENT_DATA", "failed": "reached_sites"}},
		{"B_only_base", s.bEvents(s.pages("site-a", "base")[:1], []int{0}, -1), map[string]any{"pairs": 1, "machine": "0/0=null", "packages": 9}},
		{"B_empty", nil, map[string]any{"pairs": 0, "machine": "0/0=null", "packages": 9}},
		{"C", c, map[string]any{"external": 7, "deliveries": 6, "providers": 3, "agents": 4, "pairs": 4, "reached": 2, "reachedSites": 1,
			"assigned": 216, "machine": "1/2", "returns": "1/4", "repeatCoverage": "2/2", "purposes": 15, "CsiteCoverage": "2/72",
			"CsearchCoverage": "1/72", "CfetchCoverage": "1/72", "CtrainingCoverage": "1/72", "CclassicCoverage": "1/72", "CarchiveCoverage": "0/72",
			"AIMachine": "1/1", "AIRepeat": "1/1", "AIRequests": 3, "CtrainingMachine": "0/1", "CfetchMachine": "0/0=null", "CclassicMachine": "0/0=null", "OtherPurposesZero": true,
			"status": "INSUFFICIENT_DATA", "failed": "observations,reached_sites,reached_articles", "oldSnapshotPreserved": true}},
	}
}

func (l *lab) ingest(ctx context.Context, raw []events.RawEdgeEvent) (ingest.Result, error) {
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	for _, e := range raw {
		if err := encoder.Encode(e); err != nil {
			return ingest.Result{}, err
		}
	}
	f, err := os.OpenFile(l.log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return ingest.Result{}, err
	}
	_, err = f.Write(data.Bytes())
	err = errors.Join(err, f.Close())
	if err != nil {
		return ingest.Result{}, err
	}
	return l.ingestor.RunOnce(ctx, l.log)
}

func (l *lab) classify(ctx context.Context) error {
	for {
		n, err := l.classifier.RunPending(ctx, 1000)
		if err != nil || n == 0 {
			return err
		}
	}
}

func demoAuth(db *sql.DB, password string) (*control.Auth, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		return nil, err
	}
	return control.NewAuth(db, key, time.Hour, true, []control.User{{Username: "owner", Role: "Owner", Hash: hash}, {Username: "reader", Role: "ReadOnly", Hash: hash}})
}

func session(a *control.Auth, role string, expiry time.Time) (*http.Cookie, error) {
	r := httptest.NewRecorder()
	user := "owner"
	if role == "ReadOnly" {
		user = "reader"
	}
	if err := a.SetSession(r, control.Principal{Username: user, Role: role, CSRF: "fixture-csrf", Expires: expiry}); err != nil {
		return nil, err
	}
	return r.Result().Cookies()[0], nil
}

func get(h http.Handler, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "https://localhost"+path, nil)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func decodePage(h http.Handler, path string, cookie *http.Cookie) (control.PageData, error) {
	w := get(h, path, cookie)
	if w.Code != http.StatusOK {
		return control.PageData{}, fmt.Errorf("%s returned HTTP %d", path, w.Code)
	}
	var page control.PageData
	err := json.Unmarshal(w.Body.Bytes(), &page)
	return page, err
}

func fraction(f aggregate.Fraction) string {
	r := strconv.Itoa(f.Numerator) + "/" + strconv.Itoa(f.Denominator)
	if f.Value == nil {
		r += "=null"
	}
	return r
}

func (suite scenarioSuite) check(ctx context.Context, spec scenario) caseResult {
	l, err := suite.open(ctx, spec.name)
	if err != nil {
		return caseResult{"FAIL", spec.expected, nil, err.Error()}
	}
	defer l.db.Close()
	actual, err := suite.measure(ctx, l, spec)
	for key, expected := range spec.expected {
		if fmt.Sprint(actual[key]) != fmt.Sprint(expected) {
			err = errors.Join(err, fmt.Errorf("%s: expected %v, got %v", key, expected, actual[key]))
		}
	}
	result := caseResult{Status: "PASS", Expected: spec.expected, Actual: actual}
	if err != nil {
		result.Status, result.Error = "FAIL", err.Error()
	}
	return result
}

func (suite scenarioSuite) measure(ctx context.Context, l *lab, spec scenario) (map[string]any, error) {
	in, err := l.ingest(ctx, spec.events)
	if err != nil {
		return nil, err
	}
	if err = l.classify(ctx); err != nil {
		return nil, err
	}
	if _, err = aggregate.Run(ctx, l.db.DB, l.window); err != nil {
		return nil, err
	}
	if err = aggregate.Seal(ctx, l.db.DB, l.window, l.now); err != nil {
		return nil, err
	}
	r, err := report.Build(ctx, l.db.DB, l.window, true)
	if err != nil {
		return nil, err
	}
	auth, err := demoAuth(l.db.DB, "isolated-fixture")
	if err != nil {
		return nil, err
	}
	server, err := control.NewServer(l.db.DB, l.cfg, auth)
	if err != nil {
		return nil, err
	}
	server.Now = func() time.Time { return l.now }
	cookie, err := session(auth, "Owner", time.Now().Add(time.Hour))
	if err != nil {
		return nil, err
	}
	h := server.Handler()
	wParam := "?window=" + l.window
	e, err := decodePage(h, "/api/control/v1/experiments"+wParam, cookie)
	if err != nil {
		return nil, err
	}
	sites, err := decodePage(h, "/api/control/v1/sites"+wParam, cookie)
	if err != nil {
		return nil, err
	}
	t, err := decodePage(h, "/api/control/v1/traffic"+wParam, cookie)
	if err != nil {
		return nil, err
	}
	if e.Observation == nil || r.Observation == nil || sites.Observation == nil || t.Traffic == nil || e.Observation.Input != r.Observation.Input ||
		sites.Observation.Input != r.Observation.Input {
		return nil, errors.New("experiment, sites, traffic or report has no matching snapshot")
	}
	o := e.Observation
	if o.Protocol != aggregate.Protocol || o.SiteReach == nil || o.LegacyDomainReach != nil ||
		r.Schema != report.AnalysisVersion || r.SiteReach == nil || *r.SiteReach != *o.SiteReach || r.MachineTrafficDomains != nil {
		return nil, errors.New("single-domain site counts do not match across the report and dashboard")
	}
	rt := t.Traffic
	actual := map[string]any{"lines": in.Inserted + in.Duplicates + in.DeadLetters, "facts": in.Inserted, "duplicates": in.Duplicates, "deadLetters": in.DeadLetters,
		"external": rt.Requests, "verified": rt.Verified, "claimed": rt.Claimed, "unknown": rt.Unknown, "2xx": rt.StatusCounts[2], "3xx": rt.StatusCounts[3], "4xx": rt.StatusCounts[4], "5xx": rt.StatusCounts[5],
		"assigned": o.Total.Assigned, "deliveries": o.Total.Deliveries, "providers": o.Total.Providers, "agents": o.Total.Agents, "pairs": o.Total.Pairs,
		"reached": o.Total.Coverage.Numerator, "reachedSites": o.ReachedSites, "machine": fraction(o.Total.Machine), "returns": fraction(o.Total.Returns), "repeatCoverage": fraction(o.Total.RepeatCoverage),
		"packages": len(o.Packages), "purposes": len(sites.Observation.Purposes), "status": r.ResultStatus, "gatewayManifest": 0, "gatewayCapabilities": 0}
	var failed []string
	for _, p := range r.Thresholds {
		if !p.Passed {
			failed = append(failed, p.Code)
		}
	}
	actual["failed"] = strings.Join(failed, ",")
	for _, g := range o.Gateway {
		k := "gatewayManifest"
		if g.Path == aggregate.GatewayPaths[1] {
			k = "gatewayCapabilities"
		}
		actual[k] = actual[k].(int) + g.Deliveries
	}
	for _, m := range o.ByTreatment {
		if m.Treatment == "machine" {
			actual["machineAssigned"], actual["machinePairCount"], actual["machineReached"], actual["machineUsing"], actual["machineDeliveries"] = m.Assigned, m.Pairs, m.Coverage.Numerator, m.Machine.Numerator, m.Deliveries
		}
	}
	for _, m := range o.BySite {
		switch m.Site {
		case "site-b":
			actual["siteBReached"] = m.Coverage.Numerator
		case "site-c":
			actual["CsiteCoverage"] = fraction(m.Coverage)
		}
	}
	actual["OtherPurposesZero"] = true
	for _, m := range sites.Observation.Purposes {
		if m.Site != "site-c" && m.Coverage.Numerator != 0 && spec.name == "C" {
			actual["OtherPurposesZero"] = false
		}
		if m.Site == "site-a" && m.Purpose == "ai_search" && spec.name == "A" {
			actual["AIMachine"] = fraction(m.Machine)
		}
		if m.Site == "site-b" && m.Purpose == "user_triggered_fetch" && spec.name == "A" {
			actual["FetchCoverage"] = fraction(m.Coverage)
		}
		if m.Site != "site-c" || spec.name != "C" {
			continue
		}
		switch m.Purpose {
		case "ai_search":
			actual["CsearchCoverage"], actual["AIMachine"], actual["AIRepeat"] = fraction(m.Coverage), fraction(m.Machine), fraction(m.Returns)
		case "user_triggered_fetch":
			actual["CfetchCoverage"], actual["CfetchMachine"] = fraction(m.Coverage), fraction(m.Machine)
		case "ai_training":
			actual["CtrainingCoverage"], actual["CtrainingMachine"] = fraction(m.Coverage), fraction(m.Machine)
		case "classic_search":
			actual["CclassicCoverage"], actual["CclassicMachine"] = fraction(m.Coverage), fraction(m.Machine)
		case "public_archive":
			actual["CarchiveCoverage"] = fraction(m.Coverage)
		}
	}
	for _, path := range []string{"/experiments", "/sites", "/traffic", "/overview", "/providers", "/reports"} {
		web := get(h, path+wParam, cookie)
		if web.Code != 200 || strings.Contains(web.Body.String(), hiddenMarker) || !strings.Contains(web.Body.String(), "</html>") {
			return actual, fmt.Errorf("HTML view %s incomplete or unsafe", path)
		}
	}
	if spec.name == "A_only_machine" {
		var pairCount int
		if err := l.db.DB.QueryRowContext(ctx, `SELECT SUM(provider_page_observations) FROM experiment_summary WHERE aggregation_run_id=? AND treatment_id='machine'`, o.RunID).Scan(&pairCount); err != nil {
			return actual, err
		}
		actual["SQLMachinePairCount"] = pairCount
		html := get(h, "/experiments"+wParam, cookie).Body.String()
		actual["HTMLMachineRow"] = strings.Contains(html, `<td>All sites</td><td>machine</td><td>All purposes</td><td>72</td><td>1/72`)
		if r.Observation.Total.Pairs != 1 || r.Observation.ByTreatment[1].Coverage.Numerator != 1 {
			return actual, errors.New("machine row differs in the persisted report")
		}
	}
	saved := get(h, "/api/control/v1/reports/baseline"+wParam, cookie)
	published, err := json.Marshal(r)
	if err != nil {
		return actual, err
	}
	if saved.Code != 200 || !bytes.Equal(published, saved.Body.Bytes()) {
		return actual, errors.New("report API differs from CLI payload")
	}
	if spec.name == "C" {
		filtered, err := decodePage(h, "/api/control/v1/traffic"+wParam+"&site=site-c&purpose=ai_search", cookie)
		if err != nil {
			return actual, err
		}
		actual["AIRequests"] = filtered.Traffic.Requests
		html := get(h, "/sites"+wParam, cookie)
		if !strings.Contains(html.Body.String(), "purpose=ai_search&amp;range=window&amp;site=site-c&amp;window=C") {
			return actual, errors.New("purpose link does not preserve scope")
		}
		updated := testRegistry()
		updated.Version = "stage01-registry.v2"
		updated.Providers[0].Agents[0].Purpose = "ai_training"
		if err = classify.SeedRegistry(ctx, l.db.DB, updated); err != nil {
			return actual, err
		}
		newConfig := l.cfg
		newConfig.Experiment.SnapshotVersion += "-renamed"
		newConfig.Sites = slices.Clone(l.cfg.Sites)
		for i := range newConfig.Sites {
			if newConfig.Sites[i].ID == "site-c" {
				newConfig.Sites[i].Name += " · renamed"
			}
		}
		newManifest := suite.manifest
		newManifest.SnapshotVersion = newConfig.Experiment.SnapshotVersion
		newManifest.Sites = slices.Clone(suite.manifest.Sites)
		for i := range newManifest.Sites {
			if newManifest.Sites[i].ID == "site-c" {
				newManifest.Sites[i].Name += " · renamed"
			}
		}
		if newConfig.Content.EffectiveMode() == "fixture" {
			generated, err := corpus.Generate(newConfig, filepath.Join(filepath.Dir(l.log), "renamed-release"))
			if err != nil {
				return actual, err
			}
			newManifest = generated
		}
		if err = rehashManifest(&newManifest); err != nil {
			return actual, err
		}
		if err = corpus.Import(ctx, l.db.DB, newConfig, newManifest); err != nil {
			return actual, err
		}
		original := get(h, "/api/control/v1/reports/baseline"+wParam, cookie)
		actual["oldSnapshotPreserved"] = original.Code == 200 && bytes.Equal(saved.Body.Bytes(), original.Body.Bytes())
	}
	return actual, nil
}

func rehashManifest(m *corpus.Manifest) error {
	m.ManifestHash = ""
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	m.ManifestHash = hex.EncodeToString(sum[:])
	return nil
}
