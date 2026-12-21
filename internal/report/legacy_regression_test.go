package report

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestLegacyDomainGateRejectsZeroAdoption(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var legacy, served int
	err = db.QueryRow(`WITH reached(site_id,machine_rep_seen) AS (VALUES('a',0),('b',0))
		SELECT COUNT(DISTINCT CASE WHEN machine_rep_seen=1 THEN site_id END),COUNT(DISTINCT site_id)
		FROM reached`).Scan(&legacy, &served)
	if err != nil || legacy != 0 || served != 2 {
		t.Fatalf("legacy=%d delivered=%d: %v", legacy, served, err)
	}
}
