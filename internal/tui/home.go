package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

// homeRowsHidden are status rows the home screen shows elsewhere: the
// repository in the header and the last review in the history.
var homeRowsHidden = []string{"Repository", "Last run"}

func (a *app) homeKey(pressed string) tea.Cmd {
	switch pressed {
	case "q", "esc":
		return a.quit()
	case "r":
		if a.run != nil {
			a.current = screenReview
			return nil
		}
		if !a.home.Ready {
			a.status = "set up this repository first: press s"
			return nil
		}
		a.checks, a.modelChecks = a.defaultChecks(), false
		a.current = screenStart
	case "f":
		if record, ok := a.lastReview(); ok {
			a.openFindings(record)
			return a.loadSource()
		}
		a.status = "no review yet: press r"
	case "s":
		return a.runCommand("init")
	case "k":
		return a.runCommand("keys")
	case "u":
		return a.runCommand("usage")
	case "U":
		if a.updateAvailable() {
			return a.runCommand("update")
		}
	case "d":
		a.current, a.checking = screenDoctor, true
		return a.loadDoctor()
	case "up":
		a.homeCursor = max(a.homeCursor-1, 0)
	case "down":
		a.homeCursor = min(a.homeCursor+1, max(len(a.home.History)-1, 0))
	case "enter":
		if a.homeCursor < len(a.home.History) {
			a.openFindings(a.home.History[a.homeCursor])
			return a.loadSource()
		}
	}
	return nil
}

// lastReview is the review f opens: this session's last one until the history
// has it, and then the newest of the history.
func (a *app) lastReview() (reviewapp.Record, bool) {
	if a.latest != nil && !slices.ContainsFunc(a.home.History, func(record reviewapp.Record) bool { return record.ID == a.latest.ID }) {
		return *a.latest, true
	}
	if len(a.home.History) > 0 {
		return a.home.History[0], true
	}
	return reviewapp.Record{}, false
}

// updateAvailable reports a newer release, as the Update row says.
func (a *app) updateAvailable() bool {
	return slices.ContainsFunc(a.home.Rows, func(row reviewapp.Row) bool { return row.Label == "Update" })
}

// defaultChecks is the saved answer for the repository checks, or skip when
// there is none: the screen before a review asks.
func (a *app) defaultChecks() string {
	if a.home.Checks == "allowed" {
		return "run"
	}
	return "skip"
}

func (a *app) homeView() string {
	detail := a.home.Change
	if !a.homeLoaded {
		detail = "loading"
	}
	header := a.header(a.home.Title, detail)
	keys := []key{{"r", "review"}, {"f", "findings"}, {"s", "setup"}, {"k", "keys"}, {"u", "spending"}, {"d", "doctor"}, {"q", "quit"}}
	status := a.status
	if status == "" && a.run != nil {
		status = "a review is running: press r"
	}
	if !a.homeLoaded {
		return a.screen(header, "", a.footer(keys, status))
	}
	inner := a.width - 2
	var body string
	if inner >= 100 {
		left := (inner - 2) / 2
		body = lipgloss.JoinHorizontal(lipgloss.Top, a.setupPanel(left), "  ", a.historyPanel(inner-left-2))
	} else {
		body = lipgloss.JoinVertical(lipgloss.Left, a.setupPanel(inner), a.historyPanel(inner))
	}
	if a.problem != "" {
		body = a.problemPanel(inner) + "\n" + body
	}
	return a.screen(header, indent(body, 1), a.footer(keys, status))
}

func (a *app) problemPanel(width int) string {
	lines := []string{a.theme.bold(a.theme.high).Render("The last review did not run")}
	for _, line := range wrap(a.problem, width-4) {
		lines = append(lines, a.theme.fg(a.theme.text).Render(line))
	}
	for _, next := range strings.Split(a.hint, "\n") {
		if next != "" {
			lines = append(lines, a.theme.fg(a.theme.muted).Render("→ "+next))
		}
	}
	return a.theme.panel(width).BorderForeground(a.theme.high).Render(strings.Join(lines, "\n"))
}

