package gateway

import (
	"sync"

	"github.com/georgejieh/open-trestle/internal/provider"
)

const (
	// ContextCeilingTokens is the most input tokens one model request may
	// carry.
	ContextCeilingTokens = 100_000
	// halfWindowTokens is the largest context window whose ceiling is half
	// the window.
	halfWindowTokens = 200_000
	// MaxCeilingInputBytes is the most input bytes a reservation within the
	// ceiling can count: ContextCeilingTokens at the lowest ratio a route
	// keeps, one token per eight bytes.
	MaxCeilingInputBytes = ContextCeilingTokens * 8
)

// ContextCeiling is the input token ceiling of a request to a route whose
// context window is windowTokens and that reserves outputTokens for the
// answer: ContextCeilingTokens, or half the window when the window is
// 200,000 tokens or less, and never more than the window left after the
// output. A window of zero is unknown and gives ContextCeilingTokens.
func ContextCeiling(windowTokens, outputTokens uint32) uint32 {
	if windowTokens == 0 {
		return ContextCeilingTokens
	}
	if windowTokens <= outputTokens {
		return 0
	}
	ceiling := uint32(ContextCeilingTokens)
	if windowTokens <= halfWindowTokens {
		ceiling = windowTokens / 2
	}
	return min(ceiling, windowTokens-outputTokens)
}

// ContextWindowFor is the smallest context window whose ceiling holds
// inputTokens with outputTokens reserved for the answer. It reports false
// when the input is over ContextCeilingTokens, which no window holds.
func ContextWindowFor(inputTokens, outputTokens uint64) (uint64, bool) {
	if inputTokens > ContextCeilingTokens {
		return 0, false
	}
	return max(2*inputTokens, inputTokens+outputTokens), true
}

// TokenRatio estimates the input tokens of a request from the count a cost
// reservation measures for it, one per request byte (see
// review.ModelRequestBudget): tokens per that many bytes. The zero value is
// DefaultTokenRatio.
type TokenRatio struct {
	tokens, bytes uint64
	reported      bool
}

// DefaultTokenRatio is one token per two bytes, the estimate of a route that
// has not reported usage yet. It is meant to overestimate.
func DefaultTokenRatio() TokenRatio { return TokenRatio{tokens: 1, bytes: 2} }

func (r TokenRatio) normalized() TokenRatio {
	if r.tokens == 0 || r.bytes == 0 {
		return DefaultTokenRatio()
	}
	return r
}

// Parts returns the ratio's tokens and bytes.
func (r TokenRatio) Parts() (tokens, bytes uint64) {
	r = r.normalized()
	return r.tokens, r.bytes
}

// Reported says the ratio comes from usage the route reported.
func (r TokenRatio) Reported() bool { return r.reported }

// Estimate is the estimated input tokens of bytes, rounded up.
func (r TokenRatio) Estimate(bytes uint64) uint64 {
	r = r.normalized()
	return (bytes*r.tokens + r.bytes - 1) / r.bytes
}

// BytesFor is the most bytes whose estimate is at most tokens.
func (r TokenRatio) BytesFor(tokens uint64) uint64 {
	r = r.normalized()
	return tokens * r.bytes / r.tokens
}

// AtLeast reports whether r estimates at least as many tokens per byte as o.
func (r TokenRatio) AtLeast(o TokenRatio) bool {
	r, o = r.normalized(), o.normalized()
	return r.tokens*o.bytes >= o.tokens*r.bytes
}

// ReportedTokenRatio is a ratio of tokens per bytes kept from earlier reports.
// It reports false outside one token per eight bytes to one per byte, or for
// bytes of 2^32 or more.
func ReportedTokenRatio(tokens, bytes uint64) (TokenRatio, bool) {
	if bytes == 0 || bytes >= 1<<32 || tokens > bytes || tokens*8 < bytes {
		return TokenRatio{}, false
	}
	return TokenRatio{tokens: tokens, bytes: bytes, reported: true}, true
}

// maxEstimatedRoutes bounds the routes a TokenEstimator keeps ratios for, as
// the route filter bounds its candidates.
const maxEstimatedRoutes = maxRouteFilterCandidates

// TokenEstimator keeps a TokenRatio per route, corrected from the input
// tokens each dispatch reports against the bytes its reservation measured.
// A nil estimator gives DefaultTokenRatio for every route. It is safe for
// concurrent use.
type TokenEstimator struct {
	mu     sync.Mutex
	routes map[provider.RouteReference]TokenRatio
}

func NewTokenEstimator() *TokenEstimator {
	return &TokenEstimator{routes: map[provider.RouteReference]TokenRatio{}}
}

// Ratio is the route's current ratio.
func (e *TokenEstimator) Ratio(route provider.RouteReference) TokenRatio {
	if e == nil {
		return DefaultTokenRatio()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if ratio, ok := e.routes[route]; ok {
		return ratio
	}
	return DefaultTokenRatio()
}

// Observe adds one dispatch of a request whose reservation measured bytes to
// the route's ratio. The first report replaces the default; later reports
// add to the sums, so the ratio is reported input tokens over measured bytes
// across the route's calls. A report is held between one token per eight
// bytes and one token per byte, and unknown usage changes nothing.
func (e *TokenEstimator) Observe(route provider.RouteReference, bytes uint64, usage provider.RouteTokenUsage) {
	if e == nil || bytes == 0 || !usage.IsKnown() || usage.InputTokens() == 0 {
		return
	}
	tokens := min(max(uint64(usage.InputTokens()), (bytes+7)/8), bytes)
	e.mu.Lock()
	defer e.mu.Unlock()
	ratio, ok := e.routes[route]
	if !ok && len(e.routes) >= maxEstimatedRoutes {
		return
	}
	if ratio.reported {
		ratio.tokens, ratio.bytes = ratio.tokens+tokens, ratio.bytes+bytes
	} else {
		ratio = TokenRatio{tokens: tokens, bytes: bytes, reported: true}
	}
	// Halving keeps both sums below 2^32, so Estimate cannot overflow, and the
	// ratio within its bounds.
	for ratio.bytes >= 1<<32 {
		ratio.bytes /= 2
		ratio.tokens = min(max(ratio.tokens/2, (ratio.bytes+7)/8), ratio.bytes)
	}
	e.routes[route] = ratio
}

// Restore sets route's ratio to one kept from earlier reports. A ratio that
// is not reported, or a route past the estimator's bound, changes nothing.
func (e *TokenEstimator) Restore(route provider.RouteReference, ratio TokenRatio) {
	if e == nil || !ratio.reported {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.routes[route]; ok || len(e.routes) < maxEstimatedRoutes {
		e.routes[route] = ratio
	}
}

// Copy returns an estimator holding the current ratios, which later reports
// to e do not change. A nil estimator copies to an empty one.
func (e *TokenEstimator) Copy() *TokenEstimator {
	copied := NewTokenEstimator()
	if e == nil {
		return copied
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for route, ratio := range e.routes {
		copied.routes[route] = ratio
	}
	return copied
}

// Reported returns a copy of the ratios that come from reported usage.
func (e *TokenEstimator) Reported() map[provider.RouteReference]TokenRatio {
	reported := map[provider.RouteReference]TokenRatio{}
	if e == nil {
		return reported
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for route, ratio := range e.routes {
		if ratio.reported {
			reported[route] = ratio
		}
	}
	return reported
}
