package ingest

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/events"
	"github.com/hashcrab/hashcrab/internal/privacy"
)

type Ingestor struct {
	DB            *sql.DB
	Protector     *privacy.Protector
	MaxEventBytes int
	PrivateDays   int
	Now           func() time.Time
}

type Result struct {
	FileID      int64
	Generation  int
	Lines       int64
	Inserted    int64
	Duplicates  int64
	DeadLetters int64
	Collisions  int64
	Offset      int64
	PartialLine bool
}

func (i *Ingestor) RunOnce(ctx context.Context, path string) (Result, error) {
	if i.DB == nil || i.Protector == nil {
		return Result{}, errors.New("database and protector are required")
	}
	if i.MaxEventBytes <= 0 {
		i.MaxEventBytes = 64 * 1024
	}
	if i.PrivateDays <= 0 {
		i.PrivateDays = 30
	}
	if i.Now == nil {
		i.Now = time.Now
	}
	identity, err := identify(path)
	if err != nil {
		return Result{}, err
	}
	fileID, generation, offset, err := i.ensureFile(ctx, path, identity)
	if err != nil {
		return Result{}, err
	}
	file, err := os.Open(path)
	if err != nil {
		return Result{}, err
	}
	defer file.Close()
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return Result{}, err
	}
	reader := bufio.NewReaderSize(file, minInt(i.MaxEventBytes+2, 128*1024))
	result := Result{FileID: fileID, Generation: generation, Offset: offset}
	for {
		line, consumed, complete, tooLarge, rawHash, readErr := readBoundedLine(reader, i.MaxEventBytes)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return result, readErr
		}
		if consumed == 0 && errors.Is(readErr, io.EOF) {
			break
		}
		if !complete {
			result.PartialLine = true
			break
		}
		endOffset := result.Offset + consumed
		outcome, err := i.commitLine(ctx, fileID, generation, endOffset, line, tooLarge, rawHash, consumed, identity.PrefixHash, identity.PrefixBytes)
		if err != nil {
			return result, err
		}
		result.Offset = endOffset
		result.Lines++
		switch outcome {
		case "inserted":
			result.Inserted++
		case "duplicate":
			result.Duplicates++
		case "dead_letter":
			result.DeadLetters++
		case "collision":
			result.DeadLetters++
			result.Collisions++
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
	}
	eofHash := ""
	complete := !result.PartialLine
	if complete {
		eofHash, err = hashCheckpoint(file, result.Offset)
		if err != nil && !errors.Is(err, io.EOF) {
			return result, err
		}
		hasCheckpoint := err == nil
		opened, err := file.Stat()
		if err != nil {
			return result, err
		}
		active, err := os.Stat(path)
		if err != nil {
			return result, err
		}
		complete = hasCheckpoint && os.SameFile(opened, active) && active.Size() == result.Offset
	}
	if err := i.reconcile(ctx, &result, path, complete, eofHash); err != nil {
		return result, err
	}
	return result, nil
}

func (i *Ingestor) ensureFile(ctx context.Context, path string, identity fileIdentity) (int64, int, int64, error) {
	var id int64
	var generation int
	var offset int64
	var checkpointHash sql.NullString
	var checkpointBytes int64
	var prefixHash, eofHash sql.NullString
	var prefixBytes int64
	var eofSeen int
	err := i.DB.QueryRowContext(ctx, `SELECT id,generation,last_committed_offset,checkpoint_hash,checkpoint_bytes,prefix_hash,prefix_bytes,eof_seen,eof_hash FROM ingestion_files
		WHERE device_id=? AND inode=? ORDER BY generation DESC LIMIT 1`, identity.Device, identity.Inode).Scan(&id, &generation, &offset, &checkpointHash, &checkpointBytes, &prefixHash, &prefixBytes, &eofSeen, &eofHash)
	checkpointOK := false
	if err == nil && identity.Size >= offset {
		checkpointOK, err = checkpointMatches(path, offset, checkpointBytes, checkpointHash.String)
		if err != nil {
			return 0, 0, 0, err
		}
	}
	prefixOK := false
	if err == nil && identity.Size >= prefixBytes {
		prefixOK, err = rangeHashMatches(path, 0, prefixBytes, prefixHash.String)
		if err != nil {
			return 0, 0, 0, err
		}
	}
	eofOK := true
	if err == nil && eofSeen == 1 && identity.Size == offset && eofHash.String != "" {
		eofOK, err = rangeHashMatches(path, 0, identity.Size, eofHash.String)
		if err != nil {
			return 0, 0, 0, err
		}
	}
	if err == nil && identity.Size >= offset && checkpointOK && prefixOK && eofOK {
		if _, updateErr := i.DB.ExecContext(ctx, `UPDATE ingestion_files SET path=? WHERE id=?`, path, id); updateErr != nil {
			return 0, 0, 0, updateErr
		}
		return id, generation, offset, nil
	}
	if err != nil && err != sql.ErrNoRows {
		return 0, 0, 0, err
	}
	if err == nil {
		generation++
	} else {
		generation = 1
	}
	now := i.Now().UTC().Format(time.RFC3339Nano)
	res, err := i.DB.ExecContext(ctx, `INSERT INTO ingestion_files(device_id,inode,generation,path,first_seen_at) VALUES(?,?,?,?,?)`,
		identity.Device, identity.Inode, generation, path, now)
	if err != nil {
		return 0, 0, 0, err
	}
	id, err = res.LastInsertId()
	return id, generation, 0, err
}

