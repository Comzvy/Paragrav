package com.paragrav.browser

import com.paragrav.remote.RelayWebSocket
import com.paragrav.util.IoUtil
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.util.concurrent.CompletableFuture
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.ExecutorService
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference

/**
 * Bidirectional CDP WebSocket bridge between an external Puppeteer client and
 * Android WebView's `@webview_devtools_remote` socket.
 *
 * Synthesizes Chrome's Tab-Target hierarchy (`browser` -> virtual `"tab"` target
 * -> child `"page"` target) over Android WebView's flat `page`/`webview` targets,
 * normalizes `"webview"` target types to `"page"`, enforces strict URL allowlisting
 * (`http://`, `https://`, `about:blank`), and shims desktop `Target`/`Browser`
 * CDP methods omitted by Android WebView.
 */
object CdpWsInterceptor {

    private val PROTECTED_VAULT_BLOCKED_METHODS: Set<String> = setOf(
        "Runtime.evaluate",
        "Runtime.callFunctionOn",
        "Runtime.compileScript",
        "Runtime.runScript",
        "Debugger.evaluateOnCallFrame",
        "DOM.getDocument",
        "DOM.getOuterHTML",
        "DOM.setFileInputFiles",
        "DOMSnapshot.captureSnapshot",
        "DOMStorage.getDOMStorageItems",
        "IndexedDB.requestData",
        "Accessibility.getFullAXTree",
        "Page.captureScreenshot",
        "Page.captureSnapshot",
        "Page.printToPDF",
        "Page.startScreencast",
        "Page.addScriptToEvaluateOnNewDocument",
        "Page.handleFileChooser",
        "Page.navigateToHistoryEntry",
        "Input.dispatchKeyEvent",
        "Input.insertText",
        "Input.imeSetComposition",
        "Input.dispatchMouseEvent",
        "Input.dispatchTouchEvent",
        "Network.getCookies",
        "Network.getAllCookies",
        "Network.getResponseBody",
        "Fetch.getResponseBody",
        "Storage.getCookies",
    )

    private val BROWSER_SCOPE_VAULT_BLOCKED_METHODS: Set<String> = setOf(
        "Storage.getCookies",
        "Network.getAllCookies",
        "Network.getCookies",
    )

    interface TabActions {
        @Throws(IOException::class)
        fun createTarget(url: String): String
        fun closeTarget(targetId: String): Boolean
        fun activateTarget(targetId: String)
        fun getViewportSize(): IntArray
        fun resizeViewport(width: Int, height: Int)
    }

    private class TargetMeta(val pageId: String) {
        val tabId: String = "tab_$pageId"
        val tabSessionId: String = "tab_sess_$pageId"

        @Volatile
        var title: String = ""

        @Volatile
        var url: String = "about:blank"

        @Volatile
        var pageSessionId: String? = null

        @Volatile
        var pageCreatedEmitted: Boolean = false

        @Volatile
        var tabAttachedEmitted: Boolean = false

        @Volatile
        var pageAttachedEmitted: Boolean = false

        @Volatile
        var destroyedEmitted: Boolean = false
    }

    private class FallbackEntry(
        val method: String,
        val sessionId: String?,
    )

    private class BridgeState(
        val clientOut: OutputStream,
        val upstreamOut: OutputStream,
        val tabs: TabActions?,
    ) {
        val clientWriteLock = Any()
        val upstreamWriteLock = Any()
        val targetsByPageId = ConcurrentHashMap<String, TargetMeta>()
        val targetsByTabSession = ConcurrentHashMap<String, TargetMeta>()
        val targetsByPageSession = ConcurrentHashMap<String, TargetMeta>()
        val browserAutoAttach = AtomicBoolean(false)
        val internalIdSeq = AtomicInteger(900_000_000)
        val internalPending = ConcurrentHashMap<Int, CompletableFuture<String>>()
        val pendingFallbacks = ConcurrentHashMap<Int, FallbackEntry>()
    }

    @JvmStatic
    @Throws(IOException::class)
    fun bridgeBrowserWebSocket(
        clientIn: InputStream,
        clientOut: OutputStream,
        upstreamIn: InputStream,
        upstreamOut: OutputStream,
        tabs: TabActions?,
        executor: ExecutorService,
    ) {
        val state = BridgeState(clientOut, upstreamOut, tabs)
        val upstreamReaderFrame = RelayWebSocket.FrameReader(upstreamIn)
        val clientReaderFrame = RelayWebSocket.FrameReader(clientIn)

        val upstreamReader = try {
            executor.submit {
                try {
                    while (true) {
                        val frame = upstreamReaderFrame.readFrame() ?: break
                        when (frame.opcode) {
                            RelayWebSocket.OP_PING -> {
                                synchronized(state.upstreamWriteLock) {
                                    RelayWebSocket.writeMaskedFrame(upstreamOut, RelayWebSocket.OP_PONG, frame.payload)
                                }
                            }
                            RelayWebSocket.OP_CLOSE -> {
                                sendClientCloseQuietly(state)
                                break
                            }
                            RelayWebSocket.OP_TEXT -> handleUpstreamText(state, frame.text())
                            RelayWebSocket.OP_BINARY -> {
                                synchronized(state.clientWriteLock) {
                                    RelayWebSocket.writeBinaryFrame(clientOut, frame.payload)
                                }
                            }
                        }
                    }
                } catch (_: IOException) {
                } finally {
                    val closed = IOException("Upstream WebSocket closed")
                    for (fut in state.internalPending.values) {
                        fut.completeExceptionally(closed)
                    }
                    state.internalPending.clear()
                    IoUtil.closeQuietly(clientIn)
                    IoUtil.closeQuietly(clientOut)
                }
            }
        } catch (_: RejectedExecutionException) {
            IoUtil.closeQuietly(upstreamIn)
            IoUtil.closeQuietly(upstreamOut)
            IoUtil.closeQuietly(clientIn)
            IoUtil.closeQuietly(clientOut)
            return
        }

        try {
            while (true) {
                val frame = clientReaderFrame.readFrame() ?: break
                when (frame.opcode) {
                    RelayWebSocket.OP_PING -> {
                        synchronized(state.clientWriteLock) {
                            RelayWebSocket.writePongFrame(clientOut, frame.payload)
                        }
                    }
                    RelayWebSocket.OP_PONG -> Unit // No-op keepalive reply.
                    RelayWebSocket.OP_CLOSE -> {
                        synchronized(state.upstreamWriteLock) {
                            try {
                                RelayWebSocket.writeMaskedFrame(upstreamOut, RelayWebSocket.OP_CLOSE, frame.payload)
                            } catch (_: IOException) {
                            }
                        }
                        sendClientCloseQuietly(state)
                        break
                    }
                    RelayWebSocket.OP_BINARY -> {
                        synchronized(state.upstreamWriteLock) {
                            RelayWebSocket.writeMaskedFrame(upstreamOut, RelayWebSocket.OP_BINARY, frame.payload)
                        }
                    }
                    RelayWebSocket.OP_TEXT -> handleClientText(state, frame.text())
                }
            }
        } finally {
            IoUtil.closeQuietly(upstreamIn)
            IoUtil.closeQuietly(upstreamOut)
            upstreamReader.cancel(true)
        }
    }

