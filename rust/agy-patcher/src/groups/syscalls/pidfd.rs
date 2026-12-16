//! `pidfd` — Prevents Android 10 (API 29) seccomp `SIGSYS` on `SYS_pidfd_open` (434):
//! Replaces `BL ...` after `MOVZ X0, #434` inside `internal/syscall/unix.PidFDOpen`
//! with `MOVZ X2, #38` (`ENOSYS`) so Go gracefully handles `pidfd_open` as unsupported.
//!
//! 1:1 port of `modules/patches/groups/syscalls/pidfd.py`.

use std::collections::BTreeMap;

use agy_common::json::Json;

use crate::engine::elf_scanner::read_u32_le;
use crate::engine::pclntab_scanner;
use crate::engine::reporter::hex_offsets;
use crate::engine::{ElfContext, PatchOptions, PatchOutcome};

pub const FUNC_NAME: &str = "internal/syscall/unix.PidFDOpen";
pub const PIDFD_OPEN_IMM: u32 = 434;
pub const ENOSYS_IMM: u32 = 38;

pub const MOVZ_X0_434: u32 = 0xD280_3640;
pub const MOVZ_X2_ENOSYS: u32 = 0xD280_04C2;
pub const BL_MASK: u32 = 0xFC00_0000;
pub const BL_VAL: u32 = 0x9400_0000;
pub const CBZ_X2_MASK: u32 = 0xFF00_001F;
pub const CBZ_X2_VAL: u32 = 0xB400_0002;

/// Scan function instructions for clean and already-patched `PidFDOpen` syscall sites.
pub fn scan_in_body(body: &[u8], start_off: usize) -> (Vec<usize>, Vec<usize>) {
    let mut clean_offs = Vec::new();
    let mut already_offs = Vec::new();
    let nwords = body.len() / 4;
    if nwords < 3 {
        return (clean_offs, already_offs);
    }

    for i in 0..(nwords - 2) {
        let w0 = read_u32_le(body, i * 4).unwrap_or(0);
        let w1 = read_u32_le(body, (i + 1) * 4).unwrap_or(0);
        let w2 = read_u32_le(body, (i + 2) * 4).unwrap_or(0);
        if w0 == MOVZ_X0_434 && (w2 & CBZ_X2_MASK) == CBZ_X2_VAL {
            let site_off = start_off + (i + 1) * 4;
            if (w1 & BL_MASK) == BL_VAL {
                clean_offs.push(site_off);
            } else if w1 == MOVZ_X2_ENOSYS {
                already_offs.push(site_off);
            }
        }
    }

    (clean_offs, already_offs)
}

pub fn apply_with_context(
    data: &mut [u8],
    ctx: &mut ElfContext,
    opts: PatchOptions,
) -> PatchOutcome {
    if ctx.is_empty() {
        let mut info = BTreeMap::new();
        info.insert("name".to_string(), Json::Str("pidfd".to_string()));
        info.insert("error".to_string(), Json::Str("no_elf_found".to_string()));
        return PatchOutcome { ok: false, info: Json::Obj(info) };
    }

    let mut patched_sites: Vec<usize> = Vec::new();
    let mut already_sites: Vec<usize> = Vec::new();
    let mut ok = true;

    for region in &mut ctx.regions {
        let limit = region.region_end.min(data.len());
        if region.text_section.is_none() || region.pclntab.is_none() {
            continue;
        }
        let found = match region.find_function(data, FUNC_NAME) {
            Some(f) => f,
            None => continue,
        };
        let (entry_off, size) = found;
        if size == 0 {
            ok = false;
            continue;
        }
        let text_start = match region.resolve_text_start(data) {
            Some(t) => t,
            None => {
                ok = false;
                continue;
            }
        };
        let start = match text_start.checked_add(entry_off) {
            Some(s) => s,
            None => {
                ok = false;
                continue;
            }
        };
        let end = match start.checked_add(size) {
            Some(e) if e <= limit => e,
            _ => {
                ok = false;
                continue;
            }
        };

        let (clean_offs, already_offs) = scan_in_body(&data[start..end], start);
        if clean_offs.len() + already_offs.len() > 1 {
            ok = false;
        }
        patched_sites.extend(clean_offs);
        already_sites.extend(already_offs);
    }

    let total = patched_sites.len() + already_sites.len();
    let mut info = BTreeMap::new();
    info.insert("name".to_string(), Json::Str("pidfd".to_string()));
    info.insert("patched_sites".to_string(), hex_offsets(&patched_sites));
    info.insert("already_sites".to_string(), hex_offsets(&already_sites));

    if !ok || total > 1 {
        let status = if total > 1 {
            format!("unexpected_count_{}", total)
        } else {
            "invalid_function_bounds".to_string()
        };
        info.insert("status".to_string(), Json::Str(status));
        return PatchOutcome { ok: false, info: Json::Obj(info) };
    }

    if total == 0 {
        if opts.verify {
            info.insert("status".to_string(), Json::Str("unverified".to_string()));
            return PatchOutcome { ok: false, info: Json::Obj(info) };
        }
        if opts.allow_missing {
            info.insert("status".to_string(), Json::Str("skipped_missing".to_string()));
            return PatchOutcome { ok: true, info: Json::Obj(info) };
        }
        info.insert("status".to_string(), Json::Str("missing_signature".to_string()));
        return PatchOutcome { ok: false, info: Json::Obj(info) };
    }

    if opts.verify {
        let v_ok = patched_sites.is_empty() && already_sites.len() == 1;
        info.insert(
            "status".to_string(),
            Json::Str(if v_ok { "verified" } else { "unverified" }.to_string()),
        );
        return PatchOutcome { ok: v_ok, info: Json::Obj(info) };
    }

    if patched_sites.is_empty() {
        info.insert("status".to_string(), Json::Str("already_patched".to_string()));
        return PatchOutcome { ok: true, info: Json::Obj(info) };
    }

    if opts.dry_run {
        info.insert("status".to_string(), Json::Str("dry_run".to_string()));
        return PatchOutcome { ok: true, info: Json::Obj(info) };
    }

    let repl = pclntab_scanner::encode_movz(2, ENOSYS_IMM).expect("valid MOVZ X2, #38");
    for &file_off in &patched_sites {
        data[file_off..file_off + 4].copy_from_slice(&repl);
    }
    info.insert("status".to_string(), Json::Str("patched".to_string()));
    PatchOutcome { ok: true, info: Json::Obj(info) }
}

pub fn apply(data: &mut [u8], opts: PatchOptions) -> PatchOutcome {
    let mut ctx = ElfContext::scan(data);
    apply_with_context(data, &mut ctx, opts)
}
