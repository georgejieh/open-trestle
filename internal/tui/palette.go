package tui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

// homeCommand is an action of a screen with a commands list: the key that
// runs it, its name in the list, and the states in which the list offers it.
// The home runs a key and the list runs a row through the same run; a row
// without a run is its key pressed.
type homeCommand struct {
	key, name string
	offered   func(*app) bool
	run       func(*app) tea.Cmd
}

// homeCommands are the actions of the home screen, in the order of the list.
var homeCommands = []homeCommand{
	{"r", "Review this branch", (*app).isSetUp, (*app).homeReview},
	{"f", "Open the findings of the last review", (*app).isSetUp, (*app).homeFindings},
	{"s", "Set up or check this repository", nil, (*app).homeSetup},
	{"k", "Manage API keys", (*app).isSetUp, (*app).homeKeys},
	{"u", "Show spending and limits", (*app).isSetUp, (*app).homeSpending},
	{"d", "Run the doctor checks", nil, (*app).homeDoctor},
	{"U", "Update Open Trestle", (*app).hasUpdate, (*app).homeUpdate},
	{"?", "Show the keys of this screen", nil, (*app).homeHelp},
	{"q", "Quit", nil, (*app).quit},
}

// findingsCommands are the actions of the findings screen, in the order of
// the list.
var findingsCommands = []homeCommand{
	{"a", "Discuss the finding with the checker", (*app).hasFinding, nil},
	{"o", "Open the file in your editor", (*app).hasFinding, nil},
	{"c", "Copy the suggested fix", (*app).hasFinding, nil},
	{"b", "Copy the finding as a brief for a coding agent", (*app).hasFinding, nil},
	{"B", "Copy the whole review as a brief", (*app).hasReview, nil},
	{"i", "Ignore the finding in later reviews, or reopen it", (*app).hasFinding, nil},
	{"t", "Show or hide the model-written test", (*app).hasFinding, nil},
	{"v", "List standard, serious or all findings", (*app).hasReview, nil},
	{"?", "Show the keys of this screen", nil, nil},
	{"esc", "Go back", nil, nil},
}

func (a *app) hasFinding() bool {
	_, ok := a.selected()
	return ok
}

func (a *app) hasReview() bool { return a.findings.review != nil }

// screenCommands are the commands the list of the current screen offers.
func (a *app) screenCommands() []homeCommand {
	if a.current == screenFindings {
		return findingsCommands
	}
	return homeCommands
}

// paletteState is the commands list of the home or the findings screen:
// whether it shows, what has been typed to filter it, and the selected row.
type paletteState struct {
	open   bool
	filter string
	cursor int
}

// needsSetup reports a repository that is not set up, which the home offers
// only to set up and check.
func (a *app) needsSetup() bool { return a.homeLoaded && !a.home.Ready }

func (a *app) isSetUp() bool { return !a.needsSetup() }

func (a *app) hasUpdate() bool { return a.isSetUp() && a.updateAvailable() }

func (a *app) homeReview() tea.Cmd {
	if a.run != nil {
		a.current = screenReview
		return nil
	}
	if !a.home.Ready {
		a.status = "set up this repository first: press s"
		return nil
	}
	a.checks, a.modelChecks, a.kindCursor = a.defaultChecks(), false, 0
	a.current = screenStart
	return nil
}

func (a *app) homeFindings() tea.Cmd {
	if record, ok := a.lastReview(); ok {
		a.openFindings(record)
		return a.loadSource()
	}
	a.status = "no review yet: press r"
	return nil
}

func (a *app) homeSetup() tea.Cmd { return a.runCommand("init") }

func (a *app) homeKeys() tea.Cmd { return a.runCommand("keys") }

func (a *app) homeSpending() tea.Cmd { return a.runCommand("usage") }

func (a *app) homeUpdate() tea.Cmd {
	if a.updateAvailable() {
		return a.runCommand("update")
	}
	return nil
}

func (a *app) homeDoctor() tea.Cmd {
	a.current, a.checking = screenDoctor, true
	return a.loadDoctor()
}

func (a *app) homeHelp() tea.Cmd {
	a.helping = true
	return nil
}

// paletteItems are the commands the list shows: those the home offers in its
// state whose name contains the filter.
func (a *app) paletteItems() []homeCommand {
	filter := strings.ToLower(a.palette.filter)
	var items []homeCommand
	for _, command := range a.screenCommands() {
		if (command.offered == nil || command.offered(a)) && strings.Contains(strings.ToLower(command.name), filter) {
			items = append(items, command)
		}
	}
	return items
}

// paletteRow is the selected row, kept within the items.
func (a *app) paletteRow(items []homeCommand) int {
	return min(a.palette.cursor, max(len(items)-1, 0))
}

// paletteKey handles a key while the commands list shows.
func (a *app) paletteKey(pressed string) tea.Cmd {
	items := a.paletteItems()
	switch pressed {
	case "esc":
		a.palette = paletteState{}
	case "up":
		a.palette.cursor = max(a.paletteRow(items)-1, 0)
	case "down":
		a.palette.cursor = min(a.paletteRow(items)+1, max(len(items)-1, 0))
	case "backspace":
		if _, size := utf8.DecodeLastRuneInString(a.palette.filter); size > 0 {
			a.palette.filter, a.palette.cursor = a.palette.filter[:len(a.palette.filter)-size], 0
		}
	case "enter":
		row := a.paletteRow(items)
		a.palette = paletteState{}
		switch {
		case row >= len(items):
		case items[row].run == nil:
			return a.key(items[row].key)
		default:
			return items[row].run(a)
		}
	case "space":
		a.typeFilter(" ")
	default:
		if utf8.RuneCountInString(pressed) == 1 {
			a.typeFilter(pressed)
		}
	}
	return nil
}

// maxFilterBytes is the longest filter the list takes.
const maxFilterBytes = 64

// typeFilter adds a typed character to the filter.
func (a *app) typeFilter(text string) {
	if character, _ := utf8.DecodeRuneInString(text); unicode.IsPrint(character) && len(a.palette.filter)+len(text) <= maxFilterBytes {
		a.palette.filter += text
		a.palette.cursor = 0
	}
}

func (a *app) paletteView() string {
	items := a.paletteItems()
	selected := a.paletteRow(items)
	width := min(a.inner(), 60)
	room := width - 4
	filter := a.theme.bold(a.theme.accent).Render("/ ")
	if a.palette.filter == "" {
		filter += a.muted("type to filter")
	} else {
		filter += a.plain(truncateLeft(a.palette.filter, room-3)) + a.theme.fg(a.theme.accent).Render("▏")
	}
	lines := []string{filter, ""}
	if len(items) == 0 {
		lines = append(lines, a.muted("Nothing matches."))
	}
	size := max(a.rows()-4, 1)
	start := window(len(items), size, selected)
	for index := start; index < min(start+size, len(items)); index++ {
		lines = append(lines, a.row(index == selected, room, span{pad(items[index].key, 3), a.theme.accent, true}, span{items[index].name, a.theme.text, false}))
	}
	body := a.box("Commands", "", lines, width, min(len(lines)+2, a.rows()), true)
	return a.screen(a.header("Commands", ""), body, a.footer([]key{{"↑ ↓", "choose"}, {"enter", "run"}, {"esc", "close"}}, a.status))
}
