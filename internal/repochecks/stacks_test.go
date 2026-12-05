package repochecks

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/georgejieh/open-trestle/internal/checksandbox"
	"github.com/georgejieh/open-trestle/repoprofile"
)

// The Go, Node, Python and Rust rows give the commands they gave before
// detection became a table.
func TestDetectKeepsTheCommandsOfEarlierStacks(t *testing.T) {
	pytest := []string{"-m", "pytest", "-p", "no:cacheprovider", "-q", "--junitxml=$TMPDIR/pytest-report.xml"}
	ruff := []string{"check", "--no-cache", "--no-fix", "--output-format=concise", "--quiet", "."}
	for _, test := range []struct {
		name    string
		files   map[string]string
		changed []string
		want    []Check
	}{
		{name: "go", files: map[string]string{"go.mod": "module m\n", "a/a.go": "package a"}, changed: []string{"a/a.go"}, want: []Check{
			{Name: "go test ./a", Stack: "go", Tool: "go", Dir: ".", Args: []string{"test", "-json", "-count=1"}, Packages: []string{"./a"}, Format: FormatGoJSON},
			{Name: "go vet ./a", Stack: "go", Tool: "go", Dir: ".", Args: []string{"vet"}, Packages: []string{"./a"}, Format: FormatDiagnostics},
		}},
		{name: "node test runner", files: map[string]string{"package.json": `{"scripts":{"test":"node --test test/"}}`}, changed: []string{"lib/a.js"}, want: []Check{
			{Name: "node --test test/", Stack: "node", Tool: "node", Dir: ".", Args: []string{"--test", "--test-reporter=tap", "--test-reporter-destination=stdout", "test/"}, Format: FormatTAP},
		}},
		{name: "node script through yarn", files: map[string]string{"package.json": `{"scripts":{"test":"jest"}}`, "yarn.lock": ""}, changed: []string{"a.ts"}, want: []Check{
			{Name: "yarn test", Stack: "node", Tool: "yarn", Dir: ".", Args: []string{"test"}, Format: FormatExit},
		}},
		{name: "python", files: map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\n\n[tool.ruff]\n", "pkg/a.py": "", "tests/test_a.py": ""}, changed: []string{"pkg/a.py"}, want: []Check{
			{Name: "pytest", Stack: "python", Tool: "python", Dir: ".", Args: pytest, Format: FormatJUnit, Report: "pytest-report.xml"},
			{Name: "ruff check", Stack: "python", Tool: "ruff", Dir: ".", Args: ruff, Format: FormatDiagnostics},
		}},
		{name: "python unittest", files: map[string]string{"pkg/a.py": "", "tests/test_a.py": ""}, changed: []string{"setup.cfg"}, want: []Check{
			{Name: "python -m unittest", Stack: "python", Tool: "python", Dir: ".", Args: []string{"-m", "unittest", "discover", "-v", "-b"}, Format: FormatUnittest},
		}},
		{name: "rust", files: map[string]string{"Cargo.toml": "[package]\n", "clippy.toml": "", "src/lib.rs": ""}, changed: []string{"src/lib.rs"}, want: []Check{
			{Name: "cargo test", Stack: "rust", Tool: "cargo", Dir: ".", Args: []string{"test", "--offline"}, Format: FormatLibtest},
			{Name: "cargo clippy", Stack: "rust", Tool: "cargo", Dir: ".", Args: []string{"clippy", "--offline", "--message-format=short"}, Format: FormatDiagnostics},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			checks, err := Detect(writeTree(t, test.files), Scope{Changed: test.changed})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(checks, test.want) {
				t.Fatalf("got  %+v\nwant %+v", checks, test.want)
			}
		})
	}
}

