package repochecks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/internal/checksandbox"
	"github.com/georgejieh/open-trestle/internal/repoconfig"
)

// sandboxWork is the tree copy's path in the fixture report.
const sandboxWork = "/sandbox/work"

// advisoryDatabase writes an advisory database for each ecosystem, written
// age ago, and returns its folder.
func advisoryDatabase(t *testing.T, age time.Duration, ecosystems ...string) string {
	t.Helper()
	folder := filepath.Join(t.TempDir(), "advisories")
	for _, ecosystem := range ecosystems {
		file := AdvisoryDatabaseFile(folder, ecosystem)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("PK\x05\x06"+strings.Repeat("\x00", 18)), 0o644); err != nil {
			t.Fatal(err)
		}
		written := time.Now().Add(-age)
		if err := os.Chtimes(file, written, written); err != nil {
			t.Fatal(err)
		}
	}
	return folder
}

func advisoryHost(t *testing.T, folder string) host {
	machine := fakeHost(t)
	machine.advisories = folder
	return machine
}

func osvFixture(t *testing.T) []byte {
	t.Helper()
	report, err := os.ReadFile(filepath.Join("testdata", "osv-scanner.json"))
	if err != nil {
		t.Fatal(err)
	}
	return report
}

var noAdvisories = []byte(`{"results":[]}`)

// runAdvisories runs the check for a change to package-lock.json, answering
// each side with its report and exit status, and returns its result.
func runAdvisories(t *testing.T, machine host, base, head checksandbox.Result) Result {
	t.Helper()
	files := map[string]string{"package-lock.json": "{}"}
	baseTree, headTree := writeTree(t, files), writeTree(t, files)
	runner := func(_ context.Context, spec checksandbox.Spec) (checksandbox.Result, error) {
		answer := head
		if spec.Tree == baseTree {
			answer = base
		}
		answer.Work = sandboxWork
		return answer, nil
	}
	report, err := runWith(context.Background(), Input{BaseTree: baseTree, HeadTree: headTree, Scope: Scope{Changed: []string{"package-lock.json"}},
		Limits: checksandbox.DefaultLimits(), Runner: runner}, machine)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Results) != 1 || report.Results[0].Stack != AdvisoryStack {
		t.Fatalf("results %+v", report.Results)
	}
	return report.Results[0]
}

func TestDetectAdvisoriesReadsChangedLockFiles(t *testing.T) {
	files := map[string]string{"package-lock.json": "", "web/yarn.lock": "", "go.mod": "module m\n", "testdata/x/Cargo.lock": "",
		"node_modules/a/package-lock.json": "", "gradle/verification-metadata.xml": "", "App.deps.json": "", "README.md": ""}
	changed := []string{"package-lock.json", "web/yarn.lock", "testdata/x/Cargo.lock", "node_modules/a/package-lock.json", "gradle/verification-metadata.xml", "App.deps.json", "README.md"}
	checks, err := Detect(writeTree(t, files), Scope{Changed: changed})
	if err != nil {
		t.Fatal(err)
	}
	checks = slices.DeleteFunc(checks, func(check Check) bool { return check.Stack != AdvisoryStack })
	want := []Check{{Name: "osv-scanner", Stack: AdvisoryStack, Tool: "osv-scanner", Dir: ".", Args: advisoryArgs,
		Packages: []string{"App.deps.json", "gradle/verification-metadata.xml", "package-lock.json", "web/yarn.lock"}, FileFlag: "--lockfile=:",
		Format: FormatAdvisories, Install: "install it from https://google.github.io/osv-scanner/installation/"}}
	if !reflect.DeepEqual(checks, want) {
		t.Fatalf("got  %+v\nwant %+v", checks, want)
	}
	if checks, _ := Detect(writeTree(t, files), Scope{Changed: []string{"README.md"}}); len(checks) != 0 {
		t.Fatalf("an unrelated change ran %+v", checks)
	}
}

