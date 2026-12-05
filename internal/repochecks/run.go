// Package repochecks detects a repository's own tests and linters, runs
// them in the check sandbox on the base and head trees of a change, tests
// twice each and linters once, and reports regressions: tests that pass on
// base and fail on head, and diagnostics that only head has. Results come
// only from the exit status and the structured output the harness asks
// each runner for.
package repochecks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/georgejieh/open-trestle/internal/checksandbox"
)

// Runner runs one command in the sandbox; checksandbox.Run in production.
type Runner func(context.Context, checksandbox.Spec) (checksandbox.Result, error)

// Input is one change to check.
type Input struct {
	// BaseTree and HeadTree are host folders holding the two commits' trees.
	// They are only read.
	BaseTree, HeadTree string
	Scope              Scope
	// Limits bound each run; Budget bounds the whole review's checks.
	Limits checksandbox.Limits
	Budget time.Duration
	Runner Runner
}

// Result is one check's outcome across the four runs.
type Result struct {
	Name  string
	Stack string
	// Ran is false when the check could not run or the change removes it;
	// Reason then says why.
	Ran    bool
	Reason string
	// Tests counts the results with a stable outcome on head.
	Tests int
	// Regressions passed on base and failed on head, in both runs of each
	// side: tests, and packages, modules or files that failed as a whole on
	// head while tests in them passed on base. A run that passed its time,
	// output or disk limit on head, or exited with a failure without results
	// there, after base ran within them, is one too.
	Regressions []string
	// NewFailures are tests absent from base that failed in both head runs.
	NewFailures []string
	// StoppedRunning passed on base and have no result on head, and no
	// failure on head covers them: the change renamed or removed them, or
	// something stopped them from running.
	StoppedRunning []string
	// Fixed failed on base and pass on head; StillFailing fail on both.
	Fixed, StillFailing int
	// Flaky counts tests dropped because two runs of one side disagreed.
	Flaky int
	// Framework is the test framework a model-written check can use when
	// this check's tests ran on both sides, or "".
	Framework string
	// Advisories are what the new failures of the dependency advisory check
	// name, in their order, and DatabaseAge is how old the oldest advisory
	// database it read is. IgnoredAdvisories are the advisories only head
	// has that a base osv-scanner.toml ignores, and AdvisoryConfigs the
	// osv-scanner.toml files the change edits or that could not be used.
	Advisories        []Advisory
	DatabaseAge       time.Duration
	IgnoredAdvisories []IgnoredAdvisory
	AdvisoryConfigs   []AdvisoryConfig
}

// Report is the outcome of every detected check.
type Report struct {
	Results []Result
	// Leftovers are the scratch folders that runs could not remove. They
	// are host paths, for the person running the review, not the models.
	Leftovers []string
}

// DefaultBudget bounds all checks of one review.
const DefaultBudget = 10 * time.Minute

// Run detects the checks for the change and runs each on base and head. The
// checks that the change removes come first, as results that did not run.
func Run(ctx context.Context, input Input) (Report, error) {
	return runWith(ctx, input, realHost())
}

func runWith(ctx context.Context, input Input, machine host) (Report, error) {
	checks, err := detect(input.HeadTree, input.Scope)
	if err != nil {
		return Report{}, fmt.Errorf("the head tree cannot be read: %w", err)
	}
	before, err := detect(input.BaseTree, input.Scope)
	if err != nil {
		return Report{}, fmt.Errorf("the base tree cannot be read: %w", err)
	}
	if input.Runner == nil {
		input.Runner = checksandbox.Run
	}
	if input.Budget <= 0 {
		input.Budget = DefaultBudget
	}
	ctx, cancel := context.WithTimeout(ctx, input.Budget)
	defer cancel()
	trees := newTrees(input.BaseTree, input.HeadTree)
	report := Report{Results: removedChecks(before, checks, input)}
	input.Runner = collectLeftovers(input.Runner, &report.Leftovers)
	seeds := &goSeeds{homes: map[string]string{}}
	defer seeds.close()
	for _, check := range checks {
		report.Results = append(report.Results, runCheck(ctx, machine, input, check.check, trees, seeds))
	}
	return report, nil
}

// collectLeftovers wraps run so each scratch folder a run could not remove
// is added to leftovers.
func collectLeftovers(run Runner, leftovers *[]string) Runner {
	return func(ctx context.Context, spec checksandbox.Spec) (checksandbox.Result, error) {
		result, err := run(ctx, spec)
		if result.Leftover != "" {
			*leftovers = append(*leftovers, result.Leftover)
		}
		return result, err
	}
}