    /**
     * Bridges a direct `/devtools/page/<id>` WebSocket session while enforcing the same
     * URL allowlist, password-manager vault protections, paste shortcut blocking, and
     * sensitive file-upload filtering as `/devtools/browser`.
     */
    @JvmStatic
    @Throws(IOException::class)
    fun bridgePageWebSocket(
        clientIn: InputStream,
        clientOut: OutputStream,
        upstreamIn: InputStream,
        upstreamOut: OutputStream,
        initialUrl: String?,
        executor: ExecutorService,
    ) {
        val state = BridgeState(clientOut, upstreamOut, null)
        val currentUrl = AtomicReference(initialUrl?.ifBlank { "about:blank" } ?: "about:blank")
        val upstreamReaderFrame = RelayWebSocket.FrameReader(upstreamIn)
        val clientReaderFrame = RelayWebSocket.FrameReader(clientIn)

        val upstreamReader = try {
            executor.submit {
                try {
                    while (true) {
                        val frame = upstreamReaderFrame.readFrame() ?: break
                        when (frame.opcode) {
                            RelayWebSocket.OP_PING -> {
                                synchronized(state.upstreamWriteLock) {
                                    RelayWebSocket.writeMaskedFrame(upstreamOut, RelayWebSocket.OP_PONG, frame.payload)
                                }
                            }
                            RelayWebSocket.OP_CLOSE -> {
                                sendClientCloseQuietly(state)
                                break
                            }
                            RelayWebSocket.OP_TEXT -> {
                                val text = frame.text()
                                updateTrackedPageUrlFromUpstreamEvent(text, currentUrl)
                                sendClientText(state, text)
                            }
                            RelayWebSocket.OP_BINARY -> {
                                synchronized(state.clientWriteLock) {
                                    RelayWebSocket.writeBinaryFrame(clientOut, frame.payload)
                                }
                            }
                        }
                    }
                } catch (_: IOException) {
                } finally {
                    IoUtil.closeQuietly(clientIn)
                    IoUtil.closeQuietly(clientOut)
                }
            }
        } catch (_: RejectedExecutionException) {
            IoUtil.closeQuietly(upstreamIn)
            IoUtil.closeQuietly(upstreamOut)
            IoUtil.closeQuietly(clientIn)
            IoUtil.closeQuietly(clientOut)
            return
        }

        try {
            while (true) {
                val frame = clientReaderFrame.readFrame() ?: break
                when (frame.opcode) {
                    RelayWebSocket.OP_PING -> {
                        synchronized(state.clientWriteLock) {
                            RelayWebSocket.writePongFrame(clientOut, frame.payload)
                        }
                    }
                    RelayWebSocket.OP_PONG -> Unit
                    RelayWebSocket.OP_CLOSE -> {
                        synchronized(state.upstreamWriteLock) {
                            try {
                                RelayWebSocket.writeMaskedFrame(upstreamOut, RelayWebSocket.OP_CLOSE, frame.payload)
                            } catch (_: IOException) {
                            }
                        }
                        sendClientCloseQuietly(state)
                        break
                    }
                    RelayWebSocket.OP_BINARY -> {
                        synchronized(state.upstreamWriteLock) {
                            RelayWebSocket.writeMaskedFrame(upstreamOut, RelayWebSocket.OP_BINARY, frame.payload)
                        }
                    }
                    RelayWebSocket.OP_TEXT -> handlePageClientText(state, currentUrl, frame.text())
                }
            }
        } finally {
            IoUtil.closeQuietly(upstreamIn)
            IoUtil.closeQuietly(upstreamOut)
            upstreamReader.cancel(true)
        }
    }

