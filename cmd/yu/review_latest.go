package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/georgejieh/da-yu/diagnostics"
	"github.com/georgejieh/da-yu/internal/review"
	"github.com/georgejieh/da-yu/internal/reviewapp"
	"github.com/georgejieh/da-yu/localreview"
)

// `yu review` with no fixture path reviews the latest change in the
// repository `yu init` set up. It finds the setup folder the way
// `yu init` does, takes the saved review command's route inventory,
// runtime policy, scope labels, egress and timeout, and sets only the two
// commits, which are picked again on every run. The review itself is the
// unchanged `yu local-git model-review` path, so its egress,
// secret-scanning and spending-limit behaviour and messages are exactly that
// command's.
//
// Which commits, by kind of review:
//   - branch (--branch): HEAD, or --head REF, against the newest commit it
//     shares with the default branch, as this repository has it or as origin
//     has it, whichever is newer (git merge-base HEAD BRANCH origin/BRANCH).
//     The default branch is the one origin/HEAD names, else main, else master.
//   - last commit (--last-commit): HEAD against its first parent.
//   - commits (--base REF): exactly --base and --head, which defaults to HEAD.
//   - uncommitted (--uncommitted): HEAD against a commit built from the
//     staged, unstaged and untracked changes; staged (--staged) the same with
//     the staged changes only. See review_uncommitted.go.
//   - since last (--since-last): HEAD against the head of your last finished
//     review of the branch. See review_since_last.go.
//
// With no kind given it is the review since your last review of the branch
// when that can run, else the branch when HEAD has commits since that merge
// base, and otherwise the last commit, when HEAD has a parent. Uncommitted
// changes are reviewed only when asked for, and nothing is written into the
// repository.

// The kinds of review `yu review` runs, as the review history names them.
const (
	reviewKindBranch      = reviewapp.KindBranch
	reviewKindLastCommit  = reviewapp.KindLastCommit
	reviewKindCommits     = reviewapp.KindCommits
	reviewKindUncommitted = reviewapp.KindUncommitted
	reviewKindStaged      = reviewapp.KindStaged
	reviewKindSinceLast   = reviewapp.KindSinceLast
)

// defaultSetupDirectory is the setup folder `yu init` proposes for a
// checkout: ~/.local/state/da-yu/<folder name>-<8 hex characters of
// the checkout path's SHA-256>.
func defaultSetupDirectory(checkout string) string {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ""
	}
	sum := sha256.Sum256([]byte(checkout))
	return filepath.Join(home, ".local", "state", "da-yu", initLabel(filepath.Base(checkout), "repository")+"-"+hex.EncodeToString(sum[:])[:8])
}

// discoverSetupDirectory is the setup folder for a checkout: the most
// recently saved readable setup in the folder `yu init` proposes or
// beside it (~/.local/state/da-yu) whose saved review command names
// this checkout. So a setup made with --directory NAME there is found without
// the flag, and a setup `yu init` makes to change the models replaces
// the earlier one. A setup only counts when it loads as a protected setup.
// With none, it is the proposed folder.
func discoverSetupDirectory(ctx context.Context, checkout string) string {
	proposed := defaultSetupDirectory(checkout)
	if proposed == "" {
		return proposed
	}
	parent := filepath.Dir(proposed)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return proposed
	}
	best, newest := "", time.Time{}
	for i, entry := range entries {
		if i >= maxDiscoveredSetups {
			break
		}
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(parent, entry.Name())
		if !setupExists(dir) {
			continue
		}
		repo, err := loadRepositorySetup(ctx, checkout, dir)
		if err != nil || !sameCheckout(repo.templateCheckout, checkout) {
			continue
		}
		info, err := os.Lstat(filepath.Join(dir, "bootstrap.json"))
		if err != nil {
			continue
		}
		if best == "" || info.ModTime().After(newest) {
			best, newest = dir, info.ModTime()
		}
	}
	if best == "" {
		return proposed
	}
	return best
}

// maxDiscoveredSetups bounds how many setup folders discovery reads.
const maxDiscoveredSetups = 256

