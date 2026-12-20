use std::fs::{File, OpenOptions};
use std::io::{self, Read};
#[cfg(any(target_os = "linux", target_os = "android"))]
use std::os::unix::fs::OpenOptionsExt;
use std::path::Path;

#[cfg(all(
    any(target_os = "linux", target_os = "android"),
    any(target_arch = "aarch64", target_arch = "arm")
))]
const O_NOFOLLOW_FLAG: i32 = 0o100000;

#[cfg(all(
    any(target_os = "linux", target_os = "android"),
    not(any(target_arch = "aarch64", target_arch = "arm"))
))]
const O_NOFOLLOW_FLAG: i32 = 0o400000;

pub const MAX_TEXT_FILE_BYTES: u64 = 16 * 1024 * 1024; // 16 MiB
pub const BINARY_PROBE_BYTES: usize = 8192;

/// Reads a bounded text file, rejecting empty, oversized (`> 16 MiB`), or binary
/// files (any NUL byte inside the initial 8 KiB probe) without reading the whole file.
pub fn read_text_from_reader<R: Read>(mut reader: R, meta_len: u64) -> Option<Vec<u8>> {
    if meta_len == 0 || meta_len > MAX_TEXT_FILE_BYTES {
        return None;
    }
    let mut probe = [0u8; BINARY_PROBE_BYTES];
    let mut probe_len = 0usize;
    while probe_len < BINARY_PROBE_BYTES {
        match reader.read(&mut probe[probe_len..]) {
            Ok(0) => break,
            Ok(n) => probe_len += n,
            Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
            Err(_) => return None,
        }
    }
    if probe_len == 0 || probe[..probe_len].contains(&0) {
        return None;
    }
    let cap = (meta_len as usize)
        .min(MAX_TEXT_FILE_BYTES as usize)
        .max(probe_len);
    let mut buf = Vec::with_capacity(cap);
    buf.extend_from_slice(&probe[..probe_len]);
    if probe_len == BINARY_PROBE_BYTES {
        let remaining_limit = (MAX_TEXT_FILE_BYTES as usize)
            .saturating_sub(probe_len)
            .saturating_add(1);
        if reader
            .take(remaining_limit as u64)
            .read_to_end(&mut buf)
            .is_err()
        {
            return None;
        }
        if buf.len() as u64 > MAX_TEXT_FILE_BYTES {
            return None;
        }
    }
    Some(buf)
}

pub fn read_text_file_bounded(path: &Path, meta_len: u64) -> Option<Vec<u8>> {
    if meta_len == 0 || meta_len > MAX_TEXT_FILE_BYTES {
        return None;
    }
    let mut opts = OpenOptions::new();
    opts.read(true);
    #[cfg(any(target_os = "linux", target_os = "android"))]
    opts.custom_flags(O_NOFOLLOW_FLAG);
    let f: File = opts.open(path).ok()?;
    let opened_meta = f.metadata().ok()?;
    if !opened_meta.is_file() || opened_meta.len() > MAX_TEXT_FILE_BYTES {
        return None;
    }
    read_text_from_reader(f, opened_meta.len())
}

/// Checks whether `bytes` begins with `/data/(data|user/<digits>)/<pkg>/files/usr`,
/// returning the full matched byte length.
pub fn is_android_prefix_at(bytes: &[u8]) -> Option<usize> {
    if !bytes.starts_with(b"/data/") {
        return None;
    }
    let mut rest = &bytes[6..];
    let mut prefix_len = 6usize;
    if rest.starts_with(b"data/") {
        prefix_len += 5;
        rest = &rest[5..];
    } else if rest.starts_with(b"user/") {
        let after_user = &rest[5..];
        let digits = after_user.iter().take_while(|b| b.is_ascii_digit()).count();
        if digits > 0 && after_user.get(digits) == Some(&b'/') {
            prefix_len += 5 + digits + 1;
            rest = &after_user[digits + 1..];
        } else {
            return None;
        }
    } else {
        return None;
    }
    let pkg_len = rest
        .iter()
        .take_while(|&&b| {
            b != b'/'
                && b != b'\n'
                && b != b'\r'
                && b != 0
                && b != b' '
                && b != b'\t'
                && b != b'"'
                && b != b'\''
        })
        .count();
    if pkg_len > 0 && rest[pkg_len..].starts_with(b"/files/usr") {
        Some(prefix_len + pkg_len + b"/files/usr".len())
    } else {
        None
    }
}

