package context

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/georgejieh/da-yu/artifact"
	"github.com/georgejieh/da-yu/audit"
	"github.com/georgejieh/da-yu/controlplane"
	modelhandler "github.com/georgejieh/da-yu/handlers/model"
	"github.com/georgejieh/da-yu/internal/analysiscodec"
	"github.com/georgejieh/da-yu/internal/changecodec"
	"github.com/georgejieh/da-yu/internal/evidence"
	"github.com/georgejieh/da-yu/internal/gateway"
	"github.com/georgejieh/da-yu/internal/learning"
	memorycore "github.com/georgejieh/da-yu/internal/memory"
	"github.com/georgejieh/da-yu/internal/memorycodec"
	"github.com/georgejieh/da-yu/internal/provider"
	"github.com/georgejieh/da-yu/internal/review"
	"github.com/georgejieh/da-yu/internal/secretscan"
	"github.com/georgejieh/da-yu/internal/sourceoutput"
)

const (
	maximumContextRepositoryBytes   = 256 << 20
	maximumContextCandidates        = 128
	maximumContextSourceBytes       = 256 << 10
	maximumContextPacketSourceBytes = 128 << 10
)

var ErrInvalidHandler = errors.New("invalid context assembly handler")

type GenerationAuthorizer interface {
	Identity() string
	Authorize(context.Context, audit.ReviewScope, provider.Request, string, time.Time) (gateway.RouteAttemptAuthorization, error)
}

// ContextAbstentionPreparer records the exact artifact before any durable Put.
type ContextAbstentionPreparer interface {
	PrepareContextAbstention(context.Context, controlplane.ReviewRunPlan, controlplane.TaskLease, []byte, controlplane.RunFailure, time.Time) (controlplane.PreparedContextAbstention, error)
}

type Handler struct {
	identity   string
	store      artifact.Store
	clock      artifact.Clock
	authorizer GenerationAuthorizer
	sanitizer  review.GenerationRequestSanitizer
	pipeline   *modelhandler.InvestigationPipeline
	packetOnly bool
	preparer   ContextAbstentionPreparer
	specialist review.ContextSpecialist
	intent     ChangeIntentSource
	// index and budget are bound by WithRepositoryContext; without them a
	// packet records the index as unavailable and keeps the default budget.
	index  IndexContextSource
	budget review.ContextBudget
	// checkRuns are bound by WithCheckRuns.
	checkRuns review.CheckRuns
	// focus is bound by WithFindingFocus; nil assembles the whole change.
	focus *findingFocus
	// policy is bound by WithPolicyTree; nil reads instruction files and
	// intent documents from the base snapshot.
	policy PolicyTreeSource
	// filters are bound by WithPathFilters.
	filters []string
	// pathInstructions are bound by WithPathInstructions.
	pathInstructions []review.PathInstruction
	// learnings are bound by WithLearnings.
	learnings []learning.Learning
}

func NewHandler(store artifact.Store, clock artifact.Clock, authorizer GenerationAuthorizer, sanitizer review.GenerationRequestSanitizer) (*Handler, error) {
	if nilInterface(store) || nilInterface(clock) || nilInterface(authorizer) || !validDigest(authorizer.Identity()) || nilInterface(sanitizer) || !validDigest(sanitizer.Identity()) {
		return nil, ErrInvalidHandler
	}
	h := &Handler{store: store, clock: clock, authorizer: authorizer, sanitizer: sanitizer}
	h.identity = h.deriveIdentity()
	return h, nil
}

// WithChangeIntent returns a copy of a route-granting handler that also reads
// the change's author-stated intent from source and carries it in the
// packet's stated_intent object, fitted to the source byte budget the selected
// sources leave. The source's identity is bound into the handler identity.
func (h *Handler) WithChangeIntent(source ChangeIntentSource) (*Handler, error) {
	if h == nil || h.Validate() != nil || h.packetOnly || h.pipeline != nil || h.intent != nil || nilInterface(source) || !validDigest(source.Identity()) {
		return nil, ErrInvalidHandler
	}
	value := *h
	value.intent = source
	value.identity = value.deriveIdentity()
	return &value, nil
}

// WithRepositoryContext returns a copy of a route-granting handler that fits
// every packet to the token budget, which the caller derives from the routes'
// context windows (see review.RouteContextBudget), and asks source, when not
// nil, for index context. The source identity and the budget are bound into
// the handler identity.
func (h *Handler) WithRepositoryContext(source IndexContextSource, budget review.ContextBudget) (*Handler, error) {
	if h == nil || h.Validate() != nil || h.packetOnly || h.pipeline != nil || h.index != nil || h.budget != (review.ContextBudget{}) || !nilInterface(source) && !validDigest(source.Identity()) {
		return nil, ErrInvalidHandler
	}
	if _, err := budget.Limits(0); err != nil {
		return nil, ErrInvalidHandler
	}
	value := *h
	value.index, value.budget = source, budget
	value.identity = value.deriveIdentity()
	return &value, nil
}

// WithCheckRuns returns a copy of a route-granting handler that also carries
// the outcomes of the repository's own checks in the packet's check_runs
// object. The outcomes are bound into the handler identity, and a change
// whose base or head commit differs from the commits they name fails the
// context task instead of carrying them.
func (h *Handler) WithCheckRuns(runs review.CheckRuns) (*Handler, error) {
	if h == nil || h.Validate() != nil || h.packetOnly || h.pipeline != nil || !h.checkRuns.IsZero() || runs.IsZero() {
		return nil, ErrInvalidHandler
	}
	value := *h
	value.checkRuns = runs
	value.identity = value.deriveIdentity()
	return &value, nil
}

func (h *Handler) deriveIdentity() string {
	intent, index := "", ""
	if !nilInterface(h.intent) {
		intent = h.intent.Identity()
	}
	if !nilInterface(h.index) {
		index = h.index.Identity()
	}
	identity := deriveHandlerIdentity(h.authorizer.Identity(), h.sanitizer.Identity(), h.specialist, intent, index, h.budget, h.checkRuns.Identity())
	if !nilInterface(h.policy) {
		identity = bindPolicyTree(identity, h.policy.Identity())
	}
	if h.filters != nil {
		identity = bindPathFilters(identity, h.filters)
	}
	if h.pathInstructions != nil {
		identity = bindPathInstructions(identity, h.pathInstructions)
	}
	if h.learnings != nil {
		identity = bindLearnings(identity, h.learnings)
	}
	if h.focus != nil {
		return h.focus.bindIdentity(identity)
	}
	return identity
}

