package repoarch

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/repoindex"
	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// withRecords gives an input the entry points, top-level definitions and
// references of its files.
func withRecords(in Input, entries []repoindex.FileEntryPoint, definitions []repoindex.Symbol, references map[string][]string) Input {
	in.EntryPoints = func(visit func(repoindex.FileEntryPoint) bool) {
		for _, e := range entries {
			if !visit(e) {
				return
			}
		}
	}
	in.Definitions = func(visit func(repoindex.Symbol) bool) {
		for _, d := range definitions {
			if !visit(d) {
				return
			}
		}
	}
	in.ReferencingFiles = func(name string) []string { return references[name] }
	return in
}

// definition is an exported definition whose name is on line.
func definition(at string, line int, kind syntaxanalysis.DefinitionKind, name string) repoindex.Symbol {
	language, _ := syntaxanalysis.LanguageForPath(at)
	text := syntaxanalysis.NewText(name)
	return repoindex.Symbol{Path: at, Language: language, Kind: kind, Name: text, QualifiedName: text, Exported: true,
		NameRange: syntaxanalysis.Range{Start: syntaxanalysis.Position{Line: line}}}
}

func route(at string, line int, framework, method, name string) repoindex.FileEntryPoint {
	return repoindex.FileEntryPoint{Path: at, Line: line, Kind: syntaxanalysis.EntryHTTPRoute, Framework: framework,
		Method: syntaxanalysis.NewText(method), Name: syntaxanalysis.NewText(name)}
}

func featureLines(features []Feature) []string {
	out := []string{}
	for _, f := range features {
		out = append(out, fmt.Sprintf("%s %s %q %s %s:%d %s path=%t", f.Kind, f.Method.Untrusted(), f.Name.Untrusted(), f.Framework, f.At.Path, f.At.Line, f.Module, f.FromPath))
	}
	return out
}

// routeInput is a commit of a Next.js, a SvelteKit, a Nuxt and an ASP.NET
// project, and a package that depends on no route framework.
func routeInput() Input {
	paths := []string{
		"kit/package.json", "kit/src/routes/(.marketing)/pricing/+page.svelte", "kit/src/routes/(app)/about/+page.svelte", "kit/src/routes/+page.svelte",
		"kit/src/routes/about/+page.ts", "kit/src/routes/api/[id]/+server.ts", "kit/src/routes/health/+server.js",
		"nux/package.json", "nux/pages/(.admin)/users.vue", "nux/pages/index.vue", "nux/pages/users/[id].vue", "nux/server/api/hello.get.ts", "nux/server/routes/feed.ts",
		"plain/app/page.tsx", "plain/package.json",
		"shop/Areas/Admin/Pages/Users.cshtml", "shop/Pages/Index.cshtml", "shop/Pages/Orders/Details.cshtml", "shop/Pages/Partial.cshtml",
		"shop/Pages/Shared/_Layout.cshtml", "shop/Shop.csproj",
		"web/app/%5Fsecret/page.tsx", "web/app/(.)photo/page.tsx", "web/app/(shop)/cart/page.tsx", "web/app/shop/index/page.tsx", "web/app/@modal/login/page.tsx", "web/app/_lib/page.tsx", "web/app/api/items/[id]/route.ts", "web/app/api/og/route.tsx",
		"web/components/Button.tsx", "web/package.json",
		"web/pages/_app.tsx", "web/pages/about.test.tsx", "web/pages/api/users.ts", "web/pages/blog/[slug].tsx", "web/pages/index.tsx",
		"web/server/routes.js", "web/server/routes.test.js", "web/src/pages/ignored.tsx",
	}
	contents := map[string]string{
		"kit/package.json":   `{"devDependencies": {"@sveltejs/kit": "^2"}}`,
		"nux/package.json":   `{"dependencies": {"nuxt": "^3"}}`,
		"plain/package.json": `{}`,
		"web/package.json":   `{"dependencies": {"next": "15.0.0", "react": "19.0.0"}}`,

		"shop/Areas/Admin/Pages/Users.cshtml": "@page \"/admin/people\"\n",
		"shop/Pages/Index.cshtml":             "@page\n<h1>Home</h1>\n",
		"shop/Pages/Orders/Details.cshtml":    "@* order details *@\n@page \"{id:int}\"\n@model DetailsModel\n",
		"shop/Pages/Partial.cshtml":           "@model PartialModel\n",
		"shop/Pages/Shared/_Layout.cshtml":    "@page\n",
	}
	handlers, server := "web/app/api/items/[id]/route.ts", "kit/src/routes/api/[id]/+server.ts"
	helper := definition(handlers, 10, syntaxanalysis.KindFunction, "helper")
	helper.Exported = false
	return withRecords(newInput(paths, nil, contents), []repoindex.FileEntryPoint{
		route("web/server/routes.js", 4, "express", "GET", "/health"),
		route("web/server/routes.test.js", 2, "express", "GET", "/test-only"),
	}, []repoindex.Symbol{
		definition(handlers, 1, syntaxanalysis.KindConstant, "revalidate"),
		definition(handlers, 3, syntaxanalysis.KindFunction, "GET"),
		definition(handlers, 7, syntaxanalysis.KindFunction, "POST"),
		helper,
		definition(server, 2, syntaxanalysis.KindFunction, "GET"),
		definition(server, 6, syntaxanalysis.KindFunction, "fallback"),
	}, nil)
}

