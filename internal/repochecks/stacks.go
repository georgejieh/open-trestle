package repochecks

import (
	"bytes"
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/repoprofile"
)

// repo is a tree that detection reads: its files, slash-separated and
// sorted, their contents, and the tools its CI, task runners, hooks and
// configuration files use.
type repo struct {
	files      []string
	readFile   func(string) []byte
	fileExists func(string) bool
	// used maps each tool the repository uses to the files that name it.
	used map[string][]string
	// readFileStart reads at most limit bytes and one more of a file.
	readFileStart func(name string, limit int64) []byte
	// consulted, when set, collects the files that detection reads or looks
	// for, which are the files a check is detected from.
	consulted *[]string
}

func (r repo) note(names ...string) {
	if r.consulted != nil {
		*r.consulted = append(*r.consulted, names...)
	}
}

// mark and since give the files consulted after a point of detection.
func (r repo) mark() int {
	if r.consulted == nil {
		return 0
	}
	return len(*r.consulted)
}

func (r repo) since(mark int) []string {
	if r.consulted == nil {
		return nil
	}
	return slices.Clone((*r.consulted)[mark:])
}

// quiet is the tree without collecting what it consults, for reading the
// files a check runs on rather than the files it is detected from.
func (r repo) quiet() repo {
	r.consulted = nil
	return r
}

func (r repo) read(name string) []byte {
	r.note(name)
	return r.readFile(name)
}

func (r repo) exists(name string) bool {
	r.note(name)
	return r.fileExists(name)
}

func (r repo) readStart(name string, limit int64) []byte {
	r.note(name)
	return r.readFileStart(name, limit)
}

// usesTool reports whether a file of the repository names tool.
func (r repo) usesTool(tool string) bool {
	r.note(r.used[tool]...)
	return len(r.used[tool]) > 0
}

// has reports whether the tree has one of the files.
func (r repo) has(names ...string) bool {
	for _, name := range names {
		r.note(name)
		if _, found := slices.BinarySearch(r.files, name); found {
			return true
		}
	}
	return false
}

// detected is a detected check with its key, which names the same check on
// either tree: its stack, its row in stacks and its folder. Sources are the
// files its detection read or looked for.
type detected struct {
	check   Check
	key     string
	sources []string
}

func checkKey(stack, row, dir string) string {
	return stack + "\x00" + row + "\x00" + dir
}

// found pairs the checks of one row with the files consulted since mark and
// the shared sources.
func (r repo) found(stack, row string, checks []Check, mark int, shared []string) []detected {
	sources := slices.Concat(shared, r.since(mark))
	values := make([]detected, len(checks))
	for index, check := range checks {
		values[index] = detected{check: check, key: checkKey(stack, row, check.Dir), sources: sources}
	}
	return values
}

// find reports whether a file of the tree matches, as a file a check is
// detected from.
func (r repo) find(match func(string) bool) bool {
	index := slices.IndexFunc(r.files, match)
	if index < 0 {
		return false
	}
	r.note(r.files[index])
	return true
}

// hasEnding reports whether a file of the tree ends with one of endings.
func (r repo) hasEnding(endings ...string) bool {
	return slices.ContainsFunc(r.files, func(file string) bool { return endsWith(file, endings) })
}

// mentions reports whether one of the files holds text.
func (r repo) mentions(text string, names ...string) bool {
	for _, name := range names {
		if r.has(name) && strings.Contains(string(r.read(name)), text) {
			return true
		}
	}
	return false
}

func endsWith(file string, endings []string) bool {
	return slices.ContainsFunc(endings, func(ending string) bool { return strings.HasSuffix(file, ending) })
}

// stack is one language ecosystem's checks. They run when a changed or
// dependent file ends with one of changes and, when present is set, the
// tree has the stack.
type stack struct {
	name    string
	changes []string
	present func(repo) bool
	// custom detects the checks that rows cannot describe.
	custom  func(repo, Scope) []detected
	tests   []testRunner
	linters []linter
}

