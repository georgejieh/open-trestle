package tui

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/georgejieh/da-yu/internal/reviewapp"
)

var turnTime = time.Date(2026, 11, 27, 9, 20, 0, 0, time.UTC)

// typeText types text a character at a time.
func typeText(a *app, text string) {
	for _, character := range text {
		a.Update(tea.KeyPressMsg{Code: character, Text: string(character)})
	}
}

// startTurn presses pressed and returns the commands that ask the checker.
func startTurn(t *testing.T, a *app, pressed tea.KeyPressMsg) tea.Cmd {
	t.Helper()
	a.ticking = false
	_, cmd := a.Update(pressed)
	if cmd == nil || a.turn == nil {
		t.Fatalf("nothing was sent: %q", a.status)
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("no command asks the checker")
	}
	return batch[0]
}

func answered(message string, recheck bool, verdict string) reviewapp.DiscussionTurn {
	return reviewapp.DiscussionTurn{At: turnTime, Message: message, Recheck: recheck, Answer: "Consume still passes zero.\nThe division panics.", Verdict: verdict, CostMicroUSD: 12_345, CostKnown: true}
}

func openedChat(t *testing.T, backend *fakeBackend) *app {
	t.Helper()
	a := newTestApp(t, backend)
	a.Update(press("f"))
	a.Update(press("a"))
	if a.current != screenChat {
		t.Fatalf("a did not open the discussion: %q", a.status)
	}
	return a
}

func wantAll(t *testing.T, screen string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(screen, want) {
			t.Fatalf("the screen lacks %q:\n%s", want, screen)
		}
	}
}

var ctrlR = tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}
var ctrlC = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
var ctrlJ = tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl}
var ctrlL = tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl}
var ctrlU = tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}

// A message goes to the checker with the review's record and the finding;
// the screen says where it goes first, waits without blocking, and shows the
// answer, the verdict and the cost.
func TestDiscussionSendsAMessageAndShowsTheAnswer(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := openedChat(t, backend)
	wantAll(t, view(a), "Finding 1", "Division by zero", "calc/calc.go:4", "Sending gives the checker's provider your message", "Runs on: OpenRouter", "after the secret scan", "ctrl+j new line")
	typeText(a, "Why q?")
	a.Update(ctrlJ)
	typeText(a, "Callers check.")
	ask := startTurn(t, a, press("enter"))
	wantAll(t, view(a), "You", "Why q?", "Callers check.", "answering", "ctrl+c stop the answer")
	if a.View().Cursor != nil {
		t.Fatal("the message box still takes typing while the checker answers")
	}
	turn := answered("Why q?\nCallers check.", false, "stands")
	backend.discuss = func(context.Context, reviewapp.DiscussionRequest) reviewapp.DiscussionResult {
		return reviewapp.DiscussionResult{Turn: &turn, Discussion: &reviewapp.Discussion{Finding: "f1", Turns: []reviewapp.DiscussionTurn{turn}}, Notices: []string{"80% of this month's limit is spent."}}
	}
	a.Update(ask())
	want := reviewapp.DiscussionRequest{RecordID: "20261127T091200Z-222222222222", Finding: "f1", Message: "Why q?\nCallers check."}
	if len(backend.asked) != 1 || !reflect.DeepEqual(backend.asked[0], want) {
		t.Fatalf("asked %+v", backend.asked)
	}
	wantAll(t, view(a), "Consume still passes zero.", "The division panics.", "The finding stands", "Cost $0.02", "80% of this month's limit is spent.")
	if a.View().Cursor == nil {
		t.Fatal("the message box does not take typing again")
	}
	// Enter with nothing written sends nothing.
	a.Update(press("enter"))
	if a.turn != nil || !strings.Contains(view(a), "write a message first") {
		t.Fatal("an empty message was sent")
	}
	a.Update(press("esc"))
	if a.current != screenFindings || !strings.Contains(view(a), "Discussed: 1 message") {
		t.Fatalf("the findings do not mention the discussion:\n%s", view(a))
	}
}

