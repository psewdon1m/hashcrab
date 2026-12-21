package aggregate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/corpus"
	"github.com/hashcrab/hashcrab/internal/events"
)

const Protocol = "baseline-observation.v3"
const PreviousProtocol = "baseline-observation.v2"
const TimeKeyLayout = events.UTCTimeKeyLayout

var Purposes = []string{"ai_search", "user_triggered_fetch", "ai_training", "classic_search", "public_archive"}
var Treatments = []string{"base", "machine", "gateway"}
var GatewayPaths = []string{"/.well-known/c4c.json", "/capabilities.json"}

type Reader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type Window struct {
	ID           string    `json:"id"`
	Experiment   string    `json:"experimentId"`
	Snapshot     string    `json:"snapshotVersion"`
	ManifestHash string    `json:"manifestHash"`
	Start        time.Time `json:"startsAt"`
	End          time.Time `json:"endsAt"`
	Status       string    `json:"status"`
	Classifier   string    `json:"classifierVersion"`
	Registry     string    `json:"registryVersion"`
	RegistryHash string    `json:"registryHash"`
	Version      string    `json:"aggregationVersion"`
	FrozenRun    int64     `json:"frozenRunId,omitempty"`
	ActiveRun    int64     `json:"activeRunId,omitempty"`
	TestData     bool      `json:"testData"`
}

func ReadWindow(ctx context.Context, db Reader, id string) (Window, error) {
	var w Window
	var start, end string
	err := db.QueryRowContext(ctx, `SELECT w.id,w.experiment_id,COALESCE(w.content_snapshot_id,''),COALESCE(w.manifest_hash,''),
		w.starts_at,w.ends_at,w.status,w.classifier_version,w.registry_version,COALESCE(r.source_set_hash,''),w.aggregation_version,COALESCE(w.frozen_run_id,0),COALESCE(w.active_run_id,0),w.test_data
		FROM observation_windows w LEFT JOIN registry_versions r ON r.version=w.registry_version WHERE w.id=?`, id).
		Scan(&w.ID, &w.Experiment, &w.Snapshot, &w.ManifestHash, &start, &end, &w.Status, &w.Classifier, &w.Registry, &w.RegistryHash, &w.Version, &w.FrozenRun, &w.ActiveRun, &w.TestData)
	if err != nil {
		return w, err
	}
	w.Start, err = time.Parse(time.RFC3339Nano, start)
	if err != nil {
		return w, err
	}
	w.End, err = time.Parse(time.RFC3339Nano, end)
	if err != nil {
		return w, err
	}
	if !w.Start.Before(w.End) {
		return w, errors.New("invalid observation window interval")
	}
	return w, nil
}

type Fraction struct {
	Numerator   int      `json:"numerator"`
	Denominator int      `json:"denominator"`
	Value       *float64 `json:"value"`
}

func Ratio(n, d int) Fraction {
	f := Fraction{Numerator: n, Denominator: d}
	if d > 0 {
		v := float64(n) / float64(d)
		f.Value = &v
	}
	return f
}

type Representations struct {
	HTML     int `json:"html"`
	Markdown int `json:"markdown"`
	JSON     int `json:"json"`
	Evidence int `json:"evidence"`
}

func (r *Representations) add(format int) {
	switch format {
	case 1:
		r.HTML++
	case 2:
		r.Markdown++
	case 3:
		r.JSON++
	case 4:
		r.Evidence++
	}
}

type Metrics struct {
	Site           string          `json:"siteId,omitempty"`
	Treatment      string          `json:"treatmentId,omitempty"`
	Purpose        string          `json:"purpose,omitempty"`
	Assigned       int             `json:"assigned"`
	Providers      int             `json:"providers"`
	Agents         int             `json:"agents"`
	Pairs          int             `json:"pairs"`
	Deliveries     int             `json:"deliveries"`
	Formats        Representations `json:"representations"`
	Coverage       Fraction        `json:"coverage"`
	Machine        Fraction        `json:"machineAdoption"`
	Returns        Fraction        `json:"pairReturns"`
	RepeatCoverage Fraction        `json:"repeatPageCoverage"`
}

type Section struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type Site struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	PublicHost string    `json:"publicHostname"`
	AgentHost  string    `json:"agentHostname"`
	Sections   []Section `json:"sections"`
}

type Gateway struct {
	Site       string `json:"siteId"`
	Provider   string `json:"providerId,omitempty"`
	Agent      string `json:"agentId,omitempty"`
	Path       string `json:"path"`
	Attempts   int    `json:"attempts"`
	Deliveries int    `json:"deliveries"`
	Agents     int    `json:"agentsWithDeliveries"`
}

