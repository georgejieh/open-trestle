package semanticimpact

import (
	"go/ast"
	"go/token"
	"strconv"
	"strings"

	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// goRouteWords maps the method names that register a route, per router, to
// the HTTP method they declare; an empty method accepts any.
var goRouteWords = func() map[string]map[string]string {
	words := map[string]map[string]string{
		"net_http": {"Handle": "", "HandleFunc": ""},
		"chi":      {"Handle": "", "HandleFunc": ""},
		"gin":      {"Any": ""},
		"echo":     {"Any": ""},
	}
	for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"} {
		words["gin"][method] = method
		words["echo"][method] = method
		words["chi"][method[:1]+strings.ToLower(method[1:])] = method
	}
	return words
}()

// goRouters are the router packages by import path, in the order that
// decides between two routers whose methods share a name.
var goRouters = []struct{ framework, path string }{
	{"chi", "github.com/go-chi/chi"},
	{"gin", "github.com/gin-gonic/gin"},
	{"echo", "github.com/labstack/echo"},
	{"net_http", "net/http"},
}

// entryPoints records func main of package main, flag.Parse called in it,
// routes registered with net/http, chi, gin and echo, and cobra commands. A
// router method counts only when the file imports the router's package. A
// route pattern or command name that is not a string literal is dynamic.
func (w goWalker) entryPoints(file *ast.File) {
	paths := map[string]string{}
	for _, spec := range file.Imports {
		if spec.Path == nil {
			continue
		}
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name := defaultImportName(path)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		paths[name] = path
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || file.Name == nil || file.Name.Name != "main" || fn.Recv != nil || fn.Name.Name != "main" || fn.Type.TypeParams != nil {
			continue
		}
		w.entry(syntaxanalysis.EntryProgramMain, syntaxanalysis.FrameworkLanguage, "", fn, nil, false)
		if fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && packageCall(call, paths) == "flag" && call.Fun.(*ast.SelectorExpr).Sel.Name == "Parse" {
				w.entry(syntaxanalysis.EntryCLICommand, "flag", "", call, nil, false)
			}
			return true
		})
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			w.route(n, paths)
		case *ast.CompositeLit:
			w.cobraCommand(n, paths)
		}
		return true
	})
}

// packageCall returns the import path of the package whose function the
// call names, as in http.HandleFunc, or "".
func packageCall(call *ast.CallExpr, paths map[string]string) string {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	if x, ok := sel.X.(*ast.Ident); ok && x.Obj == nil {
		return paths[x.Name]
	}
	return ""
}

func importsPackage(paths map[string]string, prefix string) bool {
	for _, path := range paths {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

// route records a call that registers a route: Handle and HandleFunc of
// net/http, on the package or a ServeMux, and the route methods of a chi,
// gin or echo router. A chi method named after an HTTP method, such as Get,
// counts only with a literal pattern starting with a slash, because many
// types have methods of those names.
func (w goWalker) route(call *ast.CallExpr, paths map[string]string) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || len(call.Args) < 2 {
		return
	}
	word := sel.Sel.Name
	framework := ""
	switch pkg := packageCall(call, paths); {
	case pkg == "net/http":
		if _, ok := goRouteWords["net_http"][word]; ok {
			framework = "net_http"
		}
	case pkg != "":
	default:
		for _, router := range goRouters {
			if _, ok := goRouteWords[router.framework][word]; ok && importsPackage(paths, router.path) {
				framework = router.framework
				break
			}
		}
	}
	if framework == "" {
		return
	}
	method := goRouteWords[framework][word]
	name, text, literal := w.stringLiteral(call.Args[0])
	if framework == "chi" && method != "" && (!literal || !strings.HasPrefix(text, "/")) {
		return
	}
	if !literal {
		w.entry(syntaxanalysis.EntryHTTPRoute, framework, method, call, nil, true)
		return
	}
	if framework == "net_http" {
		// A ServeMux pattern may start with a method: "GET /items/{id}".
		if verb, rest, ok := strings.Cut(text, " "); ok {
			if upper, known := syntaxanalysis.HTTPMethod(verb); known && upper == verb {
				method = verb
				name.Start += len(text) - len(strings.TrimLeft(rest, " "))
			}
		}
	}
	w.entry(syntaxanalysis.EntryHTTPRoute, framework, method, call, []syntaxanalysis.Span{name}, false)
}

// cobraCommand records a cobra.Command literal, named by the first word of
// its Use field.
func (w goWalker) cobraCommand(lit *ast.CompositeLit, paths map[string]string) {
	sel, ok := lit.Type.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Command" {
		return
	}
	if x, ok := sel.X.(*ast.Ident); !ok || x.Obj != nil || paths[x.Name] != "github.com/spf13/cobra" {
		return
	}
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, ok := kv.Key.(*ast.Ident); !ok || key.Name != "Use" {
			continue
		}
		name, text, literal := w.stringLiteral(kv.Value)
		if !literal {
			w.entry(syntaxanalysis.EntryCLICommand, "cobra", "", lit, nil, true)
			return
		}
		if end := strings.IndexAny(text, " \t"); end >= 0 {
			name.End = name.Start + end
		}
		w.entry(syntaxanalysis.EntryCLICommand, "cobra", "", lit, []syntaxanalysis.Span{name}, false)
		return
	}
	w.entry(syntaxanalysis.EntryCLICommand, "cobra", "", lit, nil, false)
}

// stringLiteral returns the span and the text of a string literal between
// its quotes, as written.
func (w goWalker) stringLiteral(expr ast.Expr) (syntaxanalysis.Span, string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING || len(lit.Value) < 2 {
		return syntaxanalysis.Span{}, "", false
	}
	s := w.node(lit)
	if s.End-s.Start != len(lit.Value) {
		return syntaxanalysis.Span{}, "", false
	}
	return syntaxanalysis.Span{Start: s.Start + 1, End: s.End - 1}, lit.Value[1 : len(lit.Value)-1], true
}

func (w goWalker) entry(kind syntaxanalysis.EntryKind, framework, method string, node ast.Node, names []syntaxanalysis.Span, dynamic bool) {
	w.raw.EntryPoints = append(w.raw.EntryPoints, syntaxanalysis.RawEntryPoint{
		Kind: kind, Framework: framework, Method: method, Names: names, Node: w.node(node), Dynamic: dynamic,
	})
}
