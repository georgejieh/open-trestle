package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/georgejieh/open-trestle/internal/fileauthority"
	"github.com/georgejieh/open-trestle/localreview"
	"github.com/georgejieh/open-trestle/runtimeconfig"
	setupcore "github.com/georgejieh/open-trestle/setup"
	"github.com/georgejieh/open-trestle/spending"
)

// initSetup describes a saved bootstrap directory in the terms the wizard shows.
type initSetup struct {
	remote                             bool
	provider                           initProviderInfo
	owner                              string
	credentials                        []string
	endpoints                          []string
	generationModel, verificationModel string
	// windowed is a setup whose privacy declaration has a review window.
	windowed bool
	// retention is the OpenRouter data-retention requirement, or "".
	retention string
	// chatGPTAccount is the client ID of the ChatGPT account a setup on the
	// ChatGPT plan uses, or "".
	chatGPTAccount string
}

type initOutcome struct {
	code    int
	ready   bool
	rows    []initCheckRow
	summary string
}

// initCheckRow is one line of the setup checks: its state, as mark names it,
// and the notes under it.
type initCheckRow struct {
	state, label string
	notes        []initCheckNote
}

// initCheckNote is a hint, or a command to run.
type initCheckNote struct {
	text    string
	command bool
}

func (r *initCheckRow) hint(text string) { r.notes = append(r.notes, initCheckNote{text: text}) }

func (r *initCheckRow) command(text string) {
	r.notes = append(r.notes, initCheckNote{text: text, command: true})
}

// sayChecks prints the lines of the setup checks.
func (w *initWizard) sayChecks(rows []initCheckRow) {
	for _, row := range rows {
		w.say("    %s %s", w.mark(row.state), row.label)
		for _, note := range row.notes {
			if note.command {
				w.sayVerbatim("          " + note.text)
			} else {
				w.hint("        " + note.text)
			}
		}
	}
}

// initOtherFolder sets up in another folder, which the page cannot pick.
var initOtherFolder = []string{"trestle init --directory NEW_FOLDER"}

func initCannotCreate(dir string) error {
	problem := "could not create " + initDisplayPath(dir) + "."
	return &initStop{code: initExitRefused, message: problem + " Pass --directory with a folder you can write.", reason: problem + " Make its parent folder writable and save again, or use another folder from a terminal:", commands: initOtherFolder}
}

// initFolderStop refuses a setup folder: flag names another one in a
// terminal, and page says what to do before checking again.
func initFolderStop(code int, problem, flag, page string, commands ...string) error {
	return &initStop{code: code, message: problem + " " + flag, reason: problem + " " + page + " and check again, or use another folder from a terminal:", commands: append(commands, initOtherFolder...)}
}

// existingSetup reports whether the chosen directory already holds a finished
// setup. A folder with other content is never reused or cleaned up.
func (w *initWizard) existingSetup() (bool, error) {
	dir := w.a.directory
	if dir == "" {
		return false, nil
	}
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil || !info.IsDir() {
		return false, initFolderStop(initExitUsage, initDisplayPath(dir)+" exists but is not a folder.", "Pass --directory with another path.", "Move it away")
	}
	if _, err := os.Lstat(filepath.Join(dir, "bootstrap.json")); err == nil {
		return true, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, initFolderStop(initExitRefused, "cannot read "+initDisplayPath(dir)+".", "Pass --directory with a folder you own.", "Make it readable")
	}
	if len(entries) != 0 {
		return false, initFolderStop(initExitRefused, initDisplayPath(dir)+" already contains files but no finished Open Trestle setup (an earlier setup may have stopped part-way). Nothing was changed.", "Keep or inspect those files, then pass --directory with a new, empty folder.", "Inspect those files, move the folder away")
	}
	if !fileauthority.PrivateDirectory(dir, info) {
		if runtime.GOOS == "windows" {
			return false, initFolderStop(initExitRefused, initDisplayPath(dir)+" exists but is not private: accounts other than yours, SYSTEM, Administrators and TrustedInstaller have access to it.", "Pass --directory with a new folder.", "Make it private")
		}
		chmod := "chmod 700 " + initShellQuote(dir)
		return false, initFolderStop(initExitRefused, fmt.Sprintf("%s exists but is not private (mode %04o).", initDisplayPath(dir), info.Mode().Perm()), "Run "+chmod+", or pass --directory with a new folder.", "Make it private", chmod)
	}
	return false, nil
}

func (w *initWizard) loadSetup() (initSetup, error) {
	dir := w.a.directory
	setup, err := loadInitSetup(w.ctx, dir)
	if err != nil {
		inspect := "trestle setup bootstrap inspect --directory " + initShellQuote(dir)
		problem := fmt.Sprintf("%s holds an Open Trestle setup that could not be read (%s). Nothing was changed.", dir, err.Error())
		return initSetup{}, &initStop{code: initExitRefused, message: problem + " Run `trestle doctor` or `" + inspect + "` for details, or pass --directory with a new folder.", reason: problem + " See what is wrong and check again, or use another folder from a terminal:", commands: append([]string{"trestle doctor", inspect}, initOtherFolder...)}
	}
	return setup, nil
}

