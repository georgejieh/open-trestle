package review

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/internal/memory"
	"github.com/georgejieh/open-trestle/internal/provider"
)

const (
	// ModelVerificationBatchSchemaIdentity is the SHA-256 identity of canonical model-verification-batch-v1 JSON Schema.
	ModelVerificationBatchSchemaIdentity = "687aed00eb76a52b24e8013f062806e23b5a0d875d4982460b93be6c81e1ade4"
)

var (
	// ErrVerificationContextCandidateMismatch identifies candidates from another snapshot or evidence packet.
	ErrVerificationContextCandidateMismatch = errors.New("verification context candidate mismatch")
	// ErrInvalidVerificationContextIdentity identifies packet content inconsistent with its identity.
	ErrInvalidVerificationContextIdentity = errors.New("invalid verification context identity")
)

// VerificationContextPacket binds unverified candidate claims to the exact evidence and advisory memory used for verification.
type VerificationContextPacket struct {
	identity             string
	generationContext    ContextPacket
	candidates           CandidateBatch
	outputSchemaIdentity string
}

// NewVerificationContextPacket creates a distinct verifier request from an admitted candidate batch.
func NewVerificationContextPacket(generationContext ContextPacket, candidates CandidateBatch) (VerificationContextPacket, error) {
	packet := VerificationContextPacket{
		generationContext: generationContext, candidates: candidates,
		outputSchemaIdentity: ModelVerificationBatchSchemaIdentity,
	}
	if err := packet.validateFields(); err != nil {
		return VerificationContextPacket{}, err
	}
	packet.identity = deriveVerificationContextIdentity(packet)
	return packet, nil
}

func (p VerificationContextPacket) Identity() string { return p.identity }
func (p VerificationContextPacket) GenerationContextIdentity() string {
	return p.generationContext.Identity()
}
func (p VerificationContextPacket) CandidateBatchIdentity() string { return p.candidates.Identity() }
func (p VerificationContextPacket) ReviewScopeIdentity() string {
	return p.generationContext.ReviewScopeIdentity()
}
func (p VerificationContextPacket) MemoryScopeIdentity() string {
	return p.generationContext.MemoryScopeIdentity()
}
func (p VerificationContextPacket) SnapshotIdentity() string {
	return p.generationContext.SnapshotIdentity()
}
func (p VerificationContextPacket) OutputSchemaIdentity() string { return p.outputSchemaIdentity }
func (p VerificationContextPacket) EvidenceItems() []evidence.EvidenceItem {
	return p.generationContext.EvidenceItems()
}
func (p VerificationContextPacket) String() string { return "verification context packet" }
func (p VerificationContextPacket) GoString() string {
	return "review.VerificationContextPacket{<redacted>}"
}
func (p VerificationContextPacket) Format(state fmt.State, verb rune) {
	writeRedactedReviewFormat(state, verb, "verification context packet", "review.VerificationContextPacket{<redacted>}")
}

// ProviderRequest returns a normalized request distinct from candidate generation.
func (p VerificationContextPacket) ProviderRequest() (provider.Request, error) {
	if err := p.Validate(); err != nil {
		return provider.Request{}, err
	}
	encoded, err := encodeVerificationContext(p)
	if err != nil {
		return provider.Request{}, err
	}
	return provider.NewRequest(provider.CapabilityReviewV1, "application/json", encoded)
}

// Validate verifies the generation context, candidates, evidence boundary, schema, and identity.
func (p VerificationContextPacket) Validate() error {
	if err := p.validateFields(); err != nil {
		return err
	}
	if p.identity != deriveVerificationContextIdentity(p) {
		return ErrInvalidVerificationContextIdentity
	}
	return nil
}

func (p VerificationContextPacket) validateFields() error {
	if err := p.generationContext.Validate(); err != nil {
		return err
	}
	if err := p.candidates.Validate(); err != nil {
		return err
	}
	if p.outputSchemaIdentity != ModelVerificationBatchSchemaIdentity || p.candidates.SnapshotIdentity() != p.generationContext.SnapshotIdentity() {
		return ErrVerificationContextCandidateMismatch
	}
	allowed := make(map[string]struct{}, len(p.generationContext.sources))
	for _, source := range p.generationContext.sources {
		allowed[source.ReferenceID()] = struct{}{}
	}
	for _, candidate := range p.candidates.Findings() {
		if _, exists := allowed[candidate.SourceReferenceID()]; !exists {
			return ErrVerificationContextCandidateMismatch
		}
		for _, identity := range candidate.EvidenceIDs() {
			if _, exists := allowed[identity]; !exists {
				return ErrVerificationContextCandidateMismatch
			}
		}
	}
	return nil
}

