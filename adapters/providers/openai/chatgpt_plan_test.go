package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/provider"
)

// planCanary is part of the synthetic access token, which may appear only in
// the Authorization header.
const planCanary = "CANARY-plan-9d41"

type planToken struct{}

func (planToken) Authorize(request *http.Request) error {
	request.Header.Set("Authorization", "Bearer access-"+planCanary)
	return nil
}

type planTokenSource struct {
	err   error
	calls atomic.Int32
}

func (s *planTokenSource) PlanToken(context.Context) (Authorizer, error) {
	s.calls.Add(1)
	if s.err != nil {
		return nil, s.err
	}
	return planToken{}, nil
}

func chatGPTPlanConfig(tokens PlanTokenSource) Config {
	return Config{RequestProfile: RequestProfileChatGPTPlanResponsesV1, Protocol: ProtocolResponses, AdapterID: "chatgpt-plan-generation", ProviderID: provider.ChatGPTPlanProviderID, ConnectionID: "chatgpt-plan/generation", Zone: provider.ProviderZoneSubscriptionOAuth, ContentLoggingMode: provider.ContentLoggingDisabled, Endpoint: "https://api.openai.com/v1", CredentialIdentity: strings.Repeat("a", 64), PlanTokens: tokens}
}

func planRoute(t *testing.T) provider.RouteReference {
	t.Helper()
	route, err := provider.NewRouteReference(provider.ProviderZoneSubscriptionOAuth, provider.ChatGPTPlanProviderID, "chatgpt-plan-generation", "chatgpt-plan/generation", "gpt-6.1-sol", "")
	if err != nil {
		t.Fatal(err)
	}
	return route
}

// planFixture is a plan adapter whose client reaches handler in place of
// api.openai.com, and the plan failures it reported.
type planFixture struct {
	adapter  *Adapter
	tokens   *planTokenSource
	mu       sync.Mutex
	failures []*chatgpt.PlanError
}

func newPlanFixture(t *testing.T, handler http.HandlerFunc) *planFixture {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	transport := server.Client().Transport.(*http.Transport).Clone()
	transport.TLSClientConfig = transport.TLSClientConfig.Clone()
	transport.TLSClientConfig.ServerName = serverURL.Hostname()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, serverURL.Host)
	}
	fixture := &planFixture{tokens: &planTokenSource{}}
	config := chatGPTPlanConfig(fixture.tokens)
	config.HTTPClient, config.HTTPClientIdentity = &http.Client{Transport: transport, Timeout: 10 * time.Second}, strings.Repeat("b", 64)
	config.OnPlanFailure = func(err *chatgpt.PlanError) {
		fixture.mu.Lock()
		defer fixture.mu.Unlock()
		fixture.failures = append(fixture.failures, err)
	}
	fixture.adapter, err = New(config)
	if err != nil {
		t.Fatal(err)
	}
	return fixture
}

// dispatch sends one plan request built by the adapter and reads its answer
// as dispatch does.
func (f *planFixture) dispatch(t *testing.T, maxOutputTokens uint32) gateway.RouteDispatchResult {
	t.Helper()
	return f.dispatchThen(t, context.Background(), maxOutputTokens, func() {})
}

// dispatchThen is dispatch with ctx, calling headers once the answer's
// headers arrived.
func (f *planFixture) dispatchThen(t *testing.T, ctx context.Context, maxOutputTokens uint32, headers func()) gateway.RouteDispatchResult {
	t.Helper()
	requestContext, stop := context.WithCancel(ctx)
	defer stop()
	request, err := f.adapter.newRequest(requestContext, planToken{}, "gpt-6.1-sol", maxOutputTokens, "trusted instructions", []byte(`{"task":"fixture"}`), false)
	if err != nil {
		t.Fatal(err)
	}
	response, err := f.adapter.httpClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	headers()
	return f.adapter.planResult(ctx, response, planRoute(t), maxOutputTokens, stop)
}

// failure returns the one plan failure reported since the last call.
func (f *planFixture) failure(t *testing.T) *chatgpt.PlanError {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.failures) != 1 {
		t.Fatalf("reported plan failures = %d, want 1", len(f.failures))
	}
	failure := f.failures[0]
	f.failures = nil
	if text := fmt.Sprintf("%v %+v", failure, *failure); strings.Contains(text, planCanary) {
		t.Fatalf("plan failure holds the access token: %s", text)
	}
	return failure
}

func writeEvents(w http.ResponseWriter, events ...map[string]any) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Request-Id", "req_stream1")
	for _, event := range events {
		encoded, _ := json.Marshal(event)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], encoded)
	}
	w.(http.Flusher).Flush()
}

