// Package learning keeps the learnings of a repository: short notes the
// people who run reviews write about how they want reviews done, each scoped
// to path globs, and picks the ones a review applies.
package learning

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/georgejieh/da-yu/internal/pathglob"
	"github.com/georgejieh/da-yu/internal/reviewapp"
)

// The store file, learnings.json, is readable JSON that a person may edit.
// Reading it is strict: an unknown field, a second document or a learning
// out of its bounds makes the whole file unreadable.
const (
	Contract      = "da-yu/learnings"
	schemaVersion = 1
	// MaxLearnings bounds the learnings of a repository.
	MaxLearnings = 200
	// MaxTextBytes bounds the text of one learning.
	MaxTextBytes = 500
	// MaxPaths bounds the globs of one learning.
	MaxPaths = 16
	// MaxBytes bounds the file, as the protected write does.
	MaxBytes = 4 << 20
	// MaxSelected and MaxSelectedBytes bound what one review applies.
	MaxSelected      = 16
	MaxSelectedBytes = 8 << 10
)

var (
	idPattern     = regexp.MustCompile(`^L-[0-9a-f]{8}$`)
	recordPattern = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{12}$`)
)

var (
	// ErrFull is the error of an add past MaxLearnings.
	ErrFull = fmt.Errorf("%d learnings are kept already", MaxLearnings)
	// ErrIDUsed is the error of an add whose ID another learning has.
	ErrIDUsed = errors.New("another learning has the same id")
	// ErrUnknown is the error of a change to an ID no learning has.
	ErrUnknown = errors.New("no learning has this id")
	// ErrTextEmpty, ErrTextLong and ErrTextNotText are why Text refuses a
	// text.
	ErrTextEmpty   = errors.New("the text is empty")
	ErrTextLong    = fmt.Errorf("the text is longer than %d bytes", MaxTextBytes)
	ErrTextNotText = errors.New("the text is not UTF-8 text, or it holds a control character other than a line break")
	// ErrPaths is why a learning's globs are refused.
	ErrPaths = fmt.Errorf("give at most %d path globs, each relative, with no empty, \".\" or \"..\" segment and at most one \"**\"", MaxPaths)
)

// Learning is one note. A learning without paths applies to the whole
// repository. From names the review record and finding key it came from,
// when it came from one.
type Learning struct {
	ID        string    `json:"id"`
	Text      string    `json:"text"`
	Paths     []string  `json:"paths"`
	CreatedAt time.Time `json:"created_at"`
	From      *From     `json:"from,omitempty"`
	Enabled   bool      `json:"enabled"`
}

// From is the review record and the finding key a learning came from.
type From struct {
	Record string `json:"record"`
	Key    string `json:"key"`
}

type storeFile struct {
	Contract  string     `json:"contract"`
	Version   int        `json:"schema_version"`
	Learnings []Learning `json:"learnings"`
}

// Text returns a learning's text as it is kept: CRLF line ends become LF and
// surrounding white space is trimmed. It refuses a text that is then empty,
// longer than MaxTextBytes, not UTF-8, or that holds a control or format
// character other than a line break.
func Text(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", ErrTextNotText
	}
	text := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	for _, character := range text {
		if character != '\n' && (unicode.IsControl(character) || unicode.In(character, unicode.Cf)) {
			return "", ErrTextNotText
		}
	}
	switch {
	case text == "":
		return "", ErrTextEmpty
	case len(text) > MaxTextBytes:
		return "", ErrTextLong
	}
	return text, nil
}

// Paths checks globs as a learning keeps them.
func Paths(globs []string) error {
	if len(globs) > MaxPaths {
		return ErrPaths
	}
	for _, glob := range globs {
		if pathglob.ValidStrict(glob) != nil {
			return ErrPaths
		}
	}
	return nil
}

// globCharacters puts each character a glob gives a meaning to in brackets.
var globCharacters = strings.NewReplacer("*", "[*]", "?", "[?]", "[", "[[]")

// FileGlob is the glob that matches filePath alone.
func FileGlob(filePath string) string { return globCharacters.Replace(filePath) }

// New is an enabled learning created at createdAt, whose ID derives from
// that time and its text.
func New(raw string, paths []string, createdAt time.Time) (Learning, error) {
	text, err := Text(raw)
	if err != nil {
		return Learning{}, err
	}
	if err := Paths(paths); err != nil {
		return Learning{}, err
	}
	createdAt = createdAt.UTC().Truncate(time.Second)
	return Learning{ID: NewID(createdAt, text), Text: text, Paths: slices.Clone(paths), CreatedAt: createdAt, Enabled: true}, nil
}

// NewID is "L-" and the first 8 hex digits of the SHA-256 of the creation
// time and the text. It stays the learning's ID when the text is edited.
func NewID(createdAt time.Time, text string) string {
	digest := sha256.Sum256([]byte(createdAt.UTC().Format(time.RFC3339) + "\n" + text))
	return "L-" + hex.EncodeToString(digest[:4])
}

// ValidID reports whether id has the form of a learning ID.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// Validate checks a learning against the bounds the store reads back.
func (l Learning) Validate() error {
	text, err := Text(l.Text)
	switch {
	case !ValidID(l.ID):
		return errors.New("the id is not L- and 8 lowercase hex digits")
	case err != nil:
		return err
	case text != l.Text:
		return errors.New("the text has white space around it or a carriage return")
	case Paths(l.Paths) != nil:
		return ErrPaths
	case l.CreatedAt.IsZero():
		return errors.New("created_at is missing")
	case l.From != nil && (!recordPattern.MatchString(l.From.Record) || !reviewapp.ValidFindingKey(l.From.Key)):
		return errors.New("from does not name a review record and a finding key")
	}
	return nil
}

// Decode reads a store file. A JSON error names its line.
func Decode(content []byte) ([]Learning, error) {
	if len(content) > MaxBytes {
		return nil, fmt.Errorf("larger than %d bytes", MaxBytes)
	}
	var file storeFile
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return nil, withLine(content, err)
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return nil, errors.New("more than one JSON document")
	}
	if file.Contract != Contract || file.Version != schemaVersion {
		return nil, fmt.Errorf("not a %s file of schema version %d", Contract, schemaVersion)
	}
	if len(file.Learnings) > MaxLearnings {
		return nil, fmt.Errorf("more than %d learnings", MaxLearnings)
	}
	ids := map[string]bool{}
	for index, value := range file.Learnings {
		if err := value.Validate(); err != nil {
			return nil, fmt.Errorf("learning %d: %w", index+1, err)
		}
		if ids[value.ID] {
			return nil, fmt.Errorf("learning %d: id %s is used twice", index+1, value.ID)
		}
		ids[value.ID] = true
	}
	if file.Learnings == nil {
		file.Learnings = []Learning{}
	}
	return file.Learnings, nil
}

// Encode writes the learnings as a store file.
func Encode(learnings []Learning) ([]byte, error) {
	kept := make([]Learning, len(learnings))
	for index, value := range learnings {
		if value.Paths == nil {
			value.Paths = []string{}
		}
		kept[index] = value
	}
	encoded, err := json.MarshalIndent(storeFile{Contract: Contract, Version: schemaVersion, Learnings: kept}, "", "  ")
	if err != nil {
		return nil, err
	}
	if len(encoded)+1 > MaxBytes {
		return nil, fmt.Errorf("the learnings take more than %d bytes", MaxBytes)
	}
	return append(encoded, '\n'), nil
}

// Add appends value, refusing a learning past MaxLearnings or with an ID
// another learning has.
func Add(learnings []Learning, value Learning) ([]Learning, error) {
	if len(learnings) >= MaxLearnings {
		return nil, ErrFull
	}
	if Find(learnings, value.ID) >= 0 {
		return nil, ErrIDUsed
	}
	return append(learnings, value), nil
}

// Find is the index of the learning with id, or -1.
func Find(learnings []Learning, id string) int {
	return slices.IndexFunc(learnings, func(value Learning) bool { return value.ID == id })
}

// Select returns the enabled learnings that apply to a review of the changed
// files paths: one without paths always applies, any other when one of its
// globs matches one of paths. The learning whose matching glob is most
// specific comes first, then the newest created. Learnings are taken in that
// order until MaxSelected of them, or the next one would take the text past
// MaxSelectedBytes; notListed counts the applying learnings left out.
func Select(learnings []Learning, paths []string) (selected []Learning, notListed int) {
	type match struct {
		value       Learning
		specificity int
	}
	var matches []match
	for _, value := range learnings {
		if !value.Enabled {
			continue
		}
		applies, specificity := len(value.Paths) == 0, -1
		for _, glob := range value.Paths {
			if slices.ContainsFunc(paths, func(filePath string) bool { return pathglob.Match(glob, filePath) }) {
				applies, specificity = true, max(specificity, Specificity(glob))
			}
		}
		if applies {
			matches = append(matches, match{value, specificity})
		}
	}
	slices.SortStableFunc(matches, func(a, b match) int {
		return cmp.Or(cmp.Compare(b.specificity, a.specificity), b.value.CreatedAt.Compare(a.value.CreatedAt), strings.Compare(a.value.ID, b.value.ID))
	})
	selected = []Learning{}
	used := 0
	for _, match := range matches {
		if len(selected) == MaxSelected || used+len(match.value.Text) > MaxSelectedBytes {
			break
		}
		selected = append(selected, match.value)
		used += len(match.value.Text)
	}
	return selected, len(matches) - len(selected)
}

// Specificity is how much of a path a glob fixes: its bytes outside "*" and
// "?", with a bracket expression counted as one byte. A learning without
// paths ranks below every glob.
func Specificity(glob string) int {
	count := 0
	for index := 0; index < len(glob); index++ {
		switch glob[index] {
		case '*', '?':
		case '[':
			if end := strings.IndexByte(glob[index+1:], ']'); end >= 0 {
				index += end + 1
			}
			count++
		default:
			count++
		}
	}
	return count
}

// withLine names the line of a JSON error that carries an offset.
func withLine(content []byte, err error) error {
	offset := int64(-1)
	var syntax *json.SyntaxError
	var mismatch *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax):
		offset = syntax.Offset
	case errors.As(err, &mismatch):
		offset = mismatch.Offset
	}
	if offset < 0 || offset > int64(len(content)) {
		return err
	}
	return fmt.Errorf("line %d: %w", 1+bytes.Count(content[:offset], []byte{'\n'}), err)
}
