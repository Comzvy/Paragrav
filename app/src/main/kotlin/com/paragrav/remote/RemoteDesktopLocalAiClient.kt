package com.paragrav.remote

import android.util.Log
import org.json.JSONObject
import java.nio.charset.StandardCharsets
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicLong

/**
 * Authenticated Remote Desktop Local AI & Ambient Theme RPC client.
 *
 * Communicates with Paragrav Desktop's zero-new-port scratch IPC channel
 * (`paragrav-desktop-localai-state.json`, `paragrav-desktop-localai-cmd.json`,
 * `paragrav-desktop-localai-res.json`) over the authenticated Remote Control Relay
 * (`ReadFile` / `WriteFile`), enforcing a strict client-side action allowlist,
 * payload size cap, per-command serialization, and requestId correlation.
 */
class RemoteDesktopLocalAiClient internal constructor(
    private val rpcInvoker: RemoteDesktopAiConfigClient.RelayRpcInvoker?,
    private val aiConfigClient: RemoteDesktopAiConfigClient,
    private val callback: Callback?,
    private val initialPollDelayMs: Long = DEFAULT_INITIAL_POLL_DELAY_MS,
    private val pollIntervalMs: Long = DEFAULT_POLL_INTERVAL_MS,
    private val commandTimeoutMs: Long = DEFAULT_COMMAND_TIMEOUT_MS,
    private val queryTimeoutMs: Long = DEFAULT_QUERY_TIMEOUT_MS,
) {

    interface Callback {
        fun getConnectedDesktopUuid(): String
        fun onDesktopLocalAiStateChanged(stateJson: String)
        fun onDesktopLocalAiResult(requestId: String, resultJson: String)
        fun onDesktopAmbientThemeSynced(ambientThemeJson: String) {}
        fun onDesktopLocalAiByokSynced() {}
    }

    private data class CachedLocalAiState(
        val targetUuid: String,
        val capable: Boolean,
        val rawStateJson: String?,
        val ambientThemeJson: String?,
        val byokLocalEnabledJson: String?,
        val byokLocalProfileEnabled: Boolean,
        val error: String,
        val updatedAtMs: Long,
    )

    constructor(
        relayClient: RemoteRelayClient?,
        aiConfigClient: RemoteDesktopAiConfigClient,
        callback: Callback?,
    ) : this(
        rpcInvoker = if (relayClient != null) {
            object : RemoteDesktopAiConfigClient.RelayRpcInvoker {
                override fun proxyUnary(
                    targetUuid: String,
                    rpcPath: String,
                    headers: Map<String, String>,
                    body: ByteArray,
                    timeoutMs: Int,
                ): RemoteRelayClient.UnaryResult =
                    relayClient.proxyCommandWithTimeout(targetUuid, rpcPath, headers, body, timeoutMs)
            }
        } else {
            null
        },
        aiConfigClient = aiConfigClient,
        callback = callback,
    )

    private val stateLock = Any()
    private val cmdLock = Any()
    private val sessionGen = AtomicLong(0L)
    private val cmdSeq = AtomicLong(0L)

    @Volatile
    private var cachedState: CachedLocalAiState? = null

    @Volatile
    private var destroyed: Boolean = false

    private val executor: ThreadPoolExecutor = ThreadPoolExecutor(
        2,
        4,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(32),
        RelayCodec.namedDaemonFactory("AgyRemoteLocalAi"),
    ).apply { allowCoreThreadTimeOut(true) }

    /** Returns the cached Desktop Local AI snapshot synchronously (never blocks). */
    fun getCachedStateJson(): String {
        val uuid = callback?.getConnectedDesktopUuid()?.trim() ?: ""
        val snap = synchronized(stateLock) { cachedState }
        if (snap == null || (uuid.isNotEmpty() && snap.targetUuid != uuid)) {
            val desc = if (uuid.isNotEmpty()) aiConfigClient.getCachedDescriptor(uuid) else null
            return buildStateEnvelopeJson(
                ok = true,
                loaded = false,
                capable = desc?.localAiCapable ?: true,
                rawStateJson = null,
                ambientThemeJson = desc?.ambientThemeJson,
                byokLocalEnabledJson = null,
                byokLocalProfileEnabled = false,
                error = "",
            )
        }
        return buildStateEnvelopeJson(
            ok = true,
            loaded = true,
            capable = snap.capable,
            rawStateJson = snap.rawStateJson,
            ambientThemeJson = snap.ambientThemeJson,
            byokLocalEnabledJson = snap.byokLocalEnabledJson,
            byokLocalProfileEnabled = snap.byokLocalProfileEnabled,
            error = snap.error,
        )
    }

    /** Clears all cached session state on disconnect, desktop switch, or destroy. */
    fun clearSession() {
        sessionGen.incrementAndGet()
        synchronized(stateLock) {
            cachedState = null
        }
    }

    fun destroy() {
        destroyed = true
        clearSession()
        try {
            executor.shutdownNow()
        } catch (_: Throwable) {
        }
    }

    /** Preloads Desktop Local AI state asynchronously after connecting to Desktop. */
    fun preloadForDesktop(targetUuid: String?) {
        val uuid = targetUuid?.trim() ?: ""
        if (destroyed || uuid.isEmpty()) return
        val gen = sessionGen.get()
        submitAsync {
            if (destroyed || sessionGen.get() != gen) return@submitAsync
            val res = loadStateSync(uuid)
            if (destroyed || sessionGen.get() != gen) return@submitAsync
            val curUuid = callback?.getConnectedDesktopUuid()?.trim() ?: ""
            if (curUuid.isNotEmpty() && curUuid != uuid) return@submitAsync
            callback?.onDesktopLocalAiStateChanged(res)
        }
    }

    /** Executes an allowlisted Local AI or Ambient Theme request asynchronously. */
    fun invokeAsync(requestId: String?, requestJson: String?) {
        val reqId = requestId ?: ""
        val uuid = callback?.getConnectedDesktopUuid()?.trim() ?: ""
        if (destroyed || uuid.isEmpty()) {
            callback?.onDesktopLocalAiResult(
                reqId,
                buildErrorJson("", "No Remote Desktop workspace is currently connected.", false),
            )
            return
        }
        val gen = sessionGen.get()
        submitAsync {
            val res = invokeCommandSync(uuid, requestJson)
            if (destroyed || sessionGen.get() != gen) return@submitAsync
            callback?.onDesktopLocalAiResult(reqId, res)
        }
    }

    /** Synchronous state load from Desktop's `paragrav-desktop-localai-state.json`. */
    internal fun loadStateSync(targetUuid: String, forceRediscover: Boolean = false): String {
        val invoker = rpcInvoker ?: return buildErrorJson("loadState", "Remote relay client unavailable.", false)
        val uuid = targetUuid.trim()
        if (uuid.isEmpty()) {
            return buildErrorJson("loadState", "No Remote Desktop workspace is currently connected.", false)
        }
        val startGen = sessionGen.get()

        val desc = aiConfigClient.ensureDescriptorSync(uuid, forceRediscover)
        if (desc == null || !desc.localAiCapable) {
            val unsupported = CachedLocalAiState(
                targetUuid = uuid,
                capable = false,
                rawStateJson = null,
                ambientThemeJson = desc?.ambientThemeJson,
                byokLocalEnabledJson = null,
                byokLocalProfileEnabled = false,
                error = UNSUPPORTED_LOCAL_AI_MSG,
                updatedAtMs = System.currentTimeMillis(),
            )
            synchronized(stateLock) {
                if (sessionGen.get() == startGen) {
                    cachedState = unsupported
                }
            }
            return buildStateEnvelopeJson(
                ok = true,
                loaded = true,
                capable = false,
                rawStateJson = null,
                ambientThemeJson = desc?.ambientThemeJson,
                byokLocalEnabledJson = null,
                byokLocalProfileEnabled = false,
                error = UNSUPPORTED_LOCAL_AI_MSG,
            )
        }

        val stateUri = RemoteByokCoordinator.toFileUri(desc.localAiStatePath, desc.isWindows)
        val readRes = aiConfigClient.readRemoteFileBytes(invoker, uuid, stateUri)
        if (readRes.notFound) {
            // Desktop hasn't written state snapshot yet — ask Desktop to publish via `status`.
            return invokeCommandSync(uuid, "{\"action\":\"status\",\"params\":{}}")
        }
        if (readRes.error != null) {
            return buildErrorJson("loadState", "Failed to read Desktop Local AI state: ${readRes.error}", true)
        }
        val rawText = String(readRes.bytes, StandardCharsets.UTF_8).trim()
        if (rawText.isEmpty()) {
            return buildErrorJson("loadState", "Desktop Local AI state snapshot is empty.", true)
        }
        val root = try {
            JSONObject(rawText)
        } catch (_: Throwable) {
            return buildErrorJson("loadState", "Malformed Desktop Local AI state snapshot.", true)
        }

        val innerStateObj = root.optJSONObject("state") ?: root
        val ambientJson = RemoteDesktopAiConfigClient.parseNormalizedAmbientThemeJson(
            root.optJSONObject("ambientTheme"),
        ) ?: desc.ambientThemeJson
        val byokMapObj = root.optJSONObject("byokLocalEnabled")
        val byokProfileEn = root.optBoolean("byokLocalProfileEnabled", false)

        val next = CachedLocalAiState(
            targetUuid = uuid,
            capable = true,
            rawStateJson = innerStateObj.toString(),
            ambientThemeJson = ambientJson,
            byokLocalEnabledJson = byokMapObj?.toString(),
            byokLocalProfileEnabled = byokProfileEn,
            error = "",
            updatedAtMs = System.currentTimeMillis(),
        )
        synchronized(stateLock) {
            if (sessionGen.get() == startGen) {
                cachedState = next
            }
        }
        if (ambientJson != null) {
            aiConfigClient.updateCachedAmbientTheme(uuid, ambientJson)
            callback?.onDesktopAmbientThemeSynced(ambientJson)
        }
        return buildStateEnvelopeJson(
            ok = true,
            loaded = true,
            capable = true,
            rawStateJson = next.rawStateJson,
            ambientThemeJson = next.ambientThemeJson,
            byokLocalEnabledJson = next.byokLocalEnabledJson,
            byokLocalProfileEnabled = next.byokLocalProfileEnabled,
            error = "",
        )
    }

    /**
     * Synchronously validates and executes one allowlisted Local AI or Ambient Theme
     * command over `WriteFile(cmd.json)` -> polled `ReadFile(res.json)` matching `requestId`.
     */
    internal fun invokeCommandSync(targetUuid: String, rawRequestJson: String?): String {
        val invoker = rpcInvoker ?: return buildErrorJson("", "Remote relay client unavailable.", false)
        val uuid = targetUuid.trim()
        if (uuid.isEmpty()) {
            return buildErrorJson("", "No Remote Desktop workspace is currently connected.", false)
        }
        val trimmed = rawRequestJson?.trim() ?: ""
        if (trimmed.isEmpty()) {
            return buildErrorJson("", "Empty remote Local AI request.", true)
        }
        if (trimmed.toByteArray(StandardCharsets.UTF_8).size > MAX_COMMAND_BYTES) {
            return buildErrorJson("", "Remote Local AI request exceeds 64 KiB size limit.", true)
        }

        val reqObj = try {
            JSONObject(trimmed)
        } catch (_: Throwable) {
            return buildErrorJson("", "Malformed remote Local AI request JSON.", true)
        }
        val action = reqObj.optString("action", "").trim()
        if (action == "loadState") {
            val force = reqObj.optJSONObject("params")?.optBoolean("force", false) ?: false
            return loadStateSync(uuid, forceRediscover = force)
        }
        if (!ALLOWED_ACTIONS.contains(action)) {
            return buildErrorJson(action, "Unsupported remote Local AI action: $action", true)
        }

        val startGen = sessionGen.get()
        val desc = aiConfigClient.ensureDescriptorSync(uuid)
        if (desc == null || !desc.localAiCapable) {
            return buildErrorJson(action, UNSUPPORTED_LOCAL_AI_MSG, false)
        }

        val paramsObj = reqObj.optJSONObject("params") ?: JSONObject()
        val rpcReqId = "rlai_${System.currentTimeMillis()}_${cmdSeq.incrementAndGet()}_${RelayCodec.randomHex(4)}"
        val cmdPayload = JSONObject().apply {
            put("format", CMD_FORMAT)
            put("requestId", rpcReqId)
            put("action", action)
            put("params", paramsObj)
            put("timestampMs", System.currentTimeMillis())
        }
        val cmdBytes = (cmdPayload.toString() + "\n").toByteArray(StandardCharsets.UTF_8)
        if (cmdBytes.size > MAX_COMMAND_BYTES) {
            return buildErrorJson(action, "Remote Local AI command exceeds 64 KiB size limit.", true)
        }

        val cmdUri = RemoteByokCoordinator.toFileUri(desc.localAiCmdPath, desc.isWindows)
        val resUri = RemoteByokCoordinator.toFileUri(desc.localAiResPath, desc.isWindows)

        val timeoutMs = if (LONG_QUERY_ACTIONS.contains(action)) queryTimeoutMs else commandTimeoutMs

        val matchedRes: JSONObject = synchronized(cmdLock) {
            if (destroyed || sessionGen.get() != startGen) {
                return buildErrorJson(action, "Remote Desktop session disconnected.", true)
            }
            val writeReq = JSONObject().apply {
                put("uri", cmdUri)
                put("content", RelayCodec.base64Encode(cmdBytes))
                put("overwrite", true)
            }
            val writeRes = invoker.proxyUnary(
                uuid,
                RemoteByokCoordinator.RPC_WRITE_FILE,
                RemoteDesktopAiConfigClient.buildUnaryJsonHeaders(),
                writeReq.toString().toByteArray(StandardCharsets.UTF_8),
                RPC_TIMEOUT_MS,
            )
            if (!writeRes.ok) {
                val safeErr = RemoteByokCoordinator.redactDiagnosticMessage(
                    writeRes.errorText ?: "HTTP ${writeRes.status}",
                    null,
                )
                return buildErrorJson(action, "Failed to dispatch command to Desktop: $safeErr", true)
            }

            val deadlineMs = System.currentTimeMillis() + timeoutMs
            var firstPoll = true
            var found: JSONObject? = null
            var lastReadErr: String? = null

            while (System.currentTimeMillis() < deadlineMs) {
                if (destroyed || sessionGen.get() != startGen) {
                    return buildErrorJson(action, "Remote Desktop session disconnected.", true)
                }
                val sleepMs = if (firstPoll) initialPollDelayMs else pollIntervalMs
                firstPoll = false
                if (sleepMs > 0L) {
                    try {
                        Thread.sleep(sleepMs)
                    } catch (_: InterruptedException) {
                        Thread.currentThread().interrupt()
                        return buildErrorJson(action, "Command interrupted.", true)
                    }
                }
                val readRes = aiConfigClient.readRemoteFileBytes(invoker, uuid, resUri)
                if (readRes.notFound) {
                    continue
                }
                if (readRes.error != null) {
                    lastReadErr = readRes.error
                    continue
                }
                if (readRes.bytes.isEmpty()) {
                    continue
                }
                try {
                    val parsed = JSONObject(String(readRes.bytes, StandardCharsets.UTF_8).trim())
                    if (parsed.optString("requestId", "") == rpcReqId) {
                        found = parsed
                        break
                    }
                } catch (_: Throwable) {
                    // Desktop may still be renaming/writing; retry on next poll.
                }
            }

            found ?: return buildTimeoutErrorJson(action, lastReadErr)
        }

        val ok = matchedRes.optBoolean("ok", false)
        val errMsg = matchedRes.optString("error", "")
        val byokSynced = matchedRes.optBoolean("byokSynced", false)
        val stateObj = matchedRes.optJSONObject("state")
        val dataObj = matchedRes.optJSONObject("data")
        val ambientJson = RemoteDesktopAiConfigClient.parseNormalizedAmbientThemeJson(
            matchedRes.optJSONObject("ambientTheme"),
        )

        if (stateObj != null || ambientJson != null) {
            synchronized(stateLock) {
                if (sessionGen.get() == startGen) {
                    val prev = cachedState
                    cachedState = CachedLocalAiState(
                        targetUuid = uuid,
                        capable = true,
                        rawStateJson = stateObj?.toString() ?: prev?.rawStateJson,
                        ambientThemeJson = ambientJson ?: prev?.ambientThemeJson,
                        byokLocalEnabledJson = prev?.byokLocalEnabledJson,
                        byokLocalProfileEnabled = prev?.byokLocalProfileEnabled ?: false,
                        error = "",
                        updatedAtMs = System.currentTimeMillis(),
                    )
                }
            }
        }

        if (ok && ambientJson != null) {
            aiConfigClient.updateCachedAmbientTheme(uuid, ambientJson)
            if (action == "setAmbientTheme" || action == "getAmbientTheme") {
                callback?.onDesktopAmbientThemeSynced(ambientJson)
            }
        }
        if (ok && byokSynced) {
            callback?.onDesktopLocalAiByokSynced()
        }

        val out = JSONObject()
        out.put("ok", ok)
        out.put("loaded", true)
        out.put("capable", true)
        out.put("action", action)
        out.put("byokSynced", byokSynced)
        if (errMsg.isNotEmpty()) {
            out.put("error", errMsg)
        }
        if (dataObj != null) {
            out.put("data", dataObj)
        }
        if (stateObj != null) {
            out.put("state", stateObj)
        }
        if (ambientJson != null) {
            try {
                out.put("ambientTheme", JSONObject(ambientJson))
            } catch (_: Throwable) {
            }
        }
        return out.toString()
    }

    private fun submitAsync(task: () -> Unit) {
        try {
            executor.submit {
                try {
                    task()
                } catch (t: Throwable) {
                    logWarnSafe("Async task failed: ${t.javaClass.simpleName}")
                }
            }
        } catch (_: RejectedExecutionException) {
        }
    }

    private fun logWarnSafe(msg: String) {
        try {
            Log.w(TAG, msg)
        } catch (_: Throwable) {
        }
    }

    companion object {
        private const val TAG = "RemoteDesktopLocalAi"

        internal const val CMD_FORMAT = "paragrav-desktop-localai-cmd-v1"
        internal const val MAX_COMMAND_BYTES = 64 * 1024
        private const val RPC_TIMEOUT_MS = 15_000
        internal const val DEFAULT_INITIAL_POLL_DELAY_MS = 120L
        internal const val DEFAULT_POLL_INTERVAL_MS = 200L
        internal const val DEFAULT_COMMAND_TIMEOUT_MS = 12_000L
        internal const val DEFAULT_QUERY_TIMEOUT_MS = 22_000L

        internal const val UNSUPPORTED_LOCAL_AI_MSG =
            "Connected Paragrav Desktop does not support remote Local AI controls yet. " +
                "Update Paragrav Desktop on your PC to enable full remote llama.cpp & GPU management."

        internal val ALLOWED_ACTIONS: Set<String> = setOf(
            "status",
            "refresh",
            "toggleModel",
            "startModel",
            "startRuntime",
            "stopModel",
            "unloadModel",
            "stopRuntime",
            "installRuntime",
            "updateSettings",
            "searchHuggingFace",
            "listRepoFiles",
            "downloadModel",
            "cancelDownload",
            "scanModels",
            "discoverOllama",
            "importScannedModel",
            "deleteModel",
            "getAmbientTheme",
            "setAmbientTheme",
        )

        private val LONG_QUERY_ACTIONS: Set<String> = setOf(
            "searchHuggingFace",
            "listRepoFiles",
            "scanModels",
            "discoverOllama",
        )

        internal fun buildErrorJson(action: String, message: String, capable: Boolean): String =
            JSONObject().apply {
                put("ok", false)
                put("capable", capable)
                if (action.isNotEmpty()) put("action", action)
                put("error", message)
            }.toString()

        private fun buildTimeoutErrorJson(action: String, lastReadErr: String?): String =
            JSONObject().apply {
                put("ok", false)
                put("capable", true)
                put("timedOut", true)
                if (action.isNotEmpty()) put("action", action)
                val suffix = if (!lastReadErr.isNullOrBlank()) " ($lastReadErr)" else ""
                put("error", "Timed out waiting for Paragrav Desktop to complete '$action'$suffix.")
            }.toString()

        internal fun buildStateEnvelopeJson(
            ok: Boolean,
            loaded: Boolean,
            capable: Boolean,
            rawStateJson: String?,
            ambientThemeJson: String?,
            byokLocalEnabledJson: String?,
            byokLocalProfileEnabled: Boolean,
            error: String,
        ): String {
            val out = JSONObject()
            out.put("ok", ok)
            out.put("loaded", loaded)
            out.put("capable", capable)
            out.put("byokLocalProfileEnabled", byokLocalProfileEnabled)
            if (!rawStateJson.isNullOrBlank()) {
                try {
                    out.put("state", JSONObject(rawStateJson))
                } catch (_: Throwable) {
                }
            }
            if (!ambientThemeJson.isNullOrBlank()) {
                try {
                    out.put("ambientTheme", JSONObject(ambientThemeJson))
                } catch (_: Throwable) {
                }
            }
            if (!byokLocalEnabledJson.isNullOrBlank()) {
                try {
                    out.put("byokLocalEnabled", JSONObject(byokLocalEnabledJson))
                } catch (_: Throwable) {
                }
            }
            if (error.isNotEmpty()) {
                out.put("error", error)
            }
            return out.toString()
        }
    }
}
