package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/georgejieh/open-trestle/internal/checksandbox"
	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/internal/repochecks"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/internal/scm"
	"github.com/georgejieh/open-trestle/localreview"
)

// Consent to run a repository's own tests and linters is stored per setup
// in checks.json, a protected 0600 file, with the identity of the
// repository it was given for. Without it, or for another repository, a
// review asks; with it the stored answer holds until `trestle checks
// on|off` changes it.

const checksConsentContract = "open-trestle/repository-checks-consent"

const checksQuestion = "Run this repository's tests inside a sandbox on this machine? It has no network and no access to your home folder or keys."

type checksConsent struct {
	Contract   string `json:"contract"`
	Version    int    `json:"schema_version"`
	Repository string `json:"repository"`
	Allowed    bool   `json:"allowed"`
	RecordedAt string `json:"recorded_at"`
}

// checksRepository identifies the repository of checkout by its root
// commits, which another repository cloned into the same folder does not
// share: the SHA-256 of their sorted IDs. It is "" when there is no commit
// or Git cannot read them.
func checksRepository(ctx context.Context, checkout string) string {
	roots, truncated, err := initGit(ctx, checkout, "rev-list", "--max-parents=0", "HEAD")
	if err != nil || truncated || strings.TrimSpace(roots) == "" {
		return ""
	}
	ids := strings.Fields(roots)
	slices.Sort(ids)
	digest := sha256.Sum256([]byte(strings.Join(ids, "\n")))
	return hex.EncodeToString(digest[:])
}

// readChecksConsent returns the answer stored for repository, and false
// when there is none, it was given for another repository, or it cannot be
// trusted.
func readChecksConsent(dir, repository string) (allowed, decided bool) {
	content, err := readSetupBootstrapFile(filepath.Join(dir, "checks.json"))
	if err != nil || repository == "" {
		return false, false
	}
	var consent checksConsent
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&consent) != nil || decoder.Decode(&struct{}{}) != io.EOF || consent.Contract != checksConsentContract || consent.Version != 1 || consent.Repository != repository {
		return false, false
	}
	if _, err := time.Parse(time.RFC3339, consent.RecordedAt); err != nil {
		return false, false
	}
	return consent.Allowed, true
}

func writeChecksConsent(ctx context.Context, dir, repository string, allowed bool) error {
	if repository == "" {
		return errors.New("the repository has no commit to recognise it by")
	}
	encoded, err := json.Marshal(checksConsent{Contract: checksConsentContract, Version: 1, Repository: repository, Allowed: allowed, RecordedAt: time.Now().UTC().Format(time.RFC3339)})
	if err != nil {
		return err
	}
	return replaceProtectedFile(context.WithoutCancel(ctx), filepath.Join(dir, "checks.json"), append(encoded, '\n'))
}

func writeChecksUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: trestle checks on|off|status [--directory PATH]")
	fmt.Fprintln(w, "       allow or stop running this repository's own tests in a sandbox before each review; see docs/repository-checks.md")
	fmt.Fprintln(w, "       trestle checks advisories update [--yes]")
	fmt.Fprintln(w, "       download the advisory databases for this repository's lock files, which the dependency advisory check reads offline")
}

