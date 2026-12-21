package aggregate

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

const Version = "aggregate.v2"

type Result struct {
	RunID                    int64   `json:"runId"`
	WindowID                 string  `json:"windowId"`
	InputWatermark           string  `json:"inputWatermark"`
	ProviderPageObservations int     `json:"providerPageObservations"`
	MachineAdoption          float64 `json:"machineAdoption"`
	RepeatProviderPageRate   float64 `json:"repeatProviderPageRate"`
}

func runLegacy(ctx context.Context, db *sql.DB, windowID string) (Result, error) {
	var start, end, classifierVersion, registryVersion, aggregationVersion string
	err := db.QueryRowContext(ctx, `SELECT starts_at,ends_at,classifier_version,registry_version,aggregation_version
		FROM observation_windows WHERE id=?`, windowID).Scan(&start, &end, &classifierVersion, &registryVersion, &aggregationVersion)
	if err != nil {
		return Result{}, err
	}
	var factWatermark, classWatermark string
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(ingested_at),'') FROM request_facts`).Scan(&factWatermark); err != nil {
		return Result{}, err
	}
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(classified_at),'') FROM classification_events WHERE classifier_version=? AND registry_version=?`, classifierVersion, registryVersion).Scan(&classWatermark); err != nil {
		return Result{}, err
	}
	watermark := factWatermark + "|" + classWatermark
	var existingRun int64
	err = db.QueryRowContext(ctx, `SELECT id FROM aggregation_runs WHERE window_id=? AND classifier_version=? AND registry_version=? AND input_watermark=? AND version=? AND status='COMPLETED' ORDER BY id DESC LIMIT 1`, windowID, classifierVersion, registryVersion, watermark, aggregationVersion).Scan(&existingRun)
	if err == nil {
		return resultForRun(ctx, db, windowID, watermark, existingRun)
	}
	if err != sql.ErrNoRows {
		return Result{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO aggregation_runs(aggregation_type,window_id,window_start,window_end,classifier_version,registry_version,input_watermark,started_at,status,version)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, "provider_page", windowID, start, end, classifierVersion, registryVersion, watermark, now, "RUNNING", aggregationVersion)
	if err != nil {
		return Result{}, err
	}
	runID, err := res.LastInsertId()
	if err != nil {
		return Result{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO provider_page_observations(
		window_id,provider_id,agent_id,page_id,treatment_id,first_seen_at,last_seen_at,request_count,content_request_count,
		machine_rep_request_count,distinct_active_days,machine_rep_seen,gateway_seen,offer_seen,aggregation_run_id)
		SELECT ?,ce.provider_id,ce.agent_id,rf.page_id,ea.treatment_id,MIN(rf.timestamp),MAX(rf.timestamp),COUNT(*),
		SUM(CASE WHEN rf.method IN ('GET','HEAD') AND rf.route_class IN ('content_html','content_markdown','content_json','evidence_api') THEN 1 ELSE 0 END),
		SUM(CASE WHEN rf.method IN ('GET','HEAD') AND rf.route_class IN ('content_markdown','content_json','evidence_api') THEN 1 ELSE 0 END),
		COUNT(DISTINCT substr(rf.timestamp,1,10)),
		MAX(CASE WHEN rf.route_class IN ('content_markdown','content_json','evidence_api') THEN 1 ELSE 0 END),
		MAX(CASE WHEN rf.route_class='c4c_manifest' THEN 1 ELSE 0 END),
		MAX(CASE WHEN rf.route_class='c4c_offer' THEN 1 ELSE 0 END),
		?
		FROM request_facts rf
		JOIN classification_events ce ON ce.request_id=rf.request_id AND ce.classifier_version=? AND ce.registry_version=?
		JOIN experiment_assignments ea ON ea.experiment_id=rf.experiment_id AND ea.page_id=rf.page_id
		WHERE rf.timestamp>=? AND rf.timestamp<? AND rf.traffic_origin='external'
		  AND ce.identity_confidence IN ('CRYPTOGRAPHIC','VERIFIED_CIDR','VERIFIED_DNS')
		  AND ce.provider_id IS NOT NULL AND ce.agent_id IS NOT NULL
		GROUP BY ce.provider_id,ce.agent_id,rf.page_id,ea.treatment_id`,
		windowID, runID, classifierVersion, registryVersion, start, end)
	if err != nil {
		return Result{}, fmt.Errorf("aggregate provider-page: %w", err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO site_summary(window_id,site_id,provider_agents,provider_page_observations,reached_pages,machine_representation_pairs,requests,aggregation_run_id)
		SELECT ?,p.site_id,COUNT(DISTINCT o.provider_id||':'||o.agent_id),COUNT(*),COUNT(DISTINCT o.page_id),
		SUM(o.machine_rep_seen),SUM(o.request_count),?
		FROM provider_page_observations o JOIN pages p ON p.id=o.page_id
		WHERE o.aggregation_run_id=? GROUP BY p.site_id`, windowID, runID, runID)
	if err != nil {
		return Result{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO experiment_summary(window_id,site_id,treatment_id,provider_page_observations,reached_pages,request_count,machine_pairs,aggregation_run_id)
		SELECT ?,p.site_id,o.treatment_id,COUNT(*),COUNT(DISTINCT o.page_id),SUM(o.request_count),SUM(o.machine_rep_seen),?
		FROM provider_page_observations o JOIN pages p ON p.id=o.page_id
		WHERE o.aggregation_run_id=? GROUP BY p.site_id,o.treatment_id`, windowID, runID, runID)
	if err != nil {
		return Result{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE aggregation_runs SET completed_at=?,status='COMPLETED' WHERE id=?`, time.Now().UTC().Format(time.RFC3339Nano), runID); err != nil {
		return Result{}, err
	}
	if err := tx.Commit(); err != nil {
		return Result{}, err
	}
	return resultForRun(ctx, db, windowID, watermark, runID)
}

func resultForRun(ctx context.Context, db *sql.DB, windowID, watermark string, runID int64) (Result, error) {
	result := Result{RunID: runID, WindowID: windowID, InputWatermark: watermark}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*),
		COALESCE(1.0*SUM(CASE WHEN treatment_id IN ('machine','gateway') THEN machine_rep_seen ELSE 0 END)/NULLIF(SUM(CASE WHEN treatment_id IN ('machine','gateway') THEN 1 ELSE 0 END),0),0),
		COALESCE(1.0*SUM(CASE WHEN distinct_active_days>=2 THEN 1 ELSE 0 END)/NULLIF(COUNT(*),0),0)
		FROM provider_page_observations WHERE aggregation_run_id=?`, runID).Scan(&result.ProviderPageObservations, &result.MachineAdoption, &result.RepeatProviderPageRate); err != nil {
		return Result{}, err
	}
	if result.MachineAdoption > 1 {
		return Result{}, fmt.Errorf("machine adoption invariant violated: %f", result.MachineAdoption)
	}
	return result, nil
}
