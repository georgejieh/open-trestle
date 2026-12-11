package repoprofile

import (
	"cmp"
	"slices"
	"strings"

	"github.com/georgejieh/da-yu/repoindex"
	"github.com/georgejieh/da-yu/syntaxanalysis"
)

const (
	// minNamed is the fewest definitions of a kind whose naming style is
	// reported.
	minNamed    = 5
	maxExamples = 3
	// maxConventions bounds the naming, library and marker entries listed,
	// each.
	maxConventions = 100
)

// Purposes of a library or call marker.
const (
	PurposeLogging = "logging"
	PurposeErrors  = "errors"
	PurposeHTTP    = "http"
	PurposeTesting = "testing"
)

// Conventions are the conventions of a commit, measured from the
// definitions, imports and qualified references of its source and test
// files and from its linter configuration files. Nothing is run.
type Conventions struct {
	Naming []Naming `json:"naming"`
	// NamingNotListed, LibrariesNotListed and MarkersNotListed count the
	// entries a bound left out.
	NamingNotListed    int            `json:"naming_not_listed"`
	Libraries          []Use          `json:"libraries"`
	LibrariesNotListed int            `json:"libraries_not_listed"`
	Markers            []Use          `json:"markers"`
	MarkersNotListed   int            `json:"markers_not_listed"`
	Linters            []LinterConfig `json:"linters"`
}

// Naming is the leading naming style of one kind of definition in one
// language: Count of the Of definitions are written in Style.
type Naming struct {
	Language string     `json:"language"`
	Kind     string     `json:"kind"`
	Style    string     `json:"style"`
	Count    int        `json:"count"`
	Of       int        `json:"of"`
	Examples []Location `json:"examples"`
}

// Use is a library that files import, or a call marker that files call.
// For a library Name is the import source of the table and Count the files
// that import it; for a marker Name is the call as written and Count the
// calls.
type Use struct {
	Language string     `json:"language"`
	Purpose  string     `json:"purpose"`
	Name     string     `json:"name"`
	Count    int        `json:"count"`
	Examples []Location `json:"examples"`
}

// Location is a line of a file.
type Location struct {
	Path string `json:"path"`
	Line int    `json:"line"`
}

// ConventionInput is what conventions are measured from.
type ConventionInput struct {
	Files []repoindex.FileEntry
	// Imports, Definitions and References call visit with every import,
	// definition and qualified reference of the commit, as
	// repoindex.Graph.EachImport, EachDefinition and
	// EachQualifiedReference do.
	Imports     func(visit func(repoindex.ResolvedImport) bool)
	Definitions func(visit func(repoindex.Symbol) bool)
	References  func(visit func(repoindex.QualifiedReference) bool)
	// Contents holds the files LinterConfigPaths names that could be read.
	Contents map[string][]byte
}

type libraryRule struct {
	languages []syntaxanalysis.Language
	purpose   string
	source    string
}

