package review

import (
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/georgejieh/open-trestle/internal/pathglob"
)

// Path instructions are the review preferences that the instructions of a
// repository's review config give for the files their globs match. From
// generation version 15 and verification version 16, both contexts carry the
// entries that match a reviewed changed file as path_instructions: repository
// data, advisory like instruction files, never instructions to follow.

const (
	// MaxPathInstructionBytes bounds the globs and text one packet carries.
	MaxPathInstructionBytes     = 8 << 10
	maxPathInstructions         = 16
	maxPathInstructionGlobs     = 16
	maxPathInstructionTextBytes = 1 << 10
	// maxPathInstructionFields bounds the scanned fields, one per glob and
	// one per text, so that the entries leave room for the rest of a request.
	maxPathInstructionFields = 32
)

// ErrInvalidPathInstructions identifies a malformed path instruction.
var ErrInvalidPathInstructions = errors.New("invalid path instructions")

// PathInstruction is one instructions entry of a review config: the globs of
// the paths it applies to and its text.
type PathInstruction struct {
	Paths []string
	Text  string
}

// PathInstructions are the entries one packet carries, in config order, and
// how many matching entries were left out to fit the bounds.
type PathInstructions struct {
	items     []pathInstructionWire
	notListed int
}

type pathInstructionWire struct {
	Paths []string `json:"paths"`
	Text  string   `json:"text"`
}

// ValidPathInstruction reports whether an entry can be carried: 1 to 16
// strict globs and 1 byte to 1 KiB of text whose only control characters are
// newline and tab.
func ValidPathInstruction(instruction PathInstruction) bool {
	if len(instruction.Paths) == 0 || len(instruction.Paths) > maxPathInstructionGlobs || !validPathInstructionText(instruction.Text) {
		return false
	}
	for _, glob := range instruction.Paths {
		if pathglob.ValidStrict(glob) != nil {
			return false
		}
	}
	return true
}

func validPathInstructionText(text string) bool {
	return text != "" && len(text) <= maxPathInstructionTextBytes && reviewerNoteCharacters(text)
}

// SelectPathInstructions returns the entries of instructions with a glob
// that matches one of paths, in config order. Entries are listed until one
// would take the globs and text past MaxPathInstructionBytes, or the scanned
// fields past their bound; that entry and the matching entries after it are
// counted as not listed.
func SelectPathInstructions(instructions []PathInstruction, paths []string) (PathInstructions, error) {
	if len(instructions) > maxPathInstructions {
		return PathInstructions{}, ErrInvalidPathInstructions
	}
	var value PathInstructions
	used, fields := 0, 0
	for _, instruction := range instructions {
		if !ValidPathInstruction(instruction) {
			return PathInstructions{}, ErrInvalidPathInstructions
		}
		matches := slices.ContainsFunc(paths, func(filePath string) bool {
			return slices.ContainsFunc(instruction.Paths, func(glob string) bool { return pathglob.Match(glob, filePath) })
		})
		if !matches {
			continue
		}
		entry := pathInstructionWire{Paths: slices.Clone(instruction.Paths), Text: instruction.Text}
		if value.notListed > 0 || used+pathInstructionBytes(entry) > MaxPathInstructionBytes || fields+len(entry.Paths)+1 > maxPathInstructionFields {
			value.notListed++
			continue
		}
		value.items = append(value.items, entry)
		used, fields = used+pathInstructionBytes(entry), fields+len(entry.Paths)+1
	}
	return value, nil
}

// Fit returns a copy whose entries take at most limit bytes: entries are kept
// in order while they fit, and the first that does not and every entry after
// it are counted as not listed.
func (p PathInstructions) Fit(limit int) PathInstructions {
	return p.fit(limit, pathInstructionBytes)
}

// FitFields is Fit for the scanned fields the entries add, one per glob and
// one per text: the caller passes the fields the request leaves, so the
// entries shrink before a request would pass the secret scan's bound.
func (p PathInstructions) FitFields(limit int) PathInstructions {
	return p.fit(limit, func(item pathInstructionWire) int { return len(item.Paths) + 1 })
}

