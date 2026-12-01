//go:build unix

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
)

// chatGPTInitSetup saves a ChatGPT plan setup with `trestle init` for a new
// checkout, signs its account out when signOut is set, and returns the
// checkout, the setup folder, its bootstrap.json and the fakes. Every token
// and account is synthetic; no request leaves the process.
func chatGPTInitSetup(t *testing.T, signOut bool) (string, string, string, *fakeChatGPTAccounts, chatgpt.Account) {
	t.Helper()
	keyStoreForTest(t)
	clearSessionKeys(t)
	spendingTestStore(t)
	remoteScannerInstalled(t)
	t.Setenv("HOME", t.TempDir())
	checkout := latestChangeCheckout(t)
	accounts, account := chatGPTSignedIn(t, &bytes.Buffer{})
	setup := runInitScriptAsIs(t, checkout, []string{"--no-input", "--provider", chatGPTPlanProvider, "--chatgpt-account", chatGPTAccountTag(account), "--generation-model", chatGPTFixtureFinder, "--verification-model", chatGPTFixtureChecker, "--context-tokens", "128000", "--output-tokens", "8192", "--declare-remote-route", "--declare-chatgpt-plan", "--specialists", "none"})
	if setup.code != initExitDone {
		t.Fatalf("setup: exit=%d\n%s\n%s", setup.code, setup.stdout, setup.stderr)
	}
	if signOut {
		client, err := newChatGPTClient()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.SignOut(context.Background(), account.ClientID); err != nil {
			t.Fatal(err)
		}
	}
	resolved, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	dir := defaultSetupDirectory(resolved)
	return checkout, dir, stringMustRead(t, filepath.Join(dir, "bootstrap.json")), accounts, account
}

// chatGPTFixtureAccount reads the saved fixture account.
func chatGPTFixtureAccount(t *testing.T) chatgpt.Account {
	t.Helper()
	client, err := newChatGPTClient()
	if err != nil {
		t.Fatal(err)
	}
	accounts, err := client.Accounts(context.Background())
	index := slices.IndexFunc(accounts, func(account chatgpt.Account) bool { return account.ClientID == chatGPTFixtureClientID })
	if err != nil || index < 0 {
		t.Fatalf("accounts %+v %v", accounts, err)
	}
	return accounts[index]
}

// A setup whose ChatGPT account is signed out offers to sign it in again
// first. The sign-in writes no new setup folder, changes no saved setting,
// and the setup checks then pass.
func TestInitSignsInAgainTheAccountOfAChatGPTSetup(t *testing.T) {
	checkout, dir, before, accounts, account := chatGPTInitSetup(t, true)
	result := runInitScript(t, checkout, nil, "1")
	output := result.stdout + result.stderr
	if result.code != initExitDone || !initHas(result.stdout, "1) "+chatGPTSignInAgainLabel) || !initHas(result.stdout, "2) Review the latest change") || !initHas(result.stdout, "Signed in to ChatGPT again as account "+chatGPTAccountTag(account)) || !initHas(result.stdout, "Review the latest change any time with") {
		t.Fatalf("exit=%d\n%s\n%s", result.code, result.stdout, result.stderr)
	}
	if signed := chatGPTFixtureAccount(t); !signed.SignedIn || !signed.PlanUsage {
		t.Fatalf("the account is not signed in again: %+v", signed)
	}
	if stringMustRead(t, filepath.Join(dir, "bootstrap.json")) != before {
		t.Fatal("signing in again changed the saved setup")
	}
	if _, err := os.Lstat(dir + "-2"); !os.IsNotExist(err) {
		t.Fatalf("signing in again made a new setup folder: %v", err)
	}
	if strings.Contains(output, "someone@example.com") {
		t.Fatal("the wizard showed the account's email")
	}
	requireNoChatGPTSecret(t, accounts, output, dir, os.Getenv("XDG_STATE_HOME"))
}

// A sign-in as another ChatGPT account is refused: the setup keeps its
// account, which stays signed out, and nothing is written.
func TestInitRefusesToSignInAgainAsAnotherAccount(t *testing.T) {
	checkout, dir, before, accounts, account := chatGPTInitSetup(t, true)
	accounts.mu.Lock()
	accounts.subject = "user-someone-else"
	accounts.mu.Unlock()
	result := runInitScript(t, checkout, nil, "1")
	if result.code != initExitPending || !initHas(result.stderr, "a different ChatGPT account than this setup's account "+chatGPTAccountTag(account)+". Nothing was changed") || !initHas(result.stderr, "choose Change a setting, then Provider and models") {
		t.Fatalf("exit=%d\n%s\n%s", result.code, result.stdout, result.stderr)
	}
	if signed := chatGPTFixtureAccount(t); signed.SignedIn {
		t.Fatal("a sign-in as another account signed the setup's account in")
	}
	if stringMustRead(t, filepath.Join(dir, "bootstrap.json")) != before {
		t.Fatal("a refused sign-in changed the saved setup")
	}
	if _, err := os.Lstat(dir + "-2"); !os.IsNotExist(err) {
		t.Fatalf("a refused sign-in made a new setup folder: %v", err)
	}
	requireNoChatGPTSecret(t, accounts, result.stdout+result.stderr, dir, os.Getenv("XDG_STATE_HOME"))
}

// A setup whose account is signed in does not offer the sign-in.
func TestInitDoesNotOfferASignInToASignedInAccount(t *testing.T) {
	checkout, _, _, _, _ := chatGPTInitSetup(t, false)
	result := runInitScript(t, checkout, nil, "4")
	if result.code != initExitDone || strings.Contains(result.stdout, chatGPTSignInAgainLabel) || !initHas(result.stdout, "1) Review the latest change") || !initHas(result.stdout, "Nothing was changed.") {
		t.Fatalf("exit=%d\n%s\n%s", result.code, result.stdout, result.stderr)
	}
}