// markNewestSetup moves a just-saved setup's bootstrap.json modification time
// past that of every setup beside it, so discovery picks it even when the
// clock has not moved on since those were saved, or has stepped back. A step
// of a second survives file systems that keep whole seconds. On failure the
// clock's order stands.
func markNewestSetup(dir string) {
	path := filepath.Join(dir, "bootstrap.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	parent := filepath.Dir(dir)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	at := info.ModTime()
	for i, entry := range entries {
		if i >= maxDiscoveredSetups {
			break
		}
		other := filepath.Join(parent, entry.Name())
		if !entry.IsDir() || other == dir {
			continue
		}
		if saved, err := os.Lstat(filepath.Join(other, "bootstrap.json")); err == nil && !at.After(saved.ModTime()) {
			at = saved.ModTime().Add(time.Second)
		}
	}
	if !at.Equal(info.ModTime()) {
		_ = os.Chtimes(path, time.Time{}, at)
	}
}

// findRepositoryCheckout is the top folder of the Git checkout that holds the
// current directory.
func findRepositoryCheckout(ctx context.Context) (string, error) {
	top, _, err := initGit(ctx, ".", "rev-parse", "--show-toplevel")
	if err != nil || !filepath.IsAbs(top) {
		return "", errors.New("not inside a Git checkout")
	}
	return filepath.Clean(top), nil
}

// repositorySetup is a saved setup and the review command it was made with.
type repositorySetup struct {
	checkout  string // the repository's top folder
	directory string // the setup folder
	setup     initSetup
	// template is the saved review command's arguments after
	// "yu local-git model-review". A review sets --base and --head,
	// replacing those of a setup saved by an earlier version.
	template         []string
	templateCheckout string
}

// setupExists reports whether a setup folder holds a finished setup.
func setupExists(dir string) bool {
	if dir == "" {
		return false
	}
	_, err := os.Lstat(filepath.Join(dir, "bootstrap.json"))
	return err == nil
}

// loadRepositorySetup reads a setup folder and its saved review command. The
// command must use this folder's protected route inventory and runtime
// policy, and the egress its kind of setup allows.
func loadRepositorySetup(ctx context.Context, checkout, dir string) (repositorySetup, error) {
	setup, err := loadInitSetup(ctx, dir)
	if err != nil {
		return repositorySetup{}, err
	}
	content, err := readSetupBootstrapFile(filepath.Join(dir, "bootstrap.json"))
	if err != nil {
		return repositorySetup{}, errors.New("bootstrap.json is missing or not a protected 0600 file")
	}
	var saved struct {
		ReviewCommand          []string `json:"review_command"`
		EphemeralReviewCommand []string `json:"ephemeral_review_command"`
	}
	if json.Unmarshal(content, &saved) != nil {
		return repositorySetup{}, errors.New("bootstrap.json is not valid JSON")
	}
	command, egress := saved.EphemeralReviewCommand, localreview.EgressLocalOnly
	if setup.remote {
		command, egress = saved.ReviewCommand, localreview.EgressPolicyApproved
	}
	if len(command) < 4 || strings.Join(command[:3], " ") != "yu local-git model-review" {
		return repositorySetup{}, errors.New("bootstrap.json has no usable review command")
	}
	options, _, err := parseModelReviewTemplate(command[3:])
	if err != nil || options.inventory != filepath.Join(dir, "routes.json") || options.policy != filepath.Join(dir, "policy.json") || options.egress != egress || !filepath.IsAbs(options.checkout) {
		return repositorySetup{}, errors.New("the saved review command does not use this folder's protected configuration")
	}
	return repositorySetup{checkout: checkout, directory: dir, setup: setup, template: append([]string{}, command[3:]...), templateCheckout: filepath.Clean(options.checkout)}, nil
}

// currentRepositorySetup is the setup of the repository in the current
// directory at the folder `yu init` proposes, if there is one.
func currentRepositorySetup(ctx context.Context) (initSetup, bool) {
	checkout, err := findRepositoryCheckout(ctx)
	if err != nil {
		return initSetup{}, false
	}
	dir := discoverSetupDirectory(ctx, checkout)
	if !setupExists(dir) {
		return initSetup{}, false
	}
	setup, err := loadInitSetup(ctx, dir)
	return setup, err == nil
}

// sameCheckout reports whether two paths name the same folder.
func sameCheckout(a, b string) bool {
	if a == b {
		return true
	}
	left, leftErr := os.Stat(a)
	right, rightErr := os.Stat(b)
	return leftErr == nil && rightErr == nil && os.SameFile(left, right)
}

// latestReviewOptions are the flags `yu review` passes through.
type latestReviewOptions struct {
	directory, base, head string
	format, timeout       string
	profile, specialists  string
	maxSpecialists        string
	exitPolicy            string
	// branch, lastCommit, uncommitted, staged and sinceLast pick the kind of
	// review; with none of them and no base it is chosen automatically.
	branch, lastCommit, uncommitted, staged, sinceLast bool
	// all is --all, the short form of --strictness all.
	all bool
	// strictness selects the confirmed findings text and Markdown output
	// list; parseLatestReviewFlags sets it from --strictness and --all, and
	// strictnessSet says that one of them was given. Without them the
	// repository's config sets it.
	strictness    diagnostics.Strictness
	strictnessSet bool
	// ignoreConfig runs the review with the defaults, without reading
	// .da-yu/config.yaml (--ignore-config).
	ignoreConfig bool
	// verbose adds the internal tokens to text output.
	verbose bool
	// checks and noChecks allow or skip the repository's checks for this
	// review, whatever the stored answer.
	checks, noChecks bool
	// modelChecks asks the checker to write tests and runs them; it needs
	// the checks.
	modelChecks bool
	// stopOnStdinClose cancels the review when standard input reaches end of
	// file, as Ctrl-C does.
	stopOnStdinClose bool
	// note is the reviewer's note from --note or --note-file, as
	// review.ReviewerNoteText returns it; noteFile is the --note-file path.
	note, noteFile string
	// issues are the issues named with --issue, in order; noIssues is
	// --no-issues, which reads none.
	issues   []issueMention
	noIssues bool
}

// latestReviewCommand is the saved review command with fresh commits and the
// operator's pass-through flags; every other argument stays as saved. The
// commits replace a saved --base and --head, or are added when the saved
// command has none.
func latestReviewCommand(template []string, base, head string, options latestReviewOptions) []string {
	replace := map[string]string{"--base": base, "--head": head}
	if options.format != "" {
		replace["--format"] = options.format
	}
	if options.timeout != "" {
		replace["--timeout"] = options.timeout
	}
	args := []string{}
	for i := 0; i+1 < len(template); i += 2 {
		flag, value := template[i], template[i+1]
		// --profile is the single-specialist form, so it replaces a saved
		// specialist set.
		if options.profile != "" && (flag == "--specialists" || flag == "--max-specialists") {
			continue
		}
		if replacement, ok := replace[flag]; ok {
			value = replacement
			delete(replace, flag)
		}
		args = append(args, flag, value)
	}
	for _, flag := range []string{"--base", "--head", "--format", "--timeout"} {
		if value, ok := replace[flag]; ok {
			args = append(args, flag, value)
		}
	}
	for _, extra := range [][2]string{{"--profile", options.profile}, {"--specialists", options.specialists}, {"--max-specialists", options.maxSpecialists}, {"--exit-code-policy", options.exitPolicy}} {
		if extra[1] == "" {
			continue
		}
		// A pass-through flag replaces the saved one, such as a saved
		// --specialists auto replaced by --specialists none.
		replaced := false
		for i := 0; i+1 < len(args); i += 2 {
			if args[i] == extra[0] {
				args[i+1], replaced = extra[1], true
			}
		}
		if !replaced {
			args = append(args, extra[0], extra[1])
		}
	}
	if options.strictness != diagnostics.StrictnessStandard {
		args = append(args, "--strictness", options.strictness.String())
	}
	if options.verbose {
		args = append(args, "--verbose")
	}
	if options.note != "" {
		args = append(args, "--note", options.note)
	}
	return append([]string{"yu", "local-git", "model-review"}, args...)
}

// maxNoteFileBytes bounds how much of a --note-file is read; the note itself
// is at most 4 KiB after trimming.
const maxNoteFileBytes = 64 << 10

// readReviewNote is the note of --note or --note-file, checked as it will be
// sent.
func readReviewNote(text, path string) (string, error) {
	if path == "" {
		note, err := review.ReviewerNoteText(text)
		if err != nil {
			return "", fmt.Errorf("--note: %w", err)
		}
		return note, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("--note-file: %w", err)
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxNoteFileBytes+1))
	if err != nil {
		return "", fmt.Errorf("--note-file: %w", err)
	}
	if len(content) > maxNoteFileBytes {
		return "", fmt.Errorf("--note-file: %w", review.ErrReviewerNoteTooLong)
	}
	note, err := review.ReviewerNoteText(strings.TrimPrefix(string(content), string(rune(0xfeff))))
	if err != nil {
		return "", fmt.Errorf("--note-file: %w", err)
	}
	return note, nil
}

func writeLatestReviewUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: yu review [--format text|json|sarif|markdown|brief] [--strictness serious|standard|all | --all] [--verbose] [--timeout DURATION] [--profile ID | --specialists auto|none|ID[,ID...] [--max-specialists N]] [--exit-code-policy default|findings|strict|always-zero] [--branch [--head REF] | --since-last | --last-commit | --base REF [--head REF] | --uncommitted | --staged] [--checks|--no-checks] [--model-checks] [--note TEXT | --note-file PATH] [--issue N|OWNER/REPO#N|URL ... | --no-issues] [--ignore-config] [--directory PATH] [--stop-on-stdin-close]")
	fmt.Fprintln(w, "       review the latest change with the setup yu init made; see docs/getting-started.md")
	fmt.Fprintln(w, "       --ignore-config: use the defaults, without reading .da-yu/config.yaml; see docs/config.md")
	fmt.Fprintln(w, "       --issue: also read this GitHub issue as stated intent; --no-issues: read no linked issue")
	fmt.Fprintln(w, "       --branch: HEAD against its merge base with the default branch")
	fmt.Fprintln(w, "       --since-last: HEAD against the head of your last finished review of the branch")
	fmt.Fprintln(w, "       --last-commit: HEAD against its first parent")
	fmt.Fprintln(w, "       --base REF [--head REF]: exactly these two commits")
	fmt.Fprintln(w, "       --uncommitted: your staged, unstaged and untracked changes against HEAD; --staged: only the staged ones")
	fmt.Fprintln(w, "       with none of them: the commits since your last review of the branch when nothing else changed,")
	fmt.Fprintln(w, "       else the branch when HEAD has commits since that merge base, else the last commit")
	fmt.Fprintln(w, "       yu review <path>   (review a local fixture file)")
}

