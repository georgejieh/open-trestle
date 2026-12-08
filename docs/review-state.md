# Review state

`yu review` gives each confirmed finding a key, such as `F-3f9a2c71b0d4`,
and keeps it for the same defect in later reviews of the repository. Reviews
you start from the [terminal app](terminal-app.md) and the [web UI](web-ui.md)
do the same. The keys and what is known about each finding are the
repository's review state.

## Where it is

Each repository has one folder:

```text
~/.local/state/da-yu/repositories/NAME-XXXXXXXXXXXXXXXX/
```

With `XDG_STATE_HOME` set to an absolute path, it is
`$XDG_STATE_HOME/da-yu/repositories/NAME-XXXXXXXXXXXXXXXX/`. `NAME` is the
repository name from the setup, and the 16 hex characters come from the
repository's host label, namespace and name. Every setup and every clone of the
repository use the same folder, so changing the models keeps the state. A
repository with no `origin` has the host label `local`, and its folder also
depends on the checkout's path, so two such repositories with one name never
share a folder.

`yu state` prints the folder and how many findings are in each state:

```text
Review state: /home/you/.local/state/da-yu/repositories/app-0123456789abcdef
Tracked findings: 3 open, 1 ignored, 1 gone, 2 not reported, 0 no longer found (7 in all)
```

## What is kept

