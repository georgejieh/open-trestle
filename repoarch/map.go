// Package repoarch describes the structure of a repository at one commit
// from its index: its modules and their packages, the imports between them
// with their levels and cycles, the imports that cross a boundary their
// language defines, its generated, vendored and ignored areas, its owners,
// its features and its public API. Nothing is run. Paths, patterns, names
// and owner names come from the repository and are untrusted text.
package repoarch

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/repoindex"
	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// Map is the structure of one commit.
type Map struct {
	Commit string `json:"commit"`
	// Complete is false when the index or a limit left something out;
	// Incomplete names each reason.
	Complete   bool     `json:"complete"`
	Incomplete []string `json:"incomplete"`
	Modules    []Module `json:"modules"`
	// Edges are the imports between modules.
	Edges []Edge `json:"edges"`
	// Cycles are groups of modules that import each other.
	Cycles [][]string `json:"cycles"`
	Areas  []Area     `json:"areas"`
	Owners Owners     `json:"owners"`
	// Rules are the boundary rules the map checked: go_internal when the
	// commit has Go files, java_module_exports when it read a Java module
	// declaration.
	Rules []string `json:"rules"`
	// Breaches are the imports that cross a boundary their language
	// defines, in tree order.
	Breaches []Breach `json:"breaches"`
	// Features are the routes, commands, UI entries and program mains of
	// the commit's modules, in the order of syntaxanalysis.EntryKinds and
	// then in tree order.
	Features []Feature `json:"features"`
	// PublicAPI are the definitions other code can use, in module and tree
	// order.
	PublicAPI []APISymbol `json:"public_api"`
	// FeaturesIncomplete names what a limit or an unread file left out of
	// Features and PublicAPI. These reasons are not in Incomplete, which
	// covers the rest of the map.
	FeaturesIncomplete []string `json:"features_incomplete"`
}

// Module is a directory holding a dependency manifest, or, for files under
// no manifest, a top-level directory ("." for files at the root).
type Module struct {
	Root string `json:"root"`
	// Manifests are the manifests in Root; none for a directory group.
	Manifests []string `json:"manifests"`
	// Languages are the languages of its code files, the most used first.
	Languages []string `json:"languages"`
	// Files counts its files, generated ones included and vendored and
	// ignored ones left out.
	Files int `json:"files"`
	Level int `json:"level"`
	// Owners are the CODEOWNERS owners of any of its files.
	Owners []syntaxanalysis.Text `json:"owners"`
	// Unresolved counts the imports of its source files that resolve to no
	// file of the repository, such as those of external packages.
	Unresolved int       `json:"unresolved_imports"`
	Packages   []Package `json:"packages"`
	// Edges are the imports between its packages.
	Edges []Edge `json:"edges"`
	// Cycles are groups of its packages that import each other.
	Cycles [][]string `json:"cycles"`
}

// Package is a directory of a module that holds code files.
type Package struct {
	Path      string   `json:"path"`
	Languages []string `json:"languages"`
	Files     int      `json:"files"`
	Level     int      `json:"level"`
}

// Edge counts the imports from one module or package to another, with
// the first one found.
type Edge struct {
	From    string   `json:"from"`
	To      string   `json:"to"`
	Imports int      `json:"imports"`
	Example Location `json:"example"`
}

// Location is a line of a file.
type Location struct {
	Path string `json:"path"`
	Line int    `json:"line"`
}

// Area kinds.
const (
	AreaGenerated = "generated"
	AreaVendored  = "vendored"
	AreaIgnored   = "ignored"
)

// Area is a directory, written with a trailing "/", all of whose files are
// of one kind, or a single file of that kind in a directory of other files.
type Area struct {
	Kind  string `json:"kind"`
	Path  string `json:"path"`
	Files int    `json:"files"`
}

// Owners are the rules of the CODEOWNERS file the map used, if any.
type Owners struct {
	File  string      `json:"file,omitempty"`
	Rules []OwnerRule `json:"rules"`
}

