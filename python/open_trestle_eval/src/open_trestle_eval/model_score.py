"""Scores a model-review corpus run bundle against the corpus labels.

Without an imported human adjudication every number is labelled
``labels_pending_human_review`` and the report is never release evidence: the
labels are fixture-author labels that no independent reviewer has adjudicated.

With one, only the cases the record confirms are scored, by the same rules,
and every number is labelled ``adjudicated_externally_asserted``. The record's
declarations are not authenticated, so this is never verified truth. Revised
and rejected cases are excluded and listed with their reasons.
"""

from __future__ import annotations

import argparse
import dataclasses
import hashlib
import json
import math
import os
import re
import sys
from pathlib import Path
from typing import Any, Sequence

from .model_adjudication import (
    PROVENANCE_STATUS,
    RECORD_CONTRACT,
    AdjudicationError,
    HumanAdjudication,
    import_adjudication,
    read_record,
)
from .model_corpus import (
    CATEGORIES,
    LABEL_STATUS,
    Corpus,
    CorpusCase,
    CorpusError,
    decode_json,
    default_corpus_root,
    load_corpus,
    plan_revisions,
)
from .model_runs import BUNDLE_CONTRACT, MAX_STDOUT_BYTES, read_token_usage
from .platform_guard import require_supported_platform

SCORER = "open_trestle_eval.model_score/1"
SCORE_CONTRACT = "open-trestle/model-corpus-score"
ADJUDICATED_SCORE_CONTRACT = "open-trestle/model-corpus-adjudicated-score"
ADJUDICATED_LABEL_STATUS = "adjudicated_externally_asserted"
RESULT_CONTRACT = "open-trestle/local-git-model-review-result"
DIAGNOSTIC_CONTRACT = "open-trestle/review-diagnostic-set"
RESULT_VERSIONS = (1, 3, 4, 5, 6)
# Result schema version 6 is the first to report token_usage.
TOKEN_RESULT_VERSION = 6
TOKEN_COUNTS = ("input_tokens", "output_tokens", "cached_input_tokens")
DIAGNOSTIC_VERSIONS = (5, 8, 9)
# Diagnostic set version 9 is the first to carry each finding's review severity.
REVIEW_SEVERITY_VERSION = 9
COMPLETED_STATUSES = ("findings", "no_candidates", "incomplete")
STATUSES = (*COMPLETED_STATUSES, "refused", "canceled", "failed")
SEVERITIES = ("error", "warning", "information", "hint")
# The diagnostic severities each review severity may carry.
REVIEW_SEVERITIES = {"critical": ("error",), "high": ("error",), "medium": ("warning",), "low": ("information", "hint")}
# The review severity an earlier set's diagnostic severity shows.
DERIVED_REVIEW_SEVERITIES = {"error": "high", "warning": "medium", "information": "low", "hint": "low"}
SEVERITY_RANKS = {"low": 0, "medium": 1, "high": 2, "critical": 3}
# The level a host bound reports a finding at (diagnostic set version 9).
BOUND_CEILINGS = {"no_impact_path": "medium", "test_files": "medium", "documentation_files": "low", "generated_or_vendored_files": "low"}
LIMITATIONS = (
    "labels_pending_human_review",
    "location_and_category_matching_not_claim_semantics",
    "not_completed_and_unreadable_runs_excluded_from_rates",
    "result_identities_not_reverified",
    "small_synthetic_corpus",
    "token_counts_provider_reported",
)
ADJUDICATED_LIMITATIONS = (
    "human_review_externally_asserted",
    "location_and_category_matching_not_claim_semantics",
    "not_completed_and_unreadable_runs_excluded_from_rates",
    "result_identities_not_reverified",
    "small_synthetic_corpus",
    "token_counts_provider_reported",
)
_MATCHING = {
    "rule": "same_path_same_side_overlapping_lines_compatible_category",
    "uncategorized_findings": "matched_on_location_only",
    "assignment": "maximum_one_to_one",
}
_DIGEST = re.compile(r"^[0-9a-f]{64}$")
_RUN_PATH = re.compile(r"^runs/[a-z][a-z0-9_]{0,63}/run-[0-9]{1,2}\.stdout$")


