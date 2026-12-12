package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/georgejieh/da-yu/internal/learning"
	"github.com/georgejieh/da-yu/internal/pathglob"
	"github.com/georgejieh/da-yu/internal/reviewapp"
)

// maxMessageBytes is the longest message a discussion accepts.
const maxMessageBytes = 2048

// chatKey names the discussion of one finding of one saved review.
type chatKey struct{ record, finding string }

// chat is the discussion of a finding: its turns, the message being written,
// and what the last turn reported.
type chat struct {
	key     chatKey
	finding reviewapp.Finding
	// review names the reviewed branch, or its commit.
	review    string
	turns     []chatTurn
	withdrawn bool
	message   textBox
	// problem and hint say why the last message got no answer, or why its
	// answer was not kept; notices are the lines it reported.
	problem, hint string
	notices       []string
	// scroll is how many lines the conversation is scrolled up from its end.
	scroll int
	// learn is the form that saves your last message as a learning, while it
	// is open.
	learn *learnForm
}

// The places a learning saved from a discussion applies to, in the order the
// form lists them.
const (
	scopeFile = iota
	scopePattern
	scopeRepository
)

// learnRows is how many lines the learning form shows.
const learnRows = 3

// learnForm saves your last message as a learning: its text is edited first,
// then scoping is set while where it applies is chosen.
type learnForm struct {
	text    textBox
	scoping bool
	scope   int
	pattern textBox
}

// learnMsg is the end of saving the learning of form, opened in chat.
type learnMsg struct {
	chat  *chat
	form  *learnForm
	saved learning.Learning
	err   error
}

// chatTurn is an answered turn; kept is false when it is not in the review
// history.
type chatTurn struct {
	reviewapp.DiscussionTurn
	kept bool
}

// pendingTurn is the message the checker is answering. One runs at a time.
type pendingTurn struct {
	chat     *chat
	message  string
	recheck  bool
	started  time.Time
	cancel   context.CancelFunc
	stopping bool
}

type discussMsg reviewapp.DiscussionResult

// discussionOf is the kept discussion of a finding, or nil.
func discussionOf(discussions []reviewapp.Discussion, finding string) *reviewapp.Discussion {
	index := slices.IndexFunc(discussions, func(discussion reviewapp.Discussion) bool { return discussion.Finding == finding })
	if index < 0 {
		return nil
	}
	return &discussions[index]
}

// discussed counts the turns of a finding's discussion and reports whether
// its latest kept verdict withdrew the finding.
func (a *app) discussed(finding reviewapp.Finding) (turns int, withdrawn bool) {
	if c, ok := a.chats[chatKey{a.findings.recordID, finding.Identity}]; ok {
		return len(c.turns), c.withdrawn
	}
	if discussion := discussionOf(a.findings.discussions, finding.Identity); discussion != nil {
		return len(discussion.Turns), discussion.Withdrawn
	}
	return 0, false
}

// openChat shows the discussion of the selected finding.
func (a *app) openChat() {
	finding, ok := a.selected()
	if !ok {
		a.status = "there is no finding to discuss"
		return
	}
	if a.findings.recordID == "" {
		a.status = "this review was not saved, so its findings cannot be discussed"
		return
	}
	key := chatKey{a.findings.recordID, finding.Identity}
	c, ok := a.chats[key]
	if !ok {
		c = &chat{key: key, finding: finding, review: reviewName(a.findings.review, finding), message: textBox{limit: maxMessageBytes}}
		a.chats[key] = c
	}
	if discussion := discussionOf(a.findings.discussions, finding.Identity); discussion != nil && len(discussion.Turns) > c.keptTurns() {
		c.keep(*discussion)
	}
	c.scroll = 0
	a.chat, a.current = c, screenChat
}

// reviewName names a review by its branch, or by the commit of the finding's
// lines.
func reviewName(review *reviewapp.Review, finding reviewapp.Finding) string {
	if review.Branch != "" {
		return review.Branch
	}
	return short(commitOf(review, finding))
}

func (c *chat) keptTurns() int {
	count := 0
	for _, turn := range c.turns {
		if turn.kept {
			count++
		}
	}
	return count
}

