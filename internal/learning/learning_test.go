package learning

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/da-yu/internal/pathglob"
)

var createdAt = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func mustNew(t *testing.T, text string, paths []string, at time.Time) Learning {
	t.Helper()
	value, err := New(text, paths, at)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func mustEncode(t *testing.T, learnings []Learning) string {
	t.Helper()
	encoded, err := Encode(learnings)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestStoreRoundTrip(t *testing.T) {
	whole := mustNew(t, "Prefer table-driven tests.", nil, createdAt)
	scoped := mustNew(t, "  Handlers return errors\r\nwith a next step.  ", []string{"cmd/yu/*.go", "docs/**"}, createdAt.Add(time.Hour+time.Millisecond))
	scoped.Enabled = false
	scoped.From = &From{Record: "20261201T100000Z-0123456789ab", Key: "F-0123456789ab"}
	if scoped.Text != "Handlers return errors\nwith a next step." || !scoped.CreatedAt.Equal(createdAt.Add(time.Hour)) || scoped.ID != NewID(scoped.CreatedAt, scoped.Text) {
		t.Fatalf("new learning %+v", scoped)
	}
	encoded := mustEncode(t, []Learning{whole, scoped})
	if !strings.Contains(encoded, `"paths": []`) || !strings.HasSuffix(encoded, "}\n") {
		t.Fatalf("encoded\n%s", encoded)
	}
	decoded, err := Decode([]byte(encoded))
	if err != nil || !reflect.DeepEqual(decoded, []Learning{{whole.ID, whole.Text, []string{}, whole.CreatedAt, nil, true}, scoped}) {
		t.Fatalf("decoded %+v %v from\n%s", decoded, err, encoded)
	}
	if empty, err := Decode([]byte(mustEncode(t, nil))); err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("an empty store: %v %v", empty, err)
	}
}

// Reading is strict: each malformed file is refused whole.
func TestDecodeRefusesMalformedStores(t *testing.T) {
	valid := mustEncode(t, []Learning{mustNew(t, "Prefer table-driven tests.", []string{"internal/**"}, createdAt)})
	id := NewID(createdAt, "Prefer table-driven tests.")
	for _, test := range []struct {
		name, content, want string
	}{
		{"not JSON", "{", "unexpected EOF"},
		{"syntax error names its line", strings.Replace(valid, `"enabled": true`, `"enabled": tru`, 1), "line "},
		{"unknown field", strings.Replace(valid, `"enabled": true`, `"enabled": true, "weight": 2`, 1), "unknown field"},
		{"second document", valid + "{}", "more than one JSON document"},
		{"other contract", strings.Replace(valid, Contract, "da-yu/other", 1), "not a da-yu/learnings file"},
		{"other version", strings.Replace(valid, `"schema_version": 1`, `"schema_version": 2`, 1), "schema version 1"},
		{"bad id", strings.Replace(valid, id, "L-XYZ", 1), "the id is not"},
		{"empty text", strings.Replace(valid, "Prefer table-driven tests.", "", 1), ErrTextEmpty.Error()},
		{"text with white space around it", strings.Replace(valid, "Prefer table-driven tests.", " Prefer table-driven tests.", 1), "white space"},
		{"control character", strings.Replace(valid, "Prefer table-driven tests.", `Prefer\u0007 tests.`, 1), ErrTextNotText.Error()},
		{"long text", strings.Replace(valid, "Prefer table-driven tests.", strings.Repeat("a", MaxTextBytes+1), 1), ErrTextLong.Error()},
		{"bad glob", strings.Replace(valid, "internal/**", "../internal", 1), "path globs"},
		{"missing created_at", strings.Replace(valid, `"created_at": "2026-12-01T10:00:00Z"`, `"created_at": "0001-01-01T00:00:00Z"`, 1), "created_at is missing"},
		{"bad from", strings.Replace(valid, `"enabled": true`, `"from": {"record": "r1", "key": "F-0123456789ab"}, "enabled": true`, 1), "from does not name"},
		{"too large", valid + strings.Repeat(" ", MaxBytes), "larger than"},
	} {
		if _, err := Decode([]byte(test.content)); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%s: %v, want %q", test.name, err, test.want)
		}
	}
	twice := mustNew(t, "Prefer table-driven tests.", []string{"internal/**"}, createdAt)
	if _, err := Decode([]byte(mustEncode(t, []Learning{twice, twice}))); err == nil || !strings.Contains(err.Error(), "used twice") {
		t.Fatalf("a repeated id was read: %v", err)
	}
}

