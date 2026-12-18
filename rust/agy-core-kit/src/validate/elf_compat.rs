//! Validates ELF executable type (`ET_EXEC` or `ET_DYN`) for Android/Bionic execution.

use std::io;
use std::path::Path;

use crate::validate::read_prefix;

pub const ET_EXEC: u16 = 2;
pub const ET_DYN: u16 = 3;

/// Validates that `file_path` has ELF `e_type` equal to `ET_EXEC` (2) or `ET_DYN` (3),
/// returning `"ET_EXEC"` or `"ET_DYN"`.
pub fn validate_executable_type(file_path: &Path) -> io::Result<&'static str> {
    let mut data = [0u8; 18];
    let n = read_prefix(file_path, &mut data)?;

    if n < 18 || &data[0..4] != b"\x7fELF" || data[4] != 2 || data[5] != 1 {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "Invalid 64-bit little-endian ELF file",
        ));
    }

    let e_type = u16::from_le_bytes([data[16], data[17]]);
    match e_type {
        ET_EXEC => Ok("ET_EXEC"),
        ET_DYN => Ok("ET_DYN"),
        other => Err(io::Error::new(
            io::ErrorKind::InvalidData,
            format!("Unexpected ELF type: {} (expected ET_EXEC or ET_DYN)", other),
        )),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;
    use std::path::PathBuf;
    use std::sync::atomic::{AtomicU64, Ordering};

    static COUNTER: AtomicU64 = AtomicU64::new(0);

    fn write_tmp(tag: &str, e_type: u16) -> PathBuf {
        let id = COUNTER.fetch_add(1, Ordering::Relaxed);
        let p = std::env::temp_dir().join(format!(
            "agy_core_kit_elfcompat_{}_{}_{}.bin",
            std::process::id(),
            id,
            tag
        ));
        let mut buf = [0u8; 64];
        buf[0..4].copy_from_slice(b"\x7fELF");
        buf[4] = 2;
        buf[5] = 1;
        buf[16..18].copy_from_slice(&e_type.to_le_bytes());
        buf[18..20].copy_from_slice(&183u16.to_le_bytes());
        fs::write(&p, buf).unwrap();
        p
    }

    #[test]
    fn accepts_et_exec_and_et_dyn_and_rejects_et_rel() {
        let p_exec = write_tmp("exec", ET_EXEC);
        assert_eq!(validate_executable_type(&p_exec).unwrap(), "ET_EXEC");
        let _ = fs::remove_file(&p_exec);

        let p_dyn = write_tmp("dyn", ET_DYN);
        assert_eq!(validate_executable_type(&p_dyn).unwrap(), "ET_DYN");
        let _ = fs::remove_file(&p_dyn);

        // ET_REL == 1 -> rejected
        let p_rel = write_tmp("rel", 1);
        assert!(validate_executable_type(&p_rel).is_err());
        let _ = fs::remove_file(&p_rel);
    }
}
