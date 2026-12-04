package tui

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

// frameProblem says how a frame does not fit a terminal of width by height
// cells, or is empty when it fits.
func frameProblem(frame string, width, height int) string {
	lines := strings.Split(frame, "\n")
	if len(lines) > height {
		return fmt.Sprintf("%d lines on %d rows", len(lines), height)
	}
	for number, line := range lines {
		if cells := ansi.StringWidth(line); cells > width {
			return fmt.Sprintf("line %d is %d cells wide on %d columns: %q", number+1, cells, width, ansi.Strip(line))
		}
	}
	return ""
}

func TestFrameProblemFindsAnOverflow(t *testing.T) {
	for name, frame := range map[string]string{
		"a line too wide":       "ok\n" + strings.Repeat("x", 81),
		"wide characters":       strings.Repeat("日", 41),
		"a styled line":         "\x1b[1m" + strings.Repeat("x", 81) + "\x1b[m",
		"too many lines":        strings.Repeat("x\n", 24),
		"an overflowing screen": newTestApp(t, &fakeBackend{home: readyHome()}).View().Content,
	} {
		if frameProblem(frame, 80, 24) == "" {
			t.Errorf("%s passed", name)
		}
	}
	// A view that writes a line of its own width past the terminal's.
	a := testScreens()["home"](t)
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	overflowing := a.screen(a.header("Home", ""), strings.Repeat("x", a.width), a.footer(nil, ""))
	if frameProblem(overflowing, 80, 24) == "" {
		t.Error("a body line wider than the terminal passed")
	}
	for name, frame := range map[string]string{"full width": strings.Repeat("日", 40), "full height": strings.Repeat("x\n", 23) + "x"} {
		if problem := frameProblem(frame, 80, 24); problem != "" {
			t.Errorf("%s: %s", name, problem)
		}
	}
}

func goldenApp(t *testing.T, home reviewapp.Home) (*app, *fakeBackend) {
	t.Helper()
	backend := &fakeBackend{home: home}
	a := newApp(context.Background(), backend)
	a.now = func() time.Time { return time.Date(2026, 11, 28, 10, 0, 42, 0, time.UTC) }
	a.Update(homeMsg(home))
	return a, backend
}

func manyReviews() reviewapp.Home {
	home := readyHome()
	home.Rows = append(home.Rows,
		reviewapp.Row{Label: "Spending", Value: "$12.40 of your $25.00 monthly limit this month (49%)", State: "ok"},
		reviewapp.Row{Label: "Update", Value: "0.2.0 is available (this is 0.1.0).", State: "attention", Next: []string{"trestle update"}},
	)
	home.Spending = []reviewapp.KeySpending{limitedKey("ok", "$12.40", 49)}
	for index := range 20 {
		record := home.History[0]
		record.RecordedAt = record.RecordedAt.Add(-time.Duration(index+1) * 26 * time.Hour)
		record.Review.Findings = record.Review.Findings[:index%2]
		record.Review.Status = "no_candidates"
		record.Review.Regressions = nil
		if index%2 == 1 {
			record.Review.Status, record.Review.CI = "findings", "neutral"
		}
		home.History = append(home.History, record)
	}
	return home
}

// limitedKey is the spending of a key with a limit of $25.00 a month.
func limitedKey(state, spent string, percent uint64) reviewapp.KeySpending {
	return reviewapp.KeySpending{Label: "OPEN_TRESTLE_PROVIDER_OPENROUTER (openrouter)", Period: "month", Spent: spent, Limit: "$25.00", Percent: percent, Alerts: "80% and 100%", State: state, Next: "trestle usage set --credential-env OPEN_TRESTLE_PROVIDER_OPENROUTER --limit USD"}
}

