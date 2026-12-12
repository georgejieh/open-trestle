package runtimecatalog_test

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/georgejieh/da-yu/controlplane"
)

// bridgeStepClock steps the handlers' clock by d as the task named key starts
// and returns the number of steps taken.
func (f *bridgeFixture) bridgeStepClock(key string, d time.Duration) *atomic.Int32 {
	steps := &atomic.Int32{}
	for _, observed := range f.observed {
		observed.replace[key] = func(ctx context.Context, request controlplane.TaskExecutionRequest) controlplane.TaskCompletion {
			f.clock.step(d)
			steps.Add(1)
			return observed.TaskHandler.Execute(ctx, request)
		}
	}
	return steps
}

func TestInvestigationRunCompletesAfterWallClockStepsPastDeadline(t *testing.T) {
	f := newBridgeFixture(t, "")
	steps := f.bridgeStepClock("candidates", 15*time.Second)
	f.start()
	requiredCheck(t, f.runner.Run(f.ctx))
	requiredCheck(t, f.runner.Wait(f.ctx))
	if steps.Load() != 1 {
		t.Fatalf("the clock was stepped %d times, want 1", steps.Load())
	}
	state := f.settle()
	if state.Status() != controlplane.ReviewRunSucceeded {
		t.Fatalf("run failed after the wall clock stepped forward: %s", state.Failure())
	}
	if len(f.models.snapshot()) != 5 {
		t.Fatal("the wall-clock step changed the model calls")
	}
	view, err := f.bridge.ReadResult(f.ctx)
	requiredCheck(t, err)
	_, generated := view.Generation()
	_, verified := view.Verification()
	if !generated || !verified {
		t.Fatal("readback lost the generation or verification")
	}
	var intent struct {
		Deadline int64 `json:"deadline_milliseconds"`
	}
	requiredCheck(t, json.Unmarshal(view.ContextIntentArtifact().Payload(), &intent))
	if now := f.clock.Now().UnixMilli(); now <= intent.Deadline {
		t.Fatalf("the wall clock at %d did not step past the run's deadline at %d", now, intent.Deadline)
	}
}

func TestInvestigationBudgetEndsOnTimeAfterWallClockStepsBack(t *testing.T) {
	f := newBridgeFixture(t, "generation-wait")
	steps := f.bridgeStepClock("candidates", -time.Hour)
	const budget = 3 * time.Second
	started := time.Now()
	run, stop := context.WithTimeout(f.ctx, budget)
	defer stop()
	requiredCheck(t, f.bridge.StartRun(run, f.prepared.Plan()))
	requiredCheck(t, f.runner.Run(f.ctx))
	elapsed := time.Since(started)
	if steps.Load() != 1 {
		t.Fatalf("the clock was stepped %d times, want 1", steps.Load())
	}
	select {
	case <-f.gate.canceled:
	default:
		t.Fatal("generation did not wait in its second model call until the budget ended")
	}
	if elapsed < budget || elapsed > budget+5*time.Second {
		t.Fatalf("a budget of %s ended the run after %s", budget, elapsed)
	}
	if len(f.models.snapshot()) != 2 {
		t.Fatal("the wall-clock step changed the model calls")
	}
	completion := f.trace.completions["candidates"]
	if completion.Status() != controlplane.TaskCompletionFailed || completion.Failure() != controlplane.RunFailureCanceled {
		t.Fatalf("the ended budget was reported as %s", completion.Failure())
	}
}

func TestInvestigationContextReportsEndedBudgetAsCanceled(t *testing.T) {
	f := newBridgeFixture(t, "")
	run, stop := context.WithTimeout(f.ctx, 2*time.Second)
	defer stop()
	for _, observed := range f.observed {
		observed.replace["context"] = func(ctx context.Context, request controlplane.TaskExecutionRequest) controlplane.TaskCompletion {
			<-run.Done()
			return observed.TaskHandler.Execute(ctx, request)
		}
	}
	requiredCheck(t, f.bridge.StartRun(run, f.prepared.Plan()))
	requiredCheck(t, f.runner.Run(f.ctx))
	completion := f.trace.completions["context"]
	if completion.Status() != controlplane.TaskCompletionFailed || completion.Failure() != controlplane.RunFailureCanceled {
		t.Fatalf("the ended budget was reported as %s", completion.Failure())
	}
	if len(f.models.snapshot()) != 0 {
		t.Fatal("a model was called after the budget ended")
	}
}
