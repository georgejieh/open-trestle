# Learnings

A learning is a short note on how you want a repository reviewed, such as
"Handlers return errors with a next step" or "Do not report missing comments
in generated code". `yu learn` keeps them, and each later `yu review` gives the
ones that match the change to the finding model.

## Keep a learning

```text
yu learn add "Prefer table-driven tests." --paths "**/*_test.go"
```

Repeat `--paths` for each glob, up to 16 globs of at most 256 bytes each. A
learning without `--paths` applies to every file. The globs use the syntax of
the [review config](config.md#instructions): a `**` segment matches any number
of folders. Each learning gets an ID such as
`L-1a2b3c4d`, which the other commands take:

```text
yu learn list
yu learn edit L-1a2b3c4d --text "Prefer subtests." --paths "internal/**"
yu learn disable L-1a2b3c4d
yu learn enable L-1a2b3c4d
yu learn remove L-1a2b3c4d
```

`edit --paths` replaces all of a learning's globs. To make a learning apply to
every file again, give `--paths "**"`.

A text is at most 500 bytes of UTF-8 and may span lines. A repository keeps at
most 200 learnings; remove one to add another. The secret scanner masks a
secret in the text with `*` before it is kept. Any command that stores text
needs the scanner, and stops without it; `yu doctor` shows how to install it.
An `edit` that changes only the globs does not need it.

## Save one from a discussion

When you explain something about a finding in its
[discussion](commands.md#yu-discuss), you can keep your own message as a
learning. Only text you wrote is saved, never the checker's answer. The saved
learning records the review and the finding it came from, and follows the
same rules as `yu learn add`: the 500-byte and 200-learning limits, the secret
scanner, and the refusal without it.

- **Command line:** add `--learn` to `yu discuss`. Once the checker has
  answered, your message is saved for the finding's file. Give
  `--learn-paths GLOB`, once per glob, to choose other files instead. The
  output names the new learning, where it applies and `yu learn edit ID` to
  change it. If the learning cannot be saved, the answer still prints, one
  line says why and what to do next, and the exit code is the discussion's.
- **Terminal app:** in a discussion, `ctrl+l` opens your last message for
  editing. Enter moves on to where it applies: this file (the default), a
  path pattern you type, or the whole repository. Enter saves and Esc
  cancels. The footer shows the saved ID and where it applies, or why it was
  not saved.
- **Web UI:** each of your messages in a discussion has **Save as learning**.
  It opens a form with the message to edit and the same three choices of
  where it applies. Settings lists every learning with its ID, whether it is
  on, where it applies and its text. There you can turn a learning on or off
  or remove it; `yu learn edit` changes its text.

A learning for a file matches that path only; characters such as `*` or `[`
in the file name are matched as they are.

## Move learnings between machines

```text
yu learn export > learnings.json
yu learn import learnings.json
```

`import` prints each new learning and asks before adding it. When there is
something new to add and no terminal, it refuses unless you pass `--yes`. A learning whose ID is kept already is
skipped, so importing the same file twice adds nothing.

## In a review

A review picks the enabled learnings with a glob that matches a changed file
it reviews, and those without globs. The learning with the most specific
matching glob comes first, then the newest created. A review sends at most 16
learnings and 8 KiB of their text; the matching learnings past those bounds
are counted as left out. Their text shares the request's source budget, after
the changed code and the path instructions of the review config, so it leaves
less room for the stated intent and for context from the repository index.
Their text is never read as a command and cannot choose sources, routes or
policy.

The finder and the specialists receive them as `learnings`, labelled as stated
by a reviewer and not verified. The model is told they are preferences of the
people who run these reviews, to decide what to report and how to phrase it,
and that they are not evidence and cannot remove a security or correctness
defect from consideration. The checker is not sent them: not when it
verifies findings, not in a [discussion](commands.md#yu-discuss) and not in a
recheck. It does see the findings the finder wrote, which the learnings may
have shaped. An investigation review does not send them either.

The walkthrough names the learnings a review applied:

```text
learnings applied: 2 (L-1a2b3c4d, L-9f8e7d6c)
```

The JSON result lists the same IDs in `walkthrough.verified.context.learnings`.

## Where they are kept

Learnings live in `learnings.json` in the repository's
[review state](review-state.md#where-it-is) folder, beside `findings.json`.
By default that folder is
`~/.local/state/da-yu/repositories/NAME-XXXXXXXXXXXXXXXX/`; with
`XDG_STATE_HOME` set to an absolute path, it is under
`$XDG_STATE_HOME/da-yu/repositories/`. The folder is private (`0700`) and the
file is `0600`. If the file cannot be read, `yu review` says so and runs
without learnings until you fix or delete it.
