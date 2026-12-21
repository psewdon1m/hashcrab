package audit

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashcrab/hashcrab/internal/store"
)

func TestRedactionAndRetention(t *testing.T) {
	input := map[string]any{"password": "secret", "nested": map[string]any{"api_token": "x", "safe": "ok"}, "header": "Bearer abc"}
	out := Redact(input).(map[string]any)
	if out["password"] != "[REDACTED]" {
		t.Fatal("password not redacted")
	}
	nested := out["nested"].(map[string]any)
	if nested["api_token"] != "[REDACTED]" {
		t.Fatal("api token not redacted")
	}
	if out["header"] != "[REDACTED]" {
		t.Fatal("bearer not redacted")
	}
	s, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 5; n++ {
		if err = Record(context.Background(), s.DB, Event{Action: "test", ActorType: "system", ActorID: "test", TargetType: "test", TargetID: "x", Summary: "event", Context: input}); err != nil {
			t.Fatal(err)
		}
	}
	if err = Trim(context.Background(), s.DB, 30, 3, 1<<20); err != nil {
		t.Fatal(err)
	}
	var count int
	s.DB.QueryRow("SELECT COUNT(*) FROM audit_events").Scan(&count)
	if count != 3 {
		t.Fatalf("count=%d", count)
	}
	var body string
	s.DB.QueryRow("SELECT context_json FROM audit_events LIMIT 1").Scan(&body)
	if contains(body, "secret") || contains(body, "Bearer abc") {
		t.Fatal("secret reached audit sink")
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
