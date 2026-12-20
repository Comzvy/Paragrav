<div align="center">
  <img src="docs/assets/logo.png" alt="Paragrav" width="56" />
  <h1>Paragrav</h1>
  <p>Ultra-lightweight AI workbench for <strong>Android (ARM64)</strong> and <strong>Windows 11 Desktop</strong> — pairing a clean Light/Dark/System &amp; custom-themed UI with BYOK multi-provider routing, on-device Local AI, Multi-Account OAuth, Skills/Plugins/MCP Catalogue, and Remote Control, powered locally by upstream <code>language_server</code> <code>v2.42.0</code>.</p>
  <p>
    <img src="https://img.shields.io/badge/Android%207.0%2B-ARM64%20(v8.0--A%2B)-3DDC84?style=flat-square" alt="Android 7.0+ ARM64" />
    <img src="https://img.shields.io/badge/Windows%2011-x64%20WebView2-0078D4?style=flat-square" alt="Windows 11 x64 WebView2" />
    <img src="https://img.shields.io/badge/Core-v2.42.0%20%7C%20Local%20AI%20%2B%20BYOK-38BDF8?style=flat-square" alt="Core v2.42.0 Local AI + BYOK" />
    <a href="https://apps.obtainium.imranr.dev/redirect?r=obtainium://app/%7B%22id%22%3A%22com.paragrav%22%2C%22url%22%3A%22https%3A%2F%2Fgithub.com%2FComzvy%2FParagrav%22%2C%22author%22%3A%22Comzvy%22%2C%22name%22%3A%22Paragrav%22%2C%22preferredApkIndex%22%3A0%2C%22additionalSettings%22%3A%22%7B%5C%22includePrereleases%5C%22%3Afalse%2C%5C%22fallbackToOlderReleases%5C%22%3Atrue%2C%5C%22filterReleaseTitlesByRegEx%5C%22%3A%5C%22%5C%22%2C%5C%22filterReleaseNotesByRegEx%5C%22%3A%5C%22%5C%22%2C%5C%22verifyLatestTag%5C%22%3Afalse%2C%5C%22sortMethodChoice%5C%22%3A%5C%22date%5C%22%2C%5C%22useLatestAssetDateAsReleaseDate%5C%22%3Afalse%2C%5C%22trackOnly%5C%22%3Afalse%2C%5C%22versionExtractionRegEx%5C%22%3A%5C%22%5C%22%2C%5C%22matchGroupToUse%5C%22%3A%5C%22%5C%22%2C%5C%22versionDetection%5C%22%3Atrue%2C%5C%22apkFilterRegEx%5C%22%3A%5C%22%5Eparagrav-v.*-arm64%5C%5C%5C%5C.apk%24%5C%22%2C%5C%22invertAPKFilter%5C%22%3Afalse%2C%5C%22autoApkFilterByArch%5C%22%3Atrue%2C%5C%22exemptFromBackgroundUpdates%5C%22%3Afalse%2C%5C%22skipUpdateNotifications%5C%22%3Afalse%2C%5C%22about%5C%22%3A%5C%22Ultra-lightweight%20AI%20workbench%20for%20Android%20ARM64%20-%20auto-updates%20from%20official%20Paragrav%20GitHub%20Releases.%5C%22%7D%22%7D"><img src="https://img.shields.io/badge/Obtainium-Auto--Update-6438B5?style=flat-square" alt="Get it on Obtainium" /></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache--2.0-F59E0B?style=flat-square" alt="Apache-2.0 License" /></a>
    <a href="https://ko-fi.com/comzvy"><img src="https://img.shields.io/badge/Ko--fi-Support-FF5E5B?style=flat-square&amp;logo=ko-fi&amp;logoColor=white" alt="Support on Ko-fi" /></a>
    <a href="https://paypal.me/IyanDwiArya"><img src="https://img.shields.io/badge/PayPal-Donate-00457C?style=flat-square&amp;logo=paypal&amp;logoColor=white" alt="Donate via PayPal" /></a>
  </p>
  <p>
    <a href="#platforms">Platforms</a> ·
    <a href="#auto-updates">Auto-Updates</a> ·
    <a href="#key-features">Features</a> ·
    <a href="#ui-ux--themes">UI &amp; Themes</a> ·
    <a href="#local-ports--security">Ports &amp; Security</a> ·
    <a href="#build--test">Build &amp; Test</a> ·
    <a href="#support">Support</a> ·
    <a href="docs/usage.md">Usage Guide</a> ·
    <a href="docs/ARCHITECTURE.md">Architecture</a> ·
    <a href=".github/SECURITY.md">Security</a> ·
    <a href="RELEASE_NOTES.md">Release Notes</a>
  </p>