func (i *Ingestor) commitLine(ctx context.Context, fileID int64, generation int, endOffset int64, line []byte, tooLarge bool, rawHash string, consumed int64, prefixHash string, prefixBytes int64) (string, error) {
	now := i.Now().UTC()
	tx, err := i.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if tooLarge {
		if err := insertDeadLetter(ctx, tx, fileID, endOffset, rawHash, "", "EVENT_TOO_LARGE", "event exceeds configured byte limit", now); err != nil {
			return "", err
		}
		if err := updateCursor(ctx, tx, fileID, endOffset, "dead_letter", false, rawHash, consumed, prefixHash, prefixBytes); err != nil {
			return "", err
		}
		if err := tx.Commit(); err != nil {
			return "", err
		}
		return "dead_letter", nil
	}
	parsed, parseErr := events.ParseRaw(line, i.MaxEventBytes)
	if parseErr != nil {
		if rawHash == "" {
			sum := sha256.Sum256(line)
			rawHash = hex.EncodeToString(sum[:])
		}
		code := errorCode(parseErr)
		if err := insertDeadLetter(ctx, tx, fileID, endOffset, rawHash, requestIDFromInvalid(line), code, sanitizeError(parseErr), now); err != nil {
			return "", err
		}
		if err := updateCursor(ctx, tx, fileID, endOffset, "dead_letter", false, rawHash, consumed, prefixHash, prefixBytes); err != nil {
			return "", err
		}
		if err := tx.Commit(); err != nil {
			return "", err
		}
		return "dead_letter", nil
	}
	var existingHash string
	err = tx.QueryRowContext(ctx, `SELECT payload_hash FROM request_facts WHERE request_id=?`, parsed.Event.RequestID).Scan(&existingHash)
	if err == nil {
		if existingHash == parsed.PayloadHash {
			e := parsed.Event
			_, err := tx.ExecContext(ctx, `INSERT INTO ingestion_duplicates(ingestion_file_id,ending_byte_offset,timestamp_utc,site_id,hostname,experiment_id,content_snapshot_version)
				VALUES(?,?,?,?,?,?,?)`, fileID, endOffset, events.UTCTimeKey(parsed.Timestamp), e.SiteID, e.Hostname, nullIfEmpty(e.ExperimentID), e.ContentSnapshotVersion)
			if err != nil {
				return "", err
			}
			if err := updateCursor(ctx, tx, fileID, endOffset, "duplicate", false, rawHash, consumed, prefixHash, prefixBytes); err != nil {
				return "", err
			}
			if err := tx.Commit(); err != nil {
				return "", err
			}
			return "duplicate", nil
		}
		if err := insertDeadLetter(ctx, tx, fileID, endOffset, parsed.PayloadHash, parsed.Event.RequestID, "REQUEST_ID_COLLISION", "request ID already exists with a different payload hash", now); err != nil {
			return "", err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO alerts(id,severity,code,opened_at,message,details_json)
			VALUES(?,?,?,?,?,?)`, "collision-"+parsed.Event.RequestID, "CRITICAL", "REQUEST_ID_COLLISION", now.Format(time.RFC3339Nano), "request ID collision detected", "{}"); err != nil {
			return "", err
		}
		if err := updateCursor(ctx, tx, fileID, endOffset, "dead_letter", true, rawHash, consumed, prefixHash, prefixBytes); err != nil {
			return "", err
		}
		if err := tx.Commit(); err != nil {
			return "", err
		}
		return "collision", nil
	}
	if err != sql.ErrNoRows {
		return "", err
	}
	protected, err := i.Protector.Protect(parsed.Event.RequestID, parsed.SourceIP)
	if err != nil {
		return "", err
	}
	e := parsed.Event
	_, err = tx.ExecContext(ctx, `INSERT INTO request_facts(
		request_id,timestamp,ingested_at,site_id,page_id,hostname,method,http_version,path_normalized,route_class,representation,
		status,response_bytes,latency_ms,normalized_user_agent,traffic_origin,origin_reason,origin_policy_version,experiment_id,treatment_id,
		edge_policy_version,content_snapshot_version,endpoint_fingerprint,previous_bridge_fingerprint,fingerprint_version,key_epoch,
		payload_hash,ingestion_file_id,ending_byte_offset,mcp_operation,mcp_results,ai_referrer)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.RequestID, parsed.Timestamp.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), e.SiteID, nullIfEmpty(e.PageID),
		e.Hostname, strings.ToUpper(e.Method), e.HTTPVersion, events.NormalizePath(e.Path), e.RouteClass, e.Representation,
		e.Status, e.ResponseBytes, e.LatencyMS, events.NormalizeUserAgent(e.UserAgent), e.TrafficOrigin, e.OriginReason,
		e.OriginPolicyVersion, nullIfEmpty(e.ExperimentID), nullIfEmpty(e.TreatmentID), e.EdgePolicyVersion,
		e.ContentSnapshotVersion, protected.EndpointFingerprint, nullIfEmpty(protected.PreviousBridgeFingerprint),
		protected.FingerprintVersion, protected.KeyEpoch, parsed.PayloadHash, fileID, endOffset, e.MCPOperation, e.MCPResults, e.AIReferrer)
	if err != nil {
		return "", err
	}
	expires := now.Add(time.Duration(i.PrivateDays) * 24 * time.Hour)
	_, err = tx.ExecContext(ctx, `INSERT INTO request_private(request_id,encrypted_source_ip,encryption_nonce,encryption_key_epoch,
		endpoint_fingerprint,previous_bridge_fingerprint,fingerprint_version,key_epoch,created_at,expires_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, e.RequestID, protected.Ciphertext, protected.Nonce, protected.EncryptionKeyEpoch,
		protected.EndpointFingerprint, nullIfEmpty(protected.PreviousBridgeFingerprint), protected.FingerprintVersion,
		protected.KeyEpoch, now.Format(time.RFC3339Nano), expires.Format(time.RFC3339Nano))
	if err != nil {
		return "", err
	}
	if e.ExperimentID != "" && e.PageID != "" && e.TreatmentID != "" && e.Status >= 200 && e.Status < 400 {
		_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO experiment_exposure_events(request_id,experiment_id,page_id,treatment_id,exposure_kind,exposed_at)
			VALUES(?,?,?,?,?,?)`, e.RequestID, e.ExperimentID, e.PageID, e.TreatmentID, "content_response", parsed.Timestamp.Format(time.RFC3339Nano))
		if err != nil {
			return "", err
		}
	}
	if e.ExperimentID != "" && e.PageID != "" && (e.TreatmentID == "machine" || e.TreatmentID == "gateway") &&
		e.RouteClass == "content_html" && e.Representation == "html" && strings.EqualFold(e.Method, "GET") && e.Status == 200 && e.ResponseBytes > 0 {
		_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO experiment_exposure_events(request_id,experiment_id,page_id,treatment_id,exposure_kind,exposed_at)
			VALUES(?,?,?,?,?,?)`, e.RequestID, e.ExperimentID, e.PageID, e.TreatmentID, "machine_rep_link", parsed.Timestamp.Format(time.RFC3339Nano))
		if err != nil {
			return "", err
		}
	}
	if err := updateCursor(ctx, tx, fileID, endOffset, "inserted", false, rawHash, consumed, prefixHash, prefixBytes); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return "inserted", nil
}

func updateCursor(ctx context.Context, tx *sql.Tx, fileID, endOffset int64, outcome string, collision bool, checkpointHash string, checkpointBytes int64, prefixHash string, prefixBytes int64) error {
	column := map[string]string{"inserted": "events_inserted", "duplicate": "duplicates_seen", "dead_letter": "dead_lettered"}[outcome]
	if column == "" {
		return errors.New("invalid ingestion outcome")
	}
	query := fmt.Sprintf("UPDATE ingestion_files SET last_committed_offset=?,checkpoint_hash=?,checkpoint_bytes=?,prefix_hash=?,prefix_bytes=?,eof_seen=0,eof_hash=NULL,lines_seen=lines_seen+1,%s=%s+1", column, column)
	if collision {
		query += ",collisions_seen=collisions_seen+1"
	}
	query += " WHERE id=?"
	_, err := tx.ExecContext(ctx, query, endOffset, checkpointHash, checkpointBytes, prefixHash, prefixBytes, fileID)
	return err
}

func checkpointMatches(path string, offset, checkpointBytes int64, wantHash string) (bool, error) {
	if offset == 0 || checkpointBytes == 0 || wantHash == "" {
		return true, nil
	}
	if checkpointBytes > offset {
		return false, nil
	}
	return rangeHashMatches(path, offset-checkpointBytes, checkpointBytes, wantHash)
}

func rangeHashMatches(path string, start, length int64, wantHash string) (bool, error) {
	if length == 0 {
		empty := sha256.Sum256(nil)
		return wantHash == "" || wantHash == hex.EncodeToString(empty[:]), nil
	}
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	if _, err := file.Seek(start, io.SeekStart); err != nil {
		return false, err
	}
	h := sha256.New()
	if _, err := io.CopyN(h, file, length); err != nil {
		return false, nil
	}
	return hex.EncodeToString(h.Sum(nil)) == wantHash, nil
}

func hashCheckpoint(file *os.File, offset int64) (string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.CopyN(h, file, offset); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func insertDeadLetter(ctx context.Context, tx *sql.Tx, fileID, offset int64, rawHash, requestID, code, message string, now time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO ingestion_dead_letters(ingestion_file_id,byte_offset,raw_hash,request_id,error_code,sanitized_error_message,created_at)
		VALUES(?,?,?,?,?,?,?) ON CONFLICT(ingestion_file_id,byte_offset) DO NOTHING`,
		fileID, offset, rawHash, nullIfEmpty(requestID), code, message, now.Format(time.RFC3339Nano))
	return err
}

