package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
	"github.com/georgejieh/open-trestle/modelcatalog"
)

// chatGPTModels runs step 2 for "Continue with ChatGPT": it uses a ChatGPT
// account already signed in on this machine, or signs in in the browser, and
// then offers the models of that account's plan.
func (w *initWizard) chatGPTModels() error {
	client, err := newChatGPTClient()
	if err != nil {
		return initStopf(initExitRefused, "the ChatGPT sign-in folder cannot be used: %s. Nothing was written.", chatGPTSignInProblem(err))
	}
	account, err := w.chatGPTAccount(client)
	if err != nil {
		return err
	}
	w.a.extra = []string{"--chatgpt-account", account.ClientID}
	w.say("  %s Signed in to ChatGPT as account %s.", w.ok, chatGPTAccountTag(account))
	w.say("  %s: reviews count against this account's ChatGPT plan, not an API key.", chatGPTUsingPlanLabel)
	w.say("  %s", chatGPTManageUsage())
	// A form runs the steps again after each answer, so the list is read once
	// for each account.
	list := "chatgpt:" + account.ClientID
	models, read := w.listed[list]
	if !read {
		listed, err := client.Models(w.ctx, account.ClientID)
		if err != nil {
			problem := chatGPTModelsProblem(err)
			return &initStop{code: initExitPending, message: fmt.Sprintf("the models of your ChatGPT plan could not be read (%s). Nothing was written. Run `trestle init` again later.", problem), reason: fmt.Sprintf("the models of your ChatGPT plan could not be read (%s). Check again later.", problem)}
		}
		models = make([]modelcatalog.Model, 0, len(listed))
		for _, model := range listed {
			metadata, _ := json.Marshal(map[string]string{"display_name": model.DisplayName})
			models = append(models, modelcatalog.Model{Selector: model.Slug, Metadata: metadata})
		}
		if w.listed == nil {
			w.listed = map[string][]modelcatalog.Model{}
		}
		w.listed[list] = models
	}
	if len(models) < 2 {
		return initStopf(initExitPending, "your ChatGPT plan lists %d model%s, and a review needs two different ones. Nothing was written.", len(models), initPlural(len(models)))
	}
	w.say("  %s Your ChatGPT plan lists %d models.", w.ok, len(models))
	return w.pickPair(models, models)
}

// chatGPTAccount returns the signed-in account the setup uses: the one
// --chatgpt-account names, or one the person picks or signs in to. Without a
// person (--no-input) it never opens a browser, so the account must already
// be signed in with plan usage.
func (w *initWizard) chatGPTAccount(client *chatgpt.Client) (chatgpt.Account, error) {
	accounts, err := client.Accounts(w.ctx)
	if err != nil {
		return chatgpt.Account{}, initStopf(initExitRefused, "the ChatGPT sign-in records cannot be read: %s. Nothing was written.", chatGPTSignInProblem(err))
	}
	ready := []chatgpt.Account{}
	for _, account := range accounts {
		if account.SignedIn && account.PlanUsage {
			ready = append(ready, account)
		}
	}
	if raw, given := w.flags["chatgpt-account"]; given {
		account, found := chatGPTAccountNamed(accounts, raw)
		switch {
		case !found:
			return chatgpt.Account{}, initStopf(initExitUsage, "--chatgpt-account: no ChatGPT sign-in on this machine has that account tag; `trestle keys` shows the tags.")
		case account.SignedIn && account.PlanUsage:
			return account, nil
		case w.prompt == nil:
			return chatgpt.Account{}, initStopf(initExitPending, "--chatgpt-account: that ChatGPT account is not signed in with plan usage. Run `trestle init` in a terminal and choose %s to sign in again. Nothing was written.", chatGPTContinueLabel)
		}
		return w.chatGPTSignIn(client, account.ClientID)
	}
	if w.prompt == nil {
		switch len(ready) {
		case 1:
			return ready[0], nil
		case 0:
			return chatgpt.Account{}, initStopf(initExitPending, "--no-input needs a ChatGPT account that is already signed in, and it never opens a browser. Run `trestle init` in a terminal once and choose %s. Nothing was written.", chatGPTContinueLabel)
		}
		return chatgpt.Account{}, initStopf(initExitUsage, "several ChatGPT accounts are signed in on this machine; pass --chatgpt-account with one of the account tags `trestle keys` shows. Nothing was written.")
	}
	labels := []string{}
	choices := []chatgpt.Account{}
	for _, account := range accounts {
		label := "Sign in again as " + chatGPTAccountName(account)
		if account.SignedIn && account.PlanUsage {
			label = "Use " + chatGPTAccountName(account)
		}
		labels, choices = append(labels, label), append(choices, account)
	}
	if len(accounts) == 0 {
		w.say("  Open Trestle opens your browser to sign in with ChatGPT. Reviews then use your ChatGPT plan, and no API key is needed.")
		return w.chatGPTSignIn(client, "")
	}
	labels = append(labels, "Sign in with another ChatGPT account")
	index, err := w.prompt.choose("Which ChatGPT account should reviews use?", labels, 0)
	if err != nil {
		return chatgpt.Account{}, err
	}
	if index == len(choices) {
		return w.chatGPTSignIn(client, "")
	}
	if chosen := choices[index]; chosen.SignedIn && chosen.PlanUsage {
		return chosen, nil
	}
	return w.chatGPTSignIn(client, choices[index].ClientID)
}