    private fun updateTrackedPageUrlFromUpstreamEvent(text: String, currentUrl: AtomicReference<String>) {
        val method = CdpJsonUtil.extractStringField(text, "method") ?: return
        val params = CdpJsonUtil.extractRawField(text, "params") ?: return
        when (method) {
            "Page.frameNavigated" -> {
                val frameObj = CdpJsonUtil.extractRawField(params, "frame") ?: return
                // Only update top-level frame URL (subframes have a non-empty parentId).
                val parentId = CdpJsonUtil.extractStringField(frameObj, "parentId")
                if (parentId.isNullOrEmpty()) {
                    val u = CdpJsonUtil.extractStringField(frameObj, "url")
                    if (!u.isNullOrEmpty()) currentUrl.set(u)
                }
            }
            "Page.navigatedWithinDocument" -> {
                val u = CdpJsonUtil.extractStringField(params, "url")
                if (!u.isNullOrEmpty()) currentUrl.set(u)
            }
            "Target.targetInfoChanged" -> {
                val info = CdpJsonUtil.extractRawField(params, "targetInfo") ?: return
                val u = CdpJsonUtil.extractStringField(info, "url")
                if (!u.isNullOrEmpty()) currentUrl.set(u)
            }
        }
    }

    @Throws(IOException::class)
    private fun handlePageClientText(
        state: BridgeState,
        currentUrl: AtomicReference<String>,
        text: String,
    ) {
        if (CdpJsonUtil.hasDuplicateKeys(text)) {
            val rawId = CdpJsonUtil.extractRawField(text, "id")
            if (rawId != null) {
                sendClientText(state, buildErrorJsonRawId(rawId, null, -32600, "Duplicate JSON keys are not permitted"))
            }
            return
        }
        val id = CdpJsonUtil.extractIntField(text, "id")
        val rawId = CdpJsonUtil.extractRawField(text, "id")
        val method = CdpJsonUtil.extractStringField(text, "method")
        if (method == null) {
            if (id == null && rawId == null) {
                sendUpstreamText(state, text)
            }
            return
        }
        if (rawId == null) {
            // Fail closed: never forward method calls lacking a JSON-RPC id.
            return
        }
        val sessionId = CdpJsonUtil.extractStringField(text, "sessionId")
        val paramsJson = CdpJsonUtil.extractRawField(text, "params")

        if ("Page.navigate" == method && paramsJson != null) {
            val navUrl = CdpJsonUtil.extractStringField(paramsJson, "url")
            if (navUrl != null) {
                if (CdpJsonUtil.isProtectedPasswordManagerUrl(navUrl)) {
                    sendClientText(
                        state,
                        buildErrorJsonRawId(rawId, sessionId, -32000, "Blocked access to protected password manager domain"),
                    )
                    return
                }
                if (!CdpJsonUtil.isAllowedNavigationUrl(navUrl)) {
                    sendClientText(state, buildErrorJsonRawId(rawId, sessionId, -32000, "Disallowed URL scheme"))
                    return
                }
                currentUrl.set(navUrl)
            }
        }
        if (CdpJsonUtil.isProtectedPasswordManagerUrl(currentUrl.get()) &&
            PROTECTED_VAULT_BLOCKED_METHODS.contains(method)
        ) {
            sendClientText(
                state,
                buildErrorJsonRawId(rawId, sessionId, -32000, "Blocked agent action on protected password manager domain"),
            )
            return
        }
        if ("Input.dispatchKeyEvent" == method && CdpJsonUtil.isBlockedAgentPasteKeyEvent(paramsJson)) {
            sendClientText(state, buildResultJsonRawId(rawId, sessionId, "{}"))
            return
        }
        if ("DOM.setFileInputFiles" == method && paramsJson != null) {
            val files = CdpJsonUtil.extractStringArrayField(paramsJson, "files")
            for (filePath in files) {
                if (CdpJsonUtil.isBlockedAgentUploadFilePath(filePath)) {
                    sendClientText(
                        state,
                        buildErrorJsonRawId(rawId, sessionId, -32000, "Blocked file upload for restricted path"),
                    )
                    return
                }
            }
        }
        sendUpstreamText(state, text)
    }

