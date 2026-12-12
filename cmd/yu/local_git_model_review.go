package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/georgejieh/da-yu/agentprofile"
	"github.com/georgejieh/da-yu/audit"
	"github.com/georgejieh/da-yu/diagnostics"
	"github.com/georgejieh/da-yu/internal/evidence"
	"github.com/georgejieh/da-yu/internal/gateway"
	"github.com/georgejieh/da-yu/internal/learning"
	"github.com/georgejieh/da-yu/internal/memory"
	"github.com/georgejieh/da-yu/internal/review"
	"github.com/georgejieh/da-yu/internal/scm"
	"github.com/georgejieh/da-yu/internal/secretscan"
	"github.com/georgejieh/da-yu/internal/wallclock"
	"github.com/georgejieh/da-yu/localreview"
	"github.com/georgejieh/da-yu/runtimecatalog"
	"github.com/georgejieh/da-yu/runtimeconfig"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
)

type localModelReviewOptions struct {
	objects, inventory, policy, tenant, repository, format string
	checkout, baseSelection, headSelection                 string
	investigation, retainedMemory                          string
	egress                                                 localreview.Egress
	objectStoreProfile                                     scm.LocalGitObjectStoreProfile
	timeout                                                time.Duration
	specialist                                             review.ContextSpecialist
	exitPolicy                                             localreview.ExitPolicy
	// specialists is the multi-specialist request; its zero value (mode none)
	// keeps the single-run path and output unchanged.
	specialists specialistRequest
	// strictness selects the confirmed findings text and Markdown output list
	// (--strictness, or --all for every finding).
	strictness diagnostics.Strictness
	// verbose adds the internal tokens to text output (--verbose).
	verbose bool
	// repositoryChecks runs the repository's own checks in the sandbox
	// before the model calls (--repository-checks); it is the caller's
	// consent.
	repositoryChecks bool
	// modelChecks asks the checker for tests of its verified findings and runs
	// them after the review (--model-checks); it needs repositoryChecks.
	modelChecks bool
	// note is the reviewer's note (--note) that every member's finder and
	// checker receive; empty means none.
	note string
}

// renderOptions are the text and Markdown options the flags select.
func (o localModelReviewOptions) renderOptions() localreview.RenderOptions {
	return localreview.RenderOptions{Strictness: o.strictness, Verbose: o.verbose}
}

// errUnknownModelReviewProfile is a usage error for a --profile (or --specialists)
// value that is not a packaged model-calling specialist profile.
type errUnknownModelReviewProfile struct{ value, flag string }

func (e errUnknownModelReviewProfile) Error() string {
	flag := e.flag
	if flag == "" {
		flag = "--profile"
	}
	return fmt.Sprintf("unknown %s %q; valid profile ids: %s", flag, e.value, strings.Join(review.ContextSpecialistProfileIDs(), ", "))
}

// Tests replace the sanitizers with fakes; production leaves both nil, and
// each review member then scans through a scan helper session of its own.
var localReviewGenerationSanitizer review.GenerationRequestSanitizer
var localReviewVerificationSanitizer review.VerificationRequestSanitizer

// localReviewScanner prepares this program's scan helper for one invocation
// and returns the opener of each member's session. Tests replace it.
var localReviewScanner = func(ctx context.Context, stderr io.Writer) (secretscan.ReviewSessionOpener, error) {
	config, err := secretscan.InstalledConfig(os.Getenv)
	if err != nil {
		return nil, err
	}
	return prepareReviewScanner(ctx, stderr, config)
}

// prepareReviewScanner fills the helper's cache on first use, with a notice,
// and returns the opener of a session with config.
func prepareReviewScanner(ctx context.Context, stderr io.Writer, config secretscan.SessionConfig) (secretscan.ReviewSessionOpener, error) {
	announce := func() {
		fmt.Fprintln(stderr, "Preparing the secret scanner for first use; this can take a minute.")
		reviewProgressOf(ctx).begin("Preparing the secret scanner", true)
	}
	err := secretscan.PrepareCache(ctx, config, announce)
	reviewProgressOf(ctx).end()
	if err != nil {
		return nil, err
	}
	return config.Opener(), nil
}

// reportScanner says why a review sent nothing because its scanner failed.
func reportScanner(stderr io.Writer, err error) {
	fmt.Fprintf(stderr, "yu: the secret scanner is not available, so nothing was sent to a model: %v\n", err)
}

// Tests replace the policy-approved model transport with an offline fake. Production
// leaves both empty, so the adapter uses its default bounded HTTPS client.
var localReviewModelHTTPClient *http.Client
var localReviewModelHTTPClientIdentity string

type localReviewClock struct{}

