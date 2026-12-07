package context

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/georgejieh/open-trestle/audit"
	"github.com/georgejieh/open-trestle/controlplane"
	"github.com/georgejieh/open-trestle/internal/analysiscodec"
	"github.com/georgejieh/open-trestle/internal/changecodec"
	"github.com/georgejieh/open-trestle/internal/evidence"
	memorycore "github.com/georgejieh/open-trestle/internal/memory"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/internal/sourceoutput"
)

// maximumFocusEvidence bounds the evidence IDs of a focused handler.
const maximumFocusEvidence = 64

// findingFocus is the finding a focused handler assembles context for: its
// file, and the IDs of the sources its verdict cites.
type findingFocus struct {
	path     string
	evidence []string
}

// WithFindingFocus returns a copy of a route-granting handler whose packet
// holds only what one finding of the change needs: the changed and removed
// lines of the finding's own file, every source its evidence cites at the same
// lines and with the same ID as in the review, with the changed lines a cited
// deletion lies beside, and the enclosing symbols, direct references and
// related tests planned for that file alone, with the same instruction files,
// intent documents and stated intent. The rest of the change is not in the
// packet or its accounting. A change with no such lines, or a cited source
// that cannot be built again or does not fit the packet, fails the context
// task as invalid input. The focus is bound into the handler identity.
func (h *Handler) WithFindingFocus(path string, evidenceIDs []string) (*Handler, error) {
	if h == nil || h.Validate() != nil || h.packetOnly || h.pipeline != nil || h.focus != nil || len(evidenceIDs) > maximumFocusEvidence {
		return nil, ErrInvalidHandler
	}
	if _, err := evidence.NewSourceRange(path, 1, 1); err != nil {
		return nil, ErrInvalidHandler
	}
	ids := slices.Clone(evidenceIDs)
	slices.Sort(ids)
	value := *h
	value.focus = &findingFocus{path: path, evidence: slices.Compact(ids)}
	value.identity = value.deriveIdentity()
	return &value, nil
}

