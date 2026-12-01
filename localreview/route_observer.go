package localreview

import (
	"context"
	"sync"

	"github.com/georgejieh/open-trestle/controlplane"
	modelhandler "github.com/georgejieh/open-trestle/handlers/model"
	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/provider"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/internal/routehint"
)

// maxObservedRouteUsages bounds the usage records of one run. A direct run
// claims two route attempts and an investigation run at most eight turns.
const maxObservedRouteUsages = 64

// routeFailureObserver records the adapter-classified failure class of each
// failed model dispatch of the session's current run, and the provider-reported
// token usage of every dispatch, with the actual cost its settlement derives
// from that usage, by its authorization identity. It observes only the gateway
// result the adapter already returned; it never changes the result, request,
// or routing, and it records no content.
type routeFailureObserver struct {
	mu        sync.Mutex
	failures  map[gateway.RouteFailureClass]bool
	attempts  map[string]observedAttempt
	estimates map[string]uint64
	// shortfall is the first planning refusal of the run that named a route
	// context shortfall.
	shortfall *gateway.RouteContextShortfall
	// last is the class of the most recent dispatch when it failed after the
	// request was sent, and zero after a success or a failure before sending.
	last gateway.RouteFailureClass
	// lastOpenRouter reports that last came from an OpenRouter route.
	lastOpenRouter bool
	// spend counts the requests that reached a provider and their
	// upper-bound cost.
	spend SpendObservation
	// answerProblem is the class of the last answer a model handler recorded
	// as model_output_invalid.
	answerProblem review.ModelOutputProblem
	// answerRetried reports that a request was sent once more after an
	// answer that was not usable.
	answerRetried bool
	// proposer reports that a discussion's checker route was refused because
	// its model proposed the finding.
	proposer bool
	// requests names the request each dispatched authorization sent, so a
	// retry's attempt is counted in its request's stage.
	requests map[string]string
	// checkWriting names the requests that asked for a model-written check.
	checkWriting map[string]bool
	// progress, when set, is told of each request before it is sent. stage is
	// the kind of the next request, set by its authorizer; retryNext marks the
	// request after an unusable answer as a retry.
	progress  func(ProgressEvent)
	stage     ProgressStage
	retryNext bool
	// tokens is the session's token estimator, corrected from each
	// dispatch's reported usage. A new run keeps it.
	tokens *gateway.TokenEstimator
}

// observeTokens corrects route's token ratio from the usage recorded for an
// authorization's dispatch against reserved, the bytes its reservation
// measured.
func (o *routeFailureObserver) observeTokens(authorization string, route provider.RouteReference, reserved uint32) {
	if attempt, ok := o.dispatchedAttempt(authorization); ok {
		o.tokens.Observe(route, uint64(reserved), attempt.usage)
	}
}

// SpendObservation is what one run's model requests may have cost, for the
// local usage ledger. RequestsSent counts every dispatch outside a ChatGPT
// plan route that may have reached the provider: a success, or a failure
// after the request was sent. Each counts at the actual cost its settlement
// derives from the reported usage, or, when that is unknown, at the cost
// reserved for it. UpperBoundMicroUSD is their sum, saturating, and AllKnown
// reports that no request needed its reservation. It is an estimate at the
// route's declared price, not a bill. Plan holds the dispatches through
// ChatGPT plan routes.
type SpendObservation struct {
	RequestsSent       uint32
	UpperBoundMicroUSD uint64
	AllKnown           bool
	Plan               PlanObservation
}

// PlanObservation is the dispatches of one run through ChatGPT plan routes
// that may have reached OpenAI and the tokens they reported: they have no
// cost. ReasoningTokens is the part of OutputTokens reported as reasoning,
// and UsageKnown reports that every dispatch reported its usage.
type PlanObservation struct {
	RequestsSent                               uint32
	InputTokens, OutputTokens, ReasoningTokens uint64
	UsageKnown                                 bool
}

