package review

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/internal/memory"
	"github.com/georgejieh/open-trestle/internal/provider"
)

// codebaseFacts are two base modules and a change that adds, in app, an
// import of an internal package of lib, and a file of a module the base
// lacks.
func codebaseFacts() *CodebaseFacts {
	return &CodebaseFacts{
		BaseCommit: strings.Repeat("b", 40), Complete: true, Rules: []string{"go_internal"}, Owners: []string{"@app", "@lib"},
		Modules: []CodebaseModule{
			{Root: "app", Level: 1, Languages: []string{"go"}, Files: 2, Owners: []int{0}},
			{Root: "lib", Languages: []string{"go"}, Files: 3, Owners: []int{1}},
		},
		Edges: []CodebaseEdge{{From: 0, To: 1, Imports: 2}},
		Change: CodebaseChange{Complete: true,
			Files:      []CodebaseFile{{Path: "app/main.go", Module: 0, Owners: []int{0}}, {Path: "tools/gen.go", Module: 2}},
			NewModules: []string{"tools"},
			Boundaries: []CodebaseBoundary{{Path: "app/main.go", Line: 3, Import: "example.com/lib/internal/secret", From: 0, To: 1, Kind: CodebaseViolatesRule, Rule: "go_internal"}},
		},
	}
}

// featureFacts are codebaseFacts with the features the change touches: in
// app a route it adds and a command it removes, and in tools a program main
// it changes.
func featureFacts() *CodebaseFacts {
	facts := codebaseFacts()
	facts.Change.Features = []CodebaseFeature{
		{Change: "added", Kind: "http_route", Framework: "net_http", Method: "GET", Name: "/users/{id}", Path: "app/main.go", Line: 12, Module: 0},
		{Change: "changed", Kind: "program_main", Framework: "language", Path: "tools/gen.go", Line: 3, Module: 2},
		{Change: "removed", Kind: "cli_command", Framework: "cobra", Name: "serve", Path: "app/serve.go", Line: 20, Module: 0},
	}
	return facts
}

// featuresWire is the features list of featureFacts on the wire.
const featuresWire = `"features":[{"change":"added","kind":"http_route","framework":"net_http","method":"GET","name":"/users/{id}","path":"app/main.go","line":12,"module":"m1"},` +
	`{"change":"changed","kind":"program_main","framework":"language","path":"tools/gen.go","line":3,"module":"m3"},` +
	`{"change":"removed","kind":"cli_command","framework":"cobra","name":"serve","path":"app/serve.go","line":20,"module":"m1"}]`

func mustCodebase(t *testing.T, facts *CodebaseFacts, maxBytes int) ContextCodebase {
	t.Helper()
	codebase := NewContextCodebase(facts, maxBytes)
	if !codebase.Account().Included {
		t.Fatalf("codebase left out: %+v", codebase.Account())
	}
	return codebase
}

// codebasePacket binds the facts to the verification fixture's generation
// packet.
func codebasePacket(t *testing.T, facts *CodebaseFacts) (ContextPacket, []byte) {
	t.Helper()
	generation, _ := verificationContextFixture(t)
	bound, err := generation.WithCodebase(mustCodebase(t, facts, maxCodebaseBytes))
	if err != nil {
		t.Fatal(err)
	}
	request, err := bound.ProviderRequest()
	if err != nil {
		t.Fatal(err)
	}
	return bound, request.Payload()
}

func TestCodebaseOpensTheContextAndReachesTheVerifierUnchanged(t *testing.T) {
	generation, payload := codebasePacket(t, codebaseFacts())
	_, _, snapshot, _, _ := contextPacketFixture(t, "line ten\n")
	if !bytes.HasPrefix(payload, []byte(`{"contract":"open-trestle/review-context-packet","schema_version":15,"codebase":{"source":"repository_index","authority":"host_derived_facts","text_taint":"repository_controlled","base_commit_id":"`)) {
		t.Fatalf("the codebase object does not open the context: %.200s", payload)
	}
	if err := ValidateContextPacketRequest(payload, generation.Identity(), generation.ReviewScopeIdentity(), generation.MemoryScopeIdentity(), generation.MemoryIdentity(), snapshot, generation.EvidenceItems()); err != nil {
		t.Fatalf("a context with codebase facts is not admitted: %v", err)
	}
	fields := modelContractFields(t, payload)
	want := `{"source":"repository_index","authority":"host_derived_facts","text_taint":"repository_controlled","base_commit_id":"` + strings.Repeat("b", 40) + `",` +
		`"overview":{"complete":true,"modules":[{"id":"m1","root":"app","level":1,"languages":["go"],"files":2,"owners":["o1"]},{"id":"m2","root":"lib","level":0,"languages":["go"],"files":3,"owners":["o2"]}],` +
		`"edges":[{"from":"m1","to":"m2","imports":2}],"rules":["go_internal"],"owners":[{"id":"o1","name":"@app"},{"id":"o2","name":"@lib"}]},` +
		`"change":{"complete":true,"files":[{"path":"app/main.go","module":"m1","owners":["o1"]},{"path":"tools/gen.go","module":"m3"}],"new_modules":[{"id":"m3","root":"tools"}],` +
		`"boundaries":[{"path":"app/main.go","line":3,"import":"example.com/lib/internal/secret","from":"m1","to":"m2","kind":"violates_rule","rule":"go_internal"}]}}`
	if string(fields["codebase"]) != want {
		t.Fatalf("codebase =\n%s\nwant\n%s", fields["codebase"], want)
	}
	system, err := TrustedModelRequestInstructions(payload)
	if err != nil || system != candidateOutputInstructions || !strings.Contains(system, codebaseGenerationSentence) {
		t.Fatal("the generation system channel is not the pinned contract with the codebase sentence")
	}
	if _, err := generation.WithCodebase(mustCodebase(t, codebaseFacts(), maxCodebaseBytes)); err == nil {
		t.Fatal("a second codebase object was bound")
	}

	_, candidates := verificationContextFixture(t)
	packet, err := NewVerificationContextPacket(generation, candidates)
	if err != nil {
		t.Fatal(err)
	}
	request, _ := packet.ProviderRequest()
	reconstructed, err := NewVerificationRequestContext(payload, generation.Identity(), generation.ReviewScopeIdentity(), generation.MemoryScopeIdentity(), generation.MemoryIdentity(), snapshot, generation.EvidenceItems(), candidates)
	if err != nil || !bytes.Equal(reconstructed.Payload(), request.Payload()) {
		t.Fatalf("packet and durable verifier constructors disagree: %v", err)
	}
	if !bytes.HasPrefix(request.Payload(), []byte(`{"contract":"open-trestle/verification-context-packet","schema_version":16,"codebase":`+want+`,"task":`)) {
		t.Fatalf("the verifier does not receive the codebase facts first and unchanged: %.200s", request.Payload())
	}
	verifierSystem, err := TrustedModelRequestInstructions(request.Payload())
	if err != nil || verifierSystem != verificationOutputInstructions || !strings.Contains(verifierSystem, codebaseVerificationSentence) {
		t.Fatal("the verifier system channel is not the pinned contract with the codebase sentence")
	}
	if err := ValidateVerificationModelRequest(request, generation.ReviewScopeIdentity()); err != nil {
		t.Fatal(err)
	}
}

