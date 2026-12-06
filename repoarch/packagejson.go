package repoarch

import (
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/georgejieh/open-trestle/repoindex"
)

// packageFile is the manifest of an npm package.
const packageFile = "package.json"

// maxPackageFiles bounds the package.json files a map reads, and
// maxExportTargets and maxExportDepth the targets read from the exports of
// one and their nesting.
const (
	maxPackageFiles  = 1_000
	maxExportTargets = 256
	maxExportDepth   = 16
)

// routeFrameworks are the npm packages whose dependents get routes from
// file paths, with the framework each stands for.
var routeFrameworks = []struct{ dependency, framework string }{
	{"next", FrameworkNextJS},
	{"@sveltejs/kit", FrameworkSvelteKit},
	{"nuxt", FrameworkNuxt},
}

// npmManifest is what a map reads from a package.json: main, the targets
// of exports with the subpath each serves, the subpaths exports sets to
// null, the route frameworks among the dependencies, and the major version
// of nuxt, or -1 when it cannot be read.
type npmManifest struct {
	main       string
	exports    []exportTarget
	blocked    []string
	hasExports bool
	frameworks []string
	nuxtMajor  int
}

// exportTarget is a relative target of exports and the subpath it serves.
type exportTarget struct{ subpath, target string }

// npmPackage is a package of the commit: its directory, the files its main
// and exports name, its route frameworks, the major version of nuxt, and
// which of its route directories hold files.
type npmPackage struct {
	dir        string
	entries    []string
	frameworks []string
	nuxtMajor  int
	routeDirs  map[string]bool
}

// packagePaths returns the package.json files of a commit outside vendored
// and fixture directories, at most maxPackageFiles, and whether there were
// more.
func packagePaths(files []repoindex.FileEntry, present map[string]bool) ([]string, bool) {
	var out []string
	for _, f := range files {
		if path.Base(f.Path) != packageFile || !present[f.Path] || f.Role == repoindex.RoleVendored || underFixtures(f.Path) {
			continue
		}
		if len(out) == maxPackageFiles {
			return out, true
		}
		out = append(out, f.Path)
	}
	return out, false
}

// readPackages reads the package.json files of the map's modules, by
// directory.
func (b *builder) readPackages() map[string]*npmPackage {
	out := map[string]*npmPackage{}
	paths, cut := packagePaths(b.in.Files, b.present)
	if cut {
		b.cut(ReasonPackageJSON)
	}
	for _, p := range paths {
		if _, ok := b.members[p]; !ok {
			continue
		}
		data, ok := b.content(p, ReasonPackageJSON)
		if !ok {
			continue
		}
		manifest, complete, ok := parsePackage(data)
		if !complete {
			b.cut(ReasonPackageJSON)
		}
		if !ok {
			continue
		}
		dir := path.Dir(p)
		out[dir] = &npmPackage{dir: dir, entries: b.entryFiles(dir, manifest), frameworks: manifest.frameworks, nuxtMajor: manifest.nuxtMajor, routeDirs: map[string]bool{}}
	}
	return out
}

// parsePackage reads a package.json. It returns false when the content is
// not a JSON object, and complete false as well when exports holds more
// than maxExportTargets targets or nests deeper than maxExportDepth. A field
// of another type than npm defines is skipped.
func parsePackage(content []byte) (npmManifest, bool, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(content, &fields) != nil || fields == nil {
		return npmManifest{}, false, false
	}
	m := npmManifest{nuxtMajor: -1}
	// A main that is not a string stays empty.
	_ = json.Unmarshal(fields["main"], &m.main)
	complete := true
	if raw, ok := fields["exports"]; ok && string(raw) != "null" {
		m.hasExports = true
		m.exports, m.blocked, complete = exportTargets(raw)
	}
	dependencies := map[string]json.RawMessage{}
	for _, key := range []string{"dependencies", "devDependencies", "peerDependencies"} {
		var listed map[string]json.RawMessage
		if json.Unmarshal(fields[key], &listed) == nil {
			for name, version := range listed {
				if _, ok := dependencies[name]; !ok {
					dependencies[name] = version
				}
			}
		}
	}
	for _, r := range routeFrameworks {
		if _, ok := dependencies[r.dependency]; ok {
			m.frameworks = append(m.frameworks, r.framework)
		}
	}
	var nuxt string
	if json.Unmarshal(dependencies["nuxt"], &nuxt) == nil {
		m.nuxtMajor = majorVersion(nuxt)
	}
	return m, complete, true
}

// majorVersion returns the major version of a version range that names
// one: a version, or one after ^, ~ or =, such as 4 in "^4.1.0". It returns
// -1 for any other range, such as ">=3", "3 || 4" or "latest".
func majorVersion(r string) int {
	r = strings.TrimPrefix(strings.TrimLeft(strings.TrimSpace(r), "^~="), "v")
	end := strings.IndexFunc(r, func(c rune) bool { return c < '0' || c > '9' })
	if end < 0 {
		end = len(r)
	}
	if end == 0 || end > 4 || strings.ContainsAny(r[end:], "|<> ") || end < len(r) && r[end] != '.' {
		return -1
	}
	major, err := strconv.Atoi(r[:end])
	if err != nil {
		return -1
	}
	return major
}

