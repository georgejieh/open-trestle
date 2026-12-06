package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/georgejieh/open-trestle/internal/fileauthority"
	"github.com/georgejieh/open-trestle/internal/findingtrack"
	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

// `trestle findings` lists the tracked findings of the repository by state,
// and ignores or reopens one. Ignores live in the review state folder, which
// only this account reads; nothing in the checkout decides one. A reason is
// masked by the secret scanner before it is kept, and never reaches a model.

func writeFindingsUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: trestle findings")
	fmt.Fprintln(w, "       trestle findings ignore KEY --reason TEXT")
	fmt.Fprintln(w, "       trestle findings reopen KEY")
	fmt.Fprintln(w, "       list this repository's tracked findings by state; ignore one in later reviews, up to the severity it has now, or reopen one you ignored; it sends nothing; see docs/review-state.md")
}

// findingsStates are the states `trestle findings` lists, in order, with
// their headings.
var findingsStates = []struct{ state, heading string }{
	{findingtrack.StateOpen, "Open"},
	{findingtrack.StateIgnored, "Ignored by you"},
	{findingtrack.StateGone, "Gone (their lines were deleted)"},
	{findingtrack.StateNotReported, "Not reported again"},
}

// runFindings is `trestle findings`.
func runFindings(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		writeFindingsUsage(stdout)
		return 0
	}
	command, key, reason, ok := parseFindingsArgs(args, stderr)
	if !ok {
		writeFindingsUsage(stderr)
		return 2
	}
	checkout, err := findRepositoryCheckout(ctx)
	if err != nil {
		return commandFail(stderr, 2, "findings", "this folder is not inside a Git checkout, or git is not installed.", "cd REPOSITORY && trestle findings")
	}
	folder, problem := findingsFolder(ctx, checkout)
	if problem != nil {
		return commandFail(stderr, problem.code, "findings", problem.text, problem.next...)
	}
	switch command {
	case "ignore":
		err = ignoreFinding(ctx, folder, key, reason, stderr)
		if errors.Is(err, reviewapp.ErrUnknownFinding) && baseSideKey(ctx, checkout, key) {
			err = reviewapp.ErrBaseSideFinding
		}
	case "reopen":
		err = changeTrackedFindings(ctx, folder, func(findings []findingtrack.Tracked) error { return findingtrack.ReopenFinding(findings, key) })
	default:
		return listFindings(folder, stdout, stderr)
	}
	switch {
	case errors.Is(err, reviewapp.ErrUnknownFinding):
		return commandFail(stderr, 2, "findings", fmt.Sprintf("no tracked finding of this repository has the key %s.", key), "trestle findings")
	case errors.Is(err, reviewapp.ErrNotIgnored):
		return commandFail(stderr, 2, "findings", key+" is not ignored, so there is nothing to reopen.", "trestle findings")
	case errors.Is(err, reviewapp.ErrBaseSideFinding):
		return commandFail(stderr, 2, "findings", key+" is on removed lines. Later reviews cannot follow removed lines, so it cannot be ignored; it is reported each time a review finds it.", "trestle findings")
	case errors.Is(err, reviewapp.ErrLinesUnknown):
		return commandFail(stderr, 2, "findings", key+" cannot be ignored yet: its last review did not record its lines, so a later review could not tell whether they changed.", "trestle review")
	case errors.Is(err, errScannerMissing):
		return commandFail(stderr, 1, "findings", "the secret scanner is not installed, so the reason cannot be checked for secrets before it is kept.", "trestle doctor")
	case err != nil:
		return commandFail(stderr, 1, "findings", fmt.Sprintf("the tracked findings could not be changed (%v).", err), "trestle state")
	case command == "ignore":
		fmt.Fprintf(stdout, "Ignored %s. Later reviews list it apart and never block on it, unless it is reported at a higher severity.\n", key)
	default:
		fmt.Fprintf(stdout, "Reopened %s. Later reviews report it again.\n", key)
	}
	return 0
}

