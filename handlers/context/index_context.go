package context

import (
	"context"
	"slices"
	"unicode/utf8"

	"github.com/georgejieh/open-trestle/controlplane"
	"github.com/georgejieh/open-trestle/internal/evidence"
	memorycore "github.com/georgejieh/open-trestle/internal/memory"
	"github.com/georgejieh/open-trestle/internal/review"
)

// IndexContextSource proposes context for a change from a repository index:
// line ranges of unchanged head code and host-computed facts. The handler
// binds every range against the head snapshot it already verified, so the
// text a model sees comes from that snapshot, never from the index.
type IndexContextSource interface {
	Identity() string
	ContextPlan(ctx context.Context, repository evidence.RepositoryIdentity, base, head evidence.RevisionIdentity) (review.ContextPlan, error)
}

// FocusedIndexContextSource also plans for the changes to some files alone. A
// focused handler treats a source without it as unavailable.
type FocusedIndexContextSource interface {
	IndexContextSource
	FocusedContextPlan(ctx context.Context, repository evidence.RepositoryIdentity, base, head evidence.RevisionIdentity, paths []string) (review.ContextPlan, error)
}

// indexContextFit is the index context a packet includes and what it left
// out.
type indexContextFit struct {
	sources  []review.ContextSource
	included []review.ContextManifestSource
	omitted  []review.ContextManifestOmission
	// omittedSources lists the items left out with their lines, at most
	// review.MaxInvestigationOmittedSources of them, and omittedNotListed
	// counts the rest, with the items the planner's own bounds left out.
	omittedSources   []review.InvestigationOmittedSource
	omittedNotListed int
}

// fitIndexContext binds the plan's items in priority order, by stage and
// then rank, into the bytes and source slots the selected sources left. An
// item that does not fit is left out with its reason and a later, smaller
// item may still fit. An item in a file that filtered reports is left out
// with path_filter; filtered may be nil.
func fitIndexContext(plan review.ContextPlan, contents map[string][]byte, scope memorycore.Scope, filtered func(string) bool, existing []review.ContextSource, freeBytes, freeSources, freeCandidates int) (indexContextFit, controlplane.RunFailure) {
	fit := indexContextFit{}
	omit := func(stage review.ContextStage, reason string, count int) {
		fit.omitted = append(fit.omitted, review.ContextManifestOmission{Stage: stage, Reason: reason, Count: count})
	}
	omitItem := func(item review.ContextPlanItem, reason string) {
		omit(item.Stage, reason, 1)
		if len(fit.omittedSources) == review.MaxInvestigationOmittedSources || item.StartLine < 1 || item.EndLine < item.StartLine || item.Path == "" || len(item.Path) > 4096 || !utf8.ValidString(item.Path) {
			fit.omittedNotListed++
			return
		}
		fit.omittedSources = append(fit.omittedSources, review.InvestigationOmittedSource{Stage: item.Stage, Reason: reason, Path: item.Path, StartLine: item.StartLine, EndLine: item.EndLine})
	}
	for stage, count := range plan.StageOmitted {
		omit(stage, review.ContextOmittedStageLimit, count)
		fit.omittedNotListed += count
	}
	shown := map[string][][2]int{}
	references := map[string]bool{}
	for _, source := range existing {
		rangeValue := source.EvidenceItem().SourceRange()
		shown[rangeValue.Path()] = append(shown[rangeValue.Path()], [2]int{rangeValue.StartLine(), rangeValue.EndLine()})
		references[source.ReferenceID()] = true
	}
	items := slices.Clone(plan.Items)
	slices.SortStableFunc(items, func(a, b review.ContextPlanItem) int { return int(a.Stage) - int(b.Stage) })
	for _, item := range items {
		content, ok := contents[item.Path]
		lastLine := lineCount(content)
		start, end := item.StartLine, min(item.EndLine, lastLine)
		if !ok || start < 1 || start > end || !indexStage(item.Stage) {
			omitItem(item, review.ContextOmittedRange)
			continue
		}
		if !scope.AllowsPath(item.Path) {
			omitItem(item, review.ContextOmittedPath)
			continue
		}
		if filtered != nil && filtered(item.Path) {
			omitItem(item, review.ContextOmittedPathFilter)
			continue
		}
		if slices.ContainsFunc(shown[item.Path], func(r [2]int) bool { return r[0] <= start && end <= r[1] }) {
			omitItem(item, review.ContextOmittedDuplicate)
			continue
		}
		slice, ok := physicalLineSlice(content, start, end)
		if !ok {
			omitItem(item, review.ContextOmittedRange)
			continue
		}
		switch {
		case !isFallbackText(slice):
			omitItem(item, review.ContextOmittedContent)
			continue
		case len(slice) > maximumContextSourceBytes:
			omitItem(item, review.ContextOmittedSizeLimit)
			continue
		case freeSources == 0 || freeCandidates == 0:
			omitItem(item, review.ContextOmittedSourceLimit)
			continue
		case len(slice) > freeBytes:
			omitItem(item, review.ContextOmittedPacketBudget)
			continue
		}
		source, failure := bindIndexSource(item, content, slice, end)
		if failure != 0 {
			return indexContextFit{}, failure
		}
		if references[source.ReferenceID()] {
			omitItem(item, review.ContextOmittedDuplicate)
			continue
		}
		references[source.ReferenceID()] = true
		shown[item.Path] = append(shown[item.Path], [2]int{start, end})
		fit.sources = append(fit.sources, source)
		fit.included = append(fit.included, review.ContextManifestSource{SourceID: source.ReferenceID(), Stage: item.Stage, Rank: item.Rank, Depth: item.Depth})
		freeBytes -= len(slice)
		freeSources--
		freeCandidates--
	}
	return fit, 0
}