func delta(text string) map[string]any {
	return map[string]any{"type": "response.output_text.delta", "item_id": "msg_test", "output_index": 1, "content_index": 0, "delta": text, "sequence_number": 3}
}

func completedResponse(t *testing.T) map[string]any {
	t.Helper()
	var response map[string]any
	if err := json.Unmarshal([]byte(successfulResponse("gpt-6.1-sol")), &response); err != nil {
		t.Fatal(err)
	}
	return response
}

func TestChatGPTPlanProfileShape(t *testing.T) {
	if adapter, err := New(chatGPTPlanConfig(&planTokenSource{})); err != nil || adapter.Validate() != nil {
		t.Fatalf("ChatGPT plan adapter refused: %v", err)
	}
	for name, mutate := range map[string]func(*Config){
		"private remote zone": func(c *Config) { c.Zone = provider.ProviderZonePrivateRemote },
		"other endpoint":      func(c *Config) { c.Endpoint = "https://api.example.test/v1" },
		"chat protocol":       func(c *Config) { c.Protocol = ProtocolChatCompletions },
		"no token source":     func(c *Config) { c.PlanTokens = nil },
		"api key":             func(c *Config) { c.Credentials = ollamaSigninTestKey{} },
		"anonymous":           func(c *Config) { c.CredentialMode, c.CredentialIdentity = CredentialModeNone, "" },
		"other provider":      func(c *Config) { c.ProviderID = "openai" },
		"logging enabled":     func(c *Config) { c.ContentLoggingMode = provider.ContentLoggingEnabled },
		"no profile":          func(c *Config) { c.RequestProfile = "" },
	} {
		t.Run(name, func(t *testing.T) {
			config := chatGPTPlanConfig(&planTokenSource{})
			mutate(&config)
			if _, err := New(config); err == nil {
				t.Fatal("adapter outside the ChatGPT plan shape was constructed")
			}
		})
	}
	keyed := Config{AdapterID: "openai-responses", ProviderID: "openai", ConnectionID: "primary/openai", Zone: provider.ProviderZonePrivateRemote, ContentLoggingMode: provider.ContentLoggingDisabled, Endpoint: "https://api.openai.com/v1", Credentials: ollamaSigninTestKey{}, CredentialIdentity: strings.Repeat("a", 64)}
	if _, err := New(keyed); err != nil {
		t.Fatalf("API key adapter refused: %v", err)
	}
	for name, mutate := range map[string]func(*Config){
		"plan tokens":             func(c *Config) { c.PlanTokens = &planTokenSource{} },
		"plan observer":           func(c *Config) { c.OnPlanFailure = func(*chatgpt.PlanError) {} },
		"plan reasoning observer": func(c *Config) { c.OnPlanReasoning = func(uint64) {} },
	} {
		config := keyed
		mutate(&config)
		if _, err := New(config); err == nil {
			t.Fatalf("API key adapter with %s was constructed", name)
		}
	}
}

func TestChatGPTPlanRequestFollowsThePlanRoute(t *testing.T) {
	adapter, err := New(chatGPTPlanConfig(&planTokenSource{}))
	if err != nil {
		t.Fatal(err)
	}
	request, err := adapter.newRequest(context.Background(), planToken{}, "gpt-6.1-sol", 4096, "trusted instructions", []byte(`{"task":"fixture"}`), false)
	if err != nil {
		t.Fatal(err)
	}
	if request.URL.String() != "https://api.openai.com/v1/responses" || request.Method != http.MethodPost || request.Header.Get("Accept") != "text/event-stream" || request.Header.Get("Authorization") != "Bearer access-"+planCanary {
		t.Fatalf("plan request target or headers = %s %s %v", request.Method, request.URL, request.Header)
	}
	body, _ := io.ReadAll(request.Body)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"max_output_tokens", "background", "conversation", "max_tool_calls", "metadata", "moderation", "multi_agent", "prompt", "prompt_cache_retention", "safety_identifier", "temperature", "top_logprobs", "top_p", "truncation", "user", "previous_response_id"} {
		if _, found := fields[forbidden]; found {
			t.Errorf("plan request sends %s", forbidden)
		}
	}
	if string(fields["store"]) != "false" || string(fields["stream"]) != "true" || string(fields["instructions"]) != `"trusted instructions"` || len(fields) != 5 {
		t.Fatalf("plan request body = %s", body)
	}
	var input []map[string]any
	if err := json.Unmarshal(fields["input"], &input); err != nil || len(input) != 1 || input[0]["role"] != "user" {
		t.Fatalf("plan request input = %s", fields["input"])
	}
	for _, item := range input {
		if item["role"] == "system" {
			t.Fatal("plan request sends a system message")
		}
	}
}

