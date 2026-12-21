package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/aggregate"
	"github.com/hashcrab/hashcrab/internal/report"
)

type reportLink struct{ ID, Window, Generated, Version, Hash string }
type cellLink struct{ Label, URL string }
type tableSection struct {
	Title   string
	Columns []string
	Rows    [][]cellLink
}
type healthLine struct{ Label, State, Time, Source string }

func jsonString(v any) (string, error) { body, err := json.Marshal(v); return string(body), err }

func (s *Server) trafficHosts(ctx context.Context, db aggregate.Reader, w *aggregate.Window) ([]aggregate.Site, error) {
	var hosts []aggregate.Site
	if w != nil && w.Snapshot != "" {
		var raw string
		err := db.QueryRowContext(ctx, `SELECT json_extract(manifest_json,'$.sites') FROM content_snapshots WHERE id=? AND manifest_hash=?`, w.Snapshot, w.ManifestHash).Scan(&raw)
		if err != nil {
			return nil, err
		}
		return hostsFromJSON(raw)
	}
	for _, site := range s.Config.Sites {
		hosts = append(hosts, aggregate.Site{ID: site.ID, Name: site.Name, PublicHost: site.PublicHostname, AgentHost: site.AgentHostname})
	}
	return hosts, nil
}

func hostsFromJSON(raw string) ([]aggregate.Site, error) {
	var sites []aggregate.Site
	err := json.Unmarshal([]byte(raw), &sites)
	return sites, err
}

