package syntaxanalysis_test

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/georgejieh/open-trestle/agentprofile"
	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/internal/patternhygiene"
	"github.com/georgejieh/open-trestle/internal/repochecks"
	"github.com/georgejieh/open-trestle/internal/syntaxwasm"
	"github.com/georgejieh/open-trestle/repoindex"
	"github.com/georgejieh/open-trestle/repoprofile"
	"github.com/georgejieh/open-trestle/semanticimpact"
	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// parityFixture names the files of one language's fixture repository in
// testdata/langparity/<language>, whose head changes its base. Main imports
// or links to other, changes a public signature, removes a function and adds
// one no test covers. Other defines helper, which main calls, and loses a
// block of code and nothing else. Helper is empty for a language without
// calls to follow. Style is the heading of the style guidance that governs
// the language.
type parityFixture struct {
	main, other, helper string
	test, manifest      string
	framework, style    string
}

var parityFixtures = map[syntaxanalysis.Language]parityFixture{
	syntaxanalysis.LanguageC: {main: "src/greet.c", other: "src/text.c", helper: "clean",
		test: "tests/test_greet.c", manifest: "CMakeLists.txt", framework: "unity"},
	syntaxanalysis.LanguageCPP: {main: "src/greet.cpp", other: "src/text.cpp", helper: "clean",
		test: "tests/greet_test.cpp", manifest: "vcpkg.json", framework: "googletest"},
	syntaxanalysis.LanguageCSharp: {main: "src/Greeting/Greeter.cs", other: "src/Greeting/Text/TextTools.cs", helper: "Clean",
		test: "tests/Greeting.Tests/GreeterTests.cs", manifest: "src/Greeting/Greeting.csproj", framework: "xunit"},
	syntaxanalysis.LanguageGo: {main: "greet.go", other: "text/text.go", helper: "Clean",
		test: "greet_test.go", manifest: "go.mod", framework: "go_testing", style: "gofmt and Effective Go"},
	syntaxanalysis.LanguageHTML: {main: "index.html", other: "about.html",
		style: "Prettier, ESLint, and EditorConfig"},
	syntaxanalysis.LanguageJava: {main: "src/main/java/com/example/greet/Greeter.java", other: "src/main/java/com/example/greet/text/Text.java", helper: "clean",
		test: "src/test/java/com/example/greet/GreeterTest.java", manifest: "pom.xml", framework: "junit"},
	syntaxanalysis.LanguageJavaScript: {main: "src/greet.js", other: "src/text.js", helper: "clean",
		test: "test/greet.test.js", manifest: "package.json", framework: "node_test", style: "Prettier, ESLint, and EditorConfig"},
	syntaxanalysis.LanguagePHP: {main: "src/Greeter.php", other: "src/Text/Cleaner.php", helper: "clean",
		test: "tests/GreeterTest.php", manifest: "composer.json", framework: "phpunit"},
	syntaxanalysis.LanguagePython: {main: "app.py", other: "text.py", helper: "clean",
		test: "tests/test_app.py", manifest: "pyproject.toml", framework: "unittest", style: "PEP 8, Black, and Google Python style"},
	syntaxanalysis.LanguageRuby: {main: "lib/greet.rb", other: "lib/greet/text.rb", helper: "clean",
		test: "test/test_greet.rb", manifest: "greet.gemspec", framework: "minitest"},
	syntaxanalysis.LanguageRust: {main: "src/lib.rs", other: "src/text.rs", helper: "clean",
		test: "tests/greet_test.rs", manifest: "Cargo.toml", framework: "rust_test"},
	syntaxanalysis.LanguageSwift: {main: "Sources/Greet/Greeter.swift", other: "Sources/Greet/Text.swift", helper: "clean",
		test: "Tests/GreetTests/GreeterTests.swift", manifest: "Package.swift", framework: "xctest"},
	syntaxanalysis.LanguageTypeScript: {main: "src/greet.ts", other: "src/text.tsx", helper: "clean",
		test: "src/greet.test.ts", manifest: "package.json", framework: "node_test", style: "Prettier, ESLint, and EditorConfig"},
}

