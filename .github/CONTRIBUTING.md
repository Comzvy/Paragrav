# Contributing to Paragrav

Thank you for contributing to **Paragrav** — the lightweight AI workbench for **Android (ARM64)** and **Windows 11 Desktop** with Paragrav Light/Dark/System & custom theme parity, BYOK/Local AI routing, and responsive mobile and desktop ergonomics.

## Scope & Architecture Rules

Before making changes, preserve these core invariants (see [`docs/ARCHITECTURE.md`](../docs/ARCHITECTURE.md)):

1. **Android `minSdk 24` / `targetSdk 28` / `compileSdk 34`:** `targetSdk 28` is **mandatory** so Android 10+ W^X permits direct `exec()` inside `files/runtime/bin`. Keep zero external AndroidX/Compose runtime dependencies (`android.useAndroidX=false`), and isolate API 26+/30+/31+/34+ calls inside nested helper objects so ART verification on API 24–30 never fails.
2. **Windows 11 Desktop Isolation & Process Lifecycle (`desktop/`):** Keep all Desktop state isolated inside `%LOCALAPPDATA%\Paragrav` (or `--data-dir`) with owner-only Windows ACLs (never read/write the host Windows user profile), assign child processes (`language_server.exe`, `llama-server.exe`) to Windows Job Objects (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`), and preserve WebView2 navigation/popup guards and Per-Monitor V2 DPI scaling.
3. **JNI & JS Bridge Safety:**
   - `com.paragrav.nativebridge.AgyNative` MUST remain a top-level Kotlin `object` with `@JvmStatic external fun` declarations (never inside a `companion object`).
   - All mutating methods on Android `window.Android` (86) / `window.AgyRemoteBridge` (12) and Windows Desktop's HTTP bridge dispatcher (103) MUST validate the per-session 64-hex token in constant time and NEVER overload JS method names.
4. **ARMv8.0-A Baseline (`-lse`) & Zero-Dependency Native Tooling:**
   - `rust/`: 9 workspace crates with **0 external crates.io dependencies**, compiled with `opt-level = "z"`, `lto = true`, `codegen-units = 1`, `panic = "abort"`, `strip = true`, and `-C target-feature=-lse` (`0x4000` PT_LOAD for Bionic / `0x10000` for glibc `liblse-compat`, `BIND_NOW`, 0 `RUNPATH`, 0 LSE atomics).
   - `go/`: `module agy`, `go 1.22`, **0 external dependencies**; Android binaries compiled with `GOOS=linux GOARCH=arm64 GOARM64=v8.0 CGO_ENABLED=0 -trimpath -ldflags="-s -w"`.
5. **Bionic vs. glibc Isolation (Android):** Interactive `$PREFIX` tools link against Android Bionic (or static binaries), while `language_server` runs under bundled `ld-linux-aarch64.so.1` + `modules/core/glibc/` + `liblse_compat.so`. Never mix `LD_LIBRARY_PATH` or `LD_PRELOAD` across the two runtimes.
6. **Loopback Security Boundaries:** All local servers (`45257..45272`) bind strictly to `127.0.0.1` by default (except opt-in LAN Remote Host `:45263` / Mode B LAN server gated by constant-time 64-hex tokens); never write secrets to `localStorage`, argv, or unredacted logs.
7. **Theme & UX Guardrails:** Preserve Paragrav Light/Dark/System palette parity and `data-agy-custom-theme` passthrough across Android, Windows 11 Desktop, and WebView; keep zero `:has()` selectors in hand-written CSS (`web/jetbox.css`, `web/src/patches/**`); keep Android 1:1 gestures GPU-composited (`translate3d`) and exclude horizontal scrollers/code/terminals from drawer edge-swipes; keep desktop controls and feature placements stable across resizes, DPI changes, and reloads.
8. **Never Commit Secrets or Generated Artifacts:** Do not commit keystores, credentials, `web/generated/`, `build/`, `app/build/`, `dist/`, `rust/target/`, or `go/bin/`.

## Running Tests Locally

```bash
# Windows 11 Desktop (vet, unit tests & GUI build)
(cd desktop && go vet ./... && go test ./... && go build -trimpath -ldflags="-s -w -H=windowsgui" -o paragrav-desktop.exe ./cmd/paragrav-desktop)

# Native engine workspace unit tests (all 9 crates)
cargo test --manifest-path rust/Cargo.toml --workspace

# Platform CLI & shared BYOK package tests
(cd go && go vet ./... && go test -count=1 ./...)

# Android host unit tests (all 42 dual-path suites)
gradle :app:testStandardDebugUnitTest

# Unified verification suite (cert expiry, native engine, platform tools, Android host, WebView, BYOK proxy)
(cd go && go run ./cmd/agy-test)

# Build Paragrav Android APK (dist/paragrav.apk or dist/paragrav-dev.apk on port 45258)
(cd go && go run ./cmd/agy-build apk --gradle)
(cd go && go run ./cmd/agy-build apk --dev --gradle)
```

## Pull Requests

1. Fork the repository and create a focused branch from `main`.
2. Include dual-path unit tests (`@Test` + `@JvmStatic fun main`) for Android host changes and unit tests (`*_test.go` / `#[test]`) for Desktop, platform CLI, and native engine changes.
3. Open a pull request against `main` — CI (`Run Automated Tests` and `Build Release APK & Companion Binaries`) runs automatically on every PR.

For security vulnerabilities, please follow [`SECURITY.md`](SECURITY.md) rather than opening a public issue or PR.
