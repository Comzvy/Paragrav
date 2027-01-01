package com.paragrav.core

import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.res.Configuration
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.util.Log
import com.paragrav.BuildConfig
import com.paragrav.ai.AiModelManager
import com.paragrav.ai.AiTelemetryStore
import com.paragrav.ai.CloudCodeHybridProxy
import com.paragrav.ai.GoByokSidecar
import com.paragrav.ai.local.LocalLlmManager
import com.paragrav.browser.AgentBrowserCdpRouter
import com.paragrav.engine.opencode.EngineManager
import com.paragrav.engine.opencode.OpenCodePrefs
import com.paragrav.gateway.SystemGatewayServer
import com.paragrav.log.LogRingBuffer
import com.paragrav.runtime.CoreInstallRecovery
import com.paragrav.runtime.OverlaySync
import com.paragrav.runtime.RuntimeManager
import com.paragrav.theme.LauncherIconSwitcher
import com.paragrav.theme.ThemeController
import com.paragrav.ui.MainActivity
import com.paragrav.ui.launcher.LauncherTrampolineActivity
import com.paragrav.util.ProcessUtils
import com.paragrav.util.StreamDrain
import java.io.File
import java.io.IOException
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong

/**
 * Foreground host for the patched core (language_server). Manages adaptive
 * lease-based wake/Wi-Fi locks, streams the process log to files/logs/core.log,
 * and publishes serverUrl once ready.
 */
class CoreServerService : Service() {

    private var runtime: RuntimeManager? = null
    @Volatile private var wakeLock: WakeLockHolder? = null
    @Volatile private var openUrlWatcher: OpenUrlWatcher? = null
    @Volatile private var supervisor: CoreProcessSupervisor? = null
    @Volatile private var logBuffer: LogRingBuffer? = null
    @Volatile private var gatewayServer: SystemGatewayServer? = null
    @Volatile private var browserCdpRouter: AgentBrowserCdpRouter? = null
    private val mainHandler = Handler(Looper.getMainLooper())
    private val cleanedUp = AtomicBoolean(false)
    private val daemonScheduled = AtomicBoolean(false)
    @Volatile private var lastNotificationPostedAtMs: Long = 0L

    /**
     * Guards the publish+launch of the core supervisor against a concurrent teardown, so a Stop
     * that lands mid-startup can never leave an orphan `language_server` behind.
     */
    private val lifecycleLock = Any()
    private val teardownStarted = AtomicBoolean(false)
    @Volatile private var pipelineStarted: Boolean = false
    @Volatile private var llamaStopThread: Thread? = null
    @Volatile private var destroyed: Boolean = false
    @Volatile private var stoppingByUser: Boolean = false
    private val serviceGeneration: Long = serviceGenSeq.incrementAndGet()
    private val supervisorRunGeneration = AtomicLong(0L)
    @Volatile private var restartDuringStopRequested: Boolean = false

    override fun onCreate() {
        super.onCreate()
        cancelPendingProcessExit()
        destroyed = false
        stoppingByUser = false
        cleanedUp.set(false)

        // V4: post the foreground notification before anything that can block, so
        // startForeground() lands well inside the 5 s ForegroundServiceDidNotStartInTime
        // budget instead of queueing behind the gateway bind (up to 2 s) and CDP start.
        ForegroundNotification.start(this, ForegroundNotification.defaultRunningTitle())
        lastNotificationPostedAtMs = WakeLockHolder.monotonicNowMs()

        val holder = WakeLockHolder()
        holder.bind(this)
        holder.setBackgroundStreamingListener(WakeLockHolder.BackgroundStreamingListener {
            MainActivity.onBackgroundStreamingIdle()
        })
        if (MainActivity.isForegroundActive()) {
            holder.pulseLease(
                WakeLockHolder.LEASE_FOREGROUND,
                WakeLockHolder.FOREGROUND_LEASE_TIMEOUT_MS
            )
        }
        wakeLock = holder
        activeService = this

        val rm = RuntimeManager(this)
        runtime = rm
        logBuffer = LogRingBuffer()

        Log.i(
            TAG,
            "state paths: HOME=${filesDir.absolutePath}" +
                " appData=${rm.getAppDataDir().absolutePath}" +
                " projects=${rm.getProjectsDir().absolutePath}" +
                " runtime=${rm.getRuntimeDir().absolutePath}"
        )
        CoreRuntimeState.resetFirstUiPaintForSession()
        CoreRuntimeState.httpsPort = rm.getHttpsPort()
        CoreRuntimeState.csrfToken = rm.getCsrfToken()
        CoreRuntimeState.hubAuthSecret = rm.getHubAuthSecret()
        CoreRuntimeState.markStopped()

        startCorePipelineAsync()
        CloudCodeHybridProxy.setLocalModelLoader(object : CloudCodeHybridProxy.LocalModelLoader {
            override fun ensureLoaded(context: Context?, modelId: String?, timeoutMs: Int): Boolean {
                return LocalLlmManager.ensureModelLoadedForRequest(context, modelId, timeoutMs)
            }

            override fun beginRequest() {
                LocalLlmManager.beginRequest()
            }

            override fun endRequest() {
                LocalLlmManager.endRequest()
            }

            override fun getEffectiveContextTokens(modelId: String?): Int {
                val loaded = LocalLlmManager.getLoadedModelId()
                if (modelId == null || modelId.trim().isEmpty() || modelId.trim() == loaded) {
                    return LocalLlmManager.getEffectiveContextSize()
                }
                return 0
            }
        })
    }

