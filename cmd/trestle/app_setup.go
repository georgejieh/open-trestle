package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/georgejieh/open-trestle/internal/credentialstore"
	"github.com/georgejieh/open-trestle/internal/reviewapp"
	"github.com/georgejieh/open-trestle/modelcatalog"
	"github.com/georgejieh/open-trestle/spending"
)

// The web UI's setup is `trestle init` with a form (init_form.go). A session
// holds the answers, what the steps read and, in memory only, a key typed for
// the setup. Nothing is written until Save, which takes the wizard's own path.

// maxSetupAnswer bounds one answer.
const maxSetupAnswer = 4096

// setupProviderCards is what the first step says about each choice of the
// provider menu.
var setupProviderCards = map[string][3]string{
	"openrouter":   {"OpenRouter", "Hundreds of models with one key. By default, requests go only to endpoints that keep no data.", "Pay per token · key required"},
	"local":        {"This machine", "A model server on this machine: Ollama, LM Studio, llama.cpp or vLLM.", "Free · needs a capable GPU"},
	"ollama-cloud": {"Ollama Cloud", "Cloud models with an API key, or through the Ollama app on this machine.", "Subscription · key or ollama signin"},
	"opencode-go":  {"OpenCode Go", "Open models on the OpenCode Go plan. Setup asks you to confirm that you read OpenCode Go's privacy terms and checked your workspace settings.", "Subscription · key required"},
	"chatgpt-plan": {"ChatGPT plan", "The models of your ChatGPT plan at OpenAI. You sign in with ChatGPT in your browser; no API key.", "Plan usage · ChatGPT sign-in"},
}

// setupSaveTimeout bounds a save, which goes on when the server stops. The
// server waits longer (webui.CloseWait).
const setupSaveTimeout = time.Minute

// maxSetupModels bounds the models of a list that the page shows; any other
// can be typed.
const maxSetupModels = 2000

// setupAnswer is an answer a step takes: the providers that ask for it (all
// of them without any), and the answers that end when it changes.
type setupAnswer struct {
	providers []string
	ends      []string
}

// A new provider ends every answer but these.
var setupGeneralAnswers = []string{"base", "head", "anyway", "checks"}

var setupAnswers = func() map[string]setupAnswer {
	local, openRouter, openCode := []string{"local"}, []string{"openrouter"}, []string{"opencode-go"}
	limits := []string{"context-tokens", "output-tokens", "without-zdr", "input-micro-usd-per-million-tokens", "output-micro-usd-per-million-tokens"}
	answers := map[string]setupAnswer{
		"provider": {}, "base": {}, "head": {}, "anyway": {}, "checks": {}, "spending-limit": {}, "per-token": {},
		"endpoint":              {providers: local, ends: append([]string{"generation-model", "verification-endpoint", "verification-model", "local-key"}, limits...)},
		"verification-endpoint": {providers: local, ends: append([]string{"verification-model", "local-key"}, limits...)},
		"local-key":             {providers: local},
		"valid-days":            {providers: openCode},
	}
	for _, name := range limits {
		answers[name] = setupAnswer{}
	}
	answers["without-zdr"] = setupAnswer{providers: openRouter}
	for _, item := range []string{"broker", "account", "generation-model", "verification-model"} {
		answers[item+"-evidence-url"] = setupAnswer{providers: openCode, ends: []string{item + "-evidence-digest", item + "-evidence-record"}}
		answers[item+"-evidence-digest"], answers[item+"-evidence-record"] = setupAnswer{providers: openCode}, setupAnswer{providers: openCode}
	}
	for _, name := range []string{"generation-model", "verification-model"} {
		answers[name] = setupAnswer{ends: append([]string{name + "-evidence-url", name + "-evidence-digest", name + "-evidence-record"}, limits...)}
	}
	return answers
}()

// setupLimitAnswers are typed when a model list does not say.
var setupLimitAnswers = []string{"context-tokens", "output-tokens", "input-micro-usd-per-million-tokens", "output-micro-usd-per-million-tokens"}

type setupSession struct {
	ctx        context.Context
	checkout   string
	repository string // as checksRepository names it
	clock      setupClock

	phase   string
	step    int
	problem *reviewapp.SetupProblem
	notice  *reviewapp.SetupNote
	// existing is the saved setup in directory, when there is one.
	existing  *initSetup
	directory string
	previous  string // the existing setup's folder, while a new one is made
	answers   map[string]string
	form      *initForm
	wizard    *initWizard // as it last ran, which is what the state shows
	listed    map[string][]modelcatalog.Model
	fetched   map[string]initFetchedEvidence
	lastFetch time.Time
	route     *openRouterObservation
	// fallback is set while answers may stand in for an OpenRouter list that
	// was not read.
	fallback  bool
	ollamaApp *bool
	signin    *setupSignin
	// chatGPTSignin is the sign-in with ChatGPT under way, and chatGPTEnd how
	// the last one, or a sign-out, ended.
	chatGPTSignin *chatGPTSignin
	chatGPTEnd    *chatGPTEnd
	complete      bool // every step is, as it last ran
	saved         *reviewapp.SetupSaved

	key                 string // the key typed, until it is saved
	keyVariable         string
	keyText, keyProblem string
	keyWarning          bool
}

