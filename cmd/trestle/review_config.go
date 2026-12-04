package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/georgejieh/open-trestle/diagnostics"
	"github.com/georgejieh/open-trestle/internal/repoconfig"
	"github.com/georgejieh/open-trestle/localreview"
)

// reviewPolicyTree is the commit a review of base..head reads the files that
// steer it from: the review config, instruction files, intent documents,
// enforced checks and style configuration. It is the merge base of head with
// the default branch when there is one, else base, so that a commit on the
// reviewed branch never steers the review of later commits. A head that is
// already on the default branch is its own merge base; the reviewed commits
// must not steer their own review either, so the commit is then the merge
// base of that and base. label names the merge base in a phrase, or is empty
// for another commit.
func reviewPolicyTree(ctx context.Context, checkout, base, head string) (commit, label string) {
	mergeBase, label := initDefaultMergeBase(ctx, checkout, head)
	if label == "" {
		return base, ""
	}
	commit, _, err := initGit(ctx, checkout, "merge-base", mergeBase, base)
	switch {
	case err != nil || !checkoutSelection.MatchString(commit) || commit == "HEAD":
		return base, ""
	case commit == mergeBase:
		return mergeBase, label
	}
	return commit, ""
}

type reviewConfigKey struct{}

// withReviewConfig carries what the result of a review records about the
// config file to the review command it runs.
func withReviewConfig(ctx context.Context, config *localreview.ReviewConfig) context.Context {
	return context.WithValue(ctx, reviewConfigKey{}, config)
}

func reviewConfigOf(ctx context.Context) *localreview.ReviewConfig {
	if ctx == nil {
		return nil
	}
	config, _ := ctx.Value(reviewConfigKey{}).(*localreview.ReviewConfig)
	return config
}

// configOverBound is the refusal of a config file over repoconfig.MaxBytes.
func configOverBound() error {
	return &repoconfig.Error{Reason: fmt.Sprintf("the file is over %d bytes", repoconfig.MaxBytes)}
}

// readCommitConfig reads the config file of a commit through Git, at most
// repoconfig.MaxBytes. found is false when the commit has none.
func readCommitConfig(ctx context.Context, checkout, commit string) (data []byte, found bool, err error) {
	entry, _, err := initGit(ctx, checkout, "ls-tree", "-z", commit, "--", localreview.ReviewConfigPath)
	if err != nil {
		return nil, false, fmt.Errorf("Git could not read commit %s", initShort(commit))
	}
	if entry == "" {
		return nil, false, nil
	}
	// An entry is "MODE TYPE OBJECT\tPATH".
	fields := strings.Fields(strings.SplitN(entry, "\t", 2)[0])
	if len(fields) != 3 || fields[1] != "blob" || fields[0] != "100644" && fields[0] != "100755" {
		return nil, true, &repoconfig.Error{Reason: "it is not a regular file"}
	}
	content, truncated, err := initGitLimit(ctx, checkout, repoconfig.MaxBytes, "cat-file", "blob", fields[2])
	if err != nil {
		return nil, true, fmt.Errorf("Git could not read it at %s", initShort(commit))
	}
	if truncated {
		return nil, true, configOverBound()
	}
	return []byte(content), true, nil
}

// readConfigFile reads a config file from disk, at most repoconfig.MaxBytes.
// found is false when there is no file at path.
func readConfigFile(path string) (data []byte, found bool, err error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, true, &repoconfig.Error{Reason: "it is not a regular file"}
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, true, err
	}
	defer file.Close()
	data, err = io.ReadAll(io.LimitReader(file, repoconfig.MaxBytes+1))
	if err != nil {
		return nil, true, err
	}
	if len(data) > repoconfig.MaxBytes {
		return nil, true, configOverBound()
	}
	return data, true, nil
}

// configRefusal says why a config file was refused: "NAME line N: REASON",
// or "NAME: REASON" when the reason concerns the whole file.
func configRefusal(name string, err error) string {
	var refusal *repoconfig.Error
	if errors.As(err, &refusal) && refusal.Line > 0 {
		return fmt.Sprintf("%s line %d: %s", name, refusal.Line, refusal.Reason)
	}
	return name + ": " + err.Error()
}

