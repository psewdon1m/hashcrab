package events

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const RawSchema = "edge_raw_event.v1"
const ZonedTwinsSchema = "edge_raw_event.twins.v2"

var validRouteClasses = map[string]bool{
	"content_html": true, "content_markdown": true, "content_json": true,
	"evidence_api": true, "c4c_manifest": true, "c4c_offer": true,
	"c4c_proof": true, "c4c_grant": true, "discovery_robots": true,
	"discovery_sitemap": true, "discovery_feed": true, "discovery_llms": true,
	"asset": true, "probe": true, "health": true, "admin": true, "unknown": true,
	"public_mcp": true, "public_search": true, "public_evidence": true, "public_openapi": true,
	"indexnow_key": true,
}

var validOrigins = map[string]bool{"external": true, "internal": true, "synthetic": true}

type RawEdgeEvent struct {
	Schema                 string  `json:"schema"`
	RequestID              string  `json:"requestId"`
	Timestamp              string  `json:"timestamp"`
	SiteID                 string  `json:"siteId"`
	Hostname               string  `json:"hostname"`
	Method                 string  `json:"method"`
	HTTPVersion            string  `json:"httpVersion"`
	Path                   string  `json:"path"`
	RouteClass             string  `json:"routeClass"`
	Representation         string  `json:"representation"`
	Status                 int     `json:"status"`
	ResponseBytes          int64   `json:"responseBytes"`
	LatencyMS              int64   `json:"latencyMs"`
	RequestTimeSeconds     float64 `json:"requestTimeSeconds,omitempty"`
	UserAgent              string  `json:"userAgent"`
	SourceIP               string  `json:"sourceIp"`
	TrafficOrigin          string  `json:"trafficOrigin"`
	OriginReason           string  `json:"originReason"`
	OriginPolicyVersion    string  `json:"originPolicyVersion"`
	PageID                 string  `json:"pageId,omitempty"`
	ExperimentID           string  `json:"experimentId,omitempty"`
	TreatmentID            string  `json:"treatmentId,omitempty"`
	EdgePolicyVersion      string  `json:"edgePolicyVersion"`
	ContentSnapshotVersion string  `json:"contentSnapshotVersion"`
	MCPOperation           string  `json:"mcpOperation,omitempty"`
	MCPResults             int     `json:"mcpResults,omitempty"`
	AIReferrer             string  `json:"aiReferrer,omitempty"`
}

type Parsed struct {
	Event       RawEdgeEvent
	PayloadHash string
	Timestamp   time.Time
	SourceIP    net.IP
}

