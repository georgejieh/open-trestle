package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/repoarch"
)

func TestCodebaseDescribesTheCheckout(t *testing.T) {
	checkout := t.TempDir()
	checkoutGit(t, checkout, "init", "-q", "-b", "main")
	write := func(name, content string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(checkout, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(checkout, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/app\n")
	write("main.go", "package main\n\nimport \"example.com/app/lib\"\n\nfunc main() { lib.Run() }\n")
	write("lib/lib.go", "package lib\n\nfunc Run() {}\n")
	write("web/package.json", "{}\n")
	write("web/src/app.js", "import { x } from './util/x.js'\n\nexport const y = x\n")
	write("web/src/util/x.js", "export const x = 1\n")
	write("vendor/dep/dep.go", "package dep\n")
	write("old/legacy.go", "package old\n")
	write(".trestle/ignore", "old/\n")
	write(".github/CODEOWNERS", "* @team\n/lib/ @lib-owners \x1b[2J\n")
	checkoutGit(t, checkout, "add", ".")
	checkoutGit(t, checkout, "commit", "-q", "-m", "base")
	t.Chdir(checkout)
	directory := filepath.Join(t.TempDir(), "setup")

	var stdout, stderr bytes.Buffer
	if code := run([]string{"codebase", "--format", "json", "--directory", directory}, &stdout, &stderr); code != 0 {
		t.Fatalf("codebase --format json: exit=%d\n%s\n%s", code, stdout.String(), stderr.String())
	}
	var report codebaseReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("%v\n%s", err, stdout.String())
	}
	if report.Contract != "open-trestle/codebase" || report.SchemaVersion != 1 || len(report.Commit) != 40 {
		t.Fatalf("report = %+v", report)
	}
	var modules []string
	for _, m := range report.Modules {
		modules = append(modules, fmt.Sprintf("%s %v %d", m.Root, m.Manifests, len(m.Packages)))
	}
	if want := "[. [go.mod] 2 web [web/package.json] 2]"; fmt.Sprint(modules) != want {
		t.Fatalf("modules = %v, want %s", modules, want)
	}
	root, web := report.Modules[0], report.Modules[1]
	if len(root.Edges) != 1 || root.Edges[0].From != "." || root.Edges[0].To != "lib" || root.Edges[0].Example.Path != "main.go" || root.Level != 0 {
		t.Fatalf("module . = %+v", root)
	}
	if len(web.Edges) != 1 || web.Edges[0].From != "web/src" || web.Edges[0].To != "web/src/util" {
		t.Fatalf("module web = %+v", web)
	}
	var areas []string
	for _, a := range report.Areas {
		areas = append(areas, fmt.Sprintf("%s %s %d", a.Kind, a.Path, a.Files))
	}
	if want := "[ignored old/ 1 vendored vendor/ 1]"; fmt.Sprint(areas) != want {
		t.Fatalf("areas = %v, want %s", areas, want)
	}
	if report.Owners.File != ".github/CODEOWNERS" || len(report.Owners.Rules) != 2 || report.Owners.Rules[1].Owners[1].Untrusted() != "\x1b[2J" {
		t.Fatalf("owners = %+v", report.Owners)
	}
	if bytes.Contains(stdout.Bytes(), []byte("\x1b")) || !bytes.Contains(stdout.Bytes(), []byte(`"breaches": []`)) {
		t.Fatalf("a control character reached the JSON, or breaches are not an empty list:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"codebase", "--directory", directory}, &stdout, &stderr); code != 0 {
		t.Fatalf("codebase: exit=%d\n%s", code, stderr.String())
	}
	text := stdout.String()
	for _, line := range []string{
		"Modules (2)",
		"  . (go.mod)",
		"    packages: . (level 1), lib (level 0)",
		"    . -> lib: 1 import, first at main.go:3",
		"  web (web/package.json)",
		"    web/src -> web/src/util: 1 import, first at\n    web/src/app.js:1",
		"Imports between modules (0)",
		"Boundary breaches (0)\n  none",
		"  ignored old/: 1 file",
		"  vendored vendor/: 1 file",
		"  from .github/CODEOWNERS, 2 rules",
		"  line 1: * @team",
		"  line 2: /lib/ @lib-owners \"\\x1b[2J\"",
	} {
		if !strings.Contains(text, line+"\n") {
			t.Errorf("output lacks %q:\n%s", line, text)
		}
	}
	if strings.Contains(text, "\x1b") || strings.Contains(text, "legacy") {
		t.Errorf("a control character or an ignored file was printed:\n%s", text)
	}
	initAssertWidth(t, text)

	for _, args := range [][]string{{"codebase", "extra"}, {"codebase", "--format", "yaml"}} {
		if code := run(args, &stdout, &stderr); code != 2 {
			t.Errorf("%v was accepted: exit=%d", args, code)
		}
	}
}

// A Go program with a library package, and Next.js pages routed by their
// paths, which the package.json read from the commit selects.
func TestCodebaseShowsFeaturesAndPublicAPI(t *testing.T) {
	checkout := t.TempDir()
	checkoutGit(t, checkout, "init", "-q", "-b", "main")
	write := func(name, content string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(checkout, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(checkout, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/app\n")
	write("main.go", "package main\n\nimport \"example.com/app/lib\"\n\nfunc main() { lib.Run() }\n")
	write("lib/lib.go", "package lib\n\nfunc Run() {}\n\nfunc helper() {}\n")
	write("web/package.json", `{"dependencies": {"next": "15.0.0"}}`+"\n")
	write("web/pages/index.tsx", "export default function Home() { return null }\n")
	write("web/pages/blog/[slug].tsx", "export default function Post() { return null }\n")
	checkoutGit(t, checkout, "add", ".")
	checkoutGit(t, checkout, "commit", "-q", "-m", "base")
	t.Chdir(checkout)
	directory := filepath.Join(t.TempDir(), "setup")

	var stdout, stderr bytes.Buffer
	if code := run([]string{"codebase", "--format", "json", "--directory", directory}, &stdout, &stderr); code != 0 {
		t.Fatalf("codebase --format json: exit=%d\n%s\n%s", code, stdout.String(), stderr.String())
	}
	var report codebaseReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("%v\n%s", err, stdout.String())
	}
	var features []string
	for _, f := range report.Features {
		features = append(features, fmt.Sprintf("%s %q %s %s:%d %s %t", f.Kind, f.Name.Untrusted(), f.Framework, f.At.Path, f.At.Line, f.Module, f.FromPath))
	}
	want := `[ui_entry "/blog/[slug]" nextjs web/pages/blog/[slug].tsx:1 web true ui_entry "/" nextjs web/pages/index.tsx:1 web true program_main "" language main.go:5 . false]`
	if fmt.Sprint(features) != want {
		t.Fatalf("features = %v\nwant %s", features, want)
	}
	if len(report.PublicAPI) != 1 || report.PublicAPI[0].Name.Untrusted() != "Run" || report.PublicAPI[0].Declared != "go_package" || report.PublicAPI[0].At != (repoarch.Location{Path: "lib/lib.go", Line: 3}) {
		t.Fatalf("public API = %+v", report.PublicAPI)
	}
	if len(report.FeaturesIncomplete) != 0 || !bytes.Contains(stdout.Bytes(), []byte(`"features_incomplete": []`)) {
		t.Fatalf("features incomplete: %s", stdout.String())
	}

	stdout.Reset()
	if code := run([]string{"codebase", "--directory", directory}, &stdout, &stderr); code != 0 {
		t.Fatalf("codebase: exit=%d\n%s", code, stderr.String())
	}
	text := stdout.String()
	for _, line := range []string{
		"Features (3)",
		"  ui_entry /: nextjs by path, web/pages/index.tsx:1",
		"  program_main: language, main.go:5",
		"Public API (1)",
		"  Run (function) at lib/lib.go:3, go_package",
	} {
		if !strings.Contains(text, line+"\n") {
			t.Errorf("output lacks %q:\n%s", line, text)
		}
	}
	initAssertWidth(t, text)
}

// Two Go modules: the head imports an internal package of the other
// module, which imported the first one in the base.
func TestCodebaseShowsBoundaryBreachesAndDirectionChanges(t *testing.T) {
	checkout := t.TempDir()
	checkoutGit(t, checkout, "init", "-q", "-b", "main")
	write := func(name, content string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(checkout, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(checkout, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("app/go.mod", "module example.com/app\n")
	write("app/main.go", "package main\n\nfunc main() {}\n")
	write("app/util/util.go", "package util\n\nfunc Help() {}\n")
	write("lib/go.mod", "module example.com/lib\n")
	write("lib/lib.go", "package lib\n\nimport \"example.com/app/util\"\n\nfunc Run() { util.Help() }\n")
	write("lib/internal/secret/secret.go", "package secret\n\nfunc Run() {}\n")
	checkoutGit(t, checkout, "add", ".")
	checkoutGit(t, checkout, "commit", "-q", "-m", "base")
	write("app/main.go", "package main\n\nimport \"example.com/lib/internal/secret\"\n\nfunc main() { secret.Run() }\n")
	checkoutGit(t, checkout, "commit", "-q", "-am", "head")
	t.Chdir(checkout)
	directory := filepath.Join(t.TempDir(), "setup")

	var stdout, stderr bytes.Buffer
	if code := run([]string{"codebase", "--format", "json", "--directory", directory}, &stdout, &stderr); code != 0 {
		t.Fatalf("codebase --format json: exit=%d\n%s\n%s", code, stdout.String(), stderr.String())
	}
	var report codebaseReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("%v\n%s", err, stdout.String())
	}
	want := "{go_internal {app/main.go 3} app lib example.com/lib/internal/secret package example.com/lib/internal/secret is internal to example.com/lib}"
	if len(report.Breaches) != 1 || fmt.Sprint(report.Breaches[0]) != want {
		t.Fatalf("breaches = %+v", report.Breaches)
	}

	stdout.Reset()
	if code := run([]string{"codebase", "--directory", directory}, &stdout, &stderr); code != 0 {
		t.Fatalf("codebase: exit=%d\n%s", code, stderr.String())
	}
	text := stdout.String()
	for _, part := range []string{"Boundary breaches (1)\n  app/main.go:3: package", "example.com/lib/internal/secret", "(go_internal)"} {
		if !strings.Contains(text, part) {
			t.Errorf("output lacks %q:\n%s", part, text)
		}
	}
	initAssertWidth(t, text)

	code, out, errOut := runIndexCommand(t, "query", "boundaries", "--base", "HEAD~1", "--directory", directory)
	var result boundariesResult
	if code != 0 || json.Unmarshal([]byte(out), &result) != nil {
		t.Fatalf("boundaries query: exit=%d\n%s\n%s", code, out, errOut)
	}
	if len(result.Breaches) != 1 || len(result.DirectionChanges) != 1 || !result.Complete || len(result.Base) != 40 {
		t.Fatalf("boundaries query: %s", out)
	}
	if c := result.DirectionChanges[0]; c.Kind != "reversed" || c.Edge.From != "app" || c.Edge.To != "lib" || c.Edge.Example.Path != "app/main.go" || c.Edge.Example.Line != 3 {
		t.Fatalf("direction change = %+v", c)
	}
	if code, _, _ := runIndexCommand(t, "query", "boundaries", "--directory", directory); code != 2 {
		t.Fatal("boundaries without --base was accepted")
	}
}
