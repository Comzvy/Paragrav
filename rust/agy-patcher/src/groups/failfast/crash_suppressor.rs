//! `crash_suppressor` — Bypasses preinit CPU feature check and preinit atomic flag
//! initialization (`ldaddal`) for ARMv8.0-A CPUs inside executable `PT_LOAD` `PF_X` ranges.
//!
//! 1:1 port of `modules/patches/groups/failfast/crash_suppressor.py`.

use std::collections::BTreeMap;

use agy_common::json::Json;

use crate::engine::byte_replacer::find_subslice_in;
use crate::engine::elf_scanner::{read_u16_le, read_u32_le, read_u64_le, ELF_MAGIC};
use crate::engine::reporter::hex_offsets;
use crate::engine::{PatchOptions, PatchOutcome};

/// CPU feature check invariant core (after `adrp x19; mov w10, #0x8300; ldr x8, [x19, #imm]`):
/// `mov w9, w8; tst w9, #0x10000; b.ne ...; tbnz w8, #7, ...; tbnz w8, #20, ...`
pub const CPU_TAIL: [u8; 20] = [
    0xe9, 0x03, 0x28, 0x2a, 0x3f, 0x01, 0x0a, 0xea, 0xe1, 0x02, 0x00, 0x54, 0xe8, 0x03, 0x38,
    0x36, 0xe8, 0x04, 0x50, 0x36,
];

/// Function epilogue at `start + 0x64`: `ldr x19, [sp, #16]; ldp x29, x30, [sp], #32; ret`
pub const CPU_EPILOGUE: [u8; 12] = [
    0xf3, 0x0b, 0x40, 0xf9, 0xfd, 0x7b, 0xc2, 0xa8, 0xc0, 0x03, 0x5f, 0xd6,
];

/// Replacement: `b +0x64` followed by 7 `nop`s (32 bytes).
pub const REPLACEMENT_CPU: [u8; 32] = [
    0x19, 0x00, 0x00, 0x14, 0x1f, 0x20, 0x03, 0xd5, 0x1f, 0x20, 0x03, 0xd5, 0x1f, 0x20, 0x03,
    0xd5, 0x1f, 0x20, 0x03, 0xd5, 0x1f, 0x20, 0x03, 0xd5, 0x1f, 0x20, 0x03, 0xd5, 0x1f, 0x20,
    0x03, 0xd5,
];

/// Preinit atomic flag check invariant core (v2.34-v2.35, 20 bytes):
/// `mov w9, #1; ldaddal x9, x8, [x8]; cbz x8, +8; ret; nop`
pub const ATOMIC_TAIL_RAW: [u8; 20] = [
    0x29, 0x00, 0x80, 0x52, 0x08, 0x01, 0xe9, 0xf8, 0x48, 0x00, 0x00, 0xb4, 0xc0, 0x03, 0x5f,
    0xd6, 0x1f, 0x20, 0x03, 0xd5,
];

/// Replacement (v2.34-v2.35, 20 bytes):
/// `ldr x9, [x8]; mov w10, #1; cbz x9, +8; ret; str x10, [x8]`
pub const ATOMIC_TAIL_PATCHED: [u8; 20] = [
    0x09, 0x01, 0x40, 0xf9, 0x2a, 0x00, 0x80, 0x52, 0x49, 0x00, 0x00, 0xb4, 0xc0, 0x03, 0x5f,
    0xd6, 0x0a, 0x01, 0x00, 0xf9,
];

/// v2.36.0+ omits the trailing `nop` after `ret` (16 bytes):
/// `mov w9, #1; ldaddal x9, x8, [x8]; cbz x8, +8; ret`
pub const ATOMIC_TAIL_RAW_V236: [u8; 16] = [
    0x29, 0x00, 0x80, 0x52, 0x08, 0x01, 0xe9, 0xf8, 0x48, 0x00, 0x00, 0xb4, 0xc0, 0x03, 0x5f,
    0xd6,
];

/// Replacement (v2.36.0+, 16 bytes):
/// `ldr x9, [x8]; str x8, [x8]; cbz x9, +8; ret`
pub const ATOMIC_TAIL_PATCHED_V236: [u8; 16] = [
    0x09, 0x01, 0x40, 0xf9, 0x08, 0x01, 0x00, 0xf9, 0x49, 0x00, 0x00, 0xb4, 0xc0, 0x03, 0x5f,
    0xd6,
];

