package model

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/audit"
	"github.com/georgejieh/open-trestle/controlplane"
	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/provider"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/internal/testsupport"
)

// sequenceDispatcher answers its calls with results in order, and keeps the
// payload of each request.
type sequenceDispatcher struct {
	adapterID string
	results   []gateway.RouteDispatchResult
	payloads  [][]byte
}

func (d *sequenceDispatcher) AdapterID() string             { return d.adapterID }
func (d *sequenceDispatcher) ConfigurationIdentity() string { return strings.Repeat("a", 64) }
func (d *sequenceDispatcher) DispatchRoute(_ context.Context, request gateway.RouteDispatchRequest) gateway.RouteDispatchResult {
	return d.record(request)
}
func (d *sequenceDispatcher) DispatchSanitizedRoute(_ context.Context, request gateway.RouteDispatchRequest, _ SanitizedDispatchProof) gateway.RouteDispatchResult {
	return d.record(request)
}
func (d *sequenceDispatcher) record(request gateway.RouteDispatchRequest) gateway.RouteDispatchResult {
	d.payloads = append(d.payloads, request.Request().Payload())
	return d.results[min(len(d.payloads), len(d.results))-1]
}

// checkAuthorizer authorizes each check authoring request on the
// verification's route and records its selection, or refuses it with err.
type checkAuthorizer struct {
	t      *testing.T
	ledger audit.Ledger
	err    error
	calls  int
}

func (a *checkAuthorizer) AuthorizeCheckAuthoring(_ context.Context, scope audit.ReviewScope, request provider.Request, _, verification gateway.RouteAttemptAuthorization) (gateway.RouteAttemptAuthorization, error) {
	a.calls++
	if a.err != nil {
		return gateway.RouteAttemptAuthorization{}, a.err
	}
	authorization := routeAuthorization(a.t, scope, request, "verifier-provider", "test-verifier", "primary/verifier", "verifier-model", "1", strings.Repeat("d", 64), verification.RouteRecordIdentity())
	appendSelectionEvent(a.t, a.ledger, scope, authorization, time.UnixMilli(220))
	return authorization, nil
}

// writtenChecks is what one CheckWriter.Write call returned.
type writtenChecks struct {
	checks    []review.AuthoredCheck
	unwritten []review.UnwrittenCheck
}

// writeChecksAfterVerification runs the verifier of the completed generation
// fixture, which finds one problem in src/main.go, then asks a CheckWriter in
// go_test through authorizer for a check of that finding; the checker
// answers the check authoring request with answer. It returns the stored
// verification, read again after the checks, the dispatcher, the run's ledger
// events and what Write returned.
func writeChecksAfterVerification(t *testing.T, authorizer *checkAuthorizer, answer gateway.RouteDispatchResult) (VerificationResult, *sequenceDispatcher, []audit.Event, writtenChecks) {
	t.Helper()
	scope, store, ledger, contextArtifact, inputArtifact, generationArtifact, generation := completedGenerationFixture(t)
	verificationContext := generationContextForResult(t, contextArtifact, inputArtifact, generation)
	rawVerificationRequest, _ := verificationContext.ProviderRequest()
	sanitizer := testsupport.NewCleanVerificationSanitizer()
	sanitizedVerification, _, err := sanitizer.SanitizeVerification(context.Background(), rawVerificationRequest, scope.Identity())
	if err != nil {
		t.Fatal(err)
	}
	verificationRequest, err := sanitizedVerification.ProviderRequest()
	if err != nil {
		t.Fatal(err)
	}
	verificationAuthorization := routeAuthorization(t, scope, verificationRequest, "verifier-provider", "test-verifier", "primary/verifier", "verifier-model", "1", strings.Repeat("e", 64), strings.Repeat("f", 64))
	policy, _ := gateway.NewRouteIndependencePolicy(gateway.RouteIndependenceDistinctProvider)
	authority, err := NewVerificationAuthority(verificationRequest, generation.RouteExecution(), verificationAuthorization, policy)
	if err != nil {
		t.Fatal(err)
	}
	appendSelectionEvent(t, ledger, scope, verificationAuthorization, time.UnixMilli(210))
	authorizer.t, authorizer.ledger = t, ledger
	dispatcher := &sequenceDispatcher{adapterID: "test-verifier", results: []gateway.RouteDispatchResult{verificationProviderResult(t, generation.Candidates()), answer}}
	catalog, _ := gateway.NewRouteDispatcherCatalog([]gateway.RouteDispatcher{dispatcher})
	handler, err := NewVerificationHandler(store, catalog, ledger, &fixedVerificationAuthorizer{identity: strings.Repeat("a", 64), authority: authority}, fixedClock{at: time.UnixMilli(220)}, sanitizer)
	if err != nil {
		t.Fatal(err)
	}
	completion := handler.Execute(context.Background(), verificationTaskRequest(t, scope, generationArtifact.Identity(), handler.HandlerIdentity()))
	if completion.Status() != controlplane.TaskCompletionSucceeded {
		t.Fatalf("completion=%#v", completion)
	}
	output, err := store.Get(context.Background(), scope, completion.OutputIdentity(), time.UnixMilli(222))
	if err != nil {
		t.Fatal(err)
	}
	before, err := ParseStoredVerificationResultArtifact(context.Background(), store, time.UnixMilli(222), output, generationArtifact, inputArtifact, contextArtifact)
	if err != nil {
		t.Fatal(err)
	}
	writer, err := NewCheckWriter(store, catalog, ledger, authorizer, fixedClock{at: time.UnixMilli(222)}, sanitizer, []string{review.TestFrameworkGo})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := writer.Write(context.Background(), scope, 1000, output, generationArtifact, inputArtifact, contextArtifact, []string{strings.Repeat("d", 64)}); err == nil || len(dispatcher.payloads) != 1 {
		t.Fatal("a check was asked for a finding the verification did not verify")
	}
	var written writtenChecks
	if written.checks, written.unwritten, err = writer.Write(context.Background(), scope, 1000, output, generationArtifact, inputArtifact, contextArtifact, []string{before.VerifiedFindings().Findings()[0].Identity()}); err != nil {
		t.Fatal(err)
	}
	after, err := ParseStoredVerificationResultArtifact(context.Background(), store, time.UnixMilli(223), output, generationArtifact, inputArtifact, contextArtifact)
	if err != nil || after.Identity() != before.Identity() || len(after.VerifiedFindings().Findings()) != 1 || after.Verification().Results()[0].Outcome() != review.VerificationVerified {
		t.Fatalf("the verification did not stand: %v", err)
	}
	events, err := ledger.Read(context.Background(), scope, 0, 40)
	if err != nil {
		t.Fatal(err)
	}
	return after, dispatcher, events, written
}

