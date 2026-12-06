package repoconfig

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const example = `version: 1                       # required, integer
review:
  strictness: standard           # serious | standard | all
paths:
  exclude:                       # at most 32 globs
    - "docs/generated/**"
instructions:                    # at most 16
  - paths: ["internal/api/**"]   # 1 to 16 globs
    text: |                      # 1 byte to 1 KiB
      Handlers must read the tenant from the request context before any query.
checks:                          # at most 16
  - name: migration-rollback
    paths: ["db/migrations/**"]
    mode: error
    text: |
      Each new migration defines a down step that reverses its up step.
intent:
  linked_issues: auto
`

func TestParseExample(t *testing.T) {
	got, err := Parse([]byte(example))
	if err != nil {
		t.Fatalf("Parse = %v", err)
	}
	want := Config{
		Version: 1,
		Review:  Review{Strictness: StrictnessStandard},
		Paths:   Paths{Exclude: []string{"docs/generated/**"}},
		Instructions: []Instruction{{
			Paths: []string{"internal/api/**"},
			Text:  "Handlers must read the tenant from the request context before any query.",
			Line:  8,
		}},
		Checks: []Check{{
			Name:  "migration-rollback",
			Paths: []string{"db/migrations/**"},
			Mode:  ModeError,
			Text:  "Each new migration defines a down step that reverses its up step.",
			Line:  12,
		}},
		Intent: Intent{LinkedIssues: LinkedIssuesAuto},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse = %+v\nwant %+v", got, want)
	}
}

func TestParseDefaults(t *testing.T) {
	for _, input := range []string{
		"version: 1\n",
		"version: 1\nreview:\npaths:\n  exclude:\ninstructions:\nchecks: []\nintent:\n",
	} {
		got, err := Parse([]byte(input))
		if err != nil {
			t.Fatalf("Parse(%q) = %v", input, err)
		}
		if !reflect.DeepEqual(got, Default()) {
			t.Fatalf("Parse(%q) = %+v", input, got)
		}
	}
	got, err := Parse([]byte("version: 1\nreview:\n  strictness: serious\nintent:\n  linked_issues: off\n"))
	if err != nil || got.Review.Strictness != StrictnessSerious || got.Intent.LinkedIssues != LinkedIssuesOff {
		t.Fatalf("Parse = %+v, %v", got, err)
	}
}

// list repeats a line n times, numbering it from 0.
func list(n int, format string) string {
	var b strings.Builder
	for index := 0; index < n; index++ {
		fmt.Fprintf(&b, format, index)
	}
	return b.String()
}

func flowGlobs(n int) string {
	globs := make([]string, n)
	for index := range globs {
		globs[index] = fmt.Sprintf(`"g%d/**"`, index)
	}
	return "[" + strings.Join(globs, ", ") + "]"
}

const instruction = "  - paths: [a]\n    text: t\n"

const check = "  - name: c%d\n    paths: [a]\n    mode: error\n    text: t\n"

func TestParseBounds(t *testing.T) {
	for _, test := range []struct {
		name, input string
		line        int
		reason      string
	}{
		{"exclude", "version: 1\npaths:\n  exclude:\n" + list(33, "    - \"g%d/**\"\n"), 36, "more than 32"},
		{"instructions", "version: 1\ninstructions:\n" + strings.Repeat(instruction, 17), 35, "more than 16"},
		{"instruction paths", "version: 1\ninstructions:\n  - paths: " + flowGlobs(17) + "\n    text: t\n", 3, "more than 16"},
		{"instruction without paths", "version: 1\ninstructions:\n  - paths: []\n    text: t\n", 3, "at least 1"},
		{"instruction text", "version: 1\ninstructions:\n  - paths: [a]\n    text: " + strings.Repeat("x", 1025) + "\n", 4, "over 1024 bytes"},
		{"empty instruction text", "version: 1\ninstructions:\n  - paths: [a]\n    text: \"\"\n", 4, "empty"},
		{"blank instruction text", "version: 1\ninstructions:\n  - paths: [a]\n    text: |\n\n", 4, "empty"},
		{"checks", "version: 1\nchecks:\n" + list(17, check), 67, "more than 16"},
		{"check paths", "version: 1\nchecks:\n  - name: c\n    paths: " + flowGlobs(17) + "\n    mode: error\n    text: t\n", 4, "more than 16"},
		{"check text", "version: 1\nchecks:\n  - name: c\n    paths: [a]\n    mode: error\n    text: " + strings.Repeat("x", 2049) + "\n", 6, "over 2048 bytes"},
		{"check name length", "version: 1\nchecks:\n  - name: " + strings.Repeat("a", 65) + "\n", 3, "over 64 bytes"},
	} {
		t.Run(test.name, func(t *testing.T) { refused(t, test.input, test.line, test.reason) })
	}
}

