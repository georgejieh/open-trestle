package context

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"

	"github.com/georgejieh/da-yu/internal/learning"
	"github.com/georgejieh/da-yu/internal/review"
)

// WithLearnings returns a copy of a route-granting handler that carries, as
// the packet's learnings object, the learnings that learning.Select picks
// for the reviewed changed files: those the bound path filters do not leave
// out. Their text counts against the source byte budget, and the selected
// learnings that do not fit are counted in the packet. The learnings are
// bound into the handler identity.
func (h *Handler) WithLearnings(learnings []learning.Learning) (*Handler, error) {
	if h == nil || h.Validate() != nil || h.packetOnly || h.pipeline != nil || h.learnings != nil || len(learnings) == 0 || len(learnings) > learning.MaxLearnings {
		return nil, ErrInvalidHandler
	}
	value := *h
	value.learnings = make([]learning.Learning, len(learnings))
	for index, entry := range learnings {
		if entry.Validate() != nil || learning.Find(learnings[:index], entry.ID) >= 0 {
			return nil, ErrInvalidHandler
		}
		entry.Paths, entry.From = slices.Clone(entry.Paths), nil
		value.learnings[index] = entry
	}
	value.identity = value.deriveIdentity()
	return &value, nil
}

// contextLearnings are the learnings the handler carries for a review of the
// reviewed files, before they are fitted to the packet, with the applying
// ones selection left out counted.
func (h *Handler) contextLearnings(reviewed []string) (review.ContextLearnings, error) {
	entries, notListed := learning.Select(h.learnings, reviewed)
	var selected []review.ContextLearning
	for _, entry := range entries {
		selected = append(selected, review.ContextLearning{ID: entry.ID, Text: entry.Text})
	}
	return review.NewContextLearnings(selected, notListed)
}

// bindLearnings binds learnings to a handler identity: what selection reads
// of each.
func bindLearnings(handler string, learnings []learning.Learning) string {
	type entry struct {
		ID        string   `json:"id"`
		Text      string   `json:"text"`
		Paths     []string `json:"paths"`
		CreatedAt string   `json:"created_at"`
		Enabled   bool     `json:"enabled"`
	}
	entries := make([]entry, len(learnings))
	for index, value := range learnings {
		entries[index] = entry{value.ID, value.Text, value.Paths, value.CreatedAt.UTC().Format(time.RFC3339), value.Enabled}
	}
	encoded, _ := json.Marshal(struct {
		Contract  string  `json:"contract"`
		Version   int     `json:"version"`
		Handler   string  `json:"handler"`
		Learnings []entry `json:"learnings"`
	}{"da-yu/learning-context-assembly-handler", 1, handler, entries})
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}