    @Throws(IOException::class)
    private fun handleClientText(state: BridgeState, text: String) {
        if (CdpJsonUtil.hasDuplicateKeys(text)) {
            val rawId = CdpJsonUtil.extractRawField(text, "id")
            if (rawId != null) {
                sendClientText(state, buildErrorJsonRawId(rawId, null, -32600, "Duplicate JSON keys are not permitted"))
            }
            return
        }
        val idObj = CdpJsonUtil.extractIntField(text, "id")
        val rawId = CdpJsonUtil.extractRawField(text, "id")
        val method = CdpJsonUtil.extractStringField(text, "method")
        if (method == null) {
            if (idObj == null && rawId == null) {
                sendUpstreamText(state, text)
            }
            return
        }
        if (idObj == null) {
            // Non-32-bit or non-integer id with a method must NEVER fail open past CDP guardrails.
            if (rawId != null) {
                val sessionId = CdpJsonUtil.extractStringField(text, "sessionId")
                sendClientText(state, buildErrorJsonRawId(rawId, sessionId, -32600, "Unsupported non-32-bit CDP request id"))
            }
            return
        }

        val id = idObj
        val sessionId = CdpJsonUtil.extractStringField(text, "sessionId")
        val paramsJson = CdpJsonUtil.extractRawField(text, "params")

        // 1. Virtual tab session commands (synthesized parent sessions for Puppeteer CdpPage)
        if (sessionId != null && state.targetsByTabSession.containsKey(sessionId)) {
            handleVirtualTabSessionCommand(state, id, sessionId, method)
            return
        }

        // 2. Window bounds commands (can arrive on browser OR page sessions)
        if ("Browser.getWindowForTarget" == method) {
            val vp = safeViewport(state.tabs)
            sendClientText(
                state,
                buildResultJson(id, sessionId, "{\"windowId\":1,\"bounds\":${boundsJson(vp[0], vp[1])}}"),
            )
            return
        }
        if ("Browser.getWindowBounds" == method) {
            val vp = safeViewport(state.tabs)
            sendClientText(
                state,
                buildResultJson(id, sessionId, "{\"bounds\":${boundsJson(vp[0], vp[1])}}"),
            )
            return
        }
        if ("Browser.setWindowBounds" == method) {
            if (paramsJson != null) {
                val boundsObj = CdpJsonUtil.extractRawField(paramsJson, "bounds")
                if (boundsObj != null) {
                    val vp = safeViewport(state.tabs)
                    val wObj = CdpJsonUtil.extractIntField(boundsObj, "width")
                    val hObj = CdpJsonUtil.extractIntField(boundsObj, "height")
                    val w = if (wObj != null && wObj > 0) wObj else vp[0]
                    val h = if (hObj != null && hObj > 0) hObj else vp[1]
                    state.tabs?.resizeViewport(w, h)
                }
            }
            sendClientText(state, buildResultJson(id, sessionId, "{}"))
            return
        }

        // 3. Browser-level commands (no sessionId)
        if (sessionId.isNullOrEmpty()) {
            when (method) {
                "Browser.close" -> {
                    sendClientText(state, buildResultJson(id, null, "{}"))
                    return
                }
                "Target.setDiscoverTargets" -> {
                    handleSetDiscoverTargets(state, id, paramsJson)
                    return
                }
                "Target.setAutoAttach" -> {
                    handleBrowserSetAutoAttach(state, id, paramsJson)
                    return
                }
                "Target.createTarget" -> {
                    handleCreateTarget(state, id, paramsJson)
                    return
                }
                "Target.closeTarget" -> {
                    handleCloseTarget(state, id, paramsJson)
                    return
                }
                "Target.activateTarget" -> {
                    val rawId = paramsJson?.let { CdpJsonUtil.extractStringField(it, "targetId") }
                    val meta = resolveTargetMeta(state, rawId)
                    val targetPageId = meta?.pageId ?: rawId
                    if (!targetPageId.isNullOrEmpty()) {
                        state.tabs?.activateTarget(targetPageId)
                    }
                    sendClientText(state, buildResultJson(id, null, "{}"))
                    return
                }
                "Target.getBrowserContexts" -> {
                    state.pendingFallbacks[idObj] = FallbackEntry("Target.getBrowserContexts", null)
                    sendUpstreamText(state, text)
                    return
                }
                "Target.getTargets" -> {
                    state.pendingFallbacks[idObj] = FallbackEntry("Target.getTargets", null)
                    sendUpstreamText(state, "{\"id\":$id,\"method\":\"Target.getTargets\",\"params\":{}}")
                    return
                }
                "Target.attachToTarget" -> {
                    if (paramsJson != null) {
                        val rawId = CdpJsonUtil.extractStringField(paramsJson, "targetId")
                        if (rawId != null && rawId.startsWith("tab_")) {
                            val meta = resolveTargetMeta(state, rawId)
                            if (meta != null) {
                                emitTabAttachedIfNeeded(state, meta)
                                sendClientText(
                                    state,
                                    buildResultJson(
                                        id,
                                        null,
                                        "{\"sessionId\":${CdpJsonUtil.escapeString(meta.tabSessionId)}}",
                                    ),
                                )
                                return
                            }
                        }
                    }
                }
            }
            if (BROWSER_SCOPE_VAULT_BLOCKED_METHODS.contains(method) && hasAnyProtectedVaultTarget(state)) {
                sendClientText(
                    state,
                    buildErrorJson(id, null, -32000, "Blocked cookie access while protected password manager domain is open"),
                )
                return
            }
            sendUpstreamText(state, text)
            return
        }

        // 4. Real page-session commands
        val pageMeta = state.targetsByPageSession[sessionId]
        if ("Target.setAutoAttach" == method) {
            state.pendingFallbacks[idObj] = FallbackEntry("Target.setAutoAttach", sessionId)
            val cleanReq = "{\"id\":$id" +
                ",\"sessionId\":${CdpJsonUtil.escapeString(sessionId)}" +
                ",\"method\":\"Target.setAutoAttach\"" +
                ",\"params\":{\"autoAttach\":true,\"waitForDebuggerOnStart\":false,\"flatten\":true}}"
            sendUpstreamText(state, cleanReq)
            return
        }
        if ("Page.bringToFront" == method && pageMeta != null) {
            state.tabs?.activateTarget(pageMeta.pageId)
            state.pendingFallbacks[idObj] = FallbackEntry("Page.bringToFront", sessionId)
            sendUpstreamText(state, text)
            return
        }
        if ("Page.navigate" == method && paramsJson != null) {
            val navUrl = CdpJsonUtil.extractStringField(paramsJson, "url")
            if (navUrl != null) {
                if (CdpJsonUtil.isProtectedPasswordManagerUrl(navUrl)) {
                    sendClientText(
                        state,
                        buildErrorJson(id, sessionId, -32000, "Blocked access to protected password manager domain"),
                    )
                    return
                }
                if (!CdpJsonUtil.isAllowedNavigationUrl(navUrl)) {
                    sendClientText(state, buildErrorJson(id, sessionId, -32000, "Disallowed URL scheme"))
                    return
                }
                if (pageMeta != null) {
                    pageMeta.url = navUrl
                }
            }
        }
        if (pageMeta != null &&
            CdpJsonUtil.isProtectedPasswordManagerUrl(pageMeta.url) &&
            PROTECTED_VAULT_BLOCKED_METHODS.contains(method)
        ) {
            sendClientText(
                state,
                buildErrorJson(id, sessionId, -32000, "Blocked agent action on protected password manager domain"),
            )
            return
        }
        if ("Input.dispatchKeyEvent" == method && CdpJsonUtil.isBlockedAgentPasteKeyEvent(paramsJson)) {
            sendClientText(state, buildResultJson(id, sessionId, "{}"))
            return
        }
        if ("DOM.setFileInputFiles" == method && paramsJson != null) {
            val files = CdpJsonUtil.extractStringArrayField(paramsJson, "files")
            for (filePath in files) {
                if (CdpJsonUtil.isBlockedAgentUploadFilePath(filePath)) {
                    sendClientText(
                        state,
                        buildErrorJson(id, sessionId, -32000, "Blocked file upload for restricted path"),
                    )
                    return
                }
            }
        }

        sendUpstreamText(state, text)
    }

