//! Go `pclntab` resolver, PIE `runtime.text` offset resolver via `pcHeader.textStart`
//! and `.rela.dyn`, and AArch64 `MOVZ` encoder.
//!
//! 1:1 port of `modules/patches/engine/pclntab_scanner.py`.

use std::collections::{HashMap, HashSet};

use crate::engine::byte_replacer::find_subslice_in;
use crate::engine::elf_scanner::{
    self, read_i32_le, read_i64_le, read_u32_le, read_u64_le, ElfSection,
};

pub const PCLN_MAGICS: [[u8; 4]; 3] = [*b"\xf1\xff\xff\xff", *b"\xf2\xff\xff\xff", *b"\xf0\xff\xff\xff"];
pub const R_AARCH64_RELATIVE: u64 = 1027;

#[derive(Clone, Debug)]
pub struct PclnTab {
    pub pcln_base: usize,
    pub funcname_off: usize,
    pub pcln_off: usize,
    pub nfunc: usize,
    pub func_cache: HashMap<String, Option<(usize, usize)>>,
    pub text_start_cache: HashMap<(usize, usize), usize>,
}

impl PclnTab {
    pub fn new(pcln_base: usize, funcname_off: usize, pcln_off: usize, nfunc: usize) -> Self {
        Self {
            pcln_base,
            funcname_off,
            pcln_off,
            nfunc,
            func_cache: HashMap::new(),
            text_start_cache: HashMap::new(),
        }
    }
}

/// Encode AArch64 `MOVZ X<reg>, #imm` (little-endian 4 bytes).
pub fn encode_movz(reg: u32, imm: u32) -> Result<[u8; 4], String> {
    if reg > 31 {
        return Err(format!("Invalid AArch64 register index: {}", reg));
    }
    if imm > 0xFFFF {
        return Err(format!("Immediate out of 16-bit range: {}", imm));
    }
    let word = 0xD280_0000u32 | (imm << 5) | reg;
    Ok(word.to_le_bytes())
}

/// Encode AArch64 `MOVZ X0, #imm`.
pub fn encode_movz_x0(imm: u32) -> Result<[u8; 4], String> {
    encode_movz(0, imm)
}

/// Locate a Go `pcHeader` (`pclntab`) within `data[base..region_end]`.
pub fn find_pclntab(data: &[u8], base: usize, region_end: usize) -> Option<PclnTab> {
    let clamped_end = region_end.min(data.len());
    if base >= clamped_end {
        return None;
    }

    for magic in &PCLN_MAGICS {
        let mut pos = base;
        while let Some(hit) = find_subslice_in(data, magic, pos, clamped_end) {
            if hit.checked_add(72).is_some_and(|e| e <= clamped_end) {
                let min_lc = data[hit + 6];
                let ptr_size = data[hit + 7];
                if let (Some(nfunc_u64), Some(funcname_off_u64), Some(pcln_off_u64)) = (
                    read_u64_le(data, hit + 8),
                    read_u64_le(data, hit + 32),
                    read_u64_le(data, hit + 64),
                ) {
                    if min_lc == 4 && ptr_size == 8 && (1..=1_000_000).contains(&nfunc_u64) {
                        if let (Ok(nfunc), Ok(funcname_off), Ok(pcln_off)) = (
                            usize::try_from(nfunc_u64),
                            usize::try_from(funcname_off_u64),
                            usize::try_from(pcln_off_u64),
                        ) {
                            if let (Some(ft), Some(pt)) =
                                (hit.checked_add(funcname_off), hit.checked_add(pcln_off))
                            {
                                let functab_end =
                                    nfunc.checked_mul(8).and_then(|sz| pt.checked_add(sz));
                                if ft >= base
                                    && ft < clamped_end
                                    && pt >= base
                                    && pt < clamped_end
                                    && functab_end.is_some_and(|e| e <= clamped_end)
                                {
                                    return Some(PclnTab::new(hit, funcname_off, pcln_off, nfunc));
                                }
                            }
                        }
                    }
                }
            }
            pos = hit + 4;
        }
    }
    None
}

