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
const READY_WAIT: Duration = Duration::from_secs(30);
/// How long `trestle ui` has to finish once its input ends. It waits up to 15
/// seconds for a request it has sent, so that its cost is recorded.
const STOP_WAIT: Duration = Duration::from_secs(16);
/// How much of the end of its error output is kept to show.
const ERROR_TAIL: usize = 4096;

/// Why a server did not start.
pub enum Failure {
    /// It exited before printing an address, with the end of its error output.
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

/// Returns the trestle program: the first one on PATH, then the places the
/// install scripts and the Linux package put it.
pub fn find() -> Option<PathBuf> {
    candidates(&|name| std::env::var_os(name))
        .into_iter()
        .find(|path| path.is_file())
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
    let mut list: Vec<PathBuf> = root
        .and_then(|root| std::fs::read_dir(root).ok())
        .into_iter()
        .flatten()
        .flatten()
        .map(|entry| entry.path().join("bin").join(name))
        .collect();
    list.sort();
    list.reverse();
    list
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
    pub fn spawn(program: &Path, folder: &Path) -> io::Result<(Server, ChildStdout, ChildStderr)> {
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
        let job = windows::prepare(&mut command)?;
        let mut child = command.spawn()?;
        #[cfg(windows)]
        if let Err(error) = job.assign(&child) {
            let _ = child.kill();
            let _ = child.wait();
            return Err(error);
        }
        let (Some(stdout), Some(stderr)) = (child.stdout.take(), child.stderr.take()) else {
            unreachable!("both streams are piped");
        };
        #[cfg(windows)]
        return Ok((Server { child, job }, stdout, stderr));
        #[cfg(not(windows))]
        Ok((Server { child }, stdout, stderr))
    }

    /// Waits for the address. After that, on_exit runs with the end of the
    /// error output once `trestle ui` stops on its own or is stopped.
    pub fn address(
        self,
        stdout: ChildStdout,
        stderr: ChildStderr,
        on_exit: impl FnOnce(String) + Send + 'static,
    ) -> Result<(Server, Url), Failure> {
        let (tail, stderr_done) = keep_tail(stderr);
        let (first, first_line) = mpsc::channel();
        let exit_tail = Arc::clone(&tail);
        thread::spawn(move || {
            let mut lines = BufReader::new(stdout).lines();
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
        match first_line.recv_timeout(READY_WAIT) {
            Ok(Some(line)) => match parse_address(&line) {
                Some(address) => Ok((self, address)),
                None => {
                    self.kill();
                    Err(Failure::NoAddress)
                }
            },
            Ok(None) | Err(mpsc::RecvTimeoutError::Disconnected) => {
                let message = tail_text(&tail);
                self.kill();
                Err(Failure::Exited(message))
            }
            Err(mpsc::RecvTimeoutError::Timeout) => {
                self.kill();
                Err(Failure::NoAddress)
            }
        }
    }

    /// Ends the input of `trestle ui`, which tells it to stop, waits a while
    /// for it, then ends what is left of what it started.
    pub fn stop(mut self) {
        drop(self.child.stdin.take());
        let deadline = Instant::now() + STOP_WAIT;
        while !self.ended() && Instant::now() < deadline {
            thread::sleep(Duration::from_millis(50));
        }
        self.kill();
    }

    /// Ends `trestle ui` and everything it started at once.
    fn kill(mut self) {
        #[cfg(unix)]
        unix::kill(&self.child);
        #[cfg(windows)]
        self.job.terminate();
        let _ = self.child.wait();
    }

    fn ended(&mut self) -> bool {
        !matches!(self.child.try_wait(), Ok(None))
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
    use std::os::windows::io::AsRawHandle;
    use std::os::windows::process::CommandExt;
    use std::process::{Child, Command};

    use windows_sys::Win32::Foundation::{CloseHandle, HANDLE};
    use windows_sys::Win32::System::JobObjects::{
        AssignProcessToJobObject, CreateJobObjectW, JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
        JOBOBJECT_EXTENDED_LIMIT_INFORMATION, JobObjectExtendedLimitInformation,
        SetInformationJobObject, TerminateJobObject,
    };
    use windows_sys::Win32::System::Threading::CREATE_NO_WINDOW;

    /// A job object that ends every process in it when it is closed, also
    /// when this app ends without cleaning up.
    pub struct Job(HANDLE);

    // SAFETY: a job handle may be used and closed from any thread.
    unsafe impl Send for Job {}

    /// Keeps a console window from opening for trestle ui and makes its job.
    pub fn prepare(command: &mut Command) -> io::Result<Job> {
        command.creation_flags(CREATE_NO_WINDOW);
        // SAFETY: the calls get valid pointers and a structure of the size given.
        unsafe {
            let handle = CreateJobObjectW(std::ptr::null(), std::ptr::null());
            if handle.is_null() {
                return Err(io::Error::last_os_error());
            }
            let job = Job(handle);
            let mut limits = JOBOBJECT_EXTENDED_LIMIT_INFORMATION::default();
            limits.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
            let set = SetInformationJobObject(
                handle,
                JobObjectExtendedLimitInformation,
                (&raw const limits).cast(),
                size_of::<JOBOBJECT_EXTENDED_LIMIT_INFORMATION>() as u32,
            );
            if set == 0 {
                return Err(io::Error::last_os_error());
            }
            Ok(job)
        }
    }

    impl Job {
        /// Adds the child; the processes it starts join the job too.
        pub fn assign(&self, child: &Child) -> io::Result<()> {
            // SAFETY: both handles are open.
            if unsafe { AssignProcessToJobObject(self.0, child.as_raw_handle()) } == 0 {
                return Err(io::Error::last_os_error());
            }
            Ok(())
        }

        pub fn terminate(&self) {
            // SAFETY: the handle is open.
            unsafe { TerminateJobObject(self.0, 1) };
        }
    }

    impl Drop for Job {
        fn drop(&mut self) {
            // SAFETY: the handle is open and closed only here.
            unsafe { CloseHandle(self.0) };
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
    fn reads_the_address_and_reports_an_early_exit() {
        let folder = std::env::temp_dir().join(format!("open-trestle-fake-{}", std::process::id()));
        std::fs::create_dir_all(&folder).unwrap();
        let fake = folder.join("trestle");
        let script = format!(
            "#!/bin/sh\n[ \"$1\" = ui ] || exit 2\necho '{READY}http://127.0.0.1:5555/#token={TOKEN}'\ncat >/dev/null\nsleep 0.3\necho finished >stopped\n"
        );
        std::fs::write(&fake, script).unwrap();
        let failing = folder.join("failing");
        std::fs::write(
            &failing,
            "#!/bin/sh\necho 'unknown command: ui' >&2\nexit 2\n",
        )
        .unwrap();
        for path in [&fake, &failing] {
            use std::os::unix::fs::PermissionsExt;
            std::fs::set_permissions(path, std::fs::Permissions::from_mode(0o755)).unwrap();
        }

        let (server, stdout, stderr) = Server::spawn(&fake, &folder).unwrap();
        let (exited, exit) = mpsc::channel();
        let Ok((server, address)) =
            server.address(stdout, stderr, move |_| exited.send(()).unwrap())
        else {
            panic!("the fake trestle printed an address");
        };
        assert_eq!(address.port(), Some(5555));
        server.stop();
        exit.recv_timeout(Duration::from_secs(5))
            .expect("on_exit runs when the server stops");
        assert_eq!(
            std::fs::read_to_string(folder.join("stopped")).unwrap(),
            "finished\n"
        );

        let (server, stdout, stderr) = Server::spawn(&failing, &folder).unwrap();
        match server.address(stdout, stderr, |_| {}) {
            Err(Failure::Exited(message)) => assert_eq!(message, "unknown command: ui"),
            _ => panic!("the failing trestle exits early"),
        }
        std::fs::remove_dir_all(&folder).unwrap();
    }
}
