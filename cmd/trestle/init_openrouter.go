package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/georgejieh/open-trestle/modelcatalog"
)

// The OpenRouter part of `trestle init`. Setup reads OpenRouter's public model
// list and zero-data-retention (ZDR) endpoint list once and fills in every
// model fact from them. It asks only what the operator alone can decide: the
// two models, a spending limit for the key and consent to send source. ZDR is
// required unless --without-zdr is given or a model without it is kept.
// Nothing asked here is evidence, a timestamp or a provider slug.

func (w *initWizard) openRouterModels() error {
	if raw, ok := w.flags["provider"]; ok && raw == "openrouter-zdr" && w.bools["without-zdr"] {
		return initStopf(initExitUsage, "--provider openrouter-zdr requires zero data retention; --without-zdr cannot be combined with it. Use --provider openrouter --without-zdr instead.")
	}
	if w.openRouter == nil || w.openRouter.err != nil && w.form == nil {
		w.openRouter = w.readOpenRouter()
	}
	w.form.note(w.openRouterUnread(), true)
	if err := w.pickPair(w.openRouter.catalog, w.openRouter.catalog); err != nil {
		return err
	}
	if w.a.generationModel == "" || w.a.verificationModel == "" {
		// --no-input without both models: name what the facts cannot supply.
		// The per-request cost bound is computed, never asked.
		needed := []string{}
		if w.openRouter.err != nil {
			needed = slices.Clone(remoteBootstrapOpenRouterDetected)
		}
		for _, name := range needed {
			if _, given := w.flags[name]; !given {
				w.missing = append(w.missing, "--"+name)
			}
		}
		return nil
	}
	w.openRouterSummary()
	if err := w.openRouterChooseZDR(); err != nil {
		return err
	}
	return w.openRouterLimits()
}

func (w *initWizard) readOpenRouter() *openRouterObservation {
	if w.prompt != nil {
		w.say("  Reading OpenRouter's public model and zero-data-retention lists (no key or code is sent) ...")
	}
	observation := readOpenRouterObservation(w.ctx, w.clock)
	if observation.err != nil {
		w.say("  %s Could not read OpenRouter's API: %v.", w.wait, observation.err)
		w.say("  Type each model ID exactly (format: %s); its limits and prices are asked instead.", w.a.provider.example)
		return observation
	}
	w.say("  %s %d models listed; %d have zero-data-retention endpoints.", w.ok, len(observation.catalog), observation.zdrModelCount)
	return observation
}

// openRouterUnread is what a form says when OpenRouter's API was not read.
func (w *initWizard) openRouterUnread() string {
	if w.openRouter.err == nil {
		return ""
	}
	return fmt.Sprintf("Could not read OpenRouter's API: %v. Type each model ID exactly (format: %s). Setup then asks for each model's limits and prices.", w.openRouter.err, w.a.provider.example)
}

func (w *initWizard) roleModel(role string) string {
	if role == "generation" {
		return w.a.generationModel
	}
	return w.a.verificationModel
}

// openRouterRoute chooses the endpoints both models pin for the review output
// allowance the flags ask for, as the bootstrap does: it returns the route,
// the target allowance and whether --max-output-tokens fixed it.
func (w *initWizard) openRouterRoute(zdr bool) (openRouterRoute, uint64, bool) {
	number := func(name string) (uint64, bool) {
		raw, given := w.flags[name]
		value, err := strconv.ParseUint(strings.ReplaceAll(raw, ",", ""), 10, 64)
		return value, given && err == nil
	}
	maxOutput, maxGiven := number("max-output-tokens")
	output, outputGiven := number("output-tokens")
	target, explicit := openRouterTarget(maxOutput, output, maxGiven, outputGiven)
	operator := map[string][]string{}
	for _, role := range []string{"generation", "verification"} {
		if raw, given := w.flags[role+"-provider-slug"]; given && zdr {
			if slugs, err := parseOpenRouterSlugs(role+"-provider-slug", raw); err == nil {
				operator[role] = slugs
			}
		}
	}
	models := map[string]string{"generation": w.a.generationModel, "verification": w.a.verificationModel}
	return w.openRouter.route(zdr, models, operator, target, explicit), target, explicit
}

// openRouterExcludedLine says how many endpoints were left out for allowing
// fewer output tokens than floor.
func openRouterExcludedLine(count int, floor uint64) string {
	if count == 1 {
		return fmt.Sprintf("1 endpoint that allows less than %d output tokens is left out.", floor)
	}
	return fmt.Sprintf("%d endpoints that allow less than %d output tokens are left out.", count, floor)
}

