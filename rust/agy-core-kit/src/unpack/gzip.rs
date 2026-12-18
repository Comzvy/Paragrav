//! Pure-Rust streaming RFC 1951 DEFLATE and RFC 1952 gzip decoder.
//!
//! Uses a fixed 32 KiB heap sliding window and 8 KiB input buffer (~44 KiB total RAM),
//! supporting arbitrarily large streams (such as the 251 MB `language_server` archive)
//! as well as multi-member gzip files and all optional RFC 1952 header fields.

use std::io::{self, Read};
use std::sync::OnceLock;

const WINDOW_SIZE: usize = 32_768;
const WINDOW_MASK: usize = WINDOW_SIZE - 1;
const INPUT_BUF_SIZE: usize = 8_192;
const MAX_HEADER_STR_BYTES: usize = 64 * 1024;

const MAX_BITS: usize = 15;
const FAST_BITS: usize = 9;
const FAST_SIZE: usize = 1 << FAST_BITS;
const FAST_MASK: u64 = (FAST_SIZE as u64) - 1;
const MAX_SYMS: usize = 288;

const LEN_BASE: [u16; 29] = [
    3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131,
    163, 195, 227, 258,
];

const LEN_EXTRA: [u8; 29] = [
    0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0,
];

const DIST_BASE: [u16; 30] = [
    1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385, 513, 769, 1025, 1537,
    2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577,
];

const DIST_EXTRA: [u8; 30] = [
    0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13,
    13,
];

const CL_ORDER: [usize; 19] = [
    16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15,
];

const GZIP_ID1: u8 = 0x1f;
const GZIP_ID2: u8 = 0x8b;
const GZIP_METHOD_DEFLATE: u8 = 8;
const GZIP_FHCRC: u8 = 0x02;
const GZIP_FEXTRA: u8 = 0x04;
const GZIP_FNAME: u8 = 0x08;
const GZIP_FCOMMENT: u8 = 0x10;
const GZIP_FRESERVED: u8 = 0xe0;

const fn make_crc32_table() -> [u32; 256] {
    let mut table = [0u32; 256];
    let mut i = 0usize;
    while i < 256 {
        let mut c = i as u32;
        let mut k = 0;
        while k < 8 {
            if (c & 1) != 0 {
                c = 0xedb8_8320 ^ (c >> 1);
            } else {
                c >>= 1;
            }
            k += 1;
        }
        table[i] = c;
        i += 1;
    }
    table
}

/// Precomputed IEEE 802.3 CRC-32 lookup table (polynomial `0xEDB88320`).
pub const CRC32_TABLE: [u32; 256] = make_crc32_table();

/// Streaming IEEE 802.3 CRC-32 checksum calculator (used by RFC 1952 gzip).
#[derive(Clone, Copy, Debug)]
pub struct Crc32 {
    state: u32,
}

impl Default for Crc32 {
    fn default() -> Self {
        Self::new()
    }
}

impl Crc32 {
    pub fn new() -> Self {
        Self { state: 0xffff_ffff }
    }

    #[inline]
    pub fn update_byte(&mut self, b: u8) {
        let idx = ((self.state ^ (b as u32)) & 0xff) as usize;
        self.state = CRC32_TABLE[idx] ^ (self.state >> 8);
    }

    pub fn update(&mut self, data: &[u8]) {
        let mut crc = self.state;
        for &b in data {
            let idx = ((crc ^ (b as u32)) & 0xff) as usize;
            crc = CRC32_TABLE[idx] ^ (crc >> 8);
        }
        self.state = crc;
    }

    #[inline]
    pub fn finalize(&self) -> u32 {
        self.state ^ 0xffff_ffff
    }
}

/// Computes the IEEE CRC-32 of a byte slice.
pub fn crc32_bytes(data: &[u8]) -> u32 {
    let mut crc = Crc32::new();
    crc.update(data);
    crc.finalize()
}

#[inline]
fn invalid_data(msg: &'static str) -> io::Error {
    io::Error::new(io::ErrorKind::InvalidData, msg)
}

