# Commands

This page lists every `yu` command and its flags, grouped as
`yu --help` groups them. For a first walkthrough, start with
[getting started](getting-started.md). Exit codes are in
[exit codes](exit-codes.md), and variables and paths are in
[environment variables and files](environment-and-files.md).

`yu --help`, `yu -h` and `yu help` print a short overview to
standard output and exit `0`. The overview has a "Start here" block, then each
group with one line per command. `yu COMMAND --help` prints that command's
full usage. A bare `yu` without a terminal, or a known command with wrong
arguments, prints the overview to standard error and exits `2`. An unknown
command prints three lines to standard error and exits `2`:

```text
yu: "reveiw" is not a yu command.
Did you mean: review?
Run yu --help to see all commands.
```

The second line appears only when a command name is close. Each command also
prints its own usage when its arguments are wrong.

When standard output is a terminal, `yu keys`, `yu usage`,
`yu checks` and `yu update --check` print a heading, then one row per
item with a mark and the labels lined up, then the next command after `->`,
wrapped at 60 columns. Without a terminal they print plain text for scripts.
The marks and colors are listed under
[terminal symbols and colors](#terminal-symbols-and-colors).

`yu keys` puts each variable name on its own row with its state indented beneath, so a long name never widens a column.

`--flag=value` and `--flag value` both work, except in `profiles` and
`local-git`, which take each flag and its value as two separate words. `init`,
`review`, `update` and `usage` reject a flag that you give twice.

### Terminal symbols and colors

Every screen uses the same marks, one for each state, so color is never the
only signal:

| Mark | With `TERM=dumb` | Color | Meaning |
| --- | --- | --- | --- |
| `✓` | `[ok]` | green | Done, found, or within its limit. |
| `…` | `[..]` | amber | Needs attention, or waiting. |
| `✗` | `[x]` | red | Needs a fix, refused, or at its limit. |
| `–` | `[--]` | dim | Optional, or not set up. |
| `->` | `->` | dim | The command to run next. |

Titles are bold cyan, questions are cyan, the spinner of work in progress is
magenta, frames are ink gray, and hints are dim. Other text keeps the
terminal's own color, so it reads on light and dark themes. `yu init`
opens with the Da Yu mark, a span on two piers, drawn in block
characters: the span cyan, the left pier in the terminal's own color and the
right pier magenta. With `TERM=dumb` it is drawn in ASCII. Lines are at most 60 columns wide, but a command to copy
is never wrapped, even when it is longer.

Color is used only when standard output is a terminal. `NO_COLOR` (set to any
value) turns color off and keeps the marks. `TERM=dumb` turns color off and
switches the marks and frames to the ASCII forms above. `yu init
--no-input` prints no color either.

A refusal names the command, says what happened and what did or did not
change, and gives the command to run next on its own line:

```text
yu review: this repository has no Da Yu setup yet (looked in ~/.local/state/da-yu/app-1a2b3c4d). Nothing was sent.
  -> yu init
```

## Everyday

### `yu`

In a terminal, `yu` opens the [terminal app](terminal-app.md): this
repository's setup, its recent reviews, a review with live progress and the
findings next to their code. It prints the usage and exits `2` when standard
input or output is not a terminal, or when `TERM=dumb` is set. `NO_COLOR` turns
the app's colors off.

### `yu ui`

```text
yu ui [--port N] [--no-open] [--stop-on-eof]
```

Opens the [web UI](web-ui.md) in your browser for the repository in the current
directory. It listens on `127.0.0.1` only, on a free port unless `--port`
names one, and prints the address, which carries a key for this session.
`--no-open` prints the address without opening the browser. It runs until
Ctrl-C, or with `--stop-on-eof` until standard input ends, and exits `2` for a
bad flag and `1` when it cannot listen. It can also
[set the repository up](web-ui.md#setup), as `yu init` does.

### `yu review`

Reviews the latest committed change, or with `--uncommitted` your uncommitted
changes, with the setup that `yu init` made.

Before it sends anything, it says on standard error what it reviews. When no
flag picks the kind of review, it chooses one and says why:

```text
  Reviewing:  the commits on feature/login since its merge
              base with main
  Chosen because HEAD has commits since its merge base with
  main. Others: --last-commit, --base A --head B
```

After a finished review of the branch it reviews only the commits since then,
when nothing but the commits changed (see [reviewing the commits since your
last review](review-state.md#reviewing-the-commits-since-your-last-review)).
Otherwise it reviews the branch when `HEAD` has commits since its merge base
with the default branch, and otherwise the last commit. When `HEAD` is the first commit
in the repository there is nothing to compare it with, so nothing is sent and
it exits `3`. It never picks your uncommitted changes; when you have some, it
says `You also have uncommitted changes; add --uncommitted to review them.`

It shows [progress](local-model-review.md#progress) on standard error and ends a finished review with `Review took 2m 14s.`.

| Flag | Meaning |
| --- | --- |
| `--branch` | Review `HEAD`, or `--head REF`, against its merge base with the default branch. |
| `--since-last` | Review `HEAD` against the head of your last finished review of the branch, carrying that review's open findings. Exits `3`, sending nothing, with the reason when it cannot run. |
| `--last-commit` | Review `HEAD` against its first parent. |
| `--base REF`, `--head REF` | Review exactly these two commits. `--head` defaults to `HEAD`. With `--head` alone, that head against its merge base with the default branch. |
| `--uncommitted` | Review your staged, unstaged and untracked changes against `HEAD`. Ignored files are left out. |
| `--staged` | Review only your staged changes against `HEAD`. |
| `--directory PATH` | The setup folder, when it is not the one `yu init` proposes. |
| `--format text\|json\|sarif\|markdown\|brief` | The result format. Default: the setup's. `brief` prints the [brief for a coding agent](brief.md) in place of the result. |
| `--strictness serious\|standard\|all` | Which findings text and Markdown list. `standard` lists critical, high and medium findings, and the first lower-severity ones when there are none of those. `serious` lists only critical, high and medium findings. `all` lists every finding. The default is `review.strictness` in the [review config](config.md), else `standard`. JSON, SARIF, the review history and the exit status do not change. |
| `--all` | The short form of `--strictness all`. It cannot be combined with another level. |
| `--verbose` | Add internal fields to the text output. On a terminal, print the full text document instead of the [short view](local-model-review.md#the-result-on-a-terminal). |
| `--timeout DURATION` | The time limit for the review. |
| `--profile ID` | Run one [specialist profile](agent-profiles.md). |
| `--specialists auto\|none\|ID[,ID...]` | Run the general review plus the selected specialists. |
| `--max-specialists N` | The most specialists a set runs. |
| `--exit-code-policy default\|findings\|strict\|always-zero` | How a completed review maps to an exit status. See [exit codes](exit-codes.md#exit-code-policy). |
| `--checks`, `--no-checks` | Run or skip the [repository checks](repository-checks.md) for this review, whatever the saved answer. |
| `--model-checks` | Ask the checker, in one more request per finding, to write a test for each of the 3 highest-ranked confirmed findings that a test framework can check (at most 3 for a whole review set), and keep the tests that fail on head and pass, or cannot be built, on base. Needs the repository checks and never changes the status. See [model-written checks](repository-checks.md#model-written-checks). |
| `--stop-on-stdin-close` | Stop the review, as Ctrl-C does, when standard input reaches end of file, so a program can cancel it by closing its input. The checks question is not asked. |
| `--note TEXT`, `--note-file PATH` | Give both models a short note: what the change must do, or what to focus on. At most 4 KiB of UTF-8 text after trimming, with no control characters other than newline and tab. See [the reviewer note](local-model-review.md#the-reviewer-note). |
| `--issue N\|OWNER/REPO#N\|URL` | Also read this GitHub issue as stated intent. Repeat it for more; a review reads at most 3 issues. Read before the issues the commit messages close. See [linked issues](local-model-review.md#linked-issues). |
| `--no-issues` | Read no linked issue, not even the ones the commit messages close. It cannot be combined with `--issue`. |
| `--ignore-config` | Use the defaults and do not read `.da-yu/config.yaml`. The result says so. See [the review config](config.md). |

A review reads `.da-yu/config.yaml` from the merge base of the head with the
default branch. An invalid file, or one that lists `checks`, stops the review
with exit `2` before anything is sent. See [the review config](config.md).

You cannot combine `--branch`, `--last-commit`, `--base`, `--uncommitted` and
`--staged`, any of `--last-commit`, `--uncommitted` and `--staged` with
`--head`, `--profile` and `--specialists`, or `--note` and `--note-file`.
The review history keeps the kind of each review as `review_kind`: `branch`,
`last_commit`, `commits`, `uncommitted` or `staged`. `yu review PATH`
reviews a local fixture file instead.

#### Uncommitted changes

`--uncommitted` and `--staged` write nothing into the repository. Da Yu
copies the index into a private folder in the setup folder, adds your changes
to the copy (only the staged ones for `--staged`), and builds a commit of them
on top of `HEAD` there, with objects of its own. The commit has a fixed author,
message and time, so the same files always give the same commit. No Git hook
and no filter of the repository runs: files go into the review as they are on
disk. The folder is removed when the review ends. With no changes, or nothing
staged for `--staged`, nothing is sent and it exits `3`. The usual limits
apply: at most 4,096 changed files and 256 MiB of changed files.

A later `yu discuss` or `yu brief` of such a review builds the
commit again. When your files or `HEAD` have changed since, the discussion
says `the files changed since that review; review again.`, and the brief
leaves out the code around each finding.

Each confirmed finding gets a key, such as `F-3f9a2c71b0d4`, that later
reviews keep for the same defect. Text and Markdown print it after the
location. See [review state](review-state.md).

### `yu discuss`

```text
yu discuss [--review RECORD_ID] --finding RANK [--recheck] [--learn [--learn-paths GLOB]...] [--format text|json] [--directory PATH] MESSAGE
```

Asks the checker about one confirmed finding of a saved review, or gives it
context and asks it to check the finding again. It prints the checker's answer,
its verdict (the finding stands, is withdrawn, or is unclear) and the turn's
cost. See [discussing a finding](local-model-review.md#discussing-a-finding).

| Flag | Meaning |
| --- | --- |
| `--review RECORD_ID` | The saved review. Default: the newest one in this repository's review history. |
| `--finding RANK` | The finding's rank in that review, as its result lists it. |
| `--recheck` | Ask the checker to check the finding again with your message in mind. Without it, the message is a question. The checker gives its verdict either way. |
| `--learn` | Once the checker has answered, save MESSAGE as a [learning](learnings.md#save-one-from-a-discussion) for the finding's file. The output names it and where it applies; with `--format json` that goes to standard error. A save that fails prints one line and leaves the exit code as it was. |
| `--learn-paths GLOB` | With `--learn`, the globs the learning applies to instead of the finding's file. Repeat it for each glob. |
| `--format text\|json` | The output format. Default: `text`. `json` prints one document instead of the text; see [discussing a finding](local-model-review.md#discussing-a-finding). |
| `--directory PATH` | The setup folder, when it is not the one `yu init` proposes. |

MESSAGE is one argument of at most 2 KiB after trimming, with the same text
rules as `--note`. Put `--` before a message that starts with `-`. The command
exits `0` with an answer, `3` when the turn is refused, `2` for a usage error
and `1` when the request fails or the turn cannot be kept. See
[exit codes](exit-codes.md#yu-discuss).

### `yu brief`

```text
yu brief [RECORD_ID] [--finding KEY] [--strictness serious|standard|all | --all] [--no-mask] [--directory PATH]
```

Prints a saved review as Markdown to hand to a coding agent: rules for the
agent, then each finding with its claim, the code around it at the reviewed
commit with secrets masked, and the repository checks that cover its file. It
reads local files only and sends nothing. See
[brief for a coding agent](brief.md).

| Flag | Meaning |
| --- | --- |
| `RECORD_ID` | The saved review. Default: the newest one in this repository's review history. |
| `--finding KEY` | Only the finding with this key. |
| `--strictness serious\|standard\|all` | Which findings to list, as for `yu review`. The default is the level the [review config](config.md) set for that review, else `standard`. |
| `--all` | The short form of `--strictness all`: list every finding. |
| `--no-mask` | Print the code without running the secret scanner over it. |
| `--directory PATH` | The setup folder, when it is not the one `yu init` proposes. |

It exits `0` with the brief, `2` for an unknown record or key or a wrong level, `3` without a
setup or a saved review, and `1` when the brief cannot be written. See
[exit codes](exit-codes.md#yu-brief).

### `yu status`

```text
yu status [--json]
```

Prints the setup card of the terminal app's home: repository, setup folder,
models, where reviews run, key, this month's spending, last review and any
known update. It reads local files only and sends nothing. The update row
comes from the cached update notice.

On a terminal it prints the card. Without a terminal it prints one
`Label:  value` line per row, and a row that needs action ends with
`-> COMMAND`:

```text
Repository:  ~/work/app (on branch main)
Setup:       ~/.local/state/da-yu/app-1a2b3c4d
Models:      finder gemma4:31b · checker qwen3.5:397b
Runs on:     Ollama Cloud (https://ollama.com/v1)
Key:         DA_YU_PROVIDER_OLLAMA_CLOUD (not set) -> yu keys set DA_YU_PROVIDER_OLLAMA_CLOUD
Spending:    $0.00 recorded this month; no limit set (an upper-bound estimate, not a bill)
Last run:    none recorded yet
```

`--json` prints one document with `contract` (`da-yu/status`),
`schema_version`, `ready` and `rows`. Each row has `label`, `value`, `state`
(`ok`, `optional`, `attention` or `fail`) and, when there is one, `next` (the
commands that fix it). The command exits `0` with a usable setup, and `1`
outside a Git checkout or without a usable setup.

### `yu state`

```text
yu state
```

Prints where this repository's [review state](review-state.md) is kept and how
many findings it tracks in each state. It reads local files only and sends
nothing.

```text
Review state: /home/you/.local/state/da-yu/repositories/app-0123456789abcdef
Tracked findings: 3 open, 1 ignored, 1 gone, 2 not reported, 0 no longer found (7 in all)
```

It exits `0`, or `1` when `findings.json` cannot be read, `2` outside a Git
checkout, `3` without a setup and `4` with a setup that cannot be used.

### `yu findings`

```text
yu findings
yu findings ignore KEY --reason TEXT
yu findings reopen KEY
```

Without a subcommand, lists this repository's tracked findings by state (open,
ignored by you, gone, not reported again, and no longer found): key,
severity, last location and title, and for each one you ignored, when, at what
severity and why. `ignore` ignores the finding with that key in later reviews,
up to the severity it has now; `reopen` ends the ignore. See
[ignoring a finding](review-state.md#ignoring-a-finding). It reads and writes
local files only and sends nothing; the secret scanner masks the reason before
it is kept.

```text
Open:
  F-3f9a2c71b0d4  high    internal/api/user.go:42-48  SQL query built from request input
Ignored by you:
  F-9c41d07e5a22  medium  testdata/seed.go:10-14  Hard-coded password in a fixture
                  ignored 2026-11-30 at medium: test fixture, never deployed
```

It exits `0`; `1` when `findings.json` cannot be read or written, or the secret
scanner is not installed; `2` for a usage error, a key no tracked finding has, a
finding on removed lines, a finding whose last review did not record its lines,
or reopening a finding that is not ignored; `3` without a setup; and `4` with a
setup that cannot be used.

### `yu learn`

```text
yu learn add TEXT [--paths GLOB]...
yu learn list
yu learn edit ID [--text TEXT] [--paths GLOB]...
yu learn disable ID | enable ID | remove ID
yu learn export
yu learn import FILE [--yes]
```

Keeps this repository's [learnings](learnings.md): notes on how you want it
reviewed, which later reviews give the finder for the changed files they match.
`add` keeps a new learning; repeat `--paths` for each glob, up to 16 of at
most 256 bytes, and leave it out for a learning that applies to every file. `list` shows each learning's ID,
state, globs, date and text. `edit` replaces the text, the globs or both.
`disable` leaves a learning out of reviews until `enable`; `remove` deletes
it. `export` prints the learnings as JSON. `import` shows each learning of a
file that `export` wrote and asks before adding it; when there is something
new to add and no terminal, it refuses unless you pass `--yes`. It skips a
learning whose ID is kept already. The secret scanner masks each text before
it is kept, so any command that stores text needs the scanner. The command
reads and writes local files only and sends nothing.

```text
  L-1a2b3c4d  enabled   files matching internal/api/**  added 2026-12-08
      Handlers return errors with a next step.
  L-9f8e7d6c  disabled  every file  added 2026-12-08
      Prefer table-driven tests.
```

It exits `0`; `1` when `learnings.json` cannot be read or written, the review
state folder cannot be found, or text is to be stored and the secret scanner is
not installed; `2` for a usage error, outside a Git checkout, with a setup for
a different checkout, an ID no learning has, a 201st learning, a file `import`
cannot read, or `import` with something new to add and neither a terminal nor
`--yes`; `3` without a setup; and `4` with a setup that cannot be loaded or
whose review command does not parse.

### `yu update`

Installs a newer, verified build of the packaged Linux install. See
[updates](updates.md).

On a terminal, the download and the archive check show a spinner with the elapsed time on standard error; otherwise plain lines are printed.

| Flag | Meaning |
| --- | --- |
| `--check` | Report only, and exit `10` when a newer version exists. |
| `--yes` | Install without asking. |
| `--channel auto\|release\|local` | Where to look. Defaults to `auto`. |
| `--from FILE` | Install the archive `FILE`, with `FILE.sha256` beside it. Cannot be combined with `--channel`. |

### `yu usage`

Shows the spending recorded in this period against each key's limit, and the
ChatGPT plan usage of the month in tokens. See
[spending limits](spending-limits.md).

| Command | Meaning |
| --- | --- |
| `yu usage` | Show each limited key's state. |
| `yu usage set --credential-env NAME --limit USD` | Set a limit. Also takes `--period week\|month\|year`, `--alert 80,100` and `--provider ID`. |
| `yu usage clear --credential-env NAME` | Remove a limit. Also takes `--provider ID`. |

On a terminal, each key's mark and color follow its percentage of the limit:
a dim `✓` below 50%, a plain `✓` from 50%, an amber `…` from the first alert
percentage (80% by default), and a red `✗` at 100% or more. The percentage is
always printed.

A setup on a ChatGPT plan adds a "Using ChatGPT plan" row: the requests sent
through the plan this month, their input and output tokens, and how many of
the output tokens were reasoning. It never shows a dollar figure, and it ends
with "Manage usage" and OpenAI's usage page.

### `yu profiles`

| Command | Meaning |
| --- | --- |
| `yu profiles list [--format text\|json]` | List the nine packaged specialist profiles. |
| `yu profiles plan --assignments PATH --features PATH` | Print the plan for an assignments document and a set of change features. See [agent profiles](agent-profiles.md). |

## Setup and keys

### `yu init`

Guided setup and first review for the Git repository in the current directory.
Every answer has a flag, and `--no-input` never prompts. See
[getting started](getting-started.md#non-interactive-use). Setup takes no
commits: `--base` and `--head` are a usage error here, and belong to
[`yu review`](#yu-review).

| Group | Flags |
| --- | --- |
| Where | `--directory` |
| Provider | `--provider openrouter\|openrouter-zdr\|ollama-cloud\|opencode-go\|local\|ollama-signin\|chatgpt-plan`, `--chatgpt-account`, `--endpoint`, `--verification-endpoint`, `--transport openai_chat_completions\|openai_responses` |
| Models | `--generation-model`, `--verification-model`, `--generation-provider-slug`, `--verification-provider-slug` |
| Key | `--credential-env DA_YU_PROVIDER_NAME` |
| Names | `--owner`, `--tenant`, `--repository`, `--repository-authority`, `--repository-namespace`, `--repository-name` |
| Capacity and price | `--context-tokens`, `--output-tokens`, `--max-output-tokens`, `--input-micro-usd-per-million-tokens`, `--output-micro-usd-per-million-tokens`, `--max-cost-micro-usd` |
| Spending | `--spending-limit USD`, `--spending-alert PERCENT` |
| Review | `--specialists auto\|none`, `--run-review`, `--allow-local-probe`, `--checks` |
| Evidence | `--generation-model-evidence`, `--verification-model-evidence`, `--broker-evidence`, `--account-evidence`, `--evidence-retrieved-at`, `--reviewed-at`, `--valid-from`, `--valid-until` |
| Declarations | `--declare-remote-route`, `--declare-opencode-go-account`, `--declare-ollama-cloud-signin`, `--declare-chatgpt-plan`, `--declare-local-capabilities`, `--without-zdr` |
| Mode | `--no-input` |

### `yu keys`

See [API keys](keys.md).

| Command | Meaning |
| --- | --- |
| `yu keys` or `yu keys list` | Show each key variable and where its key comes from. |
| `yu keys set DA_YU_PROVIDER_NAME` | Type the key (hidden) or pipe it in. The key is checked and saved. |
| `yu keys remove DA_YU_PROVIDER_NAME` | Delete the saved key. |
| `yu keys sign-out chatgpt [ACCOUNT]` | Sign out of ChatGPT on this machine: revoke the sign-in at OpenAI and delete its tokens. When more than one is signed in, name ACCOUNT by the tag `yu keys` shows, or by its email when no other account shares it. |

`yu keys` also lists each saved ChatGPT account by its tag, whether it
is signed in, and whether the sign-in allows ChatGPT plan usage. It never shows
a token.

### `yu checks`

Allows or stops running the repository's own tests in a sandbox before each
review. See [repository checks](repository-checks.md).

| Command | Meaning |
| --- | --- |
| `yu checks on` | Run the checks before every review of this repository. |
| `yu checks off` | Never run them, and stop asking. |
| `yu checks status` | Show the saved answer and whether this machine has what the sandbox needs. |
| `yu checks advisories update [--yes]` | Download the advisory databases for the ecosystems of this repository's lock files, which the [dependency advisory check](repository-checks.md#dependency-advisories) reads offline. It lists the ecosystems and asks first; `--yes` skips the question. |

`on`, `off` and `status` take `--directory PATH` for a setup in another folder.

### `yu doctor`

```text
yu doctor [--live] [--json]
```

Checks this install, the repository in the current folder and its setup, and
names the command that fixes each problem. It sends no source and changes
nothing, except that it renews the access token of a ChatGPT sign-in that is
due. The sections, in order:

| Section | What it checks |
| --- | --- |
| Install | The version and source revision, the secret scan helper (whether it is found, and the one this build pins), and the platform. |
| Repository | A Git checkout, its default branch, a shallow clone, and uncommitted changes (which reviews leave out). |
| Setup | The setup folder and whether it loads, the provider, the two models, the route checks of `yu setup bootstrap check`, and the zero-data-retention requirement for OpenRouter. |
| Keys | Each key variable the setup names, whether it is from the environment or saved, and at most its last four characters. |
| Keys, on a ChatGPT plan | Whether the setup's ChatGPT account is signed in with plan usage allowed, until when its access token is valid (never the token), and whether a usage-limit pause is in force. |
| Spending | Each key's limit and how much of it is used, from the usage folder. |
| Repository checks | Whether checks are on, off or not decided, and whether the sandbox can run here. |
| Update | The cached update notice. Doctor itself never asks for one. |

Each row has a mark (see [terminal symbols and colors](#terminal-symbols-and-colors)),
and a row marked `✗` or `…` has the command to run beneath it:

```text
Keys
  ✗ Key       DA_YU_PROVIDER_OLLAMA_CLOUD is not set
              in this shell and not saved
    -> yu keys set DA_YU_PROVIDER_OLLAMA_CLOUD
```

The report ends with `All checks passed.`, with `Nothing to fix.` and a count
of the rows marked for attention, or with a numbered list of the problems and
their commands. Only `✗` rows are problems, so `…` and `–` rows never fail.
Outside a Git checkout, the repository and setup sections say so and the rest
still run.

`--live` adds network checks, which send no source. For OpenRouter it checks
that the key is accepted (the free `GET /api/v1/key`). It then reads the
provider's model list, with the key where the provider takes one, and checks
that both models are still listed.

`--json` prints one document with `contract` (`da-yu/doctor`),
`schema_version`, `live`, `passed`, `sections` (each a `title` and `rows`) and
`problems` (the `fail` rows). Rows have the fields of `yu status --json`.
Without a terminal the output is the same text without color. The command
exits `0` when nothing needs fixing and `1` when something does.

## Integrations

### `yu agent`

```text
yu agent install claude|cursor|codex|gemini [--project] [--yes]
yu agent remove claude|cursor [--project]
```

Installs a skill that has your coding agent run
`yu review --uncommitted --format brief` and act on the brief. `claude`
writes `~/.claude/skills/da-yu-review/SKILL.md`, or the same path under
`.claude` in the repository with `--project`; `cursor` writes
`.cursor/rules/da-yu.mdc` in the repository; `codex` and `gemini` print a
block to paste into `AGENTS.md` or `GEMINI.md` and write nothing. Install shows
the file and asks first, or writes at once with `--yes`. It never replaces a
file with other content: the new text goes beside it as `NAME.new`. `remove`
deletes only a file with the text Da Yu wrote. See
[review skill for a coding agent](agent-skill.md).

### `yu local-git model-review`

The direct review that the CI example runs and that `yu review` wraps. See
[local model review](local-model-review.md).

You name the source in one of two ways. With an objects folder, use
`--objects-root PATH`, `--repository-authority`, `--repository-namespace`,
`--repository-name`, `--revision-algorithm sha1|sha256`,
`--base-revision-digest` and `--head-revision-digest`, and optionally
`--object-store loose-only|loose-and-pack-index-v1`. With a checkout, use
`--checkout PATH --base REF --head REF` in place of the objects and revision
flags.

The other flags are `--tenant`, `--repository`, `--route-inventory PATH`,
`--runtime-policy PATH`, `--egress local-only|policy-approved`,
`--timeout DURATION`, `--format json|text|sarif|markdown`, `--all`,
`--strictness serious|standard|all`, `--verbose`, `--repository-checks` (with `--model-checks`),
`--exit-code-policy`, `--investigation-policy PATH` or
`--retained-memory-input PATH`, `--profile` or `--specialists` with
`--max-specialists`, and `--note TEXT`, which `yu review --note` and
`--note-file` pass through. An investigation run takes no note.

### `yu local-git submit-review`

Submits a full review to the local daemon. It takes the objects-folder source
flags, `--server LOOPBACK_URL`, `--tenant`, `--repository`, `--run`,
`--review-policy-identity`, `--inventory-identity`, `--runtime-policy-identity`
and, optionally, `--created-at-unix-milliseconds`.

### `yu runs`

These commands are clients of a running daemon, `wenming`, which is a
separate binary. See [daemon API](daemon-api.md).

| Command | Flags |
| --- | --- |
| `yu runs submit` | `--plan PATH`, `--server URL` |
| `yu runs status` | `--tenant`, `--repository`, `--run`, `--server`, `--format run\|progress\|json\|sarif` |
| `yu runs cancel` | The same as `status`, except that `--format` accepts only `run` |
| `yu runs refusal` | `--tenant`, `--repository`, `--run`, `--server` |

`--server` defaults to `DA_YU_API_URL`, or else
`http://127.0.0.1:8741`.

### Observers

| Command | Flags | Page |
| --- | --- | --- |
| `yu mcp` | `--server URL` | [MCP](mcp.md) |
| `yu lsp` | `--diagnostics PATH`, `--server URL` | [LSP](lsp.md) |

## Operators

These commands set up and check a daemon deployment, or print identities. They
are documented in [setup](setup.md), [operations](operations.md) and
[configuration validation](configuration-validation.md).

### `yu setup`

| Command | Flags |
| --- | --- |
| `setup inspect` | `--state`, `--expected-root-identity` |
| `setup backup create` | `--state`, `--destination`, `--expected-plan-identity` |
| `setup backup restore` | `--snapshot`, `--destination`, `--expected-root-identity`, `--expected-plan-identity` |

### `yu setup bootstrap`

Writes the protected configuration for a local or remote first review.
`yu init` runs the same code.

| Command | Flags |
| --- | --- |
| `init` (local model server) | `--directory`, `--tenant`, `--repository`, `--recovery-owner`, `--checkout`, `--base` and `--head` (optional with `--scope direct-review`), `--repository-authority`, `--repository-namespace`, `--repository-name`, `--generation-endpoint`, `--generation-model`, `--generation-credential-environment`, `--verification-endpoint`, `--verification-model`, `--verification-credential-environment`, `--transport`, `--context-tokens`, `--output-tokens`, `--max-output-tokens`, `--declare-local-capabilities`, `--specialists auto\|none`, `--scope direct-review` |
| `init --provider openrouter-zdr\|openrouter\|opencode-go\|ollama-cloud\|ollama-signin` | `--directory`, `--provider`, `--specialists`, `--tenant`, `--repository`, `--checkout`, optional `--base` and `--head`, the repository name flags, `--generation-model`, `--verification-model`, `--generation-credential-environment`, `--verification-credential-environment`, `--endpoint`, `--declared-by`, `--context-tokens`, `--output-tokens`, `--max-output-tokens`, `--input-micro-usd-per-million-tokens`, `--output-micro-usd-per-million-tokens`, `--max-cost-micro-usd`, and the provider declarations in [remote model review](remote-model-review.md) |
| `check` | Local: `--directory`, `--approved-by`, `--scope`, `--allow-local-probe`, `--backup-directory`. Remote: `--directory` only. |
| `inspect` | `--directory` |
| `prepare-review` | `--directory` (local only) |

### `yu config`

| Command | Flags |
| --- | --- |
| `config check` | `--file PATH` or `--ref REF`. Checks the [review config](config.md), `.da-yu/config.yaml`, and prints what it sets. |
| `config validate` | `--route-inventory`, `--runtime-policy` |
| `config bind` | `--route-inventory`, `--runtime-policy-template`, `--generation-adapter`, `--verification-adapter` |
| `config inventory-identity` | `--route-inventory` |
| `config models refresh` | `--sources`, `--current`, `--proposal`, `--allow-remote` |
| `config models apply` | `--sources`, `--current`, `--proposal`, `--expected-proposal`, `--expected-current` |

### `yu admin`

| Command | Flags |
| --- | --- |
| `admin runtime status` | `--tenant`, `--repository`, `--server`, `--timeout` |

### Static local Git commands

These commands read loose objects only, make no model call and do not publish.
See [inspect](local-git-inspect.md), [change](local-git-change.md) and
[review](local-git-review.md).

| Command | Flags |
| --- | --- |
| `local-git inspect` | `--objects-root`, `--repository-authority`, `--repository-namespace`, `--repository-name`, `--revision-algorithm`, `--revision-digest` |
| `local-git change` | The same, with `--base-revision-digest` and `--head-revision-digest` |
| `local-git review` | The same as `change`, plus `--format json\|sarif`. To review through the daemon, add `--tenant`, `--repository`, `--run` and `--server`. |
| `local-git retained-memory-input` | See below the table. |

`local-git retained-memory-input` takes `--repository-authority`,
`--repository-namespace` and `--repository-name`; either `--revision-algorithm`
with `--head-revision-digest`, or `--review-input`; `--tenant`, `--repository`,
`--route-inventory`, `--runtime-policy`, `--egress local-only` and `--timeout`;
either `--valid-for` with `--feedback-input` and `--output`, or
`--remove-input`; and optionally `--format json|text`.

### `yu index`

Builds and queries the [repository index](repository-index.md) of the checkout in the current directory, and keeps it in the setup folder. It reads the verified Git object store and makes no model call.

| Command | Flags |
| --- | --- |
| `index build`, `index status` | `--commit REF`, `--directory PATH` |
| `index query definitions\|references\|tests NAME`, `index query imports PATH` | `--commit REF`, `--directory PATH` |
| `index query dependents`, `index query boundaries` | `--base REF` (required), `--commit REF`, `--directory PATH` |

### `yu profile`

Prints the repository profile of a commit (default `HEAD`) of the checkout in the current directory: its languages and their shares, its test frameworks and layout, the checks its CI enforces (grouped by class), and the checks that are only configured. A check counts as enforced when a GitHub Actions step runs it, on pushes or pull requests, and the step is not disabled or allowed to fail. Checks in other CI systems, or only in a linter configuration, are listed as configured. Configuration files are read as data from the verified Git object store and never run. A review reads the checks of the commit it reads its [review config](config.md#which-version-a-review-reads) from: its base, or the merge base of the head with the default branch. Flags: `--commit REF`, `--directory PATH`, `--json`.

### `yu codebase`

Prints the structure of a commit (default `HEAD`) of the checkout in the current directory, from the [repository index](repository-index.md): its modules and their packages, the imports between them with levels and cycles, its generated, vendored and ignored areas, its CODEOWNERS owners, its features (HTTP routes, CLI commands, UI entries and program mains) and its public API. It builds the index first when the commit is not indexed. Nothing is run. Flags: `--commit REF`, `--format text|json` (default `text`), `--directory PATH`. The JSON document is described in [codebase](codebase.md).

### `yu version`

`yu version` and `yu --version` print one line: `Da Yu 0.1.0
(source revision 3f2a9c1d0e4b), the packaged Linux amd64 install` for the
packaged install, `Da Yu 0.1.0 (source revision ...)` for a release
archive install, and `Da Yu development build (source revision ...)`
for any other build. `yu build-info` is the JSON form.

### `yu build-info`

Prints the source revision and source tree embedded in the build as one JSON line. A build without an embedded identity reports `source_bound: false`.

## Evaluation

| Command | Meaning |
| --- | --- |
| `yu evaluate adjudication --adjudication PATH --adjudication-sha256 SHA256 --observed PATH` | Compare a human adjudication record with an observed result. See [quality evaluation](quality-evaluation.md). |
| `yu evaluate static-debug` | Run the built-in static-debug evaluation cases and print a JSON report. |
| `yu evaluate deterministic-corpus-candidate`, `yu evaluate model-contract-candidate` | Print a JSON report of the built-in candidate, which is pending adjudication. |
| `yu evaluate model-result --result PATH --result-sha256 SHA256 --case CASE_ID --objects-root DIR` and the repository and revision flags | Capture a model-review result for one corpus case. See [model result evaluation](model-result-evaluation.md). |
| `yu validate-fixture PATH` | Validate a local fixture file. |
| `yu ci --format=json PATH`, `yu ci --format=sarif PATH` | Review a fixture file and print the result as JSON or SARIF. |
