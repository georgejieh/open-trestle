package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/georgejieh/da-yu/internal/evidence"
	"github.com/georgejieh/da-yu/internal/fileauthority"
	"github.com/georgejieh/da-yu/internal/learning"
)

// `yu learn` keeps the learnings of the repository: notes on how you want it
// reviewed, which later reviews give the finder for the changed files they
// match. They live in the review state folder beside the tracked findings,
// and each text is masked by the secret scanner before it is kept.

const learningsFileName = "learnings.json"

// learnTerminal reports whether stdin is a terminal a person answers at.
// Tests replace it.
var learnTerminal = func(stdin io.Reader) bool { file, ok := stdin.(*os.File); return ok && isTerminal(file) }

func writeLearnUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: yu learn add TEXT [--paths GLOB]...")
	fmt.Fprintln(w, "       yu learn list")
	fmt.Fprintln(w, "       yu learn edit ID [--text TEXT] [--paths GLOB]...")
	fmt.Fprintln(w, "       yu learn disable ID | enable ID | remove ID")
	fmt.Fprintln(w, "       yu learn export")
	fmt.Fprintln(w, "       yu learn import FILE [--yes]")
	fmt.Fprintln(w, "       keep notes on how you want this repository reviewed; later reviews give the finder the ones whose paths match a changed file; see docs/learnings.md")
}

// learnArgs is a parsed `yu learn` command line.
type learnArgs struct {
	command, id, text, file string
	textSet, yes            bool
	paths                   []string
}

// runLearn is `yu learn`.
func runLearn(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		writeLearnUsage(stdout)
		return 0
	}
	parsed, ok := parseLearnArgs(args, stderr)
	if !ok {
		writeLearnUsage(stderr)
		return 2
	}
	checkout, err := findRepositoryCheckout(ctx)
	if err != nil {
		return commandFail(stderr, 2, "learn", "this folder is not inside a Git checkout, or git is not installed.", "cd REPOSITORY && yu learn list")
	}
	folder, problem := findingsFolder(ctx, checkout)
	if problem != nil {
		return commandFail(stderr, problem.code, "learn", problem.text, problem.next...)
	}
	path := filepath.Join(folder, learningsFileName)
	switch parsed.command {
	case "list":
		return listLearnings(path, stdout, stderr)
	case "export":
		learnings, err := readLearnings(path)
		if err != nil {
			return learnUnreadable(stderr, path, err)
		}
		encoded, err := learning.Encode(learnings)
		if err != nil {
			return commandFail(stderr, 1, "learn", fmt.Sprintf("the learnings could not be written out (%v).", err))
		}
		stdout.Write(encoded)
		return 0
	case "import":
		return importLearnings(ctx, folder, parsed, stdin, stdout, stderr)
	}
	var masked string
	if parsed.textSet {
		if masked, err = maskLearningText(ctx, parsed.text, stderr); err != nil {
			return learnFailed(stderr, parsed.id, err)
		}
	}
	var added learning.Learning
	err = changeLearnings(ctx, folder, func(learnings []learning.Learning) ([]learning.Learning, error) {
		if parsed.command == "add" {
			value, err := learning.New(masked, parsed.paths, spendingNow())
			if err != nil {
				return nil, err
			}
			added = value
			return learning.Add(learnings, value)
		}
		index := learning.Find(learnings, parsed.id)
		if index < 0 {
			return nil, learning.ErrUnknown
		}
		switch parsed.command {
		case "remove":
			return append(learnings[:index], learnings[index+1:]...), nil
		case "enable", "disable":
			learnings[index].Enabled = parsed.command == "enable"
		case "edit":
			if parsed.textSet {
				text, err := learning.Text(masked)
				if err != nil {
					return nil, err
				}
				learnings[index].Text = text
			}
			if parsed.paths != nil {
				learnings[index].Paths = parsed.paths
			}
		}
		return learnings, nil
	})
	if err != nil {
		return learnFailed(stderr, parsed.id, err)
	}
	if parsed.textSet && masked != parsed.text {
		fmt.Fprintln(stdout, "The secret scanner found a secret in the text; it is kept masked with *.")
	}
	switch parsed.command {
	case "add":
		fmt.Fprintf(stdout, "Added %s. Later reviews give it to the finder for %s.\n", added.ID, learningScope(added.Paths))
	case "edit":
		fmt.Fprintf(stdout, "Changed %s.\n", parsed.id)
	case "enable":
		fmt.Fprintf(stdout, "Enabled %s. Later reviews apply it again.\n", parsed.id)
	case "disable":
		fmt.Fprintf(stdout, "Disabled %s. Later reviews leave it out until you enable it.\n", parsed.id)
	case "remove":
		fmt.Fprintf(stdout, "Removed %s.\n", parsed.id)
	}
	return 0
}

