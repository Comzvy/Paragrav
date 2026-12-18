//! ELF64 AArch64 scanner: header validation, section parsing, vaddr/offset mapping,
//! and `.text` resolution with `PT_LOAD` `PF_X` fallback for stripped binaries.
//!
//! 1:1 port of `modules/patches/engine/elf_scanner.py`.

use crate::engine::byte_replacer::find_subslice_in;

pub const ELF_MAGIC: &[u8; 4] = b"\x7fELF";
pub const EM_AARCH64: u16 = 183;
pub const SHT_NOBITS: u32 = 8;
pub const SHF_ALLOC: u64 = 0x2;
const MAX_SEC_NAME_LEN: usize = 512;

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ElfSection {
    pub name: Vec<u8>,
    pub sh_type: u32,
    pub flags: u64,
    pub addr: u64,
    pub offset: u64,
    pub size: u64,
}

#[inline]
pub(crate) fn read_u16_le(data: &[u8], off: usize) -> Option<u16> {
    let slice = data.get(off..off.checked_add(2)?)?;
    Some(u16::from_le_bytes([slice[0], slice[1]]))
}

#[inline]
pub(crate) fn read_u32_le(data: &[u8], off: usize) -> Option<u32> {
    let slice = data.get(off..off.checked_add(4)?)?;
    Some(u32::from_le_bytes([slice[0], slice[1], slice[2], slice[3]]))
}

#[inline]
pub(crate) fn read_i32_le(data: &[u8], off: usize) -> Option<i32> {
    let slice = data.get(off..off.checked_add(4)?)?;
    Some(i32::from_le_bytes([slice[0], slice[1], slice[2], slice[3]]))
}

#[inline]
pub(crate) fn read_u64_le(data: &[u8], off: usize) -> Option<u64> {
    let slice = data.get(off..off.checked_add(8)?)?;
    Some(u64::from_le_bytes([
        slice[0], slice[1], slice[2], slice[3], slice[4], slice[5], slice[6], slice[7],
    ]))
}

#[inline]
pub(crate) fn read_i64_le(data: &[u8], off: usize) -> Option<i64> {
    let slice = data.get(off..off.checked_add(8)?)?;
    Some(i64::from_le_bytes([
        slice[0], slice[1], slice[2], slice[3], slice[4], slice[5], slice[6], slice[7],
    ]))
}

/// Validate an ELF64 little-endian AArch64 executable or shared object (`ET_EXEC`/`ET_DYN`) at `base`.
pub fn is_valid_elf64(data: &[u8], base: usize) -> bool {
    let hdr_end = match base.checked_add(64) {
        Some(end) if end <= data.len() => end,
        _ => return false,
    };
    let _ = hdr_end;

    if &data[base..base + 4] != ELF_MAGIC || data[base + 4] != 2 || data[base + 5] != 1 {
        return false;
    }
    let e_type = match read_u16_le(data, base + 16) {
        Some(v) => v,
        None => return false,
    };
    let e_machine = match read_u16_le(data, base + 18) {
        Some(v) => v,
        None => return false,
    };
    if e_machine != EM_AARCH64 || (e_type != 2 && e_type != 3) {
        return false;
    }

    let e_phoff = match read_u64_le(data, base + 32) {
        Some(v) => v,
        None => return false,
    };
    let e_phentsize = match read_u16_le(data, base + 54) {
        Some(v) => v,
        None => return false,
    };
    let e_phnum = match read_u16_le(data, base + 56) {
        Some(v) => v,
        None => return false,
    };
    if e_phoff > 0 && e_phnum > 0 {
        if e_phentsize != 56 {
            return false;
        }
        let ph_bytes = (e_phnum as u64).checked_mul(e_phentsize as u64);
        let ph_end = ph_bytes
            .and_then(|sz| e_phoff.checked_add(sz))
            .and_then(|rel| (base as u64).checked_add(rel));
        match ph_end {
            Some(end) if end <= data.len() as u64 => {}
            _ => return false,
        }
    }

    let e_shoff = match read_u64_le(data, base + 40) {
        Some(v) => v,
        None => return false,
    };
    let e_shentsize = match read_u16_le(data, base + 58) {
        Some(v) => v,
        None => return false,
    };
    let e_shnum = match read_u16_le(data, base + 60) {
        Some(v) => v,
        None => return false,
    };
    let e_shstrndx = match read_u16_le(data, base + 62) {
        Some(v) => v,
        None => return false,
    };
    if e_shnum > 0 && e_shoff > 0 {
        if e_shentsize != 64 || e_shnum > 4096 || e_shstrndx >= e_shnum {
            return false;
        }
        let sh_bytes = (e_shnum as u64).checked_mul(e_shentsize as u64);
        let sh_end = sh_bytes
            .and_then(|sz| e_shoff.checked_add(sz))
            .and_then(|rel| (base as u64).checked_add(rel));
        match sh_end {
            Some(end) if end <= data.len() as u64 => {}
            _ => return false,
        }
    }
    true
}

