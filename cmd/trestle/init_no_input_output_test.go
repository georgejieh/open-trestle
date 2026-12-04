package main

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// With --no-input nothing is asked, so the output carries no keyboard hints
// and no step header without anything under it.
func TestInitNoInputPrintsNoPromptHintsOrEmptySteps(t *testing.T) {
	remoteScannerInstalled(t)
	checkout := remoteBootstrapCheckout(t)
	dir := filepath.Join(t.TempDir(), "setup")
	result := runInitScript(t, checkout, []string{"--no-input", "--directory", dir, "--provider", "local"})
	if result.code != initExitUsage {
		t.Fatalf("exit=%d\n%s\n%s", result.code, result.stdout, result.stderr)
	}
	want := strings.Join([]string{
		"▄██████████▄",
		" ▀▀      ▀▀   Open Trestle · setup",
		" ▄██    ██▄",
		"▄██▀    ▀██▄",
		"",
		"  Two AI models review your change: one lists possible",
		"  problems, a different one double-checks each, and only",
		"  confirmed findings are reported. Setup sends no source.",
		"  --no-input: every answer comes from a flag.",
		"",
		"●○○○  Step 1 of 4 · Where the models run",
		"────────────────────────────────────────",
		"  Using: A model server on this machine (Ollama, llama.cpp,",
		"  vLLM, LM Studio)",
		"",
		"●●○○  Step 2 of 4 · The two models",
		"──────────────────────────────────",
		"",
		"  Limits: context 32768 and output 4096 tokens; start both",
		"  servers with this context length (llama.cpp --ctx-size,",
		"  Ollama OLLAMA_CONTEXT_LENGTH, vLLM --max-model-len, LM",
		"  Studio --context-length;",
		"  docs/named-local-runtimes.md#context-length).",
		"  No key: requests to your local server are sent without",
		"  one.",
		"",
		"",
	}, "\n")
	if result.stdout != want {
		t.Fatalf("stdout differs.\ngot:\n%s\nwant:\n%s", result.stdout, want)
	}
	for _, missing := range []string{"--endpoint", "--generation-model", "--verification-model", "--declare-local-capabilities"} {
		if !initHas(result.stderr, "\n  "+missing+"\n") {
			t.Fatalf("stderr does not list %s:\n%s", missing, result.stderr)
		}
	}
	initAssertAbsent(t, dir)
}

var initStepHeader = regexp.MustCompile(`(?m)^[●○#.]+  Step \d of \d · .*\n─+\n`)

// A complete --no-input setup shows every step that has something to say, and
// only those.
func TestInitNoInputCompleteSetupHasNoEmptySteps(t *testing.T) {
	remoteScannerInstalled(t)
	t.Setenv("OPEN_TRESTLE_PROVIDER_REMOTE_TEST", remoteTestKey)
	checkout := remoteBootstrapCheckout(t)
	dir := filepath.Join(t.TempDir(), "setup")
	result := runInitScript(t, checkout, []string{"--no-input", "--directory", dir, "--provider", "ollama-cloud", "--generation-model", "gemma4:31b", "--verification-model", "qwen3.5:397b", "--context-tokens", "128000", "--output-tokens", "8192", "--input-micro-usd-per-million-tokens", "0", "--output-micro-usd-per-million-tokens", "0", "--max-cost-micro-usd", "0", "--credential-env", "OPEN_TRESTLE_PROVIDER_REMOTE_TEST", "--declare-remote-route"})
	if result.code != initExitDone {
		t.Fatalf("exit=%d\n%s\n%s", result.code, result.stdout, result.stderr)
	}
	for _, unwanted := range []string{"Enter accepts", "Ctrl-D", "[brackets]", "Step 2 of 4"} {
		if initHas(result.stdout, unwanted) {
			t.Fatalf("--no-input output contains %q:\n%s", unwanted, result.stdout)
		}
	}
	headers := initStepHeader.FindAllStringIndex(result.stdout, -1)
	for i, at := range headers {
		end := len(result.stdout)
		if i+1 < len(headers) {
			end = headers[i+1][0]
		}
		if strings.TrimSpace(result.stdout[at[1]:end]) == "" {
			t.Fatalf("a step header has nothing under it:\n%s", result.stdout)
		}
	}
	if got := len(headers); got != 3 {
		t.Fatalf("shown steps = %d, want 1, 3 and 4:\n%s", got, result.stdout)
	}
}