    @Throws(IOException::class)
    private fun handleVirtualTabSessionCommand(
        state: BridgeState,
        id: Int,
        tabSessionId: String,
        method: String,
    ) {
        val meta = state.targetsByTabSession[tabSessionId]
        if (meta == null) {
            sendClientText(state, buildErrorJson(id, tabSessionId, -32000, "Tab session closed"))
            return
        }
        if ("Target.setAutoAttach" == method) {
            if (meta.pageSessionId.isNullOrEmpty()) {
                try {
                    val resp = sendInternalRequest(
                        state,
                        "Target.attachToTarget",
                        "{\"targetId\":${CdpJsonUtil.escapeString(meta.pageId)},\"flatten\":true}",
                        null,
                    )
                    val resObj = CdpJsonUtil.extractRawField(resp, "result")
                    val pageSid = resObj?.let { CdpJsonUtil.extractStringField(it, "sessionId") }
                    if (pageSid.isNullOrEmpty()) {
                        sendClientText(
                            state,
                            buildErrorJson(id, tabSessionId, -32000, "Target.attachToTarget returned no sessionId"),
                        )
                        return
                    }
                    meta.pageSessionId = pageSid
                    state.targetsByPageSession[pageSid] = meta
                } catch (e: Exception) {
                    sendClientText(
                        state,
                        buildErrorJson(id, tabSessionId, -32000, e.message ?: "attachToTarget failed"),
                    )
                    return
                }
            }
            var emitPageAttach = false
            synchronized(meta) {
                if (!meta.pageAttachedEmitted && meta.pageSessionId != null) {
                    meta.pageAttachedEmitted = true
                    emitPageAttach = true
                }
            }
            if (emitPageAttach) {
                val ev = "{\"method\":\"Target.attachedToTarget\"" +
                    ",\"sessionId\":${CdpJsonUtil.escapeString(meta.tabSessionId)}" +
                    ",\"params\":{\"sessionId\":${CdpJsonUtil.escapeString(meta.pageSessionId)}" +
                    ",\"targetInfo\":${pageTargetInfoJson(meta, true)}" +
                    ",\"waitingForDebugger\":false}}"
                sendClientText(state, ev)
            }
            sendClientText(state, buildResultJson(id, tabSessionId, "{}"))
            return
        }
        if ("Target.getTargetInfo" == method) {
            sendClientText(
                state,
                buildResultJson(id, tabSessionId, "{\"targetInfo\":${tabTargetInfoJson(meta, true)}}"),
            )
            return
        }
        sendClientText(state, buildResultJson(id, tabSessionId, "{}"))
    }

    @Throws(IOException::class)
    private fun handleSetDiscoverTargets(state: BridgeState, id: Int, paramsJson: String?) {
        var discover = true
        if (paramsJson != null) {
            CdpJsonUtil.extractBooleanField(paramsJson, "discover")?.let { discover = it }
        }
        try {
            sendInternalRequest(state, "Target.setDiscoverTargets", "{\"discover\":$discover}", null)
        } catch (_: IOException) {
        }
        if (discover) {
            refreshTargetsFromUpstream(state)
            for (meta in state.targetsByPageId.values) {
                emitPageTargetCreatedIfNeeded(state, meta)
            }
        }
        sendClientText(state, buildResultJson(id, null, "{}"))
    }

    @Throws(IOException::class)
    private fun handleBrowserSetAutoAttach(state: BridgeState, id: Int, paramsJson: String?) {
        var autoAttach = true
        if (paramsJson != null) {
            CdpJsonUtil.extractBooleanField(paramsJson, "autoAttach")?.let { autoAttach = it }
        }
        state.browserAutoAttach.set(autoAttach)
        if (autoAttach) {
            refreshTargetsFromUpstream(state)
            for (meta in state.targetsByPageId.values) {
                emitTabAttachedIfNeeded(state, meta)
            }
        }
        sendClientText(state, buildResultJson(id, null, "{}"))
    }

    @Throws(IOException::class)
    private fun handleCreateTarget(state: BridgeState, id: Int, paramsJson: String?) {
        val rawUrl = paramsJson?.let { CdpJsonUtil.extractStringField(it, "url") }
        val url = if (rawUrl.isNullOrBlank()) "about:blank" else rawUrl.trim()
        if (CdpJsonUtil.isProtectedPasswordManagerUrl(url)) {
            sendClientText(
                state,
                buildErrorJson(id, null, -32000, "Blocked access to protected password manager domain"),
            )
            return
        }
        if (!CdpJsonUtil.isAllowedNavigationUrl(url)) {
            sendClientText(state, buildErrorJson(id, null, -32000, "Disallowed URL scheme"))
            return
        }
        try {
            val tabs = state.tabs ?: throw IOException("TabActions unavailable")
            val pageId = tabs.createTarget(url)
            val meta = ensureTargetMeta(state, pageId, "", url)
            emitPageTargetCreatedIfNeeded(state, meta)
            if (state.browserAutoAttach.get()) {
                emitTabAttachedIfNeeded(state, meta)
            }
            sendClientText(
                state,
                buildResultJson(id, null, "{\"targetId\":${CdpJsonUtil.escapeString(pageId)}}"),
            )
        } catch (e: Exception) {
            sendClientText(
                state,
                buildErrorJson(id, null, -32000, e.message ?: "Target.createTarget failed"),
            )
        }
    }

