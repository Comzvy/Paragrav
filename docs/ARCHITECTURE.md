# Paragrav for Android — Polyglot Architecture & Contracts

This document is the authoritative architectural contract for **Paragrav** (`com.paragrav`, `v1.0.0` / `versionCode 1`, upstream `language_server` `v2.42.0` / `2.42.0-6194469217894400`, Go build tag `go1.28-20261211-RC00`), engineered in **Kotlin, Rust, and Go** with 100% behavioral, wire, port, security, and Gemini 2026 UI / custom theme parity, Paragrav 3D-faceted wing emblem iconography, dedicated loopback ports (`45257..45272`), on-device LiteRT-LM NPU/GPU/CPU + GGUF Local AI, and 1:1 finger-tracking touchscreen ergonomics.

---

## 1. Toolchain & Build Verification Matrix

Paragrav builds and verifies reproducibly across GitHub Actions CI (`ubuntu-24.04` in [`.github/workflows/build-and-release.yml`](../.github/workflows/build-and-release.yml)) and local Linux, macOS, Windows, or on-device ARM64 development hosts:

| Layer / Component | Required Toolchain | CI & Contributor Verification Command |
| :--- | :--- | :--- |
| **Rust Engine (9 crates)** | Rust stable (`aarch64-linux-android` + `aarch64-unknown-linux-gnu`), Android NDK `r26d`, `gcc-aarch64-linux-gnu` | `cargo test --manifest-path rust/Cargo.toml --workspace` |
| **Go Platform (7 packages)** | Go `1.22+` (`CGO_ENABLED=0`, `GOARM64=v8.0` for Android) | `(cd go && go vet ./... && go test -count=1 ./...)` |
| **Kotlin Android Host (176 main / 42 test suites)** | JDK 17 (or JDK 21 targeting `-jvm-target 17`), Kotlin `2.1.0`, Gradle `8.10.2` / AGP `8.7.3` | `./gradlew :app:testStandardDebugUnitTest` |
| **Android Packaging & API 24 Bytecode** | `aapt`, `zipalign`, `apksigner`, `tools/android.jar` (API 34), `tools/r8.jar` (`8.2.42`) | `(cd go && go run ./cmd/agy-build apk --gradle)` |
| **WebView Patches & Remote Proxy** | Node.js `v18+` (CI `ubuntu-24.04` / modern LTS) | `(cd go && go run ./cmd/agy-build web build)` + `node --check` on `web/generated/**/*.js` & `app/src/main/assets/remote/byok-proxy.mjs` |
| **Unified Verification Gate** | Go `1.22+`, OpenSSL, Rust, JDK 17+, Node.js | `(cd go && go run ./cmd/agy-test)` |

> **Hydrated Inputs:** Large pinned vendor inputs (`tools/android.jar`, `tools/r8.jar`, `env/bootstrap/bootstrap-aarch64.zip`, `modules/core/pristine/language_server.tar.gz`) are gitignored and hydrated automatically with SHA-256 verification by CI or local build steps. Local development signing defaults to `tools/debug.keystore`; release builds require an RSA-4096 keystore via `AGY_KEYSTORE_PATH` and fail closed on debug credentials.

---

## 2. System Topology, Ports & Security Invariants

```mermaid
flowchart LR
  UI["Kotlin Android Host (com.paragrav)\nWebViewHost · AndroidBridge · Gemini 2026 UI & Themes · TouchMotion · KeepScreenOn · SidecarAuthProxy"]
  CORE["Core Server (http://127.0.0.1:45257)\nPatched language_server + glibc + Rust liblse_compat.so"]
  GW["System & AI Gateway (http://127.0.0.1:45260)\nSystemGatewayServer · LoopbackHttpProxy · CloudCodeHybridProxy · BYOK"]
  LLM["Local AI (http://127.0.0.1:45272)\nLiteRT-LM NPU/GPU/CPU (.litertlm/.litert) + llama-server (.gguf)"]
  REM["Remote Relay (http://127.0.0.1:45262)\nRemoteRelayServer · $rpc Cloud Relay · RemoteByokLanServer"]
  CDP["Agent Browser CDP (http://127.0.0.1:45270)\nIsolated :browser WebView · DevToolsActivePort"]
  BIONIC["Bionic $PREFIX (ARMv8.0-A)\nPTY Bash · Go agy-pkg/agy-env/agy-bus/agy-runner · Rust agy-daemon/notify/fix-paths/upgrade"]

  UI <-->|"Loopback HTTP / WS (?wsTransport=3) + Per-Boot CSRF + Token-Gated JS Bridge"| CORE
  UI <-->|"HTTP / SSE + 0600 Gateway Token"| GW
  CORE <-->|"/cloudcode/* Hybrid Proxy + HTTP_PROXY"| GW
  GW <-->|"OpenAI-compat Loopback"| LLM
  CORE -->|"PTY Shell & Commands"| BIONIC
  UI <-->|"Dual-WebView Switcher"| REM
  CORE <-->|"CDP /devtools/browser/<secret>"| CDP
```

### 2.1 Port & Storage Contract (100% Parity)

| Service | Standard Port | Dev Port | Fallbacks / Constraints | Owner |
| :--- | :---: | :---: | :--- | :--- |
| Core (`language_server`) | `45257` | `45258` | Dynamic loopback fallback if occupied (avoiding `45258..45272` & legacy `45157..45172`) + 25ms process-alive ready guard + parallel Core/WebView boot & prewarmed HTML; standalone runner uses `45259` | Core & Runtime / Go Platform |
| System & AI Gateway | `45260` | `45261` | Fallbacks `45266`, `45268`, `0`; NEVER collides with `45262`/`45264` | AI & Gateway |
| Remote Desktop Relay | `45262` | `45262` | Fallback `45264`, `0` | Remote & Browser |
| Desktop BYOK Companion Proxy | `45269` | `45269` | Loopback `127.0.0.1:45269` (`--port 0` ephemeral in tests) | Go Platform / AI & Gateway |
| Agent Browser CDP Router | `45270` | `45271` | `GATEWAY_PORT + 10`; external Chrome priority `9222` | Remote & Browser |
| Local AI (`LiteRT-LM` / `llama-server`) | `45272` | `45272` | Configurable in `~/.gemini/config/local_llm_config.json`; supports `.litertlm`/`.litert` (NPU->GPU->CPU), `.gguf`, and zero-copy shared storage models | Local AI |
| Remote Desktop BYOK LAN Server | `0.0.0.0:0` | `0.0.0.0:0` | Opt-in Mode B only; per-session 64-hex constant-time path token | Remote & Browser |