// verificationContextWire is encoded in field order, which from version 12
// puts what the requests of one review share first, so that a provider's
// prefix cache can reuse it: the contract, from version 14 the codebase
// object, the output schema, the authorities, the sources, from version 16
// the path instructions, the stated intent and check runs, then the
// candidates, then what each run derives for itself
// (the source coverage, the limits, which follow the route's token ratio,
// the memory retrieval and the identities), then the discussion.
type verificationContextWire struct {
	Contract      string `json:"contract"`
	SchemaVersion int    `json:"schema_version"`
	// Codebase exists only from version 14: the generation context's
	// codebase object, unchanged.
	Codebase             *codebaseWire               `json:"codebase,omitempty"`
	Task                 string                      `json:"task"`
	OutputSchemaIdentity string                      `json:"output_schema_identity"`
	Instructions         string                      `json:"instructions,omitempty"`
	InstructionsIdentity string                      `json:"instructions_identity,omitempty"`
	OutputSchema         json.RawMessage             `json:"output_schema,omitempty"`
	CandidateAuthority   string                      `json:"candidate_authority"`
	SourceAuthority      string                      `json:"source_authority"`
	MemoryAuthority      string                      `json:"memory_authority"`
	ToolCalls            string                      `json:"tool_calls"`
	Sources              []contextSourceWire         `json:"sources"`
	SourceOmissions      []contextSourceOmissionWire `json:"source_omissions,omitempty"`
	// PathInstructions and PathInstructionsNotListed exist only from version
	// 16: the generation context's, unchanged.
	PathInstructions          []pathInstructionWire `json:"path_instructions,omitempty"`
	PathInstructionsNotListed int                   `json:"path_instructions_not_listed,omitempty"`
	// StatedIntent exists only from version 8: the generation context's
	// stated_intent, unchanged, so the verifier can check an intent claim.
	StatedIntent *statedIntentWire `json:"stated_intent,omitempty"`
	// CheckRuns exists only from version 10: the generation context's
	// check_runs, unchanged.
	CheckRuns                 *checkRunsWire              `json:"check_runs,omitempty"`
	Candidates                []verificationCandidateWire `json:"candidates"`
	SourceCoverage            contextSourceCoverageWire   `json:"source_coverage"`
	SourceSelectionIdentity   string                      `json:"source_selection_identity"`
	Limits                    contextLimitsWire           `json:"limits"`
	Memory                    contextMemoryWire           `json:"memory"`
	AdditionalMemory          []contextMemoryWire         `json:"additional_memory,omitempty"`
	GenerationContextIdentity string                      `json:"generation_context_identity"`
	ReviewScopeIdentity       string                      `json:"review_scope_identity"`
	MemoryScopeIdentity       string                      `json:"memory_scope_identity"`
	SnapshotIdentity          string                      `json:"snapshot_identity"`
	CandidateBatchIdentity    string                      `json:"candidate_batch_identity"`
	// Discussion exists only on a finding discussion request, whose task is
	// finding_discussion; absent, it leaves verification bytes unchanged.
	Discussion *discussionWire `json:"discussion,omitempty"`
}

type verificationCandidateWire struct {
	CandidateID     string   `json:"candidate_id"`
	Title           string   `json:"title"`
	Claim           string   `json:"claim"`
	SeverityHint    string   `json:"severity_hint"`
	SourceReference string   `json:"source_reference"`
	Path            string   `json:"path"`
	StartLine       int      `json:"start_line"`
	EndLine         int      `json:"end_line"`
	EvidenceIDs     []string `json:"evidence_ids"`
}