#[inline]
fn find_data_prefix(haystack: &[u8]) -> Option<usize> {
    const NEEDLE: &[u8; 6] = b"/data/";
    if haystack.len() < NEEDLE.len() {
        return None;
    }
    let mut pos = 0usize;
    let limit = haystack.len() - NEEDLE.len();
    while pos <= limit {
        // Scan for leading '/' first for fast skipping across large files.
        let rel = haystack[pos..=limit].iter().position(|&b| b == b'/')?;
        let idx = pos + rel;
        if &haystack[idx..idx + 6] == NEEDLE {
            return Some(idx);
        }
        pos = idx + 1;
    }
    None
}

/// Replaces `/data/(data|user/<digits>)/<pkg>/files/usr` with `target_prefix`.
///
/// Fast-skips with zero heap allocation when no prefix needs rewriting.
pub fn rewrite_android_prefixes(bytes: &[u8], target_prefix: &[u8]) -> Option<Vec<u8>> {
    let mut out: Option<Vec<u8>> = None;
    let mut copied_until = 0usize;
    let mut scan = 0usize;

    while let Some(rel) = find_data_prefix(&bytes[scan..]) {
        let hit = scan + rel;
        if let Some(full_len) = is_android_prefix_at(&bytes[hit..]) {
            let found = &bytes[hit..hit + full_len];
            if found != target_prefix {
                let buf = out.get_or_insert_with(|| Vec::with_capacity(bytes.len()));
                buf.extend_from_slice(&bytes[copied_until..hit]);
                buf.extend_from_slice(target_prefix);
                copied_until = hit + full_len;
            }
            scan = hit + full_len;
        } else {
            scan = hit + 1;
        }
    }

    if let Some(mut buf) = out {
        buf.extend_from_slice(&bytes[copied_until..]);
        Some(buf)
    } else {
        None
    }
}