/// Locate all valid embedded ELF64 AArch64 headers in `data`.
pub fn find_elf_headers(data: &[u8]) -> Vec<usize> {
    let mut bases = Vec::new();
    if is_valid_elf64(data, 0) {
        bases.push(0);
    }
    let mut pos = 4usize;
    while let Some(hit) = find_subslice_in(data, ELF_MAGIC, pos, data.len()) {
        if is_valid_elf64(data, hit) {
            bases.push(hit);
        }
        pos = hit + 4;
    }
    bases
}

/// Parse ELF64 section headers starting at `base`, returning an empty `Vec` if absent or invalid.
pub fn get_sections(data: &[u8], base: usize) -> Vec<ElfSection> {
    if base.checked_add(64).is_none_or(|end| end > data.len()) {
        return Vec::new();
    }
    let e_shoff = match read_u64_le(data, base + 40) {
        Some(v) => v,
        None => return Vec::new(),
    };
    let e_shentsize = match read_u16_le(data, base + 58) {
        Some(v) => v,
        None => return Vec::new(),
    };
    let e_shnum = match read_u16_le(data, base + 60) {
        Some(v) => v,
        None => return Vec::new(),
    };
    let e_shstrndx = match read_u16_le(data, base + 62) {
        Some(v) => v,
        None => return Vec::new(),
    };

    if !(e_shoff > 0 && e_shnum > 0 && e_shentsize == 64 && e_shnum <= 4096 && e_shstrndx < e_shnum)
    {
        return Vec::new();
    }

    let table_end = match (e_shnum as u64)
        .checked_mul(e_shentsize as u64)
        .and_then(|sz| e_shoff.checked_add(sz))
        .and_then(|rel| (base as u64).checked_add(rel))
    {
        Some(end) if end <= data.len() as u64 => end as usize,
        _ => return Vec::new(),
    };
    let _ = table_end;

    let sh_table_start = match usize::try_from(e_shoff).ok().and_then(|o| base.checked_add(o)) {
        Some(v) => v,
        None => return Vec::new(),
    };
    let shstr_entry = match (e_shstrndx as usize)
        .checked_mul(e_shentsize as usize)
        .and_then(|o| sh_table_start.checked_add(o))
    {
        Some(v) => v,
        None => return Vec::new(),
    };
    let shstr_off = match read_u64_le(data, shstr_entry + 24) {
        Some(v) => v,
        None => return Vec::new(),
    };
    let shstr_size = match read_u64_le(data, shstr_entry + 32) {
        Some(v) => v,
        None => return Vec::new(),
    };
    let shstr_start = match (base as u64).checked_add(shstr_off) {
        Some(v) if v < data.len() as u64 => v as usize,
        _ => return Vec::new(),
    };
    let shstr_end = match (shstr_start as u64).checked_add(shstr_size) {
        Some(v) if v <= data.len() as u64 => v as usize,
        _ => return Vec::new(),
    };

    let shstr = &data[shstr_start..shstr_end];
    let mut sections = Vec::with_capacity(e_shnum as usize);

    for i in 0..(e_shnum as usize) {
        let s_entry = match i
            .checked_mul(e_shentsize as usize)
            .and_then(|o| sh_table_start.checked_add(o))
        {
            Some(v) => v,
            None => return Vec::new(),
        };
        let sh_name = match read_u32_le(data, s_entry) {
            Some(v) => v as usize,
            None => return Vec::new(),
        };
        let sh_type = match read_u32_le(data, s_entry + 4) {
            Some(v) => v,
            None => return Vec::new(),
        };
        let sh_flags = match read_u64_le(data, s_entry + 8) {
            Some(v) => v,
            None => return Vec::new(),
        };
        let sh_addr = match read_u64_le(data, s_entry + 16) {
            Some(v) => v,
            None => return Vec::new(),
        };
        let sh_offset = match read_u64_le(data, s_entry + 24) {
            Some(v) => v,
            None => return Vec::new(),
        };
        let sh_size = match read_u64_le(data, s_entry + 32) {
            Some(v) => v,
            None => return Vec::new(),
        };

        let sec_name = if sh_name < shstr.len() {
            let tail = &shstr[sh_name..];
            let capped = &tail[..tail.len().min(MAX_SEC_NAME_LEN)];
            match capped.iter().position(|&b| b == 0) {
                Some(end) => capped[..end].to_vec(),
                None => capped.to_vec(),
            }
        } else {
            Vec::new()
        };

        sections.push(ElfSection {
            name: sec_name,
            sh_type,
            flags: sh_flags,
            addr: sh_addr,
            offset: sh_offset,
            size: sh_size,
        });
    }

    sections
}

