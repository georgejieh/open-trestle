package repoarch

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/repoindex"
	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// newInput is a commit of paths whose roles and languages follow the path
// rules of the index, with its imports and the contents of the files Build
// reads.
func newInput(paths []string, imports []repoindex.ResolvedImport, contents map[string]string) Input {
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
	return Input{Commit: strings.Repeat("a", 40), Files: files, IndexComplete: true, Contents: data,
		Imports: func(visit func(repoindex.ResolvedImport) bool) {
			for _, i := range imports {
				if !visit(i) {
					return
				}
			}
		}}
}

func imp(at string, line int, files ...string) repoindex.ResolvedImport {
	return repoindex.ResolvedImport{Path: at, Line: line, Files: files}
}

// summary is a map as lines that a test can compare.
func summary(m Map) []string {
	var out []string
	edge := func(prefix string, e Edge) string {
		return fmt.Sprintf("%s %s -> %s %d %s:%d", prefix, e.From, e.To, e.Imports, e.Example.Path, e.Example.Line)
	}
	for _, mod := range m.Modules {
		out = append(out, fmt.Sprintf("module %s %v %v files=%d level=%d unresolved=%d owners=%s", mod.Root, mod.Manifests, mod.Languages, mod.Files, mod.Level, mod.Unresolved, texts(mod.Owners)))
		for _, p := range mod.Packages {
			out = append(out, fmt.Sprintf("  package %s %v files=%d level=%d", p.Path, p.Languages, p.Files, p.Level))
		}
		for _, e := range mod.Edges {
			out = append(out, edge("  edge", e))
		}
		for _, c := range mod.Cycles {
			out = append(out, fmt.Sprintf("  cycle %v", c))
		}
	}
	for _, e := range m.Edges {
		out = append(out, edge("edge", e))
	}
	for _, c := range m.Cycles {
		out = append(out, fmt.Sprintf("cycle %v", c))
	}
	for _, a := range m.Areas {
		out = append(out, fmt.Sprintf("area %s %s %d", a.Kind, a.Path, a.Files))
	}
	return out
}

func texts(values []syntaxanalysis.Text) string {
	out := []string{}
	for _, v := range values {
		out = append(out, v.Untrusted())
	}
	return strings.Join(out, ",")
}

