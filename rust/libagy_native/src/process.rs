#[cfg(unix)]
use std::fs::{self, File};
#[cfg(unix)]
use std::io::{self, Read};
#[cfg(unix)]
use std::os::raw::c_int;

#[cfg(unix)]
const SIGKILL: c_int = 9;

#[cfg(unix)]
extern "C" {
    fn kill(pid: c_int, sig: c_int) -> c_int;
}

#[cfg(any(unix, test))]
fn basename_bytes(arg: &[u8]) -> &[u8] {
    match arg.iter().rposition(|&b| b == b'/') {
        Some(pos) => &arg[pos + 1..],
        None => arg,
    }
}

#[cfg(any(unix, test))]
fn is_core_binary_name(arg: &[u8]) -> bool {
    matches!(
        basename_bytes(arg),
        b"language_server" | b"liblanguage_server.so"
    )
}

#[cfg(any(unix, test))]
fn is_loader_binary_name(arg: &[u8]) -> bool {
    let base = basename_bytes(arg);
    base == b"libloader.so"
        || base == b"ld-linux-aarch64.so.1"
        || (base.starts_with(b"ld-linux-") && base.contains(&b'.'))
}

#[cfg(any(unix, test))]
fn loader_flag_takes_value(flag: &[u8]) -> bool {
    matches!(
        flag,
        b"--library-path"
            | b"--preload"
            | b"--audit"
            | b"--argv0"
            | b"--inhibit-rpath"
            | b"--glibc-hwcaps-prepend"
            | b"--glibc-hwcaps-mask"
    )
}

/// Returns true ONLY when the NUL-delimited `/proc/<pid>/cmdline` invokes
/// `language_server` / `liblanguage_server.so` as its actual executable
/// (either directly in `argv[0]` or as the target binary of a dynamic loader
/// like `libloader.so` / `ld-linux-aarch64.so.1`). Zero heap allocation.
///
/// When `truncated` is true (buffer filled without EOF), an unterminated final
/// token is treated as incomplete so a truncated `language_server_helper` cannot
/// falsely match `language_server`.
#[cfg(any(unix, test))]
pub(crate) fn is_orphan_core_cmdline_checked(cmdline: &[u8], truncated: bool) -> bool {
    let trimmed = if truncated {
        // Keep only NUL-terminated tokens when the read buffer was truncated mid-stream.
        match cmdline.iter().rposition(|&b| b == 0) {
            Some(last_nul) => match cmdline[..last_nul].iter().rposition(|&b| b != 0) {
                Some(last) => &cmdline[..=last],
                None => return false,
            },
            None => return false,
        }
    } else {
        match cmdline.iter().rposition(|&b| b != 0) {
            Some(last) => &cmdline[..=last],
            None => return false,
        }
    };
    let mut args = trimmed.split(|&b| b == 0);
    let Some(exe) = args.next() else {
        return false;
    };
    if exe.is_empty() {
        return false;
    }
    if is_core_binary_name(exe) {
        return true;
    }
    if !is_loader_binary_name(exe) {
        return false;
    }

    while let Some(tok) = args.next() {
        if tok == b"--" {
            return args.next().is_some_and(is_core_binary_name);
        }
        if tok.starts_with(b"--") {
            if loader_flag_takes_value(tok) {
                let _ = args.next();
            }
            continue;
        }
        return is_core_binary_name(tok);
    }
    false
}

#[cfg(test)]
pub(crate) fn is_orphan_core_cmdline(cmdline: &[u8]) -> bool {
    is_orphan_core_cmdline_checked(cmdline, false)
}

#[cfg(unix)]
fn read_cmdline(f: &mut File, buf: &mut [u8]) -> (usize, bool) {
    let mut total = 0usize;
    while total < buf.len() {
        match f.read(&mut buf[total..]) {
            Ok(0) => return (total, false),
            Ok(n) => total += n,
            Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
            Err(_) => return (total, false),
        }
    }
    // Check whether more bytes remain beyond `buf.len()`.
    let mut extra = [0u8; 1];
    let truncated = loop {
        match f.read(&mut extra) {
            Ok(0) => break false,
            Ok(_) => break true,
            Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
            Err(_) => break false,
        }
    };
    (total, truncated)
}

