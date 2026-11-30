package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/georgejieh/open-trestle/spending"
)

// The spending part of `trestle init`: one question, a monthly spending limit
// for the key (none is an answer), asked only for a remote provider that
// charges per token. The alert percentage is not asked: 80 unless
// --spending-alert gives another. It replaces the per-request cost question; the per-request bound
// is now computed (costLimit). The limit is saved only after the setup is
// saved, in the same usage folder `trestle usage` and every review read.

// initSpendingProvider is the provider ID a provider's routes use, or "" for
// a provider without an API key.
func initSpendingProvider(key string) string {
	switch key {
	case "openrouter", "ollama-cloud", "opencode-go":
		return key
	}
	return ""
}

// initChargesPerToken reports whether the chosen prices are not both zero.
func (w *initWizard) initChargesPerToken() bool {
	input, _ := strconv.ParseUint(w.a.inputPrice, 10, 64)
	output, _ := strconv.ParseUint(w.a.outputPrice, 10, 64)
	return input+output > 0
}

func initSpendingAmount(value string) (string, error) {
	if trimmed := strings.ToLower(strings.TrimSpace(value)); trimmed == "none" || trimmed == "" {
		return "", nil
	}
	micro, err := spending.ParseUSD(value)
	if err != nil || micro < 10_000 || micro > spending.MaxLimitMicroUSD {
		return "", errors.New("Type an amount in US dollars with at most two decimals, such as 10 or 25.50, or none.")
	}
	return strconv.FormatUint(micro, 10), nil
}

func initSpendingPercent(value string) (string, error) {
	percent, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(value), "%"))
	if err != nil || percent < 1 || percent > 100 {
		return "", errors.New("Type a whole percentage from 1 to 100.")
	}
	return strconv.Itoa(percent), nil
}

// initSpendingAlerts alerts at the chosen percentage and at the limit.
func initSpendingAlerts(percent int) []int {
	if percent >= 100 {
		return []int{100}
	}
	return []int{percent, 100}
}

// spendingScope is the key this setup's limit is for, or false for a setup
// without one.
func (w *initWizard) spendingScope() (spending.Scope, bool) {
	scope, err := spending.NewScope(initSpendingProvider(w.a.provider.key), w.a.credentialEnv)
	return scope, err == nil
}

// spendingLimit asks the monthly spending limit for the key. It shows
// OpenRouter's own figures first when the key variable is set, and keeps a
// limit the key already has.
func (w *initWizard) spendingLimit() error {
	a := &w.a
	_, limitGiven := w.flags["spending-limit"]
	_, alertGiven := w.flags["spending-alert"]
	scope, keyed := w.spendingScope()
	if !keyed || !w.initChargesPerToken() {
		if (limitGiven || alertGiven) && w.form == nil {
			return initStopf(initExitUsage, "--spending-limit and --spending-alert apply only to a remote provider with an API key that charges per token.")
		}
		return nil
	}
	if alertGiven && !limitGiven {
		return initStopf(initExitUsage, "--spending-alert needs --spending-limit.")
	}
	if limitGiven && w.form == nil {
		value, err := initSpendingAmount(w.flags["spending-limit"])
		if err != nil || value == "" {
			return initStopf(initExitUsage, "--spending-limit: give an amount in US dollars with at most two decimals, such as 10 or 25.50.")
		}
		a.spendingLimit, _ = strconv.ParseUint(value, 10, 64)
		a.spendingAlert = 80
		if alertGiven {
			percent, err := initSpendingPercent(w.flags["spending-alert"])
			if err != nil {
				return initStopf(initExitUsage, "--spending-alert: %v", err)
			}
			a.spendingAlert, _ = strconv.Atoi(percent)
		}
		return nil
	}
	store, err := usageStore()
	if err != nil {
		w.say("  Spending limits are not available: the usage folder cannot be found (set HOME or XDG_STATE_HOME).")
		return nil
	}
	if limit, found, err := store.Limit(scope); err == nil && found {
		a.spendingExisting = &limit
		if w.prompt != nil {
			w.say("\n  Spending limit: %s already has a %s, alerts at %s. trestle usage set changes it.", scope.CredentialEnvironment, limit.Describe(), spending.AlertList(limit.AlertPercents))
		}
		return nil
	}
	if !w.asks() {
		return nil
	}
	w.say("\n  Spending limit for this key. %s Type none for no limit.", initSpendingIntro)
	for _, line := range w.form.usage(func() []string { return usageProviderLines(w.ctx, scope) }) {
		w.tell("  ", strings.TrimSpace(line))
	}
	proposed := initSpendingDefault
	if a.spendingLimit != 0 {
		proposed = strings.TrimPrefix(spending.FormatUSD(a.spendingLimit), "$")
	}
	ask := initQuestion{flag: "spending-limit", question: "Spending limit for this key, USD per month", proposed: proposed, acceptProposal: true, validate: initSpendingAmount}
	value, err := w.answer(ask)
	if err != nil {
		return err
	}
	a.spendingLimit, _ = strconv.ParseUint(value, 10, 64)
	a.spendingAlert = 80
	if standard, _ := initSpendingAmount(initSpendingDefault); value == standard {
		w.say("  Using the default limit of %s a month. To change it later:", spending.FormatUSD(a.spendingLimit))
		w.sayVerbatim("    trestle usage set --credential-env " + scope.CredentialEnvironment + " --limit USD")
	}
	return nil
}