// wideReview has long and double-width text everywhere a model, a person or
// a repository can put it.
func wideReview() reviewapp.Review {
	long := strings.Repeat("verylongword", 20)
	out := review()
	for index := range 12 {
		out.Findings = append(out.Findings, reviewapp.Finding{
			Rank: index + 3, Identity: fmt.Sprintf("w%d", index), Severity: "medium", Title: strings.Repeat("合計が最後のページを読み飛ばす👩‍💻 ", 6),
			Claim: long + " " + strings.Repeat("日本語のテキスト。", 60), Fix: strings.Repeat("é", 300), Category: "correctness",
			Path: "internal/" + strings.Repeat("深い/", 20) + long + ".go", Side: "head", StartLine: 4, EndLine: 400, Blocking: index%2 == 0,
			Reviewers: []string{"general", "bug_hunter", long}, AlsoReportedAs: []string{long, long},
		})
	}
	out.Regressions = append(out.Regressions, reviewapp.Regression{Test: long}, reviewapp.Regression{Test: strings.Repeat("テスト", 50)})
	out.Unfinished = []string{"security_probe: " + long}
	out.Failure, out.FailureHint, out.Omitted = long, "trestle "+long, 3
	out.Note = strings.Repeat("メモ ", 100)
	out.Risk = &reviewapp.Risk{Level: "medium", Summary: "Risk: medium, because " + long}
	out.ReadingOrder, out.ReadingOrderMore = []string{long + ".go", strings.Repeat("深い/", 40) + "a.go"}, 70
	out.ModelChecks[0].Content = "\t\t" + long + "\n"
	return out
}

// ratedReview is review with a risk rating and a reading order.
func ratedReview() reviewapp.Review {
	out := review()
	out.Risk = &reviewapp.Risk{Level: "high", Summary: "Risk: high, because 1 blocking finding is high and it touches authentication; also source changed with no test changed"}
	out.ReadingOrder, out.ReadingOrderMore = []string{"calc/calc.go", "calc/old.go", "README.md"}, 2
	return out
}

func atFindings(t *testing.T, record reviewapp.Record) *app {
	t.Helper()
	a, _ := goldenApp(t, readyHome())
	a.openFindings(record)
	run(a, a.loadSource())
	return a
}

func atChat(t *testing.T, record reviewapp.Record) *app {
	t.Helper()
	a := atFindings(t, record)
	a.Update(press("a"))
	return a
}

func savedReview(review reviewapp.Review) reviewapp.Record {
	return reviewapp.Record{ID: "20261127T091200Z-222222222222", Review: review}
}

func talkedAbout() reviewapp.Record {
	record := savedReview(review())
	kept := reviewapp.DiscussionTurn{At: turnTime, Message: "b is always a multiple of 4 here: the caller pads it. Is this still a problem?", Answer: "The only caller in this change passes len(entries), and nothing pads it on this path. With no entries b is 0, so the division panics.", Verdict: "stands", CostMicroUSD: 18_000, CostKnown: true}
	second := reviewapp.DiscussionTurn{At: turnTime.Add(time.Minute), Message: "The API layer rejects empty input.\nCheck again with that in mind.", Recheck: true, Answer: "The API layer is not in the supplied source.", Verdict: "unclear", CostMicroUSD: 50_000}
	record.Discussions = []reviewapp.Discussion{{Finding: "f1", Turns: []reviewapp.DiscussionTurn{kept, second}}}
	return record
}