// parityProbes check each capability against a language's fixture.
var parityProbes = map[syntaxanalysis.Capability]func(*testing.T, *parityCase){
	syntaxanalysis.CapabilitySyntax:               probeSyntax,
	syntaxanalysis.CapabilityReferenceGraph:       probeReferenceGraph,
	syntaxanalysis.CapabilityValueUses:            probeValueUses,
	syntaxanalysis.CapabilitySemanticImpact:       probeSemanticImpact,
	syntaxanalysis.CapabilityTestRun:              probeTestRun,
	syntaxanalysis.CapabilityLinters:              probeLinters,
	syntaxanalysis.CapabilityTestFrameworks:       probeTestFrameworks,
	syntaxanalysis.CapabilityModelWrittenTests:    probeModelWrittenTests,
	syntaxanalysis.CapabilityRemovedLines:         probeRemovedLines,
	syntaxanalysis.CapabilityPatternHygiene:       probePatternHygiene,
	syntaxanalysis.CapabilityStyleGuidance:        probeStyleGuidance,
	syntaxanalysis.CapabilitySpecialistRouting:    probeSpecialistRouting,
	syntaxanalysis.CapabilityDependencyManifests:  probeDependencyManifests,
	syntaxanalysis.CapabilityTestFileNaming:       probeTestFileNaming,
	syntaxanalysis.CapabilityEntryPoints:          probeEntryPoints,
	syntaxanalysis.CapabilityDependencyAdvisories: probeDependencyAdvisories,
}

func TestParityTableCoversLaunchLanguages(t *testing.T) {
	launch := []syntaxanalysis.Language{
		syntaxanalysis.LanguageC, syntaxanalysis.LanguageCPP, syntaxanalysis.LanguageCSharp, syntaxanalysis.LanguageGo,
		syntaxanalysis.LanguageHTML, syntaxanalysis.LanguageJava, syntaxanalysis.LanguageJavaScript, syntaxanalysis.LanguagePHP,
		syntaxanalysis.LanguagePython, syntaxanalysis.LanguageRuby, syntaxanalysis.LanguageRust, syntaxanalysis.LanguageSwift,
		syntaxanalysis.LanguageTypeScript,
	}
	if got := syntaxanalysis.LaunchLanguages(); !slices.Equal(got, launch) {
		t.Fatalf("launch languages = %v, want %v", got, launch)
	}
	capabilities := syntaxanalysis.Capabilities()
	if len(capabilities) != len(parityProbes) {
		t.Fatalf("%d capabilities, %d probes", len(capabilities), len(parityProbes))
	}
	table := syntaxanalysis.ParityTable()
	for _, capability := range capabilities {
		if parityProbes[capability] == nil {
			t.Errorf("%s has no probe", capability)
		}
		for _, language := range launch {
			cell, ok := table[capability][language]
			switch {
			case !ok:
				t.Errorf("%s %s has no cell", capability, language)
			case cell.Support == syntaxanalysis.Supported:
			case cell.Support == syntaxanalysis.NotApplicable && cell.Reason != "":
			case cell.Support == syntaxanalysis.NotYet && cell.Step >= 1 && cell.Step <= 8:
			default:
				t.Errorf("%s %s: invalid cell %+v", capability, language, cell)
			}
		}
	}
	for _, language := range launch {
		if _, ok := parityFixtures[language]; !ok {
			t.Errorf("%s has no fixture", language)
		}
	}
}

func TestParityProbes(t *testing.T) {
	table := syntaxanalysis.ParityTable()
	for _, language := range syntaxanalysis.LaunchLanguages() {
		t.Run(string(language), func(t *testing.T) {
			c := newParityCase(t, language)
			for _, capability := range syntaxanalysis.Capabilities() {
				if table[capability][language].Support == syntaxanalysis.Supported {
					t.Run(string(capability), func(t *testing.T) { parityProbes[capability](t, c) })
				}
			}
		})
	}
}

