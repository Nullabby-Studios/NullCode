package nullcode

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestAgentSalvagesAbruptStreamEnd: the provider closes the SSE body
// mid-stream ("unexpected EOF" client-side) after a complete done. The
// agent must keep the partial response (history + actions) and say so,
// instead of erroring out and discarding the turn.
func TestAgentSalvagesAbruptStreamEnd(t *testing.T) {
	sse := "data: {\"choices\":[{\"delta\":{\"content\":\"Working.\\ndone\\n\"},\"finish_reason\":\"stop\"}]}\n\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Error("hijack unsupported")
			return
		}
		conn, buf, err := hj.Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		fmt.Fprintf(buf, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n")
		fmt.Fprintf(buf, "%x\r\n%s\r\n", len(sse), sse)
		_ = buf.Flush()
		_ = conn.Close()
	}))
	defer srv.Close()

	var mu sync.Mutex
	var notices []string
	a := NewAgent(Config{BaseURL: srv.URL, Model: "tiny-model", Root: t.TempDir(), MaxTokens: 128}, func(e Event) {
		if e.Kind == "notice" || e.Kind == "error" {
			mu.Lock()
			notices = append(notices, e.Kind+": "+e.Text)
			mu.Unlock()
		}
	})
	a.Run(context.Background(), "do it")

	// The turn's assistant history survived the abrupt close.
	found := false
	for _, m := range a.Snapshot() {
		if strings.Contains(m.Content, "Working.") {
			found = true
		}
	}
	if !found {
		t.Fatalf("salvaged assistant history missing: %+v", a.Snapshot())
	}
	joined := strings.Join(notices, "\n")
	if !strings.Contains(joined, "salvaged partial response") {
		t.Fatalf("expected a salvage notice, got:\n%s", joined)
	}
	if strings.Contains(joined, "error:") {
		t.Fatalf("salvage must not surface as an error:\n%s", joined)
	}
}

