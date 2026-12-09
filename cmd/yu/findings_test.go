package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func runFindingsCommand(t *testing.T, checkout string, args ...string) (int, string, string) {
	t.Helper()
	t.Chdir(checkout)
	var stdout, stderr bytes.Buffer
	code := run(append([]string{"findings"}, args...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestFindingsUsageErrors(t *testing.T) {
	folder := t.TempDir()
	long := strings.Repeat("x", 501)
	for _, args := range [][]string{
		{"mute", "F-3f9a2c71b0d4"},
		{"ignore", "F-3f9a2c71b0d4"},
		{"ignore", "F-3F9A2C71B0D4", "--reason", "fixture"},
		{"ignore", "F-3f9a2c71b0d", "--reason", "fixture"},
		{"ignore", "--reason", "fixture"},
		{"ignore", "F-3f9a2c71b0d4", "F-3f9a2c71b0d5", "--reason", "fixture"},
		{"ignore", "F-3f9a2c71b0d4", "--reason", "a", "--reason", "b"},
		{"ignore", "F-3f9a2c71b0d4", "--reason", "   "},
		{"ignore", "F-3f9a2c71b0d4", "--reason", long},
		{"ignore", "F-3f9a2c71b0d4", "--reason", "bell\a"},
		{"reopen"},
		{"reopen", "F-3f9a2c71b0d4", "--reason", "fixture"},
		{"--all"},
	} {
		code, stdout, stderr := runFindingsCommand(t, folder, args...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "usage: yu findings") {
			t.Fatalf("%q: exit=%d\nstdout:\n%s\nstderr:\n%s", args, code, stdout, stderr)
		}
	}
	if code, stdout, _ := runFindingsCommand(t, folder, "--help"); code != 0 || !strings.HasPrefix(stdout, "usage: yu findings\n") {
		t.Fatalf("--help: exit=%d\n%s", code, stdout)
	}
	if code, _, stderr := runFindingsCommand(t, folder, "reopen", "F-3f9a2c71b0d4"); code != 2 || !strings.Contains(stderr, "not inside a Git checkout") {
		t.Fatalf("outside a checkout: exit=%d\n%s", code, stderr)
	}
}

// An ignored finding keeps its ignore in a later review, is listed apart,
// never blocks under any exit policy, and blocks again once reopened.
func TestAnIgnoredFindingStaysIgnoredAndNeverBlocks(t *testing.T) {
	checkout := latestChangeCheckout(t)
	latestChangeSetup(t, checkout)
	latestFixtureTransport(t)
	fakeBriefMasker(t)
	code, stdout, stderr := runReviewCommand(t, checkout)
	key := findingKeyLine.FindStringSubmatch(stdout)
	if code != 4 || key == nil {
		t.Fatalf("exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if code, _, stderr := runFindingsCommand(t, checkout, "ignore", "F-000000000000", "--reason", "fixture"); code != 2 || !strings.Contains(stderr, "no tracked finding of this repository has the key F-000000000000") {
		t.Fatalf("unknown key: exit=%d\n%s", code, stderr)
	}
	if code, _, stderr := runFindingsCommand(t, checkout, "reopen", key[1]); code != 2 || !strings.Contains(stderr, "is not ignored") {
		t.Fatalf("reopen before an ignore: exit=%d\n%s", code, stderr)
	}
	code, stdout, stderr = runFindingsCommand(t, checkout, "ignore", "--reason", "test fixture "+localModelSecret, key[1])
	if code != 0 || !strings.Contains(stdout, "Ignored "+key[1]) {
		t.Fatalf("ignore: exit=%d\n%s%s", code, stdout, stderr)
	}
	content, err := readProtectedFile(filepath.Join(reviewStateFolderFor(t, checkout), findingsFileName), 1<<22)
	if err != nil || strings.Contains(string(content), localModelSecret) || !strings.Contains(string(content), `"state": "ignored"`) {
		t.Fatalf("the store: %v\n%s", err, content)
	}
	if code, stdout, _ := runFindingsCommand(t, checkout); code != 0 || !strings.Contains(stdout, "Ignored by you:\n  "+key[1]) || !strings.Contains(stdout, ": test fixture ***") {
		t.Fatalf("list: exit=%d\n%s", code, stdout)
	}
	// The saved review's brief follows the ignore made after it.
	if code, stdout, _ := runBriefCommand(t, checkout); code != 0 || strings.Contains(stdout, key[1]) || !strings.Contains(stdout, "\n1 finding you ignored is left out; `yu findings` lists it.\n") {
		t.Fatalf("brief: exit=%d\n%s", code, stdout)
	}
	if code, stdout, _ := runBriefCommand(t, checkout, "--finding", key[1]); code != 0 || !strings.Contains(stdout, key[1]) || !strings.Contains(stdout, "You ignored this finding") {
		t.Fatalf("brief of the finding: exit=%d\n%s", code, stdout)
	}

	for policy, want := range map[string]int{"default": 3, "findings": 0, "strict": 0, "always-zero": 0} {
		code, stdout, stderr := runReviewCommand(t, checkout, "--branch", "--exit-code-policy", policy)
		if code != want || findingKeyLine.MatchString(stdout) || !strings.Contains(stdout, "gnored by you") {
			t.Fatalf("%s: exit=%d, want %d\nstdout:\n%s\nstderr:\n%s", policy, code, want, stdout, stderr)
		}
	}
	if code, stdout, _ := runReviewCommand(t, checkout, "--branch", "--all"); code != 3 || !strings.Contains(stdout, key[1]) || !strings.Contains(stdout, "test fixture") {
		t.Fatalf("--all: exit=%d\n%s", code, stdout)
	}
	if code, stdout, _ := runReviewCommand(t, checkout, "--branch", "--format", "json"); code != 3 || !strings.Contains(stdout, `"ignored_findings":{"count":1,`) || !strings.Contains(stdout, `"key":"`+key[1]+`"`) {
		t.Fatalf("JSON: exit=%d\n%s", code, stdout)
	}
	if code, stdout, _ := runReviewCommand(t, checkout, "--branch", "--format", "sarif"); code != 3 || !strings.Contains(stdout, `"suppressions":[{"kind":"external","justification":"test fixture`) {
		t.Fatalf("SARIF: exit=%d\n%s", code, stdout)
	}

	if code, stdout, stderr := runFindingsCommand(t, checkout, "reopen", key[1]); code != 0 || !strings.Contains(stdout, "Reopened "+key[1]) {
		t.Fatalf("reopen: exit=%d\n%s%s", code, stdout, stderr)
	}
	if code, stdout, stderr := runReviewCommand(t, checkout, "--branch"); code != 4 || !strings.Contains(stdout, "\nkey: "+key[1]+"\n") {
		t.Fatalf("after the reopen: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
}
