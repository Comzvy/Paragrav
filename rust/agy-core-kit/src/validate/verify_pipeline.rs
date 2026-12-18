//! End-to-end Core module verification pipeline (1:1 port of `verify_pipeline.py`).
//!
//! Validates:
//! 1. Declarative specs (`spec/version.env`, `spec/checksums.json`) and archive SHA-256
//! 2. Isolated extraction of the pristine archive with RAII temp-dir cleanup
//! 3. Extracted binary size, SHA-256, ELF64 LE header, AArch64 arch, and EXEC/DYN type
//!    for both the core binary and the glibc dynamic loader
//! 4. Full runtime directory assembly
//! 5. Cryptographic verification against the generated `manifest.json`

use std::collections::BTreeMap;
use std::fs;
use std::io;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::{SystemTime, UNIX_EPOCH};

use agy_common::json;

use crate::bundle::assemble::{assemble_runtime, AssembleResult};
use crate::manifest::manifest_verifier::verify_manifest;
use crate::unpack::archive_detector::{detect_type, TYPE_TAR_GZ};
use crate::unpack::extractor::extract_core;
use crate::validate::checksum_checker::verify_checksum;
use crate::validate::elf_arch::validate_aarch64;
use crate::validate::elf_compat::validate_executable_type;
use crate::validate::elf_header::validate_elf_header;

static TMP_SEQ: AtomicU64 = AtomicU64::new(0);

/// Parsed contents of `spec/checksums.json`.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ChecksumSpec {
    pub archive_filename: String,
    pub archive_sha256: String,
    pub binary_filename: String,
    pub binary_sha256: String,
    pub binary_size: Option<u64>,
}

/// RAII temporary directory guard that always removes the sandbox directory on drop.
struct TempDirGuard {
    path: PathBuf,
}

impl TempDirGuard {
    fn create(prefix: &str) -> io::Result<Self> {
        let base = std::env::temp_dir();
        let pid = std::process::id();
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .map(|d| d.as_nanos())
            .unwrap_or(0);

        for attempt in 0..64u32 {
            let seq = TMP_SEQ.fetch_add(1, Ordering::Relaxed);
            let candidate = base.join(format!("{}{}_{}_{}_{}", prefix, pid, nanos, seq, attempt));
            match fs::create_dir(&candidate) {
                Ok(()) => return Ok(Self { path: candidate }),
                Err(e) if e.kind() == io::ErrorKind::AlreadyExists => continue,
                Err(e) => return Err(e),
            }
        }
        Err(io::Error::new(
            io::ErrorKind::AlreadyExists,
            "Failed to create isolated temporary directory",
        ))
    }

    fn path(&self) -> &Path {
        &self.path
    }
}

impl Drop for TempDirGuard {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.path);
    }
}

/// Loads `spec/version.env` key-value pairs from `core_dir`.
pub fn load_version_spec(core_dir: &Path) -> io::Result<BTreeMap<String, String>> {
    let spec_path = core_dir.join("spec").join("version.env");
    if !spec_path.is_file() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("Missing version spec: {}", spec_path.display()),
        ));
    }
    let content = fs::read_to_string(&spec_path)?;
    let mut spec = BTreeMap::new();
    for raw_line in content.lines() {
        let line = raw_line.trim();
        if line.is_empty() || line.starts_with('#') {
            continue;
        }
        if let Some((k, v)) = line.split_once('=') {
            let key = k.trim().to_string();
            let val = v.trim().trim_matches('"').trim_matches('\'').to_string();
            spec.insert(key, val);
        }
    }
    Ok(spec)
}

fn validate_safe_single_filename(name: &str, field: &str) -> io::Result<()> {
    if name.is_empty()
        || name == "."
        || name == ".."
        || name.contains(['/', '\\', '\0', ':'])
    {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            format!("Unsafe {} filename: {:?}", field, name),
        ));
    }
    Ok(())
}