// loadInitSetup reads a saved bootstrap folder in the terms the wizard, the
// home screen and `trestle review` show. The error is a short reason.
func loadInitSetup(ctx context.Context, dir string) (initSetup, error) {
	fail := func(reason string) (initSetup, error) {
		return initSetup{}, errors.New(reason)
	}
	content, err := readSetupBootstrapFile(filepath.Join(dir, "bootstrap.json"))
	if err != nil {
		return fail("bootstrap.json is missing or not a protected 0600 file")
	}
	var header struct {
		Contract               string   `json:"contract"`
		Provider               string   `json:"provider"`
		CredentialEnvironments []string `json:"credential_environments"`
	}
	if json.Unmarshal(content, &header) != nil {
		return fail("bootstrap.json is not valid JSON")
	}
	setup := initSetup{credentials: header.CredentialEnvironments}
	switch header.Contract {
	case remoteBootstrapContract:
		key := header.Provider
		if initIsOpenRouterSetup(key) {
			key = "openrouter"
		}
		index := slices.IndexFunc(initProviders, func(p initProviderInfo) bool { return p.key == key })
		if index < 0 || header.Provider == "local" {
			return fail("unknown provider")
		}
		setup.remote, setup.provider = true, initProviders[index]
	case "open-trestle/local-first-bootstrap":
		setup.provider = initProviders[slices.IndexFunc(initProviders, func(p initProviderInfo) bool { return p.key == "local" })]
		plan, err := setupcore.InspectStateFile(ctx, filepath.Join(dir, "runs", "setup", "plan.json"))
		if err != nil {
			return fail("the setup plan cannot be inspected")
		}
		setup.owner = plan.RecoveryOwner()
	default:
		return fail("unknown setup kind")
	}
	_, policy, err := runtimeconfig.LoadProtectedConfiguration(ctx, filepath.Join(dir, "routes.json"), filepath.Join(dir, "policy.json"))
	if err != nil {
		return fail("routes.json or policy.json is unprotected or invalid")
	}
	setup.retention = remoteDataRetention(policy)
	for _, connection := range policy.Connections() {
		switch connection.RequestProfile() {
		case runtimeconfig.OpenRouterZDRChatProfile, runtimeconfig.OpenCodeGoChatProfile:
			setup.windowed = true
		}
		if !slices.Contains(setup.endpoints, connection.Endpoint()) {
			setup.endpoints = append(setup.endpoints, connection.Endpoint())
		}
		if name := connection.CredentialEnvironment(); name != "" && !slices.Contains(setup.credentials, name) {
			setup.credentials = append(setup.credentials, name)
		}
		if connection.RequestProfile() == runtimeconfig.ChatGPTPlanProfile {
			setup.chatGPTAccount = connection.ChatGPTAccount()
		}
	}
	if routes, err := readSetupBootstrapFile(filepath.Join(dir, "routes.json")); err == nil {
		var inventory struct {
			Routes []struct {
				AdapterID string `json:"adapter_id"`
				ModelID   string `json:"model_id"`
			} `json:"routes"`
		}
		if json.Unmarshal(routes, &inventory) == nil {
			for _, route := range inventory.Routes {
				if strings.HasSuffix(route.AdapterID, "-generation") {
					setup.generationModel = route.ModelID
				} else if strings.HasSuffix(route.AdapterID, "-verification") {
					setup.verificationModel = route.ModelID
				}
			}
		}
	}
	return setup, nil
}

// keyed reports a setup whose key and spending limit can be changed.
func (s initSetup) keyed() bool {
	return s.remote && initSpendingProvider(s.provider.key) != "" && len(s.credentials) != 0
}

func (s initSetup) destination() string {
	if s.remote {
		return s.provider.short + " (" + strings.Join(s.endpoints, ", ") + ")" + initRetentionNote(s.retention)
	}
	return "your local model server (" + strings.Join(s.endpoints, ", ") + ")"
}

// resume never re-initializes: it offers the existing check and review, and
// changing one setting.
func (w *initWizard) resume() (int, error) {
	setup, err := w.loadSetup()
	if err != nil {
		return 0, err
	}
	w.saved = true
	w.say("\nThis repository already has an Open Trestle setup. Nothing will be overwritten.")
	w.say("  Folder:   %s", initDisplayPath(w.a.directory))
	w.say("  Models:   finder %s, checker %s", setup.generationModel, setup.verificationModel)
	w.say("  Runs on:  %s", setup.destination())
	w.spendingStatus(setup)
	w.say("  To set up something different, run trestle init --directory NEW_FOLDER.")
	// With --no-input the checks run, and a review of the latest change only
	// with --run-review.
	latest := w.prompt == nil && w.bools["run-review"]
	// A setup whose ChatGPT account is signed out offers its sign-in first;
	// the setup checks run after it.
	signIn := w.prompt != nil && w.chatGPTSignInOffered(setup)
	for w.prompt != nil {
		labels := []string{"Review the latest change (sends it to " + setup.provider.short + ")", "Re-run the setup checks", "Change a setting", "Quit without changes"}
		if signIn {
			labels = append([]string{chatGPTSignInAgainLabel}, labels...)
		}
		choice, err := w.prompt.choose("What would you like to do?", labels, 0)
		if err != nil {
			return 0, err
		}
		if signIn {
			if choice == 0 {
				if err := w.chatGPTSignInAgain(setup); err != nil {
					return 0, err
				}
				break
			}
			choice--
		}
		if choice == 3 {
			w.say("  Nothing was changed.")
			return initExitDone, nil
		}
		if choice == 2 {
			code, err := w.changeSetting(setup)
			if errors.Is(err, errInitBack) {
				continue
			}
			return code, err
		}
		latest = choice == 0
		break
	}
	if setup.remote {
		for _, name := range setup.credentials {
			if err := w.askProviderKey(name, setup.provider.key, setup.provider.short, true); err != nil {
				return 0, err
			}
		}
	}
	outcome, err := w.check(setup)
	if err != nil {
		return 0, err
	}
	w.writeNextSteps(setup, outcome)
	if !outcome.ready {
		return w.notReady(setup, outcome), nil
	}
	if w.prompt == nil || latest {
		if err := w.askChecksConsent(); err != nil {
			return 0, err
		}
	}
	if !latest {
		w.say("\n  Setup checks: %s. Review the latest change any time with:", outcome.summary)
		w.sayVerbatim("    " + w.latestCommand())
		return initExitDone, nil
	}
	return w.reviewLatest(setup, false)
}

// changeSetting re-asks one part of a saved setup. A setup folder is written
// once and never changed, so another provider or other models make a new
// setup in a new folder, through every step and consent of a first run; the
// newest setup is the one reviews use. The key, the spending limit and the
// checks answer are kept outside the setup or replaced whole, so they change
// in place. Back at the list returns errInitBack.
func (w *initWizard) changeSetting(setup initSetup) (int, error) {
	labels := []string{"Provider and models (a new setup folder)"}
	changes := []func() error{nil}
	keyed := setup.keyed()
	if keyed {
		name := setup.credentials[0]
		labels = append(labels, "API key ("+name+", "+providerKeyStatus(name).where()+")", "Spending limit ("+w.currentSpending(setup)+")")
		changes = append(changes, func() error { return w.replaceProviderKey(name, setup.provider.key, setup.provider.short) }, func() error { return w.changeSpendingLimit(setup) })
	}
	repository := checksRepository(w.ctx, w.checkout)
	allowed, decided := readChecksConsent(w.a.directory, repository)
	checks := "not asked yet"
	if decided && allowed {
		checks = "on"
	} else if decided {
		checks = "off"
	}
	labels = append(labels, "Repository checks ("+checks+")")
	changes = append(changes, func() error {
		yes, err := w.prompt.confirm(checksQuestion, allowed)
		if err == nil {
			w.saveChecksAnswer(repository, yes)
		}
		return err
	})
	for {
		w.prompt.canBack = true
		index, err := w.prompt.choose("Which setting?", labels, 0)
		if err == nil && index == 0 {
			w.prompt.canBack = false
			return w.changeRoute(setup)
		}
		if err == nil {
			err = changes[index]()
		}
		w.prompt.canBack = false
		if errors.Is(err, errInitBack) && index != 0 {
			continue
		}
		if err != nil {
			return 0, err
		}
		w.sayNextCommands(keyed)
		return initExitDone, nil
	}
}

