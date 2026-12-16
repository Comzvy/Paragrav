//! Structured schema-1 JSON report builder using `agy_common::json` and `agy_common::time`.
//!
//! 1:1 port of `modules/patches/engine/reporter.py`.

use std::collections::BTreeMap;

use agy_common::json::Json;
use agy_common::time::now_utc_iso8601;

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct PipelineMode {
    pub verify: bool,
    pub dry_run: bool,
    pub allow_missing: bool,
    pub skip_gates: bool,
}

/// Helper for formatting offsets identically to Python's `hex(x)`.
pub fn hex_offsets(offsets: &[usize]) -> Json {
    Json::Arr(
        offsets
            .iter()
            .map(|&x| Json::Str(format!("0x{:x}", x)))
            .collect(),
    )
}

/// Build a schema-1 patch report matching `reporter.build_report`.
pub fn build_report(
    core_path: &str,
    sha256_initial: &str,
    sha256_final: &str,
    size: usize,
    group_results: Vec<Json>,
    mode: PipelineMode,
    ok: bool,
) -> Json {
    let mut core = BTreeMap::new();
    core.insert("path".to_string(), Json::Str(core_path.to_string()));
    core.insert(
        "sha256_initial".to_string(),
        Json::Str(sha256_initial.to_string()),
    );
    core.insert(
        "sha256_final".to_string(),
        Json::Str(sha256_final.to_string()),
    );
    core.insert("size".to_string(), Json::Num(size as f64));

    let mut mode_map = BTreeMap::new();
    mode_map.insert("verify".to_string(), Json::Bool(mode.verify));
    mode_map.insert("dry_run".to_string(), Json::Bool(mode.dry_run));
    mode_map.insert("allow_missing".to_string(), Json::Bool(mode.allow_missing));
    mode_map.insert("skip_gates".to_string(), Json::Bool(mode.skip_gates));

    let mut root = BTreeMap::new();
    root.insert("schema".to_string(), Json::Num(1.0));
    root.insert("core".to_string(), Json::Obj(core));
    root.insert("generated_at".to_string(), Json::Str(now_utc_iso8601()));
    root.insert("mode".to_string(), Json::Obj(mode_map));
    root.insert("ok".to_string(), Json::Bool(ok));
    root.insert("groups".to_string(), Json::Arr(group_results));

    Json::Obj(root)
}
