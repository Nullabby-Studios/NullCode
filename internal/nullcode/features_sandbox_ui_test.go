package nullcode

import (
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
)

// TestImportCommandNothingFound: /import with no reachable agent configs
// posts a notice instead of opening the modal.
func TestImportCommandNothingFound(t *testing.T) {
	home := writeTree(t, map[string]string{})
	withImportRoots(t, home, filepath.Join(home, ".config"))
	a := &App{cfg: Config{Root: home}, model: "m", showReasoning: true}
	a.command("/import")
	if a.importM != nil {
		t.Fatal("no candidates should not open the import modal")
	}
	if len(a.blocks) == 0 || !strings.Contains(a.blocks[len(a.blocks)-1].text, "nothing new found") {
		t.Fatalf("expected a nothing-found notice, got %+v", a.blocks)
	}
}

// TestImportVerificationFlow: /import opens the modal with unchecked
// nothing-imported-by-default semantics reversed (all checked), enter
// toggles, tab imports only the checked ones.
func TestImportVerificationFlow(t *testing.T) {
	home := writeTree(t, map[string]string{
		".config/opencode/opencode.json": `{"provider":{"agentx":{"options":{"baseURL":"https://agentx.example.io/v1","apiKey":"sk-agentx-flow-12345"}}}}`,
	})
	withImportRoots(t, home, filepath.Join(home, ".config"))
	a := &App{cfg: Config{Root: home}, model: "m", showReasoning: true,
		providerModels: map[string][]string{}}

	a.command("/import")
	if a.importM == nil {
		t.Fatal("/import should open the verification modal")
	}
	if len(a.importM.items) != 1 || a.importM.items[0].BaseURL != "https://agentx.example.io/v1" {
		t.Fatalf("unexpected candidates: %+v", a.importM.items)
	}
	if got := a.importM.items[0].APIKey; got != "sk-agentx-flow-12345" {
		t.Fatalf("candidate key = %q, want the opencode apiKey", got)
	}
	// Starts checked, enter unchecks.
	if !a.importM.checked[0] {
		t.Fatal("candidates should start checked")
	}
	a.handleKey(key{typ: "enter"})
	if a.importM.checked[0] {
		t.Fatal("enter should toggle the selection off")
	}
	// Tab with nothing checked imports nothing.
	a.handleKey(key{typ: "tab"})
	if a.importM != nil {
		t.Fatal("tab should close the modal")
	}
	if len(a.providers) != 0 {
		t.Fatalf("unchecked candidates must not be imported, got %+v", a.providers)
	}

	// Re-open, keep checked, tab imports.
	a.command("/import")
	a.handleKey(key{typ: "tab"})
	if a.importM != nil {
		t.Fatal("tab should close the modal")
	}
	if len(a.providers) != 1 || a.providers[0].BaseURL != "https://agentx.example.io/v1" {
		t.Fatalf("expected the candidate imported, got %+v", a.providers)
	}
	last := a.blocks[len(a.blocks)-1]
	if last.label != "login" || !strings.Contains(last.text, "imported 1 provider from opencode") {
		t.Fatalf("unexpected import notice: %q", last.text)
	}
	// Already-connected endpoints are filtered on the next run.
	a.command("/import")
	if a.importM != nil {
		t.Fatal("connected endpoints should be filtered out")
	}
	if !strings.Contains(a.blocks[len(a.blocks)-1].text, "already connected") {
		t.Fatalf("expected already-connected notice: %+v", a.blocks[len(a.blocks)-1])
	}
}

// TestImportEscCancels: esc closes the modal and imports nothing.
func TestImportEscCancels(t *testing.T) {
	home := writeTree(t, map[string]string{
		".env": "OPENAI_API_KEY=sk-esc-cancel-1234567\n",
	})
	withImportRoots(t, home, filepath.Join(home, ".config"))
	a := &App{cfg: Config{Root: home}, model: "m", showReasoning: true,
		providerModels: map[string][]string{}}
	a.command("/import")
	if a.importM == nil {
		t.Fatal("/import should open the modal")
	}
	a.handleKey(key{typ: "esc"})
	if a.importM != nil || len(a.providers) != 0 {
		t.Fatalf("esc must cancel without importing: %+v", a.providers)
	}
}