// testRunner runs a stack's tests. Of a stack's runners, the first one the
// tree has runs.
type testRunner struct {
	name string
	has  func(repo) bool
	// changes, when set, replace the stack's for this runner.
	changes []string
	tool    string
	args    []string
	// command, when set, gives the tool and arguments for the tree in place
	// of tool and args.
	command func(repo) (string, []string)
	// dirs, when set, lists the folders the runner runs in, one check each;
	// otherwise it runs in the tree root.
	dirs   func(repo) []string
	format Format
	report string
	// extraReports are further JUnit reports the runner may write beside
	// report.
	extraReports []string
	// selects, when set, picks the scope's test files that the runner is
	// limited to; they follow args. Without one in scope the whole suite
	// runs.
	selects func(string) bool
	// missing, when set, says why the runner cannot run in the sandbox.
	missing string
}

// linter is a linter or type checker, with arguments that keep it offline,
// leave the tree unchanged, keep its caches in the sandbox and print one
// line per diagnostic. It runs when the repository uses it: repoprofile
// names tool, the tree has one of configs, or configured reports it.
type linter struct {
	tool, name, program string
	args                []string
	configs             []string
	configured          func(repo) bool
	// command, when set, gives the program and arguments for the tree in
	// place of program and args.
	command func(repo) (string, []string)
	// files, when set, are the endings of the scope's files the linter is
	// limited to; they follow args. Without one in scope it runs with whole
	// after args instead, or not at all when needsFiles is set.
	files      []string
	whole      []string
	needsFiles bool
	// selects, when set, picks the scope's files the linter is limited to in
	// place of files and the stack's changes; the linter runs only when it
	// picks one.
	selects func(repo, string) bool
	// inFolders runs the linter once in each folder of its files, without
	// naming the files.
	inFolders bool
	// install says how to install the tool when the host does not have it.
	install string
}

func (l linter) uses(r repo) bool {
	return l.tool != "" && r.usesTool(l.tool) || r.has(l.configs...) || l.configured != nil && l.configured(r)
}

// detect lists the stack's checks for the tree, restricted to scope. A test
// runner's sources include those of the runners tried before it, since they
// decide which one runs.
func (s stack) detect(r repo, scope Scope) []detected {
	start := r.mark()
	if s.present != nil && !s.present(r) {
		return nil
	}
	present := r.since(start)
	var found []detected
	if s.custom != nil {
		found = s.custom(r, scope)
	}
	tried := r.mark()
	for _, runner := range s.tests {
		if !runner.has(r) {
			continue
		}
		changes := runner.changes
		if changes == nil {
			changes = s.changes
		}
		if touches(scope, changes...) {
			found = append(found, r.found(s.name, runner.name, runner.checks(s.name, r, scope), tried, present)...)
		}
		break
	}
	touched := touches(scope, s.changes...)
	for _, linter := range s.linters {
		mark := r.mark()
		if !linter.uses(r) || linter.selects == nil && !touched && !slices.ContainsFunc(scope.paths(), func(file string) bool { return slices.Contains(linter.configs, file) }) {
			continue
		}
		found = append(found, r.found(s.name, linter.name, linter.checks(s.name, r, scope), mark, present)...)
	}
	return found
}

func (t testRunner) checks(stackName string, r repo, scope Scope) []Check {
	tool, args := t.tool, t.args
	if t.command != nil {
		tool, args = t.command(r)
	}
	var selected []string
	if t.selects != nil {
		selected = selectFiles(scope, t.selects)
	}
	dirs := []string{"."}
	if t.dirs != nil {
		dirs = t.dirs(r)
	}
	var checks []Check
	for _, dir := range dirs {
		name := t.name
		if dir != "." {
			name += " (in " + dir + ")"
		}
		checks = append(checks, Check{Name: name, Stack: stackName, Tool: tool, Dir: dir, Args: args, Packages: selected, Format: t.format, Report: t.report, ExtraReports: t.extraReports, Missing: t.missing})
	}
	return checks
}

func (l linter) checks(stackName string, r repo, scope Scope) []Check {
	program, args := l.program, l.args
	if l.command != nil {
		program, args = l.command(r)
	}
	check := Check{Name: l.name, Stack: stackName, Tool: program, Dir: ".", Args: args, Format: FormatDiagnostics, Install: l.install}
	keep := func(file string) bool { return endsWith(file, l.files) }
	switch {
	case l.selects != nil:
		keep = func(file string) bool { return l.selects(r.quiet(), file) }
	case l.files == nil:
		return []Check{check}
	}
	check.Packages = selectFiles(scope, keep)
	switch {
	case len(check.Packages) == 0 && (l.needsFiles || l.selects != nil):
		return nil
	case len(check.Packages) == 0:
		check.Args = append(slices.Clip(args), l.whole...)
	case l.inFolders:
		return folderChecks(check)
	}
	return []Check{check}
}