// openRouterSummary shows what the API reported for both models, in two
// lines each, with the endpoints a zero-data-retention route would pin.
func (w *initWizard) openRouterSummary() {
	observation := w.openRouter
	if observation.err != nil {
		return
	}
	route, _, explicit := w.openRouterRoute(true)
	w.say("\n  From OpenRouter's API (as reported at %s; not checked by you):", observation.retrievedAt.Format(time.RFC3339))
	for _, role := range []string{"generation", "verification"} {
		facts := route.facts[role]
		if explicit && slices.Contains(route.short, role) {
			// None reaches the flag's allowance; the limits step says so.
			facts = observation.facts(w.roleModel(role))
		}
		w.say("    %-8s %s", initRoleName(role)+":", facts.model)
		lines := facts.lines()
		for _, line := range lines {
			w.say("             %s", line)
		}
		w.form.facts(role, lines)
	}
	for _, role := range []string{"generation", "verification"} {
		if len(observation.facts(w.roleModel(role)).safetyExcluded) != 0 {
			w.tell("  ", "Endpoints that may keep prompts for Safety Retention are left out.")
			break
		}
	}
	if count := route.excluded(); count != 0 {
		w.tell("  ", openRouterExcludedLine(count, route.floor))
	}
}

// openRouterPrice words the most a model charges.
func openRouterPrice(input, output uint64) string {
	return fmt.Sprintf("up to %s in / %s out per million tokens", initFormatUSD(input), initFormatUSD(output))
}

// lines is what the API reported for the model: its data retention, its
// limits and prices, and how it reasons.
func (f openRouterModelFacts) lines() []string {
	lines := []string{}
	zdr := "no zero-data-retention endpoint"
	if f.hasZDR() {
		slugs := f.slugs()
		shown := strings.Join(slugs[:min(len(slugs), 3)], ", ")
		if len(slugs) > 3 {
			shown += fmt.Sprintf(" and %d more", len(slugs)-3)
		}
		zdr = fmt.Sprintf("zero data retention on %d endpoint%s (%s)", len(slugs), initPlural(len(slugs)), shown)
	} else if len(f.safetyExcluded) != 0 {
		zdr += " without Safety Retention"
	}
	limits := ""
	if context, output, ok := f.capacity(f.hasZDR()); ok {
		limits = fmt.Sprintf("context %d, output %d", context, output)
	}
	if input, output, ok := f.prices(f.hasZDR()); ok {
		if limits != "" {
			limits += ", "
		}
		limits += openRouterPrice(input, output)
	}
	if f.structured(f.hasZDR()) {
		limits += ", structured output"
	}
	lines = append(lines, zdr)
	if limits != "" {
		lines = append(lines, strings.TrimPrefix(limits, ", "))
	}
	if f.listed && f.listedFacts.reasoning {
		if f.reasoning(f.hasZDR()) {
			lines = append(lines, "reasoning model; reviews ask it for low reasoning effort")
		} else {
			lines = append(lines, "reasoning model; its endpoints take no reasoning setting, so it may spend the output allowance reasoning")
		}
	}
	return lines
}

// openRouterChooseZDR requires zero data retention on every request unless
// --without-zdr turns it off. A model without a ZDR endpoint is named, and
// interactively one answer either replaces it or keeps it without ZDR.
func (w *initWizard) openRouterChooseZDR() error {
	observation := w.openRouter
	required := w.flags["provider"] == "openrouter-zdr"
	if w.bools["without-zdr"] {
		return w.declineZDR()
	}
	if observation.err != nil {
		w.zdr = true
		const unchecked = "Without OpenRouter's API, Open Trestle cannot check which models have zero-data-retention endpoints. Every request still requires zero data retention, so OpenRouter refuses a model without one"
		w.say("\n  %s (--without-zdr turns this off).", unchecked)
		w.form.note(unchecked+".", true)
		return nil
	}
	for range initMaxTries {
		missing := ""
		for _, role := range []string{"generation", "verification"} {
			if !observation.facts(w.roleModel(role)).hasZDR() {
				missing = role
				break
			}
		}
		if missing == "" {
			break
		}
		model := w.roleModel(missing)
		w.warn("\n  "+w.wait+" ", model+" has no zero-data-retention endpoint on OpenRouter. If your OpenRouter account or key requires zero data retention, its requests will fail.")
		_, given := w.flags[missing+"-model"]
		if w.prompt == nil || given {
			if required {
				return initStopf(initExitUsage, "--provider openrouter-zdr needs zero-data-retention endpoints for both models, and %s has none (%s). Choose a model that lists them.", model, observation.label())
			}
			return w.declineZDR()
		}
		keep := model
		if required {
			keep = ""
			w.say("  --provider openrouter-zdr requires zero data retention, so pick one of these models that have it:")
		} else {
			w.say("  Pick one of these models that have it, or press Enter to keep %s and continue without zero data retention:", model)
		}
		choice, err := w.repickWithZDR(missing, keep)
		if err != nil {
			return err
		}
		if choice == model {
			return w.declineZDR()
		}
		w.openRouterSummary()
	}
	for _, role := range []string{"generation", "verification"} {
		if !observation.facts(w.roleModel(role)).hasZDR() {
			return errInitTooManyTries
		}
	}
	w.zdr = true
	const pinned = "Both models have zero-data-retention endpoints. Every request will require zero data retention and use only the endpoints listed above"
	w.say("\n  %s (--without-zdr turns this off).", pinned)
	w.form.note(pinned+".", false)
	return nil
}

