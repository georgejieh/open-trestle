// Package openai provides bounded OpenAI Responses and Chat Completions adapters.
package openai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
	"github.com/georgejieh/open-trestle/artifact"
	modelhandler "github.com/georgejieh/open-trestle/handlers/model"
	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/provider"
	"github.com/georgejieh/open-trestle/internal/review"
)

const (
	defaultEndpoint = "https://api.openai.com/v1"
	// defaultRequestTimeout is the timeout a configured client that sets none
	// gets. The default client gives one request this much per
	// requestTimeoutOutputTokens of its output allowance, and at least this
	// much, up to maximumRequestTimeout.
	defaultRequestTimeout      = 2 * time.Minute
	requestTimeoutOutputTokens = 4096
	maximumRequestTimeout      = 5 * time.Minute
	maximumResponseBytes       = 8 << 20
	maximumErrorBodyBytes      = 4096
	maximumAPIKeyBytes         = 4096
	maximumHeaderBytes         = 64 << 10
	maximumOutputItems         = 64
)

var (
	// ErrInvalidConfig identifies an unsafe or incomplete adapter configuration.
	ErrInvalidConfig = errors.New("invalid OpenAI adapter configuration")
	// ErrInvalidAPIKey identifies an empty, excessive, or header-unsafe API key.
	ErrInvalidAPIKey = errors.New("invalid OpenAI API key")
	// ErrCredentialsUnavailable identifies a credential provider failure.
	ErrCredentialsUnavailable = errors.New("OpenAI credentials unavailable")
)

// APIKey is an immutable header-safe credential value.
type APIKey struct{ value string }

// NewAPIKey copies and validates one API key.
func NewAPIKey(value []byte) (APIKey, error) {
	key := APIKey{value: string(value)}
	if err := key.Validate(); err != nil {
		return APIKey{}, err
	}
	return key, nil
}

// Validate verifies that the credential remains bounded and safe for an HTTP header.
func (k APIKey) Validate() error {
	if len(k.value) == 0 || len(k.value) > maximumAPIKeyBytes || strings.TrimSpace(k.value) != k.value {
		return ErrInvalidAPIKey
	}
	for index := 0; index < len(k.value); index++ {
		if k.value[index] < 0x21 || k.value[index] > 0x7e {
			return ErrInvalidAPIKey
		}
	}
	return nil
}

// Authorize sets a validated bearer credential on a caller-authorized request.
func (k APIKey) Authorize(request *http.Request) error {
	if request == nil || k.Validate() != nil {
		return ErrInvalidAPIKey
	}
	request.Header.Set("Authorization", "Bearer "+k.value)
	return nil
}

func (k APIKey) String() string   { return "OpenAI API key" }
func (k APIKey) GoString() string { return "openai.APIKey{<redacted>}" }
func (k APIKey) Format(state fmt.State, verb rune) {
	writeRedacted(state, verb, "OpenAI API key", "openai.APIKey{<redacted>}")
}

// APIKeyProvider retrieves credentials at request time.
type APIKeyProvider interface {
	Retrieve(context.Context) (APIKey, error)
}

// Protocol identifies an exact supported OpenAI wire contract.
type Protocol string

const (
	ProtocolResponses       Protocol = "openai_responses"
	ProtocolChatCompletions Protocol = "openai_chat_completions"
)

func (p Protocol) valid() bool {
	return p == ProtocolResponses || p == ProtocolChatCompletions
}

// CredentialMode selects bearer authentication or explicit local no-auth.
type CredentialMode string

const (
	CredentialModeBearer CredentialMode = "bearer"
	CredentialModeNone   CredentialMode = "none"
)

func validCredentialAuthority(mode CredentialMode, credentials APIKeyProvider, identity string, zone provider.ProviderZone, locality provider.ServiceEndpointLocality, profile RequestProfile) bool {
	if mode == CredentialModeNone {
		zoneAllowsNoAuth := zone == provider.ProviderZoneLocal || zone == provider.ProviderZonePrivateRemote && profile == RequestProfileOllamaSigninChatV1
		return zoneAllowsNoAuth && locality == provider.ServiceEndpointLoopback && credentials == nil && identity == ""
	}
	// A ChatGPT plan adapter reads its bearer token from its PlanTokenSource
	// instead of an API key.
	return mode == CredentialModeBearer && nilInterface(credentials) == (profile == RequestProfileChatGPTPlanResponsesV1) && validConfigurationIdentity(identity)
}

// Config binds one adapter instance to an exact approved route namespace.
type Config struct {
	LocalStructuredOutput    bool
	RequestProfile           RequestProfile
	OpenRouterAuthority      *OpenRouterRouteAuthority
	OpenCodeGoAuthority      *OpenCodeGoRouteAuthority
	OpenCodeConsoleAuthority *OpenCodeConsoleRouteAuthority
	Clock                    artifact.Clock
	CredentialMode           CredentialMode
	Protocol                 Protocol
	AdapterID                string
	ProviderID               string
	ConnectionID             string
	Zone                     provider.ProviderZone
	ContentLoggingMode       provider.ContentLoggingMode
	Endpoint                 string
	Credentials              APIKeyProvider
	CredentialIdentity       string
	HTTPClientIdentity       string
	HTTPClient               *http.Client
	// PlanTokens supplies the bearer token of a ChatGPT plan adapter, which
	// has no Credentials.
	PlanTokens PlanTokenSource
	// OnPlanFailure, when set, receives each failed ChatGPT plan request with
	// OpenAI's status, error code and request ID, which the dispatch result
	// does not carry.
	OnPlanFailure func(*chatgpt.PlanError)
	// OnPlanReasoning, when set, receives the reasoning tokens a ChatGPT plan
	// response reports in its usage. They are part of its output tokens.
	OnPlanReasoning func(tokens uint64)
}

// Adapter executes exact authorized requests against its configured protocol.
type Adapter struct {
	localStructuredOutput    bool
	requestProfile           RequestProfile
	openRouterAuthority      *OpenRouterRouteAuthority
	openCodeGoAuthority      *OpenCodeGoRouteAuthority
	openCodeConsoleAuthority *OpenCodeConsoleRouteAuthority
	clock                    artifact.Clock
	credentialMode           CredentialMode
	protocol                 Protocol
	adapterID                string
	providerID               string
	connectionID             string
	zone                     provider.ProviderZone
	contentLoggingMode       provider.ContentLoggingMode
	endpoint                 *url.URL
	credentials              APIKeyProvider
	credentialIdentity       string
	httpClientIdentity       string
	configurationIdentity    string
	httpClient               *http.Client
	// scaledTimeout reports the default client, whose per-request deadline
	// grows with the request's output allowance (DefaultClientRequestTimeout).
	scaledTimeout   bool
	planTokens      PlanTokenSource
	onPlanFailure   func(*chatgpt.PlanError)
	onPlanReasoning func(uint64)
	// planPaused is set by a ChatGPT plan usage limit; later plan requests
	// are refused without being sent.
	planPaused atomic.Bool
}