#[cfg(unix)]
pub fn kill_orphan_cores(my_pid: i32) -> bool {
    let Ok(entries) = fs::read_dir("/proc") else {
        return false;
    };
    let self_pid = std::process::id() as i32;
    let mut killed = false;
    let mut buf = [0u8; 4096];
    for entry in entries.flatten() {
        let name = entry.file_name();
        let Some(name_str) = name.to_str() else {
            continue;
        };
        let Ok(pid) = name_str.parse::<i32>() else {
            continue;
        };
        // Never kill PID <= 1 (init/process groups), caller PID, or current process PID.
        if pid <= 1 || pid == my_pid || pid == self_pid {
            continue;
        }
        let cmdline_path = entry.path().join("cmdline");
        let Ok(mut f) = File::open(&cmdline_path) else {
            continue;
        };
        let (n, truncated) = read_cmdline(&mut f, &mut buf);
        if n > 0 && is_orphan_core_cmdline_checked(&buf[..n], truncated) {
            // SAFETY: `pid > 1`, verified not self/caller, and matched orphan core cmdline.
            unsafe {
                if kill(pid, SIGKILL) == 0 {
                    killed = true;
                }
            }
        }
    }
    killed
}

#[cfg(not(unix))]
pub fn kill_orphan_cores(_my_pid: i32) -> bool {
    false
}

#[cfg(test)]
mod tests {
    use super::{is_orphan_core_cmdline, is_orphan_core_cmdline_checked};

    #[test]
    fn matches_direct_and_loader_core_invocations() {
        assert!(is_orphan_core_cmdline(
            b"/data/user/0/com.paragrav/files/runtime/bin/language_server\0--standalone\0"
        ));
        assert!(is_orphan_core_cmdline(
            b"/data/app/~~abc/com.paragrav/lib/arm64/liblanguage_server.so\0--port\x0045157\0"
        ));
        assert!(is_orphan_core_cmdline(b"language_server\0"));
        assert!(is_orphan_core_cmdline(
            b"/data/app/com.paragrav/lib/arm64/libloader.so\0--library-path\0/data/user/0/com.paragrav/files/runtime/lib\0--preload\0/data/user/0/com.paragrav/files/runtime/lib/liblse_compat.so\0/data/app/com.paragrav/lib/arm64/liblanguage_server.so\0--standalone\0"
        ));
        assert!(is_orphan_core_cmdline(
            b"/lib/ld-linux-aarch64.so.1\0--inhibit-cache\0--library-path=/tmp/lib\0/opt/bin/language_server\0--foo\0"
        ));
        assert!(is_orphan_core_cmdline(
            b"/usr/bin/libloader.so\0--library-path\0/lib\0--\0/opt/liblanguage_server.so\0"
        ));
    }

    #[test]
    fn ignores_unrelated_commands_mentioning_language_server_in_args() {
        assert!(!is_orphan_core_cmdline(b""));
        assert!(!is_orphan_core_cmdline(b"\0\0"));
        assert!(!is_orphan_core_cmdline(
            b"grep\0language_server\0/var/log/app.log\0"
        ));
        assert!(!is_orphan_core_cmdline(
            b"/usr/bin/tar\0-xf\0language_server.tar.gz\0"
        ));
        assert!(!is_orphan_core_cmdline(
            b"/system/bin/sh\0-c\0pgrep -f liblanguage_server.so\0"
        ));
        assert!(!is_orphan_core_cmdline(
            b"python3\0script.py\0--target\0language_server\0"
        ));
        assert!(!is_orphan_core_cmdline(
            b"/data/app/com.paragrav/lib/arm64/libloader.so\0--library-path\0/lib\0/usr/bin/grep\0liblanguage_server.so\0"
        ));
        assert!(!is_orphan_core_cmdline(
            b"/data/app/com.paragrav/lib/arm64/libloader.so\0--library-path\0/tmp/language_server\0/usr/bin/true\0"
        ));
        assert!(!is_orphan_core_cmdline(
            b"/usr/bin/language_server_helper\0--run\0"
        ));
    }

    #[test]
    fn truncated_cmdline_does_not_false_match_incomplete_trailing_token() {
        // Truncated before NUL: could be `/usr/bin/language_server_helper` cut off mid-name.
        assert!(!is_orphan_core_cmdline_checked(
            b"/usr/bin/language_server",
            true
        ));
        assert!(!is_orphan_core_cmdline_checked(
            b"/usr/bin/libloader.so\0/usr/bin/language_server",
            true
        ));
        // Complete NUL-terminated target followed by truncated trailing args still matches.
        assert!(is_orphan_core_cmdline_checked(
            b"/usr/bin/language_server\0--very-long-arg",
            true
        ));
    }
}
