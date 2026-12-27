package com.paragrav.remote

import android.content.Context
import android.os.Looper
import android.util.Log
import com.paragrav.ai.AiModelManager
import com.paragrav.ai.AiProfileHealth
import com.paragrav.ai.AiProfileStore
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.nio.charset.StandardCharsets
import java.util.Locale
import java.util.UUID
import java.util.concurrent.CountDownLatch
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import java.util.concurrent.Future
import java.util.concurrent.FutureTask
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference
import java.util.regex.Pattern

/**
 * Coordinates seamless Android BYOK / Custom API Key activation on a paired Remote Desktop
 * session for both user-selectable modes:
 * - **Mode A (`loopback`)**: 1-tap automatic push & start of the single-file Node.js loopback
 *   proxy (`127.0.0.1:45269`) over the encrypted Remote Control relay, followed by runtime
 *   `SetCloudCodeURL`. Works over 5G, public Wi-Fi, or any network.
 * - **Mode B (`lan`)**: Zero Desktop files — starts an isolated, random-token-gated
 *   [RemoteByokLanServer] on Android (`0.0.0.0:0` or pinned local interface) delegating to
 *   `CloudCodeHybridProxy` with `strictOAuthPassthrough = true`, and calls `SetCloudCodeURL`
 *   with the LAN / Hotspot / Tailscale bridge URL.
 *
 * Lifecycle & Security Guarantees:
 * - NEVER resets `SetCloudCodeURL` to `""` — ALWAYS resets to [DEFAULT_CLOUDCODE_RESET_URL]
 *   (`https://daily-cloudcode-pa.googleapis.com`).
 * - NEVER includes API keys, OAuth tokens, raw config JSON, or unredacted LAN path tokens in
 *   state JSON, JS callbacks, or diagnostic messages.
 */
