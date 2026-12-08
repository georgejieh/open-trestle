package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// codebaseObject returns the codebase object of a model request payload.
func codebaseObject(t *testing.T, payload []byte) json.RawMessage {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil || fields["codebase"] == nil {
		t.Fatalf("the request carries no codebase object: %v", err)
	}
	return fields["codebase"]
}

// A review of a change that adds, in one Go module, an import of another
// module's internal package carries the boundary evidence, and the main
// function it changes as a touched feature, to the finder and to the
// checker, which see the same facts.
func TestReviewCarriesTheBoundaryEvidenceOfAnAddedImport(t *testing.T) {
	f := newCheckoutModelFixture(t, localModelFixtureOptions{})
	checkout := f.args[slices.Index(f.args, "--checkout")+1]
	git := func(args ...string) { checkoutGit(t, checkout, args...) }
	write := func(name, content string) {
		path := filepath.Join(checkout, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("checkout", "-q", "-B", "modules-base", "refs/heads/base")
	write("app/go.mod", "module example.com/app\n")
	write("app/main.go", "package main\n\nfunc main() {}\n")
	write("lib/go.mod", "module example.com/lib\n")
	write("lib/lib.go", "package lib\n\nfunc Run() {}\n")
	write("lib/internal/secret/secret.go", "package secret\n\nfunc Run() {}\n")
	git("add", "-A")
	git("commit", "-q", "-m", "modules")
	git("checkout", "-q", "-B", "modules-head")
	git("checkout", "refs/heads/review", "--", ".")
	write("app/main.go", "package main\n\nimport \"example.com/lib/internal/secret\"\n\nfunc main() { secret.Run() }\n")
	git("add", "-A")
	git("commit", "-q", "-m", "change")
	f.args = replaceLocalGitChangeValue(replaceLocalGitChangeValue(f.args, "--base", "refs/heads/modules-base"), "--head", "refs/heads/modules-head")

	localModelExecute(t, f, f.args, 4)
	_, generated := f.generation.snapshot()
	_, verified := f.verification.snapshot()
	if len(generated) != 1 || len(verified) != 1 {
		t.Fatalf("%d finder and %d checker requests", len(generated), len(verified))
	}
	finder := codebaseObject(t, generated[0].Payload)
	if checker := codebaseObject(t, verified[0].Payload); !bytes.Equal(finder, checker) {
		t.Fatalf("the checker's codebase facts differ from the finder's:\n%s\n%s", finder, checker)
	}
	var facts struct {
		Overview struct {
			Modules []struct {
				ID   string `json:"id"`
				Root string `json:"root"`
			} `json:"modules"`
			Rules []string `json:"rules"`
		} `json:"overview"`
		Change struct {
			Files []struct {
				Path   string `json:"path"`
				Module string `json:"module"`
			} `json:"files"`
			Boundaries []struct {
				Path   string `json:"path"`
				Line   int    `json:"line"`
				Import string `json:"import"`
				From   string `json:"from"`
				To     string `json:"to"`
				Kind   string `json:"kind"`
				Rule   string `json:"rule"`
			} `json:"boundaries"`
			Features []struct {
				Change string `json:"change"`
				Kind   string `json:"kind"`
				Path   string `json:"path"`
				Line   int    `json:"line"`
				Module string `json:"module"`
			} `json:"features"`
		} `json:"change"`
	}
	if err := json.Unmarshal(finder, &facts); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, m := range facts.Overview.Modules {
		ids[m.Root] = m.ID
	}
	if ids["app"] == "" || ids["lib"] == "" || !slices.Contains(facts.Overview.Rules, "go_internal") {
		t.Fatalf("overview = %s", finder)
	}
	placed := false
	for _, file := range facts.Change.Files {
		placed = placed || file.Path == "app/main.go" && file.Module == ids["app"]
	}
	if !placed {
		t.Fatalf("the changed file is not placed in its module: %s", finder)
	}
	found := false
	for _, b := range facts.Change.Boundaries {
		found = found || b.Path == "app/main.go" && b.Line == 3 && b.Import == "example.com/lib/internal/secret" && b.From == ids["app"] && b.To == ids["lib"] && b.Kind == "violates_rule" && b.Rule == "go_internal"
	}
	if !found {
		t.Fatalf("the internal import is not boundary evidence: %s", finder)
	}
	touched := false
	for _, f := range facts.Change.Features {
		touched = touched || f.Change == "changed" && f.Kind == "program_main" && f.Path == "app/main.go" && f.Line == 5 && f.Module == ids["app"]
	}
	if !touched {
		t.Fatalf("the changed main function is not a touched feature: %s", finder)
	}
}
