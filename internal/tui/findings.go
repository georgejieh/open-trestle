package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

// findingsView is the findings screen: the review, the selected finding,
// and the code read so far, by commit and path.
type findingsView struct {
	review *reviewapp.Review
	// recordID names the review in the history, or is empty when it was not
	// saved; discussions are the ones kept with it.
	recordID    string
	discussions []reviewapp.Discussion
	cursor      int
	// offset is how far the selected finding is scrolled.
	offset   int
	showTest bool
	source   map[string]sourceLines
}

type sourceLines struct {
	lines []string
	err   error
}

type sourceMsg struct {
	key   string
	lines []string
	err   error
}

// sourceContext is how many lines of code show around a finding.
const sourceContext = 3

func (a *app) openFindings(record reviewapp.Record) {
	a.findings.review, a.findings.recordID, a.findings.discussions = &record.Review, record.ID, record.Discussions
	a.findings.cursor, a.findings.offset, a.findings.showTest = 0, 0, false
	a.current = screenFindings
}

func (a *app) selected() (reviewapp.Finding, bool) {
	review := a.findings.review
	if review == nil || a.findings.cursor >= len(review.Findings) {
		return reviewapp.Finding{}, false
	}
	return review.Findings[a.findings.cursor], true
}

// commitOf is the commit a finding's lines belong to.
func commitOf(review *reviewapp.Review, finding reviewapp.Finding) string {
	if finding.Side == "base" {
		return review.Base
	}
	return review.Head
}

// loadSource reads the selected finding's file, once per commit and path.
func (a *app) loadSource() tea.Cmd {
	finding, ok := a.selected()
	if !ok {
		return nil
	}
	commit := commitOf(a.findings.review, finding)
	key := commit + ":" + finding.Path
	if _, seen := a.findings.source[key]; seen || commit == "" || finding.Path == "" {
		return nil
	}
	a.findings.source[key] = sourceLines{}
	return func() tea.Msg {
		lines, err := a.backend.Source(a.ctx, commit, finding.Path)
		return sourceMsg{key: key, lines: lines, err: err}
	}
}

// selectFinding selects the finding at index, or the nearest one.
func (a *app) selectFinding(index int) {
	index = min(index, len(a.findings.review.Findings)-1)
	if index = max(index, 0); index != a.findings.cursor {
		a.findings.cursor, a.findings.offset, a.findings.showTest = index, 0, false
	}
}

func (a *app) findingsKey(pressed string) tea.Cmd {
	switch pressed {
	case "esc", "q":
		a.current = screenHome
		return nil
	case "up", "k":
		a.selectFinding(a.findings.cursor - 1)
	case "down", "j":
		a.selectFinding(a.findings.cursor + 1)
	case "pgdown", "space":
		a.findings.offset += max(a.rows()/2, 1)
	case "pgup":
		a.findings.offset -= max(a.rows()/2, 1)
	case "a":
		a.openChat()
		return nil
	case "t":
		a.findings.showTest = !a.findings.showTest
	case "c":
		if finding, ok := a.selected(); ok && finding.Fix != "" {
			a.status = "fix copied"
			return tea.SetClipboard(finding.Fix)
		}
		a.status = "this finding has no suggested fix"
	case "o":
		finding, ok := a.selected()
		if !ok {
			return nil
		}
		if finding.Side == "base" {
			a.status = "these lines were removed by the change, so there is nothing to open"
			return nil
		}
		command, err := a.backend.Editor(finding.Path, finding.StartLine)
		if err != nil {
			a.status = err.Error()
			return nil
		}
		return tea.ExecProcess(command, func(err error) tea.Msg { return execMsg{err} })
	}
	return a.loadSource()
}

func (a *app) findingsView() string {
	review := a.findings.review
	if review == nil {
		return a.screen(a.header("Findings", ""), "", a.footer([]key{{"esc", "back"}}, a.status))
	}
	verdict, color := reviewOutcome(*review, a.theme)
	title := "Findings"
	if review.Branch != "" {
		title += " · " + review.Branch
	}
	header := a.header(title, a.theme.fg(color).Render(verdict)+a.muted(strings.TrimRight("  "+short(review.Base)+" → "+short(review.Head)+"  "+cost(*review), " ")))
	keys := []key{{"↑↓", "finding"}, {"a", "discuss"}, {"o", "open"}, {"c", "copy fix"}, {"t", "test"}, {"pgdn", "scroll"}, {"?", "help"}, {"esc", "back"}}
	if len(review.Findings) == 0 {
		keys = []key{{"pgdn", "scroll"}, {"?", "help"}, {"esc", "back"}}
	}
	inner, height := a.inner(), a.rows()
	var body string
	if inner >= wideColumns && len(review.Findings) > 0 {
		left := min(max(inner/3, 34), 52)
		// What else the review says has a box of its own when it fits in a
		// third of the screen, and follows the finding otherwise.
		notes := a.reviewNotes(left - 4)
		listHeight := height
		if len(notes) > 0 && len(notes)+2 <= height/3 {
			listHeight -= len(notes) + 2
		}
		list := a.listBox(left, listHeight, 2)
		if listHeight < height {
			list += "\n" + a.box("This review", "", notes, left, height-listHeight, false)
			notes = nil
		} else {
			notes = a.reviewNotes(inner - left - 5)
		}
		body = columns(list, a.detailBox(inner-left-1, height, notes))
	} else {
		listHeight := min(max(len(review.Findings), 2), max(height/3-2, 2)) + 2
		body = a.listBox(inner, listHeight, 1) + "\n" + a.detailBox(inner, height-listHeight, a.reviewNotes(inner-4))
	}
	return a.screen(header, body, a.footer(keys, a.status))
}

