<div align="center">
  <img src="docs/assets/logo.png" alt="Paragrav for Android" width="56" />
  <h1>Paragrav for Android (Kotlin · Rust · Go)</h1>
  <p>Ultra-lightweight ARM64 Android AI Workbench — engineered in Kotlin, Rust, and Go with Gemini 2026 UI &amp; custom theme parity, Paragrav wing emblem iconography, on-device LiteRT-LM NPU/GPU/CPU &amp; GGUF Local AI, and responsive 1:1 finger-tracking touchscreen gestures, running Linux AArch64 <code>language_server</code> directly on Bionic with no PRoot, chroot, or root.</p>
  <p>
    <img src="https://img.shields.io/badge/Android%207.0%2B-ARM64%20(v8.0--A%2B)-3DDC84?style=flat-square" alt="Android 7.0+ ARM64 v8.0-A+" />
    <img src="https://img.shields.io/badge/Stack-Kotlin%20%7C%20Rust%20%7C%20Go-7F52FF?style=flat-square" alt="Kotlin Rust Go" />
    <img src="https://img.shields.io/badge/UX-Gemini%202026%20UI%20%2B%201%3A1%20Touch%20Gestures-38BDF8?style=flat-square" alt="Gemini 2026 UI + 1:1 Touch Gestures" />
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache--2.0-F59E0B?style=flat-square" alt="Apache-2.0 License" /></a>
  </p>
  <p><a href="docs/usage.md">Usage Guide</a> · <a href="docs/ARCHITECTURE.md">Architecture</a> · <a href="#touchscreen-ux--themes">UI &amp; Touch UX</a> · <a href="#build--test">Build &amp; Test</a> · <a href=".github/SECURITY.md">Security</a> · <a href="RELEASE_NOTES.md">Release Notes</a></p>
</div>

## Overview

**Paragrav** (`com.paragrav`, `minSdk 24`, `targetSdk 28`, `compileSdk 34`, ARM64 v8.0-A+) is a polyglot Android AI workbench engineered across three compiled languages with zero runtime bloat:

- **Kotlin (`app/src/main/kotlin/**`)**: Native zero-bloat Android host (176 main files, 42 dual-runner unit test suites; pure Android Framework API 34 + `kotlin-stdlib`, zero AndroidX/Compose overhead) covering parallel Core/WebView startup, Runtime & Bionic `$PREFIX` installers, BYOK 10-provider AI Gateway & Hybrid Orchestrator, on-device **Local AI** (Google LiteRT-LM `.litertlm`/`.litert` NPU/GPU/CPU inference + `llama-server` `.gguf` supervisor + zero-copy shared storage model discovery/import), Multi-Account OAuth vault, Remote Desktop dual-WebView relay & BYOK bridge, `:browser` CDP server, 4-tab Plugins/Skills/MCP Catalogue, Voice Mode, Shizuku `rish` bridge, Gemini 2026 Light/Dark/System & custom theme parity, **Keep Screen On** (`KeepScreenOnPrefs`), native **Touch Vibration** (`TouchHapticsPrefs`), and 1:1 touchscreen motion helpers (`TouchMotionHelper`).
- **Rust (`rust/**`)**: Nine zero-dependency crates compiled with `opt-level = "z"`, `lto = true`, `codegen-units = 1`, `panic = "abort"`, and `strip = true`:
  - Shared zero-bloat primitives: `agy-common` (`rlib`).
  - On-device ARMv8.0-A (`-lse`) Bionic runtime: `agy-daemon`, `agy-fix-paths`, `agy-notify`, `agy-upgrade`, `libagy_native` (JNI).
  - ARMv8.0-A glibc SIGILL emulator: `liblse-compat` (`#![no_std]` `cdylib`).
  - Host & on-device ELF & runtime tooling: `agy-patcher` (11 fail-closed ELF patches) and `agy-core-kit` (unpack/validate/manifest/bundle).
- **Go (`go/**`)**: Zero-dependency Go 1.22 module (`module agy`) powering:
  - `agy-byok-proxy` (cross-platform Desktop Companion Hybrid BYOK Proxy, `agy-byok-bundle-v1`)
  - `agy-build` (master APK/web/env build orchestrator producing `dist/paragrav.apk` & `dist/paragrav-dev.apk`)
  - `agy-pkg` (fast `linux/arm64` Bionic package manager)
  - `agy-env`, `agy-bus`, `agy-runner`, `agy-test` (diagnostics, clipboard bridge, IO event bus, core supervisor, and unified test gate).

## Local Ports & Security Invariants

