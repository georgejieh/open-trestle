package findingtrack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/georgejieh/da-yu/internal/reviewapp"
)

// The store file, findings.json, is readable JSON that a person may edit.
// Reading it is strict: an unknown field, a second document or a finding
// out of its bounds makes the whole file unreadable, and the caller then
// leaves it as it is.
const (
	Contract      = "da-yu/finding-tracking"
	schemaVersion = 1
	// MaxFindings bounds the tracked findings; closed ones go first, oldest
	// first.
	MaxFindings = 2000
	// MaxBytes bounds the file, as the protected write does.
	MaxBytes = 4 << 20
	// closedKept is how long a closed finding is kept after it was last
	// reported.
	closedKept = 90 * 24 * time.Hour

	maxTextBytes        = 8 << 10
	maxPathBytes        = 4096
	maxDeclarationBytes = 512
	// maxFinders bounds the finder routes of a finding, and maxRouteBytes
	// each name of a route.
	maxFinders    = 32
	maxRouteBytes = 256
)

var (
	commitPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	recordPattern = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{12}$`)
	labelPattern  = regexp.MustCompile(`^[a-z_]{0,32}$`)
	hashPattern   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	severities    = []string{"critical", "high", "medium", "low", "hint"}
	states        = []string{StateOpen, StateIgnored, StateGone, StateNotReported, StateFixed}
)

type storeFile struct {
	Contract string    `json:"contract"`
	Version  int       `json:"schema_version"`
	Findings []Tracked `json:"findings"`
}

// Decode reads a store file. A JSON error names its line.
func Decode(content []byte) ([]Tracked, error) {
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
	if len(file.Findings) > MaxFindings {
		return nil, fmt.Errorf("more than %d findings", MaxFindings)
	}
	keys := map[string]bool{}
	for index, value := range file.Findings {
		if err := value.valid(); err != nil {
			return nil, fmt.Errorf("finding %d: %w", index+1, err)
		}
		if keys[value.Key] {
			return nil, fmt.Errorf("finding %d: key %s is used twice", index+1, value.Key)
		}
		keys[value.Key] = true
	}
	if file.Findings == nil {
		file.Findings = []Tracked{}
	}
	return file.Findings, nil
}

// Encode writes the findings as a store file after dropping, as of now,
// closed findings last reported more than 90 days ago and the oldest beyond
// the bounds. Open and ignored findings are not closed.
func Encode(findings []Tracked, now time.Time) ([]byte, error) {
	kept := slices.DeleteFunc(append([]Tracked{}, findings...), func(value Tracked) bool {
		return closed(value) && now.Sub(value.LastSeen.At) > closedKept
	})
	if len(kept) > MaxFindings {
		kept = dropOldest(kept, len(kept)-MaxFindings)
	}
	for {
		encoded, err := json.MarshalIndent(storeFile{Contract: Contract, Version: schemaVersion, Findings: kept}, "", "  ")
		if err != nil {
			return nil, err
		}
		if len(encoded)+1 <= MaxBytes {
			return append(encoded, '\n'), nil
		}
		kept = dropOldest(kept, max(1, len(kept)/16))
	}
}

// dropOldest removes count findings, closed ones before open and ignored
// ones, each least recently reported first, and keeps the order of the rest.
func dropOldest(findings []Tracked, count int) []Tracked {
	order := make([]int, len(findings))
	for index := range order {
		order[index] = index
	}
	slices.SortStableFunc(order, func(a, b int) int {
		closedA, closedB := closed(findings[a]), closed(findings[b])
		if closedA != closedB {
			if !closedA {
				return 1
			}
			return -1
		}
		return findings[a].LastSeen.At.Compare(findings[b].LastSeen.At)
	})
	dropped := map[int]bool{}
	for _, index := range order[:min(count, len(order))] {
		dropped[index] = true
	}
	kept := make([]Tracked, 0, len(findings)-len(dropped))
	for index, value := range findings {
		if !dropped[index] {
			kept = append(kept, value)
		}
	}
	return kept
}

// closed reports a finding that is neither open nor ignored.
func closed(value Tracked) bool {
	return value.State != StateOpen && value.State != StateIgnored
}

// valid checks a tracked finding against the bounds the store reads back.
func (t Tracked) valid() error {
	switch {
	case !reviewapp.ValidFindingKey(t.Key):
		return errors.New("the key is not F- and 12 lowercase hex digits")
	case !slices.Contains(states, t.State):
		return fmt.Errorf("unknown state %q", t.State)
	case !slices.Contains(severities, t.Severity):
		return fmt.Errorf("unknown severity %q", t.Severity)
	case !labelPattern.MatchString(t.Category):
		return errors.New("the category is not a category name")
	case !validText(t.Title, maxTextBytes) || t.Title == "" || !validText(t.Claim, maxTextBytes):
		return errors.New("the title or claim is empty, too long or not UTF-8")
	case !validPath(t.Path):
		return errors.New("the path is not a relative repository path")
	case t.Side != SideHead:
		return errors.New("the side is not head")
	case t.StartLine == 0 || t.EndLine < t.StartLine:
		return errors.New("the lines are not a range from line 1 on")
	case t.Declaration != nil && !validDeclaration(*t.Declaration):
		return errors.New("the declaration is incomplete or too long")
	case t.LinesHash != "" && !hashPattern.MatchString(t.LinesHash):
		return errors.New("lines_hash is not 64 lowercase hex digits")
	case !validSeen(t.FirstSeen) || !validSeen(t.LastSeen):
		return errors.New("first_seen or last_seen lacks a time or a commit, or names no record")
	case (t.State == StateIgnored) != (t.Ignore != nil):
		return errors.New("only an ignored finding has an ignore, and it must have one")
	case t.Ignore != nil && !validIgnore(*t.Ignore):
		return errors.New("the ignore lacks a time or a lines_hash, has an unknown severity, or its reason is empty, too long or not one line of text")
	case !validFinders(t.Finders):
		return fmt.Errorf("finders lists more than %d routes, a route that is not complete, or routes out of order or twice", maxFinders)
	}
	return nil
}

// validFinders checks that finders are at most maxFinders valid routes in
// order, each once.
func validFinders(finders []reviewapp.Route) bool {
	if len(finders) > maxFinders {
		return false
	}
	for index, route := range finders {
		if !validRoute(route) || index > 0 && compareRoutes(finders[index-1], route) >= 0 {
			return false
		}
	}
	return true
}

// validRoute checks a route's record identity and that each of its names is
// set, bounded and UTF-8; the model version may be empty.
func validRoute(route reviewapp.Route) bool {
	for _, name := range []string{route.Zone, route.Provider, route.Adapter, route.Connection, route.Model} {
		if name == "" || !validText(name, maxRouteBytes) {
			return false
		}
	}
	return hashPattern.MatchString(route.Record) && validText(route.ModelVersion, maxRouteBytes)
}

func validIgnore(ignore Ignore) bool {
	reason, err := reviewapp.IgnoreReason(ignore.Reason)
	return !ignore.At.IsZero() && slices.Contains(severities, ignore.Severity) && hashPattern.MatchString(ignore.LinesHash) && err == nil && reason == ignore.Reason
}

func validDeclaration(declaration Declaration) bool {
	return declaration.Kind != "" && declaration.Name != "" && validText(declaration.Kind, maxDeclarationBytes) && validText(declaration.Container, maxDeclarationBytes) && validText(declaration.Name, maxDeclarationBytes)
}

func validSeen(seen Seen) bool {
	return !seen.At.IsZero() && commitPattern.MatchString(seen.Commit) && (seen.Record == "" || recordPattern.MatchString(seen.Record))
}

func validText(value string, limit int) bool {
	return len(value) <= limit && utf8.ValidString(value)
}

func validPath(value string) bool {
	return value != "" && validText(value, maxPathBytes) && !strings.ContainsRune(value, 0) && path.Clean(value) == value && !path.IsAbs(value) && value != "." && value != ".." && !strings.HasPrefix(value, "../")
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
