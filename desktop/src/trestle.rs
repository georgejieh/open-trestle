//! Finds the trestle command, starts `trestle ui` in a repository, reads
//! the address it prints and stops it again with everything it started.
//!
//! The address carries the session's token, so nothing here logs it or
//! writes it anywhere.

use std::ffi::OsString;
use std::io::{self, BufRead, BufReader, Read};
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStderr, ChildStdout, Command, Stdio};
use std::sync::mpsc;
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};

use tauri::Url;

/// What `trestle ui` prints before the address, on its first line.
const READY: &str = "Open Trestle is running at ";
/// How long `trestle ui` may take to print its address.
pub const READY_WAIT: Duration = Duration::from_secs(30);
/// How long `trestle ui` has to finish once its input ends. It cancels the
/// review and waits up to 95 seconds for it to record its cost.
pub const STOP_WAIT: Duration = Duration::from_secs(100);
/// How long a `trestle ui` that closed its output has to exit.
pub const EXIT_WAIT: Duration = Duration::from_secs(2);
/// The exit code of a trestle that does not know the command or a flag.
pub const USAGE: i32 = 2;
/// How much of the end of its error output is kept to show.
const ERROR_TAIL: usize = 4096;

/// Why there is no address.
#[derive(Debug)]
pub enum Failure {
    /// It closed its output first. Holds the end of its error output.
    Exited(String),
    /// It printed something else first, or nothing in time.
    NoAddress,
}

/// A running `trestle ui`.
pub struct Server {
    child: Child,
    #[cfg(windows)]
    job: windows::Job,
}

/// What a `trestle ui` writes.
pub struct Output {
    stdout: ChildStdout,
    stderr: ChildStderr,
}

/// Returns the trestle program: the first one on PATH, then the places the
/// install scripts and the Linux package put it.
pub fn find() -> Option<PathBuf> {
    find_with(&|name| std::env::var_os(name))
}

fn find_with(var: &dyn Fn(&str) -> Option<OsString>) -> Option<PathBuf> {
    candidates(var).into_iter().find(|path| is_program(path))
}

#[cfg(unix)]
fn is_program(path: &Path) -> bool {
    use std::os::unix::fs::PermissionsExt;
    path.metadata()
        .is_ok_and(|file| file.is_file() && file.permissions().mode() & 0o111 != 0)
}

#[cfg(not(unix))]
fn is_program(path: &Path) -> bool {
    path.is_file()
}

fn candidates(var: &dyn Fn(&str) -> Option<OsString>) -> Vec<PathBuf> {
    let name = if cfg!(windows) {
        "trestle.exe"
    } else {
        "trestle"
    };
    let mut list: Vec<PathBuf> = var("PATH")
        .map(|value| {
            std::env::split_paths(&value)
                .filter(|folder| folder.is_absolute())
                .map(|folder| folder.join(name))
                .collect()
        })
        .unwrap_or_default();
    list.extend(install_locations(var, name));
    list
}

fn absolute(value: Option<OsString>) -> Option<PathBuf> {
    value.map(PathBuf::from).filter(|path| path.is_absolute())
}

#[cfg(not(windows))]
fn install_locations(var: &dyn Fn(&str) -> Option<OsString>, name: &str) -> Vec<PathBuf> {
    let home = absolute(var("HOME"));
    let mut list = Vec::new();
    if let Some(bin) = absolute(var("OPEN_TRESTLE_BIN_DIR"))
        .or_else(|| home.as_ref().map(|home| home.join(".local/bin")))
    {
        list.push(bin.join(name));
    }
    let data =
        absolute(var("XDG_DATA_HOME")).or_else(|| home.map(|home| home.join(".local/share")));
    if let Some(root) = absolute(var("OPEN_TRESTLE_INSTALL_ROOT"))
        .or_else(|| data.map(|data| data.join("open-trestle")))
    {
        list.push(root.join("current/bin").join(name));
    }
    list.push(Path::new("/usr/local/bin").join(name));
    list
}

#[cfg(windows)]
fn install_locations(var: &dyn Fn(&str) -> Option<OsString>, name: &str) -> Vec<PathBuf> {
    let root = absolute(var("OPEN_TRESTLE_INSTALL_ROOT")).or_else(|| {
        absolute(var("LOCALAPPDATA")).map(|data| data.join("Programs").join("OpenTrestle"))
    });
    // The install script keeps one folder per version, normally only the newest.
    let mut list: Vec<_> = root
        .and_then(|root| std::fs::read_dir(root).ok())
        .into_iter()
        .flatten()
        .flatten()
        .filter_map(|entry| Some((version(entry.file_name().to_str()?)?, entry.path())))
        .collect();
    list.sort();
    list.into_iter()
        .rev()
        .map(|(_, folder)| folder.join("bin").join(name))
        .collect()
}

