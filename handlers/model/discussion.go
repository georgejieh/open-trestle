package model

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"time"

	"github.com/georgejieh/da-yu/artifact"
	"github.com/georgejieh/da-yu/audit"
	"github.com/georgejieh/da-yu/controlplane"
	"github.com/georgejieh/da-yu/internal/gateway"
	"github.com/georgejieh/da-yu/internal/provider"
	"github.com/georgejieh/da-yu/internal/review"
	"github.com/georgejieh/da-yu/internal/secretscan"
)

// A finding discussion run rebuilds the review's context for its commits,
// then the recorded candidate handler admits the saved finding as the one
// candidate, and the discussion handler sends the checker one verification
// request of that candidate with the person's message. The rebuilt
// generation request is never sent: its route authorization only names the
// finder route the checker must be independent of. A recheck run is the same
// with up to 16 saved findings as the candidates and an ordinary verification
// request, with no discussion object.

const maximumDiscussionResultBytes = 1 << 20

var (
	// ErrInvalidDiscussionHandler identifies incomplete discussion handler
	// dependencies or identity.
	ErrInvalidDiscussionHandler = errors.New("invalid finding discussion handler")
	// ErrInvalidDiscussionResult identifies a discussion result artifact that
	// does not read back.
	ErrInvalidDiscussionResult = errors.New("invalid finding discussion result")
	// ErrCheckerProposedFinding is why a discussion has no checker route: no
	// route the policy allows is independent of the finder route that
	// proposed the finding.
	ErrCheckerProposedFinding = errors.New("the checker route is not independent of the route that proposed the finding")
)

// DiscussionAuthorizer selects one policy-approved checker route for a
// finding discussion request, independent of the finder route and of the
// recorded finder routes, and durably records its selection.
type DiscussionAuthorizer interface {
	Identity() string
	AuthorizeDiscussion(context.Context, audit.ReviewScope, provider.Request, gateway.RouteAttemptAuthorization, []gateway.RecordedRoute) (gateway.RouteAttemptAuthorization, error)
}

// RecordedCandidateHandler admits a saved finding as the one candidate of a
// discussion run, or saved findings as the candidates of a recheck run,
// against the run's own context. It sends no request.
type RecordedCandidateHandler struct {
	identity string
	store    artifact.Store
	clock    artifact.Clock
	finding  review.RecordedFinding
	// recheck, set for a recheck run, are its saved findings.
	recheck []review.RecordedFinding
}

// NewRecordedCandidateHandler binds the saved finding a discussion run
// admits.
func NewRecordedCandidateHandler(store artifact.Store, clock artifact.Clock, finding review.RecordedFinding) (*RecordedCandidateHandler, error) {
	if nilInterface(store) || nilInterface(clock) {
		return nil, ErrInvalidDiscussionHandler
	}
	encoded, err := json.Marshal(struct {
		Contract string                 `json:"contract"`
		Version  int                    `json:"version"`
		Finding  review.RecordedFinding `json:"finding"`
	}{"da-yu/recorded-candidate-handler", 1, finding})
	if err != nil {
		return nil, ErrInvalidDiscussionHandler
	}
	digest := sha256.Sum256(encoded)
	return &RecordedCandidateHandler{identity: hex.EncodeToString(digest[:]), store: store, clock: clock, finding: finding}, nil
}

// NewRecordedCandidatesHandler binds the saved findings a recheck run admits,
// at least one and at most review.MaxRecordedCandidates.
func NewRecordedCandidatesHandler(store artifact.Store, clock artifact.Clock, findings []review.RecordedFinding) (*RecordedCandidateHandler, error) {
	if nilInterface(store) || nilInterface(clock) || len(findings) == 0 || len(findings) > review.MaxRecordedCandidates {
		return nil, ErrInvalidDiscussionHandler
	}
	encoded, err := json.Marshal(struct {
		Contract string                   `json:"contract"`
		Version  int                      `json:"version"`
		Findings []review.RecordedFinding `json:"findings"`
	}{"da-yu/recorded-candidates-handler", 1, findings})
	if err != nil {
		return nil, ErrInvalidDiscussionHandler
	}
	digest := sha256.Sum256(encoded)
	return &RecordedCandidateHandler{identity: hex.EncodeToString(digest[:]), store: store, clock: clock, recheck: slices.Clone(findings)}, nil
}

