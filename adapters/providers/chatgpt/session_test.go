package chatgpt

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// childMode makes the test binary refresh one account and exit, so that two
// processes can race for the same refresh token.
const childMode = "chatgpt-test-refresh"

// pauseChildMode makes the test binary pause one account's plan requests and
// exit, as another review process does.
const pauseChildMode = "chatgpt-test-pause"

func TestMain(m *testing.M) {
	if len(os.Args) == 5 && os.Args[1] == childMode {
		os.Exit(refreshChild(os.Args[2], os.Args[3], os.Args[4]))
	}
	if len(os.Args) == 4 && os.Args[1] == pauseChildMode {
		os.Exit(pauseChild(os.Args[2], os.Args[3]))
	}
	os.Exit(m.Run())
}

func pauseChild(dir, clientID string) int {
	c, err := NewClient(dir)
	if err != nil {
		return 3
	}
	if _, err := c.PausePlan(context.Background(), clientID, time.Hour); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// refreshChild asks for an access token with a client that trusts the
// certificate in certificatePath.
func refreshChild(dir, issuerURL, certificatePath string) int {
	certificate, err := os.ReadFile(certificatePath)
	if err != nil {
		return 3
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(certificate) {
		return 3
	}
	c, err := NewClient(dir)
	if err != nil {
		return 3
	}
	c.issuer = issuerURL
	c.httpClient = &http.Client{Timeout: 10 * time.Second, CheckRedirect: refuseRedirect, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := c.AccessToken(ctx, "app_issued123"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// signedIn returns a client with one signed-in account whose access token
// has expired.
func signedIn(t *testing.T, f *fakeOpenAI) *Client {
	t.Helper()
	c := f.client(t)
	if _, err := signIn(t, f, c, ""); err != nil {
		t.Fatal(err)
	}
	edit(t, c, f.issuedID, func(saved *record) { saved.ExpiresAt = time.Now().Add(-time.Minute) })
	return c
}

func edit(t *testing.T, c *Client, clientID string, change func(*record)) {
	t.Helper()
	pin, _, err := c.prepare(false)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := c.loadRecord(pin, clientID)
	if err != nil {
		t.Fatal(err)
	}
	change(&saved)
	if err := c.saveRecord(context.Background(), pin, saved); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, c *Client, clientID string) record {
	t.Helper()
	saved, err := c.lockedRecord(context.Background(), clientID)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func TestAccessTokenRefreshRotatesTokens(t *testing.T) {
	f := newFakeOpenAI(t)
	c := signedIn(t, f)
	before := load(t, c, f.issuedID)
	token, err := c.AccessToken(context.Background(), f.issuedID)
	if err != nil {
		t.Fatal(err)
	}
	refresh := f.tokenForms[len(f.tokenForms)-1]
	if refresh.Get("grant_type") != "refresh_token" || refresh.Get("client_id") != f.issuedID || refresh.Get("refresh_token") != before.RefreshToken || refresh.Get("resource") != resource || refresh.Has("scope") {
		t.Fatal("refresh form fields")
	}
	after := load(t, c, f.issuedID)
	if after.RefreshToken == before.RefreshToken || after.AccessToken == before.AccessToken || !after.ExpiresAt.After(time.Now().Add(50*time.Minute)) || after.IDToken != before.IDToken {
		t.Fatal("refresh did not replace the access token, expiry and refresh token together")
	}
	request, _ := http.NewRequest(http.MethodGet, "https://api.openai.com/v1/responses", nil)
	if err := token.Authorize(request); err != nil || request.Header.Get("Authorization") != "Bearer "+after.AccessToken {
		t.Fatalf("authorize: %v", err)
	}
	forms := len(f.tokenForms)
	if _, err := c.AccessToken(context.Background(), f.issuedID); err != nil || len(f.tokenForms) != forms {
		t.Fatalf("a fresh token was refreshed again: %v", err)
	}
}

func TestRefreshDue(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		expires  time.Time
		earliest time.Time
		want     bool
	}{
		{"fresh", now.Add(time.Hour), time.Time{}, false},
		{"near expiry", now.Add(time.Minute), time.Time{}, true},
		{"near expiry before earliest refresh", now.Add(time.Minute), now.Add(30 * time.Second), false},
		{"expired before earliest refresh", now.Add(-time.Second), now.Add(time.Minute), true},
	}
	for _, test := range cases {
		if got := refreshDue(record{ExpiresAt: test.expires, EarliestRefreshAt: test.earliest}, now); got != test.want {
			t.Errorf("%s: got %v", test.name, got)
		}
	}
	if !parseInstant(json.RawMessage(`1795000000`)).Equal(time.Unix(1795000000, 0)) || !parseInstant(json.RawMessage(`"2026-11-29T12:00:00Z"`)).Equal(now) || !parseInstant(json.RawMessage(`{}`)).IsZero() {
		t.Error("earliest_refresh_at parsing")
	}
}

func TestConcurrentRefreshesRefreshOnce(t *testing.T) {
	f := newFakeOpenAI(t)
	f.refreshDelay = 200 * time.Millisecond
	c := signedIn(t, f)
	exchanges := len(f.tokenForms)
	clients := []*Client{c, f.clientFor(t, c.dir)}
	var wait sync.WaitGroup
	errs := make([]error, len(clients))
	for index, client := range clients {
		wait.Go(func() {
			_, errs[index] = client.AccessToken(context.Background(), f.issuedID)
		})
	}
	wait.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if refreshes := len(f.tokenForms) - exchanges; refreshes != 1 {
		t.Fatalf("%d refreshes, want 1", refreshes)
	}
}

func TestConcurrentProcessesRefreshOnce(t *testing.T) {
	f := newFakeOpenAI(t)
	f.refreshDelay = 300 * time.Millisecond
	c := signedIn(t, f)
	exchanges := len(f.tokenForms)
	certificate := filepath.Join(t.TempDir(), "server.pem")
	if err := os.WriteFile(certificate, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.server.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	children := make([]*exec.Cmd, 2)
	outputs := make([]strings.Builder, 2)
	for index := range children {
		children[index] = exec.CommandContext(ctx, os.Args[0], childMode, c.dir, f.server.URL, certificate)
		children[index].Stderr = &outputs[index]
		if err := children[index].Start(); err != nil {
			t.Fatal(err)
		}
	}
	for index, child := range children {
		if err := child.Wait(); err != nil {
			t.Fatalf("process %d: %v: %s", index, err, outputs[index].String())
		}
		f.requireNoSecret(t, outputs[index].String())
	}
	f.mu.Lock()
	refreshes, latest := len(f.tokenForms)-exchanges, f.refreshToken
	f.mu.Unlock()
	if refreshes != 1 {
		t.Fatalf("%d refreshes, want 1", refreshes)
	}
	if saved := load(t, c, f.issuedID); saved.RefreshToken != latest {
		t.Fatal("the saved refresh token is not the latest one")
	}
}

func TestRefreshErrors(t *testing.T) {
	type outcome struct {
		want       error
		keepTokens bool
	}
	cases := map[string]struct {
		status int
		body   string
		outcome
	}{
		"invalid_grant":             {400, `{"error":"invalid_grant"}`, outcome{ErrSignInRequired, false}},
		"invalid_refresh_token":     {401, `{"error":{"code":"invalid_refresh_token","message":"x"}}`, outcome{ErrSignInRequired, false}},
		"token_expired":             {401, `{"error":"token_expired"}`, outcome{ErrSignInRequired, false}},
		"refresh_token_expired":     {401, `{"error":"refresh_token_expired"}`, outcome{ErrSignInRequired, false}},
		"refresh_token_invalidated": {401, `{"error":"refresh_token_invalidated"}`, outcome{ErrSignInRequired, false}},
		"refresh_token_reused":      {401, `{"error":"refresh_token_reused"}`, outcome{ErrSignInRequired, false}},
		"invalid_client":            {401, `{"error":"invalid_client"}`, outcome{ErrClientConfiguration, true}},
		"service unavailable":       {503, `{"error":"invalid_grant"}`, outcome{ErrTemporary, true}},
		"bad gateway":               {502, `<html>`, outcome{ErrTemporary, true}},
		"rate limited":              {429, ``, outcome{ErrTemporary, true}},
		"unknown 400":               {400, `{"error":"something_new"}`, outcome{ErrProtocol, true}},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeOpenAI(t)
			c := signedIn(t, f)
			f.token = func(url.Values) (int, string) { return test.status, test.body }
			_, err := c.AccessToken(context.Background(), f.issuedID)
			if !errors.Is(err, test.want) {
				t.Fatalf("got %v, want %v", err, test.want)
			}
			saved := load(t, c, f.issuedID)
			if (saved.RefreshToken != "") != test.keepTokens || (saved.AccessToken != "") != test.keepTokens || saved.ClientID != f.issuedID || saved.Subject != f.subject {
				t.Fatalf("tokens kept=%v, want %v", saved.RefreshToken != "", test.keepTokens)
			}
			f.requireNoSecret(t, err.Error())
		})
	}
}

func TestTemporaryRefreshFailureReturnsValidToken(t *testing.T) {
	f := newFakeOpenAI(t)
	c := signedIn(t, f)
	edit(t, c, f.issuedID, func(saved *record) { saved.ExpiresAt = time.Now().Add(time.Minute) })
	f.token = func(url.Values) (int, string) { return http.StatusServiceUnavailable, `` }
	token, err := c.AccessToken(context.Background(), f.issuedID)
	if err != nil || token.ExpiresAt().Before(time.Now()) {
		t.Fatalf("a still valid token was not returned: %v", err)
	}
}

func TestAccessTokenWithoutAccountOrTokens(t *testing.T) {
	f := newFakeOpenAI(t)
	c := f.client(t)
	if _, err := c.AccessToken(context.Background(), f.issuedID); !errors.Is(err, ErrNoAccount) {
		t.Fatalf("empty folder: %v", err)
	}
	c = signedIn(t, f)
	if _, err := c.SignOut(context.Background(), f.issuedID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AccessToken(context.Background(), f.issuedID); !errors.Is(err, ErrSignInRequired) {
		t.Fatalf("signed out: %v", err)
	}
}

func TestSignOutRevokesBeforeClearing(t *testing.T) {
	f := newFakeOpenAI(t)
	c := signedIn(t, f)
	before := load(t, c, f.issuedID)
	hostID, err := os.ReadFile(filepath.Join(c.dir, hostIDName))
	if err != nil {
		t.Fatal(err)
	}
	var heldTokens bool
	f.onRevoke = func() {
		data, err := os.ReadFile(filepath.Join(c.dir, recordName(f.issuedID)))
		heldTokens = err == nil && strings.Contains(string(data), before.RefreshToken)
	}
	revoked, err := c.SignOut(context.Background(), f.issuedID)
	if err != nil || !revoked {
		t.Fatalf("sign-out: revoked=%v %v", revoked, err)
	}
	if !heldTokens {
		t.Fatal("tokens were cleared before revocation")
	}
	form := f.revokeForms[0]
	if form.Get("token") != before.RefreshToken || form.Get("token_type_hint") != "refresh_token" || form.Get("client_id") != f.issuedID {
		t.Fatal("revocation form fields")
	}
	after := load(t, c, f.issuedID)
	if after.AccessToken != "" || after.RefreshToken != "" || after.IDToken != "" || after.ClientID != f.issuedID || after.Subject != f.subject || after.Email != f.email {
		t.Fatal("sign-out must clear the tokens and keep the account mapping")
	}
	if again, err := os.ReadFile(filepath.Join(c.dir, hostIDName)); err != nil || string(again) != string(hostID) {
		t.Fatal("sign-out changed the host ID")
	}
	if accounts, err := c.Accounts(context.Background()); err != nil || len(accounts) != 1 || accounts[0].SignedIn {
		t.Fatalf("accounts after sign-out: %+v %v", accounts, err)
	}
	if _, err := signIn(t, f, c, f.issuedID); err != nil {
		t.Fatal(err)
	}
	if query := f.authorize[len(f.authorize)-1]; query.Has("id_token_hint") || query.Get("client_id") != f.issuedID {
		t.Fatal("sign-in after sign-out must reuse the client ID and omit the cleared ID token")
	}
}

func TestSignOutUnconfirmedRevocation(t *testing.T) {
	cases := map[string]struct {
		statuses []int
		attempts int
	}{
		"server errors":  {[]int{503, 500, 502}, 3},
		"client error":   {[]int{400}, 1},
		"recovered once": {[]int{503}, 2},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeOpenAI(t)
			c := signedIn(t, f)
			f.revokeStatus = test.statuses
			revoked, err := c.SignOut(context.Background(), f.issuedID)
			if err != nil {
				t.Fatal(err)
			}
			if wantRevoked := name == "recovered once"; revoked != wantRevoked {
				t.Fatalf("revoked=%v", revoked)
			}
			if len(f.revokeForms) != test.attempts {
				t.Fatalf("%d revocation attempts, want %d", len(f.revokeForms), test.attempts)
			}
			if saved := load(t, c, f.issuedID); saved.RefreshToken != "" || saved.AccessToken != "" {
				t.Fatal("tokens kept after unconfirmed revocation")
			}
		})
	}
}

func TestSignOutWithoutNetworkClearsAndReportsUnconfirmed(t *testing.T) {
	f := newFakeOpenAI(t)
	c := signedIn(t, f)
	dead := f.clientFor(t, c.dir)
	f.server.Close()
	revoked, err := dead.SignOut(context.Background(), f.issuedID)
	if err != nil || revoked {
		t.Fatalf("revoked=%v %v", revoked, err)
	}
	if saved := load(t, c, f.issuedID); saved.RefreshToken != "" {
		t.Fatal("tokens kept")
	}
}

func TestSignOutRevokesTheAccessTokenWithoutARefreshToken(t *testing.T) {
	f := newFakeOpenAI(t)
	c := signedIn(t, f)
	edit(t, c, f.issuedID, func(saved *record) { saved.RefreshToken = "" })
	access := load(t, c, f.issuedID).AccessToken
	revoked, err := c.SignOut(context.Background(), f.issuedID)
	if err != nil || !revoked {
		t.Fatalf("sign-out: revoked=%v %v", revoked, err)
	}
	if len(f.revokeForms) != 1 || f.revokeForms[0].Get("token") != access || f.revokeForms[0].Get("token_type_hint") != "access_token" {
		t.Fatal("the access token was not revoked")
	}
	if saved := load(t, c, f.issuedID); saved.AccessToken != "" {
		t.Fatal("the access token was kept")
	}
}

// A refresh answer that cannot be used whole still replaces the spent
// refresh token with the new one it carries.
func TestRefreshKeepsTheRotatedRefreshTokenOfAnUnusableAnswer(t *testing.T) {
	f := newFakeOpenAI(t)
	c := signedIn(t, f)
	before := load(t, c, f.issuedID)
	rotated := f.secret("refresh-rotated-" + canary)
	f.token = func(url.Values) (int, string) {
		return http.StatusOK, `{"refresh_token":"` + rotated + `","token_type":"Bearer","expires_in":0}`
	}
	if _, err := c.AccessToken(context.Background(), f.issuedID); !errors.Is(err, ErrProtocol) {
		t.Fatalf("an unusable answer: %v", err)
	}
	after := load(t, c, f.issuedID)
	if after.RefreshToken != rotated || after.AccessToken != before.AccessToken {
		t.Fatal("the rotated refresh token was not saved")
	}
}

// Discovery runs before the folder lock is taken, for a sign-out and for a
// refresh, so that neither holds the lock while it waits for it.
func TestDiscoveryRunsBeforeTheLock(t *testing.T) {
	f := newFakeOpenAI(t)
	c := signedIn(t, f)
	// The refresh runs first: the sign-out ends the sign-in.
	for _, test := range []struct {
		name string
		call func(*Client) error
	}{
		{"refresh", func(fresh *Client) error { _, err := fresh.AccessToken(context.Background(), f.issuedID); return err }},
		{"sign-out", func(fresh *Client) error { _, err := fresh.SignOut(context.Background(), f.issuedID); return err }},
	} {
		call := test.call
		t.Run(test.name, func(t *testing.T) {
			pin, _, err := c.prepare(false)
			if err != nil {
				t.Fatal(err)
			}
			lock, err := c.lock(context.Background(), pin)
			if err != nil {
				t.Fatal(err)
			}
			discovered := make(chan struct{}, 1)
			f.mu.Lock()
			f.discovery = func(map[string]any) {
				select {
				case discovered <- struct{}{}:
				default:
				}
			}
			f.mu.Unlock()
			done := make(chan error, 1)
			fresh := f.clientFor(t, c.dir)
			go func() { done <- call(fresh) }()
			select {
			case <-discovered:
			case <-time.After(10 * time.Second):
				t.Error("discovery waited for the lock")
			}
			lock.Close()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

// SavedToken reads the record alone: an expired token is neither renewed nor
// written.
func TestSavedTokenSendsAndWritesNothing(t *testing.T) {
	f := newFakeOpenAI(t)
	c := signedIn(t, f)
	path := filepath.Join(c.dir, recordName(f.issuedID))
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	forms := len(f.tokenForms)
	expires, err := c.SavedToken(context.Background(), f.issuedID)
	if err != nil || !expires.Before(time.Now()) {
		t.Fatalf("saved token: %v %v", expires, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) || len(f.tokenForms) != forms {
		t.Fatal("reading the saved token renewed or rewrote it")
	}
	edit(t, c, f.issuedID, func(saved *record) { saved.Scopes = []string{"openid"} })
	if _, err := c.SavedToken(context.Background(), f.issuedID); !errors.Is(err, ErrPlanUsageDisabled) {
		t.Fatalf("without plan usage: %v", err)
	}
}

func TestSecretsStayOutOfOutput(t *testing.T) {
	f := newFakeOpenAI(t)
	c := signedIn(t, f)
	token, err := c.AccessToken(context.Background(), f.issuedID)
	if err != nil {
		t.Fatal(err)
	}
	accounts, err := c.Accounts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	f.requireNoSecret(t, fmt.Sprintf("%v %+v %#v %s %q %x", token, token, token, token, token, token))
	f.requireNoSecret(t, fmt.Sprintf("%v %+v %#v", accounts, accounts, accounts))

	edit(t, c, f.issuedID, func(saved *record) { saved.ExpiresAt = time.Now().Add(-time.Minute) })
	echo := func(form url.Values) (int, string) {
		body, _ := json.Marshal(map[string]any{"error": form.Get("refresh_token"), "error_description": form.Get("refresh_token")})
		return http.StatusBadRequest, string(body)
	}
	f.token = echo
	_, err = c.AccessToken(context.Background(), f.issuedID)
	if err == nil {
		t.Fatal("an echoed error was accepted")
	}
	f.requireNoSecret(t, err.Error())

	f.token = func(form url.Values) (int, string) {
		return http.StatusOK, `{"access_token":"` + form.Get("refresh_token") + ` x","token_type":"Bearer","expires_in":3600}`
	}
	_, err = c.AccessToken(context.Background(), f.issuedID)
	if !errors.Is(err, ErrProtocol) {
		t.Fatalf("a malformed token was accepted: %v", err)
	}
	f.requireNoSecret(t, err.Error())
}
