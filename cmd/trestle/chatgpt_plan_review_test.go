//go:build unix

package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
	"github.com/georgejieh/open-trestle/internal/provider"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/internal/webui"
)

// Every token, code, key and account below is synthetic. No request leaves
// the process: the sign-in goes to fakeChatGPTAccounts, inference to
// fakeChatGPTResponses, and the browser is fakeChatGPTBrowser.

const (
	chatGPTFixtureCanary   = "CANARY0c4b"
	chatGPTFixtureClientID = "app_fixture_issued"
	chatGPTFixtureFinder   = "gpt-fixture-finder"
	chatGPTFixtureChecker  = "gpt-fixture-checker"
	chatGPTFixtureIssuer   = "https://auth.openai.com"
)

var chatGPTFixtureKey = sync.OnceValue(func() *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return key
})

// fakeChatGPTAccounts answers OpenAI's discovery, JWKS, token and revocation
// endpoints and the plan's model list, and plays the browser that consents.
type fakeChatGPTAccounts struct {
	t         *testing.T
	mu        sync.Mutex
	authorize []url.Values
	codes     map[string]url.Values
	secrets   []string
	access    string
	// expiresIn is the lifetime of an issued access token in seconds, an
	// hour when it is 0.
	expiresIn int
	// subject is the account the browser signs in to, user-fixture when it
	// is "".
	subject string
}

func (f *fakeChatGPTAccounts) secret(value string) string {
	f.secrets = append(f.secrets, value)
	return value
}

func chatGPTFixtureResponse(request *http.Request, status int, header http.Header, body string) *http.Response {
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: request}
}

func (f *fakeChatGPTAccounts) RoundTrip(request *http.Request) (*http.Response, error) {
	json200 := func(value any) (*http.Response, error) {
		encoded, _ := json.Marshal(value)
		return chatGPTFixtureResponse(request, http.StatusOK, http.Header{"Content-Type": []string{"application/json"}}, string(encoded)), nil
	}
	switch request.Method + " " + request.URL.String() {
	case "GET " + chatGPTFixtureIssuer + "/.well-known/openid-configuration":
		return json200(map[string]any{"issuer": chatGPTFixtureIssuer, "authorization_endpoint": chatGPTFixtureIssuer + "/api/accounts/authorize", "token_endpoint": chatGPTFixtureIssuer + "/api/accounts/oauth/token", "revocation_endpoint": chatGPTFixtureIssuer + "/api/accounts/oauth/revoke", "jwks_uri": chatGPTFixtureIssuer + "/.well-known/jwks.json", "id_token_signing_alg_values_supported": []string{"RS256"}})
	case "GET " + chatGPTFixtureIssuer + "/.well-known/jwks.json":
		public := chatGPTFixtureKey().PublicKey
		return json200(map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "key-1", "use": "sig", "alg": "RS256", "n": base64.RawURLEncoding.EncodeToString(public.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(public.E)).Bytes())}}})
	case "POST " + chatGPTFixtureIssuer + "/api/accounts/oauth/token":
		return f.token(request)
	case "POST " + chatGPTFixtureIssuer + "/api/accounts/oauth/revoke":
		return chatGPTFixtureResponse(request, http.StatusOK, nil, ""), nil
	case "GET https://api.openai.com/v1/models":
		f.mu.Lock()
		access := f.access
		f.mu.Unlock()
		if access == "" || request.Header.Get("Authorization") != "Bearer "+access {
			return chatGPTFixtureResponse(request, http.StatusUnauthorized, nil, `{"error":{"code":"subscription_sharing_invalid_user"}}`), nil
		}
		return json200(map[string]any{"models": []map[string]string{{"slug": chatGPTFixtureFinder, "display_name": "Fixture finder", "visibility": "list"}, {"slug": chatGPTFixtureChecker, "display_name": "Fixture checker", "visibility": "list"}, {"slug": "gpt-fixture-hidden", "visibility": "hide"}}})
	}
	f.t.Errorf("the sign-in sent an unexpected request: %s %s", request.Method, request.URL.Redacted())
	return nil, errors.New("unexpected request")
}

func (f *fakeChatGPTAccounts) token(request *http.Request) (*http.Response, error) {
	if err := request.ParseForm(); err != nil {
		return nil, err
	}
	form := request.PostForm
	f.mu.Lock()
	defer f.mu.Unlock()
	pending, ok := f.codes[form.Get("code")]
	challenge := sha256.Sum256([]byte(form.Get("code_verifier")))
	if form.Get("grant_type") != "authorization_code" || !ok || pending.Get("code_challenge_method") != "S256" || pending.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(challenge[:]) || pending.Get("redirect_uri") != form.Get("redirect_uri") || form.Get("client_id") != chatGPTFixtureClientID {
		return chatGPTFixtureResponse(request, http.StatusBadRequest, nil, `{"error":"invalid_grant"}`), nil
	}
	delete(f.codes, form.Get("code"))
	subject := f.subject
	if subject == "" {
		subject = "user-fixture"
	}
	claims := map[string]any{"iss": chatGPTFixtureIssuer, "aud": chatGPTFixtureClientID, "sub": subject, "email": "someone@example.com", "exp": time.Now().Add(time.Hour).Unix(), "nonce": pending.Get("nonce")}
	f.access = f.secret("access-" + chatGPTFixtureCanary)
	expiresIn := f.expiresIn
	if expiresIn == 0 {
		expiresIn = 3600
	}
	answer := map[string]any{"token_type": "Bearer", "expires_in": expiresIn, "scope": "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct", "access_token": f.access, "refresh_token": f.secret("refresh-" + chatGPTFixtureCanary), "id_token": f.secret(chatGPTFixtureMint(claims))}
	encoded, _ := json.Marshal(answer)
	return chatGPTFixtureResponse(request, http.StatusOK, http.Header{"Content-Type": []string{"application/json"}}, string(encoded)), nil
}