// contextBudget is the bound budget, or the default.
func (h *Handler) contextBudget() review.ContextBudget {
	if h.budget == (review.ContextBudget{}) {
		return review.DefaultContextBudget()
	}
	return h.budget
}

// NewSpecialistHandler is NewHandler for one packaged specialist profile. Its
// candidate-generation packet carries the optional specialist block of context
// schema version 7, and its handler identity binds the profile and catalog identities.
func NewSpecialistHandler(store artifact.Store, clock artifact.Clock, authorizer GenerationAuthorizer, sanitizer review.GenerationRequestSanitizer, specialist review.ContextSpecialist) (*Handler, error) {
	if specialist.IsZero() || specialist.Validate() != nil {
		return nil, ErrInvalidHandler
	}
	h, err := NewHandler(store, clock, authorizer, sanitizer)
	if err != nil {
		return nil, err
	}
	h.specialist = specialist
	h.identity = h.deriveIdentity()
	return h, nil
}

// NewPacketOnlyHandler persists source-bound context without granting route authority.
func NewPacketOnlyHandler(store artifact.Store, clock artifact.Clock) (*Handler, error) {
	if nilInterface(store) || nilInterface(clock) {
		return nil, ErrInvalidHandler
	}
	return &Handler{identity: packetOnlyHandlerIdentity(), store: store, clock: clock, packetOnly: true}, nil
}

func packetOnlyHandlerIdentity() string {
	digest := sha256.Sum256([]byte("da-yu/context-packet-only-handler-v2"))
	return hex.EncodeToString(digest[:])
}

// NewJournaledPacketOnlyHandler first records a recoverable intent for abstentions.
func NewJournaledPacketOnlyHandler(store artifact.Store, clock artifact.Clock, preparer ContextAbstentionPreparer) (*Handler, error) {
	if nilInterface(store) || nilInterface(clock) || nilInterface(preparer) {
		return nil, ErrInvalidHandler
	}
	return &Handler{identity: journaledPacketOnlyHandlerIdentity(), store: store, clock: clock, packetOnly: true, preparer: preparer}, nil
}

func journaledPacketOnlyHandlerIdentity() string {
	digest := sha256.Sum256([]byte("da-yu/context-packet-only-handler-v3-journaled-abstention"))
	return hex.EncodeToString(digest[:])
}

func NewInvestigationHandler(store artifact.Store, clock artifact.Clock, pipeline *modelhandler.InvestigationPipeline) (*Handler, error) {
	if nilInterface(store) || nilInterface(clock) || pipeline == nil || pipeline.Validate() != nil {
		return nil, ErrInvalidHandler
	}
	identity, err := pipeline.HandlerIdentity(controlplane.TaskAssembleContext)
	if err != nil || !validDigest(identity) {
		return nil, ErrInvalidHandler
	}
	return &Handler{identity: identity, store: store, clock: clock, pipeline: pipeline}, nil
}
func (h *Handler) HandlerIdentity() string {
	if h == nil {
		return ""
	}
	if h.pipeline != nil {
		identity, err := h.pipeline.HandlerIdentity(controlplane.TaskAssembleContext)
		if err != nil {
			return ""
		}
		return identity
	}
	return h.identity
}
func (h *Handler) Kind() controlplane.TaskKind {
	if h == nil {
		return 0
	}
	return controlplane.TaskAssembleContext
}
func (h *Handler) Validate() error {
	if h == nil || nilInterface(h.store) || nilInterface(h.clock) {
		return ErrInvalidHandler
	}
	if h.packetOnly {
		legacy := h.identity == packetOnlyHandlerIdentity() && nilInterface(h.preparer)
		journaled := h.identity == journaledPacketOnlyHandlerIdentity() && !nilInterface(h.preparer)
		if (!legacy && !journaled) || !nilInterface(h.authorizer) || !nilInterface(h.sanitizer) || h.pipeline != nil || !h.specialist.IsZero() || !nilInterface(h.intent) || !nilInterface(h.index) || !h.checkRuns.IsZero() || h.focus != nil || !nilInterface(h.policy) || h.filters != nil {
			return ErrInvalidHandler
		}
		return nil
	}
	if h.pipeline != nil {
		identity, err := h.pipeline.HandlerIdentity(controlplane.TaskAssembleContext)
		if h.pipeline.Validate() != nil || err != nil || !validDigest(identity) || h.identity != identity || !nilInterface(h.authorizer) || !nilInterface(h.sanitizer) || !h.specialist.IsZero() || !nilInterface(h.intent) || !nilInterface(h.index) || !h.checkRuns.IsZero() || h.focus != nil || !nilInterface(h.policy) || h.filters != nil {
			return ErrInvalidHandler
		}
		return nil
	}
	if nilInterface(h.authorizer) || !validDigest(h.authorizer.Identity()) {
		return ErrInvalidHandler
	}
	if !nilInterface(h.intent) && !validDigest(h.intent.Identity()) || !nilInterface(h.index) && !validDigest(h.index.Identity()) || !nilInterface(h.policy) && !validDigest(h.policy.Identity()) {
		return ErrInvalidHandler
	}
	if nilInterface(h.sanitizer) || !validDigest(h.sanitizer.Identity()) || h.identity != h.deriveIdentity() {
		return ErrInvalidHandler
	}
	if !h.specialist.IsZero() && h.specialist.Validate() != nil {
		return ErrInvalidHandler
	}
	return nil
}

// contextAssemblyHandlerVersion versions the route-granting context handler.
// It assembles version 17 generation contexts: the text fallback for non-Go
// changed text, repository instruction and agent rule files and project
// intent documents from the base snapshot or a bound policy tree (used only
// when the head is byte-identical) as repository_context sources,
// deterministic pattern hygiene, the stated intent with any linked issues
// when a change intent source is bound, index context and codebase facts from a bound
// IndexContextSource fitted to a token budget with a context manifest, check
// run outcomes when they are bound, path_filter omissions when path filters
// are bound, path_instructions when path instructions are bound, and
// learnings when learnings are bound. A plan that recorded another identity
// is not executed by this handler, so a run that straddles an upgrade fails
// closed instead of rebuilding different packet bytes.
const contextAssemblyHandlerVersion = 17