// parseLearnArgs reads a `yu learn` command line, with flags before or after
// the other arguments.
func parseLearnArgs(args []string, stderr io.Writer) (learnArgs, bool) {
	fail := func(text string) (learnArgs, bool) {
		fmt.Fprintln(stderr, "yu learn: "+text)
		return learnArgs{}, false
	}
	if len(args) == 0 {
		return fail("give a command: add, list, edit, disable, enable, remove, export or import.")
	}
	parsed := learnArgs{command: args[0]}
	flags := flag.NewFlagSet("yu learn", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	switch parsed.command {
	case "add", "edit":
		flags.Func("paths", "glob", func(value string) error {
			parsed.paths = append(parsed.paths, value)
			return nil
		})
	}
	if parsed.command == "edit" {
		flags.Func("text", "text", func(value string) error {
			if parsed.textSet {
				return errors.New("--text was given twice")
			}
			parsed.text, parsed.textSet = value, true
			return nil
		})
	}
	if parsed.command == "import" {
		flags.BoolVar(&parsed.yes, "yes", false, "")
	}
	var words []string
	rest := args[1:]
	for {
		if err := flags.Parse(rest); err != nil {
			return fail(err.Error())
		}
		if flags.NArg() == 0 {
			break
		}
		words = append(words, flags.Arg(0))
		rest = flags.Args()[1:]
	}
	switch parsed.command {
	case "list", "export":
		if len(words) != 0 {
			return fail("yu learn " + parsed.command + " takes no arguments.")
		}
	case "add":
		if len(words) != 1 {
			return fail("give the text of the learning as one argument, in quotes.")
		}
		parsed.text, parsed.textSet = words[0], true
	case "import":
		if len(words) != 1 {
			return fail("give one file, as yu learn export writes it.")
		}
		parsed.file = words[0]
	case "edit", "disable", "enable", "remove":
		if len(words) != 1 || !learning.ValidID(words[0]) {
			return fail("give one learning id, L- and 8 hex digits, as yu learn list shows them.")
		}
		parsed.id = words[0]
		if parsed.command == "edit" && !parsed.textSet && parsed.paths == nil {
			return fail("give the new text with --text, the new globs with --paths, or both.")
		}
	default:
		return fail(fmt.Sprintf("%q is not add, list, edit, disable, enable, remove, export or import.", parsed.command))
	}
	if parsed.textSet {
		if _, err := learning.Text(parsed.text); err != nil {
			return fail("the text: " + err.Error() + ".")
		}
	}
	if learning.Paths(parsed.paths) != nil {
		return fail("--paths: " + learning.ErrPaths.Error() + ".")
	}
	return parsed, true
}

// learnFailed prints the refusal of a change to the learnings.
func learnFailed(stderr io.Writer, id string, err error) int {
	switch {
	case errors.Is(err, learning.ErrUnknown):
		return commandFail(stderr, 2, "learn", fmt.Sprintf("no learning of this repository has the id %s.", id), "yu learn list")
	case errors.Is(err, learning.ErrFull):
		return commandFail(stderr, 2, "learn", fmt.Sprintf("%d learnings are kept already, the most a repository keeps. Remove one first.", learning.MaxLearnings), "yu learn list", "yu learn remove ID")
	case errors.Is(err, learning.ErrIDUsed):
		return commandFail(stderr, 2, "learn", "another learning has the id this one would get. Nothing was added; try again.", "yu learn list")
	case errors.Is(err, errScannerMissing):
		return commandFail(stderr, 1, "learn", "the secret scanner is not installed, so the text cannot be checked for secrets before it is kept.", "yu doctor")
	}
	return commandFail(stderr, 1, "learn", fmt.Sprintf("the learnings could not be changed (%v).", err), "yu learn list")
}

// learnUnreadable prints the refusal of a learnings file that cannot be read.
func learnUnreadable(stderr io.Writer, path string, err error) int {
	return commandFail(stderr, 1, "learn", fmt.Sprintf("%s cannot be read (%v). Reviews run without learnings until you fix or delete it.", initDisplayPath(path), err))
}

// maskLearningText is text as the secret scanner masks it.
func maskLearningText(ctx context.Context, text string, stderr io.Writer) (string, error) {
	masked, err := maskLearningTexts(ctx, []string{text}, stderr)
	if err != nil {
		return "", err
	}
	return masked[0], nil
}

// maskLearningTexts are texts as the secret scanner masks them.
func maskLearningTexts(ctx context.Context, texts []string, stderr io.Writer) ([]string, error) {
	masker := briefMasker(stderr)
	if masker == nil {
		return nil, errScannerMissing
	}
	values := make([][]byte, len(texts))
	for index, text := range texts {
		values[index] = []byte(text)
	}
	masked, err := masker.Mask(ctx, values)
	if err != nil || len(masked) != len(texts) {
		return nil, errors.New("the secret scan of the text did not complete")
	}
	out := make([]string, len(masked))
	for index, value := range masked {
		out[index] = string(value)
	}
	return out, nil
}

// readLearnings reads the learnings at path; a missing file has none.
func readLearnings(path string) ([]learning.Learning, error) {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return []learning.Learning{}, nil
	}
	content, err := readProtectedFile(path, learning.MaxBytes)
	if err != nil {
		return nil, errors.New("it is not a protected 0600 file of this account")
	}
	return learning.Decode(content)
}

