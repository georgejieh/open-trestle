package reviewcontext

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/repoarch"
	"github.com/georgejieh/open-trestle/repoindex"
	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

func codebaseInput(paths []string, imports []repoindex.ResolvedImport, contents map[string]string) repoarch.Input {
	var files []repoindex.FileEntry
	for _, p := range paths {
		language, _ := syntaxanalysis.LanguageForPath(p)
		status := repoindex.StatusNotAnalysed
		if language != "" {
			status = repoindex.StatusIndexed
		}
		files = append(files, repoindex.FileEntry{Path: p, Object: "0a", Role: repoindex.ClassifyPath(p), Language: language, Status: status})
	}
	data := map[string][]byte{}
	for p, c := range contents {
		data[p] = []byte(c)
	}
	return repoarch.Input{Commit: strings.Repeat("a", 40), Files: files, IndexComplete: true, Contents: data,
		GoModules: []repoindex.GoModule{{Dir: "app", Path: "example.com/app"}, {Dir: "cli", Path: "example.com/cli"}, {Dir: "lib", Path: "example.com/lib"}, {Dir: "tools", Path: "example.com/tools"}},
		Imports: func(visit func(repoindex.ResolvedImport) bool) {
			for _, i := range imports {
				if !visit(i) {
					return
				}
			}
		}}
}

func written(at string, line int, source string, files ...string) repoindex.ResolvedImport {
	return repoindex.ResolvedImport{Path: at, Line: line, Source: syntaxanalysis.NewText(source), Files: files}
}

// codebaseMaps are the base and head of four Go modules and the directory
// group .github, which holds CODEOWNERS and comes first. In the base lib
// imports app and tools imports lib. The head's app/main.go adds imports of
// lib's internal package, of tools and of cli on lines 3 to 5, and on line 6
// an import of cli whose text is empty; its test adds the internal import.
// The head deletes lib/old.go, moves cli/extra.go to cli/moved.go, adds the
// module web, and rewrites CODEOWNERS to name another owner.
func codebaseMaps() (repoarch.Map, repoarch.Map, repoarch.Input) {
	paths := []string{
		".github/CODEOWNERS",
		"app/go.mod", "app/main.go", "app/main_test.go", "app/util/util.go",
		"cli/c.go", "cli/go.mod",
		"lib/go.mod", "lib/internal/secret/secret.go", "lib/lib.go",
		"tools/go.mod", "tools/t.go",
	}
	unchanged := []repoindex.ResolvedImport{
		written("lib/lib.go", 3, "example.com/app/util", "app/util/util.go"),
		written("tools/t.go", 3, "example.com/lib", "lib/lib.go"),
	}
	base := codebaseInput(append(slices.Clone(paths), "cli/extra.go", "lib/old.go"), unchanged, map[string]string{".github/CODEOWNERS": "* @all\n/lib/ @lib\n"})
	head := codebaseInput(append(slices.Clone(paths), "cli/moved.go", "web/app.js", "web/package.json"), append([]repoindex.ResolvedImport{
		written("app/main.go", 3, "example.com/lib/internal/secret", "lib/internal/secret/secret.go"),
		written("app/main.go", 4, "example.com/tools", "tools/t.go"),
		written("app/main.go", 5, "example.com/cli", "cli/c.go"),
		written("app/main.go", 6, "", "cli/c.go"),
		written("app/main_test.go", 3, "example.com/lib/internal/secret", "lib/internal/secret/secret.go"),
	}, unchanged...), map[string]string{".github/CODEOWNERS": "* @intruder\n/app/ @intruder\n"})
	return repoarch.Build(base, repoarch.Limits{}), repoarch.Build(head, repoarch.Limits{}), head
}

