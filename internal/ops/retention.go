package ops

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type ArchiveResult struct {
	ID           string    `json:"id"`
	Path         string    `json:"path"`
	ManifestPath string    `json:"manifestPath"`
	SHA256       string    `json:"sha256"`
	RecordCount  int       `json:"recordCount"`
	FirstEventAt string    `json:"firstEventAt,omitempty"`
	LastEventAt  string    `json:"lastEventAt,omitempty"`
	CutoffAt     time.Time `json:"cutoffAt"`
}

func PurgeExpiredPrivate(ctx context.Context, db *sql.DB, now time.Time) (int64, error) {
	result, err := db.ExecContext(ctx, `DELETE FROM request_private WHERE expires_at < ?`, now.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	removed, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM dns_verification_cache WHERE expires_at < ?`, now.UTC().Format(time.RFC3339Nano)); err != nil {
		return removed, err
	}
	return removed, nil
}

func ArchiveRequestFacts(ctx context.Context, db *sql.DB, archiveDir string, cutoff time.Time, batch int) (ArchiveResult, error) {
	var result ArchiveResult
	if archiveDir == "" {
		return result, fmt.Errorf("archive directory is required")
	}
	if batch <= 0 || batch > 5000 {
		batch = 1000
	}
	cutoff = cutoff.UTC()
	rows, err := db.QueryContext(ctx, `SELECT request_id,timestamp,json_object(
		'schema','request-fact-archive.v1','requestId',request_id,'timestamp',timestamp,'ingestedAt',ingested_at,
		'siteId',site_id,'pageId',page_id,'hostname',hostname,'method',method,'httpVersion',http_version,
		'pathNormalized',path_normalized,'routeClass',route_class,'representation',representation,'status',status,
		'responseBytes',response_bytes,'latencyMs',latency_ms,'normalizedUserAgent',normalized_user_agent,
		'trafficOrigin',traffic_origin,'originReason',origin_reason,'originPolicyVersion',origin_policy_version,
		'experimentId',experiment_id,'treatmentId',treatment_id,'edgePolicyVersion',edge_policy_version,
		'contentSnapshotVersion',content_snapshot_version,'endpointFingerprint',endpoint_fingerprint,
		'previousBridgeFingerprint',previous_bridge_fingerprint,'fingerprintVersion',fingerprint_version,
		'keyEpoch',key_epoch,'payloadHash',payload_hash,'ingestionFileId',ingestion_file_id,
		'endingByteOffset',ending_byte_offset) FROM request_facts WHERE timestamp < ? ORDER BY timestamp,request_id LIMIT ?`, cutoff.Format(time.RFC3339Nano), batch)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	type item struct{ id, timestamp, line string }
	items := make([]item, 0, batch)
	for rows.Next() {
		var value item
		if err := rows.Scan(&value.id, &value.timestamp, &value.line); err != nil {
			return result, err
		}
		items = append(items, value)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	if len(items) == 0 {
		return ArchiveResult{CutoffAt: cutoff}, nil
	}
	if err := os.MkdirAll(archiveDir, 0o750); err != nil {
		return result, err
	}
	id, err := randomIdentifier("facts-")
	if err != nil {
		return result, err
	}
	finalPath := filepath.Join(archiveDir, id+".jsonl.gz")
	tmp, err := os.CreateTemp(archiveDir, ".hashcrab-archive-*.tmp")
	if err != nil {
		return result, err
	}
	tmpPath := tmp.Name()
	published := false
	defer func() {
		tmp.Close()
		if !published {
			os.Remove(tmpPath)
			os.Remove(finalPath)
			os.Remove(finalPath + ".manifest.json")
		}
	}()
	h := sha256.New()
	gz := gzip.NewWriter(io.MultiWriter(tmp, h))
	gz.Name = id + ".jsonl"
	gz.ModTime = cutoff
	for _, value := range items {
		if _, err := io.WriteString(gz, value.line+"\n"); err != nil {
			return result, err
		}
	}
	if err := gz.Close(); err != nil {
		return result, err
	}
	if err := tmp.Sync(); err != nil {
		return result, err
	}
	if err := tmp.Close(); err != nil {
		return result, err
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return result, err
	}
	result = ArchiveResult{
		ID: id, Path: finalPath, ManifestPath: finalPath + ".manifest.json",
		SHA256: hex.EncodeToString(h.Sum(nil)), RecordCount: len(items),
		FirstEventAt: items[0].timestamp, LastEventAt: items[len(items)-1].timestamp, CutoffAt: cutoff,
	}
	manifestBytes, err := json.MarshalIndent(struct {
		Schema string `json:"schema"`
		ArchiveResult
	}{"request-fact-archive-manifest.v1", result}, "", "  ")
	if err != nil {
		return ArchiveResult{}, err
	}
	if err := atomicWrite(result.ManifestPath, append(manifestBytes, '\n'), 0o640); err != nil {
		return ArchiveResult{}, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return ArchiveResult{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO request_fact_archives(id,created_at,cutoff_at,path,sha256,record_count,first_event_at,last_event_at,status) VALUES(?,?,?,?,?,?,?,?,?)`,
		id, time.Now().UTC().Format(time.RFC3339Nano), cutoff.Format(time.RFC3339Nano), finalPath, result.SHA256, result.RecordCount, result.FirstEventAt, result.LastEventAt, "SEALED"); err != nil {
		return ArchiveResult{}, err
	}
	for _, value := range items {
		if _, err := tx.ExecContext(ctx, `DELETE FROM request_facts WHERE request_id=? AND timestamp < ?`, value.id, cutoff.Format(time.RFC3339Nano)); err != nil {
			return ArchiveResult{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ArchiveResult{}, err
	}
	published = true
	return result, nil
}

func PruneRotatedRawLogs(rawLogPath string, retentionDays int, now time.Time) ([]string, error) {
	if rawLogPath == "" {
		return nil, fmt.Errorf("raw log path is required")
	}
	if retentionDays <= 0 {
		return nil, fmt.Errorf("raw log retention must be positive")
	}
	dir := filepath.Dir(rawLogPath)
	base := filepath.Base(rawLogPath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	cutoff := now.UTC().Add(-time.Duration(retentionDays) * 24 * time.Hour)
	var removed []string
	for _, entry := range entries {
		if entry.IsDir() || entry.Name() == base || !strings.HasPrefix(entry.Name(), base+".") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return removed, err
		}
		if !info.ModTime().UTC().Before(cutoff) {
			continue
		}
		candidate := filepath.Join(dir, entry.Name())
		rel, err := filepath.Rel(dir, candidate)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return removed, fmt.Errorf("rotated log escaped configured directory")
		}
		if err := os.Remove(candidate); err != nil {
			return removed, err
		}
		removed = append(removed, candidate)
	}
	return removed, nil
}

func randomIdentifier(prefix string) (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(buf), nil
}