// changeLearnings changes the learnings in folder under the review state
// lock and keeps them.
func changeLearnings(ctx context.Context, folder string, change func([]learning.Learning) ([]learning.Learning, error)) error {
	if err := fileauthority.MkdirAllPrivate(folder); err != nil {
		return errors.New("the review state folder cannot be created")
	}
	if info, err := os.Lstat(folder); err != nil || !info.IsDir() || !fileauthority.PrivateDirectory(folder, info) {
		return errors.New("the review state folder is not a private folder of this account")
	}
	lock, err := acquireReviewStateLock(ctx, folder)
	if err != nil {
		return err
	}
	defer lock.Close()
	path := filepath.Join(folder, learningsFileName)
	learnings, err := readLearnings(path)
	if err != nil {
		return fmt.Errorf("%s cannot be read: %w", learningsFileName, err)
	}
	if learnings, err = change(learnings); err != nil {
		return err
	}
	encoded, err := learning.Encode(learnings)
	if err != nil {
		return err
	}
	return fileauthority.ReplaceProtectedFile(context.WithoutCancel(ctx), path, encoded, learning.MaxBytes, nil)
}

// listLearnings prints the learnings, each with its state, its paths and its
// text.
func listLearnings(path string, stdout, stderr io.Writer) int {
	learnings, err := readLearnings(path)
	if err != nil {
		return learnUnreadable(stderr, path, err)
	}
	if len(learnings) == 0 {
		fmt.Fprintln(stdout, "No learnings yet; yu learn add keeps one.")
		return 0
	}
	for _, value := range learnings {
		state := "enabled"
		if !value.Enabled {
			state = "disabled"
		}
		fmt.Fprintf(stdout, "  %s  %-8s  %s  added %s\n", value.ID, state, reviewViewText(learningScope(value.Paths)), value.CreatedAt.Format(time.DateOnly))
		for _, line := range strings.Split(value.Text, "\n") {
			fmt.Fprintln(stdout, "      "+reviewViewText(line))
		}
	}
	return 0
}

// learningScope names the files a learning applies to.
func learningScope(paths []string) string {
	if len(paths) == 0 {
		return "every file"
	}
	return "files matching " + strings.Join(paths, ", ")
}

