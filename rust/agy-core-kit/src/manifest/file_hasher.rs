//! Computes SHA-256 hash of a file using 1 MiB chunk streaming.

use std::io;
use std::path::Path;

use agy_common::sha256::sha256_file_1m;

/// Streams `file_path` in 1 MiB chunks and returns its lowercase 64-character SHA-256 hex digest.
pub fn hash_file(file_path: &Path) -> io::Result<String> {
    if !file_path.is_file() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("File not found: {}", file_path.display()),
        ));
    }
    sha256_file_1m(file_path)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;
    use std::sync::atomic::{AtomicU64, Ordering};

    static COUNTER: AtomicU64 = AtomicU64::new(0);

    #[test]
    fn hashes_file_and_errors_on_missing() {
        let id = COUNTER.fetch_add(1, Ordering::Relaxed);
        let p = std::env::temp_dir().join(format!(
            "agy_core_kit_hasher_{}_{}.txt",
            std::process::id(),
            id
        ));
        fs::write(&p, b"Paragrav Core Test 1").unwrap();
        let digest = hash_file(&p).unwrap();
        assert_eq!(digest.len(), 64);
        assert!(digest.bytes().all(|b| b.is_ascii_hexdigit() && !b.is_ascii_uppercase()));

        let _ = fs::remove_file(&p);
        assert!(hash_file(&p).is_err());
    }
}
