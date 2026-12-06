package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/diagnostics"
	"github.com/georgejieh/open-trestle/internal/brief"
	"github.com/georgejieh/open-trestle/internal/checksandbox"
	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/internal/findingtrack"
	"github.com/georgejieh/open-trestle/internal/repochecks"
	"github.com/georgejieh/open-trestle/internal/reviewapp"
	"github.com/georgejieh/open-trestle/internal/secretscan"
)

// `trestle brief` prints a saved review as a Markdown brief to hand to a
// coding agent, and `trestle review --format brief` prints the review it ran
// as one. A brief is printed, never sent. Its excerpts are read from the
// reviewed head commit and masked by the secret scanner, and its checks are
// detected from that commit, never run.

func writeBriefUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: trestle brief [RECORD_ID] [--finding KEY] [--strictness serious|standard|all | --all] [--no-mask] [--directory PATH]")
	fmt.Fprintln(w, "       print a saved review (default: the newest) as a Markdown brief for a coding agent; it sends nothing; see docs/brief.md")
	fmt.Fprintln(w, "       --finding KEY: only the finding with that key; --no-mask: print source excerpts without the secret scan")
	fmt.Fprintln(w, "       --strictness: which findings to list; the default is the level the repository's config set for the review, else standard")
}

// runBrief is `trestle brief`.
func runBrief(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	var key, directory, strictness string
	var all, noMask bool
	flags := flag.NewFlagSet("trestle brief", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&key, "finding", "", "finding")
	flags.StringVar(&directory, "directory", "", "directory")
	flags.StringVar(&strictness, "strictness", "", "strictness")
	flags.BoolVar(&all, "all", false, "all")
	flags.BoolVar(&noMask, "no-mask", false, "no-mask")
	var records []string
	for {
		if err := flags.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				writeBriefUsage(stdout)
				return 0
			}
			fmt.Fprintln(stderr, "trestle brief: "+err.Error())
			writeBriefUsage(stderr)
			return 2
		}
		if flags.NArg() == 0 {
			break
		}
		records = append(records, flags.Arg(0))
		args = flags.Args()[1:]
	}
	if len(records) > 1 {
		fmt.Fprintln(stderr, "trestle brief: give at most one record ID.")
		writeBriefUsage(stderr)
		return 2
	}
	strictnessSet := false
	flags.Visit(func(f *flag.Flag) { strictnessSet = strictnessSet || f.Name == "strictness" })
	level, ok := diagnostics.ParseStrictness(strictness)
	switch {
	case strictnessSet && !ok:
		fmt.Fprintln(stderr, "trestle brief: --strictness must be serious, standard or all.")
		return 2
	case strictnessSet && all && level != diagnostics.StrictnessAll:
		fmt.Fprintln(stderr, "trestle brief: --all is the same as --strictness all, so it cannot be combined with --strictness "+level.String()+".")
		return 2
	}
	checkout, err := findRepositoryCheckout(ctx)
	if err != nil {
		return commandFail(stderr, 2, "brief", "this folder is not inside a Git checkout, or git is not installed.", "cd REPOSITORY && trestle brief")
	}
	dir := discoverSetupDirectory(ctx, checkout)
	if directory != "" {
		if dir, err = initValidateDirectory(directory); err != nil {
			fmt.Fprintln(stderr, "trestle brief: --directory: "+err.Error())
			return 2
		}
	}
	repo, problem := reviewSetup(ctx, checkout, dir)
	if problem != nil {
		return commandFail(stderr, problem.code, "brief", problem.text, problem.next...)
	}
	var record reviewapp.Record
	if len(records) == 1 {
		found, ok := findReviewRecord(dir, records[0])
		if !ok {
			return commandFail(stderr, 2, "brief", fmt.Sprintf("no saved review %q is in this repository's review history; leave out the record ID for the newest one.", records[0]))
		}
		record = found
	} else {
		history := readReviewHistory(dir)
		if len(history) == 0 {
			return commandFail(stderr, 3, "brief", "this repository has no saved review yet.", "trestle review")
		}
		record = history[0]
	}
	review, level, ignored, ok := briefReview(record, key, level, strictnessSet, all, storedIgnores(ctx, checkout))
	if !ok {
		return commandFail(stderr, 2, "brief", fmt.Sprintf("review %s has no finding with the key %q.", record.ID, key))
	}
	// The head of a review of uncommitted changes is built again; while the
	// files are as they were, the excerpts are read from it.
	change, _ := reopenUncommittedReview(ctx, checkout, dir, record.Review)
	defer change.remove()
	if err := writeBrief(change.context(ctx), checkout, repo, review, level, ignored, noMask, stdout, stderr); err != nil {
		return commandFail(stderr, 1, "brief", "the brief could not be written.")
	}
	return 0
}

