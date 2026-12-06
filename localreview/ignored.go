package localreview

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/georgejieh/open-trestle/diagnostics"
	"github.com/georgejieh/open-trestle/internal/reviewapp"
)

// IgnoredFinding is a distinct finding of the review that matches a finding
// you ignored: its representative's identity, its tracked key and your
// reason.
type IgnoredFinding struct {
	FindingIdentity string `json:"finding_identity"`
	Key             string `json:"key"`
	Reason          string `json:"reason"`
}

// IgnoredFindings lists, in rank order, the distinct findings of a review
// that match findings you ignored. They never block: a review whose every
// blocking finding is ignored is advisory (inconclusive).
type IgnoredFindings struct {
	Count    int              `json:"count"`
	Findings []IgnoredFinding `json:"findings"`
}

func (f *IgnoredFindings) valid(ranked func(string) bool) bool {
	if f == nil {
		return true
	}
	seen := map[string]bool{}
	for _, value := range f.Findings {
		reason, err := reviewapp.IgnoreReason(value.Reason)
		if seen[value.FindingIdentity] || !ranked(value.FindingIdentity) || !reviewapp.ValidFindingKey(value.Key) || err != nil || reason != value.Reason {
			return false
		}
		seen[value.FindingIdentity] = true
	}
	return f.Count == len(f.Findings) && f.Count > 0
}

// WithIgnoredFindings marks the distinct findings of a completed result that
// match findings you ignored: reasons maps a representative's identity to
// your reason and keys to its tracked key. A finding without a key or a
// valid reason stays reported. When no finding that is not ignored blocks
// and the repository's checks found no regression, the CI disposition
// becomes inconclusive. A result the list would push past its output bounds
// is returned unchanged.
func WithIgnoredFindings(result Result, keys, reasons map[string]string) Result {
	if !result.valid || len(reasons) == 0 || result.wire.Investigation != nil {
		return result
	}
	report, err := result.Report()
	if err != nil {
		return result
	}
	list := IgnoredFindings{Findings: []IgnoredFinding{}}
	blocking := false
	var reported []MergedFinding
	for _, group := range report.Ranked {
		identity := group.Finding.Identity
		reason, err := reviewapp.IgnoreReason(reasons[identity])
		if _, ok := reasons[identity]; !ok || err != nil || !reviewapp.ValidFindingKey(keys[identity]) {
			blocking = blocking || group.Blocking()
			reported = append(reported, group)
			continue
		}
		list.Findings = append(list.Findings, IgnoredFinding{FindingIdentity: identity, Key: keys[identity], Reason: reason})
	}
	if len(list.Findings) == 0 {
		return result
	}
	list.Count = len(list.Findings)
	with := result
	with.sealedJSON, with.sealedText = nil, nil
	with.wire.Ignored, with.ignored = &list, true
	if walkthrough := with.wire.Walkthrough.clone(); walkthrough != nil {
		walkthrough.Risk = walkthrough.Risk.ForReported(reported)
		with.wire.Walkthrough = walkthrough
	}
	if with.wire.Status == "findings" && with.wire.CI == "blocked" && with.wire.CheckRegressions == nil && !blocking {
		with.wire.CI = "inconclusive"
	}
	var text, markdown bytes.Buffer
	if _, err := EncodeResult(with); err != nil || RenderResultWithOptions(&text, with, maximalText) != nil || RenderResultMarkdown(&markdown, with, maximalText) != nil {
		return result
	}
	return with
}

// ignoredIdentities is every diagnostic finding this process marked ignored:
// the contributors of each ignored distinct finding.
func (r Result) ignoredIdentities() map[string]bool {
	identities := map[string]bool{}
	if !r.ignored {
		return identities
	}
	report, err := r.Report()
	if err != nil {
		return identities
	}
	reasons := report.IgnoredReasons()
	for _, group := range report.Ranked {
		if _, ok := reasons[group.Finding.Identity]; ok {
			for _, contributor := range group.Contributors {
				identities[contributor.Identity] = true
			}
		}
	}
	return identities
}

