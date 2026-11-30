package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
	"github.com/georgejieh/open-trestle/adapters/providers/openai"
	"github.com/georgejieh/open-trestle/internal/fileauthority"
	"github.com/georgejieh/open-trestle/internal/provider"
	"github.com/georgejieh/open-trestle/runtimecatalog"
	"github.com/georgejieh/open-trestle/runtimeconfig"
)

// Reviews on a ChatGPT plan. `trestle init` signs in with ChatGPT in the
// browser and saves a setup whose routes use the plan (provider chatgpt-plan,
// runtime policy version 9). The sign-in's records are in the chatgpt folder
// beside the credential folder, owner-only; they hold the only copy of the
// tokens. A setup names the account only by the client ID OpenAI issued.
//
// When OpenAI answers that the plan's usage limit is reached, the setup
// folder keeps chatgpt-pause.json, and no review sends a plan request until
// the pause ends: at the reset time OpenAI named, or chatGPTPauseWithoutReset
// after the refusal when it named none. A new sign-in in `trestle init` ends
// it too.

const (
	chatGPTPlanProvider     = provider.ChatGPTPlanProviderID
	chatGPTContinueLabel    = "Continue with ChatGPT"
	chatGPTUsingPlanLabel   = "Using ChatGPT plan"
	chatGPTManageUsageLabel = "Manage usage"
	chatGPTNoSpendingLimit  = chatGPTUsingPlanLabel + ": no spending limit applies; plan usage counts against the ChatGPT plan's own limits"
	// chatGPTAuthorizeHost is the host of OpenAI's sign-in page, the only
	// place the authorization opener sends the browser.
	chatGPTAuthorizeHost = "auth.openai.com"

	chatGPTPauseName     = "chatgpt-pause.json"
	chatGPTPauseContract = "open-trestle/chatgpt-plan-pause"
	maxChatGPTPauseBytes = 4096
	// chatGPTPauseWithoutReset is how long a usage-limit pause lasts when
	// OpenAI's answer names no time to wait. It is when the next try is
	// allowed, not when the limit resets, which OpenAI does not say.
	chatGPTPauseWithoutReset = 10 * time.Minute
	// maxChatGPTPause bounds a reset time OpenAI names.
	maxChatGPTPause = 31 * 24 * time.Hour
)

// chatGPTTransport carries the sign-in's requests to OpenAI when set. Tests
// replace it; production uses the client's own transport.
var chatGPTTransport http.RoundTripper

// chatGPTManageUsage is the "Manage usage" line.
func chatGPTManageUsage() string {
	return chatGPTManageUsageLabel + ": " + chatgpt.UsageURL
}

// chatGPTDirectory is the folder of the ChatGPT sign-in records: chatgpt
// beside the credential folder.
func chatGPTDirectory() (string, error) {
	dir, err := providerCredentialDirectory()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(dir), "chatgpt"), nil
}

func newChatGPTClient() (*chatgpt.Client, error) {
	dir, err := chatGPTDirectory()
	if err != nil {
		return nil, chatgpt.ErrUnavailable
	}
	if chatGPTTransport != nil {
		return chatgpt.NewClientWithTransport(dir, chatGPTTransport)
	}
	return chatgpt.NewClient(dir)
}

// chatGPTAuthorizationOpener returns the opener chatgpt.Client.SignIn calls
// with the authorization URL, and the stop that ends its redirect server.
// The URL carries one-time values and, on a repeat sign-in, the retained ID
// token, so it never reaches a command line or the screen: the browser opens
// a one-time address on 127.0.0.1 that redirects to it, and show receives
// that address to print in case the browser does not open. An authorization
// URL that is not an https URL on chatGPTAuthorizeHost is refused.
func chatGPTAuthorizationOpener(show func(address string)) (func(string) error, func()) {
	var mu sync.Mutex
	var server *http.Server
	open := func(authorization string) error {
		if parsed, err := url.Parse(authorization); err != nil || parsed.Scheme != "https" || parsed.Host != chatGPTAuthorizeHost || parsed.User != nil {
			return errors.New("the authorization URL is not on " + chatGPTAuthorizeHost)
		}
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return err
		}
		secret := make([]byte, 16)
		if _, err := rand.Read(secret); err != nil {
			_ = listener.Close()
			return err
		}
		path := "/sign-in/" + hex.EncodeToString(secret)
		var once sync.Once
		redirect := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != path || r.Method != http.MethodGet {
				http.NotFound(w, r)
				return
			}
			first := false
			once.Do(func() { first = true })
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			if !first {
				w.WriteHeader(http.StatusGone)
				return
			}
			w.Header().Set("Location", authorization)
			w.WriteHeader(http.StatusFound)
		})}
		mu.Lock()
		server = redirect
		mu.Unlock()
		go func() { _ = redirect.Serve(listener) }()
		address := "http://" + listener.Addr().String() + path
		show(address)
		// The address is shown, so a browser that does not open is not an error.
		_ = uiOpenBrowser(address)
		return nil
	}
	stop := func() {
		mu.Lock()
		defer mu.Unlock()
		if server != nil {
			_ = server.Close()
		}
	}
	return open, stop
}

