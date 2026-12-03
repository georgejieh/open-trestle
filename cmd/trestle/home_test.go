package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// The home screen runs against temporary repositories and setups; reviews go
// to the offline remote fixture.

func runHomeScript(t *testing.T, checkout string, input string) (int, string, string) {
	t.Helper()
	t.Chdir(checkout)
	var stdout, stderr bytes.Buffer
	code := runHome(context.Background(), strings.NewReader(input), &stdout, &stderr)
	if strings.Contains(stdout.String()+stderr.String(), remoteTestKey) {
		t.Fatal("the home screen printed the key")
	}
	// The card's frame is not text: compare its rows as words.
	return code, strings.ReplaceAll(stdout.String(), "│", " "), stderr.String()
}

// Without a terminal, `trestle` keeps printing the usage text and exiting 2.
func TestHomeIsUsageTextWhenNotInteractive(t *testing.T) {
	checkout := latestChangeCheckout(t)
	latestChangeSetup(t, checkout)
	var usage bytes.Buffer
	writeUsage(&usage)
	code, out, errText := runHomeScript(t, checkout, "1\n")
	if code != 2 || out != "" || errText != usage.String() {
		t.Fatalf("non-interactive home: exit=%d out=%q", code, out)
	}
	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code != 2 || stdout.Len() != 0 || stderr.String() != usage.String() {
		t.Fatalf("run without arguments: exit=%d", code)
	}
}

// The packaged install's smoke probe runs `trestle` without a terminal and
// accepts only exit 2, no standard output, and standard error that starts with
// "usage: trestle " and stays within 64 KiB.
func TestBareTrestleMeetsThePackagedSmokeProbe(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run(nil, &stdout, &stderr)
	if code != 2 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "usage: trestle ") || stderr.Len() > 65536 {
		t.Fatalf("exit=%d stdout=%d bytes stderr starts %q, %d bytes", code, stdout.Len(), firstLine(stderr.String()), stderr.Len())
	}
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return line
}

func TestUsageNamesTheEverydayCommands(t *testing.T) {
	var usage bytes.Buffer
	writeUsage(&usage)
	text := usage.String()
	for _, want := range []string{
		"  trestle init      Set up this repository, then review\n",
		"  trestle           The terminal app: reviews and findings (in a terminal)\n",
		"  review            Review the latest change or a fixture\n",
		"  keys              See, save and remove API keys\n",
		"  usage             Spending against each API key's limit\n",
		"  update            Install a newer verified build\n",
		"  local-git         The direct review for CI, and Git tools\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("usage lacks %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "  review ") > strings.Index(text, "  validate-fixture ") {
		t.Fatal("review is not near the top of the usage text")
	}
	// Each command's own help keeps every form and flag.
	for command, want := range map[string][]string{
		"review":    {"usage: trestle review [--format text|json|sarif|markdown|brief] [--strictness serious|standard|all | --all]", "       trestle review <path>   (review a local fixture file)\n"},
		"keys":      {"usage: trestle keys [list]", "       trestle keys set OPEN_TRESTLE_PROVIDER_NAME", "       trestle keys remove OPEN_TRESTLE_PROVIDER_NAME"},
		"update":    {"usage: trestle update [--check] [--yes]"},
		"local-git": {"usage: trestle local-git model-review ", "usage: trestle local-git submit-review --objects-root PATH"},
	} {
		var stdout, stderr bytes.Buffer
		code := run([]string{command, "--help"}, &stdout, &stderr)
		for _, line := range want {
			if code != 0 || !strings.Contains(stdout.String(), line) {
				t.Fatalf("trestle %s --help: exit=%d lacks %q:\n%s", command, code, line, stdout.String())
			}
		}
	}
}
