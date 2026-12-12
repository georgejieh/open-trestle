package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/georgejieh/da-yu/internal/learning"
	"github.com/georgejieh/da-yu/internal/reviewapp"
	"github.com/georgejieh/da-yu/spending"
)

// appRows is rows in the shared model.
func appRows(rows []healthRow) []reviewapp.Row {
	out := make([]reviewapp.Row, 0, len(rows))
	for _, row := range rows {
		out = append(out, reviewapp.Row{Label: row.Label, Value: row.Value, State: string(row.State), Next: row.Next})
	}
	return out
}

// appHome is the home of the repository in the current directory, from the
// same rows `yu status` prints.
func appHome(ctx context.Context) reviewapp.Home {
	title, rows, ready := statusOfCurrentDirectory(ctx, true)
	home := reviewapp.Home{Title: title, Ready: ready, Rows: appRows(rows), History: []reviewapp.Record{}}
	checkout, err := findRepositoryCheckout(ctx)
	if err != nil {
		return home
	}
	if ready {
		dir := discoverSetupDirectory(ctx, checkout)
		home.History = readReviewHistory(dir)
		tracked := storedTracked(ctx, checkout)
		markIgnored(home.History, ignoresOf(tracked))
		home.Ignores, home.IgnoresNotListed = appIgnores(tracked)
		if repo, err := loadRepositorySetup(ctx, checkout, dir); err == nil {
			home.Spending = appSpending(repo.setup)
		}
		if allowed, decided := readChecksConsent(dir, checksRepository(ctx, checkout)); decided {
			home.Checks = "denied"
			if allowed {
				home.Checks = "allowed"
			}
		}
	}
	home.Choice = appReviewChoice(ctx, checkout)
	head := "HEAD"
	base, label := initDefaultMergeBase(ctx, checkout, head)
	if base == "" {
		return home
	}
	summary := initSummarizeChange(ctx, checkout, base, head)
	change := "HEAD (" + label + ")"
	if summary.currentLabel != "" {
		change = summary.currentLabel + " → " + initDefaultBranchName(ctx, checkout)
	}
	if summary.commits >= 0 {
		change += fmt.Sprintf(" · %d commit%s", summary.commits, initPlural(summary.commits))
	}
	if summary.shortstat != "" {
		change += " · " + summary.shortstat
	}
	home.Change = change
	return home
}

// appReviewChoice is what `yu review` would review in checkout without a
// kind flag, and whether each kind can run now, as latestChoice picks them.
// The review since your last review of the branch is offered only when it
// can run, or when HEAD has no commits since that review.
func appReviewChoice(ctx context.Context, checkout string) *reviewapp.ReviewChoice {
	quiet := latestReviewPrinter(ctx, io.Discard, checkout)
	pick := func(options latestReviewOptions) (latestSelection, string) {
		choice, _, problem := latestChange(ctx, quiet, options)
		return choice, firstSentence(problem)
	}
	out := &reviewapp.ReviewChoice{}
	var since *sinceLastReview
	if repo, unusable := reviewSetup(ctx, checkout, discoverSetupDirectory(ctx, checkout)); unusable == nil {
		since, _ = sinceLastChoice(ctx, checkout, repo, false)
	}
	switch {
	case since != nil && since.head == since.entry.Head:
		out.Problem = sinceLastNothingNew(since)
		out.Kinds = append(out.Kinds, reviewapp.KindChoice{Kind: reviewKindSinceLast, Reason: out.Problem})
	case since != nil:
		out.Auto, out.Summary, out.Reason = reviewKindSinceLast, sinceLastSummary(since), sinceLastReason(since)
		out.Kinds = append(out.Kinds, reviewapp.KindChoice{Kind: reviewKindSinceLast, Available: true, Summary: out.Summary})
	default:
		if choice, problem := pick(latestReviewOptions{}); problem == "" {
			out.Auto, out.Summary, out.Reason = choice.kind, reviewKindSummary(ctx, checkout, choice), choice.reason
		} else {
			out.Problem = problem
		}
	}
	for _, options := range []latestReviewOptions{{branch: true}, {lastCommit: true}} {
		choice, problem := pick(options)
		kind := reviewapp.KindChoice{Kind: reviewKindLastCommit, Available: problem == "", Reason: problem}
		if options.branch {
			kind.Kind = reviewKindBranch
		}
		if kind.Available {
			kind.Summary = reviewKindSummary(ctx, checkout, choice)
		}
		out.Kinds = append(out.Kinds, kind)
	}
	// Uncommitted changes are offered only when there are some; the
	// automatic choice never picks them.
	if hasUncommittedChanges(ctx, checkout) {
		kind := reviewapp.KindChoice{Kind: reviewKindUncommitted, Available: true, Summary: reviewKindSummary(ctx, checkout, latestSelection{kind: reviewKindUncommitted})}
		if _, _, err := initGit(ctx, checkout, "rev-parse", "--verify", "--quiet", "--end-of-options", "HEAD^{commit}"); err != nil {
			kind = reviewapp.KindChoice{Kind: reviewKindUncommitted, Reason: "This repository has no commits yet, so there is nothing to compare the changes with."}
		}
		out.Kinds = append(out.Kinds, kind)
	}
	out.Kinds = append(out.Kinds, reviewapp.KindChoice{Kind: reviewKindCommits, Available: true})
	return out
}

