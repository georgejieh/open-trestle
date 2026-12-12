# GitHub Actions example

`da-yu-review.yml` is an example workflow that runs the Da Yu
action (`action.yml` at the root of this repository) on each pull request. The
action writes a SARIF file, a job summary and outputs. The workflow reports the
findings two more ways: it uploads the SARIF to code scanning with
`github/codeql-action/upload-sarif`, and it posts inline pull-request comments
with `reviewdog`. Da Yu posts nothing to GitHub itself.

Status: the action has not run on GitHub yet. An earlier version of this
example, which built `yu` from source and ran the review directly, ran on a
GitHub-hosted `ubuntu-24.04` runner. See
[GitHub pull-request review](../../docs/github-pr-review.md).

## Before you copy it

1. Set the models. `generation-model` and `verification-model` must be two
   different models your provider account can use. The action refuses to run
   while either still begins with `YOUR_`.
2. Add the secret. Add the repository secret `OLLAMA_API_KEY`. The workflow
   passes it to the step as `DA_YU_PROVIDER_OLLAMA_CLOUD`. For
   `openrouter` or `openrouter-zdr`, set `provider` and pass the secret as
   `DA_YU_PROVIDER_OPENROUTER` instead. Check your provider's terms
   before you send private code.
3. Choose the version. `uses: georgejieh/da-yu@v0.1.0-alpha.1` installs
   release `0.1.0-alpha.1`. Use a tag or a full commit SHA, not a branch. At a
   commit SHA or a branch, the action installs the release it pins, which is
   `0.1.0-alpha.1`; set the `version` input to choose another.
4. Pin the other actions. `actions/checkout` is pinned to the commit that this
   repository's workflows use. `github/codeql-action/upload-sarif` and
   `reviewdog/action-setup` appear with major-version tags so that the file is
   readable; replace each with a full commit SHA.
5. Check code scanning. `upload-sarif` needs code scanning to be enabled (free
   for public repositories; GitHub Code Security for private ones). Delete that
   step and the `security-events: write` permission if you do not use it.
   Delete the two reviewdog steps if you do not want inline comments. If you
   then lower `pull-requests: write` to `pull-requests: read`, check that the
   issues the pull request closes are still listed.
6. Keep `issues: read`. The review reads the issues the pull request closes
   with the workflow's `GITHUB_TOKEN`. The permissions the example grants
   (`contents: read`, `issues: read`, `pull-requests: write`) are enough for
   issues in the same repository. That token reaches only the workflow's own
   repository, so an issue in another private repository is not read and shows
   as not found; `issues: read` does not change that. Set
   `linked-issues: false` and delete `issues: read` if you do not want issues
   read.

## Inputs

| Input | Default | Meaning |
| --- | --- | --- |
| `generation-model` | required | The model that proposes findings. |
| `verification-model` | required | The model that checks them. It must differ. |
| `provider` | `ollama-cloud` | `ollama-cloud`, `openrouter` or `openrouter-zdr`. |
| `version` | the action's tag, else `0.1.0-alpha.1` | The release to install. |
| `specialists` | empty | Empty keeps `yu init`'s default, `auto`: the general review, then up to three specialist reviews, each a paid model run. `none` runs the general review only. |
| `repository-checks` | `true` | Runs the repository's tests in a sandbox on base and head. On Linux it runs `sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0` first, which stays in effect for the job. `false` skips the tests and leaves that setting alone. |
| `base`, `head` | the pull request's | The commits to review. The review starts at their merge base. |
| `format` | `sarif` | `sarif`, `markdown`, `json` or `text`. The summary is written for `sarif` and `markdown`. |
| `output-file` | a file in the runner's temporary folder | Where to write the output. |
| `fail-on-findings` | `true` | `true` fails the job unless the review exits 0. `false` fails it only when the review did not run to completion. |
| `working-directory` | `.` | The folder in the checkout to run in. |
| `linked-issues` | `true` | Reads the issues the pull request closes (at most 3) and its title and description, and gives them to both models as stated intent. `false` reads no issue. See [linked issues](../../docs/local-model-review.md#linked-issues). |

## Outputs

| Output | Meaning |
| --- | --- |
| `output-file` | Absolute path of the output file. |
| `exit-code` | The exit status of `yu review`. See [exit codes](../../docs/exit-codes.md). |
| `finding-count` | The number of verified findings. SARIF only. |
| `run-succeeded` | `true` when the SARIF run status is `succeeded`. SARIF only. |
| `reviewdog-file` | A copy of the SARIF with message text escaped for GitHub Markdown, for reviewdog. Empty unless the output is valid SARIF. |

## What the action does

- It checks the runner (Linux or Windows, amd64), the inputs, and that the key
  variable is not empty. It stops with a message otherwise. It refuses the
  `pull_request_target` event.
- It computes the review base as the merge base of `base` and `head`, the
  comparison GitHub shows for the pull request. That needs the history, so use
  `actions/checkout` with `fetch-depth: 0`.
- It installs the release with this repository's `install.sh` (Linux) or
  `install.ps1` (Windows), at the same ref as the action. The scripts check the
  archive against the release's `SHA256SUMS` and run `yu build-info`. See
  [install](../../docs/install.md). The release is unsigned, so the checksum
  shows only that the download matches the release's files.
- It runs `yu init --no-input` into a folder under `RUNNER_TEMP`, then
  `yu review --format FORMAT --exit-code-policy findings`. The key is read
  from the environment variable. It is never an input and is never on a command
  line.
- With `linked-issues` on, before the review it asks GitHub's GraphQL API for
  the first 3 issues the pull request closes, with the workflow's
  `GITHUB_TOKEN` in a header file, and passes each as `--issue OWNER/REPO#N`.
  It writes the pull request's title and description, with control characters
  removed and cut to 4 KiB, to a file passed as `--note-file`. This text comes
  from the pull request author, so it never goes into a shell line or a
  workflow expression, and `action/yu-pull-request.jq` keeps only well-formed
  issue references. When the list cannot be read, the job logs a warning and
  the review goes on. `yu review` then reads each issue itself with the same
  token. With `linked-issues: false`, it passes `--no-issues` and drops the
  token.
- It writes the job summary. For SARIF, `action/yu-markdown.jq` escapes
  finding text, fix guidance and paths, so model output cannot open a link,
  mention anyone or inject HTML. A repository test checks the module against
  Da Yu's Markdown renderer.
- It writes the escaped copy of the SARIF for reviewdog next to the output file.
  The example workflow installs reviewdog and posts the comments, as before.
- It fails the job from the review status, after the summary is written.

Every step uses `bash`. Hosted Windows runners include Git Bash, so the same
scripts run on both systems, and `install.ps1` is called as a file.

## Fork pull requests

Pull requests from forks get no repository secrets and a read-only token. The
action fails at its first step with a message when the key variable is empty,
and the example workflow skips fork pull requests. Do not use
`pull_request_target` to get around this: it runs with secrets, and the action
would send code from the fork to a model provider and run it through the
repository checks. The action refuses that event.

## Limits worth knowing

- reviewdog comments only on lines inside the diff (`-filter-mode=added`). Other
  findings stay in code scanning and the summary.
- Finding text and fix guidance are model output. The claim was verified, but the
  category and the fix were not.
- A passing job is not a clearance. `yuComprehensiveClearance` is always
  `false`, and the SARIF lists limitations, abstentions and omitted source. See
  [what a green job means](../../docs/github-pr-review.md#what-a-green-job-means).
- Pushing again cancels the in-flight review (`concurrency`). The provider bills
  the cost that was already incurred.
