package nullcode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withImportRoots points the scanner at a fake home/config pair and restores
// the default afterwards.
func withImportRoots(t *testing.T, home, conf string) {
	t.Helper()
	old := importRoots
	importRoots = []string{home, conf}
	t.Cleanup(func() { importRoots = old })
}

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestScanAgentImportsCodex(t *testing.T) {
	home := writeTree(t, map[string]string{
		".codex/config.toml": `model = "gpt-5.1"

[model_providers.openai]
base_url = "https://api.openai.com/v1"
env_key = "CODEX_TEST_KEY"

[model_providers.relay]
base_url = "https://relay.example.dev/v1"
env_key = "RELAY_TEST_KEY"
`,
		".codex/auth.json": `{"OPENAI_API_KEY": "sk-test-auth-json-123456"}`,
	})
	withImportRoots(t, home, filepath.Join(home, ".config"))

	old1 := os.Getenv("CODEX_TEST_KEY")
	old2 := os.Getenv("RELAY_TEST_KEY")
	t.Setenv("CODEX_TEST_KEY", "sk-codex-openai-abcdef123")
	t.Setenv("RELAY_TEST_KEY", "sk-relay-ghijkl-987654")
	defer func() {
		if old1 != "" {
			os.Setenv("CODEX_TEST_KEY", old1)
		}
		if old2 != "" {
			os.Setenv("RELAY_TEST_KEY", old2)
		}
	}()

	cands := scanAgentImports()
	assertCandidate(t, cands, "codex", "https://api.openai.com/v1", "sk-codex-openai-abcdef123")
	assertCandidate(t, cands, "codex", "https://relay.example.dev/v1", "sk-relay-ghijkl-987654")
	assertCandidate(t, cands, "codex", "https://api.openai.com/v1", "sk-test-auth-json-123456")
}

func TestScanAgentImportsDotenvAndDefaults(t *testing.T) {
	home := writeTree(t, map[string]string{
		".env": "OPENAI_API_KEY=sk-env-openai-123456\nOPENAI_BASE_URL=http://proxy.local:9000/v1\n",
		".config/opencode/opencode.json": `{
  "$schema": "opencode.json",
  "provider": {
    "steelai": {
      "options": {
        "baseURL": "https://api.steelai.lol/v1",
        "apiKey": "sk-steelai-opencode-42"
      }
    }
  }
}`,
	})
	withImportRoots(t, home, filepath.Join(home, ".config"))

	cands := scanAgentImports()
	assertCandidate(t, cands, "env", "http://proxy.local:9000/v1", "sk-env-openai-123456")
	assertCandidate(t, cands, "opencode", "https://api.steelai.lol/v1", "sk-steelai-opencode-42")
}

func TestScanAgentImportsVendorDefaultBase(t *testing.T) {
	conf := filepath.Join(writeTree(t, map[string]string{
		".config/other/app.env": "IGNORED=1\n",
	}), ".config")
	home := writeTree(t, map[string]string{
		".env": "export OPENROUTER_API_KEY=\"sk-or-v1-router-default-1\"\n",
	})
	withImportRoots(t, home, conf)

	cands := scanAgentImports()
	assertCandidate(t, cands, "env", "https://openrouter.ai/api/v1", "sk-or-v1-router-default-1")
}

func TestParseAgentFileAiderYAML(t *testing.T) {
	yaml := `model: gpt-4o
openai-api-base: https://relay.corp.internal/v1
openai-api-key: sk-aider-yaml-999999
`
	cands := parseAgentFile("aider", "aider.conf.yml", yaml)
	assertCandidate(t, cands, "aider", "https://relay.corp.internal/v1", "sk-aider-yaml-999999")
}

func TestParseAgentFileCrushJSON(t *testing.T) {
	jsonData := `{
  "providers": {
    "grok": {
      "base_url": "https://api.x.ai/v1",
      "api_key": "sk-crush-grok-7777777"
    }
  }
}`
	cands := parseAgentFile("crush", "crush.json", jsonData)
	assertCandidate(t, cands, "crush", "https://api.x.ai/v1", "sk-crush-grok-7777777")
}

