//! Extensible Rust Feature Registry.
//!
//! New pure-logic, filesystem, crypto, parser, or protocol features can be
//! added directly as `rust/libagy_native/src/features/<name>.rs` and routed
//! here without adding new JNI entrypoints or touching C/Java boilerplate.

use agy_common::json::escape_str;

use crate::redact;
use crate::remote_util;

fn ok_str(val: &str) -> String {
    format!("{{\"ok\":true,\"result\":{}}}", escape_str(val))
}

fn err_str(msg: &str) -> String {
    format!("{{\"ok\":false,\"error\":{}}}", escape_str(msg))
}

pub fn dispatch(feature: &str, action: &str, payload: &str) -> String {
    match (feature, action) {
        ("system", "version") => ok_str(env!("CARGO_PKG_VERSION")),
        ("system", "features") => {
            "{\"ok\":true,\"result\":[\"system\",\"redact\",\"remote\"]}".to_string()
        }
        ("redact", "line") => ok_str(&redact::redact_line(payload)),
        ("redact", "safe_url") => ok_str(&redact::safe_url(payload)),
        ("redact", "log") => ok_str(&redact::redact_log(payload)),
        ("remote", "normalize_url") => match remote_util::normalize_remote_url(payload) {
            Some(u) => ok_str(&u),
            None => err_str("invalid remote url"),
        },
        ("remote", "extract_instance_id") => ok_str(&remote_util::extract_instance_id(payload)),
        _ => err_str(&format!("unknown feature/action: {}/{}", feature, action)),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn dispatch_routes_work() {
        let ver = dispatch("system", "version", "");
        assert!(ver.contains("\"ok\":true"));

        let red = dispatch("redact", "safe_url", "https://127.0.0.1:45157/foo?bar=1");
        assert!(red.contains("https://127.0.0.1:45157/<redacted>"));

        let rem = dispatch(
            "remote",
            "extract_instance_id",
            "https://antigravity.google/remote/r/pc-999",
        );
        assert!(rem.contains("pc-999"));
    }
}
