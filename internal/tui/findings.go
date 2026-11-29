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
	showTest    bool
	source      map[string]sourceLines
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
	a.findings.cursor, a.findings.showTest = 0, false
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

func (a *app) findingsKey(pressed string) tea.Cmd {
	review := a.findings.review
	switch pressed {
	case "esc", "q":
		a.current = screenHome
		return nil
	case "up", "k":
		a.findings.cursor, a.findings.showTest = max(a.findings.cursor-1, 0), false
	case "down", "j":
		a.findings.cursor, a.findings.showTest = min(a.findings.cursor+1, max(len(review.Findings)-1, 0)), false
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
		return a.screen(a.header("Findings", ""), "", a.footer([]key{{"esc", "back"}}, ""))
	}
	verdict, color := reviewOutcome(*review, a.theme)
	header := a.header("Findings · "+short(review.Base)+" → "+short(review.Head), a.theme.fg(color).Render(verdict)+a.theme.fg(a.theme.muted).Render("  "+cost(*review)))
	inner := a.width - 2
	listWidth := min(max(inner/3, 32), 52)
	if inner < 90 {
		listWidth = inner
	}
	list := a.findingList(listWidth)
	keys := []key{{"↑↓", "finding"}, {"a", "discuss"}, {"o", "open in editor"}, {"c", "copy fix"}, {"t", "test"}, {"esc", "back"}}
	status := a.status
	if status == "" && len(review.Findings) > 0 {
		status = fmt.Sprintf("%d of %d", a.findings.cursor+1, len(review.Findings))
	}
	if inner < 90 {
		body := list + "\n" + a.findingDetail(inner)
		return a.screen(header, indent(body, 1), a.footer(keys, status))
	}
	body := lipgloss.JoinHorizontal(lipgloss.Top, list, "  ", a.findingDetail(inner-listWidth-2))
	return a.screen(header, indent(body, 1), a.footer(keys, status))
}

func (a *app) findingList(width int) string {
	review := a.findings.review
	lines := []string{a.theme.fg(a.theme.muted).Render("Confirmed findings, by rank")}
	if len(review.Findings) == 0 {
		lines = append(lines, "", a.theme.fg(a.theme.text).Render("No problem was found and confirmed."), a.theme.fg(a.theme.muted).Render("That does not prove the change correct."))
	}
	for index, finding := range review.Findings {
		label := strings.ToUpper(finding.Severity)
		if !finding.Blocking {
			label += " ·"
		}
		title := a.theme.fg(a.theme.severity(finding.Severity)).Bold(true).Render(pad(label, 8)) + a.theme.fg(a.theme.text).Render(truncate(finding.Title, width-14))
		where := a.theme.fg(a.theme.muted).Render(strings.Repeat(" ", 8) + truncate(a.findingPlace(finding), width-14))
		if index == a.findings.cursor {
			selected := lipgloss.NewStyle().Background(a.theme.selected)
			title, where = selected.Render(pad(title, width-4)), selected.Render(pad(where, width-4))
		}
		lines = append(lines, title, where)
	}
	if len(review.Regressions) > 0 {
		lines = append(lines, "", a.theme.fg(a.theme.muted).Render("Tests that passed on base and fail on head"))
		for _, regression := range review.Regressions {
			lines = append(lines, a.theme.fg(a.theme.high).Render("✗ "+truncate(regression.Test, width-8)))
		}
	}
	if review.Note != "" {
		lines = append(lines, "", a.theme.fg(a.theme.muted).Render("Your note"), a.theme.fg(a.theme.text).Render(truncate(strings.Join(strings.Fields(review.Note), " "), width-4)))
	}
	for _, unfinished := range review.Unfinished {
		lines = append(lines, a.theme.fg(a.theme.warn).Render("! "+truncate(unfinished, width-8)))
	}
	return a.theme.panel(width).Render(strings.Join(lines, "\n"))
}

