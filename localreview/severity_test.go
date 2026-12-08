package localreview

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/controlplane"
	"github.com/georgejieh/open-trestle/diagnostics"
	publicationhandler "github.com/georgejieh/open-trestle/handlers/publication"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/runtimecatalog"
)

func TestSeverityNoteText(t *testing.T) {
	note := &SeverityNote{From: "high", To: "medium", Reason: string(diagnostics.SeverityBoundTestFiles)}
	if got := SeverityNoteText(note); got != "the host lowered the level from high to medium: the finding is in a test file" {
		t.Fatalf("note text = %q", got)
	}
	if SeverityNoteText(nil) != "" {
		t.Fatal("no note has text")
	}
	bounded := setOfFinding(t, diagnostics.ReviewSeverityHigh, "calc_test.go", diagnostics.SeverityBoundTestFiles).Findings()[0]
	if got := SeverityNoteOf(bounded); got == nil || *got != *note {
		t.Fatalf("note of a bounded finding = %+v", got)
	}
	if SeverityNoteOf(setOfFinding(t, diagnostics.ReviewSeverityHigh, "calc.go", "").Findings()[0]) != nil {
		t.Fatal("an unbounded finding has a note")
	}
}

// reportedSeverities returns the diagnostic severity of the level each
// finding is reported at.
func reportedSeverities(findings []diagnostics.Finding) []diagnostics.Severity {
	severities := make([]diagnostics.Severity, len(findings))
	for index, finding := range findings {
		severities[index] = finding.ReportedSeverity()
	}
	return severities
}

// boundedResult is a result whose one high correctness finding is in a test
// file, which the set bounds to medium, with its severity record.
func boundedResult(t *testing.T) Result {
	t.Helper()
	return resultOfFinding(t, diagnostics.ReviewSeverityHigh, "calc_test.go", diagnostics.SeverityBoundTestFiles)
}

func resultOfFinding(t *testing.T, level diagnostics.ReviewSeverity, path string, bound diagnostics.SeverityBound) Result {
	t.Helper()
	set := setOfFinding(t, level, path, bound)
	finding := set.Findings()[0]
	record := findingSeverityWire{FindingIdentity: finding.SourceIdentity(), Proposed: "critical", Reason: "Every caller is a test."}
	guidance := findingGuidanceWire{FindingIdentity: finding.SourceIdentity(), Category: "correctness"}
	return Result{wire: resultWire{Status: "findings", RunStatus: "succeeded", CI: "blocked", Guidance: []findingGuidanceWire{guidance}, FindingSeverity: []findingSeverityWire{record}}, diagnostics: set, valid: true}
}

