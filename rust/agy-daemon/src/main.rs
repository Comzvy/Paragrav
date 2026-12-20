#![cfg_attr(not(unix), allow(dead_code))]

mod cron;
mod json;
#[cfg(unix)]
mod watcher;

#[cfg(unix)]
fn main() {
    unix_app::main();
}

#[cfg(not(unix))]
fn main() {
    eprintln!("agy-daemon requires Linux or Android");
    std::process::exit(1);
}

#[cfg(unix)]
mod unix_app {
use crate::cron;
use crate::json::{self, Json};
use crate::watcher;
use std::collections::{BTreeMap, HashMap, HashSet};
use std::env;
use std::ffi::OsStr;
use std::fs::{self, File, OpenOptions};
use std::io::{BufRead, BufReader, Read, Write};
use std::net::{TcpListener, TcpStream};
use std::os::unix::fs::{MetadataExt, OpenOptionsExt};
use std::os::unix::io::AsRawFd;
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::{self, Command, Stdio};
use std::sync::atomic::{AtomicU64, AtomicUsize, Ordering};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

const LOCK_EX: i32 = 2;
const LOCK_UN: i32 = 8;
const MAX_LOG_FILE_BYTES: u64 = 2 * 1024 * 1024; // 2 MiB
const MAX_TASK_OUTPUT_BYTES: usize = 64 * 1024; // 64 KiB retained per stdout/stderr stream
const WEBHOOK_MAX_HEADER_BYTES: usize = 16 * 1024; // 16 KiB
const WEBHOOK_MAX_BODY_BYTES: usize = 64 * 1024; // 64 KiB
const WEBHOOK_MAX_CONCURRENT: usize = 8;
const WEBHOOK_IO_TIMEOUT: Duration = Duration::from_secs(5);
const WATCH_HASH_MAX_BYTES: u64 = 64 * 1024; // 64 KiB for same-tick content change detection
const SHUTDOWN_WORKER_JOIN_TIMEOUT: Duration = Duration::from_millis(1500);
/// Default per-task watchdog budget. Override with `AGY_TASK_TIMEOUT_SECS`
/// (0 disables the watchdog). A task that exceeds it is killed, not left
/// burning a worker thread forever.
const DEFAULT_TASK_TIMEOUT_SECS: u64 = 3600;
const TASK_TIMEOUT_ENV: &str = "AGY_TASK_TIMEOUT_SECS";
const TASK_POLL_INTERVAL: Duration = Duration::from_millis(50);

static LOG_MUTEX: Mutex<()> = Mutex::new(());
static TOKEN_FALLBACK_SEQ: AtomicU64 = AtomicU64::new(1);

extern "C" {
    fn kill(pid: i32, sig: i32) -> i32;
    fn setsid() -> i32;
    fn dup2(oldfd: i32, newfd: i32) -> i32;
    fn flock(fd: i32, operation: i32) -> i32;
}

fn shell_quote(s: &str) -> String {
    let mut out = String::with_capacity(s.len() + 2);
    out.push('\'');
    for ch in s.chars() {
        if ch == '\'' {
            out.push_str("'\\''");
        } else {
            out.push(ch);
        }
    }
    out.push('\'');
    out
}

fn is_valid_android_app_id(s: &str) -> bool {
    if s.is_empty() || s.len() > 255 {
        return false;
    }
    let mut segment_count = 0usize;
    for seg in s.split('.') {
        let mut chars = seg.chars();
        match chars.next() {
            Some(first) if first.is_ascii_alphabetic() => {}
            _ => return false,
        }
        if !chars.all(|c| c.is_ascii_alphanumeric() || c == '_') {
            return false;
        }
        segment_count += 1;
    }
    segment_count >= 2
}

fn resolve_app_id(
    agy_app_id: Option<&str>,
    rish_app_id: Option<&str>,
    prefix: &Path,
) -> String {
    agy_app_id
        .filter(|s| is_valid_android_app_id(s))
        .or_else(|| rish_app_id.filter(|s| is_valid_android_app_id(s)))
        .or_else(|| {
            let files_dir = prefix.parent()?;
            if files_dir.file_name()?.to_str()? != "files" {
                return None;
            }
            files_dir
                .parent()?
                .file_name()?
                .to_str()
                .filter(|s| is_valid_android_app_id(s))
        })
        .map(|s| s.to_string())
        .unwrap_or_default()
}

fn build_wake_am_cmd(app_id: &str) -> Option<String> {
    if !is_valid_android_app_id(app_id) {
        return None;
    }
    Some(format!(
        "am start -a android.intent.action.MAIN -c android.intent.category.LAUNCHER -p {}",
        shell_quote(app_id)
    ))
}

#[derive(Clone)]
struct Paths {
    prefix: PathBuf,
    home: PathBuf,
    app_id: String,
    rish_bin: PathBuf,
    bash_bin: PathBuf,
    notify_bin: PathBuf,
    config_dir: PathBuf,
    tasks_file: PathBuf,
    tasks_lock_file: PathBuf,
    log_file: PathBuf,
    pid_file: PathBuf,
    is_daemon_child: bool,
}

impl Paths {
    fn resolve() -> Self {
        let prefix = env::var("PREFIX")
            .ok()
            .filter(|s| !s.is_empty())
            .map(PathBuf::from)
            .or_else(|| {
                env::current_exe()
                    .ok()
                    .and_then(|p| p.parent().and_then(|b| b.parent()).map(|u| u.to_path_buf()))
            })
            .unwrap_or_else(|| PathBuf::from("/data/user/0/com.paragrav/files/usr"));

        let home = env::var("HOME")
            .ok()
            .filter(|s| !s.is_empty())
            .map(PathBuf::from)
            .or_else(|| prefix.parent().map(|p| p.to_path_buf()))
            .unwrap_or_else(|| PathBuf::from("/data/user/0/com.paragrav/files"));

        let agy_env = env::var("AGY_APPLICATION_ID").ok();
        let rish_env = env::var("RISH_APPLICATION_ID").ok();
        let app_id = resolve_app_id(agy_env.as_deref(), rish_env.as_deref(), &prefix);

        let config_dir = home.join(".gemini").join("antigravity-app").join("daemon");
        Self {
            rish_bin: prefix.join("bin").join("rish"),
            bash_bin: prefix.join("bin").join("bash"),
            notify_bin: prefix.join("bin").join("agy-notify"),
            tasks_file: config_dir.join("tasks.json"),
            tasks_lock_file: config_dir.join("tasks.lock"),
            log_file: config_dir.join("daemon.log"),
            pid_file: config_dir.join("daemon.pid"),
            prefix,
            home,
            app_id,
            config_dir,
            is_daemon_child: false,
        }
    }
}

fn now_secs_f64() -> f64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs_f64())
        .unwrap_or(0.0)
}

fn now_secs_i64() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or(0)
}

fn now_millis() -> u128 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis())
        .unwrap_or(0)
}

fn rotate_log_if_needed(log_file: &Path, max_bytes: u64, rebind_stdio: bool) -> bool {
    let Ok(meta) = fs::metadata(log_file) else {
        return false;
    };
    if meta.len() <= max_bytes {
        return false;
    }
    let rotated = log_file.with_file_name(format!(
        "{}.1",
        log_file
            .file_name()
            .and_then(|n| n.to_str())
            .unwrap_or("daemon.log")
    ));
    if fs::rename(log_file, &rotated).is_ok() {
        if rebind_stdio {
            if let Ok(fresh) = OpenOptions::new()
                .create(true)
                .append(true)
                .open(log_file)
            {
                let fd = fresh.as_raw_fd();
                // SAFETY: `fd` is an open file descriptor owned by `fresh`.
                unsafe {
                    if fd != 1 {
                        dup2(fd, 1);
                    }
                    if fd != 2 {
                        dup2(fd, 2);
                    }
                }
            }
        }
        return true;
    }
    false
}

fn log_msg(paths: &Paths, msg: &str) {
    let ts = cron::format_timestamp(now_secs_i64());
    let line = format!("[{}] {}", ts, msg);
    let _guard = LOG_MUTEX.lock().unwrap_or_else(|e| e.into_inner());
    let _ = fs::create_dir_all(&paths.config_dir);
    rotate_log_if_needed(&paths.log_file, MAX_LOG_FILE_BYTES, paths.is_daemon_child);
    let wrote_file = if let Ok(mut f) = OpenOptions::new()
        .create(true)
        .append(true)
        .open(&paths.log_file)
    {
        writeln!(f, "{}", line).is_ok()
    } else {
        false
    };
    // When running inside --daemon-child, stdout is already dup2'd to daemon.log;
    // do not write a duplicate line to stdout when daemon.log append succeeded.
    if !paths.is_daemon_child || !wrote_file {
        println!("{}", line);
    }
}

fn notify(paths: &Paths, title: &str, message: &str, tag: Option<&str>) {
    log_msg(paths, &format!("Notification: {} - {}", title, message));
    let bin = if paths.notify_bin.is_file() {
        paths.notify_bin.to_string_lossy().into_owned()
    } else {
        "agy-notify".to_string()
    };
    let mut cmd = Command::new(&bin);
    cmd.args(["post", "-t", title, "-m", message]);
    if let Some(t) = tag {
        cmd.args(["--tag", t]);
    }
    let _ = cmd.stdout(Stdio::null()).stderr(Stdio::null()).status();
}

struct TasksFileLock {
    file: File,
}

impl TasksFileLock {
    fn acquire(paths: &Paths) -> Result<Self, String> {
        fs::create_dir_all(&paths.config_dir)
            .map_err(|e| format!("failed to create config dir: {}", e))?;
        // Prefer O_RDONLY when tasks.lock already exists: Linux flock(LOCK_EX) works on
        // read-only descriptors and avoids emitting IN_CLOSE_WRITE in config_dir on drop.
        let file = match OpenOptions::new().read(true).open(&paths.tasks_lock_file) {
            Ok(f) => f,
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => OpenOptions::new()
                .create(true)
                .read(true)
                .write(true)
                .truncate(false)
                .open(&paths.tasks_lock_file)
                .map_err(|err| {
                    format!(
                        "failed to open lock file {}: {}",
                        paths.tasks_lock_file.display(),
                        err
                    )
                })?,
            Err(e) => {
                return Err(format!(
                    "failed to open lock file {}: {}",
                    paths.tasks_lock_file.display(),
                    e
                ));
            }
        };
        let fd = file.as_raw_fd();
        loop {
            let rc = unsafe { flock(fd, LOCK_EX) };
            if rc == 0 {
                return Ok(Self { file });
            }
            let err = std::io::Error::last_os_error();
            if err.kind() == std::io::ErrorKind::Interrupted {
                continue;
            }
            return Err(format!("flock(LOCK_EX) failed: {}", err));
        }
    }
}

impl Drop for TasksFileLock {
    fn drop(&mut self) {
        unsafe {
            let _ = flock(self.file.as_raw_fd(), LOCK_UN);
        }
    }
}

fn save_tasks_atomic_path(tasks_file: &Path, pid: u32) -> PathBuf {
    let fname = tasks_file
        .file_name()
        .and_then(|n| n.to_str())
        .unwrap_or("tasks.json");
    tasks_file.with_file_name(format!("{}.{}.tmp", fname, pid))
}

fn backup_corrupt_tasks_file(paths: &Paths, raw_bytes: &[u8]) -> Option<PathBuf> {
    let base_name = paths
        .tasks_file
        .file_name()
        .and_then(|n| n.to_str())
        .unwrap_or("tasks.json");
    let corrupt_prefix = format!("{}.corrupt.", base_name);

    // Avoid creating duplicate backup files on repeated daemon ticks if an identical backup exists.
    if let Ok(entries) = fs::read_dir(&paths.config_dir) {
        for entry in entries.flatten() {
            let fname = entry.file_name();
            if let Some(s) = fname.to_str() {
                if s.starts_with(&corrupt_prefix) {
                    if let Ok(existing) = fs::read(entry.path()) {
                        if existing == raw_bytes {
                            return Some(entry.path());
                        }
                    }
                }
            }
        }
    }

    let ts = now_secs_i64();
    let mut candidate = paths
        .tasks_file
        .with_file_name(format!("{}{}", corrupt_prefix, ts));
    if candidate.exists() {
        candidate = paths
            .tasks_file
            .with_file_name(format!("{}{}.{}", corrupt_prefix, ts, process::id()));
    }
    let mut open_opts = OpenOptions::new();
    open_opts.write(true).create_new(true);
    #[cfg(unix)]
    open_opts.mode(0o600);
    match open_opts.open(&candidate) {
        Ok(mut f) => {
            if f.write_all(raw_bytes).is_ok() {
                Some(candidate)
            } else {
                let _ = fs::remove_file(&candidate);
                None
            }
        }
        Err(_) => None,
    }
}

fn load_tasks_locked(paths: &Paths, _flock: &TasksFileLock) -> Result<Vec<Json>, String> {
    let raw_bytes = match fs::read(&paths.tasks_file) {
        Ok(b) => b,
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(Vec::new()),
        Err(e) => {
            return Err(format!(
                "Failed to read {}: {}",
                paths.tasks_file.display(),
                e
            ));
        }
    };

    let parse_res: Result<Vec<Json>, String> = match std::str::from_utf8(&raw_bytes) {
        Ok(raw) => match json::parse(raw) {
            Ok(Json::Arr(arr)) => Ok(arr),
            Ok(_) => Err("root JSON value is not an array".to_string()),
            Err(e) => Err(e),
        },
        Err(e) => Err(format!("invalid UTF-8: {}", e)),
    };

    match parse_res {
        Ok(arr) => Ok(arr),
        Err(reason) => {
            let backup_note = match backup_corrupt_tasks_file(paths, &raw_bytes) {
                Some(p) => format!("backed up to {}", p.display()),
                None => "backup failed".to_string(),
            };
            Err(format!(
                "Corrupt {} ({}; {}); refusing to wipe tasks file",
                paths.tasks_file.display(),
                reason,
                backup_note
            ))
        }
    }
}

fn save_tasks_locked(
    paths: &Paths,
    tasks: &[Json],
    _flock: &TasksFileLock,
) -> Result<(), String> {
    fs::create_dir_all(&paths.config_dir)
        .map_err(|e| format!("failed to create config dir: {}", e))?;
    let tmp = save_tasks_atomic_path(&paths.tasks_file, process::id());
    let content = Json::Arr(tasks.to_vec()).to_pretty_string();
    // Remove any stale temp file/symlink for our PID before creating 0600 exclusively
    // so webhook/GitHub tokens stored in tasks.json are never world-readable or redirected.
    let _ = fs::remove_file(&tmp);
    let mut f = OpenOptions::new()
        .write(true)
        .create_new(true)
        .mode(0o600)
        .open(&tmp)
        .map_err(|e| format!("failed to create temp tasks file {}: {}", tmp.display(), e))?;
    if let Err(e) = f.write_all(content.as_bytes()).and_then(|_| f.sync_all()) {
        let _ = fs::remove_file(&tmp);
        return Err(format!(
            "failed to write/sync temp tasks file {}: {}",
            tmp.display(),
            e
        ));
    }
    drop(f);
    if let Err(e) = fs::rename(&tmp, &paths.tasks_file) {
        let _ = fs::remove_file(&tmp);
        return Err(format!(
            "failed to atomically replace {}: {}",
            paths.tasks_file.display(),
            e
        ));
    }
    if let Ok(dir) = File::open(&paths.config_dir) {
        let _ = dir.sync_all();
    }
    Ok(())
}

fn is_agy_daemon_cmdline(cmdline: &[u8]) -> bool {
    let Some(argv0) = cmdline.split(|&b| b == 0).next() else {
        return false;
    };
    if argv0.is_empty() {
        return false;
    }
    let Ok(argv0_str) = std::str::from_utf8(argv0) else {
        return false;
    };
    let basename = argv0_str.rsplit('/').next().unwrap_or(argv0_str);
    basename == "agy-daemon"
}

fn is_agy_daemon_pid(pid: i32) -> bool {
    if pid <= 0 {
        return false;
    }
    let cmdline_path = format!("/proc/{}/cmdline", pid);
    let Ok(bytes) = fs::read(&cmdline_path) else {
        return false;
    };
    is_agy_daemon_cmdline(&bytes)
}

fn read_pid_file(paths: &Paths) -> Option<i32> {
    let raw = fs::read_to_string(&paths.pid_file).ok()?;
    let pid: i32 = raw.trim().parse().ok()?;
    (pid > 1).then_some(pid)
}

fn get_running_pid(paths: &Paths) -> Option<i32> {
    let pid = read_pid_file(paths)?;
    let alive = unsafe { kill(pid, 0) == 0 };
    if alive && is_agy_daemon_pid(pid) {
        Some(pid)
    } else {
        None
    }
}

fn wake_paragrav_app(paths: &Paths) {
    let Some(am_cmd) = build_wake_am_cmd(&paths.app_id) else {
        log_msg(paths, "Cannot wake app: application id unavailable or invalid");
        return;
    };
    log_msg(paths, "Waking Paragrav activity to foreground...");
    if paths.rish_bin.is_file() {
        let _ = Command::new(&paths.rish_bin)
            .args(["-c", &am_cmd])
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .status();
    } else {
        let _ = Command::new("am")
            .args([
                "start",
                "-a",
                "android.intent.action.MAIN",
                "-c",
                "android.intent.category.LAUNCHER",
                "-p",
                &paths.app_id,
            ])
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .status();
    }
}

/// Result of one bounded task execution.
struct TaskOutcome {
    success: bool,
    output: String,
    timed_out: bool,
}

/// Per-task watchdog budget, resolved from `AGY_TASK_TIMEOUT_SECS`.
/// Unset/blank/invalid falls back to the default; `0` disables the watchdog.
fn task_timeout() -> Option<Duration> {
    let default = Some(Duration::from_secs(DEFAULT_TASK_TIMEOUT_SECS));
    match env::var(TASK_TIMEOUT_ENV) {
        Ok(raw) => {
            let trimmed = raw.trim();
            if trimmed.is_empty() {
                return default;
            }
            match trimmed.parse::<u64>() {
                Ok(0) => None,
                Ok(secs) => Some(Duration::from_secs(secs)),
                Err(_) => default,
            }
        }
        Err(_) => default,
    }
}

/// Terminates a task and everything it spawned. The child is started with
/// `setsid()`, so it leads its own process group and `kill(-pgid, ..)` reaches
/// grandchildren (shell pipelines, watchers) that would otherwise survive.
fn kill_task_tree(pid: i32) {
    if pid <= 0 {
        return;
    }
    unsafe {
        kill(-pid, 15); // SIGTERM to the whole group
    }
    let deadline = Instant::now() + Duration::from_millis(500);
    while Instant::now() < deadline {
        if unsafe { kill(-pid, 0) } != 0 {
            return;
        }
        thread::sleep(Duration::from_millis(20));
    }
    unsafe {
        kill(-pid, 9); // SIGKILL escalates for tasks ignoring SIGTERM
    }
}