// Limits bound a map. A limit that is reached leaves the rest out and makes
// the map incomplete.
type Limits struct {
	MaxModules int
	// MaxPackages bounds the packages of all modules together.
	MaxPackages int
	// MaxEdges bounds module and package edges together.
	MaxEdges int
	// MaxCycles bounds the cycles reported, of modules and packages.
	MaxCycles int
	MaxAreas  int
	// MaxOwnerRules and MaxIgnoreRules bound the rules read from the
	// CODEOWNERS file and the ignore file.
	MaxOwnerRules  int
	MaxIgnoreRules int
	// MaxPatternWork bounds the checks of a path against a rule of either
	// file.
	MaxPatternWork int
	// MaxFileBytes bounds each file Build reads; a larger one is not used.
	MaxFileBytes int
	MaxBreaches  int
	// MaxFeatures and MaxPublicAPI bound the features and the public API
	// definitions listed.
	MaxFeatures  int
	MaxPublicAPI int
}

// DefaultLimits returns the limits used unless configured.
func DefaultLimits() Limits {
	return Limits{MaxModules: 1_000, MaxPackages: 20_000, MaxEdges: 50_000, MaxCycles: 100, MaxAreas: 500,
		MaxOwnerRules: 2_000, MaxIgnoreRules: 1_000, MaxPatternWork: 20_000_000, MaxFileBytes: 256 << 10, MaxBreaches: 1_000,
		MaxFeatures: 5_000, MaxPublicAPI: 5_000}
}

// withDefaults replaces each limit that is not positive by its default.
func (l Limits) withDefaults() Limits {
	d := DefaultLimits()
	for _, pair := range []struct{ value, fallback *int }{{&l.MaxModules, &d.MaxModules}, {&l.MaxPackages, &d.MaxPackages}, {&l.MaxEdges, &d.MaxEdges},
		{&l.MaxCycles, &d.MaxCycles}, {&l.MaxAreas, &d.MaxAreas}, {&l.MaxOwnerRules, &d.MaxOwnerRules}, {&l.MaxIgnoreRules, &d.MaxIgnoreRules},
		{&l.MaxPatternWork, &d.MaxPatternWork}, {&l.MaxFileBytes, &d.MaxFileBytes}, {&l.MaxBreaches, &d.MaxBreaches},
		{&l.MaxFeatures, &d.MaxFeatures}, {&l.MaxPublicAPI, &d.MaxPublicAPI}} {
		if *pair.value <= 0 {
			*pair.value = *pair.fallback
		}
	}
	return l
}

// Reasons a map is incomplete.
const (
	ReasonIndex         = "index_incomplete"
	ReasonModules       = "module_limit"
	ReasonPackages      = "package_limit"
	ReasonEdges         = "edge_limit"
	ReasonCycles        = "cycle_limit"
	ReasonAreas         = "area_limit"
	ReasonOwnerRules    = "owner_rule_limit"
	ReasonIgnoreRules   = "ignore_rule_limit"
	ReasonPatternWork   = "pattern_work_limit"
	ReasonOwnersFile    = "owners_file_not_read"
	ReasonIgnoreFile    = "ignore_file_not_read"
	ReasonOwnersPattern = "owners_pattern_skipped"
	ReasonIgnorePattern = "ignore_pattern_skipped"
	ReasonBreaches      = "breach_limit"
	ReasonModuleInfo    = "module_info_not_read"
)

// Reasons the features or the public API of a map are incomplete.
const (
	ReasonFeatures    = "feature_limit"
	ReasonPublicAPI   = "public_api_limit"
	ReasonPackageJSON = "package_json_not_read"
	ReasonRazorPage   = "razor_page_not_read"
)

var featureReasons = map[string]bool{ReasonFeatures: true, ReasonPublicAPI: true, ReasonPackageJSON: true, ReasonRazorPage: true}

// Input is what a map is built from.
type Input struct {
	Commit string
	Files  []repoindex.FileEntry
	// Imports calls visit with every import of the commit, as
	// repoindex.Graph.EachImport does.
	Imports func(visit func(repoindex.ResolvedImport) bool)
	// IndexComplete is false when the index left part of the commit out.
	IndexComplete bool
	// GoModules are the Go modules of the commit, which give the import
	// path of a directory.
	GoModules []repoindex.GoModule
	// Contents holds the files ContentPaths names, read from the commit; a
	// file missing here could not be read.
	Contents map[string][]byte
	// EntryPoints calls visit with every entry point of the commit, as
	// repoindex.Graph.EachEntryPoint does.
	EntryPoints func(visit func(repoindex.FileEntryPoint) bool)
	// Definitions calls visit with every top-level definition of the
	// commit, as repoindex.Graph.EachTopLevelDefinition does.
	Definitions func(visit func(repoindex.Symbol) bool)
	// ReferencingFiles returns the files that reference a name, as
	// repoindex.Graph.ReferencingFiles does.
	ReferencingFiles func(name string) []string
}

