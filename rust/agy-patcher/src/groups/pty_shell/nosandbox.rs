//! `nosandbox` — Disables desktop Linux `exebox`/`sbox` terminal sandboxing on Android:
//! 1. Forces `b.cfg.NoSandbox = true` inside `exebox.newBox` and branches to `exebox.(*Box).init`
//!    (all 4 variants: v240, v238, v234, v233).
//! 2. Forces `RunCommandHandler.isSandboxEnabled` to return `false` (`mov x0, xzr`)
//!    (both variants: v234, v233).
//!
//! 1:1 port of `modules/patches/groups/pty_shell/nosandbox.py`.

use std::collections::{BTreeMap, HashSet};

use agy_common::json::Json;

use crate::engine::byte_replacer::find_offsets;
use crate::engine::reporter::hex_offsets;
use crate::engine::{PatchOptions, PatchOutcome};

// 1. exebox.newBox variants
pub const EXEBOX_CLEAN_V240: [u8; 28] = [
    0xe1, 0x43, 0x00, 0xf9, 0xe1, 0x03, 0x40, 0xb2, 0xe1, 0x9f, 0x00, 0x39, 0x00, 0x00, 0x40,
    0xf9, 0xe3, 0x03, 0x00, 0x94, 0xa0, 0x13, 0x00, 0xb5, 0xe0, 0x2f, 0x40, 0xf9,
];
pub const EXEBOX_PATCHED_V240: [u8; 28] = [
    0xe1, 0x43, 0x00, 0xf9, 0xe1, 0x03, 0x40, 0xb2, 0xe1, 0x9f, 0x00, 0x39, 0x02, 0x00, 0x40,
    0xf9, 0x41, 0x00, 0x00, 0x39, 0x23, 0x00, 0x00, 0x14, 0xe0, 0x2f, 0x40, 0xf9,
];

pub const EXEBOX_CLEAN_V238: [u8; 24] = [
    0xe1, 0x43, 0x00, 0xf9, 0xe1, 0x03, 0x40, 0xb2, 0xe1, 0x9f, 0x00, 0x39, 0xac, 0x03, 0x00,
    0x94, 0xe0, 0x0e, 0x00, 0xb5, 0xe0, 0x2f, 0x40, 0xf9,
];
pub const EXEBOX_PATCHED_V238: [u8; 24] = [
    0xe1, 0x43, 0x00, 0xf9, 0xe1, 0x03, 0x40, 0xb2, 0xe1, 0x9f, 0x00, 0x39, 0x02, 0x00, 0x40,
    0xf9, 0x41, 0x00, 0x00, 0x39, 0x1c, 0x00, 0x00, 0x14,
];

pub const EXEBOX_CLEAN_V234: [u8; 24] = [
    0xe1, 0x43, 0x00, 0xf9, 0xe1, 0x03, 0x40, 0xb2, 0xe1, 0x9f, 0x00, 0x39, 0x04, 0x04, 0x00,
    0x94, 0xe0, 0x0e, 0x00, 0xb5, 0xe0, 0x2f, 0x40, 0xf9,
];
pub const EXEBOX_PATCHED_V234: [u8; 24] = [
    0xe1, 0x43, 0x00, 0xf9, 0xe1, 0x03, 0x40, 0xb2, 0xe1, 0x9f, 0x00, 0x39, 0x02, 0x00, 0x40,
    0xf9, 0x41, 0x00, 0x00, 0x39, 0x1c, 0x00, 0x00, 0x14,
];

pub const EXEBOX_CLEAN_V233: [u8; 24] = [
    0xe1, 0x43, 0x00, 0xf9, 0xe1, 0x03, 0x40, 0xb2, 0xe1, 0x9f, 0x00, 0x39, 0x6c, 0x03, 0x00,
    0x94, 0x80, 0x09, 0x00, 0xb5, 0xe0, 0x2f, 0x40, 0xf9,
];
pub const EXEBOX_PATCHED_V233: [u8; 24] = [
    0xe1, 0x43, 0x00, 0xf9, 0xe1, 0x03, 0x40, 0xb2, 0xe1, 0x9f, 0x00, 0x39, 0x02, 0x00, 0x40,
    0xf9, 0x41, 0x00, 0x00, 0x39, 0x11, 0x00, 0x00, 0x14,
];

// 2. RunCommandHandler.isSandboxEnabled variants
pub const SANDBOX_ENABLED_CLEAN_V234: [u8; 24] = [
    0x03, 0x48, 0x40, 0x39, 0x63, 0x00, 0x00, 0x36, 0x41, 0x00, 0x00, 0x37, 0xe2, 0x03, 0x1f,
    0xaa, 0xe0, 0x03, 0x02, 0xaa, 0xc0, 0x03, 0x5f, 0xd6,
];
pub const SANDBOX_ENABLED_PATCHED_V234: [u8; 24] = [
    0x03, 0x48, 0x40, 0x39, 0x63, 0x00, 0x00, 0x36, 0x41, 0x00, 0x00, 0x37, 0xe2, 0x03, 0x1f,
    0xaa, 0xe0, 0x03, 0x1f, 0xaa, 0xc0, 0x03, 0x5f, 0xd6,
];

