//! `sigill_handler` — Preserves `LD_PRELOAD` `SIGILL` handler for `liblse_compat.so`
//! by skipping Go `rt_sigaction` for `SIGILL` (4).
//!
//! 1:1 port of `modules/patches/groups/sigill/sigill_handler.py`.

use std::collections::BTreeMap;

use agy_common::json::Json;

use crate::engine::byte_replacer::find_offsets;
use crate::engine::reporter::hex_offsets;
use crate::engine::{PatchOptions, PatchOutcome};

pub const TARGET: [u8; 32] = [
    0xe0, 0x07, 0x40, 0xf9, 0xe1, 0x0b, 0x40, 0xf9, 0xe2, 0x0f, 0x40, 0xf9, 0xe3, 0x13, 0x40,
    0xf9, 0xc8, 0x10, 0x80, 0xd2, 0x01, 0x00, 0x00, 0xd4, 0xe0, 0x2b, 0x00, 0xb9, 0xc0, 0x03,
    0x5f, 0xd6,
];

pub const REPLACEMENT: [u8; 32] = [
    0xe0, 0x87, 0x40, 0xa9, 0xe2, 0x8f, 0x41, 0xa9, 0x1f, 0x10, 0x00, 0xf1, 0xc8, 0x10, 0x80,
    0xd2, 0x40, 0x00, 0x00, 0x54, 0x01, 0x00, 0x00, 0xd4, 0xff, 0x2b, 0x00, 0xb9, 0xc0, 0x03,
    0x5f, 0xd6,
];

pub const EXPECTED_COUNT: usize = 1;

pub fn apply(data: &mut [u8], opts: PatchOptions) -> PatchOutcome {
    let raw_offsets = find_offsets(data, &TARGET);
    let pat_offsets = find_offsets(data, &REPLACEMENT);

    let total = raw_offsets.len() + pat_offsets.len();
    let mut info = BTreeMap::new();
    info.insert("name".to_string(), Json::Str("sigill".to_string()));
    info.insert("expected".to_string(), Json::Num(EXPECTED_COUNT as f64));
    info.insert("raw_count".to_string(), Json::Num(raw_offsets.len() as f64));
    info.insert(
        "patched_count".to_string(),
        Json::Num(pat_offsets.len() as f64),
    );
    info.insert("raw_offsets".to_string(), hex_offsets(&raw_offsets));
    info.insert("patched_offsets".to_string(), hex_offsets(&pat_offsets));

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
        let ok = raw_offsets.is_empty() && pat_offsets.len() == EXPECTED_COUNT;
        info.insert(
            "status".to_string(),
            Json::Str(if ok { "verified" } else { "unverified" }.to_string()),
        );
        return PatchOutcome { ok, info: Json::Obj(info) };
    }

    if raw_offsets.is_empty() {
        info.insert("status".to_string(), Json::Str("already_patched".to_string()));
        return PatchOutcome { ok: true, info: Json::Obj(info) };
    }

    if !opts.dry_run {
        for &off in &raw_offsets {
            data[off..off + REPLACEMENT.len()].copy_from_slice(&REPLACEMENT);
        }
        info.insert("status".to_string(), Json::Str("patched".to_string()));
    } else {
        info.insert("status".to_string(), Json::Str("dry_run".to_string()));
    }

    PatchOutcome { ok: true, info: Json::Obj(info) }
}
