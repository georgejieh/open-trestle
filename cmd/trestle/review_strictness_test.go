package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/diagnostics"
)

// --strictness takes serious, standard or all; --all is --strictness all, and
// another level beside it is a usage error.
func TestReviewStrictnessFlags(t *testing.T) {
	for _, test := range []struct {
		args []string
		want diagnostics.Strictness
		fail string
	}{
		{nil, diagnostics.StrictnessStandard, ""},
		{[]string{"--strictness", "standard"}, diagnostics.StrictnessStandard, ""},
		{[]string{"--strictness", "serious"}, diagnostics.StrictnessSerious, ""},
		{[]string{"--strictness=all"}, diagnostics.StrictnessAll, ""},
		{[]string{"--all"}, diagnostics.StrictnessAll, ""},
		{[]string{"--all", "--strictness", "all"}, diagnostics.StrictnessAll, ""},
		{[]string{"--all", "--strictness", "serious"}, 0, "trestle review: --all is the same as --strictness all, so it cannot be combined with --strictness serious.\n"},
		{[]string{"--strictness", "standard", "--all"}, 0, "trestle review: --all is the same as --strictness all, so it cannot be combined with --strictness standard.\n"},
		{[]string{"--strictness", "strict"}, 0, "trestle review: --strictness must be serious, standard or all.\n"},
		{[]string{"--strictness", ""}, 0, "trestle review: --strictness must be serious, standard or all.\n"},
		{[]string{"--strictness", "all", "--strictness", "all"}, 0, "trestle review: --strictness was given twice.\n"},
	} {
		var stdout, stderr bytes.Buffer
		options, code, done := parseLatestReviewFlags(test.args, &stdout, &stderr)
		if test.fail == "" {
			if code != 0 || done || stderr.Len() != 0 || options.strictness != test.want {
				t.Fatalf("%v: exit %d, done %v, level %v, %q", test.args, code, done, options.strictness, stderr.String())
			}
			continue
		}
		if code != 2 || !done || stderr.String() != test.fail {
			t.Fatalf("%v: exit %d, %q; want exit 2 with %q", test.args, code, stderr.String(), test.fail)
		}
	}
}

// The level travels to the review command as --strictness, and standard adds
// nothing.
func TestLatestReviewCommandCarriesTheStrictness(t *testing.T) {
	template := []string{"--checkout", "/repository", "--format", "text"}
	for level, want := range map[diagnostics.Strictness]string{
		diagnostics.StrictnessStandard: "",
		diagnostics.StrictnessSerious:  "--strictness serious",
		diagnostics.StrictnessAll:      "--strictness all",
	} {
		command := strings.Join(latestReviewCommand(template, "a", "b", latestReviewOptions{strictness: level}), " ")
		if got := strings.Count(command, "--strictness"); want == "" && got != 0 || want != "" && (got != 1 || !strings.Contains(command, want)) {
			t.Fatalf("%v: %s", level, command)
		}
		if strings.Contains(command, "--all") {
			t.Fatalf("%v: the command carries --all: %s", level, command)
		}
	}
}

// Text and Markdown list by strictness level; the exit status and the JSON
// receipt do not change with it.
func TestModelReviewStrictnessChangesOnlyTheListing(t *testing.T) {
	f := newLocalModelFixture(t, localModelFixtureOptions{chatCompletions: true, verificationMode: "low"})
	const hidden = "hidden: 1 lower-severity finding not shown; add --all to list every finding (the JSON output lists all)\n"
	for _, test := range []struct {
		extra    []string
		listed   bool
		hiddenIs bool
	}{
		{nil, true, false},
		{[]string{"--strictness", "standard"}, true, false},
		{[]string{"--strictness", "serious"}, false, true},
		{[]string{"--strictness", "all"}, true, false},
		{[]string{"--all"}, true, false},
	} {
		text := runModelReviewOutput(t, f, append([]string{"--format", "text"}, test.extra...), 3)
		if listed := strings.Contains(text, "finding: information Zero-valued caller now panics\n"); listed != test.listed || strings.Contains(text, hidden) != test.hiddenIs {
			t.Fatalf("%v text:\n%s", test.extra, text)
		}
		markdown := runModelReviewOutput(t, f, append([]string{"--format", "markdown"}, test.extra...), 3)
		if listed := strings.Contains(markdown, "**Low: Zero-valued caller now panics**"); listed != test.listed || strings.Contains(markdown, "None listed.") == test.listed {
			t.Fatalf("%v Markdown:\n%s", test.extra, markdown)
		}
	}
	// Each run gives its finding a new identity, so identities are left out
	// of the comparison.
	receipt := func(extra ...string) judgementReceipt {
		var decoded judgementReceipt
		if err := json.Unmarshal([]byte(runModelReviewOutput(t, f, extra, 3)), &decoded); err != nil {
			t.Fatal(err)
		}
		for index := range decoded.Rank {
			decoded.Rank[index].FindingIdentity = ""
		}
		for index := range decoded.Diagnostics.Findings {
			decoded.Diagnostics.Findings[index].Identity = ""
		}
		return decoded
	}
	standard := receipt()
	if len(standard.Rank) != 1 {
		t.Fatalf("the JSON receipt lost the finding: %+v", standard)
	}
	for _, level := range []string{"serious", "all"} {
		if got := receipt("--strictness", level); !reflect.DeepEqual(got, standard) {
			t.Fatalf("--strictness %s changed the JSON receipt: %+v vs %+v", level, got, standard)
		}
	}
}

// A level that is not named, or a level beside --all that is not all, is a
// usage error for the direct review too.
func TestModelReviewStrictnessUsageErrors(t *testing.T) {
	f := newLocalModelFixture(t, localModelFixtureOptions{chatCompletions: true, verificationMode: "low"})
	for _, extra := range [][]string{
		{"--strictness", "strict"},
		{"--all", "--strictness", "serious"},
		{"--strictness", "serious", "--strictness", "all"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(append(append([]string(nil), f.args...), extra...), &stdout, &stderr); code != 2 || stdout.Len() != 0 {
			t.Fatalf("%v: exit %d, stdout %q", extra, code, stdout.String())
		}
	}
	var stdout, stderr bytes.Buffer
	if code := run(append(append([]string(nil), f.args...), "--all", "--strictness", "all"), &stdout, &stderr); code != 3 {
		t.Fatalf("--all with --strictness all: exit %d, stderr %q", code, stderr.String())
	}
}
