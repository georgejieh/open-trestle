package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/internal/pathglob"
	"github.com/georgejieh/open-trestle/internal/repoconfig"
	"github.com/georgejieh/open-trestle/localreview"
)

// `trestle config check` checks a review config, .trestle/config.yaml, and
// prints each setting as a review reads it, with the files of the current
// branch each glob matches. It reads the working copy by default, a file
// with --file, or a commit with --ref. The file's text is repository data:
// only the schema reads it, and what is printed is made safe for a terminal.

func writeConfigCheckUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: trestle config check [--file PATH | --ref REF]   (check .trestle/config.yaml and print what it sets; see docs/config.md)")
}

// maxConfigCheckMatches is how many matching files one line names.
const maxConfigCheckMatches = 5

func runConfigCheck(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	var file, ref string
	flags := flag.NewFlagSet("trestle config check", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&file, "file", "", "file")
	flags.StringVar(&ref, "ref", "", "ref")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeConfigCheckUsage(stdout)
			return 0
		}
		fmt.Fprintln(stderr, "trestle config check: "+err.Error())
		writeConfigCheckUsage(stderr)
		return 2
	}
	if flags.NArg() != 0 || file != "" && ref != "" {
		writeConfigCheckUsage(stderr)
		return 2
	}
	checkout, checkoutErr := findRepositoryCheckout(ctx)
	if file == "" && checkoutErr != nil {
		return commandFail(stderr, 2, "config check", "this folder is not inside a Git checkout, or git is not installed.", "cd REPOSITORY && trestle config check", "trestle config check --file PATH")
	}
	name := localreview.ReviewConfigPath
	var data []byte
	var found bool
	var err error
	switch {
	case file != "":
		name = terminalText(file, 200)
		if data, found, err = readConfigFile(file); err == nil && !found {
			return commandFail(stderr, 2, "config check", "there is no file at "+name+".")
		}
	case ref != "":
		commit := ""
		if selection, err := initNormalizeSelection(ctx, checkout, ref); err == nil {
			commit = gitRevParse(ctx, checkout, selection)
		}
		if len(commit) != 40 && len(commit) != 64 || strings.Trim(commit, "0123456789abcdef") != "" {
			return commandFail(stderr, 2, "config check", "--ref: Git does not know that branch, tag or commit here.")
		}
		name += " at " + initShort(commit)
		data, found, err = readCommitConfig(ctx, checkout, commit)
	default:
		data, found, err = readConfigFile(filepath.Join(checkout, filepath.FromSlash(localreview.ReviewConfigPath)))
	}
	config := repoconfig.Default()
	if err == nil && found {
		config, err = repoconfig.Parse(data)
	}
	var refusal *repoconfig.Error
	switch {
	case errors.As(err, &refusal):
		fmt.Fprintln(stderr, "trestle config check: "+configRefusal(name, err)+".")
		return 2
	case err != nil:
		return commandFail(stderr, 1, "config check", fmt.Sprintf("%s could not be read: %v.", name, err))
	}
	code := 0
	if !found {
		fmt.Fprintf(stdout, "There is no %s, so reviews use the defaults.\n", name)
	} else {
		var changed []string
		changedNote := "outside a Git checkout"
		if checkoutErr == nil {
			changed, changedNote = branchChangedFiles(ctx, checkout)
		}
		writeConfigSections(stdout, name, config, changed, changedNote)
		if len(config.Checks) > 0 {
			fmt.Fprintf(stdout, "Reviews refuse this file: it %s.\n", configChecksRefusal)
			code = 2
		}
	}
	if file == "" && ref == "" {
		fmt.Fprintln(stdout, policyVersionLine(ctx, checkout, data, found))
	}
	return code
}

