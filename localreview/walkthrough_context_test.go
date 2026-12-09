package localreview

import (
	"reflect"
	"strings"
	"testing"

	"github.com/georgejieh/da-yu/internal/review"
)

func contextFixtureManifest() review.ContextManifestSummary {
	return review.ContextManifestSummary{
		Present: true, State: review.ContextIndexUsed, Complete: true,
		EstimatedTokens: 20_000,
		Budget:          review.ContextBudget{Basis: review.ContextBudgetRouteWindow, RouteContextTokens: 64000, OutputTokens: 4096, CeilingTokens: 27_904},
		Included: []review.ContextManifestSummarySource{
			{SourceID: "s1", Path: "calc/div.go", Stage: review.ContextStageEnclosingSymbol, StartLine: 3, EndLine: 6, Rank: 1},
			{SourceID: "s2", Path: "calc/half.go", Stage: review.ContextStageDirectReference, StartLine: 4, EndLine: 6, Rank: 1, Depth: 1},
			{SourceID: "s3", Path: "calc/div_test.go", Stage: review.ContextStageRelatedTest, StartLine: 5, EndLine: 9, Rank: 1, Depth: 1},
			{SourceID: "s4", Path: "tools/scale.py", Stage: review.ContextStageRepositoryMap, StartLine: 1, EndLine: 1, Rank: 1},
		},
		Omitted:    []review.ContextManifestOmission{{Stage: review.ContextStageDirectReference, Reason: review.ContextOmittedStageLimit, Count: 3}, {Stage: review.ContextStageRepositoryMap, Reason: review.ContextOmittedPacketBudget, Count: 1}},
		Changed:    []review.ContextManifestSummaryDefinition{{Path: "calc/div.go", Line: 3, Dependents: 2, Tests: 1}},
		Dependents: 2,
		Checks:     []string{"lint", "unit_tests"},
	}
}

func TestContextWalkthroughCountsIncludedSourcesByStage(t *testing.T) {
	if contextWalkthrough(review.ContextManifestSummary{}) != nil || !(*WalkthroughContext)(nil).valid() {
		t.Fatal("a context without a manifest is not absent")
	}
	w := contextWalkthrough(contextFixtureManifest())
	if w == nil || !w.valid() {
		t.Fatalf("walkthrough context = %+v", w)
	}
	if w.Index != "used" || !w.Complete || w.Budget != "route_window" || w.CeilingTokens != 27_904 || w.RouteContextTokens != 64000 {
		t.Fatalf("index and budget = %+v", w)
	}
	if w.Definitions != 1 || w.Callers != 1 || w.Tests != 1 || w.MapEntries != 1 || len(w.Included) != 4 || w.Included[1] != (WalkthroughContextSource{Stage: "direct_reference", Path: "calc/half.go", StartLine: 4, EndLine: 6, Rank: 1, Depth: 1}) {
		t.Fatalf("included = %+v", w)
	}
	if !reflect.DeepEqual(w.Omitted, []WalkthroughContextOmitted{{"direct_reference", "stage_limit", 3}, {"repository_map", "packet_budget", 1}}) || !reflect.DeepEqual(w.Checks, []string{"lint", "unit_tests"}) {
		t.Fatalf("omitted = %+v checks = %v", w.Omitted, w.Checks)
	}
	copied := w.clone()
	copied.Included[0].Path, copied.Omitted[0].Count, copied.Checks[0] = "other.go", 9, "formatting"
	if w.Included[0].Path != "calc/div.go" || w.Omitted[0].Count != 3 || w.Checks[0] != "lint" {
		t.Fatal("a clone shares its lists with the original")
	}
	if (*WalkthroughContext)(nil).clone() != nil {
		t.Fatal("the clone of no context is not none")
	}
}