func indexStage(stage review.ContextStage) bool {
	switch stage {
	case review.ContextStageEnclosingSymbol, review.ContextStageDirectReference, review.ContextStageRelatedTest, review.ContextStageRepositoryMap:
		return true
	}
	return false
}

func bindIndexSource(item review.ContextPlanItem, content, slice []byte, end int) (review.ContextSource, controlplane.RunFailure) {
	file, err := evidence.NewRepositoryFile(item.Path, content)
	if err != nil {
		return review.ContextSource{}, controlplane.RunFailureInvalidInput
	}
	rangeValue, err := evidence.NewSourceRange(item.Path, item.StartLine, end)
	if err != nil {
		return review.ContextSource{}, controlplane.RunFailureInvalidInput
	}
	binding, err := evidence.BindSourceSlice(file, content, rangeValue, slice)
	if err != nil {
		return review.ContextSource{}, controlplane.RunFailureInvalidInput
	}
	evidenceItem, err := evidence.NewEvidenceItem(binding.Identity(), evidence.EvidenceKindSource, binding.SliceDigest(), rangeValue)
	if err != nil {
		return review.ContextSource{}, controlplane.RunFailureInvalidInput
	}
	source, err := review.NewBoundContextSource(item.Stage, memorycore.TaintRepositoryControlled, evidenceItem, slice, binding)
	if err != nil {
		return review.ContextSource{}, controlplane.RunFailureInvalidInput
	}
	return source, 0
}

// lineCount counts the physical lines of content.
func lineCount(content []byte) int {
	if len(content) == 0 {
		return 0
	}
	n := 0
	for _, b := range content {
		if b == '\n' {
			n++
		}
	}
	if content[len(content)-1] != '\n' {
		n++
	}
	return n
}

// manifestDefinitions places each changed definition of the plan on the
// first selected changed_hunk or enclosing_symbol source of its file that
// overlaps it, at the first line they share.
func manifestDefinitions(plan review.ContextPlan, selected []review.ContextSource) ([]review.ContextManifestDefinition, int) {
	const maxListed = 256
	out := []review.ContextManifestDefinition{}
	notListed := 0
	for _, d := range plan.Changed {
		placed := false
		for _, source := range selected {
			rangeValue := source.EvidenceItem().SourceRange()
			if source.Stage() != review.ContextStageChangedHunk && source.Stage() != review.ContextStageEnclosingSymbol || rangeValue.Path() != d.Path || rangeValue.EndLine() < d.StartLine || rangeValue.StartLine() > d.EndLine {
				continue
			}
			if len(out) < maxListed {
				out = append(out, review.ContextManifestDefinition{SourceID: source.ReferenceID(), Line: max(d.StartLine, rangeValue.StartLine()), Dependents: d.Dependents, Tests: min(d.Tests, d.Dependents)})
				placed = true
			}
			break
		}
		if !placed {
			notListed++
		}
	}
	return out, notListed
}

// indexContextPlan asks the bound source for a plan, for the changes to seeds
// alone when there are any. A failure of the source leaves the review with
// what it has, recorded as the index state; only cancellation fails the task.
func (h *Handler) indexContextPlan(ctx context.Context, repository evidence.RepositoryIdentity, base, head evidence.RevisionIdentity, seeds []string) (review.ContextPlan, controlplane.RunFailure) {
	if nilInterface(h.index) {
		return review.UnavailableContextPlan(review.ContextIndexUnavailable), 0
	}
	planFor := h.index.ContextPlan
	if len(seeds) > 0 {
		focused, ok := h.index.(FocusedIndexContextSource)
		if !ok {
			return review.UnavailableContextPlan(review.ContextIndexUnavailable), 0
		}
		planFor = func(ctx context.Context, repository evidence.RepositoryIdentity, base, head evidence.RevisionIdentity) (review.ContextPlan, error) {
			return focused.FocusedContextPlan(ctx, repository, base, head, seeds)
		}
	}
	plan, err := planFor(ctx, repository, base, head)
	if ctx.Err() != nil {
		return review.ContextPlan{}, controlplane.RunFailureCanceled
	}
	if err != nil {
		return review.UnavailableContextPlan(review.ContextIndexFailed), 0
	}
	switch plan.State {
	case review.ContextIndexUsed:
		return plan, 0
	case review.ContextIndexUnavailable, review.ContextIndexOverBudget:
		return review.UnavailableContextPlan(plan.State), 0
	}
	return review.UnavailableContextPlan(review.ContextIndexFailed), 0
}

// investigationPlan keeps the stages the investigation contract defines:
// a related test becomes a use, and the repository map is left out.
func investigationPlan(plan review.ContextPlan) review.ContextPlan {
	items := []review.ContextPlanItem{}
	for _, item := range plan.Items {
		switch item.Stage {
		case review.ContextStageRelatedTest:
			item.Stage = review.ContextStageDirectReference
		case review.ContextStageRepositoryMap:
			continue
		}
		items = append(items, item)
	}
	plan.Items = items
	return plan
}