// TestParityNotYet lists the cells still to fill. Closing one means
// declaring it supported and removing its line from the list.
func TestParityNotYet(t *testing.T) {
	table := syntaxanalysis.ParityTable()
	var got strings.Builder
	for _, capability := range syntaxanalysis.Capabilities() {
		for _, language := range syntaxanalysis.LaunchLanguages() {
			if cell := table[capability][language]; cell.Support == syntaxanalysis.NotYet {
				fmt.Fprintf(&got, "%s %s step %d\n", capability, language, cell.Step)
			}
		}
	}
	want, err := os.ReadFile(filepath.Join("testdata", "langparity", "not_yet.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != string(want) {
		t.Errorf("not-yet cells differ from testdata/langparity/not_yet.txt:\n%s", got.String())
	}
}

// parityCase is one language's fixture, with its head index built on first
// use.
type parityCase struct {
	language   syntaxanalysis.Language
	fixture    parityFixture
	base, head string
	indexDir   string
	graph      *repoindex.Graph
}

func newParityCase(t *testing.T, language syntaxanalysis.Language) *parityCase {
	t.Helper()
	fixture, ok := parityFixtures[language]
	if !ok {
		t.Fatalf("%s has no fixture", language)
	}
	dir := filepath.Join("testdata", "langparity", string(language))
	c := &parityCase{language: language, fixture: fixture, base: filepath.Join(dir, "base"), head: filepath.Join(dir, "head"), indexDir: indexDir(t)}
	if got, _ := syntaxanalysis.LanguageForPath(fixture.main); got != language {
		t.Fatalf("%s is %s, not %s", fixture.main, got, language)
	}
	return c
}

func (c *parityCase) read(t *testing.T, dir, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func (c *parityCase) analyze(t *testing.T, name string) syntaxanalysis.FileAnalysis {
	t.Helper()
	language, ok := syntaxanalysis.LanguageForPath(name)
	if !ok {
		t.Fatalf("%s has no language", name)
	}
	source, err := syntaxanalysis.NewSource(name, language, c.read(t, c.head, name))
	if err != nil {
		t.Fatal(err)
	}
	analysis, err := parityAnalyzer(t).Analyze(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	return analysis
}

func (c *parityCase) headGraph(t *testing.T) *repoindex.Graph {
	t.Helper()
	if c.graph != nil {
		return c.graph
	}
	store, err := repoindex.NewStore(filepath.Join(c.indexDir, "index"), [32]byte{9}, repoindex.DefaultStoreLimits())
	if err != nil {
		t.Fatal(err)
	}
	graph, _, err := repoindex.Builder{Store: store, Analyzer: parityAnalyzer(t)}.Load(context.Background(), newDirectoryTree(t, c.head))
	if err != nil {
		t.Fatal(err)
	}
	c.graph = graph
	return graph
}

func (c *parityCase) checks(t *testing.T) []repochecks.Check {
	t.Helper()
	checks, err := repochecks.Detect(c.head, repochecks.Scope{Changed: []string{c.fixture.main}})
	if err != nil {
		t.Fatal(err)
	}
	return checks
}

var errWasmUnavailable = errors.New("the wazero compiler does not run on this platform")

var (
	analyzerOnce sync.Once
	analyzer     syntaxanalysis.Analyzer
	analyzerErr  error
)

// parityAnalyzer analyses in process with the analyzers the syntax worker
// runs.
func parityAnalyzer(t *testing.T) syntaxanalysis.Analyzer {
	t.Helper()
	analyzerOnce.Do(func() {
		wasm, err := syntaxwasm.New(context.Background(), syntaxwasm.Config{})
		if err != nil {
			analyzerErr = err
			return
		}
		if !wasm.Available() {
			analyzerErr = errWasmUnavailable
			return
		}
		goAnalyzer, err := semanticimpact.NewGoSyntaxAnalyzer(syntaxanalysis.DefaultLimits())
		if err != nil {
			analyzerErr = err
			return
		}
		analyzer = syntaxanalysis.NewDispatcher(goAnalyzer, wasm)
	})
	if errors.Is(analyzerErr, errWasmUnavailable) {
		t.Skip(analyzerErr)
	}
	if analyzerErr != nil {
		t.Fatal(analyzerErr)
	}
	return analyzer
}

// directoryTree is a fixture directory as a repository tree; an object ID
// is the SHA-1 of the content.
type directoryTree struct {
	paths   []string
	ids     map[string]string
	objects map[string][]byte
}

func newDirectoryTree(t *testing.T, root string) *directoryTree {
	t.Helper()
	tree := &directoryTree{ids: map[string]string{}, objects: map[string][]byte{}}
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		sum := sha1.Sum(content)
		id, p := hex.EncodeToString(sum[:]), filepath.ToSlash(relative)
		tree.paths = append(tree.paths, p)
		tree.ids[p], tree.objects[id] = id, content
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func (d *directoryTree) Algorithm() string { return "sha1" }
func (d *directoryTree) Commit() string    { return strings.Repeat("1", 40) }

func (d *directoryTree) Walk(_ context.Context, maxEntries int, visit func(repoindex.TreeEntry) error) (repoindex.TreeWalk, error) {
	walk := repoindex.TreeWalk{}
	for _, p := range d.paths {
		if walk.Entries >= maxEntries {
			walk.Truncated = true
			break
		}
		walk.Entries++
		if err := visit(repoindex.TreeEntry{Path: p, Object: d.ids[p]}); err != nil {
			return walk, err
		}
	}
	return walk, nil
}

func (d *directoryTree) ReadBlobs(_ context.Context, next func() (string, bool), deliver func([]byte, error) error) error {
	for object, ok := next(); ok; object, ok = next() {
		content, found := d.objects[object]
		var err error
		if !found {
			err = errors.New("missing object")
		}
		if err := deliver(content, err); err != nil {
			return err
		}
	}
	return nil
}

// changeSummary is what routing derives from a change to one file.
func changeSummary(t *testing.T, filePath string) agentprofile.FeatureSummary {
	t.Helper()
	features, err := agentprofile.NewChangeFeatures(agentprofile.ChangeFeaturesSpec{Files: []agentprofile.ChangedFileSpec{{Path: filePath, AddedLines: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	return features.Summary()
}

func defaultCatalog(t *testing.T) agentprofile.Catalog {
	t.Helper()
	catalog, err := agentprofile.DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func probeSyntax(t *testing.T, c *parityCase) {
	for _, name := range []string{c.fixture.main, c.fixture.other} {
		if analysis := c.analyze(t, name); !analysis.Complete() || len(analysis.Definitions) == 0 {
			t.Errorf("%s: %d definitions, gaps %+v", name, len(analysis.Definitions), analysis.Gaps)
		}
	}
}

func probeReferenceGraph(t *testing.T, c *parityCase) {
	graph, f := c.headGraph(t), c.fixture
	if f.helper == "" {
		if imports, _, _ := graph.Imports(f.main); !slices.Contains(imports, f.other) {
			t.Errorf("%s resolves to %v, not to %s", f.main, imports, f.other)
		}
		return
	}
	for _, symbol := range graph.Definitions(f.helper) {
		if symbol.Path != f.other {
			continue
		}
		for _, use := range graph.References(symbol.ID) {
			if use.Path == f.main {
				return
			}
		}
	}
	t.Errorf("no use in %s of %s defined in %s", f.main, f.helper, f.other)
}

func probeValueUses(t *testing.T, c *parityCase) {
	if !syntaxanalysis.RecordsValueUses(c.language) {
		t.Errorf("RecordsValueUses(%s) is false", c.language)
	}
	for _, reference := range c.analyze(t, c.fixture.main).References {
		if reference.Kind == syntaxanalysis.ReferenceValue {
			return
		}
	}
	t.Errorf("%s has no value reference", c.fixture.main)
}

func probeSemanticImpact(t *testing.T, c *parityCase) {
	files := func(dir string) []semanticimpact.File {
		tree := newDirectoryTree(t, dir)
		var out []semanticimpact.File
		for _, p := range tree.paths {
			file, err := semanticimpact.NewFile(p, tree.objects[tree.ids[p]])
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, file)
		}
		return out
	}
	changed, err := semanticimpact.NewChangedPath(c.fixture.main)
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("1", 64)
	input, err := semanticimpact.NewInput(digest, digest, digest, []semanticimpact.ChangedPath{changed}, files(c.base), files(c.head))
	if err != nil {
		t.Fatal(err)
	}
	profile, err := semanticimpact.AnalyzeGo(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, declaration := range profile.PublicAPIChanges() {
		if declaration.Path() == c.fixture.main {
			return
		}
	}
	t.Errorf("no public API change in %s", c.fixture.main)
}

func probeTestRun(t *testing.T, c *parityCase) {
	for _, check := range c.checks(t) {
		if check.Format != repochecks.FormatDiagnostics && check.Missing == "" {
			return
		}
	}
	t.Error("no test check detected")
}

func probeLinters(t *testing.T, c *parityCase) {
	for _, check := range c.checks(t) {
		if check.Format == repochecks.FormatDiagnostics && check.Missing == "" {
			return
		}
	}
	t.Error("no linter check detected")
}

func probeModelWrittenTests(t *testing.T, c *parityCase) {
	for _, check := range c.checks(t) {
		if check.AuthoredFramework() != "" {
			return
		}
	}
	t.Error("no detected test check takes model-written tests")
}

func probeTestFrameworks(t *testing.T, c *parityCase) {
	graph := c.headGraph(t)
	imports := func(p string) []string {
		sources, _ := graph.ImportSources(p)
		return sources
	}
	if frameworks := repoprofile.Detect(graph.Files(), imports, nil).Tests.Frameworks; !slices.Contains(frameworks, c.fixture.framework) {
		t.Errorf("frameworks %v, want %s", frameworks, c.fixture.framework)
	}
}

func probeRemovedLines(t *testing.T, c *parityCase) {
	name := c.fixture.other
	base, head := c.read(t, c.base, name), c.read(t, c.head, name)
	patch, err := evidence.GenerateUnifiedFileDiff(name, base, head)
	if err != nil {
		t.Fatal(err)
	}
	_, lines, err := evidence.ParseUnifiedFileDiff(name, base, head, patch)
	if err != nil {
		t.Fatal(err)
	}
	hunks := lines.Hunks()
	if len(hunks) == 0 {
		t.Fatalf("%s is unchanged", name)
	}
	for _, hunk := range hunks {
		if hunk.Kind() != evidence.HunkKindDeletion {
			t.Errorf("%s has a %s hunk; removed lines are bound only for a change that only deletes", name, hunk.Kind())
		}
	}
}

func probePatternHygiene(t *testing.T, c *parityCase) {
	language, ok := patternhygiene.LanguageOf(c.fixture.main)
	if !ok {
		t.Fatalf("%s has no pattern hygiene language", c.fixture.main)
	}
	for _, rule := range patternhygiene.Rules {
		if slices.Contains(rule.Language, language) {
			return
		}
	}
	t.Errorf("no pattern hygiene rule for %s", language)
}

func probeStyleGuidance(t *testing.T, c *parityCase) {
	languages := changeSummary(t, c.fixture.main).Languages
	if len(languages) != 1 {
		t.Fatalf("%s has languages %v", c.fixture.main, languages)
	}
	if _, _, ok := agentprofile.RecommendedStyle(agentprofile.Language(languages[0])); !ok {
		t.Errorf("no recommended style for %s", languages[0])
	}
	profile, ok := defaultCatalog(t).Profile(agentprofile.ProfileStyleConformance)
	if !ok || c.fixture.style == "" || !strings.Contains(profile.Skill(), "\n## "+c.fixture.style+"\n") {
		t.Errorf("the style guidance has no section %q", c.fixture.style)
	}
}

func probeSpecialistRouting(t *testing.T, c *parityCase) {
	languages := changeSummary(t, c.fixture.main).Languages
	if len(languages) != 1 {
		t.Fatalf("%s has languages %v", c.fixture.main, languages)
	}
	for _, profile := range defaultCatalog(t).Profiles() {
		if slices.Contains(profile.Activation().Languages, agentprofile.Language(languages[0])) {
			return
		}
	}
	t.Errorf("no specialist activates for %s", languages[0])
}

func probeDependencyManifests(t *testing.T, c *parityCase) {
	c.read(t, c.head, c.fixture.manifest)
	if classes := changeSummary(t, c.fixture.manifest).FileClasses; !slices.Equal(classes, []string{string(agentprofile.FileClassDependencyManifest)}) {
		t.Errorf("%s classifies as %v", c.fixture.manifest, classes)
	}
}

// parityLockFiles are a lock file of each language with advisory data, and
// the ecosystem the dependency advisory check reads it as.
var parityLockFiles = map[syntaxanalysis.Language][2]string{
	syntaxanalysis.LanguageCSharp:     {"src/Greeting/packages.lock.json", "NuGet"},
	syntaxanalysis.LanguageGo:         {"go.mod", "Go"},
	syntaxanalysis.LanguageJava:       {"pom.xml", "Maven"},
	syntaxanalysis.LanguageJavaScript: {"package-lock.json", "npm"},
	syntaxanalysis.LanguagePHP:        {"composer.lock", "Packagist"},
	syntaxanalysis.LanguagePython:     {"poetry.lock", "PyPI"},
	syntaxanalysis.LanguageRuby:       {"Gemfile.lock", "RubyGems"},
	syntaxanalysis.LanguageRust:       {"Cargo.lock", "crates.io"},
	syntaxanalysis.LanguageSwift:      {"Package.resolved", "SwiftURL"},
	syntaxanalysis.LanguageTypeScript: {"pnpm-lock.yaml", "npm"},
}

func probeDependencyAdvisories(t *testing.T, c *parityCase) {
	lock, ok := parityLockFiles[c.language]
	if !ok {
		t.Fatalf("%s has no lock file", c.language)
	}
	root := t.TempDir()
	path := filepath.Join(root, filepath.FromSlash(lock[0]))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	checks, err := repochecks.Detect(root, repochecks.Scope{Changed: []string{lock[0]}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(checks, func(check repochecks.Check) bool {
		return check.Stack == repochecks.AdvisoryStack && slices.Equal(check.Packages, []string{lock[0]})
	}) {
		t.Errorf("a change to %s runs no advisory check: %+v", lock[0], checks)
	}
	if ecosystem, ok := repochecks.AdvisoryEcosystem(lock[0]); !ok || ecosystem != lock[1] {
		t.Errorf("%s reads as %q, want %q", lock[0], ecosystem, lock[1])
	}
}

func probeTestFileNaming(t *testing.T, c *parityCase) {
	f := c.fixture
	c.read(t, c.head, f.test)
	if !syntaxanalysis.IsTestFile(f.test) || syntaxanalysis.IsTestFile(f.main) {
		t.Errorf("IsTestFile: %s %t, %s %t", f.test, syntaxanalysis.IsTestFile(f.test), f.main, syntaxanalysis.IsTestFile(f.main))
	}
	if test, main := repoindex.ClassifyPath(f.test), repoindex.ClassifyPath(f.main); test != repoindex.RoleTest || main != repoindex.RoleSource {
		t.Errorf("index roles: %s %s, %s %s", f.test, test, f.main, main)
	}
	if test, main := changeSummary(t, f.test).FileClasses, changeSummary(t, f.main).FileClasses; !slices.Equal(test, []string{string(agentprofile.FileClassTest)}) || !slices.Equal(main, []string{string(agentprofile.FileClassSource)}) {
		t.Errorf("routing classes: %s %v, %s %v", f.test, test, f.main, main)
	}
}
