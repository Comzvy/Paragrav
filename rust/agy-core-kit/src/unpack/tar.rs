//! Streaming POSIX ustar, GNU LongName (`L`), and PAX (`x`/`g`) TAR archive reader.
//!
//! Iterates archive entries without buffering the archive in memory and streams
//! matching binaries directly to disk using a 64 KiB buffer.

use std::fs::File;
use std::io::{self, Read, Write};
use std::path::Path;

pub const BLOCK_SIZE: usize = 512;
const COPY_BUF_SIZE: usize = 64 * 1024;
const SKIP_BUF_SIZE: usize = 16 * 1024;
const MAX_META_ENTRY_BYTES: u64 = 1024 * 1024;
const MAX_EXTRACTED_BINARY_BYTES: u64 = 2 * 1024 * 1024 * 1024; // 2 GiB safety cap

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct TarEntryHeader {
    pub path: String,
    pub size: u64,
    pub typeflag: u8,
}

impl TarEntryHeader {
    /// Returns `true` if this entry represents a regular file (`0`, `\0`, or `7`)
    /// and is not a V7 legacy directory entry ending with `/`.
    pub fn is_file(&self) -> bool {
        matches!(self.typeflag, b'0' | 0 | b'7') && !self.path.ends_with('/')
    }
}

/// Extracts the POSIX basename of a tar entry path (matching `os.path.basename` on Unix).
pub fn tar_basename(path: &str) -> &str {
    path.rsplit('/').next().unwrap_or(path)
}

fn read_retry<R: Read>(reader: &mut R, buf: &mut [u8]) -> io::Result<usize> {
    loop {
        match reader.read(buf) {
            Ok(n) => return Ok(n),
            Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
            Err(e) => return Err(e),
        }
    }
}

/// Reads an entire 512-byte tar header block.
/// Returns `Ok(false)` on clean EOF at a block boundary, `Err(UnexpectedEof)` on partial block.
fn read_header_block<R: Read>(reader: &mut R, block: &mut [u8; BLOCK_SIZE]) -> io::Result<bool> {
    let mut read_total = 0usize;
    while read_total < BLOCK_SIZE {
        let n = read_retry(reader, &mut block[read_total..])?;
        if n == 0 {
            if read_total == 0 {
                return Ok(false);
            }
            return Err(io::Error::new(
                io::ErrorKind::UnexpectedEof,
                "truncated 512-byte tar header block",
            ));
        }
        read_total += n;
    }
    Ok(true)
}

fn read_exact_vec<R: Read>(reader: &mut R, len: usize) -> io::Result<Vec<u8>> {
    let mut out = vec![0u8; len];
    let mut pos = 0usize;
    while pos < len {
        let n = read_retry(reader, &mut out[pos..])?;
        if n == 0 {
            return Err(io::Error::new(
                io::ErrorKind::UnexpectedEof,
                "unexpected EOF reading tar metadata entry",
            ));
        }
        pos += n;
    }
    Ok(out)
}

fn skip_exact<R: Read>(reader: &mut R, mut remaining: u64) -> io::Result<()> {
    if remaining == 0 {
        return Ok(());
    }
    let mut scratch = vec![0u8; SKIP_BUF_SIZE];
    while remaining > 0 {
        let take = (scratch.len() as u64).min(remaining) as usize;
        let n = read_retry(reader, &mut scratch[..take])?;
        if n == 0 {
            return Err(io::Error::new(
                io::ErrorKind::UnexpectedEof,
                "unexpected EOF skipping tar entry bytes",
            ));
        }
        remaining -= n as u64;
    }
    Ok(())
}