// browser opens the one-time loopback address the sign-in printed once, reads
// the redirect to the authorization URL without following it, checks the
// authorize request, and calls the loopback callback as a consenting
// browser would.
func (f *fakeChatGPTAccounts) browser(address string) error {
	noRedirect := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := noRedirect.Get(address)
	if err != nil {
		return err
	}
	_ = response.Body.Close()
	authorization, err := url.Parse(response.Header.Get("Location"))
	if err != nil || response.StatusCode != http.StatusFound || authorization.Scheme+"://"+authorization.Host+authorization.Path != chatGPTFixtureIssuer+"/api/accounts/authorize" {
		return fmt.Errorf("the loopback address did not redirect to the authorize endpoint (HTTP %d)", response.StatusCode)
	}
	query := authorization.Query()
	// A first sign-in registers; a sign-in again names the issued client ID.
	if query.Get("client_id") != "dynamic_agent_client" && query.Get("client_id") != chatGPTFixtureClientID || query.Get("code_challenge_method") != "S256" || query.Get("code_challenge") == "" || query.Get("state") == "" || !regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+/auth/callback$`).MatchString(query.Get("redirect_uri")) || !strings.Contains(query.Get("scope"), "chatgpt.tokens.use.direct") {
		return errors.New("the authorize request lost PKCE, state, the loopback callback or the plan scope")
	}
	f.mu.Lock()
	f.authorize = append(f.authorize, query)
	code := f.secret("code-" + chatGPTFixtureCanary)
	f.codes[code] = query
	f.mu.Unlock()
	callback := url.Values{"code": {code}, "state": {query.Get("state")}, "client_id": {chatGPTFixtureClientID}}
	answer, err := http.Get(query.Get("redirect_uri") + "?" + callback.Encode())
	if err != nil {
		return err
	}
	return answer.Body.Close()
}

func chatGPTFixtureMint(claims map[string]any) string {
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "key-1", "typ": "JWT"})
	payload, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(input))
	signature, err := rsa.SignPKCS1v15(rand.Reader, chatGPTFixtureKey(), crypto.SHA256, digest[:])
	if err != nil {
		panic(err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(signature)
}

// fakeChatGPTResponses is the Responses endpoint of the plan route. It
// answers each review request as a stream ending in response.completed, or
// refuses it as refusal names.
type fakeChatGPTResponses struct {
	t        *testing.T
	accounts *fakeChatGPTAccounts
	// refusal is "", "not_eligible", "invalid_user", "usage_limit",
	// "usage_unavailable" (in the stream), "usage_unavailable_admission" (a
	// 503 for every request), "usage_unavailable_admission_once" (a 503
	// for the first request only) or "model_variant" (a completed response
	// that names a variant of the model asked for).
	refusal  string
	mu       sync.Mutex
	requests []string
}

func (f *fakeChatGPTResponses) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func (f *fakeChatGPTResponses) RoundTrip(request *http.Request) (*http.Response, error) {
	f.accounts.mu.Lock()
	access := f.accounts.access
	f.accounts.mu.Unlock()
	if request.Method != http.MethodPost || request.URL.String() != "https://api.openai.com/v1/responses" || access == "" || request.Header.Get("Authorization") != "Bearer "+access || request.Header.Get("Accept") != "text/event-stream" {
		f.t.Errorf("the plan route sent an unexpected request: %s %s", request.Method, request.URL.Redacted())
		return nil, errors.New("unexpected request")
	}
	defer request.Body.Close()
	body, err := io.ReadAll(io.LimitReader(request.Body, (8<<20)+1))
	if err != nil || len(body) > 8<<20 {
		return nil, errors.New("unbounded request")
	}
	var fields map[string]json.RawMessage
	var wire struct {
		Model        string `json:"model"`
		Instructions string `json:"instructions"`
		Input        []struct {
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"input"`
		Store  bool `json:"store"`
		Stream bool `json:"stream"`
	}
	if json.Unmarshal(body, &fields) != nil || json.Unmarshal(body, &wire) != nil {
		return nil, errors.New("unreadable request")
	}
	if _, capped := fields["max_output_tokens"]; capped || string(fields["store"]) != "false" || !wire.Stream || len(wire.Input) != 1 || wire.Input[0].Role != "user" || len(wire.Input[0].Content) != 1 || wire.Input[0].Content[0].Type != "input_text" {
		return nil, errors.New("the plan request lost store false, stream true or the single user input, or sent max_output_tokens")
	}
	payload := []byte(wire.Input[0].Content[0].Text)
	if instructions, err := review.TrustedModelRequestInstructions(payload); err != nil || instructions != wire.Instructions {
		return nil, errors.New("the plan request changed the trusted instructions")
	}
	var packet localModelPacket
	neutral, err := provider.NewRequest(provider.CapabilityReviewV1, "application/json", payload)
	if err != nil || json.Unmarshal(payload, &packet) != nil {
		return nil, errors.New("the plan request lost the review context")
	}
	evidenceIDs := []string{}
	changed := ""
	for _, source := range packet.Sources {
		if source.Path == "a.go" || source.Path == "caller.go" {
			evidenceIDs = append(evidenceIDs, source.ID)
		}
		if source.Path == "a.go" {
			changed = source.ID
		}
	}
	if len(evidenceIDs) != 2 || changed == "" {
		return nil, errors.New("the plan request omitted the changed code or its caller")
	}
	var output any
	switch packet.Task {
	case "candidate_generation":
		if review.ValidateCandidateModelRequest(neutral, packet.Scope) != nil || wire.Model != chatGPTFixtureFinder {
			return nil, errors.New("invalid generation request")
		}
		output = map[string]any{"schema_version": 2, "candidates": []any{map[string]any{"title": "Zero-valued caller now panics", "claim": "Consume passes zero to Changed after removal of the division guard.", "severity_hint": "high", "category": "correctness", "source_range": map[string]any{"source_id": changed, "start_line": 2, "end_line": 2}, "evidence_ids": evidenceIDs}}}
	case "candidate_verification":
		if review.ValidateVerificationModelRequest(neutral, packet.Scope) != nil || wire.Model != chatGPTFixtureChecker {
			return nil, errors.New("invalid verification request")
		}
		verdicts := []any{}
		for _, candidate := range packet.Candidates {
			verdicts = append(verdicts, map[string]any{"candidate_id": candidate.ID, "outcome": "verified", "severity": "high", "rationale": "The cited caller passes zero to the unguarded integer division.", "evidence_ids": evidenceIDs})
		}
		output = map[string]any{"schema_version": 1, "verdicts": verdicts}
	default:
		return nil, errors.New("unexpected task")
	}
	f.mu.Lock()
	f.requests = append(f.requests, packet.Task+":"+wire.Model)
	count := len(f.requests)
	f.mu.Unlock()
	requestID := http.Header{"X-Request-Id": []string{"req_fixture"}}
	unavailable := `{"error":{"code":"subscription_sharing_usage_unavailable","param":null}}`
	switch f.refusal {
	case "usage_unavailable_admission":
		requestID.Set("Retry-After", "1")
		return chatGPTFixtureResponse(request, http.StatusServiceUnavailable, requestID, unavailable), nil
	case "usage_unavailable_admission_once":
		if count == 1 {
			requestID.Set("Retry-After", "1")
			return chatGPTFixtureResponse(request, http.StatusServiceUnavailable, requestID, unavailable), nil
		}
	case "not_eligible":
		return chatGPTFixtureResponse(request, http.StatusForbidden, requestID, `{"error":{"code":"subscription_sharing_user_not_eligible","param":null}}`), nil
	case "invalid_user":
		return chatGPTFixtureResponse(request, http.StatusUnauthorized, requestID, `{"error":{"code":"subscription_sharing_invalid_user","param":null}}`), nil
	case "usage_limit":
		requestID.Set("Retry-After", "600")
		return chatGPTFixtureResponse(request, http.StatusTooManyRequests, requestID, `{"error":{"code":"subscription_sharing_usage_limit_exceeded","param":null}}`), nil
	case "usage_unavailable":
		requestID.Set("Content-Type", "text/event-stream")
		failed := `{"type":"response.failed","response":{"id":"resp_fixture","object":"response","status":"failed","model":"` + wire.Model + `","output":[],"error":{"code":"subscription_sharing_usage_unavailable"}}}`
		return chatGPTFixtureResponse(request, http.StatusOK, requestID, "event: response.failed\ndata: "+failed+"\n\n"), nil
	case "model_variant":
		requestID.Set("Content-Type", "text/event-stream")
		variant := `{"type":"response.completed","response":{"id":"resp_` + chatGPTFixtureCanary + `","object":"response","status":"completed","model":"` + wire.Model + `-` + chatGPTFixtureCanary + `","output":[]}}`
		return chatGPTFixtureResponse(request, http.StatusOK, requestID, "event: response.completed\ndata: "+variant+"\n\n"), nil
	}
	text, _ := json.Marshal(output)
	delta, _ := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": string(text)})
	completed, _ := json.Marshal(map[string]any{"type": "response.completed", "response": map[string]any{
		"id": "resp_fixture", "object": "response", "status": "completed", "model": wire.Model,
		"output": []any{map[string]any{"id": "msg_fixture", "type": "message", "status": "completed", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": string(text)}}}},
		"usage":  map[string]any{"input_tokens": 120, "output_tokens": 80, "total_tokens": 200, "output_tokens_details": map[string]any{"reasoning_tokens": 30}},
	}})
	stream := "event: response.output_text.delta\ndata: " + string(delta) + "\n\nevent: response.completed\ndata: " + string(completed) + "\n\n"
	requestID.Set("Content-Type", "text/event-stream")
	return chatGPTFixtureResponse(request, http.StatusOK, requestID, stream), nil
}

// chatGPTSignedIn signs in through the fakes in a new configuration folder.
// output collects the loopback address the opener shows.
func chatGPTSignedIn(t *testing.T, output *bytes.Buffer) (*fakeChatGPTAccounts, chatgpt.Account) {
	t.Helper()
	accounts, account := chatGPTSignedInFor(t, output, 0)
	client, err := newChatGPTClient()
	if err != nil {
		t.Fatal(err)
	}
	if models, err := client.Models(context.Background(), account.ClientID); err != nil || len(models) != 2 || models[0].Slug != chatGPTFixtureFinder || models[1].Slug != chatGPTFixtureChecker {
		t.Fatalf("plan models %+v %v", models, err)
	}
	return accounts, account
}

// chatGPTSignedInFor is chatGPTSignedIn with an access token that lasts
// expiresIn seconds, an hour when it is 0, and without reading the models.
func chatGPTSignedInFor(t *testing.T, output *bytes.Buffer, expiresIn int) (*fakeChatGPTAccounts, chatgpt.Account) {
	t.Helper()
	config := t.TempDir()
	if err := os.Chmod(config, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", config)
	accounts := &fakeChatGPTAccounts{t: t, codes: map[string]url.Values{}, expiresIn: expiresIn}
	chatGPTTransport = accounts
	previousBrowser := uiOpenBrowser
	uiOpenBrowser = accounts.browser
	t.Cleanup(func() { chatGPTTransport, uiOpenBrowser = nil, previousBrowser })
	client, err := newChatGPTClient()
	if err != nil {
		t.Fatal(err)
	}
	open, stop := chatGPTAuthorizationOpener(func(address string) { fmt.Fprintln(output, address) }, func() { t.Error("the one-time address was opened twice") })
	account, err := client.SignIn(context.Background(), "", open)
	stop()
	if err != nil || account.ClientID != chatGPTFixtureClientID || !account.SignedIn || !account.PlanUsage {
		t.Fatalf("sign-in: %+v %v", account, err)
	}
	return accounts, account
}

// chatGPTPlanFixture signs in through the fakes, saves a chatgpt-plan setup
// and returns its review command. output collects what every step printed.
func chatGPTPlanFixture(t *testing.T, refusal string) (*fakeChatGPTAccounts, *fakeChatGPTResponses, string, []string, *bytes.Buffer) {
	t.Helper()
	remoteScannerInstalled(t)
	output := &bytes.Buffer{}
	accounts, account := chatGPTSignedIn(t, output)
	directory, command := chatGPTPlanSetup(t, account, output)
	responses := &fakeChatGPTResponses{t: t, accounts: accounts, refusal: refusal}
	localReviewModelHTTPClient = &http.Client{Transport: responses, Timeout: time.Minute}
	localReviewModelHTTPClientIdentity = localModelDigest([]byte("offline ChatGPT plan fixture transport"))
	t.Cleanup(func() { localReviewModelHTTPClient, localReviewModelHTTPClientIdentity = nil, "" })
	return accounts, responses, directory, command, output
}

// chatGPTPlanSetup saves a chatgpt-plan setup in a new folder for account,
// named by the tag `trestle keys` shows, and returns the folder and its
// review command.
func chatGPTPlanSetup(t *testing.T, account chatgpt.Account, output *bytes.Buffer) (string, []string) {
	t.Helper()
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	args := []string{"init", "--provider", chatGPTPlanProvider, "--directory", directory, "--tenant", "tenant-plan", "--repository", "repository-plan", "--checkout", remoteBootstrapCheckout(t), "--base", "refs/heads/base", "--head", "refs/heads/review", "--repository-authority", "example.test", "--repository-namespace", "private/team", "--repository-name", "sample", "--generation-model", chatGPTFixtureFinder, "--verification-model", chatGPTFixtureChecker, "--declared-by", "fixture-operator", "--context-tokens", "128000", "--output-tokens", "8192", "--declare-remote-route", "--declare-chatgpt-plan", "--chatgpt-account", chatGPTAccountTag(account), "--specialists", "none"}
	var stdout, stderr bytes.Buffer
	code := run(append([]string{"setup", "bootstrap"}, args...), &stdout, &stderr)
	output.WriteString(stdout.String() + stderr.String())
	var result remoteBootstrapResult
	if code != 0 || json.Unmarshal(stdout.Bytes(), &result) != nil || !result.Ready || len(result.ReviewCommand) == 0 {
		t.Fatalf("chatgpt-plan bootstrap exit=%d out=%s err=%s", code, stdout.String(), stderr.String())
	}
	policy := stringMustRead(t, filepath.Join(directory, "policy.json"))
	if !strings.Contains(policy, `"schema_version":9`) || !strings.Contains(policy, `"chatgpt_account":"`+chatGPTFixtureClientID+`"`) || strings.Contains(policy, "credential_environment") {
		t.Fatalf("the plan policy lost its version, account or gained a credential: %s", policy)
	}
	return directory, replaceLocalGitChangeValue(result.ReviewCommand[1:], "--format", "json")
}

// chatGPTPlanPause reads the fixture account's pause.
func chatGPTPlanPause(t *testing.T) (chatgpt.Pause, bool) {
	t.Helper()
	client, err := newChatGPTClient()
	if err != nil {
		t.Fatal(err)
	}
	pause, _, inForce, err := client.PlanPause(context.Background(), chatGPTFixtureClientID)
	if err != nil {
		t.Fatal(err)
	}
	return pause, inForce
}

// requireNoChatGPTSecret fails when text, or any file under the folders,
// holds a token or code the fake issued.
func requireNoChatGPTSecret(t *testing.T, accounts *fakeChatGPTAccounts, text string, folders ...string) {
	t.Helper()
	accounts.mu.Lock()
	secrets := append([]string{chatGPTFixtureCanary}, accounts.secrets...)
	accounts.mu.Unlock()
	check := func(where, content string) {
		for _, secret := range secrets {
			if strings.Contains(content, secret) {
				t.Fatalf("%s holds an issued token", where)
			}
		}
	}
	check("the output", text)
	for _, folder := range folders {
		_ = filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.Type().IsRegular() {
				if content, err := os.ReadFile(path); err == nil {
					check(path, string(content))
				}
			}
			return nil
		})
	}
}