func TestParseAtBounds(t *testing.T) {
	for _, input := range []string{
		"version: 1\npaths:\n  exclude:\n" + list(32, "    - \"g%d/**\"\n"),
		"version: 1\ninstructions:\n" + strings.Repeat(instruction, 16),
		"version: 1\ninstructions:\n  - paths: " + flowGlobs(16) + "\n    text: " + strings.Repeat("x", 1024) + "\n",
		"version: 1\ninstructions:\n  - paths: [a]\n    text: |\n      " + strings.Repeat("x", 1024) + "\n",
		"version: 1\nchecks:\n" + list(16, check),
		"version: 1\nchecks:\n  - name: " + strings.Repeat("a", 64) + "\n    paths: " + flowGlobs(16) + "\n    mode: warning\n    text: " + strings.Repeat("x", 2048) + "\n",
	} {
		if _, err := Parse([]byte(input)); err != nil {
			t.Errorf("Parse = %v", err)
		}
	}
	data := []byte("version: 1\n" + strings.Repeat("#", MaxBytes-12) + "\n")
	if _, err := Parse(data); err != nil {
		t.Errorf("Parse at MaxBytes = %v", err)
	}
	var refusal *Error
	if _, err := Parse(append(data, '\n')); !errors.As(err, &refusal) || refusal.Line != 0 {
		t.Errorf("Parse over MaxBytes = %v", err)
	}
}

func TestParseRefuses(t *testing.T) {
	for _, test := range []struct {
		name, input string
		line        int
		reason      string
	}{
		{"unknown root key", "version: 1\nexlude: x\n", 2, `unknown key "exlude"`},
		{"unknown review key", "version: 1\nreview:\n  strict: all\n", 3, `unknown key "strict"`},
		{"unknown paths key", "version: 1\npaths:\n  exlude: [a]\n", 3, `unknown key "exlude"`},
		{"unknown instruction key", "version: 1\ninstructions:\n  - paths: [a]\n    txt: t\n", 4, `unknown key "txt"`},
		{"unknown check key", "version: 1\nchecks:\n  - name: c\n    severity: high\n", 4, `unknown key "severity"`},
		{"unknown intent key", "version: 1\nintent:\n  issues: off\n", 3, `unknown key "issues"`},
		{"review as a scalar", "version: 1\nreview: standard\n", 2, "review must be a mapping"},
		{"exclude as a scalar", "version: 1\npaths:\n  exclude: docs/**\n", 3, "exclude must be a list"},
		{"instructions as a mapping", "version: 1\ninstructions:\n  paths: [a]\n", 3, "instructions must be a list"},
		{"instruction as a scalar", "version: 1\ninstructions:\n  - text\n", 3, "must be a mapping"},
		{"check as a list", "version: 1\nchecks:\n  - [a]\n", 3, "must be a mapping"},
		{"strictness as a list", "version: 1\nreview:\n  strictness: [all]\n", 3, "single value"},
		{"strictness without a value", "version: 1\nreview:\n  strictness:\n", 3, "needs a value"},
		{"text as a list", "version: 1\ninstructions:\n  - paths: [a]\n    text: [t]\n", 4, "single value"},
		{"glob as a list", "version: 1\npaths:\n  exclude:\n    - [a]\n", 4, "exclude must be a single value"},
		{"root as a list", "- version: 1\n", 1, "must be a mapping"},
		{"strictness value", "version: 1\nreview:\n  strictness: strict\n", 3, "one of: serious, standard, all"},
		{"linked issues value", "version: 1\nintent:\n  linked_issues: on\n", 3, "one of: auto, off"},
		{"mode value", "version: 1\nchecks:\n  - name: c\n    paths: [a]\n    mode: fatal\n    text: t\n", 5, "one of: error, warning"},
		{"missing mode", "version: 1\nchecks:\n  - name: c\n    paths: [a]\n    text: t\n", 3, "needs a mode"},
		{"missing check name", "version: 1\nchecks:\n  - paths: [a]\n    mode: error\n    text: t\n", 3, "needs a name"},
		{"missing check text", "version: 1\nchecks:\n  - name: c\n    paths: [a]\n    mode: error\n", 3, "needs text"},
		{"missing instruction text", "version: 1\ninstructions:\n  - paths: [a]\n", 3, "needs text"},
		{"missing instruction paths", "version: 1\ninstructions:\n  - text: t\n", 3, "needs paths"},
		{"check name pattern", "version: 1\nchecks:\n  - name: Bad_Name\n", 3, "lowercase"},
		{"check name double dash", "version: 1\nchecks:\n  - name: a--b\n", 3, "lowercase"},
		{"duplicate check name", "version: 1\nchecks:\n" + fmt.Sprintf(check, 1) + "  - mode: warning\n    name: c1\n", 8, `duplicate check name "c1"`},
		{"parent glob", "version: 1\npaths:\n  exclude: [\"../x\"]\n", 3, `invalid glob "../x"`},
		{"absolute glob", "version: 1\npaths:\n  exclude:\n    - /etc/**\n", 4, "invalid glob"},
		{"empty segment glob", "version: 1\ninstructions:\n  - paths: [\"a//b\"]\n    text: t\n", 3, "invalid glob"},
		{"backslash glob", "version: 1\ninstructions:\n  - paths: ['a\\b']\n    text: t\n", 3, "invalid glob"},
		{"two recursive segments", "version: 1\npaths:\n  exclude: [\"**/x/**\"]\n", 3, "invalid glob"},
		{"newer version", "version: 2\nfuture: x\n", 1, "this config needs a newer Open Trestle"},
		{"version after other keys", "review:\n  strictness: all\nversion: 3\n", 3, "newer Open Trestle"},
		{"missing version", "review:\n  strictness: all\n", 0, "version is missing"},
		{"empty file", "", 0, "version is missing"},
		{"quoted version", "version: \"1\"\n", 1, "must be an integer"},
		{"decimal version", "version: 1.0\n", 1, "must be an integer"},
		{"version without a value", "version:\n", 1, "must be an integer"},
		{"version zero", "version: 0\n", 1, "must be 1"},
		{"syntax error", "version: 1\nreview: &a\n", 2, "anchors"},
	} {
		t.Run(test.name, func(t *testing.T) { refused(t, test.input, test.line, test.reason) })
	}
}

