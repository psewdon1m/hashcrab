package control

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/aggregate"
	"github.com/hashcrab/hashcrab/internal/classify"
)

var errInvalidQuery = errors.New("invalid control query")

const intervalHour = "1h"
const intervalDay = "24h"
const intervalWeek = "7d"
const intervalWindow = "window"

type TrafficFilter struct {
	Window     string    `json:"window"`
	Range      string    `json:"range"`
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
	Site       string    `json:"site"`
	Host       string    `json:"host"`
	Origin     string    `json:"origin"`
	Agent      string    `json:"agent"`
	Purpose    string    `json:"purpose"`
	Confidence string    `json:"confidence"`
	Route      string    `json:"route"`
	Status     string    `json:"status"`
	Limit      int       `json:"limit"`
	Page       int       `json:"page"`
}

var trafficChoices = map[string][]string{
	"range":      {intervalHour, intervalDay, intervalWeek, intervalWindow},
	"host":       {"public", "agent"},
	"origin":     {"external", "internal", "synthetic"},
	"confidence": {"verified", "CRYPTOGRAPHIC", "VERIFIED_CIDR", "VERIFIED_DNS", "CLAIMED_ONLY", "UNKNOWN", "PENDING", "INTERNAL"},
	"route":      {"content_html", "content_markdown", "content_json", "evidence_api", "c4c_manifest", "c4c_offer", "c4c_proof", "c4c_grant", "discovery_robots", "discovery_sitemap", "discovery_feed", "discovery_llms", "asset", "probe", "health", "admin", "unknown"},
}

type TrafficPoint struct {
	Time     time.Time `json:"startsAt"`
	Requests *int      `json:"requests"`
	Coverage string    `json:"coverage"`
}

type TrafficRow struct {
	Category   string `json:"category"`
	Claim      string `json:"claim,omitempty"`
	Time       string `json:"timestamp"`
	Site       string `json:"siteId"`
	Host       string `json:"host"`
	Page       string `json:"pageId,omitempty"`
	Method     string `json:"method"`
	Route      string `json:"route"`
	Agent      string `json:"agentId,omitempty"`
	Purpose    string `json:"purpose"`
	Class      string `json:"agentClass"`
	Confidence string `json:"confidence"`
	Status     int    `json:"status"`
	Bytes      int64  `json:"bytes"`
	Latency    int64  `json:"latencyMs"`
}

type TrafficTop struct {
	Site     string `json:"siteId"`
	Page     string `json:"pageId"`
	Requests int    `json:"requests"`
}

type TrafficSplit struct {
	Own         int `json:"own"`
	OwnArticles int `json:"ownArticleDeliveries"`
	Agents      int `json:"knownAgents"`
	Scanning    int `json:"likelyScanning"`
	Other       int `json:"other"`
}
type AgentSlice struct {
	Site       string `json:"site"`
	Name       string `json:"name"`
	Confidence string `json:"confidence"`
	Purpose    string `json:"role"`
	Requests   int    `json:"requests"`
	Articles   int    `json:"uniqueArticles"`
	First      string `json:"first"`
}
type Traffic struct {
	Split            TrafficSplit       `json:"breakdown"`
	Registry         string             `json:"registryVersion"`
	ReflectionSource string             `json:"reflectionRetrievedAt,omitempty"`
	ReflectionState  string             `json:"reflectionState,omitempty"`
	Agents           []AgentSlice       `json:"agentSlices"`
	Filters          TrafficFilter      `json:"filters"`
	Available        bool               `json:"sourceAvailable"`
	Coverage         string             `json:"coverage"`
	UpdatedAt        time.Time          `json:"updatedAt"`
	LastIngest       string             `json:"lastIngestAt,omitempty"`
	Step             int                `json:"stepSeconds"`
	Requests         int                `json:"requests"`
	Verified         int                `json:"verifiedRequests"`
	Claimed          int                `json:"claimedRequests"`
	Unknown          int                `json:"unknownRequests"`
	VerifiedAgents   int                `json:"verifiedAgents"`
	StatusCounts     [6]int             `json:"statusCounts"`
	ErrorRate        aggregate.Fraction `json:"errorRate"`
	Bytes            int64              `json:"responseBytes"`
	P95              *int64             `json:"p95LatencyMs"`
	Series           []TrafficPoint     `json:"series"`
	Top              []TrafficTop       `json:"topPages"`
	Rows             []TrafficRow       `json:"rows"`
}

type filterOption struct {
	Value, Label string
	Selected     bool
}
type filterField struct {
	Name, Label string
	Options     []filterOption
}