func TestFileBasedRoutesByPath(t *testing.T) {
	m := Build(routeInput(), Limits{})
	assertLines(t, featureLines(m.Features), []string{
		`http_route GET "/api/[id]" sveltekit kit/src/routes/api/[id]/+server.ts:2 kit path=true`,
		`http_route fallback "/api/[id]" sveltekit kit/src/routes/api/[id]/+server.ts:6 kit path=true`,
		`http_route  "/health" sveltekit kit/src/routes/health/+server.js:1 kit path=true`,
		`http_route GET "/api/hello" nuxt nux/server/api/hello.get.ts:1 nux path=true`,
		`http_route  "/feed" nuxt nux/server/routes/feed.ts:1 nux path=true`,
		`http_route GET "/api/items/[id]" nextjs web/app/api/items/[id]/route.ts:3 web path=true`,
		`http_route POST "/api/items/[id]" nextjs web/app/api/items/[id]/route.ts:7 web path=true`,
		`http_route  "/api/users" nextjs web/pages/api/users.ts:1 web path=true`,
		`http_route GET "/health" express web/server/routes.js:4 web path=false`,
		`ui_entry  "/pricing" sveltekit kit/src/routes/(.marketing)/pricing/+page.svelte:1 kit path=true`,
		`ui_entry  "/about" sveltekit kit/src/routes/(app)/about/+page.svelte:1 kit path=true`,
		`ui_entry  "/" sveltekit kit/src/routes/+page.svelte:1 kit path=true`,
		`ui_entry  "/users" nuxt nux/pages/(.admin)/users.vue:1 nux path=true`,
		`ui_entry  "/" nuxt nux/pages/index.vue:1 nux path=true`,
		`ui_entry  "/users/[id]" nuxt nux/pages/users/[id].vue:1 nux path=true`,
		`ui_entry  "/admin/people" razor_pages shop/Areas/Admin/Pages/Users.cshtml:1 shop path=true`,
		`ui_entry  "/" razor_pages shop/Pages/Index.cshtml:1 shop path=true`,
		`ui_entry  "/Orders/Details/{id:int}" razor_pages shop/Pages/Orders/Details.cshtml:1 shop path=true`,
		`ui_entry  "/Shared/_Layout" razor_pages shop/Pages/Shared/_Layout.cshtml:1 shop path=true`,
		`ui_entry  "/_secret" nextjs web/app/%5Fsecret/page.tsx:1 web path=true`,
		`ui_entry  "/cart" nextjs web/app/(shop)/cart/page.tsx:1 web path=true`,
		`ui_entry  "/login" nextjs web/app/@modal/login/page.tsx:1 web path=true`,
		`ui_entry  "/shop/index" nextjs web/app/shop/index/page.tsx:1 web path=true`,
		`ui_entry  "/blog/[slug]" nextjs web/pages/blog/[slug].tsx:1 web path=true`,
		`ui_entry  "/" nextjs web/pages/index.tsx:1 web path=true`,
	})
	if !m.Complete || len(m.FeaturesIncomplete) != 0 {
		t.Fatalf("complete = %t %v, features incomplete %v", m.Complete, m.Incomplete, m.FeaturesIncomplete)
	}
}

