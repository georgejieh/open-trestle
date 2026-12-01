package model

import (
	"context"
	"errors"
	"fmt"

	"github.com/georgejieh/open-trestle/artifact"
	"github.com/georgejieh/open-trestle/audit"
	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/provider"
	"github.com/georgejieh/open-trestle/internal/review"
)

// ErrInvalidCheckWriter identifies incomplete check writer dependencies, or
// a stored verification or a choice of findings it cannot ask checks for.
var ErrInvalidCheckWriter = errors.New("invalid model-written check writer")

// CheckAuthoringAuthorizer selects the route of a check authoring request,
// the route verification was sent on, independent of generation, and
// durably records its selection.
type CheckAuthoringAuthorizer interface {
	AuthorizeCheckAuthoring(ctx context.Context, scope audit.ReviewScope, request provider.Request, generation, verification gateway.RouteAttemptAuthorization) (gateway.RouteAttemptAuthorization, error)
}

// CheckWriter asks the checker of a stored verification for model-written
// checks: for each verified finding the caller chose, a check authoring
// request of its own on the route that verified it. Each request is
// sanitized, authorized, claimed, recorded and settled as a verification
// request is, and none ever changes the stored verification.
type CheckWriter struct {
	store      artifact.Store
	catalog    gateway.RouteDispatcherCatalog
	ledger     audit.Ledger
	authorizer CheckAuthoringAuthorizer
	clock      artifact.Clock
	sanitizer  review.VerificationRequestSanitizer
	expected   review.ScannerBinaryDigests
	frameworks []string
	// wait waits out a rate-limit retry delay; nil waits on a timer.
	wait routeWait
}

// NewCheckWriter binds the routing, dispatch, audit and storage authority of
// a review's checker, its verification request sanitizer, and frameworks,
// the test frameworks whose checks ran on head.
func NewCheckWriter(store artifact.Store, catalog gateway.RouteDispatcherCatalog, ledger audit.Ledger, authorizer CheckAuthoringAuthorizer, clock artifact.Clock, sanitizer review.VerificationRequestSanitizer, frameworks []string) (*CheckWriter, error) {
	sorted, err := review.CheckFrameworks(frameworks)
	if err != nil || nilInterface(store) || catalog.Validate() != nil || nilInterface(ledger) || nilInterface(authorizer) || nilInterface(clock) || nilInterface(sanitizer) || !validDigest(sanitizer.Identity()) {
		return nil, ErrInvalidCheckWriter
	}
	return &CheckWriter{store: store, catalog: catalog, ledger: ledger, authorizer: authorizer, clock: clock, sanitizer: sanitizer, expected: sanitizer.ExpectedBinaryDigests(), frameworks: sorted}, nil
}

// checkAuthoringRun is what the check authoring requests of one stored
// verification share: the scope and retry delay of its run, the generation
// and verification authorizations, and the stored verified finding set.
type checkAuthoringRun struct {
	scope               audit.ReviewScope
	retryDelay          uint32
	generation, checker gateway.RouteAttemptAuthorization
	stored              artifact.Artifact
}

// Write reads the stored verification of a finished run, its verified
// finding set and the generation result, input and context it rests on, and
// asks for a test of each verified finding named by findings, in that order,
// at most review.MaxAuthoredChecks. retryDelayMilliseconds is the
// verification task's rate-limit retry delay. It returns the tests and the
// findings whose test was not written, with why. It fails, before any request
// is sent, only when the stored verification cannot be read or findings
// cannot be asked for.
func (w *CheckWriter) Write(ctx context.Context, scope audit.ReviewScope, retryDelayMilliseconds uint32, verification, generation, input, contextPacket artifact.Artifact, findings []string) ([]review.AuthoredCheck, []review.UnwrittenCheck, error) {
	if w == nil || nilInterface(ctx) || scope.Validate() != nil || verification.Scope().Identity() != scope.Identity() {
		return nil, nil, ErrInvalidCheckWriter
	}
	stored, err := ParseStoredVerificationResultArtifact(ctx, w.store, w.clock.Now().UTC(), verification, generation, input, contextPacket)
	if err != nil {
		return nil, nil, ErrInvalidCheckWriter
	}
	generationResult, err := ParseGenerationResultArtifact(generation, input, contextPacket)
	if err != nil {
		return nil, nil, ErrInvalidCheckWriter
	}
	requests, unwritten, err := review.CheckAuthoringRequests(stored.VerificationContext(), stored.VerifiedFindings(), w.frameworks, findings)
	if err != nil {
		return nil, nil, ErrInvalidCheckWriter
	}
	run := checkAuthoringRun{scope: scope, retryDelay: retryDelayMilliseconds, generation: generationResult.RouteExecution().Authorization(), checker: stored.RouteExecution().Authorization(), stored: verification}
	var checks []review.AuthoredCheck
	for _, request := range requests {
		check, reason := w.writeCheck(ctx, run, request)
		if reason != "" {
			unwritten = append(unwritten, review.UnwrittenCheck{FindingIdentity: request.FindingIdentity(), Reason: reason, Discarded: reason != review.CheckNotPossible})
			continue
		}
		checks = append(checks, check)
	}
	return checks, unwritten, nil
}

