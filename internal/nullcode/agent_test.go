package nullcode

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nullabby/nullcode/internal/upstream"
)

func TestCaptureWriterCaps(t *testing.T) {
	var out strings.Builder
	w := &captureWriter{limit: 8, displayLimit: 8, onOutput: func(s string) { out.WriteString(s) }}
	_, _ = w.Write([]byte("abcdefghij"))
	if w.total != 10 || w.buf.String() != "abcdefgh" {
		t.Fatalf("total=%d buf=%q", w.total, w.buf.String())
	}
	if !strings.Contains(out.String(), "truncated for display") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestInside(t *testing.T) {
	root := filepath.Clean(`C:\work\proj`)
	if !inside(root, filepath.Join(root, "a", "b")) {
		t.Fatal("child should be inside")
	}
	if inside(root, filepath.Clean(`C:\work\other`)) {
		t.Fatal("sibling should not be inside")
	}
	if inside(root, filepath.Clean(`C:\work\proj\..\escape`)) {
		t.Fatal("dotdot should not be inside")
	}
}

func TestLineDelta(t *testing.T) {
	add, rem := lineDelta("a\nb\nc\n", "a\nc\nd\n")
	if add != 1 || rem != 1 {
		t.Fatalf("add=%d rem=%d", add, rem)
	}
	if a, r := lineDelta("same", "same"); a != 0 || r != 0 {
		t.Fatalf("same file: %d %d", a, r)
	}
}

func TestTruncateMiddle(t *testing.T) {
	s := strings.Repeat("x", 1000)
	got := truncateMiddle(s, 100)
	if len(got) <= 100 {
		t.Fatalf("expected omission note, got %d bytes", len(got))
	}
	if !strings.Contains(got, "omitted") {
		t.Fatalf("missing note: %q", got)
	}
}

func TestSanitizeText(t *testing.T) {
	in := "\x1b[31mred\x1b[0m\r\nline\x00\x07"
	got := sanitizeText(in)
	if strings.ContainsAny(got, "\x1b\x00\x07") || strings.Contains(got, "\r") {
		t.Fatalf("control characters leaked: %q", got)
	}
	if got != "red\nline" {
		t.Fatalf("got %q", got)
	}
}

func TestActionResultEnvelope(t *testing.T) {
	e := ActionResult{Tool: "exec", Arg: "ls", Status: "exit=0", Body: "a.txt"}.envelope()
	for _, want := range []string{"result", "command: ls", "a.txt", "end"} {
		if !strings.Contains(e, want) {
			t.Fatalf("envelope missing %q: %q", want, e)
		}
	}
}

func TestProtocolPromptTeachesToolChaining(t *testing.T) {
	a := NewAgent(Config{
		Root:     t.TempDir(),
		Model:    "tiny-model", // not a frontier family -> protocol mode
		Features: []string{"exec", "read", "write", "patch", "list", "search"},
	}, nil)
	p := a.systemPrompt()
	// The prompt must push the model to act, not just explain.
	if !strings.Contains(p, "emit the directive now") {
		t.Fatalf("prompt missing act-now guidance:\n%s", p)
	}
	// A multi-tool example, not a single-tool one.
	var saw, exec, write, read bool
	for _, line := range strings.Split(p, "\n") {
		switch {
		case strings.HasPrefix(line, "exec "):
			exec = true
		case strings.HasPrefix(line, "write "):
			write = true
		case strings.HasPrefix(line, "read "):
			read = true
		}
	}
	saw = exec && write && read
	if !saw {
		t.Fatalf("example should chain exec/write/read; exec=%v write=%v read=%v\n%s", exec, write, read, p)
	}
}

func TestAgentWritesFile(t *testing.T) {
	dir := t.TempDir()
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		parts := []string{
			"<thi", "nk>plan</think>", "Writing a file.\n",
			glyphOpen + "write" + glyphClose + " a.txt\n",
			"hello\n",
			endMarker + "\n",
			glyphOpen + "done" + glyphClose + "\n",
		}
		for _, p := range parts {
			b, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{"delta": map[string]string{"content": p}}},
			})
			fmt.Fprintf(w, "data: %s\n\n", b)
			if fl != nil {
				fl.Flush()
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	var events []Event
	cfg := Config{
		BaseURL:     srv.URL,
		Model:       "test",
		MaxSteps:    4,
		AutoApprove: true,
		Root:        dir,
		MaxTokens:   64,
		Think:       true,
	}
	a := NewAgent(cfg, func(e Event) { events = append(events, e) })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	a.Run(ctx, "write a.txt")

	data, err := os.ReadFile(filepath.Join(dir, "a.txt"))
	if err != nil {
		t.Fatalf("file not written: %v (events %+v)", err, events)
	}
	if string(data) != "hello\n" {
		t.Fatalf("content = %q", data)
	}
	if requests != 1 {
		t.Fatalf("requests = %d", requests)
	}
	var sawReasoning, sawAction, sawDiff, sawDone bool
	for _, e := range events {
		switch e.Kind {
		case "reasoning":
			sawReasoning = true
		case "action":
			sawAction = true
		case "diff":
			sawDiff = true
			if !strings.Contains(e.Text, "+ hello") {
				t.Fatalf("diff body = %q", e.Text)
			}
		case "done":
			sawDone = true
		}
	}
	if !sawReasoning || !sawAction || !sawDiff || !sawDone {
		t.Fatalf("events missing: reason=%v action=%v diff=%v done=%v (%+v)", sawReasoning, sawAction, sawDiff, sawDone, events)
	}
}

