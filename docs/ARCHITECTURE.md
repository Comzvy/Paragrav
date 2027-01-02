# Paragrav Architecture & Contracts

This document is the authoritative architectural contract for **Paragrav** (`v1.1.6-rc.27` / `versionCode 77`, upstream `language_server` `v2.43.1` / `2.43.1-4643048328658944`), covering both **Paragrav for Android** (`com.paragrav`, ARM64 v8.0-A+) and **Paragrav for Desktop** (`paragrav-desktop.exe`, Windows 11 x64 WebView2) — sharing dedicated loopback ports (`45257..45274`), security invariants, BYOK/Hybrid routing, on-device Local AI, Dual-Engine Antigravity & OpenCode support, custom theme parity, and the `web/` workbench layer.

---

## 1. Toolchain & Build Verification Matrix

Paragrav builds and verifies reproducibly across GitHub Actions CI (`ubuntu-24.04` in [`.github/workflows/build-and-release.yml`](../.github/workflows/build-and-release.yml) and scheduled upstream tracking in [`.github/workflows/upstream-watch.yml`](../.github/workflows/upstream-watch.yml)) and local Linux, macOS, Windows, or on-device ARM64 development hosts:

| Layer / Component | Required Toolchain | Verification Command |
| :--- | :--- | :--- |
| **Windows 11 Desktop (`desktop/`)** | Go `1.26+`, Windows 11 x64 + Edge WebView2 Runtime | `(cd desktop && go vet ./... && go test ./... && go build -trimpath -ldflags="-s -w -H=windowsgui" -o paragrav-desktop.exe ./cmd/paragrav-desktop)` |
| **Native Engine (`rust/`, 9 crates)** | Rust stable (`aarch64-linux-android` + `aarch64-unknown-linux-gnu`), Android NDK `r26d`, `gcc-aarch64-linux-gnu` | `cargo test --manifest-path rust/Cargo.toml --workspace` |
| **Platform CLI & Shared BYOK (`go/`, 16 cmds + `pkg/byok`)** | Go `1.26+` (`CGO_ENABLED=0`, `GOARM64=v8.0` for Android) | `(cd go && go vet ./... && go test -count=1 ./...)` |
| **Android Host (`app/`, 221 main / 61 test files)** | JDK 17 (or JDK 21 targeting `-jvm-target 17`), Kotlin `2.5.0`, Gradle `8.14.9` / AGP `8.13.2` | `gradle :app:testStandardDebugUnitTest` |
| **Android Packaging & API 24 Bytecode** | `aapt`, `zipalign`, `apksigner`, `tools/android.jar` (API 34), `tools/r8.jar` (`8.2.42`) | `(cd go && go run ./cmd/agy-build apk --gradle)` |
| **WebView Patches & Remote Proxy** | Node.js `v18+` | `(cd go && go run ./cmd/agy-build web build)` + `node --check` on `web/generated/**/*.js` & `app/src/main/assets/remote/byok-proxy.mjs` |
| **Unified Verification Gate** | Go `1.22+`, OpenSSL, Rust, JDK 17+, Node.js | `(cd go && go run ./cmd/agy-test)` |

> **Hydrated Inputs:** Large pinned vendor inputs (`tools/android.jar`, `tools/r8.jar`, `env/bootstrap/bootstrap-aarch64.zip`, `modules/core/pristine/language_server.tar.gz`) are gitignored and hydrated automatically with SHA-256 verification by CI or local build steps. Local Android signing defaults to `tools/debug.keystore`; release builds require an RSA-4096 keystore via `AGY_KEYSTORE_PATH` and fail closed on debug credentials.

---

## 2. System Topology, Ports & Security Invariants

```mermaid
flowchart LR
  ANDROID["Android Host (com.paragrav)\nWebViewHost · AndroidBridge (143) · NativeSheets (6) · In-App Updater · Themes · TouchMotion · SidecarAuthProxy"]
  DESKTOP["Windows 11 Desktop (paragrav-desktop.exe)\nWin32/WebView2 · Workbench (:45259) · Bridge (145) · Tray · DWM Chrome"]
  CORE["Core Server (127.0.0.1:45257)\nPatched language_server + glibc/liblse_compat (Android) or language_server.exe (Windows)"]
  GW["System & AI Gateway (127.0.0.1:45260)\nLoopbackHttpProxy · CloudCodeHybridProxy / pkg/byok · BYOK & System APIs"]
  LLM["Local AI (127.0.0.1:45272)\nLiteRT-LM + llama-server (Android) / llama-server.exe + Ollama + Headless Strata (Windows)"]
  REM["Remote Control\nAndroid Relay (:45262) / Desktop LAN Remote Host (:45263) / LAN BYOK"]
  CDP["Agent Browser CDP (127.0.0.1:45270)\nAndroid isolated :browser WebView · DevToolsActivePort"]

  ANDROID <-->|"Loopback HTTP/WS + CSRF + Token Bridge"| CORE
  DESKTOP <-->|"Workbench Proxy (:45259) + Bridge/SSE"| CORE
  ANDROID <-->|"HTTP/SSE + 0600 Token"| GW
  DESKTOP <-->|"HTTP/SSE + Owner-ACL Token"| GW
  CORE <-->|"/cloudcode/* Hybrid + HTTP_PROXY"| GW
  GW <-->|"OpenAI-compat Loopback"| LLM
  ANDROID <-->|"Dual-WebView Switcher"| REM
  DESKTOP <-->|"Opt-in LAN Pairing"| REM
  CORE <-->|"CDP /devtools/browser/<secret>"| CDP
```

### 2.1 Port & Storage Contract (Android & Windows Desktop Parity)

| Service | Standard Port | Dev Port | Fallbacks / Constraints | Platforms |
| :--- | :---: | :---: | :--- | :--- |
| Core (`language_server`) | `45257` | `45258` | Dynamic loopback fallback if occupied (avoiding `45258..45272` & legacy `45157..45172`); Desktop also binds an ephemeral loopback Core HTTP port outside reserved blocks; Android uses 25ms process-alive ready guard + parallel Core/WebView boot | Android & Windows |
| Desktop Workbench Front-Door | `45259` | — | Fallbacks `45263`, `45265`, ephemeral; serves `web/`, `/__paragrav_bridge/*`, `/__paragrav_events` SSE, `/__paragrav_health`, `/__paragrav_standalone`; standalone Android runner also defaults to `45259` | Windows Desktop (Android runner) |
| System & AI Gateway | `45260` | `45261` | Fallbacks `45266`, `45268`, `0`; NEVER collides with `45262`/`45264` | Android & Windows |
| Remote Desktop Relay | `45262` | `45262` | Fallback `45264`, `0` (Android dual-WebView relay: Cloud Relay `/_agy_relay/ws` + account-free Direct/LAN/Tunnel reverse proxy via `DirectRemoteClient`) | Android |
| Desktop LAN Remote Control Host | `45263` | — | Opt-in only (`0.0.0.0:45263`, fallbacks `45265`/`45267`); BYOK-only / account-free ready; 64-hex pairing token (`X-Paragrav-Remote-Token` / `HttpOnly; SameSite=Strict` cookie), `/__paragrav_remote_info`, `android-direct` mobile HTML rewrite, optional custom/tunnel base URL | Windows Desktop |
| Desktop BYOK Companion Proxy | `45269` | `45269` | Loopback `127.0.0.1:45269` (`--port 0` ephemeral in tests) | Cross-platform CLI / Mode A |
| Agent Browser CDP Router | `45270` | `45271` | `GATEWAY_PORT + 10`; external Chrome priority `9222` | Android |
| Local AI (`LiteRT-LM` / `llama-server`) | `45272` | `45272` | Configurable in `local_llm_config.json` (core config directory); Android supports `.litertlm`/`.litert` (NPU→GPU→CPU), `.gguf`, and zero-copy shared storage; Windows supports CUDA/Vulkan/CPU `.gguf` + Ollama; both probe CPU topology/ISA caps (`perfCores`/`physicalCores`, NEON/dotprod/i8mm/AVX2/AVX-512) and `llama-server --help` flag caps with performance presets (`perfPreset`) and live tuning (`gpuLayers`, `threadsBatch`, `batchSize`, `ubatchSize`, `flashAttn`/`flashAttnMode`, `cacheReuse`, `mmapMode`, `mlock`) | Android & Windows |
| Remote Desktop BYOK LAN Server | `0.0.0.0:0` | `0.0.0.0:0` | Opt-in Mode B only; per-session 64-hex constant-time path token | Android |
| OpenCode Engine (`opencode serve`) | `45273` | `45274` | Mutually exclusive with `language_server` (never run both concurrently); loopback `127.0.0.1` only; authenticated via per-boot `OPENCODE_SERVER_PASSWORD` injected server-side by the loopback proxy; Android auto-detects Bionic/static/glibc ELF (`modules/core/glibc/` + `liblse_compat.so`), Desktop uses `opencode.exe` + Windows Job Object (`KILL_ON_JOB_CLOSE`) | Android & Windows |

