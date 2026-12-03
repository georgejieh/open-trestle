package chatgpt

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func signIn(t *testing.T, f *fakeOpenAI, c *Client, clientID string) (Account, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return c.SignIn(ctx, clientID, f.browser)
}

func TestSignInRegistersAndSavesOwnerOnlyRecord(t *testing.T) {
	f := newFakeOpenAI(t)
	c := f.client(t)
	account, err := signIn(t, f, c, "")
	if err != nil {
		t.Fatal(err)
	}
	if account != (Account{ClientID: f.issuedID, Subject: f.subject, Email: f.email, SignedIn: true, PlanUsage: true}) {
		t.Fatalf("account: %+v", account)
	}
	query := f.authorize[0]
	redirect, err := url.Parse(query.Get("redirect_uri"))
	if err != nil || redirect.Scheme != "http" || redirect.Hostname() != "127.0.0.1" || redirect.Path != "/auth/callback" || redirect.Port() == "" {
		t.Fatalf("redirect_uri: %q", query.Get("redirect_uri"))
	}
	want := map[string]string{
		"client_id": registrationID, "agent_name_hint": "Open Trestle", "response_type": "code",
		"scope": requestedScope, "resource": "https://api.openai.com/v1", "code_challenge_method": "S256",
	}
	for key, value := range want {
		if query.Get(key) != value {
			t.Fatalf("%s = %q, want %q", key, query.Get(key), value)
		}
	}
	for _, key := range []string{"state", "nonce", "code_challenge"} {
		if len(query.Get(key)) < 43 {
			t.Fatalf("%s too short: %d", key, len(query.Get(key)))
		}
	}
	if query.Has("id_token_hint") || query.Has("login_hint") {
		t.Fatal("registration sent reauthorization hints")
	}
	if !hostIDPattern.MatchString(query.Get("ext_agent_host_id")) {
		t.Fatalf("ext_agent_host_id: %q", query.Get("ext_agent_host_id"))
	}
	exchange := f.tokenForms[0]
	if exchange.Get("grant_type") != "authorization_code" || exchange.Get("client_id") != f.issuedID || exchange.Get("redirect_uri") != query.Get("redirect_uri") || exchange.Get("resource") != resource || exchange.Has("client_secret") {
		t.Fatal("code exchange form fields")
	}
	challenge := sha256.Sum256([]byte(exchange.Get("code_verifier")))
	if base64.RawURLEncoding.EncodeToString(challenge[:]) != query.Get("code_challenge") {
		t.Fatal("PKCE verifier does not match the challenge")
	}
	if f.pages[0] != pageFinished {
		t.Fatalf("browser page: %q", f.pages[0])
	}
	f.requireNoSecret(t, f.pages[0])

	requireOwnerOnly(t, c.dir)
	recordPath := filepath.Join(c.dir, recordName(f.issuedID))
	requireOwnerOnly(t, recordPath)
	requireOwnerOnly(t, filepath.Join(c.dir, hostIDName))
	hostID, err := os.ReadFile(filepath.Join(c.dir, hostIDName))
	if err != nil || string(hostID) != query.Get("ext_agent_host_id") {
		t.Fatalf("host ID file: %v", err)
	}
	data, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), string(hostID)) {
		t.Fatal("the host ID is stored with the tokens")
	}
	var saved record
	if err := json.Unmarshal(data, &saved); err != nil || saved.RefreshToken == "" || saved.IDToken == "" || saved.ClientID != f.issuedID || saved.Subject != f.subject {
		t.Fatalf("record: %v", err)
	}
	if accounts, err := c.Accounts(context.Background()); err != nil || len(accounts) != 1 || accounts[0] != account {
		t.Fatalf("accounts: %+v %v", accounts, err)
	}
}

