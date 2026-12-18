//! Recursively scans a runtime directory and generates schema-1 `manifest.json`.
//!
//! Output formatting matches Python `json.dump(..., indent=2, sort_keys=True) + "\n"`
//! byte-for-byte (sorted keys via `BTreeMap`, forward-slash relative paths, 2-space indent,
//! trailing newline, skipping `manifest.json` itself).

use std::collections::BTreeMap;
use std::fs;
use std::io;
use std::path::{Path, PathBuf};

use agy_common::json::Json;
use agy_common::time::now_utc_iso8601;

use crate::manifest::file_hasher::hash_file;

pub const MANIFEST_SCHEMA_VERSION: u32 = 1;
const MAX_WALK_DEPTH: usize = 64;

/// Schema-1 runtime manifest structure.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Manifest {
    pub schema: u32,
    pub generated_at: String,
    pub files: BTreeMap<String, String>,
}

impl Manifest {
    pub fn to_json(&self) -> Json {
        let mut files_obj = BTreeMap::new();
        for (rel, digest) in &self.files {
            files_obj.insert(rel.clone(), Json::Str(digest.clone()));
        }

        let mut root = BTreeMap::new();
        root.insert("files".to_string(), Json::Obj(files_obj));
        root.insert(
            "generated_at".to_string(),
            Json::Str(self.generated_at.clone()),
        );
        root.insert("schema".to_string(), Json::Num(self.schema as f64));
        Json::Obj(root)
    }

    /// Serializes with sorted keys, 2-space indentation, and a trailing newline,
    /// matching `json.dump(manifest_data, f, indent=2, sort_keys=True); f.write("\n")`.
    pub fn to_pretty_json_with_newline(&self) -> String {
        let mut out = self.to_json().to_pretty_string();
        out.push('\n');
        out
    }
}

fn walk_and_hash(
    dir: &Path,
    rel_prefix: &str,
    files: &mut BTreeMap<String, String>,
    depth: usize,
) -> io::Result<()> {
    if depth > MAX_WALK_DEPTH {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "Runtime directory exceeds maximum recursion depth",
        ));
    }
    let mut entries: Vec<(String, PathBuf, fs::FileType)> = Vec::new();
    for entry_res in fs::read_dir(dir)? {
        let entry = entry_res?;
        let name = entry.file_name().to_string_lossy().into_owned();
        let path = entry.path();
        let ft = entry.file_type()?;
        entries.push((name, path, ft));
    }
    entries.sort_by(|a, b| a.0.cmp(&b.0));

    for (name, path, ft) in entries {
        let rel_path = if rel_prefix.is_empty() {
            name
        } else {
            format!("{}/{}", rel_prefix, name)
        };

        if ft.is_dir() {
            walk_and_hash(&path, &rel_path, files, depth + 1)?;
        } else if ft.is_file() || (ft.is_symlink() && path.is_file()) {
            if rel_path == "manifest.json" {
                continue;
            }
            let digest = hash_file(&path)?;
            files.insert(rel_path, digest);
        }
    }

    Ok(())
}

/// Walks `runtime_dir` recursively (skipping `manifest.json`), hashes every file
/// via 1 MiB streaming SHA-256, and optionally writes pretty-printed schema-1 JSON
/// to `out_file`.
pub fn build_manifest(runtime_dir: &Path, out_file: Option<&Path>) -> io::Result<Manifest> {
    if !runtime_dir.is_dir() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("Directory not found: {}", runtime_dir.display()),
        ));
    }

    let mut files = BTreeMap::new();
    walk_and_hash(runtime_dir, "", &mut files, 0)?;

    let manifest = Manifest {
        schema: MANIFEST_SCHEMA_VERSION,
        generated_at: now_utc_iso8601(),
        files,
    };

    if let Some(out_path) = out_file {
        if let Some(parent) = out_path.parent().filter(|p| !p.as_os_str().is_empty()) {
            fs::create_dir_all(parent)?;
        }
        fs::write(out_path, manifest.to_pretty_json_with_newline())?;
    }

    Ok(manifest)
}

#[cfg(test)]
mod tests {
    use super::*;
    use agy_common::sha256::sha256_bytes;
    use std::sync::atomic::{AtomicU64, Ordering};

    static COUNTER: AtomicU64 = AtomicU64::new(0);

    #[test]
    fn builds_exact_schema_1_sorted_pretty_json_and_skips_manifest() {
        let id = COUNTER.fetch_add(1, Ordering::Relaxed);
        let dir = std::env::temp_dir().join(format!(
            "agy_core_kit_mbuild_{}_{}",
            std::process::id(),
            id
        ));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(dir.join("sub")).unwrap();

        fs::write(dir.join("test1.txt"), b"Paragrav Core Test 1").unwrap();
        fs::write(dir.join("sub").join("test2.bin"), b"\x00\x01\x02\x03Core Binary Content")
            .unwrap();
        // Pre-existing manifest.json must be skipped
        fs::write(dir.join("manifest.json"), b"{}").unwrap();

        let out_path = dir.join("manifest.json");
        let manifest = build_manifest(&dir, Some(&out_path)).unwrap();

        assert_eq!(manifest.schema, 1);
        assert_eq!(manifest.files.len(), 2);
        assert!(!manifest.files.contains_key("manifest.json"));
        assert_eq!(
            manifest.files.get("test1.txt").map(|s| s.as_str()),
            Some(sha256_bytes(b"Paragrav Core Test 1").as_str())
        );
        assert_eq!(
            manifest.files.get("sub/test2.bin").map(|s| s.as_str()),
            Some(sha256_bytes(b"\x00\x01\x02\x03Core Binary Content").as_str())
        );

        // Verify exact Python json.dump(indent=2, sort_keys=True) + "\n" formatting
        let written = fs::read_to_string(&out_path).unwrap();
        assert!(written.ends_with('\n'));
        let expected_exact = format!(
            "{{\n  \"files\": {{\n    \"sub/test2.bin\": \"{}\",\n    \"test1.txt\": \"{}\"\n  }},\n  \"generated_at\": \"{}\",\n  \"schema\": 1\n}}\n",
            manifest.files["sub/test2.bin"],
            manifest.files["test1.txt"],
            manifest.generated_at,
        );
        assert_eq!(written, expected_exact);

        let _ = fs::remove_dir_all(&dir);
    }
}