// Ctrl-R asks for a re-check; a withdrawn finding is marked, and an unknown
// cost is said to be one.
func TestDiscussionRecheckWithdrawsAFinding(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := openedChat(t, backend)
	a.Update(ctrlR)
	if a.turn != nil || !strings.Contains(view(a), "write what the checker should know") {
		t.Fatal("a re-check without context was sent")
	}
	a.Update(tea.PasteMsg{Content: "Callers never\r\npass zero."})
	ask := startTurn(t, a, ctrlR)
	wantAll(t, view(a), "You · re-check", "checking again")
	turn := answered("Callers never\npass zero.", true, "withdrawn")
	turn.CostKnown, turn.CostMicroUSD = false, 50_000
	backend.discuss = func(context.Context, reviewapp.DiscussionRequest) reviewapp.DiscussionResult {
		return reviewapp.DiscussionResult{Turn: &turn, Discussion: &reviewapp.Discussion{Finding: "f1", Withdrawn: true, Turns: []reviewapp.DiscussionTurn{turn}}}
	}
	a.Update(ask())
	if !backend.asked[0].Recheck || backend.asked[0].Message != "Callers never\npass zero." {
		t.Fatalf("asked %+v", backend.asked)
	}
	wantAll(t, view(a), "Withdrawn: the checker no longer confirms it", "Cost unknown", "up to $0.05 is counted", "withdrawn by discussion")
	a.Update(press("esc"))
	wantAll(t, view(a), "calc.go:4 · withdrawn", "withdrawn by the latest answer")
}

// A refusal shows the problem and the hint and gives the message back.
func TestDiscussionShowsARefusalAndKeepsTheMessage(t *testing.T) {
	backend := &fakeBackend{home: readyHome(), discuss: func(context.Context, reviewapp.DiscussionRequest) reviewapp.DiscussionResult {
		return reviewapp.DiscussionResult{Code: 3, Problem: "an API key of this setup is at its spending limit. Nothing was sent.", Hint: "yu usage"}
	}}
	a := openedChat(t, backend)
	typeText(a, "why?")
	a.Update(startTurn(t, a, press("enter"))())
	wantAll(t, view(a), "✗ an API key of this setup is at its spending limit. Nothing was sent.", "→ yu usage")
	if a.chat.message.text != "why?" || len(a.chat.turns) != 0 {
		t.Fatalf("message %q, turns %+v", a.chat.message.text, a.chat.turns)
	}
}

// An answer that could not be kept shows with the problem, whether the
// result also carries a code or not, and a later kept turn does not drop it.
func TestDiscussionShowsAnAnswerThatWasNotKept(t *testing.T) {
	for name, result := range map[string]reviewapp.DiscussionResult{
		"with a problem": {Code: 1, Problem: "the checker answered, but the turn could not be kept."},
		"with a notice":  {Notices: []string{"The turn could not be kept in this repository's review history (full)."}},
	} {
		t.Run(name, func(t *testing.T) {
			turn := answered("why?", false, "stands")
			result.Turn = &turn
			backend := &fakeBackend{home: readyHome(), discuss: func(context.Context, reviewapp.DiscussionRequest) reviewapp.DiscussionResult { return result }}
			a := openedChat(t, backend)
			typeText(a, "why?")
			a.Update(startTurn(t, a, press("enter"))())
			wantAll(t, view(a), "Consume still passes zero.", "The finding stands", "Cost $0.02", "Not kept in the review history", "✗ ", "could not be kept")
			if a.chat.message.text != "" {
				t.Fatalf("the answered message came back: %q", a.chat.message.text)
			}
			later := answered("again?", false, "withdrawn")
			later.At = turnTime.Add(time.Minute)
			result = reviewapp.DiscussionResult{Turn: &later, Discussion: &reviewapp.Discussion{Finding: "f1", Withdrawn: true, Turns: []reviewapp.DiscussionTurn{later}}}
			typeText(a, "again?")
			a.Update(startTurn(t, a, press("enter"))())
			if len(a.chat.turns) != 2 || a.chat.turns[0].kept || !a.chat.turns[1].kept || a.chat.problem != "" {
				t.Fatalf("turns %+v", a.chat.turns)
			}
		})
	}
}

