package syntaxanalysis_test

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// entryCellProblems lists the cells of an entry point table that are
// missing, empty, or both list frameworks and say there are none, and any
// framework token that is empty or repeated in its cell.
func entryCellProblems(table map[syntaxanalysis.Language]map[syntaxanalysis.EntryKind]syntaxanalysis.EntrySupport) []string {
	var problems []string
	for _, language := range syntaxanalysis.LaunchLanguages() {
		for _, kind := range syntaxanalysis.EntryKinds() {
			cell, ok := table[language][kind]
			switch {
			case !ok:
				problems = append(problems, fmt.Sprintf("%s %s has no cell", language, kind))
			case len(cell.Frameworks) == 0 && cell.None == "":
				problems = append(problems, fmt.Sprintf("%s %s is empty", language, kind))
			case len(cell.Frameworks) > 0 && cell.None != "":
				problems = append(problems, fmt.Sprintf("%s %s lists frameworks and none", language, kind))
			}
			for i, framework := range cell.Frameworks {
				if framework == "" || slices.Index(cell.Frameworks, framework) != i {
					problems = append(problems, fmt.Sprintf("%s %s has framework %q twice or empty", language, kind, framework))
				}
			}
		}
	}
	return problems
}

func TestEntryPointTableHasNoEmptyCell(t *testing.T) {
	table := syntaxanalysis.EntryPointTable()
	if problems := entryCellProblems(table); len(problems) > 0 {
		t.Fatalf("entry point table: %v", problems)
	}
	table[syntaxanalysis.LanguageRust][syntaxanalysis.EntryUI] = syntaxanalysis.EntrySupport{}
	if problems := entryCellProblems(table); len(problems) != 1 {
		t.Fatalf("an empty cell gave %v", problems)
	}
	delete(table[syntaxanalysis.LanguageGo], syntaxanalysis.EntryProgramMain)
	if problems := entryCellProblems(table); len(problems) != 2 {
		t.Fatalf("a missing cell gave %v", problems)
	}
	if fresh := syntaxanalysis.EntryPointTable(); len(fresh[syntaxanalysis.LanguageGo]) != len(syntaxanalysis.EntryKinds()) {
		t.Fatal("EntryPointTable returned the table itself, not a copy")
	}
}

// probeEntryPoints analyzes each source file under
// testdata/langparity/<language>/entry and compares its entry points with
// the <stem>.entries file next to it. Every framework the entry point table
// declares for the language must appear in one of them.
func probeEntryPoints(t *testing.T, c *parityCase) {
	root := filepath.Join("testdata", "langparity", string(c.language))
	files, err := os.ReadDir(filepath.Join(root, "entry"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, file := range files {
		name := "entry/" + file.Name()
		language, ok := syntaxanalysis.LanguageForPath(name)
		if !ok {
			continue
		}
		source, err := syntaxanalysis.NewSource(name, language, c.read(t, root, name))
		if err != nil {
			t.Fatal(err)
		}
		analysis, err := parityAnalyzer(t).Analyze(context.Background(), source)
		if err != nil {
			t.Fatal(err)
		}
		if !analysis.Complete() {
			t.Errorf("%s: gaps %+v", name, analysis.Gaps)
		}
		want := string(c.read(t, root, strings.TrimSuffix(name, path.Ext(name))+".entries"))
		if got := renderEntries(analysis); got != want {
			t.Errorf("%s entry points:\n%s\nwant:\n%s", name, got, want)
		}
		for _, e := range analysis.EntryPoints {
			seen[string(e.Kind)+" "+e.Framework] = true
		}
	}
	for kind, cell := range syntaxanalysis.EntryPointTable()[c.language] {
		for _, framework := range cell.Frameworks {
			if !seen[string(kind)+" "+framework] {
				t.Errorf("no fixture records a %s of %s", kind, framework)
			}
		}
	}
}

// renderEntries prints one entry point per line: its line, kind and
// framework, then its method, its name quoted or dynamic, and the qualified
// name of its enclosing definition.
func renderEntries(a syntaxanalysis.FileAnalysis) string {
	var b strings.Builder
	for _, e := range a.EntryPoints {
		fmt.Fprintf(&b, "%d %s %s", e.Range.Start.Line, e.Kind, e.Framework)
		if !e.Method.Empty() {
			b.WriteString(" " + e.Method.Untrusted())
		}
		if !e.Name.Empty() {
			b.WriteString(" " + strconv.Quote(e.Name.Untrusted()))
		}
		if e.Dynamic {
			b.WriteString(" dynamic")
		}
		if e.Enclosing >= 0 {
			b.WriteString(" in " + strconv.Quote(a.QualifiedName(e.Enclosing).Untrusted()))
		}
		b.WriteString("\n")
	}
	return b.String()
}
