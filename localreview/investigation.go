package localreview

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/georgejieh/da-yu/artifact"
	"github.com/georgejieh/da-yu/audit"
	"github.com/georgejieh/da-yu/controlplane"
	"github.com/georgejieh/da-yu/diagnostics"
	modelhandler "github.com/georgejieh/da-yu/handlers/model"
	sourcehandler "github.com/georgejieh/da-yu/handlers/source"
	"github.com/georgejieh/da-yu/internal/gateway"
	"github.com/georgejieh/da-yu/internal/provider"
	"github.com/georgejieh/da-yu/internal/review"
	"github.com/georgejieh/da-yu/runtimecatalog"
	"github.com/georgejieh/da-yu/worker"
)

type investigationSession struct {
	profile       modelhandler.InvestigationPipelineProfile
	configuration runtimecatalog.InvestigationCatalogOptions
	prototype     *modelhandler.InvestigationPipeline
}

// NewInvestigationSession transfers root ownership only after inert construction succeeds.
func NewInvestigationSession(options SessionOptions, policy review.InvestigationPolicy) (*Session, error) {
	return newSession(options, &policy, review.ContextSpecialist{}, nil)
}

func validateInvestigationSessionPolicy(o SessionOptions, policy review.InvestigationPolicy) error {
	if o.Policy.ValidateAgainstInventory(o.Inventory) != nil || policy.Validate() != nil || policy.ValidateRuntimeBudget(o.Policy.Budget()) != nil || o.Policy.Budget().MaxOutputTokens() < o.Policy.Requirements().MinOutputTokens() {
		return ErrInvalidSession
	}
	pin, ok := o.Policy.Ranking().PinnedRoute()
	if !ok {
		return ErrInvalidSession
	}
	var generation, verification []gateway.ObservedRouteCandidate
	var generationObservations, verificationObservations []provider.RoutePerformanceObservation
	for _, candidate := range o.Inventory.Candidates() {
		record := candidate.ResolvedRecord().RouteRegistryRecord()
		isGeneration := record.RouteCandidateDeclaration().RouteCapabilityDeclaration().RouteReference() == pin
		if isGeneration {
			generation = append(generation, candidate)
		} else {
			verification = append(verification, candidate)
		}
		for _, observation := range o.Inventory.PerformanceObservations() {
			if observation.RecordIdentity() == record.Identity() {
				if isGeneration {
					generationObservations = append(generationObservations, observation)
				} else {
					verificationObservations = append(verificationObservations, observation)
				}
			}
		}
	}
	if len(generation) != 1 || len(verification) == 0 {
		return ErrInvalidSession
	}
	generationRanking, err := gateway.NewPinnedRouteRankingPolicy(pin, nil)
	if err != nil {
		return ErrInvalidSession
	}
	verificationRanking, err := gateway.NewRouteRankingPolicy(o.Policy.Ranking().PreferredRoutes())
	if err != nil {
		return ErrInvalidSession
	}
	if _, err := gateway.NewInvestigationRoutePlan(o.Inventory.RegistryRevision(), generation, generationRanking, o.Inventory.PerformanceRevision(), generationObservations); err != nil {
		return ErrInvalidSession
	}
	if _, err := gateway.NewInvestigationRoutePlan(o.Inventory.RegistryRevision(), verification, verificationRanking, o.Inventory.PerformanceRevision(), verificationObservations); err != nil {
		return ErrInvalidSession
	}
	return nil
}

func (s *Session) readFailedInvestigationRun(prepared runtimecatalog.PreparedReviewRun, canceled bool) (Result, error) {
	cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	plan, state, err := s.coordinator.Resume(cleanup, prepared.Plan().Scope())
	if err == nil && plan.Identity() == prepared.Plan().Identity() {
		if state.Status() == controlplane.ReviewRunActive {
			state, err = s.coordinator.CancelRun(cleanup, prepared.Plan(), s.options.Clock.Now())
		}
		if err == nil {
			result, readErr := s.readResult(cleanup, prepared, state)
			if readErr == nil {
				result.wire.Status, result.wire.CI = "failed", "error"
				return result, nil
			}
			return Result{}, readErr
		}
	}
	result := s.unstarted(prepared, "failed")
	if canceled {
		result = s.unstarted(prepared, "canceled")
	}
	if !errors.Is(err, controlplane.ErrRunNotOpened) {
		result.wire.RunStatus = "unknown"
		result.wire.Limitations = append(result.wire.Limitations, "execution_state_unavailable", "unknown_final_usage")
	}
	return result, nil
}