// A review reads every file the check reads, at the root or under a folder
// that paths.exclude names.
func TestAdvisoryFilesAreNeverExcluded(t *testing.T) {
	names := []string{"App.deps.json", "gradle/verification-metadata.xml"}
	for name := range advisoryLockFiles {
		names = append(names, name)
	}
	for _, name := range names {
		for _, file := range []string{name, "services/api/" + name} {
			if _, ok := AdvisoryEcosystem(file); !ok {
				t.Errorf("AdvisoryEcosystem(%q) = false", file)
			}
			if glob, excluded := repoconfig.ExcludedBy([]string{"services/**", name}, file); excluded {
				t.Errorf("%s is excluded by %s", file, glob)
			}
		}
		if _, err := repoconfig.Parse([]byte("version: 1\npaths:\n  exclude: [\"" + name + "\"]\n")); err == nil {
			t.Errorf("an exclude glob may name %s", name)
		}
	}
}

func TestRepositoryAdvisoryEcosystems(t *testing.T) {
	root := writeTree(t, map[string]string{"go.mod": "", "web/package-lock.json": "", "api/Cargo.lock": "", "node_modules/x/composer.lock": "", "src/main.c": ""})
	ecosystems, err := RepositoryAdvisoryEcosystems(root)
	if err != nil || !slices.Equal(ecosystems, []string{"Go", "npm", "crates.io"}) {
		t.Fatalf("ecosystems %v, %v", ecosystems, err)
	}
}

func TestAdvisoryDatabaseFolder(t *testing.T) {
	env := map[string]string{"XDG_STATE_HOME": filepath.Join(t.TempDir(), "state"), "HOME": filepath.Join(t.TempDir(), "home")}
	if folder, err := AdvisoryDatabaseFolder(func(name string) string { return env[name] }); err != nil || folder != filepath.Join(env["XDG_STATE_HOME"], "open-trestle", "advisories") {
		t.Fatalf("folder %q, %v", folder, err)
	}
	env["XDG_STATE_HOME"] = "relative"
	if folder, err := AdvisoryDatabaseFolder(func(name string) string { return env[name] }); err != nil || folder != filepath.Join(env["HOME"], ".local", "state", "open-trestle", "advisories") {
		t.Fatalf("folder %q, %v", folder, err)
	}
}

// The versions with an advisory that only head has are new, each named by
// its lock file, package, version, IDs and fixed versions; the scan runs
// once on each side.
func TestAdvisoryIntroducedByTheChange(t *testing.T) {
	calls := 0
	machine := advisoryHost(t, advisoryDatabase(t, time.Hour, "npm"))
	files := map[string]string{"package-lock.json": "{}"}
	baseTree, headTree := writeTree(t, files), writeTree(t, files)
	runner := func(_ context.Context, spec checksandbox.Spec) (checksandbox.Result, error) {
		calls++
		if spec.Tree == baseTree {
			return checksandbox.Result{Stdout: noAdvisories, Work: sandboxWork}, nil
		}
		return checksandbox.Result{ExitCode: 1, Stdout: osvFixture(t), Work: sandboxWork}, nil
	}
	report, err := runWith(context.Background(), Input{BaseTree: baseTree, HeadTree: headTree, Scope: Scope{Changed: []string{"package-lock.json"}},
		Limits: checksandbox.DefaultLimits(), Runner: runner}, machine)
	if err != nil {
		t.Fatal(err)
	}
	result := report.Results[0]
	wantIDs := []string{
		"package-lock.json: lodash 4.17.20: GHSA-29mw-wpgm-hmr9 (fixed in 4.17.21)",
		"package-lock.json: lodash 4.17.20: GHSA-35jh-r3h4-6jhm (fixed in 4.17.21)",
		"package-lock.json: minimist 1.2.5: GHSA-xvch-5gv4-984h (fixed in 0.2.4, 1.2.6)",
	}
	if !result.Ran || calls != 2 || result.Tests != 3 || !slices.Equal(result.NewFailures, wantIDs) || len(result.Regressions) != 0 {
		t.Fatalf("calls %d, result %+v", calls, result)
	}
	want := Advisory{File: "package-lock.json", Ecosystem: "npm", Package: "minimist", Version: "1.2.5", IDs: []string{"GHSA-xvch-5gv4-984h"}, Fixed: []string{"0.2.4", "1.2.6"},
		Aliases: []string{"CVE-2021-44906", "GHSA-xvch-5gv4-984h"}}
	if len(result.Advisories) != 3 || !reflect.DeepEqual(result.Advisories[2], want) {
		t.Fatalf("advisories %+v", result.Advisories)
	}
	if result.DatabaseAge < time.Hour || result.DatabaseAge > 2*time.Hour {
		t.Fatalf("database age %v", result.DatabaseAge)
	}
}

