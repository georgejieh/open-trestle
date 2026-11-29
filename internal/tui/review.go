package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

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
		a.run = a.backend.StartReview(a.ctx, reviewapp.ReviewRequest{Checks: a.checks, ModelChecks: a.modelChecks, Note: strings.TrimSpace(a.note)})
		a.started, a.current = time.Now(), screenReview
		return tea.Batch(a.watch(a.run, 0), tick())
	}
	return nil
}

// maxNoteBytes is the longest note a review accepts.
const maxNoteBytes = 4096

// noteKey types into the note: Enter starts a new line, Backspace deletes,
// Esc or Tab ends the note.
func (a *app) noteKey(msg tea.KeyPressMsg) {
	switch msg.String() {
	case "esc", "tab":
		a.editingNote = false
	case "enter":
		a.addToNote("\n")
	case "backspace":
		if runes := []rune(a.note); len(runes) > 0 {
			a.note = string(runes[:len(runes)-1])
		}
	case "ctrl+u":
		a.note = ""
	default:
		a.addToNote(msg.Key().Text)
	}
}

// addToNote adds typed or pasted text, up to the note's limit.
func (a *app) addToNote(text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	for _, character := range text {
		if character != '\n' && character != '\t' && (character < ' ' || character == 0x7f) {
			continue
		}
		if len(a.note)+len(string(character)) > maxNoteBytes {
			a.status = "the note is at its 4 KiB limit"
			return
		}
		a.note += string(character)
	}
}

func (a *app) startView() string {
	header := a.header("Review "+a.home.Change, "")
	inner := a.width - 2
	on := func(value bool) string {
		if value {
			return a.theme.fg(a.theme.ok).Render("✓ on")
		}
		return a.theme.fg(a.theme.muted).Render("· off")
	}
	destination := ""
	for _, row := range a.home.Rows {
		if row.Label == "Runs on" {
			destination = row.Value
		}
	}
	lines := []string{
		a.theme.bold(a.theme.text).Render("Review the committed changes of this branch"),
		a.theme.fg(a.theme.muted).Render("Uncommitted changes are not included."),
		"",
		pad("Repository checks", 22) + on(a.checks == "run") + a.theme.fg(a.theme.muted).Render("   run the repository's own tests in the sandbox, on base and head"),
		pad("Model-written checks", 22) + on(a.modelChecks) + a.theme.fg(a.theme.muted).Render("   the checker writes a test for each confirmed finding"),
		pad("Sends source to", 22) + a.theme.fg(a.theme.text).Render(destination),
		"",
		a.theme.fg(a.theme.muted).Render("The source is scanned for secrets twice before it is sent."),
	}
	if a.home.Checks == "" {
		lines = append(lines, a.theme.fg(a.theme.warn).Render("The repository checks run this repository's code. Turn them on only if you trust it."))
	}
	body := a.theme.panel(inner).Render(strings.Join(lines, "\n")) + "\n" + a.notePanel(inner)
	keys := []key{{"enter", "start the review"}, {"n", "write a note"}, {"c", "repository checks"}, {"m", "model-written checks"}, {"esc", "back"}}
	if a.editingNote {
		keys = []key{{"enter", "new line"}, {"ctrl+u", "clear"}, {"esc", "done"}}
	}
	return a.screen(header, indent(body, 1), a.footer(keys, a.status))
}