func TestChatGPTPlanCompletedStreamSucceeds(t *testing.T) {
	fixture := newPlanFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		writeEvents(w,
			map[string]any{"type": "response.created", "sequence_number": 0, "response": map[string]any{"status": "in_progress"}},
			delta(`{"summary":"ok",`), delta(`"findings":[]}`),
			map[string]any{"type": "response.completed", "sequence_number": 9, "response": completedResponse(t)},
		)
	})
	result := fixture.dispatch(t, 4096)
	if result.Status() != gateway.RouteDispatchSucceeded || result.Validate() != nil {
		t.Fatalf("completed stream result = %v %s", result.Status(), result.Failure())
	}
	parts := result.Response().Parts()
	if len(parts) != 1 || string(parts[0].Payload()) != `{"summary":"ok","findings":[]}` {
		t.Fatalf("completed stream parts = %v", parts)
	}
	usage := result.Usage()
	if !usage.IsKnown() || usage.InputTokens() != 120 || usage.OutputTokens() != 30 || usage.CachedInputTokens() != 20 {
		t.Fatalf("completed stream usage = %v", usage)
	}
}

// A 200 answer sent as one JSON document is read like the last event of a
// stream: a completed response succeeds, and an error object is the failure
// of its code.
func TestChatGPTPlanReadsAJSONAnswer(t *testing.T) {
	body := func(value any) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("X-Request-Id", "req_json1")
			_ = json.NewEncoder(w).Encode(value)
		}
	}
	fixture := newPlanFixture(t, body(completedResponse(t)))
	result := fixture.dispatch(t, 4096)
	if result.Status() != gateway.RouteDispatchSucceeded || result.Validate() != nil {
		t.Fatalf("JSON answer result = %v %s", result.Status(), result.Failure())
	}
	if parts := result.Response().Parts(); len(parts) != 1 || string(parts[0].Payload()) != `{"summary":"ok","findings":[]}` {
		t.Fatalf("JSON answer parts = %v", parts)
	}

	fixture = newPlanFixture(t, body(map[string]any{"error": map[string]any{"code": "subscription_sharing_usage_limit_exceeded", "message": "CANARY"}}))
	result = fixture.dispatch(t, 4096)
	failure := fixture.failure(t)
	if result.Failure() != gateway.RouteFailurePaymentRequired || failure.Failure != chatgpt.FailureResponse || failure.Code != "subscription_sharing_usage_limit_exceeded" || failure.RequestID != "req_json1" {
		t.Fatalf("JSON error result %s, failure %+v", result.Failure(), *failure)
	}

	// Without a Content-Type header the answer is read as what it starts like.
	for name, write := range map[string]func(http.ResponseWriter){
		"JSON": func(w http.ResponseWriter) { _ = json.NewEncoder(w).Encode(completedResponse(t)) },
		"stream": func(w http.ResponseWriter) {
			encoded, _ := json.Marshal(map[string]any{"type": "response.completed", "response": completedResponse(t)})
			fmt.Fprintf(w, "event: response.completed\ndata: %s\n\n", encoded)
		},
	} {
		fixture = newPlanFixture(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header()["Content-Type"] = nil
			write(w)
		})
		if result = fixture.dispatch(t, 4096); result.Status() != gateway.RouteDispatchSucceeded {
			t.Fatalf("%s answer without a content type = %v %s", name, result.Status(), result.Failure())
		}
	}

	fixture = newPlanFixture(t, body(completedResponse(t)))
	if result = fixture.dispatch(t, 1); result.Failure() != gateway.RouteFailureOutputExhausted {
		t.Fatalf("JSON answer past the output limit = %s", result.Failure())
	}
}

