package adapter

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"forktail/internal/config"
)

// ModelInfo describes one model reported by a CLI's real configuration or provider API.
type ModelInfo struct {
	ID            string `json:"id"`
	Name          string `json:"name,omitempty"`
	ContextWindow int    `json:"contextWindow,omitempty"`
	Source        string `json:"source,omitempty"` // api | cli | config | cache | custom | alias
}

// ModelCatalog is the runtime-discovered model list for one adapter.
type ModelCatalog struct {
	AdapterID string      `json:"adapterId"`
	Models    []ModelInfo `json:"models"`
	// DefaultModel is the model the CLI will use when Cove passes no --model flag
	// (from the CLI's own settings/env); empty if unknown.
	DefaultModel string   `json:"defaultModel,omitempty"`
	Sources      []string `json:"sources"`
	Errors       []string `json:"errors,omitempty"`
	FetchedAt    int64    `json:"fetchedAt"`
	// Authoritative is true when the list came from the provider/CLI itself (not just config hints),
	// so callers may treat models absent from it as unavailable.
	Authoritative bool `json:"authoritative"`
}

// Has reports whether id is in the catalog.
func (c ModelCatalog) Has(id string) bool {
	id = strings.TrimSpace(id)
	for _, m := range c.Models {
		if m.ID == id {
			return true
		}
	}
	return false
}

const modelCacheTTL = 10 * time.Minute

type modelCacheEntry struct {
	key     string
	catalog ModelCatalog
	expires time.Time
}

var (
	modelCacheMu sync.Mutex
	modelCache   = map[string]modelCacheEntry{}
	modelFlight  = map[string]*sync.WaitGroup{}
)

func modelCacheKey(ad config.AdapterConfig) string {
	b, _ := json.Marshal(struct {
		K, C string
		A    []string
		E    map[string]string
		M    []string
	}{effectiveKind(ad), ad.Command, ad.DefaultArgs, ad.Env, ad.Models})
	return string(b)
}

// DiscoverModels returns the adapter's real model list, cached for a few minutes.
// refresh=true bypasses the cache.
func DiscoverModels(ctx context.Context, ad config.AdapterConfig, refresh bool) ModelCatalog {
	key := modelCacheKey(ad)
	for {
		modelCacheMu.Lock()
		if e, ok := modelCache[ad.ID]; ok && !refresh && e.key == key && time.Now().Before(e.expires) {
			modelCacheMu.Unlock()
			return e.catalog
		}
		if wg, busy := modelFlight[ad.ID]; busy {
			modelCacheMu.Unlock()
			done := make(chan struct{})
			go func() { wg.Wait(); close(done) }()
			select {
			case <-done:
				refresh = false
				continue
			case <-ctx.Done():
				return ModelCatalog{AdapterID: ad.ID, Models: []ModelInfo{}, Sources: []string{}, Errors: []string{ctx.Err().Error()}}
			}
		}
		wg := &sync.WaitGroup{}
		wg.Add(1)
		modelFlight[ad.ID] = wg
		modelCacheMu.Unlock()

		cat := discoverModelsUncached(ctx, ad)

		modelCacheMu.Lock()
		modelCache[ad.ID] = modelCacheEntry{key: key, catalog: cat, expires: time.Now().Add(modelCacheTTL)}
		delete(modelFlight, ad.ID)
		modelCacheMu.Unlock()
		wg.Done()
		return cat
	}
}

// CachedModels returns a cached catalog without triggering discovery.
func CachedModels(ad config.AdapterConfig) (ModelCatalog, bool) {
	modelCacheMu.Lock()
	defer modelCacheMu.Unlock()
	e, ok := modelCache[ad.ID]
	if !ok || e.key != modelCacheKey(ad) {
		return ModelCatalog{}, false
	}
	return e.catalog, true
}

type catalogBuilder struct {
	cat  ModelCatalog
	seen map[string]int
}

func newCatalogBuilder(id string) *catalogBuilder {
	return &catalogBuilder{
		cat:  ModelCatalog{AdapterID: id, Models: []ModelInfo{}, Sources: []string{}, FetchedAt: time.Now().UnixMilli()},
		seen: map[string]int{},
	}
}

func (b *catalogBuilder) add(m ModelInfo) {
	m.ID = strings.TrimSpace(m.ID)
	if m.ID == "" {
		return
	}
	if idx, ok := b.seen[m.ID]; ok {
		cur := &b.cat.Models[idx]
		if cur.Name == "" {
			cur.Name = m.Name
		}
		if cur.ContextWindow == 0 {
			cur.ContextWindow = m.ContextWindow
		}
		return
	}
	b.seen[m.ID] = len(b.cat.Models)
	b.cat.Models = append(b.cat.Models, m)
}

func (b *catalogBuilder) source(s string) {
	if s != "" && !slices.Contains(b.cat.Sources, s) {
		b.cat.Sources = append(b.cat.Sources, s)
	}
}

func (b *catalogBuilder) fail(format string, a ...any) {
	b.cat.Errors = append(b.cat.Errors, fmt.Sprintf(format, a...))
}