    /**
     * V4: runs the blocking half of startup (gateway bind + state publish, CDP bind, core
     * supervisor launch) off the main thread. The gateway is started first and awaited here,
     * not on the caller's thread, so `CoreEnvironment`/`AiModelManager.resolveGatewayPort()`
     * never observes a stale port before the supervisor launches.
     */
    private fun startCorePipelineAsync() {
        val starter = Thread({
            // The whole pipeline runs under lifecycleLock and cleanupCoreResources() does its
            // teardown under the same lock, so a Stop can never interleave between "publish
            // the field" and "start it".
            synchronized(lifecycleLock) {
                try {
                    if (isShuttingDown()) return@Thread
                    if (pipelineStarted || supervisor != null) return@Thread

                    try {
                        runtime?.installCore()
                    } catch (t: Throwable) {
                        CoreInstallRecovery.markStartFailed(filesDir)
                        throw t
                    }

                    // Stop any stale instances defensively before recreating.
                    gatewayServer?.stop()
                    gatewayServer = null
                    browserCdpRouter?.stop()
                    browserCdpRouter = null
                    openUrlWatcher?.stop()
                    openUrlWatcher = null

                    // start() awaits loopback bind + atomic gateway.token/gateway.port publish
                    // (bounded timeout) so resolveGatewayPort() never reads a stale port.
                    val buf = logBuffer ?: LogRingBuffer().also { logBuffer = it }
                    val gateway = SystemGatewayServer(this@CoreServerService, buf, BuildConfig.GATEWAY_PORT)
                    gatewayServer = gateway
                    gateway.start()
                    if (!gateway.isReady()) {
                        Log.w(
                            TAG,
                            "SystemGatewayServer not ready before supervisor start (port=${gateway.getPort()})"
                        )
                    } else {
                        Log.i(TAG, "SystemGatewayServer ready on 127.0.0.1:${gateway.getPort()}")
                    }

                    val cdp = AgentBrowserCdpRouter(this@CoreServerService)
                    browserCdpRouter = cdp
                    // Start CDP router off the critical path so DevToolsActivePort fsyncs
                    // never delay language_server launch. CdpLoopbackProxyCore rejects start()
                    // once stop() has run, and the post-start lifecycleLock check closes any
                    // teardown race without holding lifecycleLock during startup I/O.
                    Thread({
                        if (!isShuttingDown() && browserCdpRouter === cdp) {
                            cdp.start()
                        }
                        synchronized(lifecycleLock) {
                            if (isShuttingDown() || browserCdpRouter !== cdp) {
                                cdp.stop()
                            }
                        }
                    }, "AgyCdpStarter").apply {
                        isDaemon = true
                        start()
                    }

                    val watcher = OpenUrlWatcher(this@CoreServerService)
                    watcher.start()
                    openUrlWatcher = watcher

                    val rm = runtime ?: return@Thread
                    if (OpenCodePrefs.getActiveEngine(this@CoreServerService) == OpenCodePrefs.ENGINE_OPENCODE) {
                        synchronized(lifecycleLock) {
                            if (isShuttingDown()) return@Thread
                            pipelineStarted = true
                            EngineManager.stopOpenCode()
                            EngineManager.ensureOpenCodeStarted(
                                this@CoreServerService,
                                rm,
                                onReady = {
                                    val pPort = EngineManager.getProxyPort()
                                    if (pPort > 0 && !isShuttingDown()) {
                                        val startUrl = EngineManager.getProxyStartUrl()
                                            .ifEmpty { "http://127.0.0.1:$pPort/" }
                                        CoreRuntimeState.markCoreReady(startUrl)
                                    } else if (!isShuttingDown()) {
                                        CoreRuntimeState.markCoreError(
                                            "OpenCode proxy port unavailable.",
                                            false
                                        )
                                    }
                                },
                                onError = { err ->
                                    if (!isShuttingDown()) {
                                        CoreRuntimeState.markCoreError(err, false)
                                        ForegroundNotification.update(
                                            this@CoreServerService,
                                            "OpenCode failed to start — open app to recover"
                                        )
                                    }
                                }
                            )
                        }
                        return@Thread
                    }
                    val runGen = supervisorRunGeneration.incrementAndGet()
                    val sup = CoreProcessSupervisor(
                        this@CoreServerService,
                        rm,
                        watcher,
                        buf,
                        Runnable { onSupervisorTerminated(runGen) }
                    )
                    supervisor = sup
                    pipelineStarted = true
                    sup.start()
                } catch (t: Throwable) {
                    Log.w(TAG, "Core startup pipeline failed: $t")
                    if (isShuttingDown()) {
                        cleanupCoreResources(false)
                    } else {
                        // Not a user-initiated stop. Release whatever this pipeline already
                        // bound, then surface the failure.
                        releasePartialStartup()
                        CoreInstallRecovery.markStartFailed(filesDir)
                        CoreRuntimeState.markCoreError("core startup failed: $t", false)
                        ForegroundNotification.update(
                            this@CoreServerService,
                            "Core failed to start — open app to retry"
                        )
                    }
                    return@Thread
                }
            }
            if (isShuttingDown()) return@Thread
            scheduleBackgroundDaemonAfterFirstPaint()
            PhantomProcessGuard.ensureDisabledAsync(this@CoreServerService)
        }, "AgyCoreStartup")
        starter.isDaemon = true
        starter.start()
    }