// TestParseCtxTokens pins the /context size grammar and the 1M cap.
func TestParseCtxTokens(t *testing.T) {
	ok := map[string]int{
		"auto": 0, "": 0,
		"1024": 1024, "8192": 8192, "200000": 200000, "1,000,000": 1000000,
		"8k": 8000, "200k": 200000, "512K": 512000,
		"1m": 1000000, "1.5m": 0, // 1.5m exceeds the cap; checked below
	}
	for in, want := range ok {
		if in == "1.5m" {
			continue
		}
		got, err := parseCtxTokens(in)
		if err != nil || got != want {
			t.Fatalf("parseCtxTokens(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"512", "0", "-5", "2m", "1.5m", "1000001", "banana", "12x"} {
		if _, err := parseCtxTokens(bad); err == nil {
			t.Fatalf("parseCtxTokens(%q) should fail", bad)
		}
	}
}

// TestContextModalCustomBar walks the /context dialog: presets up to 1m and
// the custom size bar.
func TestContextModalCustomBar(t *testing.T) {
	a := &App{width: 80, height: 24, model: "m", showReasoning: true, quiet: true,
		authFile: filepath.Join(t.TempDir(), "config.json")}

	a.command("/context")
	if a.ctxM == nil {
		t.Fatal("/context should open the dialog")
	}
	if !strings.Contains(a.frame(), "Context window") {
		t.Fatal("context modal not rendered")
	}
	// Down to the 1m preset (index 8) and select it.
	for i := 0; i < 8; i++ {
		a.handleKey(key{typ: "down"})
	}
	if got := ctxPresets[a.ctxM.sel].label; got != "1m" {
		t.Fatalf("sel = %q, want 1m", got)
	}
	a.handleKey(key{typ: "enter"})
	if a.ctxM != nil || a.cfg.ContextTokens != 1000000 {
		t.Fatalf("1m preset not applied: %+v ctx=%d", a.ctxM, a.cfg.ContextTokens)
	}

	// Reopen: selection starts on the current size. Press c for the custom
	// bar and type a size.
	a.command("/context")
	if got := ctxPresets[a.ctxM.sel].val; got != 1000000 {
		t.Fatalf("reopen sel val = %d, want current 1000000", got)
	}
	a.handleKey(key{typ: "rune", r: 'c'})
	if !a.ctxM.custom {
		t.Fatal("c should open the custom bar")
	}
	if !strings.Contains(a.frame(), "Custom tokens") {
		t.Fatal("custom bar not rendered")
	}
	for _, r := range "200k" {
		a.handleKey(key{typ: "rune", r: r})
	}
	a.handleKey(key{typ: "enter"})
	if a.ctxM != nil || a.cfg.ContextTokens != 200000 {
		t.Fatalf("custom 200k not applied: ctx=%d modal=%+v", a.cfg.ContextTokens, a.ctxM)
	}

	// Over-cap sizes are rejected both in the bar and as a command arg.
	a.command("/context 2m")
	if a.cfg.ContextTokens != 200000 {
		t.Fatalf("2m should be rejected, ctx=%d", a.cfg.ContextTokens)
	}
	a.command("/context")
	a.handleKey(key{typ: "down"}) // move off current
	for i := 0; i < 9; i++ {      // land on custom row
		a.handleKey(key{typ: "down"})
	}
	a.handleKey(key{typ: "enter"}) // open custom bar
	for _, r := range "2000000" {
		a.handleKey(key{typ: "rune", r: r})
	}
	a.handleKey(key{typ: "enter"})
	if a.ctxM == nil || a.ctxM.status == "" {
		t.Fatal("over-cap custom size should stay in the bar with an error note")
	}
	a.handleKey(key{typ: "esc"}) // back to list
	if a.ctxM == nil || a.ctxM.custom {
		t.Fatal("esc in the bar should return to the list")
	}
	a.handleKey(key{typ: "esc"})
	if a.ctxM != nil {
		t.Fatal("esc in the list should close the dialog")
	}
	if a.cfg.ContextTokens != 200000 {
		t.Fatalf("rejected sizes must not change ctx, got %d", a.cfg.ContextTokens)
	}
}

// TestOSC52Copy round-trips the clipboard payload.
func TestOSC52Copy(t *testing.T) {
	seq := osc52Copy("héllo clipboard")
	const prefix = "\x1b]52;c;"
	if !strings.HasPrefix(seq, prefix) || !strings.HasSuffix(seq, "\a") {
		t.Fatalf("bad OSC52 framing: %q", seq)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(strings.TrimPrefix(seq, prefix), "\a"))
	if err != nil || string(raw) != "héllo clipboard" {
		t.Fatalf("payload = %q, %v", raw, err)
	}
}

// TestCopyLastAndMouse: Ctrl+Y path picks the last assistant message; the
// mouse toggle flips terminal reporting state.
func TestCopyLastAndMouse(t *testing.T) {
	a := &App{width: 80, height: 24, model: "m", showReasoning: true, quiet: true}
	a.appendBlock(bUser, "you", "question", "", false)
	a.appendBlock(bAssistant, "nullcode", "the answer", "", false)
	a.appendBlock(bResult, "result", "tool output", "", false) // later, but not assistant

	text, label := a.copySource()
	if text != "the answer" || !strings.Contains(label, "assistant") {
		t.Fatalf("copySource = %q (%q), want the assistant message", text, label)
	}
	a.copyLast()
	last := a.blocks[len(a.blocks)-1]
	if !strings.Contains(last.text, "copied 10 chars") {
		t.Fatalf("copy notice wrong: %+v", last)
	}

	a.command("/mouse on")
	if !a.mouse {
		t.Fatal("/mouse on should enable reporting")
	}
	a.command("/mouse off")
	if a.mouse {
		t.Fatal("/mouse off should disable reporting")
	}
	a.command("/copy all")
	last = a.blocks[len(a.blocks)-1]
	if !strings.Contains(last.text, "full transcript") {
		t.Fatalf("/copy all notice wrong: %+v", last)
	}
	if !strings.Contains(a.copyAllText(), "the answer") {
		t.Fatal("transcript text missing the answer")
	}
}

// TestReasoningShowsTail: long thinking shows its most recent lines, not a
// frozen head.
func TestReasoningShowsTail(t *testing.T) {
	setTheme(false)
	defer setTheme(true)
	a := &App{width: 60, height: 30, model: "m", showReasoning: true}
	var sb strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&sb, "thought line %02d\n", i)
	}
	b := &Block{kind: bReasoning, label: "thinking", text: sb.String()}
	a.blocks = []*Block{b}
	joined := strings.Join(a.blockLines(b, 60), "\n")
	for _, want := range []string{"thought line 30", "thought line 29", "+18 lines"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("reasoning tail missing %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "thought line 01") {
		t.Fatal("collapsed reasoning should show the tail, not the head")
	}
}