// runChecks is `trestle checks on|off|status`.
func runChecks(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		writeChecksUsage(stdout)
		return 0
	}
	directory := ""
	if len(args) == 3 && args[1] == "--directory" {
		directory, args = args[2], args[:1]
	}
	if len(args) != 1 || args[0] != "on" && args[0] != "off" && args[0] != "status" {
		writeChecksUsage(stderr)
		return 2
	}
	checkout, err := findRepositoryCheckout(ctx)
	if err != nil {
		return commandFail(stderr, 2, "checks", "this folder is not inside a Git checkout, or git is not installed. Nothing was changed.", "cd REPOSITORY && trestle checks "+args[0])
	}
	dir := discoverSetupDirectory(ctx, checkout)
	if directory != "" {
		if dir, err = initValidateDirectory(directory); err != nil {
			fmt.Fprintln(stderr, "trestle checks: --directory: "+err.Error())
			return 2
		}
	}
	if !setupExists(dir) {
		return commandFail(stderr, 3, "checks", fmt.Sprintf("this repository has no Open Trestle setup yet (looked in %s). Nothing was changed.", initDisplayPath(dir)), "trestle init")
	}
	repository := checksRepository(ctx, checkout)
	switch args[0] {
	case "on", "off":
		if err := writeChecksConsent(ctx, dir, repository, args[0] == "on"); err != nil {
			return commandFail(stderr, 4, "checks", fmt.Sprintf("the answer could not be saved in %s (%v). The earlier answer stays.", initDisplayPath(dir), err))
		}
	}
	if args[0] == "off" {
		if err := checksandbox.RemoveToolchainGrants(); err != nil {
			commandFail(stderr, 0, "checks", fmt.Sprintf("some toolchain folders still grant the sandbox read access (%v). Checks are off, and running this again retries.", withoutHomeFolder(err.Error())), "trestle checks off")
		}
	}
	allowed, decided := readChecksConsent(dir, repository)
	sandbox := checksandbox.Available()
	if p := newOutPrinter(ctx, stdout); p.terminal {
		checksStatusTerminal(p, allowed, decided, sandbox)
		return 0
	}
	switch {
	case !decided:
		fmt.Fprintln(stdout, "Repository checks: not decided yet. The next review asks before it runs any.")
	case allowed:
		fmt.Fprintln(stdout, "Repository checks: on. Each review runs this repository's tests for the changed area in a sandbox first.")
	default:
		fmt.Fprintln(stdout, "Repository checks: off. Reviews do not run this repository's code.")
	}
	if sandbox != nil {
		fmt.Fprintf(stdout, "Sandbox: not available on this machine, so checks would be reported as could not run (%v).\n", sandbox)
	} else {
		fmt.Fprintln(stdout, "Sandbox: available here. Turn checks on or off with trestle checks on or trestle checks off.")
	}
	return 0
}

// checksStatusTerminal is the checks answer and the sandbox for a person.
func checksStatusTerminal(p outPrinter, allowed, decided bool, sandbox error) {
	answer := outRow{mark: p.optional, label: "Checks", value: "off: reviews do not run this repository's code"}
	switch {
	case !decided:
		answer.mark, answer.value = p.wait, "not decided yet: the next review asks before it runs any"
	case allowed:
		answer.mark, answer.value = p.ok, "on: each review first runs this repository's tests for the changed area in a sandbox"
	}
	box := outRow{mark: p.ok, label: "Sandbox", value: "available here"}
	if sandbox != nil {
		box.mark, box.value = p.bad, fmt.Sprintf("not available on this machine, so checks would be reported as could not run (%v)", sandbox)
	}
	p.heading("Repository checks")
	p.rows(answer, box)
	p.next("trestle checks on", "trestle checks off")
}

// reviewChecksAllowed decides whether one `trestle review` runs the
// repository's checks: a flag decides; otherwise the stored answer; otherwise
// a terminal question with Allow, Deny and Always allow. Without a terminal
// and without an answer, nothing runs.
func reviewChecksAllowed(ctx context.Context, w *initWizard, dir string, options latestReviewOptions, in io.Reader) bool {
	if options.noChecks {
		return false
	}
	if options.checks {
		return true
	}
	repository := checksRepository(ctx, w.checkout)
	if allowed, decided := readChecksConsent(dir, repository); decided {
		return allowed
	}
	if !interactiveInput(in) || !initTerminal(w.out) {
		w.say("  Repository checks did not run: they are off until you allow them. Run trestle checks on, or pass --checks.")
		return false
	}
	prompter := newInitPrompter(ctx, in, w.out, w.style, func(line string) { w.say("%s", line) })
	defer prompter.close()
	w.say("  %s", checksQuestion)
	choice, err := prompter.choose("Run the checks for this review?", []string{"Allow this time", "Deny (run trestle checks off to stop this question)", "Always allow for this repository"}, 1)
	if err != nil {
		return false
	}
	if choice == 2 {
		if err := writeChecksConsent(ctx, dir, repository, true); err != nil {
			w.say("  %s The answer could not be saved (%v); this review runs the checks once.", w.wait, err)
		}
	}
	return choice != 1
}

