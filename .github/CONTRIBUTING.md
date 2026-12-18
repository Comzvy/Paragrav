# Contributing to Paragrav for Android (Kotlin · Rust · Go)

Thank you for contributing to **Paragrav for Android** — the lightweight Kotlin, Rust, and Go AI workbench with Gemini 2026 UI & custom theme parity, Paragrav wing emblem iconography, and 1:1 finger-tracking touchscreen gestures.

## Scope & Architecture Rules

Before making changes, preserve these core invariants (see [`docs/ARCHITECTURE.md`](../docs/ARCHITECTURE.md)):

1. **Android `minSdk 24` / `targetSdk 28` / `compileSdk 34`:** `targetSdk 28` is **mandatory** so Android 10+ W^X allows direct `exec()` of binaries inside `files/runtime/bin`. Keep zero external AndroidX/Compose runtime dependencies (`android.useAndroidX=false`), and isolate API 26+/30+/31+/34+ calls inside nested helper objects so ART verification on API 24–30 never fails.
2. **JNI & JS Bridge Safety:**
   - `com.paragrav.nativebridge.AgyNative` MUST remain a top-level Kotlin `object` with `@JvmStatic external fun` declarations (never inside a `companion object`).
   - All mutating `@JavascriptInterface` methods on `window.Android` and `window.AgyRemoteBridge` MUST validate the per-session 64-hex token in constant time, and NEVER overload JS method names.
3. **ARMv8.0-A Baseline (`-lse`) & Zero-Dependency Rust/Go:**
   - Rust (`rust/`): 9 workspace crates with **0 external crates.io dependencies**, compiled with `opt-level = "z"`, `lto = true`, `codegen-units = 1`, `panic = "abort"`, `strip = true`, and `-C target-feature=-lse` (`0x4000` PT_LOAD for Bionic / `0x10000` for glibc `liblse-compat`, `BIND_NOW`, 0 `RUNPATH`, 0 LSE atomics).
   - Go (`go/`): `module agy`, `go 1.22`, **0 external dependencies**, Android binaries compiled with `GOOS=linux GOARCH=arm64 GOARM64=v8.0 CGO_ENABLED=0 -trimpath -ldflags="-s -w"`.
4. **Bionic vs. glibc Isolation:** Interactive `$PREFIX` tools link against Android Bionic (or static Go), while `language_server` runs under bundled `ld-linux-aarch64.so.1` + `modules/core/glibc/` + `liblse_compat.so`. Never mix `LD_LIBRARY_PATH` or `LD_PRELOAD` across the two runtimes.
5. **Loopback Security Boundaries:** All local servers (`45257`, `45260`, `45262`, `45269`, `45270`, `45272`) bind strictly to `127.0.0.1` (except opt-in Mode B LAN server gated by a per-session 64-hex path token), never write secrets to `localStorage`, argv, or unredacted logs.
6. **Theme & Touch UX Guardrails:** Preserve Light/Dark/System Gemini 2026 palette parity and `data-agy-custom-theme` passthrough across native UI and WebView; keep zero `:has()` selectors in hand-written CSS (`web/jetbox.css`, `web/src/patches/**`); keep 1:1 finger-tracking gestures GPU-composited (`translate3d`) and exclude horizontal scrollers/code/terminals from drawer edge-swipes.
7. **Never Commit Secrets or Generated Artifacts:** Do not commit keystores, credentials, `web/generated/`, `build/`, `app/build/`, `dist/`, `rust/target/`, or `go/bin/`.

## Running Tests Locally

```bash
# Rust workspace unit tests (all 9 crates)
cargo test --manifest-path rust/Cargo.toml --workspace

# Go platform unit tests (all 7 packages)
(cd go && go vet ./... && go test -count=1 ./...)

# Kotlin Android host unit tests (Gradle — all 42 dual-path suites)
./gradlew :app:testStandardDebugUnitTest

# Unified verification suite (cert expiry, Rust, Go, Kotlin, WebView, BYOK proxy)
(cd go && go run ./cmd/agy-test)

# Build Paragrav APK (dist/paragrav.apk or dist/paragrav-dev.apk on port 45258)
(cd go && go run ./cmd/agy-build apk --gradle)
(cd go && go run ./cmd/agy-build apk --dev --gradle)
```

## Pull Requests

1. Fork the repository and create a focused branch from `main`.
2. Include dual-path unit tests (`@Test` + `@JvmStatic fun main`) for Kotlin changes and `#[test]` / `*_test.go` for Rust/Go changes.
3. Open a pull request against `main` — CI (`Run Automated Tests` and `Build Release APK`) runs automatically on every PR.

For security vulnerabilities, please follow [`SECURITY.md`](SECURITY.md) rather than opening a public issue or PR.