/// Resolve a Go function's `(entry_off, size)` from `pcln`, caching both hits and misses.
pub fn find_function(
    data: &[u8],
    pcln: &mut PclnTab,
    func_name: &str,
) -> Option<(usize, usize)> {
    if let Some(&cached) = pcln.func_cache.get(func_name) {
        return cached;
    }

    let ft = match pcln.pcln_base.checked_add(pcln.funcname_off) {
        Some(v) if v <= data.len() => v,
        _ => {
            pcln.func_cache.insert(func_name.to_string(), None);
            return None;
        }
    };
    let pt = match pcln.pcln_base.checked_add(pcln.pcln_off) {
        Some(v) if v <= data.len() => v,
        _ => {
            pcln.func_cache.insert(func_name.to_string(), None);
            return None;
        }
    };
    let nfunc = pcln.nfunc;

    let mut target_bytes = Vec::with_capacity(func_name.len() + 1);
    target_bytes.extend_from_slice(func_name.as_bytes());
    target_bytes.push(0);

    let limit = if pt > ft { pt.min(data.len()) } else { data.len() };
    let mut name_offsets: HashSet<i32> = HashSet::new();
    let mut pos = ft;
    while let Some(hit) = find_subslice_in(data, &target_bytes, pos, limit) {
        if hit == ft || data[hit - 1] == 0 {
            if let Ok(rel) = i32::try_from(hit - ft) {
                name_offsets.insert(rel);
            }
        }
        pos = hit + 1;
    }

    if name_offsets.is_empty() {
        pcln.func_cache.insert(func_name.to_string(), None);
        return None;
    }

    for i in 0..nfunc {
        let entry_pos = match i.checked_mul(8).and_then(|o| pt.checked_add(o)) {
            Some(p) => p,
            None => break,
        };
        let entry_off = match read_u32_le(data, entry_pos) {
            Some(v) => v,
            None => break,
        };
        let func_off_pos = match entry_pos.checked_add(4) {
            Some(p) => p,
            None => break,
        };
        let func_off = match read_u32_le(data, func_off_pos) {
            Some(v) => v as usize,
            None => break,
        };
        let rec_pos = match pt.checked_add(func_off) {
            Some(p) => p,
            None => continue,
        };
        let name_off_pos = match rec_pos.checked_add(4) {
            Some(p) => p,
            None => continue,
        };
        let name_off = match read_i32_le(data, name_off_pos) {
            Some(v) => v,
            None => continue,
        };
        if name_offsets.contains(&name_off) {
            let size = if i + 1 < nfunc {
                let next_entry = i
                    .checked_add(1)
                    .and_then(|n| n.checked_mul(8))
                    .and_then(|o| pt.checked_add(o))
                    .and_then(|p| read_u32_le(data, p))
                    .unwrap_or(0);
                if next_entry >= entry_off {
                    (next_entry - entry_off) as usize
                } else {
                    0
                }
            } else {
                0
            };
            let res = Some((entry_off as usize, size));
            pcln.func_cache.insert(func_name.to_string(), res);
            return res;
        }
    }

    pcln.func_cache.insert(func_name.to_string(), None);
    None
}

/// Resolve the Go `runtime.text` file offset for PIE binaries via `pcHeader.textStart` or `.rela.dyn`.
pub fn resolve_text_start(
    data: &[u8],
    base: usize,
    region_end: usize,
    pcln: &mut PclnTab,
    text_off: usize,
) -> usize {
    let sections = elf_scanner::get_sections(data, base);
    resolve_text_start_with_sections(data, base, region_end, pcln, text_off, &sections)
}