func TestAdvisoryAlreadyPresentAtBaseIsNotNew(t *testing.T) {
	report := checksandbox.Result{ExitCode: 1, Stdout: osvFixture(t)}
	result := runAdvisories(t, advisoryHost(t, advisoryDatabase(t, time.Hour, "npm")), report, report)
	if !result.Ran || len(result.NewFailures) != 0 || len(result.Advisories) != 0 || result.StillFailing != 3 {
		t.Fatalf("result %+v", result)
	}
}

// A version the change upgrades past its advisory, or a lock file left
// without packages, reports nothing.
func TestAdvisoryFixedByTheChangeIsNotReported(t *testing.T) {
	for _, head := range []checksandbox.Result{{Stdout: noAdvisories}, {ExitCode: osvNoPackages}} {
		result := runAdvisories(t, advisoryHost(t, advisoryDatabase(t, time.Hour, "npm")), checksandbox.Result{ExitCode: 1, Stdout: osvFixture(t)}, head)
		if !result.Ran || result.Tests != 0 || len(result.NewFailures) != 0 || len(result.Advisories) != 0 || len(result.StoppedRunning) != 0 {
			t.Fatalf("head %d: result %+v", head.ExitCode, result)
		}
	}
}

// A missing tool or database says how to fix it, and nothing runs.
func TestAdvisoryCheckCouldNotRun(t *testing.T) {
	missingTool := advisoryHost(t, advisoryDatabase(t, time.Hour, "npm"))
	missingTool.lookPath = func(string) (string, error) { return "", errNotInstalled }
	for name, test := range map[string]struct {
		machine host
		reason  string
	}{
		"tool missing":     {missingTool, "osv-scanner is not installed on this machine; install it from https://google.github.io/osv-scanner/installation/"},
		"database missing": {advisoryHost(t, advisoryDatabase(t, time.Hour, "Go")), "the advisory database for npm is missing; run trestle checks advisories update"},
		"no folder":        {advisoryHost(t, ""), "the advisory database folder cannot be found (set HOME or XDG_STATE_HOME)"},
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"package-lock.json": "{}"}
			runner := func(context.Context, checksandbox.Spec) (checksandbox.Result, error) {
				t.Fatal("the check ran")
				return checksandbox.Result{}, nil
			}
			report, err := runWith(context.Background(), Input{BaseTree: writeTree(t, files), HeadTree: writeTree(t, files), Scope: Scope{Changed: []string{"package-lock.json"}},
				Limits: checksandbox.DefaultLimits(), Runner: runner}, test.machine)
			if err != nil {
				t.Fatal(err)
			}
			if result := report.Results[0]; result.Ran || result.Reason != test.reason {
				t.Fatalf("result %+v", result)
			}
		})
	}
}

func TestAdvisoryDatabaseOlderThanAWeek(t *testing.T) {
	result := runAdvisories(t, advisoryHost(t, advisoryDatabase(t, 10*24*time.Hour, "npm")), checksandbox.Result{Stdout: noAdvisories}, checksandbox.Result{Stdout: noAdvisories})
	if !result.Ran || result.DatabaseAge < 10*24*time.Hour-time.Minute {
		t.Fatalf("result %+v", result)
	}
}

