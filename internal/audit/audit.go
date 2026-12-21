package audit

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

type Event struct {
	Severity      string
	Outcome       string
	Action        string
	ActorType     string
	ActorID       string
	TargetType    string
	TargetID      string
	Summary       string
	CorrelationID string
	Context       any
}

func Record(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, event Event) error {
	if event.Severity == "" {
		event.Severity = "INFO"
	}
	if event.Outcome == "" {
		event.Outcome = "success"
	}
	contextValue := Redact(event.Context)
	body, _ := json.Marshal(contextValue)
	idBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO audit_events(id,occurred_at,severity,outcome,action,actor_type,actor_id,target_type,target_id,summary,correlation_id,context_json,estimated_bytes)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, "audit-"+hex.EncodeToString(idBytes), time.Now().UTC().Format(time.RFC3339Nano), event.Severity, event.Outcome,
		event.Action, event.ActorType, event.ActorID, event.TargetType, event.TargetID, event.Summary, nullIfEmpty(event.CorrelationID), string(body), len(body)+len(event.Summary))
	return err
}

func Redact(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			if secretKey(key) {
				out[key] = "[REDACTED]"
			} else {
				out[key] = Redact(item)
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for idx, item := range v {
			out[idx] = Redact(item)
		}
		return out
	case string:
		lower := strings.ToLower(v)
		if strings.HasPrefix(lower, "bearer ") || strings.Contains(lower, "authorization:") || strings.Contains(lower, "session=") {
			return "[REDACTED]"
		}
		return v
	default:
		return value
	}
}

func secretKey(key string) bool {
	k := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "_", ""), "-", ""))
	for _, part := range []string{"password", "authorization", "cookie", "sessiontoken", "accesstoken", "refreshtoken", "apikey", "apitoken", "privatekey", "encryptionkey", "fingerprintkey"} {
		if strings.Contains(k, part) {
			return true
		}
	}
	return false
}

func Trim(ctx context.Context, db *sql.DB, days, count int, byteLimit int64) error {
	if days <= 0 {
		days = 30
	}
	if count <= 0 {
		count = 10000
	}
	if byteLimit <= 0 {
		byteLimit = 64 * 1024 * 1024
	}
	cutoff := time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour).Format(time.RFC3339Nano)
	if _, err := db.ExecContext(ctx, `DELETE FROM audit_events WHERE occurred_at<?`, cutoff); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM audit_events WHERE id IN(
		SELECT id FROM audit_events ORDER BY occurred_at DESC LIMIT -1 OFFSET ?
	)`, count); err != nil {
		return err
	}
	for {
		var total int64
		if err := db.QueryRowContext(ctx, `SELECT COALESCE(SUM(estimated_bytes),0) FROM audit_events`).Scan(&total); err != nil {
			return err
		}
		if total <= byteLimit {
			return nil
		}
		res, err := db.ExecContext(ctx, `DELETE FROM audit_events WHERE id=(SELECT id FROM audit_events ORDER BY occurred_at LIMIT 1)`)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return nil
		}
	}
}

func nullIfEmpty(v string) any {
	if v == "" {
		return nil
	}
	return v
}