// The features a change touches follow its boundaries, in the order of the
// facts, and the context that lists them is admitted. A change that touches
// none adds nothing to the object or to its manifest account, so its bytes
// are those pinned above.
func TestCodebaseListsTheFeaturesAChangeTouches(t *testing.T) {
	generation, payload := codebasePacket(t, featureFacts())
	_, _, snapshot, _, _ := contextPacketFixture(t, "line ten\n")
	if err := ValidateContextPacketRequest(payload, generation.Identity(), generation.ReviewScopeIdentity(), generation.MemoryScopeIdentity(), generation.MemoryIdentity(), snapshot, generation.EvidenceItems()); err != nil {
		t.Fatalf("a context with touched features is not admitted: %v", err)
	}
	fields := modelContractFields(t, payload)
	want := `"boundaries":[{"path":"app/main.go","line":3,"import":"example.com/lib/internal/secret","from":"m1","to":"m2","kind":"violates_rule","rule":"go_internal"}],` + featuresWire + `}}`
	if !strings.HasSuffix(string(fields["codebase"]), want) {
		t.Fatalf("codebase =\n%s\nwant it to end with\n%s", fields["codebase"], want)
	}
	if a := mustCodebase(t, featureFacts(), maxCodebaseBytes).Account(); a.Features != 3 || a.FeaturesOmitted != 0 || a.OmittedFor() != nil || !a.Complete {
		t.Fatalf("account %+v", a)
	}
	plain := mustCodebase(t, codebaseFacts(), maxCodebaseBytes)
	object, _ := json.Marshal(plain.wire)
	account, _ := json.Marshal(codebaseAccountWire(plain.Account()))
	if bytes.Contains(object, []byte(`"features`)) || bytes.Contains(account, []byte(`"features`)) {
		t.Fatalf("a change without features carries them: %s %s", object, account)
	}
}

// A feature map that may lack features makes the change incomplete and
// names why. A change that says it is complete with a reason is not
// consistent, and neither is a reason the review does not know.
func TestCodebaseSaysWhenTheFeaturesMayBeIncomplete(t *testing.T) {
	facts := featureFacts()
	facts.Change.Complete, facts.Change.FeaturesIncomplete = false, []string{"feature_limit", "package_json_not_read"}
	codebase := mustCodebase(t, facts, maxCodebaseBytes)
	change, _ := json.Marshal(codebase.wire.Change)
	if a := codebase.Account(); a.Complete || a.Features != 3 || !bytes.HasPrefix(change, []byte(`{"complete":false,`)) ||
		!bytes.HasSuffix(change, []byte(`,"features_incomplete":["feature_limit","package_json_not_read"]}`)) {
		t.Fatalf("account %+v, change %s", a, change)
	}
	for name, mutate := range map[string]func(*CodebaseFacts){
		"complete with a reason": func(f *CodebaseFacts) { f.Change.FeaturesIncomplete = []string{"feature_limit"} },
		"unknown reason": func(f *CodebaseFacts) {
			f.Change.Complete, f.Change.FeaturesIncomplete = false, []string{"public_api_limit"}
		},
		"unsorted reasons": func(f *CodebaseFacts) {
			f.Change.Complete, f.Change.FeaturesIncomplete = false, []string{"razor_page_not_read", "feature_limit"}
		},
	} {
		facts := featureFacts()
		mutate(facts)
		if a := NewContextCodebase(facts, maxCodebaseBytes).Account(); a.Included || a.Reason != ContextCodebaseInconsistent {
			t.Errorf("%s: %+v", name, a)
		}
	}
}