// The scan reads the lock files of each tree offline, with the database
// folder granted read-only and named to osv-scanner, and every lock file in
// one argument with the flag, so none is read as an option.
func TestAdvisorySpecGrantsTheDatabaseReadOnly(t *testing.T) {
	folder := advisoryDatabase(t, time.Hour, "npm")
	files := map[string]string{"--help/package-lock.json": "{}"}
	var spec checksandbox.Spec
	runner := func(_ context.Context, run checksandbox.Spec) (checksandbox.Result, error) {
		spec = run
		return checksandbox.Result{Stdout: noAdvisories}, nil
	}
	_, err := runWith(context.Background(), Input{BaseTree: writeTree(t, map[string]string{}), HeadTree: writeTree(t, files), Scope: Scope{Changed: []string{"--help/package-lock.json"}},
		Limits: checksandbox.DefaultLimits(), Runner: runner}, advisoryHost(t, folder))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(spec.ReadOnly, folder) || !slices.Contains(spec.Env, "OSV_SCANNER_LOCAL_DB_CACHE_DIRECTORY="+folder) {
		t.Fatalf("spec %+v", spec)
	}
	config := filepath.Join(folder, "empty-config.toml")
	if got := spec.Args[1:]; !slices.Equal(got, []string{"scan", "source", "--offline", "--no-call-analysis=all", "--format=json", "--config=" + config, "--lockfile=:--help/package-lock.json"}) {
		t.Fatalf("args %q", got)
	}
	if info, err := os.Stat(config); err != nil || info.Size() != 0 {
		t.Fatalf("the empty configuration: %v", err)
	}
}

func TestAdvisoryHeadErrorIsNotARegression(t *testing.T) {
	result := runAdvisories(t, advisoryHost(t, advisoryDatabase(t, time.Hour, "npm")), checksandbox.Result{Stdout: noAdvisories}, checksandbox.Result{ExitCode: 127})
	if result.Ran || result.Reason != "osv-scanner exited with status 127 on head" {
		t.Fatalf("result %+v", result)
	}
	result = runAdvisories(t, advisoryHost(t, advisoryDatabase(t, time.Hour, "npm")), checksandbox.Result{Stdout: noAdvisories}, checksandbox.Result{TimedOut: true})
	if result.Ran || len(result.Regressions) != 0 || !strings.HasSuffix(result.Reason, "on head") {
		t.Fatalf("result %+v", result)
	}
}

// A report that is not one JSON value of the expected shape, names a lock
// file the check did not give, holds text that cannot be shown, contradicts
// the exit status, or passes the size or count bounds, is refused whole.
func TestAdvisoryReportIsReadStrictly(t *testing.T) {
	quote := func(text string) string {
		encoded, err := json.Marshal(text)
		if err != nil {
			t.Fatal(err)
		}
		return string(encoded)
	}
	entry := func(name, version, id string) string {
		return fmt.Sprintf(`{"package":{"name":%s,"version":%s,"ecosystem":"npm"},"vulnerabilities":[{"id":%s}]}`, quote(name), quote(version), quote(id))
	}
	report := func(path string, packages ...string) []byte {
		return []byte(fmt.Sprintf(`{"results":[{"source":{"path":%s},"packages":[%s]}]}`, quote(path), strings.Join(packages, ",")))
	}
	lock := sandboxWork + "/package-lock.json"
	many := make([]string, maxRunResults+1)
	for index := range many {
		many[index] = entry(fmt.Sprintf("p%d", index), "1.0.0", "GHSA-1")
	}
	for name, test := range map[string]struct {
		output []byte
		reason string
	}{
		"not JSON":             {[]byte("panic: database missing"), "its report could not be read on head"},
		"two values":           {append(report(lock, entry("a", "1", "GHSA-1")), []byte(`{}`)...), "its report could not be read on head"},
		"wrong type":           {[]byte(`{"results":{"source":1}}`), "its report could not be read on head"},
		"unknown lock file":    {report(sandboxWork+"/other/package-lock.json", entry("a", "1", "GHSA-1")), "its report could not be read on head"},
		"control character":    {report(lock, entry("a\x1b[2J", "1", "GHSA-1")), "its report could not be read on head"},
		"empty name":           {report(lock, entry("", "1", "GHSA-1")), "its report could not be read on head"},
		"ID with a space":      {report(lock, entry("a", "1", "GHSA 1")), "its report could not be read on head"},
		"long version":         {report(lock, entry("a", strings.Repeat("1", maxNameBytes+1), "GHSA-1")), "its report could not be read on head"},
		"fixed is not a text":  {report(lock, `{"package":{"name":"a","version":"1","ecosystem":"npm"},"vulnerabilities":[{"id":"GHSA-1","affected":[{"package":{"name":"a","ecosystem":"npm"},"ranges":[{"type":"SEMVER","events":[{"fixed":2}]}]}]}]}`), "its report could not be read on head"},
		"too large":            {append(report(lock, entry("a", "1", "GHSA-1")), make([]byte, maxAdvisoryOutputBytes)...), "its report could not be read on head"},
		"too many":             {report(lock, many...), fmt.Sprintf("it reported more than %d advisories on head", maxRunResults)},
		"advisories, status 0": {report(lock, entry("a", "1", "GHSA-1")), "it exited with status 0 and reported 1 advisories on head"},
	} {
		t.Run(name, func(t *testing.T) {
			status := 1
			if name == "advisories, status 0" {
				status = 0
			}
			result := runAdvisories(t, advisoryHost(t, advisoryDatabase(t, time.Hour, "npm")), checksandbox.Result{Stdout: noAdvisories}, checksandbox.Result{ExitCode: status, Stdout: test.output})
			if result.Ran || result.Reason != test.reason {
				t.Fatalf("result %+v", result)
			}
		})
	}
}