#[cfg(any(windows, test))]
#[derive(PartialEq, Eq, PartialOrd, Ord)]
enum Identifier {
    Number(u64),
    Text(String),
}

/// The parts of a version such as 0.1.0-alpha.2, which order as versions do.
#[cfg(any(windows, test))]
fn version(name: &str) -> Option<(Vec<u64>, bool, Vec<Identifier>)> {
    let (numbers, before) = match name.split_once('-') {
        Some((numbers, before)) => (numbers, Some(before)),
        None => (name, None),
    };
    let numbers: Vec<u64> = numbers
        .split('.')
        .map(|part| part.parse().ok())
        .collect::<Option<_>>()?;
    let identifiers = before
        .into_iter()
        .flat_map(|before| before.split('.'))
        .map(|part| match part.parse() {
            Ok(number) => Identifier::Number(number),
            Err(_) => Identifier::Text(part.to_owned()),
        })
        .collect();
    (numbers.len() == 3).then_some((numbers, before.is_none(), identifiers))
}

/// Reports whether folder is inside a Git checkout.
pub fn is_repository(folder: &Path) -> bool {
    folder
        .ancestors()
        .any(|folder| folder.join(".git").exists())
}

/// Checks the first line `trestle ui` prints and returns its address.
fn parse_address(line: &str) -> Option<Url> {
    let address = Url::parse(line.trim_end().strip_prefix(READY)?).ok()?;
    let token = address.fragment()?.strip_prefix("token=")?;
    let valid = address.scheme() == "http"
        && address.host_str() == Some("127.0.0.1")
        && address.port().is_some()
        && address.path() == "/"
        && address.query().is_none()
        && address.username().is_empty()
        && address.password().is_none()
        && token.len() == 64
        && token
            .bytes()
            .all(|byte| matches!(byte, b'0'..=b'9' | b'a'..=b'f'));
    valid.then_some(address)
}

/// Keeps the end of a stream, for an error message.
fn keep_tail(stream: impl Read + Send + 'static) -> (Arc<Mutex<Vec<u8>>>, mpsc::Receiver<()>) {
    let tail = Arc::new(Mutex::new(Vec::new()));
    let (done, finished) = mpsc::channel();
    let kept = Arc::clone(&tail);
    thread::spawn(move || {
        let mut stream = stream;
        let mut buffer = [0u8; 1024];
        while let Ok(read @ 1..) = stream.read(&mut buffer) {
            let mut kept = kept.lock().unwrap_or_else(|poisoned| poisoned.into_inner());
            kept.extend_from_slice(&buffer[..read]);
            let excess = kept.len().saturating_sub(ERROR_TAIL);
            kept.drain(..excess);
        }
        let _ = done.send(());
    });
    (tail, finished)
}

fn tail_text(tail: &Mutex<Vec<u8>>) -> String {
    let bytes = tail.lock().unwrap_or_else(|poisoned| poisoned.into_inner());
    String::from_utf8_lossy(&bytes).trim().to_owned()
}

impl Server {
    /// Starts `trestle ui` in folder. On Linux, call it on the main thread:
    /// the child is told to stop when the thread that started it ends.
    pub fn spawn(program: &Path, folder: &Path) -> io::Result<(Server, Output)> {
        let mut command = Command::new(program);
        command
            .args(["ui", "--no-open", "--port", "0", "--stop-on-eof"])
            .current_dir(folder)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        #[cfg(unix)]
        unix::prepare(&mut command);
        #[cfg(windows)]
        let (mut child, job) = windows::spawn(&mut command)?;
        #[cfg(not(windows))]
        let mut child = command.spawn()?;
        let (Some(stdout), Some(stderr)) = (child.stdout.take(), child.stderr.take()) else {
            unreachable!("both streams are piped");
        };
        let server = Server {
            child,
            #[cfg(windows)]
            job,
        };
        Ok((server, Output { stdout, stderr }))
    }

