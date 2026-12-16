//! Extracts `language_server` (or a named target binary) from a `.tar.gz` archive
//! or copies a raw ELF executable into the destination path.

use std::fs::{self, File};
use std::io::{self, Read};
use std::path::Path;

use crate::unpack::gzip::GzipDecoder;
use crate::unpack::tar::extract_entry_by_basename;

pub const DEFAULT_BINARY_NAME: &str = "language_server";

/// Extracts `binary_name` from `src_path` (either `.tar.gz` or raw ELF) to `dest_path`.
///
/// Creates missing parent directories of `dest_path`, validates gzip CRC-32/ISIZE trailers
/// for `.tar.gz` inputs, and returns `Ok(true)` when a non-empty file is written.
pub fn extract_core(src_path: &Path, dest_path: &Path, binary_name: &str) -> io::Result<bool> {
    if !src_path.exists() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("Source file not found: {}", src_path.display()),
        ));
    }

    if let Some(parent) = dest_path.parent() {
        if !parent.as_os_str().is_empty() {
            fs::create_dir_all(parent)?;
        }
    }

    let mut magic = [0u8; 4];
    let mut n = 0usize;
    {
        let mut f = File::open(src_path)?;
        while n < magic.len() {
            match f.read(&mut magic[n..]) {
                Ok(0) => break,
                Ok(k) => n += k,
                Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
                Err(e) => return Err(e),
            }
        }
    }

    if n >= 2 && magic[0] == 0x1f && magic[1] == 0x8b {
        let file = File::open(src_path)?;
        let mut gz = GzipDecoder::new(file);
        let _written = extract_entry_by_basename(&mut gz, binary_name, dest_path)?;
        // Drain remaining decompressed bytes (typically 1 KiB of tar EOF blocks)
        // so the RFC 1952 gzip trailer CRC-32 and ISIZE are always strictly verified.
        let mut discard = vec![0u8; 16 * 1024];
        loop {
            match gz.read(&mut discard) {
                Ok(0) => break,
                Ok(_) => continue,
                Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
                Err(e) => return Err(e),
            }
        }
    } else if n >= 4 && &magic[..4] == b"\x7fELF" {
        fs::copy(src_path, dest_path)?;
    } else {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            format!("Unsupported format in source file: {}", src_path.display()),
        ));
    }

    let ok = dest_path.is_file()
        && fs::metadata(dest_path)
            .map(|m| m.len() > 0)
            .unwrap_or(false);
    Ok(ok)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::unpack::archive_detector::{detect_type, TYPE_ELF, TYPE_TAR_GZ};
    use crate::unpack::gzip::gzip_compress_stored;
    use crate::unpack::tar::test_util::{append_entry, finish_archive};
    use std::path::PathBuf;
    use std::sync::atomic::{AtomicU64, Ordering};

    static COUNTER: AtomicU64 = AtomicU64::new(0);

    fn make_temp_dir(tag: &str) -> PathBuf {
        let id = COUNTER.fetch_add(1, Ordering::Relaxed);
        let dir = std::env::temp_dir().join(format!(
            "agy_core_kit_extract_{}_{}_{}",
            std::process::id(),
            id,
            tag
        ));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        dir
    }

    #[test]
    fn extracts_binary_from_synthetic_tar_gz() {
        let tmp = make_temp_dir("targz");
        let mut elf_payload = vec![0u8; 64];
        elf_payload[0..4].copy_from_slice(b"\x7fELF");
        elf_payload[4] = 2; // 64-bit
        elf_payload[5] = 1; // LE
        elf_payload[16..18].copy_from_slice(&3u16.to_le_bytes()); // ET_DYN
        elf_payload[18..20].copy_from_slice(&183u16.to_le_bytes()); // EM_AARCH64

        let mut tar_data = Vec::new();
        append_entry(&mut tar_data, "README.txt", "release", b'0', b"readme");
        append_entry(
            &mut tar_data,
            "language_server",
            "release/bin",
            b'0',
            &elf_payload,
        );
        finish_archive(&mut tar_data);

        let gz_data = gzip_compress_stored(&tar_data);
        let archive_path = tmp.join("language_server.tar.gz");
        fs::write(&archive_path, &gz_data).unwrap();
        assert_eq!(detect_type(&archive_path), TYPE_TAR_GZ);

        let dest = tmp.join("nested").join("dir").join("language_server");
        assert!(extract_core(&archive_path, &dest, DEFAULT_BINARY_NAME).unwrap());
        assert_eq!(detect_type(&dest), TYPE_ELF);
        assert_eq!(fs::read(&dest).unwrap(), elf_payload);

        // Missing binary name inside archive must error
        let dest_missing = tmp.join("missing_bin");
        assert!(extract_core(&archive_path, &dest_missing, "does_not_exist").is_err());

        let _ = fs::remove_dir_all(&tmp);
    }

    #[test]
    fn extracts_raw_elf_directly_and_rejects_unknown() {
        let tmp = make_temp_dir("raw_elf");
        let raw_elf = b"\x7fELF\x02\x01\x01\x00RAW_ELF_BODY_DATA";
        let src = tmp.join("raw_server");
        fs::write(&src, raw_elf).unwrap();

        let dest = tmp.join("out").join("language_server");
        assert!(extract_core(&src, &dest, DEFAULT_BINARY_NAME).unwrap());
        assert_eq!(fs::read(&dest).unwrap(), raw_elf);

        let junk = tmp.join("junk.bin");
        fs::write(&junk, b"NOT_ELF_OR_GZIP").unwrap();
        assert!(extract_core(&junk, &tmp.join("junk_out"), DEFAULT_BINARY_NAME).is_err());

        let _ = fs::remove_dir_all(&tmp);
    }
}
