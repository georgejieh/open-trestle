package gateway

import (
	"errors"
	"testing"

	"github.com/georgejieh/open-trestle/internal/provider"
)

func TestRouteEligibilityRefusalNamesAContextShortfall(t *testing.T) {
	input := newContentLoggingInput(t, false)
	free, _ := provider.NewRoutePricing(0, 0)
	route := func(context uint64, health provider.RouteHealth) ObservedRouteCandidate {
		return newObservedRoute(t, 7, provider.ProviderZoneLocal, provider.ContentLoggingDisabled, provider.RouteRegistryApproved, free, health, provider.RouteQuotaAvailable, context, 16_000, provider.ModelFeatureStructuredOutput)
	}
	// 140,000 reserved bytes estimate to 70,000 tokens at the default ratio.
	reservation, _ := provider.NewModelCostBudget(140_000, 16_000, 0)
	// 210,000 bytes estimate to 105,000 tokens, over the 100,000 ceiling.
	oversized, _ := provider.NewModelCostBudget(210_000, 16_000, 0)
	small, _ := provider.NewModelCostBudget(2, 16_000, 0)
	quarter := NewTokenEstimator()
	reported := route(128_000, provider.RouteHealthHealthy)
	usage, _ := provider.NewRouteTokenUsage(1_000, 10, 0)
	quarter.Observe(observedRouteReference(reported), 4_000, usage)
	for _, tc := range []struct {
		name      string
		budget    provider.ModelCostBudget
		routes    []ObservedRouteCandidate
		tokens    *TokenEstimator
		eligible  bool
		shortfall RouteContextShortfall
	}{
		// A 128,000 window allows 64,000 input tokens and a 138,000 window
		// 69,000; each allows its ceiling plus the 16,000 output.
		{"every route too small", reservation, []ObservedRouteCandidate{route(128_000, provider.RouteHealthHealthy), route(138_000, provider.RouteHealthHealthy)}, nil, false, RouteContextShortfall{EstimatedInputTokens: 70_000, MaxOutputTokens: 16_000, RequiredTokens: 86_000, DeclaredContextTokens: 85_000}},
		{"one route fits", reservation, []ObservedRouteCandidate{route(128_000, provider.RouteHealthHealthy), route(140_000, provider.RouteHealthHealthy)}, nil, true, RouteContextShortfall{}},
		{"too small beside an unhealthy route", reservation, []ObservedRouteCandidate{route(138_000, provider.RouteHealthHealthy), route(200_000, provider.RouteHealthUnhealthy)}, nil, false, RouteContextShortfall{EstimatedInputTokens: 70_000, MaxOutputTokens: 16_000, RequiredTokens: 86_000, DeclaredContextTokens: 85_000}},
		{"over the ceiling of a large window", oversized, []ObservedRouteCandidate{route(1_000_000, provider.RouteHealthHealthy)}, nil, false, RouteContextShortfall{EstimatedInputTokens: 105_000, MaxOutputTokens: 16_000, RequiredTokens: 121_000, DeclaredContextTokens: 116_000}},
		// The route reported one token per four bytes: 35,000 tokens fit.
		{"reported ratio fits", reservation, []ObservedRouteCandidate{reported}, quarter, true, RouteContextShortfall{}},
		{"unhealthy only", small, []ObservedRouteCandidate{route(200_000, provider.RouteHealthUnhealthy)}, nil, false, RouteContextShortfall{}},
		// Below the policy's 128,000-token minimum but large enough for the
		// request: a requirement refusal, not a shortfall.
		{"policy minimum only", small, []ObservedRouteCandidate{route(120_000, provider.RouteHealthHealthy)}, nil, false, RouteContextShortfall{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eligibility, err := FilterEligibleRoutes(input, tc.budget, 7, tc.routes, tc.tokens)
			if err != nil {
				t.Fatal(err)
			}
			if err := eligibility.Validate(); err != nil {
				t.Fatal(err)
			}
			refusal := RouteEligibilityRefusal(eligibility)
			if tc.eligible {
				if refusal != nil {
					t.Fatalf("eligible step refused: %v", refusal)
				}
				return
			}
			if !errors.Is(refusal, ErrNoEligibleRoute) {
				t.Fatalf("refusal %v does not report no eligible route", refusal)
			}
			shortfall, ok := RouteContextShortfallOf(refusal)
			if ok != (tc.shortfall != RouteContextShortfall{}) || shortfall != tc.shortfall {
				t.Fatalf("shortfall = %+v (%t), want %+v", shortfall, ok, tc.shortfall)
			}
		})
	}
}