func (s *Session) newInvestigationRuntime(prepared runtimecatalog.PreparedReviewRun) (runtimecatalog.PipelineCatalog, error) {
	catalog, runtime, err := runtimecatalog.NewInvestigationPipelineCatalog(s.investigation.profile, s.investigation.configuration)
	if err != nil {
		return runtimecatalog.PipelineCatalog{}, ErrInvalidSession
	}
	s.mu.Lock()
	s.activeInvestigation = runtime
	s.mu.Unlock()
	if catalog.Validate() != nil || catalog.Identity() != s.catalog.Identity() || catalog.Mode() != prepared.Plan().Mode() {
		return runtimecatalog.PipelineCatalog{}, ErrPreparedReviewMismatch
	}
	bindings := catalog.Bindings()
	if len(bindings) != len(s.catalog.Bindings()) || prepared.Plan().TaskCount() != 9 {
		return runtimecatalog.PipelineCatalog{}, ErrPreparedReviewMismatch
	}
	for index, binding := range bindings {
		if binding != s.catalog.Bindings()[index] {
			return runtimecatalog.PipelineCatalog{}, ErrPreparedReviewMismatch
		}
	}
	for _, task := range prepared.Plan().Tasks() {
		handler, ok := catalog.Catalog().Resolve(task.HandlerIdentity())
		if !ok || handler.Kind() != task.Kind() {
			return runtimecatalog.PipelineCatalog{}, ErrPreparedReviewMismatch
		}
	}
	return catalog, nil
}

func (s *Session) retainInvestigationDiagnostics(ctx context.Context, prepared runtimecatalog.PreparedReviewRun, result *Result) {
	set, err := s.diagnostics.GetDiagnosticSet(ctx, prepared.Plan().Scope())
	if errors.Is(err, diagnostics.ErrSetNotFound) {
		return
	}
	inputs := prepared.Inputs()
	if err != nil || set.Validate() != nil || set.Scope().Identity() != prepared.Plan().Scope().Identity() || len(inputs) != 2 {
		result.wire.Limitations = append(result.wire.Limitations, "diagnostics_unavailable")
		return
	}
	head, err := sourcehandler.ParseInput(inputs[1].Payload())
	if err != nil || set.HeadRevision() != head.Revision().Digest() {
		result.wire.Limitations = append(result.wire.Limitations, "diagnostics_unavailable")
		return
	}
	encoded, err := diagnostics.EncodeSet(set)
	if err != nil {
		result.wire.Limitations = append(result.wire.Limitations, "diagnostics_unavailable")
		return
	}
	result.wire.Diagnostics = encoded
	result.diagnostics = set
	result.diagnosticOnly = true
	result.wire.Limitations = append(result.wire.Limitations, "diagnostics_not_terminal_success")
}

func fitInvestigationDiagnostics(result Result) Result {
	if !result.diagnosticOnly {
		return result
	}
	_, jsonErr := EncodeResult(result)
	var text bytes.Buffer
	textErr := RenderResultWithOptions(&text, result, maximalText)
	if jsonErr != nil || textErr != nil {
		result.wire.Diagnostics = []byte("null")
		result.diagnostics = diagnostics.Set{}
		result.wire.Rank, result.wire.PreExisting, result.wire.UnprovenOrigin, result.wire.Anchors = nil, nil, nil, nil
		result.wire.FindingSeverity = nil
		result.diagnosticOnly = false
		result.wire.Limitations = append(append([]string{}, result.wire.Limitations...), "diagnostics_omitted_output_limit")
	}
	return result
}

func sealInvestigationResult(result Result) (Result, error) {
	result = fitInvestigationDiagnostics(result)
	encoded, err := EncodeResult(result)
	if err != nil {
		return Result{}, err
	}
	var text bytes.Buffer
	if err := RenderResult(&text, result); err != nil {
		return Result{}, err
	}
	result.sealedJSON = encoded
	result.sealedText = append([]byte(nil), text.Bytes()...)
	return result, nil
}