// parseLatestReviewFlags reads `yu review` flags; each but --issue is
// allowed once.
func parseLatestReviewFlags(args []string, stdout, stderr io.Writer) (latestReviewOptions, int, bool) {
	var options latestReviewOptions
	var strictness string
	flags := flag.NewFlagSet("yu review", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	for name, target := range map[string]*string{"directory": &options.directory, "base": &options.base, "head": &options.head, "format": &options.format, "timeout": &options.timeout, "profile": &options.profile, "specialists": &options.specialists, "max-specialists": &options.maxSpecialists, "exit-code-policy": &options.exitPolicy, "note": &options.note, "note-file": &options.noteFile, "strictness": &strictness} {
		flags.StringVar(target, name, "", name)
	}
	flags.BoolVar(&options.branch, "branch", false, "branch")
	flags.BoolVar(&options.sinceLast, "since-last", false, "since-last")
	flags.BoolVar(&options.lastCommit, "last-commit", false, "last-commit")
	flags.BoolVar(&options.uncommitted, "uncommitted", false, "uncommitted")
	flags.BoolVar(&options.staged, "staged", false, "staged")
	flags.BoolVar(&options.all, "all", false, "all")
	flags.BoolVar(&options.verbose, "verbose", false, "verbose")
	flags.BoolVar(&options.checks, "checks", false, "checks")
	flags.BoolVar(&options.noChecks, "no-checks", false, "no-checks")
	flags.BoolVar(&options.modelChecks, "model-checks", false, "model-checks")
	flags.BoolVar(&options.stopOnStdinClose, "stop-on-stdin-close", false, "stop-on-stdin-close")
	flags.BoolVar(&options.ignoreConfig, "ignore-config", false, "ignore-config")
	flags.BoolVar(&options.noIssues, "no-issues", false, "no-issues")
	flags.Func("issue", "issue", func(value string) error {
		mention, ok := parseIssueArgument(value)
		if !ok {
			return errors.New("give an issue number, OWNER/REPO#NUMBER or https://github.com/OWNER/REPO/issues/NUMBER")
		}
		options.issues = append(options.issues, mention)
		return nil
	})
	seen := map[string]bool{}
	for _, argument := range args {
		if name := strings.TrimLeft(strings.SplitN(argument, "=", 2)[0], "-"); strings.HasPrefix(argument, "-") && name != "" {
			// --issue is the one flag that may be given more than once.
			if seen[name] && name != "issue" {
				fmt.Fprintf(stderr, "yu review: --%s was given twice.\n", name)
				return options, 2, true
			}
			seen[name] = true
		}
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeLatestReviewUsage(stdout)
			return options, 0, true
		}
		fmt.Fprintln(stderr, "yu review: "+err.Error())
		writeLatestReviewUsage(stderr)
		return options, 2, true
	}
	if flags.NArg() != 0 {
		fmt.Fprintf(stderr, "yu review: unexpected argument %q; give either one fixture path or flags.\n", flags.Arg(0))
		writeLatestReviewUsage(stderr)
		return options, 2, true
	}
	kinds := 0
	for _, given := range []bool{options.branch, options.sinceLast, options.lastCommit, seen["base"], options.uncommitted, options.staged} {
		if given {
			kinds++
		}
	}
	if kinds > 1 {
		fmt.Fprintln(stderr, "yu review: give one of --branch, --since-last, --last-commit, --base, --uncommitted or --staged, not more.")
		return options, 2, true
	}
	if (options.lastCommit || options.sinceLast) && seen["head"] {
		name := "--last-commit"
		if options.sinceLast {
			name = "--since-last"
		}
		fmt.Fprintf(stderr, "yu review: %s reviews HEAD, so it cannot be combined with --head.\n", name)
		return options, 2, true
	}
	if (options.uncommitted || options.staged) && seen["head"] {
		name := "--uncommitted"
		if options.staged {
			name = "--staged"
		}
		fmt.Fprintf(stderr, "yu review: %s reviews your changes against HEAD, so it cannot be combined with --head.\n", name)
		return options, 2, true
	}
	if options.checks && options.noChecks {
		fmt.Fprintln(stderr, "yu review: give --checks or --no-checks, not both.")
		return options, 2, true
	}
	if options.modelChecks && options.noChecks {
		fmt.Fprintln(stderr, "yu review: --model-checks needs the repository checks, so it cannot be combined with --no-checks.")
		return options, 2, true
	}
	if options.format != "" && options.format != "text" && options.format != "json" && options.format != "sarif" && options.format != "markdown" && options.format != "brief" {
		fmt.Fprintln(stderr, "yu review: --format must be text, json, sarif, markdown or brief.")
		return options, 2, true
	}
	if seen["strictness"] {
		level, ok := diagnostics.ParseStrictness(strictness)
		if !ok {
			fmt.Fprintln(stderr, "yu review: --strictness must be serious, standard or all.")
			return options, 2, true
		}
		options.strictness = level
	}
	if options.all {
		if seen["strictness"] && options.strictness != diagnostics.StrictnessAll {
			fmt.Fprintln(stderr, "yu review: --all is the same as --strictness all, so it cannot be combined with --strictness "+options.strictness.String()+".")
			return options, 2, true
		}
		options.strictness = diagnostics.StrictnessAll
	}
	options.strictnessSet = seen["strictness"] || options.all
	if seen["note"] && seen["note-file"] {
		fmt.Fprintln(stderr, "yu review: give --note or --note-file, not both.")
		return options, 2, true
	}
	note, err := readReviewNote(options.note, options.noteFile)
	if err != nil {
		fmt.Fprintf(stderr, "yu review: %v. Nothing was sent.\n", err)
		return options, 2, true
	}
	options.note = note
	if options.noIssues && len(options.issues) > 0 {
		fmt.Fprintln(stderr, "yu review: give --issue or --no-issues, not both.")
		return options, 2, true
	}
	return options, 0, false
}

// latestReviewPrinter writes the lines around a review to w with the
// wizard's width, marks and colors.
func latestReviewPrinter(ctx context.Context, w io.Writer, checkout string) *initWizard {
	printer := &initWizard{ctx: ctx, out: w, errOut: w, checkout: checkout, style: newInitStyle(w, false)}
	printer.ok, printer.wait, printer.bad, printer.optional = printer.style.marks()
	return printer
}

// latestSelection is the change latestChange picked: the two commits, the
// base's label for printSelection, and the kind of review. reason says why
// the kind was chosen when no flag chose it. built is the commit built for a
// review of uncommitted changes, which the review's caller removes, and since
// the last review of the branch for a review since it.
type latestSelection struct {
	base, label, head string
	source            localCheckoutSource
	kind, reason      string
	built             *uncommittedChange
	since             *sinceLastReview
}

