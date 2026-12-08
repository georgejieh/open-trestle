package localreview

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/audit"
	"github.com/georgejieh/open-trestle/diagnostics"
)

func leveledFixture(identity, title, claim string, level diagnostics.ReviewSeverity, path string, start, end uint32, category string, evidence ...string) ReportFinding {
	finding := mergeFixture(identity, title, claim, level.Severity(), path, start, end, category, evidence...)
	finding.ReviewSeverity = level
	return finding
}

// leveledDiagnostics is a version 9 set with one head finding at the level.
func leveledDiagnostics(t *testing.T, level diagnostics.ReviewSeverity) diagnostics.Set {
	t.Helper()
	scope, err := audit.NewReviewScope("tenant", "repository", "run")
	if err != nil {
		t.Fatal(err)
	}
	finding, err := diagnostics.NewFinding(strings.Repeat("a", 64), strings.Repeat("b", 64), "Unchecked divisor", "Divide panics on a zero divisor.", level.Severity(), "calc.go", 4, 6, []string{strings.Repeat("c", 64)})
	if err == nil {
		finding, err = finding.WithReviewSeverity(level)
	}
	if err != nil {
		t.Fatal(err)
	}
	check, err := diagnostics.NewDeterministicCheck("3f01f93e51003eb3a0deca04719a3957d6e367c97c33bdfea105174d95698092", strings.Repeat("8", 64), strings.Repeat("7", 64), diagnostics.CheckPassed, 1, 2, 1, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	set, err := diagnostics.NewSetWithDeterministicChecks(scope, strings.Repeat("d", 64), strings.Repeat("1", 40), strings.Repeat("e", 64), strings.Repeat("f", 64), 1, 0, 0, 1, 1, 0, nil, []diagnostics.DeterministicCheck{check}, []diagnostics.Finding{finding})
	if err != nil || set.SchemaVersion() != 9 {
		t.Fatalf("leveled set: %v", err)
	}
	return set
}

// rankedResultWith is the completed version 6 result base with diagnostics
// that hold the findings and a recorded rank that lists them by path in the
// given order.
func rankedResultWith(t *testing.T, base Result, findings []diagnostics.Finding, paths ...string) []byte {
	t.Helper()
	from := base.diagnostics
	set, err := diagnostics.NewSetWithDeterministicChecks(from.Scope(), from.SnapshotIdentity(), from.HeadRevision(), from.VerifiedSetIdentity(), from.VerificationContextIdentity(), uint16(len(findings)), 0, 0, from.SourceAnalyzedCount(), from.SourceSelectedCount(), from.SourceOmittedCount(), from.OmissionSummaries(), from.DeterministicChecks(), findings)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := diagnostics.EncodeSet(set)
	if err != nil {
		t.Fatal(err)
	}
	wire := base.wire
	wire.Diagnostics = encoded
	wire.CandidateIDs = nil
	for index := range findings {
		wire.CandidateIDs = append(wire.CandidateIDs, fmt.Sprintf("%064x", index+1))
	}
	status, ci := localReadinessDisposition(uint32(len(findings)), set.SourceOmittedCount(), 0)
	wire.Status, wire.CI = status, expectedImportedCI(tokenUsageResultVersion, reportedSeverities(set.Findings()), ci)
	wire.Guidance, wire.PreExisting, wire.UnprovenOrigin, wire.Anchors, wire.FindingSeverity = nil, nil, nil, nil, nil
	wire.Walkthrough, wire.CheckRegressions, wire.ModelWrittenChecks = nil, nil, nil
	wire.Rank = nil
	for index, path := range paths {
		wire.Rank = append(wire.Rank, rankWire{Rank: index + 1, FindingIdentity: identityOf(set.Findings(), path)})
	}
	value, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	return append(value, '\n')
}

func identityOf(findings []diagnostics.Finding, path string) string {
	for _, finding := range findings {
		if finding.Path() == path {
			return finding.Identity()
		}
	}
	return ""
}

// A result saved before levels were recorded ranked an information finding
// above a hint with more evidence; the level ties them, so the diagnostic
// severity still decides and the saved rank still reads back.
func TestSavedRankOfAnInformationAndAHintStillParses(t *testing.T) {
	information, err := diagnostics.NewFinding(strings.Repeat("a", 64), strings.Repeat("1", 64), "Unclear name", "The name hides the unit.", diagnostics.SeverityInformation, "b.go", 4, 4, []string{strings.Repeat("c", 64)})
	if err != nil {
		t.Fatal(err)
	}
	hint, err := diagnostics.NewFinding(strings.Repeat("b", 64), strings.Repeat("2", 64), "Long line", "The line could wrap.", diagnostics.SeverityHint, "a.go", 9, 9, []string{strings.Repeat("c", 64), strings.Repeat("9", 64)})
	if err != nil {
		t.Fatal(err)
	}
	findings := []diagnostics.Finding{information, hint}
	base := tokenResultRun(t, "ranked-low", rmModelFixtureOptions{})
	saved := rankedResultWith(t, base, findings, "b.go", "a.go")
	if !bytes.Contains(saved, []byte(`"schema_version":5,`)) {
		t.Fatal("the fixture is not a version 5 set")
	}
	if _, err := ParseCompletedResult(saved); err != nil {
		t.Fatalf("the saved rank does not read back: %v", err)
	}
	if _, err := ParseCompletedResult(rankedResultWith(t, base, findings, "a.go", "b.go")); err == nil {
		t.Fatal("a hint ranked above an information finding read back")
	}
}

// A version 6 result whose version 9 set ranks a critical finding above a
// high one with more evidence reads back, strictly and for evaluation.
func TestSavedRankPutsCriticalAboveHigh(t *testing.T) {
	plainCritical, err := diagnostics.NewFinding(strings.Repeat("a", 64), strings.Repeat("1", 64), "Unchecked divisor", "Divide panics on a zero divisor.", diagnostics.SeverityError, "b.go", 4, 4, []string{strings.Repeat("c", 64)})
	if err != nil {
		t.Fatal(err)
	}
	critical, err := plainCritical.WithReviewSeverity(diagnostics.ReviewSeverityCritical)
	if err != nil {
		t.Fatal(err)
	}
	plainHigh, err := diagnostics.NewFinding(strings.Repeat("b", 64), strings.Repeat("2", 64), "Lost error", "The write error is dropped.", diagnostics.SeverityError, "a.go", 9, 9, []string{strings.Repeat("c", 64), strings.Repeat("9", 64)})
	if err != nil {
		t.Fatal(err)
	}
	high, err := plainHigh.WithReviewSeverity(diagnostics.ReviewSeverityHigh)
	if err != nil {
		t.Fatal(err)
	}
	findings := []diagnostics.Finding{critical, high}
	base := tokenResultRun(t, "ranked-critical", rmModelFixtureOptions{})
	saved := rankedResultWith(t, base, findings, "b.go", "a.go")
	if !bytes.Contains(saved, []byte(`"schema_version":9,`)) || !bytes.Contains(saved, []byte(`"schema_version":6,`)) {
		t.Fatal("the fixture is not a version 6 result holding a version 9 set")
	}
	parsed, err := ParseCompletedResult(saved)
	if err != nil {
		t.Fatalf("the saved rank does not read back: %v", err)
	}
	report, err := parsed.Report()
	if err != nil || len(report.Ranked) != 2 || report.Ranked[0].Finding.Level() != diagnostics.ReviewSeverityCritical || report.Ranked[1].Finding.Level() != diagnostics.ReviewSeverityHigh {
		t.Fatalf("report rank = %+v (%v)", report.Ranked, err)
	}
	if metadata, err := ObserveCompletedResult(saved); err != nil || metadata.Diagnostics.SchemaVersion() != 9 {
		t.Fatalf("observed: %v", err)
	}
	swapped := rankedResultWith(t, base, findings, "a.go", "b.go")
	if _, err := ParseCompletedResult(swapped); err == nil {
		t.Fatal("a high finding ranked above a critical one read back")
	}
	if _, err := ObserveCompletedResult(swapped); err == nil {
		t.Fatal("a high finding ranked above a critical one was observed")
	}
}

// A finding of a set that records no review severity shows the level its
// diagnostic severity derives.
func TestReportFindingLevelDerivesFromSeverity(t *testing.T) {
	for severity, want := range map[diagnostics.Severity]diagnostics.ReviewSeverity{
		diagnostics.SeverityError:       diagnostics.ReviewSeverityHigh,
		diagnostics.SeverityWarning:     diagnostics.ReviewSeverityMedium,
		diagnostics.SeverityInformation: diagnostics.ReviewSeverityLow,
		diagnostics.SeverityHint:        diagnostics.ReviewSeverityLow,
	} {
		if got := (ReportFinding{Severity: severity}).Level(); got != want {
			t.Fatalf("%s shows %s, want %s", severity, got, want)
		}
	}
	if got := (ReportFinding{Severity: diagnostics.SeverityError, ReviewSeverity: diagnostics.ReviewSeverityCritical}).Level(); got != diagnostics.ReviewSeverityCritical {
		t.Fatalf("recorded critical shows %s", got)
	}
}

// The report keeps a recorded critical level, and a version 5 set shows high.
func TestReportKeepsTheReviewSeverity(t *testing.T) {
	result := Result{wire: resultWire{Status: "findings", RunStatus: "succeeded"}, diagnostics: leveledDiagnostics(t, diagnostics.ReviewSeverityCritical), valid: true}
	report, err := result.Report()
	if err != nil || len(report.Findings) != 1 || report.Findings[0].Level() != diagnostics.ReviewSeverityCritical || report.Findings[0].Severity != diagnostics.SeverityError {
		t.Fatalf("report=%+v err=%v", report.Findings, err)
	}
	var text bytes.Buffer
	if err := RenderResult(&text, result); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text.String(), "finding: critical Unchecked divisor\n") {
		t.Fatalf("text:\n%s", text.String())
	}
	scope, _ := audit.NewReviewScope("tenant", "repository", "run")
	plain, err := diagnostics.NewFinding(strings.Repeat("a", 64), strings.Repeat("b", 64), "Unchecked divisor", "Divide panics on a zero divisor.", diagnostics.SeverityError, "calc.go", 4, 6, []string{strings.Repeat("c", 64)})
	if err != nil {
		t.Fatal(err)
	}
	check, _ := diagnostics.NewDeterministicCheck("3f01f93e51003eb3a0deca04719a3957d6e367c97c33bdfea105174d95698092", strings.Repeat("8", 64), strings.Repeat("7", 64), diagnostics.CheckPassed, 1, 2, 1, 2, 0)
	older, err := diagnostics.NewSetWithDeterministicChecks(scope, strings.Repeat("d", 64), strings.Repeat("1", 40), strings.Repeat("e", 64), strings.Repeat("f", 64), 1, 0, 0, 1, 1, 0, nil, []diagnostics.DeterministicCheck{check}, []diagnostics.Finding{plain})
	if err != nil || older.SchemaVersion() != 5 {
		t.Fatalf("version 5 set: %v", err)
	}
	report, err = Result{wire: resultWire{Status: "findings", RunStatus: "succeeded"}, diagnostics: older, valid: true}.Report()
	if err != nil || report.Findings[0].Level() != diagnostics.ReviewSeverityHigh {
		t.Fatalf("version 5 finding: %+v %v", report.Findings, err)
	}
}