// New validates configuration without retrieving credentials or making a request.
func New(config Config) (*Adapter, error) {
	protocol := config.Protocol
	if protocol == "" {
		protocol = ProtocolResponses
	}
	if !protocol.valid() || config.LocalStructuredOutput && (protocol != ProtocolChatCompletions || config.RequestProfile != "" || config.Zone != provider.ProviderZoneLocal) {
		return nil, ErrInvalidConfig
	}
	mode := config.CredentialMode
	if mode == "" {
		mode = CredentialModeBearer
	}
	endpointValue := config.Endpoint
	if endpointValue == "" {
		endpointValue = defaultEndpoint
	}
	endpoint, err := provider.ParseServiceEndpoint(endpointValue)
	locality, localityErr := provider.ClassifyServiceEndpoint(endpointValue)
	zoneMatches := config.Zone == provider.ProviderZoneLocal && locality == provider.ServiceEndpointLoopback || config.Zone == provider.ProviderZonePrivateRemote && locality == provider.ServiceEndpointRemote || config.Zone == provider.ProviderZoneBrokeredRemote && ((config.RequestProfile == RequestProfileOpenRouterZDRChatV1 || config.RequestProfile == RequestProfileOpenRouterZDRChatV2) && endpointValue == openRouterEndpoint || config.RequestProfile == RequestProfileOpenCodeGoChatV1 && endpointValue == "https://opencode.ai/inference/go/openai/v1" || config.RequestProfile == RequestProfileOpenCodeConsoleChatV1 && endpointValue == "https://opencode.ai/inference/openai/v1")
	// The one closed loopback exception for a non-local zone; validServiceProfile
	// below enforces the rest of the Ollama sign-in profile.
	zoneMatches = zoneMatches || config.Zone == provider.ProviderZonePrivateRemote && config.RequestProfile == RequestProfileOllamaSigninChatV1 && locality == provider.ServiceEndpointLoopback
	zoneMatches = zoneMatches || config.Zone == provider.ProviderZoneSubscriptionOAuth && config.RequestProfile == RequestProfileChatGPTPlanResponsesV1 && endpointValue == defaultEndpoint
	if err != nil || localityErr != nil || !zoneMatches || config.LocalStructuredOutput && locality != provider.ServiceEndpointLoopback || !validCredentialAuthority(mode, config.Credentials, config.CredentialIdentity, config.Zone, locality, config.RequestProfile) {
		return nil, ErrInvalidConfig
	}
	if config.ContentLoggingMode.Validate() != nil {
		return nil, ErrInvalidConfig
	}
	if _, err := provider.NewRouteReference(
		config.Zone,
		config.ProviderID,
		config.AdapterID,
		config.ConnectionID,
		"model",
		"",
	); err != nil {
		return nil, ErrInvalidConfig
	}
	httpClientIdentity := config.HTTPClientIdentity
	if config.HTTPClient == nil {
		if httpClientIdentity != "" {
			return nil, ErrInvalidConfig
		}
		httpClientIdentity = defaultHTTPClientIdentity()
	} else if !validConfigurationIdentity(httpClientIdentity) {
		return nil, ErrInvalidConfig
	}
	client, err := boundedClient(config.HTTPClient)
	if err != nil {
		return nil, err
	}
	if config.HTTPClient == nil {
		// The default client's own timeout is only the outer bound; each
		// request gets the deadline its output allowance needs.
		client.Timeout = maximumRequestTimeout
	}
	endpointCopy := *endpoint
	endpointCopy.Path = strings.TrimSuffix(endpointCopy.Path, "/")
	adapter := &Adapter{
		localStructuredOutput:    config.LocalStructuredOutput,
		requestProfile:           config.RequestProfile,
		openRouterAuthority:      cloneOpenRouterAuthority(config.OpenRouterAuthority),
		openCodeGoAuthority:      cloneOpenCodeGoAuthority(config.OpenCodeGoAuthority),
		openCodeConsoleAuthority: cloneOpenCodeConsoleAuthority(config.OpenCodeConsoleAuthority),
		clock:                    config.Clock,
		credentialMode:           mode,
		protocol:                 protocol,
		adapterID:                strings.Clone(config.AdapterID),
		providerID:               strings.Clone(config.ProviderID),
		connectionID:             strings.Clone(config.ConnectionID),
		zone:                     config.Zone,
		contentLoggingMode:       config.ContentLoggingMode,
		endpoint:                 &endpointCopy,
		credentials:              config.Credentials,
		credentialIdentity:       strings.Clone(config.CredentialIdentity),
		httpClientIdentity:       strings.Clone(httpClientIdentity),
		httpClient:               client,
		scaledTimeout:            config.HTTPClient == nil,
		planTokens:               config.PlanTokens,
		onPlanFailure:            config.OnPlanFailure,
		onPlanReasoning:          config.OnPlanReasoning,
	}
	if !adapter.validServiceProfile() || !adapter.serviceProfileCurrent() {
		return nil, ErrInvalidConfig
	}
	adapter.configurationIdentity = deriveConfigurationIdentity(adapter)
	return adapter, nil
}

