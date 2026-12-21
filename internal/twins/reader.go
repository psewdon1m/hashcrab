package twins

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
)

const readerBase = "/api/public/v1/"

type reader struct {
	c         Catalog
	digest    string
	pubs      map[string]Publication
	fragments map[string]Fragment
	resources []resource
	opts      config.TwinsConfig
	sem       chan struct{}
	mu        sync.Mutex
	second    int64
	count     int
}

type resource struct {
	URI   string `json:"uri"`
	Name  string `json:"name"`
	Mime  string `json:"mimeType"`
	Value any    `json:"-"`
}
type listing[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"nextCursor,omitempty"`
}
type query struct {
	ID     string `json:"id,omitempty"`
	Q      string `json:"q,omitempty"`
	Hub    string `json:"hub,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}

var errNotFound = errors.New("published object not found")
var info = map[string]any{"io.modelcontextprotocol/serverInfo": map[string]string{"name": "hashcrab-climate-reader", "version": "1.0.0"}}

func Reader(cfg config.Config, root string) (http.Handler, error) {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	if _, err := Verify(cfg, root); err != nil {
		return nil, err
	}
	m, err := ReadManifest(root)
	if err != nil {
		return nil, err
	}
	catalog, err := ReadCatalog(root, m)
	if err != nil {
		return nil, err
	}
	a := &reader{c: catalog, digest: m.Hash, pubs: map[string]Publication{}, fragments: map[string]Fragment{}, opts: cfg.Twins, sem: make(chan struct{}, cfg.Twins.MaxConcurrent)}
	a.addResource("site", "Climate site", map[string]string{"name": catalog.SiteName, "url": "https://" + catalog.Host + "/", "snapshot": catalog.Snapshot})
	a.addResource("publisher", "Publisher", map[string]string{"name": catalog.Publisher})
	a.addResource("catalog", "Published catalog", catalog.Publications)
	for _, p := range catalog.Publications {
		a.pubs[p.ID] = p
		a.addResource("article/"+p.ID, p.Title, p)
	}
	for _, f := range catalog.Fragments {
		a.fragments[f.ID] = f
		a.addResource("fragment/"+f.ID, f.ID, f)
	}
	handler := http.TimeoutHandler(a, time.Duration(cfg.Twins.TimeoutMS)*time.Millisecond, `{"error":"reader timed out"}`)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Robots-Tag", "noindex")
		handler.ServeHTTP(w, r)
	}), nil
}
func (a *reader) addResource(path, name string, data any) {
	a.resources = append(a.resources, resource{"https://" + a.c.Host + readerBase + "resources/" + path, name, "application/json", data})
}
func (a *reader) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	endpoint := r.URL.Path
	class := "unknown"
	switch {
	case endpoint == "/mcp" && a.opts.MCPEnabled:
		class = "mcp"
	case endpoint == readerBase+"search":
		class = "search"
	case strings.HasPrefix(endpoint, readerBase+"evidence/"):
		class = "evidence"
	default:
		reply(w, 404, map[string]string{"error": "not found"})
		return
	}
	if r.Host != a.c.Host {
		reply(w, 404, map[string]string{"error": "not found"})
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "https://"+a.c.Host {
		reply(w, 403, map[string]string{"error": "origin forbidden"})
		return
	} else if origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, MCP-Protocol-Version, Mcp-Method, Mcp-Name")
			w.WriteHeader(204)
			return
		}
	}
	start := time.Now()
	if !a.allow(start) {
		w.Header().Set("Retry-After", "1")
		reply(w, 429, map[string]string{"error": "reader rate exceeded"})
		return
	}
	select {
	case a.sem <- struct{}{}:
		defer func() { <-a.sem }()
	default:
		w.Header().Set("Retry-After", "1")
		reply(w, 429, map[string]string{"error": "reader busy"})
		return
	}
	var status, n int
	method := class
	if class == "mcp" {
		status, method, n = a.mcp(w, r)
	} else {
		status, n = a.rest(w, r, class)
	}
	log.Printf("public_reader class=%s operation=%s results=%d duration_ms=%d status=%d", class, method, n, time.Since(start).Milliseconds(), status)
}
func (a *reader) allow(now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.second != now.Unix() {
		a.second = now.Unix()
		a.count = 0
	}
	if a.count >= a.opts.RequestsPerSecond {
		return false
	}
	a.count++
	return true
}
func (a *reader) rest(w http.ResponseWriter, r *http.Request, class string) (int, int) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET, OPTIONS")
		return reply(w, 405, map[string]string{"error": "method not allowed"}), 0
	}
	if len(r.URL.RawQuery) > 2048 {
		return reply(w, 400, map[string]string{"error": "invalid input"}), 0
	}
	q := query{}
	switch class {
	case "search":
		input := r.URL.Query()
		for k, v := range input {
			if !slices.Contains([]string{"q", "limit", "cursor", "hub"}, k) || len(v) != 1 {
				return reply(w, 400, map[string]string{"error": "invalid input"}), 0
			}
		}
		q.Q, q.Cursor, q.Hub = input.Get("q"), input.Get("cursor"), input.Get("hub")
		if input.Has("limit") {
			limit, err := strconv.Atoi(input.Get("limit"))
			if err != nil || limit < 1 {
				return reply(w, 400, map[string]string{"error": "invalid limit"}), 0
			}
			q.Limit = limit
		}
		class = "search_evidence"
	default:
		q.ID = strings.TrimPrefix(r.URL.Path, readerBase+"evidence/")
		class = "get_evidence"
	}
	result, n, err := a.tool(class, q)
	if errors.Is(err, errNotFound) {
		return reply(w, 404, map[string]string{"error": "not found"}), 0
	}
	if err != nil {
		return reply(w, 400, map[string]string{"error": "invalid input"}), 0
	}
	return reply(w, 200, result), n
}