func ParseRaw(line []byte, maxBytes int) (Parsed, error) {
	if len(line) == 0 {
		return Parsed{}, errors.New("EMPTY_LINE")
	}
	if len(line) > maxBytes {
		return Parsed{}, fmt.Errorf("EVENT_TOO_LARGE: %d > %d", len(line), maxBytes)
	}
	if !utf8.Valid(line) {
		return Parsed{}, errors.New("INVALID_UTF8")
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	var event RawEdgeEvent
	if err := dec.Decode(&event); err != nil {
		return Parsed{}, fmt.Errorf("INVALID_JSON: %w", err)
	}
	if dec.More() {
		return Parsed{}, errors.New("MULTIPLE_JSON_VALUES")
	}
	if err := event.Validate(); err != nil {
		return Parsed{}, err
	}
	ts, _ := time.Parse(time.RFC3339Nano, event.Timestamp)
	ts = ts.UTC()
	if event.Schema == ZonedTwinsSchema {
		event.Timestamp = ts.Format(time.RFC3339Nano)
	}
	if event.RequestTimeSeconds > 0 {
		event.LatencyMS = int64(event.RequestTimeSeconds*1000 + 0.5)
	}
	ip := net.ParseIP(event.SourceIP)
	sum := sha256.Sum256(line)
	return Parsed{Event: event, PayloadHash: hex.EncodeToString(sum[:]), Timestamp: ts, SourceIP: ip}, nil
}

func (e RawEdgeEvent) Validate() error {
	zonedTwins := e.Schema == ZonedTwinsSchema && e.OriginPolicyVersion == "twins-origin.v1" && e.EdgePolicyVersion == "twins-bot-policy.v1"
	if e.Schema != RawSchema && !zonedTwins {
		return fmt.Errorf("UNSUPPORTED_SCHEMA: %q", e.Schema)
	}
	for name, value := range map[string]string{
		"requestId": e.RequestID, "timestamp": e.Timestamp, "siteId": e.SiteID,
		"hostname": e.Hostname, "method": e.Method, "httpVersion": e.HTTPVersion,
		"path": e.Path, "routeClass": e.RouteClass, "representation": e.Representation,
		"sourceIp": e.SourceIP, "trafficOrigin": e.TrafficOrigin,
		"originReason": e.OriginReason, "originPolicyVersion": e.OriginPolicyVersion,
		"edgePolicyVersion":      e.EdgePolicyVersion,
		"contentSnapshotVersion": e.ContentSnapshotVersion,
	} {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("MISSING_FIELD: %s", name)
		}
	}
	if len(e.RequestID) > 128 || len(e.UserAgent) > 2048 || len(e.Path) > 4096 {
		return errors.New("FIELD_TOO_LARGE")
	}
	ts, err := time.Parse(time.RFC3339Nano, e.Timestamp)
	_, offset := ts.Zone()
	if err != nil || !zonedTwins && offset != 0 || zonedTwins && (offset < -14*3600 || offset > 14*3600) {
		return errors.New("INVALID_TIMESTAMP_UTC")
	}
	if net.ParseIP(e.SourceIP) == nil {
		return errors.New("INVALID_SOURCE_IP")
	}
	if !validOrigins[e.TrafficOrigin] {
		return fmt.Errorf("INVALID_TRAFFIC_ORIGIN: %q", e.TrafficOrigin)
	}
	if !validRouteClasses[e.RouteClass] {
		return fmt.Errorf("INVALID_ROUTE_CLASS: %q", e.RouteClass)
	}
	switch e.MCPOperation {
	case "":
		if e.MCPResults != 0 {
			return errors.New("INVALID_MCP_MEASUREMENT")
		}
	case "discover", "ping", "tools-list", "publications-list", "publication-read", "evidence-search", "evidence-read", "resources-list", "resource-article", "resource-fragment", "resource-catalog", "resource-other":
		if e.RouteClass != "public_mcp" || e.MCPResults < 0 || e.MCPResults > 36 {
			return errors.New("INVALID_MCP_MEASUREMENT")
		}
	default:
		return errors.New("INVALID_MCP_MEASUREMENT")
	}
	switch e.AIReferrer {
	case "", "chatgpt", "claude", "perplexity", "gemini", "copilot":
	default:
		return errors.New("INVALID_REFERRER_CATEGORY")
	}
	if e.Status < 100 || e.Status > 599 || e.ResponseBytes < 0 || e.LatencyMS < 0 || e.RequestTimeSeconds < 0 {
		return errors.New("INVALID_HTTP_MEASUREMENT")
	}
	if !strings.HasPrefix(e.Path, "/") {
		return errors.New("INVALID_PATH")
	}
	if parsed, err := url.ParseRequestURI(e.Path); err != nil || parsed.IsAbs() {
		return errors.New("INVALID_PATH")
	}
	switch strings.ToUpper(e.Method) {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
	default:
		return errors.New("INVALID_METHOD")
	}
	return nil
}

func NormalizeUserAgent(value string) string {
	value = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, value)
	return strings.Join(strings.Fields(value), " ")
}

func NormalizePath(value string) string {
	u, err := url.ParseRequestURI(value)
	if err != nil {
		return value
	}
	if u.Path == "" {
		return "/"
	}
	return u.EscapedPath()
}

func IsContentRequest(method, routeClass string) bool {
	method = strings.ToUpper(method)
	if method != "GET" && method != "HEAD" {
		return false
	}
	switch routeClass {
	case "content_html", "content_markdown", "content_json", "evidence_api":
		return true
	default:
		return false
	}
}

// ObservationRepresentation gives the edge representation expected by article
// and discovery analytics. Evidence and both Gateway endpoints are JSON on the wire.
func ObservationRepresentation(route string) string {
	switch route {
	case "content_html":
		return "html"
	case "content_markdown":
		return "markdown"
	case "content_json", "evidence_api", "c4c_manifest":
		return "json"
	case "discovery_robots", "discovery_llms":
		return "text"
	case "discovery_sitemap", "discovery_feed":
		return "xml"
	default:
		return ""
	}
}

const UTCTimeKeyLayout = "2006-01-02T15:04:05.000000000"

// UTCTimeKey orders event instants lexically at nanosecond precision in SQLite.
func UTCTimeKey(t time.Time) string { return t.UTC().Format(UTCTimeKeyLayout) }
