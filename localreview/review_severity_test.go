package localreview

import (
	"bytes"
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