func (s *Server) observationPage(ctx context.Context, name string, q url.Values) (PageData, error) {
	d := PageData{Active: name, Title: map[string]string{"overview": "Overview", "traffic": "HTTP traffic", "sites": "Sites and agent purposes", "providers": "Providers and agents", "experiments": "Experiment", "reports": "Reports"}[name]}
	d.Description = map[string]string{
		"overview":    "Current health, HTTP requests and article deliveries.",
		"traffic":     "Completed HTTP requests on public and agent hosts.",
		"sites":       "Article deliveries by verified agent purpose.",
		"providers":   "Verified crawler identities in the selected observation window.",
		"experiments": "Article exposure, delivered formats and Gateway discovery.",
		"reports":     "Frozen results and their versioned inputs.",
	}[name]
	if name == "reports" {
		return s.savedReports(ctx, d, q)
	}
	w, err := selectWindow(ctx, s.DB, q.Get("window"))
	if err != nil {
		return d, err
	}
	if err = s.windowOptions(ctx, &d, w); err != nil {
		return d, err
	}
	hostList, err := s.trafficHosts(ctx, s.DB, w)
	if err != nil {
		return d, err
	}
	if w != nil {
		d.Window = w
	}
	if name == "traffic" || name == "overview" {
		trafficQ := q
		if name == "overview" {
			trafficQ = url.Values{"range": {intervalDay}}
			if w != nil {
				trafficQ.Set("window", w.ID)
			}
			if q.Has("window") {
				trafficQ.Set("range", intervalWindow)
			}
		}
		t, err := s.readTraffic(ctx, trafficQ, name == "overview")
		if err != nil {
			return d, err
		}
		d.Traffic = &t
		connections := s.Connections.Read(ctx, s.Now().UTC())
		d.Connections = &connections
		if name == "traffic" {
			d.Filters = s.trafficFields(t.Filters, hostList)
			d.Prev, d.Next = trafficPages(trafficQ, t)
			return d, nil
		}
		d.Health, err = s.hostHealth(ctx, hostList)
		if err != nil {
			return d, err
		}
		d.TrafficLink = "/traffic?range=" + t.Filters.Range
		if w != nil {
			d.TrafficLink += "&window=" + url.QueryEscape(w.ID)
		}
	}
	d.Metrics = []Metric{{"Provider-page observations", "—", "No completed calculation"}}
	if w == nil {
		d.Notice = "No observation window has been prepared."
		return d, nil
	}
	if w.Version != aggregate.Version {
		d.Notice = "This window uses the historical calculation. Open Reports for stored snapshots."
		return d, nil
	}
	var o aggregate.Observation
	historical := q.Get("run") != ""
	if historical {
		run, parseErr := strconv.ParseInt(q.Get("run"), 10, 64)
		if name != "experiments" || parseErr != nil || run <= 0 || len(q["run"]) != 1 {
			return d, errInvalidQuery
		}
		o, err = aggregate.ReadObservationRun(ctx, s.DB, *w, run)
		if err != nil {
			return d, err
		}
	} else {
		o, err = aggregate.ReadObservation(ctx, s.DB, *w)
	}
	if err == sql.ErrNoRows {
		d.Notice = "No completed calculation for the selected window."
		return d, nil
	}
	if err != nil {
		return d, err
	}
	d.Observation = &o
	if name == "overview" {
		summary := o
		summary.Packages, summary.Purposes, summary.PurposePackages, summary.ByTreatment = nil, nil, nil, nil
		summary.Agents, summary.GatewayAgents = nil, nil
		d.Observation = &summary
	}
	d.Metrics = []Metric{
		{"Article coverage", formatFraction(o.Total.Coverage), "Distinct articles with a verified delivery"},
		{"Provider-page observations", strconv.Itoa(o.Total.Pairs), "Verified agent × article pairs"},
		{"Verified agents", strconv.Itoa(o.Total.Agents), "With at least one article delivery"},
		{"Machine format use", formatFraction(o.Total.Machine), "Machine and Gateway pairs"},
	}
	if historical && o.RunID != w.SelectedRun() {
		d.Notice = "Historical calculation"
	} else if w.FrozenRun == 0 {
		d.Notice = "Предварительно · Preliminary results"
	}
	if o.TestData {
		if d.Notice != "" {
			d.Notice += " · "
		}
		d.Notice += "Тестовые данные · Test data"
	}
	switch name {
	case "overview":
		now := s.Now().UTC()
		day := 0
		if !now.Before(w.Start) {
			day = min(28, int(now.Sub(w.Start)/(24*time.Hour))+1)
		}
		d.Metrics = append(d.Metrics, Metric{"Observation day", fmt.Sprintf("%d / 28", day), "UTC"})
	case "sites":
		var items = []aggregate.Metrics{}
		for _, m := range o.Purposes {
			if q.Get("treatment") != "" {
				break
			}
			items = append(items, m)
		}
		if t := q.Get("treatment"); t != "" {
			if !slices.Contains(aggregate.Treatments, t) {
				return d, errInvalidQuery
			}
			for _, m := range o.PurposePackages {
				if m.Treatment == t {
					items = append(items, m)
				}
			}
		}
		filter := filterField{Name: "treatment", Label: "Package", Options: []filterOption{{"", "All packages", q.Get("treatment") == ""}}}
		for _, t := range aggregate.Treatments {
			filter.Options = append(filter.Options, filterOption{t, t, q.Get("treatment") == t})
		}
		d.ExtraFilter = &filter
		d.Sections = append(d.Sections, metricTable("Coverage by site and purpose", o, items, true))
		d.Sections = append(d.Sections, metricTable("Site totals across purposes", o, o.BySite, false))
	case "providers":
		d.ProviderGroups = agentTables(o)
		if len(d.ProviderGroups) == 0 {
			d.Notice += " · No verified agents in this window."
		}
	case "experiments":
		if err = s.runOptions(ctx, &d, *w, o.RunID); err != nil {
			return d, err
		}
		d.Sections = append(d.Sections, metricTable("Site × package", o, o.Packages, false), metricTable("Package totals", o, o.ByTreatment, false), gatewayTable(o), thresholdTable(o))
	}
	return d, nil
}