fn parse_octal_or_base256(field: &[u8]) -> io::Result<u64> {
    if field.is_empty() {
        return Ok(0);
    }
    // GNU base-256 integer extension (high bit set in first byte; bit 6 is sign).
    if (field[0] & 0x80) != 0 {
        if (field[0] & 0x40) != 0 {
            return Err(io::Error::new(
                io::ErrorKind::InvalidData,
                "negative GNU base-256 field in tar header",
            ));
        }
        let mut val = (field[0] & 0x3f) as u64;
        for &b in &field[1..] {
            if val > (u64::MAX >> 8) {
                return Err(io::Error::new(
                    io::ErrorKind::InvalidData,
                    "GNU base-256 integer overflow in tar header",
                ));
            }
            val = (val << 8) | (b as u64);
        }
        return Ok(val);
    }

    let start = field
        .iter()
        .position(|&b| b != b' ' && b != 0)
        .unwrap_or(field.len());
    let rest = &field[start..];
    let end = rest
        .iter()
        .position(|&b| b == 0 || b == b' ')
        .unwrap_or(rest.len());
    let digits = &rest[..end];
    if digits.is_empty() {
        return Ok(0);
    }
    let mut val = 0u64;
    for &b in digits {
        if !(b'0'..=b'7').contains(&b) {
            return Err(io::Error::new(
                io::ErrorKind::InvalidData,
                "invalid octal digit in tar header",
            ));
        }
        val = val
            .checked_mul(8)
            .and_then(|v| v.checked_add((b - b'0') as u64))
            .ok_or_else(|| {
                io::Error::new(io::ErrorKind::InvalidData, "octal overflow in tar header")
            })?;
    }
    Ok(val)
}

fn verify_header_checksum(hdr: &[u8; BLOCK_SIZE]) -> io::Result<()> {
    let stored = parse_octal_or_base256(&hdr[148..156])?;
    let mut unsigned_sum: u64 = 0;
    let mut signed_sum: i64 = 0;
    for (i, &b) in hdr.iter().enumerate() {
        let v = if (148..156).contains(&i) { b' ' } else { b };
        unsigned_sum += v as u64;
        signed_sum += (v as i8) as i64;
    }
    if stored == unsigned_sum || (signed_sum >= 0 && stored == signed_sum as u64) {
        Ok(())
    } else {
        Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "invalid tar header checksum",
        ))
    }
}

fn read_cstr(field: &[u8]) -> String {
    let end = field.iter().position(|&b| b == 0).unwrap_or(field.len());
    String::from_utf8_lossy(&field[..end]).into_owned()
}

/// Parses POSIX PAX extended header records (`<len> <key>=<value>\n`),
/// returning any overridden `path` and `size` values or rejecting malformed records.
fn parse_pax_records(data: &[u8]) -> io::Result<(Option<String>, Option<u64>)> {
    let mut path: Option<String> = None;
    let mut size: Option<u64> = None;
    let mut pos = 0usize;

    while pos < data.len() {
        let rest = &data[pos..];
        let sp = rest.iter().position(|&b| b == b' ').ok_or_else(|| {
            io::Error::new(
                io::ErrorKind::InvalidData,
                "malformed PAX record (missing length delimiter)",
            )
        })?;
        let len_str = std::str::from_utf8(&rest[..sp]).map_err(|_| {
            io::Error::new(io::ErrorKind::InvalidData, "invalid UTF-8 in PAX record length")
        })?;
        if len_str.is_empty() || !len_str.bytes().all(|b| b.is_ascii_digit()) {
            return Err(io::Error::new(
                io::ErrorKind::InvalidData,
                "invalid PAX record length",
            ));
        }
        let rec_len = len_str.parse::<usize>().map_err(|_| {
            io::Error::new(io::ErrorKind::InvalidData, "PAX record length overflow")
        })?;
        if rec_len <= sp + 2 {
            return Err(io::Error::new(
                io::ErrorKind::InvalidData,
                "PAX record length too small",
            ));
        }
        let next_pos = pos.checked_add(rec_len).filter(|&np| np <= data.len()).ok_or_else(|| {
            io::Error::new(io::ErrorKind::InvalidData, "PAX record exceeds header size")
        })?;
        if rest[rec_len - 1] != b'\n' {
            return Err(io::Error::new(
                io::ErrorKind::InvalidData,
                "PAX record missing trailing newline",
            ));
        }

        let body = &rest[sp + 1..rec_len - 1];
        let eq = body.iter().position(|&b| b == b'=').ok_or_else(|| {
            io::Error::new(io::ErrorKind::InvalidData, "malformed PAX record (missing '=')")
        })?;
        let key = &body[..eq];
        let val = &body[eq + 1..];
        if key == b"path" {
            path = Some(String::from_utf8_lossy(val).into_owned());
        } else if key == b"size" {
            let s = std::str::from_utf8(val).map_err(|_| {
                io::Error::new(io::ErrorKind::InvalidData, "invalid UTF-8 in PAX size")
            })?;
            if s.is_empty() || !s.bytes().all(|b| b.is_ascii_digit()) {
                return Err(io::Error::new(
                    io::ErrorKind::InvalidData,
                    "invalid PAX size value",
                ));
            }
            let n = s.parse::<u64>().map_err(|_| {
                io::Error::new(io::ErrorKind::InvalidData, "PAX size overflow")
            })?;
            size = Some(n);
        }
        pos = next_pos;
    }

    Ok((path, size))
}