    @Throws(IOException::class)
    private fun handleCloseTarget(state: BridgeState, id: Int, paramsJson: String?) {
        val rawId = paramsJson?.let { CdpJsonUtil.extractStringField(it, "targetId") }
        val meta = resolveTargetMeta(state, rawId)
        val pageId = meta?.pageId ?: rawId
        val ok = !pageId.isNullOrEmpty() && (state.tabs?.closeTarget(pageId) == true)
        if (ok && meta != null) {
            emitTargetDestroyedSequence(state, meta)
        }
        sendClientText(state, buildResultJson(id, null, "{\"success\":$ok}"))
    }

    @Throws(IOException::class)
    private fun handleUpstreamText(state: BridgeState, text: String) {
        val idObj = CdpJsonUtil.extractIntField(text, "id")
        if (idObj != null) {
            val internalFut = state.internalPending.remove(idObj)
            if (internalFut != null) {
                internalFut.complete(text)
                return
            }
            val fb = state.pendingFallbacks.remove(idObj)
            if (fb != null) {
                if ("Target.getTargets" == fb.method) {
                    sendClientText(state, CdpJsonUtil.normalizeWebViewTypeInJson(text) ?: text)
                    return
                }
                if (CdpJsonUtil.hasTopLevelKey(text, "error")) {
                    if ("Target.getBrowserContexts" == fb.method) {
                        sendClientText(state, buildResultJson(idObj, null, "{\"browserContextIds\":[]}"))
                        return
                    }
                    sendClientText(state, buildResultJson(idObj, fb.sessionId, "{}"))
                    return
                }
            }
            // Do not blindly rewrite "type":"webview" inside non-Target responses (e.g. Runtime.evaluate).
            sendClientText(state, text)
            return
        }

        val method = CdpJsonUtil.extractStringField(text, "method")
        val topSessionId = CdpJsonUtil.extractStringField(text, "sessionId")
        val paramsJson = CdpJsonUtil.extractRawField(text, "params")

        if ("Target.attachedToTarget" == method && topSessionId.isNullOrEmpty() && paramsJson != null) {
            val targetInfo = CdpJsonUtil.extractRawField(paramsJson, "targetInfo")
            val rawType = targetInfo?.let { CdpJsonUtil.extractStringField(it, "type") }
            if (isPageLikeType(rawType)) {
                val pid = CdpJsonUtil.extractStringField(targetInfo, "targetId")
                val sid = CdpJsonUtil.extractStringField(paramsJson, "sessionId")
                if (!pid.isNullOrEmpty() && !sid.isNullOrEmpty()) {
                    val meta = ensureTargetMeta(
                        state,
                        pid,
                        CdpJsonUtil.extractStringField(targetInfo, "title"),
                        CdpJsonUtil.extractStringField(targetInfo, "url"),
                    )
                    meta.pageSessionId = sid
                    state.targetsByPageSession[sid] = meta
                }
                return
            }
        }

        if (("Target.targetCreated" == method || "Target.targetInfoChanged" == method) && paramsJson != null) {
            val targetInfo = CdpJsonUtil.extractRawField(paramsJson, "targetInfo")
            if (targetInfo != null) {
                val rawType = CdpJsonUtil.extractStringField(targetInfo, "type")
                val pid = CdpJsonUtil.extractStringField(targetInfo, "targetId")
                if (isPageLikeType(rawType) && !pid.isNullOrEmpty()) {
                    val title = CdpJsonUtil.extractStringField(targetInfo, "title")
                    val url = CdpJsonUtil.extractStringField(targetInfo, "url")
                    val meta = ensureTargetMeta(state, pid, title, url)
                    if ("Target.targetCreated" == method) {
                        emitPageTargetCreatedIfNeeded(state, meta)
                        if (state.browserAutoAttach.get()) {
                            emitTabAttachedIfNeeded(state, meta)
                        }
                        return
                    }
                    sendClientText(state, CdpJsonUtil.normalizeWebViewTypeInJson(text) ?: text)
                    return
                }
            }
        }

        if ("Target.targetDestroyed" == method && paramsJson != null) {
            val pid = CdpJsonUtil.extractStringField(paramsJson, "targetId")
            val meta = if (pid != null) state.targetsByPageId[pid] else null
            if (meta != null) {
                emitTargetDestroyedSequence(state, meta)
                return
            }
        }

        if (!topSessionId.isNullOrEmpty() && paramsJson != null) {
            val pageMeta = state.targetsByPageSession[topSessionId]
            if (pageMeta != null) {
                when (method) {
                    "Page.frameNavigated" -> {
                        val frameObj = CdpJsonUtil.extractRawField(paramsJson, "frame")
                        val parentId = frameObj?.let { CdpJsonUtil.extractStringField(it, "parentId") }
                        if (parentId.isNullOrEmpty()) {
                            val navUrl = frameObj?.let { CdpJsonUtil.extractStringField(it, "url") }
                            if (!navUrl.isNullOrEmpty()) {
                                pageMeta.url = navUrl
                            }
                        }
                    }
                    "Page.navigatedWithinDocument" -> {
                        val navUrl = CdpJsonUtil.extractStringField(paramsJson, "url")
                        if (!navUrl.isNullOrEmpty()) {
                            pageMeta.url = navUrl
                        }
                    }
                }
            }
        }

        if (method != null && method.startsWith("Target.")) {
            sendClientText(state, CdpJsonUtil.normalizeWebViewTypeInJson(text) ?: text)
        } else {
            sendClientText(state, text)
        }
    }