    /// Ends the input of `trestle ui`, which tells it to stop, waits for it at
    /// most as long as given, then ends what is left of what it started.
    /// Returns its exit code, if it has one.
    pub fn stop(mut self, wait: Duration) -> Option<i32> {
        drop(self.child.stdin.take());
        let deadline = Instant::now() + wait;
        while matches!(self.child.try_wait(), Ok(None)) && Instant::now() < deadline {
            thread::sleep(Duration::from_millis(50));
        }
        #[cfg(unix)]
        unix::kill(&self.child);
        #[cfg(windows)]
        self.job.terminate();
        self.child.wait().ok()?.code()
    }
}

impl Output {
    /// Waits for the address. After that, on_exit runs with the end of the
    /// error output once `trestle ui` stops on its own or is stopped.
    pub fn address(
        self,
        wait: Duration,
        on_exit: impl FnOnce(String) + Send + 'static,
    ) -> Result<Url, Failure> {
        let (tail, stderr_done) = keep_tail(self.stderr);
        let (first, first_line) = mpsc::channel();
        let exit_tail = Arc::clone(&tail);
        thread::spawn(move || {
            let mut lines = BufReader::new(self.stdout).lines();
            let Some(Ok(line)) = lines.next() else {
                // It closed its output, so it is exiting: wait for the
                // rest of its error output first.
                let _ = stderr_done.recv_timeout(Duration::from_secs(2));
                let _ = first.send(None);
                return;
            };
            let _ = first.send(Some(line));
            // Read the rest, so trestle ui never writes to a closed pipe.
            for _ in lines.by_ref() {}
            let _ = stderr_done.recv_timeout(Duration::from_secs(1));
            on_exit(tail_text(&exit_tail));
        });
        match first_line.recv_timeout(wait) {
            Ok(Some(line)) => parse_address(&line).ok_or(Failure::NoAddress),
            Ok(None) | Err(mpsc::RecvTimeoutError::Disconnected) => {
                Err(Failure::Exited(tail_text(&tail)))
            }
            Err(mpsc::RecvTimeoutError::Timeout) => Err(Failure::NoAddress),
        }
    }
}

#[cfg(unix)]
mod unix {
    use std::os::unix::process::CommandExt;
    use std::process::{Child, Command};

    /// Puts the child in its own process group, so stopping it reaches what
    /// it started, and has it stop when this app ends without cleaning up.
    pub fn prepare(command: &mut Command) {
        let parent = std::process::id();
        command.process_group(0);
        // SAFETY: the closure runs in the child between fork and exec and
        // calls only async-signal-safe functions.
        unsafe {
            command.pre_exec(move || {
                #[cfg(target_os = "linux")]
                {
                    libc::prctl(libc::PR_SET_PDEATHSIG, libc::SIGTERM);
                    if libc::getppid() as u32 != parent {
                        libc::_exit(1);
                    }
                }
                let _ = parent;
                Ok(())
            });
        }
    }

    /// Ends what is left of the process group of the child.
    pub fn kill(child: &Child) {
        // SAFETY: a plain system call on the group the child leads.
        unsafe { libc::kill(-(child.id() as libc::pid_t), libc::SIGKILL) };
    }
}

#[cfg(windows)]
mod windows {
    use std::io;
    use std::os::windows::io::{AsRawHandle, FromRawHandle, OwnedHandle};
    use std::os::windows::process::CommandExt;
    use std::process::{Child, Command};

    use windows_sys::Win32::Foundation::{HANDLE, INVALID_HANDLE_VALUE};
    use windows_sys::Win32::System::Diagnostics::ToolHelp::{
        CreateToolhelp32Snapshot, TH32CS_SNAPTHREAD, THREADENTRY32, Thread32First, Thread32Next,
    };
    use windows_sys::Win32::System::JobObjects::{
        AssignProcessToJobObject, CreateJobObjectW, JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
        JOBOBJECT_EXTENDED_LIMIT_INFORMATION, JobObjectExtendedLimitInformation,
        SetInformationJobObject, TerminateJobObject,
    };
    use windows_sys::Win32::System::Threading::{
        CREATE_NO_WINDOW, CREATE_SUSPENDED, OpenThread, ResumeThread, THREAD_SUSPEND_RESUME,
    };

    /// A job object that ends every process in it when it is closed, also
    /// when this app ends without cleaning up.
    pub struct Job(OwnedHandle);

    /// Starts the child in a job of its own and without a console window. It
    /// runs only once it is in the job, so everything it starts is in it too.
    pub fn spawn(command: &mut Command) -> io::Result<(Child, Job)> {
        let job = Job::new()?;
        let mut child = command
            .creation_flags(CREATE_NO_WINDOW | CREATE_SUSPENDED)
            .spawn()?;
        if let Err(error) = job.assign(&child).and_then(|()| resume(child.id())) {
            let _ = child.kill();
            let _ = child.wait();
            return Err(error);
        }
        Ok((child, job))
    }