// fakeOSVScanner stands in for osv-scanner inside the real sandbox: it reads
// the database it is given, tries to write beside it and to reach the
// network, and reports no advisory only when the read worked and the rest
// was refused.
func fakeOSVScanner() int {
	folder := os.Getenv("OSV_SCANNER_LOCAL_DB_CACHE_DIRECTORY")
	if _, err := os.ReadFile(AdvisoryDatabaseFile(folder, "npm")); err != nil {
		fmt.Fprintln(os.Stderr, "the database cannot be read:", err)
		return 3
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(AdvisoryDatabaseFile(folder, "npm")), "written"), []byte("x"), 0o644); err == nil {
		fmt.Fprintln(os.Stderr, "the database folder is writable")
		return 4
	}
	if connection, err := net.DialTimeout("tcp", "1.1.1.1:443", 3*time.Second); err == nil {
		connection.Close()
		fmt.Fprintln(os.Stderr, "the network is reachable")
		return 5
	}
	fmt.Print(`{"results":[]}`)
	return 0
}

// The real sandbox runs the scan with the database readable, not writable,
// and without a network.
func TestAdvisorySandboxGrantIsReadOnlyWithoutNetwork(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "bin", "osv-scanner")
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(executable, program); err != nil {
		t.Fatal(err)
	}
	folder := advisoryDatabase(t, time.Hour, "npm")
	machine := host{lookPath: func(string) (string, error) { return program, nil }, getenv: func(string) string { return "" }, homes: []string{t.TempDir()}, advisories: folder}
	files := map[string]string{"package-lock.json": "{}"}
	limits := checksandbox.DefaultLimits()
	limits.Time = time.Minute
	report, err := runWith(context.Background(), Input{BaseTree: writeTree(t, files), HeadTree: writeTree(t, files), Scope: Scope{Changed: []string{"package-lock.json"}}, Limits: limits}, machine)
	if err != nil {
		t.Fatal(err)
	}
	result := report.Results[0]
	if !result.Ran && cannotRunHere(result.Reason) {
		t.Skipf("the check could not run here: %s", result.Reason)
	}
	if !result.Ran || result.Tests != 0 {
		t.Fatalf("result %+v", result)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(AdvisoryDatabaseFile(folder, "npm")), "written")); err == nil {
		t.Fatal("the sandbox wrote into the database folder")
	}
}

func copyFile(from, to string) error {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(target, source); err != nil {
		target.Close()
		return err
	}
	return target.Close()
}