func TestChatGPTPlanReportsReasoningTokens(t *testing.T) {
	for name, reasoning := range map[string]any{"reported": 12, "more than the output": 31, "absent": nil} {
		t.Run(name, func(t *testing.T) {
			response := completedResponse(t)
			if reasoning != nil {
				response["usage"].(map[string]any)["output_tokens_details"] = map[string]any{"reasoning_tokens": reasoning}
			}
			fixture := newPlanFixture(t, func(w http.ResponseWriter, _ *http.Request) {
				writeEvents(w, delta(`{"summary":"ok","findings":[]}`), map[string]any{"type": "response.completed", "sequence_number": 9, "response": response})
			})
			var reported []uint64
			fixture.adapter.onPlanReasoning = func(tokens uint64) { reported = append(reported, tokens) }
			if result := fixture.dispatch(t, 4096); result.Status() != gateway.RouteDispatchSucceeded {
				t.Fatalf("result = %v %s", result.Status(), result.Failure())
			}
			want := []uint64{}
			if name == "reported" {
				want = []uint64{12}
			}
			if !slices.Equal(reported, want) {
				t.Fatalf("reported reasoning tokens %v, want %v", reported, want)
			}
		})
	}
}

func TestChatGPTPlanUsageLimitKeepsRetryAfter(t *testing.T) {
	fixture := newPlanFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "1800")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":{"code":"subscription_sharing_usage_limit_exceeded"}}`)
	})
	if result := fixture.dispatch(t, 4096); result.Failure() != gateway.RouteFailurePaymentRequired {
		t.Fatalf("usage limit = %s", result.Failure())
	}
	if failure := fixture.failure(t); failure.RetryAfter != 30*time.Minute || failure.Recovery() != chatgpt.RecoveryPause {
		t.Fatalf("usage limit failure = %+v", *failure)
	}
}

func TestChatGPTPlanUnfinishedStreamsFailDistinctly(t *testing.T) {
	incompleteResponse := func(reason string) map[string]any {
		response := completedResponse(t)
		response["status"], response["incomplete_details"] = "incomplete", map[string]any{"reason": reason}
		return response
	}
	for _, test := range []struct {
		name    string
		events  []map[string]any
		failure chatgpt.Failure
		class   gateway.RouteFailureClass
		code    string
		reason  string
	}{
		{"failed", []map[string]any{delta("partial"), {"type": "response.failed", "response": map[string]any{"status": "failed", "error": map[string]any{"code": "server_error", "message": "x"}}}}, chatgpt.FailureResponse, gateway.RouteFailureProviderServer, "server_error", ""},
		{"error event", []map[string]any{{"type": "error", "code": "server_error", "message": "x", "param": nil}}, chatgpt.FailureResponse, gateway.RouteFailureProviderServer, "server_error", ""},
		{"incomplete at limit", []map[string]any{{"type": "response.incomplete", "response": incompleteResponse("max_output_tokens")}}, chatgpt.FailureIncomplete, gateway.RouteFailureOutputExhausted, "", "max_output_tokens"},
		{"incomplete filtered", []map[string]any{{"type": "response.incomplete", "response": incompleteResponse("content_filter")}}, chatgpt.FailureIncomplete, gateway.RouteFailureInvalidResponse, "", "content_filter"},
		{"end of stream", []map[string]any{delta("partial")}, chatgpt.FailureInterrupted, gateway.RouteFailureTransport, "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newPlanFixture(t, func(w http.ResponseWriter, _ *http.Request) { writeEvents(w, test.events...) })
			result := fixture.dispatch(t, 4096)
			failure := fixture.failure(t)
			if result.Status() != gateway.RouteDispatchFailed || result.Failure() != test.class || failure.Failure != test.failure || failure.Code != test.code || failure.Reason != test.reason || failure.RequestID != "req_stream1" || failure.Status != http.StatusOK {
				t.Fatalf("result %s, failure %+v", result.Failure(), *failure)
			}
			if test.class == gateway.RouteFailureOutputExhausted && (!result.Usage().IsKnown() || result.Usage().OutputTokens() != 30) {
				t.Fatal("incomplete stream lost its reported usage")
			}
		})
	}
}