</div>

## Platforms

Paragrav delivers one unified workbench across mobile and desktop with strictly isolated per-app state:

| Capability | Paragrav for Android (`com.paragrav`) | Paragrav for Desktop (`paragrav-desktop.exe`) |
| :--- | :--- | :--- |
| **Target OS** | Android 7.0+ (API 24–34, `targetSdk 28`, ARM64 v8.0-A+) | Windows 11 x64 (native Win32 + Edge WebView2) |
| **Core Runtime** | Runs Linux ARM64 `language_server` directly on Bionic (no PRoot/chroot/root; ARMv8.0-A LSE emulation via `liblse_compat.so`) | Supervises Windows `language_server.exe` (auto-discovery or `--install-core` extractor, Job Object zero-orphan teardown) with automatic **Standalone Mode** (`--no-core`) fallback |
| **On-Device Local AI** | **LiteRT-LM** (`.litertlm`/`.litert`, Tensor/Hexagon/NeuroPilot NPU → GPU → CPU) + **`llama-server`** (`.gguf`) + zero-copy `/storage/emulated/0/` models | **CUDA / Vulkan / CPU `llama-server.exe`** (1-click official installer & GPU/VRAM telemetry) + **Ollama** auto-discovery + Hugging Face & local disk `.gguf` manager |
| **Native Integration** | Bionic `$PREFIX` terminal, `pkg` manager, event-driven `agy-daemon`, `agy-upgrade` backups, `:browser` CDP, Voice Mode, optional Shizuku (`rish`) | Unified 38px DWM frameless titlebar (`--native-titlebar` option), Per-Monitor V2 DPI, system tray, single-instance lock, Explorer pickers, Action Center notifications, `--headless` mode |
| **Remote Control** | Dual-WebView **Android ⇄ Desktop** switcher, QR/link pairing, and Android BYOK bridge (Loopback Mode A / LAN Mode B) | Opt-in LAN **Remote Control Host** (`0.0.0.0:45263`) with 64-hex pairing token, QR/link sharing, and `HttpOnly; SameSite=Strict` session cookies |
| **Isolated Data** | App-private sandbox (`/data/user/0/com.paragrav/files`) | `%LOCALAPPDATA%\Paragrav` (or `--data-dir` / `PARAGRAV_DATA_DIR`) with owner-only Windows ACLs; never touches host user profile |
| **Auto-Updates** | One-click **[Obtainium](#auto-updates)** (`obtainium.json`, tracks `paragrav-v*-arm64.apk`) + in-app **Settings ➔ General ➔ Updates** | Built-in Obtainium-style **GitHub Releases Auto-Updater** (`paragrav-desktop-v*-windows-amd64.zip`, `SHA256SUMS.txt` verification, atomic swap, `--check-update`) |

## Auto-Updates

Paragrav delivers direct, store-free automatic updates from [GitHub Releases](https://github.com/Comzvy/Paragrav/releases) on both **Android** and **Windows 11 Desktop**:

### Android — Obtainium (1-Click Setup)

[![Add Paragrav to Obtainium](https://img.shields.io/badge/Get%20it%20on-Obtainium-6438B5?style=for-the-badge)](https://apps.obtainium.imranr.dev/redirect?r=obtainium://app/%7B%22id%22%3A%22com.paragrav%22%2C%22url%22%3A%22https%3A%2F%2Fgithub.com%2FComzvy%2FParagrav%22%2C%22author%22%3A%22Comzvy%22%2C%22name%22%3A%22Paragrav%22%2C%22preferredApkIndex%22%3A0%2C%22additionalSettings%22%3A%22%7B%5C%22includePrereleases%5C%22%3Afalse%2C%5C%22fallbackToOlderReleases%5C%22%3Atrue%2C%5C%22filterReleaseTitlesByRegEx%5C%22%3A%5C%22%5C%22%2C%5C%22filterReleaseNotesByRegEx%5C%22%3A%5C%22%5C%22%2C%5C%22verifyLatestTag%5C%22%3Afalse%2C%5C%22sortMethodChoice%5C%22%3A%5C%22date%5C%22%2C%5C%22useLatestAssetDateAsReleaseDate%5C%22%3Afalse%2C%5C%22trackOnly%5C%22%3Afalse%2C%5C%22versionExtractionRegEx%5C%22%3A%5C%22%5C%22%2C%5C%22matchGroupToUse%5C%22%3A%5C%22%5C%22%2C%5C%22versionDetection%5C%22%3Atrue%2C%5C%22apkFilterRegEx%5C%22%3A%5C%22%5Eparagrav-v.*-arm64%5C%5C%5C%5C.apk%24%5C%22%2C%5C%22invertAPKFilter%5C%22%3Afalse%2C%5C%22autoApkFilterByArch%5C%22%3Atrue%2C%5C%22exemptFromBackgroundUpdates%5C%22%3Afalse%2C%5C%22skipUpdateNotifications%5C%22%3Afalse%2C%5C%22about%5C%22%3A%5C%22Ultra-lightweight%20AI%20workbench%20for%20Android%20ARM64%20-%20auto-updates%20from%20official%20Paragrav%20GitHub%20Releases.%5C%22%7D%22%7D)

1. **One-click link:** Install [Obtainium](https://obtainium.imranr.dev/), then tap the badge above (or open **Settings ➔ General ➔ Updates ➔ Add to Obtainium** inside Paragrav Android). Obtainium imports Paragrav (`com.paragrav`) pre-configured to track `https://github.com/Comzvy/Paragrav` with `apkFilterRegEx: ^paragrav-v.*-arm64\.apk$`, `fallbackToOlderReleases: true`, and `versionDetection: true`.
2. **Import JSON file:** Alternatively, download [`obtainium.json`](obtainium.json) and import it in Obtainium via **Import/Export ➔ Obtainium Import** (or tap **Copy obtainium.json** inside Paragrav Settings).
3. **Manual URL:** Or paste `https://github.com/Comzvy/Paragrav` into Obtainium's **Add App** screen. Official `v1.0.0+` APKs are signed with the same RSA-4096 production key and upgrade cleanly in place.

### Windows 11 Desktop — Built-in Obtainium-Style Auto-Updater

Because Obtainium itself is Android-only, Paragrav for Desktop ships a native **Obtainium-style GitHub Releases updater** (`desktop/internal/updater/`):

- **Automatic background checks:** Polls `https://api.github.com/repos/Comzvy/Paragrav/releases` over strict HTTPS GitHub-only hosts, matches `^paragrav-desktop-v.*-windows-amd64\.(zip|exe)$` (with `fallbackToOlderReleases` and opt-in pre-releases), and notifies when a newer version is published.
- **In-app controls:** Open **Settings ➔ General ➔ Updates** (or **Settings ➔ Auto-Updates** in Standalone Mode, or **Paragrav App Menu ➔ Check for Updates**) to check on demand, download & verify against `SHA256SUMS.txt` (fail-closed on mismatch), and atomically install with automatic rollback.
- **CLI check:** Run `.\paragrav-desktop.exe --check-update` to check for updates from PowerShell or Windows Task Scheduler.

## Key Features

- **No-Login BYOK & Hybrid Orchestrator:** Works immediately without a Google account (**Without Account**) across **10 provider presets** (Google GenAI API, OpenRouter, OpenAI, Anthropic Claude, Custom Anthropic, DeepSeek, Groq, xAI Grok, Mistral/Codestral, and Custom/Ollama) with drag-to-reorder priority failover, per-model max-context tuning, passphrase-encrypted `agy-byok-bundle-v1` export/import, and **Hybrid Orchestrator** pairing Google, Local, and BYOK Planner/Executor models.
- **On-Device Local AI (`127.0.0.1:45272`):** Offline inference with automatic hardware detection, on-demand loading, idle auto-unload, and zero-copy external model discovery — LiteRT-LM + `llama.cpp` on Android, CUDA/Vulkan/CPU `llama.cpp` + Ollama on Windows 11.
- **Multi-Account Google OAuth:** Isolated `0600` / owner-ACL account vault with per-account Weekly & 5-Hour quota bars and instant account switching without restarting the core server.
- **Catalogue (Plugins, Skills & MCP):** 4-tab manager (**Installed**, **Plugins**, **Skills**, **MCP**) with 15-category filtering, secret-redacted `mcp_config.json`, and live ConnectRPC sync — embedded natively in **Settings ➔ Catalogue** and accessible via the Marketplace modal.
- **Remote Desktop & Companion Proxy:** Pair Android and Windows Desktop over QR/link, share Android BYOK profiles with any desktop via 1-tap Loopback or Direct LAN/Tailscale, or run the standalone cross-platform `agy-byok-proxy` CLI.
- **Fast Cold/Warm Startup:** Parallel core/UI initialization, frame-0 theme-matched splash screens, immutable fingerprinted static asset caching, and zero-orphan shutdown.

## UI, UX & Themes

- **Paragrav Theme System:** Clean **Light** (`#FBF9F7` / `#FFFFFF` / `#3185FF`), **Dark** (`#131314` / `#1E1F20` / `#8AB4F8`), and **System** palettes with custom theme passthrough (`data-agy-custom-theme`), Paragrav 3D-faceted wing emblem iconography, and **30 localized UI languages** — synced across Android system bars/splash activities and Windows 11 DWM titlebar/rounded corners.
- **Android Touch Ergonomics:** 1:1 finger-tracking edge-swipe 100vw push-drawers with 1D parallax, drag-to-dismiss sheets & media lightbox (`media_zoom` pinch-zoom), inertial terminal scroll, API 30+ smooth IME keyboard tracking, **Keep Screen On**, and native **Touch Vibration**.
- **Windows 11 Desktop Ergonomics:** Unified 38px integrated titlebar with Aero Snap, 24px bottom status bar (workspace, core/gateway health, model, zoom, theme, shortcuts), resizable left/right panels, global shortcuts (`Ctrl+N`, `Ctrl+K`, `Ctrl+B`, `Ctrl+,`, `Ctrl+/`, `F11`, `F12`, `Esc`), solid zero-shift pickers, and Minimize-to-Tray.

## Local Ports & Security

| Service | Address (Standard / Dev) | Notes |
| :--- | :--- | :--- |
| Core (`language_server`) | `127.0.0.1:45257` / `45258` | Dynamic free-port fallback; per-boot CSRF token; loopback ConnectRPC + `/connect-websocket` (Android HTTP; Windows HTTPS + ephemeral HTTP behind `:45259`) |
| Desktop Workbench | `127.0.0.1:45259` *(fallback `45263`/`45265`)* | Windows Desktop front-door, `/__paragrav_bridge/*` & SSE `/__paragrav_events` |
| System & AI Gateway | `127.0.0.1:45260` / `45261` *(fallback `45266`/`45268`)* | Per-boot `0600`/owner-ACL token, `403` browser `Origin`, 64 MiB cap, SSRF-guarded proxy, BYOK/Hybrid |
| Remote Relay / Host | `127.0.0.1:45262` (Android) · `0.0.0.0:45263` (Desktop opt-in) | Boot/pairing 64-hex token → `HttpOnly; SameSite=Strict` cookie + WebSocket proxy |
| Desktop BYOK Proxy | `127.0.0.1:45269` | Companion loopback proxy (`agy-byok-proxy` / Mode A) |
| Agent Browser CDP | `127.0.0.1:45270` / `45271` *(ext. `9222`)* | Android isolated `:browser` process with vault-domain, paste, and file-input guards |
| Local AI Server | `127.0.0.1:45272` | On-demand LiteRT-LM / `llama-server` (Android) or `llama-server.exe` (Windows) |

All services bind strictly to `127.0.0.1` by default (except opt-in LAN Remote Host / Mode B servers gated by constant-time 64-hex tokens). Mutating JS bridges (86 Android / 103 Desktop methods) enforce constant-time per-session token auth, sensitive paths are denylisted from file/CDP exposure, and hand-written WebView CSS enforces zero `:has()` selectors.

## Build & Test

Prerequisites: **Windows 11 Desktop** requires Go 1.26+ and Microsoft Edge WebView2 Runtime; **Android** builds require JDK 17, Gradle 8.10+, Rust stable (`aarch64-linux-android` + NDK `r26d`), Go 1.22+, and Node.js 18+.

```bash
# Windows 11 Desktop — verify, test & build GUI executable
(cd desktop && go vet ./... && go test ./... && go build -trimpath -ldflags="-s -w -H=windowsgui" -o paragrav-desktop.exe ./cmd/paragrav-desktop)

# Core tools & Android unit tests
cargo test --manifest-path rust/Cargo.toml --workspace
(cd go && go vet ./... && go test ./...)
gradle :app:testStandardDebugUnitTest

# Build Android APK (dist/paragrav.apk or dist/paragrav-dev.apk)
(cd go && go run ./cmd/agy-build apk --gradle)
(cd go && go run ./cmd/agy-build apk --dev --gradle)
```

## Support

Paragrav is free and open-source. If it helps your workflow, you can support ongoing development via:

[![Support on Ko-fi](https://img.shields.io/badge/Ko--fi-Support%20Paragrav-FF5E5B?style=for-the-badge&logo=ko-fi&logoColor=white)](https://ko-fi.com/comzvy)
[![Donate via PayPal](https://img.shields.io/badge/PayPal-Donate-00457C?style=for-the-badge&logo=paypal&logoColor=white)](https://paypal.me/IyanDwiArya)

## Documentation & License

- **Docs:** [Usage Guide](docs/usage.md) · [Obtainium Config](obtainium.json) · [Architecture](docs/ARCHITECTURE.md) · [Docs Index](docs/README.md) · [Native Engine (`rust/`)](rust/README.md) · [Contributing](.github/CONTRIBUTING.md) · [Security Policy](.github/SECURITY.md) · [Release Notes](RELEASE_NOTES.md)
- **Paragrav code ([`LICENSE`](LICENSE)):** Original Android, Windows Desktop, native runtime, web UI patches, iconography, and documentation are licensed under **Apache-2.0**.
- **Upstream & third-party ([`NOTICE`](NOTICE) · [`LICENSES/`](LICENSES/)):** Upstream `language_server` binaries and workbench web bundles (`web/main.js`, `web/compiled_tailwind.css`, etc.) are **proprietary to Google LLC** (not Apache-2.0); bundled open-source components and optional on-demand runtimes are attributed in [`NOTICE`](NOTICE) and [`LICENSES/`](LICENSES/).
