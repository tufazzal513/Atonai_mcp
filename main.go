package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const version = "2.1.0-atonai"
const maxBody = 8 << 20

type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}
type RPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}
type ToolCall struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}
type TextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}
type ToolResult struct {
	Content []TextContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

var started = time.Now()
var requests atomic.Uint64
var httpClient = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if len(via) >= 3 {
		return errors.New("too many redirects")
	}
	if len(via) > 0 && !strings.EqualFold(req.URL.Hostname(), via[0].URL.Hostname()) {
		return errors.New("cross-host redirects are blocked")
	}
	ips, err := net.LookupIP(req.URL.Hostname())
	if err != nil {
		return err
	}
	for _, ip := range ips {
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			return errors.New("redirect to private or local network blocked")
		}
	}
	return nil
}}

func env(k, d string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return d
}
func intEnv(k string, d int) int {
	n, e := strconv.Atoi(os.Getenv(k))
	if e != nil || n < 1 {
		return d
	}
	return n
}
func boolEnv(k string) bool { return strings.EqualFold(os.Getenv(k), "true") || os.Getenv(k) == "1" }
func text(v any) string     { s, _ := v.(string); return s }
func argString(a map[string]any, k, def string) string {
	if s := text(a[k]); s != "" {
		return s
	}
	return def
}
func argInt(a map[string]any, k string, def int) int {
	if n, ok := a[k].(float64); ok {
		return int(n)
	}
	return def
}
func jsonText(v any) string {
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}
func result(v any) *ToolResult {
	return &ToolResult{Content: []TextContent{{Type: "text", Text: jsonText(v)}}}
}
func fail(err error) *ToolResult {
	return &ToolResult{IsError: true, Content: []TextContent{{Type: "text", Text: err.Error()}}}
}

func toolDefinitions() []map[string]any {
	fileItem := map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}, "content": map[string]any{"type": "string"}, "base64": map[string]any{"type": "string"}}, "required": []string{"path"}, "additionalProperties": false}
	putFilesSchema := schema(map[string]any{"owner": map[string]any{"type": "string"}, "repo": map[string]any{"type": "string"}, "branch": map[string]any{"type": "string"}, "base_branch": map[string]any{"type": "string"}, "message": map[string]any{"type": "string"}, "files": map[string]any{"type": "array", "items": fileItem}})
	tools := []map[string]any{
		{"name": "server_status", "description": "Show MCP server version, uptime, request count and enabled integrations.", "inputSchema": schema(map[string]any{})},
		{"name": "ui_design_helper", "description": "Create a practical UI design specification with color tokens, spacing, typography, component guidance and an implementation prompt. Does not render images.", "inputSchema": schema(map[string]any{"product": map[string]any{"type": "string"}, "style": map[string]any{"type": "string"}, "platform": map[string]any{"type": "string"}, "screens": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}})},
		{"name": "docs_fetch", "description": "Fetch documentation text from an approved documentation host.", "inputSchema": schema(map[string]any{"url": map[string]any{"type": "string"}, "max_chars": map[string]any{"type": "integer"}})},
		{"name": "github_repo_info", "description": "Read GitHub repository metadata.", "inputSchema": schema(map[string]any{"owner": map[string]any{"type": "string"}, "repo": map[string]any{"type": "string"}})},
		{"name": "sqlite_query", "description": "Run a read-only SQL query against SQLITE_PATH.", "inputSchema": schema(map[string]any{"sql": map[string]any{"type": "string"}, "limit": map[string]any{"type": "integer"}})},
		{"name": "workspace_list", "description": "List files and folders inside the configured workspace only.", "inputSchema": schema(map[string]any{"path": map[string]any{"type": "string"}})},
		{"name": "workspace_read", "description": "Read a UTF-8 text file inside the configured workspace only.", "inputSchema": schema(map[string]any{"path": map[string]any{"type": "string"}})},
		{"name": "workspace_write", "description": "Create or replace a UTF-8 text file inside the configured workspace only.", "inputSchema": schema(map[string]any{"path": map[string]any{"type": "string"}, "content": map[string]any{"type": "string"}, "overwrite": map[string]any{"type": "boolean"}})},
		{"name": "http_api_test", "description": "Send an HTTP request to an explicitly allowlisted hostname.", "inputSchema": schema(map[string]any{"url": map[string]any{"type": "string"}, "method": map[string]any{"type": "string"}, "headers": map[string]any{"type": "object"}, "body": map[string]any{"type": "string"}, "max_chars": map[string]any{"type": "integer"}})},
		{"name": "github_api_request", "description": "Authenticated GitHub REST API passthrough. Path is relative to api.github.com. Server injects token; callers cannot override authentication.", "inputSchema": schema(map[string]any{"method": map[string]any{"type": "string", "enum": []string{"GET", "POST", "PUT", "PATCH", "DELETE"}}, "path": map[string]any{"type": "string"}, "body": map[string]any{}, "headers": map[string]any{"type": "object"}})},
		{"name": "github_graphql_request", "description": "Authenticated GitHub GraphQL query or mutation.", "inputSchema": schema(map[string]any{"query": map[string]any{"type": "string"}, "variables": map[string]any{"type": "object"}})},
		{"name": "github_put_files", "description": "Commit multiple UTF-8 or Base64 files in one GitHub commit using Git Database API.", "inputSchema": putFilesSchema},
	}
	return append(append(tools, imageToolDefinitions()...), providerTools()...)
}