// changeRoute runs a first setup into a new folder next to the saved one,
// proposing the saved provider and models. Back at its first question
// returns errInitBack with the saved setup still in use.
func (w *initWizard) changeRoute(setup initSetup) (int, error) {
	saved := w.a
	w.a = initAnswers{directory: w.newSetupDirectory(), provider: setup.provider, generationModel: setup.generationModel, verificationModel: setup.verificationModel}
	w.saved, w.replacing = false, true
	w.say("\n  The saved setup stays as it is. The new one goes in %s.", initDisplayPath(w.a.directory))
	code, err := w.firstRun([]func() error{w.sourcePreflight, w.stepProvider, w.stepModels, w.stepCredentials, w.autoNames, w.stepDeclarations, w.stepSummary}, true)
	if errors.Is(err, errInitBack) {
		w.a, w.saved, w.replacing = saved, true, false
	}
	return code, err
}

// newSetupDirectory is the first free folder next to the proposed one:
// NAME-2, NAME-3 and so on.
func (w *initWizard) newSetupDirectory() string {
	base := defaultSetupDirectory(w.checkout)
	for n := 2; ; n++ {
		dir := base + "-" + strconv.Itoa(n)
		if _, err := os.Lstat(dir); os.IsNotExist(err) || n >= 1000 {
			return dir
		}
	}
}

// currentSpending describes the saved setup's spending limit.
func (w *initWizard) currentSpending(setup initSetup) string {
	scope, err := spending.NewScope(initSpendingProvider(setup.provider.key), setup.credentials[0])
	store, storeErr := usageStore()
	if err != nil || storeErr != nil {
		return "not available"
	}
	if limit, found, err := store.Limit(scope); err == nil && found {
		return limit.Describe()
	}
	return "none"
}

// initLimitTerms is the period and alerts of the key's limit and its amount
// in dollars, or the defaults without one.
func initLimitTerms(store *spending.Store, scope spending.Scope) (spending.Period, []int, string) {
	if current, found, _ := store.Limit(scope); found {
		return current.Period, current.AlertPercents, strings.TrimPrefix(spending.FormatUSD(current.AmountMicroUSD), "$")
	}
	return spending.PeriodMonth, initSpendingAlerts(80), initSpendingDefault
}

func initSpendingQuestion(period spending.Period) string {
	return "Spending limit for this key, USD per " + string(period)
}

// changeSpendingLimit asks the limit again, proposing the current one, and
// saves it at once; none removes it. The period and alerts are kept.
func (w *initWizard) changeSpendingLimit(setup initSetup) error {
	scope, err := spending.NewScope(initSpendingProvider(setup.provider.key), setup.credentials[0])
	store, storeErr := usageStore()
	if err != nil || storeErr != nil {
		w.say("  Spending limits are not available: the usage folder cannot be found (set HOME or XDG_STATE_HOME).")
		return nil
	}
	period, alerts, proposed := initLimitTerms(store, scope)
	value, err := w.prompt.ask(initSpendingQuestion(period), proposed, initSpendingAmount)
	if err != nil {
		return err
	}
	text, err := w.replaceSpendingLimit(store, scope, period, alerts, value)
	mark := w.ok
	if err != nil {
		mark = w.bad
	}
	w.say("  %s %s", mark, text)
	return nil
}

// replaceSpendingLimit saves an amount in micro-USD as the limit, or removes
// the limit for "", and says what it did or why it did not.
func (w *initWizard) replaceSpendingLimit(store *spending.Store, scope spending.Scope, period spending.Period, alerts []int, value string) (string, error) {
	if value == "" {
		if _, err := store.ClearLimit(w.ctx, scope); err != nil {
			return fmt.Sprintf("The limit could not be removed (%v). Remove it with trestle usage.", err), err
		}
		return "No spending limit for " + scope.CredentialEnvironment + ".", nil
	}
	micro, _ := strconv.ParseUint(value, 10, 64)
	limit, err := spending.NewLimit(scope, period, micro, alerts, spendingNow())
	if err == nil {
		err = store.SetLimit(w.ctx, limit)
	}
	if err != nil {
		return fmt.Sprintf("The spending limit could not be saved (%v). Set it with trestle usage set.", err), err
	}
	return fmt.Sprintf("Saved a %s for %s, alerts at %s.", limit.Describe(), scope.CredentialEnvironment, spending.AlertList(limit.AlertPercents)), nil
}

// sayNextCommands is the closing block on a terminal: the commands for
// everyday use, aligned.
func (w *initWizard) sayNextCommands(keyed bool) {
	if !w.onTerminal {
		return
	}
	rows := [][2]string{{w.latestCommand(), "review your latest change"}, {"trestle", "the terminal app: reviews and findings"}}
	if keyed {
		rows = append(rows, [2]string{"trestle keys set NAME", "replace the API key"}, [2]string{"trestle usage", "spending and limits"})
	}
	rows = append(rows, [2]string{w.rerunCommand("trestle"), "change a setting"})
	// A command with a long --directory is not padded to.
	width := 0
	for _, row := range rows {
		if len(row[0]) <= 24 {
			width = max(width, len(row[0]))
		}
	}
	w.say("\n%s", w.style.paint(initToneHeading, "Next commands"))
	for _, row := range rows {
		w.sayVerbatim("    " + row[0] + strings.Repeat(" ", max(0, width-len(row[0]))) + "   " + w.style.paint(initToneDim, row[1]))
	}
}

// latestCommand is the one command that reviews the latest change with this
// setup, run in the repository.
func (w *initWizard) latestCommand() string {
	command := "trestle review"
	if w.a.directory != w.defaultDirectory() {
		command += " --directory " + initShellQuote(w.a.directory)
	}
	return command
}

