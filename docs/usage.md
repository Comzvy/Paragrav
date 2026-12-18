# Usage Guide

[README](../README.md) · [Architecture](ARCHITECTURE.md) · [Docs Index](README.md) · [Release Notes](../RELEASE_NOTES.md)

## 1. Install & First Launch

1. Download `paragrav-vX.Y.Z-arm64.apk` and `SHA256SUMS.txt` from Releases and verify with `sha256sum -c SHA256SUMS.txt` (see [`.github/SECURITY.md`](../.github/SECURITY.md#apk-signing--provenance) for SLSA provenance and signing certificate verification).
2. Install the APK (enable *Install unknown apps* if prompted). First launch extracts the Bionic `$PREFIX` userland and verifies the core SHA-256 manifest via `libagy_native.so`.
3. Grant **All Files Access** so the agent and terminal can work in `/storage/emulated/0/` (grant **Microphone** for Voice Mode and **Camera** for Remote QR scanning if needed).
4. **No Google login required:** the core starts in local BYOK Gateway mode, so you can tap **Without Account** on the welcome screen and add a key in **Settings ➔ Account ➔ AI Models & API Keys**. Google sign-in is optional — only needed for Google-account models or **Hybrid** mode (**Use BYOK Only** and **Sign in with Google** switch between them at any time).

## 2. Terminal, `pkg` (`agy-pkg`) & Shared Storage (`noexec`)

Open the built-in terminal and bootstrap common CLI tools using the native Go `pkg` (`agy-pkg`) package manager:

```bash
pkg update && pkg install git python nodejs bash
```

If you install global Node or Python packages, rewrite hardcoded shebangs once using the Rust `agy-fix-paths` binary:

```bash
agy-fix-paths
```

> [!TIP]
> **Running scripts in `/storage/emulated/0/`:** Android mounts shared storage with `noexec`, so `./script.sh` fails with `Permission denied`. Always invoke scripts via their interpreter (`bash script.sh` or `python script.py`), and keep native compiled binaries inside `$PREFIX/bin` or `$HOME/`.
>
> For git repositories on shared storage, configure safe directory once:
> ```bash
> export GIT_CONFIG_NOSYSTEM=1
> git config --global --add safe.directory "$(pwd)"
> ```

## 3. Configuring BYOK Keys, Local AI (LiteRT-LM & GGUF), Failover & Hybrid Orchestrator

1. Open **Settings ➔ Models & Usage** (or **Account**) ➔ **AI Models & API Keys**, or tap **Without Account** on the welcome screen (or **Use API Key** on inline sign-in prompts).
2. In **Edit Profile**, choose one of the 10 provider presets (Gemini API, OpenRouter, OpenAI, Anthropic Claude, Custom Anthropic, DeepSeek, Groq Cloud, xAI Grok, Mistral/Codestral, or Custom/Local Ollama), enter your API key/Base URL, tap **Test Connection** to discover supported models, and optionally adjust per-model **Max ctx** (`maxTokens`).
3. In **Profiles**, enable multiple profiles and press-and-hold any card to drag-and-drop reorder priority. When a profile hits quota limits or errors, Paragrav automatically fails over to the next healthy profile.
4. Open the **Local** tab to run offline AI models directly on-device over loopback (`127.0.0.1:45272`):
   - **LiteRT-LM NPU / GPU / CPU (`.litertlm` / `.litert`):** Install the SHA-256-verified Google AI Edge LiteRT-LM runtime on demand (`$HOME/litert_runtime/lib/`) and run Hugging Face `.litertlm`/`.litert` models with automatic NPU/TPU hardware detection (Google Tensor TPU, Qualcomm Hexagon, MediaTek NeuroPilot, Samsung Exynos, Kirin, NNAPI) and graceful `NPU -> GPU -> CPU` fallback.
   - **GGUF (`llama.cpp` / `llama-server`):** Install `llama.cpp` in one tap and download/run ARM64 Hugging Face `.gguf` models via managed `$PREFIX/bin/llama-server` with idle auto-unload and automatic linker repair.
   - **Zero-Copy Shared Storage Models:** Scan internal/shared storage (`/storage/emulated/0/`) or import existing `.litertlm`, `.litert`, or `.gguf` files without duplicating weights; removing an external model entry from Paragrav never deletes your file in shared storage.
5. Open the **Orchestrator** tab to enable **Hybrid Orchestrator**, pick any combination of **Google Account**, **Local**, and **Custom API Key** models for **Planner** and **Executor**, and inspect the live `Hybrid` pill in the composer.
6. *(Optional — Desktop Companion Proxy)* Tap **Export** in **Profiles** to save a passphrase-encrypted `agy-byok-bundle-v1` file (`PBKDF2-SHA256` + `AES-256-GCM`), then import and launch it with the zero-dependency native Go **Desktop Companion BYOK Proxy** (`agy-byok-proxy`, no Node.js required):
   ```bash
   agy-byok-proxy import my-keys.agy-byok.json --enable
   agy-byok-proxy launch
   ```

## 4. Gemini 2026 UI, Custom Themes, Display & 1:1 Touchscreen Gestures

Paragrav defaults to **System** theme, **12px** font size, and **Desktop Mode** on first launch, delivering Gemini 2026 **Light**, **Dark**, and **System** palettes, **30 localized UI languages** (`web/i18n/`), and full **custom theme/preset passthrough** (`data-agy-custom-theme`) synchronized across Android system bars, real launcher splash screens (`LauncherDarkActivity` / `LauncherLightActivity` with the Paragrav 3D-faceted wing emblem), and the WebView workbench:

- **Unified Push-Drawers, Sectioned Settings & Zero-Flash Overlays:** Conversations, Settings (grouped into **Preferences**, **Agent**, and **System**, with Application settings consolidated into unified **General** plus dedicated **Voice** and **Permissions** screens), and Right sidebars slide as 100vw GPU-composited push-drawers with 1D parallax, durable sidebar **Group By** persistence across reloads, universal `×` clear buttons on search bars, multi-line model label wrapping, custom bottom-sheet pickers replacing native Android `<select>` popups, and opaque GPU-composited modal shields with zero 1-frame background flash.
- **Keep Screen On & Native Touch Vibration:** Toggle **Settings ➔ General ➔ Screen ➔ Keep Screen On** to keep the screen awake while Paragrav is foregrounded (automatically synchronized with Voice Mode), and toggle **Settings ➔ General ➔ Touch & Haptics ➔ Touch Vibration** to enable or mute tactile haptics across native Android and WebView gestures.
- **Edge-Swipe Navigation Drawer:** Swipe from the left edge to drag the navigation drawer open 1:1 with your finger and swipe horizontally to close, with velocity-aware settling and automatic exclusion inside horizontal scrollers, code blocks, and terminals.
- **Drag-to-Dismiss Sheets & Modals:** Pull down smoothly on Settings sheets and overlays (AI Models, Google Accounts, Marketplace Catalogue, Remote Desktop top-bar switcher) with backdrop scrubbing, subtle upward rubber-band damping, and fling-to-dismiss support, while **Settings ➔ Catalogue** and **Settings ➔ Remote** open natively as inline Settings screens.
- **Lightbox & Inline Image Zoom (`media_zoom`):** Pinch-to-zoom, pan with inertia, double-tap to zoom/reset, or drag vertically at 1x scale to dismiss images and Mermaid diagrams seamlessly across both the fullscreen lightbox (including side-panel card mode) and inline File Viewer / Artifact image previews (queued PDF attachments open directly in the built-in PDF viewer).
- **Inertial Terminal Scroll & Keyboard Tracking:** Flick to glide through long terminal buffers with momentum deceleration, enjoy smooth IME keyboard inset transitions (`WindowInsetsAnimation.Callback` on Android 11+), `>= 44–48dp` touch targets, and immediate tactile press feedback.

## 5. Managing Multiple Google Accounts

1. Open **Settings ➔ Account ➔ Google Accounts** (or tap **Saved Accounts** on the sign-in screen).
2. Tap **+ Add Account** to sign in with an additional Google account via Chrome Custom Tabs; returning from **Use BYOK Only** via **Sign in with Google** automatically resumes the saved active/previous Google account without a fresh login.
3. Inspect each account's isolated **Weekly** and **5-Hour** quota bars, and tap an account to switch immediately without restarting the core server.

## 6. Pairing Remote Desktop

1. Start the Desktop companion app on your computer and open its Remote Control pairing QR code or link.
2. On Android, open **Settings ➔ Remote** (under **System**, opening natively as an inline Settings screen, or tap **Open Remote** from **Settings ➔ Credentials**).
3. Scan the QR code with your camera or paste the link, then use the **Android ⇄ Desktop** switcher to jump between local mobile projects and your desktop workspace.
4. *(Optional — Android API Keys on Remote Desktop)* Open the Remote Desktop Model Picker and enable **Android API Keys (BYOK)** using **Desktop Loopback** (1-tap automatic proxy over any network/5G) or **Direct LAN / Tailscale** (zero files written on Desktop).

## 7. Installing Skills, Plugins & MCP Servers

1. Open **Settings ➔ Catalogue** (under **Agent**, opening natively as an inline Settings screen) or open **Plugins** (Marketplace) in the sidebar and tap the **Catalogue** card to open the swipe-down modal sheet.
2. Browse the 4 tabs (**Installed**, **Plugins**, **Skills**, **MCP**) featuring **18 non-Marketplace plugins**, **48 curated skills**, and **29 Android-ARM64-safe MCP servers** with automatic 15-category filtering via the Category bottom sheet.
3. Install, configure, toggle, or uninstall extensions and MCP servers (`~/.gemini/config/mcp_config.json`, secret-redacted) anytime from the **Installed** tab (bi-directionally synced with Customizations and live ConnectRPC MCP state).

### MCP servers that run through `npx`

MCP clients spawn servers with a minimal environment (no `LD_LIBRARY_PATH` and minimal `PATH`). Install the server globally and point the MCP entry at the launcher wrapper (`$PREFIX/bin/agy-mcp-github`):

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

## 8. Background Tasks (`agy-daemon`), Notifications (`agy-notify`), Diagnostics (`agy-env`) & Backups (`agy-upgrade`)

Schedule persistent jobs that run under the foreground service even when the screen is off:

```bash
# Check daemon status (0 idle wakeups via Linux poll + inotify + pipe2)
agy-daemon status

# Schedule a recurring cron shell job
agy-daemon task add --name "Nightly Clean" --cron "0 3 * * *" --command "rm -rf ~/.gemini/tmp/*"

# Schedule a delayed AI prompt
agy-daemon task add --name "Review Code" --delay 30m --prompt "Check test results and summarize changes"

# Watch a file or monitor battery level
agy-daemon task add --name "Battery Alert" --battery-below 15 --command "agy-notify post -t 'Low Battery' -m 'Save your work'"

# List tasks, inspect logs/system diagnostics (Go agy-env multi-call), or cancel alerts
agy-daemon task list
agy-system status
agy-logs --tail 50
agy-notify cancel -t "Battery Alert"

# Back up / restore agent brain, skills, configs, and pkg manifests
# (credentials/tokens are excluded by default; pass --include-secrets to archive them)
agy-upgrade backup                                                # app-private $HOME/agy-backups (in-place upgrades)
agy-upgrade backup /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz  # survives app uninstall / clean install
agy-upgrade restore /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz
```

## 9. Voice Mode, Mobile Controls & Optional Shizuku

- **Voice Input & TTS:** Tap the microphone button in the composer to dictate via Android `SpeechRecognizer` or cloud transcription (Gemini Audio / Groq Whisper / OpenAI Whisper), and configure Dictation Language and voice options under **Settings ➔ Voice**.
- **Touch, Media Zoom & Terminal Shortcuts:** Pinch/wheel zoom, drag-pan, vertical drag-to-dismiss, or double-tap any chat image or Mermaid diagram (with fullscreen lightbox and long-press popup suppression). Use the built-in mobile terminal toolbar, inertial touch scroll, native in-place selection with floating Copy/Paste pill & Android ActionMode Paste, and native Go `termux-clipboard-get` / `termux-clipboard-set` for quick copy/paste. Long-press any project folder to open **Project Settings**, toggle **Desktop Mode** under **Settings ➔ Appearance**, and use 1:1 edge-swipe, swipe-down gestures, or Android hardware **Back** to navigate and dismiss sheets cleanly.
- **Agent Notifications & Clean Shutdown:** Enable agent alerts in Settings to receive desktop-style native Android notifications when an agent finishes or needs action (tap a notification to jump directly to that conversation). Tap **Stop** on the persistent monochrome Android notification to stop the core server, gateway, wake locks, and `agy-daemon` cleanly.
- **Shizuku (`rish`):** Start the [Shizuku](https://shizuku.rikka.app/) app on your device, then run `rish -c "pm list packages -3"` or `rish -c "logcat -d -t 100"` from the built-in terminal.

## Troubleshooting & Upgrades

- **Upgrading without losing data:** Official Paragrav `v1.0.0+` releases are signed with the production RSA-4096 key and install directly over earlier Paragrav `v1.0.0+` installs while preserving all data. If migrating from an earlier pre-Paragrav build (different package ID / `versionCode` or legacy debug keystore), run `agy-upgrade backup /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz`, uninstall the old app once, install the latest Paragrav APK, and run `agy-upgrade restore /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz`.
- **`Permission denied` running a script in `/storage/emulated/0/`:** Caused by Android's `noexec` mount flag on shared storage. Run `bash your_script.sh` or `python your_script.py` instead of `./your_script.sh`.
- **`rish: Server is not running`:** Open the Shizuku app and ensure its service is running and authorized for Paragrav (`com.paragrav`).
- **Remote Desktop shows offline recovery:** Verify the desktop host is awake and connected to the internet, then tap retry on the recovery overlay.
