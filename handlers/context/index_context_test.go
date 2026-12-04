package context

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/internal/gateway"
	memorycore "github.com/georgejieh/open-trestle/internal/memory"
	"github.com/georgejieh/open-trestle/internal/review"
)

var updateIndexGolden = flag.Bool("update-index-golden", false, "rewrite the context golden files from the code under test")

// configureTestHandler, when set, adjusts the handler the text fallback
// helper assembles with.
var configureTestHandler func(*Handler)

type fakeIndexSource struct {
	plan review.ContextPlan
	err  error
}

func (fakeIndexSource) Identity() string { return strings.Repeat("8", 64) }

func (s fakeIndexSource) ContextPlan(context.Context, evidence.RepositoryIdentity, evidence.RevisionIdentity, evidence.RevisionIdentity) (review.ContextPlan, error) {
	return s.plan, s.err
}

const (
	indexCalcBase   = "package calc\n\nfunc Div(a, b int) int {\n\tq := a / b\n\treturn q\n}\n\nfunc Mod(a, b int) int { return a % b }\n"
	indexCalcHead   = "package calc\n\nfunc Div(a, b int) int {\n\tq := a / (b + 0)\n\treturn q\n}\n\nfunc Mod(a, b int) int { return a % b }\n"
	indexCaller     = "package calc\n\n// Half halves.\nfunc Half(a int) int {\n\treturn Div(a, 2)\n}\n"
	indexCallerTest = "package calc\n\nimport \"testing\"\n\nfunc TestDiv(t *testing.T) {\n\tif Div(4, 2) != 2 {\n\t\tt.Fatal(\"div\")\n\t}\n}\n"
	indexScript     = "def scale(x):\n    return x * 2\n"
)

func indexFiles() (map[string][]byte, map[string][]byte) {
	base := map[string][]byte{"calc/div.go": []byte(indexCalcBase), "calc/half.go": []byte(indexCaller), "calc/div_test.go": []byte(indexCallerTest), "tools/scale.py": []byte(indexScript)}
	head := map[string][]byte{"calc/div.go": []byte(indexCalcHead), "calc/half.go": []byte(indexCaller), "calc/div_test.go": []byte(indexCallerTest), "tools/scale.py": []byte(indexScript)}
	return base, head
}

func indexPlan() review.ContextPlan {
	return review.ContextPlan{
		State: review.ContextIndexUsed, Complete: true, Dependents: 2,
		Coverage: review.ContextIndexCoverage{Files: 4, Indexed: 4},
		Items: []review.ContextPlanItem{
			{Stage: review.ContextStageEnclosingSymbol, Path: "calc/div.go", StartLine: 3, EndLine: 6, Rank: 1},
			{Stage: review.ContextStageDirectReference, Path: "calc/half.go", StartLine: 4, EndLine: 6, Rank: 1, Depth: 1},
			{Stage: review.ContextStageRelatedTest, Path: "calc/div_test.go", StartLine: 5, EndLine: 9, Rank: 1, Depth: 1},
			{Stage: review.ContextStageRepositoryMap, Path: "calc/div.go", StartLine: 8, EndLine: 8, Rank: 1},
			{Stage: review.ContextStageRepositoryMap, Path: "tools/scale.py", StartLine: 1, EndLine: 1, Rank: 2},
		},
		StageOmitted: map[review.ContextStage]int{review.ContextStageDirectReference: 3},
		Changed:      []review.ContextPlanDefinition{{Path: "calc/div.go", StartLine: 3, EndLine: 6, Dependents: 2, Tests: 1}},
		Checks:       []string{"unit_tests", "lint"},
	}
}

func assembleWithIndex(t *testing.T, source IndexContextSource, budget review.ContextBudget) textFallbackResult {
	t.Helper()
	configureTestHandler = func(h *Handler) { h.index, h.budget = source, budget }
	defer func() { configureTestHandler = nil }()
	base, head := indexFiles()
	return assembleTextFallback(t, base, head)
}