The folder is private (`0700`) and holds `findings.json` (`0600`),
`branches.json` (`0600`, see [reviewing the commits since your last
review](#reviewing-the-commits-since-your-last-review)) and `.lock`, which lets
one review update the files at a time. For each finding the file
keeps its key, state, severity (`critical`, `high`, `medium` or `low`; a file
written before critical existed can also hold `hint`), category, title, claim,
path, lines, the
innermost declaration that holds it, and the first and last review that
reported it (the time, the head commit and the review's ID in the setup's
[review history](environment-and-files.md)). Title and claim are the text the
review history already keeps. It also keeps a hash of the text of the
finding's cited lines, never the lines themselves. A finding you ignored also
keeps when you ignored it, your reason, and the severity and the hash of its
lines then.

It never keeps source, prompts, model replies or keys. It keeps at most 2,000
findings; a closed finding (`gone`, `not_reported` or `fixed`) is dropped 90 days after
a review last reported it, and past the bound the closed ones go first, oldest
first. Open and ignored findings are never dropped for their age.

## The key

A key is given when a finding is first seen and is never worked out from its
wording. A later finding keeps the key when it is in the same file (after a
rename without edits), its category is compatible, and either:

- its lines overlap the tracked lines, carried to the new commit by a diff of
  the file, or it sits in the same function, method or other declaration, and
  the two statements share at least half their words; or
- anywhere in the file, the two statements are nearly identical.

When a finding could match two tracked findings, or two findings one tracked
finding, none of them keeps a key. Any doubt gives a new key. Findings on
removed lines get a key for their review only and are not tracked.

Text and Markdown print the key after the location, SARIF carries it as the
partial fingerprint `daYuFindingKey/v1`, and the review history keeps
it. The JSON result carries it only for the findings you ignored.

## States

| State | Meaning |
| --- | --- |
| `open` | The last review that covered the finding reported it. |
| `ignored` | You ignored it. See [ignoring a finding](#ignoring-a-finding). |
| `gone` | A later review covered its file and every one of its lines was deleted. |
| `not_reported` | A later review covered its file and did not report it. Model runs vary, so this does not mean it is fixed. |
| `fixed` | Shown as "no longer found": the commits since your last review changed or deleted its lines, and the checker did not find it when it looked again. It does not count, but this is not proof it is fixed. |

A review covers a file when it finished, reviewed every changed file and left
no source out, the file is one of the change's files, and the review's head is
the finding's last commit or descends from it. A finding that is reported again
is `open` again, unless you ignored it; that includes a `fixed` one.

## Reviewing the commits since your last review

After `yu review` has reviewed a branch, the next `yu review` with no
kind flag reviews only the commits since then:

```text
Reviewing:  the 2 commits since your review of 3f2a9c1b0d4e (open findings carried: 3)
```

It is a review of two commits: the head of your last review against `HEAD`.
`branches.json` keeps, for each branch, the last review that finished, listed
every changed file and left no source out: its head, the merge base with the
default branch, the setup's routes, the review config it read and the findings
open or ignored after it. A review of the branch with `--branch`, or of the
commits since, replaces the entry when it finishes that way; any other review
leaves it as it was. Entries of branches that no longer exist are dropped, and
at most 200 branches are kept, the oldest review going first.

The review runs only when nothing but the commits changed: `HEAD` is on the
same branch and descends from that head, the merge base with the default
branch is the same, and so are the setup's routes and the review config,
including whether `--ignore-config` was given. Otherwise `yu review`
reviews the whole branch, as `--branch` does. `--since-last` asks for this
review and says why when it cannot run; `--branch` always reviews the whole
branch. With no commits since your last review, `yu review` sends nothing
and suggests `--branch`.

The instructions, enforced checks and review config come from the merge base
with the default branch, never from the head of your last review, which is a
commit of the branch. No finding is pre-existing in this review, because lines
the commits since left as they were can still be part of the branch's change.

The findings of your last review that this one does not report again are
carried:

- A finding on lines the commits since left as they were is listed under
  "Still open since" with its key, moves with its lines, and counts as if this
  review had found it: it blocks CI and sets the exit code under every
  `--exit-code-policy`. A finding you ignored is listed there too and never
  blocks.
- An open finding whose lines the commits since changed or deleted goes to
  the checker again (see below). A changed one moves to its new lines first.
- A finding you ignored whose lines the commits since deleted is `gone`; one
  whose lines they changed moves to its new lines and is listed under "Not
  rechecked". It still never blocks.

When the review finishes, it sends the checker one more request: the open
findings whose lines changed or were deleted, at most 16, the most severe
first and then by key. The checker is never a model that reported any of
them, by the [review history](environment-and-files.md). A changed finding is
sent at its new lines. A deleted one is sent at its removed lines when the
review's source holds them, as it does for a deleted file. A finding whose
first review is no longer in the history, or whose lines cannot be followed,
is not sent. The request is secret-scanned, checked against your spending
limits and recorded in `yu usage` under a run ID of its own, as a review's
checker request is. Then:

- A finding the checker confirms is listed under "Still open since" at its
  new lines and counts as if found now.
- A finding the checker does not find is listed under "No longer found" and
  does not count. Its state becomes `fixed`. That never means it is proven
  fixed; a later review that reports it opens it again.
- Every other finding, including one the checker cannot tell, one past the
  first 16, or every one when the request is refused or fails, is listed under
  "Not rechecked" and still counts as if found now. `yu review --branch`
  checks it again.

One line says what came of the recheck, such as `Rechecked 3 earlier findings
whose lines changed: 1 still open, 2 no longer found, 0 not rechecked.`, with
its cost, or that it did not happen and why. A recheck that does not happen
never fails the review.

Text, Markdown, the terminal view and the web UI list the three sections and
the line; the [brief](brief.md) lists the counted ones and says how many it
left out. The JSON result carries them under `incremental` (see
[local model review](local-model-review.md)). A review of the commits since
never closes a finding it did not report, except one the checker no longer
found.

## Ignoring a finding

When a finding does not apply, such as a test fixture that is never deployed,
ignore it by its key:

```sh
yu findings ignore F-3f9a2c71b0d4 --reason "test fixture, never deployed"
yu findings reopen F-3f9a2c71b0d4
yu findings
```

`yu findings` lists the tracked findings by state, with the reason of each
one you ignored. In the [terminal app](terminal-app.md), `i` on the findings
screen ignores the selected finding or reopens it; the [web UI](web-ui.md) has
**Ignore** and **Reopen** on each finding, an **Ignored** filter, and the
findings you ignore under **Settings**.

A finding on removed lines cannot be ignored: later reviews cannot follow
removed lines, so such a finding gets a key for its review only and is
reported each time. Each surface says so when you try.

An ignore follows a finding more strictly than its key does. A later finding
keeps the ignore only when it keeps the key and also has the same category, a
nearly identical statement, and cited lines whose text, without the white space
around each line, is the text you ignored. Moved code keeps the ignore. A
finding that would keep the key but fails one of these, such as another defect
in the same function, is reported under a key of its own with the note
"resembles the ignored finding F-..., but not closely enough for the ignore to
hold", and the ignore stays as it was.

A later review that reports the finding you ignored:

- lists it apart, under "Ignored by you", and counts it there; text and
  Markdown list it with its reason only with `--all`, at most 32 of them, and
  count the rest;
- never blocks on it, under any `--exit-code-policy`: when no other finding
  blocks and no check regression is found, the review is advisory
  (`ci_disposition` `inconclusive`), as when every finding is low severity;
- marks it in the JSON result under `ignored_findings`, and in a review set
  with `ignored` and `ignore_reason` on the finding;
- gives it a SARIF `suppressions` entry of kind `external` with your reason;
- leaves it out of the [brief](brief.md) of the whole review, which says how
  many it left out. A brief of that one finding says that you ignored it.

A result that the ignored findings would push past its size bound is written
without them: they are reported and count as usual, and `yu review` says
so in one line.

An ignore holds up to the severity the finding had when you ignored it. When a
later review reports it at a higher severity, the review reports it as usual,
says so in one line, and the finding is `open` again; ignore it again to accept
the new severity. `yu findings reopen` ends an ignore at once.

The reason is one line of at most 500 bytes. The secret scanner masks it before
it is kept, and `yu findings ignore` refuses to keep one when the scanner
is not installed. Ignores stay in this folder, on this computer: nothing in the
repository can ignore a finding, and ignores never reach a model. The direct
review that CI runs, `yu local-git model-review`, does not read this
folder, so nothing is ignored there.

## When the file cannot be read

A review never stops for the review state. When `findings.json` cannot be read,
for example after a hand edit that broke it, or another review holds the lock
for over ten seconds, the review gives its findings keys of their own, ignores
none of them, says so in one line, and leaves the file as it is. `yu state`
names what is wrong.

## Deleting it

Delete the repository's folder, or just `findings.json` or `branches.json`,
while no review runs:

```sh
rm -r ~/.local/state/da-yu/repositories/NAME-XXXXXXXXXXXXXXXX
```

The next review starts again with new keys.
