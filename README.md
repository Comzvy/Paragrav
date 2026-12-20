<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo_dark.png" />
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/logo.png" />
    <img src="docs/assets/logo.png" alt="Paragrav" width="56" />
  </picture>
  <h1>Paragrav</h1>
  <p>Ultra-lightweight AI workbench for <strong>Android (ARM64)</strong> and <strong>Windows 11 Desktop (x64)</strong> — runs upstream Google Antigravity <code>language_server</code> (<code>v2.42.0</code>) natively with no PRoot or root, paired with BYOK, On-Device Local AI, Hybrid Orchestrator &amp; Remote Control.</p>
  <p>
    <a href="https://github.com/Comzvy/Paragrav/releases/latest"><img src="https://img.shields.io/github/v/release/Comzvy/Paragrav?style=flat-square&amp;color=38bdf8" alt="Latest Release" /></a>
    <a href="https://github.com/Comzvy/Paragrav/actions/workflows/build-and-release.yml"><img src="https://img.shields.io/github/actions/workflow/status/Comzvy/Paragrav/build-and-release.yml?branch=main&amp;style=flat-square&amp;label=CI" alt="CI Build" /></a>
    <img src="https://img.shields.io/badge/Android%207.0%2B%20ARM64-Windows%2011%20x64-3DDC84?style=flat-square" alt="Android 7.0+ ARM64 and Windows 11 x64" />
    <a href="https://apps.obtainium.imranr.dev/redirect?r=obtainium://app/%7B%22id%22%3A%22com.paragrav%22%2C%22url%22%3A%22https%3A%2F%2Fgithub.com%2FComzvy%2FParagrav%22%2C%22author%22%3A%22Comzvy%22%2C%22name%22%3A%22Paragrav%22%2C%22preferredApkIndex%22%3A0%2C%22additionalSettings%22%3A%22%7B%5C%22includePrereleases%5C%22%3Afalse%2C%5C%22fallbackToOlderReleases%5C%22%3Atrue%2C%5C%22filterReleaseTitlesByRegEx%5C%22%3A%5C%22%5C%22%2C%5C%22filterReleaseNotesByRegEx%5C%22%3A%5C%22%5C%22%2C%5C%22verifyLatestTag%5C%22%3Afalse%2C%5C%22sortMethodChoice%5C%22%3A%5C%22date%5C%22%2C%5C%22useLatestAssetDateAsReleaseDate%5C%22%3Afalse%2C%5C%22trackOnly%5C%22%3Afalse%2C%5C%22versionExtractionRegEx%5C%22%3A%5C%22%5C%22%2C%5C%22matchGroupToUse%5C%22%3A%5C%22%5C%22%2C%5C%22versionDetection%5C%22%3Atrue%2C%5C%22apkFilterRegEx%5C%22%3A%5C%22%5Eparagrav-v.*-arm64%5C%5C%5C%5C.apk%24%5C%22%2C%5C%22invertAPKFilter%5C%22%3Afalse%2C%5C%22autoApkFilterByArch%5C%22%3Atrue%2C%5C%22exemptFromBackgroundUpdates%5C%22%3Afalse%2C%5C%22skipUpdateNotifications%5C%22%3Afalse%2C%5C%22about%5C%22%3A%5C%22Ultra-lightweight%20AI%20workbench%20for%20Android%20ARM64%20-%20auto-updates%20from%20official%20Paragrav%20GitHub%20Releases.%5C%22%7D%22%7D"><img src="https://img.shields.io/badge/Obtainium-Auto--Update-6438B5?style=flat-square" alt="Get it on Obtainium" /></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache--2.0-F59E0B?style=flat-square" alt="Apache-2.0 License" /></a>
  </p>
  <p>
    <strong><a href="#download--install">Download</a></strong> ·
    <a href="#quick-start">Quick Start</a> ·
    <a href="#architecture">Architecture</a> ·
    <a href="#build-from-source">Build</a> ·
    <a href=".github/SECURITY.md">Security</a> ·
    <a href="RELEASE_NOTES.md">Release Notes</a> ·
    <a href="#support">Support</a>
  </p>