// reviewLatest reviews the latest change, picked now as `trestle review`
// picks it, with the saved setup and the repository checks when they are
// allowed. The first review of a new setup follows the setup's own heading
// and destination line, and ends setup successfully when HEAD is the only
// commit.
func (w *initWizard) reviewLatest(setup initSetup, first bool) (int, error) {
	repo, err := loadRepositorySetup(w.ctx, w.checkout, w.a.directory)
	if err != nil {
		return 0, initStopf(initExitRefused, "the setup in %s cannot be used for a review (%s). Nothing was sent.", initDisplayPath(w.a.directory), err)
	}
	if !sameCheckout(repo.templateCheckout, w.checkout) {
		return 0, initStopf(initExitUsage, "the setup in %s is for %s, not this repository. Run trestle init there, or trestle init --directory NEW_FOLDER here.", initDisplayPath(w.a.directory), initDisplayPath(repo.templateCheckout))
	}
	if !first {
		w.say("\n%s", w.style.paint(initToneHeading, "Review the latest change"))
		w.say("%s", w.style.paint(initToneRule, strings.Repeat("─", 24)))
	}
	choice, code, problem := latestChange(w.ctx, w, latestReviewOptions{})
	if problem != "" && first {
		if _, _, err := initGit(w.ctx, w.checkout, "rev-parse", "--verify", "--quiet", "--end-of-options", "HEAD^1^{commit}"); err != nil {
			w.say("  No change to review yet: HEAD is the only commit. After your next commit, run trestle review.")
			return initExitDone, nil
		}
	}
	if problem != "" {
		w.say("  %s %s", w.wait, strings.ToUpper(problem[:1])+problem[1:])
		return code, nil
	}
	source := choice.source
	w.sayReviewKind(choice)
	w.printSelection(choice.base, choice.label, choice.head, source, initSummarizeChange(w.ctx, w.checkout, source.base, source.head))
	// The first review reads the repository's review config as trestle review
	// does; a config it cannot use is something to fix before a review.
	config, configCode := loadReviewConfig(w.ctx, w, source.base, source.head, false)
	switch configCode {
	case 0:
	case 2:
		return initExitPending, nil
	default:
		return initExitFailed, nil
	}
	if !first {
		w.say("  A review sends the selected source to %s.", setup.destination())
	}
	command := latestReviewCommand(repo.template, source.base, source.head, latestReviewOptions{strictness: config.strictness})
	if allowed, _ := readChecksConsent(w.a.directory, checksRepository(w.ctx, w.checkout)); allowed {
		command = append(command, "--repository-checks")
	}
	return w.review(withReviewConfig(w.ctx, config.record), command), nil
}

// The scanner check's label and advice, shared by the local and remote
// setup checks.
const (
	initScannerLabel       = "The secret scanner is installed (it checks every request before it leaves this machine)"
	initScannerPendingHint = "The secret scanner that belongs next to this trestle program is missing, or it is not the version this build expects. Install the packaged release, or build trestle with its helper: python3 tools/package_secret_scanner.py --development DIR (docs/remote-model-review.md)."
	initScannerRefusedHint = "This trestle is a development build without a secret scanner, so it will not send source to a model. Build trestle with its helper: python3 tools/package_secret_scanner.py --development DIR (docs/remote-model-review.md)."
)

// notReady explains a setup whose checks did not all pass.
func (w *initWizard) notReady(setup initSetup, outcome initOutcome) int {
	w.say("\n  Setup checks: %s.", outcome.summary)
	if block := initScannerBlock(); block != "" {
		w.explainSavedWithoutScanner(setup, block)
		return outcome.code
	}
	w.say("  Not ready for a review yet. Fix the items marked %s or %s above, then run `trestle init` again in this repository: it finds this setup and re-checks it.", w.wait, w.bad)
	return outcome.code
}

// reviewOutputTokens is the per-request review output allowance: the
// --max-output-tokens flag, else the allowance an OpenRouter setup chose for
// its pinned endpoints, else 4096. Bootstrap validates it against the
// declared output capacity.
func (w *initWizard) reviewOutputTokens() uint64 {
	if raw, ok := w.flags["max-output-tokens"]; ok {
		if parsed, err := strconv.ParseUint(raw, 10, 64); err == nil {
			return parsed
		}
	}
	if w.a.reviewOutput != 0 {
		return w.a.reviewOutput
	}
	return remoteReviewMaxOutputTokens
}

// reviewOutputArgs passes --max-output-tokens through when it was given, and
// the allowance an OpenRouter setup chose, so the bootstrap pins exactly the
// endpoints the wizard showed. Other default bootstrap arguments are
// unchanged.
func (w *initWizard) reviewOutputArgs() []string {
	if raw, ok := w.flags["max-output-tokens"]; ok {
		return []string{"--max-output-tokens", raw}
	}
	if w.a.reviewOutput != 0 {
		return []string{"--max-output-tokens", strconv.FormatUint(w.a.reviewOutput, 10)}
	}
	return nil
}

// bootstrapArgs are the setup's answers as bootstrap arguments. They name no
// commits: each review picks its own.
func (w *initWizard) bootstrapArgs() []string {
	a := w.a
	common := []string{"--directory", a.directory, "--tenant", a.tenant, "--repository", a.repository, "--checkout", w.checkout, "--repository-authority", a.authority, "--repository-namespace", a.namespace, "--repository-name", a.name, "--generation-model", a.generationModel, "--verification-model", a.verificationModel, "--context-tokens", a.contextTokens, "--output-tokens", a.outputTokens}
	if a.provider.key == "local" {
		args := append([]string{"init"}, common...)
		// The wizard prepares only the direct review it runs, so it does not
		// demand the daemon's private, loose-object source.
		args = append(args, "--scope", setupBootstrapDirectReviewScope, "--recovery-owner", a.owner, "--generation-endpoint", a.generationEndpoint, "--verification-endpoint", a.verificationEndpoint, "--transport", a.transport)
		if a.credentialEnv != "" {
			args = append(args, "--generation-credential-environment", a.credentialEnv, "--verification-credential-environment", a.credentialEnv)
		}
		args = append(args, w.reviewOutputArgs()...)
		args = append(args, "--specialists", w.specialists())
		return append(args, a.declarations...)
	}
	providerName := a.provider.key
	if providerName == "openrouter" {
		providerName = w.openRouterBootstrapProvider()
	}
	args := append([]string{"init", "--provider", providerName}, common...)
	switch a.provider.key {
	case ollamaSigninProvider:
		// No key: the local Ollama uses its own `ollama signin` account.
		if a.generationEndpoint != ollamaSigninDefaultBaseURL {
			args = append(args, "--endpoint", a.generationEndpoint)
		}
	case chatGPTPlanProvider:
		// No key and no per-token price: requests use the signed-in account.
	default:
		args = append(args, "--generation-credential-environment", a.credentialEnv)
	}
	args = append(args, "--declared-by", a.owner)
	if a.provider.key != chatGPTPlanProvider {
		args = append(args, "--input-micro-usd-per-million-tokens", a.inputPrice, "--output-micro-usd-per-million-tokens", a.outputPrice, "--max-cost-micro-usd", a.maxCost)
	}
	args = append(args, w.reviewOutputArgs()...)
	args = append(args, "--specialists", w.specialists())
	args = append(args, a.extra...)
	return append(args, a.declarations...)
}

func (w *initWizard) stepWrite() (int, error) {
	w.header(4, "Save and check")
	if err := w.write(); err != nil {
		return 0, err
	}
	w.say("  %s Saved protected configuration in %s", w.ok, initDisplayPath(w.a.directory))
	if w.replacing {
		w.sayWhichSetupReviewsUse()
	}
	w.saveSpendingLimit()
	w.saveEnteredKey()
	setup, err := w.loadSetup()
	if err != nil {
		return 0, err
	}
	outcome, err := w.check(setup)
	if err != nil {
		return 0, err
	}
	return w.finish(setup, outcome)
}

