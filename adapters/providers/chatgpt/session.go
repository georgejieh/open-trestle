package chatgpt

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/georgejieh/open-trestle/internal/fileauthority"
)

const (
	// refreshMargin is how long before expiry the access token is renewed.
	refreshMargin  = 5 * time.Minute
	revokeAttempts = 3
	// revokeTimeout bounds one attempt, so that a sign-out holds the folder
	// lock for less than lockWait.
	revokeTimeout = 10 * time.Second
)

// AccessToken returns the account's access token for ChatGPT plan usage,
// refreshing it first when it is near expiry. Refreshes are serialized
// across processes by the folder lock, and the rotated refresh token
// replaces the old one together with the access token, expiry and scope.
//
// A refresh token OpenAI no longer accepts clears the tokens and returns
// ErrSignInRequired; invalid_client returns ErrClientConfiguration. A
// temporary failure keeps the credentials and returns the current token
// while it is still valid, ErrTemporary after that.
func (c *Client) AccessToken(ctx context.Context, clientID string) (AccessToken, error) {
	pin, exists, err := c.prepare(false)
	if err != nil {
		return AccessToken{}, err
	}
	if !exists {
		return AccessToken{}, ErrNoAccount
	}
	lock, err := c.lock(ctx, pin)
	if err != nil {
		return AccessToken{}, err
	}
	defer lock.Close()
	saved, err := c.loadRecord(pin, clientID)
	if err != nil {
		return AccessToken{}, err
	}
	if err := usable(saved); err != nil {
		return AccessToken{}, err
	}
	now := c.now()
	current := AccessToken{value: saved.AccessToken, expiresAt: saved.ExpiresAt}
	if !refreshDue(saved, now) {
		return current, nil
	}
	if saved.RefreshToken == "" {
		if now.Before(saved.ExpiresAt) {
			return current, nil
		}
		return AccessToken{}, ErrSignInRequired
	}
	refreshed, err := c.refresh(ctx, pin, saved)
	if errors.Is(err, ErrTemporary) && now.Before(saved.ExpiresAt) {
		return current, nil
	}
	if err != nil {
		return AccessToken{}, err
	}
	if err := usable(refreshed); err != nil {
		return AccessToken{}, err
	}
	return AccessToken{value: refreshed.AccessToken, expiresAt: refreshed.ExpiresAt}, nil
}

func usable(saved record) error {
	if saved.AccessToken == "" {
		return ErrSignInRequired
	}
	if !hasScope(saved.Scopes, planScope) {
		return ErrPlanUsageDisabled
	}
	return nil
}

// refreshDue reports whether the access token has expired, or is within
// refreshMargin of expiry and past earliest_refresh_at when one was given.
func refreshDue(saved record, now time.Time) bool {
	if !now.Before(saved.ExpiresAt) {
		return true
	}
	return !now.Before(saved.ExpiresAt.Add(-refreshMargin)) && !now.Before(saved.EarliestRefreshAt)
}

// refresh renews saved's tokens and writes the result. The caller holds the
// folder lock. Once OpenAI has answered, the record is written even if ctx
// has ended, since the old refresh token may already be spent.
func (c *Client) refresh(ctx context.Context, pin *fileauthority.DirectoryPin, saved record) (record, error) {
	discovered, err := c.discover(ctx)
	if err != nil {
		return record{}, err
	}
	status, body, err := c.postForm(ctx, discovered.token, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {saved.ClientID},
		"refresh_token": {saved.RefreshToken},
		"resource":      {resource},
	})
	if err != nil {
		return record{}, err
	}
	if status != http.StatusOK {
		code := errorCode(body)
		if status == http.StatusTooManyRequests || status >= 500 || !slices.Contains(terminalRefreshCodes, code) {
			return record{}, statusError(status, body)
		}
		saved.clearTokens()
		if err := c.saveRecord(context.WithoutCancel(ctx), pin, saved); err != nil {
			return record{}, err
		}
		return record{}, fmt.Errorf("%w: %s", ErrSignInRequired, code)
	}
	response, err := parseTokenResponse(body)
	if err != nil {
		return record{}, err
	}
	response.apply(&saved, c.now())
	if err := c.saveRecord(context.WithoutCancel(ctx), pin, saved); err != nil {
		return record{}, err
	}
	return saved, nil
}

// SignOut revokes the account's refresh token, then clears its access,
// refresh and ID tokens. The account's client ID and this host's ID are
// kept for a later sign-in. revoked reports whether OpenAI confirmed the
// revocation; when it is false the tokens are still cleared, and the user
// should be told that remote revocation was not confirmed.
func (c *Client) SignOut(ctx context.Context, clientID string) (revoked bool, err error) {
	pin, exists, err := c.prepare(false)
	if err != nil {
		return false, err
	}
	if !exists {
		return false, ErrNoAccount
	}
	lock, err := c.lock(ctx, pin)
	if err != nil {
		return false, err
	}
	defer lock.Close()
	saved, err := c.loadRecord(pin, clientID)
	if err != nil {
		return false, err
	}
	if saved.RefreshToken != "" {
		revoked = c.revoke(ctx, saved)
	}
	saved.clearTokens()
	if err := c.saveRecord(context.WithoutCancel(ctx), pin, saved); err != nil {
		return false, err
	}
	return revoked, nil
}

// revoke posts the refresh token to the revocation endpoint, retrying with
// backoff after a network failure or a 5xx. It reports whether OpenAI
// answered 200.
func (c *Client) revoke(ctx context.Context, saved record) bool {
	discovered, err := c.discover(ctx)
	if err != nil {
		return false
	}
	form := url.Values{"token": {saved.RefreshToken}, "token_type_hint": {"refresh_token"}, "client_id": {saved.ClientID}}
	delay := c.retryDelay
	for attempt := 1; ; attempt++ {
		limited, cancel := context.WithTimeout(ctx, revokeTimeout)
		status, _, err := c.postForm(limited, discovered.revoke, form)
		cancel()
		if ctx.Err() != nil {
			return false
		}
		if err == nil && status == http.StatusOK {
			return true
		}
		retry := err != nil || status >= 500
		if !retry || attempt == revokeAttempts {
			return false
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
		delay *= 2
	}
}