// folderChecks runs check once in each folder of its files, on the whole
// folder.
func folderChecks(check Check) []Check {
	var dirs []string
	for _, file := range check.Packages {
		dirs = append(dirs, path.Dir(file))
	}
	slices.Sort(dirs)
	var checks []Check
	for _, dir := range slices.Compact(dirs) {
		folder := check
		folder.Dir, folder.Packages = dir, nil
		if dir != "." {
			folder.Name += " (in " + dir + ")"
		}
		checks = append(checks, folder)
	}
	return checks
}

// selectFiles returns the changed and dependent files that keep accepts,
// sorted, leaving out folders that never hold the repository's own code.
func selectFiles(scope Scope, keep func(string) bool) []string {
	var selected []string
	for _, file := range scope.paths() {
		if keep(file) && !slices.ContainsFunc(strings.Split(path.Dir(file), "/"), func(folder string) bool { return skippedFolders[folder] }) {
			selected = append(selected, file)
		}
	}
	slices.Sort(selected)
	return slices.Compact(selected)
}

var (
	nodeFiles    = []string{".js", ".mjs", ".cjs", ".ts", ".mts", ".cts", ".jsx", ".tsx"}
	cSources     = []string{".c", ".cc", ".cpp", ".cxx"}
	htmlFiles    = []string{".html", ".htm"}
	makefiles    = []string{"GNUmakefile", "makefile", "Makefile"}
	gradleBuilds = []string{"build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts"}
)

// gradleWrapper is the wrapper's launcher, which java runs as gradlew does.
const gradleWrapper = "gradle/wrapper/gradle-wrapper.jar"