type Agent struct {
	Provider     string    `json:"providerId"`
	ID           string    `json:"agentId"`
	ProviderName string    `json:"providerName"`
	Name         string    `json:"name"`
	Purpose      string    `json:"purpose"`
	Methods      []string  `json:"verificationMethods"`
	First        string    `json:"firstRequestAt"`
	Last         string    `json:"lastRequestAt"`
	Metrics      Metrics   `json:"metrics"`
	Gateway      []Gateway `json:"gateway"`
}

type SafetyInterval struct {
	Action string `json:"action"`
	Start  string `json:"startsAt"`
	End    string `json:"endsAt,omitempty"`
}

type Quality struct {
	Files                  int    `json:"sources"`
	Lines                  int    `json:"linesSeen"`
	Inserted               int    `json:"inserted"`
	Duplicates             int    `json:"duplicates"`
	UnattributedDuplicates int    `json:"unattributedDuplicates"`
	Collisions             int    `json:"collisions"`
	DeadLetters            int    `json:"deadLetters"`
	Unresolved             int    `json:"unresolvedDeadLetters"`
	Uncertain              int    `json:"uncertainSources"`
	Mismatches             int    `json:"reconciliationMismatches"`
	Pending                int    `json:"pendingClassification"`
	Inconsistent           int    `json:"inconsistentEvents"`
	UnknownPurpose         int    `json:"unknownPurposeDeliveries"`
	LastCheck              string `json:"lastReconciliationAt,omitempty"`
	LastIngest             string `json:"lastIngestAt,omitempty"`
}

func (q Quality) Complete() bool {
	return q.Files > 0 && q.Uncertain == 0 && q.Mismatches == 0 && q.Pending == 0 && q.Unresolved == 0 && q.Inconsistent == 0
}

type SiteReach struct {
	ReachedSites        int `json:"reachedSites"`
	MachineTrafficSites int `json:"machineTrafficSites"`
}

// Previous windows keep their original wire fields, including zero counts.
type LegacyDomainReach struct {
	Domains        int `json:"reachedDomains"`
	MachineDomains int `json:"machineTrafficDomains"`
}

type Observation struct {
	Window          Window    `json:"window"`
	RunID           int64     `json:"runId"`
	Input           string    `json:"inputWatermark"`
	CompletedAt     string    `json:"completedAt,omitempty"`
	Protocol        string    `json:"protocolVersion"`
	CorpusProtocol  string    `json:"corpusProtocolVersion"`
	TestData        bool      `json:"testData"`
	Sites           []Site    `json:"sites"`
	Total           Metrics   `json:"total"`
	BySite          []Metrics `json:"bySite"`
	ByTreatment     []Metrics `json:"byTreatment"`
	Packages        []Metrics `json:"packages"`
	Purposes        []Metrics `json:"purposes"`
	PurposePackages []Metrics `json:"purposePackages"`
	Gateway         []Gateway `json:"gateway"`
	GatewayAgents   []Gateway `json:"gatewayAgents"`
	Agents          []Agent   `json:"agents"`
	*SiteReach
	*LegacyDomainReach
	Quality Quality          `json:"quality"`
	Safety  []SafetyInterval `json:"safety"`
}

type pairKey struct{ provider, agent, page string }
type sliceKey struct{ site, treatment, purpose string }
type dayRange struct{ first, last string }

func (r *dayRange) add(day string) {
	if r.first == "" || day < r.first {
		r.first = day
	}
	if day > r.last {
		r.last = day
	}
}
func (r dayRange) repeats() bool { return r.first != r.last }

type deliveredPair struct {
	key                                            pairKey
	site, treatment, purpose                       string
	timeRange, days                                dayRange
	formats                                        Representations
	deliveries, machine, attempts, machineAttempts int
	offered                                        bool
	daysSeen                                       map[string]bool
}

type metricSet struct {
	m                                   Metrics
	pages                               map[string]dayRange
	providers                           map[string]bool
	agents                              map[[2]string]bool
	machinePairs, machineBase, returned int
}

func newSet(k sliceKey, assigned int) *metricSet {
	return &metricSet{m: Metrics{Site: k.site, Treatment: k.treatment, Purpose: k.purpose, Assigned: assigned}, pages: map[string]dayRange{}, providers: map[string]bool{}, agents: map[[2]string]bool{}}
}

func (m *metricSet) add(p *deliveredPair) {
	m.m.Pairs++
	m.m.Deliveries += p.deliveries
	m.m.Formats.HTML += p.formats.HTML
	m.m.Formats.Markdown += p.formats.Markdown
	m.m.Formats.JSON += p.formats.JSON
	m.m.Formats.Evidence += p.formats.Evidence
	m.providers[p.key.provider] = true
	m.agents[[2]string{p.key.provider, p.key.agent}] = true
	days := m.pages[p.key.page]
	days.add(p.days.first)
	days.add(p.days.last)
	m.pages[p.key.page] = days
	if p.treatment != "base" {
		m.machineBase++
	}
	if p.machine > 0 {
		m.machinePairs++
	}
	if p.days.repeats() {
		m.returned++
	}
}

