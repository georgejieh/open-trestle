package runtimeconfig

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/georgejieh/open-trestle/audit"
	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/provider"
)

const testChatGPTClientID = "app_issued123"

// chatGPTPlanFixture is a version 9 policy with a pinned ChatGPT plan route
// and a keyed OpenAI route as the verifier. pricing is the plan route's.
func chatGPTPlanFixture(t *testing.T, zone provider.ProviderZone, input, output uint64) (RouteInventory, map[string]any) {
	t.Helper()
	plan := routeDefinition(t, "placeholder")
	route, err := provider.NewRouteReference(zone, provider.ChatGPTPlanProviderID, "chatgpt-plan-generation", "chatgpt-plan/generation", "plan-model", "")
	if err != nil {
		t.Fatal(err)
	}
	plan.Route = route
	if plan.Pricing, err = provider.NewRoutePricing(input, output); err != nil {
		t.Fatal(err)
	}
	inventory, err := NewRouteInventory(context.Background(), []RouteDefinition{plan, routeDefinition(t, "keyed-model")})
	if err != nil {
		t.Fatal(err)
	}
	records := map[string]string{}
	for _, candidate := range inventory.Candidates() {
		record := candidate.ResolvedRecord().RouteRegistryRecord()
		records[record.RouteCandidateDeclaration().RouteCapabilityDeclaration().RouteReference().AdapterID()] = record.Identity()
	}
	var doc map[string]any
	if json.Unmarshal(runtimePolicyDocument(t, inventory), &doc) != nil {
		t.Fatal("invalid fixture")
	}
	doc["schema_version"] = 9
	doc["allowed_zones"] = []string{"private_remote", "subscription_oauth"}
	doc["pinned_route_record_identity"] = records["chatgpt-plan-generation"]
	doc["preferred_route_record_identities"] = []string{}
	doc["verification_route_record_identity"] = records["adapter-a"]
	doc["connections"] = []any{
		map[string]any{"implementation": "openai_responses", "adapter_id": "chatgpt-plan-generation", "endpoint": "https://api.openai.com/v1", "request_profile": ChatGPTPlanProfile, "chatgpt_account": testChatGPTClientID},
		map[string]any{"implementation": "openai_responses", "adapter_id": "adapter-a", "endpoint": "https://api.openai.com/v1", "credential_environment": "OPEN_TRESTLE_PROVIDER_OPENAI_PRIMARY"},
	}
	return inventory, doc
}

func TestChatGPTPlanProfileAdmitsOnlyItsShape(t *testing.T) {
	inventory, doc := chatGPTPlanFixture(t, provider.ProviderZoneSubscriptionOAuth, 0, 0)
	policy, err := decodeOllamaSigninDoc(inventory, doc)
	if err != nil {
		t.Fatalf("plan policy refused: %v", err)
	}
	identity, _ := ChatGPTAccountIdentity(testChatGPTClientID)
	for _, connection := range policy.Connections() {
		if connection.AdapterID() != "chatgpt-plan-generation" {
			if connection.ChatGPTAccount() != "" {
				t.Fatal("a keyed connection names a ChatGPT account")
			}
			continue
		}
		if connection.RequestProfile() != ChatGPTPlanProfile || connection.ChatGPTAccount() != testChatGPTClientID || connection.CredentialEnvironment() != "" || connection.CredentialMode() != "bearer" || connection.CredentialIdentity() != identity {
			t.Fatalf("plan connection lost its shape: %+v", connection)
		}
	}
	other, _ := ChatGPTAccountIdentity("app_other")
	if identity == other || len(identity) != 64 {
		t.Fatal("the credential identity does not follow the client ID")
	}
	if _, ok := ChatGPTAccountIdentity("app issued"); ok {
		t.Fatal("a client ID with a space named an account")
	}

	for name, mutate := range map[string]func(d, c map[string]any){
		"no pinned route": func(d, _ map[string]any) {
			d["preferred_route_record_identities"] = []string{d["pinned_route_record_identity"].(string)}
			d["pinned_route_record_identity"] = ""
		},
		"version 8":            func(d, _ map[string]any) { d["schema_version"] = 8 },
		"version 7":            func(d, _ map[string]any) { d["schema_version"] = 7 },
		"no account":           func(_, c map[string]any) { delete(c, "chatgpt_account") },
		"no profile":           func(_, c map[string]any) { delete(c, "request_profile") },
		"empty account":        func(_, c map[string]any) { c["chatgpt_account"] = "" },
		"account with a space": func(_, c map[string]any) { c["chatgpt_account"] = "app issued" },
		"credential variable":  func(_, c map[string]any) { c["credential_environment"] = "OPEN_TRESTLE_PROVIDER_OPENAI_PRIMARY" },
		"explicit bearer":      func(_, c map[string]any) { c["credential_mode"] = "bearer" },
		"anonymous":            func(_, c map[string]any) { c["credential_mode"] = "none" },
		"chat completions":     func(_, c map[string]any) { c["implementation"] = "openai_chat_completions" },
		"other endpoint":       func(_, c map[string]any) { c["endpoint"] = "https://example.com/v1" },
		"other profile":        func(_, c map[string]any) { c["request_profile"] = OpenRouterZDRChatV2Profile },
		"structured output":    func(_, c map[string]any) { c["local_structured_output"] = true },
		"authority object":     func(_, c map[string]any) { c["brokered_route_authority"] = map[string]any{} },
		"account letter case": func(_, c map[string]any) {
			c["ChatGPT_Account"] = c["chatgpt_account"]
			delete(c, "chatgpt_account")
		},
		"account on a keyed one": func(d, _ map[string]any) {
			d["connections"].([]any)[1].(map[string]any)["chatgpt_account"] = testChatGPTClientID
		},
	} {
		t.Run(name, func(t *testing.T) {
			inventory, doc := chatGPTPlanFixture(t, provider.ProviderZoneSubscriptionOAuth, 0, 0)
			mutate(doc, doc["connections"].([]any)[0].(map[string]any))
			if _, err := decodeOllamaSigninDoc(inventory, doc); err == nil {
				t.Fatal("a policy outside the plan shape was admitted")
			}
		})
	}
	for name, fixture := range map[string]struct {
		zone          provider.ProviderZone
		input, output uint64
	}{
		"priced plan route":         {provider.ProviderZoneSubscriptionOAuth, 0, 2000},
		"plan route in remote zone": {provider.ProviderZonePrivateRemote, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			inventory, doc := chatGPTPlanFixture(t, fixture.zone, fixture.input, fixture.output)
			if _, err := decodeOllamaSigninDoc(inventory, doc); err == nil {
				t.Fatal("a plan connection was bound to a route outside its namespace")
			}
		})
	}
}