func (s *Session) rememberInvestigationResult(result Result) {
	result.wire.Limitations = append([]string{}, result.wire.Limitations...)
	result.wire.CandidateIDs = append([]string{}, result.wire.CandidateIDs...)
	result.wire.Tasks = append([]taskResult{}, result.wire.Tasks...)
	result.wire.Audit = append([]auditResult{}, result.wire.Audit...)
	result.wire.Diagnostics = append([]byte(nil), result.wire.Diagnostics...)
	if result.wire.Investigation != nil {
		wire := *result.wire.Investigation
		wire.Turns = append([]investigationTurnWire{}, wire.Turns...)
		for index := range wire.Turns {
			wire.Turns[index].ToolResults = append([]string{}, wire.Turns[index].ToolResults...)
			if estimate := wire.Turns[index].EstimatedInputTokens; estimate != nil {
				copied := *estimate
				wire.Turns[index].EstimatedInputTokens = &copied
			}
		}
		wire.OmittedSources = slices.Clone(wire.OmittedSources)
		result.wire.Investigation = &wire
	}
	s.mu.Lock()
	s.lastInvestigationResult = result
	s.mu.Unlock()
}

func (s *Session) finishInvestigationRun(result *Result, resultErr *error) {
	if result.valid {
		sealed, err := sealInvestigationResult(*result)
		if err != nil {
			*resultErr = err
		} else {
			*result = sealed
			s.rememberInvestigationResult(sealed)
		}
	}
	s.mu.Lock()
	runtime, runner, blocked := s.activeInvestigation, s.runner, s.blocked
	s.mu.Unlock()
	if runtime == nil || blocked {
		return
	}
	cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if runner != nil {
		if err := runner.Wait(cleanup); err != nil {
			s.mu.Lock()
			s.blocked = true
			s.mu.Unlock()
			*resultErr = worker.ErrWorkerDrain
			return
		}
	}
	if err := runtime.Close(cleanup); err != nil {
		s.mu.Lock()
		s.blocked = true
		s.mu.Unlock()
		*resultErr = worker.ErrWorkerDrain
		return
	}
	s.mu.Lock()
	s.activeInvestigation = nil
	s.runner = nil
	s.mu.Unlock()
}

// artifactTime is the reading used to read a run's stored artifacts: the run
// clock of an active investigation, the session clock otherwise.
func (s *Session) artifactTime() time.Time {
	s.mu.Lock()
	runtime := s.activeInvestigation
	s.mu.Unlock()
	if runtime != nil {
		return runtime.Now()
	}
	return s.options.Clock.Now()
}

func (s *Session) closeInvestigationResources(ctx context.Context) error {
	if s.investigation == nil {
		return nil
	}
	s.mu.Lock()
	runtime, prototype := s.activeInvestigation, s.investigation.prototype
	s.mu.Unlock()
	if runtime != nil {
		if err := runtime.Close(ctx); err != nil {
			return worker.ErrWorkerDrain
		}
	}
	if prototype != nil {
		if err := prototype.Close(ctx); err != nil {
			return worker.ErrWorkerDrain
		}
	}
	s.mu.Lock()
	s.activeInvestigation = nil
	s.investigation.prototype = nil
	s.runner = nil
	s.mu.Unlock()
	return nil
}

type investigationTurnWire struct {
	Identity           string `json:"identity"`
	Artifact           string `json:"artifact_identity"`
	Previous           string `json:"previous_turn_identity"`
	Request            string `json:"request_identity"`
	Authorization      string `json:"authorization_identity"`
	Outcome            string `json:"outcome_identity"`
	Reconciliation     string `json:"reconciliation_identity"`
	Route              string `json:"route_record_identity"`
	ActualCostMicroUSD uint64 `json:"actual_cost_micro_usd"`
	// The turn's provider-reported usage. A recorded turn always has known
	// usage, because its cost is known. Every result that lists turns is now
	// schema version 6; version 2 and 5 turns had no usage fields.
	InputTokens       uint64 `json:"input_tokens"`
	OutputTokens      uint64 `json:"output_tokens"`
	CachedInputTokens uint64 `json:"cached_input_tokens"`
	// EstimatedInputTokens is the host's estimate made before the turn was
	// sent, as in TokenCount.
	EstimatedInputTokens *uint64  `json:"estimated_input_tokens,omitempty"`
	ToolResults          []string `json:"tool_result_identities"`
}

