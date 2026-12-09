package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/georgejieh/da-yu/internal/reviewapp"
)

// kindRow is one row of the kinds of review: the kind it asks for (empty for
// the automatic choice), its name, what it reviews, and why it cannot run.
type kindRow struct {
	kind, name, detail, reason string
	available                  bool
}

// kindNames name the kinds of review the chooser offers.
var kindNames = map[string]string{
	reviewapp.KindSinceLast:   "Since review",
	reviewapp.KindBranch:      "This branch",
	reviewapp.KindLastCommit:  "Last commit",
	reviewapp.KindUncommitted: "Uncommitted",
	reviewapp.KindCommits:     "Two commits",
}

// kindNameWidth is the column of the kinds' names.
const kindNameWidth = 14

// kindRows are the automatic choice and the kinds the home offers, or none
// when the home does not say.
func (a *app) kindRows() []kindRow {
	choice := a.home.Choice
	if choice == nil {
		return nil
	}
	rows := []kindRow{{name: "Automatic", detail: choice.Summary, reason: choice.Problem, available: choice.Auto != ""}}
	for _, kind := range choice.Kinds {
		name, ok := kindNames[kind.Kind]
		if !ok {
			continue
		}
		detail := kind.Summary
		if kind.Kind == reviewapp.KindCommits {
			detail = "the base and head you type"
		}
		rows = append(rows, kindRow{kind: kind.Kind, name: name, detail: detail, reason: kind.Reason, available: kind.Available})
	}
	return rows
}

// commitsSelected reports that the selected row is a review of two commits.
func (a *app) commitsSelected(rows []kindRow) bool {
	return a.kindCursor < len(rows) && rows[a.kindCursor].kind == reviewapp.KindCommits
}

// kindLines are the kinds of review, the reason of the automatic choice under
// it, and the base and head under a selected review of two commits. selected
// is the line of the selected row, and caret where typing goes in the lines
// while a commit is edited.
func (a *app) kindLines(width int) (lines []string, selected int, caret *tea.Position) {
	room := width - 2 - kindNameWidth
	blank := strings.Repeat(" ", 2+kindNameWidth)
	offered := false
	for index, row := range a.kindRows() {
		offered = offered || row.kind == reviewapp.KindUncommitted
		text, name, detail := row.detail, a.theme.text, a.theme.muted
		if !row.available {
			text, name, detail = row.reason, a.theme.faint, a.theme.faint
		}
		wrapped := wrap(text, room)
		if index == a.kindCursor {
			selected = len(lines)
		}
		lines = append(lines, a.row(index == a.kindCursor, width, span{pad(row.name, kindNameWidth), name, true}, span{wrapped[0], detail, false}))
		for _, line := range wrapped[1:] {
			lines = append(lines, blank+a.theme.fg(detail).Render(line))
		}
		if index == 0 && row.available && a.home.Choice.Reason != "" {
			for _, line := range wrap(a.home.Choice.Reason, room) {
				lines = append(lines, blank+a.muted(line))
			}
		}
		if index == a.kindCursor && row.kind == reviewapp.KindCommits {
			for _, field := range []struct {
				label string
				box   *textBox
			}{{"Base", &a.base}, {"Head", &a.head}} {
				shown, at, column := field.box.view(room)
				value := a.plain(shown[at])
				switch {
				case field.box == a.editing:
					caret = &tea.Position{X: 2 + kindNameWidth + column, Y: len(lines)}
				case field.box.text == "" && field.box == &a.head:
					value = a.muted("HEAD")
				case field.box.text == "":
					value = a.muted("press b to type it")
				}
				lines = append(lines, "  "+a.muted(pad(field.label, kindNameWidth))+value)
			}
		}
	}
	// With uncommitted changes, their own row says how to include them.
	if len(lines) > 0 && !offered {
		lines = append(lines, a.muted("Uncommitted changes are not included."))
	}
	return lines, selected, caret
}
