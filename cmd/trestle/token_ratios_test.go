package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/provider"
)

// A route's reported ratio is kept in the setup folder and sizes the next
// review; a record that is missing, unreadable or out of bounds gives the
// default ratio.
func TestTokenRatiosAreKeptBetweenReviews(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	inventory := filepath.Join(dir, "routes.json")
	if tokenRatiosPath(inventory) != "" {
		t.Fatal("a folder without a setup got a token ratio record")
	}
	if err := replaceProtectedFile(context.Background(), filepath.Join(dir, "bootstrap.json"), []byte("{}\n")); err != nil {
		t.Fatal(err)
	}
	path := tokenRatiosPath(inventory)
	if path != filepath.Join(dir, "token-ratios.json") || tokenRatiosPath(filepath.Join(dir, "other.json")) != "" {
		t.Fatalf("record path = %q", path)
	}
	route, err := provider.NewRouteReference(provider.ProviderZoneLocal, "provider", "adapter", "connection", "model", "v1")
	if err != nil {
		t.Fatal(err)
	}
	if loadTokenRatios(path).Ratio(route) != gateway.DefaultTokenRatio() {
		t.Fatal("a missing record did not give the default ratio")
	}
	usage, err := provider.NewRouteTokenUsage(10_000, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	tokens := gateway.NewTokenEstimator()
	tokens.Observe(route, 40_000, usage)
	saveTokenRatios(context.Background(), path, tokens)
	if ratio := loadTokenRatios(path).Ratio(route); !ratio.Reported() || ratio.Estimate(40_000) != 10_000 {
		t.Fatalf("kept ratio estimates %d", ratio.Estimate(40_000))
	}
	for name, content := range map[string]string{
		"more tokens than bytes": `{"contract":"open-trestle/token-ratios","schema_version":1,"recorded_at":"2026-11-29T00:00:00Z","routes":[{"zone":"local","provider_id":"provider","adapter_id":"adapter","connection_id":"connection","model_id":"model","model_version":"v1","input_tokens":5,"input_bytes":4}]}`,
		"under one per eight":    `{"contract":"open-trestle/token-ratios","schema_version":1,"recorded_at":"2026-11-29T00:00:00Z","routes":[{"zone":"local","provider_id":"provider","adapter_id":"adapter","connection_id":"connection","model_id":"model","model_version":"v1","input_tokens":1,"input_bytes":9}]}`,
		"unknown field":          `{"contract":"open-trestle/token-ratios","schema_version":1,"recorded_at":"2026-11-29T00:00:00Z","routes":[],"extra":1}`,
		"other version":          `{"contract":"open-trestle/token-ratios","schema_version":2,"recorded_at":"2026-11-29T00:00:00Z","routes":[{"zone":"local","provider_id":"provider","adapter_id":"adapter","connection_id":"connection","model_id":"model","model_version":"v1","input_tokens":1,"input_bytes":4}]}`,
		"not JSON":               "{",
	} {
		if err := replaceProtectedFile(context.Background(), path, []byte(content+"\n")); err != nil {
			t.Fatal(err)
		}
		if loadTokenRatios(path).Ratio(route) != gateway.DefaultTokenRatio() {
			t.Fatalf("%s: the record changed the ratio", name)
		}
	}
}
