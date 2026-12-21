package twins

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"
)

type ExternalSnapshot struct {
	Schema   string        `json:"schema"`
	Source   string        `json:"source"`
	State    string        `json:"state"`
	Received time.Time     `json:"receivedAt"`
	From     string        `json:"periodFrom"`
	Until    string        `json:"periodUntil"`
	Timezone string        `json:"timezone"`
	Scope    string        `json:"scope"`
	Rows     []ExternalRow `json:"rows"`
	Issue    string        `json:"issue,omitempty"`
}
type ExternalRow struct {
	URL           string    `json:"url,omitempty"`
	Site          string    `json:"site,omitempty"`
	Indexed       *bool     `json:"indexed,omitempty"`
	UserCanonical string    `json:"userCanonical,omitempty"`
	Selected      string    `json:"googleCanonical,omitempty"`
	Reason        string    `json:"reason,omitempty"`
	LastCrawl     time.Time `json:"lastCrawl,omitempty"`
	CheckedAt     time.Time `json:"checkedAt,omitempty"`
	Impressions   *int64    `json:"impressions,omitempty"`
	Clicks        *int64    `json:"clicks,omitempty"`
	Citations     *int64    `json:"citations,omitempty"`
}

func importExternal(ctx context.Context, db *sql.DB, w Window, s ExternalSnapshot) (string, error) {
	if s.Schema != "twins-external.v1" || s.Received.IsZero() {
		return "", errors.New("invalid external snapshot version or retrieval date")
	}
	if err := validateExternalPeriod(w, s); err != nil {
		return "", err
	}
	switch s.State {
	case "available", "partial", "delayed", "unavailable", "quota", "permission":
	default:
		return "", errors.New("invalid external source state")
	}
	switch s.Issue {
	case "", "quota", "permission", "delayed":
	default:
		return "", errors.New("invalid external source issue")
	}
	if (s.Scope != "url" && s.Scope != "site") || ((s.State == "unavailable" || s.State == "permission") && len(s.Rows) > 0) {
		return "", errors.New("invalid external source scope")
	}
	switch s.Source {
	case "google-inspection", "google-search", "google-generative":
		if s.Scope != "url" {
			return "", errors.New("Google input requires URL granularity")
		}
	case "bing-ai":
	default:
		return "", errors.New("unknown external source")
	}
	urls, hosts := map[string]bool{}, map[string]bool{}
	for _, p := range w.Manifest.Pages {
		if p.Variant != "" && p.Kind == "article" {
			urls[p.URL()] = true
			hosts[p.Host] = true
		}
	}
	seen := map[string]bool{}
	for _, r := range s.Rows {
		k := r.URL
		if s.Scope == "site" {
			k = r.Site
		}
		if seen[k] || s.Scope == "url" && (!urls[r.URL] || r.Site != "") || s.Scope == "site" && (!hosts[r.Site] || r.URL != "") {
			return "", errors.New("duplicate or out-of-scope external record")
		}
		seen[k] = true
		for _, n := range []*int64{r.Impressions, r.Clicks, r.Citations} {
			if n != nil && *n < 0 {
				return "", errors.New("negative external count")
			}
		}
		for _, u := range []string{r.UserCanonical, r.Selected} {
			if u == "" {
				continue
			}
			parsed, e := url.Parse(u)
			if e != nil || parsed.User != nil || parsed.Hostname() == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.RawQuery != "" || parsed.Fragment != "" {
				return "", errors.New("invalid canonical address")
			}
		}
	}
	data, err := canonicalJSON(s)
	if err != nil {
		return "", err
	}
	hash := Digest(data)
	_, err = db.ExecContext(ctx, `INSERT INTO twins_external_snapshots(window_id,payload_hash,source,received_at,payload_json) VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING`, w.ID, hash, s.Source, sqlTime(s.Received), string(data))
	return hash, err
}
func validateExternalPeriod(w Window, s ExternalSnapshot) error {
	zone, tzErr := time.LoadLocation(s.Timezone)
	if tzErr != nil || s.Timezone == "Local" {
		return errors.New("explicit source timezone required")
	}
	start, e1 := time.ParseInLocation(time.DateOnly, s.From, zone)
	end, e2 := time.ParseInLocation(time.DateOnly, s.Until, zone)
	if tzErr != nil || e1 != nil || e2 != nil || end.Before(start) {
		return errors.New("invalid external source period")
	}
	first := w.Start.In(zone).Format(time.DateOnly)
	last := w.End.Add(-time.Nanosecond).In(zone).Format(time.DateOnly)
	if s.From < first || s.Until > last || s.Until > s.Received.In(zone).Format(time.DateOnly) ||
		s.Received.Before(w.Start) || !s.Received.Before(w.End.AddDate(0, 0, 8)) {
		return errors.New("external report is outside the observation period or D35 retrieval")
	}
	return nil
}
func ImportExternal(ctx context.Context, db *sql.DB, window, file string) (string, error) {
	var s ExternalSnapshot
	if err := readJSON(file, &s); err != nil {
		return "", err
	}
	w, err := loadWindow(ctx, db, window)
	if err != nil {
		return "", err
	}
	return importExternal(ctx, db, w, s)
}
func ExternalStatus(ctx context.Context, db *sql.DB, id string) (map[string]ExternalSnapshot, error) {
	out := map[string]ExternalSnapshot{}
	for _, name := range []string{"google-inspection", "google-search", "google-generative", "bing-ai"} {
		var raw string
		err := db.QueryRowContext(ctx, `SELECT payload_json FROM twins_external_snapshots WHERE window_id=? AND source=? ORDER BY received_at DESC,json_array_length(payload_json,'$.rows') DESC,payload_hash DESC LIMIT 1`, id, name).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			out[name] = ExternalSnapshot{Source: name, State: "unavailable"}
			continue
		}
		if err != nil {
			return nil, err
		}
		var v ExternalSnapshot
		if err = json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, err
		}
		out[name] = v
	}
	return out, nil
}

