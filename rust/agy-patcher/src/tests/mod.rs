mod cli_pipeline_tests;
mod engine_tests;
mod groups_tests;
mod syscalls_tests;

/// Shared little-endian packing helpers for test ELF construction.
pub(crate) fn put_u16(buf: &mut [u8], off: usize, v: u16) {
    buf[off..off + 2].copy_from_slice(&v.to_le_bytes());
}

pub(crate) fn put_u32(buf: &mut [u8], off: usize, v: u32) {
    buf[off..off + 4].copy_from_slice(&v.to_le_bytes());
}

pub(crate) fn put_i32(buf: &mut [u8], off: usize, v: i32) {
    buf[off..off + 4].copy_from_slice(&v.to_le_bytes());
}

pub(crate) fn put_u64(buf: &mut [u8], off: usize, v: u64) {
    buf[off..off + 8].copy_from_slice(&v.to_le_bytes());
}

pub(crate) fn put_i64(buf: &mut [u8], off: usize, v: i64) {
    buf[off..off + 8].copy_from_slice(&v.to_le_bytes());
}

pub(crate) fn get_u32(buf: &[u8], off: usize) -> u32 {
    u32::from_le_bytes([buf[off], buf[off + 1], buf[off + 2], buf[off + 3]])
}

pub(crate) fn find_bytes(haystack: &[u8], needle: &[u8]) -> usize {
    haystack
        .windows(needle.len())
        .position(|w| w == needle)
        .expect("needle in shstr")
}

/// Write a 72-byte Go 1.20 `pcHeader` (`0xFFFFFFF1`, `min_lc=4`, `ptr_size=8`).
pub(crate) fn put_pcheader(
    buf: &mut [u8],
    off: usize,
    nfunc: u64,
    nfiles: u64,
    text_start: u64,
    funcname_off: u64,
    pcln_off: u64,
) {
    put_u32(buf, off, 0xFFFF_FFF1);
    buf[off + 4] = 0;
    buf[off + 5] = 0;
    buf[off + 6] = 4; // min_lc
    buf[off + 7] = 8; // ptr_size
    put_u64(buf, off + 8, nfunc);
    put_u64(buf, off + 16, nfiles);
    put_u64(buf, off + 24, text_start);
    put_u64(buf, off + 32, funcname_off);
    put_u64(buf, off + 40, 0);
    put_u64(buf, off + 48, 0);
    put_u64(buf, off + 56, 0);
    put_u64(buf, off + 64, pcln_off);
}

pub(crate) fn put_rela(buf: &mut [u8], off: usize, r_offset: u64, r_info: u64, r_addend: i64) {
    put_u64(buf, off, r_offset);
    put_u64(buf, off + 8, r_info);
    put_i64(buf, off + 16, r_addend);
}

#[allow(clippy::too_many_arguments)]
pub(crate) fn put_shdr(
    buf: &mut [u8],
    off: usize,
    name: u32,
    sh_type: u32,
    flags: u64,
    addr: u64,
    sh_offset: u64,
    size: u64,
) {
    put_u32(buf, off, name);
    put_u32(buf, off + 4, sh_type);
    put_u64(buf, off + 8, flags);
    put_u64(buf, off + 16, addr);
    put_u64(buf, off + 24, sh_offset);
    put_u64(buf, off + 32, size);
}