// Critical outranks high when choosing a merged finding's representative,
// even against more evidence, and each contributor keeps its own level.
func TestCriticalIsTheRepresentativeOverHigh(t *testing.T) {
	high := leveledFixture("a", zeroGuardTitle, zeroGuardClaim, diagnostics.ReviewSeverityHigh, "calc.go", 4, 6, "correctness", "hunk-1", "hunk-2")
	critical := leveledFixture("b", zeroGuardTitle, zeroGuardClaim, diagnostics.ReviewSeverityCritical, "calc.go", 4, 6, "correctness")
	merged := DeduplicateFindings([]FindingOrigin{{Label: "general", Findings: []ReportFinding{high}}, {Label: "bug_hunter", Findings: []ReportFinding{critical}}})
	if len(merged) != 1 || merged[0].Finding.Identity != "b" || merged[0].Finding.Level() != diagnostics.ReviewSeverityCritical {
		t.Fatalf("representative is not the critical finding: %+v", merged)
	}
	levels := map[string]diagnostics.ReviewSeverity{}
	for _, contributor := range merged[0].Contributors {
		levels[contributor.Identity] = contributor.Level()
	}
	if levels["a"] != diagnostics.ReviewSeverityHigh || levels["b"] != diagnostics.ReviewSeverityCritical {
		t.Fatalf("contributor levels = %v", levels)
	}
}