// libraryRules name the well-known libraries for logging, errors and HTTP
// by import source. Testing libraries come from frameworkRules. An import
// counts for the longest source of its language that it matches, as a test
// framework rule matches.
var libraryRules = []libraryRule{
	{goLanguages, PurposeLogging, "log"},
	{goLanguages, PurposeLogging, "log/slog"},
	{goLanguages, PurposeLogging, "go.uber.org/zap"},
	{goLanguages, PurposeLogging, "github.com/sirupsen/logrus"},
	{goLanguages, PurposeLogging, "github.com/rs/zerolog"},
	{goLanguages, PurposeErrors, "errors"},
	{goLanguages, PurposeErrors, "github.com/pkg/errors"},
	{goLanguages, PurposeHTTP, "net/http"},
	{goLanguages, PurposeHTTP, "github.com/go-chi/chi"},
	{goLanguages, PurposeHTTP, "github.com/gin-gonic/gin"},
	{goLanguages, PurposeHTTP, "github.com/labstack/echo"},
	{goLanguages, PurposeHTTP, "github.com/gorilla/mux"},

	{pythonLanguages, PurposeLogging, "logging"},
	{pythonLanguages, PurposeLogging, "structlog"},
	{pythonLanguages, PurposeLogging, "loguru"},
	{pythonLanguages, PurposeHTTP, "requests"},
	{pythonLanguages, PurposeHTTP, "httpx"},
	{pythonLanguages, PurposeHTTP, "aiohttp"},
	{pythonLanguages, PurposeHTTP, "urllib.request"},
	{pythonLanguages, PurposeHTTP, "http.client"},
	{pythonLanguages, PurposeHTTP, "http.server"},
	{pythonLanguages, PurposeHTTP, "flask"},
	{pythonLanguages, PurposeHTTP, "fastapi"},
	{pythonLanguages, PurposeHTTP, "django.http"},

	{scriptLanguages, PurposeLogging, "winston"},
	{scriptLanguages, PurposeLogging, "pino"},
	{scriptLanguages, PurposeLogging, "bunyan"},
	{scriptLanguages, PurposeLogging, "loglevel"},
	{scriptLanguages, PurposeErrors, "http-errors"},
	{scriptLanguages, PurposeHTTP, "http"},
	{scriptLanguages, PurposeHTTP, "node:http"},
	{scriptLanguages, PurposeHTTP, "https"},
	{scriptLanguages, PurposeHTTP, "node:https"},
	{scriptLanguages, PurposeHTTP, "axios"},
	{scriptLanguages, PurposeHTTP, "express"},
	{scriptLanguages, PurposeHTTP, "koa"},
	{scriptLanguages, PurposeHTTP, "fastify"},
	{scriptLanguages, PurposeHTTP, "node-fetch"},

	{javaLanguages, PurposeLogging, "java.util.logging"},
	{javaLanguages, PurposeLogging, "org.slf4j"},
	{javaLanguages, PurposeLogging, "org.apache.logging.log4j"},
	{javaLanguages, PurposeLogging, "ch.qos.logback"},
	{javaLanguages, PurposeHTTP, "java.net.http"},
	{javaLanguages, PurposeHTTP, "org.springframework.web"},
	{javaLanguages, PurposeHTTP, "jakarta.ws.rs"},
	{javaLanguages, PurposeHTTP, "javax.ws.rs"},
	{javaLanguages, PurposeHTTP, "okhttp3"},

	{csharpLanguages, PurposeLogging, "Microsoft.Extensions.Logging"},
	{csharpLanguages, PurposeLogging, "Serilog"},
	{csharpLanguages, PurposeLogging, "NLog"},
	{csharpLanguages, PurposeLogging, "log4net"},
	{csharpLanguages, PurposeHTTP, "System.Net.Http"},
	{csharpLanguages, PurposeHTTP, "Microsoft.AspNetCore"},

	{phpLanguages, PurposeLogging, "Psr\\Log"},
	{phpLanguages, PurposeLogging, "Monolog"},
	{phpLanguages, PurposeHTTP, "Psr\\Http"},
	{phpLanguages, PurposeHTTP, "GuzzleHttp"},
	{phpLanguages, PurposeHTTP, "Symfony\\Component\\HttpFoundation"},
	{phpLanguages, PurposeHTTP, "Illuminate\\Http"},

	{rubyLanguages, PurposeLogging, "logger"},
	{rubyLanguages, PurposeHTTP, "net/http"},
	{rubyLanguages, PurposeHTTP, "faraday"},
	{rubyLanguages, PurposeHTTP, "httparty"},
	{rubyLanguages, PurposeHTTP, "sinatra"},

	{rustLanguages, PurposeLogging, "log"},
	{rustLanguages, PurposeLogging, "tracing"},
	{rustLanguages, PurposeErrors, "anyhow"},
	{rustLanguages, PurposeErrors, "thiserror"},
	{rustLanguages, PurposeErrors, "std::error"},
	{rustLanguages, PurposeHTTP, "reqwest"},
	{rustLanguages, PurposeHTTP, "hyper"},
	{rustLanguages, PurposeHTTP, "axum"},
	{rustLanguages, PurposeHTTP, "actix_web"},

	{swiftLanguages, PurposeLogging, "os.log"},
	{swiftLanguages, PurposeLogging, "OSLog"},
	{swiftLanguages, PurposeLogging, "Logging"},
	{swiftLanguages, PurposeHTTP, "Vapor"},
	{swiftLanguages, PurposeHTTP, "Alamofire"},

	{cLanguages, PurposeLogging, "syslog.h"},
	{cLanguages, PurposeErrors, "errno.h"},
	{cLanguages, PurposeHTTP, "curl"},

	{cppLanguages, PurposeLogging, "spdlog"},
	{cppLanguages, PurposeLogging, "glog"},
	{cppLanguages, PurposeErrors, "stdexcept"},
	{cppLanguages, PurposeErrors, "system_error"},
	{cppLanguages, PurposeHTTP, "curl"},
	{cppLanguages, PurposeHTTP, "boost/beast"},
}