func (localReviewClock) Now() time.Time { return wallclock.Now() }
func parseLocalModelReview(args []string) (localModelReviewOptions, evidence.RepositoryIdentity, evidence.RevisionIdentity, evidence.RevisionIdentity, error) {
	var o localModelReviewOptions
	fail := func() (localModelReviewOptions, evidence.RepositoryIdentity, evidence.RevisionIdentity, evidence.RevisionIdentity, error) {
		return o, evidence.RepositoryIdentity{}, evidence.RevisionIdentity{}, evidence.RevisionIdentity{}, fmt.Errorf("invalid explicit model review intent")
	}
	// --all, --verbose, --repository-checks and --model-checks are the flags
	// without a value.
	// They are recognized only where a flag is expected, so a flag's value is
	// never taken for one.
	all, verbose, checks, modelChecks := false, false, false, false
	pairs := make([]string, 0, len(args))
	for index := 0; index < len(args); {
		if args[index] == "--all" || args[index] == "--verbose" || args[index] == "--repository-checks" || args[index] == "--model-checks" {
			seen := map[string]*bool{"--all": &all, "--verbose": &verbose, "--repository-checks": &checks, "--model-checks": &modelChecks}[args[index]]
			if *seen {
				return fail()
			}
			*seen, index = true, index+1
			continue
		}
		if index+1 >= len(args) {
			return fail()
		}
		pairs, index = append(pairs, args[index], args[index+1]), index+2
	}
	args = pairs
	sourceFlags := []string{"--objects-root", "--repository-authority", "--repository-namespace", "--repository-name", "--revision-algorithm", "--base-revision-digest", "--head-revision-digest"}
	allowed := map[string]bool{"--tenant": true, "--repository": true, "--route-inventory": true, "--runtime-policy": true, "--investigation-policy": true, "--retained-memory-input": true, "--egress": true, "--timeout": true, "--format": true, "--object-store": true, "--profile": true, "--exit-code-policy": true, "--specialists": true, "--max-specialists": true, "--note": true, "--strictness": true}
	for _, flag := range sourceFlags {
		allowed[flag] = true
	}
	allowed["--checkout"], allowed["--base"], allowed["--head"] = true, true, true
	if len(args) < 24 || len(args) > 44 || len(args)%2 != 0 {
		return fail()
	}
	values := map[string]string{}
	for i := 0; i < len(args); i += 2 {
		flag, value := args[i], args[i+1]
		if !allowed[flag] || value == "" || len(value) > 4096 || values[flag] != "" {
			return fail()
		}
		values[flag] = value
	}
	checkout := values["--checkout"] != ""
	if checkout {
		for _, flag := range []string{"--objects-root", "--revision-algorithm", "--base-revision-digest", "--head-revision-digest", "--object-store"} {
			if values[flag] != "" {
				return fail()
			}
		}
		if !checkoutSelection.MatchString(values["--base"]) || !checkoutSelection.MatchString(values["--head"]) {
			return fail()
		}
	} else if values["--base"] != "" || values["--head"] != "" {
		return fail()
	}
	for flag := range allowed {
		if checkout && (flag == "--objects-root" || flag == "--revision-algorithm" || flag == "--base-revision-digest" || flag == "--head-revision-digest") || !checkout && (flag == "--checkout" || flag == "--base" || flag == "--head") {
			continue
		}
		if flag != "--format" && flag != "--investigation-policy" && flag != "--retained-memory-input" && flag != "--object-store" && flag != "--profile" && flag != "--exit-code-policy" && flag != "--specialists" && flag != "--max-specialists" && flag != "--note" && flag != "--strictness" && values[flag] == "" {
			return fail()
		}
	}
	var source localGitChangeOptions
	var repository evidence.RepositoryIdentity
	var base, head evidence.RevisionIdentity
	var err error
	if checkout {
		repository, err = evidence.NewRepositoryIdentity(values["--repository-authority"], strings.Split(values["--repository-namespace"], "/"), values["--repository-name"])
	} else {
		sourceArgs := []string{}
		for _, flag := range sourceFlags {
			sourceArgs = append(sourceArgs, flag, values[flag])
		}
		source, repository, base, head, err = parseLocalGitChangeOptions(sourceArgs)
		if base.Identity() == head.Identity() {
			return fail()
		}
	}
	if err != nil {
		return fail()
	}
	if _, err := audit.NewReviewScope(values["--tenant"], values["--repository"], "intent-validation"); err != nil {
		return fail()
	}
	timeout, err := time.ParseDuration(values["--timeout"])
	if err != nil || timeout < time.Second || timeout > 15*time.Minute {
		return fail()
	}
	egress := localreview.Egress(values["--egress"])
	if egress != localreview.EgressLocalOnly && egress != localreview.EgressPolicyApproved {
		return fail()
	}
	if values["--retained-memory-input"] != "" && (values["--investigation-policy"] != "" || egress != localreview.EgressLocalOnly) {
		return fail()
	}
	// Investigation requests are not secret-scanned, so they stay on this
	// machine.
	if values["--investigation-policy"] != "" && egress != localreview.EgressLocalOnly {
		return fail()
	}
	format := values["--format"]
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "text" && format != "sarif" && format != "markdown" {
		return fail()
	}
	exitPolicy := localreview.ExitPolicyDefault
	if value := values["--exit-code-policy"]; value != "" {
		var ok bool
		if exitPolicy, ok = localreview.ParseExitPolicy(value); !ok {
			return fail()
		}
	}
	strictness := diagnostics.StrictnessStandard
	if value := values["--strictness"]; value != "" {
		var ok bool
		if strictness, ok = diagnostics.ParseStrictness(value); !ok {
			return fail()
		}
	}
	if all {
		// --all is --strictness all, so another level contradicts it.
		if values["--strictness"] != "" && strictness != diagnostics.StrictnessAll {
			return fail()
		}
		strictness = diagnostics.StrictnessAll
	}
	objectStoreProfile := scm.LocalGitObjectStoreProfile(values["--object-store"])
	if objectStoreProfile != "" && objectStoreProfile != scm.LocalGitObjectStoreProfileLooseOnly && objectStoreProfile != scm.LocalGitObjectStoreProfileLooseAndPackIndexV1 {
		return fail()
	}
	var specialist review.ContextSpecialist
	if profileID := values["--profile"]; profileID != "" {
		// A specialist applies to the direct generation request only; the
		// investigation has its own context contract.
		if values["--investigation-policy"] != "" {
			return fail()
		}
		specialist, err = review.NewContextSpecialist(profileID)
		if err != nil {
			return o, evidence.RepositoryIdentity{}, evidence.RevisionIdentity{}, evidence.RevisionIdentity{}, errUnknownModelReviewProfile{value: profileID}
		}
	}
	var specialists specialistRequest
	if values["--specialists"] != "" || values["--max-specialists"] != "" {
		// --profile is the single-specialist form; the set applies to the direct
		// generation path only, like --profile.
		if values["--profile"] != "" || values["--investigation-policy"] != "" {
			return fail()
		}
		specialists, err = parseSpecialistRequest(values["--specialists"], values["--max-specialists"])
		if err != nil {
			var unknownProfile errUnknownModelReviewProfile
			if errors.As(err, &unknownProfile) {
				return o, evidence.RepositoryIdentity{}, evidence.RevisionIdentity{}, evidence.RevisionIdentity{}, err
			}
			return fail()
		}
	}
	// The note travels in the direct context's stated intent; the
	// investigation has its own context contract.
	note, err := review.ReviewerNoteText(values["--note"])
	if err != nil || note != "" && values["--investigation-policy"] != "" {
		return fail()
	}
	o = localModelReviewOptions{objects: source.objectsRoot, inventory: values["--route-inventory"], policy: values["--runtime-policy"], tenant: values["--tenant"], repository: values["--repository"], format: format, investigation: values["--investigation-policy"], retainedMemory: values["--retained-memory-input"], egress: egress, objectStoreProfile: objectStoreProfile, timeout: timeout, specialist: specialist, exitPolicy: exitPolicy, specialists: specialists, note: note}
	o.checkout, o.baseSelection, o.headSelection = values["--checkout"], values["--base"], values["--head"]
	o.strictness, o.verbose, o.repositoryChecks, o.modelChecks = strictness, verbose, checks, modelChecks
	if modelChecks && !checks {
		return o, evidence.RepositoryIdentity{}, evidence.RevisionIdentity{}, evidence.RevisionIdentity{}, errModelChecksNeedChecks
	}
	// An investigation session takes no repository check outcomes.
	if checks && o.investigation != "" {
		return fail()
	}
	if checkout {
		o.objectStoreProfile = scm.LocalGitObjectStoreProfileLooseAndPackIndexV1
	}
	return o, repository, base, head, nil
}