// keep takes over the kept discussion and leaves turns that were not kept in
// their place by time.
func (c *chat) keep(discussion reviewapp.Discussion) {
	turns := make([]chatTurn, 0, len(discussion.Turns))
	for _, turn := range discussion.Turns {
		turns = append(turns, chatTurn{turn, true})
	}
	for _, turn := range c.turns {
		if !turn.kept {
			turns = append(turns, turn)
		}
	}
	slices.SortStableFunc(turns, func(x, y chatTurn) int { return x.At.Compare(y.At) })
	c.turns, c.withdrawn = turns, discussion.Withdrawn
}

// chatKey handles a key press on the chat screen, where keys type.
func (a *app) chatKey(msg tea.KeyPressMsg) tea.Cmd {
	a.status = ""
	c := a.chat
	pressed := msg.String()
	if pressed != "ctrl+c" {
		a.confirmQuit = false
	}
	if c.learn != nil && pressed != "ctrl+c" {
		return a.learnKey(msg)
	}
	switch pressed {
	case "ctrl+c":
		if a.turn != nil && a.turn.chat == c && !a.turn.stopping {
			a.stopTurn()
			return nil
		}
		return a.quit()
	case "esc":
		a.current = screenFindings
		return a.loadSource()
	case "pgup":
		c.scroll += max(a.rows()/3, 1)
		return nil
	case "pgdown":
		c.scroll = max(c.scroll-max(a.rows()/3, 1), 0)
		return nil
	}
	if a.turn != nil && a.turn.chat == c {
		return nil
	}
	switch pressed {
	case "enter":
		return a.sendTurn(false)
	case "ctrl+r":
		return a.sendTurn(true)
	case "ctrl+l":
		a.openLearn()
	case "shift+enter", "alt+enter", "ctrl+j":
		a.addToMessage("\n")
	default:
		if !c.message.key(msg, a.inner()-4) {
			a.addToMessage(msg.Key().Text)
		}
	}
	return nil
}

// openLearn opens your last sent message, to edit and save as a learning.
func (a *app) openLearn() {
	c := a.chat
	if len(c.turns) == 0 {
		a.status = "send a message first; ctrl+l saves your last one as a learning"
		return
	}
	c.learn = &learnForm{text: textBox{limit: learning.MaxTextBytes}, pattern: textBox{limit: pathglob.MaxBytes}}
	if !c.learn.text.insert(c.turns[len(c.turns)-1].Message) {
		a.status = fmt.Sprintf("a learning is at most %d bytes, so the message was cut", learning.MaxTextBytes)
	}
}

// learnKey handles a key press in the learning form: Enter moves from its
// text to where it applies, and there saves it; Esc closes it unsaved.
func (a *app) learnKey(msg tea.KeyPressMsg) tea.Cmd {
	form := a.chat.learn
	pressed := msg.String()
	switch {
	case pressed == "esc":
		a.chat.learn = nil
	case pressed == "enter" && !form.scoping:
		if strings.TrimSpace(form.text.text) == "" {
			a.status = "write the learning, or press esc"
			return nil
		}
		form.scoping = true
	case pressed == "enter":
		return a.saveLearn()
	case !form.scoping && (pressed == "shift+enter" || pressed == "alt+enter" || pressed == "ctrl+j"):
		a.addToLearn("\n")
	case !form.scoping:
		if !form.text.key(msg, a.inner()-4) {
			a.addToLearn(msg.Key().Text)
		}
	case pressed == "up":
		form.scope = max(form.scope-1, scopeFile)
	case pressed == "down":
		form.scope = min(form.scope+1, scopeRepository)
	case form.scope == scopePattern:
		if !form.pattern.key(msg, a.inner()-4) {
			a.addToLearn(msg.Key().Text)
		}
	}
	return nil
}

// addToLearn adds typed or pasted text to the learning's text, or to its path
// pattern on one line, up to their limits.
func (a *app) addToLearn(text string) {
	form := a.chat.learn
	switch {
	case !form.scoping:
		if !form.text.insert(text) {
			a.status = fmt.Sprintf("a learning is at most %d bytes", learning.MaxTextBytes)
		}
	case form.scope == scopePattern:
		if !form.pattern.insert(oneLine.Replace(text)) {
			a.status = fmt.Sprintf("a path pattern is at most %d bytes", pathglob.MaxBytes)
		}
	}
}

