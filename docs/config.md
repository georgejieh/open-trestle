# Review config

A repository can commit a review config, `.trestle/config.yaml`. `trestle
review` reads it before it sends anything. A repository without the file
gets the defaults.

```yaml
version: 1                       # required
review:
  strictness: standard           # serious | standard | all
paths:
  exclude:                       # checked, not applied yet
    - "docs/generated/**"
    - "**/*.snap"
instructions:                    # checked, not applied yet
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
| `paths.exclude` | 0 to 32 globs | Checked, not applied. A later version leaves the changed files they match out of the review. |
| `instructions` | 0 to 16 items, each with `paths` (1 to 16 globs) and `text` (at most 1 KiB) | Checked, not applied. A later version gives the text to the models for the files the globs match. |
| `checks` | 0 to 16 items with `name`, `paths`, `mode` (`error` or `warning`) and `text` (at most 2 KiB) | Refused. This version does not run custom checks yet, so a config that lists any stops the review with exit `2` instead of skipping a check that should block. |
| `intent.linked_issues` | `auto`, `off` | Checked, not applied. |

When the config sets `paths.exclude`, `instructions`, or `intent.linked_issues`
other than `auto`, the review prints one line on standard error that names
them.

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

The same commit gives the review its repository instruction files, such as
`AGENTS.md`, its project intent documents, the checks the repository's CI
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
defaults. The text output says `review config: ignored (--ignore-config); the
review used the defaults`, and the JSON result has `"review_config":
{"ignored": true}`.

## `trestle config check`

```text
trestle config check [--file PATH | --ref REF]
```

Checks the config and prints each setting as a review reads it. It reads the
working copy's `.trestle/config.yaml`, the file at `--file PATH`, or the
version in the commit `--ref REF`. Each glob is listed with the files that the
current branch changes since its merge base with the default branch and that
it matches:

```text
.trestle/config.yaml is valid.
review.strictness: standard
Changed files of this branch: 4.
paths.exclude:
  docs/generated/**; matches 1 changed file: docs/generated/api.md
  **/*.snap; matches no changed file
instructions:
  line 9, 72 bytes of text, for internal/api/**; matches 1 changed file: internal/api/user.go
checks: none
intent.linked_issues: auto
.trestle/config.yaml sets paths.exclude, instructions, which this version of Open Trestle checks but does not apply yet.
Reviews of this branch read the version at 8f39c8f2a1b4 (merge base with main); your working copy differs, so edits apply once merged.
```

The last line appears for the working copy only. It exits `0` for a valid
config or when there is none, `2` for an invalid config, for a config that
lists `checks`, or for wrong usage, and `1` when the file cannot be read. An
invalid config is reported on standard error with the file, the line and the
reason.
