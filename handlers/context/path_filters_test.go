package context

import (
	"context"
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
	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/internal/provider"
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
			for _, stage := range []string{"changed_hunk", "removed_lines"} {
				if _, ok := result.sources[main+"|"+stage]; ok {
					t.Fatalf("%s was supplied as a %s", main, stage)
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

// Filters that match nothing change no source, index context included, and
// no source of either packet carries not_reviewed.
func TestPathFilterThatMatchesNothingChangesNoSource(t *testing.T) {
	base, head := indexFiles()
	plain := assembleWithIndex(t, fakeIndexSource{plan: indexPlan()}, review.DefaultContextBudget())
	configureTestHandler = func(h *Handler) {
		h.index, h.budget, h.filters = fakeIndexSource{plan: indexPlan()}, review.DefaultContextBudget(), []string{"docs/generated/**", "**/*.snap"}
	}
	defer func() { configureTestHandler = nil }()
	filtered := assembleTextFallback(t, base, head)
	if plain.failure != 0 || filtered.failure != 0 {
		t.Fatalf("failure=%s, %s", plain.failure, filtered.failure)
	}
	keys := func(sources map[string]review.ContextSource) []string { return slices.Sorted(maps.Keys(sources)) }
	if !slices.Equal(keys(plain.sources), keys(filtered.sources)) || !maps.Equal(plain.omissionSet, filtered.omissionSet) {
		t.Fatalf("sources %v, omissions %v; without filters %v, %v", keys(filtered.sources), filtered.omissionSet, keys(plain.sources), plain.omissionSet)
	}
	if _, ok := plain.sources["calc/half.go|direct_reference"]; !ok {
		t.Fatalf("no index context: %v", keys(plain.sources))
	}
	for key, source := range plain.sources {
		if filtered.sources[key].Identity() != source.Identity() {
			t.Fatalf("%s differs with filters that match nothing", key)
		}
	}
	for _, result := range []textFallbackResult{plain, filtered} {
		if strings.Contains(string(result.request.Payload()), "not_reviewed") {
			t.Fatal("a packet without filtered files carries not_reviewed")
		}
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

// focusedIndexSource returns its plan for any paths and records the paths it
// was asked to plan for.
type focusedIndexSource struct {
	fakeIndexSource
	paths *[]string
}

func (s focusedIndexSource) FocusedContextPlan(_ context.Context, _ evidence.RepositoryIdentity, _, _ evidence.RevisionIdentity, paths []string) (review.ContextPlan, error) {
	*s.paths = slices.Clone(paths)
	return s.plan, s.err
}

// A reviewed change that calls into filtered files gets their definitions as
// context, read at head and marked not_reviewed, while the filtered file's
// own change is not reviewed: index context is planned for the reviewed files
// alone, and the codebase facts list only the reviewed changed files and the
// imports and features they touch. A candidate located in a filtered file,
// changed or not, is dropped and counted; one located in the reviewed change
// that cites them is kept.
func TestPathFiltersKeepFilteredFilesAsContext(t *testing.T) {
	const scaleBase = "package gen\n\n// Scale doubles.\nfunc Scale(x int) int {\n\treturn x * 2\n}\n"
	const scaleHead = "package gen\n\n// Scale triples.\nfunc Scale(x int) int {\n\treturn x * 3\n}\n"
	const table = "package gen\n\n// Rows is the table height.\nconst Rows = 4\n"
	base, head := indexFiles()
	base["gen/scale.go"], head["gen/scale.go"] = []byte(scaleBase), []byte(scaleHead)
	base["gen/table.go"], head["gen/table.go"] = []byte(table), []byte(table)
	plan := indexPlan()
	plan.Items = append(plan.Items,
		review.ContextPlanItem{Stage: review.ContextStageDirectReference, Path: "gen/scale.go", StartLine: 3, EndLine: 6, Rank: 2, Depth: 1},
		review.ContextPlanItem{Stage: review.ContextStageDirectReference, Path: "gen/table.go", StartLine: 3, EndLine: 4, Rank: 3, Depth: 1},
	)
	plan.Codebase = &review.CodebaseFacts{
		BaseCommit: strings.Repeat("c", 40), Complete: true, Rules: []string{"go_internal"}, Owners: []string{"@calc"},
		Modules: []review.CodebaseModule{{Root: "calc", Languages: []string{"go"}, Files: 3, Owners: []int{0}}, {Root: "gen", Languages: []string{"go"}, Files: 1}},
		Change: review.CodebaseChange{Complete: true,
			Files: []review.CodebaseFile{{Path: "calc/div.go", Module: 0, Owners: []int{0}}, {Path: "gen/scale.go", Module: 1}},
			Boundaries: []review.CodebaseBoundary{
				{Path: "calc/div.go", Line: 4, Import: "example.com/gen/internal/scale", From: 0, To: 1, Kind: review.CodebaseViolatesRule, Rule: "go_internal"},
				{Path: "gen/scale.go", Line: 5, Import: "example.com/calc/internal/round", From: 1, To: 0, Kind: review.CodebaseViolatesRule, Rule: "go_internal"},
			},
			Features: []review.CodebaseFeature{
				{Change: "added", Kind: "http_route", Framework: "net_http", Name: "/divide", Path: "calc/div.go", Line: 4, Module: 0},
				{Change: "added", Kind: "cli_command", Framework: "cobra", Name: "rescale", Path: "gen/scale.go", Line: 5, Module: 1},
			},
		},
	}
	var planned []string
	configureTestHandler = func(h *Handler) {
		h.index, h.budget, h.filters = focusedIndexSource{fakeIndexSource{plan: plan}, &planned}, review.DefaultContextBudget(), []string{"gen/**"}
	}
	defer func() { configureTestHandler = nil }()
	result := assembleTextFallback(t, base, head)
	if result.failure != 0 {
		t.Fatalf("assembly failed: %s", result.failure)
	}
	if !slices.Equal(planned, []string{"calc/div.go"}) {
		t.Fatalf("index context was planned for %v", planned)
	}
	definition, ok := result.sources["gen/scale.go|direct_reference"]
	if !ok || !strings.Contains(string(definition.Content()), "x * 3") {
		t.Fatalf("the filtered file's head definition is not context: %v", slices.Sorted(maps.Keys(result.sources)))
	}
	rows, ok := result.sources["gen/table.go|direct_reference"]
	if !ok || !definition.NotReviewed() || !rows.NotReviewed() {
		t.Fatalf("filtered context is not marked not_reviewed: sources %v", slices.Sorted(maps.Keys(result.sources)))
	}
	if _, ok := result.sources["gen/scale.go|changed_hunk"]; ok || !result.omissionSet["gen/scale.go|path_filter"] {
		t.Fatalf("the filtered change was reviewed: sources %v, omissions %v", slices.Sorted(maps.Keys(result.sources)), result.omissionSet)
	}
	for _, key := range []string{"calc/div.go|changed_hunk", "calc/div.go|enclosing_symbol", "calc/half.go|direct_reference"} {
		if source, ok := result.sources[key]; !ok || source.NotReviewed() {
			t.Fatalf("%s is missing or marked not_reviewed: %v", key, slices.Sorted(maps.Keys(result.sources)))
		}
	}
	payload := result.request.Payload()
	packet := result.assembly.Packet
	if err := review.ValidateContextPacketRequest(payload, packet.Identity(), packet.ReviewScopeIdentity(), packet.MemoryScopeIdentity(), packet.MemoryIdentity(), result.assembly.Snapshot, packet.EvidenceItems()); err != nil {
		t.Fatalf("assembled context rejected: %v", err)
	}
	summary, err := review.ContextManifestOf(payload)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil {
		t.Fatal(err)
	}
	codebase := string(fields["codebase"])
	if c := summary.Codebase; c == nil || !c.Included || c.Files != 1 || c.Boundaries != 1 || c.Features != 1 || strings.Contains(codebase, "gen/scale.go") || strings.Contains(codebase, "example.com/calc/internal/round") ||
		strings.Contains(codebase, "rescale") || !strings.Contains(codebase, "example.com/gen/internal/scale") || !strings.Contains(codebase, `"name":"/divide"`) {
		t.Fatalf("codebase account %+v, object %s", summary.Codebase, codebase)
	}
	if fields := 2*len(packet.Sources()) + len(packet.SourceOmissions()); fields > 128 {
		t.Fatalf("the packet needs %d scanned source and omission fields", fields)
	}
	var wire struct {
		Sources []struct {
			SourceID    string `json:"source_id"`
			NotReviewed bool   `json:"not_reviewed"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(payload, &wire); err != nil {
		t.Fatal(err)
	}
	var marked []string
	for _, source := range wire.Sources {
		if source.NotReviewed {
			marked = append(marked, source.SourceID)
		}
	}
	if !slices.Equal(slices.Sorted(slices.Values(marked)), slices.Sorted(slices.Values([]string{definition.ReferenceID(), rows.ReferenceID()}))) {
		t.Fatalf("not_reviewed sources %v", marked)
	}

	hunk := result.sources["calc/div.go|changed_hunk"]
	candidate := func(title string, at review.ContextSource, cited ...review.ContextSource) string {
		line := at.EvidenceItem().SourceRange().StartLine()
		ids := make([]string, len(cited))
		for index, source := range cited {
			ids[index] = source.ReferenceID()
		}
		encodedIDs, _ := json.Marshal(ids)
		return fmt.Sprintf(`{"title":%q,"claim":"The value is wrong.","category":"correctness","severity_hint":"high","source_range":{"source_id":%q,"start_line":%d,"end_line":%d},"evidence_ids":%s}`, title, at.ReferenceID(), line, line, encodedIDs)
	}
	document := `{"schema_version":2,"candidates":[` + strings.Join([]string{
		candidate("In the filtered change", definition, definition),
		candidate("In the filtered unchanged file", rows, rows),
		candidate("In the reviewed change", hunk, hunk, definition, rows),
	}, ",") + `]}`
	part, _ := provider.NewResponsePart(provider.ResponsePartStructuredData, "application/json", []byte(document))
	response, _ := provider.NewResponse(provider.CapabilityReviewV1, provider.ResponseFinishStop, []provider.ResponsePart{part}, provider.NewUnknownRouteTokenUsage())
	candidates, err := review.ParseContextCandidateBatch(response, payload, result.assembly.Snapshot, packet.EvidenceItems())
	if err != nil || len(candidates.Findings()) != 1 || candidates.NotReviewedAnchorOmittedCount() != 2 || candidates.RepositoryContextAnchorOmittedCount() != 0 {
		t.Fatalf("candidate admission: err=%v", err)
	}
	if kept := candidates.Findings()[0]; kept.SourceReferenceID() != hunk.ReferenceID() || len(kept.EvidenceIDs()) != 3 {
		t.Fatalf("kept candidate %s cites %v", kept.SourceReferenceID(), kept.EvidenceIDs())
	}
	encoded, err := review.EncodeCandidateBatch(candidates)
	if err != nil || !strings.Contains(string(encoded), `"not_reviewed_anchor_omitted":2`) {
		t.Fatalf("encoded batch: %v", err)
	}
	if decoded, err := review.ParseEncodedCandidateBatch(encoded); err != nil || decoded.Identity() != candidates.Identity() || decoded.NotReviewedAnchorOmittedCount() != 2 {
		t.Fatalf("decoded batch: %v", err)
	}
	if _, err := review.NewVerificationRequestContext(payload, packet.Identity(), packet.ReviewScopeIdentity(), packet.MemoryScopeIdentity(), packet.MemoryIdentity(), result.assembly.Snapshot, packet.EvidenceItems(), candidates); err != nil {
		t.Fatalf("verification request: %v", err)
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