var _ reviewapp.SetupSession = (*setupSession)(nil)

// setupSignin is a sign-in check that was sent: to which model through which
// address, and how it went.
type setupSignin struct {
	endpoint, model string
	outcome         ollamaProbeOutcome
	detail          string
}

// openSetupSession starts a session for the repository at checkout: the
// steps, or the changes to a saved setup. It reads local files only.
func openSetupSession(ctx context.Context, checkout string, clock setupClock) *setupSession {
	s := &setupSession{ctx: ctx, checkout: checkout, clock: clock, phase: "steps", step: 1, answers: map[string]string{}, form: &initForm{}, listed: map[string][]modelcatalog.Model{}, fetched: map[string]initFetchedEvidence{}}
	if checkout == "" {
		s.block(errors.New("this folder is not inside a Git checkout (or git is not installed). Start trestle ui in your repository folder"))
		return s
	}
	s.repository = checksRepository(ctx, checkout)
	s.directory = discoverSetupDirectory(ctx, checkout)
	w := s.newWizard()
	found, err := w.existingSetup()
	if err == nil && found {
		var setup initSetup
		if setup, err = w.loadSetup(); err == nil {
			s.existing, s.phase = &setup, "choose"
			return s
		}
	}
	if err != nil {
		s.block(err)
		return s
	}
	s.run(1)
	return s
}

func (s *setupSession) block(err error) {
	s.phase, s.problem = "blocked", setupProblemOf(err)
}

// setupProblemOf words a stop of the wizard for the form.
func setupProblemOf(err error) *reviewapp.SetupProblem {
	var stop *initStop
	if errors.As(err, &stop) && stop.reason != "" {
		return &reviewapp.SetupProblem{Text: appText(stop.reason), Commands: stop.commands, Again: true}
	}
	return &reviewapp.SetupProblem{Text: appText(err.Error())}
}

// newWizard is a wizard with the session's answers and what it read.
func (s *setupSession) newWizard() *initWizard {
	w := latestReviewPrinter(s.ctx, io.Discard, s.checkout)
	w.form, w.flags, w.bools, w.clock = s.form, s.answers, map[string]bool{}, s.clock
	w.models, w.listed, w.fetched, w.lastFetch, w.openRouter = map[string][]modelcatalog.Model{}, s.listed, s.fetched, s.lastFetch, s.route
	w.repoName = initLabel(filepath.Base(s.checkout), "repository")
	w.a.directory = s.directory
	if s.key != "" {
		w.enteredKeys = []string{s.keyVariable}
	}
	return w
}

// run takes the steps up to target again, and stops at the first that is not
// complete. Once OpenRouter's lists are read, what was typed without them
// gives way to them.
func (s *setupSession) run(target int) {
	s.take(target)
	if s.fallback && s.route != nil && s.route.err == nil {
		s.fallback = false
		for _, name := range setupLimitAnswers {
			s.forget(name)
		}
		s.take(target)
	}
}

func (s *setupSession) take(target int) {
	s.form.restart()
	w := s.newWizard()
	s.wizard, s.problem, s.step, s.complete = w, nil, 1, false
	steps := []func() error{
		func() error { return s.runProvider(w) },
		func() error { return s.runModels(w) },
		w.spendingLimit,
		func() error { s.form.confirm("checks", checksQuestion, s.checksAllowed(), s.answers); return nil },
		func() error {
			if err := w.autoNames(); err != nil {
				return err
			}
			return w.stepDeclarations()
		},
	}
	for index, step := range steps {
		s.step = index + 1
		if s.step > target {
			s.step = target
			break
		}
		s.form.step = s.step
		if err := step(); err != nil {
			s.problem = setupProblemOf(err)
			break
		}
		if !s.form.complete(s.step) {
			break
		}
		s.complete = s.step == len(steps)
	}
	s.route = w.openRouter
}

func (s *setupSession) runProvider(w *initWizard) error {
	// The servers on this machine are looked for before a pick, so that the
	// first step shows them. No request leaves the machine before one.
	s.form.servers(w.ctx)
	if err := w.stepSelection(); err != nil {
		return err
	}
	if s.answers["provider"] == "" {
		s.form.fail("provider", "")
		return nil
	}
	if err := w.stepProvider(); err != nil {
		return err
	}
	switch w.a.provider.key {
	case "local":
		if _, err := w.localEndpoint("endpoint", "Where is the finder model's server?", ""); err != nil {
			return err
		}
	case "ollama-cloud", ollamaSigninProvider:
		if s.ollamaApp == nil {
			answers := w.ollamaAppAnswers()
			s.ollamaApp = &answers
		}
	case chatGPTPlanProvider:
		s.keepChatGPT()
	}
	if initScannerBlock() != "" {
		s.form.require("anyway", "Set up anyway, and run reviews later with a trestle build that has the scanner", s.answers)
	}
	return nil
}