### 2.2 Non-Negotiable Security & Platform Invariants

1. **`targetSdk = 28` / `minSdk = 24` / `compileSdk = 34`:** `targetSdk 28` is MANDATORY because Android 10+ W^X blocks `exec()` from `files/runtime/bin` if `targetSdk >= 29`.
2. **Loopback Isolation:** Core, Gateway, Remote Relay, CDP Router, and Local LLM bind strictly to `127.0.0.1`.
3. **Gateway Auth, Payload Limits & SSRF:** Per-boot `0600` 256-bit hex `logs/gateway.token` checked in constant time (`MessageDigest.isEqual`) on `/gateway*`, `/v1*`, `/v1beta*`, `/models*`, `/chat/completions*`, `/messages*`; non-empty browser `Origin` returns `403`; `SystemGatewayServer.MAX_BODY_BYTES = 64 MiB` (matching `CloudCodeHybridProxy`, `RemoteByokLanServer`, and `byok-proxy.mjs` for up-to-2000px composer images, returning HTTP `413 Payload Too Large` JSON on oversized fixed/chunked requests); `LoopbackHttpProxy` enforces SSRF checks across every resolved IP (IPv4 + IPv6).
4. **Env-Only Core CSRF:** Core CSRF token passes solely via `ANTIGRAVITY_SERVER_CSRF_TOKEN` (never CLI args).
5. **Token-Gated JS Bridges:** All mutating methods on `window.Android` (80 stock methods + 1 `performTouchHaptic(kind)` gesture haptic hook + 5 Local AI LiteRT-LM/storage methods = **86**; zero overloaded method names), `window.AgyRemoteBridge` (12 methods), and `SplashRetryBridge` (3 methods) validate the per-session 64-hex token in constant time (with `performTouchHaptic` strictly allowlisting short haptic kind tokens on the UI thread, and Touch Vibration / Keep Screen On preferences synchronized without adding extra `@JavascriptInterface` entries).
6. **Zero Secret Leaks & Sensitive Path Denylist:** `AppFileProvider.isSensitivePath` blocks `shared_prefs/`, `.gemini/agy-google-accounts.json`, `jetski-standalone-oauth-token*`, `.gemini/config/mcp_config.json`, `.gemini/config/local_llm_config.json`, `.gemini/antigravity-app`, `agy-backups/`, `.bash_history`, `logs/gateway.token`, `logs/agent_browser.state`, `logs/*.log`, `DevToolsActivePort`.
7. **ELF Page Alignment & ARMv8.0-A Hygiene:**
   - Bionic Rust/JNI (`aarch64-linux-android`): `PT_LOAD` aligned to `0x4000` (16 KiB), 0 ARMv8.1+ LSE atomics, `PT_GNU_RELRO` + `BIND_NOW`, non-exec `PT_GNU_STACK`, 0 `DT_RPATH`/`DT_RUNPATH`, Bionic-only `NEEDED` (`libc.so`, `libdl.so`, `libm.so`, `liblog.so`).
   - Go Android binaries (`GOOS=linux GOARCH=arm64 GOARM64=v8.0 CGO_ENABLED=0`): 0 LSE atomics, `PT_LOAD` aligned >= `0x4000`, static (0 `NEEDED`/`RUNPATH`).
   - Glibc runtime (`modules/core/glibc/*`, `liblse_compat.so`, patched `liblanguage_server.so`): `PT_LOAD` aligned to `0x10000` (64 KiB, multiple of 16 KiB), 0 `RPATH`/`RUNPATH`, non-exec stack, `PT_GNU_RELRO`; `liblse_compat.so` MUST have 0 LSE atomics and `NEEDED` restricted to glibc DSOs (`libc.so.6`, `libdl.so.2`).
8. **WebView Floor & CSS Safety:** Hard floor Android System WebView >= 119 (`WebViewCompatCheck`); zero `:has()` selectors in hand-written CSS (`web/jetbox.css`, `web/src/patches/**`).
9. **`:browser` CDP Safety Hardening (`com.paragrav.browser.*`):** Blocks agent CDP navigation/creation and sensitive page-session actions across all 16 canonical password manager vault domains (including regional hosts & subdomains), blocks agent paste shortcuts (`Ctrl+V`, `Meta+V`, `Shift+Insert`, `Paste`, Blink `paste*`) in `CdpWsInterceptor`, guards `DOM.setFileInputFiles` against sensitive app/system paths (OAuth tokens, vault JSON, `gateway.token`, `shared_prefs`, `/proc`/`/sys`/`/dev`, traversal, `file:`), and unloads closed tabs via `about:blank` to cleanly halt playing media.

---

## 3. Kotlin Android Host (`app/`) — Ownership & Cross-Package Contracts

### 3.1 Build Architecture & Zero-Bloat Dependency Policy

- **Dual-Path Compilation:**
  1. **Gradle (`settings.gradle.kts`, `build.gradle.kts`, `app/build.gradle.kts`, `gradle.properties`):** Standard AGP 8.7.3 + Kotlin 2.1.0, `jvmTarget = "17"`, reading `config/app.env` as the single source of truth for `standard` (`com.paragrav`, ports `45257`/`45260`) and `dev` (`com.paragrav.dev`, ports `45258`/`45261`) flavors.
  2. **CLI Builder (`go/cmd/agy-build`):** Supports both Gradle delegation (`--gradle`) and lightweight direct `kotlinc` + `tools/android.jar` + `tools/r8.jar` + `aapt2`/`apksigner` assembly.
- **Zero-Bloat Policy:** `app/build.gradle.kts` depends ONLY on `org.jetbrains.kotlin:kotlin-stdlib:2.1.0` and Android Framework API 34 (`android.useAndroidX=false`). No AndroidX, Material Components, or Compose runtime bloat.
- **Required `com.paragrav.BuildConfig` Fields:** `APPLICATION_ID`, `PORT`, `PORT_DEV`, `GATEWAY_PORT`, `CORE_VERSION`, `APP_VERSION_NAME`, `APP_VERSION_CODE`, `OAUTH_SCHEME`, `APP_NAME`, `MIN_API`, `TARGET_SDK`, `DEBUG`.
- **Dual-Runner Unit Test Rule (`app/src/test/kotlin/**`):** Every one of the **42** Kotlin test classes MUST expose BOTH:
  - `@org.junit.Test fun runSuite()` (for `./gradlew :app:testStandardDebugUnitTest`), AND
  - `companion object { @JvmStatic fun main(args: Array<String>) { <TestClass>().runSuite() } }` (for standalone pure-JVM runner `agy-test`, exceeding the CI `>= 32` test suite floor).

