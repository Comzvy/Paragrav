#![cfg(unix)]

use std::env;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::thread;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

extern "C" {
    fn kill(pid: i32, sig: i32) -> i32;
}

const SIGHUP: i32 = 1;
const SIGTERM: i32 = 15;
const SIGKILL: i32 = 9;

struct ChildGuard(Option<Child>);

impl ChildGuard {
    fn new(child: Child) -> Self {
        Self(Some(child))
    }

    fn pid(&self) -> i32 {
        self.0.as_ref().expect("child already taken").id() as i32
    }

    fn take(&mut self) -> Child {
        self.0.take().expect("child already taken")
    }
}

impl Drop for ChildGuard {
    fn drop(&mut self) {
        if let Some(mut c) = self.0.take() {
            let pid = c.id() as i32;
            unsafe {
                let _ = kill(pid, SIGKILL);
            }
            let _ = c.wait();
        }
    }
}

fn daemon_bin() -> PathBuf {
    PathBuf::from(env!("CARGO_BIN_EXE_agy-daemon"))
}

fn unique_test_root(tag: &str) -> PathBuf {
    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_nanos())
        .unwrap_or(0);
    let dir_name = format!(
        "agy_daemon_it_{}_{}_{}",
        tag,
        std::process::id(),
        nanos
    );
    // Prefer RAM-backed tmpfs (`/dev/shm`) on non-Android Linux CI runners so
    // `save_tasks_locked` `fsync`s don't stall on shared ext4 disk contention.
    let root = {
        #[cfg(all(target_os = "linux", not(target_os = "android")))]
        {
            let shm = Path::new("/dev/shm");
            let candidate = shm.join(&dir_name);
            if shm.is_dir() && fs::create_dir_all(&candidate).is_ok() {
                candidate
            } else {
                env::temp_dir().join(&dir_name)
            }
        }
        #[cfg(not(all(target_os = "linux", not(target_os = "android"))))]
        {
            env::temp_dir().join(&dir_name)
        }
    };
    let bin_dir = root.join("usr/bin");
    fs::create_dir_all(&bin_dir).unwrap();

    // Provide a fast no-op agy-notify stub (symlink to `true`) so daemon notifications
    // don't shell out to Android `rish` / `cmd notification` during tests.
    let true_bin = env::var("PREFIX")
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
        });
    if let Some(tb) = true_bin {
        let _ = std::os::unix::fs::symlink(tb, bin_dir.join("agy-notify"));
    }

    // Symlink bash/sh into test PREFIX/bin/bash so task commands execute cleanly.
    let shell_bin = env::var("PREFIX")
        .ok()
        .map(|p| PathBuf::from(p).join("bin/bash"))
        .filter(|p| p.is_file())
        .or_else(|| {
            let p = PathBuf::from("/bin/sh");
            p.is_file().then_some(p)
        })
        .or_else(|| {
            let p = PathBuf::from("/system/bin/sh");
            p.is_file().then_some(p)
        });
    if let Some(sb) = shell_bin {
        let _ = std::os::unix::fs::symlink(sb, bin_dir.join("bash"));
    }

    root
}

fn config_dir(root: &Path) -> PathBuf {
    root.join(".gemini/antigravity-app/daemon")
}

fn spawn_daemon(root: &Path) -> ChildGuard {
    let mut cmd = Command::new(daemon_bin());
    cmd.arg("--daemon-child")
        .env("HOME", root)
        .env("PREFIX", root.join("usr"))
        .env("AGY_APPLICATION_ID", "com.paragrav")
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    ChildGuard::new(cmd.spawn().expect("failed to spawn agy-daemon"))
}

fn run_cli(root: &Path, args: &[&str]) -> std::process::Output {
    Command::new(daemon_bin())
        .args(args)
        .env("HOME", root)
        .env("PREFIX", root.join("usr"))
        .env("AGY_APPLICATION_ID", "com.paragrav")
        .output()
        .expect("failed to run agy-daemon CLI")
}

fn wait_for_log_contains(log_path: &Path, needle: &str, timeout: Duration) -> bool {
    let start = Instant::now();
    while start.elapsed() < timeout {
        if let Ok(raw) = fs::read_to_string(log_path) {
            if raw.contains(needle) {
                return true;
            }
        }
        thread::sleep(Duration::from_millis(15));
    }
    false
}

fn wait_for_file_content(path: &Path, expected: &str, timeout: Duration) -> bool {
    let start = Instant::now();
    while start.elapsed() < timeout {
        if let Ok(content) = fs::read_to_string(path) {
            if content == expected {
                return true;
            }
        }
        thread::sleep(Duration::from_millis(20));
    }
    false
}

