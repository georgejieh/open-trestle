package context

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/georgejieh/open-trestle/controlplane"
	"github.com/georgejieh/open-trestle/internal/analysiscodec"
	"github.com/georgejieh/open-trestle/internal/pathglob"
	"github.com/georgejieh/open-trestle/internal/repoconfig"
	"github.com/georgejieh/open-trestle/internal/review"
)

// WithPathFilters returns a copy of a route-granting handler that does not
// review the changed files whose paths match one of globs, the paths.exclude
// globs of the repository's review config, in any language: their changed
// and removed lines are recorded as omissions with the reason path_filter,
// and index context is planned for the other changed files alone. A file the
// globs match, changed or not, can still be index context of a reviewed
// change, read at head and marked not_reviewed, so that no finding is located
// in it. A protected file is never left out (see repoconfig.Protected). The
// globs are bound into the handler identity.
func (h *Handler) WithPathFilters(globs []string) (*Handler, error) {
	if h == nil || h.Validate() != nil || h.packetOnly || h.pipeline != nil || h.filters != nil || len(globs) == 0 || len(globs) > repoconfig.MaxExclude {
		return nil, ErrInvalidHandler
	}
	for _, glob := range globs {
		if pathglob.ValidStrict(glob) != nil {
			return nil, ErrInvalidHandler
		}
	}
	value := *h
	value.filters = slices.Clone(globs)
	value.identity = value.deriveIdentity()
	return &value, nil
}

// bindPathFilters binds path filter globs to a handler identity.
func bindPathFilters(handler string, globs []string) string {
	encoded, _ := json.Marshal(struct {
		Contract string   `json:"contract"`
		Version  int      `json:"version"`
		Handler  string   `json:"handler"`
		Globs    []string `json:"path_filters"`
	}{"open-trestle/path-filter-context-assembly-handler", 1, handler, globs})
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

// filtered reports whether the bound filters leave a file out of the review.
func (h *Handler) filtered(filePath string) bool {
	_, excluded := repoconfig.ExcludedBy(h.filters, filePath)
	return excluded
}

// reviewedSeeds are the files of changed and removed lines that the bound
// filters do not leave out, the files index context is planned for when
// filtered is true: when the filters leave out one or more. Without that,
// seeds is nil and the plan covers the whole change.
func (h *Handler) reviewedSeeds(kept ...[]analysiscodec.Item) (seeds []string, filtered bool) {
	for _, items := range kept {
		for _, item := range items {
			if h.filtered(item.Path()) {
				filtered = true
			} else {
				seeds = append(seeds, item.Path())
			}
		}
	}
	if !filtered {
		return nil, false
	}
	slices.Sort(seeds)
	return slices.Compact(seeds), true
}

// filteredCodebase returns the codebase facts without the changed files the
// bound filters leave out and the imports and features of those files. The
// modules and the imports between them stay, as do the imports and features
// of a reviewed file.
func (h *Handler) filteredCodebase(facts *review.CodebaseFacts) *review.CodebaseFacts {
	if facts == nil || h.filters == nil {
		return facts
	}
	value := *facts
	value.Change.Files = slices.DeleteFunc(slices.Clone(facts.Change.Files), func(file review.CodebaseFile) bool { return h.filtered(file.Path) })
	value.Change.Boundaries = slices.DeleteFunc(slices.Clone(facts.Change.Boundaries), func(boundary review.CodebaseBoundary) bool { return h.filtered(boundary.Path) })
	value.Change.Features = slices.DeleteFunc(slices.Clone(facts.Change.Features), func(feature review.CodebaseFeature) bool { return h.filtered(feature.Path) })
	return &value
}

// markNotReviewed marks the index sources from files the bound filters leave
// out of the review.
func (h *Handler) markNotReviewed(sources []review.ContextSource) controlplane.RunFailure {
	for index, source := range sources {
		if !h.filtered(source.EvidenceItem().SourceRange().Path()) {
			continue
		}
		marked, err := source.WithNotReviewed()
		if err != nil {
			return controlplane.RunFailureInvalidInput
		}
		sources[index] = marked
	}
	return 0
}