func (m *metricSet) result() Metrics {
	r := m.m
	r.Providers = len(m.providers)
	r.Agents = len(m.agents)
	r.Coverage = Ratio(len(m.pages), r.Assigned)
	r.Machine = Ratio(m.machinePairs, m.machineBase)
	r.Returns = Ratio(m.returned, r.Pairs)
	repeated := 0
	for _, d := range m.pages {
		if d.repeats() {
			repeated++
		}
	}
	r.RepeatCoverage = Ratio(repeated, len(m.pages))
	return r
}

type observationInput struct {
	observation Observation
	pairs       map[pairKey]*deliveredPair
}

func TimeKey(t time.Time) string { return events.UTCTimeKey(t) }

func corpusSnapshot(ctx context.Context, db Reader, w Window) (corpus.Manifest, map[string]bool, error) {
	var manifest corpus.Manifest
	var raw string
	if err := db.QueryRowContext(ctx, `SELECT manifest_json FROM content_snapshots WHERE id=? AND manifest_hash=? AND experiment_id=?`, w.Snapshot, w.ManifestHash, w.Experiment).Scan(&raw); err != nil {
		return manifest, nil, err
	}
	if err := json.Unmarshal([]byte(raw), &manifest); err != nil {
		return manifest, nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT page_id FROM observation_window_pages WHERE window_id=? AND eligible=1 ORDER BY page_id`, w.ID)
	if err != nil {
		return manifest, nil, err
	}
	defer rows.Close()
	eligible := map[string]bool{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return manifest, nil, err
		}
		eligible[id] = true
	}
	return manifest, eligible, rows.Err()
}

type eventRow struct {
	id, ts, ingested, site, page, host, method, path, route, representation, origin, experiment, treatment, snapshot, digest, provider, agent, confidence, purpose, providerName, agentName, verification string
	status, classID, fileID                                                                                                                                                                               int
	bytes                                                                                                                                                                                                 int64
	offered                                                                                                                                                                                               bool
}

func collect(ctx context.Context, db Reader, w Window) (observationInput, error) {
	manifest, eligible, err := corpusSnapshot(ctx, db, w)
	if err != nil {
		return observationInput{}, err
	}
	otherSnapshots, err := siblingSnapshots(ctx, db, w)
	if err != nil {
		return observationInput{}, err
	}
	out := Observation{Window: w, Protocol: Protocol, TestData: w.TestData, CorpusProtocol: manifest.ProtocolVersion, Gateway: []Gateway{}, GatewayAgents: []Gateway{}, Agents: []Agent{}, Safety: []SafetyInterval{}}
	if manifest.ProtocolVersion != config.SingleDomainProtocol {
		out.Protocol = PreviousProtocol
	}
	h := sha256.New()
	enc := json.NewEncoder(h)
	if err := enc.Encode([]any{"observation-input.v3", w.ID, w.Experiment, w.ManifestHash, w.Start, w.End, w.Classifier, w.Registry, w.RegistryHash, w.Version, w.TestData, eligible}); err != nil {
		return observationInput{}, err
	}
	sites := map[string]corpus.ManifestSite{}
	pages := map[string]corpus.Page{}
	assigned := map[[2]string]int{}
	for _, s := range manifest.Sites {
		sites[s.ID] = s
		if strings.HasSuffix(s.PublicHostname, ".example") {
			out.TestData = true
		}
		v := Site{ID: s.ID, Name: s.Name, PublicHost: s.PublicHostname, AgentHost: s.AgentHostname, Sections: []Section{}}
		for _, p := range manifest.Pages {
			if p.SiteID == s.ID && p.PageType == "hub" {
				v.Sections = append(v.Sections, Section{p.HubID, p.Title})
			}
		}
		out.Sites = append(out.Sites, v)
	}
	for _, p := range manifest.Pages {
		pages[p.ID] = p
		if eligible[p.ID] {
			assigned[[2]string{p.SiteID, p.TreatmentID}]++
			assigned[[2]string{p.SiteID, ""}]++
			assigned[[2]string{"", p.TreatmentID}]++
		}
	}
	pairs := map[pairKey]*deliveredPair{}
	discovery := map[[4]string]*Gateway{}
	agents := map[[2]string]*Agent{}
	files := map[int]int{}
	rows, err := db.QueryContext(ctx, `SELECT rf.request_id,rf.timestamp_utc,rf.ingested_at,rf.site_id,COALESCE(rf.page_id,''),
		rf.hostname,rf.method,rf.path_normalized,rf.route_class,rf.representation,rf.traffic_origin,COALESCE(rf.experiment_id,''),COALESCE(rf.treatment_id,''),
		rf.content_snapshot_version,rf.payload_hash,rf.status,rf.response_bytes,rf.ingestion_file_id,COALESCE(ce.id,0),
		COALESCE(ce.provider_id,''),COALESCE(ce.agent_id,''),COALESCE(ce.identity_confidence,''),COALESCE(ra.purpose,''),
		COALESCE(ra.provider_name,''),COALESCE(ra.agent_name,''),COALESCE(ce.verification_method,''),
		EXISTS(SELECT 1 FROM experiment_exposure_events x WHERE x.request_id=rf.request_id AND x.experiment_id=rf.experiment_id
			AND x.page_id=rf.page_id AND x.treatment_id=rf.treatment_id AND x.exposure_kind IN ('machine_rep_link','machine_representation_link'))
		FROM request_facts rf LEFT JOIN classification_events ce
		ON ce.request_id=rf.request_id AND ce.classifier_version=? AND ce.registry_version=?
		LEFT JOIN registry_agents ra ON ra.registry_version=ce.registry_version AND ra.provider_id=ce.provider_id AND ra.agent_id=ce.agent_id
		WHERE rf.timestamp_utc>=? AND rf.timestamp_utc<? ORDER BY rf.timestamp_utc,rf.request_id`, w.Classifier, w.Registry, TimeKey(w.Start), TimeKey(w.End))
	if err != nil {
		return observationInput{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var e eventRow
		if err = rows.Scan(&e.id, &e.ts, &e.ingested, &e.site, &e.page, &e.host, &e.method, &e.path, &e.route, &e.representation, &e.origin, &e.experiment, &e.treatment,
			&e.snapshot, &e.digest, &e.status, &e.bytes, &e.fileID, &e.classID, &e.provider, &e.agent, &e.confidence, &e.purpose, &e.providerName, &e.agentName, &e.verification, &e.offered); err != nil {
			return observationInput{}, err
		}
		site, known := sites[e.site]
		// Unknown versions on explicitly assigned traffic remain inconsistent
		// input. A different registered release has its own observation scope.
		unknownSnapshot := e.experiment == w.Experiment && e.snapshot != w.Snapshot && !otherSnapshots[e.snapshot]
		if !unknownSnapshot && !inWindowScope(w, sites, e.site, e.host, e.experiment, e.snapshot) {
			continue
		}
		if err := enc.Encode([]any{e.id, e.digest, e.classID, e.offered}); err != nil {
			return observationInput{}, err
		}
		files[e.fileID]++
		if e.ingested > out.Quality.LastIngest {
			out.Quality.LastIngest = e.ingested
		}
		if e.origin != "external" {
			continue
		}
		if e.classID == 0 {
			out.Quality.Pending++
		}
		if expected := events.ObservationRepresentation(e.route); expected != "" && expected != e.representation {
			out.Quality.Inconsistent++
			continue
		}
		if e.classID == 0 {
			continue
		}
		if !Verified(e.confidence) || e.provider == "" || e.agent == "" || e.purpose == "internal_test" {
			continue
		}
		if !slices.Contains(Purposes, e.purpose) {
			e.purpose = "unknown"
		}
		ak := [2]string{e.provider, e.agent}
		a := agents[ak]
		if a == nil {
			a = &Agent{Provider: e.provider, ID: e.agent, ProviderName: e.providerName, Name: e.agentName, Purpose: e.purpose, First: e.ts + "Z", Gateway: []Gateway{}}
			agents[ak] = a
		}
		a.Last = e.ts + "Z"
		if !slices.Contains(a.Methods, e.verification) {
			a.Methods = append(a.Methods, e.verification)
		}
		success := e.method == "GET" && e.status == 200 && e.bytes > 0
		if e.route == "c4c_manifest" {
			if !slices.Contains(GatewayPaths, e.path) || !known || e.host != site.AgentHostname || e.page != "" || e.treatment != "" || e.snapshot != w.Snapshot || e.experiment != w.Experiment {
				out.Quality.Inconsistent++
				continue
			}
			key := [4]string{e.site, e.provider, e.agent, e.path}
			d := discovery[key]
			if d == nil {
				d = &Gateway{Site: e.site, Provider: e.provider, Agent: e.agent, Path: e.path}
				discovery[key] = d
			}
			d.Attempts++
			if success {
				d.Deliveries++
				d.Agents = 1
			}
			continue
		}
		p, exists := pages[e.page]
		if !events.IsContentRequest("GET", e.route) || (exists && p.PageType != "article") || (e.page == "" && e.experiment == "") {
			continue
		}
		format := routeFormat(p, e.route, e.path)
		if !exists || !known || site.PublicHostname != e.host || e.site != p.SiteID || e.treatment != p.TreatmentID ||
			e.snapshot != w.Snapshot || e.experiment != w.Experiment || format == 0 || (p.TreatmentID == "base" && format != 1) {
			out.Quality.Inconsistent++
			continue
		}
		if !eligible[p.ID] || !events.IsContentRequest(e.method, e.route) {
			continue
		}
		key := pairKey{e.provider, e.agent, e.page}
		pair := pairs[key]
		if pair == nil {
			pair = &deliveredPair{key: key, site: e.site, treatment: e.treatment, purpose: e.purpose, daysSeen: map[string]bool{}}
			pairs[key] = pair
		}
		pair.attempts++
		if format > 1 {
			pair.machineAttempts++
		}
		pair.offered = pair.offered || e.offered
		if !success {
			continue
		}
		if e.purpose == "unknown" {
			out.Quality.UnknownPurpose++
		}
		pair.deliveries++
		pair.formats.add(format)
		if format > 1 {
			pair.machine++
		}
		pair.daysSeen[e.ts[:10]] = true
		pair.days.add(e.ts[:10])
		pair.timeRange.add(e.ts + "Z")
	}
	if err = rows.Err(); err != nil {
		return observationInput{}, err
	}
	if err = rows.Close(); err != nil {
		return observationInput{}, err
	}
	duplicates, err := windowDuplicates(ctx, db, w, sites)
	if err != nil {
		return observationInput{}, err
	}
	if err = sourceQuality(ctx, db, w, files, duplicates, &out.Quality, enc); err != nil {
		return observationInput{}, err
	}
	out.Safety, err = readSafety(ctx, db, w)
	if err != nil {
		return observationInput{}, err
	}
	if err = enc.Encode(out.Safety); err != nil {
		return observationInput{}, err
	}
	out.Input = hex.EncodeToString(h.Sum(nil))
	summarize(&out, assigned, len(eligible), pairs, agents, discovery)
	return observationInput{out, pairs}, nil
}

func Verified(confidence string) bool {
	return confidence == "CRYPTOGRAPHIC" || confidence == "VERIFIED_CIDR" || confidence == "VERIFIED_DNS"
}

func routeFormat(page corpus.Page, route, path string) int {
	switch route {
	case "content_html":
		if path == page.CanonicalPath {
			return 1
		}
	case "content_markdown":
		if path == "/machine/"+page.ID+".md" && page.Artifacts["markdown"] != "" {
			return 2
		}
	case "content_json":
		if path == "/machine/"+page.ID+".json" && page.Artifacts["json"] != "" {
			return 3
		}
	case "evidence_api":
		if path == "/api/evidence/"+page.ID+".json" && page.Artifacts["evidence"] != "" {
			return 4
		}
	}
	return 0
}

func siblingSnapshots(ctx context.Context, db Reader, w Window) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT version FROM content_snapshots WHERE experiment_id=? AND version<>?`, w.Experiment, w.Snapshot)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	versions := map[string]bool{}
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			return nil, err
		}
		versions[version] = true
	}
	return versions, rows.Err()
}