| Service | Loopback Address (Standard / Dev) | Notes |
| :--- | :--- | :--- |
| Core (`language_server`) | `http://127.0.0.1:45257` / `45258` | Bundled glibc + `liblse_compat.so`, env-only per-boot CSRF + `/connect-websocket` multiplexing, dynamic free-port fallback |
| System & AI Gateway | `http://127.0.0.1:45260` / `45261` *(fallback `45266`/`45268`)* | Per-boot `0600` token, SSRF-guarded `LoopbackHttpProxy`, BYOK/Hybrid |
| Remote Desktop Relay | `http://127.0.0.1:45262` | Boot-token -> `HttpOnly; SameSite=Strict` cookie + RFC 6455 WS |
| Desktop BYOK Loopback | `http://127.0.0.1:45269` | Remote Desktop Mode A loopback companion proxy |
| Agent Browser CDP | `http://127.0.0.1:45270` / `45271` *(ext. default `9222`)* | Isolated `:browser` process, `DevToolsActivePort` secret path |
| Local AI (`LiteRT-LM` / `llama-server`) | `http://127.0.0.1:45272` | On-demand Google LiteRT-LM NPU/GPU/CPU (`.litertlm`/`.litert`) & managed `$PREFIX/bin/llama-server` (`.gguf`), zero-copy storage models, idle auto-unload |

All services bind strictly to `127.0.0.1` (except opt-in Mode B LAN server gated by a per-session 64-hex constant-time path token).

<a id="touchscreen-ux--stock-theme"></a>
## Touchscreen UX & Themes

- **Gemini 2026 UI & Custom Theme Parity:** Pairs crisp Gemini 2026 Light (`#FBF9F7` / `#FFFFFF` / `#3185FF`), Dark (`#131314` / `#1E1F20` / `#8AB4F8`), and System palettes with full custom theme/preset passthrough (`data-agy-custom-theme`), synchronized across Android system bars, real launcher splash activities (`LauncherDarkActivity` / `LauncherLightActivity`), and the WebView workbench — branded with the Paragrav 3D-faceted wing emblem.
- **Zero-Flash Mobile Polish & Ergonomics:** Unified 100vw push-drawers (Conversations, Settings, Right panel) with GPU-composited 1D parallax, permanent GPU compositing & opaque shield layers eliminating 1-frame modal/search/filter flashes, unified Hybrid Orchestrator bottom-sheet pickers replacing native Android `<select>` popups, universal `×` search clear buttons, durable sidebar **Group By** persistence, and full multi-line model label wrapping.
- **Native Display & Haptic Controls:** Includes persisted **Settings ➔ General ➔ Screen ➔ Keep Screen On** (`FLAG_KEEP_SCREEN_ON`, synced with Voice Mode) and natively rendered **Settings ➔ General ➔ Touch & Haptics ➔ Touch Vibration** (`TouchHapticsPrefs`, wired across WebView and native Kotlin haptics).
- **1:1 Finger-Tracking Interactive Gestures:**
  - **Edge-Swipe Push-Drawers:** Real-time GPU-composited (`translate3d`) left-edge open and horizontal close gestures with touch-slop axis locking, rAF-coalesced drag frames, backdrop opacity scrubbing, smart exclusion for horizontal scrollers/code/terminals, and velocity-aware settle.
  - **Drag-to-Dismiss Sheets & Modals:** 1:1 vertical drag tracking with upward rubber-band resistance, backdrop dimming, and fling-to-dismiss physics across Settings sheets and overlays.
  - **Lightbox Drag & Pinch (`media_zoom`):** Smooth vertical drag-to-dismiss with proportional scale/fade alongside two-finger pinch-zoom, edge resistance, and inertial pan.
  - **Inertial Terminal Scroll & Keyboard Tracking:** Momentum finger scrolling in the mobile terminal (`terminal_mobile`), smooth API 30+ `WindowInsetsAnimation.Callback` IME keyboard inset gliding (`TouchMotionHelper`), `>= 44–48dp` mobile hit targets, and tactile press feedback.

## Build & Test

Requires JDK 17, Kotlin 2.1 / Gradle 8.10+, Rust stable (`aarch64-linux-android` + Android NDK `r26d`), and Go 1.22+.

```bash
# 1. Build & test Rust workspace (host unit tests for all 9 crates)
cargo test --manifest-path rust/Cargo.toml --workspace

# 2. Build & test Go platform tools
(cd go && go test ./...)

# 3. Run Kotlin Android host unit tests (Gradle — all 42 dual-runner suites)
gradle :app:testStandardDebugUnitTest

# 4. Build full signed Paragrav APK via Go orchestrator (dist/paragrav.apk or dist/paragrav-dev.apk)
(cd go && go run ./cmd/agy-build apk --gradle)
(cd go && go run ./cmd/agy-build apk --dev --gradle)
```

See [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) for full component contracts, cross-package interfaces, and CI/local toolchain details.

## License & Notices

- **Paragrav code ([`LICENSE`](LICENSE)):** Original Kotlin, Rust, Go, CSS/JS patches, custom Paragrav iconography, and documentation are licensed under **Apache-2.0**.
- **Upstream & third-party ([`NOTICE`](NOTICE) · [`LICENSES/`](LICENSES/)):** Google's upstream `language_server` binary and upstream workbench web assets (`web/main.js`, `web/compiled_tailwind.css`, etc.) are **proprietary to Google LLC** (not Apache-2.0); bundled open-source components and the optional on-demand Google AI Edge LiteRT-LM Maven runtime are attributed in [`NOTICE`](NOTICE) and [`LICENSES/`](LICENSES/).