// testScreens builds every screen in every state that looks different.
func testScreens() map[string]func(t *testing.T) *app {
	reviewing := func(t *testing.T) *app {
		a, _ := goldenApp(t, readyHome())
		a.Update(press("r"))
		a.Update(press("enter"))
		a.started = a.now().Add(-108 * time.Second)
		a.Update(runMsg{events: []reviewapp.Event{
			{Kind: reviewapp.EventStage, Stage: "Indexing the repository"},
			{Kind: reviewapp.EventStageDone, Stage: "Indexing the repository", Seconds: 6},
			{Kind: reviewapp.EventStage, Stage: "Repository checks"},
			{Kind: reviewapp.EventStageDone, Stage: "Repository checks", Seconds: 42},
			{Kind: reviewapp.EventReviewers, Total: 4},
			{Kind: reviewapp.EventReviewerStarted, Reviewer: "general"},
			{Kind: reviewapp.EventReviewerDone, Reviewer: "general"},
			{Kind: reviewapp.EventReviewerStarted, Reviewer: "bug_hunter"},
			{Kind: reviewapp.EventRequest, Reviewer: "bug_hunter", Request: "checker", Retry: true},
			{Kind: reviewapp.EventStage, Stage: "Checking findings"},
			{Kind: reviewapp.EventNotice, Text: "A review sends the selected source to OpenRouter, after the secret scan."},
			{Kind: reviewapp.EventNotice, Text: "80% of this month's limit is spent."},
		}})
		return a
	}
	return map[string]func(t *testing.T) *app{
		"home": func(t *testing.T) *app { a, _ := goldenApp(t, manyReviews()); return a },
		"home-spending": func(t *testing.T) *app {
			home := manyReviews()
			near, weekly, unlimited := limitedKey("attention", "$21.00", 84), limitedKey("fail", "$27.00", 108), limitedKey("optional", "$0.07", 0)
			near.Unreported, weekly.Period = 2, "week"
			unlimited.Label, unlimited.Limit, unlimited.Alerts = "OPEN_TRESTLE_PROVIDER_SECOND (openrouter)", "", ""
			unlimited.Next = "trestle usage set --credential-env OPEN_TRESTLE_PROVIDER_SECOND --limit USD --provider openrouter"
			home.Spending = []reviewapp.KeySpending{weekly, near, unlimited}
			a, _ := goldenApp(t, home)
			return a
		},
		"home-spending-unreadable": func(t *testing.T) *app {
			home := manyReviews()
			home.Spending = []reviewapp.KeySpending{{Label: "OPEN_TRESTLE_PROVIDER_OPENROUTER (openrouter)", State: "fail", Problem: "the usage folder cannot be used: a record is not valid", Next: "trestle usage"}}
			a, _ := goldenApp(t, home)
			return a
		},
		"home-loading": func(t *testing.T) *app {
			a := newApp(context.Background(), &fakeBackend{})
			return a
		},
		"home-no-review": func(t *testing.T) *app {
			home := readyHome()
			home.History = nil
			a, _ := goldenApp(t, home)
			return a
		},
		"home-no-setup": func(t *testing.T) *app {
			a, _ := goldenApp(t, reviewapp.Home{Title: "calc", Change: "fix/divide → main", Rows: []reviewapp.Row{{Label: "Setup", Value: "none yet", State: "fail", Next: []string{"trestle init"}}}})
			return a
		},
		"home-problem": func(t *testing.T) *app {
			a, _ := goldenApp(t, manyReviews())
			a.problem, a.hint = "an API key of this setup is at its spending limit. Nothing was sent.", "trestle usage"
			return a
		},
		"start": func(t *testing.T) *app {
			home := readyHome()
			home.Checks = ""
			a, _ := goldenApp(t, home)
			a.Update(press("r"))
			return a
		},
		"start-note": func(t *testing.T) *app {
			a, _ := goldenApp(t, readyHome())
			a.Update(press("r"))
			a.Update(press("n"))
			a.Update(tea.PasteMsg{Content: "Totals must match the bank's export, which rounds half to even.\nNegative amounts are refunds and are common."})
			return a
		},
		"start-kinds": func(t *testing.T) *app {
			a, _ := goldenApp(t, kindHome())
			a.Update(press("r"))
			for range 3 {
				a.Update(press("down"))
			}
			a.Update(press("b"))
			typeText(a, "main")
			return a
		},
		"review": reviewing,
		"review-stop": func(t *testing.T) *app {
			a := reviewing(t)
			a.Update(press("esc"))
			return a
		},
		"findings": func(t *testing.T) *app { return atFindings(t, talkedAbout()) },
		"findings-critical": func(t *testing.T) *app {
			out := review()
			out.Findings[0].Severity = "critical"
			return atFindings(t, savedReview(out))
		},
		"findings-risk": func(t *testing.T) *app { return atFindings(t, savedReview(ratedReview())) },
		"findings-none": func(t *testing.T) *app {
			out := review()
			out.Status, out.CI, out.Findings = "no_candidates", "neutral", nil
			out.Failure, out.FailureHint = "the checker stopped answering", "trestle doctor"
			return atFindings(t, savedReview(out))
		},
		"findings-unreadable": func(t *testing.T) *app {
			a := atFindings(t, savedReview(review()))
			_, read := a.Update(press("down"))
			run(a, read)
			return a
		},
		"discussion":      func(t *testing.T) *app { return atChat(t, savedReview(review())) },
		"discussion-kept": func(t *testing.T) *app { return atChat(t, talkedAbout()) },
		"discussion-waiting": func(t *testing.T) *app {
			a := atChat(t, talkedAbout())
			typeText(a, "And now?")
			a.Update(press("enter"))
			a.turn.started = a.now().Add(-4 * time.Second)
			return a
		},
		"discussion-refused": func(t *testing.T) *app {
			a := atChat(t, savedReview(review()))
			typeText(a, "Why?")
			a.Update(press("enter"))
			a.Update(discussMsg{Code: 3, Problem: "review 20261127T091200Z-222222222222 does not say which model proposed this finding. Nothing was sent; run the review again to discuss its findings.", Hint: "trestle review"})
			return a
		},
		"discussion-not-kept": func(t *testing.T) *app {
			a := atChat(t, savedReview(review()))
			typeText(a, "Why?")
			a.Update(press("enter"))
			turn := answered("Why?", false, "stands")
			a.Update(discussMsg{Code: 1, Turn: &turn, Problem: "the checker answered, but the turn could not be kept in the review history (the discussion file is full), so it is not part of the discussion. Its cost is counted."})
			return a
		},
		"doctor": func(t *testing.T) *app {
			a, _ := goldenApp(t, readyHome())
			run(a, a.key("d"))
			return a
		},
		"doctor-checking": func(t *testing.T) *app {
			a, _ := goldenApp(t, readyHome())
			a.key("d")
			return a
		},
		"commands": func(t *testing.T) *app {
			a, _ := goldenApp(t, manyReviews())
			a.Update(press("/"))
			a.Update(press("down"))
			return a
		},
		"commands-filtered": func(t *testing.T) *app {
			a, _ := goldenApp(t, manyReviews())
			a.Update(press("/"))
			typeText(a, "re")
			return a
		},
		"commands-nothing": func(t *testing.T) *app {
			a, _ := goldenApp(t, manyReviews())
			a.Update(press("/"))
			typeText(a, "zzz")
			return a
		},
		"commands-no-setup": func(t *testing.T) *app {
			a, _ := goldenApp(t, reviewapp.Home{Title: "calc", Change: "fix/divide → main", Rows: []reviewapp.Row{{Label: "Setup", Value: "none yet", State: "fail", Next: []string{"trestle init"}}}})
			a.Update(press("/"))
			return a
		},
		"help": func(t *testing.T) *app {
			a, _ := goldenApp(t, readyHome())
			a.Update(press("?"))
			return a
		},
	}
}

