package context

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"

	"github.com/georgejieh/open-trestle/internal/analysiscodec"
	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/internal/memorycodec"
	"github.com/georgejieh/open-trestle/internal/review"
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
// lines of the finding's own file, the changed lines its evidence cites, and
// the enclosing symbols, direct references and related tests planned for that
// file alone, with the same instruction files, intent documents and stated
// intent. The rest of the change is not in the packet or its accounting. A
// change with no such lines fails the context task as invalid input. The
// focus is bound into the handler identity.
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

// items keeps the analysis records of the finding's file and those its
// evidence cites.
func (f findingFocus) items(items []analysiscodec.Item) []analysiscodec.Item {
	return slices.DeleteFunc(slices.Clone(items), func(item analysiscodec.Item) bool {
		return item.Path() != f.path && !slices.Contains(f.evidence, item.EvidenceID())
	})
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

// queries keeps the memory queries of the finding's file. A change with more
// files than memory queries may have none, and a packet needs one, so the
// first query then stands in.
func (f findingFocus) queries(queries []memorycodec.Query, seeds []string) []memorycodec.Query {
	kept := slices.DeleteFunc(slices.Clone(queries), func(query memorycodec.Query) bool {
		return query.Path() != f.path && !slices.Contains(seeds, query.Path())
	})
	if len(kept) == 0 && len(queries) > 0 {
		return queries[:1]
	}
	return kept
}

// plan keeps the enclosing symbols, direct references and related tests of a
// plan made for the seeds.
func (f findingFocus) plan(plan review.ContextPlan) review.ContextPlan {
	plan.Items = slices.DeleteFunc(slices.Clone(plan.Items), func(item review.ContextPlanItem) bool {
		return item.Stage == review.ContextStageRepositoryMap || item.Depth > 1
	})
	plan.StageOmitted = maps.Clone(plan.StageOmitted)
	delete(plan.StageOmitted, review.ContextStageRepositoryMap)
	return plan
}