/// Joins a pipe-draining thread, giving up after `grace` so a grandchild that
/// escaped the process group cannot pin the worker thread forever.
fn join_reader(handle: Option<thread::JoinHandle<String>>, grace: Duration) -> String {
    let Some(h) = handle else {
        return String::new();
    };
    let deadline = Instant::now() + grace;
    while !h.is_finished() {
        if Instant::now() >= deadline {
            return String::new();
        }
        thread::sleep(Duration::from_millis(20));
    }
    h.join().unwrap_or_default()
}

fn drain_bounded_pipe<R: Read>(mut pipe: R, max_bytes: usize) -> String {
    let mut retained = Vec::new();
    let mut truncated = false;
    let mut chunk = [0u8; 4096];
    loop {
        match pipe.read(&mut chunk) {
            Ok(0) => break,
            Ok(n) => {
                let avail = max_bytes.saturating_sub(retained.len());
                if avail > 0 {
                    retained.extend_from_slice(&chunk[..n.min(avail)]);
                }
                if n > avail {
                    truncated = true;
                }
            }
            Err(e) if e.kind() == std::io::ErrorKind::Interrupted => continue,
            Err(_) => break,
        }
    }
    let mut out = String::from_utf8_lossy(&retained).into_owned();
    if truncated {
        out.push_str("\n[output truncated]");
    }
    out
}

/// Runs `cmd` under a watchdog. stdout/stderr are drained cleanly with a bounded
/// retained buffer (avoiding OOM and non-UTF8 failures); when `timeout` elapses
/// the process group is killed and `timed_out` is reported.
fn run_with_timeout(cmd: &mut Command, timeout: Option<Duration>) -> TaskOutcome {
    cmd.stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());
    // SAFETY: `setsid()` is async-signal-safe and called in the forked child prior to `exec`.
    unsafe {
        cmd.pre_exec(|| {
            setsid();
            Ok(())
        });
    }

    let mut child = match cmd.spawn() {
        Ok(c) => c,
        Err(e) => {
            return TaskOutcome {
                success: false,
                output: format!("Execution error: {}", e),
                timed_out: false,
            };
        }
    };
    let child_pid = child.id() as i32;

    let out_handle = child
        .stdout
        .take()
        .map(|p| thread::spawn(move || drain_bounded_pipe(p, MAX_TASK_OUTPUT_BYTES)));
    let err_handle = child
        .stderr
        .take()
        .map(|p| thread::spawn(move || drain_bounded_pipe(p, MAX_TASK_OUTPUT_BYTES)));

    let start = Instant::now();
    let mut timed_out = false;
    let status = loop {
        match child.try_wait() {
            Ok(Some(st)) => break Some(st),
            Ok(None) => {}
            Err(e) => {
                kill_task_tree(child_pid);
                let _ = child.kill();
                let _ = child.wait();
                let _ = join_reader(out_handle, Duration::from_secs(1));
                let _ = join_reader(err_handle, Duration::from_secs(1));
                return TaskOutcome {
                    success: false,
                    output: format!("Execution error: {}", e),
                    timed_out: false,
                };
            }
        }
        if let Some(limit) = timeout {
            if start.elapsed() >= limit {
                timed_out = true;
                kill_task_tree(child_pid);
                let _ = child.kill();
                break child.wait().ok();
            }
        }
        thread::sleep(TASK_POLL_INTERVAL);
    };

    let mut combined = join_reader(out_handle, Duration::from_secs(2));
    let err_s = join_reader(err_handle, Duration::from_secs(2));
    if !err_s.trim().is_empty() {
        if !combined.trim().is_empty() {
            combined.push('\n');
        }
        combined.push_str(&err_s);
    }

    if timed_out {
        let limit_note = timeout
            .map(|t| {
                if t.as_secs() >= 1 {
                    format!("{}s", t.as_secs())
                } else {
                    format!("{}ms", t.as_millis())
                }
            })
            .unwrap_or_else(|| "configured".to_string());
        let note = format!(
            "[TIMEOUT] Task exceeded the {} limit and was killed (process group {}).",
            limit_note, child_pid
        );
        if combined.trim().is_empty() {
            combined = note;
        } else {
            combined.push('\n');
            combined.push_str(&note);
        }
    }

    TaskOutcome {
        success: !timed_out && status.map(|s| s.success()).unwrap_or(false),
        output: combined.trim().to_string(),
        timed_out,
    }
}

fn execute_task_sync(
    paths: &Paths,
    task: &Json,
    tasks_lock: &Arc<Mutex<()>>,
) -> bool {
    let task_id = task.get_str("id").unwrap_or("unknown").to_string();
    let name = task.get_str("name").unwrap_or(&task_id).to_string();
    let mut command = task.get_str("command").unwrap_or("").to_string();
    let prompt = task.get_str("prompt").unwrap_or("").to_string();
    let project = task.get_str("project").unwrap_or("").to_string();
    let convo_id = task.get_str("conversation_id").unwrap_or("").to_string();
    let wake_app = task.get_bool("wake_app").unwrap_or(false);

    log_msg(paths, &format!("Worker started for task [{}] (ID: {})", name, task_id));

    if command.is_empty() && !prompt.is_empty() {
        let clipped: String = prompt.chars().take(100).collect();
        command = format!(
            "agy-notify post -t 'AI Task Trigger' -m {}",
            shell_quote(&clipped)
        );
    }

    notify(
        paths,
        "Paragrav Daemon",
        &format!("Running task: {}", name),
        Some(&format!("task_{}", task_id)),
    );

    let start_t = now_secs_i64();
    let shell = if paths.bash_bin.is_file() {
        paths.bash_bin.to_string_lossy().into_owned()
    } else {
        "/system/bin/sh".to_string()
    };
    let cwd = if !project.is_empty() && Path::new(&project).is_dir() {
        PathBuf::from(&project)
    } else {
        paths.home.clone()
    };

    let existing_path = env::var("PATH").unwrap_or_default();
    let new_path = format!("{}/bin:{}", paths.prefix.display(), existing_path);

    let mut cmd = Command::new(&shell);
    cmd.arg("-c")
        .arg(&command)
        .current_dir(&cwd)
        .env("PATH", &new_path)
        .env("HOME", &paths.home)
        .env("PREFIX", &paths.prefix)
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());
    if !convo_id.is_empty() {
        cmd.env("AGY_CONVERSATION_ID", &convo_id);
    }
    if !project.is_empty() {
        cmd.env("AGY_PROJECT_DIR", &project);
    }

    let timeout = task_timeout();
    let outcome = run_with_timeout(&mut cmd, timeout);
    let success = outcome.success;
    let output = outcome.output;

    let duration = (now_secs_i64() - start_t).max(0);
    let status_str = if outcome.timed_out {
        "Timed out"
    } else if success {
        "Completed successfully"
    } else {
        "Failed"
    };
    let summary: String = output.chars().take(200).collect();
    log_msg(
        paths,
        &format!(
            "Task [{}] {} in {}s. Output summary: {}",
            name, status_str, duration, summary
        ),
    );

    let short_out: String = output.chars().take(120).collect();
    notify(
        paths,
        &format!("Task {}: {}", status_str, name),
        &format!("Finished in {}s. {}", duration, short_out),
        Some(&format!("task_done_{}", task_id)),
    );

    if wake_app {
        wake_paragrav_app(paths);
    }

    {
        let _lock = tasks_lock.lock().unwrap_or_else(|e| e.into_inner());
        match TasksFileLock::acquire(paths) {
            Ok(flock) => match load_tasks_locked(paths, &flock) {
                Ok(mut all_tasks) => {
                    for t in &mut all_tasks {
                        if t.get_str("id") == Some(&task_id) {
                            if let Some(obj) = t.as_obj_mut() {
                                let run_status = if outcome.timed_out {
                                    "timeout"
                                } else if success {
                                    "success"
                                } else {
                                    "failed"
                                };
                                obj.insert(
                                    "last_run_status".into(),
                                    Json::Str(run_status.into()),
                                );
                                obj.insert("last_run_duration".into(), Json::Num(duration as f64));
                                obj.insert("last_run_ts".into(), Json::Num(now_secs_f64()));
                                let stored: String = output.chars().take(1000).collect();
                                obj.insert("last_output".into(), Json::Str(stored));
                            }
                            break;
                        }
                    }
                    if let Err(e) = save_tasks_locked(paths, &all_tasks, &flock) {
                        log_msg(paths, &format!("Failed saving task state: {}", e));
                    }
                }
                Err(e) => {
                    log_msg(paths, &format!("Skipped updating task state: {}", e));
                }
            },
            Err(e) => {
                log_msg(paths, &format!("Failed acquiring tasks lock: {}", e));
            }
        }
    }

    success
}

#[derive(Default)]
struct WorkerTracker {
    handles: Mutex<Vec<thread::JoinHandle<bool>>>,
}

impl WorkerTracker {
    fn new() -> Arc<Self> {
        Arc::new(Self::default())
    }

    fn push(&self, handle: thread::JoinHandle<bool>) {
        let mut done = Vec::new();
        {
            let mut guard = self.handles.lock().unwrap_or_else(|e| e.into_inner());
            let mut i = 0;
            while i < guard.len() {
                if guard[i].is_finished() {
                    done.push(guard.swap_remove(i));
                } else {
                    i += 1;
                }
            }
            guard.push(handle);
        }
        for h in done {
            let _ = h.join();
        }
    }

    fn reap_finished(&self) {
        let mut done = Vec::new();
        {
            let mut guard = self.handles.lock().unwrap_or_else(|e| e.into_inner());
            let mut i = 0;
            while i < guard.len() {
                if guard[i].is_finished() {
                    done.push(guard.swap_remove(i));
                } else {
                    i += 1;
                }
            }
        }
        for h in done {
            let _ = h.join();
        }
    }

    fn join_bounded(&self, timeout: Duration) -> usize {
        let deadline = Instant::now() + timeout;
        loop {
            let (done, remaining) = {
                let mut guard = self.handles.lock().unwrap_or_else(|e| e.into_inner());
                let mut finished = Vec::new();
                let mut i = 0;
                while i < guard.len() {
                    if guard[i].is_finished() {
                        finished.push(guard.swap_remove(i));
                    } else {
                        i += 1;
                    }
                }
                (finished, guard.len())
            };
            for h in done {
                let _ = h.join();
            }
            if remaining == 0 || Instant::now() >= deadline {
                return remaining;
            }
            thread::sleep(Duration::from_millis(10));
        }
    }
}

struct RunningTaskGuard {
    running: Arc<Mutex<HashSet<String>>>,
    task_id: String,
}

impl Drop for RunningTaskGuard {
    fn drop(&mut self) {
        let mut guard = self.running.lock().unwrap_or_else(|e| e.into_inner());
        guard.remove(&self.task_id);
    }
}

fn execute_task_async(
    paths: Paths,
    task: Json,
    running: Arc<Mutex<HashSet<String>>>,
    tasks_lock: Arc<Mutex<()>>,
    workers: &Arc<WorkerTracker>,
) -> bool {
    let task_id = task
        .get_str("id")
        .unwrap_or("unknown")
        .to_string();
    {
        let mut guard = running.lock().unwrap_or_else(|e| e.into_inner());
        if guard.contains(&task_id) {
            log_msg(&paths, &format!("Task [{}] already running. Skipping overlap.", task_id));
            return false;
        }
        guard.insert(task_id.clone());
    }

    let running_guard = RunningTaskGuard {
        running,
        task_id,
    };
    let handle = thread::spawn(move || {
        let _guard = running_guard;
        execute_task_sync(&paths, &task, &tasks_lock)
    });
    workers.push(handle);
    true
}

struct GithubPollSpec {
    task_id: String,
    endpoint: &'static str,
    repo: String,
    token: Option<String>,
}

struct BatteryCheckSpec {
    task_id: String,
    below_level: i64,
}

fn build_curl_auth_config(token: &str) -> String {
    let mut escaped = String::with_capacity(token.len());
    for ch in token.chars() {
        match ch {
            '\r' | '\n' | '\0' => {}
            '\\' => escaped.push_str("\\\\"),
            '"' => escaped.push_str("\\\""),
            c => escaped.push(c),
        }
    }
    format!("header = \"Authorization: token {}\"\n", escaped)
}

fn is_valid_github_repo(repo: &str) -> bool {
    let mut parts = repo.split('/');
    let (Some(owner), Some(name), None) = (parts.next(), parts.next(), parts.next()) else {
        return false;
    };
    let valid_seg = |s: &str| {
        !s.is_empty()
            && s != "."
            && s != ".."
            && s.bytes()
                .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'.' | b'_' | b'-'))
    };
    valid_seg(owner) && valid_seg(name)
}

fn fetch_github_repo_items(
    repo: &str,
    endpoint: &str,
    token: Option<&str>,
) -> Option<(i64, String)> {
    if !is_valid_github_repo(repo) || !matches!(endpoint, "pulls" | "issues") {
        return None;
    }
    let url = format!(
        "https://api.github.com/repos/{}/{}?state=open&per_page=100",
        repo, endpoint
    );

    let mut cmd = Command::new("curl");
    cmd.args([
        "-fsSL",
        "--proto",
        "=https",
        "--proto-redir",
        "=https",
        "--max-time",
        "15",
        "-H",
        "User-Agent: Paragrav-Daemon",
        "-H",
        "Accept: application/vnd.github.v3+json",
    ]);

    let out = if let Some(tok) = token.filter(|s| !s.is_empty()) {
        cmd.args(["-K", "-"])
            .arg(&url)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null());
        let mut child = cmd.spawn().ok()?;
        if let Some(mut stdin) = child.stdin.take() {
            let cfg = build_curl_auth_config(tok);
            let _ = stdin.write_all(cfg.as_bytes());
        }
        child.wait_with_output().ok()?
    } else {
        cmd.arg(&url)
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .output()
            .ok()?
    };

    if !out.status.success() {
        return None;
    }
    let body = String::from_utf8_lossy(&out.stdout);
    let Ok(Json::Arr(items)) = json::parse(&body) else {
        return None;
    };
    let cur = items.len() as i64;
    let title = items
        .first()
        .and_then(|x| x.get_str("title"))
        .unwrap_or("New item")
        .to_string();
    Some((cur, title))
}

