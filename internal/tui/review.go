package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (a *app) startKey(pressed string) tea.Cmd {
	rows := a.kindRows()
	switch pressed {
	case "esc", "q":
		a.current = screenHome
	case "up":
		a.kindCursor = max(min(a.kindCursor, len(rows)-1)-1, 0)
	case "down":
		a.kindCursor = min(a.kindCursor+1, max(len(rows)-1, 0))
	case "b":
		if a.commitsSelected(rows) {
			a.editing = &a.base
		}
	case "h":
		if a.commitsSelected(rows) {
			a.editing = &a.head
		}
	case "c":
		if a.checks == "run" {
			a.checks, a.modelChecks = "skip", false
		} else {
			a.checks = "run"
		}
	case "m":
		if a.checks == "run" {
			a.modelChecks = !a.modelChecks
		} else {
			a.status = "model-written checks need the repository checks: press c"
		}
	case "n":
		a.editing = &a.note
	case "enter":
		return a.startReview(rows)
	}
	return nil
}

// startReview starts the selected kind of review with the checks and the
// note, or says why it cannot start. A review of two commits without a base
// asks for one first.
func (a *app) startReview(rows []kindRow) tea.Cmd {
	request := reviewapp.ReviewRequest{Checks: a.checks, ModelChecks: a.modelChecks, Note: strings.TrimSpace(a.note.text)}
	if a.kindCursor < len(rows) {
		row := rows[a.kindCursor]
		if !row.available {
			a.status = "this review cannot run now: choose another"
			return nil
		}
		request.Kind = row.kind
		if row.kind == reviewapp.KindCommits {
			if a.base.text == "" {
				a.editing, a.status = &a.base, "type the base commit"
				return nil
			}
			request.Base, request.Head = a.base.text, a.head.text
		}
	}
	a.problem, a.hint, a.events = "", "", nil
	a.run = a.backend.StartReview(a.ctx, request)
	a.started, a.current = a.now(), screenReview
	return tea.Batch(a.watch(a.run, 0), a.tick())
}

// The longest note a review accepts, and the longest commit name the app
// takes.
const (
	maxNoteBytes   = 4096
	maxCommitBytes = 256
)

// editKey types into the note, the base or the head. In the note Enter
// starts a new line, and Esc or Tab ends it. In a commit Tab moves from the
// base to the head, and Enter, Esc or Tab ends it.
func (a *app) editKey(msg tea.KeyPressMsg) tea.Cmd {
	a.status = ""
	note := a.editing == &a.note
	switch pressed := msg.String(); {
	case pressed == "ctrl+c":
		return a.quit()
	case pressed == "tab" && a.editing == &a.base:
		a.editing = &a.head
	case pressed == "esc" || pressed == "tab" || pressed == "enter" && !note:
		a.editing = nil
	case note && (pressed == "enter" || pressed == "shift+enter" || pressed == "alt+enter" || pressed == "ctrl+j"):
		a.addText("\n")
	default:
		if !a.editing.key(msg, a.inner()-4) {
			a.addText(msg.Key().Text)
		}
	}
	return nil
}

// addText adds typed or pasted text to the box being edited, up to its
// limit. A commit name keeps no spaces or line breaks.
func (a *app) addText(text string) {
	if a.editing != &a.note {
		text = strings.Join(strings.Fields(text), "")
	}
	if a.editing.insert(text) {
		return
	}
	a.status = "the note is at its 4 KiB limit"
	if a.editing != &a.note {
		a.status = fmt.Sprintf("a commit name is at most %d bytes", maxCommitBytes)
	}
}

func (a *app) startView() string {
	var boxes []string
	top := 0
	if lines, selected, caret := a.kindLines(a.inner() - 4); len(lines) > 0 {
		top = min(len(lines)+2, max(a.rows()/2, 6))
		if caret != nil {
			selected = caret.Y
		}
		offset := window(len(lines), top-2, selected)
		shown, more := scrolled(lines, top-2, &offset)
		if caret != nil && caret.Y >= offset && caret.Y < offset+top-2 {
			a.caret = &tea.Position{X: 3 + caret.X, Y: 2 + caret.Y - offset}
		}
		boxes = append(boxes, a.box("What to review", more, shown, a.inner(), top, a.editing != &a.note))
	}
	options := a.startOptions(a.inner()-4, top == 0)
	height := min(len(options)+2, a.rows()-5-top)
	first := 0
	shown, more := scrolled(options, height-2, &first)
	boxes = append(boxes, a.box("What this review does", more, shown, a.inner(), height, false), a.noteBox(top+height))
	keys := []key{{"enter", "start"}, {"n", "note"}, {"c", "repository checks"}, {"m", "model-written checks"}, {"?", "help"}, {"esc", "back"}}
	if top > 0 {
		keys = slices.Insert(keys, 1, key{"↑ ↓", "choose"})
	}
	if a.commitsSelected(a.kindRows()) {
		keys = slices.Insert(keys, 2, key{"b", "base"}, key{"h", "head"})
	}
	switch {
	case a.editing == &a.note:
		keys = []key{{"enter", "new line"}, {"ctrl+u", "clear"}, {"esc", "done"}}
	case a.editing == &a.base:
		keys = []key{{"tab", "head"}, {"enter", "done"}, {"ctrl+u", "clear"}, {"esc", "done"}}
	case a.editing == &a.head:
		keys = []key{{"enter", "done"}, {"ctrl+u", "clear"}, {"esc", "done"}}
	}
	return a.screen(a.header("Review", a.home.Change), strings.Join(boxes, "\n"), a.footer(keys, a.status))
}