func TestDetectStackRows(t *testing.T) {
	gradleWrapperMain := []string{"-cp", "gradle/wrapper/gradle-wrapper.jar", "org.gradle.wrapper.GradleWrapperMain"}
	phpstan := []string{"analyse", "--no-progress", "--no-interaction", "--memory-limit=1G", "--error-format=github"}
	for _, test := range []struct {
		name                string
		files               map[string]string
		changed, dependents []string
		want                []Check
	}{
		{name: "cmake with clang-tidy, limited to the changed and dependent sources",
			files:   map[string]string{"CMakeLists.txt": "cmake_minimum_required(VERSION 3.16)\nproject(greet C)\n", ".clang-tidy": "", "src/a.c": "", "src/b.c": "", "include/a.h": ""},
			changed: []string{"src/a.c", "include/a.h"}, dependents: []string{"src/b.c"}, want: []Check{
				{Name: "ctest", Stack: "c", Tool: "ctest", Dir: ".", Args: []string{"--build-and-test", ".", "$TMPDIR/ctest-build", "--build-generator", "Unix Makefiles",
					"--build-project", "greet", "--test-command", "ctest", "--output-junit", "$TMPDIR/ctest-report.xml"}, Format: FormatJUnit, Report: "ctest-report.xml"},
				{Name: "clang-tidy", Stack: "c", Tool: "clang-tidy", Dir: ".", Args: []string{"--quiet"}, Packages: []string{"src/a.c", "src/b.c"}, Format: FormatDiagnostics},
			}},
		{name: "a clang-tidy configuration change alone lints nothing",
			files: map[string]string{"CMakeLists.txt": "", ".clang-tidy": "", "a.c": ""}, changed: []string{".clang-tidy"}},
		{name: "meson cannot run in one command",
			files: map[string]string{"meson.build": "", "a.c": ""}, changed: []string{"a.c"}, want: []Check{
				{Name: "meson test", Stack: "c", Tool: "meson", Dir: ".", Missing: "meson test needs the build folder that meson setup creates first, and a check runs one command"},
			}},
		{name: "makefile check target and cppcheck from CI",
			files: map[string]string{"Makefile": "test := unit\ncheck: all\n\t./run\n", "a.cpp": "",
				".github/workflows/ci.yml": "on: [pull_request]\njobs:\n  lint:\n    runs-on: ubuntu-latest\n    steps:\n      - run: cppcheck src\n"},
			changed: []string{"a.cpp"}, want: []Check{
				{Name: "make check", Stack: "c", Tool: "make", Dir: ".", Args: []string{"check"}, Format: FormatExit},
				{Name: "cppcheck", Stack: "c", Tool: "cppcheck", Dir: ".", Args: []string{"--quiet", "--template=gcc"}, Packages: []string{"a.cpp"}, Format: FormatDiagnostics},
			}},
		{name: "dotnet solution with dotnet format",
			files:   map[string]string{"App.sln": "", "src/App/App.csproj": "", "src/App/A.cs": "", ".editorconfig": "root = true\n\n[*.{cs,vb}]\nindent_size = 4\n"},
			changed: []string{"src/App/A.cs"}, want: []Check{
				{Name: "dotnet test", Stack: "csharp", Tool: "dotnet", Dir: ".", Args: []string{"test", "--nologo"}, Format: FormatExit},
				{Name: "dotnet format whitespace", Stack: "csharp", Tool: "dotnet", Dir: ".", Args: []string{"format", "whitespace", "--folder", "--verify-no-changes", "--include"},
					Packages: []string{"src/App/A.cs"}, Format: FormatDiagnostics},
			}},
		{name: "dotnet test projects without a solution, and an editorconfig without a C# section",
			files: map[string]string{"src/App/App.csproj": "<Project />", "tests/App.Tests/App.Tests.csproj": `<PackageReference Include="Microsoft.NET.Test.Sdk" />`,
				"src/App/A.cs": "", ".editorconfig": "[*]\nindent_size = 4\n"},
			changed: []string{"src/App/A.cs"}, want: []Check{
				{Name: "dotnet test (in tests/App.Tests)", Stack: "csharp", Tool: "dotnet", Dir: "tests/App.Tests", Args: []string{"test", "--nologo"}, Format: FormatExit},
			}},
		{name: "maven with checkstyle",
			files: map[string]string{"pom.xml": "<artifactId>maven-checkstyle-plugin</artifactId>", "src/main/java/A.java": ""}, changed: []string{"src/main/java/A.java"}, want: []Check{
				{Name: "mvn test", Stack: "java", Tool: "mvn", Dir: ".", Args: []string{"-o", "-B", "-q", "test"}, Format: FormatExit},
				{Name: "mvn checkstyle:check", Stack: "java", Tool: "mvn", Dir: ".", Args: []string{"-o", "-B", "checkstyle:check"}, Format: FormatDiagnostics},
			}},
		{name: "gradle wrapper with checkstyle",
			files:   map[string]string{"build.gradle.kts": "plugins {\n    java\n    checkstyle\n}\n", "gradle/wrapper/gradle-wrapper.jar": "", "src/main/java/A.java": ""},
			changed: []string{"src/main/java/A.java"}, want: []Check{
				{Name: "gradle test", Stack: "java", Tool: "java", Dir: ".", Args: append(slices.Clone(gradleWrapperMain), "--offline", "--no-daemon", "-q", "test"), Format: FormatExit},
				{Name: "gradle checkstyle", Stack: "java", Tool: "java", Dir: ".", Args: append(slices.Clone(gradleWrapperMain), "--offline", "--no-daemon", "checkstyleMain", "checkstyleTest"), Format: FormatDiagnostics},
			}},
		{name: "installed gradle",
			files: map[string]string{"build.gradle": "", "A.java": ""}, changed: []string{"A.java"}, want: []Check{
				{Name: "gradle test", Stack: "java", Tool: "gradle", Dir: ".", Args: []string{"--offline", "--no-daemon", "-q", "test"}, Format: FormatExit},
			}},
		{name: "composer test script with phpstan and phpcs",
			files:   map[string]string{"composer.json": `{"scripts":{"test":["phpunit"]}}`, "phpstan.neon": "", "phpcs.xml": "", "src/A.php": ""},
			changed: []string{"src/A.php"}, want: []Check{
				{Name: "composer test", Stack: "php", Tool: "composer", Dir: ".", Args: []string{"--no-interaction", "test"}, Format: FormatExit},
				{Name: "phpstan", Stack: "php", Tool: "phpstan", Dir: ".", Args: phpstan, Packages: []string{"src/A.php"}, Format: FormatDiagnostics},
				{Name: "phpcs", Stack: "php", Tool: "phpcs", Dir: ".", Args: []string{"-q", "--no-cache", "--no-colors", "--report=emacs"}, Packages: []string{"src/A.php"}, Format: FormatDiagnostics},
			}},
		{name: "phpunit configuration, and psalm over its configured files",
			files: map[string]string{"phpunit.xml.dist": "", "psalm.xml": "", "src/A.php": ""}, changed: []string{"phpunit.xml.dist"}, want: []Check{
				{Name: "phpunit", Stack: "php", Tool: "phpunit", Dir: ".", Args: []string{"--log-junit", "$TMPDIR/phpunit-report.xml"}, Format: FormatJUnit, Report: "phpunit-report.xml"},
				{Name: "psalm", Stack: "php", Tool: "psalm", Dir: ".", Args: []string{"--no-cache", "--no-progress", "--output-format=github"}, Format: FormatDiagnostics},
			}},
		{name: "rspec limited to the scope's specs, with rubocop",
			files:   map[string]string{".rspec": "", "lib/a.rb": "", "spec/a_spec.rb": "", "spec/b_spec.rb": "", ".rubocop.yml": ""},
			changed: []string{"lib/a.rb"}, dependents: []string{"spec/a_spec.rb"}, want: []Check{
				{Name: "rspec", Stack: "ruby", Tool: "rspec", Dir: ".", Packages: []string{"spec/a_spec.rb"}, Format: FormatExit},
				{Name: "rubocop", Stack: "ruby", Tool: "rubocop", Dir: ".", Args: []string{"--format", "emacs", "--cache", "false", "--force-exclusion"},
					Packages: []string{"lib/a.rb", "spec/a_spec.rb"}, Format: FormatDiagnostics},
			}},
		{name: "rspec runs the whole suite without a spec in scope",
			files: map[string]string{"lib/a.rb": "", "spec/a_spec.rb": ""}, changed: []string{"Gemfile"}, want: []Check{
				{Name: "rspec", Stack: "ruby", Tool: "rspec", Dir: ".", Format: FormatExit},
			}},
		{name: "rubocop lints a changed Gemfile",
			files: map[string]string{".rubocop.yml": "", "Gemfile": "", "lib/a.rb": ""}, changed: []string{"Gemfile"}, want: []Check{
				{Name: "rubocop", Stack: "ruby", Tool: "rubocop", Dir: ".", Args: []string{"--format", "emacs", "--cache", "false", "--force-exclusion"},
					Packages: []string{"Gemfile"}, Format: FormatDiagnostics},
			}},
		{name: "minitest through rake",
			files: map[string]string{"Rakefile": "require \"rake/testtask\"\nRake::TestTask.new\n", "lib/a.rb": ""}, changed: []string{"lib/a.rb"}, want: []Check{
				{Name: "rake test", Stack: "ruby", Tool: "rake", Dir: ".", Args: []string{"test"}, Format: FormatExit},
			}},
		{name: "swift package with swiftlint",
			files: map[string]string{"Package.swift": "", "Sources/A/A.swift": "", ".swiftlint.yml": ""}, changed: []string{"Sources/A/A.swift"}, want: []Check{
				{Name: "swift test", Stack: "swift", Tool: "swift", Dir: ".", Args: []string{"test", "--parallel", "--xunit-output", "$TMPDIR/swift-report.xml"}, Format: FormatJUnit, Report: "swift-report.xml",
					ExtraReports: []string{"swift-report-swift-testing.xml"}},
				{Name: "swiftlint", Stack: "swift", Tool: "swiftlint", Dir: ".", Args: []string{"lint", "--quiet", "--no-cache", "--force-exclude", "--reporter", "xcode"},
					Packages: []string{"Sources/A/A.swift"}, Format: FormatDiagnostics},
			}},
		{name: "html linters on a changed page",
			files: map[string]string{"index.html": "", ".htmlhintrc": "{}", ".htmlvalidate.json": "{}"}, changed: []string{"index.html"}, want: []Check{
				{Name: "htmlhint", Stack: "html", Tool: "htmlhint", Dir: ".", Args: []string{"--format", "unix"}, Packages: []string{"index.html"}, Format: FormatDiagnostics},
				{Name: "html-validate", Stack: "html", Tool: "html-validate", Dir: ".", Args: []string{"--formatter", "text"}, Packages: []string{"index.html"}, Format: FormatDiagnostics},
			}},
		{name: "a changed html-validate configuration validates the whole tree",
			files: map[string]string{"index.html": "", ".htmlhintrc": "{}", "html-validate.config.mjs": ""}, changed: []string{"html-validate.config.mjs"}, want: []Check{
				{Name: "html-validate", Stack: "html", Tool: "html-validate", Dir: ".", Args: []string{"--formatter", "text", "."}, Format: FormatDiagnostics},
			}},
		{name: "eslint, tsc and biome",
			files:   map[string]string{"package.json": `{"eslintConfig":{}}`, "tsconfig.json": "{}", "biome.jsonc": "", "src/a.ts": "", "node_modules/x/x.js": ""},
			changed: []string{"src/a.ts", "node_modules/x/x.js"}, want: []Check{
				{Name: "eslint", Stack: "node", Tool: "eslint", Dir: ".", Args: []string{"--format", "json"}, Packages: []string{"src/a.ts"}, Format: FormatDiagnostics},
				{Name: "tsc --noEmit", Stack: "node", Tool: "tsc", Dir: ".", Args: []string{"--noEmit", "--pretty", "false", "-p", "."}, Format: FormatDiagnostics},
				{Name: "biome lint", Stack: "node", Tool: "biome", Dir: ".", Args: []string{"lint", "--reporter=github", "--colors=off"}, Packages: []string{"src/a.ts"}, Format: FormatDiagnostics},
			}},
		{name: "a linter the repository only names in a script, without its configuration, does not run",
			files: map[string]string{"package.json": `{"scripts":{"lint":"eslint ."}}`, "src/a.js": ""}, changed: []string{"src/a.js"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			checks, err := Detect(writeTree(t, test.files), Scope{Changed: test.changed, Dependents: test.dependents})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(checks, test.want) {
				t.Fatalf("got  %+v\nwant %+v", checks, test.want)
			}
		})
	}
}