// stacks are the checks of every stack, in the order they run.
var stacks = []stack{
	{name: "go", custom: detectGo},
	{name: "node", changes: append(slices.Clone(nodeFiles), "package.json"), custom: nodeTest, linters: []linter{
		{name: "eslint", program: "eslint", args: []string{"--format", "json"}, files: nodeFiles, whole: []string{"."},
			configs: []string{"eslint.config.js", "eslint.config.mjs", "eslint.config.cjs", "eslint.config.ts", "eslint.config.mts", "eslint.config.cts",
				".eslintrc", ".eslintrc.js", ".eslintrc.cjs", ".eslintrc.json", ".eslintrc.yml", ".eslintrc.yaml"},
			configured: func(r repo) bool { return r.mentions(`"eslintConfig"`, "package.json") }},
		{name: "tsc --noEmit", program: "tsc", args: []string{"--noEmit", "--pretty", "false", "-p", "."}, configs: []string{"tsconfig.json"}},
		{name: "biome lint", program: "biome", args: []string{"lint", "--reporter=github", "--colors=off"}, files: nodeFiles, whole: []string{"."},
			configs: []string{"biome.json", "biome.jsonc"}},
	}},
	{name: "python", changes: []string{".py", "pyproject.toml", "setup.cfg", "pytest.ini", "tox.ini", "ruff.toml", "mypy.ini", ".flake8"},
		tests: []testRunner{
			{name: "pytest", has: func(r repo) bool { return hasPythonTests(r) && pytestConfigured(r) }, changes: pythonTestChanges,
				tool: "python", args: []string{"-m", "pytest", "-p", "no:cacheprovider", "-q", "--junitxml=$TMPDIR/pytest-report.xml"}, format: FormatJUnit, report: "pytest-report.xml"},
			{name: "python -m unittest", has: hasPythonTests, changes: pythonTestChanges,
				tool: "python", args: []string{"-m", "unittest", "discover", "-v", "-b"}, format: FormatUnittest},
		},
		linters: []linter{
			{tool: "ruff", name: "ruff check", program: "ruff", args: []string{"check", "--no-cache", "--no-fix", "--output-format=concise", "--quiet", "."}},
			{tool: "flake8", name: "flake8", program: "flake8", args: []string{"."}},
			{tool: "mypy", name: "mypy", program: "mypy", args: []string{"--cache-dir=$TMPDIR/mypy-cache", "--no-error-summary", "--no-pretty", "--no-color-output", "."}},
		}},
	{name: "rust", changes: []string{".rs", "Cargo.toml", "Cargo.lock", "clippy.toml"}, present: func(r repo) bool { return r.has("Cargo.toml") },
		tests:   []testRunner{{name: "cargo test", has: func(repo) bool { return true }, tool: "cargo", args: []string{"test", "--offline"}, format: FormatLibtest}},
		linters: []linter{{tool: "clippy", name: "cargo clippy", program: "cargo", args: []string{"clippy", "--offline", "--message-format=short"}}}},
	{name: "c", changes: append(slices.Clone(cSources), ".h", ".hh", ".hpp", ".hxx", "CMakeLists.txt", ".cmake", "meson.build", "makefile", "Makefile"),
		present: func(r repo) bool { return r.hasEnding(cSources...) },
		tests: []testRunner{
			{name: "ctest", has: func(r repo) bool { return r.has("CMakeLists.txt") }, command: ctest, format: FormatJUnit, report: "ctest-report.xml"},
			{name: "meson test", has: func(r repo) bool { return r.has("meson.build") }, tool: "meson",
				missing: "meson test needs the build folder that meson setup creates first, and a check runs one command"},
			{name: "make test", has: func(r repo) bool { return makeTarget(r, "test") }, tool: "make", args: []string{"test"}, format: FormatExit},
			{name: "make check", has: func(r repo) bool { return makeTarget(r, "check") }, tool: "make", args: []string{"check"}, format: FormatExit},
		},
		linters: []linter{
			{name: "clang-tidy", program: "clang-tidy", args: []string{"--quiet"}, configs: []string{".clang-tidy"}, files: cSources, needsFiles: true},
			{tool: "cppcheck", name: "cppcheck", program: "cppcheck", args: []string{"--quiet", "--template=gcc"}, files: cSources, needsFiles: true},
		}},
	{name: "csharp", changes: []string{".cs", ".csproj", ".sln", ".slnx", ".props", ".targets"},
		tests: []testRunner{{name: "dotnet test", has: func(r repo) bool { return len(dotnetTestDirs(r)) > 0 }, dirs: dotnetTestDirs,
			tool: "dotnet", args: []string{"test", "--nologo"}, format: FormatExit}},
		linters: []linter{{name: "dotnet format whitespace", program: "dotnet", args: []string{"format", "whitespace", "--folder", "--verify-no-changes", "--include"},
			configured: editorconfigCoversCSharp, files: []string{".cs"}, needsFiles: true}}},
	{name: "java", changes: append([]string{".java", "pom.xml", "gradle.properties"}, gradleBuilds...),
		tests: []testRunner{
			{name: "mvn test", has: func(r repo) bool { return r.has("pom.xml") }, tool: "mvn", args: []string{"-o", "-B", "-q", "test"}, format: FormatExit},
			{name: "gradle test", has: func(r repo) bool { return r.has(gradleBuilds...) }, command: gradle("--offline", "--no-daemon", "-q", "test"), format: FormatExit},
		},
		linters: []linter{
			{name: "mvn checkstyle:check", program: "mvn", args: []string{"-o", "-B", "checkstyle:check"},
				configured: func(r repo) bool { return r.mentions("maven-checkstyle-plugin", "pom.xml") }},
			{name: "mvn spotbugs:check", program: "mvn", args: []string{"-o", "-B", "compile", "spotbugs:check"},
				configured: func(r repo) bool { return r.mentions("spotbugs-maven-plugin", "pom.xml") }},
			{name: "gradle checkstyle", command: gradle("--offline", "--no-daemon", "checkstyleMain", "checkstyleTest"),
				configured: func(r repo) bool { return r.mentions("checkstyle", gradleBuilds...) }},
			{name: "gradle spotbugs", command: gradle("--offline", "--no-daemon", "spotbugsMain"),
				configured: func(r repo) bool { return r.mentions("com.github.spotbugs", gradleBuilds...) }},
		}},
	{name: "php", changes: []string{".php", "composer.json", "composer.lock", "phpunit.xml", "phpunit.xml.dist", "phpunit.dist.xml"},
		tests: []testRunner{
			{name: "phpunit", has: func(r repo) bool { return r.exists("vendor/bin/phpunit") },
				tool: "php", args: []string{"vendor/bin/phpunit", "--log-junit", "$TMPDIR/phpunit-report.xml"}, format: FormatJUnit, report: "phpunit-report.xml"},
			{name: "composer test", has: func(r repo) bool { return r.has("composer.json") && hasScript(r.read("composer.json"), "test") },
				tool: "composer", args: []string{"--no-interaction", "test"}, format: FormatExit},
			{name: "phpunit", has: func(r repo) bool {
				return r.has("phpunit.xml", "phpunit.xml.dist", "phpunit.dist.xml") || r.mentions(`"phpunit/phpunit"`, "composer.json")
			}, tool: "phpunit", args: []string{"--log-junit", "$TMPDIR/phpunit-report.xml"}, format: FormatJUnit, report: "phpunit-report.xml"},
		},
		linters: []linter{
			{name: "phpstan", program: "phpstan", args: []string{"analyse", "--no-progress", "--no-interaction", "--memory-limit=1G", "--error-format=github"},
				configs: []string{"phpstan.neon", "phpstan.neon.dist", "phpstan.dist.neon"}, files: []string{".php"}},
			{name: "psalm", program: "psalm", args: []string{"--no-cache", "--no-progress", "--output-format=github"},
				configs: []string{"psalm.xml", "psalm.xml.dist"}, files: []string{".php"}},
			{name: "phpcs", program: "phpcs", args: []string{"-q", "--no-cache", "--no-colors", "--report=emacs"},
				configs: []string{"phpcs.xml", "phpcs.xml.dist", ".phpcs.xml", ".phpcs.xml.dist"}, files: []string{".php"}},
		}},
	{name: "ruby", changes: []string{".rb", ".rake", ".gemspec", "Gemfile", "Gemfile.lock", "Rakefile", ".rspec"},
		tests: []testRunner{
			{name: "rspec", has: func(r repo) bool { return r.has(".rspec") || r.hasEnding("_spec.rb") }, tool: "rspec", format: FormatExit,
				selects: func(file string) bool { return strings.HasSuffix(file, "_spec.rb") }},
			{name: "rake test", has: func(r repo) bool { return r.has("Rakefile") && rakeTestTask.Match(r.read("Rakefile")) },
				tool: "rake", args: []string{"test"}, format: FormatExit},
		},
		linters: []linter{{tool: "rubocop", name: "rubocop", program: "rubocop", args: []string{"--format", "emacs", "--cache", "false", "--force-exclusion"},
			configs: []string{".rubocop.yml"}, files: []string{".rb", ".rake", ".gemspec", "Gemfile", "Rakefile"}}}},
	{name: "swift", changes: []string{".swift", "Package.swift", "Package.resolved"},
		tests: []testRunner{{name: "swift test", has: func(r repo) bool { return r.has("Package.swift") },
			tool: "swift", args: []string{"test", "--parallel", "--xunit-output", "$TMPDIR/swift-report.xml"}, format: FormatJUnit, report: "swift-report.xml",
			// Swift Testing writes its results beside the XCTest report.
			extraReports: []string{"swift-report-swift-testing.xml"}}},
		linters: []linter{{name: "swiftlint", program: "swiftlint", args: []string{"lint", "--quiet", "--no-cache", "--force-exclude", "--reporter", "xcode"},
			configs: []string{".swiftlint.yml"}, files: []string{".swift"}}}},
	{name: "html", changes: htmlFiles, linters: []linter{
		{name: "htmlhint", program: "htmlhint", args: []string{"--format", "unix"}, configs: []string{".htmlhintrc"}, files: htmlFiles},
		{name: "html-validate", program: "html-validate", args: []string{"--formatter", "text"}, files: htmlFiles, whole: []string{"."},
			configs: []string{".htmlvalidate.json", ".htmlvalidate.js", ".htmlvalidate.mjs", ".htmlvalidate.cjs",
				"html-validate.config.js", "html-validate.config.mjs", "html-validate.config.cjs"}},
	}},
	// The linters of file kinds run when the change has a file of their kind,
	// sqlfluff only with a dialect. "--" ends their options, so a file name
	// is never read as one.
	{name: "github-actions", linters: []linter{{name: "actionlint", program: "actionlint", args: []string{"-oneline", "-no-color", "--"},
		configured: always, selects: isWorkflow, install: "install it with go install github.com/rhysd/actionlint/cmd/actionlint@latest"}}},
	{name: "docker", linters: []linter{{name: "hadolint", program: "hadolint", args: []string{"--no-color", "--format", "gnu", "--"},
		configured: always, selects: isDockerfile, install: "install it from https://github.com/hadolint/hadolint/releases"}}},
	{name: "shell", linters: []linter{{name: "shellcheck", program: "shellcheck", args: []string{"--format=gcc", "--severity=warning", "--"},
		configured: always, selects: isShellScript, install: "install it with your package manager, for example apt install shellcheck or brew install shellcheck"}}},
	{name: "sql", linters: []linter{{name: "sqlfluff lint", program: "sqlfluff", args: []string{"lint", "--format", "github-annotation-native", "--nocolor", "--disable-progress-bar", "--"},
		configured: sqlfluffDialect, selects: func(_ repo, file string) bool { return strings.HasSuffix(file, ".sql") }, install: "install it with pip install sqlfluff"}}},
	{name: "terraform", linters: []linter{{name: "tflint", program: "tflint", args: []string{"--format=compact", "--no-color"},
		configured: always, selects: func(_ repo, file string) bool { return strings.HasSuffix(file, ".tf") }, inFolders: true,
		install: "install it from https://github.com/terraform-linters/tflint/releases"}}},
	{name: AdvisoryStack, custom: detectAdvisories},
}

