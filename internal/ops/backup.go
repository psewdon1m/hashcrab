package ops

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/audit"
	"github.com/hashcrab/hashcrab/internal/store"
)

const (
	backupSchemaVersion = "hashcrab.backup.v1"
	maxBackupMembers    = 8
	maxManifestBytes    = 1 << 20
	maxBackupBytes      = int64(20 << 30)
	maxCompressionRatio = int64(1000)
)

type BackupMember struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type BackupManifest struct {
	SchemaVersion  string           `json:"schemaVersion"`
	CreatedAt      time.Time        `json:"createdAt"`
	Application    string           `json:"application"`
	AppVersion     string           `json:"appVersion"`
	DatabaseSchema []string         `json:"databaseSchema"`
	RestoreMode    string           `json:"restoreMode"`
	Members        []BackupMember   `json:"members"`
	RecordCounts   map[string]int64 `json:"recordCounts"`
}

var backupCountTables = []string{
	"sites", "pages", "request_facts", "request_private", "classification_events",
	"experiment_exposure_events", "provider_page_observations", "report_snapshots", "audit_events",
}

func CreateBackup(ctx context.Context, s *store.Store, destination, appVersion string, now time.Time) (BackupManifest, error) {
	return CreateBackupBounded(ctx, s, destination, appVersion, now, maxBackupBytes)
}