### 3.2 Package Architecture Matrix (176 Main Sources · 42 Test Suites)

| Subsystem | Owned Kotlin Packages (`app/src/{main,test}/kotlin/...`) | Additional Assets / Files |
| :--- | :--- | :--- |
| **Core & Runtime** (79 main / 16 test) | `com.paragrav.core` (15/7), `runtime` (12/2), `shell` (2/0), `install` (17/2), `log` (5/1), `nativebridge` (1/0), `net` (3/1), `util` (21/1), `voice` (1/1), `plugins` (2/1) | `modules/core/**`, `env/**` |
| **AI, Local AI, OAuth, Remote & Browser** (50 main / 13 test) | `com.paragrav.ai` (5/4), `ai.local` (8/2) + `com.google.ai.edge.litertlm` (1/0), `gateway` (3/2), `gateway.handlers` (6/1), `oauth` (7/1), `remote` (10/2), `browser` (10/1) | `app/src/main/assets/remote/byok-proxy.mjs` |
| **UI, Themes, Bridges & WebView** (47 main / 13 test) | `com.paragrav.bridge` (5/2), `theme` (8/2), `ui` (2/1), `ui.download` (1/1), `ui.launcher` (2/0), `ui.lifecycle` (3/0), `ui.splash` (9/0), `ui.touch` (2/1), `ui.webview` (15/6) | `app/src/main/res/**`, `app/src/main/AndroidManifest.xml`, `web/jetbox.css`, `web/index.html`, `web/src/**`, `web/src.manifest` |

### 3.3 Mandatory Kotlin/JVM Interop & JNI Rules

1. **JNI Symbol Rule (`com.paragrav.nativebridge.AgyNative`):** MUST be declared as a top-level Kotlin `object AgyNative` with `@JvmStatic external fun ...` (NEVER inside a `companion object`, which mangles symbols to `AgyNative$Companion` and breaks `libagy_native.so`!). Exact 10 native methods:
   - `nativeSha256File(path: String): String?`
   - `nativeKillOrphanCores(myPid: Int): Boolean`
   - `nativePrepareEnvTree(rootDir: String, targetPrefix: String): Int`
   - `nativeSafeUrl(url: String?): String?`
   - `nativeRedactLine(line: String?): String?`
   - `nativeLogRedact(line: String?): String?`
   - `nativeNormalizeRemoteUrl(raw: String?): String?`
   - `nativeExtractInstanceId(raw: String?): String?`
   - `nativeDispatch(feature: String, action: String, payloadJson: String): String?`
   - `nativeVersion(): String?`
   - Plus `@JvmStatic fun isAvailable(): Boolean`.
2. **Static Boundary Annotations:** All cross-package static methods and fields below MUST use `@JvmStatic` (or `const val` / `@JvmField @Volatile`) and preserve exact names/parameter types so all 3 Kotlin workers compile cleanly together and reflection-based tests (`AgentNotificationManagerTest`, `AndroidBridgeSecurityTest`) pass untouched.

### 3.4 Machine-Verified Cross-Package Public Contracts

#### A. Core & Runtime Subsystem (`com.paragrav.{core,runtime,shell,install,log,net,plugins,voice,util}`)

- **`com.paragrav.core.CoreRuntimeState`**: `@Volatile @JvmField` `serverUrl: String?`, `httpsPort: Int`, `csrfToken: String?`, `hubAuthSecret: String?`, `lastError: String?`, `restarting: Boolean`, `readyGeneration: Int`.
- **`com.paragrav.core.CoreServerService`**: `ACTION_STOP_APP`, `ACTION_REPOST_NOTIFICATION`, `@JvmStatic` `restartCore(Context): Boolean`, `cancelPendingProcessExit()`, `ensureNotificationVisible()`, `getBrowserCdpRouter(): AgentBrowserCdpRouter?`, `getWakeLockHolder(): WakeLockHolder?`, `acquireWakeLease(String, Long)`, `pulseWakeLease(String, Long)`, `releaseWakeLease(String)`, `hasActiveBackgroundWork(): Boolean`, `hasActiveStreamingWork(): Boolean`.
- **`com.paragrav.core.CoreServiceLauncher`**: `@JvmStatic` `start(Context)`, `stop(Context)`.
- **`com.paragrav.core.WakeLockHolder`**:
  - `const val` leases: `LEASE_CORE_STARTUP`, `LEASE_FOREGROUND`, `LEASE_AI_STREAM`, `LEASE_TUNNEL_ACTIVITY`, `LEASE_GATEWAY_REQUEST`, `LEASE_DAEMON_TASK`, `LEASE_VOICE`, `LEASE_VOICE_STT`, `LEASE_VOICE_TTS`, `LEASE_VOICE_TRANSCRIBE`, `LEASE_REMOTE_DESKTOP`, `LEASE_SIDECAR_SSE`.
  - `const val` timeouts: `MIN_LEASE_TIMEOUT_MS`, `DEFAULT_LEASE_TIMEOUT_MS`, `MAX_LEASE_TIMEOUT_MS`, `STARTUP_LEASE_TIMEOUT_MS`, `FOREGROUND_LEASE_TIMEOUT_MS`, `STREAM_LEASE_TIMEOUT_MS`, `TUNNEL_ACTIVITY_LEASE_TIMEOUT_MS`, `GATEWAY_REQUEST_LEASE_TIMEOUT_MS`, `VOICE_LEASE_TIMEOUT_MS`, `REMOTE_DESKTOP_LEASE_TIMEOUT_MS`.
  - `@JvmStatic` `monotonicNowMs(): Long`, `clampTimeout(Long): Long`; instance methods `bind(Context)`, `acquireLease(String)`, `acquireLease(String, Long)`, `pulseLease(String, Long)`, `releaseLease(String)`, `releaseAll()`, `shutdown()`, `pruneExpired()`, `isHeld(): Boolean`, `getActiveLeaseCount(): Int`, `hasLease(String): Boolean`, `hasActiveBackgroundWork(): Boolean`, `hasActiveStreamingWork(): Boolean`.
