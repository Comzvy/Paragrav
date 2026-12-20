package com.paragrav.browser

import android.app.Presentation
import android.content.Context
import android.content.MutableContextWrapper
import android.graphics.Bitmap
import android.graphics.PixelFormat
import android.hardware.display.DisplayManager
import android.hardware.display.VirtualDisplay
import android.media.Image
import android.media.ImageReader
import android.net.Uri
import android.os.Handler
import android.os.HandlerThread
import android.os.Looper
import android.os.Message
import android.util.Log
import android.view.View
import android.view.ViewGroup
import android.webkit.CookieManager
import android.webkit.JsPromptResult
import android.webkit.JsResult
import android.webkit.RenderProcessGoneDetail
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import com.paragrav.ui.touch.TouchHapticsPrefs
import org.json.JSONArray
import org.json.JSONObject
import java.io.IOException
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.regex.Pattern

/**
 * Manages isolated WebView tabs inside the `:browser` process, hosting inactive
 * or background tabs on an offscreen `VirtualDisplay` + `Presentation` surface and
 * reparenting the active tab live when [AgentBrowserActivity] opens.
 */
class AgentBrowserTabManager {

    interface UiListener {
        fun onActiveTabChanged(url: String?, title: String?, canGoBack: Boolean, canGoForward: Boolean)
        fun onShowFileChooser(
            callback: ValueCallback<Array<Uri>>?,
            params: WebChromeClient.FileChooserParams?,
        ): Boolean
    }

    class TabEntry internal constructor(
        @JvmField val webView: WebView,
        @JvmField val contextWrapper: MutableContextWrapper? = null,
    ) {
        @Volatile
        @JvmField
        var targetId: String? = null

        @Volatile
        @JvmField
        var url: String = "about:blank"

        @Volatile
        @JvmField
        var title: String = ""
    }

    private val appContext: Context?
    private val mainHandler: Handler?
    private val tabs = CopyOnWriteArrayList<TabEntry>()
    private val targetSyncLock = Any()

    @Volatile
    private var activeTab: TabEntry? = null

    @Volatile
    private var viewportWidth: Int = 1280

    @Volatile
    private var viewportHeight: Int = 720

    private var imageThread: HandlerThread? = null
    private var imageHandler: Handler? = null
    private var imageReader: ImageReader? = null
    private var virtualDisplay: VirtualDisplay? = null
    private var presentation: Presentation? = null
    private var displayContext: Context? = null
    private var offscreenContainer: FrameLayout? = null

    private var activityContainer: FrameLayout? = null
    private var uiListener: UiListener? = null

    @Volatile
    private var destroyed: Boolean = false

    private constructor(context: Context) {
        this.appContext = context.applicationContext
        this.mainHandler = Handler(Looper.getMainLooper())
        BrowserProcessInit.ensureInit(this.appContext)
    }

    /** Internal constructor for pure-JVM singleton lifecycle tests. */
    internal constructor() {
        this.appContext = null
        this.mainHandler = null
    }

    internal fun isDestroyed(): Boolean = destroyed

