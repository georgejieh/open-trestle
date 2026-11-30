package tui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

func pressUp() tea.KeyPressMsg { return tea.KeyPressMsg{Code: tea.KeyUp} }

func pressBackspace() tea.KeyPressMsg { return tea.KeyPressMsg{Code: tea.KeyBackspace} }

func commandKeys(items []homeCommand) []string {
	var out []string
	for _, item := range items {
		out = append(out, item.key)
	}
	return out
}

func TestSlashOpensEveryActionWithItsKey(t *testing.T) {
	a := newTestApp(t, &fakeBackend{home: readyHome()})
	a.Update(press("/"))
	if !a.palette.open {
		t.Fatal("/ did not open the commands")
	}
	screen := view(a)
	wantAll(t, screen, "Commands", "Review this branch", "Open the findings of the last review", "Set up or check this repository", "Manage API keys", "Show spending and limits", "Run the doctor checks", "Show the keys of this screen", "Quit", "type to filter")
	if got := commandKeys(a.paletteItems()); !slices.Equal(got, []string{"r", "f", "s", "k", "u", "d", "?", "q"}) {
		t.Fatalf("the list offers %v", got)
	}
}

func TestCommandsFilterAndMove(t *testing.T) {
	a := newTestApp(t, &fakeBackend{home: readyHome()})
	a.Update(press("/"))
	typeText(a, "SPEN")
	if got := commandKeys(a.paletteItems()); !slices.Equal(got, []string{"u"}) {
		t.Fatalf("SPEN offers %v", got)
	}
	a.Update(pressBackspace())
	a.Update(pressBackspace())
	if got := commandKeys(a.paletteItems()); !slices.Equal(got, []string{"u"}) {
		t.Fatalf("SP offers %v", got)
	}
	a.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if a.palette.filter != "SP " {
		t.Fatalf("a space gave the filter %q", a.palette.filter)
	}
	typeText(a, "zzz")
	wantAll(t, view(a), "Nothing matches.")
	a.Update(press("down"))
	a.Update(pressUp())
	if a.palette.cursor != 0 {
		t.Fatalf("the cursor is at %d with no rows", a.palette.cursor)
	}

	a = newTestApp(t, &fakeBackend{home: readyHome()})
	a.Update(press("/"))
	a.Update(press("down"))
	a.Update(press("down"))
	if items := a.paletteItems(); items[a.palette.cursor].key != "s" {
		t.Fatalf("two rows down is %q", items[a.palette.cursor].key)
	}
	a.Update(pressUp())
	if items := a.paletteItems(); items[a.palette.cursor].key != "f" {
		t.Fatalf("one row back up is %q", items[a.palette.cursor].key)
	}
	for range 20 {
		a.Update(press("down"))
	}
	if a.palette.cursor != len(a.paletteItems())-1 {
		t.Fatalf("the cursor passed the last row: %d", a.palette.cursor)
	}
}

// Enter on a row does what its key does on the home screen.
func TestEnterRunsTheSelectedActionLikeItsKey(t *testing.T) {
	for _, pressed := range []string{"r", "f", "s", "k", "u", "d", "U", "?", "q"} {
		direct := newTestApp(t, &fakeBackend{home: manyReviews()})
		viaList := newTestApp(t, &fakeBackend{home: manyReviews()})
		directCmd := direct.key(pressed)
		viaList.Update(press("/"))
		index := slices.IndexFunc(viaList.paletteItems(), func(command homeCommand) bool { return command.key == pressed })
		if index < 0 {
			t.Fatalf("%s is not in the list", pressed)
		}
		for range index {
			viaList.Update(press("down"))
		}
		_, listCmd := viaList.Update(press("enter"))
		if viaList.palette.open {
			t.Fatalf("%s: the list stays open", pressed)
		}
		if direct.current != viaList.current || direct.helping != viaList.helping || direct.status != viaList.status || (directCmd == nil) != (listCmd == nil) {
			t.Fatalf("%s: the key and the list differ: screen %d and %d, help %v and %v, status %q and %q", pressed, direct.current, viaList.current, direct.helping, viaList.helping, direct.status, viaList.status)
		}
	}
}

func TestEnterRunsTheCommandOfARow(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := newTestApp(t, backend)
	a.Update(press("/"))
	typeText(a, "keys")
	_, cmd := a.Update(press("enter"))
	run(a, cmd)
	if len(backend.commands) != 1 || backend.commands[0][0] != "keys" {
		t.Fatalf("the list ran %v", backend.commands)
	}
	a.Update(press("/"))
	typeText(a, "review this")
	a.Update(press("enter"))
	if a.current != screenStart {
		t.Fatalf("Review this branch left the app on screen %d", a.current)
	}
}

func TestEscClosesTheCommandsWithoutActing(t *testing.T) {
	backend := &fakeBackend{home: readyHome()}
	a := newTestApp(t, backend)
	a.problem = "a problem"
	a.Update(press("/"))
	typeText(a, "q")
	_, cmd := a.Update(press("esc"))
	if cmd != nil || a.palette.open || a.palette.filter != "" || a.current != screenHome || a.problem == "" || len(backend.commands) != 0 {
		t.Fatalf("esc did something: open %v, filter %q, screen %d", a.palette.open, a.palette.filter, a.current)
	}
	a.Update(press("/"))
	if a.palette.filter != "" || a.palette.cursor != 0 {
		t.Fatal("the list reopened with the last filter")
	}
}

func TestTypedKeysFilterInsteadOfActing(t *testing.T) {
	a := newTestApp(t, &fakeBackend{home: readyHome()})
	a.Update(press("/"))
	for _, pressed := range []string{"q", "?", "r"} {
		if _, cmd := a.Update(press(pressed)); cmd != nil || a.helping || a.current != screenHome {
			t.Fatalf("%s acted inside the list", pressed)
		}
	}
	if a.palette.filter != "q?r" {
		t.Fatalf("the filter is %q", a.palette.filter)
	}
}

func TestCommandsOfARepositoryThatIsNotSetUp(t *testing.T) {
	home := reviewapp.Home{Title: "calc", Rows: []reviewapp.Row{{Label: "Setup", Value: "none yet", State: "fail", Next: []string{"trestle init"}}, {Label: "Update", Value: "0.2.0 is available.", State: "attention"}}}
	a := newTestApp(t, &fakeBackend{home: home})
	a.Update(press("/"))
	if got := commandKeys(a.paletteItems()); !slices.Equal(got, []string{"s", "d", "?", "q"}) {
		t.Fatalf("an unset repository offers %v", got)
	}
	wantAll(t, view(a), "Set up or check this repository", "Run the doctor checks")
	if strings.Contains(view(a), "Review this branch") {
		t.Fatal("the list offers a review of an unset repository")
	}
}

func TestUpdateRowOnlyWithANewerRelease(t *testing.T) {
	a := newTestApp(t, &fakeBackend{home: readyHome()})
	a.Update(press("/"))
	if slices.Contains(commandKeys(a.paletteItems()), "U") {
		t.Fatal("the list offers an update with none available")
	}
	a = newTestApp(t, &fakeBackend{home: manyReviews()})
	a.Update(press("/"))
	if !slices.Contains(commandKeys(a.paletteItems()), "U") {
		t.Fatal("the list lacks the update that is available")
	}
}

func TestHomeFooterNamesTheCommandsKey(t *testing.T) {
	a := newTestApp(t, &fakeBackend{home: readyHome()})
	wantAll(t, view(a), "r review", "f findings", "s setup", "d doctor", "/ commands", "? help", "q quit")
}