func TestSrcRouteDirectoriesCountWithoutRootOnes(t *testing.T) {
	in := newInput([]string{"package.json", "src/app/page.tsx", "src/pages/about.tsx"}, nil, map[string]string{"package.json": `{"dependencies": {"next": "15"}}`})
	assertLines(t, featureLines(Build(in, Limits{}).Features), []string{
		`ui_entry  "/" nextjs src/app/page.tsx:1 . path=true`,
		`ui_entry  "/about" nextjs src/pages/about.tsx:1 . path=true`,
	})
	// A root directory that exists, even with no route in it, hides its
	// src counterpart.
	next := map[string]string{"package.json": `{"dependencies": {"next": "15"}}`}
	in = newInput([]string{"app/globals.css", "package.json", "pages/about.test.tsx", "src/app/page.tsx", "src/pages/home.tsx"}, nil, next)
	assertLines(t, featureLines(Build(in, Limits{}).Features), []string{})
	in = newInput([]string{"app/pages/index.vue", "package.json", "pages/old.vue", "server/api/users/[id].delete.ts"}, nil, map[string]string{"package.json": `{"dependencies": {"nuxt": "4"}}`})
	assertLines(t, featureLines(Build(in, Limits{}).Features), []string{
		`http_route DELETE "/api/users/[id]" nuxt server/api/users/[id].delete.ts:1 . path=true`,
		`ui_entry  "/" nuxt app/pages/index.vue:1 . path=true`,
	})
}

// Nuxt 4 reads pages from app/pages/ when app/ exists, Nuxt 3 from pages/,
// and an unreadable version from app/pages/ when that exists.
func TestNuxtPagesDirectoryFollowsTheVersion(t *testing.T) {
	for _, test := range []struct {
		version string
		paths   []string
		want    []string
	}{
		{"^4.0.0", []string{"app/app.vue", "pages/index.vue"}, []string{}},
		{"^4.0.0", []string{"pages/index.vue"}, []string{`ui_entry  "/" nuxt pages/index.vue:1 . path=true`}},
		{"^3.12.0", []string{"app/pages/index.vue", "pages/old.vue"}, []string{`ui_entry  "/old" nuxt pages/old.vue:1 . path=true`}},
		{"latest", []string{"app/pages/index.vue", "pages/old.vue"}, []string{`ui_entry  "/" nuxt app/pages/index.vue:1 . path=true`}},
	} {
		contents := map[string]string{"package.json": `{"devDependencies": {"nuxt": "` + test.version + `"}}`}
		got := featureLines(Build(newInput(append(test.paths, "package.json"), nil, contents), Limits{}).Features)
		if !slices.Equal(got, test.want) {
			t.Errorf("nuxt %s %v: %v, want %v", test.version, test.paths, got, test.want)
		}
	}
	for version, want := range map[string]int{"^4.1.0": 4, "~3.12": 3, "=4": 4, "v3.0.0": 3, "4.x": 4, ">=3": -1, "3 || 4": -1, "latest": -1, "workspace:^4": -1, "": -1} {
		if got := majorVersion(version); got != want {
			t.Errorf("majorVersion(%q) = %d, want %d", version, got, want)
		}
	}
}

func TestRazorPageDirective(t *testing.T) {
	for _, test := range []struct {
		content, template string
		page, ok          bool
	}{
		{"@page\n", "", true, true},
		{"Feff  @* a\n b *@\r\n@page \"/x\"\r\n", "/x", true, true},
		{"@model X\n@page\n", "", false, true},
		{"@pages\n", "", false, true},
		{"@* open", "", false, true},
		{"", "", false, true},
		{"@page \"{id}\n", "", true, false},
		{"@page \"a\x01b\"\n", "", true, false},
		{"@page \"" + strings.Repeat("a", maxRouteTemplate+1) + "\"\n", "", true, false},
	} {
		template, page, ok := razorPage([]byte(test.content))
		if template != test.template || page != test.page || ok != test.ok {
			t.Errorf("%q: template %q, page %t, ok %t", test.content, template, page, ok)
		}
	}
}

