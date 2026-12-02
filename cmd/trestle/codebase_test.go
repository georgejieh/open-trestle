package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	if bytes.Contains(stdout.Bytes(), []byte("\x1b")) {
		t.Fatalf("a control character reached the JSON:\n%s", stdout.String())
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
