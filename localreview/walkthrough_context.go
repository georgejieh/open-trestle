package localreview

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/georgejieh/da-yu/internal/learning"
	"github.com/georgejieh/da-yu/internal/review"
)

// WalkthroughContext is the context a run's generation context carried
// beside the changed code, from its context manifest.
type WalkthroughContext struct {
	// Index is the repository index state: used, unavailable, over_budget
	// or failed, or snapshot for context from the review's own snapshots.
	// Complete is false when the analysis did not cover every file.
	Index    string `json:"index"`
	Complete bool   `json:"complete"`
	// Budget is how the token budget was chosen: route_window or default.
	// CeilingTokens is the most estimated input tokens the generation
	// request could carry.
	Budget        string `json:"budget"`
	CeilingTokens uint32 `json:"ceiling_tokens"`
	// EstimatedTokens is the estimated input tokens the generation request
	// carried.
	EstimatedTokens    uint32 `json:"estimated_tokens"`
	RouteContextTokens uint32 `json:"route_context_tokens,omitempty"`
	// Definitions, Callers, Tests and MapEntries count the included sources
	// of each index stage.
	Definitions int                         `json:"definitions"`
	Callers     int                         `json:"callers"`
	Tests       int                         `json:"tests"`
	MapEntries  int                         `json:"map_entries"`
	Included    []WalkthroughContextSource  `json:"included"`
	Omitted     []WalkthroughContextOmitted `json:"omitted"`
	// Checks are the classes of issue the repository's own checks enforce.
	Checks []string `json:"checks"`
	// Codebase is what the codebase facts carried and left out; absent for
	// a context that did not record it.
	Codebase *WalkthroughCodebase `json:"codebase,omitempty"`
	// PathInstructions counts the review config instructions the context
	// carried for the reviewed files, and PathInstructionsNotListed the
	// matching ones left out to fit their bound.
	PathInstructions          int `json:"path_instructions,omitempty"`
	PathInstructionsNotListed int `json:"path_instructions_not_listed,omitempty"`
	// Learnings are the IDs of the learnings the finder's context carried,
	// and LearningsNotListed counts the applying ones left out.
	Learnings          []string `json:"learnings,omitempty"`
	LearningsNotListed int      `json:"learnings_not_listed,omitempty"`
}

// WalkthroughCodebase is what a run's codebase facts carried. Included is
// false when they were left out, for Reason: codebase_unavailable without a
// map, codebase_inconsistent for facts that were not consistent, and
// codebase_budget or codebase_fields when nothing of the change fit the
// byte budget or the scanned-field bound. OmittedFor names why an included
// object left part of the facts out.
type WalkthroughCodebase struct {
	Included          bool     `json:"included"`
	Reason            string   `json:"reason,omitempty"`
	Complete          bool     `json:"complete"`
	Modules           int      `json:"modules"`
	ModulesOmitted    int      `json:"modules_omitted"`
	Files             int      `json:"changed_files"`
	FilesOmitted      int      `json:"changed_files_omitted"`
	Boundaries        int      `json:"boundaries"`
	BoundariesOmitted int      `json:"boundaries_omitted"`
	Features          int      `json:"features,omitempty"`
	FeaturesOmitted   int      `json:"features_omitted,omitempty"`
	OmittedFor        []string `json:"omitted_for,omitempty"`
}