func (b *catalogBuilder) setDefault(m string) {
	if b.cat.DefaultModel == "" {
		b.cat.DefaultModel = strings.TrimSpace(m)
	}
}

func discoverModelsUncached(ctx context.Context, ad config.AdapterConfig) ModelCatalog {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	b := newCatalogBuilder(ad.ID)
	kind := effectiveKind(ad)

	switch kind {
	case "claude", "claude-deepseek":
		discoverClaudeModels(ctx, ad, b)
	case "codebuddy":
		discoverCodeBuddyModels(ctx, ad, b)
	case "codex":
		discoverCodexModels(ctx, ad, b)
	case "gemini":
		discoverGeminiModels(ctx, ad, b)
	case "trae":
		discoverTraeModels(ctx, ad, b)
	case "opencode":
		discoverOpenCodeModels(ctx, ad, b)
	case "shell":
		// no models
	default:
		if !isInteractiveShellCommand(ad.Command) {
			if _, ok := ResolveCommand(ad); ok {
				discoverFromHelp(ctx, ad, b)
			}
		}
	}

	for _, m := range ad.Models {
		b.add(ModelInfo{ID: m, Source: "custom"})
	}
	if len(ad.Models) > 0 {
		b.source("custom")
	}
	return b.cat
}

// ---------- Claude Code (and Anthropic-compatible gateways) ----------

func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

func readJSONFile(path string, v any) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return json.Unmarshal(data, v) == nil
}

// effectiveEnvMap merges OS env, adapter env overrides, and (optionally) a CLI settings env
// that the CLI itself applies on top of its process env.
func effectiveEnvMap(ad config.AdapterConfig, settingsEnv map[string]string) map[string]string {
	out := map[string]string{}
	for _, kv := range BuildEnv(os.Environ(), ad.Env, nil) {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[strings.ToUpper(k)] = v
		}
	}
	for k, v := range settingsEnv {
		if strings.TrimSpace(v) != "" {
			out[strings.ToUpper(k)] = v
		}
	}
	return out
}

func sameAPIHost(a, b string) bool {
	ua, ea := url.Parse(strings.TrimSpace(a))
	ub, eb := url.Parse(strings.TrimSpace(b))
	if ea != nil || eb != nil || ua.Host == "" || ub.Host == "" {
		return false
	}
	return strings.EqualFold(ua.Host, ub.Host)
}

