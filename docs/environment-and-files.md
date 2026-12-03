# Environment variables and files

This page lists the `OPEN_TRESTLE_*` variables you can set and the paths the
programs write for you to use. The daemon's own storage under `--state-dir` is
described in [the daemon API](daemon-api.md#what-the-state-directory-may-contain).
Open Trestle never puts a key value in a command line, a result, a log or a
setup file. Variables marked secret hold a credential, so set them from your
shell or a secret manager, never in a file in the repository.

## For everyday use

| Variable | Secret | Read by | Meaning |
| --- | --- | --- | --- |
| `OPEN_TRESTLE_PROVIDER_<NAME>` | yes | `trestle review`, `init`, `keys`, `local-git model-review` | An API key for a remote provider. You choose the name, such as `OPEN_TRESTLE_PROVIDER_OPENROUTER`, and the setup records which variable each route uses. A key in the environment wins over a saved key. See [API keys](keys.md). |
| `OPEN_TRESTLE_UPDATE_CHECK` | no | the terminal app and `trestle review` | `off`, `0`, `false` or `no` turns off the once-a-day update notice. See [updates](updates.md). |

Other variables that change behavior:

| Variable | Effect |
| --- | --- |
| `XDG_CONFIG_HOME` | Where the credential folder lives, if absolute. The ChatGPT sign-in folder is beside it. |
| `XDG_STATE_HOME` | Where the usage folder, the review state folders and the update-check cache live, if absolute. The setup folder does not follow it. |
| `XDG_DATA_HOME` | Where the local update folder lives, if absolute. |
| `HOME` | The base for the defaults below when an XDG variable is unset or not absolute. |
| `USERPROFILE` | On Windows, the base for the scan cache when `XDG_CACHE_HOME` is unset or not absolute. |
| `TMPDIR` | Where `trestle update` makes its private working folder and the check sandbox keeps its scratch and Go seed folders. |
| `NO_COLOR`, `TERM=dumb` | Turn color off. `TERM=dumb`, like a missing terminal, also turns the terminal app off. `COLORTERM=truecolor` or `24bit` selects 24-bit color. |
| `HTTPS_PROXY` | Used by the update check and the update download. |

## For the daemon and operators

| Variable | Secret | Read by | Meaning |
| --- | --- | --- | --- |
| `OPEN_TRESTLE_API_TOKEN` | yes | `trestled`, `trestle runs`, `trestle admin runtime status`, `trestle mcp`, `trestle lsp` | The operator bearer token of the daemon API (at least 32 bytes). Pass the observer token here for a read-only client. See [daemon API](daemon-api.md). |
| `OPEN_TRESTLE_OBSERVER_TOKEN` | yes | `trestled`, `setup bootstrap check` | The separate, read-only observer token. |
| `OPEN_TRESTLE_API_URL` | no | `trestle runs`, `admin runtime status`, `mcp`, `lsp` | The daemon address, `http://127.0.0.1:8741` by default. `--server` overrides it. |
| `OPEN_TRESTLE_GITHUB_WEBHOOK_SECRET` | yes | `trestled` | The GitHub webhook HMAC secret. See [webhook ingress](webhook-ingress.md). |
| `OPEN_TRESTLE_GITHUB_API_TOKEN` | yes | `trestled` | The legacy source-acquisition token. If it is unset, acquisition is anonymous. See [GitHub source acquisition](github-source-acquisition.md). |
| `OPEN_TRESTLE_GITHUB_SOURCE_BROKER_CONFIG` | no | `trestled` | The path of the protected source-broker descriptor. |
| `OPEN_TRESTLE_GITHUB_APP_PRIVATE_KEY` | yes | the GitHub source broker | The pinned GitHub App private key, held on the host. See [GitHub source acquisition](github-source-acquisition.md). |

## Paths

`~` is your home folder. An XDG variable applies only when it is set to an
absolute path.

| Path | Holds | Mode |
| --- | --- | --- |
| `$XDG_CONFIG_HOME/open-trestle/credentials/`, default `~/.config/open-trestle/credentials/` | Saved API keys, one file per variable name. See [API keys](keys.md). | folder `0700`, files `0600`, owned by you |
| `$XDG_CONFIG_HOME/open-trestle/chatgpt/`, default `~/.config/open-trestle/chatgpt/` | The ChatGPT sign-in: `account-<32 hex>.json`, one per account, with its email, the client ID OpenAI issued and its tokens; `pause-<32 hex>.json`, set when OpenAI answered that the account's plan usage limit is reached: until when no review, setup or program sends a plan request of the account (after the seconds the answer's `Retry-After` header names, at most 31 days, or, without one, ten minutes, a wait Open Trestle chose; this is when Open Trestle tries again, not when the limit resets, which ChatGPT's usage settings show), with no token in it, removed once that time has passed or when the account signs in again; `host-id`, this machine's ID for OpenAI; and `lock`, which keeps two programs from renewing a token or writing a file at once. Signing out deletes an account's tokens and keeps its client ID. | folder `0700`, files `0600`, owned by you |
| `~/.local/state/open-trestle/NAME-XXXXXXXX/` | The setup folder for one repository. Its name is the repository folder's name plus the first eight hex characters of the SHA-256 of the checkout path. | `0700` |
| `$XDG_STATE_HOME/open-trestle/usage/`, default `~/.local/state/open-trestle/usage/` | The spending limits and the usage ledger. | folder `0700`, files `0600` |
| `$XDG_STATE_HOME/open-trestle/repositories/NAME-XXXXXXXXXXXXXXXX/`, default `~/.local/state/open-trestle/repositories/NAME-XXXXXXXXXXXXXXXX/` | The [review state](review-state.md) of one repository, which all its setups and clones share: the tracked findings and their keys. | folder `0700`, files `0600` |
| `$XDG_STATE_HOME/open-trestle/update-check.json`, default `~/.local/state/open-trestle/update-check.json` | The update notice's cache: when it last asked and the newest versions it saw. | `0600` |
| `$XDG_DATA_HOME/open-trestle/updates/`, default `~/.local/share/open-trestle/updates/` | A development build handed over for `trestle update`. | folder `0700`, files `0600` or stricter, regular files owned by you |
| `$XDG_CACHE_HOME/open-trestle/scan-cache/`, default `~/.cache/open-trestle/scan-cache/` (Windows: `%USERPROFILE%\.cache\open-trestle\scan-cache`) | The compiled secret scanner (about 110 MB). The first review fills it. The folder is safe to delete, and the next review refills it. | `0700`, owned by you, every folder above it changeable only by you or root |
| `<folder of the trestle program>/../libexec/open-trestle/open-trestle-scan-helper` (`.exe` on Windows) | The secret scan helper. The Linux package installs it at `/usr/local/libexec/open-trestle/open-trestle-scan-helper`. | not writable, owned by you or root (Windows: you or a system account) |
| `$XDG_STATE_HOME/open-trestle/sandbox-grants`, default `~/.local/state/open-trestle/sandbox-grants` | On Windows, the record of folder access granted to the check sandbox. `trestle checks off` takes them back. See [repository checks](repository-checks.md#what-the-sandbox-allows). | |
| `/usr/local/share/open-trestle/distribution/receipt.json` | The package receipt that marks the packaged install. | written by the package |
| `$XDG_DATA_HOME/open-trestle/<version>/` and `current`, default `~/.local/share/open-trestle/` (Windows: `%LOCALAPPDATA%\Programs\OpenTrestle\<version>\`) | An install made by the [install scripts](install.md#install-with-one-command), with `install.log` beside it. On Linux, `~/.local/bin/trestle` and `trestled` link to `current`. | not writable by others (Windows: your account and the system's own accounts only) |

On Windows, the credential, ChatGPT sign-in, setup, usage and scan-cache folders and files have
an access control list instead of these modes, which gives access only to your
account and the system's own accounts. See
[platforms](platforms.md#protected-files-on-windows).

The setup folder holds:

| File | Meaning |
| --- | --- |
| `bootstrap.json` | The saved setup answers. |
| `routes.json`, `policy-template.json`, `policy.json` | The protected route inventory, the runtime policy template and the bound runtime policy. |
| `review-intent.json` | The saved review command. |
| `runs/setup/plan.json` and its `.lock`, `.receipts` and `.next` companions | The setup plan and its check receipts. |
| `last-review.json` | The time, status, finding count and two commits of the last review, for `trestle status`. |
| `token-ratios.json` | For each route, the input tokens it reported and the bytes that were sent, so a review estimates its first request from them. It holds route IDs and two counts per route, no source, prompt or key. |
| `reviews/` | The review history: one file for each of the 50 newest reviews that `trestle review` ran. Each holds the review as you read it: its status, the reviewed branch's name, the confirmed findings with their titles, claims, fixes and locations, the test regressions, any kept model-written test, the cost, and the [reviewer note](local-model-review.md#the-reviewer-note) as you typed it, with the model route that proposed each finding and the IDs of the sources its verdict cites. It holds no source, prompt, model reply or key. Beside a review's file, `ID.discussion.json` keeps the [discussions](local-model-review.md#discussing-a-finding) of its findings: each message as you typed it, the checker's answer and verdict, the time and the cost. `.discussion.lock` runs the turns one at a time and keeps pruning away from a review that a turn is about; a turn prunes when it ends. A review that is dropped takes its discussions with it. |
| `checks.json` | Whether reviews may run the [repository checks](repository-checks.md), and when that was answered. |
| `NEXT-STEPS.txt` | The commands to run next. It never holds a key. |
| `index/` | The [repository index](repository-index.md): its private segment and snapshot files and, on Linux, the compiled grammar modules. |

The usage folder holds `limit-<64 hex>.json`, one per limited key and provider,
and `ledger-YYYY-MM.jsonl`, one per UTC month. A ledger line is one review run
through keyed routes, with its estimated cost, or one run through ChatGPT plan
routes, with the tokens it reported (`input_tokens`, `output_tokens` and,
when reported, `reasoning_tokens`) and no cost. A run that used both writes one
line of each. None of these files holds a key, token, source, prompt or reply.

Open Trestle refuses a path that is a symbolic link, that you do not own, or
that has broader permissions than listed, and it names the reason. See
[troubleshooting](troubleshooting.md#a-folder-is-refused-as-not-private), and
see [platforms](platforms.md) for the systems where these checks work.