// saveLearn saves the form's learning; how that went arrives as a learnMsg.
func (a *app) saveLearn() tea.Cmd {
	c, form := a.chat, a.chat.learn
	var paths []string
	switch form.scope {
	case scopeFile:
		paths = []string{learning.FileGlob(c.finding.Path)}
	case scopePattern:
		pattern := strings.TrimSpace(form.pattern.text)
		if pattern == "" {
			a.status = "type a path pattern, such as internal/**"
			return nil
		}
		paths = []string{pattern}
	}
	request := reviewapp.LearningRequest{RecordID: c.key.record, Finding: c.key.finding, Text: form.text.text, Paths: paths}
	c.learn = nil
	a.status = "saving the learning"
	return func() tea.Msg {
		saved, err := a.backend.SaveLearning(a.ctx, request)
		return learnMsg{chat: c, form: form, saved: saved, err: err}
	}
}

// learnSaved says what the learning was saved as, or why it was not and
// opens its form again.
func (a *app) learnSaved(msg learnMsg) {
	if msg.err != nil {
		a.status = "not saved: " + msg.err.Error()
		if msg.chat.learn == nil {
			msg.chat.learn = msg.form
		}
		return
	}
	scope := "the whole repository"
	if len(msg.saved.Paths) > 0 {
		scope = strings.Join(msg.saved.Paths, ", ")
	}
	a.status = "Saved as " + msg.saved.ID + " for " + scope
}

// learnBox is the title, note and lines of the learning form, width cells
// wide, and where typing goes in those lines, if anywhere.
func (a *app) learnBox(c *chat, width int) (title, note string, lines []string, caret *tea.Position) {
	form := c.learn
	if !form.scoping {
		text, row, column := form.text.view(width)
		top := max(row-learnRows+1, 0)
		return "Save as a learning: edit the text", fmt.Sprintf("%d of %d bytes", len(form.text.text), form.text.limit), text[top:], &tea.Position{X: column, Y: row - top}
	}
	file, label := "This file: ", "A path pattern: "
	pattern, row, column := form.pattern.view(width - 2 - len(label))
	value := span{pattern[row], a.theme.text, false}
	if form.pattern.text == "" && form.scope != scopePattern {
		value = span{"such as internal/**", a.theme.muted, false}
	}
	lines = []string{
		a.row(form.scope == scopeFile, width, span{file, a.theme.text, false}, span{truncateLeft(c.finding.Path, width-2-len(file)), a.theme.muted, false}),
		a.row(form.scope == scopePattern, width, span{label, a.theme.text, false}, value),
		a.row(form.scope == scopeRepository, width, span{"The whole repository", a.theme.text, false}),
	}
	if form.scope == scopePattern {
		caret = &tea.Position{X: 2 + len(label) + column, Y: 1}
	}
	return "Save as a learning: where it applies", "", lines, caret
}

// addToMessage adds typed or pasted text, up to the message's limit.
func (a *app) addToMessage(text string) {
	if !a.chat.message.insert(text) {
		a.status = "the message is at its 2 KiB limit"
	}
}

