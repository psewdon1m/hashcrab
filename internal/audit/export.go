package audit

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

type Query struct {
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Severity string `json:"severity,omitempty"`
	Action   string `json:"action,omitempty"`
	Cursor   string `json:"cursor,omitempty"`
	Limit    int    `json:"limit"`
}

type AuditRecord struct {
	ID            string          `json:"id"`
	OccurredAt    string          `json:"occurredAt"`
	Severity      string          `json:"severity"`
	Outcome       string          `json:"outcome"`
	Action        string          `json:"action"`
	ActorType     string          `json:"actorType"`
	ActorID       string          `json:"actorId"`
	TargetType    string          `json:"targetType"`
	TargetID      string          `json:"targetId"`
	Summary       string          `json:"summary"`
	CorrelationID *string         `json:"correlationId"`
	Context       json.RawMessage `json:"context"`
}

type Page struct {
	Events     []AuditRecord `json:"events"`
	NextCursor string        `json:"nextCursor,omitempty"`
}

type ExportManifest struct {
	Schema      string            `json:"schema"`
	GeneratedAt string            `json:"generatedAt"`
	Query       Query             `json:"query"`
	Records     int               `json:"records"`
	Truncated   bool              `json:"truncated"`
	Members     map[string]string `json:"memberSha256"`
}

func List(ctx context.Context, db *sql.DB, query Query) (Page, error) {
	if query.Limit <= 0 || query.Limit > 1000 {
		query.Limit = 200
	}
	where, args, err := queryWhere(query)
	if err != nil {
		return Page{}, err
	}
	args = append(args, query.Limit+1)
	rows, err := db.QueryContext(ctx, `SELECT id,occurred_at,severity,outcome,action,actor_type,actor_id,target_type,target_id,summary,correlation_id,context_json FROM audit_events `+where+` ORDER BY occurred_at DESC,id DESC LIMIT ?`, args...)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	var page Page
	for rows.Next() {
		record, err := scanRecord(rows)
		if err != nil {
			return Page{}, err
		}
		page.Events = append(page.Events, record)
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	if len(page.Events) > query.Limit {
		page.Events = page.Events[:query.Limit]
		last := page.Events[len(page.Events)-1]
		page.NextCursor = last.OccurredAt + "|" + last.ID
	}
	return page, nil
}

func ExportZIP(ctx context.Context, db *sql.DB, query Query, maxRecords int, maxBytes int64, destination io.Writer) (ExportManifest, error) {
	if maxRecords <= 0 || maxRecords > 100000 {
		maxRecords = 10000
	}
	if maxBytes <= 0 || maxBytes > 256<<20 {
		maxBytes = 64 << 20
	}
	query.Cursor = ""
	query.Limit = maxRecords
	where, args, err := queryWhere(query)
	if err != nil {
		return ExportManifest{}, err
	}
	args = append(args, maxRecords+1)
	rows, err := db.QueryContext(ctx, `SELECT id,occurred_at,severity,outcome,action,actor_type,actor_id,target_type,target_id,summary,correlation_id,context_json FROM audit_events `+where+` ORDER BY occurred_at,id LIMIT ?`, args...)
	if err != nil {
		return ExportManifest{}, err
	}
	defer rows.Close()
	zw := zip.NewWriter(destination)
	eventsHeader := &zip.FileHeader{Name: "events.ndjson", Method: zip.Deflate}
	eventsWriter, err := zw.CreateHeader(eventsHeader)
	if err != nil {
		return ExportManifest{}, err
	}
	eventsHash := sha256.New()
	limited := &boundedWriter{Writer: io.MultiWriter(eventsWriter, eventsHash), Remaining: maxBytes}
	manifest := ExportManifest{Schema: "audit-export.v1", GeneratedAt: time.Now().UTC().Format(time.RFC3339Nano), Query: query, Members: map[string]string{}}
	encoder := json.NewEncoder(limited)
	for rows.Next() {
		record, scanErr := scanRecord(rows)
		if scanErr != nil {
			return ExportManifest{}, scanErr
		}
		if manifest.Records >= maxRecords {
			manifest.Truncated = true
			break
		}
		if err := encoder.Encode(record); err != nil {
			if err == errExportBound {
				manifest.Truncated = true
				break
			}
			return ExportManifest{}, err
		}
		manifest.Records++
	}
	if err := rows.Err(); err != nil {
		return ExportManifest{}, err
	}
	manifest.Members["events.ndjson"] = hex.EncodeToString(eventsHash.Sum(nil))
	errorsBody := []byte("[]\n")
	errorsHash := sha256.Sum256(errorsBody)
	errorsWriter, err := zw.CreateHeader(&zip.FileHeader{Name: "errors.json", Method: zip.Deflate})
	if err != nil {
		return ExportManifest{}, err
	}
	if _, err := errorsWriter.Write(errorsBody); err != nil {
		return ExportManifest{}, err
	}
	manifest.Members["errors.json"] = hex.EncodeToString(errorsHash[:])
	manifestBody, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return ExportManifest{}, err
	}
	manifestWriter, err := zw.CreateHeader(&zip.FileHeader{Name: "manifest.json", Method: zip.Deflate})
	if err != nil {
		return ExportManifest{}, err
	}
	if _, err := manifestWriter.Write(append(manifestBody, '\n')); err != nil {
		return ExportManifest{}, err
	}
	if err := zw.Close(); err != nil {
		return ExportManifest{}, err
	}
	return manifest, nil
}

func queryWhere(query Query) (string, []any, error) {
	var clauses []string
	var args []any
	for _, pair := range []struct{ column, value string }{{"occurred_at >= ?", query.From}, {"occurred_at < ?", query.To}, {"severity = ?", query.Severity}, {"action = ?", query.Action}} {
		if pair.value != "" {
			clauses = append(clauses, pair.column)
			args = append(args, pair.value)
		}
	}
	if query.Cursor != "" {
		parts := strings.SplitN(query.Cursor, "|", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return "", nil, fmt.Errorf("invalid cursor")
		}
		clauses = append(clauses, "(occurred_at < ? OR (occurred_at = ? AND id < ?))")
		args = append(args, parts[0], parts[0], parts[1])
	}
	if len(clauses) == 0 {
		return "", args, nil
	}
	return "WHERE " + strings.Join(clauses, " AND "), args, nil
}

type rowScanner interface{ Scan(...any) error }

func scanRecord(rows rowScanner) (AuditRecord, error) {
	var record AuditRecord
	var correlation sql.NullString
	var contextJSON string
	if err := rows.Scan(&record.ID, &record.OccurredAt, &record.Severity, &record.Outcome, &record.Action, &record.ActorType, &record.ActorID, &record.TargetType, &record.TargetID, &record.Summary, &correlation, &contextJSON); err != nil {
		return AuditRecord{}, err
	}
	if correlation.Valid {
		record.CorrelationID = &correlation.String
	}
	if !json.Valid([]byte(contextJSON)) {
		contextJSON = "{}"
	}
	record.Context = json.RawMessage(contextJSON)
	return record, nil
}

var errExportBound = fmt.Errorf("audit export byte bound reached")

type boundedWriter struct {
	Writer    io.Writer
	Remaining int64
}

func (w *boundedWriter) Write(body []byte) (int, error) {
	if int64(len(body)) > w.Remaining {
		return 0, errExportBound
	}
	n, err := w.Writer.Write(body)
	w.Remaining -= int64(n)
	return n, err
}
