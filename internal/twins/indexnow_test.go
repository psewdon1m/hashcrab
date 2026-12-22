package twins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/store"
)

func TestIndexNowOwnershipRequiresExactHTTPSKey(t *testing.T) {
	const key = "mock-key-123"
	mock := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/"+key+".txt" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(key + "\n"))
	}))
	defer mock.Close()
	ctx := context.Background()
	host := strings.TrimPrefix(mock.URL, "https://")
	if err := verifyPublicIndexKey(ctx, mock.Client(), host, key); err != nil {
		t.Fatal(err)
	}
	if err := verifyPublicIndexKey(ctx, mock.Client(), host, "wrong-mock-key"); err == nil {
		t.Fatal("mistyped key accepted")
	}
}

func TestIndexNowLifecycleResponsesRemainLocal(t *testing.T) {
	cfg, err := config.Load("../../config/lab.twins.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Twins.LegacyRoutes = []config.TwinsLegacyRoute{{PreviousPath: "/articles/withdrawn-local-fixture/", PreviousID: "withdrawn-local-fixture"}}
	root := filepath.Join(t.TempDir(), "lifecycle")
	m, err := Generate(cfg, root)
	if err != nil {
		t.Fatal(err)
	}
	st := testDB(t, cfg, root)
	var status atomic.Int32
	updated, retired := "", ""
	for _, p := range m.Pages {
		if p.ID == m.Pairs[0].V1ID {
			updated = p.URL()
			retired = "https://" + p.Host + cfg.Twins.LegacyRoutes[0].PreviousPath
		}
	}
	var deliveries atomic.Int32
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			URLs []string `json:"urlList"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.URLs) != 2 || payload.URLs[0] != updated || payload.URLs[1] != retired {
			t.Error("lifecycle packet did not contain exactly the two approved V1 addresses")
		}
		deliveries.Add(1)
		switch code := int(status.Load()); code {
		case 0:
			<-r.Context().Done()
		default:
			w.WriteHeader(code)
		}
	}))
	defer sink.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	for _, test := range []struct {
		code  int32
		state string
	}{
		{202, "awaiting_key"}, {400, "rejected"}, {403, "rejected"}, {422, "rejected"}, {0, "retry"},
	} {
		if _, err = st.DB.ExecContext(ctx, "DELETE FROM twins_index_queue WHERE window_id='test'"); err != nil {
			t.Fatal(err)
		}
		status.Store(test.code)
		for _, event := range []IndexChange{{updated, "local-revision", "update"}, {retired, "local-revision", "delete"}, {updated, "local-revision", "update"}} {
			file := filepath.Join(t.TempDir(), "event.json")
			if err = writeJSON(file, event); err != nil {
				t.Fatal(err)
			}
			if err = QueueIndexChange(ctx, st.DB, "test", file, now); err != nil {
				t.Fatal(err)
			}
		}
		file := filepath.Join(t.TempDir(), "outside.json")
		if err = writeJSON(file, IndexChange{"https://outside.test/articles/example/", "revision", "delete"}); err != nil {
			t.Fatal(err)
		}
		if err = QueueIndexChange(ctx, st.DB, "test", file, now); err == nil {
			t.Fatal("cross-host notification queued")
		}
		result, err := IndexNow(ctx, st.DB, "test", "dry-run", sink.URL, "local-test-key", false, now)
		if err != nil || result.Status != int(test.code) || result.Attempted != 2 || result.States[test.state] != 2 {
			t.Fatalf("unexpected lifecycle transition: %+v %v", result, err)
		}
	}
	if deliveries.Load() != 5 {
		t.Fatal("unexpected number of mock deliveries")
	}
}

func TestIndexNowRetriesWithoutReplayingAcceptedRows(t *testing.T) {
	cfg, root, m := fixture(t)
	st := testDB(t, cfg, root)
	ctx := context.Background()
	var calls atomic.Int32
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(429)
		case 2:
			w.WriteHeader(503)
		default:
			w.WriteHeader(200)
		}
	}))
	defer sink.Close()
	now := time.Now().UTC()
	batch := func(at time.Time, seed bool) IndexCounts {
		t.Helper()
		out, err := IndexNow(ctx, st.DB, "test", "dry-run", sink.URL, "local-test-key", seed, at)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if first := batch(now, true); first.Attempted != 81 || first.States["retry"] != 81 || first.Status != 429 {
		t.Fatalf("first batch: %+v", first)
	}
	if early := batch(now.Add(9*time.Minute), true); early.Attempted != 0 || calls.Load() != 1 {
		t.Fatalf("retry contacted too early: %+v", early)
	}
	if second := batch(now.Add(10*time.Minute), false); second.Attempted != 81 || second.States["retry"] != 81 || second.Status != 503 {
		t.Fatalf("second batch: %+v", second)
	}
	if last := batch(now.Add(20*time.Minute), false); last.Attempted != 81 || last.States["accepted"] != 81 {
		t.Fatalf("third batch: %+v", last)
	}
	if again := batch(now.Add(time.Hour), true); again.Attempted != 0 || calls.Load() != 3 {
		t.Fatalf("accepted data sent again: %+v", again)
	}
	if _, err := SendIndexNow(ctx, st.DB, "test", "live", "", "local-test-key", m.Hash, true, now); err == nil {
		t.Fatal("live mode accepted without an observing window")
	}
	if calls.Load() != 3 {
		t.Fatal("live guard initiated a request")
	}
}

func TestIndexNowLeavesInterruptedBatchForReview(t *testing.T) {
	cfg, root, _ := fixture(t)
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "index.sqlite")
	db, err := store.Open(dbPath, 2000)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Migrate(ctx); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err = ImportWindow(ctx, db.DB, cfg, root, "restart"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	now := time.Now().UTC()
	window, err := loadWindow(ctx, db.DB, "restart")
	if err == nil {
		err = seedIndex(ctx, db.DB, window, "dry-run", now)
	}
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	claimed, err := claimBatch(ctx, db.DB, window.ID, "dry-run", now)
	if closeErr := db.Close(); err != nil || closeErr != nil || len(claimed) != 81 {
		t.Fatalf("claim %d notifications: %v, close: %v", len(claimed), err, closeErr)
	}
	db, err = store.Open(dbPath, 2000)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("interrupted batch was sent again")
		w.WriteHeader(http.StatusOK)
	}))
	defer sink.Close()
	result, err := IndexNow(ctx, db.DB, window.ID, "dry-run", sink.URL, "local-test-key", true, now.Add(2*time.Minute))
	if err != nil || result.Attempted != 0 || result.States["uncertain"] != 81 {
		t.Fatalf("restarted queue: %+v %v", result, err)
	}
	if state, _ := indexTransition(maxIndexAttempts, http.StatusServiceUnavailable, "", now); state != "exhausted" {
		t.Fatalf("retry limit yielded %q", state)
	}
}

func TestInstalledIndexNowClaimsOneCompleteLiveBatchWithoutSending(t *testing.T) {
	cfg, root, m := fixture(t)
	st := testDB(t, cfg, root)
	ctx := context.Background()
	w, err := loadWindow(ctx, st.DB, "test")
	if err != nil {
		t.Fatal(err)
	}
	now := w.Start.Add(time.Minute)
	if _, err := SendIndexNowOnce(ctx, st.DB, w.ID, "fixture-key", m.Hash, now); err == nil {
		t.Fatal("closed window was eligible to send")
	}
	if err := seedIndex(ctx, st.DB, w, "dry-run", now); err != nil {
		t.Fatal(err)
	}
	if claim, err := claimIndexBatch(ctx, st.DB, w.ID, "live", m.Hash, now); err == nil || len(claim) != 0 {
		t.Fatalf("dry-run rows passed the live claim: %d, %v", len(claim), err)
	}
	if _, err := st.DB.ExecContext(ctx, "UPDATE twins_windows SET state='OBSERVING',admission_mode='live' WHERE id=?", w.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := SendIndexNowOnce(ctx, st.DB, w.ID, "fixture-key", strings.Repeat("0", 64), now); err == nil {
		t.Fatal("incorrect manifest was eligible to send")
	}
	if err := seedIndex(ctx, st.DB, w, "live", now); err != nil {
		t.Fatal(err)
	}
	if claim, err := claimIndexBatch(ctx, st.DB, w.ID, "live", m.Hash, now); err != nil || len(claim) != 81 {
		t.Fatalf("first live claim: %d, %v", len(claim), err)
	}
	if claim, err := claimIndexBatch(ctx, st.DB, w.ID, "live", m.Hash, now.Add(2*time.Minute)); err != nil || len(claim) != 0 {
		t.Fatalf("interrupted live claim was replayed: %d, %v", len(claim), err)
	}
	var dry, unclear int
	if err := st.DB.QueryRowContext(ctx, `SELECT SUM(mode='dry-run' AND state='pending'),SUM(mode='live' AND state='uncertain')
		FROM twins_index_queue WHERE window_id=?`, w.ID).Scan(&dry, &unclear); err != nil || dry != 81 || unclear != 81 {
		t.Fatalf("queue isolation: dry=%d uncertain=%d, %v", dry, unclear, err)
	}
}
