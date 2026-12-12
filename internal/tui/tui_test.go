package tui

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/georgejieh/da-yu/diagnostics"
	"github.com/georgejieh/da-yu/internal/learning"
	"github.com/georgejieh/da-yu/internal/reviewapp"
)

const (
	baseCommit = "1111111111111111111111111111111111111111"
	headCommit = "2222222222222222222222222222222222222222"
)

type fakeBackend struct {
	home     reviewapp.Home
	requests []reviewapp.ReviewRequest
	run      *reviewapp.Run
	opened   []string
	commands [][]string
	asked    []reviewapp.DiscussionRequest
	discuss  func(context.Context, reviewapp.DiscussionRequest) reviewapp.DiscussionResult
	briefs   [][2]string
	briefErr error
	ignores  []reviewapp.IgnoreRequest
	reopened []string
	learned  []reviewapp.LearningRequest
	learnErr error
}

func (f *fakeBackend) SaveLearning(_ context.Context, request reviewapp.LearningRequest) (learning.Learning, error) {
	f.learned = append(f.learned, request)
	if f.learnErr != nil {
		return learning.Learning{}, f.learnErr
	}
	return learning.Learning{ID: "L-1a2b3c4d", Text: request.Text, Paths: request.Paths, Enabled: true}, nil
}

func (f *fakeBackend) Ignore(_ context.Context, request reviewapp.IgnoreRequest) error {
	f.ignores = append(f.ignores, request)
	return nil
}

func (f *fakeBackend) Reopen(_ context.Context, key string) error {
	f.reopened = append(f.reopened, key)
	return nil
}

func (f *fakeBackend) Brief(_ context.Context, recordID, finding string) (string, error) {
	f.briefs = append(f.briefs, [2]string{recordID, finding})
	return "# brief of " + finding, f.briefErr
}

func (f *fakeBackend) Home(context.Context) reviewapp.Home { return f.home }

func (f *fakeBackend) StartReview(_ context.Context, request reviewapp.ReviewRequest) *reviewapp.Run {
	f.requests = append(f.requests, request)
	f.run = reviewapp.NewRun(func() {})
	return f.run
}

func (f *fakeBackend) Source(_ context.Context, commit, path string) ([]string, error) {
	if commit != headCommit || path != "calc/calc.go" {
		return nil, errors.New("not in that commit")
	}
	return []string{"package calc", "", "func Divide(a, b int) int {", "\treturn a / b", "}"}, nil
}

func (f *fakeBackend) Discuss(ctx context.Context, request reviewapp.DiscussionRequest) reviewapp.DiscussionResult {
	f.asked = append(f.asked, request)
	if f.discuss == nil {
		return reviewapp.DiscussionResult{Code: 1, Problem: "no answer"}
	}
	return f.discuss(ctx, request)
}

func (f *fakeBackend) Doctor(context.Context) []reviewapp.Section {
	return []reviewapp.Section{{Title: "Install", Rows: []reviewapp.Row{{Label: "Scanner", Value: "missing", State: "fail", Next: []string{"yu update"}}}}}
}

func (f *fakeBackend) Editor(path string, line uint32) (*exec.Cmd, error) {
	f.opened = append(f.opened, path)
	return exec.Command("true"), nil
}

func (f *fakeBackend) Command(args ...string) *exec.Cmd {
	f.commands = append(f.commands, args)
	return exec.Command("true")
}

func readyHome() reviewapp.Home {
	return reviewapp.Home{
		Title: "calc", Ready: true, Change: "fix/divide → main · 1 commit", Checks: "allowed",
		Rows: []reviewapp.Row{
			{Label: "Repository", Value: "~/src/calc", State: "ok"},
			{Label: "Models", Value: "finder model-a · checker model-b", State: "ok"},
			{Label: "Runs on", Value: "OpenRouter, zero data retention required on every request", State: "ok"},
			{Label: "Key", Value: "DA_YU_PROVIDER_OPENROUTER (not set)", State: "fail", Next: []string{"yu keys set DA_YU_PROVIDER_OPENROUTER"}},
		},
		History: []reviewapp.Record{{ID: "20261127T091200Z-222222222222", RecordedAt: time.Date(2026, 11, 27, 9, 12, 0, 0, time.UTC), Review: review()}},
	}
}

