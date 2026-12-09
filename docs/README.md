# Documentation

This index groups the documentation by what you want to do. Da Yu has
one unsigned pre-release so far, and each page describes what the code does
today. The roadmap, under Contribute, says what is built, what is next and
what is out of scope.

## Start

- [Install](install.md): the one-line install scripts, building from source, and the packaged Linux install.
- [Getting started](getting-started.md): `yu init` and your first review.
- [Updating](updates.md): `yu update`.
- [Platforms](platforms.md): what works on Linux and Windows, and where macOS stands.

## Use

- [Terminal app](terminal-app.md): run `yu` to start a review, watch it and read the findings next to their code.
- [Web UI](web-ui.md): `yu ui` shows the same in your browser.
- [Desktop app](desktop-app.md): the web UI in its own window on Linux and Windows.
- [API keys](keys.md): save, list and remove provider keys.
- [Spending limits](spending-limits.md): per-key limits and `yu usage`.
- [Review output and options](local-model-review.md): text, JSON, SARIF and Markdown results, ranking, the walkthrough and specialists.
- [Severity](severity.md): what critical, high, medium and low mean, who sets a finding's level and when Da Yu lowers it.
- [Review config](config.md): `.da-yu/config.yaml`, the settings a repository commits for its reviews, and `yu config check`.
- [Review state](review-state.md): the finding keys that later reviews keep, and `yu state`.
- [Learnings](learnings.md): `yu learn` keeps notes on how you want reviews done, which later reviews give the finder.
- [Brief for a coding agent](brief.md): `yu brief` prints a review's findings as Markdown to hand to a coding agent.
- [Review skill for a coding agent](agent-skill.md): `yu agent install` teaches Claude Code, Cursor, Codex or Gemini CLI to run a review and act on its brief.
- [Specialist profiles](agent-profiles.md): the nine packaged reviewers.
- [Remote model review](remote-model-review.md): OpenRouter, OpenCode Go and Ollama Cloud, with [OpenRouter zero data retention](openrouter-zdr-profile.md), the [OpenCode Go profile](opencode-go-profile.md) and the [OpenAI Responses adapter](openai-provider.md).
- [Local models](named-local-runtimes.md): Ollama, llama.cpp, vLLM, LM Studio and other servers on your machine, including servers that need no API key.
- [Local-first bootstrap](local-first-bootstrap.md): `yu setup bootstrap` for a review with models on your machine.
- [Model catalog](model-catalog.md): how setup learns model facts.
- [Repository index](repository-index.md): `yu index`, the map and the context a review reads from it.
- [Codebase](codebase.md): `yu codebase`, the modules of a commit, the imports between them, its generated, vendored and ignored areas, and its owners.
- [Repository checks](repository-checks.md): run the repository's own tests in a sandbox during a review.
- [Review feedback](local-feedback.md): record notes on a past review for later reviews to use.
- Static local Git commands: [inspect](local-git-inspect.md), [change](local-git-change.md) and [debug-output review](local-git-review.md).

## Integrate

- [GitHub pull-request review](github-pr-review.md): the Actions example and the GitHub App path.
- [VS Code](vscode.md): review the current branch from the editor and see the findings in the Problems panel.
- [MCP](mcp.md) and [LSP](lsp.md).
- [Web console](web-console.md).
- [Daemon API](daemon-api.md).

## Reference

- [Commands](commands.md): every `yu` command and flag.
- [Exit codes](exit-codes.md): per command, and the `--exit-code-policy` table.
- [Failure details](failure-details.md): every `failure_detail` value with its meaning and hint.
- [Environment variables and files](environment-and-files.md): every `DA_YU_*` variable and every path.
- [Protocol contracts](protocol-contracts.md): the versioned record formats and their JSON Schemas.
- [Prompt-injection boundary](prompt-injection-boundary.md): how repository text is kept from acting as instructions to the models.

## Help

- [Troubleshooting](troubleshooting.md): what each message means and how to fix it. Start with `yu doctor`.
- [Privacy](privacy.md): what leaves your machine, when and where.
- [Support](../SUPPORT.md) and [security reports](../SECURITY.md).

## Operate

These pages are for running the daemon.

- [Setup plan](setup.md) and [operations and recovery](operations.md).
- [Configuration validation](configuration-validation.md).
- [Remote workers](remote-workers.md) and [webhook ingress](webhook-ingress.md).
- [GitHub source acquisition](github-source-acquisition.md).
- [Passive vulnerability gate](vulnerability-gate.md).

## Contribute

- [Contributing](../CONTRIBUTING.md) and [development standards](development.md).
- [Architecture](architecture.md), [design rationale](rationale.md) and [roadmap](roadmap.md).
- [Quality evaluation](quality-evaluation.md) and [model result evaluation](model-result-evaluation.md).
- [Review-run runtime](runtime.md): the task graph, journal, workers, notifications, finalization, handler catalogs, artifacts and the handlers.
- Analysis: [semantic impact](semantic-impact.md), per-file [syntax analysis](syntax-analysis.md) and [publication readiness](publication-readiness-handler.md).
