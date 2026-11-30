package routehint

import (
	"os"
	"strings"
	"testing"
)

const consoleHint = "the review needs about 14282 tokens (an estimate: 10186 input plus 4096 output) but the routes allow at most 4097 (the input ceiling plus the output); raise max_context_tokens on the route and the model server's context length to at least 20372 (docs/named-local-runtimes.md#context-length)"

// The console test pins the same text for the same counts.
func TestContextShortfallMatchesConsole(t *testing.T) {
	if got := ContextShortfall(14282, 10186, 4096, 4097); got != consoleHint {
		t.Fatalf("hint = %q", got)
	}
	test, err := os.ReadFile("../../web/src/api.test.ts")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(test), `"`+consoleHint+`"`) {
		t.Fatal("web/src/api.test.ts no longer pins the shared hint text")
	}
}

// An input over the ceiling names no context length to raise.
func TestContextShortfallOverTheCeilingNamesASmallerRange(t *testing.T) {
	got := ContextShortfall(121000, 105000, 16000, 116000)
	if want := "but the routes allow at most 116000 (the input ceiling plus the output); the input is over the 100000-token ceiling of every route, so review a smaller range with --base and --head"; !strings.HasSuffix(got, want) {
		t.Fatalf("hint = %q", got)
	}
}

// The console labels each reason with the same explanation.
func TestReasonTextMatchesConsole(t *testing.T) {
	app, err := os.ReadFile("../../web/src/App.tsx")
	if err != nil {
		t.Fatal(err)
	}
	for label, text := range map[string]string{"Route context insufficient: ": RouteContextInsufficient, "No eligible route: ": NoEligibleRoute} {
		if !strings.Contains(string(app), `"`+label+text+`"`) {
			t.Fatalf("web/src/App.tsx lacks %q", label+text)
		}
	}
}
