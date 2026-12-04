package context

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/georgejieh/open-trestle/internal/pathglob"
	"github.com/georgejieh/open-trestle/internal/repoconfig"
	"github.com/georgejieh/open-trestle/internal/review"
)

// WithPathFilters returns a copy of a route-granting handler that leaves out
// the changed sources whose paths match one of globs, the paths.exclude globs
// of the repository's review config, for every language. Each is recorded as
// an omission with the reason path_filter. A protected file is never left
// out (see repoconfig.Protected). The globs are bound into the handler
// identity.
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

// filtered reports whether the bound filters leave a file out: its changes
// and any index context from it.
func (h *Handler) filtered(filePath string) bool {
	_, excluded := repoconfig.ExcludedBy(h.filters, filePath)
	return excluded
}

// filteredCodebase returns the codebase facts without the changed files the
// bound filters leave out and the imports those files add, so that the facts
// name only changed files the review reads.
func (h *Handler) filteredCodebase(facts *review.CodebaseFacts) *review.CodebaseFacts {
	if facts == nil || h.filters == nil {
		return facts
	}
	value := *facts
	value.Change.Files = slices.DeleteFunc(slices.Clone(facts.Change.Files), func(file review.CodebaseFile) bool { return h.filtered(file.Path) })
	value.Change.Boundaries = slices.DeleteFunc(slices.Clone(facts.Change.Boundaries), func(boundary review.CodebaseBoundary) bool { return h.filtered(boundary.Path) })
	return &value
}
