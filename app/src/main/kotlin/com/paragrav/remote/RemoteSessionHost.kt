package com.paragrav.remote

import android.annotation.SuppressLint
import android.annotation.TargetApi
import android.content.ComponentCallbacks2
import android.content.res.ColorStateList
import android.graphics.Bitmap
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.util.Log
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.webkit.DownloadListener
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebStorage
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.TextView
import android.widget.Toast
import com.paragrav.bridge.AndroidBridge
import com.paragrav.oauth.OAuthManager
import com.paragrav.theme.ActivityPainter
import com.paragrav.theme.AmbientThemeConfig
import com.paragrav.theme.ThemeColors
import com.paragrav.theme.AmbientThemePrefs
import com.paragrav.theme.ThemeManager
import com.paragrav.theme.WebViewPainter
import com.paragrav.ui.MainActivity
import com.paragrav.ui.download.FileDownloader
import com.paragrav.ui.lifecycle.BackNavigator
import com.paragrav.ui.touch.TouchHapticsPrefs
import com.paragrav.ui.touch.TouchMotionHelper
import com.paragrav.ui.webview.AgyWebChromeClient
import com.paragrav.ui.webview.AgyWebView
import com.paragrav.ui.webview.PopupWindowHandler
import com.paragrav.ui.webview.WebSettingsFactory
import com.paragrav.util.ViewParams
import org.json.JSONArray
import org.json.JSONObject
import java.util.UUID
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicLong

/**
 * Dual-WebView Native Remote Desktop Workspace Host.
 *
 * Hosts a full-screen isolated WebView running our own bundled assets/web/ UI
 * on http://127.0.0.1:45262 with isRemoteControl=true, multiplexed through
 * [RemoteRelayServer] to the Paragrav Remote Control Relay API.
 *
 * Zero browser toolbar and zero external browser redirects: Desktop projects
 * and conversations appear natively inside the Paragrav app, strictly
 * separated from the local Android WebView workspace.
 */