// IgnoredSection is the ranked findings options.Ignored names, in rank
// order. FindingSections leaves them out.
func IgnoredSection(ranked []MergedFinding, options RenderOptions) []MergedFinding {
	var ignored []MergedFinding
	for _, group := range ranked {
		if _, ok := options.Ignored[group.Finding.Identity]; ok {
			ignored = append(ignored, group)
		}
	}
	return ignored
}

// MaxListedIgnored bounds the ignored findings that output lists with their
// reasons, so that reasons cannot push it past its bound; the rest are
// counted.
const MaxListedIgnored = 32

// UnlistedIgnoredNote counts the ignored findings past MaxListedIgnored, or
// is empty.
func UnlistedIgnoredNote(count int) string {
	if count <= MaxListedIgnored {
		return ""
	}
	return fmt.Sprintf("%d more ignored findings are not listed; trestle findings lists them all", count-MaxListedIgnored)
}

// ResemblesNote says that a finding is close to a finding you ignored but
// not close enough for the ignore to hold.
func ResemblesNote(key string) string {
	return "resembles the ignored finding " + key + ", but not closely enough for the ignore to hold, so it is reported"
}

// IgnoredNote is the line that counts the findings you ignored, or empty.
func IgnoredNote(count int, listed bool) string {
	switch {
	case count == 0:
		return ""
	case listed:
		return fmt.Sprintf("Ignored by you: %d", count)
	}
	return fmt.Sprintf("Ignored by you: %d (add --all to list them; they never block CI)", count)
}

// ignoredText renders the ignored section of text output: the count, and
// with --all each finding with your reason.
func ignoredText(ranked []MergedFinding, options RenderOptions, labels func(MergedFinding) []string) string {
	ignored := IgnoredSection(ranked, options)
	listed := options.Strictness == diagnostics.StrictnessAll
	note := IgnoredNote(len(ignored), listed)
	if note == "" {
		return ""
	}
	var buffer strings.Builder
	buffer.WriteString(strings.ToLower(note[:1]) + note[1:] + "\n")
	if listed {
		for _, group := range ignored[:min(len(ignored), MaxListedIgnored)] {
			buffer.WriteString(FindingText(group, labels(group), options.Keys[group.Finding.Identity]))
			buffer.WriteString("ignore reason: " + options.Ignored[group.Finding.Identity] + "\n")
		}
		if note := UnlistedIgnoredNote(len(ignored)); note != "" {
			buffer.WriteString("ignored, not listed: " + note + "\n")
		}
	}
	return buffer.String()
}

// ignoredMarkdown renders the ignored section of Markdown output.
func ignoredMarkdown(ranked []MergedFinding, options RenderOptions, labels func(MergedFinding) []string) string {
	ignored := IgnoredSection(ranked, options)
	listed := options.Strictness == diagnostics.StrictnessAll
	if len(ignored) == 0 {
		return ""
	}
	if !listed {
		return "\n_" + MarkdownText(IgnoredNote(len(ignored), false)) + "._\n"
	}
	var buffer strings.Builder
	buffer.WriteString("\n### Ignored by you\n\nThey match findings you ignored; they never block CI.\n\n")
	for _, group := range ignored[:min(len(ignored), MaxListedIgnored)] {
		buffer.WriteString(findingMarkdown(group, labels(group), options.Keys[group.Finding.Identity]))
		buffer.WriteString("   Ignored: " + MarkdownText(options.Ignored[group.Finding.Identity]) + "\n")
	}
	if note := UnlistedIgnoredNote(len(ignored)); note != "" {
		buffer.WriteString("\n_" + strings.ToUpper(note[:1]) + MarkdownText(note[1:]) + "._\n")
	}
	return buffer.String()
}

// IgnoredReasons maps the identity of each distinct finding that matches a
// finding you ignored to your reason.
func (r Report) IgnoredReasons() map[string]string {
	reasons := make(map[string]string, len(r.Ignored))
	for _, value := range r.Ignored {
		reasons[value.FindingIdentity] = value.Reason
	}
	return reasons
}
