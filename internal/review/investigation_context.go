package review

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/georgejieh/open-trestle/audit"
	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/memory"
	"github.com/georgejieh/open-trestle/internal/policy"
	"github.com/georgejieh/open-trestle/internal/provider"
	reviewschema "github.com/georgejieh/open-trestle/schemas/review"
)

var ErrInvestigationContext = errors.New("invalid investigation context claims")

const investigationSchemaIdentity = "77367fd94611f87d36e4490729096db927b8d27b9d687a4b6ab515db70e2bbc4"

// investigationInstructionsIdentity pins the investigation rules text.
const investigationInstructionsIdentity = "990e881d4038ea3c222c4c0aed5b6dad7dbff547faa5f30ff067b3ac18072c8c"

// investigationContractIdentity pins the investigation contract text.
const investigationContractIdentity = "0cfab740b4ded09eea9be0da947e1dc242c7e5447444c21f5786ec0f90739ef2"

func InvestigationOutputSchema() []byte { return reviewschema.InvestigationOutputSchema() }

// InvestigationInstructions returns the pinned version 4 investigation rules.
// They are the recorded version 4 contract and the rule body of version 5.
func InvestigationInstructions() string { return reviewschema.InvestigationInstructions() }

// InvestigationRouteContextClaim describes routing data, not approval or a claim.
type InvestigationRouteContextClaim struct {
	Record            provider.RouteRegistryRecord
	ManifestSizeBytes uint32
	Operational       provider.RouteOperationalState
}
type InvestigationContextRouting struct {
	RegistryRevision, PerformanceRevision uint64
	Generation                            InvestigationRouteContextClaim
	Verification                          []InvestigationRouteContextClaim
	Performance                           []provider.RoutePerformanceObservation
	Requirements                          provider.ModelRequirements
	Constraints                           policy.ProviderDataConstraints
	Budget                                provider.ModelCostBudget
	VerificationRanking                   gateway.RouteRankingPolicy
	Independence                          gateway.RouteIndependencePolicy
	CatalogIdentity                       string
}
type InvestigationContextBindingOptions struct {
	Scope                                              audit.ReviewScope
	HostSessionIdentity                                string
	Policy                                             InvestigationPolicy
	HeadSnapshotArtifactIdentity, HeadSnapshotIdentity string
	HeadManifestIdentity, HeadRevisionIdentity         string
	InitialContext                                     ContextPacket
	InitialSnapshot                                    ReviewSnapshot
	Deadline                                           time.Time
	Routing                                            InvestigationContextRouting
	// OmittedSources lists, at most MaxInvestigationOmittedSources of them,
	// the repository index context the initial context left out;
	// OmittedSourcesNotListed counts the rest.
	OmittedSources          []InvestigationOmittedSource
	OmittedSourcesNotListed int
}

// MaxInvestigationOmittedSources bounds the omitted index context an
// investigation lists by path and lines.
const MaxInvestigationOmittedSources = 32

// InvestigationOmittedSource is repository index context that the initial
// context left out: its stage, the omission reason and the lines it names.
type InvestigationOmittedSource struct {
	Stage              ContextStage
	Reason, Path       string
	StartLine, EndLine int
}

// validInvestigationOmittedSources checks the listed omissions' closed tokens,
// paths and lines, and the bound on the list.
func validInvestigationOmittedSources(values []InvestigationOmittedSource, notListed int) bool {
	if len(values) > MaxInvestigationOmittedSources || notListed < 0 || notListed > maxManifestCount {
		return false
	}
	for _, value := range values {
		if !indexContextStage(value.Stage.String()) || !slices.Contains(contextManifestOmissionReasons, value.Reason) || value.Path == "" || len(value.Path) > 4096 || !utf8.ValidString(value.Path) || value.StartLine < 1 || value.EndLine < value.StartLine {
			return false
		}
	}
	return true
}