func TestPackageJSONReader(t *testing.T) {
	for _, test := range []struct {
		content    string
		main       string
		exports    string
		blocked    string
		frameworks []string
		complete   bool
		ok         bool
	}{
		{`{"main": "lib/index.js", "dependencies": {"next": "15"}, "devDependencies": {"nuxt": "3"}}`, "lib/index.js", "[]", "[]", []string{FrameworkNextJS, FrameworkNuxt}, true, true},
		{`{"main": 5, "exports": {".": {"require": ["./cjs/index.js", null], "import": "./esm/index.js"}, "./feature/*": "./src/feature/*.js", "./internal/*": null, "./up": "../x.js"}}`,
			"", "[.=./esm/index.js .=./cjs/index.js ./feature/*=./src/feature/*.js]", "[./internal/*]", nil, true, true},
		{`{"exports": {"import": "./esm.js", "default": "./cjs.js"}, "dependencies": ["next"]}`, "", "[.=./cjs.js .=./esm.js]", "[]", nil, true, true},
		{`{"exports": "./index.js"}`, "", "[.=./index.js]", "[]", nil, true, true},
		{`{"exports": ` + strings.Repeat("[", 40) + `"./a.js"` + strings.Repeat("]", 40) + `}`, "", "[]", "[]", nil, false, true},
		{`{"main": `, "", "[]", "[]", nil, false, false},
		{`[]`, "", "[]", "[]", nil, false, false},
		{`null`, "", "[]", "[]", nil, false, false},
		{``, "", "[]", "[]", nil, false, false},
	} {
		m, complete, ok := parsePackage([]byte(test.content))
		exports := []string{}
		for _, e := range m.exports {
			exports = append(exports, e.subpath+"="+e.target)
		}
		if m.main != test.main || fmt.Sprint(exports) != test.exports || fmt.Sprint(m.blocked) != test.blocked || !slices.Equal(m.frameworks, test.frameworks) || complete != test.complete || ok != test.ok {
			t.Errorf("%.60s: %+v, complete %t, ok %t", test.content, m, complete, ok)
		}
	}
	m, complete, _ := parsePackage([]byte(`{"exports": [` + strings.Repeat(`"./a.js", `, 300) + `"./a.js"]}`))
	if len(m.exports) != maxExportTargets || complete {
		t.Errorf("%d targets of 301 read, complete %t", len(m.exports), complete)
	}

	in := newInput([]string{"other/index.js", "pkg/index.js", "pkg/lib/index.js", "pkg/node_modules/x/index.js", "pkg/src/a.ts", "pkg/src/c.js", "pkg/src/deep/b.ts"}, nil, nil)
	b := &builder{in: in, present: regularFiles(in.Files), work: &work{left: 1_000}}
	for _, test := range []struct{ content, want string }{
		{`{"exports": {".": "./dist/index.js", "./*": "./src/*.ts"}}`, "[pkg/src/a.ts pkg/src/deep/b.ts]"},
		{`{"exports": {"./*": "./src/*.ts", "./deep/*": null}}`, "[pkg/src/a.ts]"},
		{`{"exports": {"./*": "./src/*.ts", "./deep/b": null}}`, "[pkg/src/a.ts]"},
		{`{"exports": {"./deep/*": "./src/deep/*.ts", "./*": null}}`, "[pkg/src/deep/b.ts]"},
		{`{"main": "./src/c.js", "exports": {"import": "./src/a.ts", "require": "./lib/index.js"}}`, "[pkg/lib/index.js pkg/src/a.ts]"},
		{`{"exports": {".": "./node_modules/x/index.js", "./other": "./../other/index.js", "./x/*": "./*/index.js"}}`, "[pkg/lib/index.js]"},
		{`{"main": "../../outside"}`, "[]"},
		{`{"main": "/etc/passwd"}`, "[]"},
		{`{"exports": null}`, "[pkg/index.js]"},
		{`{"main": "lib"}`, "[pkg/lib/index.js]"},
		{`{"main": "./src/c"}`, "[pkg/src/c.js]"},
	} {
		m, _, _ := parsePackage([]byte(test.content))
		if got := fmt.Sprint(b.entryFiles("pkg", m)); got != test.want {
			t.Errorf("%s: entry files %s, want %s", test.content, got, test.want)
		}
	}
}

func apiLines(api []APISymbol) []string {
	out := []string{}
	for _, s := range api {
		out = append(out, fmt.Sprintf("%s %s %s %s:%d declared=%s used=%v users=%d", s.Module, s.Name.Untrusted(), s.Kind, s.At.Path, s.At.Line, s.Declared, s.UsedBy, s.Users))
	}
	return out
}

