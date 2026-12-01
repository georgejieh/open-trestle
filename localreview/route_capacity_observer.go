package localreview

import (
	"context"
	"errors"
	"time"

	"github.com/georgejieh/open-trestle/audit"
	contexthandler "github.com/georgejieh/open-trestle/handlers/context"
	modelhandler "github.com/georgejieh/open-trestle/handlers/model"
	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/provider"
	"github.com/georgejieh/open-trestle/internal/routehint"
)

// FailureDetailRouteContextInsufficient records that a request's estimated
// input tokens exceeded the context ceiling of every candidate route.
const FailureDetailRouteContextInsufficient = "route_context_insufficient"

// ReportContextShortfall is the content-free count detail of a
// FailureDetailRouteContextInsufficient failure: the estimated input plus the
// output allowance, its two parts, and the most context a route allowed (see
// gateway.RouteContextShortfall).
type ReportContextShortfall struct {
	RequiredTokens        uint64
	EstimatedInputTokens  uint32
	MaxOutputTokens       uint32
	DeclaredContextTokens uint32
}

// contextShortfallWire is the JSON detail of FailureDetailRouteContextInsufficient.
type contextShortfallWire struct {
	RequiredTokens        uint64 `json:"required_tokens"`
	EstimatedInputTokens  uint32 `json:"estimated_input_tokens"`
	MaxOutputTokens       uint32 `json:"max_output_tokens"`
	DeclaredContextTokens uint32 `json:"declared_context_tokens"`
}

func contextShortfallHint(s contextShortfallWire) string {
	return routehint.ContextShortfall(s.RequiredTokens, s.EstimatedInputTokens, s.MaxOutputTokens, s.DeclaredContextTokens)
}

// refused records the context shortfall a planning refusal carries; it never
// changes the refusal.
func (o *routeFailureObserver) refused(err error) {
	shortfall, ok := gateway.RouteContextShortfallOf(err)
	if !ok {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.shortfall == nil {
		o.shortfall = &shortfall
	}
}

func (o *routeFailureObserver) contextShortfall() (gateway.RouteContextShortfall, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.shortfall == nil {
		return gateway.RouteContextShortfall{}, false
	}
	return *o.shortfall, true
}

// observedGenerationAuthorizer and observedVerificationAuthorizer report their
// authorizer's planning refusals to the observer. They keep its identity and
// its results unchanged.
type observedGenerationAuthorizer struct {
	contexthandler.GenerationAuthorizer
	observer *routeFailureObserver
}

func (a observedGenerationAuthorizer) Authorize(ctx context.Context, scope audit.ReviewScope, request provider.Request, policyIdentity string, at time.Time) (gateway.RouteAttemptAuthorization, error) {
	a.observer.setStage(ProgressFinder)
	authorization, err := a.GenerationAuthorizer.Authorize(ctx, scope, request, policyIdentity, at)
	a.observer.refused(err)
	return authorization, err
}

type observedVerificationAuthorizer struct {
	modelhandler.VerificationAuthorizer
	observer *routeFailureObserver
}

func (a observedVerificationAuthorizer) Authorize(ctx context.Context, scope audit.ReviewScope, request provider.Request, generation gateway.RouteExecutionRecord) (modelhandler.VerificationAuthority, error) {
	a.observer.setStage(ProgressChecker)
	authority, err := a.VerificationAuthorizer.Authorize(ctx, scope, request, generation)
	a.observer.refused(err)
	return authority, err
}

// observedCheckAuthoringAuthorizer names each check authoring request to the
// observer, so its route attempts are counted as a stage of their own, and
// moves progress to writing checks. It reports no planning refusal: a
// refused check authoring request never fails the review.
type observedCheckAuthoringAuthorizer struct {
	modelhandler.CheckAuthoringAuthorizer
	observer *routeFailureObserver
}

func (a observedCheckAuthoringAuthorizer) AuthorizeCheckAuthoring(ctx context.Context, scope audit.ReviewScope, request provider.Request, generation, verification gateway.RouteAttemptAuthorization) (gateway.RouteAttemptAuthorization, error) {
	a.observer.setStage(ProgressCheckWriter)
	a.observer.recordCheckWriting(request.Identity())
	return a.CheckAuthoringAuthorizer.AuthorizeCheckAuthoring(ctx, scope, request, generation, verification)
}

// observedDiscussionAuthorizer reports the checker's planning refusals in a
// finding discussion as observedVerificationAuthorizer does.
type observedDiscussionAuthorizer struct {
	modelhandler.DiscussionAuthorizer
	observer *routeFailureObserver
}

func (a observedDiscussionAuthorizer) AuthorizeDiscussion(ctx context.Context, scope audit.ReviewScope, request provider.Request, finder gateway.RouteAttemptAuthorization, recorded []gateway.RecordedRoute) (gateway.RouteAttemptAuthorization, error) {
	a.observer.setStage(ProgressChecker)
	authorization, err := a.DiscussionAuthorizer.AuthorizeDiscussion(ctx, scope, request, finder, recorded)
	a.observer.refused(err)
	if errors.Is(err, modelhandler.ErrCheckerProposedFinding) {
		a.observer.recordProposer()
	}
	return authorization, err
}
