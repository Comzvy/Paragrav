//! `checkpoint_cap` — Removes the 256K (0x3e800) MaxTokenLimit clamp inside
//! `utils.GetCheckpointConfig` by replacing `csel x3, x3, x4, lo` with `nop`,
//! allowing large-context Pure BYOK models (e.g. 1.0M) to use full maxTokens.

use std::collections::{BTreeMap, HashSet};

use agy_common::json::Json;

use crate::engine::byte_replacer::find_offsets;
use crate::engine::reporter::hex_offsets;
use crate::engine::{PatchOptions, PatchOutcome};

/// 24-byte stack-offset-independent signature inside utils.GetCheckpointConfig:
/// `mov x4, #0xe800; movk x4, #0x3, lsl #16; cmp w3, w4;
///  mov x4, #0xe800; movk x4, #0x3, lsl #16; csel x3, x3, x4, lo`
pub const RAW: [u8; 24] = [
    0x04, 0x00, 0x9d, 0xd2, 0x64, 0x00, 0xa0, 0xf2, 0x7f, 0x00, 0x04, 0x6b,
    0x04, 0x00, 0x9d, 0xd2, 0x64, 0x00, 0xa0, 0xf2, 0x63, 0x30, 0x84, 0x9a,
];

/// Replacement (24 bytes): replaces `csel x3, x3, x4, lo` with `nop`.
pub const PATCHED: [u8; 24] = [
    0x04, 0x00, 0x9d, 0xd2, 0x64, 0x00, 0xa0, 0xf2, 0x7f, 0x00, 0x04, 0x6b,
    0x04, 0x00, 0x9d, 0xd2, 0x64, 0x00, 0xa0, 0xf2, 0x1f, 0x20, 0x03, 0xd5,
];

pub const EXPECTED_COUNT: usize = 1;

pub fn scan(data: &[u8]) -> (Vec<usize>, Vec<usize>) {
    let clean: Vec<usize> = find_offsets(data, &RAW)
        .into_iter()
        .collect::<HashSet<_>>()
        .into_iter()
        .collect();
    let repl: Vec<usize> = find_offsets(data, &PATCHED)
        .into_iter()
        .collect::<HashSet<_>>()
        .into_iter()
        .collect();
    (clean, repl)
}

pub fn apply(data: &mut [u8], opts: PatchOptions) -> PatchOutcome {
    let (clean_hits, repl_hits) = scan(data);
    let total = clean_hits.len() + repl_hits.len();

    let mut info = BTreeMap::new();
    info.insert("name".to_string(), Json::Str("checkpoint_cap".to_string()));
    info.insert("expected".to_string(), Json::Num(EXPECTED_COUNT as f64));
    info.insert("clean_count".to_string(), Json::Num(clean_hits.len() as f64));
    info.insert(
        "replacement_count".to_string(),
        Json::Num(repl_hits.len() as f64),
    );
    info.insert("clean_offsets".to_string(), hex_offsets(&clean_hits));
    info.insert("replacement_offsets".to_string(), hex_offsets(&repl_hits));

    if total == 0 {
        if opts.allow_missing {
            info.insert("status".to_string(), Json::Str("skipped_missing".to_string()));
            return PatchOutcome {
                ok: true,
                info: Json::Obj(info),
            };
        }
        info.insert("status".to_string(), Json::Str("missing_signature".to_string()));
        return PatchOutcome {
            ok: false,
            info: Json::Obj(info),
        };
    }

    if total != EXPECTED_COUNT {
        info.insert(
            "status".to_string(),
            Json::Str(format!("unexpected_count_{}", total)),
        );
        return PatchOutcome {
            ok: false,
            info: Json::Obj(info),
        };
    }

    if opts.verify {
        let ok = clean_hits.is_empty() && repl_hits.len() == EXPECTED_COUNT;
        info.insert(
            "status".to_string(),
            Json::Str(if ok { "verified" } else { "unverified" }.to_string()),
        );
        return PatchOutcome {
            ok,
            info: Json::Obj(info),
        };
    }

    if clean_hits.is_empty() {
        info.insert("status".to_string(), Json::Str("already_patched".to_string()));
        return PatchOutcome {
            ok: true,
            info: Json::Obj(info),
        };
    }

    if !opts.dry_run {
        for &pos in &clean_hits {
            data[pos..pos + PATCHED.len()].copy_from_slice(&PATCHED);
        }
        info.insert("status".to_string(), Json::Str("patched".to_string()));
    } else {
        info.insert("status".to_string(), Json::Str("dry_run".to_string()));
    }

    PatchOutcome {
        ok: true,
        info: Json::Obj(info),
    }
}