// interactiveInput reports whether in is a terminal a person can answer at.
func interactiveInput(in io.Reader) bool {
	file, ok := in.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// askChecksConsent asks the init question once per setup, only when a review
// is about to run; with --no-input, --checks answers yes and its absence no.
// When it is not asked or no answer can be read, nothing is saved and a later
// review asks; quitting at it stops setup.
func (w *initWizard) askChecksConsent() error {
	repository := checksRepository(w.ctx, w.checkout)
	if _, decided := readChecksConsent(w.a.directory, repository); decided {
		return nil
	}
	allowed, err := w.confirm(checksQuestion, false, w.bools["checks"])
	if errors.Is(err, errInitCanceled) {
		return err
	}
	if err != nil {
		return nil
	}
	w.saveChecksAnswer(repository, allowed)
	return nil
}

// saveChecksAnswer saves the repository checks answer in the setup folder
// and says how to change it.
func (w *initWizard) saveChecksAnswer(repository string, allowed bool) {
	if err := writeChecksConsent(w.ctx, w.a.directory, repository, allowed); err != nil {
		w.say("  %s Your answer could not be saved; a review will ask again.", w.wait)
		return
	}
	if allowed {
		w.say("  %s Repository checks are on. Turn them off with trestle checks off.", w.ok)
	} else {
		w.say("  Repository checks are off. Turn them on with trestle checks on.")
	}
}

// runRepositoryChecks runs the repository's checks for the change between
// base and head, read from the verified object store, and returns them for
// the model requests. The repository index, when the review has one, adds
// the files that depend on the change; without it, or when it covers only
// some of them, the result says so. A failure to prepare the trees becomes
// one check that could not run; it never stops the review. A change that no
// check applies to is an outcome too, so the walkthrough says so. With
// authoring, it also returns the test frameworks whose checks ran, in which
// the checker is asked for model-written checks; nil when none ran. The
// outcome of the dependency advisory check comes back on its own as well.
func runRepositoryChecks(ctx context.Context, objectsPath string, base, head evidence.RevisionIdentity, index *reviewIndexContext, authoring bool, stderr io.Writer) (*review.CheckRuns, []string, *localreview.DependencyAdvisories) {
	fmt.Fprintln(stderr, "Running this repository's checks for the change in a sandbox (tests twice on each side, linters once)...")
	progress := reviewProgressOf(ctx)
	progress.begin("Repository checks", true)
	checksandbox.SweepStale()
	dependents, scope := index.dependents(ctx)
	switch scope {
	case review.CheckRunsChangedOnly:
		fmt.Fprintln(stderr, "The repository index is unavailable, so the checks cover the changed files only.")
	case review.CheckRunsChangedAndPartialDependents:
		fmt.Fprintln(stderr, "The repository index does not cover the whole change, so the checks cover only some of its dependents.")
	}
	report, err := repositoryChecksReport(ctx, objectsPath, base, head, dependents)
	progress.end()
	if err != nil {
		report = repochecks.Report{Results: []repochecks.Result{{Name: "repository checks", Reason: err.Error()}}}
	}
	fmt.Fprintln(stderr, terminalText(withoutHomeFolder(report.Summary()), 2000))
	for _, leftover := range report.Leftovers {
		fmt.Fprintf(stderr, "A check's scratch folder could not be removed: %s. A later review removes it, or delete it yourself.\n", terminalText(withoutHomeFolder(leftover), 500))
	}
	advisories := dependencyAdvisoriesOf(report)
	if advisories != nil && advisories.DatabaseStale {
		fmt.Fprintf(stderr, "The advisory database is %d days old. Run trestle checks advisories update for newer advisories.\n", *advisories.DatabaseAgeDays)
	}
	value, err := review.NewCheckRuns(base.Digest(), head.Digest(), scope, checkRunsOf(report))
	if err != nil {
		fmt.Fprintln(stderr, "The check results could not be bound to the review; the review continues without them.")
		return nil, nil, advisories
	}
	if !authoring {
		return &value, nil, advisories
	}
	var ran []string
	for _, result := range report.Results {
		if result.Framework != "" {
			ran = append(ran, result.Framework)
		}
	}
	frameworks, err := review.CheckFrameworks(ran)
	if err != nil {
		fmt.Fprintln(stderr, "No Go or Python test check ran on head, so the checker is not asked to write tests.")
		return &value, nil, advisories
	}
	return &value, frameworks, advisories
}

// dependencyAdvisoriesOf is the dependency advisory check's outcome for the
// result, or nil when the change touches no lock file.
func dependencyAdvisoriesOf(report repochecks.Report) *localreview.DependencyAdvisories {
	index := slices.IndexFunc(report.Results, func(result repochecks.Result) bool { return result.Stack == repochecks.AdvisoryStack })
	if index < 0 {
		return nil
	}
	result := report.Results[index]
	if !result.Ran {
		return localreview.NewDependencyAdvisories(nil, nil, nil, 0, false, cmp.Or(withoutHomeFolder(result.Reason), "it could not run"))
	}
	advisories := make([]localreview.DependencyAdvisory, 0, len(result.Advisories))
	for _, advisory := range result.Advisories {
		advisories = append(advisories, dependencyAdvisoryOf(advisory))
	}
	var ignored []localreview.IgnoredDependencyAdvisory
	for _, advisory := range result.IgnoredAdvisories {
		until := ""
		if !advisory.Until.IsZero() {
			until = advisory.Until.Format(time.DateOnly)
		}
		ignored = append(ignored, localreview.IgnoredDependencyAdvisory{DependencyAdvisory: dependencyAdvisoryOf(advisory.Advisory), Until: until, Reason: advisory.Reason})
	}
	var configs []localreview.DependencyAdvisoryConfig
	for _, config := range result.AdvisoryConfigs {
		configs = append(configs, localreview.DependencyAdvisoryConfig{File: config.File, EditedByChange: config.Edited, NotUsed: config.NotUsed})
	}
	return localreview.NewDependencyAdvisories(advisories, ignored, configs, int(result.DatabaseAge/(24*time.Hour)), result.DatabaseAge > repochecks.AdvisoryDatabaseMaxAge, "")
}

func dependencyAdvisoryOf(advisory repochecks.Advisory) localreview.DependencyAdvisory {
	return localreview.DependencyAdvisory{File: advisory.File, Ecosystem: advisory.Ecosystem, Package: advisory.Package, Version: advisory.Version,
		IDs: advisory.IDs, FixedVersions: advisory.Fixed}
}

// checkRunsOf converts a report for the model requests. Test IDs and
// reasons may hold the paths of the trees, which can sit below the home
// folder, so it is shown as ~ in them.
func checkRunsOf(report repochecks.Report) []review.CheckRun {
	runs := make([]review.CheckRun, 0, len(report.Results))
	for _, result := range report.Results {
		state := review.CheckRunRan
		if !result.Ran {
			state = review.CheckRunCouldNotRun
		}
		runs = append(runs, review.CheckRun{
			Name: result.Name, State: state, Reason: withoutHomeFolder(result.Reason), Tests: result.Tests, FlakyDropped: result.Flaky,
			Fixed: result.Fixed, StillFailing: result.StillFailing,
			Regressions: namedTests(result.Regressions), NewFailures: namedTests(result.NewFailures), StoppedRunning: namedTests(result.StoppedRunning),
		})
	}
	return runs
}

// withoutHomeFolder shows the home folder as ~ in text, so a toolchain or
// tree path does not carry the account name into model requests. It covers
// the folder written with either separator, as a file URL writes it.
func withoutHomeFolder(text string) string {
	home, err := os.UserHomeDir()
	if err != nil || len(home) < 2 {
		return text
	}
	text = strings.ReplaceAll(text, home, "~")
	if slashed := filepath.ToSlash(home); slashed != home {
		text = strings.ReplaceAll(text, slashed, "~")
	}
	return text
}

// terminalText makes repository-derived text safe to print: control and
// format characters, which could drive the terminal, become "?", and the
// text is cut at limit characters.
func terminalText(text string, limit int) string {
	var out strings.Builder
	for index, character := range []rune(text) {
		if index == limit {
			out.WriteString("...")
			break
		}
		if unicode.IsControl(character) || unicode.In(character, unicode.Cf) {
			character = '?'
		}
		out.WriteRune(character)
	}
	return out.String()
}

// namedTests drops test IDs that hold no visible text, which the bound
// outcomes cannot carry, and shows the home folder as ~ in the others.
func namedTests(ids []string) []string {
	var named []string
	for _, id := range ids {
		if strings.TrimFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) != "" {
			named = append(named, withoutHomeFolder(id))
		}
	}
	return named
}

