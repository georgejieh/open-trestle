package chatgpt

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A pause another process writes is seen by this one, for that account only.
func TestPlanPauseIsSharedAcrossProcesses(t *testing.T) {
	f := newFakeOpenAI(t)
	c := signedIn(t, f)
	if _, found, _, err := c.PlanPause(context.Background(), f.issuedID); err != nil || found {
		t.Fatalf("a pause before any usage limit: %v %v", found, err)
	}
	var output strings.Builder
	child := exec.Command(os.Args[0], pauseChildMode, c.dir, f.issuedID)
	child.Stderr = &output
	if err := child.Run(); err != nil {
		t.Fatalf("the other process: %v: %s", err, output.String())
	}
	pause, found, inForce, err := c.PlanPause(context.Background(), f.issuedID)
	if err != nil || !found || !inForce || !pause.ResetKnown || pause.Until.Sub(pause.PausedAt) != time.Hour {
		t.Fatalf("pause %+v found=%v in force=%v %v", pause, found, inForce, err)
	}
	requireOwnerOnly(t, filepath.Join(c.dir, pauseName(f.issuedID)))
	if _, found, _, err := c.PlanPause(context.Background(), "app_other"); err != nil || found {
		t.Fatalf("another account is paused: %v %v", found, err)
	}
	data, err := os.ReadFile(filepath.Join(c.dir, pauseName(f.issuedID)))
	if err != nil || strings.Contains(string(data), f.issuedID) {
		t.Fatalf("the pause names the client ID: %v", err)
	}
	f.requireNoSecret(t, string(data))
}

// A read never removes a pause; clearing one that ended reads it again under
// the lock, so a pause written in between stays.
func TestClearingAnEndedPauseKeepsAPauseWrittenSince(t *testing.T) {
	f := newFakeOpenAI(t)
	c := signedIn(t, f)
	start := time.Now().UTC().Truncate(time.Second)
	c.now = func() time.Time { return start }
	if _, err := c.PausePlan(context.Background(), f.issuedID, 0); err != nil {
		t.Fatal(err)
	}
	c.now = func() time.Time { return start.Add(PauseWithoutReset + time.Minute) }
	ended, found, inForce, err := c.PlanPause(context.Background(), f.issuedID)
	if err != nil || !found || inForce || ended.ResetKnown || !ended.Until.Equal(start.Add(PauseWithoutReset)) {
		t.Fatalf("an ended pause: %+v found=%v in force=%v %v", ended, found, inForce, err)
	}
	path := filepath.Join(c.dir, pauseName(f.issuedID))
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("a read removed the pause: %v", err)
	}
	// Another review reaches the limit after the ended pause was read.
	if _, err := c.PausePlan(context.Background(), f.issuedID, 0); err != nil {
		t.Fatal(err)
	}
	if err := c.ClearEndedPlanPause(context.Background(), f.issuedID); err != nil {
		t.Fatal(err)
	}
	if _, found, inForce, err := c.PlanPause(context.Background(), f.issuedID); err != nil || !found || !inForce {
		t.Fatalf("the new pause was removed: found=%v in force=%v %v", found, inForce, err)
	}
	c.now = func() time.Time { return start.Add(2*PauseWithoutReset + 2*time.Minute) }
	if err := c.ClearEndedPlanPause(context.Background(), f.issuedID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("an ended pause stays: %v", err)
	}
}

func TestSignInEndsThePause(t *testing.T) {
	f := newFakeOpenAI(t)
	c := signedIn(t, f)
	if _, err := c.PausePlan(context.Background(), f.issuedID, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := signIn(t, f, c, f.issuedID); err != nil {
		t.Fatal(err)
	}
	if _, found, _, err := c.PlanPause(context.Background(), f.issuedID); err != nil || found {
		t.Fatalf("a new sign-in kept the pause: %v %v", found, err)
	}
}