/// Return the first parsed section matching `name`.
pub fn find_section<'a>(sections: &'a [ElfSection], name: &[u8]) -> Option<&'a ElfSection> {
    sections.iter().find(|sec| sec.name.as_slice() == name)
}

/// Map an ELF virtual address to a file offset using parsed section headers.
pub fn vaddr_to_offset(sections: &[ElfSection], base: usize, vaddr: u64) -> Option<usize> {
    for require_alloc in [true, false] {
        for sec in sections {
            if sec.sh_type == SHT_NOBITS || sec.size == 0 {
                continue;
            }
            if require_alloc {
                if (sec.flags & SHF_ALLOC) == 0 {
                    continue;
                }
            } else if sec.addr == 0 {
                continue;
            }
            let end = sec.addr.saturating_add(sec.size);
            if sec.addr <= vaddr && vaddr < end {
                let off = (base as u64)
                    .checked_add(sec.offset)?
                    .checked_add(vaddr - sec.addr)?;
                return usize::try_from(off).ok();
            }
        }
    }
    None
}

/// Map a file offset to an ELF virtual address using parsed section headers.
pub fn offset_to_vaddr(sections: &[ElfSection], base: usize, file_off: usize) -> Option<u64> {
    let file_off_u64 = file_off as u64;
    for require_alloc in [true, false] {
        for sec in sections {
            if sec.sh_type == SHT_NOBITS || sec.size == 0 {
                continue;
            }
            if require_alloc && (sec.flags & SHF_ALLOC) == 0 {
                continue;
            }
            let start = match (base as u64).checked_add(sec.offset) {
                Some(v) => v,
                None => continue,
            };
            let end = start.saturating_add(sec.size);
            if start <= file_off_u64 && file_off_u64 < end {
                return sec.addr.checked_add(file_off_u64 - start);
            }
        }
    }
    None
}

/// Return `(file_offset, size)` of `.text`, falling back to executable `PT_LOAD` segment for stripped ELFs.
pub fn get_text_section(data: &[u8], base: usize) -> Option<(usize, usize)> {
    let sections = get_sections(data, base);
    get_text_section_with_sections(data, base, &sections)
}

/// Same as [`get_text_section`], reusing already-parsed `sections`.
pub fn get_text_section_with_sections(
    data: &[u8],
    base: usize,
    sections: &[ElfSection],
) -> Option<(usize, usize)> {
    if base.checked_add(64).is_none_or(|end| end > data.len()) {
        return None;
    }

    if let Some(text_sec) = find_section(sections, b".text") {
        if let (Some(text_start), Some(sh_size)) = (
            (base as u64)
                .checked_add(text_sec.offset)
                .and_then(|v| usize::try_from(v).ok()),
            usize::try_from(text_sec.size).ok(),
        ) {
            if text_start < data.len()
                && text_start.checked_add(sh_size).is_some_and(|e| e <= data.len())
            {
                return Some((text_start, sh_size));
            }
        }
    }

    // Fallback for stripped binaries via Program Headers (PT_LOAD executable)
    let e_phoff = read_u64_le(data, base + 32)?;
    let e_phentsize = read_u16_le(data, base + 54)?;
    let e_phnum = read_u16_le(data, base + 56)?;
    if e_phoff > 0 && e_phnum > 0 && e_phentsize >= 56 {
        for idx in 0..(e_phnum as usize) {
            let ph_entry = match (base as u64)
                .checked_add(e_phoff)
                .and_then(|v| v.checked_add((idx as u64) * (e_phentsize as u64)))
                .and_then(|v| usize::try_from(v).ok())
            {
                Some(v) => v,
                None => continue,
            };
            if ph_entry.checked_add(56).is_some_and(|e| e <= data.len()) {
                let p_type = read_u32_le(data, ph_entry)?;
                let p_flags = read_u32_le(data, ph_entry + 4)?;
                let p_offset = read_u64_le(data, ph_entry + 8)?;
                let p_filesz = read_u64_le(data, ph_entry + 32)?;
                // PT_LOAD = 1, PF_X = 1
                if p_type == 1 && (p_flags & 1) != 0 && p_filesz > 0 {
                    if let Some(seg_start) = (base as u64)
                        .checked_add(p_offset)
                        .and_then(|v| usize::try_from(v).ok())
                    {
                        if seg_start < data.len() {
                            let avail = data.len() - seg_start;
                            let seg_size = p_filesz.min(avail as u64) as usize;
                            return Some((seg_start, seg_size));
                        }
                    }
                }
            }
        }
    }

    None
}