// TestChatGPTPlanReviewDispatchesOnThePlan proves the whole route: a browser
// sign-in with PKCE through a one-time loopback redirect, a chatgpt-plan
// setup, and a review whose finder and checker requests stream from the
// Responses endpoint with the sign-in's access token, store false, stream
// true and no max_output_tokens; response.completed is accepted, and the run
// writes one plan ledger line with the reported tokens and no key or cost.
func TestChatGPTPlanReviewDispatchesOnThePlan(t *testing.T) {
	store := spendingTestStore(t)
	accounts, responses, directory, command, output := chatGPTPlanFixture(t, "")
	var stdout, stderr bytes.Buffer
	code := run(command, &stdout, &stderr)
	output.WriteString(stdout.String() + stderr.String())
	var receipt localModelReceipt
	if code != 4 || json.Unmarshal(stdout.Bytes(), &receipt) != nil || receipt.Status != "findings" || receipt.RunStatus != "succeeded" {
		t.Fatalf("plan review exit=%d out=%s err=%s requests=%v", code, stdout.String(), stderr.String(), responses.sent())
	}
	if sent := responses.sent(); !slices.Equal(sent, []string{"candidate_generation:" + chatGPTFixtureFinder, "candidate_verification:" + chatGPTFixtureChecker}) {
		t.Fatalf("plan requests %v", sent)
	}
	start, end := spendingTestNow.AddDate(0, 0, -1), spendingTestNow.AddDate(0, 0, 1)
	entries, err := store.Entries(start, end)
	if err != nil || len(entries) != 1 {
		t.Fatalf("ledger entries %+v %v", entries, err)
	}
	entry := entries[0]
	if !entry.Plan || len(entry.Scopes) != 0 || entry.CostMicroUSD != 0 || entry.RequestsSent != 2 || !entry.UsageKnown || entry.InputTokens != 240 || entry.OutputTokens != 160 || entry.ReasoningTokens != 60 || !slices.Equal(entry.Models, []string{chatGPTFixtureChecker, chatGPTFixtureFinder}) {
		t.Fatalf("the plan ledger line is %+v", entry)
	}
	requireNoChatGPTSecret(t, accounts, output.String(), directory, os.Getenv("XDG_STATE_HOME"))
}

