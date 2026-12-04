package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

// A front end's kind of review picks the same flags as `trestle review`.
func TestReviewKindOptionsMapTheRequest(t *testing.T) {
	for name, test := range map[string]struct {
		request reviewapp.ReviewRequest
		want    latestReviewOptions
		problem string
	}{
		"automatic":         {},
		"branch":            {request: reviewapp.ReviewRequest{Kind: reviewapp.KindBranch}, want: latestReviewOptions{branch: true}},
		"last commit":       {request: reviewapp.ReviewRequest{Kind: reviewapp.KindLastCommit}, want: latestReviewOptions{lastCommit: true}},
		"two commits":       {request: reviewapp.ReviewRequest{Kind: reviewapp.KindCommits, Base: " main ", Head: "feature"}, want: latestReviewOptions{base: "main", head: "feature"}},
		"head is HEAD":      {request: reviewapp.ReviewRequest{Kind: reviewapp.KindCommits, Base: "main"}, want: latestReviewOptions{base: "main"}},
		"no base":           {request: reviewapp.ReviewRequest{Kind: reviewapp.KindCommits, Head: "feature"}, problem: "needs a base commit"},
		"base with no kind": {request: reviewapp.ReviewRequest{Base: "main"}, problem: "only for a review of two commits"},
		"head with branch":  {request: reviewapp.ReviewRequest{Kind: reviewapp.KindBranch, Head: "feature"}, problem: "only for a review of two commits"},
		"unknown kind":      {request: reviewapp.ReviewRequest{Kind: "everything"}, problem: `no kind of review named "everything"`},
	} {
		t.Run(name, func(t *testing.T) {
			got, problem := reviewKindOptions(test.request)
			if test.problem != "" {
				if !strings.Contains(problem, test.problem) {
					t.Fatalf("problem %q, want %q", problem, test.problem)
				}
				return
			}
			if problem != "" || got.branch != test.want.branch || got.lastCommit != test.want.lastCommit || got.base != test.want.base || got.head != test.want.head {
				t.Fatalf("options %+v, problem %q; want %+v", got, problem, test.want)
			}
		})
	}
}

// A front end's review runs the kind it asks for, and a request that names
// no usable kind sends nothing.
func TestServiceReviewRunsTheRequestedKind(t *testing.T) {
	checkout := latestChangeCheckout(t)
	latestChangeSetup(t, checkout)
	transport := latestFixtureTransport(t)
	resolved, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatal(err)
	}
	_, refused := waitRun(t, startServiceReview(context.Background(), resolved, reviewapp.ReviewRequest{Kind: reviewapp.KindCommits, Checks: "skip"}))
	if refused.Code != 2 || refused.Review != nil || !strings.Contains(refused.Problem, "needs a base commit") || len(transport.payloads) != 0 {
		t.Fatalf("two commits without a base: %+v, %d payloads", refused, len(transport.payloads))
	}
	for _, request := range []reviewapp.ReviewRequest{
		{Kind: reviewapp.KindLastCommit, Checks: "skip"},
		{Kind: reviewapp.KindCommits, Base: "base", Checks: "skip"},
	} {
		_, result := waitRun(t, startServiceReview(context.Background(), resolved, request))
		if result.Code != 4 || result.Review == nil || result.Review.Kind != request.Kind {
			t.Fatalf("%s: %+v", request.Kind, result)
		}
	}
}

// The home says what an automatic review covers and why, and which kinds can
// run, with the reason of those that cannot.
func TestAppReviewChoiceSaysWhatEachKindReviews(t *testing.T) {
	ctx := t.Context()

	feature := kindRepository(t, "main")
	kindCommit(t, feature, "fork point")
	checkoutGit(t, feature, "checkout", "-q", "-b", "feature")
	kindCommit(t, feature, "work")
	choice := appReviewChoice(ctx, feature)
	if choice.Auto != reviewapp.KindBranch || choice.Summary != "the commits on feature since its merge base with main" || choice.Reason != "Chosen because HEAD has commits since its merge base with main." || choice.Problem != "" {
		t.Fatalf("feature branch: %+v", choice)
	}
	if len(choice.Kinds) != 3 || choice.Kinds[0].Kind != reviewapp.KindBranch || choice.Kinds[1].Kind != reviewapp.KindLastCommit || choice.Kinds[2].Kind != reviewapp.KindCommits {
		t.Fatalf("kinds %+v", choice.Kinds)
	}
	for _, kind := range choice.Kinds {
		if !kind.Available || kind.Reason != "" {
			t.Fatalf("on a feature branch %s cannot run: %+v", kind.Kind, kind)
		}
	}
	if choice.Kinds[1].Summary != "the last commit, HEAD against its first parent" {
		t.Fatalf("last commit summary %q", choice.Kinds[1].Summary)
	}

	tip := kindRepository(t, "main")
	kindCommit(t, tip, "first")
	kindCommit(t, tip, "second")
	choice = appReviewChoice(ctx, tip)
	if choice.Auto != reviewapp.KindLastCommit || choice.Reason != "Chosen because HEAD has no commits since its merge base with main." {
		t.Fatalf("tip of main: %+v", choice)
	}
	if branch := choice.Kinds[0]; branch.Available || !strings.HasSuffix(branch.Reason, "has no commits since its merge base with main, so the branch has no change of its own.") || !choice.Kinds[1].Available {
		t.Fatalf("tip of main kinds: %+v", choice.Kinds)
	}

	root := kindRepository(t, "main")
	kindCommit(t, root, "only")
	choice = appReviewChoice(ctx, root)
	if choice.Auto != "" || !strings.HasSuffix(choice.Problem, "is the first commit in this repository, so there is no earlier commit to compare it with.") {
		t.Fatalf("root commit: %+v", choice)
	}
	if last := choice.Kinds[1]; last.Available || last.Reason != choice.Problem || !choice.Kinds[2].Available {
		t.Fatalf("root commit kinds: %+v", choice.Kinds)
	}
}
