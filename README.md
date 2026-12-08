<p align="center">
  <img src="docs/assets/banner.svg" alt="Da Yu: code review that tests a change before a model judges it" width="880">
</p>

<p align="center">
  <a href="https://github.com/georgejieh/da-yu/actions/workflows/verify-runtime.yml"><img src="https://github.com/georgejieh/da-yu/actions/workflows/verify-runtime.yml/badge.svg?branch=main" alt="CI status"></a>
  <a href="https://github.com/georgejieh/da-yu/releases"><img src="https://img.shields.io/github/v/release/georgejieh/da-yu?include_prereleases&sort=semver&label=release" alt="Latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/georgejieh/da-yu" alt="License: Apache 2.0"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/georgejieh/da-yu" alt="Go version"></a>
  <a href="docs/platforms.md"><img src="https://img.shields.io/badge/platforms-Linux%20%7C%20Windows-22343b" alt="Platforms: Linux and Windows"></a>
</p>

<p align="center">
  <a href="#install"><img src="https://img.shields.io/badge/Install-1c5da8?style=for-the-badge" alt="Install"></a>
  <a href="docs/getting-started.md"><img src="https://img.shields.io/badge/First%20review-347158?style=for-the-badge" alt="First review"></a>
  <a href="docs/commands.md"><img src="https://img.shields.io/badge/Commands-22343b?style=for-the-badge" alt="Commands"></a>
  <a href="docs/README.md"><img src="https://img.shields.io/badge/Docs-22343b?style=for-the-badge" alt="Documentation"></a>
</p>

Da Yu is an open-source agent harness built for one job: reviewing
code. It is a complete runtime of its own, with its own repository index,
sandbox, model routing, secret scanning and spending limits, and every part of
it is tuned for review.

It indexes the repository, works out what a change touches, runs the
repository's own tests on the change in a sandbox when you allow it, and only then asks a model
to look for problems. A second model, ideally from a different family, checks
every problem before you see it.

It runs in your terminal, in CI and in VS Code, with the model providers you
choose, including models on your own hardware.

<p align="center">
  <img src="docs/assets/terminal.svg" alt="The findings screen of the Da Yu terminal app: two confirmed findings ranked HIGH and MEDIUM, and the first open with its code, suggested fix and proof" width="880">
</p>

<p align="center">
  <img src="docs/assets/web-ui-home.png" alt="The home page of the Da Yu web UI: the branch under review, recent reviews with their results and cost, the setup and spending this month" width="880">
</p>

<p align="center">
  <img src="docs/assets/web-ui-review.png" alt="A review running in the Da Yu web UI: three stages done, two running and one waiting, and the state of each of the four reviewers" width="880">
</p>

## Install

Linux (amd64):

```sh
curl -fsSL https://georgejieh.dev/da-yu/install.sh | bash
```

Windows (amd64), in PowerShell:

```powershell
irm https://georgejieh.dev/da-yu/install.ps1 | iex
```

Then, in the Git repository you want reviewed:

```sh
yu init      # guided setup: where the two models run, and an API key if needed
yu review    # review your branch, or its last commit if the branch has none of its own
yu           # the terminal app: setup, reviews and findings
```

`yu review` reviews the commits on your branch since it left the default
branch. When there are none, it reviews the last commit. Other flags pick the
last commit (`--last-commit`), two commits (`--base A --head B`), or your
uncommitted (`--uncommitted`) or staged (`--staged`) changes.

The current releases are unsigned pre-releases. [Install](docs/install.md)
says what the scripts do and how to build from source, and
[getting started](docs/getting-started.md) follows a first review from start
to finish.

## How a review runs

<p align="center">
  <img src="docs/assets/review-flow.svg" alt="Seven stages in order: indexing, repository checks, preparing, finding problems, checking findings, model-written checks and finishing" width="880">
</p>

1. **Indexing.** Da Yu reads the repository: its symbols, who calls what,
   its tests and its CI configuration.
2. **Repository checks.** With your consent, it runs the repository's own
   tests on the base commit and on your change, in a sandbox with no network.
   A test that passed before and fails now is reported as a fact, not an
   opinion.
3. **Preparing.** It gets the review and the secret scanner ready.
4. **Finding problems.** One model looks for problems, with the changed code,
   its callers and the test results in front of it.
5. **Checking findings.** A second model, ideally from a different family,
   checks each problem against the source and rejects what it cannot confirm.
6. **Model-written checks.** With `--model-checks`, the checker writes a test
   for the top confirmed findings.
7. **Finishing.** Da Yu ranks the findings, merges duplicates and writes the
   result.

The [design rationale](docs/rationale.md) explains the order and why the
second model should come from another family.

## What you get