class RemoteSessionHost(
    private val activity: MainActivity,
    private val themeManager: ThemeManager?,
    private val oauthManager: OAuthManager?,
    androidBridge: AndroidBridge?,
    private val fileChooserCallback: AgyWebChromeClient.FileChooserCallback?,
) {

    private val authClient: RemoteAuthClient
    private val relayClient: RemoteRelayClient
    private val relayServer: RemoteRelayServer
    private val desktopAiConfigClient: RemoteDesktopAiConfigClient
    private val desktopLocalAiClient: RemoteDesktopLocalAiClient
    private val remoteBridgeToken: String
    private val workspaceBridge: RemoteWorkspaceBridge
    private val bgExecutor: ThreadPoolExecutor = ThreadPoolExecutor(
        4,
        8,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(32),
        RelayCodec.namedDaemonFactory("AgyRemoteBg"),
    ).apply { allowCoreThreadTimeOut(true) }

    private var rootLayout: FrameLayout? = null
    private var remoteContainer: FrameLayout? = null
    private var remoteWebView: WebView? = null
    private var loadingOverlay: FrameLayout? = null
    private var loadingCard: LinearLayout? = null
    private var loadingSpinner: ProgressBar? = null
    private var loadingTitleView: TextView? = null
    private var loadingSubtitleView: TextView? = null
    private var loadingRetryButton: TextView? = null
    private var loadingBackButton: TextView? = null
    private val mainHandler = Handler(Looper.getMainLooper())
    private var loadingPollRunnable: Runnable? = null
    private var loadingSlowHintRunnable: Runnable? = null
    private var loadingTimeoutRunnable: Runnable? = null

    @Volatile
    private var awaitingInitialRender: Boolean = false

    @Volatile
    private var loadingOverlayError: Boolean = false

    @Volatile
    private var lastConnectUrlOrUuid: String? = null

    @Volatile
    private var lastConnectName: String? = null

    @Volatile
    private var activeWorkspace: String = "local" // "local" | "desktop"

    @Volatile
    private var connectedUuid: String = ""

    @Volatile
    private var connectedName: String = ""

    @Volatile
    private var connectedMode: String = "" // "direct" | "cloud" | ""

    @Volatile
    private var activeSessionId: String = ""

    @Volatile
    private var destroyed: Boolean = false

    @Volatile
    private var desktopAmbientTheme: AmbientThemeConfig? = null

    private val connectGeneration = AtomicLong(0L)

    init {
        this.authClient = RemoteAuthClient(
            activity,
            object : RemoteAuthClient.CoreEndpointProvider {
                override fun getCorePort(): Int = androidBridge?.getEnginePort() ?: 0
                override fun getCsrfToken(): String = androidBridge?.getCsrfToken() ?: ""
                override fun getHubAuthSecret(): String = androidBridge?.getHubAuthSecret() ?: ""
            },
        )
        this.relayClient = RemoteRelayClient(this.authClient)
        this.relayServer = RemoteRelayServer(activity, this.relayClient)
        this.desktopAiConfigClient = RemoteDesktopAiConfigClient(
            this.relayClient,
            object : RemoteDesktopAiConfigClient.Callback {
                override fun getConnectedDesktopUuid(): String = connectedUuid

                override fun getConnectedDesktopName(): String = connectedName

                override fun onDesktopAiConfigChanged(snapshotJson: String, triggerUserStatusRefresh: Boolean) {
                    dispatchRemoteDesktopAiConfigChanged(snapshotJson, triggerUserStatusRefresh)
                }

                override fun onDesktopAiConfigResult(
                    requestId: String,
                    resultJson: String,
                    triggerUserStatusRefresh: Boolean,
                ) {
                    dispatchRemoteDesktopAiConfigResult(requestId, resultJson, triggerUserStatusRefresh)
                }

                override fun onDesktopAiProfileTestResult(requestId: String, resultJson: String) {
                    dispatchRemoteDesktopAiProfileTestResult(requestId, resultJson)
                }

                override fun onDesktopAmbientThemeDiscovered(ambientThemeJson: String) {
                    applyAuthoritativeDesktopAmbientTheme(ambientThemeJson)
                }
            },
        )
        this.desktopLocalAiClient = RemoteDesktopLocalAiClient(
            this.relayClient,
            this.desktopAiConfigClient,
            object : RemoteDesktopLocalAiClient.Callback {
                override fun getConnectedDesktopUuid(): String = connectedUuid

                override fun onDesktopLocalAiStateChanged(stateJson: String) {
                    dispatchRemoteDesktopLocalAiStateChanged(stateJson)
                }

                override fun onDesktopLocalAiResult(requestId: String, resultJson: String) {
                    dispatchRemoteDesktopLocalAiResult(requestId, resultJson)
                }

                override fun onDesktopAmbientThemeSynced(ambientThemeJson: String) {
                    applyAuthoritativeDesktopAmbientTheme(ambientThemeJson)
                }

                override fun onDesktopLocalAiByokSynced() {
                    val curUuid = connectedUuid
                    if (curUuid.isNotEmpty()) {
                        desktopAiConfigClient.preloadForDesktop(curUuid)
                    }
                    triggerRemoteUserStatusRefresh()
                }
            },
        )
        this.remoteBridgeToken = RelayCodec.randomHex(24)
        this.workspaceBridge = RemoteWorkspaceBridge(activity, this, this.remoteBridgeToken)
    }

    fun attachTo(root: FrameLayout?) {
        if (remoteContainer != null || root == null) {
            return
        }
        this.rootLayout = root
        val container = FrameLayout(activity).apply {
            visibility = View.GONE
            isClickable = true
            isFocusable = true
            val effectiveAmbient = desktopAmbientTheme ?: AmbientThemePrefs.load(activity)
            if (effectiveAmbient.enabled) {
                setBackgroundColor(effectiveAmbient.surfaceColor())
            } else if (themeManager != null) {
                setBackgroundColor(themeManager.getBackgroundColor())
            }
        }
        remoteContainer = container
        root.addView(container, ViewParams.full())
    }

    fun isShowing(): Boolean =
        "desktop" == activeWorkspace && remoteContainer?.visibility == View.VISIBLE

    fun isDesktopConnected(): Boolean = connectedUuid.isNotEmpty()

    /** Returns the bound loopback port while the RemoteRelayServer is running, else -1. */
    fun getActiveRelayPort(): Int =
        if (relayServer.isRunning()) relayServer.getPort() else -1

    /** Returns the Remote Desktop WebView when currently visible, else null. */
    fun getActiveWebView(): WebView? = if (isShowing()) remoteWebView else null

    fun getWorkspaceStateJson(): String {
        return try {
            val obj = JSONObject()
            obj.put("ok", true)
            obj.put("activeWorkspace", activeWorkspace)
            obj.put("connected", connectedUuid.isNotEmpty())
            obj.put("uuid", connectedUuid)
            obj.put("name", connectedName)
            obj.put("mode", connectedMode)
            obj.put("sessionId", activeSessionId)
            obj.toString()
        } catch (_: Exception) {
            "{\"ok\":true,\"activeWorkspace\":\"local\",\"connected\":false,\"uuid\":\"\",\"name\":\"\",\"mode\":\"\"}"
        }
    }

    /**
     * Fetches discovered Desktop instances asynchronously and delivers the JSON
     * payload to `window.__onAgRemoteInstancesResult(requestId, data)` on
     * the requesting WebView.
     *
     * Supports BYOK-only / Without Account mode seamlessly by probing saved Direct / LAN / Tunnel
     * Desktops directly without Google OAuth, and merging Cloud Relay Desktops whenever a Google
     * account session is signed in.
     */
    fun fetchInstancesAsync(requestId: String?, fromRemoteWebView: Boolean) {
        try {
            bgExecutor.submit {
                val res = buildMergedInstancesResponse()
                val reqId = requestId ?: ""
                activity.runOnUiThread {
                    if (destroyed || activity.isFinishing || activity.isDestroyed) return@runOnUiThread
                    val target = if (fromRemoteWebView) remoteWebView else activity.getWebView()
                    if (target == null) return@runOnUiThread
                    try {
                        val safeReqId = AndroidBridge.escapeJsonForEvaluateJavascript(JSONObject.quote(reqId))
                        val safeRes = AndroidBridge.escapeJsonForEvaluateJavascript(res.toString())
                        val js = "window.__onAgRemoteInstancesResult&&window.__onAgRemoteInstancesResult(" +
                            "$safeReqId,$safeRes);"
                        target.evaluateJavascript(js, null)
                    } catch (_: Throwable) {
                    }
                }
            }
        } catch (_: RejectedExecutionException) {
        }
    }

    private fun buildMergedInstancesResponse(): JSONObject {
        val savedDirect = RemoteDesktopManager.getSavedDirectTargets(activity)
        val directItems = if (savedDirect.isNotEmpty()) {
            DirectRemoteClient.probeAll(savedDirect)
        } else {
            emptyList()
        }

        val hasCloudAuth = authClient.hasLocalAuthSession()
        if (!hasCloudAuth) {
            val arr = JSONArray()
            for (item in directItems) arr.put(item)
            return JSONObject().apply {
                put("ok", true)
                put("byokOnly", true)
                put("cloudAuthRequired", true)
                put("instances", arr)
            }
        }

        val cloudRes = relayClient.listInstances()
        val merged = JSONArray()
        val seen = HashSet<String>()
        for (item in directItems) {
            val u = item.optString("uuid", "")
            if (u.isNotEmpty() && seen.add(u)) {
                merged.put(item)
            }
        }
        val cloudArr = cloudRes.optJSONArray("instances")
        if (cloudArr != null) {
            for (i in 0 until cloudArr.length()) {
                val item = cloudArr.optJSONObject(i) ?: continue
                val u = item.optString("uuid", "")
                if (u.isNotEmpty() && seen.add(u)) {
                    if (!item.has("mode")) {
                        item.put("mode", "cloud")
                    }
                    merged.put(item)
                }
            }
        }

        val cloudOk = cloudRes.optBoolean("ok", false)
        val cloudAuthReq = cloudRes.optBoolean("authRequired", false)
        return JSONObject().apply {
            put("ok", cloudOk || directItems.isNotEmpty() || cloudAuthReq)
            put("byokOnly", cloudAuthReq)
            put("cloudAuthRequired", cloudAuthReq)
            if (!cloudOk && !cloudAuthReq) {
                val err = cloudRes.optString("error", "")
                if (err.isNotEmpty()) {
                    put("error", err)
                    put("cloudError", err)
                }
            }
            put("instances", merged)
        }
    }

    /**
     * Connects to (or instantaneously switches to) a Desktop Paragrav (or upstream Antigravity) instance
     * directly inside the native app workspace after verifying it is online.
     * Supports both account-free Direct / LAN / Tunnel pairing (BYOK-only) and Cloud Relay WebRTC/HTTP.
     */
    fun connectDesktop(uuidOrUrl: String?, name: String?) {
        val uuid = RemoteDesktopManager.extractInstanceId(uuidOrUrl)
        if (uuid.isEmpty()) {
            broadcastConnectResult(false, "", "", true, false, "Invalid Desktop Remote Control ID or Direct Pairing Link.")
            return
        }
        val incomingDirect = RemoteDesktopManager.parseDirectRemoteUrl(uuidOrUrl)
        val fallbackName = if (!name.isNullOrBlank()) {
            name.trim()
        } else if (incomingDirect != null) {
            incomingDirect.defaultName
        } else {
            val shortId = if (uuid.length > 8) uuid.substring(0, 8) else uuid
            "Desktop ($shortId)"
        }

        if (destroyed || activity.isFinishing || activity.isDestroyed) {
            return
        }
        val gen = connectGeneration.incrementAndGet()

        // Instant 0ms switch when already connected to the exact same Desktop PC & credentials
        val activeDirect = relayServer.getActiveDirectTarget()
        val sameDirectCreds = incomingDirect == null || (
            connectedMode == "direct" &&
                activeDirect != null &&
                activeDirect.origin == incomingDirect.origin &&
                activeDirect.token == incomingDirect.token
            )
        if (uuid == connectedUuid && remoteWebView != null && relayServer.isRunning() && sameDirectCreds) {
            activity.runOnUiThread {
                if (destroyed || connectGeneration.get() != gen || activity.isFinishing || activity.isDestroyed) {
                    return@runOnUiThread
                }
                connectedName = fallbackName
                hideLoadingOverlayImmediate()
                showDesktopWebView()
                broadcastWorkspaceState()
                if (connectedMode != "direct") {
                    desktopAiConfigClient.preloadForDesktop(uuid)
                    desktopLocalAiClient.preloadForDesktop(uuid)
                }
                broadcastConnectResult(true, uuid, connectedName, false, false, "")
            }
            return
        }

        lastConnectUrlOrUuid = uuidOrUrl
        lastConnectName = fallbackName
        showLoadingOverlay(
            targetName = fallbackName,
            subtitle = "Checking connection...",
            isError = false,
            revealContainer = true,
            gen = gen,
        )

        // Pre-flight online check + start loopback relay server on background thread
        try {
            bgExecutor.submit {
                try {
                    if (destroyed || connectGeneration.get() != gen) {
                        return@submit
                    }

                    // 1. Account-free Direct / LAN / Tunnel Desktop connection path (works in BYOK-only mode!)
                    val directTarget = RemoteDesktopManager.resolveDirectTarget(activity, uuidOrUrl)
                    if (directTarget != null) {
                        connectDirectDesktopBg(gen, directTarget, fallbackName)
                        return@submit
                    }
                    if (RemoteDesktopManager.isDirectInstanceId(uuid)) {
                        broadcastConnectResult(
                            false,
                            uuid,
                            fallbackName,
                            true,
                            false,
                            "Direct pairing token not found. Re-scan the Direct / LAN QR code on Desktop.",
                            gen,
                        )
                        return@submit
                    }

                    // 2. Google Cloud Relay connection path (requires signed-in Google account)
                    if (!authClient.hasLocalAuthSession()) {
                        broadcastConnectResult(
                            false,
                            uuid,
                            fallbackName,
                            false,
                            true,
                            "Google account sign-in is required for Cloud Relay desktops. To connect without an account (BYOK-only), scan or paste a Direct / LAN Pairing Link from Desktop -> Settings -> Remote.",
                            gen,
                        )
                        return@submit
                    }

                    val probe = relayClient.checkInstanceReachable(uuid)
                    if (destroyed || connectGeneration.get() != gen) {
                        return@submit
                    }
                    if (!probe.reachable) {
                        Log.w(TAG, "Refusing connect to unreachable/offline desktop $uuid: ${probe.error}")
                        broadcastConnectResult(
                            false,
                            uuid,
                            probe.resolvedName.ifEmpty { fallbackName },
                            probe.offline,
                            probe.authRequired,
                            probe.error,
                            gen,
                        )
                        return@submit
                    }

                    val displayName = probe.resolvedName.ifEmpty { fallbackName }
                    RemoteDesktopManager.saveOrTouchDesktop(
                        activity,
                        uuid,
                        displayName,
                        if (uuidOrUrl != null && uuidOrUrl.startsWith("http")) uuidOrUrl else null,
                    )
                    RemoteDesktopManager.setLastRemoteUuid(activity, uuid)

                    if (destroyed || connectGeneration.get() != gen) {
                        return@submit
                    }
                    val prevUuid = connectedUuid
                    val switchingDifferentPc = (prevUuid.isNotEmpty() && prevUuid != uuid) ||
                        (connectedMode.isNotEmpty() && connectedMode != "cloud")
                    if (switchingDifferentPc) {
                        desktopAiConfigClient.clearSession()
                        desktopLocalAiClient.clearSession()
                        desktopAmbientTheme = null
                        relayServer.clearDesktopAmbientTheme()
                    }
                    if (destroyed || connectGeneration.get() != gen) {
                        return@submit
                    }
                    relayServer.cancelAllActiveStreams()
                    val port = relayServer.start()
                    if (destroyed || connectGeneration.get() != gen) {
                        if (destroyed) {
                            relayServer.stop()
                        }
                        return@submit
                    }
                    val origin = "http://127.0.0.1:$port"
                    val sessionId = "agy-rc-${UUID.randomUUID()}"

                    relayServer.setActiveTarget(uuid, displayName, sessionId, remoteBridgeToken, themeManager)

                    activity.runOnUiThread {
                        if (destroyed || connectGeneration.get() != gen || activity.isFinishing || activity.isDestroyed) {
                            return@runOnUiThread
                        }
                        val container = remoteContainer ?: return@runOnUiThread
                        if (switchingDifferentPc) {
                            // Clear remote origin storage so Desktop A's drafts/state never bleed into Desktop B.
                            try {
                                WebStorage.getInstance().deleteOrigin(origin)
                            } catch (_: Throwable) {
                            }
                            destroyRemoteWebViewOnly()
                        }

                        connectedUuid = uuid
                        connectedName = displayName
                        connectedMode = "cloud"
                        activeSessionId = sessionId

                        var wv = remoteWebView
                        if (wv == null) {
                            wv = createNativeRemoteWebView(port)
                            remoteWebView = wv
                            replaceRemoteWebViewInContainer(container, wv)
                            TouchMotionHelper.registerEdgeToEdgeWebView(rootLayout, wv)
                        }
                        applyRemoteWebViewSurface(wv)

                        awaitingInitialRender = true
                        showLoadingOverlay(
                            targetName = displayName,
                            subtitle = "Loading remote workspace...",
                            isError = false,
                            revealContainer = false,
                            gen = gen,
                        )
                        showDesktopWebView()
                        scheduleSlowTunnelHintAndCap(displayName, gen)
                        val hostTheme = resolveHostThemeParam()
                        val url = "$origin/?boot=${Uri.encode(relayServer.getBootToken())}" +
                            "&hostTheme=$hostTheme&target=${Uri.encode(uuid)}"
                        wv.loadUrl(url)
                        broadcastWorkspaceState()
                        broadcastConnectResult(true, uuid, displayName, false, false, "", gen)
                        desktopAiConfigClient.preloadForDesktop(uuid)
                        desktopLocalAiClient.preloadForDesktop(uuid)
                    }
                } catch (t: Throwable) {
                    Log.e(TAG, "Failed to start native Remote Desktop session", t)
                    broadcastConnectResult(
                        false,
                        uuid,
                        fallbackName,
                        true,
                        false,
                        "Failed to connect to Desktop: ${t.message}",
                        gen,
                    )
                }
            }
        } catch (_: RejectedExecutionException) {
            broadcastConnectResult(false, uuid, fallbackName, true, false, "Remote session is closed.", gen)
        }
    }

    private fun connectDirectDesktopBg(
        gen: Long,
        directTarget: RemoteDesktopManager.DirectRemoteTarget,
        fallbackName: String,
    ) {
        val probe = DirectRemoteClient.probe(directTarget)
        if (destroyed || connectGeneration.get() != gen) {
            return
        }
        if (!probe.online) {
            Log.w(TAG, "Direct Desktop ${directTarget.id} unreachable: ${probe.error}")
            broadcastConnectResult(
                false,
                directTarget.id,
                probe.name.ifEmpty { fallbackName },
                true,
                false,
                probe.error,
                gen,
            )
            return
        }

        val displayName = probe.name.ifEmpty { fallbackName }
        // Persist token privately in SharedPreferences while storing only redacted origin in desktops_json
        RemoteDesktopManager.saveOrTouchDesktop(
            activity,
            directTarget.id,
            displayName,
            "${directTarget.origin}/?remote_token=${directTarget.token}",
        )
        RemoteDesktopManager.setLastRemoteUuid(activity, directTarget.id)

        if (destroyed || connectGeneration.get() != gen) {
            return
        }
        val prevUuid = connectedUuid
        val switchingDifferentPc = (prevUuid.isNotEmpty() && prevUuid != directTarget.id) ||
            (connectedMode.isNotEmpty() && connectedMode != "direct")
        desktopAiConfigClient.clearSession()
        desktopLocalAiClient.clearSession()
        desktopAmbientTheme = null
        relayServer.clearDesktopAmbientTheme()

        relayServer.cancelAllActiveStreams()
        val port = relayServer.start()
        if (destroyed || connectGeneration.get() != gen) {
            if (destroyed) {
                relayServer.stop()
            }
            return
        }
        val origin = "http://127.0.0.1:$port"
        val sessionId = "agy-direct-${UUID.randomUUID()}"

        relayServer.setActiveDirectTarget(directTarget, displayName, sessionId, remoteBridgeToken, themeManager)

        activity.runOnUiThread {
            if (destroyed || connectGeneration.get() != gen || activity.isFinishing || activity.isDestroyed) {
                return@runOnUiThread
            }
            val container = remoteContainer ?: return@runOnUiThread
            if (switchingDifferentPc) {
                try {
                    WebStorage.getInstance().deleteOrigin(origin)
                } catch (_: Throwable) {
                }
                destroyRemoteWebViewOnly()
            }

            connectedUuid = directTarget.id
            connectedName = displayName
            connectedMode = "direct"
            activeSessionId = sessionId

            var wv = remoteWebView
            if (wv == null) {
                wv = createNativeRemoteWebView(port)
                remoteWebView = wv
                replaceRemoteWebViewInContainer(container, wv)
                TouchMotionHelper.registerEdgeToEdgeWebView(rootLayout, wv)
            }
            applyRemoteWebViewSurface(wv)

            awaitingInitialRender = true
            showLoadingOverlay(
                targetName = displayName,
                subtitle = "Loading remote workspace...",
                isError = false,
                revealContainer = false,
                gen = gen,
            )
            showDesktopWebView()
            scheduleSlowTunnelHintAndCap(displayName, gen)
            val hostTheme = resolveHostThemeParam()
            val url = "$origin/?boot=${Uri.encode(relayServer.getBootToken())}" +
                "&hostTheme=$hostTheme&target=${Uri.encode(directTarget.id)}"
            wv.loadUrl(url)
            broadcastWorkspaceState()
            broadcastConnectResult(true, directTarget.id, displayName, false, false, "", gen)
        }
    }

    private fun broadcastConnectResult(
        ok: Boolean,
        uuid: String?,
        name: String?,
        offline: Boolean,
        authRequired: Boolean,
        error: String?,
        gen: Long = connectGeneration.get(),
    ) {
        activity.runOnUiThread {
            if (destroyed || activity.isFinishing || activity.isDestroyed) return@runOnUiThread
            if (!ok && connectGeneration.get() == gen && !awaitingInitialRender) {
                hideLoadingOverlayImmediate()
                if (activeWorkspace != "desktop") {
                    remoteContainer?.visibility = View.GONE
                    activity.getWebView()?.let { localWv ->
                        localWv.visibility = View.VISIBLE
                        localWv.onResume()
                    }
                    activity.onRemoteDesktopVisibilityChanged(false)
                    activity.applyNativeThemeColorsOnUiThread()
                }
            }
            try {
                val ev = JSONObject()
                ev.put("ok", ok)
                ev.put("uuid", uuid ?: "")
                ev.put("name", name ?: "")
                ev.put("offline", offline)
                ev.put("authRequired", authRequired)
                ev.put("error", error ?: "")
                val safeEv = AndroidBridge.escapeJsonForEvaluateJavascript(ev.toString())
                val js = "window.__onAgRemoteConnectResult&&window.__onAgRemoteConnectResult($safeEv);"
                activity.getWebView()?.evaluateJavascript(js, null)
                remoteWebView?.evaluateJavascript(js, null)
            } catch (_: Throwable) {
            }
            if (!ok && !error.isNullOrEmpty()) {
                val toastCtx = activity.applicationContext ?: activity
                Toast.makeText(toastCtx, error, Toast.LENGTH_LONG).show()
            }
        }
    }

    /** Switches instantly back to the local Android workspace while keeping the Desktop WebView warm. */
    fun switchToLocal() {
        val hadPendingConnect = awaitingInitialRender || loadingOverlay?.visibility == View.VISIBLE
        if (hadPendingConnect) {
            connectGeneration.incrementAndGet()
            awaitingInitialRender = false
        }
        activity.runOnUiThread {
            if (destroyed || activity.isFinishing || activity.isDestroyed) return@runOnUiThread
            hideLoadingOverlayImmediate()
            activeWorkspace = "local"
            remoteContainer?.visibility = View.GONE
            remoteWebView?.onPause()
            activity.getWebView()?.let { localWv ->
                localWv.visibility = View.VISIBLE
                localWv.onResume()
            }
            activity.onRemoteDesktopVisibilityChanged(false)
            activity.applyNativeThemeColorsOnUiThread()
            broadcastWorkspaceState()
        }
    }

    /** Disconnects the active Desktop session, cancels streams, frees WebView RAM, and returns to Android. */
    fun disconnectDesktop() {
        connectGeneration.incrementAndGet()
        awaitingInitialRender = false
        desktopAiConfigClient.clearSession()
        desktopLocalAiClient.clearSession()
        desktopAmbientTheme = null
        relayServer.clearDesktopAmbientTheme()
        relayServer.clearActiveDirectTarget()
        relayServer.cancelAllActiveStreams()
        activity.runOnUiThread {
            if (destroyed || activity.isFinishing || activity.isDestroyed) return@runOnUiThread
            hideLoadingOverlayImmediate()
            connectedUuid = ""
            connectedName = ""
            connectedMode = ""
            activeSessionId = ""
            activeWorkspace = "local"
            remoteContainer?.visibility = View.GONE
            destroyRemoteWebViewOnly()
            activity.getWebView()?.let { localWv ->
                localWv.visibility = View.VISIBLE
                localWv.onResume()
            }
            activity.onRemoteDesktopVisibilityChanged(false)
            activity.applyNativeThemeColorsOnUiThread()
            broadcastWorkspaceState()
        }
    }

    /** Backwards-compatible alias for older callers. */
    fun connect(rawUrl: String?, name: String?) {
        connectDesktop(rawUrl, name)
    }

    /** Backwards-compatible alias for older callers. */
    fun disconnect() {
        disconnectDesktop()
    }

    fun onBackPressed(): Boolean {
        val wv = remoteWebView
        if (!isShowing() || wv == null) {
            return false
        }
        return BackNavigator.handle(activity, wv) { activity.moveTaskToBack(true) }
    }

    fun onPause() {
        if (remoteWebView != null && isShowing()) {
            remoteWebView?.onPause()
        }
    }

    fun onResume() {
        val wv = remoteWebView
        if (wv != null && isShowing()) {
            wv.onResume()
            try {
                wv.evaluateJavascript("window.dispatchEvent(new Event('agy:host-resume'));", null)
            } catch (_: Throwable) {
            }
        }
    }

    fun onTrimMemory(level: Int) {
        // Free hidden Remote WebView under memory pressure while user is on Android workspace.
        if (!isShowing() && remoteWebView != null
            && level >= ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW
        ) {
            Log.i(TAG, "onTrimMemory($level): freeing hidden Remote WebView")
            relayServer.cancelAllActiveStreams()
            activity.runOnUiThread {
                if (destroyed || activity.isFinishing || activity.isDestroyed) return@runOnUiThread
                if (!isShowing()) {
                    destroyRemoteWebViewOnly()
                }
            }
        }
    }

    fun setDesktopMode(enabled: Boolean) {
        activity.runOnUiThread {
            if (destroyed || activity.isFinishing || activity.isDestroyed) return@runOnUiThread
            val wv = remoteWebView
            if (wv != null) {
                WebSettingsFactory.applyDesktopMode(wv, enabled)
                wv.reload()
            }
        }
    }

    fun onThemeChanged() {
        applyTheme(themeManager)
    }

    private fun effectiveAmbientTheme(): AmbientThemeConfig =
        desktopAmbientTheme ?: AmbientThemePrefs.load(activity)

    private fun applyRemoteWebViewSurface(wv: WebView?) {
        if (wv == null) return
        val effectiveAmbient = effectiveAmbientTheme()
        if (effectiveAmbient.enabled) {
            WebViewPainter.apply(wv, effectiveAmbient.surfaceColor())
        } else {
            themeManager?.applyToWebView(wv)
        }
    }

    private fun applyRemoteActivitySurface(effectiveAmbient: AmbientThemeConfig) {
        if (!isShowing()) return
        if (effectiveAmbient.enabled) {
            ActivityPainter.apply(activity, effectiveAmbient.isDarkSurface, effectiveAmbient.surfaceColor())
        } else {
            themeManager?.applyToActivity(activity)
        }
    }

    fun applyTheme(theme: ThemeManager?) {
        if (theme == null) return
        val effectiveAmbient = effectiveAmbientTheme()
        val ambientJson = effectiveAmbient.toJson()
        relayServer.updateTheme(theme)
        remoteContainer?.setBackgroundColor(
            if (effectiveAmbient.enabled) effectiveAmbient.surfaceColor() else theme.getBackgroundColor(),
        )
        applyLoadingOverlayTheme()
        applyRemoteActivitySurface(effectiveAmbient)
        val wv = remoteWebView
        if (wv != null) {
            if (effectiveAmbient.enabled) {
                WebViewPainter.apply(wv, effectiveAmbient.surfaceColor())
            } else {
                theme.applyToWebView(wv)
            }
            val resolved = if (effectiveAmbient.enabled) {
                if (effectiveAmbient.isDarkSurface) ThemeColors.THEME_DARK else ThemeColors.THEME_LIGHT
            } else {
                theme.getTheme()
            }
            val system = theme.getSystemTheme()
            try {
                wv.evaluateJavascript(
                    "window.__AG_RESOLVED_THEME__='$resolved';" +
                        "window.__AG_SYSTEM_THEME__='$system';" +
                        "window.__AG_AMBIENT_THEME__=$ambientJson;" +
                        "window.__agAmbientTheme&&window.__agAmbientTheme.applyHostUpdate&&window.__agAmbientTheme.applyHostUpdate($ambientJson);" +
                        "window.__agOnSystemThemeChanged&&window.__agOnSystemThemeChanged();",
                    null,
                )
            } catch (_: Throwable) {
            }
        }
    }

    private fun applyAuthoritativeDesktopAmbientTheme(rawJson: String?) {
        if (destroyed || rawJson.isNullOrBlank()) return
        val cfg = try {
            val obj = JSONObject(rawJson.trim())
            AmbientThemePrefs.normalize(
                AmbientThemeConfig(
                    enabled = obj.optBoolean("enabled", false),
                    color = obj.optString("color", AmbientThemePrefs.DEFAULT_COLOR),
                    glass = obj.optString("glass", AmbientThemePrefs.GLASS_BALANCED),
                    glow = obj.optString("glow", AmbientThemePrefs.GLOW_RICH),
                    mode = obj.optString("mode", AmbientThemePrefs.MODE_DARK),
                    breathe = obj.optBoolean("breathe", false),
                ),
            )
        } catch (_: Throwable) {
            return
        }
        val normJson = cfg.toJson()
        desktopAmbientTheme = cfg
        relayServer.setDesktopAmbientThemeJson(normJson)
        activity.runOnUiThread {
            if (destroyed || activity.isFinishing || activity.isDestroyed) return@runOnUiThread
            remoteContainer?.setBackgroundColor(
                if (cfg.enabled) cfg.surfaceColor()
                else (themeManager?.getBackgroundColor() ?: ThemeColors.COLOR_DARK),
            )
            applyLoadingOverlayTheme()
            applyRemoteActivitySurface(cfg)
            val wv = remoteWebView ?: return@runOnUiThread
            if (cfg.enabled) {
                WebViewPainter.apply(wv, cfg.surfaceColor())
            } else {
                themeManager?.applyToWebView(wv)
            }
            try {
                val safeJson = AndroidBridge.escapeJsonForEvaluateJavascript(normJson)
                val js = "window.__AG_AMBIENT_THEME__=$safeJson;" +
                    "window.__agAmbientTheme&&window.__agAmbientTheme.applyHostUpdate&&window.__agAmbientTheme.applyHostUpdate($safeJson);"
                wv.evaluateJavascript(js, null)
            } catch (_: Throwable) {
            }
        }
    }

    fun destroy() {
        destroyed = true
        connectGeneration.incrementAndGet()
        awaitingInitialRender = false
        cancelLoadingOverlayTimers()
        desktopAmbientTheme = null
        relayServer.clearDesktopAmbientTheme()
        desktopLocalAiClient.destroy()
        desktopAiConfigClient.destroy()
        relayServer.stop()
        bgExecutor.shutdownNow()
        destroyRemoteWebViewOnly()
        loadingOverlay = null
        loadingCard = null
        loadingSpinner = null
        loadingTitleView = null
        loadingSubtitleView = null
        loadingRetryButton = null
        loadingBackButton = null
        remoteContainer = null
        rootLayout = null
    }

    fun getRemoteByokStateJson(): String = REMOVED_ANDROID_BYOK_SYNC_JSON

    fun saveRemoteByokPrefsJson(@Suppress("UNUSED_PARAMETER") prefsJson: String?): String =
        REMOVED_ANDROID_BYOK_SYNC_JSON

    fun enableRemoteByokAsync(
        @Suppress("UNUSED_PARAMETER") optionsJson: String?,
        requestId: String?,
    ) {
        if (!requestId.isNullOrEmpty()) {
            dispatchRemoteByokResult(requestId, REMOVED_ANDROID_BYOK_SYNC_JSON)
        }
    }

    fun disableRemoteByokAsync(requestId: String?) {
        if (!requestId.isNullOrEmpty()) {
            dispatchRemoteByokResult(requestId, REMOVED_ANDROID_BYOK_SYNC_JSON)
        }
    }

    fun getCachedRemoteDesktopAiConfigJson(): String = desktopAiConfigClient.getCachedStateJson()

    fun loadRemoteDesktopAiConfigAsync(requestId: String?) {
        desktopAiConfigClient.loadAsync(requestId)
    }

    fun saveRemoteDesktopAiConfigAsync(requestId: String?, configJson: String?, slotMapJson: String?) {
        desktopAiConfigClient.saveAsync(requestId, configJson, slotMapJson)
    }

    fun fetchRemoteDesktopAiModelsAsync(
        requestId: String?,
        providerId: String?,
        baseUrl: String?,
        apiKey: String?,
        wireProtocol: String?,
    ) {
        desktopAiConfigClient.testOrFetchModelsAsync(requestId, providerId, baseUrl, apiKey, wireProtocol)
    }

    fun testRemoteDesktopAiProfileAsync(
        requestId: String?,
        @Suppress("UNUSED_PARAMETER") profileId: String?,
        providerId: String?,
        baseUrl: String?,
        apiKey: String?,
        wireProtocol: String?,
    ) {
        desktopAiConfigClient.testOrFetchModelsAsync(requestId, providerId, baseUrl, apiKey, wireProtocol)
    }

    fun getRemoteDesktopLocalAiStateJson(): String = desktopLocalAiClient.getCachedStateJson()

    fun invokeRemoteDesktopLocalAiAsync(requestId: String?, requestJson: String?) {
        desktopLocalAiClient.invokeAsync(requestId, requestJson)
    }

    private fun dispatchRemoteDesktopLocalAiStateChanged(stateJson: String) {
        activity.runOnUiThread {
            if (destroyed || activity.isFinishing || activity.isDestroyed) return@runOnUiThread
            val target = remoteWebView ?: return@runOnUiThread
            try {
                val safeState = AndroidBridge.escapeJsonForEvaluateJavascript(stateJson)
                val js = "window.__onAgRemoteDesktopLocalAiStateChanged&&window.__onAgRemoteDesktopLocalAiStateChanged($safeState);"
                target.evaluateJavascript(js, null)
            } catch (_: Throwable) {
            }
        }
    }

    private fun dispatchRemoteDesktopLocalAiResult(requestId: String?, resultJson: String) {
        activity.runOnUiThread {
            if (destroyed || activity.isFinishing || activity.isDestroyed) return@runOnUiThread
            val target = remoteWebView ?: return@runOnUiThread
            try {
                val safeReqId = AndroidBridge.escapeJsonForEvaluateJavascript(JSONObject.quote(requestId ?: ""))
                val safeRes = AndroidBridge.escapeJsonForEvaluateJavascript(resultJson)
                val js = "window.__onAgRemoteDesktopLocalAiResult&&window.__onAgRemoteDesktopLocalAiResult($safeReqId,$safeRes);"
                target.evaluateJavascript(js, null)
            } catch (_: Throwable) {
            }
        }
    }

    private fun triggerRemoteUserStatusRefresh() {
        activity.runOnUiThread {
            if (destroyed || activity.isFinishing || activity.isDestroyed) return@runOnUiThread
            val target = remoteWebView ?: return@runOnUiThread
            try {
                target.evaluateJavascript(
                    "window.__agUserStatusRefresh&&window.__agUserStatusRefresh();",
                    null,
                )
            } catch (_: Throwable) {
            }
        }
    }

    private fun dispatchRemoteDesktopAiConfigChanged(snapshotJson: String, triggerUserStatusRefresh: Boolean) {
        activity.runOnUiThread {
            if (destroyed || activity.isFinishing || activity.isDestroyed) return@runOnUiThread
            val target = remoteWebView ?: return@runOnUiThread
            try {
                val safeSnap = AndroidBridge.escapeJsonForEvaluateJavascript(snapshotJson)
                val js = "window.__onAgRemoteDesktopAiConfigChanged&&window.__onAgRemoteDesktopAiConfigChanged(" +
                    "$safeSnap,${if (triggerUserStatusRefresh) "true" else "false"});"
                target.evaluateJavascript(js, null)
            } catch (_: Throwable) {
            }
        }
    }

    private fun dispatchRemoteDesktopAiConfigResult(
        requestId: String?,
        resultJson: String,
        triggerUserStatusRefresh: Boolean,
    ) {
        activity.runOnUiThread {
            if (destroyed || activity.isFinishing || activity.isDestroyed) return@runOnUiThread
            val target = remoteWebView ?: return@runOnUiThread
            try {
                val safeReqId = AndroidBridge.escapeJsonForEvaluateJavascript(JSONObject.quote(requestId ?: ""))
                val safeRes = AndroidBridge.escapeJsonForEvaluateJavascript(resultJson)
                val js = "window.__onAgRemoteDesktopAiConfigResult&&window.__onAgRemoteDesktopAiConfigResult(" +
                    "$safeReqId,$safeRes,${if (triggerUserStatusRefresh) "true" else "false"});"
                target.evaluateJavascript(js, null)
            } catch (_: Throwable) {
            }
        }
    }

    private fun dispatchRemoteDesktopAiProfileTestResult(requestId: String?, resultJson: String) {
        activity.runOnUiThread {
            if (destroyed || activity.isFinishing || activity.isDestroyed) return@runOnUiThread
            val target = remoteWebView ?: return@runOnUiThread
            try {
                val safeReqId = AndroidBridge.escapeJsonForEvaluateJavascript(JSONObject.quote(requestId ?: ""))
                val safeRes = AndroidBridge.escapeJsonForEvaluateJavascript(resultJson)
                val js = "window.__onAgAiProfileTestResult&&window.__onAgAiProfileTestResult(" +
                    "$safeReqId,$safeRes);"
                target.evaluateJavascript(js, null)
            } catch (_: Throwable) {
            }
        }
    }

    private fun dispatchRemoteByokResult(requestId: String?, stateJson: String) {
        activity.runOnUiThread {
            if (destroyed || activity.isFinishing || activity.isDestroyed) return@runOnUiThread
            val target = remoteWebView ?: return@runOnUiThread
            try {
                val safeReqId = AndroidBridge.escapeJsonForEvaluateJavascript(JSONObject.quote(requestId ?: ""))
                val safeState = AndroidBridge.escapeJsonForEvaluateJavascript(stateJson)
                val js = "window.__onAgRemoteByokResult&&window.__onAgRemoteByokResult(" +
                    "$safeReqId,$safeState);"
                target.evaluateJavascript(js, null)
            } catch (_: Throwable) {
            }
        }
    }

    private fun showDesktopWebView() {
        activeWorkspace = "desktop"
        activity.getWebView()?.let { localWv ->
            localWv.onPause()
            localWv.visibility = View.INVISIBLE
        }
        remoteContainer?.let { container ->
            container.visibility = View.VISIBLE
            container.bringToFront()
            loadingOverlay?.takeIf { it.visibility == View.VISIBLE }?.bringToFront()
        }
        applyRemoteActivitySurface(effectiveAmbientTheme())
        remoteWebView?.onResume()
        activity.onRemoteDesktopVisibilityChanged(true)
    }

    private fun replaceRemoteWebViewInContainer(container: FrameLayout, wv: WebView) {
        val overlay = loadingOverlay
        container.removeAllViews()
        container.addView(wv, ViewParams.full())
        if (overlay != null) {
            (overlay.parent as? ViewGroup)?.removeView(overlay)
            container.addView(overlay, ViewParams.full())
            if (overlay.visibility == View.VISIBLE) {
                overlay.bringToFront()
            }
        }
    }

    private fun dpPx(dp: Int): Int {
        val density = activity.resources.displayMetrics.density
        return Math.round(dp * density)
    }

    private fun ensureLoadingOverlay(): FrameLayout? {
        loadingOverlay?.let { return it }
        val container = remoteContainer ?: return null
        val overlay = FrameLayout(activity).apply {
            isClickable = true
            isFocusable = true
            visibility = View.GONE
            alpha = 0f
        }
        val card = LinearLayout(activity).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(dpPx(24), dpPx(24), dpPx(24), dpPx(20))
        }
        val spinner = ProgressBar(activity, null, android.R.attr.progressBarStyle).apply {
            isIndeterminate = true
        }
        val titleView = TextView(activity).apply {
            gravity = Gravity.CENTER
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 15.5f)
            typeface = Typeface.DEFAULT_BOLD
            maxLines = 2
        }
        val subtitleView = TextView(activity).apply {
            gravity = Gravity.CENTER
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
            setLineSpacing(0f, 1.25f)
        }
        val btnRow = LinearLayout(activity).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER
        }
        val retryBtn = TextView(activity).apply {
            text = "Retry"
            gravity = Gravity.CENTER
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
            typeface = Typeface.DEFAULT_BOLD
            setPadding(dpPx(18), dpPx(9), dpPx(18), dpPx(9))
            minHeight = dpPx(38)
            visibility = View.GONE
            setOnClickListener {
                val target = lastConnectUrlOrUuid
                if (!target.isNullOrBlank()) {
                    connectDesktop(target, lastConnectName)
                }
            }
        }
        val backBtn = TextView(activity).apply {
            text = "Back to Android"
            gravity = Gravity.CENTER
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
            typeface = Typeface.DEFAULT_BOLD
            setPadding(dpPx(18), dpPx(9), dpPx(18), dpPx(9))
            minHeight = dpPx(38)
            setOnClickListener {
                switchToLocal()
            }
        }
        btnRow.addView(
            retryBtn,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { marginEnd = dpPx(8) },
        )
        btnRow.addView(
            backBtn,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ),
        )

        card.addView(
            spinner,
            LinearLayout.LayoutParams(dpPx(32), dpPx(32)),
        )
        card.addView(
            titleView,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dpPx(14) },
        )
        card.addView(
            subtitleView,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dpPx(6) },
        )
        card.addView(
            btnRow,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dpPx(16) },
        )

        val maxCardWidth = Math.min(dpPx(340), activity.resources.displayMetrics.widthPixels - dpPx(36))
        overlay.addView(
            card,
            FrameLayout.LayoutParams(
                maxCardWidth,
                ViewGroup.LayoutParams.WRAP_CONTENT,
                Gravity.CENTER,
            ),
        )
        container.addView(overlay, ViewParams.full())

        loadingOverlay = overlay
        loadingCard = card
        loadingSpinner = spinner
        loadingTitleView = titleView
        loadingSubtitleView = subtitleView
        loadingRetryButton = retryBtn
        loadingBackButton = backBtn
        applyLoadingOverlayTheme()
        return overlay
    }

    private fun applyLoadingOverlayTheme() {
        val overlay = loadingOverlay ?: return
        val effectiveAmbient = effectiveAmbientTheme()
        val isDark = if (effectiveAmbient.enabled) {
            effectiveAmbient.isDarkSurface
        } else {
            themeManager?.getTheme() == ThemeColors.THEME_DARK
        }
        val bgColor = if (effectiveAmbient.enabled) {
            effectiveAmbient.surfaceColor()
        } else {
            themeManager?.getBackgroundColor()
                ?: if (isDark) ThemeColors.COLOR_DARK else ThemeColors.COLOR_LIGHT
        }
        val cardColor = if (isDark) Color.parseColor("#1E1F20") else Color.WHITE
        val borderColor = if (isDark) Color.parseColor("#2E3135") else Color.parseColor("#E5E5E5")
        val textPrimary = if (isDark) Color.parseColor("#E8EAED") else Color.parseColor("#1A1A1A")
        val textMuted = if (isDark) Color.parseColor("#9AA0A6") else Color.parseColor("#6B7280")
        val accent = Color.parseColor("#3185FF")
        val secBg = if (isDark) Color.parseColor("#2A2D31") else Color.parseColor("#F1F3F5")

        overlay.setBackgroundColor(bgColor)
        loadingCard?.background = GradientDrawable().apply {
            setColor(cardColor)
            cornerRadius = dpPx(24).toFloat()
            setStroke(Math.max(1, dpPx(1)), borderColor)
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
            loadingSpinner?.indeterminateTintList = ColorStateList.valueOf(accent)
        }
        loadingTitleView?.setTextColor(textPrimary)
        loadingSubtitleView?.setTextColor(textMuted)
        loadingRetryButton?.apply {
            setTextColor(Color.WHITE)
            background = GradientDrawable().apply {
                setColor(accent)
                cornerRadius = dpPx(99).toFloat()
            }
        }
        loadingBackButton?.apply {
            setTextColor(textPrimary)
            background = GradientDrawable().apply {
                setColor(secBg)
                cornerRadius = dpPx(99).toFloat()
                setStroke(Math.max(1, dpPx(1)), borderColor)
            }
        }
    }

    private fun cancelLoadingOverlayTimers() {
        loadingPollRunnable?.let { mainHandler.removeCallbacks(it) }
        loadingPollRunnable = null
        loadingSlowHintRunnable?.let { mainHandler.removeCallbacks(it) }
        loadingSlowHintRunnable = null
        loadingTimeoutRunnable?.let { mainHandler.removeCallbacks(it) }
        loadingTimeoutRunnable = null
    }

    private fun showLoadingOverlay(
        targetName: String,
        subtitle: String,
        isError: Boolean,
        revealContainer: Boolean,
        gen: Long,
    ) {
        activity.runOnUiThread {
            if (destroyed || connectGeneration.get() != gen || activity.isFinishing || activity.isDestroyed) {
                return@runOnUiThread
            }
            val overlay = ensureLoadingOverlay() ?: return@runOnUiThread
            loadingOverlayError = isError
            applyLoadingOverlayTheme()
            loadingSpinner?.visibility = if (isError) View.GONE else View.VISIBLE
            loadingRetryButton?.visibility = if (isError) View.VISIBLE else View.GONE
            loadingTitleView?.text = if (isError) {
                "Couldn't load $targetName"
            } else {
                "Connecting to $targetName..."
            }
            loadingSubtitleView?.text = subtitle
            overlay.animate().cancel()
            overlay.alpha = 1f
            overlay.visibility = View.VISIBLE
            if (revealContainer) {
                remoteContainer?.let { container ->
                    container.visibility = View.VISIBLE
                    container.bringToFront()
                }
            }
            overlay.bringToFront()
        }
    }

    private fun scheduleSlowTunnelHintAndCap(targetName: String, gen: Long) {
        cancelLoadingOverlayTimers()
        val slowTask = Runnable {
            if (destroyed || connectGeneration.get() != gen || !awaitingInitialRender || loadingOverlayError) {
                return@Runnable
            }
            loadingSubtitleView?.text = "Still loading $targetName over remote connection..."
        }
        loadingSlowHintRunnable = slowTask
        mainHandler.postDelayed(slowTask, 4_000L)

        val capTask = Runnable {
            if (destroyed || connectGeneration.get() != gen || !awaitingInitialRender || loadingOverlayError) {
                return@Runnable
            }
            awaitingInitialRender = false
            fadeOutLoadingOverlay()
        }
        loadingTimeoutRunnable = capTask
        mainHandler.postDelayed(capTask, 25_000L)
    }

    private fun pollForRenderedContent(view: WebView, gen: Long, attempt: Int) {
        if (destroyed || connectGeneration.get() != gen || !awaitingInitialRender || loadingOverlayError) {
            return
        }
        if (attempt >= 32) {
            awaitingInitialRender = false
            fadeOutLoadingOverlay()
            return
        }
        try {
            val checkJs = "(function(){" +
                "if(document.getElementById('agy-remote-status-overlay'))return 'ready';" +
                "var r=document.getElementById('root');" +
                "if(r&&r.childElementCount>0)return 'ready';" +
                "if(document.body&&document.body.innerText&&document.body.innerText.trim().length>0)return 'ready';" +
                "return 'pending';" +
                "})();"
            view.evaluateJavascript(checkJs) { result ->
                if (destroyed || connectGeneration.get() != gen || !awaitingInitialRender || loadingOverlayError) {
                    return@evaluateJavascript
                }
                if (result != null && result.contains("ready")) {
                    awaitingInitialRender = false
                    fadeOutLoadingOverlay()
                } else {
                    val next = Runnable {
                        pollForRenderedContent(view, gen, attempt + 1)
                    }
                    loadingPollRunnable = next
                    mainHandler.postDelayed(next, 250L)
                }
            }
        } catch (_: Throwable) {
            awaitingInitialRender = false
            fadeOutLoadingOverlay()
        }
    }

    private fun fadeOutLoadingOverlay() {
        cancelLoadingOverlayTimers()
        val overlay = loadingOverlay ?: return
        if (overlay.visibility != View.VISIBLE) return
        overlay.animate().cancel()
        overlay.animate()
            .alpha(0f)
            .setDuration(200L)
            .withEndAction {
                overlay.visibility = View.GONE
                overlay.alpha = 1f
            }
            .start()
    }

    private fun hideLoadingOverlayImmediate() {
        cancelLoadingOverlayTimers()
        loadingOverlayError = false
        val overlay = loadingOverlay ?: return
        overlay.animate().cancel()
        overlay.visibility = View.GONE
        overlay.alpha = 1f
    }

    private fun broadcastWorkspaceState() {
        val stateJson = getWorkspaceStateJson()
        val js = "window.__onAgWorkspaceState&&window.__onAgWorkspaceState($stateJson);"
        activity.getWebView()?.let { localWv ->
            try {
                localWv.evaluateJavascript(js, null)
            } catch (_: Throwable) {
            }
        }
        remoteWebView?.let { wv ->
            try {
                wv.evaluateJavascript(js, null)
            } catch (_: Throwable) {
            }
        }
    }

    private fun destroyRemoteWebViewOnly() {
        cancelLoadingOverlayTimers()
        val wv = remoteWebView
        if (wv != null) {
            remoteContainer?.removeView(wv)
            TouchMotionHelper.unregisterEdgeToEdgeWebView(rootLayout, wv)
            try {
                wv.stopLoading()
                wv.webChromeClient = null
                wv.webViewClient = WebViewClient()
                wv.setDownloadListener(null)
                wv.removeJavascriptInterface("AgyRemoteBridge")
                wv.destroy()
            } catch (_: Throwable) {
            }
            remoteWebView = null
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun createNativeRemoteWebView(relayPort: Int): WebView {
        val wv: WebView = AgyWebView(activity, null)
        // Do NOT call wv.clearCache(true): WebView disk cache is process-global and clearing it
        // evicts MainActivity's local IDE assets; RemoteRelayServer already sends Cache-Control: no-store.
        WebSettingsFactory.configure(wv)
        wv.overScrollMode = View.OVER_SCROLL_ALWAYS
        wv.isHapticFeedbackEnabled = TouchHapticsPrefs.isEnabled(activity)
        wv.isScrollbarFadingEnabled = true
        applyRemoteWebViewSurface(wv)
        // Strictly scoped bridge ONLY — never exposes local AndroidBridge!
        wv.addJavascriptInterface(workspaceBridge, "AgyRemoteBridge")

        wv.webViewClient = object : WebViewClient() {
            private fun isTrustedRelayOrigin(uri: Uri?): Boolean {
                if (uri == null) return false
                val scheme = uri.scheme
                val host = uri.host
                val p = uri.port
                return "http".equals(scheme, ignoreCase = true)
                    && "127.0.0.1" == host
                    && p == relayPort
            }

            override fun shouldOverrideUrlLoading(view: WebView?, request: WebResourceRequest?): Boolean {
                val uri = request?.url ?: return true
                if (!request.isForMainFrame) {
                    val scheme = uri.scheme
                    return !"https".equals(scheme, ignoreCase = true)
                        && !"http".equals(scheme, ignoreCase = true)
                        && !"about".equals(scheme, ignoreCase = true)
                }
                if (isTrustedRelayOrigin(uri)) {
                    return false
                }
                val scheme = uri.scheme
                if (("http".equals(scheme, ignoreCase = true) || "https".equals(scheme, ignoreCase = true))
                    && oauthManager != null
                ) {
                    oauthManager.openInBrowser(activity, uri.toString())
                }
                return true
            }

            override fun onPageStarted(view: WebView?, url: String?, favicon: Bitmap?) {
                if (url.isNullOrEmpty() || "about:blank" == url) return
                try {
                    val uri = Uri.parse(url)
                    if (!isTrustedRelayOrigin(uri)) {
                        view?.stopLoading()
                    }
                } catch (_: Throwable) {
                    view?.stopLoading()
                }
            }

            override fun onPageFinished(view: WebView?, url: String?) {
                TouchMotionHelper.syncWebViewSafeInsets(rootLayout, view)
                broadcastWorkspaceState()
                if (connectedMode != "direct") {
                    dispatchRemoteDesktopAiConfigChanged(desktopAiConfigClient.getCachedStateJson(), false)
                    dispatchRemoteDesktopLocalAiStateChanged(desktopLocalAiClient.getCachedStateJson())
                    desktopAmbientTheme?.let { applyAuthoritativeDesktopAmbientTheme(it.toJson()) }
                }
                if (view != null && awaitingInitialRender && !loadingOverlayError && !url.isNullOrEmpty() && url != "about:blank") {
                    val gen = connectGeneration.get()
                    pollForRenderedContent(view, gen, 0)
                }
            }

            @TargetApi(Build.VERSION_CODES.M)
            override fun onReceivedError(
                view: WebView?,
                request: WebResourceRequest?,
                error: WebResourceError?,
            ) {
                if (request?.isForMainFrame == true && awaitingInitialRender) {
                    val desc = error?.description?.toString()?.takeIf { it.isNotBlank() }
                        ?: "Remote connection failed or timed out."
                    cancelLoadingOverlayTimers()
                    showLoadingOverlay(
                        targetName = connectedName.ifBlank { "Desktop" },
                        subtitle = desc,
                        isError = true,
                        revealContainer = false,
                        gen = connectGeneration.get(),
                    )
                }
            }

            @TargetApi(Build.VERSION_CODES.O)
            override fun onRenderProcessGone(view: WebView?, detail: RenderProcessGoneDetail?): Boolean {
                Log.e(TAG, "Remote Desktop WebView renderer gone (didCrash=${detail?.didCrash()}); returning to local")
                if (!destroyed && !activity.isFinishing && !activity.isDestroyed) {
                    destroyRemoteWebViewOnly()
                    activity.switchToLocalWorkspace()
                }
                return true
            }
        }

        wv.webChromeClient = AgyWebChromeClient.forRemoteRelayOrigin(
            PopupWindowHandler(activity, oauthManager),
            fileChooserCallback,
            relayPort,
        )

        wv.setDownloadListener(
            DownloadListener { url, userAgent, contentDisposition, mimetype, contentLength ->
                FileDownloader.handleDownload(
                    activity, wv, url, userAgent, contentDisposition, mimetype, contentLength
                )
            },
        )

        return wv
    }

    private fun resolveHostThemeParam(): String {
        val tm = themeManager ?: return "system"
        return when (tm.mode()) {
            ThemeColors.MODE_DARK -> "dark"
            ThemeColors.MODE_LIGHT -> "light"
            else -> "system"
        }
    }

    companion object {
        private const val TAG = "RemoteSessionHost"
        private const val REMOVED_ANDROID_BYOK_SYNC_JSON =
            "{\"ok\":false,\"enabled\":false,\"active\":false,\"busy\":false," +
                "\"status\":\"disabled\"," +
                "\"error\":\"Android-to-Desktop BYOK sync has been removed. Use Desktop API Keys (BYOK) instead.\"}"
    }
}