// findingPlace is a finding's location, marked when its discussion withdrew it.
func (a *app) findingPlace(finding reviewapp.Finding) string {
	if _, withdrawn := a.discussed(finding); withdrawn {
		return "withdrawn by discussion · " + location(finding)
	}
	return location(finding)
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

func (a *app) findingDetail(width int) string {
	finding, ok := a.selected()
	if !ok {
		return ""
	}
	text := width - 4
	lines := []string{a.theme.fg(a.theme.severity(finding.Severity)).Bold(true).Render(strings.ToUpper(finding.Severity)) + "  " + a.theme.bold(a.theme.text).Render(truncate(finding.Title, text-10))}
	origin := "introduced by this change"
	switch {
	case finding.PreExisting:
		origin = "already there before this change"
	case finding.UnprovenOrigin:
		origin = "on unchanged lines the change may affect"
	}
	meta := []string{location(finding), origin}
	if finding.Category != "" {
		meta = append(meta, finding.Category)
	}
	if len(finding.Reviewers) > 0 {
		meta = append(meta, "found by "+strings.Join(finding.Reviewers, ", "))
	}
	for _, line := range wrap(strings.Join(meta, " · "), text) {
		lines = append(lines, a.theme.fg(a.theme.muted).Render(line))
	}
	lines = append(lines, "")
	for _, line := range wrap(finding.Claim, text) {
		lines = append(lines, a.theme.fg(a.theme.text).Render(line))
	}
	lines = append(lines, "")
	lines = append(lines, a.codeLines(finding, text)...)
	if finding.Fix != "" {
		lines = append(lines, "", a.theme.fg(a.theme.muted).Render("Suggested fix"))
		for _, line := range wrap(finding.Fix, text) {
			lines = append(lines, a.theme.fg(a.theme.text).Render(line))
		}
	}
	for _, check := range a.findings.review.ModelChecks {
		if check.Finding != finding.Identity {
			continue
		}
		lines = append(lines, "", a.theme.fg(a.theme.ok).Render("✓ ")+a.theme.fg(a.theme.text).Render(truncate("Proof: "+check.Path+" ("+strings.Join(check.Tests, ", ")+") "+proofText(check.Status), text-2)))
		if a.findings.showTest {
			for _, line := range strings.Split(strings.TrimRight(check.Content, "\n"), "\n") {
				lines = append(lines, a.theme.fg(a.theme.muted).Render(truncate(strings.ReplaceAll(line, "\t", "    "), text)))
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
		lines = append(lines, "", a.theme.fg(a.theme.muted).Render(text))
	}
	if len(finding.AlsoReportedAs) > 0 {
		lines = append(lines, "", a.theme.fg(a.theme.muted).Render("Also reported as: "+truncate(strings.Join(finding.AlsoReportedAs, "; "), text-18)))
	}
	lines = append(lines, "", a.theme.fg(a.theme.muted).Render("Check the fix against the source before you apply it. Open Trestle never edits your files."))
	return a.theme.panel(width).Render(strings.Join(lines, "\n"))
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
		return []string{a.theme.fg(a.theme.muted).Render("reading the code…")}
	case source.err != nil:
		return []string{a.theme.fg(a.theme.muted).Render(truncate("the code cannot be shown: "+source.err.Error(), width))}
	}
	start := max(int(finding.StartLine)-sourceContext, 1)
	end := min(int(max(finding.EndLine, finding.StartLine))+sourceContext, len(source.lines))
	var out []string
	for number := start; number <= end; number++ {
		text := strings.ReplaceAll(source.lines[number-1], "\t", "    ")
		line := a.theme.fg(a.theme.faint).Render(fmt.Sprintf("%5d ", number)) + truncate(text, width-6)
		if number >= int(finding.StartLine) && number <= int(max(finding.EndLine, finding.StartLine)) {
			line = lipgloss.NewStyle().Background(a.theme.selected).Render(pad(line, width))
		} else {
			line = a.theme.fg(a.theme.text).Render(line)
		}
		out = append(out, line)
	}
	return out
}
