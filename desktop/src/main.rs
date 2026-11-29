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
mod trestle;

use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex, MutexGuard, mpsc};
use std::thread::JoinHandle;

use serde::Serialize;
use tauri::menu::{MenuBuilder, MenuItemBuilder, SubmenuBuilder};
use tauri::webview::NewWindowResponse;
use tauri::{
    AppHandle, Manager, RunEvent, State, Url, WebviewUrl, WebviewWindow, WebviewWindowBuilder,
    WindowEvent,
};

use trestle::{Failure, Server};

const WINDOW: &str = "main";
const RELOAD: &str = "reload";
const SWITCH: &str = "switch";
const QUIT: &str = "quit";

#[cfg(windows)]
const INSTALL: &str = "irm https://georgejieh.dev/open-trestle/install.ps1 | iex";
#[cfg(not(windows))]
const INSTALL: &str = "curl -fsSL https://georgejieh.dev/open-trestle/install.sh | bash";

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
    notice: Option<Problem>,
}

struct Desktop {
    /// The bundled page.
    picker: Url,
    /// The page the window may show: the bundled page, or the address of
    /// the running `trestle ui`. The navigation handler reads it.
    allowed: Arc<Mutex<Url>>,
    session: Mutex<Session>,
    /// The threads that stop a `trestle ui`.
    stopping: Mutex<Vec<JoinHandle<()>>>,
}

#[derive(Default)]
struct Session {
    /// Counts starts and switches, so the result of an older start is dropped.
    generation: u64,
    starting: bool,
    server: Option<Server>,
    /// The error output of a `trestle ui` that stopped before it was shown.
    ended: Option<String>,
    /// Shown on the bundled page the next time it loads.
    notice: Option<Problem>,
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

/// Reports whether the window may load url while allowed is the page it
/// shows. The `trestle ui` page drops its key from the address once it has
/// read it, so a load of that origin without a fragment is a reload that
/// would lose the key; Reload in the menu loads the address with the key again.
fn may_load(allowed: &Url, url: &Url) -> bool {
    same_origin(allowed, url) && (allowed.fragment().is_none() || url.fragment().is_some())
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
        notice: lock(&desktop.session).notice.take(),
    }
}

#[tauri::command]
async fn pick_folder(app: AppHandle, window: WebviewWindow) -> Result<(), Problem> {
    match picker::choose_folder(window).await {
        Some(folder) => open(app, folder).await,
        None => Ok(()),
    }
}

#[tauri::command]
async fn open_recent(app: AppHandle, path: String) -> Result<(), Problem> {
    if !load_recent(&app).contains(&path) {
        return Err(Problem::new(
            "That folder is not in the recent list",
            "",
            "Use Choose a repository to open it.",
            "",
        ));
    }
    open(app, PathBuf::from(path)).await
}

async fn open(app: AppHandle, folder: PathBuf) -> Result<(), Problem> {
    let generation = {
        let desktop = app.state::<Desktop>();
        let mut session = lock(&desktop.session);
        if session.starting {
            return Err(Problem::new(
                "trestle ui is already starting",
                "",
                "Wait for it to finish.",
                "",
            ));
        }
        session.starting = true;
        session.ended = None;
        session.generation += 1;
        session.generation
    };
    let result = start(&app, &folder, generation).await;
    lock(&app.state::<Desktop>().session).starting = false;
    result
}