#[inline]
fn unexpected_eof(msg: &'static str) -> io::Error {
    io::Error::new(io::ErrorKind::UnexpectedEof, msg)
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

/// Buffered LSB-first bit reader with lossless byte-aligned handoff for
/// DEFLATE stored blocks, gzip trailers, and concatenated gzip members.
struct BitReader<R: Read> {
    inner: R,
    buf: Vec<u8>,
    pos: usize,
    len: usize,
    bit_buf: u64,
    bit_count: u32,
}

impl<R: Read> BitReader<R> {
    fn new(inner: R) -> Self {
        Self {
            inner,
            buf: vec![0u8; INPUT_BUF_SIZE],
            pos: 0,
            len: 0,
            bit_buf: 0,
            bit_count: 0,
        }
    }

    /// Ensures at least `min_bits` (<= 56) are loaded in `bit_buf`, unless EOF is reached.
    #[inline]
    fn fill_bits(&mut self, min_bits: u32) -> io::Result<()> {
        debug_assert!(min_bits <= 56);
        while self.bit_count < min_bits {
            if self.pos == self.len {
                self.len = read_retry(&mut self.inner, &mut self.buf)?;
                self.pos = 0;
                if self.len == 0 {
                    break;
                }
            }
            let b = self.buf[self.pos] as u64;
            self.pos += 1;
            self.bit_buf |= b << self.bit_count;
            self.bit_count += 8;
        }
        Ok(())
    }

    #[inline]
    fn consume(&mut self, n: u32) {
        self.bit_buf >>= n;
        self.bit_count -= n;
    }

    #[inline]
    fn read_bits(&mut self, n: u32) -> io::Result<u32> {
        if n == 0 {
            return Ok(0);
        }
        self.fill_bits(n)?;
        if self.bit_count < n {
            return Err(unexpected_eof("unexpected EOF reading DEFLATE bits"));
        }
        let mask = (1u64 << n) - 1;
        let val = (self.bit_buf & mask) as u32;
        self.consume(n);
        Ok(val)
    }

    /// Discards 0..7 unused bits to reach the next byte boundary while preserving
    /// any whole bytes already prefetched into `bit_buf`.
    #[inline]
    fn align_to_byte(&mut self) {
        let rem = self.bit_count & 7;
        if rem != 0 {
            self.consume(rem);
        }
    }

    /// Reads one byte at a byte-aligned boundary; returns `Ok(None)` only at clean EOF.
    fn read_byte_aligned(&mut self) -> io::Result<Option<u8>> {
        debug_assert_eq!(self.bit_count & 7, 0);
        if self.bit_count >= 8 {
            let b = (self.bit_buf & 0xff) as u8;
            self.consume(8);
            return Ok(Some(b));
        }
        if self.pos == self.len {
            self.len = read_retry(&mut self.inner, &mut self.buf)?;
            self.pos = 0;
            if self.len == 0 {
                return Ok(None);
            }
        }
        let b = self.buf[self.pos];
        self.pos += 1;
        Ok(Some(b))
    }

    fn read_byte_required(&mut self) -> io::Result<u8> {
        self.read_byte_aligned()?
            .ok_or_else(|| unexpected_eof("unexpected EOF reading byte"))
    }

    /// Reads at least 1 byte (0 only on EOF) at a byte-aligned boundary.
    fn read_aligned_some(&mut self, dst: &mut [u8]) -> io::Result<usize> {
        debug_assert_eq!(self.bit_count & 7, 0);
        if dst.is_empty() {
            return Ok(0);
        }
        let mut written = 0usize;
        while written < dst.len() && self.bit_count >= 8 {
            dst[written] = (self.bit_buf & 0xff) as u8;
            self.consume(8);
            written += 1;
        }
        if written > 0 {
            return Ok(written);
        }
        if self.pos < self.len {
            let take = (self.len - self.pos).min(dst.len());
            dst[..take].copy_from_slice(&self.buf[self.pos..self.pos + take]);
            self.pos += take;
            return Ok(take);
        }
        if dst.len() >= self.buf.len() {
            read_retry(&mut self.inner, dst)
        } else {
            self.len = read_retry(&mut self.inner, &mut self.buf)?;
            self.pos = 0;
            let take = self.len.min(dst.len());
            dst[..take].copy_from_slice(&self.buf[..take]);
            self.pos = take;
            Ok(take)
        }
    }

    fn read_exact_aligned(&mut self, mut dst: &mut [u8]) -> io::Result<()> {
        while !dst.is_empty() {
            let n = self.read_aligned_some(dst)?;
            if n == 0 {
                return Err(unexpected_eof("unexpected EOF reading aligned bytes"));
            }
            dst = &mut dst[n..];
        }
        Ok(())
    }
}

#[inline]
fn reverse_bits(mut code: u32, len: usize) -> u32 {
    let mut rev = 0u32;
    for _ in 0..len {
        rev = (rev << 1) | (code & 1);
        code >>= 1;
    }
    rev
}

/// Canonical RFC 1951 Huffman decoder with 9-bit direct lookup table
/// and canonical fallback for 10..=15-bit codes (zero heap allocations).
struct HuffmanTable {
    fast: [u16; FAST_SIZE],
    counts: [u16; MAX_BITS + 1],
    offsets: [u16; MAX_BITS + 1],
    first_code: [u32; MAX_BITS + 1],
    symbols: [u16; MAX_SYMS],
    max_len: u8,
}

impl HuffmanTable {
    fn empty() -> Self {
        Self {
            fast: [0u16; FAST_SIZE],
            counts: [0u16; MAX_BITS + 1],
            offsets: [0u16; MAX_BITS + 1],
            first_code: [0u32; MAX_BITS + 1],
            symbols: [0u16; MAX_SYMS],
            max_len: 0,
        }
    }

    fn build(lengths: &[u8], allow_empty: bool) -> io::Result<Self> {
        if lengths.len() > MAX_SYMS {
            return Err(invalid_data("DEFLATE Huffman alphabet exceeds maximum size"));
        }

        let mut bl_count = [0u16; MAX_BITS + 1];
        let mut max_len = 0usize;
        for &len in lengths {
            if len as usize > MAX_BITS {
                return Err(invalid_data("DEFLATE Huffman code length exceeds 15 bits"));
            }
            if len > 0 {
                bl_count[len as usize] += 1;
                if (len as usize) > max_len {
                    max_len = len as usize;
                }
            }
        }

        if max_len == 0 {
            if allow_empty {
                return Ok(Self::empty());
            }
            return Err(invalid_data("empty DEFLATE Huffman tree"));
        }

        // Verify tree is neither oversubscribed nor invalidly incomplete.
        let mut left: i32 = 1;
        for &cnt in &bl_count[1..=max_len] {
            left <<= 1;
            left -= cnt as i32;
            if left < 0 {
                return Err(invalid_data("oversubscribed DEFLATE Huffman tree"));
            }
        }
        if left > 0 {
            let is_single_len1 = max_len == 1 && bl_count[1] == 1;
            if !is_single_len1 {
                return Err(invalid_data("incomplete DEFLATE Huffman tree"));
            }
        }

        let mut code: u32 = 0;
        let mut next_code = [0u32; MAX_BITS + 1];
        let mut first_code = [0u32; MAX_BITS + 1];
        let mut offsets = [0u16; MAX_BITS + 1];
        let mut off: u16 = 0;
        for bits in 1..=MAX_BITS {
            code = (code + bl_count[bits - 1] as u32) << 1;
            next_code[bits] = code;
            first_code[bits] = code;
            offsets[bits] = off;
            off += bl_count[bits];
        }

        let mut next_off = offsets;
        let mut symbols = [0u16; MAX_SYMS];
        let mut fast = [0u16; FAST_SIZE];

        for (sym, &len) in lengths.iter().enumerate() {
            if len == 0 {
                continue;
            }
            let l = len as usize;
            let c = next_code[l];
            next_code[l] += 1;

            let idx = next_off[l] as usize;
            next_off[l] += 1;
            symbols[idx] = sym as u16;

            if l <= FAST_BITS {
                let rev = reverse_bits(c, l) as usize;
                let entry = ((l as u16) << 12) | (sym as u16);
                let step = 1usize << l;
                let mut slot = rev;
                while slot < FAST_SIZE {
                    fast[slot] = entry;
                    slot += step;
                }
            }
        }

        Ok(Self {
            fast,
            counts: bl_count,
            offsets,
            first_code,
            symbols,
            max_len: max_len as u8,
        })
    }

    fn fixed_litlen() -> io::Result<&'static Self> {
        static FIXED_LITLEN: OnceLock<Option<HuffmanTable>> = OnceLock::new();
        FIXED_LITLEN
            .get_or_init(|| {
                let mut lengths = [0u8; 288];
                lengths[0..=143].fill(8);
                lengths[144..=255].fill(9);
                lengths[256..=279].fill(7);
                lengths[280..=287].fill(8);
                Self::build(&lengths, false).ok()
            })
            .as_ref()
            .ok_or_else(|| invalid_data("failed to build RFC 1951 fixed lit/len table"))
    }

    fn fixed_dist() -> io::Result<&'static Self> {
        static FIXED_DIST: OnceLock<Option<HuffmanTable>> = OnceLock::new();
        FIXED_DIST
            .get_or_init(|| {
                let lengths = [5u8; 32];
                Self::build(&lengths, false).ok()
            })
            .as_ref()
            .ok_or_else(|| invalid_data("failed to build RFC 1951 fixed distance table"))
    }

    #[inline]
    fn decode<R: Read>(&self, br: &mut BitReader<R>) -> io::Result<u16> {
        if self.max_len == 0 {
            return Err(invalid_data("attempted decode with empty Huffman table"));
        }
        br.fill_bits(self.max_len as u32)?;
        if br.bit_count == 0 {
            return Err(unexpected_eof("unexpected EOF during Huffman decode"));
        }

        let peek_fast = (br.bit_buf & FAST_MASK) as usize;
        let entry = self.fast[peek_fast];
        if entry != 0 {
            let len = (entry >> 12) as u32;
            if len <= br.bit_count {
                br.consume(len);
                return Ok(entry & 0x0fff);
            }
            return Err(unexpected_eof("truncated DEFLATE Huffman code"));
        }

        // Canonical decode path for codes longer than FAST_BITS (or unassigned codes).
        let avail = br.bit_count.min(self.max_len as u32) as usize;
        let mut code: u32 = 0;
        let mut raw = br.bit_buf;
        for bits in 1..=avail {
            code = (code << 1) | ((raw & 1) as u32);
            raw >>= 1;
            let count = self.counts[bits] as u32;
            if count > 0 {
                let first = self.first_code[bits];
                if code >= first && (code - first) < count {
                    let idx = (self.offsets[bits] as usize) + ((code - first) as usize);
                    let sym = self.symbols[idx];
                    br.consume(bits as u32);
                    return Ok(sym);
                }
            }
        }

        if br.bit_count < self.max_len as u32 {
            Err(unexpected_eof("truncated DEFLATE Huffman code"))
        } else {
            Err(invalid_data("invalid DEFLATE Huffman code"))
        }
    }
}

