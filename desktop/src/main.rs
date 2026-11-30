// No console window on Windows for the release build.
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

//! The Open Trestle desktop app: a window around the web UI of `trestle ui`.
//!
//! The window starts on a bundled page that lists the recent repositories.
//! For the one you choose, the app starts `trestle ui` there and shows its
//! page. That page gets no access to the app, and the window shows nothing
//! but the bundled page and the address of the running `trestle ui`.

mod picker;
mod recent;
mod session;
#[cfg(windows)]
mod shortcuts;
mod trestle;

use std::io;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex, MutexGuard, mpsc};
use std::thread::JoinHandle;
use std::time::Duration;

use serde::Serialize;
use tauri::menu::{MenuBuilder, MenuItemBuilder, SubmenuBuilder};
use tauri::webview::NewWindowResponse;
use tauri::{
    AppHandle, Manager, RunEvent, State, Url, WebviewUrl, WebviewWindow, WebviewWindowBuilder,
    WindowEvent,
};

use session::{Ready, Session};
use trestle::{EXIT_WAIT, Failure, Output, READY_WAIT, STOP_WAIT, Server};

const WINDOW: &str = "main";
const RELOAD: &str = "reload";
const SWITCH: &str = "switch";
const QUIT: &str = "quit";
/// Makes a load of the address the page already has a new load. `trestle ui`
/// ignores it.
const RELOAD_QUERY: &str = "reload";

#[cfg(windows)]
const INSTALL: &str = "irm https://georgejieh.dev/open-trestle/install.ps1 | iex";
#[cfg(not(windows))]
const INSTALL: &str = "curl -fsSL https://georgejieh.dev/open-trestle/install.sh | bash";

const NEEDS: &str = "The app needs a trestle whose ui command has --stop-on-eof. Install the newest release in a terminal, then choose the repository again:";

/// The first WebView2 with a private mode. An older one ignores the request
/// for it.
#[cfg(any(windows, test))]
const WEBVIEW2: [u32; 4] = [101, 0, 1210, 39];

/// Something that went wrong, with the next step, as the bundled page shows it.
#[derive(Clone, Serialize)]
struct Problem {
    title: String,
    detail: String,
    next: String,
    command: String,
}

impl Problem {
    fn new(
        title: impl Into<String>,
        detail: impl Into<String>,
        next: impl Into<String>,
        command: impl Into<String>,
    ) -> Self {
        Problem {
            title: title.into(),
            detail: detail.into(),
            next: next.into(),
            command: command.into(),
        }
    }
}

/// A recent repository as the bundled page lists it.
#[derive(Serialize)]
struct Entry {
    path: String,
    name: String,
    /// The path with the home folder as ~.
    place: String,
}

#[derive(Serialize)]
struct Recent {
    recent: Vec<Entry>,
    /// The page sends it when it asks to open a repository.
    visit: u64,
    notice: Option<Problem>,
}

struct Desktop {
    /// The bundled page.
    picker: Url,
    /// The page the window may show: the bundled page, or the address of
    /// the running `trestle ui`. The navigation handler reads it.
    allowed: Arc<Mutex<Url>>,
    /// Held while the page the window shows changes with it.
    session: Mutex<Session<Server>>,
    /// The threads that stop a `trestle ui`.
    stopping: Mutex<Vec<JoinHandle<()>>>,
}

fn lock<T>(mutex: &Mutex<T>) -> MutexGuard<'_, T> {
    mutex
        .lock()
        .unwrap_or_else(|poisoned| poisoned.into_inner())
}

fn same_origin(a: &Url, b: &Url) -> bool {
    a.scheme() == b.scheme()
        && a.host_str() == b.host_str()
        && a.port_or_known_default() == b.port_or_known_default()
}

/// Reports whether the window may load url while allowed is the page it shows.
/// The `trestle ui` page drops its key from the address once it has read it,
/// so loading the address it then has, as the web view's own reload does,
/// would lose the key.
fn may_load(allowed: &Url, url: &Url) -> bool {
    if allowed.fragment().is_none() {
        return same_origin(allowed, url);
    }
    let without_reload = |url: &Url| {
        let mut url = url.clone();
        if url.query() == Some(RELOAD_QUERY) {
            url.set_query(None);
        }
        url
    };
    without_reload(allowed) == without_reload(url)
}