// TestChatGPTPlanRefusalSendsNothingElse proves that a plan refusal ends the
// review: exactly one plan request was sent, with no retry and nothing on another route,
// and the ledger counts exactly what was sent.
func TestChatGPTPlanRefusalSendsNothingElse(t *testing.T) {
	store := spendingTestStore(t)
	accounts, responses, directory, command, output := chatGPTPlanFixture(t, "not_eligible")
	var stdout, stderr bytes.Buffer
	run(command, &stdout, &stderr)
	output.WriteString(stdout.String() + stderr.String())
	var receipt localModelReceipt
	if json.Unmarshal(stdout.Bytes(), &receipt) != nil || receipt.RunStatus == "succeeded" {
		t.Fatalf("a refused plan review succeeded: out=%s err=%s", stdout.String(), stderr.String())
	}
	sent := responses.sent()
	if !slices.Equal(sent, []string{"candidate_generation:" + chatGPTFixtureFinder}) {
		t.Fatalf("after the refusal the review sent %v", sent)
	}
	entries, err := store.Entries(spendingTestNow.AddDate(0, 0, -1), spendingTestNow.AddDate(0, 0, 1))
	if err != nil || len(entries) != 1 || !entries[0].Plan || len(entries[0].Scopes) != 0 || int(entries[0].RequestsSent) != len(sent) || entries[0].UsageKnown {
		t.Fatalf("ledger entries %+v %v", entries, err)
	}
	if _, paused := chatGPTPlanPause(t); paused {
		t.Fatal("a refusal that is not a usage limit paused the plan")
	}
	requireNoChatGPTSecret(t, accounts, output.String(), directory, os.Getenv("XDG_STATE_HOME"))
}