func boundedClient(configured *http.Client) (*http.Client, error) {
	if configured == nil {
		configured = &http.Client{}
	}
	clone := *configured
	if clone.Transport == nil {
		clone.Transport = &http.Transport{
			DialContext:            (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			ForceAttemptHTTP2:      true,
			MaxIdleConns:           100,
			IdleConnTimeout:        90 * time.Second,
			TLSHandshakeTimeout:    10 * time.Second,
			ExpectContinueTimeout:  time.Second,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
			MaxResponseHeaderBytes: maximumHeaderBytes,
		}
	}
	if clone.Timeout == 0 {
		clone.Timeout = defaultRequestTimeout
	}
	if clone.Timeout < 0 || clone.Timeout > maximumRequestTimeout {
		return nil, ErrInvalidConfig
	}
	clone.CheckRedirect = func(*http.Request, []*http.Request) error { return ErrInvalidConfig }
	return &clone, nil
}

func validEndpoint(endpoint *url.URL) bool {
	if endpoint == nil {
		return false
	}
	parsed, err := provider.ParseServiceEndpoint(endpoint.String())
	return err == nil && parsed.String() == endpoint.String()
}

// AdapterID returns the exact configured implementation identity.
func (a *Adapter) AdapterID() string {
	if a == nil {
		return ""
	}
	return a.adapterID
}

// ConfigurationIdentity binds the adapter's non-secret connection authority.
func (a *Adapter) ConfigurationIdentity() string {
	if a == nil {
		return ""
	}
	return a.configurationIdentity
}
func deriveConfigurationIdentity(a *Adapter) string {
	if a == nil || a.endpoint == nil {
		return ""
	}
	contract, version := "open-trestle/openai-responses-adapter", 4
	if a.protocol == ProtocolChatCompletions {
		contract, version = "open-trestle/openai-chat-completions-adapter", 1
	}
	encoded, _ := json.Marshal(struct {
		Contract            string `json:"contract"`
		Version             int    `json:"version"`
		Adapter             string `json:"adapter"`
		Provider            string `json:"provider"`
		Connection          string `json:"connection"`
		Zone                string `json:"zone"`
		Logging             string `json:"logging"`
		Endpoint            string `json:"endpoint"`
		Credential          string `json:"credential"`
		HTTPClient          string `json:"http_client"`
		TimeoutMilliseconds int64  `json:"timeout_milliseconds"`
	}{contract, version, a.adapterID, a.providerID, a.connectionID, a.zone.String(), a.contentLoggingMode.String(), a.endpoint.String(), a.credentialIdentity, a.httpClientIdentity, a.httpClient.Timeout.Milliseconds()})
	if a.credentialMode == CredentialModeNone {
		encoded, _ = json.Marshal(struct {
			Contract       string          `json:"contract"`
			Version        int             `json:"version"`
			Configuration  json.RawMessage `json:"configuration"`
			Protocol       Protocol        `json:"protocol"`
			CredentialMode CredentialMode  `json:"credential_mode"`
		}{"open-trestle/openai-no-auth-adapter", 1, encoded, a.protocol, a.credentialMode})
	}
	if a.requestProfile != "" {
		if !a.validServiceProfile() {
			return ""
		}
		encoded = a.serviceIdentityPreimage(encoded)
	}
	if a.localStructuredOutput {
		encoded, _ = json.Marshal(struct {
			Contract      string          `json:"contract"`
			Version       int             `json:"version"`
			Configuration json.RawMessage `json:"configuration"`
			Enabled       bool            `json:"local_structured_output"`
		}{"open-trestle/openai-local-structured-output-adapter", 1, encoded, true})
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

// defaultHTTPClientIdentity binds the default client: its outer timeout, the
// per-request deadline rule of DefaultClientRequestTimeout, the header bound
// and the minimum TLS version. Version 2 bound a fixed two-minute timeout.
func defaultHTTPClientIdentity() string {
	encoded, _ := json.Marshal(struct {
		Contract              string `json:"contract"`
		Version               int    `json:"version"`
		Timeout               int64  `json:"timeout_milliseconds"`
		RequestTimeout        int64  `json:"request_timeout_milliseconds"`
		RequestTimeoutTokens  int64  `json:"request_timeout_output_tokens"`
		MinimumRequestTimeout int64  `json:"minimum_request_timeout_milliseconds"`
		MaximumHeaders        int64  `json:"maximum_header_bytes"`
		MinimumTLS            uint16 `json:"minimum_tls_version"`
	}{"open-trestle/openai-default-http-client", 3, maximumRequestTimeout.Milliseconds(), defaultRequestTimeout.Milliseconds(), requestTimeoutOutputTokens, defaultRequestTimeout.Milliseconds(), maximumHeaderBytes, tls.VersionTLS12})
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

// DefaultClientRequestTimeout is the deadline the default client gives one
// request whose output allowance is maxOutputTokens: two minutes per 4096
// tokens of allowance, at least two minutes and at most five. A configured
// client keeps its own timeout.
func DefaultClientRequestTimeout(maxOutputTokens uint32) time.Duration {
	scaled := time.Duration(uint64(defaultRequestTimeout/time.Millisecond)*uint64(maxOutputTokens)/requestTimeoutOutputTokens) * time.Millisecond
	return min(max(scaled, defaultRequestTimeout), maximumRequestTimeout)
}

// validSanitizedReceiptReference checks only the closed identity format. Trusted handlers own receipt lineage validation.
func validSanitizedReceiptReference(identity string) bool {
	return validConfigurationIdentity(identity)
}

func validConfigurationIdentity(identity string) bool {
	if len(identity) != sha256.Size*2 || identity != strings.ToLower(identity) {
		return false
	}
	decoded, err := hex.DecodeString(identity)
	if err != nil {
		return false
	}
	for _, value := range decoded {
		if value != 0 {
			return true
		}
	}
	return false
}

// Validate verifies the immutable adapter configuration.
func (a *Adapter) Validate() error {
	if a == nil || !a.protocol.valid() || a.endpoint == nil || a.httpClient == nil || !a.validServiceProfile() || !validEndpoint(a.endpoint) || !validConfigurationIdentity(a.httpClientIdentity) || a.configurationIdentity != deriveConfigurationIdentity(a) {
		return ErrInvalidConfig
	}
	_, err := provider.NewRouteReference(a.zone, a.providerID, a.adapterID, a.connectionID, "model", "")
	locality, localityErr := provider.ClassifyServiceEndpoint(a.endpoint.String())
	zoneMatches := a.zone == provider.ProviderZoneLocal && locality == provider.ServiceEndpointLoopback || a.zone == provider.ProviderZonePrivateRemote && locality == provider.ServiceEndpointRemote || a.zone == provider.ProviderZoneBrokeredRemote && (a.openRouterProfile() || a.requestProfile == RequestProfileOpenCodeGoChatV1 || a.requestProfile == RequestProfileOpenCodeConsoleChatV1)
	zoneMatches = zoneMatches || a.zone == provider.ProviderZonePrivateRemote && a.requestProfile == RequestProfileOllamaSigninChatV1 && locality == provider.ServiceEndpointLoopback
	zoneMatches = zoneMatches || a.zone == provider.ProviderZoneSubscriptionOAuth && a.validChatGPTPlanProfile()
	if err != nil || localityErr != nil || !zoneMatches || a.localStructuredOutput && (a.protocol != ProtocolChatCompletions || a.requestProfile != "" || a.zone != provider.ProviderZoneLocal || locality != provider.ServiceEndpointLoopback) || !validCredentialAuthority(a.credentialMode, a.credentials, a.credentialIdentity, a.zone, locality, a.requestProfile) || a.contentLoggingMode.Validate() != nil || a.httpClient.Timeout <= 0 || a.httpClient.Timeout > maximumRequestTimeout {
		return ErrInvalidConfig
	}
	return nil
}

// DispatchRoute sends only local content through the generic gateway boundary.
func (a *Adapter) DispatchRoute(ctx context.Context, request gateway.RouteDispatchRequest) gateway.RouteDispatchResult {
	return a.dispatchRoute(ctx, request, modelhandler.SanitizedDispatchProof{})
}

// DispatchSanitizedRoute sends remote content only with a jointly validated egress proof.
func (a *Adapter) DispatchSanitizedRoute(ctx context.Context, request gateway.RouteDispatchRequest, proof modelhandler.SanitizedDispatchProof) gateway.RouteDispatchResult {
	if proof.ValidateRequest(request.Authorization().ReviewScopeIdentity(), request.Request().Identity()) != nil {
		return failed(gateway.RouteFailurePolicyDenied, gateway.RouteReplayNotDispatched, 0)
	}
	return a.dispatchRoute(ctx, request, proof)
}

func (a *Adapter) dispatchRoute(ctx context.Context, request gateway.RouteDispatchRequest, proof modelhandler.SanitizedDispatchProof) gateway.RouteDispatchResult {
	if nilInterface(ctx) {
		return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayNotDispatched, 0)
	}
	if ctx.Err() != nil {
		return failed(gateway.RouteFailureCancelled, gateway.RouteReplayNotDispatched, 0)
	}
	if a == nil || a.Validate() != nil || request.Validate() != nil {
		return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayNotDispatched, 0)
	}
	authorization := request.Authorization()
	if authorization.ContentLoggingMode() != a.contentLoggingMode || a.requestProfile != "" && !a.serviceProfileRecordMatches(authorization.RouteRecordIdentity()) {
		return failed(gateway.RouteFailurePolicyDenied, gateway.RouteReplayNotDispatched, 0)
	}
	scopeIdentity, err := review.ModelRequestReviewScopeIdentity(request.Request())
	if err != nil || scopeIdentity != authorization.ReviewScopeIdentity() {
		return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayNotDispatched, 0)
	}
	if a.requestProfile != "" && !a.serviceProofMatches(proof, authorization.ReviewScopeIdentity(), request.Request().Identity()) {
		return failed(gateway.RouteFailurePolicyDenied, gateway.RouteReplayNotDispatched, 0)
	}
	return a.executeWithDispatchProof(ctx, authorization.RouteReference(), authorization.MaxOutputTokens(), request.Request(), proof.ReceiptIdentity(), proof, authorization.CostBudget())
}

func (a *Adapter) execute(
	ctx context.Context,
	route provider.RouteReference,
	maxOutputTokens uint32,
	providerRequest provider.Request,
) gateway.RouteDispatchResult {
	return a.executeWithSanitizedReceipt(ctx, route, maxOutputTokens, providerRequest, "")
}

func (a *Adapter) executeWithSanitizedReceipt(
	ctx context.Context,
	route provider.RouteReference,
	maxOutputTokens uint32,
	providerRequest provider.Request,
	receiptIdentity string,
) gateway.RouteDispatchResult {
	return a.executeWithDispatchProof(ctx, route, maxOutputTokens, providerRequest, receiptIdentity, modelhandler.SanitizedDispatchProof{}, provider.ModelCostBudget{})
}

func (a *Adapter) executeWithDispatchProof(
	ctx context.Context,
	route provider.RouteReference,
	maxOutputTokens uint32,
	providerRequest provider.Request,
	receiptIdentity string,
	proof modelhandler.SanitizedDispatchProof,
	approvedBudget provider.ModelCostBudget,
) gateway.RouteDispatchResult {
	if nilInterface(ctx) {
		return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayNotDispatched, 0)
	}
	if ctx.Err() != nil {
		return failed(gateway.RouteFailureCancelled, gateway.RouteReplayNotDispatched, 0)
	}
	if a == nil || a.Validate() != nil || route.Validate() != nil || providerRequest.Validate() != nil ||
		maxOutputTokens == 0 || !a.routeMatches(route) || !utf8.Valid(providerRequest.Payload()) {
		return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayNotDispatched, 0)
	}
	plan := a.requestProfile == RequestProfileChatGPTPlanResponsesV1
	if plan && a.planPaused.Load() {
		return failed(gateway.RouteFailurePaymentRequired, gateway.RouteReplayNotDispatched, 0)
	}
	reviewScopeIdentity, scopeErr := review.ModelRequestReviewScopeIdentity(providerRequest)
	if scopeErr != nil {
		return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayNotDispatched, 0)
	}
	if !a.serviceProfileMatches(route) || a.requestProfile != "" && (!a.serviceProofMatches(proof, reviewScopeIdentity, providerRequest.Identity()) || receiptIdentity != proof.ReceiptIdentity()) {
		return failed(gateway.RouteFailurePolicyDenied, gateway.RouteReplayNotDispatched, 0)
	}
	payload := providerRequest.Payload()
	candidatePayload, candidateErr := review.SanitizedCandidatePayload(providerRequest, reviewScopeIdentity)
	verificationPayload, verificationErr := review.SanitizedVerificationPayload(providerRequest, reviewScopeIdentity)
	if route.Zone() == provider.ProviderZoneLocal {
		switch {
		case candidateErr == nil:
			payload = candidatePayload
		case verificationErr == nil:
			payload = verificationPayload
		default:
			local, localErr := review.LocalVerificationPayload(providerRequest, reviewScopeIdentity, route.Zone())
			if localErr == nil {
				payload = local
			} else if review.ValidateCandidateModelRequest(providerRequest, reviewScopeIdentity) == nil || review.ValidateVerificationModelRequest(providerRequest, reviewScopeIdentity) == nil {
				return failed(gateway.RouteFailurePolicyDenied, gateway.RouteReplayNotDispatched, 0)
			}
		}
	} else {
		if !validSanitizedReceiptReference(receiptIdentity) {
			return failed(gateway.RouteFailurePolicyDenied, gateway.RouteReplayNotDispatched, 0)
		}
		switch {
		case candidateErr == nil:
			payload = candidatePayload
		case verificationErr == nil:
			payload = verificationPayload
		default:
			return failed(gateway.RouteFailurePolicyDenied, gateway.RouteReplayNotDispatched, 0)
		}
	}
	instructions, err := review.TrustedModelRequestInstructions(payload)
	if err != nil {
		return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayNotDispatched, 0)
	}
	structured := a.localStructuredOutput || a.structuredVerification() && candidateErr != nil && verificationErr == nil
	if structured {
		format, err := localStructuredResponseFormat(payload)
		if err != nil {
			return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayNotDispatched, 0)
		}
		framing, err := json.Marshal(struct {
			Format *chatResponseFormat `json:"response_format"`
		}{format})
		baseline, budgetErr := review.ModelRequestBudget(providerRequest, approvedBudget)
		// This is a byte-based reservation, not exact tokenizer accounting. It
		// covers the user payload, the trusted system channel, and the schema
		// framing.
		required := max(uint64(baseline.EstimatedInputTokens()), uint64(len(payload))+uint64(len(instructions))+uint64(len(framing))+256)
		if err != nil || budgetErr != nil || uint64(approvedBudget.EstimatedInputTokens()) < required {
			return failed(gateway.RouteFailurePolicyDenied, gateway.RouteReplayNotDispatched, 0)
		}
	}
	if !a.serviceProfileMatches(route) || a.requestProfile != "" && (!a.serviceProofMatches(proof, reviewScopeIdentity, providerRequest.Identity()) || receiptIdentity != proof.ReceiptIdentity()) {
		return failed(gateway.RouteFailurePolicyDenied, gateway.RouteReplayNotDispatched, 0)
	}
	var credentials Authorizer
	if a.credentialMode == CredentialModeBearer {
		var failure gateway.RouteFailureClass
		if credentials, failure = a.credential(ctx); failure != 0 {
			return failed(failure, gateway.RouteReplayNotDispatched, 0)
		}
	}
	requestContext := ctx
	if a.scaledTimeout {
		var cancel context.CancelFunc
		requestContext, cancel = context.WithTimeout(ctx, DefaultClientRequestTimeout(maxOutputTokens))
		defer cancel()
	}
	// stop ends a plan stream at the client-side output limit.
	requestContext, stop := context.WithCancel(requestContext)
	defer stop()
	// send builds and sends the request, with or without the output schema.
	send := func(structured bool) (*http.Response, *gateway.RouteDispatchResult) {
		stopped := func(failure gateway.RouteFailureClass, replay gateway.RouteReplaySafety) (*http.Response, *gateway.RouteDispatchResult) {
			result := failed(failure, replay, 0)
			return nil, &result
		}
		request, err := a.newRequest(requestContext, credentials, modelSelector(route), maxOutputTokens, instructions, payload, structured)
		if err != nil {
			return stopped(gateway.RouteFailureInvalidResponse, gateway.RouteReplayNotDispatched)
		}
		if !a.serviceProfileMatches(route) || a.requestProfile != "" && (!a.serviceProofMatches(proof, reviewScopeIdentity, providerRequest.Identity()) || receiptIdentity != proof.ReceiptIdentity()) {
			return stopped(gateway.RouteFailurePolicyDenied, gateway.RouteReplayNotDispatched)
		}
		if a.requestProfile == RequestProfileOpenCodeConsoleChatV1 && a.setOpenCodeConsoleHeaders(request, proof, reviewScopeIdentity, providerRequest.Identity()) != nil {
			return stopped(gateway.RouteFailurePolicyDenied, gateway.RouteReplayNotDispatched)
		}
		if a.requestProfile == RequestProfileOpenCodeGoChatV1 && a.setOpenCodeGoHeaders(request, proof, reviewScopeIdentity, providerRequest.Identity()) != nil {
			return stopped(gateway.RouteFailurePolicyDenied, gateway.RouteReplayNotDispatched)
		}
		response, err := a.httpClient.Do(request)
		if err != nil {
			failure := gateway.RouteFailureTransport
			if errors.Is(err, context.DeadlineExceeded) {
				failure = gateway.RouteFailureTimeout
			} else if ctx.Err() != nil {
				failure = gateway.RouteFailureCancelled
			}
			return stopped(failure, gateway.RouteReplayOutcomeUnknown)
		}
		if response == nil {
			return stopped(gateway.RouteFailureTransport, gateway.RouteReplayOutcomeUnknown)
		}
		return response, nil
	}
	response, stopped := send(structured)
	// A model can accept structured output and still refuse this schema. A
	// rejected request had no effect, so it is sent once more without the
	// schema; the answer is validated the same way either way.
	if stopped == nil && structured && (response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusUnprocessableEntity) {
		drainAndClose(response.Body)
		response, stopped = send(false)
	}
	if stopped != nil {
		return *stopped
	}
	if plan {
		return a.planResult(ctx, response, route, maxOutputTokens, stop)
	}
	if response.StatusCode != http.StatusOK {
		return classifyHTTPFailure(response)
	}
	content, readErr := readBounded(response)
	if readErr != nil {
		return failed(bodyReadFailure(ctx, readErr), gateway.RouteReplayOutcomeUnknown, 0)
	}
	var normalized provider.Response
	if a.requestProfile == RequestProfileOpenCodeConsoleChatV1 {
		normalized, err = normalizeOpenCodeConsoleResponse(content, route)
	} else if a.requestProfile == RequestProfileOpenCodeGoChatV1 {
		normalized, err = normalizeOpenCodeGoResponse(content, route)
	} else if a.requestProfile == RequestProfileOllamaSigninChatV1 {
		normalized, err = normalizeOllamaSigninResponse(content, route)
	} else {
		normalized, err = a.normalizeProviderResponse(content, route)
	}
	if errors.Is(err, errModelOutputExhausted) {
		// The provider completed the request and may have reported what it
		// consumed; settle the attempt from that usage, as for a success.
		return failedWithUsage(gateway.RouteFailureOutputExhausted, gateway.RouteReplayOutcomeUnknown, exhaustedUsage(err))
	}
	if err != nil {
		return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayOutcomeUnknown, 0)
	}
	result, err := gateway.NewSuccessfulRouteDispatchResult(normalized)
	if err != nil {
		return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayOutcomeUnknown, 0)
	}
	return result
}