// TestSandboxCommandArgs: /sandbox off clears; /sandbox user@host activates
// with a dial check posted async; garbage target errors.
func TestSandboxCommandArgs(t *testing.T) {
	a := &App{cfg: Config{Root: "/tmp"}, model: "m", showReasoning: true,
		providerModels: map[string][]string{}}

	// Garbage target errors cleanly.
	a.command("/sandbox")
	if a.sandboxM == nil {
		t.Fatal("bare /sandbox should open the guided dialog")
	}
	a.sandboxM = nil
	a.command("/sandbox :bad-port-here")
	last := a.blocks[len(a.blocks)-1]
	if last.kind != bError {
		t.Fatalf("expected an error block, got %+v", last)
	}

	// off with nothing active is a no-op notice.
	a.command("/sandbox off")
	last = a.blocks[len(a.blocks)-1]
	if !strings.Contains(last.text, "sandbox off") {
		t.Fatalf("expected sandbox-off notice, got %+v", last)
	}
}

// TestSandboxDialogWalkthrough: the guided dialog collects all five fields
// and enter on the last step dials.
func TestSandboxDialogWalkthrough(t *testing.T) {
	a := &App{cfg: Config{Root: "/tmp"}, model: "m", showReasoning: true,
		providerModels: map[string][]string{},
		events:         make(chan Event, 8), // normally wired in run()
		quit:           make(chan struct{}),
	}
	a.command("/sandbox")
	if a.sandboxM == nil {
		t.Fatal("dialog should open")
	}
	// Avoid DNS: a local closed port exercises the dial path deterministically.
	port := closedLocalPort(t)
	typeRune := func(rs []rune) {
		for _, r := range rs {
			a.handleKey(key{typ: "rune", r: r})
		}
	}
	typeRune([]rune("ops@127.0.0.1:" + port))
	a.handleKey(key{typ: "enter"})
	// Step 1 (port) is skipped when the connection already carries one: fill
	// it anyway to exercise the field, then tab through the rest empty.
	a.handleKey(key{typ: "enter"})
	a.handleKey(key{typ: "enter"})
	a.handleKey(key{typ: "enter"})
	a.handleKey(key{typ: "enter"})
	// The final enter triggers an async dial; the modal must be gone.
	if a.sandboxM != nil {
		t.Fatal("final enter should close the dialog")
	}
	e := <-a.events
	if e.Kind != "sandbox_check" {
		t.Fatalf("expected a sandbox_check event, got %q", e.Kind)
	}
	if e.Text == "" {
		t.Fatal("unreachable host should surface a connect error")
	}
}

// closedLocalPort returns the port of a freshly closed listener.
func closedLocalPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no spare port: %v", err)
	}
	port := fmt.Sprintf("%d", l.Addr().(*net.TCPAddr).Port)
	if err := l.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	return port
}

// TestDisconnectSandbox: off tears down the connection and clears the
// agent's sandbox.
func TestDisconnectSandbox(t *testing.T) {
	a := &App{cfg: Config{Root: "/tmp"}, model: "m", showReasoning: true,
		providerModels: map[string][]string{}}
	a.sandbox = NewSandbox(SandboxSpec{User: "u", Host: "h"})
	a.agent = NewAgent(a.cfg, nil)
	a.agent.SetSandbox(a.sandbox)
	if a.agent.sandboxActive() == nil {
		t.Fatal("precondition: agent sandbox set")
	}
	a.disconnectSandbox()
	if a.sandbox != nil || a.agent.sandboxActive() != nil {
		t.Fatal("disconnect should clear both the app and the agent sandbox")
	}
	if !strings.Contains(a.blocks[len(a.blocks)-1].text, "exec runs locally") {
		t.Fatalf("unexpected notice: %+v", a.blocks[len(a.blocks)-1])
	}
}