    private fun refreshTargetsFromUpstream(state: BridgeState) {
        try {
            val resp = sendInternalRequest(state, "Target.getTargets", "{}", null)
            val res = CdpJsonUtil.extractRawField(resp, "result")
            val arr = res?.let { CdpJsonUtil.extractRawField(it, "targetInfos") }
            val objs = CdpJsonUtil.splitTopLevelArrayObjects(arr)
            for (info in objs) {
                val rawType = CdpJsonUtil.extractStringField(info, "type")
                if (!isPageLikeType(rawType)) {
                    continue
                }
                val pid = CdpJsonUtil.extractStringField(info, "targetId")
                if (pid.isNullOrEmpty()) {
                    continue
                }
                ensureTargetMeta(
                    state,
                    pid,
                    CdpJsonUtil.extractStringField(info, "title"),
                    CdpJsonUtil.extractStringField(info, "url"),
                )
            }
        } catch (_: IOException) {
        }
    }

    @Throws(IOException::class)
    private fun sendInternalRequest(
        state: BridgeState,
        method: String,
        paramsJson: String?,
        sessionId: String?,
    ): String {
        val reqId = state.internalIdSeq.incrementAndGet()
        val fut = CompletableFuture<String>()
        state.internalPending[reqId] = fut

        val sb = StringBuilder()
        sb.append("{\"id\":").append(reqId)
        if (!sessionId.isNullOrEmpty()) {
            sb.append(",\"sessionId\":").append(CdpJsonUtil.escapeString(sessionId))
        }
        sb.append(",\"method\":").append(CdpJsonUtil.escapeString(method))
        sb.append(",\"params\":").append(paramsJson ?: "{}").append('}')

        return try {
            sendUpstreamText(state, sb.toString())
            fut.get(3, TimeUnit.SECONDS)
        } catch (e: Exception) {
            state.internalPending.remove(reqId)
            throw IOException("Internal CDP call failed for $method", e)
        }
    }

    @Throws(IOException::class)
    private fun emitPageTargetCreatedIfNeeded(state: BridgeState, meta: TargetMeta) {
        var shouldEmit = false
        synchronized(meta) {
            if (!meta.pageCreatedEmitted) {
                meta.pageCreatedEmitted = true
                shouldEmit = true
            }
        }
        if (shouldEmit) {
            sendClientText(
                state,
                "{\"method\":\"Target.targetCreated\",\"params\":{\"targetInfo\":${pageTargetInfoJson(meta, meta.pageSessionId != null)}}}",
            )
        }
    }

    @Throws(IOException::class)
    private fun emitTabAttachedIfNeeded(state: BridgeState, meta: TargetMeta) {
        var shouldEmit = false
        synchronized(meta) {
            if (!meta.tabAttachedEmitted) {
                meta.tabAttachedEmitted = true
                shouldEmit = true
            }
        }
        if (shouldEmit) {
            state.targetsByTabSession[meta.tabSessionId] = meta
            val ev = "{\"method\":\"Target.attachedToTarget\"" +
                ",\"params\":{\"sessionId\":${CdpJsonUtil.escapeString(meta.tabSessionId)}" +
                ",\"targetInfo\":${tabTargetInfoJson(meta, true)}" +
                ",\"waitingForDebugger\":false}}"
            sendClientText(state, ev)
        }
    }

    @Throws(IOException::class)
    private fun emitTargetDestroyedSequence(state: BridgeState, meta: TargetMeta) {
        var shouldEmit = false
        synchronized(meta) {
            if (!meta.destroyedEmitted) {
                meta.destroyedEmitted = true
                shouldEmit = true
            }
        }
        if (!shouldEmit) {
            return
        }
        state.targetsByPageId.remove(meta.pageId)
        state.targetsByTabSession.remove(meta.tabSessionId)
        val pageSid = meta.pageSessionId
        if (pageSid != null) {
            state.targetsByPageSession.remove(pageSid)
        }

        if (meta.pageAttachedEmitted && pageSid != null) {
            sendClientText(
                state,
                "{\"method\":\"Target.detachedFromTarget\"" +
                    ",\"sessionId\":${CdpJsonUtil.escapeString(meta.tabSessionId)}" +
                    ",\"params\":{\"sessionId\":${CdpJsonUtil.escapeString(pageSid)}" +
                    ",\"targetId\":${CdpJsonUtil.escapeString(meta.pageId)}}}",
            )
        }
        if (meta.tabAttachedEmitted) {
            sendClientText(
                state,
                "{\"method\":\"Target.detachedFromTarget\"" +
                    ",\"params\":{\"sessionId\":${CdpJsonUtil.escapeString(meta.tabSessionId)}" +
                    ",\"targetId\":${CdpJsonUtil.escapeString(meta.tabId)}}}",
            )
            sendClientText(
                state,
                "{\"method\":\"Target.targetDestroyed\"" +
                    ",\"params\":{\"targetId\":${CdpJsonUtil.escapeString(meta.tabId)}}}",
            )
        }
        sendClientText(
            state,
            "{\"method\":\"Target.targetDestroyed\"" +
                ",\"params\":{\"targetId\":${CdpJsonUtil.escapeString(meta.pageId)}}}",
        )
    }

    private fun ensureTargetMeta(
        state: BridgeState,
        pageId: String,
        title: String?,
        url: String?,
    ): TargetMeta {
        val existing = state.targetsByPageId[pageId]
        val meta = if (existing != null) {
            existing
        } else {
            val created = TargetMeta(pageId)
            state.targetsByPageId.putIfAbsent(pageId, created) ?: created
        }
        if (title != null) {
            meta.title = title
        }
        if (!url.isNullOrEmpty()) {
            meta.url = url
        } else if (meta.url.isEmpty()) {
            meta.url = "about:blank"
        }
        return meta
    }