// recordPlan adds one dispatch through a ChatGPT plan route to the plan
// observation when it may have reached OpenAI. It runs after record, whose
// usage it reuses.
func (o *routeFailureObserver) recordPlan(authorization string, result gateway.RouteDispatchResult) {
	if result.Status() == gateway.RouteDispatchFailed && result.ReplaySafety() == gateway.RouteReplayNotDispatched {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	plan := &o.spend.Plan
	if plan.RequestsSent == 0 {
		plan.UsageKnown = true
	}
	plan.RequestsSent++
	attempt, ok := o.attempts[authorization]
	if !ok || !attempt.usage.IsKnown() {
		plan.UsageKnown = false
		return
	}
	plan.InputTokens += uint64(attempt.usage.InputTokens())
	plan.OutputTokens += uint64(attempt.usage.OutputTokens())
}

// recordReasoning adds the reasoning tokens a plan response reported.
func (o *routeFailureObserver) recordReasoning(tokens uint64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.spend.Plan.ReasoningTokens += tokens
}

// recordSpend adds one dispatch to the plan observation or to the spend.
func (o *routeFailureObserver) recordSpend(authorization gateway.RouteAttemptAuthorization, result gateway.RouteDispatchResult) {
	if authorization.RouteReference().Zone() == provider.ProviderZoneSubscriptionOAuth {
		o.recordPlan(authorization.Identity(), result)
		return
	}
	o.recordSent(authorization.Identity(), authorization.ReservedCostMicroUSD(), result)
}

// recordSent adds one dispatch to the spend when it may have reached the
// provider. It runs after record, whose observed cost it reuses.
func (o *routeFailureObserver) recordSent(authorization string, reservedMicroUSD uint64, result gateway.RouteDispatchResult) {
	if result.Status() == gateway.RouteDispatchFailed && result.ReplaySafety() == gateway.RouteReplayNotDispatched {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.spend.RequestsSent == 0 {
		o.spend.AllKnown = true
	}
	cost := reservedMicroUSD
	if attempt, ok := o.attempts[authorization]; ok && attempt.cost.IsKnown() {
		cost = attempt.cost.TotalCostMicroUSD()
	} else {
		o.spend.AllKnown = false
	}
	o.spend.RequestsSent++
	if o.spend.UpperBoundMicroUSD > ^uint64(0)-cost {
		o.spend.UpperBoundMicroUSD = ^uint64(0)
		return
	}
	o.spend.UpperBoundMicroUSD += cost
}

func (o *routeFailureObserver) spent() SpendObservation {
	if o == nil {
		return SpendObservation{}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.spend
}

// observedAttempt is one dispatch's reported usage and the actual cost that
// gateway.ReconcileAuthorizedRouteAttemptCost settles from it: the same
// provider.CalculateActualRouteCost over the authorization's pricing. estimate
// is the input tokens the session's estimator expected before the dispatch,
// when estimated.
type observedAttempt struct {
	usage     provider.RouteTokenUsage
	cost      provider.RouteActualCost
	estimate  uint64
	estimated bool
}

// recordEstimate keeps the input tokens the session's estimator expects for an
// authorization's request before it is sent: the bytes its reservation
// measured at the route's current ratio.
func (o *routeFailureObserver) recordEstimate(authorization gateway.RouteAttemptAuthorization) {
	estimate := o.tokens.Ratio(authorization.RouteReference()).Estimate(uint64(authorization.CostBudget().EstimatedInputTokens()))
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.estimates == nil {
		o.estimates = map[string]uint64{}
	}
	if len(o.estimates) < maxObservedRouteUsages {
		o.estimates[authorization.Identity()] = estimate
	}
}

func unknownObservedAttempt() observedAttempt {
	return observedAttempt{usage: provider.NewUnknownRouteTokenUsage()}
}

// record keeps the usage of one adapter result for its authorization, priced
// as its settlement prices it. A result the gateway would refuse, or a second
// result for one authorization, records unknown usage rather than a count
// nothing accepted, and usage that cannot be priced has unknown cost.
func (o *routeFailureObserver) record(authorization string, capability provider.Capability, pricing provider.RoutePricing, result gateway.RouteDispatchResult) {
	attempt := unknownObservedAttempt()
	if result.Validate() == nil && result.AuthorizationIdentity() == "" && (result.Status() != gateway.RouteDispatchSucceeded || result.Response().Capability() == capability) {
		attempt.usage = result.Usage()
		if cost, err := provider.CalculateActualRouteCost(pricing, attempt.usage); err == nil {
			attempt.cost = cost
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.last = 0
	if result.Status() == gateway.RouteDispatchFailed {
		if o.failures == nil {
			o.failures = map[gateway.RouteFailureClass]bool{}
		}
		o.failures[result.Failure()] = true
		if result.ReplaySafety() != gateway.RouteReplayNotDispatched {
			o.last = result.Failure()
		}
	}
	if o.attempts == nil {
		o.attempts = map[string]observedAttempt{}
	}
	if _, repeated := o.attempts[authorization]; repeated {
		o.attempts[authorization] = unknownObservedAttempt()
	} else if len(o.attempts) < maxObservedRouteUsages {
		o.attempts[authorization] = attempt
	}
}

// observedTokens sums the usage and estimates of every dispatch the run
// observed.
func (o *routeFailureObserver) observedTokens() TokenCount {
	o.mu.Lock()
	defer o.mu.Unlock()
	var tally tokenTally
	for authorization, attempt := range o.attempts {
		attempt.estimate, attempt.estimated = o.estimates[authorization]
		tally.add(attempt.usage, true, attempt)
	}
	return tally.count()
}

// dispatchedAttempt returns the attempt observed for an authorization, with
// its estimate when one was recorded, and whether an adapter result was
// observed for it at all.
func (o *routeFailureObserver) dispatchedAttempt(authorization string) (observedAttempt, bool) {
	if o == nil {
		return unknownObservedAttempt(), false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	attempt, ok := o.attempts[authorization]
	if !ok {
		attempt = unknownObservedAttempt()
	}
	attempt.estimate, attempt.estimated = o.estimates[authorization]
	return attempt, ok
}

func (o *routeFailureObserver) reset() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.failures = nil
	o.attempts = nil
	o.estimates = nil
	o.shortfall = nil
	o.last = 0
	o.lastOpenRouter = false
	o.spend = SpendObservation{}
	o.answerProblem = ""
	o.answerRetried = false
	o.proposer = false
	o.requests = nil
	o.checkWriting = nil
}

// recordProposer notes a checker route refused because it proposed the
// finding it would check.
func (o *routeFailureObserver) recordProposer() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.proposer = true
}

func (o *routeFailureObserver) checkerProposed() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.proposer
}

// recordAnswerRetry notes that a request was sent once more after an answer
// that was not usable.
func (o *routeFailureObserver) recordAnswerRetry() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.answerRetried = true
	o.retryNext = true
}

func (o *routeFailureObserver) retriedAnswer() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.answerRetried
}

// recordRequest notes the request an authorization dispatched.
func (o *routeFailureObserver) recordRequest(authorization, request string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.requests == nil {
		o.requests = map[string]string{}
	}
	if len(o.requests) < maxObservedRouteUsages {
		o.requests[authorization] = request
	}
}

// requestOf returns the request an authorization dispatched, or "".
func (o *routeFailureObserver) requestOf(authorization string) string {
	if o == nil {
		return ""
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.requests[authorization]
}

// recordCheckWriting notes a request that asks for a model-written check.
func (o *routeFailureObserver) recordCheckWriting(request string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.checkWriting == nil {
		o.checkWriting = map[string]bool{}
	}
	if len(o.checkWriting) < maxObservedRouteUsages {
		o.checkWriting[request] = true
	}
}

// writesCheck reports whether an authorization dispatched a request that
// asks for a model-written check.
func (o *routeFailureObserver) writesCheck(authorization string) bool {
	if o == nil {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.checkWriting[o.requests[authorization]]
}

// lastFailed reports whether the most recent dispatch failed with failure
// after its request was sent.
func (o *routeFailureObserver) lastFailed(failure gateway.RouteFailureClass) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.last == failure
}

// recordAnswerProblem keeps the class of an answer a model handler recorded
// as model_output_invalid.
func (o *routeFailureObserver) recordAnswerProblem(problem review.ModelOutputProblem) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.answerProblem = problem
}

func (o *routeFailureObserver) lastAnswerProblem() review.ModelOutputProblem {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.answerProblem
}

// recordRoute notes whether the dispatch record just saw went to OpenRouter.
// It reads only the authorized route's provider ID.
func (o *routeFailureObserver) recordRoute(route provider.RouteReference) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.lastOpenRouter = o.last != 0 && route.ProviderID() == "openrouter"
}