// sandboxSpec is the sandbox command of check on this host, or why it
// cannot run.
func sandboxSpec(ctx context.Context, machine host, limits checksandbox.Limits, check Check, trees trees, seeds *goSeeds) (checksandbox.Spec, string) {
	if check.Missing != "" {
		return checksandbox.Spec{}, check.Missing
	}
	program, chain, err := machine.resolve(check)
	if err != nil {
		if check.Install != "" {
			return checksandbox.Spec{}, check.Tool + " is not installed on this machine; " + check.Install
		}
		return checksandbox.Spec{}, check.Tool + " is not installed on this machine"
	}
	spec := checksandbox.Spec{
		Dir: filepath.FromSlash(check.Dir), Args: append([]string{program}, platformArgs(check)...),
		Path: chain.path, ReadOnly: chain.readOnly, Env: chain.env, Report: check.Report, ExtraReports: check.ExtraReports, Limits: limits,
	}
	if check.Stack == "go" {
		// The go command comes first on a Go check's path; see resolve.
		spec.HomeSeed = seeds.home(ctx, "go", toolchain{path: chain.path[:1], readOnly: chain.readOnly, env: chain.env}, []string{trees.base, trees.head})
	}
	return spec, ""
}

func runCheck(ctx context.Context, machine host, input Input, check Check, trees trees, seeds *goSeeds) Result {
	result := Result{Name: check.Name, Stack: check.Stack}
	spec, reason := sandboxSpec(ctx, machine, input.Limits, check, trees, seeds)
	if reason == "" && check.Format == FormatAdvisories {
		reason = withAdvisoryDatabase(machine, &check, &spec, &result)
	}
	if reason != "" {
		result.Reason = reason
		return result
	}
	base, baseLast, problem := runSide(ctx, input.Runner, spec, check, trees, trees.base)
	if problem != nil {
		result.Reason = problem.reason("base")
		return result
	}
	head, last, problem := runSide(ctx, input.Runner, spec, check, trees, trees.head)
	switch {
	case problem != nil && problem.headFailure != "" && check.Format != FormatAdvisories:
		// Base ran within its limits; head did not.
		result.Ran, result.Tests = true, 1
		result.Regressions = []string{check.Name + " (" + problem.headFailure + " on head)"}
		return result
	case problem != nil:
		result.Reason = problem.reason("head")
		return result
	}
	if check.Format == FormatAdvisories {
		withAdvisoryConfigs(&result, check, input.Scope, trees.base, [2]sideRun{{base, baseLast}, {head, last}})
	}
	result.Ran, result.Framework = true, check.AuthoredFramework()
	compare(&result, [2][2]map[string]Outcome{base, head}, deletedTests(check, input.Scope, trees))
	// A new advisory keeps what it names, and a new diagnostic is shown with
	// its head line.
	for index, id := range result.NewFailures {
		if advisory, ok := last.advisories[id]; ok {
			result.Advisories = append(result.Advisories, advisory)
		}
		if line, ok := last.located[id]; ok {
			result.NewFailures[index] = line
		}
	}
	slices.Sort(result.NewFailures)
	return result
}

// runSide runs the check twice on tree and returns both runs' results, with
// what the last run's output says, or the problem that stopped it.
// Diagnostics and advisories do not change between runs, so such a check
// runs once and its results stand for both. A tree without the check's
// folder or any of its Go packages or files has no results: the check is new
// there.
func runSide(ctx context.Context, runner Runner, spec checksandbox.Spec, check Check, trees trees, tree string) ([2]map[string]Outcome, *parsed, *problem) {
	runs := [2]map[string]Outcome{{}, {}}
	last := newParsed()
	args, present := sideArgs(check, tree)
	if !present {
		return runs, last, nil
	}
	spec.Tree, spec.Args = tree, append(slices.Clip(spec.Args), args...)
	for attempt := range runs {
		if attempt > 0 && runsOnce(check.Format) {
			runs[attempt] = runs[0]
			continue
		}
		parsed, problem := runOnce(ctx, runner, spec, check, trees)
		if problem != nil {
			return runs, last, problem
		}
		runs[attempt], last = parsed.tests, parsed
	}
	return runs, last, nil
}

// sideArgs are the check's arguments on tree, and false when the check has
// nothing to run there: its folder is missing, or none of the Go packages
// or files it is limited to exist.
func sideArgs(check Check, tree string) ([]string, bool) {
	dir := filepath.Join(tree, filepath.FromSlash(check.Dir))
	if !isDir(dir) {
		return nil, false
	}
	if len(check.Packages) == 0 {
		return check.Args, true
	}
	args := slices.Clone(check.Args)
	for _, pattern := range check.Packages {
		if target := filepath.Join(dir, filepath.FromSlash(pattern)); pattern == "./..." || hasGoFiles(target) || isFile(target) {
			args = append(args, check.FileFlag+pattern)
		}
	}
	return args, len(args) > len(check.Args)
}

func hasGoFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		return entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), ".go")
	})
}

// problem is why one run gave no results to compare. headFailure, when
// set, is the short name of a failure that the code under test can cause
// (passing a limit, or failing without results); when base ran without
// it, it is a regression on head.
type problem struct {
	text        string
	sided       bool
	headFailure string
	// noResults is set when the runner exited with a failure and reported
	// nothing, as a test that does not build does.
	noResults bool
}