func (s *Server) windowOptions(ctx context.Context, d *PageData, w *aggregate.Window) error {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,starts_at,status FROM observation_windows ORDER BY starts_at DESC,id DESC LIMIT 100`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, start, state string
		if err := rows.Scan(&id, &start, &state); err != nil {
			return err
		}
		d.Windows = append(d.Windows, filterOption{id, id + " · " + start + " · " + state, w != nil && w.ID == id})
	}
	return rows.Err()
}

func (s *Server) trafficFields(f TrafficFilter, sites []aggregate.Site) []filterField {
	site := filterField{Name: "site", Label: "Site", Options: []filterOption{{"", "All sites", f.Site == ""}}}
	for _, s := range sites {
		site.Options = append(site.Options, filterOption{s.ID, s.Name, f.Site == s.ID})
	}
	fields := []filterField{site}
	for _, meta := range []struct {
		name, label, chosen string
		values              []string
	}{
		{"range", "Period", f.Range, trafficChoices["range"]}, {"host", "Host type", f.Host, trafficChoices["host"]},
		{"origin", "Origin", f.Origin, trafficChoices["origin"]}, {"purpose", "Agent purpose", f.Purpose, append(slices.Clone(aggregate.Purposes), "unknown")},
		{"confidence", "Identity", f.Confidence, trafficChoices["confidence"]}, {"route", "Route class", f.Route, trafficChoices["route"]},
		{"status", "HTTP status", f.Status, []string{"1xx", "2xx", "3xx", "4xx", "5xx"}},
	} {
		field := filterField{Name: meta.name, Label: meta.label}
		if meta.name != "range" && meta.name != "origin" {
			field.Options = append(field.Options, filterOption{"", "All", meta.chosen == ""})
		}
		if meta.name == "range" && f.Window == "" {
			meta.values = meta.values[:3]
		}
		for _, v := range meta.values {
			field.Options = append(field.Options, filterOption{v, v, meta.chosen == v})
		}
		if meta.chosen != "" && !slices.Contains(meta.values, meta.chosen) {
			field.Options = append(field.Options, filterOption{meta.chosen, meta.chosen, true})
		}
		fields = append(fields, field)
	}
	return fields
}

func trafficPages(q url.Values, t Traffic) (prev, next string) {
	query := url.Values{}
	for k, v := range q {
		query[k] = slices.Clone(v)
	}
	if t.Filters.Range != "" && t.Filters.Range != intervalWindow {
		query.Set("asOf", t.Filters.To.Format(time.RFC3339Nano))
	}
	if t.Filters.Window != "" {
		query.Set("window", t.Filters.Window)
	}
	if !query.Has("range") && t.Filters.Range != "" {
		query.Set("range", t.Filters.Range)
	}
	if t.Filters.Page > 1 {
		query.Set("page", strconv.Itoa(t.Filters.Page-1))
		prev = "/traffic?" + query.Encode()
	}
	if t.Filters.Page*t.Filters.Limit < t.Requests {
		query.Set("page", strconv.Itoa(t.Filters.Page+1))
		next = "/traffic?" + query.Encode()
	}
	return prev, next
}

func stringCell(s string) cellLink { return cellLink{Label: s} }
func formatFraction(f aggregate.Fraction) string {
	if f.Value == nil {
		return "Нет базы для расчёта"
	}
	return fmt.Sprintf("%d/%d · %.1f%%", f.Numerator, f.Denominator, *f.Value*100)
}
func metricsCells(m aggregate.Metrics) []cellLink {
	machine := formatFraction(m.Machine)
	if m.Treatment == "base" {
		machine = "N/A"
	}
	return []cellLink{
		stringCell(strconv.Itoa(m.Assigned)), stringCell(formatFraction(m.Coverage)), stringCell(strconv.Itoa(m.Providers)),
		stringCell(strconv.Itoa(m.Agents)), stringCell(strconv.Itoa(m.Pairs)), stringCell(strconv.Itoa(m.Deliveries)),
		stringCell(fmt.Sprintf("%d / %d / %d / %d", m.Formats.HTML, m.Formats.Markdown, m.Formats.JSON, m.Formats.Evidence)),
		stringCell(machine), stringCell(formatFraction(m.Returns)), stringCell(formatFraction(m.RepeatCoverage)),
	}
}

var metricColumns = []string{"Assigned", "Article coverage", "Providers", "Agents", "Pairs", "Deliveries", "HTML / MD / JSON / Evidence", "Machine use", "Pair returns", "Repeat article coverage"}

func metricTable(title string, o aggregate.Observation, metrics []aggregate.Metrics, link bool) tableSection {
	t := tableSection{Title: title, Columns: append([]string{"Site", "Package", "Purpose"}, metricColumns...)}
	names := map[string]string{}
	for _, s := range o.Sites {
		names[s.ID] = s.Name
	}
	for _, m := range metrics {
		purpose := cellLink{Label: m.Purpose}
		if link {
			query := url.Values{"window": {o.Window.ID}, "range": {intervalWindow}, "site": {m.Site}, "purpose": {m.Purpose}}
			purpose.URL = "/traffic?" + query.Encode()
		}
		site := names[m.Site]
		if site == "" {
			site = "All sites"
		}
		treatment := m.Treatment
		if treatment == "" {
			treatment = "All packages"
		}
		if purpose.Label == "" {
			purpose.Label = "All purposes"
		}
		t.Rows = append(t.Rows, append([]cellLink{stringCell(site), stringCell(treatment), purpose}, metricsCells(m)...))
	}
	return t
}

func gatewayTable(o aggregate.Observation) tableSection {
	t := tableSection{Title: "Gateway discovery", Columns: []string{"Site", "Agent", "Path", "Attempts", "Delivered", "Agents with delivery"}}
	for _, g := range append(slices.Clone(o.Gateway), o.GatewayAgents...) {
		agent := g.Agent
		if agent == "" {
			agent = "All agents"
		}
		t.Rows = append(t.Rows, []cellLink{stringCell(g.Site), stringCell(agent), stringCell(g.Path), stringCell(strconv.Itoa(g.Attempts)), stringCell(strconv.Itoa(g.Deliveries)), stringCell(strconv.Itoa(g.Agents))})
	}
	return t
}

func thresholdTable(o aggregate.Observation) tableSection {
	t := tableSection{Title: "Window sufficiency", Columns: []string{"Criterion", "Count", "Threshold", "State"}}
	if o.Protocol == aggregate.Protocol {
		t.Title = "Window sufficiency · 3 content sites on 1 domain"
	}
	for _, threshold := range report.Evaluate(o) {
		state := "Pending"
		if threshold.Passed {
			state = "Met"
		}
		t.Rows = append(t.Rows, []cellLink{stringCell(threshold.Code), stringCell(strconv.Itoa(threshold.Actual)), stringCell(strconv.Itoa(threshold.Minimum)), stringCell(state)})
	}
	return t
}

func agentTables(o aggregate.Observation) []tableSection {
	var tables []tableSection
	lastProvider := ""
	for _, a := range o.Agents {
		q := url.Values{"window": {o.Window.ID}, "range": {intervalWindow}, "agent": {a.ID}}
		var gateway []string
		for _, g := range a.Gateway {
			gateway = append(gateway, fmt.Sprintf("%s %s %d/%d", g.Site, g.Path, g.Attempts, g.Deliveries))
		}
		label := a.Name
		if label == "" {
			label = a.ID
		}
		provider := a.ProviderName
		if provider == "" {
			provider = a.Provider
		}
		if a.Provider != lastProvider {
			lastProvider = a.Provider
			tables = append(tables, tableSection{Title: provider, Columns: append([]string{"Agent", "Purpose", "Verification", "First UTC", "Last UTC", "Gateway attempts / delivered"}, metricColumns...)})
		}
		t := &tables[len(tables)-1]
		t.Rows = append(t.Rows, append([]cellLink{{Label: label, URL: "/traffic?" + q.Encode()}, stringCell(a.Purpose),
			stringCell(strings.Join(a.Methods, ", ")), stringCell(a.First), stringCell(a.Last), stringCell(strings.Join(gateway, " · "))}, metricsCells(a.Metrics)...))
	}
	return tables
}

func (s *Server) hostHealth(ctx context.Context, hosts []aggregate.Site) ([]healthLine, error) {
	var results []healthLine
	for _, site := range hosts {
		for _, host := range []struct{ label, endpoint string }{{site.Name, "https://" + site.PublicHost + "/"}, {site.Name + " · Agent", "https://" + site.AgentHost + "/.well-known/c4c.json"}} {
			h := healthLine{Label: host.label, State: "Unknown", Source: "HTTPS monitor"}
			err := s.DB.QueryRowContext(ctx, `SELECT state,checked_at FROM observation_host_health WHERE endpoint=?`, host.endpoint).Scan(&h.State, &h.Time)
			if err != nil && err != sql.ErrNoRows {
				return nil, err
			}
			if h.Time != "" {
				t, err := time.Parse(time.RFC3339Nano, h.Time)
				if err != nil {
					return nil, err
				}
				if s.Now().Sub(t) > 10*time.Minute {
					h.State += " · Stale"
				}
			}
			results = append(results, h)
		}
	}
	return results, nil
}

func (s *Server) savedReports(ctx context.Context, d PageData, q url.Values) (PageData, error) {
	id := q.Get("id")
	window := q.Get("window")
	if !shortToken(id) || !shortToken(window) {
		return d, errInvalidQuery
	}
	if window != "" {
		if _, err := aggregate.ReadWindow(ctx, s.DB, window); err != nil {
			return d, err
		}
	}
	if id != "" {
		payload, err := s.reportPayload(ctx, id, window)
		if err != nil {
			return d, err
		}
		var b report.Baseline
		if err := json.Unmarshal([]byte(payload), &b); err != nil {
			return d, err
		}
		d.Report = &b
		d.ReportURL = "/api/control/v1/reports/baseline?id=" + url.QueryEscape(id)
		if b.Observation != nil {
			o := *b.Observation
			d.Observation = &o
			d.Sections = append(d.Sections, metricTable("Site × package", o, o.Packages, false), metricTable("Site × purpose", o, o.Purposes, true), gatewayTable(o), thresholdTable(o))
		}
		return d, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,observation_window_id,generated_at,analysis_version,payload_hash FROM report_snapshots
		WHERE report_type='baseline' AND (?='' OR observation_window_id=?) ORDER BY generated_at DESC,id DESC LIMIT 200`, window, window)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	for rows.Next() {
		var r reportLink
		if err := rows.Scan(&r.ID, &r.Window, &r.Generated, &r.Version, &r.Hash); err != nil {
			return d, err
		}
		d.ReportLinks = append(d.ReportLinks, r)
	}
	if len(d.ReportLinks) == 0 {
		d.Notice = "No frozen report for this selection."
	}
	return d, rows.Err()
}

