//! Streaming 1 MiB SHA-256 checksum calculation and case-insensitive verification.

use std::io;
use std::path::Path;

use agy_common::sha256::sha256_file_1m;

/// Computes the lowercase 64-character SHA-256 hex digest of `file_path`
/// using 1 MiB streaming chunks.
pub fn calculate_sha256(file_path: &Path) -> io::Result<String> {
    if !file_path.is_file() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("File not found: {}", file_path.display()),
        ));
    }
    sha256_file_1m(file_path)
}

/// Verifies `file_path` against `expected_hash` (case-insensitive, trimmed).
pub fn verify_checksum(file_path: &Path, expected_hash: &str) -> io::Result<bool> {
    let actual = calculate_sha256(file_path)?;
    let expected = expected_hash.trim().to_ascii_lowercase();
    if actual != expected {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            format!(
                "Checksum mismatch for {}:\n  Expected: {}\n  Actual:   {}",
                file_path.display(),
                expected,
                actual
            ),
        ));
    }
    Ok(true)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;
    use std::sync::atomic::{AtomicU64, Ordering};

    static COUNTER: AtomicU64 = AtomicU64::new(0);

    #[test]
    fn computes_and_verifies_case_insensitive_sha256() {
        let id = COUNTER.fetch_add(1, Ordering::Relaxed);
        let p = std::env::temp_dir().join(format!(
            "agy_core_kit_sha_{}_{}.bin",
            std::process::id(),
            id
        ));
        fs::write(&p, b"abc").unwrap();

        let expected = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad";
        assert_eq!(calculate_sha256(&p).unwrap(), expected);
        assert!(verify_checksum(&p, &format!("  {}  ", expected.to_ascii_uppercase())).unwrap());
        assert!(verify_checksum(&p, &"0".repeat(64)).is_err());

        let _ = fs::remove_file(&p);
        assert!(calculate_sha256(&p).is_err());
    }
}