func repositoryChecksReport(ctx context.Context, objectsPath string, base, head evidence.RevisionIdentity, dependents []string) (repochecks.Report, error) {
	var report repochecks.Report
	err := withChangeTrees(ctx, objectsPath, base, head, func(trees [2]string, changed []string) (err error) {
		report, err = repochecks.Run(ctx, repochecks.Input{BaseTree: trees[0], HeadTree: trees[1], Scope: repochecks.Scope{Changed: changed, Dependents: dependents}, Limits: checksandbox.DefaultLimits(), Budget: repochecks.DefaultBudget})
		return err
	})
	return report, err
}

// withChangeTrees writes the base and head trees of the change, read from the
// verified object store, into a new scratch folder, calls use with them and
// the changed paths, and removes the folder.
func withChangeTrees(ctx context.Context, objectsPath string, base, head evidence.RevisionIdentity, use func(trees [2]string, changed []string) error) error {
	objects, store, err := openCheckoutObjectStore(ctx, objectsPath, base.Algorithm())
	if err != nil {
		return err
	}
	defer objects.Close()
	defer store.Close(context.WithoutCancel(ctx))
	changed, err := repochecks.ChangedPaths(ctx, store, base, head)
	if err != nil {
		return errors.New("the changed files cannot be listed")
	}
	scratch, err := os.MkdirTemp("", checksandbox.TreesFolderPrefix)
	if err != nil {
		return errors.New("a scratch folder cannot be created")
	}
	defer os.RemoveAll(scratch)
	trees := [2]string{filepath.Join(scratch, "base"), filepath.Join(scratch, "head")}
	for index, commit := range []evidence.RevisionIdentity{base, head} {
		if err := os.Mkdir(trees[index], 0o700); err != nil {
			return errors.New("a scratch folder cannot be created")
		}
		if err := repochecks.Materialize(ctx, store, commit, trees[index], checksandbox.DefaultLimits().DiskBytes); err != nil {
			return err
		}
	}
	return use(trees, changed)
}