func capitalizeASCII(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func discoverClaudeModels(ctx context.Context, ad config.AdapterConfig, b *catalogBuilder) {
	var settings struct {
		Model string            `json:"model"`
		Env   map[string]string `json:"env"`
	}
	cfgDir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR"))
	if v := strings.TrimSpace(ad.Env["CLAUDE_CONFIG_DIR"]); v != "" {
		cfgDir = v
	}
	if cfgDir == "" {
		cfgDir = filepath.Join(homeDir(), ".claude")
	}
	hasSettings := readJSONFile(filepath.Join(cfgDir, "settings.json"), &settings)
	if hasSettings {
		b.source("config")
	}

	// Respect adapter-level ANTHROPIC_BASE_URL overrides without leaking ~/.claude/settings.json
	// credentials to a different host.
	adBase := strings.TrimSpace(ad.Env["ANTHROPIC_BASE_URL"])
	settingsBase := strings.TrimSpace(settings.Env["ANTHROPIC_BASE_URL"])
	useSettingsEnv := hasSettings
	if adBase != "" && settingsBase != "" && !sameAPIHost(adBase, settingsBase) {
		useSettingsEnv = false
	}

	var env map[string]string
	if useSettingsEnv {
		env = effectiveEnvMap(ad, settings.Env)
	} else {
		env = effectiveEnvMap(ad, nil)
	}

	// The model Claude Code uses when no --model flag is passed.
	b.setDefault(env["ANTHROPIC_MODEL"])
	if useSettingsEnv {
		b.setDefault(settings.Model)
	}

	baseURL := strings.TrimRight(strings.TrimSpace(env["ANTHROPIC_BASE_URL"]), "/")
	apiKey := strings.TrimSpace(env["ANTHROPIC_API_KEY"])
	authToken := strings.TrimSpace(env["ANTHROPIC_AUTH_TOKEN"])

	gotAPI := false
	if apiKey != "" || authToken != "" {
		headers := map[string]string{"anthropic-version": "2023-06-01"}
		if apiKey != "" {
			headers["x-api-key"] = apiKey
		}
		if authToken != "" {
			headers["Authorization"] = "Bearer " + authToken
		} else if apiKey != "" {
			headers["Authorization"] = "Bearer " + apiKey
		}
		for _, u := range anthropicModelEndpoints(baseURL) {
			models, err := fetchModelList(ctx, u, headers)
			if err != nil {
				b.fail("%s: %v", redactURL(u), err)
				continue
			}
			if len(models) == 0 {
				continue
			}
			for _, m := range models {
				m.Source = "api"
				b.add(m)
			}
			b.source("api")
			gotAPI = true
			b.cat.Authoritative = true
			b.cat.Errors = nil
			break
		}
	}

	// Configured tier overrides are always valid values for this installation.
	for _, k := range []string{"ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL", "ANTHROPIC_SMALL_FAST_MODEL", "CLAUDE_CODE_SUBAGENT_MODEL"} {
		if v := strings.TrimSpace(env[k]); v != "" {
			b.add(ModelInfo{ID: v, Source: "config"})
		}
	}
	if useSettingsEnv && settings.Model != "" {
		b.add(ModelInfo{ID: settings.Model, Source: "config"})
	}

	// Official Anthropic endpoint without an API key (OAuth / subscription login): Claude Code
	// resolves these aliases to the latest models itself.
	if !gotAPI && (baseURL == "" || strings.Contains(baseURL, "api.anthropic.com")) {
		for _, a := range []string{"opus", "sonnet", "haiku"} {
			b.add(ModelInfo{ID: a, Name: "Claude " + capitalizeASCII(a) + " (latest)", Source: "alias"})
		}
		b.source("alias")
	}
}

// anthropicModelEndpoints lists candidate model-list URLs for an Anthropic(-compatible) base URL.
// Many gateways expose Anthropic at <root>/anthropic and an OpenAI-style list at <root>/models.
func anthropicModelEndpoints(baseURL string) []string {
	if baseURL == "" {
		baseURL = "https://api.anthropic.com"
	}
	out := []string{baseURL + "/v1/models?limit=1000"}
	lower := strings.ToLower(baseURL)
	if idx := strings.LastIndex(lower, "/anthropic"); idx >= 0 {
		root := strings.TrimRight(baseURL[:idx], "/")
		if root != "" {
			out = append(out, root+"/models", root+"/v1/models")
		}
	} else if !strings.Contains(lower, "api.anthropic.com") {
		out = append(out, baseURL+"/models")
	}
	return out
}

func redactURL(u string) string {
	if p, err := url.Parse(u); err == nil {
		q := p.Query()
		if q.Has("key") {
			q.Set("key", "***")
			p.RawQuery = q.Encode()
		}
		return p.String()
	}
	return u
}

var httpClient = &http.Client{Timeout: 12 * time.Second}

// fetchModelList GETs an OpenAI/Anthropic-style {"data":[{"id":...}]} or Gemini-style {"models":[...]} list.
func fetchModelList(ctx context.Context, u string, headers map[string]string) ([]ModelInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return parseModelListJSON(body)
}

func parseModelListJSON(body []byte) ([]ModelInfo, error) {
	var raw struct {
		Data   []map[string]any `json:"data"`
		Models []map[string]any `json:"models"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	items := raw.Data
	if len(items) == 0 {
		items = raw.Models
	}
	out := make([]ModelInfo, 0, len(items))
	for _, it := range items {
		id := firstString(it, "id", "slug", "model", "name")
		if id == "" {
			continue
		}
		id = strings.TrimPrefix(id, "models/")
		name := firstString(it, "display_name", "displayName")
		if name == "" {
			if n := firstString(it, "name"); n != "" && n != id && !strings.HasPrefix(n, "models/") {
				name = n
			}
		}
		out = append(out, ModelInfo{ID: id, Name: name, ContextWindow: firstInt(it, "context_window", "contextWindow", "inputTokenLimit", "max_context_window")})
	}
	return out, nil
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func firstInt(m map[string]any, keys ...string) int {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			if v > 0 {
				return int(v)
			}
		case json.Number:
			if n, err := v.Int64(); err == nil && n > 0 {
				return int(n)
			}
		}
	}
	return 0
}

// ---------- CodeBuddy Code ----------

var supportedListRe = regexp.MustCompile(`(?is)currently supported:?\s*\(([^)]*)\)`)

func discoverCodeBuddyModels(ctx context.Context, ad config.AdapterConfig, b *catalogBuilder) {
	var settings struct {
		Model string `json:"model"`
	}
	if readJSONFile(filepath.Join(homeDir(), ".codebuddy", "settings.json"), &settings) {
		b.setDefault(settings.Model)
	}
	if _, ok := ResolveCommand(ad); ok {
		help, err := runCLIHelp(ctx, ad, "--help")
		if err != nil && help == "" {
			b.fail("codebuddy --help: %v", err)
		}
		if m := supportedListRe.FindStringSubmatch(help); m != nil {
			for _, id := range splitModelList(m[1]) {
				b.add(ModelInfo{ID: id, Source: "cli"})
			}
			b.source("cli")
			b.cat.Authoritative = len(b.cat.Models) > 0
		} else {
			discoverFromHelpText(help, b)
		}
	}
	if settings.Model != "" {
		b.add(ModelInfo{ID: settings.Model, Source: "config"})
	}
}

// ---------- TRAE CLI 2.0 (traecli / traex) ----------

var (
	tomlAnyModelRe    = regexp.MustCompile(`(?m)^\s*(?:model|default_model)\s*=\s*["']([^"']+)["']`)
	tomlModelsArrayRe = regexp.MustCompile(`(?s)\bmodels\s*=\s*\[([^\]]*)\]`)
	tomlQuotedStrRe   = regexp.MustCompile(`["']([^"']+)["']`)
	tomlKVRe          = regexp.MustCompile(`^\s*([A-Za-z0-9_.-]+)\s*=\s*["']([^"']+)["']`)
	yamlModelLineRe   = regexp.MustCompile(`(?m)^\s*(?:-\s*)?(?:model|default_model)\s*:\s*["']?([A-Za-z0-9][A-Za-z0-9._:/\-\[\]]*)["']?\s*$`)
)

type traeProviderEndpoint struct {
	baseURL string
	envKey  string
	apiKey  string
}

func traeHomeDirs(ad config.AdapterConfig) []string {
	raw := []string{
		strings.TrimSpace(ad.Env["TRAE_HOME"]),
		strings.TrimSpace(os.Getenv("TRAE_HOME")),
	}
	if h := homeDir(); h != "" {
		raw = append(raw,
			filepath.Join(h, ".trae"),
			filepath.Join(h, ".trae", "cli"),
			filepath.Join(h, ".trae-cn"),
			filepath.Join(h, ".trae-cn", "cli"),
		)
	}
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, d := range raw {
		if d == "" {
			continue
		}
		clean := filepath.Clean(d)
		key := strings.ToLower(clean)
		if !seen[key] {
			seen[key] = true
			out = append(out, clean)
		}
	}
	return out
}

func parseTraeTOML(raw string, b *catalogBuilder) []traeProviderEndpoint {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	// 1. Top-level default model (before the first [table]).
	top := norm
	if idx := strings.Index(top, "\n["); idx >= 0 {
		top = top[:idx]
	}
	if m := tomlModelRe.FindStringSubmatch(top); m != nil {
		b.setDefault(m[1])
		b.add(ModelInfo{ID: m[1], Source: "config"})
	}

	// 2. Any model/default_model keys in profiles or provider blocks.
	for _, m := range tomlAnyModelRe.FindAllStringSubmatch(norm, -1) {
		if len(m) >= 2 && modelTokenRe.MatchString(strings.TrimSpace(m[1])) {
			b.add(ModelInfo{ID: m[1], Source: "config"})
		}
	}
	for _, arr := range tomlModelsArrayRe.FindAllStringSubmatch(norm, -1) {
		if len(arr) < 2 {
			continue
		}
		for _, q := range tomlQuotedStrRe.FindAllStringSubmatch(arr[1], -1) {
			if len(q) >= 2 && modelTokenRe.MatchString(strings.TrimSpace(q[1])) {
				b.add(ModelInfo{ID: q[1], Source: "config"})
			}
		}
	}

	// 3. Extract [model_providers.*] base_url + env_key/api_key for intranet gateway probing.
	var providers []traeProviderEndpoint
	var cur *traeProviderEndpoint
	inProvider := false
	for _, line := range strings.Split(norm, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		if strings.HasPrefix(trim, "[") && strings.HasSuffix(trim, "]") {
			if cur != nil && cur.baseURL != "" {
				providers = append(providers, *cur)
			}
			sec := strings.ToLower(strings.TrimSpace(trim[1 : len(trim)-1]))
			inProvider = strings.HasPrefix(sec, "model_providers.") || strings.HasPrefix(sec, "providers.")
			if inProvider {
				cur = &traeProviderEndpoint{}
			} else {
				cur = nil
			}
			continue
		}
		if !inProvider || cur == nil {
			continue
		}
		if kv := tomlKVRe.FindStringSubmatch(trim); kv != nil {
			switch strings.ToLower(kv[1]) {
			case "base_url", "api_base", "endpoint":
				cur.baseURL = strings.TrimRight(strings.TrimSpace(kv[2]), "/")
			case "env_key", "api_key_env":
				cur.envKey = strings.TrimSpace(kv[2])
			case "api_key", "token":
				cur.apiKey = strings.TrimSpace(kv[2])
			}
		}
	}
	if cur != nil && cur.baseURL != "" {
		providers = append(providers, *cur)
	}
	return providers
}

func parseTraeYAML(raw string, b *catalogBuilder) {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	for _, m := range yamlModelLineRe.FindAllStringSubmatch(norm, -1) {
		if len(m) >= 2 {
			id := strings.TrimSpace(m[1])
			if id != "" {
				b.setDefault(id)
				b.add(ModelInfo{ID: id, Source: "config"})
			}
		}
	}
}

func parseTraeModelsJSON(raw string) ([]ModelInfo, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, ""
	}
	// Strip any leading CLI warning lines before the JSON payload.
	start := strings.IndexAny(trimmed, "[{")
	if start < 0 {
		return nil, ""
	}
	payload := []byte(trimmed[start:])

	var defaultID string
	if payload[0] == '[' {
		var objArr []map[string]any
		if err := json.Unmarshal(payload, &objArr); err == nil {
			out := make([]ModelInfo, 0, len(objArr))
			for _, it := range objArr {
				id := firstString(it, "id", "slug", "model", "name")
				if id == "" {
					continue
				}
				id = strings.TrimPrefix(id, "models/")
				name := firstString(it, "display_name", "displayName")
				if name == "" {
					if n := firstString(it, "name"); n != "" && n != id {
						name = n
					}
				}
				cw := firstInt(it, "context_window", "contextWindow", "inputTokenLimit", "max_context_window")
				out = append(out, ModelInfo{ID: id, Name: name, ContextWindow: cw, Source: "cli"})
				for _, dk := range []string{"default", "is_default", "isDefault", "active", "selected"} {
					if v, ok := it[dk].(bool); ok && v && defaultID == "" {
						defaultID = id
					}
				}
			}
			return out, defaultID
		}
		var strArr []string
		if err := json.Unmarshal(payload, &strArr); err == nil {
			out := make([]ModelInfo, 0, len(strArr))
			for _, s := range strArr {
				s = strings.TrimSpace(s)
				if s != "" && modelTokenRe.MatchString(s) {
					out = append(out, ModelInfo{ID: s, Source: "cli"})
				}
			}
			return out, ""
		}
		return nil, ""
	}

	if models, err := parseModelListJSON(payload); err == nil {
		for i := range models {
			models[i].Source = "cli"
		}
		return models, ""
	}
	return nil, ""
}

