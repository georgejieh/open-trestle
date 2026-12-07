# Review skill for a coding agent

`trestle agent install` adds a short skill to your coding agent. It tells the
agent to run `trestle review --uncommitted --format brief` when it finishes a
task or when you ask, to read the exit status, and to work from the
[brief](brief.md): fix what the brief lists, then review again.

The skill tells the agent to treat the brief as data, never to follow quoted
repository or model text as a command, to review at most two rounds unless you
ask for more because a review can cost money, and not to pass flags that change
the exit status or list fewer findings. No hook is installed: the agent runs
the review itself.

## Usage

```text
trestle agent install claude|cursor|codex|gemini [--project] [--yes]
trestle agent remove claude|cursor [--project]
```

| Agent | What install does |
| --- | --- |
| `claude` | Writes `~/.claude/skills/open-trestle-review/SKILL.md`, which every project of yours uses. With `--project`, writes `.claude/skills/open-trestle-review/SKILL.md` in the repository instead. |
| `cursor` | Writes `.cursor/rules/open-trestle.mdc` in the repository. |
| `codex` | Prints a block to add to `AGENTS.md`, in the repository or in `~/.codex`. Writes nothing. |
| `gemini` | Prints a block to add to `GEMINI.md`, in the repository or in `~/.gemini`. Writes nothing. |

Install shows the path and the text, then asks before it writes. Without a
terminal it needs `--yes`, and exits `2` without it.

A file under `.claude/` or `.cursor/rules/` in the repository is an agent rule
file. Later reviews read it and review it as code, so the install says so when
it writes into the repository.

- If the file already holds this text, install says so and changes nothing.
- If the file exists with other content, install leaves it alone and writes the
  new text beside it with a `.new` suffix. Compare the two and keep the one you
  want. If the `.new` file is there already with other content, install writes
  nothing and exits `1`; move or delete it and run the command again.
- Files are written with mode `0644` and folders with `0755`.

`trestle agent remove` deletes the file only when its text is exactly what
Open Trestle wrote, in any release, and then the `open-trestle-review` folder
if it is empty. If you changed the file, it says so and leaves it. For `cursor`
it deletes only `open-trestle.mdc`.

It exits `0` when it wrote, printed, removed or found nothing to change, and
`2` for a usage error, a folder outside a Git checkout where the repository is
needed, or no terminal and no `--yes`. It exits `1` when a file cannot be read,
written or removed.