type investigationResultWire struct {
	Profile           string                  `json:"profile_identity"`
	Policy            string                  `json:"policy_identity"`
	ContextIntent     string                  `json:"context_intent_artifact_identity"`
	InitialContext    string                  `json:"initial_context_artifact_identity"`
	GenerationInput   string                  `json:"generation_input_artifact_identity"`
	FinalContext      string                  `json:"final_context_artifact_identity"`
	SourceHeadTask    string                  `json:"source_head_task_identity"`
	HeadSnapshot      string                  `json:"head_snapshot_artifact_identity"`
	Turns             []investigationTurnWire `json:"turns"`
	ToolCalls         uint8                   `json:"tool_calls"`
	ScannedBytes      uint64                  `json:"scanned_bytes"`
	ReturnedBytes     uint64                  `json:"returned_bytes"`
	KnownCostMicroUSD uint64                  `json:"known_cost_micro_usd"`
	// OmittedSources is the repository index context the initial context
	// left out, each marked read when a later tool call returned any of its
	// lines; OmittedSourcesNotListed counts the rest.
	OmittedSources          []investigationOmittedWire `json:"omitted_sources,omitempty"`
	OmittedSourcesNotListed int                        `json:"omitted_sources_not_listed,omitempty"`
}

type investigationOmittedWire struct {
	Stage     string `json:"stage"`
	Reason    string `json:"reason"`
	Path      string `json:"path"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Read      bool   `json:"read"`
}

// omittedSourcesRead lists the omitted index context a recorded investigation
// context names, each marked read when one of the tool results returned a
// slice of the same path that shares a line with it.
func (s *Session) omittedSourcesRead(ctx context.Context, scope audit.ReviewScope, contextPayload []byte, toolResults []string) ([]investigationOmittedWire, int, error) {
	omitted, notListed, err := review.InvestigationOmittedSources(contextPayload)
	if err != nil {
		return nil, 0, ErrInvalidResult
	}
	var read []toolSlice
	for _, identity := range toolResults {
		value, err := s.store.Get(ctx, scope, identity, s.artifactTime())
		var result struct {
			Sources []toolSlice `json:"sources"`
		}
		if err != nil || json.Unmarshal(value.Payload(), &result) != nil {
			return nil, 0, ErrInvalidResult
		}
		read = append(read, result.Sources...)
	}
	return markOmittedRead(omitted, read), notListed, nil
}

// toolSlice is the path and lines of one slice a tool result returned.
type toolSlice struct {
	Path  string `json:"path"`
	Start int    `json:"start_line"`
	End   int    `json:"end_line"`
}

// markOmittedRead marks each omitted source read when a slice of the same
// path shares a line with it.
func markOmittedRead(omitted []review.InvestigationOmittedSource, read []toolSlice) []investigationOmittedWire {
	values := []investigationOmittedWire{}
	for _, source := range omitted {
		value := investigationOmittedWire{Stage: source.Stage.String(), Reason: source.Reason, Path: source.Path, StartLine: source.StartLine, EndLine: source.EndLine}
		value.Read = slices.ContainsFunc(read, func(r toolSlice) bool {
			return r.Path == source.Path && r.Start <= source.EndLine && source.StartLine <= r.End
		})
		values = append(values, value)
	}
	return values
}

// projectInvestigation projects the investigation readback into result and
// accounts the claimed route attempts: each recorded turn's usage and settled
// cost under its role, and the observed adapter result of any claim without a
// turn record, which has no known stage. It returns the token usage. The cost
// is known when every claimed attempt has a known settlement and the sum is the
// route owner's own settled total.
func (s *Session) projectInvestigation(ctx context.Context, result *Result, prepared runtimecatalog.PreparedReviewRun, state controlplane.ReviewRunState, view modelhandler.InvestigationPipelineReadback, events []audit.Event, claims []string, settled func(string) bool) (TokenUsage, error) {
	recorded, err := s.projectInvestigationTurns(ctx, result, prepared, state, view, events)
	if err != nil {
		return TokenUsage{}, err
	}
	unattributed := func(string) tokenStage { return tokenStageUnattributed }
	account := accountRouteAttempts(claims, recorded, unattributed, s.routeFailures.dispatchedAttempt, settled)
	w := &result.wire
	w.UsageKnown = account.costKnown && account.costMicroUSD == w.Investigation.KnownCostMicroUSD
	if w.UsageKnown {
		w.ActualCostMicroUSD = account.costMicroUSD
	} else {
		w.Limitations = append(w.Limitations, "unknown_final_usage")
	}
	if state.Status() == controlplane.ReviewRunSucceeded && !w.UsageKnown {
		return TokenUsage{}, ErrInvalidResult
	}
	return account.tokens, nil
}

func (s *Session) projectInvestigationTurns(ctx context.Context, result *Result, prepared runtimecatalog.PreparedReviewRun, state controlplane.ReviewRunState, view modelhandler.InvestigationPipelineReadback, events []audit.Event) (map[string]recordedAttempt, error) {
	w := &result.wire
	wire := w.Investigation
	policy := s.investigation.profile.Policy()
	wire.ContextIntent = view.ContextIntentArtifact().Identity()
	wire.InitialContext = view.InitialContextArtifact().Identity()
	wire.SourceHeadTask = view.SourceHeadTaskIdentity()
	wire.HeadSnapshot = view.HeadSnapshotArtifactIdentity()
	wire.ToolCalls, wire.ScannedBytes, wire.ReturnedBytes = view.ToolCalls(), view.ScannedBytes(), view.ReturnedBytes()
	wire.KnownCostMicroUSD = view.KnownCostMicroUSD()
	turns := view.Turns()
	if uint64(len(turns)) > policy.MaxModelTurns() || uint64(wire.ToolCalls) > policy.MaxToolCalls() || wire.ScannedBytes > policy.MaxScannedBytes() || wire.ReturnedBytes > policy.MaxReturnedBytes() {
		return nil, ErrInvalidResult
	}
	recorded := make(map[string]recordedAttempt, len(turns))
	claimed, completed, reconciled := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, event := range events {
		var subjects map[string]bool
		switch event.Kind() {
		case audit.EventRouteAttemptClaimed:
			subjects = claimed
		case audit.EventRouteDispatchCompleted:
			subjects = completed
		case audit.EventRouteCostReconciled:
			subjects = reconciled
		}
		if subjects != nil {
			if subjects[event.SubjectIdentity()] {
				return nil, ErrInvalidResult
			}
			subjects[event.SubjectIdentity()] = true
		}
	}
	requests, toolResults := map[string]bool{}, map[string]bool{}
	ordered := []string{}
	previous, knownCost := "", uint64(0)
	for _, turn := range turns {
		record, value := turn.Record(), turn.Artifact()
		if record.Validate() != nil || value.Validate() != nil || value.Kind() != artifact.KindInvestigationTurn || value.Scope().Identity() != w.Scope || value.Protection() != artifact.ProtectionProcessPrivate || value.Classification() != s.classification || record.Authorization().ReviewScopeIdentity() != w.Scope || record.PreviousTurnIdentity() != previous || requests[record.RequestIdentity()] {
			return nil, ErrInvalidResult
		}
		authorization, outcome, reconciliation := record.Authorization().Identity(), record.Outcome().Identity(), record.Reconciliation().Identity()
		if !claimed[authorization] || !completed[outcome] || !reconciled[reconciliation] {
			return nil, ErrInvalidResult
		}
		delete(claimed, authorization)
		delete(completed, outcome)
		delete(reconciled, reconciliation)
		requests[record.RequestIdentity()] = true
		previous = record.Identity()
		cost := record.Reconciliation().ActualCost()
		if !cost.IsKnown() || knownCost > ^uint64(0)-cost.TotalCostMicroUSD() {
			return nil, ErrInvalidResult
		}
		knownCost += cost.TotalCostMicroUSD()
		usage := record.Outcome().Usage()
		if !usage.IsKnown() {
			return nil, ErrInvalidResult
		}
		stage := tokenStageGeneration
		if record.Role() == gateway.InvestigationVerificationTurn {
			stage = tokenStageVerification
		}
		recorded[authorization] = recordedAttempt{usage, cost, stage}
		links := append([]string{}, turn.ToolResultArtifactIdentities()...)
		for _, identity := range links {
			if controlplane.ValidateHandlerIdentity(identity) != nil || toolResults[identity] {
				return nil, ErrInvalidResult
			}
			toolResults[identity] = true
			ordered = append(ordered, identity)
		}
		turnWire := investigationTurnWire{Identity: record.Identity(), Artifact: value.Identity(), Previous: record.PreviousTurnIdentity(), Request: record.RequestIdentity(), Authorization: authorization, Outcome: outcome, Reconciliation: reconciliation, Route: record.Authorization().RouteRecordIdentity(), ActualCostMicroUSD: cost.TotalCostMicroUSD(), InputTokens: uint64(usage.InputTokens()), OutputTokens: uint64(usage.OutputTokens()), CachedInputTokens: uint64(usage.CachedInputTokens()), ToolResults: links}
		if observed, _ := s.routeFailures.dispatchedAttempt(authorization); observed.estimated {
			estimate := observed.estimate
			turnWire.EstimatedInputTokens = &estimate
		}
		wire.Turns = append(wire.Turns, turnWire)
	}
	if uint64(len(toolResults)) > policy.MaxToolCalls() {
		return nil, ErrInvalidResult
	}
	generation, hasGeneration := view.Generation()
	verification, hasVerification := view.Verification()
	matchesOutput := func(key, identity string) bool {
		task, ok := state.Task(key)
		return ok && task.Status() == controlplane.TaskRuntimeSucceeded && task.OutputIdentity() == identity && identity != ""
	}
	if hasGeneration {
		if !matchesOutput("context", wire.ContextIntent) || !matchesOutput("candidates", generation.ResultArtifact().Identity()) || !matchesOutput("analysis", view.AnalysisArtifactIdentity()) || !matchesOutput("change", view.ChangeArtifactIdentity()) || !matchesOutput("source-head", wire.HeadSnapshot) {
			return nil, ErrInvalidResult
		}
		head, ok := prepared.Plan().Task("source-head")
		if !ok || head.Identity() != wire.SourceHeadTask || view.InitialContextArtifact().Kind() != artifact.KindContextPacket || view.ContextIntentArtifact().Kind() != artifact.KindTaskInput {
			return nil, ErrInvalidResult
		}
		w.Context = generation.ContextIdentity()
		w.GenerationRequest = generation.RouteExecution().Authorization().RequestIdentity()
		w.GenerationRoute = generation.RouteExecution().Authorization().RouteRecordIdentity()
		w.CandidateBatch = generation.Candidates().Identity()
		wire.GenerationInput = generation.InputArtifact().Identity()
		wire.FinalContext = generation.ContextArtifact().Identity()
		omitted, notListed, err := s.omittedSourcesRead(ctx, prepared.Plan().Scope(), generation.ContextArtifact().Payload(), ordered)
		if err != nil {
			return nil, err
		}
		wire.OmittedSources, wire.OmittedSourcesNotListed = omitted, notListed
		for _, candidate := range generation.Candidates().Findings() {
			w.CandidateIDs = append(w.CandidateIDs, candidate.Identity())
		}
		if !requests[w.GenerationRequest] {
			return nil, ErrInvalidResult
		}
	}
	if hasVerification {
		if !hasGeneration || !matchesOutput("verification", view.VerificationArtifact().Identity()) {
			return nil, ErrInvalidResult
		}
		w.VerificationContext = verification.VerificationContext().Identity()
		w.VerificationRequest = verification.RouteExecution().Authorization().RequestIdentity()
		w.VerificationRoute = verification.RouteExecution().Authorization().RouteRecordIdentity()
		w.Independence = verification.RouteIndependence().Level().String()
		if !requests[w.VerificationRequest] {
			return nil, ErrInvalidResult
		}
	}
	// A succeeded run's turns are every claimed attempt, and the route owner
	// agrees on their settled cost.
	if state.Status() == controlplane.ReviewRunSucceeded && (!hasVerification || !view.UsageKnown() || len(claimed)+len(completed)+len(reconciled) != 0 || knownCost != wire.KnownCostMicroUSD || len(toolResults) != int(wire.ToolCalls)) {
		return nil, ErrInvalidResult
	}
	return recorded, nil
}