// renderIndexContext lists a packet's sources and its manifest, without
// digests, for the golden files.
func renderIndexContext(t *testing.T, result textFallbackResult) string {
	t.Helper()
	if result.failure != 0 {
		t.Fatalf("assembly failed: %s", result.failure)
	}
	packet := result.assembly.Packet
	payload := result.request.Payload()
	if err := review.ValidateContextPacketRequest(payload, packet.Identity(), packet.ReviewScopeIdentity(), packet.MemoryScopeIdentity(), packet.MemoryIdentity(), result.assembly.Snapshot, packet.EvidenceItems()); err != nil {
		t.Fatalf("assembled context rejected: %v", err)
	}
	summary, err := review.ContextManifestOf(payload)
	if err != nil || !summary.Present {
		t.Fatalf("manifest = %+v, %v", summary, err)
	}
	var b strings.Builder
	for _, source := range packet.Sources() {
		r := source.EvidenceItem().SourceRange()
		fmt.Fprintf(&b, "source %s %s:%d-%d\n", source.Stage(), r.Path(), r.StartLine(), r.EndLine())
	}
	fmt.Fprintf(&b, "budget %s %d tokens\n", summary.Budget.Basis, summary.Budget.CeilingTokens)
	fmt.Fprintf(&b, "index %s complete %t dependents %d\n", summary.State, summary.Complete, summary.Dependents)
	for _, source := range summary.Included {
		fmt.Fprintf(&b, "included %s rank %d depth %d %s:%d-%d\n", source.Stage, source.Rank, source.Depth, source.Path, source.StartLine, source.EndLine)
	}
	for _, omitted := range summary.Omitted {
		fmt.Fprintf(&b, "omitted %s %s %d\n", omitted.Stage, omitted.Reason, omitted.Count)
	}
	for _, changed := range summary.Changed {
		fmt.Fprintf(&b, "changed %s:%d dependents %d tests %d\n", changed.Path, changed.Line, changed.Dependents, changed.Tests)
	}
	fmt.Fprintf(&b, "changed not listed %d\nchecks %v\n", summary.ChangedNotListed, summary.Checks)
	switch c := summary.Codebase; {
	case c == nil:
		t.Fatal("the manifest has no codebase account")
	case !c.Included:
		fmt.Fprintf(&b, "codebase left out %s\n", c.Reason)
	default:
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(payload, &fields); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "codebase modules %d omitted %d files %d omitted %d boundaries %d omitted %d complete %t\n%s\n", c.Modules, c.ModulesOmitted, c.Files, c.FilesOmitted, c.Boundaries, c.BoundariesOmitted, c.Complete, fields["codebase"])
	}
	return b.String()
}

func checkIndexGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "index_"+name+".golden")
	if *updateIndexGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		t.Fatalf("%s differs from its golden file:\n%s", name, got)
	}
}

func TestIndexContextFollowsThePlanInPriorityOrder(t *testing.T) {
	result := assembleWithIndex(t, fakeIndexSource{plan: indexPlan()}, review.RouteContextBudget(200_000, 8_000, gateway.DefaultTokenRatio()))
	checkIndexGolden(t, "full", renderIndexContext(t, result))
	again := assembleWithIndex(t, fakeIndexSource{plan: indexPlan()}, review.RouteContextBudget(200_000, 8_000, gateway.DefaultTokenRatio()))
	if !bytes.Equal(result.request.Payload(), again.request.Payload()) {
		t.Fatal("equal plans gave different packets")
	}
	base, head := indexFiles()
	plain := assembleTextFallback(t, base, head)
	instructions, err := review.TrustedModelRequestInstructions(result.request.Payload())
	without, plainErr := review.TrustedModelRequestInstructions(plain.request.Payload())
	if err != nil || plainErr != nil || instructions != without {
		t.Fatal("index context changed the trusted system channel")
	}
	ranges, err := review.ContextIndexSourceRanges(result.request.Payload())
	if err != nil || len(ranges) != 5 {
		t.Fatalf("index source ranges = %v, %v", ranges, err)
	}
}

// indexCodebase are codebase facts of the index fixture: the change to
// calc/div.go adds an import of an internal package of tools.
func indexCodebase() *review.CodebaseFacts {
	return &review.CodebaseFacts{
		BaseCommit: strings.Repeat("c", 40), Complete: true, Rules: []string{"go_internal"}, Owners: []string{"@calc", "@tools"},
		Modules: []review.CodebaseModule{
			{Root: "calc", Languages: []string{"go"}, Files: 3, Owners: []int{0}},
			{Root: "tools", Level: 1, Languages: []string{"python"}, Files: 1, Owners: []int{1}},
		},
		Edges: []review.CodebaseEdge{{From: 1, To: 0, Imports: 1}},
		Change: review.CodebaseChange{Complete: true,
			Files:      []review.CodebaseFile{{Path: "calc/div.go", Module: 0, Owners: []int{0}}},
			Boundaries: []review.CodebaseBoundary{{Path: "calc/div.go", Line: 4, Import: "example.com/tools/internal/scale", From: 0, To: 1, Kind: review.CodebaseViolatesRule, Rule: "go_internal"}},
		},
	}
}

