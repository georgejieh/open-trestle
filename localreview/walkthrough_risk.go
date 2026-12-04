package localreview

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/georgejieh/open-trestle/agentprofile"
	"github.com/georgejieh/open-trestle/diagnostics"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/repoindex"
)

// The walkthrough's risk rating and reading order are computed by the host
// from the run's own records and the repository index; no model writes them.
// The rating says how carefully a person should read the change. It never
// changes the status, the CI disposition or the exit code.

// Risk levels, lowest first.
const (
	RiskLow      = "low"
	RiskMedium   = "medium"
	RiskHigh     = "high"
	RiskCritical = "critical"
)

var riskLevels = []string{RiskLow, RiskMedium, RiskHigh, RiskCritical}

// Risk reason kinds. Every kind but RiskNoTestChanged raises the level to at
// least its reason's Level.
const (
	RiskBlockingFinding = "blocking_finding"
	RiskSecurityFiles   = "security_files"
	RiskCIFiles         = "ci_files"
	RiskDependencyFiles = "dependency_files"
	RiskManyDependents  = "many_dependents"
	RiskManyLines       = "many_changed_lines"
	RiskManyFiles       = "many_changed_files"
	RiskNoTestChanged   = "no_test_changed"
)

var riskKinds = []string{RiskBlockingFinding, RiskSecurityFiles, RiskCIFiles, RiskDependencyFiles, RiskManyDependents, RiskManyLines, RiskManyFiles, RiskNoTestChanged}

// Thresholds past which a change is rated at least medium.
const (
	riskDependents = 50
	riskLines      = 500
	riskFiles      = 30
)

// riskAreaNames words the security areas of a RiskSecurityFiles reason.
var riskAreaNames = map[string]string{
	string(agentprofile.SignalAuth): "authentication", string(agentprofile.SignalCrypto): "cryptography",
	string(agentprofile.SignalDeserialization): "deserialization", string(agentprofile.SignalExec): "command execution",
	string(agentprofile.SignalHTTP): "HTTP handling", string(agentprofile.SignalSecrets): "secrets or keys",
	string(agentprofile.SignalSQL): "SQL", string(agentprofile.SignalWebhook): "webhooks",
}

// WalkthroughRisk rates how carefully a person should read the change, with
// every reason. Partial marks a rating based on a partial review: the run did
// not finish, source was left out, or the repository index was not used or
// did not cover every file.
type WalkthroughRisk struct {
	Level   string                  `json:"level"`
	Reasons []WalkthroughRiskReason `json:"reasons"`
	Partial bool                    `json:"partial,omitempty"`
}

// WalkthroughRiskReason is one reason. Level is the level it sets at least,
// absent for a reason that does not raise the level. Count is the blocking
// findings, the files, the dependents of the most used changed definition
// or the changed lines; Areas are the security areas of security_files.
type WalkthroughRiskReason struct {
	Kind  string   `json:"kind"`
	Level string   `json:"level,omitempty"`
	Count int      `json:"count,omitempty"`
	Areas []string `json:"areas,omitempty"`
}

// ChangedFileImports is an optional part of a session's IndexContext: the
// files each of paths imports, from the indexed head. A path the index does
// not know has no entry.
type ChangedFileImports interface {
	ChangedFileImports(ctx context.Context, paths []string) map[string][]string
}

func riskRank(level string) int { return slices.Index(riskLevels, level) }

// riskInputs is what a rating reads: the judged result's ranked findings,
// every changed path, the changed lines and files, the context manifest,
// whether the run finished and whether source was left out.
type riskInputs struct {
	ranked                  []MergedFinding
	paths                   []string
	lines, files            int
	manifest                review.ContextManifestSummary
	finished, sourceOmitted bool
}

// walkthroughRisk rates the change from the walkthrough's inputs and its
// listed files.
func walkthroughRisk(in walkthroughInputs, w *Walkthrough) *WalkthroughRisk {
	rated := riskInputs{ranked: in.ranked, files: len(w.Files) + w.FilesNotListed, manifest: in.manifest, finished: in.finished, sourceOmitted: in.sourceOmitted}
	for _, entry := range in.recorded.change.Entries() {
		rated.paths = append(rated.paths, entry.Path())
	}
	for _, accounting := range in.lines.paths {
		if accounting.known {
			rated.lines += int(accounting.added) + int(accounting.removed)
		}
	}
	return rateRisk(rated)
}