func TestAgentMultiStepHistory(t *testing.T) {
	dir := t.TempDir()
	requests := 0
	var history []upstream.Message
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests == 2 {
			var req struct {
				Messages []upstream.Message `json:"messages"`
			}
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &req)
			history = req.Messages
		}
		w.Header().Set("Content-Type", "text/event-stream")
		parts := []string{"<think>secret plan</think>Checking.\n"}
		if requests == 1 {
			parts = append(parts, glyphOpen+"exec"+glyphClose+" echo hi\n")
		} else {
			parts = append(parts, glyphOpen+"done"+glyphClose+"\n")
		}
		for _, p := range parts {
			b, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{"delta": map[string]string{"content": p}}},
			})
			fmt.Fprintf(w, "data: %s\n\n", b)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	a := NewAgent(Config{
		BaseURL:     srv.URL,
		Model:       "test",
		MaxSteps:    4,
		AutoApprove: true,
		Root:        dir,
		MaxTokens:   128,
		Think:       true,
	}, func(Event) {})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	a.Run(ctx, "run echo")

	if requests != 2 {
		t.Fatalf("requests = %d", requests)
	}
	if len(history) < 4 {
		t.Fatalf("history = %+v", history)
	}
	if history[2].Role != "assistant" {
		t.Fatalf("assistant history = %+v", history[2])
	}
	if !strings.Contains(history[2].Content, "exec echo hi") || !strings.Contains(history[2].Content, "Checking.") {
		t.Fatalf("action history = %q", history[2].Content)
	}
	if strings.Contains(history[2].Content, "secret plan") || strings.Contains(history[2].Content, "<think>") {
		t.Fatalf("reasoning leaked into history: %q", history[2].Content)
	}
	if history[3].Role != "user" || !strings.Contains(history[3].Content, "result exec exit=0") {
		t.Fatalf("result history = %+v", history[3])
	}
}