// parseModelReviewTemplate parses the review command a setup saved. A checkout
// command may leave out --base and --head, since each review sets them; the
// options then name no commits. Setups saved by earlier versions carry both.
func parseModelReviewTemplate(args []string) (localModelReviewOptions, evidence.RepositoryIdentity, error) {
	commits := slices.Contains(args, "--base") || slices.Contains(args, "--head")
	if !commits {
		args = append(slices.Clone(args), "--base", "HEAD", "--head", "HEAD")
	}
	options, repository, _, _, err := parseLocalModelReview(args)
	if !commits {
		options.baseSelection, options.headSelection = "", ""
	}
	return options, repository, err
}

// errModelChecksNeedChecks is the usage error of --model-checks without the
// repository checks.
var errModelChecksNeedChecks = errors.New("--model-checks needs the repository checks: pass --repository-checks too, so the checker writes tests only where the repository's own tests ran")

func runLocalGitModelReview(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return runLocalGitModelReviewObserved(ctx, args, stdout, stderr, nil)
}

// modelReviewObserver receives a finished review's outcome just before the
// result is written, and returns the marks the result shows.
type modelReviewObserver func(modelReviewOutcome) findingMarks

// findingMarks are what the review state says of a review's findings, by
// identity: keys is each tracked finding key, ignored the reason of each
// finding that matches a finding you ignored, and resembles the key of the
// ignored finding each reported finding resembles. incremental is what a
// review since your last review of the branch carried from it. Any may be
// nil.
type findingMarks struct {
	keys, ignored, resembles map[string]string
	incremental              *localreview.Incremental
}

// modelReviewOutcome is what a finished review tells an in-process caller,
// such as `yu review`: the result status and the number of confirmed
// findings. It carries no source, prompt or model reply.
type modelReviewOutcome struct {
	status   string
	findings int
	// advisory is set for a review with findings none of which blocks CI:
	// each is low severity or pre-existing (ci_disposition inconclusive).
	advisory bool
	// regressions counts the tests the repository's own checks proved
	// broken.
	regressions int
	// view is the result as a person reads it on a terminal.
	view *reviewView
	// unfinished names each reviewer of a set that ran but did not finish,
	// with its failure.
	unfinished []string
	// recheck sends the recheck of a review since your last review of the
	// branch (see review_recheck.go); nil for any other review.
	recheck recheckRunner
}

// advisoryOutcomeNote follows the finished-review line of an advisory review.
const advisoryOutcomeNote = " None of them blocks CI: each is low severity or on lines the change did not touch."

