//! Copies SSL CA certificates in sorted order into `certs/`.

use std::fs;
use std::io;
use std::path::Path;

/// Copies all regular files from `certs_dir` into `dest_certs_dir` in sorted order.
pub fn pack_certs(certs_dir: &Path, dest_certs_dir: &Path) -> io::Result<Vec<String>> {
    if !certs_dir.is_dir() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("Certs directory not found: {}", certs_dir.display()),
        ));
    }
    fs::create_dir_all(dest_certs_dir)?;

    let mut names = Vec::new();
    for entry_res in fs::read_dir(certs_dir)? {
        let entry = entry_res?;
        names.push(entry.file_name().to_string_lossy().into_owned());
    }
    names.sort();

    let mut copied = Vec::new();
    for item in names {
        let src = certs_dir.join(&item);
        if src.is_file() {
            let dst = dest_certs_dir.join(&item);
            fs::copy(&src, &dst)?;
            copied.push(item);
        }
    }

    Ok(copied)
}