func TestAgentDeniedWrite(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		body := glyphOpen + "write" + glyphClose + " nope.txt\nx\n" + endMarker + "\n" + glyphOpen + "done" + glyphClose + "\n"
		b, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"delta": map[string]string{"content": body}}}})
		fmt.Fprintf(w, "data: %s\n\n", b)
		if fl != nil {
			fl.Flush()
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	cfg := Config{BaseURL: srv.URL, Model: "test", MaxSteps: 2, Root: dir, MaxTokens: 64}
	a := NewAgent(cfg, func(e Event) {
		if e.Kind == "approval" && e.Approval != nil {
			e.Approval.Resp <- false
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a.Run(ctx, "write")
	if _, err := os.Stat(filepath.Join(dir, "nope.txt")); !os.IsNotExist(err) {
		t.Fatalf("denied write created file: %v", err)
	}
}

func TestSetFeaturesRefreshesSystemPrompt(t *testing.T) {
	a := NewAgent(Config{Root: t.TempDir()}, nil)
	a.mu.Lock()
	a.messages = []upstream.Message{{Role: "system", Content: "stale prompt"}}
	a.mu.Unlock()
	a.SetFeatures([]string{"exec"}) // write/patch/read disabled
	got := a.Snapshot()[0].Content
	if strings.Contains(got, "write <path>") || strings.Contains(got, "patch <path>") {
		t.Fatal("system prompt still advertises disabled packs")
	}
	if !strings.Contains(got, "exec <shell command>") {
		t.Fatal("system prompt lost the enabled exec pack")
	}
}

func TestSetSandboxRefreshesSystemPrompt(t *testing.T) {
	a := NewAgent(Config{Root: t.TempDir()}, nil)
	a.mu.Lock()
	a.messages = []upstream.Message{{Role: "system", Content: "stale prompt"}}
	a.mu.Unlock()
	a.SetSandbox(NewSandbox(SandboxSpec{User: "u", Host: "h"}))
	got := a.Snapshot()[0].Content
	if !strings.Contains(got, "# Sandbox") || !strings.Contains(got, "u@h") {
		t.Fatalf("system prompt missing sandbox section: %.120s", got)
	}
	a.SetSandbox(nil)
	if strings.Contains(a.Snapshot()[0].Content, "# Sandbox") {
		t.Fatal("sandbox section still advertised after /sandbox off")
	}
}

func TestRunRefreshesSystemPromptPerTurn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		b, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"delta": map[string]string{"content": "done\n"}}}})
		fmt.Fprintf(w, "data: %s\n\n", b)
		if fl != nil {
			fl.Flush()
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfg := Config{BaseURL: srv.URL, Model: "test", Root: dir, MaxTokens: 64}
	a := NewAgent(cfg, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a.Run(ctx, "first turn")
	stale := a.Snapshot()[0].Content
	// Flip the packs; the next turn must see the new directive list.
	a.SetFeatures([]string{"exec"})
	a.Run(ctx, "second turn")
	fresh := a.Snapshot()[0].Content
	if fresh == stale {
		t.Fatal("system message stayed frozen across turns")
	}
	if !strings.Contains(fresh, "exec <shell command>") {
		t.Fatal("second turn did not pick up the new packs")
	}
}

func TestTrimKeepsToolGroupsIntact(t *testing.T) {
	a := NewAgent(Config{Root: t.TempDir(), ContextTokens: 64}, nil)
	big := strings.Repeat("x", 400)
	a.mu.Lock()
	a.messages = []upstream.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: big},
		{Role: "assistant", Content: big},
		{Role: "tool", ToolCallID: "c1", Content: big},
		{Role: "tool", ToolCallID: "c2", Content: big},
		{Role: "assistant", Content: "latest"},
		{Role: "user", Content: "keep me"},
	}
	a.mu.Unlock()
	a.trim()
	msgs := a.Snapshot()
	// Whole exchanges are dropped: the first user turn and everything it
	// carried (including the tool group) goes, the newest turn survives.
	if len(msgs) != 2 || msgs[0].Role != "system" || msgs[1].Content != "keep me" {
		t.Fatalf("unexpected history after trim: %+v", msgs)
	}
	for i, m := range msgs {
		if m.Role == "tool" && (i == 0 || (msgs[i-1].Role != "assistant" && msgs[i-1].Role != "tool")) {
			t.Fatalf("orphaned tool message at %d: %+v", i, msgs)
		}
	}
	if msgs[len(msgs)-1].Content != "keep me" {
		t.Fatalf("newest exchange trimmed: %+v", msgs)
	}
	if msgs[0].Role != "system" {
		t.Fatalf("system message dropped: %+v", msgs)
	}
}

func TestTrimNoTrimWithoutLimit(t *testing.T) {
	a := NewAgent(Config{Root: t.TempDir()}, nil)
	big := strings.Repeat("x", 1000)
	a.mu.Lock()
	a.messages = []upstream.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: big},
		{Role: "assistant", Content: big},
	}
	a.mu.Unlock()
	a.trim()
	if got := len(a.Snapshot()); got != 3 {
		t.Fatalf("messages trimmed without a limit: %d", got)
	}
}

