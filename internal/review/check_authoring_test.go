package review

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/provider"
	reviewschema "github.com/georgejieh/open-trestle/schemas/review"
)

// checkAuthoringFixture is the verification of one candidate on a changed
// hunk of internal/example.go, whose generation context also holds an
// unchanged caller, a test beside the hunk and a test in another folder, and
// the verified finding set it promoted.
func checkAuthoringFixture(t *testing.T) (VerificationRequestContext, VerifiedFindingSet) {
	t.Helper()
	reviewScope, memoryScope, _, _, retrieval := contextPacketFixture(t, "line ten\n")
	code := v7ContextSource(t, ContextStageChangedHunk, "source-1", "internal/example.go", 10, "line ten\n")
	caller := v7ContextSource(t, ContextStageDirectReference, "caller-1", "internal/caller.go", 4, "use(value)\n")
	far := v7ContextSource(t, ContextStageRelatedTest, "test-far", "internal/tool/tool_test.go", 3, "func TestTool(t *testing.T) {}\n")
	near := v7ContextSource(t, ContextStageRelatedTest, "test-near", "internal/example_test.go", 5, "func TestExample(t *testing.T) {}\n")
	sources := []ContextSource{code, caller, far, near}
	ranges := make([]evidence.SourceRange, len(sources))
	for index, source := range sources {
		ranges[index] = source.EvidenceItem().SourceRange()
	}
	snapshot, err := NewReviewSnapshot("workspace", strings.Repeat("b", 64), ranges)
	if err != nil {
		t.Fatal(err)
	}
	limits, _ := NewContextLimits(1<<20, 5)
	var generation ContextPacket
	var candidates CandidateBatch
	fixture := func(t *testing.T) (ContextPacket, CandidateBatch) {
		t.Helper()
		var err error
		if generation, err = NewContextPacket(reviewScope, memoryScope, snapshot, ContextTaskCandidateGeneration, sources, retrieval, limits); err != nil {
			t.Fatal(err)
		}
		request, err := generation.ProviderRequest()
		if err != nil {
			t.Fatal(err)
		}
		document := `{"schema_version":2,"candidates":[` + v7Candidate("source-1", `["source-1"]`, ``) + `]}`
		if candidates, err = ParseContextCandidateBatch(v7Response(t, document), request.Payload(), snapshot, generation.EvidenceItems()); err != nil {
			t.Fatal(err)
		}
		return generation, candidates
	}
	generationContext, admitted, candidateOutput, verificationContext, verification, verificationOutput, independence := independentVerificationFixtureFrom(t, "verified", gateway.RouteIndependenceDistinctProvider, fixture)
	receipt, err := NewIndependentVerificationReceipt(IndependentVerificationArtifacts{
		GenerationContext: generationContext, Candidates: admitted, CandidateOutput: candidateOutput,
		VerificationContext: verificationContext, Verification: verification,
		VerificationOutput: verificationOutput, RouteIndependence: independence,
	})
	if err != nil {
		t.Fatal(err)
	}
	findings, err := PromoteVerifiedCandidates(receipt, admitted, verification)
	if err != nil || len(findings.Findings()) != 1 {
		t.Fatalf("promotion: %v", err)
	}
	request, err := generation.ProviderRequest()
	if err != nil {
		t.Fatal(err)
	}
	value, err := NewVerificationRequestContext(request.Payload(), generation.Identity(), generation.ReviewScopeIdentity(), generation.MemoryScopeIdentity(), generation.MemoryIdentity(), snapshot, generation.EvidenceItems(), candidates)
	if err != nil {
		t.Fatal(err)
	}
	return value, findings
}

// topLevelKeys returns the members of a JSON object in their order.
func topLevelKeys(t *testing.T, payload []byte) []string {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(payload))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		t.Fatalf("not an object: %v", err)
	}
	var keys []string
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			t.Fatalf("key: %v", err)
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, key)
	}
	return keys
}

