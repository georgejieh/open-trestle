package repoarch

import (
	"fmt"
	"slices"
	"testing"

	"github.com/georgejieh/open-trestle/repoindex"
	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

func written(at string, line int, source string, files ...string) repoindex.ResolvedImport {
	return repoindex.ResolvedImport{Path: at, Line: line, Source: syntaxanalysis.NewText(source), Files: files}
}

// changeInputs are the base and head of four Go modules. In the base lib
// imports app and tools imports lib; the head's app/main.go adds imports of
// lib's internal package, of tools and of cli on lines 3 to 5, and its test
// adds the internal import on line 3.
func changeInputs() (Input, Input) {
	paths := []string{
		".github/CODEOWNERS",
		"app/go.mod", "app/main.go", "app/main_test.go", "app/util/util.go",
		"cli/c.go", "cli/go.mod",
		"lib/go.mod", "lib/internal/secret/secret.go", "lib/lib.go",
		"tools/go.mod", "tools/t.go",
	}
	owners := map[string]string{".github/CODEOWNERS": "* @all\n/lib/ @lib\n"}
	unchanged := []repoindex.ResolvedImport{
		written("lib/lib.go", 3, "example.com/app/util", "app/util/util.go"),
		written("tools/t.go", 3, "example.com/lib", "lib/lib.go"),
	}
	modules := []repoindex.GoModule{{Dir: "app", Path: "example.com/app"}, {Dir: "cli", Path: "example.com/cli"}, {Dir: "lib", Path: "example.com/lib"}, {Dir: "tools", Path: "example.com/tools"}}
	base := newInput(paths, unchanged, owners)
	head := newInput(paths, append([]repoindex.ResolvedImport{
		written("app/main.go", 3, "example.com/lib/internal/secret", "lib/internal/secret/secret.go"),
		written("app/main.go", 4, "example.com/tools", "tools/t.go"),
		written("app/main.go", 5, "example.com/cli", "cli/c.go"),
		written("app/main_test.go", 3, "example.com/lib/internal/secret", "lib/internal/secret/secret.go"),
	}, unchanged...), owners)
	base.GoModules, head.GoModules = modules, modules
	return base, head
}

func addedLines(path string, line int) bool {
	return path == "app/main.go" && line >= 3 && line <= 5 || path == "app/main_test.go" && line == 3
}

func evidenceLines(evidence []BoundaryEvidence) []string {
	out := []string{}
	for _, e := range evidence {
		out = append(out, fmt.Sprintf("%s %s:%d %s %s->%s %s", e.Kind, e.At.Path, e.At.Line, e.Import.Untrusted(), e.From, e.To, e.Rule))
	}
	return out
}

func TestAddedBoundariesClassifiesTheImportsAChangeAdds(t *testing.T) {
	baseInput, headInput := changeInputs()
	base, head := Build(baseInput, Limits{}), Build(headInput, Limits{})
	evidence, omitted := AddedBoundaries(base, head, headInput, addedLines, 10)
	assertLines(t, evidenceLines(evidence), []string{
		"violates_rule app/main.go:3 example.com/lib/internal/secret app->lib go_internal",
		"violates_rule app/main_test.go:3 example.com/lib/internal/secret app->lib go_internal",
		"creates_cycle app/main.go:4 example.com/tools app->tools ",
		"reverses_direction app/main.go:3 example.com/lib/internal/secret app->lib ",
		"new_module_edge app/main.go:5 example.com/cli app->cli ",
	})
	if omitted != 0 {
		t.Fatalf("omitted %d", omitted)
	}
	// The cap keeps the rule violations, which come first.
	if evidence, omitted := AddedBoundaries(base, head, headInput, addedLines, 2); omitted != 3 || evidence[0].Kind != EvidenceViolatesRule || evidence[1].Kind != EvidenceViolatesRule {
		t.Fatalf("limit 2: %v, %d omitted", evidenceLines(evidence), omitted)
	}
	// The base against itself adds nothing.
	if evidence, _ := AddedBoundaries(base, base, baseInput, func(string, int) bool { return true }, 10); len(evidence) != 0 {
		t.Fatalf("an unchanged commit gave evidence: %v", evidenceLines(evidence))
	}
	if !slices.Equal(head.Rules, []string{RuleGoInternal}) {
		t.Fatalf("rules = %v", head.Rules)
	}
}

// A one-line import group holds a public and an internal import of lib: the
// breach goes to the internal import, wherever it stands on the line.
func TestAddedBoundariesGivesEachImportOnALineItsOwnBreach(t *testing.T) {
	baseInput, headInput := changeInputs()
	public := written("app/main.go", 6, "example.com/lib", "lib/lib.go")
	internal := written("app/main.go", 6, "example.com/lib/internal/secret", "lib/internal/secret/secret.go")
	for _, order := range [][]repoindex.ResolvedImport{{public, internal}, {internal, public}} {
		in := headInput
		in.Imports = func(visit func(repoindex.ResolvedImport) bool) {
			for _, i := range order {
				if !visit(i) {
					return
				}
			}
		}
		base, head := Build(baseInput, Limits{}), Build(in, Limits{})
		evidence, _ := AddedBoundaries(base, head, in, func(path string, line int) bool { return path == "app/main.go" && line == 6 }, 10)
		var rules []string
		for _, e := range evidence {
			if e.Kind == EvidenceViolatesRule {
				rules = append(rules, e.Import.Untrusted())
			}
		}
		if !slices.Equal(rules, []string{"example.com/lib/internal/secret"}) {
			t.Fatalf("rule evidence on the line = %v, from %v", rules, evidenceLines(evidence))
		}
	}
}

func TestModuleOfAndOwnersOf(t *testing.T) {
	_, headInput := changeInputs()
	head := Build(headInput, Limits{})
	for file, want := range map[string]string{"app/main.go": "app", "app/util/util.go": "app", "lib/internal/secret/secret.go": "lib", "cli/c.go": "cli", "nowhere/x.go": ""} {
		if got, ok := head.ModuleOf(file); got != want || ok != (want != "") {
			t.Errorf("ModuleOf(%s) = %q, %t", file, got, ok)
		}
	}
	if got := texts(head.Owners.Of("lib/lib.go")); got != "@lib" {
		t.Errorf("owners of lib/lib.go = %s", got)
	}
	if got := texts(head.Owners.Of("app/main.go")); got != "@all" {
		t.Errorf("owners of app/main.go = %s", got)
	}
	nested := Build(newInput([]string{"go.mod", "main.go", "web/package.json", "web/app.js", "vendor/dep/dep.go"}, nil, nil), Limits{})
	for file, want := range map[string]string{"main.go": ".", "web/app.js": "web", "docs/x.md": ".", "vendor/dep/dep.go": ""} {
		if got, ok := nested.ModuleOf(file); got != want || ok != (want != "") {
			t.Errorf("nested ModuleOf(%s) = %q, %t", file, got, ok)
		}
	}
}