#[derive(Clone, Copy, Debug)]
enum InflateState {
    BlockHeader,
    Stored { remaining: usize },
    Huffman,
    MatchCopy { dist: usize, remaining: usize },
    Finished,
}

enum TableSlot {
    Dynamic(Box<HuffmanTable>),
    Fixed(&'static HuffmanTable),
}

impl TableSlot {
    #[inline]
    fn as_table(&self) -> &HuffmanTable {
        match self {
            TableSlot::Dynamic(t) => t,
            TableSlot::Fixed(t) => t,
        }
    }
}

/// Pure-Rust streaming RFC 1951 raw DEFLATE decoder implementing `std::io::Read`.
pub struct InflateReader<R: Read> {
    br: BitReader<R>,
    state: InflateState,
    in_final_block: bool,
    window: Vec<u8>,
    win_pos: usize,
    win_filled: usize,
    litlen: TableSlot,
    dist: TableSlot,
}

impl<R: Read> InflateReader<R> {
    pub fn new(inner: R) -> Self {
        Self {
            br: BitReader::new(inner),
            state: InflateState::BlockHeader,
            in_final_block: false,
            window: vec![0u8; WINDOW_SIZE],
            win_pos: 0,
            win_filled: 0,
            litlen: TableSlot::Dynamic(Box::new(HuffmanTable::empty())),
            dist: TableSlot::Dynamic(Box::new(HuffmanTable::empty())),
        }
    }

    fn reset_for_next_stream(&mut self) {
        self.state = InflateState::BlockHeader;
        self.in_final_block = false;
        self.win_pos = 0;
        self.win_filled = 0;
    }

    fn push_window_slice(&mut self, data: &[u8]) {
        if data.is_empty() {
            return;
        }
        if data.len() >= WINDOW_SIZE {
            let tail = &data[data.len() - WINDOW_SIZE..];
            self.window[..WINDOW_SIZE].copy_from_slice(tail);
            self.win_pos = 0;
            self.win_filled = WINDOW_SIZE;
            return;
        }
        let first = (WINDOW_SIZE - self.win_pos).min(data.len());
        self.window[self.win_pos..self.win_pos + first].copy_from_slice(&data[..first]);
        let rem = data.len() - first;
        if rem > 0 {
            self.window[..rem].copy_from_slice(&data[first..]);
            self.win_pos = rem;
        } else {
            self.win_pos = (self.win_pos + first) & WINDOW_MASK;
        }
        self.win_filled = (self.win_filled + data.len()).min(WINDOW_SIZE);
    }