#[inline]
fn pad_for_size(size: u64) -> u64 {
    let rem = size % (BLOCK_SIZE as u64);
    if rem == 0 {
        0
    } else {
        (BLOCK_SIZE as u64) - rem
    }
}

const MAX_TAR_ENTRIES: usize = 200_000;

/// Streaming TAR reader that never buffers the full archive in memory.
pub struct TarReader<R: Read> {
    reader: R,
    pending_skip: u64,
    gnu_long_name: Option<String>,
    pax_next_path: Option<String>,
    pax_next_size: Option<u64>,
    pax_global_path: Option<String>,
    entries_seen: usize,
    eof: bool,
}

impl<R: Read> TarReader<R> {
    pub fn new(reader: R) -> Self {
        Self {
            reader,
            pending_skip: 0,
            gnu_long_name: None,
            pax_next_path: None,
            pax_next_size: None,
            pax_global_path: None,
            entries_seen: 0,
            eof: false,
        }
    }

    pub fn next_entry(&mut self) -> io::Result<Option<TarEntry<'_, R>>> {
        if self.eof {
            return Ok(None);
        }

        if self.pending_skip > 0 {
            let skip = self.pending_skip;
            self.pending_skip = 0;
            skip_exact(&mut self.reader, skip)?;
        }

        let mut hdr = [0u8; BLOCK_SIZE];
        loop {
            if !read_header_block(&mut self.reader, &mut hdr)? {
                self.eof = true;
                return Ok(None);
            }
            if hdr.iter().all(|&b| b == 0) {
                self.eof = true;
                return Ok(None);
            }

            verify_header_checksum(&hdr)?;
            self.entries_seen += 1;
            if self.entries_seen > MAX_TAR_ENTRIES {
                return Err(io::Error::new(
                    io::ErrorKind::InvalidData,
                    "TAR archive entry count exceeds safety cap",
                ));
            }

            let raw_size = parse_octal_or_base256(&hdr[124..136])?;
            let typeflag = hdr[156];
            let raw_name = read_cstr(&hdr[0..100]);
            let magic = &hdr[257..263];
            let prefix = read_cstr(&hdr[345..500]);

            match typeflag {
                b'L' => {
                    // GNU LongName metadata entry for the immediately following entry.
                    if raw_size > MAX_META_ENTRY_BYTES {
                        return Err(io::Error::new(
                            io::ErrorKind::InvalidData,
                            "GNU LongName tar entry exceeds safety cap",
                        ));
                    }
                    let mut data = read_exact_vec(&mut self.reader, raw_size as usize)?;
                    skip_exact(&mut self.reader, pad_for_size(raw_size))?;
                    while data.last() == Some(&0) {
                        data.pop();
                    }
                    self.gnu_long_name = Some(String::from_utf8_lossy(&data).into_owned());
                    continue;
                }
                b'K' => {
                    // GNU LongLink: bound size before skipping to block metadata bomb.
                    if raw_size > MAX_META_ENTRY_BYTES {
                        return Err(io::Error::new(
                            io::ErrorKind::InvalidData,
                            "GNU LongLink tar entry exceeds safety cap",
                        ));
                    }
                    let total = raw_size.checked_add(pad_for_size(raw_size)).ok_or_else(|| {
                        io::Error::new(io::ErrorKind::InvalidData, "tar entry size overflow")
                    })?;
                    skip_exact(&mut self.reader, total)?;
                    continue;
                }
                b'x' => {
                    // POSIX PAX per-file extended header.
                    if raw_size > MAX_META_ENTRY_BYTES {
                        return Err(io::Error::new(
                            io::ErrorKind::InvalidData,
                            "PAX extended tar header exceeds safety cap",
                        ));
                    }
                    let data = read_exact_vec(&mut self.reader, raw_size as usize)?;
                    skip_exact(&mut self.reader, pad_for_size(raw_size))?;
                    let (pax_path, pax_size) = parse_pax_records(&data)?;
                    if pax_path.is_some() {
                        self.pax_next_path = pax_path;
                    }
                    if pax_size.is_some() {
                        self.pax_next_size = pax_size;
                    }
                    continue;
                }
                b'g' => {
                    // POSIX PAX global extended header.
                    if raw_size > MAX_META_ENTRY_BYTES {
                        return Err(io::Error::new(
                            io::ErrorKind::InvalidData,
                            "PAX global tar header exceeds safety cap",
                        ));
                    }
                    let data = read_exact_vec(&mut self.reader, raw_size as usize)?;
                    skip_exact(&mut self.reader, pad_for_size(raw_size))?;
                    let (pax_path, _) = parse_pax_records(&data)?;
                    if pax_path.is_some() {
                        self.pax_global_path = pax_path;
                    }
                    continue;
                }
                _ => {
                    let pax_path = self.pax_next_path.take();
                    let gnu_path = self.gnu_long_name.take();
                    let pax_size = self.pax_next_size.take();

                    let path = if let Some(p) = pax_path {
                        p
                    } else if let Some(p) = gnu_path {
                        p
                    } else if magic.starts_with(b"ustar") && !prefix.is_empty() {
                        format!("{}/{}", prefix, raw_name)
                    } else if !raw_name.is_empty() {
                        raw_name
                    } else {
                        self.pax_global_path.clone().unwrap_or_default()
                    };

                    let size = pax_size.unwrap_or(raw_size);
                    let pad = pad_for_size(size);
                    self.pending_skip = size.checked_add(pad).ok_or_else(|| {
                        io::Error::new(io::ErrorKind::InvalidData, "tar entry size overflow")
                    })?;

                    return Ok(Some(TarEntry {
                        header: TarEntryHeader {
                            path,
                            size,
                            typeflag,
                        },
                        remaining: size,
                        tar: self,
                    }));
                }
            }
        }
    }
}