    /**
     * Releases anything a failed startup pipeline had already bound, without marking the whole
     * service cleaned up (so a later retry or stop still runs a full teardown). Fields are
     * nulled so [restartCore] can tell a retry is allowed.
     */
    private fun releasePartialStartup() {
        synchronized(lifecycleLock) {
            pipelineStarted = false
            supervisor?.stop()
            supervisor = null
            browserCdpRouter?.stop()
            browserCdpRouter = null
            gatewayServer?.stop()
            gatewayServer = null
            openUrlWatcher?.stop()
            openUrlWatcher = null
        }
    }

    /**
     * Retries a startup pipeline that failed earlier (supervisor never came up). Returns false if
     * the service is going away or a core is already running.
     */
    private fun restartPipeline(): Boolean {
        synchronized(lifecycleLock) {
            if (destroyed || stoppingByUser || cleanedUp.get()) return false
            if (pipelineStarted || supervisor != null) return false
            Log.i(TAG, "Retrying core startup pipeline after earlier failure")
            CoreRuntimeState.lastError = null
            ForegroundNotification.update(this, ForegroundNotification.defaultRunningTitle())
            startCorePipelineAsync()
            return true
        }
    }

    /** True once the service has begun shutting down, so late startup steps bail out. */
    private fun isShuttingDown(): Boolean = destroyed || stoppingByUser || cleanedUp.get()

    /**
     * Switches the active engine (Antigravity ↔ OpenCode) on the main thread by
     * stopping the current engine pipeline and restarting the service pipeline
     * exclusively with the new engine preference.
     */
    fun handleEngineSwitch() {
        Thread({
            Log.i(TAG, "Engine switch requested -> ${OpenCodePrefs.getActiveEngine(this)}")
            synchronized(lifecycleLock) {
                if (destroyed || stoppingByUser) return@Thread
                pipelineStarted = false
                supervisor?.stop()
                supervisor = null
                EngineManager.stopOpenCode()
                gatewayServer?.stop()
                gatewayServer = null
                browserCdpRouter?.stop()
                browserCdpRouter = null
                openUrlWatcher?.stop()
                openUrlWatcher = null
            }
            CoreRuntimeState.markCoreRestarting()
            startCorePipelineAsync()
        }, "AgyEngineSwitch").apply {
            isDaemon = true
            start()
        }
    }

