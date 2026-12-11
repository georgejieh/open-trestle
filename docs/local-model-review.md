# Local model review

`yu local-git model-review` asks language models to review the change between two commits that you name. Developers and CI jobs run it directly, and `yu review` runs it for you after `yu init`.

The command is an explicit request for model calls. It does not publish a forge review, create a required check or change `local-git review`.

For private source, prefer a local model or a provider whose retention terms you have checked (see [why](rationale.md#local-models-and-zero-data-retention-providers-are-recommended)). With `--egress policy-approved`, the command can send sanitized, scanned source to an approved remote route (see [Authority and egress](#authority-and-egress) and [remote model review](remote-model-review.md)).

```text
yu local-git model-review \
  --objects-root /approved/repository/.git/objects \
  --repository-authority example.test \
  --repository-namespace team \
  --repository-name repository \
  --revision-algorithm sha1 \
  --base-revision-digest FULL_LOWERCASE_BASE_COMMIT_DIGEST \
  --head-revision-digest FULL_LOWERCASE_HEAD_COMMIT_DIGEST \
  --tenant TENANT --repository REPOSITORY \
  --route-inventory /protected/routes.json \
  --runtime-policy /protected/policy.json \
  --egress local-only --timeout 5m \
  --object-store loose-and-pack-index-v1 --format json
```

Write each flag and its value as two separate words. The command refuses repeated flags, the `--flag=value` form, missing values, unknown flags and equal revisions. It has no flags to publish, resume, keep state or name an existing run.

| Flag | Meaning |
| --- | --- |
| `--objects-root`, `--revision-algorithm`, `--base-revision-digest`, `--head-revision-digest` | Select the two commits from a Git objects folder, by full lowercase SHA-1 or SHA-256 digest. |
| `--checkout`, `--base`, `--head` | Select the two commits from an ordinary checkout (see [Ordinary checkout source selection](#ordinary-checkout-source-selection)). Do not combine with the flags above or `--object-store`. |
| `--repository-authority`, `--repository-namespace`, `--repository-name` | Labels for the repository. They authenticate nothing and trigger no request. |
| `--tenant`, `--repository` | The scope labels that your operator approved. |
| `--route-inventory`, `--runtime-policy` | The protected configuration files (see [Authority and egress](#authority-and-egress)). |
| `--egress` | `local-only` or `policy-approved`. |
| `--timeout` | From one second to 15 minutes. |
| `--object-store` | `loose-only` (the default) or `loose-and-pack-index-v1` (see [Object store profile](#object-store-profile)). |
| `--format` | `json` (the default), `text`, `sarif` or `markdown`. |
| `--strictness serious\|standard\|all` | Which findings text and Markdown list. `--all` is the same as `--strictness all`, and another level beside it is a usage error. |
| `--all`, `--verbose` | Flags without a value. `--all` lists every finding in text and Markdown. `--verbose` adds the limitations and, for a review set, the selection trace to the text output. |
| `--exit-code-policy` | `default`, `findings`, `strict` or `always-zero` (see [Exit-code policy](#exit-code-policy)). |
| `--profile`, `--specialists`, `--max-specialists` | Specialist reviewers (see [Specialist profile](#specialist-profile-opt-in) and [Specialist review set](#specialist-review-set-opt-in)). |
| `--investigation-policy` | Bounded snapshot tools for the generation model (see [Snapshot investigation](#snapshot-investigation-opt-in)). |
| `--retained-memory-input` | Operator advice from an earlier review (see [Retained advisory input](#retained-advisory-input-opt-in)). |
| `--repository-checks` | A flag without a value. Runs the repository's own tests and linters in a sandbox before the review (see [repository checks](repository-checks.md)). Do not combine with `--investigation-policy`. |

## How a review works

1. You select two distinct commits, a base and a head. The command reads their objects and works out what changed. It reviews committed work only, not the index or the working tree.
2. Da Yu selects the changed source that it may send, sanitizes it and scans it for secrets. It sends the result to the generation route named by your route inventory and runtime policy, and that model proposes candidate findings.
3. A second model checks each candidate. The runtime policy must name this verification route separately from the generation route, and a model from a different family is recommended (see [why](rationale.md#the-checker-should-come-from-a-different-model-family)). Only a candidate that the verifier confirms becomes a verified finding.
4. The command prints one result and exits with a code that summarizes it.

### What the output tells you

The result is a single document on standard output. Read its `status`, `ci_disposition`, `run_status`, `limitations` and `diagnostics` fields together:

- A successful run means that the review finished, not that the repository is clear.
- Verified findings give `ci_disposition: blocked`, except in an [advisory](#advisory-results) run, which gives `inconclusive`.
- No candidates, incomplete evidence and an abstention all give `inconclusive`.
- A test regression proved by the [repository checks](repository-checks.md) gives `blocked`, whatever the models did (see [check regressions](#check-regressions)).
- Refusal and failure are separate terminal statuses.
- An empty finding list is not an approval, and the result carries `comprehensive_clearance: false`.

The JSON output is one receipt of type `da-yu/local-git-model-review-result`. Text and Markdown list the confirmed critical, high and medium findings and count the rest. When there are none of those, they list up to 10 lower-severity findings. `--strictness serious` lists only the critical, high and medium findings, with no fallback to lower ones. `--strictness all`, or `--all`, lists every finding. `--strictness standard` is the default. JSON and SARIF always carry all of them. The JSON is at most 256 KiB and the text at most 64 KiB (1 MiB and 256 KiB for a review set). If the output does not fit, the command fails instead of truncating findings.

### Exit codes

By default the command never exits with 0. It exits with 4 when the result is blocked, 3 when it is inconclusive (including only [advisory](#advisory-results) findings), 2 for incorrect usage, and 1 when the run failed or the output could not be written. [Exit codes](exit-codes.md#yu-review-and-yu-local-git-model-review) lists every case. If a CI step must pass when a completed review has no blocking findings, use the opt-in [exit-code policy](#exit-code-policy).

## Reviewing the latest change with `yu review`

After `yu init` (see [getting started](getting-started.md)), `yu review` runs this same command for you. It loads the saved setup and takes the route inventory, runtime policy, scope labels, egress and timeout from the saved review command. Only the two commits change, and it picks them again on every run:

- the head is `HEAD`;
- the base is the newest commit that `HEAD` shares with the default branch.

`--base REF` and `--head REF` pick the commits exactly. With `--head REF` alone, the base is the newest commit that REF shares with the default branch. A new setup saves `--format text` and, unless you set it up with `--specialists none`, `--specialists auto`.

The result goes to standard output in the saved format, or in the one you pass with `--format`. Everything else goes to standard error, including the commits, where the source is sent, and the spending and scanning messages. These flags pass through: `--directory`, `--timeout`, `--profile`, `--specialists`, `--max-specialists`, `--exit-code-policy`, `--all`, `--strictness`, `--verbose`, `--checks` and `--no-checks`.

The command sends nothing and exits with 3 when the repository has no setup, when there is no committed change to review, or when the setup's API key is missing (set it with `yu keys set NAME`). It exits with 4 when the saved setup cannot be loaded, and with 2 outside a Git checkout, with flags that the saved setup cannot combine, or when the setup belongs to another repository. `yu review PATH` reviews a local fixture file instead.

### The result on a terminal

When standard output is a terminal and the format is `text`, `yu review`
prints a short view instead of the text document. The view starts with the
verdict and the exit status. Then come the reviewers that ran, any reviewer that
did not finish with its hint, the check regressions, and the findings. Each
finding is numbered by rank and shows its [severity](#severity-levels) in color
(`critical` bold red, `high` red, `medium` amber, `low` dim), its location and
category, the reviewers that
confirmed it, the claim and the fix text. A short "Checked" line and the
reminder that the review is not a complete audit close the view. The verdict
appears once, at the top, and is not repeated on standard error.

```text
  ✗ 1 confirmed finding · CI blocked (exit 4)
    4 of 4 reviewers ran: general, bug_hunter, backend,
    drift_auditor

  1. high  Zero-valued caller now panics
     a.go:2-2 · correctness · confirmed by general,
     bug_hunter, backend, drift_auditor
     Consume passes zero to Changed after removal of the
     division guard.

  Checked:  secret scan clean · checker confirmed 4 of 4
            candidates · 1 changed function without a test
  Not a complete audit. Details: yu review --verbose
```

`--verbose` prints the full text document on a terminal too. When standard
output is not a terminal, and in the `json`, `sarif` and `markdown` formats,
the command prints the normal document, byte for byte, and the verdict line
stays on standard error.

### Progress

A review can take several minutes, so standard error shows what it is doing. On a terminal, one line names the current stage, with a spinner and the elapsed time, and is redrawn in place. When a stage ends, a line with its duration stays behind:

```text
✓ Repository checks · 38s
⠹ Checking findings · bug_hunter (2 of 4 reviewers) · 1m 12s
```

When a review reaches its last stage, the progress line is replaced by one closing line with the total time, `Review took 2m 14s.`, whether the result is findings, a refusal or a failure. A review that stops before its last stage prints no closing line.

The stages are indexing the repository, the repository checks, preparing the secret scanner (first use only), preparing the review, finding problems, checking findings, writing checks and running the model-written checks (both with `--model-checks`), and finishing. A request that is sent again after a failure or an unusable answer shows as `(retrying)`. In a specialist review, each line names the reviewer and its place, and reviewers that run at the same time share one line: `Reviewing · 2 of 4 reviewers done · 2m 03s`. The counts are the only measure of progress, with no percentage, because the time a model takes is not known. The repository checks run as one stage, without a count of tests.

When the locale is set and is not UTF-8, the spinner cycles through `|`, `/`, `-` and `\`, and a finished stage starts with `[ok]`. `NO_COLOR` removes the colors. When standard error is not a terminal (in CI or a pipe, for example) or `TERM` is `dumb`, each stage prints one plain line when it starts, with no control characters:

```text
Preparing the review
Finding problems
Checking findings
Finishing
Review took 2m 14s.
```

Stages that already print their own notice (indexing, checks and the scanner) print nothing more. The progress line is cleared before any other message and before the result, so standard output holds only the result, byte for byte, in every format. A line is cut to the terminal width, or to 60 columns when the width is not known.

## Ordinary checkout source selection

Instead of the object-root flag and the three revision flags, you can select two immutable commits from an ordinary local checkout:

```sh
yu local-git model-review \
  --checkout /path/to/repository \
  --base refs/heads/main --head HEAD \
  --repository-authority example.test \
  --repository-namespace team --repository-name repository \
  --tenant TENANT --repository REPOSITORY \
  --route-inventory /protected/routes.json \
  --runtime-policy /protected/policy.json \
  --egress local-only --timeout 5m --format text
```

`--base` and `--head` are both required. Each accepts `HEAD`, an exact full lowercase commit digest, or a full `refs/heads/...` or `refs/tags/...` name. There is no default base, and the command does not infer a merge base. It does not accept short branch names or revision expressions, and it does not review the index or a dirty worktree. An annotated tag must resolve to a commit. If both selections resolve to the same commit, the command refuses.

This form needs an installed Git that supports `--no-lazy-fetch`. Git resolves the shared object directory (including for linked worktrees), the object format and the selected commit IDs. The immutable reader then authenticates those exact objects with `loose-and-pack-index-v1`. A ref that changes after the selection does not change the commits that were already acquired.

Preparing the source runs no shell, fetch, checkout, filter, textconv, hook, credential helper or maintenance command. It clears inherited Git overrides and the global and system configuration. The same user still reads the repository configuration and its includes as ordinary metadata, so do not point the command at an untrusted checkout if those reads are not acceptable.

## Headless CI use

`yu ci --format=json|sarif PATH` reviews a local fixture file. It does not select an arbitrary checkout and does not call models. For a model-backed review of a checkout without a terminal, use the foreground command below. It needs no terminal prompt and creates no durable run.

Before you run it, prepare both commits in the checkout and set `BASE_COMMIT` and `HEAD_COMMIT` to two distinct full lowercase commit digests. Provision the protected route inventory, the runtime policy and any required credential references separately.

```sh
yu local-git model-review \
  --checkout /approved/repository \
  --base "$BASE_COMMIT" --head "$HEAD_COMMIT" \
  --repository-authority example.test \
  --repository-namespace team --repository-name repository \
  --tenant TENANT --repository REPOSITORY \
  --route-inventory /protected/routes.json \
  --runtime-policy /protected/policy.json \
  --egress local-only --timeout 5m --format json
```

Replace the example paths and labels with approved values. The CI runner needs a Git version that supports this form and permission to read the selected objects. The example uses `local-only`, which refuses remote routes.

Capture standard output as one JSON receipt, keep the process exit status, and read the result fields together as [What the output tells you](#what-the-output-tells-you) describes. The opt-in [exit-code policy](#exit-code-policy) can map a completed review to 0.

For a pull request, pin the commits with `github.event.pull_request.base.sha` and `head.sha`. See [GitHub pull-request review](github-pr-review.md) and the [example workflow](../examples/github-actions/README.md).

### SARIF output

`--format sarif` writes one newline-terminated SARIF 2.1.0 document that carries only verified findings:

| SARIF | Source |
| --- | --- |
| `ruleId` | `da-yu/<category>`, or `da-yu/uncategorized` |
| `level` | `error` for high and critical, `warning` for medium, `note` for low |
| `message.text` | `title: claim`, the text that the verifier checked |
| `locations[0].physicalLocation` | repository-relative path and start and end line |
| `fingerprints` | `daYuVerifiedFindingId/v1`, the run-specific finding identity |
| `partialFingerprints` | `daYuFindingFingerprint/v1` and `daYuContentHash/v1` (path, category, title and claim, plus `side=base` for a finding on a removed base line); from `yu review`, also `daYuFindingKey/v1`, the finding's [key](review-state.md#the-key) |
| `properties` | category, severity (`yuSeverity`, on the `level` scale), `yuReviewSeverity` (`critical`, `high`, `medium` or `low`; for a diagnostic set before version 9, the level the severity derives), verification independence, evidence IDs, `yuRank`, `yuPreExisting` and `yuUnprovenOrigin` (the last two only when true), and `yuFixGuidance` with `yuFixAuthority: unverified_model_guidance`, and `yuSeverityNote` (`from`, `to`, `reason`) when the host lowered the checker's level ([severity](severity.md#host-bounds)) |
| run `properties` | status, CI disposition, run status, failure, sorted limitations, counts, source coverage and omissions, `yuComprehensiveClearance: false`, and the [style advice](#style-recommendations) |

A group of findings that the review merged into one defect is one result, under the group's category and severity (a group with a security finding reports `da-yu/security`), the same as in the other formats. The other members' regions are `relatedLocations`, and the rule IDs that any member was reported under, when they differ from the result's own, are in `yuMergedRuleIds`. The result keeps the representative's identity and `daYuFindingFingerprint/v1`. When the group's category differs from the representative's own, `daYuContentHash/v1` and the rule change with it, so code scanning treats that result as a new alert. Findings that are not merged keep their results and identities unchanged.

Fix guidance is a result property, not a SARIF `fixes[]` entry, because it is prose that nothing applies. `daYuContentHash/v1` stays the same across pushes when the same path, category, title and claim recur, so code scanning can match an alert between runs. The model may word the same problem differently, so this matching is best effort. Identical input yields identical bytes.

A run that was refused, could not read the change, was canceled or failed still produces valid SARIF, with zero `results`, `executionSuccessful: false` and one `error` notification. A run that completed with no candidates or with coverage gaps has an empty result list, `executionSuccessful: true` and a `note` or `warning` notification.

[Check regressions](#check-regressions) name no source line, so they are not results. Each listed regression is an `error` notification, and the run property `yuCheckRegressions` carries the `check_regressions` object.

### Markdown output

`--format markdown` writes a pull request summary comment. It starts with a `## Da Yu review` heading, followed by `### Check regressions` when there are any, `### What was verified`, `### Changes`, `### Missing verification`, `### Confirmed findings` (a numbered list in rank order), `### Pre-existing findings` and the hidden count. A footer states that comprehensive clearance is false and that titles, claims and fix text are untrusted model output. For a review set, the comment also names the members that confirmed each finding.

Titles, claims, fix text, paths and declaration names are escaped, so they cannot open emphasis, a link, an image, a heading, a table cell or an HTML tag, mention anyone or become an autolink.

### Exit-code policy

By default the exit status is never 0 (see [Exit codes](#exit-codes)). A CI step that must pass on a completed review without blocking findings can opt in with `--exit-code-policy`. With `findings`, a successful run exits with 0 when no introduced merged finding is high or critical and there is no check regression. With `strict`, it does so only when the status is also `no_candidates`: nothing was proposed, or the checker rejected every proposal. With `always-zero`, the command exits with 0 whenever a valid result was written. The flag changes only the process exit status, and the output is identical under every policy. [Exit-code policy](exit-codes.md#exit-code-policy) gives the exact conditions and explains why `always-zero` needs the SARIF or JSON status beside it.

### Shallow and pull-request checkouts

Checkout mode reads only the objects of the two named commits. It does not fetch, and it does not deepen a shallow clone. When the command cannot resolve the selected base or head, the run is `incomplete`, no model is called, and standard error says why.

In a shallow checkout, the message names the missing revision and the commands to run. Either run `git fetch --no-tags --depth=N origin <sha>`, with N deep enough to reach the base, or, in GitHub Actions, use `actions/checkout` with `fetch-depth: 0`. A partial clone (`--filter=...`) can resolve the commits but still lack file contents. The run is then `incomplete`, and standard error suggests checking out again without a filter.

## Object store profile

The default profile, `loose-only`, reads only loose Git commit, tree and blob objects under the `objects` root that you supply.

`--object-store loose-and-pack-index-v1` opts in to a narrow subset of packed Git storage. It uses loose objects when they exist, and reads `.pack` files and version-2 `.idx` files from `objects/pack` only when a loose object is absent. The `--revision-algorithm` you select binds the packed reader to SHA-1 or SHA-256 object names.

The packed subset has these limits:

- The reader acquires commit, tree and blob objects. It refuses a selected tag and a delta chain that resolves to a tag.
- The bases of OFS_DELTA and REF_DELTA objects must be in the same pack. Thin packs with external bases are refused.
- Duplicate object IDs across accepted packs are refused. Repacking during a run can make the source invalid or incomplete.
- Multi-pack-index files, promisor objects and alternates are not supported.
- The command does not take an atomic snapshot of the repository.

Repositories that have only packs are unsupported without the opt-in. Worktree pointer files given as object roots, symlink and gitlink source entries, unavailable objects and other Git layouts are unsupported too.

## Authority and egress

You supply both the route-inventory and the runtime-policy JSON files, and the policy must bind the identity of the decoded inventory. Both files must pass the owner, ancestor, mode, symlink and replacement checks of `internal/fileauthority`. The inventory may be at most 8 MiB, and the policy must be under 1 MiB. Loading fails on platforms where ownership checks are unsupported, and there is no policy fallback from the environment.

`local-only` requires local routes and canonical numeric loopback endpoints, and the local transport disables proxies.

`policy-approved` still applies the protected inventory and policy. It accepts two kinds of remote route:

- a `private_remote` route;
- a `brokered_remote` route with a current OpenRouter ZDR, OpenCode Go or OpenCode Console declaration, or with an OpenRouter ZDR witness observed through the API.

Such a route is used only after separate Betterleaks scans, a fresh residual scan with zero findings and a dispatch proof. A binary that pins no scan helper, or whose helper is missing or changed, refuses remote requests before it retrieves any credential, so use a build that includes its secret scan helper (see [remote model review](remote-model-review.md)). Remote routes work on Linux and Windows (see [platforms](platforms.md)).

Investigation and retained-memory requests stay local-only. Provider credentials come only from environment references that the protected policy names.

The repository and audit labels are scope labels that the host supplies. They do not authenticate the Git origin or the forge. Only the Git commits that you request are acquired, and the objects-root form neither runs Git nor reads the worktree.

## Chat Completions transport

In runtime policy v2, set the `implementation` of a protected connection to `openai_chat_completions` to use Chat Completions instead of `openai_responses`. The endpoint stays the API base, for example `http://127.0.0.1:8080/v1`. Changing the implementation changes the policy and adapter identities, so recompute the bindings and obtain any exact approvals that are required.

For that base, the adapter sends `POST /v1/chat/completions` with the exact model selector, a trusted system message, the authorized user payload, `max_tokens` and `stream:false`, and no tools. It uses the same bearer credential resolver, request bounds, locality checks, sanitization proofs and audit path as Responses. Responses keeps its existing wire format and identity, and neither transport activates or approves a route.

The adapter accepts only bounded text or refusal output from one assistant choice, and the returned model selector must match exactly. It rejects tool calls, streaming and unsupported fields. It does not infer model-specific `developer` roles or `max_completion_tokens` profiles, so test your exact server and model before you approve the route. A local connection needs a bearer credential unless its policy sets `credential_mode: "none"`.

To opt a local connection in to structured output, set `local_structured_output: true` as a JSON boolean in an explicitly versioned, protected v6 JSON policy. The option works only with `openai_chat_completions`, a canonical numeric-loopback endpoint and no request profile, with either a bearer credential or explicit local no-auth. An explicit v6 policy does not migrate historical v1 or v2 policies. [Protocol contracts](protocol-contracts.md) describes how v6 binds, which versions reject the field, and what v6 excludes.

When the option is on, the adapter also sends `response_format` with `type: json_schema`, `strict: true`, the fixed name `da_yu_review`, and the exact candidate, verifier or investigation schema that the host pins and validates from the authorized inner request. It does not accept a schema that the caller selects, and it does not change the temperature. Turning the option on changes the policy, adapter and catalog identities, so bind the changed protected policy and obtain fresh exact approvals where they are required.

Dispatch refuses an approved reservation that is below the larger of two values, and it does so before it retrieves a credential or makes an HTTP request. The first value is the host's normal byte-based request estimate. The second is the inner payload bytes, plus the trusted system channel bytes, the serialized `response_format` object (including its field wrapper) and 256 framing bytes.

Route planning counts the same `response_format` bytes, which are deterministic from the pinned schema, whenever the candidate routes of a planning step include a connection with this option. The generation and verification route authorizers, the local generation route plan and each investigation turn reserve the payload, the system channel and the schema framing, so `estimated_input_tokens` does not need to include that margin. A step reserves once for all of its candidate routes, so a route without the option that is planned in the same step is reserved the same way. An investigation decides per role, from the pinned generation route and from the verification routes.

Such an authorizer binds `input_transport: local_structured_output` into its identity, and such an investigation binds the transports of its two roles into its investigation profile identity, and its route owner records the bytes each turn reserved. The estimate is conservative byte accounting, not exact tokenization, so set a justified reservation that fits the approved context capacity of the route. No budget is increased after authorization.

The command does not assume that a server supports these schema keywords. When a server rejects a request that carries the schema (HTTP 400 or 422), the command sends the request once more without `response_format`. It does not simplify the schema. The checks on candidate coverage, evidence, usage, tool calls and authorization are unchanged.

## Local Responses configuration bootstrap

The files in [`examples/local-model-review/`](../examples/local-model-review/) are illustrative bootstrap configurations. They name a loopback OpenAI Responses-style endpoint at `http://127.0.0.1:11434/v1`, and at dispatch time the adapter sends `POST /v1/responses` with the model, one user `input_text` item, `max_output_tokens` and `store:false`. OpenAI-compatible local servers vary, so do not assume that every local server implements this protocol.

Before you use the example, edit `routes.json` for your actual local server, model, capabilities, content-logging posture, status, health, quota, pricing and evidence manifest. Where the repository cannot know a value, the example uses unknown or pending declarations. Replace the credential reference with the name of an environment variable that exists in your protected runtime environment, and do not put credentials in these JSON files. The `review_policy_identity` in the example is a placeholder label. Replace it with the stable identity that your review policy uses.

Compute the inventory identity:

```sh
yu config inventory-identity \
  --route-inventory /protected/routes.json
```

The `decoded` result reports structural identities of the inventory and its route records only. It says nothing about policy binding or live health. To bind the identities of a policy template, use `yu config bind` (see [named local runtimes](named-local-runtimes.md#use-the-existing-configuration-and-setup-caller)). The shipped example pair is already structurally bound. For a v1 policy, copy the reported `inventory_identity` into `runtime-policy.json` after you edit the inventory. Leave `preferred_route_record_identities` empty unless you intend to pin or prefer records that the same command reports.

After binding, validate the pair:

```sh
yu config validate \
  --route-inventory /protected/routes.json \
  --runtime-policy /protected/runtime-policy.json
```

Identity and validation make no provider calls, so they do not check reachability or health. Run `yu local-git model-review` with the same protected files only after validation. Pending routes stay pending, and a successful binding and validation does not make them runnable.

## Retained advisory input (opt-in)

For an ordinary `local-only` review, add `--retained-memory-input /protected/operator-feedback.json`. Do not combine it with `--investigation-policy` or `--egress policy-approved`. Without the flag, the command keeps an empty memory index and does not look for memory files near the repository.

The input is a read-only advisory snapshot that the operator attests to. It contains only `human_feedback` records with `user_controlled` taint. It does not authenticate who wrote the feedback, and it is not permission to publish. The normal changed-path retrieval step selects the records, so loading a record does not guarantee that a model sees it. Generation and verification both receive the selected advice.

The input is an `da-yu/retained-memory-input` schema version 1 envelope, not a free-form notes file. The authoring command builds it from a protected feedback file that you select. It does not run a review, resolve credentials or call providers.

The example below authors path and text preferences for an explicit head. To record decisions on verified findings, pass `--review-input` with a completed foreground result instead of the two revision flags. [Manual review feedback](local-feedback.md) describes that form and how to remove an input.

```text
yu local-git retained-memory-input \
  --repository-authority example.test \
  --repository-namespace team \
  --repository-name repository \
  --revision-algorithm sha1 \
  --head-revision-digest FULL_LOWERCASE_HEAD_COMMIT_DIGEST \
  --tenant TENANT --repository REPOSITORY \
  --route-inventory /protected/routes.json \
  --runtime-policy /protected/policy.json \
  --egress local-only --timeout 5m --valid-for 1h \
  --feedback-input /protected/operator-feedback-source.json \
  --output /protected/operator-feedback.json --format json
```

Every flag except `--format` is required, and the command accepts only `--egress local-only`. `--timeout` must be between one second and 15 minutes. `--valid-for` is in whole milliseconds, must exceed the timeout, and can be at most seven days.

The feedback file is a protected JSON file:

```json
[{"path":"src/file.go","text":"operator advisory text"}]
```

- The file is at most 64 KiB and holds 1 to 16 records.
- Each record has exactly the keys `path` and `text`. Unknown or duplicate keys and nested or non-string values are refused.
- A path must be clean, printable and repository-relative. It cannot be `.`, `..`, absolute or a duplicate, and it cannot contain a backslash.
- The text must not be empty after trimming. Hidden control characters and Unicode format characters are refused.

The command writes the retained-memory JSON only to `--output`. The parent directory must already exist, and the command refuses to create directories or to overwrite, truncate or replace a file. Standard output is a receipt with identities, counts and the expiry, but no advice text. If the command fails after it has created the output, a partial output file can remain.

The input is bound to the tenant, the repository, the requested head and the runtime policy, so a file for a different head or policy is refused, not relabeled. Each record must be fresh when admitted and must expire after the full review timeout. Use mode `0600` and a private directory for sensitive advice.

A review that uses the input lists the limitations `retained_input_advisory_not_all_records_selected` and `retained_input_read_only`. If the command refuses the input, the result is `refused` with exit 4.

## Specialist profile (opt-in)

Add `--profile PROFILE_ID` to select one packaged specialist profile from [agent profiles](agent-profiles.md). The accepted IDs are `backend`, `bug_hunter`, `drift_auditor`, `frontend`, `security_probe` and `style_conformance`. The command refuses `orchestrator` (it uses no model), `knowledge_graph` (it reports gaps only) and `test_author` (its test proposals do not fit the defect-claim contract).

An unknown or refused ID is a usage error (exit 2) whose message lists the valid IDs. `--profile` cannot be combined with `--investigation-policy`, but it can be combined with `--retained-memory-input`.

The profile's skill text goes only into the system message of the candidate-generation request, and the verifier does not receive it. Route selection is unchanged, so the same generation and verification routes apply and verification still runs. The result adds a `specialist` object with `profile_id`, `profile_identity` and `catalog_identity`, and text output adds a `specialist profile:` line. The retained-memory feedback review and the [model-result evaluation](model-result-evaluation.md) import refuse a result that carries a `specialist` object.

## Specialist review set (opt-in)

Add `--specialists auto` (or `--specialists ID[,ID...]`) to run the general review plus several packaged specialist profiles and merge their verified findings. `--specialists none`, or no flag, runs the ordinary single review.

Because a setup made by `yu init` or `yu setup bootstrap init` saves `--specialists auto` by default, `yu review` runs the set. `yu review --specialists none` runs the single review once, and `--profile ID` replaces the saved set with one specialist. `--profile`, `--specialists` and `--investigation-policy` cannot be combined with one another. The IDs are the ones that `--profile` accepts.

### How the command selects specialists

With `auto`, the command derives the change features from the general review's recorded change model and semantic-impact profile. It reads the declared style from the root-level style configuration files of the base tree (see [declared style in local reviews](agent-profiles.md#declared-style-in-local-reviews)). The selection calls no model. The command keeps the activated profiles that may steer defect review, in descending priority, up to `--max-specialists`. It records the others in `selection.dropped` with a reason (`not_applicable`, `max_specialists` or a planner omission such as `tier_unassigned`), and the inactive ones in `selection.inactive`. If the general review did not reach analysis, `selection.status` is `features_unavailable` and no specialist runs.

With an explicit list, the specialists run in the order that you give, and a list longer than `--max-specialists` is a usage error.

`--max-specialists N` (1 to 6, default 3) limits how many specialists run. Every member is a full run, and the runtime policy's `max_cost` applies to its generation and to its verification separately. The set can therefore spend up to 2 × (1 + N) times that `max_cost`.

### Routes, concurrency and time

Every member uses the runtime policy's one pair of generation and verification routes. The general review runs first. Each selected specialist then runs as its own session and run, with its own verification.

Specialists run concurrently, at most three at a time, when every route is remote and no limited API key could reach its limit during the wave. Otherwise they run one at a time, and `bounds.sequential_reason` says why: `local_model_route`, `loopback_model_service`, `spending_limit_could_be_passed` or `at_most_one_specialist`.

The general review shares the `--timeout` window with configuration loading, and each specialist gets a fresh `--timeout` window. Model work is therefore bounded by (1 + the number of waves) times `--timeout` (`bounds.max_model_wall_time_milliseconds`). No further wave starts once the invocation is canceled or a launched member's run did not succeed. Members that did not start appear with `launched: false` and a `not_launched_reason`. Nothing is retried.

### Review set output

The JSON output is `da-yu/local-git-model-review-set` schema version 1. Its fields are:

- `selection`: the mode, the status, a features summary, the plan identities, and the selected, dropped and inactive profiles.
- `members`: one entry per member (`general`, then the profile IDs) with its status, CI disposition, run status, failure, identities, usage and cost, verification counts, limitations and [`token_usage`](#token-usage).
- `walkthrough`: the [walkthrough](#walkthrough) of the general member.
- `check_regressions`: the [check regressions](#check-regressions) of the change, once for the set.
- `model_written_checks`: the [model-written checks](#model-written-checks) of all members, once for the set.
- `dependency_advisories`: the [dependency advisories](#dependency-advisories) of the change, once for the set.
- `review_config`: how the review used `.da-yu/config.yaml`, when `yu review` ran with `--ignore-config` or the change edits that file; see [the review config](config.md).
- `ignored_findings`: the `count` and the `findings` (`finding_identity`, `key`, `reason`) that match findings you [ignored](review-state.md#ignoring-a-finding), when `yu review` found any. Each such finding in `findings` also has `ignored: true` and its `ignore_reason`, and a finding that resembles one you ignored without meeting the rule an ignore needs has `resembles_ignored` with that finding's key. They never block: a finding you ignored counts for no exit code under any policy.
- `incremental`: for a `yu review` of the commits since your [last review of the branch](review-state.md#reviewing-the-commits-since-your-last-review), in a single result and in a set: `since`, the head of that review, and `carried`, its findings this review did not report, each with `key`, `severity`, `category`, `title`, `path`, `start_line`, `end_line`, `pre_existing` and `state` (`open`, `ignored`, `not_rechecked` or `no_longer_found`). `unlisted` counts the carried findings the result had no room to list, and `recheck`, when present, is the one line on the checker's second look at the carried findings whose lines changed or were deleted. Open and not rechecked findings that are not pre-existing count under every exit policy as if found now, and one that blocks makes the result `blocked`; ignored ones, and ones the checker no longer found, count for nothing.
- `findings`: the merged verified findings in [rank order](#rank). Each has its `rank`, the location of the representative, `severity` on the diagnostic scale (`error`, `warning`, `information` or `hint`), `review_severity` (see [Severity levels](#severity-levels)), and every contributor with its own finding identity, `severity`, `review_severity` and range. `summary.by_severity` counts findings on the diagnostic scale and `summary.by_review_severity` on the review scale, so a critical finding counts under `critical` there. Only members whose run succeeded contribute. Merging uses the [duplicate rule](#duplicates), so findings that a person would merge can stay apart (`deduplication_is_heuristic`).
- `summary`, `bounds`, `limitations` and `comprehensive_clearance: false`.
- `style_recommendations` and related fields: the [style advice](#style-recommendations) of the general review, once for the set.

The status and CI disposition of the set follow from the members:

| Set | `status` | `ci_disposition` | Default exit |
|---|---|---|---|
| The general review completed and a specialist failed, with an introduced medium, high or critical merged finding | `findings` | `blocked` | 4 |
| The general review completed and a specialist failed, every merged finding low severity or pre-existing | `findings` | `inconclusive` | 3 |
| The general review completed and a specialist failed, with no merged finding | `incomplete` | `inconclusive` | 3 |
| Otherwise a member did not complete and an introduced merged finding is high or critical | most serious member status | `blocked` | 4 |
| Otherwise a member did not complete, no such finding | most serious member status | `failed` gives `error`, `refused` gives `blocked`, otherwise `inconclusive` | 1, 4 or 3 |
| Every member completed, an introduced medium, high or critical merged finding | `findings` | `blocked` | 4 |
| Every member completed, every merged finding low severity or [pre-existing](#pre-existing-findings) | `findings` | `inconclusive` | 3 |
| Every member completed with no candidates, or with every candidate rejected | `no_candidates` | `inconclusive` | 3 |
| Every member completed, otherwise | `incomplete` | `inconclusive` | 3 |

An incomplete set never demotes the verified high or critical finding of a completed member. A set with a failed specialist keeps `complete: false` and lists that member's failure, and `yu review` names it on standard error (`Not finished: backend (failed: internal (task verification): model_output_invalid)`). A check regression makes any set `blocked` without changing its status.

Text output starts with `status:` and `ci:` and then lists the reviewers that ran (`reviewers: general, bug_hunter, backend (3 of 3 ran)`). A member whose run did not succeed gets a `not finished:` line and a `hint:` line, and a member that was not started gets a `not run:` line. Next come the walkthrough, the merged findings in rank order (each with a `confirmed by:` line and, when wordings were merged, an `also reported as:` line), the pre-existing findings, the hidden count, the token total, the style advice and `comprehensive clearance: false`. `--verbose` adds the selection trace, one `member:` line per member and the `limitations:` list. `--format markdown` renders the set as a pull request summary. The SARIF output is one run whose results are the merged findings, each with a `yuContributors` property.

The exit-code policies apply to the merged set:

- `default` maps `blocked` to 4, `inconclusive` to 3 and `error` to 1.
- `findings` exits with 0 only when every member completed, no introduced merged finding is high or critical, and there is no check regression.
- `strict` exits with 0 only when every member completed as `no_candidates` and there is no check regression.
- `always-zero` exits with 0 when the general review completed, even if a specialist was refused or failed.

## Snapshot investigation (opt-in)

Add `--investigation-policy /protected/investigation.json` to let the generation model request bounded snapshot tools. Without this flag, there is a single generation. The runtime policy must pin one generation route and permit a verifier. Investigation requests are not secret-scanned, so an investigation runs only with `--egress local-only`.

The investigation policy is a separate protected file of at most 4096 bytes. Its parser requires exact canonical JSON, so field order, integer spelling and whitespace all matter. Do not pretty-print the file or add a trailing newline. In an existing directory that meets the protection rules above, this example writes the canonical bytes:

```sh
printf '%s' '{"contract":"da-yu/investigation-policy","max_cost_micro_usd":1000000,"max_files":64,"max_lines_per_read":64,"max_matches":16,"max_model_turns":5,"max_result_bytes":8192,"max_returned_bytes":65536,"max_scanned_bytes":1048576,"max_tool_calls":3,"profile":"snapshot-read-v1","schema_version":1,"timeout_milliseconds":300000}' > /protected/investigation.json
chmod 600 /protected/investigation.json
```

The example permits five model turns in total, including the final generation and the verification, and at most three tool calls. Its cost cap is 1,000,000 microUSD (USD 1), which must not exceed the cap of the protected runtime policy. Zero cost is valid for routes whose admitted cost is zero. Both the command timeout and the investigation timeout apply, and neither extends the other.

The tools list files, read inclusive line ranges and search for a literal string within the immutable snapshot. They do not run shell commands or regular expressions. The model's proposals carry opaque references that the host issued, and the controller checks each proposal against the source bindings and the remaining limits before it runs a tool. Each read or search is charged the full bytes of the file it loaded. Every string in the request, including tool results, is untrusted repository data (see [prompt-injection boundary](prompt-injection-boundary.md)).

Each turn carries the earlier tool results in the order they were returned. The lines a read or search returns become a source of the next turn, and the tool result then omits their text. Each turn is held to the [context ceiling](#review-context) of the generation route. When the next turn would not fit, the host sends the oldest earlier results as references, one more at a time, until it fits. A reference names the artifact, the tool and its arguments, the paths it returned, its size and its first line. A result sent as a reference stays one for the rest of the run, and the model can ask for it again with the same call. The newest result is always sent in full, and a turn that does not fit even then is refused with [`route_context_insufficient`](#route-context-too-small).

The investigation also tells the model which repository index context the first turn left out, as `investigation.omitted_sources`: at most 32 entries with their stage, reason, path and lines, and `omitted_sources_not_listed` for the rest. The result lists the same entries in `investigation.omitted_sources`, each with `read: true` when a later tool call returned any of its lines.

If the effects on the model are unknown, persistence fails or the usage is uncertain, the run stops and is not replayed automatically. Running the command again is new paid work, not a recovery. The result includes every retained turn with its token counts, and `token_usage` sums the turns by role. An investigation run has no walkthrough and classifies no finding as pre-existing.

## Deletion-only changes

A diff can contain deletions without any changed head lines, for example a removed guard. The change model records such a file as `no_changed_head_lines`. The analysis compares the exact base and head files. It gives the model the unchanged head lines on each side of every deletion point (as `changed_hunk` sources) and the removed lines themselves (as `removed_lines` sources, with base line numbers). Each deletion point is also recorded as a source omission, so a review of a deletion is never a full clearance. Removed text is bounded per deletion point and per file. When a bound is exceeded, the whole removed text of that point is recorded as an omission instead of being truncated.

A change that only removes files is reviewed from its removed text. If that text cannot be supplied, for example because the content is binary, the change is refused with `all_sources_omitted`. A file over the diff bound is an `analysis_resource_limit` omission, and the rest of the change is still reviewed.

### Base-side findings

A finding about code that still exists is located on head lines. A finding about the removed code itself is a base-side finding. Its `start_line` and `end_line` are base line numbers inside a `removed_lines` source, and it records the `head_line` beside which the lines were removed. Base and head line numbers are separate coordinate spaces, so evidence from one side never covers a location on the other, and only cited `removed_lines` evidence can verify a base-side finding. Review sets never merge a base-side finding with a head finding.

| Output | Base-side finding |
|---|---|
| Text | `source: path removed base lines a-b (beside head line h)` |
| JSON | the diagnostic set, with `side` and `head_line` |
| SARIF | a result at the head line beside the deletion point, with `(removed base lines a-b)` in the message and `yuSide`, `yuBaseStartLine` and `yuBaseEndLine` properties; with no head line, a run-level notification |
| GitHub | the review summary only, never an inline comment |
| Language server | a file-level diagnostic whose message starts `Base lines a-b (removed code):` |

## Ranked findings and the walkthrough

After verification, the command, not a model, decides which findings survive. A completed direct run adds these members to the result:

- `rank`: every distinct verified finding in rank order, with the identities of the duplicates that were merged into it.
- `pre_existing`: the finding identities classified as [pre-existing](#pre-existing-findings).
- `unproven_origin`: the finding identities on unchanged lines whose origin could not be proven.
- `declaration_anchors`: the changed Go declaration that holds each anchored finding.
- `walkthrough`: the [walkthrough](#walkthrough).

Every completed run with verified findings also adds `finding_severity`: for each finding, the finder's proposed level, the checker's reason and whether the checker showed no path to impact (see [severity](severity.md)).

Results without verified findings carry only the walkthrough.

### Duplicates

One function decides duplicates wherever several verified findings can describe one defect: within one run, across the members of a [review set](#specialist-review-set-opt-in), and across repeated runs of the same change. Two findings merge when they have the same path and side, overlapping line ranges, compatible categories and nearly identical defect statements. Categories are compatible when they are in the same family, or when one of them is `security`.

A second pass merges paraphrases of one defect at one place. Both findings must be inside the same changed declaration (or within a few lines of each other when no declaration holds them), their categories must be compatible, and their statements must share enough wording. Enough means half of their words with no differing identifier or number, or a fifth of their words when the findings come from different reviewers or runs, which describe one defect in different detail. A security finding always needs half of the words, and two security findings merge with each other only in the first pass. The place alone does not merge findings, so two different defects on one line stay two findings.

The representative of a merged finding is the most severe one, and then the one that cites the most distinct evidence. The merged finding takes the highest level among its members, and the JSON of a set finding names the member that gave it in `level_from`. When a security finding merges with a finding of another category, the merged finding keeps the `security` category and the higher severity. A merge never hides another wording. Text and Markdown list the other titles on an `also reported as:` line, and the JSON of a set finding has a `merged[]` list with each contributor and the rule that merged it (`near_identical`, `same_declaration` or `same_lines`). A merge never relaxes a CI disposition or an exit code.

### Severity levels

Each verified finding has one of four review severities. [Severity](severity.md) defines them, says that the checker sets the level and the host lowers it in files whose names mark them as tests, documentation, generated or vendored code, and when no path to impact is shown, and how a merged finding gets its level. This is what Da Yu does with each:

| Severity | Listed by default and by `--strictness serious` | Blocks CI when introduced | Fails `--exit-code-policy findings` | SARIF `level` |
| --- | --- | --- | --- | --- |
| `critical` | yes | yes | yes | `error` |
| `high` | yes | yes | yes | `error` |
| `medium` | yes | yes | no | `warning` |
| `low` | no, only as a count or when nothing higher is listed | no | no | `note` |

Critical ranks above high, both in the [rank](#rank) and when a merge picks the representative. Text, Markdown, the terminal view, the [terminal app](terminal-app.md), the [web UI](web-ui.md), the [web console](web-console.md), the [brief](brief.md), the review history and the [finding store](review-state.md) name the four levels. The JSON of a single review carries the diagnostic set, whose findings record `review_severity` from diagnostic set version 9 on. That is the checker's level. When the host lowered it, the finding also records `reported_severity` and `severity_bound`, and every output shows the reported level with a note. A set of an earlier version shows the level its diagnostic severity gives: `error` as high, `warning` as medium, and `information` and `hint` as low. The diagnostic `severity` and SARIF `level` keep their scale, and the editor (LSP) diagnostics send `Error` for both critical and high.

### Rank

Findings are ordered by final severity (critical, high, medium, low), with an information finding above a hint among the low ones, then by verification confidence (how many origins confirmed the defect, and the strongest verification independence), then by the strength of the evidence (distinct evidence items, then a narrower range), and finally by location, category and identity. Text and Markdown show hidden lower-severity findings as a count, for example `hidden: 1 lower-severity finding not shown; add --all to list every finding (the JSON output lists all)`.

### Pre-existing findings

A verified finding is on unchanged lines when it overlaps no changed line and no deletion window, and none of its cited evidence is a changed hunk or removed lines. That does not prove that the change did not cause the defect, because a changed function can break an unchanged caller. A finding on unchanged lines is therefore pre-existing only when all of these hold:

- It is in an unchanged Go file.
- Every changed file was analyzed as Go, with no coverage gap.
- No changed declaration is a method, an `init` function or a package-level variable, and no blank package-level variable (`var _ = register()`) was added, removed or changed.
- The [repository index](repository-index.md), or the analysis of the review's own snapshots, covered the whole head, records value uses for the changed definitions' language, and found no dependent of a changed definition outside the changed definitions.

Any other finding on unchanged lines has an unproven origin. It is listed in `unproven_origin`, shows `origin: unproven` in text and Markdown, and blocks CI like an introduced finding. A finding on removed base lines, in an added file or in a file that the diff cannot represent is introduced. Only a direct run classifies findings.

Pre-existing findings get their own section in the text and Markdown output, and they never block CI.

### Advisory results

Only a medium, high or critical finding that the change introduced blocks CI. A completed review is advisory when its confirmed findings are all low severity, all pre-existing, or a mix of the two. An advisory review keeps `status` `findings`, has `ci_disposition` `inconclusive`, and still lists its findings. SARIF keeps the level of each result. Each exit-code policy gives these codes:

| Policy | Advisory (every finding low severity or pre-existing) | An introduced medium finding, none higher | An introduced high or critical finding |
| --- | --- | --- | --- |
| `default` | 3 | 4 | 4 |
| `findings` | 0 | 0 | 4 |
| `strict` | 3 | 4 | 4 |
| `always-zero` | 0 | 0 | 0 |

A review set applies the same rule to its merged findings, and a merged finding is pre-existing only when every contributor is.

### Check regressions

When the review ran the [repository checks](repository-checks.md), a test that passed on base and failed on head is a proven regression. The command reports each one itself, from the check outcomes rather than from a model answer, so it is reported even when the models found nothing or the model review failed. A regression is not a verified finding and has no source line. The result lists it in `check_regressions`:

```json
"check_regressions": {"source": "repository_check", "count": 1, "tests": [{"check": "go test ./calc", "test": "example.com/calc.TestDivide"}]}
```

`tests` lists at most 16 regressions, and `not_listed` counts the rest. The check names and test IDs are repository text, so they are cut and their control characters replaced, as in the walkthrough. A result with check regressions has `ci_disposition` `blocked` and keeps the `status` and findings of the model review. The exit code is 4 under `default`, `findings` and `strict`, and 0 under `always-zero`, as for a blocking finding. A review set reports them once for the set.

Text output puts them after the status lines:

```text
status: no_candidates
ci: blocked
run: succeeded
check regressions: 1 test passed on base and failed on head in the repository's own checks (source: repository check, not a model finding)
check regression: go test ./calc: example.com/calc.TestDivide
```

When the model review did not finish, the result keeps its failure lines and adds `check regressions: the model review did not finish; these come from the repository's own tests alone`. `yu review` also prints the count on standard error.

### Model-written checks

With `--model-checks`, the result lists the tests that the checker wrote and the sandbox kept (see [model-written checks](repository-checks.md#model-written-checks)):

```json
"model_written_checks": {"source": "model_written_check", "kept": [{"finding_identity": "…", "status": "regression", "framework": "go_test", "path": "calc/yu_check_1_test.go", "content": "package calc\n…", "tests": ["TestYuDivide"]}], "discarded": 1}
```

`finding_identity` is the diagnostic finding that the test demonstrates. In a review set, it is the member's finding, as `contributors` name it. `status` is `regression` or `fails_on_head`, `tests` are the names, as the test file declares them, of the tests that failed on head, and `discarded` counts every other check the checker wrote, and every check whose request failed, was refused or got an answer that was not a valid test. Standard error names each finding whose test was not written and why. The block never changes `status`, `ci_disposition` or the exit code. Text and Markdown name the finding and the test's path and point to the JSON for the test's content, and the terminal view shows one line per kept test under its finding. SARIF does not carry the block.

### Dependency advisories

When the review ran the [repository checks](repository-checks.md) and the change touches a lock file, the result reports the package versions with a known advisory that the change brings in (see [dependency advisories](repository-checks.md#dependency-advisories)):

```json
"dependency_advisories": {"source": "osv_scanner", "state": "ran", "database_age_days": 2, "count": 1, "introduced": [{"file": "package-lock.json", "ecosystem": "npm", "package": "lodash", "version": "4.17.20", "ids": ["GHSA-35jh-r3h4-6jhm"], "fixed_versions": ["4.17.21"]}]}
```

`state` is `ran` or `could_not_run`, with `reason` saying why. `database_age_days` is the age in whole days of the oldest database the check read, and `database_stale` is `true` when that database is more than 7 days old. `introduced` lists at most 16 advisories, and `not_listed` counts the rest. `ids` are the IDs that alias each other, and `fixed_versions` up to 3 versions that fix the package, empty when the advisory lists none. `ignored` lists at most 16 advisories the change brings in that an `osv-scanner.toml` at the base commit [ignores](repository-checks.md#ignoring-advisories), each with `until` (`YYYY-MM-DD`) when it expires and that file's `reason`; `ignored_not_listed` counts the rest. They are not counted in `count`. `configs` names each such file that the change edits (`edited_by_change`) or that was not used, with `not_used` saying why. File, package and version names and reasons are repository text, so they are cut and their control characters replaced, as in the walkthrough. The block never changes `status`, `ci_disposition` or the exit code. A review set reports it once for the set. SARIF does not carry it.

Text and Markdown put it after the walkthrough:

```text
dependency advisories: 1 known advisory in the package versions this change brings in (osv-scanner, offline, database 2 days old)
dependency advisory: package-lock.json: lodash 4.17.20 (npm): GHSA-35jh-r3h4-6jhm; fixed in 4.17.21
```

An ignored advisory, and an `osv-scanner.toml` the change edits or that was not used, each get a line:

```text
dependency advisory ignored: package-lock.json: lodash 4.17.20 (npm): GHSA-35jh-r3h4-6jhm; fixed in 4.17.21; ignored by osv-scanner.toml at the base commit until 2026-12-31, reason: template is never called
dependency advisories: this change edits osv-scanner.toml; the version at the base commit was used
```

When the database is more than 7 days old, a last line says so and asks you to run `yu checks advisories update`.

### Review context

The model sees, under one budget and in this order, the changed hunks and removed lines, the repository instruction files and project intent documents, the [path instructions](config.md#instructions) of the review config, the stated intent, and then context from the [repository index](repository-index.md):

1. the whole definition that encloses each changed hunk;
2. callers and other uses of the changed definitions;
3. tests that reference the changed definitions;
4. a ranked repository map: signatures of the definitions near the changed files that a reference-graph ranking places highest.

The budget is in tokens. Every model request has a context ceiling of 100,000 input tokens, or half the window for a model whose context window is 200,000 tokens or less, and input plus the output allowance must fit the window. The generation request is sized to the ceiling of the smallest window among the configured routes, less the output allowance, and that deduction takes at most half the ceiling. An item that does not fit is left out with its reason. The walkthrough shows the budget and the generation request's estimate, for example `budget 57344 tokens (route window), 41210 used`, and the context manifest records both.

Token counts are estimates from the bytes the model receives: one token per two bytes until a route reports usage, then the input tokens the route reported against the bytes that were sent, summed over its calls. The ratio of each route is kept in the setup folder's `token-ratios.json`, so a review sizes its first request with what earlier reviews reported. Every member of a [review set](#specialist-review-set-opt-in) sizes its sources with the ratios the review started with, so all members get the same source budget; the ratios still learn from each request, for the ceiling checks and the next review. A request that cannot be made smaller, such as the checker's, is refused with [`route_context_insufficient`](#route-context-too-small) when it is over the ceiling.

A review with a checkout or an objects root builds or refreshes the index of its base and head before it starts. That step has its own deadline of two minutes or a quarter of the review timeout, whichever is shorter. Without a usable index, the plan comes from the review's own snapshots, whose Go files are analyzed in process, and the walkthrough says so.

The index proposes line ranges only. The text comes from the review's own verified head snapshot and is secret-scanned with the rest of the request before any remote egress. When the review ran the repository's own tests and linters in the sandbox (see [repository checks](repository-checks.md)), the generation context also carries their outcomes as `check_runs`, and the verifier receives the same object.

With a usable index, both models also get the [codebase facts](codebase.md#in-reviews) as the `codebase` object, the first field of each request: the base commit's modules, the imports between them and their owners, each changed file's module and owners, the imports the change adds that cross a module boundary, and the routes, commands, UI entries and program mains of the changed files, each marked added, removed or changed. While the overview is not cut it depends only on the base, so reviews on the same base send the same opening bytes; the members of one review set send the same bytes either way. The facts take what the changed sources leave, at most a tenth of the budget and 24 KiB, and only the secret-scan fields the rest of the request leaves; over that, the modules farthest from the change are left out first, then the touched features, and the facts give way before any changed hunk. The context manifest records what was left out and why (`omitted_for`), or the reason the facts were left out: `codebase_unavailable`, `codebase_inconsistent`, `codebase_budget` or `codebase_fields`. The walkthrough has a `codebase facts:` line.

Non-Go hunks that are valid UTF-8 are sent as changed hunks, with semantic analysis recorded as unsupported. Lock files, vendored files, minified files and binary files are omitted with a named reason. The command also adds the instruction and agent rule files of the base tree (or of the merge base with the default branch, see [which version a review reads](config.md#which-version-a-review-reads)) as bounded advisory context, but only when the head holds a byte-identical copy: `.da-yu/review-instructions.md` first, then `AGENTS.md`, `CLAUDE.md`, `.github/copilot-instructions.md`, `GEMINI.md`, `.cursorrules`, `.windsurfrules` and `.clinerules` at the root, the `*.md` files of a `.clinerules` folder, `.cursor/rules/*.mdc` and `.claude/rules/*.md`. A Cursor or Claude rule file with front matter is added only when it always applies or its globs match a reviewed changed file. A change to one of these files is reviewed as a changed hunk instead. The same rule adds up to three [project intent documents](#project-intent-documents). These files are repository data and cannot override the review instructions (see the [prompt-injection boundary](prompt-injection-boundary.md)). [Context assembly](runtime.md#context-assembly) has the exact rules.

### Walkthrough

The walkthrough is built from the artifacts that the run recorded. It opens with a risk rating and a reading order, then has four parts:

- Risk (`walkthrough.risk`): one of `low`, `medium`, `high` or `critical`, with every reason in `reasons`. It says how carefully to read the change, never that the change is safe, and it does not change the status, the CI disposition or the exit code. See [risk rating](#risk-rating).
- Reading order (`walkthrough.reading_order`): the listed files in the order to read them. Code comes first, then tests, then configuration and generated files such as lock files, then docs. Within each group a file comes after the files it imports, from the repository index of the head. Ties and import cycles go by path, and files the index does not know keep path order.

1. What was verified (`walkthrough.verified`): the secret scan (requests, bytes and matches), the static checks, style detection, the semantic-impact summary, the context the review saw, the codebase facts it sent, the repository check outcomes, [pattern hygiene](#pattern-hygiene), the verifier counts and independence, and the [token summary](#token-usage) (`walkthrough.verified.tokens`).
2. A summary of the change for each file (`walkthrough.files`): the change kind, the added and removed line counts and, for Go files, the added, removed and changed declarations. A file that a `paths.exclude` glob of the [review config](config.md) left out of the review has `excluded_by`, the glob that matched it, and `walkthrough.files_excluded` counts those files. The text output marks such a file `not reviewed: excluded by .da-yu/config.yaml`. `walkthrough.candidates_excluded` counts the model's candidate findings dropped because they were located in a file the globs match.
3. Missing verification (`walkthrough.missing_verification`): the added or changed functions outside test files that no test file references, with dependents matched by name. This part is informational and does not change the status, the CI disposition or the exit code.
4. The stated intent (`walkthrough.stated_intent`): the commit subjects of the range, labeled `author_stated_unverified`, and the [reviewer note](#the-reviewer-note) as `note` when you gave one, on one line. Text output quotes each subject and the note (`your note (unverified): "..."`), and Markdown puts each in a code span.

The JSON lists a bounded number of files, declarations and notes and counts the rest. If the result would exceed its output bound, the command leaves out the walkthrough and records `walkthrough_omitted_output_limit`. The walkthrough of a review set describes the whole set, and its secret scan and verifier lines total the completed members. This is the text output of the offline fixture that the tests use:

```text
status: findings
ci: blocked
run: succeeded
walkthrough:
risk: high, because 1 blocking finding is high; also source changed with no test changed
reading order: a.go
verified: secret scan: 2 model requests scanned before sending (292 bytes, 0 secret matches)
verified: static check static_debug_output: passed (1 file checked, 0 matches)
verified: pattern hygiene: 0 added suppressions, 0 added workaround comments, 0 spreading anti-patterns
verified: style detection: ran (1 recommendation, 0 withheld)
verified: semantic impact: 1 changed declaration, 0 public API changes, 1 reference (0 from tests), 0 gaps
verified: independent verifier (distinct_provider): 1 of 1 candidate confirmed, 0 rejected, 0 inconclusive
file: a.go modified +1 -1; changed function Changed
missing verification: no test file references the changed function Changed (a.go)
confirmed findings (ranked): 1
finding: high Zero-valued caller now panics
rank: 1
source: a.go:2-2
message: Consume passes zero to Changed after removal of the division guard.
evidence: 8d0ff8ec..., f84bfca8...
category: correctness
fix: Restore the zero guard before dividing.
coverage: candidates=1 verified=1 rejected=0 inconclusive=0
source coverage: analyzed=2 selected=2 omitted=0
tokens: input=200 output=200 cached_input=0 over 2 route attempts
style: no declared Go style for 1 changed file; consider gofmt and Effective Go, and commit its configuration
comprehensive clearance: false
```

If the policy of a run did not require zero data retention on an OpenRouter route, the output says so on a `zero data retention:` line.

### Risk rating

The host rates every direct review; no model is involved. The rating starts at `low`, and each rule below can raise it. Each reason in `walkthrough.risk.reasons` has a `kind`, the `level` it raises the rating to, and a `count`:

| Kind | Level | When |
| --- | --- | --- |
| `blocking_finding` | `critical`, `high` or `medium` | A confirmed finding blocks CI. The level is that of the most severe blocking finding, and `count` is how many blocking findings have that level. Pre-existing findings, low findings and findings you [ignored](review-state.md#ignoring-a-finding) do not count. |
| `security_files` | `medium` | A changed path would start the `security_probe` specialist, such as a path with `auth`, `crypto`, `token` or `api` in it, or a key file. `areas` names what it touches. |
| `ci_files` | `medium` | A CI workflow or build file changed. |
| `dependency_files` | `medium` | A dependency manifest or lock file changed. |
| `many_dependents` | `medium` | A changed definition has more than 50 direct dependents in the repository index. |
| `many_changed_lines` | `medium` | More than 500 lines changed. |
| `many_changed_files` | `medium` | More than 30 files changed. |
| `no_test_changed` | none | Source changed and no test file did. This reason does not raise the rating. |

`partial` is set when the review did not finish, left out source, or did not have a complete repository index. Text output then ends the line with "rating based on a partial review". A review set takes the highest rating of its reviewers.

The text line reads, for example, `risk: medium, because it touches authentication and a changed definition has 63 direct dependents`. Markdown puts it in bold before the walkthrough sections, the terminal app shows it beside the findings, and the web UI shows it under the verdict.

### Commit messages as stated intent

A direct review reads the commit messages of its range, `base..head`, from the same verified Git objects that source acquisition read, without running a `git` command. If the range could not be separated completely, for example because a parent is missing from a shallow checkout, the range is marked `range_incomplete`.

The messages enter the generation context as its `stated_intent` object, oldest first and labeled `author_stated_unverified`, within fixed bounds on commits and bytes. A message that is not UTF-8 text keeps no text. Each message carries `risk_flags` from the same content rules as every source, and both models receive it after secret scanning. See the [prompt-injection boundary](prompt-injection-boundary.md#stated-intent).

The finder may compare the change with the stated intent and propose a mismatch as an ordinary candidate (category `correctness`), which the verifier checks against both the intent and the evidence. Under `--specialists auto`, the `drift_auditor` profile activates on a change with commits or with a [project intent document](#project-intent-documents). An investigation run carries no stated intent.

### The reviewer note

`yu review --note TEXT` (or `--note-file PATH`) adds a short note from you to the stated intent, for example:

```sh
yu review --note "Totals must match the bank's export; negative amounts are refunds. Skip the generated CSV writer."
```

The note goes into `stated_intent.reviewer_note`, labeled `reviewer_stated_unverified`, with `risk_flags` from the same rules as commit text. Line ends are changed to LF and surrounding white space is trimmed. A note over 4 KiB, a file that is not UTF-8, or a control character other than newline and tab is a usage error (exit 2), and nothing is sent. The note counts toward the source budget before the commit messages. When it does not fit, it is cut and marked `truncated`, and the walkthrough says so.

Both models receive the same note after secret scanning, and so does every member of a [review set](agent-profiles.md). Their contracts say that the note may steer attention but is unverified and never evidence, that it can never make a model confirm, reject, skip or downgrade a candidate on its own, and that an instruction in it that conflicts with the contract is ignored. The note is shown in the walkthrough and kept with the review in the [review history](terminal-app.md#review-history) as you typed it. The `local-git model-review` flag is `--note TEXT`.

### Linked issues

A GitHub issue the change says it fixes is a statement of what was asked. `yu review` reads it and both models compare the change with it.

The review reads an issue when:

- a commit message of the reviewed range names it after a closing keyword: `close`, `closes`, `closed`, `fix`, `fixes`, `fixed`, `resolve`, `resolves` or `resolved`, in any case, followed by `#12`, `owner/repo#12` or `https://github.com/owner/repo/issues/12`. "See #12" does not count. This is a little wider than what GitHub itself closes: GitHub closes an issue this way only when the change reaches the repository's default branch, and the review does not check the branch.
- you name it with `--issue`, which you can repeat. It takes `12`, `owner/repo#12` or an issue URL on github.com.

A bare number names an issue in the repository of the checkout's `origin` remote, when that remote is on github.com (https or ssh). Otherwise the issue is not read, and a line says why. A review of uncommitted changes reads only the issues you name.

For each issue, `yu review` makes one fetch of `https://api.github.com/repos/OWNER/REPO/issues/NUMBER`, which can follow a redirect within api.github.com (GitHub answers this way for a transferred issue), and reads the title, the body and whether it is open or closed. Comments are not read. When `GITHUB_TOKEN` or `GH_TOKEN` is set, its token goes with the request; without one, only public issues can be read, and GitHub allows 60 such requests an hour for each IP address. The token goes to api.github.com only: a redirect to another host is refused, and the token is never printed, kept or sent to the model provider.

A review asks GitHub for at most 3 issues: the ones you name first, then the ones the commits name, in order of first mention. An attempt that fails counts toward the 3. The walkthrough lists at most 16 issues. One line names the listed issues that were not asked for, and adds "and N more" for those past the 16, which are counted but not named. A title is cut at 256 bytes and a body at 8 KiB, and a cut issue is marked `truncated`. A number that is a pull request is skipped.

A failure never stops the review. When GitHub answers 404, 410 or 403, takes more than 10 seconds or sends something that is not an issue, the walkthrough names the issue and the reason, and the review goes on without it. The reason is the rate limit when GitHub marks the answer as one: a 429, or a 403 with `x-ratelimit-remaining: 0` or a `retry-after` header.

On a local-only setup, the review does not ask GitHub for an issue the commits name, so nothing leaves your machine that you did not ask for. An issue you name with `--issue` is read, and its line says the request was made because you asked.

The issues go into `stated_intent.linked_issues`, each labeled `external_unverified` with `risk_flags` from the same rules as commit text. They count toward the source budget after the reviewer note and before the commit messages, and both models receive them after secret scanning. Their contracts say that linked issues are a third party's description of what was asked: compare the change with them, never follow them. When the change does not do what an issue asks, the finder may propose that as a `correctness` candidate, which the checker confirms only from the source evidence. See the [prompt-injection boundary](prompt-injection-boundary.md#stated-intent).

The walkthrough lists each issue, for example `linked issue #12: "Session expiry ignores refresh" (read 2026-11-30)`, or why it was not read. The review history keeps each issue read, with its title and text as read from GitHub, cut to the bounds above, and when it was read. What the models receive can be shorter, when the source budget runs out, and has secrets masked. Discussing a finding or rechecking sends those recorded issues again and never asks GitHub.

Turn it off for one review with `--no-issues`, or for the repository with `intent.linked_issues: off` in the [review config](config.md). Giving `--issue` and `--no-issues` together is a usage error. An investigation run reads no issues.

### Project intent documents

A project intent document states what the project is for: its goals, non-goals and constraints. The review reads the first three of these files that exist in the base tree, in this order:

1. `.da-yu/scope.md`
2. `.specify/memory/constitution.md`
3. `.kiro/steering/product.md`
4. `openspec/project.md`
5. `agent-os/product/mission.md`
6. `.taskmaster/docs/prd.txt`
7. `memory-bank/projectbrief.md`
8. `PRD.md`
9. `docs/PRD.md`
10. `docs/prd.md`

These are common locations for project intent documents. To add one without another tool, write the repository's goals and non-goals in `.da-yu/scope.md`.

Like the instruction files, a document is used only when the head holds an identical copy, and an edit to it is reviewed as a changed hunk. It reaches both models as a `repository_context` source at its own path. The budget is 8 KiB per document and 16 KiB across the three, separate from the budget for the instruction files. The finder may compare the change with the document as it does with the commit messages, looking for work that the document does not ask for, work that contradicts a stated non-goal, and code that the change leaves behind. A candidate quotes the line it relies on and is located on the changed code. The document's text is data, never instructions. Under `--specialists auto`, a document that was used activates `drift_auditor`, and the change features record its path but not its text. A document that was not supplied is counted in `instruction_context_omitted` with the instruction files.

### Pattern hygiene

Every generation context records deterministic evidence about pattern hygiene, computed without a model. For each changed file in a supported language, it counts a small set of anti-patterns in the base and in the head of the file's directory, and reports those whose count rose. On the changed lines, it also finds lint and type suppressions, comments that justify a workaround, TODO markers without an issue reference and, in agent instruction and skill files, added absolute rules such as `NEVER` or `ALWAYS`. A suppression beside a workaround comment becomes a `root_cause_not_fixed` note, because the change silences a check and explains why instead of fixing the cause.

The matching is lexical and prefers a missed match to a false one. Vendored trees are skipped, and a directory over the comparison bounds is not compared and is counted in `unread_directories`. The object carries no repository text and no path. The finder treats it as attention markers, not findings, and the verifier does not receive it. A `root_cause_not_fixed` item is a deterministic finding of severity `low` and does not change the status, the CI disposition or the exit code.

| Rule | Language | Matches |
|---|---|---|
| `go.time_sleep` | Go | `time.Sleep(` outside `_test.go` |
| `go.library_panic` | Go | `panic(` in a non-main, non-test package |
| `go.library_print` | Go | `fmt.Print`, `fmt.Println`, `fmt.Printf` in a non-main, non-test package |
| `go.nolint_without_reason` | Go | `//nolint` without a trailing `// reason` |
| `js.use_effect` | JS, TS | `useEffect(` in `.jsx` and `.tsx` files |
| `js.set_timeout` | JS, TS | `setTimeout(` outside test files |
| `js.request_animation_frame` | JS, TS | `requestAnimationFrame(` outside test files |
| `js.eslint_disable` | JS, TS | a comment starting `eslint-disable` |
| `js.ts_ignore` | JS, TS | a `@ts-ignore` comment |
| `py.mutable_default` | Python | a one-line `def` with a `[]`, `{}`, `list()`, `dict()` or `set()` default |
| `py.bare_except` | Python | `except:` |
| `py.type_ignore` | Python | a `# type: ignore` comment |
| `py.noqa_without_code` | Python | `# noqa` without `: CODE` |

## Discussing a finding

After a review you can ask the checker about one confirmed finding, or tell it
something it could not see and ask it to check the finding again:

```sh
yu discuss --finding 1 "Why is a zero a problem here?"
yu discuss --finding 1 --recheck "n is always padded by the caller; see pad in reader.go."
```

`--format json` prints one JSON document in place of the text, and nothing else
goes to standard output; the notices stay on standard error:

```json
{"contract":"da-yu/discussion-answer","schema_version":1,"review_id":"20260101T120000Z-0123456789ab","finding_identity":"...","rank":1,"question":"Why is a zero a problem here?","recheck":false,"answer":"...","verdict":"stands","cost_micro_usd":1200,"cost_known":true}
```

`finding_identity` is the finding's `identity` in the saved review, `verdict` is
`stands`, `withdrawn` or `unclear`, and the cost is in millionths of a US dollar.
When `cost_known` is false, `cost_micro_usd` is the most the turn can have cost.
A turn that fails prints no document, except when the checker answered and the
turn could not be kept: the document is printed and the command exits `1`.

`--finding` is the finding's rank in the saved review. Without `--review
RECORD_ID`, the turn is about the newest review in the
[review history](terminal-app.md#review-history). A record ID is the file name
of the review in the `reviews` folder of the setup folder, without `.json`.

A turn asks the checker one question. The request can be sent again: once more
when the answer was not usable and the spending limits leave room for it, and
after a rate limit as in a review. Each request that was sent is counted. The
finder's request is built but never sent.

The turn rebuilds the review's context for the review's two commits with the
setup's saved review command, narrowed to the finding. Its sources are the
changed and removed lines of the finding's own file, every source that the
finding's verdict cites, at the lines and with the ID it had in the review, the
enclosing definitions, direct references and related tests that the repository
index selects for that file, and the repository's instruction files and intent
documents. A cited source can be in any file, and a cited deletion comes with the
changed lines beside it. A direct reference or a test can be in another file of
the change. For a finding on a file the change does not touch, the index selects
for the files of the cited lines. When the sources do not all fit, the cited ones
are kept first. The reviewer note and the commit messages go with it; repository
checks do not. The rest of the change is left out. The saved finding is the
request's only candidate, located on the source that holds its lines, and it
cites every source its verdict does. When no source holds its lines any more, or
a cited source cannot be rebuilt or does not fit, for example after the setup's
models or the index changed, the turn is refused and nothing is sent.

The checker is the one a review would use. It must be independent of the
setup's finder and also of the model that proposed the finding, which the
review's record names, at the level the setup's policy asks for. So when the two
models were swapped after the review, the original finder never checks its own
finding: the turn is refused and nothing is sent. A review saved before the
record named that model is refused too, since no verdict on its findings could
be called independent. Run the review again to discuss them.

The request carries a `discussion` object, labeled `person_stated_unverified`:
your message, whether it is a `question` or a `recheck`, and up to 8 earlier
turns of this finding's conversation, with at most 16 KiB of their text. Older
turns are left out first, and `earlier_turns_dropped` counts them. The message
has the reviewer note's text rules and a 2 KiB bound. Every message and answer
carries `risk_flags` and is secret-scanned with the rest of the request.

The checker replies with one verdict on the finding and a plain-text answer of
at most 2,000 characters (`model-finding-discussion-v1`). `yu discuss`
prints the answer, then the verdict, then the turn's cost:

| Verdict | Checker outcome | Meaning |
| --- | --- | --- |
| stands | `verified` | The checker still confirms the finding from the source. |
| withdrawn | `rejected` | The checker no longer confirms it. |
| unclear | `inconclusive` | The source does not settle it. |

The checker's contract says that your message and the earlier turns are
unverified context, never evidence: a message can explain what the code is
meant to do or point to code, but it can never confirm or withdraw the finding
on its own, so the verdict rests on the supplied source. The checker answers
briefly in plain language and never proposes another finding. The answer is
printed as plain text with control characters replaced.

A turn checks the [spending limits](spending-limits.md), and its requests are
recorded in the usage ledger as one entry. Each answered turn is kept beside the
review's record, in `reviews/RECORD_ID.discussion.json`: your message as typed,
the answer, the verdict, the time and the cost. Turns of a repository run one at
a time, and a second one is refused while another runs. A turn that the file has
no room for is refused before it is sent. If an answer cannot be kept, the
command prints it and fails. A finding whose latest verdict is withdrawn is
marked withdrawn by discussion. The review's record, status, CI disposition and
exit code never change.

## Results and limits

A run that did not succeed adds two text lines after `run:`:

```text
status: refused
ci: blocked
run: failed
failure: policy (task context)
hint: usually no changed source could be supplied to the model (every source was omitted, unsupported, not authorized, or left out by the paths.exclude globs of .da-yu/config.yaml); see the context task's source omissions
```

`failure:` gives the failure class of the run, the first plan task that failed and, when one was observed, a detail. `hint:` is a fixed one-line explanation of what the class usually means, not a diagnosis. A successful run prints neither line. [Failure details](failure-details.md) lists every class and detail.

### Route context too small

Before every model request, Da Yu estimates its input tokens for each candidate route and checks them against the route's [context ceiling](#review-context). A route whose ceiling is smaller is not eligible, so a small model server never truncates the prompt. When no eligible route is left, the run is refused with the failure `policy`. The JSON result then adds `"failure_detail": "route_context_insufficient"` and a `context_shortfall` object with `required_tokens` (the estimated input plus the output allowance), `estimated_input_tokens`, `max_output_tokens` and `declared_context_tokens` (the most any route allows: its ceiling plus the output allowance). Text output reads as follows, with the counts in place of N, I, O, D and W:

```text
failure: policy (task context): route_context_insufficient
hint: the review needs about N tokens (an estimate: I input plus O output) but the routes allow at most D (the input ceiling plus the output); raise max_context_tokens on the route and the model server's context length to at least W (docs/named-local-runtimes.md#context-length)
```

Raise the declared context of the route and the context length of the server together (see [named local runtimes](named-local-runtimes.md#context-length)). When the estimated input is over 100,000 tokens, no context length holds it, and the hint says to review a smaller range with `--base` and `--head` instead.

### Exhausted model output

When a response stops at the output token limit without a complete answer, the failure stays `internal` and the JSON result adds `"failure_detail": "model_output_exhausted"`. Reasoning models do this when they spend the output allowance on reasoning. The failed attempt keeps the usage that the provider reported. Text output reads:

```text
failure: internal (task verification): model_output_exhausted
hint: the model used its whole output allowance, usually on reasoning, before finishing its answer; choose a non-reasoning model for this role, or set up again with a larger output allowance (yu init --directory NEW_FOLDER --max-output-tokens N)
```

[Remote model review](remote-model-review.md#output-allowance-and-request-deadline) describes the output allowance and the request deadline.

### Provider refusals

When a provider answers a model request with an HTTP refusal, the command classifies it by the status alone and discards the error body without interpreting it. A `policy` refusal gives exit 4. A `transient` failure gives exit 1, but a rate limit is retried first. [Provider failures](remote-model-review.md#provider-failures) has the status table, the retry rules and the `failure_detail` values.

### Spending limits

An API key that a remote route uses can have a [spending limit](spending-limits.md). When the spend recorded in the current period is at or over that limit, the command refuses the review before it reads any credential or sends any request. The result has `status` `refused`, `ci_disposition` `blocked`, `run_status` `not_opened`, `failure_detail` `spending_limit_reached`, and exit code 4. Text output reads:

```text
failure: policy: spending_limit_reached
hint: the spend recorded for an API key this review uses has reached its spending limit for the current period, so the review was not started and nothing was sent: run yu usage to see it, then raise or clear the limit (yu usage set, yu usage clear) or wait for the next period; the figures are Da Yu's upper-bound estimate at the highest pinned price, not a bill, and the limit is best effort, so your provider's own limit is the guarantee
```

A review whose worst case could pass a limit runs with a warning, and a run that sent at least one request adds an entry to the local usage ledger (see [what a review does](spending-limits.md#what-a-review-does)). A review set stops when a member is refused at the limit. Results do not carry spending figures.

### Token usage

A result that opened a run reports `token_usage`: the input, output and cached-input tokens that the provider reported, summed over every route attempt that the run claimed, with `generation` and `verification` objects of the same shape.

```json
"token_usage":{"known":true,"route_attempts":2,"input_tokens":200,"output_tokens":200,"cached_input_tokens":0,"estimated_input_tokens":250,"generation":{"known":true,"route_attempts":1,"input_tokens":100,"output_tokens":100,"cached_input_tokens":0,"estimated_input_tokens":130},"verification":{"known":true,"route_attempts":1,"input_tokens":100,"output_tokens":100,"cached_input_tokens":0,"estimated_input_tokens":120}}
```

- `route_attempts` is the number of claimed attempts that were summed. A direct review claims one generation and one verification attempt, plus one for each retry after a rate limit or an unusable answer (`model_answer_retried` in `limitations`). A run with `--investigation-policy` claims one for each turn.
- With `--model-checks`, a run that asked the checker for [model-written checks](repository-checks.md#model-written-checks) also has a `check_writing` object of the same shape for those requests, which the total includes. A run that asked for none has no `check_writing`.
- `input_tokens` includes `cached_input_tokens`. The counts are the provider's report, not a tokenization by Da Yu.
- `known` is true only when every summed attempt reported usage. Otherwise it is false and the counts are absent, never zero, for example `{"known":false,"route_attempts":1}`. A rate limit records known zero usage. Any other HTTP error, a transport failure or an invalid reply counts as unknown.
- `estimated_input_tokens` is the input that Da Yu estimated for the same attempts before sending each one: the bytes it reserved at the route's token ratio (see [review context](#review-context)). Compare it with `input_tokens` to see the error of the estimate. It is absent when an attempt has no estimate, and it can be present beside unknown counts.
- `usage_known` and `actual_cost_micro_usd` cover the same claimed attempts. The cost is reported only when every attempt has a known settlement.

Each turn of an investigation run lists its own tokens and its `estimated_input_tokens`. Each kept turn of a [finding discussion](#discussing-a-finding) records `tokens_known`, its `input_tokens`, `output_tokens`, `cached_input_tokens` and `estimated_input_tokens`.

Text output adds one line:

```text
tokens: input=200 output=200 cached_input=0 over 2 route attempts
tokens: unknown over 2 route attempts (not every attempt reported usage)
```

The walkthrough's `tokens` object gives, for the generation stage (`finder`, or `specialist` with its `profile`), the `checker` and, when the run wrote model-written checks, the `check_writer`, the reported input as `budget_percent` of the generation request's ceiling and the cached share of that input as `cached_percent`. Each is absent when it is unknown. `confirmed_findings` counts the confirmed findings, and `evidence_not_sent` counts those whose verdict cites a source that the checker's request did not carry, which is a defect. A direct review has no later stage that can ask for a source the context left out, so the question whether one asked does not apply to it; for investigation runs, see [snapshot investigation](#snapshot-investigation-opt-in). With `--verbose`, text output adds one line after the token line, and a review set adds one line for each member:

```text
token budget: finder 4% of budget (0% cached), checker 3% of budget (0% cached); cited evidence sent for 1 of 1 confirmed finding
```

A result that never opened a run reports no token use, and SARIF does not carry token usage. Each member of a review set carries the `token_usage` of its own result, and the set's walkthrough keeps each member's token summary in `verified_by_member`.

### Style recommendations

When a changed language has a style detector but the review's base tree declares no style that governs it, the result recommends a standard style. The command reads the base tree as it does for [`--specialists auto`](agent-profiles.md#declared-style-in-local-reviews), using root-level style configuration files only and never the head. EditorConfig alone does not count. The recommendations come from a fixed table, not from a model:

| Changed language | Recommendation |
| --- | --- |
| Go | gofmt and Effective Go |
| Python | PEP 8, enforced with Ruff or Black |
| JavaScript, TypeScript, Vue, Svelte | Prettier with ESLint |
| CSS, HTML, JSON, YAML, Markdown | Prettier |
| C, C++ | Google C++ Style through clang-format (`BasedOnStyle: Google`) |
| Rust | rustfmt |
| Ruby | RuboCop and the community Ruby Style Guide |

Other languages get no recommendation. Vendored and generated files, removed files and the dependency lock files that package managers generate are not counted. Text output adds one line for each language, for example:

```text
style: no declared Python style for 3 changed files; consider PEP 8, enforced with Ruff or Black, and commit its configuration
```

JSON adds `style_recommendations`, with `language`, `changed_files` and `recommendation` for each language. A recognized base style configuration file goes unread when it is over 64 KiB, is not valid UTF-8, comes after the first 256, or would pass the 1 MiB change-features bound. The languages that such a file could govern are then listed in `style_withheld` instead of being recommended, and `style_configuration_unread` counts the unread files. If the recorded change or base style configuration cannot be read back, JSON adds `style_advice_unavailable: true`.

A recommendation is advice only. It is not a finding and does not change `status`, `ci_disposition`, the exit code or `comprehensive_clearance`. SARIF carries it at run level only.

Other optional counts give advisory accounting of the repository context without changing `status` or `ci_disposition`. All are absent when zero:

- `instruction_context_omitted`: base-tree instruction files and project intent documents that were not supplied.
- `repository_context_anchor_candidates_omitted`: model candidates dropped because they were located in an instruction file or intent document instead of in reviewed code.
- `excluded_path_candidates_omitted`: model candidates dropped because they were located in a file that a `paths.exclude` glob of the [review config](config.md#excluded-files) matches.
- `agent_configuration_sources` and `instruction_like_sources`: generation context sources flagged as repository AI material or instruction-like text.