/// Same as [`resolve_text_start`], reusing already-parsed `sections`.
pub fn resolve_text_start_with_sections(
    data: &[u8],
    base: usize,
    region_end: usize,
    pcln: &mut PclnTab,
    text_off: usize,
    sections: &[ElfSection],
) -> usize {
    let cache_key = (base, text_off);
    if let Some(&cached) = pcln.text_start_cache.get(&cache_key) {
        return cached;
    }

    let val = compute_text_start(data, base, region_end, pcln.pcln_base, text_off, sections);
    pcln.text_start_cache.insert(cache_key, val);
    val
}

fn compute_text_start(
    data: &[u8],
    base: usize,
    region_end: usize,
    pcln_base: usize,
    text_off: usize,
    sections: &[ElfSection],
) -> usize {
    let limit = region_end.min(data.len());
    if pcln_base.checked_add(32).is_none_or(|e| e > limit) {
        return text_off;
    }

    let text_sec = match elf_scanner::find_section(sections, b".text") {
        Some(sec) => sec,
        None => return text_off,
    };

    let text_sh_addr = text_sec.addr;
    let text_sh_size = text_sec.size;
    if let Some(text_start) = read_u64_le(data, pcln_base + 24) {
        if text_start != 0
            && text_sh_addr <= text_start
            && text_start < text_sh_addr.saturating_add(text_sh_size)
        {
            if let Ok(delta) = usize::try_from(text_start - text_sh_addr) {
                return text_off.saturating_add(delta);
            }
        }
    }

    let rela_sec = match elf_scanner::find_section(sections, b".rela.dyn") {
        Some(sec) => sec,
        None => return text_off,
    };

    let pcln_vaddr = match elf_scanner::offset_to_vaddr(sections, base, pcln_base) {
        Some(va) => va,
        None => return text_off,
    };

    let rela_start = match (base as u64)
        .checked_add(rela_sec.offset)
        .and_then(|v| usize::try_from(v).ok())
    {
        Some(v) if v >= base => v,
        _ => return text_off,
    };
    let rela_end = (rela_start as u64)
        .saturating_add(rela_sec.size)
        .min(limit as u64) as usize;
    if rela_end <= rela_start {
        return text_off;
    }

    let usable_len = ((rela_end - rela_start) / 24) * 24;
    if usable_len == 0 {
        return text_off;
    }

    let mut moduledata_vaddrs: HashSet<u64> = HashSet::new();
    let mut text_relas: Vec<(u64, u64)> = Vec::new();
    let text_hi = text_sh_addr.saturating_add(0x1000);

    let mut off = rela_start;
    let end = rela_start + usable_len;
    while off < end {
        let r_offset = read_u64_le(data, off).unwrap_or(0);
        let r_info = read_u64_le(data, off + 8).unwrap_or(0);
        let r_addend = read_i64_le(data, off + 16).unwrap_or(0);
        off += 24;

        if (r_info & 0xFFFF_FFFF) != R_AARCH64_RELATIVE || r_addend < 0 {
            continue;
        }
        let addend_u64 = r_addend as u64;
        if addend_u64 == pcln_vaddr {
            moduledata_vaddrs.insert(r_offset);
        }
        if text_sh_addr <= addend_u64 && addend_u64 <= text_hi {
            text_relas.push((r_offset, addend_u64));
        }
    }

    if moduledata_vaddrs.is_empty() {
        return text_off;
    }

    let mut best: Option<u64> = None;
    for &(r_offset, r_addend) in &text_relas {
        let in_moduledata = moduledata_vaddrs
            .iter()
            .any(|&mv| mv <= r_offset && r_offset <= mv.saturating_add(0x100));
        if in_moduledata {
            best = Some(match best {
                Some(prev) => prev.min(r_addend),
                None => r_addend,
            });
        }
    }

    match best.and_then(|min_cand| usize::try_from(min_cand - text_sh_addr).ok()) {
        Some(delta) => text_off.saturating_add(delta),
        None => text_off,
    }
}
