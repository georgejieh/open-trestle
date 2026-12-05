package syntaxanalysis

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// EntryKind classifies an entry point.
type EntryKind string

const (
	// EntryHTTPRoute is a route that a web framework serves, or the target
	// of an HTML form.
	EntryHTTPRoute EntryKind = "http_route"
	// EntryCLICommand is a command of a command-line parser.
	EntryCLICommand EntryKind = "cli_command"
	// EntryUI is a client-side route, the application entry of a UI
	// framework or an HTML page.
	EntryUI EntryKind = "ui_entry"
	// EntryProgramMain is where a program starts, such as a main function.
	EntryProgramMain EntryKind = "program_main"
)

// EntryKinds returns the entry point kinds in table order.
func EntryKinds() []EntryKind {
	return []EntryKind{EntryHTTPRoute, EntryCLICommand, EntryUI, EntryProgramMain}
}

// Valid reports whether the kind is one of the declared constants.
func (k EntryKind) Valid() bool { return slices.Contains(EntryKinds(), k) }

// FrameworkLanguage is the framework of an entry point that the language
// itself defines, such as a main function or an HTML form.
const FrameworkLanguage = "language"

// MaxEntryPoints bounds the entry points recorded for one file.
const MaxEntryPoints = 1024

// EntryPoint is where control enters the program from outside: a route, a
// command, a UI entry or a program main. Framework is a token that
// EntryPointTable lists for the file's language and the kind. Method is the
// HTTP method when the code writes one. Name is the route pattern or command
// name as written in a string literal, on one line and at most MaxNameBytes
// long. It is empty when the code builds the name at run time, which
// Dynamic marks, and for an entry point that has no name of its own, such
// as a main function, whose Enclosing definition then names it. Enclosing is
// the index of the innermost definition containing the entry point, or -1.
type EntryPoint struct {
	Kind      EntryKind `json:"kind"`
	Framework string    `json:"framework"`
	Method    Text      `json:"method,omitzero"`
	Name      Text      `json:"name,omitzero"`
	Dynamic   bool      `json:"dynamic,omitempty"`
	Range     Range     `json:"range"`
	Enclosing int       `json:"enclosing"`
}

var httpMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}

// HTTPMethod returns the method a word names, in upper case, when the word
// is GET, POST, PUT, PATCH, DELETE, HEAD or OPTIONS in any ASCII case, and
// "", false for any other word.
func HTTPMethod(word string) (string, bool) {
	if len(word) > len("OPTIONS") || strings.ContainsFunc(word, func(r rune) bool { return r > unicode.MaxASCII }) {
		return "", false
	}
	upper := strings.ToUpper(word)
	if !slices.Contains(httpMethods, upper) {
		return "", false
	}
	return upper, true
}

func validMethod(method string) bool { return method == "" || slices.Contains(httpMethods, method) }

// entryPoints keeps one record per entry point: it drops repeats and an
// entry point that another one of the same node, kind and framework
// describes more completely. At most MaxEntryPoints are considered, in
// source order; the rest are dropped with an entry_points gap from the
// first one left out.
func (b *builder) entryPoints(raw []RawEntryPoint, definitions []Definition) []EntryPoint {
	sorted := slices.Clone(raw)
	slices.SortStableFunc(sorted, func(x, y RawEntryPoint) int {
		return cmp.Or(x.Node.Start-y.Node.Start, x.Node.End-y.Node.End, cmp.Compare(x.Kind, y.Kind), cmp.Compare(x.Framework, y.Framework), firstStart(x.Names)-firstStart(y.Names))
	})
	var entries []EntryPoint
	seen := map[string]bool{}
	considered := 0
	for i, e := range sorted {
		key := fmt.Sprintf("%s %s %s %v %v %t", e.Kind, e.Framework, e.Method, e.Names, e.Node, e.Dynamic)
		if seen[key] || entrySubsumed(sorted, i) {
			continue
		}
		seen[key] = true
		if considered == MaxEntryPoints {
			b.gaps = append(b.gaps, RawGap{Reason: GapLimitExceeded, Limit: LimitEntryPoints, Span: Span{Start: e.Node.Start, End: len(b.content)}})
			break
		}
		considered++
		name, ok := b.entryName(e.Names, e.Node)
		if !ok {
			continue
		}
		entries = append(entries, EntryPoint{
			Kind: e.Kind, Framework: e.Framework, Method: newText(e.Method), Name: newText(name), Dynamic: e.Dynamic,
			Range: b.lines.Range(e.Node), Enclosing: enclosing(definitions, e.Node.Start),
		})
	}
	return entries
}

func firstStart(spans []Span) int {
	if len(spans) == 0 {
		return -1
	}
	return spans[0].Start
}

// entrySubsumed reports whether another entry point of the same node says
// everything sorted[i] says and more, as when a pattern for a decorator
// without arguments and a pattern for its name both match one decorator.
func entrySubsumed(sorted []RawEntryPoint, i int) bool {
	e := sorted[i]
	describes := func(other RawEntryPoint) bool {
		if other.Kind != e.Kind || other.Framework != e.Framework || e.Dynamic && !other.Dynamic {
			return false
		}
		if e.Method != "" && e.Method != other.Method || len(e.Names) > len(other.Names) || !slices.Equal(e.Names, other.Names[:len(e.Names)]) {
			return false
		}
		return other.Method != e.Method || len(other.Names) > len(e.Names) || other.Dynamic != e.Dynamic
	}
	for j := i - 1; j >= 0 && sorted[j].Node == e.Node; j-- {
		if describes(sorted[j]) {
			return true
		}
	}
	for j := i + 1; j < len(sorted) && sorted[j].Node == e.Node; j++ {
		if describes(sorted[j]) {
			return true
		}
	}
	return false
}

// entryName joins the parts of a name with "/". A name longer than
// MaxNameBytes, or one that is not valid UTF-8 or holds a line break or
// another control character, is left out with its gap.
func (b *builder) entryName(parts []Span, node Span) (string, bool) {
	texts := make([]string, 0, len(parts))
	size := 0
	for _, s := range parts {
		value, ok := b.text(s)
		if !ok {
			return "", false
		}
		if strings.ContainsFunc(value, unicode.IsControl) {
			b.gaps = append(b.gaps, RawGap{Reason: GapInvalidText, Span: s})
			return "", false
		}
		size += len(value) + 1
		texts = append(texts, value)
	}
	if size-1 > b.limits.MaxNameBytes {
		b.gaps = append(b.gaps, RawGap{Reason: GapLimitExceeded, Limit: LimitNameLength, Span: node})
		return "", false
	}
	return strings.Join(texts, "/"), true
}