// credential returns the bearer credential for one request: the API key, or
// for a ChatGPT plan adapter the sign-in's access token. A failure refuses
// the request before it is sent; a temporary ChatGPT sign-in failure is a
// transport failure, so the credentials are kept and the request may be
// retried, and an account whose usage-limit pause is in force is refused as a
// usage limit.
func (a *Adapter) credential(ctx context.Context) (Authorizer, gateway.RouteFailureClass) {
	var credentials Authorizer
	var err error
	if a.requestProfile == RequestProfileChatGPTPlanResponsesV1 {
		credentials, err = a.planTokens.PlanToken(ctx)
	} else {
		var key APIKey
		if key, err = a.credentials.Retrieve(ctx); err == nil {
			credentials, err = key, key.Validate()
		}
	}
	switch {
	case ctx.Err() != nil:
		return nil, gateway.RouteFailureCancelled
	case errors.Is(err, chatgpt.ErrTemporary):
		return nil, gateway.RouteFailureTransport
	case errors.Is(err, chatgpt.ErrPlanPaused):
		return nil, gateway.RouteFailurePaymentRequired
	case err != nil || nilInterface(credentials):
		return nil, gateway.RouteFailureAuthentication
	}
	return credentials, 0
}

func (a *Adapter) routeMatches(route provider.RouteReference) bool {
	return route.AdapterID() == a.adapterID && route.ProviderID() == a.providerID &&
		route.ConnectionID() == a.connectionID && route.Zone() == a.zone
}

