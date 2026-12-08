package findingtrack

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func branchReview(branch string, at time.Time) BranchReview {
	return BranchReview{Branch: branch, Head: secondHead, MergeBase: firstHead, RoutesDigest: strings.Repeat("a", 64), ConfigDigest: strings.Repeat("b", 64), At: at, Open: []string{"F-aaaaaaaaaaaa"}}
}

func TestBranchFileRoundTrip(t *testing.T) {
	first, second := branchReview("feature/one", firstAt), branchReview("fix", secondAt)
	second.Open = []string{}
	encoded, err := EncodeBranches([]BranchReview{first, second})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeBranches(encoded)
	if err != nil || !reflect.DeepEqual(decoded, []BranchReview{second, first}) {
		t.Fatalf("decoded %+v %v from\n%s", decoded, err, encoded)
	}
	if value, ok := Branch(decoded, "fix"); !ok || value.Head != secondHead {
		t.Fatalf("Branch: %+v %v", value, ok)
	}
	if _, ok := Branch(decoded, "main"); ok {
		t.Fatal("a branch with no review was found")
	}
	if empty, err := EncodeBranches(nil); err != nil || !strings.Contains(string(empty), `"branches": []`) {
		t.Fatalf("an empty file: %s %v", empty, err)
	}
	// A branch review names no review record, and a file that does is not
	// read.
	if strings.Contains(string(encoded), `"record"`) {
		t.Fatalf("a branch review kept a record:\n%s", encoded)
	}
	recorded := strings.Replace(string(encoded), `"branch": "fix",`, `"branch": "fix", "record": "20261130T100000Z-111111111111",`, 1)
	if _, err := DecodeBranches([]byte(recorded)); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("a branch review with a record was read: %v", err)
	}
	long := strings.Repeat("x", maxBranchNameBytes)
	if !ValidBranchName("feature/"+strings.Repeat("y", 300)) || !ValidBranchName(long) || ValidBranchName(long+"x") || ValidBranchName("") || ValidBranchName("a\xffb") {
		t.Fatal("ValidBranchName does not follow the file's bound")
	}
}

// A hand edit that breaks the file is refused whole.
func TestDecodeBranchesRefusesABrokenFile(t *testing.T) {
	good, err := EncodeBranches([]BranchReview{branchReview("fix", firstAt)})
	if err != nil {
		t.Fatal(err)
	}
	text := string(good)
	for name, test := range map[string]struct{ content, want string }{
		"unknown field": {strings.Replace(text, `"branch": "fix",`, `"branch": "fix", "complete": true,`, 1), "unknown field"},
		"syntax":        {strings.Replace(text, `"branch": "fix",`, `"branch": "fix"`, 1), "line "},
		"head":          {strings.Replace(text, secondHead, "HEAD", 1), "not a commit"},
		"digest":        {strings.Replace(text, strings.Repeat("a", 64), "a", 1), "routes_digest"},
		"open key":      {strings.Replace(text, "F-aaaaaaaaaaaa", "F-A", 1), "open lists"},
		"open missing":  {strings.Replace(text, `"open": [`, `"other": [`, 1), "unknown field"},
		"empty branch":  {strings.Replace(text, `"branch": "fix"`, `"branch": ""`, 1), "branch name"},
		"contract":      {strings.Replace(text, BranchContract, "da-yu/other", 1), "schema version"},
		"two documents": {text + text, "more than one"},
		"twice":         {strings.Replace(text, `"branches": [`, `"branches": [`+branchJSON(t, branchReview("fix", secondAt))+",", 1), "listed twice"},
	} {
		if _, err := DecodeBranches([]byte(test.content)); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v, want %q", name, err, test.want)
		}
	}
	if _, err := DecodeBranches([]byte(strings.Repeat(" ", MaxBranchBytes+1))); err == nil {
		t.Error("an oversized file was read")
	}
	var many []string
	for index := range MaxBranches + 1 {
		many = append(many, branchJSON(t, branchReview(fmt.Sprintf("b%d", index), firstAt)))
	}
	if _, err := DecodeBranches([]byte(`{"contract":"` + BranchContract + `","schema_version":1,"branches":[` + strings.Join(many, ",") + "]}\n")); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("a file over the bound was read: %v", err)
	}
}

func branchJSON(t *testing.T, value BranchReview) string {
	t.Helper()
	encoded, err := EncodeBranches([]BranchReview{value})
	if err != nil {
		t.Fatal(err)
	}
	text := string(encoded)
	start, end := strings.Index(text, "{\n      \"branch\""), strings.LastIndex(text, "}\n  ]")
	return text[start : end+1]
}

// Recording a branch replaces its review, keeps the reviews of every other
// branch, as another clone may have them, and the 201st branch drops the
// oldest review.
func TestRecordBranchReplacesAndBounds(t *testing.T) {
	branches := make([]BranchReview, 0, MaxBranches)
	for index := range MaxBranches {
		branches = append(branches, branchReview(fmt.Sprintf("b%03d", index), firstAt.Add(time.Duration(index)*time.Minute)))
	}
	later := branchReview("b199", secondAt.Add(time.Hour))
	replaced := RecordBranch(branches, later)
	if len(replaced) != MaxBranches {
		t.Fatalf("replacing kept %d branches", len(replaced))
	}
	if value, _ := Branch(replaced, "b199"); !value.At.Equal(later.At) {
		t.Fatalf("b199 was not replaced: %+v", value)
	}
	encoded, err := EncodeBranches(RecordBranch(branches, branchReview("new", secondAt.Add(time.Hour))))
	if err != nil {
		t.Fatal(err)
	}
	kept, err := DecodeBranches(encoded)
	if err != nil || len(kept) != MaxBranches {
		t.Fatalf("%d kept, %v", len(kept), err)
	}
	if _, ok := Branch(kept, "b000"); ok {
		t.Fatal("the oldest review was kept past the bound")
	}
	if _, ok := Branch(kept, "new"); !ok {
		t.Fatal("the new review was dropped")
	}
	if added := RecordBranch(branches[:3], branchReview("new", secondAt)); len(added) != 4 {
		t.Fatalf("recording a branch dropped another's review: %+v", added)
	}
}
