use agy_common::prefix::{
    read_text_file_bounded, rewrite_android_prefixes, rewrite_env_shebang,
};
use std::env;
use std::fs::{self, OpenOptions};
use std::io::Write;
#[cfg(unix)]
use std::os::unix::fs::PermissionsExt;
use std::path::{Path, PathBuf};
use std::process;
use std::sync::atomic::{AtomicU64, Ordering};

const MAX_WALK_DEPTH: usize = 64;
const TMP_PREFIX: &str = ".agyfix.";
static TMP_SEQ: AtomicU64 = AtomicU64::new(0);

const USAGE: &str = "\
agy-fix-paths - Paragrav Android prefix & shebang rewriter
Usage: agy-fix-paths [OPTIONS] [PATH...]

Rewrites hardcoded Android/Termux prefixes and /usr/bin/env shebangs to $PREFIX.
Defaults to scanning $PREFIX when no PATH arguments are supplied.

Options:
  -h, --help     Show this help message
  -V, --version  Show version information";

#[derive(Debug, PartialEq, Eq)]
enum CliAction {
    Help,
    Version,
    Rewrite(Vec<PathBuf>),
}

fn parse_args(args: &[String]) -> Result<CliAction, String> {
    let mut targets = Vec::new();
    let mut after_double_dash = false;
    for arg in args {
        if !after_double_dash {
            match arg.as_str() {
                "-h" | "--help" => return Ok(CliAction::Help),
                "-V" | "--version" => return Ok(CliAction::Version),
                "--" => {
                    after_double_dash = true;
                    continue;
                }
                s if s.starts_with('-') => {
                    return Err(format!("agy-fix-paths: unknown option '{}'\n{}", s, USAGE));
                }
                _ => {}
            }
        }
        targets.push(PathBuf::from(arg));
    }
    Ok(CliAction::Rewrite(targets))
}

fn resolve_prefix() -> PathBuf {
    if let Ok(p) = env::var("PREFIX") {
        if !p.is_empty() {
            return PathBuf::from(p);
        }
    }
    if let Some(prefix) = env::current_exe()
        .ok()
        .and_then(|exe| exe.parent().and_then(|d| d.parent()).map(Path::to_path_buf))
    {
        return prefix;
    }
    PathBuf::from("/data/user/0/com.paragrav/files/usr")
}

fn process_file(path: &Path, new_prefix: &[u8], count: &mut usize) {
    let Ok(meta) = fs::symlink_metadata(path) else {
        return;
    };
    if meta.file_type().is_symlink() || !meta.is_file() {
        return;
    }
    let Some(buf) = read_text_file_bounded(path, meta.len()) else {
        return;
    };

    let mut modified = false;
    let mut current = buf;

    if let Some(next) = rewrite_android_prefixes(&current, new_prefix) {
        current = next;
        modified = true;
    }
    if let Some(next) = rewrite_env_shebang(&current, new_prefix) {
        current = next;
        modified = true;
    }

    if !modified {
        return;
    }

    let mut opened = None;
    for _ in 0..64 {
        let seq = TMP_SEQ.fetch_add(1, Ordering::Relaxed);
        let tmp_name = format!("{}{}.{}", TMP_PREFIX, process::id(), seq);
        let candidate = path.with_file_name(tmp_name);
        match OpenOptions::new()
            .write(true)
            .create_new(true)
            .open(&candidate)
        {
            Ok(file) => {
                opened = Some((candidate, file));
                break;
            }
            Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => continue,
            Err(_) => return,
        }
    }
    let Some((tmp_path, mut out)) = opened else {
        return;
    };
    let write_ok = out.write_all(&current).is_ok();
    #[cfg(unix)]
    let perm_ok = if write_ok {
        let mode = meta.permissions().mode();
        out.set_permissions(fs::Permissions::from_mode(mode)).is_ok()
    } else {
        false
    };
    #[cfg(not(unix))]
    let perm_ok = write_ok;
    drop(out);

    if perm_ok && fs::rename(&tmp_path, path).is_ok() {
        *count = count.saturating_add(1);
    } else {
        let _ = fs::remove_file(&tmp_path);
    }
}

fn walk_dir(dir: &Path, new_prefix: &[u8], count: &mut usize) {
    walk_dir_depth(dir, new_prefix, count, 0);
}

