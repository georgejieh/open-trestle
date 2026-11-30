package chatgpt

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	callbackPath    = "/auth/callback"
	callbackTimeout = 10 * time.Minute
	maxCodeBytes    = 4096
	maxTokenBytes   = 16 << 10
	maxExpiresIn    = 30 * 24 * 60 * 60

	pageFinished = "Sign-in received. You can close this tab and return to Open Trestle.\n"
	pageFailed   = "Sign-in did not finish. Return to Open Trestle for details.\n"
)

// SignIn signs in through the browser and saves the account's credentials.
// With clientID empty it registers a new ChatGPT account. Otherwise it signs
// in again the saved account with that issued client ID, and refuses a
// sign-in that returns a different account.
//
// SignIn starts a callback listener on 127.0.0.1, then calls open with the
// authorization URL. The URL carries one-time secrets and, on a repeat
// sign-in, the retained ID token: show it to the user, never log it. SignIn
// waits up to ten minutes for one callback with the attempt's state, or until
// ctx ends. A sign-in without consent to ChatGPT plan usage is saved with
// PlanUsage false; signing that account in again asks for consent again.
// Tokens it obtains and does not save, for an ID token that does not verify,
// another account or a ctx that ends before the save, are revoked.
func (c *Client) SignIn(ctx context.Context, clientID string, open func(authorizationURL string) error) (Account, error) {
	if open == nil {
		return Account{}, fmt.Errorf("%w: no browser opener", ErrAuthorizationFailed)
	}
	host, err := c.hostID(ctx)
	if err != nil {
		return Account{}, err
	}
	var previous *record
	if clientID != "" {
		saved, err := c.lockedRecord(ctx, clientID)
		if err != nil {
			return Account{}, err
		}
		previous = &saved
	}
	discovered, err := c.discover(ctx)
	if err != nil {
		return Account{}, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return Account{}, fmt.Errorf("%w: cannot listen on 127.0.0.1", ErrAuthorizationFailed)
	}
	pending, err := newAttempt(listener.Addr().(*net.TCPAddr).Port, clientID)
	if err != nil {
		_ = listener.Close()
		return Account{}, err
	}
	code, issuedID, err := c.awaitCallback(ctx, listener, pending, func() error {
		return open(pending.authorizationURL(discovered.authorize, host, previous))
	})
	if err != nil {
		return Account{}, err
	}
	saved, err := c.exchange(ctx, discovered, pending, code, issuedID)
	if err != nil {
		if saved.AccessToken != "" {
			c.discard(ctx, discovered, saved)
		}
		return Account{}, err
	}
	account, written, err := c.keep(ctx, saved)
	if !written {
		c.discard(ctx, discovered, saved)
	}
	return account, err
}

// keep saves the record of a sign-in under the folder lock, unless the saved
// record of its client ID belongs to another account, and ends the account's
// usage-limit pause. written reports whether the record may be on disk: a
// failed replace may have installed the file before its folder sync failed.
func (c *Client) keep(ctx context.Context, saved record) (Account, bool, error) {
	pin, _, err := c.prepare(true)
	if err != nil {
		return Account{}, false, err
	}
	lock, err := c.lock(ctx, pin)
	if err != nil {
		return Account{}, false, err
	}
	defer lock.Close()
	existing, err := c.loadRecord(pin, saved.ClientID)
	if err == nil && existing.Subject != saved.Subject {
		return Account{}, false, ErrAccountMismatch
	}
	if err != nil && !errors.Is(err, ErrNoAccount) {
		return Account{}, false, err
	}
	if err := c.saveRecord(context.WithoutCancel(ctx), pin, saved); err != nil {
		return Account{}, true, err
	}
	// A pause that cannot be removed stays until it ends.
	_ = c.removePause(ctx, pin, saved.ClientID, func(Pause) bool { return true })
	return saved.account(), true, nil
}

// discard revokes, as far as one request can, the tokens of a code exchange
// that are not saved, so that none stays valid without a record.
func (c *Client) discard(ctx context.Context, discovered *endpoints, saved record) {
	token, hint := saved.RefreshToken, "refresh_token"
	if token == "" {
		token, hint = saved.AccessToken, "access_token"
	}
	limited, cancel := context.WithTimeout(context.WithoutCancel(ctx), revokeTimeout)
	defer cancel()
	_, _, _ = c.postForm(limited, discovered.revoke, url.Values{"token": {token}, "token_type_hint": {hint}, "client_id": {saved.ClientID}})
}

// lockedRecord reads clientID's record under the folder lock.
func (c *Client) lockedRecord(ctx context.Context, clientID string) (record, error) {
	pin, exists, err := c.prepare(false)
	if err != nil {
		return record{}, err
	}
	if !exists {
		return record{}, ErrNoAccount
	}
	lock, err := c.lock(ctx, pin)
	if err != nil {
		return record{}, err
	}
	defer lock.Close()
	return c.loadRecord(pin, clientID)
}

// attempt is one authorization attempt's secrets and parameters.
type attempt struct {
	state, nonce, verifier, redirectURI string
	// clientID is the issued client ID on a repeat sign-in, empty on
	// registration.
	clientID string
}

