package twins

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

type Probe struct {
	Side   string
	At     time.Time
	State  string
	Reason string
	Start  time.Time
	End    time.Time
}

type Gap struct {
	Side     string `json:"side"`
	Start    string `json:"start"`
	Detected string `json:"detected"`
	End      string `json:"end,omitempty"`
	Reason   string `json:"reason"`
}

func gaps(ctx context.Context, db queryer, id string) ([]Gap, error) {
	rows, err := db.QueryContext(ctx, "SELECT side,started_at,detected_at,COALESCE(ended_at,''),reason FROM twins_gaps WHERE window_id=? ORDER BY started_at,side", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Gap
	for rows.Next() {
		var gap Gap
		if err = rows.Scan(&gap.Side, &gap.Start, &gap.Detected, &gap.End, &gap.Reason); err != nil {
			return nil, err
		}
		result = append(result, gap)
	}
	return result, rows.Err()
}

// RecordProbe stores only bounded diagnostics, never a URL, address or response body.
// An unobserved interval is distinct from a confirmed failure.
func RecordProbe(ctx context.Context, db *sql.DB, id string, p Probe, now time.Time) (string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	w, err := loadWindow(ctx, tx, id)
	if err != nil {
		return "", err
	}
	if p.Side == "key-check" {
		if w.State != "INVALID" || p.Reason == "" {
			return "", errors.New("only invalidated history is eligible")
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO twins_confirmed_key_checks SELECT f.request_id,?,? FROM request_facts f
		WHERE f.request_id=? AND f.experiment_id=? AND f.content_snapshot_version=? AND f.route_class='indexnow_key' AND f.normalized_user_agent='Go-http-client/1.1'
		AND f.method='GET' AND f.status=200 AND f.traffic_origin='external' AND f.timestamp_utc>=? AND f.timestamp_utc<?
		AND EXISTS (SELECT 1 FROM twins_index_queue q WHERE q.window_id=? AND q.mode='live' AND q.attempts>0
		 AND abs(unixepoch(f.timestamp_utc)-unixepoch(q.attempted_at))<=60)
		ON CONFLICT DO NOTHING`, id, sqlTime(now), p.Reason, w.Manifest.Experiment, w.Manifest.Snapshot, sqlTime(w.Start), sqlTime(w.End), id)
		if err != nil {
			return "", err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return "", err
		}
		if n == 0 {
			return "", errors.New("no eligible unconfirmed key check")
		}
		return "confirmed", tx.Commit()
	}
	at := sqlTime(p.At)
	if p.At.Before(w.Start) || p.At.After(now.Add(5*time.Second)) || !p.At.Before(w.End) || len(p.Reason) > 96 {
		return "", errors.New("invalid probe time or reason")
	}
	if p.Side == "incident" || p.Side == "recovery" {
		if (p.Side == "incident" && w.State != "INVALID" || p.Side == "recovery" && w.State != "OBSERVING") || p.Start.Before(w.Start) || p.Start.After(p.At) || p.End.Before(p.At) || p.End.After(w.End) || p.End.After(now) || p.Reason == "" {
			return "", errors.New("historical gaps require a bounded invalidated window")
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO twins_gaps VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING", id, p.Side, sqlTime(p.Start), at, sqlTime(p.End), p.Reason)
		if err != nil {
			return "", err
		}
		return "recorded", tx.Commit()
	}
	if w.State != "OBSERVING" || p.Side != "host" && p.Side != "external" || p.State != "ok" && p.State != "failed" && p.State != "unknown" || p.State != "ok" && p.Reason == "" {
		return "", errors.New("invalid observation probe")
	}
	var last string
	var count int
	err = tx.QueryRowContext(ctx, "SELECT checked_at,consecutive FROM twins_probes WHERE window_id=? AND side=?", id, p.Side).Scan(&last, &count)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if last >= at {
		return "", errors.New("out of order probe")
	}
	if last != "" {
		previous, err := time.Parse("2006-01-02T15:04:05.000000000", last)
		if err != nil {
			return "", err
		}
		if p.Side == "host" && p.At.Sub(previous) > 150*time.Second {
			count = 0
			if _, err = tx.ExecContext(ctx, "INSERT INTO twins_gaps SELECT ?,?,?,?,?,? WHERE NOT EXISTS(SELECT 1 FROM twins_gaps WHERE window_id=? AND side=? AND ended_at IS NULL)", id, p.Side, last, at, at, "probe_missing", id, p.Side); err != nil {
				return "", err
			}
		} else if p.At.Sub(previous) < 30*time.Second && p.State != "ok" && count > 0 {
			return "", errors.New("failure samples too close")
		}
	}
	if p.State == "ok" {
		count = 0
	} else {
		count++
	}
	if p.State == "unknown" {
		p.Reason = "probe_unknown:" + p.Reason
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO twins_probes VALUES(?,?,?,?,?,?) ON CONFLICT(window_id,side) DO UPDATE SET checked_at=excluded.checked_at,state=excluded.state,reason=excluded.reason,consecutive=excluded.consecutive", id, p.Side, at, p.State, p.Reason, count)
	if err != nil {
		return "", err
	}
	signal, err := probeAlert(ctx, tx, id, p, count)
	if err != nil {
		return "", err
	}
	return signal, tx.Commit()
}

func probeAlert(ctx context.Context, tx *sql.Tx, id string, p Probe, count int) (string, error) {
	alert := "public-" + id + "-" + p.Side
	at := sqlTime(p.At)
	if count == 0 {
		if _, err := tx.ExecContext(ctx, "UPDATE twins_gaps SET ended_at=? WHERE window_id=? AND side=? AND ended_at IS NULL", at, id, p.Side); err != nil {
			return "", err
		}
		var opened string
		err := tx.QueryRowContext(ctx, "SELECT opened_at FROM alerts WHERE id=? AND closed_at IS NULL", alert).Scan(&opened)
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		since, err := time.Parse(time.RFC3339Nano, opened)
		if err != nil {
			return "", err
		}
		_, err = tx.ExecContext(ctx, "UPDATE alerts SET closed_at=? WHERE id=?", p.At.UTC().Format(time.RFC3339Nano), alert)
		return "restored " + p.Side + " " + p.At.UTC().Format(time.RFC3339) + " duration=" + p.At.Sub(since).Round(time.Second).String(), err
	}
	if p.State == "failed" {
		if _, err := tx.ExecContext(ctx, "UPDATE twins_gaps SET ended_at=? WHERE window_id=? AND side=? AND ended_at IS NULL AND reason LIKE 'probe_unknown:%'", at, id, p.Side); err != nil {
			return "", err
		}
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO twins_gaps VALUES(?,?,?,?,NULL,?) ON CONFLICT DO NOTHING", id, p.Side, at, at, p.Reason)
	if err != nil || count < 2 {
		return "", err
	}
	var started string
	if err = tx.QueryRowContext(ctx, "SELECT started_at FROM twins_gaps WHERE window_id=? AND side=? AND ended_at IS NULL", id, p.Side).Scan(&started); err != nil {
		return "", err
	}
	detail, _ := json.Marshal(map[string]string{"window": id, "side": p.Side, "detected": at, "reason": p.Reason})
	result, err := tx.ExecContext(ctx, "INSERT INTO alerts(id,severity,code,opened_at,message,details_json) VALUES(?,'CRITICAL','PUBLIC_PATH',?,?,?) ON CONFLICT(id) DO UPDATE SET opened_at=excluded.opened_at,message=excluded.message,details_json=excluded.details_json,closed_at=NULL WHERE alerts.closed_at IS NOT NULL", alert, started+"Z", p.Side+" "+p.Reason, string(detail))
	if err != nil {
		return "", err
	}
	n, err := result.RowsAffected()
	if n == 1 {
		return "alert " + p.Side + " " + p.At.UTC().Format(time.RFC3339) + " " + p.Reason, err
	}
	return "", err
}
