package repoarch

import (
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/georgejieh/open-trestle/repoindex"
	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// Boundary rules.
const (
	RuleGoInternal        = "go_internal"
	RuleJavaModuleExports = "java_module_exports"
)

// Breach is an import that crosses a boundary its language defines. From
// is the importing module and To the imported one; Package is the imported
// package, a Go import path or a Java package name.
type Breach struct {
	Rule    string   `json:"rule"`
	At      Location `json:"at"`
	From    string   `json:"from"`
	To      string   `json:"to"`
	Package string   `json:"package"`
	Reason  string   `json:"reason"`
}

// addBreaches checks one import against the rule of its language. Each
// directory it reaches is checked once. Java imports of tests are left
// out, since a test may be compiled into the module it tests.
func (b *builder) addBreaches(i repoindex.ResolvedImport, from member, states []*moduleState, members map[string]member, java map[int]*javaModule) {
	if from.language != syntaxanalysis.LanguageGo && from.language != syntaxanalysis.LanguageJava {
		return
	}
	checked := map[string]bool{}
	for _, target := range i.Files {
		to, ok := members[target]
		dir := path.Dir(target)
		if !ok || to.language != from.language || checked[dir] {
			continue
		}
		checked[dir] = true
		rule, pkg, reason := RuleGoInternal, "", ""
		if from.language == syntaxanalysis.LanguageGo {
			pkg, reason = goInternal(b.in.GoModules, path.Dir(i.Path), dir)
		} else if from.source && to.module != from.module {
			rule = RuleJavaModuleExports
			pkg, reason = java[to.module].refuses(java[from.module], dir)
		}
		if reason == "" {
			continue
		}
		if len(b.m.Breaches) == b.limits.MaxBreaches {
			b.cut(ReasonBreaches)
			return
		}
		b.m.Breaches = append(b.m.Breaches, Breach{Rule: rule, At: Location{Path: i.Path, Line: i.Line},
			From: states[from.module].Root, To: states[to.module].Root, Package: pkg, Reason: reason})
	}
}

// goInternal returns the import path of the package in dir and the reason
// the package in importerDir may not import it, or "" when it may. A path
// with an element "internal" may be imported only from the tree rooted at
// the parent of its last such element.
func goInternal(modules []repoindex.GoModule, importerDir, dir string) (string, string) {
	target := goImportPath(modules, dir)
	elements := strings.Split(target, "/")
	for n := len(elements) - 1; n >= 0; n-- {
		if elements[n] != "internal" {
			continue
		}
		parent := strings.Join(elements[:n], "/")
		importer := goImportPath(modules, importerDir)
		if parent == "" || importer == parent || strings.HasPrefix(importer, parent+"/") {
			return target, ""
		}
		return target, fmt.Sprintf("package %s is internal to %s", clip(target), clip(parent))
	}
	return target, ""
}

// goImportPath returns the import path of a directory: the path of the
// innermost Go module that holds it joined with the rest of the directory,
// or the directory itself outside every module.
func goImportPath(modules []repoindex.GoModule, dir string) string {
	best, depth := -1, -1
	for i, m := range modules {
		d := len(m.Dir)
		if m.Dir == "." {
			d = 0
		}
		if d > depth && (m.Dir == "." || dir == m.Dir || strings.HasPrefix(dir, m.Dir+"/")) {
			best, depth = i, d
		}
	}
	if best < 0 {
		return dir
	}
	m, rest := modules[best], ""
	switch {
	case m.Dir != ".":
		rest = strings.TrimPrefix(dir[len(m.Dir):], "/")
	case dir != ".":
		rest = dir
	}
	return path.Join(m.Path, rest)
}

// maxReasonName bounds each name a reason quotes, in bytes.
const maxReasonName = 200

// clip shortens a name to maxReasonName bytes at a character boundary.
func clip(name string) string {
	if len(name) <= maxReasonName {
		return name
	}
	cut := maxReasonName
	for cut > 0 && !utf8.RuneStart(name[cut]) {
		cut--
	}
	return name[:cut] + "..."
}
