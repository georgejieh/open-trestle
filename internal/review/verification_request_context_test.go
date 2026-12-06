package review

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/georgejieh/open-trestle/internal/memory"
)

func TestNewVerificationRequestContextBuildsDistinctCanonicalRequest(t *testing.T) {
	scope, memoryScope, snapshot, source, retrieval := contextPacketFixture(t, "line 10\nline 11\n")
	limits, _ := NewContextLimits(1<<20, 5)
	generation, err := NewContextPacket(scope, memoryScope, snapshot, ContextTaskCandidateGeneration, []ContextSource{source}, retrieval, limits)
	if err != nil {
		t.Fatal(err)
	}
	generationRequest, _ := generation.ProviderRequest()
	candidateResponse, _, _ := candidateFixture(t, `{"schema_version":1,"candidates":[{"title":"Issue","claim":"The value is unchecked.","severity_hint":"high","source_range":{"source_id":"source-1","start_line":10,"end_line":10},"evidence_ids":["source-1"]}]}`)
	candidates, err := ParseCandidateBatch(candidateResponse, snapshot, generation.EvidenceItems())
	if err != nil {
		t.Fatal(err)
	}
	verification, err := NewVerificationRequestContext(
		generationRequest.Payload(), generation.Identity(), scope.Identity(), generation.MemoryScopeIdentity(), generation.MemoryIdentity(), snapshot,
		generation.EvidenceItems(), candidates,
	)
	if err != nil {
		t.Fatal(err)
	}
	request, err := verification.ProviderRequest()
	if err != nil || verification.Validate() != nil || request.Identity() == generationRequest.Identity() || verification.GenerationContextIdentity() != generation.Identity() || verification.CandidateBatchIdentity() != candidates.Identity() || verification.SnapshotIdentity() != snapshot.Identity() {
		t.Fatalf("verification context=(%#v,%v)", verification, err)
	}
	repeated, err := NewVerificationRequestContext(
		generationRequest.Payload(), generation.Identity(), scope.Identity(), generation.MemoryScopeIdentity(), generation.MemoryIdentity(), snapshot,
		generation.EvidenceItems(), candidates,
	)
	if err != nil || repeated.Identity() != verification.Identity() || !bytes.Equal(repeated.Payload(), verification.Payload()) {
		t.Fatalf("repeated context=(%#v,%v)", repeated, err)
	}
	changed := append([]byte(nil), generationRequest.Payload()...)
	changed[0] = ' '
	if value, err := NewVerificationRequestContext(changed, generation.Identity(), scope.Identity(), generation.MemoryScopeIdentity(), generation.MemoryIdentity(), snapshot, generation.EvidenceItems(), candidates); err == nil || value.Identity() != "" {
		t.Fatalf("changed generation context=(%#v,%v)", value, err)
	}
}

func TestVerificationRequestContextPreservesCountedGenerationOmissions(t *testing.T) {
	scope, memoryScope, snapshot, source, retrieval := contextPacketFixture(t, "line 10\n")
	limits, _ := NewContextLimits(1<<20, 5)
	omission, _ := NewCountedContextSourceOmission("other.go", 20, 20, "semantic_candidate_limit", 172)
	generation, err := NewContextPacketWithAccounting(scope, memoryScope, snapshot, ContextTaskCandidateGeneration, []ContextSource{source}, []memory.LexicalRetrieval{retrieval}, []ContextSourceOmission{omission}, limits)
	if err != nil {
		t.Fatal(err)
	}
	generationRequest, _ := generation.ProviderRequest()
	candidateResponse, _, _ := candidateFixture(t, `{"schema_version":1,"candidates":[{"title":"Issue","claim":"The value is unchecked.","severity_hint":"high","source_range":{"source_id":"source-1","start_line":10,"end_line":10},"evidence_ids":["source-1"]}]}`)
	candidates, err := ParseCandidateBatch(candidateResponse, snapshot, generation.EvidenceItems())
	if err != nil {
		t.Fatal(err)
	}
	verification, err := NewVerificationRequestContext(generationRequest.Payload(), generation.Identity(), scope.Identity(), generation.MemoryScopeIdentity(), generation.MemoryIdentity(), snapshot, generation.EvidenceItems(), candidates)
	if err != nil {
		t.Fatal(err)
	}
	var wire verificationContextWire
	if json.Unmarshal(verification.Payload(), &wire) != nil {
		t.Fatal("decode")
	}
	coverage := verification.SourceCoverage()
	if wire.SourceCoverage.PreselectionOmitted != 172 || wire.SourceCoverage.Omitted != 172 || len(wire.SourceOmissions) != 1 || wire.SourceOmissions[0].Count != 172 ||
		coverage.Validate() != nil || coverage.VerificationContextIdentity() != verification.Identity() || coverage.ReviewScopeIdentity() != scope.Identity() || coverage.SnapshotIdentity() != snapshot.Identity() || coverage.CandidateBatchIdentity() != candidates.Identity() || coverage.AnalyzedCount() != 173 || coverage.SelectedCount() != 1 || coverage.OmittedCount() != 172 || len(coverage.OmissionSummaries()) != 1 || coverage.OmissionSummaries()[0].Reason() != ContextOmissionResourceLimit || coverage.OmissionSummaries()[0].Count() != 172 {
		t.Fatalf("coverage=%#v exported=%#v omissions=%#v", wire.SourceCoverage, coverage, wire.SourceOmissions)
	}
}