func review() reviewapp.Review {
	return reviewapp.Review{
		Status: "findings", CI: "blocked", Finished: true, Base: baseCommit, Head: headCommit, CostMicroUSD: 410_000, CostKnown: true,
		Findings: []reviewapp.Finding{
			{Rank: 1, Identity: "f1", Severity: "high", Title: "Division by zero", Claim: "Divide no longer checks b.", Fix: "Return an error when b is zero.", Path: "calc/calc.go", Side: "head", StartLine: 4, EndLine: 4, Blocking: true, Reviewers: []string{"general"}},
			{Rank: 2, Identity: "f2", Severity: "medium", Title: "Old guard removed", Claim: "The removed guard was documented.", Path: "calc/old.go", Side: "base", StartLine: 9, EndLine: 9},
		},
		Regressions: []reviewapp.Regression{{Check: "go test ./...", Test: "calc.TestDivide"}},
		ModelChecks: []reviewapp.ModelCheck{{Finding: "f1", Status: "regression", Path: "calc/yu_check_1_test.go", Content: "package calc\n\nfunc TestYuDivide(t *testing.T) {}\n", Tests: []string{"TestYuDivide"}}},
	}
}

func press(name string) tea.KeyPressMsg {
	switch name {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	}
	return tea.KeyPressMsg{Code: []rune(name)[0], Text: name}
}

func newTestApp(t *testing.T, backend *fakeBackend) *app {
	t.Helper()
	a := newApp(context.Background(), backend)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	a.Update(homeMsg(backend.Home(context.Background())))
	return a
}

// view is the screen as plain text.
func view(a *app) string { return ansi.Strip(a.View().Content) }

// run executes a command and feeds its message back, as the program does.
func run(a *app, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	if msg := cmd(); msg != nil {
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, inner := range batch {
				if inner != nil {
					if _, ticks := inner().(tickMsg); !ticks {
						a.Update(inner())
					}
				}
			}
			return
		}
		a.Update(msg)
	}
}

func TestHomeShowsSetupHistoryAndWhatToFix(t *testing.T) {
	a := newTestApp(t, &fakeBackend{home: readyHome()})
	screen := view(a)
	for _, want := range []string{"◆ Da Yu", "fix/divide → main", "finder model-a", "→ yu keys set DA_YU_PROVIDER_OPENROUTER", "Recent reviews", "1111111 → 2222222", "2 confirmed", "$0.41", "r review"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("home lacks %q:\n%s", want, screen)
		}
	}
	if strings.Contains(screen, "~/src/calc") {
		t.Fatalf("the repository row is shown twice:\n%s", screen)
	}
	for _, line := range strings.Split(screen, "\n") {
		if width := ansi.StringWidth(line); width > 120 {
			t.Fatalf("a line is %d cells wide: %q", width, line)
		}
	}
}

func TestHomeWithoutASetupOffersSetup(t *testing.T) {
	backend := &fakeBackend{home: reviewapp.Home{Title: "calc", Rows: []reviewapp.Row{{Label: "Setup", Value: "none yet", State: "fail", Next: []string{"yu init"}}}, History: []reviewapp.Record{}}}
	a := newTestApp(t, backend)
	a.Update(press("r"))
	if a.current != screenHome || !strings.Contains(view(a), "set up this repository first") || !strings.Contains(view(a), "Set up this repository") {
		t.Fatalf("a review started without a setup:\n%s", view(a))
	}
	run(a, a.key("s"))
	if len(backend.commands) != 1 || backend.commands[0][0] != "init" {
		t.Fatalf("setup ran %v", backend.commands)
	}
}