// initSpendingIntro says what a spending limit does.
const initSpendingIntro = "Open Trestle adds up the most each review could have cost. It warns you when the month's total reaches 80% of the limit, and it starts no new review once the total reaches the limit. The total is an estimate at the highest prices saved with the setup, not a bill. Open Trestle cannot see other tools that use this key, or price changes, so set a limit with your provider too if you need a firm cap."

// initSpendingDefault is the monthly limit Enter accepts.
const initSpendingDefault = "20"

// spendingRow is the summary panel's spending line, or false when the setup
// has no key that charges per token.
func (w *initWizard) spendingRow() (string, bool) {
	if _, keyed := w.spendingScope(); !keyed || !w.initChargesPerToken() {
		return "", false
	}
	// The Key row names the variable the limit is for.
	switch {
	case w.a.spendingLimit != 0:
		return fmt.Sprintf("%s a month for this key · alerts at %s", spending.FormatUSD(w.a.spendingLimit), spending.AlertList(initSpendingAlerts(w.a.spendingAlert))), true
	case w.a.spendingExisting != nil:
		return fmt.Sprintf("%s (set earlier) · alerts at %s", w.a.spendingExisting.Describe(), spending.AlertList(w.a.spendingExisting.AlertPercents)), true
	}
	return "no limit (optional; trestle usage set adds one)", true
}

// saveSpendingLimit writes the chosen limit once the setup is saved. A
// failure is reported with the command that sets it later; the setup stays
// saved.
func (w *initWizard) saveSpendingLimit() {
	text, command, err := w.storeSpendingLimit()
	switch {
	case err != nil:
		w.say("  %s %s Set it later with:", w.bad, text)
		w.sayVerbatim("    " + command)
	case text != "":
		w.say("  %s %s", w.ok, text)
		w.hint("    " + spending.Note)
	}
}

// storeSpendingLimit writes the chosen limit, if there is one, and says what
// it saved, or why it did not with the command that sets it later.
func (w *initWizard) storeSpendingLimit() (text, command string, err error) {
	scope, keyed := w.spendingScope()
	if !keyed || w.a.spendingLimit == 0 {
		return "", "", nil
	}
	command = fmt.Sprintf("trestle usage set --credential-env %s --limit %s --alert %s", scope.CredentialEnvironment, strings.TrimPrefix(spending.FormatUSD(w.a.spendingLimit), "$"), strings.Trim(strings.ReplaceAll(fmt.Sprint(initSpendingAlerts(w.a.spendingAlert)), " ", ","), "[]"))
	limit, err := spending.NewLimit(scope, spending.PeriodMonth, w.a.spendingLimit, initSpendingAlerts(w.a.spendingAlert), spendingNow())
	store, storeErr := usageStore()
	if err == nil && storeErr == nil {
		err = store.SetLimit(w.ctx, limit)
	} else if err == nil {
		err = storeErr
	}
	if err != nil {
		return fmt.Sprintf("The spending limit could not be saved (%v).", err), command, err
	}
	return fmt.Sprintf("Saved a %s for %s, alerts at %s.", limit.Describe(), scope.CredentialEnvironment, spending.AlertList(limit.AlertPercents)), "", nil
}

// spendingStatus shows a saved setup's keys as `trestle usage` does.
func (w *initWizard) spendingStatus(setup initSetup) {
	provider := initSpendingProvider(setup.provider.key)
	if !setup.remote || provider == "" {
		return
	}
	store, err := usageStore()
	if err != nil {
		return
	}
	shown := false
	for _, name := range setup.credentials {
		scope, err := spending.NewScope(provider, name)
		if err != nil {
			continue
		}
		limit, found, err := store.Limit(scope)
		if err != nil {
			continue
		}
		if !found {
			w.say("  Spending: no limit for %s (trestle usage set adds one).", name)
			continue
		}
		status, err := store.CurrentStatus(limit, spendingNow())
		if err != nil {
			continue
		}
		w.say("  Spending: %s.", status.Summary())
		shown = true
		if providerKeyStatus(name).available() {
			for _, line := range usageProviderLines(w.ctx, scope) {
				w.say("  %s", strings.TrimSpace(line))
			}
		}
	}
	if shown {
		w.hint("  " + spending.Note)
	}
}