// Scope uses the pinned content snapshot and the explicit experiment when
// present. Untagged events also need a registered host for the given site.
func inWindowScope(w Window, sites map[string]corpus.ManifestSite, siteID, host, experiment, snapshot string) bool {
	if snapshot != w.Snapshot {
		return false
	}
	if experiment != "" {
		return experiment == w.Experiment
	}
	site, known := sites[siteID]
	return known && (host == site.PublicHostname || host == site.AgentHostname)
}

func windowDuplicates(ctx context.Context, db Reader, w Window, sites map[string]corpus.ManifestSite) (map[int]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT ingestion_file_id,site_id,hostname,COALESCE(experiment_id,''),content_snapshot_version
		FROM ingestion_duplicates WHERE timestamp_utc>=? AND timestamp_utc<?`, TimeKey(w.Start), TimeKey(w.End))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[int]int{}
	for rows.Next() {
		var id int
		var site, host, experiment, snapshot string
		if err := rows.Scan(&id, &site, &host, &experiment, &snapshot); err != nil {
			return nil, err
		}
		if inWindowScope(w, sites, site, host, experiment, snapshot) {
			counts[id]++
		}
	}
	return counts, rows.Err()
}

func sourceQuality(ctx context.Context, db Reader, w Window, files, duplicates map[int]int, q *Quality, enc *json.Encoder) error {
	rows, err := db.QueryContext(ctx, `SELECT f.id,f.lines_seen,f.events_inserted,f.duplicates_seen,f.dead_lettered,f.collisions_seen,f.eof_seen,
		COALESCE(r.status,''),COALESCE(r.last_checked_at,''),COALESCE(r.lines_seen,-1),COALESCE(r.events_inserted,-1),COALESCE(r.duplicates_seen,-1),COALESCE(r.dead_lettered,-1),COALESCE(r.collisions_seen,-1),
		(SELECT COUNT(*) FROM ingestion_dead_letters d WHERE d.ingestion_file_id=f.id AND d.resolved_at IS NULL),
		(SELECT COUNT(*) FROM ingestion_duplicates dup WHERE dup.ingestion_file_id=f.id)
		FROM ingestion_files f LEFT JOIN ingestion_reconciliations r ON r.ingestion_file_id=f.id ORDER BY f.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, lines, inserted, dups, dead, coll, eof, rl, ri, rd, rx, rc, open, attributed int
		var status, checked string
		if err = rows.Scan(&id, &lines, &inserted, &dups, &dead, &coll, &eof, &status, &checked, &rl, &ri, &rd, &rx, &rc, &open, &attributed); err != nil {
			return err
		}
		mismatch := status != "OK" || lines != inserted+dups+dead || lines != rl || inserted != ri || dups != rd || dead != rx || coll != rc || eof != 1 || attributed > dups
		scoped, scopedDups := files[id], duplicates[id]
		unknownDups := max(0, dups-attributed)
		if unknownDups > 0 && scoped+scopedDups == 0 && checked != "" {
			at, err := time.Parse(time.RFC3339Nano, checked)
			if err != nil {
				return err
			}
			if at.Before(w.Start) {
				unknownDups = 0
			}
		}
		// Legacy duplicates have no individual attribution. Rejected or incomplete
		// input can also lack an experiment ID when the generation is shared.
		uncertain := unknownDups > 0 || ((mismatch || open > 0) && (scoped == 0 || inserted != scoped || scopedDups != attributed))
		if scoped+scopedDups == 0 && !uncertain {
			continue
		}
		if scoped+scopedDups > 0 {
			q.Files++
		}
		if uncertain {
			q.Uncertain++
		}
		if mismatch {
			q.Mismatches++
		}
		q.Lines += scoped + scopedDups + dead
		q.Inserted += scoped
		q.Duplicates += scopedDups
		q.UnattributedDuplicates += unknownDups
		q.DeadLetters += dead
		q.Collisions += coll
		q.Unresolved += open
		if checked > q.LastCheck {
			q.LastCheck = checked
		}
		// Healthy growth outside the scope leaves the input unchanged. The physical
		// counters are still checked in full before reducing to this window's input.
		if err = enc.Encode([]any{id, scoped, scopedDups, unknownDups, dead, coll, open, mismatch, uncertain}); err != nil {
			return err
		}
	}
	return rows.Err()
}