// deriveHandlerIdentity omits the specialist, intent-source, index-source,
// budget and check-runs fields when none is bound.
func deriveHandlerIdentity(authorizer, sanitizer string, specialist review.ContextSpecialist, intent, index string, budget review.ContextBudget, checkRuns string) string {
	type budgetWire struct {
		Basis         string `json:"basis"`
		RouteTokens   uint32 `json:"route_context_tokens"`
		OutputTokens  uint32 `json:"output_tokens"`
		CeilingTokens uint32 `json:"ceiling_tokens"`
		RatioTokens   uint64 `json:"ratio_tokens"`
		RatioBytes    uint64 `json:"ratio_bytes"`
	}
	var bound *budgetWire
	if budget != (review.ContextBudget{}) {
		tokens, bytes := budget.Ratio.Parts()
		bound = &budgetWire{budget.Basis, budget.RouteContextTokens, budget.OutputTokens, budget.CeilingTokens, tokens, bytes}
	}
	encoded, _ := json.Marshal(struct {
		Contract          string      `json:"contract"`
		Version           int         `json:"version"`
		Authorizer        string      `json:"authorizer"`
		Sanitizer         string      `json:"sanitizer,omitempty"`
		SpecialistProfile string      `json:"specialist_profile_identity,omitempty"`
		SpecialistCatalog string      `json:"specialist_catalog_identity,omitempty"`
		ChangeIntent      string      `json:"change_intent_source_identity,omitempty"`
		IndexContext      string      `json:"index_context_source_identity,omitempty"`
		Budget            *budgetWire `json:"context_budget,omitempty"`
		CheckRuns         string      `json:"check_runs_identity,omitempty"`
	}{"da-yu/context-assembly-handler", contextAssemblyHandlerVersion, authorizer, sanitizer, specialist.ProfileIdentity(), specialist.CatalogIdentity(), intent, index, bound, checkRuns})
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

func (h *Handler) Execute(ctx context.Context, request controlplane.TaskExecutionRequest) controlplane.TaskCompletion {
	if nilInterface(ctx) || h.Validate() != nil || request.Validate() != nil || request.Task().Kind() != controlplane.TaskAssembleContext || request.Task().HandlerIdentity() != h.identity || request.Task().MaxAttempts() != 1 || !equalStrings(request.Task().Dependencies(), []string{"analysis", "memory"}) {
		return failure(controlplane.RunFailureInvalidInput)
	}
	if ctx.Err() != nil {
		return failure(controlplane.RunFailureCanceled)
	}
	// A journaled packet-only worker cannot persist a packet or abstention
	// outside the daemon owner's scope-intent effect. Until it carries the
	// owner-bound settlement protocol, fail before source assembly or Put.
	if h.packetOnly && h.preparer != nil {
		return failure(controlplane.RunFailurePolicy)
	}
	at := h.clock.Now().UTC()
	if at.UnixMilli() <= 0 || at.After(request.Lease().ExpiresAt()) {
		return failure(controlplane.RunFailureCanceled)
	}
	assembly, providerRequest, abstention, assemblyFailure := h.assemble(ctx, request, at)
	if assemblyFailure != 0 {
		if abstention == nil || !h.packetOnly {
			return failure(assemblyFailure)
		}
		completion, err := controlplane.NewContextTaskFailureWithOutput(assemblyFailure, request.Plan(), request.Task(), abstention.Identity())
		if err != nil || validateContextAbstentionArtifact(*abstention, request) != nil {
			return failure(controlplane.RunFailureInternal)
		}
		if h.preparer != nil {
			encoded, err := artifact.Encode(*abstention)
			if err != nil {
				return failure(controlplane.RunFailureResourceLimit)
			}
			prepared, err := h.preparer.PrepareContextAbstention(ctx, request.Plan(), request.Lease(), encoded, assemblyFailure, at)
			if err != nil || prepared.ArtifactIdentity() != abstention.Identity() {
				return failure(controlplane.RunFailureInternal)
			}
		}
		if _, err := h.store.Put(ctx, *abstention, at); err != nil {
			return failure(writeFailure(ctx, err))
		}
		stored, err := h.store.Get(ctx, request.Plan().Scope(), abstention.Identity(), at)
		if err != nil {
			return failure(readFailure(ctx, err))
		}
		if validateContextAbstentionArtifact(stored, request) != nil || stored.Identity() != completion.OutputIdentity() {
			return failure(controlplane.RunFailureInvalidInput)
		}
		return completion
	}
	if h.packetOnly {
		contextArtifact := assembly.InitialContextArtifact
		if _, err := h.store.Put(ctx, contextArtifact, at); err != nil {
			return failure(writeFailure(ctx, err))
		}
		completion, err := controlplane.NewTaskSuccess(contextArtifact.Identity())
		if err != nil {
			return failure(controlplane.RunFailureInternal)
		}
		return completion
	}
	if h.pipeline != nil {
		intent, err := h.pipeline.PrepareContext(ctx, request, assembly)
		if err != nil {
			if h.pipeline.BudgetEnded() {
				return failure(controlplane.RunFailureCanceled)
			}
			return failure(writeFailure(ctx, err))
		}
		completion, err := controlplane.NewTaskSuccess(intent.Identity())
		if err != nil {
			return failure(controlplane.RunFailureInternal)
		}
		return completion
	}
	packet, snapshot := assembly.Packet, assembly.Snapshot
	contextArtifact := assembly.InitialContextArtifact
	analysisArtifact, memoryArtifact := assembly.AnalysisArtifact, assembly.MemoryArtifact
	dispatchRequest := providerRequest
	var err error
	var sanitizedRequestArtifact, receiptArtifact artifact.Artifact
	sanitized, receipt, sanitizeErr := h.sanitizer.SanitizeGeneration(ctx, providerRequest, request.Plan().Scope().Identity())
	if sanitizeErr != nil {
		if ctx.Err() != nil {
			return failure(controlplane.RunFailureCanceled)
		}
		switch review.SanitizedEgressFailure(sanitizeErr) {
		case secretscan.FailureResourceLimit:
			return failure(controlplane.RunFailureResourceLimit)
		case secretscan.FailureCanceled:
			return failure(controlplane.RunFailureCanceled)
		case secretscan.FailureInvalidInput:
			return failure(controlplane.RunFailureInvalidInput)
		default:
			return failure(controlplane.RunFailurePolicy)
		}
	}
	dispatchRequest, err = sanitized.ProviderRequest()
	if err != nil {
		return failure(controlplane.RunFailurePolicy)
	}
	sanitizedRequestArtifact, receiptArtifact, err = review.NewSanitizedEgressArtifacts(contextArtifact, sanitized, receipt, h.sanitizer.ExpectedBinaryDigests(), at)
	if err != nil {
		return failure(controlplane.RunFailureInvalidInput)
	}
	authorization, err := h.authorizer.Authorize(ctx, request.Plan().Scope(), dispatchRequest, request.Plan().PolicyIdentity(), at)
	if err != nil {
		if ctx.Err() != nil {
			return failure(controlplane.RunFailureCanceled)
		}
		return failure(controlplane.RunFailurePolicy)
	}
	if authorization.Validate() != nil || authorization.RequestIdentity() != dispatchRequest.Identity() || authorization.ReviewScopeIdentity() != request.Plan().Scope().Identity() {
		return failure(controlplane.RunFailurePolicy)
	}
	input, err := modelhandler.NewSanitizedGenerationInput(contextArtifact, packet, snapshot, sanitizedRequestArtifact, receiptArtifact, h.sanitizer.ExpectedBinaryDigests(), authorization)
	if err != nil {
		return failure(controlplane.RunFailureInternal)
	}
	inputArtifact, err := modelhandler.NewGenerationInputArtifact(input, contextArtifact, []string{analysisArtifact.Identity(), memoryArtifact.Identity(), request.Plan().PolicyIdentity(), h.authorizer.Identity()}, at)
	if err != nil {
		return failure(controlplane.RunFailureResourceLimit)
	}
	if _, err := h.store.Put(ctx, contextArtifact, at); err != nil {
		return failure(writeFailure(ctx, err))
	}
	if _, err := h.store.Put(ctx, sanitizedRequestArtifact, at); err != nil {
		return failure(writeFailure(ctx, err))
	}
	if _, err := h.store.Put(ctx, receiptArtifact, at); err != nil {
		return failure(writeFailure(ctx, err))
	}
	if _, err := h.store.Put(ctx, inputArtifact, at); err != nil {
		return failure(writeFailure(ctx, err))
	}
	completion, err := controlplane.NewTaskSuccess(inputArtifact.Identity())
	if err != nil {
		return failure(controlplane.RunFailureInternal)
	}
	return completion
}

// InspectAbstention reuses the context assembler without persisting its output.
// The daemon owner must reassemble and verify under its scope intent before Put.
func (h *Handler) InspectAbstention(ctx context.Context, request controlplane.TaskExecutionRequest, at time.Time) (artifact.Artifact, controlplane.RunFailure, error) {
	if h == nil || h.Validate() != nil || ctx == nil || ctx.Err() != nil || request.Validate() != nil || request.Task().Kind() != controlplane.TaskAssembleContext || request.Task().HandlerIdentity() != PacketAuthorityHandlerIdentity() {
		return artifact.Artifact{}, 0, ErrPacketAuthority
	}
	_, _, value, failureCode := h.assembleAt(ctx, request, at, at)
	if failureCode == 0 {
		return artifact.Artifact{}, 0, nil
	}
	if value == nil || validateContextAbstentionArtifact(*value, request) != nil || (failureCode != controlplane.RunFailurePolicy && failureCode != controlplane.RunFailureResourceLimit) {
		return artifact.Artifact{}, 0, ErrPacketAuthority
	}
	return *value, failureCode, nil
}

func (h *Handler) assemble(ctx context.Context, request controlplane.TaskExecutionRequest, at time.Time) (modelhandler.InvestigationAssembly, provider.Request, *artifact.Artifact, controlplane.RunFailure) {
	assembly, providerRequest, abstention, failureCode := h.assembleAt(ctx, request, at, at)
	return assembly.InvestigationAssembly, providerRequest, abstention, failureCode
}

type contextAssembly struct {
	modelhandler.InvestigationAssembly
	base, head sourceoutput.Snapshot
	// sourceBytes counts what the packet's sources, path instructions,
	// learnings, stated intent and codebase facts take of the source byte
	// limit.
	sourceBytes uint32
}

// maximumBudgetFits bounds how often a packet is assembled again to fit the
// token budget.
const maximumBudgetFits = 3

// assembleAt assembles the packet within the bound token budget. A packet
// whose generation request is estimated over the budget's ceiling is
// assembled again with a source byte limit lowered by the excess: index
// context, then the codebase facts, then the stated intent, then the
// learnings, then the path instructions give way before the selection leaves
// a changed source out with reason packet_budget. A
// packet whose excess is not less than its source text, or that is still
// over after maximumBudgetFits, is returned as it is, and the route ceiling
// check refuses it with the counts. An investigation keeps its
// fixed bounds.
func (h *Handler) assembleAt(ctx context.Context, request controlplane.TaskExecutionRequest, readAt, createdAt time.Time) (contextAssembly, provider.Request, *artifact.Artifact, controlplane.RunFailure) {
	budget := h.contextBudget()
	limit := budget.MaxSourceBytes()
	var plans contextPlanCache
	for fit := 1; ; fit++ {
		assembly, providerRequest, abstention, failureCode := h.assembleWithin(ctx, request, readAt, createdAt, limit, &plans)
		if failureCode != 0 || h.pipeline != nil || fit == maximumBudgetFits {
			return assembly, providerRequest, abstention, failureCode
		}
		excess := budget.ExcessSourceBytes(providerRequest)
		if excess == 0 || excess >= uint64(assembly.sourceBytes) {
			return assembly, providerRequest, abstention, failureCode
		}
		limit = assembly.sourceBytes - uint32(excess)
	}
}

// contextPlanCache keeps the index context plan of a packet's first assembly
// for the assemblies that fit it to the budget, since the plan does not
// depend on the source byte limit.
type contextPlanCache struct {
	planned bool
	plan    review.ContextPlan
	failure controlplane.RunFailure
	expires time.Time
}

func (h *Handler) assembleWithin(ctx context.Context, request controlplane.TaskExecutionRequest, readAt, createdAt time.Time, maxSourceBytes uint32, plans *contextPlanCache) (contextAssembly, provider.Request, *artifact.Artifact, controlplane.RunFailure) {
	analysisDependency, ok := request.DependencyOutput("analysis")
	if !ok || !analysisDependency.Available() {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
	}
	memoryDependency, ok := request.DependencyOutput("memory")
	if !ok || !memoryDependency.Available() {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
	}
	analysisArtifact, err := h.store.Get(ctx, request.Plan().Scope(), analysisDependency.OutputIdentity(), readAt)
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, readFailure(ctx, err)
	}
	memoryArtifact, err := h.store.Get(ctx, request.Plan().Scope(), memoryDependency.OutputIdentity(), readAt)
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, readFailure(ctx, err)
	}
	changeID, err := analysisChangeArtifactIdentity(analysisArtifact)
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
	}
	changeArtifact, err := h.store.Get(ctx, request.Plan().Scope(), changeID, readAt)
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, readFailure(ctx, err)
	}
	baseID, headID, err := changecodec.ResultArtifactReferences(changeArtifact)
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
	}
	baseArtifact, err := h.store.Get(ctx, request.Plan().Scope(), baseID, readAt)
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, readFailure(ctx, err)
	}
	headArtifact, err := h.store.Get(ctx, request.Plan().Scope(), headID, readAt)
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, readFailure(ctx, err)
	}
	base, err := sourceoutput.ParseSnapshotArtifact(baseArtifact)
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
	}
	head, err := sourceoutput.ParseSnapshotArtifact(headArtifact)
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
	}
	change, err := changecodec.ParseResultArtifactWithSnapshots(changeArtifact, base, head)
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
	}
	analysis, err := analysiscodec.ParseResultArtifactWithChange(analysisArtifact, changeArtifact, change)
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
	}
	memoryResult, err := memorycodec.ParseResultArtifactWithChange(memoryArtifact, changeArtifact, change)
	if err != nil || memoryResult.ChangeArtifactIdentity() != analysis.ChangeArtifactIdentity() || memoryResult.PolicyIdentity() != request.Plan().PolicyIdentity() {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
	}
	if head.Identity() != analysis.HeadSnapshotIdentity() || head.ManifestIdentity() != analysis.HeadManifestIdentity() {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
	}
	memoryScope, err := memoryResult.MemoryScope()
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
	}
	queries, items, removedLines := memoryResult.Queries(), analysis.Items(), analysis.RemovedLines()
	// seeds are the changed files a focused packet, or a review whose path
	// filters leave out a changed file, is planned for.
	var seeds []string
	filteredOut := false
	// A focused packet narrows the items, but the agent rule files and path
	// instructions that apply are chosen from the whole review's.
	reviewItems, reviewRemoved := items, removedLines
	if h.focus != nil {
		items, removedLines = h.focus.items(items, removedLines)
		seeds = h.focus.seeds(items, removedLines)
	} else {
		seeds, filteredOut = h.reviewedSeeds(items, removedLines)
	}
	if len(queries) == 0 && !h.packetOnly {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailurePolicy
	}
	retrievals := make([]memorycore.LexicalRetrieval, len(queries))
	for index, query := range queries {
		retrievals[index], err = query.Retrieval(memoryScope, memoryResult.AsOf())
		if err != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
	}
	if h.focus != nil {
		if retrievals, err = h.focus.retrievals(retrievals, seeds, memoryScope, memoryResult.AsOf()); err != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
	}
	memoryItems := 0
	for _, retrieval := range retrievals {
		memoryItems += len(retrieval.Items())
	}
	contents, manifest, expires, loadFailure := h.loadHead(ctx, request.Plan().Scope(), head, readAt, minimumTime(analysisArtifact.ExpiresAt(), memoryArtifact.ExpiresAt(), changeArtifact.ExpiresAt(), baseArtifact.ExpiresAt(), headArtifact.ExpiresAt()))
	if loadFailure != 0 {
		return contextAssembly{}, provider.Request{}, nil, loadFailure
	}
	defer clearContents(contents)
	// The files the review admits as changed code choose the agent rule files,
	// path instructions and learnings that apply.
	reviewed := h.reviewedPaths(memoryScope, contents, reviewItems, reviewRemoved)
	pathInstructions, err := review.SelectPathInstructions(h.pathInstructions, reviewed)
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
	}
	learnings, err := h.contextLearnings(reviewed)
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
	}
	omissions := make([]review.ContextSourceOmission, 0, len(analysis.Gaps()))
	for _, gap := range analysis.Gaps() {
		if h.focus != nil && gap.Path() != h.focus.path {
			continue
		}
		omission, omissionErr := review.NewContextSourceOmission(gap.Path(), gap.StartLine(), gap.EndLine(), "analysis_"+gap.Reason())
		if omissionErr != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
		omissions = append(omissions, omission)
	}
	for _, gap := range analysis.SemanticImpact().Gaps() {
		if h.focus != nil && gap.Path() != h.focus.path {
			continue
		}
		omission, omissionErr := review.NewContextSourceOmission(gap.Path(), 0, 0, "semantic_"+string(gap.Reason()))
		if omissionErr != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
		omissions = append(omissions, omission)
	}
	candidates := make([]review.ContextSource, 0, maximumContextCandidates)
	for _, item := range items {
		content, exists := contents[item.Path()]
		if !exists {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
		repositoryFile, err := evidence.NewRepositoryFile(item.Path(), content)
		if err != nil || repositoryFile.Identity() != item.FileIdentity() || repositoryFile.Digest() != item.FileDigest() {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
		rangeValue, err := evidence.NewSourceRange(item.Path(), item.StartLine(), item.EndLine())
		if err != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
		slice, ok := physicalLineSlice(content, item.StartLine(), item.EndLine())
		if !ok {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
		binding, err := evidence.BindSourceSlice(repositoryFile, content, rangeValue, slice)
		if err != nil || binding.Identity() != item.BindingIdentity() || binding.SliceBytes() != item.SliceBytes() {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
		reason := ""
		switch {
		case !memoryScope.AllowsPath(item.Path()):
			reason = "path_not_authorized"
		case h.filtered(item.Path()):
			reason = "path_filter"
		case !strings.HasSuffix(item.Path(), ".go") && excludedFallbackPath(item.Path()):
			reason = "excluded_path"
		case !strings.HasSuffix(item.Path(), ".go") && !isFallbackText(slice):
			reason = "non_text_content"
		case len(slice) > maximumContextSourceBytes:
			reason = "source_size_limit"
		case len(candidates) >= maximumContextCandidates:
			reason = "candidate_limit"
		}
		if reason != "" {
			omission, omissionErr := review.NewContextSourceOmission(item.Path(), item.StartLine(), item.EndLine(), reason)
			if omissionErr != nil {
				return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInternal
			}
			omissions = append(omissions, omission)
			continue
		}
		evidenceItem, err := item.EvidenceItem()
		if err != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
		source, err := review.NewBoundContextSource(review.ContextStageChangedHunk, memorycore.TaintRepositoryControlled, evidenceItem, slice, binding)
		if err != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
		candidates = append(candidates, source)
	}
	makeAbstention := func(reason string, failureCode controlplane.RunFailure, sourceOmissions []review.ContextSourceOmission) (*artifact.Artifact, controlplane.RunFailure) {
		value, err := newContextAbstentionArtifact(request, analysisArtifact, memoryArtifact, changeArtifact, headArtifact, head.Identity(), sourceOmissions, reason, failureCode, createdAt, expires)
		if err != nil {
			return nil, controlplane.RunFailureResourceLimit
		}
		return &value, failureCode
	}
	abstainAllOmitted := func() (contextAssembly, provider.Request, *artifact.Artifact, controlplane.RunFailure) {
		reason := "all_sources_omitted"
		if len(omissions) == 0 {
			reason = "no_source_changes"
		}
		unsupportedOnly := len(omissions) > 0
		for _, omission := range omissions {
			switch omission.Reason() {
			case "unsupported_language", "semantic_unsupported_language", "excluded_path", "non_text_content":
			default:
				unsupportedOnly = false
			}
		}
		if unsupportedOnly {
			reason = "unsupported_language"
		}
		abstention, failureCode := makeAbstention(reason, controlplane.RunFailurePolicy, omissions)
		return contextAssembly{}, provider.Request{}, abstention, failureCode
	}
	abstainZeroSelection := func() (contextAssembly, provider.Request, *artifact.Artifact, controlplane.RunFailure) {
		for _, candidate := range candidates {
			rangeValue := candidate.EvidenceItem().SourceRange()
			omission, err := review.NewContextSourceOmission(rangeValue.Path(), rangeValue.StartLine(), rangeValue.EndLine(), "packet_budget")
			if err != nil {
				return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
			}
			omissions = append(omissions, omission)
		}
		abstention, failureCode := makeAbstention("packet_budget_zero_selection", controlplane.RunFailureResourceLimit, omissions)
		return contextAssembly{}, provider.Request{}, abstention, failureCode
	}
	// The removed text of an emptied or removed file is reviewable on its own:
	// a change that only removes files is reviewed from that text. The removed
	// text of a deletion point is supplied only beside its head context, so it
	// never turns an all-omitted change into a reviewable packet.
	wholeFileRemoved := false
	for _, item := range removedLines {
		wholeFileRemoved = wholeFileRemoved || item.HeadLine() == 0
	}
	if h.focus == nil && len(candidates) == 0 && !wholeFileRemoved {
		return abstainAllOmitted()
	}
	// An investigation keeps the fixed bounds its own contract
	// checks; every other packet fits the bound budget.
	budget := h.contextBudget()
	limits, err := review.NewContextLimits(maxSourceBytes, uint8(min(50, memoryItems)))
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInternal
	}
	if h.pipeline != nil {
		limits, _ = review.NewContextLimits(maximumContextPacketSourceBytes, uint8(min(50, memoryItems)))
	}
	var selection review.ContextSourceSelection
	var focused focusedSources
	if h.focus != nil {
		var focusFailure controlplane.RunFailure
		focused, focusFailure = h.focusedSources(ctx, request.Plan().Scope(), readAt, base, change, removedLines, memoryScope, contents, candidates, omissions, reviewed, pathInstructions.Bytes(), limits, &expires)
		if focusFailure != 0 {
			return contextAssembly{}, provider.Request{}, nil, focusFailure
		}
		candidates, selection, omissions = focused.candidates, focused.selection, focused.omissions
	} else {
		if len(candidates) > 0 {
			selection, err = review.SelectContextSources(candidates, limits)
			if err != nil {
				return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureResourceLimit
			}
			if selection.SelectedCount() == 0 {
				return abstainZeroSelection()
			}
		}
		if removed := removedLines; len(removed) > 0 {
			var removedFailure controlplane.RunFailure
			candidates, omissions, removedFailure = h.appendRemovedLinesCandidates(ctx, request.Plan().Scope(), readAt, base, removed, memoryScope, candidates, omissions, &expires)
			if removedFailure != 0 {
				return contextAssembly{}, provider.Request{}, nil, removedFailure
			}
			if len(candidates) == 0 {
				return abstainAllOmitted()
			}
			candidates, selection, omissions, removedFailure = fitRemovedLinesCandidates(candidates, limits, omissions)
			if removedFailure != 0 {
				return contextAssembly{}, provider.Request{}, nil, removedFailure
			}
			if selection.SelectedCount() == 0 {
				return abstainZeroSelection()
			}
		}
		// Instruction files and intent documents are added only after the abstention
		// decisions so they can never turn an all-omitted or zero-selection change
		// into a reviewable packet. They come from the policy tree, else the base
		// tree, and are kept only when they fit after every changed source, so
		// they never become selection omissions.
		var withInstructions []review.ContextSource
		tree, skipped, instructionFailure := h.instructionTreeFiles(ctx, change.Repository(), base)
		if instructionFailure != 0 {
			return contextAssembly{}, provider.Request{}, nil, instructionFailure
		}
		omissions = append(omissions, skipped...)
		withInstructions, omissions, instructionFailure = appendRepositoryInstructionCandidates(tree, contents, memoryScope, candidates, omissions, reviewed, pathInstructions.Bytes())
		if instructionFailure != 0 {
			return contextAssembly{}, provider.Request{}, nil, instructionFailure
		}
		if len(withInstructions) > len(candidates) {
			var instructions []review.ContextSource
			instructions, omissions, instructionFailure = fitRepositoryInstructionCandidates(selection, withInstructions[len(candidates):], omissions, limits)
			if instructionFailure != 0 {
				return contextAssembly{}, provider.Request{}, nil, instructionFailure
			}
			candidates = append(candidates, instructions...)
			selection, err = review.SelectContextSources(candidates, limits)
			if err != nil {
				return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureResourceLimit
			}
		}
	}
	// The path instructions, then the learnings, then the stated intent, fill
	// the source budget the selected sources left, so changed code keeps
	// priority; what does not fit is counted or marked as cut.
	pathInstructions = pathInstructions.Fit(int(limits.MaxSourceBytes()) - int(selection.SelectedBytes()))
	learnings = learnings.Fit(int(limits.MaxSourceBytes()) - int(selection.SelectedBytes()) - pathInstructions.Bytes())
	var intent review.StatedIntent
	if !nilInterface(h.intent) {
		stated, err := h.intent.StatedIntent(ctx, change.Repository(), change.BaseRevision(), change.HeadRevision())
		if err != nil {
			if ctx.Err() != nil {
				return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureCanceled
			}
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
		intent = stated.Fit(int(limits.MaxSourceBytes()) - int(selection.SelectedBytes()) - pathInstructions.Bytes() - learnings.Bytes())
	}
	// Index context fills what is left, in its fixed priority order.
	// Without a usable repository index, the plan comes from the snapshots
	// this handler already loaded.
	if !plans.planned {
		plans.plan, plans.expires = review.UnavailableContextPlan(review.ContextIndexUnavailable), expires
		if h.focus == nil && !filteredOut || len(seeds) > 0 {
			plans.plan, plans.failure = h.indexContextPlan(ctx, change.Repository(), change.BaseRevision(), change.HeadRevision(), seeds)
			if plans.failure == 0 && plans.plan.State != review.ContextIndexUsed {
				plans.plan, plans.failure = h.boundedSnapshotContextPlan(ctx, request.Plan().Scope(), readAt, base, change, seeds, contents, &plans.expires)
			}
		}
		plans.planned = true
	}
	plan, planFailure := plans.plan, plans.failure
	expires = minimumTime(expires, plans.expires)
	if planFailure != 0 {
		return contextAssembly{}, provider.Request{}, nil, planFailure
	}
	if h.focus != nil {
		plan = h.focus.plan(plan, focused.plan)
	}
	if h.pipeline != nil {
		plan = investigationPlan(plan)
	}
	// The codebase facts take their share of what the selected sources and
	// the stated intent leave, so changed code keeps priority and a refit
	// cuts the facts before any changed hunk; index context fills the rest.
	// An investigation gets none.
	var codebase review.ContextCodebase
	if h.pipeline == nil {
		left := int(limits.MaxSourceBytes()) - int(selection.SelectedBytes()) - pathInstructions.Bytes() - learnings.Bytes() - intent.TextBytes()
		codebase = review.NewContextCodebase(h.filteredCodebase(plan.Codebase), min(budget.CodebaseBytes(), left))
	}
	var fit indexContextFit
	{
		free := int(limits.MaxSourceBytes()) - int(selection.SelectedBytes()) - pathInstructions.Bytes() - learnings.Bytes() - intent.TextBytes() - codebase.Bytes()
		fit, planFailure = fitIndexContext(plan, contents, memoryScope, selection.SelectedSources(), free, review.MaxSelectedContextSources-selection.SelectedCount(), maximumContextCandidates-len(candidates))
		if planFailure == 0 {
			planFailure = h.markNotReviewed(fit.sources)
		}
		if planFailure != 0 {
			return contextAssembly{}, provider.Request{}, nil, planFailure
		}
		fit.included = append(fit.included, focused.included...)
		if len(fit.sources) > 0 {
			candidates = append(candidates, fit.sources...)
			selection, err = review.SelectContextSources(candidates, limits)
			if err != nil {
				return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureResourceLimit
			}
		}
	}
	// The review snapshot holds head ranges only. Removed base lines carry base
	// line numbers and are never snapshot ranges; a change that only removes
	// files has a snapshot with no head range.
	ranges := make([]evidence.SourceRange, 0, selection.SelectedCount())
	for _, source := range selection.SelectedSources() {
		if source.Stage() != review.ContextStageRemovedLines {
			ranges = append(ranges, source.EvidenceItem().SourceRange())
		}
	}
	snapshot, err := review.NewAcquiredReviewPipelineSnapshot(request.Plan().Scope().ReviewRunID(), manifest, ranges)
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
	}
	if omissions, err = collapseOmissions(omissions); err != nil {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureResourceLimit
	}
	packet, err := review.NewContextPacketWithAccounting(request.Plan().Scope(), memoryScope, snapshot, review.ContextTaskCandidateGeneration, candidates, retrievals, omissions, limits)
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
	}
	if !h.specialist.IsZero() {
		packet, err = packet.WithSpecialist(h.specialist)
		if err != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
	}
	// Deterministic evidence first: pattern hygiene and the stated intent are
	// data in the packet, never instructions, and neither changes the selected
	// sources. An investigation builds its own context and gets
	// neither.
	if h.pipeline == nil {
		report, hygieneFailure := h.patternHygieneReport(ctx, request.Plan().Scope(), readAt, base, change, contents, &expires)
		if hygieneFailure != 0 {
			return contextAssembly{}, provider.Request{}, nil, hygieneFailure
		}
		packet, err = packet.WithPatternHygiene(review.NewContextPatternHygiene(report, packet.Sources()))
		if err != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
	}
	if !intent.IsZero() {
		packet, err = packet.WithStatedIntent(intent)
		if err != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
	}
	// Check run outcomes are evidence of one exact change; outcomes of
	// another range are never attached.
	if !h.checkRuns.IsZero() {
		if h.checkRuns.BaseCommit() != change.BaseRevision().Digest() || h.checkRuns.HeadCommit() != change.HeadRevision().Digest() {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
		if packet, err = packet.WithCheckRuns(h.checkRuns); err != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
	}
	// The path instructions, then the learnings, then the codebase facts,
	// yield to every other field the secret scan reads, here and in the
	// verification request.
	if pathInstructions = pathInstructions.FitFields(packet.CodebaseFieldRoom()); !pathInstructions.IsZero() {
		if packet, err = packet.WithPathInstructions(pathInstructions); err != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
	}
	if learnings = learnings.FitFields(packet.CodebaseFieldRoom()); !learnings.IsZero() {
		if packet, err = packet.WithLearnings(learnings); err != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
	}
	if codebase = codebase.Within(packet.CodebaseFieldRoom()); codebase.Account().Included {
		if packet, err = packet.WithCodebase(codebase); err != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
	}
	if h.pipeline == nil {
		changed, notListed := manifestDefinitions(plan, packet.Sources())
		packet, err = packet.WithContextManifest(review.ContextManifestSpec{Budget: budget, Plan: plan, Included: fit.included, Omitted: fit.omitted, Changed: changed, ChangedNotListed: notListed, Codebase: codebase.Account()})
		if err != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
	}
	providerRequest, err := packet.ProviderRequest()
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInternal
	}
	// The manifest records the request's estimate; writing it changes the
	// request by a few digits, a token or two at most.
	if h.pipeline == nil {
		if packet, err = packet.WithEstimatedTokens(uint32(min(budget.Estimate(providerRequest), math.MaxUint32))); err != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInvalidInput
		}
		if providerRequest, err = packet.ProviderRequest(); err != nil {
			return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureInternal
		}
	}
	contextProvenance := []string{analysisArtifact.Identity(), memoryArtifact.Identity(), changeArtifact.Identity(), headArtifact.Identity(), analysis.Identity(), memoryResult.Identity()}
	sort.Strings(contextProvenance)
	contextArtifact, err := artifact.New(request.Plan().Scope(), artifact.KindContextPacket, "application/json", analysisArtifact.Classification(), artifact.OriginHost, analysisArtifact.Protection(), contextProvenance, providerRequest.Payload(), createdAt, expires)
	if err != nil {
		return contextAssembly{}, provider.Request{}, nil, controlplane.RunFailureResourceLimit
	}
	return contextAssembly{InvestigationAssembly: modelhandler.InvestigationAssembly{
		Packet: packet, Snapshot: snapshot, MemoryScope: memoryScope,
		InitialContextArtifact: contextArtifact,
		OmittedSources:         fit.omittedSources, OmittedSourcesNotListed: fit.omittedNotListed,
		AnalysisArtifact: analysisArtifact, MemoryArtifact: memoryArtifact, ChangeArtifact: changeArtifact,
		BaseSnapshotArtifact: baseArtifact, HeadSnapshotArtifact: headArtifact,
	}, base: base, head: head, sourceBytes: selection.SelectedBytes() + uint32(pathInstructions.Bytes()) + uint32(learnings.Bytes()) + uint32(intent.TextBytes()) + uint32(codebase.Bytes())}, providerRequest, nil, 0
}

