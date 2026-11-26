package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Provider struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Kind   string   `json:"kind"`
	API    string   `json:"api"`
	Models []string `json:"models"`
}
type ProviderChainItem struct {
	Provider string `json:"p"`
	Model    string `json:"m"`
}
type ProviderConfig struct {
	Format     string              `json:"format"`
	Version    int                 `json:"version"`
	ExportedAt int64               `json:"exportedAt,omitempty"`
	Active     string              `json:"active,omitempty"`
	Custom     []Provider          `json:"custom"`
	Keys       map[string]string   `json:"keys,omitempty"`
	Enabled    map[string]bool     `json:"enabled,omitempty"`
	Fetched    map[string]any      `json:"fetched,omitempty"`
	AllKeys    map[string][]string `json:"allKeys,omitempty"`
	Chain      []ProviderChainItem `json:"chain,omitempty"`
	AutoSwitch bool                `json:"autoSwitch"`
}

var providerMu sync.RWMutex
var providerConfig ProviderConfig
var providerLoaded bool

func providerPath() string { return env("PROVIDERS_CONFIG_PATH", "./data/providers.json") }
func validateProviderConfig(c ProviderConfig) error {
	if c.Format != "clozed-providers" || c.Version != 1 {
		return errors.New("unsupported provider export format or version")
	}
	if len(c.Custom) > 100 {
		return errors.New("provider limit exceeded (max 100)")
	}
	seen := map[string]bool{}
	for _, p := range c.Custom {
		if p.ID == "" || p.Name == "" || seen[p.ID] {
			return fmt.Errorf("invalid or duplicate provider id: %s", p.ID)
		}
		seen[p.ID] = true
		u, e := url.Parse(p.API)
		if e != nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))) {
			return fmt.Errorf("provider %s must use HTTPS (localhost HTTP is allowed)", p.ID)
		}
		if len(p.Models) > 2000 {
			return fmt.Errorf("too many models for provider %s", p.ID)
		}
		if p.Kind != "openai" {
			return fmt.Errorf("unsupported provider protocol kind %q for %s", p.Kind, p.ID)
		}
	}
	for id := range c.Keys {
		if !seen[id] {
			return fmt.Errorf("key references unknown provider %s", id)
		}
	}
	for id := range c.AllKeys {
		if !seen[id] {
			return fmt.Errorf("allKeys references unknown provider %s", id)
		}
	}
	if c.Active != "" && !seen[c.Active] {
		return errors.New("active provider is not in custom list")
	}
	for _, x := range c.Chain {
		if !seen[x.Provider] || x.Model == "" {
			return errors.New("invalid model chain entry")
		}
	}
	return nil
}
func writeProviderConfig(c ProviderConfig) error {
	if e := validateProviderConfig(c); e != nil {
		return e
	}
	b, e := json.MarshalIndent(c, "", "  ")
	if e != nil {
		return e
	}
	path := providerPath()
	dir := filepath.Dir(path)
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	tmp := path + ".tmp"
	f, e := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	if _, e = f.Write(b); e != nil {
		f.Close()
		os.Remove(tmp)
		return e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		os.Remove(tmp)
		return e
	}
	if e = f.Close(); e != nil {
		os.Remove(tmp)
		return e
	}
	if e = os.Chmod(tmp, 0600); e != nil {
		os.Remove(tmp)
		return e
	}
	if e = os.Rename(tmp, path); e != nil {
		os.Remove(tmp)
		return e
	}
	providerMu.Lock()
	providerConfig = c
	providerLoaded = true
	providerMu.Unlock()
	return nil
}
func loadProviderConfig() error {
	b, e := os.ReadFile(providerPath())
	if os.IsNotExist(e) {
		providerMu.Lock()
		providerConfig = ProviderConfig{Format: "clozed-providers", Version: 1, Custom: []Provider{}, Keys: map[string]string{}, AllKeys: map[string][]string{}, Enabled: map[string]bool{}, AutoSwitch: true}
		providerLoaded = true
		providerMu.Unlock()
		return nil
	}
	if e != nil {
		return e
	}
	var c ProviderConfig
	if e = json.Unmarshal(b, &c); e != nil {
		return e
	}
	if e = validateProviderConfig(c); e != nil {
		return e
	}
	providerMu.Lock()
	providerConfig = c
	providerLoaded = true
	providerMu.Unlock()
	_ = os.Chmod(providerPath(), 0600)
	return nil
}
func providerSnapshot() ProviderConfig {
	providerMu.RLock()
	defer providerMu.RUnlock()
	b, _ := json.Marshal(providerConfig)
	var c ProviderConfig
	_ = json.Unmarshal(b, &c)
	return c
}
func providerTools() []map[string]any {
	return []map[string]any{
		{"name": "ai_provider_import", "description": "Securely import a clozed-providers JSON export. This is full REPLACE mode, validated and atomically saved. Requires MCP bearer authentication to be configured.", "inputSchema": schema(map[string]any{"json": map[string]any{"type": "string"}})},
		{"name": "ai_provider_list", "description": "List configured AI providers and model catalogue without revealing API keys.", "inputSchema": schema(map[string]any{})},
		{"name": "ai_provider_status", "description": "Show provider configuration status and routing preferences without secrets.", "inputSchema": schema(map[string]any{})},
		{"name": "ai_provider_test", "description": "Check a provider's OpenAI-compatible /models endpoint. This may consume a small amount of provider quota.", "inputSchema": schema(map[string]any{"provider_id": map[string]any{"type": "string"}})},
	}
}
func providerToolCall(ctx context.Context, name string, a map[string]any) *ToolResult {
	switch name {
	case "ai_provider_import":
		if strings.TrimSpace(os.Getenv("MCP_ACCESS_TOKEN")) == "" {
			return fail(errors.New("provider import is disabled until MCP_ACCESS_TOKEN is configured"))
		}
		raw := argString(a, "json", "")
		if raw == "" || len(raw) > 2<<20 {
			return fail(errors.New("JSON is required and must be <=2 MB"))
		}
		var c ProviderConfig
		if e := json.Unmarshal([]byte(raw), &c); e != nil {
			return fail(fmt.Errorf("invalid JSON: %w", e))
		}
		if e := writeProviderConfig(c); e != nil {
			return fail(e)
		}
		return result(map[string]any{"ok": true, "mode": "replace", "providers": len(c.Custom), "message": "Configuration replaced atomically. API keys are stored in a service-only file."})
	case "ai_provider_list":
		c := providerSnapshot()
		type item struct {
			ID, Name, Kind, API string
			Models              []string
			Enabled             bool
			Keys                int
		}
		out := make([]item, 0, len(c.Custom))
		for _, p := range c.Custom {
			n := len(c.AllKeys[p.ID])
			if strings.TrimSpace(c.Keys[p.ID]) != "" {
				n++
			}
			out = append(out, item{p.ID, p.Name, p.Kind, p.API, p.Models, c.Enabled[p.ID], n})
		}
		return result(map[string]any{"providers": out, "active": c.Active})
	case "ai_provider_status":
		c := providerSnapshot()
		enabled := 0
		for _, v := range c.Enabled {
			if v {
				enabled++
			}
		}
		return result(map[string]any{"loaded": providerLoaded, "config_path": providerPath(), "providers": len(c.Custom), "enabled": enabled, "active": c.Active, "auto_switch": c.AutoSwitch, "paid_models_require_explicit_permission": true, "keys_redacted": true})
	case "ai_provider_test":
		id := argString(a, "provider_id", "")
		c := providerSnapshot()
		var p *Provider
		for i := range c.Custom {
			if c.Custom[i].ID == id {
				p = &c.Custom[i]
				break
			}
		}
		if p == nil {
			return fail(errors.New("provider not found"))
		}
		key := strings.TrimSpace(c.Keys[id])
		if key == "" && len(c.AllKeys[id]) > 0 {
			key = c.AllKeys[id][0]
		}
		if key == "" {
			return fail(errors.New("provider has no API key; import a key first"))
		}
		baseURL, parseErr := url.Parse(p.API)
		if parseErr != nil {
			return fail(errors.New("invalid provider URL"))
		}
		ips, dnsErr := net.LookupIP(baseURL.Hostname())
		if dnsErr != nil {
			return fail(errors.New("provider hostname could not be resolved"))
		}
		for _, ip := range ips {
			if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				return fail(errors.New("provider URL resolves to a private or local address"))
			}
		}
		endpoint := strings.TrimRight(p.API, "/") + "/models"
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if e != nil {
			return fail(e)
		}
		req.Header.Set("Authorization", "Bearer "+key)
		client := &http.Client{Timeout: 10 * time.Second}
		resp, e := client.Do(req)
		if e != nil {
			return fail(e)
		}
		defer resp.Body.Close()
		var catalogue struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&catalogue)
		return result(map[string]any{"provider_id": id, "http_status": resp.StatusCode, "models_endpoint_reachable": resp.StatusCode >= 200 && resp.StatusCode < 300, "model_count": len(catalogue.Data), "model_ids": catalogue.Data})
	}
	return fail(errors.New("unknown provider operation"))
}
func initProviderManager() {
	if e := loadProviderConfig(); e != nil {
		fmt.Fprintf(os.Stderr, "WARNING: provider config not loaded: %v\\n", e)
	}
}
func providerIDs(c ProviderConfig) []string {
	a := make([]string, 0, len(c.Custom))
	for _, p := range c.Custom {
		a = append(a, p.ID)
	}
	sort.Strings(a)
	return a
}
