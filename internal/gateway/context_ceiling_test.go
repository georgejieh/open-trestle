package gateway

import (
	"sync"
	"testing"

	"github.com/georgejieh/open-trestle/internal/provider"
)

func TestContextCeiling(t *testing.T) {
	for _, tc := range []struct {
		window, output, want uint32
	}{
		{0, 16_000, 100_000},
		{1_000_000, 16_000, 100_000},
		{200_001, 16_000, 100_000},
		{200_000, 16_000, 100_000},
		{128_000, 16_000, 64_000},
		{32_768, 4_096, 16_384},
		// The output reserve binds when it takes more than half the window.
		{32_768, 20_000, 12_768},
		{110_000, 10_000, 55_000},
		// Above 200,000 the 100,000 cap holds until the output leaves less.
		{250_000, 160_000, 90_000},
		{16_000, 16_000, 0},
	} {
		if got := ContextCeiling(tc.window, tc.output); got != tc.want {
			t.Errorf("ContextCeiling(%d, %d) = %d, want %d", tc.window, tc.output, got, tc.want)
		}
	}
}

func TestContextWindowForIsTheSmallestWindowWhoseCeilingHoldsTheInput(t *testing.T) {
	for _, tc := range []struct {
		input, output, want uint64
		ok                  bool
	}{
		{70_000, 16_000, 140_000, true},
		{10_000, 30_000, 40_000, true},
		{100_000, 16_000, 200_000, true},
		{100_001, 16_000, 0, false},
	} {
		window, ok := ContextWindowFor(tc.input, tc.output)
		if window != tc.want || ok != tc.ok {
			t.Fatalf("ContextWindowFor(%d, %d) = %d, %t", tc.input, tc.output, window, ok)
		}
		if !ok {
			continue
		}
		if ContextCeiling(uint32(window), uint32(tc.output)) < uint32(tc.input) || ContextCeiling(uint32(window-1), uint32(tc.output)) >= uint32(tc.input) {
			t.Fatalf("window %d is not the smallest that holds %d input with %d output", window, tc.input, tc.output)
		}
	}
}

func TestTokenEstimatorCorrectsFromReportedUsage(t *testing.T) {
	route, err := provider.NewRouteReference(provider.ProviderZoneLocal, "provider", "adapter", "connection", "model", "v1")
	if err != nil {
		t.Fatal(err)
	}
	other, err := provider.NewRouteReference(provider.ProviderZoneLocal, "provider", "adapter", "connection", "other-model", "v1")
	if err != nil {
		t.Fatal(err)
	}
	usage := func(input uint64) provider.RouteTokenUsage {
		value, err := provider.NewRouteTokenUsage(input, 100, 0)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	var unset *TokenEstimator
	if got := unset.Ratio(route).Estimate(10_000); got != 5_000 || unset.Ratio(route).Reported() {
		t.Fatalf("nil estimator estimates %d", got)
	}
	tokens := NewTokenEstimator()
	if got := tokens.Ratio(route).Estimate(10_001); got != 5_001 {
		t.Fatalf("default estimate = %d, want 5001 (rounded up)", got)
	}
	tokens.Observe(route, 40_000, provider.NewUnknownRouteTokenUsage())
	if tokens.Ratio(route).Reported() {
		t.Fatal("unknown usage changed the ratio")
	}
	// The first report replaces the default: 10,000 tokens for 40,000 bytes.
	tokens.Observe(route, 40_000, usage(10_000))
	ratio := tokens.Ratio(route)
	if !ratio.Reported() || ratio.Estimate(80_000) != 20_000 || ratio.BytesFor(20_000) != 80_000 {
		t.Fatalf("ratio after one report estimates %d", ratio.Estimate(80_000))
	}
	// Later reports add to the sums: 30,000 tokens for 80,000 bytes.
	tokens.Observe(route, 40_000, usage(20_000))
	if got := tokens.Ratio(route).Estimate(80_000); got != 30_000 {
		t.Fatalf("ratio after two reports estimates %d, want 30000", got)
	}
	if tokens.Ratio(other).Reported() || tokens.Ratio(other).Estimate(80_000) != 40_000 {
		t.Fatal("one route's report changed another route's ratio")
	}
	// A report is held between one token per eight bytes and one per byte.
	low, high := NewTokenEstimator(), NewTokenEstimator()
	low.Observe(route, 80_000, usage(1))
	high.Observe(route, 80_000, usage(500_000))
	if low.Ratio(route).Estimate(80_000) != 10_000 || high.Ratio(route).Estimate(80_000) != 80_000 {
		t.Fatalf("held reports estimate %d and %d", low.Ratio(route).Estimate(80_000), high.Ratio(route).Estimate(80_000))
	}
	if !high.Ratio(route).AtLeast(DefaultTokenRatio()) || low.Ratio(route).AtLeast(DefaultTokenRatio()) {
		t.Fatal("AtLeast does not order the ratios")
	}
}

func TestTokenEstimatorSumsStayBounded(t *testing.T) {
	route, err := provider.NewRouteReference(provider.ProviderZoneLocal, "provider", "adapter", "connection", "model", "v1")
	if err != nil {
		t.Fatal(err)
	}
	usage, _ := provider.NewRouteTokenUsage(1_000_000_000, 1, 0)
	tokens := NewTokenEstimator()
	var wait sync.WaitGroup
	for range 16 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			tokens.Observe(route, 4_000_000_000, usage)
		}()
	}
	wait.Wait()
	ratio := tokens.Ratio(route)
	if parts, bytes := ratio.Parts(); bytes >= 1<<32 || parts > bytes {
		t.Fatalf("sums %d/%d left their bound", parts, bytes)
	}
	if got := ratio.Estimate(4_000_000_000); got < 999_000_000 || got > 1_001_000_000 {
		t.Fatalf("estimate after halving = %d, want about 1e9", got)
	}
}

func TestTokenEstimatorCopyKeepsTheRatiosOfItsTime(t *testing.T) {
	route, err := provider.NewRouteReference(provider.ProviderZoneLocal, "provider", "adapter", "connection", "model", "v1")
	if err != nil {
		t.Fatal(err)
	}
	usage, err := provider.NewRouteTokenUsage(10_000, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	tokens := NewTokenEstimator()
	tokens.Observe(route, 40_000, usage)
	copied := tokens.Copy()
	tokens.Observe(route, 40_000, usage)
	tokens.Observe(route, 80_000, usage)
	if got := copied.Ratio(route).Estimate(40_000); got != 10_000 {
		t.Fatalf("copy estimates %d, want 10000", got)
	}
	if tokens.Ratio(route).Estimate(40_000) == 10_000 {
		t.Fatal("the estimator stopped learning")
	}
	var none *TokenEstimator
	if none.Copy().Ratio(route) != DefaultTokenRatio() {
		t.Fatal("a nil estimator copies ratios")
	}
}