func shortToken(value string) bool {
	if len(value) > 128 {
		return false
	}
	for _, c := range value {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || strings.ContainsRune("_:-.", c) {
			continue
		}
		return false
	}
	return true
}

func parseFilters(q url.Values, w *aggregate.Window, now time.Time) (TrafficFilter, error) {
	for k, v := range q {
		switch k {
		case "window", "range", "from", "to", "site", "host", "origin", "agent", "purpose", "confidence", "route", "status", "limit", "page", "asOf":
		default:
			return TrafficFilter{}, errInvalidQuery
		}
		if len(v) != 1 {
			return TrafficFilter{}, errInvalidQuery
		}
	}
	purpose := q.Get("purpose")
	if purpose != "" && purpose != "unknown" && !slices.Contains(aggregate.Purposes, purpose) {
		return TrafficFilter{}, errInvalidQuery
	}
	for k, options := range trafficChoices {
		if v := q.Get(k); v != "" && !slices.Contains(options, v) {
			return TrafficFilter{}, errInvalidQuery
		}
	}
	for _, k := range []string{"window", "site", "agent"} {
		if !shortToken(q.Get(k)) {
			return TrafficFilter{}, errInvalidQuery
		}
	}
	status := q.Get("status")
	if status != "" && !slices.Contains([]string{"1xx", "2xx", "3xx", "4xx", "5xx"}, status) {
		if n, e := strconv.Atoi(status); e != nil || len(status) != 3 || n < 100 || n > 599 || strconv.Itoa(n) != status {
			return TrafficFilter{}, errInvalidQuery
		}
	}
	f := TrafficFilter{Window: q.Get("window"), Range: q.Get("range"), Site: q.Get("site"), Host: q.Get("host"), Origin: q.Get("origin"),
		Agent: q.Get("agent"), Purpose: purpose, Confidence: q.Get("confidence"), Route: q.Get("route"), Status: status, Limit: 50, Page: 1}
	if w != nil {
		f.Window = w.ID
	}
	now = now.UTC()
	if v := q.Get("asOf"); v != "" {
		parsed, err := time.Parse(time.RFC3339Nano, v)
		if err != nil || parsed.After(now.Add(time.Second)) {
			return f, errInvalidQuery
		}
		now = parsed.UTC()
	}
	if f.Origin == "" {
		f.Origin = "external"
	}
	for field, target := range map[string]*int{"page": &f.Page, "limit": &f.Limit} {
		if v := q.Get(field); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || (field == "limit" && n > 100) || (field == "page" && n > 1_000_000) {
				return f, errInvalidQuery
			}
			*target = n
		}
	}
	from, to := q.Get("from"), q.Get("to")
	if from != "" || to != "" {
		if f.Range != "" {
			return f, errInvalidQuery
		}
		a, e := time.Parse(time.RFC3339Nano, from)
		b, e2 := time.Parse(time.RFC3339Nano, to)
		if e != nil || e2 != nil || !a.Before(b) || b.Sub(a) > 28*24*time.Hour {
			return f, errInvalidQuery
		}
		f.From, f.To = a.UTC(), b.UTC()
		return f, nil
	}
	if f.Range == "" {
		if w != nil {
			f.Range = intervalWindow
		} else {
			f.Range = intervalDay
		}
	}
	f.To = now
	switch f.Range {
	case intervalHour:
		f.From = now.Add(-time.Hour)
	case intervalDay:
		f.From = now.Add(-24 * time.Hour)
	case intervalWeek:
		f.From = now.Add(-7 * 24 * time.Hour)
	case intervalWindow:
		if w == nil {
			return f, errInvalidQuery
		}
		f.From, f.To = w.Start, w.End
	}
	return f, nil
}

