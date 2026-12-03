package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"sync"
	"time"

	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
	"github.com/georgejieh/open-trestle/adapters/providers/openai"
	"github.com/georgejieh/open-trestle/internal/provider"
	"github.com/georgejieh/open-trestle/runtimecatalog"
	"github.com/georgejieh/open-trestle/runtimeconfig"
)

// Reviews on a ChatGPT plan. `trestle init` signs in with ChatGPT in the
// browser and saves a setup whose routes use the plan (provider chatgpt-plan,
// runtime policy version 9). The sign-in's records are in the chatgpt folder
// beside the credential folder, owner-only; they hold the only copy of the
// tokens. A setup names the account only by the client ID OpenAI issued, and
// the screen names it by its tag.
//
// When OpenAI answers that the plan's usage limit is reached, the account is
// paused beside its record in the chatgpt folder, and no plan request of the
// account is sent until the pause ends, by any review, setup or process:
// after the refusal's Retry-After, or chatgpt.PauseWithoutReset after the
// refusal when it has none. A new sign-in of the account ends it too.

const (
	chatGPTPlanProvider     = provider.ChatGPTPlanProviderID
	chatGPTContinueLabel    = "Continue with ChatGPT"
	chatGPTSignInAgainLabel = "Sign in to ChatGPT again"
	// chatGPTSignInAgainHint is how to sign in again the account of a setup
	// on the ChatGPT plan.
	chatGPTSignInAgainHint  = "run `trestle init` in this repository and choose " + chatGPTSignInAgainLabel
	chatGPTUsingPlanLabel   = "Using ChatGPT plan"
	chatGPTManageUsageLabel = "Manage usage"
	chatGPTNoSpendingLimit  = chatGPTUsingPlanLabel + ": no spending limit applies; plan usage counts against the ChatGPT plan's own limits"
	// chatGPTAuthorizeHost is the host of OpenAI's sign-in page, the only
	// place the authorization opener sends the browser.
	chatGPTAuthorizeHost = "auth.openai.com"
)