// Ctrl-C stops the answer; Esc leaves it running and the answer is announced.
func TestDiscussionCanBeStoppedOrLeft(t *testing.T) {
	backend := &fakeBackend{home: readyHome(), discuss: func(ctx context.Context, _ reviewapp.DiscussionRequest) reviewapp.DiscussionResult {
		if ctx.Err() == nil {
			return reviewapp.DiscussionResult{Code: 1, Problem: "the turn was not stopped."}
		}
		return reviewapp.DiscussionResult{Code: 1, Problem: "the turn was stopped; a request already sent is still counted."}
	}}
	a := openedChat(t, backend)
	typeText(a, "why?")
	ask := startTurn(t, a, press("enter"))
	a.Update(ctrlC)
	wantAll(t, view(a), "stopping")
	a.Update(ask())
	wantAll(t, view(a), "the turn was stopped")

	ask = startTurn(t, a, press("enter"))
	a.Update(press("esc"))
	if a.current != screenFindings || a.turn == nil {
		t.Fatal("esc stopped the turn")
	}
	// Another finding's message waits for this one.
	a.Update(press("down"))
	a.Update(press("a"))
	typeText(a, "and this?")
	a.Update(press("enter"))
	wantAll(t, view(a), "the checker is answering about another finding")
	a.Update(press("esc"))
	a.Update(ask())
	wantAll(t, view(a), "the checker did not answer about Division by zero")
}

// Quitting while the checker answers asks first, then waits for the turn.
func TestQuittingStopsTheTurnFirst(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := openedChat(t, backend)
	typeText(a, "why?")
	ask := startTurn(t, a, press("enter"))
	a.Update(press("esc"))
	a.Update(press("esc"))
	if _, cmd := a.Update(press("q")); cmd != nil || !strings.Contains(view(a), "press again to stop it and quit") {
		t.Fatalf("quit at once:\n%s", view(a))
	}
	if _, cmd := a.Update(press("q")); cmd != nil || !a.turn.stopping {
		t.Fatal("the turn was not stopped")
	}
	_, cmd := a.Update(ask())
	if cmd == nil {
		t.Fatal("the app did not quit when the turn ended")
	}
	if _, quits := cmd().(tea.QuitMsg); !quits {
		t.Fatal("the app did not quit when the turn ended")
	}
}

// The turns kept with a past review show, and a review that just finished is
// discussed under the record it was saved as.
func TestDiscussionOfPastAndJustFinishedReviews(t *testing.T) {
	home := readyHome()
	home.History[0].Discussions = []reviewapp.Discussion{{Finding: "f1", Turns: []reviewapp.DiscussionTurn{answered("Is it?", false, "unclear")}}}
	backend := &fakeBackend{home: home}
	a := openedChat(t, backend)
	wantAll(t, view(a), "Is it?", "Unclear: the checker could not tell")

	a.current = screenHome
	a.Update(press("r"))
	a.Update(press("enter"))
	result := review()
	a.runEvents(runMsg{done: true, result: reviewapp.Result{Code: 4, RecordID: "20261128T000000Z-222222222222", Review: &result}})
	a.Update(press("a"))
	typeText(a, "why?")
	startTurn(t, a, press("enter"))()
	if len(backend.asked) != 1 || backend.asked[0].RecordID != "20261128T000000Z-222222222222" || strings.Contains(view(a), "Is it?") {
		t.Fatalf("asked %+v", backend.asked)
	}
}