func schema(props map[string]any) map[string]any {
	return map[string]any{"type": "object", "properties": props, "additionalProperties": false}
}

func main() {
	initProviderManager()
	if !imageStoreInit() {
		log.Printf("WARNING: Image Intelligence SQLite metadata store could not be initialized at %s", imageDBPath())
	}
	port := env("PORT", "8080")
	addr := ":" + port
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "name": "atonai_mcp", "version": version, "uptime_seconds": int(time.Since(started).Seconds())})
	})
	mux.Handle("/mcp", security(http.HandlerFunc(mcpHandler)))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"name": "atonai_mcp", "version": version, "mcp_endpoint": "/mcp", "health_endpoint": "/health", "transport": "MCP Streamable HTTP (stateless JSON response)"})
	})
	srv := &http.Server{Addr: addr, Handler: logging(mux), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
	log.Printf("atonai_mcp %s listening on %s", version, addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
	})
}
func security(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		allowed := strings.Split(env("CORS_ALLOWED_ORIGINS", ""), ",")
		if origin != "" {
			ok := false
			for _, v := range allowed {
				if strings.TrimSpace(v) == origin {
					ok = true
				}
			}
			if ok {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
			} else if len(allowed) > 0 && strings.TrimSpace(allowed[0]) != "" {
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
		}
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "POST, GET, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Mcp-Session-Id, Mcp-Protocol-Version")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// Optional bearer authentication preserves compatibility when MCP_ACCESS_TOKEN is unset.
		if token := strings.TrimSpace(os.Getenv("MCP_ACCESS_TOKEN")); token != "" {
			got := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			if got == token {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
func mcpHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		w.Header().Set("Allow", "POST, OPTIONS")
		http.Error(w, "SSE stream is not available; use Streamable HTTP JSON POST", http.StatusMethodNotAllowed)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, GET, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	defer r.Body.Close()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, 413, RPCResponse{JSONRPC: "2.0", Error: &RPCError{-32700, "request body too large or unreadable"}})
		return
	}
	var req RPCRequest
	if err = json.Unmarshal(raw, &req); err != nil || req.JSONRPC != "2.0" {
		writeJSON(w, 400, RPCResponse{JSONRPC: "2.0", Error: &RPCError{-32700, "invalid JSON-RPC request"}})
		return
	}
	requests.Add(1)
	if len(req.ID) == 0 || string(req.ID) == "null" {
		if req.Method == "notifications/initialized" || req.Method == "notifications/cancelled" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, 202, map[string]any{})
		return
	}
	resp := RPCResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		pv := "2025-03-26"
		if p.ProtocolVersion == "2024-11-05" {
			pv = "2024-11-05"
		}
		resp.Result = map[string]any{"protocolVersion": pv, "capabilities": map[string]any{"tools": map[string]any{"listChanged": false}}, "serverInfo": map[string]any{"name": "atonai_mcp", "version": version}, "instructions": "atonai_mcp: use MCP tools for GitHub, workspace, Image Intelligence, and the Universal AI Provider Manager. Provider import is full Replace Mode and requires bearer authentication."}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": toolDefinitions()}
	case "tools/call":
		var call ToolCall
		if err := json.Unmarshal(req.Params, &call); err != nil {
			resp.Error = &RPCError{-32602, "invalid tool arguments"}
		} else {
			out := runTool(r.Context(), call)
			resp.Result = out
		}
	default:
		resp.Error = &RPCError{-32601, "method not found: " + req.Method}
	}
	writeJSON(w, 200, resp)
}