// The verification request only judges: it carries no test authoring member,
// rule or schema, and asks for model-verification-batch-v1. An answer in the
// version 2 shape with a check is still read, and the check is ignored.
func TestVerificationRequestOnlyJudges(t *testing.T) {
	verification, _ := checkAuthoringFixture(t)
	fields := modelContractFields(t, verification.Payload())
	system, err := TrustedModelRequestInstructions(verification.Payload())
	if err != nil || system != verificationOutputInstructions || string(fields["schema_version"]) != "16" || string(fields["output_schema_identity"]) != `"`+ModelVerificationBatchSchemaIdentity+`"` {
		t.Fatalf("verification contract: %v", err)
	}
	for _, absent := range []string{"test_authoring", "check object", checkAuthoringTestSentence, "schema_version 2"} {
		if strings.Contains(system, absent) {
			t.Errorf("verification instructions carry %q", absent)
		}
	}
	schema, err := TrustedModelRequestOutputSchema(verification.Payload())
	var canonical any
	_ = json.Unmarshal(reviewschema.VerificationBatch(), &canonical)
	expected, _ := json.Marshal(canonical)
	if err != nil || !bytes.Equal(schema, expected) || bytes.Contains(schema, []byte(`"check"`)) || bytes.Contains(verification.Payload(), []byte("test_authoring")) {
		t.Fatal("the verification request asks for a check")
	}
	_, payload := checkRunsPacket(t, sampleCheckRuns(t))
	if bytes.Contains(payload, []byte("test_authoring")) {
		t.Fatal("check runs carry test_authoring")
	}
	recorded := `{"schema_version":2,"verdicts":[{"candidate_id":"c1","outcome":"verified","severity":"high","rationale":"Confirmed.","evidence_ids":["source-1"],"check":{"framework":"go_test","content":"package a\n"}}]}`
	batch, err := ParseContextVerificationBatch(v7Response(t, recorded), verification.Candidates(), verification)
	if err != nil || len(batch.Results()) != 1 || batch.Results()[0].Outcome() != VerificationVerified {
		t.Fatalf("a version 2 answer with a check was not read: %v", err)
	}
}

