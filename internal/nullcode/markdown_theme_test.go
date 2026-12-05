package nullcode

import (
	"strings"
	"testing"
)

// collectFrags flattens mdLine output into a fragment slice.
func collectFrags(lines []mdLine) []frag {
	var out []frag
	for _, ln := range lines {
		out = append(out, ln...)
	}
	return out
}

// TestMDSpacerCarriesBackground pins the theme fix: painted markdown lines
// must carry the block background on every fragment — bare-reset spacers let
// the terminal's default (black/white) background bleed through the bands.
func TestMDSpacerCarriesBackground(t *testing.T) {
	setTheme(true)
	a := &App{width: 60, height: 30, model: "m", showReasoning: true}
	b := &Block{kind: bAssistant, label: "nullcode", text: "alpha beta gamma"}
	a.blocks = []*Block{b}
	joined := strings.Join(a.blockLines(b, 60), "\n")
	if strings.Contains(joined, "\x1b[m ") {
		t.Fatalf("unpainted spacer found (terminal bg bleeds through):\n%s", joined)
	}
	// Fragments carry both the theme fg and the band bg.
	if !strings.Contains(joined, "38;2;215;220;230;48;2;20;24;36") {
		t.Fatalf("fragments missing fg+bg pair:\n%s", joined)
	}
}

// TestMDResultBlockMarkdown: a .md read lands in a result block flagged
// markdown; it must render through the parser (styled, no raw markers).
func TestMDResultBlockMarkdown(t *testing.T) {
	setTheme(false)
	a := &App{width: 60, height: 30, model: "m", showReasoning: true}
	b := &Block{kind: bResult, label: "result", markdown: true,
		text: "Guide\n\nplain **bold** here"}
	a.blocks = []*Block{b}
	out := a.blockLines(b, 60)
	joined := strings.Join(out, "\n")
	if !strings.Contains(joined, "Guide") || !strings.Contains(joined, "bold") {
		t.Fatalf("md result text missing:\n%s", joined)
	}
	if strings.Contains(joined, "**") {
		t.Fatalf("raw markers leaked in md result:\n%s", joined)
	}
	// Same content without the flag stays verbatim.
	b2 := &Block{kind: bResult, label: "result", text: "x **y** z"}
	a.blocks = []*Block{b2}
	out2 := a.blockLines(b2, 60)
	if !strings.Contains(strings.Join(out2, "\n"), "**") {
		t.Fatal("plain result should keep raw text")
	}
}

// TestMDResultBlockCap: long md results collapse like verbatim results.
func TestMDResultBlockCap(t *testing.T) {
	setTheme(false)
	a := &App{width: 60, height: 30, model: "m", showReasoning: true}
	var paras strings.Builder
	for i := 0; i < 120; i++ {
		paras.WriteString("Para line wraps words.\n\n")
	}
	b := &Block{kind: bResult, label: "result", markdown: true, text: paras.String()}
	a.blocks = []*Block{b}
	out := a.blockLines(b, 60)
	if !strings.Contains(strings.Join(out, "\n"), "Ctrl+O to expand") {
		t.Fatal("long md result should collapse")
	}
	a.expanded = true
	out2 := a.blockLines(b, 60)
	if strings.Contains(strings.Join(out2, "\n"), "Ctrl+O to expand") {
		t.Fatal("expanded md result still collapsed")
	}
}

// TestMDQuoteItalic: quotes render italic for a distinct look.
func TestMDQuoteItalic(t *testing.T) {
	setTheme(false)
	lines := mdLines("> quoted text", 60, cInk, cCloud)
	got := mdText(lines)
	if !strings.Contains(got, "quoted text") {
		t.Fatalf("quote text missing: %q", got)
	}
	found := false
	for _, ln := range lines {
		for _, f := range ln {
			if f.text == "quoted" && f.st.italic {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("quote should be italic")
	}
}

// TestMDCodePanel: fenced code paints a panel background distinct from the
// band.
func TestMDCodePanel(t *testing.T) {
	setTheme(true)
	lines := mdLines("```go\nfunc X() {}\n```", 60, cInk, cCloud)
	fs := collectFrags(lines)
	var panel rgb
	hasPanel := false
	for _, f := range fs {
		if strings.TrimSpace(f.text) == "func X() {}" {
			if !f.st.hasBg {
				t.Fatalf("code fragment has no bg: %+v", f.st)
			}
			panel, hasPanel = f.st.bg, true
		}
	}
	if !hasPanel {
		t.Fatal("code fragment not found")
	}
	if panel == cCloud {
		t.Fatal("code panel should differ from the block background")
	}
}