// A review starts from the screen before it with the checks chosen there,
// shows its stages and reviewers as they come, and opens its findings.
func TestReviewRunsWithProgressAndOpensItsFindings(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := newTestApp(t, backend)
	a.Update(press("r"))
	if a.current != screenStart || !strings.Contains(view(a), "Repository checks") || !strings.Contains(view(a), "✓ on") {
		t.Fatalf("no start screen:\n%s", view(a))
	}
	a.Update(press("m"))
	a.Update(press("enter"))
	if len(backend.requests) != 1 || backend.requests[0] != (reviewapp.ReviewRequest{Checks: "run", ModelChecks: true}) || a.current != screenReview {
		t.Fatalf("requests %+v, screen %d", backend.requests, a.current)
	}
	a.Update(runMsg{events: []reviewapp.Event{
		{Kind: reviewapp.EventStage, Stage: "Repository checks"},
		{Kind: reviewapp.EventStageDone, Stage: "Repository checks", Seconds: 42},
		{Kind: reviewapp.EventReviewers, Total: 2},
		{Kind: reviewapp.EventReviewerStarted, Reviewer: "general"},
		{Kind: reviewapp.EventRequest, Reviewer: "general", Request: "checker"},
		{Kind: reviewapp.EventNotice, Text: "A review sends the selected source to OpenRouter."},
	}})
	screen := view(a)
	for _, want := range []string{"✓ Repository checks", "42s", "general", "checking findings", "0 of 2 done", "A review sends the selected source to OpenRouter."} {
		if !strings.Contains(screen, want) {
			t.Fatalf("progress lacks %q:\n%s", want, screen)
		}
	}
	// Stopping asks first.
	a.Update(press("esc"))
	if !strings.Contains(view(a), "Stop the review?") {
		t.Fatalf("no question before stopping:\n%s", view(a))
	}
	a.Update(press("n"))
	result := review()
	run(a, a.runEvents(runMsg{done: true, result: reviewapp.Result{Code: 4, Review: &result}}))
	if a.current != screenFindings {
		t.Fatalf("screen %d after the review", a.current)
	}
	run(a, a.loadSource())
	screen = view(a)
	for _, want := range []string{"HIGH", "Division by zero", "calc/calc.go:4", "found by general", "Divide no longer checks b.", "    4 ", "return a / b", "Return an error when b is zero.", "Proof", "✓ calc/yu_check_1_test.go", "calc.TestDivide", "1 of 2"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("findings lack %q:\n%s", want, screen)
		}
	}
}

// A review that ends while the home shows leaves the home in place.
func TestAFinishedReviewDoesNotTakeTheScreen(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := newTestApp(t, backend)
	a.Update(press("r"))
	a.Update(press("enter"))
	a.Update(press("h"))
	result := review()
	run(a, a.runEvents(runMsg{done: true, result: reviewapp.Result{Code: 4, Review: &result}}))
	if a.current != screenHome || !strings.Contains(view(a), "the review finished: press f") {
		t.Fatalf("screen %d:\n%s", a.current, view(a))
	}
	a.Update(press("f"))
	if a.current != screenFindings {
		t.Fatalf("f did not open the findings")
	}
}

// A review that does not run says why on the home.
func TestAReviewThatDoesNotRunSaysWhy(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := newTestApp(t, backend)
	a.Update(press("r"))
	a.Update(press("enter"))
	run(a, a.runEvents(runMsg{done: true, result: reviewapp.Result{Code: 3, Problem: "the spending limit is reached.", Hint: "yu usage"}}))
	screen := view(a)
	if a.current != screenHome || !strings.Contains(screen, "The last review did not run") || !strings.Contains(screen, "the spending limit is reached.") || !strings.Contains(screen, "→ yu usage") {
		t.Fatalf("screen %d:\n%s", a.current, screen)
	}
}

