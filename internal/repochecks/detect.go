package repochecks

import (
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/georgejieh/open-trestle/repoindex"
	"github.com/georgejieh/open-trestle/repoprofile"
)

// Check is one command detected from a repository's tree.
type Check struct {
	// Name is what the walkthrough shows, for example "go test ./a ./b".
	Name  string
	Stack string
	// Tool is the program, found on the host's PATH and shown read-only.
	Tool string
	// Dir is the working directory, slash-separated and relative to the
	// tree root.
	Dir  string
	Args []string
	// Packages are the Go package patterns, or the files a check is limited
	// to, which follow Args. Each tree runs only those it has, so a package
	// or file added on head is new there.
	Packages []string
	// FileFlag, when set, goes before each file of Packages in the same
	// argument, so no file name is read as an option of its own.
	FileFlag string
	// Vendored is set for a Go module with a vendor/modules.txt file, whose
	// dependencies come from its vendor folder.
	Vendored bool
	Format   Format
	// Report is the report file, relative to the sandbox's temporary
	// folder, that Args ask the runner to write. ExtraReports are further
	// JUnit reports the runner may write beside it.
	Report       string
	ExtraReports []string
	// Missing, when set, says why the check cannot run before it is tried.
	Missing string
	// Install, when set, says how to install Tool, for the reason given when
	// the host does not have it.
	Install string
}

// Scope restricts checks to the changed area.
type Scope struct {
	// Changed are the files the change adds, removes or modifies,
	// slash-separated.
	Changed []string
	// Dependents are files that depend on the changed ones, from the
	// repository index, slash-separated.
	Dependents []string
}

func (scope Scope) paths() []string {
	return append(append([]string{}, scope.Changed...), scope.Dependents...)
}

// skippedFolders never hold the repository's own checks.
var skippedFolders = map[string]bool{".git": true, "node_modules": true, "vendor": true, "testdata": true, ".venv": true, "venv": true, "target": true, "__pycache__": true}

// Detect lists the checks for the tree at root, restricted to scope.
func Detect(root string, scope Scope) ([]Check, error) {
	found, err := detect(root, scope)
	if err != nil {
		return nil, err
	}
	var checks []Check
	for _, value := range found {
		checks = append(checks, value.check)
	}
	return checks, nil
}

// detect lists the checks for the tree at root, restricted to scope, each
// with its key and the files it is detected from.
func detect(root string, scope Scope) ([]detected, error) {
	files, err := listFiles(root)
	if err != nil {
		return nil, err
	}
	read := func(name string) []byte {
		data, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		return data
	}
	exists := func(name string) bool { return isFile(filepath.Join(root, filepath.FromSlash(name))) }
	readStart := func(name string, limit int64) []byte {
		data, _ := readBounded(filepath.Join(root, filepath.FromSlash(name)), limit)
		return data
	}
	tree := repo{files: files, readFile: read, fileExists: exists, used: usedTools(root, files), readFileStart: readStart, consulted: &[]string{}}
	var found []detected
	for _, stack := range stacks {
		found = append(found, stack.detect(tree, scope)...)
	}
	return found, nil
}

// usedTools maps the tools that the repository's CI, task runners, hooks or
// configuration files use, as repoprofile reads them, to those files.
func usedTools(root string, files []string) map[string][]string {
	entries := make([]repoindex.FileEntry, len(files))
	for index, file := range files {
		// ConfigPaths reads only entries with content, which every listed
		// file has.
		entries[index] = repoindex.FileEntry{Path: file, Object: "file"}
	}
	contents := map[string][]byte{}
	for _, name := range repoprofile.ConfigPaths(entries) {
		if data, err := readBounded(filepath.Join(root, filepath.FromSlash(name)), repoprofile.MaxFileBytes); err == nil {
			contents[name] = data
		}
	}
	used := map[string][]string{}
	for _, check := range repoprofile.Detect(nil, nil, contents).Checks {
		if !slices.Contains(used[check.Tool], check.Path) {
			used[check.Tool] = append(used[check.Tool], check.Path)
		}
	}
	return used
}

// readBounded reads at most limit bytes and one more of a file, so a larger
// file is seen to be too large without being held.
func readBounded(name string, limit int64) ([]byte, error) {
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, limit+1))
}

var goLinters = []linter{
	{tool: "staticcheck", name: "staticcheck", program: "staticcheck"},
	{tool: "golangci-lint", name: "golangci-lint run", program: "golangci-lint", args: []string{"run", "--fix=false", "--new=false", "--path-mode=abs", "--max-issues-per-linter=0", "--max-same-issues=0",
		"--output.text.path=stdout", "--output.text.print-issued-lines=false", "--output.text.colors=false", "--show-stats=false"}},
}