fn read_voluntary_ctxt_switches(pid: i32) -> Option<u64> {
    let raw = fs::read_to_string(format!("/proc/{}/status", pid)).ok()?;
    for line in raw.lines() {
        if let Some(rest) = line.strip_prefix("voluntary_ctxt_switches:") {
            return rest.trim().parse::<u64>().ok();
        }
    }
    None
}

#[test]
fn idle_daemon_does_not_spin_handles_sighup_and_stops_fast_on_sigterm() {
    let root = unique_test_root("idle_sig");
    let cfg = config_dir(&root);
    let log_path = cfg.join("daemon.log");
    let pid_path = cfg.join("daemon.pid");

    let mut guard = spawn_daemon(&root);
    let pid = guard.pid();
    assert!(
        wait_for_log_contains(
            &log_path,
            "Paragrav background micro-daemon loop started (Rust).",
            Duration::from_secs(3)
        ),
        "daemon did not log startup"
    );

    // Let startup tick finish and settle into blocking poll(..., -1)
    thread::sleep(Duration::from_millis(120));

    let vcs_before = read_voluntary_ctxt_switches(pid)
        .expect("/proc/<pid>/status voluntary_ctxt_switches should be readable on Linux");
    thread::sleep(Duration::from_millis(1200));
    let vcs_after = read_voluntary_ctxt_switches(pid).unwrap();
    let delta = vcs_after.saturating_sub(vcs_before);
    // Old 10 Hz busy loop would generate >= 12 voluntary context switches in 1.2s.
    assert!(
        delta <= 2,
        "idle daemon spun too many times while 0 tasks active: {} voluntary context switches in 1.2s",
        delta
    );

    // SIGHUP must wake the sleeping daemon and reload cleanly without exiting
    assert_eq!(unsafe { kill(pid, SIGHUP) }, 0);
    assert!(
        wait_for_log_contains(
            &log_path,
            "Received SIGHUP; reloading tasks and watchers.",
            Duration::from_secs(2)
        ),
        "daemon did not log SIGHUP reload"
    );
    assert_eq!(
        unsafe { kill(pid, 0) },
        0,
        "daemon should still be alive after SIGHUP"
    );

    // SIGTERM must wake poll() via self-pipe and exit cleanly and promptly
    let stop_start = Instant::now();
    assert_eq!(unsafe { kill(pid, SIGTERM) }, 0);
    let mut child = guard.take();
    let status = child.wait().expect("failed waiting for daemon exit");
    let stop_elapsed = stop_start.elapsed();

    assert!(status.success(), "daemon exited with non-zero status: {:?}", status);
    assert!(
        stop_elapsed < Duration::from_millis(250),
        "SIGTERM shutdown took too long: {:?}",
        stop_elapsed
    );
    assert!(!pid_path.exists(), "daemon.pid should be removed on clean stop");
    let log_raw = fs::read_to_string(&log_path).unwrap();
    assert!(log_raw.contains("Paragrav background micro-daemon stopped."));

    let _ = fs::remove_dir_all(&root);
}

#[test]
fn live_cli_add_wakes_idle_daemon_fires_on_deadline_and_cli_stop_is_fast() {
    let root = unique_test_root("cli_deadline");
    let cfg = config_dir(&root);
    let log_path = cfg.join("daemon.log");
    let marker = root.join("deadline_fired.txt");

    let mut guard = spawn_daemon(&root);
    assert!(
        wait_for_log_contains(
            &log_path,
            "Paragrav background micro-daemon loop started (Rust).",
            Duration::from_secs(3)
        ),
        "daemon did not start"
    );
    thread::sleep(Duration::from_millis(120));

    // Add a 1-second delay task while daemon is sleeping indefinitely in poll(..., -1)
    let cmd_str = format!("printf 'fired_ok' > '{}'", marker.display());
    let add_start = Instant::now();
    let add_out = run_cli(
        &root,
        &[
            "task",
            "add",
            "--name",
            "quick_delay",
            "--delay",
            "1s",
            "--command",
            &cmd_str,
        ],
    );
    assert!(
        add_out.status.success(),
        "task add failed: {}",
        String::from_utf8_lossy(&add_out.stderr)
    );

    assert!(
        wait_for_file_content(&marker, "fired_ok", Duration::from_secs(5)),
        "delay task did not fire in time; log:\n{}",
        fs::read_to_string(&log_path).unwrap_or_default()
    );
    let elapsed = add_start.elapsed();
    assert_eq!(fs::read_to_string(&marker).unwrap(), "fired_ok");
    assert!(
        elapsed >= Duration::from_millis(850) && elapsed < Duration::from_millis(2800),
        "expected ~1s deadline execution, took {:?}",
        elapsed
    );

    // Stop via real CLI `agy-daemon stop`
    let stop_start = Instant::now();
    let stop_out = run_cli(&root, &["stop"]);
    let stop_elapsed = stop_start.elapsed();
    assert!(stop_out.status.success());
    let mut child = guard.take();
    let status = child.wait().unwrap();
    assert!(status.success());
    assert!(
        stop_elapsed < Duration::from_millis(500),
        "CLI stop took too long: {:?}",
        stop_elapsed
    );

    let _ = fs::remove_dir_all(&root);
}