// startOptions are the lines of what the review does. Without the kinds of
// review above them they start by saying what is reviewed.
func (a *app) startOptions(width int, change bool) []string {
	option := func(pressed, label string, on bool, detail string) string {
		state := a.muted(pad("off", 5))
		if on {
			state = a.theme.bold(a.theme.ok).Render(pad("✓ on", 5))
		}
		return a.theme.bold(a.theme.accent).Render(pressed) + " " + a.plain(pad(label, 21)) + state + " " + a.muted(detail)
	}
	destination := ""
	for _, row := range a.home.Rows {
		if row.Label == "Runs on" {
			destination = row.Value
		}
	}
	var lines []string
	if change {
		lines = append(a.paragraph("The committed changes of this branch. Uncommitted changes are not included.", a.theme.text, width), "")
	}
	lines = append(lines,
		option("c", "Repository checks", a.checks == "run", "run its tests in the sandbox"),
		option("m", "Model-written checks", a.modelChecks, "write a test for each finding"),
		"")
	lines = append(lines, a.field("", "Sends source to", destination, 15, width)...)
	lines = append(lines, a.paragraph("The source is scanned for secrets twice before it is sent.", a.theme.muted, width)...)
	if a.home.Checks == "" {
		lines = append(lines, a.paragraph("! The repository checks run this repository's code. Turn them on only if you trust it.", a.theme.warn, width)...)
	}
	return lines
}

// noteBox is the note box below the top lines of the body: what the reviewers
// should know, sent to both models with the change.
func (a *app) noteBox(top int) string {
	width, height := a.inner(), min(a.rows()-top, 18)
	help := a.paragraph("Sent to both models with the change, after the secret scan. It steers what they look at; it cannot mark a finding as confirmed or rejected.", a.theme.muted, width-4)
	room := height - 2 - len(help) - 1
	if room < 1 {
		room, help = height-2, nil
	}
	lines, row, column := a.note.view(width - 4)
	note := fmt.Sprintf("%d of %d bytes", len(a.note.text), a.note.limit)
	start := 0
	switch {
	case a.editing == &a.note:
		start = max(row-room+1, 0)
		// The header and the box's border come first.
		a.caret = &tea.Position{X: 3 + column, Y: 1 + top + 1 + row - start}
	case a.note.text == "":
		lines, note = []string{a.muted("Press n to write what the change is for or what to look at.")}, ""
	}
	lines = lines[start:min(start+room, len(lines))]
	for len(help) > 0 && len(lines) < room+1 {
		lines = append(lines, "")
	}
	return a.box("Note for the reviewers (optional)", note, append(lines, help...), width, height, a.editing == &a.note)
}

func (a *app) reviewKey(pressed string) tea.Cmd {
	if a.confirmStop {
		a.confirmStop = false
		if pressed == "y" && a.run != nil {
			a.run.Cancel()
			a.status = "stopping the review"
		}
		return nil
	}
	switch pressed {
	case "esc", "ctrl+c":
		if a.run != nil {
			a.confirmStop = true
		} else {
			a.current = screenHome
		}
	case "h":
		a.current = screenHome
	}
	return nil
}

// reviewState is the review's progress, read from its events.
type reviewState struct {
	stages    []stageState
	reviewers []reviewerState
	total     int
	notices   []string
}

type stageState struct {
	name    string
	seconds float64
	done    bool
}

type reviewerState struct {
	name, state string
	done        bool
}