// blockingReason is the reason the blocking findings among ranked give: the
// highest level present with the count of blocking findings at that level.
func blockingReason(ranked []MergedFinding) (WalkthroughRiskReason, bool) {
	blocking := map[string]int{}
	for _, group := range ranked {
		if !group.Blocking() {
			continue
		}
		switch group.Finding.Level() {
		case diagnostics.ReviewSeverityCritical:
			blocking[RiskCritical]++
		case diagnostics.ReviewSeverityHigh:
			blocking[RiskHigh]++
		default:
			blocking[RiskMedium]++
		}
	}
	for _, level := range []string{RiskCritical, RiskHigh, RiskMedium} {
		if blocking[level] > 0 {
			return WalkthroughRiskReason{Kind: RiskBlockingFinding, Level: level, Count: blocking[level]}, true
		}
	}
	return WalkthroughRiskReason{}, false
}

// ForReported returns the rating with its blocking-finding reason taken from
// reported, the ranked findings you did not ignore, so that a finding you
// ignored does not raise the rating.
func (r *WalkthroughRisk) ForReported(reported []MergedFinding) *WalkthroughRisk {
	if r == nil {
		return nil
	}
	rated := &WalkthroughRisk{Level: RiskLow, Reasons: []WalkthroughRiskReason{}, Partial: r.Partial}
	if reason, ok := blockingReason(reported); ok {
		rated.Reasons = append(rated.Reasons, reason)
	}
	for _, reason := range r.Reasons {
		if reason.Kind != RiskBlockingFinding {
			rated.Reasons = append(rated.Reasons, reason.clone())
		}
	}
	for _, reason := range rated.Reasons {
		if riskRank(reason.Level) > riskRank(rated.Level) {
			rated.Level = reason.Level
		}
	}
	return rated
}

// rateRisk rates a change.
func rateRisk(in riskInputs) *WalkthroughRisk {
	risk := &WalkthroughRisk{Level: RiskLow, Reasons: []WalkthroughRiskReason{}}
	add := func(reason WalkthroughRiskReason) {
		risk.Reasons = append(risk.Reasons, reason)
		if riskRank(reason.Level) > riskRank(risk.Level) {
			risk.Level = reason.Level
		}
	}
	if reason, ok := blockingReason(in.ranked); ok {
		add(reason)
	}
	areas := map[string]bool{}
	security, ci, dependencies := 0, 0, 0
	source, tests := false, false
	for _, filePath := range in.paths {
		touched := false
		for _, signal := range agentprofile.SecurityPathSignals(filePath) {
			switch signal {
			case agentprofile.SignalCIConfig:
				ci++
			case agentprofile.SignalDependencyManifest:
				dependencies++
			default:
				areas[string(signal)], touched = true, true
			}
		}
		if touched {
			security++
		}
		switch repoindex.ClassifyPath(filePath) {
		case repoindex.RoleSource:
			source = true
		case repoindex.RoleTest:
			tests = true
		}
	}
	if security > 0 {
		names := []string{}
		for area := range areas {
			names = append(names, area)
		}
		slices.Sort(names)
		add(WalkthroughRiskReason{Kind: RiskSecurityFiles, Level: RiskMedium, Count: security, Areas: names})
	}
	if ci > 0 {
		add(WalkthroughRiskReason{Kind: RiskCIFiles, Level: RiskMedium, Count: ci})
	}
	if dependencies > 0 {
		add(WalkthroughRiskReason{Kind: RiskDependencyFiles, Level: RiskMedium, Count: dependencies})
	}
	if in.manifest.Present {
		most := 0
		for _, changed := range in.manifest.Changed {
			most = max(most, changed.Dependents)
		}
		if most > riskDependents {
			add(WalkthroughRiskReason{Kind: RiskManyDependents, Level: RiskMedium, Count: most})
		}
	}
	if in.lines > riskLines {
		add(WalkthroughRiskReason{Kind: RiskManyLines, Level: RiskMedium, Count: in.lines})
	}
	if in.files > riskFiles {
		add(WalkthroughRiskReason{Kind: RiskManyFiles, Level: RiskMedium, Count: in.files})
	}
	if source && !tests {
		add(WalkthroughRiskReason{Kind: RiskNoTestChanged})
	}
	risk.Partial = !in.finished || in.sourceOmitted || !in.manifest.Present || in.manifest.State != review.ContextIndexUsed || !in.manifest.Complete
	return risk
}

