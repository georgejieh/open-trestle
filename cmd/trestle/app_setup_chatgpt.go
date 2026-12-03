package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

// The web UI's setup signs in with ChatGPT through the sign-in of `trestle
// init`: chatgpt.Client.SignIn owns the callback listener on 127.0.0.1, the
// state, PKCE and the code exchange, and chatGPTAuthorizationOpener opens the
// browser at a one-time address on 127.0.0.1 that redirects once to OpenAI's
// sign-in page. The sign-in goes on while the page asks how it stands. The
// page learns that address, the account's tag and what went wrong, never a
// token, code, state or client ID.

// chatGPTAnswer is the answer that names the account of the setup by its
// client ID, which the wizard reads as --chatgpt-account. Only the session
// gives it; the page names accounts by their tag.
const chatGPTAnswer = "chatgpt-account"

// chatGPTSignInWait bounds a sign-in in the browser; its listeners are then
// closed. Tests shorten it.
var chatGPTSignInWait = 10 * time.Minute

// chatGPTSignin is a sign-in in the browser that the setup started.
type chatGPTSignin struct {
	ctx    context.Context
	cancel context.CancelFunc
	// address is the one-time address that leads to OpenAI's sign-in page,
	// or "" for a sign-in that ended before it listened.
	address  string
	canceled bool
	// done is closed once the sign-in has ended and closed its listeners;
	// account and err are its result.
	done    chan struct{}
	account chatgpt.Account
	err     error
}

// startChatGPTSignin signs in in the browser, again as clientID's account or
// as a new one when clientID is empty. It returns once the browser was sent
// to the sign-in page or the sign-in has ended.
func startChatGPTSignin(ctx context.Context, client *chatgpt.Client, clientID string) *chatGPTSignin {
	timed, cancelTimer := context.WithTimeout(ctx, chatGPTSignInWait)
	ctx, abort, cancelSignIn := chatGPTSignInContext(timed)
	cancel := func() {
		cancelSignIn()
		cancelTimer()
	}
	p := &chatGPTSignin{ctx: ctx, cancel: cancel, done: make(chan struct{})}
	opened := make(chan string, 1)
	open, stop := chatGPTAuthorizationOpener(func(address string) { opened <- address }, abort)
	go func() {
		defer close(p.done)
		defer cancel()
		defer stop()
		account, err := client.SignIn(ctx, clientID, open)
		p.account, p.err = account, chatGPTSignInEnd(ctx, err)
	}()
	select {
	case p.address = <-opened:
	case <-p.done:
	}
	return p
}

func (p *chatGPTSignin) ended() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// stop ends the sign-in and waits until its listeners are closed.
func (p *chatGPTSignin) stop() {
	p.canceled = p.canceled || !p.ended()
	p.cancel()
	<-p.done
}

// chatGPTEnd is how the last sign-in or sign-out ended, as the page shows it.
type chatGPTEnd struct {
	status, message string
}

// outcome is how the ended sign-in went, in the words of `trestle init`.
func (p *chatGPTSignin) outcome() chatGPTEnd {
	switch {
	case p.err == nil && p.account.PlanUsage:
		return chatGPTEnd{status: "signed-in"}
	case p.err == nil:
		return chatGPTEnd{"failed", chatGPTSignInProblem(chatgpt.ErrPlanUsageDisabled)}
	case errors.Is(p.err, errChatGPTAddressReused):
		return chatGPTEnd{"failed", chatGPTSignInProblem(p.err)}
	case p.canceled:
		return chatGPTEnd{"canceled", chatGPTSignInProblem(context.Canceled)}
	case errors.Is(p.ctx.Err(), context.DeadlineExceeded):
		return chatGPTEnd{"timed-out", chatGPTSignInProblem(fmt.Errorf("%w: no callback within %s", chatgpt.ErrAuthorizationFailed, chatGPTSignInWait))}
	}
	return chatGPTEnd{"failed", chatGPTSignInProblem(p.err)}
}

// onChatGPT reports whether the session sets up, or shows, a ChatGPT plan.
func (s *setupSession) onChatGPT() bool {
	switch s.phase {
	case "steps":
		return s.answers["provider"] == chatGPTPlanProvider
	case "choose":
		return s.existing.provider.key == chatGPTPlanProvider
	}
	return false
}

