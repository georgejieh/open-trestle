package tui

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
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
	return []reviewapp.Section{{Title: "Install", Rows: []reviewapp.Row{{Label: "Scanner", Value: "missing", State: "fail", Next: []string{"trestle update"}}}}}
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
			{Label: "Key", Value: "OPEN_TRESTLE_PROVIDER_OPENROUTER (not set)", State: "fail", Next: []string{"trestle keys set OPEN_TRESTLE_PROVIDER_OPENROUTER"}},
		},
		History: []reviewapp.Record{{ID: "20261127T091200Z-222222222222", RecordedAt: time.Date(2026, 11, 27, 9, 12, 0, 0, time.UTC), Review: review()}},
	}
}

func review() reviewapp.Review {
	return reviewapp.Review{
		Status: "findings", CI: "blocked", Finished: true, Base: baseCommit, Head: headCommit, CostMicroUSD: 410_000, CostKnown: true,
		Findings: []reviewapp.Finding{
			{Rank: 1, Identity: "f1", Severity: "high", Title: "Division by zero", Claim: "Divide no longer checks b.", Fix: "Return an error when b is zero.", Path: "calc/calc.go", Side: "head", StartLine: 4, EndLine: 4, Blocking: true, Reviewers: []string{"general"}},
			{Rank: 2, Identity: "f2", Severity: "low", Title: "Old guard removed", Claim: "The removed guard was documented.", Path: "calc/old.go", Side: "base", StartLine: 9, EndLine: 9},
		},
		Regressions: []reviewapp.Regression{{Check: "go test ./...", Test: "calc.TestDivide"}},
		ModelChecks: []reviewapp.ModelCheck{{Finding: "f1", Status: "regression", Path: "calc/trestle_check_1_test.go", Content: "package calc\n\nfunc TestTrestleDivide(t *testing.T) {}\n", Tests: []string{"TestTrestleDivide"}}},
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
	for _, want := range []string{"◆ Open Trestle", "fix/divide → main", "finder model-a", "→ trestle keys set OPEN_TRESTLE_PROVIDER_OPENROUTER", "Recent reviews", "1111111 → 2222222", "2 confirmed", "$0.41", "r review"} {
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
	backend := &fakeBackend{home: reviewapp.Home{Title: "calc", Rows: []reviewapp.Row{{Label: "Setup", Value: "none yet", State: "fail", Next: []string{"trestle init"}}}, History: []reviewapp.Record{}}}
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
	for _, want := range []string{"HIGH", "Division by zero", "calc/calc.go:4", "found by general", "Divide no longer checks b.", "    4 ", "return a / b", "Return an error when b is zero.", "Proof", "✓ calc/trestle_check_1_test.go", "calc.TestDivide", "1 of 2"} {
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
	run(a, a.runEvents(runMsg{done: true, result: reviewapp.Result{Code: 3, Problem: "the spending limit is reached.", Hint: "trestle usage"}}))
	screen := view(a)
	if a.current != screenHome || !strings.Contains(screen, "The last review did not run") || !strings.Contains(screen, "the spending limit is reached.") || !strings.Contains(screen, "→ trestle usage") {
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

func TestDoctorListsProblemsWithTheirFix(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := newTestApp(t, backend)
	run(a, a.key("d"))
	screen := view(a)
	if a.current != screenDoctor || !strings.Contains(screen, "✗ Scanner") || !strings.Contains(screen, "→ trestle update") || !strings.Contains(screen, "1 problem") {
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
