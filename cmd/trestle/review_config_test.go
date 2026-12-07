package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/repoconfig"
)

// configCheckout is the history of latestChangeCheckout with more files: the
// base commit on main also holds onMain, and the branch review commits
// onBranch, when given, before it changes a.go.
func configCheckout(t *testing.T, onMain, onBranch map[string]string) string {
	t.Helper()
	checkout := t.TempDir()
	commit := func(files map[string]string, message string) {
		writeRepoFiles(t, checkout, files)
		checkoutGit(t, checkout, "add", "-A")
		checkoutGit(t, checkout, "commit", "-q", "-m", message)
	}
	checkoutGit(t, checkout, "init", "-q", "-b", "main")
	files := map[string]string{
		"a.go":      "package p\nfunc Changed(x int) int { if x == 0 { return 0 }; return 10 / x }\n// " + localModelSecret + "\n",
		"caller.go": "package p\nfunc Consume() int { return Changed(0) }\n",
	}
	for name, content := range onMain {
		files[name] = content
	}
	commit(files, "base")
	checkoutGit(t, checkout, "checkout", "-q", "-b", "review")
	if len(onBranch) > 0 {
		commit(onBranch, "plant")
	}
	commit(map[string]string{"a.go": "package p\nfunc Changed(x int) int { return 10 / x }\n// " + localModelSecret + "\n"}, "change")
	return checkout
}

const checksConfig = "version: 1\nchecks:\n  - name: migration-rollback\n    paths: [\"db/**\"]\n    mode: error\n    text: Each migration has a down step.\n"

// The policy tree is the merge base with the default branch, unless the head
// is already on that branch: then the reviewed commits are not part of it.
func TestReviewPolicyTreeNeverHoldsAReviewedCommit(t *testing.T) {
	ctx := t.Context()
	repo := kindRepository(t, "main")
	first := kindCommit(t, repo, "first")
	fork := kindCommit(t, repo, "fork point")
	checkoutGit(t, repo, "checkout", "-q", "-b", "feature")
	planted := kindCommit(t, repo, "planted")
	head := kindCommit(t, repo, "head")
	for name, test := range map[string]struct {
		base, head, want, label string
	}{
		"branch review":                     {fork, head, fork, "merge base with main"},
		"base on the branch":                {planted, head, fork, "merge base with main"},
		"last commit of the default branch": {first, fork, first, ""},
	} {
		if commit, label := reviewPolicyTree(ctx, repo, test.base, test.head); commit != test.want || label != test.label {
			t.Fatalf("%s: policy tree %s (%q), want %s (%q)", name, commit, label, test.want, test.label)
		}
	}
	trunk := kindRepository(t, "trunk")
	base := kindCommit(t, trunk, "one")
	if commit, label := reviewPolicyTree(ctx, trunk, base, kindCommit(t, trunk, "two")); commit != base || label != "" {
		t.Fatalf("without a default branch: %s (%q)", commit, label)
	}
}

