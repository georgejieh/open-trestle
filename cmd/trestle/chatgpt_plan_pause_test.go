package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
	"github.com/georgejieh/open-trestle/internal/fileauthority"
)

func TestChatGPTPauseWithoutResetLastsTenMinutesAndClaimsNoReset(t *testing.T) {
	setup := filepath.Join(t.TempDir(), "setup")
	if err := fileauthority.MkdirAllPrivate(setup); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	if err := writeChatGPTPause(ctx, setup, commandsTestClientID, 0, now); err != nil {
		t.Fatal(err)
	}
	pause, paused := readChatGPTPause(ctx, setup, now)
	if !paused || pause.ResetKnown || !pause.until().Equal(now.Add(10*time.Minute)) {
		t.Fatalf("pause without a reset time = %+v %v", pause, paused)
	}
	line := chatGPTPauseLine(pause)
	if !strings.Contains(line, "paused") || !strings.Contains(line, "next try is allowed") || strings.Contains(line, "resets") {
		t.Fatalf("pause line: %s", line)
	}
	if _, paused := readChatGPTPause(ctx, setup, now.Add(10*time.Minute)); paused {
		t.Fatal("the pause outlived ten minutes")
	}
}

func TestChatGPTUsageUnavailableWritesNoPause(t *testing.T) {
	setup := filepath.Join(t.TempDir(), "setup")
	if err := fileauthority.MkdirAllPrivate(setup); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	plan := &planReview{setup: setup, stderr: &stderr}
	credentials, err := newReviewCredentials(func(string) string { return "" }, setup)
	if err != nil {
		t.Fatal(err)
	}
	credentials.plan = plan
	keyStoreForTest(t)
	connection, err := credentials.ResolveChatGPTPlan(commandsTestClientID)
	if err != nil {
		t.Fatal(err)
	}
	connection.OnFailure(chatgpt.NewPlanError(chatgpt.FailureResponse, 200, "", "subscription_sharing_usage_unavailable", "", ""))
	plan.finish(context.Background())
	if _, paused := readChatGPTPause(context.Background(), setup, time.Now()); paused {
		t.Fatal("unavailable plan usage wrote a usage-limit pause")
	}
	if got := stderr.String(); !strings.Contains(got, chatGPTUsageUnavailableLine) || strings.Contains(got, chatGPTManageUsageLabel) {
		t.Fatalf("stderr = %q", got)
	}
	connection.OnFailure(chatgpt.NewPlanError(chatgpt.FailureAdmission, 429, "", "subscription_sharing_usage_limit_exceeded", "", ""))
	if _, paused := readChatGPTPause(context.Background(), setup, spendingNow()); !paused {
		t.Fatal("a usage limit wrote no pause")
	}
}