func TestSignInAgainUsesIssuedClientAndHints(t *testing.T) {
	f := newFakeOpenAI(t)
	c := f.client(t)
	if _, err := signIn(t, f, c, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := signIn(t, f, c, f.issuedID); err != nil {
		t.Fatal(err)
	}
	first, second := f.authorize[0], f.authorize[1]
	if second.Get("client_id") != f.issuedID || second.Has("agent_name_hint") || second.Has("prompt") || second.Get("login_hint") != f.email || second.Get("id_token_hint") == "" {
		t.Fatalf("reauthorization parameters: client=%q agent=%v login=%q", second.Get("client_id"), second.Has("agent_name_hint"), second.Get("login_hint"))
	}
	if second.Get("ext_agent_host_id") != first.Get("ext_agent_host_id") {
		t.Fatal("host ID changed between sign-ins")
	}
	if second.Get("state") == first.Get("state") || second.Get("nonce") == first.Get("nonce") || second.Get("code_challenge") == first.Get("code_challenge") {
		t.Fatal("attempt secrets were reused")
	}
}

func TestSignInAgainRefusesDifferentAccount(t *testing.T) {
	f := newFakeOpenAI(t)
	c := f.client(t)
	if _, err := signIn(t, f, c, ""); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(c.dir, recordName(f.issuedID)))
	if err != nil {
		t.Fatal(err)
	}
	f.subject = "user-other"
	if _, err := signIn(t, f, c, f.issuedID); !errors.Is(err, ErrAccountMismatch) {
		t.Fatalf("different account: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(c.dir, recordName(f.issuedID)))
	if err != nil || string(after) != string(before) {
		t.Fatal("the saved account was replaced")
	}
	// The tokens of the other account are not kept, so they are revoked.
	if len(f.revokeForms) != 1 || f.revokeForms[0].Get("token") != f.refreshToken || f.revokeForms[0].Get("token_type_hint") != "refresh_token" || f.revokeForms[0].Get("client_id") != f.issuedID {
		t.Fatalf("revocations after a refused account: %d", len(f.revokeForms))
	}
}

// Tokens obtained and not saved are revoked: here the sign-in is canceled
// while it waits for the folder lock to save them.
func TestSignInRevokesTokensItDoesNotSave(t *testing.T) {
	f := newFakeOpenAI(t)
	c := f.client(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.onJWKS = func() {
		go func() {
			time.Sleep(300 * time.Millisecond)
			cancel()
		}()
	}
	var held io.Closer
	open := func(link string) error {
		pin, _, err := c.prepare(false)
		if err != nil {
			return err
		}
		lock, err := c.lock(context.Background(), pin)
		if err != nil {
			return err
		}
		held = lock
		return f.browser(link)
	}
	_, err := c.SignIn(ctx, "", open)
	if held != nil {
		held.Close()
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled before saving: %v", err)
	}
	f.mu.Lock()
	revoked, latest := f.revokeForms, f.refreshToken
	f.mu.Unlock()
	if len(revoked) != 1 || revoked[0].Get("token") != latest || revoked[0].Get("token_type_hint") != "refresh_token" {
		t.Fatalf("revocations: %d", len(revoked))
	}
	if accounts, err := c.Accounts(context.Background()); err != nil || len(accounts) != 0 {
		t.Fatalf("a canceled sign-in left a record: %+v %v", accounts, err)
	}
}

// A callback without the attempt's state is refused and does not end the
// sign-in; the callback with the state still signs in.
func TestSignInIgnoresCallbacksWithoutItsState(t *testing.T) {
	f := newFakeOpenAI(t)
	c := f.client(t)
	open := func(link string) error {
		for _, edit := range []func(url.Values){
			func(q url.Values) { q.Set("state", "wrong") },
			func(q url.Values) { q.Del("state") },
			func(q url.Values) { q.Add("state", q.Get("state")) },
			func(q url.Values) { q.Del("code"); q.Set("error", "access_denied"); q.Set("state", "wrong") },
		} {
			f.callback = edit
			if err := f.browser(link); err != nil {
				return err
			}
		}
		f.callback = nil
		return f.browser(link)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := c.SignIn(ctx, "", open); err != nil {
		t.Fatalf("the callback with the state after others: %v", err)
	}
	for index, page := range f.pages[:4] {
		if page != pageFailed {
			t.Fatalf("callback %d answered %q", index, page)
		}
	}
	if f.pages[4] != pageFinished || len(f.tokenForms) != 1 {
		t.Fatalf("last page %q, %d exchanges", f.pages[4], len(f.tokenForms))
	}
}

// A code the server sends is repeated only when it is a known one: a
// reflected value never reaches a message.
func TestUnknownCodesAreNotRepeated(t *testing.T) {
	const reflected = "secret_refresh_012345"
	if err := statusError(http.StatusBadRequest, []byte(`{"error":"`+reflected+`"}`)); !errors.Is(err, ErrProtocol) || strings.Contains(err.Error(), reflected) {
		t.Fatalf("token error: %v", err)
	}
	if err := statusError(http.StatusBadRequest, []byte(`{"error":{"code":"invalid_scope"}}`)); !strings.Contains(err.Error(), "invalid_scope") {
		t.Fatalf("a known code was dropped: %v", err)
	}
	pending, err := newAttempt(1455, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := pending.callback(url.Values{"state": {pending.state}, "error": {reflected}}); !errors.Is(err, ErrAuthorizationFailed) || strings.Contains(err.Error(), reflected) {
		t.Fatalf("callback error: %v", err)
	}
	planErr := NewPlanError(FailureResponse, http.StatusOK, reflected, reflected, reflected, reflected)
	if planErr.Code != "" || planErr.Param != "" || planErr.Reason != "" || planErr.RequestID != "" || strings.Contains(planErr.Error(), reflected) {
		t.Fatalf("plan error kept a reflected value: %+v", *planErr)
	}
	if admission := AdmissionError(http.StatusBadRequest, "", []byte(`{"error":{"code":"`+reflected+`","param":"input.`+reflected+`"}}`)); admission.Code != "" || admission.Param != "" {
		t.Fatalf("admission error kept a reflected value: %+v", *admission)
	}
	known := NewPlanError(FailureIncomplete, http.StatusOK, "req_abc123", "subscription_sharing_usage_limit_exceeded", "tools[3].type", "max_output_tokens")
	if known.Code == "" || known.Param != "tools[3].type" || known.Reason != "max_output_tokens" || known.RequestID != "req_abc123" {
		t.Fatalf("known values were dropped: %+v", *known)
	}
}

func TestSignInUnknownAccount(t *testing.T) {
	f := newFakeOpenAI(t)
	c := f.client(t)
	if _, err := signIn(t, f, c, "app_unknown"); !errors.Is(err, ErrNoAccount) {
		t.Fatalf("unknown client ID: %v", err)
	}
	if len(f.authorize) != 0 {
		t.Fatal("the browser was opened")
	}
}

func TestSignInWithoutPlanScopeKeepsSignInWithoutPlanUsage(t *testing.T) {
	f := newFakeOpenAI(t)
	f.scope = "openid profile email offline_access"
	c := f.client(t)
	account, err := signIn(t, f, c, "")
	if err != nil {
		t.Fatal(err)
	}
	if !account.SignedIn || account.PlanUsage {
		t.Fatalf("account: %+v", account)
	}
	if _, err := c.AccessToken(context.Background(), f.issuedID); !errors.Is(err, ErrPlanUsageDisabled) {
		t.Fatalf("access token without plan scope: %v", err)
	}
	f.scope = requestedScope
	account, err = signIn(t, f, c, f.issuedID)
	if err != nil || !account.PlanUsage {
		t.Fatalf("enabling plan usage: %+v %v", account, err)
	}
	if query := f.authorize[1]; query.Get("prompt") != "consent" || query.Get("scope") != requestedScope {
		t.Fatal("enabling plan usage must ask for consent with the full scope")
	}
	if _, err := c.AccessToken(context.Background(), f.issuedID); err != nil {
		t.Fatal(err)
	}
}

func TestSignInRefusedCodeSavesNothing(t *testing.T) {
	f := newFakeOpenAI(t)
	f.token = func(url.Values) (int, string) { return http.StatusBadRequest, `{"error":"invalid_grant"}` }
	c := f.client(t)
	if _, err := signIn(t, f, c, ""); !errors.Is(err, ErrAuthorizationFailed) {
		t.Fatalf("refused code: %v", err)
	}
	if accounts, err := c.Accounts(context.Background()); err != nil || len(accounts) != 0 {
		t.Fatalf("a refused code left a record: %+v %v", accounts, err)
	}
}

func TestSignInCallbackRefusals(t *testing.T) {
	cases := []struct {
		name string
		edit func(url.Values)
		want error
	}{
		{"access denied", func(q url.Values) { q.Del("code"); q.Set("error", "access_denied") }, ErrConsentDeclined},
		{"server error", func(q url.Values) { q.Del("code"); q.Set("error", "server_error") }, ErrAuthorizationFailed},
		{"registration without client ID", func(q url.Values) { q.Del("client_id") }, ErrAuthorizationFailed},
		{"registration with dynamic client", func(q url.Values) { q.Set("client_id", registrationID) }, ErrAuthorizationFailed},
		{"no code", func(q url.Values) { q.Del("code") }, ErrAuthorizationFailed},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			f := newFakeOpenAI(t)
			f.callback = test.edit
			c := f.client(t)
			_, err := signIn(t, f, c, "")
			if !errors.Is(err, test.want) || test.want == ErrAuthorizationFailed && errors.Is(err, ErrConsentDeclined) {
				t.Fatalf("got %v, want %v", err, test.want)
			}
			if len(f.tokenForms) != 0 {
				t.Fatal("a code was exchanged")
			}
			if f.pages[0] != pageFailed {
				t.Fatalf("browser page: %q", f.pages[0])
			}
			f.requireNoSecret(t, err.Error())
		})
	}
}

func TestSignInAgainRefusesAnotherClientID(t *testing.T) {
	f := newFakeOpenAI(t)
	c := f.client(t)
	if _, err := signIn(t, f, c, ""); err != nil {
		t.Fatal(err)
	}
	f.callback = func(q url.Values) { q.Set("client_id", "app_someone_else") }
	if _, err := signIn(t, f, c, f.issuedID); !errors.Is(err, ErrAuthorizationFailed) {
		t.Fatalf("another client ID: %v", err)
	}
	if len(f.tokenForms) != 1 {
		t.Fatal("the code was exchanged")
	}
}

func TestCallbackListenerServesOnlyItsPathOnce(t *testing.T) {
	f := newFakeOpenAI(t)
	c := f.client(t)
	var address string
	open := func(authorizationURL string) error {
		parsed, _ := url.Parse(authorizationURL)
		redirect, _ := url.Parse(parsed.Query().Get("redirect_uri"))
		address = redirect.Host
		for _, path := range []string{"/", "/callback", "/auth/callback/x"} {
			response, err := http.Get("http://" + address + path)
			if err != nil {
				return err
			}
			response.Body.Close()
			if response.StatusCode != http.StatusNotFound {
				return fmt.Errorf("%s answered %d", path, response.StatusCode)
			}
		}
		if err := f.browser(authorizationURL); err != nil {
			return err
		}
		again := url.Values{"code": {"x"}, "state": {parsed.Query().Get("state")}}
		response, err := http.Get("http://" + address + "/auth/callback?" + again.Encode())
		if err != nil {
			return err
		}
		response.Body.Close()
		if response.StatusCode != http.StatusGone {
			return fmt.Errorf("second callback answered %d", response.StatusCode)
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := c.SignIn(ctx, "", open); err != nil {
		t.Fatal(err)
	}
	if connection, err := net.DialTimeout("tcp", address, time.Second); err == nil {
		connection.Close()
		t.Fatal("the callback listener is still open")
	}
}

func TestSignInEndsWithContext(t *testing.T) {
	f := newFakeOpenAI(t)
	c := f.client(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := c.SignIn(ctx, "", func(string) error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("no callback: %v", err)
	}
}

func TestDiscoveryPinsIssuerAndHost(t *testing.T) {
	cases := map[string]func(map[string]any){
		"another issuer":         func(d map[string]any) { d["issuer"] = "https://auth.example.com" },
		"token on another host":  func(d map[string]any) { d["token_endpoint"] = "https://auth.example.com/token" },
		"jwks over http":         func(d map[string]any) { d["jwks_uri"] = strings.Replace(d["jwks_uri"].(string), "https:", "http:", 1) },
		"revocation missing":     func(d map[string]any) { delete(d, "revocation_endpoint") },
		"no supported algorithm": func(d map[string]any) { d["id_token_signing_alg_values_supported"] = []string{"HS256", "none"} },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeOpenAI(t)
			f.discovery = edit
			c := f.client(t)
			if _, err := signIn(t, f, c, ""); !errors.Is(err, ErrProtocol) {
				t.Fatalf("discovery accepted: %v", err)
			}
			if len(f.authorize) != 0 {
				t.Fatal("the browser was opened")
			}
		})
	}
}

func TestVerifyIDToken(t *testing.T) {
	f := newFakeOpenAI(t)
	c := f.client(t)
	jwks := f.server.URL + "/.well-known/jwks.json"
	claims := func() map[string]any {
		return map[string]any{"iss": f.server.URL, "aud": f.issuedID, "sub": f.subject, "email": f.email, "exp": time.Now().Add(time.Hour).Unix(), "nonce": "nonce-1"}
	}
	with := func(key string, value any) map[string]any {
		edited := claims()
		edited[key] = value
		return edited
	}
	good := mint(f.kid, "RS256", claims())
	parts := strings.Split(good, ".")
	signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
	signature[0] ^= 0xff
	unsigned := func(alg string) string {
		header, _ := json.Marshal(map[string]string{"alg": alg, "kid": f.kid})
		return base64.RawURLEncoding.EncodeToString(header) + "." + parts[1] + "." + parts[2]
	}
	if verified, err := c.verifyIDToken(context.Background(), jwks, good, f.issuedID, "nonce-1"); err != nil || verified.Subject != f.subject || verified.Email != f.email {
		t.Fatalf("good token: %+v %v", verified, err)
	}
	listed := with("aud", []string{f.issuedID, "other"})
	listed["azp"] = f.issuedID
	if _, err := c.verifyIDToken(context.Background(), jwks, mint(f.kid, "RS256", listed), f.issuedID, "nonce-1"); err != nil {
		t.Fatalf("audience list with azp: %v", err)
	}
	refused := map[string]string{
		"bad signature":      parts[0] + "." + parts[1] + "." + base64.RawURLEncoding.EncodeToString(signature),
		"wrong kid":          mint("key-2", "RS256", claims()),
		"alg none":           unsigned("none"),
		"alg none unsigned":  strings.TrimSuffix(unsigned("none"), parts[2]),
		"alg HS256":          unsigned("HS256"),
		"alg ES256":          unsigned("ES256"),
		"expired":            mint(f.kid, "RS256", with("exp", time.Now().Add(-time.Minute).Unix())),
		"no expiry":          mint(f.kid, "RS256", with("exp", nil)),
		"wrong audience":     mint(f.kid, "RS256", with("aud", "app_other")),
		"audience list":      mint(f.kid, "RS256", with("aud", []string{f.issuedID, "other"})),
		"wrong issuer":       mint(f.kid, "RS256", with("iss", "https://auth.example.com")),
		"wrong nonce":        mint(f.kid, "RS256", with("nonce", "nonce-2")),
		"no subject":         mint(f.kid, "RS256", with("sub", "")),
		"two segments":       parts[0] + "." + parts[1],
		"payload not base64": parts[0] + ".!!!." + parts[2],
	}
	for name, token := range refused {
		t.Run(name, func(t *testing.T) {
			_, err := c.verifyIDToken(context.Background(), jwks, token, f.issuedID, "nonce-1")
			if !errors.Is(err, ErrInvalidIDToken) {
				t.Fatalf("accepted: %v", err)
			}
		})
	}
}

func TestSignInRefusesInvalidIDToken(t *testing.T) {
	f := newFakeOpenAI(t)
	f.idClaims = func(claims map[string]any) { claims["nonce"] = "replayed" }
	c := f.client(t)
	if _, err := signIn(t, f, c, ""); !errors.Is(err, ErrInvalidIDToken) {
		t.Fatalf("wrong nonce: %v", err)
	}
	if accounts, err := c.Accounts(context.Background()); err != nil || len(accounts) != 0 {
		t.Fatalf("an unverified sign-in was saved: %+v %v", accounts, err)
	}
	if len(f.revokeForms) != 1 || f.revokeForms[0].Get("token") != f.refreshToken {
		t.Fatalf("the tokens of an unverified sign-in were not revoked: %d", len(f.revokeForms))
	}
}

func TestAuthorizationURLOmitsVerifier(t *testing.T) {
	pending, err := newAttempt(1455, "")
	if err != nil {
		t.Fatal(err)
	}
	link := pending.authorizationURL("https://auth.openai.com/api/accounts/authorize", "urn:uuid:00000000-0000-4000-8000-000000000000", nil)
	if strings.Contains(link, pending.verifier) || !regexp.MustCompile(`^https://auth\.openai\.com/api/accounts/authorize\?`).MatchString(link) {
		t.Fatal("authorization URL holds the PKCE verifier or names another endpoint")
	}
	if !strings.Contains(link, url.QueryEscape("http://127.0.0.1:1455/auth/callback")) {
		t.Fatal("redirect URI is not the loopback callback")
	}
}
