package control

import (
	"context"
	"testing"
)

// Retain the original query to demonstrate the multiplication independently of its replacement.
func TestLegacyExperimentSummaryMultipliesRows(t *testing.T) {
	server, store := testServer(t)
	defer store.Close()
	var result int
	err := server.DB.QueryRowContext(context.Background(), `
		WITH RECURSIVE assignments(n, treatment_id) AS (
			SELECT 1,'machine' UNION ALL SELECT n+1,treatment_id FROM assignments WHERE n<72
		), experiment_summary(treatment_id,provider_page_observations) AS (VALUES('machine',1))
		SELECT SUM(es.provider_page_observations) FROM assignments ea
		LEFT JOIN experiment_summary es ON es.treatment_id=ea.treatment_id`).Scan(&result)
	if err != nil || result != 72 {
		t.Fatalf("legacy join = %d, want 72 reproducing bug: %v", result, err)
	}
}