func runTool(ctx context.Context, c ToolCall) *ToolResult {
	a := c.Arguments
	if a == nil {
		a = map[string]any{}
	}
	switch c.Name {
	case "ai_provider_import", "ai_provider_list", "ai_provider_status", "ai_provider_test":
		return providerToolCall(ctx, c.Name, a)
	case "server_status":
		return result(map[string]any{"name": "atonai_mcp", "version": version, "uptime_seconds": int(time.Since(started).Seconds()), "requests": requests.Load(), "workspace": env("WORKSPACE_DIR", "./workspace"), "sqlite_enabled": sqliteAvailable(), "github_token_configured": os.Getenv("GITHUB_TOKEN") != ""})
	case "ui_design_helper":
		return uiDesign(a)
	case "docs_fetch":
		return docsFetch(ctx, a)
	case "github_repo_info":
		return githubRepo(ctx, a)
	case "sqlite_query":
		return sqliteQuery(ctx, a)
	case "workspace_list":
		return workspaceList(a)
	case "workspace_read":
		return workspaceRead(a)
	case "workspace_write":
		return workspaceWrite(a)
	case "http_api_test":
		return apiTest(ctx, a)
	case "github_api_request":
		return githubAPIRequest(ctx, a)
	case "github_graphql_request":
		return githubGraphQL(ctx, a)
	case "github_put_files":
		return githubPutFiles(ctx, a)
	case "image_intelligence_status", "image_ocr", "image_analyze", "image_describe", "image_detect_objects", "image_detect_ui", "image_compare", "screenshot_analyze", "screenshot_read_text", "screenshot_find_element", "document_image_extract", "image_archive_analyze":
		return imageToolCall(ctx, c.Name, a)
	default:
		return fail(fmt.Errorf("unknown tool: %s", c.Name))
	}
}
func uiDesign(a map[string]any) *ToolResult {
	product := argString(a, "product", "Untitled App")
	style := argString(a, "style", "modern dark premium")
	platform := argString(a, "platform", "responsive")
	screens, _ := a["screens"].([]any)
	if len(screens) == 0 {
		screens = []any{"Home", "Search", "Details", "Profile"}
	}
	return result(map[string]any{"product": product, "style": style, "platform": platform, "design_tokens": map[string]any{"colors": map[string]string{"background": "#0B0F19", "surface": "#151B2B", "surface_elevated": "#202A3D", "primary": "#3B82F6", "accent": "#06B6D4", "text": "#F8FAFC", "muted": "#94A3B8", "border": "#293449"}, "radius": map[string]string{"card": "16px", "button": "12px", "pill": "999px"}, "spacing": []int{4, 8, 12, 16, 20, 24, 32, 40, 48}, "typography": map[string]string{"heading": "24-32px / 700", "body": "14-16px / 400", "caption": "12px / 500"}}, "screens": screens, "implementation_guidance": []string{"Use responsive constraints and safe-area insets.", "Keep tap targets at least 44x44 CSS pixels.", "Use consistent spacing and reusable components.", "Provide loading, empty, error, and disabled states.", "Respect reduced-motion preferences and accessible contrast."}, "build_prompt": fmt.Sprintf("Design %s for %s in a %s visual style. Use the supplied design tokens, reusable components, accessible contrast, responsive layout, and complete loading/empty/error states.", product, platform, style)})
}