func (h *Handler) loadHead(ctx context.Context, scope audit.ReviewScope, head sourceoutput.Snapshot, at, expires time.Time) (map[string][]byte, evidence.RepositoryManifest, time.Time, controlplane.RunFailure) {
	contents := make(map[string][]byte, head.FileCount())
	files := make([]evidence.RepositoryFile, 0, head.FileCount())
	loaded := 0
	for _, reference := range head.Files() {
		if ctx.Err() != nil {
			clearContents(contents)
			return nil, evidence.RepositoryManifest{}, time.Time{}, controlplane.RunFailureCanceled
		}
		if loaded > maximumContextRepositoryBytes-reference.SizeBytes() {
			clearContents(contents)
			return nil, evidence.RepositoryManifest{}, time.Time{}, controlplane.RunFailureResourceLimit
		}
		value, err := h.store.Get(ctx, scope, reference.ArtifactIdentity(), at)
		if err != nil {
			clearContents(contents)
			return nil, evidence.RepositoryManifest{}, time.Time{}, readFailure(ctx, err)
		}
		file, err := sourceoutput.ParseFileArtifact(value, head, reference)
		if err != nil {
			clearContents(contents)
			return nil, evidence.RepositoryManifest{}, time.Time{}, controlplane.RunFailureInvalidInput
		}
		content := file.Content()
		repositoryFile := file.RepositoryFile()
		if repositoryFile.Path() != reference.Path() || repositoryFile.Digest() != reference.Digest() || repositoryFile.SizeBytes() != reference.SizeBytes() {
			clear(content)
			clearContents(contents)
			return nil, evidence.RepositoryManifest{}, time.Time{}, controlplane.RunFailureInvalidInput
		}
		contents[reference.Path()] = content
		files = append(files, repositoryFile)
		loaded += len(content)
		if value.ExpiresAt().Before(expires) {
			expires = value.ExpiresAt()
		}
	}
	manifest, err := evidence.NewRepositoryManifest(files)
	if err != nil || manifest.Identity() != head.ManifestIdentity() {
		clearContents(contents)
		return nil, evidence.RepositoryManifest{}, time.Time{}, controlplane.RunFailureInvalidInput
	}
	return contents, manifest, expires, 0
}

