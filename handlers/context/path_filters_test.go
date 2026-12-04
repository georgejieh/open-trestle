package context

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/artifact"
	"github.com/georgejieh/open-trestle/controlplane"
	"github.com/georgejieh/open-trestle/internal/review"
)

func assembleWithPathFilters(t *testing.T, globs []string, base, head map[string][]byte) textFallbackResult {
	t.Helper()
	configureTestHandler = func(h *Handler) { h.filters = globs }
	defer func() { configureTestHandler = nil }()
	return assembleTextFallback(t, base, head)
}

// langparityTree reads one side of a language's fixture repository.
func langparityTree(t *testing.T, language, side string) map[string][]byte {
	t.Helper()
	root := filepath.Join("..", "..", "syntaxanalysis", "testdata", "langparity", language, side)
	files := map[string][]byte{}
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, name)
		files[filepath.ToSlash(relative)] = content
		return err
	})
	if err != nil || len(files) == 0 {
		t.Fatalf("%s %s: %d files, %v", language, side, len(files), err)
	}
	return files
}

// A filter leaves a changed file out in each language's fixture, and the
// file is recorded as a path_filter omission instead of being reviewed.
func TestPathFiltersLeaveOutAChangedFileInEveryLanguage(t *testing.T) {
	for language, main := range map[string]string{
		"c": "src/greet.c", "cpp": "src/greet.cpp", "csharp": "src/Greeting/Greeter.cs", "go": "greet.go",
		"html": "index.html", "java": "src/main/java/com/example/greet/Greeter.java", "javascript": "src/greet.js",
		"php": "src/Greeter.php", "python": "app.py", "ruby": "lib/greet.rb", "rust": "src/lib.rs",
		"swift": "Sources/Greet/Greeter.swift", "typescript": "src/greet.ts",
	} {
		t.Run(language, func(t *testing.T) {
			base, head := langparityTree(t, language, "base"), langparityTree(t, language, "head")
			if string(base[main]) == string(head[main]) {
				t.Fatalf("the fixture does not change %s", main)
			}
			result := assembleWithPathFilters(t, []string{main}, base, head)
			if result.failure != 0 && result.abstention == nil {
				t.Fatalf("failure=%s", result.failure)
			}
			if !result.omissionReasons(t)[main+"|path_filter"] {
				t.Fatalf("%s has no path_filter omission: %v", main, result.omissionReasons(t))
			}
			for key := range result.sources {
				if strings.HasPrefix(key, main+"|") {
					t.Fatalf("%s was supplied as %s", main, key)
				}
			}
		})
	}
}

// A glob that matches every path leaves out only the files that are not
// protected: CI, config, instruction files, manifests, Dockerfiles and env
// files are still reviewed, so a change cannot exclude its own config edit.
func TestPathFiltersNeverLeaveOutProtectedFiles(t *testing.T) {
	protected := []string{".trestle/config.yaml", ".github/workflows/ci.yml", "package.json", "Dockerfile", "AGENTS.md", "config/.env.example"}
	base := map[string][]byte{"a.go": []byte("package p\nfunc A() int{return 1}\n")}
	head := map[string][]byte{"a.go": []byte("package p\nfunc A() int{return 2}\n")}
	for _, name := range protected {
		base[name], head[name] = []byte("one\n"), []byte("two\n")
	}
	result := assembleWithPathFilters(t, []string{"**"}, base, head)
	if result.failure != 0 {
		t.Fatalf("failure=%s", result.failure)
	}
	if !result.omissionSet["a.go|path_filter"] {
		t.Fatalf("a.go was not left out: %v", result.omissionSet)
	}
	for _, name := range protected {
		if _, ok := result.sources[name+"|changed_hunk"]; !ok || result.omissionSet[name+"|path_filter"] {
			t.Fatalf("protected %s was left out: sources=%v omissions=%v", name, slices.Collect(maps.Keys(result.sources)), result.omissionSet)
		}
	}
	packet := result.assembly.Packet
	if err := review.ValidateContextPacketRequest(result.request.Payload(), packet.Identity(), packet.ReviewScopeIdentity(), packet.MemoryScopeIdentity(), packet.MemoryIdentity(), result.assembly.Snapshot, packet.EvidenceItems()); err != nil {
		t.Fatalf("a packet with path_filter omissions was rejected: %v", err)
	}
}

func TestPathFilterThatMatchesNothingChangesNoSource(t *testing.T) {
	base, head := indexFiles()
	plain := assembleTextFallback(t, base, head)
	filtered := assembleWithPathFilters(t, []string{"docs/generated/**", "**/*.snap"}, base, head)
	if plain.failure != 0 || filtered.failure != 0 {
		t.Fatalf("failure=%s, %s", plain.failure, filtered.failure)
	}
	keys := func(sources map[string]review.ContextSource) []string { return slices.Sorted(maps.Keys(sources)) }
	if !slices.Equal(keys(plain.sources), keys(filtered.sources)) || !maps.Equal(plain.omissionSet, filtered.omissionSet) {
		t.Fatalf("sources %v, omissions %v; without filters %v, %v", keys(filtered.sources), filtered.omissionSet, keys(plain.sources), plain.omissionSet)
	}
}