    fn read_dynamic_tables(&mut self) -> io::Result<()> {
        let hlit = (self.br.read_bits(5)? as usize) + 257;
        let hdist = (self.br.read_bits(5)? as usize) + 1;
        let hclen = (self.br.read_bits(4)? as usize) + 4;

        if hlit > 286 {
            return Err(invalid_data("DEFLATE dynamic HLIT exceeds 286"));
        }
        if hdist > 32 {
            return Err(invalid_data("DEFLATE dynamic HDIST exceeds 32"));
        }

        let mut cl_lengths = [0u8; 19];
        for &slot in CL_ORDER.iter().take(hclen) {
            cl_lengths[slot] = self.br.read_bits(3)? as u8;
        }
        let cl_table = HuffmanTable::build(&cl_lengths, false)?;

        let total = hlit + hdist;
        let mut all_lengths = [0u8; 286 + 32];
        let mut i = 0usize;
        while i < total {
            let sym = cl_table.decode(&mut self.br)?;
            match sym {
                0..=15 => {
                    all_lengths[i] = sym as u8;
                    i += 1;
                }
                16 => {
                    if i == 0 {
                        return Err(invalid_data("DEFLATE repeat code 16 at start of lengths"));
                    }
                    let prev = all_lengths[i - 1];
                    let repeat = (self.br.read_bits(2)? as usize) + 3;
                    if i + repeat > total {
                        return Err(invalid_data("DEFLATE code length repeat 16 overflow"));
                    }
                    for slot in &mut all_lengths[i..i + repeat] {
                        *slot = prev;
                    }
                    i += repeat;
                }
                17 => {
                    let repeat = (self.br.read_bits(3)? as usize) + 3;
                    if i + repeat > total {
                        return Err(invalid_data("DEFLATE zero repeat 17 overflow"));
                    }
                    i += repeat;
                }
                18 => {
                    let repeat = (self.br.read_bits(7)? as usize) + 11;
                    if i + repeat > total {
                        return Err(invalid_data("DEFLATE zero repeat 18 overflow"));
                    }
                    i += repeat;
                }
                _ => return Err(invalid_data("invalid DEFLATE code-length symbol")),
            }
        }

        if all_lengths[256] == 0 {
            return Err(invalid_data(
                "DEFLATE dynamic Huffman table missing end-of-block symbol 256",
            ));
        }

        self.litlen = TableSlot::Dynamic(Box::new(HuffmanTable::build(&all_lengths[..hlit], false)?));
        self.dist = TableSlot::Dynamic(Box::new(HuffmanTable::build(&all_lengths[hlit..total], true)?));
        Ok(())
    }
}

impl<R: Read> Read for InflateReader<R> {
    fn read(&mut self, out: &mut [u8]) -> io::Result<usize> {
        if out.is_empty() {
            return Ok(0);
        }

        let mut written = 0usize;
        while written < out.len() {
            match self.state {
                InflateState::Finished => break,

                InflateState::BlockHeader => {
                    let bfinal = self.br.read_bits(1)? != 0;
                    let btype = self.br.read_bits(2)?;
                    self.in_final_block = bfinal;
                    match btype {
                        0 => {
                            self.br.align_to_byte();
                            let mut hdr = [0u8; 4];
                            self.br.read_exact_aligned(&mut hdr)?;
                            let len = u16::from_le_bytes([hdr[0], hdr[1]]);
                            let nlen = u16::from_le_bytes([hdr[2], hdr[3]]);
                            if len != !nlen {
                                return Err(invalid_data("DEFLATE stored block LEN/NLEN mismatch"));
                            }
                            if len == 0 {
                                self.state = if self.in_final_block {
                                    InflateState::Finished
                                } else {
                                    InflateState::BlockHeader
                                };
                            } else {
                                self.state = InflateState::Stored {
                                    remaining: len as usize,
                                };
                            }
                        }
                        1 => {
                            self.litlen = TableSlot::Fixed(HuffmanTable::fixed_litlen()?);
                            self.dist = TableSlot::Fixed(HuffmanTable::fixed_dist()?);
                            self.state = InflateState::Huffman;
                        }
                        2 => {
                            self.read_dynamic_tables()?;
                            self.state = InflateState::Huffman;
                        }
                        _ => {
                            return Err(invalid_data("reserved DEFLATE block type 3"));
                        }
                    }
                }

                InflateState::Stored { remaining } => {
                    let take = remaining.min(out.len() - written);
                    let n = self.br.read_aligned_some(&mut out[written..written + take])?;
                    if n == 0 {
                        return Err(unexpected_eof("unexpected EOF in DEFLATE stored block"));
                    }
                    self.push_window_slice(&out[written..written + n]);
                    written += n;
                    let left = remaining - n;
                    if left == 0 {
                        self.state = if self.in_final_block {
                            InflateState::Finished
                        } else {
                            InflateState::BlockHeader
                        };
                    } else {
                        self.state = InflateState::Stored { remaining: left };
                    }
                }

                InflateState::MatchCopy { dist, remaining } => {
                    let take = remaining.min(out.len() - written);
                    for _ in 0..take {
                        let src_idx = (self.win_pos + WINDOW_SIZE - dist) & WINDOW_MASK;
                        let b = self.window[src_idx];
                        self.window[self.win_pos] = b;
                        self.win_pos = (self.win_pos + 1) & WINDOW_MASK;
                        out[written] = b;
                        written += 1;
                    }
                    self.win_filled = (self.win_filled + take).min(WINDOW_SIZE);
                    let left = remaining - take;
                    if left == 0 {
                        self.state = InflateState::Huffman;
                    } else {
                        self.state = InflateState::MatchCopy {
                            dist,
                            remaining: left,
                        };
                    }
                }

                InflateState::Huffman => {
                    let sym = self.litlen.as_table().decode(&mut self.br)?;
                    match sym {
                        0..=255 => {
                            let b = sym as u8;
                            self.window[self.win_pos] = b;
                            self.win_pos = (self.win_pos + 1) & WINDOW_MASK;
                            if self.win_filled < WINDOW_SIZE {
                                self.win_filled += 1;
                            }
                            out[written] = b;
                            written += 1;
                        }
                        256 => {
                            self.state = if self.in_final_block {
                                InflateState::Finished
                            } else {
                                InflateState::BlockHeader
                            };
                        }
                        257..=285 => {
                            let l_idx = (sym - 257) as usize;
                            let l_extra_bits = LEN_EXTRA[l_idx];
                            let l_extra = if l_extra_bits > 0 {
                                self.br.read_bits(l_extra_bits as u32)? as usize
                            } else {
                                0
                            };
                            let length = (LEN_BASE[l_idx] as usize) + l_extra;

                            let dist_sym = self.dist.as_table().decode(&mut self.br)?;
                            if dist_sym >= 30 {
                                return Err(invalid_data("invalid DEFLATE distance symbol"));
                            }
                            let d_idx = dist_sym as usize;
                            let d_extra_bits = DIST_EXTRA[d_idx];
                            let d_extra = if d_extra_bits > 0 {
                                self.br.read_bits(d_extra_bits as u32)? as usize
                            } else {
                                0
                            };
                            let dist = (DIST_BASE[d_idx] as usize) + d_extra;
                            if dist == 0 || dist > self.win_filled {
                                return Err(invalid_data(
                                    "DEFLATE back-reference distance exceeds sliding window",
                                ));
                            }
                            self.state = InflateState::MatchCopy {
                                dist,
                                remaining: length,
                            };
                        }
                        _ => {
                            return Err(invalid_data("invalid DEFLATE literal/length symbol"));
                        }
                    }
                }
            }
        }

        Ok(written)
    }
}

#[derive(Clone, Copy, Debug)]
enum GzipState {
    ReadHeader { first_member: bool },
    Decompressing,
    Eof,
}

/// Pure-Rust streaming RFC 1952 gzip decoder supporting multi-member streams,
/// optional header flags (`FEXTRA`, `FNAME`, `FCOMMENT`, `FHCRC`), and strict
/// CRC-32 + ISIZE trailer validation.
pub struct GzipDecoder<R: Read> {
    inflater: InflateReader<R>,
    state: GzipState,
    member_crc: Crc32,
    member_isize: u32,
}

impl<R: Read> GzipDecoder<R> {
    pub fn new(inner: R) -> Self {
        Self {
            inflater: InflateReader::new(inner),
            state: GzipState::ReadHeader { first_member: true },
            member_crc: Crc32::new(),
            member_isize: 0,
        }
    }

