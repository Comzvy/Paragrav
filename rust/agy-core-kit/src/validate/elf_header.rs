//! Validates ELF header magic (`\x7fELF`), 64-bit class (`EI_CLASS == 2`),
//! and little-endian byte order (`EI_DATA == 1`).

use std::io;
use std::path::Path;

use crate::validate::read_prefix;

pub const EI_CLASS_64: u8 = 2;
pub const EI_DATA_LE: u8 = 1;

/// Validates that `file_path` is at least 16 bytes and begins with a 64-bit
/// little-endian ELF header (`\x7fELF`, `EI_CLASS == 2`, `EI_DATA == 1`).
pub fn validate_elf_header(file_path: &Path) -> io::Result<bool> {
    let mut header = [0u8; 16];
    let n = read_prefix(file_path, &mut header)?;

    if n < 16 {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "File is smaller than 16 bytes (not an ELF)",
        ));
    }

    if &header[0..4] != b"\x7fELF" {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            format!("Invalid ELF magic: {:02x?}", &header[0..4]),
        ));
    }

    let ei_class = header[4];
    if ei_class != EI_CLASS_64 {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            format!("Expected 64-bit ELF (class 2), got: {}", ei_class),
        ));
    }

    let ei_data = header[5];
    if ei_data != EI_DATA_LE {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            format!("Expected little-endian ELF (data 1), got: {}", ei_data),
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
            "agy_core_kit_elfhdr_{}_{}_{}.bin",
            std::process::id(),
            id,
            tag
        ));
        fs::write(&p, data).unwrap();
        p
    }

    #[test]
    fn accepts_valid_elf64_le_and_rejects_invalid_headers() {
        let mut valid = [0u8; 64];
        valid[0..4].copy_from_slice(b"\x7fELF");
        valid[4] = EI_CLASS_64;
        valid[5] = EI_DATA_LE;
        let p_ok = write_tmp("ok", &valid);
        assert!(validate_elf_header(&p_ok).unwrap());
        let _ = fs::remove_file(&p_ok);

        // Too short (< 16 bytes)
        let p_short = write_tmp("short", b"\x7fELF\x02\x01");
        assert!(validate_elf_header(&p_short).is_err());
        let _ = fs::remove_file(&p_short);

        // Bad magic
        let mut bad_magic = valid;
        bad_magic[0] = 0x1f;
        let p_magic = write_tmp("magic", &bad_magic);
        assert!(validate_elf_header(&p_magic).is_err());
        let _ = fs::remove_file(&p_magic);

        // 32-bit ELF (EI_CLASS == 1)
        let mut elf32 = valid;
        elf32[4] = 1;
        let p_32 = write_tmp("32bit", &elf32);
        assert!(validate_elf_header(&p_32).is_err());
        let _ = fs::remove_file(&p_32);

        // Big-endian ELF (EI_DATA == 2)
        let mut be = valid;
        be[5] = 2;
        let p_be = write_tmp("be", &be);
        assert!(validate_elf_header(&p_be).is_err());
        let _ = fs::remove_file(&p_be);
    }
}