func always(repo) bool { return true }

// isWorkflow reports whether file is a GitHub Actions workflow.
func isWorkflow(_ repo, file string) bool {
	return path.Dir(file) == ".github/workflows" && endsWith(file, []string{".yml", ".yaml"})
}

// isDockerfile reports whether file is a Dockerfile, leaving out the
// .dockerignore file that may sit beside one.
func isDockerfile(_ repo, file string) bool {
	base := path.Base(file)
	return base == "Dockerfile" || strings.HasSuffix(base, ".Dockerfile") || strings.HasPrefix(base, "Dockerfile.") && !strings.HasSuffix(base, ".dockerignore")
}

// maxShebang is the longest first line read for a shebang, the length
// Linux reads.
const maxShebang = 256

var shells = map[string]bool{"sh": true, "bash": true, "dash": true, "ksh": true}

// isShellScript reports whether file ends with .sh or its first line is a
// shebang for one of shells, directly or through env. Only the first
// maxShebang bytes are read, and a longer first line is not a shebang.
func isShellScript(r repo, file string) bool {
	if strings.HasSuffix(file, ".sh") {
		return true
	}
	if !r.has(file) {
		return false
	}
	return shellShebang(r.readStart(file, maxShebang))
}

func shellShebang(start []byte) bool {
	line, _, found := bytes.Cut(start, []byte("\n"))
	if !found && len(start) > maxShebang {
		return false
	}
	interpreter, ok := bytes.CutPrefix(line, []byte("#!"))
	if !ok {
		return false
	}
	fields := strings.Fields(string(interpreter))
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "/") {
		return false
	}
	if path.Base(fields[0]) != "env" {
		return shells[path.Base(fields[0])]
	}
	for _, field := range fields[1:] {
		if !strings.HasPrefix(field, "-") && !strings.Contains(field, "=") {
			return shells[field]
		}
	}
	return false
}