// listFiles returns the tree's files, slash-separated and sorted.
func listFiles(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && name != root && skippedFolders[entry.Name()] {
			return filepath.SkipDir
		}
		if entry.Type().IsRegular() {
			relative, err := filepath.Rel(root, name)
			if err != nil {
				return err
			}
			files = append(files, filepath.ToSlash(relative))
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}

// detectGo detects each module's checks from its go.mod file.
func detectGo(tree repo, scope Scope) []detected {
	var modules []string
	packages := map[string]bool{}
	for _, file := range tree.files {
		if path.Base(file) == "go.mod" {
			modules = append(modules, path.Dir(file))
		}
		if strings.HasSuffix(file, ".go") {
			packages[path.Dir(file)] = true
		}
	}
	// Deepest module first, so each file belongs to its nearest module.
	sort.Slice(modules, func(i, j int) bool { return len(modules[i]) > len(modules[j]) })
	targets := map[string][]string{}
	for _, file := range scope.paths() {
		if base := path.Base(file); base == "go.mod" || base == "go.sum" || base == "go.work" || base == "go.work.sum" {
			if slices.Contains(modules, path.Dir(file)) {
				targets[path.Dir(file)] = append(targets[path.Dir(file)], "./...")
			}
			continue
		}
		if !strings.HasSuffix(file, ".go") || !packages[path.Dir(file)] {
			continue
		}
		if module, ok := nearest(modules, file); ok {
			targets[module] = append(targets[module], packagePattern(module, path.Dir(file)))
		}
	}
	var found []detected
	for _, module := range modules {
		patterns := targets[module]
		if len(patterns) == 0 {
			continue
		}
		sort.Strings(patterns)
		patterns = slices.Compact(patterns)
		if slices.Contains(patterns, "./...") {
			patterns = []string{"./..."}
		}
		vendored := tree.exists(path.Join(module, "vendor", "modules.txt"))
		listed := strings.Join(patterns, " ")
		if module != "." {
			listed += " (in " + module + ")"
		}
		goMod := []string{path.Join(module, "go.mod")}
		found = append(found,
			detected{check: Check{Name: "go test " + listed, Stack: "go", Tool: "go", Dir: module, Args: []string{"test", "-json", "-count=1"}, Packages: patterns, Vendored: vendored, Format: FormatGoJSON},
				key: checkKey("go", "go test", module), sources: goMod},
			detected{check: Check{Name: "go vet " + listed, Stack: "go", Tool: "go", Dir: module, Args: []string{"vet"}, Packages: patterns, Vendored: vendored, Format: FormatDiagnostics},
				key: checkKey("go", "go vet", module), sources: goMod},
		)
		for _, linter := range goLinters {
			mark := tree.mark()
			if tree.usesTool(linter.tool) {
				check := Check{Name: linter.name + " " + listed, Stack: "go", Tool: linter.program, Dir: module, Args: linter.args, Packages: patterns, Vendored: vendored, Format: FormatDiagnostics}
				found = append(found, tree.found("go", linter.name, []Check{check}, mark, goMod)...)
			}
		}
	}
	return found
}

// packagePattern names the package in folder for the go command run in
// module.
func packagePattern(module, folder string) string {
	relative := folder
	if module != "." {
		relative = strings.TrimPrefix(strings.TrimPrefix(folder, module), "/")
	}
	if relative == "" || relative == "." {
		return "."
	}
	return "./" + relative
}

// nearest returns the deepest folder of folders that holds file.
func nearest(folders []string, file string) (string, bool) {
	for _, folder := range folders {
		if folder == "." || strings.HasPrefix(file, folder+"/") {
			return folder, true
		}
	}
	return "", false
}

type packageJSON struct {
	Scripts map[string]string
}

const npmPlaceholderTest = `echo "Error: no test specified" && exit 1`

var shellSyntax = regexp.MustCompile("[|&;<>()$`\\\\\"'*?\\[\\]#~=%]")

// nodeTest is the Node test check, one row whichever command runs the
// script.
func nodeTest(tree repo, scope Scope) []detected {
	mark := tree.mark()
	return tree.found("node", "test script", detectNode(tree, scope), mark, nil)
}

// detectNode runs the root package's test script. A script that is a
// plain "node --test" call runs node directly with a TAP reporter, so each
// test has a result; any other script runs through the package manager and
// gives one result for the whole script. Declared dependencies are not
// installed in the sandbox; a run that needs one reports it missing.
func detectNode(tree repo, scope Scope) []Check {
	if !tree.has("package.json") || !touches(scope, append(slices.Clone(nodeFiles), "package.json")...) {
		return nil
	}
	var manifest packageJSON
	if json.Unmarshal(tree.read("package.json"), &manifest) != nil {
		return []Check{{Name: "npm test", Stack: "node", Tool: "npm", Dir: ".", Missing: "package.json cannot be parsed"}}
	}
	script := strings.TrimSpace(manifest.Scripts["test"])
	if script == "" || script == npmPlaceholderTest {
		return nil
	}
	manager := "npm"
	switch {
	case tree.has("pnpm-lock.yaml"):
		manager = "pnpm"
	case tree.has("yarn.lock"):
		manager = "yarn"
	}
	check := Check{Name: manager + " test", Stack: "node", Tool: manager, Dir: ".", Args: []string{"test"}, Format: FormatExit}
	if fields := strings.Fields(script); len(fields) >= 2 && fields[0] == "node" && fields[1] == "--test" && !shellSyntax.MatchString(script) {
		args := append([]string{"--test", "--test-reporter=tap", "--test-reporter-destination=stdout"}, fields[2:]...)
		check = Check{Name: script, Stack: "node", Tool: "node", Dir: ".", Args: args, Format: FormatTAP}
	}
	return []Check{check}
}

func isPythonTest(file string) bool {
	base := path.Base(file)
	return strings.HasSuffix(base, ".py") && (strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "_test.py"))
}

// touches reports whether a changed or dependent file has one of the
// suffixes.
func touches(scope Scope, suffixes ...string) bool {
	for _, file := range scope.paths() {
		for _, suffix := range suffixes {
			if strings.HasSuffix(file, suffix) {
				return true
			}
		}
	}
	return false
}