// reason is the problem's text, naming the side it happened on when it is
// about that side's code.
func (p problem) reason(side string) string {
	if !p.sided {
		return p.text
	}
	return p.text + " on " + side
}

var errBudget = &problem{text: "the review's time for checks ran out"}

// platformArgs are flags a toolchain needs inside this system's sandbox.
// The go command cannot run there on Windows, where the NUL device grants
// nothing to sandboxed processes; its checks report that.
// Inside a Windows AppContainer, Node cannot resolve real paths through
// the drive root and its per-file test processes do not start, so tests run
// in one process without path resolution.
func platformArgs(check Check) []string {
	if runtime.GOOS == "windows" && check.Tool == "node" && check.Format == FormatTAP {
		return []string{"--preserve-symlinks", "--preserve-symlinks-main", "--test-isolation=none"}
	}
	return nil
}

// nodeInvalidArgument is the status Node exits with for an option it does
// not know, as older versions do for the test runner's options.
const nodeInvalidArgument = 9

// runOnce runs the check once and returns what its output says, or the
// problem that left it without any results.
func runOnce(ctx context.Context, runner Runner, spec checksandbox.Spec, check Check, trees trees) (*parsed, *problem) {
	if ctx.Err() != nil {
		return nil, errBudget
	}
	outcome, err := runner(ctx, spec)
	switch {
	case ctx.Err() != nil:
		// The review's budget, not the run's own limit, stopped it.
		return nil, errBudget
	case err != nil:
		var unavailable *checksandbox.Unavailable
		if errors.As(err, &unavailable) {
			return nil, &problem{text: unavailable.Reason}
		}
		return nil, &problem{text: "the sandbox failed"}
	case outcome.TimedOut:
		return nil, &problem{text: fmt.Sprintf("it ran past its %v time limit", spec.Limits.Time), sided: true, headFailure: "timed out"}
	case outcome.OutputExceeded:
		return nil, &problem{text: "its output passed the limit", sided: true, headFailure: "output past the limit"}
	case outcome.DiskExceeded:
		return nil, &problem{text: "it filled its scratch space", sided: true, headFailure: "scratch space filled"}
	}
	if check.Format == FormatAdvisories {
		return advisoryRun(outcome, check)
	}
	format := check.Format
	// A runner other than pytest that wrote no JUnit report, as a ctest
	// older than CMake 3.21 does, gives one result from its exit status.
	if format == FormatJUnit && check.Stack != "python" && outcome.Report == nil && !slices.ContainsFunc(outcome.ExtraReports, func(report []byte) bool { return report != nil }) {
		format = FormatExit
	}
	var parsed *parsed
	if format == FormatDiagnostics {
		parsed = parseDiagnostics(outcome.Stdout, outcome.Stderr, check.Dir, outcome.Work, outcome.ExitCode, trees.provides)
	} else {
		parsed = parseRun(format, check.Name, outcome.ExitCode, outcome.Stdout, outcome.Stderr, outcome.Report, trees.provides)
	}
	if format == FormatJUnit {
		for _, report := range outcome.ExtraReports {
			extra := parseJUnit(report, trees.provides)
			for id, result := range extra.tests {
				parsed.record(id, result)
			}
			parsed.missing = append(parsed.missing, extra.missing...)
			parsed.overflow = parsed.overflow || extra.overflow
		}
	}
	switch {
	case parsed.overflow:
		return nil, &problem{text: fmt.Sprintf("it reported more than %d results", maxRunResults), sided: true}
	case len(parsed.tests) > 0:
		if format != FormatExit {
			recordExitStatus(parsed, check.Name, outcome.ExitCode)
		}
		return parsed, nil
	case len(parsed.missing) > 0:
		slices.Sort(parsed.missing)
		return nil, &problem{text: "missing dependency: " + strings.Join(slices.Compact(parsed.missing), ", "), sided: true}
	case outcome.ExitCode == 0:
		return newParsed(), nil
	case check.Tool == "node" && outcome.ExitCode == nodeInvalidArgument:
		return nil, &problem{text: "this Node.js version does not accept the test options the check uses"}
	}
	return nil, &problem{text: fmt.Sprintf("the runner exited with status %d and reported no results", outcome.ExitCode), sided: true,
		headFailure: fmt.Sprintf("exit status %d without results", outcome.ExitCode), noResults: true}
}

// exitStatusSuffix marks the result recordExitStatus adds.
const exitStatusSuffix = " (exit status)"

// recordExitStatus adds the command's own result: a pass on exit status
// zero, and a failure when it exited otherwise although no reported test
// failed. Output that claims every test passed therefore cannot hide a
// failing run.
func recordExitStatus(parsed *parsed, name string, exitCode int) {
	id := name + exitStatusSuffix
	if exitCode == 0 {
		parsed.record(id, Pass)
		return
	}
	for _, outcome := range parsed.tests {
		if outcome == Fail {
			return
		}
	}
	parsed.record(id, Fail)
}