// Each linter of a file kind runs on the changed files of its kind, and not
// at all when the change has none.
func TestDetectFileKindLinters(t *testing.T) {
	tflint := []string{"--format=compact", "--no-color"}
	for _, test := range []struct {
		name               string
		files              map[string]string
		changed, unrelated []string
		want               []Check
	}{
		{name: "actionlint",
			files:   map[string]string{".github/workflows/ci.yml": "on: push\n", ".github/workflows/release.yaml": "", ".github/workflows/sub/x.yml": "", "docs/x.yml": "", "action.yml": ""},
			changed: []string{".github/workflows/ci.yml", ".github/workflows/release.yaml", "docs/x.yml"}, unrelated: []string{"docs/x.yml", "action.yml", ".github/workflows/sub/x.yml"},
			want: []Check{{Name: "actionlint", Stack: "github-actions", Tool: "actionlint", Dir: ".", Args: []string{"-oneline", "-no-color", "--"},
				Packages: []string{".github/workflows/ci.yml", ".github/workflows/release.yaml"}, Format: FormatDiagnostics}}},
		{name: "hadolint",
			files:   map[string]string{"Dockerfile": "FROM x\n", "web/Dockerfile.prod": "", "api.Dockerfile": "", "Dockerfile.dockerignore": "", "docker-compose.yml": ""},
			changed: []string{"Dockerfile", "web/Dockerfile.prod", "api.Dockerfile", "Dockerfile.dockerignore"}, unrelated: []string{"Dockerfile.dockerignore", "docker-compose.yml"},
			want: []Check{{Name: "hadolint", Stack: "docker", Tool: "hadolint", Dir: ".", Args: []string{"--no-color", "--format", "gnu", "--"},
				Packages: []string{"Dockerfile", "api.Dockerfile", "web/Dockerfile.prod"}, Format: FormatDiagnostics}}},
		{name: "shellcheck",
			files:   map[string]string{"scripts/build.sh": "echo hi\n", "bin/run": "#!/usr/bin/env bash\necho hi\n", "bin/tool": "#!/usr/bin/python3\n", "notes.txt": "sh\n"},
			changed: []string{"scripts/build.sh", "bin/run", "bin/tool"}, unrelated: []string{"bin/tool", "notes.txt"},
			want: []Check{{Name: "shellcheck", Stack: "shell", Tool: "shellcheck", Dir: ".", Args: []string{"--format=gcc", "--severity=warning", "--"},
				Packages: []string{"bin/run", "scripts/build.sh"}, Format: FormatDiagnostics}}},
		{name: "sqlfluff",
			files:   map[string]string{".sqlfluff": "[sqlfluff]\ndialect = postgres\n", "db/q.sql": "select 1\n", "README.md": ""},
			changed: []string{"db/q.sql"}, unrelated: []string{"README.md", ".sqlfluff"},
			want: []Check{{Name: "sqlfluff lint", Stack: "sql", Tool: "sqlfluff", Dir: ".", Args: []string{"lint", "--format", "github-annotation-native", "--nocolor", "--disable-progress-bar", "--"},
				Packages: []string{"db/q.sql"}, Format: FormatDiagnostics}}},
		{name: "tflint runs in each folder",
			files:   map[string]string{"main.tf": "", "modules/net/main.tf": "", "modules/net/vars.tf": "", "env.tfvars": ""},
			changed: []string{"main.tf", "modules/net/main.tf", "modules/net/vars.tf"}, unrelated: []string{"env.tfvars"},
			want: []Check{
				{Name: "tflint", Stack: "terraform", Tool: "tflint", Dir: ".", Args: tflint, Format: FormatDiagnostics},
				{Name: "tflint (in modules/net)", Stack: "terraform", Tool: "tflint", Dir: "modules/net", Args: tflint, Format: FormatDiagnostics},
			}},
	} {
		t.Run(test.name, func(t *testing.T) {
			tree := writeTree(t, test.files)
			checks, err := Detect(tree, Scope{Changed: test.changed})
			if err != nil {
				t.Fatal(err)
			}
			for index := range checks {
				if !strings.HasPrefix(checks[index].Install, "install it ") {
					t.Fatalf("%s says no way to install it: %q", checks[index].Name, checks[index].Install)
				}
				checks[index].Install = ""
			}
			if !reflect.DeepEqual(checks, test.want) {
				t.Fatalf("got  %+v\nwant %+v", checks, test.want)
			}
			if checks, _ := Detect(tree, Scope{Changed: test.unrelated}); len(checks) != 0 {
				t.Fatalf("an unrelated change ran %+v", checks)
			}
		})
	}
}