// chatGPTInUse is the client ID of the account the setup uses: the one the
// steps chose, or the saved setup's.
func (s *setupSession) chatGPTInUse() string {
	switch {
	case s.phase == "steps":
		return s.answers[chatGPTAnswer]
	case s.phase == "choose" && s.existing.provider.key == chatGPTPlanProvider:
		clientID, _ := chatGPTPlanAccount(s.ctx, s.directory)
		return clientID
	}
	return ""
}

// chatGPTAccounts are the accounts saved on this machine. It reads local
// files only.
func (s *setupSession) chatGPTAccounts() ([]chatgpt.Account, error) {
	client, err := newChatGPTClient()
	if err != nil {
		return nil, err
	}
	return client.Accounts(s.ctx)
}

func chatGPTReady(account chatgpt.Account) bool { return account.SignedIn && account.PlanUsage }

// chooseChatGPT takes, for a setup that starts on a ChatGPT plan, the account
// the wizard takes without a question: the saved setup's, or the only one
// signed in with plan usage.
func (s *setupSession) chooseChatGPT() {
	accounts, _ := s.chatGPTAccounts()
	ready := slices.DeleteFunc(accounts, func(account chatgpt.Account) bool { return !chatGPTReady(account) })
	if s.existing != nil && s.existing.provider.key == chatGPTPlanProvider {
		saved, _ := chatGPTPlanAccount(s.ctx, s.previous)
		if slices.ContainsFunc(ready, func(account chatgpt.Account) bool { return account.ClientID == saved }) {
			s.answers[chatGPTAnswer] = saved
			return
		}
	}
	if len(ready) == 1 {
		s.answers[chatGPTAnswer] = ready[0].ClientID
	}
}

// keepChatGPT runs in the provider step: it takes in a sign-in that ended,
// forgets an account that may no longer use the plan, and asks for a sign-in
// while there is none.
func (s *setupSession) keepChatGPT() {
	s.settleChatGPT()
	if clientID := s.answers[chatGPTAnswer]; clientID != "" {
		accounts, _ := s.chatGPTAccounts()
		if !slices.ContainsFunc(accounts, func(account chatgpt.Account) bool { return account.ClientID == clientID && chatGPTReady(account) }) {
			delete(s.answers, chatGPTAnswer)
		}
	}
	if s.answers[chatGPTAnswer] == "" {
		s.form.fail("chatgpt", "Sign in with ChatGPT to continue.")
	}
}

// useChatGPT makes clientID the account of the setup. Another account than
// before ends the models chosen for the earlier one.
func (s *setupSession) useChatGPT(clientID string) {
	if before := s.answers[chatGPTAnswer]; before != "" && before != clientID {
		for _, name := range []string{"generation-model", "verification-model", "context-tokens", "output-tokens"} {
			s.forget(name)
		}
	}
	s.answers[chatGPTAnswer] = clientID
}

// settleChatGPT takes in the sign-in once it has ended, and reports whether
// it did: in the steps, a signed-in account is the setup's. The sign-in
// itself ended the account's usage-limit pause.
func (s *setupSession) settleChatGPT() bool {
	p := s.chatGPTSignin
	if p == nil || !p.ended() {
		return false
	}
	s.chatGPTSignin = nil
	end := p.outcome()
	s.chatGPTEnd = &end
	if end.status == "signed-in" && s.phase == "steps" {
		s.useChatGPT(p.account.ClientID)
	}
	return true
}

// stopChatGPT ends a sign-in under way and waits until its listeners are
// closed, so that there is never more than one.
func (s *setupSession) stopChatGPT() {
	if s.chatGPTSignin != nil {
		s.chatGPTSignin.stop()
	}
}

// dropChatGPT ends a sign-in under way and forgets how the last one went.
func (s *setupSession) dropChatGPT() {
	s.stopChatGPT()
	s.chatGPTSignin, s.chatGPTEnd = nil, nil
}