// mergeRisks rates a review set from its members' ratings: the highest
// level, each kind of reason once with the highest level and count among
// the members, and partial when any member's rating is.
func mergeRisks(risks []*WalkthroughRisk) *WalkthroughRisk {
	var merged *WalkthroughRisk
	for _, risk := range risks {
		if risk == nil {
			continue
		}
		if merged == nil {
			merged = risk.clone()
			continue
		}
		if riskRank(risk.Level) > riskRank(merged.Level) {
			merged.Level = risk.Level
		}
		merged.Partial = merged.Partial || risk.Partial
		for _, reason := range risk.Reasons {
			index := slices.IndexFunc(merged.Reasons, func(own WalkthroughRiskReason) bool { return own.Kind == reason.Kind })
			switch {
			case index < 0:
				merged.Reasons = append(merged.Reasons, reason.clone())
			case riskRank(reason.Level) > riskRank(merged.Reasons[index].Level) || reason.Level == merged.Reasons[index].Level && reason.Count > merged.Reasons[index].Count:
				merged.Reasons[index] = reason.clone()
			}
		}
	}
	if merged != nil {
		slices.SortStableFunc(merged.Reasons, func(a, b WalkthroughRiskReason) int {
			return slices.Index(riskKinds, a.Kind) - slices.Index(riskKinds, b.Kind)
		})
	}
	return merged
}

func (r WalkthroughRiskReason) clone() WalkthroughRiskReason {
	r.Areas = slices.Clone(r.Areas)
	return r
}

func (r *WalkthroughRisk) clone() *WalkthroughRisk {
	if r == nil {
		return nil
	}
	value := *r
	value.Reasons = make([]WalkthroughRiskReason, 0, len(r.Reasons))
	for _, reason := range r.Reasons {
		value.Reasons = append(value.Reasons, reason.clone())
	}
	return &value
}

func (r *WalkthroughRisk) valid() bool {
	if r == nil {
		return true
	}
	if riskRank(r.Level) < 0 || r.Reasons == nil || len(r.Reasons) > len(riskKinds) {
		return false
	}
	highest, previous := RiskLow, -1
	for _, reason := range r.Reasons {
		kind := slices.Index(riskKinds, reason.Kind)
		if kind <= previous || reason.Count < 0 || (reason.Kind == RiskNoTestChanged) != (reason.Level == "") || reason.Level != "" && riskRank(reason.Level) < 0 {
			return false
		}
		previous = kind
		if riskRank(reason.Level) > riskRank(highest) {
			highest = reason.Level
		}
		if (reason.Kind == RiskSecurityFiles) != (len(reason.Areas) > 0) || !slices.IsSorted(reason.Areas) || len(slices.Compact(slices.Clone(reason.Areas))) != len(reason.Areas) {
			return false
		}
		for _, area := range reason.Areas {
			if riskAreaNames[area] == "" {
				return false
			}
		}
	}
	return riskRank(r.Level) >= riskRank(highest)
}