// observeModelResult reports a single run's result, made with the routes of
// inventory and with recheck, to observe, when set, and returns the result
// with the findings observe ignored marked and the findings it carried added,
// and its render options with the keys observe returned. The outcome's view
// follows the marked result.
func observeModelResult(observe modelReviewObserver, result localreview.Result, inventory runtimeconfig.RouteInventory, recheck recheckRunner, render localreview.RenderOptions) (localreview.Result, localreview.RenderOptions) {
	if observe == nil {
		return result, render
	}
	report, err := result.Report()
	if err != nil {
		return result, render
	}
	outcome := modelReviewOutcome{status: report.Status, findings: len(report.Findings), advisory: report.Status == "findings" && report.CIDisposition == "inconclusive", view: singleReviewView(report), recheck: recheck}
	outcome.view.routes = inventoryRoutes(inventory)
	if report.CheckRegressions != nil {
		outcome.regressions = report.CheckRegressions.Count
	}
	marks := observe(outcome)
	render.Keys, render.Resembles = marks.keys, marks.resembles
	result = localreview.WithCarriedFindings(localreview.WithIgnoredFindings(result, marks.keys, marks.ignored), marks.incremental)
	if report, err := result.Report(); err == nil {
		outcome.view.ci, outcome.view.ignored, outcome.view.incremental = report.CIDisposition, report.IgnoredReasons(), report.Incremental
	}
	return result, render
}

// runLocalGitModelReviewObserved is `yu local-git model-review`; observe,
// when set, receives the outcome just before the result is written.
func runLocalGitModelReviewObserved(ctx context.Context, args []string, stdout, stderr io.Writer, observe modelReviewObserver) int {
	options, repository, base, head, err := parseLocalModelReview(args)
	if err != nil {
		var unknownProfile errUnknownModelReviewProfile
		if errors.As(err, &unknownProfile) {
			fmt.Fprintln(stderr, unknownProfile.Error())
		}
		if errors.Is(err, errModelChecksNeedChecks) {
			fmt.Fprintln(stderr, err.Error())
		}
		writeLocalGitModelReviewUsage(stderr)
		return 2
	}
	// Check regressions are reported whatever the model review did, so every
	// result takes the ones that ran.
	var checks *review.CheckRuns
	var advisories *localreview.DependencyAdvisories
	unstarted := func(status string) int {
		result, err := localreview.NewUnstartedSpecialistResult(status, options.objectStoreProfile, options.specialist)
		if err != nil {
			return 1
		}
		result = localreview.WithDependencyAdvisories(localreview.WithReviewConfig(localreview.WithCheckRegressions(result, checks), reviewConfigOf(ctx)), advisories)
		result, render := observeModelResult(observe, result, runtimeconfig.RouteInventory{}, nil, options.renderOptions())
		return writeLocalModelResultWithOptions(options.format, options.exitPolicy, render, result, stdout, stderr)
	}
	if ctx == nil {
		if options.specialists.active() {
			return runLocalModelReviewSet(nil, nil, options, localModelReviewInputs{}, "failed", stdout, stderr, observe)
		}
		return unstarted("failed")
	}
	if ctx.Err() != nil {
		if options.specialists.active() {
			return runLocalModelReviewSet(ctx, ctx, options, localModelReviewInputs{}, "canceled", stdout, stderr, observe)
		}
		return unstarted("canceled")
	}
	// A caller that supplies progress owns it; otherwise it lasts for this run,
	// and standard output stops it before the first byte of the result.
	if reviewProgressOf(ctx) == nil {
		if progress := startReviewProgress(stderr); progress != nil {
			defer progress.stop()
			ctx = withReviewProgress(ctx, progress)
			stdout, stderr = stopWriter{progress, stdout}, progressWriter{progress, stderr}
		}
	}
	execution, cancel := context.WithTimeout(ctx, options.timeout)
	defer cancel()
	inputs, status := prepareLocalModelReview(execution, &options, repository, base, head, stderr)
	defer inputs.index.close()
	defer saveTokenRatios(ctx, inputs.tokensPath, inputs.tokens)
	checks, advisories = inputs.checks, inputs.advisories
	if status == "" {
		inputs.spending = newReviewSpending(inputs, options, stderr)
		inputs.chatGPT = newPlanReview(inputs, stderr)
	}
	if options.specialists.active() {
		return runLocalModelReviewSet(ctx, execution, options, inputs, status, stdout, stderr, observe)
	}
	if status != "" {
		return unstarted(status)
	}
	member, ok := runLocalModelReviewMember(ctx, execution, options, inputs, options.specialist, false)
	if !ok {
		return 1
	}
	var modelChecks *localreview.ModelWrittenChecks
	if options.modelChecks {
		// A review alone asks for checks as a review set does, for its
		// findings in the rank its result records.
		members := []localModelReviewMember{member}
		report, _ := member.result.Report()
		modelChecks = writeModelChecks(execution, options, inputs, members, report.Ranked, stderr)
		member = members[0]
	}
	result := localreview.WithDependencyAdvisories(localreview.WithReviewConfig(localreview.WithModelWrittenChecks(localreview.WithCheckRegressions(member.result, checks), modelChecks), reviewConfigOf(ctx)), inputs.advisories)
	reviewProgressOf(ctx).finish()
	if member.partialCheckout {
		fmt.Fprintln(stderr, partialCheckoutHint)
	}
	// The recheck runs in observe, so the spending lines follow it.
	result, render := observeModelResult(observe, result, inputs.inventory, newRecheckRunner(execution, options, inputs), options.renderOptions())
	inputs.spending.finish()
	return writeLocalModelResultWithOptions(options.format, options.exitPolicy, render, result, stdout, stderr)
}

