package com.paragrav.ui

import android.Manifest
import android.app.Activity
import android.app.KeyguardManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.os.PowerManager
import android.provider.Settings
import android.util.Log
import android.view.Window
import android.view.WindowManager
import android.webkit.PermissionRequest
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import com.paragrav.ai.local.LocalLlmManager
import com.paragrav.ai.local.LocalModelStore
import com.paragrav.bridge.AndroidBridge
import com.paragrav.core.AgentNotificationManager
import com.paragrav.core.BatteryOptimization
import com.paragrav.core.CoreRuntimeState
import com.paragrav.core.CoreServerService
import com.paragrav.core.CoreServiceLauncher
import com.paragrav.core.WakeLockHolder
import com.paragrav.oauth.GoogleAccountManager
import com.paragrav.oauth.OAuthManager
import com.paragrav.remote.RemoteAuthClient
import com.paragrav.remote.RemoteSessionHost
import com.paragrav.runtime.CoreInstallRecovery
import com.paragrav.runtime.RuntimeConfig
import com.paragrav.runtime.RuntimeManager
import com.paragrav.runtime.RuntimePaths
import com.paragrav.shell.ShizukuBridge
import com.paragrav.theme.AmbientThemePrefs
import com.paragrav.theme.LauncherIconSwitcher
import com.paragrav.theme.ThemeColors
import com.paragrav.theme.ThemeController
import com.paragrav.theme.ThemeManager
import com.paragrav.theme.ThemeResolver
import com.paragrav.ui.download.FileDownloader
import com.paragrav.ui.lifecycle.AppLifecycle
import com.paragrav.ui.lifecycle.BackNavigator
import com.paragrav.ui.lifecycle.ThemeRefresher
import com.paragrav.ui.sheets.NativeAiModelsSheet
import com.paragrav.ui.sheets.NativeEngineSheet
import com.paragrav.ui.sheets.NativeRemoteSheet
import com.paragrav.ui.sheets.NativeSheetRouter
import com.paragrav.ui.sheets.NativeSheetTheme
import com.paragrav.ui.sheets.OpenCodeAiModelsDialog
import com.paragrav.ui.sheets.SheetHostContext
import com.paragrav.ui.splash.SplashController
import com.paragrav.ui.startup.FilesystemStartupProgress
import com.paragrav.ui.startup.SplashTimeoutPolicy
import com.paragrav.ui.startup.StartupProgress
import com.paragrav.ui.storage.StorageAccessPolicy
import com.paragrav.ui.storage.StorageAccessPrefs
import com.paragrav.ui.storage.StorageAccessScreen
import com.paragrav.ui.touch.TouchHapticsPrefs
import com.paragrav.ui.touch.TouchMotionHelper
import com.paragrav.ui.webview.AgyWebChromeClient
import com.paragrav.ui.webview.AppLoader
import com.paragrav.ui.webview.DesktopModePrefs
import com.paragrav.ui.webview.WebViewHost
import com.paragrav.ui.webview.WebViewLifecycle
import com.paragrav.BuildConfig
import com.paragrav.runtime.CoreInstaller
import com.paragrav.ui.sheets.NativeCoreSetupSheet
import com.paragrav.update.AppUpdateManager
import com.paragrav.util.DocumentsContractHelper
import com.paragrav.util.SensitiveDataRedactor
import com.paragrav.util.ViewParams
import com.paragrav.voice.VoiceBridge
import org.json.JSONObject
import java.io.File
import java.lang.ref.WeakReference
import java.util.ArrayList

/**
 * Activity host: builds the WebView, starts [CoreServerService], shows the
 * native splash until the core UI has rendered, and wires stock theming,
 * smooth IME inset animation, OAuth, Remote Desktop, Voice Mode, and agent
 * notifications.
 */
open class MainActivity : Activity(), WebViewHost.Listener, AgyWebChromeClient.FileChooserCallback {

    private var filePathCallback: ValueCallback<Array<Uri>>? = null
    private var pendingWebPermissionRequest: PermissionRequest? = null
    private var pendingAudioGrantedCallback: Runnable? = null
    private var pendingAudioDeniedCallback: Runnable? = null

    private var themeManager: ThemeManager? = null
    private var oauthManager: OAuthManager? = null
    private var runtimeManager: RuntimeManager? = null
    private var shizukuBridge: ShizukuBridge? = null
    private var androidBridge: AndroidBridge? = null
    private var webViewHost: WebViewHost? = null
    private var splash: SplashController? = null
    private var storageAccessScreen: StorageAccessScreen? = null
    private var startupProgress: StartupProgress? = null
    private var splashTimeoutState: SplashTimeoutPolicy.State? = null
    private var storagePromptFromDownload: Boolean = false
    private var rootLayout: FrameLayout? = null
    @Volatile
    private var nativeSheetRouter: NativeSheetRouter? = null
    private val sheetRouterLock = Any()

    // Exact private volatile fields retained for reflection parity (AgentNotificationManagerTest).
    @Volatile
    private var remoteSessionHost: RemoteSessionHost? = null

    @Volatile
    private var remoteDesktopShowing: Boolean = false

    @Volatile
    private var awaitingNotificationSettingsResult: Boolean = false

    private var appLoaded: Boolean = false
    private var activityStarted: Boolean = false
    private var coreServiceStarted: Boolean = false
    private var awaitingStoragePermissionResult: Boolean = false
    private var sawStopWhileAwaitingStorage: Boolean = false
    private var deferBatteryOptOnceForNotificationPrompt: Boolean = false

    @Volatile
    private var suppressLauncherSwitchOnStop: Boolean = false

    @Volatile
    private var activityResumed: Boolean = false

    @Volatile
    private var pendingNotificationTag: String? = null

    @Volatile
    private var pendingNotificationCascadeId: String? = null

    @Volatile
    private var pendingNotificationCapturedAtMs: Long = 0L

    @Volatile
    private var pendingNotificationAttempts: Int = 0

    private var webViewTimersSuspended: Boolean = false
    private var resumeDeferredForKeyguard: Boolean = false
    private val voiceStateLock = Any()
    private val remoteHostLock = Any()

    @Volatile
    private var voiceModeActive: Boolean = false

    @Volatile
    private var voiceModeExpiresAtMs: Long = 0L

    private var voiceSttActive: Boolean = false
    private var voiceSttExpiresAtMs: Long = 0L
    private var voiceTtsActive: Boolean = false
    private var voiceTtsExpiresAtMs: Long = 0L
    private var voiceTranscribeCount: Int = 0
    private var voiceTranscribeExpiresAtMs: Long = 0L
    private var loadedGeneration: Int = -1
    private var preloadedLaunchGeneration: Int = -1
    private var splashDeadline: Long = 0L
    private var initialResumeCompleted: Boolean = false
    private var pendingBatteryOptPrompt: Boolean = false
    private var pendingFatalError: String? = null
    private var rendererCrashCount: Int = 0
    private var rendererCrashWindowStartMs: Long = 0L

    private val handler: Handler = Handler(Looper.getMainLooper())

    private val initWebViewRunnable = Runnable {
        if (!isFinishing && !isDestroyed) {
            ensureWebViewHost()
            watchCore()
        }
    }

    private val coreStateListener = CoreRuntimeState.StateListener {
        handler.post {
            if (!isFinishing && !isDestroyed) {
                watchCore()
            }
        }
    }

    private val splashWatchdog = Runnable {
        val sp = splash
        if (appLoaded && CoreRuntimeState.serverUrl != null &&
            !CoreRuntimeState.restarting &&
            sp != null && !sp.isFatalShown()
        ) {
            Log.w(TAG, "watchdog: auto-dismissing splash after timeout")
            dismissSplash()
        }
    }

    /**
     * Runs for the whole activity life: it drives the splash, loads the app on
     * ready, and keeps watching for a post-ready core death.
     */
    private val pollServer: Runnable = object : Runnable {
        override fun run() {
            watchCore()
            if (activityResumed) {
                val fast = !appLoaded || CoreRuntimeState.restarting || CoreRuntimeState.serverUrl == null
                handler.postDelayed(
                    this,
                    if (fast) POLL_STARTUP_INTERVAL_MS else POLL_READY_INTERVAL_MS,
                )
            }
        }
    }

    private fun watchCore() {
        val error = CoreRuntimeState.lastError
        if (error != null) {
            if (CoreRuntimeState.restarting) {
                splash?.showTransient(error)
            } else {
                splash?.showFatalError(error)
            }
            return
        }
        updateSplashPreparation()
        if (CoreRuntimeState.serverUrl != null) {
            val host = ensureWebViewHost() ?: return
            splashDeadline = WakeLockHolder.monotonicNowMs() + SPLASH_TIMEOUT_MS
            val generation = CoreRuntimeState.readyGeneration
            val activeGen = CoreRuntimeState.activeLaunchGeneration
            val preloadFailed = activeGen > 0 && CoreRuntimeState.consumePreloadFailed(activeGen)
            if (preloadFailed && preloadedLaunchGeneration == activeGen) {
                preloadedLaunchGeneration = -1
            }
            val needsInitialOrGenLoad = !appLoaded || generation != loadedGeneration
            val needsPreloadRecovery = preloadFailed && preloadedLaunchGeneration != activeGen
            if (needsInitialOrGenLoad || needsPreloadRecovery) {
                appLoaded = true
                loadedGeneration = generation
                pendingFatalError = null
                splash?.clearFatal()
                val alreadyPreloaded = activeGen > 0 &&
                    preloadedLaunchGeneration == activeGen &&
                    !preloadFailed
                if (!alreadyPreloaded) {
                    if (generation > 1) {
                        splash?.showLoading()
                    }
                    preloadedLaunchGeneration = activeGen
                    host.loadApp()
                } else {
                    dispatchPendingNotificationClick()
                }
                handler.removeCallbacks(splashWatchdog)
                handler.postDelayed(splashWatchdog, 10000L)
            }
            return
        }
        // Early parallel preload: once CoreLauncher has extracted assets/web, locked in
        // the finalized loopback HTTPS port, and spawned language_server, start loading
        // CSS/patches and stream-parsing generated/main.js immediately in parallel.
        val activeGen = CoreRuntimeState.activeLaunchGeneration
        if (!CoreRuntimeState.restarting && activeGen > 0 &&
            preloadedLaunchGeneration != activeGen &&
            CoreRuntimeState.failedPreloadLaunchGeneration != activeGen
        ) {
            val host = webViewHost ?: ensureWebViewHost()
            if (host != null) {
                preloadedLaunchGeneration = activeGen
                pendingFatalError = null
                splash?.clearFatal()
                host.loadApp()
            }
            return
        }
        val sp = splash
        if (appLoaded && CoreRuntimeState.restarting && sp != null && !sp.isFatalShown()) {
            sp.showLoading()
        }
        if (CoreRuntimeState.serverUrl == null && sp != null && !sp.isFatalShown()) {
            val now = WakeLockHolder.monotonicNowMs()
            val snapshot = currentStartupSnapshot()
            val state = splashTimeoutState ?: SplashTimeoutPolicy.initial(now).also {
                splashTimeoutState = it
            }
            val next = SplashTimeoutPolicy.onProgress(state, now, snapshot)
            splashTimeoutState = next
            if (SplashTimeoutPolicy.shouldShowFatal(next, now, snapshot, SPLASH_TIMEOUT_MS)) {
                sp.showFatalError("core did not start within ${SPLASH_TIMEOUT_MS / 1000L}s")
            }
        }
    }

    private fun currentStartupSnapshot(): StartupProgress.Snapshot {
        val progress = startupProgress ?: FilesystemStartupProgress.observe(filesDir, applicationContext).also {
            startupProgress = it
        }
        return progress.snapshot()
    }

