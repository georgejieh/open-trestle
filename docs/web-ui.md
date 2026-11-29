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
does not stop it, and a review that is running keeps running when you reload
the page.

## Screens

- **Home:** the current branch and the change a review would cover, with
  Review this branch next to it. Below are the recent reviews, each with its
  verdict, commits, time and cost, and the setup rows, each with the command
  that fixes it, and a line with the result of the doctor checks.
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
- **Findings:** the verdict first, such as Blocked: 2 confirmed problems, then
  the findings by rank, with a severity filter. The selected finding shows its
  claim, its code from the reviewed commit with its lines highlighted, the
  suggested fix with a Copy button, and any model-written test that proves it,
  with its result on base and on head. The test regressions of the
  repository's own checks are listed too. J and K move between findings.
- **Doctor:** the checks of [`trestle doctor`](commands.md#trestle-doctor),
  without the live network checks.
- **Setup:** the setup rows. Setup itself runs in a terminal for now:
  run `trestle init`, then reload the page.

In a narrow window the places move to a tab bar at the bottom, and a
finding opens on its own page with a way back to the list. The page follows
the light or dark appearance of your system.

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