func TestFindingsOpenTheEditorOnlyForLinesOfTheChange(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := newTestApp(t, backend)
	a.Update(press("f"))
	if cmd := a.key("o"); cmd == nil || len(backend.opened) != 1 || backend.opened[0] != "calc/calc.go" {
		t.Fatalf("opened %v", backend.opened)
	}
	if cmd := a.key("c"); cmd == nil || a.status != "fix copied" {
		t.Fatalf("copy: %q", a.status)
	}
	a.Update(press("down"))
	a.key("o")
	if len(backend.opened) != 1 || !strings.Contains(a.status, "removed by the change") {
		t.Fatalf("a removed line was opened: %v %q", backend.opened, a.status)
	}
	if !strings.Contains(view(a), "calc/old.go:9 (removed lines)") {
		t.Fatalf("the removed lines are not named:\n%s", view(a))
	}
}

// b copies the selected finding's brief and B the whole review's, both from
// the saved review.
func TestFindingsCopyTheirBrief(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := newTestApp(t, backend)
	a.Update(press("f"))
	cmd := a.key("b")
	if a.status != "preparing the brief" {
		t.Fatalf("status %q", a.status)
	}
	msg := cmd()
	if want := (briefMsg{text: "# brief of f1"}); msg != want {
		t.Fatalf("message %+v, want %+v", msg, want)
	}
	if cmd := a.briefCopied(msg.(briefMsg)); cmd == nil || a.status != "finding brief copied" {
		t.Fatalf("copy: %q", a.status)
	}
	msg = a.key("B")()
	if want := (briefMsg{text: "# brief of ", whole: true}); msg != want {
		t.Fatalf("message %+v, want %+v", msg, want)
	}
	if cmd := a.briefCopied(msg.(briefMsg)); cmd == nil || a.status != "review brief copied" {
		t.Fatalf("copy: %q", a.status)
	}
	if id := readyHome().History[0].ID; backend.briefs[0] != [2]string{id, "f1"} || backend.briefs[1] != [2]string{id, ""} {
		t.Fatalf("asked %v", backend.briefs)
	}
}

// i asks for a one-line reason and ignores the selected finding, which then
// is listed only at the all level, where i reopens it.
func TestIIgnoresTheSelectedFindingAndReopensIt(t *testing.T) {
	home := readyHome()
	home.History[0].Review.Findings[0].Key = "F-3f9a2c71b0d4"
	backend := &fakeBackend{home: home}
	a := newTestApp(t, backend)
	a.Update(press("f"))
	a.Update(press("i"))
	if !a.findings.ignoring || !strings.Contains(view(a), "Why ignore F-3f9a2c71b0d4?") || !strings.Contains(view(a), "enter ignore") {
		t.Fatalf("no reason box:\n%s", view(a))
	}
	if a.Update(press("enter")); !a.findings.ignoring || a.status != "give a reason, or press esc" {
		t.Fatalf("an empty reason: %q", a.status)
	}
	for _, character := range "test fixture" {
		a.Update(press(string(character)))
	}
	a.Update(tea.PasteMsg{Content: "\nnever deployed"})
	_, cmd := a.Update(press("enter"))
	run(a, cmd)
	if len(backend.ignores) != 1 || backend.ignores[0] != (reviewapp.IgnoreRequest{Key: "F-3f9a2c71b0d4", Reason: "test fixture never deployed"}) {
		t.Fatalf("asked %+v", backend.ignores)
	}
	if finding := a.findings.review.Findings[0]; !finding.Ignored || finding.IgnoreReason != "test fixture never deployed" || a.findings.ignoring {
		t.Fatalf("finding %+v", finding)
	}
	if len(a.findings.shown) != 1 || !strings.Contains(view(a), "Ignored by you: 1.") || !strings.Contains(a.status, "F-3f9a2c71b0d4 ignored") {
		t.Fatalf("shown %v, status %q:\n%s", a.findings.shown, a.status, view(a))
	}
	a.findings.level = diagnostics.StrictnessAll
	a.findings.shown, a.findings.cursor = shownFindings(a.findings.review.Findings, a.findings.level), 0
	if !strings.Contains(view(a), "Ignored by you: test fixture never deployed.") {
		t.Fatalf("the all level:\n%s", view(a))
	}
	run(a, a.key("i"))
	if len(backend.reopened) != 1 || backend.reopened[0] != "F-3f9a2c71b0d4" || a.findings.review.Findings[0].Ignored || len(backend.ignores) != 1 {
		t.Fatalf("reopen: %v %+v", backend.reopened, a.findings.review.Findings[0])
	}
	a.selectFinding(1)
	if run(a, a.key("i")); a.findings.ignoring || !strings.Contains(a.status, "cannot be ignored") {
		t.Fatalf("a finding that cannot be ignored: %q", a.status)
	}
	a.findings.cursor = 0
	a.Update(press("i"))
	if a.Update(press("esc")); a.findings.ignoring || len(backend.ignores) != 1 {
		t.Fatal("esc did not leave the reason")
	}
	a.findings.review.Findings[0].Side = "base"
	if run(a, a.key("i")); a.findings.ignoring || len(backend.ignores) != 1 || !strings.Contains(a.status, "on removed lines") {
		t.Fatalf("a finding on removed lines: %q", a.status)
	}
}

