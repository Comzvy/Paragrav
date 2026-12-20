//! Extracts `language_server` (or a named target binary) from a `.tar.gz` archive
//! or copies a raw ELF executable into the destination path.

use std::fs::{self, File, OpenOptions};
use std::io::{self, Read};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU64, Ordering};

use crate::unpack::gzip::GzipDecoder;
use crate::unpack::tar::extract_entry_by_basename;

pub const DEFAULT_BINARY_NAME: &str = "language_server";
const MAX_DECOMPRESSED_TAR_BYTES: u64 = 4 * 1024 * 1024 * 1024; // 4 GiB safety cap
static EXTRACT_TMP_SEQ: AtomicU64 = AtomicU64::new(0);

/// Counting reader that enforces a strict upper bound on total decompressed bytes
/// across pre-target skipped entries, target extraction, and post-target trailer drain.
struct BoundedReader<R: Read> {
    inner: R,
    read: u64,
    limit: u64,
}

impl<R: Read> Read for BoundedReader<R> {
    fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
        let n = self.inner.read(buf)?;
        if n > 0 {
            self.read = self.read.saturating_add(n as u64);
            if self.read > self.limit {
                return Err(io::Error::new(
                    io::ErrorKind::InvalidData,
                    "Decompressed archive exceeds safety cap",
                ));
            }
        }
        Ok(n)
    }
}

fn reserve_sibling_temp_path(dest_path: &Path) -> io::Result<PathBuf> {
    let pid = std::process::id();
    for _ in 0..64 {
        let seq = EXTRACT_TMP_SEQ.fetch_add(1, Ordering::Relaxed);
        let tmp_path = dest_path.with_file_name(format!(".agy_extract.{}.{}.tmp", pid, seq));
        match OpenOptions::new()
            .write(true)
            .create_new(true)
            .open(&tmp_path)
        {
            Ok(_) => return Ok(tmp_path),
            Err(e) if e.kind() == io::ErrorKind::AlreadyExists => continue,
            Err(e) => return Err(e),
        }
    }
    Err(io::Error::new(
        io::ErrorKind::AlreadyExists,
        "Failed to allocate unique extraction temp file",
    ))
}

/// Extracts `binary_name` from `src_path` (either `.tar.gz` or raw ELF) to `dest_path`.
///
/// Creates missing parent directories of `dest_path`, validates gzip CRC-32/ISIZE trailers
/// BEFORE atomically committing the extracted binary to `dest_path`, and returns `Ok(true)`
/// when a non-empty file is written.
pub fn extract_core(src_path: &Path, dest_path: &Path, binary_name: &str) -> io::Result<bool> {
    if !src_path.exists() {
        return Err(io::Error::new(
            io::ErrorKind::NotFound,
            format!("Source file not found: {}", src_path.display()),
        ));
    }

    if let Some(parent) = dest_path.parent().filter(|p| !p.as_os_str().is_empty()) {
        fs::create_dir_all(parent)?;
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
        let tmp_path = reserve_sibling_temp_path(dest_path)?;
        let res = (|| -> io::Result<()> {
            let file = File::open(src_path)?;
            let mut bounded = BoundedReader {
                inner: GzipDecoder::new(file),
                read: 0,
                limit: MAX_DECOMPRESSED_TAR_BYTES,
            };
            let _written = extract_entry_by_basename(&mut bounded, binary_name, &tmp_path)?;
            // Drain remaining decompressed bytes (typically 1 KiB of tar EOF blocks)
            // so the RFC 1952 gzip trailer CRC-32 and ISIZE are strictly verified
            // BEFORE committing `tmp_path` to `dest_path`.
            let mut discard = vec![0u8; 16 * 1024];
            loop {
                match bounded.read(&mut discard) {
                    Ok(0) => break,
                    Ok(_) => {}
                    Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
                    Err(e) => return Err(e),
                }
            }
            fs::rename(&tmp_path, dest_path)?;
            Ok(())
        })();
        if let Err(e) = res {
            let _ = fs::remove_file(&tmp_path);
            return Err(e);
        }
    } else if n >= 4 && &magic[..4] == b"\x7fELF" {
        let same_file = match (fs::canonicalize(src_path), fs::canonicalize(dest_path)) {
            (Ok(a), Ok(b)) => a == b,
            _ => false,
        };
        if !same_file {
            let tmp_path = reserve_sibling_temp_path(dest_path)?;
            let copy_res = fs::copy(src_path, &tmp_path).and_then(|_| fs::rename(&tmp_path, dest_path));
            if let Err(e) = copy_res {
                let _ = fs::remove_file(&tmp_path);
                return Err(e);
            }
        }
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

        // Copying a raw ELF onto itself must NOT truncate the binary to 0 bytes
        assert!(extract_core(&src, &src, DEFAULT_BINARY_NAME).unwrap());
        assert_eq!(fs::read(&src).unwrap(), raw_elf);

        let _ = fs::remove_dir_all(&tmp);
    }

    #[test]
    fn corrupt_gzip_trailer_leaves_no_partial_binary_at_dest() {
        let tmp = make_temp_dir("bad_crc");
        let mut tar_data = Vec::new();
        append_entry(&mut tar_data, "language_server", "bin", b'0', b"\x7fELFPAYLOAD");
        finish_archive(&mut tar_data);

        let mut gz_data = gzip_compress_stored(&tar_data);
        let len = gz_data.len();
        gz_data[len - 8] ^= 0xff; // Corrupt CRC-32 trailer
        let archive_path = tmp.join("corrupt.tar.gz");
        fs::write(&archive_path, &gz_data).unwrap();

        let dest = tmp.join("language_server");
        assert!(extract_core(&archive_path, &dest, DEFAULT_BINARY_NAME).is_err());
        assert!(!dest.exists(), "corrupt archive must not commit partial file to dest");

        let _ = fs::remove_dir_all(&tmp);
    }
}