func selectWindow(ctx context.Context, db aggregate.Reader, id string) (*aggregate.Window, error) {
	if !shortToken(id) {
		return nil, errInvalidQuery
	}
	if id == "" {
		err := db.QueryRowContext(ctx, `SELECT id FROM observation_windows ORDER BY starts_at DESC,id DESC LIMIT 1`).Scan(&id)
		if err == sql.ErrNoRows {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
	}
	w, err := aggregate.ReadWindow(ctx, db, id)
	if err != nil {
		return nil, err
	}
	return &w, nil
}

const trafficCTE = `
WITH hosts AS MATERIALIZED (
	SELECT json_extract(value,'$.id') id,json_extract(value,'$.publicHostname') public,
		json_extract(value,'$.agentHostname') agent FROM json_each(?)
), selected AS (
	SELECT f.timestamp_utc ts,f.request_id id,f.ingested_at ingested,f.site_id site,
	 CASE WHEN f.hostname=hosts.agent THEN 'agent' ELSE 'public' END host,
	 CASE WHEN tr.page IS NOT NULL AND COALESCE(f.page_id,'') IN ('',tr.page) THEN tr.page
	      WHEN p.site_id=f.site_id AND NOT EXISTS (SELECT 1 FROM twins_windows w WHERE w.experiment=f.experiment_id) THEN p.id ELSE '' END page,
	 tr.kind kind, f.endpoint_fingerprint fingerprint,
	 CASE WHEN ` + classify.ProbeSQL + ` OR f.traffic_origin='internal' THEN 1 ELSE 0 END own,
	 COALESCE(CASE WHEN c.registry_version GLOB 'twins-registry.v1*' THEN COALESCE(a.agent_name,ca.agent_name) END,CASE WHEN f.normalized_user_agent='Go-http-client/1.1' AND f.route_class='indexnow_key' THEN 'Go key client (unconfirmed)' WHEN instr(lower(f.normalized_user_agent),'reflectionbot')>0 THEN 'Reflectionbot'
	 WHEN instr(lower(f.normalized_user_agent),'bot')>0 OR instr(lower(f.normalized_user_agent),'crawler')>0 THEN 'Unlisted crawler claim' ELSE '' END) claim,
	 f.method method,f.route_class route,f.status status,f.response_bytes bytes,f.latency_ms latency,
	 COALESCE(c.identity_confidence,'PENDING') confidence,
	 COALESCE(c.automation_class,'pending') class,
	 COALESCE(a.agent_id,ca.agent_id,'') agent,COALESCE(a.provider_id,ca.provider_id,c.provider_id,'') provider,
	 CASE COALESCE(a.purpose,ca.purpose,'') WHEN 'ai_search' THEN 'ai_search' WHEN 'user_triggered_fetch' THEN 'user_triggered_fetch'
	 WHEN 'ai_training' THEN 'ai_training' WHEN 'classic_search' THEN 'classic_search' WHEN 'public_archive' THEN 'public_archive' ELSE 'unknown' END purpose
	FROM request_facts f
	JOIN hosts ON hosts.id=f.site_id
	LEFT JOIN pages p ON p.id=f.page_id
	LEFT JOIN twins_routes tr ON tr.experiment=f.experiment_id AND tr.snapshot=f.content_snapshot_version
	 AND tr.site=f.site_id AND tr.host=f.hostname AND tr.path=f.path_normalized AND tr.class=f.route_class AND tr.representation=f.representation
	LEFT JOIN classification_events c ON c.request_id=f.request_id AND c.classifier_version=? AND c.registry_version=?
	LEFT JOIN registry_agents a ON a.registry_version=c.registry_version AND a.agent_id=c.agent_id AND a.provider_id=c.provider_id
	LEFT JOIN registry_agents ca ON ca.registry_version=c.registry_version AND c.identity_confidence='CLAIMED_ONLY' AND ca.agent_id=(
		SELECT r.agent_id FROM registry_agents r WHERE r.registry_version=c.registry_version AND r.agent_name=c.claimed_agent
		GROUP BY r.agent_name HAVING COUNT(*)=1)
	WHERE f.timestamp_utc>=? AND f.timestamp_utc<? AND f.traffic_origin=?
	AND (f.hostname=hosts.public OR f.hostname=hosts.agent)
	%s
), slice AS (SELECT * FROM selected WHERE %s),
 times AS (
 SELECT id,site,host,fingerprint,ts,status,
 LAG(ts) OVER (PARTITION BY site,host,fingerprint ORDER BY ts,id) previous
 FROM slice WHERE own=0 AND agent='' AND fingerprint<>''
 ), groups AS (
 SELECT id,status,site,host,fingerprint,
 SUM(CASE WHEN previous IS NULL OR unixepoch(ts)-unixepoch(previous)>10 THEN 1 ELSE 0 END)
 OVER (PARTITION BY site,host,fingerprint ORDER BY ts,id) burst FROM times
 ), runs AS (
 SELECT id,COUNT(*) OVER series size,SUM(status=404) OVER series missing
 FROM groups WINDOW series AS (PARTITION BY site,host,fingerprint,burst)
 ), filtered AS (SELECT s.*,CASE WHEN own=1 THEN 'own' WHEN agent<>'' AND confidence IN ('VERIFIED_CIDR','VERIFIED_DNS','CRYPTOGRAPHIC') THEN 'agent'
 WHEN b.size>=20 AND b.missing*10>=b.size*9 THEN 'scanning' ELSE 'other' END category
 FROM slice s LEFT JOIN runs b ON b.id=s.id)
`

type trafficQuery struct {
	cte  string
	args []any
}

func buildTrafficQuery(hosts, classifier, registry string, f TrafficFilter, w *aggregate.Window) trafficQuery {
	conditions := []string{"1=1"}
	args := []any{hosts, classifier, registry, aggregate.TimeKey(f.From), aggregate.TimeKey(f.To), f.Origin}
	var scope string
	if w != nil && w.Snapshot != "" && f.Range == intervalWindow {
		scope = "AND (f.experiment_id IS NULL OR f.experiment_id='' OR f.experiment_id=?) AND f.content_snapshot_version=?"
		args = append(args, w.Experiment, w.Snapshot)
	}
	for _, item := range []struct{ column, value string }{{"site", f.Site}, {"host", f.Host}, {"agent", f.Agent}, {"purpose", f.Purpose}, {"route", f.Route}} {
		if item.value != "" {
			conditions = append(conditions, item.column+"=?")
			args = append(args, item.value)
		}
	}
	switch f.Confidence {
	case "verified":
		conditions = append(conditions, "confidence IN ('CRYPTOGRAPHIC','VERIFIED_CIDR','VERIFIED_DNS')")
	case "":
	default:
		conditions = append(conditions, "confidence=?")
		args = append(args, f.Confidence)
	}
	if f.Status != "" {
		if strings.HasSuffix(f.Status, "xx") {
			conditions = append(conditions, "status/100=?")
			args = append(args, int(f.Status[0]-'0'))
		} else {
			n, _ := strconv.Atoi(f.Status)
			conditions = append(conditions, "status=?")
			args = append(args, n)
		}
	}
	return trafficQuery{fmt.Sprintf(trafficCTE, scope, strings.Join(conditions, " AND ")), args}
}

func (s *Server) readTraffic(ctx context.Context, q url.Values, summaryOnly bool) (Traffic, error) {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Traffic{}, err
	}
	defer tx.Rollback()
	w, err := selectWindow(ctx, tx, q.Get("window"))
	if err != nil {
		return Traffic{}, err
	}
	now := s.Now().UTC()
	f, err := parseFilters(q, w, now)
	if err != nil {
		return Traffic{}, err
	}
	var trafficWindow *aggregate.Window
	if f.Range == intervalWindow {
		trafficWindow = w
	}
	hosts, err := s.trafficHosts(ctx, tx, trafficWindow)
	if err != nil {
		return Traffic{}, err
	}
	var siteValid bool
	for _, site := range hosts {
		if f.Site == site.ID {
			siteValid = true
		}
	}
	if f.Site != "" && !siteValid {
		return Traffic{}, errInvalidQuery
	}
	registry := s.Config.Registry.Version
	classifier := classify.Version
	if trafficWindow != nil {
		registry, classifier = trafficWindow.Registry, trafficWindow.Classifier
	} else {
		err = tx.QueryRowContext(ctx, `SELECT version FROM registry_versions WHERE status='ACTIVE' ORDER BY activated_at DESC,version DESC LIMIT 1`).Scan(&registry)
		if err != nil && err != sql.ErrNoRows {
			return Traffic{}, err
		}
	}
	ds, err := jsonString(hosts)
	if err != nil {
		return Traffic{}, err
	}
	query := buildTrafficQuery(ds, classifier, registry, f, trafficWindow)
	data := Traffic{Filters: f, UpdatedAt: now, Rows: []TrafficRow{}, Top: []TrafficTop{}, Series: []TrafficPoint{}}
	data.Registry = registry
	if s.Config.IsTwins() {
		data.ReflectionState = "unavailable"
		err = tx.QueryRowContext(ctx, `SELECT retrieved_at FROM provider_registry_sources WHERE registry_version_id=? AND provider_id='reflection' AND schema_version='prefixes-json.v1'`, registry).Scan(&data.ReflectionSource)
		if err != nil && err != sql.ErrNoRows {
			return Traffic{}, err
		}
		if fetched, parseErr := time.Parse(time.RFC3339Nano, data.ReflectionSource); parseErr == nil {
			data.ReflectionState = "stale"
			if age := now.Sub(fetched); age >= 0 && age <= 7*24*time.Hour {
				data.ReflectionState = "fresh"
			}
		}
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(last_checked_at),'') FROM ingestion_reconciliations`).Scan(&data.LastIngest); err != nil {
		return Traffic{}, err
	}
	coverage, err := readTrafficCoverage(ctx, tx, s.Config.Paths.RawLog, f)
	if err != nil {
		return Traffic{}, err
	}
	if err := readTrafficStats(ctx, tx, query, &data, summaryOnly); err != nil {
		return Traffic{}, err
	}
	data.Coverage = coverageOf(coverage, f.From, f.To)
	if data.Coverage == "unobserved" && data.Requests > 0 {
		data.Coverage = "partial"
	}
	data.Available = data.Coverage != "unobserved"
	if summaryOnly {
		return data, tx.Commit()
	}
	if err := readTrafficRows(ctx, tx, query, &data); err != nil {
		return Traffic{}, err
	}
	if err := readTrafficSeries(ctx, tx, query, &data, coverage); err != nil {
		return Traffic{}, err
	}
	return data, tx.Commit()
}

func readTrafficStats(ctx context.Context, tx *sql.Tx, query trafficQuery, data *Traffic, summaryOnly bool) error {
	const verified = "confidence IN ('CRYPTOGRAPHIC','VERIFIED_CIDR','VERIFIED_DNS')"
	err := tx.QueryRowContext(ctx, query.cte+`SELECT COUNT(*),COALESCE(SUM(bytes),0),
		COALESCE(SUM(`+verified+`),0),COALESCE(SUM(confidence='CLAIMED_ONLY'),0),COALESCE(SUM(confidence='UNKNOWN'),0),
		COUNT(DISTINCT CASE WHEN `+verified+` AND provider<>'' AND agent<>'' THEN agent END),
		COALESCE(SUM(status/100=1),0),COALESCE(SUM(status/100=2),0),COALESCE(SUM(status/100=3),0),COALESCE(SUM(status/100=4),0),COALESCE(SUM(status/100=5),0)
		FROM filtered`, query.args...).Scan(&data.Requests, &data.Bytes, &data.Verified, &data.Claimed, &data.Unknown, &data.VerifiedAgents,
		&data.StatusCounts[1], &data.StatusCounts[2], &data.StatusCounts[3], &data.StatusCounts[4], &data.StatusCounts[5])
	if err != nil {
		return err
	}
	if err = readTrafficSplit(ctx, tx, query, data); err != nil {
		return err
	}
	data.ErrorRate = aggregate.Ratio(data.StatusCounts[4]+data.StatusCounts[5], data.Requests)
	if summaryOnly {
		return nil
	}
	if data.Requests > 0 {
		args := append(slices.Clone(query.args), (95*data.Requests+99)/100-1)
		var p95 int64
		if err := tx.QueryRowContext(ctx, query.cte+"SELECT latency FROM filtered ORDER BY latency LIMIT 1 OFFSET ?", args...).Scan(&p95); err != nil {
			return err
		}
		data.P95 = &p95
	}
	rows, err := tx.QueryContext(ctx, query.cte+"SELECT site,page,COUNT(*) AS n FROM filtered WHERE page<>'' GROUP BY site,page ORDER BY n DESC,site,page LIMIT 10", query.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item TrafficTop
		if err := rows.Scan(&item.Site, &item.Page, &item.Requests); err != nil {
			return err
		}
		data.Top = append(data.Top, item)
	}
	return rows.Err()
}

func readTrafficSplit(ctx context.Context, tx *sql.Tx, query trafficQuery, data *Traffic) error {
	split := &data.Split
	err := tx.QueryRowContext(ctx, query.cte+`SELECT COALESCE(SUM(category='own'),0),COALESCE(SUM(category='own' AND kind='article' AND method='GET' AND status=200 AND bytes>0 AND route='content_html' AND page<>''),0),
 COALESCE(SUM(category='agent'),0),COALESCE(SUM(category='scanning'),0),COALESCE(SUM(category='other'),0) FROM filtered`, query.args...).Scan(&split.Own, &split.OwnArticles, &split.Agents, &split.Scanning, &split.Other)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, query.cte+`SELECT site,claim,confidence,purpose,COUNT(*),COUNT(DISTINCT CASE WHEN kind='article' AND method='GET' AND status=200 AND bytes>0 AND route='content_html' THEN page END),MIN(ts)
 FROM filtered WHERE own=0 AND claim<>'' GROUP BY site,claim,confidence,purpose ORDER BY site,claim,confidence,purpose`, query.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	data.Agents = []AgentSlice{}
	for rows.Next() {
		var item AgentSlice
		if err = rows.Scan(&item.Site, &item.Name, &item.Confidence, &item.Purpose, &item.Requests, &item.Articles, &item.First); err != nil {
			return err
		}
		data.Agents = append(data.Agents, item)
	}
	return rows.Err()
}

func readTrafficRows(ctx context.Context, tx *sql.Tx, query trafficQuery, data *Traffic) error {
	args := append(slices.Clone(query.args), data.Filters.Limit, (data.Filters.Page-1)*data.Filters.Limit)
	rows, err := tx.QueryContext(ctx, query.cte+`SELECT ts,site,host,page,method,route,agent,purpose,class,confidence,status,bytes,latency,category,claim
		FROM filtered ORDER BY ts DESC,id DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item TrafficRow
		if err := rows.Scan(&item.Time, &item.Site, &item.Host, &item.Page, &item.Method, &item.Route, &item.Agent, &item.Purpose, &item.Class, &item.Confidence, &item.Status, &item.Bytes, &item.Latency, &item.Category, &item.Claim); err != nil {
			return err
		}
		item.Time += "Z"
		data.Rows = append(data.Rows, item)
	}
	return rows.Err()
}

