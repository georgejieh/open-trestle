package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
	"github.com/georgejieh/open-trestle/internal/fileauthority"
	"github.com/georgejieh/open-trestle/spending"
)

// Every token below is synthetic.
const (
	commandsTestClientID = "app_commandstest1"
	commandsTestCanary   = "CANARYc0mm4nd5"
)

// commandsTestAccount writes one ChatGPT credential record into the test's
// chatgpt folder, as the sign-in core saves it, so that no test signs in.
func commandsTestAccount(t *testing.T, email string, signedIn bool, scopes []string, expires time.Time) {
	t.Helper()
	dir, err := chatGPTDirectory()
	if err != nil {
		t.Fatal(err)
	}
	if err := fileauthority.MkdirAllPrivate(dir); err != nil {
		t.Fatal(err)
	}
	record := map[string]any{"issuer": "https://auth.openai.com", "subject": "user-commands", "client_id": commandsTestClientID, "email": email, "saved_at": time.Now().UTC()}
	if signedIn {
		record["id_token"] = "id-" + commandsTestCanary
		record["access_token"] = "access-" + commandsTestCanary
		record["refresh_token"] = "refresh-" + commandsTestCanary
		record["expires_at"] = expires.UTC()
		record["scopes"] = scopes
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(commandsTestClientID))
	path := filepath.Join(dir, "account-"+hex.EncodeToString(sum[:16])+".json")
	_ = os.Remove(path)
	if err := fileauthority.WriteNewProtectedFile(context.Background(), path, encoded, 1<<16); err != nil {
		t.Fatal(err)
	}
}

var commandsTestPlanScopes = []string{"openid", "email", "offline_access", "chatgpt.tokens.use.direct"}

// commandsFakeOpenAI answers discovery and revocation for the sign-out, and
// refuses every other request.
type commandsFakeOpenAI struct {
	t            *testing.T
	revokeStatus int
	mu           sync.Mutex
	revoked      []url.Values
	other        int
}

func (f *commandsFakeOpenAI) RoundTrip(request *http.Request) (*http.Response, error) {
	answer := func(status int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	}
	switch {
	case request.Method == http.MethodGet && request.URL.String() == "https://auth.openai.com/.well-known/openid-configuration":
		return answer(http.StatusOK, `{"issuer":"https://auth.openai.com","authorization_endpoint":"https://auth.openai.com/api/accounts/authorize","token_endpoint":"https://auth.openai.com/oauth/token","revocation_endpoint":"https://auth.openai.com/oauth/revoke","jwks_uri":"https://auth.openai.com/.well-known/jwks.json","id_token_signing_alg_values_supported":["RS256"]}`)
	case request.Method == http.MethodPost && request.URL.String() == "https://auth.openai.com/oauth/revoke":
		body, _ := io.ReadAll(request.Body)
		form, _ := url.ParseQuery(string(body))
		f.mu.Lock()
		f.revoked = append(f.revoked, form)
		f.mu.Unlock()
		return answer(f.revokeStatus, `{}`)
	}
	f.mu.Lock()
	f.other++
	f.mu.Unlock()
	return answer(http.StatusNotFound, `{}`)
}

func useCommandsFakeOpenAI(t *testing.T, revokeStatus int) *commandsFakeOpenAI {
	t.Helper()
	fake := &commandsFakeOpenAI{t: t, revokeStatus: revokeStatus}
	previous := chatGPTTransport
	chatGPTTransport = fake
	t.Cleanup(func() { chatGPTTransport = previous })
	return fake
}

func requireNoCommandsToken(t *testing.T, text string) {
	t.Helper()
	if strings.Contains(text, commandsTestCanary) {
		t.Fatalf("output holds a token: %q", text)
	}
}

func TestKeysListsTheChatGPTAccountWithoutATokenAndSignsItOut(t *testing.T) {
	keyStoreForTest(t)
	code, out, errText := runKeysCommand(t, "")
	if code != 0 || strings.Contains(out, "ChatGPT") {
		t.Fatalf("a list without a sign-in named ChatGPT (exit %d):\n%s%s", code, out, errText)
	}
	commandsTestAccount(t, "someone@example.com", true, commandsTestPlanScopes, time.Now().Add(time.Hour))
	code, out, errText = runKeysCommand(t, "")
	requireNoCommandsToken(t, out+errText)
	tag := chatGPTAccountTag(chatgpt.Account{ClientID: commandsTestClientID})
	if code != 0 || !strings.Contains(out, "ChatGPT account "+tag+"  signed in · ChatGPT plan usage allowed") || strings.Contains(out, commandsTestClientID) || strings.Contains(out, "someone@example.com") {
		t.Fatalf("list exit=%d:\n%s%s", code, out, errText)
	}
	fake := useCommandsFakeOpenAI(t, http.StatusOK)
	code, out, errText = runKeysCommand(t, "", "sign-out", "chatgpt")
	requireNoCommandsToken(t, out+errText)
	if code != 0 || !strings.Contains(out, "OpenAI confirmed that the sign-in is revoked") {
		t.Fatalf("sign-out exit=%d:\n%s%s", code, out, errText)
	}
	if len(fake.revoked) != 1 || fake.revoked[0].Get("token") != "refresh-"+commandsTestCanary || fake.revoked[0].Get("token_type_hint") != "refresh_token" || fake.other != 0 {
		t.Fatalf("revocation requests: %d, other requests: %d", len(fake.revoked), fake.other)
	}
	if strings.Contains(out, "someone@example.com") || !strings.Contains(out, "Signed out of ChatGPT as account "+tag) {
		t.Fatalf("sign-out names the account by its email or not at all:\n%s", out)
	}
	code, out, _ = runKeysCommand(t, "")
	if code != 0 || !strings.Contains(out, "ChatGPT account "+tag+"  signed out") || strings.Contains(out, "keys sign-out chatgpt") || !strings.Contains(out, "Sign in again: trestle init") {
		t.Fatalf("list after sign-out:\n%s", out)
	}
	code, out, _ = runKeysCommand(t, "", "sign-out", "chatgpt")
	if code != 0 || !strings.Contains(out, "No ChatGPT account is signed in on this machine; nothing was changed.") {
		t.Fatalf("second sign-out:\n%s", out)
	}
}

