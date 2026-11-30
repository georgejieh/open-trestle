# Web UI

`trestle ui`, run inside the Git repository you want reviewed, opens Open
Trestle in your browser. It shows the same things as the
[terminal app](terminal-app.md): the setup with anything that needs fixing,
the repository's recent reviews, a review with live progress, the findings
next to their code, and the doctor checks.

```sh
trestle ui              # opens the browser
trestle ui --no-open    # prints the address only
trestle ui --port 8765  # listens on 127.0.0.1:8765 instead of a free port
```

The [desktop app](desktop-app.md) shows the same page in its own window.

`trestle ui` keeps running until you press Ctrl-C. Closing the browser tab
does not stop it, and a review or a checker's answer on its way carries on when
you reload the page. Ctrl-C stops both and waits, up to about a minute and a
half, until a request already sent is counted. A second Ctrl-C ends it at once,
and then that cost may be missing.

## Screens

- **Home:** the current branch and the change a review would cover, with
  Review this branch next to it. Below are the recent reviews, each with its
  verdict, commits, time and cost, the setup rows, each with the command that
  fixes it, and a line with the result of the doctor checks. They run once for
  each `trestle ui`, and again when you open Doctor. Spending shows what each
  API key of the setup spent of its limit, as [`trestle
  usage`](spending-limits.md#seeing-the-state) works it out, with the command
  that sets the limit. It is read from the usage folder only, so it leaves out
  OpenRouter's own figures. A setup without an API key has no Spending.
- **Start a review:** turn the [repository checks](repository-checks.md) and
  the [model-written checks](repository-checks.md#model-written-checks) on or
  off for this review, see where the source is sent, and add a note for the
  reviewers. A review compares the committed changes of this branch with its
  merge base on the default branch, as `trestle review` does.
- **Review in progress:** every step of the review from the start, with the
  time of each finished step and a bar of the steps done, each reviewer of a
  [specialist review](agent-profiles.md) with what it is doing, and the
  lines `trestle review` prints, under Log. Stop asks before it stops the
  review. While a review runs, the sidebar shows it above the other places.
- **Findings:** the reviewed branch (or the time of a review that kept none) and
  the verdict, such as Blocked: 2 confirmed problems, then the findings by rank,
  with a severity filter. The selected finding shows its claim, its code from
  the reviewed commit with its lines highlighted, the suggested fix with a Copy
  button, and any model-written test that proves it, with its result on base and
  on head. The test regressions of the repository's own checks are listed too. J
  and K move between findings. An advisory finding and one withdrawn by its
  [discussion](#discussing-a-finding) are marked in the list.
- **Doctor:** the checks of [`trestle doctor`](commands.md#trestle-doctor),
  without the live network checks.
- **Setup:** the setup rows. Setup itself runs in a terminal for now:
  run `trestle init`, then reload the page.

In a narrow window the places move to a tab bar at the bottom, and a
finding and its discussion each open on their own page with a way back. The page
follows the light or dark appearance of your system.

The text of a finding and of an answer is model output, and it may quote the
repository. The page shows it as plain text and never runs or applies it. Check
a fix against the source before you use it.

## Search

The search field in the sidebar opens the search, and so do Ctrl-K (Cmd-K on a
Mac) and `/` outside a text box. In a narrow window it is the magnifying glass
at the top. It finds the commands, such as Review this branch or Doctor, the
reviews of the history by branch, commit, time and result, and their findings by
title and path. Every word you type has to match. The arrow keys move through
the results, Enter opens one and Esc closes the search. The search runs in the
page and sends nothing.

## Discussing a finding

Beside a finding is its discussion with the checker, as
[`trestle discuss`](local-model-review.md#discussing-a-finding) has it. In a
window narrower than 1200 pixels, **Discuss this finding** opens it. It works for
a finding of any review in the review history, and for a review that just
finished. A review that could not be saved has no discussion.

Write a message of at most 2 KiB. Enter starts a new line. Under the box the page
says what a message sends and where; nothing is sent until you press a button or
Ctrl-Enter (Cmd-Enter on a Mac).

- **Send** (or Ctrl-Enter) asks a question.
- **Re-check with this** asks the checker to check the finding again with the
  message in mind, as `trestle discuss --recheck` does.
- **Stop the answer** stops it. A request already sent is still counted.

Each answer ends with the checker's verdict and its cost. When the provider did
not report the usage, the cost is shown as unknown with the amount counted. A
finding whose latest verdict is withdrawn is marked so; the review's result stays
as it was.

A refused message shows what is wrong and the command that fixes it, and goes
back to the box. An answer that could not be kept in the review history is shown
and marked as not kept while `trestle ui` runs. One message is answered at a time;
while one is, the sidebar shows it and opens its discussion. The answer keeps
coming when you leave the screen or reload the page.

## How it is protected

- `trestle ui` listens only on `127.0.0.1`, and it refuses a request for any
  other host name, so a website that points its own name at your machine
  cannot reach it.
- The address it opens ends in `#token=` and a random key for this session.
  The page keeps the key in memory only, removes it from the address bar, and
  sends it with every request. A request without it, or from another site,
  is refused. Do not share the address while `trestle ui` runs.
- The page loads no outside resources, and its content security policy
  allows scripts and styles from `trestle ui` only.
- Keys never reach the browser: the setup rows name a key's variable and where
  it is saved, and Spending names the variable and its provider, never the key.

A review that starts here runs exactly as `trestle review` does, with the same
setup, secret scanning, sandbox and spending limits, and it is kept in the
[review history](environment-and-files.md). A message to the checker takes the
path of `trestle discuss` in the same way.