// A check authoring request over the context ceiling of the checker's route
// is refused before anything is claimed or sent; the finding stays verified
// and the check is reported as not written, and why.
func TestCheckAuthoringOverTheCeilingLeavesTheFindingVerified(t *testing.T) {
	shortfall := &gateway.RouteContextShortfall{EstimatedInputTokens: 70000, MaxOutputTokens: 100, RequiredTokens: 70100, DeclaredContextTokens: 64100}
	authorizer := &checkAuthorizer{err: fmt.Errorf("%w: %w", ErrInvalidVerificationAuthority, shortfall)}
	result, dispatcher, events, written := writeChecksAfterVerification(t, authorizer, gateway.RouteDispatchResult{})
	finding := result.VerifiedFindings().Findings()[0]
	if authorizer.calls != 1 || len(dispatcher.payloads) != 1 || len(events) != 8 {
		t.Fatalf("authorizer calls %d, dispatches %d, events %d", authorizer.calls, len(dispatcher.payloads), len(events))
	}
	if written.checks != nil || len(written.unwritten) != 1 || written.unwritten[0] != (review.UnwrittenCheck{FindingIdentity: finding.Identity(), Reason: review.CheckOverCeiling, Discarded: true}) {
		t.Fatalf("written %+v", written)
	}
}

// Every check authoring answer leaves the stored verification as it was. The
// request is a check_authoring request of its own on the verification's
// route, with its own selection, claim, completion and settlement.
func TestCheckAuthoringAnswersNeverChangeTheVerification(t *testing.T) {
	failed, err := gateway.NewFailedRouteDispatchResult(gateway.RouteFailurePolicyDenied, gateway.RouteReplayNotDispatched, provider.NewUnknownRouteTokenUsage(), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		answer gateway.RouteDispatchResult
		check  bool
		reason string
	}{
		{"test", providerDocumentResult(t, `{"schema_version":1,"framework":"go_test","content":"package main\n"}`), true, ""},
		{"no test possible", providerDocumentResult(t, `{"schema_version":1,"framework":"none","content":""}`), false, review.CheckNotPossible},
		{"not a test", providerDocumentResult(t, `{"schema_version":1,"verdicts":[]}`), false, review.CheckInvalidAnswer},
		{"no answer", failed, false, review.CheckNoAnswer},
	} {
		t.Run(test.name, func(t *testing.T) {
			authorizer := &checkAuthorizer{}
			result, dispatcher, events, written := writeChecksAfterVerification(t, authorizer, test.answer)
			finding := result.VerifiedFindings().Findings()[0]
			if authorizer.calls != 1 || len(dispatcher.payloads) != 2 || len(events) != 12 || events[8].Kind() != audit.EventRouteSelected || events[11].Kind() != audit.EventRouteCostReconciled {
				t.Fatalf("authorizer calls %d, dispatches %d, events %d", authorizer.calls, len(dispatcher.payloads), len(events))
			}
			sent, err := provider.NewRequest(provider.CapabilityReviewV1, "application/json", dispatcher.payloads[1])
			if err != nil {
				t.Fatal(err)
			}
			inner, err := review.SanitizedVerificationPayload(sent, result.VerificationContext().ReviewScopeIdentity())
			if err != nil || !bytes.Contains(inner, []byte(`"task":"check_authoring"`)) || bytes.Contains(inner, []byte(`"memory"`)) || bytes.Contains(inner, []byte(`"candidates"`)) {
				t.Fatalf("the second request is not a check authoring request: %v", err)
			}
			if test.check {
				if written.unwritten != nil || len(written.checks) != 1 || written.checks[0] != (review.AuthoredCheck{FindingIdentity: finding.Identity(), Path: "src/main.go", Framework: review.TestFrameworkGo, Content: "package main\n"}) {
					t.Fatalf("written %+v", written)
				}
				return
			}
			if written.checks != nil || len(written.unwritten) != 1 || written.unwritten[0] != (review.UnwrittenCheck{FindingIdentity: finding.Identity(), Reason: test.reason, Discarded: test.reason != review.CheckNotPossible}) {
				t.Fatalf("written %+v", written)
			}
		})
	}
}
