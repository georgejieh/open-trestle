package repochecks

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/checksandbox"
)

// runChange runs the checks of a change from base to head with a runner
// that fails the test if anything runs.
func runChange(t *testing.T, base, head map[string]string, changed []string) Report {
	t.Helper()
	runner := func(context.Context, checksandbox.Spec) (checksandbox.Result, error) {
		t.Fatal("a check ran")
		return checksandbox.Result{}, nil
	}
	report, err := runWith(context.Background(), Input{BaseTree: writeTree(t, base), HeadTree: writeTree(t, head), Scope: Scope{Changed: changed},
		Limits: checksandbox.DefaultLimits(), Runner: runner}, fakeHost(t))
	if err != nil {
		t.Fatal(err)
	}
	return report
}

// Removing the test script reports the check it ran as removed, and nothing
// runs on either tree.
func TestRunReportsARemovedTestScript(t *testing.T) {
	report := runChange(t, map[string]string{"package.json": `{"scripts":{"test":"node --test"}}`}, map[string]string{"package.json": `{}`}, []string{"package.json"})
	want := []Result{{Name: "node --test", Stack: "node", Reason: "the change removes this check by editing package.json"}}
	if !slices.EqualFunc(report.Results, want, func(a, b Result) bool {
		return a.Name == b.Name && a.Stack == b.Stack && a.Ran == b.Ran && a.Reason == b.Reason
	}) {
		t.Fatalf("results %+v", report.Results)
	}
	if got := report.Summary(); got != "ran 0 of 1 checks in the sandbox: 0 regressions, 0 flaky dropped, 1 could not run (node --test: the change removes this check by editing package.json)" {
		t.Fatalf("summary %q", got)
	}
}

// Every stack reports a check whose detection source the change removes or
// edits away. The dependency advisory check reads a deleted go.mod as a
// changed lock file and is left out.
func TestRunReportsRemovedChecksOfEachStack(t *testing.T) {
	for _, test := range []struct {
		name       string
		base, head map[string]string
		changed    []string
		want       map[string]string
	}{
		{name: "go module", base: map[string]string{"go.mod": "module m\n", "a/a.go": "package a"}, head: map[string]string{"a/a.go": "package a"}, changed: []string{"go.mod"},
			want: map[string]string{"go test ./...": "the change removes this check by deleting go.mod", "go vet ./...": "the change removes this check by deleting go.mod"}},
		{name: "rust crate", base: map[string]string{"Cargo.toml": "[package]\n", "clippy.toml": "", "src/lib.rs": ""}, head: map[string]string{"clippy.toml": "", "src/lib.rs": ""}, changed: []string{"Cargo.toml"},
			want: map[string]string{"cargo test": "the change removes this check by deleting Cargo.toml", "cargo clippy": "the change removes this check by deleting Cargo.toml"}},
		{name: "eslint configuration", base: map[string]string{"eslint.config.js": "", "src/a.js": ""}, head: map[string]string{"src/a.js": ""}, changed: []string{"eslint.config.js"},
			want: map[string]string{"eslint": "the change removes this check by deleting eslint.config.js"}},
		{name: "ruff in pyproject.toml", base: map[string]string{"pyproject.toml": "[tool.ruff]\n", "pkg/a.py": ""}, head: map[string]string{"pyproject.toml": "", "pkg/a.py": ""}, changed: []string{"pyproject.toml"},
			want: map[string]string{"ruff check": "the change removes this check by editing pyproject.toml"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			reasons := map[string]string{}
			for _, result := range runChange(t, test.base, test.head, test.changed).Results {
				if result.Stack == AdvisoryStack {
					continue
				}
				if result.Ran {
					t.Fatalf("%s ran", result.Name)
				}
				reasons[result.Name] = result.Reason
			}
			if !maps.Equal(reasons, test.want) {
				t.Fatalf("reasons %q", reasons)
			}
		})
	}
}

// A check that head lacks because the change removed the code it checks,
// not a file it is detected from, is not reported.
func TestRunReportsNoRemovalForAnUnrelatedChange(t *testing.T) {
	for _, test := range []struct {
		name       string
		base, head map[string]string
		changed    []string
	}{
		{name: "deleted go package", base: map[string]string{"go.mod": "module m\n", "a/a.go": "package a", "b/b.go": "package b"},
			head: map[string]string{"go.mod": "module m\n", "b/b.go": "package b"}, changed: []string{"a/a.go"}},
		{name: "shebang removed", base: map[string]string{"bin/run": "#!/bin/sh\necho hi\n"}, head: map[string]string{"bin/run": "echo hi\n"}, changed: []string{"bin/run"}},
		{name: "unrelated file", base: map[string]string{"package.json": `{"scripts":{"test":"node --test"}}`, "README.md": "a"},
			head: map[string]string{"package.json": `{"scripts":{"test":"node --test"}}`, "README.md": "b"}, changed: []string{"README.md"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if report := runChange(t, test.base, test.head, test.changed); len(report.Results) != 0 {
				t.Fatalf("results %+v", report.Results)
			}
		})
	}
}

// A runner replaced by another is reported as removed, and the new one runs
// on both trees.
func TestRunReportsAReplacedRunnerAndRunsItsReplacement(t *testing.T) {
	files := map[string]string{"pytest.ini": "[pytest]\n", "pkg/a.py": "", "tests/test_a.py": ""}
	base := writeTree(t, files)
	delete(files, "pytest.ini")
	head := writeTree(t, files)
	fake := &fakeRunner{base: base, calls: map[string]int{}, answers: func(_ string, _ int, spec checksandbox.Spec) (checksandbox.Result, error) {
		if slices.Contains(spec.Args, "pytest") {
			t.Fatal("the removed pytest check ran")
		}
		return checksandbox.Result{Stderr: []byte("test_a (tests.test_a.A.test_a) ... ok\n")}, nil
	}}
	report, err := runWith(context.Background(), Input{BaseTree: base, HeadTree: head, Scope: Scope{Changed: []string{"pytest.ini"}}, Limits: checksandbox.DefaultLimits(), Runner: fake.run}, fakeHost(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Results) != 2 {
		t.Fatalf("results %+v", report.Results)
	}
	if removed := report.Results[0]; removed.Name != "pytest" || removed.Ran || removed.Reason != "the change removes this check by deleting pytest.ini" {
		t.Fatalf("removed %+v", removed)
	}
	if replacement := report.Results[1]; replacement.Name != "python -m unittest" || !replacement.Ran || len(replacement.Regressions) != 0 {
		t.Fatalf("replacement %+v", replacement)
	}
	for key, count := range fake.calls {
		if !strings.Contains(key, "unittest") || count != 2 {
			t.Fatalf("calls %v", fake.calls)
		}
	}
}
