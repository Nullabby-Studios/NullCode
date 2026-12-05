// Package nullcode — agent config import: discover provider configs left by
// other coding agents (Claude Code, Codex, Gemini CLI, Qwen Code, Aider,
// Goose, Crush, OpenCode, Zed …) and offer them for import into NullCode's
// provider list — the OpenAI-compatible endpoint, its bearer token, and the
// model ids the harness had configured. Parsing stays deliberately small:
// only string values are read, no structure is assumed, and nothing is
// imported without the user seeing and confirming the list.
package nullcode

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// importCandidate is one discovered provider: where it came from, the
// OpenAI-compatible base URL, its bearer token (may be empty — local
// backends such as Ollama need none), and the model ids the harness had
// configured for it (may be empty).
type importCandidate struct {
	Source  string // agent label, e.g. "codex"
	BaseURL string
	APIKey  string
	Models  []string
}

// maxImportModels caps the model ids carried by one candidate so a huge
// config can't flood the import dialog.
const maxImportModels = 64

// agentFile is one candidate config file: an agent label and its path.
type agentFile struct {
	agent string
	path  string
}

// importRoots, when set, overrides the scanned roots (tests): [0] is treated
// as the user home, [1] as the user config dir.
var importRoots []string

func importHome() string {
	if len(importRoots) > 0 && importRoots[0] != "" {
		return importRoots[0]
	}
	home, _ := os.UserHomeDir()
	return home
}

func importConfigDir() string {
	if len(importRoots) > 1 && importRoots[1] != "" {
		return importRoots[1]
	}
	dir, _ := os.UserConfigDir()
	return dir
}

// agentConfigFiles enumerates the known coding-agent config locations that
// commonly carry an OpenAI-compatible endpoint. Files that don't exist are
// skipped later at read time.
func agentConfigFiles() []agentFile {
	home, conf := importHome(), importConfigDir()
	if home == "" {
		return nil
	}
	files := []agentFile{
		{"claude", filepath.Join(home, ".claude", "settings.json")},
		{"claude", filepath.Join(home, ".claude.json")},
		{"codex", filepath.Join(home, ".codex", "config.toml")},
		{"codex", filepath.Join(home, ".codex", "auth.json")},
		{"gemini", filepath.Join(home, ".gemini", ".env")},
		{"qwen", filepath.Join(home, ".qwen", ".env")},
		{"aider", filepath.Join(home, ".aider.conf.yml")},
		{"env", filepath.Join(home, ".env")},
	}
	fallback := filepath.Join(home, ".config")
	if conf != "" && conf != home {
		files = append(files,
			agentFile{"crush", filepath.Join(conf, "crush", "crush.json")},
			agentFile{"goose", filepath.Join(conf, "goose", "config.yaml")},
			agentFile{"opencode", filepath.Join(conf, "opencode", "opencode.json")},
			agentFile{"zed", filepath.Join(conf, "zed", "settings.json")},
		)
	}
	if fallback != conf {
		files = append(files,
			agentFile{"crush", filepath.Join(fallback, "crush", "crush.json")},
			agentFile{"goose", filepath.Join(fallback, "goose", "config.yaml")},
			agentFile{"opencode", filepath.Join(fallback, "opencode", "opencode.json")},
			agentFile{"zed", filepath.Join(fallback, "zed", "settings.json")},
		)
	}
	return files
}

// scanAgentImports reads every reachable agent config file and extracts
// OpenAI-compatible provider candidates, deduplicated.
func scanAgentImports() []importCandidate {
	var out []importCandidate
	seen := map[string]bool{}
	for _, f := range agentConfigFiles() {
		b, err := os.ReadFile(f.path)
		if err != nil {
			continue
		}
		for _, c := range parseAgentFile(f.agent, f.path, string(b)) {
			k := c.Source + "|" + c.BaseURL + "|" + c.APIKey
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, c)
		}
	}
	return out
}

