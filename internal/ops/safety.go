package ops

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
)

type SafetyState struct {
	Mode        string   `json:"mode"`
	DiskPercent int      `json:"diskPercent"`
	Actions     []string `json:"actions"`
	UpdatedAt   string   `json:"updatedAt"`
	Policy      string   `json:"policyVersion"`
}

func EvaluateSafety(limits config.LimitsConfig, diskPercent int) SafetyState {
	state := SafetyState{Mode: "NORMAL", DiskPercent: diskPercent, Policy: "safety.v1"}
	switch {
	case diskPercent >= limits.DiskCriticalPercent:
		state.Mode = "CRITICAL"
		state.Actions = []string{"disable_probe_endpoints", "disable_optional_machine_endpoints", "rate_limit_unknown_automation"}
	case diskPercent >= limits.DiskSafetyPercent:
		state.Mode = "SAFETY"
		state.Actions = []string{"disable_probe_endpoints", "rate_limit_agent_endpoints", "rate_limit_unknown_automation"}
	case diskPercent >= limits.DiskLimitedPercent:
		state.Mode = "LIMITED"
		state.Actions = []string{"disable_probe_endpoints", "disable_debug_logging"}
	case diskPercent >= limits.DiskWarningPercent:
		state.Mode = "WARNING"
		state.Actions = []string{"operator_warning"}
	}
	return state
}

func ApplySafety(ctx context.Context, db *sql.DB, limits config.LimitsConfig, diskPercent int, statePath, nginxInclude string, now time.Time) (SafetyState, error) {
	state := EvaluateSafety(limits, diskPercent)
	state.UpdatedAt = now.UTC().Format(time.RFC3339Nano)
	previousMode := "NORMAL"
	if data, err := os.ReadFile(statePath); err == nil {
		var previous SafetyState
		if json.Unmarshal(data, &previous) == nil {
			previousMode = previous.Mode
		}
	}
	if previousMode != state.Mode {
		if previousMode != "NORMAL" {
			_, _ = db.ExecContext(ctx, `UPDATE safety_action_events SET ended_at=? WHERE action_key=? AND ended_at IS NULL`, state.UpdatedAt, "disk-mode-"+previousMode)
		}
		if state.Mode != "NORMAL" {
			actions, _ := json.Marshal(state.Actions)
			_, err := db.ExecContext(ctx, `INSERT INTO safety_action_events(action_key,action,started_at,reason,policy_version,affected_routes_json,affected_classes_json)
				VALUES(?,?,?,?,?,?,?) ON CONFLICT(action_key) DO UPDATE SET started_at=excluded.started_at,ended_at=NULL,reason=excluded.reason,affected_routes_json=excluded.affected_routes_json`,
				"disk-mode-"+state.Mode, "disk_"+state.Mode, state.UpdatedAt, fmt.Sprintf("disk_usage_%d_percent", diskPercent), state.Policy, string(actions), "[\"unknown_automation\"]")
			if err != nil {
				return SafetyState{}, err
			}
		}
	}
	if err := atomicJSON(statePath, state, 0o640); err != nil {
		return SafetyState{}, err
	}
	if nginxInclude != "" {
		content := fmt.Sprintf("# Generated safety state; do not edit.\nset $hashcrab_safety_mode \"%s\";\n", state.Mode)
		if err := atomicWrite(nginxInclude, []byte(content), 0o640); err != nil {
			return SafetyState{}, err
		}
	}
	return state, nil
}

func atomicJSON(path string, value any, mode os.FileMode) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWrite(path, data, mode)
}
func atomicWrite(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