</div>

<a id="download"></a><a id="requirements"></a><a id="auto-updates"></a>
## Download & Install

**[Download Latest Release](https://github.com/Comzvy/Paragrav/releases/latest)** (`SHA256SUMS.txt` and cross-platform `agy-byok-proxy` binaries included):
- **Android (ARM64):** `paragrav-vX.Y.Z-arm64.apk` (`com.paragrav`, port `45257`) — Android 7.0+ (ARMv8.0-A+) · All Files Access *(Microphone, Camera & [Shizuku](https://shizuku.rikka.app/) optional)*.
- **Windows 11 Desktop (x64):** `paragrav-desktop-vX.Y.Z-windows-amd64.zip` (`paragrav-desktop.exe`) — Windows 11 x64 + Edge WebView2 Runtime · includes automatic **Standalone Mode** (`--no-core`).

> [!IMPORTANT]
> **Upgrading Paragrav:** Official `v1.0.0+` Android APKs are signed with the production RSA-4096 key and upgrade in place via the built-in **Software Update** dialog or [Obtainium](obtainium.json). Migrating from an earlier pre-Paragrav build? Run `agy-upgrade backup`, uninstall the old build, clean-install `v1.0.0+`, then run `agy-upgrade restore`.

<details><summary>Auto-Updates — Android (In-App &amp; Obtainium) &amp; Windows 11 Desktop</summary>

- **Android — Built-in Updater:** Checks `Comzvy/Paragrav` GitHub Releases on launch with release notes, resumable download, SHA-256 verification, and 1-tap **Install Now** (**Settings ➔ General ➔ Updates**).
- **Android — Obtainium (1-Click Setup):** Install [Obtainium](https://obtainium.imranr.dev/) and tap **[Add Paragrav to Obtainium](https://apps.obtainium.imranr.dev/redirect?r=obtainium://app/%7B%22id%22%3A%22com.paragrav%22%2C%22url%22%3A%22https%3A%2F%2Fgithub.com%2FComzvy%2FParagrav%22%2C%22author%22%3A%22Comzvy%22%2C%22name%22%3A%22Paragrav%22%2C%22preferredApkIndex%22%3A0%2C%22additionalSettings%22%3A%22%7B%5C%22includePrereleases%5C%22%3Afalse%2C%5C%22fallbackToOlderReleases%5C%22%3Atrue%2C%5C%22filterReleaseTitlesByRegEx%5C%22%3A%5C%22%5C%22%2C%5C%22filterReleaseNotesByRegEx%5C%22%3A%5C%22%5C%22%2C%5C%22verifyLatestTag%5C%22%3Afalse%2C%5C%22sortMethodChoice%5C%22%3A%5C%22date%5C%22%2C%5C%22useLatestAssetDateAsReleaseDate%5C%22%3Afalse%2C%5C%22trackOnly%5C%22%3Afalse%2C%5C%22versionExtractionRegEx%5C%22%3A%5C%22%5C%22%2C%5C%22matchGroupToUse%5C%22%3A%5C%22%5C%22%2C%5C%22versionDetection%5C%22%3Atrue%2C%5C%22apkFilterRegEx%5C%22%3A%5C%22%5Eparagrav-v.*-arm64%5C%5C%5C%5C.apk%24%5C%22%2C%5C%22invertAPKFilter%5C%22%3Afalse%2C%5C%22autoApkFilterByArch%5C%22%3Atrue%2C%5C%22exemptFromBackgroundUpdates%5C%22%3Afalse%2C%5C%22skipUpdateNotifications%5C%22%3Afalse%2C%5C%22about%5C%22%3A%5C%22Ultra-lightweight%20AI%20workbench%20for%20Android%20ARM64%20-%20auto-updates%20from%20official%20Paragrav%20GitHub%20Releases.%5C%22%7D%22%7D)**, import [`obtainium.json`](obtainium.json) (**Import/Export ➔ Obtainium Import**), or paste `https://github.com/Comzvy/Paragrav` in **Add App**.
- **Windows 11 Desktop — Built-in Obtainium-Style Updater:** Automatically polls `Comzvy/Paragrav` GitHub Releases, verifies `SHA256SUMS.txt` fail-closed, and installs atomically with rollback (**Settings ➔ General ➔ Updates**, **App Menu ➔ Check for Updates**, or `.\paragrav-desktop.exe --check-update`).

</details>

<details><summary>Verify Checksums, SLSA Provenance &amp; APK Signing Certificate</summary>

```bash
sha256sum -c SHA256SUMS.txt
gh attestation verify paragrav-vX.Y.Z-arm64.apk --repo Comzvy/Paragrav
apksigner verify --verbose --print-certs paragrav-vX.Y.Z-arm64.apk
```

Signer: `CN=Antigravity Android Release, O=Comzvy, C=ID` · RSA-4096 SHA-256: `BF:13:2F:22:4D:F8:4F:3A:F6:DA:BB:CA:E5:FF:A8:73:0E:AC:FE:55:37:95:4F:41:F6:FC:A1:41:13:7E:A0:04` — see [`.github/SECURITY.md`](.github/SECURITY.md#apk-signing--provenance).

</details>

<a id="key-features"></a><a id="platforms"></a><a id="ui-ux--themes"></a>
## Highlights

- **No-Account BYOK & Hybrid Orchestrator:** Works immediately without a Google account (**Without Account**) across **10 provider presets** with drag-to-reorder priority failover, per-model max-context tuning, encrypted `agy-byok-bundle-v1` profiles (`agy-byok-proxy`), and **Hybrid Orchestrator** pairing Google, Local & BYOK Planner/Executor models.
- **On-Device Local AI (`127.0.0.1:45272`):** Offline inference with automatic hardware detection and idle auto-unload — **LiteRT-LM** (`.litertlm`/`.litert`, Tensor/Hexagon/NeuroPilot NPU → GPU → CPU) + **`llama-server`** (`.gguf`) + zero-copy `/storage/emulated/0/` model scanning on Android; **CUDA / Vulkan / CPU `llama-server.exe`** + **Ollama** auto-discovery on Windows 11.
- **Multi-Account Google OAuth & 4-Tab Catalogue:** Isolated `0600` / owner-ACL account vault with per-account Weekly & 5-Hour quota bars and instant switching; native **Settings ➔ Catalogue** (**Installed**, **Plugins**, **Skills**, **MCP**) with 15-category filtering, secret-redacted `mcp_config.json`, and live ConnectRPC sync.
- **Paragrav UI, Custom Themes & Native Ergonomics:** Light/Dark/System + custom theme passthrough (`data-agy-custom-theme`) and **30 UI languages**; Android 1:1 finger-tracking push-drawers, media pinch-zoom, smooth IME, Keep Screen On & haptics; Windows 11 38px DWM frameless titlebar, 24px status bar, system tray & global shortcuts (`Ctrl+/`).
- **Native Bionic Linux, Rust Tools, Remote Control & Shizuku:** Patched ARM64 `language_server` on bundled glibc + ARMv8.0-A LSE emulation (`liblse_compat.so`) alongside Bionic Bash PTY, `pkg`, event-driven Rust `agy-daemon` (`0` idle wakeups), `agy-notify`, `agy-upgrade`, Voice Mode, optional Shizuku (`rish`), and **Android ⇄ Desktop** Remote Control (QR/link + Android BYOK bridge).
- **Offline-First Loopback Security & Fast Startup:** Strict `127.0.0.1` services (`45257..45272`), per-boot `0600`/owner-ACL tokens, SSRF-guarded proxy, Windows Job Objects + `%LOCALAPPDATA%\Paragrav` ACL isolation, isolated Android `:browser` CDP guards, parallel startup, RSA-4096 v2/v3 signing & SLSA attestations.

<details><summary>Platform Comparison — Android (ARM64) vs. Windows 11 Desktop (x64)</summary>

| Capability | Paragrav for Android (`com.paragrav`) | Paragrav for Desktop (`paragrav-desktop.exe`) |
| :--- | :--- | :--- |
| **Target OS** | Android 7.0+ (API 24–34, `targetSdk 28`, ARM64 v8.0-A+) | Windows 11 x64 (native Win32 + Edge WebView2) |
| **Core Runtime** | Linux ARM64 `language_server` directly on Bionic (no PRoot/chroot/root; `liblse_compat.so`) | Supervises Windows `language_server.exe` (auto-discovery or `--install-core`, Job Object teardown) + automatic **Standalone Mode** (`--no-core`) |
| **On-Device Local AI** | **LiteRT-LM** (`.litertlm`/`.litert`, NPU → GPU → CPU) + **`llama-server`** (`.gguf`) + zero-copy `/storage/emulated/0/` models | **CUDA / Vulkan / CPU `llama-server.exe`** (1-click installer & GPU/VRAM telemetry) + **Ollama** + HF/disk `.gguf` manager |
| **Native Integration** | Bionic `$PREFIX` terminal, `pkg`, event-driven `agy-daemon`, `agy-upgrade`, `:browser` CDP, Voice Mode, optional Shizuku (`rish`) | 38px DWM frameless titlebar (`--native-titlebar`), Per-Monitor V2 DPI, system tray, Explorer pickers, Action Center notifications, `--headless` |
| **Remote Control** | Dual-WebView **Android ⇄ Desktop** switcher, QR/link pairing, Android BYOK bridge (Loopback / LAN) | Opt-in LAN **Remote Control Host** (`0.0.0.0:45263`) with 64-hex pairing token, QR/link sharing & `HttpOnly; SameSite=Strict` cookies |
| **Isolated Data** | App-private sandbox (`/data/user/0/com.paragrav/files`) | `%LOCALAPPDATA%\Paragrav` (or `--data-dir` / `PARAGRAV_DATA_DIR`) with owner-only Windows ACLs |
| **Auto-Updates** | Built-in **Software Update** dialog + 1-click [Obtainium](obtainium.json) (`paragrav-v*-arm64.apk`) | Built-in Obtainium-style **GitHub Releases Updater** (`paragrav-desktop-v*-windows-amd64.zip`, `SHA256SUMS.txt` fail-closed swap) |

</details>

<a id="usage-guide"></a>
## Quick Start

**Android (ARM64):**
1. **Install & grant permissions:** Install the APK and enable **All Files Access** for `/storage/emulated/0` projects *(Microphone/Camera optional for Voice/Remote QR)*.
2. **Choose BYOK, Local AI, or Google login:** Tap **Without Account** to add a key in **Settings ➔ Models & Usage ➔ AI Models & API Keys** (or load an offline model in **Local**), or sign in with Google for Google/Hybrid models.
3. **Bootstrap CLI tools:** Open the built-in terminal and install core packages:
   ```bash
   pkg update && pkg install git python nodejs bash
   agy-fix-paths   # rewrite hardcoded shebangs after global pip/npm installs
   ```

**Windows 11 Desktop (x64):**
1. Extract `paragrav-desktop-vX.Y.Z-windows-amd64.zip` and run `paragrav-desktop.exe` (opens immediately in **Standalone Mode** for BYOK & Local AI if no core binary is present).
2. *(Optional)* Extract `language_server.exe` once from an official installer into `%LOCALAPPDATA%\Paragrav\core\`:
   ```powershell
   .\paragrav-desktop.exe --install-core C:\path\to\AntigravitySetup.exe
   ```

> [!TIP]
> **Android shared storage (`noexec`):** Run scripts in `/storage/emulated/0` via `bash script.sh` or `python script.py` (never `./script.sh`); see [`docs/usage.md`](docs/usage.md#package-management-pkg--agy-pkg--shared-storage-noexec) for `GIT_CONFIG_NOSYSTEM=1` git setup.

<details><summary>Full Usage Guide — BYOK, Local AI, Themes, Multi-Account, Remote, Catalogue, CLI &amp; Troubleshooting</summary>

See [**`docs/usage.md`**](docs/usage.md) for [Install & First Launch](docs/usage.md#1-install--first-launch), [BYOK, Local AI & Hybrid Orchestrator](docs/usage.md#2-byok-keys-local-ai--hybrid-orchestrator), [UI, Themes, Touch & Desktop Shortcuts](docs/usage.md#3-ui-custom-themes-touch--desktop-ergonomics), [Multi-Account OAuth](docs/usage.md#4-managing-multiple-google-accounts), [Remote Control & Pairing](docs/usage.md#5-remote-control--android--desktop-pairing), [Catalogue (Plugins, Skills & MCP)](docs/usage.md#6-catalogue-plugins-skills--mcp-servers), [Android CLI, `agy-daemon`, Voice & Shizuku](docs/usage.md#7-android-terminal-pkg-agy-daemon-voice--shizuku), and [Troubleshooting & Upgrades](docs/usage.md#8-troubleshooting--upgrades).

</details>

<a id="how-it-works"></a><a id="local-ports--security"></a>
## Architecture

Paragrav pairs native **Android Kotlin/JNI** (`com.paragrav`) and **Windows 11 Go/Win32 WebView2** (`paragrav-desktop.exe`) hosts with loopback core (`127.0.0.1:45257`), System & AI Gateway (`45260`), Local AI (`45272`), and Remote Control (`45262`/`45263`), sharing a single `web/` workbench.

<details><summary>System Diagram, Local Ports (<code>45257..45272</code>), Security &amp; Repository Map</summary>

```mermaid
flowchart LR
  ANDROID["Android Host (com.paragrav)\nKotlin/JNI · WebView · Touch · Bionic $PREFIX"]
  DESKTOP["Windows 11 Desktop (paragrav-desktop.exe)\nWin32/WebView2 · Workbench (:45259) · Tray"]
  CORE["Core (127.0.0.1:45257)\nPatched language_server + glibc/liblse_compat or language_server.exe"]
  GW["Gateway (127.0.0.1:45260)\nSystem & AI Gateway · BYOK/Hybrid · SSRF Proxy"]
  LLM["Local AI (127.0.0.1:45272)\nLiteRT-LM / llama-server / Ollama"]
  REM["Remote Control\nAndroid Relay (:45262) · Desktop LAN Host (:45263)"]
  ANDROID <-->|"Loopback HTTP/WS + Bridge"| CORE
  DESKTOP <-->|"Workbench (:45259) + Bridge/SSE"| CORE
  ANDROID <-->|"HTTP / SSE"| GW
  DESKTOP <-->|"HTTP / SSE"| GW
  CORE <-->|"/cloudcode/*"| GW
  GW <-->|"OpenAI-compat"| LLM
  ANDROID <-->|"Switcher / Pairing"| REM
  DESKTOP <-->|"Opt-in LAN Host"| REM
```

| Service | Address (Standard / Dev) | Notes |
| :--- | :--- | :--- |
| Core (`language_server`) | `127.0.0.1:45257` / `45258` | Dynamic free-port fallback; per-boot CSRF token; loopback ConnectRPC + `/connect-websocket` |
| Desktop Workbench | `127.0.0.1:45259` *(fallback `45263`/`45265`)* | Windows Desktop front-door, `/__paragrav_bridge/*` & SSE `/__paragrav_events` |
| System & AI Gateway | `127.0.0.1:45260` / `45261` *(fallback `45266`/`45268`)* | Per-boot `0600`/owner-ACL token, `403` browser `Origin`, 64 MiB cap, SSRF-guarded proxy, BYOK/Hybrid |
| Remote Relay / Host | `127.0.0.1:45262` (Android) · `0.0.0.0:45263` (Desktop opt-in) | Boot/pairing 64-hex token → `HttpOnly; SameSite=Strict` cookie + WebSocket proxy |
| Desktop BYOK Proxy | `127.0.0.1:45269` | Companion loopback proxy (`agy-byok-proxy` / Mode A) |
| Agent Browser CDP | `127.0.0.1:45270` / `45271` *(ext. `9222`)* | Android isolated `:browser` process with vault-domain, paste, and file-input guards |
| Local AI Server | `127.0.0.1:45272` | On-demand LiteRT-LM / `llama-server` (Android) or `llama-server.exe` / Ollama (Windows) |

All services bind strictly to `127.0.0.1` by default (except opt-in LAN endpoints gated by constant-time 64-hex tokens), mutating JS bridges validate per-session tokens in constant time, sensitive paths are denylisted from file/CDP exposure, and hand-written WebView CSS enforces zero `:has()` selectors.

- **Repository map:** `app/` (Android Kotlin host) · `desktop/` (Windows 11 Win32/WebView2 host) · `rust/` (zero-dep native engine, 9 crates) · `go/` (platform CLI & shared `pkg/byok`) · `web/` (shared workbench UI & modular patches) · `modules/` (core glibc & shims) · `env/` (Android Bionic bootstrap) · `config/` (`app.env`, `upstream.lock.json`, `AGENTS.md`).
- **Docs:** [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) · [`docs/README.md`](docs/README.md) · [`docs/usage.md`](docs/usage.md) · [`rust/README.md`](rust/README.md) · [`.github/SECURITY.md`](.github/SECURITY.md) · [`.github/CONTRIBUTING.md`](.github/CONTRIBUTING.md).

</details>

<a id="build--test"></a>
## Build from Source

**Windows 11 Desktop** requires Go 1.26+ and Edge WebView2 Runtime; **Android** requires JDK 17, Gradle 8.10+, Rust (`aarch64-linux-android` + NDK `r26d`), Go 1.22+, and Node.js 18+ — see [`.github/workflows/build-and-release.yml`](.github/workflows/build-and-release.yml) and [`.github/CONTRIBUTING.md`](.github/CONTRIBUTING.md).

```bash
# Windows 11 Desktop — verify, test & build GUI executable
(cd desktop && go vet ./... && go test ./... && go build -trimpath -ldflags="-s -w -H=windowsgui" -o paragrav-desktop.exe ./cmd/paragrav-desktop)

# Native engine, platform CLI & Android unit tests
cargo test --manifest-path rust/Cargo.toml --workspace
(cd go && go vet ./... && go test ./...)
gradle :app:testStandardDebugUnitTest

# Build Android APK (dist/paragrav.apk or dist/paragrav-dev.apk)
(cd go && go run ./cmd/agy-build apk --gradle)
(cd go && go run ./cmd/agy-build apk --dev --gradle)
```

<a id="license-and-notices"></a><a id="support"></a>
## License, Notices & Support

- **Paragrav code ([`LICENSE`](LICENSE)):** Original Android host, Windows 11 Desktop host, native runtime/tooling, web UI patches, iconography, and documentation are licensed under **Apache-2.0**.
- **Upstream & third-party ([`NOTICE`](NOTICE) · [`LICENSES/`](LICENSES/)):** Upstream Google `language_server` binaries and workbench web bundles (`web/main.js`, `web/compiled_tailwind.css`, etc.) are **proprietary to Google LLC** (not Apache-2.0); bundled open-source components and optional on-demand runtimes are attributed in [`NOTICE`](NOTICE) and [`LICENSES/`](LICENSES/).
- **Disclaimer:** Independent, unofficial community project — not affiliated with or endorsed by Google LLC or any AI provider; users must comply with each provider's Terms of Service.
- **Support:** Paragrav is free and open-source — support ongoing development via [![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?style=flat-square&logo=ko-fi&logoColor=white)](https://ko-fi.com/comzvy) [![PayPal](https://img.shields.io/badge/PayPal-Donate-00457C?style=flat-square&logo=paypal&logoColor=white)](https://paypal.me/IyanDwiArya).

<p align="center"><sub>Maintained by <a href="https://github.com/Comzvy">Comzvy</a> · <a href="LICENSE">Apache-2.0</a> · <a href="NOTICE">NOTICE</a> · <a href=".github/CODE_OF_CONDUCT.md">Code of Conduct</a></sub></p>