func readEvents(events []reviewapp.Event) reviewState {
	var state reviewState
	reviewer := func(name string) *reviewerState {
		for index := range state.reviewers {
			if state.reviewers[index].name == name {
				return &state.reviewers[index]
			}
		}
		state.reviewers = append(state.reviewers, reviewerState{name: name, state: "starting"})
		return &state.reviewers[len(state.reviewers)-1]
	}
	for _, event := range events {
		switch event.Kind {
		case reviewapp.EventStage:
			if len(state.stages) > 0 && state.stages[len(state.stages)-1].name == event.Stage && !state.stages[len(state.stages)-1].done {
				continue
			}
			state.stages = append(state.stages, stageState{name: event.Stage})
		case reviewapp.EventStageDone:
			for index := len(state.stages) - 1; index >= 0; index-- {
				if state.stages[index].name == event.Stage && !state.stages[index].done {
					state.stages[index].done, state.stages[index].seconds = true, event.Seconds
					break
				}
			}
		case reviewapp.EventReviewers:
			state.total = event.Total
		case reviewapp.EventReviewerStarted:
			reviewer(event.Reviewer).state = "preparing"
		case reviewapp.EventRequest:
			text := map[string]string{"finder": "finding problems", "checker": "checking findings"}[event.Request]
			if text == "" {
				text = "reviewing"
			}
			if event.Retry {
				text += " (retrying)"
			}
			reviewer(event.Reviewer).state = text
		case reviewapp.EventReviewerDone:
			r := reviewer(event.Reviewer)
			r.state, r.done = "finished", true
		case reviewapp.EventNotice:
			state.notices = append(state.notices, event.Text)
		}
	}
	return state
}

func (a *app) reviewView() string {
	state := readEvents(a.events)
	detail := a.now().Sub(a.started).Round(time.Second).String()
	if a.run == nil {
		detail = "finished"
	}
	frame := a.theme.fg(a.theme.run).Render(spinner[a.frame%len(spinner)])
	steps, reviewers := a.steps(state.stages), a.reviewerLines(state, frame)
	title := "Reviewers"
	if state.total > 0 {
		done := 0
		for _, reviewer := range state.reviewers {
			if reviewer.done {
				done++
			}
		}
		title = fmt.Sprintf("Reviewers · %d of %d done", done, state.total)
	}

	inner, height := a.inner(), a.rows()
	var body string
	if inner >= wideColumns {
		left := 42
		right := inner - left - 1
		size := min(len(reviewers), height-8) + 2
		body = columns(a.stagesBox(steps, frame, left, height), a.tailBox(title, reviewers, right, size)+"\n"+a.logBox(state.notices, right, height-size))
	} else {
		people := min(len(reviewers), max(height/4, 1)) + 2
		stages := min(len(steps)+3, height-people-5)
		body = a.stagesBox(steps, frame, inner, stages) + "\n" + a.tailBox(title, reviewers, inner, people) + "\n" + a.logBox(state.notices, inner, height-people-stages)
	}
	keys := []key{{"esc", "stop the review"}, {"h", "home (the review keeps running)"}, {"?", "help"}}
	status := a.status
	if a.confirmStop {
		keys = []key{{"y", "stop it"}, {"any other key", "keep it running"}}
		status = a.theme.bold(a.theme.warn).Render("! Stop the review?")
	}
	return a.screen(a.header("Reviewing", strings.Trim(a.home.Change+" · "+detail, " ·")), body, a.footer(keys, status))
}

// reviewSteps are the steps of every review in order, each with the stage
// names that trestle review sends for it. The first name stands for a step
// that has not started.
var reviewSteps = [][]string{
	{"Indexing the repository"},
	{"Repository checks"},
	{"Preparing the review", "Preparing the secret scanner"},
	{"Finding problems", "Reviewing"},
	{"Checking findings"},
	{"Model-written checks"},
	{"Finishing"},
}

// stepLook is how a step of the review is drawn.
type stepLook int

const (
	stepWaiting stepLook = iota
	stepRunning
	stepDone
	stepSkipped
	stepFailed
)

// step is one step of a review as its progress shows it.
type step struct {
	name    string
	look    stepLook
	seconds float64
}

