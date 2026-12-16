#[cfg(unix)]
use std::fs::{self, File};
#[cfg(unix)]
use std::io::{self, Read};
#[cfg(unix)]
use std::os::raw::c_int;

#[cfg(unix)]
extern "C" {
    fn kill(pid: c_int, sig: c_int) -> c_int;
}

fn basename_bytes(arg: &[u8]) -> &[u8] {
    match arg.iter().rposition(|&b| b == b'/') {
        Some(pos) => &arg[pos + 1..],
        None => arg,
    }
}

fn is_core_binary_name(arg: &[u8]) -> bool {
    matches!(
        basename_bytes(arg),
        b"language_server" | b"liblanguage_server.so"
    )
}

fn is_loader_binary_name(arg: &[u8]) -> bool {
    let base = basename_bytes(arg);
    base == b"libloader.so"
        || base == b"ld-linux-aarch64.so.1"
        || (base.starts_with(b"ld-linux-") && base.contains(&b'.'))
}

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
pub(crate) fn is_orphan_core_cmdline(cmdline: &[u8]) -> bool {
    let trimmed = match cmdline.iter().rposition(|&b| b != 0) {
        Some(last) => &cmdline[..=last],
        None => return false,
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
            return args.next().map(is_core_binary_name).unwrap_or(false);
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

#[cfg(unix)]
fn read_cmdline(f: &mut File, buf: &mut [u8]) -> usize {
    let mut total = 0usize;
    while total < buf.len() {
        match f.read(&mut buf[total..]) {
            Ok(0) => break,
            Ok(n) => total += n,
            Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
            Err(_) => break,
        }
    }
    total
}

#[cfg(unix)]
pub fn kill_orphan_cores(my_pid: i32) -> bool {
    let Ok(entries) = fs::read_dir("/proc") else {
        return false;
    };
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
        if pid <= 0 || pid == my_pid {
            continue;
        }
        let cmdline_path = entry.path().join("cmdline");
        let Ok(mut f) = File::open(&cmdline_path) else {
            continue;
        };
        let n = read_cmdline(&mut f, &mut buf);
        if n > 0 && is_orphan_core_cmdline(&buf[..n]) {
            unsafe {
                if kill(pid, 9) == 0 {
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
    use super::is_orphan_core_cmdline;

    #[test]
    fn matches_direct_and_loader_core_invocations() {
        assert!(is_orphan_core_cmdline(
            b"/data/user/0/com.paragrav/files/runtime/bin/language_server\0--standalone\0"
        ));
        assert!(is_orphan_core_cmdline(
            b"/data/app/~~abc/com.paragrav/lib/arm64/liblanguage_server.so\0--port\045157\0"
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
}