// firstSentence is the first sentence of a problem of latestChange, which
// starts in lower case, as a sentence of its own.
func firstSentence(problem string) string {
	if problem == "" {
		return ""
	}
	if end := strings.Index(problem, ". "); end >= 0 {
		problem = problem[:end+1]
	}
	return appText(strings.ToUpper(problem[:1]) + problem[1:])
}

// appSpending is the spending of the setup's keys as `yu usage` works it
// out, from the usage folder only, or nothing for a setup whose requests cost
// nothing.
func appSpending(setup initSetup) []reviewapp.KeySpending {
	provider := initSpendingProvider(setup.provider.key)
	if !setup.remote || provider == "" {
		return nil
	}
	recorded, problem := []usageKey{}, ""
	if store, err := usageStore(); err != nil {
		problem = "the usage folder cannot be found (set HOME or XDG_STATE_HOME)"
	} else if recorded, err = recordedUsage(store); err != nil {
		problem = appText("the usage folder cannot be used: " + err.Error())
	}
	var out []reviewapp.KeySpending
	for _, name := range setup.credentials {
		scope, err := spending.NewScope(provider, name)
		if err != nil {
			continue
		}
		if problem != "" {
			out = append(out, reviewapp.KeySpending{Label: usageKeyLabel(scope), State: string(healthFail), Problem: problem, Next: "yu usage"})
			continue
		}
		key := usageKey{scope: scope}
		if index := slices.IndexFunc(recorded, func(key usageKey) bool { return key.scope == scope }); index >= 0 {
			key = recorded[index]
		}
		row := reviewapp.KeySpending{Label: usageKeyLabel(scope), Period: string(spending.PeriodMonth), State: string(healthOptional), Next: usageSetCommand(scope)}
		spend := key.spend
		if status := key.status; status != nil {
			state, _ := spendingLevel(*status)
			spend = status.Spend
			row.Period, row.State = string(status.Limit.Period), string(state)
			row.Limit, row.Percent = spending.FormatUSD(status.Limit.AmountMicroUSD), status.Percent()
			row.Alerts = spending.AlertList(status.Limit.AlertPercents)
		}
		row.Spent, row.Unreported = spending.FormatUSD(spend.MicroUSD), spend.UpperBound
		out = append(out, row)
	}
	return out
}

// appDoctor is the sections of `yu doctor`.
func appDoctor(ctx context.Context, live bool) []reviewapp.Section {
	sections := doctorSections(ctx, live)
	out := make([]reviewapp.Section, 0, len(sections))
	for _, section := range sections {
		out = append(out, reviewapp.Section{Title: section.Title, Rows: appRows(section.Rows)})
	}
	return out
}

// terminalBackend is what the terminal app asks of yu, for the
// repository at checkout (empty outside a Git checkout).
type terminalBackend struct{ checkout string }

func (b terminalBackend) Home(ctx context.Context) reviewapp.Home {
	home := appHome(ctx)
	for _, record := range home.History {
		for _, discussion := range record.Discussions {
			appTurns(discussion.Turns)
		}
	}
	return home
}

func (b terminalBackend) StartReview(ctx context.Context, request reviewapp.ReviewRequest) *reviewapp.Run {
	return startServiceReview(ctx, b.checkout, request)
}

func (b terminalBackend) Source(ctx context.Context, commit, path string) ([]string, error) {
	lines, err := gitFileLines(ctx, b.checkout, commit, path)
	if err == nil || b.checkout == "" {
		return lines, err
	}
	// The head of a review of uncommitted changes is removed when the review
	// ends; it is built again, and read while it is the same commit.
	dir := discoverSetupDirectory(ctx, b.checkout)
	for _, record := range readReviewHistory(dir) {
		if record.Review.Head != commit || (record.Review.Kind != reviewKindUncommitted && record.Review.Kind != reviewKindStaged) {
			continue
		}
		change, problem := reopenUncommittedReview(ctx, b.checkout, dir, record.Review)
		if problem != "" {
			return nil, errors.New("the files changed since that review")
		}
		defer change.remove()
		return gitFileLines(change.context(ctx), b.checkout, commit, path)
	}
	return lines, err
}

func (b terminalBackend) Discuss(ctx context.Context, request reviewapp.DiscussionRequest) reviewapp.DiscussionResult {
	result := serviceDiscussion(ctx, b.checkout, request)
	result.Problem, result.Hint = appText(result.Problem), appText(result.Hint)
	if result.Turn != nil {
		turn := []reviewapp.DiscussionTurn{*result.Turn}
		appTurns(turn)
		result.Turn = &turn[0]
	}
	if result.Discussion != nil {
		appTurns(result.Discussion.Turns)
	}
	return result
}

