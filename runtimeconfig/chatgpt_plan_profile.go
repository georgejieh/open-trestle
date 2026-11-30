package runtimeconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/georgejieh/open-trestle/internal/provider"
)

// ChatGPTPlanProfile names a connection that sends review requests to
// https://api.openai.com/v1 with the access token of a ChatGPT sign-in, so
// that they count against the account's ChatGPT plan instead of an API key.
//
// Only runtime policy schema version 9 admits it, beside generic
// connections. A plan connection is an openai_responses connection with no
// credential variable; chatgpt_account names the account by the client ID
// OpenAI issued for this host, and its credential identity is derived from
// that client ID (ChatGPTAccountIdentity). Every route of its adapter is an
// approved subscription_oauth route of provider chatgpt-plan with content
// logging disabled and a known price of zero.
//
// A version 9 policy that has a plan connection must pin its generation
// route; the verification route is always named. Each stage therefore has
// exactly one route, and a failed or refused plan request is never followed
// by a request on another route, such as an API key's, in the same review.
const ChatGPTPlanProfile = "chatgpt_plan_responses_v1"

const (
	chatGPTPlanPolicyVersion = 9
	chatGPTPlanEndpoint      = "https://api.openai.com/v1"
)

var chatGPTClientIDPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]{1,256}$`)

// ChatGPTAccountIdentity is the credential identity a plan connection records
// for the client ID OpenAI issued: the SHA-256 of a fixed prefix and the
// client ID. ok is false for a client ID that cannot name an account.
func ChatGPTAccountIdentity(clientID string) (identity string, ok bool) {
	if !chatGPTClientIDPattern.MatchString(clientID) {
		return "", false
	}
	return chatGPTAccountIdentity(clientID), true
}

func chatGPTAccountIdentity(clientID string) string {
	sum := sha256.Sum256([]byte("open-trestle/chatgpt-account/" + clientID))
	return hex.EncodeToString(sum[:])
}

// ChatGPTAccount is the client ID a plan connection names, or "".
func (c ProviderConnection) ChatGPTAccount() string { return c.chatGPTAccount }

func validChatGPTPlanConnection(c ProviderConnection, version int) bool {
	return version == chatGPTPlanPolicyVersion && c.requestProfile == ChatGPTPlanProfile && chatGPTClientIDPattern.MatchString(c.chatGPTAccount) && c.brokeredAuthority == (BrokeredRouteAuthority{}) && c.openCodeGoAuthority == (OpenCodeGoRouteAuthority{}) && c.openCodeConsoleAuthority == (OpenCodeConsoleRouteAuthority{}) && !c.localStructuredOutput && c.implementation == "openai_responses" && c.endpoint == chatGPTPlanEndpoint
}

func validChatGPTPlanCredentials(c ProviderConnection) bool {
	return c.credentialMode == "bearer" && c.credentialEnvironment == "" && chatGPTClientIDPattern.MatchString(c.chatGPTAccount) && c.credentialIdentity == chatGPTAccountIdentity(c.chatGPTAccount)
}

// hasChatGPTPlanConnection reports a policy with a plan connection.
func (p RuntimePolicy) hasChatGPTPlanConnection() bool {
	for _, c := range p.connections {
		if c.requestProfile == ChatGPTPlanProfile {
			return true
		}
	}
	return false
}

// validChatGPTPlanInventoryBinding requires every route of the connection's
// adapter to be an approved subscription_oauth chatgpt-plan route with
// content logging disabled and a known price of zero.
func validChatGPTPlanInventoryBinding(c ProviderConnection, inventory RouteInventory) bool {
	count := 0
	for _, observed := range inventory.candidates {
		record := observed.ResolvedRecord().RouteRegistryRecord()
		declaration := record.RouteCandidateDeclaration()
		route := declaration.RouteCapabilityDeclaration().RouteReference()
		if route.AdapterID() != c.adapterID {
			continue
		}
		count++
		pricing := declaration.RoutePricing()
		if record.Status() != provider.RouteRegistryApproved || route.Zone() != provider.ProviderZoneSubscriptionOAuth || route.ProviderID() != provider.ChatGPTPlanProviderID || route.ModelVersion() != "" || declaration.ContentLoggingMode() != provider.ContentLoggingDisabled || !pricing.IsKnown() || pricing.InputMicroUSDPerMillionTokens() != 0 || pricing.OutputMicroUSDPerMillionTokens() != 0 {
			return false
		}
	}
	return count >= 1
}

// validateV9PolicyProfileFields admits generic connections and plan
// connections, which carry exactly request_profile chatgpt_plan_responses_v1
// and a chatgpt_account string, and no credential field.
func validateV9PolicyProfileFields(encoded []byte) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(encoded, &fields) != nil {
		return false
	}
	var connections []map[string]json.RawMessage
	if json.Unmarshal(fields["connections"], &connections) != nil || len(connections) == 0 {
		return false
	}
	for _, c := range connections {
		for key := range c {
			switch lower := strings.ToLower(key); lower {
			case "brokered_route_authority", "opencode_go_authority", "opencode_console_authority", "local_structured_output":
				return false
			case "request_profile", "chatgpt_account":
				if key != lower {
					return false
				}
			}
		}
		profileRaw, profilePresent := c["request_profile"]
		accountRaw, accountPresent := c["chatgpt_account"]
		if !profilePresent && !accountPresent {
			continue
		}
		var profile, account string
		_, hasMode := c["credential_mode"]
		_, hasEnvironment := c["credential_environment"]
		if !profilePresent || !accountPresent || hasMode || hasEnvironment || json.Unmarshal(profileRaw, &profile) != nil || profile != ChatGPTPlanProfile || json.Unmarshal(accountRaw, &account) != nil || !chatGPTClientIDPattern.MatchString(account) {
			return false
		}
	}
	return true
}

// refusesChatGPTAccountField reports a policy of another version whose
// connections name a chatgpt_account in any letter case.
func refusesChatGPTAccountField(encoded []byte) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(encoded, &fields) != nil {
		return true
	}
	var connections []map[string]json.RawMessage
	if json.Unmarshal(fields["connections"], &connections) != nil {
		return true
	}
	for _, c := range connections {
		for key := range c {
			if strings.EqualFold(key, "chatgpt_account") {
				return true
			}
		}
	}
	return false
}
