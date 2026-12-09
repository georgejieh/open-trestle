package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/georgejieh/da-yu/diagnostics"
	"github.com/georgejieh/da-yu/internal/reviewapp"
)

// findingsView is the findings screen: the review, the selected finding,
// and the code read so far, by commit and path.
type findingsView struct {
	review *reviewapp.Review
	// recordID names the review in the history, or is empty when it was not
	// saved; discussions are the ones kept with it.
	recordID    string
	discussions []reviewapp.Discussion
	// level is the strictness the list shows, and shown the positions in
	// review.Findings it lists, in rank order. cursor is a position in shown.
	level  diagnostics.Strictness
	shown  []int
	cursor int
	// offset is how far the selected finding is scrolled.
	offset   int
	showTest bool
	source   map[string]sourceLines
	// ignoring is set while the reason for ignoring the selected finding is
	// typed into reason.
	ignoring bool
	reason   textBox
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

// maxLowerShown is how many lower-severity findings the standard level lists
// when no finding is critical, high or medium, as in text output.
const maxLowerShown = 10

// severityColumn is the width of the severity column: the longest label and
// two spaces.
const severityColumn = len("CRITICAL") + 2

// shownFindings is the positions of the findings the level lists. Standard
// lists the critical, high and medium ones, or the first maxLowerShown
// findings when there are none of those; serious lists only the critical,
// high and medium ones. Only the all level lists the findings you ignored.
func shownFindings(findings []reviewapp.Finding, level diagnostics.Strictness) []int {
	serious := func(finding reviewapp.Finding) bool {
		return !finding.Ignored && (finding.Severity == "critical" || finding.Severity == "high" || finding.Severity == "medium")
	}
	lowerOnly := level == diagnostics.StrictnessStandard && !slices.ContainsFunc(findings, serious)
	var shown []int
	for index, finding := range findings {
		if level == diagnostics.StrictnessAll || serious(finding) || lowerOnly && !finding.Ignored && len(shown) < maxLowerShown {
			shown = append(shown, index)
		}
	}
	return shown
}

func (a *app) openFindings(record reviewapp.Record) {
	a.findings.review, a.findings.recordID, a.findings.discussions = &record.Review, record.ID, record.Discussions
	// The list opens at the level the repository's config set for the
	// review, standard when it set none.
	a.findings.level, _ = diagnostics.ParseStrictness(record.Review.Strictness)
	a.findings.shown = shownFindings(record.Review.Findings, a.findings.level)
	a.findings.cursor, a.findings.offset, a.findings.showTest, a.findings.ignoring = 0, 0, false, false
	a.current = screenFindings
}

// cycleLevel moves to the next strictness level and keeps the selected
// finding when the new level lists it.
func (a *app) cycleLevel() {
	findings := a.findings
	previous := -1
	if findings.cursor < len(findings.shown) {
		previous = findings.shown[findings.cursor]
	}
	a.findings.level = findings.level.Next()
	a.findings.shown = shownFindings(findings.review.Findings, a.findings.level)
	a.findings.cursor, a.findings.offset, a.findings.showTest = max(slices.Index(a.findings.shown, previous), 0), 0, false
	a.status = fmt.Sprintf("%s: %d of %d findings listed", a.findings.level, len(a.findings.shown), len(findings.review.Findings))
}

func (a *app) selected() (reviewapp.Finding, bool) {
	review := a.findings.review
	if review == nil || a.findings.cursor >= len(a.findings.shown) {
		return reviewapp.Finding{}, false
	}
	return review.Findings[a.findings.shown[a.findings.cursor]], true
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

// briefMsg is the brief of a finding, or of the whole review when whole is
// set, or why it could not be made.
type briefMsg struct {
	text  string
	whole bool
	err   error
}

// copyBrief asks for the brief of the finding with identity, or of the whole
// review when identity is empty, and copies it when it arrives.
func (a *app) copyBrief(recordID, identity string) tea.Cmd {
	a.status = "preparing the brief"
	return func() tea.Msg {
		text, err := a.backend.Brief(a.ctx, recordID, identity)
		return briefMsg{text: text, whole: identity == "", err: err}
	}
}

// briefCopied copies a brief that arrived, or says why there is none.
func (a *app) briefCopied(msg briefMsg) tea.Cmd {
	if msg.err != nil {
		a.status = "no brief: " + msg.err.Error()
		return nil
	}
	a.status = "finding brief copied"
	if msg.whole {
		a.status = "review brief copied"
	}
	return tea.SetClipboard(msg.text)
}

// ignoreMsg is the end of an ignore, or of a reopen, of the finding with
// key.
type ignoreMsg struct {
	key, reason string
	reopen      bool
	err         error
}

// changeIgnore ignores the finding with key for reason, or reopens it.
func (a *app) changeIgnore(key, reason string, reopen bool) tea.Cmd {
	return func() tea.Msg {
		var err error
		if reopen {
			err = a.backend.Reopen(a.ctx, key)
		} else {
			err = a.backend.Ignore(a.ctx, reviewapp.IgnoreRequest{Key: key, Reason: reason})
		}
		return ignoreMsg{key: key, reason: reason, reopen: reopen, err: err}
	}
}

// ignoreEnded marks the findings with the key as the ignore or the reopen
// left them, in the review shown and the history, and keeps the selection
// when the level still lists it.
func (a *app) ignoreEnded(msg ignoreMsg) tea.Cmd {
	if msg.err != nil {
		a.status = "not changed: " + msg.err.Error()
		return nil
	}
	reason := strings.Join(strings.Fields(msg.reason), " ")
	mark := func(findings []reviewapp.Finding) {
		for index := range findings {
			if findings[index].Key == msg.key {
				findings[index].Ignored, findings[index].IgnoreReason = !msg.reopen, reason
			}
		}
	}
	for index := range a.home.History {
		mark(a.home.History[index].Review.Findings)
	}
	a.status = msg.key + " reopened; later reviews report it again"
	if !msg.reopen {
		a.status = msg.key + " ignored; later reviews list it apart and never block on it"
	}
	if a.findings.review == nil {
		return nil
	}
	mark(a.findings.review.Findings)
	previous := -1
	if a.findings.cursor < len(a.findings.shown) {
		previous = a.findings.shown[a.findings.cursor]
	}
	a.findings.shown = shownFindings(a.findings.review.Findings, a.findings.level)
	if at := slices.Index(a.findings.shown, previous); at >= 0 {
		a.findings.cursor = at
	} else {
		a.selectFinding(a.findings.cursor)
	}
	return a.loadSource()
}

// reasonKey types the reason for ignoring the selected finding: Enter
// ignores it, and Esc leaves it as it is.
func (a *app) reasonKey(msg tea.KeyPressMsg) tea.Cmd {
	a.status = ""
	switch msg.String() {
	case "ctrl+c":
		return a.quit()
	case "esc":
		a.findings.ignoring = false
	case "enter":
		if strings.TrimSpace(a.findings.reason.text) == "" {
			a.status = "give a reason, or press esc"
			return nil
		}
		a.findings.ignoring = false
		finding, ok := a.selected()
		if !ok {
			return nil
		}
		a.status = "ignoring " + finding.Key
		return a.changeIgnore(finding.Key, a.findings.reason.text, false)
	default:
		if !a.findings.reason.key(msg, a.inner()-4) {
			a.addReason(msg.Key().Text)
		}
	}
	return nil
}

// oneLine turns line breaks and tabs into spaces.
var oneLine = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\t", " ")

// addReason adds typed or pasted text to the reason, on one line, up to its
// limit.
func (a *app) addReason(text string) {
	if !a.findings.reason.insert(oneLine.Replace(text)) {
		a.status = fmt.Sprintf("a reason is at most %d bytes", reviewapp.MaxIgnoreReasonBytes)
	}
}

// reasonBox is the one-line reason box at top lines into the body.
func (a *app) reasonBox(top int) string {
	width := a.inner()
	finding, _ := a.selected()
	lines, row, column := a.findings.reason.view(width - 4)
	a.caret = &tea.Position{X: 3 + column, Y: 1 + top + 1}
	note := fmt.Sprintf("%d of %d bytes", len(a.findings.reason.text), a.findings.reason.limit)
	return a.box("Why ignore "+finding.Key+"? Kept on this computer only", note, lines[row:row+1], width, 3, true)
}

// selectFinding selects the finding at index, or the nearest one.
func (a *app) selectFinding(index int) {
	index = min(index, len(a.findings.shown)-1)
	if index = max(index, 0); index != a.findings.cursor {
		a.findings.cursor, a.findings.offset, a.findings.showTest = index, 0, false
	}
}

func (a *app) findingsKey(pressed string) tea.Cmd {
	if a.palette.open {
		return a.paletteKey(pressed)
	}
	switch pressed {
	case "/":
		a.palette = paletteState{open: true}
		return nil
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
	case "v":
		if a.findings.review != nil {
			a.cycleLevel()
		}
	case "c":
		if finding, ok := a.selected(); ok && finding.Fix != "" {
			a.status = "fix copied"
			return tea.SetClipboard(finding.Fix)
		}
		a.status = "this finding has no suggested fix"
	case "b", "B":
		finding, ok := a.selected()
		if pressed == "B" {
			finding, ok = reviewapp.Finding{}, a.findings.review != nil
		}
		if !ok {
			return nil
		}
		return a.copyBrief(a.findings.recordID, finding.Identity)
	case "i":
		finding, ok := a.selected()
		switch {
		case !ok:
			return nil
		case finding.Side == "base":
			a.status = "this finding is on removed lines, which later reviews cannot follow, so it cannot be ignored"
			return nil
		case finding.Key == "":
			a.status = "this finding has no key, so it cannot be ignored; a review with the tracked findings gives it one"
			return nil
		case finding.Ignored:
			a.status = "reopening " + finding.Key
			return a.changeIgnore(finding.Key, "", true)
		}
		a.findings.ignoring, a.findings.reason = true, textBox{limit: reviewapp.MaxIgnoreReasonBytes}
		return nil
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
	if a.palette.open {
		return a.paletteView()
	}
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
	keys := []key{{"↑↓", "finding"}, {"a", "discuss"}, {"o", "open"}, {"c", "copy fix"}, {"t", "test"}, {"v", "level"}, {"b/B", "brief"}, {"i", "ignore"}, {"pgdn", "scroll"}, {"/", "commands"}, {"?", "help"}, {"esc", "back"}}
	if len(review.Findings) == 0 {
		keys = []key{{"pgdn", "scroll"}, {"?", "help"}, {"esc", "back"}}
	}
	inner, height := a.inner(), a.rows()
	if a.findings.ignoring {
		keys = []key{{"enter", "ignore"}, {"ctrl+u", "clear"}, {"esc", "cancel"}}
		height -= 3
	}
	shown := len(a.findings.shown)
	var body string
	if inner >= wideColumns && shown > 0 {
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
		listHeight := min(max(shown, 2), max(height/3-2, 2)) + 2
		body = a.listBox(inner, listHeight, 1) + "\n" + a.detailBox(inner, height-listHeight, a.reviewNotes(inner-4))
	}
	if a.findings.ignoring {
		body += "\n" + a.reasonBox(height)
	}
	return a.screen(header, body, a.footer(keys, a.status))
}

// listBox lists the findings by rank, each on one row or on two.
func (a *app) listBox(width, height, each int) string {
	review, shown := a.findings.review, a.findings.shown
	room := width - 4
	if len(review.Findings) == 0 {
		lines := a.paragraph("No problem was found and confirmed.", a.theme.text, room)
		lines = append(lines, a.paragraph("That does not prove the change correct.", a.theme.muted, room)...)
		return a.box("Findings", "", lines, width, height, false)
	}
	if len(shown) == 0 {
		lines := a.paragraph(fmt.Sprintf("No finding reaches the %s level.", a.findings.level), a.theme.text, room)
		lines = append(lines, a.paragraph("Press v to list more.", a.theme.muted, room)...)
		return a.box("Findings", "", lines, width, height, false)
	}
	size := max((height-2)/each, 1)
	start := window(len(shown), size, a.findings.cursor)
	var lines []string
	for index := start; index < min(start+size, len(shown)); index++ {
		finding := review.Findings[shown[index]]
		selected := index == a.findings.cursor
		label := strings.ToUpper(finding.Severity)
		severity := span{label, a.theme.severity(finding.Severity), true}
		gap := span{strings.Repeat(" ", max(severityColumn-lipgloss.Width(label), 1)), a.theme.text, false}
		if each == 2 {
			lines = append(lines, a.row(selected, room, severity, gap, span{finding.Title, a.theme.text, false}),
				a.row(selected, room, span{strings.Repeat(" ", severityColumn), a.theme.muted, false}, span{a.findingPlace(finding, room-2-severityColumn), a.theme.muted, false}))
			continue
		}
		title := room - 2 - severityColumn
		place := a.findingPlace(finding, title/2-2)
		lines = append(lines, a.row(selected, room, severity, gap, span{fit(finding.Title, title-lipgloss.Width(place)-2) + "  ", a.theme.text, false}, span{place, a.theme.muted, false}))
	}
	note := ""
	if len(shown) > size {
		note = fmt.Sprintf("%d of %d", a.findings.cursor+1, len(shown))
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
		lines = append(lines, a.paragraph(fmt.Sprintf("! %d source item%s left out of the review.", review.Omitted, map[bool]string{true: " was", false: "s were"}[review.Omitted == 1]), a.theme.warn, width)...)
	}
	ignored := 0
	for _, finding := range review.Findings {
		if finding.Ignored {
			ignored++
		}
	}
	if a.findings.level != diagnostics.StrictnessAll {
		if hidden := len(review.Findings) - ignored - len(a.findings.shown); hidden > 0 {
			lines = append(lines, a.paragraph(fmt.Sprintf("! %d lower-severity finding%s not listed. Press v to list more.", hidden, map[bool]string{true: " is", false: "s are"}[hidden == 1]), a.theme.warn, width)...)
		}
		if ignored > 0 {
			lines = append(lines, a.paragraph(fmt.Sprintf("Ignored by you: %d. Press v for the all level to list them; they never block CI.", ignored), a.theme.muted, width)...)
		}
	}
	if note := carriedNote(*review); note != "" {
		lines = append(lines, a.paragraph(note, a.theme.warn, width)...)
	}
	if note := recheckNote(*review); note != "" {
		lines = append(lines, a.paragraph(note, a.theme.muted, width)...)
	}
	if risk := review.Risk; risk != nil {
		tone := a.theme.muted
		switch risk.Level {
		case "high", "critical":
			tone = a.theme.high
		case "medium":
			tone = a.theme.warn
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, a.paragraph(risk.Summary, tone, width)...)
	}
	if len(review.ReadingOrder) > 0 {
		section("Read the files in this order")
		for index, filePath := range review.ReadingOrder {
			number := fmt.Sprintf("%d. ", index+1)
			lines = append(lines, a.muted(number)+a.plain(truncateLeft(filePath, width-lipgloss.Width(number))))
		}
		if more := review.ReadingOrderMore; more > 0 {
			lines = append(lines, a.paragraph(fmt.Sprintf("then %d more file%s", more, map[bool]string{true: "", false: "s"}[more == 1]), a.theme.muted, width)...)
		}
	}
	if len(review.Regressions) > 0 {
		section("Tests that passed on base and fail on head")
		for _, regression := range review.Regressions {
			lines = append(lines, a.theme.fg(a.theme.high).Render("✗ ")+a.plain(truncateLeft(regression.Test, width-2)))
		}
	}
	if len(review.Excluded) > 0 || review.ExcludedNotListed > 0 {
		section("Not reviewed: excluded by .da-yu/config.yaml")
		for _, file := range review.Excluded {
			lines = append(lines, a.plain(truncateLeft(file.Path+" ("+file.Glob+")", width)))
		}
		if review.ExcludedNotListed > 0 {
			lines = append(lines, a.paragraph(fmt.Sprintf("%d more", review.ExcludedNotListed), a.theme.muted, width)...)
		}
	}
	if review.Note != "" {
		section("Your note")
		lines = append(lines, a.paragraph(review.Note, a.theme.text, width)...)
	}
	return lines
}

// findingPlace is a finding's location in width cells, marked when the finding
// is advisory, you ignored it or its discussion withdrew it. The path gives
// way.
func (a *app) findingPlace(finding reviewapp.Finding, width int) string {
	mark := ""
	switch {
	case finding.Ignored:
		mark = " · ignored"
	case !finding.Blocking:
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
		title = fmt.Sprintf("Finding %d of %d", a.findings.cursor+1, len(a.findings.shown))
	}
	shown, note := scrolled(lines, max(height-2, 1), &a.findings.offset)
	if note != "" {
		note += " · pgup pgdn"
	}
	return a.box(title, note, shown, width, height, false)
}

// severityText says how a finding got its level: the host's note when it
// changed the checker's level, the checker's reason and the finder's
// proposal when it differs; "" when the record holds none of them.
func severityText(finding reviewapp.Finding) string {
	var parts []string
	if finding.SeverityNote != "" {
		parts = append(parts, strings.ToUpper(finding.SeverityNote[:1])+finding.SeverityNote[1:]+".")
	}
	if finding.SeverityReason != "" {
		parts = append(parts, "Reason the checker gave for its level: "+finding.SeverityReason)
	}
	if finding.ProposedSeverity != "" && finding.ProposedSeverity != finding.Severity {
		parts = append(parts, "The finder proposed "+finding.ProposedSeverity+".")
	}
	return strings.Join(parts, " ")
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
	if !finding.Blocking && !finding.Ignored {
		meta = append(meta, "advisory")
	}
	lines = append(lines, a.paragraph(strings.Join(meta, " · "), a.theme.muted, width)...)
	if finding.Ignored {
		lines = append(lines, a.paragraph("Ignored by you: "+finding.IgnoreReason+". It never blocks CI; press i to reopen it.", a.theme.muted, width)...)
	} else if finding.ResemblesIgnored != "" {
		lines = append(lines, a.paragraph("Resembles the ignored finding "+finding.ResemblesIgnored+", but not closely enough for the ignore to hold, so it is reported.", a.theme.muted, width)...)
	}
	if text := severityText(finding); text != "" {
		lines = append(lines, a.paragraph(text, a.theme.muted, width)...)
	}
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
	return append(append(lines, ""), a.paragraph("Check the fix against the source before you apply it. Da Yu never edits your files.", a.theme.muted, width)...)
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

// carriedNote counts the findings carried from your last review of the
// branch that count as if found now, or is empty.
func carriedNote(review reviewapp.Review) string {
	counted := 0
	for _, value := range review.Carried {
		if value.State != "ignored" && value.State != "no_longer_found" {
			counted++
		}
	}
	if counted == 0 && review.CarriedNotListed == 0 {
		return ""
	}
	note := fmt.Sprintf("! Carried from your last review of the branch and counted as if found now: %d", counted)
	if review.CarriedNotListed > 0 {
		note += fmt.Sprintf(", and %d not listed", review.CarriedNotListed)
	}
	return note + ". yu findings lists them."
}

// recheckNote is the review's recheck line and the count of the carried
// findings the checker no longer found, which do not count, or is empty.
func recheckNote(review reviewapp.Review) string {
	gone := 0
	for _, value := range review.Carried {
		if value.State == "no_longer_found" {
			gone++
		}
	}
	var parts []string
	if review.Recheck != "" {
		parts = append(parts, review.Recheck)
	}
	if gone > 0 {
		parts = append(parts, fmt.Sprintf("No longer found by the checker, so not counted: %d. yu findings lists them.", gone))
	}
	return strings.Join(parts, " ")
}
