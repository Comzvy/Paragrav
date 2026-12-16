pub mod checksum_checker;
pub mod elf_arch;
pub mod elf_compat;
pub mod elf_header;
pub mod verify_pipeline;

use std::fs::File;
use std::io::{self, Read};
use std::path::Path;

pub(crate) fn read_prefix(file_path: &Path, buf: &mut [u8]) -> io::Result<usize> {
    let mut f = File::open(file_path)?;
    let mut n = 0usize;
    while n < buf.len() {
        match f.read(&mut buf[n..]) {
            Ok(0) => break,
            Ok(k) => n += k,
            Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
            Err(e) => return Err(e),
        }
    }
    Ok(n)
}