// TestChatGPTPlanUsageLimitPausesLaterReviews proves that a usage-limit
// answer pauses the account with OpenAI's reset time, and that the next
// review is refused before any request is sent.
func TestChatGPTPlanUsageLimitPausesLaterReviews(t *testing.T) {
	spendingTestStore(t)
	accounts, responses, directory, command, output := chatGPTPlanFixture(t, "usage_limit")
	var stdout, stderr bytes.Buffer
	run(command, &stdout, &stderr)
	output.WriteString(stdout.String() + stderr.String())
	first := len(responses.sent())
	if first != 1 {
		t.Fatalf("the usage limit was followed by more requests: %v", responses.sent())
	}
	if pause, paused := chatGPTPlanPause(t); !paused || !pause.ResetKnown || pause.Until.Sub(pause.PausedAt) != 10*time.Minute {
		t.Fatalf("pause %+v in force=%v", pause, paused)
	}
	stdout.Reset()
	stderr.Reset()
	run(command, &stdout, &stderr)
	output.WriteString(stdout.String() + stderr.String())
	if len(responses.sent()) != first {
		t.Fatalf("a paused plan still sent requests: %v", responses.sent())
	}
	if !strings.Contains(stderr.String(), "usage limit is reached") || !strings.Contains(stderr.String(), "Requests on the plan are paused") || !strings.Contains(stderr.String(), chatGPTManageUsageLabel+": "+chatgpt.UsageURL) {
		t.Fatalf("the paused review did not say why:\n%s", stderr.String())
	}
	requireNoChatGPTSecret(t, accounts, output.String(), directory, os.Getenv("XDG_STATE_HOME"))
}

