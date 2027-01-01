package twins

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const maxIndexAttempts = 5
const liveIndexEndpoint = "https://api.indexnow.org/indexnow"

var indexKey = regexp.MustCompile(`^[a-zA-Z0-9-]{8,128}$`)

type IndexCounts struct {
	Mode      string         `json:"mode"`
	States    map[string]int `json:"states"`
	Attempted int            `json:"attempted"`
	Status    int            `json:"lastStatus,omitempty"`
	State     string         `json:"lastState,omitempty"`
}

type IndexChange struct {
	URL      string `json:"url"`
	Revision string `json:"revision"`
	Kind     string `json:"kind"`
}

// QueueIndexChange records one controlled lifecycle fixture. An active
// observation retains its original publication and notification plan.
func QueueIndexChange(ctx context.Context, db *sql.DB, window, file string, now time.Time) error {
	var change IndexChange
	if err := readJSON(file, &change); err != nil {
		return err
	}
	if change.Revision == "" || len(change.Revision) > 128 || change.Kind != "update" && change.Kind != "delete" {
		return errors.New("invalid IndexNow lifecycle event")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	w, err := loadWindow(ctx, tx, window)
	if err != nil {
		return err
	}
	if w.State != "LOCAL_PLANNED" {
		return errors.New("lifecycle fixture requires a local window")
	}
	if !allowedIndexURL(w.Manifest, change.URL, change.Kind) {
		return errors.New("IndexNow address is outside the approved V1 publication")
	}
	if err = enqueueIndex(ctx, tx, w.ID, "dry-run", change.URL, change.Revision, change.Kind, now); err != nil {
		return err
	}
	return tx.Commit()
}

func allowedIndexURL(m Manifest, u, kind string) bool {
	if kind == "delete" {
		for _, r := range m.Hosts {
			if r.Variant != "v1" {
				continue
			}
			for _, old := range m.LegacyRoutes {
				if old.TargetPath == "" && u == "https://"+r.Host+old.PreviousPath {
					return true
				}
			}
		}
		return false
	}
	for _, p := range m.Pages {
		if p.Variant == "v1" && u == p.URL() {
			return true
		}
	}
	return false
}

func IndexNow(ctx context.Context, db *sql.DB, window, mode, endpoint, key string, seed bool, now time.Time) (IndexCounts, error) {
	return SendIndexNow(ctx, db, window, mode, endpoint, key, "", seed, now)
}

func SendIndexNow(ctx context.Context, db *sql.DB, window, mode, endpoint, key, approvedHash string, seed bool, now time.Time) (IndexCounts, error) {
	return sendIndexNow(ctx, db, window, mode, endpoint, key, approvedHash, seed, false, now)
}

func SendIndexNowOnce(ctx context.Context, db *sql.DB, window, key, approvedHash string, now time.Time) (IndexCounts, error) {
	return sendIndexNow(ctx, db, window, "live", "", key, approvedHash, true, true, now)
}

func sendIndexNow(ctx context.Context, db *sql.DB, window, mode, endpoint, key, approvedHash string, seed, once bool, now time.Time) (IndexCounts, error) {
	out := IndexCounts{Mode: mode, States: map[string]int{}}
	if mode == "off" {
		return out, nil
	}
	w, err := loadWindow(ctx, db, window)
	if err != nil {
		return out, err
	}
	host := ""
	for _, r := range w.Manifest.Hosts {
		if r.Variant == "v1" {
			host = r.Host
		}
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if !indexKey.MatchString(key) {
		return out, errors.New("invalid IndexNow key")
	}
	switch mode {
	case "dry-run":
		target, err := url.Parse(endpoint)
		if err != nil || target.Scheme != "http" || target.User != nil || target.RawQuery != "" || target.Fragment != "" || !net.ParseIP(target.Hostname()).IsLoopback() {
			return out, errors.New("dry-run requires an explicit loopback HTTP receiver")
		}
	case "live":
		if endpoint != "" || approvedHash != w.Manifest.Hash || w.State != "OBSERVING" || w.Admission != "live" || now.Before(w.Start) || !now.Before(w.End) || w.RegistryHash == "" {
			return out, errors.New("live IndexNow requires an explicit release hash and a running authorized window")
		}
		var fetched, stale int
		if err = db.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(retrieved_at<?),0)
			FROM provider_registry_sources WHERE registry_version_id=? AND schema_version='prefixes-json.v1'`,
			now.Add(-7*24*time.Hour).Format(time.RFC3339), w.Registry).Scan(&fetched, &stale); err != nil {
			return out, err
		}
		if fetched == 0 || stale != 0 {
			return out, errors.New("live IndexNow requires a fresh, fetched registry")
		}
		if err = verifyPublicIndexKey(ctx, client, host, key); err != nil {
			return out, err
		}
		endpoint = liveIndexEndpoint
	default:
		return out, errors.New("unknown IndexNow mode")
	}
	if seed {
		if err = seedIndex(ctx, db, w, mode, now); err != nil {
			return out, err
		}
	}
	var onceRevision string
	if once {
		onceRevision = w.Manifest.Hash
	}
	batch, err := claimIndexBatch(ctx, db, window, mode, onceRevision, now)
	if err != nil {
		return out, err
	}
	if len(batch) > 0 {
		urls := make([]string, 0, len(batch))
		for _, e := range batch {
			if !allowedIndexURL(w.Manifest, e.URL, e.Kind) {
				return out, errors.New("queued URL outside V1")
			}
			urls = append(urls, e.URL)
		}
		payload := map[string]any{"host": host, "key": key, "keyLocation": "https://" + host + "/" + key + ".txt", "urlList": urls}
		body, err := json.Marshal(payload)
		if err != nil {
			return out, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return out, errors.New("cannot create index notification")
		}
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		response, requestErr := client.Do(req)
		retryAfter := ""
		if requestErr == nil {
			out.Status = response.StatusCode
			retryAfter = response.Header.Get("Retry-After")
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
			response.Body.Close()
		}
		out.Attempted = len(batch)
		for _, e := range batch {
			state, next := indexTransition(e.Attempts, out.Status, retryAfter, now)
			if once && state == "retry" {
				state, next = "exhausted", now
				if requestErr != nil {
					state = "uncertain"
				}
			}
			out.State = state
			if _, err = db.ExecContext(ctx, `UPDATE twins_index_queue SET state=?,next_attempt=?,last_status=? WHERE window_id=? AND mode=? AND event_id=? AND state='sending'`, state, sqlTime(next), out.Status, w.ID, mode, e.ID); err != nil {
				return out, err
			}
		}
	}
	rows, err := db.QueryContext(ctx, `SELECT state,COUNT(*) FROM twins_index_queue WHERE window_id=? AND mode=? GROUP BY state`, window, mode)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var state string
		var n int
		if err = rows.Scan(&state, &n); err != nil {
			return out, err
		}
		out.States[state] = n
	}
	return out, rows.Err()
}

func verifyPublicIndexKey(ctx context.Context, client *http.Client, host, key string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/"+key+".txt", nil)
	if err != nil {
		return errors.New("IndexNow key URL invalid")
	}
	req.Header.Set("User-Agent", "HashCrab-IndexNow-Key/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("IndexNow HTTPS key verification failed")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 131))
	if err != nil || resp.StatusCode != http.StatusOK || len(data) > 130 || strings.TrimSpace(string(data)) != key {
		return errors.New("IndexNow ownership key could not be confirmed")
	}
	return nil
}

func seedIndex(ctx context.Context, db *sql.DB, w Window, mode string, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, p := range w.Manifest.Pages {
		if p.Variant != "v1" {
			continue
		}
		if err = enqueueIndex(ctx, tx, w.ID, mode, p.URL(), w.Manifest.Hash, "start", now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func enqueueIndex(ctx context.Context, tx *sql.Tx, window, mode, u, revision, kind string, now time.Time) error {
	id := Digest([]byte(u + "\x00" + revision + "\x00" + kind))
	_, err := tx.ExecContext(ctx, `INSERT INTO twins_index_queue(window_id,mode,event_id,url,revision,kind,state,next_attempt) VALUES(?,?,?,?,?,?,'pending',?) ON CONFLICT DO NOTHING`, window, mode, id, u, revision, kind, sqlTime(now))
	return err
}

type indexEvent struct {
	ID, URL, Kind string
	Attempts      int
}

func claimBatch(ctx context.Context, db *sql.DB, window, mode string, now time.Time) ([]indexEvent, error) {
	return claimIndexBatch(ctx, db, window, mode, "", now)
}

func claimIndexBatch(ctx context.Context, db *sql.DB, window, mode, onceRevision string, now time.Time) ([]indexEvent, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE twins_index_queue SET state='uncertain' WHERE window_id=? AND mode=? AND state='sending' AND attempted_at<?`, window, mode, sqlTime(now.Add(-time.Minute))); err != nil {
		return nil, err
	}
	pending := `SELECT event_id,url,kind,attempts FROM twins_index_queue WHERE window_id=? AND mode=? AND state IN ('pending','retry') AND next_attempt<=?`
	params := []any{window, mode, sqlTime(now)}
	if onceRevision != "" {
		var prior bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM twins_index_queue WHERE mode='live' AND revision=? AND attempts>0)`, onceRevision).Scan(&prior); err != nil {
			return nil, err
		}
		if prior {
			return nil, tx.Commit()
		}
		pending += ` AND kind='start' AND revision=? AND EXISTS(SELECT 1 FROM twins_windows
			WHERE id=? AND manifest_hash=? AND state='OBSERVING' AND admission_mode='live' AND starts_at<=? AND ends_at>?)`
		params = append(params, onceRevision, window, onceRevision, sqlTime(now), sqlTime(now))
	}
	rows, err := tx.QueryContext(ctx, pending+` ORDER BY next_attempt,event_id LIMIT 81`, params...)
	if err != nil {
		return nil, err
	}
	var out []indexEvent
	seen := map[string]bool{}
	for rows.Next() {
		var e indexEvent
		if err = rows.Scan(&e.ID, &e.URL, &e.Kind, &e.Attempts); err != nil {
			rows.Close()
			return nil, err
		}
		if seen[e.URL] {
			continue
		}
		seen[e.URL] = true
		e.Attempts++
		out = append(out, e)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	if onceRevision != "" && len(out) != 81 {
		return nil, errors.New("live IndexNow requires the complete 81-URL batch")
	}
	for _, e := range out {
		if _, err = tx.ExecContext(ctx, `UPDATE twins_index_queue SET state='sending',attempts=?,attempted_at=? WHERE window_id=? AND mode=? AND event_id=?`, e.Attempts, sqlTime(now), window, mode, e.ID); err != nil {
			return nil, err
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].URL < out[j].URL })
	return out, tx.Commit()
}

func indexTransition(attempt, status int, retryAfter string, now time.Time) (string, time.Time) {
	switch status {
	case 200:
		return "accepted", now
	case 202:
		return "awaiting_key", now
	case 400, 403, 422:
		return "rejected", now
	}
	if status == 0 || status == 429 || status >= 500 {
		if attempt >= maxIndexAttempts {
			return "exhausted", now
		}
		next := now.Add(time.Duration(1<<max(0, attempt-1))*time.Minute + time.Duration(rand.IntN(20))*time.Second)
		if status == 429 || status == 503 {
			retryAfter = strings.TrimSpace(retryAfter)
			if retryAfter != "" && strings.IndexFunc(retryAfter, func(r rune) bool { return r < '0' || r > '9' }) == -1 {
				seconds, err := strconv.ParseUint(retryAfter, 10, 64)
				const maxSeconds = uint64((1<<63 - 1) / time.Second)
				if err != nil || seconds > maxSeconds {
					return "uncertain", now
				}
				if after := now.Add(time.Duration(seconds) * time.Second); after.After(next) {
					next = after
				}
			} else if date, err := http.ParseTime(retryAfter); err == nil && date.After(next) {
				next = date
			}
		}
		return "retry", next
	}
	return "rejected", now
}
