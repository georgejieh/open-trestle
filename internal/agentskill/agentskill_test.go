package agentskill

import (
	"strings"
	"testing"
)

func TestTextForEachAgent(t *testing.T) {
	claude, _ := Text("claude")
	if !strings.HasPrefix(claude, "---\nname: open-trestle-review\ndescription: ") || !strings.Contains(claude, "\n---\n\n# Open Trestle review\n") {
		t.Fatalf("claude text:\n%s", claude)
	}
	cursor, _ := Text("cursor")
	if !strings.HasPrefix(cursor, "---\ndescription: ") || !strings.Contains(cursor, "\nalwaysApply: false\n---\n\n# Open Trestle review\n") {
		t.Fatalf("cursor text:\n%s", cursor)
	}
	for _, agent := range []string{"codex", "gemini"} {
		if text, ok := Text(agent); !ok || !strings.HasPrefix(text, "# Open Trestle review\n") {
			t.Fatalf("%s text:\n%s", agent, text)
		}
	}
	if _, ok := Text("emacs"); ok {
		t.Fatal("an unknown agent has text")
	}
}

func TestShippedHoldsTheCurrentText(t *testing.T) {
	for _, agent := range []string{"claude", "cursor", "codex", "gemini"} {
		text, _ := Text(agent)
		found := false
		for _, shipped := range Shipped(agent) {
			found = found || shipped == text
		}
		if !found {
			t.Fatalf("%s: the current text is not in Shipped", agent)
		}
	}
	if Shipped("emacs") != nil {
		t.Fatal("an unknown agent has shipped text")
	}
}

func TestTextStatesTheExitCodesAndTheLimits(t *testing.T) {
	text, _ := Text("codex")
	for _, want := range []string{"trestle review --uncommitted --format brief", "- 4: blocked", "- 3: inconclusive", "at most two rounds", "--exit-code-policy"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the text lacks %q", want)
		}
	}
	if strings.ContainsAny(text, string([]rune{0x2013, 0x2014})) {
		t.Fatal("the text has a dash character")
	}
}