// The pause is the account's: another setup on the same account sends
// nothing while it is in force.
func TestChatGPTPlanPauseStopsAnotherSetupOfTheAccount(t *testing.T) {
	spendingTestStore(t)
	accounts, responses, directory, command, output := chatGPTPlanFixture(t, "usage_limit")
	var stdout, stderr bytes.Buffer
	run(command, &stdout, &stderr)
	output.WriteString(stdout.String() + stderr.String())
	first := len(responses.sent())
	other, otherCommand := chatGPTPlanSetup(t, chatgpt.Account{ClientID: chatGPTFixtureClientID}, output)
	stdout.Reset()
	stderr.Reset()
	run(otherCommand, &stdout, &stderr)
	output.WriteString(stdout.String() + stderr.String())
	if len(responses.sent()) != first || !strings.Contains(stderr.String(), "Requests on the plan are paused") {
		t.Fatalf("another setup of a paused account sent %v:\n%s", responses.sent(), stderr.String())
	}
	requireNoChatGPTSecret(t, accounts, output.String(), directory, other, os.Getenv("XDG_STATE_HOME"))
}

// A sign-in OpenAI does not accept, for example one disconnected in the
// ChatGPT settings, ends the review with the command that signs in again.
func TestChatGPTPlanRefusedSignInSaysToSignInAgain(t *testing.T) {
	spendingTestStore(t)
	accounts, _, directory, command, output := chatGPTPlanFixture(t, "invalid_user")
	var stdout, stderr bytes.Buffer
	run(command, &stdout, &stderr)
	output.WriteString(stdout.String() + stderr.String())
	if !strings.Contains(stderr.String(), chatGPTSignInAgainLine) || !strings.Contains(chatGPTSignInAgainLine, "run `trestle init` in this repository and choose "+chatGPTSignInAgainLabel) {
		t.Fatalf("the review did not say how to sign in again:\n%s", stderr.String())
	}
	requireNoChatGPTSecret(t, accounts, output.String(), directory, os.Getenv("XDG_STATE_HOME"))
}

// An answer Open Trestle does not accept ends the review with one line that
// says why and names the request, and nothing of the answer.
func TestChatGPTPlanRejectedAnswerSaysWhyOnce(t *testing.T) {
	spendingTestStore(t)
	accounts, _, directory, command, output := chatGPTPlanFixture(t, "model_variant")
	var stdout, stderr bytes.Buffer
	run(command, &stdout, &stderr)
	output.WriteString(stdout.String() + stderr.String())
	line := "OpenAI answered, but Open Trestle did not accept the answer: " + chatGPTRejections[chatgpt.RejectModelVariant] + " (request req_fixture). If it happens again, report this line."
	if strings.Count(stderr.String(), line) != 1 {
		t.Fatalf("the review did not say once why the answer was not accepted:\n%s", stderr.String())
	}
	requireNoChatGPTSecret(t, accounts, output.String(), directory, os.Getenv("XDG_STATE_HOME"))
}