// requestWire is a Responses request. A ChatGPT plan request streams and
// sends no max_output_tokens; every other request sends it and does not
// stream.
type requestWire struct {
	Model           string         `json:"model"`
	Instructions    string         `json:"instructions"`
	Input           []requestInput `json:"input"`
	MaxOutputTokens uint32         `json:"max_output_tokens,omitempty"`
	Store           bool           `json:"store"`
	Stream          bool           `json:"stream,omitempty"`
}
type requestInput struct {
	Role    string                `json:"role"`
	Content []requestInputContent `json:"content"`
}
type requestInputContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (a *Adapter) newRequest(
	ctx context.Context,
	credentials Authorizer,
	model string,
	maxOutputTokens uint32,
	instructions string,
	payload []byte,
	structured bool,
) (*http.Request, error) {
	if strings.TrimSpace(instructions) == "" {
		return nil, errors.New("invalid model request instructions")
	}
	var wire any
	path := "/responses"
	if a.protocol == ProtocolChatCompletions {
		path = "/chat/completions"
		chat := chatRequestWire{Model: model, Messages: []chatRequestMessage{{Role: "system", Content: instructions}, {Role: "user", Content: string(payload)}}, MaxTokens: maxOutputTokens, Stream: false}
		if effort := a.reasoningEffort(); effort != "" {
			chat.Reasoning = &chatReasoning{Effort: effort}
		}
		if structured {
			format, err := localStructuredResponseFormat(payload)
			if err != nil {
				return nil, err
			}
			chat.ResponseFormat = format
		}
		wire = chat
	} else {
		responses := requestWire{
			Model:        model,
			Instructions: instructions,
			Input: []requestInput{{
				Role:    "user",
				Content: []requestInputContent{{Type: "input_text", Text: string(payload)}},
			}},
			MaxOutputTokens: maxOutputTokens,
			Store:           false,
		}
		if a.requestProfile == RequestProfileChatGPTPlanResponsesV1 {
			responses.MaxOutputTokens, responses.Stream = 0, true
		}
		wire = responses
	}
	if a.openRouterProfile() {
		wire = openRouterChatRequestWire{
			chatRequestWire: wire.(chatRequestWire),
			Provider:        a.openRouterPreferences(),
		}
	}
	content, err := json.Marshal(wire)
	if err != nil {
		return nil, err
	}
	requestURL := *a.endpoint
	requestURL.Path += path
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, requestURL.String(), bytes.NewReader(content))
	if err != nil {
		return nil, err
	}
	if a.credentialMode == CredentialModeBearer {
		if err := credentials.Authorize(request); err != nil {
			return nil, err
		}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	if a.requestProfile == RequestProfileChatGPTPlanResponsesV1 {
		request.Header.Set("Accept", "text/event-stream")
	}
	return request, nil
}