// A shebang is read from at most the first line's first maxShebang bytes
// of a file, and only a shell's counts.
func TestShellShebang(t *testing.T) {
	long := "#!/bin/sh" + strings.Repeat(" ", 300)
	for start, want := range map[string]bool{
		"#!/bin/sh":                       true,
		"#!/bin/bash -e\r\necho":          true,
		"#! /bin/ksh\n":                   true,
		"#!/usr/bin/env -S bash -eu\n":    true,
		"#!/usr/bin/env LANG=C dash\n":    true,
		"#!/usr/bin/env python3\n":        false,
		"#!/bin/zsh\n":                    false,
		"#!bash\n":                        false,
		"#!/usr/bin/env\n":                false,
		"echo hi\n#!/bin/sh\n":            false,
		"":                                false,
		"\x7fELF\x02\x01\x01\x00\x00\x00": false,
		"#!\x00\xff/bin/sh\n":             false,
		"#!/bin/sh\x00\xff\xfe binary\n":  false,
		long:                              false,
	} {
		if got := shellShebang([]byte(start)); got != want {
			t.Errorf("%q: got %v, want %v", start, got, want)
		}
	}
	files := map[string]string{
		"long":       "#!/bin/sh" + strings.Repeat(" ", 1<<20) + "\n",
		"short-line": "#!/bin/sh\n" + strings.Repeat("x", 1<<20),
		"no-newline": "#!/bin/dash",
		"binary":     "\x00\x01\x02#!/bin/sh\n" + strings.Repeat("\xff", 4096),
	}
	changed := []string{"long", "short-line", "no-newline", "binary", "missing"}
	checks, err := Detect(writeTree(t, files), Scope{Changed: changed})
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 1 || !slices.Equal(checks[0].Packages, []string{"no-newline", "short-line"}) {
		t.Fatalf("checks %+v", checks)
	}
}