func TestContextWalkthroughValidationRefusesInconsistentRecords(t *testing.T) {
	for name, mutate := range map[string]func(*WalkthroughContext){
		"stage count above the list": func(w *WalkthroughContext) { w.Callers++ },
		"unknown index state":        func(w *WalkthroughContext) { w.Index = "ready" },
		"unknown budget basis":       func(w *WalkthroughContext) { w.Budget = "guess" },
		"unknown check class":        func(w *WalkthroughContext) { w.Checks = []string{"everything"} },
		"empty source path":          func(w *WalkthroughContext) { w.Included[0].Path = "" },
		"source line before one":     func(w *WalkthroughContext) { w.Included[0].StartLine = 0 },
		"zero omission count":        func(w *WalkthroughContext) { w.Omitted[0].Count = 0 },
		"missing source list":        func(w *WalkthroughContext) { w.Included = nil },
		"no ceiling":                 func(w *WalkthroughContext) { w.CeilingTokens = 0 },
		"no estimate":                func(w *WalkthroughContext) { w.EstimatedTokens = 0 },
	} {
		w := contextWalkthrough(contextFixtureManifest())
		mutate(w)
		if w.valid() {
			t.Fatalf("%s: accepted", name)
		}
	}
}

func TestContextTextWordsTheIndexStateBudgetAndChecks(t *testing.T) {
	if contextText(nil) != nil {
		t.Fatal("no context printed a line")
	}
	lines := contextText(contextWalkthrough(contextFixtureManifest()))
	want := []string{
		"context used: 1 enclosing definition, 1 caller, 1 test, 1 map entry; left out: 3 callers (stage limit), 1 map entry (packet budget); budget 27904 tokens (route window), 20000 used",
		"checks the repository's CI enforces: lint, unit_tests",
	}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("lines = %q", lines)
	}
	incomplete := contextFixtureManifest()
	incomplete.Complete, incomplete.Omitted, incomplete.Checks = false, nil, nil
	if lines := contextText(contextWalkthrough(incomplete)); len(lines) != 1 || !strings.Contains(lines[0], "(the analysis does not cover every file)") || strings.Contains(lines[0], "left out") {
		t.Fatalf("incomplete index lines = %q", lines)
	}
	for state, fragment := range map[string]string{
		review.ContextIndexUnavailable: "changed code only (no repository index)",
		review.ContextIndexOverBudget:  "changed code only (the repository index was not ready within its time budget)",
		review.ContextIndexFailed:      "changed code only (the repository index could not be read)",
	} {
		manifest := review.ContextManifestSummary{Present: true, State: state, Budget: review.DefaultContextBudget(), EstimatedTokens: 1_000}
		lines := contextText(contextWalkthrough(manifest))
		if len(lines) != 1 || !strings.Contains(lines[0], fragment) || !strings.HasSuffix(lines[0], "budget 100000 tokens (default), 1000 used") {
			t.Fatalf("%s: lines = %q", state, lines)
		}
	}
}

func TestContextTextCountsThePathInstructions(t *testing.T) {
	w := contextWalkthrough(contextFixtureManifest())
	w.PathInstructions, w.PathInstructionsNotListed = 2, 1
	if lines := contextText(w); len(lines) != 3 || lines[1] != "path instructions from .da-yu/config.yaml: 2 applied, 1 left out to fit their bound" {
		t.Fatalf("lines = %q", lines)
	}
	w.PathInstructionsNotListed = 0
	if lines := contextText(w); len(lines) != 3 || lines[1] != "path instructions from .da-yu/config.yaml: 2 applied" {
		t.Fatalf("lines = %q", lines)
	}
}

func TestContextTextNamesTheLearnings(t *testing.T) {
	w := contextWalkthrough(contextFixtureManifest())
	w.Learnings = []string{"L-1a2b3c4d", "L-9f8e7d6c"}
	if lines := contextText(w); !w.valid() || len(lines) != 3 || lines[1] != "learnings applied: 2 (L-1a2b3c4d, L-9f8e7d6c)" {
		t.Fatalf("lines = %q", lines)
	}
	w.LearningsNotListed = 1
	if lines := contextText(w); len(lines) != 3 || lines[1] != "learnings applied: 2 (L-1a2b3c4d, L-9f8e7d6c), 1 left out to fit their bound" {
		t.Fatalf("lines = %q", lines)
	}
	if cloned := w.clone(); &cloned.Learnings[0] == &w.Learnings[0] {
		t.Fatal("the clone shares the learnings")
	}
	for _, bad := range [][]string{{"L-1"}, {"F-0123456789ab"}} {
		w.Learnings = bad
		if w.valid() {
			t.Fatalf("%q is valid", bad)
		}
	}
}

