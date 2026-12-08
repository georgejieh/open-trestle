package localreview

import (
	"bytes"
	"cmp"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/georgejieh/da-yu/diagnostics"
	"github.com/georgejieh/da-yu/internal/reviewapp"
)

// The states of a carried finding.
const (
	// CarriedOpen is open, on lines the commits since left as they were.
	CarriedOpen = "open"
	// CarriedIgnored is a finding you ignored, on lines the commits since
	// left as they were. It never blocks.
	CarriedIgnored = "ignored"
	// CarriedNotRechecked is a finding whose lines the commits since
	// changed, and that nothing checked again. It counts as open.
	CarriedNotRechecked = "not_rechecked"
)

// CarriedFinding is a finding of your last review of the branch that a
// review of the commits since did not report again, as that review tracked
// it: its key, severity, category, title and head lines.
type CarriedFinding struct {
	Key         string `json:"key"`
	Severity    string `json:"severity"`
	Category    string `json:"category,omitempty"`
	Title       string `json:"title"`
	Path        string `json:"path"`
	StartLine   uint32 `json:"start_line"`
	EndLine     uint32 `json:"end_line"`
	PreExisting bool   `json:"pre_existing"`
	State       string `json:"state"`
}

// Incremental is what `yu review` carried into a review of the commits
// since your last review of the branch: Since is that review's head commit,
// Carried its findings this review did not report, counted ones first, and
// Unlisted the carried findings the result had no room to list.
type Incremental struct {
	Since    string           `json:"since"`
	Carried  []CarriedFinding `json:"carried"`
	Unlisted int              `json:"unlisted,omitempty"`
}

// CarriedCount says what the counted carried findings, the open and not
// rechecked ones, do to the exit status: Blocking when one blocks CI (see
// BlocksCI), High when one is high or critical and not pre-existing, and Any
// when there is one.
type CarriedCount struct {
	Blocking, High, Any bool
}

var (
	carriedSeverities = []string{"critical", "high", "medium", "low", "hint"}
	carriedStates     = []string{CarriedOpen, CarriedIgnored, CarriedNotRechecked}
	carriedCommit     = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	carriedCategory   = regexp.MustCompile(`^[a-z_]{0,32}$`)
)

const maxCarriedTextBytes = 8 << 10

// NewIncremental is the incremental record of a review since the review of
// since: the counted findings first, each kind by severity, then by key.
func NewIncremental(since string, carried []CarriedFinding) *Incremental {
	sorted := slices.Clone(carried)
	if sorted == nil {
		sorted = []CarriedFinding{}
	}
	slices.SortStableFunc(sorted, func(a, b CarriedFinding) int {
		return cmp.Or(cmp.Compare(b.counted(), a.counted()), cmp.Compare(carriedSeverity(b.Severity), carriedSeverity(a.Severity)), cmp.Compare(a.Key, b.Key))
	})
	return &Incremental{Since: since, Carried: sorted}
}

// carriedSeverity orders a severity name from 0 for hint to 4 for critical.
func carriedSeverity(value string) int {
	return diagnostics.ReviewSeverity(value).Rank()
}

// counted reports a carried finding that counts as if found now.
func (f CarriedFinding) counted() int {
	if f.State == CarriedOpen || f.State == CarriedNotRechecked {
		return 1
	}
	return 0
}

// Count is what the carried findings do to the exit status.
func (i *Incremental) Count() CarriedCount {
	var count CarriedCount
	if i == nil {
		return count
	}
	for _, value := range i.Carried {
		if value.counted() == 0 {
			continue
		}
		severity := diagnostics.ReviewSeverity(value.Severity).Severity()
		count.Any = true
		count.Blocking = count.Blocking || BlocksCI(severity, value.PreExisting)
		count.High = count.High || severity == diagnostics.SeverityError && !value.PreExisting
	}
	return count
}

// Listed is the record with at most limit carried findings listed and the
// rest counted in Unlisted.
func (i *Incremental) Listed(limit int) *Incremental {
	limit = min(max(limit, 0), len(i.Carried))
	return &Incremental{Since: i.Since, Carried: slices.Clone(i.Carried[:limit]), Unlisted: i.Unlisted + len(i.Carried) - limit}
}

func (i *Incremental) clone() *Incremental {
	if i == nil {
		return nil
	}
	return i.Listed(len(i.Carried))
}

// WithCarriedFindings adds what `yu review` carried from your last
// review of the branch to a result. A completed result with a counted
// carried finding that blocks CI becomes blocked, and the exit policies
// count the carried findings as if this review had found them; neither ever
// relaxes anything. When the whole list does not fit the result's output
// bounds, fewer are listed and the rest counted.
func WithCarriedFindings(result Result, incremental *Incremental) Result {
	if !result.valid || incremental == nil || result.wire.Investigation != nil {
		return result
	}
	with := result
	with.sealedJSON, with.sealedText = nil, nil
	with.carried = incremental.Count()
	if with.wire.RunStatus == "succeeded" && with.carried.Blocking {
		with.wire.CI = "blocked"
	}
	for listed := len(incremental.Carried); ; listed /= 2 {
		with.wire.Incremental = incremental.Listed(listed)
		if fitsOutputBounds(with) {
			return with
		}
		if listed == 0 {
			with.wire.Incremental = nil
			return with
		}
	}
}

// fitsOutputBounds reports whether a result's JSON, and its text and Markdown
// at every option, stay within their bounds.
func fitsOutputBounds(result Result) bool {
	var text, markdown bytes.Buffer
	_, err := EncodeResult(result)
	return err == nil && RenderResultWithOptions(&text, result, maximalText) == nil && RenderResultMarkdown(&markdown, result, maximalText) == nil
}

