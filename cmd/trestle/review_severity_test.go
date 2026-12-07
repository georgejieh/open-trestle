package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/audit"
	"github.com/georgejieh/open-trestle/diagnostics"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/internal/reviewapp"
	"github.com/georgejieh/open-trestle/localreview"
)

func severityTestFinding(identity, title string, level diagnostics.ReviewSeverity) localreview.ReportFinding {
	return localreview.ReportFinding{Identity: identity, Fingerprint: strings.Repeat("b", 64), Title: title, Claim: title + " is verified.", Severity: level.Severity(), ReviewSeverity: level, Path: "a.go", StartLine: 2, EndLine: 2, EvidenceIDs: []string{"evidence-" + identity}, Category: "correctness"}
}

// The app, the review history and a discussion keep critical apart from
// high, and a finding recorded without a review severity shows the level its
// diagnostic severity derives.
func TestAppSeverityAndDiscussionKeepCritical(t *testing.T) {
	for _, test := range []struct {
		finding localreview.ReportFinding
		want    string
		review  review.Severity
	}{
		{severityTestFinding("c", "Critical", diagnostics.ReviewSeverityCritical), "critical", review.SeverityCritical},
		{severityTestFinding("h", "High", diagnostics.ReviewSeverityHigh), "high", review.SeverityHigh},
		{severityTestFinding("m", "Medium", diagnostics.ReviewSeverityMedium), "medium", review.SeverityMedium},
		{severityTestFinding("l", "Low", diagnostics.ReviewSeverityLow), "low", review.SeverityLow},
		{localreview.ReportFinding{Severity: diagnostics.SeverityError}, "high", review.SeverityHigh},
	} {
		got := appSeverity(test.finding)
		if got != test.want {
			t.Fatalf("app severity %q, want %q", got, test.want)
		}
		if recorded := recordedFinding(reviewapp.Finding{Severity: got}); recorded.Severity != test.review {
			t.Fatalf("%s reloads as %s", got, recorded.Severity)
		}
	}
	if recordedFinding(reviewapp.Finding{Severity: "hint"}).Severity != review.SeverityLow {
		t.Fatal("a saved hint does not reload as low")
	}
}

// The set JSON keeps severity on the diagnostic scale and adds each
// finding's and contributor's review severity.
func TestSetFindingsCarryTheReviewSeverity(t *testing.T) {
	high := severityTestFinding("h", "Division by zero when the divisor is zero", diagnostics.ReviewSeverityHigh)
	critical := severityTestFinding("c", "Division by zero when the divisor is zero", diagnostics.ReviewSeverityCritical)
	merged, duplicates := mergeVerifiedFindings([]string{"general", "bug_hunter"}, [][]localreview.ReportFinding{{high}, {critical}})
	if len(merged) != 1 || duplicates != 1 {
		t.Fatalf("merged=%+v duplicates=%d", merged, duplicates)
	}
	finding := merged[0]
	if finding.FindingIdentity != "c" || finding.Severity != "error" || finding.ReviewSeverity != "critical" {
		t.Fatalf("representative %s severity=%s review_severity=%s", finding.FindingIdentity, finding.Severity, finding.ReviewSeverity)
	}
	levels := map[string]string{}
	for _, contributor := range finding.Contributors {
		if contributor.Severity != "error" {
			t.Fatalf("contributor severity %s", contributor.Severity)
		}
		levels[contributor.FindingIdentity] = contributor.ReviewSeverity
	}
	if levels["h"] != "high" || levels["c"] != "critical" {
		t.Fatalf("contributor levels %v", levels)
	}
}

// Model-review SARIF keeps trestleSeverity and the level on the diagnostic
// scale and adds trestleReviewSeverity.
func TestModelReviewSARIFAddsTheReviewSeverity(t *testing.T) {
	report := localreview.Report{Status: "findings", CIDisposition: "blocked", RunStatus: "succeeded", Findings: []localreview.ReportFinding{severityTestFinding("c", "Critical one", diagnostics.ReviewSeverityCritical)}}
	report.Findings[0].Rank = 1
	log, err := buildModelReviewSARIFWithContributors(report, nil, nil)
	if err != nil || len(log.Runs) != 1 || len(log.Runs[0].Results) != 1 {
		t.Fatalf("log=%+v err=%v", log, err)
	}
	result := log.Runs[0].Results[0]
	if result.Level != "error" || result.Properties.Severity != "error" || result.Properties.ReviewSeverity != "critical" {
		t.Fatalf("level=%s trestleSeverity=%s trestleReviewSeverity=%s", result.Level, result.Properties.Severity, result.Properties.ReviewSeverity)
	}
}