type markerRule struct {
	languages []syntaxanalysis.Language
	purpose   string
	marker    string // the qualifier, a separator and the name
}

// markerRules name well-known calls by the qualifier and name a qualified
// call reference records.
var markerRules = []markerRule{
	{goLanguages, PurposeErrors, "errors.New"},
	{goLanguages, PurposeErrors, "errors.Is"},
	{goLanguages, PurposeErrors, "errors.As"},
	{goLanguages, PurposeErrors, "errors.Join"},
	{goLanguages, PurposeErrors, "errors.Wrap"},
	{goLanguages, PurposeErrors, "errors.Wrapf"},
	{goLanguages, PurposeErrors, "fmt.Errorf"},
	{goLanguages, PurposeLogging, "log.Printf"},
	{goLanguages, PurposeLogging, "log.Println"},
	{goLanguages, PurposeLogging, "log.Fatalf"},
	{goLanguages, PurposeLogging, "slog.Debug"},
	{goLanguages, PurposeLogging, "slog.Info"},
	{goLanguages, PurposeLogging, "slog.Warn"},
	{goLanguages, PurposeLogging, "slog.Error"},
	{goLanguages, PurposeHTTP, "http.HandleFunc"},
	{goLanguages, PurposeHTTP, "http.Handle"},
	{goLanguages, PurposeHTTP, "http.ListenAndServe"},
	{goLanguages, PurposeHTTP, "http.NewRequest"},
	{goLanguages, PurposeHTTP, "http.NewRequestWithContext"},
	{goLanguages, PurposeHTTP, "http.Error"},

	{pythonLanguages, PurposeLogging, "logging.getLogger"},
	{pythonLanguages, PurposeLogging, "logger.debug"},
	{pythonLanguages, PurposeLogging, "logger.info"},
	{pythonLanguages, PurposeLogging, "logger.warning"},
	{pythonLanguages, PurposeLogging, "logger.warn"},
	{pythonLanguages, PurposeLogging, "logger.error"},
	{pythonLanguages, PurposeLogging, "logger.exception"},
	{pythonLanguages, PurposeHTTP, "requests.get"},
	{pythonLanguages, PurposeHTTP, "requests.post"},
	{pythonLanguages, PurposeHTTP, "httpx.get"},
	{pythonLanguages, PurposeHTTP, "httpx.post"},

	{scriptLanguages, PurposeLogging, "console.log"},
	{scriptLanguages, PurposeLogging, "console.info"},
	{scriptLanguages, PurposeLogging, "console.warn"},
	{scriptLanguages, PurposeLogging, "console.error"},
	{scriptLanguages, PurposeLogging, "console.debug"},
	{scriptLanguages, PurposeLogging, "logger.info"},
	{scriptLanguages, PurposeLogging, "logger.warn"},
	{scriptLanguages, PurposeLogging, "logger.error"},
	{scriptLanguages, PurposeHTTP, "axios.get"},
	{scriptLanguages, PurposeHTTP, "axios.post"},
	{scriptLanguages, PurposeHTTP, "app.get"},
	{scriptLanguages, PurposeHTTP, "app.post"},
	{scriptLanguages, PurposeHTTP, "router.get"},
	{scriptLanguages, PurposeHTTP, "router.post"},

	{javaLanguages, PurposeLogging, "LoggerFactory.getLogger"},
	{javaLanguages, PurposeLogging, "LogManager.getLogger"},
	{javaLanguages, PurposeLogging, "logger.debug"},
	{javaLanguages, PurposeLogging, "logger.info"},
	{javaLanguages, PurposeLogging, "logger.warn"},
	{javaLanguages, PurposeLogging, "logger.error"},
	{javaLanguages, PurposeLogging, "log.info"},
	{javaLanguages, PurposeLogging, "log.warn"},
	{javaLanguages, PurposeLogging, "log.error"},
	{javaLanguages, PurposeHTTP, "HttpClient.newHttpClient"},
	{javaLanguages, PurposeHTTP, "HttpRequest.newBuilder"},

	{csharpLanguages, PurposeLogging, "_logger.LogDebug"},
	{csharpLanguages, PurposeLogging, "_logger.LogInformation"},
	{csharpLanguages, PurposeLogging, "_logger.LogWarning"},
	{csharpLanguages, PurposeLogging, "_logger.LogError"},
	{csharpLanguages, PurposeLogging, "Log.Information"},
	{csharpLanguages, PurposeLogging, "Log.Warning"},
	{csharpLanguages, PurposeLogging, "Log.Error"},
	{csharpLanguages, PurposeErrors, "ArgumentNullException.ThrowIfNull"},
	{csharpLanguages, PurposeHTTP, "app.MapGet"},
	{csharpLanguages, PurposeHTTP, "app.MapPost"},

	{phpLanguages, PurposeLogging, "$this->logger->info"},
	{phpLanguages, PurposeLogging, "$this->logger->warning"},
	{phpLanguages, PurposeLogging, "$this->logger->error"},
	{phpLanguages, PurposeLogging, "Log::info"},
	{phpLanguages, PurposeLogging, "Log::warning"},
	{phpLanguages, PurposeLogging, "Log::error"},
	{phpLanguages, PurposeHTTP, "Http::get"},
	{phpLanguages, PurposeHTTP, "Http::post"},
	{phpLanguages, PurposeHTTP, "Route::get"},
	{phpLanguages, PurposeHTTP, "Route::post"},

	{rubyLanguages, PurposeLogging, "logger.info"},
	{rubyLanguages, PurposeLogging, "logger.warn"},
	{rubyLanguages, PurposeLogging, "logger.error"},
	{rubyLanguages, PurposeLogging, "Rails.logger.info"},
	{rubyLanguages, PurposeLogging, "Rails.logger.error"},
	{rubyLanguages, PurposeHTTP, "Net::HTTP.get"},
	{rubyLanguages, PurposeHTTP, "Faraday.get"},
	{rubyLanguages, PurposeHTTP, "HTTParty.get"},

	{rustLanguages, PurposeLogging, "log::info"},
	{rustLanguages, PurposeLogging, "log::warn"},
	{rustLanguages, PurposeLogging, "log::error"},
	{rustLanguages, PurposeLogging, "tracing::info"},
	{rustLanguages, PurposeLogging, "tracing::warn"},
	{rustLanguages, PurposeLogging, "tracing::error"},
	{rustLanguages, PurposeErrors, "anyhow::anyhow"},
	{rustLanguages, PurposeErrors, "anyhow::bail"},
	{rustLanguages, PurposeHTTP, "reqwest::get"},

	{swiftLanguages, PurposeLogging, "logger.debug"},
	{swiftLanguages, PurposeLogging, "logger.info"},
	{swiftLanguages, PurposeLogging, "logger.error"},
	{swiftLanguages, PurposeHTTP, "URLSession.shared.data"},
	{swiftLanguages, PurposeHTTP, "URLSession.shared.dataTask"},

	{cppLanguages, PurposeLogging, "spdlog::debug"},
	{cppLanguages, PurposeLogging, "spdlog::info"},
	{cppLanguages, PurposeLogging, "spdlog::warn"},
	{cppLanguages, PurposeLogging, "spdlog::error"},
}