/// Rewrites line 1 `#! */usr/bin/env <prog>` -> `#!<target_prefix>/bin/<prog>`,
/// preserving `env` when flags (e.g. `-S`), `KEY=VAL` assignments, or absolute
/// paths follow `/usr/bin/env` (`#!<target_prefix>/bin/env -S ...`).
pub fn rewrite_env_shebang(bytes: &[u8], target_prefix: &[u8]) -> Option<Vec<u8>> {
    if !bytes.starts_with(b"#!") {
        return None;
    }
    let line_end = bytes.iter().position(|&b| b == b'\n').unwrap_or(bytes.len());
    let first_line = &bytes[2..line_end];
    let ws = first_line
        .iter()
        .position(|&b| b != b' ' && b != b'\t')
        .unwrap_or(first_line.len());
    let after_ws = &first_line[ws..];
    if !after_ws.starts_with(b"/usr/bin/env") {
        return None;
    }
    let after_env = &after_ws[b"/usr/bin/env".len()..];
    if after_env.is_empty() || (after_env[0] != b' ' && after_env[0] != b'\t') {
        return None;
    }
    let prog_start = after_env
        .iter()
        .position(|&b| b != b' ' && b != b'\t')
        .unwrap_or(after_env.len());
    if prog_start >= after_env.len() {
        return None;
    }
    let tail = &after_env[prog_start..];
    let first_tok_end = tail
        .iter()
        .position(|&b| b == b' ' || b == b'\t' || b == b'\r')
        .unwrap_or(tail.len());
    let first_tok = &tail[..first_tok_end];
    if first_tok.is_empty() {
        return None;
    }
    let preserve_env = first_tok.starts_with(b"-")
        || first_tok.contains(&b'=')
        || first_tok.starts_with(b"/");
    let mut out = Vec::with_capacity(bytes.len() + target_prefix.len() + 8);
    out.extend_from_slice(b"#!");
    out.extend_from_slice(target_prefix);
    if preserve_env {
        out.extend_from_slice(b"/bin/env ");
    } else {
        out.extend_from_slice(b"/bin/");
    }
    out.extend_from_slice(tail);
    out.extend_from_slice(&bytes[line_end..]);
    Some(out)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::cell::Cell;
    use std::rc::Rc;

    struct CountingReader<'a> {
        data: &'a [u8],
        pos: usize,
        bytes_read: Rc<Cell<usize>>,
    }

    impl<'a> Read for CountingReader<'a> {
        fn read(&mut self, out: &mut [u8]) -> io::Result<usize> {
            let rem = self.data.len().saturating_sub(self.pos);
            let n = rem.min(out.len());
            out[..n].copy_from_slice(&self.data[self.pos..self.pos + n]);
            self.pos += n;
            self.bytes_read.set(self.bytes_read.get() + n);
            Ok(n)
        }
    }

    #[test]
    fn rewrites_termux_and_user_prefixes_and_skips_unchanged() {
        let target = b"/data/user/0/com.paragrav/files/usr";
        let input = b"#!/data/data/com.termux/files/usr/bin/bash\nFOO=/data/user/0/com.paragrav.dev/files/usr/lib\n";
        let out = rewrite_android_prefixes(input, target).unwrap();
        assert_eq!(
            String::from_utf8_lossy(&out),
            "#!/data/user/0/com.paragrav/files/usr/bin/bash\nFOO=/data/user/0/com.paragrav/files/usr/lib\n"
        );
        // Already rewritten -> None (no changes)
        assert!(rewrite_android_prefixes(&out, target).is_none());
        // No /data/ at all -> None
        assert!(rewrite_android_prefixes(b"echo hello world\n", target).is_none());
    }

    #[test]
    fn rewrites_env_shebang_preserving_flags_and_assignments() {
        let target = b"/data/user/0/com.paragrav/files/usr";
        assert_eq!(
            String::from_utf8_lossy(&rewrite_env_shebang(b"#!/usr/bin/env bash\n", target).unwrap()),
            "#!/data/user/0/com.paragrav/files/usr/bin/bash\n"
        );
        assert_eq!(
            String::from_utf8_lossy(
                &rewrite_env_shebang(b"#!/usr/bin/env -S python3 -u\n", target).unwrap()
            ),
            "#!/data/user/0/com.paragrav/files/usr/bin/env -S python3 -u\n"
        );
        assert_eq!(
            String::from_utf8_lossy(
                &rewrite_env_shebang(b"#!/usr/bin/env FOO=1 bash\n", target).unwrap()
            ),
            "#!/data/user/0/com.paragrav/files/usr/bin/env FOO=1 bash\n"
        );
        assert_eq!(
            String::from_utf8_lossy(
                &rewrite_env_shebang(b"#!/usr/bin/env /bin/sh\n", target).unwrap()
            ),
            "#!/data/user/0/com.paragrav/files/usr/bin/env /bin/sh\n"
        );
        // Empty program (whitespace/CR only) must NOT produce a broken `.../bin/\r\n` shebang.
        assert!(rewrite_env_shebang(b"#!/usr/bin/env   \r\n", target).is_none());
        assert!(rewrite_env_shebang(b"#!/usr/bin/env\t\n", target).is_none());
    }

    #[test]
    fn skips_oversized_and_binary_without_full_read() {
        let cnt = Rc::new(Cell::new(0usize));
        let r = CountingReader {
            data: b"text",
            pos: 0,
            bytes_read: Rc::clone(&cnt),
        };
        assert!(read_text_from_reader(r, MAX_TEXT_FILE_BYTES + 1).is_none());
        assert_eq!(cnt.get(), 0);

        let mut elf = vec![b'X'; 64 * 1024];
        elf[..8].copy_from_slice(b"\x7fELF\x02\x01\x01\x00");
        let cnt2 = Rc::new(Cell::new(0usize));
        let r2 = CountingReader {
            data: &elf,
            pos: 0,
            bytes_read: Rc::clone(&cnt2),
        };
        assert!(read_text_from_reader(r2, elf.len() as u64).is_none());
        assert!(cnt2.get() <= BINARY_PROBE_BYTES);
    }
}
