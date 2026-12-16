//! Shared zero-dependency primitives for the Paragrav Rust workspace.
//!
//! - [`sha256`]: Fast 64-byte block-direct streaming SHA-256.
//! - [`prefix`]: Bounded 16 MiB / 8 KiB NUL-probing text reader, Android/Termux
//!   prefix rewriter with zero-allocation fast-skip, and `/usr/bin/env` shebang
//!   rewriter preserving `-S`, `KEY=VAL`, and absolute paths.
//! - [`json`]: Depth-bounded (`<= 64`) recursive JSON parser & pretty/compact serializer.
//! - [`time`]: Cross-platform pure-Rust UTC ISO-8601 timestamp formatter.

pub mod json;
pub mod prefix;
pub mod sha256;
pub mod time;
