//go:build unix

package main

import (
	"errors"
	"io"
	"net"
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
	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

// The ChatGPT sign-in of the web UI's setup through the served UI. Every
// token, code and account is synthetic: OpenAI is fakeChatGPTAccounts, and
// the browser is the test.

// chatGPTOpenAddress is the one-time address the page may show.
var chatGPTOpenAddress = regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]{1,5}/sign-in/[0-9a-f]{32}$`)

// chatGPTSetupFake is OpenAI and the browser of a setup page: refuse, while
// set, answers the requests it takes instead of fakeChatGPTAccounts (nil, nil
// passes one on), and the revocations are recorded.
type chatGPTSetupFake struct {
	accounts *fakeChatGPTAccounts
	opened   chan string
	mu       sync.Mutex
	refuse   func(*http.Request) (*http.Response, error)
	revoked  []url.Values
}

func (f *chatGPTSetupFake) RoundTrip(request *http.Request) (*http.Response, error) {
	f.mu.Lock()
	refuse := f.refuse
	f.mu.Unlock()
	if refuse != nil {
		if response, err := refuse(request); response != nil || err != nil {
			return response, err
		}
	}
	if request.Method == http.MethodPost && request.URL.String() == chatGPTFixtureIssuer+"/api/accounts/oauth/revoke" {
		body, _ := io.ReadAll(request.Body)
		form, _ := url.ParseQuery(string(body))
		f.mu.Lock()
		f.revoked = append(f.revoked, form)
		f.mu.Unlock()
	}
	return f.accounts.RoundTrip(request)
}

func (f *chatGPTSetupFake) refusing(refuse func(*http.Request) (*http.Response, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refuse = refuse
}

// chatGPTSetupPage serves the setup for a fixture checkout with OpenAI and
// the browser faked. The browser records where it was sent and goes nowhere.
func chatGPTSetupPage(t *testing.T, clock setupClock) (*setupPage, *chatGPTSetupFake) {
	t.Helper()
	page := setupPageFor(t, remoteBootstrapCheckout(t), clock)
	if err := os.Chmod(os.Getenv("XDG_CONFIG_HOME"), 0o700); err != nil {
		t.Fatal(err)
	}
	fake := &chatGPTSetupFake{accounts: &fakeChatGPTAccounts{t: t, codes: map[string]url.Values{}}, opened: make(chan string, 8)}
	previousBrowser := uiOpenBrowser
	chatGPTTransport = fake
	uiOpenBrowser = func(address string) error {
		fake.opened <- address
		return nil
	}
	t.Cleanup(func() { chatGPTTransport, uiOpenBrowser = nil, previousBrowser })
	return page, fake
}

// startChatGPT presses Continue with ChatGPT and returns the address the
// browser was sent to, which the page shows too.
func startChatGPT(t *testing.T, page *setupPage, fake *chatGPTSetupFake, tag string) string {
	t.Helper()
	state := page.do("chatgpt/start", map[string]any{"value": tag}).ChatGPT
	var address string
	select {
	case address = <-fake.opened:
	case <-time.After(10 * time.Second):
		t.Fatal("the browser was not opened")
	}
	if state == nil || state.Status != "pending" || state.Open != address || !chatGPTOpenAddress.MatchString(address) {
		t.Fatalf("start: %+v, the browser was sent to %q", state, address)
	}
	return address
}

// settledChatGPT asks how the sign-in stands until it has ended.
func settledChatGPT(t *testing.T, page *setupPage) reviewapp.SetupChatGPT {
	t.Helper()
	for range 500 {
		if state := page.do("chatgpt/status", nil).ChatGPT; state != nil && state.Status != "pending" {
			return *state
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the sign-in did not end")
	return reviewapp.SetupChatGPT{}
}

// signInOnPage signs in through the page, consenting in the fake browser.
func signInOnPage(t *testing.T, page *setupPage, fake *chatGPTSetupFake) reviewapp.SetupChatGPT {
	t.Helper()
	if err := fake.accounts.browser(startChatGPT(t, page, fake, "")); err != nil {
		t.Fatal(err)
	}
	return settledChatGPT(t, page)
}

// chatGPTCallbackOf opens the one-time address once, as a browser does, and
// returns the callback address of the sign-in it leads to.
func chatGPTCallbackOf(t *testing.T, address string) string {
	t.Helper()
	return chatGPTAuthorizationOf(t, address).Get("redirect_uri")
}

// chatGPTAuthorizationOf opens the one-time address once, as a browser does,
// and returns the query of the authorization request it leads to.
func chatGPTAuthorizationOf(t *testing.T, address string) url.Values {
	t.Helper()
	noRedirect := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := noRedirect.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	authorization, err := url.Parse(response.Header.Get("Location"))
	if err != nil || response.StatusCode != http.StatusFound || authorization.Host != chatGPTAuthorizeHost {
		t.Fatalf("the address did not lead to OpenAI's sign-in page (HTTP %d)", response.StatusCode)
	}
	return authorization.Query()
}

// requireClosed fails unless nothing listens at the address's host and port.
func requireClosed(t *testing.T, address string) {
	t.Helper()
	parsed, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	if conn, err := net.DialTimeout("tcp4", parsed.Host, time.Second); err == nil {
		_ = conn.Close()
		t.Fatalf("%s still listens", parsed.Host)
	}
}

// requireNothingOfTheSignIn fails when an answer of the server holds a token,
// a code, the client ID, the email or the authorization URL.
func requireNothingOfTheSignIn(t *testing.T, page *setupPage, fake *chatGPTSetupFake) {
	t.Helper()
	heard := page.heard.String()
	requireNoChatGPTSecret(t, fake.accounts, heard)
	for _, text := range []string{chatGPTFixtureClientID, "someone@example.com", chatGPTAuthorizeHost, "code_challenge", "state="} {
		if strings.Contains(heard, text) {
			t.Fatalf("an answer of the server holds %q", text)
		}
	}
}

// The page offers the ChatGPT plan last, as the wizard's menu does, signs in
// through the browser and saves the folder the wizard saves.
func TestWebSetupOnAChatGPTPlanSavesWhatTheWizardSaves(t *testing.T) {
	t.Setenv("USER", "fixture-user")
	clock := setupClockAt{time.Now().UTC().Truncate(time.Second)}
	page, fake := chatGPTSetupPage(t, clock)
	page.begin()
	keys := []string{}
	for _, card := range page.state.Providers {
		keys = append(keys, card.Key)
	}
	if !slices.Equal(keys, []string{"openrouter", "ollama-cloud", "opencode-go", "local", chatGPTPlanProvider}) {
		t.Fatalf("cards %v", keys)
	}
	page.setupCommits(chatGPTPlanProvider)
	chat := page.state.ChatGPT
	if chat == nil || chat.Status != "signed-out" || chat.Account != "" || chat.Usage != chatgpt.UsageURL || !page.question("chatgpt").Missing || page.state.Key != nil {
		t.Fatalf("before a sign-in: %+v %+v", chat, page.state.Questions)
	}
	page.answer(2, nil)
	if page.state.Step != 1 {
		t.Fatalf("went on without a sign-in: step %d", page.state.Step)
	}
	signed := signInOnPage(t, page, fake)
	tag := chatGPTAccountTag(chatgpt.Account{ClientID: chatGPTFixtureClientID})
	if signed.Status != "signed-in" || signed.Account != tag || signed.Message != "" || page.question("chatgpt").Name != "" {
		t.Fatalf("signed in: %+v", signed)
	}

	wizard := terminalFolder(t, page, []string{"--no-input", "--base", "refs/heads/base", "--head", "refs/heads/review", "--provider", chatGPTPlanProvider, "--chatgpt-account", chatGPTFixtureClientID, "--generation-model", chatGPTFixtureFinder, "--verification-model", chatGPTFixtureChecker, "--context-tokens", "128000", "--output-tokens", "8192", "--declare-remote-route", "--declare-chatgpt-plan"}, clock)

	page.answer(2, nil)
	page.at(2)
	if len(page.state.Finder) != 2 || page.state.Finder[0].ID != chatGPTFixtureFinder || !slices.Contains(page.state.Finder[0].Notes, "Fixture finder") || page.state.Rule != initCheckerRule {
		t.Fatalf("models %+v", page.state.Finder)
	}
	page.answer(5, map[string]string{"generation-model": chatGPTFixtureFinder, "verification-model": chatGPTFixtureFinder})
	if got := page.question("verification-model"); !strings.Contains(got.Problem, "same model as the finder") {
		t.Fatalf("the same model twice: %+v", got)
	}
	// Another checker ends the answers sent with it, as for every provider, so
	// the limits the plan's list does not state follow in a second answer.
	page.answer(5, map[string]string{"verification-model": chatGPTFixtureChecker})
	if got := page.question("context-tokens"); page.state.Step != 2 || !got.Missing {
		t.Fatalf("limits after the checker: step %d %+v", page.state.Step, got)
	}
	page.answer(5, map[string]string{"context-tokens": "128000", "output-tokens": "8192"})
	page.at(5)
	titles := []string{}
	for _, declaration := range page.state.Declarations {
		titles = append(titles, declaration.Title)
	}
	if !slices.Equal(titles, []string{"the two models", "sending your source to OpenAI under your ChatGPT plan"}) || page.row(page.state.Summary, "Usage").Value != chatGPTUsingPlanLabel+" · "+chatGPTManageUsage() || page.state.Spending.Unset != chatGPTNoSpendingLimit+"." {
		t.Fatalf("step 5: %v %+v %+v", titles, page.state.Summary, page.state.Spending)
	}
	if saved := page.do("save", nil).Saved; saved == nil || !saved.Ready || page.row(saved.Checks, "Your ChatGPT account").State != string(healthOK) {
		t.Fatalf("saved %+v problem %+v", saved, page.state.Problem)
	}
	dir := defaultSetupDirectory(page.checkout)
	compareFolders(t, folderFiles(t, page.home, dir), wizard, []string{"checks.json"})
	if policy := stringMustRead(t, filepath.Join(dir, "policy.json")); !strings.Contains(policy, `"chatgpt_account":"`+chatGPTFixtureClientID+`"`) || strings.Contains(policy, "credential_environment") {
		t.Fatalf("the plan policy lost its account or gained a key: %s", policy)
	}
	requireNothingOfTheSignIn(t, page, fake)
}

// A second sign-in replaces the first, Cancel stops one, and one that waits
// too long ends; each closes its listeners.
func TestWebSetupChatGPTSignInEnds(t *testing.T) {
	page, fake := chatGPTSetupPage(t, systemSetupClock{})
	page.begin()
	page.setupCommits(chatGPTPlanProvider)

	first := startChatGPT(t, page, fake, "")
	callback := chatGPTCallbackOf(t, first)
	second := startChatGPT(t, page, fake, "")
	requireClosed(t, first)
	requireClosed(t, callback)
	callback = chatGPTCallbackOf(t, second)
	canceled := page.do("chatgpt/cancel", nil).ChatGPT
	if canceled == nil || canceled.Status != "canceled" || canceled.Message != "the sign-in was stopped" || canceled.Open != "" {
		t.Fatalf("cancel: %+v", canceled)
	}
	requireClosed(t, second)
	requireClosed(t, callback)

	previous := chatGPTSignInWait
	chatGPTSignInWait = 2 * time.Second
	t.Cleanup(func() { chatGPTSignInWait = previous })
	waiting := startChatGPT(t, page, fake, "")
	callback = chatGPTCallbackOf(t, waiting)
	if ended := settledChatGPT(t, page); ended.Status != "timed-out" || ended.Message != "ChatGPT sign-in failed: no callback within 2s" {
		t.Fatalf("timeout: %+v", ended)
	}
	requireClosed(t, waiting)
	requireClosed(t, callback)
	if page.state.Step != 1 || !page.question("chatgpt").Missing {
		t.Fatalf("went on without a sign-in: step %d", page.state.Step)
	}

	// The end of the setup stops a sign-in under way.
	open := startChatGPT(t, page, fake, "")
	callback = chatGPTCallbackOf(t, open)
	page.cancel()
	waitClosed(t, callback)

	// So does the end of trestle ui.
	page.begin()
	page.setupCommits(chatGPTPlanProvider)
	callback = chatGPTCallbackOf(t, startChatGPT(t, page, fake, ""))
	page.stopServer()
	<-page.serverStopped
	waitClosed(t, callback)
	requireNothingOfTheSignIn(t, page, fake)
}

// waitClosed waits until nothing listens at the address's host and port.
func waitClosed(t *testing.T, address string) {
	t.Helper()
	parsed, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	for range 250 {
		conn, err := net.DialTimeout("tcp4", parsed.Host, time.Second)
		if err != nil {
			return
		}
		_ = conn.Close()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s still listens", parsed.Host)
}

// A second request for the one-time address ends the sign-in with the
// message the terminal shows, since another program may have read it.
func TestWebSetupEndsASignInWhoseAddressWasOpenedTwice(t *testing.T) {
	page, fake := chatGPTSetupPage(t, systemSetupClock{})
	page.begin()
	page.setupCommits(chatGPTPlanProvider)
	address := startChatGPT(t, page, fake, "")
	callback := chatGPTCallbackOf(t, address)
	again, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	_ = again.Body.Close()
	ended := settledChatGPT(t, page)
	if again.StatusCode != http.StatusGone || ended.Status != "failed" || ended.Message != "the sign-in address was opened twice; start again" {
		t.Fatalf("second request: HTTP %d, %+v", again.StatusCode, ended)
	}
	requireClosed(t, callback)
	requireNothingOfTheSignIn(t, page, fake)
}

// What goes wrong is said in the words of `trestle init`.
func TestWebSetupSaysWhyChatGPTFailed(t *testing.T) {
	page, fake := chatGPTSetupPage(t, systemSetupClock{})
	page.begin()
	page.setupCommits(chatGPTPlanProvider)

	// OpenAI does not answer.
	fake.refusing(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	if ended := page.do("chatgpt/start", map[string]any{"value": ""}).ChatGPT; ended == nil || ended.Status != "failed" || ended.Message != "OpenAI's sign-in service did not answer; try again later" {
		t.Fatalf("offline: %+v", ended)
	}
	fake.refusing(nil)

	// A callback with another state is refused and leaves the sign-in open;
	// the callback with its state then signs in.
	authorization := chatGPTAuthorizationOf(t, startChatGPT(t, page, fake, ""))
	callback := authorization.Get("redirect_uri")
	answer, err := http.Get(callback + "?" + url.Values{"code": {"code-other"}, "state": {"not-the-state"}, "client_id": {chatGPTFixtureClientID}}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	_ = answer.Body.Close()
	if pending := page.do("chatgpt/status", nil).ChatGPT; answer.StatusCode != http.StatusBadRequest || pending == nil || pending.Status != "pending" {
		t.Fatalf("another state: HTTP %d, %+v", answer.StatusCode, pending)
	}
	code := "code-again-" + chatGPTFixtureCanary
	fake.accounts.mu.Lock()
	fake.accounts.codes[code] = authorization
	fake.accounts.secrets = append(fake.accounts.secrets, code)
	fake.accounts.mu.Unlock()
	answer, err = http.Get(callback + "?" + url.Values{"code": {code}, "state": {authorization.Get("state")}, "client_id": {chatGPTFixtureClientID}}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	_ = answer.Body.Close()
	if signed := settledChatGPT(t, page); signed.Status != "signed-in" {
		t.Fatalf("the callback with the state after another: %+v", signed)
	}

	// The model list: an account the plan does not admit, the usage limit and
	// no answer.
	for _, test := range []struct {
		status int
		body   string
		want   string
	}{
		{http.StatusForbidden, `{"error":{"code":"subscription_sharing_user_not_eligible"}}`, "the models of your ChatGPT plan could not be read (OpenAI answered HTTP 403 subscription_sharing_user_not_eligible). Check again later."},
		{http.StatusTooManyRequests, `{"error":{"code":"subscription_sharing_usage_limit_exceeded"}}`, "the models of your ChatGPT plan could not be read (OpenAI answered HTTP 429 subscription_sharing_usage_limit_exceeded). Check again later."},
		{0, "", "the models of your ChatGPT plan could not be read (OpenAI's sign-in service did not answer; try again later). Check again later."},
	} {
		fake.refusing(func(request *http.Request) (*http.Response, error) {
			if request.URL.String() != "https://api.openai.com/v1/models" {
				return nil, nil
			}
			if test.status == 0 {
				return nil, errors.New("offline")
			}
			return chatGPTFixtureResponse(request, test.status, nil, test.body), nil
		})
		page.do("reload", nil)
		page.answer(2, nil)
		if problem := page.state.Problem; problem == nil || problem.Text != test.want || !problem.Again {
			t.Fatalf("HTTP %d: %+v", test.status, problem)
		}
	}
	fake.refusing(nil)
	page.do("reload", nil)
	page.at(2)
	requireNothingOfTheSignIn(t, page, fake)
}

// Sign out revokes the sign-in and names the account by its tag; another
// account is used only while it may use the plan.
func TestWebSetupSignsOutOfChatGPT(t *testing.T) {
	page, fake := chatGPTSetupPage(t, systemSetupClock{})
	page.begin()
	page.setupCommits(chatGPTPlanProvider)
	signInOnPage(t, page, fake)
	tag := chatGPTAccountTag(chatgpt.Account{ClientID: chatGPTFixtureClientID})
	out := page.do("chatgpt/sign-out", nil).ChatGPT
	if out == nil || out.Status != "signed-out" || out.Account != "" || out.Message != chatGPTSignedOut("account "+tag, true) || !slices.Equal(out.Accounts, []reviewapp.SetupChatGPTAccount{{Tag: tag}}) || !page.question("chatgpt").Missing {
		t.Fatalf("sign-out: %+v", out)
	}
	fake.mu.Lock()
	revoked := slices.Clone(fake.revoked)
	fake.mu.Unlock()
	if len(revoked) != 1 || revoked[0].Get("token_type_hint") != "refresh_token" || revoked[0].Get("client_id") != chatGPTFixtureClientID {
		t.Fatalf("revocations %d", len(revoked))
	}
	page.send(http.MethodPost, "/api/setup/chatgpt/use", page.form(map[string]any{"value": tag}), http.StatusBadRequest)
	page.send(http.MethodPost, "/api/setup/chatgpt/sign-out", page.form(nil), http.StatusBadRequest)
	if signed := signInOnPage(t, page, fake); signed.Status != "signed-in" || signed.Account != tag || len(signed.Accounts) != 0 {
		t.Fatalf("signed in again: %+v", signed)
	}
	// Another provider forgets the account; the only one signed in is taken
	// again without a question, as the wizard takes it.
	page.answer(1, map[string]string{"provider": "openrouter"})
	if page.state.ChatGPT != nil {
		t.Fatalf("openrouter shows %+v", page.state.ChatGPT)
	}
	page.answer(1, map[string]string{"provider": chatGPTPlanProvider})
	if chat := page.state.ChatGPT; chat == nil || chat.Status != "signed-in" || chat.Account != tag {
		t.Fatalf("back on the plan: %+v", chat)
	}
	page.send(http.MethodPost, "/api/setup/chatgpt/use", page.form(map[string]any{"value": "ffffffff"}), http.StatusBadRequest)
	requireNothingOfTheSignIn(t, page, fake)
}