// riskReasonText words one reason.
func riskReasonText(reason WalkthroughRiskReason) string {
	switch reason.Kind {
	case RiskBlockingFinding:
		return fmt.Sprintf("%d blocking finding%s %s %s", reason.Count, plural(reason.Count), map[bool]string{true: "is", false: "are"}[reason.Count == 1], reason.Level)
	case RiskSecurityFiles:
		names := make([]string, 0, len(reason.Areas))
		for _, area := range reason.Areas {
			names = append(names, riskAreaNames[area])
		}
		return "it touches " + joinAnd(names)
	case RiskCIFiles:
		return "it changes CI or build files"
	case RiskDependencyFiles:
		return "it changes dependency manifests or lock files"
	case RiskManyDependents:
		return fmt.Sprintf("a changed definition has %d direct dependents", reason.Count)
	case RiskManyLines:
		return fmt.Sprintf("it changes %d lines", reason.Count)
	case RiskManyFiles:
		return fmt.Sprintf("it changes %d files", reason.Count)
	case RiskNoTestChanged:
		return "source changed with no test changed"
	}
	return ""
}

func joinAnd(parts []string) string {
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// RiskText words a rating as one line, such as "Risk: high, because 1
// blocking finding is high and it touches authentication", or ""
// without one.
func RiskText(r *WalkthroughRisk) string {
	if r == nil {
		return ""
	}
	var raising, notes []string
	for _, reason := range r.Reasons {
		if reason.Level != "" {
			raising = append(raising, riskReasonText(reason))
		} else {
			notes = append(notes, riskReasonText(reason))
		}
	}
	text := "Risk: " + r.Level
	if len(raising) > 0 {
		text += ", because " + joinAnd(raising)
	} else {
		text += ", as no rule raised it"
	}
	if len(notes) > 0 {
		text += "; also " + strings.Join(notes, "; ")
	}
	if r.Partial {
		text += " (rating based on a partial review)"
	}
	return text
}

// readingGroup orders files for reading: code, then tests, then
// configuration and generated files, then docs.
func readingGroup(filePath string) int {
	switch repoindex.ClassifyPath(filePath) {
	case repoindex.RoleTest:
		return 1
	case repoindex.RoleConfig, repoindex.RoleGenerated:
		return 2
	case repoindex.RoleDocs:
		return 3
	}
	return 0
}

// readingOrder orders paths by group, and within a group puts each file
// after the files of the group it imports. Ties and cycles go by path, so
// files the index does not know keep path order.
func readingOrder(paths []string, imports map[string][]string) []string {
	groups := make([][]string, 4)
	for _, filePath := range paths {
		group := readingGroup(filePath)
		groups[group] = append(groups[group], filePath)
	}
	order := make([]string, 0, len(paths))
	for _, group := range groups {
		order = append(order, orderGroup(group, imports)...)
	}
	return order
}

func orderGroup(paths []string, imports map[string][]string) []string {
	paths = slices.Clone(paths)
	slices.Sort(paths)
	paths = slices.Compact(paths)
	pending := map[string]int{}
	users := map[string][]string{}
	for _, user := range paths {
		seen := map[string]bool{}
		for _, used := range imports[user] {
			if used == user || seen[used] {
				continue
			}
			if _, found := slices.BinarySearch(paths, used); !found {
				continue
			}
			seen[used] = true
			pending[user]++
			users[used] = append(users[used], user)
		}
	}
	placed := map[string]bool{}
	order := make([]string, 0, len(paths))
	for len(order) < len(paths) {
		next := ""
		for _, candidate := range paths {
			if !placed[candidate] && pending[candidate] == 0 {
				next = candidate
				break
			}
		}
		if next == "" {
			// Every file left is in or after a cycle: the first by path goes next.
			for _, candidate := range paths {
				if !placed[candidate] {
					next = candidate
					break
				}
			}
		}
		placed[next] = true
		order = append(order, next)
		for _, user := range users[next] {
			pending[user]--
		}
	}
	return order
}

// validReadingOrder checks that a reading order lists the listed files, each
// once.
func validReadingOrder(order []string, files []WalkthroughFile) bool {
	if order == nil {
		return true
	}
	if len(order) != len(files) {
		return false
	}
	listed := map[string]bool{}
	for _, file := range files {
		listed[file.Path] = true
	}
	for _, filePath := range order {
		if !listed[filePath] || !utf8.ValidString(filePath) {
			return false
		}
		delete(listed, filePath)
	}
	return true
}