// A change whose every file is filtered, a removed one included, abstains
// as an all-omitted change does, with each file's reason.
func TestAllFilteredChangeAbstains(t *testing.T) {
	base := map[string][]byte{"docs/generated/a.md": []byte("one\n"), "docs/generated/gone.go": []byte("package gone\n\nfunc Helper() int { return 1 }\n")}
	head := map[string][]byte{"docs/generated/a.md": []byte("two\n")}
	result := assembleWithPathFilters(t, []string{"docs/generated/**"}, base, head)
	if result.failure != controlplane.RunFailurePolicy || result.abstention == nil {
		t.Fatalf("failure=%s abstention=%v", result.failure, result.abstention != nil)
	}
	reasons := result.omissionReasons(t)
	if !reasons["abstention|all_sources_omitted"] || !reasons["docs/generated/a.md|path_filter"] || !reasons["docs/generated/gone.go|path_filter"] {
		t.Fatalf("abstention reasons: %v", reasons)
	}
}

// Filtered files are counted in collapsed omission records, so a change
// with many of them keeps within the scanned field bound.
func TestManyFilteredFilesFitTheScannedFieldBound(t *testing.T) {
	base, head := indexFiles()
	for i := 0; i < 100; i++ {
		name := fmt.Sprintf("docs/generated/page%03d.md", i)
		base[name], head[name] = []byte("old\n"), []byte("new\n")
	}
	result := assembleWithPathFilters(t, []string{"docs/generated/**"}, base, head)
	if result.failure != 0 {
		t.Fatalf("assembly failed: %s", result.failure)
	}
	omissions := result.assembly.Packet.SourceOmissions()
	filtered := 0
	for _, omission := range omissions {
		if omission.Reason() == "path_filter" {
			filtered += int(omission.Count())
		}
	}
	if len(omissions) > maximumOmissionRecords || filtered != 100 {
		t.Fatalf("%d omission records, %d filtered", len(omissions), filtered)
	}
	if fields := 2*len(result.assembly.Packet.Sources()) + len(omissions); fields > 128 {
		t.Fatalf("the packet needs %d scanned source and omission fields", fields)
	}
}

