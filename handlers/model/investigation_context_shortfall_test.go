package model_test

import (
	"context"
	"sync"
	"testing"

	model "github.com/georgejieh/open-trestle/handlers/model"
	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/provider"
	"github.com/georgejieh/open-trestle/internal/review"
)

type shortfallRecorder struct {
	mu        sync.Mutex
	shortfall []gateway.RouteContextShortfall
}

func (r *shortfallRecorder) refused(err error) {
	if shortfall, ok := gateway.RouteContextShortfallOf(err); ok {
		r.mu.Lock()
		r.shortfall = append(r.shortfall, shortfall)
		r.mu.Unlock()
	}
}

// turnFit is a turn request's estimated input tokens at the default ratio and
// the smallest route window whose context ceiling holds them beside the
// fixture's 4096 output tokens.
func turnFit(request provider.Request) (estimate, window uint64) {
	estimate = gateway.DefaultTokenRatio().Estimate(uint64(len(request.Payload())) + uint64(review.ModelRequestSystemChannelBytes(request)) + 256)
	window, _ = gateway.ContextWindowFor(estimate, 4096)
	return estimate, window
}

// An investigation reports a turn over the pinned route's context ceiling
// with its counts, both for the first turn and for a later turn the route
// owner plans.
func TestInvestigationReportsRouteContextShortfalls(t *testing.T) {
	control, _, modelA, _, _, _ := upperFixture(t, "")
	baseline, err := model.NewInvestigation(context.Background(), control)
	upperCheck(t, err)
	first, err := baseline.Step(context.Background())
	upperCheck(t, err)
	initialEstimate, initialNeed := turnFit(modelA.calls[0].Request())
	nextEstimate, nextNeed := turnFit(first.NextRequest())
	for _, tc := range []struct {
		name     string
		capacity uint64
		later    bool
		required uint64
	}{
		{"first turn", initialNeed - 1, false, initialEstimate + 4096},
		{"later owner turn", (initialNeed + nextNeed) / 2, true, nextEstimate + 4096},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options, _, _, _, _, _ := upperFixture(t, "", tc.capacity)
			recorder := &shortfallRecorder{}
			options.PlanningRefusals = recorder.refused
			controller, err := model.NewInvestigation(context.Background(), options)
			if err == nil {
				_, err = controller.Step(context.Background())
			}
			if tc.later {
				upperCheck(t, err)
				_, err = controller.Step(context.Background())
			}
			if err == nil || len(recorder.shortfall) != 1 {
				t.Fatalf("refusal %v reported %d shortfalls", err, len(recorder.shortfall))
			}
			if shortfall := recorder.shortfall[0]; shortfall.DeclaredContextTokens != gateway.ContextCeiling(uint32(tc.capacity), 4096)+4096 || shortfall.RequiredTokens != tc.required || shortfall.RequiredTokens != uint64(shortfall.EstimatedInputTokens)+uint64(shortfall.MaxOutputTokens) {
				t.Fatalf("shortfall = %+v, want required %d against %d", shortfall, tc.required, tc.capacity)
			}
		})
	}
}

// The constructor pre-plans the first turn to establish an independent
// verifier, so it must plan the exact request the first turn sends: it refuses
// a route one token too small for that request, before any model effect, and
// accepts the exact fit.
func TestInvestigationPrePlanRefusesExactlyWhenTheFirstTurnWould(t *testing.T) {
	control, _, modelA, _, _, _ := upperFixture(t, "")
	baseline, err := model.NewInvestigation(context.Background(), control)
	upperCheck(t, err)
	_, err = baseline.Step(context.Background())
	upperCheck(t, err)
	estimate, need := turnFit(modelA.calls[0].Request())
	for _, tc := range []struct {
		capacity uint64
		refused  bool
	}{{need - 1, true}, {need, false}} {
		options, _, a, b, _, _ := upperFixture(t, "", tc.capacity)
		recorder := &shortfallRecorder{}
		options.PlanningRefusals = recorder.refused
		controller, err := model.NewInvestigation(context.Background(), options)
		if tc.refused {
			if err == nil || a.count() != 0 || b.count() != 0 || len(recorder.shortfall) != 1 || recorder.shortfall[0].RequiredTokens != estimate+4096 {
				t.Fatalf("capacity %d: constructor err=%v dispatches=%d/%d shortfalls=%+v, want a refusal needing %d", tc.capacity, err, a.count(), b.count(), recorder.shortfall, estimate+4096)
			}
			continue
		}
		upperCheck(t, err)
		step, err := controller.Step(context.Background())
		upperCheck(t, err)
		if a.count() != 1 || len(recorder.shortfall) != 0 || step.Turn().RequestIdentity() != a.calls[0].Request().Identity() {
			t.Fatalf("capacity %d: exact fit did not dispatch the planned first turn", tc.capacity)
		}
		if _, window := turnFit(a.calls[0].Request()); window != tc.capacity {
			t.Fatalf("capacity %d: the dispatched turn needs a %d-token window", tc.capacity, window)
		}
	}
}