func (a *app) setupPanel(width int) string {
	title := "Setup"
	if !a.home.Ready {
		title = "Setup needed"
	}
	lines := []string{a.theme.fg(a.theme.muted).Render(title)}
	labelWidth := 10
	for _, row := range a.home.Rows {
		if slices.Contains(homeRowsHidden, row.Label) {
			continue
		}
		name := row.Label
		if name == "Setup" && a.home.Ready {
			name = "Folder"
		}
		label := a.theme.fg(a.theme.muted).Render(pad(name, labelWidth))
		value := wrap(row.Value, width-labelWidth-8)
		lines = append(lines, label+" "+a.theme.state(row.State)+" "+a.theme.fg(a.theme.text).Render(value[0]))
		for _, more := range value[1:] {
			lines = append(lines, strings.Repeat(" ", labelWidth+3)+a.theme.fg(a.theme.text).Render(more))
		}
		// A command keeps its whole line, under the row, so it can be
		// copied in one piece.
		for _, next := range row.Next {
			for index, part := range wrap("→ "+next, width-6) {
				if index > 0 {
					part = "  " + part
				}
				lines = append(lines, "  "+a.theme.fg(a.theme.accent).Render(part))
			}
		}
	}
	lines = append(lines, "", a.theme.fg(a.theme.muted).Render("Do"))
	actions := []key{{"r", "Review this branch"}, {"f", "Findings of the last review"}, {"s", "Setup"}, {"k", "API keys"}, {"u", "Spending and limits"}, {"d", "Doctor"}}
	if !a.home.Ready {
		actions = []key{{"s", "Set up this repository"}, {"d", "Doctor"}}
	}
	if a.updateAvailable() {
		actions = append(actions, key{"U", "Update Open Trestle"})
	}
	for _, action := range actions {
		lines = append(lines, a.theme.bold(a.theme.accent).Render(action.key)+"  "+a.theme.fg(a.theme.text).Render(action.action))
	}
	return a.theme.panel(width).Render(strings.Join(lines, "\n"))
}

func (a *app) historyPanel(width int) string {
	lines := []string{a.bar2(a.theme.fg(a.theme.muted).Render("Recent reviews"), a.theme.fg(a.theme.muted).Render("enter opens"), width-4)}
	if len(a.home.History) == 0 {
		lines = append(lines, "", a.theme.fg(a.theme.muted).Render("No review yet. Press r to review this branch."))
	}
	for index, record := range a.home.History {
		if index >= max(a.height-8, 3) {
			lines = append(lines, a.theme.fg(a.theme.muted).Render(fmt.Sprintf("and %d more", len(a.home.History)-index)))
			break
		}
		review := record.Review
		when := pad(recordedWhen(record.RecordedAt), 14)
		change := pad(short(review.Base)+" → "+short(review.Head), 20)
		text, color := reviewOutcome(review, a.theme)
		line := a.theme.fg(a.theme.muted).Render(when) + a.theme.fg(a.theme.text).Render(change) + a.theme.fg(color).Render(pad(text, 16)) + a.theme.fg(a.theme.muted).Render(cost(review))
		if index == a.homeCursor {
			line = lipgloss.NewStyle().Background(a.theme.selected).Render(pad(line, width-4))
		}
		lines = append(lines, line)
	}
	return a.theme.panel(width).Render(strings.Join(lines, "\n"))
}

// bar2 puts left and right on one line of width cells.
func (a *app) bar2(left, right string, width int) string {
	if gap := width - lipgloss.Width(left) - lipgloss.Width(right); gap > 0 {
		return left + strings.Repeat(" ", gap) + right
	}
	return left
}

// reviewOutcome words a review's result in a few words.
func reviewOutcome(review reviewapp.Review, t theme) (string, colorValue) {
	switch {
	case review.Status == "findings" && review.CI == "blocked":
		return fmt.Sprintf("%d confirmed", len(review.Findings)), t.high
	case review.Status == "findings":
		return fmt.Sprintf("%d advisory", len(review.Findings)), t.warn
	case review.Status == "no_candidates" && len(review.Regressions) > 0:
		return fmt.Sprintf("%d regressions", len(review.Regressions)), t.high
	case review.Status == "no_candidates":
		return "nothing found", t.ok
	}
	return strings.ReplaceAll(review.Status, "_", " "), t.muted
}

func recordedWhen(at time.Time) string {
	local := at.Local()
	now := time.Now()
	if local.Year() == now.Year() && local.YearDay() == now.YearDay() {
		return "today " + local.Format("15:04")
	}
	return local.Format("Jan 2 15:04")
}

func short(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}

func cost(review reviewapp.Review) string {
	if !review.CostKnown {
		return ""
	}
	return fmt.Sprintf("$%.2f", float64(review.CostMicroUSD)/1e6)
}

// indent shifts every line of text right by n spaces.
func indent(text string, n int) string {
	prefix := strings.Repeat(" ", n)
	return prefix + strings.ReplaceAll(text, "\n", "\n"+prefix)
}
