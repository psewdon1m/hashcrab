package corpus

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
)

func ReadManifest(path string) (Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, err
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return Manifest{}, err
	}
	if manifest.Schema != "corpus-manifest.v1" || manifest.ManifestHash == "" {
		return Manifest{}, fmt.Errorf("invalid corpus manifest")
	}
	return manifest, validateManifest(manifest)
}

func validateManifest(manifest Manifest) error {
	unsigned := manifest
	unsigned.ManifestHash = ""
	canonical, err := json.Marshal(unsigned)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(canonical)
	if manifest.Schema != "corpus-manifest.v1" || hex.EncodeToString(sum[:]) != manifest.ManifestHash {
		return fmt.Errorf("corpus manifest hash mismatch")
	}
	return nil
}

func Import(ctx context.Context, db *sql.DB, cfg config.Config, manifest Manifest) error {
	if err := validateImport(cfg, manifest); err != nil {
		return err
	}
	tx, err := beginImport(ctx, db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = importManifest(ctx, tx, cfg, manifest); err != nil {
		return err
	}
	return tx.Commit()
}

// ImportAndPrepareWindow publishes the corpus, registry changes and denominator
// in one transaction. The registry callback only applies already available data.
func ImportAndPrepareWindow(ctx context.Context, db *sql.DB, cfg config.Config, manifest Manifest,
	windowID, classifierVersion, aggregationVersion string, updateRegistry func(context.Context, *sql.Tx, config.RegistryConfig) error) error {
	if err := validateImport(cfg, manifest); err != nil {
		return err
	}
	tx, err := beginImport(ctx, db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = importManifest(ctx, tx, cfg, manifest); err != nil {
		return err
	}
	if updateRegistry != nil {
		if err = updateRegistry(ctx, tx, cfg.Registry); err != nil {
			return err
		}
	}
	if err = prepareWindow(ctx, tx, cfg, windowID, classifierVersion, aggregationVersion); err != nil {
		return err
	}
	return tx.Commit()
}

func beginImport(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	// Acquire the writer lock before reading compatibility checks.
	if _, err = tx.ExecContext(ctx, "UPDATE observation_windows SET id=id WHERE 0"); err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}

func validateImport(cfg config.Config, manifest Manifest) error {
	if err := validateManifest(manifest); err != nil {
		return err
	}
	return validateImportConfig(cfg, manifest)
}

func importManifest(ctx context.Context, tx *sql.Tx, cfg config.Config, manifest Manifest) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	var oldHash string
	var oldExperiment, oldManifest sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT manifest_hash,experiment_id,manifest_json FROM content_snapshots WHERE id=?`, manifest.SnapshotVersion).Scan(&oldHash, &oldExperiment, &oldManifest)
	if err == nil {
		if oldHash != manifest.ManifestHash || (oldExperiment.Valid && oldExperiment.String != manifest.ExperimentID) {
			return fmt.Errorf("immutable snapshot mismatch for %s", manifest.SnapshotVersion)
		}

	} else if err != sql.ErrNoRows {
		return err
	}
	var protocol, seed, batch string
	err = tx.QueryRowContext(ctx, `SELECT protocol_version,seed_version,publication_batch FROM experiments WHERE id=?`, manifest.ExperimentID).Scan(&protocol, &seed, &batch)
	switch {
	case err == nil:
		if protocol != manifest.ProtocolVersion || seed != manifest.SeedVersion || batch != cfg.Experiment.PublicationBatch {
			return fmt.Errorf("immutable experiment mismatch for %s", manifest.ExperimentID)
		}
	case err != sql.ErrNoRows:
		return err
	case oldManifest.Valid:
		return fmt.Errorf("snapshot %s has no experiment %s", manifest.SnapshotVersion, manifest.ExperimentID)
	}
	if oldManifest.Valid {
		for _, p := range manifest.Pages {
			if p.TreatmentID == "" {
				continue
			}
			match, err := assignmentMatches(ctx, tx, manifest, p)
			if err != nil {
				return err
			}
			if !match {
				return fmt.Errorf("missing immutable assignment for %s", p.ID)
			}
		}
		return nil
	}
	for _, site := range manifest.Sites {
		if _, err := tx.ExecContext(ctx, `INSERT INTO sites(id,public_hostname,agent_hostname,name,topic_type,language,status,created_at)
			VALUES(?,?,?,?,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET public_hostname=excluded.public_hostname,agent_hostname=excluded.agent_hostname,name=excluded.name,topic_type=excluded.topic_type,language=excluded.language`,
			site.ID, site.PublicHostname, site.AgentHostname, site.Name, site.TopicType, site.Language, "PREPARED", now); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO experiments(id,protocol_version,seed_version,publication_batch,status,created_at)
		VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`,
		manifest.ExperimentID, manifest.ProtocolVersion, manifest.SeedVersion, cfg.Experiment.PublicationBatch, "PREPARED", now); err != nil {
		return err
	}
	treatments := []struct {
		id, name, capabilities string
		ordinal                int
	}{
		{"base", "Base Package", "[\"html\"]", 1},
		{"machine", "Machine Package", "[\"html\",\"markdown\",\"json\",\"evidence\"]", 2},
		{"gateway", "Gateway Package", "[\"html\",\"markdown\",\"json\",\"evidence\",\"agent\",\"manifest\"]", 3},
	}
	for _, treatment := range treatments {
		if _, err := tx.ExecContext(ctx, `INSERT INTO treatments(experiment_id,id,name,ordinal,capabilities_json)
			VALUES(?,?,?,?,?) ON CONFLICT(experiment_id,id) DO NOTHING`,
			manifest.ExperimentID, treatment.id, treatment.name, treatment.ordinal, treatment.capabilities); err != nil {
			return err
		}
	}
	for _, page := range manifest.Pages {
		if _, err := tx.ExecContext(ctx, `INSERT INTO pages(id,site_id,stable_id,canonical_path,hub_id,page_type,complexity_tier,publication_batch,published_at,content_modified_at)
			VALUES(?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET canonical_path=excluded.canonical_path,hub_id=excluded.hub_id,page_type=excluded.page_type,
			complexity_tier=excluded.complexity_tier,publication_batch=excluded.publication_batch,published_at=excluded.published_at,
			content_modified_at=excluded.content_modified_at`,
			page.ID, page.SiteID, page.StableID, page.CanonicalPath, nullIfEmpty(page.HubID), page.PageType,
			nullIfEmpty(page.ComplexityTier), nullIfEmpty(page.PublicationBatch), page.PublishedAt, page.ContentModifiedAt); err != nil {
			return err
		}
		if page.TreatmentID == "" {
			continue
		}
		match, err := assignmentMatches(ctx, tx, manifest, page)
		if err != nil {
			return err
		}
		if match {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO experiment_assignments(experiment_id,page_id,stratum_id,treatment_id,randomization_seed_version,assigned_at,assignment_hash)
			VALUES(?,?,?,?,?,?,?)`, manifest.ExperimentID, page.ID, page.StratumID, page.TreatmentID, manifest.SeedVersion, now, page.AssignmentHash); err != nil {
			return err
		}
	}
	payload, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO content_snapshots(id,version,generator_version,manifest_hash,created_at,status,experiment_id,manifest_json)
		VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET experiment_id=excluded.experiment_id,manifest_json=excluded.manifest_json WHERE content_snapshots.manifest_json IS NULL`,
		manifest.SnapshotVersion, manifest.SnapshotVersion, manifest.GeneratorVersion, manifest.ManifestHash, now, "PREPARED", manifest.ExperimentID, string(payload)); err != nil {
		return err
	}
	for _, page := range manifest.Pages {
		artifacts, _ := json.Marshal(page.Artifacts)
		if _, err := tx.ExecContext(ctx, `INSERT INTO content_snapshot_pages(snapshot_id,page_id,treatment_id,published_at,canonical_hash,artifacts_json)
			VALUES(?,?,?,?,?,?) ON CONFLICT(snapshot_id,page_id) DO NOTHING`,
			manifest.SnapshotVersion, page.ID, nullIfEmpty(page.TreatmentID), page.PublishedAt, page.CanonicalHash, string(artifacts)); err != nil {
			return err
		}
	}
	return nil
}

func validateImportConfig(cfg config.Config, m Manifest) error {
	exp := cfg.Experiment
	if m.ExperimentID != exp.ID || m.SnapshotVersion != exp.SnapshotVersion ||
		m.ProtocolVersion != exp.ProtocolVersion || m.GeneratorVersion != exp.GeneratorVersion ||
		m.LLMSTxtEnabled != exp.LLMSTxtEnabled || !sameMoment(m.PlannedPublishedAt, exp.PlannedPublishedAt) {
		return fmt.Errorf("manifest/config experiment mismatch")
	}
	if m.SeedVersion != exp.Seed {
		return fmt.Errorf("manifest/config experiment seed mismatch")
	}
	if len(m.Sites) != 3 || len(m.Sites) != len(cfg.Sites) || len(m.Pages) != 243 {
		return fmt.Errorf("manifest has %d sites and %d pages, want 3 sites and 243 pages", len(m.Sites), len(m.Pages))
	}
	sites := map[string]config.SiteConfig{}
	for _, site := range m.Sites {
		if _, exists := sites[site.ID]; exists {
			return fmt.Errorf("duplicate manifest site %s", site.ID)
		}
		for _, expected := range cfg.Sites {
			if expected.ID == site.ID && expected.PublicHostname == site.PublicHostname && expected.AgentHostname == site.AgentHostname &&
				expected.Name == site.Name && expected.Language == site.Language && expected.TopicType == site.TopicType && expected.Author == site.Author {
				sites[site.ID] = expected
				break
			}
		}
		if _, ok := sites[site.ID]; !ok {
			return fmt.Errorf("manifest/config mismatch for site %s", site.ID)
		}
	}
	hubs := map[string]config.HubConfig{}
	requiredPages := map[string]string{}
	strata := map[string][]string{}
	for _, site := range sites {
		if len(site.Hubs) != 4 {
			return fmt.Errorf("site %s needs four hubs", site.ID)
		}
		requiredPages[site.ID+"/"] = "home"
		for _, path := range []string{"/about/", "/methodology/", "/sources/", "/automation-policy/"} {
			requiredPages[site.ID+path] = "trust"
		}
		for _, hub := range site.Hubs {
			hubKey := site.ID + "/" + hub.ID
			if _, exists := hubs[hubKey]; exists {
				return fmt.Errorf("duplicate configured hub %s", hubKey)
			}
			hubs[hubKey] = hub
			requiredPages[site.ID+"/topics/"+hub.ID+"/"] = "hub"
			for _, tier := range []string{"low", "medium", "high"} {
				strata[hubKey+"/"+tier+"/"+exp.PublicationBatch] = nil
			}
		}
	}
	seenPaths := map[string]bool{}
	pages := map[string]Page{}
	for _, p := range m.Pages {
		site, ok := sites[p.SiteID]
		if !ok {
			return fmt.Errorf("unconfigured site %s for page %s", p.SiteID, p.ID)
		}
		if _, ok = pages[p.ID]; ok {
			return fmt.Errorf("duplicate manifest page %s", p.ID)
		}
		pages[p.ID] = p
		if p.CanonicalURL != "https://"+site.PublicHostname+p.CanonicalPath {
			return fmt.Errorf("manifest/config canonical host mismatch for %s", p.ID)
		}
		pathKey := p.SiteID + p.CanonicalPath
		if seenPaths[pathKey] {
			return fmt.Errorf("duplicate manifest path %s", pathKey)
		}
		seenPaths[pathKey] = true
		hubKey := p.SiteID + "/" + p.HubID
		hub, knownHub := hubs[hubKey]
		if p.PageType == "hub" && (!knownHub || hub.Title != p.Title || p.CanonicalPath != "/topics/"+hub.ID+"/") {
			return fmt.Errorf("manifest/config hub mismatch for %s", p.ID)
		}
		expected, required := requiredPages[pathKey]
		if p.PageType != "article" {
			if !required || expected != p.PageType {
				return fmt.Errorf("unexpected %s page at %s", p.PageType, pathKey)
			}
			delete(requiredPages, pathKey)
			if p.TreatmentID != "" || p.AssignmentHash != "" || p.StratumID != "" {
				return fmt.Errorf("unexpected assignment for page %s", p.ID)
			}
			continue
		}
		if p.PublicationBatch != exp.PublicationBatch {
			return fmt.Errorf("manifest/config publication batch mismatch for %s", p.ID)
		}
		if required || !sameMoment(p.PublishedAt, exp.PlannedPublishedAt) {
			return fmt.Errorf("article %s conflicts with a required route or publication time", p.ID)
		}
		_, knownStratum := strata[p.StratumID]
		if !knownHub || !knownStratum || p.StratumID != hubKey+"/"+p.ComplexityTier+"/"+exp.PublicationBatch {
			return fmt.Errorf("manifest/config stratum mismatch for %s", p.ID)
		}
		strata[p.StratumID] = append(strata[p.StratumID], p.ID)
	}
	if len(requiredPages) > 0 {
		return fmt.Errorf("manifest is missing %d required pages", len(requiredPages))
	}
	for stratum, ids := range strata {
		assignments, err := Assign(exp.Seed, stratum, ids)
		if err != nil {
			return err
		}
		for _, a := range assignments {
			p := pages[a.PageID]
			if a.TreatmentID != p.TreatmentID || a.AssignmentHash != p.AssignmentHash {
				return fmt.Errorf("manifest/config assignment mismatch for %s", p.ID)
			}
		}
	}
	return nil
}

func assignmentMatches(ctx context.Context, tx *sql.Tx, m Manifest, p Page) (bool, error) {
	var treatment, hash, stratum, seed string
	err := tx.QueryRowContext(ctx, `SELECT treatment_id,assignment_hash,stratum_id,randomization_seed_version
		FROM experiment_assignments WHERE experiment_id=? AND page_id=?`, m.ExperimentID, p.ID).Scan(&treatment, &hash, &stratum, &seed)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if treatment != p.TreatmentID || hash != p.AssignmentHash || stratum != p.StratumID || seed != m.SeedVersion {
		return false, fmt.Errorf("immutable assignment mismatch for %s", p.ID)
	}
	return true, nil
}

func sameMoment(a, b string) bool {
	first, err := time.Parse(time.RFC3339Nano, a)
	second, err2 := time.Parse(time.RFC3339Nano, b)
	return err == nil && err2 == nil && first.Equal(second)
}

func PrepareWindow(ctx context.Context, db *sql.DB, cfg config.Config, windowID, classifierVersion, aggregationVersion string) error {
	tx, err := beginImport(ctx, db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = prepareWindow(ctx, tx, cfg, windowID, classifierVersion, aggregationVersion); err != nil {
		return err
	}
	return tx.Commit()
}

func prepareWindow(ctx context.Context, tx *sql.Tx, cfg config.Config, windowID, classifierVersion, aggregationVersion string) error {
	start, err := time.Parse(time.RFC3339Nano, cfg.Experiment.PlannedPublishedAt)
	if err != nil {
		return err
	}
	start = start.UTC()
	from, to := start.Format(time.RFC3339Nano), start.Add(28*24*time.Hour).Format(time.RFC3339Nano)
	registry := cfg.Registry.Version
	err = tx.QueryRowContext(ctx, `SELECT version FROM registry_versions WHERE status='ACTIVE' ORDER BY activated_at DESC,created_at DESC LIMIT 1`).Scan(&registry)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	var hash, raw string
	err = tx.QueryRowContext(ctx, `SELECT manifest_hash,manifest_json FROM content_snapshots WHERE id=? AND experiment_id=?`, cfg.Experiment.SnapshotVersion, cfg.Experiment.ID).Scan(&hash, &raw)
	if err != nil {
		return fmt.Errorf("prepare window snapshot: %w", err)
	}
	var id, existingFrom, existingTo, existingClassifier, existingRegistry, existingAggregation string
	var snapshot, existingHash sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT experiment_id,starts_at,ends_at,classifier_version,registry_version,aggregation_version,content_snapshot_id,manifest_hash FROM observation_windows WHERE id=?`, windowID).Scan(&id, &existingFrom, &existingTo, &existingClassifier, &existingRegistry, &existingAggregation, &snapshot, &existingHash)
	if err == nil {
		if id != cfg.Experiment.ID || existingFrom != from || existingTo != to || existingClassifier != classifierVersion || existingRegistry != registry ||
			existingAggregation != aggregationVersion || snapshot.String != cfg.Experiment.SnapshotVersion || existingHash.String != hash {
			return fmt.Errorf("immutable observation window mismatch for %s", windowID)
		}
		return nil
	}
	if err != sql.ErrNoRows {
		return err
	}
	var manifest Manifest
	if err := json.Unmarshal([]byte(raw), &manifest); err != nil {
		return err
	}

	if manifest.ManifestHash != hash {
		return fmt.Errorf("stored snapshot hash mismatch for %s", cfg.Experiment.SnapshotVersion)
	}
	if err = validateImport(cfg, manifest); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO observation_windows(id,experiment_id,starts_at,ends_at,classifier_version,registry_version,aggregation_version,status,content_snapshot_id,manifest_hash)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, windowID, cfg.Experiment.ID, from, to, classifierVersion, registry, aggregationVersion, "PREPARED", cfg.Experiment.SnapshotVersion, hash); err != nil {
		return err
	}
	for _, p := range manifest.Pages {
		if p.PageType != "article" {
			continue
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO observation_window_pages(window_id,page_id,eligible,published_at_snapshot)
			SELECT ?,page_id,1,? FROM experiment_assignments WHERE experiment_id=? AND page_id=? AND treatment_id=? AND assignment_hash=?`,
			windowID, p.PublishedAt, cfg.Experiment.ID, p.ID, p.TreatmentID, p.AssignmentHash)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("article %s has no matching assignment", p.ID)
		}
	}
	return nil
}

func nullIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}
