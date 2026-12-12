package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/georgejieh/da-yu/internal/reviewapp"
)

type screenID int

const (
	screenHome screenID = iota
	screenStart
	screenReview
	screenFindings
	screenDoctor
	screenChat
)

// app is the whole terminal app. One screen shows at a time; a review keeps
// running while another screen shows.
type app struct {
	ctx     context.Context
	backend Backend
	theme   theme
	// dark and basic are what the terminal said of its background and of its
	// colors; the theme follows them.
	dark, basic bool
	now         func() time.Time
	width       int
	height      int
	current     screenID
	// helping is set while the keys of the current screen show.
	helping bool
	// status is a short message on the right of the footer, such as the
	// result of copying a fix.
	status string

	home       reviewapp.Home
	homeLoaded bool
	homeCursor int
	// palette is the commands list of the home screen.
	palette paletteState

	// The screen before a review: whether it runs the repository checks
	// ("run" or "skip") and the model-written checks.
	checks      string
	modelChecks bool
	// kindCursor is the selected row of the kinds of review, and base and
	// head are the commits of a review of two commits.
	kindCursor int
	base, head textBox
	// note is the reviewer's note for both models.
	note textBox
	// editing is the note, base or head while keys type into it.
	editing *textBox

	run         *reviewapp.Run
	events      []reviewapp.Event
	started     time.Time
	frame       int
	ticking     bool
	confirmStop bool
	// confirmQuit is set once quitting was asked for while a review or a
	// turn runs, and quitting once both are being stopped to quit.
	confirmQuit, quitting bool
	// problem says why the last review did not run.
	problem, hint string

	// latest is the last review of this session that ran.
	latest   *reviewapp.Record
	findings findingsView
	// chats holds the discussions opened so far, chat is the one shown, and
	// turn is the message the checker is answering, if any.
	chats map[chatKey]*chat
	chat  *chat
	turn  *pendingTurn
	// shiftEnter is set when the terminal tells Shift+Enter from Enter.
	shiftEnter bool
	// caret is where typing goes on the screen, set while a text box shows.
	caret *tea.Position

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
	return &app{ctx: ctx, backend: backend, dark: true, theme: newTheme(true, false), now: time.Now, width: 100, height: 30, note: textBox{limit: maxNoteBytes}, base: textBox{limit: maxCommitBytes}, head: textBox{limit: maxCommitBytes}, findings: findingsView{source: map[string]sourceLines{}}, chats: map[chatKey]*chat{}}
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
		a.dark = msg.IsDark()
		a.theme = newTheme(a.dark, a.basic)
		return a, nil
	case tea.ColorProfileMsg:
		a.basic = msg.Profile.String() == "ANSI"
		a.theme = newTheme(a.dark, a.basic)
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
		a.ticking = false
		a.frame++
		return a, a.tick()
	case discussMsg:
		return a, a.turnEnded(msg)
	case tea.KeyboardEnhancementsMsg:
		a.shiftEnter = msg.SupportsKeyDisambiguation()
		return a, nil
	case sourceMsg:
		a.findings.source[msg.key] = sourceLines{lines: msg.lines, err: msg.err}
		return a, nil
	case briefMsg:
		return a, a.briefCopied(msg)
	case ignoreMsg:
		return a, a.ignoreEnded(msg)
	case learnMsg:
		a.learnSaved(msg)
		return a, nil
	case tea.PasteMsg:
		if a.current == screenStart && a.editing != nil {
			a.addText(msg.Content)
		}
		if a.current == screenFindings && a.findings.ignoring {
			a.addReason(msg.Content)
		}
		switch {
		case a.current != screenChat || a.turn != nil && a.turn.chat == a.chat:
		case a.chat.learn != nil:
			a.addToLearn(msg.Content)
		default:
			a.addToMessage(msg.Content)
		}
		return a, nil
	case tea.KeyPressMsg:
		if a.small() {
			if pressed := msg.String(); pressed == "q" || pressed == "ctrl+c" {
				return a, a.quit()
			}
			return a, nil
		}
		if a.current == screenChat {
			return a, a.chatKey(msg)
		}
		if a.current == screenStart && a.editing != nil {
			return a, a.editKey(msg)
		}
		if a.current == screenFindings && a.findings.ignoring {
			return a, a.reasonKey(msg)
		}
		return a, a.key(msg.String())
	}
	return a, nil
}

// key handles a key press on the current screen.
func (a *app) key(pressed string) tea.Cmd {
	a.status = ""
	if pressed == "ctrl+c" && a.current != screenReview {
		return a.quit()
	}
	if pressed != "q" && pressed != "ctrl+c" {
		a.confirmQuit = false
	}
	if a.helping {
		a.helping = false
		return nil
	}
	if pressed == "?" && !a.confirmStop && !a.palette.open {
		a.helping = true
		return nil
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

// quit ends the app. While a review or a turn runs it asks first, then stops
// it and waits for its end; asking again quits at once.
func (a *app) quit() tea.Cmd {
	switch {
	case a.run == nil && a.turn == nil || a.quitting:
		return tea.Quit
	case !a.confirmQuit:
		a.confirmQuit = true
		a.status = "a review is running: press again to stop it and quit"
		if a.run == nil {
			a.status = "the checker is answering: press again to stop it and quit"
		}
		return nil
	}
	a.quitting = true
	a.status = "stopping, then quitting"
	if a.run != nil {
		a.run.Cancel()
	}
	a.stopTurn()
	return nil
}

func (a *app) View() tea.View {
	var content string
	a.caret = nil
	switch {
	case a.small():
		content = a.tooSmall()
	case a.helping:
		content = a.helpView()
	default:
		content = a.screenView()
	}
	view := tea.NewView(content)
	view.AltScreen = true
	view.WindowTitle = "Da Yu"
	if a.caret != nil {
		view.Cursor = tea.NewCursor(a.caret.X, a.caret.Y)
	}
	return view
}

// small reports a terminal below the smallest size the screens fit.
func (a *app) small() bool { return a.width < minWidth || a.height < minHeight }

func (a *app) screenView() string {
	switch a.current {
	case screenStart:
		return a.startView()
	case screenReview:
		return a.reviewView()
	case screenFindings:
		return a.findingsView()
	case screenDoctor:
		return a.doctorView()
	case screenChat:
		return a.chatView()
	}
	return a.homeView()
}

// tick redraws the spinner while a review or a turn runs.
func (a *app) tick() tea.Cmd {
	if a.ticking || a.run == nil && a.turn == nil {
		return nil
	}
	a.ticking = true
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
	if a.quitting && a.turn == nil {
		return tea.Quit
	}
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
	a.latest = &reviewapp.Record{ID: msg.result.RecordID, Review: *msg.result.Review}
	// A review that ends while another screen shows does not take the
	// screen away; the footer says it finished.
	if a.current != screenReview {
		a.status = "the review finished: press f for its findings"
		if a.current != screenHome {
			a.status = "the review finished: its findings are on the home screen (f)"
		}
		return a.loadHome()
	}
	a.openFindings(*a.latest)
	return tea.Batch(a.loadHome(), a.loadSource())
}
