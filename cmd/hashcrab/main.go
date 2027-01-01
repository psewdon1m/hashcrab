package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/hashcrab/hashcrab/internal/aggregate"
	"github.com/hashcrab/hashcrab/internal/audit"
	"github.com/hashcrab/hashcrab/internal/classify"
	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/control"
	"github.com/hashcrab/hashcrab/internal/corpus"
	"github.com/hashcrab/hashcrab/internal/ingest"
	"github.com/hashcrab/hashcrab/internal/ops"
	"github.com/hashcrab/hashcrab/internal/privacy"
	"github.com/hashcrab/hashcrab/internal/report"
	"github.com/hashcrab/hashcrab/internal/store"
	stressrun "github.com/hashcrab/hashcrab/internal/stress"
	"github.com/hashcrab/hashcrab/internal/twins"
	"golang.org/x/crypto/bcrypt"
)

var version = "dev"
var revision = "unknown"

func main() {
	log.SetFlags(log.Ldate | log.Ltime | log.LUTC)
	if err := run(os.Args[1:]); err != nil {
		log.Printf("ERROR %v", err)
		os.Exit(1)
	}
}

func run(args []string) (returnedErr error) {
	if len(args) == 0 {
		return usageError()
	}
	if args[0] == "version" {
		if len(args) == 2 && args[1] == "--json" {
			return printJSON(map[string]string{"version": version, "revision": revision})
		}
		if len(args) != 1 {
			return errors.New("version accepts only --json")
		}
		fmt.Println(version)
		return nil
	}
	if args[0] == "hash-password" {
		fs := flag.NewFlagSet("hash-password", flag.ContinueOnError)
		cost := fs.Int("cost", bcrypt.DefaultCost, "bcrypt cost")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		var password string
		switch fs.NArg() {
		case 0:
			body, err := io.ReadAll(io.LimitReader(os.Stdin, 1025))
			if err != nil || len(body) > 1024 {
				return errors.New("read password from stdin failed or exceeded 1024 bytes")
			}
			password = strings.TrimSuffix(strings.TrimSuffix(string(body), "\n"), "\r")
		case 1:
			password = fs.Arg(0)
		default:
			return errors.New("hash-password accepts one argument or password on stdin")
		}
		if password == "" {
			return errors.New("password must not be empty")
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(password), *cost)
		if err != nil {
			return err
		}
		fmt.Println(string(hash))
		return nil
	}

	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	configPath := fs.String("config", "config/lab.yaml", "configuration file")
	switch args[0] {
	case "hosts":
		structured := fs.Bool("json", false, "print named host roles")
		roleFilter := fs.String("role", "", "print only public, agent or control hostnames")
		profile := fs.Bool("profile", false, "print the configuration profile")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		cfg, err := config.Load(*configPath)
		if err != nil {
			return err
		}
		if *profile {
			if *structured || *roleFilter != "" {
				return errors.New("--profile is exclusive")
			}
			fmt.Println(choose(cfg.Profile, "baseline"))
			return nil
		}
		if *roleFilter != "" {
			if *structured || *roleFilter != "public" && *roleFilter != "agent" && *roleFilter != "control" {
				return errors.New("choose a valid hostname role")
			}
			roles, err := cfg.HostRoles()
			if err != nil {
				return err
			}
			for _, role := range roles {
				if role.Role == *roleFilter {
					fmt.Println(role.Host)
				}
			}
			return nil
		}
		if *structured {
			roles, err := cfg.HostRoles()
			if err != nil {
				return err
			}
			return printJSON(roles)
		}
		hosts, err := cfg.Hostnames()
		if err != nil {
			return err
		}
		fmt.Println(strings.Join(hosts, " "))
		return nil
	case "content-check":
		reportPath := fs.String("report", "", "write the quality report to this path")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		cfg, err := config.Load(*configPath)
		if err != nil {
			return err
		}
		report, checkErr := corpus.CheckContent(cfg)
		if *reportPath == "" {
			if err := printJSON(report); err != nil {
				return err
			}
		} else {
			raw, err := json.MarshalIndent(report, "", "  ")
			if err != nil {
				return err
			}
			if err := os.WriteFile(*reportPath, append(raw, '\n'), 0o640); err != nil {
				return err
			}
		}
		return checkErr
	case "generate":
		output := fs.String("out", "", "release directory")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		cfg, err := config.Load(*configPath)
		if err != nil {
			return err
		}
		if cfg.IsTwins() {
			manifest, err := twins.Generate(cfg, choose(*output, cfg.Paths.Generated))
			if err != nil {
				return err
			}
			return printJSON(manifest)
		}
		manifest, err := corpus.Generate(cfg, choose(*output, cfg.Paths.Generated))
		if err != nil {
			return err
		}
		return printJSON(manifest)
	case "preflight":
		root := fs.String("root", "", "release directory")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		cfg, err := config.Load(*configPath)
		if err != nil {
			return err
		}
		if cfg.IsTwins() {
			result, err := twins.Verify(cfg, choose(*root, cfg.Paths.Generated))
			if err != nil {
				return err
			}
			return printJSON(result)
		}
		result, err := corpus.PreflightRelease(cfg, choose(*root, cfg.Paths.Generated))
		if err != nil {
			return err
		}
		return printJSON(result)
	case "twins-reader":
		root := fs.String("root", "", "verified release directory")
		socket := fs.String("socket", "", "listen on an absolute private Unix socket")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		cfg, err := config.Load(*configPath)
		if err != nil {
			return err
		}
		if *socket != "" {
			return twins.ServeReaderSocket(cfg, choose(*root, cfg.Paths.Generated), *socket)
		}
		return twins.ServeReader(cfg, choose(*root, cfg.Paths.Generated))
	case "twins-import", "twins-metric", "twins-freeze", "twins-admit", "twins-open", "twins-invalidate":
		root := fs.String("root", "", "verified release directory")
		window := fs.String("window", "", "local twins window ID")
		format := fs.String("format", "json", "report format json or csv")
		evidence := fs.String("evidence", "", "local reviewed admission document")
		approval := fs.String("approval", "", "recorded admission hash")
		fixtureAt := fs.String("fixture-at", "", "UTC simulation clock for a local fixture window")
		incident := fs.String("reason", "", "fixed incident reason")
		refreshRegistry := fs.Bool("refresh-registry", false, "fetch, verify and pin the provider registry with a new window")
		fixtureRegistry := fs.String("fixture-registry", "", "offline prefix feed for reserved-zone tests")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		ctx := context.Background()
		cfg, db, err := openConfigured(ctx, *configPath)
		if err != nil {
			return err
		}
		defer db.Close()
		if !cfg.IsTwins() || *window == "" {
			return errors.New("twins profile and explicit window required")
		}
		now := time.Now().UTC()
		if *fixtureAt != "" {
			now, err = time.Parse(time.RFC3339Nano, *fixtureAt)
			if err != nil || now.Location() != time.UTC {
				return errors.New("fixture time must explicitly use UTC")
			}
			roles, err := cfg.HostRoles()
			if err != nil {
				return err
			}
			for _, role := range roles {
				if !strings.HasSuffix(role.Host, ".example") && !strings.HasSuffix(role.Host, ".test") && !strings.HasSuffix(role.Host, ".invalid") {
					return errors.New("fixture clock requires a reserved host zone")
				}
			}
		}
		switch args[0] {
		case "twins-import":
			var update *classify.RegistryUpdate
			if *fixtureRegistry != "" && (!*refreshRegistry || *fixtureAt == "") {
				return errors.New("a test provider feed requires a reserved-zone fixture and registry refresh")
			}
			if *refreshRegistry {
				client, err := registryFixtureClient(*fixtureRegistry)
				if err != nil {
					return err
				}
				update, err = classify.FetchRegistry(ctx, classify.WithReflection(cfg.Registry), client)
				if err != nil {
					return err
				}
			}
			return twins.ImportWindowWithRegistry(ctx, db.DB, cfg, choose(*root, cfg.Paths.Generated), *window, update)
		case "twins-admit":
			a, err := twins.ReadAdmission(*evidence)
			if err != nil {
				return err
			}
			if (a.Mode == "local") != (*fixtureAt != "") {
				return errors.New("admission requires the matching clock mode")
			}
			checked, err := twins.Verify(cfg, choose(*root, cfg.Paths.Generated))
			if err != nil {
				return err
			}
			if a.Manifest != checked.Manifest {
				return errors.New("admission manifest differs from the checked release")
			}
			hash, err := twins.Admit(ctx, db.DB, *window, a, now)
			if err != nil {
				return err
			}
			return printJSON(map[string]string{"sha256": hash, "state": "READY"})
		case "twins-open":
			if err := twins.OpenWindow(ctx, db.DB, *window, *approval, *fixtureAt != "", now); err != nil {
				return err
			}
			return printJSON(map[string]string{"state": "OBSERVING"})
		case "twins-invalidate":
			if err := twins.InvalidateWindow(ctx, db.DB, *window, *incident, now); err != nil {
				return err
			}
			return printJSON(map[string]string{"state": "INVALID"})
		}
		if args[0] == "twins-freeze" {
			hash, err := twins.Freeze(ctx, db.DB, *window, now)
			if err != nil {
				return err
			}
			return printJSON(map[string]string{"sha256": hash})
		}
		m, err := twins.Measure(ctx, db.DB, *window)
		if err != nil {
			return err
		}
		switch *format {
		case "json":
			return printJSON(m)
		case "csv":
			return m.CSV(os.Stdout)
		default:
			return errors.New("report format must be json or csv")
		}
	case "twins-external-import", "twins-external-status", "twins-indexnow":
		window := fs.String("window", "", "explicit local twins window ID")
		input := fs.String("input", "", "normalized external JSON import")
		mode := fs.String("mode", "off", "off, dry-run or live")
		receiver := fs.String("receiver", "", "loopback dry-run HTTP receiver")
		seed := fs.Bool("seed", false, "enqueue the start batch")
		approved := fs.String("approved-manifest", "", "operator-approved live manifest SHA-256")
		change := fs.String("change", "", "local IndexNow lifecycle event")
		keyFile := fs.String("key-file", "", "read the ownership key from a mounted file")
		once := fs.Bool("once", false, "make at most one approved start notification for this manifest")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		ctx := context.Background()
		cfg, db, err := openConfigured(ctx, *configPath)
		if err != nil {
			return err
		}
		defer db.Close()
		if !cfg.IsTwins() || *window == "" {
			return errors.New("twins profile and explicit window required")
		}
		if args[0] == "twins-external-status" {
			if _, err := twins.Measure(ctx, db.DB, *window); err != nil {
				return err
			}
			status, err := twins.ExternalStatus(ctx, db.DB, *window)
			if err != nil {
				return err
			}
			return printJSON(status)
		}
		if args[0] == "twins-indexnow" {
			if *change != "" {
				if *mode != "dry-run" {
					return errors.New("lifecycle fixture requires dry-run")
				}
				if err := twins.QueueIndexChange(ctx, db.DB, *window, *change, time.Now().UTC()); err != nil {
					return err
				}
			}
			keyEnv := "HASHCRAB_INDEXNOW_TEST_KEY"
			if *mode == "live" {
				keyEnv = "HASHCRAB_INDEXNOW_KEY"
			}
			key := os.Getenv(keyEnv)
			if *keyFile != "" {
				f, err := os.Open(*keyFile)
				if err != nil {
					return errors.New("cannot open IndexNow key file")
				}
				data, readErr := io.ReadAll(io.LimitReader(f, 131))
				f.Close()
				if readErr != nil || len(data) > 130 {
					return errors.New("cannot read IndexNow key file")
				}
				key = strings.TrimSpace(string(data))
			}
			now := time.Now().UTC()
			var counts twins.IndexCounts
			if *once {
				if *mode != "live" || *receiver != "" || *change != "" || !*seed {
					return errors.New("one-time submission requires the approved live start batch")
				}
				counts, err = twins.SendIndexNowOnce(ctx, db.DB, *window, key, *approved, now)
			} else {
				counts, err = twins.SendIndexNow(ctx, db.DB, *window, *mode, *receiver, key, *approved, *seed, now)
			}
			if err != nil {
				return err
			}
			return printJSON(counts)
		}
		hash, err := twins.ImportExternal(ctx, db.DB, *window, *input)
		if err != nil {
			return err
		}
		return printJSON(map[string]string{"sha256": hash})
	case "twins-nginx":
		root := fs.String("root", "", "verified release directory")
		documentRoot := fs.String("document-root", "/srv/hashcrab/twins", "absolute Nginx release mount")
		port := fs.Int("port", 443, "TLS listen port")
		cert := fs.String("certificate", "/etc/hashcrab/tls/fullchain.pem", "certificate containing all seven SANs")
		key := fs.String("private-key", "/etc/hashcrab/tls/privkey.pem", "TLS private key path")
		indexKey := fs.String("index-key-file", "", "optional public IndexNow key file")
		indexKeyMount := fs.String("index-key-mount", "", "host path of the gated public IndexNow file")
		rawLog := fs.String("raw-log", "", "override the configured observation log")
		opsLog := fs.String("ops-log", "", "override the separate operations log")
		certDir := fs.String("certificate-dir", "", "root of the per-host live certificates")
		readerSocket := fs.String("reader-socket", "", "host path of the isolated reader Unix socket")
		httpInclude := fs.Bool("http-include", false, "emit an include for an existing Nginx http context")
		publicGate := fs.String("public-gate", "", "root-owned host gate shared by public and agent hosts")
		edgeGeneration := fs.String("edge-generation", "", "local generation identifier for readiness")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		cfg, err := config.Load(*configPath)
		if err != nil {
			return err
		}
		observationLog := choose(*rawLog, cfg.Paths.RawLog)
		operationsLog := choose(*opsLog, twins.OperationsLogPath(observationLog))
		var data []byte
		if *certDir != "" || *readerSocket != "" || *httpInclude || *publicGate != "" || *edgeGeneration != "" || *indexKeyMount != "" {
			data, err = twins.NginxForHost(cfg, choose(*root, cfg.Paths.Generated), *documentRoot, *port, observationLog, operationsLog,
				twins.NginxHostOptions{CertificateDir: *certDir, ReaderSocket: *readerSocket, HTTPInclude: *httpInclude, PublicGate: *publicGate,
					Generation: *edgeGeneration, IndexKeyFile: *indexKey, IndexKeyMount: *indexKeyMount})
		} else {
			data, err = twins.NginxWithLogs(cfg, choose(*root, cfg.Paths.Generated), *documentRoot, *cert, *key, *port, *indexKey, observationLog, operationsLog)
		}
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(data)
		return err
	case "twins-external-fetch":
		window := fs.String("window", "", "reviewed window")
		source := fs.String("source", "", "google-inspection, google-search or google-generative")
		from := fs.String("from", "", "first report date in provider timezone")
		until := fs.String("until", "", "last report date in provider timezone")
		zone := fs.String("timezone", "America/Los_Angeles", "provider calendar timezone")
		properties := fs.String("properties", "", "JSON object mapping both hosts to their verified properties")
		quota := fs.Int("quota", 72, "maximum inspections per run")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		return fetchTwinsExternal(*configPath, *window, *source, *from, *until, *zone, *properties, *quota)
	case "twins-diff":
		current := fs.String("current", "", "active verified release")
		candidate := fs.String("candidate", "", "verified candidate release")
		approval := fs.String("approval", "", "reviewed comparison SHA-256")
		requireReviewed := fs.Bool("require-reviewed", false, "reject a changed candidate without matching approval")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		cfg, err := config.Load(*configPath)
		if err != nil {
			return err
		}
		if !cfg.IsTwins() || *current == "" || *candidate == "" {
			return errors.New("twins profile and both release roots required")
		}
		diff, err := twins.CompareReleases(cfg, *current, *candidate)
		if err != nil {
			return err
		}
		if err = printJSON(diff); err != nil {
			return err
		}
		if *requireReviewed && diff.Previous != diff.Candidate && *approval != diff.Approval {
			return errors.New("the candidate differs from the active release and requires the reviewed comparison hash")
		}
		return nil
	case "twins-configure":
		return configureDeployment(os.Stdout, fs, configPath, args[1:])
	case "twins-layout":
		prefix := fs.String("prefix", "", "absolute installed stack root")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		cfg, err := config.Load(*configPath)
		if err != nil {
			return err
		}
		return writeTwinsLayout(os.Stdout, cfg, *prefix)
	case "prepare":
		root := fs.String("root", "", "release directory")
		window := fs.String("window", "baseline-28d", "observation window ID")
		generate := fs.Bool("generate", true, "generate a fresh corpus release")
		refreshRegistry := fs.Bool("refresh-registry", false, "fetch and activate official registry feeds before pinning the window")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		return prepare(context.Background(), *configPath, *root, *window, *generate, *refreshRegistry)
	case "migrate":
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		cfg, s, err := openConfigured(context.Background(), *configPath)
		_ = cfg
		if err != nil {
			return err
		}
		defer s.Close()
		return printJSON(map[string]any{"status": "migrated", "database": cfg.Database.Path})
	case "import":
		manifestPath := fs.String("manifest", "", "corpus manifest path")
		window := fs.String("window", "baseline-28d", "observation window ID")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		ctx := context.Background()
		cfg, s, err := openConfigured(ctx, *configPath)
		if err != nil {
			return err
		}
		defer s.Close()
		path := choose(*manifestPath, filepath.Join(cfg.Paths.Generated, "corpus-manifest.json"))
		manifest, err := corpus.ReadManifest(path)
		if err != nil {
			return err
		}
		if err := corpus.ImportAndPrepareWindow(ctx, s.DB, cfg, manifest, *window, classify.Version, aggregate.Version, classify.SeedRegistryTx); err != nil {
			return err
		}
		return printJSON(map[string]any{"status": "imported", "manifestHash": manifest.ManifestHash, "window": *window})
	case "registry-update":
		activate := fs.Bool("activate", false, "activate the immutable source snapshot")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		ctx := context.Background()
		cfg, s, err := openConfigured(ctx, *configPath)
		if err != nil {
			return err
		}
		defer s.Close()
		if cfg.IsTwins() && *activate {
			if _, err := twins.ActiveRegistryBinding(ctx, s.DB); err == nil {
				return errors.New("registry refresh during an observation must remain a candidate")
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if err := classify.SeedRegistry(ctx, s.DB, cfg.Registry); err != nil {
			return err
		}
		result, err := classify.UpdateRegistry(ctx, s.DB, cfg.Registry, nil, *activate)
		if err != nil {
			return err
		}
		return printJSON(result)
	case "ingest":
		path := fs.String("path", "", "edge JSONL path")
		all := fs.Bool("all-files", false, "ingest uncompressed rotations before the active file")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		ctx := context.Background()
		cfg, s, err := openConfigured(ctx, *configPath)
		if err != nil {
			return err
		}
		defer s.Close()
		protector, err := loadProtector(cfg)
		if err != nil {
			return err
		}
		ingestor := &ingest.Ingestor{DB: s.DB, Protector: protector, MaxEventBytes: cfg.Limits.MaxEventBytes, PrivateDays: cfg.Retention.PrivateDays}
		paths := []string{choose(*path, cfg.Paths.RawLog)}
		if *all {
			paths, err = discoverRawLogs(paths[0])
			if err != nil {
				return err
			}
		}
		var results []ingest.Result
		for _, candidate := range paths {
			result, runErr := ingestor.RunOnce(ctx, candidate)
			if os.IsNotExist(runErr) {
				continue
			}
			if runErr != nil {
				return runErr
			}
			results = append(results, result)
		}
		return printJSON(results)
	case "twins-probe":
		window := fs.String("window", "", "observation ID")
		input := fs.String("input", "", "probe file")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		ctx := context.Background()
		cfg, s, err := openConfigured(ctx, *configPath)
		if err != nil {
			return err
		}
		defer s.Close()
		if !cfg.IsTwins() {
			return errors.New("twins profile required")
		}
		raw, err := os.ReadFile(*input)
		if err != nil {
			return err
		}
		var probe twins.Probe
		if err = json.Unmarshal(raw, &probe); err != nil {
			return err
		}
		signal, err := twins.RecordProbe(ctx, s.DB, *window, probe, time.Now().UTC())
		if err != nil {
			return err
		}
		return printJSON(map[string]string{"signal": signal})
	case "classify":
		once := fs.Bool("once", false, "run one batch only")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		ctx := context.Background()
		cfg, s, err := openConfigured(ctx, *configPath)
		if err != nil {
			return err
		}
		defer s.Close()
		total := 0
		if cfg.IsTwins() {
			if err = classify.StartRun(ctx, s.DB, time.Now()); err != nil {
				return err
			}
			defer func() {
				finishErr := classify.FinishRun(ctx, s.DB, time.Now(), total, returnedErr)
				if returnedErr == nil {
					returnedErr = finishErr
				}
			}()
		}
		protector, err := loadProtector(cfg)
		if err != nil {
			return err
		}
		if err := classify.SeedRegistry(ctx, s.DB, cfg.Registry); err != nil {
			return err
		}
		activeRegistry, err := classify.ActiveRegistryVersion(ctx, s.DB, cfg.Registry.Version)
		if err != nil {
			return err
		}
		if cfg.IsTwins() {
			pinned, err := twins.ActiveRegistryBinding(ctx, s.DB)
			if err == nil {
				activeRegistry = pinned
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		cfg.Registry.Version = activeRegistry
		classifier, err := classify.New(s.DB, protector, cfg.Registry)
		if err != nil {
			return err
		}
		for {
			n, runErr := classifier.RunPending(ctx, cfg.Limits.ClassificationBatch)
			if runErr != nil {
				return runErr
			}
			total += n
			if *once || n < cfg.Limits.ClassificationBatch {
				break
			}
		}
		return printJSON(map[string]any{"classified": total, "classifierVersion": classify.Version, "registryVersion": cfg.Registry.Version})
	case "aggregate":
		window := fs.String("window", "baseline-28d", "observation window ID")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		ctx := context.Background()
		_, s, err := openConfigured(ctx, *configPath)
		if err != nil {
			return err
		}
		defer s.Close()
		result, err := aggregate.Run(ctx, s.DB, *window)
		if err != nil {
			return err
		}
		return printJSON(result)
	case "freeze":
		window := fs.String("window", "baseline-28d", "observation window ID")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		ctx := context.Background()
		_, s, err := openConfigured(ctx, *configPath)
		if err != nil {
			return err
		}
		defer s.Close()
		if err := report.FreezeWindow(ctx, s.DB, *window); err != nil {
			return err
		}
		return printJSON(map[string]any{"status": "frozen", "window": *window})
	case "report":
		window := fs.String("window", "baseline-28d", "observation window ID")
		persist := fs.Bool("persist", false, "persist immutable report; requires frozen window")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		ctx := context.Background()
		_, s, err := openConfigured(ctx, *configPath)
		if err != nil {
			return err
		}
		defer s.Close()
		value, err := report.Build(ctx, s.DB, *window, *persist)
		if err != nil {
			return err
		}
		return printJSON(value)
	case "backup":
		out := fs.String("out", "", "new backup ZIP path")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		ctx := context.Background()
		cfg, s, err := openConfigured(ctx, *configPath)
		if err != nil {
			return err
		}
		defer s.Close()
		path := *out
		if path == "" {
			path = filepath.Join(cfg.Paths.BackupDir, "hashcrab-"+time.Now().UTC().Format("20060102T150405Z")+".zip")
		}
		manifest, err := ops.CreateBackupBounded(ctx, s, path, version, time.Now(), cfg.Limits.MaxBackupBytes)
		if err != nil {
			return err
		}
		if _, err := ops.VerifyBackup(path); err != nil {
			return fmt.Errorf("verify newly created backup: %w", err)
		}
		return printJSON(manifest)
	case "verify-backup":
		path := fs.String("path", "", "backup ZIP path")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *path == "" {
			return errors.New("--path is required")
		}
		manifest, err := ops.VerifyBackup(*path)
		if err != nil {
			return err
		}
		return printJSON(manifest)
	case "restore":
		path := fs.String("path", "", "backup ZIP path")
		target := fs.String("target", "", "new database path")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *path == "" || *target == "" {
			return errors.New("--path and --target are required")
		}
		manifest, err := ops.RestoreBackup(context.Background(), *path, *target, 5000)
		if err != nil {
			return err
		}
		return printJSON(manifest)
	case "retention":
		archiveDir := fs.String("archive-dir", "runtime/archives", "sanitized fact archive directory")
		pruneEdge := fs.Bool("prune-edge", true, "prune expired rotated edge journals")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		ctx := context.Background()
		cfg, s, err := openConfigured(ctx, *configPath)
		if err != nil {
			return err
		}
		defer s.Close()
		purged, err := ops.PurgeExpiredPrivate(ctx, s.DB, time.Now())
		if err != nil {
			return err
		}
		var archives []ops.ArchiveResult
		cutoff := time.Now().UTC().Add(-time.Duration(cfg.Retention.FactsDays) * 24 * time.Hour)
		for {
			item, runErr := ops.ArchiveRequestFacts(ctx, s.DB, *archiveDir, cutoff, 1000)
			if runErr != nil {
				return runErr
			}
			if item.RecordCount == 0 {
				break
			}
			archives = append(archives, item)
		}
		var removed []string
		if *pruneEdge {
			removed, err = ops.PruneRotatedRawLogs(cfg.Paths.RawLog, cfg.Retention.RawDays, time.Now())
			if err != nil {
				return err
			}
		}
		if err := audit.Trim(ctx, s.DB, cfg.Retention.AuditDays, cfg.Retention.AuditCount, cfg.Retention.AuditBytes); err != nil {
			return err
		}
		return printJSON(map[string]any{"privatePurged": purged, "factArchives": archives, "rawLogsRemoved": removed})
	case "safety":
		diskPercent := fs.Int("disk-percent", -1, "observed disk use percent; auto when omitted")
		nginxInclude := fs.String("nginx-include", "", "generated Nginx safety include")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		ctx := context.Background()
		cfg, s, err := openConfigured(ctx, *configPath)
		if err != nil {
			return err
		}
		defer s.Close()
		if *diskPercent < 0 {
			*diskPercent, err = ops.DiskUsagePercent(filepath.Dir(cfg.Database.Path))
			if err != nil {
				return err
			}
		}
		state, err := ops.ApplySafety(ctx, s.DB, cfg.Limits, *diskPercent, cfg.Paths.SafetyState, *nginxInclude, time.Now())
		if err != nil {
			return err
		}
		return printJSON(state)
	case "monitor":
		edgePort := fs.Int("edge-port", 0, "host TLS port for a local twins installation")
		edgeCA := fs.String("edge-ca", "", "trusted CA file for the local twins installation")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		ctx := context.Background()
		cfg, s, err := openConfigured(ctx, *configPath)
		if err != nil {
			return err
		}
		defer s.Close()
		var client *http.Client
		var token string
		if *edgePort != 0 || *edgeCA != "" {
			if !cfg.IsTwins() {
				return errors.New("local TLS monitor requires the twins profile")
			}
			client, err = stage05MonitorClient(*edgePort, *edgeCA)
		} else {
			token, err = configuredSecret(cfg.Security.InternalTokenEnv)
			if err == nil && token == "" {
				return fmt.Errorf("environment variable %s is required", cfg.Security.InternalTokenEnv)
			}
		}
		if err != nil {
			return err
		}
		result, err := ops.MonitorSites(ctx, s.DB, cfg, client, token)
		if err != nil {
			return err
		}
		if err := printJSON(result); err != nil {
			return err
		}
		if result.Failed > 0 {
			return fmt.Errorf("%d monitored endpoints failed", result.Failed)
		}
		return nil
	case "serve":
		listen := fs.String("listen", "", "listen address override")
		fixtureAt := fs.String("fixture-at", "", "reserved test-zone panel clock")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		return serve(*configPath, *listen, *fixtureAt)
	case "stress":
		eventsCount := fs.Int("events", 1_000_000, "number of valid core events")
		chunk := fs.Int("chunk", 10_000, "events per rotated file")
		workDir := fs.String("work-dir", "", "preserved empty work directory; temporary by default")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		root := *workDir
		cleanup := false
		if root == "" {
			var err error
			root, err = os.MkdirTemp("", "hashcrab-stress-")
			if err != nil {
				return err
			}
			cleanup = true
		}
		if cleanup {
			defer os.RemoveAll(root)
		}
		result, err := stressrun.Run(context.Background(), root, *eventsCount, *chunk)
		if err != nil {
			return err
		}
		return printJSON(result)
	default:
		return usageError()
	}
}

func prepare(ctx context.Context, configPath, root, window string, generate, refreshRegistry bool) error {
	cfg, s, err := openConfigured(ctx, configPath)
	if err != nil {
		return err
	}
	defer s.Close()
	root = choose(root, cfg.Paths.Generated)
	if generate {
		if _, err := corpus.Generate(cfg, root); err != nil {
			return err
		}
	}
	preflight, err := corpus.PreflightRelease(cfg, root)
	if err != nil {
		return err
	}
	manifest, err := corpus.ReadManifest(filepath.Join(root, "corpus-manifest.json"))
	if err != nil {
		return err
	}
	updateRegistry := classify.SeedRegistryTx
	if refreshRegistry {
		update, err := classify.FetchRegistry(ctx, cfg.Registry, nil)
		if err != nil {
			return err
		}
		updateRegistry = update.SeedAndActivate
	}
	if err := corpus.ImportAndPrepareWindow(ctx, s.DB, cfg, manifest, window, classify.Version, aggregate.Version, updateRegistry); err != nil {
		return err
	}
	return printJSON(map[string]any{"status": "prepared", "window": window, "preflight": preflight})
}

func openConfigured(ctx context.Context, path string) (config.Config, *store.Store, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return config.Config{}, nil, err
	}
	s, err := store.Open(cfg.Database.Path, cfg.Database.BusyTimeoutMS)
	if err != nil {
		return config.Config{}, nil, err
	}
	if err := s.Migrate(ctx); err != nil {
		s.Close()
		return config.Config{}, nil, err
	}
	return cfg, s, nil
}

func loadProtector(cfg config.Config) (*privacy.Protector, error) {
	read := func(name string, required bool) ([]byte, error) {
		if name == "" {
			if required {
				return nil, errors.New("secret environment variable name is empty")
			}
			return nil, nil
		}
		value, err := configuredSecret(name)
		if err != nil {
			return nil, err
		}
		if value == "" {
			if required {
				return nil, fmt.Errorf("environment variable %s is required", name)
			}
			return nil, nil
		}
		return privacy.DecodeKey(value)
	}
	encryption, err := read(cfg.Security.EncryptionKeyEnv, true)
	if err != nil {
		return nil, err
	}
	fingerprint, err := read(cfg.Security.FingerprintKeyEnv, true)
	if err != nil {
		return nil, err
	}
	previous, err := read(cfg.Security.PreviousFingerprintEnv, false)
	if err != nil {
		return nil, err
	}
	return privacy.New(encryption, fingerprint, previous, cfg.Security.KeyEpoch, cfg.Security.PreviousKeyEpoch, cfg.Security.FingerprintVersion)
}

func serve(configPath, listenOverride, fixtureAt string) error {
	ctx := context.Background()
	cfg, s, err := openConfigured(ctx, configPath)
	if err != nil {
		return err
	}
	defer s.Close()
	keyValue, err := configuredSecret(cfg.Security.SessionKeyEnv)
	if err != nil {
		return err
	}
	if keyValue == "" {
		return fmt.Errorf("environment variable %s is required", cfg.Security.SessionKeyEnv)
	}
	key, err := base64.StdEncoding.DecodeString(keyValue)
	if err != nil {
		return fmt.Errorf("decode session key: %w", err)
	}
	owner, err := configuredSecret(cfg.Security.OwnerPasswordHashEnv)
	if err != nil {
		return err
	}
	readonly, err := configuredSecret(cfg.Security.ReadOnlyPasswordHashEnv)
	if err != nil {
		return err
	}
	if owner == "" || readonly == "" {
		return errors.New("owner and readonly bcrypt password hashes are required")
	}
	auth, err := control.NewAuth(s.DB, key, time.Duration(cfg.Server.SessionTTLMinutes)*time.Minute, strings.HasPrefix(cfg.Server.PublicBaseURL, "https://"), []control.User{{Username: "owner", Role: "Owner", Hash: []byte(owner)}, {Username: "readonly", Role: "ReadOnly", Hash: []byte(readonly)}})
	if err != nil {
		return err
	}
	app, err := control.NewServer(s.DB, cfg, auth)
	if err != nil {
		return err
	}
	if fixtureAt != "" {
		if !cfg.IsTwins() {
			return errors.New("fixture clock requires the twins profile")
		}
		clock, err := time.Parse(time.RFC3339Nano, fixtureAt)
		if err != nil || clock.Location() != time.UTC {
			return errors.New("fixture time must explicitly use UTC")
		}
		roles, err := cfg.HostRoles()
		if err != nil {
			return err
		}
		for _, role := range roles {
			if !strings.HasSuffix(role.Host, ".example") && !strings.HasSuffix(role.Host, ".test") && !strings.HasSuffix(role.Host, ".invalid") {
				return errors.New("fixture clock requires a reserved host zone")
			}
		}
		app.Now = func() time.Time { return clock }
	}
	listen := choose(listenOverride, cfg.Server.Listen)
	server := &http.Server{Addr: listen, Handler: app.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go func() {
		<-stop.Done()
		shutdownCtx, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = server.Shutdown(shutdownCtx)
	}()
	log.Printf("control plane listening on %s", listen)
	err = server.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func discoverRawLogs(active string) ([]string, error) {
	dir, base := filepath.Dir(active), filepath.Base(active)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{active}, nil
		}
		return nil, err
	}
	type candidate struct {
		path     string
		modified time.Time
	}
	var rotations []candidate
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), base+".") || strings.HasSuffix(entry.Name(), ".gz") {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return nil, infoErr
		}
		rotations = append(rotations, candidate{filepath.Join(dir, entry.Name()), info.ModTime()})
	}
	sort.Slice(rotations, func(i, j int) bool { return rotations[i].modified.Before(rotations[j].modified) })
	paths := make([]string, 0, len(rotations)+1)
	for _, item := range rotations {
		paths = append(paths, item.path)
	}
	paths = append(paths, active)
	return paths, nil
}

func printJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func choose(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}

func usageError() error {
	return errors.New("usage: hashcrab <hosts|prepare|generate|preflight|content-check|migrate|import|registry-update|ingest|classify|aggregate|freeze|report|backup|verify-backup|restore|retention|safety|monitor|serve|stress|twins-import|twins-metric|twins-admit|twins-open|twins-invalidate|twins-freeze|twins-layout|twins-configure|twins-diff|twins-reader|twins-nginx|twins-indexnow|twins-external-import|twins-external-fetch|hash-password|version> [flags]")
}
