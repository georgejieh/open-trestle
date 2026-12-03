package chatgpt

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/georgejieh/open-trestle/internal/fileauthority"
)

// A usage-limit pause stops one account's plan requests until a time: after
// the seconds the refusal's Retry-After header named, or PauseWithoutReset
// after the refusal when it had none. The refusal carries no reset time. The
// pause is kept owner-only beside the account's record, so every review,
// setup and process that uses the account honours it, and a new sign-in of
// the account ends it.

const (
	pauseContract = "open-trestle/chatgpt-plan-pause"
	maxPauseBytes = 4096
	// PauseWithoutReset is how long a pause lasts when the refusal has no
	// Retry-After header, a wait of this package's choosing. It is when the
	// next try is allowed, not when the limit resets.
	PauseWithoutReset = 10 * time.Minute
	// maxPause bounds a Retry-After.
	maxPause = 31 * 24 * time.Hour
)

// ErrPlanPaused is a plan request refused before it was sent, because the
// account's usage-limit pause is in force.
var ErrPlanPaused = errors.New("ChatGPT plan usage limit reached; plan requests are paused")

// Pause is a usage-limit pause: no plan request of the account is sent before
// Until. ResetKnown reports whether the refusal's Retry-After set that time.
type Pause struct {
	PausedAt, Until time.Time
	ResetKnown      bool
}

// pauseFile is a pause as saved. Account is the account's key, the one its
// record's name carries; no token or client ID is in it.
type pauseFile struct {
	Contract   string `json:"contract"`
	Version    int    `json:"schema_version"`
	Account    string `json:"account"`
	PausedAt   string `json:"paused_at"`
	Until      string `json:"until"`
	ResetKnown bool   `json:"reset_known"`
}

// accountKey keys the files of clientID's account in the folder.
func accountKey(clientID string) string {
	sum := sha256.Sum256([]byte(clientID))
	return hex.EncodeToString(sum[:16])
}

func pauseName(clientID string) string { return "pause-" + accountKey(clientID) + ".json" }

// PausePlan pauses the plan requests of clientID's account after a
// usage-limit answer: until retryAfter from now, or PauseWithoutReset from
// now when retryAfter is zero. It replaces an earlier pause.
func (c *Client) PausePlan(ctx context.Context, clientID string, retryAfter time.Duration) (Pause, error) {
	if !clientIDPattern.MatchString(clientID) {
		return Pause{}, ErrNoAccount
	}
	pin, exists, err := c.prepare(false)
	if err != nil {
		return Pause{}, err
	}
	if !exists {
		return Pause{}, ErrNoAccount
	}
	lock, err := c.lock(ctx, pin)
	if err != nil {
		return Pause{}, err
	}
	defer lock.Close()
	now := c.now().UTC().Truncate(time.Second)
	pause := Pause{PausedAt: now, Until: now.Add(PauseWithoutReset)}
	if retryAfter > 0 {
		pause.Until, pause.ResetKnown = now.Add(min(retryAfter, maxPause)).Truncate(time.Second), true
		if !pause.Until.After(now) {
			pause.Until = now.Add(time.Second)
		}
	}
	encoded, err := json.Marshal(pauseFile{Contract: pauseContract, Version: 1, Account: accountKey(clientID), PausedAt: pause.PausedAt.Format(time.RFC3339), Until: pause.Until.Format(time.RFC3339), ResetKnown: pause.ResetKnown})
	if err != nil {
		return Pause{}, ErrUnavailable
	}
	if err := c.replace(context.WithoutCancel(ctx), pin, pauseName(clientID), append(encoded, '\n'), maxPauseBytes); err != nil {
		return Pause{}, err
	}
	return pause, nil
}

