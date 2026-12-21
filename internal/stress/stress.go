package stress

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/events"
	"github.com/hashcrab/hashcrab/internal/ingest"
	"github.com/hashcrab/hashcrab/internal/ops"
	"github.com/hashcrab/hashcrab/internal/privacy"
	"github.com/hashcrab/hashcrab/internal/store"
)

type Result struct {
	Schema                   string        `json:"schema"`
	CoreEvents               int           `json:"coreEvents"`
	Inserted                 int64         `json:"inserted"`
	Duplicates               int64         `json:"duplicates"`
	DeadLetters              int64         `json:"deadLetters"`
	Collisions               int64         `json:"collisions"`
	IngestionFiles           int           `json:"ingestionFiles"`
	ReconciliationMismatches int           `json:"reconciliationMismatches"`
	LockPreservedCursor      bool          `json:"lockPreservedCursor"`
	CopytruncateGeneration   int           `json:"copytruncateGeneration"`
	SafetyTransitionRows     int           `json:"safetyTransitionRows"`
	DatabaseIntegrity        string        `json:"databaseIntegrity"`
	DatabaseBytes            int64         `json:"databaseBytes"`
	Elapsed                  time.Duration `json:"elapsedNanoseconds"`
}

func Run(ctx context.Context, root string, count, chunkSize int) (Result, error) {
	started := time.Now()
	if count <= 0 {
		count = 1_000_000
	}
	if chunkSize <= 0 || chunkSize > 100_000 {
		chunkSize = 10_000
	}
	if err := os.MkdirAll(root, 0o750); err != nil {
		return Result{}, err
	}
	dbPath := filepath.Join(root, "stress.db")
	if _, err := os.Stat(dbPath); err == nil {
		return Result{}, fmt.Errorf("stress database already exists")
	} else if !os.IsNotExist(err) {
		return Result{}, err
	}
	s, err := store.Open(dbPath, 100)
	if err != nil {
		return Result{}, err
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		return Result{}, err
	}
	protector, err := privacy.New(bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32), nil, "stress-epoch", "", "stress-fp.v1")
	if err != nil {
		return Result{}, err
	}
	tailer := &ingest.Ingestor{DB: s.DB, Protector: protector, MaxEventBytes: 65536, PrivateDays: 30}
	result := Result{Schema: "ingestion-stress.v1", CoreEvents: count}
	var firstCore []byte
	for start := 0; start < count; start += chunkSize {
		end := start + chunkSize
		if end > count {
			end = count
		}
		path := filepath.Join(root, fmt.Sprintf("edge.jsonl.%06d", start/chunkSize))
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return result, err
		}
		for index := start; index < end; index++ {
			line, marshalErr := eventLine(fmt.Sprintf("stress-%09d", index), index, 200)
			if marshalErr != nil {
				file.Close()
				return result, marshalErr
			}
			if index == 0 {
				firstCore = append([]byte(nil), line...)
			}
			if _, err := file.Write(append(line, '\n')); err != nil {
				file.Close()
				return result, err
			}
		}
		firstInChunk, _ := eventLine(fmt.Sprintf("stress-%09d", start), start, 200)
		_, _ = file.Write(append(firstInChunk, '\n'))
		_, _ = file.Write([]byte("{corrupted-json}\n"))
		if err := file.Sync(); err != nil {
			file.Close()
			return result, err
		}
		if err := file.Close(); err != nil {
			return result, err
		}
		run, err := tailer.RunOnce(ctx, path)
		if err != nil {
			return result, err
		}
		result.Inserted += run.Inserted
		result.Duplicates += run.Duplicates
		result.DeadLetters += run.DeadLetters
		result.Collisions += run.Collisions
		if err := os.Remove(path); err != nil {
			return result, err
		}
	}

	lockPath := filepath.Join(root, "edge-lock.jsonl")
	lockLine, _ := eventLine("stress-lock", count+1, 200)
	if err := os.WriteFile(lockPath, lockLine, 0o600); err != nil {
		return result, err
	}
	partial, err := tailer.RunOnce(ctx, lockPath)
	if err != nil || !partial.PartialLine || partial.Offset != 0 {
		return result, fmt.Errorf("partial-line setup failed: result=%+v err=%v", partial, err)
	}
	lockTx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	if _, err := lockTx.ExecContext(ctx, `UPDATE ingestion_files SET path=path WHERE id=?`, partial.FileID); err != nil {
		lockTx.Rollback()
		return result, err
	}
	appendFile, err := os.OpenFile(lockPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		lockTx.Rollback()
		return result, err
	}
	_, _ = appendFile.Write([]byte{'\n'})
	_ = appendFile.Close()
	lockedCtx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	_, lockedErr := tailer.RunOnce(lockedCtx, lockPath)
	cancel()
	var lockedOffset int64
	if err := s.DB.QueryRowContext(ctx, `SELECT last_committed_offset FROM ingestion_files WHERE id=?`, partial.FileID).Scan(&lockedOffset); err != nil {
		lockTx.Rollback()
		return result, err
	}
	result.LockPreservedCursor = lockedErr != nil && lockedOffset == 0
	if err := lockTx.Rollback(); err != nil {
		return result, err
	}
	if !result.LockPreservedCursor {
		return result, fmt.Errorf("SQLite lock did not preserve ingestion cursor")
	}
	lockRun, err := tailer.RunOnce(ctx, lockPath)
	if err != nil {
		return result, err
	}
	result.Inserted += lockRun.Inserted

	truncatePath := filepath.Join(root, "edge-truncate.jsonl")
	lineA, _ := eventLine("stress-truncate-a", count+2, 200)
	if err := os.WriteFile(truncatePath, append(lineA, '\n'), 0o600); err != nil {
		return result, err
	}
	runA, err := tailer.RunOnce(ctx, truncatePath)
	if err != nil {
		return result, err
	}
	result.Inserted += runA.Inserted
	lineB, _ := eventLine("stress-truncate-b", count+3, 200)
	if err := os.WriteFile(truncatePath, append(lineB, '\n'), 0o600); err != nil {
		return result, err
	}
	runB, err := tailer.RunOnce(ctx, truncatePath)
	if err != nil {
		return result, err
	}
	result.Inserted += runB.Inserted
	result.CopytruncateGeneration = runB.Generation

	collisionPath := filepath.Join(root, "edge-collision.jsonl")
	var original events.RawEdgeEvent
	if err := json.Unmarshal(firstCore, &original); err != nil {
		return result, err
	}
	original.ResponseBytes++
	collision, _ := json.Marshal(original)
	if err := os.WriteFile(collisionPath, append(collision, '\n'), 0o600); err != nil {
		return result, err
	}
	collisionRun, err := tailer.RunOnce(ctx, collisionPath)
	if err != nil {
		return result, err
	}
	result.DeadLetters += collisionRun.DeadLetters
	result.Collisions += collisionRun.Collisions

	var files int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ingestion_files`).Scan(&files); err != nil {
		return result, err
	}
	result.IngestionFiles = files
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ingestion_reconciliations WHERE status!='OK'`).Scan(&result.ReconciliationMismatches); err != nil {
		return result, err
	}
	limits := config.LimitsConfig{DiskWarningPercent: 70, DiskLimitedPercent: 80, DiskSafetyPercent: 85, DiskCriticalPercent: 90}
	statePath := filepath.Join(root, "safety.json")
	includePath := filepath.Join(root, "safety.conf")
	if _, err := ops.ApplySafety(ctx, s.DB, limits, 86, statePath, includePath, time.Now()); err != nil {
		return result, err
	}
	if _, err := ops.ApplySafety(ctx, s.DB, limits, 10, statePath, includePath, time.Now().Add(time.Second)); err != nil {
		return result, err
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM safety_action_events`).Scan(&result.SafetyTransitionRows); err != nil {
		return result, err
	}
	if err := s.IntegrityCheck(ctx); err != nil {
		return result, err
	}
	result.DatabaseIntegrity = "ok"
	if info, err := os.Stat(dbPath); err == nil {
		result.DatabaseBytes = info.Size()
	}
	result.Elapsed = time.Since(started)
	if result.Inserted != int64(count+3) || result.Collisions != 1 || result.ReconciliationMismatches != 0 || result.CopytruncateGeneration < 2 {
		return result, fmt.Errorf("stress invariants failed: %+v", result)
	}
	return result, nil
}

func eventLine(id string, index, status int) ([]byte, error) {
	event := events.RawEdgeEvent{Schema: events.RawSchema, RequestID: id, Timestamp: "2026-09-02T00:00:00Z", SiteID: "site-a", Hostname: "web.hashcrab.example", Method: "GET", HTTPVersion: "HTTP/2.0", Path: "/", RouteClass: "content_html", Representation: "html", Status: status, ResponseBytes: int64(100 + index%100), LatencyMS: 2, UserAgent: "StressBot/1.0", SourceIP: "192.0.2.10", TrafficOrigin: "synthetic", OriginReason: "stress_harness", OriginPolicyVersion: "origin.v1", EdgePolicyVersion: "edge.v1", ContentSnapshotVersion: "baseline-content.v2"}
	return json.Marshal(event)
}