    private fun updateSplashPreparation() {
        val sp = splash ?: return
        if (sp.isFatalShown() || storageAccessScreen?.isVisible() == true) {
            return
        }
        val now = WakeLockHolder.monotonicNowMs()
        val state = splashTimeoutState ?: SplashTimeoutPolicy.initial(now).also {
            splashTimeoutState = it
        }
        sp.updatePreparation(
            currentStartupSnapshot(),
            SplashTimeoutPolicy.showPreparingCopy(state, now),
            SplashTimeoutPolicy.showLongerThanUsual(state, now),
        )
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        try {
            val splashThemeName = if (ThemeController.resolveLauncherDark(this)) {
                "SplashThemeDark"
            } else {
                "SplashThemeLight"
            }
            val splashThemeId = resources?.getIdentifier(splashThemeName, "style", packageName) ?: 0
            if (splashThemeId != 0) {
                setTheme(splashThemeId)
            }
        } catch (_: Throwable) {
        }
        super.onCreate(savedInstanceState)
        CoreServerService.cancelPendingProcessExit()
        activeActivity = this
        requestWindowFeature(Window.FEATURE_NO_TITLE)
        window.addFlags(WindowManager.LayoutParams.FLAG_DRAWS_SYSTEM_BAR_BACKGROUNDS)
        if (KeepScreenOnPrefs.isEnabled(this)) {
            window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        }
        try {
            window.decorView.isHapticFeedbackEnabled = TouchHapticsPrefs.isEnabled(this)
        } catch (_: Throwable) {
        }

        val storageGranted = isStorageAccessGranted()
        val storagePostponed = StorageAccessPrefs.isPostponed(this)
        val storageStartup = StorageAccessPolicy.startupAction(storageGranted, storagePostponed)
        if (storageStartup == StorageAccessPolicy.StartupAction.START_CORE) {
            // Start CoreServerService FIRST before heavy UI/WebView work so Android AMS
            // dispatches the service immediately and core boot overlaps WebView init.
            startCoreServiceOnce()
        }
        // Pre-read index.html and compute asset version off the main thread in parallel.
        AppLoader.prewarmAsync(applicationContext)

        val tm = ThemeManager(this)
        themeManager = tm
        tm.applyToActivity(this)

        val oauth = OAuthManager()
        val runtime = RuntimeManager(this)
        val shizuku = ShizukuBridge(this)
        val bridge = AndroidBridge(this, runtime, shizuku, tm)
        bridge.setActivity(this)

        oauthManager = oauth
        runtimeManager = runtime
        shizukuBridge = shizuku
        androidBridge = bridge

        val root = FrameLayout(this)
        val ambient = AmbientThemePrefs.load(this)
        root.setBackgroundColor(
            if (ambient.enabled) {
                ambient.surfaceColor()
            } else {
                tm.getBackgroundColor()
            },
        )
        rootLayout = root
        setContentView(root)
        TouchMotionHelper.installWebViewEdgeToEdgeImeInsets(window, root, null)

        val sp = SplashController(this, tm, root)
        sp.setRetryListener { retryCore() }
        root.addView(sp.view(), ViewParams.full())
        sp.loadInitial()
        sp.installExitAnimation(this)
        splash = sp
        val deferredFatal = pendingFatalError
        if (deferredFatal != null) {
            pendingFatalError = null
            sp.showFatalError(deferredFatal)
        }

        splashDeadline = WakeLockHolder.monotonicNowMs() + SPLASH_TIMEOUT_MS
        splashTimeoutState = SplashTimeoutPolicy.initial(WakeLockHolder.monotonicNowMs())
        startupProgress = FilesystemStartupProgress.observe(filesDir, applicationContext)
        CoreRuntimeState.addStateListener(coreStateListener)
        com.paragrav.engine.opencode.EngineManager.onUiReady = {
            runOnUiThread {
                if (!isFinishing && !isDestroyed) dismissSplash()
            }
        }
        com.paragrav.engine.opencode.EngineManager.onThemeChanged = { mode, visual ->
            runOnUiThread {
                if (isFinishing || isDestroyed) return@runOnUiThread
                val tm = themeManager ?: return@runOnUiThread
                if (mode == "dark" || mode == "light" || mode == "system") {
                    tm.setTheme(mode)
                } else if (visual == "dark" || visual == "light") {
                    tm.onVisualThemeChanged(visual)
                } else {
                    applyNativeThemeColorsOnUiThread()
                }
            }
        }
        com.paragrav.engine.opencode.EngineManager.onOpenEngineSheet = {
            runOnUiThread {
                if (!isFinishing && !isDestroyed) {
                    openNativeSheet(NativeSheetRouter.SHEET_ENGINE)
                }
            }
        }
        com.paragrav.engine.opencode.EngineManager.onOpenAiModelsSheet = {
            runOnUiThread {
                if (!isFinishing && !isDestroyed) {
                    openOpenCodeAiModelsDialog()
                }
            }
        }
        captureNotificationIntent(intent)

        if (storageStartup == StorageAccessPolicy.StartupAction.SHOW_EXPLANATION) {
            // Explain All files access before opening Settings. Core stays deferred
            // until the user continues, postpones, or returns from Settings so the
            // Android 13+ notification prompt never stacks on top of that flow.
            requestStoragePermissions()
        }

        if (CoreRuntimeState.serverUrl != null) {
            // Warm activity recreation while core is already running: create WebView
            // immediately with zero extra frame hop.
            ensureWebViewHost()
        } else {
            // Cold start: let the lightweight first frame render and CoreServerService.onCreate()
            // execute immediately, then initialize Chromium WebView in parallel with core boot.
            handler.post(initWebViewRunnable)
        }
    }

    private fun ensureWebViewHost(): WebViewHost? {
        webViewHost?.let { return it }
        if (isFinishing || isDestroyed) {
            return null
        }
        val tm = themeManager ?: return null
        val oauth = oauthManager ?: return null
        val bridge = androidBridge ?: return null
        val root = rootLayout ?: return null

        val wvHost = WebViewHost(this, tm, oauth, bridge, this)
        wvHost.setListener(this)
        webViewHost = wvHost

        val wv = wvHost.getWebView()
        // Insert beneath SplashController (index 0) so the native splash stays seamlessly on top.
        root.addView(wv, 0, ViewParams.full())
        TouchMotionHelper.installWebViewEdgeToEdgeImeInsets(window, root, wv)
        if (activityResumed && !remoteDesktopShowing) {
            AppLifecycle.resume(wv)
        }
        return wvHost
    }

    private fun ensureRemoteSessionHost(): RemoteSessionHost? {
        remoteSessionHost?.let { return it }
        if (isFinishing || isDestroyed) {
            return null
        }
        val tm = themeManager ?: return null
        val oauth = oauthManager ?: return null
        val bridge = androidBridge ?: return null
        val created = synchronized(remoteHostLock) {
            remoteSessionHost ?: RemoteSessionHost(this, tm, oauth, bridge, this).also {
                remoteSessionHost = it
            }
        }
        val root = rootLayout
        if (root != null) {
            if (Looper.myLooper() == Looper.getMainLooper()) {
                created.attachTo(root)
            } else {
                runOnUiThread {
                    if (!isFinishing && !isDestroyed) {
                        created.attachTo(root)
                    }
                }
            }
        }
        return created
    }

    private fun startCoreServiceOnce() {
        if (coreServiceStarted) {
            return
        }
        if (!CoreInstaller.isCoreInstalled(filesDir) && BuildConfig.SLIM_APK) {
            handler.removeCallbacks(splashWatchdog)
            handler.post {
                if (!isFinishing && !isDestroyed) {
                    NativeCoreSetupSheet.show(this, themeManager) {
                        if (!isFinishing && !isDestroyed) {
                            splashDeadline = WakeLockHolder.monotonicNowMs() + SPLASH_TIMEOUT_MS
                            startCoreService()
                            watchCore()
                        }
                    }
                }
            }
            return
        }
        startCoreService()
    }

    private fun startCoreService() {
        coreServiceStarted = true
        try {
            CoreServiceLauncher.start(this)
            pendingFatalError = null
            if (CoreRuntimeState.lastError == null && splash?.isFatalShown() == true) {
                splash?.clearFatal()
            }
        } catch (e: Exception) {
            coreServiceStarted = false
            showFatalError(
                "cannot start core service: ${e.message ?: e.javaClass.simpleName}",
            )
        }
    }

    /** Keep the splash visible and replace it with a readable failure message. */
    fun showFatalError(message: String?) {
        val sp = splash
        if (sp != null) {
            pendingFatalError = null
            sp.showFatalError(message)
        } else {
            pendingFatalError = message
        }
    }

    /** Retry re-runs install + start: stop the service, then start it again. */
    private fun retryCore() {
        pendingFatalError = null
        rendererCrashCount = 0
        rendererCrashWindowStartMs = 0L
        splash?.clearFatal()
        appLoaded = false
        loadedGeneration = -1
        preloadedLaunchGeneration = -1
        splashDeadline = WakeLockHolder.monotonicNowMs() + SPLASH_TIMEOUT_MS
        splashTimeoutState = SplashTimeoutPolicy.initial(WakeLockHolder.monotonicNowMs())
        splash?.showLoading()
        val coreFailed = !CoreRuntimeState.lastError.isNullOrEmpty()
        CoreRuntimeState.markStopped()
        CoreServiceLauncher.stop(this)
        try {
            val rt = runtimeManager
            if (rt != null) {
                val recovered = coreFailed &&
                    CoreInstallRecovery.recoverFromRetry(filesDir, !BuildConfig.SLIM_APK)
                if (!recovered) {
                    val marker = File(rt.getRuntimeDir(), RuntimePaths.RUNTIME_MARKER)
                    if (marker.exists()) {
                        marker.delete()
                    }
                }
            }
        } catch (_: Exception) {
        }
        handler.postDelayed({
            if (!isFinishing && !isDestroyed) {
                startCoreService()
            }
        }, 400L)
    }

    /**
     * Page load finished, but the Web UI has NOT necessarily painted yet (the
     * app bundle is large), so the splash is NOT dismissed here. Dismissal is
     * driven by `web/patches/startup_ready.js -> AndroidBridge.onUiReady()`.
     */
    override fun onPageFinished(url: String?) {
        Log.i(TAG, "onPageFinished ${SensitiveDataRedactor.safeUrl(url)}")
        TouchMotionHelper.syncWebViewSafeInsets(rootLayout, getWebView())
        syncRemoteDesktopShowingOnUiThread()
        notifyHostForegroundState(isLocalWorkspaceForegroundInternal())
        dispatchPendingNotificationClick()
    }

    override fun onRenderProcessGone(didCrash: Boolean) {
        if (isFinishing || isDestroyed) {
            return
        }
        val now = WakeLockHolder.monotonicNowMs()
        if (rendererCrashWindowStartMs == 0L || now - rendererCrashWindowStartMs > RENDERER_CRASH_WINDOW_MS) {
            rendererCrashWindowStartMs = now
            rendererCrashCount = 1
        } else {
            rendererCrashCount++
        }
        Log.e(TAG, "Main WebView renderer gone (didCrash=$didCrash, count=$rendererCrashCount)")

        val deadHost = webViewHost
        webViewHost = null
        if (deadHost != null) {
            deadHost.markDestroyed()
            val deadWv = deadHost.getWebView()
            TouchMotionHelper.unregisterEdgeToEdgeWebView(rootLayout, deadWv)
            try {
                rootLayout?.removeView(deadWv)
            } catch (_: Throwable) {
            }
            try {
                deadWv.stopLoading()
                deadWv.webChromeClient = null
                deadWv.webViewClient = WebViewClient()
                deadWv.setDownloadListener(null)
                deadWv.destroy()
            } catch (_: Throwable) {
            }
        }
        androidBridge?.resetTerminalContext()
        appLoaded = false
        loadedGeneration = -1
        preloadedLaunchGeneration = -1

        if (rendererCrashCount > MAX_RENDERER_CRASH_RECOVERIES) {
            showFatalError("WebView renderer crashed repeatedly. Tap Retry to restart.")
            return
        }
        splash?.clearFatal()
        splash?.showLoading()
        splashDeadline = WakeLockHolder.monotonicNowMs() + SPLASH_TIMEOUT_MS
        splashTimeoutState = SplashTimeoutPolicy.initial(WakeLockHolder.monotonicNowMs())
        handler.post {
            if (!isFinishing && !isDestroyed) {
                ensureWebViewHost()
                watchCore()
            }
        }
    }

