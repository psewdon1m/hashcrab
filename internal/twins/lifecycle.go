package twins

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
)

type Admission struct {
	Manifest  string            `json:"manifestHash"`
	Mode      string            `json:"mode"`
	CheckedAt time.Time         `json:"checkedAt"`
	Hosts     []config.HostRole `json:"hosts"`
	TLS       bool              `json:"tls"`
	Intake    bool              `json:"intake"`
	Isolation bool              `json:"isolation"`
	Barrier   bool              `json:"barrier"`
}

func ReadAdmission(file string) (Admission, error) {
	var a Admission
	err := readJSON(file, &a)
	return a, err
}

func Admit(ctx context.Context, db *sql.DB, id string, a Admission, now time.Time) (string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	w, err := loadWindow(ctx, tx, id)
	if err != nil {
		return "", err
	}
	if (a.Mode != "local" && a.Mode != "live") || a.Mode == "local" && !fixtureHosts(w.Manifest.Hosts) || a.Mode == "live" && fixtureHosts(w.Manifest.Hosts) {
		return "", errors.New("admission mode does not match the host zone")
	}
	if a.Manifest != w.Manifest.Hash || !slices.Equal(a.Hosts, w.Manifest.Hosts) || !a.TLS || !a.Intake || !a.Isolation || !a.Barrier ||
		a.CheckedAt.IsZero() || a.CheckedAt.After(now) || now.Sub(a.CheckedAt) > 24*time.Hour || !now.Before(w.End) {
		return "", errors.New("incomplete or stale admission evidence")
	}
	raw, err := canonicalJSON(a)
	if err != nil {
		return "", err
	}
	hash := Digest(raw)
	if w.State != "LOCAL_PLANNED" || w.Admission != "" && (w.Admission != a.Mode || w.admissionHash != hash) {
		return "", errors.New("window already has a different admission binding")
	}
	if _, err = tx.ExecContext(ctx, `UPDATE twins_windows SET admission_mode=?,admission_sha256=?,admitted_at=? WHERE id=?`, a.Mode, hash, sqlTime(a.CheckedAt), id); err != nil {
		return "", err
	}
	return hash, tx.Commit()
}
func fixtureHosts(roles []config.HostRole) bool {
	for _, r := range roles {
		if !strings.HasSuffix(r.Host, ".example") && !strings.HasSuffix(r.Host, ".test") && !strings.HasSuffix(r.Host, ".invalid") {
			return false
		}
	}
	return len(roles) > 0
}

func OpenWindow(ctx context.Context, db *sql.DB, id, approval string, fixtureClock bool, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	w, err := loadWindow(ctx, tx, id)
	if err != nil {
		return err
	}
	if approval == "" || approval != w.admissionHash || fixtureClock != (w.Admission == "local") {
		return errors.New("opening requires matching admission and clock mode")
	}
	if w.State == "OBSERVING" {
		return nil
	}
	if _, err = ActiveRegistryBinding(ctx, tx); err == nil {
		return errors.New("another twins window is already observing")
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if w.State != "LOCAL_PLANNED" || now.Before(w.Start) || now.Sub(w.Start) > 30*time.Minute ||
		now.Before(w.admittedAt) || now.Sub(w.admittedAt) > 24*time.Hour {
		return errors.New("opening is outside the reviewed UTC launch interval")
	}
	if w.Admission == "live" {
		var count, stale int
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(retrieved_at<?),0)
FROM provider_registry_sources WHERE registry_version_id=? AND schema_version='prefixes-json.v1'`,
			now.Add(-7*24*time.Hour).Format(time.RFC3339), w.Registry).Scan(&count, &stale); err != nil {
			return err
		}
		if count == 0 || stale != 0 {
			return errors.New("active observation requires a fresh fetched provider registry")
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE twins_windows SET state='OBSERVING',opened_at=? WHERE id=?`, sqlTime(now), id); err != nil {
		return err
	}
	return tx.Commit()
}

func ActiveRegistryBinding(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (string, error) {
	var version string
	err := db.QueryRowContext(ctx, `SELECT registry_version FROM twins_windows WHERE state='OBSERVING' LIMIT 1`).Scan(&version)
	return version, err
}

func InvalidateWindow(ctx context.Context, db *sql.DB, id, reason string, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	w, err := loadWindow(ctx, tx, id)
	if err != nil {
		return err
	}
	if w.State == "INVALID" {
		var prior string
		if err = tx.QueryRowContext(ctx, `SELECT reason FROM twins_window_incidents WHERE window_id=?`, id).Scan(&prior); err != nil {
			return err
		}
		if prior == reason {
			return nil
		}
	}
	if w.State != "LOCAL_PLANNED" && w.State != "OBSERVING" {
		return errors.New("only a planned or observing window can be interrupted")
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO twins_window_incidents(window_id,reason,occurred_at) VALUES(?,?,?)`, id, reason, sqlTime(now)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE twins_windows SET state='INVALID' WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}
