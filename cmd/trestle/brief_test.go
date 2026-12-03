package main

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/brief"
)

// sentinelMasker masks localModelSecret as the scanner masks a match.
type sentinelMasker struct{}

func (sentinelMasker) Mask(_ context.Context, excerpts [][]byte) ([][]byte, error) {
	masked := make([][]byte, len(excerpts))
	for index, excerpt := range excerpts {
		masked[index] = bytes.ReplaceAll(excerpt, []byte(localModelSecret), bytes.Repeat([]byte("*"), len(localModelSecret)))
	}
	return masked, nil
}

func fakeBriefMasker(t *testing.T) {
	t.Helper()
	previous := briefMasker
	briefMasker = func(io.Writer) brief.Masker { return sentinelMasker{} }
	t.Cleanup(func() { briefMasker = previous })
}

func runBriefCommand(t *testing.T, checkout string, args ...string) (int, string, string) {
	t.Helper()
	t.Chdir(checkout)
	var stdout, stderr bytes.Buffer
	code := run(append([]string{"brief"}, args...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// The newest saved review prints as a brief: its finding, the excerpt of the
// head commit with the planted secret masked, and no check for a file no
// detected check covers. --no-mask prints the excerpt as it is.
func TestBriefPrintsTheNewestSavedReview(t *testing.T) {
	checkout, _, _, record := reviewedChange(t)
	fakeBriefMasker(t)
	finding := record.Review.Findings[0]
	code, stdout, stderr := runBriefCommand(t, checkout)
	masked := "    // " + strings.Repeat("*", len(localModelSecret)) + "\n"
	for _, want := range []string{
		"# Open Trestle review: 1 finding to address\n",
		", branch review, commit " + record.Review.Head[:7] + " reviewed against " + record.Review.Base[:7] + ".\n",
		"\nRules for the agent:\n",
		"\n## 1. High, correctness: Zero-valued caller now panics",
		"\nWhere: `a.go` line 2\n> Consume passes zero to Changed after removal of the division guard.\n",
		"\nEvidence (lines 1-3 at " + record.Review.Head[:7] + "):\n\n    package p\n    func Changed(x int) int { return 10 / x }\n" + masked,
		"\nHow to verify:\n- No repository check was detected for this file.\n",
	} {
		if code != 0 || !strings.Contains(stdout, want) {
			t.Fatalf("trestle brief: exit=%d lacks %q\nstdout:\n%s\nstderr:\n%s", code, want, stdout, stderr)
		}
	}
	if strings.Contains(stdout, localModelSecret) {
		t.Fatalf("the brief holds the secret:\n%s", stdout)
	}
	code, stdout, _ = runBriefCommand(t, checkout, record.ID, "--no-mask")
	if code != 0 || !strings.Contains(stdout, "    // "+localModelSecret+"\n") {
		t.Fatalf("trestle brief --no-mask: exit=%d\n%s", code, stdout)
	}
	if finding.Key != "" {
		code, stdout, _ = runBriefCommand(t, checkout, "--finding", finding.Key)
		if code != 0 || !strings.Contains(stdout, "("+finding.Key+")\n") {
			t.Fatalf("trestle brief --finding: exit=%d\n%s", code, stdout)
		}
	}
}

// An unknown record or key, or a wrong argument, is a usage error.
func TestBriefRefusesAnUnknownRecordOrKey(t *testing.T) {
	checkout, _, _, record := reviewedChange(t)
	for name, test := range map[string]struct {
		args []string
		want string
	}{
		"unknown record": {[]string{"20990101T000000Z-aaaaaaaaaaaa"}, "trestle brief: no saved review \"20990101T000000Z-aaaaaaaaaaaa\" is in this repository's review history"},
		"unknown key":    {[]string{record.ID, "--finding", "F-000000000000"}, "trestle brief: review " + record.ID + " has no finding with the key \"F-000000000000\"."},
		"two records":    {[]string{record.ID, record.ID}, "trestle brief: give at most one record ID."},
		"unknown flag":   {[]string{"--format", "json"}, "trestle brief: flag provided but not defined: -format"},
	} {
		if code, stdout, stderr := runBriefCommand(t, checkout, test.args...); code != 2 || stdout != "" || !strings.Contains(stderr, test.want) {
			t.Fatalf("%s: exit=%d\n%s\n%s", name, code, stdout, stderr)
		}
	}
}

// --format brief prints the brief in place of the result and keeps the exit
// code of text output.
func TestReviewFormatBriefPrintsTheBrief(t *testing.T) {
	checkout := latestChangeCheckout(t)
	latestChangeSetup(t, checkout)
	latestFixtureTransport(t)
	fakeBriefMasker(t)
	code, stdout, stderr := runReviewCommand(t, checkout, "--no-checks", "--format", "brief")
	if code != 4 || !strings.HasPrefix(stdout, "# Open Trestle review: 1 finding to address\n") || !strings.Contains(stdout, "\n## 1. High, correctness: Zero-valued caller now panics") || strings.Contains(stdout, `"contract"`) {
		t.Fatalf("trestle review --format brief: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if code, _, stderr := runReviewCommand(t, checkout, "--format", "yaml"); code != 2 || !strings.Contains(stderr, "--format must be text, json, sarif, markdown or brief.") {
		t.Fatalf("an unknown format: exit=%d\n%s", code, stderr)
	}
}