func TestChatGPTPlanCancelledStream(t *testing.T) {
	fixture := newPlanFixture(t, func(w http.ResponseWriter, r *http.Request) {
		writeEvents(w, delta("partial"))
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := fixture.dispatchThen(t, ctx, 4096, cancel)
	if failure := fixture.failure(t); result.Failure() != gateway.RouteFailureCancelled || failure.Failure != chatgpt.FailureCancelled {
		t.Fatalf("cancelled stream = %s, %+v", result.Failure(), *failure)
	}
}

func TestChatGPTPlanOutputCapStopsTheStream(t *testing.T) {
	closed := make(chan struct{})
	fixture := newPlanFixture(t, func(w http.ResponseWriter, r *http.Request) {
		defer close(closed)
		for {
			select {
			case <-r.Context().Done():
				return
			default:
				writeEvents(w, delta(strings.Repeat("x", 64)))
			}
		}
	})
	// Ten tokens allow forty bytes of streamed text.
	result := fixture.dispatch(t, 10)
	if failure := fixture.failure(t); result.Status() != gateway.RouteDispatchFailed || result.Failure() != gateway.RouteFailureOutputExhausted || failure.Failure != chatgpt.FailureOutputCapped {
		t.Fatalf("capped stream = %s, %+v", result.Failure(), *failure)
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the server kept streaming after the cap")
	}
}

// The output text of the terminal event is held to the allowance when no
// delta came before it.
func TestChatGPTPlanOutputCapHoldsTheFinalText(t *testing.T) {
	fixture := newPlanFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		writeEvents(w, map[string]any{"type": "response.completed", "sequence_number": 1, "response": completedResponse(t)})
	})
	// One token allows four bytes; the final text has thirty.
	result := fixture.dispatch(t, 1)
	if failure := fixture.failure(t); result.Status() != gateway.RouteDispatchFailed || result.Failure() != gateway.RouteFailureOutputExhausted || failure.Failure != chatgpt.FailureOutputCapped {
		t.Fatalf("final text over the cap = %s, %+v", result.Failure(), *failure)
	}
}

func TestChatGPTPlanErrorCodes(t *testing.T) {
	// admission is the class of a refusal at admission when it differs: the
	// codes OpenAI documents a retry later for are sent again as a rate limit.
	for _, test := range []struct {
		code      string
		status    int
		class     gateway.RouteFailureClass
		admission gateway.RouteFailureClass
	}{
		{"subscription_sharing_usage_limit_exceeded", 429, gateway.RouteFailurePaymentRequired, 0},
		{"subscription_sharing_usage_unavailable", 503, gateway.RouteFailurePaymentRequired, gateway.RouteFailureRateLimited},
		{"subscription_sharing_user_unavailable", 503, gateway.RouteFailureProviderServer, gateway.RouteFailureRateLimited},
		{"subscription_sharing_user_not_eligible", 403, gateway.RouteFailureAuthorization, 0},
		{"subscription_sharing_unsupported_capability", 400, gateway.RouteFailureRequestRejected, 0},
		{"subscription_sharing_route_not_supported", 403, gateway.RouteFailureRequestRejected, 0},
		{"subscription_sharing_invalid_user", 401, gateway.RouteFailureAuthentication, 0},
		{"chatpass_v2_scope_not_authorized", 403, gateway.RouteFailureAuthorization, 0},
		{"chatpass_v2_invalid_authorization_context", 403, gateway.RouteFailureAuthorization, 0},
	} {
		for _, stage := range []chatgpt.Failure{chatgpt.FailureAdmission, chatgpt.FailureResponse} {
			t.Run(test.code+"/"+stage.String(), func(t *testing.T) {
				fixture := newPlanFixture(t, func(w http.ResponseWriter, r *http.Request) {
					planError := map[string]any{"code": test.code, "param": "tools[0].type", "message": "echo " + r.Header.Get("Authorization")}
					if stage == chatgpt.FailureResponse {
						writeEvents(w, map[string]any{"type": "response.failed", "response": map[string]any{"status": "failed", "error": planError}})
						return
					}
					w.Header().Set("X-Request-Id", "req_admission1")
					w.WriteHeader(test.status)
					_ = json.NewEncoder(w).Encode(map[string]any{"error": planError})
				})
				result := fixture.dispatch(t, 4096)
				failure := fixture.failure(t)
				// A failure in the stream of an accepted request may have run
				// the model; only a refusal at admission had no side effect.
				wantStatus, wantRequest, wantSafety, wantClass := http.StatusOK, "req_stream1", gateway.RouteReplayOutcomeUnknown, test.class
				if stage == chatgpt.FailureAdmission {
					wantStatus, wantRequest, wantSafety = test.status, "req_admission1", gateway.RouteReplayNoSideEffect
					if test.admission != 0 {
						wantClass = test.admission
					}
				}
				if result.Failure() != wantClass || result.ReplaySafety() != wantSafety || failure.Failure != stage || failure.Status != wantStatus || failure.Code != test.code || failure.Param != "tools[0].type" || failure.RequestID != wantRequest {
					t.Fatalf("result %s %s, failure %+v", result.Failure(), result.ReplaySafety(), *failure)
				}
				if strings.Contains(failure.Error(), "echo") {
					t.Fatalf("plan failure holds response text: %s", failure)
				}
				if paused := fixture.adapter.planPaused.Load(); paused != (test.code == "subscription_sharing_usage_limit_exceeded") {
					t.Fatalf("paused = %v", paused)
				}
			})
		}
	}
}

