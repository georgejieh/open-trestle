package model

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/artifact"
	"github.com/georgejieh/open-trestle/audit"
	"github.com/georgejieh/open-trestle/controlplane"
	source "github.com/georgejieh/open-trestle/handlers/source"
	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/memory"
	"github.com/georgejieh/open-trestle/internal/policy"
	"github.com/georgejieh/open-trestle/internal/provider"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/internal/scm"
)

func artifactsCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func artifactsHash(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
func artifactsJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	artifactsCheck(t, err)
	return b
}
func artifactsID(s string) string { return artifactsHash([]byte(s)) }

type artifactsSource struct {
	id     evidence.SourceAdapterIdentity
	result scm.SourceAdapterResult
	calls  int
}

func (s *artifactsSource) Identity() evidence.SourceAdapterIdentity { return s.id }
func (s *artifactsSource) Acquire(ctx context.Context, r evidence.RepositoryAcquisitionRequest) scm.SourceAdapterResult {
	s.calls++
	return s.result
}

type artifactsRegistry struct{ record provider.RouteRegistryRecord }

func (r artifactsRegistry) LookupRouteRegistryRecord(ctx context.Context, id string) (provider.RouteRegistryRecord, error) {
	return r.record, nil
}

type artifactsManifest []byte

func (m artifactsManifest) OpenRouteEvidenceManifest(ctx context.Context, id string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(m)), nil
}

type artifactsModel struct {
	t        *testing.T
	scope    audit.ReviewScope
	ledger   audit.Ledger
	adapter  string
	foreign  bool
	calls    []gateway.RouteDispatchRequest
	response provider.Response
}

func (m *artifactsModel) AdapterID() string             { return m.adapter }
func (m *artifactsModel) ConfigurationIdentity() string { return artifactsID(m.adapter) }
func (m *artifactsModel) DispatchRoute(ctx context.Context, r gateway.RouteDispatchRequest) gateway.RouteDispatchResult {
	artifactsCheck(m.t, r.Validate())
	events, err := m.ledger.Read(ctx, m.scope, 0, 100)
	artifactsCheck(m.t, err)
	claimed := false
	for _, e := range events {
		if e.Kind() == audit.EventRouteAttemptClaimed && e.SubjectIdentity() == r.Authorization().Identity() {
			claimed = true
		}
	}
	if !claimed {
		m.t.Fatal("external model preceded actual route claim")
	}
	m.calls = append(m.calls, r)
	var packet struct {
		SchemaVersion int `json:"schema_version"`
		Sources       []struct {
			ID    string `json:"source_id"`
			Start int    `json:"start_line"`
		} `json:"sources"`
	}
	artifactsCheck(m.t, json.Unmarshal(r.Request().Payload(), &packet))
	if len(packet.Sources) == 0 {
		m.t.Fatal("actual request lacked evidence")
	}
	id := packet.Sources[0].ID
	if m.foreign {
		id = "foreign-source"
	}
	line := packet.Sources[0].Start
	candidate := map[string]any{"title": "Zero input divides by zero", "claim": "The supplied division does not guard zero input.", "severity_hint": "high", "source_range": map[string]any{"source_id": id, "start_line": line, "end_line": line}, "evidence_ids": []string{id}}
	schemaVersion := 1
	if packet.SchemaVersion == 13 {
		// A plain version 13 generation context requests candidate batch v2;
		// investigation contexts keep candidate batch v1.
		schemaVersion, candidate["category"] = 2, "correctness"
	}
	payload := artifactsJSON(m.t, map[string]any{"schema_version": schemaVersion, "candidates": []any{candidate}})
	part, err := provider.NewResponsePart(provider.ResponsePartStructuredData, "application/json", payload)
	artifactsCheck(m.t, err)
	usage, err := provider.NewRouteTokenUsage(100, 100, 0)
	artifactsCheck(m.t, err)
	m.response, err = provider.NewResponse(provider.CapabilityReviewV1, provider.ResponseFinishStop, []provider.ResponsePart{part}, usage)
	artifactsCheck(m.t, err)
	result, err := gateway.NewSuccessfulRouteDispatchResult(m.response)
	artifactsCheck(m.t, err)
	return result
}
func artifactsRoute(t *testing.T, name string) (gateway.ObservedRouteCandidate, provider.RoutePerformanceObservation, review.InvestigationRouteContextClaim) {
	t.Helper()
	ref, err := provider.NewRouteReference(provider.ProviderZoneLocal, "provider-"+name, "adapter-"+name, "connection-"+name, "model-"+name, "1")
	artifactsCheck(t, err)
	caps, err := provider.NewModelCapabilities(128000, 8192, []provider.ModelFeature{provider.ModelFeatureStructuredOutput})
	artifactsCheck(t, err)
	declaration, err := provider.NewRouteCapabilityDeclaration(ref, caps)
	artifactsCheck(t, err)
	pricing, err := provider.NewRoutePricing(1000000, 1000000)
	artifactsCheck(t, err)
	candidate, err := provider.NewRouteCandidateDeclaration(declaration, provider.ContentLoggingDisabled, pricing, provider.RouteQualityTier3)
	artifactsCheck(t, err)
	manifest := artifactsManifest("fixture route manifest bytes")
	record, err := provider.NewRouteRegistryRecord(1, candidate, provider.RouteRegistryApproved, artifactsHash(manifest))
	artifactsCheck(t, err)
	resolved, err := gateway.ResolveRouteRegistryRecord(context.Background(), record.Identity(), artifactsRegistry{record}, manifest)
	artifactsCheck(t, err)
	operational, err := provider.NewRouteOperationalState(record.Identity(), 1, provider.RouteHealthHealthy, provider.RouteQuotaAvailable)
	artifactsCheck(t, err)
	observed, err := gateway.NewObservedRouteCandidate(resolved, operational)
	artifactsCheck(t, err)
	performance, err := provider.NewKnownRoutePerformanceObservation(record.Identity(), 1, 10, 20)
	artifactsCheck(t, err)
	return observed, performance, review.InvestigationRouteContextClaim{Record: record, Operational: operational, ManifestSizeBytes: uint32(len(manifest))}
}