/// Extract executable `PT_LOAD` (`p_type == 1`, `p_flags & PF_X != 0`) file ranges,
/// falling back to the full buffer `[(0, data.len())]`.
pub fn exec_ranges(data: &[u8]) -> Vec<(usize, usize)> {
    let n = data.len();
    if n >= 64 && &data[..4] == ELF_MAGIC && data[4] == 2 && data[5] == 1 {
        if let (Some(e_phoff), Some(e_phentsize), Some(e_phnum)) = (
            read_u64_le(data, 32),
            read_u16_le(data, 54),
            read_u16_le(data, 56),
        ) {
            let ph_end = (e_phnum as u64)
                .checked_mul(e_phentsize as u64)
                .and_then(|sz| e_phoff.checked_add(sz));
            if e_phentsize >= 56 && ph_end.is_some_and(|e| e <= n as u64) {
                let mut ranges = Vec::new();
                for i in 0..(e_phnum as usize) {
                    let ph = (e_phoff as usize) + i * (e_phentsize as usize);
                    let p_type = read_u32_le(data, ph).unwrap_or(0);
                    let p_flags = read_u32_le(data, ph + 4).unwrap_or(0);
                    let p_offset = read_u64_le(data, ph + 8).unwrap_or(0);
                    let p_filesz = read_u64_le(data, ph + 32).unwrap_or(0);
                    if p_type == 1 && (p_flags & 1) != 0 && p_filesz > 0 {
                        if let Ok(start) = usize::try_from(p_offset) {
                            let end = (n as u64).min(p_offset.saturating_add(p_filesz)) as usize;
                            if start < end {
                                ranges.push((start, end));
                            }
                        }
                    }
                }
                if !ranges.is_empty() {
                    return ranges;
                }
            }
        }
    }
    vec![(0, n)]
}

pub(crate) fn find_in_ranges(data: &[u8], pattern: &[u8], ranges: &[(usize, usize)]) -> Vec<usize> {
    let mut matches = Vec::new();
    for &(r_start, r_end) in ranges {
        let mut pos = r_start;
        while pos < r_end {
            match find_subslice_in(data, pattern, pos, r_end) {
                Some(hit) => {
                    if hit.is_multiple_of(4) {
                        matches.push(hit);
                        pos = hit.saturating_add(4);
                    } else {
                        // Advance to the next 4-byte boundary so an unaligned false match
                        // cannot skip over a valid aligned match 1..3 bytes later.
                        pos = hit.saturating_add(3) & !3;
                    }
                }
                None => break,
            }
        }
    }
    matches
}

fn scan_cpu(data: &[u8], ranges: &[(usize, usize)]) -> (Vec<usize>, Vec<usize>) {
    let mut raw_cpu = Vec::new();
    for pos in find_in_ranges(data, &CPU_TAIL, ranges) {
        if pos < 12 {
            continue;
        }
        let start = pos - 12;
        if start.checked_add(0x70).is_none_or(|e| e > data.len()) {
            continue;
        }
        let w0 = read_u32_le(data, start).unwrap_or(0);
        let w1 = read_u32_le(data, start + 4).unwrap_or(0);
        let w2 = read_u32_le(data, start + 8).unwrap_or(0);
        let is_adrp_x19 = (w0 & 0x9F00_001F) == 0x9000_0013;
        let is_mov_w10 = w1 == 0x5290_600A;
        let is_ldr_x8_x19 = (w2 & 0xFFC0_03FF) == 0xF940_0268;
        if is_adrp_x19
            && is_mov_w10
            && is_ldr_x8_x19
            && data[start + 0x64..start + 0x70] == CPU_EPILOGUE
        {
            raw_cpu.push(start);
        }
    }

    let mut repl_cpu = Vec::new();
    for pos in find_in_ranges(data, &REPLACEMENT_CPU, ranges) {
        if data.len() < 0x70
            || (pos.checked_add(0x70).is_some_and(|e| e <= data.len())
                && data[pos + 0x64..pos + 0x70] == CPU_EPILOGUE)
        {
            repl_cpu.push(pos);
        }
    }

    (raw_cpu, repl_cpu)
}

