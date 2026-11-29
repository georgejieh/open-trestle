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

`trestle ui` keeps running until you press Ctrl-C. Closing the browser tab
does not stop it, and a review that is running keeps running when you reload
the page.

## Screens

- **Home:** the current branch and the change a review would cover, with
  Review this branch. Below it are the setup rows, each with the command that
  fixes it, and the recent reviews with their result and cost.
- **Start a review:** turn the [repository checks](repository-checks.md) and
  the [model-written checks](repository-checks.md#model-written-checks) on or
  off for this review, see where the source is sent, and add a note for the
  reviewers. A review compares the committed changes of this branch with its
  merge base on the default branch, as `trestle review` does.
- **Review in progress:** the stages with their times, each reviewer of a
  [specialist review](agent-profiles.md), and the lines `trestle review`
  prints. Stop asks before it stops the review.
- **Findings:** the findings by rank, with a severity filter. The selected
  finding shows its claim, its code from the reviewed commit with its lines
  highlighted, the suggested fix with a Copy button, and any model-written test
  that proves it. The test regressions of the repository's own checks are
  listed too.
- **Doctor:** the checks of [`trestle doctor`](commands.md#trestle-doctor),
  without the live network checks.
- **Setup:** the setup rows. Setup itself runs in a terminal for now:
  run `trestle init`, then reload the page.

The text of a finding is model output, and it may quote the repository. The
page shows it as plain text and never runs or applies it. Check a fix against
the source before you use it.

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
  it is saved, never the key.

A review that starts here runs exactly as `trestle review` does, with the same
setup, secret scanning, sandbox and spending limits, and it is kept in the
[review history](environment-and-files.md).
