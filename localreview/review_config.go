package localreview

import "strings"

// ReviewConfigPath is where a repository keeps its review config.
const ReviewConfigPath = ".trestle/config.yaml"

// ReviewConfig records how a review used the repository's config file. A
// result carries it only when the review ignored the file or the reviewed
// change edits it; it never changes the status, CI disposition or exit code.
type ReviewConfig struct {
	// Ignored is set when the review ran with the defaults without reading
	// the file (--ignore-config).
	Ignored bool `json:"ignored,omitempty"`
	// ChangeEdits is set when the reviewed change edits the file. The edit
	// is reviewed as code and does not apply to its own review.
	ChangeEdits bool `json:"change_edits,omitempty"`
	// Commit is the commit the review read the file from, unless Ignored.
	Commit string `json:"commit,omitempty"`
	// Absent is set when Commit has no such file, so the review used the
	// defaults.
	Absent bool `json:"absent,omitempty"`
}

func (c *ReviewConfig) valid() bool {
	switch {
	case c == nil:
		return true
	case c.Ignored:
		return c.Commit == "" && !c.Absent
	}
	return c.ChangeEdits && (len(c.Commit) == 40 || len(c.Commit) == 64) && strings.Trim(c.Commit, "0123456789abcdef") == ""
}

// WithReviewConfig adds how the review used the repository's config file to
// a result; nil adds nothing.
func WithReviewConfig(result Result, config *ReviewConfig) Result {
	if !result.valid || config == nil || !config.valid() || result.wire.Investigation != nil {
		return result
	}
	value := *config
	result.sealedJSON, result.sealedText = nil, nil
	result.wire.ReviewConfig = &value
	return result
}

// ReviewConfigSentence says how a review used the config file, or is empty
// for nil.
func ReviewConfigSentence(c *ReviewConfig) string {
	if c == nil {
		return ""
	}
	commit := c.Commit[:min(12, len(c.Commit))]
	switch {
	case c.Ignored && c.ChangeEdits:
		return "ignored (--ignore-config), and the change edits " + ReviewConfigPath + ", which is reviewed as code"
	case c.Ignored:
		return "ignored (--ignore-config); the review used the defaults"
	case c.Absent:
		return "the change edits " + ReviewConfigPath + "; the review used the defaults, as " + commit + " has no config"
	}
	return "the change edits " + ReviewConfigPath + "; the review used the version at " + commit
}

// ReviewConfigText is the review config line of text output, or empty.
func ReviewConfigText(c *ReviewConfig) string {
	if c == nil {
		return ""
	}
	return "review config: " + ReviewConfigSentence(c) + "\n"
}

// ReviewConfigMarkdown is the review config paragraph of Markdown output, or
// empty.
func ReviewConfigMarkdown(c *ReviewConfig) string {
	if c == nil {
		return ""
	}
	return "\n**Review config:** " + MarkdownText(ReviewConfigSentence(c)) + "\n"
}