// A second request for the one-time address ends the sign-in, since another
// program may have read the address.
func TestChatGPTSignInEndsWhenTheAddressIsOpenedTwice(t *testing.T) {
	config := t.TempDir()
	if err := os.Chmod(config, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", config)
	accounts := &fakeChatGPTAccounts{t: t, codes: map[string]url.Values{}}
	chatGPTTransport = accounts
	previousBrowser := uiOpenBrowser
	noRedirect := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	statuses := []int{}
	uiOpenBrowser = func(address string) error {
		for range 2 {
			response, err := noRedirect.Get(address)
			if err != nil {
				return err
			}
			_ = response.Body.Close()
			statuses = append(statuses, response.StatusCode)
		}
		return nil
	}
	t.Cleanup(func() { chatGPTTransport, uiOpenBrowser = nil, previousBrowser })
	client, err := newChatGPTClient()
	if err != nil {
		t.Fatal(err)
	}
	output := &bytes.Buffer{}
	w := latestReviewPrinter(context.Background(), output, "")
	_, err = w.chatGPTSignIn(client, "")
	if err == nil || !strings.Contains(err.Error(), "the sign-in address was opened twice; start again") || !slices.Equal(statuses, []int{http.StatusFound, http.StatusGone}) {
		t.Fatalf("sign-in after a second request: %v, statuses %v", err, statuses)
	}
	if listed, err := client.Accounts(context.Background()); err != nil || len(listed) != 0 {
		t.Fatalf("accounts %+v %v", listed, err)
	}
}

// TestChatGPTPlanUsageUnavailableStopsWithoutAPause proves that a
// subscription_sharing_usage_unavailable answer in a response.failed event
// ends the review after its one request, writes no usage-limit pause, and
// says so plainly.
func TestChatGPTPlanUsageUnavailableStopsWithoutAPause(t *testing.T) {
	spendingTestStore(t)
	accounts, responses, directory, command, output := chatGPTPlanFixture(t, "usage_unavailable")
	var stdout, stderr bytes.Buffer
	run(command, &stdout, &stderr)
	output.WriteString(stdout.String() + stderr.String())
	if sent := responses.sent(); !slices.Equal(sent, []string{"candidate_generation:" + chatGPTFixtureFinder}) {
		t.Fatalf("after unavailable plan usage the review sent %v", sent)
	}
	if _, paused := chatGPTPlanPause(t); paused {
		t.Fatal("unavailable plan usage paused the plan")
	}
	if !strings.Contains(stderr.String(), chatGPTUsageUnavailableLine) {
		t.Fatalf("the review did not say that plan usage is unavailable:\n%s", stderr.String())
	}
	requireNoChatGPTSecret(t, accounts, output.String(), directory, os.Getenv("XDG_STATE_HOME"))
}

// Unavailable plan usage at admission is sent again on the plan route after
// OpenAI's Retry-After, as OpenAI documents for it: once it passes the review
// completes, and three in a row fail it as a rate limit to wait for. No pause
// is written either way.
func TestChatGPTPlanUsageUnavailableAtAdmissionIsSentAgain(t *testing.T) {
	spendingTestStore(t)
	accounts, responses, directory, command, output := chatGPTPlanFixture(t, "usage_unavailable_admission_once")
	var stdout, stderr bytes.Buffer
	code := run(command, &stdout, &stderr)
	output.WriteString(stdout.String() + stderr.String())
	var receipt localModelReceipt
	if code != 4 || json.Unmarshal(stdout.Bytes(), &receipt) != nil || receipt.RunStatus != "succeeded" {
		t.Fatalf("plan review exit=%d out=%s err=%s", code, stdout.String(), stderr.String())
	}
	generation := "candidate_generation:" + chatGPTFixtureFinder
	if sent := responses.sent(); !slices.Equal(sent, []string{generation, generation, "candidate_verification:" + chatGPTFixtureChecker}) {
		t.Fatalf("requests %v", sent)
	}
	if _, paused := chatGPTPlanPause(t); paused || strings.Contains(stderr.String(), chatGPTUsageUnavailableLine) {
		t.Fatalf("a passing retry paused the plan or reported a failure:\n%s", stderr.String())
	}
	requireNoChatGPTSecret(t, accounts, output.String(), directory, os.Getenv("XDG_STATE_HOME"))

	responses.mu.Lock()
	responses.refusal, responses.requests = "usage_unavailable_admission", nil
	responses.mu.Unlock()
	stdout.Reset()
	stderr.Reset()
	run(command, &stdout, &stderr)
	if sent := responses.sent(); !slices.Equal(sent, []string{generation, generation, generation}) || !strings.Contains(stdout.String(), `"failure_detail":"provider_rate_limited"`) {
		t.Fatalf("requests %v, out=%s", sent, stdout.String())
	}
	if _, paused := chatGPTPlanPause(t); paused {
		t.Fatal("unavailable plan usage paused the plan")
	}
}

// TestDoctorOnAChatGPTPlanSetup runs `trestle doctor --live` on a setup that
// `trestle init` saved for a signed-in ChatGPT account: it shows the sign-in,
// the token's freshness without the token, no pause, and both models in the
// plan's model list.
func TestDoctorOnAChatGPTPlanSetup(t *testing.T) {
	keyStoreForTest(t)
	clearSessionKeys(t)
	spendingTestStore(t)
	remoteScannerInstalled(t)
	t.Setenv("HOME", t.TempDir())
	checkout := latestChangeCheckout(t)
	output := &bytes.Buffer{}
	accounts, account := chatGPTSignedIn(t, output)
	// The setup names the account by the tag `trestle keys` shows.
	setup := runInitScriptAsIs(t, checkout, []string{"--no-input", "--provider", chatGPTPlanProvider, "--chatgpt-account", chatGPTAccountTag(account), "--generation-model", chatGPTFixtureFinder, "--verification-model", chatGPTFixtureChecker, "--context-tokens", "128000", "--output-tokens", "8192", "--declare-remote-route", "--declare-chatgpt-plan", "--specialists", "none"})
	output.WriteString(setup.stdout + setup.stderr)
	if setup.code != initExitDone {
		t.Fatalf("setup: exit=%d\n%s\n%s", setup.code, setup.stdout, setup.stderr)
	}
	useDoctorSandbox(t, nil)
	usePlatform(t, "linux/amd64")
	code, out, errText := runDoctorIn(t, checkout, "--live")
	output.WriteString(out + errText)
	assertInOrder(t, out,
		"Keys", "✓ ChatGPT account "+chatGPTAccountTag(account)+" signed in · "+chatGPTUsingPlanLabel, "✓ Token valid until", "Usage limit no pause in force",
		"Spending", chatGPTUsingPlanLabel+": no spending limit applies",
		"Network checks (--live)", "✓ Model list read from api.openai.com with the ChatGPT sign-in, 2 models", "✓ Finder "+chatGPTFixtureFinder+" is listed", "✓ Checker "+chatGPTFixtureChecker+" is listed",
	)
	if code != 0 && !strings.Contains(out, "needs a look") {
		t.Fatalf("doctor exit=%d\n%s%s", code, out, errText)
	}
	resolved, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	requireNoChatGPTSecret(t, accounts, output.String(), defaultSetupDirectory(resolved), os.Getenv("XDG_STATE_HOME"))
}

// chatGPTFolderDigests is the SHA-256 of each file of the chatgpt folder.
func chatGPTFolderDigests(t *testing.T) map[string]string {
	t.Helper()
	dir, err := chatGPTDirectory()
	if err != nil {
		t.Fatal(err)
	}
	digests := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		content, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(content)
		digests[entry.Name()] = base64.RawURLEncoding.EncodeToString(sum[:])
	}
	return digests
}