// PlanPause returns the pause of clientID's account, and whether it is in
// force now. found is false when there is none. A pause that has ended is
// returned with inForce false and stays on disk: a read never removes it.
func (c *Client) PlanPause(ctx context.Context, clientID string) (pause Pause, found, inForce bool, err error) {
	if !clientIDPattern.MatchString(clientID) {
		return Pause{}, false, false, ErrNoAccount
	}
	pin, exists, err := c.prepare(false)
	if err != nil || !exists {
		return Pause{}, false, false, err
	}
	lock, err := c.lock(ctx, pin)
	if err != nil {
		return Pause{}, false, false, err
	}
	defer lock.Close()
	pause, found, err = c.readPause(pin, clientID)
	if err != nil || !found {
		return Pause{}, false, false, err
	}
	return pause, true, c.now().Before(pause.Until), nil
}

// ClearEndedPlanPause removes the pause of clientID's account when the pause
// on disk, read again under the folder lock, has ended. A pause written since
// it was last read stays.
func (c *Client) ClearEndedPlanPause(ctx context.Context, clientID string) error {
	if !clientIDPattern.MatchString(clientID) {
		return ErrNoAccount
	}
	pin, exists, err := c.prepare(false)
	if err != nil || !exists {
		return err
	}
	lock, err := c.lock(ctx, pin)
	if err != nil {
		return err
	}
	defer lock.Close()
	return c.removePause(ctx, pin, clientID, func(pause Pause) bool { return !c.now().Before(pause.Until) })
}

// removePause removes the pause of clientID's account when ended accepts the
// pause on disk. The caller holds the folder lock.
func (c *Client) removePause(ctx context.Context, pin *fileauthority.DirectoryPin, clientID string, ended func(Pause) bool) error {
	path := filepath.Join(c.dir, pauseName(clientID))
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if pin.Recheck() != nil {
		return ErrUnavailable
	}
	err := fileauthority.RemoveValidatedProtectedFile(context.WithoutCancel(ctx), path, maxPauseBytes, func(content []byte) error {
		pause, err := parsePause(content, clientID)
		if err != nil {
			return err
		}
		if !ended(pause) {
			return errPauseInForce
		}
		return nil
	})
	if err != nil && !errors.Is(err, fileauthority.ErrProtectedRemoveRefused) {
		return fmt.Errorf("%w: %s cannot be removed", ErrUnavailable, pauseName(clientID))
	}
	return nil
}

// errPauseInForce refuses to remove a pause that is still in force.
var errPauseInForce = errors.New("the pause is in force")

// readPause reads the pause of clientID's account. The caller holds the
// folder lock.
func (c *Client) readPause(pin *fileauthority.DirectoryPin, clientID string) (Pause, bool, error) {
	content, found, err := c.read(pin, pauseName(clientID), maxPauseBytes)
	if err != nil || !found {
		return Pause{}, found, err
	}
	pause, err := parsePause(content, clientID)
	if err != nil {
		return Pause{}, false, err
	}
	return pause, true, nil
}

// parsePause reads a saved pause of clientID's account, refusing one of
// another account, of another form or longer than maxPause.
func parsePause(content []byte, clientID string) (Pause, error) {
	var saved pauseFile
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&saved) != nil || decoder.Decode(&struct{}{}) != io.EOF || saved.Contract != pauseContract || saved.Version != 1 || saved.Account != accountKey(clientID) {
		return Pause{}, fmt.Errorf("%w: %s is not a ChatGPT plan pause", ErrUnavailable, pauseName(clientID))
	}
	paused, err := time.Parse(time.RFC3339, saved.PausedAt)
	until, untilErr := time.Parse(time.RFC3339, saved.Until)
	if err != nil || untilErr != nil || !until.After(paused) || until.Sub(paused) > maxPause {
		return Pause{}, fmt.Errorf("%w: %s is not a ChatGPT plan pause", ErrUnavailable, pauseName(clientID))
	}
	return Pause{PausedAt: paused.UTC(), Until: until.UTC(), ResetKnown: saved.ResetKnown}, nil
}
