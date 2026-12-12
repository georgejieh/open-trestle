package repoprofile

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/georgejieh/da-yu/repoindex"
	"github.com/georgejieh/da-yu/syntaxanalysis"
)

func TestNameStyles(t *testing.T) {
	for _, c := range []struct {
		name  string
		kebab bool
		want  string
	}{
		{"x", false, "[snake_case camelCase]"},
		{"x", true, "[snake_case camelCase kebab-case]"},
		{"X", false, "[PascalCase SCREAMING_SNAKE_CASE]"},
		{"run", false, "[snake_case camelCase]"},
		{"parseFile", false, "[camelCase]"},
		{"getHTTPResponse", false, "[camelCase]"},
		{"ParseFile", false, "[PascalCase]"},
		{"HTTPServer", false, "[PascalCase]"},
		{"ID", false, "[PascalCase SCREAMING_SNAKE_CASE]"},
		{"V2", false, "[PascalCase SCREAMING_SNAKE_CASE]"},
		{"max_size", false, "[snake_case]"},
		{"utf8_decode", false, "[snake_case]"},
		{"sha256", false, "[snake_case camelCase]"},
		{"MAX_SIZE", false, "[SCREAMING_SNAKE_CASE]"},
		{"HTTP_2", false, "[SCREAMING_SNAKE_CASE]"},
		{"Max_Size", false, "[other]"},
		{"snake_Case", false, "[other]"},
		{"a__b", false, "[other]"},
		{"2fa", false, "[other]"},
		{"_2fa", false, "[other]"},
		{"_private", false, "[snake_case camelCase]"},
		{"__init__", false, "[snake_case camelCase]"},
		{"__Private", false, "[PascalCase]"},
		{"$name", false, "[snake_case camelCase]"},
		{"@count", false, "[snake_case camelCase]"},
		{"empty?", false, "[snake_case camelCase]"},
		{"save!", false, "[snake_case camelCase]"},
		{"name=", false, "[snake_case camelCase]"},
		{"café_au_lait", false, "[snake_case]"},
		{"Ärger", false, "[PascalCase]"},
		{"ÄRGER", false, "[PascalCase SCREAMING_SNAKE_CASE]"},
		{"名前", false, "[other]"},
		{"a名", false, "[other]"},
		{"main-nav", true, "[kebab-case]"},
		{"x-1", true, "[kebab-case]"},
		{"main-nav", false, "[other]"},
		{"Main-Nav", true, "[other]"},
		{"main_nav-bar", true, "[other]"},
		{"nav-", true, "[other]"},
		{"-nav", true, "[other]"},
		{"a--b", true, "[other]"},
		{"a.b", false, "[other]"},
	} {
		styles, ok := nameStyles(c.name, c.kebab)
		if got := fmt.Sprint(styles); !ok || got != c.want {
			t.Errorf("nameStyles(%q, %t) = %s %t, want %s", c.name, c.kebab, got, ok, c.want)
		}
	}
	for _, name := range []string{"", "_", "__", "$", "_?"} {
		if styles, ok := nameStyles(name, true); ok {
			t.Errorf("nameStyles(%q) = %v, want no style", name, styles)
		}
	}
}

func symbol(at string, line int, kind syntaxanalysis.DefinitionKind, name string) repoindex.Symbol {
	language, _ := syntaxanalysis.LanguageForPath(at)
	return repoindex.Symbol{Path: at, Language: language, Kind: kind, Name: syntaxanalysis.NewText(name),
		NameRange: syntaxanalysis.Range{Start: syntaxanalysis.Position{Line: line}}}
}

// sourceFiles are analysed source files of the paths' languages; a path
// under vendor/ is vendored and one under gen/ generated.
func sourceFiles(paths ...string) []repoindex.FileEntry {
	var files []repoindex.FileEntry
	for _, p := range paths {
		language, _ := syntaxanalysis.LanguageForPath(p)
		role := repoindex.RoleSource
		switch {
		case strings.HasPrefix(p, "vendor/"):
			role = repoindex.RoleVendored
		case strings.HasPrefix(p, "gen/"):
			role = repoindex.RoleGenerated
		case strings.Contains(p, "_test."):
			role = repoindex.RoleTest
		}
		files = append(files, entry(p, role, language))
	}
	return files
}

func each[T any](items []T) func(visit func(T) bool) {
	return func(visit func(T) bool) {
		for _, item := range items {
			if !visit(item) {
				return
			}
		}
	}
}

func namingLines(naming []Naming) []string {
	out := []string{}
	for _, n := range naming {
		out = append(out, fmt.Sprintf("%s %s %s %d/%d %v", n.Language, n.Kind, n.Style, n.Count, n.Of, n.Examples))
	}
	return out
}