// localModelReviewInputs is the protected configuration and pinned revisions
// that every member of one invocation shares.
type localModelReviewInputs struct {
	inventory           runtimeconfig.RouteInventory
	policy              runtimeconfig.RuntimePolicy
	investigationPolicy review.InvestigationPolicy
	retainedInput       *runtimeconfig.RetainedMemoryInput
	repository          evidence.RepositoryIdentity
	base, head          evidence.RevisionIdentity
	// policyTree is the commit the review reads its instruction files,
	// enforced checks and style configuration from when it is not the base
	// (see reviewPolicyTree), or zero.
	policyTree evidence.RevisionIdentity
	// sinceLast is set for a review of the commits since your last review of
	// the branch, which classifies no finding as pre-existing.
	sinceLast bool
	// pathFilters are the paths.exclude globs, and pathInstructions the
	// instructions, of the review config that yu review read from the
	// policy tree; nil without one.
	pathFilters      []string
	pathInstructions []review.PathInstruction
	// learnings are the enabled learnings yu review read from the review
	// state; nil without any.
	learnings []learning.Learning
	// linkedIssues are the linked issues yu review read, or a discussion
	// took from the review's record; nil without any. linkedIssuesNotListed
	// counts those past the listed ones.
	linkedIssues          []localreview.LinkedIssue
	linkedIssuesNotListed int
	// spending checks and records the spend of each member run; nil when no
	// route uses an API key.
	spending *reviewSpending
	// chatGPT refuses a member run while the ChatGPT plan is paused; nil
	// when no route uses the plan.
	chatGPT *planReview
	// index is the repository index the review reads context from; nil for
	// an investigation or when the objects have no usable index.
	index *reviewIndexContext
	// checks are the repository's check runs, or nil when none ran.
	checks *review.CheckRuns
	// advisories are the dependency advisory check's outcome, or nil when the
	// change touches no lock file or no check ran.
	advisories *localreview.DependencyAdvisories
	// checkFrameworks are the test frameworks whose checks ran, in which the
	// checker is asked for model-written checks; nil when none are asked for.
	checkFrameworks []string
	// scanner opens each member's scan helper session; nil only when tests
	// replace the sanitizers.
	scanner secretscan.ReviewSessionOpener
	// tokens estimates request tokens for every member, loaded from and saved
	// to tokensPath, the setup's token-ratios.json, when there is one.
	tokens     *gateway.TokenEstimator
	tokensPath string
	// budgetTokens holds the ratios of tokens when the review started, which
	// size every member's source budget.
	budgetTokens *gateway.TokenEstimator
}

// prepareLocalModelReview loads protected configuration and resolves the source
// before any session exists. A non-empty status is the unstarted result status.
func prepareLocalModelReview(execution context.Context, options *localModelReviewOptions, repository evidence.RepositoryIdentity, base, head evidence.RevisionIdentity, stderr io.Writer) (localModelReviewInputs, string) {
	inputs := localModelReviewInputs{repository: repository}
	inventory, policy, err := runtimeconfig.LoadProtectedConfiguration(execution, options.inventory, options.policy)
	if err != nil {
		if execution.Err() != nil {
			return inputs, "canceled"
		}
		return inputs, "refused"
	}
	if execution.Err() != nil {
		return inputs, "canceled"
	}
	inputs.inventory, inputs.policy = inventory, policy
	inputs.tokensPath = tokenRatiosPath(options.inventory)
	inputs.tokens = loadTokenRatios(inputs.tokensPath)
	inputs.budgetTokens = inputs.tokens.Copy()
	if options.investigation != "" {
		inputs.investigationPolicy, err = runtimeconfig.LoadProtectedInvestigationPolicy(execution, options.investigation)
		if err != nil || inputs.investigationPolicy.ValidateRuntimeBudget(policy.Budget()) != nil {
			if execution.Err() != nil {
				return inputs, "canceled"
			}
			return inputs, "refused"
		}
		if execution.Err() != nil {
			return inputs, "canceled"
		}
	}
	if options.checkout != "" {
		source, err := resolveLocalCheckout(execution, options.checkout, options.baseSelection, options.headSelection)
		if err != nil {
			if execution.Err() != nil {
				return inputs, "canceled"
			}
			var unavailable errCheckoutCommitUnavailable
			if errors.As(err, &unavailable) {
				fmt.Fprintln(stderr, unavailable.hint())
			}
			return inputs, "incomplete"
		}
		options.objects = source.objects
		base, err = evidence.NewRevisionIdentity(evidence.RevisionKindGitCommit, evidence.RevisionAlgorithm(source.algorithm), source.base)
		if err != nil {
			return inputs, "incomplete"
		}
		head, err = evidence.NewRevisionIdentity(evidence.RevisionKindGitCommit, evidence.RevisionAlgorithm(source.algorithm), source.head)
		if err != nil {
			return inputs, "incomplete"
		}
		policy, _ := reviewPolicyTree(execution, options.checkout, source.base, source.head)
		// The base of a review since your last review is a commit of the
		// branch, so the tree yu review chose must still be the one.
		pinned := sinceLastPolicyTree(execution)
		if pinned != "" && policy != pinned {
			return inputs, "refused"
		}
		inputs.sinceLast = pinned != ""
		if policy != source.base {
			if inputs.policyTree, err = evidence.NewRevisionIdentity(evidence.RevisionKindGitCommit, evidence.RevisionAlgorithm(source.algorithm), policy); err != nil {
				return inputs, "incomplete"
			}
		}
	}
	inputs.base, inputs.head = base, head
	if options.investigation == "" {
		inputs.pathFilters, inputs.pathInstructions, inputs.learnings = reviewPathFiltersOf(execution), reviewPathInstructionsOf(execution), reviewLearningsOf(execution)
		inputs.linkedIssues, inputs.linkedIssuesNotListed = reviewLinkedIssuesOf(execution)
		inputs.index = prepareReviewIndex(execution, openReviewIndexSession(execution, *options, base), base, head, inputs.policyTree, stderr)
	}
	if options.repositoryChecks && options.objects != "" {
		inputs.checks, inputs.checkFrameworks, inputs.advisories = runRepositoryChecks(execution, options.objects, base, head, inputs.index, options.modelChecks, stderr)
		if execution.Err() != nil {
			return inputs, "canceled"
		}
	}
	if options.retainedMemory != "" {
		scope, scopeErr := memory.NewScope(options.tenant, options.repository, "local-reviewer", memory.RefVisibilityExact, head.Identity(), []string{"."})
		if scopeErr != nil {
			if execution.Err() != nil {
				return inputs, "canceled"
			}
			return inputs, "refused"
		}
		input, loadErr := runtimeconfig.LoadProtectedRetainedMemoryInput(execution, options.retainedMemory, scope, repository, policy, localReviewClock{}.Now())
		if execution.Err() != nil {
			return inputs, "canceled"
		}
		if loadErr != nil {
			return inputs, "refused"
		}
		inputs.retainedInput = &input
	}
	if localReviewGenerationSanitizer == nil || localReviewVerificationSanitizer == nil {
		opener, err := localReviewScanner(execution, stderr)
		if err != nil {
			if execution.Err() != nil {
				return inputs, "canceled"
			}
			reportScanner(stderr, err)
			return inputs, "refused"
		}
		inputs.scanner = func(ctx context.Context) (secretscan.ReviewSession, error) {
			session, err := opener(ctx)
			if err != nil && ctx.Err() == nil {
				reportScanner(stderr, err)
			}
			return session, err
		}
	}
	return inputs, ""
}