    private fun resolveTargetMeta(state: BridgeState, rawTargetId: String?): TargetMeta? {
        if (rawTargetId.isNullOrEmpty()) {
            return null
        }
        state.targetsByPageId[rawTargetId]?.let { return it }
        if (rawTargetId.startsWith("tab_")) {
            return state.targetsByPageId[rawTargetId.substring("tab_".length)]
        }
        return null
    }

    private fun isPageLikeType(type: String?): Boolean = "page" == type || "webview" == type

    private fun pageTargetInfoJson(meta: TargetMeta, attached: Boolean): String =
        targetInfoJson(meta.pageId, "page", meta.title, meta.url, attached)

    private fun tabTargetInfoJson(meta: TargetMeta, attached: Boolean): String =
        targetInfoJson(meta.tabId, "tab", meta.title, meta.url, attached)

    private fun targetInfoJson(
        id: String,
        type: String,
        title: String?,
        url: String?,
        attached: Boolean,
    ): String {
        val safeUrl = if (url.isNullOrEmpty()) "about:blank" else url
        val safeTitle = title ?: ""
        return "{\"targetId\":${CdpJsonUtil.escapeString(id)}" +
            ",\"type\":${CdpJsonUtil.escapeString(type)}" +
            ",\"title\":${CdpJsonUtil.escapeString(safeTitle)}" +
            ",\"url\":${CdpJsonUtil.escapeString(safeUrl)}" +
            ",\"attached\":$attached" +
            ",\"canAccessOpener\":false}"
    }

    @Throws(IOException::class)
    private fun sendClientText(state: BridgeState, text: String) {
        synchronized(state.clientWriteLock) {
            RelayWebSocket.writeTextFrame(state.clientOut, text)
        }
    }

    @Throws(IOException::class)
    private fun sendUpstreamText(state: BridgeState, text: String) {
        synchronized(state.upstreamWriteLock) {
            RelayWebSocket.writeMaskedTextFrame(state.upstreamOut, text)
        }
    }

    private fun sendClientCloseQuietly(state: BridgeState) {
        synchronized(state.clientWriteLock) {
            try {
                RelayWebSocket.writeCloseFrame(state.clientOut, 1000, "")
            } catch (_: IOException) {
            }
        }
    }

    private fun safeViewport(tabs: TabActions?): IntArray {
        val vp = tabs?.getViewportSize()
        if (vp == null || vp.size < 2 || vp[0] <= 0 || vp[1] <= 0) {
            return intArrayOf(1280, 720)
        }
        return vp
    }

    private fun boundsJson(width: Int, height: Int): String =
        "{\"left\":0,\"top\":0,\"width\":$width,\"height\":$height,\"windowState\":\"normal\"}"

    private fun hasAnyProtectedVaultTarget(state: BridgeState): Boolean =
        state.targetsByPageId.values.any { CdpJsonUtil.isProtectedPasswordManagerUrl(it.url) }

    private fun sanitizeRawJsonId(rawId: String): String {
        val t = rawId.trim()
        if (t.isEmpty() || t.length > 128) return "null"
        if (t.startsWith("\"") && t.endsWith("\"") && t.length >= 2) {
            val inner = t.substring(1, t.length - 1)
            return CdpJsonUtil.escapeString(inner)
        }
        var validNum = true
        for (i in 0 until t.length) {
            val c = t[i]
            if (c !in '0'..'9' && c != '-' && c != '+' && c != '.' && c != 'e' && c != 'E') {
                validNum = false
                break
            }
        }
        return if (validNum && (t[0] in '0'..'9' || t[0] == '-')) t else "null"
    }

    private fun buildResultJsonRawId(rawId: String, sessionId: String?, resultJson: String): String {
        val sb = StringBuilder()
        sb.append("{\"id\":").append(sanitizeRawJsonId(rawId))
        if (!sessionId.isNullOrEmpty()) {
            sb.append(",\"sessionId\":").append(CdpJsonUtil.escapeString(sessionId))
        }
        sb.append(",\"result\":").append(resultJson).append('}')
        return sb.toString()
    }

    private fun buildErrorJsonRawId(rawId: String, sessionId: String?, code: Int, message: String): String {
        val sb = StringBuilder()
        sb.append("{\"id\":").append(sanitizeRawJsonId(rawId))
        if (!sessionId.isNullOrEmpty()) {
            sb.append(",\"sessionId\":").append(CdpJsonUtil.escapeString(sessionId))
        }
        sb.append(",\"error\":{\"code\":").append(code)
            .append(",\"message\":").append(CdpJsonUtil.escapeString(message)).append("}}")
        return sb.toString()
    }

    private fun buildResultJson(id: Int, sessionId: String?, resultJson: String): String {
        val sb = StringBuilder()
        sb.append("{\"id\":").append(id)
        if (!sessionId.isNullOrEmpty()) {
            sb.append(",\"sessionId\":").append(CdpJsonUtil.escapeString(sessionId))
        }
        sb.append(",\"result\":").append(resultJson).append('}')
        return sb.toString()
    }

    private fun buildErrorJson(id: Int, sessionId: String?, code: Int, message: String): String {
        val sb = StringBuilder()
        sb.append("{\"id\":").append(id)
        if (!sessionId.isNullOrEmpty()) {
            sb.append(",\"sessionId\":").append(CdpJsonUtil.escapeString(sessionId))
        }
        sb.append(",\"error\":{\"code\":").append(code)
            .append(",\"message\":").append(CdpJsonUtil.escapeString(message)).append("}}")
        return sb.toString()
    }
}