    private fun initOffscreenHost() {
        val ctx = appContext ?: return
        if (destroyed || offscreenContainer != null) {
            return
        }
        try {
            val thread = HandlerThread("AgyBrowserSurface").apply { start() }
            imageThread = thread
            val handler = Handler(thread.looper)
            imageHandler = handler
            val reader = ImageReader.newInstance(viewportWidth, viewportHeight, PixelFormat.RGBA_8888, 2)
            imageReader = reader
            reader.setOnImageAvailableListener({ r ->
                var img: Image? = null
                try {
                    img = r.acquireLatestImage()
                } catch (_: Throwable) {
                } finally {
                    img?.close()
                }
            }, handler)

            val dm = ctx.getSystemService(Context.DISPLAY_SERVICE) as? DisplayManager
            if (dm != null) {
                val vd = dm.createVirtualDisplay(
                    "AgyAgentBrowser",
                    viewportWidth,
                    viewportHeight,
                    160,
                    reader.surface,
                    0,
                )
                virtualDisplay = vd
                if (vd != null && vd.display != null) {
                    val dCtx = ctx.createDisplayContext(vd.display)
                    displayContext = dCtx
                    val container = FrameLayout(dCtx).apply {
                        layoutParams = ViewGroup.LayoutParams(viewportWidth, viewportHeight)
                    }
                    offscreenContainer = container
                    val pres = Presentation(dCtx, vd.display)
                    pres.setContentView(container)
                    pres.show()
                    presentation = pres
                    Log.i(TAG, "Offscreen Presentation ready (${viewportWidth}x${viewportHeight})")
                    return
                }
            }
            // dm == null || vd == null || vd.display == null: clean up allocated thread/ImageReader/VirtualDisplay.
            releaseOffscreenSurfaceOnly()
        } catch (t: Throwable) {
            Log.w(TAG, "VirtualDisplay Presentation unavailable, using measured FrameLayout fallback: ${t.message}")
            releaseOffscreenSurfaceOnly()
        }
        displayContext = null
        offscreenContainer = FrameLayout(ctx)
        layoutOffscreenContainer()
    }

    private fun releaseOffscreenSurfaceOnly() {
        presentation?.let {
            try {
                it.dismiss()
            } catch (_: Throwable) {
            }
        }
        presentation = null
        virtualDisplay?.let {
            try {
                it.release()
            } catch (_: Throwable) {
            }
        }
        virtualDisplay = null
        imageReader?.let {
            try {
                it.close()
            } catch (_: Throwable) {
            }
        }
        imageReader = null
        imageThread?.quitSafely()
        imageThread = null
        imageHandler = null
    }

    private fun layoutOffscreenContainer() {
        val container = offscreenContainer
        if (container == null || virtualDisplay != null) {
            return
        }
        val wSpec = View.MeasureSpec.makeMeasureSpec(viewportWidth, View.MeasureSpec.EXACTLY)
        val hSpec = View.MeasureSpec.makeMeasureSpec(viewportHeight, View.MeasureSpec.EXACTLY)
        container.measure(wSpec, hSpec)
        container.layout(0, 0, viewportWidth, viewportHeight)
    }

    fun getViewportSize(): IntArray = intArrayOf(viewportWidth, viewportHeight)

    fun resizeViewport(width: Int, height: Int) {
        val clampedW = maxOf(320, minOf(3840, width))
        val clampedH = maxOf(240, minOf(2160, height))
        viewportWidth = clampedW
        viewportHeight = clampedH
        runOnMainSync {
            val vd = virtualDisplay
            val handler = imageHandler
            if (vd != null && handler != null) {
                var nextReader: ImageReader? = null
                try {
                    nextReader = ImageReader.newInstance(clampedW, clampedH, PixelFormat.RGBA_8888, 2)
                    nextReader.setOnImageAvailableListener({ r ->
                        var img: Image? = null
                        try {
                            img = r.acquireLatestImage()
                        } catch (_: Throwable) {
                        } finally {
                            img?.close()
                        }
                    }, handler)
                    vd.surface = nextReader.surface
                    vd.resize(clampedW, clampedH, 160)
                    val prev = imageReader
                    imageReader = nextReader
                    nextReader = null
                    prev?.close()
                } catch (t: Throwable) {
                    try {
                        nextReader?.close()
                    } catch (_: Throwable) {
                    }
                    Log.w(TAG, "resize VirtualDisplay failed: ${t.message}")
                }
            }
            offscreenContainer?.let { container ->
                val lp = container.layoutParams
                if (lp != null) {
                    lp.width = clampedW
                    lp.height = clampedH
                    container.layoutParams = lp
                }
                layoutOffscreenContainer()
            }
            for (entry in tabs) {
                if (entry.webView.parent === offscreenContainer) {
                    entry.webView.layoutParams = FrameLayout.LayoutParams(clampedW, clampedH)
                    layoutOffscreenContainer()
                }
            }
        }
    }