type rpc struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}
type rpcParams struct {
	Meta      map[string]json.RawMessage `json:"_meta"`
	Name      string                     `json:"name,omitempty"`
	URI       string                     `json:"uri,omitempty"`
	Arguments json.RawMessage            `json:"arguments,omitempty"`
	Cursor    string                     `json:"cursor,omitempty"`
}

func (a *reader) mcp(w http.ResponseWriter, r *http.Request) (int, string, int) {
	method := "invalid"
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, OPTIONS")
		return reply(w, 405, map[string]string{"error": "method not allowed"}), method, 0
	}
	if accept := r.Header.Get("Accept"); !strings.Contains(accept, "application/json") || !strings.Contains(accept, "text/event-stream") {
		return reply(w, 406, map[string]string{"error": "expected MCP response media types"}), method, 0
	}
	if ct, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); ct != "application/json" {
		return reply(w, 415, map[string]string{"error": "expected JSON"}), method, 0
	}
	var req rpc
	body := http.MaxBytesReader(w, r.Body, a.opts.MaxBodyBytes)
	err := decodeJSON(body, &req)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return rpcError(w, 413, nil, -32700, "request too large", nil), method, 0
		}
		return rpcError(w, 400, nil, -32700, "invalid JSON-RPC", nil), method, 0
	}
	if req.JSONRPC != "2.0" || !validID(req.ID) || req.Method == "" {
		return rpcError(w, 400, nil, -32600, "invalid JSON-RPC request", nil), method, 0
	}
	var p rpcParams
	if decodeJSON(strings.NewReader(string(req.Params)), &p) != nil {
		return rpcError(w, 400, req.ID, -32602, "invalid parameters", nil), method, 0
	}
	var ver string
	_ = json.Unmarshal(p.Meta["io.modelcontextprotocol/protocolVersion"], &ver)
	if ver == "" || r.Header.Get("MCP-Protocol-Version") != ver || r.Header.Get("Mcp-Method") != req.Method {
		return rpcError(w, 400, req.ID, -32020, "header mismatch", nil), method, 0
	}
	if ver != MCPVersion {
		return rpcError(w, 400, req.ID, -32022, "unsupported protocol version", map[string]any{"requested": ver, "supported": []string{MCPVersion}}), method, 0
	}
	name := ""
	switch req.Method {
	case "tools/call":
		name = p.Name
	case "resources/read":
		name = p.URI
	}
	if req.Method == "tools/call" || req.Method == "resources/read" {
		header := r.Header.Get("Mcp-Name")
		if encoded, ok := strings.CutPrefix(header, "=?base64?"); ok && strings.HasSuffix(encoded, "?=") {
			raw, e := base64.StdEncoding.DecodeString(strings.TrimSuffix(encoded, "?="))
			if e != nil {
				header = ""
			} else {
				header = string(raw)
			}
		}
		if name == "" || name != header {
			return rpcError(w, 400, req.ID, -32020, "header mismatch", nil), method, 0
		}
	}
	if v := p.Meta["io.modelcontextprotocol/clientCapabilities"]; len(v) > 0 && v[0] != '{' {
		return rpcError(w, 400, req.ID, -32602, "invalid client capabilities", nil), method, 0
	}
	if raw := p.Meta["io.modelcontextprotocol/clientInfo"]; len(raw) > 0 {
		var i struct {
			Name    string
			Version string
		}
		if json.Unmarshal(raw, &i) != nil || i.Name == "" || i.Version == "" {
			return rpcError(w, 400, req.ID, -32602, "invalid client info", nil), method, 0
		}
	}
	result := map[string]any{"resultType": "complete", "_meta": info}
	n := 0
	method = req.Method
	operation := ""
	switch method {
	case "server/discover":
		operation = "discover"
		result["supportedVersions"] = []string{MCPVersion}
		result["capabilities"] = map[string]any{"tools": map[string]any{}, "resources": map[string]any{}}
		result["ttlMs"], result["cacheScope"] = 0, "public"
	case "ping":
		operation = "ping"
	case "tools/list":
		operation = "tools-list"
		result["tools"] = toolDefinitions()
		result["ttlMs"], result["cacheScope"] = 0, "public"
		n = 4
	case "tools/call":
		q, err := decodeToolQuery(p.Name, p.Arguments)
		if err != nil {
			return rpcError(w, 400, req.ID, -32602, "invalid tool arguments", nil), method, 0
		}
		data, count, err := a.tool(p.Name, q)
		if err != nil {
			return rpcError(w, 400, req.ID, -32602, "invalid arguments or unpublished object", nil), method, 0
		}
		method += "/" + p.Name
		operation = map[string]string{"list_publications": "publications-list", "get_publication": "publication-read", "search_evidence": "evidence-search", "get_evidence": "evidence-read"}[p.Name]
		n = count
		raw, _ := json.Marshal(data)
		result["content"] = []any{map[string]string{"type": "text", "text": string(raw)}}
		result["structuredContent"] = data
	case "resources/list":
		operation = "resources-list"
		items, next, err := paginate(a, "resources", p.Cursor, 7, a.resources)
		if err != nil {
			return rpcError(w, 400, req.ID, -32602, "invalid cursor", nil), method, 0
		}
		result["resources"] = items
		result["ttlMs"], result["cacheScope"] = 0, "public"
		if next != "" {
			result["nextCursor"] = next
		}
		n = len(items)
	case "resources/read":
		i := slices.IndexFunc(a.resources, func(v resource) bool { return v.URI == p.URI })
		if i < 0 {
			return rpcError(w, 400, req.ID, -32002, "unknown resource", nil), method, 0
		}
		res := a.resources[i]
		name := strings.TrimPrefix(res.URI, "https://"+a.c.Host+readerBase+"resources/")
		switch {
		case strings.HasPrefix(name, "article/"):
			operation = "resource-article"
		case strings.HasPrefix(name, "fragment/"):
			operation = "resource-fragment"
		case name == "catalog":
			operation = "resource-catalog"
		default:
			operation = "resource-other"
		}
		raw, _ := json.Marshal(res.Value)
		result["contents"] = []any{map[string]string{"uri": res.URI, "mimeType": res.Mime, "text": string(raw)}}
		result["ttlMs"], result["cacheScope"] = 0, "public"
		n = 1
	default:
		return rpcError(w, 404, req.ID, -32601, "method not found", nil), "unknown", 0
	}
	w.Header().Set("X-Hashcrab-MCP-Operation", operation)
	w.Header().Set("X-Hashcrab-MCP-Results", strconv.Itoa(n))
	return reply(w, 200, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}), method, n
}

