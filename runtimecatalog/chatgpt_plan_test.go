package runtimecatalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
	"github.com/georgejieh/open-trestle/adapters/providers/openai"
	"github.com/georgejieh/open-trestle/internal/provider"
	"github.com/georgejieh/open-trestle/runtimeconfig"
)

type planTestTokens struct{}

func (planTestTokens) PlanToken(context.Context) (openai.Authorizer, error) {
	return nil, chatgpt.ErrSignInRequired
}

// planTestResolver serves API keys from an empty environment and plan
// connections as connection says.
type planTestResolver struct {
	EnvironmentOpenAICredentialResolver
	connection ChatGPTPlanConnection
	err        error
	accounts   []string
}

func (r *planTestResolver) ResolveChatGPTPlan(clientID string) (ChatGPTPlanConnection, error) {
	r.accounts = append(r.accounts, clientID)
	return r.connection, r.err
}

// chatGPTPlanCatalogFixture is a version 9 setup with two ChatGPT plan routes.
func chatGPTPlanCatalogFixture(t *testing.T) (runtimeconfig.RouteInventory, runtimeconfig.RuntimePolicy) {
	t.Helper()
	capabilities, err := provider.NewModelCapabilities(128000, 8192, []provider.ModelFeature{provider.ModelFeatureStructuredOutput})
	if err != nil {
		t.Fatal(err)
	}
	zero, err := provider.NewRoutePricing(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var definitions []runtimeconfig.RouteDefinition
	for _, role := range []string{"generation", "verification"} {
		route, err := provider.NewRouteReference(provider.ProviderZoneSubscriptionOAuth, provider.ChatGPTPlanProviderID, "chatgpt-plan-"+role, "chatgpt-plan/"+role, "plan-"+role, "")
		if err != nil {
			t.Fatal(err)
		}
		definitions = append(definitions, runtimeconfig.RouteDefinition{Route: route, Capabilities: capabilities, ContentLogging: provider.ContentLoggingDisabled, Pricing: zero, Quality: provider.RouteQualityTier3, RegistryRevision: 7, RegistryStatus: provider.RouteRegistryApproved, EvidenceManifest: []byte(`{"benchmark":"approved"}`), OperationalRevision: 9, Health: provider.RouteHealthHealthy, Quota: provider.RouteQuotaAvailable, PerformanceRevision: 11, P95LatencyMilliseconds: 2500, LatencySampleCount: 100})
	}
	inventory, err := runtimeconfig.NewRouteInventory(context.Background(), definitions)
	if err != nil {
		t.Fatal(err)
	}
	records := map[string]string{}
	connections := []map[string]any{}
	for _, candidate := range inventory.Candidates() {
		record := candidate.ResolvedRecord().RouteRegistryRecord()
		adapter := record.RouteCandidateDeclaration().RouteCapabilityDeclaration().RouteReference().AdapterID()
		records[adapter] = record.Identity()
		connections = append(connections, map[string]any{"implementation": "openai_responses", "adapter_id": adapter, "endpoint": "https://api.openai.com/v1", "request_profile": runtimeconfig.ChatGPTPlanProfile, "chatgpt_account": "app_issued123"})
	}
	encoded, _ := json.Marshal(map[string]any{"schema_version": 9, "inventory_identity": inventory.Identity(), "review_policy_identity": strings.Repeat("a", 64), "verification_route_record_identity": records["chatgpt-plan-verification"], "min_context_tokens": 1, "min_output_tokens": 1, "required_features": []string{"structured_output"}, "classification": "confidential", "allowed_zones": []string{"subscription_oauth"}, "content_logging_allowed": false, "estimated_input_tokens": 1, "max_output_tokens": 4096, "max_cost_micro_usd": 0, "pinned_route_record_identity": records["chatgpt-plan-generation"], "preferred_route_record_identities": []string{}, "verification_independence": "distinct_model", "publication_minimum_severity": "medium", "publication_max_inline_findings": 20, "publication_minimum_independence": "distinct_model", "publication_block_on_inconclusive": true, "connections": connections})
	policy, err := runtimeconfig.DecodeRuntimePolicy(context.Background(), bytes.NewReader(encoded), inventory)
	if err != nil {
		t.Fatalf("plan policy refused: %v", err)
	}
	return inventory, policy
}

func TestChatGPTPlanCatalogNeedsAPlanResolver(t *testing.T) {
	inventory, policy := chatGPTPlanCatalogFixture(t)
	keys, err := NewEnvironmentOpenAICredentialResolver(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewOpenAIRouteDispatcherCatalogFromRuntimePolicy(inventory, policy, keys); !errors.Is(err, ErrInvalidRouteAuthority) {
		t.Fatalf("a resolver without ChatGPT plan support built a plan catalog: %v", err)
	}
	for name, resolver := range map[string]*planTestResolver{
		"no token source": {EnvironmentOpenAICredentialResolver: keys},
		"refused account": {EnvironmentOpenAICredentialResolver: keys, connection: ChatGPTPlanConnection{Tokens: planTestTokens{}}, err: chatgpt.ErrNoAccount},
	} {
		if _, err := NewOpenAIRouteDispatcherCatalogFromRuntimePolicy(inventory, policy, resolver); !errors.Is(err, ErrInvalidRouteAuthority) {
			t.Fatalf("%s built a plan catalog: %v", name, err)
		}
	}
	resolver := &planTestResolver{EnvironmentOpenAICredentialResolver: keys, connection: ChatGPTPlanConnection{Tokens: planTestTokens{}, OnFailure: func(*chatgpt.PlanError) {}, OnReasoning: func(uint64) {}}}
	catalog, err := NewOpenAIRouteDispatcherCatalogFromRuntimePolicy(inventory, policy, resolver)
	if err != nil || catalog.Len() != 2 {
		t.Fatalf("plan catalog refused: %v", err)
	}
	if len(resolver.accounts) != 2 || resolver.accounts[0] != "app_issued123" || resolver.accounts[1] != "app_issued123" {
		t.Fatalf("plan connections resolved accounts %v", resolver.accounts)
	}
}