// Repository instruction omissions stay in the packet's complete accounting but
// never count against changed-source coverage, so they cannot make a review
// incomplete; they are reported separately.
func TestVerificationCoverageExcludesRepositoryInstructionOmissions(t *testing.T) {
	scope, memoryScope, snapshot, source, retrieval := contextPacketFixture(t, "line 10\n")
	limits, _ := NewContextLimits(1<<20, 5)
	truncated, _ := NewContextSourceOmission("AGENTS.md", 82, 200, "repository_instruction_truncated")
	changed, _ := NewContextSourceOmission("CLAUDE.md", 0, 0, "repository_instruction_changed")
	budget, _ := NewContextSourceOmission(".trestle/review-instructions.md", 1, 3, "repository_instruction_packet_budget")
	for _, reason := range []string{"repository_instruction_size_limit", "repository_instruction_unsupported_content", "repository_instruction_path_not_authorized", "repository_instruction_candidate_limit"} {
		if _, err := NewContextSourceOmission("AGENTS.md", 0, 0, reason); err != nil {
			t.Fatalf("instruction reason %s rejected: %v", reason, err)
		}
	}
	generation, err := NewContextPacketWithAccounting(scope, memoryScope, snapshot, ContextTaskCandidateGeneration, []ContextSource{source}, []memory.LexicalRetrieval{retrieval}, []ContextSourceOmission{truncated, changed, budget}, limits)
	if err != nil {
		t.Fatal(err)
	}
	generationRequest, _ := generation.ProviderRequest()
	candidateResponse, _, _ := candidateFixture(t, `{"schema_version":1,"candidates":[]}`)
	candidates, err := ParseCandidateBatch(candidateResponse, snapshot, generation.EvidenceItems())
	if err != nil {
		t.Fatal(err)
	}
	verification, err := NewVerificationRequestContext(generationRequest.Payload(), generation.Identity(), scope.Identity(), generation.MemoryScopeIdentity(), generation.MemoryIdentity(), snapshot, generation.EvidenceItems(), candidates)
	if err != nil {
		t.Fatal(err)
	}
	coverage := verification.SourceCoverage()
	if coverage.Validate() != nil || verification.Validate() != nil || coverage.AnalyzedCount() != 1 || coverage.SelectedCount() != 1 || coverage.OmittedCount() != 0 || len(coverage.OmissionSummaries()) != 0 || coverage.InstructionContextOmittedCount() != 3 {
		t.Fatalf("coverage analyzed=%d selected=%d omitted=%d summaries=%v instruction=%d", coverage.AnalyzedCount(), coverage.SelectedCount(), coverage.OmittedCount(), coverage.OmissionSummaries(), coverage.InstructionContextOmittedCount())
	}
	var wire verificationContextWire
	if json.Unmarshal(verification.Payload(), &wire) != nil || wire.SourceCoverage.PreselectionOmitted != 3 || wire.SourceCoverage.Omitted != 3 {
		t.Fatalf("packet accounting lost instruction omissions: %#v", wire.SourceCoverage)
	}
}