// splitMarker splits a marker at its last separator: "::", "->" or ".".
func splitMarker(marker string) (qualifier, name string) {
	at, width := -1, 0
	for _, separator := range []string{"::", "->", "."} {
		if i := strings.LastIndex(marker, separator); i > at {
			at, width = i, len(separator)
		}
	}
	if at < 0 {
		return "", marker
	}
	return marker[:at], marker[at+width:]
}

// sourceMatches reports whether an import source, without the angle
// brackets of a system include, equals a table source or continues it
// after a slash, a dot, a backslash or "::".
func sourceMatches(source, rule string) bool {
	source = strings.TrimSuffix(strings.TrimPrefix(source, "<"), ">")
	if rule == "" || !strings.HasPrefix(source, rule) {
		return false
	}
	rest := source[len(rule):]
	return rest == "" || strings.HasPrefix(rest, "/") || strings.HasPrefix(rest, ".") || strings.HasPrefix(rest, "\\") || strings.HasPrefix(rest, "::")
}

// conventionLanguage is the language whose conventions a file counts
// toward; TSX counts as TypeScript.
func conventionLanguage(l syntaxanalysis.Language) syntaxanalysis.Language {
	if l == syntaxanalysis.LanguageTSX {
		return syntaxanalysis.LanguageTypeScript
	}
	return l
}