    /** Idempotent; called by `AndroidBridge.onUiReady()` on the main thread. */
    fun dismissSplash() {
        handler.removeCallbacks(splashWatchdog)
        Log.i(TAG, "dismissSplash: fading out splashView (${SplashController.DISMISS_DURATION_MS}ms)")
        splash?.dismiss()
        CoreRuntimeState.markFirstUiPaintCompleted()
        dispatchPendingNotificationClick()
        if (pendingBatteryOptPrompt) {
            pendingBatteryOptPrompt = false
            handler.postDelayed({
                if (activityResumed && !isFinishing && !isDestroyed && !awaitingStoragePermissionResult) {
                    BatteryOptimization.requestIfNeeded(this)
                }
            }, 500L)
        }
        handler.postDelayed({
            if (!isFinishing && !isDestroyed) {
                AppUpdateManager.onAppStartup(applicationContext)
            }
        }, 1500L)
    }

    fun getWebView(): WebView? = webViewHost?.getWebView()

    /** Exact loopback HTTPS port of the trusted local core WebView origin. */
    fun getTrustedCorePort(): Int {
        CoreRuntimeState.httpsPort.takeIf { it > 0 }?.let { return it }
        androidBridge?.let { return it.getEnginePort() }
        runtimeManager?.let { return it.getHttpsPort() }
        return RuntimeConfig.httpsPort(this)
    }

    /** Bound loopback HTTP port of the Remote Desktop relay WebView while running, else -1. */
    fun getActiveRemoteRelayPort(): Int = remoteSessionHost?.getActiveRelayPort() ?: -1

    fun openRemoteDesktopSession(urlOrUuid: String?, name: String?) {
        val host = ensureRemoteSessionHost()
        if (host != null) {
            CoreServerService.pulseWakeLease(
                WakeLockHolder.LEASE_REMOTE_DESKTOP,
                WakeLockHolder.REMOTE_DESKTOP_LEASE_TIMEOUT_MS,
            )
            host.connectDesktop(urlOrUuid, name)
        }
    }

    fun switchToLocalWorkspace() {
        remoteDesktopShowing = false
        val host = remoteSessionHost
        if (host != null) {
            host.switchToLocal()
        }
        notifyHostForegroundState(isLocalWorkspaceForegroundInternal())
    }

