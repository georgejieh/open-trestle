package openai

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
	modelhandler "github.com/georgejieh/open-trestle/handlers/model"
	"github.com/georgejieh/open-trestle/internal/provider"
)

// RequestProfileChatGPTPlanResponsesV1 sends streaming Responses requests to
// https://api.openai.com/v1 with the access token of a ChatGPT sign-in, so
// that a review uses the user's ChatGPT plan:
//
//   - Usage counts against the ChatGPT plan's limits instead of per-token
//     billing, so spending limits do not apply; the ledger records it as plan
//     usage (spending.Entry.Plan).
//   - The route does not accept max_output_tokens, so the client bounds the
//     output: it stops the stream once the streamed text passes
//     planOutputBytesPerToken bytes for each token of the allowance.
//   - Requests set store to false. Nothing more about retention is assumed.
//     The adapter's zone is subscription_oauth, and every dispatch requires a
//     sanitized egress proof, as for any remote route.
const RequestProfileChatGPTPlanResponsesV1 RequestProfile = "chatgpt_plan_responses_v1"

// Authorizer sets a request's credential.
type Authorizer interface {
	Authorize(*http.Request) error
}

// PlanTokenSource returns the access token of one ChatGPT sign-in at request
// time. An error wrapping chatgpt.ErrTemporary is a temporary failure that
// keeps the credentials; chatgpt.ErrPlanPaused refuses the request as a usage
// limit; any other error refuses it as unauthenticated.
type PlanTokenSource interface {
	PlanToken(context.Context) (Authorizer, error)
}

// ChatGPTPlanTokens reads, at each request, whether the usage-limit pause of
// the account with clientID is in force, and otherwise its access token from
// client, refreshing it when it is due. The pause is the account's, so a
// pause another review, setup or process wrote stops this request too.
func ChatGPTPlanTokens(client *chatgpt.Client, clientID string) PlanTokenSource {
	return chatGPTPlanTokens{client: client, clientID: clientID}
}

type chatGPTPlanTokens struct {
	client   *chatgpt.Client
	clientID string
}

func (t chatGPTPlanTokens) PlanToken(ctx context.Context) (Authorizer, error) {
	_, _, inForce, err := t.client.PlanPause(ctx, t.clientID)
	if err != nil {
		return nil, err
	}
	if inForce {
		return nil, chatgpt.ErrPlanPaused
	}
	token, err := t.client.AccessToken(ctx, t.clientID)
	if err != nil {
		return nil, err
	}
	return token, nil
}

// planOutputBytesPerToken converts the output token allowance into the bytes
// of streamed text the client accepts. The stream reports token counts only
// in its terminal event.
const planOutputBytesPerToken = 4

func (a *Adapter) validChatGPTPlanProfile() bool {
	return a.requestProfile == RequestProfileChatGPTPlanResponsesV1 && a.openRouterAuthority == nil && a.openCodeGoAuthority == nil && a.openCodeConsoleAuthority == nil && nilInterface(a.clock) && !a.localStructuredOutput && a.endpoint != nil &&
		a.protocol == ProtocolResponses && a.credentialMode == CredentialModeBearer && nilInterface(a.credentials) && !nilInterface(a.planTokens) &&
		a.zone == provider.ProviderZoneSubscriptionOAuth && a.providerID == provider.ChatGPTPlanProviderID && a.contentLoggingMode == provider.ContentLoggingDisabled && a.endpoint.String() == defaultEndpoint
}

func (a *Adapter) chatGPTPlanRouteMatches(route provider.RouteReference) bool {
	return a.validChatGPTPlanProfile() && a.routeMatches(route)
}

// chatGPTPlanProofMatches requires the jointly validated sanitized egress
// proof for this request; the profile has no repository-scoped authority.
func (a *Adapter) chatGPTPlanProofMatches(proof modelhandler.SanitizedDispatchProof, scope, request string) bool {
	return a.validChatGPTPlanProfile() && proof.ValidateRequest(scope, request) == nil
}

func (a *Adapter) chatGPTPlanIdentityPreimage(configuration []byte) []byte {
	encoded, _ := json.Marshal(struct {
		Contract       string          `json:"contract"`
		Version        int             `json:"version"`
		Configuration  json.RawMessage `json:"configuration"`
		Profile        RequestProfile  `json:"request_profile"`
		Protocol       Protocol        `json:"protocol"`
		CredentialMode CredentialMode  `json:"credential_mode"`
		OutputBytes    int             `json:"output_bytes_per_token"`
	}{"open-trestle/chatgpt-plan-responses-adapter", 1, configuration, a.requestProfile, a.protocol, a.credentialMode, planOutputBytesPerToken})
	return encoded
}