// openCheckoutObjectStore opens the verified object store of a checkout's
// objects folder, with the objects of a review of uncommitted changes that
// ctx carries. The caller closes both.
func openCheckoutObjectStore(ctx context.Context, objectsPath string, algorithm evidence.RevisionAlgorithm) (*os.Root, *scm.LocalGitObjectStore, error) {
	objects, err := os.OpenRoot(objectsPath)
	if err != nil {
		return nil, nil, errors.New("the checkout's Git objects cannot be opened")
	}
	repository, _ := evidence.NewRepositoryIdentity("local", []string{"checkout"}, "repository")
	store, err := scm.NewLocalGitObjectStoreWithOptions(scm.LocalGitObjectStoreOptions{ObjectsRoot: objects, Repository: repository, Profile: scm.LocalGitObjectStoreProfileLooseAndPackIndexV1, ObjectAlgorithm: algorithm, OverlayRoot: uncommittedObjectsRoot(ctx)})
	if err != nil {
		_ = objects.Close()
		return nil, nil, errors.New("the checkout's Git objects cannot be read")
	}
	return objects, store, nil
}

// pendingModelCheck is a model-written check of one reported finding, named
// by its diagnostic identity, before it runs.
type pendingModelCheck struct {
	finding string
	check   repochecks.Authored
}

// pendingModelChecks maps the checks a member's checker wrote to the
// result's findings. A check of a finding the result does not report is
// counted as dropped.
func pendingModelChecks(result localreview.Result, authored []review.AuthoredCheck) ([]pendingModelCheck, int) {
	report, err := result.Report()
	if err != nil {
		return nil, len(authored)
	}
	var pending []pendingModelCheck
	dropped := 0
	for _, check := range authored {
		index := slices.IndexFunc(report.Findings, func(finding localreview.ReportFinding) bool { return finding.SourceIdentity == check.FindingIdentity })
		if index < 0 {
			dropped++
			continue
		}
		finding := report.Findings[index]
		pending = append(pending, pendingModelCheck{finding: finding.Identity, check: repochecks.Authored{Framework: check.Framework, Dir: path.Dir(finding.Path), Content: check.Content}})
	}
	return pending, dropped
}