// configChecksRefusal is why a config that lists checks stops a review.
const configChecksRefusal = "lists checks, and this version of Open Trestle does not run custom checks yet, so a blocking check would be skipped"

// configNotYetAppliedNote names the keys a config sets that this version
// reads and checks but does not apply yet, in one line, or is empty.
// intent.linked_issues counts as set when it is not the default.
func configNotYetAppliedNote(config repoconfig.Config) string {
	var keys []string
	if len(config.Paths.Exclude) > 0 {
		keys = append(keys, "paths.exclude")
	}
	if len(config.Instructions) > 0 {
		keys = append(keys, "instructions")
	}
	if config.Intent.LinkedIssues != repoconfig.Default().Intent.LinkedIssues {
		keys = append(keys, "intent.linked_issues")
	}
	if len(keys) == 0 {
		return ""
	}
	return fmt.Sprintf("%s sets %s, which this version of Open Trestle checks but does not apply yet.", localreview.ReviewConfigPath, strings.Join(keys, ", "))
}

// changeEditsConfig reports whether base..head changes the config file.
func changeEditsConfig(ctx context.Context, checkout, base, head string) bool {
	names, truncated, err := initGit(ctx, checkout, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--name-only", base, head, "--", localreview.ReviewConfigPath)
	return err == nil && (names != "" || truncated)
}

// keptStrictness is the default level a kept review records for the
// terminal app and trestle brief: empty for standard.
func keptStrictness(level diagnostics.Strictness) string {
	if level == diagnostics.StrictnessStandard {
		return ""
	}
	return level.String()
}

// reviewConfigUse is what a review takes from the config file: the default
// strictness of its output, and what its result records about the file.
type reviewConfigUse struct {
	strictness diagnostics.Strictness
	record     *localreview.ReviewConfig
}

// loadReviewConfig reads the config file of the policy tree of base..head,
// or skips it for --ignore-config, and says what it found. A file that is not
// valid, or that lists checks, stops the review with exit 2; a file Git
// cannot read stops it with exit 1.
func loadReviewConfig(ctx context.Context, w *initWizard, base, head string, ignore bool) (reviewConfigUse, int) {
	use := reviewConfigUse{strictness: diagnostics.StrictnessStandard}
	edits := changeEditsConfig(ctx, w.checkout, base, head)
	if ignore {
		w.say("  %s --ignore-config: the review uses the defaults and does not read %s.", w.wait, localreview.ReviewConfigPath)
		use.record = &localreview.ReviewConfig{Ignored: true, ChangeEdits: edits}
		return use, 0
	}
	commit, label := reviewPolicyTree(ctx, w.checkout, base, head)
	where := initShort(commit)
	if label != "" {
		where += ", the " + label
	}
	data, found, err := readCommitConfig(ctx, w.checkout, commit)
	config := repoconfig.Default()
	if err == nil && found {
		config, err = repoconfig.Parse(data)
	}
	var refusal *repoconfig.Error
	switch {
	case errors.As(err, &refusal):
		w.say("  %s %s (version at %s). Nothing was sent. Fix the file, or run trestle review --ignore-config.", w.bad, configRefusal(localreview.ReviewConfigPath, err), where)
		return use, 2
	case err != nil:
		w.say("  %s %s could not be read: %v. Nothing was sent.", w.bad, localreview.ReviewConfigPath, err)
		return use, 1
	case len(config.Checks) > 0:
		w.say("  %s %s (version at %s) %s. Nothing was sent. Remove the checks, or run trestle review --ignore-config.", w.bad, localreview.ReviewConfigPath, where, configChecksRefusal)
		return use, 2
	}
	if note := configNotYetAppliedNote(config); note != "" {
		w.say("  %s %s", w.wait, note)
	}
	use.strictness, _ = diagnostics.ParseStrictness(string(config.Review.Strictness))
	switch {
	case edits && found:
		w.say("  The change edits %s; it is reviewed as code, and this review uses the version at %s.", localreview.ReviewConfigPath, where)
	case edits:
		w.say("  The change edits %s; it is reviewed as code, and this review uses the defaults: there is none at %s.", localreview.ReviewConfigPath, where)
	}
	if edits {
		use.record = &localreview.ReviewConfig{ChangeEdits: true, Commit: commit, Absent: !found}
	}
	return use, 0
}