func readSafety(ctx context.Context, db Reader, w Window) ([]SafetyInterval, error) {
	rows, err := db.QueryContext(ctx, `SELECT action,started_at,COALESCE(ended_at,'') FROM safety_action_events ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SafetyInterval{}
	for rows.Next() {
		var i SafetyInterval
		if err = rows.Scan(&i.Action, &i.Start, &i.End); err != nil {
			return nil, err
		}
		start, err := time.Parse(time.RFC3339Nano, i.Start)
		if err != nil {
			return nil, err
		}
		if !start.Before(w.End) {
			continue
		}
		if i.End != "" {
			end, err := time.Parse(time.RFC3339Nano, i.End)
			if err != nil {
				return nil, err
			}
			if !end.After(w.Start) {
				continue
			}
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func summarize(out *Observation, assigned map[[2]string]int, allAssigned int, pairs map[pairKey]*deliveredPair, agents map[[2]string]*Agent, discovery map[[4]string]*Gateway) {
	sets := map[sliceKey]*metricSet{}
	agentSets := map[[2]string]*metricSet{}
	set := func(key sliceKey) *metricSet {
		if sets[key] == nil {
			n := assigned[[2]string{key.site, key.treatment}]
			if key.site == "" && key.treatment == "" {
				n = allAssigned
			}
			sets[key] = newSet(key, n)
		}
		return sets[key]
	}
	for _, p := range pairs {
		if p.deliveries == 0 {
			continue
		}
		for _, k := range []sliceKey{{}, {site: p.site}, {treatment: p.treatment}, {site: p.site, treatment: p.treatment},
			{site: p.site, purpose: p.purpose}, {site: p.site, treatment: p.treatment, purpose: p.purpose}} {
			set(k).add(p)
		}
		ak := [2]string{p.key.provider, p.key.agent}
		if agentSets[ak] == nil {
			agentSets[ak] = newSet(sliceKey{}, allAssigned)
		}
		agentSets[ak].add(p)
	}
	out.Total = set(sliceKey{}).result()
	for _, t := range Treatments {
		out.ByTreatment = append(out.ByTreatment, set(sliceKey{treatment: t}).result())
	}
	reach := SiteReach{}
	for _, site := range out.Sites {
		s := set(sliceKey{site: site.ID}).result()
		out.BySite = append(out.BySite, s)
		if s.Coverage.Numerator > 0 {
			reach.ReachedSites++
		}
		if s.Machine.Numerator > 0 {
			reach.MachineTrafficSites++
		}
		for _, t := range Treatments {
			out.Packages = append(out.Packages, set(sliceKey{site: site.ID, treatment: t}).result())
		}
		purposes := Purposes
		if sets[sliceKey{site: site.ID, purpose: "unknown"}] != nil {
			purposes = append(slices.Clone(purposes), "unknown")
		}
		for _, purpose := range purposes {
			out.Purposes = append(out.Purposes, set(sliceKey{site: site.ID, purpose: purpose}).result())
			for _, t := range Treatments {
				out.PurposePackages = append(out.PurposePackages, set(sliceKey{site: site.ID, treatment: t, purpose: purpose}).result())
			}
		}
		for _, path := range GatewayPaths {
			sum := Gateway{Site: site.ID, Path: path}
			for _, d := range discovery {
				if d.Site != site.ID || d.Path != path {
					continue
				}
				sum.Attempts += d.Attempts
				sum.Deliveries += d.Deliveries
				sum.Agents += d.Agents
				out.GatewayAgents = append(out.GatewayAgents, *d)
			}
			out.Gateway = append(out.Gateway, sum)
		}
	}
	slices.SortFunc(out.GatewayAgents, func(a, b Gateway) int {
		return strings.Compare(a.Site+"\x00"+a.Provider+"\x00"+a.Agent+"\x00"+a.Path, b.Site+"\x00"+b.Provider+"\x00"+b.Agent+"\x00"+b.Path)
	})
	if out.Protocol == PreviousProtocol {
		out.LegacyDomainReach = &LegacyDomainReach{Domains: reach.ReachedSites, MachineDomains: reach.MachineTrafficSites}
	} else {
		out.SiteReach = &reach
	}
	for _, d := range out.GatewayAgents {
		a := agents[[2]string{d.Provider, d.Agent}]
		a.Gateway = append(a.Gateway, d)
	}
	for key, a := range agents {
		m := agentSets[key]
		if m == nil {
			m = newSet(sliceKey{}, allAssigned)
		}
		a.Metrics = m.result()
		slices.Sort(a.Methods)
		out.Agents = append(out.Agents, *a)
	}
	slices.SortFunc(out.Agents, func(a, b Agent) int { return strings.Compare(a.Provider+"\x00"+a.ID, b.Provider+"\x00"+b.ID) })
}

// SelectedRun is the calculation used by the default read paths.
func (w Window) SelectedRun() int64 {
	if w.FrozenRun != 0 {
		return w.FrozenRun
	}
	return w.ActiveRun
}

func ReadObservation(ctx context.Context, db Reader, w Window) (Observation, error) {
	return ReadObservationRun(ctx, db, w, w.SelectedRun())
}

// ReadObservationRun reads a completed calculation from the given window's history.
func ReadObservationRun(ctx context.Context, db Reader, w Window, run int64) (Observation, error) {
	var obs Observation
	var raw string
	err := db.QueryRowContext(ctx, `SELECT o.payload_json FROM aggregation_runs r JOIN observation_results o ON o.run_id=r.id
		WHERE r.window_id=? AND r.version=? AND r.classifier_version=? AND r.registry_version=? AND r.status='COMPLETED' AND r.id=?`,
		w.ID, w.Version, w.Classifier, w.Registry, run).Scan(&raw)
	if err != nil {
		return obs, err
	}
	if err = json.Unmarshal([]byte(raw), &obs); err != nil {
		return obs, err
	}
	if !((obs.Protocol == Protocol && obs.SiteReach != nil && obs.LegacyDomainReach == nil) ||
		(obs.Protocol == PreviousProtocol && obs.LegacyDomainReach != nil && obs.SiteReach == nil)) {
		return obs, errors.New("observation reach fields do not match protocol")
	}
	obs.Window = w
	return obs, nil
}

func Run(ctx context.Context, db *sql.DB, windowID string) (Result, error) {
	w, err := ReadWindow(ctx, db, windowID)
	if err != nil {
		return Result{}, err
	}
	if w.Version != Version {
		return runLegacy(ctx, db, windowID)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE aggregation_runs SET id=id WHERE 0"); err != nil {
		return Result{}, err
	}
	w, err = ReadWindow(ctx, tx, windowID)
	if err != nil {
		return Result{}, err
	}
	if w.FrozenRun != 0 {
		o, err := ReadObservation(ctx, tx, w)
		if err != nil {
			return Result{}, err
		}
		return observationResult(o), tx.Commit()
	}
	input, err := collect(ctx, tx, w)
	if err != nil {
		return Result{}, err
	}
	o := input.observation
	var prior int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM aggregation_runs WHERE window_id=? AND version=? AND input_watermark=? AND status='COMPLETED'`, w.ID, w.Version, o.Input).Scan(&prior)
	if err == nil {
		o.RunID = prior
		return activateObservation(ctx, tx, o)
	}
	if err != sql.ErrNoRows {
		return Result{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := tx.ExecContext(ctx, `INSERT INTO aggregation_runs(aggregation_type,window_id,window_start,window_end,classifier_version,registry_version,input_watermark,started_at,completed_at,status,version)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, "provider_page", w.ID, w.Start.Format(time.RFC3339Nano), w.End.Format(time.RFC3339Nano), w.Classifier, w.Registry, o.Input, now, now, "COMPLETED", w.Version)
	if err != nil {
		return Result{}, err
	}
	o.RunID, err = res.LastInsertId()
	if err != nil {
		return Result{}, err
	}
	o.CompletedAt = now
	o.Window.ActiveRun = o.RunID
	for _, p := range input.pairs {
		if p.deliveries == 0 {
			continue
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO provider_page_observations(window_id,provider_id,agent_id,page_id,treatment_id,first_seen_at,last_seen_at,
			request_count,content_request_count,machine_rep_request_count,distinct_active_days,machine_rep_seen,gateway_seen,offer_seen,aggregation_run_id)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, w.ID, p.key.provider, p.key.agent, p.key.page, p.treatment, p.timeRange.first, p.timeRange.last, p.deliveries, p.attempts, p.machineAttempts, len(p.daysSeen), p.machine > 0, false, p.offered, o.RunID)
		if err != nil {
			return Result{}, err
		}
	}
	for _, m := range o.Packages {
		_, err = tx.ExecContext(ctx, `INSERT INTO experiment_summary(window_id,site_id,treatment_id,provider_page_observations,reached_pages,request_count,machine_pairs,aggregation_run_id)
			VALUES(?,?,?,?,?,?,?,?)`, w.ID, m.Site, m.Treatment, m.Pairs, m.Coverage.Numerator, m.Deliveries, m.Machine.Numerator, o.RunID)
		if err != nil {
			return Result{}, err
		}
	}
	for _, m := range o.BySite {
		_, err = tx.ExecContext(ctx, `INSERT INTO site_summary(window_id,site_id,provider_agents,provider_page_observations,reached_pages,machine_representation_pairs,requests,aggregation_run_id)
			VALUES(?,?,?,?,?,?,?,?)`, w.ID, m.Site, m.Agents, m.Pairs, m.Coverage.Numerator, m.Machine.Numerator, m.Deliveries, o.RunID)
		if err != nil {
			return Result{}, err
		}
	}
	for _, d := range o.GatewayAgents {
		_, err = tx.ExecContext(ctx, `INSERT INTO observation_gateway(run_id,site_id,provider_id,agent_id,path,attempts,deliveries) VALUES(?,?,?,?,?,?,?)`,
			o.RunID, d.Site, d.Provider, d.Agent, d.Path, d.Attempts, d.Deliveries)
		if err != nil {
			return Result{}, err
		}
	}
	body, err := json.Marshal(o)
	if err != nil {
		return Result{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO observation_results(run_id,payload_json) VALUES(?,?)`, o.RunID, string(body)); err != nil {
		return Result{}, err
	}
	return activateObservation(ctx, tx, o)
}

func activateObservation(ctx context.Context, tx *sql.Tx, o Observation) (Result, error) {
	if _, err := tx.ExecContext(ctx, `UPDATE observation_windows SET active_run_id=? WHERE id=? AND active_run_id IS NOT ?`, o.RunID, o.Window.ID, o.RunID); err != nil {
		return Result{}, err
	}
	return observationResult(o), tx.Commit()
}

func observationResult(o Observation) Result {
	r := Result{RunID: o.RunID, WindowID: o.Window.ID, InputWatermark: o.Input, ProviderPageObservations: o.Total.Pairs}
	if o.Total.Machine.Value != nil {
		r.MachineAdoption = *o.Total.Machine.Value
	}
	if o.Total.Returns.Value != nil {
		r.RepeatProviderPageRate = *o.Total.Returns.Value
	}
	return r
}

func Seal(ctx context.Context, db *sql.DB, windowID string, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE observation_windows SET id=id WHERE 0"); err != nil {
		return err
	}
	w, err := ReadWindow(ctx, tx, windowID)
	if err != nil {
		return err
	}
	if w.Status == "FROZEN" && w.FrozenRun > 0 {
		return tx.Commit()
	}
	if w.Status != "PREPARED" && w.Status != "RUNNING" {
		return fmt.Errorf("window %s cannot be frozen from %s", w.ID, w.Status)
	}
	if now.Before(w.End) {
		return errors.New("observation period has not ended")
	}
	latest, err := ReadObservation(ctx, tx, w)
	if err != nil {
		return fmt.Errorf("freeze requires a completed calculation: %w", err)
	}
	input, err := collect(ctx, tx, w)
	if err != nil {
		return err
	}
	if input.observation.Input != latest.Input {
		return errors.New("window input changed after aggregation; aggregate again before freezing")
	}
	_, err = tx.ExecContext(ctx, `UPDATE observation_windows SET status='FROZEN',frozen_at=?,frozen_run_id=? WHERE id=?`, now.UTC().Format(time.RFC3339Nano), latest.RunID, w.ID)
	if err != nil {
		return err
	}
	return tx.Commit()
}
