package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"regexp"
	"time"

	"github.com/georgejieh/open-trestle/internal/fileauthority"
)

// A small local record of the last review `trestle review`, the home screen
// or `trestle init` ran for a setup, so the home screen can show it. It is
// last-review.json in the setup folder, a protected 0600 file replaced
// atomically after each review. It holds the time, the result status, the
// number of confirmed findings and the two commit IDs: no source, finding
// text, prompt, model reply or key. A review run directly with
// `trestle local-git model-review` is not recorded.

const lastReviewContract = "open-trestle/last-review"

type lastReview struct {
	Contract   string `json:"contract"`
	Version    int    `json:"schema_version"`
	RecordedAt string `json:"recorded_at"`
	Status     string `json:"status"`
	Findings   int    `json:"findings"`
	Base       string `json:"base"`
	Head       string `json:"head"`
}

var (
	lastReviewCommit = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	lastReviewStatus = regexp.MustCompile(`^[a-z_]{1,32}$`)
)

func (r lastReview) valid() bool {
	_, err := time.Parse(time.RFC3339, r.RecordedAt)
	return r.Contract == lastReviewContract && r.Version == 1 && err == nil && lastReviewStatus.MatchString(r.Status) && r.Findings >= 0 && r.Findings < 1<<20 && lastReviewCommit.MatchString(r.Base) && lastReviewCommit.MatchString(r.Head)
}

// recordLastReview replaces the setup's last-review record. A failure is
// silent: the record is a convenience for the home screen, never evidence.
func recordLastReview(ctx context.Context, dir string, review lastReview) {
	review.Contract, review.Version, review.RecordedAt = lastReviewContract, 1, spendingNow().UTC().Format(time.RFC3339)
	if !review.valid() || ctx == nil {
		return
	}
	encoded, err := json.Marshal(review)
	if err != nil {
		return
	}
	_ = replaceProtectedFile(context.WithoutCancel(ctx), filepath.Join(dir, "last-review.json"), append(encoded, '\n'))
}

// readLastReview returns the setup's last-review record, or false.
func readLastReview(dir string) (lastReview, bool) {
	content, err := readSetupBootstrapFile(filepath.Join(dir, "last-review.json"))
	if err != nil {
		return lastReview{}, false
	}
	var review lastReview
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&review) != nil || decoder.Decode(&struct{}{}) != io.EOF || !review.valid() {
		return lastReview{}, false
	}
	return review, true
}

// replaceProtectedFile replaces path with content of at most 64 KiB, as
// fileauthority.ReplaceProtectedFile does.
func replaceProtectedFile(ctx context.Context, path string, content []byte) error {
	return fileauthority.ReplaceProtectedFile(ctx, path, content, 65536, nil)
}