// sqlfluff lint runs only when a root configuration sets a dialect.
func TestSqlfluffNeedsADialect(t *testing.T) {
	for _, test := range []struct {
		file, text string
		want       bool
	}{
		{".sqlfluff", "[sqlfluff]\ndialect = ansi\n", true},
		{".sqlfluff", "[sqlfluff]\ntemplater = jinja\n\n[sqlfluff:rules]\ndialect = ansi\n", false},
		{".sqlfluff", "[sqlfluff]\ndialect =\n", false},
		{".sqlfluff", "[sqlfluff]\n" + strings.Repeat("#\n", repoprofile.MaxFileBytes) + "dialect = ansi\n", false},
		{"pyproject.toml", "[tool.sqlfluff.core]\ndialect = \"bigquery\"\n", true},
		{"pyproject.toml", "[tool.sqlfluff]\ndialect = \"bigquery\"\n", false},
		{"setup.cfg", "[sqlfluff]\ndialect: tsql\n", true},
		{"tox.ini", "[tox]\ndialect = ansi\n", false},
		{"README.md", "[sqlfluff]\ndialect = ansi\n", false},
	} {
		checks, err := Detect(writeTree(t, map[string]string{test.file: test.text, "q.sql": ""}), Scope{Changed: []string{"q.sql"}})
		if err != nil {
			t.Fatal(err)
		}
		if got := len(checks) == 1 && checks[0].Name == "sqlfluff lint"; got != test.want || len(checks) > 1 {
			t.Errorf("%s %.40q: checks %+v, want sqlfluff %v", test.file, test.text, checks, test.want)
		}
	}
}

// A linter of a file kind that the host does not have says how to install
// it, and nothing runs.
func TestRunReportsAMissingFileKindLinter(t *testing.T) {
	files := map[string]string{".github/workflows/ci.yml": "", "Dockerfile": "", "run.sh": "", ".sqlfluff": "[sqlfluff]\ndialect = ansi\n", "q.sql": "", "infra/main.tf": ""}
	machine := host{lookPath: func(string) (string, error) { return "", errNotInstalled }, getenv: func(string) string { return "" }, homes: []string{t.TempDir()}}
	runner := func(context.Context, checksandbox.Spec) (checksandbox.Result, error) {
		t.Fatal("a check without its tool ran")
		return checksandbox.Result{}, nil
	}
	report, err := runWith(context.Background(), Input{BaseTree: writeTree(t, files), HeadTree: writeTree(t, files),
		Scope: Scope{Changed: []string{".github/workflows/ci.yml", "Dockerfile", "run.sh", "q.sql", "infra/main.tf"}}, Limits: checksandbox.DefaultLimits(), Runner: runner}, machine)
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]string{}
	for _, result := range report.Results {
		if result.Ran {
			t.Fatalf("%s ran", result.Name)
		}
		reasons[result.Name] = result.Reason
	}
	want := map[string]string{
		"actionlint":        "actionlint is not installed on this machine; install it with go install github.com/rhysd/actionlint/cmd/actionlint@latest",
		"hadolint":          "hadolint is not installed on this machine; install it from https://github.com/hadolint/hadolint/releases",
		"shellcheck":        "shellcheck is not installed on this machine; install it with your package manager, for example apt install shellcheck or brew install shellcheck",
		"sqlfluff lint":     "sqlfluff is not installed on this machine; install it with pip install sqlfluff",
		"tflint (in infra)": "tflint is not installed on this machine; install it from https://github.com/terraform-linters/tflint/releases",
	}
	if !maps.Equal(reasons, want) {
		t.Fatalf("reasons %q", reasons)
	}
}

