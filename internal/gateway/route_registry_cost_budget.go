package gateway

import "github.com/georgejieh/open-trestle/internal/provider"

// CheckResolvedRouteCostBudget evaluates only the pricing bound to a resolved registry record.
func CheckResolvedRouteCostBudget(resolved ResolvedRouteRegistryRecord, budget provider.ModelCostBudget) error {
	if err := resolved.Validate(); err != nil {
		return err
	}
	if err := budget.Validate(); err != nil {
		return err
	}
	pricing := resolved.RouteRegistryRecord().RouteCandidateDeclaration().RoutePricing()
	return CheckRouteCostBudget(pricing, budget)
}

// CheckResolvedRouteTokenCapacity requires the output allowance to fit the
// approved capability and inputTokens, the request's estimated input tokens
// for the route, to fit the route's ContextCeiling.
func CheckResolvedRouteTokenCapacity(resolved ResolvedRouteRegistryRecord, budget provider.ModelCostBudget, inputTokens uint64) error {
	if err := resolved.Validate(); err != nil {
		return err
	}
	if err := budget.Validate(); err != nil {
		return err
	}
	capabilities := resolved.RouteRegistryRecord().RouteCandidateDeclaration().RouteCapabilityDeclaration().ModelCapabilities()
	if budget.MaxOutputTokens() > capabilities.MaxOutputTokens() {
		return provider.ErrInsufficientModelOutput
	}
	if inputTokens > uint64(ContextCeiling(capabilities.MaxContextTokens(), budget.MaxOutputTokens())) {
		return provider.ErrInsufficientModelContext
	}
	return nil
}