// frameOf is the app's frame at a size, checked against it.
func frameOf(t *testing.T, a *app, width, height int) string {
	t.Helper()
	a.Update(tea.WindowSizeMsg{Width: width, Height: height})
	frame := a.View().Content
	if problem := frameProblem(frame, width, height); problem != "" {
		t.Fatalf("%dx%d: %s\n%s", width, height, problem, ansi.Strip(frame))
	}
	if cursor := a.View().Cursor; cursor != nil && (cursor.X < 0 || cursor.X >= width || cursor.Y < 0 || cursor.Y >= height) {
		t.Fatalf("%dx%d: the cursor is at %d,%d", width, height, cursor.X, cursor.Y)
	}
	return frame
}

// Every screen matches its golden file at 80x24 and at 140x40.
func TestScreensMatchTheirGoldenFiles(t *testing.T) {
	for name, build := range testScreens() {
		for _, size := range [][2]int{{80, 24}, {140, 40}} {
			t.Run(fmt.Sprintf("%s-%dx%d", name, size[0], size[1]), func(t *testing.T) {
				frame := ansi.Strip(frameOf(t, build(t), size[0], size[1]))
				if lines := strings.Count(frame, "\n") + 1; lines != size[1] {
					t.Fatalf("%d lines on %d rows", lines, size[1])
				}
				var got strings.Builder
				for _, line := range strings.Split(frame, "\n") {
					got.WriteString(strings.TrimRight(line, " ") + "\n")
				}
				path := filepath.Join("testdata", fmt.Sprintf("%s_%dx%d.golden", name, size[0], size[1]))
				if *update {
					if err := os.MkdirAll("testdata", 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(got.String()), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				want, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if got.String() != string(want) {
					t.Fatalf("the screen differs from %s (run go test ./internal/tui -update to rewrite it):\n%s", path, got.String())
				}
			})
		}
	}
}

var testSizes = [][2]int{{60, 20}, {61, 21}, {79, 24}, {80, 24}, {97, 24}, {98, 25}, {100, 30}, {140, 40}, {200, 60}, {300, 20}}

// Every screen fits every size, in one app that is resized, and the footer
// keeps the key that leaves the screen.
func TestScreensFitEverySize(t *testing.T) {
	for name, build := range testScreens() {
		a := build(t)
		for _, size := range append(testSizes, slices.Clone(testSizes)...) {
			frame := ansi.Strip(frameOf(t, a, size[0], size[1]))
			lines := strings.Split(frame, "\n")
			footer := lines[len(lines)-1]
			if !strings.Contains(footer, "esc ") && !strings.Contains(footer, "q quit") && !strings.Contains(footer, "any key") && !strings.Contains(footer, "any other key") && name != "review" {
				t.Fatalf("%s at %dx%d: the footer does not say how to leave: %q", name, size[0], size[1], footer)
			}
		}
	}
}

// Long words, double-width characters, emoji and combining marks fit every
// screen that shows them, scrolled or not.
func TestLongAndWideTextFits(t *testing.T) {
	long := strings.Repeat("長い名前", 60) + strings.Repeat("x", 300)
	home := manyReviews()
	home.Title, home.Change = long, long
	for index := range home.Rows {
		home.Rows[index].Value, home.Rows[index].Next = long, []string{"trestle " + long}
	}
	home.Spending = []reviewapp.KeySpending{{Label: long, State: "fail", Problem: long, Next: long}}
	home.Choice = &reviewapp.ReviewChoice{Auto: reviewapp.KindBranch, Summary: long, Reason: long, Kinds: []reviewapp.KindChoice{
		{Kind: reviewapp.KindBranch, Available: true, Summary: long},
		{Kind: reviewapp.KindLastCommit, Reason: long},
		{Kind: reviewapp.KindCommits, Available: true},
	}}
	turn := answered(long, true, "unclear")
	turn.Answer = strings.Repeat("回答👩‍💻 ", 300)
	record := savedReview(wideReview())
	record.Discussions = []reviewapp.Discussion{{Finding: "w0", Turns: []reviewapp.DiscussionTurn{turn, turn, turn}}}
	for name, keys := range map[string][]string{
		"home": {}, "start": {"r"}, "note": {"r", "n", "日", "本", "👩", "e"}, "commits": {"r", "down", "down", "down", "b", "日", "本"}, "review": {"r", "enter"}, "findings": {"F"}, "finding": {"F", "down", "down", "t"}, "chat": {"F", "down", "down", "a", "日", "本"}, "doctor": {"d"},
	} {
		a, _ := goldenApp(t, home)
		a.problem, a.hint = long, long
		a.doctor = []reviewapp.Section{{Title: long, Rows: home.Rows}}
		for _, pressed := range keys {
			if pressed == "F" {
				a.openFindings(record)
				a.Update(sourceMsg{key: headCommit + ":" + record.Review.Findings[2].Path, lines: []string{long, long, long, long, long}})
				continue
			}
			a.Update(press(pressed))
		}
		if a.current == screenChat {
			a.Update(tea.PasteMsg{Content: long})
			a.chat.problem, a.chat.hint, a.chat.notices = long, long, []string{long}
		}
		if a.editing != nil {
			a.Update(tea.PasteMsg{Content: long})
		}
		if a.run != nil {
			a.Update(runMsg{events: []reviewapp.Event{{Kind: reviewapp.EventStage, Stage: long}, {Kind: reviewapp.EventReviewerStarted, Reviewer: long}, {Kind: reviewapp.EventNotice, Text: long}}})
		}
		a.status = long
		for _, size := range testSizes {
			t.Run(fmt.Sprintf("%s-%dx%d", name, size[0], size[1]), func(t *testing.T) {
				frameOf(t, a, size[0], size[1])
				a.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
				frameOf(t, a, size[0], size[1])
				a.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
				frameOf(t, a, size[0], size[1])
			})
		}
	}
}

// The findings screen shows the risk rating and the reading order, and a
// record kept before them shows neither.
func TestFindingsShowRiskAndReadingOrder(t *testing.T) {
	a := atFindings(t, savedReview(ratedReview()))
	a.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
	wantAll(t, view(a), "Risk: high, because 1 blocking finding", "Read the files in this order", "1. calc/calc.go", "3. README.md", "then 2 more files")
	old := atFindings(t, savedReview(review()))
	old.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
	if screen := view(old); strings.Contains(screen, "Risk:") || strings.Contains(screen, "Read the files") {
		t.Fatalf("an older record shows a rating:\n%s", screen)
	}
}

// Below the smallest size only a notice shows, and no key acts but quitting.
func TestATerminalThatIsTooSmall(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := newTestApp(t, backend)
	a.Update(press("r"))
	for _, size := range [][2]int{{59, 20}, {60, 19}, {10, 2}, {1, 1}} {
		frameOf(t, a, size[0], size[1])
	}
	a.Update(tea.WindowSizeMsg{Width: 59, Height: 19})
	wantAll(t, view(a), "needs 60x20", "is 59x19", "press q to quit")
	a.Update(press("enter"))
	if len(backend.requests) != 0 {
		t.Fatal("a hidden screen took a key")
	}
	if _, cmd := a.Update(press("q")); cmd == nil {
		t.Fatal("q did not quit")
	}
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if !strings.Contains(view(a), "Repository checks") {
		t.Fatalf("the screen did not come back:\n%s", view(a))
	}
}

// The selected row, the finding's own lines and a problem show without any
// color.
func TestSelectionShowsWithoutColor(t *testing.T) {
	a := testScreens()["findings"](t)
	wantAll(t, ansi.Strip(frameOf(t, a, 140, 40)), "▌ HIGH      Division by zero", "▌    4      return a / b", "     3  func Divide")
	a = testScreens()["home"](t)
	if strings.Count(ansi.Strip(frameOf(t, a, 140, 40)), "▌") != 1 {
		t.Fatalf("not one row is selected:\n%s", view(a))
	}
}

// A critical label is the high color reversed, so it differs from high also
// in a terminal without color.
func TestCriticalDiffersFromHigh(t *testing.T) {
	for _, dark := range []bool{true, false} {
		for _, basic := range []bool{true, false} {
			palette := newTheme(dark, basic)
			critical := palette.severityLabel(reviewapp.Finding{Severity: "critical"})
			high := palette.severityLabel(reviewapp.Finding{Severity: "high"})
			if ansi.Strip(critical) != "CRITICAL" || ansi.Strip(high) != "HIGH" {
				t.Fatalf("labels %q and %q", critical, high)
			}
			if !palette.fg(palette.severity("critical")).GetReverse() || palette.fg(palette.severity("high")).GetReverse() {
				t.Fatalf("dark %t basic %t: critical is not the high color reversed", dark, basic)
			}
		}
	}
	a := testScreens()["findings-critical"](t)
	wantAll(t, ansi.Strip(frameOf(t, a, 140, 40)), "▌ CRITICAL  Division by zero", "  MEDIUM    Old guard removed")
}

// The steps of a review show as one segment each, in a different character
// for each state, and by name with their state in words, so none depends on
// color; a step still open when the run ends is stopped.
func TestReviewStepsShowWithoutColor(t *testing.T) {
	a := testScreens()["review"](t)
	segment := func(fill string) string { return strings.Repeat(fill, 10) }
	row := strings.Join([]string{segment("█"), segment("█"), segment("·"), segment("·"), segment("▒"), segment("┄")}, " ")
	wantAll(t, ansi.Strip(frameOf(t, a, 80, 24)), row, "✓ Repository checks", "· Finding problems", "skipped", "Checking findings", "○ Finishing", "waiting")
	a.run = nil
	wantAll(t, ansi.Strip(frameOf(t, a, 80, 24)), segment("╳"), "✗ Checking findings", "stopped")
}

// The home shows the mark below the text while it has no review to list,
// and only where it fits.
func TestHomeShowsTheMarkWithoutReviews(t *testing.T) {
	for _, name := range []string{"home-no-review", "home-no-setup", "home-loading"} {
		for _, size := range [][2]int{{60, 20}, {80, 24}, {140, 40}} {
			frame := ansi.Strip(frameOf(t, testScreens()[name](t), size[0], size[1]))
			wantAll(t, frame, "▄██████████▄", " ▀▀      ▀▀ ", " ▄██    ██▄ ", "▄██▀    ▀██▄")
		}
	}
	if frame := ansi.Strip(frameOf(t, testScreens()["home"](t), 80, 24)); strings.Contains(frame, "▄██▀") {
		t.Fatalf("the mark shows beside reviews:\n%s", frame)
	}
}

var (
	colorSequence = regexp.MustCompile(`\x1b\[[0-9;:]*m`)
	extendedColor = regexp.MustCompile(`[34]8[;:][25]`)
)

// A 16-color terminal gets only its own 16 colors and no background; the
// dark and light palettes differ; primary text keeps the terminal's color.
func TestPalettes(t *testing.T) {
	frames := map[string]string{}
	for _, dark := range []bool{true, false} {
		for _, basic := range []bool{true, false} {
			a := testScreens()["findings"](t)
			profile := tea.ColorProfileMsg{}
			profile.Profile = 5 // true color
			if basic {
				profile.Profile = 3 // 16 colors
			}
			a.Update(profile)
			background := tea.BackgroundColorMsg{Color: lightColor{}}
			if !dark {
				background.Color = lightColor{0xffff}
			}
			a.Update(background)
			frame := frameOf(t, a, 140, 40)
			frames[fmt.Sprint(dark, basic)] = frame
			if plain := ansi.Strip(frame); plain != ansi.Strip(frames["true true"]) {
				t.Fatalf("the palette changes the text:\n%s", plain)
			}
			extended := false
			for _, sequence := range colorSequence.FindAllString(frame, -1) {
				extended = extended || extendedColor.MatchString(sequence)
			}
			if extended == basic {
				t.Fatalf("basic %t: extended colors %t", basic, extended)
			}
		}
	}
	if len(frames) != 4 || frames["true true"] == frames["false true"] || frames["true false"] == frames["false false"] {
		t.Fatal("the dark and the light palette are the same")
	}
}

// lightColor is a gray of its first value, or black.
type lightColor [1]uint32

func (c lightColor) RGBA() (r, g, b, a uint32) { return c[0], c[0], c[0], 0xffff }

func TestHelpListsTheKeysOfTheScreen(t *testing.T) {
	a := testScreens()["findings"](t)
	a.Update(press("?"))
	wantAll(t, view(a), "discuss the finding with the checker", "show or hide the model-written test")
	a.Update(press("down"))
	if a.helping || a.findings.cursor != 0 {
		t.Fatal("a key that closes the help did something else")
	}
}

func TestEnvironmentTurnsColorOffForAnyNoColor(t *testing.T) {
	for _, value := range []string{"NO_COLOR=", "NO_COLOR=yes", "NO_COLOR=1"} {
		if got := environment([]string{"A=b", value, "TERM=xterm"}); !slices.Equal(got, []string{"A=b", "TERM=xterm", "NO_COLOR=1"}) {
			t.Fatalf("%s: %q", value, got)
		}
	}
	if got := environment([]string{"A=b"}); !slices.Equal(got, []string{"A=b"}) {
		t.Fatalf("%q", got)
	}
}

// The findings scroll, and choosing another finding starts at its top.
func TestFindingsScroll(t *testing.T) {
	a := atFindings(t, savedReview(wideReview()))
	frameOf(t, a, 80, 24)
	a.Update(press("down"))
	a.Update(press("down"))
	top := ansi.Strip(frameOf(t, a, 80, 24))
	a.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	if ansi.Strip(frameOf(t, a, 80, 24)) == top {
		t.Fatal("page down did not scroll the finding")
	}
	for range 50 {
		a.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
		frameOf(t, a, 80, 24)
	}
	wantAll(t, view(a), "Your note")
	a.Update(press("down"))
	if a.findings.offset != 0 {
		t.Fatal("the next finding did not start at its top")
	}
	for range 30 {
		a.Update(press("down"))
	}
	wantAll(t, ansi.Strip(frameOf(t, a, 80, 24)), "Finding 14 of 14", "14 of 14")
}

// The home shows how each key's spending stands in words, and nothing for a
// setup without a key that costs money.
func TestHomeSpending(t *testing.T) {
	first := limitedKey("ok", "$0.00", 0)
	unlimited := limitedKey("optional", "$0.07", 0)
	unlimited.Limit, unlimited.Alerts, unlimited.Unreported = "", "", 1
	for want, keys := range map[string][]reviewapp.KeySpending{
		"$0.00 of $25.00":                {first},
		"0%  alerts at 80% and 100%":     {first},
		"! past an alert (80% and 100%)": {limitedKey("attention", "$21.00", 84)},
		"✗ at the limit: no review":      {limitedKey("fail", "$25.00", 100)},
		"✗ over the limit: no review":    {limitedKey("fail", "$27.00", 108)},
		"no limit set":                   {unlimited},
		"1 review counts at its":         {unlimited},
		"Spending this month":            {first, unlimited},
		"trestle usage set":              {unlimited},
	} {
		home := readyHome()
		home.Spending = keys
		a, _ := goldenApp(t, home)
		wantAll(t, ansi.Strip(frameOf(t, a, 160, 60)), want)
	}
	home := manyReviews()
	home.Spending = nil
	a, _ := goldenApp(t, home)
	if frame := ansi.Strip(frameOf(t, a, 140, 40)); strings.Contains(frame, "Spending") {
		t.Fatalf("spending shows without a key:\n%s", frame)
	}
}
