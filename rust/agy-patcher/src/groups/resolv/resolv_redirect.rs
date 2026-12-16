//! `resolv_redirect` — Relative resolver path patch:
//! `/etc/resolv.conf` -> `etc//resolv.conf` (length 16 in-place), rejecting matches
//! adjacent to `/`, `.`, or `\`.
//!
//! 1:1 port of `modules/patches/groups/resolv/resolv_redirect.py`.

use std::collections::BTreeMap;

use agy_common::json::Json;

use crate::engine::byte_replacer::{find_offsets, find_subslice_in};
use crate::engine::reporter::hex_offsets;
use crate::engine::{PatchOptions, PatchOutcome};

pub const TARGET: &[u8; 16] = b"/etc/resolv.conf";
pub const REPLACEMENT: &[u8; 16] = b"etc//resolv.conf";
pub const ADJACENT_REJECT: &[u8; 3] = b"/.\\";
pub const EXPECTED_COUNT: usize = 1;

pub fn scan(data: &[u8]) -> (Vec<usize>, Vec<usize>, Vec<usize>) {
    let mut clean = Vec::new();
    let mut rejected = Vec::new();
    let mut pos = 0usize;
    while let Some(hit) = find_subslice_in(data, TARGET, pos, data.len()) {
        let prev_adj = hit > 0 && ADJACENT_REJECT.contains(&data[hit - 1]);
        let next_idx = hit + TARGET.len();
        let next_adj = next_idx < data.len() && ADJACENT_REJECT.contains(&data[next_idx]);
        if prev_adj || next_adj {
            rejected.push(hit);
        } else {
            clean.push(hit);
        }
        pos = hit + TARGET.len();
    }

    let repl = find_offsets(data, REPLACEMENT);
    (clean, rejected, repl)
}

pub fn apply(data: &mut [u8], opts: PatchOptions) -> PatchOutcome {
    let (clean, rejected, repl) = scan(data);
    let total = clean.len() + repl.len();

    let mut info = BTreeMap::new();
    info.insert("name".to_string(), Json::Str("resolv_redirect".to_string()));
    info.insert("expected".to_string(), Json::Num(EXPECTED_COUNT as f64));
    info.insert("clean_count".to_string(), Json::Num(clean.len() as f64));
    info.insert(
        "rejected_count".to_string(),
        Json::Num(rejected.len() as f64),
    );
    info.insert(
        "replacement_count".to_string(),
        Json::Num(repl.len() as f64),
    );
    info.insert("clean_offsets".to_string(), hex_offsets(&clean));
    info.insert("replacement_offsets".to_string(), hex_offsets(&repl));

    if total == 0 {
        if opts.allow_missing {
            info.insert("status".to_string(), Json::Str("skipped_missing".to_string()));
            return PatchOutcome { ok: true, info: Json::Obj(info) };
        }
        info.insert("status".to_string(), Json::Str("missing_signature".to_string()));
        return PatchOutcome { ok: false, info: Json::Obj(info) };
    }

    if total != EXPECTED_COUNT {
        info.insert(
            "status".to_string(),
            Json::Str(format!("unexpected_count_{}", total)),
        );
        return PatchOutcome { ok: false, info: Json::Obj(info) };
    }

    if opts.verify {
        let ok = clean.is_empty() && repl.len() == EXPECTED_COUNT;
        info.insert(
            "status".to_string(),
            Json::Str(if ok { "verified" } else { "unverified" }.to_string()),
        );
        return PatchOutcome { ok, info: Json::Obj(info) };
    }

    if clean.is_empty() {
        info.insert("status".to_string(), Json::Str("already_patched".to_string()));
        return PatchOutcome { ok: true, info: Json::Obj(info) };
    }

    if !opts.dry_run {
        for &pos in &clean {
            data[pos..pos + REPLACEMENT.len()].copy_from_slice(REPLACEMENT);
        }
        info.insert("status".to_string(), Json::Str("patched".to_string()));
    } else {
        info.insert("status".to_string(), Json::Str("dry_run".to_string()));
    }

    PatchOutcome { ok: true, info: Json::Obj(info) }
}