func TestContextSourceOmissionCategoriesCoverCanonicalReasons(t *testing.T) {
	tests := map[ContextSourceOmissionCategory][]string{
		ContextOmissionAuthorization:   {"path_not_authorized", "semantic_path_not_authorized"},
		ContextOmissionResourceLimit:   {"candidate_limit", "source_size_limit", "analysis_resource_limit", "analysis_slice_resource_limit", "analysis_evidence_limit", "semantic_limit_exceeded", "semantic_candidate_limit", "semantic_source_size_limit"},
		ContextOmissionUnsupported:     {"analysis_removed_file", "analysis_unsupported_content", "analysis_empty_added_file", "analysis_no_changed_head_lines", "semantic_unsupported_language", "excluded_path", "non_text_content"},
		ContextOmissionAnalysisFailure: {"semantic_parse_failure", "semantic_source_unavailable"},
		ContextOmissionDuplicate:       {"semantic_duplicate_source"},
		ContextOmissionConfigured:      {"path_filter"},
	}
	for want, reasons := range tests {
		for _, reason := range reasons {
			if got, err := contextSourceOmissionCategory(reason); err != nil || got != want {
				t.Fatalf("reason=%s category=%s want=%s err=%v", reason, got.String(), want.String(), err)
			}
		}
	}
	summaries, err := summarizeContextSourceOmissions(nil, 3)
	if err != nil || len(summaries) != 1 || summaries[0].Reason() != ContextOmissionSelectionLimit || summaries[0].Count() != 3 {
		t.Fatalf("selection summaries=%#v err=%v", summaries, err)
	}
	if _, err := contextSourceOmissionCategory("unknown"); err == nil {
		t.Fatal("unknown omission reason accepted")
	}
}

func TestPublicationInstructionRiskReadsDurableVerificationContext(t *testing.T) {
	scope, memoryScope, snapshot, source, retrieval := contextPacketFixture(t, "line 10\n")
	limits, _ := NewContextLimits(1<<20, 5)
	generation, _ := NewContextPacket(scope, memoryScope, snapshot, ContextTaskCandidateGeneration, []ContextSource{source}, retrieval, limits)
	generationRequest, _ := generation.ProviderRequest()
	candidateResponse, _, _ := candidateFixture(t, `{"schema_version":1,"candidates":[{"title":"Issue","claim":"The value is unchecked.","severity_hint":"high","source_range":{"source_id":"source-1","start_line":10,"end_line":10},"evidence_ids":["source-1"]}]}`)
	candidates, _ := ParseCandidateBatch(candidateResponse, snapshot, generation.EvidenceItems())
	verification, _ := NewVerificationRequestContext(generationRequest.Payload(), generation.Identity(), scope.Identity(), generation.MemoryScopeIdentity(), generation.MemoryIdentity(), snapshot, generation.EvidenceItems(), candidates)
	if risks := publicationInstructionRiskEvidence(verification); risks != nil {
		t.Fatalf("clean durable verification context risks=%v", risks)
	}
}

func TestVerificationRequestContextPreservesDeletionReviewOmission(t *testing.T) {
	scope, memoryScope, snapshot, source, retrieval := contextPacketFixture(t, "line 10\n")
	limits, _ := NewContextLimits(1<<20, 5)
	omission, err := NewContextSourceOmission("deleted-guard.go", 0, 0, "analysis_no_changed_head_lines")
	if err != nil {
		t.Fatal(err)
	}
	generation, err := NewContextPacketWithAccounting(scope, memoryScope, snapshot, ContextTaskCandidateGeneration, []ContextSource{source}, []memory.LexicalRetrieval{retrieval}, []ContextSourceOmission{omission}, limits)
	if err != nil {
		t.Fatal(err)
	}
	request, err := generation.ProviderRequest()
	if err != nil {
		t.Fatal(err)
	}
	response, _, _ := candidateFixture(t, `{"schema_version":1,"candidates":[]}`)
	candidates, err := ParseCandidateBatch(response, snapshot, generation.EvidenceItems())
	if err != nil {
		t.Fatal(err)
	}
	verification, err := NewVerificationRequestContext(request.Payload(), generation.Identity(), scope.Identity(), generation.MemoryScopeIdentity(), generation.MemoryIdentity(), snapshot, generation.EvidenceItems(), candidates)
	if err != nil {
		t.Fatal(err)
	}
	var wire verificationContextWire
	if json.Unmarshal(verification.Payload(), &wire) != nil || len(wire.SourceOmissions) != 1 || wire.SourceOmissions[0].Path != "deleted-guard.go" || wire.SourceOmissions[0].StartLine != 0 || wire.SourceOmissions[0].EndLine != 0 || wire.SourceOmissions[0].Reason != omission.Reason() {
		t.Fatal("deletion review omission lost or converted into head-line evidence")
	}
	coverage := verification.SourceCoverage()
	if coverage.AnalyzedCount() != 2 || coverage.SelectedCount() != 1 || coverage.OmittedCount() != 1 || len(coverage.OmissionSummaries()) != 1 || coverage.OmissionSummaries()[0].Reason() != ContextOmissionUnsupported {
		t.Fatal("deletion omission lost from verifier coverage")
	}
}