// runModels runs the models step. A finder that the sign-in check found
// Ollama Cloud does not serve has to be chosen again, as the wizard stops
// for it.
func (s *setupSession) runModels(w *initWizard) error {
	if err := w.stepModels(); err != nil {
		return err
	}
	if check := s.signinOf(w); check != nil && (check.outcome == ollamaProbeModelUnavailable || check.outcome == ollamaProbeModelRetired) {
		text, _, _ := check.words()
		s.form.fail("generation-model", text)
	}
	_, err := w.chooseCredential()
	return err
}

// signinOf is the sign-in check sent for the finder that w chose, if any.
func (s *setupSession) signinOf(w *initWizard) *setupSignin {
	if w.a.provider.key != ollamaSigninProvider || s.signin == nil || s.signin.model != w.a.generationModel || s.signin.endpoint != w.a.generationEndpoint {
		return nil
	}
	return s.signin
}

func (s *setupSession) CheckSignin() error {
	w := s.wizard
	if s.phase != "steps" || w == nil || s.signinState() == nil {
		return errors.New("there is no sign-in to check")
	}
	outcome, detail := ollamaSigninProbe(s.ctx, w.a.generationEndpoint, w.a.generationModel)
	s.signin = &setupSignin{endpoint: w.a.generationEndpoint, model: w.a.generationModel, outcome: outcome, detail: detail}
	s.run(s.step)
	return nil
}

// signinState is the sign-in check once both models of a setup through a
// signed-in Ollama are chosen, as the wizard offers it.
func (s *setupSession) signinState() *reviewapp.SetupSignin {
	w := s.wizard
	if w.a.provider.key != ollamaSigninProvider || w.a.generationModel == "" || w.a.verificationModel == "" {
		return nil
	}
	state := &reviewapp.SetupSignin{About: fmt.Sprintf("The check sends one test message, %q, to %s through Ollama on this machine. It contains none of your code, but Ollama sends it to Ollama Cloud, and it counts toward the usage of your Ollama plan.", ollamaSigninProbePrompt, w.a.generationModel)}
	if check := s.signinOf(w); check != nil {
		state.Result, state.OK, state.Commands = check.words()
	}
	return state
}

// words says how the check went, as the wizard does, with the commands that
// fix it.
func (c *setupSignin) words() (text string, ok bool, commands []string) {
	switch c.outcome {
	case ollamaProbeSignedIn:
		return fmt.Sprintf("Ollama on this machine is signed in: %s answered through Ollama Cloud.", c.model), true, nil
	case ollamaProbeNotSignedIn:
		return fmt.Sprintf("Ollama on this machine is not signed in to Ollama Cloud (%s). Run this in a terminal on this machine, then send the test message again:", c.detail), false, []string{"ollama signin"}
	case ollamaProbePaymentRequired:
		return fmt.Sprintf("Ollama Cloud refused the test message for billing (%s): %s. Add credit or a subscription to your Ollama account before the first review.", c.detail, ollamaProbeRefusalHint(c.outcome)), false, nil
	case ollamaProbeModelUnavailable, ollamaProbeModelRetired:
		return fmt.Sprintf("Ollama Cloud does not serve %s (%s): %s. Choose another finder model.", c.model, c.detail, ollamaProbeRefusalHint(c.outcome)), false, nil
	}
	return fmt.Sprintf("The test message failed (%s), so the sign-in could not be checked. Check that Ollama is running and that %s is available, then send it again.", c.detail, c.model), false, nil
}

// checksAllowed is the answer saved for the repository checks, or no.
func (s *setupSession) checksAllowed() bool {
	dir := s.directory
	if s.previous != "" {
		dir = s.previous
	}
	allowed, _ := readChecksConsent(dir, s.repository)
	return allowed
}

func (s *setupSession) Answer(step int, answers map[string]string) error {
	if s.phase != "steps" || step < 1 || step > 5 {
		return errors.New("there is no such step")
	}
	for name, value := range answers {
		if _, known := setupAnswers[name]; !known || len(value) > maxSetupAnswer || !utf8.ValidString(value) {
			return errors.New("the answers are not valid")
		}
	}
	provider, given := answers["provider"]
	if given && !slices.ContainsFunc(initProviders, func(p initProviderInfo) bool { return p.key == provider }) {
		return errors.New("there is no such provider")
	}
	if changed := given && provider != s.answers["provider"]; changed {
		s.changeProvider(provider)
		maps.DeleteFunc(answers, func(name, _ string) bool { return !slices.Contains(setupGeneralAnswers, name) })
	}
	// An answer that changed ends the answers given for the earlier one, also
	// those sent with it; only a SHA-256 is given together with its address.
	ended := map[string]bool{}
	for name, value := range answers {
		if before := s.answers[name]; strings.TrimSpace(value) != before {
			for _, dependent := range setupAnswers[name].ends {
				s.forget(dependent)
				ended[dependent] = ended[dependent] || before != "" && !strings.HasSuffix(dependent, "-evidence-digest")
			}
		}
	}
	reviewed := false
	for name, value := range answers {
		if asking := setupAnswers[name].providers; ended[name] || asking != nil && !slices.Contains(asking, s.answers["provider"]) {
			continue
		}
		value = strings.TrimSpace(value)
		if before := s.answers[name]; value != before {
			reviewed = reviewed || strings.Contains(name, "-evidence-")
			s.forget(name)
		}
		if value != "" {
			s.answers[name] = value
		}
	}
	if reviewed {
		s.reviewedNow()
	}
	s.keyProblem = ""
	s.run(step)
	return nil
}