// localModelReviewMember is one terminal review run of an invocation.
type localModelReviewMember struct {
	specialist      review.ContextSpecialist
	result          localreview.Result
	features        agentprofile.ChangeFeatures
	hasFeatures     bool
	partialCheckout bool
	// styleConfigUnread counts base style configuration files the features
	// could not carry.
	styleConfigUnread int
	// open, when set, is its review session kept open after a run that
	// succeeded with findings, so that its checker can be asked for
	// model-written checks once the invocation's findings are ranked;
	// closeMember closes it.
	open *openMemberSession
}

// openMemberSession is a member's review session kept open after its run,
// with what closing it needs.
type openMemberSession struct {
	session  *localreview.Session
	prepared runtimecatalog.PreparedReviewRun
	runID    string
	close    func() error
	runErr   error
	// recorded is set once the run's spend is in the usage ledger, and
	// closed once the session is closed, so a copy of the member closes it
	// once.
	recorded, closed bool
}

// closeMember closes a member's open session, if any. A run that failed, or
// a session that does not close, leaves the member the session's failure
// result, an unknown state rather than a claim that no work started; drain
// failure retains ownership, and there is no reaper. The run's spend is
// recorded when it was not yet.
func closeMember(inputs localModelReviewInputs, member *localModelReviewMember) {
	open := member.open
	member.open = nil
	if open == nil || open.closed {
		return
	}
	open.closed = true
	if closeErr := open.close(); closeErr != nil || open.runErr != nil {
		member.result = open.session.FailureResult()
	}
	if !open.recorded {
		// The ledger entry uses the result's settled cost when its usage is
		// known, and otherwise the requests the session saw sent, at their
		// reservation.
		inputs.spending.record(open.runID, member.result, open.session.SpendObservation())
	}
}

// keepsMemberOpen reports whether a member's session stays open after its
// run for model-written checks: they were asked for, a test framework ran,
// and the run succeeded with findings.
func keepsMemberOpen(options localModelReviewOptions, inputs localModelReviewInputs, result localreview.Result, runErr error) bool {
	if !options.modelChecks || inputs.checkFrameworks == nil || options.investigation != "" || runErr != nil {
		return false
	}
	report, err := result.Report()
	return err == nil && report.RunStatus == "succeeded" && len(report.Findings) > 0
}

