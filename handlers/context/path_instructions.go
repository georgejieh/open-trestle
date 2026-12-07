package context

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/internal/analysiscodec"
	memorycore "github.com/georgejieh/open-trestle/internal/memory"
	"github.com/georgejieh/open-trestle/internal/review"
)

// WithPathInstructions returns a copy of a route-granting handler that
// carries, as the packet's path_instructions, the entries of instructions
// (the instructions of the repository's review config) whose globs match a
// reviewed changed file: one the bound path filters do not leave out. They
// take at most review.MaxPathInstructionBytes, counted against the
// instruction files' budget and then the source byte budget, and the entries
// left out are counted in the packet. The entries are bound into the handler
// identity.
func (h *Handler) WithPathInstructions(instructions []review.PathInstruction) (*Handler, error) {
	if h == nil || h.Validate() != nil || h.packetOnly || h.pipeline != nil || h.pathInstructions != nil || len(instructions) == 0 {
		return nil, ErrInvalidHandler
	}
	if _, err := review.SelectPathInstructions(instructions, nil); err != nil {
		return nil, ErrInvalidHandler
	}
	value := *h
	value.pathInstructions = make([]review.PathInstruction, len(instructions))
	for index, instruction := range instructions {
		value.pathInstructions[index] = review.PathInstruction{Paths: slices.Clone(instruction.Paths), Text: instruction.Text}
	}
	value.identity = value.deriveIdentity()
	return &value, nil
}

// bindPathInstructions binds path instructions to a handler identity.
func bindPathInstructions(handler string, instructions []review.PathInstruction) string {
	type entry struct {
		Paths []string `json:"paths"`
		Text  string   `json:"text"`
	}
	entries := make([]entry, len(instructions))
	for index, instruction := range instructions {
		entries[index] = entry{instruction.Paths, instruction.Text}
	}
	encoded, _ := json.Marshal(struct {
		Contract     string  `json:"contract"`
		Version      int     `json:"version"`
		Handler      string  `json:"handler"`
		Instructions []entry `json:"path_instructions"`
	}{"open-trestle/path-instruction-context-assembly-handler", 1, handler, entries})
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

// reviewedPaths are the sorted paths of the changed and removed lines that
// the review admits as changed code: authorized, not left out by the bound
// filters, and, outside Go, not a lock, vendored or minified file. A changed
// line must also be text within the source size bound. These checks match
// the reasons the review records for the lines it leaves out, so a file the
// review omits never chooses what applies.
func (h *Handler) reviewedPaths(scope memorycore.Scope, contents map[string][]byte, changed, removed []analysiscodec.Item) []string {
	admitted := func(filePath string) bool {
		return scope.AllowsPath(filePath) && !h.filtered(filePath) && (strings.HasSuffix(filePath, ".go") || !excludedFallbackPath(filePath))
	}
	var paths []string
	for _, item := range changed {
		if !admitted(item.Path()) {
			continue
		}
		slice, ok := physicalLineSlice(contents[item.Path()], item.StartLine(), item.EndLine())
		if ok && len(slice) <= maximumContextSourceBytes && (strings.HasSuffix(item.Path(), ".go") || isFallbackText(slice)) {
			paths = append(paths, item.Path())
		}
	}
	for _, item := range removed {
		if admitted(item.Path()) {
			paths = append(paths, item.Path())
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}