pub const SANDBOX_ENABLED_CLEAN_V233: [u8; 32] = [
    0x03, 0x48, 0x40, 0x39, 0x63, 0x00, 0x00, 0x36, 0x42, 0x00, 0x00, 0x37, 0xe1, 0x03, 0x1f,
    0xaa, 0xe0, 0x03, 0x01, 0xaa, 0xfd, 0x83, 0x5f, 0xf8, 0xfe, 0x07, 0x44, 0xf8, 0xc0, 0x03,
    0x5f, 0xd6,
];
pub const SANDBOX_ENABLED_PATCHED_V233: [u8; 32] = [
    0x03, 0x48, 0x40, 0x39, 0x63, 0x00, 0x00, 0x36, 0x42, 0x00, 0x00, 0x37, 0xe1, 0x03, 0x1f,
    0xaa, 0xe0, 0x03, 0x1f, 0xaa, 0xfd, 0x83, 0x5f, 0xf8, 0xfe, 0x07, 0x44, 0xf8, 0xc0, 0x03,
    0x5f, 0xd6,
];

pub const EXPECTED_COUNT: usize = 2;

const PATTERNS: [(&str, &[u8], &[u8]); 6] = [
    ("exebox_newbox_v240", &EXEBOX_CLEAN_V240, &EXEBOX_PATCHED_V240),
    ("exebox_newbox_v238", &EXEBOX_CLEAN_V238, &EXEBOX_PATCHED_V238),
    ("exebox_newbox_v234", &EXEBOX_CLEAN_V234, &EXEBOX_PATCHED_V234),
    ("exebox_newbox_v233", &EXEBOX_CLEAN_V233, &EXEBOX_PATCHED_V233),
    (
        "is_sandbox_enabled_v234",
        &SANDBOX_ENABLED_CLEAN_V234,
        &SANDBOX_ENABLED_PATCHED_V234,
    ),
    (
        "is_sandbox_enabled_v233",
        &SANDBOX_ENABLED_CLEAN_V233,
        &SANDBOX_ENABLED_PATCHED_V233,
    ),
];

pub type CleanHit = (&'static str, usize, &'static [u8]);
pub type ReplHit = (&'static str, usize);

pub fn scan(data: &[u8]) -> (Vec<CleanHit>, Vec<ReplHit>) {
    let mut clean_hits = Vec::new();
    let mut repl_hits = Vec::new();
    let mut seen_clean: HashSet<usize> = HashSet::new();
    let mut seen_repl: HashSet<usize> = HashSet::new();

    for &(label, clean_sig, repl_sig) in &PATTERNS {
        for pos in find_offsets(data, clean_sig) {
            if seen_clean.insert(pos) {
                clean_hits.push((label, pos, repl_sig));
            }
        }
        for pos in find_offsets(data, repl_sig) {
            if seen_repl.insert(pos) {
                repl_hits.push((label, pos));
            }
        }
    }

    (clean_hits, repl_hits)
}

pub fn apply(data: &mut [u8], opts: PatchOptions) -> PatchOutcome {
    let (clean_hits, repl_hits) = scan(data);
    let total = clean_hits.len() + repl_hits.len();
    let clean_offs: Vec<usize> = clean_hits.iter().map(|&(_, pos, _)| pos).collect();
    let repl_offs: Vec<usize> = repl_hits.iter().map(|&(_, pos)| pos).collect();

    let mut info = BTreeMap::new();
    info.insert("name".to_string(), Json::Str("nosandbox".to_string()));
    info.insert("expected".to_string(), Json::Num(EXPECTED_COUNT as f64));
    info.insert(
        "clean_count".to_string(),
        Json::Num(clean_hits.len() as f64),
    );
    info.insert(
        "replacement_count".to_string(),
        Json::Num(repl_hits.len() as f64),
    );
    info.insert("clean_offsets".to_string(), hex_offsets(&clean_offs));
    info.insert("replacement_offsets".to_string(), hex_offsets(&repl_offs));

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
        let ok = clean_hits.is_empty() && repl_hits.len() == EXPECTED_COUNT;
        info.insert(
            "status".to_string(),
            Json::Str(if ok { "verified" } else { "unverified" }.to_string()),
        );
        return PatchOutcome { ok, info: Json::Obj(info) };
    }

    if clean_hits.is_empty() {
        info.insert("status".to_string(), Json::Str("already_patched".to_string()));
        return PatchOutcome { ok: true, info: Json::Obj(info) };
    }

    if !opts.dry_run {
        for &(_, pos, repl_sig) in &clean_hits {
            data[pos..pos + repl_sig.len()].copy_from_slice(repl_sig);
        }
        info.insert("status".to_string(), Json::Str("patched".to_string()));
    } else {
        info.insert("status".to_string(), Json::Str("dry_run".to_string()));
    }

    PatchOutcome { ok: true, info: Json::Obj(info) }
}