    private fun scheduleBackgroundDaemonAfterFirstPaint() {
        val launchOnce = Runnable {
            if (destroyed || stoppingByUser) return@Runnable
            if (daemonScheduled.compareAndSet(false, true)) {
                startBackgroundDaemon()
            }
        }
        // Defer OverlaySync + agy-daemon spawn until after first interactive paint
        // (with a 5s fallback for headless/background service boots).
        CoreRuntimeState.runAfterFirstPaint {
            mainHandler.postDelayed(launchOnce, 600L)
        }
        mainHandler.postDelayed(launchOnce, 5000L)
    }

    private fun startBackgroundDaemon() {
        Thread({
            try {
                if (destroyed || stoppingByUser) return@Thread
                val sync = OverlaySync.syncIfNeeded(this)
                val pendingRestart = OverlaySync.consumePendingDaemonRestart()
                if (sync.daemonUpdated || pendingRestart) {
                    Log.i(TAG, "agy-daemon binary refreshed; stopping previous daemon before relaunch")
                    stopBackgroundDaemon()
                }
                if (destroyed || stoppingByUser) return@Thread
                startGoByokSidecarIfEnabled()
                val daemonBin = File(filesDir, "usr/bin/agy-daemon")
                if (daemonBin.canExecute()) {
                    Log.i(TAG, "Starting autonomous background daemon...")
                    val pb = ProcessBuilder(daemonBin.absolutePath, "start")
                    pb.directory(filesDir)
                    val sysPath = System.getenv("PATH")
                    val binDir = "${filesDir.absolutePath}/usr/bin"
                    pb.environment()["PATH"] = if (sysPath.isNullOrBlank()) "$binDir:/system/bin" else "$binDir:$sysPath"
                    pb.environment()["HOME"] = filesDir.absolutePath
                    pb.environment().remove("LD_PRELOAD")
                    if (!runDaemonCommand(pb, 5000L, "AgyDaemonStartDrain")) {
                        Log.w(TAG, "agy-daemon start timed out after 5000ms; destroying forcibly")
                    }
                }
            } catch (e: Exception) {
                Log.w(TAG, "Failed to start agy-daemon: ${e.message}")
            }
        }, "AgyDaemonStarter").start()
    }

    private fun startGoByokSidecarIfEnabled() {
        try {
            val cfg = AiModelManager.getConfig(this)
            if (!cfg.optBoolean("enabled", false)) return
            val cfgFile = GoByokSidecar.syncConfigFile(filesDir, cfg.toString())
            val pidFile = GoByokSidecar.sidecarPidFile(filesDir)
            val prefix = File(filesDir, "usr")
            GoByokSidecar.start(prefix = prefix, configFile = cfgFile, pidFile = pidFile, port = 0)
        } catch (t: Throwable) {
            Log.w(TAG, "GoByokSidecar start skipped: ${t.message}")
        }
    }

    private fun stopBackgroundDaemon() {
        try {
            val daemonBin = File(filesDir, "usr/bin/agy-daemon")
            if (daemonBin.canExecute()) {
                Log.i(TAG, "Stopping autonomous background daemon...")
                val pb = ProcessBuilder(daemonBin.absolutePath, "stop")
                pb.directory(filesDir)
                val sysPath = System.getenv("PATH")
                val binDir = "${filesDir.absolutePath}/usr/bin"
                pb.environment()["PATH"] = if (sysPath.isNullOrBlank()) "$binDir:/system/bin" else "$binDir:$sysPath"
                pb.environment()["HOME"] = filesDir.absolutePath
                pb.environment().remove("LD_PRELOAD")
                if (!runDaemonCommand(pb, 1500L, "AgyDaemonStopDrain")) {
                    Log.w(TAG, "agy-daemon stop timed out after 1500ms; destroying forcibly")
                }
            }
        } catch (e: Exception) {
            Log.w(TAG, "Failed to stop agy-daemon: ${e.message}")
        }
    }

