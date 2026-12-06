# Review state

`trestle review` gives each confirmed finding a key, such as `F-3f9a2c71b0d4`,
and keeps it for the same defect in later reviews of the repository. Reviews
you start from the [terminal app](terminal-app.md) and the [web UI](web-ui.md)
do the same. The keys and what is known about each finding are the
repository's review state.

## Where it is

Each repository has one folder:

```text
~/.local/state/open-trestle/repositories/NAME-XXXXXXXXXXXXXXXX/
```

With `XDG_STATE_HOME` set to an absolute path, it is
`$XDG_STATE_HOME/open-trestle/repositories/NAME-XXXXXXXXXXXXXXXX/`. `NAME` is the
repository name from the setup, and the 16 hex characters come from the
repository's host label, namespace and name. Every setup and every clone of the
repository use the same folder, so changing the models keeps the state. A
repository with no `origin` has the host label `local`, and its folder also
depends on the checkout's path, so two such repositories with one name never
share a folder.

`trestle state` prints the folder and how many findings are in each state:

```text
Review state: /home/you/.local/state/open-trestle/repositories/app-0123456789abcdef
Tracked findings: 3 open, 1 ignored, 1 gone, 2 not reported (7 in all)
```

## What is kept

The folder is private (`0700`) and holds `findings.json` (`0600`) and `.lock`,
which lets one review update the file at a time. For each finding the file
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
findings; a closed finding (`gone` or `not_reported`) is dropped 90 days after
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
partial fingerprint `openTrestleFindingKey/v1`, and the review history keeps
it. The JSON result carries it only for the findings you ignored.

## States

| State | Meaning |
| --- | --- |
| `open` | The last review that covered the finding reported it. |
| `ignored` | You ignored it. See [ignoring a finding](#ignoring-a-finding). |
| `gone` | A later review covered its file and every one of its lines was deleted. |
| `not_reported` | A later review covered its file and did not report it. Model runs vary, so this does not mean it is fixed. |

A review covers a file when it finished, reviewed every changed file and left
no source out, the file is one of the change's files, and the review's head is
the finding's last commit or descends from it. A finding that is reported again
is `open` again, unless you ignored it.

## Ignoring a finding

When a finding does not apply, such as a test fixture that is never deployed,
ignore it by its key:

```sh
trestle findings ignore F-3f9a2c71b0d4 --reason "test fixture, never deployed"
trestle findings reopen F-3f9a2c71b0d4
trestle findings
```

`trestle findings` lists the tracked findings by state, with the reason of each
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
without them: they are reported and count as usual, and `trestle review` says
so in one line.

An ignore holds up to the severity the finding had when you ignored it. When a
later review reports it at a higher severity, the review reports it as usual,
says so in one line, and the finding is `open` again; ignore it again to accept
the new severity. `trestle findings reopen` ends an ignore at once.

The reason is one line of at most 500 bytes. The secret scanner masks it before
it is kept, and `trestle findings ignore` refuses to keep one when the scanner
is not installed. Ignores stay in this folder, on this computer: nothing in the
repository can ignore a finding, and ignores never reach a model. The direct
review that CI runs, `trestle local-git model-review`, does not read this
folder, so nothing is ignored there.

## When the file cannot be read

A review never stops for the review state. When `findings.json` cannot be read,
for example after a hand edit that broke it, or another review holds the lock
for over ten seconds, the review gives its findings keys of their own, ignores
none of them, says so in one line, and leaves the file as it is. `trestle state`
names what is wrong.

## Deleting it

Delete the repository's folder, or just `findings.json`, while no review runs:

```sh
rm -r ~/.local/state/open-trestle/repositories/NAME-XXXXXXXXXXXXXXXX
```

The next review starts again with new keys.