// setOfFinding is a version 9 set of one finding at the level, with the
// bound, if any, that lowered it.
func setOfFinding(t *testing.T, level diagnostics.ReviewSeverity, path string, bound diagnostics.SeverityBound) diagnostics.Set {
	t.Helper()
	from := leveledDiagnostics(t, level)
	plain, err := diagnostics.NewFinding(strings.Repeat("a", 64), strings.Repeat("b", 64), "Unchecked divisor", "Divide panics on a zero divisor.", level.Severity(), path, 4, 6, []string{strings.Repeat("c", 64)})
	if err != nil {
		t.Fatal(err)
	}
	finding, err := plain.WithReviewSeverity(level)
	if err == nil && bound != "" {
		finding, err = finding.WithSeverityBound(bound)
	}
	if err != nil {
		t.Fatal(err)
	}
	set, err := diagnostics.NewSetWithDeterministicChecks(from.Scope(), from.SnapshotIdentity(), from.HeadRevision(), from.VerifiedSetIdentity(), from.VerificationContextIdentity(), 1, 0, 0, 1, 1, 0, nil, from.DeterministicChecks(), []diagnostics.Finding{finding})
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// The report gives a bounded finding the reported level and the note, and
// keeps the proposed level and the checker's reason; text and Markdown show
// the note, and the lowered level is the one that blocks.
func TestReportAppliesTheHostBound(t *testing.T) {
	result := boundedResult(t)
	report, err := result.Report()
	if err != nil || len(report.Findings) != 1 {
		t.Fatalf("report = %+v, %v", report, err)
	}
	finding := report.Findings[0]
	if finding.Level() != diagnostics.ReviewSeverityMedium || finding.Severity != diagnostics.SeverityWarning || finding.SeverityNote == nil || finding.SeverityNote.From != "high" || finding.ProposedSeverity != "critical" || finding.SeverityReason != "Every caller is a test." {
		t.Fatalf("finding = %+v", finding)
	}
	note := "the host lowered the level from high to medium: the finding is in a test file"
	var text, markdown bytes.Buffer
	if err := RenderResult(&text, result); err != nil {
		t.Fatal(err)
	}
	if err := RenderResultMarkdown(&markdown, result, RenderOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text.String(), "finding: medium Unchecked divisor\n") || !strings.Contains(text.String(), "severity note: "+note+"\n") {
		t.Fatalf("text:\n%s", text.String())
	}
	if !strings.Contains(markdown.String(), "   Severity: "+MarkdownText(note)+".\n") {
		t.Fatalf("markdown:\n%s", markdown.String())
	}
	// The reported medium blocks CI, but only high and critical fail the
	// findings exit policy, which the checker's high would have.
	if severities := reportedSeverities(result.diagnostics.Findings()); len(severities) != 1 || !BlocksCI(severities[0], false) {
		t.Fatalf("an introduced medium finding does not block CI: %v", severities)
	}
	if result.hasBlockingFinding() {
		t.Fatal("a high finding lowered to medium still fails the findings exit policy")
	}
	lowered := setOfFinding(t, diagnostics.ReviewSeverityHigh, "docs/guide.md", diagnostics.SeverityBoundDocumentationFiles)
	if severities := reportedSeverities(lowered.Findings()); len(severities) != 1 || severities[0] != diagnostics.SeverityInformation || BlocksCI(severities[0], false) {
		t.Fatalf("a high finding lowered to low still blocks CI: %v", severities)
	}
}

// A record must bind a diagnostic finding.
func TestReportRefusesAnUnboundSeverityRecord(t *testing.T) {
	result := boundedResult(t)
	result.wire.FindingSeverity[0].FindingIdentity = strings.Repeat("9", 64)
	if _, err := result.Report(); err == nil {
		t.Fatal("a severity record of no finding was accepted")
	}
}

func TestValidFindingSeverity(t *testing.T) {
	result := boundedResult(t)
	set, records, guidance := result.diagnostics, result.wire.FindingSeverity, result.wire.Guidance
	if !validFindingSeverity(records, set, guidance) {
		t.Fatal("a valid record was refused")
	}
	if validFindingSeverity(nil, set, guidance) {
		t.Fatal("a bound without the records it derives from was accepted")
	}
	// A finding of unknown category, which has no guidance, or a security
	// finding gets no file bound.
	if validFindingSeverity(records, set, nil) {
		t.Fatal("a file bound was accepted for a finding of unknown category")
	}
	if validFindingSeverity(records, set, []findingGuidanceWire{{FindingIdentity: records[0].FindingIdentity, Category: "security"}}) {
		t.Fatal("a security finding in a test file was lowered")
	}
	// Import checks a bound against the record, not against the file rules,
	// so a result written under other rules still imports.
	unbounded := setOfFinding(t, diagnostics.ReviewSeverityHigh, "calc_test.go", "")
	if !validFindingSeverity(records, unbounded, guidance) || !validFindingSeverity(records, unbounded, nil) || !validFindingSeverity(nil, unbounded, guidance) {
		t.Fatal("an unbounded finding, of known or unknown category or without records, was refused")
	}
	withoutImpact := []findingSeverityWire{records[0]}
	withoutImpact[0].NoImpactPath = true
	if validFindingSeverity(withoutImpact, unbounded, guidance) {
		t.Fatal("a high finding whose checker showed no path to impact was left standing")
	}
	if !validFindingSeverity(withoutImpact, set, guidance) {
		t.Fatal("a test file bound beside the no-impact flag was refused")
	}
	noImpact := setOfFinding(t, diagnostics.ReviewSeverityHigh, "calc.go", diagnostics.SeverityBoundNoImpactPath)
	if !validFindingSeverity(withoutImpact, noImpact, nil) || validFindingSeverity(records, noImpact, guidance) {
		t.Fatal("the no-impact bound does not follow the record's flag")
	}
	for name, change := range map[string]func(*findingSeverityWire){
		"proposed":           func(record *findingSeverityWire) { record.Proposed = "severe" },
		"blank reason":       func(record *findingSeverityWire) { record.Reason = " " },
		"flag, no reason":    func(record *findingSeverityWire) { record.Reason, record.NoImpactPath = "", true },
		"other identity":     func(record *findingSeverityWire) { record.FindingIdentity = strings.Repeat("9", 64) },
		"long reason":        func(record *findingSeverityWire) { record.Reason = strings.Repeat("x", 513) },
		"reason with null":   func(record *findingSeverityWire) { record.Reason = "a\x00b" },
		"reason with format": func(record *findingSeverityWire) { record.Reason = "a\u200bb" },
	} {
		t.Run(name, func(t *testing.T) {
			changed := []findingSeverityWire{records[0]}
			change(&changed[0])
			if validFindingSeverity(changed, set, guidance) {
				t.Fatalf("%s change was accepted", name)
			}
		})
	}
	if validFindingSeverity([]findingSeverityWire{}, set, guidance) || validFindingSeverity(append(records, records[0]), set, guidance) {
		t.Fatal("an empty or longer list was accepted")
	}
}

// A merged finding takes the highest reported level among its members and
// names that member as its source: here a high finding over a critical one
// the host lowered to medium.
func TestMergedFindingTakesTheHighestLevel(t *testing.T) {
	bounded := leveledFixture("a", zeroGuardTitle, zeroGuardClaim, diagnostics.ReviewSeverityMedium, "calc.go", 4, 6, "correctness", "hunk-1", "hunk-2")
	bounded.SeverityNote = &SeverityNote{From: "critical", To: "medium", Reason: string(diagnostics.SeverityBoundNoImpactPath)}
	high := leveledFixture("b", zeroGuardTitle, zeroGuardClaim, diagnostics.ReviewSeverityHigh, "calc.go", 4, 6, "correctness")
	merged := DeduplicateFindings([]FindingOrigin{{Label: "general", Findings: []ReportFinding{bounded}}, {Label: "bug_hunter", Findings: []ReportFinding{high}}})
	if len(merged) != 1 || merged[0].Finding.Level() != diagnostics.ReviewSeverityHigh || merged[0].Finding.SeverityNote != nil {
		t.Fatalf("merged = %+v", merged)
	}
	if source := merged[0].LevelSource(); source.Identity != "b" || source.Origin != "bug_hunter" {
		t.Fatalf("level source = %+v", source)
	}
}

// A merged defect with a security member is security, which no file bound
// lowers: a critical correctness finding in a test file that the host
// lowered to medium is critical again, and the merged finding takes its
// level although the security member represents it.
func TestSecurityMergeBoundsItsMembersAgain(t *testing.T) {
	lowered := leveledFixture("a", zeroGuardTitle, zeroGuardClaim, diagnostics.ReviewSeverityMedium, "seed_test.go", 4, 6, "correctness", "hunk-1", "hunk-2")
	lowered.SeverityNote = &SeverityNote{From: "critical", To: "medium", Reason: string(diagnostics.SeverityBoundTestFiles)}
	security := leveledFixture("b", zeroGuardTitle, zeroGuardClaim, diagnostics.ReviewSeverityLow, "seed_test.go", 4, 6, "security")
	merged := DeduplicateFindings([]FindingOrigin{{Label: "general", Findings: []ReportFinding{lowered}}, {Label: "security", Findings: []ReportFinding{security}}})
	if len(merged) != 1 || merged[0].Finding.Category != "security" {
		t.Fatalf("merged = %+v", merged)
	}
	group := merged[0]
	if group.Finding.Level() != diagnostics.ReviewSeverityCritical || group.Finding.Severity != diagnostics.SeverityError || group.Finding.SeverityNote != nil || group.LevelSource().Identity != "a" {
		t.Fatalf("merged finding = %+v, level source %+v", group.Finding, group.LevelSource())
	}
	// A bound the checker's own answer gives still holds.
	lowered.SeverityNote.Reason, lowered.noImpactPath = string(diagnostics.SeverityBoundNoImpactPath), true
	merged = DeduplicateFindings([]FindingOrigin{{Label: "general", Findings: []ReportFinding{lowered}}, {Label: "security", Findings: []ReportFinding{security}}})
	if len(merged) != 1 || merged[0].Finding.Level() != diagnostics.ReviewSeverityMedium || merged[0].Finding.SeverityNote == nil || merged[0].Finding.SeverityNote.Reason != string(diagnostics.SeverityBoundNoImpactPath) {
		t.Fatalf("merged = %+v", merged)
	}
}

// The checker's own level replaces the finder's, which the result keeps as
// the proposed level, and a level with no path to impact is reported at
// medium with a note that the diagnostic set records. Both read back.
func TestRunRecordsTheCheckersLevel(t *testing.T) {
	for _, test := range []struct {
		mode  string
		level diagnostics.ReviewSeverity
		note  bool
	}{
		{"v3_impact", diagnostics.ReviewSeverityMedium, false},
		{"v3_no_impact", diagnostics.ReviewSeverityMedium, true},
	} {
		t.Run(test.mode, func(t *testing.T) {
			result := tokenResultRun(t, "severity-"+test.mode, rmModelFixtureOptions{verificationMode: test.mode})
			records := result.wire.FindingSeverity
			if len(records) != 1 || records[0].Proposed != "high" || records[0].Reason == "" || records[0].NoImpactPath != test.note {
				t.Fatalf("records = %+v", records)
			}
			if bound := result.diagnostics.Findings()[0].SeverityBound(); test.note != (bound == diagnostics.SeverityBoundNoImpactPath) || !test.note && bound != "" {
				t.Fatalf("bound = %q", bound)
			}
			encoded, err := EncodeResult(result)
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := ParseCompletedResult(encoded)
			if err != nil {
				t.Fatalf("the result does not read back: %v", err)
			}
			report, err := parsed.Report()
			if err != nil || len(report.Findings) != 1 || report.Findings[0].Level() != test.level || report.Findings[0].ProposedSeverity != "high" || (report.Findings[0].SeverityNote != nil) != test.note {
				t.Fatalf("report = %+v, %v", report.Findings, err)
			}
			if test.note && report.Findings[0].SeverityNote.From != "critical" {
				t.Fatalf("note = %+v", report.Findings[0].SeverityNote)
			}
			var wire map[string]json.RawMessage
			if err := json.Unmarshal(encoded, &wire); err != nil || wire["finding_severity"] == nil {
				t.Fatalf("finding_severity is not in the JSON result: %v", err)
			}
		})
	}
}

// A result recorded before severity records loads and reports the level
// its diagnostic set records, with no note.
func TestOlderResultWithoutSeverityRecordsLoads(t *testing.T) {
	result := tokenResultRun(t, "severity-older", rmModelFixtureOptions{})
	result.wire.FindingSeverity = nil
	encoded, err := EncodeResult(result)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte("finding_severity")) {
		t.Fatal("an empty record list was written")
	}
	parsed, err := ParseCompletedResult(encoded)
	if err != nil {
		t.Fatalf("an older result does not read back: %v", err)
	}
	report, err := parsed.Report()
	if err != nil || len(report.Findings) != 1 || report.Findings[0].Level() != diagnostics.ReviewSeverityHigh || report.Findings[0].SeverityNote != nil || report.Findings[0].ProposedSeverity != "" {
		t.Fatalf("report = %+v, %v", report.Findings, err)
	}
	var text bytes.Buffer
	if err := RenderResult(&text, parsed); err != nil || strings.Contains(text.String(), "severity note") {
		t.Fatalf("text:\n%s (%v)", text.String(), err)
	}
}