// importLearnings adds the learnings of a file yu learn export wrote, each
// masked by the secret scanner and, without --yes, after you agree to it. A
// learning whose ID is kept already is skipped.
func importLearnings(ctx context.Context, folder string, parsed learnArgs, stdin io.Reader, stdout, stderr io.Writer) int {
	file, err := os.Open(parsed.file)
	if err != nil {
		return commandFail(stderr, 2, "learn", fmt.Sprintf("%s cannot be opened (%s). Nothing was added.", parsed.file, withoutHomeFolder(err.Error())))
	}
	content, err := io.ReadAll(io.LimitReader(file, learning.MaxBytes+1))
	file.Close()
	var incoming []learning.Learning
	if err == nil {
		incoming, err = learning.Decode(content)
	}
	if err != nil {
		return commandFail(stderr, 2, "learn", fmt.Sprintf("%s is not a learnings file (%v). Nothing was added.", parsed.file, err), "yu learn export")
	}
	kept, err := readLearnings(filepath.Join(folder, learningsFileName))
	if err != nil {
		return learnUnreadable(stderr, filepath.Join(folder, learningsFileName), err)
	}
	var fresh []learning.Learning
	for _, value := range incoming {
		if learning.Find(kept, value.ID) >= 0 {
			fmt.Fprintf(stdout, "%s is kept already; skipped.\n", value.ID)
			continue
		}
		fresh = append(fresh, value)
	}
	if len(fresh) == 0 {
		fmt.Fprintln(stdout, "Nothing to add.")
		return 0
	}
	texts := make([]string, len(fresh))
	for index, value := range fresh {
		texts[index] = value.Text
	}
	masked, err := maskLearningTexts(ctx, texts, stderr)
	if err != nil {
		return learnFailed(stderr, "", err)
	}
	if !parsed.yes && !learnTerminal(stdin) {
		return commandFail(stderr, 2, "learn", "importing needs your confirmation of each learning: run yu learn import in a terminal, or pass --yes. Nothing was added.")
	}
	w := latestReviewPrinter(ctx, stdout, "")
	var accepted []learning.Learning
	for index, value := range fresh {
		value.From = nil
		if value.Text, err = learning.Text(masked[index]); err != nil {
			return learnFailed(stderr, value.ID, err)
		}
		w.say("%s  %s", value.ID, learningScope(value.Paths))
		for _, line := range strings.Split(value.Text, "\n") {
			w.sayVerbatim("    " + reviewViewText(line))
		}
		if parsed.yes || updateConfirm(ctx, w, stdin, "Add this learning?") {
			accepted = append(accepted, value)
		}
	}
	added := 0
	err = changeLearnings(ctx, folder, func(learnings []learning.Learning) ([]learning.Learning, error) {
		for _, value := range accepted {
			next, err := learning.Add(learnings, value)
			if errors.Is(err, learning.ErrIDUsed) {
				continue
			}
			if err != nil {
				return nil, err
			}
			learnings = next
			added++
		}
		return learnings, nil
	})
	if err != nil {
		return learnFailed(stderr, "", err)
	}
	fmt.Fprintf(stdout, "Added %d of %d learnings.\n", added, len(incoming))
	return 0
}

// reviewLearningsKey carries the enabled learnings of the repository from
// yu review to the review it runs.
type reviewLearningsKey struct{}

func withReviewLearnings(ctx context.Context, learnings []learning.Learning) context.Context {
	return context.WithValue(ctx, reviewLearningsKey{}, learnings)
}

// reviewLearningsOf are the learnings yu review read, or nil.
func reviewLearningsOf(ctx context.Context) []learning.Learning {
	if ctx == nil {
		return nil
	}
	learnings, _ := ctx.Value(reviewLearningsKey{}).([]learning.Learning)
	return learnings
}

// enabledLearnings are the enabled learnings of the repository's review
// state, or nil and why when they cannot be read. A review runs without them
// then.
func enabledLearnings(repository evidence.RepositoryIdentity, checkout string) ([]learning.Learning, string) {
	folder, _, err := reviewStateDirectory(repository, checkout)
	if err != nil {
		return nil, ""
	}
	path := filepath.Join(folder, learningsFileName)
	learnings, err := readLearnings(path)
	if err != nil {
		return nil, fmt.Sprintf("%s cannot be read (%v), so this review runs without learnings.", initDisplayPath(path), err)
	}
	var enabled []learning.Learning
	for _, value := range learnings {
		if value.Enabled {
			enabled = append(enabled, value)
		}
	}
	return enabled, ""
}