func (o *routeFailureObserver) saw(failure gateway.RouteFailureClass) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.failures[failure]
}

// providerRefusalRunFailure is the run failure the model handlers record for
// each provider refusal class.
var providerRefusalRunFailure = map[gateway.RouteFailureClass]controlplane.RunFailure{
	gateway.RouteFailurePaymentRequired:  controlplane.RunFailurePolicy,
	gateway.RouteFailureModelUnavailable: controlplane.RunFailurePolicy,
	gateway.RouteFailureModelRetired:     controlplane.RunFailurePolicy,
	gateway.RouteFailureAuthentication:   controlplane.RunFailurePolicy,
	gateway.RouteFailureAuthorization:    controlplane.RunFailurePolicy,
	gateway.RouteFailureRateLimited:      controlplane.RunFailureTransient,
	gateway.RouteFailureInvalidResponse:  controlplane.RunFailureInternal,
	gateway.RouteFailureRequestRejected:  controlplane.RunFailurePolicy,
}

// providerRefusal returns the failure detail of a run that failed with
// failure when the most recent dispatch was a provider refusal that the model
// handlers record as exactly that run failure. An earlier refusal that a later
// attempt outlived, or one that does not explain the run failure, names none.
func (o *routeFailureObserver) providerRefusal(failure controlplane.RunFailure) (string, bool) {
	o.mu.Lock()
	last, openRouter := o.last, o.lastOpenRouter
	o.mu.Unlock()
	expected, refusal := providerRefusalRunFailure[last]
	if !refusal || expected != failure {
		return "", false
	}
	if last == gateway.RouteFailureModelUnavailable && openRouter {
		return FailureDetailProviderNoAllowedEndpoint, true
	}
	detail, _, ok := routehint.ProviderRefusal(last)
	return detail, ok
}

