package localreview

import (
	"fmt"
	"slices"

	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/provider"
	"github.com/georgejieh/open-trestle/internal/review"
)

// tokenUsageResultVersion is the result schema version that reports
// token_usage. It keeps every field of versions 1 to 5.
const tokenUsageResultVersion = 6

// TokenCount is provider-reported token use summed over route attempts.
// Known means every summed attempt reported usage; only then are the counts
// present, so an unknown count is never reported as zero. InputTokens includes
// CachedInputTokens, as providers report them. EstimatedInputTokens is the
// input the host estimated for the summed attempts before sending each, from
// the bytes its reservation measured at the route's token ratio; it is present
// only when every summed attempt has an estimate. Counts carry no content.
type TokenCount struct {
	Known                bool    `json:"known"`
	RouteAttempts        uint32  `json:"route_attempts"`
	InputTokens          *uint64 `json:"input_tokens,omitempty"`
	OutputTokens         *uint64 `json:"output_tokens,omitempty"`
	CachedInputTokens    *uint64 `json:"cached_input_tokens,omitempty"`
	EstimatedInputTokens *uint64 `json:"estimated_input_tokens,omitempty"`
}

// TokenUsage is the token_usage of a schema version 6 result: the total over
// every route attempt the run claimed, and the generation and verification
// shares of it, with the share of the requests that asked for model-written
// checks when the run sent any. A stage is unknown when an attempt of no
// known stage exists, because that attempt may belong to it.
type TokenUsage struct {
	TokenCount
	Generation   TokenCount  `json:"generation"`
	Verification TokenCount  `json:"verification"`
	CheckWriting *TokenCount `json:"check_writing,omitempty"`
}

func (c TokenCount) clone() TokenCount {
	copied := TokenCount{Known: c.Known, RouteAttempts: c.RouteAttempts}
	for _, field := range []struct{ from, to **uint64 }{{&c.InputTokens, &copied.InputTokens}, {&c.OutputTokens, &copied.OutputTokens}, {&c.CachedInputTokens, &copied.CachedInputTokens}, {&c.EstimatedInputTokens, &copied.EstimatedInputTokens}} {
		if *field.from != nil {
			value := **field.from
			*field.to = &value
		}
	}
	return copied
}

func (u TokenUsage) clone() TokenUsage {
	value := TokenUsage{TokenCount: u.TokenCount.clone(), Generation: u.Generation.clone(), Verification: u.Verification.clone()}
	if u.CheckWriting != nil {
		checkWriting := u.CheckWriting.clone()
		value.CheckWriting = &checkWriting
	}
	return value
}

// validate checks that one count has its numbers exactly when known.
func (c TokenCount) validate() bool {
	present := c.InputTokens != nil && c.OutputTokens != nil && c.CachedInputTokens != nil
	absent := c.InputTokens == nil && c.OutputTokens == nil && c.CachedInputTokens == nil
	return c.Known && present || !c.Known && absent
}

// TotalTokensLine is the text line of the token use summed over several runs,
// such as the members of a review set; nil entries (runs that report none)
// are skipped. The total is known only when every summed run's total is, and
// the line is empty when no run reports usage.
func TotalTokensLine(usages []*TokenUsage) string {
	total := TokenCount{Known: true}
	var input, output, cached uint64
	counted := false
	for _, usage := range usages {
		if usage == nil {
			continue
		}
		counted = true
		total.RouteAttempts += usage.RouteAttempts
		if !usage.Known || usage.InputTokens == nil || usage.OutputTokens == nil || usage.CachedInputTokens == nil {
			total.Known = false
			continue
		}
		input, output, cached = input+*usage.InputTokens, output+*usage.OutputTokens, cached+*usage.CachedInputTokens
	}
	if !counted {
		return ""
	}
	if total.Known {
		total.InputTokens, total.OutputTokens, total.CachedInputTokens = &input, &output, &cached
	}
	return total.line()
}

// line is the text form of the total.
func (c TokenCount) line() string {
	attempts := fmt.Sprintf("%d route attempts", c.RouteAttempts)
	if c.RouteAttempts == 1 {
		attempts = "1 route attempt"
	}
	if !c.Known {
		return fmt.Sprintf("tokens: unknown over %s (not every attempt reported usage)\n", attempts)
	}
	return fmt.Sprintf("tokens: input=%d output=%d cached_input=%d over %s\n", *c.InputTokens, *c.OutputTokens, *c.CachedInputTokens, attempts)
}

type tokenStage uint8

const (
	tokenStageUnattributed tokenStage = iota
	tokenStageGeneration
	tokenStageVerification
	tokenStageCheckWriting
)

// recordedAttempt is the usage and settled actual cost of a route attempt
// whose execution the run recorded, with the stage it served.
type recordedAttempt struct {
	usage provider.RouteTokenUsage
	cost  provider.RouteActualCost
	stage tokenStage
}

type tokenTally struct {
	attempts                        uint32
	unknown, unestimated            bool
	input, output, cached, estimate uint64
}

func (t *tokenTally) add(usage provider.RouteTokenUsage, reported bool, attempt observedAttempt) {
	t.attempts++
	t.estimate += attempt.estimate
	t.unestimated = t.unestimated || !attempt.estimated
	if !reported || !usage.IsKnown() {
		t.unknown = true
		return
	}
	t.input += uint64(usage.InputTokens())
	t.output += uint64(usage.OutputTokens())
	t.cached += uint64(usage.CachedInputTokens())
}