    fun ensureAtLeastOneTab() {
        if (destroyed || tabs.isNotEmpty()) {
            return
        }
        createTabSync("about:blank", true)
    }

    fun createTabSync(url: String?): TabEntry? = createTabSync(url, true)

    private fun createTabSync(url: String?, shouldLoadUrl: Boolean): TabEntry? {
        val effectiveUrl = if (url.isNullOrBlank()) "about:blank" else url.trim()
        if (!CdpJsonUtil.isAllowedNavigationUrl(effectiveUrl)) {
            Log.w(TAG, "Blocked createTabSync for disallowed URL scheme")
            return null
        }
        val holder = arrayOfNulls<TabEntry>(1)
        runOnMainSync {
            if (destroyed) {
                return@runOnMainSync
            }
            initOffscreenHost()
            val baseCtx = activityContainer?.context ?: displayContext ?: appContext ?: return@runOnMainSync
            val ctxWrapper = MutableContextWrapper(baseCtx)
            val wv = WebView(ctxWrapper)
            configureWebView(wv)
            val entry = TabEntry(wv, ctxWrapper)
            entry.url = effectiveUrl
            attachTabClients(entry)
            tabs.add(entry)
            setActiveTabOnMain(entry)
            wv.onResume()
            if (shouldLoadUrl) {
                wv.loadUrl(entry.url)
            }
            holder[0] = entry
        }
        return holder[0]
    }

    @Suppress("DEPRECATION", "SetJavaScriptEnabled")
    private fun configureWebView(wv: WebView) {
        wv.overScrollMode = View.OVER_SCROLL_ALWAYS
        wv.isHapticFeedbackEnabled = TouchHapticsPrefs.isEnabled(wv.context)
        wv.isScrollbarFadingEnabled = true
        val settings = wv.settings
        settings.javaScriptEnabled = true
        settings.domStorageEnabled = true
        settings.databaseEnabled = true
        settings.useWideViewPort = true
        settings.loadWithOverviewMode = true
        settings.allowFileAccess = false
        settings.allowContentAccess = false
        settings.allowFileAccessFromFileURLs = false
        settings.allowUniversalAccessFromFileURLs = false
        settings.mediaPlaybackRequiresUserGesture = false
        settings.setSupportMultipleWindows(true)
        settings.javaScriptCanOpenWindowsAutomatically = true
        settings.mixedContentMode = WebSettings.MIXED_CONTENT_COMPATIBILITY_MODE
        settings.userAgentString = buildDesktopChromeUserAgent(settings.userAgentString)

        val cm = CookieManager.getInstance()
        cm.setAcceptCookie(true)
        cm.setAcceptThirdPartyCookies(wv, true)
    }

    private fun buildDesktopChromeUserAgent(baseUa: String?): String {
        var chromeVer = "130.0.0.0"
        var candidate = baseUa
        if (candidate.isNullOrEmpty() && appContext != null) {
            try {
                candidate = WebSettings.getDefaultUserAgent(appContext)
            } catch (_: Throwable) {
            }
        }
        if (candidate != null) {
            val m = CHROME_VER_PATTERN.matcher(candidate)
            if (m.find()) {
                m.group(1)?.let { chromeVer = it }
            }
        }
        return "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/$chromeVer Safari/537.36"
    }

    private fun attachTabClients(entry: TabEntry) {
        entry.webView.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(view: WebView?, request: WebResourceRequest?): Boolean {
                val uri = request?.url
                return shouldBlockNonWebUri(uri)
            }

            @Deprecated("Deprecated in Android API 24")
            @Suppress("OVERRIDE_DEPRECATION")
            override fun shouldOverrideUrlLoading(view: WebView?, url: String?): Boolean =
                shouldBlockNonWebUri(url?.let { Uri.parse(it) })

            override fun onPageStarted(view: WebView?, url: String?, favicon: Bitmap?) {
                if (url != null) {
                    entry.url = url
                }
                notifyUiIfActive(entry)
            }

            override fun onPageFinished(view: WebView?, url: String?) {
                if (url != null) {
                    entry.url = url
                }
                val t = view?.title
                if (t != null) {
                    entry.title = t
                }
                notifyUiIfActive(entry)
            }

            override fun onRenderProcessGone(view: WebView?, detail: RenderProcessGoneDetail?): Boolean {
                Log.w(TAG, "Agent browser renderer process gone; tearing down affected tab safely")
                closeTabEntryOnMain(entry)
                return true
            }
        }