// chatGPTAccountTag is a stable label for an account that holds no secret:
// the first eight digits of its credential identity. An email may be missing,
// unverified or shared by several accounts, so the tag, not the email, tells
// accounts apart.
func chatGPTAccountTag(account chatgpt.Account) string {
	identity, ok := runtimeconfig.ChatGPTAccountIdentity(account.ClientID)
	if !ok {
		return "unknown"
	}
	return identity[:8]
}

// chatGPTAccountName names an account for the screen: its email, when the
// sign-in gave one, and its tag.
func chatGPTAccountName(account chatgpt.Account) string {
	if account.Email == "" {
		return "ChatGPT account " + chatGPTAccountTag(account)
	}
	return account.Email + " (account " + chatGPTAccountTag(account) + ")"
}

// chatGPTSignInProblem words a sign-in failure for the screen. Errors of the
// chatgpt package never carry a token.
func chatGPTSignInProblem(err error) string {
	switch {
	case errors.Is(err, chatgpt.ErrConsentDeclined):
		return "the sign-in was declined in the browser"
	case errors.Is(err, chatgpt.ErrPlanUsageDisabled):
		return "the sign-in did not allow ChatGPT plan usage; sign in again and allow it"
	case errors.Is(err, chatgpt.ErrAccountMismatch):
		return "the browser signed in to a different ChatGPT account than this one"
	case errors.Is(err, chatgpt.ErrTemporary):
		return "OpenAI's sign-in service did not answer; try again later"
	case errors.Is(err, chatgpt.ErrUnavailable):
		return err.Error()
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "the sign-in was stopped"
	}
	return err.Error()
}

// reviewCredentials is a review's credential resolver: API keys from the
// provider key lookup, and the ChatGPT plan connections of a policy from the
// chatgpt folder. setup is the setup folder that keeps the usage-limit
// pause, or "" for a review that has none.
// plan, when set, is told of the plan failures to report after the run.
type reviewCredentials struct {
	runtimecatalog.EnvironmentOpenAICredentialResolver
	setup string
	plan  *planReview
}

func newReviewCredentials(lookup func(string) string, setup string) (reviewCredentials, error) {
	keys, err := runtimecatalog.NewEnvironmentOpenAICredentialResolver(lookup)
	if err != nil {
		return reviewCredentials{}, err
	}
	return reviewCredentials{EnvironmentOpenAICredentialResolver: keys, setup: setup}, nil
}

func (r reviewCredentials) ResolveChatGPTPlan(clientID string) (runtimecatalog.ChatGPTPlanConnection, error) {
	if _, ok := runtimeconfig.ChatGPTAccountIdentity(clientID); !ok {
		return runtimecatalog.ChatGPTPlanConnection{}, chatgpt.ErrNoAccount
	}
	client, err := newChatGPTClient()
	if err != nil {
		return runtimecatalog.ChatGPTPlanConnection{}, err
	}
	setup, plan := r.setup, r.plan
	return runtimecatalog.ChatGPTPlanConnection{Tokens: openai.ChatGPTPlanTokens(client, clientID), OnFailure: func(failure *chatgpt.PlanError) {
		plan.observe(failure)
		if setup != "" && failure.Recovery() == chatgpt.RecoveryPause {
			_ = writeChatGPTPause(context.Background(), setup, clientID, failure.RetryAfter, spendingNow())
		}
	}}, nil
}

// setupFolderOf returns the setup folder whose routes.json is inventory, or
// "".
func setupFolderOf(inventory string) string {
	dir := filepath.Dir(inventory)
	if inventory != filepath.Join(dir, "routes.json") || !setupExists(dir) {
		return ""
	}
	return dir
}

// chatGPTPause is chatgpt-pause.json: when the plan's usage limit was
// reached, until when no plan request is sent, and whether OpenAI named that
// time. It names the account by its credential identity, never a token.
type chatGPTPause struct {
	Contract   string `json:"contract"`
	Version    int    `json:"schema_version"`
	Account    string `json:"account_identity"`
	PausedAt   string `json:"paused_at"`
	Until      string `json:"until"`
	ResetKnown bool   `json:"reset_known"`
}

func (p chatGPTPause) valid() bool {
	paused, err := time.Parse(time.RFC3339, p.PausedAt)
	until, untilErr := time.Parse(time.RFC3339, p.Until)
	return p.Contract == chatGPTPauseContract && p.Version == 1 && err == nil && untilErr == nil && until.After(paused) && until.Sub(paused) <= maxChatGPTPause && len(p.Account) == 64
}

// until is when the pause ends.
func (p chatGPTPause) until() time.Time {
	at, _ := time.Parse(time.RFC3339, p.Until)
	return at
}

