package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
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

// footer is the bottom line of key hints, with a status on the right.
func (a *app) footer(keys []key, status string) string {
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, a.theme.fg(a.theme.text).Render(k.key)+" "+a.theme.fg(a.theme.muted).Render(k.action))
	}
	return a.bar(" "+strings.Join(parts, "  "), a.theme.fg(a.theme.muted).Render(status)+" ")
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

// truncate cuts text to width cells, ending in an ellipsis when cut.
func truncate(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(text) <= width {
		return text
	}
	runes := []rune(text)
	for len(runes) > 0 && lipgloss.Width(string(runes))+1 > width {
		runes = runes[:len(runes)-1]
	}
	return string(runes) + "…"
}

// wrap breaks plain text into lines of at most width cells, keeping its own
// line breaks.
func wrap(text string, width int) []string {
	if width < 8 {
		width = 8
	}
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
				runes := []rune(line)
				lines = append(lines, string(runes[:width]))
				line = string(runes[width:])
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
