pub mod faccessat;
pub mod fchmodat;
pub mod pidfd;

use std::collections::BTreeMap;

use agy_common::json::Json;

use crate::engine::byte_replacer::{count_non_overlapping, find_subslice};
use crate::engine::pclntab_scanner;
use crate::engine::reporter::hex_offsets;
use crate::engine::{ElfContext, PatchOptions, PatchOutcome};

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum BodyMatch {
    Patch { rel_off: usize, c_old: usize, c_new: usize },
    Already { rel_off: usize, c_old: usize, c_new: usize },
    Ambiguous { c_old: usize, c_new: usize },
}

pub(crate) fn patch_movz_in_body(body: &[u8], old_imm: u32, new_imm: u32) -> BodyMatch {
    let (Ok(old_enc), Ok(new_enc)) = (
        pclntab_scanner::encode_movz_x0(old_imm),
        pclntab_scanner::encode_movz_x0(new_imm),
    ) else {
        return BodyMatch::Ambiguous { c_old: 0, c_new: 0 };
    };
    let c_old = count_non_overlapping(body, &old_enc);
    let c_new = count_non_overlapping(body, &new_enc);

    if c_old == 1 && c_new == 0 {
        let rel_off = find_subslice(body, &old_enc).unwrap_or(0);
        return BodyMatch::Patch { rel_off, c_old, c_new };
    }
    if c_old == 0 && c_new >= 1 {
        let rel_off = find_subslice(body, &new_enc).unwrap_or(0);
        return BodyMatch::Already { rel_off, c_old, c_new };
    }
    BodyMatch::Ambiguous { c_old, c_new }
}

/// Shared fail-closed Go syscall retargeting implementation for `faccessat` and `fchmodat`.
pub(crate) fn apply_movz_syscall_retarget(
    data: &mut [u8],
    ctx: &mut ElfContext,
    opts: PatchOptions,
    name: &str,
    func_name: &str,
    old_imm: u32,
    new_imm: u32,
) -> PatchOutcome {
    if ctx.is_empty() {
        let mut info = BTreeMap::new();
        info.insert("name".to_string(), Json::Str(name.to_string()));
        info.insert("error".to_string(), Json::Str("no_elf_found".to_string()));
        info.insert(
            "status".to_string(),
            Json::Str(if opts.verify { "unverified" } else { "no_elf_found" }.to_string()),
        );
        return PatchOutcome { ok: false, info: Json::Obj(info) };
    }

    let mut patch_offsets: Vec<usize> = Vec::new();
    let mut already_offsets: Vec<usize> = Vec::new();
    let mut ok = true;
    let mut error: Option<String> = None;
    let mut go_elf_count = 0usize;

    for region in &mut ctx.regions {
        let base = region.base;
        let region_end = region.region_end;

        if region.text_section.is_none() {
            if base == 0 {
                ok = false;
                error = Some("missing_text_section".to_string());
            }
            continue;
        }
        if region.pclntab.is_none() {
            if base == 0 {
                ok = false;
                error = Some("missing_pclntab".to_string());
            }
            continue;
        }

        go_elf_count += 1;
        let found = region.find_function(data, func_name);
        let (entry_off, size) = match found {
            Some(f) => f,
            None => {
                if base == 0 && !opts.allow_missing {
                    ok = false;
                    error = Some("missing_signature".to_string());
                }
                continue;
            }
        };

        if size == 0 {
            ok = false;
            error = Some("invalid_function_size".to_string());
            continue;
        }

        let text_start = match region.resolve_text_start(data) {
            Some(t) => t,
            None => {
                ok = false;
                error = Some("missing_text_section".to_string());
                continue;
            }
        };

        let start = match text_start.checked_add(entry_off) {
            Some(s) => s,
            None => {
                ok = false;
                error = Some("invalid_function_bounds".to_string());
                continue;
            }
        };
        let end = match start.checked_add(size) {
            Some(e) if e <= region_end && e <= data.len() => e,
            _ => {
                ok = false;
                error = Some("invalid_function_bounds".to_string());
                continue;
            }
        };

        match patch_movz_in_body(&data[start..end], old_imm, new_imm) {
            BodyMatch::Patch { rel_off, .. } => {
                patch_offsets.push(start + rel_off);
            }
            BodyMatch::Already { rel_off, .. } => {
                already_offsets.push(start + rel_off);
            }
            BodyMatch::Ambiguous { c_old, c_new } => {
                ok = false;
                error = Some(format!("ambiguous_site_old{}_new{}", c_old, c_new));
            }
        }
    }

    if go_elf_count == 0 {
        ok = false;
        if error.is_none() {
            error = Some("missing_text_or_pclntab".to_string());
        }
    }

    let mut info = BTreeMap::new();
    info.insert("name".to_string(), Json::Str(name.to_string()));
    info.insert("patched_sites".to_string(), hex_offsets(&patch_offsets));
    info.insert("already_sites".to_string(), hex_offsets(&already_offsets));
    if let Some(ref err_msg) = error {
        info.insert("error".to_string(), Json::Str(err_msg.clone()));
    }

    let total = patch_offsets.len() + already_offsets.len();

    if !ok {
        let status = if opts.verify {
            "unverified".to_string()
        } else {
            error.unwrap_or_else(|| "failed".to_string())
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
        let v_ok = patch_offsets.is_empty() && !already_offsets.is_empty();
        info.insert(
            "status".to_string(),
            Json::Str(if v_ok { "verified" } else { "unverified" }.to_string()),
        );
        return PatchOutcome { ok: v_ok, info: Json::Obj(info) };
    }

    if opts.dry_run {
        let status = if !patch_offsets.is_empty() {
            "dry_run"
        } else {
            "already_patched"
        };
        info.insert("status".to_string(), Json::Str(status.to_string()));
        return PatchOutcome { ok: true, info: Json::Obj(info) };
    }

    if !patch_offsets.is_empty() {
        let Ok(new_enc) = pclntab_scanner::encode_movz_x0(new_imm) else {
            info.insert("status".to_string(), Json::Str("invalid_immediate".to_string()));
            return PatchOutcome { ok: false, info: Json::Obj(info) };
        };
        for &file_off in &patch_offsets {
            data[file_off..file_off + 4].copy_from_slice(&new_enc);
        }
        info.insert("status".to_string(), Json::Str("patched".to_string()));
    } else {
        info.insert("status".to_string(), Json::Str("already_patched".to_string()));
    }

    PatchOutcome { ok: true, info: Json::Obj(info) }
}