fn apply_github_poll_result(
    paths: &Paths,
    trigger: &mut BTreeMap<String, Json>,
    repo: &str,
    endpoint: &str,
    poll_result: Option<(i64, String)>,
    now_ts: f64,
) -> bool {
    trigger.insert("last_check_ts".into(), Json::Num(now_ts));
    let Some((cur, title)) = poll_result else {
        return false;
    };
    let count_key = format!("last_{}_count", endpoint);
    let prev = trigger.get(&count_key).and_then(|v| v.as_i64());
    trigger.insert(count_key, Json::Num(cur as f64));

    if let Some(last) = prev {
        if cur > last {
            log_msg(
                paths,
                &format!("GitHub trigger fired for {} ({}): '{}'", repo, endpoint, title),
            );
            return true;
        }
    }
    false
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum FileWatchOutcome {
    Unchanged,
    Seeded,
    Fired,
}

fn fnv1a_64_file(path: &Path, max_bytes: u64) -> Option<String> {
    let mut f = File::open(path).ok()?;
    let mut hash: u64 = 0xcbf2_9ce4_8422_2325;
    let mut buf = [0u8; 4096];
    let mut total: u64 = 0;
    loop {
        let n = f.read(&mut buf).ok()?;
        if n == 0 {
            break;
        }
        total = total.saturating_add(n as u64);
        if total > max_bytes {
            return None;
        }
        for &b in &buf[..n] {
            hash ^= b as u64;
            hash = hash.wrapping_mul(0x0000_0100_0000_01b3);
        }
    }
    Some(format!("{:016x}", hash))
}

fn check_file_watcher(paths: &Paths, trigger: &mut BTreeMap<String, Json>) -> FileWatchOutcome {
    let Some(target_path) = trigger.get("path").and_then(|v| v.as_str()).map(|s| s.to_string()) else {
        return FileWatchOutcome::Unchanged;
    };
    let meta = match fs::metadata(&target_path) {
        Ok(m) => m,
        Err(_) => {
            let was_missing = trigger
                .get("last_missing")
                .and_then(|v| v.as_bool())
                .unwrap_or(false);
            if !was_missing {
                trigger.insert("last_missing".into(), Json::Bool(true));
                return FileWatchOutcome::Seeded;
            }
            return FileWatchOutcome::Unchanged;
        }
    };
    let mtime_sec = meta.mtime();
    let mtime_nsec = meta.mtime_nsec();
    let secs = meta
        .modified()
        .ok()
        .and_then(|m| m.duration_since(UNIX_EPOCH).ok())
        .map(|d| d.as_secs_f64())
        .unwrap_or(mtime_sec as f64);
    let size = meta.len();
    let ino_str = meta.ino().to_string();
    let content_hash = if meta.is_file() && size <= WATCH_HASH_MAX_BYTES {
        fnv1a_64_file(Path::new(&target_path), WATCH_HASH_MAX_BYTES)
    } else {
        None
    };

    let was_missing = trigger
        .get("last_missing")
        .and_then(|v| v.as_bool())
        .unwrap_or(false);
    let prev_mtime = trigger.get("last_mtime").and_then(|v| v.as_f64());
    let prev_mtime_sec = trigger.get("last_mtime_sec").and_then(|v| v.as_i64());
    let prev_mtime_nsec = trigger.get("last_mtime_nsec").and_then(|v| v.as_i64());
    let prev_size = trigger
        .get("last_size")
        .and_then(|v| v.as_f64())
        .map(|v| v as u64);
    let prev_ino = trigger
        .get("last_ino")
        .and_then(|v| v.as_str())
        .map(|s| s.to_string());
    let prev_hash = trigger
        .get("last_hash")
        .and_then(|v| v.as_str())
        .map(|s| s.to_string());

    let record_state = |trig: &mut BTreeMap<String, Json>| {
        trig.insert("last_mtime".into(), Json::Num(secs));
        trig.insert("last_mtime_sec".into(), Json::Num(mtime_sec as f64));
        trig.insert("last_mtime_nsec".into(), Json::Num(mtime_nsec as f64));
        trig.insert("last_size".into(), Json::Num(size as f64));
        trig.insert("last_ino".into(), Json::Str(ino_str.clone()));
        trig.remove("last_missing");
        if let Some(ref h) = content_hash {
            trig.insert("last_hash".into(), Json::Str(h.clone()));
        } else {
            trig.remove("last_hash");
        }
    };

    if was_missing {
        record_state(trigger);
        log_msg(paths, &format!("File watch trigger fired (created): {}", target_path));
        return FileWatchOutcome::Fired;
    }

    let Some(last_mtime) = prev_mtime else {
        record_state(trigger);
        return FileWatchOutcome::Seeded;
    };
    if last_mtime == 0.0 && prev_ino.is_none() && prev_size.is_none() {
        record_state(trigger);
        return FileWatchOutcome::Seeded;
    }

    let mtime_changed = match (prev_mtime_sec, prev_mtime_nsec) {
        (Some(ps), Some(pn)) => mtime_sec != ps || mtime_nsec != pn,
        _ => (secs - last_mtime).abs() > 1e-9,
    };
    let size_changed = prev_size.map(|ps| size != ps).unwrap_or(false);
    let ino_changed = prev_ino.as_deref().map(|pi| ino_str != pi).unwrap_or(false);
    let hash_changed = match (prev_hash.as_deref(), content_hash.as_deref()) {
        (Some(ph), Some(ch)) => ph != ch,
        _ => false,
    };

    if mtime_changed || size_changed || ino_changed || hash_changed {
        record_state(trigger);
        log_msg(paths, &format!("File watch trigger fired for: {}", target_path));
        return FileWatchOutcome::Fired;
    }

    if prev_mtime_sec.is_none() || prev_size.is_none() || prev_ino.is_none() {
        record_state(trigger);
        return FileWatchOutcome::Seeded;
    }

    FileWatchOutcome::Unchanged
}

fn read_battery_level(paths: &Paths) -> Option<i64> {
    if !paths.rish_bin.is_file() {
        return None;
    }
    let out = Command::new(&paths.rish_bin)
        .args(["-c", "dumpsys battery"])
        .output()
        .ok()?;
    let text = String::from_utf8_lossy(&out.stdout);
    for line in text.lines() {
        if let Some((_, val)) = line.split_once("level:") {
            if let Ok(lvl) = val.trim().parse::<i64>() {
                return Some(lvl);
            }
        }
    }
    None
}

fn const_time_eq(a: &[u8], b: &[u8]) -> bool {
    if a.len() != b.len() || a.is_empty() {
        return false;
    }
    let mut diff = 0u8;
    for (&x, &y) in a.iter().zip(b.iter()) {
        diff |= x ^ y;
    }
    diff == 0
}

fn send_webhook_resp(s: &mut TcpStream, code: u16, status_txt: &str, body: &str) {
    let resp = format!(
        "HTTP/1.1 {} {}\r\nContent-Type: application/json\r\nCache-Control: no-store\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
        code,
        status_txt,
        body.len(),
        body
    );
    let _ = s.write_all(resp.as_bytes());
}

enum HeaderReadError {
    TooLarge,
    Io,
}

fn read_bounded_line<R: BufRead>(
    reader: &mut R,
    budget: &mut usize,
) -> Result<Option<String>, HeaderReadError> {
    let mut line = String::new();
    let max_read = budget.saturating_add(1) as u64;
    let n = reader
        .by_ref()
        .take(max_read)
        .read_line(&mut line)
        .map_err(|_| HeaderReadError::Io)?;
    if n == 0 {
        return Ok(None);
    }
    if n > *budget {
        return Err(HeaderReadError::TooLarge);
    }
    *budget -= n;
    Ok(Some(line))
}

fn try_acquire_webhook_slot(active: &AtomicUsize, max: usize) -> bool {
    let mut cur = active.load(Ordering::Acquire);
    loop {
        if cur >= max {
            return false;
        }
        match active.compare_exchange_weak(cur, cur + 1, Ordering::AcqRel, Ordering::Acquire) {
            Ok(_) => return true,
            Err(next) => cur = next,
        }
    }
}

struct ActiveConnGuard(Arc<AtomicUsize>);

impl Drop for ActiveConnGuard {
    fn drop(&mut self) {
        self.0.fetch_sub(1, Ordering::AcqRel);
    }
}

fn parse_webhook_port(raw: Option<f64>) -> Option<u16> {
    match raw {
        None => Some(45199),
        Some(v) if v.is_finite() && (1.0..=65535.0).contains(&v) && v.fract() == 0.0 => {
            Some(v as u16)
        }
        Some(_) => None,
    }
}

fn handle_webhook_conn(
    mut stream: TcpStream,
    port: u16,
    paths: &Paths,
    running: &Arc<Mutex<HashSet<String>>>,
    tasks_lock: &Arc<Mutex<()>>,
    workers: &Arc<WorkerTracker>,
) {
    let _ = stream.set_read_timeout(Some(WEBHOOK_IO_TIMEOUT));
    let _ = stream.set_write_timeout(Some(WEBHOOK_IO_TIMEOUT));
    let Ok(cloned) = stream.try_clone() else {
        return;
    };
    let mut reader = BufReader::new(cloned);
    let mut header_budget = WEBHOOK_MAX_HEADER_BYTES;

    let req_line = match read_bounded_line(&mut reader, &mut header_budget) {
        Ok(Some(l)) => l,
        Ok(None) | Err(HeaderReadError::Io) => return,
        Err(HeaderReadError::TooLarge) => {
            send_webhook_resp(
                &mut stream,
                431,
                "Request Header Fields Too Large",
                "{\"status\":\"headers_too_large\"}",
            );
            return;
        }
    };
    let parts: Vec<&str> = req_line.split_whitespace().collect();
    if parts.len() < 2 {
        return;
    }
    let method = parts[0];
    let path = parts[1];

    let mut seen_content_length: Option<usize> = None;
    let mut provided_token = String::new();
    loop {
        let hline = match read_bounded_line(&mut reader, &mut header_budget) {
            Ok(Some(l)) => l,
            Ok(None) => break,
            Err(HeaderReadError::Io) => return,
            Err(HeaderReadError::TooLarge) => {
                send_webhook_resp(
                    &mut stream,
                    431,
                    "Request Header Fields Too Large",
                    "{\"status\":\"headers_too_large\"}",
                );
                return;
            }
        };
        let trimmed = hline.trim();
        if trimmed.is_empty() {
            break;
        }
        if let Some((k, v)) = trimmed.split_once(':') {
            let kl = k.trim().to_ascii_lowercase();
            if kl == "transfer-encoding" {
                send_webhook_resp(
                    &mut stream,
                    400,
                    "Bad Request",
                    "{\"status\":\"transfer_encoding_unsupported\"}",
                );
                return;
            } else if kl == "content-length" {
                let raw_len = v.trim();
                let parsed = if !raw_len.is_empty() && raw_len.bytes().all(|b| b.is_ascii_digit()) {
                    raw_len.parse::<usize>().ok()
                } else {
                    None
                };
                match parsed {
                    Some(n) => {
                        if let Some(prev) = seen_content_length {
                            if prev != n {
                                send_webhook_resp(
                                    &mut stream,
                                    400,
                                    "Bad Request",
                                    "{\"status\":\"conflicting_content_length\"}",
                                );
                                return;
                            }
                        }
                        seen_content_length = Some(n);
                    }
                    None => {
                        send_webhook_resp(
                            &mut stream,
                            400,
                            "Bad Request",
                            "{\"status\":\"invalid_content_length\"}",
                        );
                        return;
                    }
                }
            } else if kl == "x-agy-token" {
                provided_token = v.trim().to_string();
            }
        }
    }
    let content_length = seen_content_length.unwrap_or(0);

    if method != "POST" || path != "/" {
        send_webhook_resp(&mut stream, 404, "Not Found", "{\"status\":\"not_found\"}");
        return;
    }
    if content_length > WEBHOOK_MAX_BODY_BYTES {
        send_webhook_resp(
            &mut stream,
            413,
            "Payload Too Large",
            "{\"status\":\"body_too_large\"}",
        );
        return;
    }

    let mut body_buf = vec![0u8; content_length];
    if content_length > 0 && reader.read_exact(&mut body_buf).is_err() {
        send_webhook_resp(&mut stream, 400, "Bad Request", "{\"status\":\"invalid_body\"}");
        return;
    }

    let tasks = {
        let _lock = tasks_lock.lock().unwrap_or_else(|e| e.into_inner());
        match TasksFileLock::acquire(paths)
            .and_then(|flock| load_tasks_locked(paths, &flock))
        {
            Ok(t) => t,
            Err(e) => {
                log_msg(paths, &format!("Webhook failed loading tasks: {}", e));
                send_webhook_resp(
                    &mut stream,
                    500,
                    "Internal Server Error",
                    "{\"status\":\"tasks_unavailable\"}",
                );
                return;
            }
        }
    };
    let mut authorized = Vec::new();
    for task in tasks {
        let enabled = task.get_bool("enabled").unwrap_or(true);
        let trig = task.get("trigger");
        let ttype = trig.and_then(|t| t.get_str("type")).unwrap_or("");
        let Some(tport) = parse_webhook_port(trig.and_then(|t| t.get_f64("port"))) else {
            continue;
        };
        let expected = trig.and_then(|t| t.get_str("token")).unwrap_or("");
        if enabled
            && ttype == "webhook"
            && tport == port
            && const_time_eq(provided_token.as_bytes(), expected.as_bytes())
        {
            authorized.push(task);
        }
    }

    if authorized.is_empty() {
        send_webhook_resp(&mut stream, 401, "Unauthorized", "{\"status\":\"unauthorized\"}");
        return;
    }

    let body_preview = String::from_utf8_lossy(&body_buf);
    let clipped: String = body_preview
        .chars()
        .take(200)
        .map(|c| if c.is_control() { ' ' } else { c })
        .collect();
    log_msg(
        paths,
        &format!("Authenticated webhook on port {}: {}", port, clipped),
    );
    let fired = authorized.len();
    for task in authorized {
        execute_task_async(
            paths.clone(),
            task,
            Arc::clone(running),
            Arc::clone(tasks_lock),
            workers,
        );
    }
    send_webhook_resp(
        &mut stream,
        200,
        "OK",
        &format!("{{\"status\":\"ok\",\"fired\":{}}}", fired),
    );
}

#[allow(clippy::too_many_arguments)]
fn dispatch_webhook_conn(
    mut stream: TcpStream,
    port: u16,
    paths: &Paths,
    running: &Arc<Mutex<HashSet<String>>>,
    tasks_lock: &Arc<Mutex<()>>,
    workers: &Arc<WorkerTracker>,
    active: &Arc<AtomicUsize>,
    max_concurrent: usize,
) {
    if !try_acquire_webhook_slot(active, max_concurrent) {
        let _ = stream.set_write_timeout(Some(Duration::from_secs(1)));
        send_webhook_resp(
            &mut stream,
            503,
            "Service Unavailable",
            "{\"status\":\"busy\"}",
        );
        return;
    }
    let guard = ActiveConnGuard(Arc::clone(active));
    let paths_c = paths.clone();
    let running_c = Arc::clone(running);
    let tasks_lock_c = Arc::clone(tasks_lock);
    let workers_c = Arc::clone(workers);
    thread::spawn(move || {
        let _guard = guard;
        handle_webhook_conn(stream, port, &paths_c, &running_c, &tasks_lock_c, &workers_c);
    });
}

struct WebhookListenerHandle {
    stop_pipe: Arc<watcher::StopPipe>,
    join_handle: Option<thread::JoinHandle<()>>,
}

impl WebhookListenerHandle {
    fn spawn(
        port: u16,
        paths: Paths,
        running: Arc<Mutex<HashSet<String>>>,
        tasks_lock: Arc<Mutex<()>>,
        workers: Arc<WorkerTracker>,
    ) -> std::io::Result<Self> {
        let listener = TcpListener::bind(("127.0.0.1", port))?;
        listener.set_nonblocking(true)?;
        let stop_pipe = Arc::new(watcher::StopPipe::new()?);
        let stop_pipe_c = Arc::clone(&stop_pipe);
        let active = Arc::new(AtomicUsize::new(0));
        log_msg(
            &paths,
            &format!("Authenticated local webhook receiver listening on 127.0.0.1:{}", port),
        );
        let join_handle = thread::spawn(move || {
            let lfd = listener.as_raw_fd();
            loop {
                match stop_pipe_c.poll_fd(lfd) {
                    watcher::PollFdOutcome::Stopped | watcher::PollFdOutcome::Error => break,
                    watcher::PollFdOutcome::Ready => {
                        loop {
                            if stop_pipe_c.is_stopped()
                                || watcher::GLOBAL_STOP_REQUESTED.load(Ordering::SeqCst)
                            {
                                break;
                            }
                            match listener.accept() {
                                Ok((stream, _)) => {
                                    let _ = stream.set_nonblocking(false);
                                    dispatch_webhook_conn(
                                        stream,
                                        port,
                                        &paths,
                                        &running,
                                        &tasks_lock,
                                        &workers,
                                        &active,
                                        WEBHOOK_MAX_CONCURRENT,
                                    );
                                }
                                Err(e) if e.kind() == std::io::ErrorKind::WouldBlock => break,
                                Err(e) if e.kind() == std::io::ErrorKind::Interrupted => continue,
                                Err(e) => {
                                    log_msg(
                                        &paths,
                                        &format!("Webhook accept error on port {}: {}", port, e),
                                    );
                                    break;
                                }
                            }
                        }
                    }
                }
            }
            drop(listener);
            log_msg(
                &paths,
                &format!("Stopped local webhook receiver on 127.0.0.1:{}", port),
            );
        });
        Ok(Self {
            stop_pipe,
            join_handle: Some(join_handle),
        })
    }

    fn stop_and_join(mut self) {
        self.stop_pipe.signal_stop();
        if let Some(h) = self.join_handle.take() {
            let _ = h.join();
        }
    }
}

impl Drop for WebhookListenerHandle {
    fn drop(&mut self) {
        self.stop_pipe.signal_stop();
        if let Some(h) = self.join_handle.take() {
            let _ = h.join();
        }
    }
}

#[derive(Default)]
struct DaemonLoopMetrics {
    tasks_loads: AtomicUsize,
    poll_calls: AtomicUsize,
}

fn sanitize_interval_sec(raw: Option<f64>, default_sec: f64) -> f64 {
    match raw {
        Some(v) if v.is_finite() && v > 0.0 => v.max(0.05),
        _ => default_sec,
    }
}

fn collect_watch_file_targets(tasks: &[Json], tasks_file: &Path) -> Vec<String> {
    let mut seen = HashSet::<String>::new();
    let mut targets = Vec::new();
    for task in tasks {
        if !task.get_bool("enabled").unwrap_or(true) {
            continue;
        }
        let Some(Json::Obj(trig)) = task.get("trigger") else {
            continue;
        };
        if trig.get("type").and_then(|v| v.as_str()) != Some("watch_file") {
            continue;
        }
        if let Some(p) = trig.get("path").and_then(|v| v.as_str()) {
            if !p.is_empty() && Path::new(p) != tasks_file && seen.insert(p.to_string()) {
                targets.push(p.to_string());
            }
        }
    }
    targets
}

fn compute_next_deadline_secs(
    tasks: &[Json],
    now: f64,
    tasks_file: &Path,
    reliably_watched_targets: &HashSet<String>,
    watch_last_poll: &HashMap<String, f64>,
) -> Option<f64> {
    let mut earliest: Option<f64> = None;
    let mut consider = |deadline: f64| {
        if !deadline.is_finite() {
            return;
        }
        earliest = Some(match earliest {
            Some(cur) => cur.min(deadline),
            None => deadline,
        });
    };

    for task in tasks {
        if !task.get_bool("enabled").unwrap_or(true) {
            continue;
        }
        let executed = task.get_bool("executed").unwrap_or(false);
        let task_id = task.get_str("id").unwrap_or("");
        let Some(Json::Obj(trig)) = task.get("trigger") else {
            continue;
        };
        let ttype = trig.get("type").and_then(|v| v.as_str()).unwrap_or("delay");
        match ttype {
            "once" | "delay" => {
                if !executed {
                    let run_at = trig.get("run_at").and_then(|v| v.as_f64()).unwrap_or(0.0);
                    consider(run_at);
                }
            }
            "interval" => {
                let interval =
                    sanitize_interval_sec(trig.get("interval_sec").and_then(|v| v.as_f64()), 300.0);
                let last_run = trig.get("last_run").and_then(|v| v.as_f64()).unwrap_or(0.0);
                consider(last_run + interval);
            }
            "cron" => {
                let expr = trig.get("cron").and_then(|v| v.as_str()).unwrap_or("");
                let last_min = trig
                    .get("last_cron_min")
                    .and_then(|v| v.as_i64())
                    .unwrap_or(0);
                let last_local = trig
                    .get("last_cron_local")
                    .and_then(|v| v.as_i64())
                    .unwrap_or(0);
                let now_i = now as i64;
                let now_lt = cron::local_now(now_i);
                let curr_min = now_i.div_euclid(60);
                let curr_local = cron::local_minute_key(now_lt);
                if curr_min > last_min && curr_local != last_local && cron::matches_cron(expr, now_lt) {
                    // Current minute matches and has not executed yet (e.g. tick crossed
                    // minute boundary during save_tasks_locked or github_polls): wake now.
                    consider(now);
                } else {
                    let after_secs = now_i.max(last_min.saturating_mul(60));
                    if let Some(next_sec) = cron::next_match_unix_secs(expr, after_secs) {
                        consider(next_sec as f64);
                    }
                }
            }
            "github_pr" | "github_issue" => {
                if trig.get("repo").and_then(|v| v.as_str()).is_some() {
                    let interval = sanitize_interval_sec(
                        trig.get("interval_sec").and_then(|v| v.as_f64()),
                        180.0,
                    );
                    let last_check = trig
                        .get("last_check_ts")
                        .and_then(|v| v.as_f64())
                        .unwrap_or(0.0);
                    consider(last_check + interval);
                }
            }
            "watch_file" => {
                let Some(target_path) = trig.get("path").and_then(|v| v.as_str()) else {
                    continue;
                };
                let is_self_tasks_file = Path::new(target_path) == tasks_file;
                let reliably_watched =
                    !is_self_tasks_file && reliably_watched_targets.contains(target_path);
                if !reliably_watched {
                    let interval = sanitize_interval_sec(
                        trig.get("interval_sec").and_then(|v| v.as_f64()),
                        15.0,
                    );
                    let disk_last_check = trig
                        .get("last_check_ts")
                        .and_then(|v| v.as_f64())
                        .unwrap_or(0.0);
                    let mem_last_check = watch_last_poll.get(task_id).copied().unwrap_or(0.0);
                    let effective_last_check = disk_last_check.max(mem_last_check);
                    consider(effective_last_check + interval);
                }
            }
            "battery" => {
                let interval =
                    sanitize_interval_sec(trig.get("interval_sec").and_then(|v| v.as_f64()), 300.0);
                let last_check = trig
                    .get("last_check_ts")
                    .and_then(|v| v.as_f64())
                    .unwrap_or(0.0);
                consider(last_check + interval);
            }
            "webhook" => {
                // Handled by dedicated TcpListener thread; no periodic wake required.
            }
            _ => {}
        }
    }

    earliest
}

fn remove_own_pid_file(paths: &Paths) {
    let my_pid = process::id() as i32;
    if read_pid_file(paths) == Some(my_pid) {
        let _ = fs::remove_file(&paths.pid_file);
    }
}

fn daemon_loop(paths: Paths) {
    let wake = match watcher::WakeChannel::new_for_signals() {
        Ok(w) => w,
        Err(e) => {
            log_msg(
                &paths,
                &format!("Failed initializing signal self-pipe: {}", e),
            );
            remove_own_pid_file(&paths);
            return;
        }
    };
    run_daemon_loop(paths, wake, None);
}

fn run_daemon_loop(
    paths: Paths,
    wake: watcher::WakeChannel,
    metrics: Option<&DaemonLoopMetrics>,
) {
    let _ = fs::create_dir_all(&paths.config_dir);
    // Pre-create tasks.lock before arming inotify on config_dir so steady-state
    // read-only lock acquisitions never trigger IN_CLOSE_WRITE in config_dir.
    if !paths.tasks_lock_file.exists() {
        let _ = OpenOptions::new()
            .create(true)
            .write(true)
            .truncate(false)
            .open(&paths.tasks_lock_file);
    }

    let mut waiter = watcher::EventWaiter::new(wake);
    let tasks_file_name = paths
        .tasks_file
        .file_name()
        .unwrap_or_else(|| OsStr::new("tasks.json"))
        .to_os_string();
    let mut watch_sync = waiter
        .inotify
        .sync_watches(&paths.config_dir, &tasks_file_name, &[]);

    log_msg(&paths, "Paragrav background micro-daemon loop started (Rust).");

    let running = Arc::new(Mutex::new(HashSet::<String>::new()));
    let tasks_lock = Arc::new(Mutex::new(()));
    let workers = WorkerTracker::new();
    let mut webhook_listeners = HashMap::<u16, WebhookListenerHandle>::new();
    let mut watch_last_poll = HashMap::<String, f64>::new();
    let mut pending_fs_events = watcher::FsWakeEvents {
        tasks_changed: true,
        ..Default::default()
    };

    while !waiter.wake.is_stop_requested() {
        workers.reap_finished();
        if pending_fs_events.watches_need_resync || !watch_sync.config_dir_watched {
            let _ = fs::create_dir_all(&paths.config_dir);
        }

        let mut to_run = Vec::new();
        let mut github_polls: Vec<GithubPollSpec> = Vec::new();
        let mut battery_checks: Vec<BatteryCheckSpec> = Vec::new();
        let mut desired_webhook_ports: Option<HashSet<u16>> = None;
        let mut latest_tasks_for_deadline: Option<Vec<Json>> = None;
        let mut load_error_backoff: Option<f64> = None;

        {
            let _lock = tasks_lock.lock().unwrap_or_else(|e| e.into_inner());
            if let Some(m) = metrics {
                m.tasks_loads.fetch_add(1, Ordering::Relaxed);
            }
            let locked_tasks = TasksFileLock::acquire(&paths)
                .and_then(|flock| load_tasks_locked(&paths, &flock).map(|t| (flock, t)));
            match locked_tasks {
                Err(e) => {
                    log_msg(&paths, &format!("Daemon loop skipped tick: {}", e));
                    if !e.starts_with("Corrupt ") {
                        load_error_backoff = Some(now_secs_f64() + 5.0);
                    }
                    watch_sync =
                        waiter
                            .inotify
                            .sync_watches(&paths.config_dir, &tasks_file_name, &[]);
                }
                Ok((flock, mut tasks)) => {
                    // Sync inotify watches BEFORE evaluating check_file_watcher so no file
                    // modification between stat() and watch registration can be lost.
                    let watch_targets = collect_watch_file_targets(&tasks, &paths.tasks_file);
                    watch_sync = waiter.inotify.sync_watches(
                        &paths.config_dir,
                        &tasks_file_name,
                        &watch_targets,
                    );

                    let now = now_secs_f64();
                    let now_i = now as i64;
                    let now_lt = cron::local_now(now_i);
                    let mut changed = false;
                    let mut active_watch_ids = HashSet::<String>::new();
                    let mut active_webhook_ports = HashSet::<u16>::new();

                    for task in &mut tasks {
                        if !task.get_bool("enabled").unwrap_or(true) {
                            continue;
                        }
                        let mut should_run = false;
                        let executed = task.get_bool("executed").unwrap_or(false);
                        let task_id = task.get_str("id").unwrap_or("").to_string();

                        let ttype = task
                            .get("trigger")
                            .and_then(|t| t.get_str("type"))
                            .unwrap_or("delay")
                            .to_string();

                        if let Some(obj) = task.as_obj_mut() {
                            if let Some(Json::Obj(trig)) = obj.get_mut("trigger") {
                                match ttype.as_str() {
                                    "once" | "delay" => {
                                        let run_at = trig.get("run_at").and_then(|v| v.as_f64()).unwrap_or(0.0);
                                        if now >= run_at && !executed {
                                            should_run = true;
                                            changed = true;
                                        }
                                    }
                                    "interval" => {
                                        let interval = sanitize_interval_sec(
                                            trig.get("interval_sec").and_then(|v| v.as_f64()),
                                            300.0,
                                        );
                                        let last_run = trig.get("last_run").and_then(|v| v.as_f64()).unwrap_or(0.0);
                                        if (now - last_run) >= interval {
                                            should_run = true;
                                            trig.insert("last_run".into(), Json::Num(now));
                                            changed = true;
                                        }
                                    }
                                    "cron" => {
                                        let expr = trig.get("cron").and_then(|v| v.as_str()).unwrap_or("").to_string();
                                        let last_min = trig.get("last_cron_min").and_then(|v| v.as_i64()).unwrap_or(0);
                                        let last_local = trig.get("last_cron_local").and_then(|v| v.as_i64()).unwrap_or(0);
                                        let curr_min = now_i.div_euclid(60);
                                        let curr_local = cron::local_minute_key(now_lt);
                                        if curr_min > last_min && curr_local != last_local && cron::matches_cron(&expr, now_lt) {
                                            should_run = true;
                                            trig.insert("last_cron_min".into(), Json::Num(curr_min as f64));
                                            trig.insert("last_cron_local".into(), Json::Num(curr_local as f64));
                                            changed = true;
                                        }
                                    }
                                    "github_pr" | "github_issue" => {
                                        let interval = sanitize_interval_sec(
                                            trig.get("interval_sec").and_then(|v| v.as_f64()),
                                            180.0,
                                        );
                                        let last_check = trig.get("last_check_ts").and_then(|v| v.as_f64()).unwrap_or(0.0);
                                        if (now - last_check) >= interval {
                                            if let Some(repo) = trig.get("repo").and_then(|v| v.as_str()) {
                                                let token = env::var("GITHUB_TOKEN")
                                                    .ok()
                                                    .filter(|s| !s.is_empty())
                                                    .or_else(|| {
                                                        trig.get("token")
                                                            .and_then(|v| v.as_str())
                                                            .map(|s| s.to_string())
                                                    });
                                                github_polls.push(GithubPollSpec {
                                                    task_id: task_id.clone(),
                                                    endpoint: if ttype == "github_pr" { "pulls" } else { "issues" },
                                                    repo: repo.to_string(),
                                                    token,
                                                });
                                            }
                                        }
                                    }
                                    "watch_file" => {
                                        active_watch_ids.insert(task_id.clone());
                                        let interval = sanitize_interval_sec(
                                            trig.get("interval_sec").and_then(|v| v.as_f64()),
                                            15.0,
                                        );
                                        let target_path = trig
                                            .get("path")
                                            .and_then(|v| v.as_str())
                                            .unwrap_or("")
                                            .to_string();
                                        let is_self_tasks_file =
                                            Path::new(&target_path) == paths.tasks_file;
                                        let triggered_by_fs = !is_self_tasks_file
                                            && (pending_fs_events.all_watch_files_dirty
                                                || pending_fs_events
                                                    .watch_files_triggered
                                                    .contains(&target_path));
                                        let reliably_watched = !is_self_tasks_file
                                            && watch_sync
                                                .reliably_watched_targets
                                                .contains(&target_path);
                                        let has_prev_state = trig.contains_key("last_mtime")
                                            || trig.contains_key("last_missing");
                                        let disk_last_check = trig
                                            .get("last_check_ts")
                                            .and_then(|v| v.as_f64())
                                            .unwrap_or(0.0);
                                        let mem_last_check =
                                            watch_last_poll.get(&task_id).copied().unwrap_or(0.0);
                                        let effective_last_check =
                                            disk_last_check.max(mem_last_check);
                                        let needs_initial_seed =
                                            !has_prev_state && effective_last_check == 0.0;
                                        let poll_due = !reliably_watched
                                            && (now - effective_last_check) >= interval;

                                        if triggered_by_fs || needs_initial_seed || poll_due {
                                            let outcome = check_file_watcher(&paths, trig);
                                            watch_last_poll.insert(task_id.clone(), now);
                                            match outcome {
                                                FileWatchOutcome::Fired => {
                                                    should_run = true;
                                                    trig.insert("last_check_ts".into(), Json::Num(now));
                                                    changed = true;
                                                }
                                                FileWatchOutcome::Seeded => {
                                                    trig.insert("last_check_ts".into(), Json::Num(now));
                                                    changed = true;
                                                }
                                                FileWatchOutcome::Unchanged => {}
                                            }
                                        }
                                    }
                                    "battery" => {
                                        let interval = sanitize_interval_sec(
                                            trig.get("interval_sec").and_then(|v| v.as_f64()),
                                            300.0,
                                        );
                                        let last_check = trig.get("last_check_ts").and_then(|v| v.as_f64()).unwrap_or(0.0);
                                        if (now - last_check) >= interval {
                                            if let Some(below_level) = trig.get("below_level").and_then(|v| v.as_i64()) {
                                                battery_checks.push(BatteryCheckSpec {
                                                    task_id: task_id.clone(),
                                                    below_level,
                                                });
                                            }
                                        }
                                    }
                                    "webhook" => {
                                        if let Some(port) = parse_webhook_port(trig.get("port").and_then(|v| v.as_f64())) {
                                            active_webhook_ports.insert(port);
                                        }
                                    }
                                    _ => {}
                                }
                            }

                            if should_run && (ttype == "once" || ttype == "delay") {
                                obj.insert("executed".into(), Json::Bool(true));
                                obj.insert("enabled".into(), Json::Bool(false));
                            } else if should_run && ttype == "battery" {
                                obj.insert("enabled".into(), Json::Bool(false));
                            }
                        }

                        if should_run {
                            to_run.push(task.clone());
                        }
                    }

                    watch_last_poll.retain(|id, _| active_watch_ids.contains(id));
                    desired_webhook_ports = Some(active_webhook_ports);

                    if changed {
                        if let Err(e) = save_tasks_locked(&paths, &tasks, &flock) {
                            log_msg(&paths, &format!("Daemon loop failed saving tasks: {}", e));
                        }
                    }
                    latest_tasks_for_deadline = Some(tasks);
                }
            }
        }

        // Reconcile pollable webhook listeners outside tasks_lock: stop listeners whose
        // webhook tasks were removed or disabled, and start newly enabled ports.
        if let Some(ref want_ports) = desired_webhook_ports {
            let stale_ports: Vec<u16> = webhook_listeners
                .keys()
                .copied()
                .filter(|p| !want_ports.contains(p))
                .collect();
            for port in stale_ports {
                if let Some(handle) = webhook_listeners.remove(&port) {
                    handle.stop_and_join();
                }
            }
            for &port in want_ports {
                if let std::collections::hash_map::Entry::Vacant(entry) =
                    webhook_listeners.entry(port)
                {
                    match WebhookListenerHandle::spawn(
                        port,
                        paths.clone(),
                        Arc::clone(&running),
                        Arc::clone(&tasks_lock),
                        Arc::clone(&workers),
                    ) {
                        Ok(handle) => {
                            entry.insert(handle);
                        }
                        Err(e) => {
                            log_msg(
                                &paths,
                                &format!("Webhook listener failed on port {}: {}", port, e),
                            );
                        }
                    }
                }
            }
        }

        // Execute battery level checks outside tasks_lock and TasksFileLock so slow/hung
        // Shizuku `rish` calls never block CLI commands or webhook handlers.
        if !battery_checks.is_empty() && !waiter.wake.is_stop_requested() {
            let current_level = read_battery_level(&paths);
            let _lock = tasks_lock.lock().unwrap_or_else(|e| e.into_inner());
            match TasksFileLock::acquire(&paths)
                .and_then(|flock| load_tasks_locked(&paths, &flock).map(|t| (flock, t)))
            {
                Err(e) => {
                    log_msg(
                        &paths,
                        &format!("Failed updating battery check state: {}", e),
                    );
                    load_error_backoff = Some(now_secs_f64() + 5.0);
                }
                Ok((flock, mut tasks)) => {
                    let check_ts = now_secs_f64();
                    let mut bat_changed = false;
                    for spec in battery_checks {
                        for task in &mut tasks {
                            if task.get_str("id") != Some(spec.task_id.as_str()) {
                                continue;
                            }
                            if !task.get_bool("enabled").unwrap_or(true) {
                                break;
                            }
                            let fired = current_level
                                .map(|lvl| lvl <= spec.below_level)
                                .unwrap_or(false);
                            if let Some(obj) = task.as_obj_mut() {
                                if let Some(Json::Obj(trig)) = obj.get_mut("trigger") {
                                    trig.insert("last_check_ts".into(), Json::Num(check_ts));
                                    bat_changed = true;
                                }
                                if fired {
                                    obj.insert("enabled".into(), Json::Bool(false));
                                }
                            }
                            if fired {
                                to_run.push(task.clone());
                            }
                            break;
                        }
                    }
                    if bat_changed {
                        if let Err(e) = save_tasks_locked(&paths, &tasks, &flock) {
                            log_msg(
                                &paths,
                                &format!("Daemon loop failed saving battery state: {}", e),
                            );
                        }
                    }
                    latest_tasks_for_deadline = Some(tasks);
                }
            }
        }

        // Execute GitHub HTTP polls outside tasks_lock and TasksFileLock so slow network I/O
        // never blocks CLI commands or webhook handlers.
        if !github_polls.is_empty() {
            let mut poll_results = Vec::with_capacity(github_polls.len());
            for spec in github_polls {
                if waiter.wake.is_stop_requested() {
                    break;
                }
                let res = fetch_github_repo_items(&spec.repo, spec.endpoint, spec.token.as_deref());
                poll_results.push((spec, res));
            }

            if !poll_results.is_empty() {
                let _lock = tasks_lock.lock().unwrap_or_else(|e| e.into_inner());
                match TasksFileLock::acquire(&paths)
                    .and_then(|flock| load_tasks_locked(&paths, &flock).map(|t| (flock, t)))
                {
                    Err(e) => {
                        log_msg(
                            &paths,
                            &format!("Failed updating GitHub poll state: {}", e),
                        );
                        load_error_backoff = Some(now_secs_f64() + 5.0);
                    }
                    Ok((flock, mut tasks)) => {
                        let poll_ts = now_secs_f64();
                        let mut gh_changed = false;
                        for (spec, res) in poll_results {
                            for task in &mut tasks {
                                if task.get_str("id") != Some(spec.task_id.as_str()) {
                                    continue;
                                }
                                if !task.get_bool("enabled").unwrap_or(true) {
                                    break;
                                }
                                let mut fired = false;
                                if let Some(obj) = task.as_obj_mut() {
                                    if let Some(Json::Obj(trig)) = obj.get_mut("trigger") {
                                        fired = apply_github_poll_result(
                                            &paths,
                                            trig,
                                            &spec.repo,
                                            spec.endpoint,
                                            res,
                                            poll_ts,
                                        );
                                        gh_changed = true;
                                    }
                                }
                                if fired {
                                    to_run.push(task.clone());
                                }
                                break;
                            }
                        }
                        if gh_changed {
                            if let Err(e) = save_tasks_locked(&paths, &tasks, &flock) {
                                log_msg(
                                    &paths,
                                    &format!("Daemon loop failed saving GitHub state: {}", e),
                                );
                            }
                        }
                        latest_tasks_for_deadline = Some(tasks);
                    }
                }
            }
        }

        for task in to_run {
            execute_task_async(
                paths.clone(),
                task,
                Arc::clone(&running),
                Arc::clone(&tasks_lock),
                &workers,
            );
        }

        if waiter.wake.is_stop_requested() {
            break;
        }

        let next_deadline = if let Some(backoff) = load_error_backoff {
            Some(backoff)
        } else if let Some(ref tasks) = latest_tasks_for_deadline {
            compute_next_deadline_secs(
                tasks,
                now_secs_f64(),
                &paths.tasks_file,
                &watch_sync.reliably_watched_targets,
                &watch_last_poll,
            )
        } else {
            None
        };

        let poll_counter = metrics.map(|m| &m.poll_calls);
        pending_fs_events = match waiter.wait_until(next_deadline, now_secs_f64, poll_counter) {
            watcher::WakeReason::Stop => break,
            watcher::WakeReason::Reload => {
                log_msg(&paths, "Received SIGHUP; reloading tasks and watchers.");
                watcher::FsWakeEvents {
                    tasks_changed: true,
                    all_watch_files_dirty: true,
                    watches_need_resync: true,
                    ..Default::default()
                }
            }
            watcher::WakeReason::FsEvents(ev) => ev,
            watcher::WakeReason::Deadline
            | watcher::WakeReason::FallbackTick
            | watcher::WakeReason::PollError => watcher::FsWakeEvents::default(),
        };
    }

    // Stop all pollable webhook listeners cleanly so bound ports are released before exit.
    for (_, handle) in webhook_listeners.drain() {
        handle.stop_and_join();
    }

    // Join in-flight task workers up to a bounded grace timeout so finished workers persist
    // state cleanly and do not leave orphaned tasks.json.<pid>.tmp files behind.
    let remaining_workers = workers.join_bounded(SHUTDOWN_WORKER_JOIN_TIMEOUT);
    if remaining_workers == 0 {
        let _ = fs::remove_file(save_tasks_atomic_path(&paths.tasks_file, process::id()));
    } else {
        log_msg(
            &paths,
            &format!(
                "Daemon exiting with {} worker(s) still running past shutdown grace timeout.",
                remaining_workers
            ),
        );
    }

    remove_own_pid_file(&paths);
    log_msg(&paths, "Paragrav background micro-daemon stopped.");
}

fn cmd_start(paths: &Paths, foreground: bool) {
    if let Some(pid) = get_running_pid(paths) {
        println!("[agy-daemon] Daemon is already running (PID: {}).", pid);
        return;
    }

    let _ = fs::create_dir_all(&paths.config_dir);

    if foreground {
        println!(
            "[agy-daemon] Running in foreground (PID: {}). Press Ctrl+C to exit.",
            process::id()
        );
        let _ = fs::write(&paths.pid_file, process::id().to_string());
        daemon_loop(paths.clone());
        return;
    }

    println!("[agy-daemon] Starting background daemon...");
    let exe = match env::current_exe() {
        Ok(p) => p,
        Err(e) => {
            eprintln!("[agy-daemon] Cannot resolve executable path: {}", e);
            process::exit(1);
        }
    };

    let mut cmd = Command::new(exe);
    cmd.arg("--daemon-child").stdin(Stdio::null());
    if let Ok(logf) = OpenOptions::new()
        .create(true)
        .append(true)
        .open(&paths.log_file)
    {
        match logf.try_clone() {
            Ok(logf_err) => {
                cmd.stdout(Stdio::from(logf)).stderr(Stdio::from(logf_err));
            }
            Err(_) => {
                cmd.stdout(Stdio::from(logf)).stderr(Stdio::null());
            }
        }
    } else {
        cmd.stdout(Stdio::null()).stderr(Stdio::null());
    }

    // SAFETY: `setsid()` is async-signal-safe and detaches the daemon child into a new session.
    unsafe {
        cmd.pre_exec(|| {
            setsid();
            Ok(())
        });
    }

    match cmd.spawn() {
        Ok(child) => {
            let _ = fs::write(&paths.pid_file, child.id().to_string());
            drop(child);
        }
        Err(e) => {
            eprintln!("[agy-daemon] Failed to spawn daemon: {}", e);
            process::exit(1);
        }
    }
}

fn cmd_stop(paths: &Paths) {
    let Some(pid) = read_pid_file(paths) else {
        let _ = fs::remove_file(&paths.pid_file);
        println!("[agy-daemon] Daemon is not running.");
        return;
    };

    if unsafe { kill(pid, 0) != 0 } {
        let _ = fs::remove_file(&paths.pid_file);
        println!("[agy-daemon] Daemon is not running.");
        return;
    }

    if !is_agy_daemon_pid(pid) {
        let _ = fs::remove_file(&paths.pid_file);
        println!(
            "[agy-daemon] Stale PID {} does not belong to agy-daemon; refusing to signal.",
            pid
        );
        return;
    }

    println!("[agy-daemon] Stopping daemon (PID: {})...", pid);
    unsafe {
        kill(pid, 15); // SIGTERM
    }
    let mut alive = true;
    // Check rapidly at first since the event-driven daemon exits in <10ms on SIGTERM,
    // while keeping the full ~3s grace window before escalating to SIGKILL.
    for attempt in 0..48 {
        let wait_ms = if attempt < 20 { 10 } else { 100 };
        thread::sleep(Duration::from_millis(wait_ms));
        if unsafe { kill(pid, 0) != 0 } || !is_agy_daemon_pid(pid) {
            alive = false;
            break;
        }
    }
    if alive && is_agy_daemon_pid(pid) {
        println!("[agy-daemon] Force killing unresponsive daemon...");
        unsafe {
            kill(pid, 9); // SIGKILL
        }
    }
    let _ = fs::remove_file(&paths.pid_file);
    println!("[agy-daemon] Daemon stopped.");
}

fn cmd_status(paths: &Paths) {
    let pid = get_running_pid(paths);
    let tasks_res = TasksFileLock::acquire(paths)
        .and_then(|flock| load_tasks_locked(paths, &flock));
    let (tasks, load_err) = match tasks_res {
        Ok(t) => (t, None),
        Err(e) => (Vec::new(), Some(e)),
    };
    let active_count = tasks
        .iter()
        .filter(|t| t.get_bool("enabled").unwrap_or(true))
        .count();

    println!("--------------------------------------------------");
    println!(" Paragrav Autonomous Background Daemon (v2)");
    println!("--------------------------------------------------");
    if let Some(p) = pid {
        println!("Status:       RUNNING (PID: {})", p);
    } else {
        println!("Status:       STOPPED");
    }
    if let Some(err) = load_err {
        println!("Tasks:        ERROR ({})", err);
    } else {
        println!("Tasks:        {} active / {} total", active_count, tasks.len());
    }
    println!("Config Dir:   {}", paths.config_dir.display());
    println!("Tasks File:   {}", paths.tasks_file.display());
    println!("Log File:     {}", paths.log_file.display());
    println!("--------------------------------------------------");
    if let Ok(raw) = fs::read_to_string(&paths.log_file) {
        println!("Recent logs:");
        let lines: Vec<&str> = raw.lines().collect();
        let start = lines.len().saturating_sub(5);
        for line in &lines[start..] {
            println!("  {}", line);
        }
    }
}

fn generate_hex_token() -> String {
    let mut bytes = [0u8; 24];
    let got_urandom = File::open("/dev/urandom")
        .and_then(|mut f| f.read_exact(&mut bytes))
        .is_ok();
    if !got_urandom {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .map(|d| d.as_nanos())
            .unwrap_or(0);
        let seq = TOKEN_FALLBACK_SEQ.fetch_add(1, Ordering::Relaxed);
        let mut state = (nanos as u64)
            ^ ((nanos >> 64) as u64).rotate_left(17)
            ^ (process::id() as u64).rotate_left(32)
            ^ seq.wrapping_mul(0x9E37_79B9_7F4A_7C15);
        for chunk in bytes.as_chunks_mut::<8>().0 {
            state = state.wrapping_add(0x9E37_79B9_7F4A_7C15);
            let mut z = state;
            z = (z ^ (z >> 30)).wrapping_mul(0xBF58_476D_1CE4_E5B9);
            z = (z ^ (z >> 27)).wrapping_mul(0x94D0_49BB_1331_11EB);
            z ^= z >> 31;
            *chunk = z.to_le_bytes();
        }
    }
    let mut out = String::with_capacity(48);
    for b in bytes {
        out.push_str(&format!("{:02x}", b));
    }
    out
}

fn cmd_task_add(paths: &Paths, args: &[String]) {
    let mut name = None;
    let mut command = String::new();
    let mut prompt = String::new();
    let mut project = String::new();
    let mut convo_id = env::var("AGY_CONVERSATION_ID").unwrap_or_default();
    let mut delay = None;
    let mut interval = None;
    let mut cron_expr = None;
    let mut github_pr = None;
    let mut github_issue = None;
    let mut watch_file = None;
    let mut battery_below = None;
    let mut webhook_port = None;
    let mut webhook_token = None;
    let mut wake_app = false;
    let mut json_out = false;

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--name" if i + 1 < args.len() => {
                i += 1;
                name = Some(args[i].clone());
            }
            "--command" if i + 1 < args.len() => {
                i += 1;
                command = args[i].clone();
            }
            "--prompt" if i + 1 < args.len() => {
                i += 1;
                prompt = args[i].clone();
            }
            "--project" if i + 1 < args.len() => {
                i += 1;
                project = args[i].clone();
            }
            "--conversation-id" if i + 1 < args.len() => {
                i += 1;
                convo_id = args[i].clone();
            }
            "--delay" if i + 1 < args.len() => {
                i += 1;
                delay = Some(args[i].clone());
            }
            "--interval" if i + 1 < args.len() => {
                i += 1;
                interval = Some(args[i].clone());
            }
            "--cron" if i + 1 < args.len() => {
                i += 1;
                cron_expr = Some(args[i].clone());
            }
            "--github-pr" if i + 1 < args.len() => {
                i += 1;
                github_pr = Some(args[i].clone());
            }
            "--github-issue" if i + 1 < args.len() => {
                i += 1;
                github_issue = Some(args[i].clone());
            }
            "--watch-file" if i + 1 < args.len() => {
                i += 1;
                watch_file = Some(args[i].clone());
            }
            "--battery-below" if i + 1 < args.len() => {
                i += 1;
                battery_below = Some(args[i].clone());
            }
            "--webhook-port" if i + 1 < args.len() => {
                i += 1;
                webhook_port = Some(args[i].clone());
            }
            "--webhook-token" if i + 1 < args.len() => {
                i += 1;
                webhook_token = Some(args[i].clone());
            }
            "--wake-app" => wake_app = true,
            "--json" => json_out = true,
            _ => {}
        }
        i += 1;
    }

    let now = now_secs_f64();
    let mut trig = BTreeMap::new();
    if let Some(d) = delay {
        let sec = cron::parse_duration(&d).unwrap_or(60) as f64;
        trig.insert("type".into(), Json::Str("delay".into()));
        trig.insert("run_at".into(), Json::Num(now + sec));
        trig.insert("delay_sec".into(), Json::Num(sec));
    } else if let Some(iv) = interval.clone().filter(|_| github_pr.is_none() && github_issue.is_none() && watch_file.is_none() && battery_below.is_none()) {
        let sec = cron::parse_duration(&iv).unwrap_or(300) as f64;
        trig.insert("type".into(), Json::Str("interval".into()));
        trig.insert("interval_sec".into(), Json::Num(sec));
        trig.insert("last_run".into(), Json::Num(now));
    } else if let Some(c) = cron_expr {
        trig.insert("type".into(), Json::Str("cron".into()));
        trig.insert("cron".into(), Json::Str(c.trim().to_string()));
        trig.insert("last_cron_min".into(), Json::Num(0.0));
    } else if let Some(repo) = github_pr {
        let sec = cron::parse_duration(interval.as_deref().unwrap_or("180s")).unwrap_or(180) as f64;
        trig.insert("type".into(), Json::Str("github_pr".into()));
        trig.insert("repo".into(), Json::Str(repo));
        trig.insert("interval_sec".into(), Json::Num(sec));
    } else if let Some(repo) = github_issue {
        let sec = cron::parse_duration(interval.as_deref().unwrap_or("180s")).unwrap_or(180) as f64;
        trig.insert("type".into(), Json::Str("github_issue".into()));
        trig.insert("repo".into(), Json::Str(repo));
        trig.insert("interval_sec".into(), Json::Num(sec));
    } else if let Some(wf) = watch_file {
        let abs = fs::canonicalize(&wf).unwrap_or_else(|_| PathBuf::from(&wf));
        let sec = cron::parse_duration(interval.as_deref().unwrap_or("15s")).unwrap_or(15) as f64;
        trig.insert("type".into(), Json::Str("watch_file".into()));
        trig.insert("path".into(), Json::Str(abs.to_string_lossy().into_owned()));
        trig.insert("interval_sec".into(), Json::Num(sec));
    } else if let Some(bat) = battery_below {
        let lvl: i64 = bat.parse().unwrap_or(15);
        let sec = cron::parse_duration(interval.as_deref().unwrap_or("300s")).unwrap_or(300) as f64;
        trig.insert("type".into(), Json::Str("battery".into()));
        trig.insert("below_level".into(), Json::Num(lvl as f64));
        trig.insert("interval_sec".into(), Json::Num(sec));
    } else if let Some(wp) = webhook_port {
        let port: u16 = wp.parse::<u16>().ok().filter(|&p| p > 0).unwrap_or(45199);
        let tok = webhook_token.unwrap_or_else(generate_hex_token);
        trig.insert("type".into(), Json::Str("webhook".into()));
        trig.insert("port".into(), Json::Num(port as f64));
        trig.insert("token".into(), Json::Str(tok));
    } else {
        let msg = "Missing trigger. Provide --delay, --interval, --cron, --github-pr, --github-issue, --watch-file, --battery-below, or --webhook-port";
        if json_out {
            println!("{{\"error\": \"{}\"}}", msg);
        } else {
            println!("[agy-daemon] error: {}", msg);
        }
        process::exit(1);
    }

    let base_id = format!("task_{}", (now_millis() % 1_000_000) as u64);
    let save_res = TasksFileLock::acquire(paths).and_then(|flock| {
        let mut tasks = load_tasks_locked(paths, &flock)?;
        let mut task_id = base_id.clone();
        let mut suffix = 1u64;
        while tasks.iter().any(|t| t.get_str("id") == Some(task_id.as_str())) {
            task_id = format!("{}_{}", base_id, suffix);
            suffix += 1;
        }
        let task_name = name.clone().unwrap_or_else(|| task_id.clone());

        let mut obj = BTreeMap::new();
        obj.insert("id".into(), Json::Str(task_id.clone()));
        obj.insert("name".into(), Json::Str(task_name.clone()));
        obj.insert("command".into(), Json::Str(command));
        obj.insert("prompt".into(), Json::Str(prompt));
        obj.insert("project".into(), Json::Str(project));
        obj.insert("conversation_id".into(), Json::Str(convo_id));
        obj.insert("wake_app".into(), Json::Bool(wake_app));
        obj.insert("trigger".into(), Json::Obj(trig.clone()));
        obj.insert("enabled".into(), Json::Bool(true));
        obj.insert("created_at".into(), Json::Num(now));

        let new_task = Json::Obj(obj);
        tasks.push(new_task.clone());
        save_tasks_locked(paths, &tasks, &flock)?;
        Ok((task_id, task_name, new_task))
    });
    let (task_id, task_name, new_task) = match save_res {
        Ok(v) => v,
        Err(err) => {
            if json_out {
                let mut out = BTreeMap::new();
                out.insert("status".into(), Json::Str("error".into()));
                out.insert("error".into(), Json::Str(err));
                println!("{}", Json::Obj(out).to_pretty_string());
            } else {
                eprintln!("[agy-daemon] error: {}", err);
            }
            process::exit(1);
        }
    };

    if json_out {
        let mut out = BTreeMap::new();
        out.insert("status".into(), Json::Str("success".into()));
        out.insert("task".into(), new_task);
        println!("{}", Json::Obj(out).to_pretty_string());
    } else {
        println!("[agy-daemon] Task added: {} (ID: {})", task_name, task_id);
        if trig.get("type").and_then(|v| v.as_str()) == Some("webhook") {
            let port = trig.get("port").and_then(|v| v.as_i64()).unwrap_or(45199);
            let tok = trig.get("token").and_then(|v| v.as_str()).unwrap_or("");
            println!("[agy-daemon] POST http://127.0.0.1:{}/", port);
            println!("[agy-daemon] Include header X-AGY-Token: {}", tok);
        }
    }
}

