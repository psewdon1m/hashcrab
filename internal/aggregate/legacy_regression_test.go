package aggregate

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestLegacyAssignmentJoinDropsDiscovery(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var result int
	err = db.QueryRow(`WITH request_facts(experiment_id,page_id,route_class) AS (VALUES('e',NULL,'c4c_manifest')),
		experiment_assignments(experiment_id,page_id) AS (VALUES('e','article'))
		SELECT COUNT(*) FROM request_facts rf
		JOIN experiment_assignments ea ON ea.experiment_id=rf.experiment_id AND ea.page_id=rf.page_id
		WHERE rf.route_class='c4c_manifest'`).Scan(&result)
	if err != nil || result != 0 {
		t.Fatalf("legacy discovery = %d, want 0 reproducing bug: %v", result, err)
	}
}