class RemoteByokCoordinator internal constructor(
    context: Context?,
    private val relayClient: RemoteRelayClient?,
    private val callback: StateCallback?,
    customLanServer: RemoteByokLanServer?,
) {

    interface StateCallback {
        fun getConnectedDesktopUuid(): String?
        fun onByokStateChanged(stateJson: String, triggerUserStatusRefresh: Boolean)
        fun onByokRequestResult(requestId: String, stateJson: String, triggerUserStatusRefresh: Boolean)
    }

    /** Outcome parsed from Desktop terminal provisioning output. */
    internal class TerminalLaunchOutcome @JvmOverloads constructor(
        @JvmField val ready: Boolean,
        @JvmField val terminalError: Boolean,
        code: String?,
        detail: String?,
        @JvmField val reportedModelCount: Int,
        @JvmField val boqBlocked: Boolean = false,
        @JvmField val cloudCodeUrl: String = "",
    ) {
        @JvmField val code: String = code ?: ""
        @JvmField val detail: String = detail ?: ""
    }

    /** Represents one decoded 5-byte ConnectRPC server-streaming frame. */
    internal class ConnectFrame(
        @JvmField val flags: Int,
        json: String?,
    ) {
        @JvmField val json: String = json ?: ""

        fun isEndStream(): Boolean = (flags and 0x02) != 0
    }

    /** Incrementally decodes 5-byte ConnectRPC streaming envelopes (with raw JSON fallback). */
    internal class ConnectFrameAccumulator {
        private val buf = ByteArrayOutputStream()

        @Synchronized
        fun feed(chunk: ByteArray?): List<String> {
            val frames = feedFrames(chunk)
            val out = ArrayList<String>(frames.size)
            for (f in frames) {
                if (!f.isEndStream() && f.json.isNotEmpty()) {
                    out.add(f.json)
                }
            }
            return out
        }

        @Synchronized
        fun feedFrames(chunk: ByteArray?): List<ConnectFrame> {
            val out = ArrayList<ConnectFrame>()
            if (chunk == null || chunk.isEmpty()) {
                return out
            }
            buf.write(chunk, 0, chunk.size)
            val data = buf.toByteArray()

            // Defensive fallback if relay delivers unframed raw JSON objects
            if (data.isNotEmpty() && data[0] == '{'.code.toByte()) {
                val txt = String(data, StandardCharsets.UTF_8).trim()
                if (txt.endsWith("}")) {
                    buf.reset()
                    out.add(ConnectFrame(0x00, txt))
                }
                return out
            }

            var pos = 0
            while (pos + 5 <= data.size) {
                val flags = data[pos].toInt() and 0xFF
                val frameLen = ((data[pos + 1].toInt() and 0xFF) shl 24) or
                    ((data[pos + 2].toInt() and 0xFF) shl 16) or
                    ((data[pos + 3].toInt() and 0xFF) shl 8) or
                    (data[pos + 4].toInt() and 0xFF)
                if (frameLen < 0 || frameLen > 4 * 1024 * 1024) {
                    // Corrupted framing; reset
                    buf.reset()
                    return out
                }
                if (pos + 5 + frameLen > data.size) {
                    break
                }
                val payloadStr = if (frameLen > 0) {
                    String(data, pos + 5, frameLen, StandardCharsets.UTF_8)
                } else {
                    ""
                }
                // Emit BOTH data frames (0x00) AND EndStreamResponse frames (0x02) so errors surface immediately
                out.add(ConnectFrame(flags, payloadStr))
                pos += 5 + frameLen
            }
            if (pos > 0) {
                buf.reset()
                if (pos < data.size) {
                    buf.write(data, pos, data.size - pos)
                }
            }
            return out
        }
    }

    private val appContext: Context? = context?.applicationContext ?: context
    private val lanServer: RemoteByokLanServer = customLanServer ?: RemoteByokLanServer(this.appContext)
    private val workerExecutor: ExecutorService = Executors.newSingleThreadExecutor(
        RelayCodec.namedDaemonFactory("AgyRemoteByokWorker"),
    )

    private val stateLock = Any()
    private val jobTokenSeq = AtomicLong(0L)

    /** 0 when idle; otherwise the unique monotonic token of the currently active worker job. */
    private val activeJobToken = AtomicLong(0L)
    private val activeWorkerFuture = AtomicReference<Future<*>?>(null)
    private val sessionGen = AtomicLong(0L)

    @Volatile
    private var destroyed: Boolean = false

    private var enabled: Boolean = false
    private var active: Boolean = false
    private var activeTargetUuid: String = ""
    private var activeRedactedUrl: String = ""
    private var status: String = "idle"
    private var message: String = ""
    private var boqBlocked: Boolean = false

    constructor(
        context: Context?,
        relayClient: RemoteRelayClient?,
        callback: StateCallback?,
    ) : this(context, relayClient, callback, null)

    private fun isBusy(): Boolean = activeJobToken.get() != 0L

    private fun releaseBusyToken(jobToken: Long) {
        if (jobToken != 0L) {
            activeJobToken.compareAndSet(jobToken, 0L)
        }
    }

    internal fun getLanServerForTest(): RemoteByokLanServer = lanServer

    internal fun isBusyForTest(): Boolean = isBusy()

    /** Returns the current UI-safe state JSON (guaranteed secret-free). */
    fun getStateJson(): String = buildCurrentStateJson(true, null)

    /**
     * Persists updated Remote BYOK preferences (`mode`, `autoSync`, `lanHostOverride`)
     * and returns the updated state JSON.
     */
    fun savePrefsJson(prefsJson: String?): String {
        val res = RemoteDesktopManager.saveByokPrefsJson(appContext, prefsJson)
        if (!res.ok) {
            return buildCurrentStateJson(false, res.error)
        }
        val stateJson = buildCurrentStateJson(true, null)
        notifyStateChanged(stateJson, false)
        return stateJson
    }

    /**
     * Starts an asynchronous enable / re-sync operation on the currently connected Desktop.
     * Optional `mode`, `autoSync`, and `lanHostOverride` overrides inside [optionsJson]
     * are validated and persisted before enabling.
     */
    fun enableAsync(optionsJson: String?, requestId: String?) {
        val reqId = requestId ?: ""
        if (destroyed) {
            notifyRequestResult(reqId, buildCurrentStateJson(false, "Remote session is closed."), false)
            return
        }
        if (!optionsJson.isNullOrBlank()) {
            val prefRes = RemoteDesktopManager.saveByokPrefsJson(appContext, optionsJson)
            if (!prefRes.ok) {
                notifyRequestResult(reqId, buildCurrentStateJson(false, prefRes.error), false)
                return
            }
        }
        val myJobToken = jobTokenSeq.incrementAndGet()
        if (!activeJobToken.compareAndSet(0L, myJobToken)) {
            notifyRequestResult(reqId, buildCurrentStateJson(false, "Sync already in progress."), false)
            return
        }

        val prefs = RemoteDesktopManager.getByokPrefs(appContext)
        val targetUuid: String
        val myGen: Long
        synchronized(stateLock) {
            if (destroyed) {
                releaseBusyToken(myJobToken)
                notifyRequestResult(reqId, buildCurrentStateJson(false, "Remote session is closed."), false)
                return
            }
            myGen = sessionGen.get()
            targetUuid = getConnectedDesktopUuidSafe()
            status = "syncing"
            message = if (RemoteDesktopManager.BYOK_MODE_LAN == prefs.mode) {
                "Starting Direct LAN bridge on Android..."
            } else {
                "Syncing Android API keys to Desktop loopback proxy..."
            }
            boqBlocked = false
        }
        notifyStateChanged(buildCurrentStateJson(true, null), false)

        try {
            lateinit var task: FutureTask<Unit>
            task = FutureTask {
                try {
                    runEnableFlow(targetUuid, prefs, reqId, myGen, myJobToken)
                } catch (t: Throwable) {
                    // Capture active token BEFORE finishEnableFailure stops lanServer
                    val activeTok = lanServer.getActiveToken()
                    val safeMsg = redactDiagnosticMessage(
                        t.message ?: t.javaClass.simpleName,
                        activeTok,
                    )
                    finishEnableFailure(reqId, "Failed to enable Android API keys: $safeMsg", false, myGen, myJobToken)
                } finally {
                    activeWorkerFuture.compareAndSet(task, null)
                }
            }
            activeWorkerFuture.set(task)
            workerExecutor.execute(task)
        } catch (_: RejectedExecutionException) {
            // destroy() shut the worker down between the CAS above and this submit: never leave
            // busy state held (which would permanently wedge every later enable attempt).
            activeWorkerFuture.set(null)
            releaseBusyToken(myJobToken)
            notifyRequestResult(reqId, buildCurrentStateJson(false, "Remote session is closed."), false)
        }
    }

    /**
     * Starts an asynchronous disable operation: resets Desktop's `SetCloudCodeURL` back to
     * [DEFAULT_CLOUDCODE_RESET_URL] and stops [RemoteByokLanServer] if running.
     */
    fun disableAsync(requestId: String?) {
        val reqId = requestId ?: ""
        if (destroyed) {
            lanServer.stop()
            notifyRequestResult(reqId, buildCurrentStateJson(true, null), false)
            return
        }
        val myJobToken = jobTokenSeq.incrementAndGet()
        if (!activeJobToken.compareAndSet(0L, myJobToken)) {
            notifyRequestResult(reqId, buildCurrentStateJson(false, "Operation already in progress."), false)
            return
        }
        val disableGen = sessionGen.incrementAndGet()

        val targetUuid: String
        synchronized(stateLock) {
            if (destroyed) {
                releaseBusyToken(myJobToken)
                lanServer.stop()
                notifyRequestResult(reqId, buildCurrentStateJson(true, null), false)
                return
            }
            val connected = getConnectedDesktopUuidSafe()
            targetUuid = connected.ifEmpty { activeTargetUuid }
            status = "disabling"
            message = "Restoring Desktop to default Google CloudCode endpoint..."
        }
        notifyStateChanged(buildCurrentStateJson(true, null), false)

        try {
            lateinit var task: FutureTask<Unit>
            task = FutureTask {
                var resetOk = true
                var errMessage = ""
                try {
                    lanServer.stop()
                    if (targetUuid.isNotEmpty() && relayClient != null) {
                        val res = callSetCloudCodeUrl(targetUuid, DEFAULT_CLOUDCODE_RESET_URL, 10_000)
                        if (!res.ok) {
                            resetOk = false
                            errMessage = redactDiagnosticMessage(
                                res.errorText ?: "HTTP ${res.status}",
                                "",
                            )
                        }
                    }
                } catch (t: Throwable) {
                    resetOk = false
                    errMessage = redactDiagnosticMessage(t.message ?: t.javaClass.simpleName, "")
                } finally {
                    activeWorkerFuture.compareAndSet(task, null)
                    val stillCurrent = !destroyed && sessionGen.get() == disableGen
                    synchronized(stateLock) {
                        if (stillCurrent) {
                            enabled = false
                            active = false
                            activeTargetUuid = ""
                            activeRedactedUrl = ""
                            boqBlocked = false
                            status = if (resetOk) "idle" else "error"
                            message = if (resetOk) {
                                "Disabled. Desktop restored to default Google CloudCode."
                            } else {
                                "Stopped local bridge, but Desktop URL reset failed: $errMessage"
                            }
                        }
                    }
                    releaseBusyToken(myJobToken)
                    if (stillCurrent) {
                        val finalState = buildCurrentStateJson(resetOk, null)
                        notifyStateChanged(finalState, true)
                        notifyRequestResult(reqId, finalState, true)
                    }
                }
            }
            activeWorkerFuture.set(task)
            workerExecutor.execute(task)
        } catch (_: RejectedExecutionException) {
            activeWorkerFuture.set(null)
            lanServer.stop()
            releaseBusyToken(myJobToken)
            notifyRequestResult(reqId, buildCurrentStateJson(false, "Remote session is closed."), false)
        }
    }

    /**
     * Called when a Desktop connection is established. Android-to-Desktop BYOK auto-sync has been
     * removed so connecting to Desktop never overrides Desktop's own BYOK configuration.
     */
    fun onDesktopConnected(uuid: String?) {
        if (destroyed || uuid == null || uuid.trim().isEmpty()) {
            return
        }
        synchronized(stateLock) {
            if (uuid != activeTargetUuid) {
                enabled = false
                active = false
                activeTargetUuid = ""
                activeRedactedUrl = ""
                boqBlocked = false
                status = "idle"
                message = ""
            }
        }
    }

    /** Pushes the current state snapshot to the Remote WebView (e.g. on `onPageFinished`). */
    fun broadcastCurrentState() {
        if (destroyed) {
            return
        }
        val push = Runnable {
            if (!destroyed) {
                notifyStateChanged(buildCurrentStateJson(true, null), false)
            }
        }
        if (isOnAndroidMainThread()) {
            try {
                STATE_BROADCAST_EXECUTOR.submit(push)
            } catch (_: RejectedExecutionException) {
            }
        } else {
            push.run()
        }
    }

    /**
     * Immediately stops the LAN bridge and, if Remote BYOK was active on [prevUuid],
     * issues a bounded ([RESET_RPC_TIMEOUT_MS]ms) `SetCloudCodeURL` reset back to
     * [DEFAULT_CLOUDCODE_RESET_URL] on an independent daemon pool so
     * `bgExecutor.shutdownNow()` never aborts the cleanup.
     */
    fun resetOnDisconnectOrSwitch(prevUuid: String?) {
        // Monotonic generation invalidates any in-flight enableAsync job immediately
        sessionGen.incrementAndGet()
        val wasBusy = activeJobToken.getAndSet(0L) != 0L
        activeWorkerFuture.getAndSet(null)?.cancel(true)

        val targetToReset: String
        val shouldResetDesktop: Boolean
        synchronized(stateLock) {
            val candidate = if (!prevUuid.isNullOrBlank()) prevUuid.trim() else activeTargetUuid
            shouldResetDesktop = (active || wasBusy) && candidate.isNotEmpty()
            targetToReset = candidate
            enabled = false
            active = false
            activeTargetUuid = ""
            activeRedactedUrl = ""
            boqBlocked = false
            status = "idle"
            message = ""
        }
        lanServer.stop()

        if (shouldResetDesktop && relayClient != null) {
            launchBoundedReset(targetToReset)
        }
    }

    /** Tears down coordinator resources on [RemoteSessionHost.destroy]. */
    fun destroy(prevUuid: String?) {
        destroyed = true
        resetOnDisconnectOrSwitch(prevUuid)
        workerExecutor.shutdownNow()
    }

    internal fun getSessionGenerationForTest(): Long = sessionGen.get()

    internal fun isStaleGeneration(expectedGen: Long, expectedTargetUuid: String?): Boolean {
        if (destroyed || sessionGen.get() != expectedGen) {
            return true
        }
        if (!expectedTargetUuid.isNullOrEmpty()) {
            val current = getConnectedDesktopUuidSafe()
            if (expectedTargetUuid != current) {
                return true
            }
        }
        return false
    }

    private fun abortStaleEnable(
        requestId: String?,
        staleTargetUuid: String?,
        resetDesktopUrl: Boolean,
        myJobToken: Long,
        startedLanToken: String?,
    ) {
        if (!startedLanToken.isNullOrEmpty()) {
            lanServer.stopIfTokenMatches(startedLanToken)
        }
        if (resetDesktopUrl && !staleTargetUuid.isNullOrEmpty() && relayClient != null) {
            launchBoundedReset(staleTargetUuid)
        }
        releaseBusyToken(myJobToken)
        if (!destroyed && !requestId.isNullOrEmpty()) {
            notifyRequestResult(requestId, buildCurrentStateJson(false, "Session changed; cancelled sync."), false)
        }
    }

    private fun launchBoundedReset(targetUuid: String) {
        try {
            RESET_EXECUTOR.submit {
                try {
                    val res = callSetCloudCodeUrl(targetUuid, DEFAULT_CLOUDCODE_RESET_URL, RESET_RPC_TIMEOUT_MS)
                    if (!res.ok) {
                        logWarn("Desktop SetCloudCodeURL reset warning for $targetUuid: ${res.status} ${res.errorText}")
                    } else {
                        logInfo("Restored Desktop $targetUuid to default CloudCode URL.")
                    }
                } catch (_: Throwable) {
                }
            }
        } catch (_: RejectedExecutionException) {
        }
    }

    @Throws(Exception::class)
    private fun runEnableFlow(
        targetUuid: String,
        prefs: RemoteDesktopManager.ByokPrefs,
        requestId: String,
        myGen: Long,
        myJobToken: Long,
    ) {
        if (isStaleGeneration(myGen, targetUuid)) {
            abortStaleEnable(requestId, targetUuid, false, myJobToken, null)
            return
        }
        if (targetUuid.isEmpty()) {
            finishEnableFailure(requestId, "Not connected to a Remote Desktop session.", false, myGen, myJobToken)
            return
        }
        if (relayClient == null) {
            finishEnableFailure(requestId, "Remote relay client unavailable.", false, myGen, myJobToken)
            return
        }

        val configuredModels = countConfiguredAndroidModels()
        if (configuredModels <= 0) {
            finishEnableFailure(
                requestId,
                "No enabled Android API Key models found. Configure and enable an API key in Local Android -> Settings -> AI Models & API Keys first.",
                false,
                myGen,
                myJobToken,
            )
            return
        }

        if (RemoteDesktopManager.BYOK_MODE_LAN == prefs.mode) {
            runLanEnableFlow(targetUuid, prefs, configuredModels, requestId, myGen, myJobToken)
        } else {
            runLoopbackEnableFlow(targetUuid, configuredModels, requestId, myGen, myJobToken)
        }
    }

    @Throws(Exception::class)
    private fun runLanEnableFlow(
        targetUuid: String,
        prefs: RemoteDesktopManager.ByokPrefs,
        configuredModels: Int,
        requestId: String,
        myGen: Long,
        myJobToken: Long,
    ) {
        if (isStaleGeneration(myGen, targetUuid)) {
            abortStaleEnable(requestId, targetUuid, false, myJobToken, null)
            return
        }
        var selectedHost = prefs.lanHostOverride
        if (selectedHost.isEmpty()) {
            val detected = RemoteByokLanServer.detectReachableLanIps()
            if (detected.isNotEmpty()) {
                selectedHost = detected[0]
            }
        }
        if (selectedHost.isEmpty() || !RemoteByokLanServer.isValidLanHost(selectedHost)) {
            lanServer.stop()
            finishEnableFailure(
                requestId,
                "No reachable Wi-Fi, Hotspot, or Tailscale IPv4 found. Connect to the same network, enter a Host/IP override (or 127.0.0.1 with adb reverse), or switch to Desktop Loopback mode.",
                false,
                myGen,
                myJobToken,
            )
            return
        }

        if (isStaleGeneration(myGen, targetUuid)) {
            abortStaleEnable(requestId, targetUuid, false, myJobToken, null)
            return
        }
        // Pin listener to the exact local interface (127.0.0.1, Tailscale, or Wi-Fi IP) when
        // selectedHost resolves locally, falling back to 0.0.0.0 only for non-local hostnames.
        val localBind = RemoteByokLanServer.resolveLocalBindAddress(selectedHost)
        lanServer.setBindAddress(localBind)
        val port = lanServer.start()
        val token = lanServer.getActiveToken()
        if (isStaleGeneration(myGen, targetUuid)) {
            abortStaleEnable(requestId, targetUuid, false, myJobToken, token)
            return
        }
        val actualUrl = RemoteByokLanServer.buildActualCloudCodeUrl(selectedHost, port, token)
        val redactedUrl = RemoteByokLanServer.buildRedactedCloudCodeUrl(selectedHost, port)
        if (actualUrl.isEmpty()) {
            lanServer.stopIfTokenMatches(token)
            finishEnableFailure(requestId, "Failed to construct valid LAN bridge URL.", false, myGen, myJobToken)
            return
        }

        updateSyncProgress("Pointing Desktop to Android LAN bridge ($redactedUrl)...", myGen)
        if (isStaleGeneration(myGen, targetUuid)) {
            abortStaleEnable(requestId, targetUuid, false, myJobToken, token)
            return
        }
        val setRes = callSetCloudCodeUrl(targetUuid, actualUrl, 15_000)
        if (isStaleGeneration(myGen, targetUuid)) {
            // If SetCloudCodeURL succeeded on a stale target, immediately restore default URL
            abortStaleEnable(requestId, targetUuid, setRes.ok, myJobToken, token)
            return
        }
        if (!setRes.ok) {
            // Pass pre-captured `token` so diagnostic redaction still works after lanServer.stop()
            lanServer.stopIfTokenMatches(token)
            handleSetCloudCodeUrlFailure(setRes, requestId, false, myGen, myJobToken, token)
            return
        }

        finishEnableSuccess(
            targetUuid,
            redactedUrl,
            "Direct LAN bridge active ($configuredModels model${if (configuredModels == 1) "" else "s"} via $redactedUrl).",
            requestId,
            myGen,
            myJobToken,
            token,
        )
    }

    @Throws(Exception::class)
    private fun runLoopbackEnableFlow(
        targetUuid: String,
        configuredModels: Int,
        requestId: String,
        myGen: Long,
        myJobToken: Long,
    ) {
        val client = relayClient ?: return
        // Stop LAN server if switching from LAN -> Loopback
        lanServer.stop()
        if (isStaleGeneration(myGen, targetUuid)) {
            abortStaleEnable(requestId, targetUuid, false, myJobToken, null)
            return
        }

        // 1. Export Android config + slotMap inside Kotlin ONLY (never through JS)
        val configBytes = buildDesktopExportConfigBytes()
        val proxyBytes = readProxyAssetBytes()
        if (proxyBytes == null || proxyBytes.isEmpty()) {
            finishEnableFailure(
                requestId,
                "Bundled Desktop loopback proxy asset is missing in APK.",
                false,
                myGen,
                myJobToken,
            )
            return
        }

        // 2. Discover Desktop standalone directory
        updateSyncProgress("Querying Desktop storage directory...", myGen)
        val dirRes = client.proxyCommandWithTimeout(
            targetUuid,
            RPC_GET_STANDALONE_DIR,
            buildUnaryJsonHeaders(),
            "{}".toByteArray(StandardCharsets.UTF_8),
            12_000,
        )
        if (isStaleGeneration(myGen, targetUuid)) {
            abortStaleEnable(requestId, targetUuid, false, myJobToken, null)
            return
        }
        if (!dirRes.ok) {
            val blocked = isBoqBlockedResult(dirRes)
            val err = redactDiagnosticMessage(dirRes.errorText ?: "HTTP ${dirRes.status}", "")
            finishEnableFailure(
                requestId,
                if (blocked) buildBoqBlockedMessage(false)
                else "Failed to query Desktop directory (GetStandaloneDir): $err",
                blocked,
                myGen,
                myJobToken,
            )
            return
        }

        val standaloneDir = parseStandaloneDir(dirRes.payload)
        if (standaloneDir.isEmpty()) {
            finishEnableFailure(requestId, "Desktop returned an empty standaloneDir.", false, myGen, myJobToken)
            return
        }
        val isWindows = isWindowsPath(standaloneDir)
        if (containsUnsafePathChars(standaloneDir, isWindows)) {
            finishEnableFailure(requestId, "Desktop returned an unsafe standaloneDir path.", false, myGen, myJobToken)
            return
        }

        val initNonce = RelayCodec.randomHex(8)
        val runNonce = RelayCodec.randomHex(8)
        val dirFsPath = joinTargetDir(standaloneDir, DESKTOP_SUBDIR, isWindows)
        val proxyFsPath = joinTargetPath(standaloneDir, DESKTOP_SUBDIR, DESKTOP_PROXY_FILENAME, isWindows)
        val configFsPath = joinTargetPath(standaloneDir, DESKTOP_SUBDIR, DESKTOP_CONFIG_FILENAME, isWindows)
        val launcherFsPath = joinTargetPath(standaloneDir, DESKTOP_SUBDIR, DESKTOP_LAUNCHER_FILENAME, isWindows)

        val proxyUri = toFileUri(proxyFsPath, isWindows)
        val configUri = toFileUri(configFsPath, isWindows)
        val launcherUri = toFileUri(launcherFsPath, isWindows)
        val launcherBytes = buildLauncherScript(DESKTOP_LOOPBACK_PORT, runNonce)
            .toByteArray(StandardCharsets.UTF_8)

        // 3. Push non-secret proxy.mjs & launcher.mjs first, then lock agy-remote-byok dir (0700 / NTFS ACL)
        //    and verify Node >= 18 BEFORE plaintext API keys (config.json) are ever written to Desktop.
        if (isStaleGeneration(myGen, targetUuid)) {
            abortStaleEnable(requestId, targetUuid, false, myJobToken, null)
            return
        }
        updateSyncProgress("Preparing isolated Desktop proxy directory...", myGen)
        val wProxy = callWriteFile(targetUuid, proxyUri, proxyBytes)
        if (!wProxy.ok) {
            handleStepRpcFailure("WriteFile(proxy.mjs)", wProxy, requestId, myGen, myJobToken)
            return
        }
        val wLaunch = callWriteFile(targetUuid, launcherUri, launcherBytes)
        if (!wLaunch.ok) {
            handleStepRpcFailure("WriteFile(launcher.mjs)", wLaunch, requestId, myGen, myJobToken)
            return
        }
        if (isStaleGeneration(myGen, targetUuid)) {
            abortStaleEnable(requestId, targetUuid, false, myJobToken, null)
            return
        }
        val initCmd = buildTerminalInitCommand(dirFsPath, launcherFsPath, isWindows, initNonce)
        val initOutcome = runDesktopTerminalCommand(targetUuid, initCmd, initNonce)
        if (isStaleGeneration(myGen, targetUuid)) {
            abortStaleEnable(requestId, targetUuid, false, myJobToken, null)
            return
        }
        if (!initOutcome.ready) {
            val errMsg = if (initOutcome.boqBlocked) {
                buildBoqBlockedMessage(false)
            } else {
                formatTerminalLaunchError(initOutcome)
            }
            finishEnableFailure(requestId, errMsg, initOutcome.boqBlocked, myGen, myJobToken)
            return
        }

        // 4. Write config.json into the already-locked directory and start/reload 127.0.0.1:45269
        updateSyncProgress("Syncing Android API keys to Desktop loopback proxy...", myGen)
        val wCfg = callWriteFile(targetUuid, configUri, configBytes)
        if (!wCfg.ok) {
            handleStepRpcFailure("WriteFile(config.json)", wCfg, requestId, myGen, myJobToken)
            return
        }
        var proxyVerifiedReady = false
        try {
            if (isStaleGeneration(myGen, targetUuid)) {
                wipeDesktopConfigQuietly(targetUuid, configUri)
                abortStaleEnable(requestId, targetUuid, false, myJobToken, null)
                return
            }
            updateSyncProgress("Starting Desktop loopback proxy on 127.0.0.1:$DESKTOP_LOOPBACK_PORT...", myGen)
            val launch = runDesktopTerminalLauncher(
                targetUuid, configFsPath, launcherFsPath, isWindows, runNonce
            )
            if (isStaleGeneration(myGen, targetUuid)) {
                wipeDesktopConfigQuietly(targetUuid, configUri)
                abortStaleEnable(requestId, targetUuid, false, myJobToken, null)
                return
            }
            if (!launch.ready) {
                // Wipe config.json on ALL launch failures so API keys never linger when launch fails
                wipeDesktopConfigQuietly(targetUuid, configUri)
                val errMsg = if (launch.boqBlocked) {
                    buildBoqBlockedMessage(false)
                } else {
                    formatTerminalLaunchError(launch)
                }
                finishEnableFailure(requestId, errMsg, launch.boqBlocked, myGen, myJobToken)
                return
            }
            proxyVerifiedReady = true

            // 5. Switch Desktop's CloudCodeURL at runtime to http://127.0.0.1:45269/cloudcode
            if (isStaleGeneration(myGen, targetUuid)) {
                abortStaleEnable(requestId, targetUuid, false, myJobToken, null)
                return
            }
            updateSyncProgress("Activating Android API keys on Desktop...", myGen)
            val cloudCodeUrl = launch.cloudCodeUrl.ifBlank { DESKTOP_LOOPBACK_CLOUDCODE_URL }
            val setRes = callSetCloudCodeUrl(targetUuid, cloudCodeUrl, 15_000)
            if (isStaleGeneration(myGen, targetUuid)) {
                abortStaleEnable(requestId, targetUuid, setRes.ok, myJobToken, null)
                return
            }
            if (!setRes.ok) {
                if (!isBoqBlockedResult(setRes)) {
                    wipeDesktopConfigQuietly(targetUuid, configUri)
                }
                handleSetCloudCodeUrlFailure(setRes, requestId, true, myGen, myJobToken, "")
                return
            }

            val finalCount = if (launch.reportedModelCount > 0) launch.reportedModelCount else configuredModels
            finishEnableSuccess(
                targetUuid,
                cloudCodeUrl,
                "Desktop loopback proxy active ($finalCount model${if (finalCount == 1) "" else "s"} on 127.0.0.1:$DESKTOP_LOOPBACK_PORT).",
                requestId,
                myGen,
                myJobToken,
                null,
            )
        } catch (t: Throwable) {
            if (!proxyVerifiedReady) {
                wipeDesktopConfigQuietly(targetUuid, configUri)
            }
            throw t
        }
    }

    private fun wipeDesktopConfigQuietly(targetUuid: String?, configUri: String?) {
        if (relayClient == null || targetUuid.isNullOrEmpty() || configUri.isNullOrEmpty()) {
            return
        }
        try {
            callWriteFile(targetUuid, configUri, "{}\n".toByteArray(StandardCharsets.UTF_8))
        } catch (_: Throwable) {
        }
    }

    @Throws(Exception::class)
    private fun runDesktopTerminalLauncher(
        targetUuid: String,
        configFsPath: String,
        launcherFsPath: String,
        isWindows: Boolean,
        runNonce: String,
    ): TerminalLaunchOutcome {
        val cmd = buildTerminalLaunchCommand(configFsPath, launcherFsPath, isWindows, runNonce)
        return runDesktopTerminalCommand(targetUuid, cmd, runNonce)
    }

    @Throws(Exception::class)
    private fun runDesktopTerminalCommand(
        targetUuid: String,
        cmd: String,
        runNonce: String,
    ): TerminalLaunchOutcome {
        val client = relayClient
            ?: return TerminalLaunchOutcome(false, true, "RELAY_UNAVAILABLE", "Relay unavailable", 0, false)

        val createReq = JSONObject()
        createReq.put("skipAdopt", true)
        val createRes = client.proxyCommandWithTimeout(
            targetUuid,
            RPC_CREATE_TERMINAL,
            buildUnaryJsonHeaders(),
            createReq.toString().toByteArray(StandardCharsets.UTF_8),
            12_000,
        )
        if (!createRes.ok) {
            val err = redactDiagnosticMessage(createRes.errorText ?: "HTTP ${createRes.status}", "")
            return TerminalLaunchOutcome(
                false, true, "CREATE_TERMINAL_FAILED",
                "CreateTerminal failed: $err", 0, isBoqBlockedResult(createRes),
            )
        }

        val terminalId = parseTerminalId(createRes.payload)
        if (terminalId.isEmpty()) {
            return TerminalLaunchOutcome(
                false, true, "CREATE_TERMINAL_FAILED",
                "Desktop CreateTerminal returned empty terminalId.", 0, false,
            )
        }

        val streamCancel = RemoteRelayClient.CancelHandle()
        val doneLatch = CountDownLatch(1)
        val outcomeRef = AtomicReference<TerminalLaunchOutcome?>(null)
        val outputBuf = StringBuilder()
        val frameAcc = ConnectFrameAccumulator()

        try {
            TERM_STREAM_EXECUTOR.submit {
                try {
                    val streamReq = JSONObject()
                    streamReq.put("terminalId", terminalId)
                    streamReq.put("resumeOffset", 0)
                    val framedBody = encodeConnectJsonFrame(
                        streamReq.toString().toByteArray(StandardCharsets.UTF_8),
                    )
                    val streamHeaders = HashMap<String, String>()
                    streamHeaders["content-type"] = "application/connect+json"
                    streamHeaders["connect-protocol-version"] = "1"

                    client.streamProxyCommand(
                        targetUuid,
                        RPC_STREAM_TERMINAL_OUTPUT,
                        streamHeaders,
                        framedBody,
                        object : RemoteRelayClient.StreamListener {
                            override fun onChunk(payload: ByteArray, headers: Map<String, String>) {
                                // Detect embedded non-2xx upstream status in relay chunk headers
                                val hdrErr = parseStreamHeaderErrorOutcome(headers, payload)
                                if (hdrErr != null) {
                                    outcomeRef.compareAndSet(null, hdrErr)
                                    streamCancel.cancel()
                                    doneLatch.countDown()
                                    return
                                }

                                val frames = frameAcc.feedFrames(payload)
                                for (frame in frames) {
                                    if (frame.isEndStream()) {
                                        val endErr = parseEndStreamErrorOutcome(frame.json)
                                        if (endErr != null) {
                                            outcomeRef.compareAndSet(null, endErr)
                                            streamCancel.cancel()
                                            doneLatch.countDown()
                                            return
                                        }
                                        continue
                                    }
                                    val text = extractTerminalOutputText(frame.json)
                                    if (text.isEmpty()) {
                                        continue
                                    }
                                    synchronized(outputBuf) {
                                        outputBuf.append(text)
                                        if (outputBuf.length > MAX_TERMINAL_OUTPUT_CHARS) {
                                            outputBuf.delete(0, outputBuf.length - MAX_TERMINAL_OUTPUT_CHARS)
                                        }
                                        val parsed = parseTerminalLaunchOutcome(outputBuf.toString(), runNonce)
                                        if (parsed != null) {
                                            outcomeRef.compareAndSet(null, parsed)
                                            streamCancel.cancel()
                                            doneLatch.countDown()
                                            return
                                        }
                                    }
                                }
                            }

                            override fun onDone() {
                                doneLatch.countDown()
                            }

                            override fun onError(status: Int, canonicalCode: Int, errorText: String?) {
                                if (!streamCancel.isCancelled()) {
                                    val blocked = isBoqBlockedResult(
                                        RemoteRelayClient.UnaryResult.error(status, canonicalCode, errorText),
                                    )
                                    outcomeRef.compareAndSet(
                                        null,
                                        TerminalLaunchOutcome(
                                            false,
                                            true,
                                            "STREAM_ERROR",
                                            "Terminal output stream error ($status): ${redactDiagnosticMessage(errorText, "")}",
                                            0,
                                            blocked,
                                        ),
                                    )
                                }
                                doneLatch.countDown()
                            }
                        },
                        streamCancel,
                    )
                } catch (t: Throwable) {
                    if (!streamCancel.isCancelled()) {
                        outcomeRef.compareAndSet(
                            null,
                            TerminalLaunchOutcome(
                                false, true, "STREAM_ERROR",
                                redactDiagnosticMessage(t.message, ""), 0, false,
                            ),
                        )
                    }
                    doneLatch.countDown()
                }
            }

            // Brief yield so StreamTerminalOutput subscribes before the command echoes/exits
            try {
                Thread.sleep(200L)
            } catch (_: InterruptedException) {
                Thread.currentThread().interrupt()
                return TerminalLaunchOutcome(
                    false, true, "CANCELLED",
                    "Remote BYOK sync cancelled.", 0, false,
                )
            }

            val inputReq = JSONObject()
            inputReq.put("terminalId", terminalId)
            inputReq.put("input", RelayCodec.base64Encode(cmd.toByteArray(StandardCharsets.UTF_8)))
            inputReq.put("inputStreamId", UUID.randomUUID().toString())
            inputReq.put("inputOffset", 0)

            val inputRes = client.proxyCommandWithTimeout(
                targetUuid,
                RPC_SEND_TERMINAL_INPUT,
                buildUnaryJsonHeaders(),
                inputReq.toString().toByteArray(StandardCharsets.UTF_8),
                10_000,
            )
            if (!inputRes.ok) {
                val err = redactDiagnosticMessage(inputRes.errorText ?: "HTTP ${inputRes.status}", "")
                return TerminalLaunchOutcome(
                    false, true, "SEND_INPUT_FAILED",
                    "SendTerminalInput failed: $err", 0, isBoqBlockedResult(inputRes),
                )
            }

            try {
                doneLatch.await(TERMINAL_READY_TIMEOUT_MS.toLong(), TimeUnit.MILLISECONDS)
            } catch (_: InterruptedException) {
                Thread.currentThread().interrupt()
                return TerminalLaunchOutcome(
                    false, true, "CANCELLED",
                    "Remote BYOK sync cancelled.", 0, false,
                )
            }
            outcomeRef.get()?.let { return it }
            synchronized(outputBuf) {
                parseTerminalLaunchOutcome(outputBuf.toString(), runNonce)?.let { return it }
            }
            return TerminalLaunchOutcome(
                false,
                true,
                "START_TIMEOUT",
                "Timed out waiting for Desktop loopback proxy to become ready on 127.0.0.1:$DESKTOP_LOOPBACK_PORT.",
                0,
            )
        } finally {
            streamCancel.cancel()
            closeTerminalQuietly(targetUuid, terminalId)
        }
    }

    private fun closeTerminalQuietly(targetUuid: String?, terminalId: String?) {
        val client = relayClient ?: return
        if (targetUuid.isNullOrEmpty() || terminalId.isNullOrEmpty()) {
            return
        }
        try {
            val req = JSONObject()
            req.put("terminalId", terminalId)
            client.proxyCommandWithTimeout(
                targetUuid,
                RPC_CLOSE_TERMINAL,
                buildUnaryJsonHeaders(),
                req.toString().toByteArray(StandardCharsets.UTF_8),
                RESET_RPC_TIMEOUT_MS,
            )
        } catch (_: Throwable) {
        }
    }

    @Throws(Exception::class)
    private fun callWriteFile(targetUuid: String, uri: String, content: ByteArray): RemoteRelayClient.UnaryResult {
        val req = JSONObject()
        req.put("uri", uri)
        req.put("content", RelayCodec.base64Encode(content))
        req.put("overwrite", true)
        return relayClient!!.proxyCommandWithTimeout(
            targetUuid,
            RPC_WRITE_FILE,
            buildUnaryJsonHeaders(),
            req.toString().toByteArray(StandardCharsets.UTF_8),
            20_000,
        )
    }

    @Throws(Exception::class)
    private fun callSetCloudCodeUrl(targetUuid: String, url: String, timeoutMs: Int): RemoteRelayClient.UnaryResult {
        val req = JSONObject()
        req.put("url", url)
        return relayClient!!.proxyCommandWithTimeout(
            targetUuid,
            RPC_SET_CLOUD_CODE_URL,
            buildUnaryJsonHeaders(),
            req.toString().toByteArray(StandardCharsets.UTF_8),
            timeoutMs,
        )
    }

    private fun handleStepRpcFailure(
        step: String,
        res: RemoteRelayClient.UnaryResult,
        requestId: String,
        myGen: Long,
        myJobToken: Long,
    ) {
        val blocked = isBoqBlockedResult(res)
        val err = redactDiagnosticMessage(res.errorText ?: "HTTP ${res.status}", "")
        finishEnableFailure(
            requestId,
            if (blocked) buildBoqBlockedMessage(false) else "$step failed: $err",
            blocked,
            myGen,
            myJobToken,
        )
    }

    private fun handleSetCloudCodeUrlFailure(
        res: RemoteRelayClient.UnaryResult,
        requestId: String,
        proxyAlreadyRunningOnDesktop: Boolean,
        myGen: Long,
        myJobToken: Long,
        activeLanToken: String?,
    ) {
        val blocked = isBoqBlockedResult(res)
        val tokenToRedact = if (!activeLanToken.isNullOrEmpty()) activeLanToken else lanServer.getActiveToken()
        val err = redactDiagnosticMessage(res.errorText ?: "HTTP ${res.status}", tokenToRedact)
        val msg = if (blocked) {
            buildBoqBlockedMessage(proxyAlreadyRunningOnDesktop)
        } else {
            "Desktop SetCloudCodeURL failed: $err"
        }
        finishEnableFailure(requestId, msg, blocked, myGen, myJobToken)
    }

    private fun updateSyncProgress(msg: String?, myGen: Long) {
        synchronized(stateLock) {
            if (destroyed || sessionGen.get() != myGen) {
                return
            }
            status = "syncing"
            message = msg ?: ""
        }
        notifyStateChanged(buildCurrentStateJson(true, null), false)
    }

    private fun finishEnableSuccess(
        targetUuid: String,
        redactedUrl: String?,
        msg: String?,
        requestId: String,
        myGen: Long,
        myJobToken: Long,
        startedLanToken: String?,
    ) {
        var stale = false
        synchronized(stateLock) {
            if (destroyed || sessionGen.get() != myGen || targetUuid != getConnectedDesktopUuidSafe()) {
                stale = true
            } else {
                enabled = true
                active = true
                activeTargetUuid = targetUuid
                activeRedactedUrl = redactedUrl ?: ""
                boqBlocked = false
                status = "active"
                message = msg ?: ""
            }
        }
        if (stale) {
            abortStaleEnable(requestId, targetUuid, true, myJobToken, startedLanToken)
            return
        }
        releaseBusyToken(myJobToken)
        val stateJson = buildCurrentStateJson(true, null)
        notifyStateChanged(stateJson, true)
        notifyRequestResult(requestId, stateJson, true)
    }

    internal fun finishEnableFailure(
        requestId: String?,
        errMsg: String?,
        blocked: Boolean,
        myGen: Long,
        myJobToken: Long,
    ) {
        var stale = false
        synchronized(stateLock) {
            if (destroyed || sessionGen.get() != myGen) {
                stale = true
            } else {
                enabled = false
                active = false
                activeTargetUuid = ""
                activeRedactedUrl = ""
                boqBlocked = blocked
                status = "error"
                message = errMsg ?: "Failed to enable Android API keys."
            }
        }
        if (!stale) {
            // Never leave an active LAN bridge listening after any enable failure or exception
            lanServer.stop()
        }
        releaseBusyToken(myJobToken)
        if (stale) {
            return
        }
        val errStateJson = buildCurrentStateJson(false, null)
        notifyStateChanged(errStateJson, false)
        notifyRequestResult(requestId, errStateJson, false)
    }

    private fun notifyStateChanged(stateJson: String, refreshUserStatus: Boolean) {
        if (callback != null && !destroyed) {
            callback.onByokStateChanged(stateJson, refreshUserStatus)
        }
    }

    private fun notifyRequestResult(requestId: String?, stateJson: String, refreshUserStatus: Boolean) {
        if (callback != null && !destroyed && !requestId.isNullOrEmpty()) {
            callback.onByokRequestResult(requestId, stateJson, refreshUserStatus)
        }
    }

    private fun getConnectedDesktopUuidSafe(): String =
        callback?.getConnectedDesktopUuid()?.trim() ?: ""

    @Throws(Exception::class)
    private fun buildDesktopExportConfigBytes(): ByteArray {
        val liveCfg = AiModelManager.getConfig(appContext)
        val exportCfg = JSONObject(liveCfg.toString())
        // Always enable BYOK inside the exported Desktop loopback config copy when user enables it
        exportCfg.put("enabled", true)

        var slotMap = JSONObject()
        val ctx = appContext
        if (ctx != null) {
            try {
                val prefs = ctx.getSharedPreferences(AI_PREFS_NAME, Context.MODE_PRIVATE)
                val rawMap = prefs.getString(AI_KEY_SLOT_MAP_JSON, "{}")
                if (!rawMap.isNullOrBlank()) {
                    slotMap = JSONObject(rawMap)
                }
            } catch (_: Throwable) {
            }
        }

        val wrapper = JSONObject()
        wrapper.put("format", "agy-byok-desktop-state-v1")
        wrapper.put("version", 1)
        wrapper.put("config", exportCfg)
        wrapper.put("slotMap", slotMap)
        return (wrapper.toString(2) + "\n").toByteArray(StandardCharsets.UTF_8)
    }

    private fun readProxyAssetBytes(): ByteArray? {
        val ctx = appContext ?: return null
        return try {
            ctx.assets.open(PROXY_ASSET_PATH).use { input ->
                val out = ByteArrayOutputStream(32768)
                val buf = ByteArray(8192)
                var n: Int
                while (input.read(buf).also { n = it } != -1) {
                    out.write(buf, 0, n)
                }
                out.toByteArray()
            }
        } catch (e: IOException) {
            logWarn("Failed to read $PROXY_ASSET_PATH: ${e.message}")
            null
        }
    }

    private fun countConfiguredAndroidModels(): Int {
        val ctx = appContext ?: return 0
        return try {
            AiModelManager.ensureHealthLoaded(ctx)
            val cfg = AiModelManager.getConfig(ctx)
            countActiveByokModelsFromConfig(cfg, AiProfileHealth.getInstance(), System.currentTimeMillis())
        } catch (_: Throwable) {
            0
        }
    }

    private fun hasEnabledAndroidProfilesForAutoSync(): Boolean {
        val ctx = appContext ?: return false
        return try {
            AiModelManager.ensureHealthLoaded(ctx)
            val cfg = AiModelManager.getConfig(ctx)
            if (!cfg.optBoolean("enabled", false)) {
                return false
            }
            countActiveByokModelsFromConfig(cfg, AiProfileHealth.getInstance(), System.currentTimeMillis()) > 0
        } catch (_: Throwable) {
            false
        }
    }

    private fun buildCurrentStateJson(ok: Boolean, overrideMessage: String?): String {
        val prefs = RemoteDesktopManager.getByokPrefs(appContext)
        val detectedIps = RemoteByokLanServer.detectReachableLanIps()
        val modelCount = countConfiguredAndroidModels()
        val hasProfiles = modelCount > 0

        val curEnabled: Boolean
        val curActive: Boolean
        val curBusy = isBusy()
        val curActiveUrl: String
        var curStatus: String
        val curMessage: String
        val curBoqBlocked: Boolean
        synchronized(stateLock) {
            curEnabled = enabled
            curActive = active
            curActiveUrl = if (active) activeRedactedUrl else ""
            curStatus = status
            curMessage = overrideMessage ?: message
            curBoqBlocked = boqBlocked
        }
        if (!ok && overrideMessage != null) {
            curStatus = "error"
        }
        return buildStateJson(
            ok,
            curEnabled,
            curActive,
            curBusy,
            prefs.mode,
            prefs.autoSync,
            prefs.lanHostOverride,
            detectedIps,
            curActiveUrl,
            modelCount,
            hasProfiles,
            curStatus,
            redactDiagnosticMessage(curMessage, lanServer.getActiveToken()),
            curBoqBlocked,
        )
    }

    companion object {
        private const val TAG = "RemoteByokCoordinator"

        /**
         * Canonical Google CloudCode reset URL.
         * CRITICAL: NEVER reset `SetCloudCodeURL` with `""` (empty string breaks
         * Desktop's `StandaloneAuthProvider.GetEndpointURL`).
         */
        const val DEFAULT_CLOUDCODE_RESET_URL: String = "https://daily-cloudcode-pa.googleapis.com"

        const val DESKTOP_LOOPBACK_PORT: Int = 45269
        const val DESKTOP_LOOPBACK_CLOUDCODE_URL: String =
            "http://127.0.0.1:$DESKTOP_LOOPBACK_PORT/cloudcode"

        internal const val PROXY_ASSET_PATH: String = "remote/byok-proxy.mjs"
        internal const val DESKTOP_SUBDIR: String = "agy-remote-byok"
        internal const val DESKTOP_PROXY_FILENAME: String = "proxy.mjs"
        internal const val DESKTOP_CONFIG_FILENAME: String = "config.json"
        internal const val DESKTOP_LAUNCHER_FILENAME: String = "launcher.mjs"

        internal const val RPC_SET_CLOUD_CODE_URL: String =
            "/exa.language_server_pb.LanguageServerService/SetCloudCodeURL"
        internal const val RPC_GET_STANDALONE_DIR: String =
            "/exa.language_server_pb.LanguageServerService/GetStandaloneDir"
        internal const val RPC_WRITE_FILE: String =
            "/exa.language_server_pb.LanguageServerService/WriteFile"
        internal const val RPC_CREATE_TERMINAL: String =
            "/exa.language_server_pb.LanguageServerService/CreateTerminal"
        internal const val RPC_SEND_TERMINAL_INPUT: String =
            "/exa.language_server_pb.LanguageServerService/SendTerminalInput"
        internal const val RPC_STREAM_TERMINAL_OUTPUT: String =
            "/exa.language_server_pb.LanguageServerService/StreamTerminalOutput"
        internal const val RPC_CLOSE_TERMINAL: String =
            "/exa.language_server_pb.LanguageServerService/CloseTerminal"

        internal const val RESET_RPC_TIMEOUT_MS: Int = 3_000
        internal const val TERMINAL_READY_TIMEOUT_MS: Int = 12_000
        private const val MAX_TERMINAL_OUTPUT_CHARS = 64 * 1024

        private const val AI_PREFS_NAME = "agy_ai_models_prefs"
        private const val AI_KEY_SLOT_MAP_JSON = "byok_slot_map_v1"

        private val BEARER_REDACT_RE: Pattern =
            Pattern.compile("(?i)(Bearer\\s+)[A-Za-z0-9._~+/-]+=*")
        private val KEY_PREFIX_REDACT_RE: Pattern =
            Pattern.compile("\\b(sk-[A-Za-z0-9_-]{8,}|AIza[0-9A-Za-z_-]{16,}|ya29\\.[0-9A-Za-z._-]{10,}|gsk_[0-9A-Za-z_-]{10,}|xai-[0-9A-Za-z_-]{10,})\\b")

        private val ANSI_OSC_RE: Pattern =
            Pattern.compile("\\u001b\\][^\\u0007\\u001b]*(?:\\u0007|\\u001b\\\\)")
        private val ANSI_CSI_RE: Pattern =
            Pattern.compile("\\u001b\\[[0-9;?]*[ -/]*[@-~]")

        private val RESET_EXECUTOR: ThreadPoolExecutor = ThreadPoolExecutor(
            2,
            2,
            15L,
            TimeUnit.SECONDS,
            LinkedBlockingQueue(8),
            RelayCodec.namedDaemonFactory("AgyRemoteByokReset"),
        ).apply { allowCoreThreadTimeOut(true) }

        private val TERM_STREAM_EXECUTOR: ThreadPoolExecutor = ThreadPoolExecutor(
            2,
            4,
            30L,
            TimeUnit.SECONDS,
            LinkedBlockingQueue(8),
            RelayCodec.namedDaemonFactory("AgyRemoteByokTermStream"),
        ).apply { allowCoreThreadTimeOut(true) }

        private fun buildBoqBlockedMessage(proxyAlreadyRunningOnDesktop: Boolean): String {
            if (proxyAlreadyRunningOnDesktop) {
                return "Google Remote Relay blocked runtime SetCloudCodeURL. Your keys are synced and running on Desktop 127.0.0.1:" +
                    "$DESKTOP_LOOPBACK_PORT — launch Desktop once with CLOUD_CODE_URL=$DESKTOP_LOOPBACK_CLOUDCODE_URL paragrav."
            }
            return "Google Remote Relay blocked runtime SetCloudCodeURL. Launch Desktop with CLOUD_CODE_URL=$DESKTOP_LOOPBACK_CLOUDCODE_URL paragrav."
        }

        /**
         * Pure JSON state builder strictly matching the shared JS <-> Android bridge contract.
         * NEVER accepts or emits API keys, OAuth tokens, or raw LAN bridge path tokens.
         */
        @JvmStatic
        internal fun buildStateJson(
            ok: Boolean,
            enabled: Boolean,
            active: Boolean,
            busy: Boolean,
            mode: String?,
            autoSync: Boolean,
            lanHostOverride: String?,
            detectedLanIps: List<String>?,
            activeUrl: String?,
            modelCount: Int,
            hasAndroidProfiles: Boolean,
            status: String?,
            message: String?,
            boqBlocked: Boolean,
        ): String {
            return try {
                val obj = JSONObject()
                obj.put("ok", ok)
                obj.put("enabled", enabled)
                obj.put("active", active)
                obj.put("busy", busy)
                obj.put("mode", RemoteDesktopManager.normalizeByokMode(mode))
                obj.put("autoSync", autoSync)
                obj.put("lanHostOverride", lanHostOverride ?: "")
                val ipsArr = JSONArray()
                if (detectedLanIps != null) {
                    for (ip in detectedLanIps) {
                        if (ip.isNotEmpty()) {
                            ipsArr.put(ip)
                        }
                    }
                }
                obj.put("detectedLanIps", ipsArr)
                obj.put("activeUrl", activeUrl ?: "")
                obj.put("modelCount", maxOf(0, modelCount))
                obj.put("hasAndroidProfiles", hasAndroidProfiles)
                obj.put("status", if (!status.isNullOrEmpty()) status else "idle")
                obj.put("message", message ?: "")
                obj.put("boqBlocked", boqBlocked)
                obj.toString()
            } catch (_: Throwable) {
                "{\"ok\":false,\"enabled\":false,\"active\":false,\"busy\":false," +
                    "\"mode\":\"loopback\",\"autoSync\":false,\"lanHostOverride\":\"\"," +
                    "\"detectedLanIps\":[],\"activeUrl\":\"\",\"modelCount\":0," +
                    "\"hasAndroidProfiles\":false,\"status\":\"error\"," +
                    "\"message\":\"Failed to serialize BYOK state\",\"boqBlocked\":false}"
            }
        }

        /**
         * Counts active catalog BYOK models (including multi-effort variants, capped at 150) using
         * the exact same selection rules as `CloudCodeHybridProxy`.
         */
        @JvmStatic
        internal fun countActiveByokModelsFromConfig(
            cfg: JSONObject?,
            health: AiProfileHealth?,
            nowMs: Long,
        ): Int {
            if (cfg == null) {
                return 0
            }
            val allSpecs = AiProfileStore.extractSpecs(cfg)
            val usable = ArrayList<AiProfileStore.ProfileSpec>()
            for (spec in allSpecs) {
                if (AiProfileStore.isUsableProfile(spec)) {
                    usable.add(spec)
                }
            }
            if (usable.isEmpty()) {
                return 0
            }

            val multiMode = cfg.optBoolean("multiProviderMode", false) ||
                "multi" == cfg.optString("activeProvider", "")
            val activeId = cfg.optString("activeProfileId", "")
            val selected: List<AiProfileStore.ProfileSpec> = if (!multiMode) {
                val picked = AiProfileStore.selectFirstHealthyProfile(usable, activeId, health, nowMs)
                if (picked != null) listOf(picked) else emptyList()
            } else {
                usable
            }

            val maxByokSlots = AiProfileStore.BYOK_PLACEHOLDER_MAX - AiProfileStore.BYOK_PLACEHOLDER_START
            val activeKeys = LinkedHashSet<String>()
            for (spec in selected) {
                val rawJson = spec.rawJson ?: continue
                val targetPid = if (!multiMode) AiProfileStore.AUTO_PROFILE_ID else spec.id
                val mArr = rawJson.optJSONArray("models") ?: continue
                for (i in 0 until mArr.length()) {
                    if (activeKeys.size >= maxByokSlots) {
                        break
                    }
                    val m = mArr.optJSONObject(i) ?: continue
                    if (!m.optBoolean("enabled", true)) {
                        continue
                    }
                    val rawId = m.optString("modelId", "").trim()
                    if (rawId.isEmpty()) {
                        continue
                    }
                    val efforts = extractCanonicalEfforts(m)
                    val remaining = maxByokSlots - activeKeys.size
                    if (efforts.size >= 2 && efforts.size <= remaining) {
                        for (ef in efforts) {
                            activeKeys.add(AiProfileStore.makeByokModelKey(targetPid, rawId, ef))
                        }
                    } else {
                        activeKeys.add(AiProfileStore.makeByokModelKey(targetPid, rawId))
                    }
                }
            }
            return activeKeys.size
        }

        private fun extractCanonicalEfforts(modelJson: JSONObject?): List<String> {
            val arr = modelJson?.optJSONArray("supportedEfforts")
            if (arr == null || arr.length() == 0) {
                return emptyList()
            }
            val raw = ArrayList<String>(arr.length())
            for (i in 0 until arr.length()) {
                val s = arr.optString(i, "").trim()
                if (s.isNotEmpty()) {
                    raw.add(s)
                }
            }
            return AiProfileStore.canonicalizeEfforts(raw)
        }

        /** Detects whether a Desktop path uses Windows drive/UNC format vs POSIX. */
        @JvmStatic
        internal fun isWindowsPath(path: String?): Boolean {
            if (path == null) {
                return false
            }
            val p = path.trim()
            if (p.length >= 3
                && ((p[0] in 'A'..'Z') || (p[0] in 'a'..'z'))
                && p[1] == ':'
                && (p[2] == '\\' || p[2] == '/')
            ) {
                return true
            }
            if (p.startsWith("\\\\")) {
                return true
            }
            return p.indexOf('\\') >= 0 && !p.startsWith("/")
        }

        @JvmStatic
        internal fun joinTargetDir(standaloneDir: String?, subDir: String, windows: Boolean): String {
            var base = standaloneDir?.trim() ?: ""
            while (base.length > 1 && (base.endsWith("/") || base.endsWith("\\"))) {
                if (windows && base.length == 3 && base[1] == ':') {
                    break
                }
                base = base.substring(0, base.length - 1)
            }
            if (windows) {
                val normBase = base.replace('/', '\\')
                return if (normBase.endsWith("\\")) "$normBase$subDir" else "$normBase\\$subDir"
            }
            return if (base == "/") "/$subDir" else "$base/$subDir"
        }

        @JvmStatic
        internal fun joinTargetPath(
            standaloneDir: String?,
            subDir: String,
            fileName: String,
            windows: Boolean,
        ): String {
            var base = standaloneDir?.trim() ?: ""
            while (base.length > 1 && (base.endsWith("/") || base.endsWith("\\"))) {
                // Preserve root like "C:\" or "/"
                if (windows && base.length == 3 && base[1] == ':') {
                    break
                }
                base = base.substring(0, base.length - 1)
            }
            val cleanSub = subDir.trim().trim('/', '\\')
            if (windows) {
                val normBase = base.replace('/', '\\')
                val sepBase = if (normBase.endsWith("\\")) normBase else "$normBase\\"
                return if (cleanSub.isEmpty()) {
                    "$sepBase$fileName"
                } else {
                    "$sepBase${cleanSub.replace('/', '\\')}\\$fileName"
                }
            }
            val sepBase = if (base == "/") "/" else "$base/"
            return if (cleanSub.isEmpty()) {
                "$sepBase$fileName"
            } else {
                "$sepBase${cleanSub.replace('\\', '/')}/$fileName"
            }
        }

        /**
         * Converts a POSIX or Windows filesystem path into an RFC 3986 `file://` URI suitable
         * for `LanguageServerService/WriteFile`.
         */
        @JvmStatic
        internal fun toFileUri(fsPath: String?, windows: Boolean): String {
            if (fsPath == null || fsPath.trim().isEmpty()) {
                return ""
            }
            val p = fsPath.trim()
            if (windows) {
                if (p.startsWith("\\\\")) {
                    // UNC path: \\server\share\dir\file -> file://server/share/dir/file
                    val rest = p.substring(2).replace('\\', '/')
                    val firstSlash = rest.indexOf('/')
                    if (firstSlash <= 0) {
                        return "file://" + encodeUriPathSegments(rest, false)
                    }
                    val host = rest.substring(0, firstSlash)
                    val pathPart = rest.substring(firstSlash)
                    return "file://" + host + encodeUriPathSegments(pathPart, false)
                }
                var slashPath = p.replace('\\', '/')
                if (!slashPath.startsWith("/")) {
                    slashPath = "/$slashPath"
                }
                return "file://" + encodeUriPathSegments(slashPath, true)
            }
            val slashPath = if (p.startsWith("/")) p else "/$p"
            return "file://" + encodeUriPathSegments(slashPath, false)
        }

        private fun encodeUriPathSegments(slashPath: String, preserveWindowsDriveColon: Boolean): String {
            val segments = slashPath.split("/")
            val sb = StringBuilder(slashPath.length + 16)
            for (i in segments.indices) {
                if (i > 0) {
                    sb.append('/')
                }
                val seg = segments[i]
                if (preserveWindowsDriveColon && i == 1 && seg.length == 2
                    && ((seg[0] in 'A'..'Z') || (seg[0] in 'a'..'z'))
                    && seg[1] == ':'
                ) {
                    sb.append(seg)
                    continue
                }
                val utf8 = seg.toByteArray(StandardCharsets.UTF_8)
                for (b in utf8) {
                    val c = b.toInt() and 0xFF
                    val unreserved = (c in 'A'.code..'Z'.code)
                        || (c in 'a'.code..'z'.code)
                        || (c in '0'.code..'9'.code)
                        || c == '-'.code || c == '.'.code || c == '_'.code || c == '~'.code
                    if (unreserved) {
                        sb.append(c.toChar())
                    } else {
                        sb.append('%')
                        RelayCodec.appendHexUpperByte(sb, c)
                    }
                }
            }
            return sb.toString()
        }

        @JvmStatic
        internal fun containsControlOrQuoteInjection(path: String?): Boolean =
            containsUnsafePathChars(path, false)

        /**
         * Rejects control chars / double quotes on all OSes, and additionally rejects shell
         * metacharacters that can break out of `cmd.exe`/`icacls` or PowerShell
         * quoting when the path is embedded in a terminal command.
         *
         * `!` is rejected on POSIX too: it is not safely expressible inside the double-quoted
         * argument list of the `sh -c` launcher when the outer shell runs with
         * `histexpand` enabled, so a path containing it is refused rather than mis-quoted.
         */
        @JvmStatic
        internal fun containsUnsafePathChars(path: String?, windows: Boolean): Boolean {
            if (path == null) {
                return true
            }
            for (i in 0 until path.length) {
                val c = path[i]
                if (c.code < 0x20 || c.code == 0x7F || c == '"') {
                    return true
                }
                if (windows && (c == '$' || c == '`' || c == '%' || c == '!')) {
                    return true
                }
                if (c == '&' || c == '|' || c == '<' || c == '>' || c == '^'
                    || c == ';' || c == '(' || c == ')' || c == '\''
                ) {
                    return true
                }
                if (!windows && c == '!') {
                    return true
                }
            }
            return false
        }

        /**
         * Generates the small cross-OS Node.js launcher written to
         * `<standaloneDir>/agy-remote-byok/launcher.mjs` via `WriteFile`.
         * Enforces `0600` / `icacls :(F)` user-only permissions on `config.json`
         * (including NTFS DELETE permission required for atomic `renameSync` updates),
         * verifies Node >= 18, reuses/live-reloads an existing healthy proxy on `127.0.0.1:45269`
         * without respawning, or spawns `proxy.mjs` detached and waits for `/health`.
         */
        @JvmStatic
        internal fun buildLauncherScript(port: Int, runNonce: String?): String {
            val safeNonce = runNonce ?: "0000"
            return "import crypto from 'node:crypto';\n" +
                "import fs from 'node:fs';\n" +
                "import http from 'node:http';\n" +
                "import path from 'node:path';\n" +
                "import { execFileSync, spawn } from 'node:child_process';\n" +
                "import { fileURLToPath } from 'node:url';\n" +
                "const PORT = " + port + ";\n" +
                "const nonceIdx = process.argv.indexOf('--nonce');\n" +
                "const NONCE = (nonceIdx >= 0 && process.argv[nonceIdx + 1]) ? process.argv[nonceIdx + 1] : " + JSONObject.quote(safeNonce) + ";\n" +
                "const READY_PREFIX = ['__AGY_BYOK', 'READY__'].join('_') + ':' + NONCE + ':';\n" +
                "const ERR_PREFIX = ['__AGY_BYOK', 'ERR__'].join('_') + ':' + NONCE + ':';\n" +
                "const dir = path.dirname(fileURLToPath(import.meta.url));\n" +
                "const proxyPath = path.join(dir, 'proxy.mjs');\n" +
                "const configPath = path.join(dir, 'config.json');\n" +
                "const pidPath = path.join(dir, 'proxy.pid');\n" +
                "const tokenPath = path.join(dir, 'proxy.token');\n" +
                "function readAuthToken() {\n" +
                "  try {\n" +
                "    const tok = String(fs.readFileSync(tokenPath, 'utf8')).trim().toLowerCase();\n" +
                "    return /^[0-9a-f]{32,}$/.test(tok) ? tok : '';\n" +
                "  } catch { return ''; }\n" +
                "}\n" +
                "function writeAuthToken(tok) {\n" +
                "  fs.writeFileSync(tokenPath, tok + '\\n', { mode: 0o600 });\n" +
                "  try { fs.chmodSync(tokenPath, 0o600); } catch {}\n" +
                "}\n" +
                "function derivePathToken(tok) {\n" +
                "  return 'k' + crypto.createHash('sha256').update('byok:' + tok).digest('hex').slice(0, 32);\n" +
                "}\n" +
                "function authenticatedCloudCodeUrl(tok) {\n" +
                "  return 'http://127.0.0.1:' + PORT + '/cloudcode/' + derivePathToken(tok);\n" +
                "}\n" +
                "// Locks an NTFS path to the current user only, via a direct argv (never cmd /c) so a\n" +
                "// principal containing spaces or metacharacters cannot be reinterpreted by a shell.\n" +
                "function lockAcl(target, specs) {\n" +
                "  const user = process.env.USERNAME || '';\n" +
                "  const domain = process.env.USERDOMAIN || '';\n" +
                "  const principal = domain && user ? (domain + '\\\\' + user) : user;\n" +
                "  if (!principal) return;\n" +
                "  try {\n" +
                "    execFileSync('icacls', [target, '/inheritance:r', '/grant:r', ...specs], { stdio: 'ignore', windowsHide: true });\n" +
                "  } catch {}\n" +
                "}\n" +
                "const major = Number.parseInt(String(process.versions.node || '').split('.')[0], 10);\n" +
                "if (!Number.isFinite(major) || major < 18) {\n" +
                "  console.log(ERR_PREFIX + 'NODE_OLD:' + process.versions.node);\n" +
                "  process.exit(1);\n" +
                "}\n" +
                "try {\n" +
                "  if (process.platform === 'win32') {\n" +
                "    const user = process.env.USERNAME || '';\n" +
                "    const domain = process.env.USERDOMAIN || '';\n" +
                "    const principal = domain && user ? (domain + '\\\\' + user) : user;\n" +
                "    if (principal) {\n" +
                "      lockAcl(dir, [principal + ':(OI)(CI)(F)']);\n" +
                "      if (fs.existsSync(configPath)) {\n" +
                "        lockAcl(configPath, [principal + ':(F)']);\n" +
                "      }\n" +
                "    }\n" +
                "  } else {\n" +
                "    fs.chmodSync(dir, 0o700);\n" +
                "    if (fs.existsSync(configPath)) {\n" +
                "      fs.chmodSync(configPath, 0o600);\n" +
                "    }\n" +
                "  }\n" +
                "} catch {}\n" +
                "if (process.argv.includes('--init-only')) {\n" +
                "  console.log(READY_PREFIX + JSON.stringify({ modelCount: 0, initOnly: true }));\n" +
                "  process.exit(0);\n" +
                "}\n" +
                "function checkHealth() {\n" +
                "  return new Promise((resolve) => {\n" +
                "    const tok = readAuthToken();\n" +
                "    if (!tok) return resolve(null);\n" +
                "    const req = http.get({ host: '127.0.0.1', port: PORT, path: '/health', timeout: 1200, headers: { 'X-Agy-Byok-Token': tok } }, (res) => {\n" +
                "      const chunks = [];\n" +
                "      res.on('data', (c) => chunks.push(c));\n" +
                "      res.on('end', () => {\n" +
                "        if (res.statusCode !== 200) return resolve(null);\n" +
                "        try { resolve(JSON.parse(Buffer.concat(chunks).toString('utf8'))); } catch { resolve(null); }\n" +
                "      });\n" +
                "    });\n" +
                "    req.on('error', () => resolve(null));\n" +
                "    req.on('timeout', () => { req.destroy(); resolve(null); });\n" +
                "  });\n" +
                "}\n" +
                "async function main() {\n" +
                "  const cfgRaw = fs.existsSync(configPath) ? fs.readFileSync(configPath) : Buffer.alloc(0);\n" +
                "  const expectedHash = crypto.createHash('sha256').update(cfgRaw).digest('hex');\n" +
                "  const existing = await checkHealth();\n" +
                "  if (existing && existing.ok === true && existing.service === 'agy-remote-byok-proxy') {\n" +
                "    if (path.resolve(String(existing.configPath || '')) === path.resolve(configPath) && existing.configHash === expectedHash) {\n" +
                "      console.log(READY_PREFIX + JSON.stringify({ modelCount: existing.modelCount || 0, reused: true, cloudCodeUrl: authenticatedCloudCodeUrl(readAuthToken()) }));\n" +
                "      return;\n" +
                "    }\n" +
                "    if (Number.isInteger(existing.pid) && existing.pid > 0) {\n" +
                "      // `existing` comes from an unauthenticated loopback HTTP response; only trust the\n" +
                "      // pid when it matches the one this launcher wrote to proxy.pid.\n" +
                "      let pidFromFile = 0;\n" +
                "      try {\n" +
                "        const rawPid = String(fs.readFileSync(pidPath, 'utf8')).trim();\n" +
                "        if (/^\\d+\$/.test(rawPid)) pidFromFile = Number.parseInt(rawPid, 10);\n" +
                "      } catch { pidFromFile = 0; }\n" +
                "      const safePid = Number.isInteger(pidFromFile) && pidFromFile > 0 && pidFromFile === existing.pid && existing.pid !== process.pid;\n" +
                "      if (safePid) {\n" +
                "        try { process.kill(existing.pid, 'SIGTERM'); } catch {}\n" +
                "        for (let i = 0; i < 15; i++) {\n" +
                "          await new Promise((r) => setTimeout(r, 150));\n" +
                "          if (!(await checkHealth())) break;\n" +
                "        }\n" +
                "      }\n" +
                "    }\n" +
                "    if (await checkHealth()) {\n" +
                "      console.log(ERR_PREFIX + 'PORT_IN_USE:' + PORT);\n" +
                "      process.exit(1);\n" +
                "    }\n" +
                "  } else if (existing) {\n" +
                "    console.log(ERR_PREFIX + 'PORT_IN_USE:' + PORT);\n" +
                "    process.exit(1);\n" +
                "  }\n" +
                "  const authToken = crypto.randomBytes(32).toString('hex');\n" +
                "  writeAuthToken(authToken);\n" +
                "  const child = spawn(process.execPath, [proxyPath, '--port', String(PORT), '--host', '127.0.0.1', '--config', configPath, '--pid-file', pidPath], {\n" +
                "    detached: true,\n" +
                "    stdio: 'ignore',\n" +
                "    windowsHide: true,\n" +
                "    env: Object.assign({}, process.env, { AGY_BYOK_TOKEN: authToken }),\n" +
                "  });\n" +
                "  child.unref();\n" +
                "  const deadline = Date.now() + 8000;\n" +
                "  while (Date.now() < deadline) {\n" +
                "    await new Promise((r) => setTimeout(r, 150));\n" +
                "    const h = await checkHealth();\n" +
                "    if (h && h.ok === true && h.service === 'agy-remote-byok-proxy' && path.resolve(String(h.configPath || '')) === path.resolve(configPath) && h.configHash === expectedHash) {\n" +
                "      console.log(READY_PREFIX + JSON.stringify({ modelCount: h.modelCount || 0, reused: false, cloudCodeUrl: authenticatedCloudCodeUrl(authToken) }));\n" +
                "      return;\n" +
                "    }\n" +
                "  }\n" +
                "  console.log(ERR_PREFIX + 'START_TIMEOUT:' + PORT);\n" +
                "  process.exit(1);\n" +
                "}\n" +
                "main().catch((e) => {\n" +
                "  console.log(ERR_PREFIX + 'LAUNCHER_ERR:' + String(e && e.message ? e.message : e));\n" +
                "  process.exit(1);\n" +
                "});\n"
        }

        /**
         * Builds the cross-OS directory-hardening pre-flight command run BEFORE `config.json`
         * is pushed via `WriteFile`, locking `agy-remote-byok` (`0700` / NTFS
         * user-only inherited DACL) and verifying Node >= 18 upfront.
         */
        @JvmStatic
        internal fun buildTerminalInitCommand(
            dirFsPath: String?,
            launcherFsPath: String?,
            windows: Boolean,
            runNonce: String?,
        ): String {
            val safeNonce = runNonce ?: "0000"
            if (windows) {
                return "cmd /c icacls \"" + dirFsPath + "\" /inheritance:r /grant:r \"%USERNAME%:(OI)(CI)(F)\"\r\n" +
                    "node \"" + launcherFsPath + "\" --init-only --nonce " + safeNonce + "\r\n" +
                    "cmd /c echo __AGY_BYOK_^END_" + safeNonce + "\r\n"
            }
            return "sh -c 'chmod 700 \"\$1\" 2>/dev/null; PATH=\"\$PATH:/opt/homebrew/bin:/usr/local/bin\"; " +
                "if command -v node >/dev/null 2>&1; then node \"\$2\" --init-only --nonce " + safeNonce + "; " +
                "else printf \"%s%s\\n\" \"__AGY_BYOK_\" \"ERR__:" + safeNonce + ":NODE_MISSING\"; fi' " +
                "_ " + quotePosixSingle(dirFsPath) + " " + quotePosixSingle(launcherFsPath) + "\n"
        }

        /**
         * Builds the cross-OS single-line command sent via `SendTerminalInput`.
         * Splits sentinel tokens in the command text so PTY echo never triggers false-positive matches.
         */
        @JvmStatic
        internal fun buildTerminalLaunchCommand(
            configFsPath: String?,
            launcherFsPath: String?,
            windows: Boolean,
            runNonce: String?,
        ): String {
            val safeNonce = runNonce ?: "0000"
            if (windows) {
                // Works identically in cmd.exe, Windows PowerShell 5.1, and pwsh 7.
                // cmd /c echo __AGY_BYOK_^END_<nonce> strips '^' only when executed so ConPTY
                // 80-col line wrapping of the echoed input can NEVER trigger winEnd prematurely.
                // cmd /c is required for %USERNAME% expansion; the principal:perms spec is quoted as a
                // single argument so usernames containing spaces still parse.
                return "cmd /c icacls \"" + configFsPath + "\" /inheritance:r /grant:r \"%USERNAME%:F\"\r\n" +
                    "node \"" + launcherFsPath + "\"\r\n" +
                    "cmd /c echo __AGY_BYOK_^END_" + safeNonce + "\r\n"
            }
            return "sh -c 'chmod 600 \"\$1\" 2>/dev/null; PATH=\"\$PATH:/opt/homebrew/bin:/usr/local/bin\"; " +
                "if command -v node >/dev/null 2>&1; then node \"\$2\"; " +
                "else printf \"%s%s\\n\" \"__AGY_BYOK_\" \"ERR__:" + safeNonce + ":NODE_MISSING\"; fi' " +
                "_ " + quotePosixSingle(configFsPath) + " " + quotePosixSingle(launcherFsPath) + "\n"
        }

        /** POSIX single-quoting prevents all shell/histexpand (`!`, `$`, backticks, `\`) interpretation. */
        private fun quotePosixSingle(s: String?): String {
            if (s == null) return "''"
            return "'" + s.replace("'", "'\"'\"'") + "'"
        }

        /** Parses terminal output for our nonce-scoped READY / ERR sentinels (immune to PTY echo). */
        @JvmStatic
        internal fun parseTerminalLaunchOutcome(output: String?, runNonce: String?): TerminalLaunchOutcome? {
            if (output.isNullOrEmpty() || runNonce.isNullOrEmpty()) {
                return null
            }
            val clean = stripAnsiSequences(output)
            val readyMarker = "__AGY_BYOK_READY__:$runNonce:"
            val readyIdx = clean.indexOf(readyMarker)
            if (readyIdx >= 0) {
                val after = clean.substring(readyIdx + readyMarker.length)
                val nl = findLineEnd(after)
                val jsonPart = (if (nl >= 0) after.substring(0, nl) else after).trim()
                // Wait for newline or closing brace so chunked JSON is complete
                if (nl >= 0 || jsonPart.endsWith("}")) {
                    var modelCount = 0
                    var cloudCodeUrl = ""
                    try {
                        val obj = JSONObject(jsonPart)
                        modelCount = obj.optInt("modelCount", 0)
                        cloudCodeUrl = obj.optString("cloudCodeUrl", "")
                    } catch (_: Throwable) {
                    }
                    return TerminalLaunchOutcome(true, false, "READY", "", modelCount, false, cloudCodeUrl)
                }
                return null
            }

            val errMarker = "__AGY_BYOK_ERR__:$runNonce:"
            val errIdx = clean.indexOf(errMarker)
            if (errIdx >= 0) {
                val after = clean.substring(errIdx + errMarker.length)
                val nl = findLineEnd(after)
                if (nl < 0) {
                    return null
                }
                val line = after.substring(0, nl).trim()
                val colon = line.indexOf(':')
                val code = if (colon >= 0) line.substring(0, colon) else line
                val detail = if (colon >= 0) line.substring(colon + 1) else ""
                return TerminalLaunchOutcome(false, true, code, detail, 0)
            }

            // Windows fallback sentinel: standalone line "__AGY_BYOK_END_<nonce>" (not preceded by "echo ")
            val winEnd = "__AGY_BYOK_END_$runNonce"
            val lines = clean.split(Regex("\\r?\\n"))
            for (rawLine in lines) {
                val trimmed = rawLine.trim()
                if (winEnd == trimmed) {
                    val lower = clean.lowercase(Locale.US)
                    if (lower.contains("not recognized") || lower.contains("commandnotfound")) {
                        return TerminalLaunchOutcome(false, true, "NODE_MISSING", "", 0)
                    }
                    return TerminalLaunchOutcome(
                        false,
                        true,
                        "LAUNCHER_EXITED",
                        "Desktop launcher exited without reporting proxy readiness.",
                        0,
                    )
                }
            }
            return null
        }

        private fun formatTerminalLaunchError(o: TerminalLaunchOutcome?): String {
            if (o == null) {
                return "Failed to start Desktop loopback proxy."
            }
            if ("NODE_MISSING" == o.code) {
                return "Node.js (>= 18) is not installed on Desktop. Install Node.js 18+ or switch to Direct LAN / Tailscale mode."
            }
            if ("NODE_OLD" == o.code) {
                return "Desktop Node.js v${o.detail} is too old (Node.js >= 18 required). Upgrade Node.js or switch to Direct LAN / Tailscale mode."
            }
            if ("PORT_IN_USE" == o.code) {
                return "Desktop port 127.0.0.1:$DESKTOP_LOOPBACK_PORT is already in use by another process. Stop it or switch to Direct LAN mode."
            }
            if (o.detail.isNotEmpty()) {
                return o.detail
            }
            return "Failed to start Desktop loopback proxy (${o.code})."
        }

        private fun findLineEnd(s: String): Int {
            val r = s.indexOf('\r')
            val n = s.indexOf('\n')
            if (r < 0) return n
            if (n < 0) return r
            return minOf(r, n)
        }

        private fun stripAnsiSequences(s: String?): String {
            if (s == null || s.indexOf('\u001b') < 0) {
                return s ?: ""
            }
            val noOsc = ANSI_OSC_RE.matcher(s).replaceAll("")
            return ANSI_CSI_RE.matcher(noOsc).replaceAll("")
        }

        /** Encodes a JSON payload into a 5-byte ConnectRPC server-streaming request frame. */
        @JvmStatic
        internal fun encodeConnectJsonFrame(jsonBytes: ByteArray?): ByteArray {
            val payload = jsonBytes ?: ByteArray(0)
            val len = payload.size
            val framed = ByteArray(5 + len)
            framed[0] = 0x00
            framed[1] = ((len ushr 24) and 0xFF).toByte()
            framed[2] = ((len ushr 16) and 0xFF).toByte()
            framed[3] = ((len ushr 8) and 0xFF).toByte()
            framed[4] = (len and 0xFF).toByte()
            System.arraycopy(payload, 0, framed, 5, len)
            return framed
        }

        /** Inspects relay stream chunk headers for embedded non-2xx upstream HTTP errors. */
        @JvmStatic
        internal fun parseStreamHeaderErrorOutcome(
            headers: Map<String, String>?,
            payload: ByteArray?,
        ): TerminalLaunchOutcome? {
            val upstreamErrStatus = RelayCodec.extractUpstreamErrorStatus(headers) ?: return null
            val statusCode = upstreamErrStatus.toIntOrNull() ?: 500
            var canonical = RelayCodec.mapHttpStatusToCanonical(statusCode)
            var msg = "HTTP $statusCode"
            if (payload != null && payload.isNotEmpty()) {
                val raw = String(payload, StandardCharsets.UTF_8).trim()
                if (raw.isNotEmpty()) {
                    try {
                        val obj = JSONObject(raw)
                        val c = obj.optString("code", "")
                        val cc = RelayCodec.mapConnectCodeToCanonical(c)
                        if (cc > 0) {
                            canonical = cc
                        }
                        val m = obj.optString("message", "").trim()
                        if (m.isNotEmpty()) {
                            msg = m
                        }
                    } catch (_: Throwable) {
                        msg = if (raw.length > 200) raw.substring(0, 200) else raw
                    }
                }
            }
            val blocked = isBoqBlockedResult(RemoteRelayClient.UnaryResult.error(statusCode, canonical, msg))
            return TerminalLaunchOutcome(
                false,
                true,
                "STREAM_ERROR",
                "Terminal output stream error ($statusCode): ${redactDiagnosticMessage(msg, "")}",
                0,
                blocked,
            )
        }

        /** Inspects a ConnectRPC `EndStreamResponse` (`flags & 0x02`) JSON frame for errors. */
        @JvmStatic
        internal fun parseEndStreamErrorOutcome(endStreamJson: String?): TerminalLaunchOutcome? {
            if (endStreamJson == null || endStreamJson.trim().isEmpty()) {
                return null
            }
            return try {
                val obj = JSONObject(endStreamJson)
                val err = obj.optJSONObject("error") ?: return null
                val codeStr = err.optString("code", "").trim()
                val msg = err.optString("message", "").trim()
                val canonical = RelayCodec.mapConnectCodeToCanonical(codeStr)
                val httpStatus = when (canonical) {
                    7 -> 403
                    5 -> 404
                    12 -> 501
                    16 -> 401
                    14 -> 503
                    else -> 500
                }
                val detailText = msg.ifEmpty { codeStr.ifEmpty { "Stream error" } }
                val blocked = isBoqBlockedResult(
                    RemoteRelayClient.UnaryResult.error(httpStatus, canonical, detailText),
                )
                TerminalLaunchOutcome(
                    false,
                    true,
                    "STREAM_ERROR",
                    "Terminal output stream error: ${redactDiagnosticMessage(detailText, "")}",
                    0,
                    blocked,
                )
            } catch (_: Throwable) {
                null
            }
        }

        @JvmStatic
        internal fun extractTerminalOutputText(frameJson: String?): String {
            if (frameJson == null || frameJson.trim().isEmpty()) {
                return ""
            }
            return try {
                val obj = JSONObject(frameJson)
                val b64 = obj.optString("output", "")
                if (b64.isEmpty()) {
                    return ""
                }
                val decoded = RelayCodec.base64Decode(b64)
                if (decoded.isNotEmpty()) String(decoded, StandardCharsets.UTF_8) else ""
            } catch (_: Throwable) {
                ""
            }
        }

        @JvmStatic
        internal fun parseStandaloneDir(payload: ByteArray?): String {
            if (payload == null || payload.isEmpty()) {
                return ""
            }
            return try {
                val obj = JSONObject(String(payload, StandardCharsets.UTF_8))
                var dir = obj.optString("standaloneDir", "").trim()
                if (dir.isEmpty()) {
                    dir = obj.optString("standalone_dir", "").trim()
                }
                dir
            } catch (_: Throwable) {
                ""
            }
        }

        @JvmStatic
        internal fun parseTerminalId(payload: ByteArray?): String {
            if (payload == null || payload.isEmpty()) {
                return ""
            }
            return try {
                val obj = JSONObject(String(payload, StandardCharsets.UTF_8))
                val term = obj.optJSONObject("terminal")
                if (term != null) {
                    var tid = term.optString("terminalId", "").trim()
                    if (tid.isEmpty()) {
                        tid = term.optString("terminal_id", "").trim()
                    }
                    if (tid.isNotEmpty()) {
                        return tid
                    }
                }
                var top = obj.optString("terminalId", "").trim()
                if (top.isEmpty()) {
                    top = obj.optString("terminal_id", "").trim()
                }
                top
            } catch (_: Throwable) {
                ""
            }
        }

        /**
         * Identifies whether a failed `SetCloudCodeURL` (or relay) RPC was rejected by Google's
         * Boq Remote Control Relay (`403`/`404`/`501`/`PERMISSION_DENIED`/`UNIMPLEMENTED`)
         * rather than Desktop's enterprise gateway or transient offline error.
         */
        @JvmStatic
        internal fun isBoqBlockedResult(res: RemoteRelayClient.UnaryResult?): Boolean {
            if (res == null || res.ok) {
                return false
            }
            val errLower = res.errorText?.lowercase(Locale.US) ?: ""
            if (errLower.contains("enterprise gateway")) {
                return false
            }
            if (res.status == 403 || res.status == 404 || res.status == 501) {
                return true
            }
            if (res.canonicalCode == 7 || res.canonicalCode == 12 || res.canonicalCode == 5) {
                return true
            }
            return errLower.contains("permission_denied")
                || errLower.contains("unimplemented")
                || errLower.contains("method not allowed")
        }

        @JvmStatic
        internal fun redactDiagnosticMessage(raw: String?, activeLanToken: String?): String {
            if (raw.isNullOrEmpty()) {
                return ""
            }
            var out = raw
            if (!activeLanToken.isNullOrEmpty() && out.contains(activeLanToken)) {
                out = out.replace(activeLanToken, "<token>")
            }
            out = BEARER_REDACT_RE.matcher(out).replaceAll("\$1[REDACTED]")
            out = KEY_PREFIX_REDACT_RE.matcher(out).replaceAll("[REDACTED]")
            return out
        }

        private val STATE_BROADCAST_EXECUTOR: ExecutorService = ThreadPoolExecutor(
            2,
            2,
            30L,
            TimeUnit.SECONDS,
            LinkedBlockingQueue(16),
            RelayCodec.namedDaemonFactory("AgyRemoteByokState"),
        ).apply { allowCoreThreadTimeOut(true) }

        private fun isOnAndroidMainThread(): Boolean {
            return try {
                val mainLooper = Looper.getMainLooper()
                mainLooper != null && mainLooper.thread === Thread.currentThread()
            } catch (_: Throwable) {
                false
            }
        }

        private fun buildUnaryJsonHeaders(): Map<String, String> {
            val hdrs = HashMap<String, String>()
            hdrs["content-type"] = "application/json"
            hdrs["connect-protocol-version"] = "1"
            return hdrs
        }

        private fun logInfo(msg: String) {
            try {
                Log.i(TAG, msg)
            } catch (_: Throwable) {
            }
        }

        private fun logWarn(msg: String) {
            try {
                Log.w(TAG, msg)
            } catch (_: Throwable) {
            }
        }
    }
}