// latestChange picks the two commits of the latest change, or explains why
// there is nothing to send. code is the exit code for a problem.
func latestChange(ctx context.Context, w *initWizard, options latestReviewOptions) (choice latestSelection, code int, problem string) {
	choice.head = "HEAD"
	if options.head != "" {
		value, err := initNormalizeSelection(ctx, w.checkout, options.head)
		if err != nil {
			return latestSelection{}, 2, "--head: " + err.Error()
		}
		choice.head = value
	}
	switch {
	case options.base != "":
		value, err := initNormalizeSelection(ctx, w.checkout, options.base)
		if err != nil {
			return latestSelection{}, 2, "--base: " + err.Error()
		}
		choice.base, choice.kind = value, reviewKindCommits
	case options.lastCommit:
		return lastCommitChange(ctx, w, choice)
	default:
		choice.kind = reviewKindBranch
		choice.base, choice.label = initDefaultMergeBase(ctx, w.checkout, choice.head)
		if !options.branch && options.head == "" {
			if choice.base == "" {
				choice.reason = "Chosen because there is no main or master branch to compare with."
				return lastCommitChange(ctx, w, choice)
			}
			if gitRevParse(ctx, w.checkout, choice.base) == gitRevParse(ctx, w.checkout, choice.head) {
				choice.reason = fmt.Sprintf("Chosen because HEAD has no commits since %s.", mergeBaseText(choice))
				return lastCommitChange(ctx, w, choice)
			}
			choice.reason = fmt.Sprintf("Chosen because HEAD has commits since %s.", mergeBaseText(choice))
		}
		if choice.base == "" {
			return latestSelection{}, 3, "no main or master branch was found here (locally or on origin), so there is no default branch to compare against. Pass --base REF, for example --base main, or --last-commit."
		}
	}
	choice.source, problem = w.resolvePair(choice.base, choice.head)
	if problem == "" {
		return choice, 0, ""
	}
	if options.base == "" && options.head == "" && strings.Contains(problem, "same commit") {
		return latestSelection{}, 3, fmt.Sprintf("HEAD (%s) has no commits since %s, so the branch has no change of its own. Nothing was sent. Run yu review --last-commit to review its last commit, or pass --base REF.", initShort(strings.TrimSpace(gitRevParse(ctx, w.checkout, "HEAD"))), mergeBaseText(choice))
	}
	code = 2
	if options.base == "" && options.head == "" {
		code = 3
	}
	return latestSelection{}, code, problem
}

// mergeBaseText names the base of a branch review in a sentence.
func mergeBaseText(choice latestSelection) string {
	if choice.label == "" {
		return choice.base
	}
	return "its " + choice.label
}

// lastCommitChange completes choice as HEAD against its first parent, or
// explains that HEAD has no parent.
func lastCommitChange(ctx context.Context, w *initWizard, choice latestSelection) (latestSelection, int, string) {
	choice.kind, choice.label = reviewKindLastCommit, "first parent of HEAD"
	head, _, err := initGit(ctx, w.checkout, "rev-parse", "--verify", "--quiet", "--end-of-options", "HEAD^{commit}")
	if err != nil {
		return latestSelection{}, 3, "this repository has no commits yet. Nothing was sent. Commit your change and run yu review again."
	}
	parent, _, err := initGit(ctx, w.checkout, "rev-parse", "--verify", "--quiet", "--end-of-options", "HEAD^1^{commit}")
	if err != nil {
		return latestSelection{}, 3, fmt.Sprintf("HEAD (%s) is the first commit in this repository, so there is no earlier commit to compare it with. Nothing was sent.", initShort(head))
	}
	choice.base = parent
	var problem string
	if choice.source, problem = w.resolvePair(choice.base, choice.head); problem != "" {
		return latestSelection{}, 3, problem
	}
	return choice, 0, ""
}

// sayReviewKind says what kind of review runs and, when it was chosen
// automatically, why and which flags pick another.
func (w *initWizard) sayReviewKind(choice latestSelection) {
	w.say("  Reviewing:  %s", reviewKindSummary(w.ctx, w.checkout, choice))
	if choice.reason == "" {
		return
	}
	others := "--branch, --base A --head B"
	switch choice.kind {
	case reviewKindBranch:
		others = "--last-commit, --base A --head B"
	case reviewKindSinceLast:
		others = "--branch, --last-commit, --base A --head B"
	}
	w.say("  %s Others: %s", choice.reason, others)
}

// reviewKindSummary says in a few words what a selection of latestChange
// reviews.
func reviewKindSummary(ctx context.Context, checkout string, choice latestSelection) string {
	switch choice.kind {
	case reviewKindBranch:
		subject := choice.head
		if branch := reviewedBranch(ctx, checkout, choice.head); branch != "" {
			subject = branch
		}
		return fmt.Sprintf("the commits on %s since %s", subject, mergeBaseText(choice))
	case reviewKindLastCommit:
		return "the last commit, HEAD against its first parent"
	case reviewKindUncommitted:
		return "your staged, unstaged and untracked changes against HEAD"
	case reviewKindStaged:
		return "your staged changes against HEAD"
	case reviewKindSinceLast:
		if choice.since != nil {
			return sinceLastSummary(choice.since)
		}
	}
	return "exactly the two commits below"
}

// reviewedBranch names the branch that head, a selection of latestChange, is
// the tip of, as it is shown, or is empty for a detached HEAD, a tag or a
// commit.
func reviewedBranch(ctx context.Context, checkout, head string) string {
	name := gitBranch(ctx, checkout, head)
	if name == "" {
		return ""
	}
	return terminalText(name, maxBranchCharacters)
}

// gitBranch is the full name, as Git gives it, of the branch that head is the
// tip of, or is empty for a detached HEAD, a tag or a commit.
func gitBranch(ctx context.Context, checkout, head string) string {
	if head == "HEAD" {
		value, _, err := initGit(ctx, checkout, "symbolic-ref", "--quiet", "HEAD")
		if err != nil {
			return ""
		}
		head = value
	}
	name, ok := strings.CutPrefix(strings.TrimSpace(head), "refs/heads/")
	if !ok {
		return ""
	}
	return name
}

func gitRevParse(ctx context.Context, checkout, ref string) string {
	value, _, err := initGit(ctx, checkout, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return ref
	}
	return value
}

