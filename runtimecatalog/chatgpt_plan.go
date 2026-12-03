package runtimecatalog

import (
	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
	"github.com/georgejieh/open-trestle/adapters/providers/openai"
)

// ChatGPTPlanConnection is what a ChatGPT plan adapter reads at request time:
// the sign-in's access token, and the observers of its failures and of the
// reasoning tokens its responses report. Tokens is required.
type ChatGPTPlanConnection struct {
	Tokens      openai.PlanTokenSource
	OnFailure   func(*chatgpt.PlanError)
	OnReasoning func(tokens uint64)
}

// ChatGPTPlanResolver is implemented by an OpenAICredentialResolver that can
// serve ChatGPT plan connections. clientID is the account the policy
// connection names. A resolver without it cannot build a policy that has a
// plan connection.
type ChatGPTPlanResolver interface {
	ResolveChatGPTPlan(clientID string) (ChatGPTPlanConnection, error)
}
