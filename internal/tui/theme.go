package tui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

type colorValue = color.Color

// theme is the app's palette by meaning, for a dark or a light terminal.
// Colors that must be told apart also differ in lightness.
type theme struct {
	text, muted, faint, accent, border, selected color.Color
	ok, warn, high, low                          color.Color
}

func newTheme(dark bool) theme {
	if dark {
		return theme{
			text: lipgloss.Color("#dfe8ea"), muted: lipgloss.Color("#8ea3aa"), faint: lipgloss.Color("#4f646b"),
			accent: lipgloss.Color("#77b7ff"), border: lipgloss.Color("#2c3e45"), selected: lipgloss.Color("#1c2e35"),
			ok: lipgloss.Color("#6cc49a"), warn: lipgloss.Color("#e6c25a"), high: lipgloss.Color("#ff9e66"), low: lipgloss.Color("#8ab4d6"),
		}
	}
	return theme{
		text: lipgloss.Color("#1b2a30"), muted: lipgloss.Color("#5a6c72"), faint: lipgloss.Color("#9aa9ae"),
		accent: lipgloss.Color("#1c5da8"), border: lipgloss.Color("#c9d2cf"), selected: lipgloss.Color("#dce8f6"),
		ok: lipgloss.Color("#2f6b4f"), warn: lipgloss.Color("#7a5000"), high: lipgloss.Color("#a6461b"), low: lipgloss.Color("#2d5878"),
	}
}

func (t theme) fg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

func (t theme) bold(c color.Color) lipgloss.Style { return t.fg(c).Bold(true) }

// panel is a bordered box of the given outer width.
func (t theme) panel(width int) lipgloss.Style {
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(t.border).Padding(0, 1).Width(width)
}

// severity colors a finding's severity.
func (t theme) severity(level string) color.Color {
	switch level {
	case "high":
		return t.high
	case "medium":
		return t.warn
	case "low":
		return t.low
	}
	return t.muted
}

// severityLabel is a finding's severity as a word.
func (t theme) severityLabel(finding reviewapp.Finding) string {
	return t.bold(t.severity(finding.Severity)).Render(strings.ToUpper(finding.Severity))
}

// verdict colors a checker verdict.
func (t theme) verdict(verdict string) color.Color {
	switch verdict {
	case "stands":
		return t.high
	case "withdrawn":
		return t.ok
	}
	return t.warn
}

// state marks a status row.
func (t theme) state(state string) string {
	switch state {
	case "ok":
		return t.fg(t.ok).Render("✓")
	case "attention":
		return t.fg(t.warn).Render("!")
	case "fail":
		return t.fg(t.high).Render("✗")
	}
	return t.fg(t.muted).Render("·")
}