// missingReviewKeys names the setup's key variables that have no key in the
// environment, the credential store or this session.
func missingReviewKeys(setup initSetup) []string {
	if !setup.remote || setup.provider.key == ollamaSigninProvider {
		return nil
	}
	missing := []string{}
	for _, name := range setup.credentials {
		if !providerKeyStatus(name).available() {
			missing = append(missing, name)
		}
	}
	return missing
}

// reviewChecksInput is a review's standard input: the checks question reads
// it, or --stop-on-stdin-close watches it. Tests replace it.
var reviewChecksInput io.Reader = os.Stdin

// setupProblem is why a review cannot start: the exit code, what is wrong,
// and the commands that fix it.
type setupProblem struct {
	code int
	text string
	next []string
}

// reviewSetup loads the setup in dir for a review of checkout.
func reviewSetup(ctx context.Context, checkout, dir string) (repositorySetup, *setupProblem) {
	if !setupExists(dir) {
		return repositorySetup{}, &setupProblem{3, fmt.Sprintf("this repository has no Da Yu setup yet (looked in %s). Nothing was sent.", initDisplayPath(dir)), []string{"yu init"}}
	}
	repo, err := loadRepositorySetup(ctx, checkout, dir)
	if err != nil {
		return repositorySetup{}, &setupProblem{4, fmt.Sprintf("the setup in %s cannot be used (%s). Nothing was sent.", initDisplayPath(dir), err), []string{"yu doctor", "yu init"}}
	}
	if !sameCheckout(repo.templateCheckout, checkout) {
		return repositorySetup{}, &setupProblem{2, fmt.Sprintf("the setup in %s is for %s, not this repository. Nothing was sent.", initDisplayPath(dir), initDisplayPath(repo.templateCheckout)), []string{"cd " + updateShellLine([]string{repo.templateCheckout}) + " && yu review", "yu init"}}
	}
	return repo, nil
}

// maxBranchCharacters bounds the branch name kept with a review.
const maxBranchCharacters = 200

// runLatestReview is `yu review` without a fixture path.
func runLatestReview(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	options, code, done := parseLatestReviewFlags(args, stdout, stderr)
	if done {
		return code
	}
	if options.stopOnStdinClose {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		go func() {
			_, _ = io.Copy(io.Discard, reviewChecksInput)
			cancel()
		}()
	}
	checkout, err := findRepositoryCheckout(ctx)
	if err != nil {
		return commandFail(stderr, 2, "review", "this folder is not inside a Git checkout, or git is not installed. Nothing was sent.", "cd REPOSITORY && yu review", "yu review <path>   (a fixture file)")
	}
	dir := discoverSetupDirectory(ctx, checkout)
	if options.directory != "" {
		if dir, err = initValidateDirectory(options.directory); err != nil {
			fmt.Fprintln(stderr, "yu review: --directory: "+err.Error())
			return 2
		}
	}
	repo, problem := reviewSetup(ctx, checkout, dir)
	if problem != nil {
		return commandFail(stderr, problem.code, "review", problem.text, problem.next...)
	}
	printer := latestReviewPrinter(ctx, stderr, checkout)
	// A brief is written from the review that the JSON result describes, in
	// place of that result.
	out, briefed := stdout, options.format == "brief"
	if briefed {
		options.format, out = "json", io.Discard
	}
	run := runLatestChange(ctx, printer, repo, options, out, stderr)
	defer run.uncommitted.remove()
	code = run.code
	if briefed && run.outcome.view != nil {
		kept := appReview(run.outcome.view, run.base, run.head)
		kept.Note, kept.Branch, kept.Kind = options.note, run.branch, run.kind
		kept.LinkedIssues = recordedLinkedIssues(run.linkedIssues)
		var ignored int
		kept.Findings, ignored = withoutIgnored(kept.Findings)
		if err := writeBrief(run.uncommitted.context(ctx), checkout, repo, *kept, run.strictness, ignored, false, stdout, stderr); err != nil {
			code = commandFail(stderr, 1, "review", "the brief could not be written.")
		}
	}
	// The update notice follows a review only on a terminal, never in CI logs.
	if run.ran && initTerminal(stderr) {
		if line := updateNotice(ctx); line != "" {
			printer.hint("  " + line)
		}
	}
	return code
}

// latestChangeRun is how runLatestChange ended: the exit code, whether a
// review started, its outcome, and the two commits it compared.
type latestChangeRun struct {
	code       int
	ran        bool
	outcome    modelReviewOutcome
	base, head string
	// branch is the reviewed branch, or empty.
	branch string
	// kind is the kind of review, such as reviewKindBranch.
	kind string
	// recordID names the review in the history, when it was kept.
	recordID string
	// strictness is the level of the review's output: the flag's, else the
	// config's. configStrictness is the config's alone, the default level
	// of the kept review.
	strictness, configStrictness diagnostics.Strictness
	// uncommitted is the commit built for a review of uncommitted changes,
	// or nil. The caller removes it once it no longer reads the head.
	uncommitted *uncommittedChange
	// linkedIssues are the linked issues the review handled, read or not.
	linkedIssues []localreview.LinkedIssue
}

