package com.paragrav.bridge

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.system.ErrnoException
import android.system.Os
import android.system.OsConstants
import android.view.HapticFeedbackConstants
import android.webkit.JavascriptInterface
import android.widget.Toast
import com.paragrav.ai.AiModelManager
import com.paragrav.ai.CloudCodeHybridProxy
import com.paragrav.ai.local.HuggingFaceCatalog
import com.paragrav.ai.local.LocalLlmManager
import com.paragrav.ai.local.LocalModelStore
import com.paragrav.browser.AgentBrowserActivity
import com.paragrav.core.AgentNotificationManager
import com.paragrav.core.CoreRuntimeState
import com.paragrav.core.CoreServerService
import com.paragrav.core.WakeLockHolder
import com.paragrav.oauth.CommandCodeAuthManager
import com.paragrav.oauth.GoogleAccountManager
import com.paragrav.oauth.OAuthTokenStore
import com.paragrav.oauth.OpenCodeAuthManager
import com.paragrav.engine.opencode.EngineManager
import com.paragrav.engine.opencode.OpenCodeInstaller
import com.paragrav.engine.opencode.OpenCodePrefs
import com.paragrav.engine.opencode.OpenCodeSupervisor
import com.paragrav.plugins.CatalogueManager
import com.paragrav.remote.RemoteDesktopManager
import com.paragrav.runtime.RuntimeManager
import com.paragrav.shell.ShizukuBridge
import com.paragrav.theme.AmbientThemeConfig
import com.paragrav.theme.AmbientThemePrefs
import com.paragrav.theme.LauncherIconSwitcher
import com.paragrav.theme.ThemeController
import com.paragrav.theme.ThemeManager
import com.paragrav.theme.ThemePrefs
import com.paragrav.ui.KeepScreenOnPrefs
import com.paragrav.ui.MainActivity
import com.paragrav.ui.download.FileDownloader
import com.paragrav.ui.sheets.NativeSheetRouter
import com.paragrav.ui.touch.TouchHapticsPrefs
import com.paragrav.update.AppUpdateManager
import com.paragrav.update.CoreUpdateManager
import com.paragrav.util.AppFileProvider
import com.paragrav.util.AtomicFileWriter
import com.paragrav.util.PathSafety
import com.paragrav.util.UriDispatcher
import com.paragrav.voice.VoiceBridge
import org.json.JSONException
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.lang.ref.WeakReference
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.security.SecureRandom
import java.util.concurrent.CountDownLatch
import java.util.concurrent.ExecutorService
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.ThreadFactory
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference

/**
 * Minimal, low-privilege JavaScript bridge for the app UI (`window.Android`).
 * Visible to embedded frames, so shell, arbitrary URL, and mutating capabilities
 * are strictly gated by the per-session constant-time native bridge token.
 * Native-only getters below are intentionally unannotated.
 *
 * Exposes all 80 stock `@JavascriptInterface` methods + `performTouchHaptic`
 * + `reloadApp`
 * + 5 Local AI (LiteRT-LM NPU & local-storage) methods
 * + 6 In-App Updater methods
 * + 2 Native Bottom Sheet methods
 * + 2 Persistent Client Storage methods
 * + 1 Full-Screen Account method
 * + 7 CommandCode Multi-Account & Quota methods
 * + 6 OpenCode Multi-Account methods
 * + 8 xAI / Grok Build Multi-Account & Quota methods
 * + 6 ChatGPT Account (OAuth + API Key) methods
 * + 5 Claude Console Account methods
 * + 1 BYOK profile usage method (`fetchAiProfileUsageAsync`)
 * + 2 AI Telemetry methods (`getAiTelemetry`, `resetAiTelemetry`)
 * + 10 Dual-Engine OpenCode Switcher methods (143 total, 0 overloads).
 */
class AndroidBridge {

    /** Internal hook allowing pure-JVM clipboard bounds/plain-text unit tests. */
    internal interface ClipboardOps {
        fun writePlainText(text: String): Boolean
        fun readPlainText(): CharSequence?
    }

    /** Internal hook allowing pure-JVM token-gated native sheet routing tests. */
    internal interface NativeSheetOpener {
        fun isSupported(): Boolean
        fun openSheet(canonicalSheetId: String): Boolean
    }

    private val appContext: Context?
    private val ui: UiBridge = UiBridge()
    private val themeBridge: ThemeBridge?
    private val engine: EngineBridge?
    private val config: EngineConfigJson?
    private val blobBridgeToken: String = createBlobBridgeToken()
    private val clipboardOps: ClipboardOps?
    private val nativeSheetOpener: NativeSheetOpener?

    @Volatile
    private var mainHandler: Handler? = null

    @Volatile
    private var activityRef: WeakReference<MainActivity>? = null

    @Volatile
    private var terminalContextActive: Boolean = false

    @Volatile
    private var touchHapticsEnabled: Boolean = true

    @Volatile
    private var keepScreenOnEnabled: Boolean = false

    @Volatile
    private var ambientTheme: AmbientThemeConfig = AmbientThemeConfig.DEFAULT

    private val appUpdateListener = AppUpdateManager.StateListener { stateJson ->
        val safeState = escapeJsonForEvaluateJavascript(stateJson)
        dispatchWebJs("window.__onAgAppUpdateState && window.__onAgAppUpdateState($safeState);")
    }

    @Volatile
    private var lastOpenCodeBroadcastPct: Int = -1
    @Volatile
    private var lastOpenCodeBroadcastState: String = ""

    private val openCodeInstallerListener = OpenCodeInstaller.Listener { st ->
        val ctx = appContext ?: return@Listener
        if (st.state == "downloading" && st.state == lastOpenCodeBroadcastState &&
            st.percent == lastOpenCodeBroadcastPct && st.percent > 0
        ) {
            return@Listener
        }
        lastOpenCodeBroadcastState = st.state
        lastOpenCodeBroadcastPct = st.percent
        val payload = try {
            val statusJson = EngineManager.getStatusJson(ctx)
            org.json.JSONObject(statusJson).apply {
                put("state", st.state)
                put("percent", st.percent)
                put("message", st.message.ifEmpty { st.lastError })
                put("lastError", st.lastError)
                put("latestVersion", st.latestVersion)
                put("updateAvailable", st.updateAvailable)
            }.toString()
        } catch (_: Throwable) {
            return@Listener
        }
        val safePayload = escapeJsonForEvaluateJavascript(payload)
        dispatchWebJs("window.__onAgOpenCodeEngineEvent && window.__onAgOpenCodeEngineEvent($safePayload);")
    }

    private val listenersRegistered = AtomicBoolean(false)

    constructor(
        context: Context,
        runtime: RuntimeManager,
        shizuku: ShizukuBridge,
        theme: ThemeManager,
    ) {
        val appCtx = context.applicationContext ?: context
        this.appContext = appCtx
        this.touchHapticsEnabled = TouchHapticsPrefs.isEnabled(appCtx)
        this.keepScreenOnEnabled = KeepScreenOnPrefs.isEnabled(appCtx)
        this.ambientTheme = AmbientThemePrefs.load(appCtx)
        val tb = ThemeBridge(theme)
        val eng = EngineBridge(runtime)
        this.themeBridge = tb
        this.engine = eng
        this.config = EngineConfigJson(appCtx, runtime, eng, shizuku, tb)
        this.clipboardOps = null
        this.nativeSheetOpener = null
        AppUpdateManager.addStateListener(appCtx, appUpdateListener)
        OpenCodeInstaller.addListener(openCodeInstallerListener)
        listenersRegistered.set(true)
    }

    /** Internal constructor for pure-JVM token-gate unit tests without Android stubs. */
    internal constructor(themeBridge: ThemeBridge?) : this(themeBridge, null, null)

    /** Internal constructor for pure-JVM clipboard unit tests without Android stubs. */
    internal constructor(themeBridge: ThemeBridge?, clipboardOps: ClipboardOps?) :
        this(themeBridge, clipboardOps, null)

    /** Internal constructor for pure-JVM native-sheet bridge unit tests without Android stubs. */
    internal constructor(
        themeBridge: ThemeBridge?,
        clipboardOps: ClipboardOps?,
        nativeSheetOpener: NativeSheetOpener?,
    ) {
        this.appContext = null
        this.themeBridge = themeBridge
        this.engine = null
        this.config = null
        this.clipboardOps = clipboardOps
        this.nativeSheetOpener = nativeSheetOpener
    }

    private fun getMainHandler(): Handler? {
        var h = mainHandler
        if (h == null) {
            val mainLooper = Looper.getMainLooper()
            if (mainLooper != null) {
                h = Handler(mainLooper)
                mainHandler = h
            }
        }
        return h
    }

    private fun currentActivity(): MainActivity? = activityRef?.get() ?: MainActivity.activeActivity

    /** Host activity, used to dismiss the native splash once the UI has painted. */
    fun setActivity(activity: MainActivity?) {
        activityRef = if (activity != null) WeakReference(activity) else null
        ui.setActivity(activity)
        val ctx = appContext
        if (ctx != null) {
            if (activity != null) {
                if (listenersRegistered.compareAndSet(false, true)) {
                    AppUpdateManager.addStateListener(ctx, appUpdateListener)
                    OpenCodeInstaller.addListener(openCodeInstallerListener)
                }
            } else {
                if (listenersRegistered.compareAndSet(true, false)) {
                    AppUpdateManager.removeStateListener(ctx, appUpdateListener)
                    OpenCodeInstaller.removeListener(openCodeInstallerListener)
                }
            }
        }
    }

    // -------------------------------------------------------------------------
    // UI, Navigation, Files & Feedback
    // -------------------------------------------------------------------------

    @JavascriptInterface
    fun onUiReady(token: String?) {
        if (matchesNativeBridgeToken(token)) {
            ui.onUiReady()
        }
    }

    @JavascriptInterface
    fun openDirectoryPicker(token: String?) {
        if (!matchesNativeBridgeToken(token)) return
        val act = currentActivity() ?: return
        if (act.isFinishing || act.isDestroyed) return
        act.runOnUiThread {
            if (!act.isFinishing && !act.isDestroyed) {
                act.launchDirectoryPicker()
            }
        }
    }

    /** Launches the built-in native Android AgentBrowserActivity viewer (token-gated, no arbitrary URL arg). */
    @JavascriptInterface
    fun openAgentBrowser(token: String?): Boolean {
        val ctxApp = appContext
        if (!matchesNativeBridgeToken(token) || ctxApp == null) return false
        return try {
            val act = currentActivity()
            val ctx: Context = act ?: ctxApp
            val intent = Intent(ctx, AgentBrowserActivity::class.java)
            if (act != null && !act.isFinishing && !act.isDestroyed) {
                act.runOnUiThread {
                    if (!act.isFinishing && !act.isDestroyed) {
                        try {
                            act.startActivity(intent)
                        } catch (_: Exception) {
                        }
                    }
                }
            } else {
                intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                ctxApp.startActivity(intent)
            }
            true
        } catch (_: Exception) {
            false
        }
    }

    /** Opens a local file (e.g. .apk installer or any file with a supporting Android app). */
    @JavascriptInterface
    fun openLocalFile(token: String?, fileUriOrPath: String?): Boolean {
        val ctxApp = appContext
        if (!matchesNativeBridgeToken(token) || ctxApp == null || fileUriOrPath.isNullOrBlank()) {
            return false
        }
        val raw = fileUriOrPath.trim()
        val path = when {
            raw.startsWith("file://") -> Uri.parse(raw).path
            raw.startsWith("/") -> raw
            else -> return false
        }
        if (path.isNullOrEmpty()) return false
        return try {
            val target = File(path).canonicalFile
            if (!target.isFile || !target.canRead()) return false
            val appDataDir = ctxApp.applicationInfo?.dataDir?.let { File(it) }
            if (AppFileProvider.isSensitivePath(target.canonicalPath, ctxApp.filesDir, appDataDir)) {
                return false
            }
            val allowedRoots = arrayOf(
                ctxApp.filesDir,
                ctxApp.cacheDir,
                Environment.getExternalStorageDirectory(),
                ctxApp.getExternalFilesDir(null),
                ctxApp.getExternalCacheDir(),
            )
            val insideAllowed = allowedRoots.any { root ->
                root != null && PathSafety.isInside(root.canonicalFile, target)
            }
            if (!insideAllowed) return false
            val act = currentActivity()
            val ctx: Context = act ?: ctxApp
            if (act != null && !act.isFinishing && !act.isDestroyed) {
                act.runOnUiThread {
                    if (!act.isFinishing && !act.isDestroyed) {
                        UriDispatcher.openFile(ctx, target)
                    }
                }
            } else {
                UriDispatcher.openFile(ctx, target)
            }
            true
        } catch (_: Exception) {
            false
        }
    }

    @JavascriptInterface
    fun onUiError(token: String?, errorMessage: String?) {
        if (matchesNativeBridgeToken(token)) {
            ui.onUiError(errorMessage)
        }
    }