// briefReview is the part of a saved review that a brief covers, the level
// it lists at, and how many findings you ignored it leaves out. ignores, the
// ignores in the review state now, mark the record's findings as the home
// history marks them. A key selects the one finding with that key or
// identity, ignored or not, listed at every level and without the review's
// check regressions, and ok is false when there is none. Without a key the
// brief covers the findings no discussion withdrew and you did not ignore, at
// level when levelSet and otherwise at the level the repository's config set
// for the review; all lists every such finding.
func briefReview(record reviewapp.Record, key string, level diagnostics.Strictness, levelSet, all bool, ignores map[string]findingtrack.Ignore) (review reviewapp.Review, listed diagnostics.Strictness, ignored int, ok bool) {
	record.Review.Findings = slices.Clone(record.Review.Findings)
	markIgnored([]reviewapp.Record{record}, ignores)
	review = record.Review
	if key != "" {
		index := slices.IndexFunc(review.Findings, func(finding reviewapp.Finding) bool { return finding.Key == key || finding.Identity == key })
		if index < 0 {
			return review, level, 0, false
		}
		review.Findings, review.Regressions, all = review.Findings[index:index+1], nil, true
	} else {
		review.Findings, ignored = withoutIgnored(standingFindings(record))
	}
	if !levelSet {
		level, _ = diagnostics.ParseStrictness(record.Review.Strictness)
	}
	if all {
		level = diagnostics.StrictnessAll
	}
	return review, level, ignored, true
}

// withoutIgnored are the findings you did not ignore, and how many you did.
func withoutIgnored(findings []reviewapp.Finding) ([]reviewapp.Finding, int) {
	kept := []reviewapp.Finding{}
	for _, finding := range findings {
		if !finding.Ignored {
			kept = append(kept, finding)
		}
	}
	return kept, len(findings) - len(kept)
}

// serviceBrief is the brief of the saved review recordID for the terminal app
// and the web UI: of the finding with that key or identity, or of the whole
// review when finding is empty. It is built as `trestle brief` builds it.
func serviceBrief(ctx context.Context, checkout, recordID, finding string) (string, error) {
	if checkout == "" {
		return "", errors.New("this folder is not inside a Git checkout")
	}
	dir := discoverSetupDirectory(ctx, checkout)
	repo, problem := reviewSetup(ctx, checkout, dir)
	if problem != nil {
		return "", errors.New(problem.text)
	}
	record, ok := findReviewRecord(dir, recordID)
	if !ok {
		return "", fmt.Errorf("no saved review %q is in this repository's review history", recordID)
	}
	review, level, ignored, ok := briefReview(record, finding, diagnostics.StrictnessStandard, false, false, storedIgnores(ctx, checkout))
	if !ok {
		return "", fmt.Errorf("review %s has no finding %q", record.ID, finding)
	}
	var out bytes.Buffer
	if err := writeBrief(ctx, checkout, repo, review, level, ignored, false, &out, io.Discard); err != nil {
		return "", errors.New("the brief could not be written")
	}
	return out.String(), nil
}

// standingFindings are the findings of a saved review that no discussion
// withdrew.
func standingFindings(record reviewapp.Record) []reviewapp.Finding {
	withdrawn := map[string]bool{}
	for _, discussion := range record.Discussions {
		withdrawn[discussion.Finding] = discussion.Withdrawn
	}
	findings := []reviewapp.Finding{}
	for _, finding := range record.Review.Findings {
		if !withdrawn[finding.Identity] {
			findings = append(findings, finding)
		}
	}
	return findings
}

// writeBrief prints review as a brief, with excerpts read from the checkout's
// objects and the checks of its head commit; ignored counts the findings you
// ignored that review leaves out.
func writeBrief(ctx context.Context, checkout string, repo repositorySetup, review reviewapp.Review, level diagnostics.Strictness, ignored int, unmasked bool, stdout, stderr io.Writer) error {
	checks := &briefChecks{checkout: checkout, head: review.Head, covering: map[string][]brief.Check{}}
	defer checks.close()
	options := brief.Options{Repository: briefRepositoryName(repo), Strictness: level, Source: briefSource{checkout}, Unmasked: unmasked, Checks: checks, Ignored: ignored}
	if !unmasked {
		options.Masker = briefMasker(stderr)
	}
	content := brief.Render(ctx, review, options)
	n, err := stdout.Write(content)
	if err == nil && n != len(content) {
		err = io.ErrShortWrite
	}
	return err
}