// GraphInput is the input of a commit's graph.
func GraphInput(g *repoindex.Graph, contents map[string][]byte) Input {
	coverage := g.Coverage()
	return Input{Commit: coverage.Commit, Files: g.Files(), Imports: g.EachImport, IndexComplete: coverage.Complete, GoModules: g.GoModules(), Contents: contents,
		EntryPoints: g.EachEntryPoint, Definitions: g.EachTopLevelDefinition, ReferencingFiles: g.ReferencingFiles}
}

// ContentPaths returns the files of a commit that Build reads: the first
// CODEOWNERS file in the order GitHub looks for one, the ignore file, the
// Java module declarations of source files, the package.json files and
// the Razor pages of ASP.NET projects.
func ContentPaths(files []repoindex.FileEntry) []string {
	present := regularFiles(files)
	var out []string
	for _, p := range ownersPaths {
		if present[p] {
			out = append(out, p)
			break
		}
	}
	if present[IgnorePath] {
		out = append(out, IgnorePath)
	}
	infos, _ := moduleInfoPaths(files, present)
	packages, _ := packagePaths(files, present)
	out = append(append(out, infos...), packages...)
	pages, _ := razorPages(files, present)
	for _, page := range pages {
		out = append(out, page.path)
	}
	return out
}

func regularFiles(files []repoindex.FileEntry) map[string]bool {
	out := map[string]bool{}
	for _, f := range files {
		if f.Object != "" && f.Status != repoindex.StatusSymlink && f.Status != repoindex.StatusSubmodule {
			out[f.Path] = true
		}
	}
	return out
}

// work counts pattern checks against a limit.
type work struct {
	left int
	cut  bool
}

func (w *work) spend(n int) bool {
	if w.left < n {
		w.cut = true
		return false
	}
	w.left -= n
	return true
}

// builder holds a map while Build makes it.
type builder struct {
	in      Input
	limits  Limits
	m       Map
	reasons map[string]bool
	work    *work
	edges   int
	cycles  int
	// present holds the regular files of the commit, and members the
	// module of each file of a module.
	present map[string]bool
	members map[string]member
	// imported records each file's imports of other modules, and named the
	// modules that import a name from a module, for the public API.
	imported map[fileModule]bool
	named    map[nameModule][]int
}

func (b *builder) cut(reason string) { b.reasons[reason] = true }

// Build describes the commit of an input.
func Build(in Input, limits Limits) Map {
	b := &builder{in: in, limits: limits.withDefaults(), reasons: map[string]bool{}, imported: map[fileModule]bool{}, named: map[nameModule][]int{},
		m: Map{Commit: in.Commit, Modules: []Module{}, Edges: []Edge{}, Cycles: [][]string{}, Areas: []Area{}, Owners: Owners{Rules: []OwnerRule{}}, Rules: []string{}, Breaches: []Breach{},
			Features: []Feature{}, PublicAPI: []APISymbol{}}}
	b.work = &work{left: b.limits.MaxPatternWork}
	if !in.IndexComplete {
		b.cut(ReasonIndex)
	}
	paths := ContentPaths(in.Files)
	if len(paths) > 0 && slices.Contains(ownersPaths, paths[0]) {
		b.readOwners(paths[0])
	}
	kinds := b.kinds(b.readIgnore(slices.Contains(paths, IgnorePath)))
	b.m.Areas = b.areas(kinds)
	b.modules(kinds)
	b.featureMap()
	if b.work.cut {
		b.cut(ReasonPatternWork)
	}
	b.m.Incomplete, b.m.FeaturesIncomplete = []string{}, []string{}
	for reason := range b.reasons {
		if featureReasons[reason] {
			b.m.FeaturesIncomplete = append(b.m.FeaturesIncomplete, reason)
		} else {
			b.m.Incomplete = append(b.m.Incomplete, reason)
		}
	}
	slices.Sort(b.m.Incomplete)
	slices.Sort(b.m.FeaturesIncomplete)
	b.m.Complete = len(b.m.Incomplete) == 0
	return b.m
}