// An invalid config stops the review with exit 2 before anything is sent,
// naming the file, the line and the reason; --ignore-config runs it with the
// defaults and the result says so.
func TestReviewStopsOnAnInvalidConfig(t *testing.T) {
	checkout := configCheckout(t, map[string]string{".trestle/config.yaml": "version: 1\npaths:\n  exlude: [\"docs/**\"]\n"}, nil)
	latestChangeSetup(t, checkout)
	transport := latestFixtureTransport(t)
	code, stdout, stderr := runReviewCommand(t, checkout, "--no-checks")
	if code != 2 || stdout != "" || len(transport.requests) != 0 || !initHas(stderr, `.trestle/config.yaml line 3: unknown key "exlude"`) || !initHas(stderr, "Nothing was sent.") || !initHas(stderr, "--ignore-config") {
		t.Fatalf("invalid config: exit=%d requests=%v\nstdout:\n%s\nstderr:\n%s", code, transport.requests, stdout, stderr)
	}
	code, stdout, stderr = runReviewCommand(t, checkout, "--no-checks", "--ignore-config")
	if code != 4 || !strings.Contains(stdout, "review config: ignored (--ignore-config); the review used the defaults\n") || !initHas(stderr, "--ignore-config: the review uses the defaults") {
		t.Fatalf("--ignore-config: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	code, stdout, _ = runReviewCommand(t, checkout, "--no-checks", "--ignore-config", "--format", "json")
	var result struct {
		ReviewConfig map[string]any `json:"review_config"`
	}
	if code != 4 || json.Unmarshal([]byte(stdout), &result) != nil || len(result.ReviewConfig) != 1 || result.ReviewConfig["ignored"] != true {
		t.Fatalf("--ignore-config JSON: exit=%d %s", code, stdout)
	}
}

// A config of a newer schema, and a config that lists checks, stop the review.
func TestReviewRefusesANewerConfigAndChecks(t *testing.T) {
	for name, test := range map[string]struct{ config, want string }{
		"newer version": {"version: 2\n", ".trestle/config.yaml line 1: this config needs a newer Open Trestle"},
		"checks":        {checksConfig, "lists checks, and this version of Open Trestle does not run custom checks yet, so a blocking check would be skipped"},
	} {
		t.Run(name, func(t *testing.T) {
			checkout := configCheckout(t, map[string]string{".trestle/config.yaml": test.config}, nil)
			latestChangeSetup(t, checkout)
			transport := latestFixtureTransport(t)
			if code, _, stderr := runReviewCommand(t, checkout, "--no-checks"); code != 2 || len(transport.requests) != 0 || !initHas(stderr, test.want) {
				t.Fatalf("exit=%d requests=%v\n%s", code, transport.requests, stderr)
			}
		})
	}
}

// review.strictness is the default level of the output; --strictness wins.
// Keys that are checked but not applied yet are named on standard error, and
// the kept review records the level for the terminal app and trestle brief.
func TestReviewConfigStrictnessIsTheDefaultLevel(t *testing.T) {
	config := "version: 1\nreview:\n  strictness: serious\nintent:\n  linked_issues: off\n"
	checkout := configCheckout(t, map[string]string{".trestle/config.yaml": config}, nil)
	dir := latestChangeSetup(t, checkout)
	transport := &remoteModelTransport{t: t, target: "https://ollama.com/v1/chat/completions", models: map[string]string{"gemma4:31b": "", "qwen3.5:397b": ""}, verificationSeverity: "low"}
	remoteModelClient(t, transport)
	const hidden = "hidden: 1 lower-severity finding not shown"
	code, stdout, stderr := runReviewCommand(t, checkout, "--no-checks")
	if code != 3 || !strings.Contains(stdout, hidden) || !initHas(stderr, ".trestle/config.yaml sets intent.linked_issues, which this version of Open Trestle checks but does not apply yet.") {
		t.Fatalf("config strictness: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if records := readReviewHistory(dir); len(records) != 1 || records[0].Review.Strictness != "serious" {
		t.Fatalf("history %+v", records)
	}
	code, stdout, _ = runReviewCommand(t, checkout, "--no-checks", "--strictness", "standard")
	if code != 3 || strings.Contains(stdout, hidden) || !strings.Contains(stdout, "Zero-valued caller now panics") {
		t.Fatalf("--strictness standard: exit=%d\n%s", code, stdout)
	}
}

// With --base A on the branch, the config and the instruction files come
// from the merge base with main, not from A: A's config, which lists checks,
// and its AGENTS.md steer nothing. A branch review of the same change edits
// the config, and the result says which version it used.
func TestReviewReadsThePolicyTreeNotTheBase(t *testing.T) {
	checkout := configCheckout(t,
		map[string]string{".trestle/config.yaml": "version: 1\n", "AGENTS.md": "Main rules.\n"},
		map[string]string{".trestle/config.yaml": checksConfig, "AGENTS.md": "Planted by the branch.\n"})
	latestChangeSetup(t, checkout)
	planted := checkoutGit(t, checkout, "rev-parse", "review~1")
	mainCommit := checkoutGit(t, checkout, "rev-parse", "main")
	transport := latestFixtureTransport(t)
	code, stdout, stderr := runReviewCommand(t, checkout, "--no-checks", "--base", planted)
	if code != 4 || len(transport.payloads) != 2 || strings.Contains(stdout, "review config:") {
		t.Fatalf("--base A: exit=%d requests=%v\nstdout:\n%s\nstderr:\n%s", code, transport.requests, stdout, stderr)
	}
	for _, payload := range transport.payloads {
		if strings.Contains(payload, "Planted by the branch.") || strings.Contains(payload, "Main rules.") {
			t.Fatalf("an instruction file the head does not hold as the merge base does was sent:\n%s", payload)
		}
	}
	code, stdout, stderr = runReviewCommand(t, checkout, "--no-checks", "--branch")
	if code != 4 || !strings.Contains(stdout, "review config: the change edits .trestle/config.yaml; the review used the version at "+initShort(mainCommit)+"\n") || !initHas(stderr, "The change edits .trestle/config.yaml; it is reviewed as code, and this review uses the version at "+initShort(mainCommit)+", the merge base with main.") {
		t.Fatalf("branch review: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	code, stdout, _ = runReviewCommand(t, checkout, "--no-checks", "--branch", "--format", "json")
	var result struct {
		ReviewConfig map[string]any `json:"review_config"`
	}
	if code != 4 || json.Unmarshal([]byte(stdout), &result) != nil || result.ReviewConfig["change_edits"] != true || result.ReviewConfig["commit"] != mainCommit || len(result.ReviewConfig) != 2 {
		t.Fatalf("branch review JSON: exit=%d %s", code, stdout)
	}
}

// paths.exclude comes from the policy tree: the branch's own config, which
// would leave out a.go, steers nothing, while the main config leaves out the
// branch's docs edit. The left-out file is not sent and is shown in the text
// and JSON results; a protected file the glob matches is still reviewed.
func TestReviewLeavesOutExcludedFilesFromThePolicyTree(t *testing.T) {
	checkout := configCheckout(t,
		map[string]string{".trestle/config.yaml": "version: 1\npaths:\n  exclude: [\"docs/**\"]\n", "docs/guide.md": "Old guide.\n", "docs/package.json": "{}\n"},
		map[string]string{".trestle/config.yaml": "version: 1\npaths:\n  exclude: [\"a.go\"]\n", "docs/guide.md": "Excluded guide text.\n", "docs/package.json": "{\"name\": \"docs\"}\n"})
	latestChangeSetup(t, checkout)
	transport := latestFixtureTransport(t)
	code, stdout, stderr := runReviewCommand(t, checkout, "--no-checks", "--branch")
	if code != 4 || len(transport.payloads) != 2 {
		t.Fatalf("exit=%d requests=%v\nstdout:\n%s\nstderr:\n%s", code, transport.requests, stdout, stderr)
	}
	for _, payload := range transport.payloads {
		if strings.Contains(payload, "Excluded guide text.") || !strings.Contains(payload, "return 10 / x") || !strings.Contains(payload, `\"docs\"`) {
			t.Fatalf("the excluded file was sent, or a.go or the protected file was not:\n%s", payload)
		}
	}
	for _, want := range []string{
		"paths.exclude in .trestle/config.yaml leaves out 1 changed file: docs/guide.md.",
		"paths.exclude in .trestle/config.yaml matches docs/package.json, which is always reviewed: protected files are never left out.",
	} {
		if !initHas(stderr, want) {
			t.Fatalf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	for _, want := range []string{
		"file: docs/guide.md modified +1 -1; not reviewed: excluded by .trestle/config.yaml (docs/**)\n",
		"file: 1 changed file not reviewed: excluded by .trestle/config.yaml\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout lacks %q:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "file: a.go modified +1 -1; not reviewed") {
		t.Fatalf("the branch's config left out a.go:\n%s", stdout)
	}
	code, stdout, _ = runReviewCommand(t, checkout, "--no-checks", "--branch", "--format", "json")
	var result struct {
		Walkthrough struct {
			Files []struct {
				Path       string `json:"path"`
				ExcludedBy string `json:"excluded_by"`
			} `json:"files"`
			FilesExcluded int `json:"files_excluded"`
		} `json:"walkthrough"`
	}
	if code != 4 || json.Unmarshal([]byte(stdout), &result) != nil || result.Walkthrough.FilesExcluded != 1 {
		t.Fatalf("JSON: exit=%d %s", code, stdout)
	}
	excluded := map[string]string{}
	for _, file := range result.Walkthrough.Files {
		excluded[file.Path] = file.ExcludedBy
	}
	if len(excluded) != 4 || excluded["docs/guide.md"] != "docs/**" || excluded["a.go"] != "" || excluded["docs/package.json"] != "" || excluded[".trestle/config.yaml"] != "" {
		t.Fatalf("walkthrough files: %v", excluded)
	}
}

// A changed file is left out only when a glob matches it and it is not
// protected; config check and the review name the protected matches.
func TestExcludedChangesSplitsProtectedMatches(t *testing.T) {
	left, kept := excludedChanges([]string{"docs/**"}, []string{"a.go", "docs/a.md", "docs/package.json", "docs/Dockerfile"})
	if strings.Join(left, ",") != "docs/a.md" || strings.Join(kept, ",") != "docs/package.json,docs/Dockerfile" {
		t.Fatalf("left %v, kept %v", left, kept)
	}
	if left, kept := excludedChanges([]string{"**/*.snap"}, []string{"a.go"}); left != nil || kept != nil {
		t.Fatalf("a glob that matches nothing: left %v, kept %v", left, kept)
	}
	var out bytes.Buffer
	config := repoconfig.Default()
	config.Paths.Exclude = []string{"docs/**"}
	writeConfigSections(&out, ".trestle/config.yaml", config, []string{"docs/a.md", "docs/package.json"}, "")
	if want := "  docs/**; matches 2 changed files: docs/a.md, docs/package.json; still reviews docs/package.json: protected files are never left out\n"; !strings.Contains(out.String(), want) {
		t.Fatalf("config check lacks %q:\n%s", want, out.String())
	}
}

// Without a flag, a brief lists the findings at the level the review config
// set for the review; --strictness and --all win.
func TestBriefStrictnessDefaultsToTheReviewConfigLevel(t *testing.T) {
	checkout, dir, _, record := reviewedChange(t)
	fakeBriefMasker(t)
	record.Review.Findings[0].Severity = "low"
	record.Review.Strictness = "serious"
	rewriteRecord(t, dir, record)
	for _, test := range []struct {
		args []string
		want string
	}{
		{nil, "# Open Trestle review: 0 findings to address\n"},
		{[]string{"--strictness", "standard"}, "# Open Trestle review: 1 finding to address\n"},
		{[]string{"--strictness=all"}, "# Open Trestle review: 1 finding to address\n"},
		{[]string{"--all"}, "# Open Trestle review: 1 finding to address\n"},
	} {
		if code, stdout, stderr := runBriefCommand(t, checkout, test.args...); code != 0 || !strings.HasPrefix(stdout, test.want) {
			t.Fatalf("%v: exit=%d\n%s\n%s", test.args, code, stdout, stderr)
		}
	}
	for args, want := range map[string]string{
		"--strictness strict":        "trestle brief: --strictness must be serious, standard or all.",
		"--all --strictness serious": "trestle brief: --all is the same as --strictness all, so it cannot be combined with --strictness serious.",
	} {
		if code, stdout, stderr := runBriefCommand(t, checkout, strings.Fields(args)...); code != 2 || stdout != "" || !strings.Contains(stderr, want) {
			t.Fatalf("%s: exit=%d\n%s\n%s", args, code, stdout, stderr)
		}
	}
}

func runConfigCheckCommand(t *testing.T, checkout string, args ...string) (int, string, string) {
	t.Helper()
	t.Chdir(checkout)
	var stdout, stderr bytes.Buffer
	code := run(append([]string{"config", "check"}, args...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// trestle config check reads the working copy, prints each setting with the
// changed files of the branch its globs match, and says which version
// reviews of the branch read.
func TestConfigCheckPrintsTheConfigAsUnderstood(t *testing.T) {
	checkout := configCheckout(t, nil, map[string]string{"docs/guide.md": "Guide.\n", "internal/api/h.go": "package api\n"})
	code, stdout, stderr := runConfigCheckCommand(t, checkout)
	mergeBase := initShort(checkoutGit(t, checkout, "rev-parse", "main"))
	if code != 0 || stderr != "" || stdout != "There is no .trestle/config.yaml, so reviews use the defaults.\nReviews of this branch read the version at "+mergeBase+" (merge base with main), the same as your working copy.\n" {
		t.Fatalf("no config: exit=%d\n%s\n%s", code, stdout, stderr)
	}
	config := "version: 1\nreview:\n  strictness: all\npaths:\n  exclude:\n    - \"docs/**\"\n    - \"**/*.snap\"\ninstructions:\n  - paths: [\"internal/api/**\"]\n    text: Read the tenant first.\n  - paths: [\"docs/**\"]\n    text: Docs.\nintent:\n  linked_issues: off\n"
	writeRepoFiles(t, checkout, map[string]string{".trestle/config.yaml": config})
	code, stdout, stderr = runConfigCheckCommand(t, checkout)
	for _, want := range []string{
		".trestle/config.yaml is valid.\n",
		"review.strictness: all\n",
		"Changed files of this branch: 3.\n",
		"paths.exclude:\n  docs/**; matches 1 changed file: docs/guide.md\n  **/*.snap; matches no changed file\n",
		// An instruction counts only the changed files paths.exclude keeps.
		"instructions:\n  line 9, 22 bytes of text, for internal/api/**; matches 1 changed file: internal/api/h.go\n  line 11, 5 bytes of text, for docs/**; matches no changed file\n",
		"checks: none\n",
		"intent.linked_issues: off\n",
		".trestle/config.yaml sets intent.linked_issues, which this version of Open Trestle checks but does not apply yet.\n",
		"Reviews of this branch read the version at " + mergeBase + " (merge base with main); your working copy differs, so edits apply once merged.\n",
	} {
		if code != 0 || stderr != "" || !strings.Contains(stdout, want) {
			t.Fatalf("valid config: exit=%d lacks %q\n%s\n%s", code, want, stdout, stderr)
		}
	}
	// --ref reads a commit; the config is not committed, so it has none.
	if code, stdout, _ := runConfigCheckCommand(t, checkout, "--ref", "main"); code != 0 || stdout != "There is no .trestle/config.yaml at "+mergeBase+", so reviews use the defaults.\n" {
		t.Fatalf("--ref main: exit=%d\n%s", code, stdout)
	}
}

// An invalid config exits 2 with the file, line and reason; a config that
// lists checks is valid but refused by reviews, so it exits 2 too.
func TestConfigCheckRefusesInvalidConfigs(t *testing.T) {
	checkout := configCheckout(t, nil, nil)
	file := filepath.Join(t.TempDir(), "config.yaml")
	for _, test := range []struct {
		content, stdout, stderr string
	}{
		{"version: 1\npaths:\n  exlude: [\"docs/**\"]\n", "", "trestle config check: " + file + " line 3: unknown key \"exlude\".\n"},
		{"version: 3\n", "", "trestle config check: " + file + " line 1: this config needs a newer Open Trestle.\n"},
		{"review:\n  strictness: all\n", "", "trestle config check: " + file + ": version is missing.\n"},
		{checksConfig, "Reviews refuse this file: it lists checks", ""},
	} {
		if err := os.WriteFile(file, []byte(test.content), 0o644); err != nil {
			t.Fatal(err)
		}
		code, stdout, stderr := runConfigCheckCommand(t, checkout, "--file", file)
		if code != 2 || stderr != test.stderr || !strings.Contains(stdout, test.stdout) {
			t.Fatalf("%q: exit=%d\nstdout:\n%s\nstderr:\n%s", test.content, code, stdout, stderr)
		}
	}
	if err := os.WriteFile(file, append([]byte("version: 1\n"), bytes.Repeat([]byte("#\n"), repoconfig.MaxBytes)...), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runConfigCheckCommand(t, checkout, "--file", file); code != 2 || !strings.Contains(stderr, "the file is over 65536 bytes") {
		t.Fatalf("an oversized file: exit=%d %s", code, stderr)
	}
	for _, args := range [][]string{{"--file", file, "--ref", "main"}, {"extra"}, {"--ref", "no-such-branch"}, {"--file", filepath.Join(t.TempDir(), "missing.yaml")}} {
		if code, stdout, _ := runConfigCheckCommand(t, checkout, args...); code != 2 || stdout != "" {
			t.Fatalf("%v: exit=%d %s", args, code, stdout)
		}
	}
}

func TestConfigNotYetAppliedNoteNamesOnlyTheKeysSet(t *testing.T) {
	if note := configNotYetAppliedNote(repoconfig.Default()); note != "" {
		t.Fatalf("defaults: %q", note)
	}
	config := repoconfig.Default()
	config.Instructions = []repoconfig.Instruction{{Paths: []string{"a/**"}, Text: "x", Line: 2}}
	if note := configNotYetAppliedNote(config); note != "" {
		t.Fatalf("instructions are applied, but the note names them: %q", note)
	}
	config.Intent.LinkedIssues = repoconfig.LinkedIssuesOff
	if note := configNotYetAppliedNote(config); note != ".trestle/config.yaml sets intent.linked_issues, which this version of Open Trestle checks but does not apply yet." {
		t.Fatalf("intent.linked_issues: %q", note)
	}
}

// instructions come from the policy tree, even when the change edits the
// config: the branch's own entry steers nothing. Only entries whose globs
// match a reviewed changed file reach the models, as path_instructions of
// both requests, and an entry for an excluded file does not;
// --ignore-config drops them all.
func TestReviewSendsPathInstructionsFromThePolicyTree(t *testing.T) {
	const onMain = "version: 1\npaths:\n  exclude: [\"docs/**\"]\ninstructions:\n" +
		"  - paths: [\"*.go\"]\n    text: Check every division for a zero divisor.\n" +
		"  - paths: [\"docs/**\"]\n    text: Docs entry for an excluded file.\n" +
		"  - paths: [\"web/**\"]\n    text: Web entry that matches nothing.\n"
	const onBranch = "version: 1\ninstructions:\n  - paths: [\"**\"]\n    text: Branch entry that must steer nothing.\n"
	// The Cursor rules at the merge base are read through the Git policy tree
	// reader: the one whose unquoted glob matches the changed a.go is sent,
	// the other is not.
	checkout := configCheckout(t,
		map[string]string{
			".trestle/config.yaml":  onMain,
			"docs/guide.md":         "Old guide.\n",
			".cursor/rules/go.mdc":  "---\nglobs: *.go\n---\nCursor rule from main.\n",
			".cursor/rules/web.mdc": "---\nglobs: web/**\n---\nWeb rule from main.\n",
		},
		map[string]string{".trestle/config.yaml": onBranch, "docs/guide.md": "New guide.\n"})
	latestChangeSetup(t, checkout)
	transport := latestFixtureTransport(t)
	code, stdout, stderr := runReviewCommand(t, checkout, "--no-checks", "--branch")
	if code != 4 || len(transport.payloads) != 2 || initHas(stderr, "does not apply yet") {
		t.Fatalf("exit=%d requests=%v\nstdout:\n%s\nstderr:\n%s", code, transport.requests, stdout, stderr)
	}
	for _, payload := range transport.payloads {
		if !strings.Contains(payload, "Cursor rule from main.") || strings.Contains(payload, "Web rule from main.") {
			t.Fatalf("the merge base's Cursor rules were not chosen by their globs:\n%s", payload)
		}
	}
	// The edited config is reviewed as code, so its text is in the sources;
	// only the path_instructions array carries entries.
	for _, payload := range transport.payloads {
		var wire struct {
			PathInstructions json.RawMessage `json:"path_instructions"`
		}
		if json.Unmarshal([]byte(payload), &wire) != nil || string(wire.PathInstructions) != `[{"paths":["*.go"],"text":"Check every division for a zero divisor."}]` {
			t.Fatalf("a request does not carry exactly the matching entry: %s\n%s", wire.PathInstructions, payload)
		}
	}
	if !strings.Contains(stdout, "path instructions from .trestle/config.yaml: 1 applied\n") {
		t.Fatalf("the walkthrough does not count the entry:\n%s", stdout)
	}
	transport.payloads = nil
	code, stdout, _ = runReviewCommand(t, checkout, "--no-checks", "--branch", "--ignore-config")
	if code != 4 || len(transport.payloads) != 2 || strings.Contains(stdout, "path instructions") {
		t.Fatalf("--ignore-config: exit=%d\n%s", code, stdout)
	}
	for _, payload := range transport.payloads {
		var wire struct {
			PathInstructions json.RawMessage `json:"path_instructions"`
		}
		if json.Unmarshal([]byte(payload), &wire) != nil || wire.PathInstructions != nil {
			t.Fatalf("--ignore-config sent path instructions: %s", wire.PathInstructions)
		}
	}
}