// sqlfluffConfigs are the files and sections where sqlfluff reads its
// settings.
var sqlfluffConfigs = [][2]string{{".sqlfluff", "sqlfluff"}, {"pyproject.toml", "tool.sqlfluff.core"}, {"setup.cfg", "sqlfluff"}, {"tox.ini", "sqlfluff"}}

var dialectSetting = regexp.MustCompile(`^\s*dialect\s*[=:]\s*["']?\w`)

// sqlfluffDialect reports whether a root sqlfluff configuration sets a
// dialect, which sqlfluff lint needs. A file larger than
// repoprofile.MaxFileBytes is ignored.
func sqlfluffDialect(r repo) bool {
	for _, config := range sqlfluffConfigs {
		if !r.has(config[0]) {
			continue
		}
		text := r.readStart(config[0], repoprofile.MaxFileBytes)
		if len(text) > repoprofile.MaxFileBytes {
			continue
		}
		section := false
		for _, line := range strings.Split(string(text), "\n") {
			if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "[") {
				section = strings.HasPrefix(trimmed, "["+config[1]+"]")
			} else if section && dialectSetting.MatchString(line) {
				return true
			}
		}
	}
	return false
}

var pythonTestChanges = []string{".py", "pyproject.toml", "setup.cfg", "pytest.ini", "tox.ini"}

