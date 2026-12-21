package control

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/store"
	"golang.org/x/crypto/bcrypt"
)

func testServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(filepath.Join("..", "..", "config", "lab.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery staple"), bcrypt.MinCost)
	auth, err := NewAuth(s.DB, bytes.Repeat([]byte{9}, 32), time.Hour, false, []User{{Username: "owner", Role: "Owner", Hash: hash}})
	if err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(s.DB, cfg, auth)
	if err != nil {
		t.Fatal(err)
	}
	return server, s
}

func TestAuthenticationAndPrivateAPI(t *testing.T) {
	server, store := testServer(t)
	defer store.Close()
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(ts.URL + "/overview")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("unauth status=%d", resp.StatusCode)
	}
	resp.Body.Close()
	form := url.Values{"username": {"owner"}, "password": {"correct horse battery staple"}}
	resp, err = client.Post(ts.URL+"/login", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSeeOther {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("login status=%d body=%s", resp.StatusCode, body)
	}
	var session *http.Cookie
	for _, cookie := range resp.Cookies() {
		if cookie.Name == "hashcrab_session" {
			session = cookie
		}
	}
	resp.Body.Close()
	if session == nil {
		t.Fatal("missing session cookie")
	}
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/control/v1/overview", nil)
	req.AddCookie(session)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "Provider-page observations") {
		t.Fatalf("api status=%d body=%s", resp.StatusCode, body)
	}
	if strings.Contains(string(body), "encrypted_source_ip") {
		t.Fatal("private data exposed")
	}
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/control/v1/audit/events?limit=1", nil)
	req.AddCookie(session)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"events"`) {
		t.Fatalf("audit events status=%d body=%s", resp.StatusCode, body)
	}
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/control/v1/audit/export", nil)
	req.AddCookie(session)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/zip" || len(body) < 100 {
		t.Fatalf("audit export status=%d type=%s bytes=%d", resp.StatusCode, resp.Header.Get("Content-Type"), len(body))
	}
}

func TestLoginInputsAreEmptyAndNoDefaultAdmin(t *testing.T) {
	server, store := testServer(t)
	defer store.Close()
	req := httptest.NewRequest(http.MethodGet, "http://example/login", nil)
	rec := httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	body := rec.Body.String()
	if !strings.Contains(body, "name=\"password\"") || !strings.Contains(body, "value=\"\"") {
		t.Fatal("login fields are not explicitly empty")
	}
	if strings.Contains(body, "value=\"admin\"") {
		t.Fatal("default administrator leaked into form")
	}
}
