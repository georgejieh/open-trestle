package tui

import (
	"fmt"
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The smallest terminal the screens are laid out for.
const (
	minWidth  = 60
	minHeight = 20
)

// wideColumns is the room from which a screen shows two columns.
const wideColumns = 96

// key is one key hint of the footer.
type key struct{ key, action string }

// span is a piece of a line in one color.
type span struct {
	text  string
	color color.Color
	bold  bool
}

// inner is the width of a screen's body, one cell in from both edges.
func (a *app) inner() int { return a.width - 2 }

// rows is the height of a screen's body, between the header and the footer.
func (a *app) rows() int { return a.height - 2 }

// muted renders secondary text.
func (a *app) muted(text string) string { return a.theme.fg(a.theme.muted).Render(text) }

// plain renders primary text.
func (a *app) plain(text string) string { return a.theme.fg(a.theme.text).Render(text) }

// bar is one line of exactly the terminal's width: left and right, one cell
// in from the edges. left gives way.
func (a *app) bar(left, right string) string {
	right = truncate(right, a.inner())
	room := a.inner() - lipgloss.Width(right)
	if right != "" {
		left = truncate(left, room-2)
	}
	left = truncate(left, room)
	return " " + pad(left, room) + right + " "
}

// header is the top line: the product, what the screen shows, and a detail.
func (a *app) header(title, detail string) string {
	left := a.theme.bold(a.theme.accent).Render("◆ Open Trestle") + "  " + a.theme.bold(a.theme.text).Render(title)
	room := max(a.inner()-lipgloss.Width(left)-2, a.inner()/3)
	return a.bar(left, a.muted(truncate(detail, room)))
}

// footer is the bottom line of key hints, with a status on the right. The
// status comes first; hints that do not fit beside it are left out from the
// end, but the last one, and ? before it, stay while they fit.
func (a *app) footer(keys []key, status string) string {
	room := a.inner()
	if status != "" {
		room -= lipgloss.Width(truncate(status, a.inner())) + 2
	}
	hints := make([]string, 0, len(keys))
	for _, k := range keys {
		hints = append(hints, a.theme.bold(a.theme.text).Render(k.key)+" "+a.muted(k.action))
	}
	kept := 1
	if len(keys) > 1 && keys[len(keys)-2].key == "?" {
		kept = 2
	}
	for len(hints) > 0 && lipgloss.Width(strings.Join(hints, "  ")) > room {
		drop := max(len(hints)-kept-1, 0)
		hints = append(hints[:drop], hints[drop+1:]...)
	}
	return a.bar(strings.Join(hints, "  "), a.plain(status))
}

// screen joins header, body and footer to the full height, cutting a body
// that is too tall.
func (a *app) screen(header, body, footer string) string {
	height := max(a.rows(), 1)
	lines := strings.Split(body, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	return header + "\n" + indent(strings.Join(lines, "\n"), 1) + "\n" + footer
}

// indent shifts every line of text right by n spaces.
func indent(text string, n int) string {
	prefix := strings.Repeat(" ", n)
	return prefix + strings.ReplaceAll(text, "\n", "\n"+prefix)
}

// tooSmall is the screen of a terminal below the smallest size.
func (a *app) tooSmall() string {
	lines := []string{
		fmt.Sprintf("Open Trestle needs %dx%d.", minWidth, minHeight),
		fmt.Sprintf("This terminal is %dx%d.", a.width, a.height),
		"Make it larger, or press q to quit.",
		a.status,
	}
	lines = lines[:min(len(lines), max(a.height, 1))]
	for index, line := range lines {
		lines[index] = truncate(line, a.width)
	}
	return strings.Join(lines, "\n")
}

// truncate cuts text, which may be styled, to width cells, ending in an
// ellipsis when cut.
func truncate(text string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(text, width, "…")
}

// truncateLeft cuts plain text to width cells from its start, so that the
// end of a path stays.
func truncateLeft(text string, width int) string {
	over := lipgloss.Width(text) - width
	if over <= 0 {
		return text
	}
	if width <= 0 {
		return ""
	}
	// A wide character at the cut can leave one cell too many.
	return truncate(ansi.TruncateLeft(text, over+1, "…"), width)
}

// wrap breaks plain text into lines of at most width cells, keeping its own
// line breaks. A word wider than a line is cut between its characters.
func wrap(text string, width int) []string {
	width = max(width, 8)
	var lines []string
	for _, paragraph := range strings.Split(text, "\n") {
		line := ""
		for _, word := range strings.Fields(paragraph) {
			switch {
			case line == "":
				line = word
			case lipgloss.Width(line)+1+lipgloss.Width(word) <= width:
				line += " " + word
			default:
				lines = append(lines, line)
				line = word
			}
			for lipgloss.Width(line) > width {
				head := ansi.Truncate(line, width, "")
				lines = append(lines, head)
				line = line[len(head):]
			}
		}
		lines = append(lines, line)
	}
	return lines
}

// paragraph is text wrapped and in one color.
func (a *app) paragraph(text string, color color.Color, width int) []string {
	lines := wrap(text, width)
	for index, line := range lines {
		lines[index] = a.theme.fg(color).Render(line)
	}
	return lines
}

// field is a label in a column of its own with a wrapped value beside it.
func (a *app) field(mark, label, value string, labelWidth, width int) []string {
	prefix := pad(mark, 2) + a.muted(fit(label, labelWidth)) + "  "
	blank := strings.Repeat(" ", labelWidth+4)
	var lines []string
	for _, line := range wrap(value, width-labelWidth-4) {
		lines = append(lines, prefix+a.plain(line))
		prefix = blank
	}
	return lines
}

// command is a command to run, in lines that are never cut.
func (a *app) command(command string, left, width int) []string {
	lines := wrap(command, width-left-2)
	for index, line := range lines {
		mark := "  "
		if index == 0 {
			mark = "→ "
		}
		lines[index] = strings.Repeat(" ", left) + a.theme.fg(a.theme.accent).Render(mark+line)
	}
	return lines
}

// row is a list row of exactly width cells. The selected one has a bar at its
// start and, where the terminal has the colors, a background.
func (a *app) row(selected bool, width int, spans ...span) string {
	style := func(c color.Color, bold bool) lipgloss.Style {
		out := a.theme.fg(c).Bold(bold)
		if selected && a.theme.selected != nil {
			out = out.Background(a.theme.selected)
		}
		return out
	}
	mark := "  "
	if selected {
		mark = "▌ "
	}
	line, room := style(a.theme.accent, true).Render(mark), width-2
	for _, part := range spans {
		text := truncate(part.text, room)
		room -= lipgloss.Width(text)
		line += style(part.color, part.bold || selected).Render(text)
	}
	return line + style(a.theme.text, false).Render(strings.Repeat(" ", max(room, 0)))
}

// pad fills text with spaces to width cells.
func pad(text string, width int) string {
	if gap := width - lipgloss.Width(text); gap > 0 {
		return text + strings.Repeat(" ", gap)
	}
	return text
}

// fit cuts or pads text, which may be styled, to exactly width cells.
func fit(text string, width int) string { return pad(truncate(text, width), width) }

// window is where a list of total rows starts in a room of size rows, with
// the row cursor in view.
func window(total, size, cursor int) int {
	return min(max(cursor-size/2, 0), max(total-size, 0))
}

// scrolled cuts lines to a room of size lines from offset on, and says how
// many are hidden. The offset is brought into range.
func scrolled(lines []string, size int, offset *int) ([]string, string) {
	*offset = min(max(*offset, 0), max(len(lines)-size, 0))
	above, below := *offset, max(len(lines)-size-*offset, 0)
	note := ""
	switch {
	case above > 0 && below > 0:
		note = fmt.Sprintf("↑ %d more · ↓ %d more", above, below)
	case above > 0:
		note = fmt.Sprintf("↑ %d more", above)
	case below > 0:
		note = fmt.Sprintf("↓ %d more", below)
	}
	return lines[above : len(lines)-below], note
}

// box is a bordered box of exactly width by height cells, with title in its
// top border and note in its bottom border. Lines that do not fit are cut.
func (a *app) box(title, note string, lines []string, width, height int, focused bool) string {
	border, name := a.theme.fg(a.theme.border), a.theme.fg(a.theme.muted)
	if focused {
		border, name = a.theme.fg(a.theme.accent), a.theme.bold(a.theme.accent)
	}
	rule := func(cells int) string { return strings.Repeat("─", max(cells, 0)) }
	top, bottom := border.Render("╭"+rule(width-2)+"╮"), border.Render("╰"+rule(width-2)+"╯")
	if title != "" {
		title = truncate(title, width-6)
		top = border.Render("╭─ ") + name.Render(title) + border.Render(" "+rule(width-5-lipgloss.Width(title))+"╮")
	}
	if note != "" {
		note = truncate(note, width-6)
		bottom = border.Render("╰"+rule(width-5-lipgloss.Width(note))+" ") + a.muted(note) + border.Render(" ─╯")
	}
	out := []string{top}
	for index := range max(height-2, 0) {
		line := ""
		if index < len(lines) {
			line = lines[index]
		}
		out = append(out, border.Render("│ ")+fit(line, width-4)+border.Render(" │"))
	}
	return strings.Join(append(out, bottom), "\n")
}

// columns puts two blocks of the same height side by side.
func columns(left, right string) string {
	return lipgloss.JoinHorizontal(lipgloss.Top, left, " ", right)
}