// A short gap between two clean polls of the same log generation is
// evidence of intake coverage. A single poll cannot establish an idle interval.
const maxCoverageGap = 15 * time.Second

func (i *Ingestor) reconcile(ctx context.Context, result *Result, path string, complete bool, eofHash string) error {
	source, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	now := i.Now().UTC()
	tx, err := i.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var eof any
	if complete {
		eof = eofHash
	}
	if _, err = tx.ExecContext(ctx, `UPDATE ingestion_files SET eof_seen=?,eof_hash=COALESCE(?,eof_hash) WHERE id=?`, complete, eof, result.FileID); err != nil {
		return err
	}
	var lines, inserted, duplicates, dead, collisions int64
	var rejected bool
	err = tx.QueryRowContext(ctx, `SELECT lines_seen,events_inserted,duplicates_seen,dead_lettered,collisions_seen,
		EXISTS(SELECT 1 FROM ingestion_dead_letters WHERE ingestion_file_id=f.id AND resolved_at IS NULL)
		FROM ingestion_files f WHERE id=?`, result.FileID).Scan(&lines, &inserted, &duplicates, &dead, &collisions, &rejected)
	if err != nil {
		return err
	}
	status := "OK"
	if lines != inserted+duplicates+dead {
		status = "MISMATCH"
	}
	var prevAt, prevSource sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT last_checked_at,observed_source FROM ingestion_reconciliations WHERE ingestion_file_id=?`, result.FileID).Scan(&prevAt, &prevSource)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	var observed any
	if complete && status == "OK" && !rejected {
		observed = source
		if err = extendCoverage(ctx, tx, result.FileID, source, now, prevAt, prevSource); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO ingestion_reconciliations(ingestion_file_id,generation,lines_seen,events_inserted,duplicates_seen,dead_lettered,collisions_seen,last_checked_at,status,observed_source)
		VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(ingestion_file_id) DO UPDATE SET lines_seen=excluded.lines_seen,events_inserted=excluded.events_inserted,
		duplicates_seen=excluded.duplicates_seen,dead_lettered=excluded.dead_lettered,collisions_seen=excluded.collisions_seen,
		last_checked_at=excluded.last_checked_at,status=excluded.status,observed_source=excluded.observed_source`,
		result.FileID, result.Generation, lines, inserted, duplicates, dead, collisions, now.Format(time.RFC3339Nano), status, observed)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if status != "OK" {
		return errors.New("ingestion reconciliation mismatch")
	}
	return nil
}