// runLocalModelReviewMember runs one review session to a terminal result under
// execution. It owns and closes its own objects root, scan helper session and
// review session; the scan session opens first and closes last, and a scan
// session that fails at its close fails the member. ok is false
// only when not even an unstarted result could be constructed. When
// wantFeatures is set, the change features are read back from the run's own
// recorded change and analysis artifacts before the session closes. A
// session that keepsMemberOpen holds stays open, with its run's spend
// recorded, until closeMember.
func runLocalModelReviewMember(ctx, execution context.Context, options localModelReviewOptions, inputs localModelReviewInputs, specialist review.ContextSpecialist, wantFeatures bool) (localModelReviewMember, bool) {
	member := localModelReviewMember{specialist: specialist}
	unstarted := func(status string) (localModelReviewMember, bool) {
		result, err := localreview.NewUnstartedSpecialistResult(status, options.objectStoreProfile, specialist)
		if err != nil {
			return member, false
		}
		member.result = result
		return member, true
	}
	// A key at or over its spending limit refuses the run here, before the
	// objects root is opened, any credential is read or any request is sent.
	if inputs.spending.refuse() {
		result, err := localreview.NewSpendingLimitRefusalResult(options.objectStoreProfile, specialist)
		if err != nil {
			return member, false
		}
		member.result = result
		return member, true
	}
	// A ChatGPT plan whose usage limit is reached refuses the run before any
	// request is sent.
	if inputs.chatGPT.refuse(execution) {
		return unstarted("refused")
	}
	sessionOptions, closeScan, status := memberSessionOptions(execution, options, inputs)
	if status != "" {
		return unstarted(status)
	}
	name := ""
	if options.specialists.active() {
		name = memberLabel(specialist)
	}
	progress := reviewProgressOf(ctx)
	progress.startMember(name)
	sessionOptions.Progress = progress.memberEvents(name)
	session, closeSession, scope, prepared, status := prepareMemberSession(execution, options, inputs, sessionOptions, closeScan, func(o localreview.SessionOptions) (*localreview.Session, error) {
		if options.investigation != "" {
			return localreview.NewInvestigationSession(o, inputs.investigationPolicy)
		} else if !specialist.IsZero() {
			return localreview.NewSpecialistSession(o, specialist)
		}
		return localreview.NewSession(o)
	})
	if status != "" {
		return unstarted(status)
	}
	result, runErr := session.Run(execution, prepared)
	if wantFeatures && runErr == nil && execution.Err() == nil {
		// Read-only replay of this run's own recorded artifacts; no model call.
		if features, unread, err := session.ChangeFeatures(execution, prepared); err == nil {
			member.features, member.hasFeatures, member.styleConfigUnread = features, true, len(unread)
		}
	}
	if options.checkout != "" && result.CIDisposition() == "inconclusive" && runErr == nil && result.IncompleteSourceRead() && checkoutIsPartialClone(ctx, options.checkout) {
		member.partialCheckout = true
	}
	member.result = result
	member.open = &openMemberSession{session: session, prepared: prepared, runID: scope.ReviewRunID(), close: closeSession, runErr: runErr}
	if keepsMemberOpen(options, inputs, result, runErr) {
		// The run's spend is recorded now, so the limit check of a later
		// member counts it; its check requests are recorded when sent.
		inputs.spending.record(scope.ReviewRunID(), result, session.SpendObservation())
		member.open.recorded = true
		return member, true
	}
	closeMember(inputs, &member)
	// A run that reached the plan's usage limit says so, with its wait.
	inputs.chatGPT.finish(execution)
	return member, true
}

// memberSessionOptions opens the objects root, the credential resolver and
// the scan helper session of one run and returns the run's session options
// and the scan session's close. A non-empty status is the unstarted status
// of a run that cannot open them; nothing stays open then.
func memberSessionOptions(execution context.Context, options localModelReviewOptions, inputs localModelReviewInputs) (localreview.SessionOptions, func() error, string) {
	objects, err := os.OpenRoot(options.objects)
	if err != nil {
		return localreview.SessionOptions{}, nil, "incomplete"
	}
	credentials, err := newReviewCredentials(localReviewCredentialLookup)
	if err != nil {
		_ = objects.Close()
		return localreview.SessionOptions{}, nil, "failed"
	}
	credentials.plan = inputs.chatGPT
	var scan secretscan.ReviewSession
	if inputs.scanner != nil {
		if scan, err = inputs.scanner(execution); err != nil {
			_ = objects.Close()
			if execution.Err() != nil {
				return localreview.SessionOptions{}, nil, "canceled"
			}
			return localreview.SessionOptions{}, nil, "refused"
		}
	}
	closeScan := func() error {
		if scan == nil {
			return nil
		}
		return scan.Close()
	}
	sessionOptions := localreview.SessionOptions{TenantID: options.tenant, RepositoryID: options.repository, Repository: inputs.repository, ObjectsRoot: objects, ObjectStoreProfile: options.objectStoreProfile, Inventory: inputs.inventory, Policy: inputs.policy, Egress: options.egress, Credentials: credentials, Clock: localReviewClock{}, Timeout: options.timeout, RetainedMemoryInput: inputs.retainedInput, CheckRuns: inputs.checks, ModelCheckFrameworks: inputs.checkFrameworks, ReviewerNote: options.note, Scanner: scan, GenerationSanitizer: localReviewGenerationSanitizer, VerificationSanitizer: localReviewVerificationSanitizer, AnswerRetry: inputs.spending.allowAnswerRetry, Tokens: inputs.tokens, BudgetTokens: inputs.budgetTokens}
	if options.egress == localreview.EgressPolicyApproved {
		sessionOptions.ModelHTTPClient, sessionOptions.ModelHTTPClientIdentity = localReviewModelHTTPClient, localReviewModelHTTPClientIdentity
	}
	if inputs.index != nil {
		sessionOptions.IndexContext = inputs.index
	}
	if options.investigation == "" {
		sessionOptions.PolicyTree, sessionOptions.PathFilters, sessionOptions.PathInstructions = inputs.policyTree, inputs.pathFilters, inputs.pathInstructions
		sessionOptions.NoPreExisting = inputs.sinceLast
		sessionOptions.Learnings = inputs.learnings
		sessionOptions.LinkedIssues, sessionOptions.LinkedIssuesNotListed = inputs.linkedIssues, inputs.linkedIssuesNotListed
	}
	if options.objectStoreProfile == scm.LocalGitObjectStoreProfileLooseAndPackIndexV1 {
		sessionOptions.ObjectAlgorithm = inputs.base.Algorithm()
	}
	if change := uncommittedChangeOf(execution); change != nil && options.checkout != "" {
		sessionOptions.OverlayObjectsRoot = change.root
		if inputs.head.Digest() == change.head {
			sessionOptions.UncommittedHead = inputs.head
		}
	}
	return sessionOptions, closeScan, ""
}

