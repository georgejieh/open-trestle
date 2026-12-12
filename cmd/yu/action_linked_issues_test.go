package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/georgejieh/da-yu/internal/review"
)

// The action reads the pull request's title, description and closing issues
// through action/yu-pull-request.jq, hands them to yu as a file and as
// checked --issue arguments, and sends the token only in a header file.
func TestActionReadsPullRequestIntentThroughFiles(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "action.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{
		`GITHUB_TOKEN: ${{ github.token }}`,
		`printf 'Authorization: bearer %s\n' "$GITHUB_TOKEN" > "$YU_TMP/github-header"`,
		`rm -f "$YU_TMP/github-header"`,
		`'include "yu-pull-request"; yu_pull_request_note' "$GITHUB_EVENT_PATH" > "$YU_TMP/pull-request-note.txt"`,
		`intent_args+=(--note-file "$YU_TMP/pull-request-note.txt")`,
		`for reference in "${references[@]}"; do intent_args+=(--issue "$reference"); done`,
		`if [ "$LINKED_ISSUES" != true ]; then unset GITHUB_TOKEN; fi`,
		"--proto =https --max-time 10",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("action.yml lacks %q", want)
		}
	}
	for _, unwanted := range []string{"pull_request.title", "pull_request.body", "Bearer $GITHUB_TOKEN", `-H "Authorization`} {
		if strings.Contains(text, unwanted) {
			t.Errorf("action.yml has %q", unwanted)
		}
	}
	module, err := os.ReadFile(filepath.Join("..", "..", "action", "yu-pull-request.jq"))
	if err != nil {
		t.Fatal(err)
	}
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Skip("jq is not installed; the action text checks above still ran")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "yu-pull-request.jq"), module, 0o600); err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	var query struct {
		Query     string `json:"query"`
		Variables struct {
			Owner, Name string
			Number      int
		} `json:"variables"`
	}
	if err := json.Unmarshal(runExampleJQ(t, jq, dir, "-n", "--arg", "owner", "o$(x)", "--arg", "name", "r", "--arg", "number", "42", `include "yu-pull-request"; yu_pull_request_query`), &query); err != nil ||
		!strings.Contains(query.Query, "closingIssuesReferences(first: 3)") || query.Variables.Owner != "o$(x)" || query.Variables.Name != "r" || query.Variables.Number != 42 {
		t.Fatalf("query %+v err=%v", query, err)
	}

	// Only well-formed references come out, at most 3.
	response := write("closing.json", `{"data":{"repository":{"pullRequest":{"closingIssuesReferences":{"nodes":[
		{"number":7,"repository":{"nameWithOwner":"octo/app"}},
		{"number":8,"repository":{"nameWithOwner":"octo/app; rm -rf /"}},
		{"number":0,"repository":{"nameWithOwner":"octo/app"}},
		{"number":"9","repository":{"nameWithOwner":"octo/app"}},
		{"number":10,"repository":{"nameWithOwner":"--no-issues"}},
		{"number":11,"repository":{"nameWithOwner":"other/lib"}},
		{"number":12,"repository":{"nameWithOwner":"octo/app"}},
		{"number":13,"repository":{"nameWithOwner":"octo/app"}}]}}}}}`)
	if got := string(runExampleJQ(t, jq, dir, "-r", `include "yu-pull-request"; yu_issue_references`, response)); got != "octo/app#7\nother/lib#11\nocto/app#12\n" {
		t.Fatalf("references %q", got)
	}
	for _, reference := range []string{"octo/app#7", "other/lib#11"} {
		if _, ok := parseIssueArgument(reference); !ok {
			t.Fatalf("yu refuses %q", reference)
		}
	}
	if got := string(runExampleJQ(t, jq, dir, "-r", `include "yu-pull-request"; yu_issue_references`, write("errors.json", `{"errors":[{"message":"no"}]}`))); got != "" {
		t.Fatalf("references of an error %q", got)
	}

	// The note keeps newlines and tabs, drops every other control character,
	// and is cut to 4 KiB on a UTF-8 boundary, so yu always takes it.
	event := map[string]any{"pull_request": map[string]any{"title": "Fix \x1b[31mexpiry\x07", "body": "Line one\r\n\tLine two\u0085" + strings.Repeat("é", 3000)}}
	encoded, _ := json.Marshal(event)
	note := string(runExampleJQ(t, jq, dir, "-j", `include "yu-pull-request"; yu_pull_request_note`, write("event.json", string(encoded))))
	if !strings.HasPrefix(note, "Pull request title and description, written by its author:\n\nFix [31mexpiry\n\nLine one\n\tLine two") || len(note) > 4096 || !utf8.ValidString(note) {
		t.Fatalf("note %d bytes: %q", len(note), note[:min(len(note), 120)])
	}
	if checked, err := review.ReviewerNoteText(note); err != nil || checked == "" {
		t.Fatalf("yu refuses the note: %v", err)
	}
	if got := string(runExampleJQ(t, jq, dir, "-j", `include "yu-pull-request"; yu_pull_request_note`, write("empty.json", `{"pull_request":{"title":"  ","body":null}}`))); got != "" {
		t.Fatalf("an empty pull request gives a note: %q", got)
	}
}
