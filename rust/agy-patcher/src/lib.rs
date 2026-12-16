//! `agy-patcher` — Modular zero-dependency AArch64 ELF binary patcher for
//! adapting the Linux ARM64 `language_server` binary to Android.
//!
//! 1:1 Rust port of `modules/patches/` (engine, all 11 patch groups, pipeline, and CLI).

pub mod cli;
pub mod engine;
pub mod groups;
pub mod pipeline;

#[cfg(test)]
mod tests;

