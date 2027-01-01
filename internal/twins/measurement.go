package twins

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/audit"
	"github.com/hashcrab/hashcrab/internal/classify"
	"github.com/hashcrab/hashcrab/internal/config"
)

const denominator = 72
const windowDays = 28

type Window struct {
	ID            string    `json:"id"`
	State         string    `json:"state"`
	Registry      string    `json:"registryVersion"`
	RegistryHash  string    `json:"registryHash"`
	Classifier    string    `json:"classifierVersion"`
	Admission     string    `json:"admissionMode,omitempty"`
	Start         time.Time `json:"startsAt"`
	End           time.Time `json:"endsAt"`
	Manifest      Manifest  `json:"-"`
	frozen        string
	frozenHash    string
	admissionHash string
	admittedAt    time.Time
}

type Cells struct {
	Both    int `json:"n11"`
	V1      int `json:"n10"`
	V0      int `json:"n01"`
	Neither int `json:"n00"`
}
type Coverage struct {
	Cells       Cells    `json:"cells"`
	Denominator int      `json:"denominator"`
	V1          int      `json:"v1"`
	V0          int      `json:"v0"`
	Union       int      `json:"union"`
	Delta       float64  `json:"deltaPp"`
	Ratio       *float64 `json:"ratio"`
	Providers   int      `json:"providers"`
	Saturated   bool     `json:"saturated"`
	Decision    string   `json:"decision"`
	Reasons     []string `json:"reasons"`
}

type Reach struct {
	URL       string         `json:"url"`
	First     *time.Time     `json:"first"`
	Last      *time.Time     `json:"last"`
	Requests  int            `json:"requests"`
	Bytes     int64          `json:"bytes"`
	Days      map[string]int `json:"days"`
	Providers map[string]int `json:"providers"`
}
type PairResult struct {
	ID     string `json:"pairId"`
	Source string `json:"sourceId"`
	Hub    string `json:"hub"`
	V1     Reach  `json:"v1"`
	V0     Reach  `json:"v0"`
	First  string `json:"first"`
}
type Checkpoint struct {
	Day int `json:"day"`
	V1  int `json:"v1"`
	V0  int `json:"v0"`
}
type SourceQuality struct {
	Scope          string `json:"scope"`
	Files          int    `json:"reconciledFiles"`
	Duplicates     int    `json:"duplicates"`
	Collisions     int    `json:"collisions"`
	Failures       int    `json:"failures"`
	Unclassified   int    `json:"unclassified"`
	UncertainFiles int    `json:"uncertainFiles"`
}
type ProviderCoverage struct {
	Provider string   `json:"provider"`
	Coverage Coverage `json:"coverage"`
	Without  Coverage `json:"without"`
}
type Measurement struct {
	Schema            string               `json:"schema"`
	Hash              string               `json:"hash"`
	Manifest          string               `json:"manifestHash"`
	Policy            string               `json:"policyVersion"`
	Window            Window               `json:"window"`
	Quality           SourceQuality        `json:"quality"`
	Gaps              []Gap                `json:"gaps,omitempty"`
	Preliminary       bool                 `json:"preliminary"`
	Coverage          Coverage             `json:"coverage"`
	Pairs             []PairResult         `json:"pairs"`
	Providers         []ProviderCoverage   `json:"providers"`
	ProviderDependent bool                 `json:"providerDependent"`
	Checkpoints       []Checkpoint         `json:"checkpoints"`
	Daily             []Checkpoint         `json:"daily"`
	Discovery         map[string]Discovery `json:"discovery,omitempty"`
	Secondary         *Secondary           `json:"secondary,omitempty"`
}

type Discovery struct {
	Reached              int      `json:"reached"`
	Unreached            int      `json:"unreached"`
	RestrictedMeanHours  float64  `json:"restrictedMeanHours"`
	MedianHours          *float64 `json:"medianHours"`
	RepeatedOnAnotherDay int      `json:"repeatedOnAnotherDay"`
}

