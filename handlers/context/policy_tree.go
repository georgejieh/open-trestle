package context

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/georgejieh/open-trestle/controlplane"
	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/internal/sourceoutput"
)

// PolicyTreeSource reads the files of a review's policy tree: the tree its
// repository instruction files and intent documents come from in place of
// the base tree, such as the merge base of the reviewed head with the
// default branch when the base is a commit on the author's branch. Its
// identity names the tree and is bound into the handler identity. What it
// returns is untrusted repository data.
type PolicyTreeSource interface {
	Identity() string
	// PolicyFiles returns the content of each of paths that the tree holds
	// as a regular file.
	PolicyFiles(ctx context.Context, repository evidence.RepositoryIdentity, paths []string) (map[string][]byte, error)
}

// WithPolicyTree returns a copy of a route-granting handler that reads the
// repository instruction files and intent documents from source instead of
// the base snapshot. A file is still used only when the head holds
// byte-identical content.
func (h *Handler) WithPolicyTree(source PolicyTreeSource) (*Handler, error) {
	if h == nil || h.Validate() != nil || h.packetOnly || h.pipeline != nil || !nilInterface(h.policy) || nilInterface(source) || !validDigest(source.Identity()) {
		return nil, ErrInvalidHandler
	}
	value := *h
	value.policy = source
	value.identity = value.deriveIdentity()
	return &value, nil
}

// bindPolicyTree binds a policy tree source to a handler identity.
func bindPolicyTree(handler, policy string) string {
	encoded, _ := json.Marshal(struct {
		Contract string `json:"contract"`
		Version  int    `json:"version"`
		Handler  string `json:"handler"`
		Policy   string `json:"policy_tree_source_identity"`
	}{"open-trestle/policy-tree-context-assembly-handler", 1, handler, policy})
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

// treeFile is a file of the tree instruction files are read from.
type treeFile struct {
	path, digest string
	size         int
}

// instructionTreeFiles returns the instruction files and intent documents of
// the bound policy tree, or of the base snapshot when none is bound.
func (h *Handler) instructionTreeFiles(ctx context.Context, repository evidence.RepositoryIdentity, base sourceoutput.Snapshot) ([]treeFile, controlplane.RunFailure) {
	paths := append(review.RepositoryInstructionPaths(), review.DeclaredIntentPaths()...)
	var files []treeFile
	if nilInterface(h.policy) {
		for _, reference := range base.Files() {
			if slices.Contains(paths, reference.Path()) {
				files = append(files, treeFile{reference.Path(), reference.Digest(), reference.SizeBytes()})
			}
		}
		return files, 0
	}
	contents, err := h.policy.PolicyFiles(ctx, repository, paths)
	if err != nil {
		if ctx.Err() != nil {
			return nil, controlplane.RunFailureCanceled
		}
		return nil, controlplane.RunFailureInvalidInput
	}
	defer clearContents(contents)
	for _, filePath := range paths {
		content, ok := contents[filePath]
		if !ok {
			continue
		}
		file, err := evidence.NewRepositoryFile(filePath, content)
		if err != nil {
			return nil, controlplane.RunFailureInvalidInput
		}
		files = append(files, treeFile{filePath, file.Digest(), file.SizeBytes()})
	}
	return files, 0
}
