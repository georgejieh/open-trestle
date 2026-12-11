package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/georgejieh/da-yu/internal/fileauthority"
	"github.com/georgejieh/da-yu/internal/reviewapp"
)

// The review history of a setup is the reviews folder in the setup folder:
// one protected 0600 file per finished review, holding the review as a
// person reads it (the findings' titles, claims, fixes and locations, the
// test regressions, any kept model-written test, the reviewer's note as
// typed and the linked issues as the review sent them), never source,
// prompts, model replies or keys. Beside a record, its
// discussion file keeps the discussions of its findings: each message as
// typed, the checker's answer and verdict, and the turn's cost. The newest
// maxReviewHistory reviews are kept, with their discussions.

const (
	reviewRecordContract = "da-yu/review-record"
	// reviewRecordVersion 2 adds each finding's key; a version 1 record
	// reads with empty keys.
	reviewRecordVersion  = 2
	maxReviewRecordBytes = fileauthority.MaxProtectedWriteBytes
	maxReviewHistory     = 50
)

var reviewRecordName = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{12}\.json$`)

type reviewRecordFile struct {
	Contract string           `json:"contract"`
	Version  int              `json:"schema_version"`
	Record   reviewapp.Record `json:"record"`
}

// recordReviewHistory saves a finished review and drops the oldest beyond
// maxReviewHistory. It returns the record's ID.
func recordReviewHistory(ctx context.Context, dir string, review *reviewapp.Review) (string, error) {
	if review == nil || !lastReviewCommit.MatchString(review.Head) {
		return "", errors.New("the review has no head commit")
	}
	folder := filepath.Join(dir, "reviews")
	if err := ensurePrivateFolder(folder); err != nil {
		return "", err
	}
	at := spendingNow().UTC().Truncate(time.Second)
	id := at.Format("20060102T150405Z") + "-" + review.Head[:12]
	encoded, err := json.Marshal(reviewRecordFile{Contract: reviewRecordContract, Version: reviewRecordVersion, Record: reviewapp.Record{ID: id, RecordedAt: at, Review: *review}})
	if err != nil {
		return "", err
	}
	if len(encoded)+1 > maxReviewRecordBytes {
		return "", errors.New("the review is too large to keep")
	}
	if err := fileauthority.ReplaceProtectedFile(context.WithoutCancel(ctx), filepath.Join(folder, id+".json"), append(encoded, '\n'), maxReviewRecordBytes, nil); err != nil {
		return "", err
	}
	pruneReviewHistory(context.WithoutCancel(ctx), dir)
	return id, nil
}

// pruneReviewHistory prunes under the discussion lock, so it never removes a
// review while a turn about one runs. A turn that holds the lock prunes when it
// ends.
func pruneReviewHistory(ctx context.Context, dir string) {
	folder := filepath.Join(dir, "reviews")
	if len(reviewRecordNames(folder)) <= maxReviewHistory && len(orphanDiscussions(folder)) == 0 {
		return
	}
	lock, err := acquireDiscussionLock(ctx, dir)
	if err != nil {
		return
	}
	defer lock.Close()
	pruneLockedReviewHistory(folder)
}

// pruneLockedReviewHistory drops the oldest reviews of folder beyond
// maxReviewHistory with their discussions, and discussions whose review is
// gone. The caller holds the discussion lock.
func pruneLockedReviewHistory(folder string) {
	names := reviewRecordNames(folder)
	for len(names) > maxReviewHistory {
		_ = os.Remove(filepath.Join(folder, names[len(names)-1]))
		names = names[:len(names)-1]
	}
	for _, name := range orphanDiscussions(folder) {
		_ = os.Remove(filepath.Join(folder, name))
	}
}

// orphanDiscussions lists the discussion files of folder whose review is
// gone.
func orphanDiscussions(folder string) []string {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var orphans []string
	for _, entry := range entries {
		record, ok := strings.CutSuffix(entry.Name(), discussionSuffix)
		if !ok || !reviewRecordName.MatchString(record+".json") {
			continue
		}
		if _, err := os.Lstat(filepath.Join(folder, record+".json")); errors.Is(err, os.ErrNotExist) {
			orphans = append(orphans, entry.Name())
		}
	}
	return orphans
}

// ensurePrivateFolder creates folder, or checks that it is a private folder
// of this account.
func ensurePrivateFolder(folder string) error {
	info, err := os.Lstat(folder)
	if errors.Is(err, os.ErrNotExist) {
		return fileauthority.MkdirPrivate(folder)
	}
	if err != nil || !fileauthority.PrivateDirectory(folder, info) {
		return errors.New("the reviews folder is not a private folder")
	}
	return nil
}

// reviewRecordNames lists the record files of folder, newest first.
func reviewRecordNames(folder string) []string {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if entry.Type().IsRegular() && reviewRecordName.MatchString(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	slices.Reverse(names)
	return names
}

// readReviewHistory returns the saved reviews of a setup, newest first, with
// their discussions. A record that cannot be read is left out, and so is a
// discussion file that cannot be read.
func readReviewHistory(dir string) []reviewapp.Record {
	records := []reviewapp.Record{}
	folder := filepath.Join(dir, "reviews")
	if info, err := os.Lstat(folder); err != nil || !fileauthority.PrivateDirectory(folder, info) {
		return records
	}
	for _, name := range reviewRecordNames(folder) {
		if record, ok := readReviewRecord(filepath.Join(folder, name)); ok && record.ID+".json" == name {
			record.Discussions, _, _ = readReviewDiscussions(dir, record.ID)
			records = append(records, record)
		}
	}
	return records
}

func readReviewRecord(path string) (reviewapp.Record, bool) {
	content, err := readProtectedFile(path, maxReviewRecordBytes)
	if err != nil {
		return reviewapp.Record{}, false
	}
	var file reviewRecordFile
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&file) != nil || decoder.Decode(&struct{}{}) != io.EOF || file.Contract != reviewRecordContract || file.Version < 1 || file.Version > reviewRecordVersion {
		return reviewapp.Record{}, false
	}
	return file.Record, true
}