    /// Reads the next RFC 1952 member header. Returns `Ok(true)` if a new member
    /// starts, or `Ok(false)` on clean EOF after at least one completed member.
    fn parse_member_header(&mut self, first_member: bool) -> io::Result<bool> {
        let br = &mut self.inflater.br;
        br.align_to_byte();

        let id1 = match br.read_byte_aligned()? {
            Some(b) => b,
            None => {
                if first_member {
                    return Err(unexpected_eof("empty gzip stream"));
                }
                return Ok(false);
            }
        };
        let id2 = br.read_byte_required()?;
        if id1 != GZIP_ID1 || id2 != GZIP_ID2 {
            return Err(invalid_data("invalid gzip magic header"));
        }

        let mut rest = [0u8; 8];
        br.read_exact_aligned(&mut rest)?;
        let cm = rest[0];
        let flg = rest[1];

        if cm != GZIP_METHOD_DEFLATE {
            return Err(invalid_data("unsupported gzip compression method (expected 8)"));
        }
        if (flg & GZIP_FRESERVED) != 0 {
            return Err(invalid_data("reserved gzip header flags are set"));
        }

        let check_hcrc = (flg & GZIP_FHCRC) != 0;
        let mut hcrc = Crc32::new();
        if check_hcrc {
            hcrc.update(&[id1, id2]);
            hcrc.update(&rest);
        }

        // 1. Optional FEXTRA
        if (flg & GZIP_FEXTRA) != 0 {
            let mut xlen_bytes = [0u8; 2];
            br.read_exact_aligned(&mut xlen_bytes)?;
            if check_hcrc {
                hcrc.update(&xlen_bytes);
            }
            let mut remaining = u16::from_le_bytes(xlen_bytes) as usize;
            let mut scratch = [0u8; 256];
            while remaining > 0 {
                let take = remaining.min(scratch.len());
                br.read_exact_aligned(&mut scratch[..take])?;
                if check_hcrc {
                    hcrc.update(&scratch[..take]);
                }
                remaining -= take;
            }
        }

        // 2. Optional FNAME (zero-terminated, bounded)
        if (flg & GZIP_FNAME) != 0 {
            let mut count = 0usize;
            loop {
                let b = br.read_byte_required()?;
                if check_hcrc {
                    hcrc.update_byte(b);
                }
                if b == 0 {
                    break;
                }
                count += 1;
                if count > MAX_HEADER_STR_BYTES {
                    return Err(invalid_data("gzip FNAME header exceeds safety cap"));
                }
            }
        }

        // 3. Optional FCOMMENT (zero-terminated, bounded)
        if (flg & GZIP_FCOMMENT) != 0 {
            let mut count = 0usize;
            loop {
                let b = br.read_byte_required()?;
                if check_hcrc {
                    hcrc.update_byte(b);
                }
                if b == 0 {
                    break;
                }
                count += 1;
                if count > MAX_HEADER_STR_BYTES {
                    return Err(invalid_data("gzip FCOMMENT header exceeds safety cap"));
                }
            }
        }

        // 4. Optional FHCRC (low 16 bits of CRC32 over all preceding header bytes)
        if check_hcrc {
            let mut crc16_bytes = [0u8; 2];
            br.read_exact_aligned(&mut crc16_bytes)?;
            let expected_crc16 = u16::from_le_bytes(crc16_bytes);
            let actual_crc16 = (hcrc.finalize() & 0xffff) as u16;
            if actual_crc16 != expected_crc16 {
                return Err(invalid_data("gzip header CRC16 mismatch"));
            }
        }

        self.inflater.reset_for_next_stream();
        self.member_crc = Crc32::new();
        self.member_isize = 0;
        Ok(true)
    }

    fn verify_member_trailer(&mut self) -> io::Result<()> {
        self.inflater.br.align_to_byte();
        let mut trailer = [0u8; 8];
        self.inflater.br.read_exact_aligned(&mut trailer)?;
        let expected_crc = u32::from_le_bytes([trailer[0], trailer[1], trailer[2], trailer[3]]);
        let expected_isize = u32::from_le_bytes([trailer[4], trailer[5], trailer[6], trailer[7]]);

        let actual_crc = self.member_crc.finalize();
        if actual_crc != expected_crc {
            return Err(invalid_data("gzip trailer CRC32 mismatch"));
        }
        if self.member_isize != expected_isize {
            return Err(invalid_data("gzip trailer ISIZE mismatch"));
        }
        Ok(())
    }
}

impl<R: Read> Read for GzipDecoder<R> {
    fn read(&mut self, out: &mut [u8]) -> io::Result<usize> {
        if out.is_empty() {
            return Ok(0);
        }

        loop {
            match self.state {
                GzipState::Eof => return Ok(0),
                GzipState::ReadHeader { first_member } => {
                    if self.parse_member_header(first_member)? {
                        self.state = GzipState::Decompressing;
                    } else {
                        self.state = GzipState::Eof;
                        return Ok(0);
                    }
                }
                GzipState::Decompressing => {
                    let n = self.inflater.read(out)?;
                    if n > 0 {
                        self.member_crc.update(&out[..n]);
                        self.member_isize = self.member_isize.wrapping_add(n as u32);
                        return Ok(n);
                    }
                    // Member DEFLATE stream ended: validate CRC-32 and ISIZE, then look for next member.
                    self.verify_member_trailer()?;
                    self.state = GzipState::ReadHeader {
                        first_member: false,
                    };
                }
            }
        }
    }
}

/// Convenience helper: decompresses a complete in-memory gzip stream.
pub fn gunzip_bytes(compressed: &[u8]) -> io::Result<Vec<u8>> {
    let mut dec = GzipDecoder::new(compressed);
    let mut out = Vec::new();
    dec.read_to_end(&mut out)?;
    Ok(out)
}

/// Pure-Rust stored-block (BTYPE=0) gzip compressor for tests and diagnostics.
#[cfg(test)]
pub(crate) fn gzip_compress_stored(data: &[u8]) -> Vec<u8> {
    let mut out = Vec::with_capacity(data.len() + 32);
    // RFC 1952 fixed header: ID1, ID2, CM=8, FLG=0, MTIME=0, XFL=0, OS=255
    out.extend_from_slice(&[0x1f, 0x8b, 0x08, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xff]);

    if data.is_empty() {
        // Single final empty stored block: BFINAL=1, BTYPE=00 => 0x01, LEN=0, NLEN=0xffff
        out.extend_from_slice(&[0x01, 0x00, 0x00, 0xff, 0xff]);
    } else {
        let mut offset = 0usize;
        while offset < data.len() {
            let chunk_len = (data.len() - offset).min(65_535);
            let is_final = offset + chunk_len == data.len();
            out.push(if is_final { 0x01 } else { 0x00 });
            let len16 = chunk_len as u16;
            out.extend_from_slice(&len16.to_le_bytes());
            out.extend_from_slice(&(!len16).to_le_bytes());
            out.extend_from_slice(&data[offset..offset + chunk_len]);
            offset += chunk_len;
        }
    }

    let crc = crc32_bytes(data);
    let isize_val = (data.len() as u64 & 0xffff_ffff) as u32;
    out.extend_from_slice(&crc.to_le_bytes());
    out.extend_from_slice(&isize_val.to_le_bytes());
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Reader wrapper yielding at most `step` bytes per `read` call to stress-test streaming.
    struct ChunkedReader<'a> {
        data: &'a [u8],
        pos: usize,
        step: usize,
    }