func decodeToolQuery(name string, raw []byte) (query, error) {
	var q query
	if len(raw) == 0 {
		return q, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return q, errors.New("tool arguments require an object")
	}
	var allowed []string
	switch name {
	case "list_publications":
		allowed = []string{"limit", "cursor", "hub"}
	case "search_evidence":
		allowed = []string{"limit", "cursor", "hub", "q"}
	case "get_publication", "get_evidence":
		allowed = []string{"id"}
	}
	for key, value := range fields {
		if !slices.Contains(allowed, key) || string(value) == "null" {
			return q, errors.New("unexpected tool argument")
		}
	}
	if err := json.Unmarshal(raw, &q); err != nil {
		return q, err
	}
	if _, present := fields["limit"]; present && (q.Limit < 1 || q.Limit > 36) {
		return q, errors.New("tool limit must be between 1 and 36")
	}
	return q, nil
}
func validID(id json.RawMessage) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	var s string
	if id[0] == '"' {
		return json.Unmarshal(id, &s) == nil && len(s) <= 96
	}
	_, err := strconv.ParseInt(string(id), 10, 53)
	return err == nil
}
func rpcError(w http.ResponseWriter, status int, id json.RawMessage, code int, message string, data any) int {
	e := map[string]any{"code": code, "message": message}
	if data != nil {
		e["data"] = data
	}
	return reply(w, status, map[string]any{"jsonrpc": "2.0", "id": id, "error": e})
}
func reply(w http.ResponseWriter, status int, value any) int {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
	return status
}