// write saves the setup in its folder through the bootstrap. A setup counts as
// saved once the bootstrap wrote it, or found the same one, even when its
// check then refused, for example for a development build without a scanner.
func (w *initWizard) write() error {
	dir := w.a.directory
	if dir == "" {
		return &initStop{code: initExitUsage, message: "cannot find your home folder for the default setup folder. Pass --directory PATH.", reason: "cannot find your home folder for the setup folder. Set HOME and start trestle ui again, or use another folder from a terminal:", commands: initOtherFolder}
	}
	created := false
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		if err := fileauthority.MkdirAllPrivate(filepath.Dir(dir)); err != nil {
			return initCannotCreate(filepath.Dir(dir))
		}
		if err := fileauthority.MkdirPrivate(dir); err != nil {
			return initCannotCreate(dir)
		}
		created = true
	}
	var out, errOut bytes.Buffer
	initialized := false
	ctx := withSetupInitialized(w.ctx, &initialized)
	if w.openRouter != nil && w.a.provider.key == "openrouter" {
		ctx = withOpenRouterObservation(ctx, w.openRouter)
	}
	code := runSetupBootstrapWithContext(ctx, w.bootstrapArgs(), &out, &errOut, w.clock)
	if !initialized {
		reason := w.refusalReason(out.Bytes(), errOut.String())
		cleanup, page := "", ""
		if created {
			if os.Remove(dir) == nil {
				cleanup = " Nothing was left behind."
				page = cleanup
			} else {
				cleanup = fmt.Sprintf(" Some files were written to %s before the refusal; keep or inspect them and use a new --directory.", initDisplayPath(dir))
				page = fmt.Sprintf(" Some files were written to %s before the refusal. Keep or inspect them, and move that folder away before you save again.", initDisplayPath(dir))
			}
		}
		stop := &initStop{code: initExitRefused, message: "setup was refused: " + reason + "."}
		if code == initExitFailed {
			stop.code, stop.message = initExitFailed, "saving the setup failed: "+reason+"."
		}
		stop.reason = stop.message + page
		stop.message += cleanup
		return stop
	}
	w.saved = true
	return nil
}

// rerunCommand is the `trestle init` command that finds this setup again.
func (w *initWizard) rerunCommand(program string) string {
	command := program + " init"
	if w.a.directory != w.defaultDirectory() {
		command += " --directory " + initShellQuote(w.a.directory)
	}
	return command
}

// explainSavedWithoutScanner says what a saved setup still needs when
// this trestle cannot send source at all, and how a re-run continues it.
func (w *initWizard) explainSavedWithoutScanner(setup initSetup, block string) {
	if block == "platform" {
		w.say("  Your setup is saved, but this machine cannot send source to %s: the secret scanner that checks every request does not run on this system.", setup.provider.short)
		return
	}
	w.say("  Your setup is saved, but this development build cannot send source to %s.", setup.provider.short)
	w.sayBuildWithScanner(strings.TrimPrefix(w.rerunCommand(""), " "))
	w.say("  It finds this setup and re-checks it.")
}

func (w *initWizard) refusalReason(out []byte, errText string) string {
	var remote remoteBootstrapResult
	if json.Unmarshal(out, &remote) == nil && remote.Contract == remoteBootstrapResultContract && len(remote.Messages) != 0 {
		return strings.Join(remote.Messages, "; ")
	}
	if w.a.provider.key != "local" {
		if text := strings.TrimSpace(errText); text != "" {
			return text
		}
		return "the bootstrap gave no reason"
	}
	if reason, ok := strings.CutPrefix(strings.TrimSpace(errText), "trestle setup bootstrap: "); ok {
		return reason
	}
	// The local bootstrap usually refuses without a reason. The source was already read
	// successfully before any question, so the setup folder is the likely cause.
	return "the local bootstrap does not say why; likely cause: the setup folder and every parent folder must be owned by you and not writable by other accounts"
}

// localProbeConsent asks once for the optional synthetic test requests. They go
// only to the configured loopback servers and carry fixed sample code, never
// source. A probe that already passed is not repeated.
func (w *initWizard) localProbeConsent() (bool, error) {
	if w.bools["allow-local-probe"] {
		return true, nil
	}
	if w.prompt == nil {
		return false, nil
	}
	if plan, err := setupcore.InspectStateFile(w.ctx, filepath.Join(w.a.directory, "runs", "setup", "plan.json")); err == nil {
		for _, requirement := range plan.Requirements() {
			if requirement.Key() == setupcore.CheckLocalInferenceValidated && requirement.State() == setupcore.CheckPassed {
				return false, nil
			}
		}
	}
	w.say("\n  Optional: %s", initLocalProbe)
	return w.prompt.confirm("Send the two test requests?", false)
}

// initLocalProbe is the optional test of a local setup's models.
const initLocalProbe = "send two tiny test requests (fixed sample code, never your source) to your local servers to check that both models answer in the expected format."

// check runs the setup checks and prints them.
func (w *initWizard) check(setup initSetup) (initOutcome, error) {
	probe := false
	if !setup.remote {
		var err error
		if probe, err = w.localProbeConsent(); err != nil {
			return initOutcome{}, err
		}
	}
	w.say("\n  Setup checks:")
	outcome, err := w.runChecks(setup, probe)
	w.sayChecks(outcome.rows)
	return outcome, err
}

// runChecks runs the setup checks, with the test requests to a local setup's
// models when probe is set.
func (w *initWizard) runChecks(setup initSetup, probe bool) (initOutcome, error) {
	args := []string{"check", "--directory", w.a.directory}
	if !setup.remote {
		args = append(args, "--approved-by", setup.owner, "--scope", setupBootstrapDirectReviewScope)
		if probe {
			args = append(args, "--allow-local-probe")
		}
	}
	var out, errOut bytes.Buffer
	code := runSetupBootstrapWithContext(w.ctx, args, &out, &errOut, w.clock)
	if code == initExitFailed || code == initExitUsage {
		return initOutcome{}, initStopf(initExitFailed, "the setup check could not run (%s)", strings.TrimSpace(errOut.String()))
	}
	if setup.remote {
		var result remoteBootstrapResult
		if json.Unmarshal(out.Bytes(), &result) != nil {
			return initOutcome{}, initStopf(initExitFailed, "the setup check returned an unreadable result")
		}
		rows, summary := w.remoteCheckRows(result, setup)
		return initOutcome{code: code, ready: result.Ready, rows: rows, summary: summary}, nil
	}
	var result setupBootstrapResult
	if json.Unmarshal(out.Bytes(), &result) != nil {
		return initOutcome{}, initStopf(initExitFailed, "the setup check returned an unreadable result")
	}
	rows, summary := w.localCheckRows(result.Messages, slices.Contains(result.Pending, setupScannerCheck))
	// The direct-review scope reports ready only when every check the review
	// relies on passed; the daemon-only items are not part of it.
	return initOutcome{code: code, ready: result.Ready && result.Scope == setupBootstrapDirectReviewScope && len(result.EphemeralReviewCommand) > 3, rows: rows, summary: summary}, nil
}