#[cfg(any(windows, test))]
fn has_private_mode(version: &str) -> bool {
    // A preview runtime has its channel after the numbers.
    let numbers = version.split(' ').next().unwrap_or_default();
    numbers
        .split('.')
        .map(|number| number.parse().ok())
        .collect::<Option<Vec<u32>>>()
        .is_some_and(|numbers| numbers.as_slice() >= WEBVIEW2.as_slice())
}

/// The recent list and the bundled page hold paths as text.
fn path_text(folder: &Path) -> Result<&str, Problem> {
    folder.to_str().ok_or_else(|| {
        Problem::new(
            format!("{} cannot be opened", folder.display()),
            "",
            "Its path has characters that are not valid Unicode. Rename that folder, then choose it again.",
            "",
        )
    })
}

/// Where Tauri serves the bundled page.
fn picker_url() -> Url {
    let page = if cfg!(windows) {
        "http://tauri.localhost/index.html"
    } else {
        "tauri://localhost/index.html"
    };
    Url::parse(page).expect("the bundled page has a valid address")
}

fn config_folder(app: &AppHandle) -> Option<PathBuf> {
    app.path().app_config_dir().ok()
}

fn load_recent(app: &AppHandle) -> Vec<String> {
    config_folder(app)
        .map(|folder| recent::load(&folder))
        .unwrap_or_default()
}

/// Updates the recent list. It is a convenience, so a failure to save it is
/// not reported.
fn update_recent(app: &AppHandle, change: impl FnOnce(&[String]) -> Vec<String>) {
    if let Some(folder) = config_folder(app) {
        let _ = recent::save(&folder, &change(&recent::load(&folder)));
    }
}

/// The path as people read it.
fn place(app: &AppHandle, path: &str) -> String {
    match app.path().home_dir() {
        Ok(home) => recent::place(path, &home),
        Err(_) => path.to_owned(),
    }
}

/// Shows url in the window after making it the one page the window may show.
fn show(app: &AppHandle, url: &Url) {
    *lock(&app.state::<Desktop>().allowed) = url.clone();
    if let Some(window) = app.get_webview_window(WINDOW) {
        let _ = window.navigate(url.clone());
    }
}

/// Lists the recent repositories, without forget from now on.
#[tauri::command]
fn list_recent(app: AppHandle, desktop: State<'_, Desktop>, forget: Option<String>) -> Recent {
    let (visit, notice) = {
        let mut session = lock(&desktop.session);
        let notice = if forget.is_none() {
            session.loaded()
        } else {
            None
        };
        (session.visit(), notice)
    };
    if let Some(path) = forget {
        update_recent(&app, |list| recent::without(list, &path));
    }
    Recent {
        recent: load_recent(&app)
            .into_iter()
            .map(|path| Entry {
                name: recent::name(&path),
                place: place(&app, &path),
                path,
            })
            .collect(),
        visit,
        notice,
    }
}

#[tauri::command]
async fn pick_folder(app: AppHandle, window: WebviewWindow, visit: u64) -> Result<(), Problem> {
    if !lock(&app.state::<Desktop>().session).may_begin(visit) {
        return Err(already_starting());
    }
    match picker::choose_folder(window).await {
        Some(folder) => open(app, folder, visit).await,
        None => Ok(()),
    }
}

#[tauri::command]
async fn open_recent(app: AppHandle, path: String, visit: u64) -> Result<(), Problem> {
    if !load_recent(&app).contains(&path) {
        return Err(Problem::new(
            "That folder is not in the recent list",
            "",
            "Use Choose a repository to open it.",
            "",
        ));
    }
    open(app, PathBuf::from(path), visit).await
}

fn already_starting() -> Problem {
    Problem::new(
        "trestle ui is already starting",
        "",
        "Wait for it to finish.",
        "",
    )
}