func newAttempt(port int, clientID string) (attempt, error) {
	secrets := make([]byte, 96)
	if _, err := rand.Read(secrets); err != nil {
		return attempt{}, fmt.Errorf("%w: no randomness", ErrAuthorizationFailed)
	}
	return attempt{
		state:       base64.RawURLEncoding.EncodeToString(secrets[:32]),
		nonce:       base64.RawURLEncoding.EncodeToString(secrets[32:64]),
		verifier:    base64.RawURLEncoding.EncodeToString(secrets[64:]),
		redirectURI: "http://127.0.0.1:" + strconv.Itoa(port) + callbackPath,
		clientID:    clientID,
	}, nil
}

// authorizationURL builds the authorize request. A registration sends
// dynamic_agent_client and the agent name; a repeat sign-in sends the issued
// client ID and the retained ID token and email as hints.
func (a attempt) authorizationURL(endpoint, hostID string, previous *record) string {
	challenge := sha256.Sum256([]byte(a.verifier))
	query := url.Values{
		"ext_agent_host_id":     {hostID},
		"response_type":         {"code"},
		"redirect_uri":          {a.redirectURI},
		"scope":                 {requestedScope},
		"resource":              {resource},
		"state":                 {a.state},
		"nonce":                 {a.nonce},
		"code_challenge_method": {"S256"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
	}
	if previous == nil {
		query.Set("client_id", registrationID)
		query.Set("agent_name_hint", agentName)
	} else {
		query.Set("client_id", previous.ClientID)
		if previous.IDToken != "" {
			query.Set("id_token_hint", previous.IDToken)
		}
		if previous.Email != "" {
			query.Set("login_hint", previous.Email)
		}
		if previous.AccessToken != "" && !hasScope(previous.Scopes, planScope) {
			// The account is signed in without plan usage, so the user is
			// asked again for the consent they declined.
			query.Set("prompt", "consent")
		}
	}
	return endpoint + "?" + query.Encode()
}

// sameState reports whether query carries this attempt's state, once. The
// state is compared in constant time.
func (a attempt) sameState(query url.Values) bool {
	return len(query["state"]) == 1 && subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(a.state)) == 1
}

// callback checks the browser's callback query and returns the code and the
// issued client ID.
func (a attempt) callback(query url.Values) (string, string, error) {
	for _, key := range []string{"state", "code", "client_id", "error"} {
		if len(query[key]) > 1 {
			return "", "", fmt.Errorf("%w: repeated %s in callback", ErrAuthorizationFailed, key)
		}
	}
	if subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(a.state)) != 1 {
		return "", "", fmt.Errorf("%w: callback state does not match", ErrAuthorizationFailed)
	}
	if reason := query.Get("error"); reason != "" {
		if reason == "access_denied" {
			return "", "", ErrConsentDeclined
		}
		if code := knownOAuthCode(reason); code != "" {
			return "", "", fmt.Errorf("%w: %s", ErrAuthorizationFailed, code)
		}
		return "", "", ErrAuthorizationFailed
	}
	code := query.Get("code")
	if code == "" || len(code) > maxCodeBytes || !headerSafe(code) {
		return "", "", fmt.Errorf("%w: callback has no usable code", ErrAuthorizationFailed)
	}
	issued := query.Get("client_id")
	switch {
	case a.clientID != "" && issued != "" && issued != a.clientID:
		return "", "", fmt.Errorf("%w: callback names another client ID", ErrAuthorizationFailed)
	case a.clientID != "":
		issued = a.clientID
	case issued == "":
		return "", "", fmt.Errorf("%w: registration incomplete, no client ID issued", ErrAuthorizationFailed)
	}
	if issued == registrationID || !clientIDPattern.MatchString(issued) {
		return "", "", fmt.Errorf("%w: callback client ID unusable", ErrAuthorizationFailed)
	}
	return code, issued, nil
}

// awaitCallback serves callbackPath on listener for one callback with the
// attempt's state, calls open once the listener is up, and closes the
// listener when that callback arrives, the timeout passes or ctx ends.
func (c *Client) awaitCallback(ctx context.Context, listener net.Listener, pending attempt, open func() error) (string, string, error) {
	type outcome struct {
		code, clientID string
		err            error
	}
	results := make(chan outcome, 1)
	var once sync.Once
	server := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != callbackPath || r.Method != http.MethodGet {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			// A request without this attempt's state, such as one another
			// page or program sent, is refused and leaves the attempt open.
			query := r.URL.Query()
			if !pending.sameState(query) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(pageFailed))
				return
			}
			handled := false
			once.Do(func() {
				handled = true
				code, clientID, err := pending.callback(query)
				if err != nil {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(pageFailed))
				} else {
					_, _ = w.Write([]byte(pageFinished))
				}
				results <- outcome{code, clientID, err}
			})
			if !handled {
				w.WriteHeader(http.StatusGone)
				_, _ = w.Write([]byte(pageFailed))
			}
		}),
	}
	go func() { _ = server.Serve(listener) }()
	defer func() {
		// Shutdown lets the browser receive the page before the listener closes.
		closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if server.Shutdown(closing) != nil {
			_ = server.Close()
		}
		_ = listener.Close()
	}()
	if err := open(); err != nil {
		return "", "", fmt.Errorf("%w: browser could not be opened", ErrAuthorizationFailed)
	}
	timer := time.NewTimer(callbackTimeout)
	defer timer.Stop()
	select {
	case result := <-results:
		return result.code, result.clientID, result.err
	case <-timer.C:
		return "", "", fmt.Errorf("%w: no callback within %s", ErrAuthorizationFailed, callbackTimeout)
	case <-ctx.Done():
		return "", "", ctx.Err()
	}
}

