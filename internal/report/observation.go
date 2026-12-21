package report

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/hashcrab/hashcrab/internal/aggregate"
)

const AnalysisVersion = "baseline-report.v3"
const previousAnalysisVersion = "baseline-report.v2"

type Threshold struct {
	Code    string `json:"code"`
	Actual  int    `json:"actual"`
	Minimum int    `json:"minimum"`
	Passed  bool   `json:"passed"`
}

func Evaluate(o aggregate.Observation) []Threshold {
	complete := 0
	if o.Window.FrozenRun == o.RunID && o.RunID > 0 && o.Quality.Complete() {
		complete = 1
	}
	reach := Threshold{Code: "reached_sites", Minimum: 2}
	if o.Protocol == aggregate.PreviousProtocol && o.LegacyDomainReach != nil {
		reach.Code, reach.Actual = "reached_domains", o.Domains
	} else if o.SiteReach != nil {
		reach.Actual = o.ReachedSites
	}
	checks := []Threshold{
		{"data_complete", complete, 1, false},
		{"independent_providers", o.Total.Providers, 3, false},
		{"observations", o.Total.Pairs, 100, false},
		reach,
		{"reached_articles", o.Total.Coverage.Numerator, 30, false},
	}
	for i := range checks {
		checks[i].Passed = checks[i].Actual >= checks[i].Minimum
	}
	return checks
}

func Build(ctx context.Context, db *sql.DB, windowID string, persist bool) (Baseline, error) {
	w, err := aggregate.ReadWindow(ctx, db, windowID)
	if err != nil {
		return Baseline{}, err
	}
	if w.Version != aggregate.Version {
		return buildLegacy(ctx, db, windowID, persist)
	}
	if persist && w.FrozenRun == 0 {
		return Baseline{}, errors.New("observation window must be FROZEN before report snapshot")
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: !persist})
	if err != nil {
		return Baseline{}, err
	}
	defer tx.Rollback()
	if persist {
		if _, err = tx.ExecContext(ctx, "UPDATE report_snapshots SET id=id WHERE 0"); err != nil {
			return Baseline{}, err
		}
	}
	w, err = aggregate.ReadWindow(ctx, tx, windowID)
	if err != nil {
		return Baseline{}, err
	}
	var stored string
	err = tx.QueryRowContext(ctx, `SELECT payload_json FROM report_snapshots WHERE observation_window_id=? AND analysis_version IN (?,?) AND report_type='baseline' ORDER BY generated_at,id LIMIT 1`, w.ID, AnalysisVersion, previousAnalysisVersion).Scan(&stored)
	if err == nil {
		var existing Baseline
		if err = json.Unmarshal([]byte(stored), &existing); err != nil {
			return Baseline{}, err
		}
		return existing, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return Baseline{}, err
	}
	o, err := aggregate.ReadObservation(ctx, tx, w)
	if err != nil {
		return Baseline{}, err
	}
	r := Baseline{
		Schema: AnalysisVersion, AnalysisVersion: AnalysisVersion, ClassifierVersion: w.Classifier, RegistryVersion: w.Registry, AggregationVersion: w.Version,
		ObservationWindow: w.ID, WindowStart: w.Start.Format(time.RFC3339Nano), WindowEnd: w.End.Format(time.RFC3339Nano),
		GeneratedAt: time.Now().UTC().Format(time.RFC3339Nano), InputWatermark: o.Input, ProviderAgentFamilies: o.Total.Providers,
		ProviderPageObservations: o.Total.Pairs, ExperimentalPagesReached: o.Total.Coverage.Numerator, SiteReach: o.SiteReach,
		SafetyInterventions: len(o.Safety), Preview: w.FrozenRun == 0, Observation: &o, Thresholds: Evaluate(o),
		ResultStatus: "SUFFICIENT", DataCompleteness: "COMPLETE",
		Limitations: []string{"Cross-site comparisons are descriptive.", "Successful HTTP delivery alone cannot establish reading, citation, indexing or training.", "Agent purpose describes the registry entry. Counts do not measure people."},
	}
	if o.Protocol == aggregate.PreviousProtocol {
		r.Schema, r.AnalysisVersion = previousAnalysisVersion, previousAnalysisVersion
		r.MachineTrafficDomains = &o.MachineDomains
	} else {
		r.Limitations[0] = "Three content sites share one registered domain. Cross-site comparisons are descriptive."
	}
	switch {
	case r.Preview:
		r.DataCompleteness = "PRELIMINARY"
	case o.Quality.Uncertain > 0 || o.Quality.Files == 0:
		r.DataCompleteness = "UNCERTAIN"
	case !o.Quality.Complete():
		r.DataCompleteness = "DEGRADED"
	}
	for _, threshold := range r.Thresholds {
		if !threshold.Passed {
			r.ResultStatus = "INSUFFICIENT_DATA"
			r.Reasons = append(r.Reasons, fmt.Sprintf("%s: %d / %d", threshold.Code, threshold.Actual, threshold.Minimum))
		}
	}
	for _, m := range o.Packages {
		r.PackageResults = append(r.PackageResults, PackageResult{m.Site, m.Treatment, m.Pairs, m.Coverage.Numerator, m.Deliveries, m.Machine.Numerator})
	}
	unsigned, err := json.Marshal(r)
	if err != nil {
		return Baseline{}, err
	}
	sum := sha256.Sum256(unsigned)
	r.PayloadHash = hex.EncodeToString(sum[:])
	if persist {
		payload, err := json.Marshal(r)
		if err != nil {
			return Baseline{}, err
		}
		id := "baseline-" + w.ID + "-" + r.PayloadHash[:16]
		_, err = tx.ExecContext(ctx, `INSERT INTO report_snapshots(id,report_type,analysis_version,classifier_version,registry_version,aggregation_version,observation_window_id,generated_at,payload_json,payload_hash)
			VALUES(?,?,?,?,?,?,?,?,?,?)`, id, "baseline", r.AnalysisVersion, w.Classifier, w.Registry, w.Version, w.ID, r.GeneratedAt, string(payload), r.PayloadHash)
		if err != nil {
			return Baseline{}, err
		}
	}
	return r, tx.Commit()
}

func FreezeWindow(ctx context.Context, db *sql.DB, windowID string) error {
	w, err := aggregate.ReadWindow(ctx, db, windowID)
	if err != nil {
		return err
	}
	if w.Version != aggregate.Version {
		return freezeLegacy(ctx, db, windowID)
	}
	return aggregate.Seal(ctx, db, windowID, time.Now())
}