// parseFindingsArgs reads `trestle findings [ignore KEY --reason TEXT |
// reopen KEY]`, with the flag before or after the key.
func parseFindingsArgs(args []string, stderr io.Writer) (command, key, reason string, ok bool) {
	if len(args) == 0 {
		return "", "", "", true
	}
	command = args[0]
	flags := flag.NewFlagSet("trestle findings", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	reasonSet := false
	if command == "ignore" {
		flags.Func("reason", "reason", func(value string) error {
			if reasonSet {
				return errors.New("--reason was given twice")
			}
			reason, reasonSet = value, true
			return nil
		})
	}
	var keys []string
	rest := args[1:]
	for {
		if err := flags.Parse(rest); err != nil {
			fmt.Fprintln(stderr, "trestle findings: "+err.Error())
			return "", "", "", false
		}
		if flags.NArg() == 0 {
			break
		}
		keys = append(keys, flags.Arg(0))
		rest = flags.Args()[1:]
	}
	switch {
	case command != "ignore" && command != "reopen":
		fmt.Fprintf(stderr, "trestle findings: %q is not ignore or reopen.\n", command)
		return "", "", "", false
	case len(keys) != 1 || !reviewapp.ValidFindingKey(keys[0]):
		fmt.Fprintln(stderr, "trestle findings: give one finding key, F- and 12 hex digits, as trestle findings lists them.")
		return "", "", "", false
	case command == "ignore" && !reasonSet:
		fmt.Fprintln(stderr, "trestle findings: give the reason with --reason.")
		return "", "", "", false
	}
	if command == "ignore" {
		if _, err := reviewapp.IgnoreReason(reason); err != nil {
			fmt.Fprintln(stderr, "trestle findings: --reason: "+err.Error()+".")
			return "", "", "", false
		}
	}
	return command, keys[0], reason, true
}

// findingsFolder is the review state folder of the checkout's setup.
func findingsFolder(ctx context.Context, checkout string) (string, *setupProblem) {
	dir := discoverSetupDirectory(ctx, checkout)
	repo, problem := reviewSetup(ctx, checkout, dir)
	if problem != nil {
		problem.text = strings.TrimSuffix(problem.text, " Nothing was sent.")
		return "", problem
	}
	_, repository, err := parseModelReviewTemplate(repo.template)
	if err != nil {
		return "", &setupProblem{4, fmt.Sprintf("the setup in %s cannot be used (its review command does not parse).", initDisplayPath(dir)), []string{"trestle doctor", "trestle init"}}
	}
	folder, _, err := reviewStateDirectory(repository, checkout)
	if err != nil {
		return "", &setupProblem{1, err.Error() + ".", nil}
	}
	return folder, nil
}

// listFindings prints the tracked findings by state.
func listFindings(folder string, stdout, stderr io.Writer) int {
	path := filepath.Join(folder, findingsFileName)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(stdout, "No tracked findings yet; trestle review adds them.")
		return 0
	}
	tracked, err := readTrackedFindings(path)
	if err != nil {
		return commandFail(stderr, 1, "findings", fmt.Sprintf("%s cannot be read (%v). Reviews run without it until you fix or delete it.", initDisplayPath(path), err), "trestle state")
	}
	for _, state := range findingsStates {
		var lines []string
		for _, value := range tracked {
			if value.State != state.state {
				continue
			}
			where := fmt.Sprintf("%s:%d-%d", value.Path, value.StartLine, value.EndLine)
			if value.Side != findingtrack.SideHead {
				where += " (removed base lines)"
			}
			lines = append(lines, fmt.Sprintf("  %s  %-6s  %s  %s", value.Key, value.Severity, reviewViewText(where), reviewViewText(value.Title)))
			if value.Ignore != nil {
				lines = append(lines, fmt.Sprintf("                  ignored %s at %s: %s", value.Ignore.At.Format(time.DateOnly), value.Ignore.Severity, value.Ignore.Reason))
			}
		}
		if len(lines) > 0 {
			fmt.Fprintf(stdout, "%s:\n%s\n", state.heading, strings.Join(lines, "\n"))
		}
	}
	if len(tracked) == 0 {
		fmt.Fprintln(stdout, "No tracked findings yet; trestle review adds them.")
	}
	return 0
}

// errScannerMissing is the error of an ignore whose reason the secret
// scanner cannot check.
var errScannerMissing = errors.New("the secret scanner is not installed")

// ignoreFinding masks the reason with the secret scanner and ignores the
// finding with key.
func ignoreFinding(ctx context.Context, folder, key, reason string, stderr io.Writer) error {
	masker := briefMasker(stderr)
	if masker == nil {
		return errScannerMissing
	}
	masked, err := masker.Mask(ctx, [][]byte{[]byte(reason)})
	if err != nil || len(masked) != 1 {
		return errors.New("the secret scan of the reason did not complete")
	}
	at := spendingNow().UTC().Truncate(time.Second)
	return changeTrackedFindings(ctx, folder, func(findings []findingtrack.Tracked) error {
		return findingtrack.IgnoreFinding(findings, key, string(masked[0]), at)
	})
}

// changeTrackedFindings changes the tracked findings in folder under the
// store's lock and keeps them. A missing store has no finding to change.
func changeTrackedFindings(ctx context.Context, folder string, change func([]findingtrack.Tracked) error) error {
	info, err := os.Lstat(folder)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return reviewapp.ErrUnknownFinding
	case err != nil || !info.IsDir() || !fileauthority.PrivateDirectory(folder, info):
		return errors.New("the review state folder is not a private folder of this account")
	}
	lock, err := acquireReviewStateLock(ctx, folder)
	if err != nil {
		return err
	}
	defer lock.Close()
	path := filepath.Join(folder, findingsFileName)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return reviewapp.ErrUnknownFinding
	}
	tracked, err := readTrackedFindings(path)
	if err != nil {
		return fmt.Errorf("%s cannot be read: %w", findingsFileName, err)
	}
	if err := change(tracked); err != nil {
		return err
	}
	encoded, err := findingtrack.Encode(tracked, spendingNow().UTC())
	if err != nil {
		return err
	}
	return fileauthority.ReplaceProtectedFile(context.WithoutCancel(ctx), path, encoded, findingtrack.MaxBytes, nil)
}