func (w *initWizard) mark(state string) string {
	switch state {
	case "passed":
		return w.ok
	case "refused":
		return w.bad
	case "optional":
		return w.optional
	}
	return w.wait
}

type initTally map[string]int

func (t initTally) String() string {
	parts := []string{}
	for _, entry := range []struct{ state, text string }{{"passed", "passed"}, {"refused", "need a fix"}, {"pending", "waiting"}, {"skipped", "not checked yet"}, {"optional", "optional items not set up"}} {
		if n := t[entry.state]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, entry.text))
		}
	}
	return strings.Join(parts, ", ")
}

func (w *initWizard) remoteCheckRows(result remoteBootstrapResult, setup initSetup) ([]initCheckRow, string) {
	tally := initTally{}
	rows := []initCheckRow{}
	keys := []string{}
	if setup.windowed {
		keys = append(keys, "privacy_declaration_current")
	}
	keys = append(keys, "dispatch_catalog_validated")
	switch setup.provider.key {
	case ollamaSigninProvider:
		keys = append(keys, "ollama_cloud_models_listed")
	case chatGPTPlanProvider:
		keys = append(keys, "chatgpt_signed_in")
	default:
		keys = append(keys, "credential_environment_present")
	}
	keys = append(keys, "sanitized_egress_scanner")
	labels := map[string]string{
		"privacy_declaration_current":    "Your privacy check has not expired",
		"dispatch_catalog_validated":     "The saved settings load and are ready to send requests",
		"credential_environment_present": initKeyCheckLabel(setup.credentials),
		"ollama_cloud_models_listed":     "Your local Ollama lists both models as Ollama Cloud models",
		"chatgpt_signed_in":              "Your ChatGPT account is signed in with plan usage allowed",
		"sanitized_egress_scanner":       initScannerLabel,
	}
	state := func(key string) string {
		switch {
		case slices.Contains(result.Refused, key):
			return "refused"
		case slices.Contains(result.Pending, key):
			return "pending"
		case key == "dispatch_catalog_validated" && slices.Contains(keys, "privacy_declaration_current") && state0(result, "privacy_declaration_current") != "passed":
			return "skipped"
		}
		return "passed"
	}
	scannerDetail := ""
	for _, message := range result.Messages {
		if strings.Contains(message, "cannot sanitize remote egress") {
			if start, end := strings.Index(message, "("), strings.Index(message, ")"); start >= 0 && end > start {
				scannerDetail = " Detail: " + message[start+1:end] + "."
			}
		}
	}
	hints := map[string]string{
		"privacy_declaration_current/pending":    "Your privacy check is not valid yet: its start time is still ahead. Wait for it, then run `trestle init` again.",
		"privacy_declaration_current/refused":    "Your privacy check has expired. Read the provider's terms and check your account again, then run trestle init --directory NEW_FOLDER.",
		"dispatch_catalog_validated/refused":     "The saved settings could not be prepared for sending requests. Set up again with trestle init --directory NEW_FOLDER.",
		"dispatch_catalog_validated/skipped":     "Checked once your privacy check is valid.",
		"credential_environment_present/pending": "Save the key once (the input is hidden), or export it in this shell without showing it, then run `trestle init` again in this repository:",
		"ollama_cloud_models_listed/pending":     "Start Ollama on this machine (`ollama serve`, or the Ollama app), then run `trestle init` again in this repository.",
		"ollama_cloud_models_listed/refused":     "A chosen model is no longer listed as an Ollama Cloud model by your local Ollama. Set up again with trestle init --directory NEW_FOLDER.",
		"chatgpt_signed_in/pending":              chatGPTPendingHint(w.ctx, setup),
		"sanitized_egress_scanner/pending":       initScannerPendingHint,
		"sanitized_egress_scanner/refused":       initScannerRefusedHint + scannerDetail,
	}
	for _, key := range keys {
		current := state(key)
		tally[current]++
		row := initCheckRow{state: current, label: labels[key]}
		if hint := hints[key+"/"+current]; hint != "" {
			row.hint(hint)
		}
		if key == "credential_environment_present" && current == "pending" {
			for _, name := range setup.credentials {
				if state := providerKeyStatus(name); !state.available() {
					if state.problem != nil {
						row.hint(name + ": " + state.where() + ".")
					}
					row.command("trestle keys set " + name)
					row.command("read -rs " + name + " && export " + name)
				}
			}
		}
		rows = append(rows, row)
	}
	for _, key := range append(append([]string{}, result.Pending...), result.Refused...) {
		if !slices.Contains(keys, key) {
			tally[state(key)]++
			row := initCheckRow{state: state(key), label: key}
			row.hint(strings.Join(result.Messages, " "))
			rows = append(rows, row)
		}
	}
	switch result.DataRetention {
	case "required_per_request":
		rows = append(rows, initCheckRow{state: "passed", label: "Zero data retention is required on every request"})
	case "not_required_by_open_trestle":
		rows = append(rows, initCheckRow{state: "optional", label: "Zero data retention is not required by Open Trestle (your OpenRouter account or key settings may still enforce it); a model provider may keep prompts under its own terms"})
	}
	return rows, tally.String()
}

// initKeyCheckLabel names the key check and, once every key is available,
// where each was found: "API key variable NAME is set (from the
// environment)".
func initKeyCheckLabel(names []string) string {
	parts := make([]string, 0, len(names))
	found := true
	for _, name := range names {
		state := providerKeyStatus(name)
		found = found && state.available()
		parts = append(parts, name+" ("+state.where()+")")
	}
	switch {
	case !found || len(names) == 0:
		return "API key variable " + strings.Join(names, ", ") + " is set"
	case len(names) == 1:
		return "API key variable " + names[0] + " is set (" + providerKeyStatus(names[0]).where() + ")"
	}
	return "API key variables " + strings.Join(parts, ", ") + " are set"
}

func state0(result remoteBootstrapResult, key string) string {
	switch {
	case slices.Contains(result.Refused, key):
		return "refused"
	case slices.Contains(result.Pending, key):
		return "pending"
	}
	return "passed"
}

