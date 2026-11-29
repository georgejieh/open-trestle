package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (a *app) startKey(pressed string) tea.Cmd {
	switch pressed {
	case "esc", "q":
		a.current = screenHome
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
		a.editingNote = true
	case "enter":
		a.problem, a.hint, a.events = "", "", nil
		a.run = a.backend.StartReview(a.ctx, reviewapp.ReviewRequest{Checks: a.checks, ModelChecks: a.modelChecks, Note: strings.TrimSpace(a.note.text)})
		a.started, a.current = a.now(), screenReview
		return tea.Batch(a.watch(a.run, 0), a.tick())
	}
	return nil
}

// maxNoteBytes is the longest note a review accepts.
const maxNoteBytes = 4096

// noteKey types into the note: Enter starts a new line, Esc or Tab ends it.
func (a *app) noteKey(msg tea.KeyPressMsg) tea.Cmd {
	a.status = ""
	switch msg.String() {
	case "ctrl+c":
		return a.quit()
	case "esc", "tab":
		a.editingNote = false
	case "enter", "shift+enter", "alt+enter", "ctrl+j":
		a.addToNote("\n")
	default:
		if !a.note.key(msg, a.inner()-4) {
			a.addToNote(msg.Key().Text)
		}
	}
	return nil
}

// addToNote adds typed or pasted text, up to the note's limit.
func (a *app) addToNote(text string) {
	if !a.note.insert(text) {
		a.status = "the note is at its 4 KiB limit"
	}
}

func (a *app) startView() string {
	options := a.startOptions(a.inner() - 4)
	top := min(len(options)+2, a.rows()-5)
	first := 0
	shown, more := scrolled(options, top-2, &first)
	body := a.box("What this review does", more, shown, a.inner(), top, false) + "\n" + a.noteBox(top)
	keys := []key{{"enter", "start"}, {"n", "note"}, {"c", "repository checks"}, {"m", "model-written checks"}, {"?", "help"}, {"esc", "back"}}
	if a.editingNote {
		keys = []key{{"enter", "new line"}, {"ctrl+u", "clear"}, {"esc", "done"}}
	}
	return a.screen(a.header("Review", a.home.Change), body, a.footer(keys, a.status))
}

func (a *app) startOptions(width int) []string {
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
	lines := a.paragraph("The committed changes of this branch. Uncommitted changes are not included.", a.theme.text, width)
	lines = append(lines, "",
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
	case a.editingNote:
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
	return a.box("Note for the reviewers (optional)", note, append(lines, help...), width, height, a.editingNote)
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
	frame := a.theme.fg(a.theme.accent).Render(spinner[a.frame%len(spinner)])
	stages, reviewers := a.stageLines(state, frame), a.reviewerLines(state, frame)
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
		body = columns(a.tailBox("Stages", stages, left, height), a.tailBox(title, reviewers, right, size)+"\n"+a.logBox(state.notices, right, height-size))
	} else {
		people := min(len(reviewers), max(height/4, 1)) + 2
		steps := min(len(stages)+2, height-people-5)
		body = a.tailBox("Stages", stages, inner, steps) + "\n" + a.tailBox(title, reviewers, inner, people) + "\n" + a.logBox(state.notices, inner, height-people-steps)
	}
	keys := []key{{"esc", "stop the review"}, {"h", "home (the review keeps running)"}, {"?", "help"}}
	status := a.status
	if a.confirmStop {
		keys = []key{{"y", "stop it"}, {"any other key", "keep it running"}}
		status = a.theme.bold(a.theme.warn).Render("! Stop the review?")
	}
	return a.screen(a.header("Reviewing", strings.Trim(a.home.Change+" · "+detail, " ·")), body, a.footer(keys, status))
}

func (a *app) stageLines(state reviewState, frame string) []string {
	var lines []string
	for _, stage := range state.stages {
		mark, name, took := frame, a.theme.bold(a.theme.text).Render(stage.name), ""
		if stage.done {
			mark, name, took = a.theme.state("ok"), a.plain(stage.name), a.muted(seconds(stage.seconds))
		}
		lines = append(lines, mark+" "+pad(name, 28)+" "+took)
	}
	if len(lines) == 0 {
		lines = append(lines, frame+" "+a.muted("Starting…"))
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