// tally counts one naming group, library or marker, with the first
// examples.
type tally struct {
	count    int
	last     string
	examples []Location
}

func (t *tally) add(at Location) {
	t.count++
	if len(t.examples) < maxExamples {
		t.examples = append(t.examples, at)
	}
}

// DetectConventions measures the conventions of a commit. Only analysed
// source and test files count.
func DetectConventions(in ConventionInput) Conventions {
	languages := map[string]syntaxanalysis.Language{}
	for _, f := range in.Files {
		if f.Status == repoindex.StatusIndexed && f.Language != "" && (f.Role == repoindex.RoleSource || f.Role == repoindex.RoleTest) {
			languages[f.Path] = conventionLanguage(f.Language)
		}
	}
	var c Conventions
	c.Naming, c.NamingNotListed = bounded(naming(in.Definitions, languages))
	c.Libraries, c.LibrariesNotListed = bounded(libraries(in.Imports, languages))
	c.Markers, c.MarkersNotListed = bounded(markers(in.References, languages))
	c.Linters = readLinters(in.Files, in.Contents)
	return c
}

func bounded[T any](items []T) ([]T, int) {
	if len(items) <= maxConventions {
		return items, 0
	}
	return items[:maxConventions], len(items) - maxConventions
}

type namingKey struct {
	language syntaxanalysis.Language
	kind     syntaxanalysis.DefinitionKind
}