// When the bounds lower every finding to low, the judged run is advisory,
// and a high finding the bounds leave keeps it blocked.
func TestBoundsThatLowerEveryFindingMakeTheRunAdvisory(t *testing.T) {
	judged, err := judgeResult(resultOfFinding(t, diagnostics.ReviewSeverityHigh, "docs/guide.md", diagnostics.SeverityBoundDocumentationFiles), changeLines{}, nil)
	if err != nil || judged.wire.CI != "inconclusive" {
		t.Fatalf("lowered to low: ci=%s (%v)", judged.wire.CI, err)
	}
	judged, err = judgeResult(resultOfFinding(t, diagnostics.ReviewSeverityHigh, "calc.go", ""), changeLines{}, nil)
	if err != nil || judged.wire.CI != "blocked" {
		t.Fatalf("high: ci=%s (%v)", judged.wire.CI, err)
	}
}

// savedBoundedResult is a saved version 6 result of the correctness
// findings, ranked by the paths, with their severity records and ci.
func savedBoundedResult(t *testing.T, name, ci string, findings []diagnostics.Finding, paths ...string) []byte {
	t.Helper()
	saved := rankedResultWith(t, tokenResultRun(t, name, rmModelFixtureOptions{}), findings, paths...)
	var wire resultWire
	if err := json.Unmarshal(saved, &wire); err != nil {
		t.Fatal(err)
	}
	set, err := diagnostics.ParseSet(wire.Diagnostics)
	if err != nil {
		t.Fatal(err)
	}
	for _, finding := range set.Findings() {
		wire.Guidance = append(wire.Guidance, findingGuidanceWire{FindingIdentity: finding.SourceIdentity(), Category: "correctness"})
		wire.FindingSeverity = append(wire.FindingSeverity, findingSeverityWire{FindingIdentity: finding.SourceIdentity(), Proposed: "high"})
	}
	wire.CI = ci
	encoded, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	return append(encoded, '\n')
}