fn walk_dir_depth(dir: &Path, new_prefix: &[u8], count: &mut usize, depth: usize) {
    if depth > MAX_WALK_DEPTH {
        return;
    }
    let Ok(meta) = fs::symlink_metadata(dir) else {
        return;
    };
    if meta.file_type().is_symlink() {
        return;
    }
    if meta.is_file() {
        process_file(dir, new_prefix, count);
        return;
    }
    if !meta.is_dir() {
        return;
    }
    let Ok(entries) = fs::read_dir(dir) else {
        return;
    };
    // Snapshot entries before mutating the directory via atomic renames.
    let paths: Vec<PathBuf> = entries.flatten().map(|e| e.path()).collect();
    for p in paths {
        if p.file_name()
            .and_then(|n| n.to_str())
            .is_some_and(|name| name.starts_with(TMP_PREFIX))
        {
            continue;
        }
        let Ok(m) = fs::symlink_metadata(&p) else {
            continue;
        };
        if m.file_type().is_symlink() {
            continue;
        }
        if m.is_dir() {
            walk_dir_depth(&p, new_prefix, count, depth + 1);
        } else if m.is_file() {
            process_file(&p, new_prefix, count);
        }
    }
}

fn main() {
    let args: Vec<String> = env::args().skip(1).collect();
    let targets = match parse_args(&args) {
        Ok(CliAction::Help) => {
            println!("{}", USAGE);
            return;
        }
        Ok(CliAction::Version) => {
            println!("agy-fix-paths {}", env!("CARGO_PKG_VERSION"));
            return;
        }
        Ok(CliAction::Rewrite(paths)) => paths,
        Err(msg) => {
            eprintln!("{}", msg);
            process::exit(2);
        }
    };

    let prefix = resolve_prefix();
    let prefix_str = prefix.to_string_lossy().into_owned();
    let targets = if targets.is_empty() {
        vec![prefix.clone()]
    } else {
        targets
    };

    let mut count = 0usize;
    for target in &targets {
        walk_dir(target, prefix_str.as_bytes(), &mut count);
    }
    println!("agy-fix-paths: rewrote {} file(s) -> {}", count, prefix_str);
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
    fn rewrites_termux_prefixes() {
        let input = b"#!/data/data/com.termux/files/usr/bin/bash\nFOO=/data/user/0/com.paragrav.dev/files/usr/lib\n";
        let target = b"/data/user/0/com.paragrav/files/usr";
        let out = rewrite_android_prefixes(input, target).unwrap();
        assert_eq!(
            String::from_utf8_lossy(&out),
            "#!/data/user/0/com.paragrav/files/usr/bin/bash\nFOO=/data/user/0/com.paragrav/files/usr/lib\n"
        );
    }

    #[test]
    fn rewrites_env_shebang() {
        let input = b"#! /usr/bin/env python3 -u\nprint(1)\n";
        let target = b"/data/user/0/com.paragrav/files/usr";
        let out = rewrite_env_shebang(input, target).unwrap();
        assert_eq!(
            String::from_utf8_lossy(&out),
            "#!/data/user/0/com.paragrav/files/usr/bin/python3 -u\nprint(1)\n"
        );

        let bash_in = b"#!/usr/bin/env bash\necho hi\n";
        let bash_out = rewrite_env_shebang(bash_in, target).unwrap();
        assert_eq!(
            String::from_utf8_lossy(&bash_out),
            "#!/data/user/0/com.paragrav/files/usr/bin/bash\necho hi\n"
        );
    }

    #[test]
    fn preserves_env_flags_and_assignments_in_shebang() {
        let target = b"/data/user/0/com.paragrav/files/usr";

        let split_in = b"#!/usr/bin/env -S python3 -u\nprint(1)\n";
        let split_out = rewrite_env_shebang(split_in, target).unwrap();
        assert_eq!(
            String::from_utf8_lossy(&split_out),
            "#!/data/user/0/com.paragrav/files/usr/bin/env -S python3 -u\nprint(1)\n"
        );

        let assign_in = b"#!/usr/bin/env FOO=1 bash\n";
        let assign_out = rewrite_env_shebang(assign_in, target).unwrap();
        assert_eq!(
            String::from_utf8_lossy(&assign_out),
            "#!/data/user/0/com.paragrav/files/usr/bin/env FOO=1 bash\n"
        );
    }

    #[test]
    fn parses_cli_flags_and_rejects_unknown_options() {
        let s = |v: &[&str]| v.iter().map(|x| x.to_string()).collect::<Vec<_>>();
        assert_eq!(parse_args(&s(&["--version"])), Ok(CliAction::Version));
        assert_eq!(parse_args(&s(&["-V"])), Ok(CliAction::Version));
        assert_eq!(parse_args(&s(&["--help"])), Ok(CliAction::Help));
        assert_eq!(parse_args(&s(&["-h"])), Ok(CliAction::Help));
        assert_eq!(parse_args(&s(&[])), Ok(CliAction::Rewrite(vec![])));
        assert_eq!(
            parse_args(&s(&["/tmp/a", "/tmp/b"])),
            Ok(CliAction::Rewrite(vec![
                PathBuf::from("/tmp/a"),
                PathBuf::from("/tmp/b")
            ]))
        );
        assert_eq!(
            parse_args(&s(&["--", "-weird-dir"])),
            Ok(CliAction::Rewrite(vec![PathBuf::from("-weird-dir")]))
        );
        assert!(parse_args(&s(&["--unknown"])).is_err());
        assert!(parse_args(&s(&["-x"])).is_err());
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
        assert_eq!(large_count.get(), 0);

        let mut bin_payload = vec![b'B'; 256 * 1024];
        bin_payload[0..8].copy_from_slice(b"\x7fELF\x02\x01\x01\x00");
        let bin_count = Rc::new(Cell::new(0usize));
        let bin_reader = CountingReader {
            data: &bin_payload,
            pos: 0,
            bytes_read: Rc::clone(&bin_count),
        };
        assert!(read_text_from_reader(bin_reader, bin_payload.len() as u64).is_none());
        assert!(bin_count.get() <= BINARY_PROBE_BYTES);
    }

    #[test]
    fn process_file_skips_binary_and_oversized_but_rewrites_text() {
        let root = env::temp_dir().join(format!("agy_fix_paths_test_{}", process::id()));
        let _ = fs::remove_dir_all(&root);
        fs::create_dir_all(&root).unwrap();

        let text_file = root.join("script.sh");
        fs::write(&text_file, b"#!/data/data/com.termux/files/usr/bin/sh\n").unwrap();

        let bin_file = root.join("bin.elf");
        let mut bin_data = b"\x7fELF\x02\x01\x01\x00/data/data/com.termux/files/usr/bin/sh".to_vec();
        bin_data.resize(32 * 1024, b'X');
        fs::write(&bin_file, &bin_data).unwrap();

        let large_file = root.join("huge.txt");
        {
            let mut f = File::create(&large_file).unwrap();
            f.write_all(b"/data/data/com.termux/files/usr/bin/sh\n").unwrap();
            f.set_len(MAX_TEXT_FILE_BYTES + 4096).unwrap();
        }

        let target = b"/data/user/0/com.paragrav/files/usr";
        let mut count = 0usize;
        walk_dir(&root, target, &mut count);
        assert_eq!(count, 1);
        assert_eq!(
            fs::read_to_string(&text_file).unwrap(),
            "#!/data/user/0/com.paragrav/files/usr/bin/sh\n"
        );
        assert_eq!(fs::read(&bin_file).unwrap(), bin_data);
        let mut head = [0u8; 39];
        File::open(&large_file).unwrap().read_exact(&mut head).unwrap();
        assert_eq!(&head, b"/data/data/com.termux/files/usr/bin/sh\n");

        // Ensure no leftover atomic temp files remain and `.agyfix.*` files are skipped
        let leftover_tmp = root.join(".agyfix.99999.0");
        fs::write(&leftover_tmp, b"/data/data/com.termux/files/usr/bin/sh\n").unwrap();
        let mut count2 = 0usize;
        walk_dir(&root, target, &mut count2);
        assert_eq!(count2, 0);
        assert_eq!(
            fs::read_to_string(&leftover_tmp).unwrap(),
            "/data/data/com.termux/files/usr/bin/sh\n"
        );

        let _ = fs::remove_dir_all(&root);
    }
}