func (a *reader) tool(name string, q query) (any, int, error) {
	if q.Limit < 0 || q.Limit > 36 || len(q.Q) > 256 || len(q.Cursor) > 128 || len(q.Hub) > 64 || len(q.ID) > 128 {
		return nil, 0, errors.New("invalid argument bounds")
	}
	limit := q.Limit
	if limit == 0 {
		limit = 7
	}
	switch name {
	case "get_publication", "get_evidence":
		if q.ID == "" || q.Q != "" || q.Hub != "" || q.Limit != 0 || q.Cursor != "" {
			return nil, 0, errors.New("invalid object arguments")
		}
		if name == "get_publication" {
			if p, ok := a.pubs[q.ID]; ok {
				return p, 1, nil
			}
		} else if f, ok := a.fragments[q.ID]; ok {
			return f, 1, nil
		}
		return nil, 0, errNotFound
	case "list_publications":
		if q.ID != "" || q.Q != "" {
			return nil, 0, errors.New("invalid list arguments")
		}
		var matching []Publication
		for _, p := range a.c.Publications {
			if q.Hub == "" || p.Hub == q.Hub {
				matching = append(matching, p)
			}
		}
		items, next, err := paginate(a, name+"\x00"+q.Hub, q.Cursor, limit, matching)
		return listing[Publication]{items, next}, len(items), err
	case "search_evidence":
		needle := strings.Fields(strings.ToLower(q.Q))
		if q.ID != "" || len(needle) == 0 || len(needle) > 24 {
			return nil, 0, errors.New("invalid search arguments")
		}
		var matching []Fragment
		for _, f := range a.c.Fragments {
			p := a.pubs[f.PageID]
			if q.Hub != "" && q.Hub != p.Hub {
				continue
			}
			hay := strings.ToLower(p.Title + " " + p.Question + " " + f.Text + " " + f.Context)
			if !slices.ContainsFunc(needle, func(s string) bool { return !strings.Contains(hay, s) }) {
				matching = append(matching, f)
			}
		}
		items, next, err := paginate(a, name+"\x00"+q.Hub+"\x00"+strings.Join(needle, " "), q.Cursor, limit, matching)
		return listing[Fragment]{items, next}, len(items), err
	default:
		return nil, 0, errors.New("unknown tool")
	}
}
func paginate[T any](a *reader, filter, cursor string, limit int, values []T) ([]T, string, error) {
	hash := sha256.Sum256([]byte(a.digest + "\x00" + a.c.Host + "\x00" + filter))
	tag := base64.RawURLEncoding.EncodeToString(hash[:])
	offset := 0
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		encodedTag, num, ok := strings.Cut(string(raw), ":")
		if err != nil || !ok || encodedTag != tag {
			return nil, "", errors.New("cursor does not match snapshot or filter")
		}
		offset, err = strconv.Atoi(num)
		if err != nil || offset < 1 || offset >= len(values) {
			return nil, "", errors.New("invalid cursor offset")
		}
	}
	end := min(offset+limit, len(values))
	next := ""
	if end < len(values) {
		next = base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s:%d", tag, end)))
	}
	items := values[offset:end]
	if items == nil {
		items = []T{}
	}
	return items, next, nil
}
func toolDefinitions() []any {
	var out []any
	schema := func(t string) map[string]any { return map[string]any{"type": t} }
	for _, name := range []string{"list_publications", "get_publication", "search_evidence", "get_evidence"} {
		properties := map[string]any{}
		required := []string{}
		output := map[string]any{}
		switch name {
		case "get_publication", "get_evidence":
			properties["id"] = map[string]any{"type": "string", "minLength": 1, "maxLength": 128}
			required = append(required, "id")
			output = map[string]any{"type": "object", "required": []string{"id", "revision", "url"}, "properties": map[string]any{"id": schema("string"), "revision": schema("string"), "url": schema("string")}}
		default:
			properties = map[string]any{"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 36}, "cursor": schema("string"), "hub": schema("string")}
			if name == "search_evidence" {
				properties["q"] = map[string]any{"type": "string", "minLength": 1, "maxLength": 256}
				required = append(required, "q")
			}
			output = map[string]any{"type": "object", "required": []string{"items"}, "properties": map[string]any{"items": map[string]any{"type": "array", "items": schema("object")}, "nextCursor": schema("string")}}
		}
		const draft = "https://json-schema.org/draft/2020-12/schema"
		output["$schema"] = draft
		out = append(out, map[string]any{"name": name, "description": strings.ReplaceAll(name, "_", " "), "inputSchema": map[string]any{"$schema": draft, "type": "object", "properties": properties, "required": required, "additionalProperties": false}, "outputSchema": output, "annotations": map[string]bool{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false}})
	}
	return out
}

func ServeReader(cfg config.Config, root string) error {
	handler, err := Reader(cfg, root)
	if err != nil {
		return err
	}
	ip, _, _ := net.SplitHostPort(cfg.Twins.PublicListen)
	if !net.ParseIP(ip).IsLoopback() {
		return errors.New("public reader must bind loopback")
	}
	listener, err := net.Listen("tcp", cfg.Twins.PublicListen)
	if err != nil {
		return err
	}
	return serveReader(handler, listener)
}

func ServeReaderSocket(cfg config.Config, root, socket string) error {
	if !filepath.IsAbs(socket) {
		return errors.New("reader socket must be absolute")
	}
	handler, err := Reader(cfg, root)
	if err != nil {
		return err
	}
	info, err := os.Lstat(socket)
	if err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return errors.New("reader path already exists and is not a socket")
		}
		c, dialErr := net.DialTimeout("unix", socket, time.Second)
		if dialErr == nil {
			c.Close()
			return errors.New("reader socket is already serving")
		}
		if !errors.Is(dialErr, syscall.ECONNREFUSED) {
			return dialErr
		}
		if err = os.Remove(socket); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err = os.Chmod(socket, 0666); err != nil {
		return err
	}
	return serveReader(handler, listener)
}

func serveReader(handler http.Handler, listener net.Listener) error {
	s := &http.Server{Handler: handler, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 8 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	return s.Serve(listener)
}
