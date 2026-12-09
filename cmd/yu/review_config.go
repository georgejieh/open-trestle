package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/georgejieh/da-yu/diagnostics"
	"github.com/georgejieh/da-yu/internal/pathglob"
	"github.com/georgejieh/da-yu/internal/repoconfig"
	"github.com/georgejieh/da-yu/internal/review"
	"github.com/georgejieh/da-yu/localreview"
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

// withReviewConfig carries what a review takes from the config file to the
// review command it runs.
func withReviewConfig(ctx context.Context, config reviewConfigUse) context.Context {
	return context.WithValue(ctx, reviewConfigKey{}, config)
}

// reviewConfigOf is what the result of a review records about the config
// file, or nil.
func reviewConfigOf(ctx context.Context) *localreview.ReviewConfig {
	if ctx == nil {
		return nil
	}
	config, _ := ctx.Value(reviewConfigKey{}).(reviewConfigUse)
	return config.record
}

// reviewPathFiltersOf is the paths.exclude globs of the config file a review
// read, or nil.
func reviewPathFiltersOf(ctx context.Context) []string {
	if ctx == nil {
		return nil
	}
	config, _ := ctx.Value(reviewConfigKey{}).(reviewConfigUse)
	return config.exclude
}

// reviewPathInstructionsOf is the instructions of the config file a review
// read, or nil.
func reviewPathInstructionsOf(ctx context.Context) []review.PathInstruction {
	if ctx == nil {
		return nil
	}
	config, _ := ctx.Value(reviewConfigKey{}).(reviewConfigUse)
	return config.instructions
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
const configChecksRefusal = "lists checks, and this version of Da Yu does not run custom checks yet, so a blocking check would be skipped"

// configNotYetAppliedNote names the keys a config sets that this version
// reads and checks but does not apply yet, in one line, or is empty.
// intent.linked_issues counts as set when it is not the default.
func configNotYetAppliedNote(config repoconfig.Config) string {
	if config.Intent.LinkedIssues == repoconfig.Default().Intent.LinkedIssues {
		return ""
	}
	return fmt.Sprintf("%s sets intent.linked_issues, which this version of Da Yu checks but does not apply yet.", localreview.ReviewConfigPath)
}

// excludedChanges splits the changed files that any of globs matches: left
// are the files a review leaves out, and kept the protected files it still
// reads.
func excludedChanges(globs, changed []string) (left, kept []string) {
	for _, name := range changed {
		if _, ok := repoconfig.ExcludedBy(globs, name); ok {
			left = append(left, name)
		} else if slices.ContainsFunc(globs, func(glob string) bool { return pathglob.Match(glob, name) }) {
			kept = append(kept, name)
		}
	}
	return left, kept
}

// fileNames names files for a terminal, at most maxConfigCheckMatches of
// them.
func fileNames(names []string) string {
	shown := make([]string, 0, maxConfigCheckMatches)
	for _, name := range names[:min(len(names), maxConfigCheckMatches)] {
		shown = append(shown, terminalText(name, 200))
	}
	text := strings.Join(shown, ", ")
	if len(names) > maxConfigCheckMatches {
		text += ", ..."
	}
	return text
}

// changedFiles lists the files base..head changes, or says why there is no
// list.
func changedFiles(ctx context.Context, checkout, base, head string) ([]string, string) {
	names, truncated, err := initGitLimit(ctx, checkout, 1<<20, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--name-only", "-z", base, head, "--")
	if err != nil {
		return nil, "Git could not list them"
	}
	changed := strings.Split(names, "\x00")
	if truncated {
		changed = changed[:len(changed)-1]
	}
	return slices.DeleteFunc(changed, func(name string) bool { return name == "" }), ""
}

// changeEditsConfig reports whether base..head changes the config file.
func changeEditsConfig(ctx context.Context, checkout, base, head string) bool {
	names, truncated, err := initGit(ctx, checkout, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--name-only", base, head, "--", localreview.ReviewConfigPath)
	return err == nil && (names != "" || truncated)
}

// keptStrictness is the default level a kept review records for the
// terminal app and yu brief: empty for standard.
func keptStrictness(level diagnostics.Strictness) string {
	if level == diagnostics.StrictnessStandard {
		return ""
	}
	return level.String()
}

// reviewConfigUse is what a review takes from the config file: the default
// strictness of its output, the globs of the changed files it leaves out,
// the path instructions it gives the models, what its result records about
// the file, and the digest of what it read (see reviewConfigDigest).
type reviewConfigUse struct {
	strictness   diagnostics.Strictness
	exclude      []string
	instructions []review.PathInstruction
	record       *localreview.ReviewConfig
	digest       string
}

// reviewConfigDigest names the config a review used: the file's content, that
// the policy tree has none, or that the review ignored it.
func reviewConfigDigest(data []byte, found, ignored bool) string {
	encoded, _ := json.Marshal([]any{"da-yu/review-config-digest/v1", ignored, found, data})
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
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
		use.record, use.digest = &localreview.ReviewConfig{Ignored: true, ChangeEdits: edits}, reviewConfigDigest(nil, false, true)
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
		w.say("  %s %s (version at %s). Nothing was sent. Fix the file, or run yu review --ignore-config.", w.bad, configRefusal(localreview.ReviewConfigPath, err), where)
		return use, 2
	case err != nil:
		w.say("  %s %s could not be read: %v. Nothing was sent.", w.bad, localreview.ReviewConfigPath, err)
		return use, 1
	case len(config.Checks) > 0:
		w.say("  %s %s (version at %s) %s. Nothing was sent. Remove the checks, or run yu review --ignore-config.", w.bad, localreview.ReviewConfigPath, where, configChecksRefusal)
		return use, 2
	}
	if note := configNotYetAppliedNote(config); note != "" {
		w.say("  %s %s", w.wait, note)
	}
	use.digest = reviewConfigDigest(data, found, false)
	use.strictness, _ = diagnostics.ParseStrictness(string(config.Review.Strictness))
	for _, instruction := range config.Instructions {
		use.instructions = append(use.instructions, review.PathInstruction{Paths: instruction.Paths, Text: instruction.Text})
	}
	if len(config.Paths.Exclude) > 0 {
		use.exclude = config.Paths.Exclude
		changed, _ := changedFiles(ctx, w.checkout, base, head)
		left, kept := excludedChanges(use.exclude, changed)
		if len(left) > 0 {
			w.say("  paths.exclude in %s leaves out %d changed file%s: %s.", localreview.ReviewConfigPath, len(left), initPlural(len(left)), fileNames(left))
		}
		if len(kept) > 0 {
			w.say("  %s paths.exclude in %s matches %s, which %s always reviewed: protected files are never left out.", w.wait, localreview.ReviewConfigPath, fileNames(kept), map[bool]string{true: "is", false: "are"}[len(kept) == 1])
		}
	}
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

// discussionReviewConfig is what a discussion turn takes from the config file
// of the policy tree of base..head, so that it rebuilds the context of the
// review it discusses: the paths.exclude globs and the instructions. A saved
// review does not record whether it ran with --ignore-config, so the file is
// read as a review reads it. A file that is not valid, or that lists checks,
// stops a review that reads it, so the review ran with the defaults and the
// turn does too. A review that ignored a valid file has a context the turn
// cannot rebuild when the file leaves out a cited file; the turn is then
// refused, never sent with a file the config leaves out.
func discussionReviewConfig(ctx context.Context, checkout, base, head string) (reviewConfigUse, error) {
	commit, _ := reviewPolicyTree(ctx, checkout, base, head)
	data, found, err := readCommitConfig(ctx, checkout, commit)
	config := repoconfig.Default()
	if err == nil && found {
		config, err = repoconfig.Parse(data)
	}
	var refusal *repoconfig.Error
	switch {
	case errors.As(err, &refusal):
		return reviewConfigUse{}, nil
	case err != nil:
		return reviewConfigUse{}, err
	case len(config.Checks) > 0:
		return reviewConfigUse{}, nil
	}
	var use reviewConfigUse
	if len(config.Paths.Exclude) > 0 {
		use.exclude = config.Paths.Exclude
	}
	for _, instruction := range config.Instructions {
		use.instructions = append(use.instructions, review.PathInstruction{Paths: instruction.Paths, Text: instruction.Text})
	}
	return use, nil
}
