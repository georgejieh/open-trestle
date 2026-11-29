package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// key is one key hint of the footer.
type key struct{ key, action string }

// bar is the one-line header or footer: left and right, padded to width.
func (a *app) bar(left, right string) string {
	gap := a.width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return truncate(left, a.width)
	}
	return left + strings.Repeat(" ", gap) + right
}

// header is the top line: the product, what the screen shows, and a detail.
func (a *app) header(title, detail string) string {
	left := a.theme.bold(a.theme.accent).Render("◆ Open Trestle") + "  " + a.theme.fg(a.theme.text).Render(title)
	return a.bar(" "+left, a.theme.fg(a.theme.muted).Render(detail)+" ")
}

// footer is the bottom line of key hints, with a status on the right. The
// status comes first; hints that do not fit beside it are left out from the
// end, but the last one, which leaves the screen, stays while it fits.
func (a *app) footer(keys []key, status string) string {
	status = truncate(status, a.width-2)
	room := a.width - 2
	if status != "" {
		room -= lipgloss.Width(status) + 2
	}
	hints := make([]string, 0, len(keys))
	for _, k := range keys {
		hints = append(hints, a.theme.fg(a.theme.text).Render(k.key)+" "+a.theme.fg(a.theme.muted).Render(k.action))
	}
	for len(hints) > 1 && lipgloss.Width(strings.Join(hints, "  ")) > room {
		hints = append(hints[:len(hints)-2], hints[len(hints)-1])
	}
	left := strings.Join(hints, "  ")
	if lipgloss.Width(left) > room {
		left = ""
	}
	return a.bar(" "+left, a.theme.fg(a.theme.muted).Render(status)+" ")
}

// screen joins header, body and footer to the full height, cutting a body
// that is too tall.
func (a *app) screen(header, body, footer string) string {
	height := max(a.height-2, 1)
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	return header + "\n" + strings.Join(lines, "\n") + "\n" + footer
}

// truncate cuts text, which may be styled, to width cells, ending in an
// ellipsis when cut.
func truncate(text string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(text, width, "…")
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

// pad fills text with spaces to width cells.
func pad(text string, width int) string {
	if gap := width - lipgloss.Width(text); gap > 0 {
		return text + strings.Repeat(" ", gap)
	}
	return text
}

// fit cuts or pads text, which may be styled, to exactly width cells.
func fit(text string, width int) string { return pad(truncate(text, width), width) }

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
		bottom = border.Render("╰"+rule(width-5-lipgloss.Width(note))+" ") + a.theme.fg(a.theme.muted).Render(note) + border.Render(" ─╯")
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
