package twins

import (
	"context"
	"database/sql"
	"github.com/hashcrab/hashcrab/internal/classify"
	"slices"
)

type ChannelStats struct {
	Requests     int   `json:"requests"`
	Successful   int   `json:"successful"`
	NotModified  int   `json:"notModified"`
	ClientErrors int   `json:"clientErrors"`
	ServerErrors int   `json:"serverErrors"`
	Bytes        int64 `json:"bytes"`
	LatencyMS    int64 `json:"totalLatencyMs"`
	Results      int   `json:"mcpResults"`
}
type TrafficSlice struct {
	Variant     string `json:"variant"`
	Day         string `json:"day"`
	Provider    string `json:"provider"`
	Purpose     string `json:"purpose"`
	Hub         string `json:"hub,omitempty"`
	FirstLoads  int    `json:"firstLoads"`
	RepeatLoads int    `json:"repeatLoads"`
	ChannelStats
}
type VariantCosts struct {
	HTMLArticles         int   `json:"htmlArticles"`
	CompleteArticleUnion int   `json:"completeArticleUnion"`
	ReleaseBytes         int64 `json:"releaseBytes"`
	ChannelStats
}
type Secondary struct {
	Variants     map[string]VariantCosts            `json:"variants"`
	Channels     map[string]map[string]ChannelStats `json:"channels"`
	MCP          map[string]ChannelStats            `json:"mcp"`
	Referrals    map[string]map[string]int          `json:"referrals"`
	HTMLSlices   []TrafficSlice                     `json:"htmlSlices"`
	PairPurposes map[string][]string                `json:"pairPurposes"`
}

func (s *ChannelStats) record(method string, status int, size, latency int64, results int) {
	s.Requests++
	s.Bytes += size
	s.LatencyMS += latency
	s.Results += results
	switch {
	case method != "HEAD" && status == 200 && size > 0:
		s.Successful++
	case status == 304:
		s.NotModified++
	case status >= 400 && status <= 499:
		s.ClientErrors++
	case status >= 500:
		s.ServerErrors++
	}
}
func secondaryFacts(ctx context.Context, db queryer, w Window) (*Secondary, error) {
	out := &Secondary{Variants: map[string]VariantCosts{"v1": {}, "v0": {}}, Channels: map[string]map[string]ChannelStats{"v1": {}, "v0": {}}, MCP: map[string]ChannelStats{}, Referrals: map[string]map[string]int{"v1": {}, "v0": {}}}
	variants, sites := map[string]string{}, map[string]string{}
	for _, role := range w.Manifest.Hosts {
		if role.Variant != "" {
			variants[role.Host] = role.Variant
			sites[role.Host] = role.SiteID
		}
	}
	routes := map[[2]string]Route{}
	for _, r := range w.Manifest.Routes {
		v := variants[r.Host]
		if v == "" {
			continue
		}
		routes[[2]string{r.Host, r.Path}] = r
		costs := out.Variants[v]
		costs.ReleaseBytes += int64(r.Size)
		out.Variants[v] = costs
	}
	byID := map[string]Page{}
	for _, p := range w.Manifest.Pages {
		byID[p.ID] = p
	}
	articles := map[string]map[string]bool{"v1": {}, "v0": {}}
	html := map[string]map[string]bool{"v1": {}, "v0": {}}
	daily := map[[5]string]TrafficSlice{}
	first := map[[3]string]bool{}
	purposes := map[string]map[string]bool{}
	rows, err := db.QueryContext(ctx, `SELECT substr(f.timestamp_utc,1,10),f.hostname,f.site_id,f.path_normalized,COALESCE(f.page_id,''),f.method,f.route_class,f.representation,f.status,f.response_bytes,f.latency_ms,f.mcp_operation,f.mcp_results,f.ai_referrer,
 COALESCE(c.provider_id,''),COALESCE(c.identity_confidence,''),COALESCE(a.purpose,'')
 FROM request_facts f LEFT JOIN classification_events c ON c.request_id=f.request_id AND c.registry_version=? AND c.classifier_version=?
 LEFT JOIN registry_agents a ON a.registry_version=c.registry_version AND a.agent_id=c.agent_id AND a.provider_id=c.provider_id
 WHERE f.experiment_id=? AND f.content_snapshot_version=? AND f.edge_policy_version=? AND f.timestamp_utc>=? AND f.timestamp_utc<? AND f.traffic_origin='external' AND NOT `+classify.ProbeSQL+`
 ORDER BY f.timestamp_utc,f.request_id`, w.Registry, w.Classifier, w.Manifest.Experiment, w.Manifest.Snapshot, PolicyVersion, sqlTime(w.Start), sqlTime(w.End))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var day, host, site, path, id, method, class, rep, operation, ref, provider, confidence, purpose string
		var status, results int
		var size, latency int64
		if err = rows.Scan(&day, &host, &site, &path, &id, &method, &class, &rep, &status, &size, &latency, &operation, &results, &ref, &provider, &confidence, &purpose); err != nil {
			return nil, err
		}
		v := variants[host]
		if v == "" || sites[host] != site {
			continue
		}
		costs := out.Variants[v]
		costs.record(method, status, size, latency, results)
		out.Variants[v] = costs
		r := routes[[2]string{host, path}]
		known := r.Class != "" && routeEventClass(r.Class) == class && r.Page == id && r.Format == rep
		dynamic := v == "v1" && id == "" && ((class == "public_mcp" && path == "/mcp" && method == "POST") ||
			(class == "public_search" && path == "/api/public/v1/search") ||
			(class == "public_evidence" && path == "/api/public/v1/evidence/") ||
			(class == "indexnow_key" && path == "/indexnow-key"))
		if !known && !dynamic {
			continue
		}
		stats := out.Channels[v][class]
		stats.record(method, status, size, latency, results)
		out.Channels[v][class] = stats
		if class == "public_mcp" && operation != "" {
			agg := out.MCP[operation]
			agg.record(method, status, size, latency, results)
			out.MCP[operation] = agg
		}
		p := byID[id]
		isDelivery := method == "GET" && status == 200 && size > 0 && p.Kind == "article"
		if isDelivery && (class == "content_html" || class == "content_markdown" || class == "content_json") {
			articles[v][p.SourceID] = true
			if class == "content_html" {
				html[v][p.SourceID] = true
			}
		}
		if isDelivery && class == "content_html" && ref != "" {
			out.Referrals[v][ref]++
		}
		if class != "content_html" || p.Kind != "article" {
			continue
		}
		switch confidence {
		case "VERIFIED_CIDR", "VERIFIED_DNS":
			if purpose == "" {
				purpose = "provider_verified"
			}
		case "VERIFIED_PROVIDER":
			purpose = "provider_verified"
		case "CLAIMED_ONLY":
			purpose = "claimed_only"
			provider = ""
		default:
			purpose = "unknown"
			provider = ""
		}
		key := [5]string{day, v, provider, purpose, p.Hub}
		group := daily[key]
		group.Variant, group.Day, group.Provider, group.Purpose, group.Hub = v, day, provider, purpose, p.Hub
		group.record(method, status, size, latency, results)
		if isDelivery {
			k := [3]string{p.ID, provider, purpose}
			if first[k] {
				group.RepeatLoads++
			} else {
				group.FirstLoads++
				first[k] = true
			}
		}
		if purposes[p.SourceID] == nil {
			purposes[p.SourceID] = map[string]bool{}
		}
		purposes[p.SourceID][purpose] = true
		daily[key] = group
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for v, n := range out.Variants {
		n.HTMLArticles = len(html[v])
		n.CompleteArticleUnion = len(articles[v])
		out.Variants[v] = n
	}
	keys := make([][5]string, 0, len(daily))
	for k := range daily {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b [5]string) int { return slices.Compare(a[:], b[:]) })
	for _, k := range keys {
		out.HTMLSlices = append(out.HTMLSlices, daily[k])
	}
	out.PairPurposes = map[string][]string{}
	for source, set := range purposes {
		for purpose := range set {
			out.PairPurposes[source] = append(out.PairPurposes[source], purpose)
		}
		slices.Sort(out.PairPurposes[source])
	}
	return out, nil
}

