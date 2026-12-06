package syntaxwasm

import (
	"errors"
	"fmt"
	"testing"

	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

func TestLiteralNameKeepsOnlySingleLiterals(t *testing.T) {
	for _, c := range []struct {
		language syntaxanalysis.Language
		text     string
		want     string
		literal  bool
	}{
		{syntaxanalysis.LanguagePython, `"/users"`, "/users", true},
		{syntaxanalysis.LanguagePython, `r'/a\d'`, `/a\d`, true},
		{syntaxanalysis.LanguagePython, `"""/doc"""`, "/doc", true},
		{syntaxanalysis.LanguagePython, `f"/users/{id}"`, "", false},
		{syntaxanalysis.LanguagePython, `"/a" "/b"`, "", false},
		{syntaxanalysis.LanguagePython, `PREFIX + "/x"`, "", false},
		{syntaxanalysis.LanguagePython, `"/a\"b"`, `/a\"b`, true},
		{syntaxanalysis.LanguageJavaScript, "`/static`", "/static", true},
		{syntaxanalysis.LanguageJavaScript, "`/users/${id}`", "", false},
		{syntaxanalysis.LanguageJavaScript, `{ "/jsx" }`, "/jsx", true},
		{syntaxanalysis.LanguageJavaScript, `{path}`, "", false},
		{syntaxanalysis.LanguageJava, `"/x"`, "/x", true},
		{syntaxanalysis.LanguageJava, `'x'`, "", false},
		{syntaxanalysis.LanguageCSharp, `@"/v"`, "/v", true},
		{syntaxanalysis.LanguageCSharp, `$"/{id}"`, "", false},
		{syntaxanalysis.LanguagePHP, `'/{id}'`, "/{id}", true},
		{syntaxanalysis.LanguagePHP, `"/{id}"`, "/{id}", true},
		{syntaxanalysis.LanguagePHP, `"/$id"`, "", false},
		{syntaxanalysis.LanguageRuby, `:users`, "users", true},
		{syntaxanalysis.LanguageRuby, `:"admin"`, "admin", true},
		{syntaxanalysis.LanguageRuby, `"/u/#{id}"`, "", false},
		{syntaxanalysis.LanguageRust, `r#"/raw"#`, "/raw", true},
		{syntaxanalysis.LanguageRust, `format!("/x")`, "", false},
		{syntaxanalysis.LanguageSwift, `"hello"`, "hello", true},
		{syntaxanalysis.LanguageSwift, `"\(name)"`, "", false},
		{syntaxanalysis.LanguageSwift, `#"a"#`, "a", true},
		{syntaxanalysis.LanguageHTML, `/submit`, "/submit", true},
		{syntaxanalysis.LanguageHTML, `{{ url }}`, "", false},
	} {
		content := []byte("(" + c.text + ")")
		inner, literal := literalName(c.language, content, syntaxanalysis.Span{Start: 1, End: len(content) - 1})
		got := ""
		if literal {
			got = string(content[inner.Start:inner.End])
		}
		if literal != c.literal || got != c.want {
			t.Errorf("%s %s: %q %v, want %q %v", c.language, c.text, got, literal, c.want, c.literal)
		}
	}
}

func TestGateFrameworkNeedsAnImport(t *testing.T) {
	for _, c := range []struct {
		token   string
		sources []string
		want    string
		ok      bool
	}{
		{"express", []string{"express"}, "express", true},
		{"express", []string{"@koa/router"}, "koa", true},
		{"express", []string{"expressive"}, "", false},
		{"express", nil, "", false},
		{"fastapi", []string{"flask"}, "flask", true},
		{"symfony", []string{`Symfony\Component\Routing\Attribute\Route`}, "symfony", true},
		{"jax_rs", []string{"jakarta.ws.rs"}, "jax_rs", true},
		{"spring", nil, "spring", true},
	} {
		if got, ok := gateFramework(c.token, c.sources); got != c.want || ok != c.ok {
			t.Errorf("%s %v: %q %v", c.token, c.sources, got, ok)
		}
	}
}

func TestEntryMethodReadsTheFrameworkWords(t *testing.T) {
	for _, c := range []struct {
		framework, word, want string
		ok                    bool
	}{
		{"spring", "GetMapping", "GET", true},
		{"spring", "RequestMapping", "", true},
		{"spring", "Override", "", false},
		{"aspnet", "HttpPost", "POST", true},
		{"aspnet", "MapDelete", "DELETE", true},
		{"aspnet", "MapGroup", "", false},
		{"jax_rs", "PUT", "PUT", true},
		{"jax_rs", "Produces", "", false},
		{"express", "get", "GET", true},
		{"express", "use", "", false},
		{"koa", "del", "DELETE", true},
		{"flask", "route", "", true},
		{"click", "get", "", false},
	} {
		if got, ok := entryMethod(syntaxanalysis.LanguageJava, c.framework, c.word); got != c.want || ok != c.ok {
			t.Errorf("%s %s: %q %v", c.framework, c.word, got, ok)
		}
	}
}

func TestResolveEntriesDropsWhatNamesNoEntryPoint(t *testing.T) {
	content := []byte(`import express from "express"; app.get("/a", h); cache.get("key", f); app.get(path, h); app.use("/b", h)`)
	span := func(text string) syntaxanalysis.Span {
		at := indexOf(t, content, text)
		return syntaxanalysis.Span{Start: at, End: at + len(text)}
	}
	raw := syntaxanalysis.RawFile{
		Imports: []syntaxanalysis.RawImport{{Source: span("express"), Node: span(`import express from "express";`)}},
		EntryPoints: []syntaxanalysis.RawEntryPoint{
			{Kind: syntaxanalysis.EntryHTTPRoute, Framework: "express", Method: "get", Names: []syntaxanalysis.Span{span(`"/a"`)}, Node: span(`app.get("/a", h)`)},
			{Kind: syntaxanalysis.EntryHTTPRoute, Framework: "express", Method: "get", Names: []syntaxanalysis.Span{span(`"key"`)}, Node: span(`cache.get("key", f)`)},
			{Kind: syntaxanalysis.EntryHTTPRoute, Framework: "express", Method: "get", Names: []syntaxanalysis.Span{span("path")}, Node: span("app.get(path, h)")},
			{Kind: syntaxanalysis.EntryHTTPRoute, Framework: "express", Method: "use", Names: []syntaxanalysis.Span{span(`"/b"`)}, Node: span(`app.use("/b", h)`)},
		},
	}
	resolveEntries(syntaxanalysis.LanguageJavaScript, content, &raw)
	if len(raw.EntryPoints) != 2 {
		t.Fatalf("entry points = %+v", raw.EntryPoints)
	}
	first, second := raw.EntryPoints[0], raw.EntryPoints[1]
	if first.Method != "GET" || first.Dynamic || string(content[first.Names[0].Start:first.Names[0].End]) != "/a" {
		t.Errorf("literal route = %+v", first)
	}
	if !second.Dynamic || len(second.Names) != 0 {
		t.Errorf("dynamic route = %+v", second)
	}
}

func TestLeadingArgumentsStopAtTheFirstLabel(t *testing.T) {
	for list, want := range map[string][]string{
		`("users", ":id", use: update)`:  {`"users"`, `":id"`},
		`( "a,b" , f(x, y) )`:            {`"a,b"`, `f(x, y)`},
		`("files", "\(folder)")`:         {`"files"`, `"\(folder)"`},
		`(use: index)`:                   nil,
		`()`:                             nil,
		`[0]`:                            nil,
		`(x ? a : b, "/p", handler: h)`:  {`x ? a : b`, `"/p"`},
		`("\"q\"", _unused: 1, "after")`: {`"\"q\""`},
	} {
		content := []byte("app.get" + list + " {}")
		var got []string
		for _, s := range leadingArguments(content, syntaxanalysis.Span{Start: len("app.get"), End: len("app.get") + len(list)}) {
			got = append(got, string(content[s.Start:s.End]))
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("leadingArguments(%s) = %q, want %q", list, got, want)
		}
	}
}

func TestRawFileRefusesAnEntryNameOutsideItsNode(t *testing.T) {
	roles, err := captureRoles([]string{"entry.http_route.express", "entry.name"})
	if err != nil {
		t.Fatal(err)
	}
	result := analysisResult{matches: []match{{captures: []capture{{index: 0, start: 10, end: 20}, {index: 1, start: 1, end: 2}}}}}
	if _, _, err := rawFile(make([]byte, 30), result, roles); !errors.Is(err, errProtocol) {
		t.Fatalf("a name outside its node was accepted: %v", err)
	}
}

func indexOf(t *testing.T, content []byte, text string) int {
	t.Helper()
	for i := 0; i+len(text) <= len(content); i++ {
		if string(content[i:i+len(text)]) == text {
			return i
		}
	}
	t.Fatalf("%q not found", text)
	return -1
}
