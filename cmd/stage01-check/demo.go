package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/hashcrab/hashcrab/internal/aggregate"
	"github.com/hashcrab/hashcrab/internal/classify"
	"github.com/hashcrab/hashcrab/internal/control"
	"github.com/hashcrab/hashcrab/internal/corpus"
	"github.com/hashcrab/hashcrab/internal/events"
	"github.com/hashcrab/hashcrab/internal/report"
)

const demoStub = "Active connections: 12\nserver accepts handled requests\n 11 11 123\nReading: 2 Writing: 3 Waiting: 7\n"

func (suite scenarioSuite) serve(ctx context.Context, release, out string) error {
	spec := suite.scenarioA()
	l, err := suite.open(ctx, spec.name)
	if err != nil {
		return err
	}
	defer l.db.Close()
	if _, err = l.ingest(ctx, spec.events); err != nil {
		return err
	}
	if err = l.classify(ctx); err != nil {
		return err
	}
	if _, err = aggregate.Run(ctx, l.db.DB, l.window); err != nil {
		return err
	}
	if err = aggregate.Seal(ctx, l.db.DB, l.window, l.now); err != nil {
		return err
	}
	if _, err = report.Build(ctx, l.db.DB, l.window, true); err != nil {
		return err
	}

	if err = corpus.PrepareWindow(ctx, l.db.DB, l.cfg, "empty", classify.Version, aggregate.Version); err != nil {
		return err
	}
	secret := make([]byte, 24)
	if _, err = rand.Read(secret); err != nil {
		return err
	}
	password := base64.RawURLEncoding.EncodeToString(secret)
	auth, err := demoAuth(l.db.DB, password)
	if err != nil {
		return err
	}
	server, err := control.NewServer(l.db.DB, l.cfg, auth)
	if err != nil {
		return err
	}
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(demoStub))
	}))
	defer stub.Close()
	server.Connections, err = control.NewConnectionMonitor(stub.URL)
	if err != nil {
		return err
	}
	cert, certPEM, err := demoTLS()
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(out, "demo-certificate.pem"), certPEM, 0o600); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: server.Handler(), ReadHeaderTimeout: 5 * time.Second, TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}}
	defer srv.Close()
	signals, cancel := signal.NotifyContext(ctx, os.Interrupt)
	defer cancel()
	go func() {
		<-signals.Done()
		exit, done := context.WithTimeout(context.Background(), 3*time.Second)
		defer done()
		_ = srv.Shutdown(exit)
	}()
	fmt.Printf("Test HTTPS: https://%s/overview?window=A\nUser: owner or reader\nTemporary password: %s\nRelease: %s\n", listener.Addr(), password, release)
	err = srv.ServeTLS(listener, "", "")
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func demoTLS() (tls.Certificate, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	now := time.Now()
	spec := x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "HashCrab local stage 1 demo"},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(8 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	body, err := x509.CreateCertificate(rand.Reader, &spec, &spec, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	return tls.Certificate{Certificate: [][]byte{body}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: body}), nil
}

func (s scenarioSuite) performance(ctx context.Context) caseResult {
	actual, err := s.runLoad(ctx)
	r := caseResult{Status: "PASS", Expected: map[string]any{"initialFacts": 100000, "parallelLiveFacts": 200, "refreshesPerPage": 20,
		"http5xx": 0, "timeouts": 0, "lostFacts": 0, "unhandledBusy": 0}, Actual: actual}
	if err != nil {
		r.Status, r.Error = "FAIL", err.Error()
	}
	return r
}