func (s *setupSession) ChatGPT(action, tag string) error {
	if !s.onChatGPT() {
		return errors.New("this setup does not use a ChatGPT plan")
	}
	client, err := newChatGPTClient()
	if err != nil {
		return errors.New("the ChatGPT sign-in folder cannot be found (set HOME or XDG_CONFIG_HOME)")
	}
	settled := s.settleChatGPT()
	switch action {
	case "status":
		if !settled {
			return nil
		}
	case "start":
		clientID := ""
		switch {
		case s.phase == "choose":
			// The saved setup's account signs in again.
			if clientID = s.chatGPTInUse(); clientID == "" {
				return errors.New("the saved setup names no ChatGPT account")
			}
		case tag != "":
			account, err := s.chatGPTTagged(tag)
			if err != nil {
				return err
			}
			clientID = account.ClientID
		}
		s.stopChatGPT()
		s.settleChatGPT()
		s.chatGPTEnd = nil
		s.chatGPTSignin = startChatGPTSignin(s.ctx, client, clientID)
		s.settleChatGPT()
	case "cancel":
		s.stopChatGPT()
		s.settleChatGPT()
	case "use":
		account, err := s.chatGPTTagged(tag)
		if err != nil || s.phase != "steps" || !chatGPTReady(account) {
			return errors.New("that ChatGPT account is not signed in with plan usage")
		}
		s.stopChatGPT()
		s.settleChatGPT()
		s.chatGPTEnd = nil
		s.useChatGPT(account.ClientID)
	case "sign-out":
		clientID := s.chatGPTInUse()
		if clientID == "" {
			return errors.New("no ChatGPT account is signed in for this setup")
		}
		s.stopChatGPT()
		s.settleChatGPT()
		s.chatGPTEnd = s.signOutChatGPT(client, clientID)
	default:
		return errors.New("there is no such action")
	}
	if s.phase == "steps" {
		s.run(s.step)
	}
	return nil
}

// chatGPTTagged is the saved account whose tag is tag.
func (s *setupSession) chatGPTTagged(tag string) (chatgpt.Account, error) {
	accounts, err := s.chatGPTAccounts()
	if err != nil {
		return chatgpt.Account{}, errors.New("the ChatGPT sign-in cannot be read: " + chatGPTSignInProblem(err))
	}
	var found []chatgpt.Account
	for _, account := range accounts {
		if chatGPTAccountTag(account) == tag {
			found = append(found, account)
		}
	}
	if len(found) != 1 {
		return chatgpt.Account{}, errors.New("no ChatGPT account on this machine has that tag")
	}
	return found[0], nil
}

// signOutChatGPT signs out clientID's account with revocation, as `trestle
// keys sign-out chatgpt` does, and says how it went.
func (s *setupSession) signOutChatGPT(client *chatgpt.Client, clientID string) *chatGPTEnd {
	name := "account " + chatGPTAccountTag(chatgpt.Account{ClientID: clientID})
	ctx, cancel := s.saving()
	defer cancel()
	revoked, err := client.SignOut(ctx, clientID)
	if err != nil {
		return &chatGPTEnd{"failed", fmt.Sprintf("the sign-out did not finish (%s)", chatGPTSignInProblem(err))}
	}
	return &chatGPTEnd{"signed-out", chatGPTSignedOut(name, revoked)}
}

// chatGPTState is the ChatGPT sign-in as the page shows it.
func (s *setupSession) chatGPTState() *reviewapp.SetupChatGPT {
	state := &reviewapp.SetupChatGPT{Status: "signed-out", Usage: chatgpt.UsageURL}
	accounts, err := s.chatGPTAccounts()
	if err != nil {
		state.Message = "the ChatGPT sign-in cannot be read: " + chatGPTSignInProblem(err)
	}
	inUse := s.chatGPTInUse()
	for _, account := range accounts {
		tag := chatGPTAccountTag(account)
		switch {
		case account.ClientID == inUse:
			state.Account = tag
			if chatGPTReady(account) {
				state.Status = "signed-in"
			}
		case s.phase == "steps":
			state.Accounts = append(state.Accounts, reviewapp.SetupChatGPTAccount{Tag: tag, Ready: chatGPTReady(account)})
		}
	}
	if end := s.chatGPTEnd; end != nil {
		if state.Status != "signed-in" {
			state.Status = end.status
		}
		state.Message = end.message
	}
	if p := s.chatGPTSignin; p != nil {
		state.Status, state.Open = "pending", p.address
	}
	return state
}
