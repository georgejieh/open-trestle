package syntaxwasm

import (
	"bytes"
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/syntaxanalysis"
)

// gatedFramework is a framework that an entry point pattern can stand for,
// with the import sources that show a file uses it.
type gatedFramework struct {
	framework string
	imports   []string
}

// entryGates maps the framework token of a pattern to the frameworks it can
// stand for, in order. Several frameworks share some shapes, such as
// app.get(path, handler): the entry point takes the first of them that the
// file imports, and is dropped when the file imports none. A token without
// a gate is the framework itself.
var entryGates = map[string][]gatedFramework{
	"fastapi":            {{"fastapi", []string{"fastapi"}}, {"flask", []string{"flask"}}},
	"django":             {{"django", []string{"django"}}},
	"click":              {{"click", []string{"click"}}, {"typer", []string{"typer"}}},
	"argparse":           {{"argparse", []string{"argparse"}}},
	"express":            {{"express", []string{"express"}}, {"koa", []string{"koa", "@koa/router", "koa-router"}}, {"fastify", []string{"fastify"}}},
	"commander":          {{"commander", []string{"commander"}}, {"yargs", []string{"yargs"}}},
	"react_router":       {{"react_router", []string{"react-router", "react-router-dom", "react-router-native"}}},
	"jax_rs":             {{"jax_rs", []string{"javax.ws.rs", "jakarta.ws.rs"}}},
	"picocli":            {{"picocli", []string{"picocli"}}},
	"system_commandline": {{"system_commandline", []string{"System.CommandLine"}}},
	"symfony":            {{"symfony", []string{"Symfony"}}},
	"sinatra":            {{"sinatra", []string{"sinatra"}}},
	"thor":               {{"thor", []string{"thor"}}},
	"axum":               {{"axum", []string{"axum"}}},
	"actix":              {{"actix", []string{"actix_web"}}},
	"clap":               {{"clap", []string{"clap"}}},
	"vapor":              {{"vapor", []string{"Vapor"}}},
	"argument_parser":    {{"argument_parser", []string{"ArgumentParser"}}},
	"swiftui":            {{"swiftui", []string{"SwiftUI"}}},
}

// Frameworks whose command names are the first word of a usage line, and
// frameworks whose route patterns start with a slash or an asterisk.
var (
	usageNames = map[string]bool{"commander": true, "yargs": true, "thor": true}
	pathNames  = map[string]bool{"express": true, "koa": true, "fastify": true}
)

// methodlessWords are the method words, per framework, that declare a route
// for any method or a resource with several.
var methodlessWords = map[string][]string{
	"fastapi": {"route", "api_route"}, "flask": {"route"},
	"express": {"all"}, "koa": {"all"}, "fastify": {"all"},
	"rails":   {"match", "resources", "resource"},
	"laravel": {"any", "match", "resource", "apiResource"},
	"actix":   {"route"}, "axum": {"any"},
	"aspnet": {"Route", "Map"}, "spring": {"RequestMapping"},
}

// resolveEntries turns the entry points of a file's patterns into records:
// it gives each the framework its imports show, reads its method word and
// reads its name literals. A name that is not a single string literal, such
// as a variable or a string with interpolation, makes the entry point
// dynamic.
func resolveEntries(language syntaxanalysis.Language, content []byte, raw *syntaxanalysis.RawFile) {
	if len(raw.EntryPoints) == 0 {
		return
	}
	sources := make([]string, 0, len(raw.Imports))
	for _, i := range raw.Imports {
		sources = append(sources, string(content[i.Source.Start:i.Source.End]))
	}
	kept := raw.EntryPoints[:0]
	for _, e := range raw.EntryPoints {
		framework, ok := gateFramework(e.Framework, sources)
		if !ok {
			continue
		}
		method, ok := entryMethod(language, framework, e.Method)
		if !ok {
			continue
		}
		e.Framework, e.Method = framework, method
		if framework == "vapor" && len(e.Names) == 1 {
			e.Names = leadingArguments(content, e.Names[0])
		}
		var names []syntaxanalysis.Span
		for _, s := range e.Names {
			inner, literal := literalName(language, content, s)
			if !literal {
				names, e.Dynamic = nil, true
				break
			}
			names = append(names, inner)
		}
		e.Names = names
		if len(names) > 0 {
			first := string(content[names[0].Start:names[0].End])
			if usageNames[framework] {
				if end := strings.IndexAny(first, " \t"); end >= 0 {
					names[0].End = names[0].Start + end
				}
			}
			if pathNames[framework] && !strings.HasPrefix(first, "/") && !strings.HasPrefix(first, "*") {
				continue
			}
			if language == syntaxanalysis.LanguageHTML && !htmlResource(first) {
				continue
			}
		}
		kept = append(kept, e)
	}
	raw.EntryPoints = kept
}

