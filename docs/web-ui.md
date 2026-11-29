# Web UI

`trestle ui`, run inside the Git repository you want reviewed, opens Open
Trestle in your browser. It shows the same things as the
[terminal app](terminal-app.md): the setup with anything that needs fixing,
the repository's recent reviews, a review with live progress, the findings
next to their code, and the doctor checks. It also
[sets the repository up](#setup).

```sh
trestle ui              # opens the browser
trestle ui --no-open    # prints the address only
trestle ui --port 8765  # listens on 127.0.0.1:8765 instead of a free port
```

`trestle ui` keeps running until you press Ctrl-C. Closing the browser tab
does not stop it, and a review, a checker's answer on its way or a setup carries
on when you reload the page. Ctrl-C stops them, and waits, up to about a minute
and a half, until a request already sent is counted and a setup being saved is
finished. A second Ctrl-C ends it at once, and then that cost or part of the
setup may be missing.

## Screens

- **Home:** the current branch and the change a review would cover, with
  Review this branch next to it. Below are the recent reviews, each with its
  verdict, commits, time and cost, the setup rows, each with the command that
  fixes it, and a line with the result of the doctor checks. They run once for
  each `trestle ui`, and again when you open Doctor or finish a setup. Spending
  shows what each API key of the setup spent of its limit, as [`trestle
  usage`](spending-limits.md#seeing-the-state) works it out, with the command
  that sets the limit. It is read from the usage folder only, so it leaves out
  OpenRouter's own figures. A setup without an API key has no Spending. Without
  a setup, Home offers Set up this repository.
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
- **Setup:** the setup rows, and the [setup](#setup) itself.

In a narrow window the places move to a tab bar at the bottom, and a
finding and its discussion each open on their own page with a way back. The page
follows the light or dark appearance of your system.

The text of a finding and of an answer is model output, and it may quote the
repository. The page shows it as plain text and never runs or applies it. Check
a fix against the source before you use it.

## Setup

**Set up this repository** on Home does what
[`trestle init`](getting-started.md) does, with the same questions, checks and
saved files, in five steps:

1. **Where models run:** the provider, a model server found on this machine, and
   the API key. The page sends no request to a provider or to a model server
   before you pick it.
2. **Models:** the finder and the checker, from the provider's model list with
   the families, limits and prices it reports, and any limit or price it does
   not. The checker must be a different model; one from another family is
   recommended.
3. **Spending limit:** a monthly [limit](spending-limits.md) for the key, or
   none.
4. **Repository checks:** whether reviews run the
   [repository's own tests](repository-checks.md).
5. **Review and save:** every setting and what you state by saving it. OpenCode Go
   asks for its [evidence](remote-model-review.md#opencode-go) here. A page that
   `trestle ui` fetched counts once you confirm the address it was read from,
   after any redirect, and its SHA-256.

Nothing is saved until the last step, and no model request is sent, except two
test requests to a local server if you ask for them. A finished setup returns to
Home. When something needs a terminal, such as `ollama signin`, the page shows the
command and a Check again button.

**Change setup** replaces the key, the spending limit or the checks answer of a
saved setup at once. An empty amount keeps the limit; Remove the limit removes
it. Another provider or other models make a new setup in a new folder, as
[`trestle init` does](getting-started.md#changing-the-setup). The names, another
key variable, another setup folder and the Ollama sign-in test stay with
`trestle init`.

One setup is in progress at a time. It ends when you cancel it or stop
`trestle ui`; a window that still shows it then changes nothing. While a review
runs or the checker answers, `trestle ui` refuses to start a setup, to save one
and to change the key, the limit or the checks answer of a saved one; you can
still go through the steps of a setup that is open. While any of those is being
saved, it refuses to start a review or to send the checker a message. A setup
that `trestle init` saved meanwhile is never overwritten. When the commits
changed since you looked at them, saving asks you to look again, and it saves
the commits you confirmed.

A key typed here is kept in the memory of `trestle ui` until the last step, and
then saved in the [credential store](keys.md). It is not asked for when its
variable is set.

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
- A key is sent from the browser once, when you type it during setup, in a small
  request of its own. The key is never sent back: the page shows its length and,
  for a key of 12 characters or more, its last four characters, and the setup
  rows and Spending name its variable and where it is saved. The page
  clears the field when it sends the key and stores nothing.

A review that starts here runs exactly as `trestle review` does, with the same
setup, secret scanning, sandbox and spending limits, and it is kept in the
[review history](environment-and-files.md). A message to the checker takes the
path of `trestle discuss` in the same way.