#[test]
fn live_watch_file_fires_promptly_via_inotify_without_waiting_interval() {
    let root = unique_test_root("watch_file");
    let cfg = config_dir(&root);
    let log_path = cfg.join("daemon.log");
    let watched = root.join("watched.txt");
    let marker = root.join("watch_fired.txt");
    fs::write(&watched, "v1").unwrap();

    let mut guard = spawn_daemon(&root);
    assert!(
        wait_for_log_contains(
            &log_path,
            "Paragrav background micro-daemon loop started (Rust).",
            Duration::from_secs(3)
        ),
        "daemon did not start"
    );
    thread::sleep(Duration::from_millis(100));

    // Configure a 60-second fallback interval; inotify must fire in < 1.5s!
    let cmd_str = format!("printf 'watch_ok' > '{}'", marker.display());
    let add_out = run_cli(
        &root,
        &[
            "task",
            "add",
            "--name",
            "fw_test",
            "--watch-file",
            &watched.to_string_lossy(),
            "--interval",
            "60s",
            "--command",
            &cmd_str,
        ],
    );
    assert!(add_out.status.success());

    // Wait for daemon to wake via tasks.json inotify, arm watch_file inotify, and seed last_mtime
    thread::sleep(Duration::from_millis(200));
    assert!(!marker.exists(), "watch_file should only seed on first pass, not fire");

    // Modify watched file (after 200ms so coarse kernel mtime advances cleanly)
    let modify_start = Instant::now();
    fs::write(&watched, "v2_modified").unwrap();

    assert!(
        wait_for_file_content(&marker, "watch_ok", Duration::from_secs(5)),
        "watch_file did not trigger promptly via inotify; log:\n{}",
        fs::read_to_string(&log_path).unwrap_or_default()
    );
    let latency = modify_start.elapsed();
    assert_eq!(fs::read_to_string(&marker).unwrap(), "watch_ok");
    assert!(
        latency < Duration::from_secs(2),
        "watch_file should wake via inotify immediately, not wait 60s; took {:?}",
        latency
    );

    let pid = guard.pid();
    unsafe {
        let _ = kill(pid, SIGTERM);
    }
    let mut child = guard.take();
    assert!(child.wait().unwrap().success());

    let _ = fs::remove_dir_all(&root);
}

#[test]
fn live_webhook_binds_and_releases_port_via_cli_remove() {
    use std::io::{Read, Write};
    use std::net::{TcpListener, TcpStream};

    let root = unique_test_root("webhook_cli");
    let cfg = config_dir(&root);
    let log_path = cfg.join("daemon.log");

    let probe = TcpListener::bind("127.0.0.1:0").unwrap();
    let port = probe.local_addr().unwrap().port();
    drop(probe);

    let mut guard = spawn_daemon(&root);
    assert!(
        wait_for_log_contains(
            &log_path,
            "Paragrav background micro-daemon loop started (Rust).",
            Duration::from_secs(3)
        ),
        "daemon did not start"
    );

    let port_str = port.to_string();
    let add_out = run_cli(
        &root,
        &[
            "task",
            "add",
            "--name",
            "wh_live",
            "--webhook-port",
            &port_str,
            "--webhook-token",
            "tok_test_123",
            "--command",
            "true",
        ],
    );
    assert!(add_out.status.success());

    let start = Instant::now();
    let mut active = false;
    while start.elapsed() < Duration::from_secs(3) {
        if let Ok(mut s) = TcpStream::connect(("127.0.0.1", port)) {
            let _ = s.write_all(b"GET / HTTP/1.1\r\n\r\n");
            let mut resp = String::new();
            let _ = s.read_to_string(&mut resp);
            if resp.starts_with("HTTP/1.1 404") {
                active = true;
                break;
            }
        }
        thread::sleep(Duration::from_millis(20));
    }
    assert!(active, "live webhook did not bind port {}", port);

    let rm_out = run_cli(&root, &["task", "remove", "wh_live"]);
    assert!(rm_out.status.success());

    let rel = Instant::now();
    let mut freed = false;
    while rel.elapsed() < Duration::from_secs(3) {
        if let Ok(l) = TcpListener::bind(("127.0.0.1", port)) {
            drop(l);
            freed = true;
            break;
        }
        thread::sleep(Duration::from_millis(20));
    }
    assert!(freed, "live webhook port {} not released after task remove", port);

    let pid = guard.pid();
    unsafe {
        let _ = kill(pid, SIGTERM);
    }
    let mut child = guard.take();
    assert!(child.wait().unwrap().success());

    let _ = fs::remove_dir_all(&root);
}
