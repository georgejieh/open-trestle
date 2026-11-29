package context

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/artifact"
	"github.com/georgejieh/open-trestle/controlplane"
	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/internal/review"
)

// The focus is bound into the handler identity, once, and only a handler that
// grants routes takes one.
func TestFindingFocusIsBoundIntoTheHandler(t *testing.T) {
	store, _ := artifact.NewMemoryStore(artifact.ProtectionProcessPrivate, 16)
	clock := contextTestClock{time.UnixMilli(230)}
	calls, requestIdentity := 0, ""
	authorizer := contextTestAuthorizer{identity: strings.Repeat("5", 64), calls: &calls, requestIdentity: &requestIdentity}
	plain, err := NewHandler(store, clock, authorizer, contextTestSanitizer{})
	if err != nil {
		t.Fatal(err)
	}
	identities := map[string]bool{plain.HandlerIdentity(): true}
	for _, focus := range []findingFocus{{path: "a.go"}, {path: "b.go"}, {path: "a.go", evidence: []string{"x"}}} {
		bound, err := plain.WithFindingFocus(focus.path, focus.evidence)
		if err != nil || bound.Validate() != nil || identities[bound.HandlerIdentity()] {
			t.Fatalf("focus %+v: %v", focus, err)
		}
		identities[bound.HandlerIdentity()] = true
		if _, err := bound.WithFindingFocus(focus.path, focus.evidence); err == nil {
			t.Fatal("a second focus was bound")
		}
	}
	one, _ := plain.WithFindingFocus("a.go", []string{"y", "x", "y"})
	two, _ := plain.WithFindingFocus("a.go", []string{"x", "y"})
	if one.HandlerIdentity() != two.HandlerIdentity() {
		t.Fatal("the order of the evidence changed the identity")
	}
	if _, err := plain.WithFindingFocus("../a.go", nil); err == nil {
		t.Fatal("a path outside the repository was bound")
	}
	if _, err := plain.WithFindingFocus("a.go", make([]string, maximumFocusEvidence+1)); err == nil {
		t.Fatal("unbounded evidence was bound")
	}
	packetOnly, err := NewPacketOnlyHandler(store, clock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := packetOnly.WithFindingFocus("a.go", nil); err == nil {
		t.Fatal("a packet-only handler took a focus")
	}
}

// A focused plan keeps the enclosing symbols, direct references and related
// tests, and neither the repository map nor uses of uses.
func TestFindingFocusKeepsDirectContext(t *testing.T) {
	plan := findingFocus{}.plan(review.ContextPlan{
		State: review.ContextIndexUsed,
		Items: []review.ContextPlanItem{
			{Stage: review.ContextStageEnclosingSymbol, Path: "a.go"},
			{Stage: review.ContextStageDirectReference, Path: "b.go", Depth: 1},
			{Stage: review.ContextStageDirectReference, Path: "c.go", Depth: 2},
			{Stage: review.ContextStageRelatedTest, Path: "a_test.go", Depth: 1},
			{Stage: review.ContextStageRepositoryMap, Path: "d.go"},
		},
		StageOmitted: map[review.ContextStage]int{review.ContextStageRepositoryMap: 3, review.ContextStageDirectReference: 1},
	}, review.ContextPlan{})
	paths := []string{}
	for _, item := range plan.Items {
		paths = append(paths, item.Path)
	}
	if !slices.Equal(paths, []string{"a.go", "b.go", "a_test.go"}) || len(plan.StageOmitted) != 1 {
		t.Fatalf("plan %s, omitted %v", strings.Join(paths, " "), plan.StageOmitted)
	}
}

// The cited sources of a focused packet, and the changed lines a cited
// deletion lies beside, come before everything else that competes for its
// room, whatever their stage, and are never left out in silence.
func TestFindingFocusKeepsCitedSourcesFirst(t *testing.T) {
	source := func(stage review.ContextStage, path string, size int) review.ContextSource {
		t.Helper()
		content := []byte(strings.Repeat("x", size-1) + "\n")
		value, failure := bindIndexSource(review.ContextPlanItem{Stage: stage, Path: path, StartLine: 1}, content, content, 1)
		if failure != 0 {
			t.Fatalf("%s: %v", path, failure)
		}
		return value
	}
	deletion := func(path string, headLine int) review.ContextSource {
		t.Helper()
		content := []byte("gone\n")
		file, err := evidence.NewRepositoryFile(path, content)
		if err != nil {
			t.Fatal(err)
		}
		lines, _ := evidence.NewSourceRange(path, 1, 1)
		binding, err := evidence.BindSourceSlice(file, content, lines, content)
		if err != nil {
			t.Fatal(err)
		}
		item, _ := evidence.NewEvidenceItem(binding.Identity(), evidence.EvidenceKindSource, binding.SliceDigest(), lines)
		value, err := review.NewRemovedLinesContextSource(item, content, binding, headLine)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	hunk, rival, anchor := source(review.ContextStageChangedHunk, "a.go", 40), source(review.ContextStageChangedHunk, "a.go", 90), source(review.ContextStageChangedHunk, "b.go", 50)
	removed, use, instructions := deletion("b.go", 1), source(review.ContextStageDirectReference, "c.go", 100), source(review.ContextStageRepositoryContext, "AGENTS.md", 30)
	candidates := []review.ContextSource{rival, hunk, anchor, removed, instructions, use}
	focus := findingFocus{path: "a.go", evidence: []string{hunk.ReferenceID(), removed.ReferenceID(), use.ReferenceID()}}
	paths := func(sources []review.ContextSource) string {
		out := []string{}
		for _, value := range sources {
			out = append(out, value.EvidenceItem().SourceRange().Path())
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	limits := func(size int) review.ContextLimits {
		t.Helper()
		value, err := review.NewContextLimits(uint32(size), 0)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	needed := hunk.SizeBytes() + removed.SizeBytes() + anchor.SizeBytes() + use.SizeBytes()
	kept, omissions, failure := focus.fit(candidates, limits(needed+30), nil)
	if failure != 0 || paths(kept) != "AGENTS.md a.go b.go b.go c.go" || len(omissions) != 1 || omissions[0].Path() != "a.go" || omissions[0].Reason() != "packet_budget" {
		t.Fatalf("kept %s, omitted %v, %v", paths(kept), omissions, failure)
	}
	kept, omissions, failure = focus.fit(candidates, limits(needed), nil)
	if failure != 0 || paths(kept) != "a.go b.go b.go c.go" || len(omissions) != 2 || omissions[1].Reason() != "repository_instruction_packet_budget" {
		t.Fatalf("kept %s, omitted %v, %v", paths(kept), omissions, failure)
	}
	if _, _, failure = focus.fit(candidates, limits(needed-1), nil); failure != controlplane.RunFailureInvalidInput {
		t.Fatalf("cited sources that do not fit: %v", failure)
	}
	if missing := focus.missing([]review.ContextSource{hunk, removed}); !slices.Equal(missing, []string{use.ReferenceID()}) {
		t.Fatalf("missing %v", missing)
	}
}
