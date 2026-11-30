package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
	"github.com/georgejieh/open-trestle/spending"
)

// The terminal app's turn is the same one, and the kept turns of its home are
// safe to show.
func TestTerminalBackendDiscussesAFinding(t *testing.T) {
	checkout, dir, transport, record := reviewedChange(t)
	t.Chdir(checkout)
	resolved, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	backend := terminalBackend{checkout: resolved}
	request := reviewapp.DiscussionRequest{RecordID: record.ID, Finding: record.Review.Findings[0].Identity, Message: "Callers never pass zero.", Recheck: true}
	result := backend.Discuss(t.Context(), request)
	if result.Code != 0 || result.Turn == nil || !result.Turn.Recheck || result.Turn.Answer != remoteDiscussionAnswer || len(transport.payloads) != 3 {
		t.Fatalf("result %+v", result)
	}
	if _, err := appendDiscussionTurn(t.Context(), dir, record.ID, request.Finding, reviewapp.DiscussionTurn{Message: "a‮b", Answer: "c[31md", Verdict: "unclear"}); err != nil {
		t.Fatal(err)
	}
	turns := backend.Home(t.Context()).History[0].Discussions[0].Turns
	if len(turns) != 2 || turns[1].Message != "a?b" || turns[1].Answer != "c?[31md" {
		t.Fatalf("turns %+v", turns)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if result := backend.Discuss(canceled, request); result.Turn != nil || result.Code == 0 || result.Problem == "" || len(transport.payloads) != 3 {
		t.Fatalf("a stopped turn: %+v", result)
	}
}

// The home has the recorded spending of the setup's own keys, worked out as
// `trestle usage` does, and reads it without a request.
func TestHomeSpending(t *testing.T) {
	store := spendingTestStore(t)
	fake := useFakeKeyReport(t, http.StatusOK, fakeKeyReportBody)
	t.Setenv(usageOpenRouterKeyVariable, remoteTestKey)
	const second, weekly, other = "OPEN_TRESTLE_PROVIDER_SECOND", "OPEN_TRESTLE_PROVIDER_WEEKLY", "OPEN_TRESTLE_PROVIDER_OTHER"
	setup := initSetup{remote: true, provider: initProviderInfo{key: "openrouter"}, credentials: []string{usageOpenRouterKeyVariable}}
	scope := func(name string) spending.Scope {
		scope, err := spending.NewScope("openrouter", name)
		if err != nil {
			t.Fatal(err)
		}
		return scope
	}
	runs := 0
	spend := func(name string, at time.Time, micro uint64, known bool) {
		t.Helper()
		runs++
		entry := spending.Entry{RecordedAt: at, ReviewRunID: "local-" + string(rune('a'+runs)), RuntimePolicyIdentity: strings.Repeat("ab", 32), Scopes: []spending.Scope{scope(name)}, Models: []string{"vendor/model"}, RequestsSent: 2, UsageKnown: known, CostMicroUSD: micro}
		if err := store.Append(t.Context(), entry); err != nil {
			t.Fatal(err)
		}
	}
	limit := func(name string, period spending.Period, micro uint64) {
		t.Helper()
		limit, err := spending.NewLimit(scope(name), period, micro, []int{80, 100}, spendingTestNow)
		if err == nil {
			err = store.SetLimit(t.Context(), limit)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(want ...reviewapp.KeySpending) {
		t.Helper()
		if got := appSpending(setup); !reflect.DeepEqual(got, want) {
			t.Fatalf("spending\n%+v\nwant\n%+v", got, want)
		}
	}
	first := reviewapp.KeySpending{Label: usageOpenRouterKeyVariable + " (openrouter)", Period: "month", Spent: "$0.00", State: "optional", Next: "trestle usage set --credential-env " + usageOpenRouterKeyVariable + " --limit USD"}
	want(first)
	hour := spendingTestNow.Add(-time.Hour)
	spend(usageOpenRouterKeyVariable, hour, 3_931_000, true)
	spend(usageOpenRouterKeyVariable, spendingTestNow.AddDate(0, -1, 0), 50_000_000, true)
	spend(other, hour, 900_000, true)
	first.Spent = "$3.94"
	want(first)
	limit(usageOpenRouterKeyVariable, spending.PeriodMonth, 20_000_000)
	first.Limit, first.Percent, first.Alerts, first.State = "$20.00", 19, "80% and 100%", "ok"
	want(first)
	spend(usageOpenRouterKeyVariable, hour, 12_069_000, false)
	first.Spent, first.Percent, first.State, first.Unreported = "$16.00", 80, "attention", 1
	want(first)
	spend(usageOpenRouterKeyVariable, hour, 5_000_000, true)
	first.Spent, first.Percent, first.State = "$21.00", 105, "fail"
	want(first)
	// A week's limit counts the week, and a variable without a usual
	// provider needs the provider in the command.
	setup.credentials = append(setup.credentials, weekly, second)
	limit(weekly, spending.PeriodWeek, 2_000_000)
	spend(weekly, spendingTestNow.AddDate(0, 0, -7), 9_000_000, true)
	spend(weekly, hour, 1_000_000, true)
	set := "trestle usage set --credential-env "
	want(first,
		reviewapp.KeySpending{Label: weekly + " (openrouter)", Period: "week", Spent: "$1.00", Limit: "$2.00", Percent: 50, Alerts: "80% and 100%", State: "ok", Next: set + weekly + " --limit USD --provider openrouter"},
		reviewapp.KeySpending{Label: second + " (openrouter)", Period: "month", Spent: "$0.00", State: "optional", Next: set + second + " --limit USD --provider openrouter"},
	)
	if fake.requests != 0 {
		t.Fatalf("%d requests", fake.requests)
	}
	ledger := filepath.Join(store.Directory(), "ledger-2026-11.jsonl")
	if err := os.WriteFile(ledger, []byte("not a record\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, row := range appSpending(setup) {
		if row.State != "fail" || !strings.HasPrefix(row.Problem, "the usage folder cannot be used: ") || row.Next != "trestle usage" || row.Spent != "" {
			t.Fatalf("an unreadable ledger: %+v", row)
		}
	}
	for _, setup := range []initSetup{{provider: initProviderInfo{key: "local"}}, {remote: true, provider: initProviderInfo{key: ollamaSigninProvider}}} {
		if got := appSpending(setup); got != nil {
			t.Fatalf("a setup without a paid key: %+v", got)
		}
	}
}