func (s *Server) reportPayload(ctx context.Context, id, window string) (string, error) {
	var payload string
	err := s.DB.QueryRowContext(ctx, `SELECT payload_json FROM report_snapshots WHERE report_type='baseline'
		AND (?='' OR id=?) AND (?='' OR observation_window_id=?) ORDER BY generated_at DESC,id DESC LIMIT 1`, id, id, window, window).Scan(&payload)
	return payload, err
}

func controlStatus(err error) int {
	switch {
	case errors.Is(err, errInvalidQuery):
		return 400
	case errors.Is(err, sql.ErrNoRows):
		return 404
	default:
		return 500
	}
}

func (s *Server) runOptions(ctx context.Context, d *PageData, w aggregate.Window, selected int64) error {
	rows, err := s.DB.QueryContext(ctx, `SELECT r.id,r.completed_at FROM aggregation_runs r JOIN observation_results o ON o.run_id=r.id
		WHERE r.window_id=? AND r.version=? AND r.classifier_version=? AND r.registry_version=? AND r.status='COMPLETED'
		ORDER BY r.id DESC LIMIT 100`, w.ID, w.Version, w.Classifier, w.Registry)
	if err != nil {
		return err
	}
	defer rows.Close()
	d.RunOptions = append(d.RunOptions, filterOption{Label: "Current selection"})
	for rows.Next() {
		var id int64
		var at string
		if err = rows.Scan(&id, &at); err != nil {
			return err
		}
		label := fmt.Sprintf("Run %d · %s", id, at)
		if id == w.SelectedRun() {
			label += " · Current"
		}
		d.RunOptions = append(d.RunOptions, filterOption{Value: strconv.FormatInt(id, 10), Label: label, Selected: id == selected})
	}
	return rows.Err()
}
