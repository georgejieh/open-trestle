package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
)

func TestChatGPTPauseLineClaimsNoResetItWasNotTold(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	line := chatGPTPauseLine(chatgpt.Pause{PausedAt: now, Until: now.Add(chatgpt.PauseWithoutReset)})
	if !strings.Contains(line, "paused") || !strings.Contains(line, "next try is allowed") || strings.Contains(line, "resets") || strings.Contains(line, "OpenAI asked") {
		t.Fatalf("pause line: %s", line)
	}
	if line := chatGPTPauseLine(chatgpt.Pause{PausedAt: now, Until: now.Add(time.Hour), ResetKnown: true}); !strings.Contains(line, "OpenAI asked to wait until") {
		t.Fatalf("pause line with a reset time: %s", line)
	}
}

// Every rejection has a sentence, and an invocation says only its first one,
// once.
func TestChatGPTRejectionLineIsSaidOnce(t *testing.T) {
	for rejection := chatgpt.Rejection(1); rejection.String() != ""; rejection++ {
		if chatGPTRejections[rejection] == "" {
			t.Errorf("%s has no sentence", rejection)
		}
	}
	keyStoreForTest(t)
	commandsTestAccount(t, "someone@example.com", true, commandsTestPlanScopes, time.Now().Add(time.Hour))
	var stderr bytes.Buffer
	plan := &planReview{clientID: commandsTestClientID, stderr: &stderr}
	status := chatgpt.NewPlanError(chatgpt.FailureAdmission, 409, "req_line1", "", "", "")
	status.Rejection = chatgpt.RejectUnexpectedStatus
	other := chatgpt.NewPlanError(chatgpt.FailureNotAccepted, 200, "req_line2", "", "", "")
	other.Rejection = chatgpt.RejectNoOutputText
	plan.observe(status)
	plan.observe(other)
	plan.finish(context.Background())
	plan.observe(other)
	plan.finish(context.Background())
	want := "OpenAI answered, but Open Trestle did not accept the answer: it came with HTTP status 409, which the ChatGPT plan does not use (request req_line1). If it happens again, report this line.\n"
	if got := stderr.String(); got != want {
		t.Fatalf("stderr = %q", got)
	}
}

// A usage limit pauses the account in the chatgpt folder; unavailable plan
// usage does not, and a pause that cannot be saved is said.
func TestChatGPTUsageLimitPausesTheAccount(t *testing.T) {
	keyStoreForTest(t)
	commandsTestAccount(t, "someone@example.com", true, commandsTestPlanScopes, time.Now().Add(time.Hour))
	var stderr bytes.Buffer
	plan := &planReview{clientID: commandsTestClientID, stderr: &stderr}
	credentials, err := newReviewCredentials(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	credentials.plan = plan
	connection, err := credentials.ResolveChatGPTPlan(commandsTestClientID)
	if err != nil {
		t.Fatal(err)
	}
	client, err := newChatGPTClient()
	if err != nil {
		t.Fatal(err)
	}
	connection.OnFailure(chatgpt.NewPlanError(chatgpt.FailureResponse, 200, "", "subscription_sharing_usage_unavailable", "", ""))
	plan.finish(context.Background())
	if _, found, _, err := client.PlanPause(context.Background(), commandsTestClientID); err != nil || found {
		t.Fatalf("unavailable plan usage paused the account: %v %v", found, err)
	}
	if got := stderr.String(); !strings.Contains(got, chatGPTUsageUnavailableLine) || strings.Contains(got, chatGPTManageUsageLabel) {
		t.Fatalf("stderr = %q", got)
	}
	connection.OnFailure(chatgpt.NewPlanError(chatgpt.FailureAdmission, 429, "", "subscription_sharing_usage_limit_exceeded", "", ""))
	if _, found, inForce, err := client.PlanPause(context.Background(), commandsTestClientID); err != nil || !found || !inForce {
		t.Fatalf("a usage limit wrote no pause: %v %v %v", found, inForce, err)
	}
	if _, err := connection.Tokens.PlanToken(context.Background()); !errors.Is(err, chatgpt.ErrPlanPaused) {
		t.Fatalf("a paused account gave a token: %v", err)
	}
	plan.pauseFailed(chatgpt.ErrUnavailable)
	stderr.Reset()
	plan.finish(context.Background())
	if got := stderr.String(); !strings.Contains(got, "usage-limit pause could not be saved") || !strings.Contains(got, "Requests on the plan are paused") {
		t.Fatalf("stderr = %q", got)
	}
}