func TestTrimCutStaysValidUTF8(t *testing.T) {
	a := NewAgent(Config{Root: t.TempDir(), ContextTokens: 16}, nil)
	// Multi-byte runes everywhere so any byte cut lands mid-rune.
	big := strings.Repeat("é中", 500)
	a.mu.Lock()
	a.messages = []upstream.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: big},
		{Role: "assistant", Content: big},
		{Role: "user", Content: big},
	}
	a.mu.Unlock()
	a.trim()
	for i, m := range a.Snapshot() {
		if !utf8.ValidString(m.Content) {
			t.Fatalf("message %d is not valid UTF-8 after trim", i)
		}
	}
}

func TestTrimDropsAssistantToolCallsGroupWhole(t *testing.T) {
	a := NewAgent(Config{Root: t.TempDir(), ContextTokens: 64}, nil)
	big := strings.Repeat("x", 400)
	tc := upstream.ToolCall{ID: "c1"}
	tc.Function.Name = "exec"
	tc.Function.Arguments = `{"command":"echo hi"}`
	a.mu.Lock()
	a.messages = []upstream.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: big},
		{Role: "assistant", Content: big, ToolCalls: []upstream.ToolCall{tc}},
		{Role: "tool", ToolCallID: "c1", Content: big},
		{Role: "assistant", Content: "latest"},
		{Role: "user", Content: "keep me"},
	}
	a.mu.Unlock()
	a.trim()
	msgs := a.Snapshot()
	// The assistant tool_calls message and its tool result are dropped
	// together — no dangling tool_calls, no orphaned tool result.
	for i, m := range msgs {
		if len(m.ToolCalls) > 0 && (i+1 >= len(msgs) || msgs[i+1].Role != "tool") {
			t.Fatalf("assistant tool_calls without results at %d: %+v", i, msgs)
		}
		if m.Role == "tool" && (i == 0 || msgs[i-1].Role != "assistant") {
			t.Fatalf("orphaned tool message at %d: %+v", i, msgs)
		}
	}
	if msgs[len(msgs)-1].Content != "keep me" {
		t.Fatalf("newest exchange trimmed: %+v", msgs)
	}
}

func TestCompactDropsToolHistory(t *testing.T) {
	var sawTools bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []upstream.Message `json:"messages"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &req)
		for _, m := range req.Messages {
			if len(m.ToolCalls) > 0 || m.Role == "tool" {
				sawTools = true
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		b, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{"delta": map[string]string{"content": "did X, next Y"}}},
		})
		fmt.Fprintf(w, "data: %s\n\n", b)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	a := NewAgent(Config{Root: t.TempDir(), BaseURL: srv.URL, Model: "test"}, nil)
	tc := upstream.ToolCall{ID: "c1"}
	tc.Function.Name = "exec"
	a.mu.Lock()
	a.messages = []upstream.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "do it"},
		{Role: "assistant", Content: "", ToolCalls: []upstream.ToolCall{tc}},
		{Role: "tool", ToolCallID: "c1", Content: "ok"},
		{Role: "assistant", Content: "finished"},
	}
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.Compact(ctx); err != nil {
		t.Fatalf("compact: %v", err)
	}
	if sawTools {
		t.Fatal("tool history leaked into the compaction request")
	}
	msgs := a.Snapshot()
	if len(msgs) != 2 || msgs[0].Role != "system" || msgs[1].Role != "user" ||
		!strings.Contains(msgs[1].Content, "did X, next Y") {
		t.Fatalf("history after compact = %+v", msgs)
	}
}

func TestTrimKeepsNewestToolGroupWhenNoUserTurn(t *testing.T) {
	a := NewAgent(Config{Root: t.TempDir(), ContextTokens: 64}, nil)
	big := strings.Repeat("x", 400)
	tc := upstream.ToolCall{ID: "c1"}
	tc.Function.Name = "exec"
	a.mu.Lock()
	a.messages = []upstream.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: big},
		{Role: "assistant", Content: big},
		{Role: "user", Content: "go"},
		{Role: "assistant", Content: "", ToolCalls: []upstream.ToolCall{tc}},
		{Role: "tool", ToolCallID: "c1", Content: big},
	}
	a.mu.Unlock()
	a.trim()
	msgs := a.Snapshot()
	// The in-flight tool group belongs to the newest exchange and must
	// survive intact even though no user message follows it.
	if len(msgs) != 4 || msgs[2].Role != "assistant" || len(msgs[2].ToolCalls) == 0 || msgs[3].Role != "tool" {
		t.Fatalf("newest tool group trimmed: %+v", msgs)
	}
}