func (h *RecordedCandidateHandler) HandlerIdentity() string {
	if h == nil {
		return ""
	}
	return h.identity
}
func (h *RecordedCandidateHandler) Kind() controlplane.TaskKind {
	if h == nil {
		return 0
	}
	return controlplane.TaskGenerateCandidates
}

// Execute reads the context task's generation input and records the saved
// finding, or the saved findings of a recheck run that it admits (see
// review.RecordedCandidates), as a host-origin candidate batch. A finding
// whose lines no source of the context holds, or a recheck run that admits
// none, fails the task as invalid input.
func (h *RecordedCandidateHandler) Execute(ctx context.Context, task controlplane.TaskExecutionRequest) controlplane.TaskCompletion {
	if nilInterface(ctx) || h == nil || task.Validate() != nil || task.Task().Kind() != controlplane.TaskGenerateCandidates || task.Task().HandlerIdentity() != h.identity {
		return generationFailure(controlplane.RunFailureInvalidInput)
	}
	if ctx.Err() != nil {
		return generationFailure(controlplane.RunFailureCanceled)
	}
	at := h.clock.Now().UTC()
	if at.UnixMilli() <= 0 || at.After(task.Lease().ExpiresAt()) {
		return generationFailure(controlplane.RunFailureCanceled)
	}
	dependency, exists := task.DependencyOutput("context")
	if !exists || !dependency.Available() {
		return generationFailure(controlplane.RunFailureInvalidInput)
	}
	inputArtifact, contextArtifact, input, failure := readDiscussionGenerationInput(ctx, h.store, task.Plan().Scope(), dependency.OutputIdentity(), at)
	if failure != 0 {
		return generationFailure(failure)
	}
	var candidates review.CandidateBatch
	var admitted []int
	var err error
	if h.recheck != nil {
		candidates, admitted, err = review.RecordedCandidates(contextArtifact.Payload(), input.Snapshot(), input.EvidenceItems(), h.recheck)
	} else {
		candidates, err = review.RecordedCandidateBatch(contextArtifact.Payload(), input.Snapshot(), input.EvidenceItems(), h.finding)
	}
	if err != nil {
		return generationFailure(controlplane.RunFailureInvalidInput)
	}
	encoded, err := review.EncodeCandidateBatch(candidates)
	if err != nil {
		return generationFailure(controlplane.RunFailureInternal)
	}
	payload, err := json.Marshal(recordedCandidateWire{Contract: recordedCandidateContract, SchemaVersion: 1, InputArtifactIdentity: inputArtifact.Identity(), ContextArtifactIdentity: contextArtifact.Identity(), CandidateBatch: encoded, Admitted: admitted})
	if err != nil {
		return generationFailure(controlplane.RunFailureResourceLimit)
	}
	provenance := []string{inputArtifact.Identity(), contextArtifact.Identity(), candidates.Identity()}
	sort.Strings(provenance)
	output, err := artifact.New(task.Plan().Scope(), artifact.KindCandidateBatch, "application/json", contextArtifact.Classification(), artifact.OriginHost, contextArtifact.Protection(), provenance, payload, at, contextArtifact.ExpiresAt())
	if err != nil {
		return generationFailure(controlplane.RunFailureResourceLimit)
	}
	if _, err := h.store.Put(ctx, output, at); err != nil {
		return generationFailure(generationStoreWriteFailure(ctx, err))
	}
	completion, err := controlplane.NewTaskSuccess(output.Identity())
	if err != nil {
		return generationFailure(controlplane.RunFailureInternal)
	}
	return completion
}
func (h *RecordedCandidateHandler) String() string { return "recorded candidate task handler" }
func (h *RecordedCandidateHandler) GoString() string {
	return "model.RecordedCandidateHandler{<redacted>}"
}
func (h *RecordedCandidateHandler) Format(state fmt.State, verb rune) {
	writeModelRedacted(state, verb, "recorded candidate task handler", "model.RecordedCandidateHandler{<redacted>}")
}

const (
	recordedCandidateContract = "da-yu/recorded-candidate"
	discussionResultContract  = "da-yu/finding-discussion-result"
	recheckResultContract     = "da-yu/finding-recheck-result"
)