// classifyHTTPFailure maps a non-200 answer of every request profile but the
// ChatGPT plan, whose documented error codes planResult reads, to one closed
// class by its status alone. The body is discarded unread: provider
// error text is untrusted and never reaches a result, record or log. A status
// that rejects the request as sent (400 and 422 for its content, such as an
// unknown model ID or an unsupported parameter, 405 and 415 for a method or
// media type the endpoint does not take) is request_rejected; a status no
// class names stays invalid_response, an unexpected answer.
func classifyHTTPFailure(response *http.Response) gateway.RouteDispatchResult {
	if response == nil {
		return failed(gateway.RouteFailureTransport, gateway.RouteReplayOutcomeUnknown, 0)
	}
	drainAndClose(response.Body)
	return statusFailure(response.StatusCode, response.Header)
}

// statusFailure is the class classifyHTTPFailure gives a non-200 status.
func statusFailure(status int, header http.Header) gateway.RouteDispatchResult {
	switch status {
	case http.StatusBadRequest, http.StatusMethodNotAllowed, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return failed(gateway.RouteFailureRequestRejected, gateway.RouteReplayNoSideEffect, 0)
	case http.StatusUnauthorized:
		return failed(gateway.RouteFailureAuthentication, gateway.RouteReplayNoSideEffect, 0)
	case http.StatusPaymentRequired:
		return failed(gateway.RouteFailurePaymentRequired, gateway.RouteReplayNoSideEffect, 0)
	case http.StatusForbidden:
		return failed(gateway.RouteFailureAuthorization, gateway.RouteReplayNoSideEffect, 0)
	case http.StatusNotFound:
		return failed(gateway.RouteFailureModelUnavailable, gateway.RouteReplayNoSideEffect, 0)
	case http.StatusGone:
		return failed(gateway.RouteFailureModelRetired, gateway.RouteReplayNoSideEffect, 0)
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return failed(gateway.RouteFailureTimeout, gateway.RouteReplayOutcomeUnknown, 0)
	case http.StatusTooManyRequests:
		return rateLimited(retryAfterMilliseconds(header.Get("Retry-After")))
	case http.StatusRequestEntityTooLarge:
		return failed(gateway.RouteFailureBudgetExhausted, gateway.RouteReplayNoSideEffect, 0)
	case http.StatusServiceUnavailable:
		// Only a 503 that names how long to wait is a refusal before
		// processing; without a delay in seconds it is a server failure.
		if retryAfter := retryAfterMilliseconds(header.Get("Retry-After")); retryAfter != 0 {
			return rateLimited(retryAfter)
		}
	}
	if status >= 500 {
		return failed(gateway.RouteFailureProviderServer, gateway.RouteReplayOutcomeUnknown, 0)
	}
	return failed(gateway.RouteFailureInvalidResponse, gateway.RouteReplayNoSideEffect, 0)
}

func retryAfterMilliseconds(value string) uint32 {
	seconds, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
	if err != nil || seconds == 0 {
		return 0
	}
	const maximum = ^uint32(0)
	if seconds > uint64(maximum)/1000 {
		return maximum
	}
	return uint32(seconds * 1000)
}

var errInvalidResponseBody = errors.New("invalid OpenAI response body")

// errModelOutputExhausted is a completed response that stopped at the output
// token limit with no answer text, or with answer text that is not a complete
// JSON value, typically because a reasoning model spent most or all of the
// allowance on its trace. It is classified apart from malformed
// output so operators can see that the output allowance, not the model's
// document shape, ended the request.
var errModelOutputExhausted = errors.New("model output allowance exhausted before the answer was finished")

// outputExhaustedError is errModelOutputExhausted with the usage the provider
// reported on the exhausted response. The usage passed the same checks as a
// successful response's usage; usage that fails them, or none, is unknown, so
// the failure class never depends on the usage.
type outputExhaustedError struct{ usage provider.RouteTokenUsage }

func (e outputExhaustedError) Error() string        { return errModelOutputExhausted.Error() }
func (e outputExhaustedError) Is(target error) bool { return target == errModelOutputExhausted }

// exhaustedWithUsage returns errModelOutputExhausted carrying usage, or
// unknown usage when normalizing it failed.
func exhaustedWithUsage(usage provider.RouteTokenUsage, err error) error {
	if err != nil {
		usage = provider.NewUnknownRouteTokenUsage()
	}
	return outputExhaustedError{usage: usage}
}