async fn start(app: &AppHandle, folder: &Path, generation: u64) -> Result<(), Problem> {
    let path = folder.display().to_string();
    let shown = place(app, &path);
    if !folder.is_dir() {
        update_recent(app, |list| recent::without(list, &path));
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
    let Some(program) = trestle::find() else {
        return Err(Problem::new(
            "The trestle command was not found",
            "",
            "The app looked on your PATH and where the install script puts it. Install Open Trestle in a terminal, then choose the repository again:",
            INSTALL,
        ));
    };
    let handle = app.clone();
    let folder = folder.to_path_buf();
    let started = tauri::async_runtime::spawn_blocking(move || {
        run_server(&handle, &program, &folder, generation)
    })
    .await
    .map_err(|error| {
        Problem::new("trestle ui could not be started", error.to_string(), "", "")
    })??;
    let (server, address) = started;

    let desktop = app.state::<Desktop>();
    let mut session = lock(&desktop.session);
    if session.generation != generation {
        // The window was switched back to the bundled page meanwhile.
        stop(app, server);
        return Ok(());
    }
    if let Some(error) = session.ended.take() {
        drop(session);
        stop(app, server);
        return Err(ended_problem(error));
    }
    session.server = Some(server);
    // Shown before the lock is released, so a stop right now shows the
    // bundled page after it and not before.
    show(app, &address);
    drop(session);
    update_recent(app, |list| recent::with(list, &path));
    Ok(())
}

/// Starts `trestle ui` and waits for its address. Run it off the main thread.
fn run_server(
    app: &AppHandle,
    program: &Path,
    folder: &Path,
    generation: u64,
) -> Result<(Server, Url), Problem> {
    let not_started = |error: String| {
        Problem::new(
            "trestle could not be started",
            error,
            "Check that this program runs in a terminal:",
            program.display().to_string(),
        )
    };
    // On Linux the child is stopped when the thread that started it ends,
    // so it is started on the main thread, which lives as long as the app.
    let (sender, receiver) = mpsc::channel();
    let (spawn_program, spawn_folder) = (program.to_path_buf(), folder.to_path_buf());
    app.run_on_main_thread(move || {
        let _ = sender.send(Server::spawn(&spawn_program, &spawn_folder));
    })
    .map_err(|error| not_started(error.to_string()))?;
    let (server, stdout, stderr) = receiver
        .recv()
        .map_err(|error| not_started(error.to_string()))?
        .map_err(|error| not_started(error.to_string()))?;
    let handle = app.clone();
    server.address(stdout, stderr, move |error| stopped(&handle, generation, error)).map_err(|failure| match failure {
        Failure::Exited(error) => Problem::new(
            "trestle ui stopped before it was ready",
            error,
            "To see more, run this in a terminal in that folder:",
            "trestle ui",
        ),
        Failure::NoAddress => Problem::new(
            "trestle ui did not print its address",
            "",
            "The app needs a trestle with the ui command. Install the newest release in a terminal:",
            INSTALL,
        ),
    })
}

fn ended_problem(error: String) -> Problem {
    Problem::new(
        "trestle ui stopped",
        error,
        "Choose the repository to start it again.",
        "",
    )
}

/// Called when a `trestle ui` whose address was read stops on its own.
fn stopped(app: &AppHandle, generation: u64, error: String) {
    let desktop = app.state::<Desktop>();
    let mut session = lock(&desktop.session);
    if session.generation != generation {
        return;
    }
    let Some(server) = session.server.take() else {
        session.ended = Some(error);
        return;
    };
    session.notice = Some(ended_problem(error));
    drop(session);
    show(app, &desktop.picker);
    server.stop();
}

/// Takes the running server, if any, and drops any start in progress.
fn take_server(app: &AppHandle) -> Option<Server> {
    let desktop = app.state::<Desktop>();
    let mut session = lock(&desktop.session);
    session.generation += 1;
    session.server.take()
}

/// Stops server on its own thread. The app waits for it before it ends.
fn stop(app: &AppHandle, server: Server) {
    let thread = std::thread::spawn(move || server.stop());
    lock(&app.state::<Desktop>().stopping).push(thread);
}

fn on_menu(app: &AppHandle, id: &str) {
    match id {
        RELOAD => {
            let mut page = lock(&app.state::<Desktop>().allowed).clone();
            // The page shows its address without the key, so loading the
            // address with the key would only change the fragment. A query,
            // which `trestle ui` ignores, makes it a new load.
            if page.fragment().is_some() {
                page.set_query(Some("reload"));
            }
            show(app, &page);
        }
        SWITCH => {
            let server = take_server(app);
            show(app, &app.state::<Desktop>().picker);
            if let Some(server) = server {
                stop(app, server);
            }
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
            Ok(())
        })
        .on_menu_event(|app, event| on_menu(app, event.id().as_ref()))
        .on_window_event(|window, event| {
            if let WindowEvent::Destroyed = event
                && let Some(server) = take_server(window.app_handle())
            {
                stop(window.app_handle(), server);
            }
        })
        .build(tauri::generate_context!())
        .expect("the app could not start");
    app.run(|app, event| {
        if let RunEvent::Exit = event {
            if let Some(server) = take_server(app) {
                stop(app, server);
            }
            let stopping = std::mem::take(&mut *lock(&app.state::<Desktop>().stopping));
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
        assert!(may_load(&address, &page("http://127.0.0.1:41234/#main")));
        assert!(
            !may_load(&address, &page("http://127.0.0.1:41234/")),
            "a reload would lose the key"
        );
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
}
