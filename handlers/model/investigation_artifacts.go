package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/review"
)

var ErrInvestigationArtifacts = errors.New("investigation artifact witness unavailable or inconsistent")

type InvestigationGenerationInput struct {
	identity, scope, contextArtifact, contextIdentity, memoryScope, memoryIdentity   string
	session, policy, owner, headArtifact, headSnapshot, headManifest, initialContext string
	schemaIdentity                                                                   string
	snapshot                                                                         review.ReviewSnapshot
	evidence                                                                         []evidence.EvidenceItem
	// baseEvidence names the evidence items that are removed_lines sources.
	baseEvidence  map[string]struct{}
	authorization gateway.RouteAttemptAuthorization
}

// Investigation inputs are model-generation-input version 2. One that records
// removed_lines evidence, marked "side":"base", is version 5, so every other
// investigation input keeps its version 2 bytes.
const (
	investigationInputVersion     = 2
	investigationInputBaseVersion = 5
)

func (i InvestigationGenerationInput) version() int {
	if len(i.baseEvidence) > 0 {
		return investigationInputBaseVersion
	}
	return investigationInputVersion
}

func (i InvestigationGenerationInput) values() (map[string]any, error) {
	authorization, err := gateway.EncodeRouteAttemptAuthorization(i.authorization)
	if err != nil {
		return nil, ErrInvestigationArtifacts
	}
	ranges := make([]generationRangeWire, len(i.snapshot.Ranges()))
	for n, r := range i.snapshot.Ranges() {
		ranges[n] = generationRangeWire{r.Path(), r.StartLine(), r.EndLine()}
	}
	items := make([]generationEvidenceWire, len(i.evidence))
	for n, item := range i.evidence {
		r := item.SourceRange()
		items[n] = generationEvidenceWire{ID: item.ID(), Kind: string(item.Kind()), Digest: item.Digest(), Path: r.Path(), StartLine: r.StartLine(), EndLine: r.EndLine()}
		if _, base := i.baseEvidence[item.ID()]; base {
			items[n].Side = "base"
		}
	}
	return map[string]any{"contract": "open-trestle/model-generation-input", "schema_version": i.version(), "identity": i.identity, "review_scope_identity": i.scope, "context_artifact_identity": i.contextArtifact, "context_identity": i.contextIdentity, "memory_scope_identity": i.memoryScope, "memory_identity": i.memoryIdentity, "output_schema_identity": i.schemaIdentity, "snapshot_workspace": i.snapshot.Workspace(), "snapshot_revision": i.snapshot.Revision(), "snapshot_identity": i.snapshot.Identity(), "snapshot_ranges": ranges, "evidence": items, "authorization": json.RawMessage(authorization), "investigation_session_identity": i.session, "investigation_policy_identity": i.policy, "owner_identity": i.owner, "head_snapshot_artifact_identity": i.headArtifact, "head_snapshot_identity": i.headSnapshot, "head_manifest_identity": i.headManifest, "initial_context_identity": i.initialContext, "tool_result_artifact_identities": []string{}}, nil
}

type InvestigationGenerationResult struct {
	identity, inputArtifact, turnArtifact, previous string
	input                                           InvestigationGenerationInput
	turn                                            gateway.InvestigationTurnRecord
	candidates                                      review.CandidateBatch
	execution                                       gateway.RouteExecutionRecord
}

func (r InvestigationGenerationResult) values() (map[string]any, error) {
	candidates, err := review.EncodeCandidateBatch(r.candidates)
	if err != nil {
		return nil, ErrInvestigationArtifacts
	}
	execution, err := gateway.EncodeRouteExecutionRecord(r.execution)
	if err != nil {
		return nil, ErrInvestigationArtifacts
	}
	i := r.input
	return map[string]any{"contract": "open-trestle/model-generation-result", "schema_version": 2, "identity": r.identity, "input_artifact_identity": r.inputArtifact, "context_artifact_identity": i.contextArtifact, "context_identity": i.contextIdentity, "candidate_batch_identity": r.candidates.Identity(), "route_execution_identity": r.execution.Identity(), "candidate_batch": json.RawMessage(candidates), "route_execution": json.RawMessage(execution), "investigation_session_identity": i.session, "investigation_policy_identity": i.policy, "owner_identity": i.owner, "head_snapshot_artifact_identity": i.headArtifact, "head_snapshot_identity": i.headSnapshot, "head_manifest_identity": i.headManifest, "initial_context_identity": i.initialContext, "tool_result_artifact_identities": []string{}, "generation_turn_artifact_identity": r.turnArtifact, "generation_turn_identity": r.turn.Identity(), "previous_turn_identity": r.previous}, nil
}
func investigationResultProvenance(r InvestigationGenerationResult) []string {
	ids := []string{r.inputArtifact, r.input.contextArtifact, r.input.headArtifact, r.input.session, r.input.policy, r.input.owner, r.turnArtifact, r.turn.Identity(), r.candidates.Identity(), r.execution.Identity(), r.turn.Authorization().Identity(), r.turn.Outcome().Identity(), r.turn.Reconciliation().Identity(), r.execution.Output().Identity()}
	sort.Strings(ids)
	return ids
}
func (i InvestigationGenerationInput) String() string { return "investigation input claims" }
func (i InvestigationGenerationInput) GoString() string {
	return "model.InvestigationGenerationInput{<redacted>}"
}
func (i InvestigationGenerationInput) Format(s fmt.State, verb rune) {
	writeModelRedacted(s, verb, "investigation input claims", "model.InvestigationGenerationInput{<redacted>}")
}
func (r InvestigationGenerationResult) String() string { return "witness-bound investigation result" }
func (r InvestigationGenerationResult) GoString() string {
	return "model.InvestigationGenerationResult{<redacted>}"
}
func (r InvestigationGenerationResult) Format(s fmt.State, verb rune) {
	writeModelRedacted(s, verb, "witness-bound investigation result", "model.InvestigationGenerationResult{<redacted>}")
}

func artifactPayloadHash(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}