// prepareMemberSession makes a run's session from sessionOptions with
// newSession and prepares the run in a fresh scope. On success the session
// owns the objects root, and closeSession closes the session, then the scan
// session. A non-empty status is the unstarted status; nothing stays open
// then.
func prepareMemberSession(execution context.Context, options localModelReviewOptions, inputs localModelReviewInputs, sessionOptions localreview.SessionOptions, closeScan func() error, newSession func(localreview.SessionOptions) (*localreview.Session, error)) (session *localreview.Session, closeSession func() error, scope audit.ReviewScope, prepared runtimecatalog.PreparedReviewRun, status string) {
	session, err := newSession(sessionOptions)
	if err != nil {
		if closeErr := errors.Join(sessionOptions.ObjectsRoot.Close(), closeScan()); closeErr != nil {
			return nil, nil, scope, prepared, "failed"
		}
		if execution.Err() != nil {
			return nil, nil, scope, prepared, "canceled"
		}
		if errors.Is(err, localreview.ErrUnsupportedSource) {
			return nil, nil, scope, prepared, "incomplete"
		}
		return nil, nil, scope, prepared, "refused"
	}
	closeSession = func() error {
		cleanup, stop := context.WithTimeout(context.Background(), localModelCleanupTimeout(options.timeout))
		defer stop()
		return errors.Join(session.Close(cleanup), closeScan())
	}
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		_ = closeSession()
		return nil, nil, scope, prepared, "failed"
	}
	hostID := hex.EncodeToString(nonce)
	if scope, err = audit.NewReviewScope(options.tenant, options.repository, "local-"+hostID); err != nil {
		_ = closeSession()
		return nil, nil, scope, prepared, "failed"
	}
	if prepared, err = session.Prepare(execution, scope, hostID, inputs.base, inputs.head); err != nil {
		if closeSession() != nil {
			return nil, nil, scope, prepared, "failed"
		}
		if execution.Err() != nil {
			return nil, nil, scope, prepared, "canceled"
		}
		return nil, nil, scope, prepared, "refused"
	}
	return session, closeSession, scope, prepared, ""
}
func localModelCleanupTimeout(configured time.Duration) time.Duration {
	if configured < 3*time.Second {
		return 3 * time.Second
	}
	return configured
}
func writeLocalModelResult(format string, result localreview.Result, stdout, stderr io.Writer) int {
	return writeLocalModelResultWithPolicy(format, localreview.ExitPolicyDefault, result, stdout, stderr)
}
func writeLocalModelResultWithPolicy(format string, policy localreview.ExitPolicy, result localreview.Result, stdout, stderr io.Writer) int {
	return writeLocalModelResultWithOptions(format, policy, localreview.RenderOptions{}, result, stdout, stderr)
}

// writeLocalModelResultWithOptions writes one result in format (json, text,
// sarif or markdown); options apply to text and Markdown, and its keys to
// SARIF too.
func writeLocalModelResultWithOptions(format string, policy localreview.ExitPolicy, options localreview.RenderOptions, result localreview.Result, stdout, stderr io.Writer) int {
	var err error
	if format == "text" {
		err = localreview.RenderResultWithOptions(stdout, result, options)
	} else if format == "markdown" {
		err = localreview.RenderResultMarkdown(stdout, result, options)
	} else {
		var encoded []byte
		if format == "sarif" {
			encoded, err = encodeModelReviewSARIF(result, options.Keys)
		} else {
			encoded, err = localreview.EncodeResult(result)
		}
		if err == nil {
			var n int
			n, err = stdout.Write(encoded)
			if err == nil && n != len(encoded) {
				err = io.ErrShortWrite
			}
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "write result: failed")
		return 1
	}
	return result.ExitCodeFor(policy)
}
func writeLocalGitModelReviewUsage(stderr io.Writer) {
	fmt.Fprintln(stderr, "usage: yu local-git model-review --objects-root PATH --repository-authority AUTHORITY --repository-namespace SEGMENT[/SEGMENT...] --repository-name NAME --revision-algorithm sha1|sha256 --base-revision-digest HEX --head-revision-digest HEX --tenant ID --repository ID --route-inventory PATH --runtime-policy PATH --egress local-only|policy-approved --timeout DURATION [--object-store loose-only|loose-and-pack-index-v1] [--format json|text|sarif|markdown] [--strictness serious|standard|all | --all] [--verbose] [--repository-checks [--model-checks]] [--exit-code-policy default|findings|strict|always-zero] [--investigation-policy PATH | --retained-memory-input PATH] [--profile PROFILE_ID | --specialists auto|none|ID[,ID...] [--max-specialists N]] [--note TEXT]")
	fmt.Fprintln(stderr, "       checkout source alternative: --checkout PATH --base FULL_REF_OR_COMMIT --head FULL_REF_OR_COMMIT (replaces --objects-root and revision flags)")
	fmt.Fprintln(stderr, "       --repository-checks runs the repository's own tests for the change in a sandbox first and gives the outcomes to the models; a test regression is reported and blocks even without them; see docs/repository-checks.md")
	fmt.Fprintln(stderr, "       --model-checks also asks the checker to write a test for each of up to 3 verified findings and keeps those that pass on base and fail on head; they never change the status")
	fmt.Fprintln(stderr, "       --note gives the finder and the checker up to 4 KiB of context from you, such as what the change must do or what to focus on; it is unverified and never evidence, and it is secret-scanned before it is sent")
}