// The findings screen lists its actions under /, and a row runs its key.
func TestTheFindingsScreenListsItsCommands(t *testing.T) {
	home := readyHome()
	home.History[0].Review.Findings[0].Key = "F-3f9a2c71b0d4"
	a := newTestApp(t, &fakeBackend{home: home})
	a.Update(press("f"))
	a.Update(press("/"))
	if screen := view(a); !a.palette.open || !strings.Contains(screen, "Ignore the finding in later reviews, or reopen it") || strings.Contains(screen, "Review this branch") {
		t.Fatalf("the commands of the findings screen:\n%s", screen)
	}
	for _, character := range "ignore" {
		a.Update(press(string(character)))
	}
	if a.Update(press("enter")); a.palette.open || a.current != screenFindings || !a.findings.ignoring {
		t.Fatalf("the ignore row did not ask for a reason:\n%s", view(a))
	}
}

// A review since your last review of the branch counts the findings it
// carried that still count; ignored ones do not.
func TestFindingsCountTheCarriedFindings(t *testing.T) {
	home := readyHome()
	carried := reviewapp.CarriedFinding{Key: "F-3f9a2c71b0d6", Severity: "high", Title: "Division by zero", Path: "calc/calc.go", StartLine: 3, EndLine: 4, State: "not_rechecked"}
	ignored := carried
	ignored.Key, ignored.State = "F-3f9a2c71b0d7", "ignored"
	home.History[0].Review.Since = strings.Repeat("3f", 20)
	home.History[0].Review.Carried = []reviewapp.CarriedFinding{carried, ignored}
	a := newTestApp(t, &fakeBackend{home: home})
	a.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
	a.Update(press("f"))
	if screen := view(a); !strings.Contains(screen, "counted as if found now: 1.") {
		t.Fatalf("the carried findings:\n%s", screen)
	}
}

// A carried finding the checker no longer found is not counted; the screen
// says how many there are, with the recheck line.
func TestFindingsSayWhichCarriedFindingsAreNoLongerFound(t *testing.T) {
	home := readyHome()
	carried := reviewapp.CarriedFinding{Key: "F-3f9a2c71b0d6", Severity: "high", Title: "Division by zero", Path: "calc/calc.go", StartLine: 3, EndLine: 4, State: "not_rechecked"}
	gone := carried
	gone.Key, gone.State = "F-3f9a2c71b0d8", "no_longer_found"
	home.History[0].Review.Since = strings.Repeat("3f", 20)
	home.History[0].Review.Carried = []reviewapp.CarriedFinding{carried, gone}
	home.History[0].Review.Recheck = "Rechecked 2 earlier findings: 1 no longer found."
	a := newTestApp(t, &fakeBackend{home: home})
	a.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
	a.Update(press("f"))
	screen := view(a)
	// The panel wraps the count onto the next line.
	for _, want := range []string{"counted as if found now: 1.", "Rechecked 2 earlier findings: 1 no longer found.", "No longer found by the checker, so not counted:", "1. yu findings lists them."} {
		if !strings.Contains(screen, want) {
			t.Fatalf("the screen lacks %q:\n%s", want, screen)
		}
	}
}