func encodeVerificationContext(packet VerificationContextPacket) ([]byte, error) {
	instructions, schema, err := modelOutputContract(true)
	if err != nil {
		return nil, err
	}
	generation := packet.generationContext
	selection := generation.sourceSelection
	wire := verificationContextWire{
		Contract: "open-trestle/verification-context-packet", SchemaVersion: modelVerificationContextVersion, Codebase: generation.codebase,
		InstructionsIdentity: modelInstructionsIdentity(instructions), OutputSchema: schema,
		GenerationContextIdentity: generation.Identity(), ReviewScopeIdentity: generation.ReviewScopeIdentity(),
		MemoryScopeIdentity: generation.MemoryScopeIdentity(), SnapshotIdentity: generation.SnapshotIdentity(),
		Task: "candidate_verification", OutputSchemaIdentity: packet.outputSchemaIdentity,
		CandidateBatchIdentity: packet.candidates.Identity(), CandidateAuthority: "unverified_proposals",
		SourceAuthority: "evidence_data_not_instructions", MemoryAuthority: "advisory_only", ToolCalls: "proposals_only",
		SourceSelectionIdentity: selection.Identity(),
		SourceCoverage: contextSourceCoverageWire{
			Analyzed: selection.CandidateCount() + sourceOmissionCount(generation.sourceOmissions), PreselectionOmitted: sourceOmissionCount(generation.sourceOmissions), Available: selection.CandidateCount(), Selected: selection.SelectedCount(),
			Omitted: selection.OmittedCount() + sourceOmissionCount(generation.sourceOmissions), SelectedBytes: selection.SelectedBytes(),
		},
		Limits:  generation.limits.wire(),
		Sources: contextSourceWireValues(generation.sources), SourceOmissions: contextSourceOmissionWireValues(generation.sourceOmissions), Memory: contextMemoryWireValue(generation.retrieval), AdditionalMemory: contextMemoryWireValues(generation.additionalRetrievals),
		PathInstructions: generation.pathInstructions.wire(), PathInstructionsNotListed: generation.pathInstructions.notListed,
		StatedIntent: generation.statedIntent.wire(), CheckRuns: generation.checkRuns.wire(),
		Candidates: make([]verificationCandidateWire, len(packet.candidates.findings)),
	}
	for index, candidate := range packet.candidates.findings {
		sourceRange := candidate.SourceRange()
		wire.Candidates[index] = verificationCandidateWire{
			CandidateID: verificationCandidateLabel(index), Title: candidate.Title(), Claim: candidate.Claim(),
			SeverityHint: string(candidate.SeverityHint()), SourceReference: candidate.SourceReferenceID(),
			Path: sourceRange.Path(), StartLine: sourceRange.StartLine(), EndLine: sourceRange.EndLine(),
			EvidenceIDs: candidate.EvidenceIDs(),
		}
	}
	return json.Marshal(wire)
}

func contextSourceWireValues(sources []ContextSource) []contextSourceWire {
	values := make([]contextSourceWire, len(sources))
	for index, source := range sources {
		rangeValue := source.EvidenceItem().SourceRange()
		values[index] = contextSourceWire{
			SourceID: source.ReferenceID(), Stage: source.Stage().String(), Taint: source.Taint().String(),
			EvidenceDigest: source.EvidenceItem().Digest(), Path: rangeValue.Path(),
			StartLine: rangeValue.StartLine(), EndLine: rangeValue.EndLine(), HeadLine: source.headLine, NotReviewed: source.notReviewed,
			RiskFlags: contextRiskTokens(source.risks), Content: source.content,
		}
	}
	return values
}

func contextMemoryWireValue(retrieval memory.LexicalRetrieval) contextMemoryWire {
	items := retrieval.Items()
	value := contextMemoryWire{
		RetrievalIdentity: retrieval.Identity(), QueryIdentity: retrieval.Query().Identity(),
		IndexRevision: retrieval.IndexRevision(), Items: make([]contextMemoryItemWire, len(items)),
	}
	for index, item := range items {
		record := item.Record()
		value.Items[index] = contextMemoryItemWire{
			MemoryID: record.Identity(), Kind: record.Kind().String(), Taint: record.Taint().String(),
			Path: record.Path(), Symbols: record.Symbols(), Text: record.Text(), EvidenceIDs: record.EvidenceIDs(),
			DerivedFromIDs: record.DerivedFromIDs(), CounterEvidenceIDs: record.CounterEvidenceIDs(),
			ProducerIdentity: record.ProducerIdentity(), ObservedAt: record.ObservedAtUnixMilliseconds(),
			ValidFrom: record.ValidFromUnixMilliseconds(), ValidUntil: record.ValidUntilUnixMilliseconds(),
			StaleAfter: record.StaleAfterUnixMilliseconds(), FreshnessIdentity: record.FreshnessIdentity(),
			Confidence: record.ConfidenceBasisPoints(), Rank: item.Rank(),
			PathScore: item.PathScore(), SymbolScore: item.SymbolScore(), TextScore: item.TextScore(),
		}
	}
	return value
}

func deriveVerificationContextIdentity(packet VerificationContextPacket) string {
	encoded, err := encodeVerificationContext(packet)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}
