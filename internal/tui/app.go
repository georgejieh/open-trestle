package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

type screenID int

const (
	screenHome screenID = iota
	screenStart
	screenReview
	screenFindings
	screenDoctor
)

// app is the whole terminal app. One screen shows at a time; a review keeps
// running while another screen shows.
type app struct {
	ctx     context.Context
	backend Backend
	theme   theme
	width   int
	height  int
	current screenID
	// status is a short message on the right of the footer, such as the
	// result of copying a fix.
	status string

	home       reviewapp.Home
	homeLoaded bool
	homeCursor int

	// The screen before a review: whether it runs the repository checks
	// ("run" or "skip") and the model-written checks.
	checks      string
	modelChecks bool
	// note is the reviewer's note for both models; editingNote is set
	// while keys type into it.
	note        string
	editingNote bool

	run         *reviewapp.Run
	events      []reviewapp.Event
	started     time.Time
	frame       int
	confirmStop bool
	// problem says why the last review did not run.
	problem, hint string

	findings     findingsView
	doctor       []reviewapp.Section
	doctorOffset int
	checking     bool
}

type (
	homeMsg   reviewapp.Home
	doctorMsg []reviewapp.Section
	tickMsg   time.Time
	execMsg   struct{ err error }
	runMsg    struct {
		events []reviewapp.Event
		done   bool
		result reviewapp.Result
	}
)

func newApp(ctx context.Context, backend Backend) *app {
	return &app{ctx: ctx, backend: backend, theme: newTheme(true), width: 100, height: 30, findings: findingsView{source: map[string]sourceLines{}}}
}

func (a *app) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, a.loadHome())
}

func (a *app) loadHome() tea.Cmd {
	return func() tea.Msg { return homeMsg(a.backend.Home(a.ctx)) }
}

func (a *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
		return a, nil
	case tea.BackgroundColorMsg:
		a.theme = newTheme(msg.IsDark())
		return a, nil
	case homeMsg:
		a.home, a.homeLoaded = reviewapp.Home(msg), true
		a.homeCursor = min(a.homeCursor, max(len(a.home.History)-1, 0))
		return a, nil
	case doctorMsg:
		a.doctor, a.checking = []reviewapp.Section(msg), false
		return a, nil
	case execMsg:
		if msg.err != nil {
			a.status = "the command failed: " + msg.err.Error()
		}
		return a, a.loadHome()
	case runMsg:
		return a, a.runEvents(msg)
	case tickMsg:
		if a.run == nil {
			return a, nil
		}
		a.frame++
		return a, tick()
	case sourceMsg:
		a.findings.source[msg.key] = sourceLines{lines: msg.lines, err: msg.err}
		return a, nil
	case tea.PasteMsg:
		if a.current == screenStart && a.editingNote {
			a.addToNote(msg.Content)
		}
		return a, nil
	case tea.KeyPressMsg:
		if a.current == screenStart && a.editingNote {
			a.noteKey(msg)
			return a, nil
		}
		return a, a.key(msg.String())
	}
	return a, nil
}

// key handles a key press on the current screen.
func (a *app) key(pressed string) tea.Cmd {
	a.status = ""
	if pressed == "ctrl+c" && a.current != screenReview {
		return tea.Quit
	}
	switch a.current {
	case screenHome:
		return a.homeKey(pressed)
	case screenStart:
		return a.startKey(pressed)
	case screenReview:
		return a.reviewKey(pressed)
	case screenFindings:
		return a.findingsKey(pressed)
	case screenDoctor:
		return a.doctorKey(pressed)
	}
	return nil
}

func (a *app) View() tea.View {
	var content string
	switch a.current {
	case screenStart:
		content = a.startView()
	case screenReview:
		content = a.reviewView()
	case screenFindings:
		content = a.findingsView()
	case screenDoctor:
		content = a.doctorView()
	default:
		content = a.homeView()
	}
	view := tea.NewView(content)
	view.AltScreen = true
	view.WindowTitle = "Open Trestle"
	return view
}

func tick() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(at time.Time) tea.Msg { return tickMsg(at) })
}

// watch waits for the run's next events, or its end.
func (a *app) watch(run *reviewapp.Run, from int) tea.Cmd {
	return func() tea.Msg {
		for {
			events, changed := run.Events(from)
			select {
			case <-run.Done():
				events, _ = run.Events(from)
				return runMsg{events: events, done: true, result: run.Result()}
			default:
			}
			if len(events) > 0 {
				return runMsg{events: events}
			}
			select {
			case <-changed:
			case <-a.ctx.Done():
				return nil
			}
		}
	}
}

// runEvents adds a review's events; at its end it opens the findings, or
// says why no review ran.
func (a *app) runEvents(msg runMsg) tea.Cmd {
	if a.run == nil {
		return nil
	}
	a.events = append(a.events, msg.events...)
	if !msg.done {
		return a.watch(a.run, len(a.events))
	}
	a.run, a.confirmStop = nil, false
	if msg.result.Review == nil {
		a.problem, a.hint = msg.result.Problem, msg.result.Hint
		if a.problem == "" {
			a.problem = "The review did not run."
		}
		if a.current == screenReview {
			a.current = screenHome
		}
		return a.loadHome()
	}
	// A review that ends while another screen shows does not take the
	// screen away; the footer says it finished.
	watching := a.current == screenReview
	previous := a.current
	a.openFindings(*msg.result.Review)
	if !watching {
		a.current, a.status = previous, "the review finished: press f for its findings"
	}
	return tea.Batch(a.loadHome(), a.loadSource())
}
