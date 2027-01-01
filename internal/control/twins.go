package control

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/twins"
)

var twinsNavigation = NavItem{"twins", "/twins", "SEO/GEO twins"}

type twinsPair struct {
	twins.PairResult
	Canonical                  string
	V1Inspection, V0Inspection *operatorInspection
}
type operatorInspection struct {
	Selection string
	CheckedAt time.Time
	twins.ExternalRow
}
type externalSourceView struct {
	twins.ExternalSnapshot
	Stale                          bool
	Clicks, Impressions, Citations *int64
}
type twinsPage struct {
	Report                                                             *twins.Measurement
	Pairs                                                              []twinsPair
	Windows                                                            []string
	Window, Search, Hub, Distribution, Provider, Canonical, Sort, Pair string
	Export                                                             string
	Sources                                                            map[string]externalSourceView
	Purpose                                                            string
	InspectedPairs                                                     int
	Key                                                                twins.KeyEvidence
	Queue                                                              []twins.QueueStatus
	ExternalError, QueueError                                          bool
}

func (s *Server) twinsAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	m, err := twins.Measure(r.Context(), s.DB, r.URL.Query().Get("window"))
	if errors.Is(err, sql.ErrNoRows) {
		writeJSONError(w, 404, "UNKNOWN_WINDOW", "No matching twins window")
		return
	}
	if err != nil {
		writeJSONError(w, 503, "REPORT_UNAVAILABLE", "Twins report unavailable")
		return
	}
	if r.URL.Query().Get("format") == "csv" {
		w.Header().Set("Content-Disposition", `attachment; filename="twins-coverage.csv"`)
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		_ = m.CSV(w)
		return
	}
	sources, err := twins.ExternalStatus(r.Context(), s.DB, m.Window.ID)
	if err != nil {
		writeJSONError(w, 503, "EXTERNAL_UNAVAILABLE", "External data unavailable")
		return
	}
	queue, err := twins.IndexQueueStatus(r.Context(), s.DB, m.Window.ID)
	if err != nil {
		writeJSONError(w, 503, "QUEUE_UNAVAILABLE", "IndexNow queue unavailable")
		return
	}
	key, err := twins.IndexKeyEvidence(r.Context(), s.DB, m.Window.ID)
	if err != nil {
		writeJSONError(w, 503, "QUEUE_UNAVAILABLE", "Key evidence unavailable")
		return
	}
	writeJSON(w, 200, struct {
		twins.Measurement
		External map[string]externalSourceView `json:"external"`
		Queue    []twins.QueueStatus           `json:"queue"`
		Key      twins.KeyEvidence             `json:"keyEvidence"`
	}{m, operatorSources(m.Window.Start, s.Now(), sources), queue, key})
}
func (s *Server) twinsPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	principal := principalFrom(r.Context())
	p := PageData{Title: "SEO/GEO · two editions", Description: "Paired coverage of the climate publication.", Active: "twins", Role: principal.Role, CSRF: principal.CSRF, Navigation: append(navigation(), twinsNavigation)}
	filters := r.URL.Query()
	t := &twinsPage{Window: filters.Get("window"), Search: filters.Get("q"), Hub: filters.Get("hub"), Distribution: filters.Get("coverage"), Provider: filters.Get("provider"), Purpose: filters.Get("purpose"), Canonical: filters.Get("canonical"), Sort: filters.Get("sort"), Pair: filters.Get("pair")}
	p.Twins = t
	rows, err := s.DB.QueryContext(r.Context(), "SELECT id FROM twins_windows ORDER BY starts_at DESC,id")
	if err != nil {
		http.Error(w, "Window list unavailable", 503)
		return
	}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			http.Error(w, "Window list unavailable", 503)
			return
		}
		t.Windows = append(t.Windows, id)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		http.Error(w, "Window list unavailable", 503)
		return
	}
	if t.Window == "" && len(t.Windows) > 0 {
		t.Window = t.Windows[0]
	}
	if t.Window != "" {
		m, err := twins.Measure(r.Context(), s.DB, t.Window)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			p.Notice = "No matching observation window."
		case err != nil:
			p.Notice = "Coverage is temporarily unavailable."
		default:
			t.Report = &m
			t.Export = "/api/control/v1/twins?window=" + url.QueryEscape(t.Window) + "&format=csv"
			sources, sourceErr := twins.ExternalStatus(r.Context(), s.DB, t.Window)
			t.ExternalError = sourceErr != nil
			t.Sources = operatorSources(m.Window.Start, s.Now(), sources)
			t.Queue, err = twins.IndexQueueStatus(r.Context(), s.DB, t.Window)
			t.QueueError = err != nil
			t.Key, err = twins.IndexKeyEvidence(r.Context(), s.DB, t.Window)
			t.QueueError = t.QueueError || err != nil
			external := map[string]twins.ExternalRow{}
			inspection := sources["google-inspection"]
			for _, row := range inspection.Rows {
				external[row.URL] = row
			}
			for _, pair := range m.Pairs {
				cs := twins.CanonicalState(external[pair.V1.URL], external[pair.V0.URL], pair.V1.URL, pair.V0.URL)
				entry := twinsPair{PairResult: pair, Canonical: cs}
				if row, present := external[pair.V1.URL]; present {
					entry.V1Inspection = inspectForOperator(row, pair.V1.URL, pair.V0.URL, inspection.Received)
				}
				if row, present := external[pair.V0.URL]; present {
					entry.V0Inspection = inspectForOperator(row, pair.V0.URL, pair.V1.URL, inspection.Received)
				}
				if entry.V1Inspection != nil && entry.V0Inspection != nil {
					t.InspectedPairs++
				}
				if t.Pair != "" && pair.ID != t.Pair || t.Search != "" && !strings.Contains(strings.ToLower(pair.Source+" "+pair.ID), strings.ToLower(t.Search)) || t.Hub != "" && t.Hub != pair.Hub || t.Provider != "" && pair.V1.Providers[t.Provider]+pair.V0.Providers[t.Provider] == 0 || t.Canonical != "" && t.Canonical != cs {
					continue
				}
				if t.Distribution != "" && !matchesCoverage(t.Distribution, pair) {
					continue
				}
				if t.Purpose != "" && (m.Secondary == nil || !slices.Contains(m.Secondary.PairPurposes[pair.Source], t.Purpose)) {
					continue
				}
				t.Pairs = append(t.Pairs, entry)
			}
			switch t.Sort {
			case "requests":
				sort.SliceStable(t.Pairs, func(i, j int) bool {
					return t.Pairs[i].V1.Requests+t.Pairs[i].V0.Requests > t.Pairs[j].V1.Requests+t.Pairs[j].V0.Requests
				})
			case "source":
				slices.SortStableFunc(t.Pairs, func(a, b twinsPair) int { return strings.Compare(a.Source, b.Source) })
			}
			if m.Quality.Scope == "UNOBSERVED" {
				p.Notice = "No reconciled observations for this window."
			}
			if m.Quality.Scope == "DEGRADED" {
				p.Notice = "Some inputs need reconciliation or classification."
			}
			if m.Quality.Scope != "UNOBSERVED" {
				p.Metrics = []Metric{{"V1", fmt.Sprintf("%d / %d", m.Coverage.V1, m.Coverage.Denominator), ""}, {"V0", fmt.Sprintf("%d / %d", m.Coverage.V0, m.Coverage.Denominator), ""}, {"Δ", fmt.Sprintf("%+.2f pp", m.Coverage.Delta), m.Coverage.Decision}}
			}
		}
	}
	if err = s.templates.ExecuteTemplate(w, "page.html", p); err != nil {
		http.Error(w, "Template unavailable", 500)
	}
}