func CreateBackupBounded(ctx context.Context, s *store.Store, destination, appVersion string, now time.Time, maxOutputBytes int64) (BackupManifest, error) {
	var manifest BackupManifest
	if maxOutputBytes <= 0 || maxOutputBytes > maxBackupBytes {
		return manifest, fmt.Errorf("backup output limit must be between 1 and %d bytes", maxBackupBytes)
	}
	if destination == "" {
		return manifest, fmt.Errorf("backup destination is required")
	}
	if filepath.Ext(destination) != ".zip" {
		return manifest, fmt.Errorf("backup destination must have .zip extension")
	}
	if _, err := os.Stat(destination); err == nil {
		return manifest, fmt.Errorf("refusing to overwrite existing backup %q", destination)
	} else if !os.IsNotExist(err) {
		return manifest, err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if appVersion == "" {
		appVersion = "dev"
	}
	if err := s.IntegrityCheck(ctx); err != nil {
		return manifest, fmt.Errorf("source integrity: %w", err)
	}

	tmpDir, err := os.MkdirTemp("", "hashcrab-backup-")
	if err != nil {
		return manifest, err
	}
	defer os.RemoveAll(tmpDir)
	snapshotPath := filepath.Join(tmpDir, "hashcrab.db")
	if _, err := s.DB.ExecContext(ctx, `PRAGMA wal_checkpoint(PASSIVE)`); err != nil {
		return manifest, fmt.Errorf("checkpoint database: %w", err)
	}
	quoted := strings.ReplaceAll(filepath.ToSlash(snapshotPath), "'", "''")
	if _, err := s.DB.ExecContext(ctx, "VACUUM INTO '"+quoted+"'"); err != nil {
		return manifest, fmt.Errorf("create consistent sqlite snapshot: %w", err)
	}
	digest, size, err := digestFile(snapshotPath)
	if err != nil {
		return manifest, err
	}
	versions, err := migrationVersions(ctx, s.DB)
	if err != nil {
		return manifest, err
	}
	counts, err := recordCounts(ctx, s.DB)
	if err != nil {
		return manifest, err
	}
	readme := []byte("Hashcrab baseline backup. Restore only with `hashcrab restore`; the command validates paths, sizes, digests, SQLite integrity, schema, and record counts before publishing the database.\n")
	readmeSum := sha256.Sum256(readme)
	manifest = BackupManifest{
		SchemaVersion: backupSchemaVersion,
		CreatedAt:     now.UTC(), Application: "hashcrab", AppVersion: appVersion,
		DatabaseSchema: versions, RestoreMode: "create-new",
		Members: []BackupMember{
			{Path: "data/hashcrab.db", SHA256: digest, Size: size},
			{Path: "README.txt", SHA256: hex.EncodeToString(readmeSum[:]), Size: int64(len(readme))},
		},
		RecordCounts: counts,
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return manifest, err
	}

	if err := os.MkdirAll(filepath.Dir(destination), 0o750); err != nil && filepath.Dir(destination) != "." {
		return manifest, err
	}
	tmpZip, err := os.CreateTemp(filepath.Dir(destination), ".hashcrab-backup-*.tmp")
	if err != nil {
		return manifest, err
	}
	tmpZipName := tmpZip.Name()
	ok := false
	defer func() {
		tmpZip.Close()
		if !ok {
			os.Remove(tmpZipName)
		}
	}()
	zw := zip.NewWriter(tmpZip)
	if err := writeZipBytes(zw, "manifest.json", manifestBytes); err != nil {
		return manifest, err
	}
	if err := writeZipFile(zw, "data/hashcrab.db", snapshotPath); err != nil {
		return manifest, err
	}
	if err := writeZipBytes(zw, "README.txt", readme); err != nil {
		return manifest, err
	}
	if err := zw.Close(); err != nil {
		return manifest, err
	}
	if err := tmpZip.Sync(); err != nil {
		return manifest, err
	}
	if err := tmpZip.Close(); err != nil {
		return manifest, err
	}
	info, err := os.Stat(tmpZipName)
	if err != nil {
		return manifest, err
	}
	if info.Size() > maxOutputBytes {
		return manifest, fmt.Errorf("backup output is %d bytes and exceeds configured limit %d", info.Size(), maxOutputBytes)
	}
	if _, err := VerifyBackup(tmpZipName); err != nil {
		return manifest, fmt.Errorf("verify staged backup: %w", err)
	}
	if err := os.Rename(tmpZipName, destination); err != nil {
		return manifest, err
	}
	ok = true
	if err := audit.Record(ctx, s.DB, audit.Event{Action: "backup_verified", ActorType: "system", ActorID: "backup", TargetType: "backup",
		TargetID: "sqlite_snapshot", Summary: "Backup archive verified", Context: map[string]any{"bytes": info.Size()}}); err != nil {
		return manifest, fmt.Errorf("backup published and verified, audit write failed: %w", err)
	}
	return manifest, nil
}

func VerifyBackup(path string) (BackupManifest, error) {
	zr, manifest, files, err := openAndValidateBackup(path)
	if err != nil {
		return BackupManifest{}, err
	}
	defer zr.Close()
	for _, member := range manifest.Members {
		zf := files[member.Path]
		r, err := zf.Open()
		if err != nil {
			return BackupManifest{}, err
		}
		h := sha256.New()
		n, copyErr := io.Copy(h, io.LimitReader(r, member.Size+1))
		closeErr := r.Close()
		if copyErr != nil {
			return BackupManifest{}, copyErr
		}
		if closeErr != nil {
			return BackupManifest{}, closeErr
		}
		if n != member.Size || hex.EncodeToString(h.Sum(nil)) != member.SHA256 {
			return BackupManifest{}, fmt.Errorf("backup member %q failed size or digest validation", member.Path)
		}
	}
	return manifest, nil
}

func RestoreBackup(ctx context.Context, backupPath, databasePath string, busyTimeoutMS int) (BackupManifest, error) {
	manifest, err := VerifyBackup(backupPath)
	if err != nil {
		return BackupManifest{}, err
	}
	if databasePath == "" {
		return BackupManifest{}, fmt.Errorf("restore database path is required")
	}
	if _, err := os.Stat(databasePath); err == nil {
		return BackupManifest{}, fmt.Errorf("restore target already exists; restore mode is create-new")
	} else if !os.IsNotExist(err) {
		return BackupManifest{}, err
	}
	if err := os.MkdirAll(filepath.Dir(databasePath), 0o750); err != nil && filepath.Dir(databasePath) != "." {
		return BackupManifest{}, err
	}
	zr, _, files, err := openAndValidateBackup(backupPath)
	if err != nil {
		return BackupManifest{}, err
	}
	defer zr.Close()
	dbMember := files["data/hashcrab.db"]
	tmp, err := os.CreateTemp(filepath.Dir(databasePath), ".hashcrab-restore-*.db")
	if err != nil {
		return BackupManifest{}, err
	}
	tmpPath := tmp.Name()
	published := false
	defer func() {
		tmp.Close()
		if !published {
			os.Remove(tmpPath)
			os.Remove(tmpPath + "-wal")
			os.Remove(tmpPath + "-shm")
		}
	}()
	r, err := dbMember.Open()
	if err != nil {
		return BackupManifest{}, err
	}
	_, copyErr := io.Copy(tmp, io.LimitReader(r, maxBackupBytes+1))
	closeErr := r.Close()
	if copyErr != nil {
		return BackupManifest{}, copyErr
	}
	if closeErr != nil {
		return BackupManifest{}, closeErr
	}
	if err := tmp.Sync(); err != nil {
		return BackupManifest{}, err
	}
	if err := tmp.Close(); err != nil {
		return BackupManifest{}, err
	}
	restored, err := store.Open(tmpPath, busyTimeoutMS)
	if err != nil {
		return BackupManifest{}, err
	}
	if err := restored.IntegrityCheck(ctx); err != nil {
		restored.Close()
		return BackupManifest{}, fmt.Errorf("restored database integrity: %w", err)
	}
	versions, err := migrationVersions(ctx, restored.DB)
	if err == nil && !equalStrings(versions, manifest.DatabaseSchema) {
		err = fmt.Errorf("restored schema does not match manifest")
	}
	counts, countErr := recordCounts(ctx, restored.DB)
	if err == nil {
		err = countErr
	}
	if err == nil {
		for table, want := range manifest.RecordCounts {
			if counts[table] != want {
				err = fmt.Errorf("restored %s count %d does not match manifest %d", table, counts[table], want)
				break
			}
		}
	}
	closeDBErr := restored.Close()
	if err != nil {
		return BackupManifest{}, err
	}
	if closeDBErr != nil {
		return BackupManifest{}, closeDBErr
	}
	os.Remove(tmpPath + "-wal")
	os.Remove(tmpPath + "-shm")
	if err := os.Rename(tmpPath, databasePath); err != nil {
		return BackupManifest{}, err
	}
	published = true
	return manifest, nil
}

func openAndValidateBackup(path string) (*zip.ReadCloser, BackupManifest, map[string]*zip.File, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, BackupManifest{}, nil, err
	}
	fail := func(err error) (*zip.ReadCloser, BackupManifest, map[string]*zip.File, error) {
		zr.Close()
		return nil, BackupManifest{}, nil, err
	}
	if len(zr.File) == 0 || len(zr.File) > maxBackupMembers {
		return fail(fmt.Errorf("backup member count outside allowed bounds"))
	}
	allowed := map[string]bool{"manifest.json": true, "data/hashcrab.db": true, "README.txt": true}
	files := make(map[string]*zip.File, len(zr.File))
	var total int64
	for _, f := range zr.File {
		clean := filepath.ToSlash(filepath.Clean(f.Name))
		if clean != f.Name || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") || !allowed[clean] {
			return fail(fmt.Errorf("unsafe or unexpected backup member %q", f.Name))
		}
		if _, duplicate := files[clean]; duplicate {
			return fail(fmt.Errorf("duplicate backup member %q", clean))
		}
		if f.UncompressedSize64 > uint64(maxBackupBytes) {
			return fail(fmt.Errorf("backup member %q is too large", clean))
		}
		if f.CompressedSize64 > 0 && f.UncompressedSize64 > 1<<20 && int64(f.UncompressedSize64/f.CompressedSize64) > maxCompressionRatio {
			return fail(fmt.Errorf("backup member %q exceeds compression ratio bound", clean))
		}
		total += int64(f.UncompressedSize64)
		if total > maxBackupBytes {
			return fail(fmt.Errorf("backup exceeds total uncompressed size bound"))
		}
		files[clean] = f
	}
	for _, required := range []string{"manifest.json", "data/hashcrab.db", "README.txt"} {
		if files[required] == nil {
			return fail(fmt.Errorf("backup is missing %q", required))
		}
	}
	mr, err := files["manifest.json"].Open()
	if err != nil {
		return fail(err)
	}
	dec := json.NewDecoder(io.LimitReader(mr, maxManifestBytes))
	dec.DisallowUnknownFields()
	var manifest BackupManifest
	err = dec.Decode(&manifest)
	mr.Close()
	if err != nil {
		return fail(fmt.Errorf("decode backup manifest: %w", err))
	}
	if manifest.SchemaVersion != backupSchemaVersion || manifest.Application != "hashcrab" || manifest.RestoreMode != "create-new" {
		return fail(fmt.Errorf("unsupported backup manifest"))
	}
	if len(manifest.Members) != 2 {
		return fail(fmt.Errorf("unexpected backup manifest member count"))
	}
	seen := map[string]bool{}
	for _, member := range manifest.Members {
		if member.Path == "manifest.json" || files[member.Path] == nil || seen[member.Path] || member.Size < 0 || len(member.SHA256) != 64 {
			return fail(fmt.Errorf("invalid member declaration %q", member.Path))
		}
		seen[member.Path] = true
	}
	return zr, manifest, files, nil
}

func writeZipBytes(zw *zip.Writer, name string, body []byte) error {
	w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
	if err != nil {
		return err
	}
	_, err = w.Write(body)
	return err
}

func writeZipFile(zw *zip.Writer, name, path string) error {
	r, err := os.Open(path)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	return err
}

func digestFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func migrationVersions(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var versions []string
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			return nil, err
		}
		versions = append(versions, version)
	}
	return versions, rows.Err()
}

func recordCounts(ctx context.Context, db *sql.DB) (map[string]int64, error) {
	counts := make(map[string]int64, len(backupCountTables))
	for _, table := range backupCountTables {
		var n int64
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil {
			return nil, err
		}
		counts[table] = n
	}
	return counts, nil
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	aa := append([]string(nil), a...)
	bb := append([]string(nil), b...)
	sort.Strings(aa)
	sort.Strings(bb)
	for i := range aa {
		if aa[i] != bb[i] {
			return false
		}
	}
	return true
}
