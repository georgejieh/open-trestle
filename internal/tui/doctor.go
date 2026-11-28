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
		a.doctorOffset += max(a.height-4, 1)
	case "pgup":
		a.doctorOffset = max(a.doctorOffset-max(a.height-4, 1), 0)
	}
	return nil
}

func (a *app) doctorView() string {
	header := a.header("Doctor", "checks the install, the repository, the setup and the keys")
	inner := a.width - 2
	keys := []key{{"↑↓", "scroll"}, {"r", "run again"}, {"s", "setup"}, {"esc", "back"}}
	if a.checking {
		return a.screen(header, indent(a.theme.fg(a.theme.muted).Render("Checking…"), 2), a.footer(keys, ""))
	}
	var lines []string
	problems := 0
	for _, section := range a.doctor {
		lines = append(lines, a.theme.bold(a.theme.text).Render(section.Title))
		for _, row := range section.Rows {
			if row.State == "fail" {
				problems++
			}
			value := wrap(row.Value, inner-24)
			lines = append(lines, "  "+a.theme.state(row.State)+" "+a.theme.fg(a.theme.muted).Render(pad(row.Label, 16))+a.theme.fg(a.theme.text).Render(value[0]))
			for _, more := range value[1:] {
				lines = append(lines, strings.Repeat(" ", 20)+a.theme.fg(a.theme.text).Render(more))
			}
			for _, next := range row.Next {
				lines = append(lines, strings.Repeat(" ", 20)+a.theme.fg(a.theme.accent).Render("→ "+next))
			}
		}
		lines = append(lines, "")
	}
	status := "no problems"
	if problems == 1 {
		status = "1 problem"
	} else if problems > 1 {
		status = fmt.Sprintf("%d problems", problems)
	}
	a.doctorOffset = min(a.doctorOffset, max(len(lines)-(a.height-2), 0))
	return a.screen(header, indent(strings.Join(lines[a.doctorOffset:], "\n"), 1), a.footer(keys, status))
}
