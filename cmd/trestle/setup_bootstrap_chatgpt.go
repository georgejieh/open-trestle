package main

import (
	"context"

	"github.com/georgejieh/open-trestle/runtimeconfig"
)

// chatGPTPlanUnusedFlags are the bootstrap flags a ChatGPT plan setup
// refuses: it sends no key, and plan usage has no per-token price.
var chatGPTPlanUnusedFlags = []string{"generation-credential-environment", "verification-credential-environment", "input-micro-usd-per-million-tokens", "output-micro-usd-per-million-tokens", "max-cost-micro-usd"}

// checkChatGPTPlanBootstrap adds a pending check when the account a ChatGPT
// plan policy names is not signed in with plan usage. It reads only the
// local sign-in records and sends no request.
func checkChatGPTPlanBootstrap(ctx context.Context, policy runtimeconfig.RuntimePolicy, pending func(key, message string)) {
	clientID := ""
	for _, connection := range policy.Connections() {
		if connection.RequestProfile() == runtimeconfig.ChatGPTPlanProfile {
			clientID = connection.ChatGPTAccount()
		}
	}
	const again = "to sign in again, " + chatGPTSignInAgainHint
	client, err := newChatGPTClient()
	if err != nil {
		pending("chatgpt_signed_in", "the ChatGPT sign-in records cannot be read ("+chatGPTSignInProblem(err)+"); run `trestle doctor` to see more")
		return
	}
	accounts, err := client.Accounts(ctx)
	if err != nil {
		pending("chatgpt_signed_in", "the ChatGPT sign-in records cannot be read ("+chatGPTSignInProblem(err)+"); run `trestle doctor` to see more")
		return
	}
	for _, account := range accounts {
		if account.ClientID != clientID {
			continue
		}
		switch {
		case !account.SignedIn:
			pending("chatgpt_signed_in", "the ChatGPT account of this setup is signed out; "+again)
		case !account.PlanUsage:
			pending("chatgpt_signed_in", "the ChatGPT sign-in of this setup did not allow ChatGPT plan usage; "+again+" and allow it")
		}
		return
	}
	pending("chatgpt_signed_in", "this setup's ChatGPT account is not saved on this machine; to sign in, run `trestle init` in this repository and choose Change a setting, then Provider and models")
}