// exportTargets returns the relative targets, those starting with "./", of
// an exports field with the subpath each serves, and the subpaths set to
// null. exports is an object of subpaths, whose keys start with ".", or
// else the value of subpath "."; a value is a target, an array of
// fallbacks or an object of conditions, each read in key order, so the
// targets of every condition count. It returns false when it left targets
// out.
func exportTargets(raw json.RawMessage) ([]exportTarget, []string, bool) {
	var out []exportTarget
	var blocked []string
	complete := true
	var walk func(subpath string, raw json.RawMessage, depth int)
	walk = func(subpath string, raw json.RawMessage, depth int) {
		if len(out) == maxExportTargets || depth > maxExportDepth {
			complete = false
			return
		}
		var target string
		if json.Unmarshal(raw, &target) == nil {
			if strings.HasPrefix(target, "./") {
				out = append(out, exportTarget{subpath, target})
			}
			return
		}
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) == nil {
			for _, v := range list {
				walk(subpath, v, depth+1)
			}
			return
		}
		var object map[string]json.RawMessage
		if json.Unmarshal(raw, &object) == nil {
			for _, key := range slices.Sorted(maps.Keys(object)) {
				walk(subpath, object[key], depth+1)
			}
		}
	}
	var subpaths map[string]json.RawMessage
	if json.Unmarshal(raw, &subpaths) == nil && len(subpaths) > 0 && !slices.ContainsFunc(slices.Collect(maps.Keys(subpaths)), func(k string) bool { return !strings.HasPrefix(k, ".") }) {
		for _, key := range slices.Sorted(maps.Keys(subpaths)) {
			if string(subpaths[key]) == "null" {
				blocked = append(blocked, key)
				continue
			}
			walk(key, subpaths[key], 1)
		}
		return out, blocked, complete
	}
	walk(".", raw, 0)
	return out, blocked, complete
}

// inPackage joins a path a package.json gives to the package directory. It
// returns false for an absolute path and one that leaves the commit's tree.
func inPackage(dir, rel string) (string, bool) {
	if rel == "" || strings.HasPrefix(rel, "/") {
		return "", false
	}
	p := path.Join(dir, rel)
	return p, p != ".." && !strings.HasPrefix(p, "../")
}

// exportPath joins a target of exports to the package directory. It
// returns false for a target that leaves the package directory or has a
// node_modules segment.
func exportPath(dir, target string) (string, bool) {
	p := path.Join(dir, target)
	inside := dir == "." && p != ".." && !strings.HasPrefix(p, "../") || strings.HasPrefix(p, dir+"/")
	return p, inside && !slices.Contains(strings.Split(target, "/"), "node_modules")
}

// starParts splits a pattern at its first and last "*".
func starParts(pattern string) (string, string) {
	prefix, rest, _ := strings.Cut(pattern, "*")
	return prefix, rest[strings.LastIndex(rest, "*")+1:]
}

// blockedBy reports whether a subpath that key serves is set to null by a
// more specific subpath, as Node orders them: an exact key, else the
// pattern with the longer text before "*", else the longer pattern.
func blockedBy(subpath, key string, blocked []string) bool {
	keyPrefix, _ := starParts(key)
	for _, b := range blocked {
		if !strings.Contains(b, "*") {
			if b == subpath {
				return true
			}
			continue
		}
		prefix, suffix := starParts(b)
		matches := len(subpath) >= len(prefix)+len(suffix) && strings.HasPrefix(subpath, prefix) && strings.HasSuffix(subpath, suffix)
		if matches && strings.Contains(key, "*") && (len(prefix) > len(keyPrefix) || len(prefix) == len(keyPrefix) && len(b) > len(key)) {
			return true
		}
	}
	return false
}

// entryFiles returns the files of the commit a package exposes, in path
// order. With exports, they are the files its targets name, and main is
// not used: a target with "*" matches every file with the text before the
// first "*" and after the last, unless a subpath set to null covers the
// file's subpath. Without exports, main resolves as Node resolves it: the
// file, the file with ".js", or its directory's index.js; a package with
// neither field has index.js as its entry.
func (b *builder) entryFiles(dir string, m npmManifest) []string {
	var out []string
	if !m.hasExports {
		p, ok := inPackage(dir, m.main)
		if m.main == "" {
			p, ok = path.Join(dir, "index.js"), true
		}
		if ok {
			for _, candidate := range []string{p, p + ".js", path.Join(p, "index.js")} {
				if b.present[candidate] {
					out = append(out, candidate)
					break
				}
			}
		}
	}
	for _, e := range m.exports {
		p, ok := exportPath(dir, e.target)
		if !ok {
			continue
		}
		if !strings.Contains(p, "*") {
			if b.present[p] {
				out = append(out, p)
			}
			continue
		}
		prefix, suffix := starParts(p)
		keyPrefix, keySuffix := starParts(e.subpath)
		for _, f := range b.in.Files {
			if !b.work.spend(1) {
				break
			}
			if !b.present[f.Path] || len(f.Path) < len(prefix)+len(suffix) || !strings.HasPrefix(f.Path, prefix) || !strings.HasSuffix(f.Path, suffix) {
				continue
			}
			match := f.Path[len(prefix) : len(f.Path)-len(suffix)]
			if strings.ReplaceAll(p, "*", match) != f.Path || slices.Contains(strings.Split(match, "/"), "node_modules") {
				continue
			}
			if strings.Contains(e.subpath, "*") && blockedBy(keyPrefix+match+keySuffix, e.subpath, m.blocked) {
				continue
			}
			out = append(out, f.Path)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