// appTurns makes the turns of a discussion safe to show, in place.
func appTurns(turns []reviewapp.DiscussionTurn) {
	for index := range turns {
		turns[index].Message, turns[index].Answer = appText(turns[index].Message), appText(turns[index].Answer)
	}
}

func (b terminalBackend) Brief(ctx context.Context, recordID, finding string) (string, error) {
	return serviceBrief(ctx, b.checkout, recordID, finding)
}

func (b terminalBackend) Ignore(ctx context.Context, request reviewapp.IgnoreRequest) error {
	return serviceIgnore(ctx, b.checkout, request.Key, request.Reason)
}

func (b terminalBackend) Reopen(ctx context.Context, key string) error {
	return serviceReopen(ctx, b.checkout, key)
}

func (b terminalBackend) SaveLearning(ctx context.Context, request reviewapp.LearningRequest) (learning.Learning, error) {
	return serviceSaveLearning(ctx, b.checkout, request)
}

func (b terminalBackend) Learnings(ctx context.Context) ([]learning.Learning, error) {
	return serviceLearnings(ctx, b.checkout)
}

func (b terminalBackend) ChangeLearning(ctx context.Context, id, command string) error {
	return serviceChangeLearning(ctx, b.checkout, id, command)
}

func (b terminalBackend) Doctor(ctx context.Context) []reviewapp.Section {
	return appDoctor(ctx, false)
}

func (b terminalBackend) OpenSetup(ctx context.Context) reviewapp.SetupSession {
	return openSetupSession(ctx, b.checkout, systemSetupClock{})
}

func (b terminalBackend) Editor(path string, line uint32) (*exec.Cmd, error) {
	return editorCommand(b.checkout, path, line, os.Getenv)
}

// Command runs another yu command, such as init, in this terminal.
func (b terminalBackend) Command(args ...string) *exec.Cmd {
	self, err := os.Executable()
	if err != nil {
		self = "yu"
	}
	command := exec.Command(self, args...)
	command.Dir = b.checkout
	return command
}

// maxSourceBytes bounds a file the app shows beside a finding.
const maxSourceBytes = 2 << 20

// gitFileLines reads path at commit from the repository's objects, never
// from the working tree, and returns its lines made safe to show.
func gitFileLines(ctx context.Context, checkout, commit, path string) ([]string, error) {
	lines, err := gitFileRawLines(ctx, checkout, commit, path)
	for index, line := range lines {
		lines[index] = appText(line)
	}
	return lines, err
}

// gitFileRawLines is gitFileLines with each line as the file holds it,
// without its line break.
func gitFileRawLines(ctx context.Context, checkout, commit, path string) ([]string, error) {
	if !lastReviewCommit.MatchString(commit) || path == "" || strings.ContainsRune(path, 0) || strings.HasPrefix(path, "/") {
		return nil, errors.New("the finding names no file of the change")
	}
	content, truncated, err := initGitLimit(ctx, checkout, maxSourceBytes, "cat-file", "blob", commit+":"+path)
	if err != nil {
		return nil, errors.New("the file is not in that commit")
	}
	if truncated {
		return nil, errors.New("the file is too large to show")
	}
	lines := strings.Split(content, "\n")
	for index, line := range lines {
		lines[index] = strings.TrimSuffix(line, "\r")
	}
	return lines, nil
}

// editorCommand opens path at line in $VISUAL or $EDITOR, or a common
// editor, without a shell. path must name a file inside the checkout.
func editorCommand(checkout, path string, line uint32, getenv func(string) string) (*exec.Cmd, error) {
	local := filepath.FromSlash(path)
	if checkout == "" || !filepath.IsLocal(local) {
		return nil, errors.New("the finding's file is not inside this repository")
	}
	target := filepath.Join(checkout, local)
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return nil, errors.New("the finding's file is not in the working tree")
	}
	root, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		return nil, err
	}
	if inside, err := filepath.Rel(root, resolved); err != nil || !filepath.IsLocal(inside) {
		return nil, errors.New("the finding's file is not inside this repository")
	}
	words := strings.Fields(getenv("VISUAL"))
	if len(words) == 0 {
		words = strings.Fields(getenv("EDITOR"))
	}
	if len(words) == 0 {
		for _, name := range []string{"nano", "vi", "notepad"} {
			if found, err := exec.LookPath(name); err == nil {
				words = []string{found}
				break
			}
		}
	}
	if len(words) == 0 {
		return nil, errors.New("no editor found: set EDITOR")
	}
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(words[0])), ".exe")
	args := append([]string(nil), words[1:]...)
	switch name {
	case "vi", "vim", "nvim", "nano", "emacs", "micro", "hx", "helix", "kak":
		args = append(args, fmt.Sprintf("+%d", max(line, 1)), target)
	case "code", "codium", "code-insiders":
		args = append(args, "--goto", fmt.Sprintf("%s:%d", target, max(line, 1)))
	case "subl", "zed":
		args = append(args, fmt.Sprintf("%s:%d", target, max(line, 1)))
	default:
		args = append(args, target)
	}
	command := exec.Command(words[0], args...)
	command.Dir = checkout
	return command, nil
}