func TestKeysSignOutSaysWhenRevocationIsNotConfirmed(t *testing.T) {
	keyStoreForTest(t)
	commandsTestAccount(t, "someone@example.com", true, commandsTestPlanScopes, time.Now().Add(time.Hour))
	useCommandsFakeOpenAI(t, http.StatusBadRequest)
	code, out, errText := runKeysCommand(t, "", "sign-out", "chatgpt", "other@example.com")
	if code != 0 || !strings.Contains(out, "No ChatGPT account signed in on this machine has that account tag or email") || strings.Contains(out, "other@example.com") {
		t.Fatalf("sign-out of another email exit=%d:\n%s%s", code, out, errText)
	}
	// An email still picks the account; it is never repeated.
	code, out, errText = runKeysCommand(t, "", "sign-out", "chatgpt", "SOMEONE@example.com")
	requireNoCommandsToken(t, out+errText)
	if code != 0 || !strings.Contains(out, "its tokens are deleted. OpenAI did not confirm that the sign-in is revoked; you can disconnect Open Trestle in your ChatGPT settings.") || strings.Contains(strings.ToLower(out+errText), "someone@example.com") {
		t.Fatalf("unconfirmed sign-out exit=%d:\n%s%s", code, out, errText)
	}
}

func TestDoctorChecksTheChatGPTSignInTokenAndPause(t *testing.T) {
	keyStoreForTest(t)
	spendingTestStore(t)
	ctx := context.Background()
	rows := doctorChatGPT(ctx, commandsTestClientID, false)
	if len(rows) != 1 || rows[0].State != healthFail || !strings.Contains(rows[0].Value, "no sign-in on this machine") {
		t.Fatalf("without an account: %+v", rows)
	}
	commandsTestAccount(t, "someone@example.com", true, commandsTestPlanScopes, time.Now().Add(48*time.Hour))
	rows = doctorChatGPT(ctx, commandsTestClientID, false)
	if len(rows) != 3 || rows[0].State != healthOK || !strings.Contains(rows[0].Value, chatGPTUsingPlanLabel) || strings.Contains(rows[0].Value, "someone@example.com") || rows[1].State != healthOK || !strings.HasPrefix(rows[1].Value, "valid until ") || rows[2].Value != "no pause in force" {
		t.Fatalf("signed in: %+v", rows)
	}
	client, err := newChatGPTClient()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.PausePlan(ctx, commandsTestClientID, 30*time.Minute); err != nil {
		t.Fatal(err)
	}
	rows = doctorChatGPT(ctx, commandsTestClientID, false)
	if len(rows) != 3 || rows[2].State != healthAttention || !strings.Contains(rows[2].Value, "OpenAI asked to wait until") || len(rows[2].Next) != 1 || rows[2].Next[0] != chatGPTManageUsage() {
		t.Fatalf("paused: %+v", rows)
	}
	for _, row := range rows {
		requireNoCommandsToken(t, row.Value+strings.Join(row.Next, " "))
	}
	commandsTestAccount(t, "someone@example.com", true, []string{"openid", "email"}, time.Now().Add(time.Hour))
	rows = doctorChatGPT(ctx, commandsTestClientID, false)
	if len(rows) != 1 || rows[0].State != healthFail || rows[0].Next[0] != "trestle init" {
		t.Fatalf("without plan usage: %+v", rows)
	}
}

func TestUsageShowsChatGPTPlanTokensWithoutDollars(t *testing.T) {
	store := spendingTestStore(t)
	keyStoreForTest(t)
	t.Setenv("OPEN_TRESTLE_PROVIDER_OPENROUTER", "")
	policy := strings.Repeat("ab", 32)
	for _, entry := range []spending.Entry{
		{RecordedAt: spendingTestNow, ReviewRunID: "plan-1", RuntimePolicyIdentity: policy, Models: []string{"gpt-plan-a", "gpt-plan-b"}, RequestsSent: 2, UsageKnown: true, Plan: true, InputTokens: 12000, OutputTokens: 900, ReasoningTokens: 600},
		{RecordedAt: spendingTestNow, ReviewRunID: "plan-2", RuntimePolicyIdentity: policy, Models: []string{"gpt-plan-a", "gpt-plan-b"}, RequestsSent: 1, UsageKnown: false, Plan: true},
	} {
		if err := store.Append(context.Background(), entry); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errText := runUsageCommand(t)
	want := "  Using ChatGPT plan: 3 requests this month, 12000 input tokens, 900 output tokens (600 of them reasoning); some requests reported no token counts. It counts against your ChatGPT plan's limits, not a spending limit.\n  Manage usage: https://chatgpt.com/settings/usage\n"
	if code != 0 || !strings.Contains(out, want) || !strings.Contains(out, "No spending limit is set and no spend is recorded this month.") {
		t.Fatalf("usage exit=%d:\n%s%s", code, out, errText)
	}
	plan := out[strings.Index(out, "Using ChatGPT plan"):strings.Index(out, "Manage usage")]
	if strings.Contains(plan, "$") {
		t.Fatalf("plan usage shows a dollar figure: %q", plan)
	}
}