func assertLines(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestModulesFromNestedManifestsAndTopLevelDirectories(t *testing.T) {
	in := newInput([]string{
		"README.md",
		"scripts/build.py", "scripts/lib/helpers.py",
		"service/go.mod", "service/main.go", "service/store/store.go", "service/store/store_test.go",
		"service/tools/go.mod", "service/tools/gen.go",
		"testdata/fixture/go.mod",
		"web/node_modules/left-pad/index.js", "web/package.json", "web/src/app.ts", "web/src/util/format.ts",
	}, []repoindex.ResolvedImport{
		imp("scripts/build.py", 2, "scripts/lib/helpers.py"),
		imp("service/main.go", 3, "service/store/store.go", "service/store/store_test.go"),
		imp("service/main.go", 4),
		imp("service/main.go", 5, "service/tools/gen.go"),
		imp("service/store/store_test.go", 3, "service/main.go"),
		imp("service/store/store_test.go", 4),
		imp("web/src/app.ts", 1, "web/src/util/format.ts"),
		imp("web/src/app.ts", 2, "web/node_modules/left-pad/index.js"),
		imp("web/src/app.ts", 3, "web/src/util/format.ts"),
	}, nil)
	m := Build(in, Limits{})
	assertLines(t, summary(m), []string{
		"module . [] [] files=1 level=0 unresolved=0 owners=",
		"module scripts [] [python] files=2 level=0 unresolved=0 owners=",
		"  package scripts [python] files=1 level=1",
		"  package scripts/lib [python] files=1 level=0",
		"  edge scripts -> scripts/lib 1 scripts/build.py:2",
		"module service [service/go.mod] [go] files=4 level=1 unresolved=1 owners=",
		"  package service [go] files=1 level=1",
		"  package service/store [go] files=2 level=0",
		"  edge service -> service/store 1 service/main.go:3",
		"module service/tools [service/tools/go.mod] [go] files=2 level=0 unresolved=0 owners=",
		"  package service/tools [go] files=1 level=0",
		"module testdata [] [] files=1 level=0 unresolved=0 owners=",
		"module web [web/package.json] [typescript] files=3 level=0 unresolved=0 owners=",
		"  package web/src [typescript] files=1 level=1",
		"  package web/src/util [typescript] files=1 level=0",
		"  edge web/src -> web/src/util 2 web/src/app.ts:1",
		"edge service -> service/tools 1 service/main.go:5",
		"area vendored web/node_modules/ 1",
	})
	if !m.Complete || len(m.Incomplete) != 0 || m.Commit != in.Commit {
		t.Fatalf("complete = %t %v", m.Complete, m.Incomplete)
	}
}

func TestLevelsAndCyclesOfModulesAndPackages(t *testing.T) {
	in := newInput([]string{
		"a/package.json", "a/index.js", "a/lib/x.js",
		"b/package.json", "b/index.js",
		"c/package.json", "c/index.js",
		"d/package.json", "d/index.js",
		"e/package.json", "e/index.js",
	}, []repoindex.ResolvedImport{
		imp("a/index.js", 1, "b/index.js"),
		imp("b/index.js", 1, "c/index.js"),
		imp("c/index.js", 1, "a/index.js"),
		imp("d/index.js", 1, "a/index.js"),
		imp("e/index.js", 1, "d/index.js"),
		imp("a/index.js", 2, "a/lib/x.js"),
		imp("a/lib/x.js", 1, "a/index.js"),
	}, nil)
	m := Build(in, Limits{})
	var levels []string
	for _, mod := range m.Modules {
		levels = append(levels, fmt.Sprintf("%s=%d", mod.Root, mod.Level))
	}
	if want := "[a=0 b=0 c=0 d=1 e=2]"; fmt.Sprint(levels) != want {
		t.Fatalf("levels = %v, want %s", levels, want)
	}
	if fmt.Sprint(m.Cycles) != "[[a b c]]" {
		t.Fatalf("cycles = %v", m.Cycles)
	}
	if a := m.Modules[0]; fmt.Sprint(a.Cycles) != "[[a a/lib]]" || a.Packages[0].Level != 0 || a.Packages[1].Level != 0 {
		t.Fatalf("module a: %+v", a)
	}
}

func TestLaunchLanguagesGetTheSameModulesAndEdges(t *testing.T) {
	for _, test := range []struct {
		language           syntaxanalysis.Language
		manifest, from, to string
	}{
		{syntaxanalysis.LanguageC, "CMakeLists.txt", "src/greet.c", "src/text/text.h"},
		{syntaxanalysis.LanguageCPP, "vcpkg.json", "src/greet.cpp", "src/text/text.hpp"},
		{syntaxanalysis.LanguageCSharp, "src/Greeting/Greeting.csproj", "src/Greeting/Greeter.cs", "src/Greeting/Text/TextTools.cs"},
		{syntaxanalysis.LanguageGo, "go.mod", "greet.go", "text/text.go"},
		{syntaxanalysis.LanguageHTML, "", "site/index.html", "site/pages/about.html"},
		{syntaxanalysis.LanguageJava, "pom.xml", "src/main/java/greet/Greeter.java", "src/main/java/greet/text/Text.java"},
		{syntaxanalysis.LanguageJavaScript, "package.json", "src/greet.js", "src/text/text.js"},
		{syntaxanalysis.LanguagePHP, "composer.json", "src/Greeter.php", "src/Text/Cleaner.php"},
		{syntaxanalysis.LanguagePython, "pyproject.toml", "app.py", "text/clean.py"},
		{syntaxanalysis.LanguageRuby, "greet.gemspec", "lib/greet.rb", "lib/greet/text.rb"},
		{syntaxanalysis.LanguageRust, "Cargo.toml", "src/lib.rs", "src/text/mod.rs"},
		{syntaxanalysis.LanguageSwift, "Package.swift", "Sources/Greet/Greeter.swift", "Sources/Greet/Text/Text.swift"},
		{syntaxanalysis.LanguageTypeScript, "package.json", "src/greet.ts", "src/text/text.ts"},
	} {
		t.Run(string(test.language), func(t *testing.T) {
			paths := []string{test.from, test.to}
			// A language without a manifest groups by top-level directory.
			root, _, _ := strings.Cut(test.from, "/")
			manifests := "[]"
			if test.manifest != "" {
				paths = append(paths, test.manifest)
				root, manifests = path.Dir(test.manifest), "["+test.manifest+"]"
			}
			m := Build(newInput(paths, []repoindex.ResolvedImport{imp(test.from, 1, test.to)}, nil), Limits{})
			from, to := path.Dir(test.from), path.Dir(test.to)
			assertLines(t, summary(m), []string{
				fmt.Sprintf("module %s %s [%s] files=%d level=0 unresolved=0 owners=", root, manifests, test.language, len(paths)),
				fmt.Sprintf("  package %s [%s] files=1 level=1", from, test.language),
				fmt.Sprintf("  package %s [%s] files=1 level=0", to, test.language),
				fmt.Sprintf("  edge %s -> %s 1 %s:1", from, to, test.from),
			})
		})
	}
}

func TestAreasGroupGeneratedVendoredAndIgnoredFiles(t *testing.T) {
	in := newInput([]string{
		".trestle/ignore",
		"docs/new.md", "docs/old/a.md", "docs/old/b/c.md",
		"gen/api.pb.go", "gen/types.pb.go",
		"pkg/x.go", "pkg/x.pb.go",
		"vendor/a/a.go", "vendor/b/b.go",
	}, nil, map[string]string{".trestle/ignore": "docs/old/\n"})
	m := Build(in, Limits{})
	var areas, roots []string
	for _, a := range m.Areas {
		areas = append(areas, fmt.Sprintf("%s %s %d", a.Kind, a.Path, a.Files))
	}
	for _, mod := range m.Modules {
		roots = append(roots, fmt.Sprintf("%s=%d", mod.Root, mod.Files))
	}
	assertLines(t, areas, []string{"generated gen/ 2", "generated pkg/x.pb.go 1", "ignored docs/old/ 2", "vendored vendor/ 2"})
	assertLines(t, roots, []string{".trestle=1", "docs=1", "gen=2", "pkg=2"})
}

func TestOwnersComeFromTheFirstFileGitHubReads(t *testing.T) {
	entries := func(paths ...string) []repoindex.FileEntry { return newInput(paths, nil, nil).Files }
	for _, test := range []struct {
		paths []string
		want  string
	}{
		{[]string{"CODEOWNERS", "docs/CODEOWNERS", ".github/CODEOWNERS"}, ".github/CODEOWNERS"},
		{[]string{"docs/CODEOWNERS", "CODEOWNERS"}, "CODEOWNERS"},
		{[]string{"docs/CODEOWNERS"}, "docs/CODEOWNERS"},
		{[]string{"src/CODEOWNERS"}, ""},
	} {
		got := ContentPaths(entries(test.paths...))
		if want := []string{test.want}; test.want == "" && len(got) != 0 || test.want != "" && !slices.Equal(got, want) {
			t.Errorf("%v: read %v, want %s", test.paths, got, test.want)
		}
	}
	link := newInput([]string{"CODEOWNERS"}, nil, nil).Files
	link[0].Status = repoindex.StatusSymlink
	if got := ContentPaths(link); len(got) != 0 {
		t.Errorf("a symbolic link was read: %v", got)
	}
}

func TestLastMatchingOwnerRuleWins(t *testing.T) {
	rules, skipped, cut := parseOwners([]byte(strings.Join([]string{
		"# owners",
		"*            @org/all",
		"/docs/       @org/docs",
		"*.go         @gophers   # inline comment",
		"pkg/legacy/",
		"docs/*       @flat",
		"!negated     @nobody",
		"\x1b[31m     @esc\r",
	}, "\n")), 10)
	if !skipped || cut || len(rules) != 5 {
		t.Fatalf("rules = %d, skipped = %t, cut = %t", len(rules), skipped, cut)
	}
	if rules[1].Line != 3 || rules[1].Pattern.Untrusted() != "/docs/" {
		t.Fatalf("rule = %+v", rules[1])
	}
	for _, test := range []struct{ path, want string }{
		{"README.md", "@org/all"},
		{"main.go", "@gophers"},
		{"docs/a.md", "@flat"},
		{"docs/deep/b.md", "@org/docs"},
		{"pkg/legacy/x.go", ""},
		{"pkg/new/y.go", "@gophers"},
	} {
		if got := texts(ownersOf(rules, test.path, &work{left: 1000})); got != test.want {
			t.Errorf("%s: owners %q, want %q", test.path, got, test.want)
		}
	}
}

func TestModuleOwnersAreTheOwnersOfItsFiles(t *testing.T) {
	in := newInput([]string{".github/CODEOWNERS", "api/go.mod", "api/a.go", "api/docs/x.md", "web/package.json"},
		nil, map[string]string{".github/CODEOWNERS": "* @all\napi/ @api\n*.md @writers\n"})
	m := Build(in, Limits{})
	var got []string
	for _, mod := range m.Modules {
		got = append(got, mod.Root+" "+texts(mod.Owners))
	}
	assertLines(t, got, []string{".github @all", "api @api,@writers", "web @all"})
	if m.Owners.File != ".github/CODEOWNERS" || len(m.Owners.Rules) != 3 || !m.Complete {
		t.Fatalf("owners = %+v, complete = %t", m.Owners, m.Complete)
	}
}

func TestIgnorePatterns(t *testing.T) {
	file, skipped, cut := parseIgnore([]byte(strings.Join([]string{
		"# comment",
		"",
		"build/",
		"/out",
		"*.log",
		"!keep.log",
		"docs/**/draft.md",
		"tmp/**",
		"generated/",
		"!generated/keep.txt",
		"data/*",
		"!data/keep",
		`\#hash`,
		"[!a]x.txt",
		`space\ `,
		"trailing   ",
		"a/**/b/**/c/**",
		"[",
	}, "\n")), 100, &work{left: 1 << 20})
	if !skipped || cut {
		t.Fatalf("skipped = %t, cut = %t", skipped, cut)
	}
	for _, test := range []struct {
		path    string
		ignored bool
	}{
		{"build/x.o", true}, {"src/build/y.go", true}, {"build", false},
		{"out/a.txt", true}, {"src/out/a.txt", false},
		{"a.log", true}, {"x/y/b.log", true}, {"keep.log", false}, {"x/keep.log", false},
		{"docs/draft.md", true}, {"docs/a/b/draft.md", true}, {"docs/a/other.md", false},
		{"tmp/a/b", true}, {"tmp", false},
		{"generated/keep.txt", true},
		{"data/keep", false}, {"data/other", true}, {"data/sub/file", true},
		{"#hash", true},
		{"bx.txt", true}, {"ax.txt", false},
		{"space ", true}, {"space", false},
		{"trailing", true},
		{"main.go", false},
	} {
		if got := file.ignored(test.path); got != test.ignored {
			t.Errorf("%s: ignored = %t, want %t", test.path, got, test.ignored)
		}
	}
	var none *ignoreFile
	if none.ignored("a") {
		t.Error("no ignore file removed a path")
	}
}

func TestEachLimitMakesTheMapIncomplete(t *testing.T) {
	paths := []string{
		".github/CODEOWNERS", ".trestle/ignore",
		"a/package.json", "a/index.js", "a/lib/x.js",
		"b/package.json", "b/index.js",
		"gen/a.pb.go", "vendor/v.go",
	}
	imports := []repoindex.ResolvedImport{
		imp("a/index.js", 1, "b/index.js"), imp("b/index.js", 1, "a/index.js"),
		imp("a/index.js", 2, "a/lib/x.js"), imp("a/lib/x.js", 1, "a/index.js"),
	}
	contents := map[string]string{".github/CODEOWNERS": "* @x\n/a/ @y\n", ".trestle/ignore": "*.tmp\n*.bak\n"}
	if m := Build(newInput(paths, imports, contents), Limits{}); !m.Complete || len(m.Incomplete) != 0 || len(m.Edges) != 2 || len(m.Modules[2].Edges) != 2 {
		t.Fatalf("the full map: complete = %t %v\n%s", m.Complete, m.Incomplete, strings.Join(summary(m), "\n"))
	}
	for _, test := range []struct {
		reason string
		limits Limits
		change func(*Input)
	}{
		{ReasonIndex, Limits{}, func(in *Input) { in.IndexComplete = false }},
		{ReasonModules, Limits{MaxModules: 1}, nil},
		{ReasonPackages, Limits{MaxPackages: 1}, nil},
		{ReasonEdges, Limits{MaxEdges: 1}, nil},
		{ReasonCycles, Limits{MaxCycles: 1}, nil},
		{ReasonAreas, Limits{MaxAreas: 1}, nil},
		{ReasonOwnerRules, Limits{MaxOwnerRules: 1}, nil},
		{ReasonIgnoreRules, Limits{MaxIgnoreRules: 1}, nil},
		{ReasonPatternWork, Limits{MaxPatternWork: 1}, nil},
		{ReasonOwnersFile, Limits{MaxFileBytes: 4}, nil},
		{ReasonIgnoreFile, Limits{MaxFileBytes: 4}, nil},
		{ReasonOwnersFile, Limits{}, func(in *Input) { delete(in.Contents, ".github/CODEOWNERS") }},
		{ReasonOwnersPattern, Limits{}, func(in *Input) { in.Contents[".github/CODEOWNERS"] = []byte("!x @y\n") }},
		{ReasonIgnorePattern, Limits{}, func(in *Input) { in.Contents[".trestle/ignore"] = []byte("[\n") }},
	} {
		in := newInput(paths, imports, contents)
		if test.change != nil {
			test.change(&in)
		}
		if m := Build(in, test.limits); m.Complete || !slices.Contains(m.Incomplete, test.reason) {
			t.Errorf("%s: complete = %t, reasons %v", test.reason, m.Complete, m.Incomplete)
		}
	}
}

func TestALargeTreeStaysWithinTheLimits(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a map of 65,536 files")
	}
	var paths []string
	for module := range 256 {
		paths = append(paths, fmt.Sprintf("m%03d/package.json", module))
		for file := range 255 {
			paths = append(paths, fmt.Sprintf("m%03d/p%02d/f%03d.js", module, file%16, file))
		}
	}
	rules := []string{}
	for i := range 20 {
		rules = append(rules, fmt.Sprintf("/m%03d/ @team%d", i, i))
	}
	in := newInput(append(paths, "CODEOWNERS"), nil, map[string]string{"CODEOWNERS": strings.Join(rules, "\n")})
	m := Build(in, Limits{})
	if !m.Complete || len(m.Modules) != 257 || len(m.Modules[1].Packages) != 16 || texts(m.Modules[1].Owners) != "@team0" {
		t.Fatalf("complete = %t %v, %d modules", m.Complete, m.Incomplete, len(m.Modules))
	}
}
