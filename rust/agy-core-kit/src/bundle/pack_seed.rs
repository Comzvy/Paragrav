//! Copies default state, seed protobuf configurations, and agent guidelines into `seed/`.

use std::fs;
use std::io;
use std::path::Path;

/// Copies all regular files from `seed_dir` into `dest_seed_dir` in sorted order.
pub fn pack_seed(seed_dir: &Path, dest_seed_dir: &Path) -> io::Result<Vec<String>> {
    if !seed_dir.is_dir() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("Seed directory not found: {}", seed_dir.display()),
        ));
    }
    fs::create_dir_all(dest_seed_dir)?;

    let mut names = Vec::new();
    for entry_res in fs::read_dir(seed_dir)? {
        let entry = entry_res?;
        names.push(entry.file_name().to_string_lossy().into_owned());
    }
    names.sort();

    let mut copied = Vec::new();
    for item in names {
        let src = seed_dir.join(&item);
        if src.is_file() {
            let dst = dest_seed_dir.join(&item);
            fs::copy(&src, &dst)?;
            copied.push(item);
        }
    }

    Ok(copied)
}