// listBox lists the findings by rank, each on one row or on two.
func (a *app) listBox(width, height, each int) string {
	review := a.findings.review
	room := width - 4
	if len(review.Findings) == 0 {
		lines := a.paragraph("No problem was found and confirmed.", a.theme.text, room)
		lines = append(lines, a.paragraph("That does not prove the change correct.", a.theme.muted, room)...)
		return a.box("Findings", "", lines, width, height, false)
	}
	size := max((height-2)/each, 1)
	start := window(len(review.Findings), size, a.findings.cursor)
	var lines []string
	for index := start; index < min(start+size, len(review.Findings)); index++ {
		finding := review.Findings[index]
		selected := index == a.findings.cursor
		severity := span{pad(strings.ToUpper(finding.Severity), 8), a.theme.severity(finding.Severity), true}
		if each == 2 {
			lines = append(lines, a.row(selected, room, severity, span{finding.Title, a.theme.text, false}),
				a.row(selected, room, span{strings.Repeat(" ", 8), a.theme.muted, false}, span{a.findingPlace(finding, room-10), a.theme.muted, false}))
			continue
		}
		title := room - 2 - 8
		place := a.findingPlace(finding, title/2-2)
		lines = append(lines, a.row(selected, room, severity, span{fit(finding.Title, title-lipgloss.Width(place)-2) + "  ", a.theme.text, false}, span{place, a.theme.muted, false}))
	}
	note := ""
	if len(review.Findings) > size {
		note = fmt.Sprintf("%d of %d", a.findings.cursor+1, len(review.Findings))
	}
	return a.box("Findings by rank", note, lines, width, height, true)
}

// reviewNotes is what else the review says, beside its findings.
func (a *app) reviewNotes(width int) []string {
	review := a.findings.review
	var lines []string
	section := func(title string) {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, a.paragraph(title, a.theme.muted, width)...)
	}
	if review.Failure != "" {
		lines = append(lines, a.paragraph("✗ The review did not finish: "+review.Failure, a.theme.high, width)...)
		for _, next := range strings.Split(review.FailureHint, "\n") {
			if next != "" {
				lines = append(lines, a.command(next, 2, width)...)
			}
		}
	}
	for _, unfinished := range review.Unfinished {
		lines = append(lines, a.paragraph("! "+unfinished, a.theme.warn, width)...)
	}
	if review.Omitted > 0 {
		lines = append(lines, a.paragraph(fmt.Sprintf("! %d more findings are not listed.", review.Omitted), a.theme.warn, width)...)
	}
	if len(review.Regressions) > 0 {
		section("Tests that passed on base and fail on head")
		for _, regression := range review.Regressions {
			lines = append(lines, a.theme.fg(a.theme.high).Render("✗ ")+a.plain(truncateLeft(regression.Test, width-2)))
		}
	}
	if review.Note != "" {
		section("Your note")
		lines = append(lines, a.paragraph(review.Note, a.theme.text, width)...)
	}
	return lines
}

// findingPlace is a finding's location in width cells, marked when the finding
// is advisory or its discussion withdrew it. The path gives way.
func (a *app) findingPlace(finding reviewapp.Finding, width int) string {
	mark := ""
	if !finding.Blocking {
		mark = " · advisory"
	}
	if _, withdrawn := a.discussed(finding); withdrawn {
		mark = " · withdrawn"
	}
	place := fmt.Sprintf("%s:%d", finding.Path, finding.StartLine)
	return truncateLeft(place, width-lipgloss.Width(mark)) + mark
}

func location(finding reviewapp.Finding) string {
	where := fmt.Sprintf("%s:%d", finding.Path, finding.StartLine)
	if finding.EndLine > finding.StartLine {
		where += fmt.Sprintf("-%d", finding.EndLine)
	}
	if finding.Side == "base" {
		where += " (removed lines)"
	}
	return where
}

