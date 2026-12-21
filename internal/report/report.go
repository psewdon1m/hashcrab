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

const legacyAnalysisVersion = "baseline-report.v1"

type PackageResult struct {
	SiteID                   string `json:"siteId"`
	TreatmentID              string `json:"treatmentId"`
	ProviderPageObservations int    `json:"providerPageObservations"`
	ReachedPages             int    `json:"reachedPages"`
	RequestCount             int    `json:"requestCount"`
	MachinePairs             int    `json:"machinePairs"`
}

type Baseline struct {
	Schema                   string `json:"schema"`
	AnalysisVersion          string `json:"analysisVersion"`
	ClassifierVersion        string `json:"classifierVersion"`
	RegistryVersion          string `json:"registryVersion"`
	AggregationVersion       string `json:"aggregationVersion"`
	ObservationWindow        string `json:"observationWindow"`
	WindowStart              string `json:"windowStart"`
	WindowEnd                string `json:"windowEnd"`
	GeneratedAt              string `json:"generatedAt"`
	InputWatermark           string `json:"inputWatermark"`
	DataCompleteness         string `json:"dataCompleteness"`
	SafetyInterventions      int    `json:"safetyInterventions"`
	ProviderAgentFamilies    int    `json:"providerAgentFamilies"`
	ProviderPageObservations int    `json:"providerPageObservations"`
	ExperimentalPagesReached int    `json:"experimentalPagesReached"`
	*aggregate.SiteReach
	MachineTrafficDomains *int                   `json:"machineTrafficDomains,omitempty"`
	ResultStatus          string                 `json:"resultStatus"`
	PackageResults        []PackageResult        `json:"packageResults"`
	Limitations           []string               `json:"limitations"`
	PayloadHash           string                 `json:"payloadHash"`
	Preview               bool                   `json:"preview,omitempty"`
	Observation           *aggregate.Observation `json:"observation,omitempty"`
	Thresholds            []Threshold            `json:"thresholds,omitempty"`
	Reasons               []string               `json:"reasons,omitempty"`
}

func buildLegacy(ctx context.Context, db *sql.DB, windowID string, persist bool) (Baseline, error) {
	var start, end, classifier, registry, aggregation, status string
	err := db.QueryRowContext(ctx, `SELECT starts_at,ends_at,classifier_version,registry_version,aggregation_version,status FROM observation_windows WHERE id=?`, windowID).Scan(&start, &end, &classifier, &registry, &aggregation, &status)
	if err != nil {
		return Baseline{}, err
	}
	if persist && status != "FROZEN" {
		return Baseline{}, errors.New("observation window must be FROZEN before report snapshot")
	}
	if persist {
		var payload string
		err = db.QueryRowContext(ctx, `SELECT payload_json FROM report_snapshots WHERE report_type='baseline' AND analysis_version=? AND observation_window_id=? AND classifier_version=? AND registry_version=? AND aggregation_version=? ORDER BY generated_at LIMIT 1`,
			legacyAnalysisVersion, windowID, classifier, registry, aggregation).Scan(&payload)
		if err == nil {
			var existing Baseline
			if json.Unmarshal([]byte(payload), &existing) == nil {
				return existing, nil
			}
		}
		if err != sql.ErrNoRows {
			return Baseline{}, err
		}
	}
	var runID int64
	var watermark string
	err = db.QueryRowContext(ctx, `SELECT id,input_watermark FROM aggregation_runs WHERE window_id=? AND status='COMPLETED' ORDER BY id DESC LIMIT 1`, windowID).Scan(&runID, &watermark)
	if err != nil {
		return Baseline{}, err
	}
	r := Baseline{Schema: "baseline-report.v1", AnalysisVersion: legacyAnalysisVersion, ClassifierVersion: classifier, RegistryVersion: registry, AggregationVersion: aggregation,
		ObservationWindow: windowID, WindowStart: start, WindowEnd: end, GeneratedAt: time.Now().UTC().Format(time.RFC3339Nano), InputWatermark: watermark,
		Limitations: []string{"Cross-site comparisons are descriptive case studies.", "Package effects do not identify individual mechanism effects.", "Request count is a secondary metric.", "Endpoint-level repeat identity is approximate across key epochs."}}
	var mismatches int
	db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ingestion_reconciliations WHERE status!='OK'`).Scan(&mismatches)
	r.DataCompleteness = "COMPLETE"
	if mismatches > 0 {
		r.DataCompleteness = "DEGRADED"
	}
	db.QueryRowContext(ctx, `SELECT COUNT(*) FROM safety_action_events WHERE started_at<? AND COALESCE(ended_at,?)>=?`, end, end, start).Scan(&r.SafetyInterventions)
	db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT provider_id||':'||agent_id),COUNT(*),COUNT(DISTINCT page_id) FROM provider_page_observations WHERE aggregation_run_id=?`, runID).Scan(&r.ProviderAgentFamilies, &r.ProviderPageObservations, &r.ExperimentalPagesReached)
	r.MachineTrafficDomains = new(int)
	db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT p.site_id) FROM provider_page_observations o JOIN pages p ON p.id=o.page_id WHERE o.aggregation_run_id=? AND o.machine_rep_seen=1`, runID).Scan(r.MachineTrafficDomains)
	rows, err := db.QueryContext(ctx, `SELECT site_id,treatment_id,provider_page_observations,reached_pages,request_count,machine_pairs FROM experiment_summary WHERE aggregation_run_id=? ORDER BY site_id,treatment_id`, runID)
	if err != nil {
		return Baseline{}, err
	}
	for rows.Next() {
		var item PackageResult
		if err := rows.Scan(&item.SiteID, &item.TreatmentID, &item.ProviderPageObservations, &item.ReachedPages, &item.RequestCount, &item.MachinePairs); err != nil {
			rows.Close()
			return Baseline{}, err
		}
		r.PackageResults = append(r.PackageResults, item)
	}
	if err := rows.Close(); err != nil {
		return Baseline{}, err
	}
	r.ResultStatus = "INSUFFICIENT_DATA"
	if r.DataCompleteness == "COMPLETE" && r.ProviderAgentFamilies >= 3 && r.ProviderPageObservations >= 100 && *r.MachineTrafficDomains >= 2 && r.ExperimentalPagesReached >= 30 {
		r.ResultStatus = "SUFFICIENT"
	}
	unsigned := r
	unsigned.PayloadHash = ""
	body, _ := json.Marshal(unsigned)
	sum := sha256.Sum256(body)
	r.PayloadHash = hex.EncodeToString(sum[:])
	if persist {
		payload, _ := json.Marshal(r)
		id := "baseline-" + windowID + "-" + r.PayloadHash[:16]
		_, err = db.ExecContext(ctx, `INSERT INTO report_snapshots(id,report_type,analysis_version,classifier_version,registry_version,aggregation_version,observation_window_id,generated_at,payload_json,payload_hash)
			VALUES(?,?,?,?,?,?,?,?,?,?)`, id, "baseline", legacyAnalysisVersion, classifier, registry, aggregation, windowID, r.GeneratedAt, string(payload), r.PayloadHash)
		if err != nil {
			return Baseline{}, fmt.Errorf("persist baseline report: %w", err)
		}
	}
	return r, nil
}

func freezeLegacy(ctx context.Context, db *sql.DB, windowID string) error {
	res, err := db.ExecContext(ctx, `UPDATE observation_windows SET status='FROZEN',frozen_at=? WHERE id=? AND status IN ('PREPARED','RUNNING')`, time.Now().UTC().Format(time.RFC3339Nano), windowID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return errors.New("window not found or already frozen")
	}
	return nil
}