// TestChatGPTPlanPolicyNeverSelectsAKeyedRouteInstead proves that a plan
// policy cannot move a review's generation request to the keyed route: with
// the plan route eligible it is selected, and with the plan route out of the
// eligible set, as after a refusal that made it unusable, ranking refuses
// instead of selecting the keyed OpenAI route.
func TestChatGPTPlanPolicyNeverSelectsAKeyedRouteInstead(t *testing.T) {
	inventory, doc := chatGPTPlanFixture(t, provider.ProviderZoneSubscriptionOAuth, 0, 0)
	policy, err := decodeOllamaSigninDoc(inventory, doc)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := audit.NewReviewScope("tenant", "repository", "run")
	if err != nil {
		t.Fatal(err)
	}
	request, err := provider.NewRequest(provider.CapabilityReviewV1, "application/json", []byte(`{"review":true}`))
	if err != nil {
		t.Fatal(err)
	}
	input, err := gateway.NewReviewRoutingInput(scope, request, policy.Requirements(), policy.Constraints())
	if err != nil {
		t.Fatal(err)
	}
	rank := func(keep func(provider.RouteReference) bool) (gateway.RouteRankingResult, error) {
		var routes []gateway.ObservedRouteCandidate
		var observations []provider.RoutePerformanceObservation
		for index, candidate := range inventory.Candidates() {
			if keep(candidate.ResolvedRecord().RouteRegistryRecord().RouteCandidateDeclaration().RouteCapabilityDeclaration().RouteReference()) {
				routes = append(routes, candidate)
				observations = append(observations, inventory.PerformanceObservations()[index])
			}
		}
		eligibility, err := gateway.FilterEligibleRoutes(input, policy.Budget(), inventory.RegistryRevision(), routes, nil)
		if err != nil || len(eligibility.EligibleRoutes()) != len(routes) {
			t.Fatalf("eligibility: %v", err)
		}
		return gateway.RankEligibleRoutes(eligibility, policy.Ranking(), inventory.PerformanceRevision(), observations)
	}
	both, err := rank(func(provider.RouteReference) bool { return true })
	if err != nil || both.RankedRoutes()[0].Route().ResolvedRecord().RouteRegistryRecord().RouteCandidateDeclaration().RouteCapabilityDeclaration().RouteReference().ProviderID() != provider.ChatGPTPlanProviderID {
		t.Fatalf("the plan route was not selected first: %v", err)
	}
	keyedOnly, err := rank(func(route provider.RouteReference) bool { return route.ProviderID() != provider.ChatGPTPlanProviderID })
	if !errors.Is(err, gateway.ErrPinnedRouteNotEligible) {
		t.Fatalf("the keyed route was ranked in place of the plan route: %v %+v", err, keyedOnly)
	}
}