// content returns a file that ContentPaths names, or false with the reason
// when it is too large or could not be read.
func (b *builder) content(p, reason string) ([]byte, bool) {
	data, ok := b.in.Contents[p]
	if !ok || len(data) > b.limits.MaxFileBytes {
		b.cut(reason)
		return nil, false
	}
	return data, true
}

// readOwners reads the rules of the CODEOWNERS file.
func (b *builder) readOwners(filePath string) {
	b.m.Owners.File = filePath
	data, ok := b.content(filePath, ReasonOwnersFile)
	if !ok {
		return
	}
	rules, skipped, cut := parseOwners(data, b.limits.MaxOwnerRules)
	b.m.Owners.Rules = rules
	if skipped {
		b.cut(ReasonOwnersPattern)
	}
	if cut {
		b.cut(ReasonOwnerRules)
	}
}

// readIgnore reads the ignore file when the commit has one.
func (b *builder) readIgnore(present bool) *ignoreFile {
	if !present {
		return nil
	}
	data, ok := b.content(IgnorePath, ReasonIgnoreFile)
	if !ok {
		return nil
	}
	ignore, skipped, cut := parseIgnore(data, b.limits.MaxIgnoreRules, b.work)
	if skipped {
		b.cut(ReasonIgnorePattern)
	}
	if cut {
		b.cut(ReasonIgnoreRules)
	}
	return ignore
}

// kinds returns the area kind of each file, or "" for a file of none. The
// ignore file wins over the roles of the index.
func (b *builder) kinds(ignore *ignoreFile) []string {
	kinds := make([]string, len(b.in.Files))
	for i, f := range b.in.Files {
		switch {
		case ignore.ignored(f.Path):
			kinds[i] = AreaIgnored
		case f.Role == repoindex.RoleVendored:
			kinds[i] = AreaVendored
		case f.Role == repoindex.RoleGenerated:
			kinds[i] = AreaGenerated
		}
	}
	return kinds
}

// areas groups the files of each kind under the highest directory all of
// whose files are of that kind.
func (b *builder) areas(kinds []string) []Area {
	type dirKind struct{ dir, kind string }
	total, ofKind := map[string]int{}, map[dirKind]int{}
	for i, f := range b.in.Files {
		for d := path.Dir(f.Path); d != "."; d = path.Dir(d) {
			total[d]++
			if kinds[i] != "" {
				ofKind[dirKind{d, kinds[i]}]++
			}
		}
	}
	counts := map[dirKind]int{}
	for i, f := range b.in.Files {
		kind := kinds[i]
		if kind == "" {
			continue
		}
		area := f.Path
		for j := 0; j < len(f.Path); j++ {
			if f.Path[j] != '/' {
				continue
			}
			if d := f.Path[:j]; ofKind[dirKind{d, kind}] == total[d] {
				area = d + "/"
				break
			}
		}
		counts[dirKind{area, kind}]++
	}
	areas := []Area{}
	for k, n := range counts {
		areas = append(areas, Area{Kind: k.kind, Path: k.dir, Files: n})
	}
	slices.SortFunc(areas, func(x, y Area) int { return cmp.Or(cmp.Compare(x.Kind, y.Kind), cmp.Compare(x.Path, y.Path)) })
	if len(areas) > b.limits.MaxAreas {
		b.cut(ReasonAreas)
		areas = areas[:b.limits.MaxAreas]
	}
	return areas
}

// fixtureDirectories hold test data, so a manifest there is no module root.
var fixtureDirectories = map[string]bool{"testdata": true, "fixtures": true, "__fixtures__": true}

func underFixtures(filePath string) bool {
	return slices.ContainsFunc(strings.Split(path.Dir(filePath), "/"), func(d string) bool { return fixtureDirectories[d] })
}

// moduleState is a module while it is built.
type moduleState struct {
	Module
	languages map[string]int
	owners    map[string]syntaxanalysis.Text
	packages  map[string]*packageState
	edges     map[[2]string]*Edge
}

type packageState struct {
	Package
	languages map[string]int
}

