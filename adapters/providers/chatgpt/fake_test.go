package chatgpt

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// Every token, code and key below is synthetic.
const canary = "CANARY7f3a"

// testKey is shared so that tests do not each generate an RSA key.
var testKey = sync.OnceValue(func() *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return key
})

// fakeOpenAI serves discovery, JWKS, token and revocation endpoints, and
// plays the browser for the authorize step.
type fakeOpenAI struct {
	server *httptest.Server
	kid    string

	mu           sync.Mutex
	issuedID     string
	subject      string
	email        string
	scope        string
	refreshToken string
	generation   int
	codes        map[string]url.Values
	secrets      []string
	authorize    []url.Values
	tokenForms   []url.Values
	revokeForms  []url.Values
	pages        []string
	refreshDelay time.Duration
	// discovery edits the discovery document before it is served.
	discovery func(map[string]any)
	// callback edits the browser's callback query.
	callback func(url.Values)
	// idClaims edits the ID token claims of a code exchange.
	idClaims func(map[string]any)
	// token answers the token endpoint in place of the fake's own logic.
	token func(form url.Values) (int, string)
	// revokeStatus is the status of each revocation request in turn; 200
	// after it runs out.
	revokeStatus []int
	onRevoke     func()
	// onJWKS runs when the JWKS is served.
	onJWKS func()
	// models answers the model list in place of an empty one.
	models http.HandlerFunc
}

func newFakeOpenAI(t *testing.T) *fakeOpenAI {
	t.Helper()
	f := &fakeOpenAI{kid: "key-1", issuedID: "app_issued123", subject: "user-abc", email: "someone@example.com", scope: requestedScope, codes: map[string]url.Values{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", f.serveDiscovery)
	mux.HandleFunc("GET /.well-known/jwks.json", f.serveJWKS)
	mux.HandleFunc("POST /api/accounts/oauth/token", f.serveToken)
	mux.HandleFunc("POST /api/accounts/oauth/revoke", f.serveRevoke)
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		if f.models == nil {
			_, _ = io.WriteString(w, `{"models":[]}`)
			return
		}
		f.models(w, r)
	})
	f.server = httptest.NewTLSServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

// client returns a Client for a new folder that trusts the fake.
func (f *fakeOpenAI) client(t *testing.T) *Client {
	t.Helper()
	return f.clientFor(t, testFolder(t))
}

func (f *fakeOpenAI) clientFor(t *testing.T, dir string) *Client {
	t.Helper()
	c, err := NewClient(dir)
	if err != nil {
		t.Fatal(err)
	}
	httpClient := f.server.Client()
	httpClient.CheckRedirect = refuseRedirect
	httpClient.Timeout = 10 * time.Second
	c.issuer, c.api, c.httpClient, c.retryDelay = f.server.URL, f.server.URL+"/v1", httpClient, time.Millisecond
	return c
}

func (f *fakeOpenAI) serveDiscovery(w http.ResponseWriter, _ *http.Request) {
	base := f.server.URL
	document := map[string]any{
		"issuer":                                base,
		"authorization_endpoint":                base + "/api/accounts/authorize",
		"token_endpoint":                        base + "/api/accounts/oauth/token",
		"revocation_endpoint":                   base + "/api/accounts/oauth/revoke",
		"jwks_uri":                              base + "/.well-known/jwks.json",
		"id_token_signing_alg_values_supported": []string{"RS256"},
	}
	if f.discovery != nil {
		f.discovery(document)
	}
	_ = json.NewEncoder(w).Encode(document)
}

func (f *fakeOpenAI) serveJWKS(w http.ResponseWriter, _ *http.Request) {
	f.mu.Lock()
	hook := f.onJWKS
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	public := testKey().PublicKey
	_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "kid": f.kid, "use": "sig", "alg": "RS256",
		"n": base64.RawURLEncoding.EncodeToString(public.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(public.E)).Bytes()),
	}}})
}

// secret records an issued value so that tests can check it never leaks.
func (f *fakeOpenAI) secret(value string) string {
	f.secrets = append(f.secrets, value)
	return value
}