func parseTraeModelsText(raw string) ([]ModelInfo, string) {
	var out []ModelInfo
	var defaultID string
	skipWords := map[string]bool{
		"id": true, "model": true, "models": true, "name": true, "slug": true,
		"provider": true, "available": true, "default": true, "usage": true,
		"error": true, "warning": true, "no": true, "none": true,
	}
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "---") || strings.HasPrefix(t, "===") {
			continue
		}
		lowerLine := strings.ToLower(t)
		isDefault := strings.HasPrefix(t, "*") || strings.Contains(lowerLine, "(default)") || strings.Contains(lowerLine, "[default]")
		cleaned := strings.TrimLeft(t, "*-•·> \t")
		fields := strings.Fields(cleaned)
		if len(fields) == 0 {
			continue
		}
		tok := strings.Trim(fields[0], ",;:()[]`\"'")
		if tok == "" || len(tok) > 120 || skipWords[strings.ToLower(tok)] {
			continue
		}
		// Require at least one hyphen/slash/dot/digit so plain prose sentences aren't misread as model IDs.
		if !modelTokenRe.MatchString(tok) || !strings.ContainsAny(tok, "-/.0123456789") {
			continue
		}
		out = append(out, ModelInfo{ID: tok, Source: "cli"})
		if isDefault && defaultID == "" {
			defaultID = tok
		}
	}
	return out, defaultID
}