func TestContextTextWordsTheCodebaseFacts(t *testing.T) {
	manifest := contextFixtureManifest()
	manifest.Codebase = &review.ContextCodebaseAccount{Included: true, Modules: 4, ModulesOmitted: 3, Files: 2, Boundaries: 1, BoundariesOmitted: 2, ByteBudget: true, EvidenceCap: true}
	w := contextWalkthrough(manifest)
	want := WalkthroughCodebase{Included: true, Modules: 4, ModulesOmitted: 3, Files: 2, Boundaries: 1, BoundariesOmitted: 2, OmittedFor: []string{"byte_budget", "evidence_cap"}}
	if !w.valid() || !reflect.DeepEqual(*w.Codebase, want) {
		t.Fatalf("codebase = %+v", w.Codebase)
	}
	copied := w.clone()
	copied.Codebase.Modules = 9
	copied.Codebase.OmittedFor[0] = "field_bound"
	if w.Codebase.Modules != 4 || w.Codebase.OmittedFor[0] != "byte_budget" {
		t.Fatal("a clone shares its codebase account")
	}
	if lines := contextText(w); len(lines) != 3 || lines[1] != "codebase facts: 4 modules, 2 changed files, 1 added import crossing a module boundary; left out: 3 modules, 2 imports (byte budget, evidence cap) (the map does not cover the whole repository)" {
		t.Fatalf("lines = %q", lines)
	}
	for account, want := range map[review.ContextCodebaseAccount]string{
		{Included: true, Complete: true, Modules: 1, Files: 1}:                          "codebase facts: 1 module, 1 changed file, 0 added imports crossing a module boundary",
		{Included: true, Complete: true, Modules: 1, Files: 1, Inconsistent: true}:      "codebase facts: 1 module, 1 changed file, 0 added imports crossing a module boundary; left out: inconsistent entries",
		{Included: true, Complete: true, Modules: 2, FilesOmitted: 9, FieldBound: true}: "codebase facts: 2 modules, 0 changed files, 0 added imports crossing a module boundary; left out: 9 changed files (secret scan's field bound)",
		{Reason: review.ContextCodebaseUnavailable}:                                     "codebase facts: left out (no codebase map from the repository index)",
		{Reason: review.ContextCodebaseInconsistent}:                                    "codebase facts: left out (the facts were not consistent)",
		{Reason: review.ContextCodebaseBudget}:                                          "codebase facts: left out (nothing of the change fit their byte budget)",
		{Reason: review.ContextCodebaseFields}:                                          "codebase facts: left out (nothing of the change fit the secret scan's field bound)",
	} {
		manifest.Codebase = &account
		if lines := contextText(contextWalkthrough(manifest)); lines[1] != want {
			t.Errorf("%+v: %q", account, lines[1])
		}
	}
	for name, mutate := range map[string]func(*WalkthroughCodebase){
		"left out without a reason": func(c *WalkthroughCodebase) { c.Included, c.Reason = false, "" },
		"unknown reason":            func(c *WalkthroughCodebase) { c.Reason = "guess" },
		"included with a reason":    func(c *WalkthroughCodebase) { c.Reason = review.ContextCodebaseBudget },
		"unknown cause":             func(c *WalkthroughCodebase) { c.OmittedFor = []string{"guess"} },
		"causes out of order":       func(c *WalkthroughCodebase) { c.OmittedFor = []string{"evidence_cap", "byte_budget"} },
		"left out with a cause":     func(c *WalkthroughCodebase) { c.Included, c.Reason = false, review.ContextCodebaseBudget },
		"negative count":            func(c *WalkthroughCodebase) { c.Files = -1 },
	} {
		value := w.clone()
		mutate(value.Codebase)
		if value.valid() {
			t.Errorf("%s: accepted", name)
		}
	}
}