// detailBox is the selected finding, scrolled, with more after it.
func (a *app) detailBox(width, height int, more []string) string {
	lines := a.detailLines(width - 4)
	if len(more) > 0 {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, more...)
	}
	title := "This review"
	if _, ok := a.selected(); ok {
		title = fmt.Sprintf("Finding %d of %d", a.findings.cursor+1, len(a.findings.review.Findings))
	}
	shown, note := scrolled(lines, max(height-2, 1), &a.findings.offset)
	if note != "" {
		note += " · pgup pgdn"
	}
	return a.box(title, note, shown, width, height, false)
}

func (a *app) detailLines(width int) []string {
	finding, ok := a.selected()
	if !ok {
		return nil
	}
	lines := []string{}
	indentBy := lipgloss.Width(finding.Severity) + 2
	for index, line := range wrap(finding.Title, width-indentBy) {
		label := strings.Repeat(" ", indentBy)
		if index == 0 {
			label = a.theme.severityLabel(finding) + "  "
		}
		lines = append(lines, label+a.theme.bold(a.theme.text).Render(line))
	}
	origin := "introduced by this change"
	switch {
	case finding.PreExisting:
		origin = "already there before this change"
	case finding.UnprovenOrigin:
		origin = "on unchanged lines the change may affect"
	}
	meta := []string{strings.TrimSuffix(location(finding)+" · "+finding.Key, " · "), origin}
	if finding.Category != "" {
		meta = append(meta, finding.Category)
	}
	if len(finding.Reviewers) > 0 {
		meta = append(meta, "found by "+strings.Join(finding.Reviewers, ", "))
	}
	if !finding.Blocking {
		meta = append(meta, "advisory")
	}
	lines = append(lines, a.paragraph(strings.Join(meta, " · "), a.theme.muted, width)...)
	lines = append(append(lines, ""), a.paragraph(finding.Claim, a.theme.text, width)...)
	lines = append(append(lines, ""), a.codeLines(finding, width)...)
	if finding.Fix != "" {
		lines = append(lines, "", a.muted("Suggested fix"))
		lines = append(lines, a.paragraph(finding.Fix, a.theme.text, width)...)
	}
	for _, check := range a.findings.review.ModelChecks {
		if check.Finding != finding.Identity {
			continue
		}
		lines = append(lines, "", a.muted("Proof"))
		for index, line := range wrap(check.Path+" ("+strings.Join(check.Tests, ", ")+") "+proofText(check.Status), width-2) {
			mark := "  "
			if index == 0 {
				mark = a.theme.state("ok") + " "
			}
			lines = append(lines, mark+a.plain(line))
		}
		if a.findings.showTest {
			for _, line := range strings.Split(strings.TrimRight(check.Content, "\n"), "\n") {
				lines = append(lines, "  "+a.muted(strings.ReplaceAll(line, "\t", "    ")))
			}
		}
	}
	if turns, withdrawn := a.discussed(finding); turns > 0 {
		text := fmt.Sprintf("Discussed: %d messages", turns)
		if turns == 1 {
			text = "Discussed: 1 message"
		}
		if withdrawn {
			text += ", withdrawn by the latest answer"
		}
		lines = append(lines, "", a.muted(text))
	}
	if a.turn != nil && a.turn.chat.key == (chatKey{a.findings.recordID, finding.Identity}) {
		lines = append(lines, "", a.theme.fg(a.theme.run).Render(spinner[a.frame%len(spinner)])+a.muted(" the checker is answering"))
	}
	if len(finding.AlsoReportedAs) > 0 {
		lines = append(append(lines, ""), a.paragraph("Also reported as: "+strings.Join(finding.AlsoReportedAs, "; "), a.theme.muted, width)...)
	}
	return append(append(lines, ""), a.paragraph("Check the fix against the source before you apply it. Open Trestle never edits your files.", a.theme.muted, width)...)
}

func proofText(status string) string {
	if status == "fails_on_head" {
		return "does not build on base and fails on head"
	}
	return "passes on base and fails on head"
}

// codeLines shows the finding's lines with a few around them.
func (a *app) codeLines(finding reviewapp.Finding, width int) []string {
	source, ok := a.findings.source[commitOf(a.findings.review, finding)+":"+finding.Path]
	switch {
	case !ok || source.lines == nil && source.err == nil:
		return []string{a.muted("Reading the code…")}
	case source.err != nil:
		return a.paragraph("! The code cannot be shown: "+source.err.Error(), a.theme.warn, width)
	}
	first, last := int(finding.StartLine), int(max(finding.EndLine, finding.StartLine))
	start := max(first-sourceContext, 1)
	end := min(last+sourceContext, len(source.lines))
	var out []string
	for number := start; number <= end; number++ {
		text := span{strings.ReplaceAll(source.lines[number-1], "\t", "    "), a.theme.text, false}
		out = append(out, a.row(number >= first && number <= last, width, span{fmt.Sprintf("%4d  ", number), a.theme.faint, false}, text))
	}
	if len(out) == 0 {
		return a.paragraph("the lines are not in this commit's file", a.theme.muted, width)
	}
	return out
}