// While the overview is not cut it depends on the base alone: two changes on
// one base carry the same overview bytes, and so share the opening of their
// requests. A cut overview keeps the modules nearest the change, so it can
// differ between changes, but the same facts at the same budget, as every
// member of one review set has, give the same bytes.
func TestCodebaseOverviewIsTheSameForEveryChangeOnOneBase(t *testing.T) {
	cut := func(facts *CodebaseFacts) []byte {
		encoded, err := json.Marshal(mustCodebase(t, facts, 600).wire)
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	near, far := chainFacts(), chainFacts()
	far.Change.Files = []CodebaseFile{{Path: "a9/x.go", Module: 9}}
	if a := mustCodebase(t, near, 600).Account(); a.ModulesOmitted == 0 {
		t.Fatalf("the overview at 600 bytes is not cut: %+v", a)
	}
	if !bytes.Equal(cut(near), cut(chainFacts())) {
		t.Fatal("the same facts at the same budget gave different bytes")
	}
	if bytes.Equal(cut(near), cut(far)) {
		t.Fatal("a cut overview does not follow the change")
	}
	other := codebaseFacts()
	other.Change = CodebaseChange{Complete: true, Files: []CodebaseFile{{Path: "lib/lib.go", Module: 1, Owners: []int{1}}}}
	overview := func(facts *CodebaseFacts) []byte {
		codebase := mustCodebase(t, facts, maxCodebaseBytes)
		encoded, err := json.Marshal(codebase.wire.Overview)
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	if !bytes.Equal(overview(codebaseFacts()), overview(other)) {
		t.Fatal("the overview depends on the change")
	}
	_, first := codebasePacket(t, codebaseFacts())
	_, second := codebasePacket(t, other)
	at := bytes.Index(first, []byte(`"change":`))
	if at < 0 || !bytes.Equal(first[:at], second[:at]) {
		t.Fatal("two changes on one base do not share the opening of their requests")
	}
}

// chainFacts are modules a0 to a9, each importing the next, and z, which no
// edge reaches; the change is in a3.
func chainFacts() *CodebaseFacts {
	facts := &CodebaseFacts{BaseCommit: strings.Repeat("c", 40), Complete: true, Rules: []string{}, Change: CodebaseChange{Complete: true}}
	for i := 0; i < 10; i++ {
		facts.Modules = append(facts.Modules, CodebaseModule{Root: fmt.Sprintf("a%d", i), Languages: []string{"go"}, Files: 1, Level: 9 - i})
		if i < 9 {
			facts.Edges = append(facts.Edges, CodebaseEdge{From: i, To: i + 1, Imports: 1})
		}
	}
	facts.Modules = append(facts.Modules, CodebaseModule{Root: "z", Files: 1})
	facts.Change.Files = []CodebaseFile{{Path: "a3/x.go", Module: 3}}
	return facts
}

func codebaseRoots(c ContextCodebase) []string {
	roots := []string{}
	for _, m := range c.wire.Overview.Modules {
		roots = append(roots, m.Root)
	}
	return roots
}

// Over its budget the overview drops modules by their distance from the
// change, the farthest first, and the manifest account says how many.
func TestCodebaseBudgetDropsTheFarthestModulesFirst(t *testing.T) {
	f, skipped, ok := chainFacts().cleaned()
	if !ok || skipped.any() {
		t.Fatal("chain facts are not valid")
	}
	change, named, owners := f.changeWire(skipped, MaxCodebaseFiles, maxCodebaseBoundaries, maxCodebaseFeatures)
	order := f.nearestFirst(named)
	if want := []int{3, 2, 4, 1, 5, 0, 6, 7, 8, 9, 10}; !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	size := func(n int) int { return codebaseWireBytes(f.wire(skipped, order[:n], true, change, owners)) }
	for _, test := range []struct {
		keep  int
		roots []string
	}{
		{10, []string{"a0", "a1", "a2", "a3", "a4", "a5", "a6", "a7", "a8", "a9"}},
		{5, []string{"a1", "a2", "a3", "a4", "a5"}},
		{1, []string{"a3"}},
	} {
		codebase := NewContextCodebase(chainFacts(), size(test.keep))
		account := codebase.Account()
		if !reflect.DeepEqual(codebaseRoots(codebase), test.roots) || account.ModulesOmitted != 11-test.keep || account.Reason != "" ||
			!reflect.DeepEqual(account.OmittedFor(), []string{CodebaseOmittedByteBudget}) || codebase.wire.Overview.ModulesOmitted != 11-test.keep {
			t.Fatalf("keep %d: roots %v, account %+v", test.keep, codebaseRoots(codebase), account)
		}
		if len(codebase.wire.Overview.Edges) != test.keep-1 {
			t.Fatalf("keep %d: %d edges", test.keep, len(codebase.wire.Overview.Edges))
		}
	}
	whole := NewContextCodebase(chainFacts(), maxCodebaseBytes)
	if a := whole.Account(); len(codebaseRoots(whole)) != 11 || a.ModulesOmitted != 0 || a.Reason != "" || a.OmittedFor() != nil || !a.Complete {
		t.Fatalf("whole account %+v", a)
	}
	// Below what the change's own module needs, the object is left out.
	if a := NewContextCodebase(chainFacts(), size(1)-1).Account(); a.Included || a.Reason != ContextCodebaseBudget {
		t.Fatalf("too small a budget: %+v", a)
	}
}

// When the change's own modules leave too few bytes, the change lists fewer
// features, the last first, before it lists fewer files, and the account
// counts the features it left out.
func TestCodebaseBudgetDropsFeaturesBeforeFiles(t *testing.T) {
	f, skipped, ok := featureFacts().cleaned()
	if !ok || skipped.any() {
		t.Fatal("feature facts are not valid")
	}
	size := func(features, files int) int {
		change, named, owners := f.changeWire(skipped, files, maxCodebaseBoundaries, features)
		return codebaseWireBytes(f.wire(skipped, f.nearestFirst(named), false, change, owners))
	}
	all := len(f.Change.Features)
	for _, test := range []struct {
		maxBytes, features, files int
	}{
		{size(all, 2), all, 2},
		{size(all, 2) - 1, all - 1, 2},
		{size(0, 2), 0, 2},
		{size(0, 2) - 1, 0, 1},
	} {
		codebase := NewContextCodebase(featureFacts(), test.maxBytes)
		a := codebase.Account()
		if !a.Included || a.Features != test.features || a.FeaturesOmitted != all-test.features || a.Files != test.files || a.Boundaries != 1 {
			t.Fatalf("%d bytes: account %+v", test.maxBytes, a)
		}
		if test.features < all && !reflect.DeepEqual(a.OmittedFor(), []string{CodebaseOmittedByteBudget}) {
			t.Fatalf("%d bytes: omitted for %v", test.maxBytes, a.OmittedFor())
		}
		if test.features > 0 && codebase.wire.Change.Features[test.features-1].Change != f.Change.Features[test.features-1].Change {
			t.Fatalf("%d bytes: the features kept are not the first ones", test.maxBytes)
		}
	}
}

// The overview's roots and owner names are fields the secret scan reads, so
// they are bounded too: past the bound the farthest modules go.
func TestCodebaseOverviewKeepsWithinItsScannedFields(t *testing.T) {
	facts := &CodebaseFacts{BaseCommit: strings.Repeat("d", 40), Complete: true, Change: CodebaseChange{Complete: true}}
	for i := 0; i < 40; i++ {
		facts.Modules = append(facts.Modules, CodebaseModule{Root: fmt.Sprintf("m%02d", i), Files: 1})
	}
	facts.Change.Files = []CodebaseFile{{Path: "m39/x.go", Module: 39}}
	codebase := NewContextCodebase(facts, maxCodebaseBytes)
	roots := codebaseRoots(codebase)
	if a := codebase.Account(); len(roots) != maxCodebaseOverviewFields || roots[len(roots)-1] != "m39" || roots[0] != "m00" || a.ModulesOmitted != 8 ||
		!reflect.DeepEqual(a.OmittedFor(), []string{CodebaseOmittedFieldBound}) {
		t.Fatalf("roots %v account %+v", roots, a)
	}
	// The packet's own fields come first: with less room the object is cut
	// further, and with none it is left out.
	cut := codebase.Within(20)
	if a := cut.Account(); !a.Included || codebaseFields(cut.wire) > 20 || a.ModulesOmitted != 21 || !a.FieldBound || a.ByteBudget {
		t.Fatalf("within 20 fields: %+v", a)
	}
	if a := codebase.Within(0).Account(); a.Included || a.Reason != ContextCodebaseFields {
		t.Fatalf("within no fields: %+v", a)
	}
}

// The change lists its first files, boundaries and features up to their
// bounds and counts the rest, with those past the caps of the index.
func TestCodebaseChangeCountsWhatItDoesNotList(t *testing.T) {
	facts := codebaseFacts()
	facts.Change.Files, facts.Change.Boundaries = nil, nil
	for i := 0; i < MaxCodebaseFiles+3; i++ {
		facts.Change.Files = append(facts.Change.Files, CodebaseFile{Path: fmt.Sprintf("app/f%d.go", i), Module: 0})
	}
	for i := 0; i < maxCodebaseBoundaries+2; i++ {
		facts.Change.Boundaries = append(facts.Change.Boundaries, CodebaseBoundary{Path: "app/main.go", Line: i + 1, Import: "example.com/lib", From: 0, To: 1, Kind: CodebaseNewModuleEdge})
	}
	for i := 0; i < maxCodebaseFeatures+2; i++ {
		facts.Change.Features = append(facts.Change.Features, CodebaseFeature{Change: "added", Kind: "cli_command", Framework: "cobra", Name: fmt.Sprintf("c%d", i), Path: "app/main.go", Line: i + 1, Module: 0})
	}
	facts.Change.BoundariesNotListed, facts.Change.FeaturesNotListed = 5, 4
	a := NewContextCodebase(facts, maxCodebaseBytes).Account()
	if a.Files != MaxCodebaseFiles || a.FilesOmitted != 3 || a.Boundaries != maxCodebaseBoundaries || a.BoundariesOmitted != 7 ||
		a.Features != maxCodebaseFeatures || a.FeaturesOmitted != 6 || a.Reason != "" ||
		!reflect.DeepEqual(a.OmittedFor(), []string{CodebaseOmittedEvidenceCap, CodebaseOmittedFeatureCap, CodebaseOmittedFieldBound}) {
		t.Fatalf("account %+v", a)
	}
}

// Boundaries are listed rule violations first, then cycles, reversed
// directions and new edges, whatever order the facts give them in, both
// when all are listed and when the bound keeps the first ones.
func TestCodebaseListsBoundariesInKindOrder(t *testing.T) {
	facts := codebaseFacts()
	edge := func(kind string, line int) CodebaseBoundary {
		return CodebaseBoundary{Path: "app/main.go", Line: line, Import: "example.com/lib", From: 0, To: 1, Kind: kind}
	}
	violation := facts.Change.Boundaries[0]
	facts.Change.Boundaries = []CodebaseBoundary{edge(CodebaseNewModuleEdge, 9), edge(CodebaseReversesDirection, 8), edge(CodebaseCreatesCycle, 7), violation}
	kinds := func(c ContextCodebase) []string {
		out := []string{}
		for _, b := range c.wire.Change.Boundaries {
			out = append(out, b.Kind)
		}
		return out
	}
	if got := kinds(mustCodebase(t, facts, maxCodebaseBytes)); !reflect.DeepEqual(got, codebaseKinds) {
		t.Fatalf("kinds = %v", got)
	}
	for len(facts.Change.Boundaries) <= maxCodebaseBoundaries {
		facts.Change.Boundaries = append([]CodebaseBoundary{edge(CodebaseNewModuleEdge, 20+len(facts.Change.Boundaries))}, facts.Change.Boundaries...)
	}
	listed := mustCodebase(t, facts, maxCodebaseBytes)
	if got := kinds(listed); got[0] != CodebaseViolatesRule || got[1] != CodebaseCreatesCycle || got[2] != CodebaseReversesDirection || listed.Account().BoundariesOmitted != 1 {
		t.Fatalf("first %d kinds = %v, %+v", maxCodebaseBoundaries, got, listed.Account())
	}
}

// Facts whose commit, indexes, counts or closed sets are not valid are left
// out with their own reason, apart from a review without facts.
func TestCodebaseFactsThatAreNotConsistentAreLeftOut(t *testing.T) {
	if a := NewContextCodebase(nil, maxCodebaseBytes).Account(); a.Included || a.Reason != ContextCodebaseUnavailable {
		t.Fatalf("no facts: %+v", a)
	}
	for name, mutate := range map[string]func(*CodebaseFacts){
		"short commit":             func(f *CodebaseFacts) { f.BaseCommit = "abc" },
		"edge to no module":        func(f *CodebaseFacts) { f.Edges[0].To = 5 },
		"edge to itself":           func(f *CodebaseFacts) { f.Edges[0].To = 0 },
		"owner past the table":     func(f *CodebaseFacts) { f.Modules[0].Owners = []int{2} },
		"unsorted owners":          func(f *CodebaseFacts) { f.Modules[0].Owners = []int{1, 0} },
		"unknown rule":             func(f *CodebaseFacts) { f.Rules = []string{"layering"} },
		"unknown incomplete token": func(f *CodebaseFacts) { f.Complete, f.Incomplete = false, []string{"guess"} },
		"complete yet incomplete":  func(f *CodebaseFacts) { f.Incomplete = []string{"module_limit"} },
		"file in no module":        func(f *CodebaseFacts) { f.Change.Files[0].Module = 9 },
		"boundary to no module":    func(f *CodebaseFacts) { f.Change.Boundaries[0].To = 9 },
		"feature in no module":     func(f *CodebaseFacts) { f.Change.Features[0].Module = 9 },
		"negative count":           func(f *CodebaseFacts) { f.Change.FilesNotListed = -1 },
		"negative feature count":   func(f *CodebaseFacts) { f.Change.FeaturesNotListed = -1 },
	} {
		facts := featureFacts()
		mutate(facts)
		if a := NewContextCodebase(facts, maxCodebaseBytes).Account(); a.Included || a.Reason != ContextCodebaseInconsistent {
			t.Errorf("%s: %+v", name, a)
		}
	}
}

// One bad entry does not drop the facts: it is skipped and counted, and the
// account names inconsistent facts. A module skipped takes its edges and
// boundaries with it and leaves its files without a module.
func TestCodebaseSkipsAndCountsABadEntry(t *testing.T) {
	for name, test := range map[string]struct {
		mutate                                 func(*CodebaseFacts)
		modules, files, boundaries, newModules int
	}{
		"root that cleaning changes":     {func(f *CodebaseFacts) { f.Modules[0].Root = "app\x1b[2J" }, 1, 2, 0, 1},
		"blank root":                     {func(f *CodebaseFacts) { f.Modules[0].Root = " " }, 1, 2, 0, 1},
		"unknown language":               {func(f *CodebaseFacts) { f.Modules[0].Languages = []string{"Go Lang"} }, 1, 2, 0, 1},
		"path that cleaning changes":     {func(f *CodebaseFacts) { f.Change.Files[0].Path = "app/main‮.go" }, 2, 1, 1, 1},
		"new root that cleaning changes": {func(f *CodebaseFacts) { f.Change.NewModules[0] = "tools\n" }, 2, 2, 1, 0},
		"owner that cleaning changes":    {func(f *CodebaseFacts) { f.Owners[0] = "@app\x00" }, 2, 2, 1, 1},
		"unknown kind":                   {func(f *CodebaseFacts) { f.Change.Boundaries[0].Kind = "suspicious" }, 2, 2, 0, 1},
		"rule on a new edge":             {func(f *CodebaseFacts) { f.Change.Boundaries[0].Kind = CodebaseNewModuleEdge }, 2, 2, 0, 1},
		"new edge in a module": {func(f *CodebaseFacts) {
			f.Change.Boundaries[0].Kind, f.Change.Boundaries[0].Rule, f.Change.Boundaries[0].To = CodebaseNewModuleEdge, "", 0
		}, 2, 2, 0, 1},
		"boundary on line zero":        {func(f *CodebaseFacts) { f.Change.Boundaries[0].Line = 0 }, 2, 2, 0, 1},
		"boundary past the line bound": {func(f *CodebaseFacts) { f.Change.Boundaries[0].Line = maxCandidateSourceLine + 1 }, 2, 2, 0, 1},
		"empty import":                 {func(f *CodebaseFacts) { f.Change.Boundaries[0].Import = "" }, 2, 2, 0, 1},
		"import that cleaning changes": {func(f *CodebaseFacts) { f.Change.Boundaries[0].Import = " example.com/lib" }, 2, 2, 0, 1},
	} {
		facts := codebaseFacts()
		test.mutate(facts)
		codebase := NewContextCodebase(facts, maxCodebaseBytes)
		a, w := codebase.Account(), codebase.wire
		if !a.Included || !a.Inconsistent || a.Reason != "" || a.Modules != test.modules || a.Files != test.files || a.Boundaries != test.boundaries || len(w.Change.NewModules) != test.newModules ||
			a.ModulesOmitted != 2-test.modules || a.FilesOmitted != 2-test.files || a.BoundariesOmitted != 1-test.boundaries || !validCodebaseWire(w) {
			t.Errorf("%s: %+v", name, a)
		}
		encoded, _ := json.Marshal(w)
		if bytes.ContainsAny(encoded, "\x1b‮") || bytes.Contains(encoded, []byte(`\u001b`)) || bytes.Contains(encoded, []byte(`\u0000`)) {
			t.Errorf("%s: a skipped text reached the object: %s", name, encoded)
		}
	}
	// A rule may stay within one module.
	facts := codebaseFacts()
	facts.Change.Boundaries[0].To = 0
	if a := mustCodebase(t, facts, maxCodebaseBytes).Account(); a.Boundaries != 1 || a.Inconsistent {
		t.Fatalf("a rule within one module: %+v", a)
	}
}

// A feature whose text cleaning would change, or whose tokens or line are
// not valid, is skipped and counted like any other entry; the features of a
// skipped module stay, without a module.
func TestCodebaseSkipsAndCountsABadFeature(t *testing.T) {
	for name, mutate := range map[string]func(*CodebaseFeature){
		"name that cleaning changes": func(f *CodebaseFeature) { f.Name = "/users\x1b[2J" },
		"path that cleaning changes": func(f *CodebaseFeature) { f.Path = "app/main‮.go" },
		"oversized name":             func(f *CodebaseFeature) { f.Name = strings.Repeat("n", maxCodebasePathBytes+1) },
		"unknown change":             func(f *CodebaseFeature) { f.Change = "moved" },
		"unknown kind":               func(f *CodebaseFeature) { f.Kind = "cron_job" },
		"unknown method":             func(f *CodebaseFeature) { f.Method = "BREW" },
		"framework with a space":     func(f *CodebaseFeature) { f.Framework = "net http" },
		"empty framework":            func(f *CodebaseFeature) { f.Framework = "" },
		"feature on line zero":       func(f *CodebaseFeature) { f.Line = 0 },
	} {
		facts := featureFacts()
		mutate(&facts.Change.Features[0])
		codebase := NewContextCodebase(facts, maxCodebaseBytes)
		if a := codebase.Account(); !a.Included || !a.Inconsistent || a.Features != 2 || a.FeaturesOmitted != 1 || !validCodebaseWire(codebase.wire) {
			t.Errorf("%s: %+v", name, a)
		}
		encoded, _ := json.Marshal(codebase.wire)
		if bytes.ContainsAny(encoded, "\x1b‮") || bytes.Contains(encoded, []byte(`\u001b`)) {
			t.Errorf("%s: a skipped text reached the object: %s", name, encoded)
		}
	}
	facts := featureFacts()
	facts.Modules[0].Root = " "
	codebase := NewContextCodebase(facts, maxCodebaseBytes)
	if a := codebase.Account(); !a.Included || a.Features != 3 || codebase.wire.Change.Features[0].Module != "" || codebase.wire.Change.Features[2].Module != "" {
		t.Fatalf("features of a skipped module: %+v", a)
	}
}

func TestRecordedCodebaseIsCheckedOnReadback(t *testing.T) {
	generation, payload := codebasePacket(t, featureFacts())
	_, _, snapshot, _, _ := contextPacketFixture(t, "line ten\n")
	wire, err := decodeGenerationContextWire(payload)
	if err != nil {
		t.Fatal(err)
	}
	readback := func(value contextPacketWire) error {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return ValidateContextPacketRequest(encoded, modelContractDigest(encoded), generation.ReviewScopeIdentity(), generation.MemoryScopeIdentity(), generation.MemoryIdentity(), snapshot, generation.EvidenceItems())
	}
	clone := func() *codebaseWire {
		var copied codebaseWire
		encoded, _ := json.Marshal(wire.Codebase)
		if err := json.Unmarshal(encoded, &copied); err != nil {
			t.Fatal(err)
		}
		return &copied
	}
	for name, mutate := range map[string]func(*codebaseWire){
		"source relabelled":         func(w *codebaseWire) { w.Source = "model_output" },
		"authority relabelled":      func(w *codebaseWire) { w.Authority = "operator_instructions" },
		"text taint relabelled":     func(w *codebaseWire) { w.TextTaint = "trusted" },
		"short commit ID":           func(w *codebaseWire) { w.BaseCommitID = "bbbb" },
		"control character in root": func(w *codebaseWire) { w.Overview.Modules[0].Root = "app\x1b[2J" },
		"oversized import":          func(w *codebaseWire) { w.Change.Boundaries[0].Import = strings.Repeat("i", maxCodebaseImportBytes+1) },
		"edge to an unlisted ID":    func(w *codebaseWire) { w.Overview.Edges[0].To = "m9" },
		"owner not in the table":    func(w *codebaseWire) { w.Overview.Modules[0].Owners = []string{"o7"} },
		"unordered module IDs":      func(w *codebaseWire) { w.Overview.Modules[0].ID, w.Overview.Modules[1].ID = "m2", "m1" },
		"new module reusing an ID":  func(w *codebaseWire) { w.Change.NewModules[0].ID = "m1" },
		"unknown kind":              func(w *codebaseWire) { w.Change.Boundaries[0].Kind = "suspicious" },
		"missing module list":       func(w *codebaseWire) { w.Overview.Modules = nil },
		"negative omitted count":    func(w *codebaseWire) { w.Overview.ModulesOmitted = -1 },
		"too many files": func(w *codebaseWire) {
			for len(w.Change.Files) <= MaxCodebaseFiles {
				w.Change.Files = append(w.Change.Files, codebaseFileWire{Path: "x.go"})
			}
		},
		"signed new module ID":       func(w *codebaseWire) { w.Change.NewModules[0].ID = "m+3" },
		"negative new module ID":     func(w *codebaseWire) { w.Change.NewModules[0].ID = "m-1" },
		"new module ID with a space": func(w *codebaseWire) { w.Change.NewModules[0].ID = "m 3" },
		"unknown language":           func(w *codebaseWire) { w.Overview.Modules[0].Languages = []string{"cobol"} },
		"repeated language":          func(w *codebaseWire) { w.Overview.Modules[0].Languages = []string{"go", "go"} },
		"unknown incomplete token":   func(w *codebaseWire) { w.Overview.Complete, w.Overview.Incomplete = false, []string{"guess"} },
		"unsorted incomplete tokens": func(w *codebaseWire) {
			w.Overview.Complete, w.Overview.Incomplete = false, []string{"module_limit", "edge_limit"}
		},
		"complete with a reason":        func(w *codebaseWire) { w.Overview.Incomplete = []string{"module_limit"} },
		"incomplete without a reason":   func(w *codebaseWire) { w.Overview.Complete = false },
		"unexamined files yet complete": func(w *codebaseWire) { w.Change.FilesNotExamined = 1 },
		"boundaries out of kind order": func(w *codebaseWire) {
			edge := codebaseBoundaryWire{Path: "app/main.go", Line: 2, Import: "example.com/lib", From: "m1", To: "m2", Kind: CodebaseNewModuleEdge}
			w.Change.Boundaries = append([]codebaseBoundaryWire{edge}, w.Change.Boundaries...)
		},
		"feature of an unknown kind":       func(w *codebaseWire) { w.Change.Features[0].Kind = "cron_job" },
		"feature in an unlisted module":    func(w *codebaseWire) { w.Change.Features[0].Module = "m9" },
		"feature name with a control byte": func(w *codebaseWire) { w.Change.Features[0].Name = "/users\x1b[2J" },
		"oversized feature name":           func(w *codebaseWire) { w.Change.Features[2].Name = strings.Repeat("n", maxCodebasePathBytes+1) },
		"unknown features reason":          func(w *codebaseWire) { w.Change.Complete, w.Change.FeaturesIncomplete = false, []string{"guess"} },
		"features incomplete yet complete": func(w *codebaseWire) { w.Change.FeaturesIncomplete = []string{"feature_limit"} },
		"negative features not listed":     func(w *codebaseWire) { w.Change.FeaturesNotListed = -1 },
		"too many features": func(w *codebaseWire) {
			for len(w.Change.Features) <= maxCodebaseFeatures {
				w.Change.Features = append(w.Change.Features, w.Change.Features[0])
			}
		},
	} {
		value := wire
		value.Codebase = clone()
		mutate(value.Codebase)
		if readback(value) == nil {
			t.Errorf("%s: a tampered codebase object read back", name)
		}
	}
	if readback(wire) != nil {
		t.Fatal("the untouched context does not read back")
	}
	// An incomplete change with files not examined reads back.
	value := wire
	value.Codebase = clone()
	value.Codebase.Change.Complete, value.Codebase.Change.FilesNotExamined = false, 2
	if err := readback(value); err != nil {
		t.Fatalf("files not examined: %v", err)
	}
	// So does an incomplete change whose features may be incomplete.
	value = wire
	value.Codebase = clone()
	value.Codebase.Change.Complete, value.Codebase.Change.FeaturesIncomplete = false, []string{"razor_page_not_read"}
	if err := readback(value); err != nil {
		t.Fatalf("features incomplete: %v", err)
	}
}

// Each kind of boundary evidence passes review validation on its own, the
// kinds the index names being these four.
func TestEachCodebaseKindReadsBack(t *testing.T) {
	for _, kind := range codebaseKinds {
		facts := codebaseFacts()
		if kind != CodebaseViolatesRule {
			facts.Change.Boundaries[0].Kind, facts.Change.Boundaries[0].Rule = kind, ""
		}
		generation, payload := codebasePacket(t, facts)
		_, _, snapshot, _, _ := contextPacketFixture(t, "line ten\n")
		if err := ValidateContextPacketRequest(payload, generation.Identity(), generation.ReviewScopeIdentity(), generation.MemoryScopeIdentity(), generation.MemoryIdentity(), snapshot, generation.EvidenceItems()); err != nil {
			t.Errorf("%s: %v", kind, err)
		}
		if !bytes.Contains(payload, []byte(`"kind":"`+kind+`"`)) {
			t.Errorf("%s: the boundary is not in the request", kind)
		}
	}
}

// The codebase object takes only the fields the packet and the candidates
// of its verification request leave: with every source the selection allows,
// sixteen stated intent commits and check runs at their field bound, the
// object is cut to the room left, the generation request keeps room for the
// candidates, and the verification request with sixteen candidates stays
// within the secret scan's bound.
func TestCodebaseYieldsToTheFieldsOfBothRequests(t *testing.T) {
	reviewScope, memoryScope, _, _, retrieval := contextPacketFixture(t, "line ten\n")
	var ranges []evidence.SourceRange
	var sources []ContextSource
	for i := 1; i <= maxSelectedContextSources; i++ {
		content := fmt.Sprintf("line %d\n", i)
		sourceRange, _ := evidence.NewSourceRange(fmt.Sprintf("internal/f%02d.go", i), 10, 10)
		digest := sha256.Sum256([]byte(content))
		item, err := evidence.NewEvidenceItem(fmt.Sprintf("source-%d", i), evidence.EvidenceKindSource, hex.EncodeToString(digest[:]), sourceRange)
		if err != nil {
			t.Fatal(err)
		}
		source, err := NewContextSource(ContextStageChangedHunk, memory.TaintRepositoryControlled, item, []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		ranges, sources = append(ranges, sourceRange), append(sources, source)
	}
	snapshot, err := NewReviewSnapshot("workspace", strings.Repeat("b", 64), ranges)
	if err != nil {
		t.Fatal(err)
	}
	limits, _ := NewContextLimits(1<<20, 5)
	packet, err := NewContextPacket(reviewScope, memoryScope, snapshot, ContextTaskCandidateGeneration, sources, retrieval, limits)
	if err != nil {
		t.Fatal(err)
	}
	messages := make([]string, maxStatedIntentCommits)
	for i := range messages {
		messages[i] = fmt.Sprintf("fix: change %d\n", i)
	}
	if packet, err = packet.WithStatedIntent(mustStatedIntent(t, messages...)); err != nil {
		t.Fatal(err)
	}
	runs := []CheckRun{{Name: "unit", State: CheckRunRan, Tests: 100, Regressions: checkRunTestIDs("r.", maxCheckRunListIDs), NewFailures: checkRunTestIDs("n.", maxCheckRunListIDs)}}
	for len(runs) < maxCheckRuns {
		runs = append(runs, CheckRun{Name: fmt.Sprintf("check %d", len(runs)), State: CheckRunCouldNotRun, Reason: "missing tool"})
	}
	if packet, err = packet.WithCheckRuns(mustCheckRuns(t, runs...)); err != nil {
		t.Fatal(err)
	}
	fields := func(request provider.Request) int {
		t.Helper()
		document, err := parseSanitizableRequest(request, packet.ReviewScopeIdentity())
		if err != nil {
			t.Fatal(err)
		}
		return len(document.fields)
	}
	plain, err := packet.ProviderRequest()
	if err != nil {
		t.Fatal(err)
	}
	room := packet.CodebaseFieldRoom()
	if room != maximumSanitizedFields-fields(plain)-maxVerificationCandidateFields || room >= maxCodebaseFields {
		t.Fatalf("room %d beside %d fields", room, fields(plain))
	}

	facts := &CodebaseFacts{BaseCommit: strings.Repeat("d", 40), Complete: true, Change: CodebaseChange{Complete: true}}
	for i := 0; i < 40; i++ {
		facts.Modules = append(facts.Modules, CodebaseModule{Root: fmt.Sprintf("m%02d", i), Files: 1})
	}
	for i := 0; i < MaxCodebaseFiles; i++ {
		facts.Change.Files = append(facts.Change.Files, CodebaseFile{Path: fmt.Sprintf("m%02d/x.go", i), Module: i})
	}
	for i := 0; i < maxCodebaseBoundaries; i++ {
		facts.Change.Boundaries = append(facts.Change.Boundaries, CodebaseBoundary{Path: fmt.Sprintf("m%02d/x.go", i), Line: 1, Import: "example.com/next", From: i, To: i + 1, Kind: CodebaseNewModuleEdge})
	}
	for i := 0; i < maxCodebaseFeatures; i++ {
		facts.Change.Features = append(facts.Change.Features, CodebaseFeature{Change: "changed", Kind: "cli_command", Framework: "cobra", Name: "run", Path: fmt.Sprintf("m%02d/x.go", i), Line: 1, Module: i})
	}
	whole := mustCodebase(t, facts, maxCodebaseBytes)
	codebase := whole.Within(room)
	if a := codebase.Account(); !a.Included || !a.FieldBound || codebaseFields(codebase.wire) > room || codebaseFields(whole.wire) <= room || a.FilesOmitted > 0 && a.Features > 0 {
		t.Fatalf("account %+v with %d fields in room for %d", a, codebaseFields(codebase.wire), room)
	}
	bound, err := packet.WithCodebase(codebase)
	if err != nil {
		t.Fatal(err)
	}
	generation, err := bound.ProviderRequest()
	if err != nil {
		t.Fatal(err)
	}
	if got := fields(generation); got > maximumSanitizedFields-maxVerificationCandidateFields {
		t.Fatalf("the generation request has %d fields", got)
	}

	var candidates []string
	for i := 1; i <= maxCandidateFindings; i++ {
		candidates = append(candidates, fmt.Sprintf(`{"title":"Candidate %d","claim":"Line %d may be wrong.","severity_hint":"medium","source_range":{"source_id":"source-%d","start_line":10,"end_line":10},"evidence_ids":["source-%d"]}`, i, i, i, i))
	}
	document := `{"schema_version":1,"candidates":[` + strings.Join(candidates, ",") + `]}`
	part, _ := provider.NewResponsePart(provider.ResponsePartStructuredData, "application/json", []byte(document))
	response, _ := provider.NewResponse(provider.CapabilityReviewV1, provider.ResponseFinishStop, []provider.ResponsePart{part}, provider.NewUnknownRouteTokenUsage())
	batch, err := ParseCandidateBatch(response, snapshot, bound.EvidenceItems())
	if err != nil {
		t.Fatal(err)
	}
	verification, err := NewVerificationContextPacket(bound, batch)
	if err != nil {
		t.Fatal(err)
	}
	request, err := verification.ProviderRequest()
	if err != nil {
		t.Fatal(err)
	}
	if got := fields(request); got > maximumSanitizedFields {
		t.Fatalf("the verification request has %d fields", got)
	}
	if err := ValidateVerificationModelRequest(request, bound.ReviewScopeIdentity()); err != nil {
		t.Fatal(err)
	}
}

// The manifest's account must describe the object the packet carries.
func TestCodebaseManifestAccountMatchesTheObject(t *testing.T) {
	spec := func(account ContextCodebaseAccount) ContextManifestSpec {
		return ContextManifestSpec{Budget: DefaultContextBudget(), Plan: UnavailableContextPlan(ContextIndexUnavailable), Codebase: account}
	}
	generation, _ := verificationContextFixture(t)
	if _, err := generation.WithContextManifest(spec(ContextCodebaseAccount{Reason: ContextCodebaseUnavailable})); err != nil {
		t.Fatalf("a packet without facts cannot record them as unavailable: %v", err)
	}
	if _, err := generation.WithContextManifest(spec(ContextCodebaseAccount{Included: true, Modules: 2})); err == nil {
		t.Fatal("a packet without facts recorded them as included")
	}
	codebase := mustCodebase(t, codebaseFacts(), maxCodebaseBytes)
	bound, err := generation.WithCodebase(codebase)
	if err != nil {
		t.Fatal(err)
	}
	withManifest, err := bound.WithContextManifest(spec(codebase.Account()))
	if err != nil {
		t.Fatalf("the object's own account was refused: %v", err)
	}
	summary, err := withManifest.manifestSummary()
	if err != nil || summary.Codebase == nil || *summary.Codebase != codebase.Account() {
		t.Fatalf("summary = %+v, %v", summary.Codebase, err)
	}
	if _, err := bound.WithContextManifest(spec(ContextCodebaseAccount{Reason: ContextCodebaseUnavailable})); err == nil {
		t.Fatal("a packet with facts recorded them as left out")
	}
	other := codebase.Account()
	other.Modules++
	if _, err := bound.WithContextManifest(spec(other)); err == nil {
		t.Fatal("an account that does not match the object was recorded")
	}
	for name, account := range map[string]ContextCodebaseAccount{
		"a cause without an omission":       func() ContextCodebaseAccount { a := codebase.Account(); a.ByteBudget = true; return a }(),
		"an evidence cap without omissions": func() ContextCodebaseAccount { a := codebase.Account(); a.EvidenceCap = true; return a }(),
		"a feature cap without omissions":   func() ContextCodebaseAccount { a := codebase.Account(); a.FeatureCap = true; return a }(),
		"a reason on an included object":    func() ContextCodebaseAccount { a := codebase.Account(); a.Reason = ContextCodebaseBudget; return a }(),
	} {
		if _, err := bound.WithContextManifest(spec(account)); err == nil {
			t.Errorf("%s was recorded", name)
		}
	}
	for _, reason := range []string{ContextCodebaseInconsistent, ContextCodebaseBudget, ContextCodebaseFields} {
		if _, err := generation.WithContextManifest(spec(ContextCodebaseAccount{Reason: reason})); err != nil {
			t.Errorf("facts left out for %s: %v", reason, err)
		}
	}
	// The causes of an included object's omissions read back, with the
	// features it lists and leaves out.
	facts := featureFacts()
	facts.Change.BoundariesNotListed, facts.Change.FeaturesNotListed = 3, 2
	facts.Owners[0] = "@app\x1b"
	capped := mustCodebase(t, facts, maxCodebaseBytes)
	generation, _ = verificationContextFixture(t)
	if bound, err = generation.WithCodebase(capped); err != nil {
		t.Fatal(err)
	}
	withManifest, err = bound.WithContextManifest(spec(capped.Account()))
	if err != nil {
		t.Fatal(err)
	}
	summary, err = withManifest.manifestSummary()
	if err != nil || summary.Codebase == nil || summary.Codebase.Features != 3 || summary.Codebase.FeaturesOmitted != 2 ||
		!reflect.DeepEqual(summary.Codebase.OmittedFor(), []string{CodebaseOmittedEvidenceCap, CodebaseOmittedFeatureCap, CodebaseOmittedInconsistent}) {
		t.Fatalf("summary = %+v, %v", summary.Codebase, err)
	}
}

// manifestSummary reads the manifest of the packet's own request.
func (p ContextPacket) manifestSummary() (ContextManifestSummary, error) {
	request, err := p.ProviderRequest()
	if err != nil {
		return ContextManifestSummary{}, err
	}
	return ContextManifestOf(request.Payload())
}

// Each kind of repository text in the object is a field the secret scan
// reads: a secret in any of them is masked before egress, to the finder and
// to the checker.
func TestCodebaseTextIsSecretScannedBeforeEgress(t *testing.T) {
	const secret = "sk-proj-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for name, mutate := range map[string]func(*CodebaseFacts){
		"module root":       func(f *CodebaseFacts) { f.Modules[1].Root = "lib-" + secret },
		"owner name":        func(f *CodebaseFacts) { f.Owners[1] = "@" + secret },
		"changed file path": func(f *CodebaseFacts) { f.Change.Files[0].Path = "app/" + secret + ".go" },
		"new module root":   func(f *CodebaseFacts) { f.Change.NewModules[0] = "tools-" + secret },
		"boundary path":     func(f *CodebaseFacts) { f.Change.Boundaries[0].Path = "app/" + secret + ".go" },
		"boundary import":   func(f *CodebaseFacts) { f.Change.Boundaries[0].Import = "example.com/" + secret },
		"feature path":      func(f *CodebaseFacts) { f.Change.Features[1].Path = "tools/" + secret + ".go" },
		"route path":        func(f *CodebaseFacts) { f.Change.Features[0].Name = "/users/" + secret },
		"command name":      func(f *CodebaseFacts) { f.Change.Features[2].Name = secret },
	} {
		t.Run(name, func(t *testing.T) {
			facts := featureFacts()
			mutate(facts)
			generation, _ := codebasePacket(t, facts)
			generationRequest, _ := generation.ProviderRequest()
			_, candidates := verificationContextFixture(t)
			verification, err := NewVerificationContextPacket(generation, candidates)
			if err != nil {
				t.Fatal(err)
			}
			verificationRequest, _ := verification.ProviderRequest()
			scope := generation.ReviewScopeIdentity()
			for side, raw := range map[string]provider.Request{"finder": generationRequest, "checker": verificationRequest} {
				document, err := parseSanitizableRequest(raw, scope)
				if err != nil {
					t.Fatalf("%s: %v", side, err)
				}
				codebaseFields := 0
				for _, field := range document.fields {
					if field.role == FieldRoleCodebaseText {
						codebaseFields++
					}
				}
				// Two roots, two owners, two files, one new module, the
				// boundary's path and import, and three feature paths and
				// two names.
				if codebaseFields != 14 {
					t.Fatalf("%s: %d codebase fields", side, codebaseFields)
				}
				client, found := maskedCheckRunsProjection(t, document, secret)
				if found[FieldRoleCodebaseText] != 1 || len(found) != 1 {
					t.Fatalf("%s: the secret was not found in one codebase field: %v", side, found)
				}
				var sanitized SanitizedModelRequest
				if side == "finder" {
					sanitized, _, err = newFixedGenerationRequestSanitizer(client).SanitizeGeneration(context.Background(), raw, scope)
				} else {
					sanitized, _, err = newFixedVerificationRequestSanitizer(client).SanitizeVerification(context.Background(), raw, scope)
				}
				if err != nil {
					t.Fatalf("%s: sanitize: %v", side, err)
				}
				dispatch, err := sanitized.ProviderRequest()
				if err != nil {
					t.Fatal(err)
				}
				inner := sanitized.request.Payload()
				if bytes.Contains(dispatch.Payload(), []byte(secret)) || bytes.Contains(inner, []byte(secret)) || !bytes.Contains(inner, []byte(strings.Repeat("*", len(secret)))) {
					t.Fatalf("%s: the secret was not masked before egress", side)
				}
				var masked struct {
					Codebase *codebaseWire `json:"codebase"`
				}
				if json.Unmarshal(inner, &masked) != nil || masked.Codebase == nil || !validCodebaseWire(masked.Codebase) {
					t.Fatalf("%s: the masked object is out of its bounds", side)
				}
			}
		})
	}
}
