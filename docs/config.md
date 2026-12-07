# Review config

A repository can commit a review config, `.trestle/config.yaml`. `trestle
review` reads it before it sends anything. A repository without the file
gets the defaults.

```yaml
version: 1                       # required
review:
  strictness: standard           # serious | standard | all
paths:
  exclude:                       # changed files left out of the review
    - "docs/generated/**"
    - "**/*.snap"
instructions:                    # review preferences for matching files
  - paths: ["internal/api/**"]
    text: |
      Handlers must read the tenant from the request context before any query.
intent:
  linked_issues: auto            # auto | off; checked, not applied yet
```

## What applies today

| Key | Values | Today |
| --- | --- | --- |
| `version` | `1` | Required. A higher number stops the review: this config needs a newer Open Trestle. |
| `review.strictness` | `serious`, `standard`, `all` | The default level of the review's text and Markdown output, of the [terminal app](terminal-app.md) for that review, and of [`trestle brief`](brief.md). `--strictness` and `--all` win. Default: `standard`. |
| `paths.exclude` | 0 to 32 globs | The review leaves out the changed files they match, in every language. [Protected files](#protected-files) are always reviewed. |
| `instructions` | 0 to 16 items, each with `paths` (1 to 16 globs) and `text` (at most 1 KiB) | Sent to both models with the reviewed changed files the globs match. See [instructions](#instructions). |
| `checks` | 0 to 16 items with `name`, `paths`, `mode` (`error` or `warning`) and `text` (at most 2 KiB) | Refused. This version does not run custom checks yet, so a config that lists any stops the review with exit `2` instead of skipping a check that should block. |
| `intent.linked_issues` | `auto`, `off` | Checked, not applied. |

When the config sets `intent.linked_issues` other than `auto`, the review
prints one line on standard error that names it.

## Instructions

Each entry of `instructions` gives review preferences for the files its
`paths` globs match. When a glob matches a changed file that the review reads,
one that no `paths.exclude` glob leaves out and that is not a lock, vendored or
minified file the review skips, both models receive the entry's
globs and text as `path_instructions`, in the order of the file. An entry that
matches no reviewed file is not sent.

The models treat the text like the repository's instruction files: as the
repository owners' preferences for what to look at. It cannot change the
review's rules, its output, severities or what counts as evidence, and it is
never evidence by itself. The text and globs are scanned for secrets, and a
match is masked, before anything is sent.

The entries sent take at most 8 KiB, counted against the 24 KiB that the
instruction files share, and against the review's source budget after the
changed code. An entry that does not fit, and every matching entry after it,
is left out and counted. The walkthrough says how many entries were sent:
`path instructions from .trestle/config.yaml: 2 applied`, with `, 1 left out
to fit their bound` added when one was left out.

A discussion of a finding sends the same entries as the review it discusses.
A setup whose review runs as an investigation sends no entries; the review
says so on standard error before it starts.

## Excluded files

A changed file that a `paths.exclude` glob matches is not reviewed: its changes
are not sent to the models as changes to review, and the codebase facts do not
list it among the changed files or list its features. When a
reviewed change depends on it, for example by calling a function it defines,
the review can send that part of it as context, read at the reviewed head, on
the same terms as any other file: no priority and no extra budget. The same
holds for an unchanged file that a glob matches.

Findings are never reported in an excluded file, changed or not. Context from
one is marked `not_reviewed`, the models are told not to report defects in it,
and a candidate finding located in it is dropped. A finding in a reviewed file
can still cite it as evidence. The review counts the dropped candidates:
`file: 1 candidate finding dropped: located in files excluded by .trestle/config.yaml`
in the walkthrough, and `walkthrough.candidates_excluded` and
`excluded_path_candidates_omitted` in the JSON result.

The review records an excluded changed file as left out, with the reason
`path_filter`, and shows it wherever it shows what it left out:

- On standard error before the review starts:
  `paths.exclude in .trestle/config.yaml leaves out 2 changed files: docs/generated/api.md, docs/generated/cli.md.`
- In the walkthrough of the text and Markdown output:
  `file: docs/generated/api.md modified +3 -1; not reviewed: excluded by .trestle/config.yaml (docs/generated/**)`,
  and a count, `file: 2 changed files not reviewed: excluded by .trestle/config.yaml`.
- In the JSON result, as `excluded_by` on the file in `walkthrough.files` and
  the count `walkthrough.files_excluded`.
- In the [terminal app](terminal-app.md) and the [web UI](web-ui.md), under
  "Not reviewed: excluded by .trestle/config.yaml".

If the globs leave out every changed file, nothing is sent: the review stops
and says that no changed source could be supplied to the model.

### Protected files

Some files steer the review or the build, so a review always reads them when
they change, whatever `paths.exclude` says:

- the files under `.github/`, `.trestle/`, `.circleci/`, `.buildkite/` and
  `.husky/`, and the CI and pre-commit configuration the review reads
  elsewhere, such as `.gitlab-ci.yml`, `Jenkinsfile` and
  `.pre-commit-config.yaml`;
- instruction and agent rule files: `AGENTS.md`, `CLAUDE.md`, `GEMINI.md`,
  `.cursorrules`, `.windsurfrules`, `.clinerules` and the files of the
  `.clinerules`, `.cursor/rules` and `.claude/rules` folders;
- dependency manifests and lock files, such as `go.mod`, `package.json`,
  `Cargo.lock` and `pnpm-lock.yaml`, in any folder, including every file the
  [dependency advisory check](repository-checks.md#dependency-advisories)
  reads;
- `Dockerfile` and `Dockerfile.*` in any folder;
- the files the security reviewer always reads: `*.key`, `*.pem`, `.env` and
  `.env.*` in any folder.

A glob that names a protected folder or matches a protected file at the root,
such as `**`, `*.md`, `.github/**` or `.claude/**`, is an error:

```text
  ✗ .trestle/config.yaml line 5: exclude glob "**/*.json" covers package.json,
    which reviews always read; narrow the glob to the files to leave out
    (version at 8f39c8f2a1b4, the merge base with main). Nothing was sent. Fix
    the file, or run trestle review --ignore-config.
```

A narrower glob can still match a protected file deeper in the tree, as
`docs/generated/**` matches `docs/generated/package.json`. That file is
reviewed, and the review and `trestle config check` say so:

```text
  … paths.exclude in .trestle/config.yaml matches docs/generated/package.json, which is always reviewed: protected files are never left out.
```

## The file

- At most 64 KiB, UTF-8, with no control characters other than newline and tab.
- A plain subset of YAML: mappings and lists in block style, one-line lists such
  as `["a/**", "b/**"]`, plain and quoted strings, and `|` or `|-` block text.
  Anchors, aliases, tags, flow mappings, document markers, duplicate keys, tabs
  in indentation and nesting deeper than 8 levels are refused.
- Every key is known. An unknown key, such as a misspelled one, is an error.
- Globs are relative paths with `/` between segments, use `*`, `?`, `[...]`
  within a segment and at most one `**` segment, and have no `.` or `..`
  segment.
- Check names are lowercase letters and digits in words joined by `-`, at most
  64 bytes, and unique.

The file is repository data. Nothing in it runs, and only the keys above are
read.

## Which version a review reads

A review reads the file from the merge base of the reviewed head with the
default branch, the same commit that a branch review compares against. When
you review `--base A` on a feature branch, it is not read from `A`: an earlier
commit of a branch cannot change the rules for the review of later commits.
When the head is already on the default branch, the review reads it from its
base instead. Without a default branch, it reads it from the base.

The same commit gives the review its `instructions`, its repository
instruction files, such as `AGENTS.md`, its project intent documents, the checks the repository's CI
enforces, and its style configuration.

So a change that edits `.trestle/config.yaml` does not apply to its own review.
The file is reviewed as code, and the result says which version was used:

```text
review config: the change edits .trestle/config.yaml; the review used the version at 8f39c8f2a1b4
```

## Errors

An invalid file stops the review before anything is sent. It exits `2` and
names the file, the line and the reason:

```text
  ✗ .trestle/config.yaml line 14: unknown key "exlude" (version at 8f39c8f2a1b4,
    the merge base with main). Nothing was sent. Fix the file, or run trestle
    review --ignore-config.
```

## `--ignore-config`

`trestle review --ignore-config` does not read or check the file and uses the
defaults, so no `instructions` are sent. The text output says `review config:
ignored (--ignore-config); the review used the defaults`, and the JSON result
has `"review_config": {"ignored": true}`.

## `trestle config check`

```text
trestle config check [--file PATH | --ref REF]
```

Checks the config and prints each setting as a review reads it. It reads the
working copy's `.trestle/config.yaml`, the file at `--file PATH`, or the
version in the commit `--ref REF`. Each glob is listed with the files that the
current branch changes since its merge base with the default branch and that
it matches. An `instructions` entry counts only the changed files that
`paths.exclude` does not leave out, since only those reach the models:

```text
.trestle/config.yaml is valid.
review.strictness: standard
Changed files of this branch: 4.
paths.exclude:
  docs/generated/**; matches 2 changed files: docs/generated/api.md, docs/generated/package.json; still reviews docs/generated/package.json: protected files are never left out
  **/*.snap; matches no changed file
instructions:
  line 9, 72 bytes of text, for internal/api/**; matches 1 changed file: internal/api/user.go
checks: none
intent.linked_issues: auto
Reviews of this branch read the version at 8f39c8f2a1b4 (merge base with main); your working copy differs, so edits apply once merged.
```

The last line appears for the working copy only. It exits `0` for a valid
config or when there is none, `2` for an invalid config, for a config that
lists `checks`, or for wrong usage, and `1` when the file cannot be read. An
invalid config is reported on standard error with the file, the line and the
reason.
