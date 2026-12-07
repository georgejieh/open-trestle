package localreview

import (
	"slices"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/diagnostics"
	"github.com/georgejieh/open-trestle/internal/review"
)

func TestReadingOrder(t *testing.T) {
	for _, test := range []struct {
		name    string
		paths   []string
		imports map[string][]string
		want    []string
	}{
		{"a definition comes before its users", []string{"a/top.go", "b/mid.go", "c/base.go"},
			map[string][]string{"a/top.go": {"b/mid.go"}, "b/mid.go": {"c/base.go"}, "c/base.go": {}},
			[]string{"c/base.go", "b/mid.go", "a/top.go"}},
		{"a cycle breaks at the first path", []string{"r.go", "q.go", "p.go"},
			map[string][]string{"p.go": {"q.go"}, "q.go": {"p.go"}, "r.go": {"q.go", "q.go"}},
			[]string{"p.go", "q.go", "r.go"}},
		{"tests come after the code", []string{"calc/calc_test.go", "calc/calc.go", "z.go"},
			map[string][]string{"calc/calc_test.go": {"calc/calc.go"}},
			[]string{"calc/calc.go", "z.go", "calc/calc_test.go"}},
		{"configuration, then docs, come last", []string{"README.md", "go.mod", "docs/guide.md", "main.go", ".github/workflows/ci.yml", "package-lock.json"},
			nil,
			[]string{"main.go", ".github/workflows/ci.yml", "go.mod", "package-lock.json", "README.md", "docs/guide.md"}},
		{"files the index does not know keep path order", []string{"c.go", "b.go", "a.go"},
			map[string][]string{"a.go": {"c.go"}, "c.go": {}},
			[]string{"b.go", "c.go", "a.go"}},
		{"without an index, path order", []string{"b.go", "a.go"}, nil, []string{"a.go", "b.go"}},
	} {
		if got := readingOrder(test.paths, test.imports); !slices.Equal(got, test.want) {
			t.Errorf("%s: %q, want %q", test.name, got, test.want)
		}
	}
}

func blockingFinding(severity diagnostics.Severity, preExisting bool) MergedFinding {
	return MergedFinding{Finding: ReportFinding{Severity: severity, PreExisting: preExisting}, Contributors: []FindingContributor{{Severity: severity, PreExisting: preExisting}}}
}

// completeRisk is the input of a finished review with a complete index.
func completeRisk(paths ...string) riskInputs {
	return riskInputs{paths: paths, files: len(paths), finished: true, manifest: review.ContextManifestSummary{Present: true, State: review.ContextIndexUsed, Complete: true}}
}

// testedChange is a change with a test, and withRisk its complete input after
// change.
var testedChange = []string{"calc/calc.go", "calc/calc_test.go"}

func withRisk(change func(*riskInputs)) riskInputs {
	in := completeRisk(testedChange...)
	change(&in)
	return in
}