// Diagnostic-set SARIF names the recorded review severity, or for an earlier
// set the one its diagnostic severity derives, as model-review SARIF does.
func TestDiagnosticSetSARIFNamesTheReviewSeverity(t *testing.T) {
	plain, err := diagnostics.NewFinding(strings.Repeat("a", 64), strings.Repeat("b", 64), "Unchecked divisor", "Divide panics on zero.", diagnostics.SeverityError, "calc.go", 4, 6, []string{strings.Repeat("c", 64)})
	if err != nil {
		t.Fatal(err)
	}
	critical, err := plain.WithReviewSeverity(diagnostics.ReviewSeverityCritical)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		finding diagnostics.Finding
		want    string
	}{{plain, "high"}, {critical, "critical"}} {
		results, _, err := verifiedDiagnosticSARIFResults([]diagnostics.Finding{test.finding})
		if err != nil || len(results) != 1 || results[0].Level != "error" || results[0].Properties.ReviewSeverity != test.want || results[0].Properties.SeverityNote != nil {
			t.Fatalf("results=%+v err=%v, want %q", results, err, test.want)
		}
	}
	// A level a bound lowered is the one `trestle runs status` reports, with
	// the note.
	bounded, err := critical.WithSeverityBound(diagnostics.SeverityBoundNoImpactPath)
	if err != nil {
		t.Fatal(err)
	}
	results, _, err := verifiedDiagnosticSARIFResults([]diagnostics.Finding{bounded})
	if err != nil || len(results) != 1 || results[0].Level != "warning" || results[0].Properties.ReviewSeverity != "medium" ||
		results[0].Properties.SeverityNote == nil || *results[0].Properties.SeverityNote != (localreview.SeverityNote{From: "critical", To: "medium", Reason: "no_impact_path"}) {
		t.Fatalf("bounded results=%+v err=%v", results, err)
	}
}

// The terminal view names critical in bold red, apart from high.
func TestReviewViewSetsCriticalApart(t *testing.T) {
	initAsTerminal(t)
	initColorEnv(t, "xterm-256color", "")
	group := func(rank int, finding localreview.ReportFinding) localreview.MergedFinding {
		return localreview.MergedFinding{Finding: finding, Rank: rank, Contributors: []localreview.FindingContributor{{Identity: finding.Identity}}}
	}
	view := &reviewView{status: "findings", ci: "blocked", finished: true, ranked: []localreview.MergedFinding{
		group(1, severityTestFinding("c", "Critical one", diagnostics.ReviewSeverityCritical)),
		group(2, severityTestFinding("h", "High one", diagnostics.ReviewSeverityHigh)),
	}}
	var out bytes.Buffer
	view.render(newOutPrinter(context.Background(), &out), 4, localreview.RenderOptions{})
	if !strings.Contains(out.String(), "  1. \x1b[1;38;5;160mcritical\x1b[0m  Critical one\n") || !strings.Contains(out.String(), "  2. \x1b[38;5;160mhigh\x1b[0m  High one\n") {
		t.Fatalf("%q", out.String())
	}
}

// A review whose checker confirms a critical finding names it critical in
// text, Markdown and SARIF, and exits as a high finding does under every
// exit-code policy.
func TestModelReviewKeepsACriticalFinding(t *testing.T) {
	critical := newLocalModelFixture(t, localModelFixtureOptions{verificationMode: "critical"})
	high := newLocalModelFixture(t, localModelFixtureOptions{})
	text := runModelReviewOutput(t, critical, []string{"--format", "text"}, 4)
	requireInOrder(t, text, "confirmed findings (ranked): 1\n", "finding: critical Zero-valued caller now panics\n")
	markdown := runModelReviewOutput(t, critical, []string{"--format", "markdown"}, 4)
	requireInOrder(t, markdown, "### Confirmed findings\n\n1. **Critical: Zero-valued caller now panics**")
	log, _ := modelReviewSARIFRun(t, critical, 4)
	if got := log.Runs[0].Results[0]; got.Level != "error" || got.Properties["trestleSeverity"] != "error" || got.Properties["trestleReviewSeverity"] != "critical" {
		t.Fatalf("critical finding level=%q properties=%v", got.Level, got.Properties)
	}
	for _, policy := range []string{"default", "findings", "strict", "always-zero"} {
		codes := [2]int{}
		for index, f := range []*localModelFixture{critical, high} {
			var stdout, stderr bytes.Buffer
			codes[index] = run(modelReviewWithFlags(f.args, "--exit-code-policy", policy), &stdout, &stderr)
		}
		if codes[0] != codes[1] {
			t.Fatalf("%s: critical exits %d, high exits %d", policy, codes[0], codes[1])
		}
	}
}

