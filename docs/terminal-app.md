# Terminal app

Run `yu` on its own, in a terminal, inside the Git repository you want
reviewed. It opens a full-screen app with this repository's setup, its recent
reviews and a review you can start and watch, and it lets you read each
finding next to its code. Press `q` to quit, and `?` on any screen without a
text box for its keys.

The app needs a terminal of at least 60 columns and 20 rows. From 98 columns on,
the home, a review and the findings show two columns; a narrower terminal shows
one.

Without a terminal, or when `TERM=dumb` is set, `yu` prints the usage text
and exits `2` instead, so scripts are not affected. Every
screen is also a command: `yu review`, `yu status`, `yu doctor`,
`yu init`, `yu keys` and `yu usage`.

## Home

The home screen shows the setup, with the models, where reviews run, the key
and any newer release. A row that needs action is marked `✗` or `!`, with the
command that fixes it beneath it. Below it is what each API key of the setup
spent of its limit, as [`yu usage`](spending-limits.md#seeing-the-state)
works it out, with the command that sets the limit when there is room for it. It
is read from the usage folder only, so it leaves out OpenRouter's own figures,
which `u` shows. A setup without an API key has no spending. With the setup are
the recent reviews of this repository, newest first, with their result and cost.
A review that did not run says why at the top.

| Key | Action |
| --- | --- |
| `r` | Review this branch (see [starting a review](#starting-a-review)). |
| `f` | Open the findings of the last review. |
| `↑` `↓`, `Enter` | Choose a recent review and open its findings. |
| `s` | Run `yu init` to set up or check this repository. |
| `k` | Run `yu keys`. |
| `u` | Run `yu usage`. |
| `d` | Run the [doctor](#doctor) checks. |
| `U` | Run `yu update`, when a newer release is available. |
| `/` | List every action of this screen with its key. Type to filter by name, `↑` `↓` choose, `Enter` runs the action as its key would, `Esc` closes the list. |
| `Esc` | Close the notice of a review that did not run. |
| `q` | Quit. While a review or an answer of the checker is on its way, the app asks first, then stops it and quits when it has ended. |

The commands that `s`, `k`, `u` and `U` run take over the terminal until they
finish. Press Enter afterwards to return to the app.

## Starting a review

Before a review starts, a screen shows what it will do. At the top you choose
what to review, the same
[kinds of review](commands.md#yu-review) as `yu review`:

- **Automatic** is what `yu review` chooses without a flag, with the
  reason under it.
- **Since review** is HEAD against the head of your last finished review of
  the branch, as `yu review --since-last` reviews it. It is listed only
  after such a review (see
  [review state](review-state.md#reviewing-the-commits-since-your-last-review)).
- **This branch** is the branch against its merge base with the default branch.
- **Last commit** is HEAD against its first parent.
- **Uncommitted** is your staged, unstaged and untracked changes against HEAD,
  as `yu review --uncommitted` reviews them. It is listed only when you
  have such changes.
- **Two commits** is a base and a head you type. The head is HEAD when you leave
  it empty.

A kind that cannot run now is dimmed with the reason, such as a branch with no
commits since its merge base, and does not start. The other kinds leave
uncommitted changes out.

| Key | Action |
| --- | --- |
| `↑` `↓` | Choose what to review. |
| `b`, `h` | Type the base or the head of a review of two commits. `Tab` moves from the base to the head, and `Enter` or `Esc` ends typing. |
| `c` | Turn the [repository checks](repository-checks.md) on or off for this review. They start on when you have allowed them with `yu checks on`, and off otherwise. |
| `m` | Turn the [model-written checks](repository-checks.md#model-written-checks) on or off. They need the repository checks. |
| `n` | Write a [note for the reviewers](local-model-review.md#the-reviewer-note): Enter starts a new line, the arrow keys move, Ctrl-U clears it and Esc ends it. Pasting works too. |
| `Enter` | Start the review. For two commits without a base, type the base first. |
| `Esc` | Go back without starting. |

The screen also says where the source is sent. A choice made here applies to
this review only; `yu checks` saves one.

## A review in progress

While a review runs, the app shows its stages as a row of segments, one for each,
and beneath it each stage by name with its state: `✓` and the time it took when
done, a spinner while running, `○ waiting`, `· skipped`, or `✗ stopped` when
the review ended during it. In the row a done stage is solid, the running one
shaded, a waiting one dashed, a skipped one dotted and a stopped one crossed.
Below are each reviewer of a [specialist review](agent-profiles.md) with what it
is doing, and the lines that `yu review` prints, such as a spending
warning.

| Key | Action |
| --- | --- |
| `h` | Go back to the home screen. The review keeps running. |
| `Esc` | Stop the review. The app asks first; `y` stops it. |

When the review ends, its findings open. If another screen shows, the app stays
there and the last line says that the review finished; `f` on the home screen
opens its findings.

## Findings

The top line names the reviewed branch, when the review kept it. The findings
are listed by rank, with their severity, title and place. The selected finding
shows its claim, where it comes from, the reviewers that found it, its code, the
suggested fix and any model-written test that proves it. What else the review
says follows: the [risk rating](local-model-review.md#risk-rating) and the
order to read the changed files in, why it did not finish, reviewers that
stopped, the test regressions that the repository's own checks found, the
changed files that the [review config](config.md#excluded-files) left out, and
your note. An advisory
finding and one withdrawn by its discussion are marked in the list.

The code comes from the reviewed commit in the repository's objects, not from
your working tree, with a bar beside the finding's lines. A finding on removed
lines shows the base commit's lines.

| Key | Action |
| --- | --- |
| `↑` `↓`, `j` `k` | Choose a finding. |
| `PgUp` `PgDn` | Scroll the finding. |
| `a` | Open the [discussion](#discussing-a-finding) of the finding. |
| `o` | Open the file at the finding's line in your editor. |
| `c` | Copy the suggested fix to the clipboard. |
| `b` | Copy the finding as a [brief for a coding agent](brief.md) to the clipboard. |
| `B` | Copy the whole review as a brief. |
| `i` | [Ignore](review-state.md#ignoring-a-finding) the finding in later reviews, or reopen a finding you ignored. |
| `t` | Show or hide the model-written test. |
| `v` | Change which findings the list shows: standard, serious or all. |
| `/` | List every action of this screen; type to filter, and `Enter` runs one. |
| `Esc` | Go back to the home screen. |

`b` and `B` build the brief as `yu brief` does, from the saved review, and
copy it when it is ready. `B` lists the findings of the standard level, or the
level the review config set, without those a discussion withdrew.

The list starts at the level that `review.strictness` in the
[review config](config.md) set for the review, else at the standard level,
which shows the critical, high and medium findings, or the first 10 findings
when there are none of those. Serious shows
only the critical, high and medium findings, and all shows every finding.
Critical shows in reversed color, so it stands apart from high also without
color. A line beside
the findings counts those the level leaves out.

`o` uses `VISUAL`, then `EDITOR`, and otherwise the first of `nano`, `vi` and
`notepad` that is installed. It starts the editor directly, without a shell,
and opens only a file inside this repository. For `vi`, `vim`, `nvim`, `nano`,
`emacs`, `micro`, `hx`, `kak`, `code`, `codium`, `subl` and `zed` it opens the
finding's line. A finding on removed lines has nothing to open.

`i` asks for a one-line reason, of at most 500 bytes, kept on this computer
only. `Enter` ignores the finding and `Esc` cancels. A finding you ignored is
listed only at the all level, marked as ignored, with your reason, and never
blocks. A finding on removed lines, or without a key, cannot be ignored, and
the status line says why. A finding that resembles one you ignored, but not
closely enough for the ignore to hold, is reported with a line that names it.

`c` copies through the terminal (OSC 52). Some terminals do not allow it, or
ask first.

The text of a finding is model output, and it may quote the repository. The app
shows it as plain text and never runs or applies it. Check a fix against the
source before you use it.

## Discussing a finding

`a` on the findings screen opens a discussion of the selected finding with the
checker, as [`yu discuss`](local-model-review.md#discussing-a-finding)
does. It works for a finding of any review in the
[review history](#review-history), and for a review that just finished. A
review that could not be saved has no discussion.

The screen shows the finding, the earlier messages and answers, and a box for
your message of at most 2 KiB. Above the last line it says what a message sends
and where: your message, the earlier messages, the finding, its code and
related source of the review go to the checker's provider after the secret
scan. Nothing is sent until you press `Enter` or `Ctrl-R`.

Each answer ends with the checker's verdict and its cost. When the provider did
not report the usage, the cost is shown as unknown with the amount counted. A
finding whose latest verdict is withdrawn is marked so in the list; the review's
result stays as it was.

A refused message shows what is wrong and the command that fixes it, and goes
back to the box. An answer that could not be kept in the review history is shown
and marked as not kept. One message is answered at a time.

| Key | Action |
| --- | --- |
| `Enter` | Send the message as a question. |
| `Ctrl-R` | Send the message and ask the checker to check the finding again with it in mind, as `yu discuss --recheck` does. |
| `Shift-Enter`, `Alt-Enter`, `Ctrl-J` | Start a new line. A terminal that does not tell `Shift-Enter` from `Enter` needs one of the other two. |
| Arrows, `Home`, `End`, `Backspace`, `Delete`, `Ctrl-W`, `Ctrl-U` | Edit the message; `Ctrl-W` deletes a word and `Ctrl-U` clears the box. Pasting works too. |
| `PgUp` `PgDn` | Scroll the discussion. |
| `Ctrl-L` | Save your last message as a [learning](learnings.md#save-one-from-a-discussion). |
| `Ctrl-C` | Stop the answer. A request already sent is still counted. |
| `Esc` | Go back to the findings. The checker keeps answering. |

`Ctrl-L` opens your last sent message in the box for editing; the checker's
answer is never saved. `Enter` moves on to where the learning applies: this
file (the default), a path pattern you type, or the whole repository; the
arrows choose. `Enter` then saves it and `Esc` cancels at either step. The
footer shows the saved ID and where it applies, such as
`Saved as L-1a2b3c4d for calc/calc.go`, or why it was not saved.

## Doctor

`d` runs the checks of [`yu doctor`](commands.md#yu-doctor) without
the live network checks, and lists each problem with the command that fixes
it.

| Key | Action |
| --- | --- |
| `↑` `↓`, `PgUp` `PgDn` | Scroll. |
| `r` | Run the checks again. |
| `s` | Run `yu init`. |
| `Esc` | Go back to the home screen. |

## Review history

Every review that `yu review` or the app runs is kept in the setup
folder's `reviews` folder, the 50 newest of them. Each record holds the review
as you read it, never source, prompts, model replies or keys. The
[discussions](local-model-review.md#discussing-a-finding) of its findings are
kept beside it. See [environment and files](environment-and-files.md).

## Colors

The app asks the terminal for its background color and uses a dark or a light
palette to match, the same as the [web UI](web-ui.md): ink, with cyan for keys,
actions and the selected row, and magenta for work in progress, such as a
running review. Text keeps the terminal's own color. A terminal with 16 colors
gets its own cyan and magenta. `NO_COLOR`, set to anything, turns color off. No
meaning depends on color alone: severities, results and states are words or
marks, and the selected row has a bar at its start.

While the home screen has no review to list, it shows the Da Yu mark in
the space below: a span in cyan on two piers, the left one in the text color and
the right one magenta.