func allowedHost(host, envName string, defaults []string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	raw := os.Getenv(envName)
	list := defaults
	if raw != "" {
		list = strings.Split(raw, ",")
	}
	for _, x := range list {
		if h == strings.ToLower(strings.TrimSpace(x)) {
			return true
		}
	}
	return false
}
func safePublicURL(raw string, allowed []string, envName string) (*url.URL, error) {
	u, e := url.Parse(raw)
	if e != nil {
		return nil, e
	}
	if u.Scheme != "https" || u.User != nil || u.Hostname() == "" {
		return nil, errors.New("only valid HTTPS URLs are allowed")
	}
	if !allowedHost(u.Hostname(), envName, allowed) {
		return nil, fmt.Errorf("host %q is not allowlisted", u.Hostname())
	}
	ips, e := net.LookupIP(u.Hostname())
	if e != nil {
		return nil, fmt.Errorf("DNS lookup failed: %w", e)
	}
	for _, ip := range ips {
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			return nil, errors.New("private or local network destinations are blocked")
		}
	}
	return u, nil
}
func fetch(ctx context.Context, u *url.URL, headers map[string]string) ([]byte, int, error) {
	req, e := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if e != nil {
		return nil, 0, e
	}
	req.Header.Set("User-Agent", "AllInOneMCP/"+version)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, e := httpClient.Do(req)
	if e != nil {
		return nil, 0, e
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return b, resp.StatusCode, e
}
func docsFetch(ctx context.Context, a map[string]any) *ToolResult {
	raw := text(a["url"])
	u, e := safePublicURL(raw, []string{"go.dev", "pkg.go.dev", "developer.mozilla.org", "docs.github.com", "modelcontextprotocol.io", "github.com", "react.dev", "developer.android.com", "docs.python.org"}, "DOCS_ALLOWED_HOSTS")
	if e != nil {
		return fail(e)
	}
	b, status, e := fetch(ctx, u, nil)
	if e != nil {
		return fail(e)
	}
	if status < 200 || status >= 300 {
		return fail(fmt.Errorf("documentation server returned HTTP %d", status))
	}
	s := string(b)
	s = regexp.MustCompile(`(?s)<script.*?</script>|<style.*?</style>`).ReplaceAllString(s, " ")
	s = regexp.MustCompile(`<[^>]+>`).ReplaceAllString(s, " ")
	s = strings.Join(strings.Fields(strings.ReplaceAll(s, "&nbsp;", " ")), " ")
	n := argInt(a, "max_chars", 12000)
	if n > 20000 {
		n = 20000
	}
	if n < 1000 {
		n = 1000
	}
	if len(s) > n {
		s = s[:n] + "…"
	}
	return result(map[string]any{"url": u.String(), "http_status": status, "text": s})
}
func githubRepo(ctx context.Context, a map[string]any) *ToolResult {
	owner := text(a["owner"])
	repo := text(a["repo"])
	valid := regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
	if !valid.MatchString(owner) || !valid.MatchString(repo) {
		return fail(errors.New("owner and repo must be valid GitHub names"))
	}
	u := &url.URL{Scheme: "https", Host: "api.github.com", Path: "/repos/" + owner + "/" + repo}
	h := map[string]string{"Accept": "application/vnd.github+json"}
	if t := os.Getenv("GITHUB_TOKEN"); t != "" {
		h["Authorization"] = "Bearer " + t
	}
	b, status, e := fetch(ctx, u, h)
	if e != nil {
		return fail(e)
	}
	if status < 200 || status >= 300 {
		return fail(fmt.Errorf("GitHub API returned HTTP %d: %s", status, string(b)))
	}
	var v map[string]any
	if e = json.Unmarshal(b, &v); e != nil {
		return fail(e)
	}
	out := map[string]any{}
	for _, k := range []string{"full_name", "description", "html_url", "default_branch", "language", "stargazers_count", "forks_count", "open_issues_count", "license", "updated_at", "visibility"} {
		if x, ok := v[k]; ok {
			out[k] = x
		}
	}
	return result(out)
}

func githubToken() (string, error) {
	t := strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	if t == "" {
		return "", errors.New("GITHUB_TOKEN is not configured on the server")
	}
	return t, nil
}
func githubRequest(ctx context.Context, method, path string, body []byte, extra map[string]any) (map[string]any, error) {
	token, err := githubToken()
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.Contains(path, "\\") || strings.Contains(path, "#") {
		return nil, errors.New("path must be a relative GitHub API path beginning with /")
	}
	u, err := url.Parse("https://api.github.com" + path)
	if err != nil || u.Host != "api.github.com" {
		return nil, errors.New("invalid GitHub API path")
	}
	for _, seg := range strings.Split(u.EscapedPath(), "/") {
		if seg == ".." || seg == "%2e%2e" {
			return nil, errors.New("path traversal blocked")
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "atonai_mcp")
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range extra {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "authorization" || lk == "host" || lk == "user-agent" || lk == "x-github-api-version" || lk == "content-length" || lk == "connection" {
			return nil, fmt.Errorf("header %q cannot be overridden", k)
		}
		if strings.ContainsAny(k, "\r\n") || strings.ContainsAny(fmt.Sprint(v), "\r\n") {
			return nil, errors.New("invalid header")
		}
		req.Header.Set(k, fmt.Sprint(v))
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var parsed any
	if len(bytes.TrimSpace(data)) == 0 {
		parsed = map[string]any{}
	} else if json.Unmarshal(data, &parsed) != nil {
		parsed = string(data)
	}
	out := map[string]any{"status": resp.StatusCode, "ok": resp.StatusCode >= 200 && resp.StatusCode < 300, "body": parsed}
	if !out["ok"].(bool) {
		if m, ok := parsed.(map[string]any); ok {
			if x := m["message"]; x != nil {
				out["message"] = x
			}
			if x := m["documentation_url"]; x != nil {
				out["documentation_url"] = x
			}
		}
	}
	return out, nil
}
func githubAPIRequest(ctx context.Context, a map[string]any) *ToolResult {
	method := strings.ToUpper(argString(a, "method", "GET"))
	switch method {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
	default:
		return fail(errors.New("method must be GET, POST, PUT, PATCH, or DELETE"))
	}
	var body []byte
	if v, ok := a["body"]; ok && v != nil {
		if s, ok := v.(string); ok {
			body = []byte(s)
		} else {
			var e error
			body, e = json.Marshal(v)
			if e != nil {
				return fail(e)
			}
		}
	}
	if len(body) > 2<<20 {
		return fail(errors.New("GitHub request body exceeds 2 MB"))
	}
	headers := map[string]any{}
	if h, ok := a["headers"].(map[string]any); ok {
		headers = h
	}
	out, e := githubRequest(ctx, method, text(a["path"]), body, headers)
	if e != nil {
		return fail(e)
	}
	return result(out)
}
func githubGraphQL(ctx context.Context, a map[string]any) *ToolResult {
	q := text(a["query"])
	if strings.TrimSpace(q) == "" {
		return fail(errors.New("query is required"))
	}
	payload := map[string]any{"query": q}
	if v, ok := a["variables"]; ok {
		payload["variables"] = v
	}
	b, _ := json.Marshal(payload)
	out, e := githubRequest(ctx, "POST", "/graphql", b, nil)
	if e != nil {
		return fail(e)
	}
	return result(out)
}
func githubPutFiles(ctx context.Context, a map[string]any) *ToolResult {
	owner, repo := text(a["owner"]), text(a["repo"])
	valid := regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
	if !valid.MatchString(owner) || !valid.MatchString(repo) {
		return fail(errors.New("valid owner and repo are required"))
	}
	branch := argString(a, "branch", "main")
	baseBranch := argString(a, "base_branch", branch)
	message := argString(a, "message", "Update files")
	files, ok := a["files"].([]any)
	if !ok || len(files) == 0 || len(files) > 100 {
		return fail(errors.New("files must contain 1 to 100 entries"))
	}
	type entry struct {
		Path string `json:"path"`
		Mode string `json:"mode"`
		Type string `json:"type"`
		SHA  string `json:"sha"`
	}
	var entries []entry
	total := 0
	for _, item := range files {
		f, ok := item.(map[string]any)
		if !ok {
			return fail(errors.New("each file must be an object"))
		}
		p := text(f["path"])
		if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || strings.Contains(p, "../") || p == ".." {
			return fail(fmt.Errorf("invalid file path: %q", p))
		}
		var data []byte
		if b64 := text(f["base64"]); b64 != "" {
			var e error
			data, e = base64.StdEncoding.DecodeString(b64)
			if e != nil {
				return fail(fmt.Errorf("invalid base64 for %s", p))
			}
		} else if content, exists := f["content"].(string); exists {
			data = []byte(content)
		} else {
			return fail(fmt.Errorf("file %s requires content or base64", p))
		}
		total += len(data)
		if total > 8<<20 {
			return fail(errors.New("combined file content exceeds 8 MB"))
		}
		blobBody, _ := json.Marshal(map[string]any{"content": base64.StdEncoding.EncodeToString(data), "encoding": "base64"})
		br, e := githubRequest(ctx, "POST", fmt.Sprintf("/repos/%s/%s/git/blobs", url.PathEscape(owner), url.PathEscape(repo)), blobBody, nil)
		if e != nil {
			return fail(e)
		}
		if br["ok"] != true {
			return result(br)
		}
		bm, _ := br["body"].(map[string]any)
		sha := text(bm["sha"])
		if sha == "" {
			return fail(errors.New("GitHub did not return blob SHA"))
		}
		entries = append(entries, entry{p, "100644", "blob", sha})
	}
	getRef := func(b string) (map[string]any, error) {
		return githubRequest(ctx, "GET", fmt.Sprintf("/repos/%s/%s/git/ref/heads/%s", url.PathEscape(owner), url.PathEscape(repo), url.PathEscape(b)), nil, nil)
	}
	ref, e := getRef(branch)
	targetExists := e == nil && ref["ok"] == true
	if e != nil {
		return fail(e)
	}
	if !targetExists {
		ref, e = getRef(baseBranch)
		if e != nil {
			return fail(e)
		}
		if ref["ok"] != true {
			return result(ref)
		}
	}
	rm, _ := ref["body"].(map[string]any)
	obj, _ := rm["object"].(map[string]any)
	parentSHA := text(obj["sha"])
	if parentSHA == "" {
		return fail(errors.New("could not resolve base branch commit"))
	}
	cr, e := githubRequest(ctx, "GET", fmt.Sprintf("/repos/%s/%s/git/commits/%s", url.PathEscape(owner), url.PathEscape(repo), url.PathEscape(parentSHA)), nil, nil)
	if e != nil {
		return fail(e)
	}
	if cr["ok"] != true {
		return result(cr)
	}
	cm, _ := cr["body"].(map[string]any)
	tree, _ := cm["tree"].(map[string]any)
	baseTree := text(tree["sha"])
	treeBody, _ := json.Marshal(map[string]any{"base_tree": baseTree, "tree": entries})
	tr, e := githubRequest(ctx, "POST", fmt.Sprintf("/repos/%s/%s/git/trees", url.PathEscape(owner), url.PathEscape(repo)), treeBody, nil)
	if e != nil {
		return fail(e)
	}
	if tr["ok"] != true {
		return result(tr)
	}
	tm, _ := tr["body"].(map[string]any)
	treeSHA := text(tm["sha"])
	commitBody, _ := json.Marshal(map[string]any{"message": message, "tree": treeSHA, "parents": []string{parentSHA}})
	co, e := githubRequest(ctx, "POST", fmt.Sprintf("/repos/%s/%s/git/commits", url.PathEscape(owner), url.PathEscape(repo)), commitBody, nil)
	if e != nil {
		return fail(e)
	}
	if co["ok"] != true {
		return result(co)
	}
	com, _ := co["body"].(map[string]any)
	commitSHA := text(com["sha"])
	var update map[string]any
	if targetExists {
		ub, _ := json.Marshal(map[string]any{"sha": commitSHA, "force": false})
		update, e = githubRequest(ctx, "PATCH", fmt.Sprintf("/repos/%s/%s/git/refs/heads/%s", url.PathEscape(owner), url.PathEscape(repo), url.PathEscape(branch)), ub, nil)
	} else {
		ub, _ := json.Marshal(map[string]any{"ref": "refs/heads/" + branch, "sha": commitSHA})
		update, e = githubRequest(ctx, "POST", fmt.Sprintf("/repos/%s/%s/git/refs", url.PathEscape(owner), url.PathEscape(repo)), ub, nil)
	}
	if e != nil {
		return fail(e)
	}
	if update["ok"] != true {
		return result(update)
	}
	return result(map[string]any{"status": 200, "ok": true, "owner": owner, "repo": repo, "branch": branch, "commit_sha": commitSHA, "tree_sha": treeSHA, "files_committed": len(entries), "bytes_committed": total, "message": message})
}

func sqliteAvailable() bool { _, e := exec.LookPath(env("SQLITE3_BIN", "sqlite3")); return e == nil }
func sqliteQuery(ctx context.Context, a map[string]any) *ToolResult {
	sql := strings.TrimSpace(text(a["sql"]))
	low := strings.ToLower(sql)
	if sql == "" || strings.Contains(sql, ";") || strings.Contains(sql, "--") || strings.Contains(sql, "/*") {
		return fail(errors.New("provide one SQL statement without comments or semicolons"))
	}
	first := strings.Fields(low)
	if len(first) == 0 {
		return fail(errors.New("empty SQL"))
	}
	if first[0] != "select" && first[0] != "with" && first[0] != "pragma" && first[0] != "explain" {
		return fail(errors.New("only SELECT, WITH, PRAGMA and EXPLAIN are allowed"))
	}
	if strings.Contains(low, "pragma") && !strings.HasPrefix(low, "pragma table_info") && !strings.HasPrefix(low, "pragma database_list") {
		return fail(errors.New("only PRAGMA table_info and PRAGMA database_list are allowed"))
	}
	db := env("SQLITE_PATH", "./data/app.db")
	abs, _ := filepath.Abs(db)
	if _, e := os.Stat(abs); e != nil {
		return fail(fmt.Errorf("SQLite database not found at %s", abs))
	}
	bin, e := exec.LookPath(env("SQLITE3_BIN", "sqlite3"))
	if e != nil {
		return fail(errors.New("sqlite3 CLI is not installed; set SQLITE3_BIN or install sqlite3"))
	}
	limit := argInt(a, "limit", 100)
	if limit > 500 {
		limit = 500
	}
	if limit < 1 {
		limit = 1
	}
	wrapped := fmt.Sprintf("SELECT * FROM (%s) LIMIT %d", sql, limit)
	if strings.HasPrefix(low, "pragma") {
		wrapped = sql
	}
	cmd := exec.CommandContext(ctx, bin, "-readonly", "-json", abs, wrapped)
	out, e := cmd.CombinedOutput()
	if e != nil {
		return fail(fmt.Errorf("sqlite error: %s", strings.TrimSpace(string(out))))
	}
	return result(map[string]any{"database": abs, "rows": json.RawMessage(bytes.TrimSpace(out))})
}

func workspaceRoot() (string, error) {
	root := env("WORKSPACE_DIR", "./workspace")
	abs, e := filepath.Abs(root)
	if e != nil {
		return "", e
	}
	if e = os.MkdirAll(abs, 0700); e != nil {
		return "", e
	}
	return abs, nil
}
func safePath(rel string) (string, error) {
	if rel == "" {
		rel = "."
	}
	if filepath.IsAbs(rel) {
		return "", errors.New("absolute paths are not allowed")
	}
	clean := filepath.Clean(rel)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", errors.New("path traversal blocked")
	}
	root, e := workspaceRoot()
	if e != nil {
		return "", e
	}
	rootReal, e := filepath.EvalSymlinks(root)
	if e != nil {
		return "", e
	}
	p := filepath.Join(rootReal, clean)
	relCheck, e := filepath.Rel(rootReal, p)
	if e != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(os.PathSeparator)) {
		return "", errors.New("path escapes workspace")
	}
	probe := p
	for {
		if _, err := os.Lstat(probe); err == nil {
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		probe = parent
	}
	resolved, e := filepath.EvalSymlinks(probe)
	if e == nil {
		relResolved, err := filepath.Rel(rootReal, resolved)
		if err != nil || relResolved == ".." || strings.HasPrefix(relResolved, ".."+string(os.PathSeparator)) {
			return "", errors.New("symlink escapes workspace")
		}
		suffix, _ := filepath.Rel(probe, p)
		p = filepath.Join(resolved, suffix)
	}
	return p, nil
}
func workspaceList(a map[string]any) *ToolResult {
	p, e := safePath(argString(a, "path", "."))
	if e != nil {
		return fail(e)
	}
	entries, e := os.ReadDir(p)
	if e != nil {
		return fail(e)
	}
	out := []map[string]any{}
	for _, x := range entries {
		info, _ := x.Info()
		size := int64(0)
		if info != nil {
			size = info.Size()
		}
		out = append(out, map[string]any{"name": x.Name(), "directory": x.IsDir(), "size": size})
	}
	return result(out)
}
func workspaceRead(a map[string]any) *ToolResult {
	p, e := safePath(text(a["path"]))
	if e != nil {
		return fail(e)
	}
	info, e := os.Stat(p)
	if e != nil {
		return fail(e)
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return fail(errors.New("only regular files up to 1 MB can be read"))
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return fail(e)
	}
	return result(map[string]any{"path": text(a["path"]), "content": string(b)})
}
func workspaceWrite(a map[string]any) *ToolResult {
	rel := text(a["path"])
	content := text(a["content"])
	if len(content) > 1<<20 {
		return fail(errors.New("content exceeds 1 MB"))
	}
	p, e := safePath(rel)
	if e != nil {
		return fail(e)
	}
	if st, e := os.Stat(p); e == nil && st.IsDir() {
		return fail(errors.New("target is a directory"))
	} else if e == nil && !boolEnvValue(a["overwrite"]) {
		return fail(errors.New("file exists; set overwrite=true to replace it"))
	}
	if e = os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return fail(e)
	}
	tmp := p + ".tmp"
	if e = os.WriteFile(tmp, []byte(content), 0600); e != nil {
		return fail(e)
	}
	if e = os.Rename(tmp, p); e != nil {
		_ = os.Remove(tmp)
		return fail(e)
	}
	return result(map[string]any{"ok": true, "path": rel, "bytes_written": len(content)})
}
func boolEnvValue(v any) bool { b, _ := v.(bool); return b }

func apiTest(ctx context.Context, a map[string]any) *ToolResult {
	raw := text(a["url"])
	u, e := safePublicURL(raw, nil, "HTTP_ALLOWED_HOSTS")
	if e != nil {
		return fail(e)
	}
	method := strings.ToUpper(argString(a, "method", "GET"))
	switch method {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
	default:
		return fail(errors.New("method must be GET, POST, PUT, PATCH, or DELETE"))
	}
	body := text(a["body"])
	if len(body) > 256<<10 {
		return fail(errors.New("request body exceeds 256 KB"))
	}
	req, e := http.NewRequestWithContext(ctx, method, u.String(), strings.NewReader(body))
	if e != nil {
		return fail(e)
	}
	req.Header.Set("User-Agent", "AllInOneMCP/"+version)
	if h, ok := a["headers"].(map[string]any); ok {
		for k, v := range h {
			if strings.ContainsAny(k, "\r\n") || strings.ContainsAny(fmt.Sprint(v), "\r\n") {
				return fail(errors.New("invalid header"))
			}
			req.Header.Set(k, fmt.Sprint(v))
		}
	}
	resp, e := httpClient.Do(req)
	if e != nil {
		return fail(e)
	}
	defer resp.Body.Close()
	n := argInt(a, "max_chars", 8000)
	if n > 20000 {
		n = 20000
	}
	if n < 1000 {
		n = 1000
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, int64(n)))
	if e != nil {
		return fail(e)
	}
	return result(map[string]any{"url": u.String(), "method": method, "status": resp.StatusCode, "status_text": resp.Status, "content_type": resp.Header.Get("Content-Type"), "body": string(b), "truncated": len(b) == n})
}