func discoverTraeModels(ctx context.Context, ad config.AdapterConfig, b *catalogBuilder) {
	var providers []traeProviderEndpoint

	// 1. Inspect local TRAE config & cache files (~/.trae/traecli.toml, models_cache.json, legacy yaml).
	for _, dir := range traeHomeDirs(ad) {
		for _, tomlName := range []string{"traecli.toml", "config.toml"} {
			if data, err := os.ReadFile(filepath.Join(dir, tomlName)); err == nil {
				providers = append(providers, parseTraeTOML(string(data), b)...)
				b.source("config")
			}
		}
		for _, yamlName := range []string{"traecli.yaml", "trae_config.yaml"} {
			if data, err := os.ReadFile(filepath.Join(dir, yamlName)); err == nil {
				parseTraeYAML(string(data), b)
				b.source("config")
			}
		}
		var jsonCfg struct {
			DefaultModel string `json:"default_model"`
			Model        string `json:"model"`
		}
		if readJSONFile(filepath.Join(dir, "trae_config.json"), &jsonCfg) {
			if m := strings.TrimSpace(jsonCfg.Model); m != "" {
				b.setDefault(m)
				b.add(ModelInfo{ID: m, Source: "config"})
				b.source("config")
			}
			if m := strings.TrimSpace(jsonCfg.DefaultModel); m != "" {
				b.setDefault(m)
				b.add(ModelInfo{ID: m, Source: "config"})
				b.source("config")
			}
		}

		var cache struct {
			Models []struct {
				ID            string `json:"id"`
				Slug          string `json:"slug"`
				DisplayName   string `json:"display_name"`
				Visibility    string `json:"visibility"`
				Priority      int    `json:"priority"`
				ContextWindow int    `json:"context_window"`
			} `json:"models"`
		}
		if readJSONFile(filepath.Join(dir, "models_cache.json"), &cache) && len(cache.Models) > 0 {
			sort.SliceStable(cache.Models, func(i, j int) bool { return cache.Models[i].Priority < cache.Models[j].Priority })
			for _, m := range cache.Models {
				if m.Visibility != "" && m.Visibility != "list" {
					continue
				}
				id := strings.TrimSpace(m.Slug)
				if id == "" {
					id = strings.TrimSpace(m.ID)
				}
				b.add(ModelInfo{ID: id, Name: m.DisplayName, ContextWindow: m.ContextWindow, Source: "cache"})
			}
			b.source("cache")
			if len(b.cat.Models) > 0 {
				b.cat.Authoritative = true
			}
		}
	}

	// 2. Live CLI discovery via `trae-cli models --json` (and plain-text `trae-cli models` fallback).
	if _, ok := ResolveCommand(ad); ok {
		gotCLI := false
		if out, err := runCLIHelp(ctx, ad, "models", "--json"); err == nil || strings.TrimSpace(out) != "" {
			if models, defID := parseTraeModelsJSON(out); len(models) > 0 {
				for _, m := range models {
					b.add(m)
				}
				if defID != "" {
					b.setDefault(defID)
				}
				b.source("cli")
				b.cat.Authoritative = true
				gotCLI = true
			}
		}
		if !gotCLI {
			if out, err := runCLIHelp(ctx, ad, "models"); err == nil || strings.TrimSpace(out) != "" {
				if models, defID := parseTraeModelsText(out); len(models) > 0 {
					for _, m := range models {
						b.add(m)
					}
					if defID != "" {
						b.setDefault(defID)
					}
					b.source("cli")
					b.cat.Authoritative = true
					gotCLI = true
				}
			}
		}
	}

	// 3. Probe configured corporate/custom OpenAI-compatible gateway endpoints when CLI/cache returned empty.
	env := effectiveEnvMap(ad, nil)
	if !b.cat.Authoritative {
		for _, p := range providers {
			key := p.apiKey
			if key == "" && p.envKey != "" {
				key = strings.TrimSpace(env[strings.ToUpper(p.envKey)])
			}
			if key == "" {
				key = strings.TrimSpace(env["OPENAI_API_KEY"])
			}
			headers := map[string]string{}
			if key != "" {
				headers["Authorization"] = "Bearer " + key
			}
			if models, err := fetchModelList(ctx, p.baseURL+"/models", headers); err == nil && len(models) > 0 {
				for _, m := range models {
					m.Source = "api"
					b.add(m)
				}
				b.source("api")
				b.cat.Authoritative = true
				break
			}
		}
	}
	if !b.cat.Authoritative {
		key := strings.TrimSpace(env["TRAE_API_KEY"])
		if key == "" {
			key = strings.TrimSpace(env["OPENAI_API_KEY"])
		}
		base := strings.TrimRight(strings.TrimSpace(env["TRAE_BASE_URL"]), "/")
		if base == "" {
			base = strings.TrimRight(strings.TrimSpace(env["OPENAI_BASE_URL"]), "/")
		}
		if key != "" && base != "" {
			if models, err := fetchModelList(ctx, base+"/models", map[string]string{"Authorization": "Bearer " + key}); err == nil && len(models) > 0 {
				for _, m := range models {
					m.Source = "api"
					b.add(m)
				}
				b.source("api")
				b.cat.Authoritative = true
			}
		}
	}

	if b.cat.DefaultModel != "" {
		b.add(ModelInfo{ID: b.cat.DefaultModel, Source: "config"})
	}
}