// tflint runs in its folder on each tree, and a folder that base does not
// have is new on head.
func TestRunRunsTflintInItsFolder(t *testing.T) {
	base := writeTree(t, map[string]string{"main.tf": ""})
	head := writeTree(t, map[string]string{"main.tf": "", "modules/net/main.tf": ""})
	var mu sync.Mutex
	ran := map[string][]string{}
	runner := func(_ context.Context, spec checksandbox.Spec) (checksandbox.Result, error) {
		mu.Lock()
		defer mu.Unlock()
		ran[spec.Tree] = append(ran[spec.Tree], spec.Dir)
		return checksandbox.Result{}, nil
	}
	report, err := runWith(context.Background(), Input{BaseTree: base, HeadTree: head, Scope: Scope{Changed: []string{"modules/net/main.tf"}},
		Limits: checksandbox.DefaultLimits(), Runner: runner}, fakeHost(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Results) != 1 || report.Results[0].Name != "tflint (in modules/net)" || !report.Results[0].Ran {
		t.Fatalf("results %+v", report.Results)
	}
	if len(ran[base]) != 0 || !slices.Equal(ran[head], []string{filepath.FromSlash("modules/net")}) {
		t.Fatalf("ran %v", ran)
	}
}

func TestSideArgsKeepTheFilesEachTreeHas(t *testing.T) {
	check := Check{Dir: ".", Args: []string{"--quiet"}, Packages: []string{"a.c", "b.c"}}
	if args, ok := sideArgs(check, writeTree(t, map[string]string{"a.c": ""})); !ok || !slices.Equal(args, []string{"--quiet", "a.c"}) {
		t.Fatalf("args %v, %v", args, ok)
	}
	if args, ok := sideArgs(check, writeTree(t, map[string]string{"c.c": ""})); ok {
		t.Fatalf("a tree without the files ran %v", args)
	}
}

func TestRunLimitsALinterToTheFilesOfEachTree(t *testing.T) {
	base := writeTree(t, map[string]string{".rubocop.yml": "", "lib/a.rb": ""})
	head := writeTree(t, map[string]string{".rubocop.yml": "", "lib/a.rb": "", "lib/b.rb": ""})
	var mu sync.Mutex
	ran := map[string][]string{}
	runner := func(_ context.Context, spec checksandbox.Spec) (checksandbox.Result, error) {
		mu.Lock()
		defer mu.Unlock()
		ran[spec.Tree] = spec.Args
		return checksandbox.Result{}, nil
	}
	report, err := runWith(context.Background(), Input{BaseTree: base, HeadTree: head, Scope: Scope{Changed: []string{"lib/a.rb", "lib/b.rb"}},
		Limits: checksandbox.DefaultLimits(), Runner: runner}, fakeHost(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Results) != 1 || !report.Results[0].Ran {
		t.Fatalf("results %+v", report.Results)
	}
	if got := ran[base]; !slices.Equal(got[len(got)-1:], []string{"lib/a.rb"}) || slices.Contains(got, "lib/b.rb") {
		t.Fatalf("base ran %v", got)
	}
	if got := ran[head]; !slices.Equal(got[len(got)-2:], []string{"lib/a.rb", "lib/b.rb"}) {
		t.Fatalf("head ran %v", got)
	}
}

// A toolchain the host does not have is a reason the check could not run,
// never a failure, and a runner that cannot run in one command says why.
func TestRunReportsAMissingToolchain(t *testing.T) {
	files := map[string]string{"CMakeLists.txt": "", ".clang-tidy": "", "a.c": "", "meson.build": "", "Package.swift": "", "Sources/A/A.swift": ""}
	machine := host{lookPath: func(string) (string, error) { return "", errNotInstalled }, getenv: func(string) string { return "" }, homes: []string{t.TempDir()}}
	runner := func(context.Context, checksandbox.Spec) (checksandbox.Result, error) {
		t.Fatal("a check without its toolchain ran")
		return checksandbox.Result{}, nil
	}
	report, err := runWith(context.Background(), Input{BaseTree: writeTree(t, files), HeadTree: writeTree(t, files), Scope: Scope{Changed: []string{"a.c", "Sources/A/A.swift"}},
		Limits: checksandbox.DefaultLimits(), Runner: runner}, machine)
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]string{}
	for _, result := range report.Results {
		if result.Ran {
			t.Fatalf("%s ran", result.Name)
		}
		reasons[result.Name] = result.Reason
	}
	want := map[string]string{
		"ctest":      "ctest is not installed on this machine",
		"clang-tidy": "clang-tidy is not installed on this machine",
		"swift test": "swift is not installed on this machine",
	}
	if !maps.Equal(reasons, want) {
		t.Fatalf("reasons %q", reasons)
	}
	meson := map[string]string{"meson.build": "", "a.c": ""}
	report, err = runWith(context.Background(), Input{BaseTree: writeTree(t, meson), HeadTree: writeTree(t, meson), Scope: Scope{Changed: []string{"a.c"}},
		Limits: checksandbox.DefaultLimits(), Runner: runner}, machine)
	if err != nil || len(report.Results) != 1 || report.Results[0].Ran || !strings.HasPrefix(report.Results[0].Reason, "meson test needs") {
		t.Fatalf("report %+v, %v", report, err)
	}
}

func TestResolveShowsJavaHome(t *testing.T) {
	root := t.TempDir()
	java := filepath.Join(root, "jdk")
	mvn := filepath.Join(root, "maven", "bin", "mvn")
	for _, folder := range []string{filepath.Join(java, "bin"), filepath.Dir(mvn)} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(mvn, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	machine := host{homes: []string{t.TempDir()}, getenv: func(name string) string {
		if name == "JAVA_HOME" {
			return java
		}
		return ""
	}, lookPath: func(string) (string, error) { return mvn, nil }}
	_, chain, err := machine.resolve(Check{Tool: "mvn", Stack: "java"})
	if err != nil || !slices.Contains(chain.env, "JAVA_HOME="+java) || !slices.Contains(chain.path, filepath.Join(java, "bin")) || !slices.Contains(chain.readOnly, java) ||
		!slices.Contains(chain.env, "JAVA_TOOL_OPTIONS=-Duser.home=$HOME") {
		t.Fatalf("path %v, read-only %v, env %v, %v", chain.path, chain.readOnly, chain.env, err)
	}
}

// Only Go and Python checks take model-written tests, whatever their
// format.
func TestAuthoredFrameworkIsGoAndPythonOnly(t *testing.T) {
	if got := (Check{Stack: "php", Format: FormatJUnit}).AuthoredFramework(); got != "" {
		t.Fatalf("phpunit takes %q", got)
	}
	if got := (Check{Stack: "python", Format: FormatJUnit}).AuthoredFramework(); got != "pytest" {
		t.Fatalf("pytest takes %q", got)
	}
}

func TestParseDiagnosticsOfOtherStacks(t *testing.T) {
	for _, test := range []struct {
		name   string
		stdout string
		want   map[string]string
	}{
		{name: "tsc", stdout: "src/a.ts(3,5): error TS2322: Type 'string' is not assignable to type 'number'.\n",
			want: map[string]string{"src/a.ts: error TS2322: Type 'string' is not assignable to type 'number'.": "src/a.ts:3: error TS2322: Type 'string' is not assignable to type 'number'."}},
		{name: "dotnet format", stdout: "/work/src/A.cs(4,1): error WHITESPACE: Fix whitespace formatting. [/work/src/App.csproj]\n",
			want: map[string]string{"src/A.cs: error WHITESPACE: Fix whitespace formatting.": "src/A.cs:4: error WHITESPACE: Fix whitespace formatting."}},
		{name: "maven checkstyle", stdout: "[INFO] Starting audit...\n[ERROR] src/main/java/A.java:[12,5] (javadoc) MissingJavadocMethod: Missing a Javadoc comment.\n" +
			"[ERROR] Failed to execute goal org.apache.maven.plugins:maven-checkstyle-plugin:3.3.1:check (default-cli) on project greet: You have 1 Checkstyle violation. -> [Help 1]\n",
			want: map[string]string{"src/main/java/A.java: (javadoc) MissingJavadocMethod: Missing a Javadoc comment.": "src/main/java/A.java:12: (javadoc) MissingJavadocMethod: Missing a Javadoc comment."}},
		{name: "gradle checkstyle", stdout: "[ant:checkstyle] [WARN] /work/src/main/java/A.java:3:1: Missing a Javadoc comment. [MissingJavadocType]\n",
			want: map[string]string{"src/main/java/A.java: Missing a Javadoc comment. [MissingJavadocType]": "src/main/java/A.java:3: Missing a Javadoc comment. [MissingJavadocType]"}},
		{name: "phpstan", stdout: "::error file=src/A.php,line=7,col=0::Method A::b() should return int but returns string.\n",
			want: map[string]string{"src/A.php: Method A::b() should return int but returns string.": "src/A.php:7: Method A::b() should return int but returns string."}},
		{name: "biome", stdout: "::error title=lint/suspicious/noDebugger,file=src/a.js,line=2,endLine=2,col=1,endColumn=9::This is an unexpected use of the debugger statement.\n",
			want: map[string]string{"src/a.js: This is an unexpected use of the debugger statement.": "src/a.js:2: This is an unexpected use of the debugger statement."}},
		{name: "eslint", stdout: `[{"filePath":"/work/src/a.js","messages":[{"ruleId":"no-unused-vars","severity":2,"message":"'x' is assigned a value but never used.","line":1,"column":7},` +
			`{"ruleId":null,"severity":1,"message":"File ignored because of a matching ignore pattern."}],"errorCount":1}]`,
			want: map[string]string{"src/a.js: 'x' is assigned a value but never used. (no-unused-vars)": "src/a.js:1: 'x' is assigned a value but never used. (no-unused-vars)"}},
		{name: "rubocop", stdout: "/work/lib/a.rb:3:5: C: Style/StringLiterals: Prefer single-quoted strings.\n",
			want: map[string]string{"lib/a.rb: C: Style/StringLiterals: Prefer single-quoted strings.": "lib/a.rb:3: C: Style/StringLiterals: Prefer single-quoted strings."}},
		{name: "swiftlint", stdout: "/work/Sources/A/A.swift:4:1: warning: Line Length Violation: Line should be 120 characters or less (line_length)\n",
			want: map[string]string{"Sources/A/A.swift: warning: Line Length Violation: Line should be 120 characters or less (line_length)": "Sources/A/A.swift:4: warning: Line Length Violation: Line should be 120 characters or less (line_length)"}},
		{name: "clang-tidy", stdout: "/work/src/a.c:5:3: warning: Value stored to 'x' is never read [clang-analyzer-deadcode.DeadStores]\n/work/src/a.c:5:3: note: Value stored to 'x' is never read\n2 warnings generated.\n",
			want: map[string]string{"src/a.c: warning: Value stored to 'x' is never read [clang-analyzer-deadcode.DeadStores]": "src/a.c:5: warning: Value stored to 'x' is never read [clang-analyzer-deadcode.DeadStores]"}},
		{name: "phpcs", stdout: "/work/src/A.php:3:1: error - Missing doc comment for class A\n",
			want: map[string]string{"src/A.php: error - Missing doc comment for class A": "src/A.php:3: error - Missing doc comment for class A"}},
		{name: "htmlhint", stdout: "index.html:3:5: Tag must be paired, no start tag: [ </div> ] [error/tag-pair]\n",
			want: map[string]string{"index.html: Tag must be paired, no start tag: [ </div> ] [error/tag-pair]": "index.html:3: Tag must be paired, no start tag: [ </div> ] [error/tag-pair]"}},
		{name: "actionlint", stdout: ".github/workflows/ci.yml:3:5: unexpected key \"branch\" for \"push\" section [syntax-check]\n",
			want: map[string]string{".github/workflows/ci.yml: unexpected key \"branch\" for \"push\" section [syntax-check]": ".github/workflows/ci.yml:3: unexpected key \"branch\" for \"push\" section [syntax-check]"}},
		{name: "hadolint", stdout: "hadolint:web/Dockerfile:1: DL3006 warning: Always tag the version of an image explicitly\n",
			want: map[string]string{"web/Dockerfile: DL3006 warning: Always tag the version of an image explicitly": "web/Dockerfile:1: DL3006 warning: Always tag the version of an image explicitly"}},
		{name: "shellcheck", stdout: "scripts/build.sh:4:6: warning: name is referenced but not assigned. [SC2154]\n",
			want: map[string]string{"scripts/build.sh: warning: name is referenced but not assigned. [SC2154]": "scripts/build.sh:4: warning: name is referenced but not assigned. [SC2154]"}},
		{name: "sqlfluff", stdout: "::warning title=SQLFluff,file=db/q.sql,line=2,col=1,endLine=2,endColumn=7::AM04: Query produces an unknown number of result columns. [ambiguous.column_count]\n",
			want: map[string]string{"db/q.sql: AM04: Query produces an unknown number of result columns. [ambiguous.column_count]": "db/q.sql:2: AM04: Query produces an unknown number of result columns. [ambiguous.column_count]"}},
		{name: "tflint", stdout: "main.tf:1:1: Warning - terraform \"required_version\" attribute is required (terraform_required_version)\n",
			want: map[string]string{"main.tf: Warning - terraform \"required_version\" attribute is required (terraform_required_version)": "main.tf:1: Warning - terraform \"required_version\" attribute is required (terraform_required_version)"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := parseDiagnostics([]byte(test.stdout), nil, ".", "/work", 1, nothingProvided)
			if !maps.Equal(got.located, test.want) || len(got.tests) != len(test.want) || len(got.missing) != 0 {
				t.Fatalf("located %q\ntests %v, missing %v", got.located, got.tests, got.missing)
			}
		})
	}
}

func TestMissingDependenciesOfOtherStacks(t *testing.T) {
	for _, test := range [][2]string{
		{"[ERROR] Plugin org.apache.maven.plugins:maven-surefire-plugin:3.2.5 or one of its dependencies could not be resolved: Cannot access central (https://repo.maven.apache.org/maven2) " +
			"in offline mode and the artifact org.apache.maven.plugins:maven-surefire-plugin:jar:3.2.5 has not been downloaded from it before.", "org.apache.maven.plugins:maven-surefire-plugin:jar:3.2.5"},
		{"   > No cached version of org.junit.jupiter:junit-jupiter:5.10.2 available for offline mode.", "org.junit.jupiter:junit-jupiter:5.10.2"},
		{"Downloading https://services.gradle.org/distributions/gradle-8.5-bin.zip", "https://services.gradle.org/distributions/gradle-8.5-bin.zip"},
		{"error NU1101: Unable to find package xunit. No packages exist with this id in source(s): nuget.org", "xunit"},
		{"/src/App.csproj : error NU1301: Unable to load the service index for source https://api.nuget.org/v3/index.json. [/src/App.sln]", "https://api.nuget.org/v3/index.json"},
		{"kernel_require.rb:85:in `require': cannot load such file -- rspec/core (LoadError)", "rspec/core"},
		{"Could not find gem 'rspec (~> 3.12)' in locally installed gems.", "rspec (~> 3.12)"},
		{`Cannot open bootstrap script "vendor/autoload.php"`, "vendor/autoload.php"},
		{`  Could not find a package configuration file provided by "GTest" with any of`, "GTest"},
	} {
		if got := missingDependencies([]byte(test[0])); !slices.Equal(got, []string{test[1]}) {
			t.Errorf("%q: got %v, want %s", test[0], got, test[1])
		}
	}
}

// A JUnit runner other than pytest that wrote no report gives one result
// from its exit status, as a makefile target does.
func TestRunOnceFallsBackToTheExitStatusWithoutAReport(t *testing.T) {
	check := Check{Name: "ctest", Stack: "c", Tool: "ctest", Format: FormatJUnit, Report: "ctest-report.xml"}
	for exitCode, want := range map[int]Outcome{0: Pass, 8: Fail} {
		runner := func(context.Context, checksandbox.Spec) (checksandbox.Result, error) {
			return checksandbox.Result{ExitCode: exitCode}, nil
		}
		parsed, problem := runOnce(context.Background(), runner, checksandbox.Spec{}, check, newTrees(t.TempDir(), t.TempDir()))
		if problem != nil || !maps.Equal(parsed.tests, map[string]Outcome{"ctest": want}) {
			t.Fatalf("exit %d: tests %v, problem %+v", exitCode, parsed, problem)
		}
	}
}

// Swift Testing's report, beside the XCTest one, adds its tests.
func TestRunOnceReadsTheExtraJUnitReports(t *testing.T) {
	check := Check{Name: "swift test", Stack: "swift", Tool: "swift", Format: FormatJUnit, Report: "swift-report.xml", ExtraReports: []string{"swift-report-swift-testing.xml"}}
	xctest := []byte(`<testsuites><testsuite name="xctest"><testcase classname="GreetTests.GreeterTests" name="testGreet" /></testsuite></testsuites>`)
	swiftTesting := []byte(`<testsuites><testsuite name="swift-testing"><testcase classname="GreetTests" name="excited()"><failure message="Expectation failed" /></testcase></testsuite></testsuites>`)
	runner := func(context.Context, checksandbox.Spec) (checksandbox.Result, error) {
		return checksandbox.Result{ExitCode: 1, Report: xctest, ExtraReports: [][]byte{swiftTesting}}, nil
	}
	parsed, problem := runOnce(context.Background(), runner, checksandbox.Spec{}, check, newTrees(t.TempDir(), t.TempDir()))
	want := map[string]Outcome{"GreetTests.GreeterTests::testGreet": Pass, "GreetTests::excited()": Fail}
	if problem != nil || !maps.Equal(parsed.tests, want) {
		t.Fatalf("tests %v, problem %+v", parsed, problem)
	}
	// Only Swift Testing's report was written.
	runner = func(context.Context, checksandbox.Spec) (checksandbox.Result, error) {
		return checksandbox.Result{ExitCode: 1, ExtraReports: [][]byte{swiftTesting}}, nil
	}
	parsed, problem = runOnce(context.Background(), runner, checksandbox.Spec{}, check, newTrees(t.TempDir(), t.TempDir()))
	if problem != nil || !maps.Equal(parsed.tests, map[string]Outcome{"GreetTests::excited()": Fail}) {
		t.Fatalf("tests %v, problem %+v", parsed, problem)
	}
}
