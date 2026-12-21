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
    <a href="https://github.com/Comzvy/Paragrav/releases"><img src="https://img.shields.io/github/downloads/Comzvy/Paragrav/total?style=flat-square&amp;color=10b981&amp;label=downloads" alt="Total Downloads" /></a>
    <a href="https://github.com/Comzvy/Paragrav/stargazers"><img src="https://img.shields.io/github/stars/Comzvy/Paragrav?style=flat-square&amp;color=eab308" alt="GitHub Stars" /></a>
    <a href="https://github.com/Comzvy/Paragrav/actions/workflows/build-and-release.yml"><img src="https://img.shields.io/github/actions/workflow/status/Comzvy/Paragrav/build-and-release.yml?branch=main&amp;style=flat-square&amp;label=CI" alt="CI Build" /></a>
    <a href="https://github.com/Comzvy/Paragrav/actions/workflows/upstream-watch.yml"><img src="https://img.shields.io/github/actions/workflow/status/Comzvy/Paragrav/upstream-watch.yml?branch=main&amp;style=flat-square&amp;label=upstream%20watch" alt="Upstream Watch" /></a>
    <a href="https://github.com/Comzvy/Paragrav/actions/workflows/pages.yml"><img src="https://img.shields.io/github/actions/workflow/status/Comzvy/Paragrav/pages.yml?branch=main&amp;style=flat-square&amp;label=pages" alt="GitHub Pages" /></a>
    <a href="#download--install"><img src="https://img.shields.io/badge/Android%207.0%2B%20ARM64-Windows%2011%20x64-3DDC84?style=flat-square" alt="Android 7.0+ ARM64 and Windows 11 x64" /></a>
    <a href="RELEASE_NOTES.md"><img src="https://img.shields.io/badge/Upstream-v2.42.0-6366f1?style=flat-square" alt="Upstream Antigravity v2.42.0" /></a>
    <a href="#architecture"><img src="https://img.shields.io/badge/Stack-Kotlin%20%7C%20Rust%20%7C%20Go-8b5cf6?style=flat-square" alt="Stack: Kotlin, Rust, Go" /></a>
    <a href=".github/SECURITY.md#apk-signing--provenance"><img src="https://img.shields.io/badge/Security-SLSA%20%26%20RSA--4096-0ea5e9?style=flat-square" alt="Security: SLSA and RSA-4096" /></a>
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
- **Android (ARM64):** `Paragrav-vX.Y.Z-arm64.apk` (`com.paragrav`, port `45257`) — Android 7.0+ (ARMv8.0-A+) · All Files Access *(Microphone, Camera & [Shizuku](https://shizuku.rikka.app/) optional)*.
- **Windows 11 Desktop (x64):** `Paragrav-desktop-vX.Y.Z-windows-amd64.zip` (`paragrav-desktop.exe`) — Windows 11 x64 + Edge WebView2 Runtime · includes automatic **Standalone Mode** (`--no-core`).

> [!IMPORTANT]
> **Upgrading Paragrav:** Official `v1.0.0+` Android APKs are signed with the production RSA-4096 key and upgrade in place via the built-in **Software Update** dialog (GitHub Releases). Migrating from an earlier pre-Paragrav build? Run `agy-upgrade backup`, uninstall the old build, clean-install `v1.0.0+`, then run `agy-upgrade restore`.

<details><summary>Auto-Updates — Android &amp; Windows 11 Desktop (In-App GitHub Releases)</summary>

- **Android — Built-in Updater:** Checks `Comzvy/Paragrav` GitHub Releases on launch with release notes, resumable download, SHA-256 verification, and 1-tap **Install Now** (**Settings ➔ General ➔ Updates**).
- **Windows 11 Desktop — Built-in GitHub Releases Updater:** Automatically polls `Comzvy/Paragrav` GitHub Releases, verifies `SHA256SUMS.txt` fail-closed, and installs atomically with rollback (**Settings ➔ General ➔ Updates**, **App Menu ➔ Check for Updates**, or `.\paragrav-desktop.exe --check-update`).

</details>

<details><summary>Verify Checksums, SLSA Provenance &amp; APK Signing Certificate</summary>

```bash
sha256sum -c SHA256SUMS.txt
gh attestation verify Paragrav-vX.Y.Z-arm64.apk --repo Comzvy/Paragrav
apksigner verify --verbose --print-certs Paragrav-vX.Y.Z-arm64.apk
```

Signer: `CN=Paragrav Release, O=Comzvy, C=ID` · RSA-4096 SHA-256: `08:06:EC:BC:F5:22:95:65:F3:E3:0C:0C:55:6D:9E:4F:84:39:4D:61:C9:FF:F5:1C:C9:28:28:ED:52:7A:D3:BE` — see [`.github/SECURITY.md`](.github/SECURITY.md#apk-signing--provenance).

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
| **Auto-Updates** | Built-in **Software Update** dialog via GitHub Releases (`Paragrav-v*-arm64.apk`, SHA-256 verified) | Built-in **GitHub Releases Updater** (`Paragrav-desktop-v*-windows-amd64.zip`, `SHA256SUMS.txt` fail-closed swap) |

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
1. Extract `Paragrav-desktop-vX.Y.Z-windows-amd64.zip` and run `paragrav-desktop.exe` (opens immediately in **Standalone Mode** for BYOK & Local AI if no core binary is present).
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

**Windows 11 Desktop** requires Go 1.26+ and Edge WebView2 Runtime; **Android** requires JDK 17, Gradle 8.14+, Rust (`aarch64-linux-android` + NDK `r26d`), Go 1.22+, and Node.js 18+ — see [`.github/workflows/build-and-release.yml`](.github/workflows/build-and-release.yml) and [`.github/CONTRIBUTING.md`](.github/CONTRIBUTING.md).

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
- **Support:** Paragrav is free and open-source — support ongoing development via [![Ko-fi](https://img.shields.io/badge/Ko--fi-Support-FF5E5B?style=flat-square&logo=ko-fi&logoColor=white)](https://ko-fi.com/comzvy).

<p align="center"><sub>Maintained by <a href="https://github.com/Comzvy">Comzvy</a> · <a href="LICENSE">Apache-2.0</a> · <a href="NOTICE">NOTICE</a> · <a href=".github/CODE_OF_CONDUCT.md">Code of Conduct</a></sub></p>
