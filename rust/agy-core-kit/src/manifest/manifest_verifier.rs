//! Validates directory files against a schema-1 `manifest.json` file.

use std::fs;
use std::io;
use std::path::{Component, Path, PathBuf};

use agy_common::json;

use crate::manifest::file_hasher::hash_file;

fn resolve_manifest_rel_path(target_dir: &Path, rel_path: &str) -> Result<PathBuf, String> {
    if rel_path.is_empty()
        || rel_path.contains('\0')
        || rel_path.starts_with('/')
        || rel_path.starts_with('\\')
    {
        return Err(format!("Unsafe manifest path: {}", rel_path));
    }
    let mut full = target_dir.to_path_buf();
    let mut pushed = false;
    for seg in rel_path.split('/') {
        if seg.is_empty() || seg == "." {
            continue;
        }
        if seg == ".." || seg.contains('\\') || seg.contains(':') {
            return Err(format!("Unsafe manifest path: {}", rel_path));
        }
        let mut comps = Path::new(seg).components();
        match (comps.next(), comps.next()) {
            (Some(Component::Normal(_)), None) => {}
            _ => return Err(format!("Unsafe manifest path: {}", rel_path)),
        }
        full.push(seg);
        pushed = true;
    }
    if !pushed {
        return Err(format!("Unsafe manifest path: {}", rel_path));
    }
    Ok(full)
}

/// Validates every entry in `manifest_path` against files under `target_dir`,
/// returning a list of failure descriptions (empty list means all files match).
pub fn verify_manifest_detailed(manifest_path: &Path, target_dir: &Path) -> io::Result<Vec<String>> {
    if !manifest_path.is_file() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("Manifest not found: {}", manifest_path.display()),
        ));
    }
    if !target_dir.is_dir() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("Target directory not found: {}", target_dir.display()),
        ));
    }

    let raw = fs::read_to_string(manifest_path)?;
    let data = json::parse(&raw).map_err(|e| {
        io::Error::new(
            io::ErrorKind::InvalidData,
            format!("Invalid manifest JSON ({}): {}", manifest_path.display(), e),
        )
    })?;

    if data.as_obj().is_none() {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "Manifest root must be a JSON object",
        ));
    }

    let expected_files = data
        .get("files")
        .ok_or_else(|| {
            io::Error::new(
                io::ErrorKind::InvalidData,
                "Manifest missing required 'files' field",
            )
        })?
        .as_obj()
        .ok_or_else(|| {
            io::Error::new(
                io::ErrorKind::InvalidData,
                "Manifest 'files' field must be a JSON object",
            )
        })?;

    let canon_target = fs::canonicalize(target_dir)?;
    let mut errors = Vec::new();
    for (rel_path, expected_val) in expected_files {
        let expected_hash = match expected_val.as_str() {
            Some(s) => s,
            None => {
                errors.push(format!("Invalid hash entry for {}: expected string", rel_path));
                continue;
            }
        };
        let full_path = match resolve_manifest_rel_path(target_dir, rel_path) {
            Ok(p) => p,
            Err(msg) => {
                errors.push(msg);
                continue;
            }
        };
        if !full_path.is_file() {
            errors.push(format!("Missing file: {}", rel_path));
            continue;
        }
        match fs::canonicalize(&full_path) {
            Ok(canon_full) if canon_full.starts_with(&canon_target) => {}
            _ => {
                errors.push(format!("Path escapes target directory: {}", rel_path));
                continue;
            }
        }
        let actual_hash = hash_file(&full_path)?;
        if actual_hash != expected_hash.to_ascii_lowercase() {
            errors.push(format!(
                "Corrupted file: {} (expected {}, got {})",
                rel_path, expected_hash, actual_hash
            ));
        }
    }

    Ok(errors)
}

/// Validates every entry in `manifest_path` against `target_dir`.
///
/// Prints `[FAIL] <detail>` to stderr for every missing or mismatched file,
/// returning `Ok(true)` when all entries match and `Ok(false)` on any discrepancy.
pub fn verify_manifest(manifest_path: &Path, target_dir: &Path) -> io::Result<bool> {
    let errors = verify_manifest_detailed(manifest_path, target_dir)?;
    if !errors.is_empty() {
        for err in &errors {
            eprintln!("[FAIL] {}", err);
        }
        return Ok(false);
    }
    Ok(true)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::manifest::manifest_builder::build_manifest;
    use std::sync::atomic::{AtomicU64, Ordering};

    static COUNTER: AtomicU64 = AtomicU64::new(0);

    #[test]
    fn verifies_valid_manifest_and_detects_tampering_and_missing_files() {
        let id = COUNTER.fetch_add(1, Ordering::Relaxed);
        let dir = std::env::temp_dir().join(format!(
            "agy_core_kit_mverify_{}_{}",
            std::process::id(),
            id
        ));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(dir.join("sub")).unwrap();

        let f1 = dir.join("test1.txt");
        let f2 = dir.join("sub").join("test2.bin");
        fs::write(&f1, b"Paragrav Core Test 1").unwrap();
        fs::write(&f2, b"\x00\x01\x02\x03Core Binary Content").unwrap();

        let manifest_path = dir.join("manifest.json");
        build_manifest(&dir, Some(&manifest_path)).unwrap();

        // 1. Clean verification passes
        assert!(verify_manifest(&manifest_path, &dir).unwrap());
        assert!(verify_manifest_detailed(&manifest_path, &dir).unwrap().is_empty());

        // 2. Tamper file1 -> mismatch detected
        fs::write(&f1, b"Tampered payload").unwrap();
        assert!(!verify_manifest(&manifest_path, &dir).unwrap());
        let errs = verify_manifest_detailed(&manifest_path, &dir).unwrap();
        assert_eq!(errs.len(), 1);
        assert!(errs[0].contains("Corrupted file: test1.txt"));

        // 3. Delete file2 -> missing + corrupted detected
        fs::remove_file(&f2).unwrap();
        let errs2 = verify_manifest_detailed(&manifest_path, &dir).unwrap();
        assert_eq!(errs2.len(), 2);
        assert!(errs2.iter().any(|e| e.contains("Missing file: sub/test2.bin")));
        assert!(errs2.iter().any(|e| e.contains("Corrupted file: test1.txt")));

        // 4. Missing 'files' field in manifest must error (not vacuously pass!)
        let empty_manifest = dir.join("empty_manifest.json");
        fs::write(&empty_manifest, "{}").unwrap();
        assert!(verify_manifest_detailed(&empty_manifest, &dir).is_err());

        // 5. Unsafe paths (dot-only, drive prefix, traversal, NUL) rejected
        for bad in ["", ".", "./", "../escape", "C:/Windows/win.ini", "a/b\0c"] {
            assert!(
                resolve_manifest_rel_path(&dir, bad).is_err(),
                "expected reject for {:?}",
                bad
            );
        }

        let _ = fs::remove_dir_all(&dir);
    }
}