// The touched features are counted after the imports, only when the change
// touches some, and those left out are counted with their causes.
func TestContextTextWordsTheTouchedFeatures(t *testing.T) {
	manifest := contextFixtureManifest()
	manifest.Codebase = &review.ContextCodebaseAccount{Included: true, Modules: 1, Files: 1, Features: 1, FeaturesOmitted: 64, FeatureCap: true, FieldBound: true}
	w := contextWalkthrough(manifest)
	if !w.valid() || w.Codebase.Features != 1 || w.Codebase.FeaturesOmitted != 64 || !reflect.DeepEqual(w.Codebase.OmittedFor, []string{"feature_cap", "field_bound"}) {
		t.Fatalf("codebase = %+v", w.Codebase)
	}
	want := "codebase facts: 1 module, 1 changed file, 0 added imports crossing a module boundary, 1 feature touched; left out: 64 features (feature cap, secret scan's field bound) (the map does not cover the whole repository)"
	if lines := contextText(w); len(lines) != 3 || lines[1] != want {
		t.Fatalf("lines = %q", lines)
	}
	manifest.Codebase = &review.ContextCodebaseAccount{Included: true, Complete: true, Modules: 1, Files: 1, Features: 2}
	if lines := contextText(contextWalkthrough(manifest)); lines[1] != "codebase facts: 1 module, 1 changed file, 0 added imports crossing a module boundary, 2 features touched" {
		t.Fatalf("lines = %q", lines)
	}
	value := w.clone()
	value.Codebase.FeaturesOmitted = -1
	if value.valid() {
		t.Fatal("a negative feature count was accepted")
	}
}

const twoFunctionBase = "package p\n\nfunc Avg(xs []int) int {\n\treturn 0\n}\n\nfunc Max(xs []int) int {\n\treturn 0\n}\n"
const twoFunctionHead = "package p\n\nfunc Avg(xs []int) int {\n\treturn 1\n}\n\nfunc Max(xs []int) int {\n\treturn 1\n}\n"

// A function is tested when the manifest places a changed definition in it
// that has a test among its dependents; the list is incomplete whenever the
// index could not say.
func TestMissingVerificationReadsTheContextManifest(t *testing.T) {
	profile := goProfile(t, "p.go", twoFunctionBase, twoFunctionHead)
	both := []review.ContextManifestSummaryDefinition{{Path: "p.go", Line: 3, Dependents: 1, Tests: 1}, {Path: "p.go", Line: 7}}
	for name, test := range map[string]struct {
		manifest   review.ContextManifestSummary
		wantNames  []string
		incomplete bool
	}{
		"one function tested":        {review.ContextManifestSummary{Present: true, State: review.ContextIndexUsed, Complete: true, Changed: both}, []string{"Max"}, false},
		"neither tested":             {review.ContextManifestSummary{Present: true, State: review.ContextIndexUsed, Complete: true, Changed: []review.ContextManifestSummaryDefinition{{Path: "p.go", Line: 3}, {Path: "p.go", Line: 7}}}, []string{"Avg", "Max"}, false},
		"incomplete index":           {review.ContextManifestSummary{Present: true, State: review.ContextIndexUsed, Complete: false, Changed: both}, []string{"Max"}, true},
		"a definition not listed":    {review.ContextManifestSummary{Present: true, State: review.ContextIndexUsed, Complete: true, ChangedNotListed: 1, Changed: both}, []string{"Max"}, true},
		"a function not placed":      {review.ContextManifestSummary{Present: true, State: review.ContextIndexUsed, Complete: true, Changed: both[:1]}, nil, true},
		"no index":                   {review.ContextManifestSummary{Present: true, State: review.ContextIndexUnavailable}, nil, true},
		"a context without manifest": {review.ContextManifestSummary{}, nil, true},
	} {
		notes, notListed, incomplete := missingVerification(profile, test.manifest)
		names := []string{}
		for _, note := range notes {
			names = append(names, note.Name)
		}
		if !reflect.DeepEqual(names, test.wantNames) && !(len(names) == 0 && len(test.wantNames) == 0) || notListed != 0 || incomplete != test.incomplete {
			t.Fatalf("%s: names=%v notListed=%d incomplete=%t", name, names, notListed, incomplete)
		}
	}
}