async fn open(app: AppHandle, folder: PathBuf, visit: u64) -> Result<(), Problem> {
    let desktop = app.state::<Desktop>();
    let Some(id) = lock(&desktop.session).begin(visit) else {
        return Err(already_starting());
    };
    let Err(problem) = start(&app, &folder, id).await else {
        return Ok(());
    };
    let mut session = lock(&desktop.session);
    let Some(failed) = session.failed(id, problem.clone()) else {
        return Ok(());
    };
    if let Some(server) = failed.child {
        stop(&app, server, Duration::ZERO);
    }
    if failed.reload {
        show(&app, &desktop.picker);
    }
    Err(problem)
}

async fn start(app: &AppHandle, folder: &Path, id: u64) -> Result<(), Problem> {
    let path = path_text(folder)?;
    let shown = place(app, path);
    if !folder.is_dir() {
        update_recent(app, |list| recent::without(list, path));
        return Err(Problem::new(
            format!("{shown} is no longer there"),
            "",
            "Choose the repository where it is now.",
            "",
        ));
    }
    if !trestle::is_repository(folder) {
        return Err(Problem::new(
            format!("{shown} is not in a Git repository"),
            "",
            "Choose the folder of a Git checkout, or make this folder one in a terminal:",
            "git init",
        ));
    }
    #[cfg(windows)]
    if !tauri::webview_version().is_ok_and(|version| has_private_mode(&version)) {
        return Err(Problem::new(
            "The Microsoft Edge WebView2 Runtime is too old",
            "",
            format!(
                "The app needs version {} or newer, which has a private mode. Update it in a terminal, then start the app again:",
                WEBVIEW2.map(|number| number.to_string()).join(".")
            ),
            "winget install Microsoft.EdgeWebView2Runtime",
        ));
    }
    let Some(program) = trestle::find() else {
        return Err(Problem::new(
            "The trestle command was not found",
            "",
            "The app looked on your PATH and where the install script puts it. Install Open Trestle in a terminal, then choose the repository again:",
            INSTALL,
        ));
    };
    let handle = app.clone();
    let in_folder = folder.to_path_buf();
    let address =
        tauri::async_runtime::spawn_blocking(move || run_server(&handle, &program, &in_folder, id))
            .await
            .map_err(|error| {
                Problem::new("trestle ui could not be started", error.to_string(), "", "")
            })??;
    let Some(address) = address else {
        return Ok(());
    };

    let desktop = app.state::<Desktop>();
    let mut session = lock(&desktop.session);
    let replaced = match session.ready(id) {
        Ready::Dropped => return Ok(()),
        Ready::Ended(problem) => return Err(problem),
        Ready::Shown(replaced) => replaced,
    };
    show(app, &address);
    if let Some(server) = replaced {
        stop(app, server, STOP_WAIT);
    }
    drop(session);
    update_recent(app, |list| recent::with(list, path));
    Ok(())
}

/// Starts `trestle ui` and waits for its address. Run it off the main thread.
/// None means the start was dropped meanwhile.
fn run_server(
    app: &AppHandle,
    program: &Path,
    folder: &Path,
    id: u64,
) -> Result<Option<Url>, Problem> {
    let output = spawn(app, program, folder, id).map_err(|error| {
        Problem::new(
            "trestle could not be started",
            error.to_string(),
            "Check that this program runs in a terminal:",
            program.display().to_string(),
        )
    })?;
    let Some(output) = output else {
        return Ok(None);
    };
    let handle = app.clone();
    match output.address(READY_WAIT, move |error| exited(&handle, id, error)) {
        Ok(address) => Ok(Some(address)),
        Err(Failure::NoAddress) => Err(Problem::new(
            "trestle ui did not print its address",
            "",
            NEEDS,
            INSTALL,
        )),
        Err(Failure::Exited(error)) => {
            let code = lock(&app.state::<Desktop>().session)
                .take_child(id)
                .map(|server| stop(app, server, EXIT_WAIT));
            match code {
                Some(code) => Err(early_exit(code.recv().ok().flatten(), error)),
                None => Ok(None),
            }
        }
    }
}