func useLines(uses []Use) []string {
	out := []string{}
	for _, u := range uses {
		out = append(out, fmt.Sprintf("%s %s %s %d %v", u.Language, u.Purpose, u.Name, u.Count, u.Examples))
	}
	return out
}

func TestNamingLeadingStyleAndFloor(t *testing.T) {
	files := sourceFiles("app.py", "b.go", "a.ts", "c.tsx", "web.js", "vendor/v.py", "gen/g.py")
	definitions := []repoindex.Symbol{
		symbol("app.py", 1, syntaxanalysis.KindModule, "App"),
		symbol("app.py", 2, syntaxanalysis.KindFunction, "load_file"),
		symbol("app.py", 3, syntaxanalysis.KindFunction, "save_file"),
		symbol("app.py", 4, syntaxanalysis.KindFunction, "run"),
		symbol("app.py", 5, syntaxanalysis.KindFunction, "parseArgs"),
		symbol("app.py", 6, syntaxanalysis.KindFunction, "_helper"),
		symbol("app.py", 7, syntaxanalysis.KindFunction, "_"),
		symbol("app.py", 8, syntaxanalysis.KindConstructor, "__init__"),
		symbol("app.py", 9, syntaxanalysis.KindClass, "Job"),
		symbol("app.py", 10, syntaxanalysis.KindClass, "Queue"),
		symbol("app.py", 11, syntaxanalysis.KindClass, "Worker"),
		symbol("app.py", 12, syntaxanalysis.KindClass, "Pool"),
		symbol("vendor/v.py", 1, syntaxanalysis.KindClass, "Vendored"),
		symbol("gen/g.py", 1, syntaxanalysis.KindClass, "Generated"),
		symbol("b.go", 3, syntaxanalysis.KindFunction, "Run"),
		symbol("b.go", 4, syntaxanalysis.KindFunction, "Stop"),
		symbol("b.go", 5, syntaxanalysis.KindFunction, "main"),
		symbol("b.go", 6, syntaxanalysis.KindFunction, "helper"),
		symbol("b.go", 7, syntaxanalysis.KindFunction, "New"),
		symbol("a.ts", 1, syntaxanalysis.KindFunction, "fetchUser"),
		symbol("a.ts", 2, syntaxanalysis.KindFunction, "saveUser"),
		symbol("a.ts", 3, syntaxanalysis.KindFunction, "render"),
		symbol("c.tsx", 1, syntaxanalysis.KindFunction, "useTheme"),
		symbol("c.tsx", 2, syntaxanalysis.KindFunction, "useStore"),
		symbol("web.js", 1, syntaxanalysis.KindVariable, "a"),
		symbol("web.js", 2, syntaxanalysis.KindVariable, "b"),
		symbol("web.js", 3, syntaxanalysis.KindVariable, "c"),
		symbol("web.js", 4, syntaxanalysis.KindVariable, "d"),
		symbol("web.js", 5, syntaxanalysis.KindVariable, "e"),
		symbol("missing.py", 1, syntaxanalysis.KindFunction, "not_in_files"),
	}
	c := DetectConventions(ConventionInput{Files: files, Definitions: each(definitions)})
	want := []string{
		"go function PascalCase 3/5 [{b.go 3} {b.go 4} {b.go 7}]",
		"javascript variable snake_case 5/5 [{web.js 1} {web.js 2} {web.js 3}]",
		"python function snake_case 4/5 [{app.py 2} {app.py 3} {app.py 4}]",
		"typescript function camelCase 5/5 [{a.ts 1} {a.ts 2} {a.ts 3}]",
	}
	if got := namingLines(c.Naming); !reflect.DeepEqual(got, want) {
		t.Fatalf("naming =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if c.NamingNotListed != 0 {
		t.Fatalf("naming not listed = %d", c.NamingNotListed)
	}
}

func TestLibrariesAndMarkers(t *testing.T) {
	files := sourceFiles("main.go", "main_test.go", "other.go", "app.py", "server.js", "api.ts", "lib.rs", "x.cpp", "page.php", "vendor/x.go")
	imports := []repoindex.ResolvedImport{
		{Path: "main.go", Line: 3, Source: syntaxanalysis.NewText("log/slog")},
		{Path: "main.go", Line: 4, Source: syntaxanalysis.NewText("errors")},
		{Path: "main.go", Line: 5, Source: syntaxanalysis.NewText("net/http")},
		{Path: "main.go", Line: 6, Source: syntaxanalysis.NewText("fmt")},
		{Path: "main.go", Line: 7, Source: syntaxanalysis.NewText("log/slog")},
		{Path: "main_test.go", Line: 3, Source: syntaxanalysis.NewText("testing")},
		{Path: "main_test.go", Line: 4, Source: syntaxanalysis.NewText("log")},
		{Path: "main_test.go", Line: 5, Source: syntaxanalysis.NewText("github.com/stretchr/testify/require")},
		{Path: "other.go", Line: 3, Source: syntaxanalysis.NewText("log/slog")},
		{Path: "app.py", Line: 1, Source: syntaxanalysis.NewText("logging.handlers")},
		{Path: "app.py", Line: 2, Source: syntaxanalysis.NewText("requests")},
		{Path: "app.py", Line: 3, Source: syntaxanalysis.NewText("requests_oauthlib")},
		{Path: "server.js", Line: 1, Source: syntaxanalysis.NewText("express")},
		{Path: "server.js", Line: 2, Source: syntaxanalysis.NewText("node:http")},
		{Path: "server.js", Line: 3, Source: syntaxanalysis.NewText("http-proxy")},
		{Path: "api.ts", Line: 1, Source: syntaxanalysis.NewText("express")},
		{Path: "lib.rs", Line: 1, Source: syntaxanalysis.NewText("anyhow")},
		{Path: "lib.rs", Line: 2, Source: syntaxanalysis.NewText("std::error")},
		{Path: "x.cpp", Line: 1, Source: syntaxanalysis.NewText("<spdlog/spdlog.h>")},
		{Path: "vendor/x.go", Line: 1, Source: syntaxanalysis.NewText("log/slog")},
	}
	call := func(at string, line int, kind syntaxanalysis.ReferenceKind, qualifier, name string) repoindex.QualifiedReference {
		return repoindex.QualifiedReference{Path: at, Line: line, Kind: kind, Qualifier: syntaxanalysis.NewText(qualifier), Name: syntaxanalysis.NewText(name)}
	}
	references := []repoindex.QualifiedReference{
		call("main.go", 10, syntaxanalysis.ReferenceCall, "fmt", "Errorf"),
		call("main.go", 11, syntaxanalysis.ReferenceCall, "fmt", "Errorf"),
		call("main.go", 12, syntaxanalysis.ReferenceCall, "errors", "Is"),
		call("main.go", 13, syntaxanalysis.ReferenceType, "http", "Handler"),
		call("main.go", 14, syntaxanalysis.ReferenceCall, "slog", "Info"),
		call("main.go", 15, syntaxanalysis.ReferenceCall, "strings", "Cut"),
		call("app.py", 5, syntaxanalysis.ReferenceCall, "logger", "warning"),
		call("app.py", 6, syntaxanalysis.ReferenceCall, "logging", "getLogger"),
		call("server.js", 4, syntaxanalysis.ReferenceCall, "console", "log"),
		call("api.ts", 3, syntaxanalysis.ReferenceCall, "console", "log"),
		call("lib.rs", 4, syntaxanalysis.ReferenceCall, "anyhow", "bail"),
		call("page.php", 2, syntaxanalysis.ReferenceCall, "$this->logger", "info"),
		call("vendor/x.go", 3, syntaxanalysis.ReferenceCall, "fmt", "Errorf"),
	}
	c := DetectConventions(ConventionInput{Files: files, Imports: each(imports), References: each(references)})
	libraries := []string{
		"cpp logging spdlog 1 [{x.cpp 1}]",
		"go errors errors 1 [{main.go 4}]",
		"go http net/http 1 [{main.go 5}]",
		"go logging log/slog 2 [{main.go 3} {other.go 3}]",
		"go logging log 1 [{main_test.go 4}]",
		"go testing github.com/stretchr/testify 1 [{main_test.go 5}]",
		"go testing testing 1 [{main_test.go 3}]",
		"javascript http express 1 [{server.js 1}]",
		"javascript http node:http 1 [{server.js 2}]",
		"python http requests 1 [{app.py 2}]",
		"python logging logging 1 [{app.py 1}]",
		"rust errors anyhow 1 [{lib.rs 1}]",
		"rust errors std::error 1 [{lib.rs 2}]",
		"typescript http express 1 [{api.ts 1}]",
	}
	if got := useLines(c.Libraries); !reflect.DeepEqual(got, libraries) {
		t.Errorf("libraries =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(libraries, "\n"))
	}
	markers := []string{
		"go errors fmt.Errorf 2 [{main.go 10} {main.go 11}]",
		"go errors errors.Is 1 [{main.go 12}]",
		"go logging slog.Info 1 [{main.go 14}]",
		"javascript logging console.log 1 [{server.js 4}]",
		"php logging $this->logger->info 1 [{page.php 2}]",
		"python logging logger.warning 1 [{app.py 5}]",
		"python logging logging.getLogger 1 [{app.py 6}]",
		"rust errors anyhow::bail 1 [{lib.rs 4}]",
		"typescript logging console.log 1 [{api.ts 3}]",
	}
	if got := useLines(c.Markers); !reflect.DeepEqual(got, markers) {
		t.Errorf("markers =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(markers, "\n"))
	}
}

func TestSplitMarker(t *testing.T) {
	for marker, want := range map[string]string{
		"errors.Is": "errors Is", "anyhow::bail": "anyhow bail", "$this->logger->info": "$this->logger info",
		"Net::HTTP.get": "Net::HTTP get", "URLSession.shared.data": "URLSession.shared data", "fetch": " fetch",
	} {
		if qualifier, name := splitMarker(marker); qualifier+" "+name != want {
			t.Errorf("splitMarker(%q) = %q %q, want %s", marker, qualifier, name, want)
		}
	}
}

// Every marker of the table is a call its language can record: a
// qualifier and a name.
func TestMarkerTableIsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range markerRules {
		qualifier, name := splitMarker(r.marker)
		if qualifier == "" || name == "" || len(r.languages) == 0 {
			t.Errorf("marker %q has no qualifier, name or language", r.marker)
		}
		for _, language := range r.languages {
			key := string(language) + " " + r.marker
			if seen[key] {
				t.Errorf("marker %s is listed twice", key)
			}
			seen[key] = true
		}
	}
	for _, r := range libraryRules {
		if r.source == "" || len(r.languages) == 0 {
			t.Errorf("library rule %+v has no source or language", r)
		}
	}
}

// More naming groups, examples and rules than the bounds hold.
func TestConventionBoundsAndOrder(t *testing.T) {
	extensions := []string{".c", ".cpp", ".cs", ".go", ".java", ".js", ".py", ".rs", ".swift", ".ts"}
	kinds := []syntaxanalysis.DefinitionKind{syntaxanalysis.KindFunction, syntaxanalysis.KindMethod, syntaxanalysis.KindClass, syntaxanalysis.KindStruct,
		syntaxanalysis.KindInterface, syntaxanalysis.KindEnum, syntaxanalysis.KindType, syntaxanalysis.KindConstant, syntaxanalysis.KindVariable,
		syntaxanalysis.KindField, syntaxanalysis.KindMacro}
	var paths []string
	var definitions []repoindex.Symbol
	for _, extension := range extensions {
		at := "src/file" + extension
		paths = append(paths, at)
		for _, kind := range kinds {
			for line := 1; line <= minNamed; line++ {
				definitions = append(definitions, symbol(at, line, kind, "name"))
			}
		}
	}
	var references []repoindex.QualifiedReference
	for line := 1; line <= 5; line++ {
		references = append(references, repoindex.QualifiedReference{Path: "src/file.go", Line: line, Kind: syntaxanalysis.ReferenceCall,
			Qualifier: syntaxanalysis.NewText("fmt"), Name: syntaxanalysis.NewText("Errorf")})
	}
	codes := make([]string, 130)
	for i := range codes {
		codes[i] = fmt.Sprintf("%q", fmt.Sprintf("E%d", 100+i))
	}
	in := ConventionInput{Files: sourceFiles(paths...), Definitions: each(definitions), References: each(references),
		Contents: map[string][]byte{"ruff.toml": []byte("select = [\n" + strings.Join(codes, ",\n") + "\n]\n")}}
	in.Files = append(in.Files, entry("ruff.toml", repoindex.RoleConfig, ""))
	c := DetectConventions(in)
	if len(c.Naming) != maxConventions || c.NamingNotListed != 10 {
		t.Fatalf("naming: %d listed, %d not listed", len(c.Naming), c.NamingNotListed)
	}
	first, last := c.Naming[0], c.Naming[len(c.Naming)-1]
	if first.Language != "c" || first.Kind != "class" || last.Language != "typescript" || last.Kind != "class" {
		t.Fatalf("naming runs from %s %s to %s %s", first.Language, first.Kind, last.Language, last.Kind)
	}
	if len(c.Markers) != 1 || c.Markers[0].Count != 5 || len(c.Markers[0].Examples) != maxExamples {
		t.Fatalf("markers = %v", useLines(c.Markers))
	}
	if len(c.Linters) != 1 || len(c.Linters[0].Rules) != maxLinterRules || c.Linters[0].RulesNotListed != 2 || c.Linters[0].Rules[0] != "ruff:E100" {
		t.Fatalf("linters = %+v", c.Linters)
	}
	if again := DetectConventions(in); !reflect.DeepEqual(again, c) {
		t.Fatal("two measurements of one input differ")
	}
	if items, notListed := bounded(make([]int, maxConventions+5)); len(items) != maxConventions || notListed != 5 {
		t.Fatalf("bounded: %d listed, %d not listed", len(items), notListed)
	}
}

func TestConventionsOfNothing(t *testing.T) {
	c := DetectConventions(ConventionInput{})
	if c.Naming == nil || c.Libraries == nil || c.Markers == nil || c.Linters == nil {
		t.Fatalf("an empty input gives a nil list: %+v", c)
	}
}