// forget takes an answer back, with what was hashed for it.
func (s *setupSession) forget(name string) {
	delete(s.answers, name)
	delete(s.form.digests, name)
}

// reviewedNow records when the evidence was reviewed, so the review window
// the operator confirms is the one that is saved.
func (s *setupSession) reviewedNow() {
	s.answers["reviewed-at"] = s.clock.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
}

// changeProvider starts over with another provider, proposing the models of
// a saved setup with the same one; a key typed for the old one is forgotten.
func (s *setupSession) changeProvider(provider string) {
	for name := range s.answers {
		if !slices.Contains(setupGeneralAnswers, name) {
			s.forget(name)
		}
	}
	s.answers["provider"] = provider
	if s.existing != nil && s.existing.provider.key == provider {
		s.answers["generation-model"], s.answers["verification-model"] = s.existing.generationModel, s.existing.verificationModel
	}
	s.forgetKey()
	s.reread()
	s.fallback, s.signin = false, nil
	s.dropChatGPT()
	if provider == chatGPTPlanProvider {
		s.chooseChatGPT()
	}
}

// reread looks again, on the next run, at what could not be read.
func (s *setupSession) reread() {
	s.form.reread()
	s.ollamaApp = nil
	if s.unread() {
		s.route, s.fallback = nil, true
	}
}

// unread reports whether OpenRouter's lists could not be read.
func (s *setupSession) unread() bool { return s.route != nil && s.route.err != nil }

func (s *setupSession) forgetKey() {
	s.key, s.keyVariable, s.keyText, s.keyProblem, s.keyWarning = "", "", "", "", false
}

// keyProvider is the provider whose key the session asks for, if it has one.
func (s *setupSession) keyProvider() (initProviderInfo, string) {
	if s.phase == "choose" && s.existing.keyed() {
		return s.existing.provider, s.existing.credentials[0]
	}
	if s.phase == "steps" && s.wizard != nil {
		if provider := s.wizard.a.provider; initSpendingProvider(provider.key) != "" {
			return provider, initKeyVariable(provider)
		}
	}
	return initProviderInfo{}, ""
}

func (s *setupSession) EnterKey(key string) error {
	provider, variable := s.keyProvider()
	if variable == "" || s.phase == "steps" && providerKeyStatus(variable).available() {
		return errors.New("this setup does not ask for a key")
	}
	s.forgetKey()
	s.notice = nil
	key = strings.TrimSpace(key)
	if len(key) > credentialstore.MaxKeyBytes {
		s.keyProblem = secretTooLong
		return nil
	}
	if s.keyProblem = secretPastedTwice(key); s.keyProblem != "" {
		return nil
	}
	state, text := s.newWizard().vetKey(provider.key, provider.short, key)
	if state == "refused" {
		s.keyProblem = text + "."
		return nil
	}
	if s.phase == "choose" {
		if s.ctx.Err() != nil {
			return errors.New("trestle ui is stopping. The current key is kept")
		}
		s.notice = s.replaceKey(variable, key, text)
		return nil
	}
	s.key, s.keyVariable, s.keyText, s.keyWarning = key, variable, text, state == "pending"
	s.run(s.step)
	return nil
}

// saving is the context of a save: it ends neither with the session nor with
// the server, so nothing is left half done.
func (s *setupSession) saving() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(s.ctx), setupSaveTimeout)
}

// replaceKey saves a new key for a saved setup.
func (s *setupSession) replaceKey(variable, key, text string) *reviewapp.SetupNote {
	ctx, cancel := s.saving()
	defer cancel()
	if err := storeKey(ctx, variable, key); err != nil {
		return &reviewapp.SetupNote{Text: fmt.Sprintf("The new key was not saved in %s (%v). The current key is kept. To save the new one, run trestle keys set %s.", providerCredentialDisplayDirectory(), err, variable), Warning: true}
	}
	text += " Saved the key for " + variable + " in " + providerCredentialDisplayDirectory() + " (" + providerCredentialProtection() + ")."
	inShell := providerKeyStatus(variable).source == providerKeyFromEnvironment
	if inShell {
		text += " Note: " + variable + " is also set in the environment trestle ui started from, and that value is used instead of the saved key."
	}
	return &reviewapp.SetupNote{Text: text, Warning: inShell}
}

