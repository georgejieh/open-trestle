package tui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

// theme is the app's palette by meaning. Text has the terminal's own color.
// Nothing is told by color alone: without colors every mark, word and the
// selection bar stay.
type theme struct {
	text, muted, faint, accent, border color.Color
	ok, warn, high, low                color.Color
	// selected is the background of the selected row, or nil for none.
	selected color.Color
}

// newTheme is the palette for a dark or a light terminal. With basic set it
// uses the terminal's own 16 colors.
func newTheme(dark, basic bool) theme {
	text := lipgloss.NoColor{}
	switch {
	case basic && dark:
		return theme{text: text, muted: lipgloss.White, faint: lipgloss.BrightBlack, accent: lipgloss.BrightCyan, border: lipgloss.BrightBlack, ok: lipgloss.BrightGreen, warn: lipgloss.BrightYellow, high: lipgloss.BrightRed, low: lipgloss.BrightBlue}
	case basic:
		return theme{text: text, muted: lipgloss.BrightBlack, faint: lipgloss.BrightBlack, accent: lipgloss.Blue, border: lipgloss.BrightBlack, ok: lipgloss.Green, warn: lipgloss.Magenta, high: lipgloss.Red, low: lipgloss.Blue}
	case dark:
		return theme{
			text: text, muted: lipgloss.Color("#8ea3aa"), faint: lipgloss.Color("#5f767e"),
			accent: lipgloss.Color("#77b7ff"), border: lipgloss.Color("#3a4f57"), selected: lipgloss.Color("#1c2e35"),
			ok: lipgloss.Color("#6cc49a"), warn: lipgloss.Color("#e6c25a"), high: lipgloss.Color("#ff9e66"), low: lipgloss.Color("#8ab4d6"),
		}
	}
	return theme{
		text: text, muted: lipgloss.Color("#55666c"), faint: lipgloss.Color("#7d8d92"),
		accent: lipgloss.Color("#1c5da8"), border: lipgloss.Color("#b3bfbc"), selected: lipgloss.Color("#dce8f6"),
		ok: lipgloss.Color("#2f6b4f"), warn: lipgloss.Color("#7a5000"), high: lipgloss.Color("#a6461b"), low: lipgloss.Color("#2d5878"),
	}
}

func (t theme) fg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

func (t theme) bold(c color.Color) lipgloss.Style { return t.fg(c).Bold(true) }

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