// Plain `trestle doctor`, its --json and GET /api/doctor read the sign-in
// from the saved record: a token that is due is not renewed, nothing in the
// chatgpt folder changes, and no output names the account's email.
func TestDoctorReadsTheChatGPTSignInWithoutRenewingIt(t *testing.T) {
	keyStoreForTest(t)
	clearSessionKeys(t)
	spendingTestStore(t)
	remoteScannerInstalled(t)
	t.Setenv("HOME", t.TempDir())
	checkout := latestChangeCheckout(t)
	output := &bytes.Buffer{}
	accounts, account := chatGPTSignedIn(t, output)
	setup := runInitScriptAsIs(t, checkout, []string{"--no-input", "--provider", chatGPTPlanProvider, "--chatgpt-account", chatGPTAccountTag(account), "--generation-model", chatGPTFixtureFinder, "--verification-model", chatGPTFixtureChecker, "--context-tokens", "128000", "--output-tokens", "8192", "--declare-remote-route", "--declare-chatgpt-plan", "--specialists", "none"})
	if setup.code != initExitDone {
		t.Fatalf("setup: exit=%d\n%s\n%s", setup.code, setup.stdout, setup.stderr)
	}
	// A new sign-in whose token is due for renewal within the minute; the fake
	// refuses a renewal, which would clear the tokens.
	accounts.mu.Lock()
	accounts.expiresIn = 60
	accounts.mu.Unlock()
	client, err := newChatGPTClient()
	if err != nil {
		t.Fatal(err)
	}
	open, stop := chatGPTAuthorizationOpener(func(string) {}, func() { t.Error("the one-time address was opened twice") })
	_, err = client.SignIn(context.Background(), "", open)
	stop()
	if err != nil {
		t.Fatal(err)
	}
	before := chatGPTFolderDigests(t)
	useDoctorSandbox(t, nil)
	usePlatform(t, "linux/amd64")
	_, plain, errText := runDoctorIn(t, checkout)
	_, document, jsonErr := runDoctorIn(t, checkout, "--json")
	resolved, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	server, address, err := webui.Listen(ctx, terminalBackend{checkout: resolved}, 0, webui.Files())
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan struct{})
	go func() {
		defer close(served)
		_ = server.Serve()
	}()
	t.Cleanup(func() {
		cancel()
		<-served
	})
	base, token, _ := strings.Cut(address, "/#token=")
	request, err := http.NewRequest(http.MethodGet, base+"/api/doctor", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	page, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/doctor: %d %v", response.StatusCode, err)
	}
	for name, text := range map[string]string{"doctor": plain + errText, "doctor --json": document + jsonErr, "GET /api/doctor": string(page)} {
		if strings.Contains(text, "someone@example.com") || !strings.Contains(text, "account "+chatGPTAccountTag(account)) || !strings.Contains(text, "valid until") {
			t.Errorf("%s:\n%s", name, text)
		}
		output.WriteString(text)
	}
	if after := chatGPTFolderDigests(t); !maps.Equal(after, before) {
		t.Fatal("doctor renewed or rewrote the ChatGPT sign-in")
	}
	requireNoChatGPTSecret(t, accounts, output.String(), defaultSetupDirectory(resolved), os.Getenv("XDG_STATE_HOME"))
}