type observedRouteDispatcher struct {
	gateway.RouteDispatcher
	observer *routeFailureObserver
}

func (d observedRouteDispatcher) DispatchRoute(ctx context.Context, request gateway.RouteDispatchRequest) gateway.RouteDispatchResult {
	d.observer.recordEstimate(request.Authorization())
	d.observer.started(request.Authorization())
	result := d.RouteDispatcher.DispatchRoute(ctx, request)
	d.observer.record(request.Authorization().Identity(), request.Request().Capability(), request.Authorization().Pricing(), result)
	d.observer.recordSpend(request.Authorization(), result)
	d.observer.observeTokens(request.Authorization().Identity(), request.Authorization().RouteReference(), request.Authorization().CostBudget().EstimatedInputTokens())
	d.observer.recordRoute(request.Authorization().RouteReference())
	d.observer.recordRequest(request.Authorization().Identity(), request.Authorization().RequestIdentity())
	return result
}

// observedSanitizedRouteDispatcher keeps the proof-bearing dispatch method of a
// dispatcher that has one, so wrapping never removes a capability the model
// handlers require.
type observedSanitizedRouteDispatcher struct {
	observedRouteDispatcher
	sanitized modelhandler.SanitizedRouteDispatcher
}

func (d observedSanitizedRouteDispatcher) DispatchSanitizedRoute(ctx context.Context, request gateway.RouteDispatchRequest, proof modelhandler.SanitizedDispatchProof) gateway.RouteDispatchResult {
	d.observer.recordEstimate(request.Authorization())
	d.observer.started(request.Authorization())
	result := d.sanitized.DispatchSanitizedRoute(ctx, request, proof)
	d.observer.record(request.Authorization().Identity(), request.Request().Capability(), request.Authorization().Pricing(), result)
	d.observer.recordSpend(request.Authorization(), result)
	d.observer.observeTokens(request.Authorization().Identity(), request.Authorization().RouteReference(), request.Authorization().CostBudget().EstimatedInputTokens())
	d.observer.recordRoute(request.Authorization().RouteReference())
	d.observer.recordRequest(request.Authorization().Identity(), request.Authorization().RequestIdentity())
	return result
}

// observeRouteDispatchers wraps every dispatcher of catalog with observer. The
// wrapped catalog keeps each adapter ID and configuration identity, so its
// content-derived identity is unchanged.
func observeRouteDispatchers(catalog gateway.RouteDispatcherCatalog, observer *routeFailureObserver) (gateway.RouteDispatcherCatalog, error) {
	wrapped := make([]gateway.RouteDispatcher, 0, catalog.Len())
	for _, id := range catalog.AdapterIDs() {
		dispatcher, ok := catalog.Resolve(id)
		if !ok {
			return gateway.RouteDispatcherCatalog{}, ErrInvalidSession
		}
		base := observedRouteDispatcher{RouteDispatcher: dispatcher, observer: observer}
		if sanitized, ok := dispatcher.(modelhandler.SanitizedRouteDispatcher); ok {
			wrapped = append(wrapped, observedSanitizedRouteDispatcher{observedRouteDispatcher: base, sanitized: sanitized})
			continue
		}
		wrapped = append(wrapped, base)
	}
	observedCatalog, err := gateway.NewRouteDispatcherCatalog(wrapped)
	if err != nil || observedCatalog.Identity() != catalog.Identity() {
		return gateway.RouteDispatcherCatalog{}, ErrInvalidSession
	}
	return observedCatalog, nil
}

// setStage names the kind of the next request.
func (o *routeFailureObserver) setStage(stage ProgressStage) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.stage = stage
}

// started reports a request about to be sent to the progress callback.
func (o *routeFailureObserver) started(authorization gateway.RouteAttemptAuthorization) {
	if o.progress == nil {
		return
	}
	o.mu.Lock()
	event := ProgressEvent{Stage: o.stage, Retry: o.retryNext || authorization.Kind() == gateway.RouteAttemptRetry}
	o.retryNext = false
	o.mu.Unlock()
	o.progress(event)
}