func boundedFinding(t *testing.T, identity string, level diagnostics.ReviewSeverity, path string, bound diagnostics.SeverityBound) diagnostics.Finding {
	t.Helper()
	plain, err := diagnostics.NewFinding(strings.Repeat(identity, 64), strings.Repeat(identity, 64), "Unchecked divisor in "+path, "Divide panics on a zero divisor.", level.Severity(), path, 4, 6, []string{strings.Repeat("c", 64)})
	if err != nil {
		t.Fatal(err)
	}
	finding, err := plain.WithReviewSeverity(level)
	if err == nil && bound != "" {
		finding, err = finding.WithSeverityBound(bound)
	}
	if err != nil {
		t.Fatal(err)
	}
	return finding
}

// A saved result whose bounds lower every finding to low reads back only as
// inconclusive, never as blocked.
func TestImportRefusesBlockedWhenBoundsLowerEveryFinding(t *testing.T) {
	findings := []diagnostics.Finding{boundedFinding(t, "a", diagnostics.ReviewSeverityHigh, "docs/guide.md", diagnostics.SeverityBoundDocumentationFiles)}
	if _, err := ParseCompletedResult(savedBoundedResult(t, "bounded-low", "inconclusive", findings, "docs/guide.md")); err != nil {
		t.Fatalf("the advisory result does not read back: %v", err)
	}
	if _, err := ParseCompletedResult(savedBoundedResult(t, "bounded-blocked", "blocked", findings, "docs/guide.md")); err == nil {
		t.Fatal("a blocked result whose findings are all lowered to low read back")
	}
}