/// Streaming handle to a single TAR entry's data payload.
pub struct TarEntry<'a, R: Read> {
    header: TarEntryHeader,
    remaining: u64,
    tar: &'a mut TarReader<R>,
}

impl<'a, R: Read> TarEntry<'a, R> {
    pub fn header(&self) -> &TarEntryHeader {
        &self.header
    }

    pub fn path(&self) -> &str {
        &self.header.path
    }

    pub fn size(&self) -> u64 {
        self.header.size
    }

    pub fn is_file(&self) -> bool {
        self.header.is_file()
    }
}

impl<'a, R: Read> Read for TarEntry<'a, R> {
    fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
        if self.remaining == 0 || buf.is_empty() {
            return Ok(0);
        }
        let max_read = (buf.len() as u64).min(self.remaining) as usize;
        let n = read_retry(&mut self.tar.reader, &mut buf[..max_read])?;
        if n == 0 {
            return Err(io::Error::new(
                io::ErrorKind::UnexpectedEof,
                "unexpected EOF inside tar entry payload",
            ));
        }
        self.remaining -= n as u64;
        self.tar.pending_skip -= n as u64;
        Ok(n)
    }
}

/// Streams through a TAR archive looking for the first regular file whose basename
/// equals `binary_name`, writing its bytes directly to `dest_path` using a 64 KiB buffer.
pub fn extract_entry_by_basename<R: Read>(
    reader: R,
    binary_name: &str,
    dest_path: &Path,
) -> io::Result<u64> {
    if binary_name.is_empty()
        || binary_name == "."
        || binary_name == ".."
        || binary_name.contains(['/', '\\', '\0'])
    {
        return Err(io::Error::new(
            io::ErrorKind::InvalidInput,
            format!("Invalid target binary name: {:?}", binary_name),
        ));
    }

    let mut tar = TarReader::new(reader);
    while let Some(mut entry) = tar.next_entry()? {
        if entry.is_file() && tar_basename(entry.path()) == binary_name {
            if entry.size() > MAX_EXTRACTED_BINARY_BYTES {
                return Err(io::Error::new(
                    io::ErrorKind::InvalidData,
                    format!(
                        "Archive entry '{}' exceeds safety cap ({} bytes)",
                        entry.path(),
                        entry.size()
                    ),
                ));
            }
            let mut out = File::create(dest_path)?;
            let mut buf = vec![0u8; COPY_BUF_SIZE];
            let mut copied = 0u64;
            loop {
                let n = entry.read(&mut buf)?;
                if n == 0 {
                    break;
                }
                copied = copied.checked_add(n as u64).ok_or_else(|| {
                    io::Error::new(io::ErrorKind::InvalidData, "extracted size overflow")
                })?;
                if copied > MAX_EXTRACTED_BINARY_BYTES {
                    return Err(io::Error::new(
                        io::ErrorKind::InvalidData,
                        "extracted binary exceeds safety cap",
                    ));
                }
                out.write_all(&buf[..n])?;
            }
            out.flush()?;
            return Ok(copied);
        }
    }
    Err(io::Error::new(
        io::ErrorKind::NotFound,
        format!("Binary '{}' not found inside archive", binary_name),
    ))
}