    fun closeRemoteDesktopSession() {
        remoteDesktopShowing = false
        CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_REMOTE_DESKTOP)
        val host = remoteSessionHost
        if (host != null) {
            host.disconnectDesktop()
        }
        notifyHostForegroundState(isLocalWorkspaceForegroundInternal())
    }

    /**
     * Synchronizes [remoteDesktopShowing] and the local WebView foreground state
     * whenever [RemoteSessionHost] actually shows or hides the Remote Desktop
     * overlay (including direct calls via `RemoteWorkspaceBridge`).
     */
    internal fun onRemoteDesktopVisibilityChanged(showing: Boolean) {
        remoteDesktopShowing = showing
        notifyHostForegroundState(isLocalWorkspaceForegroundInternal())
    }

    /** Tracks active Voice Mode (manual compatibility hook). */
    fun setVoiceModeActive(active: Boolean) {
        val now = WakeLockHolder.monotonicNowMs()
        synchronized(voiceStateLock) {
            this.voiceModeActive = active
            this.voiceModeExpiresAtMs = if (active) now + WakeLockHolder.VOICE_LEASE_TIMEOUT_MS else 0L
        }
        syncVoiceWindowAndIdleState()
    }

    /** Tracks Speech-to-Text activity independently from TTS/transcribe leases. */
    fun setVoiceSttActive(active: Boolean) {
        val now = WakeLockHolder.monotonicNowMs()
        synchronized(voiceStateLock) {
            this.voiceSttActive = active
            this.voiceSttExpiresAtMs = if (active) now + WakeLockHolder.VOICE_LEASE_TIMEOUT_MS else 0L
        }
        if (active) {
            CoreServerService.pulseWakeLease(
                WakeLockHolder.LEASE_VOICE_STT,
                WakeLockHolder.VOICE_LEASE_TIMEOUT_MS,
            )
        } else {
            CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_VOICE_STT)
        }
        syncVoiceWindowAndIdleState()
    }

    /** Tracks Text-to-Speech activity independently from STT/transcribe leases. */
    fun setVoiceTtsActive(active: Boolean) {
        val now = WakeLockHolder.monotonicNowMs()
        synchronized(voiceStateLock) {
            this.voiceTtsActive = active
            this.voiceTtsExpiresAtMs = if (active) now + WakeLockHolder.VOICE_LEASE_TIMEOUT_MS else 0L
        }
        if (active) {
            CoreServerService.pulseWakeLease(
                WakeLockHolder.LEASE_VOICE_TTS,
                WakeLockHolder.VOICE_LEASE_TIMEOUT_MS,
            )
        } else {
            CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_VOICE_TTS)
        }
        syncVoiceWindowAndIdleState()
    }

    /** Tracks cloud audio transcription requests independently from STT/TTS leases. */
    fun beginVoiceTranscribe() {
        val now = WakeLockHolder.monotonicNowMs()
        synchronized(voiceStateLock) {
            voiceTranscribeCount++
            voiceTranscribeExpiresAtMs = now + WakeLockHolder.VOICE_LEASE_TIMEOUT_MS
        }
        CoreServerService.acquireWakeLease(
            WakeLockHolder.LEASE_VOICE_TRANSCRIBE,
            WakeLockHolder.VOICE_LEASE_TIMEOUT_MS,
        )
        syncVoiceWindowAndIdleState()
    }

    fun endVoiceTranscribe() {
        synchronized(voiceStateLock) {
            if (voiceTranscribeCount > 0) {
                voiceTranscribeCount--
            }
            if (voiceTranscribeCount == 0) {
                voiceTranscribeExpiresAtMs = 0L
            }
        }
        CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_VOICE_TRANSCRIBE)
        syncVoiceWindowAndIdleState()
    }

    private fun syncVoiceWindowAndIdleState() {
        runOnUiThread {
            if (isFinishing || isDestroyed) return@runOnUiThread
            val activeNow = isVoiceModeActive()
            applyKeepScreenOnWindowFlag(activeNow)
            if (!activeNow && !activityStarted) {
                maybeSuspendIdleWebView()
            }
        }
    }

    private fun applyKeepScreenOnWindowFlag(voiceActive: Boolean = isVoiceModeActive()) {
        if (isFinishing || isDestroyed) {
            return
        }
        val keepOn = KeepScreenOnPrefs.shouldKeepScreenOn(
            prefEnabled = KeepScreenOnPrefs.isEnabled(this),
            voiceModeActive = voiceActive,
            activityResumed = activityResumed,
        )
        if (keepOn) {
            window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        } else {
            window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        }
    }

    fun isKeepScreenOn(): Boolean = KeepScreenOnPrefs.isEnabled(this)

    fun setKeepScreenOn(enabled: Boolean) {
        KeepScreenOnPrefs.setEnabled(this, enabled)
        val apply = Runnable {
            if (!isFinishing && !isDestroyed) {
                applyKeepScreenOnWindowFlag()
            }
        }
        if (Looper.myLooper() == Looper.getMainLooper()) {
            apply.run()
        } else {
            runOnUiThread(apply)
        }
    }

    fun isVoiceModeActive(): Boolean {
        val now = WakeLockHolder.monotonicNowMs()
        synchronized(voiceStateLock) {
            val stt = voiceSttActive && now < voiceSttExpiresAtMs
            if (!stt) {
                voiceSttActive = false
                voiceSttExpiresAtMs = 0L
            }
            val tts = voiceTtsActive && now < voiceTtsExpiresAtMs
            if (!tts) {
                voiceTtsActive = false
                voiceTtsExpiresAtMs = 0L
            }
            val tr = voiceTranscribeCount > 0 && now < voiceTranscribeExpiresAtMs
            if (!tr && voiceTranscribeCount > 0) {
                voiceTranscribeCount = 0
                voiceTranscribeExpiresAtMs = 0L
            }
            val manual = voiceModeActive && now < voiceModeExpiresAtMs
            if (!manual) {
                voiceModeActive = false
                voiceModeExpiresAtMs = 0L
            }
            return stt || tts || tr || manual
        }
    }

    private fun syncRemoteDesktopShowingOnUiThread() {
        val host = remoteSessionHost
        remoteDesktopShowing = host != null && host.isShowing()
    }

    private fun isDeviceScreenInteractive(): Boolean = try {
        val pm = getSystemService(Context.POWER_SERVICE) as? PowerManager
        pm?.isInteractive ?: true
    } catch (_: Throwable) {
        true
    }

    private fun isDeviceKeyguardLocked(): Boolean = try {
        val km = getSystemService(Context.KEYGUARD_SERVICE) as? KeyguardManager
        km?.isKeyguardLocked ?: false
    } catch (_: Throwable) {
        false
    }

    private fun resolveRemoteDesktopShowing(): Boolean {
        val host = remoteSessionHost ?: return remoteDesktopShowing
        return try {
            val mainLooper = Looper.getMainLooper()
            if (mainLooper != null && Looper.myLooper() == mainLooper) {
                val showing = host.isShowing()
                remoteDesktopShowing = showing
                showing
            } else {
                remoteDesktopShowing
            }
        } catch (_: Throwable) {
            remoteDesktopShowing
        }
    }

    private fun isLocalWorkspaceForegroundInternal(): Boolean {
        return resolveLocalWorkspaceForeground(
            activityResumed = activityResumed,
            isFinishing = isFinishing,
            isDestroyed = isDestroyed,
            remoteDesktopShowing = resolveRemoteDesktopShowing(),
            screenInteractive = isDeviceScreenInteractive(),
            keyguardLocked = isDeviceKeyguardLocked(),
        )
    }

    private fun notifyHostForegroundState(foreground: Boolean) {
        val wv = webViewHost?.getWebView() ?: return
        val task = Runnable {
            if (isFinishing || isDestroyed) return@Runnable
            try {
                val state = if (foreground) "true" else "false"
                wv.evaluateJavascript(
                    "(function(){try{window.__AG_HOST_FOREGROUND__=$state;" +
                        "if(window.__agAgentNotifications&&typeof window.__agAgentNotifications.setHostForeground==='function'){" +
                        "window.__agAgentNotifications.setHostForeground($state);}}catch(e){}})();",
                    null,
                )
            } catch (_: Throwable) {
            }
        }
        if (Looper.myLooper() == Looper.getMainLooper()) {
            task.run()
        } else {
            runOnUiThread(task)
        }
    }

    private fun clearPendingNotificationClick() {
        pendingNotificationTag = null
        pendingNotificationCascadeId = null
        pendingNotificationCapturedAtMs = 0L
        pendingNotificationAttempts = 0
    }

    private fun captureNotificationIntent(intent: Intent?) {
        if (intent == null) {
            return
        }
        val action = intent.action
        val rawCascadeId = intent.getStringExtra(AgentNotificationManager.EXTRA_AGENT_CASCADE_ID)
        val rawTag = intent.getStringExtra(AgentNotificationManager.EXTRA_AGENT_NOTIFICATION_TAG)
        val authToken = intent.getStringExtra(AgentNotificationManager.EXTRA_AGENT_NOTIFICATION_AUTH_TOKEN)
        val isAgentNotif = AgentNotificationManager.ACTION_OPEN_AGENT_NOTIFICATION == action ||
            !rawCascadeId.isNullOrBlank() ||
            !rawTag.isNullOrBlank()
        try {
            intent.removeExtra(AgentNotificationManager.EXTRA_AGENT_CASCADE_ID)
            intent.removeExtra(AgentNotificationManager.EXTRA_AGENT_NOTIFICATION_TAG)
            intent.removeExtra(AgentNotificationManager.EXTRA_AGENT_NOTIFICATION_AUTH_TOKEN)
        } catch (_: Throwable) {
        }
        if (!isAgentNotif) {
            return
        }
        if (!AgentNotificationManager.isVerifiedNotificationIntent(authToken, action, rawTag, rawCascadeId)) {
            Log.w(TAG, "Rejected unverified external agent notification intent")
            return
        }
        val safeCascadeId = AgentNotificationManager.sanitizeCascadeId(rawCascadeId)
        val safeTag = AgentNotificationManager.sanitizeTag(rawTag, safeCascadeId)
        if (safeCascadeId.isEmpty() && safeTag.isEmpty()) {
            return
        }
        pendingNotificationTag = safeTag
        pendingNotificationCascadeId = safeCascadeId
        pendingNotificationCapturedAtMs = WakeLockHolder.monotonicNowMs()
        pendingNotificationAttempts = 0
        val host = remoteSessionHost
        if (host != null && host.isShowing()) {
            switchToLocalWorkspace()
        }
        dispatchPendingNotificationClick()
    }

    private fun dispatchPendingNotificationClick() {
        val tag = pendingNotificationTag
        val cascadeId = pendingNotificationCascadeId
        if (tag.isNullOrEmpty() && cascadeId.isNullOrEmpty()) {
            return
        }
        if (isPendingNotificationExpired(
                pendingNotificationCapturedAtMs,
                WakeLockHolder.monotonicNowMs(),
                pendingNotificationAttempts,
            )
        ) {
            clearPendingNotificationClick()
            return
        }
        val wv = webViewHost?.getWebView()
        if (!appLoaded || wv == null) {
            return
        }
        val attempt = ++pendingNotificationAttempts
        runOnUiThread {
            if (isFinishing || isDestroyed) return@runOnUiThread
            try {
                val safeTagArg = JSONObject.quote(tag ?: "")
                val safeCascadeArg = JSONObject.quote(cascadeId ?: "")
                val js = "(function(){try{if(typeof window.__onAgNotificationClick==='function'){" +
                    "return window.__onAgNotificationClick($safeTagArg,$safeCascadeArg)?'ok':'retry';" +
                    "}}catch(e){}return 'missing';})();"
                wv.evaluateJavascript(js) { value ->
                    if ("\"ok\"" == value || attempt >= PENDING_NOTIFICATION_MAX_ATTEMPTS) {
                        if (tag == pendingNotificationTag && cascadeId == pendingNotificationCascadeId) {
                            clearPendingNotificationClick()
                        }
                    }
                }
            } catch (_: Throwable) {
            }
        }
    }

    /**
     * Ensures notification channels exist, then requests notification permission via
     * runtime prompt (targetSdk >= 33) or App Notification Settings fallback (targetSdk < 33).
     */
    fun requestPostNotificationsPermission() {
        AgentNotificationManager.ensureChannelsForContext(this)
        if (AgentNotificationManager.hasNotificationPermission(this)) {
            awaitingNotificationSettingsResult = false
            deliverNotificationPermissionResult(true)
            return
        }
        val targetSdk = AgentNotificationManager.resolveTargetSdkVersion(this)
        val strategy = AgentNotificationManager.resolvePermissionRequestStrategy(
            Build.VERSION.SDK_INT,
            targetSdk,
            false,
        )
        if (strategy == AgentNotificationManager.PermissionRequestStrategy.RUNTIME_PROMPT) {
            try {
                suppressLauncherSwitchOnStop = true
                requestPermissions(
                    arrayOf(AgentNotificationManager.PERMISSION_POST_NOTIFICATIONS),
                    REQUEST_POST_NOTIFICATIONS,
                )
                return
            } catch (t: Throwable) {
                suppressLauncherSwitchOnStop = false
                Log.w(TAG, "requestPostNotificationsPermission failed: ${t.message}")
            }
        } else if (strategy == AgentNotificationManager.PermissionRequestStrategy.OPEN_APP_SETTINGS) {
            try {
                awaitingNotificationSettingsResult = true
                suppressLauncherSwitchOnStop = true
                startActivity(AgentNotificationManager.buildAppNotificationSettingsIntent(this))
                return
            } catch (t: Throwable) {
                Log.w(TAG, "ACTION_APP_NOTIFICATION_SETTINGS failed, trying app details: ${t.message}")
                try {
                    awaitingNotificationSettingsResult = true
                    suppressLauncherSwitchOnStop = true
                    startActivity(AgentNotificationManager.buildAppDetailsSettingsIntent(this))
                    return
                } catch (t2: Throwable) {
                    awaitingNotificationSettingsResult = false
                    suppressLauncherSwitchOnStop = false
                    Log.w(TAG, "App notification settings fallback failed: ${t2.message}")
                }
            }
        }
        awaitingNotificationSettingsResult = false
        deliverNotificationPermissionResult(false)
    }

    private fun deliverNotificationPermissionResult(granted: Boolean) {
        val wv = webViewHost?.getWebView() ?: return
        runOnUiThread {
            if (isFinishing || isDestroyed) return@runOnUiThread
            try {
                wv.evaluateJavascript(
                    "window.__onAgNotificationPermissionResult && window.__onAgNotificationPermissionResult(" +
                        (if (granted) "true" else "false") + ");",
                    null,
                )
            } catch (_: Throwable) {
            }
        }
    }

    private fun maybeSuspendIdleWebView() {
        val host = webViewHost
        if (activityStarted || webViewTimersSuspended || host == null) {
            return
        }
        val hasVoice = isVoiceModeActive()
        val hasStream = CoreServerService.hasActiveStreamingWork()
        val hasRemote = remoteSessionHost?.isDesktopConnected() == true
        val hasPendingPerm = pendingWebPermissionRequest != null ||
            pendingAudioGrantedCallback != null
        if (WebViewLifecycle.shouldPauseTimers(hasVoice, hasStream, hasRemote, hasPendingPerm)) {
            webViewTimersSuspended = true
            AppLifecycle.suspendIdle(host.getWebView())
        }
    }

    fun getRemoteWorkspaceStateJson(): String =
        remoteSessionHost?.getWorkspaceStateJson()
            ?: "{\"ok\":true,\"activeWorkspace\":\"local\",\"connected\":false,\"uuid\":\"\",\"name\":\"\"}"

    fun fetchRemoteInstancesAsync(requestId: String?) {
        ensureRemoteSessionHost()?.fetchInstancesAsync(requestId, false)
    }

    fun isDesktopMode(): Boolean =
        webViewHost?.isDesktopMode() ?: DesktopModePrefs.isDesktopMode(this)

    fun setDesktopMode(enabled: Boolean) {
        val host = webViewHost
        if (host != null) {
            host.setDesktopMode(enabled)
        } else {
            DesktopModePrefs.setDesktopMode(this, enabled)
        }
        remoteSessionHost?.setDesktopMode(enabled)
    }

    /**
     * Re-injects the bundled WebView UI with fresh boot globals and bridge token.
     * Prefer this over `window.location.reload()`, which drops `loadDataWithBaseURL()` injections.
     */
    fun reloadApp() {
        webViewHost?.loadApp()
    }

    override fun onDestroy() {
        activityStarted = false
        activityResumed = false
        remoteDesktopShowing = false
        awaitingNotificationSettingsResult = false
        clearPendingNotificationClick()
        synchronized(voiceStateLock) {
            voiceModeActive = false
            voiceModeExpiresAtMs = 0L
            voiceSttActive = false
            voiceSttExpiresAtMs = 0L
            voiceTtsActive = false
            voiceTtsExpiresAtMs = 0L
            voiceTranscribeCount = 0
            voiceTranscribeExpiresAtMs = 0L
        }
        if (activeActivity === this) {
            resumedActive = false
            foregroundActive = false
            CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_FOREGROUND)
            CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_VOICE)
            CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_VOICE_STT)
            CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_VOICE_TTS)
            CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_VOICE_TRANSCRIBE)
            CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_REMOTE_DESKTOP)
            VoiceBridge.shutdown()
            activeActivity = null
        }
        CoreRuntimeState.removeStateListener(coreStateListener)
        OpenCodeAiModelsDialog.dismissForActivity(this)
        if (activeActivity === null) {
            com.paragrav.engine.opencode.EngineManager.onUiReady = null
            com.paragrav.engine.opencode.EngineManager.onThemeChanged = null
            com.paragrav.engine.opencode.EngineManager.onOpenEngineSheet = null
            com.paragrav.engine.opencode.EngineManager.onOpenAiModelsSheet = null
        }
        AppLifecycle.destroy(handler)
        filePathCallback?.let { cb ->
            try {
                cb.onReceiveValue(null)
            } catch (_: Throwable) {
            }
        }
        filePathCallback = null
        pendingWebPermissionRequest?.let { req ->
            try {
                req.deny()
            } catch (_: Throwable) {
            }
        }
        pendingWebPermissionRequest = null
        pendingAudioGrantedCallback = null
        pendingAudioDeniedCallback = null
        androidBridge?.let {
            it.resetTerminalContext()
            it.setActivity(null)
        }
        themeManager?.updateContext(applicationContext)
        nativeSheetRouter?.dismissAll(animated = false)
        nativeSheetRouter = null
        splash?.destroy()
        splash = null
        storageAccessScreen?.hide()
        storageAccessScreen = null
        remoteSessionHost?.destroy()
        remoteSessionHost = null
        rootLayout?.removeAllViews()
        val hostToDestroy = webViewHost
        webViewHost = null
        hostToDestroy?.markDestroyed()
        val wv = hostToDestroy?.getWebView()
        if (wv != null) {
            try {
                wv.stopLoading()
                wv.webChromeClient = null
                wv.webViewClient = WebViewClient()
                wv.setDownloadListener(null)
                wv.destroy()
            } catch (e: Exception) {
                Log.w(TAG, "error destroying webView", e)
            }
        }
        val shouldFlushLauncherIcon = !isChangingConfigurations && isStoragePermissionSettled()
        val appCtx = applicationContext
        super.onDestroy()
        if (shouldFlushLauncherIcon) {
            LauncherIconSwitcher.applyPendingOrSync(appCtx, ThemeController.resolveLauncherVariant(appCtx))
        }
    }

    override fun onTrimMemory(level: Int) {
        super.onTrimMemory(level)
        AppLifecycle.trimMemory(level, handler, webViewHost)
        remoteSessionHost?.onTrimMemory(level)
        LocalLlmManager.trimMemoryAsync(level)
    }

    override fun onLowMemory() {
        super.onLowMemory()
        LocalLlmManager.onLowMemoryAsync()
    }

    override fun onNewIntent(intent: Intent?) {
        super.onNewIntent(intent)
        setIntent(intent)
        captureNotificationIntent(intent)
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        refreshTheme(newConfig)
        if (!activityStarted) {
            val desiredVariant = ThemeController.resolveLauncherVariant(this, newConfig)
            if (shouldApplyLauncherIconSwitchOnStop(
                    isChangingConfigurations = isChangingConfigurations,
                    suppressLauncherSwitchOnStop = suppressLauncherSwitchOnStop,
                    awaitingStoragePermissionResult = awaitingStoragePermissionResult,
                    awaitingNotificationSettingsResult = awaitingNotificationSettingsResult,
                    appLoaded = appLoaded,
                    storagePermissionSettled = isStoragePermissionSettled(),
                    isFinishing = isFinishing,
                    liveActivityClassName = javaClass.name,
                    pendingDark = desiredVariant.dark,
                )
            ) {
                LauncherIconSwitcher.applyPendingOrSync(this, desiredVariant)
            }
        }
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus) {
            themeManager?.applyToActivity(this)
        }
        if (appLoaded) {
            val fg = isLocalWorkspaceForegroundInternal()
            notifyHostForegroundState(fg)
            if (WebViewLifecycle.shouldDispatchDeferredKeyguardResume(
                    hasFocus = hasFocus,
                    resumeDeferredForKeyguard = resumeDeferredForKeyguard,
                    localWorkspaceForeground = fg,
                )
            ) {
                resumeDeferredForKeyguard = false
                webViewHost?.let { AppLifecycle.dispatchHostResume(it.getWebView()) }
            }
        }
    }

    override fun onStart() {
        super.onStart()
        activityStarted = true
        foregroundActive = true
        CoreServerService.pulseWakeLease(
            WakeLockHolder.LEASE_FOREGROUND,
            WakeLockHolder.FOREGROUND_LEASE_TIMEOUT_MS,
        )
        CoreServerService.ensureNotificationVisible()
        syncRemoteDesktopShowingOnUiThread()
        val host = webViewHost
        if (webViewTimersSuspended && host != null) {
            webViewTimersSuspended = false
            val remote = remoteSessionHost
            if (remote == null || !remote.isShowing()) {
                // Wake timers and WebView rendering early without dispatching a duplicate
                // agy:host-resume ahead of onResume() (which emits it once after resume).
                AppLifecycle.resumeWithoutHostEvent(host.getWebView())
            } else {
                AppLifecycle.resumeTimersOnly(host.getWebView())
            }
        }
    }

    override fun onPause() {
        activityResumed = false
        resumedActive = false
        resumeDeferredForKeyguard = false
        window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        handler.removeCallbacks(pollServer)
        notifyHostForegroundState(false)
        webViewHost?.let { AppLifecycle.pause(it.getWebView()) }
        remoteSessionHost?.onPause()
        super.onPause()
    }

    override fun onStop() {
        super.onStop()
        activityStarted = false
        resumedActive = false
        foregroundActive = false
        resumeDeferredForKeyguard = false
        if (awaitingStoragePermissionResult) {
            sawStopWhileAwaitingStorage = true
        }
        notifyHostForegroundState(false)
        CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_FOREGROUND)
        maybeSuspendIdleWebView()
        val desiredVariant = ThemeController.resolveLauncherVariant(this)
        LauncherIconSwitcher.scheduleSwitch(desiredVariant)
        if (shouldApplyLauncherIconSwitchOnStop(
                isChangingConfigurations = isChangingConfigurations,
                suppressLauncherSwitchOnStop = suppressLauncherSwitchOnStop,
                awaitingStoragePermissionResult = awaitingStoragePermissionResult,
                awaitingNotificationSettingsResult = awaitingNotificationSettingsResult,
                appLoaded = appLoaded,
                storagePermissionSettled = isStoragePermissionSettled(),
                isFinishing = isFinishing,
                liveActivityClassName = javaClass.name,
                pendingDark = desiredVariant.dark,
            )
        ) {
            LauncherIconSwitcher.applyPendingOrSync(this, desiredVariant)
        }
    }

    override fun onResume() {
        super.onResume()
        activityStarted = true
        activityResumed = true
        resumedActive = true
        foregroundActive = true
        webViewTimersSuspended = false
        activeActivity = this
        handleStorageReturnIfNeeded()
        if (!awaitingStoragePermissionResult && !awaitingNotificationSettingsResult) {
            suppressLauncherSwitchOnStop = false
        }
        CoreServerService.pulseWakeLease(
            WakeLockHolder.LEASE_FOREGROUND,
            WakeLockHolder.FOREGROUND_LEASE_TIMEOUT_MS,
        )
        CoreServerService.ensureNotificationVisible()
        applyKeepScreenOnWindowFlag()
        GoogleAccountManager.syncActiveTokenFromDiskAsync(this)
        AppUpdateManager.onHostResumed(applicationContext)
        if (storageAccessScreen?.isVisible() != true) {
            FileDownloader.onHostResumed(this, webViewHost?.getWebView())
        }
        syncRemoteDesktopShowingOnUiThread()
        resumeDeferredForKeyguard = !remoteDesktopShowing && isDeviceKeyguardLocked()
        webViewHost?.let { host ->
            if (!remoteDesktopShowing) {
                AppLifecycle.resume(host.getWebView())
                if (com.paragrav.engine.opencode.OpenCodePrefs.getActiveEngine(this) ==
                    com.paragrav.engine.opencode.OpenCodePrefs.ENGINE_OPENCODE
                ) {
                    try {
                        host.getWebView().evaluateJavascript(
                            "window.dispatchEvent(new Event('oc:host-resume'));",
                            null
                        )
                    } catch (_: Throwable) {
                    }
                }
            } else {
                AppLifecycle.resumeTimersOnly(host.getWebView())
            }
        }
        if (awaitingNotificationSettingsResult) {
            awaitingNotificationSettingsResult = false
            deliverNotificationPermissionResult(
                AgentNotificationManager.hasNotificationPermission(this),
            )
        }
        if (appLoaded) {
            notifyHostForegroundState(isLocalWorkspaceForegroundInternal())
            dispatchPendingNotificationClick()
        }
        remoteSessionHost?.onResume()
        if (initialResumeCompleted) {
            refreshTheme()
        } else {
            initialResumeCompleted = true
            LauncherIconSwitcher.scheduleSwitch(ThemeController.resolveLauncherVariant(this))
        }
        handler.removeCallbacks(pollServer)
        if (!awaitingStoragePermissionResult) {
            if (!coreServiceStarted) {
                splashDeadline = WakeLockHolder.monotonicNowMs() + SPLASH_TIMEOUT_MS
                if (Build.VERSION.SDK_INT >= 33 && !AgentNotificationManager.hasNotificationPermission(this)) {
                    deferBatteryOptOnceForNotificationPrompt = true
                }
                startCoreServiceOnce()
            }
            watchCore()
            val fast = !appLoaded || CoreRuntimeState.restarting || CoreRuntimeState.serverUrl == null
            handler.postDelayed(
                pollServer,
                if (fast) POLL_STARTUP_INTERVAL_MS else POLL_READY_INTERVAL_MS,
            )
        } else {
            splashDeadline = WakeLockHolder.monotonicNowMs() + SPLASH_TIMEOUT_MS
        }
        // Doze ignores the core wake lock and drops network on a locked screen
        // unless the app is exempt; ask once storage and notification dialogs
        // are settled so system permission dialogs never stack, and defer until
        // after first paint during cold launch so PowerManager IPC never delays startup.
        if (!awaitingStoragePermissionResult && coreServiceStarted && isStoragePermissionSettled()) {
            if (deferBatteryOptOnceForNotificationPrompt) {
                deferBatteryOptOnceForNotificationPrompt = false
            } else if (CoreRuntimeState.firstUiPaintCompleted) {
                BatteryOptimization.requestIfNeeded(this)
            } else {
                pendingBatteryOptPrompt = true
            }
        }
    }

    private fun isStoragePermissionSettled(): Boolean = isStoragePermissionSettled(this)

    /** Atomically repaints all native surfaces (bars, root, splash, WebViews) after an in-app theme switch. */
    internal fun applyNativeThemeColorsOnUiThread() {
        if (isFinishing || isDestroyed) {
            return
        }
        val tm = themeManager
        ThemeRefresher.refresh(this, tm, rootLayout, splash, webViewHost)
        storageAccessScreen?.refresh()
        remoteSessionHost?.applyTheme(tm)
        nativeSheetRouter?.refreshTheme(NativeSheetTheme.resolve(this, tm))
    }

    private fun refreshTheme(config: Configuration? = null) {
        val tm = themeManager
        ThemeRefresher.refresh(this, tm, rootLayout, splash, webViewHost, config)
        storageAccessScreen?.refresh()
        remoteSessionHost?.applyTheme(tm)
        nativeSheetRouter?.refreshTheme(NativeSheetTheme.resolve(this, tm))
        LauncherIconSwitcher.scheduleSwitch(ThemeController.resolveLauncherVariant(this, config))
        val wv = webViewHost?.getWebView()
        if (wv != null) {
            val mode = tm?.mode() ?: ThemeColors.MODE_SYSTEM
            val resolvedDark = if (config != null) {
                ThemeResolver.isDark(mode, config, this)
            } else {
                tm?.isDark() ?: false
            }
            val systemDark = if (config != null) {
                ThemeResolver.isSystemDark(config, this)
            } else {
                ThemeResolver.isSystemDark(this)
            }
            val resolved = if (resolvedDark) ThemeColors.THEME_DARK else ThemeColors.THEME_LIGHT
            val system = if (systemDark) ThemeColors.THEME_DARK else ThemeColors.THEME_LIGHT
            // __agOnSystemThemeChanged (boot/theme-bootstrap.js) fires a
            // prefers-color-scheme "change" so a Web UI in "system" mode
            // re-themes, then re-syncs the painted theme back to native.
            try {
                wv.evaluateJavascript(
                    "window.__AG_RESOLVED_THEME__='$resolved';" +
                        "window.__AG_SYSTEM_THEME__='$system';" +
                        " window.__agOnSystemThemeChanged && window.__agOnSystemThemeChanged();",
                    null,
                )
            } catch (_: Throwable) {
            }
        }
    }

    @Deprecated("Deprecated in Java")
    @Suppress("OVERRIDE_DEPRECATION", "DEPRECATION")
    override fun onBackPressed() {
        if (nativeSheetRouter?.handleBackPressed() == true) {
            return
        }
        if (remoteSessionHost?.onBackPressed() == true) {
            return
        }
        val wv = webViewHost?.getWebView()
        if (com.paragrav.engine.opencode.OpenCodePrefs.getActiveEngine(this) ==
            com.paragrav.engine.opencode.OpenCodePrefs.ENGINE_OPENCODE
        ) {
            if (wv != null) {
                try {
                    wv.evaluateJavascript("(function(){try{return !!(window.__agHandleBackPress&&window.__agHandleBackPress());}catch(e){return false;}})()") { value ->
                        if ("true" != value) {
                            if (wv.canGoBack()) wv.goBack() else moveTaskToBack(true)
                        }
                    }
                    return
                } catch (_: Throwable) {
                }
            }
        }
        if (!BackNavigator.handle(this, wv) { moveTaskToBack(true) }) {
            super.onBackPressed()
        }
    }

    /** Opens the Account menu as a full-screen embedded Settings screen (same as Catalogue/Remote). */
    fun openFullScreenAccountFromWeb() {
        runOnUiThread {
            if (isFinishing || isDestroyed) return@runOnUiThread
            val wv = webViewHost?.getWebView() ?: return@runOnUiThread
            val js = "if(window.__agGoogleAccounts&&typeof window.__agGoogleAccounts.openFullScreen==='function'){window.__agGoogleAccounts.openFullScreen();}else if(typeof window.__agSettingsNavigateScreen==='function'){window.__agSettingsNavigateScreen('ManageAccount');}else if(window.__agGoogleAccounts&&typeof window.__agGoogleAccounts.openModal==='function'){window.__agGoogleAccounts.openModal();}"
            try {
                wv.evaluateJavascript(js, null)
            } catch (_: Throwable) {
            }
        }
    }

    private fun ensureNativeSheetRouter(): NativeSheetRouter {
        nativeSheetRouter?.let { return it }
        return synchronized(sheetRouterLock) {
            nativeSheetRouter ?: NativeSheetRouter(registerBuiltins = true).apply {
                register(NativeSheetRouter.SHEET_AI_MODELS) { host ->
                    NativeAiModelsSheet.create(host)
                }
                register(NativeSheetRouter.SHEET_REMOTE_DESKTOP) { host ->
                    NativeRemoteSheet.create(host)
                }
                register(NativeSheetRouter.SHEET_ENGINE) { host ->
                    NativeEngineSheet.create(host)
                }
            }.also { nativeSheetRouter = it }
        }
    }

    /** Opens the isolated WebView AI Models & API Keys modal while OpenCode is active. */
    fun openOpenCodeAiModelsDialog(): Boolean {
        if (isFinishing || isDestroyed) return false
        val bridge = androidBridge ?: return false
        return OpenCodeAiModelsDialog.show(
            activity = this,
            bridge = bridge,
            themeManager = themeManager,
            onClosed = {
                runOnUiThread {
                    val wv = webViewHost?.getWebView()
                    if (wv != null && !isFinishing && !isDestroyed) {
                        try {
                            wv.evaluateJavascript(
                                "(function(){try{if(typeof window.__agRefreshOpenCodeAiCard==='function'){window.__agRefreshOpenCodeAiCard();}}catch(e){}})();",
                                null
                            )
                        } catch (_: Throwable) {
                        }
                    }
                }
            }
        )
    }

    /** Thread-safe capability query called by [AndroidBridge.openNativeSheet] before UI dispatch. */
    fun canOpenNativeSheet(sheetId: String?): Boolean {
        if (isFinishing || isDestroyed) return false
        return ensureNativeSheetRouter().isRegistered(sheetId)
    }

    /** Opens a registered native Android Framework bottom sheet on the UI thread. */
    fun openNativeSheet(sheetId: String?): Boolean {
        if (isFinishing || isDestroyed) return false
        val canonical = NativeSheetRouter.normalizeSheetId(sheetId) ?: return false
        val router = ensureNativeSheetRouter()
        if (!router.isRegistered(canonical)) return false
        val host = SheetHostContext(
            activity = this,
            themeManager = themeManager,
            hostContainer = rootLayout,
            onStateChanged = { changedSheetId, payloadJson ->
                dispatchNativeSheetStateChangedToWeb(changedSheetId, payloadJson)
            },
            onOpenAnotherSheet = { nextSheetId ->
                openNativeSheet(nextSheetId)
            },
            onOpenFullScreenAccount = {
                openFullScreenAccountFromWeb()
                true
            },
        )
        return router.open(canonical, host)
    }

    internal fun createRemoteAuthEndpointProvider(): RemoteAuthClient.CoreEndpointProvider =
        object : RemoteAuthClient.CoreEndpointProvider {
            override fun getCorePort(): Int = androidBridge?.getEnginePort() ?: getTrustedCorePort()
            override fun getCsrfToken(): String = androidBridge?.getCsrfToken() ?: ""
            override fun getHubAuthSecret(): String = androidBridge?.getHubAuthSecret() ?: ""
        }

    private fun dispatchNativeSheetStateChangedToWeb(sheetId: String, payloadJson: String?) {
        val wv = webViewHost?.getWebView() ?: return
        val safeId = AndroidBridge.escapeJsonForEvaluateJavascript(JSONObject.quote(sheetId))
        val safePayload = if (!payloadJson.isNullOrBlank()) {
            AndroidBridge.escapeJsonForEvaluateJavascript(payloadJson)
        } else {
            "null"
        }
        val refreshSnippet = when (sheetId) {
            NativeSheetRouter.SHEET_APP_UPDATES ->
                "if(window.__agAppUpdates&&typeof window.__agAppUpdates.refreshCard==='function'){window.__agAppUpdates.refreshCard();}"
            NativeSheetRouter.SHEET_GOOGLE_ACCOUNTS ->
                "if(window.__agGoogleAccounts&&typeof window.__agGoogleAccounts.refresh==='function'){window.__agGoogleAccounts.refresh(true);}" +
                    "if(typeof window.__agUserStatusRefresh==='function'){window.__agUserStatusRefresh();}"
            NativeSheetRouter.SHEET_CATALOGUE ->
                "if(window.__agCatalogue&&typeof window.__agCatalogue.syncInstalled==='function'){window.__agCatalogue.syncInstalled();}" +
                    "window.dispatchEvent(new Event('agy:catalogue-updated'));"
            NativeSheetRouter.SHEET_REMOTE_DESKTOP ->
                "window.dispatchEvent(new Event('agy:remote-workspace-changed'));"
            NativeSheetRouter.SHEET_AI_MODELS ->
                (if (com.paragrav.engine.opencode.OpenCodePrefs.getActiveEngine(this) == com.paragrav.engine.opencode.OpenCodePrefs.ENGINE_OPENCODE) {
                    val appCtx = applicationContext
                    try {
                        Thread({
                            com.paragrav.engine.opencode.EngineManager.syncAndReloadOpenCode(appCtx)
                        }, "OpenCodeSheetSync").apply {
                            isDaemon = true
                            start()
                        }
                    } catch (_: Throwable) {
                    }
                    "if(typeof window.__agRefreshOpenCodeAiCard==='function'){window.__agRefreshOpenCodeAiCard();}"
                } else {
                    ""
                }) +
                    "window.dispatchEvent(new Event('agy:ai-config-changed'));" +
                    "if(typeof window.__agUserStatusRefresh==='function'){window.__agUserStatusRefresh();}"
            else -> ""
        }
        val script = "(function(){try{" +
            refreshSnippet +
            "window.dispatchEvent(new CustomEvent('agy:native-sheet-closed',{detail:{sheetId:$safeId,changed:true,payload:$safePayload}}));" +
            "}catch(e){}})();"
        runOnUiThread {
            if (isFinishing || isDestroyed) return@runOnUiThread
            try {
                wv.evaluateJavascript(script, null)
            } catch (_: Throwable) {
            }
        }
    }

    @Suppress("DEPRECATION")
    private fun requestStoragePermissions() {
        if (isStorageAccessGranted()) {
            startCoreServiceOnce()
            return
        }
        showStorageAccessScreen(StorageAccessScreen.Mode.EXPLAIN)
    }

    /** Called from [FileDownloader] when a download needs shared-storage access. */
    fun promptStorageAccessForDownload() {
        if (isFinishing || isDestroyed) {
            return
        }
        if (isStorageAccessGranted()) {
            return
        }
        storagePromptFromDownload = true
        showStorageAccessScreen(StorageAccessScreen.Mode.EXPLAIN)
    }

    private fun showStorageAccessScreen(mode: StorageAccessScreen.Mode) {
        awaitingStoragePermissionResult = true
        sawStopWhileAwaitingStorage = false
        suppressLauncherSwitchOnStop = true
        val root = rootLayout ?: return
        val screen = storageAccessScreen ?: StorageAccessScreen(this, themeManager).also { created ->
            created.setListener(object : StorageAccessScreen.Listener {
                override fun onContinue() {
                    openStorageSettings()
                }

                override fun onPostpone() {
                    if (StorageAccessPolicy.persistPostponeOnLater()) {
                        StorageAccessPrefs.setPostponed(this@MainActivity, true)
                    }
                    finishStorageFlow(granted = false)
                }
            })
            storageAccessScreen = created
            root.addView(created.view(), ViewParams.full())
        }
        screen.setLegacyRuntimePermission(Build.VERSION.SDK_INT < Build.VERSION_CODES.R)
        screen.show(mode)
        root.bringChildToFront(screen.view())
    }

    @Suppress("DEPRECATION")
    private fun openStorageSettings() {
        awaitingStoragePermissionResult = true
        sawStopWhileAwaitingStorage = false
        suppressLauncherSwitchOnStop = true
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            var launched = false
            try {
                if (!Environment.isExternalStorageManager()) {
                    val intent = Intent(Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION)
                    intent.data = Uri.parse("package:$packageName")
                    startActivityForResult(intent, REQUEST_MANAGE_ALL_FILES)
                    launched = true
                }
            } catch (_: Exception) {
                try {
                    startActivityForResult(
                        Intent(Settings.ACTION_MANAGE_ALL_FILES_ACCESS_PERMISSION),
                        REQUEST_MANAGE_ALL_FILES,
                    )
                    launched = true
                } catch (_: Exception) {
                }
            }
            if (!launched) {
                showStorageAccessScreen(StorageAccessScreen.Mode.REFUSED)
            }
        } else if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
            requestPermissions(
                arrayOf(
                    Manifest.permission.READ_EXTERNAL_STORAGE,
                    Manifest.permission.WRITE_EXTERNAL_STORAGE,
                ),
                REQUEST_STORAGE,
            )
        } else {
            finishStorageFlow(granted = true)
        }
    }

    private fun handleStorageReturnIfNeeded() {
        if (!awaitingStoragePermissionResult) {
            return
        }
        val granted = isStorageAccessGranted()
        when (
            StorageAccessPolicy.onSettingsReturn(
                granted = granted,
                sawStopWhileAwaiting = sawStopWhileAwaitingStorage,
                currentlyAwaiting = awaitingStoragePermissionResult,
            )
        ) {
            StorageAccessPolicy.ReturnAction.START_CORE -> finishStorageFlow(granted = true)
            StorageAccessPolicy.ReturnAction.SHOW_REFUSAL -> {
                sawStopWhileAwaitingStorage = false
                showStorageAccessScreen(StorageAccessScreen.Mode.REFUSED)
            }
            StorageAccessPolicy.ReturnAction.KEEP_WAITING -> {
            }
        }
    }

    private fun finishStorageFlow(granted: Boolean) {
        awaitingStoragePermissionResult = false
        sawStopWhileAwaitingStorage = false
        suppressLauncherSwitchOnStop = false
        storageAccessScreen?.hide()
        if (granted) {
            StorageAccessPrefs.setPostponed(this, false)
        }
        val fromDownload = storagePromptFromDownload
        storagePromptFromDownload = false
        if (!coreServiceStarted) {
            splashDeadline = WakeLockHolder.monotonicNowMs() + SPLASH_TIMEOUT_MS
            splashTimeoutState = SplashTimeoutPolicy.initial(WakeLockHolder.monotonicNowMs())
            startCoreServiceOnce()
        }
        if (activityResumed) {
            handler.removeCallbacks(pollServer)
            handler.post(pollServer)
            watchCore()
        }
        if (fromDownload) {
            FileDownloader.onHostResumed(this, webViewHost?.getWebView())
        }
    }

    private fun isStorageAccessGranted(): Boolean = isStoragePermissionSettled()

    @Suppress("DEPRECATION")
    override fun onShowFileChooser(
        webView: WebView?,
        filePathCallback: ValueCallback<Array<Uri>>?,
        fileChooserParams: WebChromeClient.FileChooserParams?,
    ): Boolean {
        this.filePathCallback?.let { prev ->
            try {
                prev.onReceiveValue(null)
            } catch (_: Throwable) {
            }
        }
        this.filePathCallback = filePathCallback

        var chooserIntent: Intent? = null

        // 1. Try standard intent built by Chromium WebChromeClient
        if (fileChooserParams != null) {
            try {
                val defaultIntent = fileChooserParams.createIntent()
                if (defaultIntent != null) {
                    chooserIntent = Intent.createChooser(defaultIntent, "Select Media / Files")
                }
            } catch (t: Throwable) {
                Log.w(TAG, "fileChooserParams.createIntent failed: ${t.message}")
            }
        }

        // 2. Fallback to universal ACTION_GET_CONTENT chooser (supports Gallery, Photos, Files)
        if (chooserIntent == null) {
            val contentIntent = Intent(Intent.ACTION_GET_CONTENT).apply {
                addCategory(Intent.CATEGORY_OPENABLE)
                type = "*/*"
            }
            if (fileChooserParams != null) {
                val acceptTypes = fileChooserParams.acceptTypes
                if (acceptTypes != null && acceptTypes.isNotEmpty()) {
                    val validMimes = ArrayList<String>()
                    for (type in acceptTypes) {
                        if (type != null && type.contains("/")) {
                            validMimes.add(type.trim())
                        }
                    }
                    if (validMimes.isNotEmpty()) {
                        contentIntent.putExtra(Intent.EXTRA_MIME_TYPES, validMimes.toTypedArray())
                    }
                }
                if (fileChooserParams.mode == WebChromeClient.FileChooserParams.MODE_OPEN_MULTIPLE) {
                    contentIntent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true)
                }
            }
            chooserIntent = Intent.createChooser(contentIntent, "Select Media / Files")
        }

        return try {
            suppressLauncherSwitchOnStop = true
            startActivityForResult(chooserIntent, REQUEST_FILE_CHOOSER)
            true
        } catch (e: Throwable) {
            Log.w(TAG, "Chooser failed, fallback to plain GET_CONTENT: ${e.message}")
            try {
                val fallback = Intent(Intent.ACTION_GET_CONTENT).apply {
                    addCategory(Intent.CATEGORY_OPENABLE)
                    type = "*/*"
                    if (fileChooserParams != null &&
                        fileChooserParams.mode == WebChromeClient.FileChooserParams.MODE_OPEN_MULTIPLE
                    ) {
                        putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true)
                    }
                }
                suppressLauncherSwitchOnStop = true
                startActivityForResult(fallback, REQUEST_FILE_CHOOSER)
                true
            } catch (ex: Throwable) {
                suppressLauncherSwitchOnStop = false
                Log.e(TAG, "Cannot launch file chooser: ${ex.message}")
                this.filePathCallback?.onReceiveValue(null)
                this.filePathCallback = null
                // Android WebChromeClient contract: once filePathCallback.onReceiveValue(null)
                // has been invoked, return true so Chromium does not double-cancel the request.
                true
            }
        }
    }

    @Suppress("DEPRECATION")
    fun launchDirectoryPicker() {
        try {
            val intent = Intent(Intent.ACTION_OPEN_DOCUMENT_TREE).apply {
                addFlags(
                    Intent.FLAG_GRANT_READ_URI_PERMISSION or
                        Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION,
                )
            }
            suppressLauncherSwitchOnStop = true
            startActivityForResult(intent, REQUEST_DIR_CHOOSER)
        } catch (t: Throwable) {
            suppressLauncherSwitchOnStop = false
            Log.w(TAG, "Cannot launch directory picker: ${t.message}")
            val wv = webViewHost?.getWebView()
            if (wv != null && !isFinishing && !isDestroyed) {
                wv.post {
                    if (!isFinishing && !isDestroyed) {
                        try {
                            wv.evaluateJavascript(
                                "window.__onDirectoryPicked && window.__onDirectoryPicked(null);",
                                null,
                            )
                        } catch (_: Throwable) {
                        }
                    }
                }
            }
        }
    }

    /**
     * Launches Android's native Storage Access Framework file picker so the user can open an
     * existing `.litertlm`, `.litert`, or `.gguf` model from internal storage (`/storage/emulated/0/...`).
     */
    @Suppress("DEPRECATION")
    fun launchLocalModelFilePicker(): Boolean {
        return try {
            val intent = Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
                addCategory(Intent.CATEGORY_OPENABLE)
                type = "*/*"
                addFlags(
                    Intent.FLAG_GRANT_READ_URI_PERMISSION or
                        Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION,
                )
            }
            suppressLauncherSwitchOnStop = true
            startActivityForResult(intent, REQUEST_LOCAL_MODEL_CHOOSER)
            true
        } catch (t: Throwable) {
            suppressLauncherSwitchOnStop = false
            Log.w(TAG, "Cannot launch local model picker: ${t.message}")
            emitLocalModelEventToWeb(
                JSONObject().apply {
                    put("type", "local_model_import_error")
                    put("ok", false)
                    put("error", "Cannot open Android file picker: ${t.message ?: "unsupported"}")
                },
            )
            false
        }
    }

    private fun emitLocalModelEventToWeb(event: JSONObject) {
        if (isFinishing || isDestroyed) return
        val wv = webViewHost?.getWebView() ?: return
        val safeJson = AndroidBridge.escapeJsonForEvaluateJavascript(event.toString())
        wv.post {
            if (isFinishing || isDestroyed) return@post
            try {
                wv.evaluateJavascript(
                    "window.__onAgLocalLlmEvent && window.__onAgLocalLlmEvent($safeJson);",
                    null,
                )
            } catch (_: Throwable) {
            }
        }
    }

    fun ensureRecordAudioPermission(onGranted: Runnable?, onDenied: Runnable?) {
        if (isFinishing || isDestroyed) {
            onDenied?.run()
            return
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
            if (checkSelfPermission(Manifest.permission.RECORD_AUDIO) !=
                PackageManager.PERMISSION_GRANTED
            ) {
                val prevDenied = pendingAudioDeniedCallback
                pendingAudioGrantedCallback = onGranted
                pendingAudioDeniedCallback = onDenied
                prevDenied?.let {
                    try {
                        it.run()
                    } catch (_: Throwable) {
                    }
                }
                suppressLauncherSwitchOnStop = true
                try {
                    requestPermissions(
                        arrayOf(Manifest.permission.RECORD_AUDIO),
                        REQUEST_RECORD_AUDIO,
                    )
                } catch (t: Throwable) {
                    suppressLauncherSwitchOnStop = false
                    pendingAudioGrantedCallback = null
                    pendingAudioDeniedCallback = null
                    Log.w(TAG, "requestPermissions(RECORD_AUDIO) failed: ${t.message}")
                    onDenied?.run()
                }
                return
            }
        }
        onGranted?.run()
    }

    fun handleWebPermissionRequest(request: PermissionRequest?) {
        runOnUiThread {
            if (request == null) {
                return@runOnUiThread
            }
            if (isFinishing || isDestroyed) {
                try {
                    request.deny()
                } catch (_: Throwable) {
                }
                return@runOnUiThread
            }
            val expectedCorePort = getTrustedCorePort()
            val activeRelayPort = getActiveRemoteRelayPort()
            val origin = request.origin
            if (!AgyWebChromeClient.isTrustedAppPermissionOrigin(origin, expectedCorePort, activeRelayPort)) {
                Log.w(
                    TAG,
                    "handleWebPermissionRequest denied untrusted origin=" +
                        SensitiveDataRedactor.safeUrl(origin?.toString()) +
                        " expectedCorePort=$expectedCorePort activeRelayPort=$activeRelayPort",
                )
                try {
                    request.deny()
                } catch (t: Throwable) {
                    Log.w(TAG, "request.deny failed: ${t.message}")
                }
                return@runOnUiThread
            }
            val resources = request.resources
            var needsAudio = false
            var needsVideo = false
            if (resources != null) {
                for (res in resources) {
                    if (PermissionRequest.RESOURCE_AUDIO_CAPTURE == res) {
                        needsAudio = true
                    } else if (PermissionRequest.RESOURCE_VIDEO_CAPTURE == res) {
                        needsVideo = true
                    }
                }
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
                val missing = ArrayList<String>()
                if (needsAudio && checkSelfPermission(Manifest.permission.RECORD_AUDIO) !=
                    PackageManager.PERMISSION_GRANTED
                ) {
                    missing.add(Manifest.permission.RECORD_AUDIO)
                }
                if (needsVideo && checkSelfPermission(Manifest.permission.CAMERA) !=
                    PackageManager.PERMISSION_GRANTED
                ) {
                    missing.add(Manifest.permission.CAMERA)
                }
                if (missing.isNotEmpty()) {
                    val prev = pendingWebPermissionRequest
                    if (prev != null && prev !== request) {
                        try {
                            prev.deny()
                        } catch (_: Throwable) {
                        }
                    }
                    pendingWebPermissionRequest = request
                    suppressLauncherSwitchOnStop = true
                    try {
                        requestPermissions(missing.toTypedArray(), REQUEST_WEBVIEW_AUDIO)
                    } catch (t: Throwable) {
                        suppressLauncherSwitchOnStop = false
                        pendingWebPermissionRequest = null
                        Log.w(TAG, "requestPermissions(WebView media) failed: ${t.message}")
                        try {
                            request.deny()
                        } catch (_: Throwable) {
                        }
                    }
                    return@runOnUiThread
                }
            }
            try {
                request.grant(resources)
            } catch (t: Throwable) {
                Log.w(TAG, "request.grant failed: ${t.message}")
            }
        }
    }

    fun cancelWebPermissionRequest(request: PermissionRequest?) {
        runOnUiThread {
            if (pendingWebPermissionRequest === request) {
                pendingWebPermissionRequest = null
            }
        }
    }

    @Deprecated("Deprecated in Java")
    @Suppress("OVERRIDE_DEPRECATION", "DEPRECATION")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode == REQUEST_MANAGE_ALL_FILES) {
            handleStorageReturnIfNeeded()
            return
        }
        if (requestCode == REQUEST_VOICE_RECOGNITION) {
            VoiceBridge.onActivityRecognitionResult(this, resultCode, data)
            return
        }
        if (requestCode == REQUEST_OPENCODE_BINARY_IMPORT) {
            val uri = data?.data
            if (resultCode == RESULT_OK && uri != null) {
                val appCtx = applicationContext ?: this
                val actRef = WeakReference(this)
                Thread({
                    val ok = com.paragrav.engine.opencode.OpenCodeInstaller.importFromUriOrPath(appCtx, uri.toString())
                    val st = com.paragrav.engine.opencode.OpenCodeInstaller.getState()
                    val payload = try {
                        org.json.JSONObject(com.paragrav.engine.opencode.EngineManager.getStatusJson(appCtx)).apply {
                            put("state", if (ok) "installed" else "error")
                            put("message", if (ok) st.message.ifEmpty { "Binary imported" } else "")
                            put("lastError", if (ok) "" else st.lastError.ifEmpty { "Import failed" })
                        }.toString()
                    } catch (_: Throwable) {
                        if (ok) "{\"state\":\"installed\",\"message\":\"Binary imported\"}" else "{\"state\":\"error\",\"lastError\":\"Import failed\"}"
                    }
                    val safePayload = AndroidBridge.escapeJsonForEvaluateJavascript(payload)
                    val act = actRef.get() ?: return@Thread
                    if (!act.isFinishing && !act.isDestroyed) {
                        act.runOnUiThread {
                            val live = actRef.get() ?: return@runOnUiThread
                            if (!live.isFinishing && !live.isDestroyed) {
                                try {
                                    live.webViewHost?.getWebView()?.evaluateJavascript(
                                        "window.__onAgOpenCodeEngineEvent && window.__onAgOpenCodeEngineEvent($safePayload);",
                                        null,
                                    )
                                } catch (_: Throwable) {
                                }
                            }
                        }
                    }
                }, "OpenCodeBinaryImport").apply {
                    isDaemon = true
                    start()
                }
            }
            return
        }
        if (requestCode == REQUEST_DIR_CHOOSER) {
            var realPath: String? = null
            if (resultCode == RESULT_OK && data?.data != null) {
                val treeUri = data.data!!
                try {
                    grantUriPermission(packageName, treeUri, Intent.FLAG_GRANT_READ_URI_PERMISSION)
                } catch (_: Throwable) {
                }
                try {
                    contentResolver.takePersistableUriPermission(
                        treeUri,
                        Intent.FLAG_GRANT_READ_URI_PERMISSION,
                    )
                } catch (_: Throwable) {
                }
                realPath = DocumentsContractHelper.resolveTreeUriToPath(this, treeUri)
            }
            val wv = webViewHost?.getWebView()
            if (wv != null) {
                val path = realPath
                wv.post {
                    if (isFinishing || isDestroyed) return@post
                    try {
                        val jsArg = if (path != null) {
                            AndroidBridge.escapeJsonForEvaluateJavascript(JSONObject.quote(path))
                        } else {
                            "null"
                        }
                        wv.evaluateJavascript(
                            "window.__onDirectoryPicked && window.__onDirectoryPicked($jsArg);",
                            null,
                        )
                    } catch (_: Throwable) {
                    }
                }
            }
            return
        }
        if (requestCode == REQUEST_LOCAL_MODEL_CHOOSER) {
            suppressLauncherSwitchOnStop = false
            if (resultCode != RESULT_OK || data?.data == null) {
                emitLocalModelEventToWeb(
                    JSONObject().apply { put("type", "local_model_import_cancelled") },
                )
                return
            }
            val fileUri = data.data!!
            try {
                grantUriPermission(packageName, fileUri, Intent.FLAG_GRANT_READ_URI_PERMISSION)
            } catch (_: Throwable) {
            }
            try {
                contentResolver.takePersistableUriPermission(
                    fileUri,
                    Intent.FLAG_GRANT_READ_URI_PERMISSION,
                )
            } catch (_: Throwable) {
            }
            val appCtx = applicationContext ?: this
            val pickedName = DocumentsContractHelper.queryDisplayName(appCtx, fileUri)
            emitLocalModelEventToWeb(
                JSONObject().apply {
                    put("type", "local_model_importing")
                    put("name", pickedName)
                },
            )
            // Run import without capturing the Activity instance strongly so rotation/destroy
            // during multi-GB copies never leaks MainActivity and events still reach a recreated host.
            startLocalModelImportWorker(appCtx, fileUri, pickedName)
            return
        }
        if (requestCode == REQUEST_FILE_CHOOSER) {
            val cb = filePathCallback
            if (cb != null) {
                var results: Array<Uri>? = null
                try {
                    results = WebChromeClient.FileChooserParams.parseResult(resultCode, data)
                } catch (t: Throwable) {
                    Log.w(TAG, "parseResult error: ${t.message}")
                }
                if (results == null && resultCode == RESULT_OK && data != null) {
                    val clipData = data.clipData
                    if (clipData != null && clipData.itemCount > 0) {
                        val list = ArrayList<Uri>(clipData.itemCount)
                        for (i in 0 until clipData.itemCount) {
                            clipData.getItemAt(i)?.uri?.let { list.add(it) }
                        }
                        if (list.isNotEmpty()) {
                            results = list.toTypedArray()
                        }
                    } else if (data.data != null) {
                        results = arrayOf(data.data!!)
                    } else if (data.dataString != null) {
                        results = arrayOf(Uri.parse(data.dataString))
                    }
                }
                if (results != null) {
                    for (uri in results) {
                        try {
                            grantUriPermission(packageName, uri, Intent.FLAG_GRANT_READ_URI_PERMISSION)
                        } catch (_: Throwable) {
                        }
                        try {
                            contentResolver.takePersistableUriPermission(
                                uri,
                                Intent.FLAG_GRANT_READ_URI_PERMISSION,
                            )
                        } catch (_: Throwable) {
                        }
                    }
                }
                cb.onReceiveValue(results)
                filePathCallback = null
            }
        }
    }

    override fun onRequestPermissionsResult(
        requestCode: Int,
        permissions: Array<out String>,
        grantResults: IntArray,
    ) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode == REQUEST_STORAGE) {
            val granted = grantResults.isNotEmpty() &&
                grantResults[0] == PackageManager.PERMISSION_GRANTED
            when (StorageAccessPolicy.onRuntimePermissionResult(granted)) {
                StorageAccessPolicy.ReturnAction.START_CORE -> finishStorageFlow(granted = true)
                StorageAccessPolicy.ReturnAction.SHOW_REFUSAL -> showStorageAccessScreen(StorageAccessScreen.Mode.REFUSED)
                StorageAccessPolicy.ReturnAction.KEEP_WAITING -> {
                }
            }
            return
        }
        if (requestCode == REQUEST_POST_NOTIFICATIONS) {
            val granted = AgentNotificationManager.hasNotificationPermission(this)
            deliverNotificationPermissionResult(granted)
            return
        }
        if (requestCode == FileDownloader.REQUEST_STORAGE_DOWNLOAD) {
            val wv = webViewHost?.getWebView()
            FileDownloader.onPermissionResult(this, wv, requestCode, grantResults)
            return
        }
        if (requestCode == REQUEST_RECORD_AUDIO) {
            val granted = grantResults.isNotEmpty() &&
                grantResults[0] == PackageManager.PERMISSION_GRANTED
            val ok = pendingAudioGrantedCallback
            val fail = pendingAudioDeniedCallback
            pendingAudioGrantedCallback = null
            pendingAudioDeniedCallback = null
            if (granted) {
                ok?.run()
            } else {
                setVoiceSttActive(false)
                fail?.run()
            }
            return
        }
        if (requestCode == REQUEST_WEBVIEW_AUDIO) {
            val req = pendingWebPermissionRequest
            pendingWebPermissionRequest = null
            if (req != null) {
                var granted = grantResults.isNotEmpty()
                if (granted) {
                    for (r in grantResults) {
                        if (r != PackageManager.PERMISSION_GRANTED) {
                            granted = false
                            break
                        }
                    }
                }
                try {
                    if (granted && AgyWebChromeClient.isTrustedAppPermissionOrigin(
                            req.origin,
                            getTrustedCorePort(),
                            getActiveRemoteRelayPort(),
                        )
                    ) {
                        val remote = remoteSessionHost
                        val activeWv = if (remote != null && remote.isShowing()) {
                            remote.getActiveWebView()
                        } else {
                            webViewHost?.getWebView()
                        }
                        activeWv?.onResume()
                        req.grant(req.resources)
                    } else {
                        req.deny()
                    }
                } catch (t: Throwable) {
                    Log.w(TAG, "WebView permission result grant/deny failed: ${t.message}")
                }
            }
        }
    }

    companion object {
        private const val TAG = "MainActivity"
        private const val REQUEST_STORAGE = 100
        private const val REQUEST_MANAGE_ALL_FILES = 101
        private const val REQUEST_FILE_CHOOSER = 1002
        const val REQUEST_DIR_CHOOSER = 2002
        const val REQUEST_OPENCODE_BINARY_IMPORT = 4091
        const val REQUEST_LOCAL_MODEL_CHOOSER = 2003
        const val REQUEST_RECORD_AUDIO = 9002
        const val REQUEST_VOICE_RECOGNITION = 9003
        const val REQUEST_WEBVIEW_AUDIO = 9004
        const val REQUEST_POST_NOTIFICATIONS = 9005
        const val PENDING_NOTIFICATION_TTL_MS = 60_000L
        const val PENDING_NOTIFICATION_MAX_ATTEMPTS = 8
        private const val SPLASH_TIMEOUT_MS = 60000L
        private const val POLL_STARTUP_INTERVAL_MS = 50L
        private const val POLL_READY_INTERVAL_MS = 1000L
        private const val RENDERER_CRASH_WINDOW_MS = 30_000L
        private const val MAX_RENDERER_CRASH_RECOVERIES = 3

        private fun startLocalModelImportWorker(
            appCtx: android.content.Context,
            fileUri: Uri,
            pickedName: String,
        ) {
            Thread({
                val res = LocalModelStore.importModelFromContentUri(
                    appCtx,
                    fileUri,
                    object : LocalModelStore.DownloadListener {
                        override fun onProgress(
                            modelId: String,
                            downloadedBytes: Long,
                            totalBytes: Long,
                            bytesPerSec: Double,
                        ) {
                            activeActivity?.emitLocalModelEventToWeb(
                                JSONObject().apply {
                                    put("type", "local_model_import_progress")
                                    put("modelId", modelId)
                                    put("name", pickedName)
                                    put("copiedBytes", downloadedBytes)
                                    put("bytesPerSec", bytesPerSec)
                                },
                            )
                        }

                        override fun onComplete(modelId: String, modelRecord: JSONObject) {
                        }

                        override fun onError(modelId: String, error: String?, cancelled: Boolean) {
                        }
                    },
                )
                if (res.optBoolean("ok", false)) {
                    LocalLlmManager.syncAiProfile(appCtx)
                    activeActivity?.emitLocalModelEventToWeb(
                        JSONObject().apply {
                            put("type", "local_model_imported")
                            put("ok", true)
                            put("linkedZeroCopy", res.optBoolean("linkedZeroCopy", false))
                            put("modelId", res.optString("modelId", ""))
                            put("model", res.optJSONObject("model"))
                        },
                    )
                } else {
                    activeActivity?.emitLocalModelEventToWeb(
                        JSONObject().apply {
                            put("type", "local_model_import_error")
                            put("ok", false)
                            put("error", res.optString("error", "Failed to open selected model file."))
                        },
                    )
                }
            }, "AgyLocalModelImport").apply { isDaemon = true }.start()
        }

        @Volatile
        @JvmField
        var activeActivity: MainActivity? = null

        @Volatile
        private var foregroundActive: Boolean = false

        @Volatile
        private var resumedActive: Boolean = false

        /** Shows the loading splash and switches to fast polling during an intentional core restart. */
        @JvmStatic
        fun notifyCoreRestarting() {
            val act = activeActivity ?: return
            if (act.isFinishing || act.isDestroyed) return
            act.runOnUiThread {
                if (act.isFinishing || act.isDestroyed) return@runOnUiThread
                act.handler.removeCallbacks(act.splashWatchdog)
                act.splashDeadline = WakeLockHolder.monotonicNowMs() + SPLASH_TIMEOUT_MS
                act.splashTimeoutState = SplashTimeoutPolicy.initial(WakeLockHolder.monotonicNowMs())
                val sp = act.splash
                if (sp != null && !sp.isFatalShown()) {
                    sp.showLoading()
                }
                if (act.activityResumed) {
                    act.handler.removeCallbacks(act.pollServer)
                    act.handler.postDelayed(act.pollServer, POLL_STARTUP_INTERVAL_MS)
                }
            }
        }

        @JvmStatic
        fun finishAndRemoveTaskSafely() {
            val act = activeActivity ?: return
            act.runOnUiThread {
                try {
                    act.finishAndRemoveTask()
                } catch (_: Throwable) {
                    try {
                        act.finishAffinity()
                    } catch (_: Throwable) {
                    }
                }
            }
        }

        @JvmStatic
        fun onVoiceSttEnded() {
            CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_VOICE_STT)
            activeActivity?.setVoiceSttActive(false)
        }

        @JvmStatic
        fun onVoiceTtsEnded() {
            CoreServerService.releaseWakeLease(WakeLockHolder.LEASE_VOICE_TTS)
            activeActivity?.setVoiceTtsActive(false)
        }

        /** Returns the live activity class (e.g. `LauncherDarkActivity` / `LauncherLightActivity`) if active. */
        @JvmStatic
        fun getActiveLauncherClass(): Class<*>? {
            val act = activeActivity
            return if (act != null && !act.isFinishing && !act.isDestroyed) {
                act.javaClass
            } else {
                null
            }
        }

        /** True while [MainActivity] is started in the foreground (used by [CoreServerService] on cold bind). */
        @JvmStatic
        fun isForegroundActive(): Boolean = foregroundActive

        /**
         * Pure-JVM foreground visibility gate: returns `true` only when [MainActivity]
         * is actively resumed on an interactive, unlocked screen and showing the local
         * workspace (not covered by the Remote Desktop overlay).
         */
        @JvmStatic
        internal fun resolveLocalWorkspaceForeground(
            activityResumed: Boolean,
            isFinishing: Boolean,
            isDestroyed: Boolean,
            remoteDesktopShowing: Boolean,
            screenInteractive: Boolean,
            keyguardLocked: Boolean,
        ): Boolean =
            activityResumed &&
                !isFinishing &&
                !isDestroyed &&
                !remoteDesktopShowing &&
                screenInteractive &&
                !keyguardLocked

        /**
         * True only while [MainActivity] is resumed and the local Android WebView workspace
         * (not the Remote Desktop overlay) is actively visible to the user.
         */
        @JvmStatic
        fun isLocalWorkspaceForeground(): Boolean {
            val act = activeActivity
            if (!resumedActive || act == null) {
                return false
            }
            return act.isLocalWorkspaceForegroundInternal()
        }

        /** Pure-JVM TTL + attempt-cap check for pending notification tap dispatches. */
        @JvmStatic
        fun isPendingNotificationExpired(capturedAtMs: Long, nowMs: Long, attempts: Int): Boolean {
            if (attempts >= PENDING_NOTIFICATION_MAX_ATTEMPTS) {
                return true
            }
            if (capturedAtMs <= 0L) {
                return true
            }
            val age = nowMs - capturedAtMs
            return age < 0L || age > PENDING_NOTIFICATION_TTL_MS
        }

        /** Suppresses dynamic launcher-icon switching on the next `onStop` (e.g. while an in-task permission/OAuth/picker screen is open). */
        @JvmStatic
        fun suppressNextLauncherIconSwitch() {
            activeActivity?.suppressLauncherSwitchOnStop = true
        }

        private fun isStoragePermissionSettled(context: Context?): Boolean {
            if (context == null) return false
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                return try {
                    Environment.isExternalStorageManager()
                } catch (_: Exception) {
                    true
                }
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
                return try {
                    context.checkSelfPermission(Manifest.permission.WRITE_EXTERNAL_STORAGE) ==
                        PackageManager.PERMISSION_GRANTED
                } catch (_: Exception) {
                    true
                }
            }
            return true
        }

        /**
         * Returns `true` when background launcher icon sync (e.g. from OS day/night
         * config change or background theme reconciliation) is allowed without
         * interfering with active permission, picker, or startup flows.
         */
        @JvmStatic
        internal fun canSyncLauncherIconInBackground(context: Context?): Boolean {
            val act = activeActivity
            if (act != null && !act.isFinishing && !act.isDestroyed) {
                if (act.activityStarted ||
                    act.isChangingConfigurations ||
                    act.suppressLauncherSwitchOnStop ||
                    act.awaitingStoragePermissionResult ||
                    act.awaitingNotificationSettingsResult ||
                    !act.appLoaded
                ) {
                    return false
                }
                return act.isStoragePermissionSettled()
            }
            return isStoragePermissionSettled(context)
        }

        /**
         * Pure-JVM guard deciding whether `onStop()` may safely toggle launcher activity
         * components without causing Android WindowManager to force-finish the live task
         * (e.g. during screenshots via Recents/Edit, app switches, or permission/OAuth flows).
         */
        @JvmStatic
        internal fun shouldApplyLauncherIconSwitchOnStop(
            isChangingConfigurations: Boolean,
            suppressLauncherSwitchOnStop: Boolean,
            awaitingStoragePermissionResult: Boolean,
            awaitingNotificationSettingsResult: Boolean,
            appLoaded: Boolean,
            storagePermissionSettled: Boolean,
            isFinishing: Boolean = false,
            liveActivityClassName: String? = null,
            pendingDark: Boolean? = null,
        ): Boolean {
            if (isChangingConfigurations ||
                suppressLauncherSwitchOnStop ||
                awaitingStoragePermissionResult ||
                awaitingNotificationSettingsResult ||
                !appLoaded ||
                !storagePermissionSettled
            ) {
                return false
            }
            if (isFinishing) {
                return true
            }
            val targetDark = pendingDark ?: return false
            return LauncherIconSwitcher.canSafelyApplySwitch(targetDark, liveActivityClassName)
        }

        /** Called by [CoreServerService] when background AI/proxy streams finish so idle WebView timers pause. */
        @JvmStatic
        fun onBackgroundStreamingIdle() {
            val act = activeActivity ?: return
            if (act.isFinishing || act.isDestroyed) return
            act.runOnUiThread {
                if (!act.isFinishing && !act.isDestroyed) {
                    act.maybeSuspendIdleWebView()
                }
            }
        }
    }
}