// A filtered file that defines what a reviewed change calls contributes no
// index context and no codebase entry, however many items the plan holds
// for it; the reviewed file's own context stays, and the manifest counts
// what was left out with path_filter.
func TestPathFiltersLeaveOutIndexContextOfTheFilteredFile(t *testing.T) {
	const scaleBase = "package gen\n\n// Scale doubles.\nfunc Scale(x int) int {\n\treturn x * 2\n}\n"
	const scaleHead = "package gen\n\n// Scale doubles.\nfunc Scale(x int) int {\n\treturn x * 3\n}\n"
	base, head := indexFiles()
	base["gen/scale.go"], head["gen/scale.go"] = []byte(scaleBase), []byte(scaleHead)
	plan := indexPlan()
	plan.Items = append(plan.Items,
		review.ContextPlanItem{Stage: review.ContextStageEnclosingSymbol, Path: "gen/scale.go", StartLine: 4, EndLine: 6, Rank: 2},
		review.ContextPlanItem{Stage: review.ContextStageDirectReference, Path: "gen/scale.go", StartLine: 3, EndLine: 6, Rank: 2, Depth: 1})
	for rank := 3; rank < 43; rank++ {
		plan.Items = append(plan.Items, review.ContextPlanItem{Stage: review.ContextStageRepositoryMap, Path: "gen/scale.go", StartLine: 4, EndLine: 4, Rank: rank})
	}
	plan.Codebase = &review.CodebaseFacts{
		BaseCommit: strings.Repeat("c", 40), Complete: true, Rules: []string{"go_internal"}, Owners: []string{"@calc"},
		Modules: []review.CodebaseModule{{Root: "calc", Languages: []string{"go"}, Files: 3, Owners: []int{0}}, {Root: "gen", Languages: []string{"go"}, Files: 1}},
		Change: review.CodebaseChange{Complete: true,
			Files:      []review.CodebaseFile{{Path: "calc/div.go", Module: 0, Owners: []int{0}}, {Path: "gen/scale.go", Module: 1}},
			Boundaries: []review.CodebaseBoundary{{Path: "gen/scale.go", Line: 5, Import: "example.com/calc/internal/round", From: 1, To: 0, Kind: review.CodebaseViolatesRule, Rule: "go_internal"}},
		},
	}
	configureTestHandler = func(h *Handler) {
		h.index, h.budget, h.filters = fakeIndexSource{plan: plan}, review.DefaultContextBudget(), []string{"gen/**"}
	}
	defer func() { configureTestHandler = nil }()
	result := assembleTextFallback(t, base, head)
	if result.failure != 0 {
		t.Fatalf("assembly failed: %s", result.failure)
	}
	for key := range result.sources {
		if strings.HasPrefix(key, "gen/scale.go|") {
			t.Fatalf("the filtered file was supplied as %s", key)
		}
	}
	for _, key := range []string{"calc/div.go|changed_hunk", "calc/div.go|enclosing_symbol", "calc/half.go|direct_reference", "calc/div_test.go|related_test"} {
		if _, ok := result.sources[key]; !ok {
			t.Fatalf("%s is missing: %v", key, slices.Sorted(maps.Keys(result.sources)))
		}
	}
	if !result.omissionSet["gen/scale.go|path_filter"] {
		t.Fatalf("the filtered change has no path_filter omission: %v", result.omissionSet)
	}
	payload := result.request.Payload()
	packet := result.assembly.Packet
	if err := review.ValidateContextPacketRequest(payload, packet.Identity(), packet.ReviewScopeIdentity(), packet.MemoryScopeIdentity(), packet.MemoryIdentity(), result.assembly.Snapshot, packet.EvidenceItems()); err != nil {
		t.Fatalf("assembled context rejected: %v", err)
	}
	if strings.Contains(string(payload), "Scale doubles") || strings.Contains(string(payload), "x * 3") {
		t.Fatal("content of the filtered file was sent")
	}
	summary, err := review.ContextManifestOf(payload)
	if err != nil {
		t.Fatal(err)
	}
	filtered := map[review.ContextStage]int{}
	for _, omitted := range summary.Omitted {
		if omitted.Reason == review.ContextOmittedPathFilter {
			filtered[omitted.Stage] = omitted.Count
		}
	}
	if filtered[review.ContextStageEnclosingSymbol] != 1 || filtered[review.ContextStageDirectReference] != 1 || filtered[review.ContextStageRepositoryMap] != 40 || len(summary.Omitted) > 36 {
		t.Fatalf("manifest omissions: %+v", summary.Omitted)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil {
		t.Fatal(err)
	}
	if c := summary.Codebase; c == nil || !c.Included || c.Files != 1 || c.Boundaries != 0 || strings.Contains(string(fields["codebase"]), "gen/scale.go") || !strings.Contains(string(fields["codebase"]), "calc/div.go") {
		t.Fatalf("codebase account %+v, object %s", summary.Codebase, fields["codebase"])
	}
	if sources := len(packet.Sources()); 2*sources+len(packet.SourceOmissions()) > 128 {
		t.Fatalf("the packet needs %d scanned source and omission fields", 2*sources+len(packet.SourceOmissions()))
	}
}

func TestWithPathFiltersBindsTheGlobsIntoTheHandlerIdentity(t *testing.T) {
	store, _ := artifact.NewMemoryStore(artifact.ProtectionProcessPrivate, 16)
	clock := contextTestClock{time.UnixMilli(230)}
	calls, requestIdentity := 0, ""
	authorizer := contextTestAuthorizer{identity: strings.Repeat("5", 64), calls: &calls, requestIdentity: &requestIdentity}
	plain, err := NewHandler(store, clock, authorizer, contextTestSanitizer{})
	if err != nil {
		t.Fatal(err)
	}
	bound, err := plain.WithPathFilters([]string{"docs/generated/**"})
	if err != nil || bound.Validate() != nil || bound.HandlerIdentity() == plain.HandlerIdentity() {
		t.Fatalf("WithPathFilters() = %v", err)
	}
	other, err := plain.WithPathFilters([]string{"**/*.snap"})
	if err != nil || other.HandlerIdentity() == bound.HandlerIdentity() {
		t.Fatal("different filters share a handler identity")
	}
	for name, globs := range map[string][]string{"none": nil, "invalid": {"../x"}, "too many": slices.Repeat([]string{"a/**"}, 33)} {
		if _, err := plain.WithPathFilters(globs); err == nil {
			t.Fatalf("%s: filters were bound", name)
		}
	}
	if _, err := bound.WithPathFilters([]string{"a/**"}); err == nil {
		t.Fatal("a second set of filters was bound")
	}
	packetOnly, _ := NewPacketOnlyHandler(store, clock)
	if _, err := packetOnly.WithPathFilters([]string{"a/**"}); err == nil {
		t.Fatal("a packet-only handler took filters")
	}
	if plain.filters != nil {
		t.Fatal("WithPathFilters changed the receiver")
	}
}
