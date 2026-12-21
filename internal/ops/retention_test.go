package ops

import (
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/store"
)

func TestRetentionArchivesSanitizedFactsAndPurgesPrivate(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(filepath.Join(t.TempDir(), "test.db"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = s.DB.Exec(`INSERT INTO ingestion_files(id,device_id,inode,generation,path,first_seen_at) VALUES(1,'d','i',0,'edge.jsonl','2026-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.DB.Exec(`INSERT INTO request_facts(request_id,timestamp,ingested_at,site_id,hostname,method,http_version,path_normalized,route_class,representation,status,response_bytes,latency_ms,normalized_user_agent,traffic_origin,origin_reason,origin_policy_version,edge_policy_version,content_snapshot_version,endpoint_fingerprint,fingerprint_version,key_epoch,payload_hash,ingestion_file_id,ending_byte_offset) VALUES('r1','2026-01-01T00:00:00Z','2026-01-01T00:00:01Z','site-a','a.test','GET','HTTP/2','/','content_html','html',200,10,1,'Bot','external','edge','origin.v1','edge.v1','snap.v1','fingerprint','fp.v1','2026-01','payload',1,100)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.DB.Exec(`INSERT INTO request_private(request_id,encrypted_source_ip,encryption_nonce,encryption_key_epoch,endpoint_fingerprint,fingerprint_version,key_epoch,created_at,expires_at) VALUES('r1','cipher','nonce','2026-01','fingerprint','fp.v1','2026-01','2026-01-01T00:00:00Z','2026-01-02T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	purged, err := PurgeExpiredPrivate(ctx, s.DB, time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC))
	if err != nil || purged != 1 {
		t.Fatalf("purged=%d err=%v", purged, err)
	}
	result, err := ArchiveRequestFacts(ctx, s.DB, filepath.Join(t.TempDir(), "archives"), time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC), 100)
	if err != nil {
		t.Fatal(err)
	}
	if result.RecordCount != 1 {
		t.Fatalf("archive count=%d", result.RecordCount)
	}
	f, err := os.Open(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(gz)
	_ = gz.Close()
	_ = f.Close()
	if strings.Contains(string(body), "sourceIp") || !strings.Contains(string(body), `"requestId":"r1"`) {
		t.Fatalf("unexpected archive body %s", body)
	}
	var remaining int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM request_facts`).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("remaining=%d err=%v", remaining, err)
	}
}

func TestPruneRotatedRawLogsNeverRemovesActive(t *testing.T) {
	dir := t.TempDir()
	active := filepath.Join(dir, "edge.jsonl")
	old := active + ".20260101.gz"
	other := filepath.Join(dir, "unrelated.log")
	for _, path := range []string{active, old, other} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(old, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	removed, err := PruneRotatedRawLogs(active, 7, time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || len(removed) != 1 {
		t.Fatalf("removed=%v err=%v", removed, err)
	}
	for _, path := range []string{active, other} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s removed: %v", path, err)
		}
	}
}