func (s *setupSession) Change(setting, value string) error {
	if s.phase != "choose" || len(value) > maxSetupAnswer {
		return errors.New("there is no saved setup to change")
	}
	s.notice, s.keyProblem = nil, ""
	switch setting {
	case "route":
		s.dropChatGPT()
		s.phase, s.previous = "steps", s.directory
		s.directory = s.newWizard().newSetupDirectory()
		s.run(1)
		return nil
	case "spending":
		if !s.existing.keyed() {
			break
		}
		s.notice = s.changeSpending(value)
		return nil
	case "checks":
		if value != "yes" && value != "no" {
			break
		}
		text := "Repository checks are off."
		if value == "yes" {
			text = "Repository checks are on."
		}
		s.notice = &reviewapp.SetupNote{Text: text}
		if err := writeChecksConsent(s.ctx, s.directory, s.repository, value == "yes"); err != nil {
			s.notice = &reviewapp.SetupNote{Text: "Your answer could not be saved (" + err.Error() + ").", Warning: true}
		}
		return nil
	}
	return errors.New("there is no such setting")
}

func (s *setupSession) changeSpending(value string) *reviewapp.SetupNote {
	if strings.TrimSpace(value) == "" {
		return &reviewapp.SetupNote{Text: "Kept the current spending limit."}
	}
	store, scope, err := s.existingLimit()
	if err != nil {
		return &reviewapp.SetupNote{Text: "Spending limits are not available: the usage folder cannot be found (set HOME or XDG_STATE_HOME).", Warning: true}
	}
	amount, err := initSpendingAmount(value)
	if err != nil {
		return &reviewapp.SetupNote{Text: err.Error(), Warning: true}
	}
	period, alerts, _ := initLimitTerms(store, scope)
	w := s.newWizard()
	ctx, cancel := s.saving()
	defer cancel()
	w.ctx = ctx
	text, err := w.replaceSpendingLimit(store, scope, period, alerts, amount)
	return &reviewapp.SetupNote{Text: text, Warning: err != nil}
}

func (s *setupSession) existingLimit() (*spending.Store, spending.Scope, error) {
	scope, err := spending.NewScope(initSpendingProvider(s.existing.provider.key), s.existing.credentials[0])
	if err != nil {
		return nil, scope, err
	}
	store, err := usageStore()
	return store, scope, err
}

func (s *setupSession) Fetch(question string) error {
	item, isAddress := strings.CutSuffix(question, "-url")
	location := s.answers[question]
	if s.phase != "steps" || !isAddress || item == "account-evidence" || initPublicEvidenceURL(location) != nil {
		return errors.New("only a public page entered in this setup can be fetched")
	}
	got, err := initFetchEvidence(s.ctx, location)
	if err == nil {
		s.fetched[location], s.lastFetch = got, s.clock.Now().UTC().Truncate(time.Second)
		delete(s.answers, item+"-record")
		s.reviewedNow()
	}
	s.run(s.step)
	if err != nil {
		s.form.fail(question, fmt.Sprintf("Could not fetch the page: %v. Instead, enter the SHA-256 of a copy you saved, or the path to that copy.", err))
	}
	return nil
}

func (s *setupSession) Reload() error {
	s.notice = nil
	switch s.phase {
	case "steps":
		s.reread()
		s.run(s.step)
	case "saved":
		s.check(false)
	case "choose":
		outcome, err := s.existingWizard().runChecks(*s.existing, false)
		if err != nil {
			s.notice = &reviewapp.SetupNote{Text: setupProblemOf(err).Text, Warning: true}
			return nil
		}
		s.saved = &reviewapp.SetupSaved{Ready: outcome.ready, Summary: outcome.summary, Checks: setupCheckRows(outcome.rows)}
	case "blocked":
		*s = *openSetupSession(s.ctx, s.checkout, s.clock)
	}
	return nil
}

func (s *setupSession) existingWizard() *initWizard {
	w := s.newWizard()
	w.saved = true
	return w
}

func (s *setupSession) Save(probe bool) error {
	w := s.wizard
	if s.phase != "steps" || !s.complete {
		return errors.New("the setup is not complete")
	}
	ctx, cancel := s.saving()
	defer cancel()
	w.ctx = ctx
	if source, problem := w.resolvePair(w.a.base, w.a.head); problem != "" || source != w.a.source {
		s.run(5)
		if s.problem == nil {
			s.problem = &reviewapp.SetupProblem{Text: "The commits to compare changed while this setup was open. Nothing was saved. Check them again, then save."}
		}
		return nil
	}
	// A setup made meanwhile, such as by trestle init in a terminal, stays.
	found, err := w.existingSetup()
	if err == nil && found {
		err = errors.New("another setup was saved in " + initDisplayPath(s.directory) + " while this one was open, for example from a terminal. Nothing was changed. Cancel this setup to use that one")
		if s.existing != nil {
			s.directory = w.newSetupDirectory()
			s.run(5)
			err = errors.New("another setup was saved while this one was open, so this one will use the folder " + initDisplayPath(s.directory) + " instead. Nothing was changed yet. Check the settings again, then save")
		}
	}
	if err == nil {
		w.a.declarations = nil
		w.confirmDeclarations()
		err = w.write()
	}
	if err != nil {
		s.problem = setupProblemOf(err)
		return nil
	}
	s.phase, s.saved = "saved", &reviewapp.SetupSaved{Folder: initDisplayPath(s.directory)}
	s.dropChatGPT()
	s.saveRest(w)
	s.check(probe)
	return nil
}