// parseAgentFile dispatches one config file to the right parser, keyed by
// file name first and content shape second.
func parseAgentFile(agent, name, data string) []importCandidate {
	base := strings.ToLower(filepath.Base(name))
	var pairs []pair
	switch {
	case strings.HasSuffix(base, ".toml"):
		pairs = parseTOMLPairs(data)
	case strings.HasSuffix(base, ".json"):
		var v any
		if json.Unmarshal([]byte(data), &v) != nil {
			return nil
		}
		pairs = jsonPairs(v)
	case strings.HasSuffix(base, ".yaml") || strings.HasSuffix(base, ".yml"):
		pairs = parseYAMLPairs(data)
	default:
		// .env / extensionless: KEY=VALUE lines (dotenv, shell exports).
		pairs = parseENVPairs(data)
	}
	return pairsToCandidates(agent, pairs)
}

// pair is one raw discovery: a member/variable name plus its endpoint URL
// and/or bearer token and the model ids found near it. Name drives
// default-endpoint resolution; Path pins where a structured pair came from
// so model groups attach to the pair they belong to.
type pair struct {
	Name   string
	URL    string
	Key    string
	Models []string
	Path   string // TOML section or JSON object path
}

// normName normalizes a member name for comparison (hyphens and dots become
// underscores, case folded to upper).
func normName(k string) string {
	return strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(strings.TrimSpace(k)))
}

// LooksLike helpers ---------------------------------------------------------

// isURLName reports whether a member name with an http(s) value names an
// endpoint (base_url, api_base, endpoint, ollama host …).
func isURLName(lk, v string) bool {
	if !strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") {
		return false
	}
	switch {
	case strings.Contains(lk, "url"), strings.Contains(lk, "base"),
		strings.Contains(lk, "endpoint"), lk == "ollama_host":
		return true
	}
	return false
}

// isSecretName reports whether a member name looks like it carries an API
// key or bearer token. The _key/_token suffix catch-alls keep scanning
// generous (ANTHROPIC_KEY, RELAY_TOKEN …); anything misdetected is caught
// by user verification.
func isSecretName(name string) bool {
	lk := strings.ToLower(normName(name))
	switch {
	case strings.Contains(lk, "api_key"), strings.Contains(lk, "apikey"),
		strings.HasSuffix(lk, "_key"), strings.HasSuffix(lk, "_token"),
		strings.HasSuffix(lk, "_secret"), lk == "secret", lk == "key",
		lk == "auth_token", lk == "openai_key":
		return true
	}
	return false
}

// looksSecret reports whether a name/value pair looks like an API key.
func looksSecret(name, value string) bool {
	return len(value) >= 8 && isSecretName(name)
}

// isSecretMember is the JSON variant: a string member holding a secret.
func isSecretMember(lk, s string) bool {
	return len(s) >= 8 && !isURLName(lk, s) && isSecretName(lk)
}

// Model ids -----------------------------------------------------------------

// notModelVals are values that appear under model-ish names but are settings
// (reasoning effort, verbosity …), not model ids.
var notModelVals = map[string]bool{"high": true, "low": true, "medium": true,
	"minimal": true, "auto": true, "none": true, "detailed": true,
	"concise": true, "verbose": true, "on": true, "off": true,
	"true": true, "false": true}

// looksModelIDVal reports whether a string plausibly names a model: short,
// no spaces or quotes, not a URL, not a path. Generous by design — the
// user confirms everything in the import dialog.
func looksModelIDVal(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 80 || strings.ContainsAny(s, " \t\r\n\"'") ||
		notModelVals[strings.ToLower(s)] || strings.Contains(s, "://") ||
		strings.HasPrefix(s, "/") || strings.HasPrefix(s, "./") ||
		strings.HasPrefix(s, "~/") {
		return false
	}
	return true
}

// looksModelID reports whether a member name/value pair names a model: the
// name mentions "model" (model, weak_model, GOOSE_MODEL) and the value looks
// like a model id.
func looksModelID(lk, v string) bool {
	return strings.Contains(lk, "model") && looksModelIDVal(v)
}