// errChatGPTAddressReused ends a sign-in whose one-time address was opened a
// second time: another program on this machine may have read the address,
// for example from a process list.
var errChatGPTAddressReused = errors.New("the sign-in address was opened twice; start again")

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
// that address to print in case the browser does not open. A second request
// for the address is refused and calls abort, which should end the sign-in
// with errChatGPTAddressReused. An authorization URL that is not an https URL
// on chatGPTAuthorizeHost is refused.
func chatGPTAuthorizationOpener(show func(address string), abort func()) (func(string) error, func()) {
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
				abort()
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

// chatGPTSignInContext is the context of one sign-in in the browser, and the
// abort that chatGPTAuthorizationOpener calls when its address is opened
// twice. chatGPTSignInEnd words how such a sign-in ended.
func chatGPTSignInContext(parent context.Context) (context.Context, func(), context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(parent)
	return ctx, func() { cancel(errChatGPTAddressReused) }, func() { cancel(nil) }
}

// chatGPTSignInEnd is err of a sign-in run with ctx, or errChatGPTAddressReused
// when its address was opened twice.
func chatGPTSignInEnd(ctx context.Context, err error) error {
	if err != nil && errors.Is(context.Cause(ctx), errChatGPTAddressReused) {
		return errChatGPTAddressReused
	}
	return err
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

// chatGPTAccountName names an account for the screen and any output, by its
// tag. The email is never shown.
func chatGPTAccountName(account chatgpt.Account) string {
	return "ChatGPT account " + chatGPTAccountTag(account)
}

// chatGPTAccountNamed is the saved account that name names: by its client
// ID, or by the tag `trestle keys` shows when exactly one account has it.
func chatGPTAccountNamed(accounts []chatgpt.Account, name string) (chatgpt.Account, bool) {
	for _, account := range accounts {
		if account.ClientID == name {
			return account, true
		}
	}
	var tagged []chatgpt.Account
	for _, account := range accounts {
		if chatGPTAccountTag(account) == name {
			tagged = append(tagged, account)
		}
	}
	if len(tagged) == 1 {
		return tagged[0], true
	}
	return chatgpt.Account{}, false
}

// chatGPTSignInProblem words a sign-in failure for the screen. Errors of the
// chatgpt package never carry a token.
func chatGPTSignInProblem(err error) string {
	switch {
	case errors.Is(err, errChatGPTAddressReused):
		return err.Error()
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
// chatgpt folder. plan, when set, is told of the plan failures to report
// after the run.
type reviewCredentials struct {
	runtimecatalog.EnvironmentOpenAICredentialResolver
	plan *planReview
}

func newReviewCredentials(lookup func(string) string) (reviewCredentials, error) {
	keys, err := runtimecatalog.NewEnvironmentOpenAICredentialResolver(lookup)
	if err != nil {
		return reviewCredentials{}, err
	}
	return reviewCredentials{EnvironmentOpenAICredentialResolver: keys}, nil
}

// ResolveChatGPTPlan is the plan connection of clientID's account. Each
// request reads the account's pause and token; a usage-limit answer pauses
// the account for every review.
func (r reviewCredentials) ResolveChatGPTPlan(clientID string) (runtimecatalog.ChatGPTPlanConnection, error) {
	if _, ok := runtimeconfig.ChatGPTAccountIdentity(clientID); !ok {
		return runtimecatalog.ChatGPTPlanConnection{}, chatgpt.ErrNoAccount
	}
	client, err := newChatGPTClient()
	if err != nil {
		return runtimecatalog.ChatGPTPlanConnection{}, err
	}
	plan := r.plan
	return runtimecatalog.ChatGPTPlanConnection{Tokens: planTokens{PlanTokenSource: openai.ChatGPTPlanTokens(client, clientID), plan: plan}, OnFailure: func(failure *chatgpt.PlanError) {
		plan.observe(failure)
		if failure.Recovery() == chatgpt.RecoveryPause {
			if _, err := client.PausePlan(context.Background(), clientID, failure.RetryAfter); err != nil {
				plan.pauseFailed(err)
			}
		}
	}}, nil
}

// planTokens is a plan connection's token source that tells the review of a
// sign-in that can no longer be used.
type planTokens struct {
	openai.PlanTokenSource
	plan *planReview
}

func (t planTokens) PlanToken(ctx context.Context) (openai.Authorizer, error) {
	token, err := t.PlanTokenSource.PlanToken(ctx)
	if errors.Is(err, chatgpt.ErrSignInRequired) || errors.Is(err, chatgpt.ErrPlanUsageDisabled) || errors.Is(err, chatgpt.ErrNoAccount) {
		t.plan.signInAgain()
	}
	return token, err
}

// chatGPTPauseLine says that a pause is in force and until when.
func chatGPTPauseLine(pause chatgpt.Pause) string {
	until := pause.Until.UTC().Format("2006-01-02 15:04 UTC")
	if pause.ResetKnown {
		return fmt.Sprintf("OpenAI answered that the ChatGPT plan's usage limit is reached. Requests on the plan are paused; OpenAI asked to wait until %s, when the next try is allowed.", until)
	}
	return fmt.Sprintf("OpenAI answered that the ChatGPT plan's usage limit is reached. Requests on the plan are paused; the next try is allowed at %s.", until)
}

// chatGPTUsageUnavailableLine is the line after a request that OpenAI had
// accepted failed with subscription_sharing_usage_unavailable, which may have
// run, so it is not sent again. It writes no pause.
const chatGPTUsageUnavailableLine = "OpenAI answered that ChatGPT plan usage is unavailable right now, so the request failed and was not retried. Try the review again later."

// chatGPTSignInAgainLine is the line after OpenAI refused the sign-in, or
// after the sign-in ended on this machine.
const chatGPTSignInAgainLine = "OpenAI did not accept the ChatGPT sign-in, or it has ended, for example because Open Trestle was disconnected in your ChatGPT settings. To sign in again, " + chatGPTSignInAgainHint + "."

// chatGPTRejections word each chatgpt.Rejection after "Open Trestle did not
// accept the answer: ".
var chatGPTRejections = map[chatgpt.Rejection]string{
	chatgpt.RejectNotEventStream:      "it is neither an event stream nor JSON, which are the forms Open Trestle reads",
	chatgpt.RejectNoContentType:       "it does not say what kind of content it is, and it starts like neither an event stream, JSON nor a web page",
	chatgpt.RejectEmptyBody:           "it is empty: status 200 with no content",
	chatgpt.RejectHTML:                "it is a web page, not an answer from the API; a proxy or a sign-in page may be in the way",
	chatgpt.RejectJSONBody:            "it is JSON, but neither a response nor an error",
	chatgpt.RejectStreamTooLarge:      "it is longer than the 8 MiB Open Trestle reads",
	chatgpt.RejectMalformedStream:     "one of its events is not readable JSON",
	chatgpt.RejectEventKeys:           "its last event has a field name that is empty, has a capital letter or appears twice",
	chatgpt.RejectNoResponse:          "its last event carries no response",
	chatgpt.RejectUndecodableResponse: "its response has a field of the wrong type",
	chatgpt.RejectStatusNotCompleted:  "it says the response is complete, but the response's own status says otherwise",
	chatgpt.RejectID:                  "its response ID is missing or too long",
	chatgpt.RejectObjectNotResponse:   "it is not marked as a response",
	chatgpt.RejectModelDiffers:        "it names a different model than the one that was asked for",
	chatgpt.RejectModelVariant:        "it names a variant of the model that was asked for, such as a dated version, not the model itself",
	chatgpt.RejectTooManyOutputItems:  "it has more output items than Open Trestle reads",
	chatgpt.RejectFinishReason:        "it says the response is complete but also gives a reason for stopping early",
	chatgpt.RejectOutputItemKind:      "it has an output item Open Trestle does not handle, such as a tool call",
	chatgpt.RejectReasoningItem:       "one of its reasoning items is not in the expected form",
	chatgpt.RejectMessage:             "its message is not a finished assistant message with an ID",
	chatgpt.RejectOutputPart:          "a part of its message is empty or is neither text nor a refusal",
	chatgpt.RejectNoOutputText:        "it has no answer text",
	chatgpt.RejectUsage:               "its token counts do not add up",
	chatgpt.RejectResponse:            "it failed Open Trestle's final check of an answer, for example on its total size",
	chatgpt.RejectIncompleteReason:    "it stopped early for a reason Open Trestle does not know",
	chatgpt.RejectUnexpectedStatus:    "it came with HTTP status %d, which the ChatGPT plan does not use",
}

// chatGPTRejectionLine says what Open Trestle did not accept in an answer on
// the plan, with the request ID to report.
func chatGPTRejectionLine(failure *chatgpt.PlanError) string {
	sentence := chatGPTRejections[failure.Rejection]
	if failure.Rejection == chatgpt.RejectUnexpectedStatus {
		sentence = fmt.Sprintf(sentence, failure.Status)
	}
	line := "OpenAI answered, but Open Trestle did not accept the answer: " + sentence
	if failure.RequestID != "" {
		line += " (request " + failure.RequestID + ")"
	}
	return line + ". If it happens again, report this line."
}

// planReview is the ChatGPT plan state of one review invocation; nil when
// the policy has no plan connection.
type planReview struct {
	clientID string
	stderr   io.Writer
	mu       sync.Mutex
	said     bool
	// unavailable is set by a usage-unavailable answer, signIn by a sign-in
	// that cannot be used, and pauseErr by a pause that could not be saved,
	// each until finish reports it.
	unavailable bool
	signIn      bool
	pauseErr    error
	// rejected is the first answer Open Trestle did not accept, until finish
	// reports it; rejectionSaid keeps it to one line per invocation.
	rejected      *chatgpt.PlanError
	rejectionSaid bool
}

// observe notes a plan failure that finish reports.
func (p *planReview) observe(failure *chatgpt.PlanError) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if failure.Rejection != 0 && p.rejected == nil && !p.rejectionSaid {
		p.rejected = failure
	}
	switch {
	// At admission the gateway sends the request again; a review that still
	// fails says to wait, as for any rate limit.
	case failure.Code == "subscription_sharing_usage_unavailable" && failure.Failure != chatgpt.FailureAdmission:
		p.unavailable = true
	case failure.Recovery() == chatgpt.RecoveryCheckCredential:
		p.signIn = true
	}
}

// signInAgain notes a sign-in that can no longer be used.
func (p *planReview) signInAgain() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.signIn = true
}

// pauseFailed notes a usage-limit pause that could not be saved.
func (p *planReview) pauseFailed(err error) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pauseErr = err
}

// finish runs after a member run: it reports a usage-unavailable answer, a
// sign-in to renew, an answer Open Trestle did not accept and a pause that
// could not be saved, and a usage-limit pause the run may have started.
func (p *planReview) finish(ctx context.Context) {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.unavailable {
		p.unavailable = false
		fmt.Fprintln(p.stderr, chatGPTUsageUnavailableLine)
	}
	if p.signIn {
		p.signIn = false
		fmt.Fprintln(p.stderr, chatGPTSignInAgainLine)
	}
	if p.rejected != nil {
		fmt.Fprintln(p.stderr, chatGPTRejectionLine(p.rejected))
		p.rejected, p.rejectionSaid = nil, true
	}
	if p.pauseErr != nil {
		fmt.Fprintf(p.stderr, "The ChatGPT plan's usage-limit pause could not be saved (%s), so other reviews on this account are not stopped before it would end.\n", chatGPTSignInProblem(p.pauseErr))
		p.pauseErr = nil
	}
	p.mu.Unlock()
	p.refuse(ctx)
}

func newPlanReview(inputs localModelReviewInputs, stderr io.Writer) *planReview {
	for _, connection := range inputs.policy.Connections() {
		if connection.RequestProfile() == runtimeconfig.ChatGPTPlanProfile {
			return &planReview{clientID: connection.ChatGPTAccount(), stderr: stderr}
		}
	}
	return nil
}

// refuse reports whether the account's usage-limit pause is in force, or
// cannot be read; the caller then returns the refusal result without sending
// a request. It says why once per invocation. A pause that has ended is
// removed when it is still the one on disk.
func (p *planReview) refuse(ctx context.Context) bool {
	if p == nil {
		return false
	}
	client, err := newChatGPTClient()
	var pause chatgpt.Pause
	found, inForce := false, false
	if err == nil {
		pause, found, inForce, err = client.PlanPause(ctx, p.clientID)
	}
	if err == nil && found && !inForce {
		// A pause that cannot be removed is read again next time.
		_ = client.ClearEndedPlanPause(ctx, p.clientID)
	}
	if err == nil && !inForce {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.said {
		p.said = true
		if err != nil {
			fmt.Fprintln(p.stderr, "The ChatGPT plan's usage-limit pause cannot be read ("+chatGPTSignInProblem(err)+"), so no plan request is sent.")
		} else {
			fmt.Fprintln(p.stderr, chatGPTPauseLine(pause))
			fmt.Fprintln(p.stderr, chatGPTManageUsage())
		}
	}
	return true
}
