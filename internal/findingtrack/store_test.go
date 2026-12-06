package findingtrack

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestStoreRoundTrip(t *testing.T) {
	stored := trackedDivide()
	stored.LastSeen.Record = "20261130T100000Z-111111111111"
	plain := trackedDivide()
	plain.Key, plain.Declaration, plain.Category, plain.State = "F-bbbbbbbbbbbb", nil, "", StateGone
	ignored := ignoredDivide("medium")
	ignored.Key = "F-cccccccccccc"
	encoded, err := Encode([]Tracked{stored, plain, ignored}, secondAt)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(encoded)
	if err != nil || !reflect.DeepEqual(decoded, []Tracked{stored, plain, ignored}) {
		t.Fatalf("decoded %+v %v from\n%s", decoded, err, encoded)
	}
	if empty, err := Encode(nil, secondAt); err != nil || !strings.Contains(string(empty), `"findings": []`) {
		t.Fatalf("an empty store: %s %v", empty, err)
	}
}

// Every review severity round-trips, and a later review of the same defect
// at another level records the new level under the same key.
func TestStoreKeepsEveryReviewSeverity(t *testing.T) {
	for _, severity := range []string{"critical", "high", "medium", "low", "hint"} {
		value := trackedDivide()
		value.Severity = severity
		encoded, err := Encode([]Tracked{value}, secondAt)
		if err != nil {
			t.Fatalf("%s: %v", severity, err)
		}
		decoded, err := Decode(encoded)
		if err != nil || len(decoded) != 1 || decoded[0].Severity != severity {
			t.Fatalf("%s decoded as %+v %v", severity, decoded, err)
		}
	}
	raised := reported("r2", divideTitle, divideClaim, 10, 12)
	raised.Severity = "critical"
	keys, updated, _ := Track([]Tracked{trackedDivide()}, Review{Repository: "calc", Head: secondHead, At: secondAt, Findings: []Finding{raised}})
	if keys["r2"] != "F-aaaaaaaaaaaa" || len(updated) != 1 || updated[0].Severity != "critical" || updated[0].State != StateOpen {
		t.Fatalf("keys=%v updated=%+v", keys, updated)
	}
	if _, err := Decode([]byte(strings.Replace(string(mustEncode(t, trackedDivide())), `"severity": "high"`, `"severity": "severe"`, 1))); err == nil || !strings.Contains(err.Error(), "unknown severity") {
		t.Fatalf("an unknown severity was read: %v", err)
	}
}

func mustEncode(t *testing.T, value Tracked) []byte {
	t.Helper()
	encoded, err := Encode([]Tracked{value}, secondAt)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

// Closed findings go after 90 days, and past the bound the closed ones go
// first, each oldest first.
func TestStoreBoundsAndPruning(t *testing.T) {
	now := firstAt.Add(200 * 24 * time.Hour)
	many := make([]Tracked, 0, MaxFindings+3)
	for index := range MaxFindings + 1 {
		value := trackedDivide()
		value.Key = fmt.Sprintf("F-%012x", index)
		value.LastSeen.At = now.Add(-time.Duration(MaxFindings-index) * time.Minute)
		many = append(many, value)
	}
	recentClosed, oldClosed := trackedDivide(), trackedDivide()
	recentClosed.Key, recentClosed.State, recentClosed.LastSeen.At = "F-c00000000001", StateNotReported, now.Add(-24*time.Hour)
	oldClosed.Key, oldClosed.State, oldClosed.LastSeen.At = "F-c00000000002", StateGone, now.Add(-91*24*time.Hour)
	many = append(many, recentClosed, oldClosed)
	encoded, err := Encode(many, now)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := Decode(encoded)
	if err != nil || len(kept) != MaxFindings {
		t.Fatalf("%d kept, %v", len(kept), err)
	}
	keys := map[string]bool{}
	for _, value := range kept {
		keys[value.Key] = true
	}
	// The old closed finding is past 90 days; the recent closed one goes
	// before any open one; then the oldest open one goes.
	if keys[oldClosed.Key] || keys[recentClosed.Key] || keys[many[0].Key] || !keys[many[1].Key] || !keys[many[MaxFindings].Key] {
		t.Fatalf("kept the wrong findings")
	}
	oldIgnored := ignoredDivide("high")
	oldIgnored.LastSeen.At = now.Add(-180 * 24 * time.Hour)
	if encoded, err := Encode([]Tracked{oldIgnored}, now); err != nil || !strings.Contains(string(encoded), oldIgnored.Key) {
		t.Fatalf("an ignored finding went with age: %s %v", encoded, err)
	}
	if _, err := Decode([]byte(strings.Replace(string(encoded), `"findings": [`, `"findings": [`+strings.TrimSuffix(findingJSON(t, many[0]), "\n")+",", 1))); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("a store over the bound was read: %v", err)
	}
}

func findingJSON(t *testing.T, value Tracked) string {
	t.Helper()
	encoded, err := Encode([]Tracked{value}, value.LastSeen.At)
	if err != nil {
		t.Fatal(err)
	}
	text := string(encoded)
	start, end := strings.Index(text, "{\n      \"key\""), strings.LastIndex(text, "}\n  ]")
	return text[start : end+1]
}

// A hand edit that breaks the file is refused whole, with where it broke.
func TestDecodeRefusesABrokenStore(t *testing.T) {
	good, err := Encode([]Tracked{trackedDivide()}, secondAt)
	if err != nil {
		t.Fatal(err)
	}
	text := string(good)
	for name, test := range map[string]struct{ content, want string }{
		"syntax":        {strings.Replace(text, `"state": "open",`, `"state": "open"`, 1), "line 8:"},
		"unknown field": {strings.Replace(text, `"state": "open",`, `"state": "open", "muted": true,`, 1), "unknown field"},
		"wrong type":    {strings.Replace(text, `"start_line": 10`, `"start_line": "10"`, 1), "line "},
		"key":           {strings.Replace(text, "F-aaaaaaaaaaaa", "F-AAAA", 1), "finding 1: the key"},
		"state":         {strings.Replace(text, `"state": "open"`, `"state": "muted"`, 1), "unknown state"},
		"no ignore":     {strings.Replace(text, `"state": "open"`, `"state": "ignored"`, 1), "ignore"},
		"path":          {strings.Replace(text, `"path": "calc.go"`, `"path": "../calc.go"`, 1), "path"},
		"side":          {strings.Replace(text, `"side": "head"`, `"side": "base"`, 1), "side"},
		"lines":         {strings.Replace(text, `"start_line": 10`, `"start_line": 13`, 1), "lines"},
		"contract":      {strings.Replace(text, Contract, "open-trestle/other", 1), "schema version"},
		"version":       {strings.Replace(text, `"schema_version": 1`, `"schema_version": 2`, 1), "schema version"},
		"two documents": {text + text, "more than one"},
		"duplicate key": {strings.Replace(text, `"findings": [`, `"findings": [`+findingJSON(t, trackedDivide())+",", 1), "used twice"},
	} {
		if _, err := Decode([]byte(test.content)); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v, want %q", name, err, test.want)
		}
	}
	if _, err := Decode([]byte(strings.Repeat(" ", MaxBytes+1))); err == nil {
		t.Error("an oversized file was read")
	}
}