// recordedCandidateWire is a recorded candidate batch; Admitted, for a
// recheck run, holds the index of each candidate's saved finding.
type recordedCandidateWire struct {
	Contract                string          `json:"contract"`
	SchemaVersion           int             `json:"schema_version"`
	InputArtifactIdentity   string          `json:"input_artifact_identity"`
	ContextArtifactIdentity string          `json:"context_artifact_identity"`
	CandidateBatch          json.RawMessage `json:"candidate_batch"`
	Admitted                []int           `json:"admitted,omitempty"`
}

// readDiscussionGenerationInput reads a context task's generation input and
// its context, checked as the generation handler checks them.
func readDiscussionGenerationInput(ctx context.Context, store artifact.Store, scope audit.ReviewScope, identity string, at time.Time) (artifact.Artifact, artifact.Artifact, GenerationInput, controlplane.RunFailure) {
	inputArtifact, err := store.Get(ctx, scope, identity, at)
	if err != nil {
		return artifact.Artifact{}, artifact.Artifact{}, GenerationInput{}, generationStoreReadFailure(ctx, err)
	}
	if inputArtifact.Kind() != artifact.KindTaskInput || inputArtifact.MediaType() != "application/json" || inputArtifact.Origin() != artifact.OriginHost {
		return artifact.Artifact{}, artifact.Artifact{}, GenerationInput{}, controlplane.RunFailureInvalidInput
	}
	input, err := ParseGenerationInput(inputArtifact.Payload())
	if err != nil || !input.IsSanitized() || input.ReviewScopeIdentity() != scope.Identity() ||
		!hasProvenance(inputArtifact.Provenance(), input.ContextArtifactIdentity()) || !hasProvenance(inputArtifact.Provenance(), input.Authorization().Identity()) {
		return artifact.Artifact{}, artifact.Artifact{}, GenerationInput{}, controlplane.RunFailureInvalidInput
	}
	contextArtifact, err := store.Get(ctx, scope, input.ContextArtifactIdentity(), at)
	if err != nil {
		return artifact.Artifact{}, artifact.Artifact{}, GenerationInput{}, generationStoreReadFailure(ctx, err)
	}
	if contextArtifact.Kind() != artifact.KindContextPacket || contextArtifact.MediaType() != "application/json" || contextArtifact.Origin() != artifact.OriginHost ||
		contextArtifact.Classification() != inputArtifact.Classification() || contextArtifact.Protection() != inputArtifact.Protection() ||
		review.ValidateContextPacketRequest(contextArtifact.Payload(), input.ContextIdentity(), scope.Identity(), input.MemoryScopeIdentity(), input.MemoryIdentity(), input.Snapshot(), input.EvidenceItems()) != nil ||
		!contextOutputSchemaMatches(input, contextArtifact.Payload()) {
		return artifact.Artifact{}, artifact.Artifact{}, GenerationInput{}, controlplane.RunFailureInvalidInput
	}
	return inputArtifact, contextArtifact, input, 0
}

// DiscussionHandler sends the checker one finding discussion request and
// records its verdict and answer, or for a recheck run one verification
// request of the recorded candidates and records its verdicts.
type DiscussionHandler struct {
	identity          string
	store             artifact.Store
	catalog           gateway.RouteDispatcherCatalog
	ledger            audit.Ledger
	authorizer        DiscussionAuthorizer
	clock             artifact.Clock
	sanitizer         review.VerificationRequestSanitizer
	sanitizerIdentity string
	expected          review.ScannerBinaryDigests
	discussion        review.Discussion
	finders           []gateway.RecordedRoute
	wait              routeWait
	answerRejected    AnswerRejectionObserver
	answerRetry       AnswerRetryGate
	// recheck marks a recheck run, which carries no discussion.
	recheck bool
}

// NewDiscussionHandler binds the checker's routing, dispatch, audit and
// storage authority, the verification request sanitizer, the finder routes of
// the review that confirmed the finding, and the turn's discussion.
func NewDiscussionHandler(store artifact.Store, catalog gateway.RouteDispatcherCatalog, ledger audit.Ledger, authorizer DiscussionAuthorizer, clock artifact.Clock, sanitizer review.VerificationRequestSanitizer, finders []gateway.RecordedRoute, discussion review.Discussion) (*DiscussionHandler, error) {
	if discussion.IsZero() {
		return nil, ErrInvalidDiscussionHandler
	}
	return newDiscussionHandler(store, catalog, ledger, authorizer, clock, sanitizer, finders, discussion, false)
}