fn filter_adrp_add(data: &[u8], tail_matches: &[usize]) -> Vec<usize> {
    let mut out = Vec::new();
    for &pos in tail_matches {
        if pos < 8 {
            continue;
        }
        let start = pos - 8;
        let w0 = read_u32_le(data, start).unwrap_or(0);
        let w1 = read_u32_le(data, start + 4).unwrap_or(0);
        let is_adrp_x8 = (w0 & 0x9F00_001F) == 0x9000_0008;
        let is_add_x8_x8 = (w1 & 0xFF80_03FF) == 0x9100_0108;
        if is_adrp_x8 && is_add_x8_x8 {
            out.push(start);
        }
    }
    out
}

fn scan_atomic(data: &[u8], ranges: &[(usize, usize)]) -> (Vec<usize>, Vec<usize>, &'static [u8]) {
    let raw_atomic = filter_adrp_add(data, &find_in_ranges(data, &ATOMIC_TAIL_RAW, ranges));
    let repl_atomic = filter_adrp_add(data, &find_in_ranges(data, &ATOMIC_TAIL_PATCHED, ranges));
    if !raw_atomic.is_empty() || !repl_atomic.is_empty() {
        return (raw_atomic, repl_atomic, &ATOMIC_TAIL_PATCHED);
    }

    let raw_v236 = filter_adrp_add(data, &find_in_ranges(data, &ATOMIC_TAIL_RAW_V236, ranges));
    let repl_v236 =
        filter_adrp_add(data, &find_in_ranges(data, &ATOMIC_TAIL_PATCHED_V236, ranges));
    (raw_v236, repl_v236, &ATOMIC_TAIL_PATCHED_V236)
}

pub fn apply(data: &mut [u8], opts: PatchOptions) -> PatchOutcome {
    let ranges = exec_ranges(data);
    let (raw_cpu, repl_cpu) = scan_cpu(data, &ranges);
    let (raw_atomic, repl_atomic, atomic_patched_bytes) = scan_atomic(data, &ranges);

    let mut info = BTreeMap::new();
    info.insert(
        "name".to_string(),
        Json::Str("failfast_cpu_and_atomic".to_string()),
    );
    info.insert("cpu_raw".to_string(), hex_offsets(&raw_cpu));
    info.insert("cpu_patched".to_string(), hex_offsets(&repl_cpu));
    info.insert("atomic_raw".to_string(), hex_offsets(&raw_atomic));
    info.insert("atomic_patched".to_string(), hex_offsets(&repl_atomic));

    let cpu_total = raw_cpu.len() + repl_cpu.len();
    let atomic_total = raw_atomic.len() + repl_atomic.len();

    if cpu_total == 0 || atomic_total == 0 {
        if opts.allow_missing {
            info.insert("status".to_string(), Json::Str("skipped_missing".to_string()));
            return PatchOutcome { ok: true, info: Json::Obj(info) };
        }
        info.insert("status".to_string(), Json::Str("missing_signature".to_string()));
        return PatchOutcome { ok: false, info: Json::Obj(info) };
    }

    if cpu_total != 1 || atomic_total != 1 {
        info.insert(
            "status".to_string(),
            Json::Str(format!(
                "unexpected_count_cpu_{}_atomic_{}",
                cpu_total, atomic_total
            )),
        );
        return PatchOutcome { ok: false, info: Json::Obj(info) };
    }

    if opts.verify {
        let v_ok = raw_cpu.is_empty()
            && repl_cpu.len() == 1
            && raw_atomic.is_empty()
            && repl_atomic.len() == 1;
        info.insert(
            "status".to_string(),
            Json::Str(if v_ok { "verified" } else { "unverified" }.to_string()),
        );
        return PatchOutcome { ok: v_ok, info: Json::Obj(info) };
    }

    if raw_cpu.is_empty() && raw_atomic.is_empty() {
        info.insert("status".to_string(), Json::Str("already_patched".to_string()));
        return PatchOutcome { ok: true, info: Json::Obj(info) };
    }

    if !opts.dry_run {
        for &start in &raw_cpu {
            data[start..start + REPLACEMENT_CPU.len()].copy_from_slice(&REPLACEMENT_CPU);
        }
        for &start in &raw_atomic {
            data[start + 8..start + 8 + atomic_patched_bytes.len()]
                .copy_from_slice(atomic_patched_bytes);
        }
        info.insert("status".to_string(), Json::Str("patched".to_string()));
    } else {
        info.insert("status".to_string(), Json::Str("dry_run".to_string()));
    }

    PatchOutcome { ok: true, info: Json::Obj(info) }
}