func Calculate(c Cells, providers int, valid bool) (Coverage, error) {
	if c.Both < 0 || c.V1 < 0 || c.V0 < 0 || c.Neither < 0 || c.Both+c.V1+c.V0+c.Neither != denominator || providers < 0 {
		return Coverage{}, errors.New("invalid coverage counts")
	}
	v := Coverage{Cells: c, Denominator: denominator, V1: c.Both + c.V1, V0: c.Both + c.V0, Union: denominator - c.Neither, Providers: providers, Reasons: []string{}}
	v.Delta = 100 * float64(c.V1-c.V0) / denominator
	if v.V0 > 0 {
		ratio := float64(v.V1) / float64(v.V0)
		v.Ratio = &ratio
	}
	v.Saturated = c.Both == denominator
	if providers < 2 {
		v.Reasons = append(v.Reasons, "fewer_than_two_providers")
	}
	if v.Union < 24 {
		v.Reasons = append(v.Reasons, "union_below_24")
	}
	if c.V1+c.V0 < 8 {
		v.Reasons = append(v.Reasons, "discordant_below_8")
	}
	if v.Saturated {
		v.Reasons = append(v.Reasons, "saturated")
	}
	switch {
	case !valid:
		v.Decision = "INVALID"
		v.Reasons = append(v.Reasons, "invalid_inputs")
	case len(v.Reasons) > 0:
		v.Decision = "INSUFFICIENT_DATA"
	case c.V1-c.V0 >= 8:
		v.Decision = "V1_HIGHER"
	case c.V0-c.V1 >= 8:
		v.Decision = "V0_HIGHER"
	default:
		v.Decision = "BELOW_THRESHOLD"
	}
	return v, nil
}

func ImportWindow(ctx context.Context, db *sql.DB, cfg config.Config, root, id string) error {
	return ImportWindowWithRegistry(ctx, db, cfg, root, id, nil)
}