#[cfg(test)]
pub(crate) mod test_util {
    use super::*;

    fn write_octal(dst: &mut [u8], val: u64) {
        let width = dst.len() - 1;
        let s = format!("{:0width$o}", val, width = width);
        let bytes = s.as_bytes();
        let copy_len = bytes.len().min(width);
        dst[..copy_len].copy_from_slice(&bytes[bytes.len() - copy_len..]);
        dst[copy_len] = 0;
    }

    pub fn make_tar_header(name: &str, prefix: &str, size: u64, typeflag: u8) -> [u8; BLOCK_SIZE] {
        let mut hdr = [0u8; BLOCK_SIZE];
        let name_bytes = name.as_bytes();
        let nlen = name_bytes.len().min(100);
        hdr[..nlen].copy_from_slice(&name_bytes[..nlen]);
        write_octal(&mut hdr[100..108], 0o755);
        write_octal(&mut hdr[108..116], 0);
        write_octal(&mut hdr[116..124], 0);
        write_octal(&mut hdr[124..136], size);
        write_octal(&mut hdr[136..148], 1_700_000_000);
        hdr[148..156].fill(b' ');
        hdr[156] = typeflag;
        hdr[257..263].copy_from_slice(b"ustar\0");
        hdr[263..265].copy_from_slice(b"00");
        let pref_bytes = prefix.as_bytes();
        let plen = pref_bytes.len().min(155);
        hdr[345..345 + plen].copy_from_slice(&pref_bytes[..plen]);

        let sum: u64 = hdr.iter().map(|&b| b as u64).sum();
        let csum = format!("{:06o}\0 ", sum);
        hdr[148..156].copy_from_slice(csum.as_bytes());
        hdr
    }

    pub fn append_entry(archive: &mut Vec<u8>, name: &str, prefix: &str, typeflag: u8, data: &[u8]) {
        let hdr = make_tar_header(name, prefix, data.len() as u64, typeflag);
        archive.extend_from_slice(&hdr);
        archive.extend_from_slice(data);
        let pad = pad_for_size(data.len() as u64) as usize;
        archive.resize(archive.len() + pad, 0);
    }

    pub fn finish_archive(archive: &mut Vec<u8>) {
        archive.resize(archive.len() + BLOCK_SIZE * 2, 0);
    }

    pub fn make_pax_record(key: &str, value: &str) -> Vec<u8> {
        let rest = format!(" {}={}\n", key, value);
        // Compute exact decimal prefix length iteratively.
        let mut total = rest.len() + 1;
        loop {
            let candidate = format!("{}{}", total, rest);
            if candidate.len() == total {
                return candidate.into_bytes();
            }
            total = candidate.len();
        }
    }
}

#[cfg(test)]
mod tests {
    use super::test_util::*;
    use super::*;

    #[test]
    fn reads_ustar_with_prefix_and_skips_unread_entries() {
        let mut tar_bytes = Vec::new();
        append_entry(&mut tar_bytes, "readme.txt", "pkg", b'0', b"skip me please");
        append_entry(&mut tar_bytes, "bin/", "pkg", b'5', b"");
        let payload = b"\x7fELF_FAKE_LANGUAGE_SERVER_PAYLOAD_123456";
        append_entry(&mut tar_bytes, "language_server", "pkg/bin", b'0', payload);
        finish_archive(&mut tar_bytes);

        let mut reader = TarReader::new(tar_bytes.as_slice());

        let e1 = reader.next_entry().unwrap().unwrap();
        assert_eq!(e1.path(), "pkg/readme.txt");
        assert!(e1.is_file());
        // Intentionally drop e1 without reading it to verify automatic skip!
        drop(e1);

        let e2 = reader.next_entry().unwrap().unwrap();
        assert_eq!(e2.path(), "pkg/bin/");
        assert!(!e2.is_file());
        drop(e2);

        let mut e3 = reader.next_entry().unwrap().unwrap();
        assert_eq!(e3.path(), "pkg/bin/language_server");
        assert_eq!(tar_basename(e3.path()), "language_server");
        let mut got = Vec::new();
        e3.read_to_end(&mut got).unwrap();
        assert_eq!(got, payload);
        drop(e3);

        assert!(reader.next_entry().unwrap().is_none());
    }