// repickWithZDR asks the role's model again from the models that have
// zero-data-retention endpoints; Enter keeps keep when it is set.
func (w *initWizard) repickWithZDR(role, keep string) (string, error) {
	candidates := []modelcatalog.Model{}
	for _, model := range w.openRouter.catalog {
		if w.openRouter.facts(model.Selector).hasZDR() {
			candidates = append(candidates, model)
		}
	}
	exclude := ""
	if role == "verification" {
		exclude = w.a.generationModel
	} else {
		exclude = w.a.verificationModel
	}
	question := "Finder model with zero data retention"
	if role == "verification" {
		question = "Checker model with zero data retention"
	}
	choice, err := w.pickModel(role+"-model", question, candidates, exclude, keep)
	if err != nil {
		return "", err
	}
	if role == "generation" {
		w.a.generationModel = choice
	} else {
		w.a.verificationModel = choice
	}
	return choice, nil
}

// declineZDR explains the route without zero data retention. With --no-input
// it continues only with --without-zdr; interactively the summary states it
// before the one confirmation.
func (w *initWizard) declineZDR() error {
	w.zdr = false
	w.warn("  ", "Without zero data retention, the model provider may keep your prompts under its own terms ("+openRouterDocsZDR+"). Open Trestle will not require it; your account or key settings still may.")
	if w.form != nil {
		w.form.require("without-zdr", "Continue without zero data retention", w.flags)
		return nil
	}
	if w.bools["without-zdr"] {
		w.say("  Continuing without zero data retention (--without-zdr).")
		return nil
	}
	if w.prompt == nil {
		return initStopf(initExitUsage, "zero data retention is not available for these models. Pass --without-zdr to continue without it, or choose models that list zero-data-retention endpoints. Nothing was written.")
	}
	return nil
}

// openRouterLimits fills the context, output and prices from the endpoints
// the route pins (flags win), asks for any the API did not report, chooses
// the review output allowance, and then sets the per-request cost bound.
func (w *initWizard) openRouterLimits() error {
	if raw, given := w.flags["max-output-tokens"]; given {
		if _, err := initTokens(remoteReviewMaxOutputTokens, 1<<31, "")(raw); err != nil {
			return initStopf(initExitUsage, "--max-output-tokens must be a whole number of at least %d tokens.", remoteReviewMaxOutputTokens)
		}
	}
	route, target, explicit := w.openRouterRoute(w.zdr)
	if w.zdr && explicit && w.openRouter.err == nil {
		for _, role := range route.short {
			model := w.roleModel(role)
			return initStopf(initExitUsage, "%v.", openRouterShortError(model, target, w.openRouter.mostOutput(model), " ("+w.openRouter.label()+")"))
		}
	}
	facts := route.facts
	context, output, capacityKnown := uint64(1<<63), uint64(1<<63), true
	input, outputPrice, pricesKnown := uint64(0), uint64(0), true
	for _, role := range []string{"generation", "verification"} {
		c, o, ok := facts[role].capacity(w.zdr)
		context, output, capacityKnown = min(context, c), min(output, o), capacityKnown && ok
		i, p, known := facts[role].prices(w.zdr)
		input, outputPrice, pricesKnown = max(input, i), max(outputPrice, p), pricesKnown && known
	}
	output = min(output, context)
	if capacityKnown && (context < openRouterMinContext || output < openRouterMinOutput) {
		return initStopf(initExitUsage, "OpenRouter lists only %d tokens of context and %d of output for these models (%s); a review needs at least 8192 and 4096. Choose larger models.", context, output, w.openRouter.label())
	}
	if capacityKnown {
		// A flag wins over the detected value; the output stays within the context.
		if raw, given := w.flags["context-tokens"]; given {
			value, err := initTokens(8192, 1<<31, "The context must be at least 8192 tokens.")(raw)
			if err != nil {
				return initStopf(initExitUsage, "--context-tokens: %v", err)
			}
			context, _ = strconv.ParseUint(value, 10, 64)
			output = min(output, context)
		}
		if raw, given := w.flags["output-tokens"]; given {
			value, err := initTokens(4096, context, fmt.Sprintf("The output limit must be from 4096 to %d tokens (the context).", context))(raw)
			if err != nil {
				return initStopf(initExitUsage, "--output-tokens: %v", err)
			}
			output, _ = strconv.ParseUint(value, 10, 64)
		}
		w.a.contextTokens, w.a.outputTokens = strconv.FormatUint(context, 10), strconv.FormatUint(output, 10)
		source := ", the smaller of the two models"
		if w.zdr {
			source = ", the smallest that any pinned endpoint of either model allows"
		}
		if _, given := w.flags["context-tokens"]; given {
			source = ""
		} else if _, given := w.flags["output-tokens"]; given {
			source = ""
		}
		w.tell("\n  ", "Limits: context "+w.a.contextTokens+" and output "+w.a.outputTokens+" tokens"+source+".")
	} else if err := w.capacities(); err != nil || w.a.contextTokens == "" {
		return err
	}
	if err := w.openRouterAllowance(route, target, explicit); err != nil {
		return err
	}
	flagged := false
	for _, name := range []string{"input-micro-usd-per-million-tokens", "output-micro-usd-per-million-tokens"} {
		_, given := w.flags[name]
		flagged = flagged || given
	}
	if !pricesKnown || flagged {
		return w.prices()
	}
	w.a.inputPrice, w.a.outputPrice = strconv.FormatUint(input, 10), strconv.FormatUint(outputPrice, 10)
	w.tell("  ", fmt.Sprintf("Prices: up to %s input and %s output per million tokens, the higher of the two models.", initFormatUSD(input), initFormatUSD(outputPrice)))
	return w.costLimit()
}