/// On Linux the child is stopped when the thread that started it ends, so it
/// is started on the main thread, which lives as long as the app.
fn spawn(app: &AppHandle, program: &Path, folder: &Path, id: u64) -> io::Result<Option<Output>> {
    let (sender, receiver) = mpsc::channel();
    let (handle, program, folder) = (app.clone(), program.to_path_buf(), folder.to_path_buf());
    app.run_on_main_thread(move || {
        let spawned =
            lock(&handle.state::<Desktop>().session).spawn(id, || Server::spawn(&program, &folder));
        let _ = sender.send(spawned);
    })
    .map_err(io::Error::other)?;
    receiver.recv().map_err(io::Error::other)?
}

/// The problem of a trestle that exited before it printed its address.
fn early_exit(code: Option<i32>, error: String) -> Problem {
    if code == Some(trestle::USAGE) {
        return Problem::new("This trestle is too old", error, NEEDS, INSTALL);
    }
    Problem::new(
        "trestle ui stopped before it was ready",
        error,
        "To see more, run this in a terminal in that folder:",
        "trestle ui",
    )
}

/// Called when a `trestle ui` whose address was read stops.
fn exited(app: &AppHandle, id: u64, error: String) {
    let problem = Problem::new(
        "trestle ui stopped",
        error,
        "Choose the repository to start it again.",
        "",
    );
    let desktop = app.state::<Desktop>();
    let mut session = lock(&desktop.session);
    if let Some(server) = session.exited(id, problem) {
        show(app, &desktop.picker);
        stop(app, server, STOP_WAIT);
    }
}

/// Drops the start in progress and stops the running server.
fn leave(app: &AppHandle, session: &mut Session<Server>) {
    let dropped = session.leave();
    if let Some(server) = dropped.starting {
        stop(app, server, Duration::ZERO);
    }
    if let Some(server) = dropped.shown {
        stop(app, server, STOP_WAIT);
    }
}

/// Stops server on its own thread, which the app waits for before it ends, so
/// call it before the session is unlocked. The exit code is sent.
fn stop(app: &AppHandle, server: Server, wait: Duration) -> mpsc::Receiver<Option<i32>> {
    let (sender, receiver) = mpsc::channel();
    let thread = std::thread::spawn(move || {
        let _ = sender.send(server.stop(wait));
    });
    lock(&app.state::<Desktop>().stopping).push(thread);
    receiver
}

fn on_menu(app: &AppHandle, id: &str) {
    let desktop = app.state::<Desktop>();
    match id {
        RELOAD => {
            let _session = lock(&desktop.session);
            let mut page = lock(&desktop.allowed).clone();
            // The page shows its address without the key, so loading the
            // address with the key would only change the fragment.
            if page.fragment().is_some() {
                page.set_query(Some(RELOAD_QUERY));
            }
            show(app, &page);
        }
        SWITCH => {
            let mut session = lock(&desktop.session);
            show(app, &desktop.picker);
            leave(app, &mut session);
        }
        // Closed first, so it is gone while a `trestle ui` stops.
        QUIT => match app.get_webview_window(WINDOW) {
            Some(window) => {
                let _ = window.close();
            }
            None => app.exit(0),
        },
        _ => {}
    }
}