// briefRepositoryName is the repository name the setup's review command
// gives, or empty.
func briefRepositoryName(repo repositorySetup) string {
	_, repository, err := parseModelReviewTemplate(repo.template)
	if err != nil {
		return ""
	}
	return repository.Name()
}

// briefSource reads a brief's excerpts from the checkout's objects.
type briefSource struct{ checkout string }

func (s briefSource) Lines(ctx context.Context, commit, path string) ([]string, error) {
	return gitFileRawLines(ctx, s.checkout, commit, path)
}

// briefMasker masks a brief's excerpts with the secret scanner a review
// uses, or is nil when the scanner is not installed. Tests replace it.
var briefMasker = func(stderr io.Writer) brief.Masker {
	if secretscan.CheckInstalled() != nil {
		return nil
	}
	return scanMasker{stderr: stderr}
}

// scanMasker masks excerpts in one scanner session.
type scanMasker struct{ stderr io.Writer }

func (m scanMasker) Mask(ctx context.Context, excerpts [][]byte) ([][]byte, error) {
	open, err := localReviewScanner(ctx, m.stderr)
	if err != nil {
		return nil, err
	}
	var masked [][]byte
	err = secretscan.RunReviewSession(ctx, open, func(ctx context.Context, session secretscan.ReviewSession) error {
		projection := session.Sanitize(ctx, excerpts)
		if !projection.Complete() {
			return errors.New("the secret scan did not complete")
		}
		masked = projection.Sources()
		return nil
	})
	return masked, err
}

// briefChecks finds the repository checks that cover a file of the head
// commit. On first use it writes the commit's tree, read from the verified
// object store, into a scratch folder, which close removes. Nothing is run.
type briefChecks struct {
	checkout, head string
	scratch        string
	tried          bool
	covering       map[string][]brief.Check
}

func (c *briefChecks) Covering(ctx context.Context, path string) []brief.Check {
	if checks, ok := c.covering[path]; ok {
		return checks
	}
	if !c.tried {
		c.tried = true
		c.scratch, _ = writeHeadTree(ctx, c.checkout, c.head)
	}
	var checks []brief.Check
	if c.scratch != "" {
		detected, err := repochecks.Detect(filepath.Join(c.scratch, "head"), repochecks.Scope{Changed: []string{path}})
		if err == nil {
			for _, check := range detected {
				if check.Missing == "" {
					checks = append(checks, brief.Check{Command: strings.TrimSuffix(check.Name, " (in "+check.Dir+")"), Dir: check.Dir})
				}
			}
		}
	}
	c.covering[path] = checks
	return checks
}

func (c *briefChecks) close() {
	if c.scratch != "" {
		_ = os.RemoveAll(c.scratch)
	}
}

// writeHeadTree writes the tree of commit head, read from the checkout's
// verified object store, into the folder head of a new scratch folder, and
// returns the scratch folder.
func writeHeadTree(ctx context.Context, checkout, head string) (string, error) {
	objectsPath, algorithm, err := resolveLocalCheckoutObjects(ctx, checkout)
	if err != nil {
		return "", err
	}
	commit, err := evidence.NewRevisionIdentity(evidence.RevisionKindGitCommit, evidence.RevisionAlgorithm(algorithm), head)
	if err != nil {
		return "", err
	}
	objects, store, err := openCheckoutObjectStore(ctx, objectsPath, commit.Algorithm())
	if err != nil {
		return "", err
	}
	defer objects.Close()
	defer store.Close(context.WithoutCancel(ctx))
	scratch, err := os.MkdirTemp("", checksandbox.TreesFolderPrefix)
	if err != nil {
		return "", err
	}
	tree := filepath.Join(scratch, "head")
	err = os.Mkdir(tree, 0o700)
	if err == nil {
		err = repochecks.Materialize(ctx, store, commit, tree, checksandbox.DefaultLimits().DiskBytes)
	}
	if err != nil {
		_ = os.RemoveAll(scratch)
		return "", err
	}
	return scratch, nil
}