type investigationOmittedWire struct {
	Stage     string `json:"stage"`
	Reason    string `json:"reason"`
	Path      string `json:"path"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}

func investigationOmittedWires(values []InvestigationOmittedSource) []investigationOmittedWire {
	wires := make([]investigationOmittedWire, 0, len(values))
	for _, value := range values {
		wires = append(wires, investigationOmittedWire{Stage: value.Stage.String(), Reason: value.Reason, Path: value.Path, StartLine: value.StartLine, EndLine: value.EndLine})
	}
	return wires
}

// InvestigationOmittedSources reads the omitted index context that a recorded
// investigation context lists, and the count of the rest.
func InvestigationOmittedSources(payload []byte) ([]InvestigationOmittedSource, int, error) {
	var wire struct {
		Contract      string `json:"contract"`
		SchemaVersion int    `json:"schema_version"`
		Investigation struct {
			OmittedSources []investigationOmittedWire `json:"omitted_sources"`
			NotListed      int                        `json:"omitted_sources_not_listed"`
		} `json:"investigation"`
	}
	if len(payload) == 0 || len(payload) > maxProviderContextPacketBytes || json.Unmarshal(payload, &wire) != nil || wire.Contract != "open-trestle/review-context-packet" || wire.SchemaVersion != investigationContextVersion {
		return nil, 0, ErrInvestigationContext
	}
	values := []InvestigationOmittedSource{}
	for _, omitted := range wire.Investigation.OmittedSources {
		values = append(values, InvestigationOmittedSource{Stage: stageByName(omitted.Stage), Reason: omitted.Reason, Path: omitted.Path, StartLine: omitted.StartLine, EndLine: omitted.EndLine})
	}
	if !validInvestigationOmittedSources(values, wire.Investigation.NotListed) {
		return nil, 0, ErrInvestigationContext
	}
	return values, wire.Investigation.NotListed, nil
}

// InvestigationContextBinding seals caller data without establishing source custody.
type InvestigationContextBinding struct {
	identity string
	options  InvestigationContextBindingOptions
}

func NewInvestigationContextBinding(o InvestigationContextBindingOptions) (InvestigationContextBinding, error) {
	if o.Scope.Validate() != nil || o.Policy.ValidateRuntimeBudget(o.Routing.Budget) != nil || o.Deadline.UnixMilli() <= 0 || o.Deadline.UnixMilli() > 253402300799999 || o.Routing.RegistryRevision == 0 || o.Routing.PerformanceRevision == 0 || len(o.Routing.Verification) == 0 || len(o.Routing.Verification) > 64 || len(o.Routing.Performance) == 0 || len(o.Routing.Performance) > 65 || o.Routing.Requirements.Validate() != nil || o.Routing.Constraints.Validate() != nil || o.Routing.VerificationRanking.Validate() != nil || o.Routing.Independence.Validate() != nil || o.Routing.Budget.MaxOutputTokens() < o.Routing.Requirements.MinOutputTokens() {
		return InvestigationContextBinding{}, ErrInvestigationContext
	}
	for _, id := range []string{o.HostSessionIdentity, o.HeadSnapshotArtifactIdentity, o.HeadSnapshotIdentity, o.HeadManifestIdentity, o.HeadRevisionIdentity, o.Routing.CatalogIdentity} {
		if !validCandidateDigest(id) {
			return InvestigationContextBinding{}, ErrInvestigationContext
		}
	}
	if !investigationPacketMatches(o.InitialContext, o.InitialSnapshot, o.Scope.Identity(), o.HeadManifestIdentity) || !validInvestigationOmittedSources(o.OmittedSources, o.OmittedSourcesNotListed) {
		return InvestigationContextBinding{}, ErrInvestigationContext
	}
	// An investigation starts from changed code: a changed hunk, or the
	// removed text of a change that only removes files.
	foundChanged := false
	for _, source := range o.InitialContext.sources {
		if source.Stage() == ContextStageChangedHunk || source.Stage() == ContextStageRemovedLines {
			foundChanged = true
		}
	}
	if !foundChanged {
		return InvestigationContextBinding{}, ErrInvestigationContext
	}
	records := map[string]InvestigationRouteContextClaim{}
	all := make([]InvestigationRouteContextClaim, 0, 1+len(o.Routing.Verification))
	all = append(all, o.Routing.Generation)
	all = append(all, o.Routing.Verification...)
	verifierIDs := map[string]bool{}
	verifierRefs := map[provider.RouteReference]bool{}
	for i, claim := range all {
		if claim.Record.Validate() != nil || claim.Record.RegistryRevision() != o.Routing.RegistryRevision || claim.ManifestSizeBytes == 0 || claim.ManifestSizeBytes > 1<<20 || claim.Operational.Validate() != nil || claim.Operational.RecordIdentity() != claim.Record.Identity() {
			return InvestigationContextBinding{}, ErrInvestigationContext
		}
		if prior, ok := records[claim.Record.Identity()]; ok && (prior.ManifestSizeBytes != claim.ManifestSizeBytes || prior.Operational != claim.Operational) {
			return InvestigationContextBinding{}, ErrInvestigationContext
		}
		records[claim.Record.Identity()] = claim
		if i > 0 {
			ref := claim.Record.RouteCandidateDeclaration().RouteCapabilityDeclaration().RouteReference()
			if verifierIDs[claim.Record.Identity()] || verifierRefs[ref] {
				return InvestigationContextBinding{}, ErrInvestigationContext
			}
			verifierIDs[claim.Record.Identity()] = true
			verifierRefs[ref] = true
		}
	}
	if len(records) != len(o.Routing.Performance) {
		return InvestigationContextBinding{}, ErrInvestigationContext
	}
	seen := map[string]bool{}
	for _, obs := range o.Routing.Performance {
		if obs.Validate() != nil || obs.ObservationRevision() != o.Routing.PerformanceRevision || seen[obs.RecordIdentity()] {
			return InvestigationContextBinding{}, ErrInvestigationContext
		}
		if _, ok := records[obs.RecordIdentity()]; !ok {
			return InvestigationContextBinding{}, ErrInvestigationContext
		}
		seen[obs.RecordIdentity()] = true
	}
	o.Routing.Verification = append([]InvestigationRouteContextClaim(nil), o.Routing.Verification...)
	sort.Slice(o.Routing.Verification, func(i, j int) bool {
		return o.Routing.Verification[i].Record.Identity() < o.Routing.Verification[j].Record.Identity()
	})
	o.Routing.Performance = append([]provider.RoutePerformanceObservation(nil), o.Routing.Performance...)
	sort.Slice(o.Routing.Performance, func(i, j int) bool {
		return o.Routing.Performance[i].RecordIdentity() < o.Routing.Performance[j].RecordIdentity()
	})
	o.InitialContext = cloneInvestigationPacket(o.InitialContext)
	o.InitialSnapshot = cloneInvestigationSnapshot(o.InitialSnapshot)
	o.OmittedSources = slices.Clone(o.OmittedSources)
	o.Deadline = time.UnixMilli(o.Deadline.UnixMilli()).UTC()
	value := InvestigationContextBinding{options: o}
	value.identity = deriveInvestigationBinding(o)
	return value, nil
}
func (b InvestigationContextBinding) Identity() string { return b.identity }
func (b InvestigationContextBinding) Validate() error {
	canonical, err := NewInvestigationContextBinding(b.options)
	if err != nil || b.identity != canonical.identity || !validCandidateDigest(b.identity) {
		return ErrInvestigationContext
	}
	return nil
}
func investigationRouteDescriptor(c InvestigationRouteContextClaim) []any {
	return []any{c.Record.Identity(), c.ManifestSizeBytes, c.Operational.ObservationRevision(), c.Operational.Health().String(), c.Operational.Quota().String()}
}
func deriveInvestigationBinding(o InvestigationContextBindingOptions) string {
	verifiers := []any{}
	for _, c := range o.Routing.Verification {
		verifiers = append(verifiers, investigationRouteDescriptor(c))
	}
	performance := []any{}
	for _, p := range o.Routing.Performance {
		performance = append(performance, []any{p.RecordIdentity(), p.ObservationRevision(), p.LatencyKnown(), p.P95LatencyMilliseconds(), p.SampleCount()})
	}
	features := []string{}
	for _, v := range o.Routing.Requirements.RequiredFeatures() {
		features = append(features, v.String())
	}
	zones := []string{}
	for z := provider.ProviderZoneLocal; z <= provider.ProviderZoneSubscriptionOAuth; z++ {
		if o.Routing.Constraints.AllowedProviderZones().Allows(z) {
			zones = append(zones, z.String())
		}
	}
	encoded, _ := json.Marshal([]any{"open-trestle/investigation-session", 2, investigationOmittedWires(o.OmittedSources), o.OmittedSourcesNotListed, "fixed_generation_route_v1", o.HostSessionIdentity, o.Scope.Identity(), o.Policy.Identity(), o.HeadSnapshotArtifactIdentity, o.HeadSnapshotIdentity, o.HeadManifestIdentity, o.HeadRevisionIdentity, o.InitialContext.Identity(), o.InitialSnapshot.Identity(), o.Deadline.UnixMilli(), o.Routing.CatalogIdentity, o.Routing.RegistryRevision, o.Routing.PerformanceRevision, investigationRouteDescriptor(o.Routing.Generation), verifiers, performance, o.Routing.VerificationRanking.Identity(), o.Routing.Independence.Identity(), o.Routing.Requirements.MinContextTokens(), o.Routing.Requirements.MinOutputTokens(), features, string(o.Routing.Constraints.Classification()), zones, o.Routing.Constraints.ContentLoggingAllowed(), o.Routing.Budget.EstimatedInputTokens(), o.Routing.Budget.MaxOutputTokens(), o.Routing.Budget.MaxCostMicroUSD()})
	return investigationContextDigest(encoded)
}

func investigationPacketMatches(p ContextPacket, s ReviewSnapshot, scope, manifest string) bool {
	if !validAcquiredReviewWorkspace(s.Workspace()) || len(p.sources) > maxSelectedContextSources || len(s.ranges) > maxSelectedContextSources || len(p.sourceOmissions) > 16384 || len(p.additionalRetrievals) >= 64 || len(p.sourceSelection.entries) > maxContextSourceCandidates {
		return false
	}
	var sourceBytes uint64
	for _, source := range p.sources {
		if uint64(source.SizeBytes()) > uint64(maxContextAggregateBytes)-sourceBytes {
			return false
		}
		sourceBytes += uint64(source.SizeBytes())
	}
	if sourceBytes > uint64(p.limits.MaxSourceBytes()) {
		return false
	}
	// A snapshot may hold no head range only for a change that only removes
	// files: every source is then removed text, which the loop below admits
	// only when it names no head line.
	if len(s.ranges) > maxSelectedContextSources || len(p.sources) == 0 || len(p.sources) > maxSelectedContextSources || s.Validate() != nil || p.Validate() != nil || p.ReviewScopeIdentity() != scope || p.SnapshotIdentity() != s.Identity() || p.Task() != ContextTaskCandidateGeneration || p.MemoryItemCount() != 0 || p.limits.MaxMemoryItems() != 0 {
		return false
	}
	type rangeWire struct {
		Path  string `json:"path"`
		Start int    `json:"start"`
		End   int    `json:"end"`
		File  string `json:"file"`
	}
	byRange := map[evidence.SourceRange]string{}
	byPath := map[string]string{}
	bindings := map[string]bool{}
	headSources := 0
	for _, source := range p.sources {
		if !source.HasSliceBinding() || source.SliceBinding().Validate() != nil {
			return false
		}
		binding := source.SliceBinding()
		if bindings[binding.Identity()] {
			return false
		}
		bindings[binding.Identity()] = true
		// Removed base lines are bound to the base file and carry base line
		// numbers, so they are neither head ranges nor snapshot ranges.
		if source.Stage() == ContextStageRemovedLines {
			continue
		}
		headSources++
		span := source.EvidenceItem().SourceRange()
		file := binding.RepositoryFileIdentity()
		if byRange[span] != "" || byPath[span.Path()] != "" && byPath[span.Path()] != file {
			return false
		}
		byRange[span] = file
		byPath[span.Path()] = file
	}
	if len(s.ranges) != headSources {
		return false
	}
	// A deletion point's removed text is supplied only beside a head source of
	// the same file; the removed text of an emptied or removed file has no
	// head line and needs none.
	for _, source := range p.sources {
		if source.Stage() == ContextStageRemovedLines && source.HeadLine() != 0 && byPath[source.EvidenceItem().SourceRange().Path()] == "" {
			return false
		}
	}
	ranges := make([]rangeWire, len(s.ranges))
	for i, span := range s.ranges {
		file := byRange[span]
		if file == "" {
			return false
		}
		if i > 0 {
			previous := s.ranges[i-1]
			if previous.Path() > span.Path() || previous.Path() == span.Path() && (previous.StartLine() > span.StartLine() || previous.StartLine() == span.StartLine() && previous.EndLine() >= span.EndLine()) {
				return false
			}
		}
		ranges[i] = rangeWire{span.Path(), span.StartLine(), span.EndLine(), file}
	}
	// This is the existing acquired range-set recipe, using claimed file identities.
	encoded, _ := json.Marshal(struct {
		Contract string      `json:"contract"`
		Version  int         `json:"version"`
		Manifest string      `json:"manifest"`
		Ranges   []rangeWire `json:"ranges"`
	}{"open-trestle/acquired-review-range-set", 1, manifest, ranges})
	return s.Revision() == investigationContextDigest(encoded)
}
func cloneInvestigationSnapshot(s ReviewSnapshot) ReviewSnapshot {
	s.ranges = append([]evidence.SourceRange(nil), s.ranges...)
	return s
}
func cloneInvestigationPacket(p ContextPacket) ContextPacket {
	p.sources = p.Sources()
	p.sourceOmissions = p.SourceOmissions()
	p.additionalRetrievals = append([]memory.LexicalRetrieval(nil), p.additionalRetrievals...)
	p.sourceSelection.entries = p.sourceSelection.Entries()
	p.sourceSelection.selectedSources = p.sourceSelection.SelectedSources()
	return p
}

// InvestigationResultAnnotation holds canonical caller data, not tool-success proof.
type InvestigationResultAnnotation struct{ artifactIdentity, payload string }

func NewInvestigationResultAnnotation(artifactIdentity string, payload []byte) (InvestigationResultAnnotation, error) {
	if !validCandidateDigest(artifactIdentity) {
		return InvestigationResultAnnotation{}, ErrInvestigationContext
	}
	if _, err := investigationAnnotationObject(payload); err != nil {
		return InvestigationResultAnnotation{}, err
	}
	return InvestigationResultAnnotation{artifactIdentity: artifactIdentity, payload: string(payload)}, nil
}
func (a InvestigationResultAnnotation) ArtifactIdentity() string { return a.artifactIdentity }
func (a InvestigationResultAnnotation) Payload() []byte          { return []byte(a.payload) }
func investigationAnnotationObject(payload []byte) (map[string]any, error) {
	if len(payload) == 0 || len(payload) > 64<<10 || !utf8.Valid(payload) || !validProposalUnicode(payload) {
		return nil, ErrInvestigationContext
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	if !consumeInvestigationAnnotation(decoder, 0) {
		return nil, ErrInvestigationContext
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, ErrInvestigationContext
	}
	decoder = json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var value map[string]any
	if decoder.Decode(&value) != nil || value == nil {
		return nil, ErrInvestigationContext
	}
	// Both keys are added by the host when the result enters a request.
	for _, key := range []string{"artifact_identity", "risk_flags"} {
		if _, exists := value[key]; exists {
			return nil, ErrInvestigationContext
		}
	}
	canonical, err := json.Marshal(value)
	if err != nil || !bytes.Equal(canonical, payload) {
		return nil, ErrInvestigationContext
	}
	return value, nil
}
func consumeInvestigationAnnotation(d *json.Decoder, depth int) bool {
	if depth > 32 {
		return false
	}
	token, err := d.Token()
	if err != nil {
		return false
	}
	if number, ok := token.(json.Number); ok {
		text := number.String()
		n, err := strconv.ParseUint(text, 10, 64)
		return err == nil && strconv.FormatUint(n, 10) == text
	}
	delim, container := token.(json.Delim)
	if !container {
		return true
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return false
			}
			name, ok := key.(string)
			if !ok || seen[name] || len(seen) >= 128 {
				return false
			}
			seen[name] = true
			if !consumeInvestigationAnnotation(d, depth+1) {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim('}')
	case '[':
		count := 0
		for d.More() {
			count++
			if count > 1024 || !consumeInvestigationAnnotation(d, depth+1) {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim(']')
	}
	return false
}

// InvestigationContextState is one turn's state. ReferencedResults is how many
// of the oldest Results the turn sends as references instead of in full; the
// newest result is always sent in full.
type InvestigationContextState struct {
	Turn                                             uint8
	PreviousRequestIdentity, PreviousOutcomeIdentity string
	NewResultArtifactIdentities                      []string
	Results                                          []InvestigationResultAnnotation
	ReferencedResults                                uint8
	ScannedBytes, ReturnedBytes                      uint64
	ToolCallsUsed                                    uint8
}
type InvestigationGenerationContext struct {
	identity, payload string
	binding           InvestigationContextBinding
	selected          ContextPacket
	snapshot          ReviewSnapshot
	state             InvestigationContextState
}

func NewInvestigationGenerationContext(binding InvestigationContextBinding, selected ContextPacket, snapshot ReviewSnapshot, state InvestigationContextState) (InvestigationGenerationContext, error) {
	if binding.Validate() != nil {
		return InvestigationGenerationContext{}, ErrInvestigationContext
	}
	o := binding.options
	p := o.Policy
	if state.Turn == 0 || uint64(state.Turn) > p.MaxModelTurns() || uint64(state.ToolCallsUsed) > p.MaxToolCalls() || state.ToolCallsUsed != state.Turn-1 || len(state.Results) != int(state.ToolCallsUsed) || len(state.NewResultArtifactIdentities) > 1 || state.ScannedBytes > p.MaxScannedBytes() || state.ReturnedBytes > p.MaxReturnedBytes() || !investigationPacketMatches(selected, snapshot, o.Scope.Identity(), o.HeadManifestIdentity) || snapshot.Workspace() != o.InitialSnapshot.Workspace() || selected.MemoryScopeIdentity() != o.InitialContext.MemoryScopeIdentity() || selected.MemoryIdentity() != o.InitialContext.MemoryIdentity() {
		return InvestigationGenerationContext{}, ErrInvestigationContext
	}
	if state.Turn == 1 {
		if state.PreviousRequestIdentity != "" || state.PreviousOutcomeIdentity != "" || len(state.NewResultArtifactIdentities) != 0 || state.ReturnedBytes != 0 || selected.Identity() != o.InitialContext.Identity() || snapshot.Identity() != o.InitialSnapshot.Identity() {
			return InvestigationGenerationContext{}, ErrInvestigationContext
		}
	} else if !validCandidateDigest(state.PreviousRequestIdentity) || !validCandidateDigest(state.PreviousOutcomeIdentity) || len(state.NewResultArtifactIdentities) != 1 || state.NewResultArtifactIdentities[0] != state.Results[len(state.Results)-1].artifactIdentity {
		return InvestigationGenerationContext{}, ErrInvestigationContext
	}
	initial := map[string]ContextSource{}
	current := map[string]ContextSource{}
	for _, source := range o.InitialContext.sources {
		initial[source.ReferenceID()] = source
	}
	for _, source := range selected.sources {
		current[source.ReferenceID()] = source
		if original, ok := initial[source.ReferenceID()]; ok {
			if original.Identity() != source.Identity() {
				return InvestigationGenerationContext{}, ErrInvestigationContext
			}
		} else if source.Stage() != ContextStageRepositoryContext {
			return InvestigationGenerationContext{}, ErrInvestigationContext
		}
	}
	for id, source := range initial {
		if current[id].Identity() != source.Identity() {
			return InvestigationGenerationContext{}, ErrInvestigationContext
		}
	}
	omissions := map[ContextSourceOmission]bool{}
	for _, omission := range selected.sourceOmissions {
		omissions[omission] = true
	}
	for _, omission := range o.InitialContext.sourceOmissions {
		if !omissions[omission] {
			return InvestigationGenerationContext{}, ErrInvestigationContext
		}
	}
	carried := map[string]string{}
	for _, source := range selected.sources {
		carried[source.ReferenceID()] = source.content
	}
	seen := map[string]bool{}
	results := make([]any, 0, len(state.Results))
	var payloadBytes uint64
	if len(state.Results) == 0 && state.ReferencedResults != 0 || len(state.Results) > 0 && int(state.ReferencedResults) >= len(state.Results) {
		return InvestigationGenerationContext{}, ErrInvestigationContext
	}
	for index, annotation := range state.Results {
		if !validCandidateDigest(annotation.artifactIdentity) || seen[annotation.artifactIdentity] || uint64(len(annotation.payload)) > p.MaxResultBytes() {
			return InvestigationGenerationContext{}, ErrInvestigationContext
		}
		seen[annotation.artifactIdentity] = true
		if uint64(len(annotation.payload)) > p.MaxReturnedBytes()-payloadBytes {
			return InvestigationGenerationContext{}, ErrInvestigationContext
		}
		payloadBytes += uint64(len(annotation.payload))
		value, err := investigationAnnotationObject([]byte(annotation.payload))
		if err != nil {
			return InvestigationGenerationContext{}, ErrInvestigationContext
		}
		if index < int(state.ReferencedResults) {
			value = investigationResultReference(len(annotation.payload), value)
		} else {
			omitCarriedContent(value, carried)
		}
		value["artifact_identity"] = annotation.artifactIdentity
		value["risk_flags"] = contextRiskTokens(investigationResultRisks(value))
		results = append(results, value)
	}
	if payloadBytes > state.ReturnedBytes {
		return InvestigationGenerationContext{}, ErrInvestigationContext
	}
	canonicalBinding, err := NewInvestigationContextBinding(o)
	if err != nil {
		return InvestigationGenerationContext{}, ErrInvestigationContext
	}
	state.NewResultArtifactIdentities = append([]string{}, state.NewResultArtifactIdentities...)
	state.Results = append([]InvestigationResultAnnotation(nil), state.Results...)
	value := InvestigationGenerationContext{binding: canonicalBinding, selected: cloneInvestigationPacket(selected), snapshot: cloneInvestigationSnapshot(snapshot), state: state}
	payload, err := encodeInvestigationContext(value, results)
	if err != nil {
		return InvestigationGenerationContext{}, err
	}
	value.payload = string(payload)
	value.identity = investigationContextDigest(payload)
	return value, nil
}

func encodeInvestigationContext(value InvestigationGenerationContext, results []any) ([]byte, error) {
	schema, instructions := InvestigationOutputSchema(), investigationContract
	// The rules and the contract are pinned, so neither can drift unnoticed.
	if investigationContextDigest(schema) != investigationSchemaIdentity || investigationContextDigest([]byte(InvestigationInstructions())) != investigationInstructionsIdentity || investigationContextDigest([]byte(instructions)) != investigationContractIdentity {
		return nil, ErrInvestigationContext
	}
	legacy, err := encodeContextPacket(value.selected)
	if err != nil {
		return nil, ErrInvestigationContext
	}
	var wire map[string]json.RawMessage
	if json.Unmarshal(legacy, &wire) != nil {
		return nil, ErrInvestigationContext
	}
	set := func(key string, v any) { wire[key], _ = json.Marshal(v) }
	set("schema_version", investigationContextVersion)
	// An investigation context sends its contract only in the trusted system
	// channel; the payload binds it by instructions_identity and carries no
	// instruction prose.
	delete(wire, "instructions")
	set("instructions_identity", modelInstructionsIdentity(instructions))
	wire["output_schema"] = json.RawMessage(schema)
	set("output_schema_identity", investigationSchemaIdentity)
	set("tool_calls", "host_admitted_snapshot_read_v1")
	if _, ok := wire["source_omissions"]; !ok {
		wire["source_omissions"] = json.RawMessage("[]")
	}
	if _, ok := wire["additional_memory"]; !ok {
		wire["additional_memory"] = json.RawMessage("[]")
	}
	o, s := value.binding.options, value.state
	snapshotRef := investigationContextDigest(mustInvestigationJSON([]any{"open-trestle/investigation-snapshot-ref", 1, value.binding.Identity(), o.Scope.Identity(), o.HeadSnapshotArtifactIdentity, o.HeadSnapshotIdentity}))
	set("investigation", investigationStateWire{SessionIdentity: value.binding.Identity(), PolicyIdentity: o.Policy.Identity(), RoutingMode: "fixed_generation_route_v1", GenerationRouteRecordIdentity: o.Routing.Generation.Record.Identity(),
		SnapshotArtifactIdentity: o.HeadSnapshotArtifactIdentity, SnapshotIdentity: o.HeadSnapshotIdentity, ManifestIdentity: o.HeadManifestIdentity, InitialContextIdentity: o.InitialContext.Identity(), InitialSelectedSnapshotIdentity: o.InitialSnapshot.Identity(),
		SnapshotRef: snapshotRef, MemoryState: "empty_not_ingested", OmittedSources: investigationOmittedWires(o.OmittedSources), OmittedSourcesNotListed: o.OmittedSourcesNotListed, ToolResults: results, Turn: s.Turn, PreviousRequestIdentity: s.PreviousRequestIdentity, PreviousOutcomeIdentity: s.PreviousOutcomeIdentity,
		PreviousToolResultIdentities: s.NewResultArtifactIdentities, ScannedBytes: s.ScannedBytes, ReturnedBytes: s.ReturnedBytes, ToolCallsUsed: s.ToolCallsUsed, ReferencedResults: s.ReferencedResults})
	var encoded bytes.Buffer
	encoded.WriteByte('{')
	for _, key := range investigationContextKeys {
		field, ok := wire[key]
		if !ok {
			continue
		}
		if encoded.Len() > 1 {
			encoded.WriteByte(',')
		}
		encoded.Write(mustInvestigationJSON(key))
		encoded.WriteByte(':')
		encoded.Write(field)
		delete(wire, key)
	}
	encoded.WriteByte('}')
	if len(wire) != 0 || !json.Valid(encoded.Bytes()) || encoded.Len() > maxProviderContextPacketBytes {
		return nil, ErrInvestigationContext
	}
	return encoded.Bytes(), nil
}

// investigationContextKeys orders an investigation context's fields so that
// each turn of a run extends the one before it: the contract and output
// schema, the authorities, the sources and the rest of the review's context,
// the identities of the run, then the investigation state, whose tool results
// come before the turn's own fields.
var investigationContextKeys = []string{
	"contract", "schema_version", "task", "output_schema_identity", "instructions_identity", "output_schema",
	"source_authority", "memory_authority", "tool_calls", "limits", "sources", "source_omissions", "memory", "additional_memory",
	"stated_intent", "pattern_hygiene", "repository_checks", "check_runs", "specialist",
	"source_coverage", "source_selection_identity", "context_manifest", "review_scope_identity", "memory_scope_identity", "snapshot_identity",
	"investigation",
}

type investigationStateWire struct {
	SessionIdentity                 string                     `json:"session_identity"`
	PolicyIdentity                  string                     `json:"policy_identity"`
	RoutingMode                     string                     `json:"routing_mode"`
	GenerationRouteRecordIdentity   string                     `json:"generation_route_record_identity"`
	SnapshotArtifactIdentity        string                     `json:"snapshot_artifact_identity"`
	SnapshotIdentity                string                     `json:"snapshot_identity"`
	ManifestIdentity                string                     `json:"manifest_identity"`
	InitialContextIdentity          string                     `json:"initial_context_identity"`
	InitialSelectedSnapshotIdentity string                     `json:"initial_selected_snapshot_identity"`
	SnapshotRef                     string                     `json:"snapshot_ref"`
	MemoryState                     string                     `json:"memory_state"`
	OmittedSources                  []investigationOmittedWire `json:"omitted_sources,omitempty"`
	OmittedSourcesNotListed         int                        `json:"omitted_sources_not_listed,omitempty"`
	ToolResults                     []any                      `json:"tool_results"`
	Turn                            uint8                      `json:"turn"`
	PreviousRequestIdentity         string                     `json:"previous_request_identity"`
	PreviousOutcomeIdentity         string                     `json:"previous_outcome_identity"`
	PreviousToolResultIdentities    []string                   `json:"previous_tool_result_identities"`
	ScannedBytes                    uint64                     `json:"scanned_bytes"`
	ReturnedBytes                   uint64                     `json:"returned_bytes"`
	ToolCallsUsed                   uint8                      `json:"tool_calls_used"`
	ReferencedResults               uint8                      `json:"referenced_results,omitempty"`
}

// maxReferenceFirstLineBytes bounds the first line a reference shows.
const maxReferenceFirstLineBytes = 160

// investigationResultReference is what a turn sends in place of an earlier
// tool result of payloadBytes bytes: the tool and the arguments it was called
// with, the paths of the slices it returned, its size and the first line of
// its first slice. The tool can be called again with the same arguments.
func investigationResultReference(payloadBytes int, value map[string]any) map[string]any {
	reference := map[string]any{"reference": true, "tool": value["tool"], "result_bytes": payloadBytes}
	for _, key := range []string{"file_ref", "file_refs", "start_line", "end_line", "literal"} {
		switch field := value[key].(type) {
		case string:
			if field != "" {
				reference[key] = field
			}
		case []any:
			if len(field) > 0 {
				reference[key] = field
			}
		case json.Number:
			if field.String() != "0" {
				reference[key] = field
			}
		}
	}
	paths := []string{}
	entries, _ := value["sources"].([]any)
	for index, entry := range entries {
		slice, _ := entry.(map[string]any)
		if path, ok := slice["path"].(string); ok && !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
		if content, ok := slice["content"].(string); ok && index == 0 {
			if line, _, _ := strings.Cut(content, "\n"); line != "" {
				reference["first_line"] = truncateUTF8(strings.TrimSuffix(line, "\r"), maxReferenceFirstLineBytes)
			}
		}
	}
	if len(paths) > 0 {
		reference["paths"] = paths
	}
	return reference
}

// truncateUTF8 cuts text to at most limit bytes on a character boundary.
func truncateUTF8(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

// omitCarriedContent removes the content of each slice in a tool result's
// sources that the context's sources carry under the same source_id with the
// same text, so that text is sent once. A slice the selection left out keeps
// its content.
func omitCarriedContent(value map[string]any, carried map[string]string) {
	entries, _ := value["sources"].([]any)
	for _, entry := range entries {
		slice, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		id, _ := slice["binding_identity"].(string)
		content, _ := slice["content"].(string)
		if text, ok := carried[id]; ok && text == content {
			delete(slice, "content")
		}
	}
}

// investigationResultRisks applies the source risk rules to one raw tool result
// as the model sees it: the content rules to every string value, which covers
// returned file text, search matches and paths, and the agent_configuration
// path rule to every value of a "path" key. The flags mark the raw copy for
// attention exactly as they mark sources; they never change the persisted tool
// result record, suppress review, or grant authority.
func investigationResultRisks(value any) ContextRisk {
	var risks ContextRisk
	var walk func(key string, value any)
	walk = func(key string, value any) {
		switch typed := value.(type) {
		case map[string]any:
			for name, item := range typed {
				walk(name, item)
			}
		case []any:
			for _, item := range typed {
				walk(key, item)
			}
		case string:
			path := ""
			if key == "path" {
				path = typed
			}
			risks |= detectSourceRisks(path, typed)
		}
	}
	walk("", value)
	return risks
}

func mustInvestigationJSON(value any) []byte { encoded, _ := json.Marshal(value); return encoded }
func investigationContextDigest(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}
func (c InvestigationGenerationContext) Identity() string { return c.identity }
func (c InvestigationGenerationContext) Snapshot() ReviewSnapshot {
	return cloneInvestigationSnapshot(c.snapshot)
}
func (c InvestigationGenerationContext) EvidenceItems() []evidence.EvidenceItem {
	return c.selected.EvidenceItems()
}

// RemovedLinesEvidence returns the IDs of the selected removed_lines sources,
// whose evidence lines are base lines outside the head snapshot.
func (c InvestigationGenerationContext) RemovedLinesEvidence() map[string]struct{} {
	ids := map[string]struct{}{}
	for id := range c.removedLinesSources() {
		ids[id] = struct{}{}
	}
	return ids
}

// removedLinesSources returns the selected removed_lines sources by ID, with
// their head lines.
func (c InvestigationGenerationContext) removedLinesSources() map[string]int {
	removed := map[string]int{}
	for _, source := range c.selected.sources {
		if source.Stage() == ContextStageRemovedLines {
			removed[source.ReferenceID()] = source.HeadLine()
		}
	}
	return removed
}

// ParseInvestigationCandidateBatch strictly decodes the candidates of one
// investigation turn against its exact context. A candidate located in a
// removed_lines source is a base-side finding inside its base lines, with the
// source's head line; the uncategorized batch then records sides. Base and
// head lines never cover each other.
func ParseInvestigationCandidateBatch(response provider.Response, context InvestigationGenerationContext) (CandidateBatch, error) {
	return parseCandidateBatch(response, context.snapshot, context.selected.EvidenceItems(), 1, removedLinesAnchorRules(context.selected.sources))
}

func (c InvestigationGenerationContext) Validate() error {
	canonical, err := NewInvestigationGenerationContext(c.binding, c.selected, c.snapshot, c.state)
	if err != nil || c.identity != canonical.identity || c.payload != canonical.payload {
		return ErrInvestigationContext
	}
	return nil
}
func (c InvestigationGenerationContext) ProviderRequest() (provider.Request, error) {
	if c.Validate() != nil {
		return provider.Request{}, ErrInvestigationContext
	}
	return provider.NewRequest(provider.CapabilityReviewV1, "application/json", []byte(c.payload))
}

// NewInvestigationVerificationRequestContext projects data without authorizing a verifier.
func NewInvestigationVerificationRequestContext(final InvestigationGenerationContext, candidates CandidateBatch) (VerificationRequestContext, error) {
	if final.Validate() != nil || candidates.Validate() != nil || candidates.SnapshotIdentity() != final.snapshot.Identity() {
		return VerificationRequestContext{}, ErrInvestigationContext
	}
	p := final.selected
	allowed := map[string]evidence.EvidenceItem{}
	for _, item := range p.EvidenceItems() {
		allowed[item.ID()] = item
	}
	removed := final.removedLinesSources()
	for _, candidate := range candidates.Findings() {
		source, ok := allowed[candidate.SourceReferenceID()]
		headLine, baseAnchor := removed[candidate.SourceReferenceID()]
		if !ok || baseAnchor != (candidate.Side() == LineSideBase) || baseAnchor && candidate.HeadLine() != headLine || !rangeContains(source.SourceRange(), candidate.SourceRange()) {
			return VerificationRequestContext{}, ErrInvestigationContext
		}
		// Cited evidence must cover the anchored lines on the same side: base
		// line numbers never cover head lines, nor head line numbers base ones.
		cited := false
		for _, id := range candidate.EvidenceIDs() {
			item, ok := allowed[id]
			if !ok {
				return VerificationRequestContext{}, ErrInvestigationContext
			}
			if _, baseLines := removed[id]; baseLines == baseAnchor {
				cited = cited || rangeContains(item.SourceRange(), candidate.SourceRange())
			}
		}
		if !cited {
			return VerificationRequestContext{}, ErrInvestigationContext
		}
	}
	legacy, err := encodeContextPacket(p)
	if err != nil {
		return VerificationRequestContext{}, ErrInvestigationContext
	}
	control, err := NewVerificationRequestContext(legacy, p.Identity(), p.ReviewScopeIdentity(), p.MemoryScopeIdentity(), p.MemoryIdentity(), final.snapshot, p.EvidenceItems(), candidates)
	if err != nil {
		return VerificationRequestContext{}, ErrInvestigationContext
	}
	var wire verificationContextWire
	if json.Unmarshal(control.Payload(), &wire) != nil {
		return VerificationRequestContext{}, ErrInvestigationContext
	}
	wire.GenerationContextIdentity = final.Identity()
	payload, err := json.Marshal(wire)
	if err != nil || len(payload) > maxProviderContextPacketBytes {
		return VerificationRequestContext{}, ErrInvestigationContext
	}
	identity := investigationContextDigest(payload)
	summaries, err := summarizeContextSourceOmissions(wire.SourceOmissions, wire.SourceCoverage.Omitted-wire.SourceCoverage.PreselectionOmitted)
	if err != nil {
		return VerificationRequestContext{}, ErrInvestigationContext
	}
	analyzed, omitted, instruction := changedSourceCoverage(wire.SourceCoverage, wire.SourceOmissions)
	coverage, err := newContextSourceCoverage(identity, p.ReviewScopeIdentity(), final.snapshot.Identity(), candidates.Identity(), analyzed, wire.SourceCoverage.Selected, omitted, summaries)
	coverage.instructionOmittedCount = instruction
	if err != nil {
		return VerificationRequestContext{}, ErrInvestigationContext
	}
	result := VerificationRequestContext{identity: identity, generationContextIdentity: final.Identity(), reviewScopeIdentity: p.ReviewScopeIdentity(), snapshot: cloneInvestigationSnapshot(final.snapshot), candidates: candidates, evidenceItems: p.EvidenceItems(), sourceCoverage: coverage, payload: string(payload)}
	if result.Validate() != nil {
		return VerificationRequestContext{}, ErrInvestigationContext
	}
	return result, nil
}
func (b InvestigationContextBinding) String() string { return "investigation context binding" }
func (b InvestigationContextBinding) GoString() string {
	return "review.InvestigationContextBinding{<redacted>}"
}
func (b InvestigationContextBinding) Format(s fmt.State, verb rune) {
	_, _ = s.Write([]byte("investigation context binding"))
}
func (a InvestigationResultAnnotation) String() string { return "investigation result annotation" }
func (a InvestigationResultAnnotation) GoString() string {
	return "review.InvestigationResultAnnotation{<redacted>}"
}
func (a InvestigationResultAnnotation) Format(s fmt.State, verb rune) {
	_, _ = s.Write([]byte("investigation result annotation"))
}
func (c InvestigationGenerationContext) String() string { return "investigation generation context" }
func (c InvestigationGenerationContext) GoString() string {
	return "review.InvestigationGenerationContext{<redacted>}"
}
func (c InvestigationGenerationContext) Format(s fmt.State, verb rune) {
	_, _ = s.Write([]byte("investigation generation context"))
}