func inspectForOperator(row twins.ExternalRow, own, other string, receipt time.Time) *operatorInspection {
	checked := row.CheckedAt
	if checked.IsZero() {
		checked = receipt
	}
	return &operatorInspection{Selection: twins.SelectedCanonical(row, own, other), CheckedAt: checked, ExternalRow: row}
}
func operatorSources(start, now time.Time, snapshots map[string]twins.ExternalSnapshot) map[string]externalSourceView {
	out := make(map[string]externalSourceView, len(snapshots))
	var due time.Time
	for _, day := range []int{3, 7, 14, 28, 35} {
		t := start.AddDate(0, 0, day)
		if !t.After(now) {
			due = t
		}
	}
	add := func(total **int64, n *int64) {
		if n == nil {
			return
		}
		if *total == nil {
			v := *n
			*total = &v
			return
		}
		**total += *n
	}
	for name, source := range snapshots {
		v := externalSourceView{ExternalSnapshot: source, Stale: !source.Received.IsZero() && !due.IsZero() && source.Received.Before(due)}
		for _, row := range source.Rows {
			add(&v.Clicks, row.Clicks)
			add(&v.Impressions, row.Impressions)
			add(&v.Citations, row.Citations)
		}
		out[name] = v
	}
	return out
}
func matchesCoverage(f string, p twins.PairResult) bool {
	a, b := p.V1.Requests > 0, p.V0.Requests > 0
	switch f {
	case "both":
		return a && b
	case "v1":
		return a && !b
	case "v0":
		return b && !a
	case "neither":
		return !a && !b
	}
	return false
}
