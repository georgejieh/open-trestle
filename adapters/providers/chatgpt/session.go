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
	// revokeTimeout bounds one attempt. With discovery done before the lock
	// is taken, a sign-out holds the folder lock for less than lockWait.
	revokeTimeout = 10 * time.Second
)

// AccessToken returns the account's access token for ChatGPT plan usage,
// refreshing it first when it is near expiry. Refreshes are serialized
// across processes by the folder lock, and the rotated refresh token
// replaces the old one together with the access token, expiry and scope.
// Discovery runs before the lock is taken, once for each Client, so that the
// lock is held for the refresh request only; its failure matters only when a
// refresh is due.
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
	discovered, discoverErr := c.discover(ctx)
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
	renewed, err := record{}, discoverErr
	if err == nil {
		renewed, err = c.refresh(ctx, pin, discovered, saved)
	}
	if errors.Is(err, ErrTemporary) && now.Before(saved.ExpiresAt) {
		return current, nil
	}
	if err != nil {
		return AccessToken{}, err
	}
	if err := usable(renewed); err != nil {
		return AccessToken{}, err
	}
	return AccessToken{value: renewed.AccessToken, expiresAt: renewed.ExpiresAt}, nil
}

// SavedToken reports, from the saved record alone, until when the account's
// access token is valid: ErrSignInRequired or ErrPlanUsageDisabled when the
// account may not use the plan. It sends nothing and does not renew the
// token; AccessToken does.
func (c *Client) SavedToken(ctx context.Context, clientID string) (time.Time, error) {
	saved, err := c.lockedRecord(ctx, clientID)
	if err != nil {
		return time.Time{}, err
	}
	if err := usable(saved); err != nil {
		return time.Time{}, err
	}
	return saved.ExpiresAt, nil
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
// has ended, since the old refresh token may already be spent; an answer that
// cannot be used whole still replaces the refresh token when it carries a
// usable one.
func (c *Client) refresh(ctx context.Context, pin *fileauthority.DirectoryPin, discovered *endpoints, saved record) (record, error) {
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
		if rotated := rotatedRefreshToken(body); rotated != "" && rotated != saved.RefreshToken {
			saved.RefreshToken = rotated
			if err := c.saveRecord(context.WithoutCancel(ctx), pin, saved); err != nil {
				return record{}, err
			}
		}
		return record{}, err
	}
	response.apply(&saved, c.now())
	if err := c.saveRecord(context.WithoutCancel(ctx), pin, saved); err != nil {
		return record{}, err
	}
	return saved, nil
}

// SignOut revokes the account's refresh token, or its access token when it
// has no refresh token, then clears its access, refresh and ID tokens. The
// account's client ID and this host's ID are kept for a later sign-in.
// revoked reports whether OpenAI confirmed the revocation; when it is false
// the tokens are still cleared, and the user should be told that remote
// revocation was not confirmed. Discovery runs before the folder lock is
// taken, so that the lock is held for the revocation only.
func (c *Client) SignOut(ctx context.Context, clientID string) (revoked bool, err error) {
	pin, exists, err := c.prepare(false)
	if err != nil {
		return false, err
	}
	if !exists {
		return false, ErrNoAccount
	}
	discovered, discoverErr := c.discover(ctx)
	lock, err := c.lock(ctx, pin)
	if err != nil {
		return false, err
	}
	defer lock.Close()
	saved, err := c.loadRecord(pin, clientID)
	if err != nil {
		return false, err
	}
	token, hint := saved.RefreshToken, "refresh_token"
	if token == "" {
		token, hint = saved.AccessToken, "access_token"
	}
	if token != "" && discoverErr == nil {
		revoked = c.revoke(ctx, discovered, saved.ClientID, token, hint)
	}
	saved.clearTokens()
	if err := c.saveRecord(context.WithoutCancel(ctx), pin, saved); err != nil {
		return false, err
	}
	return revoked, nil
}

// revoke posts token, of the kind hint names, to the revocation endpoint,
// retrying with backoff after a network failure or a 5xx. It reports whether
// OpenAI answered 200.
func (c *Client) revoke(ctx context.Context, discovered *endpoints, clientID, token, hint string) bool {
	form := url.Values{"token": {token}, "token_type_hint": {hint}, "client_id": {clientID}}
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
