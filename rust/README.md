# Paragrav Native Engine (`rust/`)

Zero-dependency (0 external crates.io packages), ARMv8.0-A (`-lse`), offline-buildable workspace powering Paragrav's native Android runtime, JNI accelerators, ARMv8.0-A SIGILL compatibility emulator, ELF binary patcher, and core runtime asset kit.

Workspace version: `1.0.0` (`edition = "2021"`, `resolver = "2"`, Apache-2.0).

> **Packaging Note:** Android CI (`build-and-release.yml`) currently ships the Go `env/overlay/bin/agy-{daemon,fix-paths,notify,upgrade,patcher,core-kit}` binaries (plus `agy-svc`) and uses `go/bin/agy-{patcher,core-kit}` on the host (`--skip-rust` in `agy-build apk --gradle`), while Rust builds and ships `libagy_native.so` (JNI) and `liblse_compat.so` (glibc SIGILL shim). The 6 Rust CLI crates remain buildable and tested via `cargo test --workspace`.

## Workspace Crates (9 Members)

| Crate | Type | Output Artifact | Role |
| :--- | :--- | :--- | :--- |
| **`agy-common`** | `rlib` | Internal shared lib | Fast 64-byte block-direct streaming `Sha256`, bounded 16 MiB / 8 KiB binary-probe text reader + fast-skip Android prefix & `env` shebang rewriter, depth-bounded (`<=64`) JSON parser/formatter, UTC ISO-8601 formatter. |
| **`agy-daemon`** | `bin` | `env/overlay/bin/agy-daemon` | Event-driven background scheduler & cron/interval/delay/file-watch/battery/GitHub/webhook task manager (`< 3 MB RSS`, 0 idle wakeups via `poll(2)` + `inotify` + `pipe2` self-pipe, `flock` atomic `tasks.json`, `AGY_TASK_TIMEOUT_SECS` process-group watchdog, bounded webhook server, 2 MiB log rotation). |
| **`agy-fix-paths`** | `bin` | `env/overlay/bin/agy-fix-paths` | Single-pass recursive prefix & shebang rewriter (`$PREFIX`) with zero-alloc fast-skip on unchanged files, 16 MiB cap, 8 KiB NUL binary probe, `#!/usr/bin/env -S` preservation, and exit-2 unknown-flag rejection. |
| **`agy-notify`** | `bin` | `env/overlay/bin/agy-notify` | Native Android status notification CLI (`rish` + `/system/bin/cmd notification` fallback) with POSIX shell quoting and symlink-safe atomic icon staging under `/data/local/tmp/.agy_notify_shell`. |
| **`agy-upgrade`** | `bin` | `env/overlay/bin/agy-upgrade` | Safe backup/restore/in-place APK upgrade manager writing `0700`/`0600` archives under `$HOME/agy-backups`, pure tar security validator (ustar/GNU/PAX, core-state-directory-only symlink restore), default credential exclusion (`--include-secrets` opt-in), and zero-fork UTC timestamping. |
| **`libagy_native`** | `cdylib` | `app/src/main/jniLibs/arm64-v8a/libagy_native.so` | Android JNI accelerator library implementing all 10 `com.paragrav.nativebridge.AgyNative` native exports (`nativeSha256File`, `nativeKillOrphanCores`, `nativePrepareEnvTree`, `nativeSafeUrl`, `nativeRedactLine`, `nativeLogRedact`, `nativeNormalizeRemoteUrl`, `nativeExtractInstanceId`, `nativeDispatch`, `nativeVersion`) with stack `[u16; 256]` UTF-16 returns, zero-alloc ASCII redaction scanning, and zero-alloc `/proc/<pid>/cmdline` iteration. |
| **`liblse-compat`** | `cdylib` | `modules/core/glibc/liblse_compat.so` | `#![no_std]` compatibility shim loaded via `ld-linux-aarch64.so.1 --preload`: `.init_array.00101` constructor, `sigaction` interposer with compile-time asserted 152-byte glibc aarch64 `struct sigaction` & `ucontext_t` offsets, raw AArch64 `svc #0` syscalls, `AT_HWCAP` + `/proc/self/auxv` gating, and full LSE (atomics/CAS/CASP 64&128-bit via `ldaxp`/`stlxp`), LRCPC, LRCPC2, DotProd, RDM, and FCMA (`f16`/`f32`/`f64`) SIGILL emulation. |
| **`agy-patcher`** | `bin`+`lib` | Host & `env/overlay/bin/agy-patcher` | Zero-dependency AArch64 ELF binary patcher porting all 12 fail-closed patch modules (`cli_gate`, `enterprise_auth`, `faccessat`, `fchmodat`, `pidfd`, `sigill_handler`, `resolv_redirect`, `crash_suppressor`, `pty_shell`, `nosandbox`, `plugin_cli`, `checkpoint_cap`) with cached ELF/pclntab/PIE `.rela.dyn` context and zero-regex anchored matchers. |
| **`agy-core-kit`** | `bin`+`lib` | Host & `env/overlay/bin/agy-core-kit` | Zero-dependency core runtime kit: streaming RFC 1951/1952 DEFLATE/gzip + tar extractor, ELF64/AArch64/ET_EXEC\|ET_DYN validator, 1 MiB streaming SHA-256 checker, runtime directory assembler, schema-1 `manifest.json` builder/verifier, and 5-step end-to-end `verify-pipeline`. |

## Optimization & ELF Hygiene Profile

- Workspace release profile: `opt-level = "z"`, `lto = true`, `codegen-units = 1`, `panic = "abort"`, `strip = true`.
- Android Bionic target (`aarch64-linux-android`): `-C target-cpu=generic -C target-feature=-lse` + `-Wl,-z,max-page-size=16384` (`PT_LOAD 0x4000`), 0 LSE atomics, 0 `DT_RPATH`/`DT_RUNPATH`, non-exec `PT_GNU_STACK`, `PT_GNU_RELRO` + `BIND_NOW`, Bionic-only `NEEDED`.
- Glibc `liblse_compat.so`: `-C target-feature=-lse` + `-Wl,-z,max-page-size=65536` (`PT_LOAD 0x10000`, compatible with Android 15+ 16 KiB pages), 0 LSE atomics, glibc-only `NEEDED` (`libc.so.6`, `libdl.so.2`).

## Build & Test

```bash
# Run all workspace unit & integration tests (offline, zero crates.io deps)
cargo test --manifest-path rust/Cargo.toml --workspace

# Build Android ARMv8.0-A Bionic artifacts
cargo build --manifest-path rust/Cargo.toml --release --target aarch64-linux-android \
  -p agy-daemon -p agy-fix-paths -p agy-notify -p agy-upgrade -p agy-patcher -p agy-core-kit -p libagy_native

# Build glibc liblse_compat.so (ARMv8.0-A -lse, 64 KiB PT_LOAD)
RUSTFLAGS="-C target-cpu=generic -C target-feature=-lse -C link-arg=-Wl,-z,max-page-size=65536" \
  cargo build --manifest-path rust/Cargo.toml --release --target aarch64-unknown-linux-gnu -p liblse-compat
```
