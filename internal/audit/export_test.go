package audit

import (
	"archive/zip"
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"github.com/hashcrab/hashcrab/internal/store"
)

func TestAuditPaginationAndExport(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(filepath.Join(t.TempDir(), "test.db"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := Record(ctx, s.DB, Event{Action: "test", ActorType: "operator", ActorID: "owner", TargetType: "test", TargetID: "item", Summary: "safe", Context: map[string]any{"password": "secret"}}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := List(ctx, s.DB, Query{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Events) != 2 || page.NextCursor == "" {
		t.Fatalf("unexpected page %+v", page)
	}
	next, err := List(ctx, s.DB, Query{Limit: 2, Cursor: page.NextCursor})
	if err != nil || len(next.Events) != 1 {
		t.Fatalf("next=%+v err=%v", next, err)
	}
	var out bytes.Buffer
	manifest, err := ExportZIP(ctx, s.DB, Query{Action: "test"}, 100, 1<<20, &out)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Records != 3 {
		t.Fatalf("records=%d", manifest.Records)
	}
	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != 3 {
		t.Fatalf("members=%d", len(zr.File))
	}
	for _, file := range zr.File {
		if file.Name == "events.ndjson" {
			r, _ := file.Open()
			var body bytes.Buffer
			_, _ = body.ReadFrom(r)
			_ = r.Close()
			if bytes.Contains(body.Bytes(), []byte("secret")) {
				t.Fatal("export leaked redacted secret")
			}
		}
	}
}