// A finding that resembles one you ignored says so, and is reported.
func TestAFindingThatResemblesAnIgnoredOneSaysSo(t *testing.T) {
	home := readyHome()
	home.History[0].Review.Findings[0].Key = "F-3f9a2c71b0d5"
	home.History[0].Review.Findings[0].ResemblesIgnored = "F-3f9a2c71b0d4"
	a := newTestApp(t, &fakeBackend{home: home})
	a.Update(press("f"))
	if screen := view(a); !strings.Contains(screen, "Resembles the ignored finding F-3f9a2c71b0d4") || len(a.findings.shown) == 0 {
		t.Fatalf("the finding:\n%s", screen)
	}
}

func TestABriefThatCannotBeMadeSaysWhy(t *testing.T) {
	backend := &fakeBackend{home: readyHome(), briefErr: errors.New("the setup cannot be used")}
	a := newTestApp(t, backend)
	a.Update(press("f"))
	run(a, a.key("b"))
	if !strings.Contains(a.status, "no brief: the setup cannot be used") {
		t.Fatalf("status %q", a.status)
	}
}

func TestDoctorListsProblemsWithTheirFix(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := newTestApp(t, backend)
	run(a, a.key("d"))
	screen := view(a)
	if a.current != screenDoctor || !strings.Contains(screen, "✗ Scanner") || !strings.Contains(screen, "→ yu update") || !strings.Contains(screen, "1 problem") {
		t.Fatalf("doctor:\n%s", screen)
	}
}

func TestNarrowTerminalsStackThePanels(t *testing.T) {
	a := newTestApp(t, &fakeBackend{home: readyHome()})
	a.Update(tea.WindowSizeMsg{Width: 70, Height: 40})
	for _, line := range strings.Split(view(a), "\n") {
		if width := ansi.StringWidth(line); width > 70 {
			t.Fatalf("a line is %d cells wide on a 70-column terminal: %q", width, line)
		}
	}
}

// A note typed on the screen before a review goes with the request.
func TestTheNoteGoesWithTheReview(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := newTestApp(t, backend)
	a.Update(press("r"))
	a.Update(press("n"))
	for _, key := range []string{"T", "o", "t", "a", "l", "s"} {
		a.Update(press(key))
	}
	a.Update(press("enter"))
	a.Update(tea.PasteMsg{Content: "refunds are negative\x1b[31m"})
	a.Update(press("esc"))
	if !strings.Contains(view(a), "Totals") || !strings.Contains(view(a), "refunds are negative[31m") {
		t.Fatalf("the note is not shown:\n%s", view(a))
	}
	a.Update(press("enter"))
	if len(backend.requests) != 1 || backend.requests[0].Note != "Totals\nrefunds are negative[31m" {
		t.Fatalf("requests %+v", backend.requests)
	}
}