    private fun onSupervisorTerminated(runGen: Long) {
        mainHandler.post {
            if (destroyed || stoppingByUser || supervisorRunGeneration.get() != runGen) return@post
            val err = CoreRuntimeState.lastError ?: "core supervisor stopped unexpectedly"
            CoreRuntimeState.markCoreError(err, false)
            wakeLock?.releaseAll()
            runtime?.stopNetworkMonitor()
            openUrlWatcher?.stop()
            ForegroundNotification.update(
                this@CoreServerService,
                "Core stopped — open app to retry"
            )
        }
    }

    /**
     * @param asyncLlmStop when true, `llama-server` teardown is dispatched to a background
     *                     thread and its handle kept in [llamaStopThread], so the caller
     *                     never blocks for the 3 s `waitFor` + `destroyForcibly`.
     */
    private fun cleanupCoreResources(asyncLlmStop: Boolean) {
        if (!cleanedUp.compareAndSet(false, true)) return
        val superseded = isSupersededByNewerService()
        synchronized(lifecycleLock) {
            pipelineStarted = false
            mainHandler.removeCallbacksAndMessages(null)
            gatewayServer?.stop()
            browserCdpRouter?.stop()
            if (!superseded) {
                try {
                    AiTelemetryStore.flush(this)
                } catch (_: Throwable) {
                }
                try {
                    GoByokSidecar.stop()
                } catch (_: Throwable) {
                }
                if (asyncLlmStop) {
                    llamaStopThread = startLocalLlmStop()
                } else {
                    try {
                        LocalLlmManager.stopServer()
                    } catch (_: Throwable) {
                    }
                }
            }
            // Intentional stop: the watchdog must not treat the exit as a crash.
            // Never kill orphan core processes if a newer CoreServerService already owns them.
            supervisor?.stop(killOrphans = !superseded)
            EngineManager.stopOpenCode()
        }
        openUrlWatcher?.stop()
        wakeLock?.shutdown()
        runtime?.stopNetworkMonitor()
        if (!superseded) {
            CoreRuntimeState.markStopped()
        }
    }

    private fun isSupersededByNewerService(): Boolean {
        val current = activeService
        return current != null && current !== this && current.serviceGeneration > this.serviceGeneration
    }

    private fun handleStopApp() {
        if (stoppingByUser) return
        Log.i(TAG, "Stop App requested from status bar notification")
        stoppingByUser = true
        destroyed = true
        teardownStarted.set(true)
        MainActivity.finishAndRemoveTaskSafely()
        ForegroundNotification.cancel(this)
        Thread({
            cleanupCoreResources(true)
            if (!isSupersededByNewerService()) {
                stopBackgroundDaemon()
                awaitLocalLlmStop(llamaStopThread, LLAMA_STOP_JOIN_MS)
            }
            mainHandler.post {
                val reopened = restartDuringStopRequested ||
                    isSupersededByNewerService() ||
                    MainActivity.getActiveLauncherClass() != null
                try {
                    if (!reopened && shouldSyncLauncherIconOnTaskRemoved(MainActivity.getActiveLauncherClass())) {
                        val appCtx = applicationContext ?: this@CoreServerService
                        LauncherIconSwitcher.applyPendingOrSync(appCtx, ThemeController.resolveLauncherVariant(appCtx))
                    }
                } catch (_: Throwable) {
                }
                ForegroundNotification.cancel(this@CoreServerService)
                stopSelf()
                if (!reopened) {
                    scheduleProcessExit()
                } else {
                    Log.i(TAG, "App reopened during Stop App teardown; relaunching CoreServerService cleanly")
                    if (!isSupersededByNewerService()) {
                        CoreServiceLauncher.start(applicationContext ?: this@CoreServerService)
                    }
                }
            }
        }, "AgyStopThread").start()
    }

