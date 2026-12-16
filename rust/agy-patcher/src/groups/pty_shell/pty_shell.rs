//! `pty_shell` — Length-preserving PTY shell patch: `/bin/bash` -> `/bin///sh` (9 bytes).
//!
//! 1:1 port of `modules/patches/groups/pty_shell/pty_shell.py`.

use std::collections::BTreeMap;

use agy_common::json::Json;

use crate::engine::byte_replacer::find_offsets;
use crate::engine::reporter::hex_offsets;
use crate::engine::{PatchOptions, PatchOutcome};

pub const TARGET: &[u8; 9] = b"/bin/bash";
pub const REPLACEMENT: &[u8; 9] = b"/bin///sh";
pub const EXPECTED_COUNT: usize = 1;

pub fn scan(data: &[u8]) -> (Vec<usize>, Vec<usize>) {
    let clean = find_offsets(data, TARGET);
    let repl = find_offsets(data, REPLACEMENT);
    (clean, repl)
}

pub fn apply(data: &mut [u8], opts: PatchOptions) -> PatchOutcome {
    let (clean, repl) = scan(data);
    let total = clean.len() + repl.len();

    let mut info = BTreeMap::new();
    info.insert("name".to_string(), Json::Str("pty_shell".to_string()));
    info.insert("expected".to_string(), Json::Num(EXPECTED_COUNT as f64));
    info.insert("clean_count".to_string(), Json::Num(clean.len() as f64));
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