// chatGPTSignIn signs in in the browser, a new account when clientID is
// empty. The sign-in ends the account's usage-limit pause.
func (w *initWizard) chatGPTSignIn(client *chatgpt.Client, clientID string) (chatgpt.Account, error) {
	account, err := w.chatGPTBrowserSignIn(client, clientID)
	if err != nil {
		return chatgpt.Account{}, initStopf(initExitPending, "the ChatGPT sign-in did not finish: %s. Nothing was written. Run `trestle init` again to retry.", chatGPTSignInProblem(err))
	}
	if !account.PlanUsage {
		return chatgpt.Account{}, initStopf(initExitPending, "%s. Nothing was written. Run `trestle init` again and allow ChatGPT plan usage in the browser.", chatGPTSignInProblem(chatgpt.ErrPlanUsageDisabled))
	}
	return account, nil
}

// chatGPTBrowserSignIn runs the browser sign-in of chatGPTSignIn and returns
// its error unworded.
func (w *initWizard) chatGPTBrowserSignIn(client *chatgpt.Client, clientID string) (chatgpt.Account, error) {
	w.say("  Opening your browser to sign in with ChatGPT. Allow Open Trestle to use your ChatGPT plan, then come back here.")
	ctx, abort, cancel := chatGPTSignInContext(w.ctx)
	defer cancel()
	open, stop := chatGPTAuthorizationOpener(func(address string) {
		w.say("  If the browser does not open, open this address on this machine:")
		w.sayVerbatim("    " + address)
	}, abort)
	defer stop()
	account, err := client.SignIn(ctx, clientID, open)
	return account, chatGPTSignInEnd(ctx, err)
}

// chatGPTSetupSignedOut reports whether setup runs on the ChatGPT plan with an
// account that is saved on this machine but signed out, or signed in without
// plan usage. Only such an account can be signed in again without a new
// setup.
func chatGPTSetupSignedOut(ctx context.Context, setup initSetup) bool {
	if setup.chatGPTAccount == "" {
		return false
	}
	client, err := newChatGPTClient()
	if err != nil {
		return false
	}
	accounts, err := client.Accounts(ctx)
	if err != nil {
		return false
	}
	index := slices.IndexFunc(accounts, func(account chatgpt.Account) bool { return account.ClientID == setup.chatGPTAccount })
	return index >= 0 && !(accounts[index].SignedIn && accounts[index].PlanUsage)
}

// chatGPTSignInOffered reports whether the menu of an existing setup offers
// to sign in again its ChatGPT account, and says why when it does.
func (w *initWizard) chatGPTSignInOffered(setup initSetup) bool {
	if !chatGPTSetupSignedOut(w.ctx, setup) {
		return false
	}
	w.say("  %s The ChatGPT account of this setup (account %s) is signed out, or its sign-in does not allow plan usage.", w.wait, chatGPTAccountTag(chatgpt.Account{ClientID: setup.chatGPTAccount}))
	return true
}

// chatGPTSignInAgain signs in again the ChatGPT account of an existing setup.
// It writes no setup and changes no saved setting. The setup stays bound to
// its account, so a sign-in as another account is refused and changes
// nothing.
func (w *initWizard) chatGPTSignInAgain(setup initSetup) error {
	client, err := newChatGPTClient()
	if err != nil {
		return initStopf(initExitRefused, "the ChatGPT sign-in folder cannot be used: %s. Nothing was changed.", chatGPTSignInProblem(err))
	}
	tag := chatGPTAccountTag(chatgpt.Account{ClientID: setup.chatGPTAccount})
	account, err := w.chatGPTBrowserSignIn(client, setup.chatGPTAccount)
	switch {
	case errors.Is(err, chatgpt.ErrAccountMismatch):
		return initStopf(initExitPending, "the browser signed in to a different ChatGPT account than this setup's account %s. Nothing was changed: the setup stays with its own account. To review with another account, run `trestle init` and choose Change a setting, then Provider and models.", tag)
	case err != nil:
		return initStopf(initExitPending, "the ChatGPT sign-in did not finish: %s. Nothing was changed. Run `trestle init` again to retry.", chatGPTSignInProblem(err))
	case !account.PlanUsage:
		return initStopf(initExitPending, "the sign-in did not allow ChatGPT plan usage. Run `trestle init` again, choose %s and allow it in the browser.", chatGPTSignInAgainLabel)
	}
	w.say("  %s Signed in to ChatGPT again as account %s.", w.ok, tag)
	return nil
}

// chatGPTPendingHint is the setup check's advice when the ChatGPT account of
// setup is not signed in.
func chatGPTPendingHint(ctx context.Context, setup initSetup) string {
	if chatGPTSetupSignedOut(ctx, setup) {
		return "Run `trestle init` again in this repository and choose " + chatGPTSignInAgainLabel + "."
	}
	return "This setup's ChatGPT account is not saved on this machine. Run `trestle init` again in this repository and choose Change a setting, then Provider and models, to sign in."
}

// chatGPTModelsProblem words a failed model list: OpenAI's refusal by its
// status and code, or the sign-in problem.
func chatGPTModelsProblem(err error) string {
	var refusal *chatgpt.PlanError
	if errors.As(err, &refusal) {
		return fmt.Sprintf("OpenAI answered HTTP %d %s", refusal.Status, refusal.Code)
	}
	return chatGPTSignInProblem(err)
}