// runLatestChange picks the latest change, says what will be reviewed and
// where it is sent, then runs the review. Its lines go to the printer
// (standard error for `yu review`), so the result on stdout stays one
// document in every format.
func runLatestChange(ctx context.Context, w *initWizard, repo repositorySetup, options latestReviewOptions, stdout, stderr io.Writer) (run latestChangeRun) {
	code, ran := 0, false
	defer func() { run.code, run.ran = code, ran }()
	w.say("%s", w.style.paint(initToneHeading, "Da Yu · review the latest change"))
	var choice latestSelection
	var problem string
	if options.uncommitted || options.staged {
		choice, code, problem = uncommittedSelection(ctx, w, repo.directory, options.staged)
	} else {
		choice, code, problem = latestChoice(ctx, w, repo, options)
	}
	if problem != "" {
		w.say("  %s %s", w.wait, strings.ToUpper(problem[:1])+problem[1:])
		return
	}
	source := choice.source
	branchHead := choice.head
	if choice.built != nil {
		// Every later step reads the built commit through ctx.
		run.uncommitted, ctx, branchHead = choice.built, choice.built.context(ctx), "HEAD"
	}
	// The record of the branch is kept under its full name; run.branch is
	// the name as it is shown.
	branchName := gitBranch(ctx, w.checkout, branchHead)
	if choice.since != nil {
		branchName = choice.since.branch
	}
	run.branch, run.kind = "", choice.kind
	if branchName != "" {
		run.branch = terminalText(branchName, maxBranchCharacters)
	}
	w.sayReviewKind(choice)
	summary := initSummarizeChange(ctx, w.checkout, source.base, source.head)
	hint := summary.uncommitted && choice.built == nil
	summary.uncommitted = false
	if choice.built != nil {
		// The built commit is not one of the author's; the files it changes
		// say what the review covers.
		summary.commits = -1
	}
	w.printSelection(choice.base, choice.label, choice.head, source, summary)
	if hint {
		w.say("  You also have uncommitted changes; add --uncommitted to review them.")
	}
	config, configCode := loadReviewConfig(ctx, w, source.base, source.head, options.ignoreConfig)
	if configCode != 0 {
		code = configCode
		return
	}
	if !options.strictnessSet {
		options.strictness = config.strictness
	}
	run.strictness, run.configStrictness = options.strictness, config.strictness
	ctx = withReviewConfig(ctx, config)
	if choice.since != nil {
		ctx = withSinceLast(ctx, choice.since.policyTree)
	}
	if missing := missingReviewKeys(repo.setup); len(missing) != 0 {
		for _, name := range missing {
			w.say("  %s No API key for %s: it is not set in this shell and no key is saved for it. Nothing was sent. Save it once (the input is hidden), or export it without showing it:", w.bad, name)
			w.sayVerbatim("    yu keys set " + name)
			w.sayVerbatim("    read -rs " + name + " && export " + name)
		}
		code = 3
		return
	}
	w.say("  A review sends the selected source to %s.", repo.setup.destination())
	command := latestReviewCommand(repo.template, source.base, source.head, options)
	// With --stop-on-stdin-close, standard input is watched, so the checks
	// question is never asked.
	input := reviewChecksInput
	if options.stopOnStdinClose {
		input = nil
	}
	if reviewChecksAllowed(ctx, w, repo.directory, options, input) {
		command = append(command, "--repository-checks")
		if options.modelChecks {
			command = append(command, "--model-checks")
		}
	} else if options.modelChecks {
		w.say("  %s --model-checks needs the repository checks, which are off for this review. Nothing was sent. Pass --checks too, or run yu checks on.", w.bad)
		code = 2
		return
	}
	parsed, repository, _, _, err := parseLocalModelReview(command[3:])
	if err == nil && parsed.investigation != "" && len(config.instructions) > 0 {
		w.say("  %s %s sets instructions, which this setup's review does not send: it runs as an investigation.", w.wait, localreview.ReviewConfigPath)
	}
	if err != nil {
		var unknown errUnknownModelReviewProfile
		if errors.As(err, &unknown) {
			w.say("  %s %s", w.bad, unknown.Error())
		} else {
			w.say("  %s These flags cannot be combined with this setup's review (for example --profile with --specialists, or a --timeout over 15m). Nothing was sent.", w.bad)
		}
		code = 2
		return
	}
	learnings, unreadable := enabledLearnings(repository, w.checkout)
	switch {
	case unreadable != "":
		w.say("  %s %s", w.wait, unreadable)
	case parsed.investigation != "" && len(learnings) > 0:
		w.say("  %s Your learnings are not sent: this setup's review runs as an investigation.", w.wait)
	default:
		ctx = withReviewLearnings(ctx, learnings)
	}
	switch {
	case options.noIssues:
	case config.linkedIssuesOff:
		if len(options.issues) > 0 {
			w.say("  %s No linked issue is read: %s sets intent.linked_issues: off.", w.wait, localreview.ReviewConfigPath)
		}
	case parsed.investigation != "":
		if len(options.issues) > 0 {
			w.say("  %s No linked issue is read: this setup's review runs as an investigation.", w.wait)
		}
	default:
		// A commit built from uncommitted changes has no message to read.
		linked, notListed := readReviewLinkedIssues(ctx, w.checkout, source.base, source.head, options.issues, choice.built == nil, !repo.setup.remote)
		for _, line := range localreview.LinkedIssueLines(linked, notListed) {
			w.say("  %s %s", w.wait, line)
		}
		run.linkedIssues = linked
		ctx = withReviewLinkedIssues(ctx, linked, notListed)
	}
	w.say("  Running the review. This can take several minutes; press Ctrl-C to stop.")
	// On a terminal a person reads the view, which starts with the verdict;
	// --verbose and every other output keep the text document.
	viewed := !options.verbose && latestReviewFormat(command) == "text" && initTerminal(stdout)
	var document bytes.Buffer
	out := stdout
	if viewed {
		out = &document
	}
	// Keys are assigned after ranking, before the result is shown and kept.
	tracker := newFindingTracker(repository, w.checkout, repo.directory)
	tracker.since, tracker.wholeBranch = choice.since, choice.kind == reviewKindBranch && choice.label != ""
	if choice.since != nil {
		tracker.started, tracker.startedKnown = &choice.since.entry, true
	} else {
		tracker.started, tracker.startedKnown = tracker.branchRecorded(branchName)
	}
	defer tracker.close()
	var outcome modelReviewOutcome
	code = runLocalGitModelReviewObserved(ctx, command[3:], out, stderr, func(result modelReviewOutcome) findingMarks {
		outcome = result
		if result.view == nil {
			return findingMarks{}
		}
		result.view.keys = tracker.assign(ctx, result.view, source.head)
		if result.view.finished {
			tracker.recheck(result.recheck)
		}
		result.view.resembles = tracker.resembles
		return findingMarks{keys: result.view.keys, ignored: tracker.ignored, resembles: tracker.resembles, incremental: tracker.incremental()}
	})
	if outcome.view != nil {
		// Ignored findings may have lifted the blocked disposition, and
		// carried findings raised it.
		outcome.advisory = outcome.status == "findings" && outcome.view.ci == "inconclusive"
		if len(tracker.ignored) > 0 && len(outcome.view.ignored) == 0 {
			w.say("  %s This review's findings match findings you ignored, but the result had no room to mark them, so they are reported and count as usual.", w.wait)
		}
	}
	run.outcome, run.base, run.head = outcome, source.base, source.head
	if viewed {
		if outcome.view == nil {
			_, _ = stdout.Write(document.Bytes())
		} else {
			outcome.view.render(newOutPrinter(ctx, stdout), code, localreview.RenderOptions{Strictness: options.strictness})
		}
	}
	if outcome.status != "" {
		recordLastReview(ctx, repo.directory, lastReview{Status: outcome.status, Findings: outcome.findings, Base: source.base, Head: source.head})
		if outcome.view != nil {
			kept := appReview(outcome.view, source.base, source.head)
			kept.Note, kept.Branch, kept.Kind = options.note, run.branch, run.kind
			kept.LinkedIssues = recordedLinkedIssues(run.linkedIssues)
			kept.Strictness = keptStrictness(config.strictness)
			id, err := recordReviewHistory(ctx, repo.directory, kept)
			if err != nil {
				w.say("  %s The review could not be kept in this repository's review history (%v).", w.wait, err)
			}
			run.recordID = id
			tracker.branch = branchEntry(ctx, repo, choice, branchName, outcome.view, config.digest)
			if err := tracker.save(ctx, id); err != nil {
				w.say("  %s The finding keys could not be kept for later reviews (%v).", w.wait, err)
			}
			if tracker.branchLine != "" {
				w.say("  %s %s", w.wait, tracker.branchLine)
			}
		}
		if line := tracker.unusableLine(); line != "" {
			w.say("  %s %s", w.wait, line)
		}
		for _, line := range tracker.lifted {
			w.say("  %s %s", w.wait, line)
		}
		if viewed && outcome.view != nil {
			ran = true
			return
		}
		if outcome.regressions > 0 {
			w.say("  %s The repository's own tests show %d regression%s: tests that passed on base fail on head. The result lists them under check regressions.", w.bad, outcome.regressions, initPlural(outcome.regressions))
		}
		w.say("%s", latestOutcomeLine(w, outcome))
		if len(outcome.unfinished) > 0 {
			w.say("  %s Not finished: %s. The result covers only the reviewers that finished.", w.wait, strings.Join(outcome.unfinished, ", "))
		}
	}
	ran = true
	return
}

