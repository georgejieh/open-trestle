package review

import (
	"errors"
	"slices"
	"strings"
)

// Learnings are notes the people who run reviews keep about how they want
// reviews done. From generation version 16 the generation context carries
// the ones the host selected for a review as the learnings object, labelled
// reviewer_stated_unverified like a reviewer note. Only the finder and the
// specialists receive them: no verification context, discussion or recheck
// carries them.

const (
	// MaxContextLearnings and MaxContextLearningBytes bound the learnings and
	// their text that one packet carries.
	MaxContextLearnings     = 16
	MaxContextLearningBytes = 8 << 10
	// MaxLearningTextBytes bounds the text of one learning.
	MaxLearningTextBytes = 500
	// MaxLearnings bounds the learnings a repository keeps, so it bounds the
	// learnings carried and counted as not listed together.
	MaxLearnings = 200
)

// ErrInvalidLearnings identifies malformed learnings.
var ErrInvalidLearnings = errors.New("invalid learnings")

// ContextLearning is one learning a review applies: its ID and text.
type ContextLearning struct {
	ID   string
	Text string
}

// ContextLearnings are the learnings one packet carries, in the host's
// order, and how many applying ones were left out.
type ContextLearnings struct {
	items     []learningWire
	notListed int
}

type learningsWire struct {
	Authority string         `json:"authority"`
	Items     []learningWire `json:"items"`
	NotListed int            `json:"not_listed,omitempty"`
}

type learningWire struct {
	ID        string   `json:"id"`
	Text      string   `json:"text"`
	RiskFlags []string `json:"risk_flags"`
}

// NewContextLearnings checks learnings, in the order the host selected them:
// at most MaxContextLearnings, with distinct IDs of the form L- and 8
// lowercase hex digits, and text of 1 to MaxLearningTextBytes bytes whose
// only control characters are newline and tab, MaxContextLearningBytes in
// all. notListed counts the applying learnings the host's selection left out.
func NewContextLearnings(learnings []ContextLearning, notListed int) (ContextLearnings, error) {
	value := ContextLearnings{notListed: notListed}
	for _, learning := range learnings {
		value.items = append(value.items, learningWire{ID: learning.ID, Text: learning.Text, RiskFlags: contextRiskTokens(detectSourceRisks("", learning.Text))})
	}
	if !validLearningItems(value.items, notListed) {
		return ContextLearnings{}, ErrInvalidLearnings
	}
	return value, nil
}

// Fit returns a copy whose text takes at most limit bytes: learnings are
// kept in order while they fit, and the first that does not and every one
// after it are counted as not listed.
func (l ContextLearnings) Fit(limit int) ContextLearnings {
	return l.fit(limit, func(item learningWire) int { return len(item.Text) })
}

// FitFields is Fit for the scanned fields the learnings add, one per text.
func (l ContextLearnings) FitFields(limit int) ContextLearnings {
	return l.fit(limit, func(learningWire) int { return 1 })
}

func (l ContextLearnings) fit(limit int, cost func(learningWire) int) ContextLearnings {
	value := ContextLearnings{notListed: l.notListed}
	used := 0
	for index, item := range l.items {
		if used+cost(item) > limit {
			value.notListed += len(l.items) - index
			break
		}
		value.items = append(value.items, item)
		used += cost(item)
	}
	return value
}

// IsZero reports that there is no learning to carry or count.
func (l ContextLearnings) IsZero() bool { return len(l.items) == 0 && l.notListed == 0 }

// Bytes is the text the learnings carry; it counts toward the packet's
// source byte budget.
func (l ContextLearnings) Bytes() int { return learningTextBytes(l.items) }

func (l ContextLearnings) wire() *learningsWire {
	if l.IsZero() {
		return nil
	}
	return &learningsWire{Authority: reviewerNoteAuthority, Items: append([]learningWire{}, l.items...), NotListed: l.notListed}
}

func learningTextBytes(items []learningWire) int {
	total := 0
	for _, item := range items {
		total += len(item.Text)
	}
	return total
}

func learningsWireBytes(wire *learningsWire) int {
	if wire == nil {
		return 0
	}
	return learningTextBytes(wire.Items)
}

// validLearningsWire checks recorded learnings: the authority, the bounds,
// distinct IDs, and risk flags re-derived from each text.
func validLearningsWire(wire *learningsWire) bool {
	if wire == nil {
		return true
	}
	return wire.Authority == reviewerNoteAuthority && wire.Items != nil && (len(wire.Items) > 0 || wire.NotListed > 0) && validLearningItems(wire.Items, wire.NotListed)
}

func validLearningItems(items []learningWire, notListed int) bool {
	if len(items) > MaxContextLearnings || notListed < 0 || notListed > MaxLearnings-len(items) || learningTextBytes(items) > MaxContextLearningBytes {
		return false
	}
	seen := map[string]bool{}
	for _, item := range items {
		if !validLearningID(item.ID) || seen[item.ID] || item.Text == "" || len(item.Text) > MaxLearningTextBytes || !reviewerNoteCharacters(item.Text) ||
			!slices.Equal(item.RiskFlags, contextRiskTokens(detectSourceRisks("", item.Text))) {
			return false
		}
		seen[item.ID] = true
	}
	return true
}

func validLearningID(value string) bool {
	digits, ok := strings.CutPrefix(value, "L-")
	if !ok || len(digits) != 8 {
		return false
	}
	for index := 0; index < len(digits); index++ {
		if !(digits[index] >= '0' && digits[index] <= '9' || digits[index] >= 'a' && digits[index] <= 'f') {
			return false
		}
	}
	return true
}

// WithLearnings returns a copy that carries learnings as the packet's
// learnings object. Their text counts toward the source byte budget: the
// caller fits it to what the selected sources left, and a copy that would
// exceed it is refused.
func (p ContextPacket) WithLearnings(learnings ContextLearnings) (ContextPacket, error) {
	if err := p.Validate(); err != nil {
		return ContextPacket{}, err
	}
	if !p.learnings.IsZero() || learnings.IsZero() {
		return ContextPacket{}, ErrInvalidLearnings
	}
	value := p
	value.learnings = learnings
	value.identity = deriveContextPacketIdentity(value)
	if err := value.Validate(); err != nil {
		return ContextPacket{}, err
	}
	return value, nil
}

// ContextLearningIDs reads the IDs of the learnings exact recorded generation
// context bytes carried, in order, and how many applying ones they left out.
// A context without learnings has none.
func ContextLearningIDs(payload []byte) (applied []string, notListed int, err error) {
	if len(payload) == 0 || len(payload) > maxProviderContextPacketBytes {
		return nil, 0, ErrInvalidContextPacketRequest
	}
	wire, err := decodeGenerationContextWire(payload)
	if err != nil || wire.Contract != "da-yu/review-context-packet" || !validLearningsWire(wire.Learnings) {
		return nil, 0, ErrInvalidContextPacketRequest
	}
	if wire.Learnings == nil {
		return nil, 0, nil
	}
	for _, item := range wire.Learnings.Items {
		applied = append(applied, item.ID)
	}
	return applied, wire.Learnings.NotListed, nil
}