    impl<'a> Read for ChunkedReader<'a> {
        fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
            if self.pos >= self.data.len() {
                return Ok(0);
            }
            let take = (self.data.len() - self.pos).min(self.step).min(buf.len());
            buf[..take].copy_from_slice(&self.data[self.pos..self.pos + take]);
            self.pos += take;
            Ok(take)
        }
    }

    #[test]
    fn crc32_known_ieee_vectors() {
        assert_eq!(crc32_bytes(b""), 0x0000_0000);
        assert_eq!(crc32_bytes(b"123456789"), 0xcbf4_3926);
        let mut streaming = Crc32::new();
        streaming.update(b"1234");
        streaming.update(b"56789");
        assert_eq!(streaming.finalize(), 0xcbf4_3926);
    }

    #[test]
    fn inflate_stored_single_and_multi_block() {
        // Two stored blocks: "Hello, " (BFINAL=0) + "DEFLATE!" (BFINAL=1)
        let mut raw = Vec::new();
        raw.push(0x00); // BFINAL=0, BTYPE=00
        raw.extend_from_slice(&7u16.to_le_bytes());
        raw.extend_from_slice(&(!7u16).to_le_bytes());
        raw.extend_from_slice(b"Hello, ");
        raw.push(0x01); // BFINAL=1, BTYPE=00
        raw.extend_from_slice(&8u16.to_le_bytes());
        raw.extend_from_slice(&(!8u16).to_le_bytes());
        raw.extend_from_slice(b"DEFLATE!");

        let mut inf = InflateReader::new(ChunkedReader {
            data: &raw,
            pos: 0,
            step: 1,
        });
        let mut out = Vec::new();
        inf.read_to_end(&mut out).unwrap();
        assert_eq!(out, b"Hello, DEFLATE!");
    }

    #[test]
    fn inflate_fixed_huffman_with_lz77_and_rle_overlap() {
        // Verified RFC 1951 BTYPE=01 stream for:
        // b"Hello, Paragrav! " + b"A" * 40 + b"Hello, Paragrav! "
        const FIXED_RAW: &[u8] = &[
            0xf3, 0x48, 0xcd, 0xc9, 0xc9, 0xd7, 0x51, 0x08, 0x48, 0x2c, 0x4a, 0x4c, 0x2f, 0x4a,
            0x2c, 0x53, 0x54, 0x70, 0x24, 0x12, 0x78, 0xa0, 0x6b, 0x04, 0x00,
        ];
        let mut expected = Vec::new();
        expected.extend_from_slice(b"Hello, Paragrav! ");
        expected.extend_from_slice(&[b'A'; 40]);
        expected.extend_from_slice(b"Hello, Paragrav! ");

        // Stress test with 1-byte input reads AND 3-byte output buffer reads!
        let mut inf = InflateReader::new(ChunkedReader {
            data: FIXED_RAW,
            pos: 0,
            step: 1,
        });
        let mut out = Vec::new();
        let mut small = [0u8; 3];
        loop {
            let n = inf.read(&mut small).unwrap();
            if n == 0 {
                break;
            }
            out.extend_from_slice(&small[..n]);
        }
        assert_eq!(out, expected);
    }

    #[test]
    fn inflate_dynamic_huffman_literals_and_backrefs() {
        // Verified RFC 1951 BTYPE=10 dynamic Huffman stream (672 bytes payload)
        const DYN_RAW: &[u8] = &[
            0x75, 0xcd, 0xb9, 0x0d, 0xc0, 0x20, 0x10, 0x00, 0xc1, 0x96, 0xee, 0x83, 0x7e, 0xf8,
            0xe9, 0xbf, 0x02, 0x4b, 0x96, 0x09, 0xb0, 0xb4, 0xe9, 0x24, 0x53, 0x4a, 0xad, 0xad,
            0xf5, 0x2e, 0x63, 0xcc, 0xb9, 0xd6, 0xde, 0x52, 0x5e, 0x29, 0x9f, 0xeb, 0x71, 0xbd,
            0xdd, 0x8e, 0xdb, 0xed, 0x7e, 0xdc, 0x6f, 0x8f, 0xe3, 0x71, 0x7b, 0x82, 0x37, 0xc3,
            0x2b, 0xf0, 0x2a, 0xbc, 0x06, 0xaf, 0xc3, 0x1b, 0xf0, 0x26, 0x78, 0x33, 0xbc, 0x02,
            0xaf, 0xc2, 0x6b, 0xf0, 0x3a, 0xbc, 0x01, 0x6f, 0x82, 0x37, 0xc3, 0x2b, 0xf0, 0x2a,
            0xbc, 0x06, 0xaf, 0xc3, 0x1b, 0xf0, 0x26, 0x78, 0xf3, 0xef, 0x7d, 0x00,
        ];
        let mut expected = Vec::new();
        for i in 0..28 {
            expected.extend_from_slice(
                format!("aabbccdd{}eeffgghh{}aabbcc", i % 7, i % 5).as_bytes(),
            );
        }

        let mut inf = InflateReader::new(DYN_RAW);
        let mut out = Vec::new();
        inf.read_to_end(&mut out).unwrap();
        assert_eq!(out, expected);
    }

    #[test]
    fn inflate_dynamic_huffman_deep_codes_over_9_bits() {
        // Verified RFC 1951 BTYPE=10 Z_HUFFMAN_ONLY stream exercising >9-bit canonical codes
        const DYN_DEEP: &[u8] = &[
            0x05, 0xc1, 0x05, 0x52, 0x18, 0x00, 0x00, 0xc0, 0x30, 0xdc, 0x1d, 0x86, 0xbb, 0xcb,
            0x70, 0xf7, 0x6b, 0xfb, 0xff, 0x3f, 0x91, 0x60, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61,
            0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86,
            0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18,
            0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61,
            0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86,
            0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18,
            0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61,
            0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x18, 0x86, 0x61, 0x0c, 0x0c, 0x0e, 0x0d, 0x8f,
            0x8c, 0x8e, 0x8d, 0x4f, 0x4c, 0x4e, 0x4d, 0xcf, 0xcc, 0xce, 0xcd, 0x2f, 0x2c, 0x2e,
            0x2d, 0xaf, 0xfc, 0x5b, 0x5d, 0x5b, 0xdf, 0xd8, 0xdc, 0xda, 0xde, 0xd9, 0xdd, 0xdb,
            0x3f, 0x38, 0x3c, 0x3a, 0x3e, 0x39, 0x3d, 0x3b, 0xbf, 0xb8, 0xbc, 0xfa, 0x7f, 0x7d,
            0x73, 0x7b, 0x77, 0xff, 0xf0, 0xf8, 0xf4, 0xfc, 0xf2, 0xfa, 0xf6, 0xfe, 0xf1, 0xf9,
            0xf5, 0xfd, 0xf3, 0xfb, 0x07,
        ];
        let mut expected: Vec<u8> = (0..400).map(|i| 65 + (i % 3) as u8).collect();
        expected.extend(0u8..64u8);

        let mut inf = InflateReader::new(DYN_DEEP);
        let mut out = Vec::new();
        inf.read_to_end(&mut out).unwrap();
        assert_eq!(out, expected);
    }

    #[test]
    fn gzip_header_all_optional_flags_and_fhcrc() {
        // Real RFC 1952 gzip with FTEXT | FHCRC | FEXTRA | FNAME | FCOMMENT
        const GZ_ALL_FLAGS: &[u8] = &[
            0x1f, 0x8b, 0x08, 0x1f, 0x11, 0x22, 0x33, 0x44, 0x00, 0x03, 0x06, 0x00, 0x41, 0x47,
            0x02, 0x00, 0x4f, 0x4b, 0x74, 0x65, 0x73, 0x74, 0x2e, 0x74, 0x78, 0x74, 0x00, 0x67,
            0x7a, 0x69, 0x70, 0x20, 0x63, 0x6f, 0x6d, 0x6d, 0x65, 0x6e, 0x74, 0x00, 0xcd, 0xf7,
            0xf3, 0x48, 0xcd, 0xc9, 0xc9, 0x57, 0x70, 0xaf, 0xca, 0x2c, 0x50, 0x70, 0xcb, 0x49,
            0x4c, 0x2f, 0x56, 0x54, 0xf0, 0x18, 0xf4, 0x22, 0x00, 0xa3, 0x2f, 0xd3, 0x5e, 0xb4,
            0x00, 0x00, 0x00,
        ];
        let expected = b"Hello Gzip Flags! ".repeat(10);
        let decoded = gunzip_bytes(GZ_ALL_FLAGS).unwrap();
        assert_eq!(decoded, expected);

        // Corrupt FHCRC byte (index 40) -> must fail
        let mut bad_hcrc = GZ_ALL_FLAGS.to_vec();
        bad_hcrc[40] ^= 0xff;
        assert!(gunzip_bytes(&bad_hcrc).is_err());
    }

    #[test]
    fn gzip_multi_member_including_empty_member() {
        // Member 1: empty, Member 2: compressed, Member 3: stored
        const GZ_MULTI: &[u8] = &[
            0x1f, 0x8b, 0x08, 0x00, 0xf1, 0x0f, 0x22, 0x6b, 0x02, 0xff, 0x03, 0x00, 0x00, 0x00,
            0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1f, 0x8b, 0x08, 0x00, 0xf1, 0x0f, 0x22, 0x6b,
            0x02, 0xff, 0xf3, 0x4d, 0xcd, 0x4d, 0x4a, 0x2d, 0x52, 0x08, 0x29, 0xcf, 0x57, 0x08,
            0x48, 0xac, 0xcc, 0xc9, 0x4f, 0x4c, 0x51, 0x54, 0xf0, 0x25, 0x52, 0x0c, 0x00, 0x7d,
            0xea, 0xd7, 0x75, 0x3c, 0x00, 0x00, 0x00, 0x1f, 0x8b, 0x08, 0x00, 0xf1, 0x0f, 0x22,
            0x6b, 0x00, 0xff, 0x01, 0x0d, 0x00, 0xf2, 0xff, 0x4d, 0x65, 0x6d, 0x62, 0x65, 0x72,
            0x20, 0x54, 0x68, 0x72, 0x65, 0x65, 0x21, 0xaa, 0x50, 0xde, 0xd9, 0x0d, 0x00, 0x00,
            0x00,
        ];
        let mut expected = b"Member Two Payload! ".repeat(3);
        expected.extend_from_slice(b"Member Three!");

        let mut dec = GzipDecoder::new(ChunkedReader {
            data: GZ_MULTI,
            pos: 0,
            step: 2,
        });
        let mut out = Vec::new();
        dec.read_to_end(&mut out).unwrap();
        assert_eq!(out, expected);
    }

    #[test]
    fn gzip_sliding_window_wraparound_40k() {
        // Real dynamic-Huffman gzip stream expanding to 40,960 bytes (> 32 KiB window)
        const GZ_WIN_40K: &[u8] = &[
            0x1f, 0x8b, 0x08, 0x00, 0xf1, 0x0f, 0x22, 0x6b, 0x02, 0xff, 0xed, 0xdc, 0xcb, 0x61,
            0x14, 0x31, 0x10, 0x00, 0xd1, 0x94, 0x46, 0x6a, 0x49, 0x33, 0xd3, 0x37, 0x3e, 0xcb,
            0x1a, 0xb0, 0xf9, 0x2d, 0xb6, 0xc1, 0xf9, 0x07, 0xe2, 0xed, 0x28, 0xea, 0x52, 0x2f,
            0x86, 0x3a, 0xd7, 0xed, 0x72, 0xdd, 0xb6, 0xfc, 0x20, 0x21, 0x6e, 0xf7, 0xfe, 0x5a,
            0x7e, 0x94, 0x10, 0xd5, 0x5f, 0xcf, 0x4f, 0x12, 0xa2, 0xfa, 0x8b, 0xfc, 0x2c, 0x21,
            0xaa, 0xbf, 0x91, 0x17, 0x09, 0x51, 0xfd, 0xcd, 0xfc, 0x22, 0x21, 0xaa, 0xbf, 0x95,
            0x57, 0x09, 0x51, 0xfd, 0xed, 0xf9, 0x20, 0x21, 0xaa, 0xbf, 0x23, 0xbf, 0x4a, 0x88,
            0xea, 0xef, 0xcc, 0x6f, 0x12, 0xe2, 0xde, 0x5f, 0xdb, 0xf2, 0xbb, 0x84, 0xa8, 0xfe,
            0x5a, 0x3e, 0x4a, 0x88, 0xea, 0xaf, 0xe7, 0x93, 0x84, 0xa8, 0xfe, 0x22, 0x7f, 0x48,
            0x88, 0xea, 0x6f, 0xe4, 0x4f, 0x09, 0x51, 0xfd, 0xcd, 0xfc, 0x25, 0x21, 0xaa, 0xbf,
            0x95, 0xbf, 0x25, 0x44, 0xf5, 0xb7, 0xe7, 0x1f, 0x09, 0x51, 0xfd, 0x1d, 0x79, 0x93,
            0x18, 0xf7, 0xfe, 0xce, 0xfc, 0x2b, 0x21, 0xee, 0xfd, 0xf5, 0x2d, 0x9f, 0x25, 0x44,
            0xf5, 0xd7, 0xf2, 0x45, 0x42, 0x54, 0x7f, 0x3d, 0x5f, 0x25, 0x44, 0xf5, 0x17, 0xf9,
            0x4f, 0x42, 0x54, 0x7f, 0x23, 0xff, 0x4b, 0x88, 0xea, 0x6f, 0xe6, 0x9b, 0x84, 0xa8,
            0xfe, 0x96, 0xff, 0x03, 0x71, 0xff, 0x83, 0xbe, 0xfb, 0x3f, 0x10, 0xf7, 0x3f, 0xe8,
            0x87, 0xff, 0x03, 0x71, 0xff, 0x83, 0x7e, 0xfa, 0x3f, 0x10, 0xf7, 0x3f, 0x88, 0xcd,
            0xff, 0x81, 0xb8, 0xff, 0x41, 0x34, 0xff, 0x07, 0xe2, 0xfe, 0x07, 0xd1, 0xfd, 0x1f,
            0x88, 0xfb, 0x1f, 0x44, 0xf8, 0x3f, 0x10, 0xf7, 0x3f, 0x88, 0xe1, 0xff, 0x40, 0xdc,
            0xff, 0x20, 0xa6, 0xff, 0x03, 0x71, 0xff, 0x83, 0x58, 0xfe, 0x0f, 0xc4, 0xfd, 0x0f,
            0x62, 0xf7, 0x7f, 0x20, 0xee, 0x7f, 0x10, 0x87, 0xff, 0x03, 0x71, 0xff, 0x83, 0x38,
            0xfd, 0x1f, 0x88, 0xfb, 0x1f, 0x8c, 0xcd, 0xff, 0x81, 0xb8, 0xff, 0xc1, 0x68, 0xfe,
            0x0f, 0xc4, 0xfd, 0x0f, 0x46, 0xf7, 0x7f, 0x20, 0xee, 0x7f, 0x30, 0xc2, 0xff, 0x81,
            0xb8, 0xff, 0xc1, 0x18, 0xfe, 0x0f, 0xc4, 0xfd, 0x0f, 0xc6, 0xf4, 0x7f, 0x20, 0xee,
            0x7f, 0x30, 0x96, 0xff, 0x03, 0x71, 0xff, 0x83, 0xb1, 0xfb, 0x3f, 0x10, 0xf7, 0x3f,
            0x18, 0x87, 0xff, 0x03, 0x71, 0xff, 0x83, 0x71, 0xfa, 0x3f, 0x10, 0xf7, 0x3f, 0x98,
            0x9b, 0xff, 0x03, 0x71, 0xff, 0x83, 0xd9, 0xfc, 0x1f, 0x88, 0xfb, 0x1f, 0xcc, 0xee,
            0xff, 0x40, 0xdc, 0xff, 0x60, 0x86, 0xff, 0x03, 0x71, 0xff, 0x83, 0x39, 0xfc, 0x1f,
            0x88, 0xfb, 0x1f, 0xcc, 0xe9, 0xff, 0x40, 0xdc, 0xff, 0x60, 0x2e, 0xff, 0x07, 0xe2,
            0xfe, 0x07, 0x73, 0xf7, 0x7f, 0x20, 0xee, 0x7f, 0x30, 0x0f, 0xff, 0x07, 0xe2, 0xfe,
            0x07, 0xf3, 0xf4, 0x7f, 0x20, 0xee, 0x7f, 0xb0, 0x36, 0xff, 0x07, 0xe2, 0xfe, 0x07,
            0xab, 0xf9, 0x3f, 0x10, 0xf7, 0x3f, 0x58, 0xdd, 0xff, 0x81, 0xb8, 0xff, 0xc1, 0x0a,
            0xff, 0x07, 0x82, 0xbc, 0x03, 0xec, 0xd0, 0x29, 0x50, 0x00, 0xa0, 0x00, 0x00,
        ];
        let mut expected = Vec::with_capacity(40_960);
        for i in 0..64usize {
            expected.extend_from_slice(format!("SEG{:02}:", i).as_bytes());
            expected.resize(expected.len() + 634, 65 + (i % 26) as u8);
        }
        assert_eq!(expected.len(), 40_960);

        let decoded = gunzip_bytes(GZ_WIN_40K).unwrap();
        assert_eq!(decoded, expected);
    }

    #[test]
    fn gzip_rejects_invalid_streams_crc_isize_and_flags() {
        let valid = gzip_compress_stored(b"paragrav-core-validation-payload");
        assert_eq!(
            gunzip_bytes(&valid).unwrap(),
            b"paragrav-core-validation-payload"
        );

        // Empty input
        assert!(gunzip_bytes(b"").is_err());

        // Bad magic
        let mut bad_magic = valid.clone();
        bad_magic[0] = 0x00;
        assert!(gunzip_bytes(&bad_magic).is_err());

        // Unsupported compression method
        let mut bad_method = valid.clone();
        bad_method[2] = 9;
        assert!(gunzip_bytes(&bad_method).is_err());

        // Reserved header flags set
        let mut bad_flags = valid.clone();
        bad_flags[3] = 0x20;
        assert!(gunzip_bytes(&bad_flags).is_err());

        // Bad CRC32 in trailer
        let mut bad_crc = valid.clone();
        let len = bad_crc.len();
        bad_crc[len - 8] ^= 0x01;
        assert!(gunzip_bytes(&bad_crc).is_err());

        // Bad ISIZE in trailer
        let mut bad_isize = valid.clone();
        bad_isize[len - 4] ^= 0x01;
        assert!(gunzip_bytes(&bad_isize).is_err());

        // Truncated trailer
        assert!(gunzip_bytes(&valid[..len - 2]).is_err());

        // Trailing non-gzip garbage
        let mut trailing = valid.clone();
        trailing.extend_from_slice(b"GARBAGE");
        assert!(gunzip_bytes(&trailing).is_err());

        // Stored block LEN/NLEN mismatch
        let bad_nlen = [0x01u8, 0x04, 0x00, 0x00, 0x00, b'a', b'b', b'c', b'd'];
        let mut inf = InflateReader::new(bad_nlen.as_slice());
        let mut sink = Vec::new();
        assert!(inf.read_to_end(&mut sink).is_err());

        // Reserved DEFLATE BTYPE=3
        let bad_btype = [0b0000_0111u8, 0x00, 0x00];
        let mut inf2 = InflateReader::new(bad_btype.as_slice());
        assert!(inf2.read_to_end(&mut sink).is_err());
    }
}