func codebaseChanges() []repoindex.Change {
	return []repoindex.Change{
		{Path: "app/main.go", BasePath: "app/main.go", HeadLines: []repoindex.LineRange{{Start: 3, End: 6}}},
		{Path: "app/main_test.go", BasePath: "app/main_test.go", HeadLines: []repoindex.LineRange{{Start: 3, End: 3}}},
		{BasePath: "lib/old.go"},
		{Path: "cli/moved.go", BasePath: "cli/extra.go", HeadLines: []repoindex.LineRange{{Start: 1, End: 1}}},
		{Path: "web/app.js", HeadLines: []repoindex.LineRange{{Start: 1, End: 1}}},
	}
}

func boundaryLines(facts *review.CodebaseFacts) []string {
	out := []string{}
	for _, b := range facts.Change.Boundaries {
		out = append(out, fmt.Sprintf("%s %s:%d %q %d->%d %s", b.Kind, b.Path, b.Line, b.Import, b.From, b.To, b.Rule))
	}
	return out
}

func TestCodebaseFactsOfAChange(t *testing.T) {
	base, head, headInput := codebaseMaps()
	facts := Codebase(base, head, headInput, codebaseChanges())
	roots := []string{}
	for _, m := range facts.Modules {
		roots = append(roots, m.Root)
	}
	if !reflect.DeepEqual(roots, []string{".github", "app", "cli", "lib", "tools"}) || !facts.Complete || !facts.Change.Complete || facts.BaseCommit != base.Commit {
		t.Fatalf("overview = %+v", facts)
	}
	// The owners are those of the base rules: a head CODEOWNERS edit adds
	// none, and changes no file's owners.
	if !reflect.DeepEqual(facts.Owners, []string{"@all", "@lib"}) {
		t.Fatalf("owners = %v", facts.Owners)
	}
	// A deleted file is placed in its base module, a moved one in its head
	// module, and a file of a module the base lacks after the base modules.
	want := []review.CodebaseFile{
		{Path: "app/main.go", Module: 1, Owners: []int{0}},
		{Path: "app/main_test.go", Module: 1, Owners: []int{0}},
		{Path: "lib/old.go", Module: 3, Owners: []int{1}},
		{Path: "cli/moved.go", Module: 2, Owners: []int{0}},
		{Path: "web/app.js", Module: 5, Owners: []int{0}},
	}
	if !reflect.DeepEqual(facts.Change.Files, want) || !reflect.DeepEqual(facts.Change.NewModules, []string{"web"}) || facts.Change.FilesNotListed != 0 {
		t.Fatalf("files = %+v, new modules %v", facts.Change.Files, facts.Change.NewModules)
	}
	if got, want := boundaryLines(facts), []string{
		`violates_rule app/main.go:3 "example.com/lib/internal/secret" 1->3 go_internal`,
		`violates_rule app/main_test.go:3 "example.com/lib/internal/secret" 1->3 go_internal`,
		`creates_cycle app/main.go:4 "example.com/tools" 1->4 `,
		`reverses_direction app/main.go:3 "example.com/lib/internal/secret" 1->3 `,
		`new_module_edge app/main.go:5 "example.com/cli" 1->2 `,
		`new_module_edge app/main.go:6 "" 1->2 `,
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("boundaries:\n%s", strings.Join(got, "\n"))
	}
	// Every kind passes the review's checks; the import with empty text is
	// skipped there and counted.
	codebase := review.NewContextCodebase(facts, review.DefaultContextBudget().CodebaseBytes())
	a := codebase.Account()
	if !a.Included || a.Boundaries != 5 || a.BoundariesOmitted != 1 || !a.Inconsistent || a.Files != 5 || a.Modules != 5 {
		t.Fatalf("account = %+v", a)
	}
}

