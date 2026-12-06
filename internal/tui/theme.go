package tui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

// theme is the app's palette by meaning: ink, with cyan for actions and
// selection and magenta for work in progress. Text has the terminal's own
// color. Nothing is told by color alone: without colors every mark, word and
// the selection bar stay.
type theme struct {
	text, muted, faint, accent, run, border color.Color
	ok, warn, high, low                     color.Color
	// selected is the background of the selected row, or nil for none.
	selected color.Color
}

// newTheme is the palette for a dark or a light terminal, from the web UI's
// tokens (ui/src/styles.css). With basic set it uses the terminal's own 16
// colors.
func newTheme(dark, basic bool) theme {
	text := lipgloss.NoColor{}
	switch {
	case basic && dark:
		return theme{text: text, muted: lipgloss.White, faint: lipgloss.BrightBlack, accent: lipgloss.BrightCyan, run: lipgloss.BrightMagenta, border: lipgloss.BrightBlack, ok: lipgloss.BrightGreen, warn: lipgloss.BrightYellow, high: lipgloss.BrightRed, low: lipgloss.BrightBlue}
	case basic:
		return theme{text: text, muted: lipgloss.BrightBlack, faint: lipgloss.BrightBlack, accent: lipgloss.Cyan, run: lipgloss.Magenta, border: lipgloss.BrightBlack, ok: lipgloss.Green, warn: lipgloss.Yellow, high: lipgloss.Red, low: lipgloss.Blue}
	case dark:
		return theme{
			text: text, muted: lipgloss.Color("#9ea3bd"), faint: lipgloss.Color("#9095b3"),
			accent: lipgloss.Color("#3be4dc"), run: lipgloss.Color("#ff5fd2"), border: lipgloss.Color("#5f6699"), selected: lipgloss.Color("#10303a"),
			ok: lipgloss.Color("#5edc9a"), warn: lipgloss.Color("#f2c94c"), high: lipgloss.Color("#ff8a73"), low: lipgloss.Color("#9aa6c8"),
		}
	}
	return theme{
		text: text, muted: lipgloss.Color("#565b74"), faint: lipgloss.Color("#61667f"),
		accent: lipgloss.Color("#00776d"), run: lipgloss.Color("#b0177f"), border: lipgloss.Color("#80859c"), selected: lipgloss.Color("#d9f4f1"),
		ok: lipgloss.Color("#1d7445"), warn: lipgloss.Color("#825c00"), high: lipgloss.Color("#b42318"), low: lipgloss.Color("#4b5876"),
	}
}

// reversed is a color drawn as the background, behind the text.
type reversed struct{ color.Color }

func (t theme) fg(c color.Color) lipgloss.Style {
	if r, ok := c.(reversed); ok {
		return lipgloss.NewStyle().Foreground(r.Color).Reverse(true)
	}
	return lipgloss.NewStyle().Foreground(c)
}

func (t theme) bold(c color.Color) lipgloss.Style { return t.fg(c).Bold(true) }

// severity colors a finding's severity: critical in the high color reversed,
// so it differs from high without color too.
func (t theme) severity(level string) color.Color {
	switch level {
	case "critical":
		return reversed{t.high}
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