// ImportWindowWithRegistry pins the reviewed window and the fetched snapshot in one transaction.
func ImportWindowWithRegistry(ctx context.Context, db *sql.DB, cfg config.Config, root, id string, update *classify.RegistryUpdate) error {
	if id == "" || len(id) > 80 {
		return errors.New("explicit local window identifier required")
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	if _, err := Verify(cfg, root); err != nil {
		return err
	}
	m, err := ReadManifest(root)
	if err != nil {
		return err
	}
	start, err := time.Parse(time.RFC3339, m.Published)
	if err != nil {
		return err
	}
	mjson, err := canonicalJSON(m)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = classify.SeedRegistryTx(ctx, tx, cfg.Registry); err != nil {
		return err
	}
	if update != nil {
		if _, err = ActiveRegistryBinding(ctx, tx); err == nil {
			return errors.New("registry cannot be activated during an observation")
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err = update.Apply(ctx, tx, true); err != nil {
			return err
		}
	}
	var registry, registryHash string
	if err = tx.QueryRowContext(ctx, "SELECT version,source_set_hash FROM registry_versions WHERE status='ACTIVE' ORDER BY activated_at DESC LIMIT 1").Scan(&registry, &registryHash); err != nil {
		return err
	}
	if registry != cfg.Registry.Version && !strings.HasPrefix(registry, cfg.Registry.Version+"-") {
		return errors.New("active registry belongs to another profile")
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO twins_windows(id,experiment,snapshot,manifest_hash,manifest_json,policy_version,registry_version,registry_hash,classifier_version,calculation_version,starts_at,ends_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`, id, m.Experiment, m.Snapshot, m.Hash, string(mjson), m.Policy, registry, registryHash, classify.Version, CalculationVersion, sqlTime(start), sqlTime(start.AddDate(0, 0, windowDays)))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		w, err := loadWindow(ctx, tx, id)
		if err != nil {
			return err
		}
		if w.Manifest.Hash != m.Hash || w.Classifier != classify.Version {
			return errors.New("window is bound to a different release or registry")
		}
		if w.Registry != registry || w.RegistryHash != registryHash {
			if update == nil || w.State != "LOCAL_PLANNED" || w.Admission != "" {
				return errors.New("window is bound to a different release or registry")
			}
			if _, err = tx.ExecContext(ctx, `UPDATE twins_windows SET registry_version=?,registry_hash=? WHERE id=?`, registry, registryHash, id); err != nil {
				return err
			}
			if err = audit.Record(ctx, tx, audit.Event{Action: "twins_registry_prepared", ActorType: "operator", ActorID: "local-cli",
				TargetType: "twins_window", TargetID: id, Summary: "Pinned freshly fetched registry before admission",
				Context: map[string]any{"previousRegistry": w.Registry, "previousSourceHash": w.RegistryHash, "registry": registry, "sourceHash": registryHash}}); err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	kinds := map[string]string{}
	for _, page := range m.Pages {
		kinds[page.ID] = page.Kind
	}
	for _, route := range m.Routes {
		if route.Page == "" {
			continue
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO twins_routes VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`,
			m.Experiment, m.Snapshot, route.Site, route.Host, route.Path, route.Class, route.Format, route.Page, kinds[route.Page]); err != nil {
			return err
		}
	}
	for _, p := range m.Pairs {
		if _, err = tx.ExecContext(ctx, `INSERT INTO twins_pairs(window_id,pair_id,source_id,hub,path,v1_id,v0_id) VALUES(?,?,?,?,?,?,?)`, id, p.PairID, p.SourceID, p.Hub, p.Path, p.V1ID, p.V0ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func sqlTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000000") }
func loadWindow(ctx context.Context, db queryer, id string) (Window, error) {
	w := Window{ID: id}
	var exp, snapshot, digest, payload, policy, calculation, start, end, admitted string
	err := db.QueryRowContext(ctx, `SELECT experiment,snapshot,manifest_hash,manifest_json,policy_version,registry_version,registry_hash,classifier_version,calculation_version,starts_at,ends_at,state,COALESCE(frozen_report,''),COALESCE(frozen_hash,''),COALESCE(admission_mode,''),COALESCE(admission_sha256,''),COALESCE(admitted_at,'') FROM twins_windows WHERE id=?`, id).
		Scan(&exp, &snapshot, &digest, &payload, &policy, &w.Registry, &w.RegistryHash, &w.Classifier, &calculation, &start, &end, &w.State, &w.frozen, &w.frozenHash, &w.Admission, &w.admissionHash, &admitted)
	if err != nil {
		return w, err
	}
	if admitted != "" {
		w.admittedAt, err = time.Parse("2006-01-02T15:04:05.000000000", admitted)
		if err != nil {
			return w, err
		}
	}
	if err = json.Unmarshal([]byte(payload), &w.Manifest); err != nil {
		return w, err
	}
	if err = ValidateManifest(w.Manifest); err != nil {
		return w, err
	}
	w.Start, err = time.Parse("2006-01-02T15:04:05.000000000", start)
	if err != nil {
		return w, err
	}
	w.End, err = time.Parse("2006-01-02T15:04:05.000000000", end)
	if err != nil {
		return w, err
	}
	if w.Manifest.Hash != digest || w.Manifest.Experiment != exp || w.Manifest.Snapshot != snapshot || w.Manifest.Policy != policy || w.Manifest.Published != w.Start.Format(time.RFC3339) || !w.End.Equal(w.Start.AddDate(0, 0, windowDays)) || calculation != CalculationVersion || w.Classifier != classify.Version {
		return w, errors.New("invalid stored window binding")
	}
	return w, verifyWindowPairs(ctx, db, w)
}

func verifyWindowPairs(ctx context.Context, db queryer, w Window) error {
	rows, err := db.QueryContext(ctx, `SELECT pair_id,source_id,hub,path,v1_id,v0_id FROM twins_pairs WHERE window_id=?`, w.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	expected := make(map[string]PlanRow, len(w.Manifest.Pairs))
	for _, p := range w.Manifest.Pairs {
		expected[p.PairID] = p
	}
	for rows.Next() {
		var actual PlanRow
		if err := rows.Scan(&actual.PairID, &actual.SourceID, &actual.Hub, &actual.Path, &actual.V1ID, &actual.V0ID); err != nil {
			return err
		}
		p, ok := expected[actual.PairID]
		if !ok || p.SourceID != actual.SourceID || p.Hub != actual.Hub || p.Path != actual.Path || p.V1ID != actual.V1ID || p.V0ID != actual.V0ID {
			return errors.New("stored pair mapping differs from approved manifest")
		}
		delete(expected, actual.PairID)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(expected) != 0 {
		return errors.New("stored pair mapping is incomplete")
	}
	return nil
}

func Measure(ctx context.Context, db *sql.DB, id string) (Measurement, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Measurement{}, err
	}
	defer tx.Rollback()
	w, err := loadWindow(ctx, tx, id)
	if err != nil {
		return Measurement{}, err
	}
	if w.frozen != "" {
		if Digest([]byte(w.frozen)) != w.frozenHash {
			return Measurement{}, errors.New("frozen report damaged")
		}
		var out Measurement
		err = json.Unmarshal([]byte(w.frozen), &out)
		return out, err
	}
	return measure(ctx, tx, w)
}

func Freeze(ctx context.Context, db *sql.DB, id string, now time.Time) (string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	w, err := loadWindow(ctx, tx, id)
	if err != nil {
		return "", err
	}
	if w.State == "CLOSED" {
		if w.frozen == "" || Digest([]byte(w.frozen)) != w.frozenHash {
			return "", errors.New("closed window lacks an intact report")
		}
		return w.frozenHash, nil
	}
	if w.State != "OBSERVING" || now.Before(w.End) {
		return "", errors.New("cannot close before an observing window reaches its UTC end")
	}
	w.State = "CLOSED"
	m, err := measure(ctx, tx, w)
	if err != nil {
		return "", err
	}
	if m.Quality.Scope != "OBSERVED" || m.Coverage.Decision == "INVALID" {
		return "", errors.New("cannot close without reconciled and classified data")
	}
	raw, err := canonicalJSON(m)
	if err != nil {
		return "", err
	}
	digest := Digest(raw)
	_, err = tx.ExecContext(ctx, `UPDATE twins_windows SET state='CLOSED',frozen_report=?,frozen_hash=? WHERE id=?`, string(raw), digest, id)
	if err != nil {
		return "", err
	}
	return digest, tx.Commit()
}

func newReach(url string) Reach {
	return Reach{URL: url, Days: map[string]int{}, Providers: map[string]int{}}
}

func measure(ctx context.Context, db queryer, w Window) (Measurement, error) {
	m := Measurement{Schema: CalculationVersion, Manifest: w.Manifest.Hash, Policy: w.Manifest.Policy, Window: w, Preliminary: w.State != "CLOSED"}
	byID := map[string]Page{}
	for _, p := range w.Manifest.Pages {
		byID[p.ID] = p
	}
	pairAt := map[string]int{}
	for i, p := range w.Manifest.Pairs {
		pairAt[p.V1ID], pairAt[p.V0ID] = i, i
		m.Pairs = append(m.Pairs, PairResult{ID: p.PairID, Source: p.SourceID, Hub: p.Hub, V1: newReach(byID[p.V1ID].URL()), V0: newReach(byID[p.V0ID].URL())})
	}
	var lastRegistryHash string
	err := db.QueryRowContext(ctx, `SELECT source_set_hash FROM registry_versions WHERE version=?`, w.Registry).Scan(&lastRegistryHash)
	if err != nil {
		return m, err
	}
	if w.RegistryHash != lastRegistryHash {
		return m, errors.New("registry version changed after import")
	}
	rows, err := db.QueryContext(ctx, `SELECT f.timestamp,COALESCE(f.page_id,''),f.hostname,f.site_id,f.path_normalized,f.response_bytes,
 COALESCE(c.provider_id,''),COALESCE(c.identity_confidence,''),COALESCE(a.purpose,''),COALESCE(c.automation_class,'')
 FROM request_facts f LEFT JOIN classification_events c ON c.request_id=f.request_id AND c.registry_version=? AND c.classifier_version=?
 LEFT JOIN registry_agents a ON a.registry_version=c.registry_version AND a.agent_id=c.agent_id AND a.provider_id=c.provider_id
 WHERE f.experiment_id=? AND f.content_snapshot_version=? AND f.edge_policy_version=? AND f.timestamp_utc>=? AND f.timestamp_utc<?
 AND f.traffic_origin='external' AND NOT `+classify.ProbeSQL+` AND f.method='GET' AND f.status=200 AND f.response_bytes>0 AND f.route_class='content_html' AND f.representation='html'
 ORDER BY f.timestamp_utc,f.request_id`, w.Registry, w.Classifier, w.Manifest.Experiment, w.Manifest.Snapshot, PolicyVersion, sqlTime(w.Start), sqlTime(w.End))
	if err != nil {
		return m, err
	}
	providers := map[string]bool{}
	for rows.Next() {
		var timestamp, id, hostname, site, path, provider, confidence, purpose, class string
		var size int64
		if err = rows.Scan(&timestamp, &id, &hostname, &site, &path, &size, &provider, &confidence, &purpose, &class); err != nil {
			rows.Close()
			return m, err
		}
		i, ok := pairAt[id]
		p := byID[id]
		if !ok || p.Host != hostname || p.SiteID != site || p.Path != path {
			continue
		}
		if confidence == "" {
			m.Quality.Unclassified++
			continue
		}
		if purpose != "ai_search" || provider == "" || class != "verified_search_bot" || (confidence != "VERIFIED_CIDR" && confidence != "VERIFIED_DNS") {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, timestamp)
		if err != nil {
			rows.Close()
			return m, err
		}
		pair := &m.Pairs[i]
		reach := &pair.V1
		if p.Variant == "v0" {
			reach = &pair.V0
		}
		if reach.First == nil {
			reach.First = &t
		}
		reach.Last = &t
		reach.Days[t.UTC().Format(time.DateOnly)]++
		reach.Providers[provider]++
		reach.Requests++
		reach.Bytes += size
		providers[provider] = true
	}
	err = errors.Join(rows.Err(), rows.Close())
	if err != nil {
		return m, err
	}
	if err = quality(ctx, db, w, &m.Quality); err != nil {
		return m, err
	}
	m.Secondary, err = secondaryFacts(ctx, db, w)
	if err != nil {
		return m, err
	}
	m.Gaps, err = gaps(ctx, db, w.ID)
	if err != nil {
		return m, err
	}
	continuous := true
	for _, gap := range m.Gaps {
		if gap.Reason != "probe_missing" && !strings.HasPrefix(gap.Reason, "probe_unknown:") {
			continuous = false
		}
	}
	valid := continuous && w.State != "INVALID" && m.Quality.Failures == 0 && m.Quality.Collisions == 0 && m.Quality.Unclassified == 0
	m.Coverage, err = Calculate(cells(m.Pairs, "", ""), len(providers), valid)
	if err != nil {
		return m, err
	}
	ids := make([]string, 0, len(providers))
	for p := range providers {
		ids = append(ids, p)
	}
	sort.Strings(ids)
	for _, p := range ids {
		own, _ := Calculate(cells(m.Pairs, p, ""), 1, valid)
		without, _ := Calculate(cells(m.Pairs, "", p), len(providers)-1, valid)
		m.Providers = append(m.Providers, ProviderCoverage{p, own, without})
		delta := m.Coverage.Cells.V1 - m.Coverage.Cells.V0
		reduced := without.Cells.V1 - without.Cells.V0
		if delta >= 8 && reduced < 8 || delta <= -8 && reduced > -8 || delta*reduced < 0 {
			m.ProviderDependent = true
		}
	}
	for i := range m.Pairs {
		p := &m.Pairs[i]
		switch {
		case p.V0.First == nil && p.V1.First == nil:
			p.First = "neither"
		case p.V1.First == nil:
			p.First = "v0_only"
		case p.V0.First == nil:
			p.First = "v1_only"
		case p.V1.First.Before(*p.V0.First):
			p.First = "v1"
		case p.V0.First.Before(*p.V1.First):
			p.First = "v0"
		default:
			p.First = "tie"
		}
	}
	if m.Quality.Scope != "UNOBSERVED" {
		var v1, v0 []Reach
		for _, p := range m.Pairs {
			v1 = append(v1, p.V1)
			v0 = append(v0, p.V0)
		}
		m.Discovery = map[string]Discovery{"v1": discovery(w.Start, v1), "v0": discovery(w.Start, v0)}
		for day := 1; day <= windowDays; day++ {
			end := w.Start.AddDate(0, 0, day)
			cp := Checkpoint{Day: day}
			for _, p := range m.Pairs {
				if p.V1.First != nil && p.V1.First.Before(end) {
					cp.V1++
				}
				if p.V0.First != nil && p.V0.First.Before(end) {
					cp.V0++
				}
			}
			m.Daily = append(m.Daily, cp)
			if day == 1 || day == 3 || day == 7 || day == 14 || day == 28 {
				m.Checkpoints = append(m.Checkpoints, cp)
			}
		}
	}
	raw, err := canonicalJSON(m)
	if err != nil {
		return m, err
	}
	m.Hash = Digest(raw)
	return m, nil
}

func discovery(start time.Time, data []Reach) Discovery {
	var d Discovery
	var times []float64
	for _, reach := range data {
		hours := float64(windowDays * 24)
		if reach.First != nil {
			hours = reach.First.Sub(start).Hours()
			times = append(times, hours)
			d.Reached++
		} else {
			d.Unreached++
		}
		d.RestrictedMeanHours += hours / denominator
		if len(reach.Days) > 1 {
			d.RepeatedOnAnotherDay++
		}
	}
	if len(times) >= denominator/2 {
		sort.Float64s(times)
		at := times[denominator/2-1]
		d.MedianHours = &at
	}
	return d
}

func quality(ctx context.Context, db queryer, w Window, q *SourceQuality) error {
	q.Scope = "UNOBSERVED"
	args := []any{w.Manifest.Experiment, w.Manifest.Snapshot, sqlTime(w.Start), sqlTime(w.End)}
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ingestion_duplicates WHERE experiment_id=? AND content_snapshot_version=? AND timestamp_utc>=? AND timestamp_utc<?`, args...).Scan(&q.Duplicates)
	if err != nil {
		return err
	}
	err = db.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN r.status='OK' THEN 1 ELSE 0 END),0),
 COALESCE(SUM(f.collisions_seen),0),
 COALESCE(SUM(CASE WHEN r.status IS NULL OR r.status!='OK' OR f.dead_lettered>0 OR f.lines_seen!=r.lines_seen THEN 1 ELSE 0 END),0)
 FROM ingestion_files f LEFT JOIN ingestion_reconciliations r ON r.ingestion_file_id=f.id
 WHERE EXISTS(SELECT 1 FROM request_facts e WHERE e.ingestion_file_id=f.id AND e.experiment_id=? AND e.content_snapshot_version=? AND e.timestamp_utc>=? AND e.timestamp_utc<?)
 OR EXISTS(SELECT 1 FROM ingestion_duplicates d WHERE d.ingestion_file_id=f.id AND d.experiment_id=? AND d.content_snapshot_version=? AND d.timestamp_utc>=? AND d.timestamp_utc<?)`, append(args, args...)...).Scan(&q.Files, &q.Collisions, &q.Failures)
	if err != nil {
		return err
	}
	err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ingestion_files f
		LEFT JOIN ingestion_reconciliations r ON r.ingestion_file_id=f.id
		WHERE NOT EXISTS (SELECT 1 FROM request_facts e WHERE e.ingestion_file_id=f.id)
		AND NOT EXISTS (SELECT 1 FROM ingestion_duplicates d WHERE d.ingestion_file_id=f.id)
		AND (f.dead_lettered>0 OR f.eof_seen=0 OR r.status IS NULL OR r.status!='OK')`).Scan(&q.UncertainFiles)
	if err != nil {
		return err
	}
	q.Failures += q.UncertainFiles
	if q.Files > 0 {
		q.Scope = "OBSERVED"
	}
	if q.Failures > 0 || q.Collisions > 0 || q.Unclassified > 0 {
		q.Scope = "DEGRADED"
	}
	return nil
}

func cells(pairs []PairResult, only, exclude string) Cells {
	c := Cells{}
	hit := func(r Reach) bool {
		if only != "" {
			return r.Providers[only] > 0
		}
		for p := range r.Providers {
			if p != exclude {
				return true
			}
		}
		return false
	}
	for _, p := range pairs {
		a, b := hit(p.V1), hit(p.V0)
		switch {
		case a && b:
			c.Both++
		case a:
			c.V1++
		case b:
			c.V0++
		default:
			c.Neither++
		}
	}
	return c
}

func (m Measurement) CSV(w io.Writer) error {
	c := csv.NewWriter(w)
	if err := c.Write([]string{"pair_id", "source_id", "hub", "v1_url", "v0_url", "v1_requests", "v0_requests", "first", "decision", "delta_pp"}); err != nil {
		return err
	}
	for _, p := range m.Pairs {
		if err := c.Write([]string{p.ID, p.Source, p.Hub, p.V1.URL, p.V0.URL, strconv.Itoa(p.V1.Requests), strconv.Itoa(p.V0.Requests), p.First, m.Coverage.Decision, fmt.Sprintf("%.2f", m.Coverage.Delta)}); err != nil {
			return err
		}
	}
	c.Flush()
	return c.Error()
}