// naming returns the leading style of each kind of definition with at
// least minNamed named definitions, by language and kind. Modules and
// constructors are left out: their names follow the file or the type.
func naming(definitions func(visit func(repoindex.Symbol) bool), languages map[string]syntaxanalysis.Language) []Naming {
	out := []Naming{}
	if definitions == nil {
		return out
	}
	groups := map[namingKey]map[string]*tally{}
	totals := map[namingKey]int{}
	definitions(func(s repoindex.Symbol) bool {
		language, ok := languages[s.Path]
		if !ok || s.Kind == syntaxanalysis.KindModule || s.Kind == syntaxanalysis.KindConstructor {
			return true
		}
		styles, ok := nameStyles(s.Name.Untrusted(), kebabLanguages[language])
		if !ok {
			return true
		}
		key := namingKey{language, s.Kind}
		if groups[key] == nil {
			groups[key] = map[string]*tally{}
		}
		totals[key]++
		at := Location{Path: s.Path, Line: cmp.Or(s.NameRange.Start.Line, s.Range.Start.Line)}
		for _, style := range styles {
			if groups[key][style] == nil {
				groups[key][style] = &tally{}
			}
			groups[key][style].add(at)
		}
		return true
	})
	for key, styles := range groups {
		if totals[key] < minNamed {
			continue
		}
		var lead string
		for _, style := range namingStyles {
			if styles[style] != nil && (lead == "" || styles[style].count > styles[lead].count) {
				lead = style
			}
		}
		out = append(out, Naming{Language: string(key.language), Kind: string(key.kind), Style: lead, Count: styles[lead].count, Of: totals[key], Examples: styles[lead].examples})
	}
	slices.SortFunc(out, func(a, b Naming) int {
		return cmp.Or(strings.Compare(a.Language, b.Language), strings.Compare(a.Kind, b.Kind))
	})
	return out
}

type useKey struct {
	language syntaxanalysis.Language
	purpose  string
	name     string
}

// libraries returns the libraries of the tables that files import, with
// the number of files importing each.
func libraries(imports func(visit func(repoindex.ResolvedImport) bool), languages map[string]syntaxanalysis.Language) []Use {
	rules := slices.Clone(libraryRules)
	for _, r := range frameworkRules {
		if r.source != "" {
			rules = append(rules, libraryRule{r.languages, PurposeTesting, r.source})
		}
	}
	found := map[useKey]*tally{}
	if imports != nil {
		imports(func(i repoindex.ResolvedImport) bool {
			language, ok := languages[i.Path]
			if !ok {
				return true
			}
			var match *libraryRule
			for k, r := range rules {
				if slices.Contains(r.languages, language) && sourceMatches(i.Source.Untrusted(), r.source) && (match == nil || len(r.source) > len(match.source)) {
					match = &rules[k]
				}
			}
			if match == nil {
				return true
			}
			key := useKey{language, match.purpose, match.source}
			t := found[key]
			if t == nil {
				t = &tally{}
				found[key] = t
			}
			if t.last != i.Path {
				t.last = i.Path
				t.add(Location{Path: i.Path, Line: i.Line})
			}
			return true
		})
	}
	return uses(found)
}

// markers returns the calls of the marker table, with the number of each.
func markers(references func(visit func(repoindex.QualifiedReference) bool), languages map[string]syntaxanalysis.Language) []Use {
	type call struct {
		language        syntaxanalysis.Language
		qualifier, name string
	}
	rules := map[call]useKey{}
	for _, r := range markerRules {
		qualifier, name := splitMarker(r.marker)
		for _, language := range r.languages {
			rules[call{conventionLanguage(language), qualifier, name}] = useKey{conventionLanguage(language), r.purpose, r.marker}
		}
	}
	found := map[useKey]*tally{}
	if references != nil {
		references(func(r repoindex.QualifiedReference) bool {
			language, ok := languages[r.Path]
			if !ok || r.Kind != syntaxanalysis.ReferenceCall {
				return true
			}
			key, ok := rules[call{language, r.Qualifier.Untrusted(), r.Name.Untrusted()}]
			if !ok {
				return true
			}
			if found[key] == nil {
				found[key] = &tally{}
			}
			found[key].add(Location{Path: r.Path, Line: r.Line})
			return true
		})
	}
	return uses(found)
}

// uses lists counted entries by language and purpose, the most counted
// first, then by name.
func uses(found map[useKey]*tally) []Use {
	out := []Use{}
	for key, t := range found {
		out = append(out, Use{Language: string(key.language), Purpose: key.purpose, Name: key.name, Count: t.count, Examples: t.examples})
	}
	slices.SortFunc(out, func(a, b Use) int {
		return cmp.Or(strings.Compare(a.Language, b.Language), strings.Compare(a.Purpose, b.Purpose), b.Count-a.Count, strings.Compare(a.Name, b.Name))
	})
	return out
}