// sendTurn sends the message; the answer arrives as a discussMsg.
func (a *app) sendTurn(recheck bool) tea.Cmd {
	c := a.chat
	message := strings.TrimSpace(c.message.text)
	switch {
	case a.turn != nil:
		a.status = "the checker is answering about another finding"
		return nil
	case message == "" && recheck:
		a.status = "write what the checker should know before it checks again"
		return nil
	case message == "":
		a.status = "write a message first"
		return nil
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.turn = &pendingTurn{chat: c, message: message, recheck: recheck, started: a.now(), cancel: cancel}
	c.message.set("")
	c.problem, c.hint, c.notices, c.scroll = "", "", nil, 0
	request := reviewapp.DiscussionRequest{RecordID: c.key.record, Finding: c.key.finding, Message: message, Recheck: recheck}
	ask := func() tea.Msg {
		defer cancel()
		return discussMsg(a.backend.Discuss(ctx, request))
	}
	return tea.Batch(ask, a.tick())
}

// stopTurn stops the turn in progress; its end still arrives.
func (a *app) stopTurn() {
	if a.turn != nil {
		a.turn.stopping = true
		a.turn.cancel()
	}
}

// turnEnded shows how the turn in progress ended. A result may carry both an
// answer and a problem: the answer came but was not kept.
func (a *app) turnEnded(msg discussMsg) tea.Cmd {
	turn := a.turn
	if turn == nil {
		return nil
	}
	a.turn = nil
	if a.quitting && a.run == nil {
		return tea.Quit
	}
	c := turn.chat
	c.problem, c.hint, c.notices, c.scroll = msg.Problem, msg.Hint, msg.Notices, 0
	switch {
	case msg.Turn == nil:
		if c.problem == "" {
			c.problem = "The checker gave no answer."
		}
		c.message.set(turn.message)
	case msg.Discussion != nil:
		c.keep(*msg.Discussion)
	default:
		c.turns = append(c.turns, chatTurn{*msg.Turn, false})
		if c.problem == "" {
			c.problem = "The answer was not kept in the review history. Its cost is counted."
		}
	}
	if a.current != screenChat || a.chat != c {
		a.status = "the checker answered about " + c.finding.Title
		if msg.Turn == nil {
			a.status = "the checker did not answer about " + c.finding.Title
		}
	}
	return a.loadHome()
}

func (a *app) chatView() string {
	c := a.chat
	inner := a.inner()
	waiting := a.turn != nil && a.turn.chat == c

	place := location(c.finding)
	if c.withdrawn {
		place = "withdrawn by discussion · " + place
	}
	about := []string{a.theme.severityLabel(c.finding) + "  " + a.theme.bold(a.theme.text).Render(c.finding.Title), a.muted(place)}

	sent := a.sentLines(inner)
	title := "Your message"
	text, row, column := c.message.view(inner - 4)
	boxRows := min(max(len(text), 2), max(a.rows()/5, 2))
	top := max(row-boxRows+1, 0)
	text = text[top:]
	count := fmt.Sprintf("%d of %d bytes", len(c.message.text), c.message.limit)
	caret := &tea.Position{X: column, Y: row - top}
	switch {
	case waiting:
		text, count, caret = []string{a.muted("You can write again when the answer is here.")}, "", nil
	case c.learn != nil:
		boxRows = learnRows
		title, count, text, caret = a.learnBox(c, inner-4)
	case c.message.text == "":
		text = []string{a.muted("Ask about this finding, or add context for the checker.")}
	}

	aboutHeight, boxHeight := len(about)+2, boxRows+2
	conversation := max(a.rows()-aboutHeight-boxHeight-len(sent), 3)
	lines := a.chatLines(c, waiting, inner-4)
	offset := len(lines) - (conversation - 2) - c.scroll
	shown, note := scrolled(lines, conversation-2, &offset)
	c.scroll = max(len(lines)-(conversation-2), 0) - offset

	body := strings.Join([]string{
		a.box(fmt.Sprintf("Finding %d", c.finding.Rank), "", about, inner, aboutHeight, false),
		a.box("Discussion with the checker", note, shown, inner, conversation, false),
		a.box(title, count, text, inner, boxHeight, !waiting),
		strings.Join(sent, "\n"),
	}, "\n")
	if caret != nil {
		a.caret = &tea.Position{X: 3 + caret.X, Y: 1 + aboutHeight + conversation + 1 + caret.Y}
	}

	newLine := "ctrl+j"
	if a.shiftEnter {
		newLine = "shift+enter"
	}
	keys := []key{{"enter", "send"}, {"ctrl+r", "re-check"}, {newLine, "new line"}, {"ctrl+l", "learning"}, {"pgup", "scroll"}, {"esc", "back"}}
	switch {
	case waiting:
		keys = []key{{"ctrl+c", "stop the answer"}, {"pgup", "scroll"}, {"esc", "back (the checker keeps answering)"}}
	case c.learn != nil && c.learn.scoping:
		keys = []key{{"↑↓", "where it applies"}, {"enter", "save"}, {"esc", "cancel"}}
	case c.learn != nil:
		keys = []key{{"enter", "where it applies"}, {newLine, "new line"}, {"ctrl+u", "clear"}, {"esc", "cancel"}}
	}
	return a.screen(a.header("Discussion", "review of "+c.review), body, a.footer(keys, a.status))
}

// sentLines say what a message sends and where, before it is sent.
func (a *app) sentLines(width int) []string {
	destination := ""
	for _, row := range a.home.Rows {
		if row.Label == "Runs on" {
			destination = " Runs on: " + row.Value + "."
		}
	}
	var lines []string
	for _, line := range wrap("Sending gives the checker's provider your message, the earlier ones, the finding, its code and related source of this review, after the secret scan."+destination, width-2) {
		lines = append(lines, " "+a.theme.fg(a.theme.muted).Render(line))
	}
	return lines
}

// chatLines is the conversation, oldest turn first, with the turn in
// progress or the last turn's problem at its end.
func (a *app) chatLines(c *chat, waiting bool, width int) []string {
	// Long lines are hard to read, so a wide terminal keeps a margin.
	width = min(width, 100)
	var lines []string
	say := func(who, detail, text string) {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, a.theme.bold(a.theme.accent).Render(who)+a.theme.fg(a.theme.muted).Render(detail))
		if text == "" {
			return
		}
		for _, line := range wrap(text, width-2) {
			lines = append(lines, "  "+a.theme.fg(a.theme.text).Render(line))
		}
	}
	you := func(message string, recheck bool) {
		detail := ""
		if recheck {
			detail = " · re-check"
		}
		say("You", detail, message)
	}
	for _, turn := range c.turns {
		you(turn.Message, turn.Recheck)
		say("Checker", "", turn.Answer)
		for _, line := range wrap(verdictText(turn.Verdict), width-2) {
			lines = append(lines, "  "+a.theme.fg(a.theme.verdict(turn.Verdict)).Render(line))
		}
		lines = append(lines, "  "+a.theme.fg(a.theme.muted).Render(turnCost(turn.DiscussionTurn)))
		if !turn.kept {
			lines = append(lines, "  "+a.theme.fg(a.theme.warn).Render("! Not kept in the review history"))
		}
	}
	if waiting {
		you(a.turn.message, a.turn.recheck)
		state := "answering"
		switch {
		case a.turn.stopping:
			state = "stopping"
		case a.turn.recheck:
			state = "checking again"
		}
		say("Checker", "", "")
		lines[len(lines)-1] += " " + a.theme.fg(a.theme.run).Render(spinner[a.frame%len(spinner)]) + a.theme.fg(a.theme.muted).Render(" "+state+" · "+a.now().Sub(a.turn.started).Truncate(time.Second).String())
		return lines
	}
	for index, notice := range c.notices {
		if index == 0 && len(lines) > 0 {
			lines = append(lines, "")
		}
		for _, line := range wrap(notice, width) {
			lines = append(lines, a.theme.fg(a.theme.muted).Render(line))
		}
	}
	if c.problem != "" {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		for index, line := range wrap(c.problem, width-2) {
			mark := "  "
			if index == 0 {
				mark = "✗ "
			}
			lines = append(lines, a.theme.fg(a.theme.high).Render(mark+line))
		}
		for _, next := range strings.Split(c.hint, "\n") {
			if next != "" {
				lines = append(lines, a.command(next, 2, width)...)
			}
		}
	}
	if len(lines) == 0 {
		for _, line := range wrap("No message yet. Ask why this is a problem, or say what the checker could not know and re-check the finding with it. The checker can confirm the finding or withdraw it; it never adds one, and the review's result stays as it was.", width) {
			lines = append(lines, a.theme.fg(a.theme.muted).Render(line))
		}
	}
	return lines
}

// verdictText words a checker verdict.
func verdictText(verdict string) string {
	switch verdict {
	case "stands":
		return "! The finding stands: the checker still confirms it."
	case "withdrawn":
		return "✓ Withdrawn: the checker no longer confirms it. The review's result stays as it was."
	}
	return "? Unclear: the checker could not tell from the source whether it holds."
}

// turnCost says what a turn cost and whether that is known.
func turnCost(turn reviewapp.DiscussionTurn) string {
	cents := (turn.CostMicroUSD + 9_999) / 10_000
	amount := fmt.Sprintf("$%d.%02d", cents/100, cents%100)
	if turn.CostKnown {
		return "Cost " + amount
	}
	return "Cost unknown: the provider did not report it, so up to " + amount + " is counted"
}