func refused(t *testing.T, input string, line int, reason string) {
	t.Helper()
	_, err := Parse([]byte(input))
	var refusal *Error
	if !errors.As(err, &refusal) {
		t.Fatalf("Parse = %v, want a refusal", err)
	}
	if refusal.Line != line || !strings.Contains(refusal.Reason, reason) {
		t.Fatalf("Parse = %v, want line %d and %q", err, line, reason)
	}
}

func TestErrorText(t *testing.T) {
	_, err := Parse([]byte("version: 1\npaths:\n  exlude: [a]\n"))
	if err == nil || err.Error() != `line 3: unknown key "exlude"` {
		t.Fatalf("Parse = %v", err)
	}
}

func TestTextRule(t *testing.T) {
	for value, want := range map[string]bool{"a\n\tb": true, "a\x01": false, "a\u0085": false, "\xff": false} {
		if got := isText(value); got != want {
			t.Errorf("isText(%q) = %t", value, got)
		}
	}
}

func TestPathHelpers(t *testing.T) {
	c, err := Parse([]byte(`version: 1
paths:
  exclude: ["docs/generated/**", "**/*.pb.go"]
instructions:
  - paths: ["internal/api/**"]
    text: api
  - paths: ["**/*.go", "web/**"]
    text: code
`))
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"docs/generated/a.md": "docs/generated/**", "x/y.pb.go": "**/*.pb.go", "docs/a.md": "", "docs/generated/package.json": ""} {
		if got, ok := ExcludedBy(c.Paths.Exclude, path); got != want || ok != (want != "") {
			t.Errorf("ExcludedBy(%q) = %q, %t", path, got, ok)
		}
	}
	for path, want := range map[string][]string{
		"internal/api/h.go": {"api", "code"},
		"web/app.ts":        {"code"},
		"README.md":         nil,
	} {
		var got []string
		for _, instruction := range c.InstructionsFor(path) {
			got = append(got, instruction.Text)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("InstructionsFor(%q) = %v", path, got)
		}
	}
}