// The plan's codebase facts open the packet, before every identity of the
// run, and the manifest accounts for them.
func TestIndexContextCarriesTheCodebaseFacts(t *testing.T) {
	plan := indexPlan()
	plan.Codebase = indexCodebase()
	result := assembleWithIndex(t, fakeIndexSource{plan: plan}, review.RouteContextBudget(200_000, 8_000, gateway.DefaultTokenRatio()))
	checkIndexGolden(t, "codebase", renderIndexContext(t, result))
	if payload := result.request.Payload(); !bytes.HasPrefix(payload, []byte(`{"contract":"open-trestle/review-context-packet","schema_version":14,"codebase":{"source":"repository_index",`)) {
		t.Fatalf("the codebase object does not open the packet: %.160s", payload)
	}
	// A plan whose facts are not consistent leaves them out and the review
	// goes on.
	plan.Codebase = indexCodebase()
	plan.Codebase.Edges[0].To = 7
	if got := renderIndexContext(t, assembleWithIndex(t, fakeIndexSource{plan: plan}, review.DefaultContextBudget())); !strings.HasSuffix(got, "codebase left out codebase_inconsistent\n") {
		t.Fatalf("inconsistent facts:\n%s", got)
	}
}

// A change that fills the budget keeps its changed hunk: when the request
// is over the ceiling, the codebase facts give way first.
func TestCodebaseFactsGiveWayToTheChangedCode(t *testing.T) {
	plan := indexPlan()
	plan.Items = nil
	budget := review.ContextBudget{Basis: review.ContextBudgetRouteWindow, RouteContextTokens: 1_000_000, OutputTokens: 1, CeilingTokens: gateway.ContextCeilingTokens}
	bare := assembleWithIndex(t, fakeIndexSource{plan: plan}, budget)
	if bare.failure != 0 {
		t.Fatalf("assembly failed: %s", bare.failure)
	}
	// Room for the request without the facts and a hundred tokens more,
	// fewer than the smallest codebase object takes.
	budget.CeilingTokens = uint32(budget.Estimate(bare.request) + 100)
	plan.Codebase = indexCodebase()
	filled := assembleWithIndex(t, fakeIndexSource{plan: plan}, budget)
	if filled.failure != 0 {
		t.Fatalf("assembly failed: %s", filled.failure)
	}
	if got := budget.Estimate(filled.request); got > uint64(budget.CeilingTokens) {
		t.Fatalf("request estimated at %d tokens over the %d ceiling", got, budget.CeilingTokens)
	}
	summary, err := review.ContextManifestOf(filled.request.Payload())
	if err != nil || summary.Codebase == nil || summary.Codebase.Included || summary.Codebase.Reason != review.ContextCodebaseBudget {
		t.Fatalf("codebase account = %+v, %v", summary.Codebase, err)
	}
	for _, omitted := range summary.Omitted {
		if omitted.Reason == review.ContextOmittedPacketBudget {
			t.Fatalf("a source gave way to the codebase facts: %+v", summary.Omitted)
		}
	}
	if sources, want := filled.assembly.Packet.Sources(), bare.assembly.Packet.Sources(); len(sources) != len(want) || sources[0].Stage() != review.ContextStageChangedHunk {
		t.Fatalf("%d sources kept of %d", len(sources), len(want))
	}
}