// apiInput is a commit whose app module imports lib, by file and by name,
// with exported definitions in each language that declares public API.
func apiInput() Input {
	in := newInput([]string{
		"app/main.js", "app/package.json",
		"crate/Cargo.toml", "crate/src/lib.rs",
		"jv/pom.xml", "jv/src/main/java/a/Widget.java",
		"lib/package.json", "lib/src/index.js", "lib/src/util.js", "lib/src/util.test.js",
		"other/x.js",
		"py/pkg/__init__.py", "py/pyproject.toml",
		"svc/api/api.go", "svc/go.mod", "svc/internal/x/x.go", "svc/main.go",
	}, []repoindex.ResolvedImport{
		imp("app/main.js", 1, "lib/src/util.js"),
		{Path: "app/main.js", Line: 2, Name: syntaxanalysis.NewText("slugify"), Files: []string{"lib/src/util.js"}},
		imp("lib/src/index.js", 1, "lib/src/util.js"),
	}, map[string]string{"app/package.json": `{}`, "lib/package.json": `{"name": "lib", "main": "src/index.js"}`})
	secret := definition("lib/src/util.js", 14, syntaxanalysis.KindFunction, "secret")
	secret.Exported = false
	return withRecords(in, nil, []repoindex.Symbol{
		definition("crate/src/lib.rs", 1, syntaxanalysis.KindFunction, "parse"),
		definition("jv/src/main/java/a/Widget.java", 3, syntaxanalysis.KindClass, "Widget"),
		definition("lib/src/index.js", 1, syntaxanalysis.KindFunction, "createApp"),
		definition("lib/src/util.js", 2, syntaxanalysis.KindFunction, "format"),
		definition("lib/src/util.js", 5, syntaxanalysis.KindFunction, "unused"),
		definition("lib/src/util.js", 8, syntaxanalysis.KindFunction, "parse"),
		definition("lib/src/util.js", 11, syntaxanalysis.KindFunction, "slugify"),
		secret,
		definition("lib/src/util.test.js", 1, syntaxanalysis.KindFunction, "fixture"),
		definition("py/pkg/__init__.py", 1, syntaxanalysis.KindFunction, "load"),
		definition("svc/api/api.go", 1, syntaxanalysis.KindModule, "api"),
		definition("svc/api/api.go", 3, syntaxanalysis.KindFunction, "Serve"),
		definition("svc/internal/x/x.go", 1, syntaxanalysis.KindModule, "x"),
		definition("svc/internal/x/x.go", 3, syntaxanalysis.KindFunction, "Hidden"),
		definition("svc/main.go", 1, syntaxanalysis.KindModule, "main"),
		definition("svc/main.go", 3, syntaxanalysis.KindFunction, "Run"),
	}, map[string][]string{
		"fixture": {"app/main.js"},
		"format":  {"app/main.js", "lib/src/index.js"},
		"parse":   {"other/x.js"},
		"secret":  {"app/main.js"},
		"unused":  {"lib/src/index.js"},
	})
}

// A definition is API referenced across modules when a file of another
// module that imports its module references its name or imports it by
// name; a reference from its own module, or from a file that does not
// import the module, does not count.
func TestAPIReferencedAcrossModules(t *testing.T) {
	m := Build(apiInput(), Limits{})
	assertLines(t, apiLines(m.PublicAPI), []string{
		"crate parse function crate/src/lib.rs:1 declared=rust_lib used=[] users=0",
		"jv Widget class jv/src/main/java/a/Widget.java:3 declared=public_type used=[] users=0",
		"lib createApp function lib/src/index.js:1 declared=package_json used=[] users=0",
		"lib format function lib/src/util.js:2 declared= used=[app] users=1",
		"lib slugify function lib/src/util.js:11 declared= used=[app] users=1",
		"py load function py/pkg/__init__.py:1 declared=python_init used=[] users=0",
		"svc Serve function svc/api/api.go:3 declared=go_package used=[] users=0",
	})
	if !m.Complete || len(m.FeaturesIncomplete) != 0 {
		t.Fatalf("complete = %t %v, features incomplete %v", m.Complete, m.Incomplete, m.FeaturesIncomplete)
	}
}

