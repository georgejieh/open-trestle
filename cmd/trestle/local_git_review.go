package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/georgejieh/open-trestle/internal/wallclock"
	"io"
	"os"

	"github.com/georgejieh/open-trestle/audit"
	"github.com/georgejieh/open-trestle/client"
	"github.com/georgejieh/open-trestle/internal/evidence"
	"github.com/georgejieh/open-trestle/internal/review"
	"github.com/georgejieh/open-trestle/internal/scm"
	"github.com/georgejieh/open-trestle/runtimecatalog"
)

type localGitReviewFormat string

const (
	localGitReviewFormatJSON  localGitReviewFormat = "json"
	localGitReviewFormatSARIF localGitReviewFormat = "sarif"
)

type localGitReviewStatus string

const (
	localGitReviewStatusFindings     localGitReviewStatus = "findings"
	localGitReviewStatusInconclusive localGitReviewStatus = "inconclusive"
	localGitReviewStatusNoChange     localGitReviewStatus = "no_change"
	localGitReviewStatusPartial      localGitReviewStatus = "partial"
	localGitReviewStatusUnsupported  localGitReviewStatus = "unsupported"
)

type localGitReviewLimitsResult struct {
	MaxFiles        int   `json:"max_files"`
	MaxBytesPerFile int   `json:"max_bytes_per_file"`
	MaxTotalBytes   int64 `json:"max_total_bytes"`
	MaxFindings     int   `json:"max_findings"`
}

type localGitReviewFileResult struct {
	Path       string `json:"path"`
	Outcome    string `json:"outcome"`
	Reason     string `json:"reason"`
	HeadDigest string `json:"head_digest"`
	MatchCount int    `json:"match_count"`
}

type localGitReviewFindingResult struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Severity    string   `json:"severity"`
	Path        string   `json:"path"`
	StartLine   int      `json:"start_line"`
	EndLine     int      `json:"end_line"`
	EvidenceIDs []string `json:"evidence_ids"`
}