    /// Takes over a handle that a call returned.
    ///
    /// # Safety
    /// Nothing else may close the handle.
    unsafe fn owned(handle: HANDLE) -> io::Result<OwnedHandle> {
        if handle.is_null() || handle == INVALID_HANDLE_VALUE {
            return Err(io::Error::last_os_error());
        }
        // SAFETY: the handle is open, and the caller gives it away.
        Ok(unsafe { OwnedHandle::from_raw_handle(handle) })
    }

    /// Resumes the process. std keeps no handle of the thread it created.
    fn resume(process: u32) -> io::Result<()> {
        let mut resumed = false;
        // SAFETY: the handles are open and the entry has the size it states.
        unsafe {
            let threads = owned(CreateToolhelp32Snapshot(TH32CS_SNAPTHREAD, 0))?;
            let mut entry = THREADENTRY32 {
                dwSize: size_of::<THREADENTRY32>() as u32,
                ..Default::default()
            };
            let mut more = Thread32First(threads.as_raw_handle(), &mut entry);
            while more != 0 {
                if entry.th32OwnerProcessID == process {
                    let thread = owned(OpenThread(THREAD_SUSPEND_RESUME, 0, entry.th32ThreadID))?;
                    if ResumeThread(thread.as_raw_handle()) == u32::MAX {
                        return Err(io::Error::last_os_error());
                    }
                    resumed = true;
                }
                more = Thread32Next(threads.as_raw_handle(), &mut entry);
            }
        }
        if resumed {
            Ok(())
        } else {
            Err(io::Error::other("the new process has no thread"))
        }
    }

    impl Job {
        fn new() -> io::Result<Job> {
            // SAFETY: the calls get valid pointers and a structure of the size given.
            unsafe {
                let job = owned(CreateJobObjectW(std::ptr::null(), std::ptr::null()))?;
                let mut limits = JOBOBJECT_EXTENDED_LIMIT_INFORMATION::default();
                limits.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
                let set = SetInformationJobObject(
                    job.as_raw_handle(),
                    JobObjectExtendedLimitInformation,
                    (&raw const limits).cast(),
                    size_of::<JOBOBJECT_EXTENDED_LIMIT_INFORMATION>() as u32,
                );
                if set == 0 {
                    return Err(io::Error::last_os_error());
                }
                Ok(Job(job))
            }
        }

        fn assign(&self, child: &Child) -> io::Result<()> {
            // SAFETY: both handles are open.
            let assigned =
                unsafe { AssignProcessToJobObject(self.0.as_raw_handle(), child.as_raw_handle()) };
            if assigned == 0 {
                return Err(io::Error::last_os_error());
            }
            Ok(())
        }

        pub fn terminate(&self) {
            // SAFETY: the handle is open.
            unsafe { TerminateJobObject(self.0.as_raw_handle(), 1) };
        }