// ---------- Codex CLI ----------

var tomlModelRe = regexp.MustCompile(`(?m)^\s*model\s*=\s*"([^"]+)"`)

func discoverCodexModels(ctx context.Context, ad config.AdapterConfig, b *catalogBuilder) {
	home := strings.TrimSpace(ad.Env["CODEX_HOME"])
	if home == "" {
		home = strings.TrimSpace(os.Getenv("CODEX_HOME"))
	}
	if home == "" {
		home = filepath.Join(homeDir(), ".codex")
	}
	if data, err := os.ReadFile(filepath.Join(home, "config.toml")); err == nil {
		// Only the top-level key (before the first [table]) is the global default model.
		top := string(data)
		if i := strings.Index(top, "\n["); i >= 0 {
			top = top[:i]
		}
		if m := tomlModelRe.FindStringSubmatch(top); m != nil {
			b.setDefault(m[1])
		}
		b.source("config")
	}
	var cache struct {
		Models []struct {
			Slug          string `json:"slug"`
			DisplayName   string `json:"display_name"`
			Visibility    string `json:"visibility"`
			Priority      int    `json:"priority"`
			ContextWindow int    `json:"context_window"`
		} `json:"models"`
	}
	if readJSONFile(filepath.Join(home, "models_cache.json"), &cache) && len(cache.Models) > 0 {
		sort.SliceStable(cache.Models, func(i, j int) bool { return cache.Models[i].Priority < cache.Models[j].Priority })
		for _, m := range cache.Models {
			if m.Visibility != "" && m.Visibility != "list" {
				continue
			}
			b.add(ModelInfo{ID: m.Slug, Name: m.DisplayName, ContextWindow: m.ContextWindow, Source: "cache"})
		}
		b.source("cache")
		b.cat.Authoritative = len(b.cat.Models) > 0
	} else {
		env := effectiveEnvMap(ad, nil)
		if key := strings.TrimSpace(env["OPENAI_API_KEY"]); key != "" {
			base := strings.TrimRight(strings.TrimSpace(env["OPENAI_BASE_URL"]), "/")
			if base == "" {
				base = "https://api.openai.com/v1"
			}
			if models, err := fetchModelList(ctx, base+"/models", map[string]string{"Authorization": "Bearer " + key}); err == nil {
				for _, m := range models {
					m.Source = "api"
					b.add(m)
				}
				b.source("api")
				b.cat.Authoritative = len(models) > 0
			} else {
				b.fail("%s/models: %v", base, err)
			}
		}
	}
	if b.cat.DefaultModel != "" {
		b.add(ModelInfo{ID: b.cat.DefaultModel, Source: "config"})
	}
	// If user pointed a codex-protocol profile at a trae/coco CLI binary, also run Trae model discovery.
	if len(b.cat.Models) == 0 {
		cmdLower := strings.ToLower(ad.Command + " " + ad.ID)
		if strings.Contains(cmdLower, "trae") || strings.Contains(cmdLower, "coco") {
			discoverTraeModels(ctx, ad, b)
		}
	}
	if len(b.cat.Models) == 0 {
		if _, ok := ResolveCommand(ad); ok {
			discoverFromHelp(ctx, ad, b)
		}
	}
}