// NewRecheckHandler is NewDiscussionHandler for a recheck run: its request is
// an ordinary verification request of the recorded candidates, with no
// discussion, and its checker is independent of finders, the routes whose
// models proposed any of them.
func NewRecheckHandler(store artifact.Store, catalog gateway.RouteDispatcherCatalog, ledger audit.Ledger, authorizer DiscussionAuthorizer, clock artifact.Clock, sanitizer review.VerificationRequestSanitizer, finders []gateway.RecordedRoute) (*DiscussionHandler, error) {
	return newDiscussionHandler(store, catalog, ledger, authorizer, clock, sanitizer, finders, review.Discussion{}, true)
}

func newDiscussionHandler(store artifact.Store, catalog gateway.RouteDispatcherCatalog, ledger audit.Ledger, authorizer DiscussionAuthorizer, clock artifact.Clock, sanitizer review.VerificationRequestSanitizer, finders []gateway.RecordedRoute, discussion review.Discussion, recheck bool) (*DiscussionHandler, error) {
	if nilInterface(store) || catalog.Validate() != nil || nilInterface(ledger) || nilInterface(authorizer) || !validDigest(authorizer.Identity()) || nilInterface(clock) || nilInterface(sanitizer) || !validDigest(sanitizer.Identity()) || len(finders) == 0 {
		return nil, ErrInvalidDiscussionHandler
	}
	for _, finder := range finders {
		if finder.Validate() != nil {
			return nil, ErrInvalidDiscussionHandler
		}
	}
	h := &DiscussionHandler{store: store, catalog: catalog, ledger: ledger, authorizer: authorizer, clock: clock, sanitizer: sanitizer, sanitizerIdentity: sanitizer.Identity(), expected: sanitizer.ExpectedBinaryDigests(), discussion: discussion, finders: slices.Clone(finders), recheck: recheck}
	h.identity = h.deriveIdentity()
	if h.identity == "" {
		return nil, ErrInvalidDiscussionHandler
	}
	return h, nil
}

// WithAnswerRejectionObserver returns a copy of h that tells observe the class
// of each answer it records as model_output_invalid.
func (h *DiscussionHandler) WithAnswerRejectionObserver(observe AnswerRejectionObserver) *DiscussionHandler {
	copied := *h
	copied.answerRejected = observe
	return &copied
}

// WithAnswerRetry returns a copy of h that sends the request once more when
// its answer was not usable and gate allows the retry's reservation.
func (h *DiscussionHandler) WithAnswerRetry(gate AnswerRetryGate) *DiscussionHandler {
	copied := *h
	copied.answerRetry = gate
	return &copied
}