var initLocalCheckText = map[setupcore.CheckKey][2]string{
	setupcore.CheckProfileSelected:              {"Setup type chosen: this machine only", ""},
	setupcore.CheckScopeValid:                   {"The names saved for this repository are valid", ""},
	setupcore.CheckEffectPostureLocked:          {"Publishing is off: results stay on this machine", ""},
	setupcore.CheckRecoveryOwnerNamed:           {"Setup owner recorded", ""},
	setupcore.CheckStateStoragePostureValidated: {"The setup folder is private", "Keep the setup folder and its parents owned by you and not writable by others."},
	setupcore.CheckLocalAdministratorValidated:  {"You are the setup owner", "Run trestle init as the same account that created this setup."},
	setupcore.CheckPolicyValidated:              {"Model settings pass their checks", "Runs after the items above pass."},
	setupcore.CheckDryRunValidated:              {"Dry run without models", "Runs after the items above pass."},
	setupcore.CheckLocalInferenceValidated:      {"Both models answered a tiny test request", "A model did not answer the test request in the expected format. Check that both servers are running and the model IDs are exact, then run `trestle init` again and allow the test requests."},
}

// Checks that only the optional background daemon needs; the direct review
// never reads them, and the direct-review check does not run them.
var initDaemonOnlyChecks = []setupcore.CheckKey{setupcore.CheckObserverCredentialPostureValidated, setupcore.CheckBackupValidated}

// localCheckRows lists each local setup check. A refused test request that
// the bootstrap check named (messages) shows that fixed reason instead of the
// generic advice.
func (w *initWizard) localCheckRows(messages []string, scannerMissing bool) ([]initCheckRow, string) {
	tally := initTally{}
	rows := []initCheckRow{}
	plan, err := setupcore.InspectStateFile(w.ctx, filepath.Join(w.a.directory, "runs", "setup", "plan.json"))
	if err != nil {
		return []initCheckRow{{state: "refused", label: "The setup plan could not be read back."}}, "the setup plan could not be read back"
	}
	daemonOnly := false
	for _, requirement := range plan.Requirements() {
		if slices.Contains(initDaemonOnlyChecks, requirement.Key()) {
			daemonOnly = daemonOnly || requirement.State() != setupcore.CheckPassed
			continue
		}
		text, known := initLocalCheckText[requirement.Key()]
		if !known {
			text = [2]string{string(requirement.Key()), ""}
		}
		state := "pending"
		switch requirement.State() {
		case setupcore.CheckPassed:
			state = "passed"
		case setupcore.CheckBlocked, setupcore.CheckUnavailable:
			state = "refused"
		}
		if requirement.Key() == setupcore.CheckLocalInferenceValidated && state == "pending" {
			state, text = "optional", [2]string{"Test requests to both models (optional; not sent)", ""}
		}
		if requirement.Key() == setupcore.CheckLocalInferenceValidated && state == "refused" {
			for _, message := range messages {
				reason, ok := strings.CutPrefix(message, string(setupcore.CheckLocalInferenceValidated)+": ")
				if !ok {
					continue
				}
				// A server that answered with a reply the adapter refused did
				// not refuse the request; the check's own advice fits it.
				if detail, _, _ := strings.Cut(reason, ": "); detail == localreview.FailureDetailProviderResponseInvalid {
					text[1] = "A model server answered the test request, but its reply was not in the expected format (" + detail + "). Check that both servers are running and the model IDs are exact, then run `trestle init` again and allow the test requests."
					continue
				}
				text[1] = "A model server refused the test request (" + strings.Replace(reason, ": ", "): ", 1) + "."
			}
		}
		tally[state]++
		row := initCheckRow{state: state, label: text[0]}
		if state != "passed" && text[1] != "" {
			row.hint(text[1])
		}
		rows = append(rows, row)
	}
	scanner, hint := "passed", ""
	switch {
	case initScannerBlock() != "":
		scanner, hint = "refused", initScannerRefusedHint
	case scannerMissing:
		scanner, hint = "pending", initScannerPendingHint
	}
	tally[scanner]++
	row := initCheckRow{state: scanner, label: initScannerLabel}
	if hint != "" {
		row.hint(hint)
	}
	rows = append(rows, row)
	if daemonOnly {
		tally["optional"]++
		rows = append(rows, initCheckRow{state: "optional", label: "Background service tokens and backup (only the optional background service uses them; reviews do not)"})
	}
	return rows, tally.String()
}

func (w *initWizard) finish(setup initSetup, outcome initOutcome) (int, error) {
	w.writeNextSteps(setup, outcome)
	if !outcome.ready {
		return w.notReady(setup, outcome), nil
	}
	w.say("\n%s", w.style.paint(initToneHeading, "Ready for the first review"))
	w.say("%s", w.style.paint(initToneRule, strings.Repeat("─", 26)))
	w.say("  From now on, review your latest change with one command, run in this repository (or run trestle on its own for the terminal app, with reviews and their findings):")
	w.sayVerbatim("    " + w.latestCommand())
	run := w.bools["run-review"]
	if w.prompt != nil && !run {
		var err error
		w.say("\n  Setup checks: %s (details above).", outcome.summary)
		w.say("  A review sends the selected source to %s.", setup.destination())
		if run, err = w.prompt.confirm("Run the first review now?", false); err != nil {
			return 0, err
		}
	}
	if w.prompt == nil || run {
		if err := w.askChecksConsent(); err != nil {
			return 0, err
		}
	}
	keyed := setup.remote && len(setup.credentials) != 0
	if !run {
		w.say("  No review was run. Run the command above when you are ready.")
		w.sayNextCommands(keyed)
		return initExitDone, nil
	}
	code, err := w.reviewLatest(setup, true)
	if err != nil {
		return 0, err
	}
	w.sayNextCommands(keyed)
	return code, nil
}

// initHangingWrap wraps one "label: value" result line to width, indenting
// continuation lines under the value so a long hint or limitation list does
// not read as a new field. A line without a short lowercase label, or whose
// label leaves too little room, wraps flush.
func initHangingWrap(line string, width int) []string {
	label, value, found := strings.Cut(line, ": ")
	indent := len(label) + 2
	if !found || label == "" || indent > width/3 || strings.TrimFunc(label, func(r rune) bool { return r >= 'a' && r <= 'z' || r == ' ' || r == '_' }) != "" {
		return initWrapWords(line, width)
	}
	parts := initWrapWords(value, width-indent)
	lines := make([]string, len(parts))
	for i, part := range parts {
		if i == 0 {
			lines[i] = label + ": " + part
		} else {
			lines[i] = strings.Repeat(" ", indent) + part
		}
	}
	return lines
}

