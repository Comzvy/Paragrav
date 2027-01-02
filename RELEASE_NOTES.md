# Release Notes — Paragrav

> **Paragrav `v1.1.5` (`versionCode 50`, upstream `language_server` `v2.43.1`):** Unified AI workbench for **Android (ARM64)** and **Windows 11 Desktop (x64)** featuring Dual-Engine **Antigravity & OpenCode** switching, Paragrav Light/Dark/System & custom theme parity, Paragrav 3D-faceted wing emblem iconography, on-device Local AI, BYOK & Hybrid Orchestrator routing, standalone Android Core + Web bundle updates, Windows Installer (`.exe`) + portable ZIP, dedicated `45257..45274` loopback ports with dynamic free-port fallback, security hardening, and native mobile & desktop ergonomics. See [Architecture](docs/ARCHITECTURE.md) and [Usage Guide](docs/usage.md).

> Official Paragrav `v1.0.0+` Android APKs are signed with the RSA-4096 production release key ([Security & Signing](.github/SECURITY.md#apk-signing--provenance)) and published on [GitHub Releases](https://github.com/Comzvy/Paragrav/releases); `v1.0.0+` upgrades seamlessly in place.

## v1.1.6-rc.27

Paragrav `v1.1.6-rc.27` (`versionCode 77`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.26`, `v1.1.6-rc.25`, `v1.1.5`, and earlier `v1.x` releases.

- **Mobile Settings Strict-Mode Fix (`e694a99`):**
  - Fixed `ReferenceError: E is not defined` (and undeclared `F`, `G`) when opening mobile Settings (`nYc`) with **Desktop Mode** disabled by restoring `var ` before `E=` after the injected `__agSettingsNavigateScreen` `useEffect` in `PatchEmbeddedSettingsScreens`.
  - Added the `embedded_settings:nav_bridge_var_decl` guard in `VerifyPatchedContent` to catch broken comma-separated `var` chains in the Settings screen patch.
  - Upgraded the hunk-level declaration scanner in `strict_invariants_test.go` to a JavaScript lexer handling strings, template literals, comments, regex literals, and balanced initializers, and added `TestMobileSettingsRendersInStrictMode` (Node `vm` strict-mode execution across all 10 mobile Settings paths and Desktop Mode toggle).

---

## v1.1.6-rc.26

Paragrav `v1.1.6-rc.26` (`versionCode 76`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.25`, `v1.1.6-rc.24`, `v1.1.5`, and earlier `v1.x` releases.

- **Mobile Settings Crash Fix (`22d7723`):**
  - Fixed `TypeError: Cannot read properties of undefined (reading 'get')` when opening Settings after disabling **Desktop Mode** (`ej.Web.Mobile` narrow layout renders `nYc`, which overwrites `f` with `navHeading`). Updated `PatchMobileProjectSettings` to call `wk().get("settings")?.hideProjects` directly (and `qk()` on the legacy `v2.43.0` fallback), added a `VerifyPatchedContent` regression guard (`mobile_project_settings:hide_projs_hook`), and added `TestPatchMobileProjectSettingsUsesFeatureHook`.

---

## v1.1.6-rc.25

Paragrav `v1.1.6-rc.25` (`versionCode 75`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.24`, `v1.1.6-rc.23`, `v1.1.5`, and earlier `v1.x` releases.

- **Mobile Top / Bottom Bar Position Setting (`b00863a`):**
  - Added a **Navigation & Layout → Bar Position (`Top` / `Bottom`)** segmented toggle inside **Settings → Appearance** (English & Indonesian labels), persisted in `localStorage` (`paragrav.barPosition`) with zero-flash pre-paint hydration in `theme-bootstrap.js` and full global API parity (`__agGetBarPosition`, `__agSetBarPosition`, `__agGeminiUi.getBarPosition` / `setBarPosition`).
  - Moves all 5 mobile header bars cleanly to the bottom via pure CSS flex `order` / positioning (zero DOM reparenting): Chat Header & Empty/New-Chat Header (`<= 600px`, including floating pill clusters, flipped fade gradient, and tightened composer padding), Chats Drawer Header (`<= 520px`, with shifted floating Settings/New Chat FABs), Settings Drawer close row + Search Settings bar (with upward search results and close ghost parity), and Settings Main Pane header (with hamburger/close buttons and scrolled top border). Includes full Light/Dark/Custom Theme and Ambient Glass parity.
- **Mobile Header Pill Join Stability (`35c8985`):**
  - Kept the mobile header pill join pad anchored during left/right drawer transforms so joined capsules never shift or collapse mid-slide.
- **AI Telemetry Filter Sheet & Sort Picker Fix (`28214c1`):**
  - Fixed transparent filter sheet background and hidden sort select picker in AI Telemetry & Observatory v2.
- **Desktop Readability Polish (`7e945d9`):**
  - Improved text readability across the Windows Desktop workbench and standalone UI.

---

## v1.1.6-rc.24

Paragrav `v1.1.6-rc.24` (`versionCode 74`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.23`, `v1.1.6-rc.22`, `v1.1.5`, and earlier `v1.x` releases.

- **AI Telemetry & Observatory v2 (`b163ac9`, `dfba6a3`, `e44f3a1`, `cfa8ba0`):**
  - Redesigned AI Telemetry & Observatory v2 (Hybrid Unified v2) across Go, Android Kotlin, and WebView UI with richer reasoning/cache/latency breakdowns and CommandCode prompt-cache token extraction.
  - Made `telExtractReasoningTokens` self-contained in `telemetry.go` and updated SSE thinking test seeding.
- **Cross-Platform AI Bottleneck, Token-Waste & Wire-Parity Fixes (`7c6c126`, `bdfdeae`, `ea3c295`):**
  - **Shared Go BYOK & Catalog (`go/`):** Fixed `byokModelCostTier` ordering, preserved `disablePromptCaching`, expanded `IsReasoningModelID` accuracy, updated DeepSeek/Grok defaults, lifted the 32K output clamp, added deterministic 40-char tool-call ID caps, rolling Anthropic/OpenRouter Claude prompt caching, PDF `document` mapping, active-tool-loop-only reasoning replay, Mistral `stream_options` guard, CommandCode TTL static workspace cache, local `/props` TTL cache, HTTP `529` & thinking-budget `400` handling, and race-safe async telemetry persistence.
  - **Android Kotlin Proxy, Local AI & LiteRT-LM (`app/`):** Added X.AI token refresh and `Accept-Encoding: identity` on `/v1/chat/completions`, real tool-name mapping in CommandCode requests, Anthropic prompt caching/thinking round-trip/cache-token usage/EOF guards, CloudCode envelope unwrapping & duplicate thought cleanup in `TitleGenOptimizer.kt`, async `AiTelemetryStore` disk writes, single-candidate transient retry (5xx/529) & dynamic metadata stripping in cache session keys, big.LITTLE-aware thread defaults, Flash Attention guard for quantized `-ctv`, and LiteRT-LM usage reporting + HTTP `400` overflow handling.
  - **Windows Desktop (`desktop/`):** Unified `paragrav-local` routing through the gateway port (with `localAIPort` fallback), preserved `reasoning_effort` on non-official DeepSeek routes, added `inFlightRequests`/`BeginRequest()` idle-watcher protection, size-aware VRAM/layer estimation in `gpu.go`, decoupled Strata process lifetime from short RPC contexts with readiness probing, `signature_delta` forwarding, and leaner default `AGENTS.md` seeding.
  - **Remote BYOK Proxy, Web UI & Rules:** Protected literal `"nullable"` schema parameters in `byok-proxy.mjs`, preserved initial `cb.input` on Anthropic tool streams, unwrapped CloudCode title envelopes, replaced `g.options[0]` with `pickFamilyPreferredOpt`, persisted Hybrid model selections in `localStorage`, fixed `'Default'` effort labels for non-thinking models, and trimmed seeded `AGENTS.md` overhead.

---

## v1.1.6-rc.23

Paragrav `v1.1.6-rc.23` (`versionCode 73`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.22`, `v1.1.6-rc.21`, `v1.1.5`, and earlier `v1.x` releases.

- **BYOK, Third-Party AI Wire Parity & Performance Fixes (`bda457c`, `2463805`, `48b2567`):**
  - Activated Anthropic & OpenRouter Anthropic prompt caching (`cache_control: { type: "ephemeral" }`, max 3 breakpoints) across Go (`go/internal/byok/`), Android Kotlin (`GeminiWireTranslator.kt`), Desktop (`desktop/internal/gateway/`), and Remote MJS (`byok-proxy.mjs`), with `disablePromptCaching` honored everywhere including OpenRouter.
  - Added Anthropic **adaptive thinking** (`thinking: { type: "adaptive" }` + `output_config: { effort }`) for Claude 4.6/4.7+/5+ (no legacy `budget_tokens`), fixed `budget_tokens` vs `max_tokens` output headroom (>= 4,096 tokens) on legacy Claude models, and preserved `thinking` signatures / `redacted_thinking` / `reasoning_content` across tool turns.
  - Fixed OpenAI reasoning models (`o1`/`o3`/`o4`/`gpt-5`/`gpt-6`: `max_completion_tokens`, strip `temperature`/`top_p`, omit `reasoning_effort: "none"`) and GenAI thinking controls (`thinkingLevel` for Gemini 3, `thinkingBudget: 128` for Gemini 2.5 Pro on `"none"`).
  - Cleaned fabricated fallback effort lists (`go/pkg/byok/models.go`, `AiModelManager.kt`), stopped auto-compacting custom loopback endpoints (`ShouldCompactLocalPrompt`), fixed `429` exhaustion misclassification and model resolution downgrades, added cheaper title-generation model auto-switch, populated CommandCode workspace metadata (`workingDir`/structure/git info with TTL cache), removed redundant JSON deep clones, and added bounded 1× transient retry in Go & Kotlin.
  - Completed Desktop `openai_anthropic.go` parity (`response_format`, `stop_sequences`, `finish_reason: "length"` priority, signed `thinking_blocks` replay) and added unit tests across Go, Desktop, MJS, and Kotlin.
- **First-Run Notice Cards Ambient Glass Readability (`fca8e2a`):**
  - Improved contrast and legibility of the first-run Turbo and API key notice cards on the Ambient Glass theme.

---

## v1.1.6-rc.22

Paragrav `v1.1.6-rc.22` (`versionCode 72`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.21`, `v1.1.6-rc.20`, `v1.1.5`, and earlier `v1.x` releases.

- **Updates Sheet & Markdown Table Controls Polish (`f177e9a`):**
  - Replaced duplicate percentage badges on the Updates sheet header and **Paragrav** row with `"Downloading"` in `NativeUpdatesSheet.kt`, keeping a single `%` indicator beside the progress bar.
  - Sized `.md-table-action-btn` cleanly to `26×26px` (`14px` icon) and excluded it from the `48px` coarse-pointer touch-target override in `web/src/patches/gemini_ui/surfaces.js`.
  - Added touch-device auto-hide when idle (`@media (hover: none), (pointer: coarse)`) with event-driven reveal on table `scroll`, `touchmove`, and action-bar `click` (staying open while the table menu is expanded, hiding after 2s idle) in `web/src/patches/gemini_ui/dom-hooks.js`.
  - Added CSS contract and Node VM runtime tests in `go/internal/builder/webpatch/md_table_actions_test.go`.
- **AI Telemetry Hardening & Compile Fixes (`4875b6f`, `586cf59`):**
  - Hardened secret redaction, status filters, gzip/abort capture, and Observatory UI updates across `AiTelemetryStore.kt`, `CloudCodeHybridProxy.kt`, `GoByokSidecar.kt`, `go/internal/byok/`, and `web/src/patches/gemini_ui/telemetry.js`, and resolved Kotlin compile issues in `AiModelManager.kt` and `AiTelemetryStore.kt`.
- **Mobile Model Selector Pill Label (`b5c8361`):**
  - Showed the full DeepSeek label on the mobile model selector pill (`web/src/patches/gemini_ui/composer.js`, `dom-hooks.js`).
- **Desktop Local AI Strata Integration (`7c5e414`, `ad414de`):**
  - Integrated the headless Strata engine into Desktop Local AI (`desktop/internal/localai/`, `web/src/patches/ai_models_menu/`) and parallelized Ollama/Strata discovery.

---

## v1.1.6-rc.21

Paragrav `v1.1.6-rc.21` (`versionCode 71`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.20`, `v1.1.6-rc.19`, `v1.1.5`, and earlier `v1.x` releases.

- **AI Telemetry End-to-End Latency & Truncation Fixes (`b99b5fc`):**
  - Updated `CloudCodeHybridProxy.kt` and `AiTelemetryStore.kt` to measure end-to-end Google request latency accurately.
  - Wrapped `Total Tokens` metadata (`In` / `Out` / `Cache`) with color-coded dot chips in `web/src/patches/gemini_ui/telemetry.js` (`.agy-tel-tok-meta`) to prevent text truncation on narrow screens.
- **Multi-Provider Telemetry Coverage in Observatory (`46c23d1`):**
  - Extended `AiModelManager.kt`, `AiTelemetryStore.kt`, `GoByokSidecar.kt`, `go/internal/byok/server.go`, and `go/internal/byok/telemetry.go` so BYOK, xAI, CommandCode, OpenCode, and future providers are captured and displayed in the Observatory dashboard.
  - Added unit tests in `AiTelemetryStoreTest.kt` and `go/internal/byok/telemetry_test.go`.
- **Remote Workspace Card Corner Radius Fix (`a194659`):**
  - Excluded `.agy-remote-ws-card` and `.agy-remote-pair-trigger` from the Settings pill-rounding rule in `web/src/patches/gemini_ui/surfaces.js` so remote workspace cards keep their `20px` radius and checkmarks are no longer clipped.

---

## v1.1.6-rc.20

Paragrav `v1.1.6-rc.20` (`versionCode 70`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.19`, `v1.1.6-rc.18`, `v1.1.5`, and earlier `v1.x` releases.

- **AI Telemetry Throughput & TTFT Accuracy Fixes:**
  - Fixed `TTFT` stamping in `AiTelemetryStore.kt` and `go/internal/byok/telemetry.go` so timing starts on the first actual SSE `data:` content/token chunk (`candidates[].content.parts`, `finishReason`, `choices[].delta.*`, or `candidatesTokenCount > 0`) instead of HTTP response headers.
  - Added a `150ms` minimum stream-duration guard (`MIN_STREAM_MS_FOR_TPS` / `telemetryMinStreamMsTPS`) and non-streaming header stripping so burst/buffered or non-streaming responses fall back to `totalLatencyMs` instead of inflating `tok/s`.
  - Switched summary, series, model, and account `tok/s` aggregation from an unweighted mean to token-weighted throughput (`sum(outputTokens) / sum(durationSeconds)`), adding optional backwards-compatible `tpsDurMs`/`tpso`/`tpsd` fields to persisted `ai_telemetry_v1.json`.
  - Added `TestTelemetryWeightedTPSAndShortStreamGuard` covering burst fallback, weighted aggregation, non-streaming timing, and SSE token detection.
- **AI Telemetry Scroll, Refresh & Fullscreen Filter Fixes:**
  - Replaced full-DOM `innerHTML = ''` wipes every 2.5s in `web/src/patches/gemini_ui/telemetry.js` with persistent in-place shells, snapshot change signatures, and touch/scroll interaction guards so vertical `scrollTop` and horizontal filter `scrollLeft` are preserved without flicker.
  - Added a `telemetry` fast-path in `web/src/patches/gemini_ui/hybrid_mode.js` (`syncHmPanel`) so background model/quota state updates no longer tear down the open telemetry sheet, and skipped header-dot background polling while telemetry is open.
  - Replaced native `<select>` elements with an in-DOM bottom-sheet picker (`z-index: 2147482100`, explicit `pointer-events: auto`, stopped propagation outside the modal) so **All Models**, **All Accounts & Keys**, and **Status** filters work reliably in fullscreen Observatory mode and never silently reset.

---

## v1.1.6-rc.19

Paragrav `v1.1.6-rc.19` (`versionCode 69`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.18`, `v1.1.6-rc.17`, `v1.1.5`, and earlier `v1.x` releases.

- **Real-Time AI Telemetry & Observatory Dashboard (`e3c72bb`, `9253952`):**
  - Added an **AI Telemetry** pulse button immediately left of the quota gauge icon in the **Model** bottom sheet header (`web/src/patches/gemini_ui/hybrid_mode.js`) with a minimal colored status dot (green = operational, blue pulsing = live streaming, amber = degraded/rate-limited, red = error).
  - Added **Live Pulse Sheet** in-place inside the Model bottom sheet with `LIVE` pause/resume toggle, `Hour`/`Day`/`Month`, Model, and Account/API Key filters, status banner, 2×2 KPI cards (`tok/s`, stacked `Input`/`Output`/`Cache` tokens, requests/errors, latency & `TTFT`), live throughput area chart, recent request activity, two-step `Reset`, and **`Export CSV` / `JSON`**.
  - Added expandable **Observatory Dashboard** modal (`web/src/patches/gemini_ui/telemetry.js`) with 5 tabs: **Overview** (stacked token breakdown + `TTFT`/`P50`/`P95` latency bars), **Tokens** (cache hit rate & history), **Traffic** (expandable request cards with 3-segment `DNS/Auth`/`TTFT`/`Stream` waterfall timing bars), **Compare** (multi-model throughput lines, **30-day activity heatmap**, and account/API key matrix), and **Status**.
  - Added cross-platform 30-day persistent telemetry stores with secret redaction (`app/src/main/kotlin/com/paragrav/ai/AiTelemetryStore.kt`, `go/internal/byok/telemetry.go`), transparent stream/JSON `usageMetadata` capture in `CloudCodeHybridProxy.kt` & `go/internal/byok/server.go`, loopback `/telemetry` & `/telemetry/reset` routes, and token-gated `getAiTelemetry`/`resetAiTelemetry` bridge methods across Android (`132` methods) and Desktop (`134` methods).
- **Unified Bento Account Layout & Model Usage Tracker (`a20d486`):**
  - Unified the account management Bento layout and integrated model usage tracker hooks ahead of the telemetry entry point.

---

## v1.1.6-rc.18

Paragrav `v1.1.6-rc.18` (`versionCode 68`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.17`, `v1.1.6-rc.16`, `v1.1.5`, and earlier `v1.x` releases.

- **Windows Desktop Elevated Auto-Update & Restart Flow (`04ecfad`):**
  - Added UAC-elevated atomic swap helper (`desktop/internal/updater/apply_windows.go`) so installing updates into `C:\Program Files\Paragrav\` elevates cleanly, swaps the binary and `web/` assets with retry, updates `HKLM` version keys, and relaunches non-elevated via `explorer.exe`.
  - Added `POST /__paragrav_updates/restart`, **Restart Now** button, and **Retry Install (Admin)** state handling on both Desktop Standalone UI and WebView settings patch.
  - Replaced the hardcoded version label in `desktop/assets/desktop-ergonomics.js` with dynamic `window.__APP_CONFIG__` values.
- **OpenCode Switch-Back-to-Antigravity Controls (`04ecfad`):**
  - Added an always-visible top-right **Antigravity** switch pill (`#agy-oc-switch-bar`) in OpenCode UI next to the window controls and a fallback footer inside the OpenCode `Select model` dialog when `"Paragrav BYOK"` is absent (`web/opencode/__oc_android_boot.js`).
- **Desktop Installer Cleanup & Authenticode Hook (`04ecfad`):**
  - Updated `desktop/installer/paragrav.nsi` publisher/PE metadata (`Comzvy / Paragrav`) and added automatic cleanup for legacy `%LOCALAPPDATA%\Programs\Paragrav` installs and stale `HKCU` shortcuts without touching user data in `%LOCALAPPDATA%\Paragrav`.
  - Added optional Authenticode signing step (`osslsigncode`) in `.github/workflows/build-and-release.yml` guarded by `WINDOWS_CERT_PFX_BASE64` / `WINDOWS_CERT_PASSWORD`.
- **Desktop Corner Radii Parity (`04ecfad`):**
  - Overrode leaked mobile Gemini corner-radius tokens under Windows Desktop mode in `desktop/assets/desktop-ergonomics.css` to crisp Fluent desktop radii (`8px`–`14px`, popovers `10px`).
- **Remote UI Polish (`61c4737`):**
  - Added loading overlay, fixed card overflow, and removed the redundant top-right pill in remote views.

---

## v1.1.6-rc.17

Paragrav `v1.1.6-rc.17` (`versionCode 67`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.16`, `v1.1.6-rc.15`, `v1.1.5`, and earlier `v1.x` releases.

- **Automatic HTTPS Tunnel (Cloudflare Quick Tunnel & Tailscale Serve) on Desktop (`a1a1947`):**
  - Added built-in `desktop/internal/tunnel` manager with opt-in 1-click **Cloudflare Quick Tunnel** (auto-downloads official `cloudflared` on first run, hidden window + kill-on-close job object, zero account required) and read-only **Tailscale Serve** auto-detection via `/__paragrav_remote_tunnel/{status,detect,start,stop}`.
  - Hardened `RemoteHost` to trust `X-Forwarded-Proto: https` and `Cf-Visitor` strictly from loopback proxies (`127.0.0.1`/`::1`), fixing `Origin` checks, `https://`/`wss://` URL rewriting, and `Secure` session cookies behind HTTPS tunnels, plus automatic tunnel teardown when Direct Remote stops.
  - Added Auto HTTPS Tunnel controls and Tailscale Serve chip directly in **Settings → Remote** and Standalone mode UI, automatically populating the Custom / Tunnel Base URL, pairing link, and QR code.
- **Drawer Header Remote Switcher Icon (`f2258e4`):**
  - Moved the remote switcher pill into the drawer header as a compact icon button (`web/src/patches/gemini_ui/dom-hooks.js`, `drawer.js`).
- **Desktop File-Picker Crash Fix & OpenCode SPA Parity (`9735ac2`):**
  - Fixed a Windows file-picker crash and aligned the Desktop OpenCode SPA proxy/boot flow with Android.

---

## v1.1.6-rc.16

Paragrav `v1.1.6-rc.16` (`versionCode 66`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.15`, `v1.1.6-rc.14`, `v1.1.5`, and earlier `v1.x` releases.

- **Settings Header Close Button Fix (`web/src/patches/web_optimizations/taps.js`):**
  - Removed the `position: relative` override from `.settings-modal-container > button[aria-label="Close"]` and `button[aria-label="Close (Esc)"]` inside `@media (pointer: coarse)` so the Tailwind `absolute` positioning stays intact in the top-right corner of the Settings header while preserving the `36px` visual size and expanded `::after` tap target.
  - Added `:not(.absolute):not(.fixed)` to the coarse-pointer `[role="tab"]` rule in the same stylesheet to avoid similar positioning overrides.

---

## v1.1.6-rc.15

Paragrav `v1.1.6-rc.15` (`versionCode 65`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.14`, `v1.1.6-rc.13`, `v1.1.5`, and earlier `v1.x` releases.

- **Comprehensive Security, Parity & Performance Audit Remediation (`5652905`, `568e99c`, `e9e456a`, `602d16b`):**
  - **Android Backend & Bridge:** Fail-closed auth and `Host`/Origin validation on `SystemGatewayServer` and `OpenCodeEngineProxy`, bounded executors/queues, atomic writes, loopback/TLS hardening, `ScopedAiModalBridge` (41 methods) for `OpenCodeAiModelsDialog`, 48dp touch targets and accessibility improvements, removed dead splash resources, and fixed `BuildConfig.APP_VERSION_NAME`.
  - **Windows Desktop:** Fail-closed SHA-512 core downloads, full 3-way 132-method bridge parity (`TestBridgeRegistryFullParity132`), shared SSRF transport/redirect helpers and CommandCode constants reused from `go/pkg/byok`, consolidated thread-safe `ProcessJob` in `desktop/internal/win32`, removed all 42 `:has()` selectors from `desktop-ergonomics.css`, fast recursive `cloneMap`, and adaptive idle polling backoff in `remote_localai`.
  - **WebView UI/UX & Site:** Added shared modal accessibility (`web/src/core/modal-a11y.js`) and bridge/clipboard helpers (`web/src/core/helpers.js`), unified `--agy-z-*` z-index scale, safe-area and coarse touch-target refinements, reduced polling and GPU churn, and preserved zero `:has()` selectors across hand-written CSS.
  - **Go, Rust, C & BYOK Proxy:** Hardened `daemon`/`upgrade`/`pkgmgr`/`byok` checks, per-repo `accepted-release` anti-rollback tracking, fixed `liblse-compat` `KernelSigaction` → `GlibcSigaction` conversion and async-signal-safe `set_errno()`, preserved `tokenizer.json` in `agy-upgrade`, non-zero exit code on `agy-notify` failure, constructor-only `dlsym` in `paragrav_exec.c`, and kept `byok-proxy.mjs` `/health` returning `200` when disabled.
  - **CI & Docs:** Added SHA-pinned `actions/cache` (exact hash key for vendor inputs + Cargo target cache), `workflow_dispatch` concurrency guard, `--skip-rust` + `verify-elf` checks, removed obsolete legacy CI scripts, and synced docs.
- **Voice Mode, Client Storage & Mode Persistence (`ab908ec`, `4c2b6fc`, `5291432`, `7d0552c`):**
  - Unblocked Voice Mode taps on the mobile composer, persisted custom model modes and hybrid routes across BYOK switches, and completed 132-method Desktop client storage bridge parity.

---

## v1.1.6-rc.14

Paragrav `v1.1.6-rc.14` (`versionCode 64`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.13`, `v1.1.6-rc.12`, `v1.1.5`, and earlier `v1.x` releases.

- **Hidden Horizontal & Vertical Scrollbars (`08b3612`, `9e2ca9a`):**
  - Hid all gray horizontal and vertical overlay scrollbar tracks (`[data-overlay-scrollbar-track]`) and WebKit/native scrollbar chrome (`::-webkit-scrollbar`, `[data-native-scrollbar]`, `.md-table-scroll`) across WebView and Desktop while keeping scrolling fully functional and keeping active-drag suppression selectors intact (`web/src/patches/web_optimizations/taps.js`, `web/src/patches/gemini_ui/tokens.js`, `desktop/assets/desktop-ergonomics.css`).
  - Added `scrollbar-none` and cross-engine scrollbar-hiding rules on the Model picker horizontal strips (`.agy-hm-mode-pills`, `.agy-hm-recent-strip`, `.agy-hm-effort-tray`) so upstream overlay portals are not mounted on swipe (`web/src/patches/gemini_ui/hybrid_mode.js`).
- **Ambient Concept B Header & Light/Dark Parity (`676f05c`):**
  - Enabled Concept B header layout, title scroll behavior, and light/dark UI parity across Ambient Glass themes (`web/src/patches/ambient_theme/styles.js`, `web/src/patches/gemini_ui/surfaces.js`, `composer.js`, `dom-hooks.js`, `drawer.js`).

---

## v1.1.6-rc.13

Paragrav `v1.1.6-rc.13` (`versionCode 63`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.12`, `v1.1.6-rc.11`, `v1.1.5`, and earlier `v1.x` releases.

- **Concept M2 Mode Pills & Search Focus Fix (`96bfc9d`):**
  - Replaced the cramped 4-column mode grid with horizontally scrollable full-label pill buttons (`Fast`, `Balanced`, `Deep`, `Hybrid`) so labels never truncate, removed the redundant sliders icon button while keeping the `Edit` link below, and preserved horizontal scroll position across re-renders (`web/src/patches/gemini_ui/hybrid_mode.js`).
  - Removed the rectangular blue focus outline inside the model search bar (`outline: none !important`, `box-shadow: none !important`, `border: 0 !important` across `:focus`/`:focus-visible`/`:active`), added `overflow: hidden` on the rounded pill wrapper, and switched `:focus-within` border styling to a subtle neutral tint across Light, Dark, and Custom themes (`web/src/patches/gemini_ui/hybrid_mode.js`).

---

## v1.1.6-rc.12

Paragrav `v1.1.6-rc.12` (`versionCode 62`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.11`, `v1.1.6-rc.10`, `v1.1.5`, and earlier `v1.x` releases.

- **Concept D Model Picker, Compact Modes & All-Model Brand Icons (`0025f96`):**
  - Replaced the Concept 2 overlay with the Concept D model selector: clean header (`Model`, `Usage`, `Refresh`), compact single-row `Choose mode` strip (`Fast | Balanced | Deep | Hybrid`) with customizable Default/Custom presets, persistent IME-safe search bar, `RECENT` chips, family-deduplicated sections (`GOOGLE ACCOUNT`, `CUSTOM API KEY`, `LOCAL`), inline `Thinking` effort tray, and a 2-slot `PLAN`/`RUN` Hybrid route editor with a shared single-select picker (`web/src/patches/gemini_ui/hybrid_mode.js`).
  - Added brand icons/logos across all models (Google Account, Custom API Key/BYOK, and Local) with light/dark brand color styling and `data-model-id` / `title` icon fallback matching (`web/src/patches/gemini_ui/dom-hooks.js`, `hybrid_mode.js`).
  - Extended `__agOrchestratorBridge` across all bridge variants with `isLocal`, `selectedModelValue`, `models`, and `selectModel(target)` while preserving Cloud Remote BYOK blocking and ref-counted focus suppression (`go/internal/builder/webpatch/patches_hybrid.go`).

---

## v1.1.6-rc.11

Paragrav `v1.1.6-rc.11` (`versionCode 61`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.10`, `v1.1.6-rc.9`, `v1.1.5`, and earlier `v1.x` releases.

- **Phone Conversation Title Scroll (`c19d4b6`):**
  - Replaced the two-line wrap that grew the header and split the title. On screens 600px and narrower the bar stays 56px, and the conversation title scrolls sideways on one line with no ellipsis. A fade shows only while the title overflows, and clears once it is scrolled to the end. The sidebar circle, workspace label, and right action pill stay in place (`web/src/patches/gemini_ui/surfaces.js`, `web/src/patches/gemini_ui/dom-hooks.js`, `go/internal/builder/webpatch/header_composer_redesign_test.go`).
- **Desktop Sidecar Test (`957f053`):**
  - Retried the workbench sidecar test server when `httptest` bound a reserved loopback port, so CI no longer fails with `sidecar port not allowed` (`desktop/internal/workbench/workbench_test.go`).

---

## v1.1.6-rc.10

Paragrav `v1.1.6-rc.10` (`versionCode 60`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.9`, `v1.1.6-rc.8`, `v1.1.5`, and earlier `v1.x` releases.

- **Phone Conversation Title (`6e90dab`):**
  - Wrapped the conversation title to two lines in the existing header column on screens 600px and narrower, keeping the sidebar circle, workspace label, and right action pill in place. Short titles stay on the 56px bar; a third line still ellipsizes (`web/src/patches/gemini_ui/surfaces.js`, `go/internal/builder/webpatch/header_composer_redesign_test.go`).
- **Model Sheet Mode (`836107d`):**
  - Hid the colliding Hybrid row and the Planner/Executor badge submenu. A Single model | Hybrid control edits the route in the same sheet.

---

## v1.1.6-rc.9

Paragrav `v1.1.6-rc.9` (`versionCode 59`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.8`, `v1.1.6-rc.7`, `v1.1.5`, and earlier `v1.x` releases.

- **BYOK Remaining Usage (`780380a`):**
  - Added a View Usage action for CommandCode, xAI, OpenRouter, and DeepSeek profiles via `fetchAiProfileUsageAsync`, with Android (`AiProfileUsageFetcher.kt`, `AndroidBridge.kt`), Desktop bridge, Go quota helpers (`go/internal/byok/quota.go`), and the AI Models sheet (`web/src/patches/ai_models_menu/`).
- **Single Android Updates Sheet (`8bc9061`):**
  - Settings now opens one Updates sheet. Check for Updates is the primary action when the app is current, and secondary when a download is available (`NativeUpdatesSheet.kt`, `web/src/patches/app_updates/inject.js`).
- **Model Row Layout (`65ce9fb`):**
  - Kept the compact model-row dropdown chevron inside the card, aligned the Thinking badge to the trailing edge so it no longer overlaps the model id, and removed the duplicated `ctx` suffix (`web/src/patches/ai_models_menu/styles.js`, `modal.js`).

---

## v1.1.6-rc.8

Paragrav `v1.1.6-rc.8` (`versionCode 58`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.7`, `v1.1.6-rc.6`, `v1.1.5`, and earlier `v1.x` releases.

- **xAI / Grok Accounts Login Error Display & Modal Refresh:**
  - Installed `window.__onAgXaiLoginResult` whenever the standalone xAI modal opens (`ensureXaiLoginCallbackInstalled`, `handleXaiLoginResult`) and updated `data-agy-xai-status` / `data-agy-xai-btn` in place without wiping form inputs on failure.
  - Handled missing, `false`, or throwing bridge calls for `addXaiApiKey` and `beginXaiOAuthLogin`, ignored `openXaiConsole` success callbacks, refreshed the active modal on login and quota callbacks, and persisted status messages across re-renders (`web/src/patches/google_accounts/{config.js,modal.js,inject.js}`).
- **Explicit Save-Failure Errors (Android & Desktop):**
  - Checked the boolean return values of `saveCredentialsAsProfile` (`XaiAuthManager.kt`) and `saveXaiAccount` (`desktop/internal/bridge/dispatcher.go`) for both API key and OAuth flows, returning `"Failed to save xAI account to local configuration."` instead of reporting false success.

---

## v1.1.6-rc.7

Paragrav `v1.1.6-rc.7` (`versionCode 57`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.6`, `v1.1.6-rc.5`, `v1.1.5`, and earlier `v1.x` releases.

- **Official xAI / Grok Build Account Login (API Key & OAuth 2.0 PKCE):**
  - Added multi-account official xAI login across Go BYOK (`go/internal/byok/xai.go`, `go/pkg/byok/byok.go`), Android (`XaiAuthManager.kt`, `AndroidBridge.kt`, `NativeAccountsSheet.kt`), Windows Desktop (`desktop/internal/bridge/dispatcher.go`, `desktop/internal/gateway/ai_store.go`), and WebView UI (`web/src/patches/google_accounts/`).
  - Supports official `xai-...` API keys validated via `https://api.x.ai/v1/models` and user-registered OAuth 2.0 + PKCE (S256) via `https://auth.x.ai` OIDC discovery with automatic singleflight token refresh, plus updated Grok 4.7 / 4.20 / Grok 3 defaults. Uses official endpoints only (no unofficial CLI proxy or header spoofing).
- **CommandCode & xAI Quota / Billing Display:**
  - **CommandCode:** Persists `planId` from `/v1/whoami` and displays monthly/purchased/free credits alongside rolling **5-Hour** and **Weekly** usage bars (`go/internal/byok/commandcode.go`, `CommandCodeAuthManager.kt`, `NativeAccountsSheet.kt`, `modal.js`) using best-effort `/alpha/billing/credits`, `/alpha/billing/subscriptions`, and `/alpha/usage/summary` fetches with graceful partial fallback.
  - **xAI / Grok Build:** Adds optional per-account **Team ID** + **Management API Key** editor (`Billing & Quota`) to fetch **Prepaid Balance** and UTC month-to-date spend from the official `https://management-api.x.ai` Management API (`FetchXaiQuota`, `XaiAuthManager.fetchQuota`). `xaiManagementKey` is treated as a redacted secret across status JSON, logs, and proxies.
- **Bridge & Test Parity:**
  - Extended token-gated bridges to **129** methods (`syncCommandCodeQuota`, `saveXaiBillingConfig`, `syncXaiQuota`) and **23** SSE/JS callbacks (`__onAgCommandCodeQuotaResult`, `__onAgXaiQuotaResult`) across Android and Windows Desktop, with updated Go, Desktop, and Android unit tests and synced documentation (`docs/ARCHITECTURE.md`, `docs/usage.md`).

---

## v1.1.6-rc.6

Paragrav `v1.1.6-rc.6` (`versionCode 56`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.5`, `v1.1.6-rc.4`, `v1.1.5`, and earlier `v1.x` releases.

- **Concise Auto-Generated Conversation Titles (`88efe02`, `da10a29`, `6cd4b06`):**
  - Enforced a strict 28-character limit (`MaxConversationTitleRunes` / `MAX_CONVERSATION_TITLE_CHARS` / `MAX_TITLE_CHARS`), topic-relevance prompt rewriting, anti-workspace-echo filtering, language matching, and filler-word stripping across Go BYOK/Hybrid proxy (`go/internal/byok/title_gen.go`, `go/internal/byok/server.go`, `go/pkg/byok/byok.go`), Desktop gateway (`desktop/internal/gateway/ai_router.go`), Android Kotlin proxies including HTTP chunked SSE decoding (`app/src/main/kotlin/com/paragrav/ai/TitleGenOptimizer.kt`, `CloudCodeHybridProxy.kt`, `AiModelManager.kt`), and remote `app/src/main/assets/remote/byok-proxy.mjs`.
  - Added a Web UI display guard (`web/src/patches/gemini_ui/title.js`, `public-api.js`, `go/internal/builder/webpatch/patches_title.go`) exposing `window.__agShortenAutoTitle` and `PatchAutoTitleDisplay` so auto-generated titles stay concise and workspace-deduped across Direct Google OAuth and historical conversation titles without altering manual renames.
  - Added unit tests across Go (`go/internal/byok/title_gen_test.go`, `go/internal/builder/webpatch/auto_title_test.go`) and Android (`app/src/test/kotlin/com/paragrav/ai/TitleGenOptimizerTest.kt`).
- **AI Models Menu Concept C (`7206d4a`):**
  - Implemented grouped model list and floating action dock (`web/src/patches/ai_models_menu/modal.js`, `web/src/patches/ai_models_menu/styles.js`, `go/internal/builder/webpatch/models_grouped_dock_test.go`).
- **Left Drawer Header Redesign (`0040ef1`):**
  - Redesigned the left drawer header with `Chats` title and quick actions (`web/src/patches/gemini_ui/dom-hooks.js`, `web/src/patches/gemini_ui/drawer.js`, `go/internal/builder/webpatch/patches_ambient_theme.go`, `go/internal/builder/webpatch/drawer_header_redesign_test.go`).

---

## v1.1.6-rc.5

Paragrav `v1.1.6-rc.5` (`versionCode 55`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.4`, `v1.1.6-rc.3`, `v1.1.5`, and earlier `v1.x` releases.

- **Single-Pane Mobile Header Alignment & Joined Right Pill Cluster (`45e045f`):**
  - Prioritized `[data-main-content-header]` in `syncHeaderPillJoinState`, added fallback lookup for `[data-testid="pane-titlebar-toolbar"]`, and switched `--agy-hdr-aux-join-pad` calculation from `Math.round` to `Math.floor` for tight pill alignment (`web/src/patches/gemini_ui/dom-hooks.js`).
  - Standardized non-Ambient mobile header (`<= 600px`) heights to `56px` across `[data-main-content-header]`, `[data-testid="pane-title-bar"]`, `[data-testid="mobile-title-bar"]`, and single-pane left-aligned/right-aligned `.agy-shell` corner containers; kept `overflow: visible`, added bottom fade gradient (`::after`) to `[data-main-content-header]`, scoped toolbar top padding to `[data-reveal-on-hover]`, and added `opacity 80ms ease-out` transition on `.agy-gem-hdr-toolbar-joined` (`web/src/patches/gemini_ui/surfaces.js`).
  - Updated and expanded webpatch unit tests covering mobile header alignment and the joined right pill cluster (`go/internal/builder/webpatch/header_composer_redesign_test.go`).

---

## v1.1.6-rc.4

Paragrav `v1.1.6-rc.4` (`versionCode 54`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.3`, `v1.1.6-rc.2`, `v1.1.5`, and earlier `v1.x` releases.

- **Remote Settings Redesign — Concept D (`cb7054a`):**
  - Replaced the segmented workspace switcher with side-by-side visual `Android` / `Desktop` workspace cards featuring circular device icons and active checkmark badges, while keeping `Disconnect` and Desktop BYOK management accessible (`web/src/patches/remote_desktop/modal.js`, `styles.js`).
  - Redesigned online, offline, and saved Desktop cards with circular `monitor` / `globe` icon tiles, inline `Direct` and status pills, and a link-style `Refresh` action.
  - Moved QR scanning and manual pairing link entry into a dedicated **Pair New Desktop** bottom sheet triggered by a dashed card (`agy-remote-pair-trigger`), with Ambient Glass parity (`web/src/patches/ambient_theme/styles.js`).
- **Settings Top Bar Redesign — Concept 4 (`cb7054a`):**
  - Updated fullscreen Settings headers to a 52px One UI / iOS collapsing bar with an aligned `≡` menu button, circular tonal `×` close button, scroll-aware breadcrumb collapse/reveal (`data-agy-hdr-collapse`, `data-agy-hdr-scrolled`, supporting both `<svg>` and `<span class="google-symbols">` separators), and a 28px bold display title with 14px subtitle (`web/src/patches/gemini_ui/dom-hooks.js`, `drawer.js`, `surfaces.js`).
- **Compact BYOK Profile Name Input (`cb7054a`):**
  - Fixed the `Profile Name` input stretching vertically inside column-flex `.agy-ai-field` containers by overriding `flex: 0 0 auto; width: 100%;` so height stays compact (`36px`) (`web/src/patches/ai_models_menu/styles.js`).
- **Mobile Header Pill, Model Icon & Attachment Thumbnails (`bde28f9`):**
  - Aligned and enlarged the mobile header pill, switched truncated model pills to a larger icon, and enlarged attachment thumbnails with updated webpatch tests (`web/src/patches/gemini_ui/composer.js`, `dom-hooks.js`, `surfaces.js`, `go/internal/builder/webpatch/header_composer_redesign_test.go`).

---

## v1.1.6-rc.3

Paragrav `v1.1.6-rc.3` (`versionCode 53`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.2`, `v1.1.5`, and earlier `v1.x` releases.

- **Mobile Header (Concept B) & Composer (Concept A) Redesign (`7b16d11`):**
  - Redesigned the mobile header (`<= 600px`, non-Ambient Glass) with a 52px bar height, bottom fade gradient, circular pill sidebar toggle, stacked 2-line breadcrumb title, hidden search button, and theme-aware pill tokens across Light, Dark, and Custom themes (`tokens.js`, `surfaces.js`, `dom-hooks.js`, `config.js`).
  - Updated composer states (`agy-gem-composer-generating`, `agy-gem-composer-can-send`) and header pill/toolbar decorator classes (`agy-gem-hdr-pill-left`, `agy-gem-hdr-pill-right`, `agy-gem-hdr-toolbar-joined`) with DOM scheduler registration and Go webpatch tests (`composer.js`, `dom-scheduler.js`, `header_composer_redesign_test.go`).
- **Pure BYOK `/v1beta` GenAI Unification & `checkpoint_cap` Core Patch (`ce77c5f`):**
  - Unified Pure BYOK routing on native `/v1beta` GenAI wire format across Android (`AiModelManager.kt`, `CloudCodeHybridProxy.kt`, `GeminiWireTranslator.kt`, `GatewayAuthEnvTest.kt`) and Windows Desktop (`desktop/internal/gateway/ai_router.go`, `desktop/internal/core/env.go`, `desktop/internal/bridge/dispatcher.go`, plus tests).
  - Added the 12th core binary patch `checkpoint_cap` in both Rust (`rust/agy-patcher/src/groups/failfast/checkpoint_cap.rs`) and Go (`go/internal/patcher/groups_simple.go`, `pipeline.go`) to remove the 256K (`0x3e800`) `MaxTokenLimit` clamp inside `utils.GetCheckpointConfig` (`csel x3, x3, x4, lo` → `nop`) for large-context Pure BYOK models; updated `env/overlay/bin/agy-patcher`, `config/upstream.lock.json`, `go/internal/builder/apk.go`, `go/internal/builder/upstream_watch.go`, `go/internal/runner/prepare.go`, `docs/ARCHITECTURE.md`, and `rust/README.md`.
- **Build & Test Fixes (`db7b1f8`, `e541b25`):**
  - Restored `AiModelManager.AttemptOutcome` in `proxyNativeAnthropicMessages`.
  - Added missing `ByteArrayInputStream` and `ByteArrayOutputStream` imports in `GatewayAuthEnvTest.kt`.

---

## v1.1.6-rc.2

Paragrav `v1.1.6-rc.2` (`versionCode 52`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.6-rc.1`, `v1.1.5`, and earlier `v1.x` releases.

- **AI Models Menu Redesign (`ai_models_menu`):**
  - Added pill toggle switches, profile monogram avatars, and a `More actions` overflow menu (`View Logs`, `Delete Profile`) on provider profile cards (`modal.js`, `styles.js`).
  - Split profile editing into `Connection` and `Models` sub-tabs with `All`, `Enabled`, and `Thinking` filter chips, `Enable All` / `Disable All` / `Reset Defaults` actions, and explicit `Clear` API key control.
  - Added Orchestrator dirty-state tracking with a unified `Save & Apply` / `Apply & Use Orchestrator` footer action and dirty indicator badge.
- **Engine Settings Redesign (Concept A):**
  - Redesigned Engine settings across WebView (`engine_switcher`), Android (`NativeEngineSheet.kt`, `EngineManager.kt`, `OpenCodeInstaller.kt`, `OpenCodePrefs.kt`, `OpenCodeSupervisor.kt`), and Windows Desktop (`downloader.go`, `opencode_http.go`, `opencode_switcher.go`, `prefs.go`, `contracts.go`) with full Android & Desktop parity.
- **Manage Account Bento Dashboard Redesign:**
  - Redesigned the Manage Account screen with a Bento dashboard layout (`google_accounts` config/inject/modal/styles) and `ambient_theme` styling parity.
- **Local AI Sub-Tab Unification & Hardware Tuning:**
  - Unified Local AI sub-tabs (`local_hf.js`) and expanded Android & Desktop hardware tuning with accelerator detection (`LocalAcceleratorDetector.kt`, Desktop CPU/GPU tuning) and updated bridge/service controls.
- **Pure BYOK Reasoning/Thinking Effort & Model Selector Icons:**
  - Exposed reasoning/thinking effort options in Pure BYOK mode across Android, Desktop gateway, Go BYOK store/webpatch, and WebView config (`0d92b76`), with unit tests.
  - Enlarged the active model trigger icon, chevron, and menu icons (`composer.js`).

---

## v1.1.6-rc.1

Paragrav `v1.1.6-rc.1` (`versionCode 51`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5`, `v1.1.5-rc.*`, and earlier `v1.x` releases.

- **Universal Automatic Reasoning Effort Support (CommandCode & All BYOK / Custom API Key Providers):**
  - Added schema-agnostic reasoning effort discovery (`reasoningEfforts`, `supported_efforts`, `supportedEfforts`, `reasoning_efforts`, nested `capabilities`/`capabilities.reasoning`/`reasoning`/`thinking` levels, and OpenRouter `supported_parameters`) across Go (`go/pkg/byok`, `go/internal/byok`) and Android Kotlin (`AiModelManager.kt`) for CommandCode, OpenCode, OpenRouter, and custom API key providers.
  - Respected explicit `null`/empty or disabled reasoning flags (`reasoning: false`, `supported: false`) while applying non-loopback fallback effort tiers (`none+low+medium+high` for Anthropic/Gemini, `low+medium+high` otherwise) and skipping synthetic efforts for loopback endpoints.
  - Populated default supported efforts and defaults across built-in BYOK presets (including live CommandCode models) and added automatic legacy profile re-sync (`capabilitiesSchemaVersion = 2`) on Android, Desktop gateway, and WebView Settings, plus ability to add/enable `Thinking` effort presets in Edit Profile.
- **Edit Profile Enabled-First Sorting:**
  - Sorted enabled/checked AI models to the top of the AI Models list in both WebView Edit Profile (`web/src/patches/ai_models_menu/modal.js`) and the Android Native sheet (`NativeAiModelsSheet.kt`), preserving original order on toggle and fixing the remaining-models count.
- **Expanded AI Model & Provider Icons:**
  - Added `1ed4c73` expanding theme-safe monochrome model and provider icons to 77 distinct kinds across BYOK, OpenCode, CommandCode, and local runtimes.

---

## v1.1.5

Paragrav `v1.1.5` (`versionCode 50`, upstream `language_server` `v2.43.1`). Upgrades seamlessly in place over `v1.1.5-rc.*`, `v1.1.4`, `v1.1.3`, `v1.1.2`, `v1.1.1`, `v1.1.0`, and `v1.0.0`.

- **Upstream Antigravity Core & Web UI `v2.43.1`:**
  - Synced core runtime (`2.43.1-4643048328658944`) and adapted all Web UI patches, fixing blank `ManageAccount`/`Remote`/`Catalogue` screens, Side Question insert (`↵`), and nested-route i18n loading.
- **Dual-Engine Mode — Antigravity & OpenCode (Android & Windows 11):**
  - Added mutually exclusive engine switching (`language_server` ↔ `opencode serve`, loopback `45273`/`45274`) inside the native React Settings **Engine** screen and OpenCode's inline **Manage** button in the model picker.
  - Added on-demand official GitHub Releases binary download/import with ELF Bionic/glibc probing (`liblse_compat.so`) on Android and Windows Job Object (`KILL_ON_JOB_CLOSE`) supervision on Desktop, plus crash restart and SHA-256 verification.
  - Added full multi-protocol **AI Models & API Keys** sync (BYOK, Local AI, Hybrid Orchestrator, slash-ID sanitization, `mcp_config.json` ↔ `opencode.json`), System theme sync, SSE chunk flushing, and Context Handoff between engines.
- **Android & Web UI/UX Refinements:**
  - Completed AI model & provider icons across OpenCode free-tier, CommandCode live, OpenRouter, enterprise cloud, and local runtime catalogues — 77 monochrome `currentColor` icon kinds with theme-safe cutouts (including Muse, Tencent Hy/Hunyuan, MiMo/Xiaomi, Big Pickle, Flint, Iceman, CommandCode, Amazon Nova/Bedrock, Microsoft Phi/Azure, ByteDance Doubao/Seed, Baidu ERNIE, 01.AI Yi, StepFun, Baichuan, InternLM, SenseNova, iFlytek Spark, LongCat, Kwai/Kling, IBM Granite, AI21 Jamba, Nous Hermes, Dolphin, AllenAI OLMo/Molmo, Reka, Falcon, Upstage Solar, Snowflake Arctic, Databricks DBRX, Liquid LFM, Inflection Pi, Apple Intelligence, Sarvam, Sakana, Arcee, Inception Mercury, Writer Palmyra, DeepCogito, Prime Intellect, Cerebras, Together, Fireworks, SambaNova, DeepInfra, SiliconFlow, Cloudflare Workers AI, LiteLLM, vLLM, LM Studio, Hugging Face, Ollama, Novita, Nebius, Chutes, and Hyperbolic), matching model families ahead of runtime/local tags and guarded by a Go classification test (`dom-hooks.js`, `model_icon_test.go`).
  - Enlarged active AI model trigger icons on narrow screens (`≤ 600px`) and added model-name-matched icons on Custom API Key / BYOK rows in both the Model Selector dropdown and Orchestrator picker (`composer.js`, `dom-hooks.js`, `dom-scheduler.js`).
  - Fixed centered voice icon overlay on touch/mobile viewports, added a full-screen QR scanner overlay with gallery picker for Remote Desktop, and added a Hybrid-style account picker in Manage Account.
  - Added splash preparation progress, clearer All Files Access / missing API key / Turbo mode copy, and larger mobile touch targets.
- **Security, Packaging & Reliability Hardening:**
  - Isolated the Android release signing key to protected tag/`workflow_dispatch` release builds only (`#13`), required per-start auth secrets on BYOK sidecars and gateway `CONNECT` proxy tokens (`#21`), locked down the desktop loopback workbench and sidecar proxy with boot-secret auth (`#14`), and verified Termux `pkg` repository signatures with `gpgv` (`#15`).
  - Required human approval for upstream core updates (`#20`), added core install recovery preserving OpenCode across runtime swaps (`#19`), automatic desktop core restart with recovery UI (`#18`), desktop OpenCode download/SHA-256/crash-restart fixes (`#17`), and Android 7.0/7.1 (`minSdk 24`) safe process I/O (`#23`).
  - Fixed BYOK CommandCode NDJSON replies, timeouts, health checks, and login (`#26`); made `agy-upgrade` backups restorable and kept `agy-daemon` non-blocking (`#24`); hardened `envkit`/`runner` (`#25`); and added the `libparagrav-exec.so` `LD_PRELOAD` prefix rewrite shim.
- **Size & Tooling Optimizations:**
  - Consolidated Android Go tools into unified multicall `agy-svc` (`-62.4%` / `-13.19 MiB` in `env/overlay/bin/`), migrated 6 Android CLI tools and 2 CI scripts (`sync_meta`, `release_notes`) to pure Go, compacted pre-release rollup summaries, pinned the CI Rust toolchain to `1.100.1` for ARMv8.0-A compatibility, and bumped `softprops/action-gh-release` to `3.1.0` (`#10`).

---

## v1.1.5-rc.43

Paragrav `v1.1.5-rc.43` (`versionCode 49`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.42`, `v1.1.4`, and earlier `v1.x` releases.

- **Model Icon Sizing & Custom API Key Menu Icons:**
  - Enlarged the active AI model icon on narrow screens (`≤ 600px`) from `20px` to `24px` (`22×22px` SVG, `min-width: 48px`, `gap: 3px`) with `overflow: visible` so icons are no longer clipped (`composer.js`).
  - Displayed AI model icons on Custom API Key / BYOK rows in both the Model Selector dropdown (`model-selector-item`, `model-selector-effort-group-row`) and the Orchestrator picker (`orchestrator-picker-row`, including portaled submenus) by replacing empty `<span data-icon>` placeholder slots with `.agy-model-menu-icon` while keeping rows with real `<img>` icons untouched (`dom-hooks.js`, `composer.js`).
  - Registered `data-agy-empty-icon-slot` in `UPSTREAM_DECORATOR_ATTRS` and broadened `SEL_MODEL_PICKER` / `SEL_GEMINI_UI` to include `[data-testid="orchestrator-picker-row"]` (`dom-scheduler.js`).

---

## v1.1.5-rc.42

Paragrav `v1.1.5-rc.42` (`versionCode 48`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.41`, `v1.1.4`, and earlier `v1.x` releases.

- **Composer Voice Icon & Active AI Model Icons:**
  - Fixed voice mode icon overlay sizing and centering inside the `48×48px` blue circle on touch/mobile viewports (`composer.js`).
  - Replaced the truncated AI model label on narrow screens (`≤ 600px`) with the active AI model's icon while keeping full text on wide screens and in the `title` tooltip (`composer.js`, `dom-hooks.js`, `dom-scheduler.js`).
  - Added model-name-matched icons for Custom API Key / BYOK models (DeepSeek, Claude, OpenAI/GPT, Gemini/Gemma/Helium/Neon/Carbon/Hydrogen, Llama, Qwen/QwQ, Mistral/Mixtral, GLM, Kimi, Grok/xAI, Perplexity, Cohere, Nvidia/Nemotron, MiniMax, Local AI, Groq, OpenRouter, OpenCode, plus `api_key` fallback and Hybrid accent color) both on the composer trigger and on iconless rows inside the model selector menu.

---

## v1.1.5-rc.41

Paragrav `v1.1.5-rc.41` (`versionCode 47`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.40`, `v1.1.4`, and earlier `v1.x` releases.

- **Security & Release Hardening:**
  - Isolated the Android release signing key to protected tag/`workflow_dispatch` release builds only (`#13`).
  - Required random per-start auth secrets on BYOK sidecars and gateway `CONNECT` proxy tokens (`#21`).
  - Locked down the desktop loopback workbench and sidecar proxy with boot-secret auth (`#14`).
  - Verified Termux `pkg` repository signatures with `gpgv` and protected installed files (`#15`).
  - Required human approval for upstream core updates (`#20`).
- **Android & Web UX Fixes:**
  - Added core install recovery (keeping the previous runtime until ready) and preserved OpenCode across runtime swaps (`#19`).
  - Kept Android 7.0/7.1 (`minSdk 24`) process I/O safe and cleared `NewApi` lint errors (`#23`).
  - Explained All Files Access during setup and showed splash preparation progress (`#16`).
  - Explained missing API key and Turbo mode before first run, and enlarged mobile touch targets (`#22`).
- **Desktop & OpenCode Improvements:**
  - Restarted the desktop core automatically after unexpected exits with a recovery screen (`#18`).
  - Fixed desktop OpenCode engine switching, download progress (removed 15-minute deadline), crash restarts, and SHA-256 verification (`#17`).
- **BYOK, Daemon, Upgrade & Tooling:**
  - Fixed BYOK proxy correctness for CommandCode NDJSON replies, health checks, timeouts, and login (`#26`).
  - Made `agy-upgrade` backups restorable and kept the daemon scheduler non-blocking (`#24`).
  - Hardened `envkit` command logging, JSON exit codes, gateway port handling, and `runner` prepare destination checks (`#25`).
  - Compacted pre-release rollup summaries to `<oldest>–<newest>, N releases` so release notes stay readable.
  - Bumped `softprops/action-gh-release` from `3.0.6` to `3.1.0` (`#10`).

---

## v1.1.5-rc.40

Paragrav `v1.1.5-rc.40` (`versionCode 46`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.39`, `v1.1.5-rc.38`, `v1.1.5-rc.37`, `v1.1.5-rc.36`, `v1.1.4`, and earlier `v1.x` releases.

- **Fixed `Manage` Button Touch Handling in OpenCode Model Picker:**
  - Added a `window`-level capture-phase touch/pointer/click interceptor (`installManageCaptureInterceptor`) with bounding-rect hit-testing (+12px touch slop) and drag-scroll filtering so tapping **Manage** (`Kelola`) next to `Paragrav BYOK` registers reliably even if an invisible overlay, `pointer-events: none`, or Kobalte/SolidJS capture handler intercepts normal button events.
  - Added immediate tap feedback (`Opening…` / `Membuka…`), preserved HTTP status/error details in `enginePost()` (`cache: "no-store"`), dismissed OpenCode's model picker only after `{ ok: true }`, and surfaced an explicit toast message if the proxy call fails instead of failing silently.

---

## v1.1.5-rc.39

Paragrav `v1.1.5-rc.39` (`versionCode 45`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.38`, `v1.1.5-rc.37`, `v1.1.5-rc.36`, `v1.1.5-rc.35`, `v1.1.5-rc.34`, `v1.1.5-rc.33`, `v1.1.5-rc.32`, `v1.1.4`, and earlier `v1.x` releases.

- **OpenCode Model Picker Inline `Manage` Button:**
  - Replaced the injected multi-row `Paragrav Engine` card inside OpenCode's model picker sheet (which overlapped the sheet header/rows and blocked touches on Android WebView) with a single compact inline **Manage** (`Kelola`) button on the `Paragrav BYOK` header row — matching Paragrav's own model picker UX.
  - Tapping **Manage** cleanly closes the OpenCode dialog and opens the native Android **Engine** bottom sheet (`NativeEngineSheet`), where all controls are 100% touchable without any WebView overlay interference.
- **Native Engine Sheet Shortcut:**
  - Added an **AI Models & API Keys** button in `NativeEngineSheet` right below **Sync Config Now**, giving one-tap access to **Switch to Antigravity**, **Engine Settings**, **AI Models & API Keys**, and **Sync Config Now** from OpenCode's model picker.

---

## v1.1.5-rc.38

Paragrav `v1.1.5-rc.38` (`versionCode 44`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.37`, `v1.1.5-rc.36`, `v1.1.5-rc.35`, `v1.1.5-rc.34`, `v1.1.5-rc.33`, `v1.1.5-rc.32`, `v1.1.4`, and earlier `v1.x` releases.

- **OpenCode Model Picker Engine Menu Layout Fix:**
  - Fixed `findModelPickerContainers()` and `mountModelPickerEngineSection()` in `web/opencode/__oc_android_boot.js` to target the innermost `[data-slot="dialog-content"]` container and insert the Paragrav Engine card directly above the footer (`Manage models` / `Connect an integration`) instead of overlaying `Search models` and model rows.
  - Redesigned `.paragrav-oc-model-engine-panel` as a compact, opaque light/dark card with a `Paragrav Engine` header, primary **Switch to Antigravity** button, and cleanly separated **Engine Settings**, **AI Models & API Keys**, and **Sync BYOK & MCP** rows.
- **Fixed `Switch to Antigravity` Action & Proxy Race:**
  - Stopped `pointerdown`/`mousedown` propagation on the injected panel so sheet drag/focus handlers do not swallow button taps, closed the native dialog on success, and reset the button with `Switch failed` / `Gagal beralih` feedback if a request fails.
  - Updated `OpenCodeEngineProxy.kt` to defer `EngineManager.switchEngine(...)` until after the HTTP `200 {"ok":true}` response is written and flushed so stopping the proxy does not drop the response in flight.

---

## v1.1.5-rc.37

Paragrav `v1.1.5-rc.37` (`versionCode 43`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.36`, `v1.1.5-rc.35`, `v1.1.5-rc.34`, `v1.1.5-rc.33`, `v1.1.5-rc.32`, `v1.1.4`, and earlier `v1.x` releases.

- **Settings Sidebar Cleanup:**
  - Removed the `AG` / `OpenCode` pill badge next to the **Engine** item in the Settings sidebar.
- **OpenCode Model Picker & Engine Switcher:**
  - Removed the floating top-right `• AG` pill in OpenCode and moved its 4 actions (`Switch to Antigravity`, `Engine Settings`, `AI Models & API Keys`, `Sync BYOK & MCP`) into the OpenCode **Model AI** picker sheet.
  - Sanitized `/` in `Paragrav BYOK` `opencode.json` model map keys (`/` → `__`) while keeping the exact upstream `"id"` and `"name"` so selecting slash-containing models (e.g. `deepseek/deepseek-v4.1-flash`, `z-ai/glm-5.3-flash`) preserves their labels.
- **OpenCode System Color Scheme Sync:**
  - Added `systemTheme` and `resolvedTheme` to the OpenCode boot payload and installed a `window.matchMedia('(prefers-color-scheme: ...)')` shim + `__agOnSystemThemeChanged` handler so `System` follows the device's real Light/Dark theme on Android WebView.
- **CommandCode Multi-Account Fix & Tests:**
  - Preserves existing/legacy CommandCode accounts when adding a new account and aligns `CommandCodeAuthManagerTest` so legacy `null` metadata stays untouched.

---

## v1.1.5-rc.36

Paragrav `v1.1.5-rc.36` (`versionCode 42`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.35`, `v1.1.5-rc.34`, `v1.1.5-rc.33`, `v1.1.5-rc.32`, `v1.1.4`, and earlier `v1.x` releases.

- **Fixed Test Fixture in `OpenCodeConfigSyncTest`:**
  - Updated profile fixtures to canonical `models: [{modelId, enabled}]` array read by `AiProfileStore.extractSpecs`.
- **Includes all OpenCode AI Models & API Keys parity/sync features from `v1.1.5-rc.33`–`v1.1.5-rc.35`.**

---

## v1.1.5-rc.35

Paragrav `v1.1.5-rc.35` (`versionCode 41`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.34`, `v1.1.5-rc.33`, `v1.1.5-rc.32`, `v1.1.4`, and earlier `v1.x` releases.

- **Fixed Unit Test `JSONArray.put` Call in `OpenCodeConfigSyncTest`:**
  - Replaced `JSONArray().put("cc-model-a", "cc-model-disabled")` with chained `.put("cc-model-a").put("cc-model-disabled")`.
- **Includes all OpenCode AI Models & API Keys parity/sync features from `v1.1.5-rc.33` and dialog fixes from `v1.1.5-rc.34`.**

---

## v1.1.5-rc.34

Paragrav `v1.1.5-rc.34` (`versionCode 40`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.33`, `v1.1.5-rc.32`, `v1.1.4`, and earlier `v1.x` releases.

- **Fixed Kotlin Compilation in OpenCode AI Models Dialog:**
  - Imported `OpenCodeAiModelsDialog` in `MainActivity.kt`, fixed `ConsoleMessage.message()` invocation and `resolveIsDark(Context, ThemeManager?)` parameter type in `OpenCodeAiModelsDialog.kt`, and aligned backdrop close selector.
- **Includes all OpenCode AI Models & API Keys parity/sync features from `v1.1.5-rc.33`.**

---

## v1.1.5-rc.33

Paragrav `v1.1.5-rc.33` (`versionCode 39`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.32`, `v1.1.4`, and earlier `v1.x` releases.

- **Added Full "AI Models & API Keys" Parity & Live Sync to OpenCode Engine:**
  - Added **AI Models & API Keys** summary card (`Hybrid (Google + API Key): <profile> (N profile(s))` / `Active: ...` / `No-Login BYOK Mode...`) with **Manage Keys** button in OpenCode Settings (`web/opencode/__oc_android_boot.js` and `web/opencode/app.js`) plus quick-switcher menu entry on Android.
  - Added isolated full-featured WebView modal dialog (`OpenCodeAiModelsDialog.kt`) hosting `ai_models_menu.js` with existing `AndroidBridge` (zero new `@JavascriptInterface` methods), Light/Dark/Ambient theme parity, Hybrid Orchestrator support, and automatic sync-on-dismiss.
  - Added non-secret `/__paragrav_engine/aiSummary`, `/__paragrav_engine/openAiModelsSheet`, live upstream reload (`/api/location/reload` + `/instance/dispose`), and Windows Desktop parity (`opencode_http.go`, `opencode_switcher.go`, `opencode_switcher_test.go`).
  - Updated `OpenCodeConfigSync` and `AiModelManager` to sync **all** wire protocols (`openai`, `anthropic`, `genai`, `commandcode`), respect master `enabled`, support `Models: Active Pool` (unprefixed auto-failover) vs `Models: Combine All`, include `gemini-pro-orchestrator-hybrid`, route `commandcode` `/v1/generate` requests through OpenAI-compatible SSE/JSON, and auto-sync `opencode.json` on config save.
- **Fixed Settings Sidebar Engine Icon:**
  - Uses `deployed_code` icon instead of missing `memory` glyph.

---

## v1.1.5-rc.32

Paragrav `v1.1.5-rc.32` (`versionCode 38`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.31`, `v1.1.4`, and earlier `v1.x` releases.

- **Fixed Settings Sidebar "Engine" Button Delay & Tap Not Opening:**
  - Promoted **Engine** into a first-class **native React Settings screen** inside `PatchEmbeddedSettingsScreens` (`__agEmbeddedSettingsScreensPatch`, matching `Account`, `Catalogue`, and `Remote`), registered directly under `preferences` right after `General` with native `"memory"` icon and search keywords.
  - Appears instantaneously on frame 0 when opening Settings (zero DOM/MutationObserver pop-in delay).
  - Clicking **Engine** now navigates natively on both **mobile drill-down** and **desktop/tablet split-pane**, mounting `window.__agEngineSwitcher.mountEmbedded()` inside the native Settings section wrapper.
  - Removed duplicate DOM sidebar button injection from `web/src/patches/engine_switcher/inject.js`; kept lightweight badge sync (`AG` / `OpenCode`) onto React's native button without intercepting clicks.

---

## v1.1.5-rc.31

Paragrav `v1.1.5-rc.31` (`versionCode 37`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.30`, `v1.1.4`, and earlier `v1.x` releases.

- **Fixed OpenCode Workspace "Project folder not found":**
  - `OpenCodeEngineProxy.resolveDefaultWorkspace()` now creates `/storage/emulated/0/Documents/Paragrav` (`mkdirs()`) and verifies write access, falling back to `runtime.getProjectsDir()` when unavailable.
  - Added `resolveValidActiveWorkspace()` and stale workspace migration in `web/opencode/__oc_android_boot.js` (`fallbackFromWorkspace`) to rewrite old missing paths in `tabs`, `tabs.recent`, and `server.projects.local`.
- **Fixed OpenCode AI Responses Stuck at "Working":**
  - Fixed `OpenCodeEngineProxy.copyChunkedDecoded()` to flush after every chunk so long-lived SSE (`/api/event`) streams deliver tokens immediately instead of stalling in `BufferedOutputStream`.
  - Added `Cache-Control: no-cache, no-transform` / `X-Accel-Buffering: no` headers for `text/event-stream` responses and chunked request body support in `readRequestBodyOr413()`.
  - Added regression test in `OpenCodeEngineProxyTest.kt`.
- **Added Quick Switch Back to Antigravity in OpenCode Mode:**
  - Added compact `AG` quick-switch pill in `web/opencode/__oc_android_boot.js` with popover menu (**Switch to Antigravity**, **Engine Settings**, **Sync BYOK & MCP**) and outside-tap / `Escape` / Android back-press dismissal.
- **Refactored Paragrav Engine Settings & Sidebar UX:**
  - Removed duplicate Engine card from **Settings → General**; Engine controls now live solely under the left sidebar **Engine** tab.
  - Registered `injectEngineSidebarNavItem` in `window.__agSettingsNavInjectors` for zero-delay synchronous rendering when Settings opens, and registered `agy-eng-*` / Engine IDs in `dom-scheduler.js`.
  - Polished Engine Settings UI with a responsive 2-column runtime card grid, aligned card footers, and grouped primary vs utility runtime action rows.

---

## v1.1.5-rc.30

Paragrav `v1.1.5-rc.30` (`versionCode 36`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.29`, `v1.1.4`, and earlier `v1.x` releases.

- **Native OpenCode Android Experience ("Two Apps in One"):**
  - Replaced the custom OpenCode Workbench landing UI with a full same-origin loopback reverse proxy (`OpenCodeEngineProxy`) that serves OpenCode's **official built-in v2 web SPA** directly from `opencode serve`, matching the architecture of OpenCode Android (`OpenCode-v2.6.4-r1.apk`).
  - Added `app/src/main/assets/web/opencode/__oc_android_boot.js` injected into OpenCode HTML documents (with `window.__PARAGRAV_OC_BOOT__` and `HttpOnly; SameSite=Strict` cookie authentication):
    - ServiceWorker neutralization & cache clearing for fresh local assets.
    - Bidi RTL/LTR writing support with strictly LTR code/diff/terminal isolation.
    - Kobalte touch menu → modal dialog ghost-click shield for Android WebView.
    - Default workspace seeding (`/storage/emulated/0/Documents/Paragrav`), persisted tab origin rewriting, and first-launch redirect to `/new-session?draftId=...`.
    - Enhanced `DirectoryPickerDialog` with `Storage` quick-jump to `/storage/emulated/0`.
    - Bi-directional theme sync (`POST /__paragrav_engine/theme`), native splash dismissal (`POST /__paragrav_engine/ready`), and Android Doze SSE/WS resume guard (`oc:host-resume`).
    - Native **Paragrav Engine** card inside OpenCode **Settings** (Switch to Antigravity, Sync BYOK & MCP, Open Engine Sheet) with zero foreign floating buttons.
  - Added chunked transfer decoding in `OpenCodeEngineProxy` for both HTML injection and streaming `/api/*` + SSE `/api/event` responses.
  - Added `EngineManager` UI callbacks wired cleanly in `MainActivity` (keeping the exact 116 `@JavascriptInterface` method contract in `AndroidBridge`).
- **Tests:**
  - Added `OpenCodeEngineProxy.injectBootIntoHtml()` unit tests in `OpenCodeEngineProxyTest.kt`.

---

## v1.1.5-rc.29

Paragrav `v1.1.5-rc.29` (`versionCode 35`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.28`, `v1.1.4`, and earlier `v1.x` releases.

- **Fixed OpenCode Engine Switch Exit 127 (`libstdc++.so.6` missing):**
  - Fixed `OpenCodeInstaller.selectLinuxArm64Asset()` to prefer exact glibc `opencode-linux-arm64.tar.gz` and strictly reject `-musl` builds (which matched alphabetically first on `v2.6.7` and required `libstdc++.so.6` / `ld-musl-aarch64.so.1`).
  - Added `ElfKind.MUSL` detection in `OpenCodeElfProbe`; rejected `MUSL` binaries during install/import, `isBinaryInstalled()`, and `OpenCodeSupervisor` startup with clear reinstall guidance so stale `rc.27`/`rc.28` musl installs are flagged immediately.
  - Staged archive extraction atomically and ensured `XDG_STATE_HOME` and `XDG_CACHE_HOME` are configured for OpenCode.
- **Fixed Stuck OpenCode Download Progress UI:**
  - Added multi-listener support in `OpenCodeInstaller` (with byte progress when `Content-Length` is missing and preserved GitHub API errors), pushed `window.__onAgOpenCodeEngineEvent` updates from `AndroidBridge` (still exact 116 `@JavascriptInterface` methods), and added a 500 ms polling fallback + indeterminate progress bar in the Engine Switcher web UI.
  - Properly JSON-escaped `MainActivity` binary import callback events and surfaced actual error details.
- **Fixed OpenCode `v2.6.7` Readiness & API Compatibility:**
  - Updated `OpenCodeSupervisor.probeHealth()` to probe `/api/info` first and require `2xx` JSON (preventing false readiness on OpenCode v2's HTML SPA fallback).
  - Updated `web/opencode/api.js` and `web/opencode/app.js` to treat HTML responses as 404 in `tryPaths`, auto-detect OpenCode v2 `/api/*` routes (including `/api/event`, `/api/pty`, and `location[directory]`), and unwrap `data.data` in `loadProviders()`.
- **Expanded Unit Tests (`OpenCodeEngineProxyTest.kt`):**
  - Added coverage for glibc-over-musl asset selection, `MUSL`/`GLIBC`/`BIONIC` ELF probing, JSON readiness checks, and fail-fast `MUSL` command rejection.

---

## v1.1.5-rc.28

Paragrav `v1.1.5-rc.28` (`versionCode 34`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.26`, `v1.1.4`, and earlier `v1.x` releases (`v1.1.5-rc.27` failed to compile due to `FileWriter.write('\n')` in `OpenCodeSupervisor.kt`).

- **Fixed Kotlin Compile Error (`OpenCodeSupervisor.kt`):**
  - Replaced `fw.write('\n')` with `fw.write("\n")` in `appendLogLine`.

---

## v1.1.5-rc.27

Paragrav `v1.1.5-rc.27` (`versionCode 33`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.26`, `v1.1.4`, and earlier `v1.x` releases.

- **Fixed OpenCode Engine Switch Hang & glibc Loader Crash:**
  - Fixed `OpenCodeSupervisor` to launch GLIBC OpenCode binaries via Paragrav's bundled `libloader.so` (`RuntimePaths.LOADER_NAME`, with `ld-linux-aarch64.so.1` fallback) and fail fast when the loader is missing.
  - Updated `CoreServerService` and `EngineManager` to call `CoreRuntimeState.markCoreReady(...)` when OpenCode is ready and `markCoreError(...)` on failure instead of leaving `serverUrl = null` until the 60s timeout.
  - Added immediate premature-exit detection, redacted logging to `files/logs/opencode.log` (included in `LogExporter` diagnostics), and a `Switch to Antigravity` recovery button on the splash error overlay.
  - Fixed `MainActivity` JS import event name (`__onAgOpenCodeEngineEvent`) and skipped Android-unsafe `location.reload()` / `location.href` redirects in `web/opencode/app.js` during engine switches.
- **Redesigned Engine Switcher UI & Settings Sidebar Menu:**
  - Added a dedicated **Engine** item (`settings-nav-item-Engine`) to the Settings left sidebar and mobile drawer with active engine badge (`AG` / `OpenCode`) and an inline `#agy-engine-settings-pane`.
  - Fixed missing `ensureEngineSwitcherStyles()` injection on the Settings → General Engine card and redesigned both the web pane and Android `NativeEngineSheet` with clean card spacing, status badges, compact 2-column actions, auto-sync toggle, and collapsible advanced install options (zero `:has()` CSS).

---

## v1.1.5-rc.26

Paragrav `v1.1.5-rc.26` (`versionCode 32`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.23`, `v1.1.4`, and earlier `v1.x` releases (`v1.1.5-rc.24`/`v1.1.5-rc.25` tags were skipped due to Kotlin compile / stale unit test count fixes resolved here).

- **Updated Android Unit Test Contract Counts:**
  - Updated `AndroidBridgeSecurityTest` to assert exact **116** `@JavascriptInterface` methods (including the 6 Dual-Engine OpenCode Switcher methods) and `NativeBottomSheetTest` to assert **6** canonical native sheets (`SHEET_ENGINE`) with alias checks.  - **Fixed Android Kotlin Compilation in OpenCode Engine:**
  - Fixed nested block comment in `OpenCodeEngineProxy.kt` KDoc (`/__oc_api/*` → `/__oc_api/...`) that cascaded into unresolved references in `EngineManager.kt`.
  - Specified explicit `emptyList<String>()` in `OpenCodeConfigSync.kt`, made `activeConn` non-null `HttpURLConnection` in `OpenCodeInstaller.kt`, fixed nullable `lastError` logging and `ProcessBuilder(cmd)` in `OpenCodeSupervisor.kt`, and added missing `NativeEngineSheet` import in `MainActivity.kt`.
- **Dual-Engine Support: Antigravity & OpenCode (`3c421b6`):**
  - Added mutually exclusive engine switching (`Antigravity language_server` ↔ `OpenCode opencode serve`, loopback port `45273` / dev `45274`) in Engine Switcher (`Settings ➔ Engine` / Native Engine Sheet) on Android and Windows 11 Desktop.
  - On-demand official GitHub Releases downloader + local binary import (`OpenCodeInstaller` on Android with ELF64 Bionic/glibc probe + `liblse_compat.so`; `internal/opencode` on Desktop with Windows Job Object `KILL_ON_JOB_CLOSE`).
  - Server-side `OPENCODE_SERVER_PASSWORD` + `Authorization: Basic` injection in loopback proxy, foreign `Origin` `403` rejection, payload limit `64 MiB`, and `AppFileProvider` / log redaction hardening.
- **Seamless Paragrav UI for OpenCode (`web/opencode/`):**
  - Kept Paragrav's exact UI/UX shell (Light/Dark/System/Ambient Glass, Lite Motion, floating capsule pill composer, push-drawers, mobile FABs, right side panel, Settings overlay) with adapted OpenCode Android features:
  - **Model Picker sheet:** `Search models`, prioritized `OpenCode Free` grouping, `Free` badges, `Manage models` (pin/hide), `+ Connect an integration` (API key/OAuth/disconnect), reasoning variants, and dynamic agents.
  - **Composer & chat:** Slash commands & `@` file mentions autocomplete, file/image attachments (up to 8 MiB), question prompt cards, todo/plan checklist dock, subagent child session bar, Undo/Redo/Fork/Share, RTL/LTR isolation, and SSE + PTY background/Doze auto-reconnect guard.
  - **Tools & Settings:** Multi-project Workspace switcher (+ Android folder picker, default `/storage/emulated/0/Documents/Paragrav`), Git branch pill & per-file VCS status badges (`M`/`A`/`D`/`U`), Files/Search/Preview, Diff viewer, multi-tab PTY Terminal, MCP management, **Skills & Rules** (`AGENTS.md` + OpenCode skills), and **Plugins & LSP** status (read-only).
  - **Sync & Context Handoff:** Non-destructive BYOK + Local AI sync (`{env:PARAGRAV_GATEWAY_TOKEN}`) and bidirectional `mcp_config.json` ↔ `opencode.json` sync; Context Handoff (`Send context to OpenCode` / `Context Handoff` menu) to carry bounded Markdown summaries across engines (project files & `AGENTS.md` shared automatically).
- **Bridge Parity & Docs:** Zero `@JavascriptInterface` regression (`AndroidBridge` stays at 116 methods / 6 native sheets; Desktop dispatcher stays at 120 methods), zero `:has()` CSS, updated `docs/ARCHITECTURE.md` and `docs/usage.md`.

---

## v1.1.5-rc.23

Paragrav `v1.1.5-rc.23` (`versionCode 29`, upstream `language_server` `v2.43.1`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.22`, `v1.1.4`, and earlier `v1.x` releases.

- **Fixed Blank White Screens on `ManageAccount`, `Remote`, and `Catalogue` (`78615b5`):**
  - Added dynamic Settings section wrapper detection (`detectSettingsSectionComp`, resolving `NW` in Antigravity `v2.43.1` instead of the stale `Q1` hook fallback) in `PatchEmbeddedSettingsScreens` (`go/internal/builder/webpatch/patches_ux.go`) so all three embedded settings wrappers render content below the header.
  - Strengthened `VerifyPatchedContent` (`embedded_settings:section_wrapper`) and added `TestDetectSettingsSectionComp` coverage.
- **Fixed Side Question Insert (`↵`) Button Not Jumping to Main Chat (`78615b5`):**
  - Replaced the deceptive no-op fallback in `PatchSideQuestionInsert` with an exact Antigravity `v2.43.1` patch for `fzd()` that closes `stacked`/`popover` side panels or unmaximizes `maximized` panels and focuses/drafts into the main chat, plus regression tests (`TestPatchSideQuestionInsert`).
- **Fixed Language Switcher on Nested SPA Routes (`78615b5`):**
  - Updated `PatchI18nCatalogPath` (`go/internal/builder/webpatch/patches_hybrid.go`) with an anchored boot-time `HTMLScriptElement.src` resolution patch (`__agI18nAbsScriptSrcPatch`) so fetching `/i18n/<locale>.json` resolves against the document root instead of returning HTML SPA fallback on routes like `/c/...` or `/settings/...`.
- **Includes Preceding `main` Changes Since `v1.1.5-rc.21`:**
  - Synced upstream Antigravity core & web UI to `v2.43.1` and adapted all 37 Web UI patches (`40053ee`, `174b4a2`, `60308d9`, `b2be60d`, `bc64e81`).

---

## v1.1.5-rc.21

Paragrav `v1.1.5-rc.21` (`versionCode 27`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.20`, `v1.1.4`, and earlier `v1.x` releases.

- **Full-Screen QR Scanner Overlay With Gallery Picker for Remote Desktop (`ee33a9a`):**
  - Added a full-screen QR scanner overlay (`openFullscreenQrScanner` / `closeFullscreenQrScanner`) in `web/src/patches/remote_desktop/{modal,styles,inject,public-api}.js` with camera preview, viewfinder frame, torch toggle, inline status feedback, and image gallery QR decoding.
  - Updated Android back handling (`web/src/patches/web_optimizations/mobile-ux.js` and `installBackDismissHook`) to dismiss `.agy-remote-scanner-overlay` before closing the Remote Desktop modal.
- **Added `libparagrav-exec.so` `LD_PRELOAD` Shim for Termux Prefix Paths (`3fb5990`):**
  - Added `native/paragrav-exec/paragrav_exec.c` and prebuilt `env/overlay/lib/libparagrav-exec.so` (built in `.github/workflows/build-and-release.yml` as ARMv8.0-A with 16 KiB `PT_LOAD`, full RELRO, and `BIND_NOW`) to rewrite hardcoded Termux prefix paths.
  - Wired `libparagrav-exec.so` into `LD_PRELOAD` across `EnvInstaller.kt`, `EnvPaths.kt`, `SeedPackageInstaller.kt`, `ShellBridgeInstaller.kt` (bumped `BRIDGE_FORMAT` to `11`), `env/overlay/etc/profile.d/00-env.sh`, and `go/internal/pkgmgr/rewrite.go`.
- **Frosted Modal Surface for Account Picker Sheets (`90d7e81`):**
  - Added `.agy-ga-picker-backdrop`, `.agy-ga-picker-sheet`, `.agy-ga-picker-head`, and `.agy-ga-picker-list` to the frosted modal/scrim rules in `web/src/patches/ambient_theme/styles.js` and `web/src/patches/gemini_ui/{sheets,surfaces}.js`, plus regression assertions in `go/internal/builder/webpatch/ambient_theme_test.go`.

---

## v1.1.5-rc.20

Paragrav `v1.1.5-rc.20` (`versionCode 26`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.19`, `v1.1.4`, and earlier `v1.x` releases.

- **Fixed `Use Hybrid in Chat` on Accounts With a Native Google Orchestrator (`v2.43.0`):**
  - Updated `PatchHybridOrchestrator` (`go/internal/builder/webpatch/patches_hybrid.go`) to use `EOc` instead of row-grouper `IOc` so `_agOrchOpt` resolves to the orchestrator option rather than an array.
  - Restored `wOc` for default-effort lookup in `SPc` and bridge `fmt`, guarded `selectOrchestrator` against non-option/array values, and added regression assertions in `orchestrator_keyboard_test.go`.
- **Configured TLS CA Cert Bundle for Android Go BYOK Sidecar:**
  - Updated `GoByokSidecar.kt` to set `HOME`, `PREFIX`, `SSL_CERT_FILE` (preferring `$filesDir/runtime/certs/ca-certificates.crt`, then `$prefix/etc/tls/cert.pem`), and `GODEBUG=netdns=go` (and strip `LD_PRELOAD`) when launching `agy-svc byok`.
  - Added fallback CA bundle resolution (`resolveFallbackCertFile` / `defaultTLSClientConfig`) in `go/internal/byok/server.go` for Linux/Android environments without standard `/etc/ssl` cert paths.
  - Added unit tests in `GoByokSidecarTest.kt` and `go/internal/byok/tls_fallback_test.go`.

---

## v1.1.5-rc.19

Paragrav `v1.1.5-rc.19` (`versionCode 25`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.18`, `v1.1.4`, and earlier `v1.x` releases.

- **Pure-Go Migration of 6 Android CLI Tools & 2 CI Scripts (zero external dependencies, `go 1.22` compatible):**
  - Ported `agy-common`, `agy-fix-paths`, `agy-notify`, `agy-upgrade`, `agy-patcher`, `agy-core-kit`, and `agy-daemon` into `go/internal/*` and `go/cmd/*`, and rebuilt the 6 Android ARMv8.0-A (`GOARM64=v8.0`, 16 KiB `PT_LOAD`) binaries in `env/overlay/bin/`.
  - Ported `.github/scripts/sync_meta.py` to `go/internal/syncmeta` / `go/cmd/agy-sync-meta` and `.github/scripts/release_notes.sh` to `go/internal/releasenotes` / `go/cmd/agy-release-notes`.
  - Updated `go/internal/builder/{rustbuild,apk}.go`, `go/internal/runner/prepare.go`, `.github/workflows/{build-and-release,upstream-watch,pages,sync-meta}.yml`, and `docs/ARCHITECTURE.md` to build and invoke the Go tools while keeping `rust/` workspace tests and native `.so` libraries (`libagy_native.so`, `liblse_compat.so`) intact.
- **Includes Preceding `main` Commit Since `v1.1.5-rc.18`:**
  - Added `$PREFIX/etc/resolv.conf` DNS fallback when `/etc/resolv.conf` is absent in `go/internal/byok` (`1567dc8`).

---

## v1.1.5-rc.18

Paragrav `v1.1.5-rc.18` (`versionCode 24`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.17`, `v1.1.4`, and earlier `v1.x` releases.

- **Go BYOK Sidecar Delegation, Lifecycle & Config Sync on Android:**
  - Wired optional loopback delegation in `CloudCodeHybridProxy.kt` to route non-local BYOK inference through `GoByokSidecar` (`agy-svc byok`, strict `127.0.0.1`) while preserving full Kotlin fallback on any failure.
  - Activated automatic lifecycle management in `CoreServerService.kt`: starts `GoByokSidecar` after OverlaySync when BYOK is enabled (`enabled == true`, zero overhead for non-BYOK users) and stops it cleanly on service teardown.
  - Added atomic owner-only config synchronization (`syncConfigFile` using temp file + rename and owner-only permissions) in `GoByokSidecar.kt`, kept in sync automatically by `AiModelManager.saveConfigJson(...)`.
  - Added pure-JVM unit coverage in `GoByokSidecarTest.kt` for runtime config/PID paths and atomic config overwrite.
- **Shared Pure-Go Relay Codec Package (`go/internal/relay`):**
  - Ported `app/src/main/kotlin/com/paragrav/remote/RelayCodec.kt` to zero-dependency Go (`go/internal/relay/codec.go`): Base64 encode/decode (URL-safe tolerance), SSE stream parser, incremental JSON-array stream parser, Google/ConnectRPC/HTTP status-to-gRPC canonical mappers, proxy upstream error header extraction, and hex/random helpers (`crypto/rand`).
  - Added full unit tests (`go/internal/relay/codec_test.go`) covering edge cases across all codec and status-mapping functions.

---

## v1.1.5-rc.17

Paragrav `v1.1.5-rc.17` (`versionCode 23`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.16`, `v1.1.4`, and earlier `v1.x` releases.

- **Unified Multicall Go Binary (`agy-svc`) for Android Overlay (-62.4% / -13.19 MiB):**
  - Consolidated `agy-pkg`, `agy-env`, `agy-bus`, `agy-runner`, and `byok` into a single ARMv8.0-A Go multicall binary `env/overlay/bin/agy-svc` (`7.94 MiB`, replacing `21.13 MiB` of 4 separate Go binaries) while keeping standalone `go/cmd/*` and cross-platform Desktop Companion `agy-byok-proxy-*` builds intact.
  - Updated `go/internal/builder/rustbuild.go`, `.github/workflows/build-and-release.yml`, `.gitattributes`, `docs/ARCHITECTURE.md`, and `docs/README.md` to ship only `env/overlay/bin/agy-svc` so APK assets never duplicate binaries.
  - Updated `PkgInstaller.kt`, `OverlaySync.kt`, and `PkgInstallerTest.kt` to create runtime symlinks/wrappers (`agy-pkg`, `pkg`, `agy-env`, `agy-system`, `agy-logs`, `termux-clipboard-{get,set}`, `agy-bus`, `agy-runner`) on device and replace stale legacy standalone ELFs on upgrade while preserving custom non-ELF user scripts.
- **Cross-Runtime BYOK Contract Tests & `byok-proxy.mjs` Fix:**
  - Added canonical golden fixture `tests/contracts/byok-contract.json` and dual-runtime test `go/internal/byok/contract_test.go` verifying parity across `go/internal/byok` and `app/src/main/assets/remote/byok-proxy.mjs`.
  - Fixed `parsePlaceholderSlot` upper-bound check in `byok-proxy.mjs` so out-of-range slots (`MODEL_PLACEHOLDER_M1651`) return `-1` matching Go, and tracked `commandcode`/`opencode` provider order delta.
- **Shared Go OAuth URL Matcher (`go/internal/oauth`):**
  - Ported `OAuthConstants.kt` & `AuthUrlMatcher.kt` to `go/internal/oauth` with unit tests for future cross-platform reuse.
- **Includes Preceding `main` Commits Since `v1.1.5-rc.16`:**
  - Replaced provider tabs with Hybrid-style picker card in Account UI (`0b89e2e`).
  - Added invalid tool-call loop guard and CommandCode reasoning/schema fixes (`d5909b6`).

---

## v1.1.5-rc.16

Paragrav `v1.1.5-rc.16` (`versionCode 22`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.14`, `v1.1.4`, and earlier `v1.x` releases.

- **Pinned CI Rust Toolchain to `1.100.1` for ARMv8.0-A ELF Verification:**
  - Pinned `dtolnay/rust-toolchain` to `1.100.1` in `.github/workflows/build-and-release.yml` and `.github/workflows/upstream-watch.yml` so all Android ARM64 Rust binaries (`agy-daemon`, `agy-fix-paths`, `agy-notify`, `agy-upgrade`, `agy-patcher`, `agy-core-kit`, `libagy_native.so`) remain strictly ARMv8.0-A with zero ARMv8.1+ LSE atomic instructions (avoids the `rustc 1.101.0` auto-update regression).
  - Includes all changes from `v1.1.5-rc.15` (Hybrid-Orchestrator-style Account View & Switch picker in Manage Account for Web & Android Native, Ambient theme overrides, and `NativeBottomSheetTest.kt` unit tests).

---

## v1.1.5-rc.15

Paragrav `v1.1.5-rc.15` (`versionCode 21`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.14`, `v1.1.4`, and earlier `v1.x` releases.

- **Added Hybrid-Orchestrator-Style Account View & Switch Picker in Manage Account:**
  - Added an Account View & Switch slot card (header label, provider pill badge, and full-width rounded dropdown picker button with chevron) across Web (`ManageAccount` full-screen, modal, and Desktop) in `web/src/patches/google_accounts/{config,modal,styles}.js` and Android Native in `NativeAccountsSheet.kt` for Google, CommandCode, and OpenCode tabs.
  - Displays only the selected/active account detail card by default instead of stacking all saved accounts vertically, with a `Show All Accounts (N)` option in the bottom-sheet picker to view all accounts at once and automatic search filtering when 6+ accounts exist.
  - Added Ambient Glass theme overrides for `.agy-ga-slot`, `.agy-ga-picker-btn`, and `.agy-ga-picker-search` in `web/src/patches/ambient_theme/styles.js`, plus `resolveDisplayedAccountId` unit tests in `NativeBottomSheetTest.kt`.

---

## v1.1.5-rc.14

Paragrav `v1.1.5-rc.14` (`versionCode 20`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.13`, `v1.1.4`, and earlier `v1.x` releases.

- **Removed OpenCode Free-Tier Models (Kept Console API Key Access):**
  - Removed the anonymous `public` keyless free-tier mode, `Use Free Models` buttons, and 9 free-tier model presets from Android (`AiModelManager`, `AiProfileStore`, `OpenCodeAuthManager`, `NativeAccountsSheet`), Go/Desktop (`go/internal/byok`, `go/pkg/byok`), and WebView (`ai_models_menu/config.js`, `google_accounts/modal.js`).
  - Kept OpenCode Console API key access (`OPENCODE_API_KEY`, `Open Console`, `auth.json` import, multi-account switching, and paid Console/Go models).
  - Updated unit tests (`OpenCodeFreeTierTest.kt`, `go/internal/byok/opencode_test.go`).
- **Optimized Account Management (`ManageAccount`) UI:**
  - Converted `.agy-ga-tabs` to a full-width 3-column grid so `Google`, `CommandCode`, and `OpenCode` tabs fit cleanly on mobile screens without horizontal scrolling or clipping.
  - Added polished `.agy-ga-input`, `.agy-ga-card-top`, and `.agy-ga-form-actions` styles for clean input padding, top-right status pill alignment, and inline validation feedback on empty key.
  - Fixed missing `opencode` tab refresh handling in `refreshGoogleAccountsUi()`.

---

## v1.1.5-rc.13

Paragrav `v1.1.5-rc.13` (`versionCode 19`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.12`, `v1.1.4`, and earlier `v1.x` releases.

- **Fixed Startup Crash After Enabling OpenCode Free (`sOc.set is not a function`):**
  - Fixed a typo in `PatchHybridOrchestrator` (`go/internal/builder/webpatch/patches_hybrid.go`) for `web/main.js` `v2.43.0` where BYOK `::effort=` variant grouping called `sOc.set(_d,_l)` (a helper function) instead of `rOc.set(_d,_l)` (the effort-order `WeakMap`).
  - Updated the regex fallback `reOrchRb` to extract the effort-order `WeakMap` identifier dynamically from `a.set(b,d);<var>.set(d,l);` instead of hardcoding `qYc`.
  - Added regression assertions in `go/internal/builder/webpatch/orchestrator_keyboard_test.go` ensuring patched `web/main.js` emits `rOc.set(_d,_l);` and never contains `sOc.set(`.

---

## v1.1.5-rc.12

Paragrav `v1.1.5-rc.12` (`versionCode 18`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.11`, `v1.1.4`, and earlier `v1.x` releases.

- **Enabled OpenCode Free-Tier Models (Android + Go/Desktop + Web UI):**
  - Added OpenCode client-compatibility headers to every upstream OpenCode request across Go BYOK (`go/internal/byok`), Android `AiModelManager` / `CloudCodeHybridProxy` / `OpenCodeAuthManager`, and the Windows Desktop gateway (`desktop/internal/gateway/ai_router.go`): `User-Agent: opencode/2.6.7`, `x-opencode-client: opencode`, and a session ID in OpenCode's `ses_<timestamp><base62>` format via `x-opencode-session`.
  - Anonymous free-tier access now uses the OpenCode `Bearer public` key with no login required: the `opencode` provider is keyless-allowed in both Go (`IsKeylessAllowed`) and Kotlin (`isKeylessAllowed`), and model/chat requests add the required compatibility headers automatically for `opencode.ai` hosts.
  - Added free-tier model presets (`big-pickle`, `deepseek-v4.1-flash-free`, `mimo-v2.6-flash-free`, `nemotron-3.5-lightning-free`, `hy4-flash-free`, `flint-v1.1-free`, `muse-ember-1.1-free`, `iceman-free`, `nemotron-3.5-super-vl-free`) alongside paid OpenCode models in Go and Kotlin provider defaults and the AI Models selector.
  - Improved OpenCode model discovery to parse `type` (skipping non-chat models), `limit.{context,input,output}` token limits, and `capabilities.reasoning.effort` reasoning efforts.
  - Added a **Use Free Models** button in both the Android native OpenCode account sheet (`NativeAccountsSheet`) and the WebView OpenCode account modal (`google_accounts/modal.js`), one-tap establishing the anonymous OpenCode Free Models account without an API key.
  - Added tests: `go/internal/byok/opencode_test.go`, `go/pkg/byok/byok_test.go`, and `app/src/test/kotlin/com/paragrav/ai/OpenCodeFreeTierTest.kt`.

---

## v1.1.5-rc.11

Paragrav `v1.1.5-rc.11` (`versionCode 17`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.10`, `v1.1.4`, and earlier `v1.x` releases.

- **Added Multi-Account OpenCode Provider Support (Android + Go/Desktop):**
  - Added `providerId="opencode"` support backed by OpenCode Console/Inference (`https://opencode.ai/inference/openai/v1` OpenAI-compatible wire protocol and live model discovery via `https://opencode.ai/inference/v1/models`).
  - Implemented `OpenCodeAuthManager` (Kotlin) and `go/internal/byok/opencode.go` (Go): direct `OPENCODE_API_KEY` validation, OpenCode Console browser launch (`https://opencode.ai/console`), and automatic `auth.json` import from `~/.local/share/opencode/auth.json` (both legacy v1 keyed format and flat `apiKey` format).
  - Added multi-account OpenCode profile management with preserved `openCodeEmail`, `openCodeUserId`, `openCodeUserName`, `openCodeKeyName`, and `openCodeAuthenticatedAt` metadata across Kotlin and Go config normalizers.
  - Added **6 token-gated `@JavascriptInterface` bridge methods** on Android (`getOpenCodeAccounts`, `beginOpenCodeLogin`, `addOpenCodeApiKey`, `importOpenCodeAuthFile`, `switchOpenCodeAccount`, `removeOpenCodeAccount` — total **110** methods) and matching Windows Desktop Go bridge parity (`5` handlers bringing total to **113** registered methods + `__onAgOpenCodeLoginResult` callback bringing total to **20** canonical callbacks).
  - Added `OpenCode (N)` tab in `NativeAccountsSheet` and WebView `ManageAccount` UI with inline API key form, `Open Console`, `Import auth.json`, `Use Now` switching, and per-account removal, plus `opencode` preset in `NativeAiModelsSheet` and `opencode-login` CLI subcommand.
  - Added Go unit tests (`opencode_test.go`) and updated Android/Desktop bridge contract & parsing tests.

---

## v1.1.5-rc.10

Paragrav `v1.1.5-rc.10` (`versionCode 16`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.9`, `v1.1.4`, and earlier `v1.x` releases.

- **Fixed BYOK JSON Copy-Paste Import/Export:**
  - Added `document.execCommand('copy')` fallback in `copyBundleTextToClipboard()` when native Android clipboard or `navigator.clipboard.writeText` fails, and made `readBundleTextFromClipboard()` fall back to `navigator.clipboard.readText()` when the native bridge returns an empty string.
  - Export `Copy JSON` now retries with compact JSON if pretty-printed JSON fails to copy (e.g. exceeds the 256 KB Android clipboard limit) and displays a read-only preview textarea (`byok-export-preview`) for easy manual selection/copy.
  - Import textarea now handles `paste` events directly to sync format detection badges immediately, and `Paste Clipboard` guides the user to the textarea when clipboard access is empty or blocked.
- **Added BYOK Profile Logs Panel:**
  - Added a `Logs` button next to `Copy` on BYOK profile cards that toggles an inline collapsible panel showing profile health status, cooldown remaining, consecutive failures, last success/error details, recent failover switches, and recorded events.
  - Panel includes `Refresh`, `Copy Logs`, `Reset Health`, and `Close` controls.
- **UI Polish:**
  - Right-aligned the `Save & Apply` / `Save Profiles` footer button in the AI Models modal on both wide and narrow screens.
- **Added Conditional `update_steps` Checklist Reminder for Non-Google Models (`13ed8fa`):**
  - Automatically appends a `[Checklist Discipline]` reminder to the system prompt when the `update_steps` tool is declared (without duplicating if already present), encouraging non-Google BYOK models to update checklist steps incrementally one at a time.
  - Applied across `go/internal/byok/wire.go`, `go/internal/byok/commandcode.go`, and `app/src/main/assets/remote/byok-proxy.mjs`, with unit tests in `wire_test.go` and `commandcode_test.go`.

---

## v1.1.5-rc.9

Paragrav `v1.1.5-rc.9` (`versionCode 15`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.8`, `v1.1.4`, and earlier `v1.x` releases.

- **Fixed Account Navigation & Removed Duplicate Sidebar Entry:**
  - Removed the duplicate `Account` item from Settings `PREFERENCES` navigation so Account is accessed solely from the bottom profile footer.
  - Restored the standard `Settings > Account` screen (plan, telemetry, and the `Account` summary card with **Manage Account**).
  - Moved the unified full-screen account manager (`Google (N)` | `CommandCode (N)` tabs, quota bars, `+ Add Account`, `Use BYOK Only`) onto the dedicated hidden **`ManageAccount`** route so tapping **Manage Account** opens it cleanly on both mobile and desktop.

---

## v1.1.5-rc.8

Paragrav `v1.1.5-rc.8` (`versionCode 14`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.7`, `v1.1.4`, and earlier `v1.x` releases.

- **Fixed Unified Account Menu & Full-Screen Settings UI:**
  - Fixed the `Manage Account` button self-referential loop by removing the `SHEET_GOOGLE_ACCOUNTS` intercept in `MainActivity.openNativeSheet` and the redirect guard in `openGoogleAccountsModal`, so the summary card opens the full-screen `Settings > Account` screen and native sheet fallback works cleanly.
  - Replaced stub launcher cards inside `mountEmbeddedAccount` with the unified full-screen Account manager containing separated **`Google (N)`** and **`CommandCode (N)`** pill tabs, inline account cards, per-model quota bars, switching, removal, and browser sign-in.
  - Removed duplicate `CommandCode Accounts` card injection in Settings so only one clean `Account` summary card appears in Settings.
  - Fixed the Settings sidebar `Account` icon (`account_circle` → `person`) so it renders as a proper icon instead of raw ligature text, and added a verification check in `VerifyPatchedContent`.

---

## v1.1.5-rc.7

Paragrav `v1.1.5-rc.7` (`versionCode 13`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.6`, `v1.1.4`, and earlier `v1.x` releases.

- **Unified Account Menu (Android + WebView UI):**
  - Renamed the `Google Account` / `Google Accounts` labels to `Account` across the Settings card, account sheet header, WebView fallback modal, and empty-state copy.
  - Account menu now opens as a full-screen embedded Settings screen (matching Catalogue and Remote) instead of a bottom sheet or modal via `window.__agGoogleAccounts.openFullScreen()` and the embedded `_AgAccountSettingsScreen` route.
  - Separated `Google (N)` and `CommandCode (N)` tabs/sections inside the Account menu while keeping each provider's credentials and switching controls independent.
- **Multi-Account CommandCode Support:**
  - Added multi-account CommandCode profile management (`CommandCodeAuthManager.getSavedAccounts`, `getAccountsStatusJson`, `switchToAccount`, `removeAccount`, `disconnect`) with per-account metadata (email, user ID, key name, authenticated timestamp) stored as `providerId="commandcode"` AI profiles.
  - Added CommandCode tab UI in `NativeAccountsSheet` and WebView patches with browser sign-in, `auth.json` import, `Use Now` switching, per-account removal, `Disconnect All`, and multi-account status counts.
  - Added 7 token-gated `@JavascriptInterface` bridge methods (`openFullScreenAccount`, `getCommandCodeAccounts`, `beginCommandCodeLogin`, `importCommandCodeAuthFile`, `switchCommandCodeAccount`, `removeCommandCodeAccount`, `disconnectCommandCode`) with matching bridge security contract assertions (104 total methods), plus Windows Desktop bridge parity (`openFullScreenAccount` + 4 CommandCode handlers, 108 total registered methods).
  - Preserved CommandCode multi-account metadata (`commandCodeEmail`, `commandCodeUserId`, `commandCodeUserName`, `commandCodeKeyName`, `commandCodeAuthenticatedAt`) across Kotlin and Go AI profile normalizers so multiple accounts survive config saves.
- **Tests & Verification:**
  - Added CommandCode multi-account state parsing assertions in `NativeBottomSheetTest` and bridge method contract checks in `AndroidBridgeSecurityTest`.

---

## v1.1.5-rc.6

Paragrav `v1.1.5-rc.6` (`versionCode 12`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.5`, `v1.1.4`, and earlier `v1.x` releases.

- **Removed Floating Update Pill (WebView UI):**
  - Removed the persistent top floating update pill (`Paragrav v… ready · Install` / update banner) from `patches/app_updates` (`modal.js`, `styles.js`, `config.js`) so it no longer overlaps the top bar; the once-per-launch update dialog, Settings → General → Updates card, and General nav indicator remain intact.

---

## v1.1.5-rc.5

Paragrav `v1.1.5-rc.5` (`versionCode 11`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.4`, `v1.1.4`, and earlier `v1.x` releases.

- **CommandCode Tool-Call Turn & Stream Error Fix (Android + Go/Desktop):**
  - Preserved `functionResponse` / `function_response` parts even when CloudCode labels the turn as `role: "model"`, and paired missing `toolCallId` values via per-tool FIFO queues so follow-up turns after tool execution no longer send unmatched `tool-call` blocks.
  - Deferred SSE `200 OK` header commitment in `streamCommandCodeNdjsonToCloudCode` until the first output/finish event and handled mid-stream `"error"` events with a proper SSE error frame + chunk terminator, preventing `stream reading error: unexpected EOF` retry loops.

---

## v1.1.5-rc.4

Paragrav `v1.1.5-rc.4` (`versionCode 10`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.3`, `v1.1.4`, and earlier `v1.x` releases.

- **CommandCode `/v1/generate` Config Envelope Fix (Android + Go/Desktop):**
  - Populated the required `config` fields (`workingDir`, `date`, `environment`, `structure`, `isGitRepo`, `currentBranch`, `mainBranch`, `gitStatus`, `recentCommits`) in `GeminiWireTranslator.geminiToCommandCodeRequest` and `GeminiToCommandCodeRequest`, resolving the `HTTP 400 BAD_REQUEST` schema validation error on CommandCode inference requests.

---

## v1.1.5-rc.3

Paragrav `v1.1.5-rc.3` (`versionCode 9`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.2`, `v1.1.4`, and earlier `v1.x` releases.

- **CommandCode API Version Gate Fix (Android + Go/Desktop):**
  - Added the required CommandCode client headers (`User-Agent: cli`, `x-command-code-version: 1.99.0`, `x-cli-environment: production`, `x-cli-surface: desktop`, `x-cli-surface-version: 0.2.8`) to `/v1/generate`, `/v1/whoami`, and `/provider/v1/models?view=client` requests, resolving the `HTTP 403: Your Command Code CLI is out of date` error.

---

## v1.1.5-rc.2

Paragrav `v1.1.5-rc.2` (`versionCode 8`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.5-rc.1`, `v1.1.4`, and earlier `v1.x` releases.

- **CommandCode Account Login & Model Support (Android + Go/Desktop):**
  - Added browser loopback redirect sign-in (`https://commandcode.ai/studio/auth/cli?callback=...&mode=redirect`) with constant-time `state` verification and `/v1/whoami` validation in both `CommandCodeAuthManager.kt` and `go/internal/byok/commandcode.go`.
  - Added automatic import from `~/.commandcode/auth.json` and manual API key entry via the `commandcode` provider preset.
  - Added `commandcode` wire protocol adapter (`Gemini/CloudCode SSE <-> CommandCode /v1/generate NDJSON`) in `GeminiWireTranslator.kt`, `CloudCodeHybridProxy.kt`, and `go/internal/byok/server.go`.
  - Added live model catalog discovery (`/provider/v1/models?view=client`) in `AiModelManager.kt` and `go/pkg/byok/models.go`, plus `agy-byok-proxy commandcode-login [--import|--api-key]` CLI support.
  - Added **CommandCode Account** card in `NativeAccountsSheet.kt` (Sign in with Browser, Import `auth.json`, Disconnect) and `CommandCode` preset in `NativeAiModelsSheet.kt`.

---

## v1.1.5-rc.1

Paragrav `v1.1.5-rc.1` (`versionCode 7`, upstream `language_server` `v2.43.0`) **pre-release**. Upgrades seamlessly in place over `v1.1.4` and earlier `v1.x` releases.

- **Right Side Pane Full-Width Popover Fix (`patches_hybrid.go`, `patches_ux.go`):**
  - Replaced the brittle newline-sensitive `auxPaneComponent` string match in `PatchDesktopPortraitUX` with a whitespace-tolerant regex (`rePortraitAuxPane`) and explicit `__agPortraitAuxPanePatch` marker so Antigravity `v2.43.0` again injects `{runtimeGating:{host:[ej.Web.Desktop]},feature:{location:"responsive",closeSidePanelPopoverOnNavigation:!0}}` into the primary platform config.
  - Restores the full-width (100%) right popover drawer by default on narrow viewports (`< 640px`) instead of falling back to a 50/50 split-pane view.
  - Tightened the `desktop_portrait:aux` verification check to match `__agPortraitAuxPanePatch` directly and prevent false positives from the secondary remote config block.
- **Narrow Viewport Top Bar Cleanup (`web/src/patches/gemini_ui/surfaces.js`):**
  - On viewports `<= 639px`, hides the floating outer-shell left header cluster (sidebar toggle + search icon) while the right side pane drawer is open or being dragged so those icons never overlap the right pane header/search bar.
  - Explicitly centers the right header cluster buttons (`toggle-aux-sidebar`, `toggle-maximize-pane`) with `inline-flex` alignment.

---

## v1.1.4

Paragrav `v1.1.4` (`versionCode 6`, upstream `language_server` `v2.43.0`). Upgrades seamlessly in place over `v1.1.3`, `v1.1.2`, `v1.1.1`, `v1.1.0`, and `v1.0.0`.

- **Upstream Antigravity Core & Web UI `v2.43.0`:**
  - Synced core runtime and web workbench patches to Antigravity `v2.43.0`.
- **WebView Boot & Strict-Mode Crash Fixes (`patches_ux.go`, `patches_hybrid.go`, `patches_core.go`):**
  - Fixed `TypeError: a.getState is not a function` in the v2.43.0 `X8d` context usage indicator hook by safely reading `agentStateProvider` via `useContext(yJ)` with `listen`/`peek` and `BGb` fallback.
  - Fixed `ReferenceError: Y is not defined` in the v2.43.0 `oBd` hybrid quota patch by restoring `var` before `Y=` after the injected `if` block.
  - Fixed hoisted `var h;` declaration loss in the voice microphone `Ibb` patch (`reVoiceGumV239`).
  - Fixed v2.43.0 Hybrid Orchestrator settings context and preference hook mapping (`Ql` / `Ul`).
- **Automated Regression Guardrails (`strict_invariants_test.go`, `ui_smoke_check.mjs`):**
  - Added automated Go invariant checks for `node --check`, dropped `var`/`let`/`const` declarations, and broken comma-separated `var` chains on patched `web/main.js`.
  - Hardened `PatchContextQuotaIndicator` structural regex fallback with a runtime `typeof b.getState === "function"` guard.
  - Updated `ui_smoke_check.mjs` to fail on React ErrorBoundary / fatal runtime error text (`Something went wrong!`, `ReferenceError:`, `TypeError:`, `is not a function`, `is not defined`).
- **Release Asset Cleanup (`.github/workflows/build-and-release.yml`, `desktop/internal/updater/updater.go`):**
  - Discontinued `Paragrav-slim-v*-arm64.apk` releases (existing Slim installs remain compatible for upgrading to Standard).
  - Bundled all 4 `agy-byok-proxy` companion binaries into a single `agy-byok-proxy-v<VERSION>.zip` archive.
  - Renamed the Windows portable archive to `Paragrav-desktop-portable-v<VERSION>-windows-amd64.zip` (desktop auto-updater continues to accept both old and new names).

---

## v1.1.3

Paragrav `v1.1.3` (`versionCode 5`, upstream `language_server` `v2.42.0` / `2.42.0-6194469217894400`). Upgrades seamlessly in place over `v1.1.2`, `v1.1.1`, `v1.1.0`, and `v1.0.0`.

- **Core & Web Bundle Button in Settings → General → Updates (`web/src/patches/app_updates/inject.js`):**
  - Added a direct **Core & Web Bundle** button inside the Android inline **In-App Updates** card so the native `NativeUpdatesSheet` (containing the Core & Web Bundle updater card) can always be opened even when the APK is already on the latest version.
- **Pre-release Support for Core Bundle Updates (`CoreUpdateManager.kt`):**
  - Connected `CoreUpdateManager` to the shared **Include pre-releases** preference (`paragrav_app_updater / include_prereleases`) so automatic `upstream-watch` pre-releases are surfaced for standalone Core + Web bundle updates when enabled.

---

## v1.1.2

Paragrav `v1.1.2` (`versionCode 4`, upstream `language_server` `v2.42.0` / `2.42.0-6194469217894400`). Upgrades seamlessly in place over `v1.1.1`, `v1.1.0`, and `v1.0.0`.

- **Standalone Android Core + Web Bundle Updater (`CoreUpdateManager.kt`, `CoreInstaller.kt`, `RuntimeManager.kt`, `NativeUpdatesSheet.kt`):**
  - Added a zero-dependency in-app updater for pre-patched `Paragrav-core-v<version>-arm64.tar.gz` bundles published on GitHub Releases with strict HTTPS host allowlisting, ETag caching, resumable HTTP `Range` downloads, SHA-256 verification, `core-manifest.json` checks, and atomic stage-and-swap into `filesDir/runtime` and `filesDir/web`.
  - Added dynamic `--override_ide_version` resolution from the active standalone `core-manifest.json` and preserved newer standalone core/web installs across warm launches.
  - Added a **Core & Web Bundle** card inside the native **Software Update** sheet with live progress, check/download/cancel controls, and restart prompt.
- **Paragrav Slim APK Edition (`app/build.gradle.kts`, `NativeCoreSetupSheet.kt`, `MainActivity.kt`):**
  - Added the `SLIM_APK` build option (`-PslimApk=true` / `AGY_SLIM_APK=1`) producing `Paragrav-slim-v<version>-arm64.apk` without bundled `assets/runtime` or `assets/web`.
  - Added a 1-click **Download Core Bundle** first-launch setup sheet (`NativeCoreSetupSheet`) that downloads, verifies, and installs the core bundle before launching `CoreServerService`.
- **Release CI Packaging & Verification (`.github/workflows/build-and-release.yml`, `CoreUpdateManagerTest.kt`):**
  - Packaged and published `Paragrav-slim-v1.1.2-arm64.apk` and `Paragrav-core-v2.42.0-arm64.tar.gz` alongside `Paragrav-v1.1.2-arm64.apk` with `SHA256SUMS.txt` and SLSA provenance attestations.

---

## v1.1.1

Paragrav `v1.1.1` (`versionCode 3`, upstream `language_server` `v2.42.0` / `2.42.0-6194469217894400`). Upgrades seamlessly in place over `v1.1.0` and `v1.0.0`.

- **Persistent Native Bridge Token & Boot Config Across WebView Reloads (`AndroidBridge.reloadApp`, `UiBridge.reloadApp`, `MainActivity.reloadApp`):**
  - Added token-gated `AndroidBridge.reloadApp(token)` (95th `@JavascriptInterface` method) and wired `reloadWindow` to reload through the native host so `window.__AGY_BRIDGE_TOKEN__` and boot configuration persist across reloads.
  - Updated `AppLoader.buildInjectedHtml` and `AgyWebViewClient.shouldInterceptRequest` to consistently inject bridge credentials on reloaded frames.
- **Google Accounts Reliability & Error Handling:**
  - Fixed saved Google accounts disappearing and `"Unauthorized bridge call"` errors when switching accounts via **Manage Account**.
  - Distinguished bridge-unavailable errors from an empty accounts list and fixed the `"Without Account"` button getting stuck on the login screen.
- **Login Screen Branding:**
  - Updated the login screen heading from `"Welcome to Antigravity App"` to `"Welcome to Paragrav"`.
- **CI Contract Test & Docs Sync:**
  - Updated `AndroidBridgeSecurityTest`, `AndroidBridge` KDoc, and `docs/ARCHITECTURE.md` to cover all 95 `@JavascriptInterface` methods.

---

## v1.1.0

Paragrav `v1.1.0` (`versionCode 2`, upstream `language_server` `v2.42.0` / `2.42.0-6194469217894400`). Upgrades seamlessly in place over `v1.0.0`.

- **1-Click Official Windows Core Downloader (`desktop/internal/core/downloader.go`, `standalone.html`, `workbench/core_http.go`):**
  - Added a built-in 1-click downloader & installer in Paragrav Desktop's Standalone UI to fetch, verify, and extract the official Windows `language_server` core directly from upstream without manual setup.
  - Wired HTTP workbench endpoints and contracts with unit test coverage (`downloader_test.go`, `core_http_test.go`).
- **Release Asset Naming & Desktop Updater Compatibility:**
  - Capitalized published release asset filenames (`Paragrav-v<version>-arm64.apk`, `Paragrav-desktop-v<version>-windows-amd64.zip`) and made the desktop auto-updater's asset matching case-insensitive.
- **CI, Upstream Watch & Release Notes Automation:**
  - Added headless Chromium UI smoke checks (`.github/scripts/ui_smoke_check.mjs`) and an automated pre-release pipeline in `upstream-watch.yml`.
  - Updated `.github/scripts/release_notes.sh` to include the official Antigravity Hub changelog in GitHub Releases.
- **Documentation, Security & Site Sync:**
  - Added `docs/assets/social-preview.png` and aligned `README.md`, `.github/SECURITY.md`, `docs/usage.md`, and the landing site (`site/`) with `v1.1.0` branding, bridge counts, i18n auto-locale wording, native sheets, and CLI previews.

---

## v1.0.0

First standalone Paragrav release `v1.0.0` (`versionCode 1`, upstream `language_server` `v2.42.0` / `2.42.0-6194469217894400`), introducing **Paragrav for Desktop (Windows 11)** alongside **Paragrav for Android**.

- **Paragrav for Desktop — Windows 11 Native Port (`desktop/`, `go/pkg/byok`):**
  - Added the native Windows 11 x64 WebView2 host (`paragrav-desktop.exe`) with unified 38px DWM frameless titlebar (`--native-titlebar` option), Per-Monitor V2 DPI, live Windows Light/Dark/System theme sync, persistent system tray & context menu, single-instance lock, instant frame-0 splash, HWND-owned Windows Explorer pickers, and Action Center / taskbar flash notifications with click-to-focus conversation routing.
  - Added isolated Windows runtime services under `%LOCALAPPDATA%\Paragrav` (owner-only Windows ACLs, zero host profile mutation): `language_server.exe` discovery & PE/NSIS `--install-core` extractor (with WebRTC companion helpers) under Windows Job Objects (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`), automatic **Standalone Mode** (`--no-core`) fallback, `--headless` mode, System & AI Gateway (`:45260`) + opt-in LAN Remote Control Host (`:45263`), CUDA/Vulkan/CPU `llama.cpp` + Ollama Local AI (`:45272`), Catalogue/MCP management, 103-method constant-time token-gated bridge, and Workbench front-door (`:45259`) with 24px status bar, global keyboard shortcuts (`Ctrl+/`), and resizable panels.
  - Exposed shared `go/pkg/byok` facade and hardened Local AI wire handling with context compaction, `maxMessageTokens` floor enforcement, and proto3 JSON Schema type normalization.
- **Upstream `v2.42.0` Sync, Loopback HTTP Core Transport & Native Inline Settings:**
  - Upgraded upstream `language_server` and shared `web/` workbench assets to `v2.42.0` (`30` Paragrav-branded locales) and switched local core transport to loopback `http://127.0.0.1:<port>` (W3C/Chromium Secure Context with per-boot env-only CSRF token, `hubAuthSecret`, and exact loopback `Origin` checks) to match upstream `v2.42.0`'s ephemeral TLS cert model.
  - Embedded **Settings ➔ Catalogue** and **Settings ➔ Remote** natively as inline Settings screens within `v2.42.0`'s sectioned Settings (`Preferences`/`Agent`/`System`), while preserving the Marketplace Catalogue modal, and added side-panel lightbox pinch-zoom (`media_zoom`) with PDF attachment exclusion.
- **On-Device Local AI on Android (`com.paragrav.ai.local.*`, `LiteRtLmJni`, `local_hf.js`):**
  - Renamed the **Local HF** tab to **Local** and added on-device **Google AI Edge LiteRT-LM** support for `.litertlm` / `.litert` models via SHA-256-verified on-demand Maven runtime installation (`LiteRT 2.4.1`, `LiteRT-LM 0.20.1`, GPU accelerator, and Google Tensor / Qualcomm Hexagon / MediaTek NeuroPilot NPU plugins), `LocalAcceleratorDetector` (`NPU -> GPU -> CPU` fallback), managed `$PREFIX/bin/llama-server` (`.gguf`), and zero-copy shared storage scanning/import from `/storage/emulated/0/` (never deleting user files on removal).
- **Paragrav UI, Custom Themes, Wing Emblem & Anti-Flash Compositing:**
  - Shipped Paragrav's Light (`#FBF9F7` / `#FFFFFF` / `#3185FF`), Dark (`#131314` / `#1E1F20` / `#8AB4F8`), and System palettes with custom theme/preset passthrough (`data-agy-custom-theme`), Paragrav 3D-faceted wing emblem iconography, unified 100vw push-drawers with GPU-composited 1D parallax, unified Hybrid Orchestrator bottom-sheet pickers, multi-line model label wrapping, universal `×` search clear buttons (`search-clear.js`), durable sidebar **Group By** persistence, and opaque anti-flash modal shields.
  - Fixed Android screenshot/Recents force-close by deferring `LauncherIconSwitcher` component disable until `onDestroy`/`onTaskRemoved`, fixed Remote Desktop switcher occlusion on portrait screens, and hardened `:browser` CDP vault/paste/file-input guards.
- **Faster Startup, Display/Haptic Controls & Swarm Provisioning:**
  - Parallelized Android Core startup and WebView initialization with prewarmed HTML, streamed `main.js` readiness gate, and 25ms process-alive ready probe.
  - Added **Settings ➔ General ➔ Screen ➔ Keep Screen On** (synced with Voice Mode) and native **Settings ➔ General ➔ Touch & Haptics ➔ Touch Vibration**, defaulted first launch to **System** theme / **12px** / **Desktop Mode**, and fixed permission-prompt startup races and Android 16/17 status bar notifications.
  - Added `nodejs` to `env/seed-packages.txt` with network-recovery retries and an on-demand `runtime/bin/node` bridge for Swarm sidecars, plus `$PREFIX/etc/resolv.conf` DNS fallback in `agy-pkg`.
- **Verification Coverage:** Expanded test coverage across Android host (43 unit test suites), Windows Desktop (14 test suites across 11 packages), native workspace (9 crates), platform CLI/BYOK packages, and web/CSS zero-`:has()` gates.

---

## v2.41.1

App release `v2.41.1` (`versionCode 50`, upstream `language_server` `v2.41.1`). Upgrades seamlessly in place over `v2.38.3+`.

- **Upstream `v2.40.1`–`v2.41.1` Core & Web Workbench Sync:** Upgraded bundled Linux ARM64 `language_server` and web workbench assets, inheriting reduced background disk writes, manual plan & quota refresh in the Model Selector header, unpreviewable binary/Office `Reveal` action alongside native Android `Install .apk` / `Open with App`, and 14 new Marketplace partner exclusions.
- **Overview Built-in Browser Launcher:** Added constant-time token-gated `AndroidBridge.openAgentBrowser(token)` launching `AgentBrowserActivity` from the Overview panel's Browser row.
- **16-Language `chrome.i18n` Localization:** Packaged upstream localization catalogs into `assets/web/i18n/`, enabled `"enable-i18n"` in BYOK/offline mode, and upgraded modular DOM injectors to match localized labels.
- **BYOK-Only Display Names & Hold-and-Drag Reordering:** Formatted BYOK-only model names cleanly across pickers and pills, and replaced `↑`/`↓` profile priority buttons with press-and-hold drag-and-drop reordering.
- **Hybrid Orchestrator Send Fix (Exhausted Native Quota):** Fixed the composer send guard staying disabled when Hybrid Orchestrator used BYOK Planner/Executor while native Google Orchestrator quota was exhausted by injecting the synthetic Hybrid Orchestrator (`M1650`) entry and evaluating effective Planner/Executor pairs.
- **Local `llama-server` Self-Heal & Backup Hardening:** Added `libssl.so.4` linker probing and `pkg` self-healing in `LocalLlmManager`, added `mcp_config.json` and `local_llm_config.json` to `agy-upgrade` secret exclusions and `AppFileProvider.isSensitivePath`, and updated `.github/scripts/release_notes.sh` tag resolution.

---

## v2.40.5

App release `v2.40.5` (`versionCode 49`, upstream `language_server` `v2.40.0`).

- **BYOK Context Window Parsing & Max Context Editor:** Parsed `context_window` / `context_length` / `max_input_tokens` from `/v1/models` and added a validated manual **Max ctx** editor in **Edit Profile**.
- **256k Checkpoint Clamp Bypass (`GOOGLE_EVERGREEN`):** Published BYOK catalog entries with `API_PROVIDER_GOOGLE_EVERGREEN` so `utils.GetCheckpointConfig` uses full effective `maxTokens` instead of the 256k clamp while preserving the 32768 `maxOutputTokens` cap.
- **Pure BYOK Gateway Auth & Unified Model Discovery:** Injected fresh per-boot `X-Agy-Gateway-Token` headers for setup, single/multi OpenAI, and native GenAI branches, keeping missing-token branches fail-closed.
- **OAuth Unified Session Flag & Seamless Resume:** Tracked the `jetski-standalone-oauth-token-unified-session` flag in `OAuthTokenStore` and added `resumeSavedAccountOrBeginAdd` so switching back from **Use BYOK Only** resumes the saved account without a fresh sign-in.

---

## v2.40.4

App release `v2.40.4` (`versionCode 48`, upstream `language_server` `v2.40.0`).

- **OAuth Token Path Unification:** Recognized `v2.40.0+` unified token files (`jetski-standalone-oauth-token-unified` + `-unified-session`) alongside legacy tokens so post-login banners clear reliably and `AppFileProvider` blocks every variant.
- **Gateway CONNECT Pool Starvation Fix:** Scaled `SystemGatewayServer`'s 4..32 worker pool ahead of queueing and moved CONNECT tunnels onto a dedicated `AgyGatewayTunnelPump` pool.
- **BYOK Routing Hardening & `agy-mcp-github` Wrapper:** Normalized `models/` prefixes before `agy-byok::`, added fail-fast HTTP 400 fallback for unconfigured synthetic Orchestrator requests, and shipped `env/overlay/bin/agy-mcp-github` so `npx`-style MCP servers run reliably with minimal env and bundled CA certs.

---

## v2.40.2

App release `v2.40.2` (`versionCode 46`, upstream `language_server` `v2.40.0`).

- **Local LLM (`llama-server`) Tool-Schema Compatibility Fix:** Hardened the BYOK wire translator's schema normalizer to coerce proto int64/number schema constraints (`maxItems`, `minItems`, `maxLength`, `minLength`, `minimum`, `maximum`, etc.) from strings to native JSON numbers and drop non-standard proto keywords (`nullable`, `propertyOrdering`, proto scalar `format` values), fixing HTTP 400 template parser failures on local GGUF models.
- **Local RAM Compatibility Badge Alignment:** Aligned JS `normalizeCompatibility` fallback in `local_hf.js` with native RAM estimation (`round(mb * 1.25) + 512`) for consistent `Tight RAM` / `Too Large` badges.

---

<details>
<summary><strong>Earlier Releases (v2.40.1 – v2.33.0)</strong></summary>

## v2.40.1

App release `v2.40.1` (`versionCode 45`, upstream `language_server` `v2.40.0`).

- **On-Device Local Hugging Face GGUF Gallery & `llama-server` Runner:** Added the local GGUF gallery tab with curated ARM64 repos, live Hugging Face Hub search & quantization picker, resumable `.part` downloads with GGUF magic validation, 1-tap `llama.cpp` installer, and supervised `$PREFIX/bin/llama-server` (`--jinja --cache-reuse 256`, GPU→CPU fallback, 30s idle auto-unload).
- **Proxy, Tool-Calling & `LocalModelLoader` Hardening:** Wired `LocalModelLoader` request guards (`ensureLoaded`/`beginRequest`/`endRequest`), real `/props` context detection, FIFO parallel tool-call ID matching, strict tool-arg validation, optional local prompt/tool compaction, and text-only media stripping.
- **Catalogue Native Filter Sheet:** Replaced the horizontal filter chip bar with a filter icon button, swipe-dismissible **Category** bottom sheet, and removable active-filter pill.

---

## v2.40.0

App release `v2.40.0` (`versionCode 44`, upstream `language_server` `v2.40.0`).

- **Upstream `v2.40.0` Sync:** Updated Linux ARM64 `language_server` and web workbench assets, adapting fail-closed ELF and web patches.
- **Desktop-Style Native Android Agent Notifications:** Added `AgentNotificationManager` (`agent_alerts_channel` / `agent_alerts_silent_channel`, `BigTextStyle`, per-conversation stacking) with tap-to-open conversation routing and persistent monochrome status icon (`ic_stat_antigravity`).
- **Zero-Setup Remote Desktop Android BYOK Bridge:** Added Mode A **Desktop Loopback** (1-tap portable `byok-proxy.mjs` over Remote Control) and Mode B **Direct LAN / Tailscale** (`RemoteByokLanServer` with per-session 64-hex token auth), with guaranteed `SetCloudCodeURL` reset on teardown.
- **Expanded 4-Tab Catalogue & Native MCP Config:** Added the **MCP** tab backed by atomic `0600` `McpConfigManager` (`mcp_config.json` in the core config directory, secret-redacted with `__AGY_KEEP_EXISTING__`), 18 plugins, 48 skills, 29 Android-ARM64-safe MCP servers, 15-category auto-detection, and live ConnectRPC MCP sync.
- **Mobile Terminal Selection/Paste & Media Zoom:** Added native in-place terminal selection with floating Copy/Paste pill + ActionMode `Paste`, restored mobile Model Picker submenus, and suppressed image long-press popups while zooming.

---

## v2.39.0

App release `v2.39.0` (`versionCode 43`, upstream `language_server` `v2.39.0`).

- **Upstream `v2.39.0` Sync & Host Performance:** Updated core and web assets, added monochrome status bar icon, native zero-WebView splash, deterministic `?v=<versionCode>-<hash>` immutable asset caching, RAM-adaptive `GOMEMLIMIT`, lease-based `WakeLockHolder`, and idle WebView timer suspension.
- **Context/Quota Indicator, Cloud Remote Guard & Companion Proxy:** Fixed pre-turn and BYOK Context/Quota indicators (synthesizing fallback `usageMetadata`), guarded BYOK/Hybrid rows on Cloud Remote (`Local / Desktop only`), added encrypted `agy-byok-bundle-v1` export/import (`PBKDF2-SHA256` + `AES-256-GCM`), and shipped the Desktop Companion Hybrid BYOK Proxy.
- **Mobile Terminal, Media Zoom & CSS Safety:** Fixed 2-column terminal resize wrap, added mobile toolbar, touch scroll, `termux-clipboard-{get,set}`, image/Mermaid `media_zoom`, shared streaming-aware `dom-scheduler.js`, and removed `:has()` from hand-written patch CSS (see [WebView floor](docs/ARCHITECTURE.md#22-non-negotiable-security--platform-invariants)).
- **Event-Driven `agy-daemon`:** Replaced 10 Hz busy-polling with Linux `poll(2)` + `inotify` + `pipe2` self-pipe scheduling (`0` idle wakeups).

---

## v2.38.4

App release `v2.38.4` (`versionCode 42`, upstream `language_server` `v2.38.0`).

- **Live Backup Reliability (`create_tar_gz`):** Tolerated GNU `tar` exit code `1` strictly when `gzip` succeeds and stderr contains only benign live-file-change warnings while SQLite WAL/SHM files update, while validating archive integrity fail-closed.
- **Plugin Symlink Restore Compatibility:** Allowed absolute symlinks created by official plugins strictly when their normalized target stays inside the app-private core state directory with zero `..` segments.

---

## v2.38.3

App release `v2.38.3` (`versionCode 41`, upstream `language_server` `v2.38.0`). **Superseded by [`v2.38.4`](#v2384).**

- **Production RSA-4096 Signing Key Rotation:** Replaced the legacy `debug.keystore` with the dedicated RSA-4096 production release keystore ([signing details & certificate SHA-256](.github/SECURITY.md#apk-signing--provenance)); required a one-time clean install from `<= v2.38.2` (back up via `agy-upgrade backup`, clean-install, then `agy-upgrade restore`).
- **Security, Runtime & Supply-Chain Hardening:** Added `0600` per-boot token auth on `/gateway*` and `RemoteRelayServer`, SSRF/CDP restrictions, env-only CSRF token (`ANTIGRAVITY_SERVER_CSRF_TOKEN`), raw AArch64 syscall `liblse_compat.so`, SLSA provenance, v2/v3-only APK signing, and core TLS cert expiry checks.

---

## v2.38.2

App release `v2.38.2` (`versionCode 40`, upstream `language_server` `v2.38.0`).

- **Streaming Proxy Stability:** Separated stream (15m), generate (5m), and metadata (60s) read timeouts, enabled TCP `SO_KEEPALIVE`, added clean RFC 7230 chunked framing with `CommitTrackingOutputStream`, pre-header stale-socket retry, and `ClientDisconnectWatcher`.
- **Android 10 Runtime Unpack Fix (#3):** Switched `CoreInstaller` to atomic staging + `Os.rename` swap with rollback and protected core binaries in `ShellBridgeInstaller`.
- **Swipe & Sidecar UX:** Added Settings menu drawer swipe, `SidecarAuthProxy` swipe-to-close bridge for Swarm/Device Hub iframes, and isolated `:browser` CDP router (`AgentBrowserCdpRouter`).

---

## v2.38.1

App release `v2.38.1` (`versionCode 39`, upstream `language_server` `v2.38.0`).

- **Android 10 (API 29) `SIGSYS` Fix (#2):** Patched `internal/syscall/unix.PidFDOpen` to return `ENOSYS` cleanly under Android 10 seccomp, and fixed Go PIE `.text` base resolution.
- **Loopback DNS Proxy & Plugin CLI Propagation:** Added `LoopbackHttpProxy` (HTTP/CONNECT over Android DNS) and propagated loopback proxy env vars to static plugin CLIs (`plugin_cli`).
- **Consolidated Welcome Screen:** Unified no-account onboarding into a single **Without Account** button.

---

## v2.38.0

App release `v2.38.0` (`versionCode 38`, upstream `language_server` `v2.38.0`).

- **No-Google-Login BYOK Access:** Booted `language_server` in local Enterprise Gateway mode when no Google token is present, with 1-tap switching between **Use BYOK Only** and **Sign in with Google**.
- **Hybrid BYOK Coexistence & Hybrid Orchestrator:** Injected enabled BYOK models onto stable slots `1500..1649` alongside Google models without restarting core, added synchronous effort discovery & persisted profile health failover, and launched **Hybrid Orchestrator** (synthetic slot `1650`) for Google ⇄ BYOK Planner/Executor pairing.
- **Multi-Account Google OAuth & Sidecar Auth:** Added `0600` multi-account vault with seamless token switching and isolated Weekly/5-Hour quotas, plus `SidecarAuthProxy` for local sidecar UIs.
- **Mobile UX:** Added swipe-down sheet dismissal, grouped model pickers, portrait Desktop Mode improvements, and bi-directional Catalogue sync.

---

## v2.37.0

- **Upstream `v2.37.0` Sync & Native Remote Desktop Workspace:** Added dual-WebView **Android ⇄ Desktop** switcher, local WebSocket relay, `$rpc` cloud relay with offline recovery, and OAuth auto-refresh.
- **Multi-Profile BYOK & Failover:** Added multiple saved API profiles with priority ordering, live health/cooldown tracking, and automatic failover.
- **Native Runtime Expansion:** Migrated `agy-upgrade` and expanded `libagy_native.so` JNI acceleration, plus loopback CSP fixes for Swarm/UI plugins.

---

## v2.36.0

- **Upstream `v2.36.0` Sync & Native CLI/JNI Runtime:** Replaced Python/Bash `agy-daemon`, `agy-fix-paths`, and `agy-notify` with native ARMv8.0-A binaries and added `libagy_native.so` JNI acceleration.
- **Remote Desktop QR Scanner & Project Settings:** Added **Settings ➔ Remote** QR pairing, working touch-hold **Project Settings**, and `/storage/emulated/0/` default folder picker.

---

## v2.35.0

- **Upstream `v2.35.0` Sync:** Updated core and web workbench assets, fixed composer `+` vs IME keyboard conflict (#1), cleaned up Appearance Settings, and automated Termux Bionic bootstrap packaging.

---

## v2.34.0

- **Upstream `v2.34.0` Sync:** Updated core/web assets and binary patchers, added persistent notification with clean **Stop** action, and introduced the **Skills & Plugins Catalogue**.

---

## v2.33.0

- **Initial Native Bionic Port:** Ported Linux AArch64 `language_server` directly to Android Bionic via bundled glibc + `liblse_compat.so` (ARMv8.0-A LSE/RDM/FCMA emulation), with `wsTransport=3` multiplexing, PTY web terminal, multi-provider BYOK gateway (Google GenAI API, OpenAI, Anthropic Claude, OpenRouter, Groq, DeepSeek, custom OpenAI-compatible), Voice Mode (`SpeechRecognizer`, Google GenAI Audio / Groq Whisper / OpenAI Whisper, native TTS), Shizuku `rish`, `pkg`, and `agy-daemon`.

</details>