func TestIndexContextFitsTheTokenCeiling(t *testing.T) {
	full := assembleWithIndex(t, fakeIndexSource{plan: indexPlan()}, review.DefaultContextBudget())
	if full.failure != 0 {
		t.Fatalf("assembly failed: %s", full.failure)
	}
	estimate := review.DefaultContextBudget().Estimate(full.request)
	// One token below the whole packet's estimate: the packet is assembled
	// again and leaves index context out until the request fits.
	budget := review.ContextBudget{Basis: review.ContextBudgetRouteWindow, RouteContextTokens: 1_000_000, OutputTokens: 1, CeilingTokens: uint32(estimate - 1)}
	cut := assembleWithIndex(t, fakeIndexSource{plan: indexPlan()}, budget)
	if cut.failure != 0 {
		t.Fatalf("assembly failed: %s", cut.failure)
	}
	if got := budget.Estimate(cut.request); got > uint64(budget.CeilingTokens) {
		t.Fatalf("request estimated at %d tokens over the %d ceiling", got, budget.CeilingTokens)
	}
	whole, err := review.ContextManifestOf(full.request.Payload())
	if err != nil {
		t.Fatal(err)
	}
	summary, err := review.ContextManifestOf(cut.request.Payload())
	if err != nil || summary.Budget.CeilingTokens != budget.CeilingTokens || len(summary.Included) >= len(whole.Included) {
		t.Fatalf("manifest = %+v, %v", summary, err)
	}
	// The manifest records the estimate of the request that carries it,
	// within the token or two its own digits add.
	if got := budget.Estimate(cut.request); uint64(summary.EstimatedTokens)+2 < got || uint64(summary.EstimatedTokens) > got+2 {
		t.Fatalf("manifest records %d estimated tokens, the request estimates to %d", summary.EstimatedTokens, got)
	}
	left := false
	for _, omitted := range summary.Omitted {
		left = left || omitted.Reason == review.ContextOmittedPacketBudget
	}
	if first := cut.assembly.Packet.Sources()[0]; !left || first.Stage() != review.ContextStageChangedHunk {
		t.Fatalf("the cut packet starts with %s and records no packet_budget omission", first.Stage())
	}
	// Below what the rest of the request takes, no cut helps: the packet is
	// returned over the ceiling for the route check to refuse with its counts.
	budget.CeilingTokens = 100
	kept := assembleWithIndex(t, fakeIndexSource{plan: indexPlan()}, budget)
	if kept.failure != 0 || len(kept.assembly.Packet.Sources()) == 0 || budget.Estimate(kept.request) <= 100 {
		t.Fatalf("a packet no cut fits was assembled as %d sources, failure %s", len(kept.assembly.Packet.Sources()), kept.failure)
	}
}

func TestManyFilesWithoutAnalysisFitTheScannedFieldBound(t *testing.T) {
	base, head := indexFiles()
	for i := 0; i < 100; i++ {
		name := fmt.Sprintf("deps/lib%03d.min.js", i)
		base[name] = []byte("old\n")
		head[name] = []byte("new\n")
	}
	result := assembleTextFallback(t, base, head)
	if result.failure != 0 {
		t.Fatalf("assembly failed: %s", result.failure)
	}
	omissions := result.assembly.Packet.SourceOmissions()
	total := 0
	for _, omission := range omissions {
		total += int(omission.Count())
	}
	if len(omissions) > maximumOmissionRecords || total < 100 {
		t.Fatalf("%d omission records counting %d", len(omissions), total)
	}
	if fields := 2*len(result.assembly.Packet.Sources()) + len(omissions); fields > 128 {
		t.Fatalf("the packet needs %d scanned source and omission fields", fields)
	}
}

func TestIndexContextLeavesOutBadAndDuplicateRanges(t *testing.T) {
	plan := indexPlan()
	plan.Items = []review.ContextPlanItem{
		{Stage: review.ContextStageEnclosingSymbol, Path: "calc/div.go", StartLine: 4, EndLine: 4, Rank: 1},
		{Stage: review.ContextStageDirectReference, Path: "missing.go", StartLine: 1, EndLine: 2, Rank: 1, Depth: 1},
		{Stage: review.ContextStageDirectReference, Path: "calc/half.go", StartLine: 40, EndLine: 41, Rank: 2, Depth: 1},
		{Stage: review.ContextStageRepositoryMap, Path: "calc/half.go", StartLine: 4, EndLine: 90, Rank: 1},
	}
	checkIndexGolden(t, "rejected", renderIndexContext(t, assembleWithIndex(t, fakeIndexSource{plan: plan}, review.DefaultContextBudget())))
}

func TestReviewWithoutAnIndexPlansFromItsSnapshots(t *testing.T) {
	cases := map[string]IndexContextSource{
		"none":        nil,
		"failed":      fakeIndexSource{err: errors.New("damaged")},
		"over_budget": fakeIndexSource{plan: review.UnavailableContextPlan(review.ContextIndexOverBudget)},
		"unknown":     fakeIndexSource{plan: review.ContextPlan{State: "partial"}},
	}
	for name, source := range cases {
		t.Run(name, func(t *testing.T) {
			result := assembleWithIndex(t, source, review.DefaultContextBudget())
			got := renderIndexContext(t, result)
			if name == "none" {
				checkIndexGolden(t, "snapshot", got)
			}
			summary, err := review.ContextManifestOf(result.request.Payload())
			if err != nil || summary.State != review.ContextIndexSnapshot || !summary.ValueUses || summary.Dependents == 0 || len(summary.Included) == 0 || summary.Budget.Basis != review.ContextBudgetDefault {
				t.Fatalf("manifest = %+v, %v", summary, err)
			}
		})
	}
}