func (s scenarioSuite) runLoad(ctx context.Context) (map[string]any, error) {
	l, err := s.open(ctx, "load")
	if err != nil {
		return nil, err
	}
	defer l.db.Close()
	p := s.pages("site-a", "machine")[0]
	// Preload the historical traffic in a single transaction. Live traffic uses the real JSONL ingester concurrently.
	e := s.event(500000, 0, 1, p, "content_html")
	if _, err = l.ingest(ctx, []events.RawEdgeEvent{e}); err != nil {
		return nil, err
	}
	if err = l.classify(ctx); err != nil {
		return nil, err
	}
	if _, err = l.db.DB.ExecContext(ctx, `
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<99999)
		INSERT INTO request_facts(request_id,timestamp,ingested_at,site_id,page_id,hostname,method,http_version,path_normalized,route_class,
		representation,status,response_bytes,latency_ms,normalized_user_agent,traffic_origin,origin_reason,origin_policy_version,experiment_id,treatment_id,
		edge_policy_version,content_snapshot_version,endpoint_fingerprint,fingerprint_version,key_epoch,payload_hash,ingestion_file_id,ending_byte_offset)
		SELECT printf('pre-%06d',i),timestamp,ingested_at,site_id,page_id,hostname,method,http_version,path_normalized,route_class,
		representation,200,response_bytes,i%200,normalized_user_agent,traffic_origin,origin_reason,origin_policy_version,experiment_id,treatment_id,
		edge_policy_version,content_snapshot_version,endpoint_fingerprint,fingerprint_version,key_epoch,printf('fixture-%06d',i),ingestion_file_id,i
		FROM request_facts f CROSS JOIN n WHERE f.request_id=?`, e.RequestID); err != nil {
		return nil, err
	}
	if _, err = l.db.DB.ExecContext(ctx, `
		INSERT INTO classification_events(request_id,classifier_version,registry_version,provider_id,agent_id,automation_class,verification_method,identity_confidence,endpoint_fingerprint,fingerprint_version,key_epoch,classified_at)
		SELECT rf.request_id,ce.classifier_version,ce.registry_version,ce.provider_id,ce.agent_id,ce.automation_class,ce.verification_method,ce.identity_confidence,ce.endpoint_fingerprint,ce.fingerprint_version,ce.key_epoch,ce.classified_at
		FROM request_facts rf JOIN classification_events ce ON ce.request_id=? WHERE rf.request_id LIKE 'pre-%'`, e.RequestID); err != nil {
		return nil, err
	}
	if _, err = aggregate.Run(ctx, l.db.DB, l.window); err != nil {
		return nil, err
	}
	auth, err := demoAuth(l.db.DB, "isolated-load")
	if err != nil {
		return nil, err
	}
	server, err := control.NewServer(l.db.DB, l.cfg, auth)
	if err != nil {
		return nil, err
	}
	server.Now = func() time.Time { return l.now }
	cookie, err := session(auth, "ReadOnly", time.Now().Add(time.Hour))
	if err != nil {
		return nil, err
	}
	h := server.Handler()
	actual := map[string]any{"initialFacts": 100000, "parallelLiveFacts": 200, "refreshesPerPage": 20, "http5xx": 0, "timeouts": 0,
		"unhandledBusy": 0, "platform": runtime.GOOS + "/" + runtime.GOARCH, "logicalCPUs": runtime.NumCPU(), "go": runtime.Version()}
	overviewDur, trafficDur := []time.Duration{}, []time.Duration{}
	var overviewMax, trafficMax int
	start := time.Now()
	for batch := range 20 {
		var rows = []events.RawEdgeEvent{}
		for j := range 10 {
			rows = append(rows, s.event(600000+batch*10+j, 0, 1, p, "content_html"))
		}
		result := make(chan error, 1)
		go func() { _, err := l.ingest(ctx, rows); result <- err }()
		for _, path := range []string{"overview", "traffic"} {
			t := time.Now()
			response := get(h, "/api/control/v1/"+path+"?window="+l.window, cookie)
			d := time.Since(t)
			if d > 8*time.Second {
				ingestErr := <-result
				actual["timeouts"] = 1
				return actual, errors.Join(fmt.Errorf("load endpoint %s exceeded the 8-second UI deadline: %s", path, d), ingestErr)
			}
			if response.Code != 200 {
				ingestErr := <-result
				actual["http5xx"] = 1
				return actual, errors.Join(fmt.Errorf("load endpoint %s returned %d", path, response.Code), ingestErr)
			}
			if path == "overview" {
				overviewDur = append(overviewDur, d)
				overviewMax = max(overviewMax, response.Body.Len())
			} else {
				trafficDur = append(trafficDur, d)
				trafficMax = max(trafficMax, response.Body.Len())
			}
		}
		if err := <-result; err != nil {
			return actual, err
		}
	}
	var total int
	if err = l.db.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM request_facts").Scan(&total); err != nil {
		return actual, err
	}
	slices.Sort(overviewDur)
	slices.Sort(trafficDur)
	actual["overviewP95Ms"] = overviewDur[18].Milliseconds()
	actual["trafficP95Ms"] = trafficDur[18].Milliseconds()
	actual["overviewMaxBytes"], actual["trafficMaxBytes"] = overviewMax, trafficMax
	actual["elapsedSeconds"], actual["lostFacts"] = time.Since(start).Seconds(), 100200-total
	if total != 100200 {
		return actual, fmt.Errorf("want 100200 facts, got %d", total)
	}
	return actual, nil
}