// reportUnwrittenChecks says, for each model-written check the checker was
// asked for and did not write, which finding of the result it was for and
// why, and returns how many of them count as discarded.
func reportUnwrittenChecks(result localreview.Result, unwritten []review.UnwrittenCheck, stderr io.Writer) int {
	if len(unwritten) == 0 {
		return 0
	}
	report, _ := result.Report()
	discarded := 0
	for _, check := range unwritten {
		name := "a finding"
		if index := slices.IndexFunc(report.Findings, func(finding localreview.ReportFinding) bool { return finding.SourceIdentity == check.FindingIdentity }); index >= 0 {
			name = localreview.FindingName(report.Findings)(report.Findings[index].Identity)
		}
		fmt.Fprintf(stderr, "No model-written check for %s: %s.\n", terminalText(name, 500), check.Reason)
		if check.Discarded {
			discarded++
		}
	}
	return discarded
}

// modelCheckChoice is a finding chosen for a model-written check: the member
// whose checker verified it, and its diagnostic and verified finding
// identities.
type modelCheckChoice struct {
	member            int
	finding, verified string
}

// chooseModelChecks picks, from a review's findings in rank order (groups),
// the highest-ranked ones whose language has one of frameworks, the test
// frameworks whose checks ran, at most review.MaxAuthoredChecks, each with
// the member whose checker verified it. findings holds each member's
// findings, nil for a member that cannot be asked. A pre-existing finding is
// left out: its defect is on base too, so no test can pass there and fail on
// head.
func chooseModelChecks(findings [][]localreview.ReportFinding, groups []localreview.MergedFinding, frameworks []string) []modelCheckChoice {
	owner := map[string]int{}
	for index, memberFindings := range findings {
		for _, finding := range memberFindings {
			owner[finding.Identity] = index
		}
	}
	var chosen []modelCheckChoice
	for _, group := range groups {
		index, ok := owner[group.Finding.Identity]
		if len(chosen) == review.MaxAuthoredChecks || !ok || group.PreExisting() || len(review.CheckFrameworksFor(group.Finding.Path, frameworks)) == 0 {
			continue
		}
		chosen = append(chosen, modelCheckChoice{member: index, finding: group.Finding.Identity, verified: group.Finding.SourceIdentity})
	}
	return chosen
}

// writeModelChecks asks for the model-written checks of a review, alone or a
// set, once its findings are merged and ranked (groups, in rank order): for
// each finding chooseModelChecks picks, a check authoring request to the
// checker of the member that verified it, on that member's open session. A
// member's result becomes the one its session read again after the
// requests, which counts them, and their spend is recorded as an entry of
// the member's run. It then closes every member session kept open, says why
// each check asked for was not written, and runs the tests in the sandbox in
// rank order. It returns nil when no check was asked for.
func writeModelChecks(execution context.Context, options localModelReviewOptions, inputs localModelReviewInputs, members []localModelReviewMember, groups []localreview.MergedFinding, stderr io.Writer) *localreview.ModelWrittenChecks {
	findings := make([][]localreview.ReportFinding, len(members))
	for index, member := range members {
		if report, err := member.result.Report(); err == nil && member.open != nil {
			findings[index] = report.Findings
		}
	}
	chosen := chooseModelChecks(findings, groups, inputs.checkFrameworks)
	if len(chosen) > 0 && inputs.spending.limitReached() {
		fmt.Fprintln(stderr, "No model-written checks were asked for: a spending limit is reached or could not be read.")
		chosen = nil
	}
	asked := map[int][]string{}
	var order []int
	for _, choice := range chosen {
		if _, seen := asked[choice.member]; !seen {
			order = append(order, choice.member)
		}
		asked[choice.member] = append(asked[choice.member], choice.verified)
	}
	var pending []pendingModelCheck
	dropped := 0
	for _, index := range order {
		member := &members[index]
		before := member.open.session.SpendObservation()
		result, checks, unwritten, err := member.open.session.WriteChecks(execution, member.open.prepared, asked[index])
		if err != nil {
			unwritten = nil
			for _, verified := range asked[index] {
				unwritten = append(unwritten, review.UnwrittenCheck{FindingIdentity: verified, Reason: review.CheckRefused, Discarded: true})
			}
		}
		if _, err := result.Report(); err == nil {
			member.result = result
		}
		inputs.spending.recordSince(member.open.runID, before, member.open.session.SpendObservation())
		written, lost := pendingModelChecks(member.result, checks)
		pending = append(pending, written...)
		dropped += lost + reportUnwrittenChecks(member.result, unwritten, stderr)
	}
	for index := range members {
		closeMember(inputs, &members[index])
	}
	// A check request that reached the plan's usage limit says so too.
	inputs.chatGPT.finish(execution)
	position := map[string]int{}
	for index, choice := range chosen {
		position[choice.finding] = index
	}
	slices.SortStableFunc(pending, func(a, b pendingModelCheck) int { return position[a.finding] - position[b.finding] })
	return runModelWrittenChecks(execution, options.objects, inputs.base, inputs.head, pending, dropped, stderr)
}

