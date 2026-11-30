package gateway

import (
	"errors"
	"fmt"
)

// RouteContextShortfall reports that no candidate route was eligible and at
// least one was refused only for its context ceiling: the request's estimated
// input tokens exceed the ceiling. It carries counts only, never request
// content.
type RouteContextShortfall struct {
	// EstimatedInputTokens is the request's estimated input for the route
	// that allows it the most context, and MaxOutputTokens the output
	// allowance; RequiredTokens is their sum.
	EstimatedInputTokens, MaxOutputTokens uint32
	RequiredTokens                        uint64
	// DeclaredContextTokens is the most context any route refused for its
	// ceiling allows the request: that route's ceiling plus the output
	// allowance. It is below RequiredTokens.
	DeclaredContextTokens uint32
}

func (s *RouteContextShortfall) Error() string {
	return fmt.Sprintf("no eligible route: the request needs about %d context tokens, routes allow at most %d", s.RequiredTokens, s.DeclaredContextTokens)
}

// Unwrap keeps errors.Is(err, ErrNoEligibleRoute) true for a shortfall.
func (s *RouteContextShortfall) Unwrap() error { return ErrNoEligibleRoute }

// RouteEligibilityRefusal explains an eligibility result without an eligible
// route. It returns a *RouteContextShortfall when some candidate was refused
// for its context ceiling, and otherwise ErrNoEligibleRoute; it returns nil
// when a route is eligible.
func RouteEligibilityRefusal(eligibility RouteEligibilityResult) error {
	if len(eligibility.EligibleRoutes()) != 0 {
		return nil
	}
	if eligibility.shortfall == nil {
		return ErrNoEligibleRoute
	}
	shortfall := *eligibility.shortfall
	return &shortfall
}

// RouteContextShortfallOf returns the shortfall err carries, if any.
func RouteContextShortfallOf(err error) (RouteContextShortfall, bool) {
	var shortfall *RouteContextShortfall
	if errors.As(err, &shortfall) && shortfall != nil {
		return *shortfall, true
	}
	return RouteContextShortfall{}, false
}