// A check authoring request carries the finding, the sources it cites and
// the test nearest to it, and nothing else, with its members in the order
// that lets the requests of one review share a prefix.
func TestCheckAuthoringRequestCarriesOnlyTheFindingItsCodeAndNearestTest(t *testing.T) {
	verification, findings := checkAuthoringFixture(t)
	requests, unwritten, err := CheckAuthoringRequests(verification, findings, []string{TestFrameworkPytest, TestFrameworkGo, TestFrameworkGo}, []string{findings.Findings()[0].Identity()})
	if err != nil || unwritten != nil || len(requests) != 1 {
		t.Fatalf("requests %d unwritten %+v: %v", len(requests), unwritten, err)
	}
	request, finding := requests[0], findings.Findings()[0]
	if request.FindingIdentity() != finding.Identity() || request.Path() != "internal/example.go" || !slices.Equal(request.Frameworks(), []string{TestFrameworkGo}) || request.Validate() != nil {
		t.Fatalf("request binds %s %s %v", request.FindingIdentity(), request.Path(), request.Frameworks())
	}
	payload := request.Payload()
	if keys := topLevelKeys(t, payload); !slices.Equal(keys, []string{
		"contract", "schema_version", "task", "output_schema_identity", "instructions_identity", "output_schema",
		"finding_authority", "source_authority", "tool_calls", "test", "sources", "finding",
		"generation_context_identity", "review_scope_identity", "snapshot_identity", "finding_identity",
	}) {
		t.Fatalf("members = %v", keys)
	}
	fields := modelContractFields(t, payload)
	var test checkAuthoringTestWire
	var sources []contextSourceWire
	var findingWire checkAuthoringFindingWire
	if json.Unmarshal(fields["test"], &test) != nil || json.Unmarshal(fields["sources"], &sources) != nil || json.Unmarshal(fields["finding"], &findingWire) != nil {
		t.Fatal("decode")
	}
	if !slices.Equal(test.Frameworks, []string{TestFrameworkGo}) || test.MaxBytes != MaxAuthoredCheckBytes || test.ExampleSourceID != "test-near" {
		t.Fatalf("test = %+v", test)
	}
	wire, err := decodeVerificationContextWire(verification.Payload())
	if err != nil {
		t.Fatal(err)
	}
	var expected []string
	for _, source := range wire.Sources {
		if source.SourceID == "source-1" || source.SourceID == "test-near" {
			expected = append(expected, source.SourceID)
		}
	}
	var got []string
	for _, source := range sources {
		got = append(got, source.SourceID)
	}
	if !slices.Equal(got, expected) || len(got) != 2 {
		t.Fatalf("sources = %v, want %v", got, expected)
	}
	if findingWire.Title != finding.Title() || findingWire.Claim != finding.Claim() || findingWire.SourceReference != "source-1" || findingWire.Path != "internal/example.go" || findingWire.StartLine != 10 || !slices.Equal(findingWire.EvidenceIDs, []string{"source-1"}) {
		t.Fatalf("finding = %+v", findingWire)
	}
	system, err := TrustedModelRequestInstructions(payload)
	if err != nil || system != checkAuthoringOutputInstructions || !strings.HasPrefix(system, instructionHierarchy) || !strings.Contains(system, removedLinesVerificationSentence) || strings.Contains(system, checkRunsVerificationSentence) || strings.Contains(system, reviewerNoteVerificationSentence) {
		t.Fatalf("check authoring contract: %v", err)
	}
	schema, err := TrustedModelRequestOutputSchema(payload)
	var canonical any
	_ = json.Unmarshal(reviewschema.CheckAuthoring(), &canonical)
	expectedSchema, _ := json.Marshal(canonical)
	if err != nil || !bytes.Equal(schema, expectedSchema) || string(fields["output_schema_identity"]) != `"`+ModelCheckAuthoringSchemaIdentity+`"` {
		t.Fatal("the check authoring request does not ask for model-check-authoring-v1")
	}
	raw, err := request.ProviderRequest()
	if err != nil || ValidateVerificationModelRequest(raw, verification.ReviewScopeIdentity()) != nil || ValidateVerificationModelRequest(raw, strings.Repeat("c", 64)) == nil {
		t.Fatalf("provider request: %v", err)
	}
	document, err := parseSanitizableRequest(raw, verification.ReviewScopeIdentity())
	if err != nil || document.checkAuthoring == nil || document.verification != nil || len(document.fields) != 2*len(sources)+3 {
		t.Fatalf("sanitizable document: %v", err)
	}
	for index, role := range []FieldRole{FieldRoleSourcePath, FieldRoleSourceContent, FieldRoleSourcePath, FieldRoleSourceContent, FieldRoleCandidateTitle, FieldRoleCandidateClaim, FieldRoleCandidatePath} {
		if document.fields[index].role != role {
			t.Fatalf("field %d is %s, want %s", index, document.fields[index].role, role)
		}
	}
	for name, change := range map[string]struct {
		field string
		value json.RawMessage
	}{
		"verification task":   {"task", json.RawMessage(`"candidate_verification"`)},
		"verification schema": {"output_schema_identity", json.RawMessage(`"` + ModelVerificationBatchSchemaIdentity + `"`)},
		"finding authority":   {"finding_authority", json.RawMessage(`"verified"`)},
		"unknown example":     {"test", json.RawMessage(`{"frameworks":["go_test"],"max_bytes":12288,"example_source_id":"test-far"}`)},
		"unknown framework":   {"test", json.RawMessage(`{"frameworks":["jest"],"max_bytes":12288}`)},
		"other output limit":  {"test", json.RawMessage(`{"frameworks":["go_test"],"max_bytes":65536}`)},
		"uncited reference":   {"finding", bytes.Replace(fields["finding"], []byte(`"source_reference":"source-1"`), []byte(`"source_reference":"caller-1"`), 1)},
		"memory":              {"memory", json.RawMessage(`{}`)},
	} {
		tampered, err := provider.NewRequest(provider.CapabilityReviewV1, "application/json", replaceModelContractField(t, payload, change.field, change.value))
		if err != nil || ValidateVerificationModelRequest(tampered, verification.ReviewScopeIdentity()) == nil {
			t.Errorf("%s: a tampered check authoring request validated", name)
		}
	}
}

