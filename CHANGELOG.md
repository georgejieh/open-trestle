# Changelog

All notable changes to released versions of Da Yu will be documented in this file.

## Unreleased

### Added

- `yu review` reads the GitHub issues the change closes as stated intent: those a commit message
  names after a closing keyword such as `Fixes #12`, and those named with `--issue`, at most 3.
  Both models compare the change with each issue's title and body, labeled `external_unverified`,
  and never follow them. The token in `GITHUB_TOKEN` or `GH_TOKEN` goes to api.github.com only.
  A failure is one line in the walkthrough and never stops the review. A local-only setup reads
  only the issues named with `--issue`. `--no-issues` or `intent.linked_issues: off` turns it off.
  The action reads the issues a pull request closes and its description, with the new
  `linked-issues` input. Context versions move to 17 and 18. See
  [linked issues](docs/local-model-review.md#linked-issues).
- You can save your own message in a finding's discussion as a learning: `yu discuss --learn`
  (with `--learn-paths` for other globs), `ctrl+l` in the terminal app's discussion, and the
  web UI's **Save as learning** on your messages. It applies to the finding's file unless
  you choose a path pattern or the whole repository, records the review and finding it came from,
  and follows the rules of `yu learn add`. The web UI's Settings now list the learnings, turn
  them on or off and remove them. See [learnings](docs/learnings.md#save-one-from-a-discussion).
- A review of the commits since your last review of a branch now asks the checker once more about
  the carried open findings whose lines those commits changed or deleted, at most 16 in one
  ordinary verification request with its own run ID in `yu usage`. A finding the checker confirms
  is still open at its new lines; one it does not find is listed as "no longer found", is stored
  as `fixed` in `findings.json`, does not count and opens again when reported; the rest stay not
  rechecked. One line says what came of it, also as `incremental.recheck` in the JSON result, and
  a recheck that does not happen never fails the review. A carried finding whose lines changed now
  moves to its new lines. The checker is never a model that reported the finding, by the routes
  `findings.json` now keeps with each finding. See [review state](docs/review-state.md).
- The checker now sets each finding's severity itself, by one rubric that defines critical, high,
  medium and low by impact and by how the defect is reached; the finder, the checker and finding
  discussions all receive it. The checker gives a short reason tied to its cited evidence and says
  whether that evidence shows a path to impact; without one, the level is at most medium. The
  finder's level is kept as the proposed level. Verification contexts move to version 17 and ask for
  `model-verification-batch-v3`; v1 and v2 answers are still read. See [severity](docs/severity.md).
- The host lowers a finding's level where the file's name shows it is not hand-written production
  code: at most medium in a Go `_test.go` file, a JavaScript or TypeScript `.test.` or `.spec.`
  file or `conftest.py`; at most low in a documentation file under the top-level `docs`
  directory, in a README, CHANGELOG or similar file, in a lock file or generator output such as
  `service.pb.go`, and in `node_modules`, a root `vendor` directory or Go code under any `vendor`
  directory. Any other file keeps the checker's level. These bounds apply only when the finding's
  category is known and is not security, so a security finding, or a finding with no category,
  keeps its level. Diagnostic set version 9 records the bound on a lowered finding as
  `severity_bound` and `reported_severity`, beside the checker's `review_severity`; a finding
  without one encodes as before. Every output reads the reported level and its note, which says
  from what, to what and why: the JSON result, text, Markdown, the terminal view, SARIF
  (`yuSeverityNote`) from `yu review` and `yu runs status`, the LSP server, the
  brief, the terminal app, the web UI, the web console and publication. The reported level is the
  one that ranks, merges, blocks CI, sets the risk rating and decides whether an ignore holds. A
  local result's `finding_severity` holds the finder's proposed level, the checker's reason and
  the no-impact flag, against which an import checks each recorded bound, so a result written
  under other file rules still imports.
- A merged finding takes the highest level among its members, and a review set finding names the
  member that gave it in `level_from`. CI and the exit code of a single review now read the merged
  findings, as a review set does.
- The publication readiness result records the bounds it applied in `severity_bounds`, the ones
  the run's diagnostic set holds. A readiness stored before this change has none and is checked
  again at the checker's levels. A retry that keeps a diagnostic set an earlier attempt stored with
  other bounds or none publishes at that set's levels.
- The model evaluation scorer reports `severity_agreement`: exact and within-one-level agreement
  between the reported severity and the label's. Labels without a severity are skipped and counted.
  See [quality evaluation](docs/quality-evaluation.md).
- `instructions` in `.da-yu/config.yaml` now reach both models. An entry whose `paths` globs match
  a changed file the review reads, one that `paths.exclude` does not leave out, is sent with its
  globs and text as `path_instructions`, read from the merge base like the rest of the config, so a
  change that edits the config does not steer its own review. The models treat the entries as the
  repository owners' review preferences, advisory like instruction files. The entries take at most 8
  KiB, an entry that does not fit is counted, the text and globs are secret-scanned, and the
  walkthrough says how many were applied. `--ignore-config` sends none. Generation contexts move to
  version 15 and verification contexts to version 16. See [the review
  config](docs/config.md#instructions).
- Reviews read more agent rule files from the base tree as instruction files: `GEMINI.md`,
  `.cursorrules`, `.windsurfrules` and `.clinerules` at the root, the `*.md` files of a
  `.clinerules` folder, `.cursor/rules/*.mdc` and `.claude/rules/*.md`.
  `.da-yu/review-instructions.md` comes first. A Cursor or Claude rule file with front matter
  is used only when `alwaysApply: true` or one of its `globs` or `paths` matches a reviewed changed
  file, and one whose front matter cannot be read is left out and recorded. Up to 12 files and
  24 KiB are sent, shared with the config's instructions. See
  [context assembly](docs/runtime.md#context-assembly).
- `.windsurfrules`, `.clinerules` and the files of a `.clinerules` folder and of `.claude/rules`
  are now protected files: a review always reads them
  when they change, and a `paths.exclude` glob that covers one, such as `.claude/**`, is refused.
  See [protected files](docs/config.md#protected-files).
- The codebase facts of a review list the features the change touches: each route, command, UI
  entry and program main of a changed file, marked added, removed or changed (the file has it
  before and after), with its module. The facts list up to 8, the index passes up to 64, and the
  rest are counted; they are left out before changed files when the facts do not fit. A feature
  map that may be incomplete makes the facts incomplete and says why. Feature names are
  secret-scanned and sent as data, and the walkthrough's `codebase facts:` line counts the
  features. See
  [codebase](docs/codebase.md#in-reviews).
- The walkthrough of `yu review` opens with a risk rating, `low`, `medium`, `high` or
  `critical`, with every reason: blocking findings, security-relevant files, CI files, dependency
  manifests and lock files, a changed definition with more than 50 dependents, more than 500 changed
  lines or more than 30 changed files. Findings you ignored do not count. It also notes source
  changed with no test changed, and says when the rating rests on a partial review. It never says a
  change is safe, and it does not change the exit status or which findings block. Then it lists the
  changed files in reading order: code before its users, then tests, then configuration, then docs.
  JSON has them as `walkthrough.risk` and `walkthrough.reading_order`, the review history keeps
  them, and the terminal app and the web UI show them. Older results and saved reviews still load.
  See
  [risk rating](docs/local-model-review.md#risk-rating).
- `yu codebase` shows the features of a commit, its HTTP routes, CLI commands, UI entries and
  program mains, each with its file and module, and its public API: the exported definitions that
  Go packages, `package.json` `main` and `exports`, Rust `src/lib.rs`, Python `__init__.py` and
  public Java and C# types declare, and those that files of other modules import and reference.
  Next.js, SvelteKit, Nuxt and Razor Pages routes are derived from the file paths of the commit. See
  [codebase](docs/codebase.md#what-it-shows).
- You can ignore a finding that does not apply: `yu findings ignore KEY --reason TEXT`, `i` on
  the findings screen of the terminal app, or Ignore in the web UI. Later reviews list it apart,
  under "Ignored by you", never block on it under any exit-code policy, mark it in the JSON result
  (`ignored_findings`) and give it a SARIF suppression of kind `external` with the reason. An ignore
  holds up to the severity it was made at; a higher severity reopens the finding with a note. It
  follows a finding only with the same category, a nearly identical statement and unchanged cited
  lines; a finding that is only close to it is reported with a note that names it. Findings on
  removed lines cannot be ignored. Briefs of a whole review leave ignored findings out, and the web
  UI lists the findings you ignore under Settings. The terminal app's findings screen gets a `/`
  commands list.
  `yu findings` lists the tracked findings by state, and `yu findings reopen KEY` ends an
  ignore. Ignores are kept in the repository's local review state only. See
  [ignoring a finding](docs/review-state.md#ignoring-a-finding).
- Repository checks report the known advisories of the package versions a change brings into its
  lock files: osv-scanner from the host's PATH runs in the sandbox, without network, on the changed lock files
  of base and head, and the advisories found only on head are listed with their IDs and fixed
  versions in a `dependency_advisories` field of the JSON result and after the walkthrough in text
  and Markdown. They never change the status, the CI disposition or the exit code. The databases
  live in `~/.local/state/da-yu/advisories`, which the sandbox reads and cannot write, and
  only `yu checks advisories update [--yes]` fills them: it lists the ecosystems of the
  checkout's lock files, asks, and downloads each whole ecosystem's database, sending nothing but
  the ecosystem names. A missing tool or database, and a database more than 7 days old, are named
  with how to fix them. The main ignore entries of an `osv-scanner.toml` beside a lock file are
  honoured from the base commit only, so a change cannot ignore the advisories it adds; ignored advisories
  are listed with their expiry and reason and are not sent to the models. See
  [repository checks](docs/repository-checks.md#dependency-advisories).
- The syntax analysis of each file records its entry points: HTTP routes, CLI commands, UI entries
  and program mains, with the framework, the HTTP method and the route or command name as written.
  A name built at run time is recorded as dynamic, with no name. Each language declares the
  frameworks it recognises for each kind, or why it has none, and a fixture checks every one. See
  [syntax analysis](docs/syntax-analysis.md).
- `yu agent install claude|cursor|codex|gemini` adds a skill that has your coding agent run
  `yu review --uncommitted --format brief` when it finishes a task, read the exit status and
  fix what the brief lists, for at most two rounds unless you ask for more. Claude Code gets
  `~/.claude/skills/da-yu-review/SKILL.md`, or the project's `.claude/skills` with
  `--project`; Cursor gets `.cursor/rules/da-yu.mdc`; Codex and Gemini CLI get a block to
  paste into `AGENTS.md` or `GEMINI.md`. Install shows the file and asks first, never replaces a
  file with other content (the new text goes beside it as `.new`), and
  `yu agent remove claude|cursor` deletes only a file with the text it wrote. See
  [review skill for a coding agent](docs/agent-skill.md).
- `yu review --uncommitted` reviews your staged, unstaged and untracked changes against
  `HEAD`, and `--staged` only the staged ones. The changes are built into a commit in a private
  folder outside the repository, which is removed when the review ends; nothing is written into the
  repository, and no Git hook or filter runs. The automatic choice never picks them, and says when
  you have some. The terminal app and the web UI offer them under what to review when there are
  any. A later `yu discuss` of such a review runs only while the files are unchanged. See
  [commands](docs/commands.md#uncommitted-changes).
- `yu review` reads a committed review config, `.da-yu/config.yaml`, from the merge base of
  the head with the default branch. `review.strictness` sets the default level of the output, the
  terminal app and `yu brief`; `--strictness` still wins. An invalid file stops the review with
  exit 2 and the file, line and reason, and so does a file that lists `checks`, which this version
  does not run yet. `intent.linked_issues: off` turns linked issues off.
  `--ignore-config` runs with the defaults, and the result says so in text and in a
  `review_config` field of the JSON result, which also says which version was used when the change
  edits the file. `yu config check [--file PATH | --ref REF]` checks a config and prints what it
  sets, with the changed files of the branch each glob matches. See [the review config](docs/config.md).
- `paths.exclude` in `.da-yu/config.yaml` leaves the changed files its globs match out of the
  review, in every language: their changes and removed lines are not sent for review, and the
  codebase facts do not list them among the changed files. A matched file, changed or not, can
  still be sent as context of a reviewed change that depends on it, read at head. Findings are never
  reported in an excluded file: such context is marked `not_reviewed`, and a candidate finding
  located in it is dropped and counted in the walkthrough and in the JSON result as
  `excluded_path_candidates_omitted`. Each excluded changed file is recorded as an omission with
  the reason `path_filter`, and the review lists it on standard error, in the walkthrough as
  `not reviewed: excluded by .da-yu/config.yaml`, in the JSON result as `excluded_by` and
  `walkthrough.files_excluded`, and in the terminal app and the web UI. CI and pre-commit
  configuration, the files under `.github/` and `.da-yu/`, instruction files, dependency manifests
  and lock files, Dockerfiles and key and env files are always reviewed: a glob that covers one at
  the root is an error, and a narrower glob that matches one is reported in the review and in
  `yu config check`. Generation contexts move to version 14 and verification contexts to
  version 15. See [the review config](docs/config.md#excluded-files).
- Repository checks lint the non-code files a change touches: actionlint for GitHub Actions
  workflows, hadolint for Dockerfiles, shellcheck for `*.sh` files and scripts with a `sh`, `bash`,
  `dash` or `ksh` shebang, sqlfluff for `*.sql` files when the sqlfluff configuration sets a dialect,
  and tflint for each folder with a changed `*.tf` file. They run from the host's PATH like the other
  checks, and a missing tool is reported with how to install it. See
  [repository checks](docs/repository-checks.md).
- `yu brief --strictness serious|standard|all` chooses which findings the brief lists.
- A review with a repository index sends both models the codebase facts first in each request:
  the base commit's modules with their levels, languages, file counts and owners, the imports
  between them, each changed file's module and owners, and the imports the change adds that break
  a Go `internal` or Java module boundary, reverse an import direction, close a cycle or add an
  import between modules. The facts take what the changed code leaves, at most a tenth of the
  budget and 24 KiB, and drop the modules farthest from the change first; the context manifest
  says what was left out and why, and the walkthrough has a `codebase facts:` line. Roots, paths, owner names and imports are secret-scanned
  and sent as data. Generation contexts move to version 13 and verification contexts to version 14.
  See [codebase](docs/codebase.md#in-reviews).
- `yu review --strictness serious|standard|all` chooses which findings text and Markdown list:
  `serious` lists only the high and medium ones, `standard` (the default) is what it listed before,
  and `all` lists every finding, as `--all` does. In the terminal app, `v` on the findings screen
  changes the level, and the list starts at standard, which now leaves out low-severity findings
  when a higher one exists. JSON, SARIF, the review history and the exit status do not change.
  See [commands](docs/commands.md).
- `yu brief` prints a saved review as Markdown to hand to a coding agent, and
  `yu review --format brief` prints the review it ran that way. The brief gives the agent
  its rules, then each finding with its claim and suggested fix quoted, the code around it at the
  reviewed commit with secrets masked by the secret scanner, and the repository checks that cover
  its file. It is only printed: nothing is sent and nothing is run. See
  [brief for a coding agent](docs/brief.md).
- The terminal app copies a brief to the clipboard: `b` on the findings screen for the selected
  finding and `B` for the whole review. The web UI has Copy for coding agent on each finding, and
  Copy brief and Download .md on the review. Both build the brief as `yu brief` does. The
  brief now lists the tests that passed on the base commit and fail on the head commit when the
  review ran the repository's checks, after its rules.
- `yu review` gives each confirmed finding a key, such as `F-3f9a2c71b0d4`, that later reviews
  of the repository keep for the same defect, and tracks each finding as open, gone or not
  reported in a private folder that all setups and clones of the repository share. Text and
  Markdown print the key after the location, SARIF carries it as a partial fingerprint, and the
  review history keeps it. `yu state` shows the folder and the counts. See
  [review state](docs/review-state.md).
- `yu codebase` shows the structure of a commit from the repository index: its modules and their
  packages, the imports between them with levels and cycles, its generated, vendored and ignored
  areas, and its CODEOWNERS owners, as text or as JSON. `.da-yu/ignore` in the commit removes paths
  from it. Nothing is run. See [codebase](docs/codebase.md).
- `yu codebase` lists the imports that cross a boundary their language defines: a Go
  `internal` package imported from outside its parent's tree, across the modules of a repository,
  and a Java package that its `module-info.java` does not export to the importing module.
  `yu index query boundaries --base REF` prints them for a commit, with the edges between
  modules that reverse an edge of the base or close a new cycle. See
  [codebase](docs/codebase.md#changes-of-direction).
- Repository checks run the tests of C and C++ (CMake, a makefile's `test` or `check` target), C#,
  Java (Maven, Gradle), PHP (PHPUnit, a composer `test` script), Ruby (RSpec, `rake test`) and
  Swift, and the linters a repository configures for every launch language, including ESLint, tsc,
  Biome, clang-tidy, cppcheck, `dotnet format`, Checkstyle, SpotBugs, PHPStan, Psalm, PHP_CodeSniffer,
  RuboCop, SwiftLint, HTMLHint and html-validate. See [repository checks](docs/repository-checks.md).
- `action.yml` is a GitHub Action: `uses: georgejieh/da-yu@TAG` installs the release, runs
  `yu review` on a pull request, and writes SARIF, a job summary and outputs. It is untested
  on GitHub. See [GitHub pull-request review](docs/github-pr-review.md).
- The desktop app shows the web UI in its own window on Linux and Windows. It lists the recent
  repositories, runs `yu ui` in the one you choose, and stops it when you switch repository or
  quit. It is built from source for now. See [desktop app](docs/desktop-app.md).
- `yu ui` opens a local web UI in the browser with the home, a review with live progress, the
  findings next to their code, and the doctor checks. It listens on `127.0.0.1` only and needs a key
  for each session. See [web UI](docs/web-ui.md).
- `yu` in a terminal opens a full-screen terminal app in place of the numbered home screen:
  the setup with anything that needs fixing, the repository's recent reviews, a review with live
  progress, the findings next to their code with keys to open the file or copy the fix, and the
  doctor checks. It fits terminals from 60x20 on, works without color and with 16 colors, and
  lists the keys of a screen on `?`, and lists the actions of the home screen on `/`, where typing
  filters them. See [terminal app](docs/terminal-app.md).
- `yu review --note TEXT` and `--note-file PATH` give both models a short note from you, such
  as what the change must do or what to focus on. The note is unverified context, never evidence,
  and is secret-scanned before it is sent. See
  [the reviewer note](docs/local-model-review.md#the-reviewer-note).
- `yu discuss --finding RANK MESSAGE` asks the checker about one confirmed finding of a saved
  review, or gives it context and asks it to check the finding again (`--recheck`). A turn sends the
  checker the finding's own source, the code its verdict cites and the context around it,
  secret-scanned and counted against spending limits like a review's request. The checker must be
  independent of the model that proposed the finding, so a review saved before this version has to
  be run again first. It answers in plain text and says whether the finding stands, is withdrawn or
  is unclear; it never adds a finding. Turns are kept beside the review in its history, and the
  review's own result never changes. See
  [discussing a finding](docs/local-model-review.md#discussing-a-finding).
- `a` on the terminal app's findings screen discusses the selected finding with the checker, as
  `yu discuss` does, for past reviews and one that just finished: a multi-line message, an
  optional re-check, and the answer with its verdict and cost. See
  [terminal app](docs/terminal-app.md#discussing-a-finding).
- The web UI discusses a finding with the checker beside the finding, as `yu discuss` does. An
  answer on its way carries on when the page reloads, and stopping `yu ui` waits for the review
  and the answer it stops, so that a request already sent is counted. See
  [web UI](docs/web-ui.md#discussing-a-finding).
- `yu discuss --format json` prints the finding, your question, the checker's answer, its
  verdict and the cost as one JSON document. See
  [discussing a finding](docs/local-model-review.md#discussing-a-finding).
- The homes of the web UI and the terminal app show what each API key of the setup spent of its
  limit, as `yu usage` works it out, with a meter and the command that sets the limit. They
  read only the usage folder. See [web UI](docs/web-ui.md) and
  [terminal app](docs/terminal-app.md).
- The web UI searches the commands, the reviews of the history and their findings, with Ctrl-K
  (Cmd-K on a Mac), `/` or the search field in the sidebar. See [web UI](docs/web-ui.md#search).
- The web UI sets a repository up in five steps, with the same questions, checks and saved files as
  `yu init`, and changes a saved setup. Nothing is saved until the last step, and a key typed
  there goes to the credential store only. See [web UI](docs/web-ui.md#setup).
- Reviews can run on a ChatGPT plan instead of an API key. "Continue with ChatGPT" in
  `yu init`, and in the setup of the web UI and the desktop app, signs in with ChatGPT in the
  browser, lists the plan's models and saves the same setup. Every output names the account by its
  tag, never its email. The page can cancel a sign-in under way and signs out with revocation; it
  never receives a token, code or client ID. A usage-limit answer pauses the account's plan
  requests for every review, setup and program: for the seconds its `Retry-After` header names,
  or ten minutes without one. A request refused at admission because plan usage is unavailable is
  sent again on the plan route, at most twice, after a wait. When the account of a setup is signed
  out, `yu init` in that repository offers "Sign in to ChatGPT again" first; it signs in the
  same account and makes no new setup. When OpenAI answers but Da Yu does not accept the
  answer, the review prints one line that says what was not accepted, from a fixed list of
  reasons, with the request ID. See [ChatGPT plan](docs/remote-model-review.md#chatgpt-plan).
- `yu review` and the first review of `yu init` end by printing how long the review took,
  for example `Review took 2m 14s.`, on standard error. Standard output is unchanged.
- `yu update` shows a spinner with the elapsed time while it downloads and verifies a release.
- **Da Yu: Check Setup** in the VS Code extension runs `yu doctor` and shows its report
  in the output channel. See
  [VS Code](docs/vscode.md).
- `yu review --model-checks` lets the checker write a test for a verified finding. The test
  runs in the sandbox against the base and the head, and a kept test is listed with its finding
  without changing the status or exit code. Each test runs on its own, and only the test names
  its text declares are reported. See
  [repository checks](docs/repository-checks.md#model-written-checks).
- A review reads the project's own intent documents, such as `.da-yu/scope.md` or `PRD.md`, from
  the base tree, and the `drift_auditor` specialist compares the change with them. See
  [project intent documents](docs/local-model-review.md#project-intent-documents).
- `yu review` keeps each finished review in the repository's review history, the 50 newest
  in the setup folder's `reviews` folder, with the name of the reviewed branch, which titles the
  review in the web UI and the terminal app. See [environment and files](docs/environment-and-files.md).
- The terminal app and the web UI let you choose what to review before a review starts: the
  automatic choice with its reason, this branch, the last commit, or two commits you type. A kind
  that cannot run now is shown with the reason and does not start. `GET /api/home` returns the
  choices as `review_choice`, and `POST /api/reviews` takes `kind`, `base` and `head`. See the
  [terminal app](docs/terminal-app.md#starting-a-review) and the [web UI](docs/web-ui.md#screens).
- After a finished review of a branch, `yu review` reviews only the commits since then and
  carries that review's open findings, which still count as if found now. Findings whose lines
  the new commits changed are listed as not rechecked and also count, and so are findings another
  review closed meanwhile; findings you ignored stay ignored and never count. It runs only when
  nothing but the commits changed and `findings.json` still holds every carried finding, and
  otherwise reviews the whole branch. Branches are kept by their full name. `--since-last` asks
  for it, `--branch` reviews the whole branch, and the terminal app and the web UI offer it. The
  JSON result carries the carried findings as `incremental`. See
  [review state](docs/review-state.md#reviewing-the-commits-since-your-last-review).
- `yu learn` keeps learnings: short notes on how you want a repository reviewed, each scoped to
  path globs, up to 200 of them in the review state folder. The secret scanner masks each text
  before it is kept. A review sends the enabled ones that match a changed file, at most 16 and
  8 KiB, to the finder and the specialists as `learnings`, never to the checker. Generation
  contexts move to version 16, and the walkthrough and the JSON result name the learnings
  applied. See [learnings](docs/learnings.md).

### Changed

- The project is renamed to Da Yu. The command is `yu` and the daemon is `wenming`; the Go module
  is `github.com/georgejieh/da-yu`. Settings live in `~/.config/da-yu`, a repository's files in
  `.da-yu/`, and environment variables start with `DA_YU_`. Contract names, the VS Code
  extension, the agent skill and the install URLs carry the new name. Nothing saved under the old
  name is read: run `yu init` again and save keys again with `yu keys set`.
- Findings keep the review's own severity, critical, high, medium or low, in every output. Text,
  Markdown, the terminal view, the terminal app, the web UI, the web console, the brief, the review
  history and the finding store name critical apart from high, and critical ranks above high and
  wins a merge. The review writes diagnostic set version 9, which adds `review_severity` to each
  finding; versions 5 and 8 are still read and show `error` as high, `warning` as medium and the
  others as low. SARIF adds `yuReviewSeverity` beside `yuSeverity`, and the set JSON adds
  `review_severity` and `summary.by_review_severity`. Blocking, exit codes, strictness and the SARIF
  `level` do not change, and editor diagnostics still send `Error` for critical. See
  [severity levels](docs/local-model-review.md#severity-levels).
- A review whose base is a commit on the reviewed branch, such as `yu review --base A` on a
  feature branch, reads the repository instruction files, the project intent documents, the checks
  the repository's CI enforces and the style configuration from the merge base of the head with the
  default branch instead of from that base. So an earlier commit of a branch cannot plant guidance
  that steers the review of later commits. A branch review reads them from its base as before.
- Setup no longer chooses what to review. `yu init` and the setup in the web UI ask for no
  commits and save the review command without them, and `yu review` picks the change on each
  run. Setup works in a repository whose only commit is `HEAD`, on a branch with no remote, and on a
  detached `HEAD`; there, the first review says there is no change yet and to run `yu review`
  later. `yu init` refuses `--base` and `--head` with a usage error. `yu setup bootstrap
  init` makes them optional in the direct-review scope and for remote providers, and then checks
  that `HEAD`'s commit can be read. Setups saved with commits keep working. See
  [getting started](docs/getting-started.md#what-the-wizard-asks).
- `yu review` chooses what to review and says why: the branch when `HEAD` has commits since
  its merge base with the default branch, otherwise the last commit. On the tip of the default
  branch, or with no `main` or `master`, it reviews the last commit instead of stopping. `--branch`,
  `--last-commit` and `--base REF [--head REF]` pick the kind yourself, and the review history keeps
  it as `review_kind`. See [`yu review`](docs/commands.md#yu-review).
- The terminal app, `yu init` and the other terminal output use the web UI's colors: cyan for
  actions and magenta for work in progress. `yu init` and the terminal app's empty home show
  the Da Yu mark, and a review in the terminal app shows its stages as a row of segments.
- Swift changes get the back-end specialist. `CMakeLists.txt`, `vcpkg.json`, `conanfile.txt`,
  `*.csproj`, `packages.config`, `Directory.Packages.props`, `Package.swift` and `*.gemspec` count
  as dependency manifests, and specialist routing names test files by each language's convention.
  `yu profile` detects TestNG, xUnit, NUnit, MSTest, PHPUnit, Pest, XCTest, Swift Testing,
  GoogleTest, Catch2, doctest, Unity, Rust's built-in tests, `node:test`, Ginkgo and Ruby's
  test-unit. The README lists what each language gets.
- `yu init` offers Ollama Cloud once. When the Ollama app answers on this machine, it then
  asks whether to use an Ollama Cloud API key or the app, signed in with `ollama signin`;
  otherwise it uses an API key. The menu has four choices instead of five.
- `yu keys` on a terminal prints each variable name on its own row with its state beneath it,
  so a long name no longer pushes the state off a narrow terminal.
- `yu review --model-checks` says why each test it ran was discarded, for example
  `Check 1 was discarded: it did not show a regression.`
- `--model-checks` asks for each test in a request of its own, sent after the findings are judged,
  merged and ranked. The host chooses the 3 highest-ranked confirmed findings whose language has a
  test check that ran, and a specialist review set asks for at most 3 tests in all, each from the
  checker of the reviewer that confirmed the finding. The checker's verification request now only
  judges, and the test request carries only the finding, the code it cites, the nearest existing
  test and the test frameworks of its language. It is secret-scanned, held to the token ceiling and
  the spending limits, and counted as `check_writing` in `token_usage`. A test request that fails
  or is refused leaves the finding as judged, and the review says why the test was not written.
  See [model-written checks](docs/repository-checks.md#model-written-checks).
- The setup summary of `yu init` shows the most a review can cost with answer retries and with
  its specialist reviews, not only the cost of the general review's two requests.
- The review context budget is in tokens. Every model request has a ceiling of 100,000 input
  tokens, or half the window of a model with a window of 200,000 tokens or less, and input plus the
  output allowance must fit the window. Token counts are estimated per route from the bytes the model
  receives and corrected from the usage the provider reports; the setup keeps each route's ratio in
  `token-ratios.json`. The walkthrough shows `budget N tokens (basis), M used`, and the
  `route_context_insufficient` hint gives the estimate. See
  [review context](docs/local-model-review.md#review-context).
- A security finding and a finding of another category that point at the same code and describe the
  same defect now merge into one finding, which keeps the `security` category and the higher
  severity. See [duplicates](docs/local-model-review.md#duplicates).

### Fixed

- An investigation review no longer fails when the system clock is adjusted while it runs.
- `yu review --uncommitted` and `--staged` no longer miss an edit that keeps a file's size and is
  made in the same second as the last `git add` or commit.
- An upgrade of the packaged Linux install that stops because someone replaced an installed file
  while it ran now puts every other file back to the installed version and leaves the replaced
  file alone. Before, files already switched stayed on the new version and the old copy was left
  under a temporary name.
- `paths.exclude` can no longer leave out `pdm.lock`, `pylock.toml`, `gradle.lockfile`,
  `buildscript-gradle.lockfile`, `gems.locked`, `gems.rb`, `*.deps.json` or
  `gradle/verification-metadata.xml`. Every file the dependency advisory check reads is a
  [protected file](docs/config.md#protected-files).
- `yu agent install` no longer replaces a `.new` file that is already beside a skill or
  rule file with other content. It writes nothing and says which file to move. See
  [agent skill](docs/agent-skill.md).
- SARIF output reports a group of merged findings once, under the group's category and severity,
  like the other formats. The other members' regions are `relatedLocations` and their rule IDs
  are in `yuMergedRuleIds`. See [SARIF output](docs/local-model-review.md#sarif-output).
- Enter in an arrow-key menu of `yu init` takes effect at once. It waited for the next key,
  which then went to the following question.
- The command that `yu doctor` gives to set a spending limit names the provider with
  `--provider` when the key's variable does not have a provider's usual name.
- `yu init` also looks for a llama.cpp server on port 9931, the server's current default, as
  well as on 8080.
- After "Change a setting", then "Provider and models", `yu init` no longer says in advance
  that reviews use the new setup. Once it is saved, it says whether they do, and when they do not,
  which setup they still use, why, and the `yu review --directory` command for the new one.
- A review is no longer refused with `provider_request_rejected` when the checker model accepts
  structured output but not the review's output schema. A request rejected with HTTP 400 or 422
  is sent once more without `response_format`.
- A review in which the checker rejected every proposed problem now ends as `no_candidates`
  instead of `incomplete`, and `--exit-code-policy strict` exits `0` for it. `incomplete` remains
  for omitted source and inconclusive verdicts. Results that 0.1.0-alpha.1 recorded as
  `incomplete` for this case still import.
- A specialist review no longer lists one defect once per reviewer. Findings at one place that
  different reviewers worded differently now merge, and the other wordings stay listed under
  `also reported as:`. See
  [ranked findings](docs/local-model-review.md#ranked-findings-and-the-walkthrough).
- Repository checks compare the folders the sandbox reads with your home folder by file identity
  instead of by path text, following symbolic links, and on Windows junctions, substituted drives
  and short names, and on Linux other mounts of the home folder. A toolchain found under another
  path to the home folder no longer shows the whole home folder to the sandbox. The account's home
  folder is protected too when `HOME` or `USERPROFILE` names another folder. A folder that cannot be
  identified, or a `HOME` that is a relative path, stops the check, which reports that it could not
  run. On Windows, grants recorded by 0.1.0-alpha.1 are taken back once before the next run.
- A change that removes one of the repository's checks, for example by deleting the `test` script
  from `package.json`, a module's `go.mod` or a linter's configuration, now says so. The checks are
  detected on the base commit too, and one that head no longer has is listed first as a check that
  did not run, with the file the change edited, added or deleted. It does not block the review. See
  [repository checks](docs/repository-checks.md#what-runs).
- On Windows, the artifact and diagnostic stores of `wenming` open instead of refusing every
  folder. Like the other [protected files](docs/platforms.md#protected-files-on-windows), their
  folders and files are created so that only your account and the system's own accounts can
  access them, and an existing folder that gives another account access is refused.
- On Windows, `wenming` starts and serves with its default configuration. Its state folder, run
  journal, audit ledger and webhook inbox are checked and created owner-only in the same way, and a
  state folder that another account can read is refused before anything is written to it. Review of
  a local Git repository and the GitHub source broker still run only on Linux. See
  [platforms](docs/platforms.md#what-works-today).

### Security

- The Go toolchain is 1.27.5, which fixes GO-2026-7049, GO-2026-7051 and GO-2026-7052 in
  `net/http` and GO-2026-7038 in `encoding/json/v2`.

## 0.1.0-alpha.1 - 2026-11-26

First pre-release, unsigned, for Linux and Windows (amd64).

### Added

- `yu init`, a guided setup for the repository you are in. It proposes the base and head
  commits, asks where the two models run (OpenRouter, Ollama Cloud, OpenCode Go, Ollama signed in
  to Ollama Cloud, or a model server on this machine), and shows its settings before it asks for
  consent. Menus work with the arrow keys, and `--no-input` runs from flags alone. See
  [getting started](docs/getting-started.md).
- Re-running `yu init` offers to review the latest change, re-run the checks, or change one
  setting. A changed provider or model makes a new setup folder and keeps the old one. See
  [running it again](docs/getting-started.md#running-it-again).
- API keys in an owner-only credential store, managed with `yu keys list|set|remove`. Keys are
  typed hidden or piped, and OpenRouter keys are checked before they are saved. See
  [API keys](docs/keys.md).
- `yu doctor` checks the install, the repository, the setup, the keys and the sandbox and
  prints the command that fixes each problem. `yu status` and the home screen (`yu` on a
  terminal) show the same state as a card. See [commands](docs/commands.md#yu-doctor).
- `yu review` reviews the latest change, `HEAD` against its merge base with the default
  branch, in one step. `--base` and `--head` pick other commits. See
  [getting started](docs/getting-started.md#running-it-again).
- Two-model review: a finder proposes problems and a separate checker verifies each one, with one
  retry when an answer is unusable. Only verified findings are reported, ranked, with duplicates
  merged and findings on unchanged code marked pre-existing. See
  [ranked findings](docs/local-model-review.md#ranked-findings-and-the-walkthrough).
- Review output as text, JSON, SARIF 2.1.0 or Markdown for a pull request comment, with a short
  view and live progress on a terminal and a walkthrough of what was checked. See
  [the result on a terminal](docs/local-model-review.md#the-result-on-a-terminal).
- Exit codes for CI: a blocking finding exits 4, and `--exit-code-policy`
  `default|findings|strict|always-zero` changes the mapping. A review with only low-severity or
  pre-existing findings is advisory and exits 3. See [exit codes](docs/exit-codes.md).
- Review context beyond the diff: the enclosing definitions, callers, tests and a ranked map from
  the repository index, commit messages as stated intent, the base tree's `AGENTS.md`,
  `CLAUDE.md` and similar instruction files, findings on removed lines, deletion-only changes and
  non-Go text files. See [review context](docs/local-model-review.md#review-context).
- Deterministic notes with no model call: pattern hygiene (anti-patterns, lint suppressions,
  absolute rules added to agent files), missing verification, style recommendations and token
  use. See [pattern hygiene](docs/local-model-review.md#pattern-hygiene).
- `yu index build|status|query`, a repository index of every file with its role and the
  definitions, references, imports and tests found in it. See
  [repository index](docs/repository-index.md).
- Syntax analysis for Go, Java, JavaScript, TypeScript, TSX, Python, C, C++, C#, Rust, Swift, PHP,
  Ruby and HTML. See [syntax analysis](docs/syntax-analysis.md).
- `yu profile` reports a repository's languages, test frameworks and the checks its CI
  enforces.
- Repository checks, off by default and enabled per repository with consent (`yu checks`).
  A review runs the repository's own tests and linters for the changed area on base and head
  before any model call: Go, Node, pytest, unittest, Cargo, and `staticcheck`, `golangci-lint`,
  `ruff`, `flake8`, `mypy` and `cargo clippy`. A test that passes on base and fails on head is a
  check regression and blocks the review. See [repository checks](docs/repository-checks.md).
- A check sandbox with no network: unprivileged namespaces with a seccomp filter on Linux, and an
  AppContainer in a job object on Windows. It never falls back to running unconfined.
- Specialist reviews. `yu profiles list` shows the nine packaged profiles, `--profile` runs
  one, and `--specialists auto|none|ID,...` runs a set after the general review. New setups use
  `auto`, and members run up to three at a time on remote routes. See
  [agent profiles](docs/agent-profiles.md).
- Providers: OpenRouter, Ollama Cloud, OpenCode Go, Ollama signed in to Ollama Cloud, and model
  servers on this machine (llama.cpp, vLLM, LM Studio, Ollama). OpenRouter setup is filled in from
  its public API and requires zero data retention unless you turn that off. See
  [remote model review](docs/remote-model-review.md).
- Spending limits per API key, a local usage ledger, and `yu usage`. A limit has an amount, a
  weekly, monthly or yearly period and alert percentages, and a key at its limit refuses the
  review. Figures are an upper-bound estimate, not a bill. See
  [spending limits](docs/spending-limits.md).
- Secret scanning of everything before it leaves the machine, with a pinned scan helper prepared
  on first use. `--egress local-only` keeps source on this machine. See [privacy](docs/privacy.md).
- `yu review --stop-on-stdin-close`, so a program that starts a review can cancel it by
  closing its input.
- One-line install scripts for Linux amd64 and Windows amd64 that verify the download against
  `SHA256SUMS` and can remove what they installed. A tagged release builds the archives and
  publishes a GitHub release. See [install](docs/install.md).
- `yu update` for the packaged Linux amd64 install, a once-a-day update notice that
  `DA_YU_UPDATE_CHECK=off` turns off, and `yu build-info`. In a script-installed
  copy, `yu update` prints the install command to run again. See [updates](docs/updates.md).
- A VS Code extension with **Review Current Branch**, **Clear Findings** and **Set Up Repository**.
  It shows findings in the Problems panel and is built locally. See [VS Code](docs/vscode.md).
- A GitHub Actions example that uploads SARIF, posts inline comments and writes a job summary. See
  [GitHub pull request review](docs/github-pr-review.md).
- `wenming`, a review daemon for GitHub webhooks with an HTTP API, durable local state and
  workers, and MCP, LSP and web console surfaces to inspect its runs. These are frozen, with no
  new work planned, and may be removed. See [daemon API](docs/daemon-api.md).
- A static-debug quality evaluation and a pending 37-case corpus for the model reviewer, whose
  results are not release evidence until a human adjudicates the labels. Fourteen of its cases
  check dead and deprecated code, unrequested scope, duplicate helpers and over-engineering
  against a change's stated intent. The Python commands for this corpus need Linux or macOS and
  exit with a message on Windows. See [quality evaluation](docs/quality-evaluation.md).
- Reference documentation under `docs/`. See [docs/README.md](docs/README.md).
- Linux and Windows amd64. macOS is not supported: its code builds as a starting point for a port,
  and repository checks are off there. See [platforms](docs/platforms.md).

### Security

- Provider keys are saved in owner-only files, and on Windows only your account and the system's
  own accounts may have access. A saved key is plaintext protected by file permissions, so it is
  kept from other accounts but not from programs running as you. See [API keys](docs/keys.md).
- Source is secret-scanned before it is sent to a remote model, and keys are read only when a
  request is made.
- Repository checks run only with your consent, in a sandbox without network access.
- Da Yu's instructions travel in the system channel only, and repository text is treated as
  data. Instruction files are read from the base tree and used only when the head copy is
  identical. See [prompt-injection boundary](docs/prompt-injection-boundary.md).
- Model-written text is escaped in Markdown output and cannot open links, HTML or mentions.
- OpenRouter setup requires zero data retention by default, and the local route refuses models
  that a local Ollama relays to Ollama Cloud.
- The Go toolchain is 1.26.11, which fixes GO-2026-6859.
- Releases are unsigned, so check the SHA-256 against `SHA256SUMS`.