fn main() {
    let picker = picker_url();
    let allowed = Arc::new(Mutex::new(picker.clone()));
    let navigation = Arc::clone(&allowed);
    let app = tauri::Builder::default()
        .manage(Desktop {
            picker,
            allowed,
            session: Mutex::default(),
            stopping: Mutex::default(),
        })
        .invoke_handler(tauri::generate_handler![
            list_recent,
            pick_folder,
            open_recent
        ])
        .setup(move |app| {
            let reload = MenuItemBuilder::with_id(RELOAD, "Reload")
                .accelerator("CmdOrCtrl+R")
                .build(app)?;
            let switch = MenuItemBuilder::with_id(SWITCH, "Switch repository")
                .accelerator("CmdOrCtrl+O")
                .build(app)?;
            let quit = MenuItemBuilder::with_id(QUIT, "Quit")
                .accelerator("CmdOrCtrl+Q")
                .build(app)?;
            let file = SubmenuBuilder::new(app, "File")
                .item(&reload)
                .item(&switch)
                .separator()
                .item(&quit)
                .build()?;
            let menu = MenuBuilder::new(app).item(&file).build()?;
            let window =
                WebviewWindowBuilder::new(app, WINDOW, WebviewUrl::App("index.html".into()))
                    .title("Open Trestle")
                    .inner_size(1200.0, 800.0)
                    .min_inner_size(480.0, 360.0)
                    .menu(menu)
                    // Nothing the pages store, such as history, is written to disk.
                    .incognito(true)
                    .on_navigation(move |url| may_load(&lock(&navigation), url))
                    .on_new_window(|_, _| NewWindowResponse::Deny)
                    .build()?;
            #[cfg(windows)]
            shortcuts::handle(&window, on_menu)?;
            #[cfg(not(windows))]
            drop(window);
            Ok(())
        })
        .on_menu_event(|app, event| on_menu(app, event.id().as_ref()))
        .on_window_event(|window, event| {
            if let WindowEvent::Destroyed = event {
                let app = window.app_handle();
                leave(app, &mut lock(&app.state::<Desktop>().session));
            }
        })
        .build(tauri::generate_context!())
        .expect("the app could not start");
    app.run(|app, event| {
        if let RunEvent::Exit = event {
            let desktop = app.state::<Desktop>();
            leave(app, &mut lock(&desktop.session));
            let stopping = std::mem::take(&mut *lock(&desktop.stopping));
            for thread in stopping {
                let _ = thread.join();
            }
        }
    });
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_window_loads_only_the_allowed_page() {
        let picker = picker_url();
        let address = Url::parse("http://127.0.0.1:41234/#token=abc").unwrap();
        let page = |text: &str| Url::parse(text).unwrap();

        assert!(may_load(&picker, &picker));
        assert!(!may_load(&picker, &address));

        assert!(may_load(&address, &address));
        let mut reloaded = address.clone();
        reloaded.set_query(Some(RELOAD_QUERY));
        assert!(may_load(&address, &reloaded));
        assert!(may_load(&reloaded, &reloaded));
        assert!(may_load(&reloaded, &address));
        for other in [
            "http://127.0.0.1:41234/",
            "http://127.0.0.1:41234/?reload",
            "http://127.0.0.1:41234/#main",
            "http://127.0.0.1:41234/#token=abd",
            "http://127.0.0.1:41234/?other#token=abc",
            "http://127.0.0.1:41234/other#token=abc",
            "http://someone@127.0.0.1:41234/#token=abc",
        ] {
            assert!(!may_load(&address, &page(other)), "{other}");
            assert!(!may_load(&reloaded, &page(other)), "{other}");
        }
        assert!(!may_load(&address, &picker));
        for other in [
            "http://127.0.0.1:41235/#token=abc",
            "http://localhost:41234/#token=abc",
            "https://127.0.0.1:41234/#token=abc",
            "https://example.com/#x",
            "about:blank",
            "data:text/html,hi",
        ] {
            assert!(!may_load(&address, &page(other)), "{other}");
            assert!(!may_load(&picker, &page(other)), "{other}");
        }
    }

    #[test]
    fn private_mode_needs_a_new_enough_webview2() {
        for version in [
            "101.0.1210.39",
            "101.0.1210.40",
            "130.0.2849.80",
            "102.0.1.0 beta",
        ] {
            assert!(has_private_mode(version), "{version}");
        }
        for version in ["101.0.1210.38", "99.0.9999.99", "101", "", "unknown"] {
            assert!(!has_private_mode(version), "{version}");
        }
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn a_path_that_is_not_unicode_is_refused() {
        use std::ffi::OsStr;
        use std::os::unix::ffi::OsStrExt;
        let folder = Path::new(OsStr::from_bytes(b"/src/caf\xe9"));
        let problem = path_text(folder).expect_err("the path is refused");
        assert_eq!(problem.title, "/src/caf\u{fffd} cannot be opened");
        assert!(path_text(Path::new("/src/caf\u{e9}")).is_ok());
    }

    #[test]
    fn a_trestle_that_exits_with_its_usage_is_too_old() {
        let problem = early_exit(Some(2), "usage".to_owned());
        assert_eq!(problem.title, "This trestle is too old");
        assert_eq!(
            (problem.next.as_str(), problem.command.as_str()),
            (NEEDS, INSTALL)
        );
        for code in [None, Some(1)] {
            assert_eq!(early_exit(code, String::new()).command, "trestle ui");
        }
    }
}
