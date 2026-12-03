package chatgpt

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// endpoints are the discovery values the sign-in uses, each checked to be an
// https URL on the issuer's host.
type endpoints struct {
	authorize string
	token     string
	revoke    string
	jwks      string
}

// discover fetches the OpenID configuration once per Client and refuses one
// whose issuer differs, whose endpoints leave the issuer's host, or that
// publishes no ID token algorithm this package verifies.
func (c *Client) discover(ctx context.Context) (*endpoints, error) {
	c.discoveryMu.Lock()
	defer c.discoveryMu.Unlock()
	if c.discovered != nil {
		return c.discovered, nil
	}
	issuerURL, err := url.Parse(c.issuer)
	if err != nil {
		return nil, ErrProtocol
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return nil, ErrProtocol
	}
	var document struct {
		Issuer        string   `json:"issuer"`
		Authorization string   `json:"authorization_endpoint"`
		Token         string   `json:"token_endpoint"`
		Revocation    string   `json:"revocation_endpoint"`
		JWKS          string   `json:"jwks_uri"`
		Algorithms    []string `json:"id_token_signing_alg_values_supported"`
	}
	if err := c.fetchJSON(request, &document); err != nil {
		return nil, err
	}
	for _, endpoint := range []string{document.Authorization, document.Token, document.Revocation, document.JWKS} {
		if !sameHostHTTPS(endpoint, issuerURL) {
			return nil, fmt.Errorf("%w: discovery names an endpoint outside %s", ErrProtocol, issuerURL.Host)
		}
	}
	if document.Issuer != c.issuer {
		return nil, fmt.Errorf("%w: discovery names another issuer", ErrProtocol)
	}
	if !slices.Contains(document.Algorithms, algorithmRS256) {
		return nil, fmt.Errorf("%w: discovery publishes no supported ID token algorithm", ErrProtocol)
	}
	c.discovered = &endpoints{authorize: document.Authorization, token: document.Token, revoke: document.Revocation, jwks: document.JWKS}
	return c.discovered, nil
}

// fetchJSON sends request and decodes a 200 JSON body into target.
func (c *Client) fetchJSON(request *http.Request, target any) error {
	response, err := c.httpClient.Do(request)
	if err != nil {
		if ctxErr := request.Context().Err(); ctxErr != nil {
			return ctxErr
		}
		return ErrTemporary
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return ErrTemporary
	}
	if response.StatusCode != http.StatusOK {
		return statusError(response.StatusCode, body)
	}
	if len(body) > maxResponseBytes || json.Unmarshal(body, target) != nil {
		return ErrProtocol
	}
	return nil
}

// postForm sends form to endpoint and returns the status and bounded body.
// A network failure is ErrTemporary.
func (c *Client) postForm(ctx context.Context, endpoint string, form url.Values) (int, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, ErrProtocol
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		return 0, nil, ErrTemporary
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return 0, nil, ErrTemporary
	}
	if len(body) > maxResponseBytes {
		return 0, nil, ErrProtocol
	}
	return response.StatusCode, body, nil
}

// oauthErrorCodes are the OAuth error codes, with terminalRefreshCodes, that
// an error message may name. Any other code is not repeated, whatever its
// form, because a server may reflect a value it was sent in place of a code.
var oauthErrorCodes = []string{"invalid_request", "invalid_client", "invalid_grant", "unauthorized_client", "unsupported_grant_type", "invalid_scope", "invalid_target", "access_denied", "unsupported_response_type", "server_error", "temporarily_unavailable", "unsupported_token_type", "invalid_token", "consent_required", "login_required", "interaction_required", "account_selection_required"}

// knownOAuthCode returns code when it is a known OAuth error code, and ""
// otherwise.
func knownOAuthCode(code string) string {
	if slices.Contains(oauthErrorCodes, code) || slices.Contains(terminalRefreshCodes, code) {
		return code
	}
	return ""
}

// errorCode reads a known OAuth error code from a body of the form
// {"error":"code"} or {"error":{"code":"code"}}. It returns "" for any other
// body or code, so that nothing else from the body reaches an error message.
func errorCode(body []byte) string {
	var envelope struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &envelope) != nil || len(envelope.Error) == 0 {
		return ""
	}
	var code string
	if json.Unmarshal(envelope.Error, &code) != nil {
		var nested struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(envelope.Error, &nested) != nil {
			return ""
		}
		code = nested.Code
	}
	return knownOAuthCode(code)
}

// terminalRefreshCodes are the refresh errors after which the refresh token
// can no longer be used.
var terminalRefreshCodes = []string{"invalid_grant", "invalid_refresh_token", "token_expired", "refresh_token_expired", "refresh_token_invalidated", "refresh_token_reused"}

// statusError classifies a non-200 answer. Terminal refresh codes are left
// to the refresh path, which alone may clear tokens.
func statusError(status int, body []byte) error {
	code := errorCode(body)
	switch {
	case code == "invalid_client":
		return ErrClientConfiguration
	case status == http.StatusTooManyRequests || status >= 500:
		return fmt.Errorf("%w: HTTP %d", ErrTemporary, status)
	case code != "":
		return fmt.Errorf("%w: HTTP %d %s", ErrProtocol, status, code)
	default:
		return fmt.Errorf("%w: HTTP %d", ErrProtocol, status)
	}
}