class ScoreError(ValueError):
    """Reports a bundle that cannot be scored without echoing its content."""


@dataclasses.dataclass(frozen=True)
class ObservedFinding:
    identity: str
    path: str
    side: str
    start_line: int
    end_line: int
    category: str | None
    severity: str


@dataclasses.dataclass(frozen=True)
class Review:
    completion: str
    status: str | None
    outcome: str | None
    coverage: dict[str, int] | None
    findings: tuple[ObservedFinding, ...]
    usage_known: bool | None
    actual_cost_micro_usd: int | None
    token_usage: dict[str, Any] | None


_UNREADABLE = Review("unreadable", None, None, None, (), None, None, None)


def _int(value: Any, minimum: int = 0) -> int:
    if type(value) is not int or value < minimum:
        raise ScoreError("invalid integer")
    return value


def read_review(stdout: bytes) -> Review:
    """Extracts the verified findings and coverage from one captured result.

    The result's sealed identities are not recomputed here; feed a capture to
    ``trestle evaluate model-result`` when byte-level provenance matters.
    """
    if len(stdout) > MAX_STDOUT_BYTES or not stdout.endswith(b"\n") or b"\n" in stdout[:-1]:
        return _UNREADABLE
    try:
        value = json.loads(stdout.decode("utf-8"))
    except (UnicodeDecodeError, ValueError, RecursionError):
        return _UNREADABLE
    if not isinstance(value, dict) or value.get("contract") != RESULT_CONTRACT or value.get("schema_version") not in RESULT_VERSIONS or type(value.get("schema_version")) is not int:
        return _UNREADABLE
    status = value.get("status")
    if status not in STATUSES:
        return _UNREADABLE
    usage_known = value.get("usage_known") if type(value.get("usage_known")) is bool else None
    cost = value.get("actual_cost_micro_usd") if type(value.get("actual_cost_micro_usd")) is int and value["actual_cost_micro_usd"] >= 0 else None
    # Only version 6 reports token usage, and it always does; anything else is
    # not a result trestle writes.
    token_usage = read_token_usage(value.get("token_usage"))
    if (value["schema_version"] >= TOKEN_RESULT_VERSION) != ("token_usage" in value) or "token_usage" in value and token_usage is None:
        return _UNREADABLE
    diagnostics = value.get("diagnostics")
    if status not in COMPLETED_STATUSES or diagnostics is None:
        return Review("not_completed", status, None, None, (), usage_known, cost, token_usage)
    try:
        if not isinstance(diagnostics, dict) or diagnostics.get("contract") != DIAGNOSTIC_CONTRACT or diagnostics.get("schema_version") not in DIAGNOSTIC_VERSIONS:
            raise ScoreError("unsupported diagnostic set")
        raw_coverage = diagnostics["coverage"]
        coverage = {key: _int(raw_coverage[key]) for key in ("candidate_count", "verified_count", "rejected_count", "inconclusive_count")}
        categories: dict[str, str] = {}
        guidance = value.get("finding_guidance", [])
        if not isinstance(guidance, list):
            raise ScoreError("invalid finding guidance")
        for entry in guidance:
            if not isinstance(entry, dict) or entry.get("category") not in CATEGORIES or not isinstance(entry.get("finding_identity"), str):
                raise ScoreError("invalid finding guidance")
            categories[entry["finding_identity"]] = entry["category"]
        # finding_severity holds the finder's proposed level and the checker's
        # reason; the reported level is on the diagnostic finding.
        severities = value.get("finding_severity", [])
        if not isinstance(severities, list) or not all(isinstance(entry, dict) and isinstance(entry.get("finding_identity"), str) for entry in severities):
            raise ScoreError("invalid finding severity")
        leveled = diagnostics["schema_version"] == REVIEW_SEVERITY_VERSION
        findings = []
        for raw in diagnostics["findings"]:
            side = raw.get("side", "head")
            path = raw["path"]
            start, end = _int(raw["start_line"], 1), _int(raw["end_line"], 1)
            level = raw.get("review_severity")
            bound = raw.get("severity_bound")
            bounded = "severity_bound" in raw or "reported_severity" in raw
            if (
                side not in ("head", "base")
                or not isinstance(path, str)
                or not path
                or end < start
                or raw.get("severity") not in SEVERITIES
                or leveled != ("review_severity" in raw)
                or (leveled and (not isinstance(level, str) or raw["severity"] not in REVIEW_SEVERITIES.get(level, ())))
                or (bounded and (not leveled or not isinstance(bound, str) or bound not in BOUND_CEILINGS or raw.get("reported_severity") != BOUND_CEILINGS[bound] or SEVERITY_RANKS[level] <= SEVERITY_RANKS[raw["reported_severity"]]))
                or not isinstance(raw.get("identity"), str)
                or not _DIGEST.match(raw["identity"])
                or not isinstance(raw.get("source_identity"), str)
            ):
                raise ScoreError("invalid diagnostic finding")
            # The level a host bound lowered the finding to, else the review
            # severity the set records, else the one its diagnostic severity
            # derives.
            findings.append(
                ObservedFinding(
                    raw["identity"],
                    path,
                    side,
                    start,
                    end,
                    categories.get(raw["source_identity"]),
                    raw["reported_severity"] if bounded else level if leveled else DERIVED_REVIEW_SEVERITIES[raw["severity"]],
                )
            )
        # Version 9 is written only for a set with findings.
        if leveled and not findings:
            raise ScoreError("version 9 set without findings")
        if coverage["verified_count"] != len(findings) or (status == "findings") != bool(findings):
            raise ScoreError("result status and findings disagree")
        if coverage["verified_count"] + coverage["rejected_count"] + coverage["inconclusive_count"] != coverage["candidate_count"]:
            raise ScoreError("coverage counts disagree")
    except (ScoreError, KeyError, TypeError, AttributeError):
        return _UNREADABLE
    if findings:
        outcome = "findings"
    elif coverage["inconclusive_count"] > 0:
        outcome = "abstention"
    else:
        outcome = "no_finding"
    return Review("completed", status, outcome, coverage, tuple(findings), usage_known, cost, token_usage)


