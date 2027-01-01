package control

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/aggregate"
	"github.com/hashcrab/hashcrab/internal/audit"
	"github.com/hashcrab/hashcrab/internal/classify"
	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/ops"
	"github.com/hashcrab/hashcrab/internal/report"
	webui "github.com/hashcrab/hashcrab/web"
)

type Metric struct{ Label, Value, Hint string }
type NavItem struct{ ID, Path, Label string }
type PageData struct {
	Title, Description, Active, Role, CSRF, Notice string
	Navigation                                     []NavItem
	Metrics                                        []Metric
	Columns                                        []string
	Rows                                           [][]string
	Settings                                       bool
	Documentation                                  bool
	Window                                         *aggregate.Window
	Windows                                        []filterOption
	Observation                                    *aggregate.Observation
	Traffic                                        *Traffic
	Connections                                    *Connections
	Filters                                        []filterField
	ExtraFilter                                    *filterField
	RunOptions                                     []filterOption
	Prev, Next, TrafficLink, ReportURL             string
	Sections                                       []tableSection
	ProviderGroups                                 []tableSection
	Health                                         []healthLine
	ReportLinks                                    []reportLink
	Report                                         *report.Baseline
	Twins                                          *twinsPage
}
type loginData struct{ Error string }

type Server struct {
	DB          *sql.DB
	Config      config.Config
	Auth        *Auth
	templates   *template.Template
	mux         *http.ServeMux
	Now         func() time.Time
	Connections *ConnectionMonitor
}

func NewServer(db *sql.DB, cfg config.Config, auth *Auth) (*Server, error) {
	tmpl, err := template.New("").Funcs(template.FuncMap{
		"deref": func(value *bool) bool { return value != nil && *value },
		"ratio": formatFraction,
		"peak": func(points []TrafficPoint) int {
			peak := 1
			for _, p := range points {
				if p.Requests != nil {
					peak = max(peak, *p.Requests)
				}
			}
			return peak
		},
	}).ParseFS(webui.Files, "templates/*.html")
	if err != nil {
		return nil, err
	}
	monitor, err := NewConnectionMonitor(os.Getenv("HASHCRAB_NGINX_STATUS_URL"))
	if err != nil {
		return nil, err
	}
	s := &Server{DB: db, Config: cfg, Auth: auth, templates: tmpl, mux: http.NewServeMux(), Now: time.Now, Connections: monitor}
	staticFS, err := fs.Sub(webui.Files, "static")
	if err != nil {
		return nil, err
	}
	s.mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticFS))))
	s.mux.HandleFunc("/healthz", s.health)
	s.mux.HandleFunc("/login", s.login)
	protected := http.NewServeMux()
	protected.HandleFunc("/", s.root)
	protected.HandleFunc("/logout", s.logout)
	for _, path := range []string{"/overview", "/traffic", "/sites", "/providers", "/experiments", "/ingestion", "/safety", "/system", "/audit", "/reports", "/settings", "/documentation"} {
		protected.HandleFunc(path, s.page)
	}
	for _, path := range []string{"/api/control/v1/overview", "/api/control/v1/traffic", "/api/control/v1/sites", "/api/control/v1/providers", "/api/control/v1/experiments", "/api/control/v1/ingestion", "/api/control/v1/safety", "/api/control/v1/system", "/api/control/v1/audit"} {
		protected.HandleFunc(path, s.api)
	}
	protected.HandleFunc("/api/control/v1/reports/baseline", s.baselineReportAPI)
	protected.HandleFunc("/api/control/v1/audit/events", s.auditEventsAPI)
	protected.HandleFunc("/api/control/v1/audit/export", s.auditExportAPI)
	if cfg.IsTwins() {
		protected.HandleFunc("/twins", s.twinsPage)
		protected.HandleFunc("/api/control/v1/twins", s.twinsAPI)
	}
	s.mux.Handle("/", privateHeaders(auth.Middleware(protected)))
	return s, nil
}

func (s *Server) Handler() http.Handler { return securityHeaders(s.mux) }

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.DB.PingContext(ctx); err != nil {
		writeJSONError(w, 503, "DATABASE_UNAVAILABLE", "Database health check failed")
		return
	}
	writeJSON(w, 200, map[string]any{"status": "UP", "time": time.Now().UTC().Format(time.RFC3339Nano), "version": "baseline-mvp.v2"})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if _, err := s.Auth.Principal(r); err == nil {
			http.Redirect(w, r, "/overview", http.StatusSeeOther)
			return
		}
		privateResponse(w)
		s.templates.ExecuteTemplate(w, "login.html", loginData{})
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8*1024)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", 400)
		return
	}
	p, err := s.Auth.Authenticate(r.Context(), r.FormValue("username"), r.FormValue("password"), clientRemoteAddress(r))
	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		s.templates.ExecuteTemplate(w, "login.html", loginData{Error: err.Error()})
		return
	}
	if err := s.Auth.SetSession(w, p); err != nil {
		http.Error(w, "session error", 500)
		return
	}
	http.Redirect(w, r, "/overview", http.StatusSeeOther)
}

func clientRemoteAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer := net.ParseIP(host)
	if peer != nil && peer.IsLoopback() {
		if forwarded := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); forwarded != nil {
			return forwarded.String()
		}
	}
	return r.RemoteAddr
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	p := principalFrom(r.Context())
	r.Body = http.MaxBytesReader(w, r.Body, 4*1024)
	_ = r.ParseForm()
	if !constantEqual(r.FormValue("csrf"), p.CSRF) {
		writeJSONError(w, 403, "CSRF_INVALID", "Invalid CSRF token")
		return
	}
	s.Auth.ClearSession(w)
	_ = audit.Record(r.Context(), s.DB, audit.Event{Action: "logout", ActorType: "operator", ActorID: p.Username, TargetType: "control_plane", TargetID: "dashboard", Summary: "Session closed"})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) root(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/overview", http.StatusSeeOther)
}

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	p := principalFrom(r.Context())
	data, err := s.requestPage(r, strings.TrimPrefix(r.URL.Path, "/"))
	if err != nil {
		http.Error(w, "Control query failed", controlStatus(err))
		return
	}
	data.Role = p.Role
	data.CSRF = p.CSRF
	data.Navigation = navigation()
	if s.Config.IsTwins() {
		data.Navigation = append(data.Navigation, twinsNavigation)
	}
	if data.Window != nil {
		for i := range data.Navigation {
			switch data.Navigation[i].ID {
			case "overview", "traffic", "sites", "providers", "experiments", "reports":
				data.Navigation[i].Path += "?window=" + url.QueryEscape(data.Window.ID)
			}
		}
	}
	if err := s.templates.ExecuteTemplate(w, "page.html", data); err != nil {
		http.Error(w, "template error", 500)
	}
}

func (s *Server) api(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/api/control/v1/")
	data, err := s.requestPage(r, name)
	if err != nil {
		code := controlStatus(err)
		writeJSONError(w, code, http.StatusText(code), "Control query failed")
		return
	}
	writeJSON(w, 200, data)
}

