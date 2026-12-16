//! Detects whether a core artifact is a gzip tarball (`tar_gz`), raw ELF binary (`elf`),
//! unknown format (`unknown`), or missing (`not_found`).

use std::fs::File;
use std::io::{self, Read};
use std::path::Path;

pub const TYPE_NOT_FOUND: &str = "not_found";
pub const TYPE_TAR_GZ: &str = "tar_gz";
pub const TYPE_ELF: &str = "elf";
pub const TYPE_UNKNOWN: &str = "unknown";

/// Detects the format of `file_path` by inspecting its leading magic bytes.
///
/// Returns `"not_found"`, `"tar_gz"`, `"elf"`, or `"unknown"`.
pub fn detect_type(file_path: &Path) -> &'static str {
    if !file_path.is_file() {
        return TYPE_NOT_FOUND;
    }
    let mut f = match File::open(file_path) {
        Ok(f) => f,
        Err(_) => return TYPE_NOT_FOUND,
    };
    let mut magic = [0u8; 4];
    let mut n = 0usize;
    while n < magic.len() {
        match f.read(&mut magic[n..]) {
            Ok(0) => break,
            Ok(k) => n += k,
            Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
            Err(_) => return TYPE_UNKNOWN,
        }
    }
    if n >= 2 && magic[0] == 0x1f && magic[1] == 0x8b {
        return TYPE_TAR_GZ;
    }
    if n >= 4 && &magic[..4] == b"\x7fELF" {
        return TYPE_ELF;
    }
    TYPE_UNKNOWN
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;
    use std::sync::atomic::{AtomicU64, Ordering};

    static COUNTER: AtomicU64 = AtomicU64::new(0);

    fn temp_file(tag: &str, bytes: &[u8]) -> std::path::PathBuf {
        let id = COUNTER.fetch_add(1, Ordering::Relaxed);
        let p = std::env::temp_dir().join(format!(
            "agy_core_kit_detect_{}_{}_{}.bin",
            std::process::id(),
            id,
            tag
        ));
        fs::write(&p, bytes).unwrap();
        p
    }

    #[test]
    fn detects_tar_gz_elf_unknown_and_not_found() {
        let missing = std::env::temp_dir().join(format!(
            "agy_core_kit_nonexistent_{}.bin",
            std::process::id()
        ));
        let _ = fs::remove_file(&missing);
        assert_eq!(detect_type(&missing), TYPE_NOT_FOUND);

        let gz = temp_file("gz", &[0x1f, 0x8b, 0x08, 0x00]);
        assert_eq!(detect_type(&gz), TYPE_TAR_GZ);
        let _ = fs::remove_file(&gz);

        let elf = temp_file("elf", b"\x7fELF\x02\x01\x01\x00");
        assert_eq!(detect_type(&elf), TYPE_ELF);
        let _ = fs::remove_file(&elf);

        let unk = temp_file("unk", b"PK\x03\x04");
        assert_eq!(detect_type(&unk), TYPE_UNKNOWN);
        let _ = fs::remove_file(&unk);

        let short = temp_file("short", &[0x7f]);
        assert_eq!(detect_type(&short), TYPE_UNKNOWN);
        let _ = fs::remove_file(&short);
    }
}