// A review that names its branch shows it in the titles, and an older one its
// commits only.
func TestTitlesNameTheBranch(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := newTestApp(t, backend)
	named := review()
	named.Branch = "fix/rounding"
	a.openFindings(reviewapp.Record{ID: "20261127T091200Z-222222222222", Review: named})
	if got := view(a); !strings.Contains(got, "Findings · fix/rounding") {
		t.Fatalf("findings:\n%s", got)
	}
	a.Update(press("a"))
	if got := view(a); !strings.Contains(got, "review of fix/rounding") {
		t.Fatalf("discussion:\n%s", got)
	}
	a.openFindings(reviewapp.Record{ID: "20261126T091200Z-222222222222", Review: review()})
	if got := view(a); strings.Contains(got, "Findings ·") {
		t.Fatalf("an older review:\n%s", got)
	}
}

func TestAnUnsavedReviewCannotBeDiscussed(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := newTestApp(t, backend)
	a.openFindings(reviewapp.Record{Review: review()})
	a.Update(press("a"))
	if a.current != screenFindings || !strings.Contains(view(a), "this review was not saved") {
		t.Fatalf("screen %d:\n%s", a.current, view(a))
	}
}

// A review that ends while another review's findings or a discussion shows
// does not replace them.
func TestAFinishedReviewDoesNotReplaceOpenFindings(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := newTestApp(t, backend)
	a.Update(press("r"))
	a.Update(press("enter"))
	a.Update(press("h"))
	a.Update(press("f"))
	a.Update(press("a"))
	result := review()
	result.Findings = result.Findings[:1]
	a.runEvents(runMsg{done: true, result: reviewapp.Result{Code: 4, RecordID: "20261128T000000Z-222222222222", Review: &result}})
	if a.current != screenChat || len(a.findings.review.Findings) != 2 {
		t.Fatalf("screen %d, %d findings", a.current, len(a.findings.review.Findings))
	}
	a.Update(press("esc"))
	a.Update(press("esc"))
	a.Update(press("f"))
	if a.findings.recordID != "20261128T000000Z-222222222222" {
		t.Fatalf("f opened %q", a.findings.recordID)
	}
}

// The text box moves and deletes by whole characters as they show, keeps its
// limit in bytes, and drops control and invisible characters.
func TestTextBoxEditsWholeCharacters(t *testing.T) {
	box := textBox{limit: 64}
	box.insert("a\x1b[31mb\u202ec\u0007\u0085")
	if box.text != "a[31mbc" {
		t.Fatalf("text %q", box.text)
	}
	box.set("日本e\u0301👩‍💻x")
	key := func(code rune) { box.key(tea.KeyPressMsg{Code: code}, 20) }
	key(tea.KeyLeft)
	key(tea.KeyBackspace)
	key(tea.KeyBackspace)
	if box.text != "日本x" || box.cursor != len("日本") {
		t.Fatalf("text %q, cursor %d", box.text, box.cursor)
	}
	if _, row, column := box.view(20); row != 0 || column != 4 {
		t.Fatalf("cursor at %d,%d", row, column)
	}
	if box.insert(strings.Repeat("y", 100)) || len(box.text) != 64 {
		t.Fatalf("%d bytes", len(box.text))
	}
	box.set("one two three\nfour")
	lines, row, column := box.view(9)
	if strings.Join(lines, "|") != "one two |three|four" || row != 2 || column != 4 {
		t.Fatalf("lines %q, cursor %d,%d", lines, row, column)
	}
	key(tea.KeyUp)
	key(tea.KeyUp)
	if _, row, column := box.view(9); row != 0 || column != 4 {
		t.Fatalf("cursor at %d,%d", row, column)
	}
	box.key(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl}, 9)
	if box.text != "two three\nfour" {
		t.Fatalf("text %q", box.text)
	}
	for _, text := range []string{strings.Repeat("日本語", 20), "a" + strings.Repeat(" ", 30), "\t\t\t\t\t"} {
		box = textBox{limit: 1000}
		box.insert(text)
		lines, _, column := box.view(11)
		for _, line := range lines {
			if ansi.StringWidth(line) > 11 || column > 10 {
				t.Fatalf("line %q is too wide, cursor column %d", line, column)
			}
		}
	}
}

