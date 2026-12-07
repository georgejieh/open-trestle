package context

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strings"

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
	// PolicyFiles returns the content of each regular file that sits directly
	// in one of dirs ("" is the top folder) and whose path selected accepts.
	// A file larger than maxFileBytes is not read; its path is returned in
	// oversized instead.
	PolicyFiles(ctx context.Context, repository evidence.RepositoryIdentity, dirs []string, selected func(path string) bool, maxFileBytes int) (files map[string][]byte, oversized []string, err error)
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

// treeFile is a file of the tree instruction files are read from. An
// oversized file is larger than maximumTreeFileReadBytes and was not read.
type treeFile struct {
	path, digest string
	size         int
	oversized    bool
}

// Tree read bounds. maximumRuleFolderFiles bounds the files read from each
// rule folder, well above the maximumInstructionFiles a packet carries.
// maximumTreeFileReadBytes bounds the bytes read of each file, well above
// the bytes a packet carries of one, so the read of one folder stays within
// their product.
const (
	maximumRuleFolderFiles   = 64
	maximumTreeFileReadBytes = 64 << 10
)

// instructionTreeFiles returns the instruction files and intent documents of
// the bound policy tree, or of the base snapshot when none is bound. Of each
// rule folder it takes the first maximumRuleFolderFiles files in path order;
// the rest are not read and are returned as one counted
// repository_instruction_candidate_limit omission per folder. A file over
// maximumTreeFileReadBytes is returned as oversized and is not read.
func (h *Handler) instructionTreeFiles(ctx context.Context, repository evidence.RepositoryIdentity, base sourceoutput.Snapshot) ([]treeFile, []review.ContextSourceOmission, controlplane.RunFailure) {
	intent := review.DeclaredIntentPaths()
	matches := func(filePath string) bool {
		return review.RepositoryInstructionPath(filePath) || slices.Contains(intent, filePath)
	}
	taken, skipped, firstSkipped := map[string]int{}, map[string]int{}, map[string]string{}
	selected := func(filePath string) bool {
		if !matches(filePath) {
			return false
		}
		folder := review.RepositoryInstructionFolder(filePath)
		if folder == "" {
			return true
		}
		if taken[folder] < maximumRuleFolderFiles {
			taken[folder]++
			return true
		}
		if skipped[folder] == 0 || filePath < firstSkipped[folder] {
			firstSkipped[folder] = filePath
		}
		skipped[folder]++
		return false
	}
	omissions := func() ([]review.ContextSourceOmission, controlplane.RunFailure) {
		var values []review.ContextSourceOmission
		for _, folder := range slices.Sorted(maps.Keys(skipped)) {
			value, err := review.NewCountedContextSourceOmission(firstSkipped[folder], 0, 0, repositoryInstructionReason("candidate_limit"), uint32(min(skipped[folder], 32768)))
			if err != nil {
				return nil, controlplane.RunFailureInternal
			}
			values = append(values, value)
		}
		return values, 0
	}
	var files []treeFile
	if nilInterface(h.policy) {
		references := base.Files()
		slices.SortFunc(references, func(a, b sourceoutput.FileReference) int { return strings.Compare(a.Path(), b.Path()) })
		for _, reference := range references {
			if selected(reference.Path()) {
				files = append(files, treeFile{reference.Path(), reference.Digest(), reference.SizeBytes(), reference.SizeBytes() > maximumTreeFileReadBytes})
			}
		}
		left, failure := omissions()
		return files, left, failure
	}
	dirs := review.RepositoryInstructionDirs()
	for _, filePath := range intent {
		if dir := path.Dir(filePath); dir != "." && !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	contents, oversized, err := h.policy.PolicyFiles(ctx, repository, dirs, selected, maximumTreeFileReadBytes)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, controlplane.RunFailureCanceled
		}
		return nil, nil, controlplane.RunFailureInvalidInput
	}
	defer clearContents(contents)
	names := slices.Sorted(maps.Keys(contents))
	for _, filePath := range names {
		if !matches(filePath) {
			return nil, nil, controlplane.RunFailureInvalidInput
		}
		file, err := evidence.NewRepositoryFile(filePath, contents[filePath])
		if err != nil {
			return nil, nil, controlplane.RunFailureInvalidInput
		}
		files = append(files, treeFile{filePath, file.Digest(), file.SizeBytes(), false})
	}
	for _, filePath := range oversized {
		if !matches(filePath) || slices.Contains(names, filePath) {
			return nil, nil, controlplane.RunFailureInvalidInput
		}
		files = append(files, treeFile{path: filePath, oversized: true})
	}
	left, failure := omissions()
	return files, left, failure
}