// ---------- Gemini CLI ----------

func discoverGeminiModels(ctx context.Context, ad config.AdapterConfig, b *catalogBuilder) {
	var settings map[string]any
	if readJSONFile(filepath.Join(homeDir(), ".gemini", "settings.json"), &settings) {
		switch v := settings["model"].(type) {
		case string:
			b.setDefault(v)
		case map[string]any:
			if n, ok := v["name"].(string); ok {
				b.setDefault(n)
			}
		}
		b.source("config")
	}
	env := effectiveEnvMap(ad, nil)
	b.setDefault(env["GEMINI_MODEL"])
	key := strings.TrimSpace(env["GEMINI_API_KEY"])
	if key == "" {
		key = strings.TrimSpace(env["GOOGLE_API_KEY"])
	}
	if key != "" {
		u := "https://generativelanguage.googleapis.com/v1beta/models?pageSize=1000&key=" + url.QueryEscape(key)
		if models, err := fetchModelList(ctx, u, nil); err == nil {
			for _, m := range models {
				if !strings.HasPrefix(m.ID, "gemini") {
					continue
				}
				m.Source = "api"
				b.add(m)
			}
			b.source("api")
			b.cat.Authoritative = len(b.cat.Models) > 0
		} else {
			b.fail("generativelanguage models: %v", err)
		}
	}
	if b.cat.DefaultModel != "" {
		b.add(ModelInfo{ID: b.cat.DefaultModel, Source: "config"})
	}
	if len(b.cat.Models) == 0 {
		if _, ok := ResolveCommand(ad); ok {
			discoverFromHelp(ctx, ad, b)
		}
	}
}

// ---------- Generic: parse `<cli> --help` ----------

func discoverFromHelp(ctx context.Context, ad config.AdapterConfig, b *catalogBuilder) {
	help, err := runCLIHelp(ctx, ad, "--help")
	if err != nil && help == "" {
		b.fail("%s --help: %v", ad.Command, err)
		return
	}
	discoverFromHelpText(help, b)
}

