package localreview

import (
	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/runtimeconfig"
)

// routeContextBudget derives the packet's token budget from the smallest
// context window of the inventory's routes, since the generation and the
// verifier request both carry the sources, from the output tokens reserved
// for the answer, and from the most conservative of the routes'
// ratios in tokens. An inventory without routes gives the default.
func routeContextBudget(inventory runtimeconfig.RouteInventory, outputTokens uint32, tokens *gateway.TokenEstimator) review.ContextBudget {
	window := uint32(0)
	ratio := gateway.DefaultTokenRatio()
	for index, candidate := range inventory.Candidates() {
		declaration := candidate.ResolvedRecord().RouteRegistryRecord().RouteCandidateDeclaration().RouteCapabilityDeclaration()
		if declared := declaration.ModelCapabilities().MaxContextTokens(); declared > 0 && (window == 0 || declared < window) {
			window = declared
		}
		if route := tokens.Ratio(declaration.RouteReference()); index == 0 || route.AtLeast(ratio) {
			ratio = route
		}
	}
	return review.RouteContextBudget(window, outputTokens, ratio)
}