fn cmd_task_list(paths: &Paths, args: &[String]) {
    let json_out = args.iter().any(|a| a == "--json");
    let active_only = args.iter().any(|a| a == "--active-only");
    let mut tasks = match TasksFileLock::acquire(paths)
        .and_then(|flock| load_tasks_locked(paths, &flock))
    {
        Ok(t) => t,
        Err(err) => {
            if json_out {
                let mut out = BTreeMap::new();
                out.insert("status".into(), Json::Str("error".into()));
                out.insert("error".into(), Json::Str(err));
                println!("{}", Json::Obj(out).to_pretty_string());
            } else {
                eprintln!("[agy-daemon] error: {}", err);
            }
            process::exit(1);
        }
    };
    if active_only {
        tasks.retain(|t| t.get_bool("enabled").unwrap_or(true));
    }
    if json_out {
        println!("{}", Json::Arr(tasks).to_pretty_string());
        return;
    }
    println!("Total scheduled tasks: {}", tasks.len());
    for t in &tasks {
        let id = t.get_str("id").unwrap_or("");
        let name = t.get_str("name").unwrap_or("");
        let status = if t.get_bool("enabled").unwrap_or(false) {
            "Active"
        } else {
            "Disabled"
        };
        let last_st = t.get_str("last_run_status").unwrap_or("never");
        let ttype = t
            .get("trigger")
            .and_then(|tr| tr.get_str("type"))
            .unwrap_or("unknown");
        println!("- [{}] {} | Status: {} | Last: {}", id, name, status, last_st);
        println!("  Trigger: {}", ttype);
        if let Some(c) = t.get_str("command").filter(|s| !s.is_empty()) {
            println!("  Command: {}", c);
        }
        if let Some(p) = t.get_str("prompt").filter(|s| !s.is_empty()) {
            println!("  AI Prompt: {}", p);
        }
        if let Some(pr) = t.get_str("project").filter(|s| !s.is_empty()) {
            println!("  Project: {}", pr);
        }
    }
}

