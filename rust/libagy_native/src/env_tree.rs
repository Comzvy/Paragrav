#[cfg(unix)]
use agy_common::prefix::is_android_prefix_at;
use agy_common::prefix::{
    read_text_file_bounded, rewrite_android_prefixes, rewrite_env_shebang,
};
#[cfg(unix)]
use std::ffi::OsStr;
use std::fs::{self, OpenOptions};
use std::io::Write;
#[cfg(unix)]
use std::os::unix::ffi::OsStrExt;
#[cfg(unix)]
use std::os::unix::fs::{symlink, PermissionsExt};
use std::path::{Path, PathBuf};
use std::process;
use std::sync::atomic::{AtomicU64, Ordering};

const MAX_WALK_DEPTH: usize = 64;
const TMP_FILE_PREFIX: &str = ".agyfix.";
const TMP_LINK_PREFIX: &str = ".agy-link.";

static TMP_SEQ: AtomicU64 = AtomicU64::new(0);

fn is_temp_entry(path: &Path) -> bool {
    path.file_name()
        .and_then(|n| n.to_str())
        .is_some_and(|name| name.starts_with(TMP_FILE_PREFIX) || name.starts_with(TMP_LINK_PREFIX))
}

fn next_temp_path(target: &Path, prefix: &str) -> PathBuf {
    let seq = TMP_SEQ.fetch_add(1, Ordering::Relaxed);
    target.with_file_name(format!("{}{}.{}", prefix, process::id(), seq))
}

#[cfg(unix)]
fn rewrite_symlink(p: &Path, target_prefix: &str, count: &mut i32) {
    if let Ok(link_target) = fs::read_link(p) {
        let raw = link_target.as_os_str().as_bytes();
        if let Some(plen) = is_android_prefix_at(raw) {
            let suffix = &raw[plen..];
            if suffix.is_empty() || suffix.starts_with(b"/") {
                let mut new_bytes = Vec::with_capacity(target_prefix.len() + suffix.len());
                new_bytes.extend_from_slice(target_prefix.as_bytes());
                new_bytes.extend_from_slice(suffix);
                if new_bytes.as_slice() != raw {
                    let new_target = OsStr::from_bytes(&new_bytes);
                    for _ in 0..8 {
                        let tmp = next_temp_path(p, TMP_LINK_PREFIX);
                        match symlink(new_target, &tmp) {
                            Ok(()) => {
                                if fs::rename(&tmp, p).is_ok() {
                                    *count = count.saturating_add(1);
                                } else {
                                    let _ = fs::remove_file(&tmp);
                                }
                                return;
                            }
                            Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => continue,
                            Err(_) => return,
                        }
                    }
                }
            }
        }
    }
}

#[cfg(not(unix))]
fn rewrite_symlink(_p: &Path, _target_prefix: &str, _count: &mut i32) {}

fn atomic_replace_file(p: &Path, meta: &fs::Metadata, buf: &[u8]) -> bool {
    for _ in 0..8 {
        let tmp = next_temp_path(p, TMP_FILE_PREFIX);
        let file = match OpenOptions::new().write(true).create_new(true).open(&tmp) {
            Ok(f) => f,
            Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => continue,
            Err(_) => return false,
        };
        let write_ok = (|| -> std::io::Result<()> {
            let mut out = file;
            out.write_all(buf)?;
            #[cfg(unix)]
            {
                let mode = meta.permissions().mode() & 0o7777;
                let _ = out.set_permissions(fs::Permissions::from_mode(mode));
            }
            #[cfg(not(unix))]
            let _ = meta;
            // Explicitly drop/close `out` before renaming onto `p`.
            drop(out);
            Ok(())
        })();
        if write_ok.is_ok() && fs::rename(&tmp, p).is_ok() {
            return true;
        }
        let _ = fs::remove_file(&tmp);
        return false;
    }
    false
}

pub fn prepare_env_tree(root: &Path, target_prefix: &str) -> i32 {
    let mut fixed_count = 0i32;
    let script_roots = ["bin", "etc", "lib", "libexec", "share", "include", "var"];
    let target_bytes = target_prefix.as_bytes();

    fn walk(
        dir: &Path,
        in_script_dir: bool,
        target_prefix: &str,
        target_bytes: &[u8],
        depth: usize,
        count: &mut i32,
    ) {
        if depth >= MAX_WALK_DEPTH {
            return;
        }
        let Ok(entries) = fs::read_dir(dir) else {
            return;
        };
        // Snapshot directory entries before modifying files inside `dir`.
        let paths: Vec<PathBuf> = entries.flatten().map(|e| e.path()).collect();
        for p in paths {
            if is_temp_entry(&p) {
                continue;
            }
            let Ok(meta) = fs::symlink_metadata(&p) else {
                continue;
            };
            if meta.file_type().is_symlink() {
                rewrite_symlink(&p, target_prefix, count);
            } else if meta.is_dir() {
                walk(
                    &p,
                    in_script_dir,
                    target_prefix,
                    target_bytes,
                    depth + 1,
                    count,
                );
            } else if in_script_dir && meta.is_file() {
                let Some(mut buf) = read_text_file_bounded(&p, meta.len()) else {
                    continue;
                };
                let mut changed = false;
                if let Some(next) = rewrite_env_shebang(&buf, target_bytes) {
                    buf = next;
                    changed = true;
                }
                if let Some(next) = rewrite_android_prefixes(&buf, target_bytes) {
                    buf = next;
                    changed = true;
                }
                if changed && atomic_replace_file(&p, &meta, &buf) {
                    *count = count.saturating_add(1);
                }
            }
        }
    }

    let Ok(top_entries) = fs::read_dir(root) else {
        return -1;
    };
    let top_paths: Vec<PathBuf> = top_entries.flatten().map(|e| e.path()).collect();
    for p in top_paths {
        if is_temp_entry(&p) {
            continue;
        }
        let Ok(meta) = fs::symlink_metadata(&p) else {
            continue;
        };
        if meta.file_type().is_symlink() {
            rewrite_symlink(&p, target_prefix, &mut fixed_count);
        } else if meta.is_dir() {
            let is_script = p
                .file_name()
                .and_then(|n| n.to_str())
                .is_some_and(|n| script_roots.contains(&n));
            walk(
                &p,
                is_script,
                target_prefix,
                target_bytes,
                1,
                &mut fixed_count,
            );
        }
    }
    fixed_count
}

