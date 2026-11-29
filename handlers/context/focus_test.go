package context

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/artifact"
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
		Items: []review.ContextPlanItem{
			{Stage: review.ContextStageEnclosingSymbol, Path: "a.go"},
			{Stage: review.ContextStageDirectReference, Path: "b.go", Depth: 1},
			{Stage: review.ContextStageDirectReference, Path: "c.go", Depth: 2},
			{Stage: review.ContextStageRelatedTest, Path: "a_test.go", Depth: 1},
			{Stage: review.ContextStageRepositoryMap, Path: "d.go"},
		},
		StageOmitted: map[review.ContextStage]int{review.ContextStageRepositoryMap: 3, review.ContextStageDirectReference: 1},
	})
	paths := []string{}
	for _, item := range plan.Items {
		paths = append(paths, item.Path)
	}
	if !slices.Equal(paths, []string{"a.go", "b.go", "a_test.go"}) || len(plan.StageOmitted) != 1 {
		t.Fatalf("plan %s, omitted %v", strings.Join(paths, " "), plan.StageOmitted)
	}
}