### 2.2 Non-Negotiable Security & Platform Invariants

1. **Android `targetSdk = 28` / `minSdk = 24` / `compileSdk = 34`:** `targetSdk 28` is MANDATORY because Android 10+ W^X blocks `exec()` from `files/runtime/bin` if `targetSdk >= 29`.
2. **Loopback Isolation:** Core, Workbench front-door, Gateway, Remote Relay, CDP Router, and Local AI bind strictly to `127.0.0.1` by default. Opt-in LAN endpoints (Desktop Remote Host `:45263`, Android Mode B LAN BYOK `0.0.0.0:0`) require per-session 64-hex constant-time token auth.
3. **Gateway Auth, Payload Limits & SSRF:** Per-boot `0600` / Windows owner-ACL 256-bit hex `logs/gateway.token` checked in constant time on `/gateway*`, `/v1*`, `/v1beta*`, `/models*`, `/chat/completions*`, `/messages*`; non-empty browser `Origin` returns `403`; `MAX_BODY_BYTES = 64 MiB` across Android `SystemGatewayServer`, Desktop `gateway.Server`, `CloudCodeHybridProxy`, `RemoteByokLanServer`, and `byok-proxy.mjs` (returning HTTP `413 Payload Too Large` JSON on oversized fixed/chunked requests); forward proxies enforce SSRF checks across every resolved IP (IPv4 + IPv6).
4. **Per-Boot Core CSRF Isolation:** Android passes the core CSRF token solely via `ANTIGRAVITY_SERVER_CSRF_TOKEN` (never CLI args); Windows Desktop sets `ANTIGRAVITY_SERVER_CSRF_TOKEN` in the isolated child environment (with dynamic flag probing for `language_server.exe`).
5. **Token-Gated JS Bridges:** All mutating methods on Android `window.Android` (**143** `@JavascriptInterface` methods; zero overloaded names), `window.AgyRemoteBridge` (19), `SplashRetryBridge` (3), and Windows Desktop's HTTP bridge dispatcher (**145** methods: 96 Android-parity + 15 Windows desktop shell/pref/notification/remote-host methods + 12 OpenCode methods + 22 xAI/CommandCode/ChatGPT/Claude methods) validate the per-session 64-hex token in constant time.
6. **Zero Secret Leaks & Sensitive Path Denylist:** Android `AppFileProvider.isSensitivePath` blocks `shared_prefs/`, the core state directory's OAuth/account files (`agy-google-accounts.json`, `jetski-standalone-oauth-token*`), `config/mcp_config.json`, `config/local_llm_config.json`, `antigravity-app`, `agy-backups/`, `.bash_history`, `logs/gateway.token`, `logs/agent_browser.state`, `logs/*.log`, and `DevToolsActivePort`. Windows Desktop isolates all runtime state inside `%LOCALAPPDATA%\Paragrav` with owner-only Windows ACLs (`EnforceWindowsUserOnlyACL`) and never reads or writes the host user's profile state.
7. **Windows Process & WebView2 Hardening:** Desktop child processes (`language_server.exe`, `llama-server.exe`) are assigned to Windows Job Objects (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`) to guarantee zero orphan processes on exit or crash; WebView2 hooks `NavigationStarting`, `FrameNavigationStarting`, and `NewWindowRequested` to keep external/auth URLs out of the workbench window.
8. **ELF Page Alignment & ARMv8.0-A Hygiene (Android):**
   - Bionic native/JNI (`aarch64-linux-android`): `PT_LOAD` aligned to `0x4000` (16 KiB), 0 ARMv8.1+ LSE atomics, `PT_GNU_RELRO` + `BIND_NOW`, non-exec `PT_GNU_STACK`, 0 `DT_RPATH`/`DT_RUNPATH`, Bionic-only `NEEDED` (`libc.so`, `libdl.so`, `libm.so`, `liblog.so`).
   - Static Android CLI binaries (`GOOS=linux GOARCH=arm64 GOARM64=v8.0 CGO_ENABLED=0`): 0 LSE atomics, `PT_LOAD` aligned >= `0x4000`, static (0 `NEEDED`/`RUNPATH`).
   - Glibc runtime (`modules/core/glibc/*`, `liblse_compat.so`, patched `liblanguage_server.so`): `PT_LOAD` aligned to `0x10000` (64 KiB, multiple of 16 KiB), 0 `RPATH`/`RUNPATH`, non-exec stack, `PT_GNU_RELRO`; `liblse_compat.so` MUST have 0 LSE atomics and `NEEDED` restricted to glibc DSOs (`libc.so.6`, `libdl.so.2`).
9. **WebView Floor & CSS Safety:** Hard floor Android System WebView >= 119 (`WebViewCompatCheck`); zero `:has()` selectors in hand-written CSS (`web/jetbox.css`, `web/src/patches/**`).
10. **Android `:browser` CDP Safety Hardening (`com.paragrav.browser.*`):** Blocks agent CDP navigation/creation and sensitive page-session actions across all 16 canonical password manager vault domains (including regional hosts & subdomains), blocks agent paste shortcuts (`Ctrl+V`, `Meta+V`, `Shift+Insert`, `Paste`, Blink `paste*`) in `CdpWsInterceptor`, guards `DOM.setFileInputFiles` against sensitive app/system paths, and unloads closed tabs via `about:blank` to cleanly halt playing media.

---

## 3. Android Host (`app/`) — Ownership & Cross-Package Contracts

### 3.1 Build Architecture & Zero-Bloat Dependency Policy

- **Dual-Path Compilation:**
  1. **Gradle (`settings.gradle.kts`, `build.gradle.kts`, `app/build.gradle.kts`, `gradle.properties`):** Standard AGP 8.13.2 + Kotlin 2.5.0 (`compilerOptions`, `JvmTarget.JVM_17`), reading `config/app.env` as the single source of truth for `standard` (`com.paragrav`, ports `45257`/`45260`) and `dev` (`com.paragrav.dev`, ports `45258`/`45261`) flavors.
  2. **CLI Builder (`go/cmd/agy-build`):** Supports both Gradle delegation (`--gradle`) and direct `kotlinc` + `tools/android.jar` + `tools/r8.jar` + `aapt2`/`apksigner` assembly.
- **Zero-Bloat Policy:** `app/build.gradle.kts` depends ONLY on `org.jetbrains.kotlin:kotlin-stdlib:2.5.0` and Android Framework API 34 (`android.useAndroidX=false`). No AndroidX, Material Components, or Compose runtime overhead.
- **Required `com.paragrav.BuildConfig` Fields:** `APPLICATION_ID`, `PORT`, `PORT_DEV`, `GATEWAY_PORT`, `CORE_VERSION`, `APP_VERSION_NAME`, `APP_VERSION_CODE`, `OAUTH_SCHEME`, `APP_NAME`, `MIN_API`, `TARGET_SDK`, `DEBUG`.
- **Unit Test Suites (`app/src/test/kotlin/**`):** **58** JVM unit test suites — dual-runner classes exposing BOTH `@org.junit.Test fun runSuite()` (for Gradle) and `companion object { @JvmStatic fun main(args: Array<String>) { <TestClass>().runSuite() } }` (for standalone `agy-test`), plus `com.paragrav.AuditHardeningTest` covering cross-subsystem regressions under Gradle JUnit.

### 3.2 Package Architecture Matrix (218 Main Sources · 58 Test Suites)

| Subsystem | Owned Packages (`app/src/{main,test}/kotlin/...`) | Additional Assets / Files |
| :--- | :--- | :--- |
| **Core & Runtime** (80 main / 17 test) | `com.paragrav.core` (15/7), `runtime` (12/2), `shell` (2/0), `install` (17/2), `log` (5/1), `nativebridge` (1/0), `net` (3/1), `update` (1/1), `util` (21/1), `voice` (1/1), `plugins` (2/1) | `modules/core/**`, `env/**` |
| **AI, Local AI, OAuth, Remote & Browser** (53 main / 13 test) | `com.paragrav.ai` (5/4), `ai.local` (8/2) + `com.google.ai.edge.litertlm` (1/0), `gateway` (3/2), `gateway.handlers` (6/1), `oauth` (7/1), `remote` (11/2), `browser` (10/1) | `app/src/main/assets/remote/byok-proxy.mjs` |
| **UI, Themes, Bridges & WebView** (57 main / 16 test) | `com.paragrav.bridge` (5/2), `theme` (9/3), `ui` (2/1), `ui.download` (1/1), `ui.launcher` (3/0), `ui.lifecycle` (3/0), `ui.sheets` (8/2), `ui.splash` (9/0), `ui.touch` (2/1), `ui.webview` (15/6) | `app/src/main/res/**`, `app/src/main/AndroidManifest.xml`, `web/jetbox.css`, `web/index.html`, `web/src/**`, `web/src.manifest` |
| **Cross-Subsystem Regressions** (0 main / 1 test) | `com.paragrav` (0/1: `AuditHardeningTest.kt`) | — |

### 3.3 Mandatory JVM Interop & JNI Rules

1. **JNI Symbol Rule (`com.paragrav.nativebridge.AgyNative`):** MUST remain a top-level Kotlin `object AgyNative` with `@JvmStatic external fun ...` (never inside a `companion object`, which breaks `libagy_native.so`). Exact 10 native methods: `nativeSha256File`, `nativeKillOrphanCores`, `nativePrepareEnvTree`, `nativeSafeUrl`, `nativeRedactLine`, `nativeLogRedact`, `nativeNormalizeRemoteUrl`, `nativeExtractInstanceId`, `nativeDispatch`, `nativeVersion`, plus `@JvmStatic fun isAvailable(): Boolean`.
2. **Static Boundary Annotations:** Cross-package static methods and fields use `@JvmStatic` (or `const val` / `@JvmField @Volatile`) and preserve exact signatures for reflection-based tests (`AgentNotificationManagerTest`, `AndroidBridgeSecurityTest`).

### 3.4 Cross-Package Public Contracts

#### A. Core & Runtime Subsystem (`com.paragrav.{core,runtime,shell,install,log,net,plugins,voice,util}`)
- **`CoreRuntimeState`**: `@Volatile @JvmField` `serverUrl`, `httpsPort`, `csrfToken`, `hubAuthSecret`, `lastError`, `restarting`, `readyGeneration`.
- **`CoreEnvironment` & `PhantomProcessGuard`**: Adaptive `GOMEMLIMIT`, conservative default build parallelism (`GOMAXPROCS=2`, `CARGO_BUILD_JOBS=2`, `MAKEFLAGS=-j2`, `CMAKE_BUILD_PARALLEL_LEVEL=2`, preserving explicit user overrides), best-effort Android 12+ Phantom Process Killer override via Shizuku `rish` (when `rish` and `rish_shizuku.dex` are present), and actionable `exit code 137` (`SIGKILL`) recovery hints in `CoreProcessSupervisor`.
- **`CoreServerService`**: `ACTION_STOP_APP`, `ACTION_REPOST_NOTIFICATION`, `restartCore`, `cancelPendingProcessExit`, `ensureNotificationVisible`, `getBrowserCdpRouter`, `getWakeLockHolder`, `acquireWakeLease`, `pulseWakeLease`, `releaseWakeLease`, `hasActiveBackgroundWork`, `hasActiveStreamingWork`.
- **`CoreServiceLauncher`**: `start(Context)`, `stop(Context)`.
- **`WakeLockHolder`**: Lease constants (`LEASE_CORE_STARTUP`, `LEASE_FOREGROUND`, `LEASE_AI_STREAM`, `LEASE_TUNNEL_ACTIVITY`, `LEASE_GATEWAY_REQUEST`, `LEASE_DAEMON_TASK`, `LEASE_VOICE*`, `LEASE_REMOTE_DESKTOP`, `LEASE_SIDECAR_SSE`), clamped timeout constants, `acquireLease`/`pulseLease`/`releaseLease`/`releaseAll`/`shutdown`/`pruneExpired`.
- **`AgentNotificationManager`**: `ACTION_OPEN_AGENT_NOTIFICATION`, `EXTRA_AGENT_*`, `PermissionRequestStrategy`, `ensureChannelsForContext`, `hasNotificationPermission`, `resolvePermissionRequestStrategy`, `isVerifiedNotificationIntent`, `show`/`cancel`/`cancelByCascadeId`.
- **`RuntimeConfig` / `RuntimePaths` / `RuntimeManager` / `CoreInstaller`**: `httpsPort`, `getBinDir`, `getRuntimeDir`, `getAppDataDir`, `getCsrfToken`, `getHubAuthSecret`, `hasExtractedWebBundle`.
- **`CatalogueManager` / `VoiceBridge` / `ShizukuBridge` / `TcpKeepAlive` / `log.*` / `util.*`**: `listInstalledJson` (`hasHooks` detection), `installAsync`, `uninstall`, `VoiceBridge` STT/TTS lifecycle, `ShizukuBridge`, `TcpKeepAlive`, `LogRingBuffer`, `CommandHistory`, `CrashRecorder`, `LogRedactor`, `AppFileProvider`, `AtomicFileWriter`, `PathSafety`, `SensitiveDataRedactor`, `TrustedCoreOrigin`, `UriDispatcher`.

#### B. AI Gateway, Local AI, OAuth, Remote & Browser Subsystem (`com.paragrav.{ai,gateway,oauth,remote,browser}`)
- **`AiModelManager` & `CloudCodeHybridProxy`**: `resolveGatewayPort`, `applyEnvironment`, `shouldUseLocalCloudCodeProxy`, `isHybridModeActive`, `getConfigJson`/`saveConfigJson`, `fetchModelsFromProvider`/`testProfileAndFetchModels`, `getProfileHealthJson`/`resetProfileHealth`, `transcribeAudio`, `LocalModelLoader`, `invalidateCoreCaches`, `shouldRestartCoreAfterFailedTransition`, `shouldRestartCoreForDirectToProxy`, `applyHybridTransitionOrNeedsRestart`.
- **`LocalLlmManager` / `LiteRtLm*` / `LocalModelStore` / `HuggingFaceCatalog`**: On-demand SHA-256-verified Google AI Edge LiteRT-LM (`0.20.1` + LiteRT `2.4.1` + Google Tensor / Qualcomm Hexagon / MediaTek NeuroPilot NPU runtimes under `$HOME/litert_runtime/lib/`), zero-dependency JNI bindings (`com.google.ai.edge.litertlm.LiteRtLmJni`), `LocalAcceleratorDetector` (`NPU -> GPU -> CPU` fallback), managed `$PREFIX/bin/llama-server` (`.gguf`), zero-copy `/storage/emulated/0/` model scan/registration (never deletes user files), and loopback `127.0.0.1:45272` OpenAI-compatible HTTP/SSE serving.
- **`SystemGatewayServer` / `AgentBrowserCdpRouter` / `AgentBrowserActivity`**: 64 MiB body limit, SSRF-guarded `LoopbackHttpProxy`, `:browser` process CDP router with vault-domain, paste, and file-input guards.
- **`OAuthManager` / `OAuthTokenStore` / `GoogleAccountManager` / `GoogleAccountPool`**: Unified + legacy token handling, `0600` multi-account vault, `enterLocalByokMode`, `resumeSavedAccountOrBeginAdd`, seamless active-token switching, redundant-poll disk-write suppression.
- **`RemoteDesktopManager` / `DirectRemoteClient` / `RemoteRelayServer` / `RemoteSessionHost`**: Dual-WebView **Android ⇄ Desktop** switcher supporting BOTH Google Cloud `$rpc` relay and account-free **BYOK-only Direct / LAN / Tunnel** mode (`DirectRemoteClient` raw TCP + SNI/HostnameVerifier TLS reverse proxy behind loopback `127.0.0.1:45262`, deterministic secret-free `direct-<12-hex>` IDs with private pairing token storage in `SharedPreferences`, live `/__paragrav_remote_info` reachability probing without Google OAuth, and `remote_token` log redaction).

#### C. UI, Themes, Bridges & WebView Subsystem (`com.paragrav.{bridge,theme,ui}`)
- **`MainActivity`**: Foreground/remote workspace coordination, audio/notification permission flows, splash dismissal, preserved `@Volatile` `remoteSessionHost`/`remoteDesktopShowing` fields, and `NativeSheetRouter` lifecycle wiring (registering all 5 native sheets, Back-press priority dismissal, live theme refresh, `onDestroy` cleanup via `dismissAll(animated = false)`, and `agy:native-sheet-closed` WebView refresh dispatch).
- **`com.paragrav.ui.sheets` (Zero-Bloat Native Bottom Sheets)**: Pure Android Framework API 34 + `kotlin-stdlib` sheet engine (ZERO AndroidX/Material/Compose) verified by `NativeBottomSheetTest` and `NativeSheetRouterTest`:
  - **`NativeSheetTheme`**: Light (`#FBF9F7`), Dark (`#131314`), and Ambient Glass Night/Light palette resolution from `ThemeManager` + `AmbientThemePrefs`.
  - **`NativeBottomSheet` (`NativeSheetHandle`)**: 60/120Hz modal bottom sheet with grab handle pill, 1:1 `rawY` finger-tracking drag-to-dismiss powered by `TouchMotionHelper` + `TouchHapticsPrefs`, GPU hardware-layer `PathInterpolator(0.22f, 1f, 0.36f, 1f)` animations, scrim/Back dismissal, nav-bar/cutout/IME inset handling, and reusable card/button/badge/toggle/tab/progress view builders.
  - **`NativeSheetRouter` (`SheetHostContext`)**: Canonical 5-sheet router (`app_updates`, `google_accounts`, `catalogue`, `remote_desktop`, `ai_models`) with alias normalization, active-sheet tracking, Back handling, theme refresh, and `onStateChanged` callbacks.
  - **5 Registered Native Sheets (3 auto-delegated on Android + 2 full-parity lazy-CSS WebView modals)**: `NativeUpdatesSheet` (`AppUpdateManager`), `NativeAccountsSheet` (`GoogleAccountManager` + `OAuthManager`), and `NativeRemoteSheet` (`RemoteDesktopManager` + `RemoteSessionHost`) auto-delegate natively on Android with 1:1 feature parity (`app_updates`, `google_accounts`, `remote_desktop`); `NativeCatalogueSheet` (`CatalogueManager`) and `NativeAiModelsSheet` (`AiModelManager` + `LocalLlmManager` + `LocalModelStore`) remain registered on `NativeSheetRouter` while `catalogue` and `ai_models_menu` intentionally open the full-featured lazy-CSS WebView modals on Android so advanced workflows (Hybrid Orchestrator, 464-model filter/toggle, custom HTTP headers, PBKDF2-AES export/import, Hugging Face Local AI catalog, 18 curated plugins / 48 skills / 29 MCP servers / 15 categories / ConnectRPC variable forms) stay 100% intact without cold-start CSS overhead.
- **`KeepScreenOnPrefs`**: In-memory cached `keep_screen_on` driving `FLAG_KEEP_SCREEN_ON`, synced with **Settings ➔ General ➔ Screen ➔ Keep Screen On** and Voice Mode.
- **`AndroidBridge`**: **143** `@JavascriptInterface` methods (80 stock + 1 `performTouchHaptic` + 1 `reloadApp` + 5 Local AI LiteRT-LM/storage methods + 6 In-App Updater methods + 2 Native Bottom Sheet methods + 2 Persistent Client Storage + 1 Full-Screen Account + 7 CommandCode Account (`getCommandCodeAccounts`, `beginCommandCodeLogin`, `importCommandCodeAuthFile`, `switchCommandCodeAccount`, `removeCommandCodeAccount`, `disconnectCommandCode`, `syncCommandCodeQuota`) + 6 OpenCode Account + 8 xAI Account (`getXaiAccounts`, `beginXaiOAuthLogin`, `openXaiConsole`, `addXaiApiKey`, `switchXaiAccount`, `removeXaiAccount`, `saveXaiBillingConfig`, `syncXaiQuota`) + 6 ChatGPT Account (`getChatGptAccounts`, `beginChatGptOAuthLogin`, `addChatGptApiKey`, `openChatGptConsole`, `switchChatGptAccount`, `removeChatGptAccount`) + 5 Claude Account (`getClaudeAccounts`, `addClaudeApiKey`, `openClaudeConsole`, `switchClaudeAccount`, `removeClaudeAccount`) + 1 BYOK profile usage (`fetchAiProfileUsageAsync`) + 10 Dual-Engine OpenCode Switcher methods (`getEngineStatus`, `switchEngine`, `installOpenCodeBinary`, `cancelOpenCodeInstall`, `importOpenCodeBinary`, `syncOpenCodeConfig`, `getOpenCodeDiagnostics`, `uninstallOpenCodeBinary`, `checkOpenCodeUpdate`, etc.); zero overloads) + native-only getters. Native sheets registered: **6** canonical sheets (`app_updates`, `google_accounts`, `catalogue`, `remote_desktop`, `ai_models`, `engine`).
- **`com.paragrav.update.AppUpdateManager`**: Zero-dependency GitHub Releases in-app updater (`Comzvy/Paragrav`, ETag `If-None-Match` caching, SemVer + pre-release toggle, strict GitHub HTTPS host/redirect allowlist, HTTP `Range` resumable download into `cacheDir/updates/`, fail-closed size/SHA-256/`packageName` verification, and explicit user-initiated system installer launch via `AppFileProvider`).
- **`com.paragrav.theme.*`**: 9 theme classes (`ThemeColors`, `ThemePrefs`, `ThemeResolver`, `ThemeManager`, `ThemeController`, `ActivityPainter`, `WebViewPainter`, `AmbientThemePrefs`, `LauncherIconSwitcher`) synchronized with Paragrav Light/Dark/System & Ambient Glass palettes, `data-agy-custom-theme` passthrough, isolated `LauncherTrampolineActivity` (`LauncherDarkActivity` / `LauncherLightActivity`) splash trampolines so `MainActivity` remains the sole live task root for non-destructive icon switching on `onStop()` and background `onConfigurationChanged()`.
- **`TouchMotionHelper` & `TouchHapticsPrefs`**: Pure touchscreen motion/physics helpers (`rubberBand`, `shouldCommitGesture`, `settleDurationMs`, `attachTactilePress`, API 30+ `WindowInsetsAnimation.Callback` IME tracking) and native **Settings ➔ General ➔ Touch & Haptics ➔ Touch Vibration**.

---

## 4. Windows 11 Desktop Host (`desktop/`) — Architecture & Contracts

Module `desktop/go.mod` (`module paragrav-desktop`, Go `1.26.0`, using `github.com/wailsapp/go-webview2`, `golang.org/x/sys`, and local `replace agy => ../go` to share `agy/pkg/byok`). Comprises **82** main files and **33** test files across 12 packages (`+ assets`).

### 4.1 Startup & Teardown Lifecycle

- **Startup order (`StartAppWithHooks`):** `Paths/Prefs & SingleInstance` → `Gateway (:45260)` → `LocalAI (:45272)` → `Catalogue` → `Core Supervisor (:45257, or Standalone fallback)` → `Bridge Dispatcher (145 methods)` → `Workbench Front-Door (:45259)` → `Win32/WebView2 Navigation` (replacing instant frame-0 theme-matched splash).
- **Teardown order (`App.Stop`):** `EventHub` → `RemoteHost` → `Workbench` → `Core` (Job Object kill, zero orphan `language_server.exe`) → `LocalAI` (Job Object kill, zero orphan `llama-server.exe`) → `Gateway` → `KeepScreenOn` release → `Prefs` atomic save → secret-free `<LogsDir>/desktop-runtime.json`.

### 4.2 Desktop Package Matrix

| Package (`desktop/...`) | Role & Key Contracts |
| :--- | :--- |
| **`cmd/paragrav-desktop`** | Entry point (`main.go`, `app.go`, `console_windows.go`): CLI flags (`--data-dir`, `--web-dir`, `--core-bin`, `--install-core`, `--port`, `--core-port`, `--gateway-port`, `--localai-port`, `--no-core`, `--headless`, `--native-titlebar`, `--allow-multiple-instances`, `--theme`, `--devtools`, `--screenshot`, `--screenshot-delay-ms`, `--exit-after-screenshot`, `--url-path`, `--version`), parent console attachment for `-H=windowsgui` CLI invocations, tray action routing. |
| **`assets`** | Embedded `paragrav.ico`, frame-0 `splash.html`, built-in `standalone.html` chat UI, `desktop-bridge.js`, `desktop-ergonomics.{js,css}` (38px integrated titlebar, 24px status bar, keyboard shortcuts, Escape modal dismissal, panel resizers, mobile-touch scrubber). |
| **`internal/config`** | Isolated `%LOCALAPPDATA%\Paragrav` (`PARAGRAV_DATA_DIR` / `--data-dir`) directory layout with owner-only Windows ACLs on secret dirs (`config/`, `logs/`, isolated core state dir), non-overlapping loopback `PortPlan`, per-boot 256-bit `SessionTokens`, atomic `desktop-prefs.json`. |
| **`internal/contracts`** | Shared interfaces (`Win32Host`, `WindowController`, `NotificationHistory`, `CoreSupervisor`, `GatewayService`, `LocalAIService`, `CatalogueService`, `RemoteHostService`, `BridgeDispatcher`, `WorkbenchService`). |
| **`internal/core`** | 5-tier `language_server.exe` discovery (`--core-bin`, saved prefs, `%LOCALAPPDATA%\Paragrav\core\v2.43.1\`, `<exeDir>\core\`, host Antigravity install), PE/NSIS `.7z` extractor (`--install-core`, also extracts `agy-desktop-rtc.exe` and `agy-desktop-helper.exe`), isolated onboarding seeding (`config/AGENTS.md`, `config.json`), dynamic flag probing, Windows Job Object supervision (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`), automatic Standalone fallback. |
| **`internal/gateway`** | Loopback System & AI Gateway (`127.0.0.1:45260`): embeds `agy/pkg/byok.HybridProxyServer` on `/cloudcode/k<32-hex>/*` (per-boot SHA-256 derived path token authentication), pure-BYOK/Local AI router (`/v1/*`, `/v1beta/*`, `/models`, `/chat/completions`, `/messages`), SSRF-guarded CONNECT/HTTP forward proxy with idle timeouts, PowerShell/`cmd` system handlers, and opt-in BYOK-only-ready Direct/LAN `RemoteHost` (`0.0.0.0:45263`, fallbacks `45265`/`45267`, 64-hex pairing token via `X-Paragrav-Remote-Token` or `HttpOnly; SameSite=Strict` cookie, Host/Origin validation, authenticated `/__paragrav_remote_info`, `X-Paragrav-Client: android-direct` HTML rewrite & separate client tracking). |
| **`internal/localai`** | Windows display registry + CUDA/Vulkan/OpenCL DLL + cached `nvidia-smi` GPU/VRAM telemetry, official Windows x64 `llama.cpp` CUDA/Vulkan/CPU installer (`%LOCALAPPDATA%\Paragrav\bin\llama-cpp\`), Ollama auto-discovery (`127.0.0.1:11434`), headless **Strata** engine installer/discovery/supervisor (`strata-control` + `q4_lite`/`nemochonk`/`hy4` under `%LOCALAPPDATA%\Paragrav\bin\strata\`, SHA-256 fail-closed, `127.0.0.1:8080`, `--api-key-env STRATA_API_KEY`), Hugging Face `.gguf` catalog & downloader, Job Object `llama-server.exe` supervisor (`127.0.0.1:45272`) with idle auto-unload and on-demand auto-start. |
| **`internal/catalogue`** | Isolated skills/plugins/MCP manager with 15-category auto-detection, zip-bomb & trusted-host download guards, and atomic secret-redacted `mcp_config.json`. |
| **`internal/bridge`** | **145-method** constant-time token-gated dispatcher (96 Android-parity + 15 Windows desktop shell/pref/notification/remote-host methods + 12 OpenCode methods + 22 xAI/CommandCode/ChatGPT/Claude methods), 26-callback SSE `EventHub` (including `__onAgChatGptLoginResult` and `__onAgClaudeLoginResult`), `GoogleAccountVault`, remote URL normalizer & deterministic `DirectInstanceIDFromURL` (`direct-<12-hex>`). |
| **`internal/opencode`** | Optional OpenCode dual-engine runtime: 5-tier `opencode.exe` discovery, official GitHub Releases downloader / local `.exe` import with SHA-256 + zip-slip protection (`engines/opencode/`), Windows Job Object (`KILL_ON_JOB_CLOSE`) supervisor (`opencode serve --hostname 127.0.0.1 --port 45273`), and non-destructive `opencode.json` BYOK/Local AI/**MCP** sync (`{env:PARAGRAV_GATEWAY_TOKEN}`, `mcp_config.json` ↔ `opencode.json`, plus `/__paragrav_engine/*` workspaces, Skills & Rules, Context Handoff, read-only Plugins/LSP). |
| **`internal/workbench`** | Loopback HTTP front-door (`127.0.0.1:45259`, fallbacks `45263`/`45265`): serves `web/` with boot/bridge/ergonomics injection, `/__paragrav_bridge/*`, `/__paragrav_events` SSE, `/__paragrav_health`, `/__paragrav_standalone`, ConnectRPC & `/connect-websocket` reverse proxy, loopback sidecar proxy. |
| **`internal/win32`** | Native Win32 HWND + Edge WebView2 (`go-webview2`): Per-Monitor V2 DPI, Option A unified 38px DWM frameless chrome (rounded corners, 1px themed border, Aero Snap) or Option B `--native-titlebar`, `RegNotifyChangeKeyValue` live theme watcher, persistent tray & context menu, HWND-owned Explorer pickers, Action Center notifications, WebView2 navigation/popup guards, `SingleInstance` mutex, `HeadlessHost` for `--headless` and automated tests. |

---

## 5. Native Engine (`rust/`) — Workspace & CLI/FFI Contracts

Workspace root `rust/Cargo.toml` (`edition = "2021"`, `resolver = "2"`, **0 external crates.io dependencies**, `opt-level = "z"`, `lto = true`, `codegen-units = 1`, `panic = "abort"`, `strip = true`) plus `rust/.cargo/config.toml` (`-C target-cpu=generic -C target-feature=-lse`). See [`rust/README.md`](../rust/README.md) for detailed build commands.

| Crate | Kind | Target Output | CLI / FFI Contract |
| :--- | :--- | :--- | :--- |
| `agy-common` | `rlib` | Internal shared lib | 64B-chunked `Sha256`, bounded 16 MiB / 8 KiB binary probe + prefix/shebang rewriter, depth-bounded (`<=64`) JSON helpers |
| `agy-daemon` | `bin` | `env/overlay/bin/agy-daemon` (`aarch64-linux-android`) | `start [-f\|--foreground]`, `stop`, `restart`, `status`, `add\|list\|remove\|clear`, `task add\|list\|remove\|pause\|resume\|run-now\|logs`, `--daemon-child` (`poll(2)`+`inotify`+`pipe2` 0-idle-wakeup loop) |
| `agy-fix-paths` | `bin` | `env/overlay/bin/agy-fix-paths` (`aarch64-linux-android`) | `[OPTIONS] [PATH...]`, `-h\|--help`, `-V\|--version`, `--` (exit 0 / 2 unknown flag) |
| `agy-notify` | `bin` | `env/overlay/bin/agy-notify` (`aarch64-linux-android`) | `post [-t\|--title] [-s\|--subtitle] [-m\|--message] [--tag]`, `cancel [-t\|--tag] <tag>`, `list` |
| `agy-upgrade` | `bin` | `env/overlay/bin/agy-upgrade` (`aarch64-linux-android`) | `backup [--exclude-secrets\|--include-secrets] [dest.tar.gz]`, `restore [--yes] [--include-shell-startup] [src.tar.gz]`, `apply\|install <apk>`, `list`, `status` |
| `libagy_native` | `cdylib` | `app/src/main/jniLibs/arm64-v8a/libagy_native.so` | 10 exact `Java_com_paragrav_nativebridge_AgyNative_*` JNI exports matching `object AgyNative` |
| `liblse-compat` | `cdylib` | `modules/core/glibc/liblse_compat.so` (`#![no_std]`) | `.init_array.00101` constructor + `sigaction` interposer, raw AArch64 `svc #0` syscalls, LSE/LRCPC/LRCPC2/DotProd/RDM/FCMA SIGILL emulation |
| `agy-patcher` | `bin`+`lib` | Host & `env/overlay/bin/agy-patcher` | 12 fail-closed AArch64 Go ELF patches (`--verify`, `--dry-run`, `--allow-missing`, `--manifest`, `--skip-gates\|--no-bypass`) |
| `agy-core-kit` | `bin`+`lib` | Host & `env/overlay/bin/agy-core-kit` | Streaming gzip/tar extractor, ELF64/AArch64 validator, SHA-256 checker, runtime assembler, schema-1 manifest builder/verifier, `verify-pipeline` |

---

## 6. Platform CLI & Shared BYOK Module (`go/`)

Module `go/go.mod` (`module agy`, `go 1.22`, **0 external dependencies**). Compiled with `CGO_ENABLED=0 -trimpath -ldflags="-s -w"`; on-device Android binaries use `GOOS=linux GOARCH=arm64 GOARM64=v8.0`.

- **Shared Public Package (`go/pkg/byok`):** Exposes Paragrav's BYOK config store, **13-provider** catalog (including `chatgpt` for official "Sign in with ChatGPT" OAuth 2.0 + PKCE / OpenAI API key and `openai_responses` wire protocol for `/v1/responses`), `HybridProxyServer`, profile health/failover, Local AI context compaction & `maxMessageTokens` floor enforcement, proto3 JSON Schema type normalization, `ai_telemetry_v1.json` 30-day AI usage telemetry store (`internal/byok/telemetry.go` with secret redaction, `/telemetry`, `/telemetry?raw=1`, and `/telemetry/reset` loopback endpoints), and `agy-byok-bundle-v1` crypto (`PBKDF2-SHA256` + `AES-256-GCM`) to both `go/cmd/agy-byok-proxy` and `desktop/internal/gateway`.

- **AI Telemetry & Observatory:**
  - **Persistence & Schema:** Cross-platform 30-day persistent JSON store `ai_telemetry_v1.json` (Android `$HOME/logs/ai_telemetry_v1.json`, Go sidecar/Desktop `<configDir>/ai_telemetry_v1.json`, mode `0600`) with 48h hourly buckets, 30-day daily buckets, and up to 1000 recent request records. Secret redaction strips `Bearer`, `sk-`, `AIza`, `ya29.`, `gsk_`, `xai-`, `hf_`, `r8_`, `x-goog-api-key`, `api_key`, and query tokens before persistence.
  - **Telemetry Engine v2 (`go/internal/byok/telemetry.go` + `app/src/main/kotlin/com/paragrav/ai/AiTelemetryStore.kt`):** Supports extended ranges (`15m`, `hour`, `6h`, `day`, `week`, `month`), **Smart Context SLO** (`sloMode`: `"smart"` scales latency thresholds with prompt length so large-context prompts stop triggering false-positive degradation, vs `"strict"` legacy 5s/8s), honest speed metrics (`decodeTokPerSec`, `prefillTokPerSec`, `itlMs`, `isShortBurst`, `uncachedInputTokens`), FinOps model pricing catalog + custom per-model rate overrides (`prices`) + cache ROI savings (`cacheSavingsUsd`, `prefillSavedMs`), SSE thinking/finishReason phase capture (`reasoningTokens`, `thinkingMs`, `finishReason`), `net/http/httptrace` network timings (`dnsAuthMs`, `uploadQueueMs`), `p99Ms`, `contextHistogram`, 7×24 `punchcard`, `errorTaxonomy`, `uptimeSlots`, period-over-period `delta`, per-entity `efficiencyScore`, and automated FinOps/SLO `insights`.
  - **Token-gated Bridges:** `getAiTelemetry(token, queryJson)` and `resetAiTelemetry(token)` are constant-time token-gated on Android (`AndroidBridge.kt`, 143 methods) and Desktop (`BridgeDispatcher`, 145 methods), aggregating Kotlin/Google CloudCode, GenAI/BYOK/Local, and Go sidecar `/telemetry?raw=1` payloads without mutations. Observatory v2 reuses existing token-gated profile health/test/usage, AI config (`getAiConfig`), and Local AI (`getLocalLlmState`) bridges with zero bridge method expansion.
  - **WebView Observatory UI (`web/src/patches/gemini_ui/telemetry_charts.js` + `telemetry.js`):** Header status dot in the Model sheet, redesigned Mobile Quick Pulse sheet (1h/24h/7d/30d range segment, unified Filters sheet, Smart Context SLO banner, Decode/Prefill/ITL speed card, 4-segment Tokens & Thinking card, Cost + cache savings card, interactive scrubber Throughput & TTFT chart, top-5 Recent Traces deep-linking to Traffic inspector), and full-screen hybrid Observatory with 6 tabs (**Overview**, **Tokens & Cost**, **Traffic** with search/chips/sort and 5-stage Gantt waterfall, **Compare** with Speed/Latency & Cost/Speed Pareto scatter + multi-line speed + 30-day heatmap / 7×24 punchcard, **Status & Failover** with live cooldown countdown, Ping Test, Provider Balance Sync, Clear/Reset Health, and failover switch log, **Local AI** hardware/VRAM/backend monitor), `Linear | Log | 100%` + `Trim Idle` chart controls, adaptive Desktop Bento grid (`>= 960px`), keyboard shortcuts (`1–6`, `Space`, `/`, `Esc`), `Report MD`/`JSON`/`CSV` export (formula-injection guarded, up to 1000 recent rows), and Light/Dark/System + `data-agy-custom-theme` parity without `:has()`.

| Binary (`go/cmd/*`) | Internal Package | Target Platforms | Role & Contract |
| :--- | :--- | :--- | :--- |
| `cmd/agy-svc` | `agy/internal/{byok,envkit,pkgmgr,iobus,runner}` | Android `linux/arm64` (`env/overlay/bin/agy-svc`) + Host | Unified multicall Go service binary sharing a single Go runtime (`byok`, `env`, `pkg`, `bus`, `runner`); replaces the 4 separate on-device Go binaries (`-62.4%` / `-13.19 MiB` in `env/overlay/bin/`). `PkgInstaller` creates runtime symlinks/wrappers (`agy-pkg`, `pkg`, `agy-env`, `agy-system`, `agy-logs`, `termux-clipboard-{get,set}`, `agy-bus`, `agy-runner`) on device |
| `cmd/agy-byok-proxy` | `agy/internal/byok` | Host (`windows`/`linux`/`darwin` x `amd64`/`arm64`) | Zero-Node Desktop Companion Hybrid BYOK Proxy (`import`, `start`, `models`, `export`, `launch`, `remote`, flag-only daemon mode), `M1500..M1650`, SSE translation |
| `cmd/agy-build` | `agy/internal/builder` | Host + Android `linux/arm64` | Master APK/web/env/upstream builder producing `dist/paragrav.apk` (`dist/paragrav-dev.apk` for `--dev`): `apk`, `rust`, `config`, `stage`, `align`, `sign`, `verify`, `env`, `web [build\|patch-main --diagnose]`, `upstream [check\|diagnose\|sync\|watch\|evaluate]` |
| `cmd/agy-pkg` | `agy/internal/pkgmgr` | Standalone CLI (bundled via `agy-svc pkg`) | Native Bionic package manager (14 commands + apt compat flags), native `ar`/Release/`vercmp`/resolver/fail-closed `tar`. `pkg update` verifies signed `InRelease` with `gpgv` and the bundled Termux keyring before trusting hashes |
| `cmd/agy-env` | `agy/internal/envkit` | Standalone CLI (bundled via `agy-svc env`) | System diagnostics (`agy-system`), log viewer (`agy-logs`), Gateway HTTP clipboard (`termux-clipboard-{get,set}`) |
| `cmd/agy-bus` | `agy/internal/iobus` | Standalone CLI (bundled via `agy-svc bus`) | IO event bus (`split`, `fifo-listen`, `fifo-write`, `publish`, `sink`, `notify-tray`, `broadcast-url`) with FUSE-safe FIFO redirection |
| `cmd/agy-runner` | `agy/internal/runner` | Standalone CLI (bundled via `agy-svc runner`) | Standalone core supervisor (`prepare`, `start`, `stop`, `probe`, `e2e`) |
| `cmd/agy-test` | `agy/internal/testrunner` | Host + Android `linux/arm64` | Unified verification gate (TLS cert 30d/60d check, `upstream` lockfile consistency check, workspace tests, Kotlin/JVM fail-closed skip accounting, web/env/pkg/byok-proxy smoke gates) |
| `cmd/agy-fix-paths` | `agy/internal/fixpaths` | Android `linux/arm64` (`env/overlay/bin/agy-fix-paths`) + Host | Go port of prefix & `/usr/bin/env` shebang rewriter (bounded 16 MiB / 8 KiB NUL probe, atomic temp+rename) |
| `cmd/agy-notify` | `agy/internal/notify` | Android `linux/arm64` (`env/overlay/bin/agy-notify`) + Host | Go port of Android notification CLI (`post`, `cancel`, `list`, `rish` + symlink-safe icon staging) |
| `cmd/agy-upgrade` | `agy/internal/upgrade` | Android `linux/arm64` (`env/overlay/bin/agy-upgrade`) + Host | Go port of safe backup/restore/in-place APK upgrade manager (stdlib `tar`/`gzip`, secret exclusions, pure tar validator) |
| `cmd/agy-patcher` | `agy/internal/patcher` | Android `linux/arm64` (`env/overlay/bin/agy-patcher`) + Host (`go/bin/agy-patcher`) | Go port of all 12 fail-closed AArch64 ELF binary patches + `pclntab`/PIE scanner (`--verify`, `--dry-run`, `--manifest`, `--skip-gates`) |
| `cmd/agy-core-kit` | `agy/internal/corekit` | Android `linux/arm64` (`env/overlay/bin/agy-core-kit`) + Host (`go/bin/agy-core-kit`) | Go port of archive detector, stdlib `tar`/`gzip` extractor, ELF64/AArch64 validator, runtime assembler, schema-1 manifest builder/verifier, `verify-pipeline` |
| `cmd/agy-daemon` | `agy/internal/daemon` | Android `linux/arm64` (`env/overlay/bin/agy-daemon`) + Host | Go port of background scheduler (cron, delay, interval, file-watch, battery, GitHub, loopback webhook server, `flock` `tasks.json`, timeout watchdog) |
| `cmd/agy-sync-meta` | `agy/internal/syncmeta` | Host (CI) | Go port replacing the removed `.github/scripts/sync_meta.py` (`--check`, updates `site/index.html`, `site/release-meta.json`, `docs/ARCHITECTURE.md`) |
| `cmd/agy-release-notes` | `agy/internal/releasenotes` | Host (CI) | Go port replacing the removed `.github/scripts/release_notes.sh` (GitHub Release body generator with RC rollup & SHA-256 verification block) |

### 6.1 Architectural Decision on `app/src/main/assets/remote/byok-proxy.mjs`

- `app/src/main/assets/remote/byok-proxy.mjs` is retained as a static asset so Android Mode A (`RemoteByokCoordinator`) can push one portable script over `WriteFile` RPC to any user's desktop OS without bundling 4+ OS/arch binaries in the APK.
- `go/cmd/agy-byok-proxy` provides the zero-Node native Companion CLI with full `agy-byok-desktop-state-v1`, `agy-byok-bundle-v1`, and `/health` / `/cloudcode/*` wire parity.

---

## 7. Shared `web/` Ownership & Asset Accounting

Both Android WebView and Windows 11 Desktop WebView2 render the same `web/` workbench:

| Category | Paths in `web/` | Layer | Status |
| :--- | :--- | :--- | :--- |
| **Proprietary Upstream Google Assets** *(read-only, never edited directly)* | `main.js` (15.82 MB), `compiled_tailwind.css` (480 KB), `google_signin.svg`, `diff_worker.js`, `audio_processor.js`, `page_agent_bundle.js`, `page_facade_bundle.js`, `prism_bundle.js`, `antigravityActionRequired.mp3`, `antigravityCascadeDone.mp3`, `i18n/` (30 locales, Paragrav-branded), `prism/` (179), `symbols-icons/` (316), `voices/` (27), `workers/` (4) | Upstream `v2.43.1` static copy | Copied verbatim (`i18n/` branded to Paragrav) |
| **Custom WebView UI, Themes & Touch Gestures** | `index.html`, `dark.png`, `light.png`, `jetbox.css`, `src.manifest`, `opencode/{index.html,styles.css,api.js,markdown.js,terminal.js,model-picker.js,extras.js,workspace-panel.js,app.js}` (seamless Paragrav shell matching exact Light/Dark/System/Ambient Glass tokens, floating capsule pill composer, push-drawers, mobile FABs, and Lite Motion, with full OpenCode feature parity adapted to Paragrav UI: Model Picker sheet with `Search models`/`Free` badges/`OpenCode Free` grouping/`Manage models`/`+ Connect an integration` API key + OAuth, dynamic agents & reasoning variants, slash commands, `@` file mentions, file/image attachments, question prompt cards, todo checklist dock, subagent child sessions, Undo/Redo/Fork/Share, Context Handoff Antigravity ↔ OpenCode, multi-project Workspace switcher, VCS branch/file status badges, SSE+PTY background resume guard, RTL/LTR isolation, Files/Search, Diff Viewer, File Preview, multi-tab PTY Terminal in the right side panel, and Engine/Appearance/BYOK/MCP/Skills & Rules/Plugins & LSP/`opencode.json` in Settings), `src/{boot,core,patches}/**` (18 modular patch groups / 121 fragments → 21 generated bundles covering Light/Dark/System & Ambient Glass theme parity with AI-working-gated ambient breathing, persisted **Lite Motion / Performance Mode** (`localStorage["paragrav.liteMotion"]`, `html[data-agy-perf="lite"]`, `window.__agLiteMotionEnabled` / `window.__agSetLiteMotionEnabled`, `ag-lite-motion-changed`, live toggle in Settings ➔ Appearance disabling blur readbacks & decorative animations and trimming GPU-only transitions to `<= 90ms`), 100vw push-drawers, `v2.43.1` sectioned Settings `Preferences`/`Agent`/`System` with inline `Catalogue` & `Remote` screens, native Android sheet auto-delegation via `Android.openNativeSheet(token, sheetId)` with lazy modal CSS + seamless Windows Desktop / Remote Control JS fallback for `app_updates`, `google_accounts`, and `remote_desktop` while `catalogue` and `ai_models_menu` open their full-featured WebView modals with lazy modal CSS injected only on first open, `media_zoom/*` full-resolution gallery lightbox (preserving true full-res URLs across thumbnail-backed `input-attachment` and `user-message-media-scroll` strips) + inline pinch-zoom with PDF exclusion, `voice_input/*`, `startup_ready/*`, `ai_models_menu/local_hf.js`, `web_optimizations/{touch-gestures,mobile-ux,taps,gpu,viewport,search-clear}.js` two-phase passive-first compositor-friendly scrolling, cached touch metrics with zero `touchstart` reflows, deferred scroll-slop tap highlights, safe `content-visibility: auto`, and opaque anti-flash modal shields; zero `:has()`) | Shared Web UI & Touch UX | Verified with `node --check` & zero `:has()` CSS gate |
| **Web Bundler & Non-Destructive `main.js` Patcher** | `go/cmd/agy-build web [build\|patch-main --diagnose]` writing into gitignored `web/generated/**`; wraps every `patches/*.js` IIFE in a `__AG_RUN_PATCH__` fault boundary (`window.__AG_PATCH_STATUS__`, Safe Mode `?safeMode=1` / `sessionStorage.ag_safe_mode` cosmetic bypass, and `__AG_CREATE_GUARDED_OBSERVER__` circuit breaker from `boot/custom-elements-guard.js`) | Web bundler & runtime isolation | Deterministic, idempotent, fail-closed, runtime-isolated |

---

## 8. Static & Non-Code Runtime Assets

- **Licensing & config:** `LICENSE`, `NOTICE`, `LICENSES/` (5 texts), `config/app.env`, `config/upstream.lock.json` *(single source of truth for upstream Antigravity version, build ID/tag, download URL, archive/pristine/patched SHA-256 digests, verified by `agy-build upstream check` and `agy-test --only upstream`; tracked automatically every 6 hours by `.github/workflows/upstream-watch.yml` against Google's official Antigravity Hub auto-updater manifests with automated 12-binary + 39-web patch evaluation, PR creation, or diagnostic issue reporting)*, `config/AGENTS.md`, `docs/assets/{logo.png,logo_dark.png}`
- **Core glibc & pristine Linux ARM64 binary (`v2.43.1` / `2.43.1-4643048328658944`, `go1.28-20261211-RC00`):** `modules/core/glibc/` (11 ELF `.so` + `etc/*`), `modules/core/certs/ca-certificates.crt`, `modules/core/seed/` (4 files), `modules/core/spec/` (4 files), `modules/core/shims/` (10 POSIX exec wrappers); `modules/core/pristine/language_server.tar.gz` *(gitignored, hydrated with SHA-256 verification)*:
  - `language_server.tar.gz` archive SHA-256: `cf1295e1998ccfa95b4bea2394e9e72b99b73e4c96ca0f389a3c56a4616f034d`
  - Pristine `language_server`: `268,063,720` bytes, SHA-256 `06ba5d8493a5a6f120c7eb5a91bc2b4879a1c4c2aae8453d38464eac9477a7eb`
  - Patched full (`TargetSHAFull`): SHA-256 `f7bd4d5eae1c4b2f25a1e441fd425eff8efd23ba3645fb0736755904514f8c05`
  - Patched `--skip-gates` (`TargetSHANoBypass`): SHA-256 `30942427847660e09fde55c0d341e979090f7b85907e935d47dc87c24352b105`
- **Android Bionic bootstrap & overlay:** `env/packages/git.deb`, `env/overlay/etc/`, `env/overlay/lib/libparagrav-exec.so`, `env/overlay/lib/libtermux-exec.so`; `env/bootstrap/bootstrap-aarch64.zip` *(gitignored, hydrated with SHA-256 verification)*
- **Prebuilt JNI & companion script:** `app/src/main/jniLibs/arm64-v8a/libagy_native.so`, `app/src/main/assets/remote/byok-proxy.mjs`; `tools/{android.jar,r8.jar,debug.keystore}` *(gitignored, hydrated on demand)*
- **Build configs:** `.gitignore`, `.gitattributes`, `gradle.properties`, `settings.gradle.kts`, `build.gradle.kts`, `app/build.gradle.kts`, `desktop/go.mod`, `rust/Cargo.toml`, `rust/.cargo/config.toml`, `go/go.mod`, `README.md`.
