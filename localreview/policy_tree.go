package localreview

import (
	"context"
	"errors"

	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/internal/scm"
)

var errPolicyTreeScope = errors.New("policy tree outside the session repository")

// policyTreeSource reads the repository instruction files and intent
// documents of a review's policy tree (SessionOptions.PolicyTree) from the
// session's verified Git object store. The text is untrusted repository data.
type policyTreeSource struct {
	objects    *scm.LocalGitObjectStore
	repository evidence.RepositoryIdentity
	tree       evidence.RevisionIdentity
}

// Identity names the reader and the tree; it is bound into the context
// handler identity.
func (s policyTreeSource) Identity() string {
	return digest("open-trestle/local-git-policy-tree/v1:" + s.tree.Identity())
}

func (s policyTreeSource) PolicyFiles(ctx context.Context, repository evidence.RepositoryIdentity, dirs []string, selected func(path string) bool, maxFileBytes int) (map[string][]byte, []string, error) {
	if s.objects == nil || repository.Identity() != s.repository.Identity() {
		return nil, nil, errPolicyTreeScope
	}
	return s.objects.ReadTreeFiles(ctx, s.tree, dirs, selected, maxFileBytes)
}
