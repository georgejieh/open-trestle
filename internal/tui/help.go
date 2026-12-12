package tui

// screenKeys are all keys of a screen, for the help. The discussion has no
// entry, since ? types there.
var screenKeys = map[screenID][]key{
	screenHome: {
		{"r", "review this branch, or show the review that runs"},
		{"f", "open the findings of the last review"},
		{"↑ ↓", "choose a recent review"},
		{"enter", "open its findings"},
		{"s", "set up or check this repository (yu init)"},
		{"k", "manage API keys (yu keys)"},
		{"u", "show spending and limits (yu usage)"},
		{"d", "run the doctor checks"},
		{"U", "update Da Yu, when there is a newer release"},
		{"/", "list every action; type to filter, enter runs one"},
		{"esc", "close the notice of a review that did not run"},
		{"q", "quit"},
	},
	screenStart: {
		{"↑ ↓", "choose what to review"},
		{"enter", "start the review"},
		{"b, h", "type the base or the head of a review of two commits"},
		{"n", "write a note for the reviewers"},
		{"c", "turn the repository checks on or off"},
		{"m", "turn the model-written checks on or off"},
		{"esc", "go back without starting"},
	},
	screenReview: {
		{"h", "go to the home screen; the review keeps running"},
		{"esc", "stop the review (asks first)"},
	},
	screenFindings: {
		{"↑ ↓, j k", "choose a finding"},
		{"pgup, pgdn", "scroll the finding"},
		{"a", "discuss the finding with the checker"},
		{"a, then ctrl+l", "save your last message there as a learning"},
		{"o", "open the file in your editor"},
		{"c", "copy the suggested fix"},
		{"b", "copy the finding as a brief for a coding agent"},
		{"B", "copy the whole review as a brief"},
		{"i", "ignore the finding in later reviews, with a reason, or reopen it"},
		{"t", "show or hide the model-written test"},
		{"v", "list standard, serious or all findings"},
		{"/", "list every action; type to filter, enter runs one"},
		{"esc", "go back"},
	},
	screenDoctor: {
		{"↑ ↓, pgup, pgdn", "scroll"},
		{"r", "run the checks again"},
		{"s", "set up or check this repository (yu init)"},
		{"esc", "go back"},
	},
}

// helpView lists the keys of the current screen.
func (a *app) helpView() string {
	var lines []string
	for _, k := range append(append([]key{}, screenKeys[a.current]...), key{"ctrl+c", "quit; during a review, stop it"}) {
		lines = append(lines, a.theme.bold(a.theme.accent).Render(pad(k.key, 17))+a.plain(k.action))
	}
	return a.screen(a.header("Keys", ""), a.box("Keys on this screen", "", lines, a.inner(), min(len(lines)+2, a.rows()), true), a.footer([]key{{"any key", "close"}}, ""))
}