// The risk rating and an ignore read the reported level: a high finding the
// host lowered to medium rates medium, and ignoring the only finding the
// bounds leave blocking makes the run advisory.
func TestRiskAndIgnoresReadTheReportedLevel(t *testing.T) {
	report, err := boundedResult(t).Report()
	if err != nil {
		t.Fatal(err)
	}
	if reason, ok := blockingReason(report.Ranked); !ok || reason.Level != RiskMedium {
		t.Fatalf("risk reason = %+v", reason)
	}
	findings := []diagnostics.Finding{
		boundedFinding(t, "a", diagnostics.ReviewSeverityHigh, "calc.go", ""),
		boundedFinding(t, "b", diagnostics.ReviewSeverityHigh, "docs/guide.md", diagnostics.SeverityBoundDocumentationFiles),
	}
	result, err := ParseCompletedResult(savedBoundedResult(t, "bounded-ignore", "blocked", findings, "calc.go", "docs/guide.md"))
	if err != nil {
		t.Fatalf("the result does not read back: %v", err)
	}
	report, err = result.Report()
	if err != nil || len(report.Ranked) != 2 || report.Ranked[1].Finding.Level() != diagnostics.ReviewSeverityLow {
		t.Fatalf("report = %+v (%v)", report.Ranked, err)
	}
	identity := report.Ranked[0].Finding.Identity
	ignored := WithIgnoredFindings(result, map[string]string{identity: "F-3f9a2c71b0d4"}, map[string]string{identity: "test fixture, never deployed"})
	if ignored.CIDisposition() != "inconclusive" {
		t.Fatalf("ci=%s", ignored.CIDisposition())
	}
}