// serviceIgnore ignores a tracked finding for the terminal app and the web
// UI, as `trestle findings ignore` does.
func serviceIgnore(ctx context.Context, checkout, key, reason string) error {
	folder, err := serviceFindingsFolder(ctx, checkout, key)
	if err != nil {
		return err
	}
	if _, err := reviewapp.IgnoreReason(reason); err != nil {
		return err
	}
	err = ignoreFinding(ctx, folder, key, reason, io.Discard)
	if errors.Is(err, reviewapp.ErrUnknownFinding) && baseSideKey(ctx, checkout, key) {
		return reviewapp.ErrBaseSideFinding
	}
	return err
}

// baseSideKey reports whether a review in the setup's history gave key to a
// finding on removed lines, which is never tracked.
func baseSideKey(ctx context.Context, checkout, key string) bool {
	for _, record := range readReviewHistory(discoverSetupDirectory(ctx, checkout)) {
		for _, finding := range record.Review.Findings {
			if finding.Key == key && finding.Side != findingtrack.SideHead {
				return true
			}
		}
	}
	return false
}

// serviceReopen reopens a finding you ignored for the terminal app and the
// web UI, as `trestle findings reopen` does.
func serviceReopen(ctx context.Context, checkout, key string) error {
	folder, err := serviceFindingsFolder(ctx, checkout, key)
	if err != nil {
		return err
	}
	return changeTrackedFindings(ctx, folder, func(findings []findingtrack.Tracked) error { return findingtrack.ReopenFinding(findings, key) })
}

func serviceFindingsFolder(ctx context.Context, checkout, key string) (string, error) {
	if checkout == "" {
		return "", errors.New("this folder is not inside a Git checkout")
	}
	if !reviewapp.ValidFindingKey(key) {
		return "", reviewapp.ErrUnknownFinding
	}
	folder, problem := findingsFolder(ctx, checkout)
	if problem != nil {
		return "", errors.New(problem.text)
	}
	return folder, nil
}

// storedTracked are the tracked findings of the setup's review state; a
// store that cannot be read gives none.
func storedTracked(ctx context.Context, checkout string) []findingtrack.Tracked {
	folder, problem := findingsFolder(ctx, checkout)
	if problem != nil {
		return nil
	}
	tracked, err := readTrackedFindings(filepath.Join(folder, findingsFileName))
	if err != nil {
		return nil
	}
	return tracked
}

// storedIgnores are the findings you ignore now, by key, as the review state
// of the setup says; a store that cannot be read gives none.
func storedIgnores(ctx context.Context, checkout string) map[string]findingtrack.Ignore {
	return ignoresOf(storedTracked(ctx, checkout))
}

func ignoresOf(tracked []findingtrack.Tracked) map[string]findingtrack.Ignore {
	ignores := map[string]findingtrack.Ignore{}
	for _, value := range tracked {
		if value.Ignore != nil {
			ignores[value.Key] = *value.Ignore
		}
	}
	return ignores
}

// appIgnores are the ignored findings of tracked for a front end, newest
// ignore first, and how many past reviewapp.MaxListedIgnores are left out.
func appIgnores(tracked []findingtrack.Tracked) ([]reviewapp.TrackedIgnore, int) {
	var ignored []findingtrack.Tracked
	for _, value := range tracked {
		if value.Ignore != nil {
			ignored = append(ignored, value)
		}
	}
	slices.SortStableFunc(ignored, func(a, b findingtrack.Tracked) int { return b.Ignore.At.Compare(a.Ignore.At) })
	listed := []reviewapp.TrackedIgnore{}
	for _, value := range ignored[:min(len(ignored), reviewapp.MaxListedIgnores)] {
		listed = append(listed, reviewapp.TrackedIgnore{
			Key: value.Key, Severity: value.Severity, Title: reviewViewText(value.Title), Path: reviewViewText(value.Path), StartLine: value.StartLine, EndLine: value.EndLine,
			IgnoredAt: value.Ignore.At.UTC().Format(time.RFC3339), IgnoredSeverity: value.Ignore.Severity, Reason: value.Ignore.Reason,
		})
	}
	return listed, len(ignored) - len(listed)
}

// markIgnored marks the findings of the history that you ignore now, as
// ignores says: a finding at no higher severity than its ignore is ignored,
// any other is not.
func markIgnored(history []reviewapp.Record, ignores map[string]findingtrack.Ignore) {
	for index := range history {
		findings := history[index].Review.Findings
		for at := range findings {
			ignore, ok := ignores[findings[at].Key]
			findings[at].Ignored = ok && findings[at].Key != "" && ignore.Holds(findings[at].Severity)
			findings[at].IgnoreReason = ""
			if findings[at].Ignored {
				findings[at].IgnoreReason = ignore.Reason
			}
		}
	}
}