// bindIdentity binds the focus to an unfocused handler identity.
func (f findingFocus) bindIdentity(handler string) string {
	encoded, _ := json.Marshal(struct {
		Contract string   `json:"contract"`
		Version  int      `json:"version"`
		Handler  string   `json:"handler"`
		Path     string   `json:"path"`
		Evidence []string `json:"evidence"`
	}{"open-trestle/focused-context-assembly-handler", 1, handler, f.path, f.evidence})
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

func (f findingFocus) cites(id string) bool { return slices.Contains(f.evidence, id) }

// items keeps the changed and removed lines of the finding's file and those
// its evidence cites, with the changed lines a cited deletion lies beside.
func (f findingFocus) items(changed, removed []analysiscodec.Item) ([]analysiscodec.Item, []analysiscodec.Item) {
	other := func(item analysiscodec.Item) bool { return item.Path() != f.path && !f.cites(item.EvidenceID()) }
	removed = slices.DeleteFunc(slices.Clone(removed), other)
	changed = slices.DeleteFunc(slices.Clone(changed), func(item analysiscodec.Item) bool {
		return other(item) && !slices.ContainsFunc(removed, func(deletion analysiscodec.Item) bool {
			return item.Path() == deletion.Path() && item.StartLine() <= deletion.HeadLine() && deletion.HeadLine() <= item.EndLine()
		})
	})
	return changed, removed
}

// seeds are the changed files that index context is planned for: the
// finding's own file when the change touches it, otherwise the files of the
// changed lines its evidence cites.
func (f findingFocus) seeds(kept ...[]analysiscodec.Item) []string {
	paths := []string{}
	for _, items := range kept {
		for _, item := range items {
			if item.Path() == f.path {
				return []string{f.path}
			}
			paths = append(paths, item.Path())
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}

// retrievals keeps the memory of the finding's file and of the seeds. A
// packet needs one retrieval, so without a query for any of them, as in a
// change with more files than memory queries, it is an empty one for the
// finding's file.
func (f findingFocus) retrievals(all []memorycore.LexicalRetrieval, seeds []string, scope memorycore.Scope, asOf time.Time) ([]memorycore.LexicalRetrieval, error) {
	kept := slices.DeleteFunc(all, func(retrieval memorycore.LexicalRetrieval) bool {
		path := retrieval.Query().Path()
		return path != f.path && !slices.Contains(seeds, path)
	})
	if len(kept) > 0 {
		return kept, nil
	}
	query, err := memorycore.NewLexicalQuery(scope, f.path, nil, nil, asOf, 1)
	if err != nil {
		return nil, err
	}
	empty, err := memorycore.NewLexicalRetrieval(scope, query, 0, nil)
	return []memorycore.LexicalRetrieval{empty}, err
}

// missing lists the cited sources that are not among sources.
func (f findingFocus) missing(sources []review.ContextSource) []string {
	return slices.DeleteFunc(slices.Clone(f.evidence), func(id string) bool {
		return slices.ContainsFunc(sources, func(source review.ContextSource) bool { return source.ReferenceID() == id })
	})
}

// cited binds the items of the review's own plan whose sources are missing.
func (f findingFocus) cited(plan review.ContextPlan, missing []string, contents map[string][]byte, scope memorycore.Scope) (indexContextFit, controlplane.RunFailure) {
	fit := indexContextFit{}
	for _, item := range plan.Items {
		content := contents[item.Path]
		end := min(item.EndLine, lineCount(content))
		slice, ok := physicalLineSlice(content, item.StartLine, end)
		if !ok || !indexStage(item.Stage) || !scope.AllowsPath(item.Path) || !isFallbackText(slice) || len(slice) > maximumContextSourceBytes {
			continue
		}
		source, failure := bindIndexSource(item, content, slice, end)
		if failure != 0 {
			return indexContextFit{}, failure
		}
		if slices.Contains(missing, source.ReferenceID()) && !slices.ContainsFunc(fit.included, func(value review.ContextManifestSource) bool { return value.SourceID == source.ReferenceID() }) {
			fit.sources = append(fit.sources, source)
			fit.included = append(fit.included, review.ContextManifestSource{SourceID: source.ReferenceID(), Stage: item.Stage, Rank: item.Rank, Depth: item.Depth})
		}
	}
	return fit, 0
}

// fit keeps every cited source and the changed lines a cited deletion lies
// beside, and then, in selection order, the other sources that still fit; the
// rest are recorded as packet_budget omissions. It fails when the needed
// sources alone do not fit.
func (f findingFocus) fit(candidates []review.ContextSource, limits review.ContextLimits, omissions []review.ContextSourceOmission) ([]review.ContextSource, []review.ContextSourceOmission, controlplane.RunFailure) {
	needed := func(source review.ContextSource) bool {
		return f.cites(source.ReferenceID()) || source.Stage() == review.ContextStageChangedHunk && slices.ContainsFunc(candidates, func(deletion review.ContextSource) bool {
			return deletion.Stage() == review.ContextStageRemovedLines && f.cites(deletion.ReferenceID()) && headLineSelected([]evidence.SourceRange{source.EvidenceItem().SourceRange()}, deletion.EvidenceItem().SourceRange().Path(), deletion.HeadLine())
		})
	}
	kept, rest, free := []review.ContextSource{}, []review.ContextSource{}, int(limits.MaxSourceBytes())
	for _, source := range candidates {
		if needed(source) {
			kept = append(kept, source)
			free -= source.SizeBytes()
		} else {
			rest = append(rest, source)
		}
	}
	if free < 0 || len(kept) > review.MaxSelectedContextSources {
		return nil, nil, controlplane.RunFailureInvalidInput
	}
	// Repository context keeps its supply order, as in the review's packet;
	// other sources go by reference ID.
	slices.SortStableFunc(rest, func(a, b review.ContextSource) int {
		if a.Stage() == review.ContextStageRepositoryContext && b.Stage() == review.ContextStageRepositoryContext {
			return 0
		}
		return cmp.Or(cmp.Compare(a.Stage(), b.Stage()), strings.Compare(a.ReferenceID(), b.ReferenceID()))
	})
	for _, source := range rest {
		if len(kept) < review.MaxSelectedContextSources && source.SizeBytes() <= free {
			kept = append(kept, source)
			free -= source.SizeBytes()
			continue
		}
		reason := "packet_budget"
		if source.Stage() == review.ContextStageRepositoryContext {
			reason = repositoryInstructionReason(reason)
		}
		rangeValue := source.EvidenceItem().SourceRange()
		omission, err := review.NewContextSourceOmission(rangeValue.Path(), rangeValue.StartLine(), rangeValue.EndLine(), reason)
		if err != nil {
			return nil, nil, controlplane.RunFailureInternal
		}
		omissions = append(omissions, omission)
	}
	return kept, omissions, 0
}

// plan keeps the enclosing symbols, direct references and related tests of a
// plan made for the seeds. Without a usable one, the packet's plan is the
// state of cited, the plan its cited index context came from, if it has any.
func (f findingFocus) plan(plan, cited review.ContextPlan) review.ContextPlan {
	if cited.State != "" && plan.State != review.ContextIndexUsed && plan.State != review.ContextIndexSnapshot {
		return review.ContextPlan{State: cited.State, Coverage: cited.Coverage, Checks: cited.Checks}
	}
	plan.Items = slices.DeleteFunc(slices.Clone(plan.Items), func(item review.ContextPlanItem) bool {
		return item.Stage == review.ContextStageRepositoryMap || item.Depth > 1
	})
	plan.StageOmitted = maps.Clone(plan.StageOmitted)
	delete(plan.StageOmitted, review.ContextStageRepositoryMap)
	return plan
}

// focusedSources are the sources of a focused packet before the context
// planned for its seeds. included is the cited index context among them and
// plan the review's own plan it came from.
type focusedSources struct {
	candidates []review.ContextSource
	selection  review.ContextSourceSelection
	omissions  []review.ContextSourceOmission
	included   []review.ContextManifestSource
	plan       review.ContextPlan
}

// focusedSources completes the changed lines of a focused packet with its
// removed lines, the instruction files and intent documents, and the index
// context its finding cites. That context can belong to any changed file, so
// it comes from the plan for the whole change, as in the review: the
// repository index's, or the snapshots' when the review ran without the index.
func (h *Handler) focusedSources(ctx context.Context, scope audit.ReviewScope, at time.Time, base sourceoutput.Snapshot, change changecodec.Result, removed []analysiscodec.Item, memoryScope memorycore.Scope, contents map[string][]byte, candidates []review.ContextSource, omissions []review.ContextSourceOmission, reviewed []string, pathInstructionBytes int, limits review.ContextLimits, expires *time.Time) (focusedSources, controlplane.RunFailure) {
	out := focusedSources{}
	candidates, omissions, failure := h.appendRemovedLinesCandidates(ctx, scope, at, base, removed, memoryScope, candidates, omissions, expires)
	if failure != 0 {
		return out, failure
	}
	tree, skipped, failure := h.instructionTreeFiles(ctx, change.Repository(), base)
	if failure != 0 {
		return out, failure
	}
	omissions = append(omissions, skipped...)
	candidates, omissions, failure = appendRepositoryInstructionCandidates(tree, contents, memoryScope, candidates, omissions, reviewed, pathInstructionBytes)
	if failure != 0 {
		return out, failure
	}
	for _, reviewPlan := range []func() (review.ContextPlan, controlplane.RunFailure){
		func() (review.ContextPlan, controlplane.RunFailure) {
			return h.indexContextPlan(ctx, change.Repository(), change.BaseRevision(), change.HeadRevision(), nil)
		},
		func() (review.ContextPlan, controlplane.RunFailure) {
			return h.boundedSnapshotContextPlan(ctx, scope, at, base, change, nil, contents, expires)
		},
	} {
		missing := h.focus.missing(candidates)
		if len(missing) == 0 {
			break
		}
		plan, failure := reviewPlan()
		if failure != 0 {
			return out, failure
		}
		cited, failure := h.focus.cited(plan, missing, contents, memoryScope)
		if failure == 0 {
			failure = h.markNotReviewed(cited.sources)
		}
		if failure != 0 {
			return out, failure
		}
		if len(cited.sources) > 0 {
			candidates, out.plan = append(candidates, cited.sources...), plan
			out.included = append(out.included, cited.included...)
		}
	}
	if candidates, omissions, failure = h.focus.fit(candidates, limits, omissions); failure != 0 {
		return out, failure
	}
	if len(candidates) == 0 {
		return out, controlplane.RunFailureInvalidInput
	}
	out.candidates, out.selection, out.omissions, failure = fitRemovedLinesCandidates(candidates, limits, omissions)
	if failure == 0 && len(h.focus.missing(out.selection.SelectedSources())) > 0 {
		failure = controlplane.RunFailureInvalidInput
	}
	return out, failure
}