// Unavailable plan usage at admission is a rate limit that keeps OpenAI's
// Retry-After, so the gateway sends it again on the same route after it; it
// pauses nothing.
func TestChatGPTPlanUsageUnavailableAtAdmissionIsSentAgain(t *testing.T) {
	fixture := newPlanFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"error":{"code":"subscription_sharing_usage_unavailable"}}`)
	})
	result := fixture.dispatch(t, 4096)
	failure := fixture.failure(t)
	if result.Failure() != gateway.RouteFailureRateLimited || result.ReplaySafety() != gateway.RouteReplayNoSideEffect || result.RetryAfterMilliseconds() != 2000 || failure.Recovery() != chatgpt.RecoveryRetryLater || fixture.adapter.planPaused.Load() {
		t.Fatalf("result %s %s after %d ms, failure %+v", result.Failure(), result.ReplaySafety(), result.RetryAfterMilliseconds(), *failure)
	}
}

func TestChatGPTPlanAdmissionWithoutCode(t *testing.T) {
	for _, test := range []struct {
		status int
		class  gateway.RouteFailureClass
		safety gateway.RouteReplaySafety
	}{
		{401, gateway.RouteFailureAuthentication, gateway.RouteReplayNoSideEffect},
		{403, gateway.RouteFailureAuthorization, gateway.RouteReplayNoSideEffect},
		{503, gateway.RouteFailureRateLimited, gateway.RouteReplayNoSideEffect},
		{429, gateway.RouteFailureRateLimited, gateway.RouteReplayNoSideEffect},
		{404, gateway.RouteFailureModelUnavailable, gateway.RouteReplayNoSideEffect},
	} {
		t.Run(fmt.Sprint(test.status), func(t *testing.T) {
			fixture := newPlanFixture(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(test.status)
				_, _ = io.WriteString(w, `{"detail":"not admitted `+r.Header.Get("Authorization")+`"}`)
			})
			result := fixture.dispatch(t, 4096)
			failure := fixture.failure(t)
			if result.Failure() != test.class || result.ReplaySafety() != test.safety || failure.Failure != chatgpt.FailureAdmission || failure.Status != test.status || failure.Code != "" {
				t.Fatalf("result %s %s, failure %+v", result.Failure(), result.ReplaySafety(), *failure)
			}
		})
	}
}

func TestChatGPTPlanUsageLimitPausesLaterRequests(t *testing.T) {
	fixture := newPlanFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":{"code":"subscription_sharing_usage_limit_exceeded"}}`)
	})
	if result := fixture.dispatch(t, 4096); result.Failure() != gateway.RouteFailurePaymentRequired {
		t.Fatalf("usage limit = %s", result.Failure())
	}
	result := fixture.adapter.execute(context.Background(), planRoute(t), 4096, testRequest(t))
	if result.Failure() != gateway.RouteFailurePaymentRequired || result.ReplaySafety() != gateway.RouteReplayNotDispatched || fixture.tokens.calls.Load() != 0 {
		t.Fatalf("paused request = %s %s, token reads %d", result.Failure(), result.ReplaySafety(), fixture.tokens.calls.Load())
	}
}

func TestChatGPTPlanTokenFailures(t *testing.T) {
	for _, test := range []struct {
		err   error
		class gateway.RouteFailureClass
	}{
		{fmt.Errorf("refresh: %w", chatgpt.ErrTemporary), gateway.RouteFailureTransport},
		{chatgpt.ErrSignInRequired, gateway.RouteFailureAuthentication},
		{chatgpt.ErrPlanUsageDisabled, gateway.RouteFailureAuthentication},
		{chatgpt.ErrPlanPaused, gateway.RouteFailurePaymentRequired},
	} {
		adapter, err := New(chatGPTPlanConfig(&planTokenSource{err: test.err}))
		if err != nil {
			t.Fatal(err)
		}
		if credentials, class := adapter.credential(context.Background()); credentials != nil || class != test.class {
			t.Errorf("%v: class %s", test.err, class)
		}
	}
	adapter, _ := New(chatGPTPlanConfig(&planTokenSource{}))
	if credentials, class := adapter.credential(context.Background()); class != 0 || credentials == nil {
		t.Fatalf("token source refused: %s", class)
	}
}

