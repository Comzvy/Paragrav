//! Validates that an ELF binary targets the ARM64 / AArch64 architecture (`e_machine == 183`).

use std::io;
use std::path::Path;

use crate::validate::read_prefix;

/// ELF `e_machine` constant for ARM64 / AArch64 (`0x00B7`).
pub const EM_AARCH64: u16 = 183;

/// Validates that `file_path` is an ELF binary with little-endian `e_machine == 183`.
pub fn validate_aarch64(file_path: &Path) -> io::Result<bool> {
    let mut data = [0u8; 20];
    let n = read_prefix(file_path, &mut data)?;

    if n < 20 {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "File too short for ELF64 header",
        ));
    }
    if &data[0..4] != b"\x7fELF" {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "Not an ELF binary",
        ));
    }
    if data[4] != 2 || data[5] != 1 {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "Expected 64-bit little-endian ELF binary",
        ));
    }

    let e_machine = u16::from_le_bytes([data[18], data[19]]);
    if e_machine != EM_AARCH64 {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            format!(
                "Architecture mismatch: expected AArch64 ({}), found {}",
                EM_AARCH64, e_machine
            ),
        ));
    }

    Ok(true)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;
    use std::path::PathBuf;
    use std::sync::atomic::{AtomicU64, Ordering};

    static COUNTER: AtomicU64 = AtomicU64::new(0);

    fn write_tmp(tag: &str, data: &[u8]) -> PathBuf {
        let id = COUNTER.fetch_add(1, Ordering::Relaxed);
        let p = std::env::temp_dir().join(format!(
            "agy_core_kit_elfarch_{}_{}_{}.bin",
            std::process::id(),
            id,
            tag
        ));
        fs::write(&p, data).unwrap();
        p
    }

    #[test]
    fn accepts_aarch64_and_rejects_x86_64() {
        let mut aarch64 = [0u8; 64];
        aarch64[0..4].copy_from_slice(b"\x7fELF");
        aarch64[4] = 2;
        aarch64[5] = 1;
        aarch64[18..20].copy_from_slice(&EM_AARCH64.to_le_bytes());

        let p_ok = write_tmp("arm64", &aarch64);
        assert!(validate_aarch64(&p_ok).unwrap());
        let _ = fs::remove_file(&p_ok);

        // x86_64 = EM_X86_64 (62)
        let mut x86 = aarch64;
        x86[18..20].copy_from_slice(&62u16.to_le_bytes());
        let p_x86 = write_tmp("x86_64", &x86);
        assert!(validate_aarch64(&p_x86).is_err());
        let _ = fs::remove_file(&p_x86);

        // Truncated (< 20 bytes)
        let p_short = write_tmp("short", &aarch64[..18]);
        assert!(validate_aarch64(&p_short).is_err());
        let _ = fs::remove_file(&p_short);
    }
}
