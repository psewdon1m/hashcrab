package classify

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

func StartRun(ctx context.Context, db *sql.DB, at time.Time) error {
	_, err := db.ExecContext(ctx, `INSERT INTO classifier_runs VALUES(1,?,NULL,'running',0)
 ON CONFLICT(id) DO UPDATE SET started_at=excluded.started_at,finished_at=NULL,state='running',processed=0`, at.UTC().Format(time.RFC3339Nano))
	return err
}

func FinishRun(ctx context.Context, db *sql.DB, at time.Time, n int, runErr error) error {
	state := "success"
	if runErr != nil {
		state = "failed"
	}
	_, err := db.ExecContext(ctx, "UPDATE classifier_runs SET finished_at=?,state=?,processed=? WHERE id=1", at.UTC().Format(time.RFC3339Nano), state, n)
	return err
}

func Health(ctx context.Context, db *sql.DB, now time.Time) (string, string, error) {
	var state, stamp string
	var processed, waiting int
	err := db.QueryRowContext(ctx, `SELECT state,COALESCE(finished_at,started_at),processed FROM classifier_runs WHERE id=1`).Scan(&state, &stamp, &processed)
	if errors.Is(err, sql.ErrNoRows) {
		state = "Unknown"
	} else if err != nil {
		return "", "", err
	}
	err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM request_facts f WHERE NOT EXISTS (SELECT 1 FROM classification_events c
 WHERE c.request_id=f.request_id AND c.classifier_version=? AND c.registry_version=COALESCE(
 (SELECT registry_version FROM twins_windows WHERE state='OBSERVING'),(SELECT version FROM registry_versions WHERE status='ACTIVE' LIMIT 1)))`, Version).Scan(&waiting)
	if err != nil {
		return "", "", err
	}
	detail := fmt.Sprintf("Last pass %s · processed %d · pending %d", stamp, processed, waiting)
	if state == "Unknown" {
		return state, fmt.Sprintf("No pass recorded · pending %d", waiting), nil
	}
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return "", "", err
	}
	switch {
	case state == "failed":
		state = "Failed"
	case now.Sub(at) > 2*time.Minute || now.Before(at):
		state = "Stale"
	case state == "running":
		state = "Running"
	case waiting > 0:
		state = "Pending"
	case processed == 0:
		state = "Idle"
	default:
		state = "Completed"
	}
	return state, detail, nil
}