// An answer Open Trestle does not accept is reported with the reason, and
// nothing of the answer is kept: every field of the fake answer holds a
// canary. The result keeps its class and replay safety, and nothing pauses.
func TestChatGPTPlanRejectionsNameTheirReason(t *testing.T) {
	const canary = "CANARY-answer-5e2a"
	answer := func() map[string]any {
		response := completedResponse(t)
		response["id"], response["instructions"], response["metadata"] = "resp_"+canary, canary, map[string]any{"note": canary}
		output := response["output"].([]any)
		output[0].(map[string]any)["id"] = "rs_" + canary
		message := output[1].(map[string]any)
		message["id"] = "msg_" + canary
		message["content"].([]any)[0].(map[string]any)["text"] = `{"summary":"` + canary + `","findings":[]}`
		return response
	}
	completed := func(mutate func(response map[string]any)) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			response := answer()
			mutate(response)
			writeEvents(w, delta(canary), map[string]any{"type": "response.completed", "note": canary, "response": response})
		}
	}
	raw := func(status int, contentType, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("X-Request-Id", "req_stream1")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}
	}
	message := func(response map[string]any) map[string]any {
		return response["output"].([]any)[1].(map[string]any)
	}
	for _, test := range []struct {
		name    string
		handler http.HandlerFunc
		want    chatgpt.Rejection
	}{
		{"not an event stream", raw(http.StatusOK, "text/plain", canary), chatgpt.RejectNotEventStream},
		{"no content type", raw(http.StatusOK, "", canary), chatgpt.RejectNoContentType},
		{"no content type, no body", raw(http.StatusOK, "", " \n"), chatgpt.RejectEmptyBody},
		{"no content type, web page", raw(http.StatusOK, "", "\n<html>"+canary+"</html>"), chatgpt.RejectHTML},
		{"no content type, other JSON", raw(http.StatusOK, "", `{"object":"list","data":["`+canary+`"]}`), chatgpt.RejectJSONBody},
		{"no content type, malformed stream", raw(http.StatusOK, "", "data: {"+canary+"\n\n"), chatgpt.RejectMalformedStream},
		{"web page", raw(http.StatusOK, "text/html; charset=utf-8", "<html>"+canary+"</html>"), chatgpt.RejectHTML},
		{"JSON that is no response", raw(http.StatusOK, "application/json", `{"object":"list","data":["`+canary+`"]}`), chatgpt.RejectJSONBody},
		{"JSON that is not JSON", raw(http.StatusOK, "application/json", canary), chatgpt.RejectJSONBody},
		{"JSON response in progress", func(w http.ResponseWriter, _ *http.Request) {
			response := answer()
			response["status"] = "in_progress"
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Request-Id", "req_stream1")
			_ = json.NewEncoder(w).Encode(response)
		}, chatgpt.RejectStatusNotCompleted},
		{"stream too large", raw(http.StatusOK, "text/event-stream", ": "+canary+strings.Repeat("x", maximumResponseBytes)+"\n"), chatgpt.RejectStreamTooLarge},
		{"malformed stream", raw(http.StatusOK, "text/event-stream", "data: {"+canary+"\n\n"), chatgpt.RejectMalformedStream},
		{"capital key", completed(func(r map[string]any) { r["Note"] = canary }), chatgpt.RejectEventKeys},
		{"no response", raw(http.StatusOK, "text/event-stream", `data: {"type":"response.completed","note":"`+canary+`"}`+"\n\n"), chatgpt.RejectNoResponse},
		{"undecodable", completed(func(r map[string]any) { r["usage"] = canary }), chatgpt.RejectUndecodableResponse},
		{"status", completed(func(r map[string]any) { r["status"] = canary }), chatgpt.RejectStatusNotCompleted},
		{"long id", completed(func(r map[string]any) { r["id"] = strings.Repeat(canary, 64) }), chatgpt.RejectID},
		{"object", completed(func(r map[string]any) { r["object"] = canary }), chatgpt.RejectObjectNotResponse},
		{"other model", completed(func(r map[string]any) { r["model"] = canary }), chatgpt.RejectModelDiffers},
		{"model variant", completed(func(r map[string]any) { r["model"] = "gpt-6.1-sol-" + canary }), chatgpt.RejectModelVariant},
		{"too many items", completed(func(r map[string]any) {
			items := []any{}
			for range maximumOutputItems + 1 {
				items = append(items, map[string]any{"type": "reasoning", "id": "rs_" + canary, "summary": []any{}})
			}
			r["output"] = items
		}), chatgpt.RejectTooManyOutputItems},
		{"finish reason", completed(func(r map[string]any) { r["incomplete_details"] = map[string]any{"reason": canary} }), chatgpt.RejectFinishReason},
		{"tool call", completed(func(r map[string]any) {
			r["output"] = append(r["output"].([]any), map[string]any{"type": "function_call", "id": canary, "arguments": canary})
		}), chatgpt.RejectOutputItemKind},
		{"reasoning item", completed(func(r map[string]any) {
			r["output"].([]any)[0].(map[string]any)["summary"] = []any{map[string]any{"type": canary, "text": canary}}
		}), chatgpt.RejectReasoningItem},
		{"message", completed(func(r map[string]any) { message(r)["role"] = canary }), chatgpt.RejectMessage},
		{"output part", completed(func(r map[string]any) { message(r)["content"].([]any)[0].(map[string]any)["type"] = canary }), chatgpt.RejectOutputPart},
		{"no output text", completed(func(r map[string]any) { r["output"] = r["output"].([]any)[:1] }), chatgpt.RejectNoOutputText},
		{"usage", completed(func(r map[string]any) { r["usage"].(map[string]any)["total_tokens"] = 1 }), chatgpt.RejectUsage},
		{"incomplete reason", func(w http.ResponseWriter, _ *http.Request) {
			response := answer()
			response["status"], response["incomplete_details"] = "incomplete", map[string]any{"reason": canary}
			writeEvents(w, map[string]any{"type": "response.incomplete", "response": response})
		}, chatgpt.RejectIncompleteReason},
		{"unexpected status", raw(http.StatusConflict, "application/json", `{"error":{"code":"`+canary+`","param":"`+canary+`"},"detail":"`+canary+`"}`), chatgpt.RejectUnexpectedStatus},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newPlanFixture(t, test.handler)
			result := fixture.dispatch(t, 4096)
			failure := fixture.failure(t)
			wantFailure, wantStatus, wantSafety := chatgpt.FailureNotAccepted, http.StatusOK, gateway.RouteReplayOutcomeUnknown
			switch test.want {
			case chatgpt.RejectIncompleteReason:
				wantFailure = chatgpt.FailureIncomplete
			case chatgpt.RejectUnexpectedStatus:
				wantFailure, wantStatus, wantSafety = chatgpt.FailureAdmission, http.StatusConflict, gateway.RouteReplayNoSideEffect
			}
			if result.Failure() != gateway.RouteFailureInvalidResponse || result.ReplaySafety() != wantSafety || failure.Rejection != test.want || failure.Failure != wantFailure || failure.Status != wantStatus || failure.RequestID != "req_stream1" {
				t.Fatalf("result %s %s, failure %+v", result.Failure(), result.ReplaySafety(), *failure)
			}
			if text := fmt.Sprintf("%v %+v", failure, *failure); strings.Contains(text, canary) || !strings.Contains(text, test.want.String()) {
				t.Fatalf("plan failure %s", text)
			}
			if fixture.adapter.planPaused.Load() {
				t.Fatal("an answer that was not accepted paused the plan")
			}
		})
	}
	// A response that passes every field check but not the final one has its
	// own reason.
	var wire responseWire
	if err := json.Unmarshal([]byte(successfulResponse("gpt-6.1-sol")), &wire); err != nil {
		t.Fatal(err)
	}
	if got := planRejection(wire, planRoute(t)); got != chatgpt.RejectResponse {
		t.Fatalf("rejection of an accepted response = %s", got)
	}
}

