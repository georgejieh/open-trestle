package context

import (
	"bytes"
	"unicode/utf8"

	"github.com/georgejieh/open-trestle/controlplane"
	"github.com/georgejieh/open-trestle/internal/evidence"
	memorycore "github.com/georgejieh/open-trestle/internal/memory"
	"github.com/georgejieh/open-trestle/internal/review"
)

const (
	maximumInstructionFileBytes  = 8 << 10
	maximumInstructionTotalBytes = 24 << 10
	maximumInstructionFiles      = 12
	maximumIntentFileBytes       = 8 << 10
	maximumIntentTotalBytes      = 16 << 10
)

// baseContextFiles is one list of policy-tree files supplied as
// repository_context, with its own bounds. Intent documents have a budget
// separate from instruction files so neither crowds out the other. rules
// marks instruction files, whose front matter may limit them to some paths.
type baseContextFiles struct {
	paths                 []string
	fileBytes, totalBytes int
	maxFiles              int
	rules                 bool
}

// repositoryInstructionReason prefixes every instruction-file omission reason.
// Review accounting keys on the prefix to keep instruction context out of
// changed-source coverage.
func repositoryInstructionReason(reason string) string { return "repository_instruction_" + reason }

// appendRepositoryInstructionCandidates adds the instruction files of the tree
// they are read from (the policy tree, else the base tree), in supply order
// and up to maximumInstructionFiles, then its first project intent documents
// (up to review.MaxDeclaredIntentDocuments), as bounded repository_context
// sources. Both follow the same rules and omission reasons. The instruction
// files share maximumInstructionTotalBytes with the path instructions, which
// take pathInstructionBytes of it. An instruction file whose front matter
// limits it to paths that no file of reviewed matches is not supplied, and
// one whose front matter cannot be read is recorded as
// repository_instruction_unsupported_content (see ruleFileApplies). A pull
// request author controls the head tree, so a head edit to
// either must never steer review: the edit is already a changed_hunk source
// and is reviewed as code. A tree file is used only when the head holds
// byte-identical content (equal digest and size), so the source binds
// identically to the immutable head snapshot that every later readback
// checks. A tree file that the head changed or deleted is recorded as
// repository_instruction_changed, and an intent document past the count bound
// as repository_instruction_candidate_limit. A file absent from the tree,
// including every file against an empty tree, contributes nothing. Sources
// are repository-controlled data and advisory only: the model contract still
// treats all source content as untrusted data that cannot override
// instructions.
func appendRepositoryInstructionCandidates(tree []treeFile, contents map[string][]byte, scope memorycore.Scope, candidates []review.ContextSource, omissions []review.ContextSourceOmission, reviewed []string, pathInstructionBytes int) ([]review.ContextSource, []review.ContextSourceOmission, controlplane.RunFailure) {
	omit := func(filePath string, start, end int, reason string) controlplane.RunFailure {
		omission, err := review.NewContextSourceOmission(filePath, start, end, repositoryInstructionReason(reason))
		if err != nil {
			return controlplane.RunFailureInternal
		}
		omissions = append(omissions, omission)
		return 0
	}
	treeFiles := make(map[string]treeFile, len(tree))
	treePaths := make([]string, 0, len(tree))
	for _, file := range tree {
		treeFiles[file.path] = file
		treePaths = append(treePaths, file.path)
	}
	for _, set := range []baseContextFiles{
		{paths: review.RepositoryInstructionPaths(treePaths), fileBytes: maximumInstructionFileBytes, totalBytes: maximumInstructionTotalBytes - pathInstructionBytes, maxFiles: maximumInstructionFiles, rules: true},
		{paths: review.DeclaredIntentPaths(), fileBytes: maximumIntentFileBytes, totalBytes: maximumIntentTotalBytes, maxFiles: review.MaxDeclaredIntentDocuments},
	} {
		used, files := 0, 0
		for _, filePath := range set.paths {
			policyFile, inTree := treeFiles[filePath]
			if !inTree || policyFile.size == 0 && !policyFile.oversized {
				continue
			}
			content, inHead := contents[filePath]
			var failure controlplane.RunFailure
			switch {
			case !scope.AllowsPath(filePath):
				failure = omit(filePath, 0, 0, "path_not_authorized")
			case policyFile.oversized:
				failure = omit(filePath, 0, 0, "size_limit")
			case !inHead || !sameTreeContent(policyFile, content):
				failure = omit(filePath, 0, 0, "changed")
			case !isFallbackText(content):
				failure = omit(filePath, 0, 0, "unsupported_content")
			default:
				applies, readable := true, true
				if set.rules {
					applies, readable = ruleFileApplies(filePath, content, reviewed)
				}
				switch {
				case !readable:
					failure = omit(filePath, 0, 0, "unsupported_content")
				case !applies:
				case len(candidates) >= maximumContextCandidates || files >= set.maxFiles:
					failure = omit(filePath, 0, 0, "candidate_limit")
				default:
					var source review.ContextSource
					var added bool
					source, added, failure = instructionSource(filePath, content, min(set.fileBytes, set.totalBytes-used), candidates, omit)
					if added {
						candidates = append(candidates, source)
						used += source.SizeBytes()
						files++
					}
				}
			}
			if failure != 0 {
				return nil, nil, failure
			}
		}
	}
	return candidates, omissions, 0
}

