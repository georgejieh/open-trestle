//go:build unix

package openai

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
	"github.com/georgejieh/open-trestle/internal/gateway"
)

// A pause that another client of the account wrote, as another member,
// review or process does, refuses the next request before it is sent.
func TestChatGPTPlanHonoursThePauseOfTheAccount(t *testing.T) {
	parent := t.TempDir()
	if err := os.Chmod(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(parent, "chatgpt")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	other, err := chatgpt.NewClient(dir)
	if err != nil {
		t.Fatal(err)
	}
	own, err := chatgpt.NewClient(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.PausePlan(context.Background(), "app_plan_test", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := ChatGPTPlanTokens(own, "app_plan_test").PlanToken(context.Background()); !errors.Is(err, chatgpt.ErrPlanPaused) {
		t.Fatalf("token of a paused account: %v", err)
	}
	// The dispatch refuses a credential failure as not dispatched.
	adapter, err := New(chatGPTPlanConfig(ChatGPTPlanTokens(own, "app_plan_test")))
	if err != nil {
		t.Fatal(err)
	}
	if credentials, class := adapter.credential(context.Background()); credentials != nil || class != gateway.RouteFailurePaymentRequired {
		t.Fatalf("paused account: class %s", class)
	}
}