// runModelWrittenChecks runs the checks the checker wrote, at most
// review.MaxAuthoredChecks, on fresh base and head trees and returns the
// ones that showed a regression, with every other check counted as
// discarded. It returns nil when the checker wrote none.
func runModelWrittenChecks(ctx context.Context, objectsPath string, base, head evidence.RevisionIdentity, pending []pendingModelCheck, dropped int, stderr io.Writer) *localreview.ModelWrittenChecks {
	if len(pending) > review.MaxAuthoredChecks {
		pending, dropped = pending[:review.MaxAuthoredChecks], dropped+len(pending)-review.MaxAuthoredChecks
	}
	if len(pending) == 0 {
		return localreview.NewModelWrittenChecks(nil, dropped)
	}
	fmt.Fprintln(stderr, "Running the tests the checker wrote in a sandbox (each twice on base and on head)...")
	progress := reviewProgressOf(ctx)
	progress.begin("Model-written checks", true)
	checks := make([]repochecks.Authored, len(pending))
	for index, value := range pending {
		checks[index] = value.check
	}
	var report repochecks.AuthoredReport
	err := withChangeTrees(ctx, objectsPath, base, head, func(trees [2]string, _ []string) error {
		report = repochecks.RunAuthored(ctx, repochecks.AuthoredInput{BaseTree: trees[0], HeadTree: trees[1], Checks: checks, Limits: checksandbox.DefaultLimits(), Budget: repochecks.AuthoredBudget})
		return nil
	})
	progress.end()
	var kept []localreview.ModelWrittenCheck
	for index, result := range report.Results {
		if result.Status != "" {
			kept = append(kept, localreview.ModelWrittenCheck{FindingIdentity: pending[index].finding, Status: result.Status, Framework: checks[index].Framework, Path: result.Path, Content: checks[index].Content, Tests: namedTests(result.Tests)})
		}
	}
	dropped += len(pending) - len(kept)
	written := localreview.NewModelWrittenChecks(kept, dropped)
	if err != nil {
		fmt.Fprintf(stderr, "The tests the checker wrote could not run: %s.\n", terminalText(withoutHomeFolder(err.Error()), 500))
	} else {
		fmt.Fprintf(stderr, "Model-written checks: %d kept, %d discarded. They do not change the review's status.\n", len(written.Kept), written.Discarded)
		for _, line := range discardedCheckLines(report.Results) {
			fmt.Fprintln(stderr, line)
		}
	}
	for _, leftover := range report.Leftovers {
		fmt.Fprintf(stderr, "A check's scratch folder could not be removed: %s. A later review removes it, or delete it yourself.\n", terminalText(withoutHomeFolder(leftover), 500))
	}
	return written
}

// discardedCheckLines says why each check that ran was not kept.
func discardedCheckLines(results []repochecks.AuthoredResult) []string {
	var lines []string
	for index, result := range results {
		if result.Status == "" && result.Reason != "" {
			lines = append(lines, fmt.Sprintf("Check %d was discarded: %s.", index+1, terminalText(withoutHomeFolder(result.Reason), 300)))
		}
	}
	return lines
}