type localGitReviewEvidenceResult struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Digest    string `json:"digest"`
	Path      string `json:"path"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}

type localGitReviewResult struct {
	Contract                string                         `json:"contract"`
	SchemaVersion           int                            `json:"schema_version"`
	Status                  localGitReviewStatus           `json:"status"`
	ReviewExecutionIdentity string                         `json:"review_execution_identity"`
	ReviewPresent           bool                           `json:"review_present"`
	ReviewResultIdentity    string                         `json:"review_result_identity"`
	RuleVersion             string                         `json:"rule_version"`
	Limits                  localGitReviewLimitsResult     `json:"limits"`
	Change                  localGitChangeResult           `json:"change"`
	Files                   []localGitReviewFileResult     `json:"files"`
	Findings                []localGitReviewFindingResult  `json:"findings"`
	Evidence                []localGitReviewEvidenceResult `json:"evidence"`
}

func runLocalGitReview(args []string, stdout, stderr io.Writer) int {
	if localGitReviewHasFlag(args, "--server") {
		return runLocalGitReviewDaemon(args, stdout, stderr, openLocalGitRoot)
	}
	return runLocalGitReviewWithOpener(args, stdout, stderr, openLocalGitRoot)
}

func localGitReviewHasFlag(args []string, target string) bool {
	for index := 0; index < len(args); index += 2 {
		if args[index] == target {
			return true
		}
	}
	return false
}

func runLocalGitReviewDaemon(args []string, stdout, stderr io.Writer, opener localGitRootOpener) int {
	if len(args)%2 != 0 || localGitReviewHasFlag(args, "--format") {
		fmt.Fprintln(stderr, "local-git review: daemon mode requires flag-value pairs and emits a run receipt")
		writeLocalGitReviewUsage(stderr)
		return 2
	}
	extra := map[string]string{}
	changeArgs := make([]string, 0, len(args))
	for index := 0; index < len(args); index += 2 {
		name, value := args[index], args[index+1]
		switch name {
		case "--server", "--tenant", "--repository", "--run":
			if _, exists := extra[name]; exists || value == "" {
				fmt.Fprintln(stderr, "local-git review: invalid daemon option")
				return 2
			}
			extra[name] = value
		default:
			changeArgs = append(changeArgs, name, value)
		}
	}
	for _, name := range []string{"--server", "--tenant", "--repository", "--run"} {
		if extra[name] == "" {
			fmt.Fprintf(stderr, "local-git review: missing flag %q\n", name)
			return 2
		}
	}
	options, repository, baseRevision, headRevision, _, err := parseLocalGitReviewOptions(changeArgs)
	if err != nil {
		fmt.Fprintf(stderr, "local-git review: %v\n", err)
		writeLocalGitReviewUsage(stderr)
		return 2
	}
	handle, err := opener(options.objectsRoot)
	if err != nil || handle.root == nil || handle.close == nil {
		if handle.root != nil {
			_ = handle.root.Close()
		}
		fmt.Fprintln(stderr, "local-git review: local source is unavailable")
		return 1
	}
	_, baseErr := buildLocalGitInspectResult(handle.root, repository, baseRevision)
	_, headErr := buildLocalGitInspectResult(handle.root, repository, headRevision)
	closeErr := handle.close()
	if baseErr != nil || headErr != nil || closeErr != nil {
		fmt.Fprintln(stderr, "local-git review: local source validation failed")
		return 1
	}
	scope, err := audit.NewReviewScope(extra["--tenant"], extra["--repository"], extra["--run"])
	if err != nil {
		fmt.Fprintln(stderr, "local-git review: invalid review scope")
		return 2
	}
	intent, err := runtimecatalog.NewLocalDeterministicReviewIntent(scope, repository, baseRevision, headRevision, wallclock.Now())
	if err != nil {
		fmt.Fprintln(stderr, "local-git review: invalid review intent")
		return 2
	}
	credential := os.Getenv("OPEN_TRESTLE_API_TOKEN")
	apiClient, err := client.NewLocal(extra["--server"], credential, nil)
	if err != nil {
		fmt.Fprintln(stderr, "local-git review: invalid local daemon authority")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), remoteCommandTimeout)
	defer cancel()
	receipt, err := apiClient.SubmitLocalDeterministicReview(ctx, intent)
	if err != nil {
		fmt.Fprintln(stderr, "local-git review: daemon admission failed")
		return 1
	}
	return writeRemoteReceipt(receipt, stdout, stderr)
}

func runLocalGitReviewWithOpener(args []string, stdout, stderr io.Writer, opener localGitRootOpener) int {
	options, repository, baseRevision, headRevision, format, err := parseLocalGitReviewOptions(args)
	if err != nil {
		fmt.Fprintf(stderr, "local-git review: %v\n", err)
		writeLocalGitReviewUsage(stderr)
		return 2
	}
	handle, err := opener(options.objectsRoot)
	if err != nil {
		fmt.Fprintln(stderr, "open object root: unavailable")
		return 1
	}
	if handle.close == nil {
		if handle.root != nil {
			_ = handle.root.Close()
		}
		fmt.Fprintln(stderr, "open object root: invalid root handle")
		return 1
	}
	if handle.root == nil {
		closeErr := handle.close()
		fmt.Fprint(stderr, "open object root: invalid root handle")
		if closeErr != nil {
			fmt.Fprint(stderr, "; close object root: failed")
		}
		fmt.Fprintln(stderr)
		return 1
	}
	encoded, resultCode, reviewErr := buildLocalGitReviewResult(handle.root, repository, baseRevision, headRevision, format)
	closeErr := handle.close()
	if reviewErr != nil {
		fmt.Fprint(stderr, "review local Git: failed")
		if closeErr != nil {
			fmt.Fprint(stderr, "; close object root: failed")
		}
		fmt.Fprintln(stderr)
		return 1
	}
	if closeErr != nil {
		fmt.Fprintln(stderr, "close object root: failed")
		return 1
	}
	written, err := stdout.Write(encoded)
	if err == nil && written != len(encoded) {
		err = io.ErrShortWrite
	}
	if err != nil {
		fmt.Fprintln(stderr, "write result: failed")
		return 1
	}
	return resultCode
}

func parseLocalGitReviewOptions(args []string) (localGitChangeOptions, evidence.RepositoryIdentity, evidence.RevisionIdentity, evidence.RevisionIdentity, localGitReviewFormat, error) {
	format := localGitReviewFormatJSON
	changeArgs := make([]string, 0, len(args))
	formatSeen := false
	if len(args)%2 != 0 {
		return localGitChangeOptions{}, evidence.RepositoryIdentity{}, evidence.RevisionIdentity{}, evidence.RevisionIdentity{}, "", fmt.Errorf("flag-value pairs are required")
	}
	for index := 0; index < len(args); index += 2 {
		if args[index] != "--format" {
			changeArgs = append(changeArgs, args[index], args[index+1])
			continue
		}
		if formatSeen {
			return localGitChangeOptions{}, evidence.RepositoryIdentity{}, evidence.RevisionIdentity{}, evidence.RevisionIdentity{}, "", fmt.Errorf("duplicate flag")
		}
		formatSeen = true
		format = localGitReviewFormat(args[index+1])
		if format != localGitReviewFormatJSON && format != localGitReviewFormatSARIF {
			return localGitChangeOptions{}, evidence.RepositoryIdentity{}, evidence.RevisionIdentity{}, evidence.RevisionIdentity{}, "", fmt.Errorf("unsupported review format")
		}
	}
	options, repository, baseRevision, headRevision, err := parseLocalGitChangeOptions(changeArgs)
	if err != nil {
		return localGitChangeOptions{}, evidence.RepositoryIdentity{}, evidence.RevisionIdentity{}, evidence.RevisionIdentity{}, "", err
	}
	return options, repository, baseRevision, headRevision, format, nil
}

func buildLocalGitReviewResult(root *os.Root, repository evidence.RepositoryIdentity, baseRevision, headRevision evidence.RevisionIdentity, format localGitReviewFormat) ([]byte, int, error) {
	store, err := scm.NewLocalGitObjectStore(root, repository)
	if err != nil {
		return nil, 0, err
	}
	adapter, err := scm.NewLocalGitSourceAdapter(store)
	if err != nil {
		return nil, 0, err
	}
	baseRequest, err := evidence.NewRepositoryAcquisitionRequest(repository, baseRevision, adapter.Identity(), evidence.AcquisitionArtifactManifestAndContent, evidence.AcquisitionEffectReadOnly)
	if err != nil {
		return nil, 0, err
	}
	headRequest, err := evidence.NewRepositoryAcquisitionRequest(repository, headRevision, adapter.Identity(), evidence.AcquisitionArtifactManifestAndContent, evidence.AcquisitionEffectReadOnly)
	if err != nil {
		return nil, 0, err
	}
	limits := localGitReviewLimits()
	execution, err := scm.ExecuteLocalGitChangeWithDebugOutputReview(context.Background(), baseRequest, headRequest, adapter, limits)
	if err != nil {
		return nil, 0, err
	}
	result, resultCode, err := newLocalGitReviewResult(execution, limits)
	if err != nil {
		return nil, 0, err
	}
	encoded, err := encodeLocalGitReviewResult(result, format)
	if err != nil {
		return nil, 0, err
	}
	return append(encoded, '\n'), resultCode, nil
}

func encodeLocalGitReviewResult(result localGitReviewResult, format localGitReviewFormat) ([]byte, error) {
	var value any = result
	if format == localGitReviewFormatSARIF {
		sarif, err := buildLocalGitReviewSARIF(result)
		if err != nil {
			return nil, err
		}
		value = sarif
	} else if format != localGitReviewFormatJSON {
		return nil, fmt.Errorf("unsupported local Git review format")
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode local Git review result: %w", err)
	}
	return encoded, nil
}

func newLocalGitReviewResult(execution scm.LocalGitDebugOutputReviewExecution, limits review.DebugOutputChangeLimits) (localGitReviewResult, int, error) {
	if execution.Identity() == "" {
		return localGitReviewResult{}, 0, fmt.Errorf("local Git debug-output review execution is required")
	}
	changeResult, _, err := newLocalGitChangeResult(execution.ChangeExecution())
	if err != nil {
		return localGitReviewResult{}, 0, err
	}
	result := localGitReviewResult{
		Contract: "open-trestle/local-git-review-result", SchemaVersion: 2,
		ReviewExecutionIdentity: execution.Identity(), ReviewPresent: execution.HasReview(),
		Limits: localGitReviewLimitsResult{
			MaxFiles: limits.MaxFiles, MaxBytesPerFile: limits.MaxBytesPerFile,
			MaxTotalBytes: limits.MaxTotalBytes, MaxFindings: limits.MaxFindings,
		},
		Change:   changeResult,
		Files:    make([]localGitReviewFileResult, 0),
		Findings: make([]localGitReviewFindingResult, 0),
		Evidence: make([]localGitReviewEvidenceResult, 0),
	}
	if !execution.HasReview() {
		if execution.Result().Identity() != "" || execution.ChangeExecution().HasChange() {
			return localGitReviewResult{}, 0, fmt.Errorf("absent local Git review result is inconsistent")
		}
		if changeResult.Status == localGitChangeStatusNoChange {
			result.Status = localGitReviewStatusNoChange
		} else {
			result.Status = localGitReviewStatusUnsupported
		}
		return result, 3, nil
	}
	staticResult := execution.Result()
	if staticResult.Identity() == "" || staticResult.ChangeIdentity() != execution.ChangeExecution().Change().Identity() {
		return localGitReviewResult{}, 0, fmt.Errorf("local Git review result does not match change")
	}
	findings := staticResult.Findings()
	items := staticResult.EvidenceItems()
	files := staticResult.Files()
	if err := validateLocalGitReviewEvidence(findings, items); err != nil || len(files) != changeResult.SupportedFileCount {
		return localGitReviewResult{}, 0, fmt.Errorf("local Git review result counts do not agree")
	}
	result.ReviewResultIdentity = staticResult.Identity()
	result.RuleVersion = staticResult.RuleVersion()
	result.Files = make([]localGitReviewFileResult, len(files))
	for index, file := range files {
		result.Files[index] = localGitReviewFileResult{
			Path: file.Path(), Outcome: string(file.Outcome()), Reason: string(file.Reason()),
			HeadDigest: file.HeadDigest(), MatchCount: file.MatchCount(),
		}
	}
	result.Evidence = make([]localGitReviewEvidenceResult, len(items))
	for index, item := range items {
		sourceRange := item.SourceRange()
		result.Evidence[index] = localGitReviewEvidenceResult{
			ID: item.ID(), Kind: string(item.Kind()), Digest: item.Digest(), Path: sourceRange.Path(),
			StartLine: sourceRange.StartLine(), EndLine: sourceRange.EndLine(),
		}
	}
	result.Findings = make([]localGitReviewFindingResult, len(findings))
	for index, finding := range findings {
		sourceRange := finding.SourceRange()
		result.Findings[index] = localGitReviewFindingResult{
			ID: finding.ID(), Title: finding.Title(), Severity: string(finding.Severity()),
			Path: sourceRange.Path(), StartLine: sourceRange.StartLine(), EndLine: sourceRange.EndLine(),
			EvidenceIDs: finding.EvidenceIDs(),
		}
	}
	switch {
	case changeResult.UnsupportedFileCount > 0:
		result.Status = localGitReviewStatusPartial
		return result, 3, nil
	case len(findings) > 0:
		result.Status = localGitReviewStatusFindings
		return result, 0, nil
	default:
		result.Status = localGitReviewStatusInconclusive
		return result, 3, nil
	}
}

func validateLocalGitReviewEvidence(findings []review.Finding, items []evidence.EvidenceItem) error {
	if len(findings) != len(items) {
		return fmt.Errorf("finding and evidence counts differ")
	}
	findingIDs := make(map[string]struct{}, len(findings))
	evidenceIDs := make(map[string]struct{}, len(items))
	for index, finding := range findings {
		item := items[index]
		if _, exists := findingIDs[finding.ID()]; exists {
			return fmt.Errorf("duplicate finding identity")
		}
		if _, exists := evidenceIDs[item.ID()]; exists {
			return fmt.Errorf("duplicate evidence identity")
		}
		ids := finding.EvidenceIDs()
		if len(ids) != 1 || ids[0] != item.ID() || finding.SourceRange() != item.SourceRange() {
			return fmt.Errorf("finding and evidence binding differs")
		}
		findingIDs[finding.ID()] = struct{}{}
		evidenceIDs[item.ID()] = struct{}{}
	}
	return nil
}

func localGitReviewLimits() review.DebugOutputChangeLimits {
	return review.DebugOutputChangeLimits{
		MaxFiles: 64, MaxBytesPerFile: 1 << 20,
		MaxTotalBytes: 64 << 20, MaxFindings: 1024,
	}
}

func writeLocalGitReviewUsage(stderr io.Writer) {
	fmt.Fprintln(stderr, "usage: trestle local-git review --objects-root PATH --repository-authority AUTHORITY --repository-namespace SEGMENT[/SEGMENT...] --repository-name NAME --revision-algorithm sha1|sha256 --base-revision-digest FULL_LOWERCASE_HEX --head-revision-digest FULL_LOWERCASE_HEX [--format json|sarif]")
	fmt.Fprintln(stderr, "       trestle local-git review --objects-root PATH --repository-authority AUTHORITY --repository-namespace SEGMENT[/SEGMENT...] --repository-name NAME --revision-algorithm sha1|sha256 --base-revision-digest FULL_LOWERCASE_HEX --head-revision-digest FULL_LOWERCASE_HEX --tenant ID --repository ID --run ID --server LOOPBACK_URL")
}
