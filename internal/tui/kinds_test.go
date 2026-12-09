package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/georgejieh/da-yu/internal/reviewapp"
)

// kindHome is a ready home whose last commit cannot be reviewed.
func kindHome() reviewapp.Home {
	home := readyHome()
	summary := "the commits on fix/divide since its merge base with main"
	home.Choice = &reviewapp.ReviewChoice{Auto: reviewapp.KindBranch, Summary: summary, Reason: "Chosen because HEAD has commits since its merge base with main.", Kinds: []reviewapp.KindChoice{
		{Kind: reviewapp.KindBranch, Available: true, Summary: summary},
		{Kind: reviewapp.KindLastCommit, Reason: "HEAD (1111111) is the first commit in this repository, so there is no earlier commit to compare it with."},
		{Kind: reviewapp.KindCommits, Available: true},
	}}
	return home
}

// The chooser shows the automatic choice first with its reason, then each
// kind; Enter starts the automatic choice as it stands.
func TestTheChooserShowsTheAutomaticChoiceFirst(t *testing.T) {
	backend := &fakeBackend{home: kindHome()}
	a := newTestApp(t, backend)
	a.Update(press("r"))
	wantAll(t, view(a), "What to review", "Automatic", "the commits on fix/divide since its merge base with main", "Chosen because HEAD has commits since its merge base with main.", "This branch", "Last commit", "is the first commit in this repository", "Two commits", "Uncommitted changes are not included.", "↑ ↓ choose")
	a.Update(press("enter"))
	if len(backend.requests) != 1 || backend.requests[0] != (reviewapp.ReviewRequest{Checks: "run"}) || a.current != screenReview {
		t.Fatalf("requests %+v, screen %d", backend.requests, a.current)
	}
}

// Up and Down move between the rows and stop at the ends; Esc goes back.
func TestTheChooserMovesBetweenTheKinds(t *testing.T) {
	a := newTestApp(t, &fakeBackend{home: kindHome()})
	a.Update(press("r"))
	a.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if a.kindCursor != 0 {
		t.Fatalf("up from the first row: %d", a.kindCursor)
	}
	for range 5 {
		a.Update(press("down"))
	}
	if a.kindCursor != 3 {
		t.Fatalf("down past the last row: %d", a.kindCursor)
	}
	wantAll(t, view(a), "Base", "press b to type it", "HEAD", "b base", "h head")
	a.Update(press("esc"))
	if a.current != screenHome {
		t.Fatalf("esc left screen %d", a.current)
	}
	a.Update(press("r"))
	if a.kindCursor != 0 {
		t.Fatalf("the chooser opened on row %d", a.kindCursor)
	}
}

// Uncommitted changes, when there are some, have a row of their own that
// starts a review of them, and the note that they are left out goes.
func TestTheChooserOffersUncommittedChanges(t *testing.T) {
	home := kindHome()
	kinds := home.Choice.Kinds
	home.Choice.Kinds = append(kinds[:2:2], reviewapp.KindChoice{Kind: reviewapp.KindUncommitted, Available: true, Summary: "your staged, unstaged and untracked changes against HEAD"}, kinds[2])
	backend := &fakeBackend{home: home}
	a := newTestApp(t, backend)
	a.Update(press("r"))
	screen := view(a)
	wantAll(t, screen, "Uncommitted", "your staged, unstaged and untracked changes against HEAD", "Two commits")
	if strings.Contains(screen, "Uncommitted changes are not included.") {
		t.Fatalf("the chooser says uncommitted changes are left out while it offers them:\n%s", screen)
	}
	for range 3 {
		a.Update(press("down"))
	}
	a.Update(press("enter"))
	if len(backend.requests) != 1 || backend.requests[0] != (reviewapp.ReviewRequest{Kind: reviewapp.KindUncommitted, Checks: "run"}) {
		t.Fatalf("requests %+v", backend.requests)
	}
}

// After a finished review of the branch, the review of the commits since it
// has a row of its own, first, that starts it.
func TestTheChooserOffersTheReviewSinceYourLast(t *testing.T) {
	home := kindHome()
	summary := "the 2 commits since your review of 3f2a9c1b0d4e (open findings carried: 3)"
	home.Choice.Auto, home.Choice.Summary = reviewapp.KindSinceLast, summary
	home.Choice.Kinds = append([]reviewapp.KindChoice{{Kind: reviewapp.KindSinceLast, Available: true, Summary: summary}}, home.Choice.Kinds...)
	backend := &fakeBackend{home: home}
	a := newTestApp(t, backend)
	a.Update(press("r"))
	wantAll(t, view(a), "Since review", summary, "This branch")
	a.Update(press("down"))
	a.Update(press("enter"))
	if len(backend.requests) != 1 || backend.requests[0] != (reviewapp.ReviewRequest{Kind: reviewapp.KindSinceLast, Checks: "run"}) {
		t.Fatalf("requests %+v", backend.requests)
	}
}

// A kind that cannot run now does not start.
func TestAnUnavailableKindDoesNotStart(t *testing.T) {
	backend := &fakeBackend{home: kindHome()}
	a := newTestApp(t, backend)
	a.Update(press("r"))
	a.Update(press("down"))
	a.Update(press("down"))
	a.Update(press("enter"))
	if len(backend.requests) != 0 || a.current != screenStart || a.status != "this review cannot run now: choose another" {
		t.Fatalf("requests %+v, screen %d, status %q", backend.requests, a.current, a.status)
	}
}

// Each kind starts with its own request; two commits ask for a base first.
func TestEachKindStartsItsReview(t *testing.T) {
	backend := &fakeBackend{home: kindHome()}
	a := newTestApp(t, backend)
	a.Update(press("r"))
	a.Update(press("down"))
	a.Update(press("enter"))
	if len(backend.requests) != 1 || backend.requests[0].Kind != reviewapp.KindBranch {
		t.Fatalf("branch: %+v", backend.requests)
	}
	backend.run.Finish(reviewapp.Result{Code: 3, Problem: "stopped"})
	run(a, a.watch(a.run, 0))

	a.Update(press("r"))
	for range 3 {
		a.Update(press("down"))
	}
	a.Update(press("enter"))
	if len(backend.requests) != 1 || a.editing != &a.base {
		t.Fatalf("two commits without a base started %+v", backend.requests)
	}
	typeText(a, "main")
	a.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if a.editing != &a.head {
		t.Fatal("tab did not move to the head")
	}
	a.Update(tea.PasteMsg{Content: "fix/ divide\n"})
	if a.View().Cursor == nil {
		t.Fatal("no cursor while the head is typed")
	}
	a.Update(press("enter"))
	if a.editing != nil {
		t.Fatal("enter did not end typing the head")
	}
	wantAll(t, view(a), "main", "fix/divide")
	a.Update(press("enter"))
	want := reviewapp.ReviewRequest{Kind: reviewapp.KindCommits, Base: "main", Head: "fix/divide", Checks: "run"}
	if len(backend.requests) != 2 || backend.requests[1] != want {
		t.Fatalf("two commits: %+v", backend.requests)
	}
}
