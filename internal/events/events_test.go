package events

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func validEvent() RawEdgeEvent {
	return RawEdgeEvent{
		Schema: RawSchema, RequestID: "req-1", Timestamp: "2026-08-19T12:00:00.123Z",
		SiteID: "site-a", Hostname: "web.hashcrab.example", Method: "GET",
		HTTPVersion: "HTTP/2.0", Path: "/article/", RouteClass: "content_html",
		Representation: "html", Status: 200, ResponseBytes: 10, LatencyMS: 2,
		UserAgent: "ExampleSearchBot/1.0", SourceIP: "192.0.2.4",
		TrafficOrigin: "external", OriginReason: "public-edge",
		OriginPolicyVersion: "origin.v1", PageID: "page-1",
		ExperimentID: "exp", TreatmentID: "base", EdgePolicyVersion: "edge.v1",
		ContentSnapshotVersion: "snapshot.v1",
	}
}

func TestParseNginxNativeTimeAndLatency(t *testing.T) {
	line := []byte(`{"schema":"edge_raw_event.v1","requestId":"nginx-1","timestamp":"2026-08-19T12:00:00+00:00","siteId":"site-a","hostname":"web.hashcrab.example","method":"GET","httpVersion":"HTTP/2.0","path":"/","routeClass":"content_html","representation":"html","status":200,"responseBytes":12,"requestTimeSeconds":0.031,"userAgent":"Bot","sourceIp":"192.0.2.1","trafficOrigin":"external","originReason":"public_edge","originPolicyVersion":"origin.v1","edgePolicyVersion":"edge.v1","contentSnapshotVersion":"baseline-content.v2"}`)
	parsed, err := ParseRaw(line, 65536)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Event.LatencyMS != 31 {
		t.Fatalf("latencyMs=%d, want 31", parsed.Event.LatencyMS)
	}
}

func TestParseRaw(t *testing.T) {
	data, _ := json.Marshal(validEvent())
	parsed, err := ParseRaw(data, 64*1024)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.PayloadHash == "" || parsed.SourceIP.String() != "192.0.2.4" {
		t.Fatalf("unexpected parsed event: %+v", parsed)
	}
}

func TestParseRawRejectsNonUTCAndOversize(t *testing.T) {
	e := validEvent()
	e.Timestamp = "2026-08-19T15:00:00+03:00"
	data, _ := json.Marshal(e)
	if _, err := ParseRaw(data, 64*1024); err == nil || !strings.Contains(err.Error(), "UTC") {
		t.Fatalf("expected UTC error, got %v", err)
	}
	if _, err := ParseRaw([]byte(strings.Repeat("x", 10)), 5); err == nil {
		t.Fatal("expected size error")
	}
}

func TestZonedTwinsHostEventNormalizesClockWithoutChangingPayloadIdentity(t *testing.T) {
	event := validEvent()
	event.Schema = ZonedTwinsSchema
	event.OriginPolicyVersion = "twins-origin.v1"
	event.EdgePolicyVersion = "twins-bot-policy.v1"
	event.Timestamp = "2027-01-15T01:13:00.125+03:00"
	line, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseRaw(line, 65536)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Event.Timestamp != "2027-01-14T22:13:00.125Z" || parsed.Timestamp.Location().String() != "UTC" ||
		parsed.PayloadHash != fmt.Sprintf("%x", sha256.Sum256(line)) {
		t.Fatalf("unexpected canonical clock or source identity: %+v", parsed)
	}
	event.Timestamp = "2027-01-15T01:13:00+16:00"
	if err = event.Validate(); err == nil || !strings.Contains(err.Error(), "UTC") {
		t.Fatalf("offset outside civil timezone range was accepted: %v", err)
	}
	event.Timestamp = "2027-01-15T01:13:00+03:00"
	event.OriginPolicyVersion = "origin.v1"
	if err = event.Validate(); err == nil || !strings.Contains(err.Error(), "UNSUPPORTED_SCHEMA") {
		t.Fatalf("a different origin policy was accepted: %v", err)
	}
}

func TestContentRequest(t *testing.T) {
	if !IsContentRequest("GET", "content_markdown") {
		t.Fatal("markdown GET should be content")
	}
	if IsContentRequest("GET", "asset") || IsContentRequest("POST", "content_html") {
		t.Fatal("asset or POST must not be content request")
	}
}
