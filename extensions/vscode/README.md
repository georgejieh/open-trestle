# Da Yu for VS Code

Da Yu for VS Code reviews the current branch with `yu review` and
shows the findings in the Problems panel.

## Requirements

- The `yu` CLI, on `PATH` or set in `daYu.executable`.
- A local folder of a Git repository, opened as a trusted workspace.
- A setup for the repository, made once with `yu init`. **Da Yu:
  Set Up Repository** runs it in a terminal that stays open after it ends.

## Commands

- **Da Yu: Review Current Branch** runs
  `yu review --format sarif --stop-on-stdin-close` in the folder of the
  active editor, or the first folder. It reviews the committed `HEAD` against
  its merge base with the default branch; uncommitted edits are not included.
  The progress notification shows the CLI's latest line, and the **Da
  Yu** output channel keeps all of them. Cancel stops the review the way
  Ctrl-C does. One review runs at a time.
- **Da Yu: Clear Findings** removes the findings from the Problems panel.
- **Da Yu: Set Up Repository** opens a terminal in your default shell and runs `yu init` there, so its summary stays readable and you can run it again. Running it again replaces the earlier setup terminal.
- **Da Yu: Check Setup** runs `yu doctor`, which checks the
  install, the repository, the setup and the keys, and shows its report in the
  **Da Yu** output channel.

A finished review replaces the earlier findings and shows a one-line summary.
A finding's message ends with its unverified fix guidance, when there is one,
and a reminder to check it against the source before you edit. An empty list
is not a clearance. When the review writes no result, the earlier findings
stay and the CLI's last line is shown, for example "Run yu init here
first".

## Setting

`daYu.executable` (default `yu`) is the command name or the
absolute path of the CLI. It is a machine setting, so a repository's own
settings cannot change it.

## What runs and what is sent

The extension starts the CLI directly, without a shell, with a short list of
environment variables: the paths, temporary folders and proxy settings it
needs, the `XDG_*` folders and the `DA_YU_PROVIDER_*` key variables.
Other variables, such as `DA_YU_API_TOKEN`, are not passed on. The
extension stores no keys.

A review sends what `yu review` sends with your setup; see
[local model review](https://github.com/georgejieh/da-yu/blob/main/docs/local-model-review.md).
It runs git in the repository and may run the repository's checks in a
sandbox, so the extension works only in a trusted workspace.