// openRouterAllowance chooses the review output allowance of an OpenRouter
// setup and says what it is: --max-output-tokens when given, otherwise the
// target within the declared output and the floor of the pinned endpoints.
func (w *initWizard) openRouterAllowance(route openRouterRoute, target uint64, explicit bool) error {
	output, _ := strconv.ParseUint(w.a.outputTokens, 10, 64)
	if explicit {
		if target > output {
			return initStopf(initExitUsage, "--max-output-tokens %d is more than the output limit of %d tokens; pass at most %d.", target, output, output)
		}
		w.say("  Each model request may write up to %d tokens (--max-output-tokens).", target)
		return nil
	}
	w.a.reviewOutput = min(route.floor, output)
	if w.zdr && w.openRouter.err == nil {
		for _, role := range route.short {
			w.tell("  ", fmt.Sprintf("%s has no zero-data-retention endpoint that allows %d output tokens, so its usable endpoints are pinned and each model request may write up to %d tokens.", w.roleModel(role), target, w.a.reviewOutput))
		}
		if len(route.short) != 0 {
			return nil
		}
	}
	w.tell("  ", fmt.Sprintf("Each model request may write up to %d tokens.", w.a.reviewOutput))
	return nil
}

// openRouterConsent is the single consent of an OpenRouter setup: the facts
// came from the API, so the operator states only what only they know.
func (w *initWizard) openRouterConsent() {
	retention := "every request requires zero data retention, so OpenRouter uses only zero-data-retention endpoints"
	if !w.zdr {
		retention = "Open Trestle does not require zero data retention, so a model provider may keep your prompts under its own terms"
	}
	w.a.extra = w.openRouterExtra()
	w.declare("declare-remote-route", "sending your source to OpenRouter", "docs/remote-model-review.md#openrouter", func() []string {
		return []string{
			"each review scans the selected source for secrets, then sends it to OpenRouter for " + w.a.generationModel + " and " + w.a.verificationModel,
			retention,
			"you have not turned on prompt logging for this key in your OpenRouter settings",
		}
	})
}

// openRouterExtra passes slug overrides through to the bootstrap.
func (w *initWizard) openRouterExtra() []string {
	extra := []string{}
	for _, role := range []string{"generation", "verification"} {
		if raw, ok := w.flags[role+"-provider-slug"]; ok {
			extra = append(extra, "--"+role+"-provider-slug", raw)
		}
	}
	return extra
}

// openRouterBootstrapProvider is the bootstrap provider of the chosen route.
func (w *initWizard) openRouterBootstrapProvider() string {
	if w.zdr {
		return "openrouter-zdr"
	}
	return "openrouter"
}

// initOpenRouterSetupKeys are the bootstrap providers a saved OpenRouter
// setup may name.
var initOpenRouterSetupKeys = []string{"openrouter-zdr", "openrouter"}

func initIsOpenRouterSetup(provider string) bool {
	return slices.Contains(initOpenRouterSetupKeys, provider)
}

// initRetentionNote labels where a setup sends source with its OpenRouter
// data-retention requirement. It never claims what a provider retains.
func initRetentionNote(retention string) string {
	switch retention {
	case "required_per_request":
		return ", zero data retention required on every request"
	case "not_required_by_open_trestle":
		return ", zero data retention not required by Open Trestle"
	}
	return ""
}
