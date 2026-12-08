# API keys

A remote provider (OpenRouter, Ollama Cloud or OpenCode Go) needs an API key.
This page explains where Da Yu looks for the key, how to save, list and
remove keys, and how it keeps them private.

A setup on your ChatGPT plan needs no API key. Its sign-in is described in
[the ChatGPT sign-in](#the-chatgpt-sign-in) below.

Setups and policies name only the key's variable, such as
`DA_YU_PROVIDER_OPENROUTER`, and never the key itself. Da Yu looks
for the key for that variable in this order:

1. the environment variable, when it is set in the shell that runs the review;
2. the key saved in the credential store by `yu init`, the setup of the
   [web UI](web-ui.md#setup) or `yu keys set`;
3. a key typed into the current `yu init` run, until it is saved with the
   setup (or for that run only, if it cannot be saved). `yu ui` uses a key
   typed there only if it cannot be saved, and until it stops.

Model reviews, the setup checks, `yu usage`, `yu review` and the home
screen all use this order. The `wenming` daemon still reads keys from its own
environment only.

## Typing the key in `yu init`

When the variable has no key yet and standard input is an interactive terminal,
the wizard asks for the key right after you choose the models:

```text
  API key: DA_YU_PROVIDER_OPENROUTER has no key in
  this shell or in ~/.config/da-yu/credentials. Paste
  the key from your OpenRouter account. Each character shows
  as *; afterwards only its length and last four characters
  are shown. It is saved there with the setup, and Da
  Yu never logs it or puts it in a model request. Press
  Enter on an empty line to skip.
  API key for OpenRouter: …********************************
    Received ********9f2c (73 characters).
  ✓ OpenRouter accepted the key (one GET /api/v1/key, which
    costs nothing and sends no source).
  It will be saved in ~/.config/da-yu/credentials
  (owner-only, mode 0600) once the setup is saved.
```

Once the setup is saved, the wizard saves the key and prints how to change or
remove it:

```text
  ✓ Saved the key for DA_YU_PROVIDER_OPENROUTER in
  ~/.config/da-yu/credentials (owner-only, mode 0600).
  To change it or remove it:
    yu keys set DA_YU_PROVIDER_OPENROUTER
    yu keys remove DA_YU_PROVIDER_OPENROUTER
```

How the prompt behaves:

- Your typing is never shown. Where the wizard shows menus, the terminal reads
  single keys while you type (termios on Linux, the console mode on Windows).
  Each character you type or paste shows as one `*`, Backspace and Ctrl-U
  erase, Esc goes back and Ctrl-C stops, and a long key scrolls within the
  line. On other terminals, echo is turned off and the prompt reads
  `API key for OpenRouter (hidden):`. Either way, the terminal is restored
  before anything else is printed, including when you press Ctrl-C or Ctrl-D.
  If the terminal cannot be changed, no key is read. Only Linux has been
  tested, and the Windows code is untested (see [platforms](platforms.md)).
- After you press Enter, the wizard shows only the key's length and last four
  characters, and it asks again if you pasted the same text twice.
- Without a terminal, the wizard does not ask. With `--no-input`, or when
  standard input is a pipe or a file, it does not prompt for a key, and the
  setup check says how to add one.
- The key is checked where the provider allows it. For OpenRouter, the wizard
  checks the key with one `GET https://openrouter.ai/api/v1/key`, the same free
  read that [spending limits](spending-limits.md#seeing-the-state) use. If
  OpenRouter refuses the key (HTTP 401 or 403), the wizard does not keep it,
  and you can paste it again or press Enter to skip. If the check cannot run
  (no network, or another status), the wizard keeps the key as typed, and the
  first review shows whether it works. Ollama Cloud and OpenCode Go have no
  call that checks a key for free, so the wizard does not check their keys and
  says so.
- The key is saved without a question, but only once the setup itself is
  saved. If you do not confirm the setup, or you stop early, nothing is
  written. To keep a key out of the store, skip it here and export it in your
  shell instead (`read -rs NAME && export NAME` does that without showing it),
  or remove it later with `yu keys remove NAME`.

If you run `yu init` again in a configured repository and the setup's key
is missing, it asks in the same way and saves the key at once.

## `yu keys`

```sh
yu keys                                          # or: yu keys list
yu keys set DA_YU_PROVIDER_OPENROUTER     # type the key (hidden), check it, save it
yu keys remove DA_YU_PROVIDER_OPENROUTER  # delete the saved key
```

`list` shows three groups of variables: every saved key, every
`DA_YU_PROVIDER_` variable set in this shell, and the variables that this
repository's setup names. For each one it says where the key comes from and, for
a key of 24 characters or more, shows its last four characters:

```text
API keys (the environment first, then the keys saved in ~/.config/da-yu/credentials):
  DA_YU_PROVIDER_OLLAMA_CLOUD  from the environment; a saved key exists too, and the environment wins · ends in …9f2c
  DA_YU_PROVIDER_OPENROUTER    saved in ~/.config/da-yu/credentials · ends in …a41e
Change one: yu keys set NAME · delete a saved one: yu keys remove NAME
```

That is the text printed without a terminal, for scripts. On a terminal, each
variable is a row with a mark (`✓` when a key is found, `✗` when none is) and
its state beneath, followed by the commands:

```text
API keys
  The environment first, then the keys saved in
  ~/.config/da-yu/credentials.
  ✗ DA_YU_PROVIDER_OPENCODE_GO
    not set
  ✓ DA_YU_PROVIDER_OPENROUTER
    saved · ends in …a41e
  -> yu keys set NAME
  -> yu keys remove NAME
```

`set` saves a new key or replaces a saved one in one step. On a terminal it
asks with hidden input, which shows nothing while you type or paste and then
behaves as the wizard's prompt does. Otherwise it reads one line from a pipe
(`pass show openrouter | yu keys set DA_YU_PROVIDER_OPENROUTER`), so
the key is never an argument. It checks an OpenRouter key as the wizard does,
and saves nothing when OpenRouter refuses the key (exit 4). A key is one line
of printable ASCII without spaces, at most 4096 bytes.

`remove` deletes only the saved file. A variable set in the shell is still
used. The other exit codes are in
[exit codes](exit-codes.md#keys-usage-and-the-terminal-app).

In the [terminal app](terminal-app.md), `k` runs `yu keys`, and a key
row that needs action names the `yu keys set` command to run.

## The ChatGPT sign-in

`yu init` saves the sign-in of "Continue with ChatGPT" in
`$XDG_CONFIG_HOME/da-yu/chatgpt` when `XDG_CONFIG_HOME` is an absolute
path, and otherwise in `~/.config/da-yu/chatgpt` (on Windows, the
`.config` folder of your user profile): beside the credential folder and
protected the same way, with one owner-only file per account. That file keeps
the client ID OpenAI issued at the first sign-in, which belongs to your ChatGPT
account and the workspace you chose, not to this machine: one client ID can
serve several machines. This machine's own identifier is kept apart, in the
`host-id` file. The setup names the account only by its client ID. The access
token is renewed when it is due, one program at a time.

```sh
yu keys                              # also lists each ChatGPT account
yu keys sign-out chatgpt             # sign out the signed-in account
yu keys sign-out chatgpt TAG         # when more than one is signed in
```

`yu keys` lists each account by a short tag that tells accounts apart,
never by its email, whether it is signed in, and whether the sign-in allows
ChatGPT plan usage. The tag also names the account in
`yu init --chatgpt-account TAG`, and `sign-out chatgpt` takes the tag or
the account's email.

```text
ChatGPT sign-in (saved in ~/.config/da-yu/chatgpt):
  ChatGPT account 3f9a61c2  signed in · ChatGPT plan usage allowed
Sign out: yu keys sign-out chatgpt · sign in again: yu init
```

`sign-out chatgpt` asks OpenAI to revoke the sign-in and deletes its tokens on
this machine. It says whether OpenAI confirmed the revocation; when it did not,
the tokens are still deleted here. The account's client ID is kept, so the next
`yu init` signs in to the same registration. To sign in again, run
`yu init`.

## Where keys are stored

The credential store is `$XDG_CONFIG_HOME/da-yu/credentials` when
`XDG_CONFIG_HOME` is an absolute path, and otherwise
`~/.config/da-yu/credentials`.

- The folder is created with mode `0700`. Each key is one file named after its
  variable, with mode `0600`, and holds exactly the key's bytes.
- Da Yu refuses to use a folder or file with broader permissions,
  another owner, or a parent folder that others can write to. It also refuses a
  symbolic link in place of either. `yu keys` and the setup check say why.
- To replace a key, Da Yu writes a new protected temporary file in the
  same folder and renames it, so a reader sees the old key or the new one,
  never part of either. To remove a key, it checks the file first and then
  syncs the folder.

### Threat model

A saved key is a plaintext file protected only by file permissions, like other
command-line credential files such as `~/.netrc`. The permissions keep the key
from other accounts on the machine. They do not protect it from programs that
run as your account, from the administrator, or from backups and disk images
that copy the folder. If that is not acceptable, keep exporting the key from
your own secret manager, because the environment always wins over the store.
An operating system keyring is a possible later backend, but it is not used
now. On Windows, the folder and files have an access control list instead of a
mode, so only your account and the system's own accounts (SYSTEM,
Administrators and TrustedInstaller) can open them (see
[platforms](platforms.md#protected-files-on-windows)).

## What never happens

Da Yu never shows the key, never writes it to scrollback, never passes it
as a command argument, and never writes it to the setup folder, `NEXT-STEPS.txt`,
the usage ledger, a review result, or any log. It sends the key to the provider
only as the `Authorization` bearer credential, and never in a model request body.

The same holds for the ChatGPT tokens, which also never appear in the browser
command: the browser opens a one-time `127.0.0.1` address that redirects to
OpenAI's sign-in page. The setup in `yu ui` signs in the same way, and its
page never receives a token, code or client ID.