- **`com.paragrav.core.AgentNotificationManager`**: `ACTION_OPEN_AGENT_NOTIFICATION`, `EXTRA_AGENT_CASCADE_ID`, `EXTRA_AGENT_NOTIFICATION_TAG`, `EXTRA_AGENT_NOTIFICATION_AUTH_TOKEN`, `PERMISSION_POST_NOTIFICATIONS`, enum `PermissionRequestStrategy` (`UNAVAILABLE`, `ALREADY_GRANTED`, `RUNTIME_PROMPT`, `OPEN_APP_SETTINGS`), `@JvmStatic` `ensureChannelsForContext(Context)`, `hasNotificationPermission(Context): Boolean`, `resolveTargetSdkVersion(Context): Int`, `resolvePermissionRequestStrategy(Int, Int, Boolean): PermissionRequestStrategy`, `buildAppNotificationSettingsIntent(Context): Intent`, `buildAppDetailsSettingsIntent(Context): Intent`, `isVerifiedNotificationIntent(String?, String?, String?, String?): Boolean`, `sanitizeCascadeId(String?): String`, `sanitizeTag(String?, String?): String`, `show(Context, String?, String?, String?, Boolean, String?): Boolean`, `cancel(Context, String?)`, `cancelByCascadeId(Context, String?)`.
- **`com.paragrav.core.BatteryOptimization`**: `@JvmStatic` `requestIfNeeded(Activity)`.
- **`com.paragrav.runtime.RuntimeConfig`**: `DEFAULT_HTTPS_PORT`, `CORE_VERSION`, `APP_VERSION_NAME`, `APP_VERSION_CODE`, `MIN_API`, `TARGET_SDK`, `DEBUG`, `@JvmStatic httpsPort(Context?): Int`.
- **`com.paragrav.runtime.RuntimePaths`**: `CORE_NAME`, `RUNTIME_MARKER`, `@JvmStatic getBinDir(File): File`.
- **`com.paragrav.runtime.RuntimeManager`**: `RuntimeManager(Context)`, `getHttpsPort(): Int`, `getRuntimeDir(): File`, `getAppDataDir(): File`, `getCsrfToken(): String`, `getHubAuthSecret(): String`.
- **`com.paragrav.runtime.CoreInstaller`**: `@JvmStatic hasExtractedWebBundle(Context): Boolean` (tested in `HybridProxyTest`).
- **`com.paragrav.shell.ShizukuBridge`**: `ShizukuBridge(Context)`, `isAvailable(): Boolean`.
- **`com.paragrav.log.*`**: `LogRingBuffer` (`append`, `appendLine`, `getRecent`, `getSince`, `toJsonArray`), `CommandHistory` (`record`, `getRecent`, `getById`, `toJsonArray`), `CommandRecord`, `CrashRecorder` (`recordCrash`, `getLatestCrash`), `LogRedactor.redact`.
- **`com.paragrav.net.TcpKeepAlive`**: `MODE_ANDROID_OS`, `MODE_JDK_EXTENDED`, `TCP_KEEPIDLE_SEC`, `TCP_KEEPINTVL_SEC`, `TCP_KEEPCNT_PROBES`, `TCP_USER_TIMEOUT_MS`, interface `IntSockOptSetter`, `@JvmStatic` `configure(Socket)`, `configureWithMode(Socket, Int)`, `applyLinuxOptions(...)`, `getAndroidSdkInt(): Int`.
- **`com.paragrav.plugins.CatalogueManager`**: interface `EventEmitter { fun emit(jobId: String?, id: String?, isPlugin: Boolean, status: String?, message: String?, done: Boolean, ok: Boolean) }`, `@JvmStatic` `listInstalledJson(Context): String` (including `hasHooks` detection for `v2.42.0` plugin hook caution banners & expanded partner plugin categorization), `installAsync(Context, String?, EventEmitter): String`, `uninstall(Context, String?, Boolean): String`.
- **`com.paragrav.voice.VoiceBridge`**: `@JvmStatic` `isRecognitionAvailable(Context?): Boolean`, `startListening(Activity, String?, Boolean, String?)`, `stopListening(Activity?, String?)`, `cancelListening(Activity?, String?)`, `onActivityRecognitionResult(Int, Int, Intent?)`, `speakText(Context, String, String?)`, `stopSpeaking()`, `shutdown()`.
- **`com.paragrav.util.*`**: `AppFileProvider.{getUriForFile, isSensitivePath}`, `AssetReader.readString`, `AtomicFileWriter.{writeText, writeBytes}`, `CoreUrl.{baseUrl, startUrl}`, `DocumentsContractHelper.resolveTreeUriToPath`, `IoUtil.{closeQuietly, deleteQuietly, readAll, readAllBytes, readFully, pipe}`, `MainThreadPost.post`, `MimeTypes.{getMimeType, isTextMime}`, `PathSafety.isInside`, `SensitiveDataRedactor.{redactLine, safeUrl}`, `TrustedCoreOrigin.matches`, `UriDispatcher.{open, openFile, openDirectory}`, `ViewParams.full`.

#### B. AI Gateway, Local AI, OAuth, Remote & Browser Subsystem (`com.paragrav.{ai,gateway,oauth,remote,browser}`)

- **`com.paragrav.ai.AiModelManager`**: `@JvmStatic` `resolveGatewayPort(Context?): Int`, `applyEnvironment(Context, MutableMap<String, String>)`, `shouldUseLocalCloudCodeProxy(Context, Boolean): Boolean`, `runWithLaunchCloudCodeProxyMode(Boolean, Runnable)`, `isHybridModeActive(Context): Boolean`, `getConfigJson(Context): String`, `saveConfigJson(Context, String?): Boolean`, `fetchModelsFromProvider(String?, String?, String?, String?): String`, `testProfileAndFetchModels(Context, String?, String?, String?, String?, String?): String`, `getProfileHealthJson(Context): String`, `resetProfileHealth(Context, String?)`, `transcribeAudio(Context, String?, String?): String`.
- **`com.paragrav.ai.CloudCodeHybridProxy`**:
  - Nested `interface LocalModelLoader { fun ensureLoaded(ctx: Context, modelId: String?, timeoutMs: Int): Boolean; fun beginRequest(); fun endRequest(); fun getEffectiveContextTokens(modelId: String?): Int }`
  - Nested `class TransitionResult` (preserving fields/accessors used by `AndroidBridge` & `HybridProxyTest`)
  - `@JvmStatic` `setLocalModelLoader(LocalModelLoader?)`, `hasSwitchedAccountOverride(): Boolean`, `clearSwitchedAccountOverride()`, `invalidateCoreCaches(Context): TransitionResult`, `shouldRestartCoreAfterFailedTransition(Context, TransitionResult?): Boolean`.