// latestReviewFormat is the output format of a review command line.
func latestReviewFormat(command []string) string {
	for i := 3; i+1 < len(command); i++ {
		if command[i] == "--format" {
			return command[i+1]
		}
	}
	return "json"
}

// latestOutcomeLine says what a finished review means, in the words the
// first review in `yu init` uses.
func latestOutcomeLine(w *initWizard, outcome modelReviewOutcome) string {
	switch outcome.status {
	case "findings":
		// The view counts distinct findings, as its ignored findings are.
		note, count := "", outcome.findings
		if outcome.view != nil {
			count = len(outcome.view.ranked)
		}
		if outcome.view != nil && len(outcome.view.ignored) > 0 {
			note = fmt.Sprintf(" %d of them match findings you ignored and never block.", len(outcome.view.ignored))
		} else if outcome.advisory {
			note = advisoryOutcomeNote
		}
		return fmt.Sprintf("  %s Review finished: %d confirmed finding%s. Each was proposed by the finder and confirmed by the checker; the review is not a complete audit (comprehensive clearance: false).%s", w.ok, count, initPlural(count), note)
	case "no_candidates":
		if outcome.regressions > 0 {
			return fmt.Sprintf("  %s Review finished: the models confirmed no problem beyond the regressions above. It is not a complete audit.", w.wait)
		}
		if outcome.view != nil && outcome.view.incremental != nil && outcome.view.ci == "blocked" {
			return fmt.Sprintf("  %s Review finished: no new problem was found and confirmed, but findings carried from your last review of the branch still block.", w.bad)
		}
		return fmt.Sprintf("  %s Review finished: no problems were found and confirmed for this change. That is not proof the change is correct; it is not a complete audit.", w.ok)
	case "incomplete":
		return fmt.Sprintf("  %s The review could not cover everything; see coverage and omissions in the result.", w.wait)
	case "canceled":
		return fmt.Sprintf("  %s The review was stopped before it finished.", w.wait)
	case "refused":
		return fmt.Sprintf("  %s The review was refused; the result says why.", w.bad)
	}
	return fmt.Sprintf("  %s The review did not finish (%s); the result says why.", w.bad, outcome.status)
}