    override fun onDestroy() {
        if (activeService === this) {
            activeService = null
        }
        destroyed = true
        ForegroundNotification.cancel(this)
        val alreadyStopping = stoppingByUser
        if (!alreadyStopping && teardownStarted.compareAndSet(false, true)) {
            Thread({
                // Tear down this instance's local supervisor/gateway/CDP FIRST before slow daemon stop
                // so a rapid retryCore() starting a new service instance never races with old cleanup.
                cleanupCoreResources(true)
                if (!isSupersededByNewerService()) {
                    stopBackgroundDaemon()
                    // Bounded wait so a kill right after onDestroy cannot orphan llama-server.
                    awaitLocalLlmStop(llamaStopThread, LLAMA_STOP_JOIN_MS)
                }
            }, "AgyStopThread").start()
        }
        super.onDestroy()
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val action = intent?.action
        if (ACTION_STOP_APP == action) {
            handleStopApp()
            return START_NOT_STICKY
        }
        if (ACTION_REPOST_NOTIFICATION == action) {
            if (!destroyed && !stoppingByUser) {
                ForegroundNotification.repostIfActive(this)
                lastNotificationPostedAtMs = WakeLockHolder.monotonicNowMs()
            }
            return START_STICKY
        }
        if (destroyed || stoppingByUser) {
            // Re-opened via startForegroundService() while Stop App teardown is still draining:
            // satisfy Android's 5s startForeground() contract to prevent ForegroundServiceDidNotStartInTimeException
            // and cancel any pending process termination.
            restartDuringStopRequested = true
            cancelPendingProcessExit()
            ForegroundNotification.start(this, ForegroundNotification.defaultRunningTitle())
            return START_NOT_STICKY
        }
        val now = WakeLockHolder.monotonicNowMs()
        val isInitialStartRightAfterOnCreate =
            startId == 1 && (now - lastNotificationPostedAtMs) < NOTIFICATION_REPOST_DEBOUNCE_MS
        if (!isInitialStartRightAfterOnCreate) {
            ForegroundNotification.repostIfActive(this)
            lastNotificationPostedAtMs = now
        }
        return START_STICKY
    }

    override fun onTrimMemory(level: Int) {
        super.onTrimMemory(level)
        LocalLlmManager.trimMemoryAsync(level)
    }

    override fun onLowMemory() {
        super.onLowMemory()
        LocalLlmManager.onLowMemoryAsync()
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        if (destroyed || stoppingByUser) return
        val appCtx = applicationContext ?: this
        try {
            val desiredVariant = ThemeController.resolveLauncherVariant(appCtx, newConfig)
            val liveClass = LauncherTrampolineActivity.getActiveTrampolineClass()
                ?: MainActivity.getActiveLauncherClass()
            if (shouldSyncLauncherIconOnConfigChanged(
                    isForegroundActive = MainActivity.isForegroundActive(),
                    liveLauncherClass = liveClass,
                    targetDark = desiredVariant.dark,
                ) && MainActivity.canSyncLauncherIconInBackground(appCtx)
            ) {
                LauncherIconSwitcher.applyPendingOrSync(appCtx, desiredVariant)
            }
        } catch (t: Throwable) {
            Log.w(TAG, "onConfigurationChanged launcher icon sync failed: ${t.message}")
        }
    }

    override fun onTaskRemoved(rootIntent: Intent?) {
        super.onTaskRemoved(rootIntent)
        if (destroyed || stoppingByUser) return
        val appCtx = applicationContext ?: this
        mainHandler.postDelayed({
            if (destroyed || stoppingByUser) return@postDelayed
            try {
                if (shouldSyncLauncherIconOnTaskRemoved(MainActivity.getActiveLauncherClass())) {
                    LauncherIconSwitcher.applyPendingOrSync(appCtx, ThemeController.resolveLauncherVariant(appCtx))
                }
            } catch (t: Throwable) {
                Log.w(TAG, "onTaskRemoved launcher icon sync failed: ${t.message}")
            }
        }, TASK_REMOVED_ICON_SYNC_DELAY_MS)
    }

    override fun onBind(intent: Intent?): IBinder? = null

