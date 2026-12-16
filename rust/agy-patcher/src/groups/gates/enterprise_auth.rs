//! `enterprise_auth` — Patches `authclient.(*PersonalAuthValidator).Validate` gate:
//! - v2.40.0-v2.41.1 (`x3`/`w4`): `ldrb w4, [x3, #8]; tbz w4, #0, ...` -> `mov w4, #1; strb w4, [x3, #8]`
//! - <=v2.39.0 (`x0`/`w3`): `ldrb w3, [x0, #8]; tbz w3, #0, ...` -> `mov w3, #1; strb w3, [x0, #8]`
//!
//! 1:1 port of `modules/patches/groups/gates/enterprise_auth.py` using zero-regex
//! anchored byte matchers with identical greedy non-overlapping match semantics.

use std::collections::{BTreeMap, HashSet};

use agy_common::json::Json;

use crate::engine::byte_replacer::find_subslice_in;
use crate::engine::reporter::hex_offsets;
use crate::engine::{PatchOptions, PatchOutcome};

pub const ANCHOR_V240: &[u8; 4] = b"\x64\x14\x06\xa9";
pub const RAW_LDRB_V240: &[u8; 4] = b"\x64\x20\x40\x39";
pub const REPL_MGR_V240: &[u8; 8] = b"\x24\x00\x80\x52\x64\x20\x00\x39";

pub const ANCHOR_V239: &[u8; 4] = b"\x03\x10\x06\xa9";
pub const RAW_LDRB_V239: &[u8; 4] = b"\x03\x20\x40\x39";
pub const REPL_MGR_V239: &[u8; 8] = b"\x23\x00\x80\x52\x03\x20\x00\x39";

pub const EXPECTED_COUNT: usize = 1;

struct AuthVariant {
    anchor: &'static [u8; 4],
    raw_ldrb: &'static [u8; 4],
    tbz_reg_low5: u8,
    repl: &'static [u8; 8],
}

const VARIANTS: [AuthVariant; 2] = [
    AuthVariant {
        anchor: ANCHOR_V240,
        raw_ldrb: RAW_LDRB_V240,
        tbz_reg_low5: 0x04,
        repl: REPL_MGR_V240,
    },
    AuthVariant {
        anchor: ANCHOR_V239,
        raw_ldrb: RAW_LDRB_V239,
        tbz_reg_low5: 0x03,
        repl: REPL_MGR_V239,
    },
];

/// Scan a single variant's raw or patched regex-equivalent anchored pattern:
/// `<8-byte prefix> (?:....){1,2} <4-byte anchor>` (greedy non-overlapping).
fn scan_variant_matches(
    data: &[u8],
    anchor: &[u8; 4],
    prefix_matches: impl Fn(&[u8]) -> bool,
) -> Vec<usize> {
    let mut candidates: Vec<usize> = Vec::new();
    let mut pos = 0usize;
    while let Some(anchor_pos) = find_subslice_in(data, anchor, pos, data.len()) {
        // Two possible gaps before anchor: 8 bytes (start = anchor_pos - 16) or 4 bytes (anchor_pos - 12).
        for back in [16usize, 12usize] {
            if anchor_pos >= back {
                let start = anchor_pos - back;
                if prefix_matches(&data[start..start + 8]) {
                    candidates.push(start);
                }
            }
        }
        pos = anchor_pos + anchor.len();
    }

    candidates.sort_unstable();
    candidates.dedup();

    let mut out = Vec::new();
    let mut next_allowed = 0usize;
    for start in candidates {
        if start < next_allowed {
            continue;
        }
        // Greedy `(?:....){1,2}`: prefer 20-byte match if anchor is at start + 16, else 16-byte match.
        let match_end = if start + 20 <= data.len() && &data[start + 16..start + 20] == anchor {
            start + 20
        } else {
            start + 16
        };
        out.push(start);
        next_allowed = match_end;
    }
    out
}

pub fn scan(data: &[u8]) -> (Vec<(usize, &'static [u8; 8])>, Vec<usize>) {
    let mut raw: Vec<(usize, &'static [u8; 8])> = Vec::new();
    let mut pat: Vec<usize> = Vec::new();
    let mut seen_raw: HashSet<usize> = HashSet::new();
    let mut seen_pat: HashSet<usize> = HashSet::new();

    for v in &VARIANTS {
        let raw_hits = scan_variant_matches(data, v.anchor, |p| {
            &p[0..4] == v.raw_ldrb && (p[4] & 0x1F) == v.tbz_reg_low5 && p[7] == 0x36
        });
        for off in raw_hits {
            if seen_raw.insert(off) {
                raw.push((off, v.repl));
            }
        }

        let pat_hits = scan_variant_matches(data, v.anchor, |p| p == v.repl);
        for off in pat_hits {
            if seen_pat.insert(off) {
                pat.push(off);
            }
        }
    }

    (raw, pat)
}

pub fn apply(data: &mut [u8], opts: PatchOptions) -> PatchOutcome {
    let (raw, pat) = scan(data);
    let total = raw.len() + pat.len();
    let raw_offs: Vec<usize> = raw.iter().map(|&(off, _)| off).collect();

    let mut info = BTreeMap::new();
    info.insert(
        "name".to_string(),
        Json::Str("enterprise_auth_gate".to_string()),
    );
    info.insert("expected".to_string(), Json::Num(EXPECTED_COUNT as f64));
    info.insert("raw_count".to_string(), Json::Num(raw.len() as f64));
    info.insert("patched_count".to_string(), Json::Num(pat.len() as f64));
    info.insert("raw_offsets".to_string(), hex_offsets(&raw_offs));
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
        for &(off, repl) in &raw {
            data[off..off + repl.len()].copy_from_slice(repl);
        }
        info.insert("status".to_string(), Json::Str("patched".to_string()));
    } else {
        info.insert("status".to_string(), Json::Str("dry_run".to_string()));
    }

    PatchOutcome { ok: true, info: Json::Obj(info) }
}