func hasPythonTests(r repo) bool { return slices.ContainsFunc(r.files, isPythonTest) }

func pytestConfigured(r repo) bool {
	return r.has("pytest.ini") || r.find(func(file string) bool { return path.Base(file) == "conftest.py" }) ||
		r.mentions("[tool.pytest", "pyproject.toml") || r.mentions("[tool:pytest]", "setup.cfg") || r.mentions("[pytest]", "tox.ini")
}

var cmakeProject = regexp.MustCompile(`(?i)\bproject\s*\(\s*([\w.+-]+)`)

// ctest configures, builds and tests the CMake project in one command, in
// a build folder in the sandbox's temporary folder, and writes a JUnit
// report.
func ctest(r repo) (string, []string) {
	args := []string{"--build-and-test", ".", "$TMPDIR/ctest-build", "--build-generator", "Unix Makefiles"}
	if match := cmakeProject.FindSubmatch(r.read("CMakeLists.txt")); match != nil {
		args = append(args, "--build-project", string(match[1]))
	}
	return "ctest", append(args, "--test-command", "ctest", "--output-junit", "$TMPDIR/ctest-report.xml")
}

// makeTarget reports whether the tree's makefile has target.
func makeTarget(r repo, target string) bool {
	rule := regexp.MustCompile(`(?m)^` + target + `\s*:(?:[^=]|$)`)
	for _, name := range makefiles {
		if r.has(name) {
			return rule.Match(r.read(name))
		}
	}
	return false
}

// dotnetTestDirs are the folders dotnet test runs in: the root when it has
// a solution, otherwise each project that references the test SDK.
func dotnetTestDirs(r repo) []string {
	var dirs []string
	for _, file := range r.files {
		if !strings.Contains(file, "/") && (strings.HasSuffix(file, ".sln") || strings.HasSuffix(file, ".slnx")) {
			r.note(file)
			return []string{"."}
		}
		if strings.HasSuffix(file, ".csproj") && strings.Contains(string(r.read(file)), "Microsoft.NET.Test.Sdk") {
			dirs = append(dirs, path.Dir(file))
		}
	}
	return dirs
}

var editorconfigCSharp = regexp.MustCompile(`(?m)^\s*\[[^\]\n]*\bcs\b[^\]\n]*\]`)

// editorconfigCoversCSharp reports whether the root .editorconfig has a
// section for C# files, which dotnet format reads.
func editorconfigCoversCSharp(r repo) bool {
	return r.has(".editorconfig") && editorconfigCSharp.Match(r.read(".editorconfig"))
}

// gradle runs Gradle with args through the repository's wrapper when it
// has one, as gradlew would, and through the installed gradle otherwise.
func gradle(args ...string) func(repo) (string, []string) {
	return func(r repo) (string, []string) {
		if r.has(gradleWrapper) {
			return "java", append([]string{"-cp", gradleWrapper, "org.gradle.wrapper.GradleWrapperMain"}, args...)
		}
		return "gradle", args
	}
}

var rakeTestTask = regexp.MustCompile(`\bTestTask\b|(?m)^\s*task\s*\(?\s*:test\b`)

// hasScript reports whether a package.json or composer.json manifest
// declares the script, whose value may be a string or a list.
func hasScript(manifest []byte, name string) bool {
	var parsed struct{ Scripts map[string]json.RawMessage }
	if json.Unmarshal(manifest, &parsed) != nil {
		return false
	}
	_, ok := parsed.Scripts[name]
	return ok
}