        entry.webView.webChromeClient = object : WebChromeClient() {
            override fun onReceivedTitle(view: WebView?, title: String?) {
                if (title != null) {
                    entry.title = title
                }
                notifyUiIfActive(entry)
            }

            override fun onCreateWindow(
                view: WebView?,
                isDialog: Boolean,
                isUserGesture: Boolean,
                resultMsg: Message?,
            ): Boolean {
                if (!isUserGesture || tabs.size >= MAX_TABS) {
                    Log.w(TAG, "Blocked onCreateWindow (isUserGesture=$isUserGesture, tabs=${tabs.size})")
                    return false
                }
                val transport = resultMsg?.obj as? WebView.WebViewTransport ?: return false
                val child = createTabSync("about:blank", false) ?: return false
                transport.webView = child.webView
                resultMsg.sendToTarget()
                return true
            }

            override fun onShowFileChooser(
                webView: WebView?,
                filePathCallback: ValueCallback<Array<Uri>>?,
                fileChooserParams: FileChooserParams?,
            ): Boolean {
                val listener = uiListener
                return listener?.onShowFileChooser(filePathCallback, fileChooserParams) ?: false
            }

            override fun onCloseWindow(window: WebView?) {
                val victim = tabs.firstOrNull { it.webView === window } ?: entry
                closeTabEntryOnMain(victim)
            }

            override fun onJsAlert(view: WebView?, url: String?, message: String?, result: JsResult?): Boolean {
                // Cancel JS dialogs when detached on offscreen VirtualDisplay to avoid WindowManager.BadTokenException / hang.
                if (activityContainer == null) {
                    result?.cancel()
                    return true
                }
                return false
            }

            override fun onJsConfirm(view: WebView?, url: String?, message: String?, result: JsResult?): Boolean {
                if (activityContainer == null) {
                    result?.cancel()
                    return true
                }
                return false
            }

            override fun onJsPrompt(
                view: WebView?,
                url: String?,
                message: String?,
                defaultValue: String?,
                result: JsPromptResult?,
            ): Boolean {
                if (activityContainer == null) {
                    result?.cancel()
                    return true
                }
                return false
            }
        }
    }

    @Throws(IOException::class)
    fun createTargetAndAwaitId(
        url: String?,
        client: AgentBrowserCdpAdapter.LocalDevToolsClient?,
    ): String {
        val effectiveUrl = if (url.isNullOrBlank()) "about:blank" else url.trim()
        if (CdpJsonUtil.isProtectedPasswordManagerUrl(effectiveUrl)) {
            throw IOException("Blocked access to protected password manager domain")
        }
        if (!CdpJsonUtil.isAllowedNavigationUrl(effectiveUrl)) {
            throw IOException("Blocked disallowed URL scheme")
        }
        synchronized(targetSyncLock) {
            val beforeIds = fetchTargetIdSet(client)
            val tab = createTabSync(effectiveUrl, true)
                ?: throw IOException("Failed to create WebView tab")
            var assignedId: String? = null
            try {
                val deadline = System.currentTimeMillis() + 5000L
                while (System.currentTimeMillis() < deadline) {
                    val currentEntries = fetchTargetEntriesOrdered(client)
                    var fallbackNewId: String? = null
                    for ((id, entryUrl) in currentEntries) {
                        if (!beforeIds.contains(id)) {
                            if (fallbackNewId == null) fallbackNewId = id
                            if (entryUrl == effectiveUrl) {
                                assignedId = id
                                break
                            }
                        }
                    }
                    if (assignedId == null && fallbackNewId != null) {
                        assignedId = fallbackNewId
                    }
                    if (assignedId != null) {
                        tab.targetId = assignedId
                        return assignedId
                    }
                    try {
                        Thread.sleep(25)
                    } catch (e: InterruptedException) {
                        Thread.currentThread().interrupt()
                        throw IOException("Interrupted waiting for new CDP target", e)
                    }
                }
                throw IOException("Timed out waiting for WebView CDP target registration")
            } finally {
                if (assignedId == null) {
                    // Clean up the newly created WebView tab if target registration timed out or was interrupted.
                    runOnMainSync { closeTabEntryOnMain(tab) }
                }
            }
        }
    }

    fun syncMissingTargetIds(client: AgentBrowserCdpAdapter.LocalDevToolsClient?) {
        synchronized(targetSyncLock) {
            val ids = fetchTargetIdsOrdered(client)
            if (ids.isEmpty()) {
                return
            }
            val assigned = HashSet<String>()
            for (entry in tabs) {
                entry.targetId?.let { assigned.add(it) }
            }
            val unassignedIds = ArrayList<String>()
            for (id in ids) {
                if (!assigned.contains(id)) {
                    unassignedIds.add(id)
                }
            }
            var idx = 0
            for (entry in tabs) {
                if (entry.targetId == null && idx < unassignedIds.size) {
                    entry.targetId = unassignedIds[idx++]
                }
            }
        }
    }

    fun closeTabByTargetId(
        targetId: String?,
        client: AgentBrowserCdpAdapter.LocalDevToolsClient?,
    ): Boolean {
        if (targetId.isNullOrEmpty()) {
            return false
        }
        syncMissingTargetIds(client)
        var found: TabEntry? = null
        for (entry in tabs) {
            if (targetId == entry.targetId) {
                found = entry
                break
            }
        }
        val victim = found ?: return false
        runOnMainSync {
            closeTabEntryOnMain(victim)
        }
        return true
    }

    private fun closeTabEntryOnMain(victim: TabEntry) {
        tabs.remove(victim)
        teardownTabWebViewOnMain(victim.webView)
        if (activeTab === victim) {
            val next = if (tabs.isEmpty()) null else tabs[tabs.size - 1]
            setActiveTabOnMain(next)
        }
    }

    private fun teardownTabWebViewOnMain(wv: WebView) {
        detachFromParent(wv)
        try {
            wv.stopLoading()
            // Unload the active document before pause/destroy so playing HTML5 <audio>/<video>
            // and WebAudio contexts release Chromium MediaPlayer/AudioTrack cleanly.
            wv.loadUrl("about:blank")
            wv.onPause()
            wv.destroy()
        } catch (_: Throwable) {
        }
    }

    fun activateTabByTargetId(
        targetId: String?,
        client: AgentBrowserCdpAdapter.LocalDevToolsClient?,
    ) {
        if (targetId.isNullOrEmpty()) {
            return
        }
        syncMissingTargetIds(client)
        for (entry in tabs) {
            if (targetId == entry.targetId) {
                runOnMainSync { setActiveTabOnMain(entry) }
                return
            }
        }
    }

    fun attachActivityHost(container: FrameLayout, listener: UiListener?) {
        runOnMainSync {
            activityContainer = container
            uiListener = listener
            ensureAtLeastOneTab()
            activeTab?.let { tab ->
                reparentTabTo(tab, container, true)
                notifyUiIfActive(tab)
            }
        }
    }

    fun detachActivityHost(container: FrameLayout) {
        runOnMainSync {
            if (activityContainer !== container) {
                return@runOnMainSync
            }
            activityContainer = null
            uiListener = null
            val tab = activeTab
            val offscreen = offscreenContainer
            if (tab != null && offscreen != null) {
                reparentTabTo(tab, offscreen, false)
            } else if (tab != null) {
                detachFromParent(tab.webView)
                val fallbackCtx = displayContext ?: appContext
                if (fallbackCtx != null) {
                    tab.contextWrapper?.baseContext = fallbackCtx
                }
            }
        }
    }

    fun navigateActive(url: String?) {
        val safeUrl = CdpJsonUtil.normalizeUserNavigationUrl(url)
        if (safeUrl == null) {
            Log.w(TAG, "Blocked navigateActive for disallowed URL scheme")
            return
        }
        runOnMainSync {
            ensureAtLeastOneTab()
            activeTab?.webView?.loadUrl(safeUrl)
        }
    }

    fun goBackActive() {
        runOnMainSync {
            val tab = activeTab
            if (tab != null && tab.webView.canGoBack()) {
                tab.webView.goBack()
            }
        }
    }

    fun goForwardActive() {
        runOnMainSync {
            val tab = activeTab
            if (tab != null && tab.webView.canGoForward()) {
                tab.webView.goForward()
            }
        }
    }

    fun reloadActive() {
        runOnMainSync {
            activeTab?.webView?.reload()
        }
    }

    fun destroyAll() {
        synchronized(AgentBrowserTabManager::class.java) {
            destroyed = true
            if (instance === this) {
                instance = null
            }
        }
        runOnMainSync {
            activityContainer = null
            uiListener = null
            activeTab = null
            val fallbackCtx = appContext
            for (entry in tabs) {
                if (fallbackCtx != null) {
                    entry.contextWrapper?.baseContext = fallbackCtx
                }
                teardownTabWebViewOnMain(entry.webView)
            }
            tabs.clear()
            releaseOffscreenSurfaceOnly()
            offscreenContainer = null
        }
    }

    private fun setActiveTabOnMain(entry: TabEntry?) {
        activeTab = entry
        if (entry == null) {
            notifyUi(null)
            return
        }
        val targetHost = activityContainer ?: offscreenContainer
        if (targetHost != null) {
            reparentTabTo(entry, targetHost, activityContainer != null)
        }
        notifyUiIfActive(entry)
    }

    private fun reparentTabTo(entry: TabEntry, host: FrameLayout, matchParent: Boolean) {
        detachFromParent(entry.webView)
        if (matchParent) {
            // Move any displaced tab WebViews back into offscreenContainer instead of orphaning them
            // detached from all surfaces (which breaks CDP screenshots/rAF/layout on background tabs).
            val offscreen = offscreenContainer
            val fallbackCtx = displayContext ?: appContext
            val displaced = ArrayList<View>(host.childCount)
            for (i in 0 until host.childCount) {
                val child = host.getChildAt(i)
                if (child !== entry.webView) {
                    displaced.add(child)
                }
            }
            host.removeAllViews()
            if (offscreen != null) {
                for (child in displaced) {
                    if (child is WebView) {
                        val displacedEntry = tabs.firstOrNull { it.webView === child }
                        if (displacedEntry != null) {
                            if (fallbackCtx != null) {
                                displacedEntry.contextWrapper?.baseContext = fallbackCtx
                            }
                            if (child.parent !== offscreen) {
                                detachFromParent(child)
                                offscreen.addView(child, FrameLayout.LayoutParams(viewportWidth, viewportHeight))
                            }
                        }
                    }
                }
                layoutOffscreenContainer()
            }
            entry.contextWrapper?.baseContext = host.context
            host.addView(
                entry.webView,
                FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.MATCH_PARENT,
                ),
            )
        } else {
            val fallbackCtx = displayContext ?: appContext
            if (fallbackCtx != null) {
                entry.contextWrapper?.baseContext = fallbackCtx
            }
            host.addView(entry.webView, FrameLayout.LayoutParams(viewportWidth, viewportHeight))
            layoutOffscreenContainer()
        }
        entry.webView.visibility = View.VISIBLE
        entry.webView.bringToFront()
        entry.webView.onResume()
    }

    private fun notifyUiIfActive(entry: TabEntry) {
        if (entry === activeTab) {
            notifyUi(entry)
        }
    }

    private fun notifyUi(entry: TabEntry?) {
        if (uiListener == null) {
            return
        }
        val task = Runnable {
            val l = uiListener ?: return@Runnable
            if (entry == null) {
                l.onActiveTabChanged("", "", false, false)
            } else {
                l.onActiveTabChanged(
                    entry.url,
                    entry.title,
                    entry.webView.canGoBack(),
                    entry.webView.canGoForward(),
                )
            }
        }
        val handler = mainHandler
        if (handler == null || Looper.myLooper() == Looper.getMainLooper()) {
            task.run()
        } else {
            handler.post(task)
        }
    }

    private fun fetchTargetIdSet(client: AgentBrowserCdpAdapter.LocalDevToolsClient?): Set<String> =
        HashSet(fetchTargetIdsOrdered(client))

    private fun fetchTargetIdsOrdered(client: AgentBrowserCdpAdapter.LocalDevToolsClient?): List<String> =
        fetchTargetEntriesOrdered(client).map { it.first }

    private fun fetchTargetEntriesOrdered(
        client: AgentBrowserCdpAdapter.LocalDevToolsClient?,
    ): List<Pair<String, String>> {
        val entries = ArrayList<Pair<String, String>>()
        if (client == null) {
            return entries
        }
        try {
            val raw = client.httpGetBody("/json/list")
            if (raw.trim().startsWith("[")) {
                val arr = JSONArray(raw)
                for (i in 0 until arr.length()) {
                    val obj = arr.optJSONObject(i) ?: continue
                    val id = obj.optString("id", "")
                    if (id.isNotEmpty()) {
                        entries.add(id to obj.optString("url", ""))
                    }
                }
            }
        } catch (_: Throwable) {
        }
        return entries
    }

    private fun runOnMainSync(r: Runnable) {
        val handler = mainHandler
        if (handler == null || Looper.myLooper() == Looper.getMainLooper()) {
            r.run()
            return
        }
        val latch = CountDownLatch(1)
        val timedOut = AtomicBoolean(false)
        handler.post {
            try {
                if (!timedOut.get()) {
                    r.run()
                }
            } finally {
                latch.countDown()
            }
        }
        try {
            if (!latch.await(5, TimeUnit.SECONDS)) {
                timedOut.set(true)
            }
        } catch (_: InterruptedException) {
            timedOut.set(true)
            Thread.currentThread().interrupt()
        }
    }

    companion object {
        private const val TAG = "AgentBrowserTabs"
        private const val MAX_TABS = 24
        private val CHROME_VER_PATTERN: Pattern = Pattern.compile("Chrome/([0-9.]+)")

        private var instance: AgentBrowserTabManager? = null

        @JvmStatic
        fun getInstance(context: Context): AgentBrowserTabManager {
            var created: AgentBrowserTabManager? = null
            val current: AgentBrowserTabManager
            synchronized(AgentBrowserTabManager::class.java) {
                val existing = instance
                if (existing == null || existing.destroyed) {
                    created = AgentBrowserTabManager(context)
                    instance = created
                }
                current = instance!!
            }
            created?.let { c -> c.runOnMainSync { c.initOffscreenHost() } }
            return current
        }

        @JvmStatic
        @Synchronized
        fun peekInstance(): AgentBrowserTabManager? {
            val cur = instance
            return if (cur != null && !cur.destroyed) cur else null
        }

        /** Internal singleton acquisition helper for pure-JVM lifecycle tests. */
        @JvmStatic
        internal fun getOrCreateForTest(): AgentBrowserTabManager {
            synchronized(AgentBrowserTabManager::class.java) {
                val existing = instance
                if (existing == null || existing.destroyed) {
                    instance = AgentBrowserTabManager()
                }
                return instance!!
            }
        }

        private fun shouldBlockNonWebUri(uri: Uri?): Boolean {
            if (uri == null) {
                return true
            }
            return !CdpJsonUtil.isAllowedAgentNavigationUrl(uri.toString())
        }

        private fun detachFromParent(wv: WebView) {
            val parent = wv.parent
            if (parent is ViewGroup) {
                parent.removeView(wv)
            }
        }
    }
}