    #[test]
    fn reads_gnu_longname_entry() {
        let long_path = format!("{}/language_server", "very_deep_directory".repeat(8));
        assert!(long_path.len() > 150);
        let mut long_name_data = long_path.as_bytes().to_vec();
        long_name_data.push(0);

        let mut tar_bytes = Vec::new();
        append_entry(&mut tar_bytes, "././@LongLink", "", b'L', &long_name_data);
        append_entry(&mut tar_bytes, "truncated_short_name", "", b'0', b"GNU_LONG_PAYLOAD");
        finish_archive(&mut tar_bytes);

        let mut reader = TarReader::new(tar_bytes.as_slice());
        let mut entry = reader.next_entry().unwrap().unwrap();
        assert_eq!(entry.path(), long_path);
        assert_eq!(tar_basename(entry.path()), "language_server");
        let mut got = Vec::new();
        entry.read_to_end(&mut got).unwrap();
        assert_eq!(got, b"GNU_LONG_PAYLOAD");
    }

    #[test]
    fn reads_pax_extended_path_and_size() {
        let pax_path = "pax/deep/override/path/language_server";
        let payload = b"PAX_PAYLOAD_BYTES_0123456789";
        let mut pax_data = Vec::new();
        pax_data.extend_from_slice(&make_pax_record("path", pax_path));
        pax_data.extend_from_slice(&make_pax_record("size", &payload.len().to_string()));

        let mut tar_bytes = Vec::new();
        append_entry(&mut tar_bytes, "PaxHeader/x", "", b'x', &pax_data);
        // Put size=0 in the ustar header so PAX size override is genuinely exercised!
        let hdr = make_tar_header("ignored_short_name", "", 0, b'0');
        tar_bytes.extend_from_slice(&hdr);
        tar_bytes.extend_from_slice(payload);
        let pad = pad_for_size(payload.len() as u64) as usize;
        tar_bytes.resize(tar_bytes.len() + pad, 0);
        finish_archive(&mut tar_bytes);

        let mut reader = TarReader::new(tar_bytes.as_slice());
        let mut entry = reader.next_entry().unwrap().unwrap();
        assert_eq!(entry.path(), pax_path);
        assert_eq!(entry.size(), payload.len() as u64);
        let mut got = Vec::new();
        entry.read_to_end(&mut got).unwrap();
        assert_eq!(got, payload);
    }

    #[test]
    fn rejects_bad_tar_checksum() {
        let mut tar_bytes = Vec::new();
        append_entry(&mut tar_bytes, "language_server", "", b'0', b"abc");
        finish_archive(&mut tar_bytes);
        tar_bytes[0] ^= 0xff; // Corrupt name without updating checksum

        let mut reader = TarReader::new(tar_bytes.as_slice());
        assert!(reader.next_entry().is_err());
    }

    #[test]
    fn rejects_negative_gnu_base256_sign_bit() {
        let mut neg_c0 = [0u8; 12];
        neg_c0[0] = 0xc0; // bit 7 = base-256, bit 6 = negative sign
        assert!(parse_octal_or_base256(&neg_c0).is_err());

        let mut ok_pos = [0u8; 12];
        ok_pos[0] = 0x80;
        ok_pos[11] = 42;
        assert_eq!(parse_octal_or_base256(&ok_pos).unwrap(), 42);
    }

    #[test]
    fn rejects_malformed_pax_and_treats_v7_trailing_slash_as_non_file() {
        assert!(parse_pax_records(b"+7 a=1\n").is_err());
        assert!(parse_pax_records(b"11 size=+5\n").is_err());
        assert!(parse_pax_records(b"6 a=1X").is_err());

        let v7_dir = TarEntryHeader {
            path: "dir/".to_string(),
            size: 0,
            typeflag: b'0',
        };
        assert!(!v7_dir.is_file());
    }
}