type artifactsFixture struct {
	context         review.InvestigationGenerationContext
	contextArtifact artifact.Artifact
	head            artifact.Artifact
	snapshot        source.Snapshot
	owner           *gateway.InvestigationRouteOwner
	options         gateway.InvestigationRouteOwnerOptions
	model           *artifactsModel
	packet          review.ContextPacket
	clock           fixedClock
}

func artifactsOwnerID(o gateway.InvestigationRouteOwnerOptions) string {
	features := []string{}
	for _, f := range o.Requirements.RequiredFeatures() {
		features = append(features, f.String())
	}
	zones := []string{}
	for z := provider.ProviderZoneLocal; z <= provider.ProviderZoneSubscriptionOAuth; z++ {
		if o.Constraints.AllowedProviderZones().Allows(z) {
			zones = append(zones, z.String())
		}
	}
	// The eighth element is the per-turn estimate version, 2 since the system channel is counted.
	b, _ := json.Marshal([]any{"open-trestle/investigation-route-owner", 1, o.Scope.Identity(), o.SessionIdentity, o.PolicyIdentity, o.Deadline.UnixMilli(), o.MaxTurns, 2, o.Budget.EstimatedInputTokens(), o.Budget.MaxOutputTokens(), o.Budget.MaxCostMicroUSD(), o.Requirements.MinContextTokens(), o.Requirements.MinOutputTokens(), features, string(o.Constraints.Classification()), zones, o.Constraints.ContentLoggingAllowed(), o.Generation.Identity(), o.Verification.Identity(), o.Catalog.Identity()})
	return artifactsHash(b)
}
func newArtifactsFixture(t *testing.T) artifactsFixture {
	t.Helper()
	ctx := context.Background()
	clock := fixedClock{at: time.UnixMilli(1000)}
	scope, err := audit.NewReviewScope("artifact-tenant", "artifact-repo", "artifact-run")
	artifactsCheck(t, err)
	store, err := artifact.NewMemoryStore(artifact.ProtectionProcessPrivate, 100)
	artifactsCheck(t, err)
	ledger := audit.NewMemoryLedger()
	repository, err := evidence.NewRepositoryIdentity("example.test", []string{"owner"}, "repo")
	artifactsCheck(t, err)
	revision, err := evidence.NewRevisionIdentity(evidence.RevisionKindGitCommit, evidence.RevisionAlgorithmSHA1, strings.Repeat("a", 40))
	artifactsCheck(t, err)
	adapter, err := evidence.NewSourceAdapterIdentity(evidence.SourceAdapterKindGit, "artifact-fixture", "1.0.0", []evidence.SourceAdapterCapability{evidence.SourceCapabilityReadManifest, evidence.SourceCapabilityReadContent})
	artifactsCheck(t, err)
	content := []byte("package p\nfunc Changed(x int) int { return 10 / x }\n")
	file, err := evidence.NewRepositoryFile("a.go", content)
	artifactsCheck(t, err)
	manifest, err := evidence.NewRepositoryManifest([]evidence.RepositoryFile{file})
	artifactsCheck(t, err)
	external := &artifactsSource{id: adapter, result: scm.SourceAdapterResult{Outcome: evidence.AcquisitionOutcomeAcquired, Reason: evidence.AcquisitionReasonNone, Manifest: manifest, Contents: map[string][]byte{"a.go": content}}}
	handler, err := source.NewHandler(store, external, clock)
	artifactsCheck(t, err)
	sourceInput, err := source.NewInput(repository, revision, adapter)
	artifactsCheck(t, err)
	inputArtifact, err := source.NewInputArtifact(scope, sourceInput, artifact.ClassificationConfidential, artifact.ProtectionProcessPrivate, []string{artifactsID("source-intent")}, time.UnixMilli(100), time.UnixMilli(100000))
	artifactsCheck(t, err)
	_, err = store.Put(ctx, inputArtifact, time.UnixMilli(100))
	artifactsCheck(t, err)
	task, err := controlplane.NewTaskDefinition("source", controlplane.TaskAcquireSource, inputArtifact.Identity(), handler.HandlerIdentity(), nil, 1, 0, 30000, true)
	artifactsCheck(t, err)
	plan, err := controlplane.NewReviewRunPlan(scope, artifactsID("source-request"), artifactsID("review-policy"), controlplane.ReviewRunAdvisory, []controlplane.TaskDefinition{task})
	artifactsCheck(t, err)
	coordinator, err := controlplane.NewCoordinator(controlplane.NewMemoryRunJournal())
	artifactsCheck(t, err)
	_, err = coordinator.Open(ctx, plan, time.UnixMilli(100))
	artifactsCheck(t, err)
	_, err = coordinator.Advance(ctx, plan, time.UnixMilli(101))
	artifactsCheck(t, err)
	lease, _, err := coordinator.ClaimTask(ctx, plan, "source", handler.HandlerIdentity(), "fixture-worker", time.UnixMilli(102))
	artifactsCheck(t, err)
	execution, err := controlplane.NewTaskExecutionRequest(plan, task, lease)
	artifactsCheck(t, err)
	completion := handler.Execute(ctx, execution)
	if completion.Status() != controlplane.TaskCompletionSucceeded || external.calls != 1 {
		t.Fatal("source handler did not actually acquire evidence")
	}
	_, err = coordinator.CompleteTask(ctx, plan, lease, completion, clock.Now())
	artifactsCheck(t, err)
	headArtifact, err := store.Get(ctx, scope, completion.OutputIdentity(), clock.Now())
	artifactsCheck(t, err)
	head, err := source.ParseSnapshotArtifact(headArtifact)
	artifactsCheck(t, err)
	fileArtifact, err := store.Get(ctx, scope, head.Files()[0].ArtifactIdentity(), clock.Now())
	artifactsCheck(t, err)
	protectedFile, err := source.ParseFileArtifact(fileArtifact, head, head.Files()[0])
	artifactsCheck(t, err)
	span, err := evidence.NewSourceRange("a.go", 2, 2)
	artifactsCheck(t, err)
	snippet := []byte("func Changed(x int) int { return 10 / x }\n")
	binding, err := evidence.BindSourceSlice(file, protectedFile.Content(), span, snippet)
	artifactsCheck(t, err)
	item, err := evidence.NewEvidenceItem(binding.Identity(), evidence.EvidenceKindSource, binding.SliceDigest(), span)
	artifactsCheck(t, err)
	selected, err := review.NewBoundContextSource(review.ContextStageChangedHunk, memory.TaintRepositoryControlled, item, snippet, binding)
	artifactsCheck(t, err)
	snapshot, err := review.NewAcquiredReviewPipelineSnapshot(scope.ReviewRunID(), manifest, []evidence.SourceRange{span})
	artifactsCheck(t, err)
	memScope, err := memory.NewScope(scope.TenantID(), scope.RepositoryID(), "reviewer", memory.RefVisibilityExact, artifactsID("review-policy"), []string{"."})
	artifactsCheck(t, err)
	query, err := memory.NewLexicalQuery(memScope, "a.go", nil, nil, clock.Now(), 1)
	artifactsCheck(t, err)
	retrieval, err := memory.NewLexicalIndex().Search(ctx, memScope, query)
	artifactsCheck(t, err)
	limits, err := review.NewContextLimits(65536, 0)
	artifactsCheck(t, err)
	packet, err := review.NewContextPacket(scope, memScope, snapshot, review.ContextTaskCandidateGeneration, []review.ContextSource{selected}, retrieval, limits)
	artifactsCheck(t, err)
	policyBytes, err := os.ReadFile("../../internal/review/testdata/investigation-policy-v1.json")
	artifactsCheck(t, err)
	p, err := review.ParseInvestigationPolicy(policyBytes)
	artifactsCheck(t, err)
	g, gp, gc := artifactsRoute(t, "a")
	v, vp, vc := artifactsRoute(t, "b")
	gm := &artifactsModel{t: t, scope: scope, ledger: ledger, adapter: "adapter-a"}
	vm := &artifactsModel{t: t, scope: scope, ledger: ledger, adapter: "adapter-b"}
	catalog, err := gateway.NewRouteDispatcherCatalog([]gateway.RouteDispatcher{gm, vm})
	artifactsCheck(t, err)
	requirements, err := provider.NewModelRequirements(1, 4096, []provider.ModelFeature{provider.ModelFeatureStructuredOutput})
	artifactsCheck(t, err)
	zones, err := policy.NewAllowedProviderZones(provider.ProviderZoneLocal)
	artifactsCheck(t, err)
	constraints, err := policy.NewProviderDataConstraints(policy.DataClassificationConfidential, zones, false)
	artifactsCheck(t, err)
	budget, err := provider.NewModelCostBudget(1, 4096, 100000)
	artifactsCheck(t, err)
	pin, err := gateway.NewPinnedRouteRankingPolicy(g.ResolvedRecord().RouteRegistryRecord().RouteCandidateDeclaration().RouteCapabilityDeclaration().RouteReference(), nil)
	artifactsCheck(t, err)
	ranking, err := gateway.NewRouteRankingPolicy(nil)
	artifactsCheck(t, err)
	independence, err := gateway.NewRouteIndependencePolicy(gateway.RouteIndependenceDistinctProvider)
	artifactsCheck(t, err)
	contextBinding, err := review.NewInvestigationContextBinding(review.InvestigationContextBindingOptions{Scope: scope, HostSessionIdentity: artifactsID("host-session"), Policy: p, HeadSnapshotArtifactIdentity: headArtifact.Identity(), HeadSnapshotIdentity: head.Identity(), HeadManifestIdentity: head.ManifestIdentity(), HeadRevisionIdentity: head.RevisionIdentity(), InitialContext: packet, InitialSnapshot: snapshot, Deadline: time.UnixMilli(6000), Routing: review.InvestigationContextRouting{RegistryRevision: 1, PerformanceRevision: 1, Generation: gc, Verification: []review.InvestigationRouteContextClaim{vc}, Performance: []provider.RoutePerformanceObservation{gp, vp}, Requirements: requirements, Constraints: constraints, Budget: budget, VerificationRanking: ranking, Independence: independence, CatalogIdentity: catalog.Identity()}})
	artifactsCheck(t, err)
	contextValue, err := review.NewInvestigationGenerationContext(contextBinding, packet, snapshot, review.InvestigationContextState{Turn: 1, ScannedBytes: uint64(len(content))})
	artifactsCheck(t, err)
	request, err := contextValue.ProviderRequest()
	artifactsCheck(t, err)
	contextArtifact, err := artifact.New(scope, artifact.KindContextPacket, "application/json", headArtifact.Classification(), artifact.OriginHost, headArtifact.Protection(), []string{headArtifact.Identity(), contextBinding.Identity(), p.Identity()}, request.Payload(), clock.Now(), headArtifact.ExpiresAt())
	artifactsCheck(t, err)
	_, err = store.Put(ctx, contextArtifact, clock.Now())
	artifactsCheck(t, err)
	generationPlan, err := gateway.NewInvestigationRoutePlan(1, []gateway.ObservedRouteCandidate{g}, pin, 1, []provider.RoutePerformanceObservation{gp})
	artifactsCheck(t, err)
	verificationPlan, err := gateway.NewInvestigationRoutePlan(1, []gateway.ObservedRouteCandidate{v}, ranking, 1, []provider.RoutePerformanceObservation{vp})
	artifactsCheck(t, err)
	options := gateway.InvestigationRouteOwnerOptions{Scope: scope, SessionIdentity: contextBinding.Identity(), PolicyIdentity: p.Identity(), Deadline: time.UnixMilli(6000), MaxTurns: 5, Budget: budget, Requirements: requirements, Constraints: constraints, Generation: generationPlan, Verification: verificationPlan, Catalog: catalog, Ledger: ledger, Clock: clock, SystemChannelBytes: review.ModelRequestSystemChannelBytes}
	owner, err := gateway.NewInvestigationRouteOwner(options)
	artifactsCheck(t, err)
	return artifactsFixture{contextValue, contextArtifact, headArtifact, head, owner, options, gm, packet, clock}
}
func (f artifactsFixture) predicted(t *testing.T, request provider.Request) gateway.RouteAttemptAuthorization {
	t.Helper()
	budget, err := gateway.InvestigationTurnCostBudget(f.options.Budget, request, review.ModelRequestSystemChannelBytes(request), 0, f.options.Budget.MaxCostMicroUSD())
	artifactsCheck(t, err)
	input, err := gateway.NewReviewRoutingInput(f.options.Scope, request, f.options.Requirements, f.options.Constraints)
	artifactsCheck(t, err)
	route, performance, _ := artifactsRoute(t, "a")
	eligible, err := gateway.FilterEligibleRoutes(input, budget, 1, []gateway.ObservedRouteCandidate{route}, nil)
	artifactsCheck(t, err)
	pin, err := gateway.NewPinnedRouteRankingPolicy(route.ResolvedRecord().RouteRegistryRecord().RouteCandidateDeclaration().RouteCapabilityDeclaration().RouteReference(), nil)
	artifactsCheck(t, err)
	ranking, err := gateway.RankEligibleRoutes(eligible, pin, 1, []provider.RoutePerformanceObservation{performance})
	artifactsCheck(t, err)
	selection, err := gateway.NewRouteSelectionReceipt(eligible, ranking)
	artifactsCheck(t, err)
	authorization, err := gateway.NewInitialRouteAttemptAuthorization(request, selection, ranking)
	artifactsCheck(t, err)
	return authorization
}
func TestInvestigationArtifactsKeepExistingV1AndV3CodecControlsExact(t *testing.T) {
	f := newArtifactsFixture(t)
	request, err := f.packet.ProviderRequest()
	artifactsCheck(t, err)
	before := append([]byte(nil), request.Payload()...)
	contextArtifact, err := artifact.New(f.options.Scope, artifact.KindContextPacket, "application/json", artifact.ClassificationConfidential, artifact.OriginHost, artifact.ProtectionProcessPrivate, []string{f.head.Identity()}, request.Payload(), f.clock.Now(), f.head.ExpiresAt())
	artifactsCheck(t, err)
	turn, err := f.owner.Dispatch(context.Background(), gateway.InvestigationGenerationTurn, request)
	artifactsCheck(t, err)
	input, err := NewGenerationInput(contextArtifact, f.packet, f.context.Snapshot(), turn.Authorization())
	artifactsCheck(t, err)
	inputBytes, err := EncodeGenerationInput(input)
	artifactsCheck(t, err)
	parsedInput, err := ParseGenerationInput(inputBytes)
	artifactsCheck(t, err)
	again, err := EncodeGenerationInput(parsedInput)
	artifactsCheck(t, err)
	if !bytes.Equal(inputBytes, again) {
		t.Fatal("existing v1 input codec changed")
	}
	inputArtifact, err := NewGenerationInputArtifact(input, contextArtifact, []string{f.head.Identity()}, f.clock.Now())
	artifactsCheck(t, err)
	candidates, err := review.ParseContextCandidateBatch(turn.Dispatch().Response(), request.Payload(), f.context.Snapshot(), f.packet.EvidenceItems())
	artifactsCheck(t, err)
	output, err := gateway.NewSuccessfulRouteOutputReceipt(gateway.RouteOutputCandidateBatch, f.packet.Identity(), candidates.Identity(), request, turn.Authorization(), turn.Outcome())
	artifactsCheck(t, err)
	execution, err := gateway.NewRouteExecutionRecord(turn.Authorization(), turn.Outcome(), turn.Reconciliation(), output)
	artifactsCheck(t, err)
	result, err := newGenerationResult(inputArtifact.Identity(), contextArtifact.Identity(), f.packet.Identity(), candidates, execution)
	artifactsCheck(t, err)
	resultBytes, err := encodeGenerationResult(result)
	artifactsCheck(t, err)
	provenance := []string{inputArtifact.Identity(), contextArtifact.Identity(), candidates.Identity(), execution.Identity(), turn.Authorization().Identity(), turn.Outcome().Identity(), turn.Reconciliation().Identity(), output.Identity()}
	slices.Sort(provenance)
	resultArtifact, err := artifact.New(f.options.Scope, artifact.KindCandidateBatch, "application/json", artifact.ClassificationConfidential, artifact.OriginModel, artifact.ProtectionProcessPrivate, provenance, resultBytes, f.clock.Now(), contextArtifact.ExpiresAt())
	artifactsCheck(t, err)
	parsedResult, err := ParseGenerationResultArtifact(resultArtifact, inputArtifact, contextArtifact)
	artifactsCheck(t, err)
	again, err = encodeGenerationResult(parsedResult)
	artifactsCheck(t, err)
	if !bytes.Equal(resultBytes, again) {
		t.Fatal("existing v1 result codec changed")
	}
	after, err := f.packet.ProviderRequest()
	artifactsCheck(t, err)
	if !bytes.Equal(before, after.Payload()) || request.Identity() != after.Identity() {
		t.Fatal("existing current v3 request changed")
	}
	artifactsCheck(t, review.ValidateCandidateModelRequest(after, f.options.Scope.Identity()))
}

// The final generation admits only candidates that cite the context's own
// evidence: an owned response that cites an unknown source in the same
// snapshot is refused.
func TestInvestigationCandidatesRefuseForeignEvidenceInSameSnapshot(t *testing.T) {
	for _, foreign := range []bool{false, true} {
		f := newArtifactsFixture(t)
		f.model.foreign = foreign
		request, err := f.context.ProviderRequest()
		artifactsCheck(t, err)
		turn, err := f.owner.Dispatch(context.Background(), gateway.InvestigationGenerationTurn, request)
		artifactsCheck(t, err)
		if turn.Validate() != nil || len(f.model.calls) != 1 {
			t.Fatal("actual external response/owned turn control failed")
		}
		if _, err := review.ParseInvestigationCandidateBatch(turn.Dispatch().Response(), f.context); foreign != (err != nil) {
			t.Fatalf("foreign evidence %t: candidates refused = %v", foreign, err)
		}
	}
}