func (f *fakeOpenAI) serveToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.tokenForms = append(f.tokenForms, r.PostForm)
	override, delay := f.token, f.refreshDelay
	f.mu.Unlock()
	if override != nil {
		status, body := override(r.PostForm)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
		return
	}
	if r.PostForm.Get("grant_type") == "refresh_token" {
		time.Sleep(delay)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	answer := map[string]any{"token_type": "Bearer", "expires_in": 3600, "scope": f.scope}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		pending, ok := f.codes[r.PostForm.Get("code")]
		challenge := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || pending.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(challenge[:]) || pending.Get("redirect_uri") != r.PostForm.Get("redirect_uri") || r.PostForm.Get("client_id") != f.issuedID || r.PostForm.Get("resource") != resource {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
		delete(f.codes, r.PostForm.Get("code"))
		claims := map[string]any{"iss": f.server.URL, "aud": f.issuedID, "sub": f.subject, "email": f.email, "exp": time.Now().Add(time.Hour).Unix(), "nonce": pending.Get("nonce")}
		if f.idClaims != nil {
			f.idClaims(claims)
		}
		answer["id_token"] = f.secret(mint(f.kid, "RS256", claims))
	case "refresh_token":
		if r.PostForm.Get("refresh_token") != f.refreshToken || r.PostForm.Get("client_id") != f.issuedID || r.PostForm.Has("scope") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"refresh_token_reused"}`)
			return
		}
	default:
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	f.generation++
	f.refreshToken = f.secret(fmt.Sprintf("refresh-%d-%s", f.generation, canary))
	answer["access_token"] = f.secret(fmt.Sprintf("access-%d-%s", f.generation, canary))
	answer["refresh_token"] = f.refreshToken
	_ = json.NewEncoder(w).Encode(answer)
}

func (f *fakeOpenAI) serveRevoke(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.revokeForms = append(f.revokeForms, r.PostForm)
	status := http.StatusOK
	if len(f.revokeStatus) > 0 {
		status, f.revokeStatus = f.revokeStatus[0], f.revokeStatus[1:]
	}
	hook := f.onRevoke
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	w.WriteHeader(status)
}

// browser follows the authorization URL the way a browser would after the
// user consents, and calls the loopback callback.
func (f *fakeOpenAI) browser(authorizationURL string) error {
	parsed, err := url.Parse(authorizationURL)
	if err != nil {
		return err
	}
	query := parsed.Query()
	f.mu.Lock()
	f.authorize = append(f.authorize, query)
	code := f.secret(fmt.Sprintf("code-%d-%s", len(f.authorize), canary))
	f.codes[code] = query
	callback := url.Values{"code": {code}, "state": {query.Get("state")}, "scope": {f.scope}}
	if query.Get("client_id") == registrationID {
		callback.Set("client_id", f.issuedID)
	}
	edit := f.callback
	f.mu.Unlock()
	if edit != nil {
		edit(callback)
	}
	response, err := http.Get(query.Get("redirect_uri") + "?" + callback.Encode())
	if err != nil {
		return err
	}
	defer response.Body.Close()
	page, _ := io.ReadAll(response.Body)
	f.mu.Lock()
	f.pages = append(f.pages, string(page))
	f.mu.Unlock()
	return nil
}

// mint signs claims as a compact JWS with the test key.
func mint(kid, alg string, claims map[string]any) string {
	header, _ := json.Marshal(map[string]string{"alg": alg, "kid": kid, "typ": "JWT"})
	payload, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(input))
	signature, err := rsa.SignPKCS1v15(rand.Reader, testKey(), crypto.SHA256, digest[:])
	if err != nil {
		panic(err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(signature)
}

// requireNoSecret fails when text holds the canary or any value the fake
// issued.
func (f *fakeOpenAI) requireNoSecret(t *testing.T, text string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.Contains(text, canary) {
		t.Fatalf("output holds the canary: %q", text)
	}
	for _, value := range f.secrets {
		if strings.Contains(text, value) {
			t.Fatalf("output holds an issued token: %q", text)
		}
	}
}
