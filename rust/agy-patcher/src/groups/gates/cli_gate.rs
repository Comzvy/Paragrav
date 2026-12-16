//! `cli_gate` — Patches CLI gate checks: `ldrb w1, [x0, #8]` -> `mov w1, #1` (`21 00 80 52`).
//!
//! 1:1 port of `modules/patches/groups/gates/cli_gate.py` using a zero-regex
//! anchored byte matcher with 100% identical match semantics.

use std::collections::BTreeMap;

use agy_common::json::Json;

use crate::engine::byte_replacer::find_subslice_in;
use crate::engine::reporter::hex_offsets;
use crate::engine::{PatchOptions, PatchOutcome};

pub const CLI_TAIL: &[u8; 8] = b"\xe1\x03\x40\xb2\x01\x20\x00\x39";
pub const RAW_PREFIX: &[u8; 4] = b"\x01\x20\x40\x39";
pub const REPL_CLI: &[u8; 4] = b"\x21\x00\x80\x52";
pub const EXPECTED_COUNT: usize = 2;

/// Anchored byte scan matching:
/// - raw:     `\x01\x20\x40\x39 <3 any bytes> \x37` + `CLI_TAIL`
/// - patched: `\x21\x00\x80\x52 <3 any bytes> \x37` + `CLI_TAIL`
pub fn scan(data: &[u8]) -> (Vec<usize>, Vec<usize>) {
    let mut raw = Vec::new();
    let mut pat = Vec::new();

    let mut pos = 0usize;
    while let Some(tail_pos) = find_subslice_in(data, CLI_TAIL, pos, data.len()) {
        if tail_pos >= 8 && data[tail_pos - 1] == 0x37 {
            let start = tail_pos - 8;
            let prefix = &data[start..start + 4];
            if prefix == RAW_PREFIX {
                raw.push(start);
            } else if prefix == REPL_CLI {
                pat.push(start);
            }
        }
        pos = tail_pos + CLI_TAIL.len();
    }

    (raw, pat)
}

pub fn apply(data: &mut [u8], opts: PatchOptions) -> PatchOutcome {
    let (raw, pat) = scan(data);
    let total = raw.len() + pat.len();

    let mut info = BTreeMap::new();
    info.insert("name".to_string(), Json::Str("cli_gate".to_string()));
    info.insert("expected".to_string(), Json::Num(EXPECTED_COUNT as f64));
    info.insert("raw_count".to_string(), Json::Num(raw.len() as f64));
    info.insert("patched_count".to_string(), Json::Num(pat.len() as f64));
    info.insert("raw_offsets".to_string(), hex_offsets(&raw));
    info.insert("patched_offsets".to_string(), hex_offsets(&pat));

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
        let ok = raw.is_empty() && pat.len() == EXPECTED_COUNT;
        info.insert(
            "status".to_string(),
            Json::Str(if ok { "verified" } else { "unverified" }.to_string()),
        );
        return PatchOutcome { ok, info: Json::Obj(info) };
    }

    if raw.is_empty() {
        info.insert("status".to_string(), Json::Str("already_patched".to_string()));
        return PatchOutcome { ok: true, info: Json::Obj(info) };
    }

    if !opts.dry_run {
        for &off in &raw {
            data[off..off + REPL_CLI.len()].copy_from_slice(REPL_CLI);
        }
        info.insert("status".to_string(), Json::Str("patched".to_string()));
    } else {
        info.insert("status".to_string(), Json::Str("dry_run".to_string()));
    }

    PatchOutcome { ok: true, info: Json::Obj(info) }
}
