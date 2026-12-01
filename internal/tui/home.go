package tui

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/georgejieh/open-trestle/internal/brand"
	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

// homeRowsHidden are status rows the home screen shows elsewhere: the
// repository in the header, the spending in its own box and the last review
// in the history.
var homeRowsHidden = []string{"Repository", "Spending", "Last run"}

// homeKey runs a key of the home screen, or of the commands list while it shows.
func (a *app) homeKey(pressed string) tea.Cmd {
	if a.palette.open {
		return a.paletteKey(pressed)
	}
	if pressed == "/" {
		a.palette = paletteState{open: true}
		return nil
	}
	if index := slices.IndexFunc(homeCommands, func(command homeCommand) bool { return command.key == pressed }); index >= 0 {
		return homeCommands[index].run(a)
	}
	switch pressed {
	case "esc":
		a.problem, a.hint = "", ""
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
	if a.palette.open {
		return a.paletteView()
	}
	title, detail := a.home.Title, a.home.Change
	if !a.homeLoaded {
		title, detail = "", "reading this repository"
	}
	keys := []key{{"r", "review"}, {"f", "findings"}, {"s", "setup"}, {"d", "doctor"}, {"/", "commands"}, {"?", "help"}, {"q", "quit"}}
	if a.updateAvailable() {
		keys = slices.Insert(keys, 5, key{"U", "update"})
	}
	if a.needsSetup() {
		keys = []key{{"s", "set up"}, {"d", "doctor"}, {"/", "commands"}, {"?", "help"}, {"q", "quit"}}
	}
	status := a.status
	if status == "" && a.run != nil {
		status = a.theme.fg(a.theme.run).Render("a review is running: press r")
	}
	var body []string
	height := a.rows()
	if a.problem != "" {
		problem := a.problemBox()
		body = append(body, problem)
		height -= lipgloss.Height(problem)
	}
	if a.inner() >= wideColumns {
		left := a.setupWidth()
		spent := a.spendingHeight(left, max(height/3, height-len(a.setupLines(left-4))-2))
		side := a.setupBox(left, height-spent)
		if spent > 0 {
			side += "\n" + a.spendingBox(left, spent)
		}
		body = append(body, columns(side, a.historyBox(a.inner()-left-1, height)))
	} else {
		// The history keeps room for a few reviews; the setup takes what it
		// needs of the rest.
		spent := a.spendingHeight(a.inner(), height/3)
		setup := min(len(a.setupLines(a.inner()-4))+2, height-spent-5)
		body = append(body, a.setupBox(a.inner(), setup))
		if spent > 0 {
			body = append(body, a.spendingBox(a.inner(), spent))
		}
		body = append(body, a.historyBox(a.inner(), height-spent-setup))
	}
	return a.screen(a.header(title, detail), strings.Join(body, "\n"), a.footer(keys, status))
}

// The columns of a recent review.
const (
	whenWidth    = 13
	changeWidth  = 18
	outcomeWidth = 15
	costWidth    = 7
	historyWidth = 2 + whenWidth + changeWidth + outcomeWidth + costWidth
)

// setupWidth is the width of the setup beside the reviews: enough for its
// commands to stay on one line each, so that they can be copied, while the
// reviews keep their room.
func (a *app) setupWidth() int {
	width := max(a.inner()*2/5, 40)
	for _, row := range a.home.Rows {
		for _, next := range row.Next {
			width = max(width, lipgloss.Width(next)+8)
		}
	}
	room := a.inner() - historyWidth - 5
	if room < width {
		room += changeWidth
	}
	return min(width, room)
}

// problemBox says why the last review did not run, in at most a third of the
// screen.
func (a *app) problemBox() string {
	width := a.inner() - 4
	var lines []string
	for _, line := range wrap(a.problem, width) {
		lines = append(lines, a.plain(line))
	}
	var commands []string
	for _, next := range strings.Split(a.hint, "\n") {
		if next != "" {
			commands = append(commands, a.command(next, 0, width)...)
		}
	}
	room := max(a.rows()/3-2, 2)
	if over := len(lines) + len(commands) - room; over > 0 {
		lines = lines[:max(len(lines)-over, 1)]
	}
	lines = append(lines, commands...)
	return a.box("✗ The last review did not run", "esc closes this", lines, a.inner(), min(len(lines), room)+2, true)
}

// setupLines are the setup rows, with the command that fixes a row beneath
// it.
func (a *app) setupLines(width int) []string {
	if !a.homeLoaded {
		return []string{a.muted("Reading the setup…")}
	}
	labelWidth := 8
	for _, row := range a.home.Rows {
		if !slices.Contains(homeRowsHidden, row.Label) {
			labelWidth = max(labelWidth, min(lipgloss.Width(row.Label), 14))
		}
	}
	var lines []string
	for _, row := range a.home.Rows {
		if slices.Contains(homeRowsHidden, row.Label) {
			continue
		}
		name := row.Label
		if name == "Setup" && a.home.Ready {
			name = "Folder"
		}
		mark := ""
		if row.State == "attention" || row.State == "fail" {
			mark = a.theme.state(row.State)
		}
		lines = append(lines, a.field(mark, name, row.Value, labelWidth, width)...)
		for _, next := range row.Next {
			lines = append(lines, a.command(next, 2, width)...)
		}
	}
	if !a.home.Ready {
		lines = append(lines, "", a.theme.bold(a.theme.accent).Render("s")+"  "+a.plain("Set up this repository"), a.theme.bold(a.theme.accent).Render("d")+"  "+a.plain("Check what is missing"))
	}
	return lines
}

func (a *app) setupBox(width, height int) string {
	title := "Setup"
	if a.homeLoaded && !a.home.Ready {
		title = "Setup needed"
	}
	lines := a.setupLines(width - 4)
	note := ""
	if hidden := len(lines) - (height - 2); hidden > 0 {
		note = "more: press d"
	}
	return a.box(title, note, lines, width, height, false)
}

// spendingHeight is the height of the spending box: what it needs of height,
// or none without a key that costs money.
func (a *app) spendingHeight(width, height int) int {
	if len(a.home.Spending) == 0 {
		return 0
	}
	return min(len(a.spendingLines(width-4, height-2))+2, height)
}

// spendingLines are the spending of each key: what is spent of its limit, how
// it stands, and the command that sets a limit. The commands are left out
// when they do not fit in size lines.
func (a *app) spendingLines(width, size int) []string {
	lines := a.keyLines(width, true)
	if len(lines) > size {
		lines = a.keyLines(width, false)
	}
	return lines
}

func (a *app) keyLines(width int, full bool) []string {
	var lines []string
	for index, key := range a.home.Spending {
		if index > 0 && full {
			lines = append(lines, "")
		}
		amount, color := key.Spent, a.theme.accent
		if key.Limit != "" {
			amount += " of " + key.Limit
		}
		if key.Period != "" && !a.spentMonthly() {
			amount += " this " + key.Period
		}
		label := a.muted(truncate(key.Label, width))
		if room := width - lipgloss.Width(amount) - 2; lipgloss.Width(key.Label) <= room {
			lines = append(lines, pad(label, room+2)+a.plain(amount))
		} else {
			lines = append(lines, label)
			if amount != "" {
				lines = append(lines, a.plain(amount))
			}
		}
		state := "no limit set"
		switch {
		case key.Problem != "":
			state = key.Problem
		case key.State == "fail" && key.Percent > 100:
			state, color = "over the limit: no review starts", a.theme.high
		case key.State == "fail":
			state, color = "at the limit: no review starts", a.theme.high
		case key.State == "attention":
			state, color = "past an alert ("+key.Alerts+")", a.theme.warn
		case key.Limit != "":
			state = "alerts at " + key.Alerts
		}
		meter := ""
		if key.Limit != "" {
			cells := min(max(width/3, 10), 30)
			filled := int(min(key.Percent, 100)) * cells / 100
			meter = a.theme.fg(color).Render(strings.Repeat("█", filled)) + a.theme.fg(a.theme.border).Render(strings.Repeat("░", cells-filled)) + "  " + a.plain(fmt.Sprintf("%d%%", key.Percent)) + "  "
		}
		mark := ""
		if key.State == "attention" || key.State == "fail" {
			mark = a.theme.state(key.State) + " "
		}
		if lipgloss.Width(meter+mark+state) <= width {
			lines = append(lines, meter+mark+a.muted(state))
		} else {
			if meter != "" {
				lines = append(lines, meter)
			}
			for _, line := range wrap(state, width-lipgloss.Width(mark)) {
				lines = append(lines, mark+a.muted(line))
				mark = pad("", lipgloss.Width(mark))
			}
		}
		if key.Unreported > 0 {
			lines = append(lines, a.paragraph(unreported(key.Unreported), a.theme.muted, width)...)
		}
		if full {
			lines = append(lines, a.command(key.Next, 0, width)...)
		}
	}
	return lines
}

// unreported says how many reviews count at their reservation.
func unreported(count int) string {
	if count == 1 {
		return "1 review counts at its reserved cost: its usage was not reported"
	}
	return fmt.Sprintf("%d reviews count at their reserved cost: their usage was not reported", count)
}

// spentMonthly reports that every key's spending is this month's.
func (a *app) spentMonthly() bool {
	return !slices.ContainsFunc(a.home.Spending, func(key reviewapp.KeySpending) bool { return key.Period != "month" })
}

func (a *app) spendingBox(width, height int) string {
	title := "Spending"
	if a.spentMonthly() {
		title = "Spending this month"
	}
	lines := a.spendingLines(width-4, height-2)
	note := ""
	switch {
	case len(lines) > height-2:
		note = "more: press u"
	case a.home.Spending[0].Problem == "":
		note = "an upper-bound estimate, not a bill"
	}
	return a.box(title, note, lines, width, height, false)
}

func (a *app) historyBox(width, height int) string {
	room := width - 4
	history := a.home.History
	if len(history) == 0 {
		text := "No review yet. Press r to review this branch."
		switch {
		case !a.homeLoaded:
			text = "Reading the reviews…"
		case !a.home.Ready:
			text = "Reviews show here once this repository is set up."
		}
		lines := a.paragraph(text, a.theme.muted, room)
		return a.box("Recent reviews", "", append(lines, a.mark(room, height-2-len(lines))...), width, height, false)
	}
	size := max(height-2, 1)
	start := window(len(history), size, a.homeCursor)
	var lines []string
	for index := start; index < min(start+size, len(history)); index++ {
		review := history[index].Review
		text, color := reviewOutcome(review, a.theme)
		spans := []span{{pad(a.recordedWhen(history[index].RecordedAt), whenWidth), a.theme.muted, false}}
		if room >= historyWidth {
			spans = append(spans, span{pad(short(review.Base)+" → "+short(review.Head), changeWidth), a.theme.text, false})
		}
		spans = append(spans, span{pad(text, outcomeWidth), color, false}, span{fmt.Sprintf("%*s", costWidth, cost(review)), a.theme.muted, false})
		lines = append(lines, a.row(index == a.homeCursor, room, spans...))
	}
	note := ""
	if len(history) > size {
		note = fmt.Sprintf("%d of %d", a.homeCursor+1, len(history))
	}
	return a.box("Recent reviews", note, lines, width, height, true)
}

// mark is the product's mark centered in width cells and the middle of
// height lines below other text, or nothing when it does not fit with a
// blank line above it. The span is in the accent, the left pier in the text
// color and the right pier in the color of work in progress.
func (a *app) mark(width, height int) []string {
	if width < brand.Width || height < len(brand.Mark)+1 {
		return nil
	}
	tones := map[brand.Part]color.Color{brand.Span: a.theme.accent, brand.LeftPier: a.theme.text, brand.RightPier: a.theme.run}
	lines := make([]string, max((height-len(brand.Mark))/2, 1))
	for _, line := range brand.Lines(false, func(part brand.Part, text string) string { return a.theme.fg(tones[part]).Render(text) }) {
		lines = append(lines, strings.Repeat(" ", (width-brand.Width)/2)+line)
	}
	return lines
}

// reviewOutcome words a review's result in a few words.
func reviewOutcome(review reviewapp.Review, t theme) (string, color.Color) {
	switch {
	case review.Status == "findings" && review.CI == "blocked":
		return fmt.Sprintf("%d confirmed", len(review.Findings)), t.high
	case review.Status == "findings":
		return fmt.Sprintf("%d advisory", len(review.Findings)), t.warn
	case review.Status == "no_candidates" && len(review.Regressions) > 0:
		if len(review.Regressions) == 1 {
			return "1 regression", t.high
		}
		return fmt.Sprintf("%d regressions", len(review.Regressions)), t.high
	case review.Status == "no_candidates":
		return "nothing found", t.ok
	}
	return strings.ReplaceAll(review.Status, "_", " "), t.muted
}

func (a *app) recordedWhen(at time.Time) string {
	local := at.Local()
	now := a.now()
	if local.Year() == now.Year() && local.YearDay() == now.YearDay() {
		return "today " + local.Format("15:04")
	}
	if local.Year() != now.Year() {
		return local.Format("Jan 2 2006")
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