// A critical finding of a version 9 set reaches the app as critical through
// the report.
func TestCriticalReachesTheAppThroughTheReport(t *testing.T) {
	scope, _ := audit.NewReviewScope("tenant", "repository", "run")
	plain, err := diagnostics.NewFinding(strings.Repeat("a", 64), strings.Repeat("b", 64), "Unchecked divisor", "Divide panics on zero.", diagnostics.SeverityError, "calc.go", 4, 6, []string{strings.Repeat("c", 64)})
	if err != nil {
		t.Fatal(err)
	}
	critical, err := plain.WithReviewSeverity(diagnostics.ReviewSeverityCritical)
	if err != nil {
		t.Fatal(err)
	}
	check, _ := diagnostics.NewDeterministicCheck("3f01f93e51003eb3a0deca04719a3957d6e367c97c33bdfea105174d95698092", strings.Repeat("8", 64), strings.Repeat("7", 64), diagnostics.CheckPassed, 1, 2, 1, 2, 0)
	set, err := diagnostics.NewSetWithDeterministicChecks(scope, strings.Repeat("d", 64), strings.Repeat("1", 40), strings.Repeat("e", 64), strings.Repeat("f", 64), 1, 0, 0, 1, 1, 0, nil, []diagnostics.DeterministicCheck{check}, []diagnostics.Finding{critical})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := diagnostics.EncodeSet(set)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := diagnostics.ParseSet(encoded)
	if err != nil || parsed.SchemaVersion() != 9 {
		t.Fatalf("parsed=%v", err)
	}
	finding := localreview.ReportFinding{Severity: parsed.Findings()[0].Severity(), ReviewSeverity: parsed.Findings()[0].ReviewSeverity()}
	if appSeverity(finding) != "critical" {
		t.Fatalf("app severity %s", appSeverity(finding))
	}
	log, err := buildDiagnosticSetSARIF(parsed)
	if err != nil || len(log.Runs) != 1 || len(log.Runs[0].Results) != 1 || log.Runs[0].Results[0].Level != "error" || log.Runs[0].Results[0].Properties.ReviewSeverity != "critical" {
		t.Fatalf("SARIF of a version 9 set: %+v %v", log, err)
	}
}

// A set merges a correctness finding in a test file, which the host lowered
// from critical to medium, with a low security finding on the same lines.
// The merged finding is security, so critical: it blocks CI and fails the
// findings exit policy.
func TestSetSecurityMergeBlocksAtItsMergedLevel(t *testing.T) {
	lowered := severityTestFinding("a", "Seed token is never checked", diagnostics.ReviewSeverityMedium)
	lowered.Path, lowered.SeverityNote = "seed_test.go", &localreview.SeverityNote{From: "critical", To: "medium", Reason: string(diagnostics.SeverityBoundTestFiles)}
	security := severityTestFinding("b", "Seed token is never checked", diagnostics.ReviewSeverityLow)
	security.Path, security.Category = "seed_test.go", "security"
	merged, duplicates := mergeVerifiedFindings([]string{"general", "security"}, [][]localreview.ReportFinding{{lowered}, {security}})
	if len(merged) != 1 || duplicates != 1 || merged[0].ReviewSeverity != "critical" || !merged[0].merged.Blocking() {
		t.Fatalf("merged = %+v", merged)
	}
	set := modelReviewSetWire{Status: "findings", CI: "blocked", Complete: true, Findings: merged,
		Members: []setMemberWire{{RunStatus: "succeeded", reportAvailable: true}, {RunStatus: "succeeded", reportAvailable: true}}}
	if code := set.exitCode(localreview.ExitPolicyFindings); code != 4 {
		t.Fatalf("findings exit = %d", code)
	}
}