// writeCheck sanitizes one check authoring request as every verification
// request is sanitized, sends it on the verification's route under its own
// authorization, claim, dispatch record and cost settlement, and reads the
// test. It returns why no test was written instead when any step fails.
func (w *CheckWriter) writeCheck(ctx context.Context, run checkAuthoringRun, request review.CheckAuthoringRequestContext) (review.AuthoredCheck, string) {
	started := w.clock.Now().UTC()
	if ctx.Err() != nil || started.UnixMilli() <= 0 {
		return review.AuthoredCheck{}, review.CheckRefused
	}
	raw, err := request.ProviderRequest()
	if err != nil {
		return review.AuthoredCheck{}, review.CheckRefused
	}
	rawArtifact, err := artifact.New(run.scope, artifact.KindContextPacket, "application/json", run.stored.Classification(), artifact.OriginHost, run.stored.Protection(), []string{run.stored.Identity()}, raw.Payload(), started, run.stored.ExpiresAt())
	if err != nil {
		return review.AuthoredCheck{}, review.CheckRefused
	}
	sanitized, receipt, err := w.sanitizer.SanitizeVerification(ctx, raw, run.scope.Identity())
	if err != nil {
		return review.AuthoredCheck{}, review.CheckRefused
	}
	requestArtifact, receiptArtifact, err := review.NewSanitizedEgressArtifacts(rawArtifact, sanitized, receipt, w.expected, started)
	if err != nil {
		return review.AuthoredCheck{}, review.CheckRefused
	}
	for _, value := range []artifact.Artifact{rawArtifact, requestArtifact, receiptArtifact} {
		if _, err := w.store.Put(ctx, value, started); err != nil {
			return review.AuthoredCheck{}, review.CheckRefused
		}
	}
	dispatchRequest, err := sanitized.ProviderRequest()
	if err != nil {
		return review.AuthoredCheck{}, review.CheckRefused
	}
	proof, err := newRawRequestDispatchProof(rawArtifact, requestArtifact, receiptArtifact, w.expected)
	if err == nil {
		proof, err = bindSanitizedDispatchProofScope(proof, run.scope)
	}
	if err != nil {
		return review.AuthoredCheck{}, review.CheckRefused
	}
	authorization, err := w.authorizer.AuthorizeCheckAuthoring(ctx, run.scope, dispatchRequest, run.generation, run.checker)
	if _, over := gateway.RouteContextShortfallOf(err); over {
		return review.AuthoredCheck{}, review.CheckOverCeiling
	}
	if err != nil || authorization.Validate() != nil || authorization.RequestIdentity() != dispatchRequest.Identity() || authorization.ReviewScopeIdentity() != run.scope.Identity() || authorization.RouteRecordIdentity() != run.checker.RouteRecordIdentity() {
		return review.AuthoredCheck{}, review.CheckRefused
	}
	send := func(ctx context.Context, authorization gateway.RouteAttemptAuthorization) (gateway.RouteDispatchResult, error) {
		return dispatchAuthorizedSanitizedRouteFromCatalog(ctx, w.catalog, authorization, dispatchRequest, proof)
	}
	attempt, _, settled := settleRoute(ctx, run.scope, run.retryDelay, w.ledger, w.clock, w.wait, authorization, started, send)
	if !settled || attempt.result.Status() == gateway.RouteDispatchFailed {
		return review.AuthoredCheck{}, review.CheckNoAnswer
	}
	check, err := review.ParseCheckAuthoringAnswer(attempt.result.Response(), request)
	switch {
	case errors.Is(err, review.ErrCheckNotPossible):
		return review.AuthoredCheck{}, review.CheckNotPossible
	case err != nil:
		return review.AuthoredCheck{}, review.CheckInvalidAnswer
	}
	return check, ""
}

func (w *CheckWriter) String() string   { return "model-written check writer" }
func (w *CheckWriter) GoString() string { return "model.CheckWriter{<redacted>}" }
func (w *CheckWriter) Format(state fmt.State, verb rune) {
	writeModelRedacted(state, verb, "model-written check writer", "model.CheckWriter{<redacted>}")
}
