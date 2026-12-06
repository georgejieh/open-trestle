package repoarch

import (
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/georgejieh/open-trestle/repoindex"
	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// Frameworks whose routes and pages come from file paths.
const (
	FrameworkNextJS     = "nextjs"
	FrameworkSvelteKit  = "sveltekit"
	FrameworkNuxt       = "nuxt"
	FrameworkRazorPages = "razor_pages"
)

// maxRazorPages bounds the Razor files a map reads, and maxRouteTemplate
// the length of a page's route template, in bytes.
const (
	maxRazorPages    = 1_000
	maxRouteTemplate = 1_024
)

// MethodFallback is the method of a SvelteKit fallback handler, which
// serves the methods that have no handler of their own.
const MethodFallback = "fallback"

// pathRoute is a route or page a framework derives from a file's path.
// methods marks a file of HTTP handlers, each an exported function named
// for its method.
type pathRoute struct {
	kind      syntaxanalysis.EntryKind
	framework string
	method    string
	name      string
	methods   bool
}

var scriptExtensions = []string{".js", ".jsx", ".ts", ".tsx"}

// routeDirs are the directories of a package, relative to it, whose
// presence decides where a framework looks for routes.
var routeDirs = []string{"pages", "app", "app/pages"}

// npmRoutes returns the routes of the files of each npm package that
// depends on a route framework, by path. A file belongs to the package of
// the nearest package.json above it. A route directory exists when any file
// of the commit lies under it; test files give no routes.
func (b *builder) npmRoutes(packages map[string]*npmPackage) map[string]pathRoute {
	routes := map[string]pathRoute{}
	type owned struct {
		pkg       *npmPackage
		path, rel string
	}
	var files []owned
	for _, f := range b.in.Files {
		if !b.present[f.Path] {
			continue
		}
		for d := path.Dir(f.Path); ; d = path.Dir(d) {
			if pkg, ok := packages[d]; ok {
				if len(pkg.frameworks) == 0 {
					break
				}
				rel := relativeTo(d, f.Path)
				for _, dir := range routeDirs {
					if strings.HasPrefix(rel, dir+"/") {
						pkg.routeDirs[dir] = true
					}
				}
				if m, ok := b.members[f.Path]; ok && m.role != repoindex.RoleTest {
					files = append(files, owned{pkg, f.Path, rel})
				}
				break
			}
			if d == "." {
				break
			}
		}
	}
	for _, f := range files {
		for _, framework := range f.pkg.frameworks {
			var r pathRoute
			ok := false
			switch framework {
			case FrameworkNextJS:
				r, ok = nextRoute(f.rel, f.pkg.routeDirs)
			case FrameworkSvelteKit:
				r, ok = svelteKitRoute(f.rel)
			case FrameworkNuxt:
				r, ok = nuxtRoute(f.rel, nuxtPages(f.pkg))
			}
			if ok {
				r.framework = framework
				routes[f.path] = r
				break
			}
		}
	}
	return routes
}

func relativeTo(dir, filePath string) string {
	if dir == "." {
		return filePath
	}
	return filePath[len(dir)+1:]
}

// stemOf returns a path without its extension when the extension is one of
// extensions; a TypeScript declaration file is none.
func stemOf(filePath string, extensions []string) (string, bool) {
	extension := path.Ext(filePath)
	if !slices.Contains(extensions, extension) || strings.HasSuffix(filePath, ".d.ts") {
		return "", false
	}
	return strings.TrimSuffix(filePath, extension), true
}

// routeName joins route segments with "/", leaving out a last segment
// that names the index of its directory.
func routeName(segments []string, index func(string) bool) string {
	if n := len(segments); n > 0 && index(segments[n-1]) {
		segments = segments[:n-1]
	}
	return "/" + strings.Join(segments, "/")
}

func isIndex(segment string) bool { return segment == "index" }

func never(string) bool { return false }

// group reports a route group, a directory written "(name)" that the URL
// leaves out.
func group(segment string) bool {
	return len(segment) > 2 && segment[0] == '(' && segment[len(segment)-1] == ')'
}

// nextRoute applies the Next.js conventions. In the pages router every
// script under pages/ is a page, those under pages/api API routes, except
// _app, _document and _error. In the app router a page file is a page and
// a route.js or route.ts file holds handlers; every directory is a segment, route groups
// and parallel route slots (@name) are left out of the URL, a directory
// written %5Fname is the segment _name, and a private directory (_name) or
// an intercepting route ("(.)name"), which shows at another route's URL,
// keeps its files out. src/pages and src/app count only when pages and app
// do not exist.
func nextRoute(rel string, dirs map[string]bool) (pathRoute, bool) {
	for _, root := range []string{"pages", "app"} {
		within, ok := strings.CutPrefix(rel, root+"/")
		if !ok && !dirs[root] {
			within, ok = strings.CutPrefix(rel, "src/"+root+"/")
		}
		if !ok {
			continue
		}
		stem, ok := stemOf(within, scriptExtensions)
		if !ok {
			return pathRoute{}, false
		}
		segments := strings.Split(stem, "/")
		if root == "pages" {
			if stem == "_app" || stem == "_document" || stem == "_error" {
				return pathRoute{}, false
			}
			kind := syntaxanalysis.EntryUI
			if segments[0] == "api" {
				kind = syntaxanalysis.EntryHTTPRoute
			}
			return pathRoute{kind: kind, name: routeName(segments, isIndex)}, true
		}
		file, url := segments[len(segments)-1], []string{}
		for _, s := range segments[:len(segments)-1] {
			switch {
			case strings.HasPrefix(s, "_") || strings.HasPrefix(s, "(."):
				return pathRoute{}, false
			case group(s) || strings.HasPrefix(s, "@"):
			case len(s) >= 3 && strings.EqualFold(s[:3], "%5F"):
				url = append(url, "_"+s[3:])
			default:
				url = append(url, s)
			}
		}
		switch file {
		case "page":
			return pathRoute{kind: syntaxanalysis.EntryUI, name: routeName(url, never)}, true
		case "route":
			if ext := path.Ext(within); ext != ".js" && ext != ".ts" {
				return pathRoute{}, false
			}
			return pathRoute{kind: syntaxanalysis.EntryHTTPRoute, name: routeName(url, never), methods: true}, true
		}
		return pathRoute{}, false
	}
	return pathRoute{}, false
}

// svelteKitRoute applies the SvelteKit conventions under src/routes: a
// +page.svelte file is a page, also with a layout reset (+page@name), and a
// +server file holds handlers. Route groups are left out of the URL.
func svelteKitRoute(rel string) (pathRoute, bool) {
	within, ok := strings.CutPrefix(rel, "src/routes/")
	if !ok {
		return pathRoute{}, false
	}
	segments := strings.Split(within, "/")
	file, url := segments[len(segments)-1], []string{}
	for _, s := range segments[:len(segments)-1] {
		if !group(s) {
			url = append(url, s)
		}
	}
	name := routeName(url, never)
	switch {
	case file == "+page.svelte" || strings.HasPrefix(file, "+page@") && strings.HasSuffix(file, ".svelte"):
		return pathRoute{kind: syntaxanalysis.EntryUI, name: name}, true
	case file == "+server.js" || file == "+server.ts":
		return pathRoute{kind: syntaxanalysis.EntryHTTPRoute, name: name, methods: true}, true
	}
	return pathRoute{}, false
}

var (
	nuxtPageExtensions   = []string{".vue", ".js", ".jsx", ".mjs", ".ts", ".tsx"}
	nuxtServerExtensions = []string{".js", ".mjs", ".ts"}
)

// nuxtPages returns the pages directory of a Nuxt package: from Nuxt 4,
// app/pages/ when app/ exists and pages/ otherwise; up to Nuxt 3, pages/;
// for a version that cannot be read, app/pages/ when it exists.
func nuxtPages(pkg *npmPackage) string {
	if pkg.nuxtMajor >= 4 && pkg.routeDirs["app"] || pkg.nuxtMajor < 0 && pkg.routeDirs["app/pages"] {
		return "app/pages/"
	}
	return "pages/"
}

// nuxtRoute applies the Nuxt conventions: every component under the pages
// directory is a page, with route groups left out of the URL; a handler
// under server/api/ serves /api and one under server/routes/ serves the
// root, for the method a suffix such as .get names.
func nuxtRoute(rel, pages string) (pathRoute, bool) {
	if within, ok := strings.CutPrefix(rel, pages); ok {
		stem, ok := stemOf(within, nuxtPageExtensions)
		if !ok {
			return pathRoute{}, false
		}
		url := slices.DeleteFunc(strings.Split(stem, "/"), group)
		return pathRoute{kind: syntaxanalysis.EntryUI, name: routeName(url, isIndex)}, true
	}
	for _, server := range []struct{ dir, prefix string }{{"server/api/", "api/"}, {"server/routes/", ""}} {
		within, ok := strings.CutPrefix(rel, server.dir)
		if !ok {
			continue
		}
		stem, ok := stemOf(within, nuxtServerExtensions)
		if !ok {
			return pathRoute{}, false
		}
		r := pathRoute{kind: syntaxanalysis.EntryHTTPRoute}
		if suffix := path.Ext(stem); suffix != "" {
			if method, ok := syntaxanalysis.HTTPMethod(suffix[1:]); ok && suffix[1:] == strings.ToLower(method) {
				r.method, stem = method, strings.TrimSuffix(stem, suffix)
			}
		}
		r.name = routeName(strings.Split(server.prefix+stem, "/"), isIndex)
		return r, true
	}
	return pathRoute{}, false
}

// razorFile is a Razor file under a Pages directory of an ASP.NET project,
// with its path within the project.
type razorFile struct{ path, rel string }

// razorPages returns the .cshtml files of a commit in Pages/ or
// Areas/<area>/Pages/ of the nearest directory holding a .csproj file. It
// returns at most maxRazorPages, and whether there were
// more.
func razorPages(files []repoindex.FileEntry, present map[string]bool) ([]razorFile, bool) {
	projects := map[string]bool{}
	for _, f := range files {
		if path.Ext(f.Path) == ".csproj" && present[f.Path] {
			projects[path.Dir(f.Path)] = true
		}
	}
	var out []razorFile
	for _, f := range files {
		if len(projects) == 0 || path.Ext(f.Path) != ".cshtml" || !present[f.Path] || f.Role == repoindex.RoleVendored {
			continue
		}
		for d := path.Dir(f.Path); ; d = path.Dir(d) {
			if projects[d] {
				rel := relativeTo(d, f.Path)
				parts := strings.Split(rel, "/")
				if parts[0] == "Pages" || len(parts) > 3 && parts[0] == "Areas" && parts[2] == "Pages" {
					if len(out) == maxRazorPages {
						return out, true
					}
					out = append(out, razorFile{f.Path, rel})
				}
				break
			}
			if d == "." {
				break
			}
		}
	}
	return out, false
}

// razorRoutes adds the Razor pages of the commit: each file whose first
// directive is @page, routed by its path below Pages, with its area first
// and Index naming its directory, unless the directive's template replaces
// or extends that route.
func (b *builder) razorRoutes(routes map[string]pathRoute) {
	pages, cut := razorPages(b.in.Files, b.present)
	if cut {
		b.cut(ReasonRazorPage)
	}
	for _, page := range pages {
		if m, ok := b.members[page.path]; !ok || m.role == repoindex.RoleTest {
			continue
		}
		data, ok := b.content(page.path, ReasonRazorPage)
		if !ok {
			continue
		}
		template, isPage, ok := razorPage(data)
		if !ok {
			b.cut(ReasonRazorPage)
			continue
		}
		if !isPage {
			continue
		}
		segments := strings.Split(strings.TrimSuffix(page.rel, ".cshtml"), "/")
		if segments[0] == "Areas" {
			segments = append([]string{segments[1]}, segments[3:]...)
		} else {
			segments = segments[1:]
		}
		name := routeName(segments, func(s string) bool { return strings.EqualFold(s, "index") })
		switch {
		case strings.HasPrefix(template, "/"):
			name = template
		case strings.HasPrefix(template, "~/"):
			name = template[1:]
		case template != "" && name == "/":
			name += template
		case template != "":
			name += "/" + template
		}
		routes[page.path] = pathRoute{kind: syntaxanalysis.EntryUI, framework: FrameworkRazorPages, name: name}
	}
}

// razorPage reads the first directive of a Razor file after any comments.
// It reports whether the directive is @page and returns the route template
// the directive gives, if any. It returns false when the template has no
// closing quote, is longer than maxRouteTemplate, or holds a control
// character or text that is not UTF-8.
func razorPage(content []byte) (string, bool, bool) {
	text := strings.TrimPrefix(string(content), "Feff")
	for {
		text = strings.TrimLeft(text, " \t\r\n")
		comment, ok := strings.CutPrefix(text, "@*")
		if !ok {
			break
		}
		_, after, closed := strings.Cut(comment, "*@")
		if !closed {
			return "", false, true
		}
		text = after
	}
	rest, ok := strings.CutPrefix(text, "@page")
	if !ok || rest != "" && !strings.ContainsRune(" \t\r\n", rune(rest[0])) {
		return "", false, true
	}
	line, _, _ := strings.Cut(rest, "\n")
	line = strings.TrimSpace(line)
	quoted, ok := strings.CutPrefix(line, `"`)
	if !ok {
		return "", true, true
	}
	template, _, closed := strings.Cut(quoted, `"`)
	if !closed || len(template) > maxRouteTemplate || !utf8.ValidString(template) || strings.ContainsFunc(template, unicode.IsControl) {
		return "", true, false
	}
	return template, true, true
}