/// Loads and validates a `checksums.json` file from an explicit path.
pub fn load_checksum_spec_from_file(spec_path: &Path) -> io::Result<ChecksumSpec> {
    if !spec_path.is_file() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("Missing checksum spec: {}", spec_path.display()),
        ));
    }
    let content = fs::read_to_string(spec_path)?;
    let root = json::parse(&content).map_err(|e| {
        io::Error::new(
            io::ErrorKind::InvalidData,
            format!("Invalid checksums JSON ({}): {}", spec_path.display(), e),
        )
    })?;

    let archive = root.get("archive").ok_or_else(|| {
        io::Error::new(io::ErrorKind::InvalidData, "checksums.json missing 'archive' object")
    })?;
    let binary = root.get("binary").ok_or_else(|| {
        io::Error::new(io::ErrorKind::InvalidData, "checksums.json missing 'binary' object")
    })?;

    let archive_filename = archive
        .get_str("filename")
        .ok_or_else(|| {
            io::Error::new(io::ErrorKind::InvalidData, "checksums.json missing 'archive.filename'")
        })?
        .to_string();
    let archive_sha256 = archive
        .get_str("sha256")
        .ok_or_else(|| {
            io::Error::new(io::ErrorKind::InvalidData, "checksums.json missing 'archive.sha256'")
        })?
        .to_string();

    let binary_filename = binary
        .get_str("filename")
        .ok_or_else(|| {
            io::Error::new(io::ErrorKind::InvalidData, "checksums.json missing 'binary.filename'")
        })?
        .to_string();
    let binary_sha256 = binary
        .get_str("sha256")
        .ok_or_else(|| {
            io::Error::new(io::ErrorKind::InvalidData, "checksums.json missing 'binary.sha256'")
        })?
        .to_string();

    let binary_size = if let Some(size_val) = binary.get("size") {
        let n = size_val.as_u64().ok_or_else(|| {
            io::Error::new(io::ErrorKind::InvalidData, "checksums.json 'binary.size' must be a non-negative integer")
        })?;
        Some(n)
    } else {
        None
    };

    validate_safe_single_filename(&archive_filename, "archive.filename")?;
    validate_safe_single_filename(&binary_filename, "binary.filename")?;

    Ok(ChecksumSpec {
        archive_filename,
        archive_sha256,
        binary_filename,
        binary_sha256,
        binary_size,
    })
}

/// Loads `spec/checksums.json` from `core_dir`.
pub fn load_checksum_spec(core_dir: &Path) -> io::Result<ChecksumSpec> {
    load_checksum_spec_from_file(&core_dir.join("spec").join("checksums.json"))
}

/// Validates a binary's ELF64 LE + AArch64 + `ET_EXEC|ET_DYN` headers, plus optional
/// SHA-256 & size checks against `checksums.json` and optional archive SHA-256 verification.
pub fn validate_binary_with_spec(
    binary_path: &Path,
    checksums_path: Option<&Path>,
    archive_path: Option<&Path>,
) -> io::Result<&'static str> {
    validate_elf_header(binary_path)?;
    validate_aarch64(binary_path)?;
    let elf_type = validate_executable_type(binary_path)?;

    if let Some(cs_path) = checksums_path {
        let spec = load_checksum_spec_from_file(cs_path)?;
        if let Some(expected_size) = spec.binary_size {
            let actual_size = fs::metadata(binary_path)?.len();
            if actual_size != expected_size {
                return Err(io::Error::new(
                    io::ErrorKind::InvalidData,
                    format!(
                        "Binary size mismatch: got {}, expected {}",
                        actual_size, expected_size
                    ),
                ));
            }
        }
        verify_checksum(binary_path, &spec.binary_sha256)?;

        if let Some(arch_path) = archive_path {
            let fmt = detect_type(arch_path);
            if fmt != TYPE_TAR_GZ {
                return Err(io::Error::new(
                    io::ErrorKind::InvalidData,
                    format!("Unexpected archive format: {}", fmt),
                ));
            }
            verify_checksum(arch_path, &spec.archive_sha256)?;
        }
    } else if let Some(arch_path) = archive_path {
        let fmt = detect_type(arch_path);
        if fmt != TYPE_TAR_GZ {
            return Err(io::Error::new(
                io::ErrorKind::InvalidData,
                format!("Unexpected archive format: {}", fmt),
            ));
        }
    }

    Ok(elf_type)
}

