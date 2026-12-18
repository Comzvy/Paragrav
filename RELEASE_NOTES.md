# Release Notes — Paragrav for Android (Kotlin · Rust · Go)

> **Paragrav Polyglot Edition (`v1.0.0` / `versionCode 1`, upstream `language_server` `v2.41.1`):** Engineered in **Kotlin** (176 main files, 42 dual-runner unit test suites), **Rust** (9 zero-dependency ARMv8.0-A & ELF crates including `#![no_std]` `liblse-compat`, `agy-patcher`, and `agy-core-kit`), and **Go** (7 zero-dependency `module agy` CLI/service binaries producing `dist/paragrav.apk`) with Gemini 2026 UI & custom theme parity, Paragrav 3D-faceted wing emblem iconography, on-device LiteRT-LM NPU/GPU/CPU & GGUF Local AI, dedicated `45257..45272` loopback ports with dynamic free-port fallback, and 1:1 finger-tracking touchscreen gestures. See [Architecture](docs/ARCHITECTURE.md) and [Usage Guide](docs/usage.md).

> Official Paragrav `v1.0.0+` APKs are signed with the RSA-4096 production release key ([Security & Signing](.github/SECURITY.md#apk-signing--provenance)) and published on [GitHub Releases](https://github.com/Comzvy/Paragrav/releases); `v1.0.0+` upgrades seamlessly in place.

## v1.0.0

First standalone Paragrav release `v1.0.0` (`versionCode 1`, upstream `language_server` `v2.41.1` / `2.41.1-6030960702128128`). Because `versionCode` starts at `1` for Paragrav `v1.0.0`, users migrating from an earlier pre-Paragrav build (`versionCode 50`) should back up with `agy-upgrade backup /storage/emulated/0/Documents/paragrav-backup/latest.tar.gz`, uninstall the old build, install `v1.0.0`, and restore.

- **On-Device Local AI — LiteRT-LM NPU/GPU/CPU, GGUF `llama-server` & Zero-Copy Storage Models (`com.paragrav.ai.local.*`, `com.google.ai.edge.litertlm.LiteRtLmJni`, `web/src/patches/ai_models_menu/local_hf.js`):**
  - Renamed the **Local HF** tab to **Local** (preserving internal IDs, bridge methods, and config compatibility) and added full on-device **Google AI Edge LiteRT-LM** support for Hugging Face `.litertlm` / `.litert` models via SHA-256-verified on-demand Maven runtime installation (`LiteRtLmRuntimeStore`: LiteRT `2.4.1`, LiteRT-LM `0.20.1`, GPU accelerator, and Google Tensor / Qualcomm Hexagon / MediaTek NeuroPilot NPU plugins), zero-dependency JNI bindings (`LiteRtLmJni`), engine supervision (`LiteRtLmEngineHost`), and loopback `127.0.0.1` OpenAI-compatible HTTP/SSE serving (`LiteRtLmHttpServer`).
  - Added hardware NPU/TPU detection (`LocalAcceleratorDetector`: Google Tensor TPU, Qualcomm Hexagon, MediaTek APU, Samsung Exynos, Kirin, NNAPI, plus cached `llama-server --list-devices`), persisted backend selection, graceful fallback (`NPU -> GPU -> CPU`), and live hardware status UI.
  - Added zero-copy internal/shared storage model loading & discovery (`registerExternalModelFile`, `importModelFromContentUri`, `scanExternalStorageForModels`, `LocalModelFormat`) for `.litertlm`, `.litert`, and `.gguf` files directly from `/storage/emulated/0/` (never deleting user files in shared storage on removal).
- **Faster Cold & Warm Startup (`CoreServerService`, `CoreReadyProbe`, `CoreRuntimeState`, `AppLoader`, `LocalAssetServer`, `SplashController`, `web/src/patches/startup_ready/*`):**
  - Parallelized Core startup and WebView initialization with prewarmed HTML, a streamed `main.js` readiness gate, and a 25ms process-alive fast TCP ready probe for noticeably faster cold and warm launches.
- **Gemini 2026 UI Redesign, Custom Themes, Paragrav Wing Emblem & Anti-Flash Compositing (`web/src/patches/gemini_ui/*`, `search-clear.js`, `LauncherIconSwitcher`, `Theme*`):**
  - Shipped the modular Gemini 2026 UI/UX bundle with Light (`#FBF9F7` / `#FFFFFF` / `#3185FF`), Dark (`#131314` / `#1E1F20` / `#8AB4F8`), and System parity, full custom theme/preset passthrough (`data-agy-custom-theme`), unified 100vw push-drawers (Conversations, Settings, Right panel) with GPU-composited 1D parallax, rAF-coalesced drag frames, and velocity-aware settle.
  - Updated branding across Android launcher/splash/status icons, web favicons, onboarding, home greeting, navbar, and documentation to the Paragrav 3D-faceted wing emblem (+20–27% enlarged initial-interface sizing).
  - Replaced native Android `<select>` popups with unified Hybrid Orchestrator bottom-sheet pickers, enabled full multi-line label wrapping across Model Selector/Effort/Orchestrator/Quota pickers, added universal `×` clear buttons across all search inputs (`search-clear.js`), and made sidebar **Group By** selection durable across reloads via timestamped `localStorage` + port-independent `127.0.0.1` cookie mirroring.
  - Eliminated 1-frame background UI flashes and search focus/IME glitches across swipe modals, search bars, and Catalogue Filter via permanent GPU compositing and opaque `SolidColorLayer` shields; fixed Android screenshot/Recents force-close by deferring `LauncherIconSwitcher` component disable until `onDestroy`/`onTaskRemoved`.
- **Keep Screen On, Native Touch Vibration, First-Open Defaults & Notification Polish (`KeepScreenOnPrefs`, `TouchHapticsPrefs`, `MainActivity`, `ForegroundNotification`, `patches_core.go`, `patches_ux.go`):**
  - Added **Settings ➔ General ➔ Screen ➔ Keep Screen On** (`FLAG_KEEP_SCREEN_ON`, synced automatically with Voice Mode) and rendered **Settings ➔ General ➔ Touch & Haptics ➔ Touch Vibration** natively in React under Settings -> General (with zero delayed pop-in, wired across WebView and native Kotlin haptics).
  - Set first-open defaults to **System** theme, **12px** font size, and **Desktop Mode**; fixed first-open storage/notification permission force-close by deferring `CoreServerService` startup during permission prompts; restored the clean `<APP_NAME> Running` status bar notification on Android 16/17.
- **Swarm Plugin & Automatic Node.js Provisioning (`env/seed-packages.txt`, `SeedPackageInstaller`, `ShellBridgeInstaller`, `EnvInstallScheduler`, `NetworkMonitorHolder`, `agy-pkg`):**
  - Added `nodejs` to `env/seed-packages.txt` with automatic network-recovery retries (`NetworkMonitorHolder` -> `EnvInstallScheduler.retryPendingSeedsAsync`), fixed binary resolution (`nodejs*` -> `node`, `python` -> `python3`), wired `SystemGatewayServer` proxy env into `pkg`, and added atomic `.pkg-seed.lock` coordination.
  - Materialized an on-demand `runtime/bin/node` bridge (`BRIDGE_FORMAT = 8`) so the Swarm sidecar (`swarm_board`) never fails with missing `node`, added `$PREFIX/etc/resolv.conf` fallback DNS resolution and `unset GODEBUG` bridge hygiene in pure-Go `agy-pkg`, and fixed stuck `bg-black/25` side-panel backdrops after swipe-dismiss (`touch-gestures.js`).
- **Tests & Binary Refresh:** Expanded Kotlin unit test coverage to **42** dual-runner suites (adding `LiteRtLocalAiTest`, `StartupPerfTest`, `KeepScreenOnPrefsTest`, `TouchMotionHelperTest`, `SeedPackageInstallerTest`, and updated `AndroidBridgeSecurityTest`, `LocalLlmTest`, `LocalAssetServerTest`, `ForegroundNotificationTest`, `ThemeParityTest`), expanded Go/Node web patch & `pkgmgr` tests, and rebuilt `env/overlay/bin/agy-pkg` (`GOARM64=v8.0`) and all Rust ARMv8.0-A (`-lse`) binaries / `libagy_native.so` at `1.0.0`.

---

## v2.41.1

App release `v2.41.1` (`versionCode 50`, upstream `language_server` `v2.41.1` / `2.41.1-6030960702128128`). Upgrades seamlessly in place over `v2.38.3+`; users migrating from `<= v2.38.2` should clean-install `v2.41.1` directly.

- **Upstream `v2.40.1` / `v2.41.0` / `v2.41.1` Core & Web Workbench Sync:** Upgraded bundled Linux ARM64 `language_server` (Go `go1.28-20261207-RC00`, CL `1038649476`) and web workbench assets (`main.js`, `compiled_tailwind.css`, `jetbox.css`, `page_agent_bundle.js`, `page_facade_bundle.js`, `prism_bundle.js`, `symbol-icon-theme.json`), inheriting upstream's reduced background disk writes (incremental command-log appends and skipping unchanged DB writes), manual plan & quota refresh button (`OZd`) preserved in the Model Selector header + `forceRefresh: !0` in `window.__agUserStatusRefresh()`, unpreviewable binary/Office file `Reveal` button preserved alongside Android's native `Install .apk` / `Open with App`, and 14 new `v2.40.0`/`v2.41.0` Marketplace partner plugins added to `MARKETPLACE_PLUGIN_EXCLUSIONS`.
- **Overview Panel Built-in Browser Launcher (`AndroidBridge.openAgentBrowser` + `__agOverviewBrowserPatch`):** Added a constant-time token-gated `AndroidBridge.openAgentBrowser(token)` native bridge method (no URL parameter) launching `AgentBrowserActivity`, wired into the `v2.41.0` Overview panel's Browser row when no desktop/remote-stream browser pane is registered.
- **16-Language `chrome.i18n` Localization Support (`web/i18n/*.json`):** Packaged all 16 upstream localization catalogs (`en`, `id`, `ja`, `ko`, `zh-CN`, `zh-TW`, `de`, `es`, `fr`, `it`, `pt-BR`, `ru`, `th`, `tr`, `vi`, `en-XA`) into `assets/web/i18n/` (fingerprinted in `LocalAssetServer`), added `__agI18nCatalogPathPatch` so `./generated/main.js` resolves catalogs cleanly to `/i18n/<locale>.json` instead of `/generated/i18n/`, enabled `"enable-i18n"` by default for BYOK/offline mode, and upgraded all modular DOM injectors (`ai_models_menu`, `google_accounts`, `catalogue`, `plugin_layout`, `taps.js` `chat-composer-attach`) to match localized `chrome.i18n.getMessage` labels.
- **BYOK-Only Model Display Names & Hold-and-Drag Profile Reordering (`ai_models_menu`, `web/patch_main.py`):** Added secret-free `window.__agFormatModelLabel` / central `_agFmtModel` formatting across the Model Picker, Composer pill, Best-of-N pill, and Orchestrator pickers so BYOK-only gateway models show their configured `displayName` (with `[Profile]` tags when `Combine All` has >1 enabled profiles) instead of raw `prof_<id>::` / `local-huggingface::` IDs and never render an empty `"Google Account"` section header; replaced `↑`/`↓` priority buttons in **Profiles** with press-and-hold drag-and-drop reordering (haptics, edge auto-scroll, swipe-dismiss guard, and keyboard `ArrowUp`/`ArrowDown` fallback).
- **Hybrid Orchestrator Text Send Fix (Exhausted Native Orchestrator Quota):** Fixed the composer send button/quota indicator staying disabled when Hybrid Orchestrator was active with BYOK Planner/Executor while the native Google Orchestrator quota was exhausted. `CloudCodeHybridProxy` and both JS BYOK proxy mirrors (`app/src/main/assets/remote/byok-proxy.mjs`, `tools/desktop-byok-proxy/lib/proxy-server.mjs`) now detect exhausted native Orchestrator/Google catalog entries (`quotaInfo.remainingFraction <= 0` with future `resetTime`) and inject the synthetic `gemini-pro-orchestrator-hybrid` (`M1650`) entry, routing synthetic Hybrid fallback to BYOK when a native Orchestrator existed but was exhausted. Web patches (`web/patch_main.py`) now prefer the synthetic Hybrid option when injecting, compute the composer quota icon from the effective Hybrid Planner/Executor pair, and evaluate the `pWd` (`I7a`) send guard against `Jb.plannerConfig` + `vl(XA)` model options so BYOK Planner+Executor pairs bypass exhausted native Orchestrator quota while mixed Google+BYOK pairs honor the active Google model's quota and AI credits.
- **Local HF `llama-server` `libssl.so.4` Runtime Self-Heal:** Added a `--version` runtime linker probe and `pkg` self-healing recovery in `LocalLlmManager` (`CANNOT LINK EXECUTABLE` / missing `libssl.so.4`), plus an automatic `Repair / Update Runtime` banner and Settings runtime repair action in the Local HF tab.
- **Security, Backup & Build Tooling Hardening:** Added `mcp_config.json` and `local_llm_config.json` to `agy-upgrade`'s default secret-exclusion patterns, hardened `agy-upgrade restore` CLI flag parsing and added an app-private storage notice on default `agy-upgrade backup` runs; expanded `AppFileProvider.isSensitivePath` to block `local_llm_config.json`, `<filesDir>/agy-backups`, and `.bash_history`; added on-device `$PREFIX/lib/jvm/*/bin` JDK auto-discovery and fail-closed flag validation to `modules/builder`; and updated `.github/scripts/release_notes.sh` to skip unpublished orphan tags when computing `Full Changelog` links.
- **Runtime Binary Refresh:** Rebuilt `env/overlay/bin/agy-upgrade` at `2.41.1` through the `DT_RUNPATH` scrub wrapper with verified ELF hygiene (`0x4000` PT_LOAD alignment, `BIND_NOW` full RELRO, zero `RPATH`/`RUNPATH`, zero ARMv8.1+ LSE atomics).
- **Tests:** Updated all ELF patch pipeline checksums, re-anchored web patch/VM tests for `v2.41.1`, and added regression coverage for `AndroidBridge.openAgentBrowser`, `__agOverviewBrowserPatch`, `__agI18nCatalogPathPatch`, `OZd` header refresh, `cyd` `revealAction`, Indonesian (`id`) `chrome.i18n` hooks, new Marketplace exclusions, BYOK-only display names & hold-and-drag reorder, mixed-pair `pWd` (`I7a`) quota enforcement, `agy-upgrade` secret exclusions & `restore` arg parsing, `AppFileProvider` denylist additions, and `build_apk.sh` CLI validation.

---

## v2.40.5

App release `v2.40.5` (`versionCode 49`, upstream `language_server` `v2.40.0`). Upgrades seamlessly in place over `v2.38.3+`; users migrating from `<= v2.38.2` should clean-install `v2.40.5` directly.

- **BYOK Context Window Parsing & Manual Max Context Editor:** `AiModelManager` now parses `context_window` / `contextWindow` / `max_context_window` / `context_length` / `max_context_length` / `max_input_tokens` from `/v1/models` for BYOK providers (e.g. an OpenGateway 1M window becomes 960k effective), while keeping the 32768 output cap. Added a manual **Max ctx** input to the Edit Profile modal with positive-integer validation, live meta updates, invalid styling, and dirty tracking. Extended `HybridProxyTest` and web selftest coverage.
- **256k Checkpoint Clamp Bypass (`GOOGLE_EVERGREEN`):** BYOK catalog entries now publish `API_PROVIDER_GOOGLE_EVERGREEN` (with `MODEL_PROVIDER_GOOGLE`) so `liblanguage_server` `utils.GetCheckpointConfig` uses `GetDefaultCheckpointConfigForModel` (`maxTokens - min(maxOutputTokens, 40000)`) instead of the 256k Gemini/Vertex clamp, while preserving Gemini target semantics and the 32768 `maxOutputTokens` cap. Mirrored in the shipped remote `byok-proxy.mjs` and the desktop proxy, with `HybridProxyTest` and desktop proxy coverage.
- **Pure BYOK Gateway Authentication & Unified Model Discovery:** `AiModelManager` reads per-boot `logs/gateway.token` fresh each launch and injects `X-Agy-Gateway-Token` via `AGY_LLM_GATEWAY_HEADERS` for setup, single/multi OpenAI, and native GenAI branches so `language_server` model discovery/inference pass the fail-closed gateway auth. Hybrid mode and missing-token branches stay fail-closed, and stale gateway override env vars are cleared. Added GenAI `/v1beta/models` parity (orchestrator + multi `specId::rawId`), shared orchestrator resolution, and `specId::` prefix routing in the OpenAI/Anthropic/GenAI proxies. Added `GatewayAuthEnvTest` and extended `SystemGatewayServerTest`.
- **OAuth Unified Session Flag & Resume Saved Account from BYOK:** `OAuthTokenStore` now requires and atomically maintains the empty `jetski-standalone-oauth-token-unified-session` companion flag for unified tokens (which `slottedTokenStorage.active()` checks before loading), treats a unified token as active only when that flag exists (falling back to the legacy token), and clears all variants on account add/BYOK/remove. Entering local No-Login BYOK mode remembers the active account, and switching back to Google via **Sign in with Google** resumes the saved active/previous account directly via `AndroidBridge.resumeOrAddGoogleAccount` / `GoogleAccountManager.resumeSavedAccountOrBeginAdd` without forcing a fresh login. Extended `GoogleAccountPoolTest` and synced docs.
- **Runtime Binary Refresh:** Rebuilt `env/overlay/bin/agy-upgrade` at `2.40.5` through the DT_RUNPATH scrub wrapper with verified ELF hygiene (0x4000 PT_LOAD alignment, `BIND_NOW` full RELRO, no RPATH/RUNPATH, zero ARMv8.1+ LSE atomics).
- **Tests:** Added `GatewayAuthEnvTest` and extended `SystemGatewayServerTest`, `HybridProxyTest`, `GoogleAccountPoolTest`, `web/tests/selftest.sh`, and `tools/desktop-byok-proxy/test.mjs`.

---

## v2.40.4

App release `v2.40.4` (`versionCode 48`, upstream `language_server` `v2.40.0`). Upgrades seamlessly in place over `v2.38.3+`; users migrating from `<= v2.38.2` should clean-install `v2.40.4` directly.

- **OAuth Token Path Unification (banner never cleared after sign-in):** `OAuthConstants` / `OAuthTokenStore` now recognize the v2.40.0+ unified token (`jetski-standalone-oauth-token-unified`) plus its `-unified-session` companion, preferring unified over the legacy `jetski-standalone-oauth-token` and falling back to whichever file exists, so `hasToken()` sees the token core actually wrote and `pendingAddAccount` is cleared. `GoogleAccountManager` mirrors the write and deletes every variant on add-account/BYOK/remove, and the `AppFileProvider` denylist now also blocks the unified token and session files.
- **Gateway CONNECT Pool Starvation Fix (`oauth2.googleapis.com` context deadline exceeded):** `SystemGatewayServer` scales its 4..32 worker pool before queueing (`ScalingQueue`), and CONNECT tunnels run on a dedicated bounded `AgyGatewayTunnelPump` pool instead of pinning request workers indefinitely.
- **BYOK Routing & Orchestrator Hardening:** `normalizeByokModelKey` strips `models/` and resource-path prefixes before `agy-byok::` so prefixed model ids route to BYOK instead of leaking upstream, and a synthetic Orchestrator with no cached fallback now resolves the first usable BYOK profile or fails fast with HTTP 400 instead of surfacing an upstream 404. Applied to both `CloudCodeHybridProxy` and the Node `byok-proxy`.
- **`agy-mcp-github` Launcher for `npx`-Based MCP Servers:** MCP clients spawn servers with a minimal environment (no `LD_LIBRARY_PATH`, `PATH` possibly only `/system/bin`), so catalogue entries using `npx` failed with *npx is not installed or not on PATH* and bare `node` shebangs died on `libz.so.1`. The new `env/overlay/bin/agy-mcp-github` wrapper derives `PREFIX` from its own path, exports `PATH`/`LD_LIBRARY_PATH`/`TMPDIR`, points Node at the bundled CA bundle (fixes *unable to get local issuer certificate*), and execs `node` on the server entrypoint directly — verified end-to-end against `api.github.com`.
- **Runtime Binary Refresh:** Rebuilt the prebuilt ARM64 `agy-daemon` (per-task `AGY_TASK_TIMEOUT_SECS` watchdog) and `agy-upgrade` (`--include-secrets` opt-in for credential backups) so the committed overlay binaries match `rust/` HEAD.
- **Tests:** Added coverage for concurrent CONNECT tunnels through a real socket (`LoopbackHttpProxyTest`), unified/legacy token store resolution (`GoogleAccountPoolTest`), model-key normalization and orchestrator fallback (`HybridProxyTest`), and the `AppFileProvider` denylist.

---

## v2.40.2

App release `v2.40.2` (`versionCode 46`, upstream `language_server` `v2.40.0`). Upgrades seamlessly in place over `v2.38.3+`; users migrating from `<= v2.38.2` should clean-install `v2.40.2` directly.

- **Local LLM (`llama-server`) Tool-Schema Compatibility Fix:** Hardened `GeminiWireTranslator.normalizeSchemaTypes` to coerce Gemini proto int64/number schema constraints (`maxItems`, `minItems`, `maxLength`, `minLength`, `maxProperties`, `minProperties`, `minimum`, `maximum`, `exclusiveMinimum`, `exclusiveMaximum`, `multipleOf`) from strings to native JSON numbers, drop non-standard proto keywords (`nullable`, `propertyOrdering`, proto scalar `format` values) while preserving standard formats (e.g. `date-time`) and property names under `properties`/`$defs`/`definitions`, fixing HTTP 400 `maxItems must be a non-negative integer` template parser failures on local GGUF models (e.g. Qwen3 1.7B).
- **Local HF RAM Compatibility Badge Alignment:** Aligned the JavaScript `normalizeCompatibility` fallback in `web/src/patches/ai_models_menu/local_hf.js` with native Java RAM estimation (`round(mb * 1.25) + 512`, `too_large > 78%`, `tight > 58% or > available`) so downloaded local models display consistent `Tight RAM` / `Too Large` badges across both Downloaded and Gallery lists.
- **Regression Tests:** Added schema-coercion coverage in `GeminiWireTranslatorTest` and RAM-badge alignment assertions in `web/tests/test_local_hf_ui.sh`.

---

<details>
<summary><strong>Earlier Releases (v2.40.1 – v2.33.0)</strong></summary>

## v2.40.1

App release `v2.40.1` (`versionCode 45`, upstream `language_server` `v2.40.0`). Upgrades seamlessly in place over `v2.38.3+`; users migrating from `<= v2.38.2` should clean-install `v2.40.1` directly.

- **On-Device Local Hugging Face GGUF Gallery & `llama-server` Runner:** Added a **Local HF** tab inside **AI Models & API Keys** featuring a curated 7-repo ARM64 GGUF catalog + live Hugging Face Hub search & quantization picker, resumable `.part` downloads with GGUF magic validation and redacted `HF_TOKEN` support, a 1-tap `llama.cpp` installer with live install logs, and an out-of-process `$PREFIX/bin/llama-server` supervisor (`--jinja --cache-reuse 256`, GPU→CPU fallback, non-blocking async startup, and 30s idle auto-unload).
- **Proxy, Tool-Calling, Multimodal & `LocalModelLoader` Hardening:** Wired `LocalModelLoader` (`ensureLoaded`/`beginRequest`/`endRequest`) request guards between `CloudCodeHybridProxy` and `CoreServerService`, added real `/props` context-window detection, FIFO parallel tool-call ID matching, strict `JSONTokener` malformed tool-arg skipping, `toolConfig`/`responseSchema` forwarding, `sanitizeOpenAiMessages`, optional local prompt/tool compaction, text-only media stripping (`stripUnsupportedMediaForTextOnlyModel`), and `Local` badge/profile normalization preservation.
- **Catalogue Native Filter Button & Category Bottom Sheet:** Replaced the crowded horizontal filter chip bar in the 4-tab Catalogue with a native-style filter icon button, a swipe-dismissible **Category** bottom sheet (`Installed`, `Plugins`, `Skills`, `MCP`), and a removable active-filter pill.
- **Test & CI Hardening:** Expanded the automated Java test suite floor to 32 suites (adding `LocalLlmTest` plus expanded `GeminiWireTranslatorTest` and `HybridProxyTest` coverage) and added `test_local_hf_ui.sh` + updated `test_catalogue.sh` in the web selftest suite.

<details>
<summary>Full v2.40.1 changelog</summary>

#### On-Device Local Hugging Face GGUF Runtime & UI
- **Native Local LLM Engine (`com.paragrav.ai.local.*`, `AiProfileStore`, `AndroidBridge`, `CoreServerService`):**
  - Added `HuggingFaceCatalog` (curated 7-repo ARM64 GGUF catalog + live HF Hub search and per-repo GGUF quantization inspection over a strict HTTPS Hugging Face / CDN manual redirect allowlist that strips `Authorization` on cross-host redirects).
  - Added `LocalModelStore` (atomic `0600` config persistence with `hfToken` redaction via `hasHfToken` and zero raw token leaks in logs/errors, resumable HTTP `Range` `.part` downloads with GGUF magic header verification, disk-space checks, and slug deduplication).
  - Added `LocalLlmManager` (out-of-process `$PREFIX/bin/llama-server` supervisor with non-blocking `startServerAsync` + sync `startServer`, `--jinja --cache-reuse 256`, GPU→CPU fallback, `/health` and bounded `/props` probing, 30s idle auto-unload with in-flight request guards, and clean `stopServer()` teardown in `CoreServerService.cleanupCoreResources()`).
  - Auto-synced managed BYOK profile `local-huggingface` (`managedLocalLlm`, `compactLocalPrompt`, `maxLocalTools` preserved across `AiProfileStore.normalizeProfileJson`), exposing token-gated `AndroidBridge` methods for catalog/search, install, download/cancel, server start/stop/logs, and config management.
- **Local HF Gallery Tab (`web/src/patches/ai_models_menu/local_hf.js`, `modal.js`, `styles.js`):** Added the swipe-dismissed **Local HF** tab to **AI Models & API Keys** with device RAM/storage summary, live `llama.cpp` installer logs, non-blocking async server controls and status/log drawer, active download progress/cancel with slug deduplication, curated + live HF Hub search with expandable quantization rows, and local engine settings (context size, GPU layers, threads, compact prompt, max tools, and redacted `HF_TOKEN`).

#### Proxy, Translator, Multimodal & `LocalModelLoader` Hardening
- **Local Server Request Guards & Error Hardening (`CloudCodeHybridProxy`, `AiModelManager`, `CoreServerService`):** Wired `CloudCodeHybridProxy.setLocalModelLoader(...)` in `CoreServerService.onCreate()` so local GGUF requests automatically invoke `ensureLoaded`/`beginRequest`/`endRequest` without premature idle-unload, hardened structured JSON error responses, synced real `maxTokens` from `/props`, advertised text-only `supportsImages`/`supportedMimeTypes`, and rendered the `Local` badge for managed local models.
- **Wire Translation & Tool-Calling Fixes (`GeminiWireTranslator`):** Added FIFO parallel tool-call ID matching, strict `JSONTokener` validation skipping malformed tool arguments, `toolConfig` & `responseSchema` forwarding, `sanitizeOpenAiMessages`, optional `compactOpenAiRequestForLocal`, and `stripUnsupportedMediaForTextOnlyModel` to prevent text-only local models from failing on image/media parts.

#### Catalogue Native Filter Bottom Sheet
- **Filter Sheet UX (`web/src/patches/catalogue/modal.js`, `public-api.js`, `styles.js`, `mobile-ux.js`):** Replaced the horizontal category chip strip with a native-style filter icon button (with active-selection dot/count), a swipe-dismissible **Category** bottom sheet (with hardware Back dismissal) spanning all 4 Catalogue tabs, and a removable active-filter pill.

#### Tests, Versioning & Build Hygiene
- **Automated Coverage & Release Metadata:** Added `LocalLlmTest` and `web/tests/test_local_hf_ui.sh`, expanded `GeminiWireTranslatorTest`, `HybridProxyTest`, and `web/tests/test_catalogue.sh`, bumped the CI/local Java suite floor to 32 suites, bumped `config/app.env` (`APP_VERSION_NAME=2.40.1`, `APP_VERSION_CODE=45`, `CORE_VERSION=2.40.0`) and `rust/agy-upgrade` (`2.40.1`), and rebuilt prebuilt ARM64 Rust binaries with verified ELF hygiene.

</details>

---

## v2.40.0

App release `v2.40.0` (`versionCode 44`, upstream `language_server` `v2.40.0`). Upgrades seamlessly in place over `v2.38.3+`; users migrating from `<= v2.38.2` should clean-install `v2.40.0` directly.

- **Upstream Antigravity v2.40.0 Sync:** Synced Linux ARM64 `language_server` (`235,492,352` bytes, Go `go1.28-20261207-RC00`, build `2.40.0-5902526466359296`) and updated web workbench assets (`main.js`, `compiled_tailwind.css`, `diff_worker.js`, `workers/shiki_worker.js`); disassembly-verified all 11 fail-closed ELF patches (adapting `enterprise_auth.py` and `nosandbox.py` for v2.40.0 register/prologue shifts) and re-anchored all 24 fail-closed web patches.
- **Desktop-Style Native Android Agent Notifications:** Added `AgentNotificationManager` and the `agent_notifications/` web bridge so finished and action-required agent events deliver native Android notifications (`agent_alerts_channel` / `agent_alerts_silent_channel`, `BigTextStyle`, per-conversation stacking) that jump straight to the target conversation when tapped.
- **Zero-Setup Remote Desktop Android BYOK Bridge:** Added a dual-mode Android BYOK bridge directly inside the Remote Desktop Model Picker — 1-tap **Desktop Loopback** (pushes zero-dependency `byok-proxy.mjs` over Remote Control on any network/5G) and zero-file **Direct LAN / Tailscale** (`RemoteByokLanServer` with per-session 64-hex token auth and `strictOAuthPassthrough`), plus live `UserStatus` refresh and guaranteed `SetCloudCodeURL` reset on teardown.
- **Expanded 4-Tab Skills, Plugins & MCP Catalogue:** Added an **MCP** tab backed by atomic `0600` `McpConfigManager` (`~/.gemini/config/mcp_config.json`, secret-redacted with `__AGY_KEEP_EXISTING__` preservation), expanded the catalog to **18 live-verified non-Marketplace plugins**, **48 curated skills**, and **29 Android-ARM64-safe MCP servers**, added 15-category automatic detection + dynamic filter chips, and wired live `Installed` / ConnectRPC MCP sync.
- **Mobile Terminal Selection/Paste, Model Picker Submenus, Media Zoom & Status Bar Icon:** Fixed Closure-minified xterm.js buffer extraction and added native in-place Android selection with floating Copy/Paste pill + native WebView ActionMode `Paste`; restored mobile Model Picker effort & Orchestrator submenus; suppressed image long-press popups while zooming (`media_zoom`); and kept the monochrome Core running status bar icon (`ic_stat_antigravity`) reliably visible via muted `IMPORTANCE_DEFAULT` `core_status_channel`.

<details>
<summary>Full v2.40.0 changelog</summary>

#### Core Runtime & Web Sync
- **Upstream Antigravity v2.40.0 (Linux ARM64):** Synced the native Linux AArch64 `language_server` (`235,492,352` bytes, Go `go1.28-20261207-RC00`, CL `1042482837`, build `2.40.0-5902526466359296`, pristine SHA-256 `e8d412173eb72233a753079c8967026b17f7e555eb9cb4281db0a1ede785fa83`) and synced the 4 changed upstream web workbench assets (`main.js`, `compiled_tailwind.css`, `diff_worker.js`, `workers/shiki_worker.js`). Embedded loopback TLS certificate (`app/src/main/res/raw/agy_core_cert.pem`, `notAfter: 2027-03-26`) verified byte-identical.
- **Fail-Closed ELF & Web Patchers:** Disassembly-verified all 11 binary patch modules (`modules/patches/groups/`, `allow_missing=False`), adding v2.40.0 patterns for `enterprise_auth.py` (`PersonalAuthValidator.Validate` `x3`/`w4` register allocation) and `nosandbox.py` (`exebox.newBox` post-`validateConfigFiles` jump to `exebox.(*Box).init`), updated `modules/core`, `modules/runner`, `config/app.env`, `rust/agy-upgrade`, and CI metadata to `v2.40.0` (`versionCode 44`), and re-anchored all 24 fail-closed `web/patch_main.py` patches.

#### Agent Notifications & Android Host Reliability
- **Desktop-Style Agent Notifications (`AgentNotificationManager`, `AndroidBridge`, `MainActivity`, `agent_notifications/`):** Added dedicated channels `agent_alerts_channel` (`IMPORTANCE_HIGH`, audible/vibrate/badge) and `agent_alerts_silent_channel` (`IMPORTANCE_DEFAULT`, muted) with `Notification.BigTextStyle`, deterministic per-conversation FNV-1a notification IDs (`300000..399999`, `agy_agent:<tag>`), API 33+ `POST_NOTIFICATIONS` permission checks, `FLAG_IMMUTABLE` `PendingIntent` routing into `MainActivity` to open the finished `cascadeId`, and `__agAgentNotificationsPatch` wiring `WebNotificationService` host focus gating, sound/notification settings toggle enablement, and conversation cleanup.
- **Persistent Monochrome Status Bar Icon (`ForegroundNotification`, `CoreServerService`):** Switched `CoreServerService`'s ongoing notification channel to muted `IMPORTANCE_DEFAULT` `core_status_channel` (migrating off legacy `core_channel`) so Android reliably keeps the monochrome `ic_stat_antigravity` status bar icon visible while the core service is active.

#### Remote Desktop Zero-Setup Android BYOK Bridge
- **Dual-Mode Android BYOK Bridge (`RemoteByokCoordinator`, `RemoteByokLanServer`, `assets/remote/byok-proxy.mjs`, `remote_desktop/`):**
  - **Mode A (`loopback`, 5G / any network):** 1-tap automatic push of self-contained zero-dependency Node.js (`>= 18`) `byok-proxy.mjs` (`127.0.0.1:45169`, live-reloading `0600`/Windows-`icacls` `config.json`, `SIGHUP`-safe, `/health` status) over live Remote Control + runtime `SetCloudCodeURL`.
  - **Mode B (`lan`, zero Desktop files):** Isolated ephemeral `0.0.0.0:0` `RemoteByokLanServer` gated by a per-session 64-hex constant-time (`MessageDigest.isEqual`) path token (`/cloudcode/<token>/...`), rejecting browser `Origin`/`Sec-Fetch-Site` (`403`) and mutating CORS-safelisted content-types (`415`), preferring Tailscale/CGNAT (`100.64.0.0/10`) and Wi-Fi/Hotspot RFC1918 while excluding cellular interfaces, and delegating to `CloudCodeHybridProxy` with `strictOAuthPassthrough = true`.
  - **Hardening & UI:** Hardened Windows `icacls`/ConPTY setup, `sessionGen` race protection, ConnectRPC stream error handling, Boq Relay rejection detection, opt-in `autoSync`, guaranteed reset back to `https://daily-cloudcode-pa.googleapis.com` on disable/disconnect/destroy, and Remote Desktop Model Picker Android API Keys UI + live `UserStatus` refresh hook.

#### Expanded Skills, Plugins & MCP Catalogue
- **Native MCP Config & Auto-Category Engine (`McpConfigManager`, `CatalogueManager`):** Added thread-safe atomic `0600` management of `~/.gemini/config/mcp_config.json` with strict `id`/`command`/`args`/`serverUrl`/`headers` validation, secret redaction across env/headers/inline args/URIs/query params, `__AGY_KEEP_EXISTING__` secret & unknown-field preservation, legacy `url` key cleanup on updates, multiline YAML `SKILL.md` frontmatter parsing, and deterministic 15-category auto-detection (`detectCategory`).
- **4-Tab Catalogue & Live Sync (`web/src/patches/catalogue/`):** Expanded the swipe-dismissed Catalogue to 4 tabs (**Installed**, **Plugins**, **Skills**, **MCP**) with **18 live-verified non-Marketplace GitHub plugins** (deduplicated against official Google Agent Marketplace while syncing installed Marketplace plugins once in both `Installed` and `Plugins`), **48 curated skills**, **29 Android-ARM64-safe remote & `npx` MCP servers**, dynamic non-empty typed filter chips, secret-safe MCP reconfigure, and live `GetMcpServerStates`/`RefreshMcpServers`/`ToggleMcpServer` ConnectRPC sync.

#### Mobile Terminal, Model Picker & Media Zoom
- **Native Terminal Selection & ActionMode Paste (`AgyWebView`, `TerminalActionMode`, `terminal_mobile/`):** Fixed empty Closure-minified xterm.js buffer extraction, added native in-place Android selection overlay with soft-wrap copy and hardened floating Copy/Paste pill, and added `AgyWebView` + `TerminalActionMode` exposing localized native `Paste` immediately after `Copy` during terminal selection (using metadata-only clipboard checks to avoid Android 12+ read toasts, finishing ActionMode before queuing paste JS).
- **Mobile Model Picker Submenus & Media Zoom (`touch_model_menu/`, `media_zoom/`):** Restored mobile Model Picker effort & Orchestrator bottom-sheet drill-down taps alongside a non-blocking Base UI touch fallback for desktop menus, and suppressed image context menus & touch long-press popups while pinch-zooming or panning in `media_zoom`.

</details>

---

## v2.39.0

App release `v2.39.0` (`versionCode 43`, upstream `language_server` `v2.39.0`). Upgrades seamlessly in place over `v2.38.3+`; users migrating from `<= v2.38.2` should clean-install `v2.39.0` directly.

- **Upstream Antigravity v2.39.0 Sync:** Synced Linux ARM64 `language_server` (`230,577,128` bytes, Go `go1.28-20261102-RC01`, build `2.39.0-6460267027103744`) and updated web workbench assets (`main.js`, `compiled_tailwind.css`, `audio_processor.js` multi-channel downmix); verified all 11 fail-closed ELF patches and re-anchored all 23 web patches (including migrating Google account quota lookup to `cloudCodeService.retrieveUserQuotaSummary`).
- **Android Host Performance, Battery & Polish:** Added a monochrome SystemUI status bar icon (`ic_stat_antigravity`), native zero-WebView splash (`SplashController` + `NativeSplashDotsView`), deterministic `?v=<versionCode>-<hash>` asset URL versioning with `Cache-Control: immutable`/`ETag` and loopback-scoped CORS headers, RAM-adaptive `GOMEMLIMIT`, lease-based `WakeLockHolder` + idle WebView timer suspension, and dynamic `RuntimeConfig.CORE_VERSION` user-agent fallback in `RemoteRelayClient`.
- **Context/Quota Indicator, Cloud Remote Guard & Desktop Companion BYOK Proxy:** Fixed the Context & Quota indicator across pre-turn/new conversations and BYOK streams (with fallback `usageMetadata` synthesis), added Cloud Remote BYOK/Hybrid Orchestrator guards (`Local / Desktop only` badge + auto-fallback), added encrypted `agy-byok-bundle-v1` export/import (`PBKDF2-SHA256` + `AES-256-GCM`), and shipped the zero-dependency Node.js **Desktop Companion Hybrid BYOK Proxy** (`tools/desktop-byok-proxy/`).
- **Mobile Terminal, Image/Mermaid Zoom & Web Performance:** Fixed 2-column terminal resize wrap and added a mobile toolbar, touch scroll, and `termux-clipboard-{get,set}` copy integration; added touch & desktop zoom/pan + lightbox for images and Mermaid diagrams (`media_zoom`); consolidated 5 patch `MutationObserver`s into a shared streaming-aware scheduler (`dom-scheduler.js`); and fixed Plugin/Customizations mobile layout wrapping, removing `:has()` from the hand-written patch CSS (upstream `compiled_tailwind.css` still ships unguarded `:has()` selectors, so the shipped bundle as a whole still requires a modern WebView — see [WebView floor](docs/ARCHITECTURE.md#22-non-negotiable-security--platform-invariants)).
- **Event-Driven `agy-daemon`:** Replaced the 10 Hz busy-polling loop with a zero-dependency Linux `poll(2)` + `inotify` + `pipe2` self-pipe scheduler (`0` idle wakeups, `<10 ms` stop/reload latency, exact cron/interval deadline wakeup).

<details>
<summary>Full v2.39.0 changelog</summary>

#### Core Runtime & Web Sync
- **Upstream Antigravity v2.39.0 (Linux ARM64):** Synced the native Linux AArch64 `language_server` (`230,577,128` bytes, Go `go1.28-20261102-RC01`, build `2.39.0-6460267027103744`, pristine SHA-256 `12752824b47ad5ea9eb6e02b02b340805a0f8da017d500bd67e7fc591b58d527`) and synced the updated upstream web assets (`main.js`, `compiled_tailwind.css`, `audio_processor.js`). Embedded loopback TLS certificate (`app/src/main/res/raw/agy_core_cert.pem`, `notAfter: 2027-03-26`) verified byte-identical.
- **Fail-Closed ELF & Web Patchers:** Disassembly-verified all 11 binary patch modules (`modules/patches/groups/`, `allow_missing=False`, including `exebox.newBox` and `isSandboxEnabled`), updated `modules/core`, `modules/runner`, `config/app.env`, `rust/agy-upgrade`, and CI metadata to `v2.39.0` (`versionCode 43`), and re-anchored all 23 fail-closed `web/patch_main.py` patches (adapting Google account quota fetching from removed `lsClient.retrieveUserQuotaSummary` to `cloudCodeService.retrieveUserQuotaSummary(bool)`).

#### Android Host, Performance & Rust Daemon
- **Startup, Caching & Status Bar (`AppHtmlInjector`, `LocalAssetServer`, `SplashController`, `ActivityPainter`):** Added monochrome status bar icon (`ic_stat_antigravity`) with light/dark system bar polarity sync, replaced splash HTML with native `SplashController` + `NativeSplashDotsView`, and added deterministic `?v=<versionCode>-<hash>` URL versioning serving static `.js`/`.css`/font/image assets via `shouldInterceptRequest` with `Cache-Control: public, max-age=31536000, immutable`, `ETag`, and loopback-scoped `Access-Control-Allow-Origin` headers (while keeping HTML and dynamic paths `no-cache, no-store`; note that intercepted `WebResourceResponse` streams bypass Chromium's `net::HttpCache`/V8 disk bytecode store).
- **Memory, WakeLock & Gateway Tuning (`CoreEnvironment`, `WakeLockHolder`, `WebViewLifecycle`, `SystemGatewayServer`, `RemoteRelayClient`):** Added RAM-adaptive `GOMEMLIMIT` (`768MiB`–`2048MiB` via `ActivityManager` + `/proc/meminfo` fallback), converted `WakeLockHolder` to bounded lease-based acquisition (`acquireLease`/`pulseLease`/`releaseLease`, releasing when idle in background), added idle background WebView timer suspension and adaptive `FLAG_KEEP_SCREEN_ON`, standardized single-buffered client sockets on `SystemGatewayServer`/`LoopbackHttpProxy`, and switched `RemoteRelayClient`'s fallback `User-Agent` to `"antigravity/" + RuntimeConfig.CORE_VERSION`.
- **Event-Driven `agy-daemon` (`rust/agy-daemon`):** Replaced the 10 Hz busy-polling loop with Linux `poll(2)` + `inotify` + `pipe2` self-pipe scheduling (`src/watcher.rs`) sleeping indefinitely when idle or until exact cron/interval deadlines (`cron::next_match_unix_secs`, including immediate wakeup if cron crosses into a matching minute before deadline calculation).

#### BYOK, Context/Quota & Desktop Companion Proxy
- **Context & Quota Indicator + Cloud Remote BYOK Guard (`context_indicator`, `ai_models_menu`, `CloudCodeHybridProxy`, `GeminiWireTranslator`):** Fixed the Context & Quota indicator across new/pre-turn conversations, narrow Desktop Mode portrait popovers, and BYOK streams (synthesizing fallback `usageMetadata` when OpenAI/Anthropic upstreams omit usage); disabled BYOK (`M1500..M1649`) and synthetic Hybrid Orchestrator rows with a `Local / Desktop only` badge + auto-fallback on Cloud Remote (`remote-agent`) while keeping Local and Paired Remote Desktop enabled; kept the hand-written patch CSS free of `:has()` and made `projectManagementService` null-safe.
- **Encrypted BYOK Bundles & Desktop Companion Proxy (`tools/desktop-byok-proxy/`):** Added passphrase-encrypted `agy-byok-bundle-v1` (`PBKDF2-SHA256` 200k + `AES-256-GCM`) export/import in **AI Models & API Keys**, paired with a zero-dependency Node.js (`>= 18`) Desktop Companion Hybrid BYOK Proxy (`cli.mjs`, `start-desktop.sh`, `start-desktop.ps1`) so Antigravity Desktop and Paired Remote Desktop can run Android BYOK profiles alongside Google OAuth without binary patching.

#### Mobile Terminal, Media Zoom & Web UI
- **Mobile Terminal Ergonomics (`terminal_mobile`, `AndroidBridge`, `termux-clipboard-{get,set}`):** Prevented 2-column FitAddon resize wrap (switching the viewport wrapper to margin spacing), added a mobile shortcut toolbar, touch scroll momentum, easy copy controls, and `$PREFIX/bin/termux-clipboard-{get,set}` bridged to Android clipboard.
- **Image & Mermaid Zoom/Pan (`media_zoom`):** Added effortless pinch-to-zoom, wheel zoom, drag pan, double-tap reset, and fullscreen lightbox for chat/viewer images and Mermaid diagrams without conflicting with upstream wheel/mousedown transforms.
- **Shared DOM Scheduler & Plugin Mobile Layout (`dom-scheduler.js`, `plugin_layout`):** Consolidated 5 independent patch `MutationObserver`s (`ai_models_menu`, `catalogue`, `google_accounts`, `remote_desktop`, `touch_model_menu`) into one shared streaming-aware scheduler (including waking `remote_desktop` when `conversation-list-sidebar` mounts alone), and fixed Plugin & Customizations mobile layout wrapping and catalogue copy.

</details>

---

## v2.38.4

App release `v2.38.4` (`versionCode 42`, upstream `language_server` `v2.38.0`). Upgrades seamlessly in place over `v2.38.3`; users migrating from `<= v2.38.2` should clean-install `v2.38.4+` directly.

- **Live `~/.gemini` Backup Reliability (`create_tar_gz`):** Tolerates GNU `tar` exit code `1` strictly when `gzip` succeeds and every non-empty `tar` stderr line is a benign live-file-change warning (`file changed as we read it`, `File removed before we read it`, `file shrank by` — normal while `language_server` writes SQLite WAL/SHM files inside `~/.gemini`), verifying archive integrity via `validate_tar_gz_for_home()` while staying fail-closed on real I/O or permission errors.
- **Plugin Symlink Restore Compatibility (`validate_symlink_target_with_root`):** Allows absolute symlinks inside `.gemini/` created by official plugins (such as `gdrive`) strictly when their normalized target stays inside `<home>/.gemini/` with zero `..` segments, while continuing to reject targets outside `<home>/.gemini/` (`/etc`, `<home>/usr`, `shared_prefs`, etc.).

---

## v2.38.3

App release `v2.38.3` (`versionCode 41`, upstream `language_server` `v2.38.0`). **Superseded by [`v2.38.4`](#v2384)** — users migrating from `<= v2.38.2` should clean-install `v2.38.4+` directly.

- **Production RSA-4096 Signing Key Rotation:** Replaced the legacy `debug.keystore` with a dedicated RSA-4096 production release keystore ([signing details & certificate SHA-256](.github/SECURITY.md#apk-signing--provenance)); requires a one-time clean install from `<= v2.38.2`, after which `v2.38.3+` upgrades in place.
- **Loopback, Bridge & WebView Security Hardening:** Added `0600` per-boot token auth on `/gateway*` and `RemoteRelayServer`, SSRF/CDP restrictions, env-based core CSRF token (`ANTIGRAVITY_SERVER_CSRF_TOKEN`), origin/path-isolated WebView & `AndroidBridge` APIs, and web CSP/token hardening.
- **Rust Tools, `liblse_compat`, `pkg` & Proxy Reliability:** Rewrote `liblse_compat.so` with raw AArch64 syscalls, hardened `agy-daemon`/`agy-upgrade`/`agy-fix-paths`/`pkg` and atomic `OverlaySync`, standardized RFC 9112 chunked streaming, pinned `rtk` `v1.3.0`, and fixed WebView/catalogue performance.
- **Supply Chain & Build Pipeline:** SHA-pinned Node 24 Actions, SLSA build provenance (`actions/attest-build-provenance`), v2/v3-only APK signing, core TLS cert expiry checks, `LICENSES/`, and ~1,700+ lines of dead code removed.

<details>
<summary>Full v2.38.3 changelog &amp; migration steps</summary>

#### Migration Steps (from `<= v2.38.2`)

Official releases starting with `v2.38.3` are signed with the dedicated RSA-4096 production release keystore (`CN=Antigravity Android Release, O=Comzvy, C=ID` — see [Security & Signing](.github/SECURITY.md#apk-signing--provenance) for the certificate SHA-256 fingerprint), completely severing trust from the legacy public `debug.keystore`.

1. In your current Antigravity terminal (`<= v2.38.2`), run `agy-upgrade backup` (backs up `~/.gemini` and installed `pkg` list to `/storage/emulated/0/Documents/antigravity-backup`).
2. Uninstall the old `com.paragrav` app signed with the legacy debug key.
3. Install the latest production APK (`antigravity-v2.38.4-arm64.apk` or newer; originally `antigravity-v2.38.3-arm64.apk`).
4. Open Antigravity and run `agy-upgrade restore` in the terminal.

All `v2.38.3+` releases signed with this production key upgrade seamlessly in place.

#### Loopback, Bridge & WebView Security Hardening
- **Authenticated Loopback Services (`SystemGatewayServer`, `RemoteRelayServer`, CDP):** Added per-boot `0600` `logs/gateway.token` with constant-time `X-Agy-Gateway-Token` authentication (`401`) and browser `Origin` rejection (`403`) on `/gateway*`; enforced SSRF blocking across hostname and all resolved IP addresses in `LoopbackHttpProxy`; disabled `file://`/`content://` and enforced `http(s)`/`about:blank` allowlists + secret `0600` `DevToolsActivePort` paths on `:browser` CDP; gated `RemoteRelayServer` `/` with a boot-token cookie (`HttpOnly; SameSite=Strict`).
- **Core CSRF Token Moved Out of Process Argv (`RuntimeManager`, `modules/runner/start_core.sh`):** Switched both Android core launches and the standalone runner from `--csrf_token` CLI flags to the `ANTIGRAVITY_SERVER_CSRF_TOKEN` environment variable (which `language_server` reads and immediately unsets on startup), removing the CSRF secret from `/proc/<pid>/cmdline`.
- **WebView, Bridge & Storage Isolation (`AgyWebChromeClient`, `AndroidBridge`, `AppFileProvider`, `FileDownloader`, `PopupWindowHandler`):** Locked WebView mic/camera permission grants to trusted core/active relay origins; required `matchesNativeBridgeToken` on all mutating `AndroidBridge` UI methods and strict `PathSafety.isInside` on plugin paths; removed plaintext BYOK `apiKey`/`customHeaders` from `localStorage` and froze `window.__agAiModels`; added canonical sensitive-path denylists to `AppFileProvider`; stopped auto-launching package installer on downloaded `.apk` files; hardened `PopupWindowHandler` URL validation and lifecycle teardown.
- **Web Hardening (`endpoints.js`, `csrf.js`, `web/index.html`, `transport.js`, `Catalogue`, `Remote QR`):** Strictly validated `?port=`/`?endpoints=`/`wsUrl` to loopback origins, stripped `?csrf_token=` via `history.replaceState` with `encodeURIComponent` cookies, added fallback CSP and inline SVG favicon to `web/index.html`, replaced `postMessage('*')` with `window.location.origin`, and validated HTTPS hosts/paths in Remote QR and Catalogue modals.

#### Rust Tools, `liblse_compat`, `pkg` & Runtime Reliability
- **ARMv8.0-A `liblse_compat.so` & JNI Hardening:** Replaced async-signal-unsafe `signal()`/`raise()`/`write()` in `liblse_compat.c` with raw AArch64 syscalls (`raw_rt_sigaction`, `raw_tgkill`, `raw_write`), saved/restored `old_ksa`, and added 6-bit `AT_HWCAP` feature gating (pure glibc `NEEDED: [libc.so.6]`, 0 LSE); migrated `libagy_native` JNI strings to UTF-16 (`NewString`/`GetStringChars`), fixed `-`/`_` redaction boundaries across `redact.rs` and `LogRedactor.java`, moved the 128 KiB `sha256_file` buffer to the heap, and bounded `env_tree` file probes + `kill_orphan_cores` matching.
- **CLI & Daemon Hardening (`agy-daemon`, `agy-upgrade`, `agy-notify`, `agy-fix-paths`, `OverlaySync`):** Added POSIX `shell_quote` and strict package-ID validation on `rish` calls, atomic `0755` shell-owned icon staging, `flock` locking + 2 MiB log rotation + `curl -K -` stdin auth + bounded webhook concurrency/headers + JSON depth limit (`64`) + `/proc/<pid>/cmdline` stop verification in `agy-daemon`, pure-Rust tar stream validation + `--exclude-secrets` + exit-code propagation in `agy-upgrade`, `#!/usr/bin/env -S` & `--version`/strict flag handling in `agy-fix-paths`, `agy-notify cancel -t <tag>` support, and atomic `Os.rename(2)` `OverlaySync` so in-place APK upgrades reliably refresh `$PREFIX/bin/agy-*`.
- **Package Manager `pkg` & App Bug Fixes:** Fixed `deb.sh` symlink-chain tar validation, fail-closed SHA-256 verification and `Essential`/reverse-dep removal guards, `resolver.sh` comma-joined `Pre-Depends`, `vercmp.awk` `dpkg` parity, and `pkg upgrade` dependency resolution; eliminated `SystemGatewayServer` port collision with `RemoteRelayServer` (`45162`/`45164`), enabled full SHA-256 verification on `liblanguage_server.so` in `ManifestVerifier`, fixed Android 11+ `FileDownloader` permissions & connection cleanup, fixed `AgentBrowserTabManager.destroyAll()` singleton reset, added `VIBRATE` permission, replaced Yandex DNS fallback with `1.1.1.1`/`8.8.8.8`/`9.9.9.9`/`1.0.0.1`, and wired `VoiceBridge.shutdown()` in `MainActivity.onDestroy()`.

#### Streaming, Proxy & Web Performance
- **Consistent Streaming & Pinning (`CloudCodeHybridProxy`, `AiModelManager`, `RemoteRelayClient`, `LoopbackHttpProxy`, `SidecarAuthProxy`):** Standardized RFC 9112 `Transfer-Encoding: chunked` (`0\r\n\r\n` strictly on clean EOF) and `StreamMetrics` across Pure/Hybrid BYOK streams, pinned `postSetCloudCodeUrl` to `res/raw/agy_core_cert`, fixed `CLOUD_CODE_URL_LOCK` races and pre-200 `CONNECT` error handling, added committed-response retry guard & `TcpKeepAlive` to `RemoteRelayClient`, added dual-stack IPv6/IPv4 fallback to `LoopbackHttpProxy`, and added 300s SSE timeout + 16 MiB response cap to `SidecarAuthProxy`.
- **Catalogue & Web Performance:** Pinned `rtk` download in `CatalogueManager` to `v1.3.0` with fail-closed SHA-256 verification, URI-first host/traversal validation (preventing Android ART `URL` normalization bypass), zip-bomb caps, and pipe draining; fixed `matchMedia('(prefers-color-scheme: light)')` inversion in `theme-bootstrap.js`, debounced DOM `MutationObserver`s, added TTL caching with boot-time resume invalidation for `getGoogleAccounts()`, scoped `fetch-rewrite.js` retries to startup while preserving `AbortSignal`, and bounded `RemoteDesktop` `pendingQueue` (256) with jittered exponential backoff.

#### Supply Chain, Build Pipeline & Repo Hygiene
- **Production CI/CD & SLSA Provenance:** Pinned all GitHub Actions to verified Node 24 40-char commit SHAs on `ubuntu-24.04`, split `test` / `build` / `release` jobs with least-privilege permissions, added SLSA build provenance attestations (`actions/attest-build-provenance`), pinned checksums on all external build inputs, added bundled core TLS certificate expiry monitoring, stripped ~153 KB of unused v1 `META-INF/` JAR signatures (`--v1-signing-enabled false`), enforced fail-closed core & web patching (fixing `v2.38` `patch_onboarding_layout`), fixed `00_build_rust.sh` `.cargo/config.toml` loading + `align.py` Data Descriptors, added `LICENSES/`, `SECURITY.md`, and `.github/dependabot.yml`, and removed `web/patch_main.js` and ~1,700+ lines of verified dead code.

</details>

---

## v2.38.2

App release `v2.38.2` (`versionCode 40`), targeting upstream Antigravity `language_server` `v2.38.0`.

### CloudCode & BYOK Streaming Proxy Stability
- **Eliminated 180s Streaming Timeouts & Silent NAT Drops (`CloudCodeHybridProxy`, `AiModelManager`, `SystemGatewayServer`):** Separated upstream read timeouts into `STREAM_READ_TIMEOUT_MS` (15 minutes for `streamGenerateContent` / `streamProxyCommand` and streaming BYOK), `GENERATE_READ_TIMEOUT_MS` (5 minutes for non-streaming inference), and `NON_STREAM_READ_TIMEOUT_MS` (60 seconds for metadata RPCs), and attached a delegating `KeepAliveSSLSocketFactory` enabling TCP `SO_KEEPALIVE` on upstream HTTPS connections so long thinking / large buffered tool-call turns no longer terminate with `HTTP 502: CloudCode proxy error: timeout`.
- **Clean Chunked Framing & Post-Header Guard:** Switched upstream SSE forwarding to RFC 7230 `Transfer-Encoding: chunked` emitting `0\r\n\r\n` strictly on clean EOF, and wrapped client streams in `CommitTrackingOutputStream` across `CloudCodeHybridProxy` and `AiModelManager` so mid-stream upstream aborts never inject an illegal second `HTTP/1.1 502` status line or trigger post-header BYOK profile failover.
- **Pre-Header Stale-Socket Retry & Instant Cancel Cleanup:** Added single pre-header retry (`openWithPreHeaderRetry`) on a fresh `Connection: close` socket when pooled connections hit `Connection reset` / `EOFException` / connection abort, and added `ClientDisconnectWatcher` to detect loopback peer EOF and immediately disconnect upstream `HttpURLConnection` instances when a user cancels an active turn.

### Android 10 Runtime Unpack Fix (Fixes #3)
- **Atomic Runtime Staging & O(1) Rename Eviction (`CoreInstaller`):** Replaced destructive in-place wiping with staging into `.runtime-stage-<uuid>`, verifying manifest hashes and writing the marker before evicting any existing `runtime/` via `Os.rename` to `.runtime-old-<uuid>` and swapping the staged directory into place (with automatic rollback on swap failure and best-effort deferred cleanup in `cleanupStaleRuntimeDirs`). This prevents `cannot unpack assets/runtime ... cannot delete existing runtime dir` startup failures on Android 10 (e.g. OPPO CPH2185) even when lingering entries or dangling symlinks exist in the previous runtime directory.
- **Protected Runtime Binaries (`ShellBridgeInstaller`):** Added `isProtectedRuntimeBinary()` so `$PREFIX/bin` bridge generation never overwrites `language_server`, `ld-linux-aarch64.so.1`, `agy-core`, `bash`/`sh`, torch shims, or `.agy-bridges`.

### Settings Menu Swipe, Swarm Plugin Swipe-to-Close & Mobile/Desktop UX
- **Settings Navigation Drawer Horizontal Swipe (`__agSettingsMenuSwipePatch`):** Added horizontal swipe gesture support for the Settings hamburger menu drawer (`☰` in narrow/portrait Settings): swipe right starting on the `☰` button or anywhere across the screen interior to open, swipe left anywhere on the open drawer or backdrop to close, and dismiss via Android hardware Back (`data-testid="settings-menu-backdrop"`).
- **Swarm & Sidecar Plugin Swipe-to-Close (`SidecarAuthProxy`, `__agDesktopSwipePatch`):** Served a same-origin `/__ag_sidecar_swipe.js` bridge from `SidecarAuthProxy` and injected it into loopback sidecar HTML responses (e.g., Swarm, Device Hub, Compose Preview), relaying rightward swipes across cross-origin iframes to `toggle-aux-pane` and `WZd` (`__ag_sidecar_swipe`) while respecting inputs, sliders, and horizontally scrollable containers. Added `data-testid="side-panel-popover-backdrop"` for Android hardware Back dismissal.
- **Desktop Mode Full-Screen Horizontal Swipe & Side Question Fix:** Included interior-screen horizontal swipe for Left Sidebar & Right Side Panel in Desktop Mode (`__agDesktopSwipePatch`), persistent Side Question insert-to-main draft sync when occluded (`__agSideQuestionInsertPatch`), and isolated `:browser` Chrome DevTools MCP CDP router (`AgentBrowserCdpRouter`).

---

## v2.38.1

App release `v2.38.1` (`versionCode 39`), targeting upstream Antigravity `language_server` `v2.38.0`.

### Android 10 (API 29) `SIGSYS` Fix (Issue #2)
- **`pidfd_open` Seccomp Fallback (`modules/patches/groups/syscalls/pidfd.py`):** Added a patch module for `internal/syscall/unix.PidFDOpen` that replaces the `BL syscall.Syscall` immediately after `MOVZ X0, #434` (`SYS_pidfd_open` / `0x1b2`) and before `CBZ X2, ...` with `MOVZ X2, #38` (`ENOSYS`). This lets `os.checkPidfd` cleanly fall back instead of crashing on Android 10 devices whose seccomp policy terminates `pidfd_open` with `SIGSYS` (`exit code 2`).
- **Go PIE `.text` CRT Offset Resolution:** Fixed Go PIE `.text` base calculation in `modules/patches/engine/pclntab_scanner.py` (`resolve_text_start` via `pcHeader.textStart` or `.rela.dyn` `R_AARCH64_RELATIVE` entries referencing `firstmoduledata`), backed by new ELF section/vaddr helpers in `modules/patches/engine/elf_scanner.py`, and updated `faccessat.py` and `fchmodat.py` to use `resolve_text_start`.

### Google Drive Plugin & Static Go CLI Fixes
- **Pure-Java Loopback DNS HTTP/CONNECT Proxy (`LoopbackHttpProxy`):** Added `app/src/main/java/com/paragrav/gateway/LoopbackHttpProxy.java` (zero `android.*` imports) supporting `CONNECT` tunnels and plain `http://` forward proxying over Android's native DNS (`InetAddress.getByName`) with host/port validation (`400`) and self-loop protection (`403`), wired into `SystemGatewayServer` ahead of `/cloudcode` and `/v1/` routes.
- **Core Proxy Environment (`CoreEnvironment`):** Exported `HTTP_PROXY`, `http_proxy`, `HTTPS_PROXY`, `https_proxy` (`http://127.0.0.1:<gwPort>`), and `NO_PROXY`/`no_proxy` (`127.0.0.1,localhost,::1`) to `language_server` and spawned plugin CLIs.
- **Static Go CLI Wrapper & Proxy Propagation (`plugin_cli.py`, `CoreInstaller`, `ShellBridgeInstaller`):** Added `modules/patches/groups/pty_shell/plugin_cli.py` rewriting `os.executable`'s `"/proc/self/exe"` literal to `"runtime/agy-ex"` (14 bytes) and patching `plugincli.ignoreCommandProxy` to `RET` (`0xd65f03c0`) so loopback proxy environment variables reach plugin CLIs (e.g. `gdrive`). Paired this with `CoreInstaller` writing `runtime/bin/agy-core` (`0755`) and atomically symlinking `runtime/agy-ex` on every `installCore()`, and updated `ShellBridgeInstaller` (`BRIDGE_FORMAT=5`) to keep `$ANTIGRAVITY_PLUGIN_SHIM_DIR` and `$ANTIGRAVITY_APP_DATA_DIR/bin` ahead of `$PREFIX/bin:/system/bin` in `PATH`.

### Single Welcome-Screen No-Account Option (`Without Account`)
- **Consolidated Welcome Button:** Replaced the two separate welcome-screen buttons (`Use API Key (No Google Login)` and `Skip Login (BYOK Mode)`) with a single **`Without Account`** button next to `Continue with Google` (`web/src/patches/ai_models_menu/inject.js`, `web/generated/patches/ai_models_menu.js`, `web/tests/selftest.sh`), while preserving the inline `Use API Key` prompt action.

---

## v2.38.0

### Hotfix: Hybrid Orchestrator Blank Screen & BYOK-Only Orchestrator
- **Blank White Screen on the Orchestrator Option:** Tapping the **Orchestrator** row or a `Hybrid <Planner> → <Executor>` submenu entry could render the whole workbench blank. Root cause was in the patched model-menu row renderer (`__agHybridOrchestratorPatch`): the minified row code reassigns the row descriptor `v` to the icon-details value (`v = v.kind === "family" ? pV(...) : pV(v.option.iconDetails)`), so the later `_isP` / `_isE` checks reading `v.kind` were evaluating `kind` on an icon object (`undefined`) and threw `TypeError: Cannot read properties of undefined (reading 'kind')` inside React's render pass. The patch now snapshots `_isFam = v.kind === "family"` **before** the reassignment and reuses it. Shipped since v2.37.0 (`53bc9b8`), fixed here.
- **Hybrid Orchestrator Without a Google Account:** The Orchestrator submenu is now usable in **No-Google-Login BYOK mode**. Previously the BYOK-row filter (`_hideByok`) suppressed every row when the Hybrid toggle was OFF and there were no Google Account models, leaving the submenu empty. The filter now only hides BYOK rows when Google rows exist (`_showB = !(_hideByok && _gR.length > 0)`).
- **Orchestrator Model Advertised by the BYOK Gateway:** Added `AiModelManager.BYOK_ORCHESTRATOR_MODEL_ID` (`gemini-pro-orchestrator-hybrid`) plus the pure gate `shouldAdvertiseByokOrchestrator(byokEnabled, usableProfileCount)`. The synthetic orchestrator entry is now written to `~/.antigravity/settings.json` (`models.list`) and to the local `/v1/models` response whenever BYOK is enabled with at least one usable profile, instead of only in combined mult-profile mode. `proxyChatCompletions` routes a request for that synthetic id to the active profile's first enabled model (HTTP 400 `BYOK_SETUP_ERROR` when no profile is usable).
- **Regression Guards:** `web/tests/selftest.sh` now fails the build if the stale `_isP=_showHyb&&(v.kind===` pattern reappears or if the `_isFam` snapshot / `_showB` BYOK-row gate disappear; `HybridProxyTest` covers the three `shouldAdvertiseByokOrchestrator` cases (53 assertions).
- **Refreshed v2.38.0 Release Asset:** The `v2.38.0` APK on GitHub Releases was rebuilt from the latest `main` to carry these fixes; `SHA256SUMS.txt` was updated with the new digest. The tag `v2.38.0` still points at the original source commit (`9431542`) and used the same legacy debug signing certificate at the time (upgrading to `v2.38.3+` requires a one-time clean install due to the production signing key rotation).

### Core Runtime & Web Sync
- **Upstream Antigravity v2.38.0 (Linux ARM64):** Synced the native Linux AArch64 `language_server` (`227,562,472` bytes, Go `go1.28-20261102-RC01`, build `2.38.0-4725664708952064`) and the upstream web workbench assets (`main.js`, `compiled_tailwind.css`).
- **Updated ELF & Web Patchers:** Extended `modules/patches/groups/pty_shell/nosandbox.py` with the v2.38.0 `exebox` gate signatures (deduplicated scan offsets) and re-anchored `web/patch_main.py` / `web/patch_main.js` to the v2.38.0 `main.js` (including the orchestrator executor lookup and the Tailwind class changes), keeping byte-for-byte Python/Node parity.

### No-Google-Login BYOK Access
- **Gateway Mode Without Google Sign-In:** `language_server` now always boots in local **Enterprise Gateway** mode when no Google OAuth token is present, so the app is fully usable without logging in with a Google account. The local gateway advertises a `byok-setup-required` ("Configure API Key (BYOK)") placeholder model until the first API key is saved, and each chat request returns a clear setup message pointing at **Settings ➔ Account ➔ AI Models & API Keys** (`AiModelManager.applyEnvironment`, `syncSettingsFileLocked`, `buildLocalModelsListJson`).
- **Direct BYOK Entry From the Welcome Screen:** The `"Continue with Google"` onboarding screen now offers **Use API Key (No Google Login)** and **Skip Login (BYOK Mode)** actions (`web/src/patches/ai_models_menu/inject.js`), and the AI Models sheet opens directly in BYOK setup state with a `BYOK READY` / `BYOK SETUP` badge instead of a misleading "Google Account" mode toggle.
- **1-Tap Switch Between BYOK and Google:** Added `GoogleAccountManager.enterLocalByokMode()` + the `AndroidBridge.enterLocalByokMode` bridge method, exposing a **Use BYOK Only** action in the Google Accounts sheet and a **Sign in with Google** action in the AI Models sheet. Saved Google accounts stay in the `0600` vault when switching, and `Hybrid` mode is now reported only while a Google token is actually on disk.

### Hybrid BYOK Coexistence & Hybrid Orchestrator
- **Simultaneous Google + BYOK Models (`CloudCodeHybridProxy`):** Added local `/cloudcode/*` proxy routing that injects enabled Custom API Key (BYOK) models onto stable slots `1500..1649` (`byok_slot_map_v1`) alongside Google Account models without restarting `language_server`.
- **Synchronous Effort Discovery & Strict Failover:** Added synchronous `/models` effort capability discovery and persisted profile health (`profile_health_v1`) with strict exhaustion/auth-error exclusion, reset-time parsing, cooldowns, and sticky promotion (`AiModelManager`, `AiProfileStore`, `AiProfileHealth`, `GeminiWireTranslator`).
- **Hybrid Orchestrator (`agy_hybrid_orchestrator_v1`):** Added an ON/OFF Orchestrator toggle and synthetic slot `1650` (`gemini-pro-orchestrator-hybrid`) unlocking **Google ⇄ Custom API Key** Planner/Executor pairing across all account plans (including Starter/Pro plans without native Orchestrator), complete with a composer `Hybrid` pill and `< Orchestrator` Planner/Executor role badges.

### Multi-Account Google OAuth & Seamless Switching
- **Multi-Account Vault (`GoogleAccountManager` / `GoogleAccountPool`):** Added Chrome Custom Tabs `prompt=select_account` sign-in (`+ Add Account`), `0600` vault persistence (`agy-google-accounts.json`), and non-destructive token swapping without calling `authLogout` or deadlocking on Add Account.
- **Manual Seamless Switching & Isolated Quotas:** `CloudCodeHybridProxy` dynamically swaps the active Google Account's OAuth token and `cloudaicompanionProject` without restarting `language_server`, while the **Google Accounts** sheet displays isolated per-model **Weekly** and **5-Hour** quota windows.

### Swarm & Local Sidecar Auth Proxy
- **Cross-Site Loopback Auth (`SidecarAuthProxy`):** Captured initial `?token=` and `Set-Cookie` headers per local sidecar port (`http://localhost:<port>` / `http://127.0.0.1:<port>`) and forwarded them on GET/HEAD/SSE subresources, resolving Chromium cross-site `SameSite=Strict` cookie drops for Swarm, Device Hub, and Compose Preview UIs.

### Mobile UX, Portrait Desktop Mode, Catalogue Sync & File Opener
- **Swipe-Down Sheets & Grouped Model Pickers:** Added shared swipe-down dismissal (`window.__agAttachSwipeDismiss`) and 2-level grouped `< Model Name` pickers across **AI Models & API Keys**, **Google Accounts**, **Skills & Plugins Catalogue**, and **Remote Desktop**.
- **Portrait Desktop Mode & Composer Fix:** Improved portrait **Desktop Mode** responsive layout, narrow portrait Settings ergonomics, and composer `+` IME focus coordination.
- **Catalogue Bi-Directional Sync:** Updated **Skills & Plugins Catalogue** to single-row cards synced bi-directionally with **Customizations ➔ Installed** (`__agCustomizationsStorePatch`).
- **Large Local File & APK Opener & Shell Fixes:** Extended `openLocalFile` to support installing APKs and opening local files `> 20 MB` from the error view, fixed terminal PTY shell fallback, added web extraction verification, and fixed core restart reload.

---

## v2.37.0

### Core Runtime & Web Sync
- **Upstream Antigravity v2.37.0 (Linux ARM64):** Synced the native Linux AArch64 `language_server` (`223,040,224` bytes, Go `go1.28-20261102-RC01`, build `2.37.0-6712985268387840`) and updated web workbench assets (`main.js`, `compiled_tailwind.css`, `jetbox.css`, `page_agent_bundle.js`, `page_facade_bundle.js`, `prism_bundle.js`, `diff_worker.js`, `audio_processor.js`).
- **Updated Web Patchers (`web/patch_main.py`, `web/patch_main.js`):** Generalized minified identifiers in `patch_mobile_project_settings` for v2.37.0 `main.js` while maintaining byte-for-byte Python/Node parity.

### Native Remote Desktop Workspace & Multi-Profile BYOK
- **Native In-App Remote Desktop Workspace:** Dual-WebView workspace switcher (**Android** ⇄ **Desktop**), local multiplexed WebSocket relay (`127.0.0.1:45162`), `$rpc` cloud relay client with pre-flight offline detection and recovery overlay, and per-desktop storage isolation.
- **Remote Desktop OAuth Auto-Refresh:** Added `--read_hub_auth_secret_from_stdin` / `X-Codeium-Hub-Auth-Secret` plumbing (`RuntimeManager`, `CoreLauncher`, `CoreServerService`, `EngineBridge`, `AndroidBridge`, `RemoteSessionHost`) and direct OAuth2 `refresh_token` exchange with account-safe `SharedPreferences` caching in `RemoteAuthClient`, preventing expired session errors after restart without requiring sign-out/sign-in.
- **Multi-Profile BYOK API Key Management & Auto-Failover:** Added multiple saved API profiles with priority ordering, live health/cooldown tracking, automatic credit/error failover with sticky promotion, and single-profile or combined model listing (`AiModelManager`, `AiProfileStore`, `AiProfileHealth`).

### Appearance, Rust Runtime & Mobile UI Fixes
- **Unified Native Appearance & Expanded Rust Runtime:** Aligned custom modals and Settings cards with native Antigravity CSS tokens (`--primary`, `--card`, `--text-sm`, `--text-xs`), migrated `agy-upgrade` to native Rust, and expanded `libagy_native.so` JNI acceleration (`redact`, `remote_util`, extensible `nativeDispatch`).
- **UI Plugin & Swarm Loopback CSP Fix:** Updated `AppHtmlInjector`, `RemoteRelayServer`, and `AgyWebViewClient` to allow loopback `http://localhost:*` and `http://127.0.0.1:*` in CSP `frame-src`/`connect-src` and subframe navigation, resolving `net::ERR_BLOCKED_BY_CSP` when opening Swarm and other local sidecar plugin UIs.
- **Mobile Settings Layout & Compact AI Model Filter:** Prevented mobile text crushing in Settings rows and custom cards, and fixed flex-column sizing on `"Filter models by name or ID..."` in `web/src/patches/ai_models_menu/` so it renders as a compact 28px single-line input.

---

## v2.36.0

### Core Runtime & Web Sync
- **Upstream Antigravity v2.36.0 (Linux ARM64):** Synced the native Linux AArch64 `language_server` (`222,450,352` bytes, Go `go1.28-20261102-RC01`, build `2.36.0-5596661662220288`) and updated web workbench assets (`main.js`, `compiled_tailwind.css`, `prism/`, `symbols-icons/`, `page_agent_bundle.js`, `page_facade_bundle.js`).
- **Updated `crash_suppressor.py`:** Added v2.36.0 16-byte preinit atomic pattern (`ATOMIC_TAIL_RAW_V236` / `ATOMIC_TAIL_PATCHED_V236`) while preserving v2.34–v2.35 compatibility.

### Native Rust Runtime (`rust/`)
- **Rust CLI Binaries:** Replaced Python `agy-daemon` (`env/overlay/lib/daemon/`) and Bash `agy-fix-paths` / `agy-notify` with native ARMv8.0-A (`-lse`) Rust binaries (`Bionic`-only `libc.so`/`libdl.so`/`libm.so`).
- **Rust JNI Accelerator (`libagy_native.so`):** Added `com.paragrav.nativebridge.AgyNative` for streaming SHA-256 verification (`Sha256.of`), `/proc` orphan core cleanup (`CoreLauncher`), and single-pass env tree preparation (`EnvInstaller`), with automatic Java fallbacks.

### Remote Desktop, Project Settings & Folder Picker
- **Remote Desktop (QR Scanner) in Settings:** Added **Settings ➔ Remote** (and an inline card in **Settings ➔ Application**) backed by `RemoteDesktopManager` and isolated `RemoteSessionHost` WebView overlay, allowing live camera QR/barcode scanning or pasting a Desktop Remote Control URL to run desktop projects directly.
- **Working Touch-Hold Project Settings (`__agMobileProjectSettingsPatch`):** Wired mobile `xec`/`tec` Settings navigation to handle `Project General`, `Project Folders`, `Project Agent`, and `project:<id>` so long-pressing a project folder and tapping **Project Settings** opens Project Settings cleanly.
- **Project Settings Stability & Project Filtering:** Fixed mobile Project Settings React hook crash (`#310`) and filtered internal/sidecar projects from the project list.
- **Default Project Folder (`/storage/emulated/0/`):** Defaulted the interactive folder picker (`__agDefaultProjectDirPatch`) to `/storage/emulated/0/`.
- **Removed Conversation-to-Project Move:** Removed `__agDragFoldersPatch` and `enable-move-conversation-to-project` overrides.

---

## v2.35.0

### Core Runtime & Web Sync
- **Upstream Antigravity v2.35.0 (Linux ARM64):** Synced the native Linux AArch64 `language_server` (`216,421,040` bytes, Go `go1.28-20261102-RC01`, build `2.35.0-6394266482769920`) and updated web workbench assets (`main.js`, `compiled_tailwind.css`, `prism/`, `symbols-icons/`, `page_agent_bundle.js`, `page_facade_bundle.js`).
- **Updated Web Patchers & Node Parity:** Updated `patch_agent_stream_resync` for v2.35.0 `StreamAgentStateUpdates` (`pda`), added `web/patch_main.js` with byte-for-byte parity alongside `web/patch_main.py`, and synced CI verification hashes.

### Conversation Drag-to-Folder & Mobile UI Fixes
- **Drag Conversations into Available Folders (`__agDragFoldersPatch`):** Added full touch and desktop drag-and-drop for moving conversations between Workspace/Project folders (both local and remote), Custom Groups, Pinned, and Standalone sections — complete with a touch grip handle (`⋮⋮`), 170 ms touch-hold arming with haptic feedback, auto-scroll, and scroll locking during drag.
- **Fixed Composer `+` Button vs IME Soft Keyboard Conflict (#1):** Prevented the "Add context" (`+`) menu's `finalFocus` from re-focusing the editor on dismissal, and added touch/mousedown coordination in `web/src/patches/web_optimizations/taps.js` so repeated taps open the `+` menu reliably without IME resize swallowing clicks.
- **Appearance Settings Cleanup:** Removed redundant **AI Models & API Keys** and **Skills & Plugins Catalogue** buttons from **Settings ➔ Appearance** (keeping **Desktop Mode** there; AI Models and Skills/Plugins remain in their dedicated Settings sections and `/customizations`).

### Localization & Build Pipeline
- **English UI & Documentation:** Standardized `FileDownloader.java` download status messages and subsystem documentation to English.
- **Upstream Termux Bootstrap Build:** Automated CI Bionic bootstrap packaging directly from upstream `termux/termux-packages` `bootstrap-aarch64.zip` via `env/build.sh`.

---

## v2.34.0

### Core Runtime & Web Sync
- **Upstream Antigravity v2.34.0 (Linux ARM64):** Synced the native Linux AArch64 `language_server` (`215,438,000` bytes, Go `go1.28-20261102-RC01`, upstream version `44.9.1`), updated web bundle assets (`web/main.js`, `web/compiled_tailwind.css`, new file icons), and aligned CI release configuration.
- **Updated Binary & Web Patchers:** Updated `crash_suppressor.py` (masked `adrp`/`ldr` and `adrp`/`add` matching inside `PT_LOAD` `PF_X`), `nosandbox.py` (added v2.34.0 `exebox.newBox` and `isSandboxEnabled` signatures alongside v2.33.0), and `web/patch_main.py` (localized anchor searches and generalized minified identifiers).

### Notification & Lifecycle Control
- **Persistent Notification with Stop Action:** Added a **Stop** action (`ic_notification_stop` -> `CoreServerService.ACTION_STOP_APP`) to `ForegroundNotification`, pinned with `FLAG_ONGOING_EVENT | FLAG_NO_CLEAR` + `FOREGROUND_SERVICE_IMMEDIATE` and guarded via `ACTION_REPOST_NOTIFICATION` so it cannot be swiped clear while active. Tapping **Stop** cleanly terminates the Activity, foreground notification, core server, HTTP gateway, wake locks, and `agy-daemon`.

### Skills & Plugins Catalogue
- **Skills & Plugins Catalogue (`10` Plugins, `23` Skills):** Added the Beta APK catalogue UI (`web/generated/patches/catalogue.js`) backed by `CatalogueManager` (`com.paragrav.plugins`) and `AndroidBridge` (`listInstalledCatalogue`, `installCatalogueItem`, `uninstallCatalogueItem`, `restartCoreForCatalogue`) supporting built-in skill installation, safe GitHub archive extraction, and RTK binary setup. Accessible via **Settings ➔ Skills & Plugins**, **Settings ➔ Appearance**, and the `/customizations` Marketplace view.

---

## v2.33.0

### Core Runtime & Streaming
- **Upstream Antigravity v2.33.0 (Linux ARM64):** Ported the Linux AArch64 `language_server` (`212,030,128` bytes, Go `go1.28-20261102-RC00`) to run directly in native Android Bionic userspace via `ld-linux-aarch64.so.1` and `liblse_compat.so`.
- **`wsTransport=3` Multiplexing & Stream Auto-Resync:** Enabled WebSocket transport multiplexing in `AppLoader.java` and added automatic agent stream resynchronization in `web/patch_main.py`.
- **ARMv8.0-A Compatibility (`liblse_compat.so`):** Transparent atomic & SIMD instruction emulation for `FEAT_LSE`, `FEAT_RDM`, and `FEAT_FCMA`, preventing `SIGILL` crashes on older ARMv8.0-A SoCs (e.g. Cortex-A53 / Snapdragon 680/685).
- **Built-in Web Terminal & PTY Support:** Binary-patched PTY shell path (`/bin/bash` -> `/bin///sh`) with prioritized `$SHELL` fallback (`$PREFIX/bin/bash` -> `runtime/bin/bash` -> `/system/bin/sh`) and `xterm-256color` terminfo.
- **Modular Patches & Manifest Verification:** Updated `modules/patches` signatures and runtime SHA-256 verification manifests for v2.33.0.

### Multi-Provider AI Gateway (BYOK)
- **Native Router (`AiModelManager.java` & `SystemGatewayServer.java`):** Supports **Google Gemini**, **OpenAI**, **Anthropic Claude** (including custom Anthropic-compatible endpoints), **OpenRouter**, **Groq**, **DeepSeek**, and custom OpenAI-compatible servers.
- **On-Device Key Vault & Manager UI:** Local storage in `SharedPreferences` (`agy_ai_models_prefs`), native HTTP routing via `AndroidBridge`, settings integration, and floating quick switcher (`🔑`).

### Voice Mode & Mobile UX
- **Voice Mode & AudioWorklet CSP:** Fixed microphone capture and `AudioWorklet` CSP handling alongside real-time `SpeechRecognizer`, `RecognizerIntent` dialog fallback, 16 kHz PCM WebAudio cloud transcription (Gemini Audio / Groq Whisper / OpenAI Whisper), and native `TextToSpeech`.
- **Android UI & Lifecycle:** Dynamic Dark/Light system theme sync, `FLAG_KEEP_SCREEN_ON`, `PARTIAL_WAKE_LOCK` + `WIFI_MODE_FULL_LOW_LATENCY` lockscreen persistence, universal media/file picker, tactile haptics, smart double-back exit guard, and responsive bottom-sheet modals.
- **Remote GitHub Project Loading & Diagnostics:** Eager remote GitHub project loading in `OnboardingSeeder` / `WebViewLifecycle`, one-tap log export overlay, Shizuku (`rish`) elevated shell, Torch bridge, `pkg` manager, and `agy-daemon` background task engine.

</details>