// saveRest saves what is kept outside the setup folder, the spending limit
// and the key, and the checks answer, and says how each went.
func (s *setupSession) saveRest(w *initWizard) {
	row := func(label, value string, err error, next ...string) {
		state := healthOK
		if err != nil {
			state = healthFail
		} else {
			next = nil
		}
		s.saved.Rows = append(s.saved.Rows, reviewapp.Row{Label: label, Value: appText(value), State: string(state), Next: next})
	}
	row("Setup", "Saved the setup in "+initDisplayPath(s.directory), nil)
	if text, command, err := w.storeSpendingLimit(); text != "" {
		row("Spending", text, err, command)
	}
	if s.key != "" {
		text := "Saved the key for " + s.keyVariable + " in " + providerCredentialDisplayDirectory() + " (" + providerCredentialProtection() + ")."
		err := storeKey(w.ctx, s.keyVariable, s.key)
		if err != nil {
			text = fmt.Sprintf("The key was not saved in %s (%v). This trestle ui uses it until it stops. To keep it, run this command:", providerCredentialDisplayDirectory(), err)
			setProviderSessionKey(s.keyVariable, s.key)
		}
		row("Key", text, err, "trestle keys set "+s.keyVariable)
		s.forgetKey()
	}
	allowed := s.form.field("checks", "").value == "yes"
	text := "Repository checks are off."
	if allowed {
		text = "Repository checks are on."
	}
	err := writeChecksConsent(w.ctx, s.directory, s.repository, allowed)
	if err != nil {
		text = "Your answer about repository checks could not be saved, so the next review will ask again."
	}
	row("Checks", text, err, "trestle checks on", "trestle checks off")
	if setup, err := w.loadSetup(); err == nil {
		w.writeNextSteps(setup, initOutcome{})
	}
}

// check runs the setup checks of the setup just saved, which the end of the
// server stops.
func (s *setupSession) check(probe bool) {
	w := s.existingWizard()
	setup, err := w.loadSetup()
	var outcome initOutcome
	if err == nil {
		outcome, err = w.runChecks(setup, probe && !setup.remote)
	}
	if err != nil {
		problem := setupProblemOf(err)
		s.saved.Ready, s.saved.Summary, s.saved.Checks = false, problem.Text, []reviewapp.Row{}
		return
	}
	s.saved.Ready, s.saved.Summary, s.saved.Checks = outcome.ready, outcome.summary, setupCheckRows(outcome.rows)
}

// setupCheckWords turns a hint's next step in the terminal into the page's.
var setupCheckWords = strings.NewReplacer(
	"then run `trestle init` again in this repository", "then check again",
	"then run `trestle init` again.", "then check again.",
	"run trestle init --directory NEW_FOLDER", "make a new setup: on Change setup, choose Change next to Provider and models",
	" with trestle init --directory NEW_FOLDER", ": on Change setup, choose Change next to Provider and models",
)

// setupCheckRows is the setup checks in the shared model.
func setupCheckRows(rows []initCheckRow) []reviewapp.Row {
	states := map[string]healthState{"passed": healthOK, "refused": healthFail, "optional": healthOptional}
	out := []reviewapp.Row{}
	for _, row := range rows {
		state, known := states[row.state]
		if !known {
			state = healthAttention
		}
		item := reviewapp.Row{Label: row.label, State: string(state)}
		for _, note := range row.notes {
			if note.command {
				item.Next = append(item.Next, note.text)
			} else {
				item.Value = strings.TrimSpace(item.Value + " " + setupCheckWords.Replace(note.text))
			}
		}
		out = append(out, item)
	}
	return out
}

// Close stops a sign-in under way without waiting for it: the server calls it
// while it holds its lock.
func (s *setupSession) Close() {
	s.forgetKey()
	s.answers = map[string]string{}
	if s.chatGPTSignin != nil {
		s.chatGPTSignin.cancel()
	}
}

func (s *setupSession) State() reviewapp.Setup {
	state := reviewapp.Setup{Phase: s.phase, Step: s.step, Repository: initDisplayPath(s.checkout), Problem: s.problem, Notice: s.notice}
	if s.checkout == "" {
		state.Repository = ""
		return state
	}
	if s.saved != nil {
		// The server reads the state while a later check writes s.saved.
		saved := *s.saved
		state.Saved = &saved
	}
	state.Folder = initDisplayPath(s.directory)
	switch s.phase {
	case "choose":
		state.Changes = s.changes()
		state.Key = s.keyState()
		state.Sandbox = setupSandbox()
		state.Destination = s.existing.destination()
		if s.onChatGPT() {
			state.ChatGPT = s.chatGPTState()
		}
	case "steps":
		s.stepState(&state)
	}
	return state
}