        #[cfg(test)]
        pub fn holds(&self, child: &Child) -> bool {
            let mut held = 0;
            // SAFETY: both handles are open and held outlives the call.
            let asked = unsafe {
                windows_sys::Win32::System::JobObjects::IsProcessInJob(
                    child.as_raw_handle(),
                    self.0.as_raw_handle(),
                    &mut held,
                )
            };
            asked != 0 && held != 0
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const TOKEN: &str = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";

    #[test]
    fn accepts_only_the_loopback_address_with_a_token() {
        let good = format!("{READY}http://127.0.0.1:41234/#token={TOKEN}\n");
        let address = parse_address(&good).expect("the address is accepted");
        assert_eq!(address.port(), Some(41234));
        for bad in [
            format!("{READY}http://localhost:41234/#token={TOKEN}"),
            format!("{READY}https://127.0.0.1:41234/#token={TOKEN}"),
            format!("{READY}http://127.0.0.1:41234/other#token={TOKEN}"),
            format!("{READY}http://127.0.0.1:41234/?x=1#token={TOKEN}"),
            format!("{READY}http://user@127.0.0.1:41234/#token={TOKEN}"),
            format!("{READY}http://127.0.0.1:41234/#token={}", &TOKEN[1..]),
            format!(
                "{READY}http://127.0.0.1:41234/#token={}",
                TOKEN.to_uppercase()
            ),
            format!("{READY}http://127.0.0.1:41234/"),
            format!("Something else http://127.0.0.1:41234/#token={TOKEN}"),
            String::new(),
        ] {
            assert!(parse_address(&bad).is_none(), "{bad}");
        }
    }

    #[cfg(not(windows))]
    #[test]
    fn looks_on_path_then_in_the_install_locations() {
        let var = |name: &str| -> Option<OsString> {
            match name {
                "PATH" => Some("relative:/opt/tools:/usr/bin".into()),
                "HOME" => Some("/home/someone".into()),
                _ => None,
            }
        };
        let expected: Vec<PathBuf> = [
            "/opt/tools/trestle",
            "/usr/bin/trestle",
            "/home/someone/.local/bin/trestle",
            "/home/someone/.local/share/open-trestle/current/bin/trestle",
            "/usr/local/bin/trestle",
        ]
        .iter()
        .map(PathBuf::from)
        .collect();
        assert_eq!(candidates(&var), expected);

        let custom = |name: &str| -> Option<OsString> {
            match name {
                "HOME" => Some("/home/someone".into()),
                "OPEN_TRESTLE_BIN_DIR" => Some("/srv/bin".into()),
                "XDG_DATA_HOME" => Some("/data".into()),
                _ => None,
            }
        };
        assert_eq!(
            candidates(&custom)[..2],
            [
                PathBuf::from("/srv/bin/trestle"),
                PathBuf::from("/data/open-trestle/current/bin/trestle")
            ]
        );
    }

    #[test]
    fn finds_the_checkout_from_a_folder_inside_it() {
        let root = std::env::temp_dir().join(format!("open-trestle-repo-{}", std::process::id()));
        let inner = root.join("src");
        std::fs::create_dir_all(&inner).unwrap();
        // The temporary folder itself may be inside a checkout on some machines.
        let outside = is_repository(&root);
        std::fs::create_dir_all(root.join(".git")).unwrap();
        assert!(is_repository(&inner));
        std::fs::remove_dir_all(root.join(".git")).unwrap();
        assert_eq!(is_repository(&inner), outside);
        std::fs::remove_dir_all(&root).unwrap();
    }

    #[cfg(unix)]
    #[test]
    fn skips_a_file_that_is_not_executable() {
        use std::os::unix::fs::PermissionsExt;
        let folder = scratch("executable");
        for (name, mode) in [("plain", 0o644), ("program", 0o755)] {
            std::fs::create_dir(folder.join(name)).unwrap();
            let file = folder.join(name).join("trestle");
            std::fs::write(&file, "").unwrap();
            std::fs::set_permissions(&file, std::fs::Permissions::from_mode(mode)).unwrap();
        }
        let path = std::env::join_paths([folder.join("plain"), folder.join("program")]).unwrap();
        let found = find_with(&|name| (name == "PATH").then(|| path.clone()));
        assert_eq!(found, Some(folder.join("program/trestle")));
        std::fs::remove_dir_all(&folder).unwrap();
    }

    #[cfg(windows)]
    #[test]
    fn prefers_the_newest_install() {
        let folder = scratch("installs");
        for name in ["0.9.0", "0.10.0", "0.10.0-alpha.1", "staging"] {
            std::fs::create_dir(folder.join(name)).unwrap();
        }
        let root = folder.clone().into_os_string();
        let list = candidates(&|name| (name == "OPEN_TRESTLE_INSTALL_ROOT").then(|| root.clone()));
        let expected: Vec<PathBuf> = ["0.10.0", "0.10.0-alpha.1", "0.9.0"]
            .iter()
            .map(|name| folder.join(name).join("bin").join("trestle.exe"))
            .collect();
        assert_eq!(list, expected);
        std::fs::remove_dir_all(&folder).unwrap();
    }

    #[test]
    fn orders_versions() {
        let ordered = [
            "0.9.0",
            "0.10.0-alpha.1",
            "0.10.0-alpha.2",
            "0.10.0-alpha.10",
            "0.10.0-alpha.beta",
            "0.10.0-beta",
            "0.10.0",
            "1.0.0",
        ];
        for pair in ordered.windows(2) {
            assert!(version(pair[0]) < version(pair[1]), "{pair:?}");
        }
        for name in ["staging", "0.1", "0.1.0.0", "0.x.0"] {
            assert!(version(name).is_none(), "{name}");
        }
    }

    /// An empty folder for one test.
    fn scratch(name: &str) -> PathBuf {
        let folder =
            std::env::temp_dir().join(format!("open-trestle-{name}-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&folder);
        std::fs::create_dir_all(&folder).unwrap();
        folder
    }

    /// Starts a script in place of trestle. `sh` runs the file that its first
    /// argument, `ui`, names.
    #[cfg(unix)]
    fn fake(folder: &Path, script: &str) -> (Server, Output) {
        std::fs::write(folder.join("ui"), script).unwrap();
        Server::spawn(Path::new("/bin/sh"), folder).unwrap()
    }

    #[cfg(windows)]
    fn fake(folder: &Path, script: &str) -> (Server, Output) {
        let program = folder.join("trestle.cmd");
        std::fs::write(
            &program,
            format!("@echo off\n{script}").replace('\n', "\r\n"),
        )
        .unwrap();
        Server::spawn(&program, folder).unwrap()
    }

    /// Prints the address and starts a process that holds the output open.
    fn serves(then: &str) -> String {
        let address = format!("{READY}http://127.0.0.1:5555/#token={TOKEN}");
        if cfg!(windows) {
            format!("echo {address}\nstart /b ping -n 60 127.0.0.1\n{then}")
        } else {
            format!("echo '{address}'\nsleep 60 &\n{then}")
        }
    }

    /// Waits for its input to end, then takes a moment to finish.
    const FINISHES: &str = if cfg!(windows) {
        "findstr x >nul\nping -n 2 127.0.0.1 >nul\necho finished>stopped\n"
    } else {
        "cat >/dev/null\nsleep 0.3\necho finished >stopped\n"
    };
    const IGNORES_INPUT: &str = if cfg!(windows) {
        "ping -n 60 127.0.0.1 >nul\n"
    } else {
        "sleep 60\n"
    };
    /// Shorter than the time the fakes run on their own.
    const SOON: Duration = Duration::from_secs(20);

    /// Returns the address a fake prints and what receives its exit, which
    /// comes only once no process holds the output open.
    fn address(output: Output) -> (Url, mpsc::Receiver<String>) {
        let (exited, exit) = mpsc::channel();
        let address = output
            .address(READY_WAIT, move |error| exited.send(error).unwrap())
            .expect("the fake prints an address");
        (address, exit)
    }

    #[test]
    fn a_stop_lets_it_finish_and_ends_what_it_started() {
        let folder = scratch("finishes");
        let (server, output) = fake(&folder, &serves(FINISHES));
        #[cfg(windows)]
        assert!(server.job.holds(&server.child));
        let (address, exit) = address(output);
        assert_eq!(address.port(), Some(5555));
        assert_eq!(server.stop(STOP_WAIT), Some(0));
        exit.recv_timeout(SOON).expect("what it started has ended");
        let stopped = std::fs::read_to_string(folder.join("stopped")).unwrap();
        assert_eq!(stopped.trim(), "finished");
        let _ = std::fs::remove_dir_all(&folder);
    }

    #[test]
    fn a_stop_ends_one_that_ignores_its_input_and_what_it_started() {
        let folder = scratch("ignores");
        let (server, output) = fake(&folder, &serves(IGNORES_INPUT));
        let (_, exit) = address(output);
        assert!(exit.try_recv().is_err());
        assert_ne!(server.stop(Duration::from_millis(200)), Some(0));
        exit.recv_timeout(SOON).expect("what it started has ended");
        let _ = std::fs::remove_dir_all(&folder);
    }

    #[test]
    fn an_early_exit_is_reported_with_its_code() {
        let folder = scratch("exits");
        let script = format!("echo usage: trestle>&2\nexit {USAGE}\n");
        let (server, output) = fake(&folder, &script);
        match output.address(READY_WAIT, |_| {}) {
            Err(Failure::Exited(error)) => assert_eq!(error, "usage: trestle"),
            other => panic!("{other:?}"),
        }
        assert_eq!(server.stop(EXIT_WAIT), Some(USAGE));
        let _ = std::fs::remove_dir_all(&folder);
    }

    #[test]
    fn another_first_line_or_silence_is_no_address() {
        let folder = scratch("silent");
        for (first, wait) in [
            ("echo hello\n", READY_WAIT),
            ("", Duration::from_millis(200)),
        ] {
            let (server, output) = fake(&folder, &format!("{first}{IGNORES_INPUT}"));
            let started = Instant::now();
            let result = output.address(wait, |_| {});
            assert!(matches!(result, Err(Failure::NoAddress)), "{result:?}");
            assert!(started.elapsed() < SOON);
            server.stop(Duration::ZERO);
        }
        let _ = std::fs::remove_dir_all(&folder);
    }
}