func (h *DiscussionHandler) deriveIdentity() string {
	finders := make([][]string, len(h.finders))
	for index, finder := range h.finders {
		route := finder.Route
		finders[index] = []string{finder.RecordIdentity, route.Zone().String(), route.ProviderID(), route.AdapterID(), route.ConnectionID(), route.ModelID(), route.ModelVersion()}
	}
	contract, discussion := "da-yu/finding-discussion-handler", h.discussion.Identity()
	if h.recheck {
		contract = "da-yu/finding-recheck-handler"
	} else if discussion == "" {
		return ""
	}
	encoded, err := json.Marshal(struct {
		Contract     string     `json:"contract"`
		Version      int        `json:"version"`
		Catalog      string     `json:"catalog"`
		Authorizer   string     `json:"authorizer"`
		Sanitizer    string     `json:"sanitizer"`
		HelperSHA256 string     `json:"helper_sha256"`
		Finders      [][]string `json:"finders"`
		Discussion   string     `json:"discussion"`
	}{contract, 1, h.catalog.Identity(), h.authorizer.Identity(), h.sanitizerIdentity, h.expected.HelperSHA256, finders, discussion})
	if err != nil || h.recheck != h.discussion.IsZero() {
		return ""
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

func (h *DiscussionHandler) HandlerIdentity() string {
	if h == nil {
		return ""
	}
	return h.identity
}
func (h *DiscussionHandler) Kind() controlplane.TaskKind {
	if h == nil {
		return 0
	}
	return controlplane.TaskVerifyCandidates
}

// Execute builds the discussion request from the recorded candidate and the
// run's context, sanitizes it as every verification request is sanitized,
// sends it on the policy's checker route and records the answer.
func (h *DiscussionHandler) Execute(ctx context.Context, task controlplane.TaskExecutionRequest) controlplane.TaskCompletion {
	if nilInterface(ctx) || h == nil || h.identity == "" || h.identity != h.deriveIdentity() || task.Validate() != nil || task.Task().Kind() != controlplane.TaskVerifyCandidates || task.Task().HandlerIdentity() != h.identity {
		return generationFailure(controlplane.RunFailureInvalidInput)
	}
	if task.Task().MaxAttempts() != 1 {
		return generationFailure(controlplane.RunFailurePolicy)
	}
	if ctx.Err() != nil {
		return generationFailure(controlplane.RunFailureCanceled)
	}
	started := h.clock.Now().UTC()
	if started.UnixMilli() <= 0 || started.After(task.Lease().ExpiresAt()) {
		return generationFailure(controlplane.RunFailureCanceled)
	}
	scope := task.Plan().Scope()
	dependency, exists := task.DependencyOutput("candidates")
	if !exists || !dependency.Available() {
		return generationFailure(controlplane.RunFailureInvalidInput)
	}
	recorded, err := h.store.Get(ctx, scope, dependency.OutputIdentity(), started)
	if err != nil {
		return generationFailure(generationStoreReadFailure(ctx, err))
	}
	wire, err := parseRecordedCandidate(recorded)
	if err != nil {
		return generationFailure(controlplane.RunFailureInvalidInput)
	}
	inputArtifact, contextArtifact, input, failure := readDiscussionGenerationInput(ctx, h.store, scope, wire.InputArtifactIdentity, started)
	if failure != 0 {
		return generationFailure(failure)
	}
	candidates, err := review.ParseEncodedCandidateBatch(wire.CandidateBatch)
	if err != nil || wire.ContextArtifactIdentity != contextArtifact.Identity() || !hasProvenance(recorded.Provenance(), inputArtifact.Identity()) || !hasProvenance(recorded.Provenance(), candidates.Identity()) ||
		candidates.SnapshotIdentity() != input.Snapshot().Identity() || !review.CandidateBatchMatchesContext(contextArtifact.Payload(), candidates) ||
		h.recheck != (wire.Admitted != nil) || h.recheck && !validAdmitted(wire.Admitted, len(candidates.Findings())) {
		return generationFailure(controlplane.RunFailureInvalidInput)
	}
	var requestContext review.VerificationRequestContext
	if h.recheck {
		requestContext, err = review.NewVerificationRequestContext(contextArtifact.Payload(), input.ContextIdentity(), scope.Identity(), input.MemoryScopeIdentity(), input.MemoryIdentity(), input.Snapshot(), input.EvidenceItems(), candidates)
	} else {
		requestContext, err = review.NewDiscussionRequestContext(contextArtifact.Payload(), input.ContextIdentity(), scope.Identity(), input.MemoryScopeIdentity(), input.MemoryIdentity(), input.Snapshot(), input.EvidenceItems(), candidates, h.discussion)
	}
	if err != nil {
		return generationFailure(controlplane.RunFailureInvalidInput)
	}
	raw, err := requestContext.ProviderRequest()
	if err != nil {
		return generationFailure(controlplane.RunFailureInvalidInput)
	}
	rawProvenance := []string{recorded.Identity(), inputArtifact.Identity(), contextArtifact.Identity()}
	sort.Strings(rawProvenance)
	rawArtifact, err := artifact.New(scope, artifact.KindContextPacket, "application/json", contextArtifact.Classification(), artifact.OriginHost, contextArtifact.Protection(), rawProvenance, raw.Payload(), started, contextArtifact.ExpiresAt())
	if err != nil {
		return generationFailure(controlplane.RunFailureResourceLimit)
	}
	sanitized, receipt, sanitizeErr := h.sanitizer.SanitizeVerification(ctx, raw, scope.Identity())
	if sanitizeErr != nil {
		if ctx.Err() != nil {
			return generationFailure(controlplane.RunFailureCanceled)
		}
		switch review.SanitizedEgressFailure(sanitizeErr) {
		case secretscan.FailureResourceLimit:
			return generationFailure(controlplane.RunFailureResourceLimit)
		case secretscan.FailureCanceled:
			return generationFailure(controlplane.RunFailureCanceled)
		case secretscan.FailureInvalidInput:
			return generationFailure(controlplane.RunFailureInvalidInput)
		default:
			return generationFailure(controlplane.RunFailurePolicy)
		}
	}
	requestArtifact, receiptArtifact, err := review.NewSanitizedEgressArtifacts(rawArtifact, sanitized, receipt, h.expected, started)
	if err != nil {
		return generationFailure(controlplane.RunFailureInvalidInput)
	}
	for _, value := range []artifact.Artifact{rawArtifact, requestArtifact, receiptArtifact} {
		if _, err := h.store.Put(ctx, value, started); err != nil {
			return generationFailure(generationStoreWriteFailure(ctx, err))
		}
	}
	dispatchRequest, err := sanitized.ProviderRequest()
	if err != nil {
		return generationFailure(controlplane.RunFailureInvalidInput)
	}
	proof, err := newRawRequestDispatchProof(rawArtifact, requestArtifact, receiptArtifact, h.expected)
	if err != nil {
		return generationFailure(controlplane.RunFailureInvalidInput)
	}
	if proof, err = bindSanitizedDispatchProofScope(proof, scope); err != nil {
		return generationFailure(controlplane.RunFailureInvalidInput)
	}
	authorization, err := h.authorizer.AuthorizeDiscussion(ctx, scope, dispatchRequest, input.Authorization(), h.finders)
	if err != nil {
		if errors.Is(err, ErrVerificationAuthorizationUnavailable) {
			return generationFailure(controlplane.RunFailureTransient)
		}
		return generationFailure(controlplane.RunFailurePolicy)
	}
	if authorization.Validate() != nil || authorization.RequestIdentity() != dispatchRequest.Identity() || authorization.ReviewScopeIdentity() != scope.Identity() {
		return generationFailure(controlplane.RunFailurePolicy)
	}
	send := func(ctx context.Context, authorization gateway.RouteAttemptAuthorization) (gateway.RouteDispatchResult, error) {
		return dispatchAuthorizedSanitizedRouteFromCatalog(ctx, h.catalog, authorization, dispatchRequest, proof)
	}
	var verification review.VerificationBatch
	var answer string
	parse := func(attempt routeAttempt) error {
		var err error
		if h.recheck {
			verification, err = review.ParseContextVerificationBatch(attempt.result.Response(), candidates, requestContext)
			return err
		}
		verification, answer, err = review.ParseDiscussionAnswer(attempt.result.Response(), candidates, requestContext)
		return err
	}
	attempt, failed, settled := settleAnswer(ctx, task, h.ledger, h.clock, h.wait, h.answerRetry, authorization, started, send, parse, h.answerRejected)
	if !settled {
		return failed
	}
	encodedVerification, err := review.EncodeVerificationBatch(verification)
	if err != nil {
		return generationFailure(controlplane.RunFailureInternal)
	}
	var payload []byte
	if h.recheck {
		payload, err = json.Marshal(recheckResultWire{Contract: recheckResultContract, SchemaVersion: 1, CandidatesArtifactIdentity: recorded.Identity(), RequestContextIdentity: requestContext.Identity(), DispatchRequestIdentity: dispatchRequest.Identity(), EgressReceiptArtifactIdentity: receiptArtifact.Identity(), RouteRecordIdentity: attempt.authorization.RouteRecordIdentity(), Admitted: wire.Admitted, Verification: encodedVerification})
	} else {
		payload, err = json.Marshal(discussionResultWire{Contract: discussionResultContract, SchemaVersion: 1, CandidatesArtifactIdentity: recorded.Identity(), RequestContextIdentity: requestContext.Identity(), DispatchRequestIdentity: dispatchRequest.Identity(), EgressReceiptArtifactIdentity: receiptArtifact.Identity(), RouteRecordIdentity: attempt.authorization.RouteRecordIdentity(), Verification: encodedVerification, Answer: answer})
	}
	if err != nil || len(payload) > maximumDiscussionResultBytes {
		return generationFailure(controlplane.RunFailureResourceLimit)
	}
	provenance := []string{recorded.Identity(), rawArtifact.Identity(), requestArtifact.Identity(), receiptArtifact.Identity(), dispatchRequest.Identity(), verification.Identity(), attempt.authorization.Identity(), attempt.outcome.Identity(), attempt.reconciliation.Identity()}
	if attempt.authorization.Identity() != authorization.Identity() {
		provenance = append(provenance, authorization.Identity())
	}
	sort.Strings(provenance)
	output, err := artifact.New(scope, artifact.KindVerificationBatch, "application/json", contextArtifact.Classification(), artifact.OriginIndependentVerifier, contextArtifact.Protection(), provenance, payload, attempt.finished, contextArtifact.ExpiresAt())
	if err != nil {
		return generationFailure(controlplane.RunFailureResourceLimit)
	}
	if _, err := h.store.Put(ctx, output, attempt.finished); err != nil {
		return generationFailure(generationStoreWriteFailure(ctx, err))
	}
	completion, err := controlplane.NewTaskSuccess(output.Identity())
	if err != nil {
		return generationFailure(controlplane.RunFailureInternal)
	}
	return completion
}
func (h *DiscussionHandler) String() string   { return "finding discussion task handler" }
func (h *DiscussionHandler) GoString() string { return "model.DiscussionHandler{<redacted>}" }
func (h *DiscussionHandler) Format(state fmt.State, verb rune) {
	writeModelRedacted(state, verb, "finding discussion task handler", "model.DiscussionHandler{<redacted>}")
}

// newRawRequestDispatchProof is the sanitized dispatch proof of a discussion
// or check authoring request: its raw request, kept as a host context packet
// artifact, and the sanitized request and receipt made from it.
func newRawRequestDispatchProof(raw, requestArtifact, receiptArtifact artifact.Artifact, expected review.ScannerBinaryDigests) (SanitizedDispatchProof, error) {
	if review.ValidateSanitizedEgressArtifacts(raw, requestArtifact, receiptArtifact, expected) != nil {
		return SanitizedDispatchProof{}, errInvalidSanitizedDispatchProof
	}
	return sanitizedProofFromArtifacts(sanitizedDispatchVerification, requestArtifact, receiptArtifact)
}

func parseRecordedCandidate(value artifact.Artifact) (recordedCandidateWire, error) {
	if value.Validate() != nil || value.Kind() != artifact.KindCandidateBatch || value.MediaType() != "application/json" || value.Origin() != artifact.OriginHost {
		return recordedCandidateWire{}, ErrInvalidDiscussionResult
	}
	var wire recordedCandidateWire
	if err := decodeExactJSON(value.Payload(), &wire); err != nil || wire.Contract != recordedCandidateContract || wire.SchemaVersion != 1 {
		return recordedCandidateWire{}, ErrInvalidDiscussionResult
	}
	return wire, nil
}

type discussionResultWire struct {
	Contract                      string          `json:"contract"`
	SchemaVersion                 int             `json:"schema_version"`
	CandidatesArtifactIdentity    string          `json:"candidates_artifact_identity"`
	RequestContextIdentity        string          `json:"request_context_identity"`
	DispatchRequestIdentity       string          `json:"dispatch_request_identity"`
	EgressReceiptArtifactIdentity string          `json:"egress_receipt_artifact_identity"`
	RouteRecordIdentity           string          `json:"route_record_identity"`
	Verification                  json.RawMessage `json:"verification"`
	Answer                        string          `json:"answer"`
}

// DiscussionAnswer is the checker's reply in a finding discussion: its
// verdict on the finding, the verdict's rationale, and the answer to the
// person's message. Rationale and Answer are model text.
type DiscussionAnswer struct {
	Outcome   review.VerificationOutcome
	Rationale string
	Answer    string
}

// ParseDiscussionResultArtifact reads a discussion handler's output.
func ParseDiscussionResultArtifact(value artifact.Artifact) (DiscussionAnswer, error) {
	if value.Validate() != nil || value.Kind() != artifact.KindVerificationBatch || value.MediaType() != "application/json" || value.Origin() != artifact.OriginIndependentVerifier || len(value.Payload()) > maximumDiscussionResultBytes {
		return DiscussionAnswer{}, ErrInvalidDiscussionResult
	}
	var wire discussionResultWire
	if err := decodeExactJSON(value.Payload(), &wire); err != nil || wire.Contract != discussionResultContract || wire.SchemaVersion != 1 || !hasProvenance(value.Provenance(), wire.CandidatesArtifactIdentity) || !hasProvenance(value.Provenance(), wire.EgressReceiptArtifactIdentity) {
		return DiscussionAnswer{}, ErrInvalidDiscussionResult
	}
	verification, err := review.ParseEncodedVerificationBatch(wire.Verification)
	results := verification.Results()
	if err != nil || len(results) != 1 || !hasProvenance(value.Provenance(), verification.Identity()) {
		return DiscussionAnswer{}, ErrInvalidDiscussionResult
	}
	if !review.ValidDiscussionAnswer(wire.Answer) {
		return DiscussionAnswer{}, ErrInvalidDiscussionResult
	}
	return DiscussionAnswer{Outcome: results[0].Outcome(), Rationale: results[0].Rationale(), Answer: wire.Answer}, nil
}

type recheckResultWire struct {
	Contract                      string          `json:"contract"`
	SchemaVersion                 int             `json:"schema_version"`
	CandidatesArtifactIdentity    string          `json:"candidates_artifact_identity"`
	RequestContextIdentity        string          `json:"request_context_identity"`
	DispatchRequestIdentity       string          `json:"dispatch_request_identity"`
	EgressReceiptArtifactIdentity string          `json:"egress_receipt_artifact_identity"`
	RouteRecordIdentity           string          `json:"route_record_identity"`
	Admitted                      []int           `json:"admitted"`
	Verification                  json.RawMessage `json:"verification"`
}

// ParseRecheckResultArtifact reads a recheck handler's output: the index of
// each admitted saved finding and the checker's outcome for it, in the same
// order.
func ParseRecheckResultArtifact(value artifact.Artifact) ([]int, []review.VerificationOutcome, error) {
	if value.Validate() != nil || value.Kind() != artifact.KindVerificationBatch || value.MediaType() != "application/json" || value.Origin() != artifact.OriginIndependentVerifier || len(value.Payload()) > maximumDiscussionResultBytes {
		return nil, nil, ErrInvalidDiscussionResult
	}
	var wire recheckResultWire
	if err := decodeExactJSON(value.Payload(), &wire); err != nil || wire.Contract != recheckResultContract || wire.SchemaVersion != 1 || !hasProvenance(value.Provenance(), wire.CandidatesArtifactIdentity) || !hasProvenance(value.Provenance(), wire.EgressReceiptArtifactIdentity) {
		return nil, nil, ErrInvalidDiscussionResult
	}
	verification, err := review.ParseEncodedVerificationBatch(wire.Verification)
	results := verification.Results()
	if err != nil || !validAdmitted(wire.Admitted, len(results)) || !hasProvenance(value.Provenance(), verification.Identity()) {
		return nil, nil, ErrInvalidDiscussionResult
	}
	outcomes := make([]review.VerificationOutcome, len(results))
	for index, result := range results {
		outcomes[index] = result.Outcome()
	}
	return wire.Admitted, outcomes, nil
}

// validAdmitted checks the indexes of count admitted saved findings: rising,
// from 0, and below review.MaxRecordedCandidates.
func validAdmitted(admitted []int, count int) bool {
	if count == 0 || len(admitted) != count {
		return false
	}
	for index, value := range admitted {
		if value < 0 || value >= review.MaxRecordedCandidates || index > 0 && value <= admitted[index-1] {
			return false
		}
	}
	return true
}

// decodeExactJSON decodes one canonical JSON object with no unknown fields.
func decodeExactJSON(payload []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return ErrInvalidDiscussionResult
	}
	canonical, err := json.Marshal(value)
	if err != nil || !bytes.Equal(canonical, payload) {
		return ErrInvalidDiscussionResult
	}
	return nil
}

var (
	_ controlplane.TaskHandler = (*RecordedCandidateHandler)(nil)
	_ controlplane.TaskHandler = (*DiscussionHandler)(nil)
)