var (
	choicesRe     = regexp.MustCompile(`(?i)\((?:choices|options|supported|available)[^:)]*:\s*([^)]*)\)`)
	parenListRe   = regexp.MustCompile(`\(([^()]*,[^()]*)\)`)
	modelTokenRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\-\[\]]*$`)
	modelOptionRe = regexp.MustCompile(`(?i)(^|\s)(-m,\s*)?--model\b`)
)

func discoverFromHelpText(help string, b *catalogBuilder) {
	if strings.TrimSpace(help) == "" {
		return
	}
	lines := strings.Split(strings.ReplaceAll(help, "\r\n", "\n"), "\n")
	for i, line := range lines {
		if !modelOptionRe.MatchString(line) {
			continue
		}
		// The option description may wrap onto following indented lines.
		chunk := line
		for j := i + 1; j < len(lines) && j <= i+4; j++ {
			t := strings.TrimSpace(lines[j])
			if t == "" || strings.HasPrefix(t, "-") {
				break
			}
			chunk += " " + t
		}
		var list string
		if m := supportedListRe.FindStringSubmatch(chunk); m != nil {
			list = m[1]
		} else if m := choicesRe.FindStringSubmatch(chunk); m != nil {
			list = m[1]
		} else if m := parenListRe.FindStringSubmatch(chunk); m != nil {
			list = m[1]
		}
		ids := splitModelList(list)
		if len(ids) == 0 {
			continue
		}
		for _, id := range ids {
			b.add(ModelInfo{ID: id, Source: "cli"})
		}
		b.source("cli")
		b.cat.Authoritative = true
		return
	}
}

func splitModelList(s string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '|' || r == ';' }) {
		t := strings.Trim(strings.TrimSpace(part), `"'`+"`")
		if t == "" || !modelTokenRe.MatchString(t) {
			continue
		}
		out = append(out, t)
	}
	return out
}

func isInteractiveShellCommand(cmd string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(cmd)))
	base = strings.TrimSuffix(base, ".exe")
	base = strings.TrimSuffix(base, ".cmd")
	switch base {
	case "cmd", "sh", "bash", "zsh", "fish", "pwsh", "powershell", "wsl":
		return true
	}
	return false
}

// runCLIHelp executes `<cli> <args>` with the adapter's environment and returns combined output.
func runCLIHelp(ctx context.Context, ad config.AdapterConfig, args ...string) (string, error) {
	inv, ok := ResolveInvocation(ad)
	if !ok {
		return "", fmt.Errorf("executable %q not found", ad.Command)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, inv.Executable, append(slices.Clone(inv.PrefixArgs), args...)...)
	cmd.Env = BuildEnv(os.Environ(), ad.Env, map[string]string{"NO_COLOR": "1", "FORCE_COLOR": "0", "CI": "1"})
	hideWindow(cmd)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return stripANSI(buf.String()), err
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

func stripANSI(s string) string {
	s = ansiRe.ReplaceAllString(s, "")
	var sb strings.Builder
	sc := bufio.NewScanner(strings.NewReader(s))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		sb.WriteString(strings.TrimRight(sc.Text(), " \t"))
		sb.WriteByte('\n')
	}
	return sb.String()
}

// ---------- OpenCode 2 CLI ----------

func discoverOpenCodeModels(ctx context.Context, ad config.AdapterConfig, b *catalogBuilder) {
	// 1. Inspect OpenCode config files for default model & custom providers
	var cfgPaths []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cfgPaths = append(cfgPaths,
			filepath.Join(home, ".config", "opencode", "opencode.json"),
			filepath.Join(home, ".config", "opencode", "opencode.jsonc"),
			filepath.Join(home, ".opencode", "opencode.json"),
		)
	}
	if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
		cfgPaths = append(cfgPaths,
			filepath.Join(appData, "opencode", "opencode.json"),
			filepath.Join(appData, "opencode", "opencode.jsonc"),
		)
	}
	for _, p := range cfgPaths {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var doc map[string]any
		if err := json.Unmarshal(stripJSONCComments(raw), &doc); err != nil {
			continue
		}
		if defModel, _ := doc["model"].(string); strings.TrimSpace(defModel) != "" {
			b.setDefault(defModel)
			b.add(ModelInfo{ID: defModel, Source: "config"})
			b.source("config")
		}
		if sm, _ := doc["small_model"].(string); strings.TrimSpace(sm) != "" {
			b.add(ModelInfo{ID: sm, Source: "config"})
		}
		if providers, ok := doc["provider"].(map[string]any); ok {
			for provName, rawProv := range providers {
				pm, ok := rawProv.(map[string]any)
				if !ok {
					continue
				}
				if modelsMap, ok := pm["models"].(map[string]any); ok {
					for mID, rawM := range modelsMap {
						fullID := mID
						if !strings.Contains(fullID, "/") && provName != "" {
							fullID = provName + "/" + mID
						}
						info := ModelInfo{ID: fullID, Source: "config"}
						if mm, ok := rawM.(map[string]any); ok {
							if n, _ := mm["name"].(string); n != "" {
								info.Name = n
							}
						}
						b.add(info)
						b.source("config")
					}
				}
			}
		}
	}

	// 2. Execute `opencode models` when CLI is available
	if _, ok := ResolveCommand(ad); !ok {
		return
	}
	out, err := runCLIHelp(ctx, ad, "models")
	if err != nil && strings.TrimSpace(out) == "" {
		b.fail("opencode models: %v", err)
		return
	}
	added := 0
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") || strings.ContainsAny(t, " \t") {
			continue
		}
		// OpenCode models output provider/model lines (e.g. anthropic/claude-sonnet-4)
		if strings.Contains(t, "/") && len(t) <= 120 {
			b.add(ModelInfo{ID: t, Source: "cli"})
			added++
		}
	}
	if added > 0 {
		b.source("cli")
		b.cat.Authoritative = true
	}
}

func stripJSONCComments(raw []byte) []byte {
	var out bytes.Buffer
	inStr := false
	esc := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if inStr {
			out.WriteByte(c)
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			out.WriteByte(c)
			continue
		}
		if c == '/' && i+1 < len(raw) && raw[i+1] == '/' {
			for i < len(raw) && raw[i] != '\n' {
				i++
			}
			if i < len(raw) {
				out.WriteByte('\n')
			}
			continue
		}
		if c == '/' && i+1 < len(raw) && raw[i+1] == '*' {
			i += 2
			for i+1 < len(raw) && !(raw[i] == '*' && raw[i+1] == '/') {
				i++
			}
			i++
			continue
		}
		out.WriteByte(c)
	}
	return out.Bytes()
}