fn run_task_now(paths: &Paths, target: &str, json_out: bool) -> Result<Option<bool>, String> {
    let task_clone = {
        let flock = TasksFileLock::acquire(paths)?;
        let tasks = load_tasks_locked(paths, &flock)?;
        tasks
            .into_iter()
            .find(|t| t.get_str("id") == Some(target) || t.get_str("name") == Some(target))
    };

    let Some(task) = task_clone else {
        return Ok(None);
    };

    let task_id = task.get_str("id").unwrap_or("").to_string();
    if !json_out {
        println!("[agy-daemon] Triggering immediate run for task [{}]...", task_id);
    }
    let lock = Arc::new(Mutex::new(()));
    let success = execute_task_sync(paths, &task, &lock);
    if json_out {
        let mut out = BTreeMap::new();
        out.insert(
            "status".into(),
            Json::Str(if success { "completed" } else { "failed" }.into()),
        );
        out.insert("id".into(), Json::Str(task_id));
        println!("{}", Json::Obj(out).to_pretty_string());
    }
    Ok(Some(success))
}

fn cmd_task_modify(paths: &Paths, args: &[String], mode: &str) {
    let json_out = args.iter().any(|a| a == "--json");
    let target = args
        .iter()
        .find(|a| !a.starts_with('-'))
        .map(|s| s.as_str())
        .unwrap_or("");
    if target.is_empty() {
        eprintln!("[agy-daemon] Missing task id or name");
        process::exit(1);
    }

    if mode == "run-now" {
        match run_task_now(paths, target, json_out) {
            Ok(Some(_)) => return,
            Ok(None) => {
                let msg = format!("Task not found: {}", target);
                if json_out {
                    let mut out = BTreeMap::new();
                    out.insert("status".into(), Json::Str("error".into()));
                    out.insert("message".into(), Json::Str(msg));
                    println!("{}", Json::Obj(out).to_pretty_string());
                } else {
                    println!("[agy-daemon] {}", msg);
                }
                return;
            }
            Err(err) => {
                if json_out {
                    let mut out = BTreeMap::new();
                    out.insert("status".into(), Json::Str("error".into()));
                    out.insert("error".into(), Json::Str(err));
                    println!("{}", Json::Obj(out).to_pretty_string());
                } else {
                    eprintln!("[agy-daemon] error: {}", err);
                }
                process::exit(1);
            }
        }
    }

    if mode == "logs" {
        let task_res = TasksFileLock::acquire(paths).and_then(|flock| {
            let tasks = load_tasks_locked(paths, &flock)?;
            Ok(tasks
                .into_iter()
                .find(|t| t.get_str("id") == Some(target) || t.get_str("name") == Some(target)))
        });
        match task_res {
            Ok(Some(t)) => {
                println!(
                    "Task: {} [{}]",
                    t.get_str("name").unwrap_or(""),
                    t.get_str("id").unwrap_or("")
                );
                println!(
                    "Last Status:   {}",
                    t.get_str("last_run_status").unwrap_or("none")
                );
                println!(
                    "Last Duration: {}s",
                    t.get_f64("last_run_duration").unwrap_or(0.0) as i64
                );
                let ts_str = t
                    .get_f64("last_run_ts")
                    .map(|v| cron::format_timestamp(v as i64))
                    .unwrap_or_else(|| "never".to_string());
                println!("Last Run Time: {}", ts_str);
                println!("Last Output:");
                println!(
                    "{}",
                    t.get_str("last_output")
                        .unwrap_or("(no output recorded)")
                );
                return;
            }
            Ok(None) => {
                let msg = format!("Task not found: {}", target);
                if json_out {
                    println!("{{\"status\":\"error\",\"message\":{}}}", json::escape_str(&msg));
                } else {
                    println!("[agy-daemon] {}", msg);
                }
                return;
            }
            Err(err) => {
                if json_out {
                    let mut out = BTreeMap::new();
                    out.insert("status".into(), Json::Str("error".into()));
                    out.insert("error".into(), Json::Str(err));
                    println!("{}", Json::Obj(out).to_pretty_string());
                } else {
                    eprintln!("[agy-daemon] error: {}", err);
                }
                process::exit(1);
            }
        }
    }

    let mod_res = TasksFileLock::acquire(paths).and_then(|flock| {
        let mut tasks = load_tasks_locked(paths, &flock)?;
        let mut found = false;

        if mode == "remove" {
            let before = tasks.len();
            tasks.retain(|t| t.get_str("id") != Some(target) && t.get_str("name") != Some(target));
            found = tasks.len() < before;
        } else {
            for t in &mut tasks {
                if t.get_str("id") == Some(target) || t.get_str("name") == Some(target) {
                    found = true;
                    if mode == "pause" {
                        if let Some(obj) = t.as_obj_mut() {
                            obj.insert("enabled".into(), Json::Bool(false));
                        }
                    } else if mode == "resume" {
                        if let Some(obj) = t.as_obj_mut() {
                            obj.insert("enabled".into(), Json::Bool(true));
                            obj.insert("executed".into(), Json::Bool(false));
                        }
                    }
                    break;
                }
            }
        }

        if found {
            save_tasks_locked(paths, &tasks, &flock)?;
        }
        Ok(found)
    });

    match mod_res {
        Ok(true) => {
            let msg = format!("Task {}d: {}", mode, target);
            if json_out {
                println!("{{\"status\":\"success\",\"message\":{}}}", json::escape_str(&msg));
            } else {
                println!("[agy-daemon] {}", msg);
            }
        }
        Ok(false) => {
            let msg = format!("Task not found: {}", target);
            if json_out {
                println!("{{\"status\":\"error\",\"message\":{}}}", json::escape_str(&msg));
            } else {
                println!("[agy-daemon] {}", msg);
            }
        }
        Err(err) => {
            if json_out {
                let mut out = BTreeMap::new();
                out.insert("status".into(), Json::Str("error".into()));
                out.insert("error".into(), Json::Str(err));
                println!("{}", Json::Obj(out).to_pretty_string());
            } else {
                eprintln!("[agy-daemon] error: {}", err);
            }
            process::exit(1);
        }
    }
}

