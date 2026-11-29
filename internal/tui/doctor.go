package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

func (a *app) loadDoctor() tea.Cmd {
	return func() tea.Msg { return doctorMsg(a.backend.Doctor(a.ctx)) }
}

func (a *app) doctorKey(pressed string) tea.Cmd {
	switch pressed {
	case "esc", "q":
		a.current = screenHome
		return a.loadHome()
	case "r":
		if !a.checking {
			a.checking = true
			return a.loadDoctor()
		}
	case "s":
		return a.runCommand("init")
	case "down", "j":
		a.doctorOffset++
	case "up", "k":
		a.doctorOffset = max(a.doctorOffset-1, 0)
	case "pgdown", "space":
		a.doctorOffset += max(a.rows()-2, 1)
	case "pgup":
		a.doctorOffset = max(a.doctorOffset-max(a.rows()-2, 1), 0)
	}
	return nil
}

func (a *app) doctorView() string {
	width := a.inner() - 1
	var lines []string
	problems := 0
	for index, section := range a.doctor {
		if index > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, a.theme.bold(a.theme.text).Render(truncate(section.Title, width)))
		for _, row := range section.Rows {
			if row.State == "fail" {
				problems++
			}
			lines = append(lines, a.field(a.theme.state(row.State), row.Label, row.Value, 14, width)...)
			for _, next := range row.Next {
				lines = append(lines, a.command(next, 18, width)...)
			}
		}
	}
	status := "no problems"
	if problems == 1 {
		status = "1 problem"
	} else if problems > 1 {
		status = fmt.Sprintf("%d problems", problems)
	}
	if a.checking {
		status = "checking…"
		if len(lines) == 0 {
			lines = a.paragraph("Checking the install, the repository, the setup and the keys…", a.theme.muted, width)
		}
	}
	shown, note := scrolled(lines, a.rows(), &a.doctorOffset)
	if a.status != "" {
		note = a.status
	}
	keys := []key{{"↑↓", "scroll"}, {"r", "run again"}, {"s", "setup"}, {"?", "help"}, {"esc", "back"}}
	return a.screen(a.header("Doctor", status), strings.Join(shown, "\n"), a.footer(keys, note))
}
