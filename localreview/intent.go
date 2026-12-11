package localreview

import (
	"context"
	"errors"

	"github.com/georgejieh/da-yu/internal/evidence"
	"github.com/georgejieh/da-yu/internal/review"
	"github.com/georgejieh/da-yu/internal/scm"
)

var errCommitIntentScope = errors.New("commit intent outside the session repository")

// commitIntentSource reads the commit messages of a direct review's range,
// base..head, from the session's own verified Git object store: the objects
// source acquisition read. The text is untrusted repository data; the context
// handler carries it as the packet's stated_intent, never as instructions,
// with the reviewer's note and the linked issues read when there are any.
// The head built from uncommitted changes, when set, is left out: nobody
// wrote its message.
type commitIntentSource struct {
	objects     *scm.LocalGitObjectStore
	repository  evidence.RepositoryIdentity
	note        string
	issues      []review.LinkedIssue
	uncommitted evidence.RevisionIdentity
}

// commitIntentSourceIdentity versions the reader and its bounds; it is bound
// into the context handler identity, so a change here fails planned runs
// closed.
var commitIntentSourceIdentity = digest("da-yu/local-git-commit-intent/v1:range-walk-1024:message-prefix-4096")

func (commitIntentSource) Identity() string { return commitIntentSourceIdentity }

func (s commitIntentSource) StatedIntent(ctx context.Context, repository evidence.RepositoryIdentity, base, head evidence.RevisionIdentity) (review.StatedIntent, error) {
	if s.objects == nil || repository.Identity() != s.repository.Identity() {
		return review.StatedIntent{}, errCommitIntentScope
	}
	commits, err := s.objects.ReadCommitRange(ctx, base, head)
	if err != nil {
		return review.StatedIntent{}, err
	}
	values := make([]review.IntentCommit, 0, len(commits.Commits))
	for _, commit := range commits.Commits {
		if s.uncommitted != (evidence.RevisionIdentity{}) && commit.Revision.Identity() == s.uncommitted.Identity() {
			continue
		}
		values = append(values, review.IntentCommit{CommitID: commit.Revision.Digest(), Message: commit.Message, MessageBytes: commit.MessageBytes})
	}
	intent, err := review.NewStatedIntent(values, commits.Incomplete)
	if err != nil {
		return review.StatedIntent{}, err
	}
	if intent, err = intent.WithReviewerNote(s.note); err != nil {
		return review.StatedIntent{}, err
	}
	return intent.WithLinkedIssues(s.issues)
}