// Ctrl-L saves your last message as a learning: its text is edited first,
// then where it applies is chosen, this file first. The footer says what it
// was saved as, or why not; the checker's answer is never saved.
func TestDiscussionSavesYourMessageAsALearning(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := openedChat(t, backend)
	a.Update(ctrlL)
	if a.chat.learn != nil || !strings.Contains(a.status, "send a message first") {
		t.Fatalf("a learning without a message: %q", a.status)
	}
	typeText(a, "Why q?")
	ask := startTurn(t, a, press("enter"))
	turn := answered("Why q?", false, "stands")
	backend.discuss = func(context.Context, reviewapp.DiscussionRequest) reviewapp.DiscussionResult {
		return reviewapp.DiscussionResult{Turn: &turn, Discussion: &reviewapp.Discussion{Finding: "f1", Turns: []reviewapp.DiscussionTurn{turn}}}
	}
	a.Update(ask())
	wantAll(t, view(a), "ctrl+l learning")
	save := func() {
		t.Helper()
		_, cmd := a.Update(press("enter"))
		if cmd == nil {
			t.Fatalf("enter did not save: %q", a.status)
		}
		run(a, cmd)
	}

	a.Update(ctrlL)
	wantAll(t, view(a), "Save as a learning: edit the text", "Why q?", "6 of 500 bytes", "enter where it applies", "esc cancel")
	a.Update(press("enter"))
	wantAll(t, view(a), "Save as a learning: where it applies", "This file: calc/calc.go", "A path pattern:", "The whole repository", "enter save")
	save()
	record := "20261127T091200Z-222222222222"
	want := reviewapp.LearningRequest{RecordID: record, Finding: "f1", Text: "Why q?", Paths: []string{"calc/calc.go"}}
	if len(backend.learned) != 1 || !reflect.DeepEqual(backend.learned[0], want) || a.chat.learn != nil {
		t.Fatalf("learned %+v", backend.learned)
	}
	wantAll(t, view(a), "Saved as L-1a2b3c4d for calc/calc.go")

	a.Update(ctrlL)
	a.Update(ctrlU)
	typeText(a, "Divide returns an error for zero.")
	a.Update(press("enter"))
	a.Update(press("down"))
	if _, cmd := a.Update(press("enter")); cmd != nil || a.status != "type a path pattern, such as internal/**" {
		t.Fatalf("an empty pattern: %q", a.status)
	}
	typeText(a, "calc/**")
	save()
	want = reviewapp.LearningRequest{RecordID: record, Finding: "f1", Text: "Divide returns an error for zero.", Paths: []string{"calc/**"}}
	if len(backend.learned) != 2 || !reflect.DeepEqual(backend.learned[1], want) || a.status != "Saved as L-1a2b3c4d for calc/**" {
		t.Fatalf("learned %+v, status %q", backend.learned, a.status)
	}

	a.Update(ctrlL)
	a.Update(press("enter"))
	a.Update(press("down"))
	a.Update(press("down"))
	save()
	if len(backend.learned) != 3 || backend.learned[2].Paths != nil || backend.learned[2].Text != "Why q?" || a.status != "Saved as L-1a2b3c4d for the whole repository" {
		t.Fatalf("learned %+v, status %q", backend.learned, a.status)
	}

	a.Update(ctrlL)
	a.Update(press("esc"))
	if a.chat.learn != nil || a.current != screenChat || len(backend.learned) != 3 {
		t.Fatalf("esc: screen %d, learned %+v", a.current, backend.learned)
	}

	backend.learnErr = errors.New("the secret scanner is not installed")
	a.Update(ctrlL)
	a.Update(press("enter"))
	save()
	if a.chat.learn == nil || !a.chat.learn.scoping {
		t.Fatal("a learning that was not saved closed its form")
	}
	wantAll(t, view(a), "not saved: the secret scanner is not installed")
}
