//! Copies glibc shared libraries (`.so*`) into `lib/` and network/NSS configs (`glibc/etc/*`)
//! into `../etc/`.

use std::fs;
use std::io;
use std::path::Path;

use crate::unpack::permissions::{make_executable, make_readable};

fn sorted_entry_names(dir: &Path) -> io::Result<Vec<String>> {
    let mut names = Vec::new();
    for entry_res in fs::read_dir(dir)? {
        let entry = entry_res?;
        names.push(entry.file_name().to_string_lossy().into_owned());
    }
    names.sort();
    Ok(names)
}

/// Copies all files containing `".so"` from `glibc_dir` into `dest_lib_dir` (executable)
/// and any files from `glibc_dir/etc` into `<dest_lib_dir>/../etc` (readable).
pub fn pack_libraries(glibc_dir: &Path, dest_lib_dir: &Path) -> io::Result<Vec<String>> {
    if !glibc_dir.is_dir() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("Glibc directory not found: {}", glibc_dir.display()),
        ));
    }
    fs::create_dir_all(dest_lib_dir)?;

    let mut copied = Vec::new();
    for item in sorted_entry_names(glibc_dir)? {
        if item.contains(".so") {
            let src = glibc_dir.join(&item);
            if src.is_file() {
                let dst = dest_lib_dir.join(&item);
                fs::copy(&src, &dst)?;
                make_executable(&dst)?;
                copied.push(item);
            }
        }
    }

    let etc_src = glibc_dir.join("etc");
    if etc_src.is_dir() {
        let dest_etc = match dest_lib_dir.parent() {
            Some(p) if !p.as_os_str().is_empty() => p.join("etc"),
            _ => dest_lib_dir.join("..").join("etc"),
        };
        fs::create_dir_all(&dest_etc)?;
        for fname in sorted_entry_names(&etc_src)? {
            let s_file = etc_src.join(&fname);
            if s_file.is_file() {
                let d_file = dest_etc.join(&fname);
                fs::copy(&s_file, &d_file)?;
                make_readable(&d_file)?;
                copied.push(format!("etc/{}", fname));
            }
        }
    }

    Ok(copied)
}
