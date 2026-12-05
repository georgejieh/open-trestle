package syntaxanalysis

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func entryGaps(a FileAnalysis, reason GapReason, limit Limit) int {
	n := 0
	for _, g := range a.Gaps {
		if g.Reason == reason && g.Limit == limit {
			n++
		}
	}
	return n
}

func TestAssembleKeepsEntryPointNamesBoundedAndSingleLine(t *testing.T) {
	long := strings.Repeat("a", 40)
	content := "@app.get(\"/ok\")\n@app.get(\"/a\nb\")\n@app.get(\"" + long + "\")\n@app.get(\"/\x01\")\n@app.get(\"/\xff\")\n"
	source := mustSource(t, content)
	route := func(name string) RawEntryPoint {
		s := spanOf(t, content, name, 0)
		return RawEntryPoint{Kind: EntryHTTPRoute, Framework: "fastapi", Method: "GET", Names: []Span{s}, Node: Span{Start: s.Start - 9, End: s.End + 2}}
	}
	limits := DefaultLimits()
	limits.MaxNameBytes = 32
	a := Assemble(source, "test", RawFile{EntryPoints: []RawEntryPoint{route("/ok"), route("/a\nb"), route(long), route("/\x01"), route("/\xff")}}, limits)
	if len(a.EntryPoints) != 1 || a.EntryPoints[0].Name.Untrusted() != "/ok" || a.EntryPoints[0].Method.Untrusted() != "GET" {
		t.Fatalf("entry points = %+v", a.EntryPoints)
	}
	if entryGaps(a, GapInvalidText, "") != 3 || entryGaps(a, GapLimitExceeded, LimitNameLength) != 1 {
		t.Fatalf("gaps = %+v", a.Gaps)
	}
}

func TestAssembleCapsEntryPoints(t *testing.T) {
	content := strings.Repeat("x", MaxEntryPoints+10)
	raw := RawFile{}
	for i := range MaxEntryPoints + 10 {
		raw.EntryPoints = append(raw.EntryPoints, RawEntryPoint{Kind: EntryCLICommand, Framework: "argparse", Names: []Span{{Start: i, End: i + 1}}, Node: Span{Start: i, End: i + 1}})
	}
	a := Assemble(mustSource(t, content), "test", raw, DefaultLimits())
	if len(a.EntryPoints) != MaxEntryPoints {
		t.Fatalf("%d entry points kept", len(a.EntryPoints))
	}
	if entryGaps(a, GapLimitExceeded, LimitEntryPoints) != 1 || a.Gaps[0].Range.StartByte != MaxEntryPoints {
		t.Fatalf("gaps = %+v", a.Gaps)
	}
}

func TestAssembleMergesEntryPointsOfOneNode(t *testing.T) {
	content := "@cli.command(\"serve\")\ndef serve(): pass\n@cli.command(name)\ndef other(): pass\n"
	source := mustSource(t, content)
	first, second := spanOf(t, content, "@cli.command(\"serve\")", 0), spanOf(t, content, "@cli.command(name)", 0)
	command := func(node Span, names []Span, dynamic bool) RawEntryPoint {
		return RawEntryPoint{Kind: EntryCLICommand, Framework: "click", Names: names, Node: node, Dynamic: dynamic}
	}
	raw := RawFile{
		Definitions: []RawDefinition{
			{Kind: KindFunction, Name: spanOf(t, content, "serve", 1), Node: Span{Start: first.Start, End: spanOf(t, content, "pass", 0).End}},
			{Kind: KindFunction, Name: spanOf(t, content, "other", 0), Node: Span{Start: second.Start, End: spanOf(t, content, "pass", 1).End}},
		},
		EntryPoints: []RawEntryPoint{
			command(first, nil, false),
			command(first, []Span{spanOf(t, content, "serve", 0)}, false),
			command(first, []Span{spanOf(t, content, "serve", 0)}, false),
			command(second, nil, true),
			command(second, nil, false),
		},
	}
	a := Assemble(source, "test", raw, DefaultLimits())
	if len(a.EntryPoints) != 2 {
		t.Fatalf("entry points = %+v", a.EntryPoints)
	}
	named, dynamic := a.EntryPoints[0], a.EntryPoints[1]
	if named.Name.Untrusted() != "serve" || named.Dynamic || a.QualifiedName(named.Enclosing).Untrusted() != "serve" {
		t.Errorf("named command = %+v", named)
	}
	if !dynamic.Name.Empty() || !dynamic.Dynamic || a.QualifiedName(dynamic.Enclosing).Untrusted() != "other" {
		t.Errorf("dynamic command = %+v", dynamic)
	}
	encoded, err := json.Marshal(a)
	if err != nil || !strings.Contains(string(encoded), `"entry_points":[{"kind":"cli_command","framework":"click","name":"serve"`) {
		t.Fatalf("JSON = %s, %v", encoded, err)
	}
	var decoded FileAnalysis
	if err := json.Unmarshal(encoded, &decoded); err != nil || !reflect.DeepEqual(decoded, a) {
		t.Fatalf("JSON round trip = %+v, %v", decoded.EntryPoints, err)
	}
}

func TestAssembleRefusesEntryPointsTheLanguageDoesNotDeclare(t *testing.T) {
	content := "app.get('/x', h)\n"
	node := Span{Start: 0, End: 16}
	for name, e := range map[string]RawEntryPoint{
		"kind":      {Kind: "route", Framework: "flask", Node: node},
		"framework": {Kind: EntryHTTPRoute, Framework: "express", Node: node},
		"method":    {Kind: EntryHTTPRoute, Framework: "flask", Method: "get", Node: node},
		"name":      {Kind: EntryHTTPRoute, Framework: "flask", Names: []Span{{Start: 8, End: 20}}, Node: node},
		"dynamic":   {Kind: EntryHTTPRoute, Framework: "flask", Names: []Span{{Start: 9, End: 11}}, Node: node, Dynamic: true},
		"empty":     {Kind: EntryHTTPRoute, Framework: "flask"},
	} {
		a := Assemble(mustSource(t, content), "test", RawFile{EntryPoints: []RawEntryPoint{e}}, DefaultLimits())
		if entryGaps(a, GapAnalysisFailed, "") != 1 || len(a.EntryPoints) != 0 {
			t.Errorf("%s: %+v", name, a)
		}
	}
}

func TestHTTPMethodNeedsAnASCIIMethodName(t *testing.T) {
	for word, want := range map[string]string{"get": "GET", "Delete": "DELETE", "OPTIONS": "OPTIONS", "fetch": "", "poſt": "", "": ""} {
		got, ok := HTTPMethod(word)
		if ok != (want != "") || got != want {
			t.Errorf("HTTPMethod(%q) = %q, %v", word, got, ok)
		}
	}
}
