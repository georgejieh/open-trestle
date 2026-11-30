package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/georgejieh/open-trestle/internal/gateway"
	"github.com/georgejieh/open-trestle/internal/provider"
)

// Each route's token ratio, the input tokens it reported over the bytes that
// were sent, is kept per setup in token-ratios.json, a protected 0600 file in
// the setup folder replaced atomically after each review and finding
// discussion. A review loads it before its first request, so its first packet
// is sized with the ratios earlier reviews reported. It holds route IDs and
// two counts per route: no source, prompt, model reply or key. A missing or
// unreadable record gives every route the default ratio.

const tokenRatiosContract = "open-trestle/token-ratios"

type tokenRatiosRecord struct {
	Contract   string            `json:"contract"`
	Version    int               `json:"schema_version"`
	RecordedAt string            `json:"recorded_at"`
	Routes     []tokenRatioRoute `json:"routes"`
}

type tokenRatioRoute struct {
	Zone         string `json:"zone"`
	ProviderID   string `json:"provider_id"`
	AdapterID    string `json:"adapter_id"`
	ConnectionID string `json:"connection_id"`
	ModelID      string `json:"model_id"`
	ModelVersion string `json:"model_version"`
	InputTokens  uint64 `json:"input_tokens"`
	InputBytes   uint64 `json:"input_bytes"`
}

// tokenRatiosPath is the record's path when the review's route inventory is
// a setup folder's routes.json, and "" otherwise.
func tokenRatiosPath(inventory string) string {
	dir := filepath.Dir(inventory)
	if inventory != filepath.Join(dir, "routes.json") || !setupExists(dir) {
		return ""
	}
	return filepath.Join(dir, "token-ratios.json")
}

// loadTokenRatios returns an estimator holding the ratios kept at path. Each
// route that does not parse or whose ratio is out of bounds is skipped, and
// a record that is missing or unreadable as a whole is ignored.
func loadTokenRatios(path string) *gateway.TokenEstimator {
	tokens := gateway.NewTokenEstimator()
	if path == "" {
		return tokens
	}
	content, err := readSetupBootstrapFile(path)
	if err != nil {
		return tokens
	}
	var record tokenRatiosRecord
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&record) != nil || decoder.Decode(&struct{}{}) != io.EOF || record.Contract != tokenRatiosContract || record.Version != 1 {
		return tokens
	}
	if _, err := time.Parse(time.RFC3339, record.RecordedAt); err != nil {
		return tokens
	}
	for _, route := range record.Routes {
		zone, err := provider.ParseProviderZone(route.Zone)
		if err != nil {
			continue
		}
		reference, err := provider.NewRouteReference(zone, route.ProviderID, route.AdapterID, route.ConnectionID, route.ModelID, route.ModelVersion)
		ratio, ok := gateway.ReportedTokenRatio(route.InputTokens, route.InputBytes)
		if err == nil && ok {
			tokens.Restore(reference, ratio)
		}
	}
	return tokens
}

// saveTokenRatios replaces the record at path with the estimator's reported
// ratios. A failure is silent: the record only sizes later reviews.
func saveTokenRatios(ctx context.Context, path string, tokens *gateway.TokenEstimator) {
	reported := tokens.Reported()
	if path == "" || ctx == nil || len(reported) == 0 {
		return
	}
	record := tokenRatiosRecord{Contract: tokenRatiosContract, Version: 1, RecordedAt: spendingNow().UTC().Format(time.RFC3339), Routes: []tokenRatioRoute{}}
	for route, ratio := range reported {
		input, bytes := ratio.Parts()
		record.Routes = append(record.Routes, tokenRatioRoute{Zone: route.Zone().String(), ProviderID: route.ProviderID(), AdapterID: route.AdapterID(), ConnectionID: route.ConnectionID(), ModelID: route.ModelID(), ModelVersion: route.ModelVersion(), InputTokens: input, InputBytes: bytes})
	}
	key := func(r tokenRatioRoute) string {
		return strings.Join([]string{r.Zone, r.ProviderID, r.AdapterID, r.ConnectionID, r.ModelID, r.ModelVersion}, "\x00")
	}
	slices.SortFunc(record.Routes, func(a, b tokenRatioRoute) int { return strings.Compare(key(a), key(b)) })
	encoded, err := json.Marshal(record)
	if err != nil {
		return
	}
	_ = replaceProtectedFile(context.WithoutCancel(ctx), path, append(encoded, '\n'))
}
