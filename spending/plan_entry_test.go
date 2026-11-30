package spending

import (
	"context"
	"strings"
	"testing"
)

func testPlanEntry(t *testing.T, at string) Entry {
	t.Helper()
	return Entry{RecordedAt: utc(t, at), ReviewRunID: "local-plan", RuntimePolicyIdentity: testPolicy, Models: []string{"gpt-6.1-sol", "gpt-6-luna"}, RequestsSent: 2, UsageKnown: true, Plan: true, InputTokens: 12_000, OutputTokens: 900}
}

func TestPlanEntryRecordsTokensWithoutCost(t *testing.T) {
	encoded, err := EncodeEntry(testPlanEntry(t, "2026-11-13T10:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"contract":"open-trestle/usage-ledger-entry","schema_version":1,"recorded_at":"2026-11-13T10:00:00Z","review_run_id":"local-plan","runtime_policy_identity":"` + testPolicy + `","keys":[],"models":["gpt-6-luna","gpt-6.1-sol"],"requests_sent":2,"usage_known":true,"cost_micro_usd":0,"cost":"settled_usage","price_basis":"chatgpt_plan","input_tokens":12000,"output_tokens":900}` + "\n"
	if string(encoded) != want {
		t.Fatalf("plan entry encoding:\n%s\nwant\n%s", encoded, want)
	}
	validateSchema(t, "urn:open-trestle:schema:runtime:usage-ledger-entry:v1", encoded)
	parsed, err := ParseEntry(encoded)
	if err != nil || !parsed.Plan || parsed.InputTokens != 12_000 || parsed.OutputTokens != 900 || parsed.CostMicroUSD != 0 || len(parsed.Scopes) != 0 {
		t.Fatalf("round trip: %v %+v", err, parsed)
	}
	key := mustScope(t, "openrouter", "OPEN_TRESTLE_PROVIDER_OPENROUTER")
	for name, entry := range map[string]Entry{
		"plan with cost":  func() Entry { e := testPlanEntry(t, "2026-11-13T10:00:00Z"); e.CostMicroUSD = 1; return e }(),
		"plan with a key": func() Entry { e := testPlanEntry(t, "2026-11-13T10:00:00Z"); e.Scopes = []Scope{key}; return e }(),
		"keyed with tokens": func() Entry {
			e := testEntry(t, "2026-11-13T10:00:00Z", 10, true, key)
			e.OutputTokens = 1
			return e
		}(),
		"keyed without a key": testEntry(t, "2026-11-13T10:00:00Z", 10, true),
	} {
		if _, err := EncodeEntry(entry); err == nil {
			t.Errorf("%s was encoded", name)
		}
	}
	for name, edited := range map[string]string{
		"plan basis with a cost": strings.Replace(want, `"cost_micro_usd":0`, `"cost_micro_usd":5`, 1),
		"keyed basis":            strings.Replace(want, "chatgpt_plan", "route_max_price", 1),
	} {
		if _, err := ParseEntry([]byte(edited)); err == nil {
			t.Errorf("%s was parsed", name)
		}
	}
}

func TestPlanEntryRecordsReasoningTokens(t *testing.T) {
	entry := testPlanEntry(t, "2026-11-13T10:00:00Z")
	entry.ReasoningTokens = 600
	encoded, err := EncodeEntry(entry)
	if err != nil || !strings.HasSuffix(string(encoded), `"input_tokens":12000,"output_tokens":900,"reasoning_tokens":600}`+"\n") {
		t.Fatalf("encoding %s, %v", encoded, err)
	}
	validateSchema(t, "urn:open-trestle:schema:runtime:usage-ledger-entry:v1", encoded)
	if parsed, err := ParseEntry(encoded); err != nil || parsed.ReasoningTokens != 600 {
		t.Fatalf("round trip: %v %+v", err, parsed)
	}
	key := mustScope(t, "openrouter", "OPEN_TRESTLE_PROVIDER_OPENROUTER")
	keyed := testEntry(t, "2026-11-13T10:00:00Z", 10, true, key)
	keyed.ReasoningTokens = 1
	more := testPlanEntry(t, "2026-11-13T10:00:00Z")
	more.ReasoningTokens = more.OutputTokens + 1
	for name, entry := range map[string]Entry{"keyed with reasoning tokens": keyed, "more reasoning than output": more} {
		if _, err := EncodeEntry(entry); err == nil {
			t.Errorf("%s was encoded", name)
		}
	}
}

func TestPlanEntriesCountAgainstNoLimit(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	key := mustScope(t, "openrouter", "OPEN_TRESTLE_PROVIDER_OPENROUTER")
	limit, err := NewLimit(key, PeriodMonth, 10_000, DefaultAlertPercents, utc(t, "2026-11-01T00:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetLimit(ctx, limit); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []Entry{testPlanEntry(t, "2026-11-13T10:00:00Z"), testEntry(t, "2026-11-13T11:00:00Z", 4_000, true, key)} {
		if err := store.Append(ctx, entry); err != nil {
			t.Fatal(err)
		}
	}
	status, err := store.CurrentStatus(limit, utc(t, "2026-11-20T00:00:00Z"))
	if err != nil || status.Spend.MicroUSD != 4_000 || status.Spend.Entries != 1 || status.Reached() {
		t.Fatalf("status = %+v %v", status, err)
	}
	start, end := PeriodMonth.Bounds(utc(t, "2026-11-20T00:00:00Z"))
	entries, err := store.Entries(start, end)
	if err != nil || len(entries) != 2 || !entries[0].Plan || len(Scopes(entries)) != 1 {
		t.Fatalf("entries = %+v %v", entries, err)
	}
}