    /**
     * Safely reloads the bundled WebView UI via `AppLoader.load()` so injected boot globals
     * (`__APP_CONFIG__`, `__AG_NATIVE_BRIDGE_TOKEN__`, CSP) are preserved across reloads.
     */
    @JavascriptInterface
    fun reloadApp(token: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        return ui.reloadApp()
    }

    /** Read-only 0-arg capability check for Android native Framework bottom sheets. */
    @JavascriptInterface
    fun isNativeSheetsSupported(): Boolean {
        if (nativeSheetOpener != null) {
            return try {
                nativeSheetOpener.isSupported()
            } catch (_: Throwable) {
                false
            }
        }
        return appContext != null
    }

    /**
     * Opens one of Paragrav's native Android Framework bottom sheets (`app_updates`,
     * `google_accounts`, `catalogue`, `remote_desktop`, or `ai_models`). Strictly
     * validates the per-session 64-hex token in constant time and fails closed (`false`,
     * triggering seamless JS fallback) when unauthorized, unknown, or unavailable.
     */
    @JavascriptInterface
    fun openNativeSheet(token: String?, sheetId: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        val canonical = NativeSheetRouter.normalizeSheetId(sheetId) ?: return false
        if (nativeSheetOpener != null) {
            return try {
                nativeSheetOpener.openSheet(canonical)
            } catch (_: Throwable) {
                false
            }
        }
        if (appContext == null) return false
        val act = currentActivity() ?: return false
        if (act.isFinishing || act.isDestroyed) return false
        if (!act.canOpenNativeSheet(canonical)) return false
        return try {
            act.runOnUiThread {
                if (!act.isFinishing && !act.isDestroyed) {
                    act.openNativeSheet(canonical)
                }
            }
            true
        } catch (_: Throwable) {
            false
        }
    }

    // -------------------------------------------------------------------------
    // Persistent Client Storage (port-independent sidebar & UI state)
    // -------------------------------------------------------------------------

    @JavascriptInterface
    fun getClientStorageItems(token: String?): String {
        if (!matchesNativeBridgeToken(token)) return "{}"
        val ctx = appContext ?: return "{}"
        return try {
            val prefs = ctx.getSharedPreferences(CLIENT_STORAGE_PREFS, Context.MODE_PRIVATE)
            val out = JSONObject()
            for ((k, v) in prefs.all) {
                if (v is String) {
                    out.put(k, v)
                }
            }
            out.toString()
        } catch (_: Throwable) {
            "{}"
        }
    }

    @JavascriptInterface
    fun updateClientStorageItems(token: String?, jsonDelta: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        if (jsonDelta.isNullOrBlank() || jsonDelta.length > MAX_CLIENT_STORAGE_DELTA_CHARS) return false
        val ctx = appContext ?: return false
        return try {
            val obj = JSONObject(jsonDelta)
            val prefs = ctx.getSharedPreferences(CLIENT_STORAGE_PREFS, Context.MODE_PRIVATE)
            val editor = prefs.edit()
            val keys = obj.keys()
            var count = 0
            while (keys.hasNext() && count < MAX_CLIENT_STORAGE_BATCH_KEYS) {
                val k = keys.next()
                if (k.isEmpty() || k.length > MAX_CLIENT_STORAGE_KEY_CHARS) continue
                if (obj.isNull(k)) {
                    editor.remove(k)
                } else {
                    val raw = obj.opt(k)
                    if (raw is String) {
                        editor.putString(k, raw)
                    }
                }
                count++
            }
            editor.apply()
            true
        } catch (_: Throwable) {
            false
        }
    }

    // -------------------------------------------------------------------------
    // Theme (stock 5 methods, 0 overloads)
    // -------------------------------------------------------------------------

    @JavascriptInterface
    fun setTheme(token: String?, mode: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        return themeBridge?.setTheme(mode) ?: false
    }

    @JavascriptInterface
    fun setThemeByUser(token: String?, mode: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        return themeBridge?.setThemeByUser(mode) ?: false
    }

    @JavascriptInterface
    fun onVisualThemeChanged(token: String?, visual: String?) {
        if (!matchesNativeBridgeToken(token)) return
        themeBridge?.onVisualThemeChanged(visual)
    }

    @JavascriptInterface
    fun getTheme(): String = themeBridge?.getTheme() ?: "dark"

    /** Raw OS theme; backs the WebView prefers-color-scheme shim. */
    @JavascriptInterface
    fun getSystemTheme(): String = themeBridge?.getSystemTheme() ?: "dark"

    @JavascriptInterface
    fun isDesktopMode(): Boolean = ui.isDesktopMode()

    @JavascriptInterface
    fun setDesktopMode(token: String?, enabled: Boolean) {
        if (!matchesNativeBridgeToken(token)) return
        ui.setDesktopMode(enabled)
    }

    // -------------------------------------------------------------------------
    // AI / BYOK
    // -------------------------------------------------------------------------

    /** Returns true when a Google OAuth session is active and BYOK coexists via CloudCodeHybridProxy. */
    @JavascriptInterface
    fun isHybridAiMode(token: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        return OAuthTokenStore.hasToken(ctx)
    }

    /** Disconnects active Google login and restarts the core in No-Login BYOK Gateway mode. */
    @JavascriptInterface
    fun enterLocalByokMode(token: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        return GoogleAccountManager.enterLocalByokMode(ctx)
    }

    /** Returns the user's AI Provider, API Key, and Model configuration JSON. */
    @JavascriptInterface
    fun getAiConfig(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return "{}"
        return AiModelManager.getConfigJson(ctx)
    }

    /**
     * Saves the user's AI configuration, writes Paragrav AI settings, and refreshes
     * the running core's model catalog in-place (CloudCode `SetCloudCodeURL` in Hybrid
     * mode, or `GetUserStatus(forceRefresh=true)` in Pure BYOK mode), restarting the
     * core when transitioning Direct -> Proxy (so `--cloud_code_endpoint` / `CLOUD_CODE_URL`
     * is pinned at startup), transitioning out of the Google login gate, or switching
     * incompatible Pure BYOK gateway wire protocols.
     */
    @JavascriptInterface
    fun saveAiConfig(token: String?, jsonConfig: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val saved = AiModelManager.saveConfigJson(ctx, jsonConfig)
        if (saved) {
            val hasOAuth = OAuthTokenStore.hasToken(ctx)
            val wasPendingAddAccount = !hasOAuth && GoogleAccountManager.isPendingAddAccount(ctx)
            if (wasPendingAddAccount) {
                GoogleAccountManager.clearPendingAddAccount(ctx)
            }
            if (AiModelManager.isHybridModeActive(ctx) && CoreRuntimeState.serverUrl != null) {
                if (CloudCodeHybridProxy.applyHybridTransitionOrNeedsRestart(ctx)) {
                    CoreServerService.restartCore(ctx)
                }
            } else if (AiModelManager.shouldLiveRefreshPureByokSave(
                    hasOAuth,
                    wasPendingAddAccount,
                    CoreRuntimeState.serverUrl != null,
                    CoreRuntimeState.restarting,
                    AiModelManager.isCoreRunningInGatewayMode(),
                    AiModelManager.getCoreGatewayWireProtocol(),
                    AiModelManager.getConfig(ctx),
                )
            ) {
                CloudCodeHybridProxy.invalidateGatewayModelCacheAsync(ctx)
            } else {
                CoreServerService.restartCore(ctx)
            }
        }
        return saved
    }

    /** Live-tests an API Key and fetches available models from the provider's endpoint. */
    @JavascriptInterface
    fun fetchAiModels(
        token: String?,
        providerId: String?,
        baseUrl: String?,
        apiKey: String?,
        wireProtocol: String?,
    ): String {
        if (!matchesNativeBridgeToken(token)) return UNAUTHORIZED_JSON
        return AiModelManager.fetchModelsFromProvider(providerId, baseUrl, apiKey, wireProtocol)
    }