// The v key cycles the findings screen through standard, serious and all, and
// the list shows the findings at or above the level. Standard falls back to
// the first lower-severity findings when no finding is critical, high or
// medium.
func TestVCyclesTheStrictnessLevel(t *testing.T) {
	finding := func(rank int, severity string) reviewapp.Finding {
		return reviewapp.Finding{Rank: rank, Identity: fmt.Sprintf("f%d", rank), Severity: severity, Title: fmt.Sprintf("Finding number %d", rank), Claim: "A claim.", Path: "a.go", Side: "head", StartLine: 1, EndLine: 1}
	}
	mixed := reviewapp.Review{Status: "findings", Findings: []reviewapp.Finding{finding(1, "critical"), finding(2, "high"), finding(3, "medium"), finding(4, "low"), finding(5, "hint")}}
	lowOnly := reviewapp.Review{Status: "findings"}
	for rank := 1; rank <= maxLowerShown+2; rank++ {
		lowOnly.Findings = append(lowOnly.Findings, finding(rank, "low"))
	}
	for _, test := range []struct {
		name   string
		review reviewapp.Review
		// listed is how many findings each level lists, in the order the key
		// moves through them: standard, serious, all, standard.
		listed [4]int
	}{
		{"mixed", mixed, [4]int{3, 3, 5, 3}},
		{"low only", lowOnly, [4]int{maxLowerShown, 0, maxLowerShown + 2, maxLowerShown}},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := newTestApp(t, &fakeBackend{home: readyHome()})
			a.openFindings(savedReview(test.review))
			for step, want := range test.listed {
				if step > 0 {
					a.Update(press("v"))
				}
				if got := len(a.findings.shown); got != want {
					t.Fatalf("step %d (%s): %d findings listed, want %d", step, a.findings.level, got, want)
				}
				screen := view(a)
				if got := strings.Count(screen, "Finding number"); (want > 0) != (got > 0) {
					t.Fatalf("step %d (%s): the screen lists %d findings, want %d:\n%s", step, a.findings.level, got, want, screen)
				}
				if !strings.Contains(screen, "v level") {
					t.Fatalf("the footer does not name the v key:\n%s", screen)
				}
			}
		})
	}
	a := newTestApp(t, &fakeBackend{home: readyHome()})
	a.openFindings(savedReview(lowOnly))
	a.Update(press("v"))
	if screen := view(a); !strings.Contains(screen, "No finding reaches the serious level.") || a.status != "serious: 0 of 12 findings listed" {
		t.Fatalf("an empty serious list says nothing about the level (status %q):\n%s", a.status, screen)
	}
	// The selected finding stays selected when the next level lists it.
	a = newTestApp(t, &fakeBackend{home: readyHome()})
	a.openFindings(savedReview(mixed))
	a.Update(press("down"))
	a.Update(press("v"))
	if selected, ok := a.selected(); !ok || selected.Identity != "f2" {
		t.Fatalf("the selection moved to %+v", selected)
	}
	// A review whose repository config set a level opens at that level.
	configured := mixed
	configured.Strictness = "all"
	a = newTestApp(t, &fakeBackend{home: readyHome()})
	a.openFindings(savedReview(configured))
	if a.findings.level != diagnostics.StrictnessAll || len(a.findings.shown) != 5 {
		t.Fatalf("level %s lists %d findings, want all 5", a.findings.level, len(a.findings.shown))
	}
}

func TestAFindingSaysHowItGotItsLevel(t *testing.T) {
	finding := reviewapp.Finding{Severity: "medium", ProposedSeverity: "high", SeverityReason: "Only tests call it.", SeverityNote: "the host lowered the level from high to medium: the finding is in a test file"}
	if got := severityText(finding); got != "The host lowered the level from high to medium: the finding is in a test file. Reason the checker gave for its level: Only tests call it. The finder proposed high." {
		t.Fatalf("severity text %q", got)
	}
	if got := severityText(reviewapp.Finding{Severity: "high", ProposedSeverity: "high"}); got != "" {
		t.Fatalf("severity text of a finding at its proposed level %q", got)
	}
	home := readyHome()
	home.History[0].Review.Findings[0].SeverityNote = finding.SeverityNote
	a := newTestApp(t, &fakeBackend{home: home})
	a.Update(press("f"))
	if screen := view(a); !strings.Contains(screen, "The host lowered") {
		t.Fatalf("the finding:\n%s", screen)
	}
}