func TestAlreadyConnectedIgnoresV1Suffix(t *testing.T) {
	a := &App{providers: []providerAuth{{BaseURL: "https://api.x.ai/v1", APIKey: "k"}}}
	if !a.alreadyConnected(importCandidate{Source: "crush", BaseURL: "https://api.x.ai/v1/"}) {
		t.Fatal("same endpoint with trailing slash should match")
	}
	if a.alreadyConnected(importCandidate{Source: "x", BaseURL: "http://127.0.0.1:11434/v1"}) {
		t.Fatal("different endpoint should not match")
	}
}

func assertCandidate(t *testing.T, cands []importCandidate, src, base, key string) {
	t.Helper()
	for _, c := range cands {
		if c.Source == src && sameEndpointText(c.BaseURL, base) && c.APIKey == key {
			return
		}
	}
	t.Fatalf("candidate %s %s (key %s) not found in %+v", src, base, key, cands)
}

func findCandidate(t *testing.T, cands []importCandidate, src, base string) importCandidate {
	t.Helper()
	for _, c := range cands {
		if c.Source == src && sameEndpointText(c.BaseURL, base) {
			return c
		}
	}
	t.Fatalf("candidate %s %s not found in %+v", src, base, cands)
	return importCandidate{}
}

func sameEndpointText(a, b string) bool {
	return strings.TrimRight(a, "/") == strings.TrimRight(b, "/") || normBase(a) == normBase(b)
}

func TestPluralS(t *testing.T) {
	if pluralS(1) != "" || pluralS(2) != "s" {
		t.Fatal("pluralS wrong")
	}
}

func TestImportModelsOpencodeJSONPerProvider(t *testing.T) {
	jsonData := `{
  "$schema": "opencode.json",
  "provider": {
    "steelai": {
      "options": {
        "baseURL": "https://api.steelai.lol/v1",
        "apiKey": "sk-steelai-opencode-42"
      },
      "models": {"steel-4o": {"name": "Steel 4o"}, "steel-mini": {}}
    },
    "other": {
      "options": {
        "baseURL": "https://api.other.dev/v1",
        "apiKey": "sk-other-dev-123456"
      },
      "models": {"other-9": {}}
    }
  }
}`
	cands := parseAgentFile("opencode", "opencode.json", jsonData)
	c := findCandidate(t, cands, "opencode", "https://api.steelai.lol/v1")
	if len(c.Models) != 2 || c.Models[0] != "steel-4o" || c.Models[1] != "steel-mini" {
		t.Fatalf("steelai models = %+v, want steel-4o + steel-mini", c.Models)
	}
	o := findCandidate(t, cands, "opencode", "https://api.other.dev/v1")
	if len(o.Models) != 1 || o.Models[0] != "other-9" {
		t.Fatalf("other models = %+v, want other-9 only", o.Models)
	}
}

func TestImportModelsZedAvailableModels(t *testing.T) {
	jsonData := `{
  "language_models": {
    "openai": {
      "api_url": "https://api.openai.com/v1",
      "api_key": "sk-zed-openai-123456",
      "available_models": [
        {"name": "gpt-5.1", "max_tokens": 400000},
        {"name": "gpt-5.1-mini"}
      ]
    },
    "anthropic": {
      "api_key": "sk-zed-anthropic-12345",
      "available_models": [{"name": "claude-opus-4-5"}]
    }
  }
}`
	cands := parseAgentFile("zed", "settings.json", jsonData)
	c := findCandidate(t, cands, "zed", "https://api.openai.com/v1")
	if len(c.Models) != 2 || c.Models[0] != "gpt-5.1" || c.Models[1] != "gpt-5.1-mini" {
		t.Fatalf("openai models = %+v", c.Models)
	}
}