/// Runs the full 5-step Core module verification pipeline against `core_dir`.
pub fn run_pipeline(core_dir: &Path) -> io::Result<()> {
    let version_spec = load_version_spec(core_dir)?;
    let checksum_spec = load_checksum_spec(core_dir)?;

    let core_version = version_spec.get("CORE_VERSION").ok_or_else(|| {
        io::Error::new(
            io::ErrorKind::InvalidData,
            "version.env missing CORE_VERSION",
        )
    })?;
    let loader_name = version_spec
        .get("LOADER_NAME")
        .map(|s| s.as_str())
        .unwrap_or("ld-linux-aarch64.so.1");
    validate_safe_single_filename(loader_name, "LOADER_NAME")?;

    let banner = "=".repeat(60);
    println!("{}", banner);
    println!(
        "  PARAGRAV NEW CORE VERIFICATION PIPELINE (v{})",
        core_version
    );
    println!("{}", banner);

    // 1. Check archive presence, format, and SHA-256
    println!("\n[Step 1/5] Verifying Core Archive Presence, Format, and SHA-256...");
    let archive_path = core_dir.join("pristine").join(&checksum_spec.archive_filename);
    if !archive_path.is_file() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("Missing archive: {}", archive_path.display()),
        ));
    }

    let fmt = detect_type(&archive_path);
    if fmt != TYPE_TAR_GZ {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            format!("Unexpected archive format: {}", fmt),
        ));
    }
    println!("  [OK] Archive format detected: {}", fmt);

    verify_checksum(&archive_path, &checksum_spec.archive_sha256)?;
    println!("  [OK] Pristine archive SHA-256 match confirmed.");

    // 2. Extract into isolated sandbox with automatic RAII cleanup
    let tmp_guard = TempDirGuard::create("agy_core_val_")?;
    let tmp_dir = tmp_guard.path();

    println!("\n[Step 2/5] Extracting pristine {} into clean sandbox...", checksum_spec.binary_filename);
    let staged_bin = tmp_dir.join("staged").join(&checksum_spec.binary_filename);
    let extracted_ok = extract_core(&archive_path, &staged_bin, &checksum_spec.binary_filename)?;
    if !extracted_ok {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "Extracted binary is missing or empty",
        ));
    }
    let size_bytes = fs::metadata(&staged_bin)?.len();
    println!("  [OK] Extracted core binary: {} bytes", size_bytes);
    if let Some(expected_size) = checksum_spec.binary_size {
        if size_bytes != expected_size {
            return Err(io::Error::new(
                io::ErrorKind::InvalidData,
                format!(
                    "Extracted binary size mismatch: got {}, expected {}",
                    size_bytes, expected_size
                ),
            ));
        }
    }

    verify_checksum(&staged_bin, &checksum_spec.binary_sha256)?;
    println!("  [OK] Extracted core binary SHA-256 match confirmed.");

    // 3. ELF & Architecture Validation (binary + dynamic loader)
    println!("\n[Step 3/5] Validating ELF headers and AArch64 ABI...");
    validate_elf_header(&staged_bin)?;
    println!("  [OK] ELF Magic: valid 64-bit Little-Endian");

    validate_aarch64(&staged_bin)?;
    println!("  [OK] Architecture: AArch64 (ARM64)");

    let elf_type = validate_executable_type(&staged_bin)?;
    println!("  [OK] Executable Type: {}", elf_type);

    let loader_path = core_dir.join("glibc").join(loader_name);
    validate_elf_header(&loader_path)?;
    validate_aarch64(&loader_path)?;
    let loader_type = validate_executable_type(&loader_path)?;
    println!(
        "  [OK] Loader ({}): valid AArch64 dynamic linker ({})",
        loader_name, loader_type
    );

    // 4. Assemble runtime
    println!("\n[Step 4/5] Assembling full runtime package in sandbox...");
    let rt_out = tmp_dir.join("assets").join("runtime");
    let manifest = match assemble_runtime(&staged_bin, core_dir, &rt_out, false)? {
        AssembleResult::Assembled(m) => m,
        AssembleResult::DryRun => {
            return Err(io::Error::other(
                "Unexpected dry-run result during full assembly",
            ));
        }
    };
    println!(
        "  [OK] Assembled runtime with {} tracked components.",
        manifest.files.len()
    );

    // 5. Cryptographic manifest verification
    println!("\n[Step 5/5] Cryptographic verification against generated manifest.json...");
    let manifest_file = rt_out.join("manifest.json");
    let ok = verify_manifest(&manifest_file, &rt_out)?;
    if !ok {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "Manifest verification failed!",
        ));
    }
    println!("  [OK] All hashes match 100% byte-for-byte!");

    println!("\n{}", banner);
    println!("  SUCCESS: NEW CORE MODULE FULLY VALIDATED AND READY!");
    println!("{}\n", banner);

    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::unpack::gzip::gzip_compress_stored;
    use crate::unpack::tar::test_util::{append_entry, finish_archive};
    use agy_common::sha256::sha256_bytes;

    fn make_valid_aarch64_elf(e_type: u16, extra_tag: &[u8]) -> Vec<u8> {
        let mut elf = vec![0u8; 64];
        elf[0..4].copy_from_slice(b"\x7fELF");
        elf[4] = 2; // ELF64
        elf[5] = 1; // Little-Endian
        elf[16..18].copy_from_slice(&e_type.to_le_bytes());
        elf[18..20].copy_from_slice(&183u16.to_le_bytes());
        elf.extend_from_slice(extra_tag);
        elf
    }

    #[test]
    fn runs_end_to_end_pipeline_on_synthetic_core_tree() {
        let guard = TempDirGuard::create("agy_core_pipe_test_").unwrap();
        let root = guard.path();

        // Create directories
        fs::create_dir_all(root.join("spec")).unwrap();
        fs::create_dir_all(root.join("pristine")).unwrap();
        fs::create_dir_all(root.join("glibc").join("etc")).unwrap();
        fs::create_dir_all(root.join("shims").join("system")).unwrap();
        fs::create_dir_all(root.join("shims").join("browser")).unwrap();
        fs::create_dir_all(root.join("shims").join("privilege")).unwrap();
        fs::create_dir_all(root.join("certs")).unwrap();
        fs::create_dir_all(root.join("seed")).unwrap();

        // Synthetic AArch64 ET_DYN language_server wrapped in tar.gz
        let bin_bytes = make_valid_aarch64_elf(3, b"LANGUAGE_SERVER_SYNTHETIC_BIN");
        let bin_sha = sha256_bytes(&bin_bytes);

        let mut tar_bytes = Vec::new();
        append_entry(&mut tar_bytes, "language_server", "bundle", b'0', &bin_bytes);
        finish_archive(&mut tar_bytes);
        let gz_bytes = gzip_compress_stored(&tar_bytes);
        let gz_sha = sha256_bytes(&gz_bytes);

        fs::write(root.join("pristine").join("language_server.tar.gz"), &gz_bytes).unwrap();

        // Specs
        fs::write(
            root.join("spec").join("version.env"),
            "# test\nCORE_VERSION=2.42.0\nLOADER_NAME=ld-linux-aarch64.so.1\n",
        )
        .unwrap();
        let checksums_json = format!(
            "{{\n  \"archive\": {{\n    \"filename\": \"language_server.tar.gz\",\n    \"sha256\": \"{}\"\n  }},\n  \"binary\": {{\n    \"filename\": \"language_server\",\n    \"sha256\": \"{}\",\n    \"size\": {}\n  }}\n}}\n",
            gz_sha,
            bin_sha,
            bin_bytes.len()
        );
        fs::write(root.join("spec").join("checksums.json"), &checksums_json).unwrap();

        // Synthetic loader + glibc + etc
        let loader_bytes = make_valid_aarch64_elf(3, b"LOADER_SYNTHETIC");
        fs::write(root.join("glibc").join("ld-linux-aarch64.so.1"), &loader_bytes).unwrap();
        fs::write(root.join("glibc").join("libc.so.6"), b"FAKE_LIBC").unwrap();
        fs::write(root.join("glibc").join("etc").join("hosts"), b"127.0.0.1 localhost\n").unwrap();

        // Shims, certs, seed
        fs::write(
            root.join("shims").join("system").join("xdg_open.sh"),
            b"#!/bin/sh\necho ok\n",
        )
        .unwrap();
        fs::write(
            root.join("shims").join("system").join("open_helper.sh"),
            b"#!/bin/sh\nexec \"$(dirname \"$0\")/xdg-open\" \"$@\"\n",
        )
        .unwrap();
        fs::write(
            root.join("shims").join("browser").join("chrome.sh"),
            b"#!/bin/sh\nexec \"$(dirname \"$0\")/xdg-open\" \"$@\"\n",
        )
        .unwrap();
        fs::write(
            root.join("shims").join("privilege").join("rish.sh"),
            b"#!/bin/sh\necho rish\n",
        )
        .unwrap();
        fs::write(root.join("certs").join("ca-certificates.crt"), b"---CERT---").unwrap();
        fs::write(root.join("seed").join("AGENTS.md"), b"# Agents\n").unwrap();

        // Full 5-step pipeline must succeed!
        run_pipeline(root).unwrap();

        // Standalone validate_binary_with_spec must succeed too
        let bin_tmp = root.join("standalone_bin");
        fs::write(&bin_tmp, &bin_bytes).unwrap();
        let elf_ty = validate_binary_with_spec(
            &bin_tmp,
            Some(&root.join("spec").join("checksums.json")),
            Some(&root.join("pristine").join("language_server.tar.gz")),
        )
        .unwrap();
        assert_eq!(elf_ty, "ET_DYN");

        // Unsafe traversal filenames in checksums.json must be rejected
        let bad_cs = root.join("bad_checksums.json");
        fs::write(
            &bad_cs,
            r#"{"archive":{"filename":"../evil.tar.gz","sha256":"00"},"binary":{"filename":"bin","sha256":"00"}}"#,
        )
        .unwrap();
        assert!(load_checksum_spec_from_file(&bad_cs).is_err());
        assert!(validate_safe_single_filename("../ld.so", "LOADER_NAME").is_err());
    }
}
