# Desktop app

The desktop app shows the [web UI](web-ui.md) in its own window on Linux and
Windows. You choose a repository, and the app runs `trestle ui` in it and
shows its page. Everything else works as in the web UI: the reviews, their
progress and the findings belong to `trestle ui`, and the window only shows
them.

## Use it

The app opens on a page with a **Choose a repository** button, which opens a
folder picker, and the repositories you opened recently. Choose the top folder
of a Git checkout, or any folder inside one. In the list, the arrow keys move
between repositories, Enter opens one, and Delete or the cross removes it from
the list. If the repository has no setup yet, the web UI shows what is missing;
run `trestle init` in a terminal, then use **Reload**. The app refuses a
folder whose path is not valid Unicode.

The **File** menu has:

- **Reload** (Ctrl+R, on Windows also F5): loads the web UI again. A review that is running keeps
  running.
- **Switch repository** (Ctrl+O): stops `trestle ui`, also while it is
  starting, and goes back to the first page.
- **Quit** (Ctrl+Q).

If something stops the app from showing a repository, the first page says
what happened and what to do next, for example the command that installs
Open Trestle when `trestle` is missing.

The app keeps the paths of the last 10 repositories you opened in `recent.json`
in its config folder: `~/.config/dev.georgejieh.opentrestle` on Linux
(`dev.georgejieh.opentrestle` in `$XDG_CONFIG_HOME` when set) and
`%APPDATA%\dev.georgejieh.opentrestle` on Windows.

## Install

There is no release of the app yet. Build it from source:

1. Install [Rust](https://rustup.rs) 1.90 or newer.
2. On Linux, install the WebKitGTK and build packages. On Debian and Ubuntu:

   ```sh
   sudo apt install build-essential libwebkit2gtk-4.1-dev
   ```

   On Windows, install the Microsoft C++ Build Tools with the "Desktop
   development with C++" workload.
3. Build it in the `desktop` folder of a checkout:

   ```sh
   cd desktop
   cargo build --release --locked
   ```

   The program is `target/release/open-trestle` (`open-trestle.exe` on
   Windows).

To make the Linux `.deb` and AppImage or the Windows installer, install the
Tauri command (`cargo install tauri-cli --version "^2" --locked`) and run
`cargo tauri build` in the same folder.

The app needs `trestle` itself, with `trestle ui --stop-on-eof`. The
`0.1.0-alpha.1` pre-release does not have it, so for now
[build it from source](install.md#build-from-source) too. The app says so when
the `trestle` it finds is too old. To run, the app also needs:

- on Linux, WebKitGTK 4.1 (`libwebkit2gtk-4.1-0` on Debian and Ubuntu);
- on Windows, the Microsoft Edge WebView2 Runtime, which Windows 10 and 11
  normally include, in version 101.0.1210.39 or newer, which has a private
  mode. The installer adds it when it is missing. With an older one, the app
  opens no repository and says how to update it.

## How it finds trestle

The app runs the first of these that exists and, on Linux, is executable:

1. `trestle` in a folder on your `PATH` that is named by its absolute path;
2. where the install scripts put it: on Linux `~/.local/bin/trestle`, then
   `current/bin/trestle` in `~/.local/share/open-trestle`, and on Windows
   `bin\trestle.exe` in the newest version folder in
   `%LOCALAPPDATA%\Programs\OpenTrestle` that has it. The scripts'
   `OPEN_TRESTLE_BIN_DIR`, `OPEN_TRESTLE_INSTALL_ROOT` and `XDG_DATA_HOME` are
   honoured;
3. on Linux, `/usr/local/bin/trestle` from the packaged install.

It starts `trestle ui --no-open --port 0 --stop-on-eof` in the repository and
reads the address from the first line `trestle ui` prints.

## How it is protected

- The window loads only two things: the app's own files, and the page at the
  address that the `trestle ui` it started printed, with the session's key. It
  refuses every other page and address, also on the same port, and every new
  window, and opens nothing in your browser. The web view's own refresh (in its
  context menu) would lose the key, so it is refused too; **Reload** keeps it.
  **Continue with ChatGPT** in the setup is the one thing that uses your
  browser: `trestle ui` itself opens OpenAI's sign-in page there. The
  **Manage usage** link opens nothing in the window; its address is shown
  beside it.
- The `trestle ui` page cannot call the app. Only the app's own page may ask
  it to list the recent repositories (or drop one from the list), open the
  folder picker or open a recent repository, and it can open only a folder you
  picked or one in the recent list.
- The app's own page loads nothing from the network, and its content security
  policy allows only its own scripts and styles.
- The address with the session's key stays in the app's memory. The app does
  not log it or write it to disk, and the window runs in the private mode of
  the system's web view. The web view still creates files of its own: WebKitGTK
  in `~/.local/share/dev.georgejieh.opentrestle` (`dev.georgejieh.opentrestle`
  in `$XDG_DATA_HOME` when set), and WebView2 in
  `%LOCALAPPDATA%\dev.georgejieh.opentrestle`.
- `trestle ui` stops when you switch repository, close the window or quit. That
  cancels a review that is running and the request it has sent. The app waits
  up to 100 seconds for `trestle ui` to record what the request cost, then ends
  it and, on Linux, what is left of its process group. A process that has moved
  to a group of its own is not ended. On Windows, `trestle ui` starts in a job
  object, and everything it started ends with it. If the app ends without
  cleaning up, Linux asks `trestle ui` to stop, and on Windows the job object
  ends everything.