    companion object {
        private const val TAG = "CoreServer"

        /**
         * Upper bound the stop path waits for `llama-server` teardown before scheduling the
         * process exit.
         */
        private const val LLAMA_STOP_JOIN_MS = 8000L

        /** Brief delay after `onTaskRemoved` so `MainActivity.onDestroy` clears `activeActivity` first. */
        internal const val TASK_REMOVED_ICON_SYNC_DELAY_MS = 350L

        /** Skip redundant foreground notification repost/IPC checks right after startup post. */
        private const val NOTIFICATION_REPOST_DEBOUNCE_MS = 1500L

        /** Pure-JVM guard: only sync launcher icon on task removal when no MainActivity is live. */
        @JvmStatic
        internal fun shouldSyncLauncherIconOnTaskRemoved(liveLauncherClass: Class<*>?): Boolean =
            liveLauncherClass == null

        /** Pure-JVM guard: sync launcher icon on OS day/night config change only when backgrounded and safe. */
        @JvmStatic
        internal fun shouldSyncLauncherIconOnConfigChanged(
            isForegroundActive: Boolean,
            liveLauncherClass: Class<*>?,
            targetDark: Boolean,
        ): Boolean = !isForegroundActive &&
            LauncherIconSwitcher.canSafelyApplySwitch(targetDark, liveLauncherClass?.name)

        @JvmField
        val ACTION_STOP_APP: String = "${BuildConfig.APPLICATION_ID}.action.STOP_APP"

        @JvmField
        val ACTION_REPOST_NOTIFICATION: String = "${BuildConfig.APPLICATION_ID}.action.REPOST_NOTIFICATION"

        private val serviceGenSeq = AtomicLong(0L)

        @Volatile
        private var activeService: CoreServerService? = null

        @JvmStatic
        fun requestEngineSwitch(context: Context): Boolean {
            val svc = activeService
            if (svc != null) {
                svc.handleEngineSwitch()
                return true
            }
            return try {
                CoreServiceLauncher.start(context.applicationContext ?: context)
                true
            } catch (_: Throwable) {
                false
            }
        }
        private var processExitHandler: Handler? = null
        private var pendingProcessExit: Runnable? = null

        private fun getProcessExitHandler(): Handler {
            return processExitHandler ?: Handler(Looper.getMainLooper()).also { processExitHandler = it }
        }

        /** Cancels any scheduled process termination when the app or service restarts. */
        @JvmStatic
        @Synchronized
        fun cancelPendingProcessExit() {
            val pending = pendingProcessExit
            val handler = processExitHandler
            if (pending != null && handler != null) {
                handler.removeCallbacks(pending)
                pendingProcessExit = null
            }
        }

        @Synchronized
        private fun scheduleProcessExit() {
            cancelPendingProcessExit()
            val task = Runnable {
                synchronized(this@Companion) {
                    pendingProcessExit = null
                }
                if (MainActivity.getActiveLauncherClass() != null || activeService?.destroyed == false) {
                    return@Runnable
                }
                android.os.Process.killProcess(android.os.Process.myPid())
            }
            pendingProcessExit = task
            getProcessExitHandler().postDelayed(task, 250L)
        }

        /** Restarts the running core process or starts CoreServerService if not running. */
        @JvmStatic
        fun restartCore(context: Context?): Boolean {
            val svc = activeService
            if (svc != null && !svc.destroyed && svc.supervisor != null) {
                svc.runtime?.startNetworkMonitor()
                svc.openUrlWatcher?.start()
                svc.supervisor?.restart()
                svc.mainHandler.post {
                    if (!svc.destroyed && !svc.stoppingByUser) {
                        ForegroundNotification.update(svc, ForegroundNotification.defaultRunningTitle())
                    }
                }
                MainActivity.notifyCoreRestarting()
                return true
            }
            if (svc != null && svc.restartPipeline()) {
                MainActivity.notifyCoreRestarting()
                return true
            }
            if (context != null) {
                CoreRuntimeState.markCoreRestarting()
                CoreServiceLauncher.start(context.applicationContext)
                MainActivity.notifyCoreRestarting()
                return true
            }
            return false
        }

        /**
         * Configures a child process so stdout/stderr are merged and routed to `/dev/null`
         * on API 26+ when `/dev/null` is available. On API 24/25, returns false so
         * [runDaemonCommand] drains the pipes instead of calling `ProcessBuilder.Redirect`.
         */
        @JvmStatic
        internal fun configureDetachedIo(pb: ProcessBuilder): Boolean {
            pb.redirectErrorStream(true)
            return ProcessUtils.redirectDetachedToDevNull(pb)
        }

        /**
         * Starts a child process with deadlock-safe stdout/stderr handling and waits up to
         * `timeoutMs` milliseconds before destroying it forcibly.
         */
        @JvmStatic
        @Throws(IOException::class, InterruptedException::class)
        internal fun runDaemonCommand(
            pb: ProcessBuilder,
            timeoutMs: Long,
            drainThreadName: String
        ): Boolean {
            val redirectedToNull = configureDetachedIo(pb)
            val p = pb.start()
            var drainer: Thread? = null
            if (!redirectedToNull) {
                try {
                    p.outputStream.close()
                } catch (_: IOException) {
                }
                drainer = Thread({
                    try {
                        p.inputStream.use { input -> StreamDrain.drain(input) }
                    } catch (_: IOException) {
                    }
                }, drainThreadName).apply {
                    isDaemon = true
                    start()
                }
            }
            val finished = ProcessUtils.waitFor(p, timeoutMs, TimeUnit.MILLISECONDS)
            if (!finished) {
                ProcessUtils.destroyForciblyCompat(p)
            }
            if (drainer != null) {
                try {
                    drainer.join(1000L)
                } catch (_: InterruptedException) {
                    Thread.currentThread().interrupt()
                }
            }
            return finished
        }

        /** Fire-and-forget `llama-server` teardown that never blocks the caller. */
        private fun startLocalLlmStop(): Thread {
            return Thread({
                try {
                    LocalLlmManager.stopServer()
                } catch (_: Throwable) {
                }
            }, "AgyLlamaStop").apply {
                isDaemon = true
                start()
            }
        }

        private fun awaitLocalLlmStop(stopper: Thread?, timeoutMs: Long) {
            if (stopper == null) return
            try {
                stopper.join(timeoutMs)
            } catch (_: InterruptedException) {
                Thread.currentThread().interrupt()
            }
        }

        /** Ensures the active "Paragrav Running" persistent status bar notification is visible while the service runs. */
        @JvmStatic
        fun ensureNotificationVisible() {
            val svc = activeService
            if (svc == null || svc.destroyed || svc.stoppingByUser) return
            val now = WakeLockHolder.monotonicNowMs()
            if (now - svc.lastNotificationPostedAtMs < NOTIFICATION_REPOST_DEBOUNCE_MS) {
                return
            }
            svc.mainHandler.post {
                if (!svc.destroyed && !svc.stoppingByUser) {
                    ForegroundNotification.ensureVisible(svc)
                    svc.lastNotificationPostedAtMs = WakeLockHolder.monotonicNowMs()
                }
            }
        }

        @JvmStatic
        fun getBrowserCdpRouter(): AgentBrowserCdpRouter? = activeService?.browserCdpRouter

        @JvmStatic
        fun getWakeLockHolder(): WakeLockHolder? {
            val svc = activeService
            return if (svc != null && !svc.destroyed) svc.wakeLock else null
        }

        /** Acquires a bounded, reference-counted adaptive WakeLock/WifiLock lease. */
        @JvmStatic
        fun acquireWakeLease(tag: String?, timeoutMs: Long) {
            val svc = activeService
            val wl = if (svc != null && !svc.destroyed) svc.wakeLock else null
            wl?.acquireLease(tag, timeoutMs)
        }

        /** Renews a rolling adaptive WakeLock/WifiLock lease without growing refCount. */
        @JvmStatic
        fun pulseWakeLease(tag: String?, timeoutMs: Long) {
            val svc = activeService
            val wl = if (svc != null && !svc.destroyed) svc.wakeLock else null
            wl?.pulseLease(tag, timeoutMs)
        }

        /** Releases a previously acquired adaptive WakeLock/WifiLock lease. */
        @JvmStatic
        fun releaseWakeLease(tag: String?) {
            activeService?.wakeLock?.releaseLease(tag)
        }

        /** True while any active non-foreground background lease (streaming, voice, daemon, etc.) is held. */
        @JvmStatic
        fun hasActiveBackgroundWork(): Boolean {
            val svc = activeService
            val wl = if (svc != null && !svc.destroyed) svc.wakeLock else null
            return wl != null && wl.hasActiveBackgroundWork()
        }

        /** True while an active AI/proxy/sidecar stream lease is currently held. */
        @JvmStatic
        fun hasActiveStreamingWork(): Boolean {
            val svc = activeService
            val wl = if (svc != null && !svc.destroyed) svc.wakeLock else null
            return wl != null && wl.hasActiveStreamingWork()
        }
    }
}