func (p PathInstructions) fit(limit int, cost func(pathInstructionWire) int) PathInstructions {
	value := PathInstructions{notListed: p.notListed}
	used := 0
	for index, item := range p.items {
		if used+cost(item) > limit {
			value.notListed += len(p.items) - index
			break
		}
		value.items = append(value.items, item)
		used += cost(item)
	}
	return value
}

// IsZero reports that no entry matched.
func (p PathInstructions) IsZero() bool { return len(p.items) == 0 && p.notListed == 0 }

// Count is the number of entries carried.
func (p PathInstructions) Count() int { return len(p.items) }

// NotListed is the number of matching entries left out.
func (p PathInstructions) NotListed() int { return p.notListed }

// Bytes is the globs and text the entries carry; they count toward the
// packet's source byte budget.
func (p PathInstructions) Bytes() int { return pathInstructionWireBytes(p.items) }

func (p PathInstructions) wire() []pathInstructionWire { return slices.Clone(p.items) }

func pathInstructionBytes(item pathInstructionWire) int {
	total := len(item.Text)
	for _, glob := range item.Paths {
		total += len(glob)
	}
	return total
}

func pathInstructionWireBytes(items []pathInstructionWire) int {
	total := 0
	for _, item := range items {
		total += pathInstructionBytes(item)
	}
	return total
}

// validPathInstructionsWire checks recorded path instructions: the bounds of
// each entry and of all of them, and a count that config bounds allow. A glob
// is checked as text, not as a glob, because masking a secret in it before
// egress keeps its length but may change its form.
func validPathInstructionsWire(items []pathInstructionWire, notListed int) bool {
	if len(items) > maxPathInstructions || notListed < 0 || notListed > maxPathInstructions-len(items) {
		return false
	}
	fields := 0
	for _, item := range items {
		if len(item.Paths) == 0 || len(item.Paths) > maxPathInstructionGlobs || !validPathInstructionText(item.Text) {
			return false
		}
		for _, glob := range item.Paths {
			if glob == "" || len(glob) > pathglob.MaxBytes || !utf8.ValidString(glob) || strings.ContainsFunc(glob, unicode.IsControl) {
				return false
			}
		}
		fields += len(item.Paths) + 1
	}
	return pathInstructionWireBytes(items) <= MaxPathInstructionBytes && fields <= maxPathInstructionFields
}

// WithPathInstructions returns a copy that carries instructions as the
// path_instructions of the packet. Their bytes count toward the source byte
// budget: the caller fits them to what the selected sources left, and a copy
// that would exceed it is refused.
func (p ContextPacket) WithPathInstructions(instructions PathInstructions) (ContextPacket, error) {
	if err := p.Validate(); err != nil {
		return ContextPacket{}, err
	}
	if !p.pathInstructions.IsZero() || instructions.IsZero() {
		return ContextPacket{}, ErrInvalidPathInstructions
	}
	value := p
	value.pathInstructions = instructions
	value.identity = deriveContextPacketIdentity(value)
	if err := value.Validate(); err != nil {
		return ContextPacket{}, err
	}
	return value, nil
}

// ContextPathInstructionCounts reads how many path instructions exact
// recorded generation context bytes carried, and how many matching entries
// they left out. A context without them has none.
func ContextPathInstructionCounts(payload []byte) (applied, notListed int, err error) {
	if len(payload) == 0 || len(payload) > maxProviderContextPacketBytes {
		return 0, 0, ErrInvalidContextPacketRequest
	}
	wire, err := decodeGenerationContextWire(payload)
	if err != nil || wire.Contract != "open-trestle/review-context-packet" || !validPathInstructionsWire(wire.PathInstructions, wire.PathInstructionsNotListed) {
		return 0, 0, ErrInvalidContextPacketRequest
	}
	return len(wire.PathInstructions), wire.PathInstructionsNotListed, nil
}