| | |
| --- | --- |
| 🧪 **Tested before judged** | With your consent, the repository's tests run on base and head before any model call. See [repository checks](docs/repository-checks.md). |
| 🔁 **Two models** | One model proposes and a different one verifies; a model from another family is recommended. Only confirmed problems are reported, ranked, with duplicates merged. |
| 🧭 **Scope and leftovers** | A review compares the change with what it says it does and with the project's own intent documents, and points out unrequested scope and leftover code. See [specialist profiles](docs/agent-profiles.md). |
| 📌 **Proof you can run** | With `--model-checks`, the verifier writes a test for a confirmed problem. It is kept only if it fails on your change and passes, or cannot be built, on the base commit. |
| 🔌 **Your models** | OpenRouter, Ollama Cloud and OpenCode Go, your ChatGPT plan with "Continue with ChatGPT" in `yu init` and no API key, or a local server: Ollama, llama.cpp, vLLM, LM Studio and other OpenAI-compatible servers. See [keys](docs/keys.md). |
| 🔒 **Private by default** | The source in every review request that leaves your machine is scanned for secrets twice before it is sent. No telemetry. See [privacy](docs/privacy.md). |
| 💸 **Spending limits** | Set a limit per API key. Da Yu warns as you approach it and refuses a review once the recorded spend reaches it. The limit is best effort. See [spending limits](docs/spending-limits.md). |
| 💬 **Discuss a finding** | `yu discuss` asks the checker about a finding, or asks it to check the finding again with your context. The terminal app does the same with `a`. See [discussing a finding](docs/local-model-review.md#discussing-a-finding). |
| 🗂 **Tracked findings** | A confirmed finding keeps its key in later reviews. `yu findings` lists, ignores and reopens them. See [review state](docs/review-state.md). |
| 📄 **Output for people and tools** | Text in the terminal, or JSON, SARIF and Markdown. See [review output](docs/local-model-review.md). |
| 🤖 **For coding agents** | `yu brief` prints a review as Markdown for an agent to work from, and `yu agent install` adds a skill that has the agent run reviews itself. See [brief](docs/brief.md) and [review skill](docs/agent-skill.md). |
| 🔧 **Setup and upkeep** | `yu keys` saves and removes keys, `yu usage` shows spending, `yu doctor` checks the install and setup and names the fix, and `yu update` updates the packaged Linux install. See [commands](docs/commands.md). |
| 🧩 **Where you work** | The [terminal app](docs/terminal-app.md) and the [web UI](docs/web-ui.md) start reviews and show the findings with their code, and the [desktop app](docs/desktop-app.md) shows the web UI in its own window. [VS Code](docs/vscode.md) shows findings in the Problems panel, and the [GitHub Action](examples/github-actions/README.md) reviews each pull request. `yu mcp` serves reviews to MCP clients ([MCP](docs/mcp.md)) and `yu lsp` serves findings to editors ([LSP](docs/lsp.md)). |

## Languages

Da Yu reads source at the level of its syntax tree for:

`Go` `Python` `JavaScript` `TypeScript` `TSX` `Java` `C` `C++` `C#` `Rust` `Swift` `PHP` `Ruby` `HTML`

TSX counts as TypeScript below. What each language gets:

| Capability | Languages |
| --- | --- |
| Syntax analysis, reference graph, removed-lines context, specialist routing | all |
| Test file naming, test framework detection, dependency manifests | all but HTML |
| Value-level tracking of where a variable, constant or function is used | Go |
| Semantic impact: changed declarations and public API | Go |
| Repository test runs | all but HTML |
| Linters | all, when the repository configures one |
| Known advisories in the package versions a change brings in | all but C, C++ and HTML, which have no ecosystem data |
| Model-written tests | Go, Python |
| Pattern hygiene | Go, Python, JavaScript, TypeScript |
| Style guidance | Go, Python, JavaScript, TypeScript, HTML |

The other languages are being brought up to the same depth. This table is
`syntaxanalysis.ParityTable`, and its test checks every supported cell against
a small repository in that language. See
[syntax analysis](docs/syntax-analysis.md) and
[repository checks](docs/repository-checks.md).

Repository checks also lint GitHub Actions workflows, Dockerfiles, shell
scripts, SQL and Terraform files with actionlint, hadolint, shellcheck,
sqlfluff and tflint.

## Status

Da Yu is in pre-release on Linux and Windows (amd64). macOS builds but
is not supported; see [platforms](docs/platforms.md).

Not built yet:

- A signed release. The install scripts download unsigned pre-releases, and a
  checksum shows only that a download matches the release.
- Installers for the desktop app. [Build it from source](docs/desktop-app.md#install) for now.
- Syntax analysis for game-engine languages.

The [roadmap](docs/roadmap.md) lists what is next, and the
[changelog](CHANGELOG.md) lists what changed.

## Documentation

| | |
| --- | --- |
| [Getting started](docs/getting-started.md) | Setup and a first review |
| [Commands](docs/commands.md) | Every command and flag |
| [Review output](docs/local-model-review.md) | Results, ranking and specialists |
| [Troubleshooting](docs/troubleshooting.md) | What each message means; start with `yu doctor` |
| [All pages](docs/README.md) | The full index, grouped by task |

## Contributing

Contributions are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md) before
opening a pull request, and report security problems privately as described in
[SECURITY.md](SECURITY.md).

## License

[Apache License 2.0](LICENSE) · attribution in [NOTICE](NOTICE)