// Changed files past the review's bound are counted without being placed.
func TestCodebaseCountsTheFilesItDoesNotPlace(t *testing.T) {
	base, head, headInput := codebaseMaps()
	var changes []repoindex.Change
	for i := 0; i < review.MaxCodebaseFiles+2; i++ {
		changes = append(changes, repoindex.Change{Path: fmt.Sprintf("app/f%d.go", i), HeadLines: []repoindex.LineRange{{Start: 1, End: 1}}})
	}
	facts := Codebase(base, head, headInput, changes)
	if len(facts.Change.Files) != review.MaxCodebaseFiles || facts.Change.FilesNotListed != 2 {
		t.Fatalf("%d files listed, %d not", len(facts.Change.Files), facts.Change.FilesNotListed)
	}
}

// The lines of an approximate diff are wider than the change, so the imports
// on them are not taken as added: the file counts as not examined and the
// change as incomplete.
func TestCodebaseDoesNotExamineAnApproximateDiff(t *testing.T) {
	base, head, headInput := codebaseMaps()
	changes := codebaseChanges()
	changes[0].Approximation = repoindex.ApproximationDiffBudget
	facts := Codebase(base, head, headInput, changes)
	if facts.Change.Complete || facts.Change.FilesNotExamined != 1 || len(facts.Change.Files) != 5 {
		t.Fatalf("change = %+v", facts.Change)
	}
	if got := boundaryLines(facts); !reflect.DeepEqual(got, []string{`violates_rule app/main_test.go:3 "example.com/lib/internal/secret" 1->3 go_internal`}) {
		t.Fatalf("boundaries: %v", got)
	}
	if a := review.NewContextCodebase(facts, review.DefaultContextBudget().CodebaseBytes()).Account(); !a.Included || a.Complete {
		t.Fatalf("account = %+v", a)
	}
}

// The review checks the facts against closed sets of its own; these are the
// names the index gives, so a name added to one and not the other fails here.
func TestCodebaseNamesAreThoseTheReviewAccepts(t *testing.T) {
	index := []string{repoarch.EvidenceViolatesRule, repoarch.EvidenceCreatesCycle, repoarch.EvidenceReversesDirection, repoarch.EvidenceNewModuleEdge}
	if !reflect.DeepEqual(index, []string{review.CodebaseViolatesRule, review.CodebaseCreatesCycle, review.CodebaseReversesDirection, review.CodebaseNewModuleEdge}) {
		t.Fatalf("the index names kinds %v", index)
	}
	accepted := func(name string, mutate func(*review.CodebaseFacts)) {
		t.Helper()
		base, head, headInput := codebaseMaps()
		facts := Codebase(base, head, headInput, codebaseChanges()[:1])
		facts.Change.Boundaries = facts.Change.Boundaries[:1]
		mutate(facts)
		if a := review.NewContextCodebase(facts, review.DefaultContextBudget().CodebaseBytes()).Account(); !a.Included || a.Inconsistent {
			t.Errorf("%s: %+v", name, a)
		}
	}
	for _, language := range append(syntaxanalysis.LaunchLanguages(), syntaxanalysis.LanguageTSX) {
		accepted(string(language), func(f *review.CodebaseFacts) { f.Modules[1].Languages = []string{string(language)} })
	}
	for _, rule := range []string{repoarch.RuleGoInternal, repoarch.RuleJavaModuleExports} {
		accepted(rule, func(f *review.CodebaseFacts) { f.Rules, f.Change.Boundaries[0].Rule = []string{rule}, rule })
	}
	reasons := []string{repoarch.ReasonIndex, repoarch.ReasonModules, repoarch.ReasonPackages, repoarch.ReasonEdges, repoarch.ReasonCycles, repoarch.ReasonAreas,
		repoarch.ReasonOwnerRules, repoarch.ReasonIgnoreRules, repoarch.ReasonPatternWork, repoarch.ReasonOwnersFile, repoarch.ReasonIgnoreFile,
		repoarch.ReasonOwnersPattern, repoarch.ReasonIgnorePattern, repoarch.ReasonBreaches, repoarch.ReasonModuleInfo}
	slices.Sort(reasons)
	accepted("every reason a map is incomplete", func(f *review.CodebaseFacts) { f.Complete, f.Incomplete = false, reasons })
}