func (w *initWizard) review(ctx context.Context, command []string) int {
	if len(command) < 4 || strings.Join(command[:3], " ") != "trestle local-git model-review" {
		fmt.Fprintln(w.errOut, "trestle init: the setup did not produce a usable review command")
		return initExitFailed
	}
	w.say("\n  Running the review. This can take several minutes; press Ctrl-C to stop.")
	// transcript keeps both streams in the order they were written, so
	// progress lines show before the result.
	var out bytes.Buffer
	transcript := &initTranscript{}
	var outcome modelReviewOutcome
	// The transcript is shown after the review, so progress goes to the terminal.
	progress := startReviewProgress(w.errOut)
	code := runLocalGitModelReviewObserved(withReviewProgress(ctx, progress), command[3:], io.MultiWriter(&out, transcript), transcript, func(result modelReviewOutcome) findingMarks { outcome = result; return findingMarks{} })
	progress.stop()
	if outcome.status != "" {
		values := map[string]string{}
		for i := 3; i+1 < len(command); i += 2 {
			values[command[i]] = command[i+1]
		}
		recordLastReview(w.ctx, w.a.directory, lastReview{Status: outcome.status, Findings: outcome.findings, Base: values["--base"], Head: values["--head"]})
	}
	// Every line of both streams (result, progress, hints, spending lines)
	// stays in the box.
	for _, line := range strings.Split(strings.TrimRight(transcript.String(), "\n"), "\n") {
		for _, part := range initHangingWrap(line, initWidth-4) {
			w.sayVerbatim("  │ " + part)
		}
	}
	status, findings, advisory, reason := "", 0, false, false
	for _, line := range strings.Split(out.String(), "\n") {
		if value, ok := strings.CutPrefix(line, "status: "); ok && status == "" {
			status = value
		}
		if strings.HasPrefix(line, "finding: ") {
			findings++
		}
		reason = reason || strings.HasPrefix(line, "hint: ")
	}
	w.say("")
	// The observed outcome covers a single review and a specialist review set
	// alike (a set prints no "status:" line); the text is only a fallback.
	if outcome.status != "" {
		status, findings, advisory = outcome.status, outcome.findings, outcome.advisory
	}
	switch status {
	case "findings":
		note := ""
		if advisory {
			note = advisoryOutcomeNote
		}
		w.say("  %s Review finished: %d confirmed finding%s above. Each was proposed by the finder and confirmed by the checker.%s Treat them like a colleague's comments; the review is not a complete audit (comprehensive clearance: false).", w.ok, findings, initPlural(findings), note)
		return initExitDone
	case "no_candidates":
		w.say("  %s Review finished: no problems were found and confirmed for this change. That is not proof the change is correct; it is not a complete audit.", w.ok)
		return initExitDone
	case "incomplete":
		w.say("  %s The review could not cover everything; see coverage and omissions above.", w.wait)
		return initExitPending
	case "canceled":
		w.say("  %s The review was stopped before it finished.", w.wait)
		return initExitPending
	case "refused":
		if strings.Contains(out.String(), "policy: "+localreview.FailureDetailSpendingLimitReached+"\n") {
			w.say("  %s The review was refused before it started: a spending limit for this key is reached, so nothing was sent. Run trestle usage to see it.", w.bad)
			return initExitRefused
		}
		w.say("  %s The review was refused before it started. Run `trestle init` again to re-check the setup, and check that the selected commits still exist.", w.bad)
		return initExitRefused
	}
	if reason {
		w.say("  %s The review failed (exit %d) for the reason shown above. Follow its hint, then run the review command above again.", w.bad, code)
		return initExitFailed
	}
	w.say("  %s The review failed (exit %d) without reporting a reason. Check that the models are reachable, then run the review command above again.", w.bad, code)
	return initExitFailed
}

// initTranscript collects the review's standard output and standard error in
// write order.
type initTranscript struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (t *initTranscript) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buf.Write(p)
}

func (t *initTranscript) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buf.String()
}

func (w *initWizard) writeNextSteps(setup initSetup, outcome initOutcome) {
	dir := w.a.directory
	path := filepath.Join(dir, "NEXT-STEPS.txt")
	if _, err := os.Lstat(path); err == nil {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Open Trestle next steps\n\nRepository: %s\nSetup folder: %s\n", w.checkout, dir)
	fmt.Fprintf(&b, "Models: finder %s, checker %s\nRuns on: %s\n", setup.generationModel, setup.verificationModel, setup.destination())
	if len(setup.credentials) != 0 {
		fmt.Fprintf(&b, "API key variable: %s (export it in the shell that runs the review, or save it once with `trestle keys set NAME`; the key is never written to this folder)\n", strings.Join(setup.credentials, ", "))
	}
	fmt.Fprintf(&b, "\nReview the latest change (HEAD against its merge base with the default branch), run in the repository:\n    %s\nA review sends the selected source to %s.\n", w.latestCommand(), setup.destination())
	fmt.Fprintf(&b, "\nThe terminal app, with reviews and their findings: run trestle with no arguments in the repository.\n")
	fmt.Fprintf(&b, "\nRe-run the setup checks: run `trestle init` again in the repository, or\n")
	check := []string{"trestle", "setup", "bootstrap", "check", "--directory", dir}
	if !setup.remote {
		check = append(check, "--approved-by", setup.owner, "--scope", setupBootstrapDirectReviewScope)
	}
	fmt.Fprintf(&b, "%s\n", initRenderCommand(check))
	fmt.Fprintf(&b, "\nGuide: docs/getting-started.md\n")
	if err := fileauthority.WriteNewProtectedFile(w.ctx, path, []byte(b.String()), 65536); err != nil {
		w.say("  (Could not save %s; the steps are shown here.)", initDisplayPath(path))
		return
	}
	w.say("\n  Saved these next steps to %s", initDisplayPath(path))
}

const initShellSafe = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@%+=:,./-"

func initShellQuote(value string) string {
	if value != "" && strings.Trim(value, initShellSafe) == "" {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// initRenderCommand renders an argument array for a POSIX shell, one flag and
// its value per line. It is for reading and copying; nothing here executes it.
func initRenderCommand(args []string) string {
	lines := []string{}
	start := min(len(args), 3)
	if len(args) > 0 && args[0] == "trestle" && len(args) > 3 && args[1] == "setup" {
		start = min(len(args), 4)
	}
	head := []string{}
	for _, arg := range args[:start] {
		head = append(head, initShellQuote(arg))
	}
	lines = append(lines, "    "+strings.Join(head, " "))
	for i := start; i < len(args); i++ {
		part := initShellQuote(args[i])
		if strings.HasPrefix(args[i], "--") && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			part += " " + initShellQuote(args[i+1])
			i++
		}
		lines = append(lines, "      "+part)
	}
	return strings.Join(lines, " \\\n")
}