// tokenResponse is the token endpoint's answer to a code exchange or a
// refresh.
type tokenResponse struct {
	AccessToken       string          `json:"access_token"`
	RefreshToken      string          `json:"refresh_token"`
	IDToken           string          `json:"id_token"`
	TokenType         string          `json:"token_type"`
	ExpiresIn         int64           `json:"expires_in"`
	Scope             *string         `json:"scope"`
	EarliestRefreshAt json.RawMessage `json:"earliest_refresh_at"`
}

func parseTokenResponse(body []byte) (tokenResponse, error) {
	var response tokenResponse
	if json.Unmarshal(body, &response) != nil {
		return tokenResponse{}, fmt.Errorf("%w: unreadable token response", ErrProtocol)
	}
	if !validToken(response.AccessToken) || response.RefreshToken != "" && !validToken(response.RefreshToken) || !strings.EqualFold(response.TokenType, "Bearer") || response.ExpiresIn <= 0 || response.ExpiresIn > maxExpiresIn {
		return tokenResponse{}, fmt.Errorf("%w: incomplete token response", ErrProtocol)
	}
	return response, nil
}

// apply stores the response's tokens, expiry and granted scope in saved. A
// missing refresh token or scope keeps the earlier one.
func (r tokenResponse) apply(saved *record, now time.Time) {
	saved.AccessToken = r.AccessToken
	if r.RefreshToken != "" {
		saved.RefreshToken = r.RefreshToken
	}
	if r.Scope != nil {
		saved.Scopes = strings.Fields(*r.Scope)
	}
	saved.ExpiresAt = now.Add(time.Duration(r.ExpiresIn) * time.Second).UTC()
	saved.EarliestRefreshAt = parseInstant(r.EarliestRefreshAt)
}

// parseInstant reads earliest_refresh_at, whose format OpenAI does not
// document, as Unix seconds or RFC 3339. Anything else is ignored.
func parseInstant(raw json.RawMessage) time.Time {
	var seconds int64
	if json.Unmarshal(raw, &seconds) == nil && seconds > 0 {
		return time.Unix(seconds, 0).UTC()
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if at, err := time.Parse(time.RFC3339, text); err == nil {
			return at.UTC()
		}
	}
	return time.Time{}
}

// exchange trades the authorization code for tokens and verifies the ID
// token. It returns the record to save; nothing is written. When the tokens
// arrived but the ID token does not verify, the record holds them with the
// error, so that the caller can revoke them.
func (c *Client) exchange(ctx context.Context, discovered *endpoints, pending attempt, code, clientID string) (record, error) {
	status, body, err := c.postForm(ctx, discovered.token, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"code_verifier": {pending.verifier},
		"redirect_uri":  {pending.redirectURI},
		"resource":      {resource},
	})
	if err != nil {
		return record{}, err
	}
	if status != http.StatusOK {
		if errorCode(body) == "invalid_grant" {
			return record{}, fmt.Errorf("%w: code refused, sign in again", ErrAuthorizationFailed)
		}
		return record{}, statusError(status, body)
	}
	response, err := parseTokenResponse(body)
	if err != nil {
		return record{}, err
	}
	saved := record{Issuer: c.issuer, ClientID: clientID, IDToken: response.IDToken}
	response.apply(&saved, c.now())
	if !validToken(response.IDToken) {
		return saved, fmt.Errorf("%w: no ID token", ErrProtocol)
	}
	claims, err := c.verifyIDToken(ctx, discovered.jwks, response.IDToken, clientID, pending.nonce)
	if err != nil {
		return saved, err
	}
	saved.Subject, saved.Email = claims.Subject, claims.Email
	return saved, nil
}

// rotatedRefreshToken is the refresh token of a token answer that is usable
// on its own, or "".
func rotatedRefreshToken(body []byte) string {
	var answer struct {
		RefreshToken string `json:"refresh_token"`
	}
	if json.Unmarshal(body, &answer) != nil || !validToken(answer.RefreshToken) {
		return ""
	}
	return answer.RefreshToken
}

func validToken(token string) bool {
	return token != "" && len(token) <= maxTokenBytes && headerSafe(token)
}

// headerSafe reports whether value is printable ASCII without spaces.
func headerSafe(value string) bool {
	for index := 0; index < len(value); index++ {
		if value[index] < 0x21 || value[index] > 0x7e {
			return false
		}
	}
	return true
}