// A feature or API limit, or a file the features need that could not be
// read, makes the features incomplete and leaves the rest of the map
// complete.
func TestFeatureLimitsLeaveTheStructureComplete(t *testing.T) {
	for _, test := range []struct {
		reason string
		input  func() Input
		limits Limits
		change func(*Input)
	}{
		{ReasonFeatures, routeInput, Limits{MaxFeatures: 1}, nil},
		{ReasonPublicAPI, apiInput, Limits{MaxPublicAPI: 1}, nil},
		{ReasonPackageJSON, routeInput, Limits{}, func(in *Input) { delete(in.Contents, "web/package.json") }},
		{ReasonPackageJSON, routeInput, Limits{}, func(in *Input) { in.Contents["web/package.json"] = []byte(`{"dependencies": `) }},
		{ReasonRazorPage, routeInput, Limits{}, func(in *Input) { delete(in.Contents, "shop/Pages/Index.cshtml") }},
		{ReasonRazorPage, routeInput, Limits{MaxFileBytes: 10}, nil},
	} {
		in := test.input()
		if test.change != nil {
			test.change(&in)
		}
		m := Build(in, test.limits)
		if !m.Complete || len(m.Incomplete) != 0 || !slices.Contains(m.FeaturesIncomplete, test.reason) {
			t.Errorf("%s: complete = %t %v, features incomplete %v", test.reason, m.Complete, m.Incomplete, m.FeaturesIncomplete)
		}
	}
	if m := Build(routeInput(), Limits{MaxFeatures: 1}); len(m.Features) != 1 || m.Features[0].Kind != syntaxanalysis.EntryHTTPRoute {
		t.Fatalf("the feature limit kept %v", featureLines(m.Features))
	}
}

func touchedLines(touched []TouchedFeature) []string {
	out := []string{}
	for _, t := range touched {
		f := t.Feature
		out = append(out, fmt.Sprintf("%s %s %s %q %s:%d", t.Change, f.Kind, f.Method.Untrusted(), f.Name.Untrusted(), f.At.Path, f.At.Line))
	}
	return out
}

func TestTouchedFeaturesIncludeAFeatureInADeletedFile(t *testing.T) {
	contents := map[string]string{"web/package.json": `{"dependencies": {"next": "15"}}`}
	base := Build(withRecords(newInput([]string{"api/go.mod", "api/server.go", "web/package.json", "web/pages/about.tsx", "web/pages/old.tsx"}, nil, contents),
		[]repoindex.FileEntryPoint{route("api/server.go", 5, "net_http", "GET", "/users")}, nil, nil), Limits{})
	head := Build(withRecords(newInput([]string{"api/go.mod", "api/server.go", "web/package.json", "web/pages/about.tsx", "web/pages/new.tsx"}, nil, contents),
		[]repoindex.FileEntryPoint{route("api/server.go", 5, "net_http", "GET", "/users"), route("api/server.go", 9, "net_http", "POST", "/users")}, nil, nil), Limits{})
	changes := []repoindex.Change{
		{Path: "web/pages/about.tsx", BasePath: "web/pages/about.tsx"},
		{Path: "web/pages/new.tsx"},
		{BasePath: "web/pages/old.tsx"},
		{Path: "api/server.go", BasePath: "api/server.go"},
	}
	touched, omitted := TouchedFeatures(base, head, changes, 10)
	assertLines(t, touchedLines(touched), []string{
		`changed http_route GET "/users" api/server.go:5`,
		`added http_route POST "/users" api/server.go:9`,
		`changed ui_entry  "/about" web/pages/about.tsx:1`,
		`added ui_entry  "/new" web/pages/new.tsx:1`,
		`removed ui_entry  "/old" web/pages/old.tsx:1`,
	})
	if omitted != 0 {
		t.Fatalf("omitted %d", omitted)
	}
	if touched, omitted := TouchedFeatures(base, head, changes, 2); len(touched) != 2 || omitted != 3 {
		t.Fatalf("limit 2: %v, %d omitted", touchedLines(touched), omitted)
	}
	// A moved page removes its old route and adds its new one; an untouched
	// file adds nothing.
	moved := []repoindex.Change{{Path: "web/pages/new.tsx", BasePath: "web/pages/old.tsx"}}
	touched, _ = TouchedFeatures(base, head, moved, 10)
	assertLines(t, touchedLines(touched), []string{`added ui_entry  "/new" web/pages/new.tsx:1`, `removed ui_entry  "/old" web/pages/old.tsx:1`})
	if touched, _ := TouchedFeatures(base, head, nil, -1); len(touched) != 0 {
		t.Fatalf("no change touched %v", touchedLines(touched))
	}
}