// notePanel is the note box: what the reviewers should know, sent to both
// models with the change.
func (a *app) notePanel(width int) string {
	title := a.theme.bold(a.theme.text).Render("Anything the reviewers should know?") + a.theme.fg(a.theme.muted).Render(" (optional)")
	var lines []string
	for _, line := range strings.Split(a.note, "\n") {
		lines = append(lines, wrap(line, width-4)...)
	}
	switch {
	case a.editingNote:
		lines[len(lines)-1] += lipgloss.NewStyle().Reverse(true).Render(" ")
	case a.note == "":
		lines = []string{a.theme.fg(a.theme.muted).Render("Press n to write a note, for example what the change is for or what to look at.")}
	}
	help := a.theme.fg(a.theme.muted).Render("Sent to both models with the change, after the secret scan. It steers what they look at; it cannot mark a finding as confirmed or rejected.")
	panel := a.theme.panel(width)
	if a.editingNote {
		panel = panel.BorderForeground(a.theme.accent)
	}
	return panel.Render(title + "\n" + strings.Join(lines, "\n") + "\n" + help)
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
	elapsed := time.Since(a.started).Round(time.Second)
	detail := elapsed.String()
	if a.run == nil {
		detail = "finished"
	}
	header := a.header("Reviewing "+a.home.Change, detail)
	inner := a.width - 2
	frame := spinner[a.frame%len(spinner)]

	stageLines := []string{a.theme.fg(a.theme.muted).Render("Stages")}
	for _, stage := range state.stages {
		mark, name, took := a.theme.fg(a.theme.accent).Render(frame), a.theme.bold(a.theme.text).Render(stage.name), ""
		if stage.done {
			mark, name, took = a.theme.fg(a.theme.ok).Render("✓"), a.theme.fg(a.theme.text).Render(stage.name), a.theme.fg(a.theme.muted).Render(seconds(stage.seconds))
		}
		stageLines = append(stageLines, mark+" "+name+"  "+took)
	}
	reviewerLines := []string{a.theme.fg(a.theme.muted).Render("Reviewers")}
	if state.total > 0 {
		done := 0
		for _, reviewer := range state.reviewers {
			if reviewer.done {
				done++
			}
		}
		reviewerLines[0] += a.theme.fg(a.theme.muted).Render(fmt.Sprintf("  %d of %d done", done, state.total))
	}
	for _, reviewer := range state.reviewers {
		mark := a.theme.fg(a.theme.accent).Render(frame)
		if reviewer.done {
			mark = a.theme.fg(a.theme.ok).Render("✓")
		}
		reviewerLines = append(reviewerLines, mark+" "+pad(reviewer.name, 18)+a.theme.fg(a.theme.muted).Render(reviewer.state))
	}
	noticeLines := []string{a.theme.fg(a.theme.muted).Render("Log")}
	shown := state.notices
	if keep := max(a.height-len(stageLines)-len(reviewerLines)-12, 3); len(shown) > keep {
		shown = shown[len(shown)-keep:]
	}
	for _, notice := range shown {
		for _, line := range wrap(notice, inner-4) {
			noticeLines = append(noticeLines, a.theme.fg(a.theme.text).Render(line))
		}
	}
	var body string
	if inner >= 100 {
		left := 44
		right := inner - left - 2
		body = lipgloss.JoinHorizontal(lipgloss.Top,
			a.theme.panel(left).Render(strings.Join(stageLines, "\n")), "  ",
			lipgloss.JoinVertical(lipgloss.Left, a.theme.panel(right).Render(strings.Join(reviewerLines, "\n")), a.theme.panel(right).Render(strings.Join(noticeLines, "\n"))))
	} else {
		body = lipgloss.JoinVertical(lipgloss.Left, a.theme.panel(inner).Render(strings.Join(stageLines, "\n")), a.theme.panel(inner).Render(strings.Join(reviewerLines, "\n")), a.theme.panel(inner).Render(strings.Join(noticeLines, "\n")))
	}
	keys := []key{{"esc", "stop the review"}, {"h", "home (the review keeps running)"}}
	status := a.status
	if a.confirmStop {
		status = a.theme.fg(a.theme.warn).Render("Stop the review? y stops it, any other key keeps it running")
	}
	return a.screen(header, indent(body, 1), a.footer(keys, status))
}

func seconds(value float64) string {
	duration := time.Duration(value * float64(time.Second))
	if duration < time.Second {
		return "<1s"
	}
	return duration.Round(time.Second).String()
}