// sameTreeContent reports whether head content is byte-identical to the tree
// file, by the digest the source snapshot records.
func sameTreeContent(tree treeFile, content []byte) bool {
	if len(content) != tree.size {
		return false
	}
	file, err := evidence.NewRepositoryFile(tree.path, content)
	return err == nil && file.Digest() == tree.digest
}

// fitRepositoryInstructionCandidates keeps, in supply order, the instruction
// sources that still fit after every changed source the baseline selected,
// and records the rest as repository_instruction_packet_budget. The kept
// sources all fit, so the stage-first selection selects every one of them, and
// instruction context never appears as a selection omission, which would count
// against changed-source coverage. Selection order is stage first, so
// earlier-stage results do not depend on these sources.
func fitRepositoryInstructionCandidates(baseline review.ContextSourceSelection, instructions []review.ContextSource, omissions []review.ContextSourceOmission, limits review.ContextLimits) ([]review.ContextSource, []review.ContextSourceOmission, controlplane.RunFailure) {
	count, used := baseline.SelectedCount(), baseline.SelectedBytes()
	kept := make([]review.ContextSource, 0, len(instructions))
	for _, source := range instructions {
		size := uint32(source.SizeBytes())
		if count < review.MaxSelectedContextSources && size <= limits.MaxSourceBytes()-used {
			kept = append(kept, source)
			count++
			used += size
			continue
		}
		rangeValue := source.EvidenceItem().SourceRange()
		omission, err := review.NewContextSourceOmission(rangeValue.Path(), rangeValue.StartLine(), rangeValue.EndLine(), repositoryInstructionReason("packet_budget"))
		if err != nil {
			return nil, nil, controlplane.RunFailureInternal
		}
		omissions = append(omissions, omission)
	}
	return kept, omissions, 0
}

// instructionSource builds one source from the longest whole-line prefix that
// fits the remaining byte allowance, recording truncation as an omission.
func instructionSource(filePath string, content []byte, allowance int, existing []review.ContextSource, omit func(string, int, int, string) controlplane.RunFailure) (review.ContextSource, bool, controlplane.RunFailure) {
	totalLines := bytes.Count(content, []byte{'\n'})
	if content[len(content)-1] != '\n' {
		totalLines++
	}
	endLine := totalLines
	if len(content) > allowance {
		cut := -1
		if allowance > 0 {
			cut = bytes.LastIndexByte(content[:allowance], '\n')
		}
		if cut < 0 {
			return review.ContextSource{}, false, omit(filePath, 0, 0, "size_limit")
		}
		endLine = bytes.Count(content[:cut+1], []byte{'\n'})
		if failure := omit(filePath, endLine+1, totalLines, "truncated"); failure != 0 {
			return review.ContextSource{}, false, failure
		}
	}
	slice, ok := physicalLineSlice(content, 1, endLine)
	if !ok || !utf8.Valid(slice) {
		return review.ContextSource{}, false, controlplane.RunFailureInvalidInput
	}
	repositoryFile, err := evidence.NewRepositoryFile(filePath, content)
	if err != nil {
		return review.ContextSource{}, false, controlplane.RunFailureInvalidInput
	}
	rangeValue, err := evidence.NewSourceRange(filePath, 1, endLine)
	if err != nil {
		return review.ContextSource{}, false, controlplane.RunFailureInvalidInput
	}
	binding, err := evidence.BindSourceSlice(repositoryFile, content, rangeValue, slice)
	if err != nil {
		return review.ContextSource{}, false, controlplane.RunFailureInvalidInput
	}
	for _, candidate := range existing {
		if candidate.ReferenceID() == binding.Identity() {
			// The identical slice is already a changed hunk; do not duplicate it.
			return review.ContextSource{}, false, 0
		}
	}
	item, err := evidence.NewEvidenceItem(binding.Identity(), evidence.EvidenceKindSource, binding.SliceDigest(), rangeValue)
	if err != nil {
		return review.ContextSource{}, false, controlplane.RunFailureInvalidInput
	}
	source, err := review.NewBoundContextSource(review.ContextStageRepositoryContext, memorycore.TaintRepositoryControlled, item, slice, binding)
	if err != nil {
		return review.ContextSource{}, false, controlplane.RunFailureInvalidInput
	}
	return source, true, 0
}
