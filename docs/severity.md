# Severity

Every verified finding has one of four levels: critical, high, medium or low. This page says
what each level means, who sets it, when Open Trestle lowers it, and how a merged finding gets
its level. For what each level does to the listing, CI and the exit code, see
[severity levels](local-model-review.md#severity-levels).

## The levels

A level is judged by the impact of the defect and by how the defect is reached:

| Level | Meaning |
| --- | --- |
| `critical` | An exploitable security defect, data loss or corruption, or an outage, on a path that ordinary use reaches. |
| `high` | Wrong behaviour or a security weakness on a path that the change and the supplied sources show is reachable. |
| `medium` | Wrong behaviour on an uncommon or conditional path, or a defect whose impact is limited wherever it is reached. |
| `low` | A minor or cosmetic issue, such as unclear naming or a misleading comment, that changes no behaviour on any path. |

The finder, the checker and the discussion of a finding all receive this same text.

## Who sets the level

The finder proposes a level for each candidate. The checker, a different model, decides
whether the defect exists and sets the level itself by the rubric above. It gives a short
reason that ties the level to the evidence it cites, naming how the defect is reached and what
it harms, and says whether that evidence shows a path to impact.

The reported level is the checker's, bounded by the host as described below. The finder's level
is kept as the proposed level. The JSON result lists the proposed level and the checker's reason
under `finding_severity`. The terminal app and the web UI show the reason, and the proposed level
whenever it differs from the reported one.

## Host bounds

Open Trestle lowers the checker's level in these cases:

| Case | Highest level |
| --- | --- |
| The checker says its cited sources show no path to impact | `medium` |
| The finding is in a test file | `medium` |
| The finding is in a documentation file | `low` |
| The finding is in a generated or vendored file | `low` |

A file bound applies only where the file's name or place shows it is not hand-written
production code. Any other file keeps the checker's level.

- A test file is a Go file ending in `_test.go`, a JavaScript or TypeScript file with `.test.` or
  `.spec.` in its name, such as `app.test.ts`, or `conftest.py`. A directory never makes a test
  file, and no other name does: `tests/test_api.py`, `src/test/java/com/acme/PodTest.java` and
  `testdata/input.json` keep their level.
- A documentation file is a `.md`, `.mdx`, `.rst`, `.adoc` or `.txt` file under the top-level
  `docs` directory, or a file named `README`, `CHANGELOG`, `CHANGES`, `HISTORY`, `CONTRIBUTING`,
  `AUTHORS` or `NOTICE` in any case, with no extension or one of those extensions. A dependency
  manifest such as `docs/requirements.txt`, a pip `constraints*.txt` file and a file in a
  `requirements` directory are not documentation. A `.md` or `.txt` file elsewhere, such as
  `agentprofile/skills/review.md`, keeps its level.
- A generated file is a lock file, such as `package-lock.json` or `go.sum`, or has a name a code
  generator or minifier gives its output, such as `service.pb.go`, `api_pb2.py`,
  `zz_generated.deepcopy.go`, `app.min.js` or `model.g.dart`.
- A vendored file is in a `node_modules` directory, under `vendor` at the repository root, or is a
  Go file under any `vendor` directory, as Go vendors per module. Other directories, such as
  `third_party`, do not count.

The file bounds apply only to a finding whose category is known and is not `security`: a
security defect in a test, a document or a generated file keeps the checker's level. A finding
with no recorded category gets no file bound either, because it may be a security finding. When
findings merge into a security finding, each member's file bound is dropped before the merged
level is chosen. The bound for no path to impact applies to every finding.

The diagnostic set records the bound. A lowered finding keeps the checker's level in
`review_severity` and adds `severity_bound`, one of `no_impact_path`, `test_files`,
`documentation_files` and `generated_or_vendored_files`, and `reported_severity`, the bound's
level. When more than one case applies, the bound is the one that set the final level. Every
reader takes the reported level and the note from the set:

- the JSON result, on a review set finding as `severity_note` with `from`, `to` and `reason`;
- text, as a `severity note:` line, Markdown, as a `Severity:` line, and the terminal view, as a
  dim `Severity:` line after the fix;
- SARIF, from `trestle review` and `trestle runs status`, as the reported level with the
  `trestleSeverityNote` property;
- the [LSP](lsp.md) server, as the reported level's severity with a `Severity:` line in the
  message;
- the [brief](brief.md), the terminal app, the web UI and the [web console](web-console.md);
- [publication](publication-readiness-handler.md), whose minimum severity and order read the
  reported level. The readiness result records the bounds it applied in `severity_bounds`, and a
  stored readiness is checked again with exactly those bounds.

The note says from what, to what and why, for example `the host lowered the level from high to
medium: the finding is in a test file`. The reported level is the one that counts for listing,
rank, merging, CI, the exit code, the risk rating, and whether an
[ignore](review-state.md#ignoring-a-finding) still holds. A finding discussion sends the reported
level. On import, the host checks each recorded bound against `finding_severity` and the
finding's category, not against the file rules: a result written under other file rules
imports with the bounds it records. It refuses a file bound on a security finding or on one with
no category, `no_impact_path` where the checker showed a path to impact, and a level above
`medium` left standing where it showed none.

## Merged findings

When findings that describe one defect are [merged](local-model-review.md#duplicates), the merged
finding takes the highest reported level among them. A review set finding records which member
gave it in `level_from` (`member` and `finding_identity`), and carries that member's note when it
has one. A merge into a security finding bounds its members again as security, so the merged
level can be above every member's reported level. CI and the exit code of a single review read
the merged findings, as a review set does: a critical merged finding blocks and fails the
`findings` exit policy even when each member alone was lowered.

## Older reviews

Reviews recorded before this change have no `finding_severity`. They load and display as before,
at the level their diagnostic set records, with no reason and no note. A publication readiness
stored before this change has no `severity_bounds` and is checked again at the checker's levels.
A checker answer in an older format, without a reason, is also still read; its level stands
unless a file bound applies.

A retry can keep the diagnostic set an earlier attempt stored with other bounds or none, such as
one written before bounds were recorded or under other file rules. Publication then reads the
bounds that set holds. When the set records no bound but the checker's answer would give one,
the result records no `finding_severity`, the same shape as an older review, so it imports.