// steps folds the review's stages into its steps: those of reviewSteps that
// this review runs, with any other stage before the last. A step that did
// not start before one that did was skipped, and one still open when the run
// ended failed.
func (a *app) steps(stages []stageState) []step {
	type track struct {
		name          string
		seconds       float64
		started, open bool
	}
	tracks := make([]track, len(reviewSteps))
	var extra []track
	for _, stage := range stages {
		name := strings.TrimSuffix(stage.name, " (retrying)")
		var t *track
		if at := slices.IndexFunc(reviewSteps, func(names []string) bool { return slices.Contains(names, name) }); at >= 0 {
			t = &tracks[at]
		} else if at := slices.IndexFunc(extra, func(e track) bool { return e.name == stage.name }); at >= 0 {
			t = &extra[at]
		} else {
			extra = append(extra, track{})
			t = &extra[len(extra)-1]
		}
		t.name, t.started, t.open = stage.name, true, !stage.done
		t.seconds += stage.seconds
	}
	planned := map[string]bool{"Repository checks": a.checks == "run", "Model-written checks": a.modelChecks}
	var order []track
	for at, t := range tracks {
		first := reviewSteps[at][0]
		if on, optional := planned[first]; optional && !on && !t.started {
			continue
		}
		if !t.started {
			t.name = first
		}
		if at == len(reviewSteps)-1 {
			order = append(order, extra...)
		}
		order = append(order, t)
	}
	reached := -1
	for index, t := range order {
		if t.started {
			reached = index
		}
	}
	out := make([]step, len(order))
	for index, t := range order {
		look := stepWaiting
		switch {
		case t.open && a.run == nil:
			look = stepFailed
		case t.open:
			look = stepRunning
		case t.started:
			look = stepDone
		case index < reached:
			look = stepSkipped
		}
		out[index] = step{name: t.name, look: look, seconds: t.seconds}
	}
	return out
}

// stagesBox is the steps as a row of span segments above a line for each,
// scrolled to the running one.
func (a *app) stagesBox(steps []step, frame string, width, height int) string {
	lines := a.stepLines(steps, frame)
	size := max(height-3, 1)
	offset := window(len(lines), size, slices.IndexFunc(steps, func(s step) bool { return s.look == stepRunning }))
	shown, note := scrolled(lines, size, &offset)
	return a.box("Stages", note, append([]string{a.stepRow(steps, width-4)}, shown...), width, height, false)
}

// stepRow draws one span segment per step in width cells: solid when done,
// shaded while running, dashed while waiting, dotted when skipped and
// crossed when it failed, so each state shows without color too.
func (a *app) stepRow(steps []step, width int) string {
	cells := min(max((width-len(steps)+1)/max(len(steps), 1), 1), 10)
	parts := make([]string, len(steps))
	for index, s := range steps {
		fill, color := "┄", a.theme.faint
		switch s.look {
		case stepDone:
			fill, color = "█", a.theme.accent
		case stepRunning:
			fill, color = "▒", a.theme.run
		case stepSkipped:
			fill = "·"
		case stepFailed:
			fill, color = "╳", a.theme.high
		}
		parts[index] = a.theme.fg(color).Render(strings.Repeat(fill, cells))
	}
	return strings.Join(parts, " ")
}

// stepLines are the steps by name, each with its state in a mark and words.
func (a *app) stepLines(steps []step, frame string) []string {
	var lines []string
	for _, s := range steps {
		mark, name, state := a.theme.fg(a.theme.faint).Render("○"), a.muted(s.name), a.muted("waiting")
		switch s.look {
		case stepDone:
			mark, name, state = a.theme.state("ok"), a.plain(s.name), a.muted(seconds(s.seconds))
		case stepRunning:
			mark, name, state = frame, a.theme.bold(a.theme.text).Render(s.name), ""
		case stepSkipped:
			mark, state = a.theme.fg(a.theme.faint).Render("·"), a.muted("skipped")
		case stepFailed:
			mark, name, state = a.theme.state("fail"), a.plain(s.name), a.theme.fg(a.theme.high).Render("stopped")
		}
		lines = append(lines, mark+" "+pad(name, 28)+" "+state)
	}
	return lines
}

func (a *app) reviewerLines(state reviewState, frame string) []string {
	var lines []string
	for _, reviewer := range state.reviewers {
		mark := frame
		if reviewer.done {
			mark = a.theme.state("ok")
		}
		lines = append(lines, mark+" "+a.plain(pad(reviewer.name, 20))+" "+a.muted(reviewer.state))
	}
	if len(lines) == 0 {
		lines = append(lines, a.muted("No reviewer has started."))
	}
	return lines
}

// tailBox is a box with the last lines that fit.
func (a *app) tailBox(title string, lines []string, width, height int) string {
	offset := len(lines)
	shown, note := scrolled(lines, max(height-2, 1), &offset)
	return a.box(title, note, shown, width, height, false)
}

// logBox is the last lines the review printed.
func (a *app) logBox(notices []string, width, height int) string {
	var lines []string
	for _, notice := range notices {
		lines = append(lines, a.paragraph(notice, a.theme.text, width-4)...)
	}
	if len(lines) == 0 {
		lines = append(lines, a.muted("Nothing to report."))
	}
	return a.tailBox("Log", lines, width, height)
}

func seconds(value float64) string {
	duration := time.Duration(value * float64(time.Second))
	if duration < time.Second {
		return "<1s"
	}
	return duration.Round(time.Second).String()
}