// mergeIDs unions model id lists, deduplicated and sorted (JSON maps iterate
// randomly), capped at maxImportModels.
func mergeIDs(lists ...[]string) []string {
	seen := map[string]bool{}
	for _, l := range lists {
		for _, m := range l {
			if m = strings.TrimSpace(m); m != "" {
				seen[m] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for m := range seen {
		out = append(out, m)
	}
	sort.Strings(out)
	if len(out) > maxImportModels {
		out = out[:maxImportModels]
	}
	return out
}

// modelishMember reports whether a JSON member plausibly holds models: its
// key mentions "model" (model, weak_model, available_models) and, for maps,
// the key is exactly "models" — provider maps such as zed's language_models
// are keyed by provider id, not model id.
func modelishMember(lk string, v any) bool {
	if !strings.Contains(lk, "model") {
		return false
	}
	if _, ok := v.(map[string]any); ok {
		return lk == "models"
	}
	return true
}

// jsonModelIDs extracts model ids from one JSON member value: a string (the
// id), a map keyed by model id (opencode, crush), or an array of ids or of
// {id,name} objects (crush, zed). nil when the member holds no model ids.
func jsonModelIDs(v any) []string {
	switch t := v.(type) {
	case string:
		if looksModelIDVal(t) {
			return []string{t}
		}
	case []any:
		var out []string
		for _, mv := range t {
			if s, ok := mv.(string); ok {
				if looksModelIDVal(s) {
					out = append(out, s)
				}
				continue
			}
			if m, ok := mv.(map[string]any); ok {
				if s := idNameMember(m); s != "" {
					out = append(out, s)
				}
			}
		}
		return out
	case map[string]any:
		var out []string
		for k := range t {
			if looksModelIDVal(k) {
				out = append(out, k)
			}
		}
		return out
	}
	return nil
}

// idNameMember returns a model id from an object carrying "id" or "name".
func idNameMember(m map[string]any) string {
	for _, k := range []string{"id", "model_id", "modelId", "name"} {
		if s, ok := m[k].(string); ok && looksModelIDVal(s) {
			return s
		}
	}
	return ""
}

// commonPrefix counts the path segments two path strings share. Paths are
// object keys joined with \x00, each segment \x00-terminated.
func commonPrefix(a, b string) int {
	n := 0
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return n
		}
		if a[i] == 0 {
			n++
		}
	}
	return n
}

// attachModels unions the model groups nearest a pair: those whose path
// shares the pair's longest path prefix, so a multi-provider config keeps
// its models with the right provider. Root-level groups (shared prefix 0)
// only apply when the document yielded a single pair — then the config is
// unambiguous.
func attachModels(path string, pairs int, paths []string, groups [][]string) []string {
	best := -1
	for _, gp := range paths {
		if n := commonPrefix(path, gp); n > best {
			best = n
		}
	}
	if best <= 0 && pairs > 1 {
		return nil
	}
	var lists [][]string
	for i, gp := range paths {
		if commonPrefix(path, gp) == best {
			lists = append(lists, groups[i])
		}
	}
	return mergeIDs(lists...)
}

// Parsers -------------------------------------------------------------------

// parseENVPairs reads KEY=VALUE lines (dotenv, shell exports).
func parseENVPairs(data string) []pair {
	env := map[string]string{}
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "export ")
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
			continue
		}
		k, v, _ := strings.Cut(line, "=")
		v = strings.TrimSpace(v)
		// Trailing comments on unquoted values.
		if !strings.HasPrefix(v, "\"") && !strings.HasPrefix(v, "'") {
			if i := strings.Index(v, " #"); i >= 0 {
				v = strings.TrimSpace(v[:i])
			}
		}
		env[strings.TrimSpace(k)] = strings.Trim(v, `"'`)
	}
	return envPairs(env)
}

// envPairs converts an environment map into provider pairs, resolving
// companion *_BASE_URL variables and well-known default endpoints. *_MODEL
// variables attach to every pair as the document's model ids.
func envPairs(env map[string]string) []pair {
	names := make([]string, 0, len(env))
	for k := range env {
		names = append(names, k)
	}
	sort.Strings(names)
	var out []pair
	var models []string
	for _, k := range names {
		if looksModelID(strings.ToLower(k), env[k]) {
			models = append(models, env[k])
		}
	}
	for _, k := range names {
		v := env[k]
		if !looksSecret(normName(k), v) {
			continue
		}
		// Companion variables first: OPENAI_API_KEY -> OPENAI_BASE_URL /
		// OPENAI_API_BASE, then a stem-shared base (ANTHROPIC_AUTH_TOKEN ->
		// ANTHROPIC_BASE_URL), then vendor defaults.
		stem := strings.TrimSuffix(normName(k), "_API_KEY")
		if stem == normName(k) {
			stem = strings.TrimSuffix(normName(k), "_AUTH_TOKEN")
		}
		if stem == normName(k) {
			stem = strings.TrimSuffix(normName(k), "_TOKEN")
		}
		companions := []string{
			normName(k) + "_BASE_URL", normName(k) + "_API_BASE",
			stem + "_BASE_URL", stem + "_API_BASE", stem + "_URL",
		}
		url := ""
		for _, c := range companions {
			if v := env[c]; v != "" {
				url = normalizeEndpoint(v)
				break
			}
		}
		out = append(out, pair{Name: normName(k), URL: url, Key: v, Models: models})
	}
	return out
}