// exhaustedUsage returns the reported usage an exhausted-response error
// carries, and unknown usage for any other error.
func exhaustedUsage(err error) provider.RouteTokenUsage {
	var exhausted outputExhaustedError
	if errors.As(err, &exhausted) {
		return exhausted.usage
	}
	return provider.NewUnknownRouteTokenUsage()
}

// unfinishedAnswer reports whether the answer parts of a length-stopped
// response hold text that is not a complete JSON value and no refusal: an
// answer the model did not finish before the output limit.
func unfinishedAnswer(parts []provider.ResponsePart) bool {
	text := false
	for _, part := range parts {
		switch part.Kind() {
		case provider.ResponsePartRefusal:
			return false
		case provider.ResponsePartAssistantText:
			text = true
		}
	}
	return text
}

// errNoOutputParts is a response with no answer part (for example only a
// reasoning item). It is refused like any malformed response unless the
// response stopped at the output limit.
var errNoOutputParts = errors.New("OpenAI response has no answer part")

// readBounded returns the transport read error when the body could not be read, or
// errInvalidResponseBody when the body was read but violated the size contract.
func readBounded(response *http.Response) ([]byte, error) {
	if response == nil || response.Body == nil || response.ContentLength > maximumResponseBytes {
		if response != nil {
			drainAndClose(response.Body)
		}
		return nil, errInvalidResponseBody
	}
	content, err := io.ReadAll(io.LimitReader(response.Body, maximumResponseBytes+1))
	closeErr := response.Body.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil || len(content) == 0 || len(content) > maximumResponseBytes {
		return nil, errInvalidResponseBody
	}
	return content, nil
}

// bodyReadFailure keeps timeout and caller cancellation distinct from malformed bodies,
// matching the classification already applied to failures before response headers.
func bodyReadFailure(ctx context.Context, err error) gateway.RouteFailureClass {
	if errors.Is(err, errInvalidResponseBody) {
		return gateway.RouteFailureInvalidResponse
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return gateway.RouteFailureTimeout
	}
	if ctx.Err() != nil {
		return gateway.RouteFailureCancelled
	}
	return gateway.RouteFailureTransport
}

type responseWire struct {
	ID                string                 `json:"id"`
	Object            string                 `json:"object"`
	Status            string                 `json:"status"`
	Model             string                 `json:"model"`
	Output            []json.RawMessage      `json:"output"`
	Usage             *usageWire             `json:"usage"`
	IncompleteDetails *incompleteDetailsWire `json:"incomplete_details"`
}
type incompleteDetailsWire struct {
	Reason string `json:"reason"`
}
type usageWire struct {
	InputTokens        uint64                  `json:"input_tokens"`
	OutputTokens       uint64                  `json:"output_tokens"`
	TotalTokens        uint64                  `json:"total_tokens"`
	InputTokenDetails  *inputTokenDetailsWire  `json:"input_tokens_details"`
	OutputTokenDetails *outputTokenDetailsWire `json:"output_tokens_details"`
}
type inputTokenDetailsWire struct {
	CachedTokens uint64 `json:"cached_tokens"`
}
type outputTokenDetailsWire struct {
	ReasoningTokens uint64 `json:"reasoning_tokens"`
}
type outputHeaderWire struct {
	Type string `json:"type"`
}
type messageWire struct {
	ID      string               `json:"id"`
	Type    string               `json:"type"`
	Status  string               `json:"status"`
	Role    string               `json:"role"`
	Content []messageContentWire `json:"content"`
}
type reasoningWire struct {
	ID      string                 `json:"id"`
	Type    string                 `json:"type"`
	Status  string                 `json:"status"`
	Summary []reasoningSummaryWire `json:"summary"`
}
type reasoningSummaryWire struct {
	Type string `json:"type"`
	Text string `json:"text"`
}
type messageContentWire struct {
	Type    string `json:"type"`
	Text    string `json:"text"`
	Refusal string `json:"refusal"`
}

func modelSelector(route provider.RouteReference) string {
	if route.ModelVersion() != "" {
		return route.ModelVersion()
	}
	return route.ModelID()
}