// Critical ranks above high before verification confidence, and the order of
// the other levels is unchanged.
func TestRankFindingsPutsCriticalAboveHigh(t *testing.T) {
	high := leveledFixture("h", "High one", "A high finding statement.", diagnostics.ReviewSeverityHigh, "a.go", 10, 10, "security")
	critical := leveledFixture("c", "Critical one", "A critical finding statement.", diagnostics.ReviewSeverityCritical, "b.go", 10, 10, "correctness")
	medium := leveledFixture("m", "Medium one", "A medium finding statement.", diagnostics.ReviewSeverityMedium, "a.go", 30, 30, "reliability")
	low := leveledFixture("l", "Low one", "A low finding statement.", diagnostics.ReviewSeverityLow, "a.go", 50, 50, "style")
	// The high finding has more origins, which would rank it first on the
	// diagnostic scale.
	ranked := RankFindings(DeduplicateFindings([]FindingOrigin{
		{Label: "general", Findings: []ReportFinding{high, medium, low}},
		{Label: "backend", Findings: []ReportFinding{high}},
		{Label: "bug_hunter", Findings: []ReportFinding{critical}},
	}))
	order := []string{}
	for _, group := range ranked {
		order = append(order, group.Finding.Identity)
	}
	if strings.Join(order, ",") != "c,h,m,l" {
		t.Fatalf("rank order = %v", order)
	}
}