func TestChatGPTPlanStreamFraming(t *testing.T) {
	completed := `{"type":"response.completed","response":{"status":"completed"}}`
	for _, test := range []struct {
		name   string
		stream string
		want   error
	}{
		{"comments and split data", ": keep-alive\r\nevent: response.completed\r\ndata: {\"type\":\"response.completed\",\r\ndata:\"response\":{\"status\":\"completed\"}}\r\n\r\n", nil},
		{"unterminated event", "data: " + completed + "\n", io.ErrUnexpectedEOF},
		{"not json", "data: {\n\n", errInvalidResponseBody},
		{"duplicate keys", `data: {"type":"response.completed","response":{"status":"completed"},"response":{"status":"completed"}}` + "\n\n", errInvalidResponseBody},
		{"completed without response", `data: {"type":"response.completed"}` + "\n\n", errInvalidResponseBody},
		{"oversized", "data: " + strings.Repeat("x", maximumResponseBytes+1), errInvalidResponseBody},
	} {
		t.Run(test.name, func(t *testing.T) {
			event, err := readPlanStream(strings.NewReader(test.stream), 1<<20)
			if !errors.Is(err, test.want) || test.want == nil && event.Type != "response.completed" {
				t.Fatalf("event %q, error %v", event.Type, err)
			}
		})
	}
}