func TestImportModelsClaudeEnvModel(t *testing.T) {
	jsonData := `{
  "env": {
    "ANTHROPIC_AUTH_TOKEN": "sk-claude-settings-123",
    "ANTHROPIC_BASE_URL": "https://relay.corp.dev/v1",
    "ANTHROPIC_MODEL": "claude-sonnet-4-5"
  },
  "model": "opus"
}`
	cands := parseAgentFile("claude", "settings.json", jsonData)
	c := findCandidate(t, cands, "claude", "https://relay.corp.dev/v1")
	// The env-scope model attaches; the root-level "opus" alias does not —
	// a better-scoped group wins.
	if len(c.Models) != 1 || c.Models[0] != "claude-sonnet-4-5" {
		t.Fatalf("claude models = %+v, want claude-sonnet-4-5 only", c.Models)
	}
}

func TestImportModelsCodexTOML(t *testing.T) {
	toml := `model = "gpt-5.1"
model_reasoning_effort = "high"

[model_providers.openai]
base_url = "https://api.openai.com/v1"
env_key = "CODEX_MODEL_KEY"
`
	old := os.Getenv("CODEX_MODEL_KEY")
	t.Setenv("CODEX_MODEL_KEY", "sk-codex-models-abcdef123")
	defer func() {
		if old != "" {
			os.Setenv("CODEX_MODEL_KEY", old)
		}
	}()
	cands := parseAgentFile("codex", "config.toml", toml)
	c := findCandidate(t, cands, "codex", "https://api.openai.com/v1")
	// model = "gpt-5.1" imports; the reasoning-effort setting must not.
	if len(c.Models) != 1 || c.Models[0] != "gpt-5.1" {
		t.Fatalf("codex models = %+v, want gpt-5.1 only", c.Models)
	}
}

func TestImportModelsAiderYAML(t *testing.T) {
	yaml := `model: gpt-4o
weak-model: gpt-4o-mini
openai-api-base: https://relay.corp.internal/v1
openai-api-key: sk-aider-yaml-999999
`
	cands := parseAgentFile("aider", "aider.conf.yml", yaml)
	c := findCandidate(t, cands, "aider", "https://relay.corp.internal/v1")
	if len(c.Models) != 2 || c.Models[0] != "gpt-4o" || c.Models[1] != "gpt-4o-mini" {
		t.Fatalf("aider models = %+v", c.Models)
	}
}

func TestImportModelsDotenv(t *testing.T) {
	env := "ANTHROPIC_BASE_URL=https://relay.local:9000/v1\n" +
		"ANTHROPIC_AUTH_TOKEN=sk-env-anthropic-999\n" +
		"ANTHROPIC_MODEL=claude-sonnet-4-5\n"
	cands := parseAgentFile("env", ".env", env)
	c := findCandidate(t, cands, "env", "https://relay.local:9000/v1")
	if len(c.Models) != 1 || c.Models[0] != "claude-sonnet-4-5" {
		t.Fatalf("env models = %+v", c.Models)
	}
}

func TestApplyImportSeedsModels(t *testing.T) {
	a := &App{providers: []providerAuth{}, providerModels: map[string][]string{},
		events: make(chan Event, 16), quit: make(chan struct{})}
	a.applyImport([]importCandidate{{
		Source: "opencode", BaseURL: "https://x.test/v1", APIKey: "sk-x-12345678",
		Models: []string{"m2", "m1"},
	}})
	if len(a.providers) != 1 || a.providers[0].BaseURL != "https://x.test/v1" {
		t.Fatalf("providers = %+v", a.providers)
	}
	if got := a.providers[0].Models; len(got) != 2 || got[0] != "m2" {
		t.Fatalf("saved provider models = %+v", got)
	}
	got := a.providerModels["https://x.test/v1"]
	if len(got) != 2 || got[0] != "m2" || got[1] != "m1" {
		t.Fatalf("seeded /model list = %+v", got)
	}
	if !strings.Contains(a.blocks[len(a.blocks)-1].text, "2 models") {
		t.Fatalf("import notice = %q", a.blocks[len(a.blocks)-1].text)
	}
}