// wellKnownBase maps well-known key variable names to the vendor's
// OpenAI-compatible endpoint.
func wellKnownBase(name string) string {
	switch name {
	case "OPENAI_API_KEY", "OPENAI_KEY", "OPENAI_TOKEN":
		return "https://api.openai.com/v1"
	case "OPENROUTER_API_KEY":
		return "https://openrouter.ai/api/v1"
	case "GROQ_API_KEY":
		return "https://api.groq.com/openai/v1"
	case "DEEPSEEK_API_KEY":
		return "https://api.deepseek.com/v1"
	case "MISTRAL_API_KEY":
		return "https://api.mistral.ai/v1"
	case "TOGETHER_API_KEY":
		return "https://api.together.xyz/v1"
	case "FIREWORKS_API_KEY":
		return "https://api.fireworks.ai/inference/v1"
	case "XAI_API_KEY", "GROK_API_KEY":
		return "https://api.x.ai/v1"
	case "GOOGLE_API_KEY", "GEMINI_API_KEY", "GOOGLE_GENERATIVE_AI_API_KEY":
		return "https://generativelanguage.googleapis.com/v1beta/openai"
	case "MOONSHOT_API_KEY", "KIMI_API_KEY":
		return "https://api.moonshot.cn/v1"
	case "ZHIPU_API_KEY", "GLM_API_KEY", "ZHIPUAI_API_KEY":
		return "https://open.bigmodel.cn/api/paas/v4"
	case "PERPLEXITY_API_KEY":
		return "https://api.perplexity.ai"
	case "LMSTUDIO_API_KEY", "LM_STUDIO_API_KEY":
		return "http://127.0.0.1:1234/v1"
	}
	return ""
}

// normalizeEndpoint turns a base URL or host into an OpenAI-compatible
// endpoint (appends /v1 where the pattern calls for it, rewrites Ollama).
func normalizeEndpoint(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	// Ollama's native host and bare LM Studio ports → /v1 endpoints.
	if strings.Contains(raw, "11434") && !strings.Contains(raw, "/v1") {
		return strings.TrimRight(raw, "/") + "/v1"
	}
	if strings.HasSuffix(raw, ":1234") {
		return strings.TrimRight(raw, "/") + "/v1"
	}
	return strings.TrimRight(raw, "/")
}

// parseTOMLPairs reads flat TOML string assignments, remembering the current
// [section] so duplicate keys across sections stay distinguishable and model
// ids (model = "gpt-5.1") attach to the section they were declared in.
func parseTOMLPairs(data string) []pair {
	var out []pair
	lastURL := ""
	section := ""
	secModels := map[string][]string{}
	for _, line := range strings.Split(data, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			section = strings.Trim(t, "[]")
			continue
		}
		k, v, ok := strings.Cut(t, "=")
		if !ok {
			continue
		}
		val := strings.TrimSpace(v)
		if strings.HasPrefix(val, `"""`) || strings.HasPrefix(val, `'''`) {
			continue
		}
		if i := strings.Index(val, " #"); i >= 0 && !strings.HasPrefix(val, "\"") {
			val = strings.TrimSpace(val[:i])
		}
		val = strings.Trim(val, `"'`)
		name := normName(k)
		lk := strings.ToLower(strings.TrimSpace(k))
		switch {
		case lk == "env_key" && val != "":
			// Codex style: env_key names an environment variable.
			if pv := os.Getenv(val); looksSecret(normName(val), pv) {
				out = append(out, pair{Name: normName(val), URL: lastURL, Key: pv, Path: section})
			} else if base := wellKnownBase(normName(val)); base != "" {
				out = append(out, pair{Name: normName(val), URL: base, Key: pv, Path: section})
			}
		case looksModelID(lk, val):
			secModels[section] = append(secModels[section], val)
		case isURLName(lk, val):
			lastURL = normalizeEndpoint(val)
			out = append(out, pair{Name: name, URL: lastURL, Path: section})
		case looksSecret(name, val):
			out = append(out, pair{Name: name, URL: lastURL, Key: val, Path: section})
		}
	}
	for i := range out {
		out[i].Models = mergeIDs(secModels[""], secModels[out[i].Path])
	}
	return out
}

