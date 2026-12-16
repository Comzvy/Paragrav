//! Zero-dependency core toolkit for Paragrav ARM64 Android runtime packaging.
//!
//! Modules:
//! - [`unpack`]: Streaming RFC 1951/1952 DEFLATE & gzip decoder, POSIX/GNU/PAX tar reader,
//!   archive format detector, core extractor, and cross-platform permission helpers.
//! - [`validate`]: ELF64 little-endian header, AArch64 architecture, executable type,
//!   streaming SHA-256 checksum verification, and end-to-end verification pipeline.
//! - [`manifest`]: 1 MiB streaming file hasher, schema-1 `manifest.json` builder, and verifier.
//! - [`bundle`]: Runtime directory layout, binary/shim/library/cert/seed packers, and assembler.
//! - [`cli`]: Command-line parser and dispatch matching the locked `agy-core-kit` CLI contract.

pub mod bundle;
pub mod cli;
pub mod manifest;
pub mod unpack;
pub mod validate;
