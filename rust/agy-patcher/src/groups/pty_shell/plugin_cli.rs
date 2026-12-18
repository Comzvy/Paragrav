//! `plugin_cli` — Fixes plugin CLI execution and proxy propagation on Android:
//! 1. Sub-patch A (`os.executable`): rewrites the `/proc/self/exe` string literal
//!    referenced via `ADRP+ADD` in `os.executable` to `runtime/agy-ex` (14 bytes).
//! 2. Sub-patch B (`plugincli.ignoreCommandProxy`): patches the prologue (`0xF9400B90`)
//!    to `RET` (`0xD65F03C0`) so loopback proxy env vars are preserved.
//!
//! 1:1 port of `modules/patches/groups/pty_shell/plugin_cli.py`.

use std::collections::BTreeMap;

use agy_common::json::Json;

use crate::engine::elf_scanner::{self, read_u32_le};
use crate::engine::reporter::hex_offsets;
use crate::engine::{ElfContext, PatchOptions, PatchOutcome};

pub const EXEC_FUNC: &str = "os.executable";
pub const EXEC_TARGET: &[u8; 14] = b"/proc/self/exe";
pub const EXEC_REPL: &[u8; 14] = b"runtime/agy-ex";

pub const PROXY_FUNC: &str =
    "google3/third_party/jetski/language_server/plugincli/plugincli.ignoreCommandProxy";
pub const PROXY_CLEAN_INSN: u32 = 0xF940_0B90;
pub const PROXY_RET_INSN: u32 = 0xD65F_03C0;

pub const ADRP_MASK: u32 = 0x9F00_0000;
pub const ADRP_VAL: u32 = 0x9000_0000;
pub const ADD_IMM_MASK: u32 = 0xFFC0_0000;
pub const ADD_IMM_VAL: u32 = 0x9100_0000;

/// Decode an AArch64 `ADRP` + unshifted `ADD` immediate pair into a target virtual address.
pub fn decode_adrp_add(pc_vaddr: u64, w_adrp: u32, w_add: u32) -> Option<u64> {
    if (w_adrp & ADRP_MASK) != ADRP_VAL || (w_add & ADD_IMM_MASK) != ADD_IMM_VAL {
        return None;
    }
    let rd_adrp = w_adrp & 0x1F;
    let rn_add = (w_add >> 5) & 0x1F;
    if rd_adrp == 31 || rd_adrp != rn_add {
        return None;
    }

    let immlo = ((w_adrp >> 29) & 0x3) as i64;
    let immhi = ((w_adrp >> 5) & 0x7_FFFF) as i64;
    let mut imm21 = (immhi << 2) | immlo;
    if (imm21 & (1 << 20)) != 0 {
        imm21 -= 1 << 21;
    }

    let page = (pc_vaddr & !0xFFFu64).wrapping_add((imm21 << 12) as u64);
    let imm12 = ((w_add >> 10) & 0xFFF) as u64;
    Some(page.wrapping_add(imm12))
}

