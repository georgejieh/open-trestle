# GitHub pull-request review

There are two ways to run Open Trestle on a GitHub pull request. They differ in setup, state and who posts. Only the Actions path posts results to the pull request.

| | GitHub Actions path | Daemon and GitHub App path |
| --- | --- | --- |
| What runs | `trestle review` inside a workflow job, through the action in `action.yml` | `trestled` with webhook ingress, source acquisition and local workers |
| Who posts | Existing tools: `github/codeql-action/upload-sarif` and `reviewdog`, using the job's own `GITHUB_TOKEN`, and the job summary | Nobody. The daemon does not publish reviews to GitHub. Read results through the daemon API, the console, MCP or LSP |
| State | None. Each job makes one foreground, short-lived run | Durable runs and journals under the daemon's state directory |
| Setup | A workflow file that uses the action, and a provider secret | A GitHub App for webhooks and read-only source access, a webhook endpoint with its secret, and the daemon's source and runtime configuration |
| Output | SARIF (code scanning alerts), inline review comments and a job summary | Run receipts and review diagnostics |
| Fork pull requests | Not supported (no secrets, read-only token) | Not supported (the planner accepts only pull requests whose base and head are the configured repository) |

The action has not run on GitHub yet. An earlier example workflow that built `trestle` from source and ran the review directly did run on a GitHub-hosted runner in a private repository, except for its `upload-sarif` step. The daemon path has not run against GitHub. Open Trestle ships no GitHub App of its own, so on the daemon path you register an App on your own account and run the daemon yourself.

Use the Actions path to try Open Trestle on a repository you control without a server. Use the daemon path when you need durable runs, as described in [webhook ingress](webhook-ingress.md) and [source acquisition](github-source-acquisition.md).

## Which changes are reviewed

Both paths review a pull request the way GitHub presents it: from the merge base of `pull_request.base.sha` and `pull_request.head.sha` up to the head. The Actions path computes the merge base with `git merge-base` in the checkout. The daemon path plans a `source-base` task that reads GitHub's merge base with one compare request and then acquires that commit. Because of this, commits merged into the base branch after the branch point are never reported as reverse changes.

On the daemon path, a run fails in two cases:

- If the head equals the base or is already contained in it, the run fails with policy and the recorded reason `nothing_to_review`.
- If GitHub does not report a merge base, the run fails with `merge_base_unavailable`. This includes commits that share no history, because GitHub answers that compare with "not found".

The daemon does not fall back to reviewing `base.sha` directly.

## How the Actions path fits together

A workflow uses the action after `actions/checkout`:

```yaml
- uses: actions/checkout@SHA
  with:
    fetch-depth: 0
    ref: ${{ github.event.pull_request.head.sha }}
    persist-credentials: false
- uses: georgejieh/open-trestle@v0.1.0-alpha.1
  id: review
  with:
    generation-model: MODEL_A
    verification-model: MODEL_B
  env:
    OPEN_TRESTLE_PROVIDER_OLLAMA_CLOUD: ${{ secrets.OLLAMA_API_KEY }}
```

1. `actions/checkout` runs with `fetch-depth: 0`, so the head, the base branch tip and the history between them are all present.
2. The action checks the runner, its inputs and the key variable. It refuses an empty key, an unsupported runner and the `pull_request_target` event, each with a message.
3. It installs the release with the install script of its own checkout (`install.sh` on Linux, `install.ps1` on Windows). The script checks the archive against `SHA256SUMS` and runs `trestle build-info`. See [install](install.md). A plain `go build` pins no secret scan helper and refuses every review, so the action installs a release, which includes one.
4. It runs `trestle init --no-input` into a folder under `RUNNER_TEMP`, then `trestle review --base MERGE_BASE --head HEAD_SHA --format sarif --exit-code-policy findings`. `MERGE_BASE` is `git merge-base` of `github.event.pull_request.base.sha` and `head.sha`. The API key stays in the environment variable `OPEN_TRESTLE_PROVIDER_OLLAMA_CLOUD` (or `OPEN_TRESTLE_PROVIDER_OPENROUTER`), which the caller sets with `env` from a secret. It is not an input and is not on a command line.
5. It writes the job summary and an escaped copy of the SARIF for reviewdog, sets the outputs `output-file`, `exit-code`, `finding-count`, `run-succeeded` and `reviewdog-file`, and fails the job from the review status.

The workflow uploads the SARIF only when `run-succeeded` is `true`, because uploading the empty result of a refused or failed run could close open alerts for the same category. The upload sets `sha` to the pull request head and `ref` to `refs/pull/<number>/head`, because `upload-sarif` would otherwise use `github.sha`, the temporary merge commit. These inputs follow the `upload-sarif` documentation and have not been verified on a live run.

The workflow then posts inline comments with reviewdog. reviewdog only comments on lines inside the pull request diff; other findings remain in code scanning and in the job summary. The job summary and reviewdog's comments are both GitHub Markdown, so the action escapes the finding text, fix guidance and paths with `action/trestle-markdown.jq`, which follows the rules of `--format markdown`. The summary is rendered through that module, and reviewdog reads the escaped copy (`reviewdog-file`). The SARIF for code scanning keeps the raw text.

The workflow, the inputs and outputs, and the caveats are in [`examples/github-actions/open-trestle-review.yml`](../examples/github-actions/open-trestle-review.yml) and its [README](../examples/github-actions/README.md). The SARIF mapping and the exit policy are specified in [local model review](local-model-review.md#headless-ci-use).

## Fork pull requests and secrets

GitHub gives `pull_request` workflows from forks no repository secrets and a read-only token. The key variable is then empty, and the action stops with a message that says so. The example workflow skips fork pull requests.

Do not switch to `pull_request_target` to work around this. That event runs with secrets, and the action would send code from the fork to the model provider and run it through the repository checks. The action refuses that event.

## What a green job means

`--exit-code-policy findings` exits 0 when the review ran to completion and found no verified high or critical finding. Under this policy, the following do not fail the job:

- Medium and low findings.
- Pre-existing findings, which are on unchanged lines that the change provably cannot reach (marked `trestlePreExisting` in the SARIF). A high or critical finding on unchanged lines that the change may affect (marked `trestleUnprovenOrigin`) still fails the job.
- Coverage gaps.

All three still appear in the SARIF and in the summary, listed in rank order.

A green job does not mean the change is clear. Abstentions and omitted source are listed as limitations in the SARIF, and `comprehensive_clearance` is always false. A job fails if it could not run the review, for example because the review was refused, the change was unreadable, a secret was missing or the provider failed.

## Status

The status of the Actions path:

- Tested offline in the repository tests, against synthetic model transports and inputs: the SARIF projection, the fingerprints, the exit policy, the diagnostics for shallow and partial checkouts, that the example workflow and `action.yml` parse as YAML, and that the `jq` module for the summary and reviewdog escapes text the way Open Trestle's Markdown renderer does.
- Run on GitHub: the action has not run. An earlier example workflow that built the packaged binary from source ran on a GitHub-hosted `ubuntu-24.04` runner in a private repository with the `openrouter-zdr` provider. The install, the setup, the review with repository checks, the reviewdog comments and the job summary worked. The `upload-sarif` step has not run, because that repository had no code scanning.
- The action's release install, its Windows path and the Windows repository checks are untested. The releases are unsigned, so the install checks a SHA-256 and not a signature.
- Source and findings are sent to the model provider you configure; see [privacy](privacy.md).