type KeyEvidence struct {
	Visited int    `json:"verifiedVisits"`
	Last    string `json:"lastVisit,omitempty"`
}

func IndexKeyEvidence(ctx context.Context, db *sql.DB, window string) (KeyEvidence, error) {
	var result KeyEvidence
	err := db.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(MAX(f.timestamp_utc),'') FROM request_facts f
 JOIN twins_windows w ON f.experiment_id=w.experiment AND f.content_snapshot_version=w.snapshot
 JOIN classification_events c ON c.request_id=f.request_id AND c.registry_version=w.registry_version AND c.classifier_version=w.classifier_version
 WHERE w.id=? AND f.route_class='indexnow_key' AND f.traffic_origin='external' AND f.method='GET' AND f.status=200 AND f.response_bytes>0
 AND c.agent_id='microsoft:bingbot' AND c.identity_confidence IN ('VERIFIED_CIDR','VERIFIED_DNS')
 AND f.timestamp_utc>=w.starts_at AND f.timestamp_utc<w.ends_at
 AND f.timestamp_utc>=(SELECT MIN(attempted_at) FROM twins_index_queue WHERE window_id=w.id AND mode='live' AND last_status=202)`, window).Scan(&result.Visited, &result.Last)
	return result, err
}

type QueueStatus struct {
	State    string `json:"state"`
	Count    int    `json:"count"`
	Attempts int    `json:"attempts"`
}

func IndexQueueStatus(ctx context.Context, db *sql.DB, window string) ([]QueueStatus, error) {
	rows, err := db.QueryContext(ctx, `SELECT mode||': '||state,COUNT(*),SUM(attempts) FROM twins_index_queue WHERE window_id=? GROUP BY mode,state ORDER BY mode,state`, window)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []QueueStatus{}
	for rows.Next() {
		var item QueueStatus
		if err = rows.Scan(&item.State, &item.Count, &item.Attempts); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
