# Usage Guide

[README](../README.md) · [Architecture](ARCHITECTURE.md) · [Docs Index](README.md) · [Release Notes](../RELEASE_NOTES.md)

## 1. Install & First Launch

### Paragrav for Android
1. **Built-in in-app updates (GitHub Releases):** Paragrav Android automatically checks `Comzvy/Paragrav` GitHub Releases once per launch and opens the native **Updates** bottom sheet with release notes, prerelease toggle, resumable APK download, SHA-256 verification, and one-tap **Install Now** (also configurable under **Settings ➔ General ➔ Updates**).
2. **Manual APK install:** Download `Paragrav-vX.Y.Z-arm64.apk` and `SHA256SUMS.txt` from [GitHub Releases](https://github.com/Comzvy/Paragrav/releases) and verify with `sha256sum -c SHA256SUMS.txt` (see [`.github/SECURITY.md`](../.github/SECURITY.md#apk-signing--provenance) for SLSA provenance and signing certificate verification).
3. Install the APK (enable *Install unknown apps* if prompted). First launch extracts the Bionic `$PREFIX` userland and verifies the core SHA-256 manifest.
4. Grant **All Files Access** so the agent and terminal can work in `/storage/emulated/0/` (grant **Microphone** for Voice Mode and **Camera** for Remote QR scanning if needed).
5. **No Google login required:** tap **Without Account** on the welcome screen and add a key in **Settings ➔ Models & Usage** (or **Account**) ➔ **AI Models & API Keys**. Google sign-in is optional (**Use BYOK Only** and **Sign in with Google** switch cleanly at any time).

### Paragrav for Desktop (Windows 11)
1. Ensure Microsoft Edge WebView2 Runtime is installed (included by default on Windows 11), then download either:
   - **Installer (recommended):** `Paragrav-setup-vX.Y.Z-windows-amd64.exe` from [GitHub Releases](https://github.com/Comzvy/Paragrav/releases) (verifying `SHA256SUMS.txt`). Installs per-machine to `C:\Program Files\Paragrav` (UAC admin prompt) with Start Menu shortcuts, optional Desktop shortcut, and an uninstaller (supports silent install with `/S` and `/D=<path>`). During interactive uninstall you can choose whether to keep or remove your user data in `%LOCALAPPDATA%\Paragrav` (kept by default).
   - **Portable ZIP:** Extract `Paragrav-desktop-portable-vX.Y.Z-windows-amd64.zip` and launch `paragrav-desktop.exe` directly.
2. **Automatic updates (GitHub Releases):** Paragrav Desktop periodically checks `Comzvy/Paragrav` GitHub Releases in the background. Open **Settings ➔ General ➔ Updates** (or **Settings ➔ Auto-Updates** in Standalone Mode, or **Paragrav App Menu ➔ Check for Updates**) to check immediately, download & verify SHA-256 against `SHA256SUMS.txt`, and install cleanly — or run `.\paragrav-desktop.exe --check-update` from PowerShell.
3. **Core Binary (`language_server.exe`):** Paragrav Desktop automatically checks `--core-bin`, saved preferences, `%LOCALAPPDATA%\Paragrav\core\v2.43.1\language_server.exe`, `<exeDir>\core\language_server.exe`, and any existing host Antigravity install (`%LOCALAPPDATA%\Programs\antigravity\resources\bin\language_server.exe`). Without installing Antigravity, you can either click **Install Core (1-Click)** inside **Settings ➔ Antigravity Core** in Standalone Mode (downloads the official installer from Google's auto-updater feed, verifies SHA-512, and safely extracts `language_server.exe` without executing the installer), or extract from a local installer via PowerShell:
   ```powershell
   .\paragrav-desktop.exe --install-core C:\path\to\AntigravitySetup.exe
   ```
4. **Standalone & Headless Modes:** If no core binary is present (or when launched with `--no-core`), Paragrav Desktop automatically opens its built-in **Standalone Mode** for immediate BYOK and Local AI chat. Pass `--headless` to run all backend/workbench services without opening a Win32 window, `--data-dir <path>` (or `PARAGRAV_DATA_DIR`) to isolate profiles, or `--native-titlebar` to use the standard Windows titlebar.
5. **Strict Profile Isolation:** All Desktop configs, OAuth tokens, logs, models, and WebView2 data stay inside `%LOCALAPPDATA%\Paragrav` with owner-only Windows ACLs and never modify your host Windows user profile.

## 2. BYOK Keys, Local AI & Hybrid Orchestrator

Shared across Android and Windows 11 Desktop:

1. Open **Settings ➔ Models & Usage** (or **Account**) ➔ **AI Models & API Keys**, or tap/click **Without Account** on the welcome screen.
2. In **Edit Profile**, choose one of the **13 provider presets** (**Google GenAI API**, OpenRouter, OpenAI, ChatGPT (OAuth / OpenAI), Anthropic Claude, Custom Anthropic, DeepSeek, Groq Cloud, xAI Grok, Mistral/Codestral, CommandCode, OpenCode, or Custom/Local Ollama), enter your API key/Base URL, run **Test Connection** to discover models, and optionally tune per-model **Max ctx** (`maxTokens`).
3. In **Profiles**, enable multiple profiles and drag to reorder priority (press-and-hold on Android). When a profile hits quota limits or errors, Paragrav automatically fails over to the next healthy profile.
4. Open the **Local** tab to run offline models over loopback (`127.0.0.1:45272`) with idle auto-unload:
   - **Android — LiteRT-LM NPU / GPU / CPU (`.litertlm` / `.litert`):** Install the SHA-256-verified Google AI Edge LiteRT-LM runtime on demand (`$HOME/litert_runtime/lib/`) with automatic hardware detection (Google Tensor TPU, Qualcomm Hexagon, MediaTek NeuroPilot, Samsung Exynos, Kirin, NNAPI) and graceful `NPU -> GPU -> CPU` fallback.
   - **Android — GGUF (`llama-server`) & Zero-Copy Storage:** Install `llama.cpp` in one tap, download ARM64 Hugging Face `.gguf` models, or scan/import existing `.litertlm`/`.litert`/`.gguf` files directly from `/storage/emulated/0/` without copying weights (removing an external entry never deletes your file).
   - **Windows 11 Desktop — CUDA / Vulkan / CPU `llama-server.exe`, Ollama & Headless Strata:** Automatic GPU and live NVIDIA VRAM detection (`nvidia-smi`), 1-click installation of official Windows x64 `llama.cpp` CUDA/Vulkan/CPU builds into `%LOCALAPPDATA%\Paragrav\bin\llama-cpp\`, automatic **Ollama** discovery (`127.0.0.1:11434`), optional headless **Strata** engine install/discovery (`strata-control` + shape engine `q4_lite` / `nemochonk` / `hy4` under `%LOCALAPPDATA%\Paragrav\bin\strata\`, SHA-256 verified, default endpoint `http://127.0.0.1:8080`, API key via `STRATA_API_KEY`), Hugging Face `.gguf` search/download, and local disk `.gguf` scanning.
5. Open the **Orchestrator** tab to enable **Hybrid Orchestrator**, pair any combination of **Google Account**, **Local**, and **Custom API Key** models as **Planner** and **Executor**, and inspect the live `Hybrid` pill in the composer.
6. *(Optional — Companion BYOK Proxy)* Use **Export** in **Profiles** to save a passphrase-encrypted `agy-byok-bundle-v1` file (`PBKDF2-SHA256` + `AES-256-GCM`), then import and launch it with `agy-byok-proxy`:
   ```bash
   agy-byok-proxy import my-keys.agy-byok.json --enable
   agy-byok-proxy launch
   ```

## 3. Dual-Engine Mode: Antigravity & OpenCode

Paragrav supports switching between two mutually exclusive engines from the native React **Settings ➔ Engine** screen (also accessible from OpenCode's inline **Manage** button in the model picker):

- **Antigravity Engine (default):** Google's patched `language_server` core.
- **OpenCode Engine:** Optional open-source coding agent runtime (`opencode serve`, loopback port `45273` / dev `45274`) powered by OpenCode's official web SPA embedded cleanly inside Paragrav with full theme parity (Light/Dark/System), native Android AI Models & API Keys dialog, and Engine Settings controls.
- **On-Demand Binary (Zero APK Bloat):** Download the official ARM64 / Windows x64 archive from GitHub Releases (`anomalyco/opencode`) or import a local binary. On Android, the binary's ELF64/AArch64 header is inspected automatically to launch Bionic/static binaries directly or glibc binaries via Paragrav's bundled glibc loader + `liblse_compat.so` (strictly rejecting musl builds). On Windows Desktop, `opencode.exe` runs inside a Windows Job Object (`KILL_ON_JOB_CLOSE`) with SHA-256 verification and automatic crash restart.
- **Automatic BYOK, Local AI & MCP Sync:** Paragrav pulls all enabled BYOK wire protocols (`openai`, `anthropic`, `genai`, `commandcode`), Local AI, and Hybrid Orchestrator profiles into `opencode.json` using `{env:PARAGRAV_GATEWAY_TOKEN}` (never persisting plaintext tokens to disk), sanitizes `/` in model map keys while preserving exact upstream model IDs, syncs `mcp_config.json` ↔ `opencode.json`, and preserves user-owned config.
- **Context Handoff (Antigravity ↔ OpenCode):** Because the two engines store conversations in separate internal formats, use **Send context to OpenCode** (in Engine Switcher) or **Context Handoff** (in the OpenCode `+` menu) to export/import a bounded Markdown summary of the conversation. Project files on disk and `AGENTS.md` are shared automatically.
- **Security Isolation:** `OPENCODE_SERVER_PASSWORD` is generated per boot and passed only via process environment; the loopback reverse proxy injects `Authorization: Basic` server-side after constant-time session cookie/header/token checks and rejects foreign `Origin` headers with `403`. Starting one engine automatically stops the other to prevent memory exhaustion.

## 4. UI, Custom Themes, Touch & Desktop Ergonomics

Paragrav defaults to **System** theme and delivers crisp **Light** (`#FBF9F7` / `#FFFFFF` / `#3185FF`), **Dark** (`#131314` / `#1E1F20` / `#8AB4F8`), and **System** palettes, **30 localized UI languages** (`web/i18n/`), and **custom theme passthrough** (`data-agy-custom-theme`) with sectioned Settings (**Preferences**, **Agent**, **System**), universal `×` search clear buttons, durable sidebar **Group By** persistence, and **Keep Screen On**.

### Android Touch, Native Sheets & Performance Controls
- **Native Android Bottom Sheets & Full-Featured Lazy-CSS Modals:** On Android, **Updates**, **Google Accounts**, and **Remote Desktop** auto-delegate to smooth 60/120Hz native Android Framework bottom sheets (`com.paragrav.ui.sheets`) with 1:1 finger-tracking drag-to-dismiss, Light/Dark/Ambient theme sync, Back-gesture dismissal, and live state sync back to the workbench (Windows 11 Desktop and Remote Control sessions use the JS modals seamlessly). **AI Models & API Keys (BYOK / Hybrid Orchestrator / Local AI)** and **Catalogue (Plugins, Skills & MCP)** open their 100% full-featured Paragrav modals with lazy on-demand modal CSS so zero features or metadata are lost while cold startup remains fast.
- **Compositor-Smooth Scrolling & Push-Drawers:** Vertical scrolling runs unblocked on Chromium's GPU compositor via two-phase passive-first touch gesture arming and cached layout metrics, paired with 100vw GPU-composited push-drawers (Conversations, Settings, Right panel), edge-swipe open/close (excluding horizontal scrollers, code blocks, and terminals), deferred scroll-slop tap highlights, and opaque zero-flash modal shields.
- **Lite Motion / Performance Mode:** Toggle **Settings ➔ Appearance ➔ Lite Motion Mode** (works live on both Android and Windows 11 Desktop, persisted via `paragrav.liteMotion`) to disable expensive `backdrop-filter` glass blurs in favor of crisp high-opacity tinted surfaces, pause Ambient Glass breathing & decorative shimmer/wave animations, and snap drawer/sheet/tap transitions to `<= 90ms` for maximum responsiveness and battery life on lower-end devices.
- **Native Display & Haptics:** Configure **Settings ➔ General ➔ Screen ➔ Keep Screen On** (synced with Voice Mode) and **Settings ➔ General ➔ Touch & Haptics ➔ Touch Vibration**.
- **Media Zoom, Terminal & IME:** Full-resolution image and Mermaid diagram lightbox with pinch-to-zoom, inertial pan, double-tap, vertical drag-to-dismiss, and multi-attachment full-resolution gallery switching (`media_zoom`; PDF attachments open directly in the built-in PDF viewer), inertial mobile terminal scroll with floating Copy/Paste pill, and smooth Android 11+ IME keyboard inset tracking.

### Windows 11 Desktop Ergonomics
- **Integrated Chrome & System Tray:** Unified 38px DWM frameless titlebar with Aero Snap (switchable via `--native-titlebar`), 24px bottom status bar (workspace, core/gateway health, active model, zoom, theme toggle, shortcuts), resizable left sidebar & right panel, and persistent tray menu (**Show/Hide**, **New Conversation**, **Theme**, **Open Workspace Folder**, **Toggle Standalone/Core**, **DevTools**, **Restart Core**, **Minimize to Tray on Close**, **Quit**).
- **Native Notifications & Pickers:** HWND-owned Windows Explorer folder/model pickers and Action Center / taskbar flash notifications that jump directly to the conversation when clicked.
- **Keyboard Shortcuts:**

| Shortcut | Action | Shortcut | Action |
| :--- | :--- | :--- | :--- |
| `Ctrl+N` | New conversation | `Ctrl++` / `Ctrl+-` / `Ctrl+0` | Zoom in / out / reset 100% |
| `Ctrl+K` | Quick search | `Ctrl+/` | Open keyboard shortcuts sheet |
| `Ctrl+B` | Toggle left sidebar | `F11` | Toggle borderless fullscreen |
| `Ctrl+\` | Toggle right panel | `F12` | Toggle WebView2 DevTools |
| `Ctrl+,` | Open Settings | `Esc` | Dismiss active modal / popover |

## 5. Managing Multiple Google Accounts

1. Open **Settings ➔ Account ➔ Google Accounts** (or **Saved Accounts** on the sign-in screen).
2. Click/tap **+ Add Account** to sign in via Chrome Custom Tabs (Android) or your default browser (Windows); switching back from **Use BYOK Only** via **Sign in with Google** automatically resumes your saved account without a fresh login.
3. View isolated **Weekly** and **5-Hour** quota bars per account and switch instantly without restarting the core server.

### AI Telemetry & Observatory
Open the **Model** picker and tap the activity-pulse icon left of the quota gauge to open **AI Telemetry** (Quick Pulse):
- **Quick Pulse Sheet:** Filter by **Time Range** (`1h` / `24h` / `7d` / `30d`), and open the **Filters** sheet to narrow by **Model**, **Account / Pool / Key**, **Status**, or **SLO Mode** (**Smart Context** default scales latency thresholds with prompt length; **Strict** uses legacy 5s/8s limits). Inspect the Service Status banner, **Decode Speed** (`tok/s`, Prefill speed, ITL ms, sparkline), **Tokens & Thinking** (4-segment Uncached In / Cache / Thinking / Out bar), **Requests & Health**, **Est. Cost** (with cache savings), interactive scrubbing **Throughput & TTFT** chart, and top-5 **Recent Traces** (click any trace to jump directly to its expanded Traffic waterfall). Confirm-tap **Reset** clears history and live counters on both Kotlin and Go sidecars.
- **Expand Observatory:** Tap the expand icon to open the full-screen 6-tab hybrid dashboard (Bento grid on Desktop `>= 960px`):
  - **Overview:** Decode Speed + period delta, Total Tokens, Est. Spend + Cache Savings, SLO Health, status banner, `Linear | Log | 100%` + `Trim Idle` Token Breakdown chart with tap-to-inspect readouts, scrubbing Throughput & TTFT chart, Latency Distribution (TTFT / P50 / P95 / P99 + Avg Context + ITL), and Optimization Advisor insights.
  - **Tokens & Cost:** 30-day cost projection vs editable daily FinOps budget (`localStorage`), editable per-model custom USD/1M token rates, Prompt Cache ROI (`cacheSavingsUsd` + `prefillSavedMs`), live **Provider Balances** sync (OpenRouter / DeepSeek / CommandCode / xAI), 4-segment token history, Context Size Distribution histogram, and per-model token/cost table.
  - **Traffic:** Real-time search, sort (`Newest`, `Slowest`, `Largest Ctx`, `Highest Cost`, `Fastest Decode`), filter chips (`All`, `Slow`, `429`, `Errors`, `Cached`, `Thinking`, `Retried`, `Hybrid`), and expandable request cards with a 5-stage waterfall (`DNS + TLS` → `Upload/Queue` → `Prefill (TTFT)` → `Thinking` → `Decode Stream`), finish-reason/burst badges, redacted error snippets, and **Copy JSON**.
  - **Compare:** Toggle **Models** vs **Accounts / Keys**, Speed/Latency and Cost/Speed Pareto scatter charts, multi-line speed comparison chart, interactive **30d Heatmap** / **7×24 Punchcard** activity matrix (metric switch across Requests, Tokens, Cost, Errors; tap any cell for exact metrics), per-entity efficiency scores, 4-segment stacked bars, and uptime strips.
  - **Status & Failover:** Global Reliability strip, Smart vs Strict SLO switcher, error taxonomy breakdown (`429`, `5xx`, `Network/TLS`, `401/403`, `Client 4xx`, `Aborted`), per-provider cards with live cooldown countdown tickers, **View Full Error**, **Ping Test**, **Sync Balance**, **Clear Cooldown / Reset Health**, and **Recent Failover Switches**.
  - **Local AI:** Local AI hardware & runtime card (GPU VRAM ring gauge, CUDA/Vulkan/OpenCL/NPU readiness badges, CPU/RAM, backend/port) and Local Pool telemetry KPIs.
  - **Keyboard Shortcuts (Desktop):** `1`–`6` switch Observatory tabs, `Space` toggles live pause/resume, `/` jumps to Traffic search, and `Esc` closes picker/drawer/modal.
- **Export & Retention:** Export filtered snapshots as **Report MD** (summarized Markdown report), **JSON**, or **CSV** (up to 1,000 recent rows in the selected range, formula-injection safe). Data is stored privately (`0600`) in `ai_telemetry_v1.json` with 48-hour hourly buckets and 30-day daily retention; API keys/tokens are redacted before saving.

### Official xAI / Grok Build Accounts (API Key & OAuth 2.0 PKCE)
Open **Settings ➔ Account ➔ Manage Account**, switch **Account Provider** to **xAI / Grok**, and connect with either:
- **Official API Key (`xai-...`):** Validated via `GET https://api.x.ai/v1/models` (links to `https://console.x.ai`).
- **Official OAuth 2.0 + PKCE (S256):** Supply a user-registered xAI OAuth Application (`oauth_client_...`) and optional client secret/scopes/callback port (default ephemeral; ports `45257..45274` are reserved by Paragrav). Token discovery uses `https://auth.x.ai/.well-known/openid-configuration` with `/oauth2/*` fallback and refreshes expired OAuth tokens automatically without restarting core.

Account tokens, refresh tokens, and client secrets are never exposed in UI/status JSON and are redacted from logs and errors. Multiple xAI accounts can be saved and switched safely; no unofficial CLI proxy or hardware spoofing is used.

### Official ChatGPT Accounts ("Sign in with ChatGPT" OAuth 2.0 + PKCE & OpenAI API Key)
Open **Settings ➔ Account ➔ Manage Account**, switch **Account Provider** to **ChatGPT**, and connect with either:
- **Official "Sign in with ChatGPT" OAuth 2.0 + PKCE (S256):** Uses OpenAI's official dynamic-client flow (`client_id=dynamic_agent_client`, `agent_name_hint=Paragrav`, persistent `0600` `filesDir/config/chatgpt-host-id` stored as `ext_agent_host_id`, scope `chatgpt.tokens.use.direct`, resource `https://api.openai.com/v1`) via loopback `http://127.0.0.1:<port>/auth/callback` (ephemeral by default; optional existing `oaiapp_...` client ID or callback port avoiding Paragrav's reserved `45257..45274`). Model discovery filters `visibility == "list"` when present; inference uses `/v1/responses` (`openai_responses` wire protocol, always upstream SSE with `store: false`) and refreshes tokens automatically while honoring `earliest_refresh_at`.
- **OpenAI Platform API Key (`sk-...`):** Validated via `GET https://api.openai.com/v1/models` (links to `https://platform.openai.com`) and routed through `/v1/chat/completions` (`openai` wire protocol).

Access tokens, refresh tokens, and API keys are stored privately and are never exposed in status JSON, UI state, events, or logs. Multiple ChatGPT accounts (OAuth and API key) can be saved, switched, and removed safely.

### Official Claude Console Accounts (Multi-Account API Key Hub)
Open **Settings ➔ Account ➔ Manage Account** and switch **Account Provider** to **Claude** to store and switch between multiple official **Claude Console API keys** (`sk-ant-...`).
- Keys are validated via `GET https://api.anthropic.com/v1/models` and used for inference via `POST https://api.anthropic.com/v1/messages` (`anthropic` wire protocol) with `x-api-key` and `anthropic-version: 2023-06-01` (no `Authorization: Bearer` header sent to official `api.anthropic.com`), linking to `https://console.anthropic.com`.
- **Anthropic Policy Note:** Anthropic prohibits using consumer `claude.ai` (Pro/Max/Team/Enterprise) or Claude Code subscription OAuth tokens in third-party applications. Paragrav does not implement or accept consumer subscription OAuth for Claude and supports official Claude Console API keys only.

### Quota & Billing Display (CommandCode & xAI Management API)
- **CommandCode:** Tapping **Sync Quota** (or opening the CommandCode tab) fetches remaining monthly/purchased/free credits, plan tier, and rolling **5-Hour** and **Weekly** usage window bars via CommandCode's `/alpha/billing/credits`, `/alpha/billing/subscriptions`, and `/alpha/usage/summary` endpoints (best-effort; partial endpoint failures degrade gracefully).
- **xAI / Grok Build (Official Management API only):** Under any saved xAI account, tap **Billing & Quota** to optionally save your **Team ID** and **Management API Key** from `console.x.ai` (`Settings` → `Management Keys`). Paragrav then displays **Prepaid Balance** and UTC month-to-date spend using the official `https://management-api.x.ai` billing endpoints (`GET /v1/billing/teams/{team_id}/prepaid/balance` and `POST /v1/billing/teams/{team_id}/usage`). The Management API key is stored as a redacted secret and is never exposed in status JSON.

## 6. Remote Control & Android ⇄ Desktop Pairing

Paragrav Remote Control works in **both** **BYOK-Only / Without Account** mode and signed-in **Google Account (Hybrid)** mode across all combinations (Android BYOK-only ⇄ Desktop BYOK-only, Android BYOK-only ⇄ Desktop Google, Android Google ⇄ Desktop BYOK-only, and Google ⇄ Google):

- **Direct / LAN / Tunnel Mode (No Google Account Required — BYOK-Only & Standalone Ready):**
  1. **Windows Desktop (Remote Host):** Open **Settings ➔ Remote** (or **Settings** in Standalone `--no-core` mode). In BYOK-only mode, **Direct / LAN Remote Control (No Account Required)** is expanded by default — enable it (`0.0.0.0:45263`) to generate a 64-hex pairing token, QR code, and pairing link (`http://<lan-ip>:45263/?remote_token=...`). For remote access over 5G/Internet without a Google account, optionally set a **Custom / Tunnel Base URL** (such as Tailscale `https://my-pc.ts.net` or a Cloudflare Tunnel URL) to update the QR code and pairing link automatically.
  2. **Android (Remote Client):** Open **Settings ➔ Remote** (under **System**, opening natively inline), tap **Scan QR**, pick a **QR Image**, or paste the Direct Pairing Link directly. Android probes `/__paragrav_remote_info` without requiring Google sign-in, stores the pairing token privately, and opens Desktop's full live workbench (including Desktop BYOK keys and CUDA/GGUF Local AI) inside Android's isolated Dual-WebView (`http://127.0.0.1:45262`).
  3. **Switching Workspaces:** Tap the top-bar Desktop workspace pill or open **Settings ➔ Remote** to switch **Android ⇄ Desktop** instantly or **Disconnect**. Saved Direct Desktops show live online/offline status on Refresh even without a Google account.
- **Google Cloud Relay Mode (Optional — Signed-in Google Account):**
  - When signed into the same Google account on both Android and Windows Desktop, enable **Cloud WebRTC Remote Control (This PC)** in **Settings ➔ Remote** for automatic Cloud WebRTC discovery and remote access across networks.
- **Desktop API Keys (BYOK) from Remote Workspace:** Open **Settings ➔ Remote** or the Model Picker inside the Remote Desktop workspace to view, configure, or test BYOK API keys and Local AI directly on Desktop.

## 7. Catalogue (Plugins, Skills & MCP Servers)

1. Open **Settings ➔ Catalogue** (under **Agent**, rendered inline) or open **Plugins** (Marketplace) in the sidebar and select **Catalogue** for the modal sheet.
2. Browse **Installed**, **Plugins**, **Skills**, and **MCP** (18 non-Marketplace plugins, 48 curated skills, and 29 Android-ARM64-safe MCP servers) with 15-category filtering.
3. Install, configure, toggle, or uninstall items anytime from **Installed**; MCP configs (`mcp_config.json` inside the isolated core config directory) are written atomically with secret redaction and live ConnectRPC sync.

### Android MCP servers using `npx`
On Android, MCP clients spawn servers with a minimal environment. Install the server globally and point the entry at the bundled wrapper (`$PREFIX/bin/agy-mcp-github`):

```bash
pkg install nodejs npm
npm install -g @modelcontextprotocol/server-github
```

```json
{
  "mcpServers": {
    "github": {
      "command": "/data/user/0/com.paragrav/files/usr/bin/agy-mcp-github",
      "args": [],
      "env": {
        "GITHUB_PERSONAL_ACCESS_TOKEN": "ghp_...",
        "PATH": "/data/user/0/com.paragrav/files/usr/bin:/system/bin"
      }
    }
  }
}
```

## 8. Android Terminal, `pkg`, `agy-daemon`, Voice & Shizuku

### Package Management (`pkg` / `agy-pkg`) & Shared Storage (`noexec`)
```bash
pkg update && pkg install git python nodejs bash
agy-fix-paths   # rewrite hardcoded shebangs after global pip/npm installs
```

`pkg update` verifies the mirror's signed `InRelease` with the bundled Termux keyring before trusting package hashes. Unsigned indexes, expired `Valid-Until` dates, tampered metadata, older-than-accepted indexes, and `http://` repositories are rejected. To keep a custom repository, serve a signed `InRelease` over HTTPS and drop that repository's public key into `$PREFIX/etc/pkg/trusted.gpg.d/`. Plain HTTP is allowed only after setting `PKG_ALLOW_HTTP=1` in `$PREFIX/etc/pkg/repo.conf`.

> [!TIP]
> **Scripts in `/storage/emulated/0/`:** Android mounts shared storage with `noexec`, so `./script.sh` fails with `Permission denied`. Run scripts via their interpreter (`bash script.sh`, `python script.py`) and keep compiled binaries inside `$PREFIX/bin` or `$HOME/`. For git repos on shared storage:
> ```bash
> export GIT_CONFIG_NOSYSTEM=1
> git config --global --add safe.directory "$(pwd)"
> ```

### Background Tasks (`agy-daemon`), Alerts (`agy-notify`), Diagnostics & Backups (`agy-upgrade`)
```bash
agy-daemon status
agy-daemon task add --name "Nightly Clean" --cron "0 3 * * *" --command "rm -rf $HOME/tmp/*"
agy-daemon task add --name "Review Code" --delay 30m --prompt "Check test results and summarize changes"
agy-daemon task add --name "Battery Alert" --battery-below 15 --command "agy-notify post -t 'Low Battery' -m 'Save your work'"
agy-daemon task list
agy-system status
agy-logs --tail 50

# Back up / restore agent brain, skills, configs & pkg manifests (secrets excluded by default; add --include-secrets to include)
# Restore without a path uses only $HOME/agy-backups/latest.tar.gz. Shared-storage archives need an explicit path and --yes.
# Shell startup files (.bashrc, .profile) are skipped unless --include-shell-startup is set.
agy-upgrade backup
agy-upgrade backup /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz
agy-upgrade restore
agy-upgrade restore --yes /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz
```

### Voice Mode, Notifications & Shizuku
- **Voice Input & TTS:** Dictate via Android `SpeechRecognizer` or cloud transcription (**Google GenAI Audio**, Groq Whisper, OpenAI Whisper) and configure Dictation Language under **Settings ➔ Voice**.
- **Agent Notifications & Clean Stop:** Tap a finished-agent notification to jump directly to that conversation; tap **Stop** on the persistent status notification to cleanly stop the core server, gateway, wake locks, and `agy-daemon`.
- **Shizuku (`rish`):** Start [Shizuku](https://shizuku.rikka.app/), then run `rish -c "pm list packages -3"` or `rish -c "logcat -d -t 100"` in the terminal.

## 9. Troubleshooting & Upgrades

- **Upgrading Android automatically & without data loss:** Paragrav checks `Comzvy/Paragrav` GitHub Releases automatically on launch and presents an in-app **Updates** modal with release notes, resumable download, SHA-256 verification, and **Install Now** (also accessible under **Settings ➔ General ➔ Updates**). Official Paragrav `v1.0.0+` APKs are signed with the production RSA-4096 key and upgrade seamlessly in place.
- **Upgrading Windows 11 Desktop automatically:** Open **Settings ➔ General ➔ Updates** (or **Settings ➔ Auto-Updates** in Standalone Mode) to check, verify `SHA256SUMS.txt`, and install new releases in place; if Paragrav is installed in a read-only folder (e.g., `Program Files`), Paragrav stages the verified archive under `%LOCALAPPDATA%\Paragrav\updates\` with an **Open Update Folder** button.
- **Android `Permission denied` in `/storage/emulated/0/`:** Expected due to `noexec`; invoke via `bash` or `python` instead of `./script.sh`.
- **Android `rish: Server is not running`:** Start the Shizuku app and authorize Paragrav (`com.paragrav`).
- **Android core reload / `exit code 137` (`Trimming phantom processes`):** On Android 12+, parallel builds (`go`, `clang`, `ld.lld`, `cargo`) can exceed the default 32 phantom-process limit. Paragrav automatically caps default build parallelism (`GOMAXPROCS=2`, `CARGO_BUILD_JOBS=2`, `MAKEFLAGS=-j2`, `CMAKE_BUILD_PARALLEL_LEVEL=2`; explicit overrides are respected) and automatically disables the limit via Shizuku `rish` when `rish_shizuku.dex` is placed in `$PREFIX/share/rish/`. Without Shizuku, enable **Developer Options ➔ Disable child process restrictions**.
- **Windows Desktop starts in Standalone Mode:** Paragrav did not find `language_server.exe`; either keep using Standalone Mode for BYOK/Local AI or run `paragrav-desktop.exe --install-core <installer.exe>` / pass `--core-bin <path>`.
- **Windows Desktop logs & diagnostics:** Inspect `%LOCALAPPDATA%\Paragrav\logs\desktop.log`, `core.log`, `llama-server.log`, and the secret-free status file `desktop-runtime.json`.
- **UI Safe Mode & Patch Health Diagnostics:** Each Paragrav web patch runs inside an isolated runtime fault boundary (`window.__AG_GET_PATCH_HEALTH__()`). Append `?safeMode=1` (or set `sessionStorage.ag_safe_mode = '1'`; auto-armed after repeated failed boots with errors) to skip non-essential cosmetic UI patches while keeping core chat, BYOK, OAuth, and theme sync active; pass `?safeMode=0` to return to normal mode.
- **Automated Upstream Antigravity Tracking & Sync (CI + CLI):** [`.github/workflows/upstream-watch.yml`](../.github/workflows/upstream-watch.yml) polls Google's official Antigravity Hub auto-updater feed every 6 hours (or manually via **Workflow Dispatch**). When Google publishes a newer release, CI automatically evaluates all 11 `agy-patcher` binary patches and all 40 `web/main.js` patches against the embedded web bundle: if everything passes and the full verification gate succeeds, CI opens a ready Pull Request that shows the old and new core version and hashes. A person reviews that PR, merges it, and then publishes a pre-release or stable release if users should receive the new core. Merging to `main` does not publish. If any patch fails, CI leaves `main` untouched and opens/updates a deduplicated `upstream-update` diagnostic issue with exact module failures. Locally, run `(cd go && go run ./cmd/agy-build upstream watch)` to check Google's latest release, `(cd go && go run ./cmd/agy-build upstream evaluate [--build-id <id>] [--apply] [--bump-patch] [--json])` to evaluate or apply a verified upgrade, `(cd go && go run ./cmd/agy-build upstream sync)` to propagate `config/upstream.lock.json` metadata across Android, Core, Desktop, Runner, and CI, or `(cd go && go run ./cmd/agy-build upstream diagnose [--main-js <new_main.js>] [--json])` for a non-fail-fast `web/main.js` report.
- **Remote Desktop offline recovery:** Confirm the host machine is awake and reachable, then tap retry on the recovery overlay.