const coverageTimeLayout = "2006-01-02T15:04:05.000000000Z"

func extendCoverage(ctx context.Context, tx *sql.Tx, id int64, source string, now time.Time, prevAt, prevSource sql.NullString) error {
	key := now.Format(coverageTimeLayout)
	if prevSource.Valid && prevSource.String == source && prevAt.Valid {
		previous, err := time.Parse(time.RFC3339Nano, prevAt.String)
		if err != nil {
			return err
		}
		if now.After(previous) && now.Sub(previous) <= maxCoverageGap {
			res, err := tx.ExecContext(ctx, `UPDATE ingestion_coverage SET ends_at=? WHERE ingestion_file_id=? AND source_path=? AND ends_at=?`,
				key, id, source, previous.Format(coverageTimeLayout))
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil || n > 0 {
				return err
			}
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO ingestion_coverage(ingestion_file_id,source_path,starts_at,ends_at) VALUES(?,?,?,?)
		ON CONFLICT(ingestion_file_id,source_path,starts_at) DO NOTHING`, id, source, key, key)
	return err
}

func readBoundedLine(r *bufio.Reader, max int) ([]byte, int64, bool, bool, string, error) {
	var kept bytes.Buffer
	hasher := sha256.New()
	var consumed int64
	tooLarge := false
	for {
		fragment, err := r.ReadSlice('\n')
		consumed += int64(len(fragment))
		hasher.Write(fragment)
		if !tooLarge {
			if kept.Len()+len(fragment) > max+2 {
				tooLarge = true
			} else {
				kept.Write(fragment)
			}
		}
		if err == nil {
			line := kept.Bytes()
			if !tooLarge {
				line = bytes.TrimSuffix(line, []byte{'\n'})
				line = bytes.TrimSuffix(line, []byte{'\r'})
			}
			return append([]byte(nil), line...), consumed, true, tooLarge, hex.EncodeToString(hasher.Sum(nil)), nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if consumed == 0 {
				return nil, 0, false, false, "", io.EOF
			}
			return append([]byte(nil), kept.Bytes()...), consumed, false, tooLarge, hex.EncodeToString(hasher.Sum(nil)), io.EOF
		}
		return nil, consumed, false, tooLarge, "", err
	}
}

func errorCode(err error) string {
	text := err.Error()
	if idx := strings.IndexByte(text, ':'); idx > 0 {
		text = text[:idx]
	}
	text = strings.TrimSpace(text)
	if len(text) > 64 {
		text = text[:64]
	}
	return text
}

func sanitizeError(err error) string {
	code := errorCode(err)
	if code == "MISSING_FIELD" {
		// This detail names a required field from the validator, never its value.
		return err.Error()
	}
	return code
}

func requestIDFromInvalid(line []byte) string {
	const marker = "\"requestId\""
	idx := bytes.Index(line, []byte(marker))
	if idx < 0 {
		return ""
	}
	rest := line[idx+len(marker):]
	colon := bytes.IndexByte(rest, ':')
	if colon < 0 {
		return ""
	}
	rest = bytes.TrimSpace(rest[colon+1:])
	if len(rest) < 2 || rest[0] != '"' {
		return ""
	}
	rest = rest[1:]
	end := bytes.IndexByte(rest, '"')
	if end != 32 {
		return ""
	}
	for _, c := range rest[:end] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return ""
		}
	}
	return string(rest[:end])
}

func nullIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