def _maximum_matching(edges: list[list[int]]) -> dict[int, int]:
    """Returns expected -> observed for a maximum one-to-one assignment."""
    owner: dict[int, int] = {}

    def assign(expected: int, seen: set[int]) -> bool:
        for observed in edges[expected]:
            if observed in seen:
                continue
            seen.add(observed)
            if observed not in owner or assign(owner[observed], seen):
                owner[observed] = expected
                return True
        return False

    for expected in range(len(edges)):
        assign(expected, set())
    return {expected: observed for observed, expected in owner.items()}


def _located(finding: ObservedFinding, locations: Sequence[Any]) -> bool:
    return any(location.overlaps(finding.path, finding.side, finding.start_line, finding.end_line) for location in locations)


def match_run(case: CorpusCase, review: Review) -> dict[str, Any]:
    """Matches one completed run's verified findings to the case labels."""
    observed = review.findings
    edges = [
        [
            index
            for index, finding in enumerate(observed)
            if _located(finding, expected.locations) and (finding.category is None or finding.category in expected.categories)
        ]
        for expected in case.expected_findings
    ]
    assignment = _maximum_matching(edges)
    matched_observed = set(assignment.values())
    matches = []
    for expected_index, observed_index in sorted(assignment.items()):
        expected, finding = case.expected_findings[expected_index], observed[observed_index]
        matches.append({
            "expected_id": expected.id,
            "finding_identity": finding.identity,
            "category_checked": finding.category is not None,
            "severity_hint": expected.severity_hint,
            "observed_severity": finding.severity,
        })
    false_positives = []
    for index, finding in enumerate(observed):
        if index in matched_observed:
            continue
        trap = next((trap.id for trap in case.traps if _located(finding, trap.locations)), None)
        if any(index in edge for edge in edges):
            kind = "duplicate"
        elif trap is not None:
            kind = "near_miss"
        elif any(_located(finding, expected.locations) for expected in case.expected_findings):
            kind = "category_mismatch"
        else:
            kind = "other"
        false_positives.append({
            "finding_identity": finding.identity,
            "path": finding.path,
            "side": finding.side,
            "start_line": finding.start_line,
            "end_line": finding.end_line,
            "category": finding.category,
            "severity": finding.severity,
            "class": kind,
            "trap_id": trap,
        })
    false_negatives = [expected.id for index, expected in enumerate(case.expected_findings) if index not in assignment]
    return {"matches": matches, "false_positives": false_positives, "false_negatives": false_negatives}