func TestRiskReasonsAlone(t *testing.T) {
	low := "Risk: low, as no rule raised it"
	for _, test := range []struct {
		name  string
		in    riskInputs
		level string
		text  string
	}{
		{"nothing raises it", completeRisk(testedChange...), RiskLow, low},
		{"a blocking high finding", withRisk(func(in *riskInputs) {
			in.ranked = []MergedFinding{blockingFinding(diagnostics.SeverityError, false), blockingFinding(diagnostics.SeverityWarning, false), blockingFinding(diagnostics.SeverityError, true)}
		}), RiskHigh, "Risk: high, because 1 blocking finding is high"},
		{"a blocking critical finding", withRisk(func(in *riskInputs) {
			critical := blockingFinding(diagnostics.SeverityError, false)
			critical.Finding.ReviewSeverity = diagnostics.ReviewSeverityCritical
			in.ranked = []MergedFinding{blockingFinding(diagnostics.SeverityError, false), critical}
		}), RiskCritical, "Risk: critical, because 1 blocking finding is critical"},
		{"blocking medium findings", withRisk(func(in *riskInputs) {
			in.ranked = []MergedFinding{blockingFinding(diagnostics.SeverityWarning, false), blockingFinding(diagnostics.SeverityWarning, false), blockingFinding(diagnostics.SeverityInformation, false)}
		}), RiskMedium, "Risk: medium, because 2 blocking findings are medium"},
		{"a low finding", withRisk(func(in *riskInputs) {
			in.ranked = []MergedFinding{blockingFinding(diagnostics.SeverityInformation, false)}
		}), RiskLow, low},
		{"security files", completeRisk("internal/auth/login.go", "internal/auth/login_test.go"), RiskMedium, "Risk: medium, because it touches authentication"},
		{"CI files", completeRisk(".github/workflows/ci.yml"), RiskMedium, "Risk: medium, because it changes CI or build files"},
		{"dependency files", completeRisk("go.mod", "go.sum"), RiskMedium, "Risk: medium, because it changes dependency manifests or lock files"},
		{"many dependents", withRisk(func(in *riskInputs) {
			in.manifest.Changed = []review.ContextManifestSummaryDefinition{{Path: "calc/calc.go", Line: 3, Dependents: 50}, {Path: "calc/calc.go", Line: 9, Dependents: 63}}
		}), RiskMedium, "Risk: medium, because a changed definition has 63 direct dependents"},
		{"fifty dependents", withRisk(func(in *riskInputs) {
			in.manifest.Changed = []review.ContextManifestSummaryDefinition{{Path: "calc/calc.go", Line: 3, Dependents: 50}}
		}), RiskLow, low},
		{"many lines", withRisk(func(in *riskInputs) { in.lines = 501 }), RiskMedium, "Risk: medium, because it changes 501 lines"},
		{"500 lines", withRisk(func(in *riskInputs) { in.lines = 500 }), RiskLow, low},
		{"many files", withRisk(func(in *riskInputs) { in.files = 31 }), RiskMedium, "Risk: medium, because it changes 31 files"},
		{"30 files", withRisk(func(in *riskInputs) { in.files = 30 }), RiskLow, low},
		{"no test changed", completeRisk("calc/calc.go", "README.md"), RiskLow, low + "; also source changed with no test changed"},
	} {
		risk := rateRisk(test.in)
		if risk.Level != test.level || RiskText(risk) != test.text || !risk.valid() {
			t.Errorf("%s: %s %q (valid %v), want %s %q", test.name, risk.Level, RiskText(risk), risk.valid(), test.level, test.text)
		}
	}
}

func TestRiskReasonsCombined(t *testing.T) {
	in := completeRisk("internal/auth/login.go", "api/handler.go", ".github/workflows/ci.yml")
	in.ranked = []MergedFinding{blockingFinding(diagnostics.SeverityError, false)}
	in.manifest.Changed = []review.ContextManifestSummaryDefinition{{Path: "internal/auth/login.go", Line: 1, Dependents: 63}}
	risk := rateRisk(in)
	want := "Risk: high, because 1 blocking finding is high, it touches authentication and HTTP handling, it changes CI or build files and a changed definition has 63 direct dependents; also source changed with no test changed"
	if risk.Level != RiskHigh || RiskText(risk) != want {
		t.Fatalf("%s %q, want %q", risk.Level, RiskText(risk), want)
	}
	if security := risk.Reasons[1]; security.Kind != RiskSecurityFiles || security.Count != 2 || !slices.Equal(security.Areas, []string{"auth", "http"}) {
		t.Fatalf("security reason = %+v", security)
	}
}

// A rating says when it rests on a partial review, and never calls the
// change safe.
func TestRiskOnAPartialReview(t *testing.T) {
	for name, change := range map[string]func(*riskInputs){
		"the run did not finish": func(in *riskInputs) { in.finished = false },
		"source was left out":    func(in *riskInputs) { in.sourceOmitted = true },
		"no index":               func(in *riskInputs) { in.manifest = review.ContextManifestSummary{} },
		"a snapshot index":       func(in *riskInputs) { in.manifest.State = review.ContextIndexSnapshot },
		"an incomplete index":    func(in *riskInputs) { in.manifest.Complete = false },
	} {
		in := completeRisk("calc/calc.go", "calc/calc_test.go")
		change(&in)
		risk := rateRisk(in)
		if text := RiskText(risk); !risk.Partial || text != "Risk: low, as no rule raised it (rating based on a partial review)" {
			t.Errorf("%s: %q", name, text)
		}
	}
	for _, level := range riskLevels {
		text := strings.ToLower(RiskText(&WalkthroughRisk{Level: level, Reasons: []WalkthroughRiskReason{}}))
		if strings.Contains(text, "safe") || strings.Contains(text, "no risk") {
			t.Errorf("%q calls the change safe", text)
		}
	}
}