// securityPairResult is a judged run with two findings of one defect on the
// same lines of path: a correctness finding the checker found critical,
// which the bound lowers, and a low security finding. They merge into a
// security finding, which no file bound lowers, so it is critical.
func securityPairResult(t *testing.T, path string, bound diagnostics.SeverityBound) Result {
	t.Helper()
	base := tokenResultRun(t, "security-pair", rmModelFixtureOptions{})
	findings := []diagnostics.Finding{
		boundedFinding(t, "a", diagnostics.ReviewSeverityCritical, path, bound),
		boundedFinding(t, "b", diagnostics.ReviewSeverityLow, path, ""),
	}
	from := base.diagnostics
	set, err := diagnostics.NewSetWithDeterministicChecks(from.Scope(), from.SnapshotIdentity(), from.HeadRevision(), from.VerifiedSetIdentity(), from.VerificationContextIdentity(), 2, 0, 0, from.SourceAnalyzedCount(), from.SourceSelectedCount(), from.SourceOmittedCount(), from.OmissionSummaries(), from.DeterministicChecks(), findings)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := diagnostics.EncodeSet(set)
	if err != nil {
		t.Fatal(err)
	}
	wire := base.wire
	wire.Diagnostics, wire.CandidateIDs = encoded, []string{fmt.Sprintf("%064x", 1), fmt.Sprintf("%064x", 2)}
	wire.Status, wire.CI = localReadinessDisposition(2, set.SourceOmittedCount(), 0)
	wire.Guidance, wire.FindingSeverity, wire.Rank, wire.PreExisting, wire.UnprovenOrigin, wire.Anchors = nil, nil, nil, nil, nil, nil
	wire.Walkthrough, wire.CheckRegressions, wire.ModelWrittenChecks = nil, nil, nil
	for _, finding := range set.Findings() {
		category := "correctness"
		if finding.SourceIdentity() == strings.Repeat("b", 64) {
			category = "security"
		}
		wire.Guidance = append(wire.Guidance, findingGuidanceWire{FindingIdentity: finding.SourceIdentity(), Category: category})
		wire.FindingSeverity = append(wire.FindingSeverity, findingSeverityWire{FindingIdentity: finding.SourceIdentity(), Proposed: "high"})
	}
	judged, err := judgeResult(Result{wire: wire, diagnostics: set, valid: true}, changeLines{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return judged
}

// CI and the exit code read the merged finding, as the review set does: a
// security merge that lifts a lowered member back to critical blocks and
// fails the findings exit policy, here and after an import, and a result
// that claims the run was advisory does not import.
func TestSecurityMergeBlocksAtItsMergedLevel(t *testing.T) {
	for _, test := range []struct {
		path  string
		bound diagnostics.SeverityBound
	}{
		{"seed_test.go", diagnostics.SeverityBoundTestFiles},
		{"docs/guide.md", diagnostics.SeverityBoundDocumentationFiles},
	} {
		t.Run(test.path, func(t *testing.T) {
			judged := securityPairResult(t, test.path, test.bound)
			report, err := judged.Report()
			if err != nil || len(report.Ranked) != 1 || report.Ranked[0].Finding.Level() != diagnostics.ReviewSeverityCritical || report.Ranked[0].Finding.Category != "security" {
				t.Fatalf("ranked = %+v (%v)", report.Ranked, err)
			}
			if judged.CIDisposition() != "blocked" || judged.ExitCodeFor(ExitPolicyFindings) != 4 {
				t.Fatalf("ci=%s findings exit=%d", judged.CIDisposition(), judged.ExitCodeFor(ExitPolicyFindings))
			}
			encoded, err := EncodeResult(judged)
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := ParseCompletedResult(encoded)
			if err != nil || parsed.CIDisposition() != "blocked" || parsed.ExitCodeFor(ExitPolicyFindings) != 4 {
				t.Fatalf("imported: %v", err)
			}
			var wire resultWire
			if err := json.Unmarshal(encoded, &wire); err != nil {
				t.Fatal(err)
			}
			wire.CI = "inconclusive"
			relaxed, err := json.Marshal(wire)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ParseCompletedResult(append(relaxed, '\n')); err == nil {
				t.Fatal("a result that relaxed the merged finding imported")
			}
		})
	}
}

// A result written under other file rules imports with the bound it records:
// here a test file bound on a name the current rules leave standing.
func TestImportKeepsABoundOtherRulesGave(t *testing.T) {
	findings := []diagnostics.Finding{boundedFinding(t, "a", diagnostics.ReviewSeverityHigh, "tests/test_api.py", diagnostics.SeverityBoundTestFiles)}
	parsed, err := ParseCompletedResult(savedBoundedResult(t, "bounded-other-rules", "blocked", findings, "tests/test_api.py"))
	if err != nil {
		t.Fatalf("the result does not read back: %v", err)
	}
	report, err := parsed.Report()
	if err != nil || report.Findings[0].Level() != diagnostics.ReviewSeverityMedium || report.Findings[0].SeverityNote == nil || report.Findings[0].SeverityNote.Reason != string(diagnostics.SeverityBoundTestFiles) {
		t.Fatalf("report = %+v (%v)", report.Findings, err)
	}
}

// A correctness finding in a test file imports with its bound, and the same
// result with the finding's category changed to security, which no file
// bound lowers, does not.
func TestImportChecksTheBoundAgainstTheCategory(t *testing.T) {
	findings := []diagnostics.Finding{boundedFinding(t, "a", diagnostics.ReviewSeverityHigh, "calc_test.go", diagnostics.SeverityBoundTestFiles)}
	saved := savedBoundedResult(t, "bounded-category", "blocked", findings, "calc_test.go")
	parsed, err := ParseCompletedResult(saved)
	if err != nil {
		t.Fatalf("the result does not read back: %v", err)
	}
	if report, err := parsed.Report(); err != nil || report.Findings[0].Level() != diagnostics.ReviewSeverityMedium || report.Findings[0].SeverityNote == nil {
		t.Fatalf("report = %+v (%v)", report.Findings, err)
	}
	var wire resultWire
	if err := json.Unmarshal(saved, &wire); err != nil {
		t.Fatal(err)
	}
	wire.Guidance[0].Category = "security"
	changed, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseCompletedResult(append(changed, '\n')); err == nil {
		t.Fatal("a security finding with a test file bound imported")
	}
}

// unboundedSet is the set as a run stored it before bounds were recorded:
// the same findings at the checker's levels, without bounds.
func unboundedSet(t *testing.T, set diagnostics.Set) diagnostics.Set {
	t.Helper()
	var findings []diagnostics.Finding
	for _, finding := range set.Findings() {
		plain, err := diagnostics.NewFinding(finding.SourceIdentity(), finding.Fingerprint(), finding.Title(), finding.Message(), finding.Severity(), finding.Path(), finding.StartLine(), finding.EndLine(), finding.EvidenceIDs())
		if err == nil {
			plain, err = plain.WithReviewSeverity(finding.ReviewSeverity())
		}
		if err != nil {
			t.Fatal(err)
		}
		findings = append(findings, plain)
	}
	unbounded, err := diagnostics.NewSetWithDeterministicChecks(set.Scope(), set.SnapshotIdentity(), set.HeadRevision(), set.VerifiedSetIdentity(), set.VerificationContextIdentity(), set.CandidateCount(), set.RejectedCount(), set.InconclusiveCount(), set.SourceAnalyzedCount(), set.SourceSelectedCount(), set.SourceOmittedCount(), set.OmissionSummaries(), set.DeterministicChecks(), findings)
	if err != nil {
		t.Fatal(err)
	}
	return unbounded
}

// retryReadiness replays a finished run in a new journal with each task's
// recorded output, runs the readiness task again against store, as a retry
// after a failed attempt would, and returns the run's terminal state.
func retryReadiness(t *testing.T, s *Session, prepared runtimecatalog.PreparedReviewRun, store diagnostics.Store) controlplane.ReviewRunState {
	t.Helper()
	ctx := context.Background()
	plan := prepared.Plan()
	_, finished, err := s.coordinator.Resume(ctx, plan.Scope())
	if err != nil {
		t.Fatal(err)
	}
	journal := controlplane.NewMemoryRunJournal()
	coordinator, err := controlplane.NewCoordinator(journal)
	if err != nil {
		t.Fatal(err)
	}
	at := s.options.Clock.Now()
	if _, err := coordinator.Open(ctx, plan, at); err != nil {
		t.Fatal(err)
	}
	scanner := review.PublicationContentScanner(review.NewFixedPublicationContentScanner(s.options.Scanner))
	if provider, ok := s.options.GenerationSanitizer.(interface {
		PublicationContentScanner() review.PublicationContentScanner
	}); ok {
		scanner = provider.PublicationContentScanner()
	}
	// Tasks are claimed as their dependencies finish, whatever the plan order.
	pending := plan.Tasks()
	for stalled := 0; len(pending) > 0; {
		if stalled > len(pending) {
			t.Fatalf("none of the %d tasks left can be claimed", len(pending))
		}
		at = at.Add(time.Millisecond)
		state, err := coordinator.Advance(ctx, plan, at)
		if err != nil {
			t.Fatal(err)
		}
		task := pending[0]
		pending = pending[1:]
		lease, claimed, err := coordinator.ClaimTask(ctx, plan, task.Key(), task.HandlerIdentity(), "worker", at)
		if err != nil {
			t.Fatalf("claim %s: %v", task.Key(), err)
		}
		if !claimed {
			pending = append(pending, task)
			stalled++
			continue
		}
		stalled = 0
		var completion controlplane.TaskCompletion
		if task.Key() == "readiness" {
			dependencies, err := controlplane.TaskDependencyOutputsFromState(state, task)
			if err != nil {
				t.Fatal(err)
			}
			request, err := controlplane.NewTaskExecutionRequestWithDependencies(plan, task, lease, dependencies)
			if err != nil {
				t.Fatal(err)
			}
			handler, err := publicationhandler.NewReadinessHandler(s.store, store, s.options.Clock, s.options.Policy.ReviewPolicyIdentity(), s.options.Policy.Publication(), scanner)
			if err != nil || handler.HandlerIdentity() != task.HandlerIdentity() {
				t.Fatalf("readiness handler: %v", err)
			}
			completion = handler.Execute(ctx, request)
		} else {
			original, ok := finished.Task(task.Key())
			if !ok {
				t.Fatalf("no recorded %s", task.Key())
			}
			if completion, err = controlplane.NewTaskSuccess(original.OutputIdentity()); err != nil {
				t.Fatal(err)
			}
		}
		if completion.Status() != controlplane.TaskCompletionSucceeded {
			t.Fatalf("%s: %s", task.Key(), completion.Failure())
		}
		at = at.Add(time.Millisecond)
		if _, err := coordinator.CompleteTask(ctx, plan, lease, completion, at); err != nil {
			t.Fatal(err)
		}
	}
	finalizer, err := controlplane.NewRunFinalizer(journal)
	if err != nil {
		t.Fatal(err)
	}
	terminal, _, err := finalizer.ReconcileRun(ctx, plan.Scope(), at.Add(time.Millisecond))
	if err != nil || terminal.Status() != controlplane.ReviewRunSucceeded {
		t.Fatalf("terminal=%s err=%v", terminal.Status(), err)
	}
	return terminal
}

// readinessPayload is the readiness result a run state records.
func readinessPayload(t *testing.T, s *Session, prepared runtimecatalog.PreparedReviewRun, state controlplane.ReviewRunState) []byte {
	t.Helper()
	task, ok := state.Task("readiness")
	if !ok {
		t.Fatal("no readiness task")
	}
	stored, err := s.store.Get(context.Background(), prepared.Plan().Scope(), task.OutputIdentity(), s.options.Clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	return stored.Payload()
}

// A retry that keeps the set an earlier attempt stored before bounds selects
// for publication at the checker's level the kept set holds, writes no
// severity records, and its result imports at that level.
func TestRetryThatKeepsAnUnboundedSetImports(t *testing.T) {
	f := newRmModelFixture(t, rmModelFixtureOptions{verificationMode: "v3_no_impact"})
	options := rmOptions(t, f, rmNewClock())
	options.ArtifactCapacity = 1024
	s, err := NewSession(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rmClose(t, s) })
	prepared := rmPrepare(t, s, f, "token-result-severity-retry")
	fresh, err := s.Run(context.Background(), prepared)
	if err != nil || fresh.diagnostics.Findings()[0].SeverityBound() != diagnostics.SeverityBoundNoImpactPath {
		t.Fatalf("fresh run: %v", err)
	}
	_, state, err := s.coordinator.Resume(context.Background(), prepared.Plan().Scope())
	if err != nil {
		t.Fatal(err)
	}
	var recorded struct {
		SeverityBounds map[string]diagnostics.SeverityBound `json:"severity_bounds"`
	}
	if err := json.Unmarshal(readinessPayload(t, s, prepared, state), &recorded); err != nil || len(recorded.SeverityBounds) != 1 || !maps.Equal(recorded.SeverityBounds, fresh.diagnostics.SeverityBounds()) {
		t.Fatalf("fresh readiness bounds = %v, set bounds = %v (%v)", recorded.SeverityBounds, fresh.diagnostics.SeverityBounds(), err)
	}
	earlier := unboundedSet(t, fresh.diagnostics)
	store := diagnostics.NewMemoryStore()
	if _, err := store.PutDiagnosticSet(context.Background(), earlier); err != nil {
		t.Fatal(err)
	}
	retried := retryReadiness(t, s, prepared, store)
	if payload := readinessPayload(t, s, prepared, retried); bytes.Contains(payload, []byte("severity_bounds")) {
		t.Fatalf("the retry selected with bounds its kept set does not record: %s", payload)
	}
	s.diagnostics = store
	if _, err := s.readResult(context.Background(), prepared, state); err == nil {
		t.Fatal("a readiness with bounds read back beside a set without them")
	}
	kept, err := s.readResult(context.Background(), prepared, retried)
	if err != nil || kept.diagnostics.Identity() != earlier.Identity() || kept.wire.FindingSeverity != nil {
		t.Fatalf("kept: records=%+v (%v)", kept.wire.FindingSeverity, err)
	}
	encoded, err := EncodeResult(kept)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseCompletedResult(encoded)
	if err != nil {
		t.Fatalf("the retried result does not import: %v", err)
	}
	report, err := parsed.Report()
	if err != nil || report.Findings[0].Level() != diagnostics.ReviewSeverityCritical || report.Findings[0].SeverityNote != nil {
		t.Fatalf("report = %+v (%v)", report.Findings, err)
	}
}

// The Python scorer reads testdata/finding-severity-wire.json as a result a
// run writes. It must keep that shape: the keys of a lowered diagnostic
// finding and of its severity record, and the levels and bound of a finding
// whose checker showed no path to impact.
func TestScorerFixtureHasTheResultShape(t *testing.T) {
	type shape struct {
		Diagnostics struct {
			Findings []map[string]any `json:"findings"`
		} `json:"diagnostics"`
		Severity []map[string]any `json:"finding_severity"`
	}
	encoded, err := EncodeResult(tokenResultRun(t, "severity-fixture", rmModelFixtureOptions{verificationMode: "v3_no_impact"}))
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/finding-severity-wire.json")
	if err != nil {
		t.Fatal(err)
	}
	var written, kept shape
	if json.Unmarshal(encoded, &written) != nil || json.Unmarshal(fixture, &kept) != nil || len(written.Diagnostics.Findings) != 1 || len(kept.Diagnostics.Findings) != 1 || len(written.Severity) != 1 || len(kept.Severity) != 1 {
		t.Fatalf("written:\n%s", encoded)
	}
	keys := func(value map[string]any) []string { return slices.Sorted(maps.Keys(value)) }
	for _, pair := range [][2]map[string]any{{written.Diagnostics.Findings[0], kept.Diagnostics.Findings[0]}, {written.Severity[0], kept.Severity[0]}} {
		if !slices.Equal(keys(pair[0]), keys(pair[1])) {
			t.Fatalf("keys %v, the fixture has %v", keys(pair[0]), keys(pair[1]))
		}
	}
	for _, key := range []string{"severity", "review_severity", "reported_severity", "severity_bound"} {
		if written.Diagnostics.Findings[0][key] != kept.Diagnostics.Findings[0][key] {
			t.Fatalf("%s is %v, the fixture has %v", key, written.Diagnostics.Findings[0][key], kept.Diagnostics.Findings[0][key])
		}
	}
	for _, key := range []string{"proposed", "no_impact_path"} {
		if written.Severity[0][key] != kept.Severity[0][key] {
			t.Fatalf("record %s is %v, the fixture has %v", key, written.Severity[0][key], kept.Severity[0][key])
		}
	}
}