func normalizeResponse(content []byte, route provider.RouteReference) (provider.Response, error) {
	// The decoder would silently replace invalid UTF-8 with U+FFFD, rewriting model output.
	if !utf8.Valid(content) {
		return provider.Response{}, ErrInvalidConfig
	}
	if err := validateJSONShape(content); err != nil {
		return provider.Response{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	var wire responseWire
	if err := decoder.Decode(&wire); err != nil {
		return provider.Response{}, err
	}
	if err := requireJSONEOF(decoder); err != nil {
		return provider.Response{}, err
	}
	if wire.ID == "" || len(wire.ID) > 512 || wire.Object != "response" || wire.Model != modelSelector(route) || len(wire.Output) > maximumOutputItems {
		return provider.Response{}, ErrInvalidConfig
	}
	finish, err := finishReason(wire)
	if err != nil {
		return provider.Response{}, err
	}
	parts, err := normalizeOutput(wire.Output, wire.Status)
	if finish == provider.ResponseFinishLength && (errors.Is(err, errNoOutputParts) || err == nil && unfinishedAnswer(parts)) {
		return provider.Response{}, exhaustedWithUsage(normalizeUsage(wire.Usage))
	}
	if errors.Is(err, errNoOutputParts) {
		return provider.Response{}, ErrInvalidConfig
	}
	if err != nil {
		return provider.Response{}, err
	}
	usage, err := normalizeUsage(wire.Usage)
	if err != nil {
		return provider.Response{}, err
	}
	return provider.NewResponse(provider.CapabilityReviewV1, finish, parts, usage)
}

func finishReason(wire responseWire) (provider.ResponseFinishReason, error) {
	switch wire.Status {
	case "completed":
		if wire.IncompleteDetails != nil && wire.IncompleteDetails.Reason != "" {
			return 0, ErrInvalidConfig
		}
		return provider.ResponseFinishStop, nil
	case "incomplete":
		if wire.IncompleteDetails == nil {
			return 0, ErrInvalidConfig
		}
		switch wire.IncompleteDetails.Reason {
		case "max_output_tokens":
			return provider.ResponseFinishLength, nil
		case "content_filter":
			return provider.ResponseFinishContentFilter, nil
		default:
			return 0, ErrInvalidConfig
		}
	default:
		return 0, ErrInvalidConfig
	}
}

func normalizeOutput(output []json.RawMessage, responseStatus string) ([]provider.ResponsePart, error) {
	parts := make([]provider.ResponsePart, 0)
	for _, raw := range output {
		var header outputHeaderWire
		if err := json.Unmarshal(raw, &header); err != nil {
			return nil, err
		}
		switch header.Type {
		case "reasoning":
			var reasoning reasoningWire
			if err := json.Unmarshal(raw, &reasoning); err != nil || !validReasoning(reasoning) {
				return nil, ErrInvalidConfig
			}
			continue
		case "message":
			var message messageWire
			if err := json.Unmarshal(raw, &message); err != nil || message.ID == "" || len(message.ID) > 512 ||
				message.Role != "assistant" || (message.Status != "completed" && message.Status != "incomplete") ||
				responseStatus == "completed" && message.Status != "completed" || len(message.Content) > maximumOutputItems {
				return nil, ErrInvalidConfig
			}
			for _, item := range message.Content {
				part, err := normalizeContent(item)
				if err != nil {
					return nil, err
				}
				parts = append(parts, part)
				if len(parts) > maximumOutputItems {
					return nil, ErrInvalidConfig
				}
			}
		default:
			return nil, ErrInvalidConfig
		}
	}
	if len(parts) == 0 {
		return nil, errNoOutputParts
	}
	return parts, nil
}

func validReasoning(reasoning reasoningWire) bool {
	if reasoning.ID == "" || len(reasoning.ID) > 512 || reasoning.Summary == nil ||
		(reasoning.Status != "" && reasoning.Status != "completed" && reasoning.Status != "incomplete") ||
		len(reasoning.Summary) > maximumOutputItems {
		return false
	}
	for _, summary := range reasoning.Summary {
		if summary.Type != "summary_text" || summary.Text == "" {
			return false
		}
	}
	return true
}

func normalizeContent(item messageContentWire) (provider.ResponsePart, error) {
	switch item.Type {
	case "output_text":
		if item.Text == "" || item.Refusal != "" {
			return provider.ResponsePart{}, ErrInvalidConfig
		}
		if json.Valid([]byte(item.Text)) {
			return provider.NewResponsePart(provider.ResponsePartStructuredData, "application/json", []byte(item.Text))
		}
		return provider.NewResponsePart(provider.ResponsePartAssistantText, "text/plain; charset=utf-8", []byte(item.Text))
	case "refusal":
		if item.Refusal == "" || item.Text != "" {
			return provider.ResponsePart{}, ErrInvalidConfig
		}
		return provider.NewResponsePart(provider.ResponsePartRefusal, "text/plain; charset=utf-8", []byte(item.Refusal))
	default:
		return provider.ResponsePart{}, ErrInvalidConfig
	}
}

func normalizeUsage(wire *usageWire) (provider.RouteTokenUsage, error) {
	if wire == nil {
		return provider.NewUnknownRouteTokenUsage(), nil
	}
	cached := uint64(0)
	if wire.InputTokenDetails != nil {
		cached = wire.InputTokenDetails.CachedTokens
	}
	if wire.InputTokens > ^uint64(0)-wire.OutputTokens || wire.TotalTokens != wire.InputTokens+wire.OutputTokens {
		return provider.RouteTokenUsage{}, ErrInvalidConfig
	}
	return provider.NewRouteTokenUsage(wire.InputTokens, wire.OutputTokens, cached)
}

func validateJSONShape(content []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(content))
	if err := scanJSONValue(decoder); err != nil {
		return err
	}
	return requireJSONEOF(decoder)
}

func scanJSONValue(decoder *json.Decoder) error {
	return scanJSONValueWithKeys(decoder, canonicalResponseKey)
}

func scanJSONValueWithKeys(decoder *json.Decoder, validKey func(string) bool) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		keys := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok || !validKey(key) {
				return ErrInvalidConfig
			}
			folded := strings.ToLower(key)
			if _, exists := keys[folded]; exists {
				return ErrInvalidConfig
			}
			keys[folded] = struct{}{}
			if err := scanJSONValueWithKeys(decoder, validKey); err != nil {
				return err
			}
		}
		return consumeDelimiter(decoder, '}')
	case '[':
		for decoder.More() {
			if err := scanJSONValueWithKeys(decoder, validKey); err != nil {
				return err
			}
		}
		return consumeDelimiter(decoder, ']')
	default:
		return ErrInvalidConfig
	}
}

func canonicalResponseKey(key string) bool {
	if key == "" {
		return false
	}
	for _, value := range key {
		if value >= 'A' && value <= 'Z' || value < 0x20 || value == 0x7f {
			return false
		}
	}
	return true
}

func consumeDelimiter(decoder *json.Decoder, expected json.Delim) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if delimiter, ok := token.(json.Delim); !ok || delimiter != expected {
		return ErrInvalidConfig
	}
	return nil
}

func requireJSONEOF(decoder *json.Decoder) error {
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		if err != nil {
			return err
		}
		return ErrInvalidConfig
	}
	return nil
}

// rateLimited is a provider's refusal before processing the request (HTTP 429,
// or a 503 that names a Retry-After). The provider processed nothing, so the
// attempt consumed nothing: its usage is known zero, never assumed for any
// other failure.
func rateLimited(retryAfter uint32) gateway.RouteDispatchResult {
	zero, _ := provider.NewRouteTokenUsage(0, 0, 0)
	result, _ := gateway.NewFailedRouteDispatchResult(gateway.RouteFailureRateLimited, gateway.RouteReplayNoSideEffect, zero, retryAfter)
	return result
}

func failed(failure gateway.RouteFailureClass, safety gateway.RouteReplaySafety, retryAfter uint32) gateway.RouteDispatchResult {
	result, _ := gateway.NewFailedRouteDispatchResult(
		failure,
		safety,
		provider.NewUnknownRouteTokenUsage(),
		retryAfter,
	)
	return result
}

// failedWithUsage is a failure whose response reported usage. Usage the
// gateway refuses falls back to unknown, so the failure is still recorded.
func failedWithUsage(failure gateway.RouteFailureClass, safety gateway.RouteReplaySafety, usage provider.RouteTokenUsage) gateway.RouteDispatchResult {
	result, err := gateway.NewFailedRouteDispatchResult(failure, safety, usage, 0)
	if err != nil {
		return failed(failure, safety, 0)
	}
	return result
}

func drainAndClose(body io.ReadCloser) {
	if body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(body, maximumErrorBodyBytes))
	_ = body.Close()
}

func nilInterface(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}

func writeRedacted(state fmt.State, verb rune, normal, detailed string) {
	value := normal
	if verb == 'q' {
		value = strconv.Quote(normal)
	} else if verb == 'v' && state.Flag('#') {
		value = detailed
	}
	_, _ = state.Write([]byte(value))
}

func (a *Adapter) String() string {
	if a != nil && a.protocol == ProtocolChatCompletions {
		return "OpenAI Chat Completions adapter"
	}
	return "OpenAI Responses adapter"
}
func (a *Adapter) GoString() string { return "openai.Adapter{<redacted>}" }
func (a *Adapter) Format(state fmt.State, verb rune) {
	writeRedacted(state, verb, a.String(), "openai.Adapter{<redacted>}")
}

var _ gateway.RouteDispatcher = (*Adapter)(nil)
var _ modelhandler.SanitizedRouteDispatcher = (*Adapter)(nil)