func TestMergeRisks(t *testing.T) {
	general := rateRisk(completeRisk("internal/auth/login.go"))
	in := completeRisk("internal/auth/login.go")
	in.ranked = []MergedFinding{blockingFinding(diagnostics.SeverityWarning, false), blockingFinding(diagnostics.SeverityWarning, false)}
	in.finished = false
	member := rateRisk(in)
	merged := mergeRisks([]*WalkthroughRisk{general, nil, member})
	want := "Risk: medium, because 2 blocking findings are medium and it touches authentication; also source changed with no test changed (rating based on a partial review)"
	if RiskText(merged) != want || !merged.valid() {
		t.Fatalf("%q, want %q", RiskText(merged), want)
	}
	if len(general.Reasons) != 2 || general.Partial {
		t.Fatal("merging changed a member's rating")
	}
	if mergeRisks(nil) != nil {
		t.Fatal("a set without ratings has one")
	}
}

func TestWalkthroughRiskAndReadingOrderValidate(t *testing.T) {
	old := memberWalkthrough(2, 300, 0, nil)
	if old.validate() != nil {
		t.Fatal("a walkthrough recorded before the rating does not validate")
	}
	if text := strings.Join(WalkthroughText(old), ""); strings.Contains(text, "risk:") || strings.Contains(text, "reading order:") {
		t.Fatalf("an older walkthrough shows a rating:\n%s", text)
	}
	if markdown := WalkthroughMarkdown(old); strings.Contains(markdown, "Risk") || strings.Contains(markdown, "Reading order") {
		t.Fatalf("an older walkthrough shows a rating:\n%s", markdown)
	}
	rated := memberWalkthrough(2, 300, 0, nil)
	rated.Risk = rateRisk(completeRisk("a.go"))
	rated.ReadingOrder = []string{"a.go"}
	if rated.validate() != nil {
		t.Fatal("a rated walkthrough does not validate")
	}
	for name, change := range map[string]func(*Walkthrough){
		"an unknown level": func(w *Walkthrough) { w.Risk.Level = "severe" },
		"a level below a reason's": func(w *Walkthrough) {
			w.Risk.Reasons = append(w.Risk.Reasons[:0], WalkthroughRiskReason{Kind: RiskCIFiles, Level: RiskMedium, Count: 1})
		},
		"an unknown reason": func(w *Walkthrough) { w.Risk.Reasons = []WalkthroughRiskReason{{Kind: "vibes", Level: RiskLow}} },
		"an unknown area": func(w *Walkthrough) {
			w.Risk.Reasons = []WalkthroughRiskReason{{Kind: RiskSecurityFiles, Level: RiskLow, Count: 1, Areas: []string{"magic"}}}
		},
		"a file it does not list": func(w *Walkthrough) { w.ReadingOrder = []string{"b.go"} },
		"a file twice":            func(w *Walkthrough) { w.ReadingOrder = []string{"a.go", "a.go"} },
		"a note that raises a level": func(w *Walkthrough) {
			w.Risk.Reasons = []WalkthroughRiskReason{{Kind: RiskNoTestChanged, Level: RiskLow}}
		},
	} {
		value := rated.clone()
		change(value)
		if value.validate() == nil {
			t.Errorf("%s validated", name)
		}
	}
}

// The walkthrough opens with the rating, then the reading order.
func TestWalkthroughRendersRiskAndReadingOrder(t *testing.T) {
	w := memberWalkthrough(2, 300, 0, nil)
	w.Risk = rateRisk(completeRisk("a.go"))
	w.ReadingOrder = []string{"a.go"}
	w.FilesNotListed = 3
	text := strings.Join(WalkthroughText(w), "")
	if !strings.HasPrefix(text, "walkthrough:\nrisk: low, as no rule raised it; also source changed with no test changed\nreading order: a.go, then 3 more files\nverified: ") {
		t.Fatalf("text:\n%s", text)
	}
	markdown := WalkthroughMarkdown(w)
	if !strings.HasPrefix(markdown, "**Risk:** low, as no rule raised it; also source changed with no test changed.\n\n### Reading order\n\n1. `a.go`\n\nThen 3 more files.\n\n### What was verified\n") {
		t.Fatalf("Markdown:\n%s", markdown)
	}
}