func readTrafficSeries(ctx context.Context, tx *sql.Tx, query trafficQuery, data *Traffic, coverage []trafficCoverage) error {
	f := data.Filters
	step := time.Hour
	switch {
	case f.To.Sub(f.From) <= time.Hour:
		step = 5 * time.Minute
	case f.To.Sub(f.From) > 7*24*time.Hour:
		step = 24 * time.Hour
	}
	data.Step = int(step.Seconds())
	if !data.Available && data.Requests == 0 {
		return nil
	}
	base := f.From.Truncate(step)
	args := append(slices.Clone(query.args), base.Unix(), data.Step)
	rows, err := tx.QueryContext(ctx, query.cte+`SELECT (unixepoch(substr(ts,1,19)) - ?)/? AS bucket,COUNT(*) 
		FROM filtered GROUP BY bucket ORDER BY bucket`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for t := base; t.Before(f.To); t = t.Add(step) {
		from, to := t, t.Add(step)
		if from.Before(f.From) {
			from = f.From
		}
		if to.After(f.To) {
			to = f.To
		}
		p := TrafficPoint{Time: t, Coverage: coverageOf(coverage, from, to)}
		if p.Coverage == "observed" {
			p.Requests = new(int)
		}
		data.Series = append(data.Series, p)
	}
	for rows.Next() {
		var bucket, n int
		if err := rows.Scan(&bucket, &n); err != nil {
			return err
		}
		if bucket >= 0 && bucket < len(data.Series) {
			p := &data.Series[bucket]
			p.Requests = &n
			if p.Coverage == "unobserved" {
				p.Coverage = "partial"
			}
		}
	}
	return rows.Err()
}

type trafficCoverage struct{ start, end time.Time }

func readTrafficCoverage(ctx context.Context, db aggregate.Reader, source string, f TrafficFilter) ([]trafficCoverage, error) {
	if source == "" {
		return nil, nil
	}
	abs, err := filepath.Abs(source)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT starts_at,ends_at FROM ingestion_coverage
		WHERE source_path=? AND ends_at>? AND starts_at<? AND starts_at<ends_at ORDER BY starts_at`,
		abs, aggregate.TimeKey(f.From)+"Z", aggregate.TimeKey(f.To)+"Z")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var merged []trafficCoverage
	for rows.Next() {
		var start, end string
		if err = rows.Scan(&start, &end); err != nil {
			return nil, err
		}
		a, err := time.Parse(time.RFC3339Nano, start)
		if err != nil {
			return nil, err
		}
		b, err := time.Parse(time.RFC3339Nano, end)
		if err != nil {
			return nil, err
		}
		n := len(merged)
		if n > 0 && !a.After(merged[n-1].end) {
			if b.After(merged[n-1].end) {
				merged[n-1].end = b
			}
		} else {
			merged = append(merged, trafficCoverage{a, b})
		}
	}
	return merged, rows.Err()
}

func coverageOf(ranges []trafficCoverage, from, to time.Time) string {
	for _, r := range ranges {
		if !r.end.After(from) {
			continue
		}
		if !r.start.Before(to) {
			break
		}
		if !r.start.After(from) && !r.end.Before(to) {
			return "observed"
		}
		return "partial"
	}
	return "unobserved"
}