// member is the module and package of a file of the map; pkg is nil for a
// file in no package. source marks a source or generated code file.
type member struct {
	module   int
	pkg      *packageState
	source   bool
	role     repoindex.Role
	language syntaxanalysis.Language
}

// modules finds the modules and packages, assigns each file, and adds the
// edges, levels, cycles and owners.
func (b *builder) modules(kinds []string) {
	regular := regularFiles(b.in.Files)
	roots := map[string][]string{}
	for i, f := range b.in.Files {
		if kinds[i] == "" && regular[f.Path] && syntaxanalysis.IsDependencyManifest(f.Path) && !underFixtures(f.Path) {
			dir := path.Dir(f.Path)
			roots[dir] = append(roots[dir], f.Path)
		}
	}
	rootOf := func(filePath string) string {
		for d := path.Dir(filePath); ; d = path.Dir(d) {
			if _, ok := roots[d]; ok {
				return d
			}
			if d == "." {
				break
			}
		}
		if top, _, found := strings.Cut(filePath, "/"); found {
			return top
		}
		return "."
	}
	fileRoots := make([]string, len(b.in.Files))
	keys := map[string]bool{}
	for i, f := range b.in.Files {
		if kinds[i] == "" || kinds[i] == AreaGenerated {
			fileRoots[i] = rootOf(f.Path)
			keys[fileRoots[i]] = true
		}
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	slices.Sort(sorted)
	if len(sorted) > b.limits.MaxModules {
		b.cut(ReasonModules)
		sorted = sorted[:b.limits.MaxModules]
	}
	states := make([]*moduleState, len(sorted))
	index := map[string]int{}
	for i, root := range sorted {
		index[root] = i
		manifests := append([]string{}, roots[root]...)
		slices.Sort(manifests)
		states[i] = &moduleState{Module: Module{Root: root, Manifests: manifests, Edges: []Edge{}, Cycles: [][]string{}},
			languages: map[string]int{}, owners: map[string]syntaxanalysis.Text{}, packages: map[string]*packageState{}, edges: map[[2]string]*Edge{}}
	}
	members := map[string]member{}
	packages := 0
	for i, f := range b.in.Files {
		m, ok := index[fileRoots[i]]
		if fileRoots[i] == "" || !ok {
			continue
		}
		s := states[m]
		s.Files++
		for _, owner := range ownersOf(b.m.Owners.Rules, f.Path, b.work) {
			s.owners[owner.Untrusted()] = owner
		}
		code := f.Language != "" && (f.Role == repoindex.RoleSource || f.Role == repoindex.RoleTest || f.Role == repoindex.RoleGenerated)
		entry := member{module: m, source: code && f.Role != repoindex.RoleTest, role: f.Role, language: f.Language}
		if code {
			s.languages[string(f.Language)]++
			dir := path.Dir(f.Path)
			p, found := s.packages[dir]
			switch {
			case found:
			case packages == b.limits.MaxPackages:
				b.cut(ReasonPackages)
			default:
				packages++
				p = &packageState{Package: Package{Path: dir}, languages: map[string]int{}}
				s.packages[dir] = p
			}
			if p != nil {
				p.Files++
				p.languages[string(f.Language)]++
			}
			entry.pkg = p
		}
		members[f.Path] = entry
	}
	b.present, b.members = regular, members
	java := b.javaModules(members, regular)
	if slices.ContainsFunc(b.in.Files, func(f repoindex.FileEntry) bool { return f.Language == syntaxanalysis.LanguageGo }) {
		b.m.Rules = append(b.m.Rules, RuleGoInternal)
	}
	if len(java) > 0 {
		b.m.Rules = append(b.m.Rules, RuleJavaModuleExports)
	}
	moduleEdges := b.addImports(states, members, java)
	b.finish(states, moduleEdges)
}

// addImports counts the imports of source files between modules and
// between the packages of one module, and adds the breaches of every
// import. Each import counts once per module or package it reaches. Tests
// are left out of the counts: a test may import a package that imports
// its own.
func (b *builder) addImports(states []*moduleState, members map[string]member, java map[int]*javaModule) map[[2]string]*Edge {
	moduleEdges := map[[2]string]*Edge{}
	if b.in.Imports == nil {
		return moduleEdges
	}
	add := func(edges map[[2]string]*Edge, from, to string, at Location) {
		if e, ok := edges[[2]string{from, to}]; ok {
			e.Imports++
			return
		}
		if b.edges == b.limits.MaxEdges {
			b.cut(ReasonEdges)
			return
		}
		b.edges++
		edges[[2]string{from, to}] = &Edge{From: from, To: to, Imports: 1, Example: at}
	}
	b.in.Imports(func(i repoindex.ResolvedImport) bool {
		from, ok := members[i.Path]
		if !ok {
			return true
		}
		b.addBreaches(i, from, states, members, java)
		b.noteImport(i, from, members)
		if !from.source {
			return true
		}
		s := states[from.module]
		if len(i.Files) == 0 {
			s.Unresolved++
			return true
		}
		at := Location{Path: i.Path, Line: i.Line}
		reached := map[string]bool{}
		for _, target := range i.Files {
			to, ok := members[target]
			if !ok {
				continue
			}
			if to.module != from.module {
				if root := states[to.module].Root; !reached[root] {
					reached[root] = true
					add(moduleEdges, s.Root, root, at)
				}
				continue
			}
			if from.pkg != nil && to.pkg != nil && to.pkg != from.pkg && !reached["\x00"+to.pkg.Path] {
				reached["\x00"+to.pkg.Path] = true
				add(s.edges, from.pkg.Path, to.pkg.Path, at)
			}
		}
		return true
	})
	return moduleEdges
}

// finish sorts the modules, packages and edges into the map and adds the
// levels and cycles.
func (b *builder) finish(states []*moduleState, moduleEdges map[[2]string]*Edge) {
	roots := make([]string, len(states))
	for i, s := range states {
		roots[i] = s.Root
	}
	var levels []int
	b.m.Edges, levels, b.m.Cycles = b.layered(roots, moduleEdges)
	for i, s := range states {
		s.Level = levels[i]
		s.Languages = byUse(s.languages)
		s.Owners = []syntaxanalysis.Text{}
		for _, owner := range s.owners {
			s.Owners = append(s.Owners, owner)
		}
		slices.SortFunc(s.Owners, func(a, c syntaxanalysis.Text) int { return cmp.Compare(a.Untrusted(), c.Untrusted()) })
		paths := make([]string, 0, len(s.packages))
		for p := range s.packages {
			paths = append(paths, p)
		}
		slices.Sort(paths)
		var packageLevels []int
		s.Module.Edges, packageLevels, s.Module.Cycles = b.layered(paths, s.edges)
		s.Packages = make([]Package, len(paths))
		for j, p := range paths {
			pkg := s.packages[p]
			pkg.Level = packageLevels[j]
			pkg.Languages = byUse(pkg.languages)
			s.Packages[j] = pkg.Package
		}
		b.m.Modules = append(b.m.Modules, s.Module)
	}
}

// layered returns the edges between sorted nodes in order, each node's
// level and the cycles, as names.
func (b *builder) layered(nodes []string, edges map[[2]string]*Edge) ([]Edge, []int, [][]string) {
	index := map[string]int{}
	for i, n := range nodes {
		index[n] = i
	}
	list := make([]Edge, 0, len(edges))
	for _, e := range edges {
		list = append(list, *e)
	}
	slices.SortFunc(list, func(a, c Edge) int { return cmp.Or(cmp.Compare(a.From, c.From), cmp.Compare(a.To, c.To)) })
	adjacent := make([][]int, len(nodes))
	for _, e := range list {
		adjacent[index[e.From]] = append(adjacent[index[e.From]], index[e.To])
	}
	levels, found := layers(adjacent)
	cycles := [][]string{}
	for _, c := range found {
		if b.cycles == b.limits.MaxCycles {
			b.cut(ReasonCycles)
			break
		}
		b.cycles++
		names := make([]string, len(c))
		for i, n := range c {
			names[i] = nodes[n]
		}
		cycles = append(cycles, names)
	}
	slices.SortFunc(cycles, func(a, c []string) int { return slices.Compare(a, c) })
	return list, levels, cycles
}

// byUse returns the languages of a count, the most used first.
func byUse(counts map[string]int) []string {
	out := make([]string, 0, len(counts))
	for l := range counts {
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, c string) int { return cmp.Or(cmp.Compare(counts[c], counts[a]), cmp.Compare(a, c)) })
	return out
}