- **`com.paragrav.ai.local.LocalLlmManager`**:
  - Nested `interface EventEmitter { fun onEvent(event: JSONObject?) }`
  - `@JvmStatic` `ensureModelLoadedForRequest(Context, String?, Int): Boolean`, `beginRequest()`, `endRequest()`, `getLoadedModelId(): String`, `getEffectiveContextSize(String?): Int`, `isServerRunning(): Boolean`, `getStateJson(Context): JSONObject`, `installRuntimeAsync(Context, String?, EventEmitter)`, `installLiteRtRuntimeAsync(Context, EventEmitter)`, `startServerAsync(Context, String?, String?, Int, EventEmitter): JSONObject`, `stopServer()`, `syncAiProfile(Context)`, `updateIdleTimeoutSec(Int)`, `trimMemoryAsync(Int)`, `onLowMemoryAsync()`.
- **`com.paragrav.ai.local.LiteRtLmRuntimeStore` / `LiteRtLmEngineHost` / `LiteRtLmHttpServer` / `LocalModelFormat` / `LocalAcceleratorDetector`**:
  - On-demand SHA-256-verified official Google Maven ARM64 LiteRT-LM (`0.20.1` + LiteRT `2.4.1` + Google Tensor / Qualcomm Hexagon / MediaTek NeuroPilot NPU runtimes) under `$HOME/litert_runtime/lib/`, zero-dependency Kotlin JNI bindings (`com.google.ai.edge.litertlm.LiteRtLmJni`), hardware NPU/TPU/GPU/CPU detection (`LocalAcceleratorDetector`) with NPU -> GPU -> CPU graceful fallback, zero-copy `.litert`/`.litertlm`/`.gguf` shared storage model discovery & symlink bridging, and loopback `127.0.0.1` OpenAI-compatible HTTP/SSE server.
- **`com.paragrav.ai.local.LocalModelStore`**: `DEFAULT_PORT`, `DEFAULT_IDLE_TIMEOUT_SEC`, `DEFAULT_REASONING_BUDGET`, `DEFAULT_LITERT_BACKEND`, nested `class DeviceResources`, nested `interface DownloadListener`, nested `data class DeleteModelResult`, `@JvmStatic` `getHfToken(Context): String`, `readDeviceResources(Context): DeviceResources`, `downloadModelAsync(Context, JSONObject, DownloadListener)`, `cancelDownload(String?): Boolean`, `registerExternalModelFile(Context, String?, String?, String?): JSONObject`, `importModelFromContentUri(Context, Uri, DownloadListener?): JSONObject`, `scanExternalStorageForModels(Context): JSONObject`, `isSafeModelId(String?): Boolean`, `deleteModel(Context, String): Boolean`, `deleteModelDetailed(Context, String?): DeleteModelResult` (never deletes user files in `/storage/emulated/0/...`), `loadConfig(Context): JSONObject`, `updateSettings(Context, JSONObject): JSONObject`.
- **`com.paragrav.ai.local.HuggingFaceCatalog`**: `@JvmStatic` `searchModels(String?, String?, String?): JSONObject`, `listRepoModelFiles(String?, String?, Long, Long, Long): JSONObject`, `listRepoGgufFiles(String?, String?, Long, Long, Long): JSONObject`.
- **`com.paragrav.gateway.SystemGatewayServer`**: `MAX_BODY_BYTES = 64 MiB` (HTTP `413` JSON on oversized fixed/chunked requests), `SystemGatewayServer(Context, LogRingBuffer, Int)`, `start()`, `stop()`, `isReady(): Boolean`, `getPort(): Int`.
- **`com.paragrav.browser.AgentBrowserCdpRouter`**: `AgentBrowserCdpRouter(Context)`, `start()`, `stop()`, `getPort(): Int`, `getStatusJson(): JSONObject` (backed by `CdpJsonUtil`/`CdpWsInterceptor`/`AgentBrowserCdpAdapter` vault-domain, paste-shortcut, and `DOM.setFileInputFiles` guards).
- **`com.paragrav.browser.AgentBrowserActivity`**: Android `Activity` (`:browser` process; `AgentBrowserTabManager` unloads closed tabs via `about:blank` to stop media cleanly).
- **`com.paragrav.oauth.OAuthManager`**: `OAuthManager()`, `openInBrowser(Context, String)` (and URL matching hooks used by `AgyWebViewClient`).
- **`com.paragrav.oauth.OAuthTokenStore`**: `@JvmStatic hasToken(Context): Boolean`.
- **`com.paragrav.oauth.GoogleAccountManager`**: `@JvmStatic` `syncActiveTokenFromDisk(Context)`, `observeCoreLogLine(Context, String)`, `isPendingAddAccount(Context): Boolean`, `clearPendingAddAccount(Context)`, `enterLocalByokMode(Context): Boolean`, `getAccountsStatusJson(Context): String`, `getAccountCopyById(Context?, String?): GoogleAccountPool.AccountEntry?`, `beginAddAccount(Context): String`, `resumeSavedAccountOrBeginAdd(Context): String`, `cancelAddAccount(Context): String`, `switchToAccount(Context, String?, String, Boolean): String`, `removeAccount(Context, String?): String`, `setAccountEnabled(Context, String?, Boolean): String`, `moveAccountPriority(Context, String?, Int): String`, `resetAccountCooldown(Context, String?): String`, `updateSettings(Context, Boolean, Int): String`, `reportQuotaExhausted(Context, String?, String?, String?): String`, `updateUserMetadata(Context, String?, String?, String?, String?)`, `updateUserMetadata(Context, String?, String?, String?, String?, String?)`.
- **`com.paragrav.oauth.GoogleAccountPool`**: `@JvmStatic` `ensureSelectAccountPrompt(String): String`, `syncDiskTokenIntoPool(...)` (skips no-op vault rewrites and preserves seamless account override across core boot-account refreshes), `areQuotaModelsEqual(...)` (suppresses redundant disk `fsync()` on unchanged 5s quota polls).
- **`com.paragrav.remote.RemoteDesktopManager`**: `@JvmStatic` `getConfigJson(Context): String`, `saveDesktopJson(Context, String?): String`, `deleteDesktop(Context, String?): String`, `setPreferencesJson(Context, String?): String`, `extractInstanceId(String?): String`.
- **`com.paragrav.remote.RemoteSessionHost`**: `RemoteSessionHost(MainActivity, ThemeManager, OAuthManager, AndroidBridge, AgyWebChromeClient.FileChooserCallback)`, `attachTo(FrameLayout)`, `connectDesktop(String, String?)`, `switchToLocal()`, `disconnectDesktop()`, `isShowing(): Boolean`, `isDesktopConnected(): Boolean`, `getActiveRelayPort(): Int`, `getWorkspaceStateJson(): String`, `fetchInstancesAsync(String, Boolean)`, `setDesktopMode(Boolean)`, `onThemeChanged()`, `onBackPressed(): Boolean`, `destroy()`.