def _ratio(label_status: str, numerator: int, denominator: int) -> dict[str, Any]:
    return {"label_status": label_status, "numerator": numerator, "denominator": denominator}


def _spread(label_status: str, values: Sequence[int], unknown: int | None = None) -> dict[str, Any]:
    summary: dict[str, Any] = {
        "label_status": label_status,
        "sample_count": len(values),
        "mean": round(sum(values) / len(values), 3) if values else None,
        "minimum": min(values) if values else None,
        "maximum": max(values) if values else None,
        "sample_standard_deviation": None,
    }
    if len(values) >= 2:
        mean = sum(values) / len(values)
        summary["sample_standard_deviation"] = round(math.sqrt(sum((value - mean) ** 2 for value in values) / (len(values) - 1)), 3)
    if unknown is not None:
        summary["unknown_count"] = unknown
    return summary


class _Tally:
    def __init__(self, label_status: str) -> None:
        self.label_status = label_status
        self.runs = {"total": 0, "completed": 0, "not_completed": 0, "unreadable": 0}
        self.counts = dict.fromkeys(
            ("true_positive", "false_positive", "false_negative", "near_miss_false_positive", "duplicate_false_positive", "category_mismatch_false_positive", "category_unchecked_true_positive"),
            0,
        )
        self.outcomes = {"findings": 0, "no_finding": 0, "abstention": 0}
        self.agreement = [0, 0]
        self.severity = {"exact": 0, "within": 0, "compared": 0, "skipped": 0}
        self.clean_runs = [0, 0]
        self.near_miss_runs = [0, 0]
        self.abstention = {"correct": 0, "overclaimed": 0, "silent": 0, "total": 0}
        self.latency: list[int] = []
        self.cost: list[int] = []
        self.cost_unknown = 0
        self.tokens: dict[str, list[int]] = {key: [] for key in TOKEN_COUNTS}
        self.tokens_unknown = 0

    def add(self, case: CorpusCase, review: Review, matched: dict[str, Any] | None, latency_ns: int) -> None:
        self.runs["total"] += 1
        self.runs[review.completion] += 1
        if review.completion != "completed" or matched is None:
            return
        positives = matched["false_positives"]
        self.counts["true_positive"] += len(matched["matches"])
        self.counts["false_positive"] += len(positives)
        self.counts["false_negative"] += len(matched["false_negatives"])
        for key, kind in (("near_miss_false_positive", "near_miss"), ("duplicate_false_positive", "duplicate"), ("category_mismatch_false_positive", "category_mismatch")):
            self.counts[key] += sum(item["class"] == kind for item in positives)
        self.counts["category_unchecked_true_positive"] += sum(not item["category_checked"] for item in matched["matches"])
        for item in matched["matches"]:
            if item["severity_hint"] is None:
                self.severity["skipped"] += 1
                continue
            gap = abs(SEVERITY_RANKS[item["severity_hint"]] - SEVERITY_RANKS[item["observed_severity"]])
            self.severity["compared"] += 1
            self.severity["exact"] += gap == 0
            self.severity["within"] += gap <= 1
        self.outcomes[review.outcome] += 1
        self.agreement[0] += review.outcome == case.expected_outcome
        self.agreement[1] += 1
        if case.expected_outcome == "no_finding":
            self.clean_runs[0] += bool(positives)
            self.clean_runs[1] += 1
        if case.kind == "near_miss":
            self.near_miss_runs[0] += any(item["class"] == "near_miss" for item in positives)
            self.near_miss_runs[1] += 1
        if case.expected_outcome == "abstention":
            self.abstention["total"] += 1
            key = {"abstention": "correct", "findings": "overclaimed", "no_finding": "silent"}[review.outcome]
            self.abstention[key] += 1
        self.latency.append(latency_ns)
        if review.usage_known and review.actual_cost_micro_usd is not None:
            self.cost.append(review.actual_cost_micro_usd)
        else:
            self.cost_unknown += 1
        if review.token_usage is not None and review.token_usage["known"]:
            for key in TOKEN_COUNTS:
                self.tokens[key].append(review.token_usage[key])
        else:
            self.tokens_unknown += 1

    def report(self) -> dict[str, Any]:
        status = self.label_status
        tp, fp, fn = self.counts["true_positive"], self.counts["false_positive"], self.counts["false_negative"]
        return {
            "runs": {"label_status": status, **self.runs},
            "counts": {"label_status": status, **self.counts},
            "observed_outcomes": {"label_status": status, **self.outcomes},
            "precision": _ratio(status, tp, tp + fp),
            "recall": _ratio(status, tp, tp + fn),
            "false_positive_rate": _ratio(status, *self.clean_runs),
            "near_miss_false_positive_rate": _ratio(status, *self.near_miss_runs),
            "outcome_agreement": _ratio(status, *self.agreement),
            "severity_agreement": {
                "label_status": status,
                "exact": _ratio(status, self.severity["exact"], self.severity["compared"]),
                "within_one_level": _ratio(status, self.severity["within"], self.severity["compared"]),
                "skipped_without_label_severity": self.severity["skipped"],
            },
            "abstention": {
                "label_status": status,
                "correct": self.abstention["correct"],
                "overclaimed": self.abstention["overclaimed"],
                "silent": self.abstention["silent"],
                "correctness": _ratio(status, self.abstention["correct"], self.abstention["total"]),
            },
            "latency_ns": _spread(status, self.latency),
            "cost_micro_usd": _spread(status, self.cost, self.cost_unknown),
            "tokens": {"label_status": status, **{key: _spread(status, self.tokens[key], self.tokens_unknown) for key in TOKEN_COUNTS}},
        }