// writeConfigSections prints each setting of a valid config: the strictness,
// then each exclude glob, instruction and check with the changed files of
// the branch it matches, then the linked issues setting and the keys not
// applied yet. changedNote says why changed is empty, when it is.
func writeConfigSections(w io.Writer, name string, config repoconfig.Config, changed []string, changedNote string) {
	fmt.Fprintf(w, "%s is valid.\n", name)
	fmt.Fprintf(w, "review.strictness: %s\n", config.Review.Strictness)
	if changedNote != "" {
		fmt.Fprintf(w, "Changed files of this branch: not listed (%s).\n", changedNote)
	} else {
		fmt.Fprintf(w, "Changed files of this branch: %d.\n", len(changed))
	}
	// Instructions apply to the changed files the review reads: the ones
	// paths.exclude does not leave out.
	left, _ := excludedChanges(config.Paths.Exclude, changed)
	reviewed := slices.DeleteFunc(slices.Clone(changed), func(name string) bool { return slices.Contains(left, name) })
	matchesIn := func(globs, files []string) string {
		if changedNote != "" {
			return ""
		}
		return "; " + configMatches(globs, files)
	}
	matches := func(globs []string) string { return matchesIn(globs, changed) }
	globs := func(values []string) string {
		quoted := make([]string, len(values))
		for index, value := range values {
			quoted[index] = terminalText(value, 200)
		}
		return strings.Join(quoted, ", ")
	}
	if len(config.Paths.Exclude) == 0 {
		fmt.Fprintln(w, "paths.exclude: none")
	} else {
		fmt.Fprintln(w, "paths.exclude:")
		for _, glob := range config.Paths.Exclude {
			line := "  " + globs([]string{glob}) + matches([]string{glob})
			if _, kept := excludedChanges([]string{glob}, changed); len(kept) > 0 {
				line += "; still reviews " + fileNames(kept) + ": protected files are never left out"
			}
			fmt.Fprintln(w, line)
		}
	}
	if len(config.Instructions) == 0 {
		fmt.Fprintln(w, "instructions: none")
	} else {
		fmt.Fprintln(w, "instructions:")
		for _, instruction := range config.Instructions {
			fmt.Fprintf(w, "  line %d, %d bytes of text, for %s%s\n", instruction.Line, len(instruction.Text), globs(instruction.Paths), matchesIn(instruction.Paths, reviewed))
		}
	}
	if len(config.Checks) == 0 {
		fmt.Fprintln(w, "checks: none")
	} else {
		fmt.Fprintln(w, "checks:")
		for _, check := range config.Checks {
			fmt.Fprintf(w, "  line %d, %s (%s), for %s%s\n", check.Line, check.Name, check.Mode, globs(check.Paths), matches(check.Paths))
		}
	}
	fmt.Fprintf(w, "intent.linked_issues: %s\n", config.Intent.LinkedIssues)
	if note := configNotYetAppliedNote(config); note != "" {
		fmt.Fprintln(w, note)
	}
}

// configMatches says which of changed any of globs matches.
func configMatches(globs, changed []string) string {
	var matched []string
	for _, path := range changed {
		if slices.ContainsFunc(globs, func(glob string) bool { return pathglob.Match(glob, path) }) {
			matched = append(matched, terminalText(path, 200))
		}
	}
	switch len(matched) {
	case 0:
		return "matches no changed file"
	case 1:
		return "matches 1 changed file: " + matched[0]
	}
	text := fmt.Sprintf("matches %d changed files: %s", len(matched), strings.Join(matched[:min(len(matched), maxConfigCheckMatches)], ", "))
	if len(matched) > maxConfigCheckMatches {
		text += ", ..."
	}
	return text
}

// branchChangedFiles lists the files HEAD changes since its merge base with
// the default branch, or says why there is no list.
func branchChangedFiles(ctx context.Context, checkout string) ([]string, string) {
	base, label := initDefaultMergeBase(ctx, checkout, "HEAD")
	if label == "" {
		return nil, "no merge base with a main or master branch"
	}
	return changedFiles(ctx, checkout, base, "HEAD")
}

// policyVersionLine says which version of the config reviews of the current
// branch read, the one at its merge base with the default branch, and
// whether the working copy, data, differs from it.
func policyVersionLine(ctx context.Context, checkout string, data []byte, found bool) string {
	commit, label := initDefaultMergeBase(ctx, checkout, "HEAD")
	if label == "" {
		return "No merge base with a main or master branch was found, so each review reads the version in the commit it compares against."
	}
	policy, policyFound, err := readCommitConfig(ctx, checkout, commit)
	where := initShort(commit) + " (" + label + ")"
	if err == nil && policyFound == found && bytes.Equal(bytes.TrimRight(policy, "\n"), bytes.TrimRight(data, "\n")) {
		return "Reviews of this branch read the version at " + where + ", the same as your working copy."
	}
	return "Reviews of this branch read the version at " + where + "; your working copy differs, so edits apply once merged."
}