func TestInvestigationPlanKeepsItsContractStages(t *testing.T) {
	plan := investigationPlan(indexPlan())
	for _, item := range plan.Items {
		if item.Stage == review.ContextStageRelatedTest || item.Stage == review.ContextStageRepositoryMap {
			t.Fatalf("investigation plan keeps %s", item.Stage)
		}
	}
	if len(plan.Items) != 3 {
		t.Fatalf("items = %v", plan.Items)
	}
}

func TestRouteContextBudget(t *testing.T) {
	// A route that reported one token per eight bytes, the lowest ratio kept.
	eighth, ok := gateway.ReportedTokenRatio(10_000, 80_000)
	if !ok {
		t.Fatal("one token per eight bytes is out of bounds")
	}
	standard := gateway.DefaultTokenRatio()
	cases := []struct {
		window, output uint32
		ratio          gateway.TokenRatio
		ceiling, bytes uint32
		basis          string
	}{
		{0, 4096, standard, 100_000, 200_000, review.ContextBudgetDefault},
		// Half of 32,768 is 16,384, less 4,096 kept for the checker's
		// candidates.
		{32768, 4096, standard, 12_288, 24_576, review.ContextBudgetRouteWindow},
		// The reserve for candidates never takes more than half the ceiling.
		{128_000, 100_000, standard, 14_000, 28_000, review.ContextBudgetRouteWindow},
		{4096, 8192, standard, 0, 0, review.ContextBudgetRouteWindow},
		{400_000, 16_000, standard, 84_000, 168_000, review.ContextBudgetRouteWindow},
		// A reported ratio sizes the packet: 84,000 tokens at eight bytes each.
		{10_000_000, 16_000, eighth, 84_000, 672_000, review.ContextBudgetRouteWindow},
	}
	for _, c := range cases {
		got := review.RouteContextBudget(c.window, c.output, c.ratio)
		if got.CeilingTokens != c.ceiling || got.MaxSourceBytes() != c.bytes || got.Basis != c.basis {
			t.Errorf("RouteContextBudget(%d, %d) = %+v, %d bytes", c.window, c.output, got, got.MaxSourceBytes())
		}
	}
	if _, err := review.RouteContextBudget(4096, 8192, gateway.DefaultTokenRatio()).Limits(0); err == nil {
		t.Fatal("a window the output fills gave packet limits")
	}
}

// The items left out are listed with their lines for an investigation; the
// planner's own cuts, which name no lines, are counted.
func TestIndexContextListsTheItemsItLeavesOut(t *testing.T) {
	scope, err := memorycore.NewScope("tenant", "repository", "actor", memorycore.RefVisibilityExact, strings.Repeat("a", 64), []string{"."})
	if err != nil {
		t.Fatal(err)
	}
	contents := map[string][]byte{"a.go": []byte("package p\nfunc A() {}\nfunc B() {}\n")}
	plan := review.ContextPlan{
		Items: []review.ContextPlanItem{
			{Stage: review.ContextStageEnclosingSymbol, Path: "a.go", StartLine: 2, EndLine: 2, Rank: 1},
			{Stage: review.ContextStageDirectReference, Path: "a.go", StartLine: 3, EndLine: 3, Rank: 1, Depth: 1},
			{Stage: review.ContextStageDirectReference, Path: "missing.go", StartLine: 1, EndLine: 1, Rank: 2, Depth: 1},
		},
		StageOmitted: map[review.ContextStage]int{review.ContextStageRelatedTest: 2},
	}
	fit, failure := fitIndexContext(plan, contents, scope, nil, nil, len("func A() {}\n"), 8, 8)
	if failure != 0 || len(fit.sources) != 1 {
		t.Fatalf("fit failure=%d sources=%d", failure, len(fit.sources))
	}
	want := []review.InvestigationOmittedSource{
		{Stage: review.ContextStageDirectReference, Reason: review.ContextOmittedPacketBudget, Path: "a.go", StartLine: 3, EndLine: 3},
		{Stage: review.ContextStageDirectReference, Reason: review.ContextOmittedRange, Path: "missing.go", StartLine: 1, EndLine: 1},
	}
	if !reflect.DeepEqual(fit.omittedSources, want) || fit.omittedNotListed != 2 {
		t.Fatalf("omitted = %+v, %d not listed", fit.omittedSources, fit.omittedNotListed)
	}
}