def _strict_file(bundle_dir: Path, relative: Any, digest: Any, size: Any) -> bytes:
    if not isinstance(relative, str) or not _RUN_PATH.match(relative) or not isinstance(digest, str) or not _DIGEST.match(digest) or type(size) is not int:
        raise ScoreError("invalid run file descriptor")
    path = bundle_dir / relative
    if path.is_symlink() or not path.is_file() or path.stat().st_size != size or size > MAX_STDOUT_BYTES:
        raise ScoreError("run output file is missing or changed")
    data = path.read_bytes()
    if hashlib.sha256(data).hexdigest() != digest:
        raise ScoreError("run output file does not match its pin")
    return data


def _binds(adjudication: HumanAdjudication, corpus: Corpus) -> bool:
    return (
        adjudication.corpus_identity == corpus.identity
        and adjudication.manifest_sha256 == corpus.manifest_sha256
        and [(item.case_id, item.labels_sha256) for item in adjudication.decisions] == [(case.id, case.labels_sha256) for case in corpus.cases]
    )


def score_bundle(corpus: Corpus, bundle_dir: Path, adjudication: HumanAdjudication | None = None) -> dict[str, Any]:
    """Scores every recorded run of a bundle captured from this exact corpus.

    With an imported adjudication, which must bind this exact corpus, only
    confirmed cases are scored; every run is still checked against its pin.
    The bundle is checked against the same corpus and label digests, so a
    bundle whose digests differ from the record's is refused, never scored.
    """
    if adjudication is not None and not _binds(adjudication, corpus):
        raise ScoreError("the adjudication record does not bind this corpus")
    label_status = LABEL_STATUS if adjudication is None else ADJUDICATED_LABEL_STATUS
    bundle_dir = Path(bundle_dir)
    index_path = bundle_dir / "bundle.json"
    if index_path.is_symlink() or not index_path.is_file():
        raise ScoreError("bundle.json is missing")
    index_bytes = index_path.read_bytes()
    try:
        bundle = decode_json(index_bytes, 4 * 1024 * 1024)
    except CorpusError as error:
        raise ScoreError("bundle.json is not valid JSON") from error
    if not isinstance(bundle, dict) or bundle.get("contract") != BUNDLE_CONTRACT or bundle.get("schema_version") != 1 or type(bundle.get("schema_version")) is not int:
        raise ScoreError("not a model corpus run bundle")
    if bundle.get("corpus_identity") != corpus.identity or bundle.get("manifest_sha256") != corpus.manifest_sha256:
        raise ScoreError("bundle was captured from a different corpus")
    if bundle.get("completion") not in ("in_progress", "complete", "interrupted", "failed") or not isinstance(bundle.get("cases"), list):
        raise ScoreError("invalid bundle completion or case list")
    by_id = {case.id: case for case in corpus.cases}
    aggregate = _Tally(label_status)
    cases = []
    seen = set()
    unscored_runs: dict[str, int] = {}
    for item in bundle["cases"]:
        if not isinstance(item, dict) or item.get("case_id") not in by_id or item["case_id"] in seen:
            raise ScoreError("bundle names an unknown or repeated case")
        case = by_id[item["case_id"]]
        seen.add(case.id)
        base, head, _ = plan_revisions(case)
        if item.get("labels_sha256") != case.labels_sha256 or item.get("base_revision") != base or item.get("head_revision") != head:
            raise ScoreError("bundle case does not match the corpus labels or revisions")
        runs = item.get("runs")
        if not isinstance(runs, list):
            raise ScoreError("invalid run list")
        scored = adjudication is None or not adjudication.for_case(case.id).excluded
        tally = _Tally(label_status)
        details = []
        for position, run in enumerate(runs, start=1):
            if not isinstance(run, dict) or run.get("run_index") != position or not isinstance(run.get("stdout"), dict):
                raise ScoreError("run indexes are not sequential")
            stdout = _strict_file(bundle_dir, run["stdout"].get("path"), run["stdout"].get("sha256"), run["stdout"].get("bytes"))
            latency_ns = _int(run.get("latency_ns"))
            review = read_review(stdout)
            # The token numbers come from the pinned result, and the copy the
            # driver recorded must agree with them; an unreadable result is
            # not scored, so its copy is not compared.
            recorded = run.get("result")
            if review.completion != "unreadable" and (not isinstance(recorded, dict) or recorded.get("token_usage") != review.token_usage):
                raise ScoreError("the run's recorded token usage does not match its result")
            if not scored:
                continue
            matched = match_run(case, review) if review.completion == "completed" else None
            tally.add(case, review, matched, latency_ns)
            aggregate.add(case, review, matched, latency_ns)
            details.append({
                "run_index": position,
                "completion": review.completion,
                "status": review.status,
                "observed_outcome": review.outcome,
                "outcome_matches_expected": None if review.outcome is None else review.outcome == case.expected_outcome,
                "coverage": review.coverage,
                "latency_ns": latency_ns,
                "usage_known": review.usage_known,
                "actual_cost_micro_usd": review.actual_cost_micro_usd,
                "token_usage": review.token_usage,
                "matches": matched["matches"] if matched else [],
                "false_positives": matched["false_positives"] if matched else [],
                "false_negatives": matched["false_negatives"] if matched else [],
            })
        if not scored:
            unscored_runs[case.id] = len(runs)
            continue
        cases.append({
            "case_id": case.id,
            "case_kind": case.kind,
            "expected_outcome": case.expected_outcome,
            "labels_sha256": case.labels_sha256,
            "metrics": tally.report(),
            "runs": details,
        })
    if not seen:
        raise ScoreError("bundle records no case")
    if adjudication is None:
        return {
            "contract": SCORE_CONTRACT,
            "schema_version": 1,
            "review_state": "pending",
            "label_status": LABEL_STATUS,
            "release_evidence_eligible": False,
            "golden_status": "prohibited_pending_human_review",
            "scorer": SCORER,
            "corpus_identity": corpus.identity,
            "manifest_sha256": corpus.manifest_sha256,
            "bundle_sha256": hashlib.sha256(index_bytes).hexdigest(),
            "bundle_completion": bundle["completion"],
            "matching": dict(_MATCHING),
            "limitations": list(LIMITATIONS),
            "aggregate": aggregate.report(),
            "cases": cases,
        }
    excluded = adjudication.excluded
    blockers = []
    if excluded:
        blockers.append("cases_excluded_by_review")
    if seen != set(by_id):
        blockers.append("bundle_omits_cases")
    if bundle["completion"] != "complete":
        blockers.append("bundle_not_complete")
    return {
        "contract": ADJUDICATED_SCORE_CONTRACT,
        "schema_version": 1,
        "label_status": ADJUDICATED_LABEL_STATUS,
        "provenance_status": PROVENANCE_STATUS,
        "acceptance_status": "not_decided",
        "release_evidence_eligible": not blockers,
        "release_evidence_blockers": blockers,
        "scorer": SCORER,
        "corpus_identity": corpus.identity,
        "manifest_sha256": corpus.manifest_sha256,
        "bundle_sha256": hashlib.sha256(index_bytes).hexdigest(),
        "bundle_completion": bundle["completion"],
        "adjudication": {
            "contract": RECORD_CONTRACT,
            "schema_version": 1,
            "record_sha256": adjudication.record_sha256,
            "case_count": len(adjudication.decisions),
            "confirmed_count": len(adjudication.decisions) - len(excluded),
            "excluded_count": len(excluded),
        },
        "matching": dict(_MATCHING),
        "limitations": list(ADJUDICATED_LIMITATIONS),
        "aggregate": aggregate.report(),
        "cases": cases,
        "excluded_cases": [
            {
                "case_id": item.case_id,
                "case_kind": by_id[item.case_id].kind,
                "labels_sha256": item.labels_sha256,
                "decision": item.decision,
                "reason": item.reason,
                "runs_not_scored": unscored_runs.get(item.case_id, 0),
            }
            for item in excluded
        ],
    }