    /** Live-tests a specific profile synchronously and updates profile health without wiping exhaustion. */
    @JavascriptInterface
    fun testAiProfile(
        token: String?,
        profileId: String?,
        providerId: String?,
        baseUrl: String?,
        apiKey: String?,
        wireProtocol: String?,
    ): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return AiModelManager.testProfileAndFetchModels(
            ctx, profileId, providerId, baseUrl, apiKey, wireProtocol,
        )
    }

    /** Tests a profile on the bounded daemon pool and posts `window.__onAgAiProfileTestResult(requestId, result)`. */
    @JavascriptInterface
    fun testAiProfileAsync(
        token: String?,
        requestId: String?,
        profileId: String?,
        providerId: String?,
        baseUrl: String?,
        apiKey: String?,
        wireProtocol: String?,
    ) {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return
        bridgeExecutor.execute {
            val resJson = AiModelManager.testProfileAndFetchModels(
                ctx, profileId, providerId, baseUrl, apiKey, wireProtocol,
            )
            val safeJson = if (!resJson.isNullOrBlank()) {
                escapeJsonForEvaluateJavascript(resJson)
            } else {
                "{\"ok\":false,\"error\":\"Empty response\"}"
            }
            dispatchWebJs(
                "window.__onAgAiProfileTestResult && window.__onAgAiProfileTestResult(" +
                    escapeJsonForEvaluateJavascript(JSONObject.quote(requestId ?: "")) + ", " + safeJson + ");",
            )
        }
    }

    /** Returns live BYOK profile health, cooldowns, and recent auto-failover switch history. */
    @JavascriptInterface
    fun getAiProfileHealth(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return AiModelManager.getProfileHealthJson(ctx)
    }

    /** Returns real-time and 30-day persistent AI telemetry JSON matching optional queryJson filters. */
    @JavascriptInterface
    fun getAiTelemetry(token: String?, queryJson: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return AiModelManager.getTelemetryJson(ctx, queryJson)
    }

    /** Clears all recorded AI telemetry history and resets live counters. */
    @JavascriptInterface
    fun resetAiTelemetry(token: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        AiModelManager.resetTelemetry(ctx)
        return true
    }

    /** Clears cooldown/error state for a single BYOK profile or all profiles if profileId is empty. */
    @JavascriptInterface
    fun resetAiProfileHealth(token: String?, profileId: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        AiModelManager.resetProfileHealth(ctx, profileId)
        return true
    }

    /** Fetches live usage/quota for a saved BYOK profile and posts `window.__onAgAiProfileUsageResult(requestId, result)`. */
    @JavascriptInterface
    fun fetchAiProfileUsageAsync(
        token: String?,
        requestId: String?,
        profileId: String?,
    ) {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return
        bridgeExecutor.execute {
            val resJson = com.paragrav.ai.AiProfileUsageFetcher.fetchProfileUsage(ctx, profileId).toString()
            val safeJson = if (resJson.isNotBlank()) {
                escapeJsonForEvaluateJavascript(resJson)
            } else {
                "{\"ok\":false,\"error\":\"Empty response\"}"
            }
            dispatchWebJs(
                "window.__onAgAiProfileUsageResult && window.__onAgAiProfileUsageResult(" +
                    escapeJsonForEvaluateJavascript(JSONObject.quote(requestId ?: "")) + ", " + safeJson + ");",
            )
        }
    }

    // -------------------------------------------------------------------------
    // Local LLM / Hugging Face / LiteRT-LM NPU (16 methods)
    // -------------------------------------------------------------------------

    /** Returns redacted Local AI (llama.cpp + LiteRT-LM NPU) state JSON (never exposes raw hfToken). */
    @JavascriptInterface
    fun getLocalLlmState(token: String?): String {
        if (!matchesNativeBridgeToken(token)) return UNAUTHORIZED_JSON
        val ctx = appContext ?: return NO_CONTEXT_JSON
        return LocalLlmManager.getStateJson(ctx).toString()
    }

    /** Starts installing llama-cpp (and optional GPU backend) via pkg and streams events to WebView. */
    @JavascriptInterface
    fun installLocalLlmRuntime(token: String?, backend: String?) {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return
        LocalLlmManager.installRuntimeAsync(
            ctx,
            backend,
            object : LocalLlmManager.EventEmitter {
                override fun onEvent(event: JSONObject?) {
                    emitLocalLlmEvent(event?.toString() ?: "{}")
                }
            },
        )
    }

    /** Installs/verifies official Google LiteRT-LM ARM64 + NPU native libraries and streams events to WebView. */
    @JavascriptInterface
    fun installLiteRtRuntime(token: String?) {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return
        LocalLlmManager.installLiteRtRuntimeAsync(
            ctx,
            object : LocalLlmManager.EventEmitter {
                override fun onEvent(event: JSONObject?) {
                    emitLocalLlmEvent(event?.toString() ?: "{}")
                }
            },
        )
    }

    /** Searches Hugging Face Hub repositories (GGUF + LiteRT-LM) asynchronously. */
    @JavascriptInterface
    fun searchHuggingFaceModels(token: String?, requestId: String?, query: String?) {
        searchHuggingFaceModelsWithFormat(token, requestId, query, "all")
    }

    /** Searches Hugging Face Hub repositories filtered by format (`all` | `litert` | `gguf`) asynchronously. */
    @JavascriptInterface
    fun searchHuggingFaceModelsWithFormat(
        token: String?,
        requestId: String?,
        query: String?,
        format: String?,
    ) {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return
        bridgeExecutor.execute {
            val hfToken = LocalModelStore.getHfToken(ctx)
            val res = HuggingFaceCatalog.searchModels(query, hfToken, format)
            dispatchWebJs(
                "window.__onAgLocalLlmSearchResult && window.__onAgLocalLlmSearchResult(" +
                    escapeJsonForEvaluateJavascript(JSONObject.quote(requestId ?: "")) +
                    ", " + escapeJsonForEvaluateJavascript(res.toString()) + ");",
            )
        }
    }

    /** Launches Android's native file picker to open a `.litertlm`, `.litert`, or `.gguf` file from storage. */
    @JavascriptInterface
    fun openLocalModelFilePicker(token: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        val act = currentActivity() ?: return false
        if (act.isFinishing || act.isDestroyed) return false
        act.runOnUiThread {
            if (!act.isFinishing && !act.isDestroyed) {
                act.launchLocalModelFilePicker()
            }
        }
        return true
    }

    /** Scans common internal-storage folders (`/storage/emulated/0/...`) for `.litertlm`, `.litert`, and `.gguf` files. */
    @JavascriptInterface
    fun scanExternalLocalModels(token: String?, requestId: String?) {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return
        bridgeExecutor.execute {
            val res = LocalModelStore.scanExternalStorageForModels(ctx)
            dispatchWebJs(
                "window.__onAgLocalLlmScanResult && window.__onAgLocalLlmScanResult(" +
                    escapeJsonForEvaluateJavascript(JSONObject.quote(requestId ?: "")) +
                    ", " + escapeJsonForEvaluateJavascript(res.toString()) + ");",
            )
        }
    }

    /** Registers an existing `.litertlm`, `.litert`, or `.gguf` file on internal storage zero-copy. */
    @JavascriptInterface
    fun importLocalModelPath(token: String?, filePath: String?): String {
        if (!matchesNativeBridgeToken(token)) return UNAUTHORIZED_JSON
        val ctx = appContext ?: return NO_CONTEXT_JSON
        val res = LocalModelStore.registerExternalModelFile(ctx, filePath)
        if (res.optBoolean("ok", false)) {
            LocalLlmManager.syncAiProfile(ctx)
        }
        return res.toString()
    }

    /** Lists model files (`.litertlm`, `.litert`, `.gguf`) in a Hugging Face repository with compatibility metadata. */
    @JavascriptInterface
    fun listHuggingFaceRepoFiles(token: String?, requestId: String?, repoId: String?) {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return
        bridgeExecutor.execute {
            val hfToken = LocalModelStore.getHfToken(ctx)
            val dev = LocalModelStore.readDeviceResources(ctx)
            val res = HuggingFaceCatalog.listRepoModelFiles(
                repoId, hfToken, dev.totalRamMb, dev.availRamMb, dev.freeStorageMb,
            )
            dispatchWebJs(
                "window.__onAgLocalLlmFilesResult && window.__onAgLocalLlmFilesResult(" +
                    escapeJsonForEvaluateJavascript(JSONObject.quote(requestId ?: "")) +
                    ", " + escapeJsonForEvaluateJavascript(res.toString()) + ");",
            )
        }
    }

    /** Starts a resumable GGUF download and streams progress/completion events to WebView. */
    @JavascriptInterface
    fun downloadLocalLlmModel(token: String?, specJson: String?) {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return
        val spec = try {
            JSONObject(specJson ?: "{}")
        } catch (_: Exception) {
            emitLocalLlmEvent("{\"type\":\"download_error\",\"error\":\"Invalid download spec JSON\"}")
            return
        }
        LocalModelStore.downloadModelAsync(
            ctx,
            spec,
            object : LocalModelStore.DownloadListener {
                override fun onProgress(
                    modelId: String,
                    downloadedBytes: Long,
                    totalBytes: Long,
                    bytesPerSec: Double,
                ) {
                    try {
                        val ev = JSONObject()
                        ev.put("type", "download_progress")
                        ev.put("modelId", modelId)
                        ev.put("downloadedBytes", downloadedBytes)
                        ev.put("totalBytes", totalBytes)
                        ev.put("bytesPerSec", bytesPerSec)
                        emitLocalLlmEvent(ev.toString())
                    } catch (_: Exception) {
                    }
                }

                override fun onComplete(modelId: String, modelRecord: JSONObject) {
                    LocalLlmManager.syncAiProfile(ctx)
                    try {
                        val ev = JSONObject()
                        ev.put("type", "download_complete")
                        ev.put("modelId", modelId)
                        ev.put("model", modelRecord)
                        emitLocalLlmEvent(ev.toString())
                    } catch (_: Exception) {
                    }
                }

                override fun onError(modelId: String, error: String?, cancelled: Boolean) {
                    try {
                        val ev = JSONObject()
                        ev.put("type", if (cancelled) "download_cancelled" else "download_error")
                        ev.put("modelId", modelId)
                        ev.put("error", error ?: "Download failed")
                        emitLocalLlmEvent(ev.toString())
                    } catch (_: Exception) {
                    }
                }
            },
        )
    }

    /** Cancels an in-flight local model download. */
    @JavascriptInterface
    fun cancelLocalLlmDownload(token: String?, modelId: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        return LocalModelStore.cancelDownload(modelId)
    }

    /** Deletes a downloaded local GGUF model asynchronously (stopping the server first if active) and re-syncs AI profile. */
    @JavascriptInterface
    fun deleteLocalLlmModel(token: String?, modelId: String?): String {
        if (!matchesNativeBridgeToken(token)) return UNAUTHORIZED_JSON
        val ctx = appContext ?: return NO_CONTEXT_JSON
        val cleanId = modelId?.trim() ?: ""
        if (!LocalModelStore.isSafeModelId(cleanId)) {
            return "{\"ok\":false,\"error\":\"Invalid local model ID\"}"
        }
        bridgeExecutor.execute {
            try {
                if (cleanId == LocalLlmManager.getLoadedModelId()) {
                    LocalLlmManager.stopServer()
                    emitLocalLlmEvent("{\"type\":\"server_stopped\",\"ok\":true}")
                }
                val deleteRes = LocalModelStore.deleteModelDetailed(ctx, cleanId)
                LocalLlmManager.syncAiProfile(ctx)
                val ev = JSONObject()
                ev.put("type", "model_deleted")
                ev.put("ok", deleteRes.ok)
                ev.put("modelId", cleanId)
                ev.put("preservedExternalFile", deleteRes.preservedExternalFile)
                if (deleteRes.externalPath.isNotEmpty()) {
                    ev.put("externalPath", deleteRes.externalPath)
                }
                if (!deleteRes.ok) {
                    ev.put("error", "Model file not found or could not be removed")
                }
                emitLocalLlmEvent(ev.toString())
            } catch (e: Throwable) {
                try {
                    val ev = JSONObject()
                    ev.put("type", "server_error")
                    ev.put("ok", false)
                    ev.put("modelId", cleanId)
                    ev.put("error", e.message ?: "Failed to delete model")
                    emitLocalLlmEvent(ev.toString())
                } catch (_: Exception) {
                }
            }
        }
        return try {
            JSONObject().apply {
                put("ok", true)
                put("deleting", true)
                put("modelId", cleanId)
            }.toString()
        } catch (_: Exception) {
            "{\"ok\":true,\"deleting\":true}"
        }
    }

    /** Starts llama-server asynchronously with the requested model ID (or activeModelId if blank). */
    @JavascriptInterface
    fun startLocalLlmServer(token: String?, modelId: String?): String =
        startLocalLlmServerInternal(token, modelId, null, 0)

    /** Starts llama-server asynchronously with explicit runtimeMode and context size override. */
    @JavascriptInterface
    fun startLocalLlmServerWithOptions(
        token: String?,
        modelId: String?,
        runtimeMode: String?,
        ctxOverride: Int,
    ): String = startLocalLlmServerInternal(token, modelId, runtimeMode, ctxOverride)

    private fun startLocalLlmServerInternal(
        token: String?,
        modelId: String?,
        runtimeMode: String?,
        ctxOverride: Int,
    ): String {
        if (!matchesNativeBridgeToken(token)) return UNAUTHORIZED_JSON
        val ctx = appContext ?: return NO_CONTEXT_JSON
        return LocalLlmManager.startServerAsync(
            ctx,
            modelId,
            runtimeMode,
            ctxOverride,
            object : LocalLlmManager.EventEmitter {
                override fun onEvent(event: JSONObject?) {
                    emitLocalLlmEvent(event?.toString() ?: "{}")
                }
            },
        ).toString()
    }

    /** Stops the running llama-server process asynchronously without blocking the WebView JS thread. */
    @JavascriptInterface
    fun stopLocalLlmServer(token: String?): String {
        if (!matchesNativeBridgeToken(token)) return UNAUTHORIZED_JSON
        bridgeExecutor.execute {
            try {
                LocalLlmManager.stopServer()
                emitLocalLlmEvent("{\"type\":\"server_stopped\",\"ok\":true}")
            } catch (e: Throwable) {
                try {
                    val ev = JSONObject()
                    ev.put("type", "server_error")
                    ev.put("ok", false)
                    ev.put("error", e.message ?: "Failed to stop llama-server")
                    emitLocalLlmEvent(ev.toString())
                } catch (_: Exception) {
                }
            }
        }
        return "{\"ok\":true,\"stopping\":true}"
    }

    /** Saves local LLM settings (preserving existing hfToken on blank input unless clearHfToken=true). */
    @JavascriptInterface
    fun saveLocalLlmSettings(token: String?, settingsJson: String?): String {
        if (!matchesNativeBridgeToken(token)) return UNAUTHORIZED_JSON
        val ctx = appContext ?: return NO_CONTEXT_JSON
        return try {
            val patch = JSONObject(settingsJson ?: "{}")
            val prevCfg = LocalModelStore.loadConfig(ctx)
            val wasRunning = LocalLlmManager.isServerRunning()
            val prevLoadedModelId = LocalLlmManager.getLoadedModelId()

            val updatedCfg = LocalModelStore.updateSettings(ctx, patch)
            LocalLlmManager.updateIdleTimeoutSec(
                updatedCfg.optInt("idleTimeoutSec", LocalModelStore.DEFAULT_IDLE_TIMEOUT_SEC),
            )
            LocalLlmManager.syncAiProfile(ctx)

            val launchParamChanged =
                prevCfg.optInt("contextSize", 8192) != updatedCfg.optInt("contextSize", 8192) ||
                    prevCfg.optInt("threads", 4) != updatedCfg.optInt("threads", 4) ||
                    prevCfg.optInt("threadsBatch", LocalModelStore.DEFAULT_THREADS_BATCH) !=
                        updatedCfg.optInt("threadsBatch", LocalModelStore.DEFAULT_THREADS_BATCH) ||
                    prevCfg.optInt("batchSize", LocalLlmManager.DEFAULT_BATCH_SIZE) !=
                        updatedCfg.optInt("batchSize", LocalLlmManager.DEFAULT_BATCH_SIZE) ||
                    prevCfg.optInt("ubatchSize", LocalLlmManager.DEFAULT_UBATCH_SIZE) !=
                        updatedCfg.optInt("ubatchSize", LocalLlmManager.DEFAULT_UBATCH_SIZE) ||
                    !prevCfg.optString("flashAttn", LocalModelStore.DEFAULT_FLASH_ATTN)
                        .equals(updatedCfg.optString("flashAttn", LocalModelStore.DEFAULT_FLASH_ATTN), ignoreCase = true) ||
                    prevCfg.optInt("cacheReuse", LocalModelStore.DEFAULT_CACHE_REUSE) !=
                        updatedCfg.optInt("cacheReuse", LocalModelStore.DEFAULT_CACHE_REUSE) ||
                    prevCfg.optInt("gpuLayers", LocalModelStore.DEFAULT_GPU_LAYERS) !=
                        updatedCfg.optInt("gpuLayers", LocalModelStore.DEFAULT_GPU_LAYERS) ||
                    !prevCfg.optString("mmapMode", LocalModelStore.DEFAULT_MMAP_MODE)
                        .equals(updatedCfg.optString("mmapMode", LocalModelStore.DEFAULT_MMAP_MODE), ignoreCase = true) ||
                    prevCfg.optBoolean("mlock", LocalModelStore.DEFAULT_MLOCK) !=
                        updatedCfg.optBoolean("mlock", LocalModelStore.DEFAULT_MLOCK) ||
                    prevCfg.optInt("port", LocalModelStore.DEFAULT_PORT) !=
                        updatedCfg.optInt("port", LocalModelStore.DEFAULT_PORT) ||
                    prevCfg.optInt("reasoningBudget", LocalModelStore.DEFAULT_REASONING_BUDGET) !=
                        updatedCfg.optInt("reasoningBudget", LocalModelStore.DEFAULT_REASONING_BUDGET) ||
                    !prevCfg.optString("kvCacheQuant", "")
                        .equals(updatedCfg.optString("kvCacheQuant", ""), ignoreCase = true) ||
                    !prevCfg.optString("backend", "")
                        .equals(updatedCfg.optString("backend", ""), ignoreCase = true) ||
                    !prevCfg.optString("liteRtBackend", "")
                        .equals(updatedCfg.optString("liteRtBackend", ""), ignoreCase = true)
            val restartRequired = wasRunning && launchParamChanged

            val state = LocalLlmManager.getStateJson(ctx)
            state.put("restartRequired", restartRequired)
            if (restartRequired && patch.optBoolean("autoRestart", false) && prevLoadedModelId.isNotEmpty()) {
                val startRes = LocalLlmManager.startServerAsync(
                    ctx,
                    prevLoadedModelId,
                    null,
                    0,
                    object : LocalLlmManager.EventEmitter {
                        override fun onEvent(event: JSONObject?) {
                            emitLocalLlmEvent(event?.toString() ?: "{}")
                        }
                    },
                )
                applyLocalLlmAutoRestartResult(state, startRes)
            }
            state.toString()
        } catch (_: JSONException) {
            // Never return e.message: JSONTokener.syntaxError embeds raw settingsJson including hfToken.
            "{\"ok\":false,\"error\":\"Invalid settings JSON\"}"
        } catch (_: Exception) {
            "{\"ok\":false,\"error\":\"Failed to save local LLM settings\"}"
        }
    }

    private fun emitLocalLlmEvent(jsonPayload: String?) {
        val safeJson = escapeJsonForEvaluateJavascript(jsonPayload)
        dispatchWebJs("window.__onAgLocalLlmEvent && window.__onAgLocalLlmEvent($safeJson);")
    }

    private fun dispatchWebJs(script: String) {
        val act = currentActivity() ?: return
        if (act.isFinishing || act.isDestroyed) return
        act.runOnUiThread {
            if (act.isFinishing || act.isDestroyed) return@runOnUiThread
            val wv = act.getWebView() ?: return@runOnUiThread
            try {
                wv.evaluateJavascript(script, null)
            } catch (_: Throwable) {
            }
        }
    }

    // -------------------------------------------------------------------------
    // Google Accounts OAuth (13 methods)
    // -------------------------------------------------------------------------

    @JavascriptInterface
    fun getGoogleAccounts(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return GoogleAccountManager.getAccountsStatusJson(ctx)
    }

    @JavascriptInterface
    fun beginAddGoogleAccount(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return GoogleAccountManager.beginAddAccount(ctx)
    }

    @JavascriptInterface
    fun resumeOrAddGoogleAccount(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_SWITCH_JSON
        return GoogleAccountManager.resumeSavedAccountOrBeginAdd(ctx)
    }

    @JavascriptInterface
    fun cancelAddGoogleAccount(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return GoogleAccountManager.cancelAddAccount(ctx)
    }

    @JavascriptInterface
    fun switchGoogleAccount(token: String?, accountId: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_SWITCH_JSON
        return GoogleAccountManager.switchToAccount(ctx, accountId, "Manual switch", false)
    }

    @JavascriptInterface
    fun removeGoogleAccount(token: String?, accountId: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return GoogleAccountManager.removeAccount(ctx, accountId)
    }

    @JavascriptInterface
    fun setGoogleAccountEnabled(token: String?, accountId: String?, enabled: Boolean): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return GoogleAccountManager.setAccountEnabled(ctx, accountId, enabled)
    }

    @JavascriptInterface
    fun moveGoogleAccountPriority(token: String?, accountId: String?, delta: Int): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return GoogleAccountManager.moveAccountPriority(ctx, accountId, delta)
    }

    @JavascriptInterface
    fun resetGoogleAccountCooldown(token: String?, accountId: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return GoogleAccountManager.resetAccountCooldown(ctx, accountId)
    }

    @JavascriptInterface
    fun saveGoogleAccountSettings(
        token: String?,
        autoSwitchEnabled: Boolean,
        defaultCooldownSeconds: Int,
    ): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return GoogleAccountManager.updateSettings(ctx, autoSwitchEnabled, defaultCooldownSeconds)
    }

    @JavascriptInterface
    fun reportGoogleQuotaExhausted(
        token: String?,
        modelLabel: String?,
        resetTimestamp: String?,
        reason: String?,
    ): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_SWITCH_JSON
        return GoogleAccountManager.reportQuotaExhausted(ctx, modelLabel, resetTimestamp, reason)
    }

    @JavascriptInterface
    fun syncGoogleAccountMetadata(
        token: String?,
        email: String?,
        displayName: String?,
        planName: String?,
        quotaSummary: String?,
    ) {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return
        GoogleAccountManager.updateUserMetadata(ctx, email, displayName, planName, quotaSummary)
    }

    @JavascriptInterface
    fun syncGoogleAccountQuotaDetails(
        token: String?,
        email: String?,
        displayName: String?,
        planName: String?,
        quotaSummary: String?,
        quotaModelsJson: String?,
    ) {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return
        GoogleAccountManager.updateUserMetadata(
            ctx, email, displayName, planName, quotaSummary, quotaModelsJson,
        )
    }

    @JavascriptInterface
    fun openFullScreenAccount(token: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        val act = currentActivity() ?: return false
        act.runOnUiThread {
            if (!act.isFinishing && !act.isDestroyed) {
                act.openFullScreenAccountFromWeb()
            }
        }
        return true
    }

    // -------------------------------------------------------------------------
    // CommandCode Multi-Account (7 methods)
    // -------------------------------------------------------------------------

    @JavascriptInterface
    fun getCommandCodeAccounts(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return CommandCodeAuthManager.getAccountsStatusJson(ctx)
    }

    @JavascriptInterface
    fun beginCommandCodeLogin(token: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        val act = currentActivity() ?: return false
        act.runOnUiThread {
            if (!act.isFinishing && !act.isDestroyed) {
                CommandCodeAuthManager.beginBrowserLogin(act) { creds, err ->
                    val ctx = appContext ?: act.applicationContext
                    if (creds != null && ctx != null) {
                        CommandCodeAuthManager.applyCommandCodeConfigChange(ctx)
                    }
                    val payload = JSONObject().apply {
                        put("ok", creds != null)
                        put("name", creds?.userName ?: "")
                        put("userId", creds?.userId ?: "")
                        if (err != null) put("error", err)
                    }
                    val safeJson = escapeJsonForEvaluateJavascript(payload.toString())
                    dispatchWebJs("window.__onAgCommandCodeLoginResult && window.__onAgCommandCodeLoginResult($safeJson);")
                }
            }
        }
        return true
    }

    @JavascriptInterface
    fun importCommandCodeAuthFile(token: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        val ctx = appContext ?: return false
        bridgeExecutor.execute {
            val (creds, err) = CommandCodeAuthManager.importFromLocalAuthFile(ctx, validateOnline = true)
            if (creds != null) {
                CommandCodeAuthManager.applyCommandCodeConfigChange(ctx)
            }
            val payload = JSONObject().apply {
                put("ok", creds != null)
                put("name", creds?.userName ?: "")
                put("userId", creds?.userId ?: "")
                if (err != null) put("error", err)
            }
            val safeJson = escapeJsonForEvaluateJavascript(payload.toString())
            dispatchWebJs("window.__onAgCommandCodeLoginResult && window.__onAgCommandCodeLoginResult($safeJson);")
        }
        return true
    }

    @JavascriptInterface
    fun switchCommandCodeAccount(token: String?, accountId: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val ok = CommandCodeAuthManager.switchToAccount(ctx, accountId, enableByok = true)
        if (ok) CommandCodeAuthManager.applyCommandCodeConfigChange(ctx)
        return ok
    }

    @JavascriptInterface
    fun removeCommandCodeAccount(token: String?, accountId: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val ok = CommandCodeAuthManager.removeAccount(ctx, accountId)
        if (ok) CommandCodeAuthManager.applyCommandCodeConfigChange(ctx)
        return ok
    }

    @JavascriptInterface
    fun disconnectCommandCode(token: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val ok = CommandCodeAuthManager.disconnect(ctx)
        if (ok) CommandCodeAuthManager.applyCommandCodeConfigChange(ctx)
        return ok
    }

    @JavascriptInterface
    fun syncCommandCodeQuota(token: String?, accountId: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        bridgeExecutor.execute {
            val id = accountId?.trim().orEmpty()
            CommandCodeAuthManager.syncQuotaAsync(ctx, id, force = true) { acctId, errMsg, status ->
                val payload = JSONObject().apply {
                    put("ok", status?.ok == true)
                    put("accountId", acctId)
                    if (status != null) {
                        put("quota", status.toJson())
                    }
                    if (!errMsg.isNullOrBlank()) put("error", errMsg)
                }
                val safeJson = escapeJsonForEvaluateJavascript(payload.toString())
                dispatchWebJs("window.__onAgCommandCodeQuotaResult && window.__onAgCommandCodeQuotaResult($safeJson);")
            }
        }
        return true
    }

    // -------------------------------------------------------------------------
    // OpenCode Multi-Account (6 methods)
    // -------------------------------------------------------------------------

    @JavascriptInterface
    fun getOpenCodeAccounts(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return OpenCodeAuthManager.getAccountsStatusJson(ctx)
    }

    @JavascriptInterface
    fun beginOpenCodeLogin(token: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        val act = currentActivity() ?: return false
        act.runOnUiThread {
            if (!act.isFinishing && !act.isDestroyed) {
                OpenCodeAuthManager.openConsoleLogin(act) { opened ->
                    val payload = JSONObject().apply {
                        put("ok", opened)
                        put("consoleUrl", OpenCodeAuthManager.DEFAULT_CONSOLE_URL)
                        if (!opened) put("error", "Could not open browser for OpenCode Console.")
                    }
                    val safeJson = escapeJsonForEvaluateJavascript(payload.toString())
                    dispatchWebJs("window.__onAgOpenCodeLoginResult && window.__onAgOpenCodeLoginResult($safeJson);")
                }
            }
        }
        return true
    }

    @JavascriptInterface
    fun addOpenCodeApiKey(token: String?, apiKey: String?, label: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val key = apiKey?.trim().orEmpty()
        if (key.isEmpty()) return false
        bridgeExecutor.execute {
            val (creds, err) = OpenCodeAuthManager.addApiKeyAccount(ctx, key, label, validateOnline = true)
            if (creds != null) {
                OpenCodeAuthManager.applyOpenCodeConfigChange(ctx)
            }
            val payload = JSONObject().apply {
                put("ok", creds != null)
                put("name", creds?.email ?: label?.trim().orEmpty())
                put("email", creds?.email ?: "")
                if (err != null) put("error", err)
            }
            val safeJson = escapeJsonForEvaluateJavascript(payload.toString())
            dispatchWebJs("window.__onAgOpenCodeLoginResult && window.__onAgOpenCodeLoginResult($safeJson);")
        }
        return true
    }

    @JavascriptInterface
    fun importOpenCodeAuthFile(token: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        val ctx = appContext ?: return false
        bridgeExecutor.execute {
            val (creds, err) = OpenCodeAuthManager.importFromLocalAuthFile(ctx, validateOnline = true)
            if (creds != null) {
                OpenCodeAuthManager.applyOpenCodeConfigChange(ctx)
            }
            val payload = JSONObject().apply {
                put("ok", creds != null)
                put("name", creds?.email ?: creds?.userName ?: "")
                put("email", creds?.email ?: "")
                if (err != null) put("error", err)
            }
            val safeJson = escapeJsonForEvaluateJavascript(payload.toString())
            dispatchWebJs("window.__onAgOpenCodeLoginResult && window.__onAgOpenCodeLoginResult($safeJson);")
        }
        return true
    }

    @JavascriptInterface
    fun switchOpenCodeAccount(token: String?, accountId: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val ok = OpenCodeAuthManager.switchToAccount(ctx, accountId, enableByok = true)
        if (ok) OpenCodeAuthManager.applyOpenCodeConfigChange(ctx)
        return ok
    }

    @JavascriptInterface
    fun removeOpenCodeAccount(token: String?, accountId: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val ok = OpenCodeAuthManager.removeAccount(ctx, accountId)
        if (ok) OpenCodeAuthManager.applyOpenCodeConfigChange(ctx)
        return ok
    }

    // -------------------------------------------------------------------------
    // xAI / Grok Build Multi-Account (8 methods)
    // -------------------------------------------------------------------------

    @JavascriptInterface
    fun getXaiAccounts(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return com.paragrav.oauth.XaiAuthManager.getAccountsStatusJson(ctx)
    }

    @JavascriptInterface
    fun beginXaiOAuthLogin(
        token: String?,
        clientId: String?,
        clientSecret: String?,
        scopes: String?,
        callbackPort: String?,
    ): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        val act = currentActivity() ?: return false
        act.runOnUiThread {
            if (!act.isFinishing && !act.isDestroyed) {
                com.paragrav.oauth.XaiAuthManager.beginOAuthLogin(
                    activity = act,
                    clientId = clientId?.trim().orEmpty(),
                    clientSecret = clientSecret,
                    scopes = scopes,
                    callbackPort = callbackPort,
                ) { creds, err ->
                    val ctx = appContext
                    if (creds != null && ctx != null) {
                        com.paragrav.oauth.XaiAuthManager.applyXaiConfigChange(ctx)
                    }
                    val payload = JSONObject().apply {
                        put("ok", creds != null)
                        put("authMode", creds?.authMode ?: "oauth")
                        put("email", creds?.email ?: "")
                        put("userName", creds?.userName ?: "")
                        if (err != null) put("error", err)
                    }
                    val safeJson = escapeJsonForEvaluateJavascript(payload.toString())
                    dispatchWebJs("window.__onAgXaiLoginResult && window.__onAgXaiLoginResult($safeJson);")
                }
            }
        }
        return true
    }

    @JavascriptInterface
    fun openXaiConsole(token: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        val act = currentActivity() ?: return false
        act.runOnUiThread {
            if (!act.isFinishing && !act.isDestroyed) {
                com.paragrav.oauth.XaiAuthManager.openConsoleLogin(act) { opened ->
                    val payload = JSONObject().apply {
                        put("ok", opened)
                        put("consoleUrl", com.paragrav.oauth.XaiAuthManager.DEFAULT_CONSOLE_URL)
                        if (!opened) put("error", "Could not open xAI Console in browser.")
                    }
                    val safeJson = escapeJsonForEvaluateJavascript(payload.toString())
                    dispatchWebJs("window.__onAgXaiLoginResult && window.__onAgXaiLoginResult($safeJson);")
                }
            }
        }
        return true
    }

    @JavascriptInterface
    fun addXaiApiKey(token: String?, apiKey: String?, label: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val key = apiKey?.trim().orEmpty()
        if (key.isEmpty()) return false
        bridgeExecutor.execute {
            val (creds, err) = com.paragrav.oauth.XaiAuthManager.addApiKeyAccount(ctx, key, label, validateOnline = true)
            if (creds != null) {
                com.paragrav.oauth.XaiAuthManager.applyXaiConfigChange(ctx)
            }
            val payload = JSONObject().apply {
                put("ok", creds != null)
                put("authMode", "api_key")
                put("name", label?.trim().orEmpty())
                put("email", creds?.email ?: "")
                if (err != null) put("error", err)
            }
            val safeJson = escapeJsonForEvaluateJavascript(payload.toString())
            dispatchWebJs("window.__onAgXaiLoginResult && window.__onAgXaiLoginResult($safeJson);")
        }
        return true
    }

    @JavascriptInterface
    fun switchXaiAccount(token: String?, accountId: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val ok = com.paragrav.oauth.XaiAuthManager.switchToAccount(ctx, accountId, enableByok = true)
        if (ok) com.paragrav.oauth.XaiAuthManager.applyXaiConfigChange(ctx)
        return ok
    }

    @JavascriptInterface
    fun removeXaiAccount(token: String?, accountId: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val ok = com.paragrav.oauth.XaiAuthManager.removeAccount(ctx, accountId)
        if (ok) com.paragrav.oauth.XaiAuthManager.applyXaiConfigChange(ctx)
        return ok
    }

    @JavascriptInterface
    fun saveXaiBillingConfig(
        token: String?,
        accountId: String?,
        managementKey: String?,
        teamId: String?,
    ): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val (ok, _) = com.paragrav.oauth.XaiAuthManager.saveBillingConfig(
            ctx,
            accountId,
            managementKey,
            teamId,
        )
        if (!ok) return false
        bridgeExecutor.execute {
            val id = accountId?.trim().orEmpty()
            val hasBilling = com.paragrav.oauth.XaiAuthManager.getSavedAccounts(ctx)
                .firstOrNull { it.id == id }
                ?.let { it.teamId.isNotBlank() && it.hasManagementKey } == true
            val payload = JSONObject().apply {
                put("ok", true)
                put("accountId", id)
                put("configured", hasBilling)
            }
            val safeJson = escapeJsonForEvaluateJavascript(payload.toString())
            dispatchWebJs("window.__onAgXaiQuotaResult && window.__onAgXaiQuotaResult($safeJson);")
        }
        return true
    }

    @JavascriptInterface
    fun syncXaiQuota(token: String?, accountId: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        bridgeExecutor.execute {
            val id = accountId?.trim().orEmpty()
            com.paragrav.oauth.XaiAuthManager.syncQuotaAsync(ctx, id, force = true) { acctId, errMsg, status ->
                val payload = JSONObject().apply {
                    put("ok", status?.ok == true)
                    put("accountId", acctId)
                    if (status != null) {
                        put("quota", status.toJson())
                    }
                    if (!errMsg.isNullOrBlank()) put("error", errMsg)
                }
                val safeJson = escapeJsonForEvaluateJavascript(payload.toString())
                dispatchWebJs("window.__onAgXaiQuotaResult && window.__onAgXaiQuotaResult($safeJson);")
            }
        }
        return true
    }

    // -------------------------------------------------------------------------
    // ChatGPT Account (6 methods)
    // -------------------------------------------------------------------------

    @JavascriptInterface
    fun getChatGptAccounts(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return com.paragrav.oauth.ChatGptAuthManager.getAccountsStatusJson(ctx)
    }

    @JavascriptInterface
    fun beginChatGptOAuthLogin(token: String?, optionsJson: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        val act = currentActivity() ?: return false
        var clientId = ""
        var callbackPort = ""
        if (!optionsJson.isNullOrBlank()) {
            try {
                val opt = JSONObject(optionsJson)
                clientId = opt.optString("clientId", "").trim()
                callbackPort = opt.optString("callbackPort", "").trim()
            } catch (_: Exception) {
            }
        }
        act.runOnUiThread {
            if (!act.isFinishing && !act.isDestroyed) {
                com.paragrav.oauth.ChatGptAuthManager.beginOAuthLogin(
                    activity = act,
                    clientId = clientId,
                    callbackPort = callbackPort,
                ) { creds, err ->
                    val ctx = appContext
                    if (creds != null && ctx != null) {
                        com.paragrav.oauth.ChatGptAuthManager.applyChatGptConfigChange(ctx)
                    }
                    val payload = JSONObject().apply {
                        put("ok", creds != null)
                        put("authMode", creds?.authMode ?: "oauth")
                        put("email", creds?.email ?: "")
                        put("userName", creds?.userName ?: "")
                        if (err != null) put("error", err)
                    }
                    val safeJson = escapeJsonForEvaluateJavascript(payload.toString())
                    dispatchWebJs("window.__onAgChatGptLoginResult && window.__onAgChatGptLoginResult($safeJson);")
                }
            }
        }
        return true
    }

    @JavascriptInterface
    fun addChatGptApiKey(token: String?, apiKey: String?, label: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val key = apiKey?.trim().orEmpty()
        if (key.isEmpty()) return false
        bridgeExecutor.execute {
            val (creds, err) = com.paragrav.oauth.ChatGptAuthManager.addApiKeyAccount(ctx, key, label, validateOnline = true)
            if (creds != null) {
                com.paragrav.oauth.ChatGptAuthManager.applyChatGptConfigChange(ctx)
            }
            val payload = JSONObject().apply {
                put("ok", creds != null)
                put("authMode", "api_key")
                put("name", label?.trim().orEmpty())
                if (err != null) put("error", err)
            }
            val safeJson = escapeJsonForEvaluateJavascript(payload.toString())
            dispatchWebJs("window.__onAgChatGptLoginResult && window.__onAgChatGptLoginResult($safeJson);")
        }
        return true
    }

    @JavascriptInterface
    fun openChatGptConsole(token: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        val act = currentActivity() ?: return false
        act.runOnUiThread {
            if (!act.isFinishing && !act.isDestroyed) {
                com.paragrav.oauth.ChatGptAuthManager.openConsoleLogin(act) { opened ->
                    val payload = JSONObject().apply {
                        put("ok", opened)
                        put("consoleUrl", com.paragrav.oauth.ChatGptAuthManager.DEFAULT_CONSOLE_URL)
                        if (!opened) put("error", "Could not open OpenAI Platform console in browser.")
                    }
                    val safeJson = escapeJsonForEvaluateJavascript(payload.toString())
                    dispatchWebJs("window.__onAgChatGptLoginResult && window.__onAgChatGptLoginResult($safeJson);")
                }
            }
        }
        return true
    }

    @JavascriptInterface
    fun switchChatGptAccount(token: String?, accountId: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val ok = com.paragrav.oauth.ChatGptAuthManager.switchToAccount(ctx, accountId, enableByok = true)
        if (ok) com.paragrav.oauth.ChatGptAuthManager.applyChatGptConfigChange(ctx)
        return ok
    }

    @JavascriptInterface
    fun removeChatGptAccount(token: String?, accountId: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val ok = com.paragrav.oauth.ChatGptAuthManager.removeAccount(ctx, accountId)
        if (ok) com.paragrav.oauth.ChatGptAuthManager.applyChatGptConfigChange(ctx)
        return ok
    }

    // -------------------------------------------------------------------------
    // Claude Console Multi-Account (5 methods)
    // -------------------------------------------------------------------------

    @JavascriptInterface
    fun getClaudeAccounts(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return com.paragrav.oauth.ClaudeAuthManager.getAccountsStatusJson(ctx)
    }

    @JavascriptInterface
    fun addClaudeApiKey(token: String?, apiKey: String?, label: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val key = apiKey?.trim().orEmpty()
        if (key.isEmpty()) return false
        bridgeExecutor.execute {
            val (creds, err) = com.paragrav.oauth.ClaudeAuthManager.addApiKeyAccount(ctx, key, label, validateOnline = true)
            if (creds != null) {
                com.paragrav.oauth.ClaudeAuthManager.applyClaudeConfigChange(ctx)
            }
            val payload = JSONObject().apply {
                put("ok", creds != null)
                put("name", label?.trim().orEmpty())
                if (err != null) put("error", err)
            }
            val safeJson = escapeJsonForEvaluateJavascript(payload.toString())
            dispatchWebJs("window.__onAgClaudeLoginResult && window.__onAgClaudeLoginResult($safeJson);")
        }
        return true
    }

    @JavascriptInterface
    fun openClaudeConsole(token: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        val act = currentActivity() ?: return false
        act.runOnUiThread {
            if (!act.isFinishing && !act.isDestroyed) {
                com.paragrav.oauth.ClaudeAuthManager.openConsoleLogin(act) { opened ->
                    val payload = JSONObject().apply {
                        put("ok", opened)
                        put("consoleUrl", com.paragrav.oauth.ClaudeAuthManager.DEFAULT_CONSOLE_URL)
                        if (!opened) put("error", "Could not open Claude Console in browser.")
                    }
                    val safeJson = escapeJsonForEvaluateJavascript(payload.toString())
                    dispatchWebJs("window.__onAgClaudeLoginResult && window.__onAgClaudeLoginResult($safeJson);")
                }
            }
        }
        return true
    }

    @JavascriptInterface
    fun switchClaudeAccount(token: String?, accountId: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val ok = com.paragrav.oauth.ClaudeAuthManager.switchToAccount(ctx, accountId, enableByok = true)
        if (ok) com.paragrav.oauth.ClaudeAuthManager.applyClaudeConfigChange(ctx)
        return ok
    }

    @JavascriptInterface
    fun removeClaudeAccount(token: String?, accountId: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val ok = com.paragrav.oauth.ClaudeAuthManager.removeAccount(ctx, accountId)
        if (ok) com.paragrav.oauth.ClaudeAuthManager.applyClaudeConfigChange(ctx)
        return ok
    }

    // -------------------------------------------------------------------------
    // Engine & Voice (7 methods)
    // -------------------------------------------------------------------------

    @JavascriptInterface
    fun checkEngineReady(token: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        return engine?.isReady() ?: false
    }

    @JavascriptInterface
    fun isVoiceRecognitionAvailable(): Boolean = VoiceBridge.isRecognitionAvailable(appContext)

    @JavascriptInterface
    fun startVoiceRecognition(
        token: String?,
        sessionId: String?,
        continuous: Boolean,
        lang: String?,
    ): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        val act = currentActivity() ?: return false
        act.setVoiceSttActive(true)
        VoiceBridge.startListening(act, sessionId, continuous, lang)
        return true
    }

    @JavascriptInterface
    fun stopVoiceRecognition(token: String?, sessionId: String?) {
        if (!matchesNativeBridgeToken(token)) return
        val act = currentActivity()
        if (act != null) {
            act.setVoiceSttActive(false)
        } else {
            CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_VOICE_STT)
        }
        VoiceBridge.stopListening(act, sessionId)
    }

    @JavascriptInterface
    fun cancelVoiceRecognition(token: String?, sessionId: String?) {
        if (!matchesNativeBridgeToken(token)) return
        val act = currentActivity()
        if (act != null) {
            act.setVoiceSttActive(false)
        } else {
            CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_VOICE_STT)
        }
        VoiceBridge.cancelListening(act, sessionId)
    }

    @JavascriptInterface
    fun transcribeAudio(token: String?, base64Audio: String?, mimeType: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        val act = currentActivity()
        if (act != null) {
            act.beginVoiceTranscribe()
        } else {
            CoreServerService.acquireWakeLease(
                WakeLockHolder.LEASE_VOICE_TRANSCRIBE,
                WakeLockHolder.VOICE_LEASE_TIMEOUT_MS,
            )
        }
        return try {
            AiModelManager.transcribeAudio(ctx, base64Audio, mimeType)
        } finally {
            if (act != null) {
                act.endVoiceTranscribe()
            } else {
                CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_VOICE_TRANSCRIBE)
            }
        }
    }

    @JavascriptInterface
    fun speakText(token: String?, text: String?, lang: String?) {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null || text.isNullOrEmpty()) return
        val act = currentActivity()
        if (act != null) {
            act.setVoiceTtsActive(true)
        } else {
            CoreServerService.pulseWakeLease(
                WakeLockHolder.LEASE_VOICE_TTS,
                WakeLockHolder.VOICE_LEASE_TIMEOUT_MS,
            )
        }
        VoiceBridge.speakText(ctx, text, lang)
    }

    @JavascriptInterface
    fun stopSpeaking(token: String?) {
        if (!matchesNativeBridgeToken(token)) return
        val act = currentActivity()
        if (act != null) {
            act.setVoiceTtsActive(false)
        } else {
            CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_VOICE_TTS)
        }
        VoiceBridge.stopSpeaking()
    }

    // -------------------------------------------------------------------------
    // Catalogue & Local Plugins (6 methods)
    // -------------------------------------------------------------------------

    @JavascriptInterface
    fun listInstalledCatalogue(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return CatalogueManager.listInstalledJson(ctx)
    }

    @JavascriptInterface
    fun installCatalogueItem(token: String?, itemJson: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return CatalogueManager.installAsync(
            ctx,
            itemJson,
            object : CatalogueManager.EventEmitter {
                override fun emit(
                    jobId: String?,
                    id: String?,
                    isPlugin: Boolean,
                    status: String?,
                    message: String?,
                    done: Boolean,
                    ok: Boolean,
                ) {
                    try {
                        val ev = JSONObject().apply {
                            put("jobId", jobId ?: "")
                            put("id", id ?: "")
                            put("isPlugin", isPlugin)
                            put("status", status ?: "")
                            put("message", message ?: "")
                            put("done", done)
                            put("ok", ok)
                        }
                        val safeEv = escapeJsonForEvaluateJavascript(ev.toString())
                        dispatchWebJs("window.__onAgCatalogueEvent && window.__onAgCatalogueEvent($safeEv);")
                    } catch (_: Throwable) {
                    }
                }
            },
        )
    }

    @JavascriptInterface
    fun uninstallCatalogueItem(token: String?, id: String?, isPlugin: Boolean): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return CatalogueManager.uninstall(ctx, id, isPlugin)
    }

    @JavascriptInterface
    fun restartCoreForCatalogue(token: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        return CoreServerService.restartCore(ctx)
    }

    // -------------------------------------------------------------------------
    // Remote Desktop (9 methods)
    // -------------------------------------------------------------------------

    @JavascriptInterface
    fun getRemoteConfig(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return RemoteDesktopManager.getConfigJson(ctx)
    }

    @JavascriptInterface
    fun saveRemoteDesktop(token: String?, json: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return RemoteDesktopManager.saveDesktopJson(ctx, json)
    }

    @JavascriptInterface
    fun deleteRemoteDesktop(token: String?, id: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return RemoteDesktopManager.deleteDesktop(ctx, id)
    }

    @JavascriptInterface
    fun setRemotePreferences(token: String?, json: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return RemoteDesktopManager.setPreferencesJson(ctx, json)
    }

    @JavascriptInterface
    fun connectRemoteDesktop(token: String?, urlOrUuid: String?, name: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        val uuid = RemoteDesktopManager.extractInstanceId(urlOrUuid)
        if (uuid.isEmpty()) return false
        val act = currentActivity() ?: return false
        act.openRemoteDesktopSession(urlOrUuid ?: uuid, name)
        return true
    }

    @JavascriptInterface
    fun getRemoteWorkspaceState(token: String?): String {
        if (!matchesNativeBridgeToken(token)) return UNAUTHORIZED_JSON
        return currentActivity()?.getRemoteWorkspaceStateJson()
            ?: "{\"ok\":true,\"activeWorkspace\":\"local\",\"connected\":false,\"uuid\":\"\",\"name\":\"\"}"
    }

    @JavascriptInterface
    fun fetchRemoteInstancesAsync(token: String?, requestId: String?) {
        if (!matchesNativeBridgeToken(token)) return
        currentActivity()?.fetchRemoteInstancesAsync(requestId ?: "")
    }

    @JavascriptInterface
    fun switchToLocalWorkspace(token: String?) {
        if (!matchesNativeBridgeToken(token)) return
        currentActivity()?.switchToLocalWorkspace()
    }

    @JavascriptInterface
    fun disconnectRemoteDesktop(token: String?) {
        if (!matchesNativeBridgeToken(token)) return
        currentActivity()?.closeRemoteDesktopSession()
    }

    // -------------------------------------------------------------------------
    // Local Plugins (2 methods)
    // -------------------------------------------------------------------------

    /** Installs a local plugin folder under `~/.gemini/config/plugins/<uid>` for Gateway/API Key mode. */
    @JavascriptInterface
    fun installLocalPlugin(
        token: String?,
        uid: String?,
        name: String?,
        description: String?,
    ): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return try {
            val safeUid = sanitizePluginUid(uid)
                ?: return "{\"ok\":false,\"error\":\"Invalid plugin uid\"}"
            val pluginsDir = File(ctx.filesDir, ".gemini/config/plugins")
            val pluginDir = resolveSafePluginDir(pluginsDir, safeUid)
            if (pluginDir == null || isSymbolicLink(pluginDir)) {
                return "{\"ok\":false,\"error\":\"Invalid plugin path\"}"
            }
            if (!pluginDir.isDirectory && !pluginDir.mkdirs()) {
                return "{\"ok\":false,\"error\":\"Cannot create plugin directory\"}"
            }
            if (!PathSafety.isInside(pluginsDir, pluginDir)) {
                return "{\"ok\":false,\"error\":\"Invalid plugin path\"}"
            }
            val meta = JSONObject().apply {
                put("uid", safeUid)
                put("name", if (!name.isNullOrEmpty()) name else safeUid)
                put("description", description ?: "")
                put("version", "1.0.0")
            }
            AtomicFileWriter.writeText(File(pluginDir, "plugin.json"), meta.toString(2) + "\n")

            val skillDir = File(pluginDir, "skills/$safeUid")
            if (!PathSafety.isInside(pluginDir, skillDir) || isSymbolicLink(skillDir)) {
                return "{\"ok\":false,\"error\":\"Invalid skill path\"}"
            }
            if (!skillDir.isDirectory && !skillDir.mkdirs()) {
                return "{\"ok\":false,\"error\":\"Cannot create skill directory\"}"
            }
            val skillMd = buildString {
                append("---\nname: ").append(safeUid)
                append("\ndescription: ").append(description?.replace("\n", " ") ?: safeUid)
                append("\n---\n\n# ").append(name ?: safeUid)
                append("\n\n").append(description ?: "").append('\n')
            }
            AtomicFileWriter.writeText(File(skillDir, "SKILL.md"), skillMd)
            "{\"ok\":true}"
        } catch (e: Exception) {
            "{\"ok\":false,\"error\":" + JSONObject.quote(e.message ?: "error") + "}"
        }
    }

    /** Removes a local plugin folder under `~/.gemini/config/plugins/<uid>`. */
    @JavascriptInterface
    fun removeLocalPlugin(token: String?, uid: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return try {
            val safeUid = sanitizePluginUid(uid)
                ?: return "{\"ok\":false,\"error\":\"Invalid plugin uid\"}"
            val pluginsDir = File(ctx.filesDir, ".gemini/config/plugins")
            val pluginDir = resolveSafePluginDir(pluginsDir, safeUid)
                ?: return "{\"ok\":false,\"error\":\"Invalid plugin path\"}"
            deleteRecursive(pluginDir)
            "{\"ok\":true}"
        } catch (e: Exception) {
            "{\"ok\":false,\"error\":" + JSONObject.quote(e.message ?: "error") + "}"
        }
    }

    // -------------------------------------------------------------------------
    // Haptics, Toast, Clipboard, Terminal Context & Notifications
    // -------------------------------------------------------------------------

    /** Native-only (unannotated) reader for the persisted touch haptics toggle. */
    fun isTouchHapticsEnabled(): Boolean = touchHapticsEnabled

    /** Native-only (unannotated) reader for the persisted keep-screen-on toggle. */
    fun isKeepScreenOnEnabled(): Boolean = keepScreenOnEnabled

    /** Native-only (unannotated) reader for the persisted Ambient Glass theme JSON. */
    fun getAmbientThemeJson(): String = ambientTheme.toJson()

    private fun applyAmbientTheme(next: AmbientThemeConfig) {
        val saved = AmbientThemePrefs.save(appContext, next)
        ambientTheme = saved
        val act = currentActivity()
        val launcherVariant = ThemeController.resolveLauncherVariant(act ?: appContext)
        LauncherIconSwitcher.scheduleSwitch(launcherVariant)
        if (!MainActivity.isForegroundActive() && MainActivity.canSyncLauncherIconInBackground(appContext)) {
            LauncherIconSwitcher.applyPendingOrSync(appContext, launcherVariant)
        }
        if (act == null) return
        act.runOnUiThread {
            if (act.isFinishing || act.isDestroyed) return@runOnUiThread
            try {
                act.applyNativeThemeColorsOnUiThread()
            } catch (_: Throwable) {
            }
        }
    }

    private fun applyThemeAccent(hexOrEmpty: String) {
        ThemePrefs.saveAccent(appContext, hexOrEmpty)
        val act = currentActivity()
        val launcherVariant = ThemeController.resolveLauncherVariant(act ?: appContext)
        LauncherIconSwitcher.scheduleSwitch(launcherVariant)
        if (!MainActivity.isForegroundActive() && MainActivity.canSyncLauncherIconInBackground(appContext)) {
            LauncherIconSwitcher.applyPendingOrSync(appContext, launcherVariant)
        }
    }

    private fun applyKeepScreenOnEnabled(enabled: Boolean) {
        keepScreenOnEnabled = enabled
        KeepScreenOnPrefs.setEnabled(appContext, enabled)
        ui.setKeepScreenOn(enabled)
    }

    private fun applyTouchHapticsEnabled(enabled: Boolean) {
        touchHapticsEnabled = enabled
        TouchHapticsPrefs.setEnabled(appContext, enabled)
        val act = currentActivity() ?: return
        act.runOnUiThread {
            if (act.isFinishing || act.isDestroyed) return@runOnUiThread
            try {
                act.getWebView()?.isHapticFeedbackEnabled = enabled
                act.window?.decorView?.isHapticFeedbackEnabled = enabled
            } catch (_: Throwable) {
            }
        }
    }

    @JavascriptInterface
    fun performHapticFeedback(token: String?, type: String?) {
        if (!matchesNativeBridgeToken(token)) return
        val prefDirective = parseTouchHapticsPrefDirective(type)
        if (prefDirective != null) {
            applyTouchHapticsEnabled(prefDirective)
            return
        }
        val keepScreenOnDirective = parseKeepScreenOnPrefDirective(type)
        if (keepScreenOnDirective != null) {
            applyKeepScreenOnEnabled(keepScreenOnDirective)
            return
        }
        val ambientDirective = AmbientThemePrefs.parseDirective(type)
        if (ambientDirective != null) {
            applyAmbientTheme(ambientDirective)
            return
        }
        val accentDirective = ThemePrefs.parseAccentDirective(type)
        if (accentDirective != null) {
            applyThemeAccent(accentDirective)
            return
        }
        if (!touchHapticsEnabled) return
        val act = currentActivity() ?: return
        act.runOnUiThread {
            if (act.isFinishing || act.isDestroyed) return@runOnUiThread
            try {
                val decor = act.window?.decorView ?: return@runOnUiThread
                val feedbackConstant = when {
                    "long_press".equals(type, ignoreCase = true) -> HapticFeedbackConstants.LONG_PRESS
                    "tap".equals(type, ignoreCase = true) || "light".equals(type, ignoreCase = true) ->
                        HapticFeedbackConstants.KEYBOARD_TAP
                    else -> HapticFeedbackConstants.VIRTUAL_KEY
                }
                @Suppress("DEPRECATION")
                decor.performHapticFeedback(
                    feedbackConstant,
                    HapticFeedbackConstants.FLAG_IGNORE_GLOBAL_SETTING,
                )
            } catch (_: Throwable) {
            }
        }
    }

    /**
     * Triggers subtle native Android tactile haptics for WebView 1:1 finger-tracking gestures
     * (drawer snap, sheet dismiss, pinch snap). Strictly rejects null/blank/oversized kinds
     * and dispatches onto the host view's UI thread inside a safe try/catch.
     */
    @JavascriptInterface
    fun performTouchHaptic(kind: String?) {
        val feedbackConstant = resolveTouchHapticConstant(kind) ?: return
        if (!touchHapticsEnabled) return
        val act = currentActivity() ?: return
        try {
            val targetView = act.window?.decorView ?: return
            targetView.post {
                try {
                    targetView.performHapticFeedback(feedbackConstant)
                } catch (_: Throwable) {
                }
            }
        } catch (_: Throwable) {
        }
    }

    @JavascriptInterface
    fun showToast(token: String?, message: String?) {
        if (!matchesNativeBridgeToken(token) || message.isNullOrBlank()) return
        val act = currentActivity() ?: return
        act.runOnUiThread {
            if (act.isFinishing || act.isDestroyed) return@runOnUiThread
            try {
                val toastCtx = appContext ?: act.applicationContext ?: act
                Toast.makeText(toastCtx, message, Toast.LENGTH_SHORT).show()
            } catch (_: Throwable) {
            }
        }
    }

    @JavascriptInterface
    fun copyToClipboard(token: String?, text: String?): Boolean {
        if (!matchesNativeBridgeToken(token) || (clipboardOps == null && appContext == null)) {
            return false
        }
        val safeText = text ?: ""
        if (safeText.length > MAX_CLIPBOARD_CHARS) return false
        if (clipboardOps != null) {
            return try {
                clipboardOps.writePlainText(safeText)
            } catch (_: Throwable) {
                false
            }
        }
        val ok = AtomicBoolean(false)
        val cancelled = AtomicBoolean(false)
        val task = Runnable {
            if (cancelled.get()) return@Runnable
            try {
                val cm = resolveClipboardManager()
                if (cm != null && !cancelled.get()) {
                    cm.setPrimaryClip(ClipData.newPlainText("Paragrav", safeText))
                    ok.set(true)
                }
            } catch (_: Throwable) {
            }
        }
        return runSyncOnMainThread(task, cancelled) && ok.get()
    }

    @JavascriptInterface
    fun readClipboard(token: String?): String {
        if (!matchesNativeBridgeToken(token) || (clipboardOps == null && appContext == null)) {
            return ""
        }
        if (clipboardOps != null) {
            return try {
                clampClipboardText(clipboardOps.readPlainText())
            } catch (_: Throwable) {
                ""
            }
        }
        val result = AtomicReference("")
        val cancelled = AtomicBoolean(false)
        val task = Runnable {
            if (cancelled.get()) return@Runnable
            try {
                val cm = resolveClipboardManager()
                if (cm != null && cm.hasPrimaryClip()) {
                    val clip = cm.primaryClip
                    if (clip != null && clip.itemCount > 0) {
                        // Plain text only: avoid coerceToText(appContext) which can open
                        // content:// URIs synchronously on the Android main thread.
                        val cs = clip.getItemAt(0)?.text
                        if (cs != null) {
                            result.set(clampClipboardText(cs))
                        }
                    }
                }
            } catch (_: Throwable) {
            }
        }
        return if (runSyncOnMainThread(task, cancelled)) result.get() else ""
    }

    private fun runSyncOnMainThread(task: Runnable, cancelled: AtomicBoolean): Boolean {
        var handler: Handler? = null
        var posted: Runnable? = null
        return try {
            val mainLooper = Looper.getMainLooper()
            if (mainLooper != null && Looper.myLooper() === mainLooper) {
                task.run()
                return true
            }
            handler = getMainHandler() ?: return false
            val latch = CountDownLatch(1)
            posted = Runnable {
                try {
                    task.run()
                } finally {
                    latch.countDown()
                }
            }
            if (!handler.post(posted)) return false
            val completed = latch.await(1500, TimeUnit.MILLISECONDS)
            if (!completed) {
                cancelled.set(true)
                handler.removeCallbacks(posted)
                return false
            }
            true
        } catch (_: InterruptedException) {
            cancelled.set(true)
            if (handler != null && posted != null) {
                handler.removeCallbacks(posted)
            }
            Thread.currentThread().interrupt()
            false
        } catch (_: Throwable) {
            false
        }
    }

    @JavascriptInterface
    fun setTerminalContextActive(token: String?, active: Boolean) {
        if (!matchesNativeBridgeToken(token)) return
        terminalContextActive = active
    }

    /** Native-only state read synchronously by `AgyWebView.startActionMode`. */
    fun isTerminalContextActive(): Boolean = terminalContextActive

    /** Native-only reset called on page load / activity teardown to prevent stale terminal state. */
    fun resetTerminalContext() {
        terminalContextActive = false
    }

    private fun resolveClipboardManager(): ClipboardManager? {
        val act = currentActivity()
        val preferred: Context? = if (act != null && !act.isFinishing && !act.isDestroyed) act else appContext
        var cm = preferred?.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
        if (cm == null && preferred !== appContext && appContext != null) {
            cm = appContext.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
        }
        return cm
    }

    @JavascriptInterface
    fun hasNotificationPermission(token: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        return AgentNotificationManager.hasNotificationPermission(ctx)
    }

    @JavascriptInterface
    fun requestNotificationPermission(token: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        AgentNotificationManager.ensureChannelsForContext(ctx)
        if (AgentNotificationManager.hasNotificationPermission(ctx)) return false
        val targetSdk = AgentNotificationManager.resolveTargetSdkVersion(ctx)
        val strategy = AgentNotificationManager.resolvePermissionRequestStrategy(
            Build.VERSION.SDK_INT, targetSdk, false,
        )
        if (strategy == AgentNotificationManager.PermissionRequestStrategy.UNAVAILABLE ||
            strategy == AgentNotificationManager.PermissionRequestStrategy.ALREADY_GRANTED
        ) {
            return false
        }
        val act = currentActivity()
        if (act == null || act.isFinishing || act.isDestroyed) return false
        act.runOnUiThread {
            if (!act.isFinishing && !act.isDestroyed) {
                act.requestPostNotificationsPermission()
            }
        }
        return true
    }

    @JavascriptInterface
    fun showAgentNotification(
        token: String?,
        tag: String?,
        title: String?,
        body: String?,
        silent: Boolean,
        cascadeId: String?,
    ): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        if (AgentNotificationManager.shouldSuppressNotification(
                tag,
                body,
                MainActivity.isLocalWorkspaceForeground(),
            )
        ) {
            return false
        }
        return AgentNotificationManager.show(ctx, tag, title, body, silent, cascadeId)
    }

    @JavascriptInterface
    fun cancelAgentNotification(token: String?, tag: String?) {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return
        AgentNotificationManager.cancel(ctx, tag)
    }

    @JavascriptInterface
    fun cancelAgentNotificationsForConversation(token: String?, cascadeId: String?) {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return
        AgentNotificationManager.cancelByCascadeId(ctx, cascadeId)
    }

    @JavascriptInterface
    fun isAppInForeground(token: String?): Boolean {
        if (!matchesNativeBridgeToken(token)) return false
        return MainActivity.isLocalWorkspaceForeground()
    }

    /** Saves a downloaded blob only for scripts holding the top-level document token. */
    @JavascriptInterface
    fun saveBlob(token: String?, base64Data: String?, filename: String?, mimeType: String?) {
        if (!matchesNativeBridgeToken(token)) return
        val act = currentActivity() ?: return
        if (act.isFinishing || act.isDestroyed) return
        act.runOnUiThread {
            if (!act.isFinishing && !act.isDestroyed) {
                FileDownloader.handleBlobData(act, base64Data, filename, mimeType)
            }
        }
    }

    // -------------------------------------------------------------------------
    // In-App GitHub Releases Updater (6 methods)
    // -------------------------------------------------------------------------

    @JavascriptInterface
    fun getAppUpdateState(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        val appJson = AppUpdateManager.getStateJson(ctx)
        return try {
            JSONObject(appJson).apply {
                put("core", JSONObject(CoreUpdateManager.getStateJson(ctx)))
            }.toString()
        } catch (_: Throwable) {
            appJson
        }
    }

    @JavascriptInterface
    fun checkForAppUpdates(token: String?, force: Boolean): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return AppUpdateManager.checkForUpdatesAsync(ctx, force)
    }

    @JavascriptInterface
    fun downloadAppUpdate(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return AppUpdateManager.startDownloadAsync(ctx)
    }

    @JavascriptInterface
    fun cancelAppUpdateDownload(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return AppUpdateManager.cancelDownload(ctx)
    }

    @JavascriptInterface
    fun installAppUpdate(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return AppUpdateManager.installReadyUpdate(ctx)
    }

    @JavascriptInterface
    fun setAppUpdatePrefs(token: String?, prefsJson: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return AppUpdateManager.updatePreferences(ctx, prefsJson)
    }

    // -------------------------------------------------------------------------
    // Dual-Engine OpenCode Switcher Bridge (10 token-gated methods)
    // -------------------------------------------------------------------------

    @JavascriptInterface
    fun getEngineStatus(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return EngineManager.getStatusJson(ctx)
    }

    @JavascriptInterface
    fun switchEngine(token: String?, engineId: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        return EngineManager.switchEngine(ctx, engineId)
    }

    @JavascriptInterface
    fun installOpenCodeBinary(token: String?, customUrl: String?, expectedSha256: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        OpenCodeInstaller.addListener(openCodeInstallerListener)
        if (OpenCodeInstaller.isRunning()) return true
        return OpenCodeInstaller.installAsync(ctx, customUrl, expectedSha256, null)
    }

    @JavascriptInterface
    fun cancelOpenCodeInstall(token: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        OpenCodeInstaller.cancel()
        return true
    }

    @JavascriptInterface
    fun importOpenCodeBinary(token: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        val act = currentActivity() ?: return false
        if (act.isFinishing || act.isDestroyed) return false
        act.runOnUiThread {
            if (!act.isFinishing && !act.isDestroyed) {
                act.startActivityForResult(
                    Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
                        addCategory(Intent.CATEGORY_OPENABLE)
                        type = "*/*"
                    },
                    MainActivity.REQUEST_OPENCODE_BINARY_IMPORT
                )
            }
        }
        return true
    }

    @JavascriptInterface
    fun syncOpenCodeConfig(token: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        return OpenCodeSupervisor.syncConfigForContext(ctx)
    }

    @JavascriptInterface
    fun setOpenCodeAutoSync(token: String?, enabled: Boolean): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        OpenCodePrefs.setAutoSyncByok(ctx, enabled)
        return true
    }

    @JavascriptInterface
    fun getOpenCodeDiagnostics(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return EngineManager.getDiagnosticsJson(ctx)
    }

    @JavascriptInterface
    fun uninstallOpenCodeBinary(token: String?): String {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return UNAUTHORIZED_JSON
        return EngineManager.uninstallOpenCode(ctx)
    }

    @JavascriptInterface
    fun checkOpenCodeUpdate(token: String?): Boolean {
        val ctx = appContext
        if (!matchesNativeBridgeToken(token) || ctx == null) return false
        OpenCodeInstaller.addListener(openCodeInstallerListener)
        return OpenCodeInstaller.checkUpdateAsync(ctx, null)
    }

    // -------------------------------------------------------------------------
    // Native-only helpers (unannotated)
    // -------------------------------------------------------------------------

    fun isEngineReady(): Boolean = engine?.isReady() ?: false

    fun getEnginePort(): Int = engine?.getPort() ?: 0

    fun getEngineBaseUrl(): String = engine?.getBaseUrl() ?: ""

    fun getCsrfToken(): String = engine?.getCsrfToken() ?: ""

    fun getHubAuthSecret(): String = engine?.getHubAuthSecret() ?: ""

    fun getConfig(): String = config?.get() ?: "{}"

    /** Native-only token inserted into the trusted top-level document. */
    fun getBlobBridgeToken(): String = blobBridgeToken

    internal fun matchesNativeBridgeToken(candidate: String?): Boolean =
        matchesTokenConstantTime(blobBridgeToken, candidate)

    companion object {
        const val MAX_CLIPBOARD_CHARS: Int = 256_000
        private const val CLIENT_STORAGE_PREFS = "paragrav_client_storage"
        private const val MAX_CLIENT_STORAGE_DELTA_CHARS = 1024 * 1024
        private const val MAX_CLIENT_STORAGE_BATCH_KEYS = 512
        private const val MAX_CLIENT_STORAGE_KEY_CHARS = 256

        private const val UNAUTHORIZED_JSON = "{\"ok\":false,\"error\":\"Unauthorized bridge call\"}"
        private const val UNAUTHORIZED_SWITCH_JSON =
            "{\"ok\":false,\"switched\":false,\"error\":\"Unauthorized bridge call\"}"
        private const val NO_CONTEXT_JSON =
            "{\"ok\":false,\"error\":\"Application context unavailable\"}"

        private val secureRandom = SecureRandom()
        private val HEX_CHARS = "0123456789abcdef".toCharArray()
        private val workerCounter = AtomicInteger(1)

        /** Bounded daemon pool replacing ad-hoc per-call Thread spawns across bridge async jobs. */
        private val bridgeExecutor: ExecutorService = ThreadPoolExecutor(
            4,
            4,
            30L,
            TimeUnit.SECONDS,
            LinkedBlockingQueue(64),
            ThreadFactory { r ->
                Thread(r, "AgyBridgeWorker-${workerCounter.getAndIncrement()}").apply {
                    isDaemon = true
                }
            },
            ThreadPoolExecutor.CallerRunsPolicy(),
        ).apply { allowCoreThreadTimeOut(true) }

        @JvmStatic
        internal fun clampClipboardText(cs: CharSequence?): String {
            if (cs.isNullOrEmpty()) return ""
            return if (cs.length > MAX_CLIPBOARD_CHARS) {
                cs.subSequence(0, MAX_CLIPBOARD_CHARS).toString()
            } else {
                cs.toString()
            }
        }

        /**
         * Escapes JSON text for safe embedding as a JS literal inside `WebView.evaluateJavascript`.
         * Prevents ES2018 JS SyntaxErrors from U+2028/U+2029 line terminators and closing script tags.
         */
        @JvmStatic
        fun escapeJsonForEvaluateJavascript(jsonPayload: String?): String {
            val safeJson = if (!jsonPayload.isNullOrBlank()) jsonPayload else "{}"
            return safeJson
                .replace("\u2028", "\\u2028")
                .replace("\u2029", "\\u2029")
                .replace("</", "<\\/")
        }

        /**
         * Validates a local plugin UID as a strict single path segment.
         * Rejects null/blank, leading dots (`.`, `..`, `.hidden`), path separators,
         * `..` sequences, or any character outside `[a-zA-Z0-9._-]`.
         */
        @JvmStatic
        internal fun sanitizePluginUid(uid: String?): String? {
            if (uid == null) return null
            val trimmed = uid.trim()
            if (trimmed.isEmpty() || trimmed.length > 128) return null
            if (trimmed[0] == '.' || trimmed.contains("..")) return null
            for (i in 0 until trimmed.length) {
                val c = trimmed[i]
                val ok = (c in 'a'..'z') || (c in 'A'..'Z') || (c in '0'..'9') ||
                    c == '.' || c == '_' || c == '-'
                if (!ok) return null
            }
            return trimmed
        }

        /**
         * Resolves a strict child directory for `uid` under `pluginsDir`, verifying
         * canonical containment via [PathSafety.isInside] and rejecting root or symlink escapes.
         */
        @JvmStatic
        @Throws(IOException::class)
        internal fun resolveSafePluginDir(pluginsDir: File?, uid: String?): File? {
            if (pluginsDir == null) return null
            val safeUid = sanitizePluginUid(uid) ?: return null
            val pluginDir = File(pluginsDir, safeUid)
            if (isSymbolicLink(pluginDir)) {
                return null
            }
            val canonRoot = pluginsDir.canonicalPath
            val canonTarget = pluginDir.canonicalPath
            if (canonTarget == canonRoot || !PathSafety.isInside(pluginsDir, pluginDir)) {
                return null
            }
            // On Windows JDKs, File.canonicalPath does not resolve NTFS symlinks/junctions;
            // cross-check with Path.toRealPath() when available (JVM / Android API 26+).
            val realRoot = resolveRealPathOrNull(pluginsDir)
            val realTarget = resolveRealPathOrNull(pluginDir)
            if (realRoot != null && realTarget != null && !isStrictChildPath(realRoot, realTarget)) {
                return null
            }
            return pluginDir
        }

        private fun isStrictChildPath(rootPath: String, targetPath: String): Boolean {
            if (targetPath == rootPath) return false
            val prefix = if (rootPath.endsWith(File.separatorChar)) {
                rootPath
            } else {
                rootPath + File.separatorChar
            }
            return targetPath.startsWith(prefix)
        }

        private fun resolveRealPathOrNull(f: File): String? {
            return try {
                val pathClass = Class.forName("java.nio.file.Path")
                val linkOptionClass = Class.forName("java.nio.file.LinkOption")
                val emptyLinkOptions = java.lang.reflect.Array.newInstance(linkOptionClass, 0)
                val path = File::class.java.getMethod("toPath").invoke(f) ?: return null
                val realPath = pathClass.getMethod("toRealPath", emptyLinkOptions.javaClass)
                    .invoke(path, emptyLinkOptions) ?: return null
                realPath.toString()
            } catch (_: Throwable) {
                null
            }
        }

        @JvmStatic
        internal fun isSymbolicLink(f: File?): Boolean {
            if (f == null) return false
            // 1. Android API 21+ (including API 24-25 where java.nio.file is absent): native lstat(2)
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
                try {
                    val st = Os.lstat(f.path)
                    if (st != null) {
                        return OsConstants.S_ISLNK(st.st_mode)
                    }
                } catch (_: ErrnoException) {
                    return false
                } catch (_: Throwable) {
                    // Pure-JVM unit tests using tools/android.jar stubs throw RuntimeException("Stub!")
                }
            }
            // 2. Pure JVM / Android API 26+: java.nio.file.Files.isSymbolicLink
            try {
                val filesClass = Class.forName("java.nio.file.Files")
                val pathClass = Class.forName("java.nio.file.Path")
                val path = File::class.java.getMethod("toPath").invoke(f)
                val res = filesClass.getMethod("isSymbolicLink", pathClass).invoke(null, path)
                if (res is Boolean) return res
            } catch (_: Throwable) {
            }
            // 3. Conservative canonical-parent fallback
            return try {
                val parent = f.parentFile
                val fileInCanonDir = if (parent != null) {
                    File(parent.canonicalFile, f.name)
                } else {
                    f.absoluteFile
                }
                fileInCanonDir.canonicalFile != fileInCanonDir.absoluteFile
            } catch (_: IOException) {
                true
            }
        }

        private fun deleteViaNioIfAvailable(f: File): Boolean {
            return try {
                val filesClass = Class.forName("java.nio.file.Files")
                val pathClass = Class.forName("java.nio.file.Path")
                val path = File::class.java.getMethod("toPath").invoke(f) ?: return false
                val res = filesClass.getMethod("deleteIfExists", pathClass).invoke(null, path)
                res as? Boolean ?: false
            } catch (_: Throwable) {
                false
            }
        }

        @JvmStatic
        internal fun deleteRecursive(f: File?) {
            if (f == null) return
            if (isSymbolicLink(f)) {
                // Unlink the symlink itself without recursing into its target directory.
                if (!f.delete()) {
                    deleteViaNioIfAvailable(f)
                }
                return
            }
            if (!f.exists()) return
            if (f.isDirectory) {
                val children = f.listFiles()
                if (children != null) {
                    for (c in children) {
                        deleteRecursive(c)
                    }
                }
            }
            if (!f.delete()) {
                deleteViaNioIfAvailable(f)
            }
        }

        internal const val MAX_TOUCH_HAPTIC_KIND_CHARS = 32
        internal const val HAPTIC_PREF_ON = "__pref:touch_haptics=1"
        internal const val HAPTIC_PREF_OFF = "__pref:touch_haptics=0"
        internal const val KEEP_SCREEN_ON_PREF_ON = "__pref:keep_screen_on=1"
        internal const val KEEP_SCREEN_ON_PREF_OFF = "__pref:keep_screen_on=0"

        /**
         * Parses a token-gated touch-haptics preference sync directive passed through
         * [performHapticFeedback] so native Android touch haptics stay in sync with the
         * WebView Settings toggle without adding new `@JavascriptInterface` methods.
         */
        @JvmStatic
        internal fun parseTouchHapticsPrefDirective(type: String?): Boolean? {
            if (type == null || type.length > MAX_TOUCH_HAPTIC_KIND_CHARS) return null
            val normalized = type.trim()
            return when {
                HAPTIC_PREF_ON.equals(normalized, ignoreCase = true) ||
                    "__pref:touch_haptics=true".equals(normalized, ignoreCase = true) -> true
                HAPTIC_PREF_OFF.equals(normalized, ignoreCase = true) ||
                    "__pref:touch_haptics=false".equals(normalized, ignoreCase = true) -> false
                else -> null
            }
        }

        /**
         * Parses a token-gated keep-screen-on preference sync directive passed through
         * [performHapticFeedback] so [MainActivity]'s `FLAG_KEEP_SCREEN_ON` stays in sync
         * with the WebView Settings toggle without adding new `@JavascriptInterface` methods.
         */
        @JvmStatic
        internal fun parseKeepScreenOnPrefDirective(type: String?): Boolean? {
            if (type == null || type.length > MAX_TOUCH_HAPTIC_KIND_CHARS) return null
            val normalized = type.trim()
            return when {
                KEEP_SCREEN_ON_PREF_ON.equals(normalized, ignoreCase = true) ||
                    "__pref:keep_screen_on=true".equals(normalized, ignoreCase = true) -> true
                KEEP_SCREEN_ON_PREF_OFF.equals(normalized, ignoreCase = true) ||
                    "__pref:keep_screen_on=false".equals(normalized, ignoreCase = true) -> false
                else -> null
            }
        }

        /**
         * Resolves an allowlisted gesture haptic `kind` to an Android [HapticFeedbackConstants]
         * value, or `null` if blank, unrecognized, or exceeding [MAX_TOUCH_HAPTIC_KIND_CHARS].
         */
        @JvmStatic
        internal fun resolveTouchHapticConstant(
            kind: String?,
            sdkInt: Int = Build.VERSION.SDK_INT,
        ): Int? {
            if (kind == null || kind.length > MAX_TOUCH_HAPTIC_KIND_CHARS) return null
            val normalized = kind.trim()
            if (normalized.isEmpty()) return null
            return when {
                "clock_tick".equals(normalized, ignoreCase = true) ->
                    HapticFeedbackConstants.CLOCK_TICK
                "confirm".equals(normalized, ignoreCase = true) ->
                    if (sdkInt >= Build.VERSION_CODES.R) {
                        HapticFeedbackConstants.CONFIRM
                    } else {
                        HapticFeedbackConstants.VIRTUAL_KEY
                    }
                "reject".equals(normalized, ignoreCase = true) ->
                    if (sdkInt >= Build.VERSION_CODES.R) {
                        HapticFeedbackConstants.REJECT
                    } else {
                        HapticFeedbackConstants.LONG_PRESS
                    }
                "light".equals(normalized, ignoreCase = true) ->
                    HapticFeedbackConstants.KEYBOARD_TAP
                else -> null
            }
        }

        @JvmStatic
        internal fun applyLocalLlmAutoRestartResult(state: JSONObject, startRes: JSONObject?) {
            if (startRes == null) {
                state.put("restarting", false)
                return
            }
            val restarting = startRes.optBoolean("starting", false)
            val alreadyRunning = startRes.optBoolean("alreadyRunning", false)
            state.put("restarting", restarting)
            if (alreadyRunning) {
                state.put("alreadyRunning", true)
                state.put("restartRequired", false)
                val freshStatus = startRes.optJSONObject("status")
                if (freshStatus != null) {
                    val prevServer = state.optJSONObject("server")
                    val recentLog = prevServer?.optString("recentLog", "") ?: ""
                    val npuName = prevServer?.optString("npuName", "") ?: ""
                    val merged = JSONObject(freshStatus.toString())
                    if (recentLog.isNotEmpty() && !merged.has("recentLog")) {
                        merged.put("recentLog", recentLog)
                    }
                    if (merged.optString("npuName", "").isEmpty() && npuName.isNotEmpty()) {
                        merged.put("npuName", npuName)
                    }
                    state.put("server", merged)
                }
            }
        }

        @JvmStatic
        internal fun matchesTokenConstantTime(expectedToken: String?, candidate: String?): Boolean {
            if (expectedToken == null || candidate == null) return false
            return try {
                val expected = expectedToken.toByteArray(StandardCharsets.UTF_8)
                val actual = candidate.toByteArray(StandardCharsets.UTF_8)
                MessageDigest.isEqual(expected, actual)
            } catch (_: Exception) {
                false
            }
        }

        private fun createBlobBridgeToken(): String {
            val random = ByteArray(32)
            secureRandom.nextBytes(random)
            val encoded = CharArray(random.size * 2)
            for (i in random.indices) {
                val value = random[i].toInt() and 0xFF
                encoded[i * 2] = HEX_CHARS[value ushr 4]
                encoded[i * 2 + 1] = HEX_CHARS[value and 0x0F]
            }
            return String(encoded)
        }
    }
}