#### C. UI, Themes, Bridges & WebView Subsystem (`com.paragrav.{bridge,theme,ui}`)

- **`com.paragrav.ui.MainActivity`**:
  - `@Volatile @JvmField var activeActivity: MainActivity?`
  - `const val` request codes: `REQUEST_RECORD_AUDIO = 9002`, `REQUEST_VOICE_RECOGNITION = 9003`, `REQUEST_WEBVIEW_AUDIO = 9004`, `REQUEST_POST_NOTIFICATIONS = 9005`, `PENDING_NOTIFICATION_TTL_MS = 60_000L`, `PENDING_NOTIFICATION_MAX_ATTEMPTS = 8`.
  - `@JvmStatic`: `notifyCoreRestarting()`, `finishAndRemoveTaskSafely()`, `onVoiceSttEnded()`, `onVoiceTtsEnded()`, `isForegroundActive(): Boolean`, `isLocalWorkspaceForeground(): Boolean`, `getActiveLauncherClass(): Class<*>?`, `onBackgroundStreamingIdle()`, `isPendingNotificationExpired(Long, Long, Int): Boolean`.
  - Instance methods: `getWebView(): WebView?`, `ensureRecordAudioPermission(Runnable, Runnable)`, `setVoiceSttActive(Boolean)`, `setVoiceTtsActive(Boolean)`, `beginVoiceTranscribe()`, `endVoiceTranscribe()`, `getTrustedCorePort(): Int`, `getActiveRemoteRelayPort(): Int`, `openRemoteDesktopSession(String, String?)`, `switchToLocalWorkspace()`, `closeRemoteDesktopSession()`, `isDesktopMode(): Boolean`, `setDesktopMode(Boolean)`, `launchDirectoryPicker()`, `requestPostNotificationsPermission()`, `dismissSplash()`, `showFatalError(String)`.
  - Preserved `@Volatile` private fields `remoteSessionHost` and `remoteDesktopShowing` (for `AgentNotificationManagerTest` reflection parity).
- **`com.paragrav.ui.KeepScreenOnPrefs`**: Persists `keep_screen_on` (`default = false`) in `agy_prefs` with zero-disk-I/O in-memory caching (`isEnabled`, `setEnabled`, `shouldKeepScreenOn(prefEnabled, voiceModeActive, activityResumed)`) to drive `WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON` in sync with **Settings -> General -> Screen -> Keep Screen On** (rendered natively in the unified `v2.42.0` General `Vyd` screen) and Voice Mode.
- **`com.paragrav.bridge.AndroidBridge`**: All 86 `@JavascriptInterface` methods (80 stock + `performTouchHaptic(kind: String)` allowlisted gesture haptic helper + 5 Local AI LiteRT-LM/storage methods; zero overloaded names), plus native-only getters `getEnginePort()`, `getCsrfToken()`, `getHubAuthSecret()`, `getBlobBridgeToken()`, `getConfig()`, `isTerminalContextActive()`, `resetTerminalContext()`, and `@JvmStatic escapeJsonForEvaluateJavascript(String?)`.
- **`com.paragrav.theme.*`**: Exact 8 theme classes (`ThemeColors`, `ThemePrefs`, `ThemeResolver`, `ThemeManager`, `ThemeController`, `ActivityPainter`, `WebViewPainter`, `LauncherIconSwitcher`) synchronized with Gemini 2026 Light/Dark/System palettes, custom theme/preset passthrough (`data-agy-custom-theme`), real launcher splash activities (`LauncherDarkActivity` / `LauncherLightActivity`), and deferred component-disable handling to prevent Android screenshot/Recents force-closes.
- **`com.paragrav.ui.touch.{TouchMotionHelper, TouchHapticsPrefs}`**: Pure-Kotlin zero-dependency touchscreen motion & physics helpers (`rubberBand`, `shouldCommitGesture`, `settleDurationMs`, `attachTactilePress`, `installImeInsetAnimation` using API 30+ `WindowInsetsAnimation.Callback` with API 24–29 fallback) paired with cached `TouchHapticsPrefs` (`touch_haptics_enabled`, default `true`) powering the native **Settings -> General -> Touch & Haptics -> Touch Vibration** toggle (rendered natively in the unified `v2.42.0` General `Vyd` screen right before Advanced).
- **`com.paragrav.ui.download.FileDownloader`**: `@JvmStatic handleDownload(...)`, `handleBlobData(...)`.
- **`com.paragrav.ui.lifecycle.BackNavigator`**: `@JvmStatic handle(...)`.
- **`com.paragrav.ui.webview.*`**: `AgyWebChromeClient` (`FileChooserCallback`, `forRemoteRelayOrigin`), `PopupWindowHandler`, `WebSettingsFactory` (`configure`, `applyDesktopMode`).

---

## 4. Rust Engine (`rust/`) — Workspace & CLI/FFI Contracts

Workspace root `rust/Cargo.toml` (`edition = "2021"`, `resolver = "2"`, **0 external crates.io dependencies**, `opt-level = "z"`, `lto = true`, `codegen-units = 1`, `panic = "abort"`, `strip = true`) plus `rust/.cargo/config.toml` (`-C target-cpu=generic -C target-feature=-lse`):