type GoogleExternal struct {
	InspectionEndpoint string
	AnalyticsBase      string
	Properties         map[string]string
	Quota              int
}

// ReadGoogle records a bounded observation. Partial inspection batches resume
// from the URLs already received for the same source period.
func ReadGoogle(ctx context.Context, db *sql.DB, window string, s ExternalSnapshot, settings GoogleExternal, client *http.Client) (ExternalSnapshot, string, error) {
	w, err := loadWindow(ctx, db, window)
	if err != nil {
		return s, "", err
	}
	s.Schema, s.Scope = "twins-external.v1", "url"
	if err = validateExternalPeriod(w, s); err != nil {
		return s, "", err
	}
	var urls []string
	allow := map[string]bool{}
	properties := map[string]bool{}
	for _, p := range w.Manifest.Pages {
		if p.Variant == "" || p.Kind != "article" {
			continue
		}
		urls = append(urls, p.URL())
		allow[p.URL()] = true
		property := settings.Properties[p.Host]
		if property == "" {
			return s, "", errors.New("both climate hosts require a verified Search Console property")
		}
		properties[property] = true
	}
	slices.Sort(urls)
	s.State, s.Issue, s.Rows = "available", "", nil
	switch s.Source {
	case "google-inspection":
		prior, err := ExternalStatus(ctx, db, window)
		if err != nil {
			return s, "", err
		}
		known := map[string]bool{}
		p := prior[s.Source]
		if p.From == s.From && p.Until == s.Until && p.Timezone == s.Timezone {
			s.Rows = append(s.Rows, p.Rows...)
			for _, row := range s.Rows {
				known[row.URL] = true
			}
		}
		pending := slices.DeleteFunc(urls, func(u string) bool { return known[u] })
		if len(pending) > 0 {
			rows, state, err := InspectURLs(ctx, client, settings.InspectionEndpoint, settings.Properties, pending, settings.Quota)
			for i := range rows {
				rows[i].CheckedAt = s.Received
			}
			s.Rows = append(s.Rows, rows...)
			s.State = state
			if err != nil && state != "delayed" {
				return s, "", err
			}
			if len(s.Rows) > 0 && state != "available" {
				s.State, s.Issue = "partial", state
			}
		}
	case "google-search", "google-generative":
		keys := make([]string, 0, len(properties))
		for property := range properties {
			keys = append(keys, property)
		}
		slices.Sort(keys)
		for _, property := range keys {
			base := strings.TrimSuffix(settings.AnalyticsBase, "/")
			rows, state, err := SearchAnalytics(ctx, client, base+"/"+url.PathEscape(property)+"/searchAnalytics/query", s.From, s.Until, s.Source == "google-generative", allow)
			s.Rows = append(s.Rows, rows...)
			if err != nil && state != "delayed" {
				return s, "", err
			}
			if state != "available" {
				s.State, s.Issue = state, state
			}
		}
		if len(s.Rows) > 0 && s.State != "available" {
			s.State = "partial"
		}
	default:
		return s, "", errors.New("unsupported live external adapter")
	}
	slices.SortFunc(s.Rows, func(a, b ExternalRow) int { return strings.Compare(a.URL, b.URL) })
	hash, err := importExternal(ctx, db, w, s)
	return s, hash, err
}
func SelectedCanonical(row ExternalRow, own, other string) string {
	switch row.Selected {
	case "":
		return "unknown"
	case own:
		return "self"
	case other:
		return "twin"
	default:
		return "other"
	}
}
func CanonicalState(v1, v0 ExternalRow, url1, url0 string) string {
	a, b := SelectedCanonical(v1, url1, url0), SelectedCanonical(v0, url0, url1)
	if v1.Indexed != nil && v0.Indexed != nil && !*v1.Indexed && !*v0.Indexed {
		return "both_excluded"
	}
	if a == "unknown" || b == "unknown" {
		return "partial"
	}
	if a == "self" && b == "self" {
		return "independent"
	}
	if a == "self" && b == "twin" {
		return "v1_selected"
	}
	if a == "twin" && b == "self" {
		return "v0_selected"
	}
	if a == "other" && b == "other" && v1.Selected == v0.Selected {
		return "third_party"
	}
	return "conflict"
}