func setupSandbox() string {
	if err := doctorSandbox(); err != nil {
		return fmt.Sprintf("The sandbox is not available on this machine (%v). Repository checks need it, so reviews would report them as not run.", err)
	}
	return ""
}

// changes lists what can be changed in a saved setup, as `trestle init` does.
func (s *setupSession) changes() []reviewapp.SetupChange {
	w := s.existingWizard()
	changes := []reviewapp.SetupChange{{Setting: "route", Label: "Provider and models", Value: "finder " + s.existing.generationModel + ", checker " + s.existing.verificationModel}}
	if s.existing.keyed() {
		name := s.existing.credentials[0]
		changes = append(changes, reviewapp.SetupChange{Setting: "key", Label: "API key", Value: name + ", " + providerKeyStatus(name).where()})
		limit := reviewapp.SetupChange{Setting: "spending", Label: "Spending limit", Value: w.currentSpending(*s.existing)}
		if store, scope, err := s.existingLimit(); err == nil {
			period, _, proposed := initLimitTerms(store, scope)
			limit.Question, limit.Proposed = initSpendingQuestion(period), proposed
		}
		changes = append(changes, limit)
	}
	checks := reviewapp.SetupChange{Setting: "checks", Label: "Repository checks", Value: "not asked yet", Question: checksQuestion, Proposed: "no"}
	if allowed, decided := readChecksConsent(s.directory, s.repository); decided {
		checks.Value = "off"
		if allowed {
			checks.Value, checks.Proposed = "on", "yes"
		}
	}
	return append(changes, checks)
}

func (s *setupSession) keyState() *reviewapp.SetupKey {
	provider, variable := s.keyProvider()
	if variable == "" {
		return nil
	}
	key := &reviewapp.SetupKey{Variable: variable, Provider: provider.short, Checked: s.keyText, Warning: s.keyWarning, Problem: s.keyProblem, Saves: providerCredentialDisplayDirectory() + " (" + providerCredentialProtection() + ")", Later: "trestle keys set " + variable}
	if status := providerKeyStatus(variable); status.available() {
		key.Set = status.where()
	} else if status.problem != nil {
		key.Unusable = status.where()
	}
	if s.keyVariable == variable {
		key.Entered = utf8.RuneCountInString(s.key)
		key.Ending = secretEnding(s.key)
	}
	return key
}

// stepState is the steps as they last ran.
func (s *setupSession) stepState(state *reviewapp.Setup) {
	w, provider := s.wizard, s.wizard.a.provider
	state.Providers = initProviderCards()
	if s.existing != nil {
		state.Current = setupCard(s.existing.provider.key)
	}
	if block := initScannerBlock(); block != "" {
		state.Scanner = setupScannerNote(block)
	}
	if provider.key != "" {
		state.Provider = provider.key
		state.Destination = setupDestination(provider)
		state.Key = s.keyState()
	}
	state.Servers = s.serverState()
	switch provider.key {
	case chatGPTPlanProvider:
		state.ChatGPT = s.chatGPTState()
	case "ollama-cloud", ollamaSigninProvider:
		state.Provider, state.Route = setupCard(provider.key), provider.key
		if s.ollamaApp != nil && (*s.ollamaApp || provider.key == ollamaSigninProvider) {
			state.Routes = []reviewapp.SetupChoice{{Value: "ollama-cloud", Label: initOllamaCloudRoutes[0]}, {Value: ollamaSigninProvider, Label: initOllamaCloudRoutes[1]}}
		} else {
			state.Hint = &reviewapp.SetupProblem{Text: "To use the Ollama app on this machine instead, start it and sign in.", Commands: []string{"ollama signin"}, Again: true}
		}
	}
	for _, field := range s.form.fields {
		if field.name == "provider" || field.name == "reviewed-at" {
			continue
		}
		question := reviewapp.SetupQuestion{Step: field.step, Name: field.name, Kind: "text", Group: field.group, Label: field.question, Value: field.value, Proposed: field.proposed, Missing: field.missing, Problem: field.reason}
		switch {
		case field.yesNo:
			question.Kind = "yesno"
		case strings.HasSuffix(field.name, "-evidence-url") && !strings.HasPrefix(field.name, "account"):
			question.Kind = "evidence"
			if got, ok := s.fetched[field.value]; ok {
				question.Fetched, question.FetchedFrom, question.FetchedBytes = got.digest, got.url, got.size
			}
		}
		state.Questions = append(state.Questions, question)
	}
	for _, note := range s.form.notes {
		state.Notes = append(state.Notes, reviewapp.SetupNote{Step: note.step, Text: appText(note.text), Warning: note.warning})
	}
	state.Rule = initCheckerRule
	state.Finder = s.modelState("generation-model")
	if checker := s.modelState("verification-model"); reflect.DeepEqual(checker, state.Finder) {
		state.SameModels = true
	} else {
		state.Checker = checker
	}
	state.FinderFacts, state.CheckerFacts = s.form.roleFacts["generation"], s.form.roleFacts["verification"]
	state.Signin = s.signinState()
	if s.step >= 3 {
		state.Spending = s.spendingState()
		state.Sandbox = setupSandbox()
	}
	if s.step == 5 {
		for _, row := range w.summaryRows() {
			item := reviewapp.Row{Label: row[0], Value: appText(row[1]), State: string(healthOK)}
			if name := w.a.credentialEnv; row[0] == "Key" && name != "" && s.key == "" && !providerKeyStatus(name).available() {
				item.State, item.Next = string(healthAttention), []string{"trestle keys set " + name}
			}
			state.Summary = append(state.Summary, item)
		}
		checks := "off"
		if s.form.field("checks", "").value == "yes" {
			checks = "on"
		}
		state.Summary = append(state.Summary, reviewapp.Row{Label: "Checks", Value: checks, State: string(healthOK)})
		if s.complete {
			for _, d := range w.pending {
				state.Declarations = append(state.Declarations, reviewapp.SetupDeclaration{Title: d.title, Facts: d.facts(), Doc: d.doc})
			}
		}
		if provider.key == "local" {
			state.Probe = initLocalProbe
		}
	}
}