// parseYAMLPairs reads flat "key: value" mappings (aider, goose), keeping
// declaration order so keys attach to the base URL declared near them.
// model/weak-model style keys attach to every pair as the document's models.
func parseYAMLPairs(data string) []pair {
	var out []pair
	var models []string
	lastURL := ""
	for _, line := range strings.Split(data, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") || !strings.Contains(t, ":") {
			continue
		}
		k, v, ok := strings.Cut(t, ":")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		name := normName(k)
		lk := strings.ToLower(strings.TrimSpace(k))
		switch {
		case looksModelID(lk, v):
			models = append(models, v)
		case isURLName(lk, v):
			lastURL = normalizeEndpoint(v)
			out = append(out, pair{Name: name, URL: lastURL})
		case looksSecret(name, v):
			url := lastURL
			if url == "" {
				url = wellKnownBase(name)
			}
			out = append(out, pair{Name: name, URL: url, Key: v})
		}
	}
	for i := range out {
		out[i].Models = models
	}
	return out
}

// jsonPairs walks a decoded JSON document and collects provider pairs —
// any object holding a URL-ish member, a key-ish member, or both — plus
// the model ids the document declares. Each model group remembers its
// object path so attachModels can give the models to the pair they belong
// to (crush and opencode nest models beside the provider's options).
func jsonPairs(v any) []pair {
	var pairs []pair
	var paths []string
	var groups [][]string
	var walk func(v any, path string)
	walk = func(v any, path string) {
		switch t := v.(type) {
		case map[string]any:
			var url, key, urlName, keyName string
			for k, mv := range t {
				s, ok := mv.(string)
				if !ok {
					continue
				}
				lk := strings.ToLower(strings.TrimSpace(k))
				if url == "" && isURLName(lk, s) {
					url = normalizeEndpoint(s)
					urlName = normName(k)
				}
				if key == "" && isSecretMember(lk, s) {
					key = s
					keyName = normName(k)
				}
			}
			if url != "" || key != "" {
				name := keyName
				if name == "" {
					name = urlName
				}
				pairs = append(pairs, pair{Name: name, URL: url, Key: key, Path: path})
			}
			for k, mv := range t {
				lk := strings.ToLower(strings.TrimSpace(k))
				if modelishMember(lk, mv) {
					if ids := jsonModelIDs(mv); len(ids) > 0 {
						paths = append(paths, path)
						groups = append(groups, ids)
					}
				}
				walk(mv, path+k+"\x00")
			}
		case []any:
			for _, mv := range t {
				walk(mv, path)
			}
		}
	}
	walk(v, "")
	for i := range pairs {
		pairs[i].Models = attachModels(pairs[i].Path, len(pairs), paths, groups)
	}
	return pairs
}

// pairsToCandidates shapes raw pairs for one agent: resolving keys without a
// URL via their variable name, dropping the unresolved, deduplicating.
func pairsToCandidates(agent string, pairs []pair) []importCandidate {
	var out []importCandidate
	seen := map[string]bool{}
	for _, p := range pairs {
		if p.Key != "" && p.URL == "" {
			p.URL = wellKnownBase(p.Name)
		}
		if p.URL == "" && p.Key == "" {
			continue
		}
		k := p.URL + "|" + p.Key
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, importCandidate{Source: agent, BaseURL: p.URL, APIKey: p.Key, Models: p.Models})
	}
	return out
}

// alreadyConnected reports whether any saved provider points at the same
// endpoint as the candidate.
func (a *App) alreadyConnected(c importCandidate) bool {
	for _, p := range a.providers {
		if normBase(p.BaseURL) == normBase(c.BaseURL) {
			return true
		}
	}
	return false
}

// normBase cleans a base URL for comparisons (drops /v1 and trailing slashes).
func normBase(b string) string {
	u, err := url.Parse(b)
	if err != nil {
		return strings.TrimRight(b, "/")
	}
	s := strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/")
	return strings.TrimSuffix(s, "/v1")
}