// InspectURLs reads index observations. The caller controls the authenticated
// HTTP client, property map, and bounded per-run allowance.
func InspectURLs(ctx context.Context, client *http.Client, endpoint string, properties map[string]string, urls []string, quota int) ([]ExternalRow, string, error) {
	if client == nil || quota < 1 || quota > 144 {
		return nil, "unavailable", errors.New("invalid inspection allowance")
	}
	out := []ExternalRow{}
	for _, u := range urls {
		if len(out) == quota {
			return out, "quota", nil
		}
		host, err := url.Parse(u)
		if err != nil || host.Scheme != "https" || properties[host.Hostname()] == "" {
			return out, "permission", errors.New("inspection property missing")
		}
		body, _ := json.Marshal(map[string]string{"inspectionUrl": u, "siteUrl": properties[host.Hostname()]})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return out, "unavailable", err
		}
		req.Header.Set("Content-Type", "application/json")
		response, err := client.Do(req)
		if err != nil {
			return out, "delayed", errors.New("inspection source unavailable")
		}
		var p struct {
			Result struct {
				Index struct {
					User     string `json:"userCanonical"`
					Google   string `json:"googleCanonical"`
					Last     string `json:"lastCrawlTime"`
					Verdict  string `json:"verdict"`
					Coverage string `json:"coverageState"`
				} `json:"indexStatusResult"`
			} `json:"inspectionResult"`
		}
		e := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&p)
		response.Body.Close()
		switch response.StatusCode {
		case 401, 403:
			return out, "permission", nil
		case 429:
			return out, "quota", nil
		case 200:
			if e != nil {
				return out, "delayed", errors.New("invalid inspection response")
			}
		default:
			return out, "delayed", fmt.Errorf("inspection responded with %d", response.StatusCode)
		}
		ix := p.Result.Index
		r := ExternalRow{URL: u, UserCanonical: ix.User, Selected: ix.Google, Reason: strings.TrimSpace(ix.Coverage)}
		if ix.Verdict == "PASS" || ix.Verdict == "FAIL" || ix.Verdict == "NEUTRAL" {
			indexed := ix.Verdict == "PASS"
			r.Indexed = &indexed
		}
		if ix.Last != "" {
			r.LastCrawl, err = time.Parse(time.RFC3339Nano, ix.Last)
			if err != nil {
				return out, "delayed", errors.New("invalid inspection crawl time")
			}
		}
		out = append(out, r)
	}
	return out, "available", nil
}

// SearchAnalytics reads one property for a fixed reporting interval. Filtering
// keeps unpaired pages out of the normalized result and preserves missing rows.
func SearchAnalytics(ctx context.Context, client *http.Client, endpoint, from, until string, generative bool, allow map[string]bool) ([]ExternalRow, string, error) {
	start, e1 := time.Parse(time.DateOnly, from)
	end, e2 := time.Parse(time.DateOnly, until)
	if client == nil || e1 != nil || e2 != nil || end.Before(start) || len(allow) == 0 {
		return nil, "unavailable", errors.New("invalid Search Analytics request")
	}
	input := map[string]any{"startDate": from, "endDate": until, "type": "web", "dimensions": []string{"page"}, "rowLimit": 25000, "dataState": "final"}
	if generative {
		input["scope"] = "generativeAi"
	}
	body, _ := json.Marshal(input)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, "unavailable", err
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := client.Do(req)
	if err != nil {
		return nil, "delayed", errors.New("Search Analytics source unavailable")
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case 401, 403:
		return nil, "permission", nil
	case 429:
		return nil, "quota", nil
	case 200:
	default:
		return nil, "delayed", fmt.Errorf("Search Analytics responded with %d", response.StatusCode)
	}
	var result struct {
		Rows []struct {
			Keys        []string `json:"keys"`
			Impressions int64    `json:"impressions"`
			Clicks      int64    `json:"clicks"`
		} `json:"rows"`
		Aggregation string `json:"responseAggregationType"`
	}
	if err = json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&result); err != nil || result.Aggregation != "byPage" && len(result.Rows) > 0 {
		return nil, "delayed", errors.New("invalid Search Analytics response")
	}
	out := []ExternalRow{}
	seen := map[string]bool{}
	for _, row := range result.Rows {
		if len(row.Keys) != 1 || row.Impressions < 0 || row.Clicks < 0 || seen[row.Keys[0]] {
			return nil, "delayed", errors.New("invalid or duplicate Search Analytics row")
		}
		u := row.Keys[0]
		seen[u] = true
		if allow[u] {
			out = append(out, ExternalRow{URL: u, Impressions: &row.Impressions, Clicks: &row.Clicks})
		}
	}
	if len(result.Rows) >= 25000 {
		return out, "quota", nil
	}
	return out, "available", nil
}