pub fn apply_with_context(
    data: &mut [u8],
    ctx: &mut ElfContext,
    opts: PatchOptions,
) -> PatchOutcome {
    if ctx.is_empty() {
        let mut info = BTreeMap::new();
        info.insert("name".to_string(), Json::Str("plugin_cli".to_string()));
        info.insert("error".to_string(), Json::Str("no_elf_found".to_string()));
        return PatchOutcome { ok: false, info: Json::Obj(info) };
    }

    let mut exec_clean: Vec<usize> = Vec::new();
    let mut exec_patched: Vec<usize> = Vec::new();
    let mut proxy_clean: Vec<usize> = Vec::new();
    let mut proxy_patched: Vec<usize> = Vec::new();
    let mut ok = true;

    for region in &mut ctx.regions {
        let base = region.base;
        let limit = region.region_end.min(data.len());
        let text_off = match region.text_section {
            Some((off, _)) => off,
            None => continue,
        };
        if region.pclntab.is_none() {
            continue;
        }
        let text_start = match region.resolve_text_start(data) {
            Some(t) => t,
            None => continue,
        };
        let text_sh_addr = elf_scanner::find_section(&region.sections, b".text").map(|s| s.addr);

        if let (Some((entry_off, size)), Some(text_sh_addr)) =
            (region.find_function(data, EXEC_FUNC), text_sh_addr)
        {
            let fn_end = text_start
                .checked_add(entry_off)
                .and_then(|s| s.checked_add(size));
            if size < 8 || fn_end.is_none_or(|e| e > limit) {
                ok = false;
            } else {
                let start = text_start + entry_off;
                let nwords = size / 4;
                if nwords >= 2 {
                    for i in 0..(nwords - 1) {
                        let pc_file = start + i * 4;
                        let Some(rel_pc) = pc_file.checked_sub(text_off) else {
                            continue;
                        };
                        let pc_vaddr = text_sh_addr.wrapping_add(rel_pc as u64);
                        let w0 = read_u32_le(data, pc_file).unwrap_or(0);
                        let w1 = read_u32_le(data, pc_file + 4).unwrap_or(0);
                        let target_va = match decode_adrp_add(pc_vaddr, w0, w1) {
                            Some(va) => va,
                            None => continue,
                        };
                        let target_off =
                            match elf_scanner::vaddr_to_offset(&region.sections, base, target_va) {
                                Some(off) => off,
                                None => continue,
                            };
                        if target_off < base
                            || target_off
                                .checked_add(EXEC_TARGET.len())
                                .is_none_or(|e| e > limit)
                        {
                            continue;
                        }
                        let chunk = &data[target_off..target_off + EXEC_TARGET.len()];
                        if chunk == EXEC_TARGET && !exec_clean.contains(&target_off) {
                            exec_clean.push(target_off);
                        } else if chunk == EXEC_REPL && !exec_patched.contains(&target_off) {
                            exec_patched.push(target_off);
                        }
                    }
                }
            }
        }

        if let Some((entry_off, size)) = region.find_function(data, PROXY_FUNC) {
            let fn_end = text_start
                .checked_add(entry_off)
                .and_then(|s| s.checked_add(4));
            if size < 4 || fn_end.is_none_or(|e| e > limit) {
                ok = false;
            } else {
                let fn_off = text_start + entry_off;
                let w0 = read_u32_le(data, fn_off).unwrap_or(0);
                if w0 == PROXY_CLEAN_INSN {
                    proxy_clean.push(fn_off);
                } else if w0 == PROXY_RET_INSN {
                    proxy_patched.push(fn_off);
                }
            }
        }
    }

    let exec_total = exec_clean.len() + exec_patched.len();
    let proxy_total = proxy_clean.len() + proxy_patched.len();

    let mut info = BTreeMap::new();
    info.insert("name".to_string(), Json::Str("plugin_cli".to_string()));
    info.insert("exec_clean".to_string(), hex_offsets(&exec_clean));
    info.insert("exec_patched".to_string(), hex_offsets(&exec_patched));
    info.insert("proxy_clean".to_string(), hex_offsets(&proxy_clean));
    info.insert("proxy_patched".to_string(), hex_offsets(&proxy_patched));

    if exec_total > 1 || proxy_total > 1 {
        info.insert(
            "status".to_string(),
            Json::Str(format!(
                "unexpected_count_exec_{}_proxy_{}",
                exec_total, proxy_total
            )),
        );
        return PatchOutcome { ok: false, info: Json::Obj(info) };
    }

    if !ok {
        info.insert(
            "status".to_string(),
            Json::Str("invalid_function_bounds".to_string()),
        );
        return PatchOutcome { ok: false, info: Json::Obj(info) };
    }

    if exec_total == 0 || proxy_total == 0 {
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
        let v_ok = exec_clean.is_empty()
            && exec_patched.len() == 1
            && proxy_clean.is_empty()
            && proxy_patched.len() == 1;
        info.insert(
            "status".to_string(),
            Json::Str(if v_ok { "verified" } else { "unverified" }.to_string()),
        );
        return PatchOutcome { ok: v_ok, info: Json::Obj(info) };
    }

    if exec_clean.is_empty() && proxy_clean.is_empty() {
        info.insert("status".to_string(), Json::Str("already_patched".to_string()));
        return PatchOutcome { ok: true, info: Json::Obj(info) };
    }

    if opts.dry_run {
        info.insert("status".to_string(), Json::Str("dry_run".to_string()));
        return PatchOutcome { ok: true, info: Json::Obj(info) };
    }

    for &off in &exec_clean {
        data[off..off + EXEC_REPL.len()].copy_from_slice(EXEC_REPL);
    }
    let ret_bytes = PROXY_RET_INSN.to_le_bytes();
    for &off in &proxy_clean {
        data[off..off + 4].copy_from_slice(&ret_bytes);
    }

    info.insert("status".to_string(), Json::Str("patched".to_string()));
    PatchOutcome { ok: true, info: Json::Obj(info) }
}

pub fn apply(data: &mut [u8], opts: PatchOptions) -> PatchOutcome {
    let mut ctx = ElfContext::scan(data);
    apply_with_context(data, &mut ctx, opts)
}