// valid checks a parsed incremental record: a commit, and carried findings
// with distinct keys, known severities and states, one line of text and
// repository paths.
func (i *Incremental) valid() bool {
	if i == nil {
		return true
	}
	if !carriedCommit.MatchString(i.Since) || i.Carried == nil || i.Unlisted < 0 {
		return false
	}
	keys := map[string]bool{}
	for _, value := range i.Carried {
		text := value.Title != "" && len(value.Title) <= maxCarriedTextBytes && utf8.ValidString(value.Title) && !strings.ContainsFunc(value.Title, unicode.IsControl)
		if keys[value.Key] || !reviewapp.ValidFindingKey(value.Key) || !slices.Contains(carriedSeverities, value.Severity) || !carriedCategory.MatchString(value.Category) || !text || !carriedPath(value.Path) || value.StartLine == 0 || value.EndLine < value.StartLine || !slices.Contains(carriedStates, value.State) {
			return false
		}
		keys[value.Key] = true
	}
	return true
}

// raises reports a parsed record that explains a blocked disposition: a
// listed finding that blocks, or findings it had no room to list.
func (i *Incremental) raises() bool {
	return i != nil && (i.Count().Blocking || i.Unlisted > 0)
}

func carriedPath(value string) bool {
	return value != "" && len(value) <= 4096 && utf8.ValidString(value) && !strings.ContainsRune(value, 0) && path.Clean(value) == value && !path.IsAbs(value) && value != ".." && !strings.HasPrefix(value, "../")
}

// Sections splits the listed findings into the open and ignored ones, still
// open since the earlier review, and the not rechecked ones.
func (i *Incremental) Sections() (open, notRechecked []CarriedFinding) {
	for _, value := range i.Carried {
		if value.State == CarriedNotRechecked {
			notRechecked = append(notRechecked, value)
		} else {
			open = append(open, value)
		}
	}
	return open, notRechecked
}

// shortCommit is the first 12 hex digits of a commit, as review output
// names commits.
func shortCommit(commit string) string {
	return commit[:min(len(commit), 12)]
}

// CarriedNote is what a carried finding's state and class add to it, or
// empty.
func CarriedNote(value CarriedFinding) string {
	switch {
	case value.State == CarriedIgnored:
		return "ignored by you; it never blocks CI"
	case value.PreExisting:
		return "pre-existing; it never blocks CI"
	}
	return ""
}

// Carried section texts, shared by every output.
const (
	CarriedOpenNote         = "Carried from your last review of the branch; they count as if found now."
	CarriedNotRecheckedNote = "The commits since changed their lines and nothing checked them again, so they count as if found now; yu review --branch checks them again."
)

// CarriedUnlistedNote counts the carried findings the result had no room to
// list, or is empty.
func CarriedUnlistedNote(count int) string {
	if count == 0 {
		return ""
	}
	return fmt.Sprintf("%d more carried finding%s not listed; yu findings lists them", count, plural(count))
}

// IncrementalText renders the carried sections of text output, or nothing.
func IncrementalText(incremental *Incremental) string {
	if incremental == nil {
		return ""
	}
	var buffer bytes.Buffer
	open, notRechecked := incremental.Sections()
	write := func(heading, note string, values []CarriedFinding) {
		if len(values) == 0 {
			return
		}
		fmt.Fprintf(&buffer, "%s: %d\nnote: %s\n", heading, len(values), note)
		for _, value := range values {
			fmt.Fprintf(&buffer, "carried: %s %s\nsource: %s\nkey: %s\n", value.Severity, value.Title, SourceText(value.Path, diagnostics.LineSideHead, value.StartLine, value.EndLine, 0), value.Key)
			if value.Category != "" {
				fmt.Fprintf(&buffer, "category: %s\n", value.Category)
			}
			if note := CarriedNote(value); note != "" {
				fmt.Fprintf(&buffer, "state: %s\n", note)
			}
		}
	}
	write("still open since "+shortCommit(incremental.Since), CarriedOpenNote, open)
	write("not rechecked", CarriedNotRecheckedNote, notRechecked)
	if note := CarriedUnlistedNote(incremental.Unlisted); note != "" {
		buffer.WriteString("carried, not listed: " + note + "\n")
	}
	return buffer.String()
}

// IncrementalMarkdown renders the carried sections of Markdown output, or
// nothing.
func IncrementalMarkdown(incremental *Incremental) string {
	if incremental == nil {
		return ""
	}
	var buffer bytes.Buffer
	open, notRechecked := incremental.Sections()
	write := func(heading, note string, values []CarriedFinding) {
		if len(values) == 0 {
			return
		}
		fmt.Fprintf(&buffer, "\n### %s\n\n%s\n\n", heading, MarkdownText(note))
		for _, value := range values {
			fmt.Fprintf(&buffer, "- **%s: %s** (%s, %s", markdownSeverity(diagnostics.ReviewSeverity(value.Severity)), MarkdownText(value.Title), MarkdownCode(fmt.Sprintf("%s:%d-%d", value.Path, value.StartLine, value.EndLine)), MarkdownCode(value.Key))
			if value.Category != "" {
				buffer.WriteString(", " + MarkdownText(value.Category))
			}
			buffer.WriteString(")\n")
			if note := CarriedNote(value); note != "" {
				buffer.WriteString("  " + MarkdownText(strings.ToUpper(note[:1])+note[1:]) + ".\n")
			}
		}
	}
	write("Still open since "+MarkdownCode(shortCommit(incremental.Since)), CarriedOpenNote, open)
	write("Not rechecked", CarriedNotRecheckedNote, notRechecked)
	if note := CarriedUnlistedNote(incremental.Unlisted); note != "" {
		buffer.WriteString("\n_" + strings.ToUpper(note[:1]) + MarkdownText(note[1:]) + "._\n")
	}
	return buffer.String()
}