// A verified finding whose language has no framework that ran gets no
// request; it is named as unwritten and does not count as discarded.
func TestCheckAuthoringNeedsAFrameworkOfTheFindingsLanguage(t *testing.T) {
	verification, findings := checkAuthoringFixture(t)
	requests, unwritten, err := CheckAuthoringRequests(verification, findings, []string{TestFrameworkPytest}, []string{findings.Findings()[0].Identity()})
	if err != nil || requests != nil || len(unwritten) != 1 || unwritten[0].FindingIdentity != findings.Findings()[0].Identity() || unwritten[0].Reason != CheckNoFramework || unwritten[0].Discarded {
		t.Fatalf("requests %d unwritten %+v: %v", len(requests), unwritten, err)
	}
	for _, frameworks := range [][]string{nil, {"jest"}} {
		if _, err := CheckFrameworks(frameworks); err == nil {
			t.Errorf("frameworks %v admitted", frameworks)
		}
		if _, _, err := CheckAuthoringRequests(verification, findings, frameworks, []string{findings.Findings()[0].Identity()}); err == nil {
			t.Errorf("requests built for frameworks %v", frameworks)
		}
	}
}

// The caller chooses the findings; the requests are built only for verified
// findings of the verification, each once, and at most MaxAuthoredChecks.
func TestCheckAuthoringRequestsAreForTheChosenVerifiedFindings(t *testing.T) {
	verification, findings := checkAuthoringFixture(t)
	verified := findings.Findings()[0].Identity()
	for name, identities := range map[string][]string{
		"none":         nil,
		"not verified": {strings.Repeat("d", 64)},
		"candidate":    {findings.Findings()[0].CandidateIdentity()},
		"twice":        {verified, verified},
		"too many":     {verified, strings.Repeat("d", 64), strings.Repeat("e", 64), strings.Repeat("f", 64)},
	} {
		if requests, _, err := CheckAuthoringRequests(verification, findings, []string{TestFrameworkGo}, identities); err == nil || requests != nil {
			t.Errorf("%s: requests built", name)
		}
	}
}

func TestCheckAuthoringAnswerIsReadStrictly(t *testing.T) {
	verification, findings := checkAuthoringFixture(t)
	requests, _, err := CheckAuthoringRequests(verification, findings, []string{TestFrameworkGo}, []string{findings.Findings()[0].Identity()})
	if err != nil || len(requests) != 1 {
		t.Fatal(err)
	}
	request := requests[0]
	check, err := ParseCheckAuthoringAnswer(v7Response(t, `{"schema_version":1,"framework":"go_test","content":"package internal\n"}`), request)
	if err != nil || check.FindingIdentity != request.FindingIdentity() || check.Path != "internal/example.go" || check.Framework != TestFrameworkGo || check.Content != "package internal\n" {
		t.Fatalf("check = %+v, %v", check, err)
	}
	if _, err := ParseCheckAuthoringAnswer(v7Response(t, `{"schema_version":1,"framework":"none","content":""}`), request); !errors.Is(err, ErrCheckNotPossible) {
		t.Fatalf("no test possible: %v", err)
	}
	for name, document := range map[string]string{
		"framework not offered": `{"schema_version":1,"framework":"pytest","content":"def test_a(): pass\n"}`,
		"blank content":         `{"schema_version":1,"framework":"go_test","content":"  "}`,
		"oversized content":     `{"schema_version":1,"framework":"go_test","content":"` + strings.Repeat("x", MaxAuthoredCheckBytes+1) + `"}`,
		"NUL in content":        `{"schema_version":1,"framework":"go_test","content":"a\u0000"}`,
		"other version":         `{"schema_version":2,"framework":"go_test","content":"package a\n"}`,
		"extra member":          `{"schema_version":1,"framework":"go_test","content":"package a\n","path":"../a_test.go"}`,
		"duplicate member":      `{"schema_version":1,"framework":"go_test","framework":"pytest","content":"package a\n"}`,
		"verification answer":   `{"schema_version":1,"verdicts":[]}`,
	} {
		if _, err := ParseCheckAuthoringAnswer(v7Response(t, document), request); !errors.Is(err, ErrInvalidCheckAuthoringAnswer) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCheckAuthoringSanitizableWireShapeIsFrozen(t *testing.T) {
	if got := checkAuthoringWireShapeIdentity(); got != checkAuthoringSanitizableWireShapeIdentity {
		t.Fatalf("check authoring wire shape=%s", got)
	}
}
