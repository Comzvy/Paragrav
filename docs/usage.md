# Usage Guide

[README](../README.md) · [Architecture](ARCHITECTURE.md) · [Docs Index](README.md) · [Release Notes](../RELEASE_NOTES.md)

## 1. Install & First Launch

### Paragrav for Android
1. Download `paragrav-vX.Y.Z-arm64.apk` and `SHA256SUMS.txt` from Releases and verify with `sha256sum -c SHA256SUMS.txt` (see [`.github/SECURITY.md`](../.github/SECURITY.md#apk-signing--provenance) for SLSA provenance and signing certificate verification).
2. Install the APK (enable *Install unknown apps* if prompted). First launch extracts the Bionic `$PREFIX` userland and verifies the core SHA-256 manifest.
3. Grant **All Files Access** so the agent and terminal can work in `/storage/emulated/0/` (grant **Microphone** for Voice Mode and **Camera** for Remote QR scanning if needed).
4. **No Google login required:** tap **Without Account** on the welcome screen and add a key in **Settings ➔ Models & Usage** (or **Account**) ➔ **AI Models & API Keys**. Google sign-in is optional (**Use BYOK Only** and **Sign in with Google** switch cleanly at any time).

### Paragrav for Desktop (Windows 11)
1. Ensure Microsoft Edge WebView2 Runtime is installed (included by default on Windows 11) and launch `paragrav-desktop.exe`.
2. **Core Binary (`language_server.exe`):** Paragrav Desktop automatically checks `--core-bin`, saved preferences, `%LOCALAPPDATA%\Paragrav\core\v2.42.0\language_server.exe`, `<exeDir>\core\language_server.exe`, and any existing host Antigravity install (`%LOCALAPPDATA%\Programs\antigravity\resources\bin\language_server.exe`). To extract `language_server.exe` (plus Remote Control companions) from an official Windows installer into Paragrav's isolated core folder, run once:
   ```powershell
   .\paragrav-desktop.exe --install-core C:\path\to\AntigravitySetup.exe
   ```
3. **Standalone & Headless Modes:** If no core binary is present (or when launched with `--no-core`), Paragrav Desktop automatically opens its built-in **Standalone Mode** for immediate BYOK and Local AI chat. Pass `--headless` to run all backend/workbench services without opening a Win32 window, `--data-dir <path>` (or `PARAGRAV_DATA_DIR`) to isolate profiles, or `--native-titlebar` to use the standard Windows titlebar.
4. **Strict Profile Isolation:** All Desktop configs, OAuth tokens, logs, models, and WebView2 data stay inside `%LOCALAPPDATA%\Paragrav` with owner-only Windows ACLs and never modify your host Windows user profile.

## 2. BYOK Keys, Local AI & Hybrid Orchestrator

Shared across Android and Windows 11 Desktop:

1. Open **Settings ➔ Models & Usage** (or **Account**) ➔ **AI Models & API Keys**, or tap/click **Without Account** on the welcome screen.
2. In **Edit Profile**, choose one of the **10 provider presets** (**Google GenAI API**, OpenRouter, OpenAI, Anthropic Claude, Custom Anthropic, DeepSeek, Groq Cloud, xAI Grok, Mistral/Codestral, or Custom/Local Ollama), enter your API key/Base URL, run **Test Connection** to discover models, and optionally tune per-model **Max ctx** (`maxTokens`).
3. In **Profiles**, enable multiple profiles and drag to reorder priority (press-and-hold on Android). When a profile hits quota limits or errors, Paragrav automatically fails over to the next healthy profile.
4. Open the **Local** tab to run offline models over loopback (`127.0.0.1:45272`) with idle auto-unload:
   - **Android — LiteRT-LM NPU / GPU / CPU (`.litertlm` / `.litert`):** Install the SHA-256-verified Google AI Edge LiteRT-LM runtime on demand (`$HOME/litert_runtime/lib/`) with automatic hardware detection (Google Tensor TPU, Qualcomm Hexagon, MediaTek NeuroPilot, Samsung Exynos, Kirin, NNAPI) and graceful `NPU -> GPU -> CPU` fallback.
   - **Android — GGUF (`llama-server`) & Zero-Copy Storage:** Install `llama.cpp` in one tap, download ARM64 Hugging Face `.gguf` models, or scan/import existing `.litertlm`/`.litert`/`.gguf` files directly from `/storage/emulated/0/` without copying weights (removing an external entry never deletes your file).
   - **Windows 11 Desktop — CUDA / Vulkan / CPU `llama-server.exe` & Ollama:** Automatic GPU and live NVIDIA VRAM detection (`nvidia-smi`), 1-click installation of official Windows x64 `llama.cpp` CUDA/Vulkan/CPU builds into `%LOCALAPPDATA%\Paragrav\bin\llama-cpp\`, automatic **Ollama** discovery (`127.0.0.1:11434`), Hugging Face `.gguf` search/download, and local disk `.gguf` scanning.
5. Open the **Orchestrator** tab to enable **Hybrid Orchestrator**, pair any combination of **Google Account**, **Local**, and **Custom API Key** models as **Planner** and **Executor**, and inspect the live `Hybrid` pill in the composer.
6. *(Optional — Companion BYOK Proxy)* Use **Export** in **Profiles** to save a passphrase-encrypted `agy-byok-bundle-v1` file (`PBKDF2-SHA256` + `AES-256-GCM`), then import and launch it with `agy-byok-proxy`:
   ```bash
   agy-byok-proxy import my-keys.agy-byok.json --enable
   agy-byok-proxy launch
   ```

## 3. UI, Custom Themes, Touch & Desktop Ergonomics

Paragrav defaults to **System** theme and delivers crisp **Light** (`#FBF9F7` / `#FFFFFF` / `#3185FF`), **Dark** (`#131314` / `#1E1F20` / `#8AB4F8`), and **System** palettes, **30 localized UI languages** (`web/i18n/`), and **custom theme passthrough** (`data-agy-custom-theme`) with sectioned Settings (**Preferences**, **Agent**, **System**), universal `×` search clear buttons, durable sidebar **Group By** persistence, and **Keep Screen On**.

### Android Touch & Display Controls
- **Unified Push-Drawers & Zero-Flash Sheets:** 100vw GPU-composited push-drawers (Conversations, Settings, Right panel) with 1D parallax, edge-swipe open/close (smartly excluding horizontal scrollers, code blocks, and terminals), drag-to-dismiss sheets, and opaque modal shields with zero 1-frame flash.
- **Native Display & Haptics:** Configure **Settings ➔ General ➔ Screen ➔ Keep Screen On** (synced with Voice Mode) and **Settings ➔ General ➔ Touch & Haptics ➔ Touch Vibration**.
- **Media Zoom, Terminal & IME:** Pinch-to-zoom, inertial pan, double-tap, and vertical drag-to-dismiss on images and Mermaid diagrams (`media_zoom`; PDF attachments open directly in the built-in PDF viewer), inertial mobile terminal scroll with floating Copy/Paste pill, and smooth Android 11+ IME keyboard inset tracking.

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

## 4. Managing Multiple Google Accounts

1. Open **Settings ➔ Account ➔ Google Accounts** (or **Saved Accounts** on the sign-in screen).
2. Click/tap **+ Add Account** to sign in via Chrome Custom Tabs (Android) or your default browser (Windows); switching back from **Use BYOK Only** via **Sign in with Google** automatically resumes your saved account without a fresh login.
3. View isolated **Weekly** and **5-Hour** quota bars per account and switch instantly without restarting the core server.

## 5. Remote Control & Android ⇄ Desktop Pairing

- **Windows Desktop as Remote Host:** Open **Settings ➔ Remote** on Paragrav Desktop and enable the opt-in **LAN Remote Control Host** (`0.0.0.0:45263`) to generate a per-session 64-hex pairing token and QR code/link.
- **Android as Remote Client:** Open **Settings ➔ Remote** (under **System**, opening natively inline), scan the QR code or paste the link, and use the **Android ⇄ Desktop** switcher to jump between local mobile and desktop workspaces.
- **Android BYOK on Remote Desktop:** Open the Remote Desktop Model Picker on Android and enable **Android API Keys (BYOK)** via **Desktop Loopback** (Mode A — 1-tap automatic proxy over any network/5G) or **Direct LAN / Tailscale** (Mode B — zero files written on Desktop).

## 6. Catalogue (Plugins, Skills & MCP Servers)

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

## 7. Android Terminal, `pkg`, `agy-daemon`, Voice & Shizuku

### Package Management (`pkg` / `agy-pkg`) & Shared Storage (`noexec`)
```bash
pkg update && pkg install git python nodejs bash
agy-fix-paths   # rewrite hardcoded shebangs after global pip/npm installs
```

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
agy-upgrade backup
agy-upgrade backup /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz
agy-upgrade restore /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz
```

### Voice Mode, Notifications & Shizuku
- **Voice Input & TTS:** Dictate via Android `SpeechRecognizer` or cloud transcription (**Google GenAI Audio**, Groq Whisper, OpenAI Whisper) and configure Dictation Language under **Settings ➔ Voice**.
- **Agent Notifications & Clean Stop:** Tap a finished-agent notification to jump directly to that conversation; tap **Stop** on the persistent status notification to cleanly stop the core server, gateway, wake locks, and `agy-daemon`.
- **Shizuku (`rish`):** Start [Shizuku](https://shizuku.rikka.app/), then run `rish -c "pm list packages -3"` or `rish -c "logcat -d -t 100"` in the terminal.

## 8. Troubleshooting & Upgrades

- **Upgrading Android without data loss:** Official Paragrav `v1.0.0+` APKs are signed with the production RSA-4096 key and upgrade in place. When migrating from a pre-Paragrav build (different package ID / `versionCode` or legacy debug keystore), run `agy-upgrade backup /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz`, uninstall the old build, install Paragrav, and run `agy-upgrade restore /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz`.
- **Android `Permission denied` in `/storage/emulated/0/`:** Expected due to `noexec`; invoke via `bash` or `python` instead of `./script.sh`.
- **Android `rish: Server is not running`:** Start the Shizuku app and authorize Paragrav (`com.paragrav`).
- **Windows Desktop starts in Standalone Mode:** Paragrav did not find `language_server.exe`; either keep using Standalone Mode for BYOK/Local AI or run `paragrav-desktop.exe --install-core <installer.exe>` / pass `--core-bin <path>`.
- **Windows Desktop logs & diagnostics:** Inspect `%LOCALAPPDATA%\Paragrav\logs\desktop.log`, `core.log`, `llama-server.log`, and the secret-free status file `desktop-runtime.json`.
- **Remote Desktop offline recovery:** Confirm the host machine is awake and reachable, then tap retry on the recovery overlay.