// WalkthroughContextSource is one included index source.
type WalkthroughContextSource struct {
	Stage     string `json:"stage"`
	Path      string `json:"path"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Rank      int    `json:"rank"`
	Depth     int    `json:"depth,omitempty"`
}

// WalkthroughContextOmitted counts index context of one stage left out for
// one reason.
type WalkthroughContextOmitted struct {
	Stage  string `json:"stage"`
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

func contextWalkthrough(m review.ContextManifestSummary) *WalkthroughContext {
	if !m.Present {
		return nil
	}
	w := &WalkthroughContext{Index: m.State, Complete: m.Complete, Budget: m.Budget.Basis, CeilingTokens: m.Budget.CeilingTokens, EstimatedTokens: m.EstimatedTokens, RouteContextTokens: m.Budget.RouteContextTokens,
		Included: []WalkthroughContextSource{}, Omitted: []WalkthroughContextOmitted{}, Checks: append([]string{}, m.Checks...)}
	for _, source := range m.Included {
		switch source.Stage {
		case review.ContextStageEnclosingSymbol:
			w.Definitions++
		case review.ContextStageDirectReference:
			w.Callers++
		case review.ContextStageRelatedTest:
			w.Tests++
		case review.ContextStageRepositoryMap:
			w.MapEntries++
		}
		w.Included = append(w.Included, WalkthroughContextSource{Stage: source.Stage.String(), Path: source.Path, StartLine: source.StartLine, EndLine: source.EndLine, Rank: source.Rank, Depth: source.Depth})
	}
	for _, omitted := range m.Omitted {
		w.Omitted = append(w.Omitted, WalkthroughContextOmitted{Stage: omitted.Stage.String(), Reason: omitted.Reason, Count: omitted.Count})
	}
	if c := m.Codebase; c != nil {
		w.Codebase = &WalkthroughCodebase{Included: c.Included, Reason: c.Reason, Complete: c.Complete, Modules: c.Modules, ModulesOmitted: c.ModulesOmitted,
			Files: c.Files, FilesOmitted: c.FilesOmitted, Boundaries: c.Boundaries, BoundariesOmitted: c.BoundariesOmitted, Features: c.Features, FeaturesOmitted: c.FeaturesOmitted,
			OmittedFor: c.OmittedFor()}
	}
	return w
}

func (w *WalkthroughContext) clone() *WalkthroughContext {
	if w == nil {
		return nil
	}
	value := *w
	value.Included = slices.Clone(w.Included)
	value.Omitted = slices.Clone(w.Omitted)
	value.Checks = slices.Clone(w.Checks)
	value.Learnings = slices.Clone(w.Learnings)
	if w.Codebase != nil {
		codebase := *w.Codebase
		codebase.OmittedFor = slices.Clone(w.Codebase.OmittedFor)
		value.Codebase = &codebase
	}
	return &value
}

func (c *WalkthroughCodebase) valid() bool {
	if c == nil {
		return true
	}
	for _, n := range []int{c.Modules, c.ModulesOmitted, c.Files, c.FilesOmitted, c.Boundaries, c.BoundariesOmitted, c.Features, c.FeaturesOmitted} {
		if n < 0 {
			return false
		}
	}
	if !c.Included {
		return codebaseLeftOutWords[c.Reason] != "" && c.OmittedFor == nil
	}
	for i, cause := range c.OmittedFor {
		if codebaseCauseWords[cause] == "" || i > 0 && c.OmittedFor[i-1] >= cause {
			return false
		}
	}
	return c.Reason == ""
}

func (w *WalkthroughContext) valid() bool {
	if w == nil {
		return true
	}
	if w.Included == nil || w.Omitted == nil || w.Checks == nil || len(w.Included) > 64 || len(w.Omitted) > 64 || len(w.Checks) > len(review.RepositoryCheckClasses) || !w.Codebase.valid() ||
		w.PathInstructions < 0 || w.PathInstructionsNotListed < 0 || w.PathInstructions+w.PathInstructionsNotListed > 16 ||
		w.LearningsNotListed < 0 || len(w.Learnings) > review.MaxContextLearnings || len(w.Learnings)+w.LearningsNotListed > review.MaxLearnings {
		return false
	}
	for _, id := range w.Learnings {
		if !learning.ValidID(id) {
			return false
		}
	}
	switch w.Index {
	case review.ContextIndexUsed, review.ContextIndexSnapshot, review.ContextIndexUnavailable, review.ContextIndexOverBudget, review.ContextIndexFailed:
	default:
		return false
	}
	if w.Budget != review.ContextBudgetDefault && w.Budget != review.ContextBudgetRouteWindow || w.CeilingTokens == 0 || w.EstimatedTokens == 0 {
		return false
	}
	stages := map[string]int{}
	for _, source := range w.Included {
		stages[source.Stage]++
		if source.Path == "" || len(source.Path) > maxWalkthroughPathBytes || !utf8.ValidString(source.Path) || source.StartLine < 1 || source.EndLine < source.StartLine || source.Rank < 1 {
			return false
		}
	}
	if stages["enclosing_symbol"] != w.Definitions || stages["direct_reference"] != w.Callers || stages["related_test"] != w.Tests || stages["repository_map"] != w.MapEntries || w.Definitions+w.Callers+w.Tests+w.MapEntries != len(w.Included) {
		return false
	}
	for _, omitted := range w.Omitted {
		if omitted.Count < 1 || omitted.Stage == "" || omitted.Reason == "" {
			return false
		}
	}
	for _, check := range w.Checks {
		if !slices.Contains(review.RepositoryCheckClasses, check) {
			return false
		}
	}
	return true
}

// WalkthroughTokens is what a run's model requests used of the token budget,
// from its token usage and its context manifest's ceiling, and whether the
// checker's request carried the sources its confirmed findings cite.
type WalkthroughTokens struct {
	Stages            []WalkthroughTokenStage `json:"stages"`
	ConfirmedFindings int                     `json:"confirmed_findings"`
	// EvidenceNotSent counts confirmed findings whose verdict cites a source
	// the checker's request did not carry.
	EvidenceNotSent int `json:"evidence_not_sent"`
}

// WalkthroughTokenStage is one stage: finder or specialist for generation,
// with the specialist's profile ID, checker for verification, and
// check_writer for the requests that asked for model-written checks, when
// the run sent any. BudgetPercent is its reported input as a percentage of
// the ceiling, absent without a ceiling or known usage; CachedPercent is the
// cached share of that input, absent without known input.
type WalkthroughTokenStage struct {
	Stage         string  `json:"stage"`
	Profile       string  `json:"profile,omitempty"`
	BudgetPercent *uint64 `json:"budget_percent,omitempty"`
	CachedPercent *uint64 `json:"cached_percent,omitempty"`
}

func tokensWalkthrough(in walkthroughInputs) *WalkthroughTokens {
	if in.tokens == nil {
		return nil
	}
	ceiling := uint64(0)
	if in.manifest.Present {
		ceiling = uint64(in.manifest.Budget.CeilingTokens)
	}
	generation := WalkthroughTokenStage{Stage: "finder"}
	if in.specialist != "" {
		generation = WalkthroughTokenStage{Stage: "specialist", Profile: in.specialist}
	}
	w := &WalkthroughTokens{ConfirmedFindings: in.confirmed, EvidenceNotSent: in.evidenceNotSent}
	type stageCount struct {
		value WalkthroughTokenStage
		count TokenCount
	}
	stages := []stageCount{{generation, in.tokens.Generation}, {WalkthroughTokenStage{Stage: "checker"}, in.tokens.Verification}}
	if in.tokens.CheckWriting != nil {
		stages = append(stages, stageCount{WalkthroughTokenStage{Stage: "check_writer"}, *in.tokens.CheckWriting})
	}
	for _, stage := range stages {
		value := stage.value
		if stage.count.Known && stage.count.RouteAttempts > 0 {
			input := *stage.count.InputTokens
			if ceiling > 0 {
				share := (input*100 + ceiling/2) / ceiling
				value.BudgetPercent = &share
			}
			if input > 0 {
				cached := (*stage.count.CachedInputTokens*100 + input/2) / input
				value.CachedPercent = &cached
			}
		}
		w.Stages = append(w.Stages, value)
	}
	return w
}

func (w *WalkthroughTokens) clone() *WalkthroughTokens {
	if w == nil {
		return nil
	}
	value := *w
	value.Stages = make([]WalkthroughTokenStage, len(w.Stages))
	for index, stage := range w.Stages {
		for _, field := range []**uint64{&stage.BudgetPercent, &stage.CachedPercent} {
			if *field != nil {
				copied := **field
				*field = &copied
			}
		}
		value.Stages[index] = stage
	}
	return &value
}

func (w *WalkthroughTokens) valid() bool {
	if w == nil {
		return true
	}
	if len(w.Stages) != 2 && len(w.Stages) != 3 || w.ConfirmedFindings < 0 || w.EvidenceNotSent < 0 || w.EvidenceNotSent > w.ConfirmedFindings {
		return false
	}
	generation, checker := w.Stages[0], w.Stages[1]
	if !(generation.Stage == "finder" && generation.Profile == "" || generation.Stage == "specialist" && generation.Profile != "" && len(generation.Profile) <= maxWalkthroughNameBytes && utf8.ValidString(generation.Profile)) || checker.Stage != "checker" || checker.Profile != "" {
		return false
	}
	if len(w.Stages) == 3 && (w.Stages[2].Stage != "check_writer" || w.Stages[2].Profile != "") {
		return false
	}
	for _, stage := range w.Stages {
		if stage.CachedPercent != nil && *stage.CachedPercent > 100 {
			return false
		}
	}
	return true
}

// TokensText words a walkthrough's token summary as one line, or "" without
// one. A review set's member line names the member.
func TokensText(w *WalkthroughTokens, member string) string {
	if w == nil {
		return ""
	}
	parts := []string{}
	for _, stage := range w.Stages {
		name := strings.ReplaceAll(stage.Stage, "_", " ")
		if stage.Profile != "" {
			name += " " + stage.Profile
		}
		switch {
		case stage.BudgetPercent != nil:
			name += fmt.Sprintf(" %d%% of budget", *stage.BudgetPercent)
		case stage.CachedPercent == nil:
			name += " unknown"
		}
		if stage.CachedPercent != nil {
			name += fmt.Sprintf(" (%d%% cached)", *stage.CachedPercent)
		}
		parts = append(parts, name)
	}
	label := "token budget"
	if member != "" {
		label += " (" + member + ")"
	}
	return fmt.Sprintf("%s: %s; cited evidence sent for %d of %d confirmed finding%s\n", label, strings.Join(parts, ", "), w.ConfirmedFindings-w.EvidenceNotSent, w.ConfirmedFindings, plural(w.ConfirmedFindings))
}

var contextStageNames = map[string]string{"enclosing_symbol": "definition", "direct_reference": "caller", "related_test": "test", "repository_map": "map entr"}

// contextText words the context the review saw beside the changed code.
func contextText(w *WalkthroughContext) []string {
	if w == nil {
		return nil
	}
	var line string
	switch w.Index {
	case review.ContextIndexUsed, review.ContextIndexSnapshot:
		line = fmt.Sprintf("context used: %d enclosing definition%s, %d caller%s, %d test%s, %d map entr%s", w.Definitions, plural(w.Definitions), w.Callers, plural(w.Callers), w.Tests, plural(w.Tests), w.MapEntries, map[bool]string{true: "y", false: "ies"}[w.MapEntries == 1])
		if w.Index == review.ContextIndexSnapshot {
			line += " (from the review's own snapshots, Go only; the repository index was not used)"
		}
		if !w.Complete {
			line += " (the analysis does not cover every file)"
		}
	case review.ContextIndexOverBudget:
		line = "context used: changed code only (the repository index was not ready within its time budget)"
	case review.ContextIndexFailed:
		line = "context used: changed code only (the repository index could not be read)"
	default:
		line = "context used: changed code only (no repository index)"
	}
	if len(w.Omitted) > 0 {
		parts := []string{}
		for _, omitted := range w.Omitted {
			noun := contextStageNames[omitted.Stage]
			if noun == "map entr" {
				noun += map[bool]string{true: "y", false: "ies"}[omitted.Count == 1]
			} else {
				noun += plural(omitted.Count)
			}
			parts = append(parts, fmt.Sprintf("%d %s (%s)", omitted.Count, noun, strings.ReplaceAll(omitted.Reason, "_", " ")))
		}
		line += "; left out: " + strings.Join(parts, ", ")
	}
	lines := []string{line + fmt.Sprintf("; budget %d tokens (%s), %d used", w.CeilingTokens, strings.ReplaceAll(w.Budget, "_", " "), w.EstimatedTokens)}
	if w.Codebase != nil {
		lines = append(lines, codebaseText(w.Codebase))
	}
	if w.PathInstructions > 0 || w.PathInstructionsNotListed > 0 {
		line := fmt.Sprintf("path instructions from %s: %d applied", ReviewConfigPath, w.PathInstructions)
		if w.PathInstructionsNotListed > 0 {
			line += fmt.Sprintf(", %d left out to fit their bound", w.PathInstructionsNotListed)
		}
		lines = append(lines, line)
	}
	if len(w.Learnings) > 0 || w.LearningsNotListed > 0 {
		line := fmt.Sprintf("learnings applied: %d", len(w.Learnings))
		if len(w.Learnings) > 0 {
			line += " (" + strings.Join(w.Learnings, ", ") + ")"
		}
		if w.LearningsNotListed > 0 {
			line += fmt.Sprintf(", %d left out to fit their bound", w.LearningsNotListed)
		}
		lines = append(lines, line)
	}
	if len(w.Checks) > 0 {
		lines = append(lines, "checks the repository's CI enforces: "+strings.Join(w.Checks, ", "))
	}
	return lines
}

// codebaseLeftOutWords and codebaseCauseWords word why codebase facts were
// left out, all of them or in part.
var (
	codebaseLeftOutWords = map[string]string{
		review.ContextCodebaseUnavailable:  "no codebase map from the repository index",
		review.ContextCodebaseInconsistent: "the facts were not consistent",
		review.ContextCodebaseBudget:       "nothing of the change fit their byte budget",
		review.ContextCodebaseFields:       "nothing of the change fit the secret scan's field bound",
	}
	codebaseCauseWords = map[string]string{
		review.CodebaseOmittedByteBudget:   "byte budget",
		review.CodebaseOmittedEvidenceCap:  "evidence cap",
		review.CodebaseOmittedFeatureCap:   "feature cap",
		review.CodebaseOmittedFieldBound:   "secret scan's field bound",
		review.CodebaseOmittedInconsistent: "inconsistent entries",
	}
)

// codebaseText words what the codebase facts carried and left out.
func codebaseText(c *WalkthroughCodebase) string {
	if !c.Included {
		return "codebase facts: left out (" + codebaseLeftOutWords[c.Reason] + ")"
	}
	line := fmt.Sprintf("codebase facts: %d module%s, %d changed file%s, %d added import%s crossing a module boundary", c.Modules, plural(c.Modules), c.Files, plural(c.Files), c.Boundaries, plural(c.Boundaries))
	if c.Features+c.FeaturesOmitted > 0 {
		line += fmt.Sprintf(", %d feature%s touched", c.Features, plural(c.Features))
	}
	left := []string{}
	for _, part := range []struct {
		count int
		noun  string
	}{{c.ModulesOmitted, "module"}, {c.FilesOmitted, "changed file"}, {c.BoundariesOmitted, "import"}, {c.FeaturesOmitted, "feature"}} {
		if part.count > 0 {
			left = append(left, fmt.Sprintf("%d %s%s", part.count, part.noun, plural(part.count)))
		}
	}
	causes := []string{}
	for _, cause := range c.OmittedFor {
		causes = append(causes, codebaseCauseWords[cause])
	}
	switch {
	case len(left) > 0:
		line += "; left out: " + strings.Join(left, ", ") + " (" + strings.Join(causes, ", ") + ")"
	case len(causes) > 0:
		line += "; left out: " + strings.Join(causes, ", ")
	}
	if !c.Complete {
		line += " (the map does not cover the whole repository)"
	}
	return line
}
