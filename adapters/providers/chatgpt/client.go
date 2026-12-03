// Package chatgpt signs in with ChatGPT so that reviews can use a ChatGPT
// plan. It registers this host with OpenAI through a browser sign-in, keeps
// one owner-only credential record for each issued client ID, refreshes the
// access token under a file lock, and revokes the session on sign-out. It
// also lists the account's models and classifies the errors OpenAI documents
// for plan requests.
//
// Tokens appear only in the credential records, in requests to OpenAI, and in
// the authorization URL handed to the caller's browser opener. They are never
// part of an error.
package chatgpt

import (
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"
)

const (
	issuer         = "https://auth.openai.com"
	resource       = "https://api.openai.com/v1"
	registrationID = "dynamic_agent_client"
	agentName      = "Open Trestle"
	requestedScope = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
	// planScope is the granted scope that allows inference on the ChatGPT plan.
	planScope = "chatgpt.tokens.use.direct"

	requestTimeout   = 30 * time.Second
	maxResponseBytes = 1 << 20
	maxHeaderBytes   = 64 << 10
)

var (
	// ErrNoAccount is a client ID with no saved registration.
	ErrNoAccount = errors.New("no ChatGPT account saved for this client ID")
	// ErrSignInRequired is a saved account whose tokens were cleared by
	// sign-out or by a refresh token that can no longer be used.
	ErrSignInRequired = errors.New("ChatGPT sign-in required")
	// ErrPlanUsageDisabled is a sign-in without the chatgpt.tokens.use.direct
	// scope; signing in again with consent enables ChatGPT plan usage.
	ErrPlanUsageDisabled = errors.New("ChatGPT plan usage not enabled for this sign-in")
	// ErrConsentDeclined is a sign-in the user declined in the browser.
	ErrConsentDeclined = errors.New("ChatGPT sign-in declined")
	// ErrAuthorizationFailed is a sign-in whose callback or code exchange was
	// refused: wrong state, wrong or missing client ID, an error from the
	// authorization server, or a timeout.
	ErrAuthorizationFailed = errors.New("ChatGPT sign-in failed")
	// ErrInvalidIDToken is an ID token whose signature or claims do not verify.
	ErrInvalidIDToken = errors.New("ChatGPT ID token invalid")
	// ErrAccountMismatch is a sign-in that returned a different ChatGPT account
	// than the one being signed in again.
	ErrAccountMismatch = errors.New("ChatGPT sign-in returned a different account")
	// ErrClientConfiguration is an invalid_client answer from OpenAI.
	ErrClientConfiguration = errors.New("ChatGPT client registration rejected")
	// ErrTemporary is a network failure, a 5xx or a 429. Saved credentials are
	// kept.
	ErrTemporary = errors.New("ChatGPT sign-in service temporarily unavailable")
	// ErrProtocol is a response from OpenAI that does not follow the published
	// contract, including discovery that names another issuer or host.
	ErrProtocol = errors.New("unexpected response from ChatGPT sign-in service")
	// ErrUnavailable is a credential folder or file that is not private, not
	// owned by this account, or cannot be read or written.
	ErrUnavailable = errors.New("ChatGPT credential folder unavailable")
)

var clientIDPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]{1,256}$`)

// Client signs in, refreshes and signs out ChatGPT accounts whose records
// live in one credential folder.
type Client struct {
	dir    string
	issuer string
	// api is the OpenAI API base URL that lists models.
	api        string
	httpClient *http.Client
	now        func() time.Time
	retryDelay time.Duration

	discoveryMu sync.Mutex
	discovered  *endpoints
}

// NewClient names a credential folder by its absolute path. It touches
// nothing.
func NewClient(dir string) (*Client, error) {
	return NewClientWithTransport(dir, &http.Transport{
		DialContext:            (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:      true,
		IdleConnTimeout:        90 * time.Second,
		TLSHandshakeTimeout:    10 * time.Second,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		MaxResponseHeaderBytes: maxHeaderBytes,
	})
}

// NewClientWithTransport is NewClient with the transport that carries every
// request to OpenAI. Requests keep their timeout and never follow a
// redirect.
func NewClientWithTransport(dir string, transport http.RoundTripper) (*Client, error) {
	if dir == "" || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || len(dir) > 4096 || transport == nil {
		return nil, ErrUnavailable
	}
	return &Client{
		dir:        dir,
		issuer:     issuer,
		api:        resource,
		httpClient: &http.Client{Transport: transport, Timeout: requestTimeout, CheckRedirect: refuseRedirect},
		now:        time.Now,
		retryDelay: time.Second,
	}, nil
}

func refuseRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// Account is one saved ChatGPT registration, for display and selection.
type Account struct {
	// ClientID is the client ID OpenAI issued for this registration. It
	// selects the account in the other methods.
	ClientID string
	// Subject is the verified account identity from the ID token.
	Subject string
	// Email is the address from the ID token, for display only.
	Email string
	// SignedIn reports whether the record holds tokens.
	SignedIn bool
	// PlanUsage reports whether the granted scope allows ChatGPT plan usage.
	PlanUsage bool
}

// AccessToken is a bearer token for the OpenAI API. It prints redacted.
type AccessToken struct {
	value     string
	expiresAt time.Time
}

// Authorize sets the bearer token on request.
func (t AccessToken) Authorize(request *http.Request) error {
	if request == nil || t.value == "" {
		return ErrSignInRequired
	}
	request.Header.Set("Authorization", "Bearer "+t.value)
	return nil
}

// ExpiresAt is when the token stops being accepted.
func (t AccessToken) ExpiresAt() time.Time { return t.expiresAt }

func (t AccessToken) String() string   { return "ChatGPT access token" }
func (t AccessToken) GoString() string { return "chatgpt.AccessToken{<redacted>}" }

func hasScope(scopes []string, scope string) bool { return slices.Contains(scopes, scope) }

// sameHostHTTPS reports whether raw is an https URL on the issuer's host
// with no user information, query or fragment.
func sameHostHTTPS(raw string, issuerURL *url.URL) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host == issuerURL.Host && u.User == nil && u.RawQuery == "" && u.Fragment == "" && !u.ForceQuery
}