func analysisChangeArtifactIdentity(value artifact.Artifact) (string, error) {
	if value.Kind() != artifact.KindDeterministicEvidence {
		return "", ErrInvalidHandler
	}
	var wire struct {
		ChangeArtifactIdentity string `json:"change_artifact_identity"`
	}
	if json.Unmarshal(value.Payload(), &wire) != nil || !validDigest(wire.ChangeArtifactIdentity) {
		return "", ErrInvalidHandler
	}
	return wire.ChangeArtifactIdentity, nil
}
func physicalLineSlice(content []byte, startLine, endLine int) ([]byte, bool) {
	if len(content) == 0 || startLine < 1 || endLine < startLine {
		return nil, false
	}
	line, startOffset := 1, -1
	if startLine == 1 {
		startOffset = 0
	}
	for offset, value := range content {
		if value != '\n' {
			continue
		}
		if line == endLine && startOffset >= 0 {
			return content[startOffset : offset+1], true
		}
		line++
		if line == startLine && offset+1 < len(content) {
			startOffset = offset + 1
		}
	}
	if line == endLine && startOffset >= 0 && startOffset < len(content) {
		return content[startOffset:], true
	}
	return nil, false
}
func minimumTime(values ...time.Time) time.Time {
	result := values[0]
	for _, value := range values[1:] {
		if value.Before(result) {
			result = value
		}
	}
	return result
}
func clearContents(values map[string][]byte) {
	for _, value := range values {
		clear(value)
	}
}
func validDigest(value string) bool {
	if len(value) != 64 || value == "0000000000000000000000000000000000000000000000000000000000000000" {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && hex.EncodeToString(decoded) == value
}
func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for index := range a {
		if a[index] != b[index] {
			return false
		}
	}
	return true
}
func readFailure(ctx context.Context, err error) controlplane.RunFailure {
	if ctx.Err() != nil {
		return controlplane.RunFailureCanceled
	}
	if errors.Is(err, artifact.ErrArtifactNotFound) || errors.Is(err, artifact.ErrArtifactExpired) {
		return controlplane.RunFailureInvalidInput
	}
	if errors.Is(err, artifact.ErrStoreCapacity) {
		return controlplane.RunFailureResourceLimit
	}
	return controlplane.RunFailureInternal
}
func writeFailure(ctx context.Context, err error) controlplane.RunFailure {
	if ctx.Err() != nil {
		return controlplane.RunFailureCanceled
	}
	if errors.Is(err, artifact.ErrStoreCapacity) {
		return controlplane.RunFailureResourceLimit
	}
	return controlplane.RunFailureInternal
}
func failure(kind controlplane.RunFailure) controlplane.TaskCompletion {
	value, _ := controlplane.NewTaskFailure(kind)
	return value
}
func nilInterface(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}
func (h *Handler) String() string   { return "context assembly task handler" }
func (h *Handler) GoString() string { return "context.Handler{<redacted>}" }
func (h *Handler) Format(state fmt.State, verb rune) {
	value := "context assembly task handler"
	if verb == 'q' {
		value = fmt.Sprintf("%q", value)
	} else if verb == 'v' && state.Flag('#') {
		value = "context.Handler{<redacted>}"
	}
	_, _ = state.Write([]byte(value))
}

var _ controlplane.TaskHandler = (*Handler)(nil)