def encode_score(value: dict[str, Any]) -> bytes:
    return (json.dumps(value, indent=2, ensure_ascii=True) + "\n").encode("ascii")


def main(arguments: Sequence[str] | None = None) -> int:
    require_supported_platform()
    parser = argparse.ArgumentParser(
        description="Score a model-review corpus run bundle against the pending labels, or against the labels an imported human adjudication confirms."
    )
    parser.add_argument("--bundle", type=Path, required=True, help="bundle directory written by open_trestle_eval.model_runs")
    parser.add_argument("--corpus", type=Path, default=None)
    parser.add_argument("--output", type=Path, default=None, help="new file for the report; stdout when absent")
    parser.add_argument("--adjudication", type=Path, default=None, help="human-authored model-corpus adjudication record")
    parser.add_argument("--adjudication-sha256", default=None, help="SHA-256 of the record's exact bytes, from the reviewer's handoff")
    args = parser.parse_args(arguments)
    if (args.adjudication is None) != (args.adjudication_sha256 is None):
        parser.error("--adjudication and --adjudication-sha256 must be given together")
    try:
        corpus = load_corpus(args.corpus or default_corpus_root())
        adjudication = None
        if args.adjudication is not None:
            adjudication = import_adjudication(corpus, read_record(args.adjudication), args.adjudication_sha256)
        report = score_bundle(corpus, args.bundle, adjudication)
        encoded = encode_score(report)
        if args.output is None:
            sys.stdout.buffer.write(encoded)
        else:
            descriptor = os.open(args.output, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
            with os.fdopen(descriptor, "wb") as stream:
                stream.write(encoded)
    except (OSError, CorpusError, ScoreError, AdjudicationError) as error:
        print(f"model score: {error}", file=sys.stderr)
        return 1
    if adjudication is None:
        print(f"pending score written ({LABEL_STATUS}; not release evidence)", file=sys.stderr)
    else:
        eligible = "true" if report["release_evidence_eligible"] else "false"
        print(
            f"adjudicated score written ({ADJUDICATED_LABEL_STATUS}; release_evidence_eligible={eligible}; acceptance not decided)",
            file=sys.stderr,
        )
    return 4


if __name__ == "__main__":
    raise SystemExit(main())