// A text is at most 500 bytes, and a store at most 200 learnings; the 201st
// is refused, and so is an ID another learning has.
func TestBounds(t *testing.T) {
	if _, err := New(strings.Repeat("é", MaxTextBytes/2), nil, createdAt); err != nil {
		t.Fatalf("500 bytes: %v", err)
	}
	if _, err := New(strings.Repeat("a", MaxTextBytes)+"b", nil, createdAt); !errors.Is(err, ErrTextLong) {
		t.Fatalf("501 bytes: %v", err)
	}
	for _, raw := range []string{"", " \n ", "a\x00b", "a​b", "\xff"} {
		if _, err := Text(raw); err == nil {
			t.Fatalf("%q was kept", raw)
		}
	}
	if _, err := New("text", slices.Repeat([]string{"a/*"}, MaxPaths+1), createdAt); !errors.Is(err, ErrPaths) {
		t.Fatalf("17 globs: %v", err)
	}
	var learnings []Learning
	for index := range MaxLearnings {
		var err error
		if learnings, err = Add(learnings, mustNew(t, fmt.Sprintf("learning %d", index), nil, createdAt)); err != nil {
			t.Fatalf("learning %d: %v", index, err)
		}
	}
	if _, err := Add(learnings, mustNew(t, "one more", nil, createdAt)); !errors.Is(err, ErrFull) {
		t.Fatalf("the 201st: %v", err)
	}
	if _, err := Decode([]byte(mustEncode(t, append(slices.Clone(learnings), mustNew(t, "one more", nil, createdAt))))); err == nil || !strings.Contains(err.Error(), "more than 200 learnings") {
		t.Fatalf("a store of 201: %v", err)
	}
	if _, err := Add(learnings[:1], learnings[0]); !errors.Is(err, ErrIDUsed) {
		t.Fatalf("a repeated id: %v", err)
	}
}

func selectedIDs(learnings []Learning) []string {
	ids := []string{}
	for _, value := range learnings {
		ids = append(ids, value.ID)
	}
	return ids
}

// Selection keeps enabled learnings that match a changed file, or have no
// paths, most specific first, then newest.
func TestSelect(t *testing.T) {
	everywhere := mustNew(t, "everywhere", nil, createdAt.Add(3*time.Hour))
	docs := mustNew(t, "docs", []string{"docs/**"}, createdAt)
	exact := mustNew(t, "exact", []string{"cmd/yu/learn.go"}, createdAt)
	goFiles := mustNew(t, "go files", []string{"**/*.go"}, createdAt)
	newerGo := mustNew(t, "newer go files", []string{"**/*.go"}, createdAt.Add(time.Hour))
	disabled := mustNew(t, "disabled", nil, createdAt.Add(4*time.Hour))
	disabled.Enabled = false
	got, notListed := Select([]Learning{everywhere, docs, goFiles, disabled, exact, newerGo}, []string{"cmd/yu/learn.go", "README.md"})
	if want := []string{exact.ID, newerGo.ID, goFiles.ID, everywhere.ID}; !slices.Equal(selectedIDs(got), want) || notListed != 0 {
		t.Fatalf("selected %v, want %v", selectedIDs(got), want)
	}
	if got, notListed := Select([]Learning{docs, exact}, nil); len(got) != 0 || notListed != 0 {
		t.Fatalf("selected %v for no changed file", selectedIDs(got))
	}
	if Specificity("cmd/yu/*.go") != 10 || Specificity("**") != 0 || Specificity("a/[bc]?.go") != 6 {
		t.Fatal("specificity")
	}
}

// Selection stops at 16 learnings, and before the text passes 8 KiB, and
// counts the applying learnings it leaves out.
func TestSelectBounds(t *testing.T) {
	var many []Learning
	for index := range MaxSelected + 4 {
		many = append(many, mustNew(t, fmt.Sprintf("learning %d", index), nil, createdAt.Add(time.Duration(index)*time.Minute)))
	}
	got, notListed := Select(many, []string{"a.go"})
	if len(got) != MaxSelected || notListed != 4 || got[0].ID != many[len(many)-1].ID {
		t.Fatalf("selected %d, %d not listed, first %s", len(got), notListed, got[0].ID)
	}
	// Valid learnings cannot reach 8 KiB in 16, so these are built directly.
	var large []Learning
	for index := range 10 {
		large = append(large, Learning{ID: fmt.Sprintf("L-%08x", index), Text: strings.Repeat("a", 1000), CreatedAt: createdAt.Add(-time.Duration(index) * time.Minute), Enabled: true})
	}
	got, notListed = Select(large, []string{"a.go"})
	if len(got) != 8 || notListed != 2 || got[7].ID != "L-00000007" {
		t.Fatalf("selected %v", selectedIDs(got))
	}
}

// A file's glob matches that file alone, whatever characters its name holds.
func TestFileGlobMatchesTheFileAlone(t *testing.T) {
	for _, filePath := range []string{"calc/calc.go", "web/[id]/page.tsx", "notes/why?.md", "a*b.txt"} {
		glob := FileGlob(filePath)
		if Paths([]string{glob}) != nil || !pathglob.Match(glob, filePath) {
			t.Fatalf("%q gives %q", filePath, glob)
		}
	}
	if glob := FileGlob("web/[id]/page.tsx"); pathglob.Match(glob, "web/i/page.tsx") {
		t.Fatalf("%q matches another file", glob)
	}
}