// writeChatGPTPause records a usage-limit pause for clientID's account in the
// setup folder. retryAfter is the delay OpenAI named, or zero.
func writeChatGPTPause(ctx context.Context, setup, clientID string, retryAfter time.Duration, now time.Time) error {
	identity, ok := runtimeconfig.ChatGPTAccountIdentity(clientID)
	if !ok {
		return chatgpt.ErrNoAccount
	}
	now = now.UTC().Truncate(time.Second)
	pause := chatGPTPause{Contract: chatGPTPauseContract, Version: 1, Account: identity, PausedAt: now.Format(time.RFC3339)}
	until := now.Add(chatGPTPauseWithoutReset)
	if retryAfter > 0 {
		until, pause.ResetKnown = now.Add(min(retryAfter, maxChatGPTPause)), true
		if !until.After(now) {
			until = now.Add(time.Second)
		}
	}
	pause.Until = until.Truncate(time.Second).Format(time.RFC3339)
	if !pause.valid() {
		return errors.New("invalid ChatGPT plan pause")
	}
	encoded, err := json.Marshal(pause)
	if err != nil {
		return err
	}
	return fileauthority.ReplaceProtectedFile(ctx, filepath.Join(setup, chatGPTPauseName), append(encoded, '\n'), maxChatGPTPauseBytes, nil)
}

// readChatGPTPause returns the setup's pause while it is in force. An expired
// pause is removed.
func readChatGPTPause(ctx context.Context, setup string, now time.Time) (chatGPTPause, bool) {
	if setup == "" {
		return chatGPTPause{}, false
	}
	path := filepath.Join(setup, chatGPTPauseName)
	content, err := readProtectedFile(path, maxChatGPTPauseBytes)
	if err != nil {
		return chatGPTPause{}, false
	}
	var pause chatGPTPause
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&pause) != nil || decoder.Decode(&struct{}{}) != io.EOF || !pause.valid() {
		return chatGPTPause{}, false
	}
	if !now.Before(pause.until()) {
		_ = clearChatGPTPause(ctx, setup)
		return chatGPTPause{}, false
	}
	return pause, true
}

// clearChatGPTPause removes the setup's pause, if there is one.
func clearChatGPTPause(ctx context.Context, setup string) error {
	path := filepath.Join(setup, chatGPTPauseName)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return fileauthority.RemoveValidatedProtectedFile(context.WithoutCancel(ctx), path, maxChatGPTPauseBytes, func(content []byte) error {
		var pause chatGPTPause
		if json.Unmarshal(content, &pause) != nil || pause.Contract != chatGPTPauseContract {
			return errors.New("not a ChatGPT plan pause")
		}
		return nil
	})
}

// chatGPTPauseLine says that a pause is in force and until when.
func chatGPTPauseLine(pause chatGPTPause) string {
	until := pause.until().UTC().Format("2006-01-02 15:04 UTC")
	if pause.ResetKnown {
		return fmt.Sprintf("OpenAI answered that the ChatGPT plan's usage limit is reached. Requests on the plan are paused; OpenAI asked to wait until %s, when the next try is allowed.", until)
	}
	return fmt.Sprintf("OpenAI answered that the ChatGPT plan's usage limit is reached. Requests on the plan are paused; the next try is allowed at %s.", until)
}

// chatGPTUsageUnavailableLine is the line after a request OpenAI answered
// with subscription_sharing_usage_unavailable. It writes no pause.
const chatGPTUsageUnavailableLine = "OpenAI answered that ChatGPT plan usage is unavailable right now, so the request failed and was not retried. Try the review again later."

// planReview is the ChatGPT plan state of one review invocation; nil when
// the policy has no plan connection.
type planReview struct {
	setup  string
	stderr io.Writer
	mu     sync.Mutex
	said   bool
	// unavailable is set by a usage-unavailable answer not yet reported.
	unavailable bool
}

// observe notes a plan failure that finish reports.
func (p *planReview) observe(failure *chatgpt.PlanError) {
	if p == nil || failure.Code != "subscription_sharing_usage_unavailable" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.unavailable = true
}

// finish runs after a member run: it reports a usage-unavailable answer, and
// a usage-limit pause the run may have started.
func (p *planReview) finish(ctx context.Context) {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.unavailable {
		p.unavailable = false
		fmt.Fprintln(p.stderr, chatGPTUsageUnavailableLine)
	}
	p.mu.Unlock()
	p.refuse(ctx)
}

func newPlanReview(inputs localModelReviewInputs, options localModelReviewOptions, stderr io.Writer) *planReview {
	for _, connection := range inputs.policy.Connections() {
		if connection.RequestProfile() == runtimeconfig.ChatGPTPlanProfile {
			return &planReview{setup: setupFolderOf(options.inventory), stderr: stderr}
		}
	}
	return nil
}

// refuse reports whether a usage-limit pause is in force; the caller then
// returns the refusal result without sending a request. It says why once per
// invocation.
func (p *planReview) refuse(ctx context.Context) bool {
	if p == nil {
		return false
	}
	pause, paused := readChatGPTPause(ctx, p.setup, spendingNow())
	if !paused {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.said {
		p.said = true
		fmt.Fprintln(p.stderr, chatGPTPauseLine(pause))
		fmt.Fprintln(p.stderr, chatGPTManageUsage())
	}
	return true
}