fn print_help() {
    println!(
        "agy-daemon - Paragrav Autonomous Background Daemon & Task Manager (Rust)\n\
         Usage:\n\
           agy-daemon start [--foreground|-f]\n\
           agy-daemon stop | restart | status\n\
           agy-daemon task add|list|remove|pause|resume|run-now|logs [options]\n\
           agy-daemon add|list|remove|clear [options]\n\
           agy-daemon --version | -V | --help | -h\n\
         \n\
         Environment:\n\
           AGY_TASK_TIMEOUT_SECS   Watchdog limit per task execution (default 3600).\n\
                                   A task that exceeds it is killed together with its\n\
                                   process group and reported as \"timeout\".\n\
                                   0 disables the watchdog."
    );
}

pub(crate) fn main() {
    let paths = Paths::resolve();
    let args: Vec<String> = env::args().skip(1).collect();
    if args.is_empty() {
        print_help();
        return;
    }

    match args[0].as_str() {
        "--version" | "-V" => {
            println!("agy-daemon {}", env!("CARGO_PKG_VERSION"));
        }
        "--help" | "-h" | "help" => {
            print_help();
        }
        "--daemon-child" => {
            let mut daemon_paths = paths;
            daemon_paths.is_daemon_child = true;
            let _ = fs::create_dir_all(&daemon_paths.config_dir);
            let _ = fs::write(&daemon_paths.pid_file, process::id().to_string());
            daemon_loop(daemon_paths);
        }
        "start" => {
            let fg = args[1..].iter().any(|a| a == "--foreground" || a == "-f");
            cmd_start(&paths, fg);
        }
        "stop" => cmd_stop(&paths),
        "restart" => {
            cmd_stop(&paths);
            thread::sleep(Duration::from_millis(100));
            cmd_start(&paths, false);
        }
        "status" => cmd_status(&paths),
        "add" => cmd_task_add(&paths, &args[1..]),
        "list" => cmd_task_list(&paths, &args[1..]),
        "remove" => cmd_task_modify(&paths, &args[1..], "remove"),
        "clear" => {
            let clear_res = TasksFileLock::acquire(&paths)
                .and_then(|flock| save_tasks_locked(&paths, &[], &flock));
            if let Err(err) = clear_res {
                eprintln!("[agy-daemon] error: {}", err);
                process::exit(1);
            }
            if args[1..].iter().any(|a| a == "--json") {
                println!("{{\"status\":\"cleared\"}}");
            } else {
                println!("[agy-daemon] All scheduled tasks cleared.");
            }
        }
        "task" => {
            let sub = args.get(1).map(|s| s.as_str()).unwrap_or("");
            let rest = if args.len() > 2 { &args[2..] } else { &[][..] };
            match sub {
                "add" => cmd_task_add(&paths, rest),
                "list" => cmd_task_list(&paths, rest),
                "remove" => cmd_task_modify(&paths, rest, "remove"),
                "pause" => cmd_task_modify(&paths, rest, "pause"),
                "resume" => cmd_task_modify(&paths, rest, "resume"),
                "run-now" => cmd_task_modify(&paths, rest, "run-now"),
                "logs" => cmd_task_modify(&paths, rest, "logs"),
                _ => print_help(),
            }
        }
        _ => print_help(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn test_shell() -> String {
        if Path::new("/system/bin/sh").is_file() {
            "/system/bin/sh".to_string()
        } else {
            "/bin/sh".to_string()
        }
    }

    #[test]
    fn task_timeout_defaults_and_env_override() {
        // Default applies when the variable is absent.
        env::remove_var(TASK_TIMEOUT_ENV);
        assert_eq!(task_timeout(), Some(Duration::from_secs(DEFAULT_TASK_TIMEOUT_SECS)));

        // Explicit seconds win.
        env::set_var(TASK_TIMEOUT_ENV, "45");
        assert_eq!(task_timeout(), Some(Duration::from_secs(45)));

        // 0 disables the watchdog; junk falls back to the default.
        env::set_var(TASK_TIMEOUT_ENV, "0");
        assert_eq!(task_timeout(), None);
        env::set_var(TASK_TIMEOUT_ENV, "not-a-number");
        assert_eq!(task_timeout(), Some(Duration::from_secs(DEFAULT_TASK_TIMEOUT_SECS)));
        env::set_var(TASK_TIMEOUT_ENV, "  ");
        assert_eq!(task_timeout(), Some(Duration::from_secs(DEFAULT_TASK_TIMEOUT_SECS)));
        env::remove_var(TASK_TIMEOUT_ENV);
    }

    #[test]
    fn run_with_timeout_collects_output_and_status() {
        let mut cmd = Command::new(test_shell());
        cmd.args(["-c", "echo out; echo err 1>&2; exit 3"]);
        let res = run_with_timeout(&mut cmd, Some(Duration::from_secs(30)));
        assert!(!res.timed_out);
        assert!(!res.success);
        assert!(res.output.contains("out"), "output: {}", res.output);
        assert!(res.output.contains("err"), "output: {}", res.output);
    }

    #[test]
    fn run_with_timeout_kills_stuck_task_and_reports_timeout() {
        let mut cmd = Command::new(test_shell());
        // A task that would never finish on its own.
        cmd.args(["-c", "echo started; exec sleep 120"]);
        let start = Instant::now();
        let res = run_with_timeout(&mut cmd, Some(Duration::from_millis(300)));
        let elapsed = start.elapsed();
        assert!(res.timed_out, "task should have been killed");
        assert!(!res.success);
        assert!(elapsed < Duration::from_secs(10), "took {:?}", elapsed);
        assert!(res.output.contains("started"), "output: {}", res.output);
        assert!(res.output.contains("[TIMEOUT]"), "output: {}", res.output);
    }

    #[test]
    fn run_with_timeout_leaves_no_orphan_and_allows_next_task() {
        let marker = env::temp_dir().join(format!("agy_daemon_watchdog_{}", process::id()));
        let _ = fs::remove_file(&marker);
        let marker_str = marker.to_string_lossy().into_owned();

        // The shell backgrounds a grandchild that would write the marker after
        // 3s; killing the process group must prevent that write.
        let mut cmd = Command::new(test_shell());
        cmd.args(["-c", &format!("( sleep 3; echo leaked > '{}' ) & sleep 120", marker_str)]);
        let res = run_with_timeout(&mut cmd, Some(Duration::from_millis(300)));
        assert!(res.timed_out);

        thread::sleep(Duration::from_secs(4));
        assert!(!marker.exists(), "grandchild survived the watchdog kill");
        let _ = fs::remove_file(&marker);

        // A subsequent task still runs normally after the timeout.
        let mut next = Command::new(test_shell());
        next.args(["-c", "echo after-ok"]);
        let ok = run_with_timeout(&mut next, Some(Duration::from_secs(30)));
        assert!(!ok.timed_out);
        assert!(ok.success, "next task failed: {}", ok.output);
        assert!(ok.output.contains("after-ok"));
    }

    #[test]
    fn validates_android_app_id_strictly() {
        assert!(is_valid_android_app_id("com.paragrav"));
        assert!(is_valid_android_app_id("com.paragrav.dev"));
        assert!(is_valid_android_app_id("org.example_1.app2"));

        assert!(!is_valid_android_app_id(""));
        assert!(!is_valid_android_app_id("com"));
        assert!(!is_valid_android_app_id(".com.paragrav"));
        assert!(!is_valid_android_app_id("com.paragrav."));
        assert!(!is_valid_android_app_id("com..agy"));
        assert!(!is_valid_android_app_id("1com.paragrav"));
        assert!(!is_valid_android_app_id("com.1agy"));
        assert!(!is_valid_android_app_id("com.paragrav-dev"));
        assert!(!is_valid_android_app_id("com.paragrav; id"));
        assert!(!is_valid_android_app_id("$(touch /tmp/x)"));
        assert!(!is_valid_android_app_id("`id`"));
        assert!(!is_valid_android_app_id("com.paragrav\nid"));
        assert!(!is_valid_android_app_id("com.paragrav'$(id)'"));
    }

    #[test]
    fn resolve_and_wake_cmd_reject_malicious_app_ids() {
        let prefix = Path::new("/data/user/0/com.paragrav/files/usr");
        assert_eq!(resolve_app_id(Some("com.paragrav.dev"), None, prefix), "com.paragrav.dev");
        assert_eq!(
            resolve_app_id(Some("com.paragrav; id"), Some("com.paragrav.dev"), prefix),
            "com.paragrav.dev"
        );
        assert_eq!(
            resolve_app_id(Some("$(touch /tmp/x)"), Some("bad;id"), prefix),
            "com.paragrav"
        );
        assert_eq!(
            resolve_app_id(Some("com.paragrav; id"), None, Path::new("/tmp/custom/usr")),
            ""
        );

        assert_eq!(
            build_wake_am_cmd("com.paragrav").as_deref(),
            Some("am start -a android.intent.action.MAIN -c android.intent.category.LAUNCHER -p 'com.paragrav'")
        );
        assert_eq!(
            build_wake_am_cmd("com.paragrav.dev").as_deref(),
            Some("am start -a android.intent.action.MAIN -c android.intent.category.LAUNCHER -p 'com.paragrav.dev'")
        );
        assert_eq!(build_wake_am_cmd("com.paragrav; id"), None);
        assert_eq!(build_wake_am_cmd("$(touch /tmp/x)"), None);
        assert_eq!(build_wake_am_cmd(""), None);
    }

    #[test]
    fn shell_quote_handles_special_chars() {
        assert_eq!(shell_quote("com.paragrav"), "'com.paragrav'");
        assert_eq!(shell_quote("a'b"), "'a'\\''b'");
        assert_eq!(shell_quote("$(id)`id`;\n"), "'$(id)`id`;\n'");
    }

    static TEST_DIR_SEQ: AtomicUsize = AtomicUsize::new(0);

    #[cfg(all(target_os = "linux", not(target_os = "android")))]
    fn shm_allows_exec() -> bool {
        if let Ok(mounts) = fs::read_to_string("/proc/self/mounts") {
            for line in mounts.lines() {
                let mut parts = line.split_whitespace();
                let _src = parts.next();
                let Some(target) = parts.next() else {
                    continue;
                };
                let _fstype = parts.next();
                let Some(opts) = parts.next() else {
                    continue;
                };
                if target == "/dev/shm" {
                    return !opts.split(',').any(|o| o == "noexec");
                }
            }
        }
        true
    }

    fn create_test_root_dir(tag: &str) -> PathBuf {
        let seq = TEST_DIR_SEQ.fetch_add(1, Ordering::Relaxed);
        let dir_name = format!(
            "agy_daemon_test_{}_{}_{}_{}",
            tag,
            process::id(),
            now_millis(),
            seq
        );
        // On non-Android Linux CI runners (e.g. GitHub Actions Ubuntu), `/tmp` is often
        // on a shared ext4 disk where concurrent `f.sync_all()` + `dir.sync_all()` calls
        // in `save_tasks_locked` can stall for multiple seconds under journal contention.
        // Prefer `/dev/shm` (RAM-backed tmpfs with reliable inotify/flock) when available.
        #[cfg(all(target_os = "linux", not(target_os = "android")))]
        {
            let shm = Path::new("/dev/shm");
            if shm.is_dir() {
                let candidate = shm.join(&dir_name);
                if fs::create_dir_all(&candidate).is_ok() {
                    return candidate;
                }
            }
        }
        let fallback = env::temp_dir().join(&dir_name);
        let _ = fs::create_dir_all(&fallback);
        fallback
    }

    fn wait_for_file_content(path: &Path, expected: &str, timeout: Duration) -> bool {
        let start = Instant::now();
        while start.elapsed() < timeout {
            if let Ok(content) = fs::read_to_string(path) {
                if content == expected {
                    return true;
                }
            }
            thread::sleep(Duration::from_millis(15));
        }
        false
    }

    fn make_test_paths(tag: &str) -> (PathBuf, Paths) {
        let root = create_test_root_dir(tag);
        let config_dir = root.join("daemon");
        let _ = fs::create_dir_all(&config_dir);
        let bash_bin = env::var("PREFIX")
            .ok()
            .map(|p| PathBuf::from(p).join("bin/bash"))
            .filter(|p| p.is_file())
            .or_else(|| {
                let p = PathBuf::from("/bin/sh");
                p.is_file().then_some(p)
            })
            .unwrap_or_else(|| PathBuf::from("/system/bin/sh"));
        let notify_bin = env::var("PREFIX")
            .ok()
            .map(|p| PathBuf::from(p).join("bin/true"))
            .filter(|p| p.is_file())
            .or_else(|| {
                let p = PathBuf::from("/system/bin/true");
                p.is_file().then_some(p)
            })
            .or_else(|| {
                let p = PathBuf::from("/bin/true");
                p.is_file().then_some(p)
            })
            .unwrap_or_else(|| root.join("usr/bin/nonexistent-notify"));
        let paths = Paths {
            prefix: root.join("usr"),
            home: root.clone(),
            app_id: "com.paragrav".to_string(),
            rish_bin: root.join("usr/bin/rish"),
            bash_bin,
            notify_bin,
            tasks_file: config_dir.join("tasks.json"),
            tasks_lock_file: config_dir.join("tasks.lock"),
            log_file: config_dir.join("daemon.log"),
            pid_file: config_dir.join("daemon.pid"),
            config_dir,
            is_daemon_child: false,
        };
        (root, paths)
    }

    #[test]
    fn corrupt_tasks_json_is_backed_up_and_not_wiped() {
        let (root, paths) = make_test_paths("corrupt");
        let bad_payload = "{ this is not valid json !!!";
        fs::write(&paths.tasks_file, bad_payload).unwrap();

        let flock = TasksFileLock::acquire(&paths).unwrap();
        let err = load_tasks_locked(&paths, &flock).unwrap_err();
        assert!(err.contains("Corrupt"), "unexpected err: {}", err);
        assert!(err.contains("refusing to wipe"), "unexpected err: {}", err);

        // Original tasks.json must remain untouched (not overwritten with []).
        assert_eq!(fs::read_to_string(&paths.tasks_file).unwrap(), bad_payload);

        // A tasks.json.corrupt.<ts> backup must exist with identical contents.
        let backups: Vec<PathBuf> = fs::read_dir(&paths.config_dir)
            .unwrap()
            .flatten()
            .map(|e| e.path())
            .filter(|p| {
                p.file_name()
                    .and_then(|n| n.to_str())
                    .map(|n| n.starts_with("tasks.json.corrupt."))
                    .unwrap_or(false)
            })
            .collect();
        assert_eq!(backups.len(), 1, "expected 1 corrupt backup, got {:?}", backups);
        assert_eq!(fs::read_to_string(&backups[0]).unwrap(), bad_payload);

        // Repeated load must not spam duplicate backups for identical corrupt content.
        assert!(load_tasks_locked(&paths, &flock).is_err());
        let backups_after: Vec<PathBuf> = fs::read_dir(&paths.config_dir)
            .unwrap()
            .flatten()
            .map(|e| e.path())
            .filter(|p| {
                p.file_name()
                    .and_then(|n| n.to_str())
                    .map(|n| n.starts_with("tasks.json.corrupt."))
                    .unwrap_or(false)
            })
            .collect();
        assert_eq!(backups_after.len(), 1);

        // Non-array JSON and trailing garbage must also be rejected without wiping.
        fs::write(&paths.tasks_file, "{\"not\":\"array\"}").unwrap();
        assert!(load_tasks_locked(&paths, &flock).is_err());
        assert_eq!(
            fs::read_to_string(&paths.tasks_file).unwrap(),
            "{\"not\":\"array\"}"
        );

        fs::write(&paths.tasks_file, "[] trailing").unwrap();
        assert!(load_tasks_locked(&paths, &flock).is_err());

        drop(flock);
        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn atomic_pid_temp_save_and_flock_roundtrip() {
        let (root, paths) = make_test_paths("atomic");
        let tmp_path = save_tasks_atomic_path(&paths.tasks_file, 4242);
        assert_eq!(
            tmp_path.file_name().and_then(|n| n.to_str()),
            Some("tasks.json.4242.tmp")
        );

        let mut obj = BTreeMap::new();
        obj.insert("id".into(), Json::Str("task_1".into()));
        obj.insert("name".into(), Json::Str("sample".into()));
        let tasks = vec![Json::Obj(obj)];

        {
            let flock = TasksFileLock::acquire(&paths).unwrap();
            save_tasks_locked(&paths, &tasks, &flock).unwrap();
            assert!(paths.tasks_lock_file.is_file());
            assert!(!save_tasks_atomic_path(&paths.tasks_file, process::id()).exists());

            let loaded = load_tasks_locked(&paths, &flock).unwrap();
            assert_eq!(loaded, tasks);
        }

        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn run_now_waits_for_completion_over_250ms() {
        let (root, paths) = make_test_paths("run_now");
        let marker = root.join("done_marker.txt");
        let cmd_str = format!(
            "sleep 0.35 && printf 'completed_ok' > {}",
            shell_quote(&marker.to_string_lossy())
        );

        let mut obj = BTreeMap::new();
        obj.insert("id".into(), Json::Str("task_slow".into()));
        obj.insert("name".into(), Json::Str("slow_job".into()));
        obj.insert("command".into(), Json::Str(cmd_str));
        obj.insert("enabled".into(), Json::Bool(true));

        {
            let flock = TasksFileLock::acquire(&paths).unwrap();
            save_tasks_locked(&paths, &[Json::Obj(obj)], &flock).unwrap();
        }

        let start = std::time::Instant::now();
        let res = run_task_now(&paths, "task_slow", false).unwrap();
        let elapsed = start.elapsed();

        assert_eq!(res, Some(true));
        assert!(
            elapsed >= Duration::from_millis(300),
            "run-now returned too early: {:?}",
            elapsed
        );
        assert_eq!(
            fs::read_to_string(&marker).unwrap(),
            "completed_ok",
            "task output marker missing after run_task_now returned"
        );

        let flock = TasksFileLock::acquire(&paths).unwrap();
        let tasks = load_tasks_locked(&paths, &flock).unwrap();
        assert_eq!(tasks[0].get_str("last_run_status"), Some("success"));

        drop(flock);
        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn daemon_child_log_msg_writes_once_without_duplication() {
        let (root, mut paths) = make_test_paths("log_dedup");
        paths.is_daemon_child = true;
        log_msg(&paths, "single entry check");
        let content = fs::read_to_string(&paths.log_file).unwrap();
        let matching: Vec<&str> = content
            .lines()
            .filter(|l| l.contains("single entry check"))
            .collect();
        assert_eq!(matching.len(), 1, "expected exactly 1 log line, got {:?}", matching);
        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn log_rotation_moves_oversized_log_to_dot_1() {
        let (root, paths) = make_test_paths("log_rotate");
        let old_data = "x".repeat(128);
        fs::write(&paths.log_file, &old_data).unwrap();

        assert!(rotate_log_if_needed(&paths.log_file, 64, false));
        let rotated = paths.config_dir.join("daemon.log.1");
        assert!(rotated.is_file(), "daemon.log.1 should exist after rotation");
        assert_eq!(fs::read_to_string(&rotated).unwrap(), old_data);
        assert!(!paths.log_file.exists());

        log_msg(&paths, "fresh line after rotate");
        let fresh = fs::read_to_string(&paths.log_file).unwrap();
        assert!(fresh.contains("fresh line after rotate"));
        assert!(!fresh.contains(&old_data));

        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn curl_auth_config_escapes_quotes_and_strips_newlines() {
        assert_eq!(
            build_curl_auth_config("ghp_abc123"),
            "header = \"Authorization: token ghp_abc123\"\n"
        );
        assert_eq!(
            build_curl_auth_config("tok\"\\x\r\nurl = http://evil"),
            "header = \"Authorization: token tok\\\"\\\\xurl = http://evil\"\n"
        );
    }

    #[test]
    fn github_poll_result_updates_state_and_fires_on_increase() {
        let (root, paths) = make_test_paths("gh_state");
        let mut trig = BTreeMap::new();
        // First poll seeds count without firing
        assert!(!apply_github_poll_result(
            &paths,
            &mut trig,
            "owner/repo",
            "pulls",
            Some((2, "PR #2".into())),
            100.0
        ));
        assert_eq!(trig.get("last_pulls_count").and_then(|v| v.as_i64()), Some(2));
        assert_eq!(trig.get("last_check_ts").and_then(|v| v.as_f64()), Some(100.0));

        // Higher count fires trigger
        assert!(apply_github_poll_result(
            &paths,
            &mut trig,
            "owner/repo",
            "pulls",
            Some((3, "PR #3".into())),
            200.0
        ));
        assert_eq!(trig.get("last_pulls_count").and_then(|v| v.as_i64()), Some(3));

        // Failed poll updates last_check_ts without clobbering count
        assert!(!apply_github_poll_result(
            &paths,
            &mut trig,
            "owner/repo",
            "pulls",
            None,
            300.0
        ));
        assert_eq!(trig.get("last_pulls_count").and_then(|v| v.as_i64()), Some(3));
        assert_eq!(trig.get("last_check_ts").and_then(|v| v.as_f64()), Some(300.0));

        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn cmdline_check_and_cmd_stop_refuse_unrelated_pid() {
        assert!(is_agy_daemon_cmdline(
            b"/data/user/0/com.paragrav/files/usr/bin/agy-daemon\0--daemon-child\0"
        ));
        assert!(is_agy_daemon_cmdline(b"agy-daemon\0start\0--foreground\0"));
        assert!(!is_agy_daemon_cmdline(b"/system/bin/sh\0-c\0agy-daemon\0"));
        assert!(!is_agy_daemon_cmdline(b"/usr/bin/bash\0"));
        assert!(!is_agy_daemon_cmdline(b""));

        // Writing our own test process PID (not named agy-daemon) into daemon.pid must NOT signal us!
        let (root, paths) = make_test_paths("stop_guard");
        let my_pid = process::id() as i32;
        assert!(!is_agy_daemon_pid(my_pid));
        fs::write(&paths.pid_file, my_pid.to_string()).unwrap();
        assert_eq!(get_running_pid(&paths), None);
        cmd_stop(&paths);
        assert!(!paths.pid_file.exists(), "stale pid file should be removed");
        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn webhook_enforces_header_cap_body_cap_and_concurrency_503() {
        let (root, paths) = make_test_paths("webhook_hardening");
        let running = Arc::new(Mutex::new(HashSet::<String>::new()));
        let tasks_lock = Arc::new(Mutex::new(()));
        let workers = WorkerTracker::new();

        // 1. Oversized headers (> 16 KiB) -> 431
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let port = listener.local_addr().unwrap().port();
        let p1 = paths.clone();
        let r1 = Arc::clone(&running);
        let l1 = Arc::clone(&tasks_lock);
        let w1 = Arc::clone(&workers);
        let srv = thread::spawn(move || {
            let (stream, _) = listener.accept().unwrap();
            handle_webhook_conn(stream, port, &p1, &r1, &l1, &w1);
        });
        let mut client = TcpStream::connect(("127.0.0.1", port)).unwrap();
        let huge_hdr = format!("POST / HTTP/1.1\r\nX-Junk: {}\r\n\r\n", "A".repeat(20 * 1024));
        let _ = client.write_all(huge_hdr.as_bytes());
        let mut resp = String::new();
        let _ = client.read_to_string(&mut resp);
        srv.join().unwrap();
        assert!(resp.starts_with("HTTP/1.1 431"), "expected 431, got: {}", resp);

        // 2. Oversized body (> 64 KiB Content-Length) -> 413
        let listener2 = TcpListener::bind("127.0.0.1:0").unwrap();
        let port2 = listener2.local_addr().unwrap().port();
        let p2 = paths.clone();
        let r2 = Arc::clone(&running);
        let l2 = Arc::clone(&tasks_lock);
        let w2 = Arc::clone(&workers);
        let srv2 = thread::spawn(move || {
            let (stream, _) = listener2.accept().unwrap();
            handle_webhook_conn(stream, port2, &p2, &r2, &l2, &w2);
        });
        let mut client2 = TcpStream::connect(("127.0.0.1", port2)).unwrap();
        let _ = client2.write_all(b"POST / HTTP/1.1\r\nContent-Length: 999999\r\n\r\n");
        let mut resp2 = String::new();
        let _ = client2.read_to_string(&mut resp2);
        srv2.join().unwrap();
        assert!(resp2.starts_with("HTTP/1.1 413"), "expected 413, got: {}", resp2);

        // 3. Concurrency saturation (active == max) -> 503
        let listener3 = TcpListener::bind("127.0.0.1:0").unwrap();
        let port3 = listener3.local_addr().unwrap().port();
        let active = Arc::new(AtomicUsize::new(WEBHOOK_MAX_CONCURRENT));
        let active_c = Arc::clone(&active);
        let p3 = paths.clone();
        let r3 = Arc::clone(&running);
        let l3 = Arc::clone(&tasks_lock);
        let w3 = Arc::clone(&workers);
        let srv3 = thread::spawn(move || {
            let (stream, _) = listener3.accept().unwrap();
            dispatch_webhook_conn(stream, port3, &p3, &r3, &l3, &w3, &active_c, WEBHOOK_MAX_CONCURRENT);
        });
        let mut client3 = TcpStream::connect(("127.0.0.1", port3)).unwrap();
        let mut resp3 = String::new();
        let _ = client3.read_to_string(&mut resp3);
        srv3.join().unwrap();
        assert!(resp3.starts_with("HTTP/1.1 503"), "expected 503, got: {}", resp3);

        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn compute_next_deadline_is_none_when_idle_and_exact_when_scheduled() {
        let tasks_file = Path::new("/tmp/daemon/tasks.json");
        let reliable = HashSet::<String>::new();
        let last_poll = HashMap::<String, f64>::new();
        let now = 1_796_000_000.0;

        // 0 tasks => None (infinite sleep)
        assert_eq!(
            compute_next_deadline_secs(&[], now, tasks_file, &reliable, &last_poll),
            None
        );

        // Disabled task + executed delay task + webhook task => still None
        let mut disabled = BTreeMap::new();
        disabled.insert("id".into(), Json::Str("t_dis".into()));
        disabled.insert("enabled".into(), Json::Bool(false));
        let mut t_trig = BTreeMap::new();
        t_trig.insert("type".into(), Json::Str("delay".into()));
        t_trig.insert("run_at".into(), Json::Num(now + 5.0));
        disabled.insert("trigger".into(), Json::Obj(t_trig));

        let mut executed = BTreeMap::new();
        executed.insert("id".into(), Json::Str("t_done".into()));
        executed.insert("enabled".into(), Json::Bool(true));
        executed.insert("executed".into(), Json::Bool(true));
        let mut d_trig = BTreeMap::new();
        d_trig.insert("type".into(), Json::Str("delay".into()));
        d_trig.insert("run_at".into(), Json::Num(now + 10.0));
        executed.insert("trigger".into(), Json::Obj(d_trig));

        let mut webhook = BTreeMap::new();
        webhook.insert("id".into(), Json::Str("t_wh".into()));
        webhook.insert("enabled".into(), Json::Bool(true));
        let mut wh_trig = BTreeMap::new();
        wh_trig.insert("type".into(), Json::Str("webhook".into()));
        wh_trig.insert("port".into(), Json::Num(45199.0));
        webhook.insert("trigger".into(), Json::Obj(wh_trig));

        assert_eq!(
            compute_next_deadline_secs(
                &[Json::Obj(disabled), Json::Obj(executed), Json::Obj(webhook)],
                now,
                tasks_file,
                &reliable,
                &last_poll
            ),
            None
        );

        // Reliably inotify-watched watch_file => None; unreliable watch_file => last_check + interval
        let mut wf = BTreeMap::new();
        wf.insert("id".into(), Json::Str("t_wf".into()));
        wf.insert("enabled".into(), Json::Bool(true));
        let mut wf_trig = BTreeMap::new();
        wf_trig.insert("type".into(), Json::Str("watch_file".into()));
        wf_trig.insert("path".into(), Json::Str("/tmp/watched.txt".into()));
        wf_trig.insert("interval_sec".into(), Json::Num(30.0));
        wf_trig.insert("last_check_ts".into(), Json::Num(now));
        wf.insert("trigger".into(), Json::Obj(wf_trig));
        let wf_json = Json::Obj(wf);

        let mut reliable_wf = HashSet::new();
        reliable_wf.insert("/tmp/watched.txt".to_string());
        assert_eq!(
            compute_next_deadline_secs(
                std::slice::from_ref(&wf_json),
                now,
                tasks_file,
                &reliable_wf,
                &last_poll
            ),
            None
        );
        assert_eq!(
            compute_next_deadline_secs(&[wf_json], now, tasks_file, &reliable, &last_poll),
            Some(now + 30.0)
        );

        // Multiple timed tasks pick exact earliest deadline
        let mut iv = BTreeMap::new();
        iv.insert("id".into(), Json::Str("t_iv".into()));
        iv.insert("enabled".into(), Json::Bool(true));
        let mut iv_trig = BTreeMap::new();
        iv_trig.insert("type".into(), Json::Str("interval".into()));
        iv_trig.insert("interval_sec".into(), Json::Num(120.0));
        iv_trig.insert("last_run".into(), Json::Num(now - 20.0));
        iv.insert("trigger".into(), Json::Obj(iv_trig));

        let mut dl = BTreeMap::new();
        dl.insert("id".into(), Json::Str("t_dl".into()));
        dl.insert("enabled".into(), Json::Bool(true));
        let mut dl_trig = BTreeMap::new();
        dl_trig.insert("type".into(), Json::Str("delay".into()));
        dl_trig.insert("run_at".into(), Json::Num(now + 42.5));
        dl.insert("trigger".into(), Json::Obj(dl_trig));

        assert_eq!(
            compute_next_deadline_secs(
                &[Json::Obj(iv), Json::Obj(dl)],
                now,
                tasks_file,
                &reliable,
                &last_poll
            ),
            Some(now + 42.5)
        );

        // Cron crossing into a matching minute:
        // - If last_cron_min < curr_min, deadline must be <= now (do NOT skip current minute!)
        // - If last_cron_min == curr_min, deadline must advance to the next matching minute.
        let now_i = now as i64;
        let curr_min = now_i.div_euclid(60);
        let lt = cron::local_now(now_i);
        let daily_expr = format!("{} {} * * *", lt.min, lt.hour);

        let mut cron_due = BTreeMap::new();
        cron_due.insert("id".into(), Json::Str("t_cron_due".into()));
        cron_due.insert("enabled".into(), Json::Bool(true));
        let mut cron_due_trig = BTreeMap::new();
        cron_due_trig.insert("type".into(), Json::Str("cron".into()));
        cron_due_trig.insert("cron".into(), Json::Str(daily_expr.clone()));
        cron_due_trig.insert("last_cron_min".into(), Json::Num((curr_min - 1) as f64));
        cron_due.insert("trigger".into(), Json::Obj(cron_due_trig));

        let due_deadline = compute_next_deadline_secs(
            &[Json::Obj(cron_due)],
            now,
            tasks_file,
            &reliable,
            &last_poll,
        );
        assert_eq!(
            due_deadline,
            Some(now),
            "cron matching current minute with last_cron_min < curr_min must wake immediately"
        );

        let mut cron_ran = BTreeMap::new();
        cron_ran.insert("id".into(), Json::Str("t_cron_ran".into()));
        cron_ran.insert("enabled".into(), Json::Bool(true));
        let mut cron_ran_trig = BTreeMap::new();
        cron_ran_trig.insert("type".into(), Json::Str("cron".into()));
        cron_ran_trig.insert("cron".into(), Json::Str(daily_expr.clone()));
        cron_ran_trig.insert("last_cron_min".into(), Json::Num(curr_min as f64));
        cron_ran.insert("trigger".into(), Json::Obj(cron_ran_trig));

        let expected_next = cron::next_match_unix_secs(&daily_expr, now_i).unwrap() as f64;
        let next_deadline = compute_next_deadline_secs(
            &[Json::Obj(cron_ran)],
            now,
            tasks_file,
            &reliable,
            &last_poll,
        );
        assert_eq!(next_deadline, Some(expected_next));
        assert!(expected_next > now);
    }

    #[test]
    fn idle_daemon_loop_zero_tasks_does_not_spin_or_reload_tasks() {
        let (root, paths) = make_test_paths("idle_zero_spin");
        let (wake_chan, wake_handle) = watcher::WakeChannel::new_isolated().unwrap();
        let metrics = Arc::new(DaemonLoopMetrics::default());
        let metrics_c = Arc::clone(&metrics);
        let paths_c = paths.clone();

        let t = thread::spawn(move || {
            run_daemon_loop(paths_c, wake_chan, Some(&metrics_c));
        });

        // Wait for startup tick + initial blocking poll(-1)
        let wait_start = std::time::Instant::now();
        while metrics.poll_calls.load(Ordering::Relaxed) < 1
            && wait_start.elapsed() < Duration::from_secs(2)
        {
            thread::sleep(Duration::from_millis(10));
        }
        thread::sleep(Duration::from_millis(60));
        let loads_after_start = metrics.tasks_loads.load(Ordering::Relaxed);
        let polls_after_start = metrics.poll_calls.load(Ordering::Relaxed);
        assert_eq!(loads_after_start, 1, "expected exactly 1 initial tasks.json load");
        assert!(
            polls_after_start <= 2,
            "expected <= 2 initial poll calls, got {}",
            polls_after_start
        );

        // Remain idle for 600ms + write unrelated log/lock activity: must NOT spin or reload tasks.json!
        let _ = fs::write(&paths.log_file, "unrelated log traffic\n");
        {
            let _flock = TasksFileLock::acquire(&paths).unwrap();
        }
        thread::sleep(Duration::from_millis(600));

        assert_eq!(
            metrics.tasks_loads.load(Ordering::Relaxed),
            loads_after_start,
            "idle daemon should NOT re-read tasks.json when 0 tasks exist"
        );
        assert!(
            metrics.poll_calls.load(Ordering::Relaxed) <= polls_after_start + 2,
            "idle daemon must not spin at 10 Hz (polls went {} -> {})",
            polls_after_start,
            metrics.poll_calls.load(Ordering::Relaxed)
        );

        let stop_start = std::time::Instant::now();
        wake_handle.request_stop();
        t.join().unwrap();
        assert!(
            stop_start.elapsed() < Duration::from_millis(500),
            "daemon stop took {:?}",
            stop_start.elapsed()
        );

        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn modifying_tasks_json_wakes_idle_daemon_for_add_pause_and_deadline() {
        let (root, paths) = make_test_paths("live_modify_deadline");
        let (wake_chan, wake_handle) = watcher::WakeChannel::new_isolated().unwrap();
        let metrics = Arc::new(DaemonLoopMetrics::default());
        let metrics_c = Arc::clone(&metrics);
        let paths_c = paths.clone();

        let t = thread::spawn(move || {
            run_daemon_loop(paths_c, wake_chan, Some(&metrics_c));
        });

        let start_wait = std::time::Instant::now();
        while metrics.poll_calls.load(Ordering::Relaxed) < 1
            && start_wait.elapsed() < Duration::from_secs(2)
        {
            thread::sleep(Duration::from_millis(10));
        }
        thread::sleep(Duration::from_millis(50));
        let base_loads = metrics.tasks_loads.load(Ordering::Relaxed);

        // 1. Add a delayed task while daemon is sleeping indefinitely, then pause it before it runs.
        let paused_marker = root.join("paused_should_not_exist.txt");
        let mut paused_trig = BTreeMap::new();
        paused_trig.insert("type".into(), Json::Str("delay".into()));
        paused_trig.insert("run_at".into(), Json::Num(now_secs_f64() + 0.50));
        let mut paused_task = BTreeMap::new();
        paused_task.insert("id".into(), Json::Str("task_pause_me".into()));
        paused_task.insert("name".into(), Json::Str("pause_me".into()));
        paused_task.insert(
            "command".into(),
            Json::Str(format!(
                "printf 'nope' > {}",
                shell_quote(&paused_marker.to_string_lossy())
            )),
        );
        paused_task.insert("enabled".into(), Json::Bool(true));
        paused_task.insert("trigger".into(), Json::Obj(paused_trig));

        {
            let flock = TasksFileLock::acquire(&paths).unwrap();
            save_tasks_locked(&paths, &[Json::Obj(paused_task.clone())], &flock).unwrap();
        }
        let wake_wait = std::time::Instant::now();
        while metrics.tasks_loads.load(Ordering::Relaxed) <= base_loads
            && wake_wait.elapsed() < Duration::from_secs(2)
        {
            thread::sleep(Duration::from_millis(10));
        }
        assert!(
            wake_wait.elapsed() < Duration::from_millis(1000),
            "daemon did not wake promptly on tasks.json add: {:?}",
            wake_wait.elapsed()
        );

        let after_add_loads = metrics.tasks_loads.load(Ordering::Relaxed);
        paused_task.insert("enabled".into(), Json::Bool(false));
        {
            let flock = TasksFileLock::acquire(&paths).unwrap();
            save_tasks_locked(&paths, &[Json::Obj(paused_task)], &flock).unwrap();
        }
        let pause_wait = std::time::Instant::now();
        while metrics.tasks_loads.load(Ordering::Relaxed) <= after_add_loads
            && pause_wait.elapsed() < Duration::from_secs(2)
        {
            thread::sleep(Duration::from_millis(10));
        }
        assert!(
            pause_wait.elapsed() < Duration::from_millis(1000),
            "daemon did not wake promptly on tasks.json pause: {:?}",
            pause_wait.elapsed()
        );
        thread::sleep(Duration::from_millis(600));
        assert!(
            !paused_marker.exists(),
            "paused task must not execute after being disabled"
        );

        // 2. Add a short-deadline task (250ms) and verify accurate execution on deadline.
        let run_marker = root.join("deadline_ok.txt");
        let mut run_trig = BTreeMap::new();
        run_trig.insert("type".into(), Json::Str("delay".into()));
        run_trig.insert("run_at".into(), Json::Num(now_secs_f64() + 0.25));
        let mut run_task = BTreeMap::new();
        run_task.insert("id".into(), Json::Str("task_deadline".into()));
        run_task.insert("name".into(), Json::Str("deadline_job".into()));
        run_task.insert(
            "command".into(),
            Json::Str(format!(
                "printf 'deadline_ok' > {}",
                shell_quote(&run_marker.to_string_lossy())
            )),
        );
        run_task.insert("enabled".into(), Json::Bool(true));
        run_task.insert("trigger".into(), Json::Obj(run_trig));

        let sched_start = std::time::Instant::now();
        {
            let flock = TasksFileLock::acquire(&paths).unwrap();
            save_tasks_locked(&paths, &[Json::Obj(run_task)], &flock).unwrap();
        }
        let ran_ok = wait_for_file_content(&run_marker, "deadline_ok", Duration::from_secs(5));
        let run_elapsed = sched_start.elapsed();
        assert!(
            ran_ok,
            "scheduled deadline task did not run (content={:?}, log={})",
            fs::read_to_string(&run_marker).ok(),
            fs::read_to_string(&paths.log_file).unwrap_or_default()
        );
        assert!(
            run_elapsed >= Duration::from_millis(180) && run_elapsed < Duration::from_millis(2500),
            "deadline execution timing out of range: {:?}",
            run_elapsed
        );

        // 3. Reload trigger via self-pipe wakes immediately without stopping daemon.
        let before_reload = metrics.tasks_loads.load(Ordering::Relaxed);
        wake_handle.request_reload();
        let reload_wait = std::time::Instant::now();
        while metrics.tasks_loads.load(Ordering::Relaxed) <= before_reload
            && reload_wait.elapsed() < Duration::from_secs(2)
        {
            thread::sleep(Duration::from_millis(10));
        }
        assert!(
            reload_wait.elapsed() < Duration::from_millis(1000),
            "self-pipe reload did not wake daemon promptly"
        );

        let stop_start = std::time::Instant::now();
        wake_handle.request_stop();
        t.join().unwrap();
        assert!(
            stop_start.elapsed() < Duration::from_millis(500),
            "daemon stop took {:?}",
            stop_start.elapsed()
        );

        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn check_file_watcher_triggers_on_same_tick_older_mtime_size_and_inode_changes() {
        let (root, paths) = make_test_paths("fw_meta");
        let watched = root.join("target.txt");
        fs::write(&watched, "abcd").unwrap();

        let mut trig = BTreeMap::new();
        trig.insert("type".into(), Json::Str("watch_file".into()));
        trig.insert("path".into(), Json::Str(watched.to_string_lossy().into_owned()));

        // Initial seed does not fire
        assert_eq!(check_file_watcher(&paths, &mut trig), FileWatchOutcome::Seeded);
        assert_eq!(check_file_watcher(&paths, &mut trig), FileWatchOutcome::Unchanged);

        // 1. Same-tick, same-inode, same-size in-place content overwrite MUST fire!
        fs::write(&watched, "wxyz").unwrap();
        assert_eq!(check_file_watcher(&paths, &mut trig), FileWatchOutcome::Fired);
        assert_eq!(check_file_watcher(&paths, &mut trig), FileWatchOutcome::Unchanged);

        // 2. Same-tick size change MUST fire!
        fs::write(&watched, "wxyz_longer").unwrap();
        assert_eq!(check_file_watcher(&paths, &mut trig), FileWatchOutcome::Fired);

        // 3. Atomic rename replacement with identical content (inode change) MUST fire!
        let tmp = root.join("target.txt.new");
        fs::write(&tmp, "wxyz_longer").unwrap();
        fs::rename(&tmp, &watched).unwrap();
        assert_eq!(check_file_watcher(&paths, &mut trig), FileWatchOutcome::Fired);

        // 4. Older-mtime replacement (e.g. git checkout / cp -p / tar xf) MUST fire!
        // Simulate stored future last_mtime_sec > current file mtime_sec
        let cur_sec = trig.get("last_mtime_sec").and_then(|v| v.as_i64()).unwrap();
        trig.insert("last_mtime_sec".into(), Json::Num((cur_sec + 3600) as f64));
        trig.insert("last_mtime".into(), Json::Num((cur_sec + 3600) as f64));
        assert_eq!(check_file_watcher(&paths, &mut trig), FileWatchOutcome::Fired);

        // 5. Missing file created later MUST fire!
        let missing = root.join("created_later.txt");
        let mut trig2 = BTreeMap::new();
        trig2.insert("type".into(), Json::Str("watch_file".into()));
        trig2.insert("path".into(), Json::Str(missing.to_string_lossy().into_owned()));
        assert_eq!(check_file_watcher(&paths, &mut trig2), FileWatchOutcome::Seeded);
        assert_eq!(check_file_watcher(&paths, &mut trig2), FileWatchOutcome::Unchanged);
        fs::write(&missing, "appeared").unwrap();
        assert_eq!(check_file_watcher(&paths, &mut trig2), FileWatchOutcome::Fired);

        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn webhook_listener_stops_and_releases_port_when_task_removed() {
        let (root, paths) = make_test_paths("webhook_retire");
        let (wake_chan, wake_handle) = watcher::WakeChannel::new_isolated().unwrap();
        let metrics = Arc::new(DaemonLoopMetrics::default());
        let metrics_c = Arc::clone(&metrics);
        let paths_c = paths.clone();

        // Reserve an ephemeral port, then drop the probe listener so daemon can bind it
        let probe = TcpListener::bind("127.0.0.1:0").unwrap();
        let port = probe.local_addr().unwrap().port();
        drop(probe);

        let mut wh_trig = BTreeMap::new();
        wh_trig.insert("type".into(), Json::Str("webhook".into()));
        wh_trig.insert("port".into(), Json::Num(port as f64));
        wh_trig.insert("token".into(), Json::Str("secret123".into()));
        let mut wh_task = BTreeMap::new();
        wh_task.insert("id".into(), Json::Str("task_wh_retire".into()));
        wh_task.insert("name".into(), Json::Str("wh_retire".into()));
        wh_task.insert("command".into(), Json::Str("true".into()));
        wh_task.insert("enabled".into(), Json::Bool(true));
        wh_task.insert("trigger".into(), Json::Obj(wh_trig));

        {
            let flock = TasksFileLock::acquire(&paths).unwrap();
            save_tasks_locked(&paths, &[Json::Obj(wh_task)], &flock).unwrap();
        }

        let t = thread::spawn(move || {
            run_daemon_loop(paths_c, wake_chan, Some(&metrics_c));
        });

        // Wait until webhook listener accepts connections on `port`
        let bind_wait = Instant::now();
        let mut connected = false;
        while bind_wait.elapsed() < Duration::from_secs(2) {
            if let Ok(mut s) = TcpStream::connect(("127.0.0.1", port)) {
                let _ = s.write_all(b"GET / HTTP/1.1\r\n\r\n");
                let mut resp = String::new();
                let _ = s.read_to_string(&mut resp);
                if resp.starts_with("HTTP/1.1 404") {
                    connected = true;
                    break;
                }
            }
            thread::sleep(Duration::from_millis(15));
        }
        assert!(connected, "webhook listener did not bind port {}", port);

        // Now remove the webhook task from tasks.json; daemon must stop the listener and free `port`!
        {
            let flock = TasksFileLock::acquire(&paths).unwrap();
            save_tasks_locked(&paths, &[], &flock).unwrap();
        }

        let release_wait = Instant::now();
        let mut rebound = false;
        while release_wait.elapsed() < Duration::from_secs(2) {
            if let Ok(l) = TcpListener::bind(("127.0.0.1", port)) {
                drop(l);
                rebound = true;
                break;
            }
            thread::sleep(Duration::from_millis(15));
        }
        assert!(
            rebound,
            "removed webhook task failed to release TCP port {}",
            port
        );

        wake_handle.request_stop();
        t.join().unwrap();
        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn battery_check_runs_outside_tasks_file_lock() {
        let (root, mut paths) = make_test_paths("battery_unlock");
        // Create an executable fake `rish` in a writable executable directory.
        // If `root` is on `/dev/shm` and `/dev/shm` is mounted `noexec`, place the
        // helper script in an executable fallback directory under `env::temp_dir()`.
        let (exec_dir, extra_exec_cleanup): (PathBuf, Option<PathBuf>) = {
            #[cfg(all(target_os = "linux", not(target_os = "android")))]
            {
                if root.starts_with("/dev/shm") && !shm_allows_exec() {
                    let seq = TEST_DIR_SEQ.fetch_add(1, Ordering::Relaxed);
                    let d = env::temp_dir().join(format!(
                        "agy_daemon_exec_{}_{}_{}",
                        process::id(),
                        now_millis(),
                        seq
                    ));
                    (d.clone(), Some(d))
                } else {
                    (root.join("usr/bin"), None)
                }
            }
            #[cfg(not(all(target_os = "linux", not(target_os = "android"))))]
            {
                (root.join("usr/bin"), None)
            }
        };
        fs::create_dir_all(&exec_dir).unwrap();
        let rish_started = root.join("rish_started.txt");
        let fake_rish = exec_dir.join("rish");
        let sh = if Path::new("/system/bin/sh").exists() {
            "/system/bin/sh"
        } else {
            "/bin/sh"
        };
        let script = format!(
            "#!{}\nprintf 'started' > {}\nsleep 0.35\nprintf '  level: 10\\n'\n",
            sh,
            shell_quote(&rish_started.to_string_lossy())
        );
        let fake_rish_str = fake_rish.to_string_lossy().into_owned();
        // Create & chmod the executable script in a short child shell process so
        // multithreaded Linux `cargo test` never hits ETXTBSY.
        let created = Command::new(sh)
            .args([
                "-c",
                "printf '%s' \"$1\" > \"$2\" && chmod 0755 \"$2\"",
                "--",
                &script,
                &fake_rish_str,
            ])
            .status()
            .unwrap();
        assert!(created.success(), "failed to create fake rish script");
        paths.rish_bin = fake_rish;

        let marker = root.join("bat_fired.txt");
        let mut bat_trig = BTreeMap::new();
        bat_trig.insert("type".into(), Json::Str("battery".into()));
        bat_trig.insert("below_level".into(), Json::Num(15.0));
        bat_trig.insert("interval_sec".into(), Json::Num(60.0));
        let mut bat_task = BTreeMap::new();
        bat_task.insert("id".into(), Json::Str("task_bat".into()));
        bat_task.insert("name".into(), Json::Str("bat_alert".into()));
        bat_task.insert(
            "command".into(),
            Json::Str(format!(
                "printf 'low_bat' > {}",
                shell_quote(&marker.to_string_lossy())
            )),
        );
        bat_task.insert("enabled".into(), Json::Bool(true));
        bat_task.insert("trigger".into(), Json::Obj(bat_trig));
        {
            let flock = TasksFileLock::acquire(&paths).unwrap();
            save_tasks_locked(&paths, &[Json::Obj(bat_task)], &flock).unwrap();
        }

        let (wake_chan, wake_handle) = watcher::WakeChannel::new_isolated().unwrap();
        let paths_c = paths.clone();
        let t = thread::spawn(move || {
            run_daemon_loop(paths_c, wake_chan, None);
        });

        // Wait until slow fake `rish` has actually started sleeping (350ms)
        let wait_start = Instant::now();
        while !rish_started.is_file() && wait_start.elapsed() < Duration::from_secs(5) {
            thread::sleep(Duration::from_millis(10));
        }
        assert!(
            rish_started.is_file(),
            "fake rish did not start; log:\n{}",
            fs::read_to_string(&paths.log_file).unwrap_or_default()
        );

        // While fake `rish` is still running, TasksFileLock MUST be immediately acquirable!
        let lock_start = Instant::now();
        {
            let _flock = TasksFileLock::acquire(&paths).unwrap();
        }
        let lock_elapsed = lock_start.elapsed();
        assert!(
            lock_elapsed < Duration::from_millis(150),
            "TasksFileLock was blocked for {:?} while battery check ran rish!",
            lock_elapsed
        );

        // Wait for battery trigger to fire its command
        assert!(
            wait_for_file_content(&marker, "low_bat", Duration::from_secs(5)),
            "battery task did not fire (content={:?}, log={})",
            fs::read_to_string(&marker).ok(),
            fs::read_to_string(&paths.log_file).unwrap_or_default()
        );

        wake_handle.request_stop();
        t.join().unwrap();
        let _ = fs::remove_dir_all(&root);
        if let Some(d) = extra_exec_cleanup {
            let _ = fs::remove_dir_all(&d);
        }
    }

    #[test]
    fn shutdown_joins_active_worker_cleanly() {
        let (root, paths) = make_test_paths("worker_join");
        let (wake_chan, wake_handle) = watcher::WakeChannel::new_isolated().unwrap();
        let started = root.join("w_started.txt");
        let finished = root.join("w_finished.txt");

        let mut trig = BTreeMap::new();
        trig.insert("type".into(), Json::Str("delay".into()));
        trig.insert("run_at".into(), Json::Num(now_secs_f64() - 1.0));
        let mut task = BTreeMap::new();
        task.insert("id".into(), Json::Str("task_join".into()));
        task.insert("name".into(), Json::Str("join_me".into()));
        task.insert(
            "command".into(),
            Json::Str(format!(
                "printf 's' > {} && sleep 0.25 && printf 'done' > {}",
                shell_quote(&started.to_string_lossy()),
                shell_quote(&finished.to_string_lossy())
            )),
        );
        task.insert("enabled".into(), Json::Bool(true));
        task.insert("trigger".into(), Json::Obj(trig));
        {
            let flock = TasksFileLock::acquire(&paths).unwrap();
            save_tasks_locked(&paths, &[Json::Obj(task)], &flock).unwrap();
        }

        let paths_c = paths.clone();
        let t = thread::spawn(move || {
            run_daemon_loop(paths_c, wake_chan, None);
        });

        let wait_s = Instant::now();
        while !started.is_file() && wait_s.elapsed() < Duration::from_secs(5) {
            thread::sleep(Duration::from_millis(10));
        }
        assert!(
            started.is_file(),
            "worker did not start; log:\n{}",
            fs::read_to_string(&paths.log_file).unwrap_or_default()
        );

        // Request stop while worker is mid-flight (250ms sleep); daemon_loop MUST join it cleanly!
        wake_handle.request_stop();
        t.join().unwrap();

        assert_eq!(
            fs::read_to_string(&finished).unwrap(),
            "done",
            "daemon exited before joining short in-flight worker"
        );
        assert!(!save_tasks_atomic_path(&paths.tasks_file, process::id()).exists());

        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn github_repo_validator_blocks_path_traversal_and_query_injection() {
        assert!(is_valid_github_repo("owner/repo"));
        assert!(is_valid_github_repo("google-deepmind/para_grav.v2"));
        for bad in [
            "",
            "owner",
            "owner/",
            "/repo",
            "owner/repo/extra",
            "../user",
            "owner/..",
            "owner/repo?foo=bar",
            "owner/repo#frag",
            "owner/repo bad",
        ] {
            assert!(!is_valid_github_repo(bad), "expected reject for {:?}", bad);
        }
    }

    #[test]
    fn drain_bounded_pipe_caps_output_and_handles_non_utf8() {
        let mut payload = vec![b'A'; 128];
        payload.extend_from_slice(&[0xFF, 0xFE, b'Z']);
        payload.extend(std::iter::repeat_n(b'B', 200));
        let out = drain_bounded_pipe(&payload[..], 131);
        assert!(out.contains("[output truncated]"), "got: {}", out);
        assert!(out.contains('\u{FFFD}'), "non-UTF8 bytes should decode lossily");
        assert!(out.len() <= 200);
    }

    #[test]
    fn webhook_port_validation_and_conflicting_content_length_rejected() {
        assert_eq!(parse_webhook_port(None), Some(45199));
        assert_eq!(parse_webhook_port(Some(8080.0)), Some(8080));
        assert_eq!(parse_webhook_port(Some(0.0)), None);
        assert_eq!(parse_webhook_port(Some(-1.0)), None);
        assert_eq!(parse_webhook_port(Some(70000.0)), None);
        assert_eq!(parse_webhook_port(Some(8080.5)), None);
        assert_eq!(parse_webhook_port(Some(f64::NAN)), None);

        let (root, paths) = make_test_paths("webhook_smuggle");
        let running = Arc::new(Mutex::new(HashSet::<String>::new()));
        let tasks_lock = Arc::new(Mutex::new(()));
        let workers = WorkerTracker::new();

        for (req, expected_code) in [
            (
                b"POST / HTTP/1.1\r\nContent-Length: 4\r\nContent-Length: 8\r\n\r\n" as &[u8],
                "HTTP/1.1 400",
            ),
            (
                b"POST / HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n" as &[u8],
                "HTTP/1.1 400",
            ),
            (
                b"POST / HTTP/1.1\r\nContent-Length: +4\r\n\r\n" as &[u8],
                "HTTP/1.1 400",
            ),
        ] {
            let listener = TcpListener::bind("127.0.0.1:0").unwrap();
            let port = listener.local_addr().unwrap().port();
            let p = paths.clone();
            let r = Arc::clone(&running);
            let l = Arc::clone(&tasks_lock);
            let w = Arc::clone(&workers);
            let srv = thread::spawn(move || {
                let (stream, _) = listener.accept().unwrap();
                handle_webhook_conn(stream, port, &p, &r, &l, &w);
            });
            let mut client = TcpStream::connect(("127.0.0.1", port)).unwrap();
            let _ = client.write_all(req);
            let mut resp = String::new();
            let _ = client.read_to_string(&mut resp);
            srv.join().unwrap();
            assert!(
                resp.starts_with(expected_code),
                "expected {}, got: {}",
                expected_code,
                resp
            );
        }

        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn running_task_guard_always_releases_on_drop() {
        let running = Arc::new(Mutex::new(HashSet::<String>::new()));
        running.lock().unwrap().insert("task_guard_1".into());
        {
            let _guard = RunningTaskGuard {
                running: Arc::clone(&running),
                task_id: "task_guard_1".into(),
            };
            assert!(running.lock().unwrap().contains("task_guard_1"));
        }
        assert!(!running.lock().unwrap().contains("task_guard_1"));
    }
}
} // mod unix_app