| Crate | Kind | Target Output | CLI / FFI Contract |
| :--- | :--- | :--- | :--- |
| `agy-common` | `rlib` | Internal shared lib | Fast 64B-chunked `Sha256`, bounded 16 MiB / 8 KiB binary probe + prefix/shebang rewriter, depth-bounded (`<=64`) JSON helpers |
| `agy-daemon` | `bin` | `env/overlay/bin/agy-daemon` (`aarch64-linux-android`) | `start [-f\|--foreground]`, `stop`, `restart`, `status`, `add\|list\|remove\|clear`, `task add\|list\|remove\|pause\|resume\|run-now\|logs`, `--daemon-child`, `-V\|--version`, `-h\|--help` (exit 0/1); `poll(2)`+`inotify`+`pipe2` 0-idle-wakeup loop |
| `agy-fix-paths` | `bin` | `env/overlay/bin/agy-fix-paths` (`aarch64-linux-android`) | `[OPTIONS] [PATH...]`, `-h\|--help`, `-V\|--version`, `--` (exit 0 / 2 unknown flag) |
| `agy-notify` | `bin` | `env/overlay/bin/agy-notify` (`aarch64-linux-android`) | `post [-t\|--title] [-s\|--subtitle] [-m\|--message] [--tag]`, `cancel [-t\|--tag] <tag>\|--tag=<tag>`, `list`, `-h\|--help`, `-V\|--version` (exit 0/1/2) |
| `agy-upgrade` | `bin` | `env/overlay/bin/agy-upgrade` (`aarch64-linux-android`) | `backup [--exclude-secrets\|--include-secrets] [dest.tar.gz]`, `restore [src.tar.gz]`, `apply\|install [--exclude-secrets\|--include-secrets] <apk>`, `list`, `status`, `-h\|--help`, `-V\|--version\|version` (exit 0/1/2) |
| `libagy_native` | `cdylib` | `app/src/main/jniLibs/arm64-v8a/libagy_native.so` (`aarch64-linux-android`) | 10 exact `Java_com_paragrav_nativebridge_AgyNative_*` JNI exports matching `object AgyNative` |
| `liblse-compat` | `cdylib` | `modules/core/glibc/liblse_compat.so` (`aarch64-unknown-linux-gnu` / `#![no_std]`) | Replaces `env/liblse_compat/liblse_compat.c`; `.init_array.00101` `init_lse_compat` + `sigaction` interposer (compile-time asserted 152B glibc `struct sigaction` & `ucontext_t` offsets), raw AArch64 `svc #0` syscalls, LSE/LRCPC/LRCPC2/DotProd/RDM/FCMA emulation; host unit tests gated via `#[cfg]` so `cargo test --workspace` passes on x86_64 |
| `agy-patcher` | `bin`+`lib` | Host & `env/overlay/bin/agy-patcher` | 1:1 port of `modules/patches/**` (11 fail-closed ELF patches). CLI: `agy-patcher <target> [--verify] [--dry-run] [--allow-missing] [--manifest <path>] [--skip-gates\|--no-bypass\|--no-gates] [-h\|--help] [-V\|--version]` (+ `NO_BYPASS=1`/`SKIP_GATES=1`; exit 0/1/2). Verified v2.42.0 SHAs: full `71be5724...412c10`, skip-gates `4c417ca2...dddcc` |
| `agy-core-kit` | `bin`+`lib` | Host & `env/overlay/bin/agy-core-kit` | 1:1 port of `modules/core/{unpack,validate,manifest,bundle}/**`. CLI: `detect <f>`, `unpack\|extract <src> <dst> [name]`, `chmod [--exec\|--read] <p>`, `validate\|validate-elf <bin> [--checksums <json>] [--archive <tgz>]`, `checksum <f> [sha]`, `assemble --core-bin <b> [--module-root <d>] --out-dir <d> [--dry-run]`, `manifest-build <dir> [out]`, `verify\|manifest-verify <manifest> <dir>`, `verify-pipeline [--core-dir <d>]` (exit 0/1/2) |

---

## 5. Go Platform (`go/`) — Module & CLI/Service Contracts

Go module `go/go.mod` (`module agy`, `go 1.22`, **0 external dependencies**). Compiled with `CGO_ENABLED=0 -trimpath -ldflags="-s -w"`; on-device Android binaries use `GOOS=linux GOARCH=arm64 GOARM64=v8.0`.

| Binary (`go/cmd/*`) | Internal Package | Target Platforms | Replaces & Contract |
| :--- | :--- | :--- | :--- |
| `cmd/agy-byok-proxy` | `agy/internal/byok` | Host (`windows`/`linux`/`darwin` x `amd64`/`arm64`) | 1:1 port of `tools/desktop-byok-proxy/**` + `byok-proxy.mjs` parity (`import`, `start`, `models`, `export`, `launch`, `remote`, plus flag-only `--host --port --config --pid-file --upstream`), exact `agy-byok-bundle-v1` PBKDF2-SHA256 + AES-256-GCM crypto, 10 providers, `M1500..M1650`, SSE translation |
| `cmd/agy-build` | `agy/internal/builder` | Host + Android `linux/arm64` | Master APK/web/env builder producing `dist/paragrav.apk` (`dist/paragrav-dev.apk` for `--dev`). Subcommands: `apk [--dev] [--bypass\|--no-bypass] [--prefix] [--out] [--gradle]`, `rust`, `config`, `stage`, `align`, `sign`, `verify`, `env [bootstrap\|assets\|all\|manifest]`, `web [build\|patch-main]`. Invokes `agy-core-kit` and `agy-patcher` CLIs (Section 4) |
| `cmd/agy-pkg` | `agy/internal/pkgmgr` | Android `linux/arm64` (`$PREFIX/bin/pkg`) | 1:1 port of `env/pkg/**` (all 14 commands + apt compat flags `-y/-q/-f`, `--force`), native `ar`/Release/`vercmp`/TSV/resolver/fail-closed `tar` |
| `cmd/agy-env` | `agy/internal/envkit` | Android `linux/arm64` (`$PREFIX/bin/agy-env` + symlinks `agy-system`, `agy-logs`, `termux-clipboard-{get,set}`) | 1:1 port of `modules/env/**` + native Gateway HTTP clipboard replacement (thin POSIX shims `cs`, `rish`, `agy-mcp-github` remain under `env/overlay/bin/`) |
| `cmd/agy-bus` | `agy/internal/iobus` | Android `linux/arm64` (`$PREFIX/bin/agy-bus`) | 1:1 port of `modules/io/**` (`split`, `fifo-listen`, `fifo-write`, `publish`, `sink`, `notify-tray`, `broadcast-url`) with FUSE-safe FIFO redirection |
| `cmd/agy-runner` | `agy/internal/runner` | Android `linux/arm64` (`$PREFIX/bin/agy-runner`) | 1:1 port of `modules/runner/**` (`prepare`, `start`, `stop`, `probe`, `e2e`) invoking `agy-core-kit`, `agy-patcher`, and `agy-bus` |
| `cmd/agy-test` | `agy/internal/testrunner` | Host + Android `linux/arm64` | 1:1 port of `test_all_modules.sh` (TLS cert 30d/60d check, `cargo test`, `go test ./...`, Kotlin/JVM tests with V9 fail-closed skip accounting, web/env/pkg/byok-proxy smoke gates) |

