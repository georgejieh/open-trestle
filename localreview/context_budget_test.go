package localreview

import (
	"context"
	"testing"

	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/provider"
	"github.com/georgejieh/open-trestle/runtimeconfig"
)

// The packet is sized for the smallest window among the routes and at the
// most tokens per byte any of them reported, so a ratio kept from earlier
// reviews sizes a session's first packet.
func TestRouteContextBudgetUsesTheSmallestWindowAndTheHighestRatio(t *testing.T) {
	definition := func(model string, window uint64) (runtimeconfig.RouteDefinition, provider.RouteReference) {
		t.Helper()
		route, err := provider.NewRouteReference(provider.ProviderZonePrivateRemote, "provider-"+model, "adapter-"+model, "connection-"+model, "model-"+model, "2026-01")
		if err != nil {
			t.Fatal(err)
		}
		capabilities, err := provider.NewModelCapabilities(window, 4096, nil)
		if err != nil {
			t.Fatal(err)
		}
		pricing, err := provider.NewRoutePricing(0, 0)
		if err != nil {
			t.Fatal(err)
		}
		return runtimeconfig.RouteDefinition{Route: route, Capabilities: capabilities, ContentLogging: provider.ContentLoggingDisabled, Pricing: pricing, Quality: provider.RouteQualityTier3, RegistryRevision: 7, RegistryStatus: provider.RouteRegistryApproved, EvidenceManifest: []byte(`{"benchmark":"approved"}`), OperationalRevision: 9, Health: provider.RouteHealthHealthy, Quota: provider.RouteQuotaAvailable, PerformanceRevision: 11, P95LatencyMilliseconds: 2500, LatencySampleCount: 100}, route
	}
	small, smallRoute := definition("a", 128_000)
	large, largeRoute := definition("b", 1_000_000)
	inventory, err := runtimeconfig.NewRouteInventory(context.Background(), []runtimeconfig.RouteDefinition{small, large})
	if err != nil {
		t.Fatal(err)
	}
	tokens := gateway.NewTokenEstimator()
	if budget := routeContextBudget(inventory, 4096, tokens); budget.CeilingTokens != 64_000-4096 || budget.Ratio != gateway.DefaultTokenRatio() {
		t.Fatalf("budget without reports = %+v", budget)
	}
	quarter, _ := gateway.ReportedTokenRatio(1_000, 4_000)
	third, _ := gateway.ReportedTokenRatio(1_000, 3_000)
	tokens.Restore(smallRoute, quarter)
	tokens.Restore(largeRoute, third)
	if budget := routeContextBudget(inventory, 4096, tokens); budget.Ratio != third || budget.MaxSourceBytes() != (64_000-4096)*3 {
		t.Fatalf("budget with reports = %+v, %d bytes", budget, budget.MaxSourceBytes())
	}
}