// gateFramework returns the framework a token stands for in a file with
// these import sources.
func gateFramework(token string, sources []string) (string, bool) {
	gates, gated := entryGates[token]
	if !gated {
		return token, true
	}
	for _, g := range gates {
		for _, prefix := range g.imports {
			for _, source := range sources {
				source = strings.TrimPrefix(source, `\`)
				rest, ok := strings.CutPrefix(source, prefix)
				if ok && (rest == "" || strings.ContainsAny(rest[:1], `/.:\`)) {
					return g.framework, true
				}
			}
		}
	}
	return "", false
}

// entryMethod reads the method word a pattern captured, as written. It
// returns the HTTP method, empty for a word that names a route for any
// method or a resource, and false for a word that names no entry point.
func entryMethod(language syntaxanalysis.Language, framework, word string) (string, bool) {
	if word == "" || slices.Contains(methodlessWords[framework], word) {
		return "", true
	}
	switch framework {
	case "spring":
		prefix, ok := strings.CutSuffix(word, "Mapping")
		if method, known := syntaxanalysis.HTTPMethod(prefix); ok && known {
			return method, true
		}
		return "", false
	case "aspnet":
		rest, ok := strings.CutPrefix(word, "Http")
		if !ok {
			rest, ok = strings.CutPrefix(word, "Map")
		}
		if method, known := syntaxanalysis.HTTPMethod(rest); ok && known {
			return method, true
		}
		return "", false
	case "jax_rs":
		if method, known := syntaxanalysis.HTTPMethod(word); known && method == word {
			return method, true
		}
		return "", false
	case "koa":
		if word == "del" {
			return "DELETE", true
		}
	case "flask", "fastapi", "django", "express", "fastify", "rails", "sinatra", "laravel", "actix", "axum", "vapor":
	case syntaxanalysis.FrameworkLanguage:
		if language != syntaxanalysis.LanguageHTML {
			return "", false
		}
	default:
		return "", false
	}
	return syntaxanalysis.HTTPMethod(word)
}

// literalName returns the text between the quotes of a string literal as
// written, and false when the span is not one string literal without
// interpolation.
func literalName(language syntaxanalysis.Language, content []byte, s syntaxanalysis.Span) (syntaxanalysis.Span, bool) {
	text := content[s.Start:s.End]
	if language == syntaxanalysis.LanguageHTML {
		for _, template := range []string{"{{", "{%", "<%", "<?", "${"} {
			if bytes.Contains(text, []byte(template)) {
				return syntaxanalysis.Span{}, false
			}
		}
		return s, true
	}
	start := 0
	ecmaScript := language == syntaxanalysis.LanguageJavaScript || language == syntaxanalysis.LanguageTypeScript || language == syntaxanalysis.LanguageTSX
	if ecmaScript && len(text) >= 2 && text[0] == '{' && text[len(text)-1] == '}' {
		// A JSX attribute written as an expression container.
		inner := bytes.TrimSpace(text[1 : len(text)-1])
		start = bytes.Index(text, inner)
		text = inner
	}
	if language == syntaxanalysis.LanguageRuby && len(text) > 1 && text[0] == ':' {
		if text[1] != '"' && text[1] != '\'' {
			return syntaxanalysis.Span{Start: s.Start + 1, End: s.End}, true
		}
		start, text = 1, text[1:]
	}
	open, close, ok := literalQuotes(language, text)
	if !ok || len(text) < len(open)+len(close) || !bytes.HasPrefix(text, []byte(open)) || !bytes.HasSuffix(text, []byte(close)) {
		return syntaxanalysis.Span{}, false
	}
	body := text[len(open) : len(text)-len(close)]
	raw := strings.ContainsAny(open[:len(open)-1], "rR@#")
	for i := 0; i < len(body); i++ {
		if bytes.HasPrefix(body[i:], []byte(close)) {
			return syntaxanalysis.Span{}, false
		}
		if body[i] == '\\' && !raw {
			i++
		}
	}
	if interpolated(language, open, body) {
		return syntaxanalysis.Span{}, false
	}
	at := s.Start + start + len(open)
	return syntaxanalysis.Span{Start: at, End: at + len(body)}, true
}

// literalQuotes reads the opening delimiter of a string literal, with its
// prefix, and returns the closing delimiter it needs. It refuses a prefix
// that makes the string a format string.
func literalQuotes(language syntaxanalysis.Language, text []byte) (string, string, bool) {
	i := 0
	allowed := ""
	switch language {
	case syntaxanalysis.LanguagePython:
		allowed = "rRbBuU"
	case syntaxanalysis.LanguageCSharp:
		allowed = "@"
	case syntaxanalysis.LanguageRust:
		allowed = "rb"
	}
	for i < len(text) && strings.IndexByte(allowed, text[i]) >= 0 {
		i++
	}
	hashes := 0
	if language == syntaxanalysis.LanguageRust || language == syntaxanalysis.LanguageSwift {
		for i+hashes < len(text) && text[i+hashes] == '#' {
			hashes++
		}
	}
	at := i + hashes
	if at >= len(text) {
		return "", "", false
	}
	quote := text[at]
	switch {
	case quote == '"':
	case quote == '\'' && language != syntaxanalysis.LanguageJava && language != syntaxanalysis.LanguageCSharp && language != syntaxanalysis.LanguageRust && language != syntaxanalysis.LanguageSwift:
	case quote == '`' && (language == syntaxanalysis.LanguageJavaScript || language == syntaxanalysis.LanguageTypeScript || language == syntaxanalysis.LanguageTSX):
	default:
		return "", "", false
	}
	delimiter := string(quote)
	if len(text) >= at+6 && string(text[at:at+3]) == strings.Repeat(delimiter, 3) {
		delimiter = strings.Repeat(delimiter, 3)
	}
	closing := delimiter + strings.Repeat("#", hashes)
	return string(text[:at]) + delimiter, closing, true
}

// interpolated reports whether the body of a string literal builds text at
// run time.
func interpolated(language syntaxanalysis.Language, open string, body []byte) bool {
	quote := open[len(open)-1]
	switch language {
	case syntaxanalysis.LanguageJavaScript, syntaxanalysis.LanguageTypeScript, syntaxanalysis.LanguageTSX:
		return quote == '`' && bytes.Contains(body, []byte("${"))
	case syntaxanalysis.LanguageRuby:
		return quote == '"' && bytes.Contains(body, []byte("#{"))
	case syntaxanalysis.LanguagePHP:
		return quote == '"' && bytes.IndexByte(body, '$') >= 0
	case syntaxanalysis.LanguageSwift:
		return bytes.Contains(body, []byte(`\`+strings.Repeat("#", strings.Count(open, "#"))+"("))
	}
	return false
}

// leadingArguments returns the spans of the unlabeled arguments that open a
// parenthesized argument list, up to the first labeled one.
func leadingArguments(content []byte, list syntaxanalysis.Span) []syntaxanalysis.Span {
	text := content[list.Start:list.End]
	if len(text) < 2 || text[0] != '(' || text[len(text)-1] != ')' {
		return nil
	}
	var args []syntaxanalysis.Span
	depth, start, quoted := 0, 1, false
	for i := 1; i < len(text); i++ {
		c := text[i]
		switch {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '(' || c == '[' || c == '{':
			depth++
		case depth > 0 && (c == ')' || c == ']' || c == '}'):
			depth--
		case depth > 0:
		case c == ',' || c == ')':
			arg := bytes.TrimSpace(text[start:i])
			if len(arg) == 0 || labeled(arg) {
				return args
			}
			at := list.Start + start + bytes.Index(text[start:i], arg)
			args = append(args, syntaxanalysis.Span{Start: at, End: at + len(arg)})
			start = i + 1
		}
	}
	return args
}

// labeled reports whether an argument starts with a label, as in use: f.
func labeled(arg []byte) bool {
	i := 0
	for i < len(arg) && (arg[i] == '_' || 'a' <= arg[i]|0x20 && arg[i]|0x20 <= 'z' || i > 0 && '0' <= arg[i] && arg[i] <= '9') {
		i++
	}
	rest := bytes.TrimLeft(arg[i:], " \t\r\n")
	return i > 0 && len(rest) > 0 && rest[0] == ':'
}