#[cfg(test)]
mod tests {
    use super::*;
    use agy_common::prefix::{read_text_from_reader, BINARY_PROBE_BYTES, MAX_TEXT_FILE_BYTES};
    use std::cell::Cell;
    use std::fs::File;
    use std::io::{self, Read};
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
    fn skips_oversized_and_binary_files_without_full_read() {
        let large_count = Rc::new(Cell::new(0usize));
        let large_reader = CountingReader {
            data: b"#!/data/data/com.termux/files/usr/bin/sh\n",
            pos: 0,
            bytes_read: Rc::clone(&large_count),
        };
        assert!(read_text_from_reader(large_reader, MAX_TEXT_FILE_BYTES + 1).is_none());
        assert_eq!(large_count.get(), 0, "oversized file should not be read");

        let mut bin_payload = vec![b'A'; 256 * 1024];
        bin_payload[0..8].copy_from_slice(b"\x7fELF\x02\x01\x01\x00");
        let bin_count = Rc::new(Cell::new(0usize));
        let bin_reader = CountingReader {
            data: &bin_payload,
            pos: 0,
            bytes_read: Rc::clone(&bin_count),
        };
        assert!(read_text_from_reader(bin_reader, bin_payload.len() as u64).is_none());
        assert!(
            bin_count.get() <= BINARY_PROBE_BYTES,
            "binary probe read {} bytes (limit {})",
            bin_count.get(),
            BINARY_PROBE_BYTES
        );

        let text_payload = vec![b'x'; 20 * 1024];
        let text_count = Rc::new(Cell::new(0usize));
        let text_reader = CountingReader {
            data: &text_payload,
            pos: 0,
            bytes_read: Rc::clone(&text_count),
        };
        let out = read_text_from_reader(text_reader, text_payload.len() as u64).unwrap();
        assert_eq!(out.len(), text_payload.len());
        assert_eq!(text_count.get(), text_payload.len());
    }

    #[test]
    fn prepare_env_tree_rewrites_text_and_skips_binary_and_oversized() {
        let root = std::env::temp_dir().join(format!("agy_env_tree_test_{}", process::id()));
        let _ = fs::remove_dir_all(&root);
        let bin_dir = root.join("bin");
        fs::create_dir_all(&bin_dir).unwrap();

        let script = bin_dir.join("hello.sh");
        fs::write(&script, b"#!/data/data/com.termux/files/usr/bin/bash\necho ok\n").unwrap();

        let elf = bin_dir.join("tool.elf");
        let mut elf_bytes =
            b"\x7fELF\x02\x01\x01\x00/data/data/com.termux/files/usr/bin/bash".to_vec();
        elf_bytes.resize(32 * 1024, b'Z');
        fs::write(&elf, &elf_bytes).unwrap();

        let huge = bin_dir.join("huge.txt");
        {
            let mut f = File::create(&huge).unwrap();
            f.write_all(b"/data/data/com.termux/files/usr/bin/bash\n").unwrap();
            f.set_len(MAX_TEXT_FILE_BYTES + 4096).unwrap();
        }

        let fixed = prepare_env_tree(&root, "/data/user/0/com.paragrav/files/usr");
        assert_eq!(fixed, 1);
        assert_eq!(
            fs::read_to_string(&script).unwrap(),
            "#!/data/user/0/com.paragrav/files/usr/bin/bash\necho ok\n"
        );
        assert_eq!(fs::read(&elf).unwrap(), elf_bytes);
        let mut huge_head = [0u8; 41];
        File::open(&huge).unwrap().read_exact(&mut huge_head).unwrap();
        assert_eq!(&huge_head, b"/data/data/com.termux/files/usr/bin/bash\n");

        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn rewrite_env_shebang_preserves_env_flags() {
        let target = b"/data/user/0/com.paragrav/files/usr";
        assert_eq!(
            String::from_utf8_lossy(
                &rewrite_env_shebang(b"#!/usr/bin/env -S python3 -u\n", target).unwrap()
            ),
            "#!/data/user/0/com.paragrav/files/usr/bin/env -S python3 -u\n"
        );
        assert_eq!(
            String::from_utf8_lossy(
                &rewrite_env_shebang(b"#!/usr/bin/env bash\n", target).unwrap()
            ),
            "#!/data/user/0/com.paragrav/files/usr/bin/bash\n"
        );
    }

    #[test]
    fn prepare_env_tree_returns_negative_on_missing_root() {
        let missing = std::env::temp_dir().join(format!(
            "agy_env_tree_missing_{}_{}",
            process::id(),
            TMP_SEQ.fetch_add(1, Ordering::Relaxed)
        ));
        let _ = fs::remove_dir_all(&missing);
        assert_eq!(
            prepare_env_tree(&missing, "/data/user/0/com.paragrav/files/usr"),
            -1
        );
    }
}