// Text and Markdown name critical and high apart.
func TestRenderersNameCriticalAndHighApart(t *testing.T) {
	ranked := RankFindings(DeduplicateFindings([]FindingOrigin{{Label: "general", Findings: []ReportFinding{
		leveledFixture("c", "Critical one", "A critical finding statement.", diagnostics.ReviewSeverityCritical, "a.go", 10, 10, "security"),
		leveledFixture("h", "High one", "A high finding statement.", diagnostics.ReviewSeverityHigh, "a.go", 30, 30, "correctness"),
		leveledFixture("m", "Medium one", "A medium finding statement.", diagnostics.ReviewSeverityMedium, "a.go", 50, 50, "reliability"),
		leveledFixture("l", "Low one", "A low finding statement.", diagnostics.ReviewSeverityLow, "a.go", 70, 70, "style"),
	}}}))
	options := RenderOptions{Strictness: diagnostics.StrictnessAll}
	text := FindingsText(ranked, options, nil)
	for _, line := range []string{"finding: critical Critical one\n", "finding: high High one\n", "finding: medium Medium one\n", "finding: low Low one\n"} {
		if !strings.Contains(text, line) {
			t.Fatalf("text lacks %q:\n%s", line, text)
		}
	}
	markdown := FindingsMarkdown(ranked, options, nil)
	for _, label := range []string{"1. **Critical: Critical one**", "2. **High: High one**", "3. **Medium: Medium one**", "4. **Low: Low one**"} {
		if !strings.Contains(markdown, label) {
			t.Fatalf("Markdown lacks %q:\n%s", label, markdown)
		}
	}
	if strings.Contains(markdown, "High or critical") {
		t.Fatalf("Markdown joins high and critical:\n%s", markdown)
	}
}

// What blocks CI, what text lists by default, and what the findings exit
// policy counts are the same for every level as on the diagnostic scale.
func TestBlockingIsUnchangedForEveryLevel(t *testing.T) {
	for _, test := range []struct {
		level                     diagnostics.ReviewSeverity
		blocks, shown, exitBlocks bool
	}{
		{diagnostics.ReviewSeverityCritical, true, true, true},
		{diagnostics.ReviewSeverityHigh, true, true, true},
		{diagnostics.ReviewSeverityMedium, true, true, false},
		{diagnostics.ReviewSeverityLow, false, false, false},
	} {
		severity := test.level.Severity()
		if BlocksCI(severity, false) != test.blocks || BlocksCI(severity, true) {
			t.Fatalf("%s blocks=%t", test.level, BlocksCI(severity, false))
		}
		group := MergedFinding{Finding: leveledFixture("a", "One", "A statement.", test.level, "a.go", 1, 1, "correctness"), Contributors: []FindingContributor{{Identity: "a"}}}
		if group.ShownByDefault() != test.shown || group.Blocking() != test.blocks {
			t.Fatalf("%s shown=%t blocking=%t", test.level, group.ShownByDefault(), group.Blocking())
		}
		result := Result{wire: resultWire{Status: "findings", RunStatus: "succeeded"}, diagnostics: leveledDiagnostics(t, test.level), valid: true}
		if result.hasBlockingFinding() != test.exitBlocks {
			t.Fatalf("%s counts for the findings exit policy: %t", test.level, result.hasBlockingFinding())
		}
	}
	if BlocksCI(diagnostics.SeverityHint, false) {
		t.Fatal("a hint blocks")
	}
}