### 5.1 Architectural Decision on `app/src/main/assets/remote/byok-proxy.mjs`

- `app/src/main/assets/remote/byok-proxy.mjs` is **retained as a copied static runtime asset** in `Paragrav` because Android Mode A (`RemoteByokCoordinator`) pushes a single portable script over `WriteFile` RPC to ANY user's Remote Desktop OS (Windows, macOS, or Linux) without bloating the APK with 4+ OS/arch compiled binaries.
- `go/cmd/agy-byok-proxy` provides the zero-Node native Desktop Companion Hybrid BYOK Proxy and shares 100% config (`agy-byok-desktop-state-v1`), bundle (`agy-byok-bundle-v1`), and `/health` / `/cloudcode/*` wire parity with it.

---

## 6. Clear `web/` Ownership & Asset Accounting

| Category | Paths in `web/` | Layer | Status |
| :--- | :--- | :--- | :--- |
| **Proprietary Upstream Google Assets** *(read-only, never edited directly)* | `main.js` (15.50 MB / 14.78 MiB), `compiled_tailwind.css` (461 KB / 451 KiB), `google_signin.svg` (18 KB), `diff_worker.js`, `audio_processor.js`, `page_agent_bundle.js`, `page_facade_bundle.js`, `prism_bundle.js`, `antigravityActionRequired.mp3`, `antigravityCascadeDone.mp3`, `i18n/` (30 locales, Paragrav-branded), `prism/` (179), `symbols-icons/` (316), `voices/` (27), `workers/` (4) | Upstream v2.42.0 static copy | Copied verbatim (`i18n/` branded to Paragrav) |
| **Custom WebView UI, Gemini 2026 Themes & Touch Gestures** | `index.html` (Paragrav 3D-faceted wing emblem favicon), `dark.png`, `light.png` (Paragrav wing emblem icons), `jetbox.css`, `src.manifest`, `src/{boot,core,patches}/**` (15 modular patch groups / 103 fragments -> 18 generated bundles, including `gemini_ui/*` Light/Dark/custom theme parity, 100vw push-drawers & v2.42.0 sectioned Settings `Preferences`/`Agent`/`System` with unified General `Vyd`, dedicated `Voice`/`Permissions`, and native inline `Catalogue` & `Remote` Settings screens while preserving the Marketplace Catalogue modal, `media_zoom/*` lightbox + inline side-panel pinch-zoom with PDF exclusion, `voice_input/*` Dictation Language forwarding, `startup_ready/*` streamed readiness gate, `ai_models_menu/local_hf.js` LiteRT-LM + GGUF + storage models, `web_optimizations/{touch-gestures.js,search-clear.js}` 1:1 GPU gestures, opaque anti-flash modal shields & universal search clear; zero `:has()`) | WebView UI & Touch UX | Gemini 2026 & custom theme parity + 1:1 touch gestures (`node --check` verified) |
| **Web Bundler & Non-Destructive `main.js` Patcher** | `go/cmd/agy-build web [build\|patch-main]` writing into gitignored `web/generated/**` | Go web bundler | Deterministic, idempotent, fail-closed; verified with `node --check` |

---

## 7. Static & Non-Code Runtime Assets

Bundled and hydrated non-code runtime assets supporting the Kotlin, Rust, and Go stack:

- Licensing & config: `LICENSE`, `NOTICE`, `LICENSES/` (5 texts), `config/app.env`, `config/AGENTS.md`, `docs/assets/{logo.png,hero_dark.png}`
- Core glibc & pristine binary (`v2.42.0` / `2.42.0-6194469217894400`, `go1.28-20261211-RC00`): `modules/core/glibc/` (11 ELF `.so` + `etc/*`), `modules/core/certs/ca-certificates.crt`, `modules/core/seed/` (4 files), `modules/core/spec/` (4 files), `modules/core/shims/` (10 tiny POSIX exec wrappers); `modules/core/pristine/language_server.tar.gz` *(gitignored, hydrated with SHA-256 verification)*
  - Verified `v2.42.0` checksums & sizes:
    - `language_server.tar.gz`: `103,907,150` bytes, SHA-256 `b0079d8c38bd00089e7edaee74d10813bdbf4c13870c7fea47f1c19d533a890c`
    - Pristine `language_server`: `263,934,952` bytes, SHA-256 `163a4ac3feaa13251d9a8a27017bea12ce3ce89e8896eb16efc57b20e99a4d26`
    - Patched full (`TargetSHAFull`): SHA-256 `71be57248f90e1b51e754a00a583fcaf5ec1b0d8b0b3ef80da88c7a807412c10`
    - Patched `--skip-gates` (`TargetSHANoBypass`): SHA-256 `4c417ca253584d3d579d885693dc13efa6272e0c50baa0556cf56b884acdddcc`
- Bionic bootstrap & static overlay: `env/bootstrap/bootstrap.tar.gz`, `env/packages/git.deb`, `env/overlay/etc/`, `env/overlay/lib/libtermux-exec.so`; `env/bootstrap/bootstrap-aarch64.zip` *(gitignored, hydrated with SHA-256 verification)*
- Prebuilt JNI & companion script: `app/src/main/jniLibs/arm64-v8a/libagy_native.so`, `app/src/main/assets/remote/byok-proxy.mjs`; `tools/{android.jar,r8.jar,debug.keystore}` *(gitignored, hydrated on demand)*
- Build configs: `.gitignore`, `.gitattributes`, `gradle.properties`, `settings.gradle.kts`, `build.gradle.kts`, `app/build.gradle.kts`, `rust/Cargo.toml`, `rust/.cargo/config.toml`, `go/go.mod`, `README.md`.
