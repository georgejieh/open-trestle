package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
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
	case "shift+enter", "alt+enter", "ctrl+j":
		a.addToMessage("\n")
	default:
		if !c.message.key(msg, a.inner()-4) {
			a.addToMessage(msg.Key().Text)
		}
	}
	return nil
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
	text, row, column := c.message.view(inner - 4)
	boxRows := min(max(len(text), 2), max(a.rows()/5, 2))
	top := max(row-boxRows+1, 0)
	text = text[top:]
	count := fmt.Sprintf("%d of %d bytes", len(c.message.text), c.message.limit)
	switch {
	case waiting:
		text, count = []string{a.muted("You can write again when the answer is here.")}, ""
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
		a.box("Your message", count, text, inner, boxHeight, !waiting),
		strings.Join(sent, "\n"),
	}, "\n")
	if !waiting {
		a.caret = &tea.Position{X: 3 + column, Y: 1 + aboutHeight + conversation + 1 + row - top}
	}

	newLine := "ctrl+j"
	if a.shiftEnter {
		newLine = "shift+enter"
	}
	keys := []key{{"enter", "send"}, {"ctrl+r", "re-check"}, {newLine, "new line"}, {"pgup", "scroll"}, {"esc", "back"}}
	if waiting {
		keys = []key{{"ctrl+c", "stop the answer"}, {"pgup", "scroll"}, {"esc", "back (the checker keeps answering)"}}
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