func (t tokenTally) count() TokenCount {
	count := TokenCount{Known: !t.unknown, RouteAttempts: t.attempts}
	if count.Known {
		input, output, cached := t.input, t.output, t.cached
		count.InputTokens, count.OutputTokens, count.CachedInputTokens = &input, &output, &cached
	}
	if t.attempts > 0 && !t.unestimated {
		estimate := t.estimate
		count.EstimatedInputTokens = &estimate
	}
	return count
}

// attemptAccount is the token usage and the settled cost of a run's route
// attempts. The cost is known only when every attempt has a known settlement.
type attemptAccount struct {
	tokens       TokenUsage
	costKnown    bool
	costMicroUSD uint64
}

// accountRouteAttempts sums provider-reported usage and settled actual cost
// over the route attempts a run claimed, each counted once. An attempt the run
// recorded uses its recorded outcome and reconciliation. Any other claimed
// attempt uses the adapter result observed for it, or is unknown when none was
// observed, and serves the stage stageOf names; its cost is the actual cost its
// settlement derives from that usage, and counts only when settled reports the
// attempt's cost reconciliation, because a dispatch without one was never
// settled. A recorded attempt without a claim is still counted. Each attempt's
// estimate is the one observed for it. A sum that would overflow makes the
// cost unknown.
func accountRouteAttempts(claims []string, recorded map[string]recordedAttempt, stageOf func(string) tokenStage, observed func(string) (observedAttempt, bool), settled func(string) bool) attemptAccount {
	var total, generation, verification, checkWriting tokenTally
	unattributed := false
	account := attemptAccount{costKnown: true}
	add := func(authorization string, stage tokenStage, usage provider.RouteTokenUsage, reported bool, cost provider.RouteActualCost, costSettled bool) {
		attempt, _ := observed(authorization)
		total.add(usage, reported, attempt)
		switch stage {
		case tokenStageGeneration:
			generation.add(usage, reported, attempt)
		case tokenStageVerification:
			verification.add(usage, reported, attempt)
		case tokenStageCheckWriting:
			checkWriting.add(usage, reported, attempt)
		default:
			unattributed = true
		}
		if !costSettled || !cost.IsKnown() || account.costMicroUSD > ^uint64(0)-cost.TotalCostMicroUSD() {
			account.costKnown = false
			return
		}
		account.costMicroUSD += cost.TotalCostMicroUSD()
	}
	seen := make(map[string]bool, len(claims)+len(recorded))
	for _, authorization := range claims {
		if seen[authorization] {
			continue
		}
		seen[authorization] = true
		if record, ok := recorded[authorization]; ok {
			add(authorization, record.stage, record.usage, true, record.cost, true)
			continue
		}
		attempt, ok := observed(authorization)
		add(authorization, stageOf(authorization), attempt.usage, ok, attempt.cost, ok && settled(authorization))
	}
	unclaimed := make([]string, 0, len(recorded))
	for authorization := range recorded {
		if !seen[authorization] {
			unclaimed = append(unclaimed, authorization)
		}
	}
	slices.Sort(unclaimed)
	for _, authorization := range unclaimed {
		record := recorded[authorization]
		add(authorization, record.stage, record.usage, true, record.cost, true)
	}
	if unattributed {
		generation.unknown, verification.unknown, checkWriting.unknown = true, true, true
		generation.unestimated, verification.unestimated, checkWriting.unestimated = true, true, true
	}
	account.tokens = TokenUsage{TokenCount: total.count(), Generation: generation.count(), Verification: verification.count()}
	if checkWriting.attempts > 0 {
		count := checkWriting.count()
		account.tokens.CheckWriting = &count
	}
	if !account.costKnown {
		account.costMicroUSD = 0
	}
	return account
}

// validCompletedTokenUsage checks the token usage of a completed direct
// review: a generation and a verification request, each of one attempt and at
// most gateway.MaxRateLimitRetries same-route retries, and, when it has a
// check_writing stage, up to review.MaxAuthoredChecks check authoring
// requests with as many retries each; a one-attempt stage a usage report a
// provider adapter could return, whose counts sum to the total, known exactly
// when the result's cost usage is known. The total has an estimate when every
// stage does, and only then, and it is their sum.
func validCompletedTokenUsage(usage TokenUsage, usageKnown bool) bool {
	stages := []TokenCount{usage.Generation, usage.Verification}
	if usage.CheckWriting != nil {
		stages = append(stages, *usage.CheckWriting)
	}
	if usage.Known != usageKnown || !usage.TokenCount.validate() {
		return false
	}
	known, estimated := true, true
	var attempts uint32
	var input, output, cached, estimate uint64
	for index, stage := range stages {
		bound := uint32(1 + gateway.MaxRateLimitRetries)
		if index == 2 {
			bound *= review.MaxAuthoredChecks
		}
		if stage.RouteAttempts < 1 || stage.RouteAttempts > bound || !stage.validate() {
			return false
		}
		attempts += stage.RouteAttempts
		if stage.EstimatedInputTokens == nil {
			estimated = false
		} else {
			estimate += *stage.EstimatedInputTokens
		}
		known = known && stage.Known
		if stage.Known {
			if _, err := provider.NewRouteTokenUsage(*stage.InputTokens, *stage.OutputTokens, *stage.CachedInputTokens); stage.RouteAttempts == 1 && err != nil {
				return false
			}
			input, output, cached = input+*stage.InputTokens, output+*stage.OutputTokens, cached+*stage.CachedInputTokens
		}
	}
	if usage.RouteAttempts != attempts || (usage.EstimatedInputTokens != nil) != estimated || estimated && *usage.EstimatedInputTokens != estimate {
		return false
	}
	return usage.Known == known && (!known || *usage.InputTokens == input && *usage.OutputTokens == output && *usage.CachedInputTokens == cached)
}
