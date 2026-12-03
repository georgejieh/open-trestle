package gateway

import (
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/provider"
)

// Two ChatGPT plan routes share one provider, so they are one model family:
// distinct models satisfy distinct_model, never distinct_provider.
func TestTwoChatGPTPlanModelsAreOneProvider(t *testing.T) {
	route := func(role, model string) provider.RouteReference {
		reference, err := provider.NewRouteReference(provider.ProviderZoneSubscriptionOAuth, provider.ChatGPTPlanProviderID, "chatgpt-plan-"+role, "chatgpt-plan/"+role, model, "")
		if err != nil {
			t.Fatal(err)
		}
		return reference
	}
	generation, verification := route("generation", "gpt-6.1-sol"), route("verification", "gpt-6-luna")
	for level, want := range map[RouteIndependenceLevel]bool{RouteIndependenceDistinctRoute: true, RouteIndependenceDistinctModel: true, RouteIndependenceDistinctProvider: false} {
		policy, err := NewRouteIndependencePolicy(level)
		if err != nil {
			t.Fatal(err)
		}
		receipt := RouteIndependenceReceipt{policy: policy, firstRecordIdentity: strings.Repeat("a", 64), firstRoute: generation, secondRecordIdentity: strings.Repeat("b", 64), secondRoute: verification}
		if got := routeAttemptsSatisfyIndependence(receipt); got != want {
			t.Errorf("%s: independent %v, want %v", level, got, want)
		}
	}
}
