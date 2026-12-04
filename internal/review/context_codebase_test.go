package review

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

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
	if !bytes.HasPrefix(payload, []byte(`{"contract":"open-trestle/review-context-packet","schema_version":13,"codebase":{"source":"repository_index","authority":"host_derived_facts","text_taint":"repository_controlled","base_commit_id":"`)) {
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
	if !bytes.HasPrefix(request.Payload(), []byte(`{"contract":"open-trestle/verification-context-packet","schema_version":14,"codebase":`+want+`,"task":`)) {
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

// The overview depends on the base alone: two changes on one base carry the
// same overview bytes, and so share the opening of their requests.
func TestCodebaseOverviewIsTheSameForEveryChangeOnOneBase(t *testing.T) {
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
	f, ok := chainFacts().cleaned()
	if !ok {
		t.Fatal("chain facts are not valid")
	}
	change, named, owners := f.changeWire()
	order := f.nearestFirst(named)
	if want := []int{3, 2, 4, 1, 5, 0, 6, 7, 8, 9, 10}; !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	size := func(n int) int { return codebaseWireBytes(f.wire(order[:n], true, change, owners)) }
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
		if !reflect.DeepEqual(codebaseRoots(codebase), test.roots) || account.ModulesOmitted != 11-test.keep || account.Reason != ContextCodebaseBudget || codebase.wire.Overview.ModulesOmitted != 11-test.keep {
			t.Fatalf("keep %d: roots %v, account %+v", test.keep, codebaseRoots(codebase), account)
		}
		if len(codebase.wire.Overview.Edges) != test.keep-1 {
			t.Fatalf("keep %d: %d edges", test.keep, len(codebase.wire.Overview.Edges))
		}
	}
	whole := NewContextCodebase(chainFacts(), maxCodebaseBytes)
	if a := whole.Account(); len(codebaseRoots(whole)) != 11 || a.ModulesOmitted != 0 || a.Reason != "" || !a.Complete {
		t.Fatalf("whole account %+v", a)
	}
	// Below what the change's own module needs, the object is left out.
	if a := NewContextCodebase(chainFacts(), size(1)-1).Account(); a.Included || a.Reason != ContextCodebaseBudget {
		t.Fatalf("too small a budget: %+v", a)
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
	if len(roots) != maxCodebaseOverviewFields || roots[len(roots)-1] != "m39" || roots[0] != "m00" || codebase.Account().ModulesOmitted != 8 {
		t.Fatalf("roots %v account %+v", roots, codebase.Account())
	}
}

// The change lists its first files and boundaries up to their bounds and
// counts the rest.
func TestCodebaseChangeCountsWhatItDoesNotList(t *testing.T) {
	facts := codebaseFacts()
	facts.Change.Files, facts.Change.Boundaries = nil, nil
	for i := 0; i < maxCodebaseFiles+3; i++ {
		facts.Change.Files = append(facts.Change.Files, CodebaseFile{Path: fmt.Sprintf("app/f%d.go", i), Module: 0})
	}
	for i := 0; i < maxCodebaseBoundaries+2; i++ {
		facts.Change.Boundaries = append(facts.Change.Boundaries, CodebaseBoundary{Path: "app/main.go", Line: i + 1, Import: "example.com/lib", From: 0, To: 1, Kind: CodebaseNewModuleEdge})
	}
	facts.Change.BoundariesNotListed = 5
	a := NewContextCodebase(facts, maxCodebaseBytes).Account()
	if a.Files != maxCodebaseFiles || a.FilesOmitted != 3 || a.Boundaries != maxCodebaseBoundaries || a.BoundariesOmitted != 7 || a.Reason != ContextCodebaseBudget {
		t.Fatalf("account %+v", a)
	}
}

func TestCodebaseFactsThatAreNotConsistentAreLeftOut(t *testing.T) {
	if a := NewContextCodebase(nil, maxCodebaseBytes).Account(); a.Included || a.Reason != ContextCodebaseUnavailable {
		t.Fatalf("no facts: %+v", a)
	}
	for name, mutate := range map[string]func(*CodebaseFacts){
		"short commit":         func(f *CodebaseFacts) { f.BaseCommit = "abc" },
		"edge to no module":    func(f *CodebaseFacts) { f.Edges[0].To = 5 },
		"edge to itself":       func(f *CodebaseFacts) { f.Edges[0].To = 0 },
		"owner past the table": func(f *CodebaseFacts) { f.Modules[0].Owners = []int{2} },
		"unsorted owners":      func(f *CodebaseFacts) { f.Modules[0].Owners = []int{1, 0} },
		"empty root":           func(f *CodebaseFacts) { f.Modules[0].Root = " " },
		"unknown rule":         func(f *CodebaseFacts) { f.Rules = []string{"layering"} },
		"unknown kind":         func(f *CodebaseFacts) { f.Change.Boundaries[0].Kind = "suspicious" },
		"rule on a new edge":   func(f *CodebaseFacts) { f.Change.Boundaries[0].Kind = CodebaseNewModuleEdge },
		"new edge in a module": func(f *CodebaseFacts) {
			f.Change.Boundaries[0].Kind, f.Change.Boundaries[0].Rule, f.Change.Boundaries[0].To = CodebaseNewModuleEdge, "", 0
		},
		"file in no module":     func(f *CodebaseFacts) { f.Change.Files[0].Module = 9 },
		"language not a token":  func(f *CodebaseFacts) { f.Modules[0].Languages = []string{"Go Lang"} },
		"boundary on line zero": func(f *CodebaseFacts) { f.Change.Boundaries[0].Line = 0 },
		"empty import":          func(f *CodebaseFacts) { f.Change.Boundaries[0].Import = "" },
	} {
		facts := codebaseFacts()
		mutate(facts)
		if a := NewContextCodebase(facts, maxCodebaseBytes).Account(); a.Included || a.Reason != ContextCodebaseUnavailable {
			t.Errorf("%s: %+v", name, a)
		}
	}
	// Repository text is bounded and printable; a rule may stay within one
	// module.
	facts := codebaseFacts()
	facts.Modules[0].Root = "app\x1b[2J"
	facts.Change.Boundaries[0].To = 0
	codebase := mustCodebase(t, facts, maxCodebaseBytes)
	if root := codebase.wire.Overview.Modules[0].Root; strings.ContainsRune(root, 0x1b) || !strings.HasPrefix(root, "app") {
		t.Fatalf("root = %q", root)
	}
}

func TestRecordedCodebaseIsCheckedOnReadback(t *testing.T) {
	generation, payload := codebasePacket(t, codebaseFacts())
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
			for len(w.Change.Files) <= maxCodebaseFiles {
				w.Change.Files = append(w.Change.Files, codebaseFileWire{Path: "x.go"})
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
	} {
		t.Run(name, func(t *testing.T) {
			facts := codebaseFacts()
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
				// Two roots, two owners, two files, one new module, and the
				// boundary's path and import.
				if codebaseFields != 9 {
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