func (s *Server) auditEventsAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	page, err := audit.List(r.Context(), s.DB, audit.Query{
		From: r.URL.Query().Get("from"), To: r.URL.Query().Get("to"), Severity: r.URL.Query().Get("severity"),
		Action: r.URL.Query().Get("action"), Cursor: r.URL.Query().Get("cursor"), Limit: limit,
	})
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_AUDIT_QUERY", "Audit query is invalid")
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) auditExportAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	p := principalFrom(r.Context())
	if p.Role != "Owner" {
		writeJSONError(w, http.StatusForbidden, "OWNER_REQUIRED", "Audit export requires Owner role")
		return
	}
	tmp, err := os.CreateTemp("", "hashcrab-audit-*.zip")
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "EXPORT_FAILED", "Could not spool audit export")
		return
	}
	name := tmp.Name()
	defer func() { tmp.Close(); os.Remove(name) }()
	query := audit.Query{From: r.URL.Query().Get("from"), To: r.URL.Query().Get("to"), Severity: r.URL.Query().Get("severity"), Action: r.URL.Query().Get("action")}
	manifest, err := audit.ExportZIP(r.Context(), s.DB, query, 10000, 64<<20, tmp)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "EXPORT_FAILED", "Audit export could not be created")
		return
	}
	if _, err := tmp.Seek(0, 0); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "EXPORT_FAILED", "Audit export could not be read")
		return
	}
	_ = audit.Record(r.Context(), s.DB, audit.Event{Action: "audit_export", ActorType: "operator", ActorID: p.Username, TargetType: "audit_log", TargetID: "bounded_export", Summary: "Audit ZIP export created", Context: map[string]any{"records": manifest.Records, "truncated": manifest.Truncated, "from": query.From, "to": query.To, "severity": query.Severity, "action": query.Action}})
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="hashcrab-audit.zip"`)
	http.ServeContent(w, r, "hashcrab-audit.zip", time.Now(), tmp)
}

func (s *Server) requestPage(r *http.Request, name string) (PageData, error) {
	switch name {
	case "overview", "traffic", "sites", "providers", "experiments", "reports":
		return s.observationPage(r.Context(), name, r.URL.Query())
	default:
		return s.loadPage(r.Context(), name)
	}
}

func (s *Server) loadPage(ctx context.Context, name string) (PageData, error) {
	switch name {
	case "ingestion":
		return s.ingestion(ctx)
	case "safety":
		return s.safety(ctx)
	case "system":
		return s.system(ctx)
	case "audit":
		return s.auditPage(ctx)
	case "settings":
		return PageData{Title: "Settings", Description: "Browser-local appearance and baseline security information.", Active: "settings", Settings: true}, nil
	case "documentation":
		return PageData{Title: "Documentation", Description: "Operator-facing baseline contract.", Active: "documentation", Documentation: true}, nil
	default:
		return PageData{}, sql.ErrNoRows
	}
}

func (s *Server) ingestion(ctx context.Context) (PageData, error) {
	data := PageData{Title: "Ingestion", Description: "Durable cursors, generations, reconciliation and dead-letter state.", Active: "ingestion", Columns: []string{"File", "Generation", "Offset", "Seen", "Inserted", "Duplicates", "Dead letters", "Collisions", "Reconciliation"}}
	rows, err := s.DB.QueryContext(ctx, `SELECT 'Source '||f.id,f.generation,f.last_committed_offset,f.lines_seen,f.events_inserted,f.duplicates_seen,f.dead_lettered,f.collisions_seen,COALESCE(r.status,'PENDING')
		FROM ingestion_files f LEFT JOIN ingestion_reconciliations r ON r.ingestion_file_id=f.id ORDER BY f.id DESC LIMIT 200`)
	if err != nil {
		return data, err
	}
	defer rows.Close()
	for rows.Next() {
		var path, status string
		var gen int
		var off, seen, inserted, dups, dead, coll int64
		if err := rows.Scan(&path, &gen, &off, &seen, &inserted, &dups, &dead, &coll, &status); err != nil {
			return data, err
		}
		data.Rows = append(data.Rows, []string{path, strconv.Itoa(gen), fmt.Sprint(off), fmt.Sprint(seen), fmt.Sprint(inserted), fmt.Sprint(dups), fmt.Sprint(dead), fmt.Sprint(coll), status})
	}
	return data, rows.Err()
}

func (s *Server) safety(ctx context.Context) (PageData, error) {
	data := PageData{Title: "Safety", Description: "Every protective intervention is an explicit analytical interval.", Active: "safety", Columns: []string{"Severity", "Code / action", "Started", "Ended", "Reason"}}
	rows, err := s.DB.QueryContext(ctx, `SELECT 'ACTION',action,started_at,COALESCE(ended_at,'ACTIVE'),reason FROM safety_action_events
		UNION ALL SELECT severity,code,opened_at,COALESCE(closed_at,'OPEN'),message FROM alerts ORDER BY 3 DESC LIMIT 200`)
	if err != nil {
		return data, err
	}
	defer rows.Close()
	for rows.Next() {
		var a, b, c, d, e string
		if err := rows.Scan(&a, &b, &c, &d, &e); err != nil {
			return data, err
		}
		data.Rows = append(data.Rows, []string{a, b, c, d, e})
	}
	if len(data.Rows) == 0 {
		data.Notice = "No recorded safety interventions or alerts."
	}
	return data, rows.Err()
}

func (s *Server) system(ctx context.Context) (PageData, error) {
	data := PageData{Title: "System", Description: "Observation and Control Plane component health.", Active: "system", Columns: []string{"Component", "Status", "Detail"}}
	for _, check := range []struct {
		name, source, query string
		interval            time.Duration
	}{
		{"Ingestion", "Ingestion reconciliation", "SELECT MAX(last_checked_at) FROM ingestion_reconciliations", time.Minute},
		{"Classifier", "Classification events", "SELECT MAX(classified_at) FROM classification_events", 2 * time.Minute},
		{"Aggregator", "Completed runs", "SELECT MAX(completed_at) FROM aggregation_runs WHERE status='COMPLETED'", 30 * time.Minute},
		{"Verified backup", "Backup audit", "SELECT MAX(occurred_at) FROM audit_events WHERE action='backup_verified' AND outcome='success'", 48 * time.Hour},
	} {
		if s.Config.IsTwins() {
			switch check.name {
			case "Classifier":
				state, detail, err := classify.Health(ctx, s.DB, s.Now())
				if err != nil {
					return data, err
				}
				data.Rows = append(data.Rows, []string{check.name, state, detail})
				continue
			case "Aggregator":
				data.Rows = append(data.Rows, []string{check.name, "On demand", "Twins report reads request facts and classifications on request · closed windows use a frozen report"})
				continue
			case "Verified backup":
				check.interval = 24*time.Hour + 15*time.Minute
			}
		}
		var measured sql.NullString
		if err := s.DB.QueryRowContext(ctx, check.query).Scan(&measured); err != nil {
			return data, err
		}
		status, detail := "Unknown", check.source
		if measured.Valid {
			t, err := time.Parse(time.RFC3339Nano, measured.String)
			if err != nil {
				return data, err
			}
			status = "Last activity recorded"
			if s.Now().Sub(t) > check.interval {
				status = "Stale"
			}
			detail += " · " + measured.String
		}
		data.Rows = append(data.Rows, []string{check.name, status, detail})
	}
	if err := s.DB.PingContext(ctx); err != nil {
		return data, err
	}
	disk, err := ops.DiskUsagePercent(filepath.Dir(s.Config.Database.Path))
	diskState := "Unknown"
	if err == nil {
		diskState = fmt.Sprintf("%d%% used", disk)
	}
	data.Rows = append(data.Rows, []string{"Disk", diskState, "SQLite filesystem · " + s.Now().UTC().Format(time.RFC3339Nano)})
	var eventAt, ingestedAt string
	err = s.DB.QueryRowContext(ctx, `SELECT timestamp,ingested_at FROM request_facts ORDER BY timestamp_utc DESC,request_id DESC LIMIT 1`).Scan(&eventAt, &ingestedAt)
	if err != nil && err != sql.ErrNoRows {
		return data, err
	}
	lag, source := "Unknown", "Most recent completed HTTP request"
	if err == nil {
		event, err := time.Parse(time.RFC3339Nano, eventAt)
		if err != nil {
			return data, err
		}
		ingested, err := time.Parse(time.RFC3339Nano, ingestedAt)
		if err != nil {
			return data, err
		}
		lag = ingested.Sub(event).Round(time.Millisecond).String()
		source += " · ingested " + ingestedAt
	}
	data.Rows = append(data.Rows, []string{"Ingestion delay", lag, source})
	data.Rows = append(data.Rows, []string{"SQLite", "Reachable", "Database ping · " + s.Now().UTC().Format(time.RFC3339Nano)}, []string{"C4C Gateway", "OFF", "Baseline protocol"})
	return data, nil
}

func (s *Server) auditPage(ctx context.Context) (PageData, error) {
	data := PageData{Title: "Audit", Description: "Bounded append-only security and operator events.", Active: "audit", Columns: []string{"Time", "Outcome", "Action", "Actor", "Target", "Summary"}}
	rows, err := s.DB.QueryContext(ctx, `SELECT occurred_at,outcome,action,actor_type||':'||actor_id,target_type||':'||target_id,summary FROM audit_events ORDER BY occurred_at DESC LIMIT 200`)
	if err != nil {
		return data, err
	}
	defer rows.Close()
	for rows.Next() {
		var a, b, c, d, e, f string
		if err := rows.Scan(&a, &b, &c, &d, &e, &f); err != nil {
			return data, err
		}
		data.Rows = append(data.Rows, []string{a, b, c, d, e, f})
	}
	return data, rows.Err()
}

func (s *Server) baselineReportAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	id, window := r.URL.Query().Get("id"), r.URL.Query().Get("window")
	if !shortToken(id) || !shortToken(window) {
		writeJSONError(w, 400, "INVALID_REPORT", "Invalid report selector")
		return
	}
	payload, err := s.reportPayload(r.Context(), id, window)
	if err == sql.ErrNoRows {
		writeJSONError(w, 404, "REPORT_NOT_FOUND", "No baseline report snapshot exists")
		return
	}
	if err != nil {
		writeJSONError(w, 500, "QUERY_FAILED", "Report query failed")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(200)
	_, _ = w.Write([]byte(payload))
}

func navigation() []NavItem {
	return []NavItem{{"overview", "/overview", "Overview"}, {"traffic", "/traffic", "HTTP traffic"}, {"sites", "/sites", "Sites"}, {"providers", "/providers", "Providers"}, {"experiments", "/experiments", "Experiments"}, {"ingestion", "/ingestion", "Ingestion"}, {"safety", "/safety", "Safety"}, {"system", "/system", "System"}, {"reports", "/reports", "Reports"}, {"audit", "/audit", "Audit"}}
}

func privateHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { privateResponse(w); next.ServeHTTP(w, r) })
}
func privateResponse(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
}
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func writeJSONError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}
func methodNotAllowed(w http.ResponseWriter) {
	writeJSONError(w, 405, "METHOD_NOT_ALLOWED", "Method not allowed")
}
func constantEqual(a, b string) bool { return hmac.Equal([]byte(a), []byte(b)) }