// setupCard is the card of a provider: the two ways to Ollama Cloud share one.
func setupCard(provider string) string {
	if provider == ollamaSigninProvider {
		return "ollama-cloud"
	}
	return provider
}

// initProviderCards is the provider menu as cards.
func initProviderCards() []reviewapp.SetupProvider {
	menu, _ := initProviderChoices()
	cards := make([]reviewapp.SetupProvider, 0, len(menu))
	for _, p := range menu {
		card := setupProviderCards[p.key]
		cards = append(cards, reviewapp.SetupProvider{Key: p.key, Name: card[0], About: card[1], Detail: card[2]})
	}
	return cards
}

// setupDestination says where a review sends the source.
func setupDestination(provider initProviderInfo) string {
	switch provider.key {
	case ollamaSigninProvider:
		return initOllamaSigninRoute
	case chatGPTPlanProvider:
		return "Each review scans the selected source for secrets, then sends it to OpenAI under the ChatGPT account you sign in with."
	}
	return "Each review scans the selected source for secrets, then sends it to " + provider.short + "."
}

func setupScannerNote(block string) *reviewapp.SetupProblem {
	if block == "platform" {
		return &reviewapp.SetupProblem{Text: "The secret scanner does not run on this system, so this build cannot send source to a model."}
	}
	return &reviewapp.SetupProblem{Text: "Open Trestle scans your source for secrets before any model sees it. This development build has no secret scanner, so it will not send source to a model. Build trestle with its scanner into a folder (see docs/remote-model-review.md):", Commands: []string{"python3 tools/package_secret_scanner.py --development DIR"}}
}

// serverState is the known local servers, those that answer first.
func (s *setupSession) serverState() []reviewapp.SetupServer {
	servers := []reviewapp.SetupServer{}
	for _, server := range s.form.found {
		servers = append(servers, reviewapp.SetupServer{Name: server.name, Endpoint: server.endpoint, Models: len(server.models)})
	}
	for _, server := range initLocalServers {
		if !slices.ContainsFunc(servers, func(known reviewapp.SetupServer) bool { return known.Endpoint == server.endpoint }) {
			servers = append(servers, reviewapp.SetupServer{Name: server.name, Endpoint: server.endpoint})
		}
	}
	return servers
}

// modelState is the models offered for a role with what the list says.
func (s *setupSession) modelState(flagName string) []reviewapp.SetupModel {
	models := []reviewapp.SetupModel{}
	offered := s.form.offered[flagName]
	for _, model := range offered[:min(len(offered), maxSetupModels)] {
		item := reviewapp.SetupModel{ID: model.Selector, Family: initModelFamily(model.Selector), Notes: initModelNotes(model)}
		if s.wizard.a.provider.key == "openrouter" && s.route != nil && s.route.err == nil {
			facts := s.route.facts(model.Selector)
			if input, output, ok := facts.prices(facts.hasZDR()); ok {
				item.Price = openRouterPrice(input, output)
			}
		}
		models = append(models, item)
	}
	return models
}

func (s *setupSession) spendingState() *reviewapp.SetupSpending {
	w := s.wizard
	state := &reviewapp.SetupSpending{About: initSpendingIntro}
	_, keyed := w.spendingScope()
	switch {
	case w.a.provider.key == "local" || w.a.provider.key == ollamaSigninProvider:
		state.Unset = "These models need no API key, so there is no spending limit to set."
	case w.a.provider.key == chatGPTPlanProvider:
		state.Unset = chatGPTNoSpendingLimit + "."
	case !keyed || !w.initChargesPerToken():
		state.Unset = "Your plan does not charge per token, so there is no spending limit to set."
	case w.a.spendingExisting != nil:
		limit := w.a.spendingExisting
		state.Unset = fmt.Sprintf("%s already has a %s, with alerts at %s. To change it, run trestle usage set.", w.a.credentialEnv, limit.Describe(), spending.AlertList(limit.AlertPercents))
	}
	return state
}