func TestTokensWalkthroughSharesTheBudgetPerStage(t *testing.T) {
	count := func(input, cached uint64) TokenCount {
		output := uint64(10)
		return TokenCount{Known: true, RouteAttempts: 1, InputTokens: &input, OutputTokens: &output, CachedInputTokens: &cached}
	}
	usage := &TokenUsage{Generation: count(13_952, 3_488), Verification: TokenCount{Known: false, RouteAttempts: 1}}
	in := walkthroughInputs{manifest: contextFixtureManifest(), tokens: usage, specialist: "backend", confirmed: 2, evidenceNotSent: 1}
	w := tokensWalkthrough(in)
	if !w.valid() || len(w.Stages) != 2 || w.Stages[0].Stage != "specialist" || w.Stages[0].Profile != "backend" || *w.Stages[0].BudgetPercent != 50 || *w.Stages[0].CachedPercent != 25 || w.Stages[1].BudgetPercent != nil || w.Stages[1].CachedPercent != nil {
		t.Fatalf("tokens walkthrough = %+v", w)
	}
	if got, want := TokensText(w, ""), "token budget: specialist backend 50% of budget (25% cached), checker unknown; cited evidence sent for 1 of 2 confirmed findings\n"; got != want {
		t.Fatalf("text\n got %q\nwant %q", got, want)
	}
	copied := w.clone()
	*copied.Stages[0].BudgetPercent = 99
	if *w.Stages[0].BudgetPercent != 50 {
		t.Fatal("clone shares a share")
	}
	in.manifest, in.specialist = review.ContextManifestSummary{}, ""
	if w := tokensWalkthrough(in); w.Stages[0].Stage != "finder" || w.Stages[0].BudgetPercent != nil || *w.Stages[0].CachedPercent != 25 || TokensText(w, "general") != "token budget (general): finder (25% cached), checker unknown; cited evidence sent for 1 of 2 confirmed findings\n" {
		t.Fatalf("without a ceiling = %+v %q", w, TokensText(w, "general"))
	}
	if tokensWalkthrough(walkthroughInputs{}) != nil || TokensText(nil, "") != "" {
		t.Fatal("a result without token usage has a token summary")
	}
	for name, change := range map[string]func(*WalkthroughTokens){
		"one stage":                func(w *WalkthroughTokens) { w.Stages = w.Stages[:1] },
		"more not sent than found": func(w *WalkthroughTokens) { w.EvidenceNotSent = 3 },
		"finder with a profile":    func(w *WalkthroughTokens) { w.Stages[0].Stage = "finder" },
		"specialist without one":   func(w *WalkthroughTokens) { w.Stages[0].Profile = "" },
		"checker named otherwise":  func(w *WalkthroughTokens) { w.Stages[1].Stage = "verifier" },
		"cached above the input":   func(w *WalkthroughTokens) { over := uint64(101); w.Stages[0].CachedPercent = &over },
	} {
		value := w.clone()
		change(value)
		if value.valid() {
			t.Errorf("%s is valid", name)
		}
	}
}

func TestSetWalkthroughKeepsEachMembersTokens(t *testing.T) {
	general := &Walkthrough{Files: []WalkthroughFile{}, MissingVerification: []MissingVerification{}}
	general.Verified.Tokens = &WalkthroughTokens{Stages: []WalkthroughTokenStage{{Stage: "finder"}, {Stage: "checker"}}}
	specialist := general.clone()
	specialist.Verified.Tokens.Stages[0] = WalkthroughTokenStage{Stage: "specialist", Profile: "backend"}
	set := AggregateWalkthroughs([]MemberWalkthrough{{"general", general}, {"backend", specialist}})
	if set.Verified.Tokens != nil || set.VerifiedByMember[0].Tokens.Stages[0].Stage != "finder" || set.VerifiedByMember[1].Tokens.Stages[0].Profile != "backend" {
		t.Fatalf("set tokens = %+v %+v", set.Verified.Tokens, set.VerifiedByMember)
	}
}
