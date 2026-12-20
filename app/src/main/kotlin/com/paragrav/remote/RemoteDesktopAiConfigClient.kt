package com.paragrav.remote

import android.util.Log
import com.paragrav.ai.AiModelManager
import com.paragrav.ai.AiProfileStore
import com.paragrav.gateway.SystemGatewayServer
import com.paragrav.theme.AmbientThemeConfig
import com.paragrav.theme.AmbientThemePrefs
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.net.InetAddress
import java.net.URI
import java.nio.charset.StandardCharsets
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicLong

/**
 * Authenticated Remote Desktop BYOK configuration client.
 *
 * Reads, validates, tests, and saves Paragrav Desktop's own BYOK configuration
 * (`<DataDir>/config/byok-config.json`) over the authenticated Remote Control Relay
 * (`LanguageServerService/GetStandaloneDir`, `ReadFile`, `WriteFile`, `SetCloudCodeURL`),
 * without opening any unauthenticated ports or exposing Android's local secrets to
 * the Remote WebView.
 */
class RemoteDesktopAiConfigClient internal constructor(
    private val rpcInvoker: RelayRpcInvoker?,
    private val callback: Callback?,
    private val providerTester: ProviderTester = DefaultProviderTester,
) {

    /** Abstraction over [RemoteRelayClient.proxyCommandWithTimeout] for pure-JVM tests. */
    internal interface RelayRpcInvoker {
        fun proxyUnary(
            targetUuid: String,
            rpcPath: String,
            headers: Map<String, String>,
            body: ByteArray,
            timeoutMs: Int,
        ): RemoteRelayClient.UnaryResult
    }

    /** Abstraction over provider model-fetch/testing for pure-JVM tests. */
    internal interface ProviderTester {
        fun fetchModels(
            providerId: String?,
            baseUrl: String?,
            apiKey: String?,
            wireProtocol: String?,
        ): String
    }

    interface Callback {
        fun getConnectedDesktopUuid(): String
        fun getConnectedDesktopName(): String = ""
        fun onDesktopAiConfigChanged(snapshotJson: String, triggerUserStatusRefresh: Boolean)
        fun onDesktopAiConfigResult(requestId: String, resultJson: String, triggerUserStatusRefresh: Boolean)
        fun onDesktopAiProfileTestResult(requestId: String, resultJson: String)
        fun onDesktopAmbientThemeDiscovered(ambientThemeJson: String) {}
    }

    internal data class DesktopDescriptor(
        val targetUuid: String,
        val product: String,
        val version: String,
        val dataDir: String,
        val byokConfigPath: String,
        val gatewayPort: Int,
        val isWindows: Boolean,
        val localAiCapable: Boolean = false,
        val localAiStatePath: String = "",
        val localAiCmdPath: String = "",
        val localAiResPath: String = "",
        val ambientThemeJson: String? = null,
    )

    private data class CachedSessionState(
        val targetUuid: String,
        val supported: Boolean,
        val source: String,
        val descriptor: DesktopDescriptor?,
        val configJson: String,
        val slotMapJson: String,
        val error: String,
        val updatedAtMs: Long,
    )

    constructor(
        relayClient: RemoteRelayClient?,
        callback: Callback?,
    ) : this(
        rpcInvoker = if (relayClient != null) {
            object : RelayRpcInvoker {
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
        callback = callback,
        providerTester = DefaultProviderTester,
    )

    private val stateLock = Any()
    private val sessionGen = AtomicLong(0L)
    private val cloudCodeEpoch = AtomicLong(System.currentTimeMillis() / 1000L)

    @Volatile
    private var cachedState: CachedSessionState? = null

    private var cachedDescriptorUuid: String = ""
    private var cachedDescriptor: DesktopDescriptor? = null

    @Volatile
    private var destroyed: Boolean = false

    private val executor: ThreadPoolExecutor = ThreadPoolExecutor(
        2,
        4,
        30L,
        TimeUnit.SECONDS,
        LinkedBlockingQueue(24),
        RelayCodec.namedDaemonFactory("AgyRemoteDesktopByok"),
    ).apply { allowCoreThreadTimeOut(true) }

    /** Returns the cached Desktop BYOK snapshot synchronously (never blocks on network). */
    fun getCachedStateJson(): String {
        val targetUuid = callback?.getConnectedDesktopUuid()?.trim() ?: ""
        val snap = synchronized(stateLock) { cachedState }
        if (snap == null || (targetUuid.isNotEmpty() && snap.targetUuid != targetUuid)) {
            return buildSnapshotJson(
                ok = true,
                loaded = false,
                supported = true,
                source = "",
                product = "",
                desktopName = callback?.getConnectedDesktopName() ?: "",
                gatewayPort = 0,
                configJson = null,
                slotMapJson = null,
                error = "",
                saved = false,
                cloudCodeSynced = null,
                syncNote = "",
            )
        }
        return formatCachedSnapshot(snap)
    }

    /** Clears all cached Desktop BYOK state (call on disconnect, desktop switch, or destroy). */
    fun clearSession() {
        sessionGen.incrementAndGet()
        synchronized(stateLock) {
            cachedState = null
            cachedDescriptorUuid = ""
            cachedDescriptor = null
        }
    }

    internal fun getCachedDescriptor(targetUuid: String): DesktopDescriptor? {
        val uuid = targetUuid.trim()
        if (uuid.isEmpty()) return null
        synchronized(stateLock) {
            val snap = cachedState
            if (snap != null && snap.targetUuid == uuid && snap.descriptor != null) {
                return snap.descriptor
            }
            if (cachedDescriptorUuid == uuid) {
                return cachedDescriptor
            }
            return null
        }
    }

    internal fun ensureDescriptorSync(targetUuid: String, forceRediscover: Boolean = false): DesktopDescriptor? {
        val uuid = targetUuid.trim()
        if (uuid.isEmpty()) return null
        if (!forceRediscover) {
            getCachedDescriptor(uuid)?.let { return it }
        }
        val startGen = sessionGen.get()
        val invoker = rpcInvoker ?: return null
        val discovery = discoverDesktopDescriptor(invoker, uuid)
        val desc = discovery.descriptor
        if (desc == null) {
            if (forceRediscover && discovery.fatalError == null) {
                synchronized(stateLock) {
                    if (sessionGen.get() == startGen && cachedDescriptorUuid == uuid) {
                        cachedDescriptorUuid = ""
                        cachedDescriptor = null
                    }
                }
            }
            return null
        }
        synchronized(stateLock) {
            if (sessionGen.get() == startGen) {
                cachedDescriptorUuid = uuid
                cachedDescriptor = desc
                val cur = cachedState
                if (cur != null && cur.targetUuid == uuid) {
                    cachedState = cur.copy(descriptor = desc)
                }
            }
        }
        desc.ambientThemeJson?.let { amb ->
            callback?.onDesktopAmbientThemeDiscovered(amb)
        }
        return desc
    }

    internal fun updateCachedAmbientTheme(targetUuid: String, ambientThemeJson: String) {
        val uuid = targetUuid.trim()
        if (uuid.isEmpty() || ambientThemeJson.isBlank()) return
        synchronized(stateLock) {
            val cur = cachedState
            if (cur != null && cur.targetUuid == uuid && cur.descriptor != null) {
                cachedState = cur.copy(
                    descriptor = cur.descriptor.copy(ambientThemeJson = ambientThemeJson),
                )
            }
            if (cachedDescriptorUuid == uuid && cachedDescriptor != null) {
                cachedDescriptor = cachedDescriptor!!.copy(ambientThemeJson = ambientThemeJson)
            }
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

    /** Preloads the connected Desktop's BYOK config asynchronously after connect. */
    fun preloadForDesktop(targetUuid: String?) {
        val uuid = targetUuid?.trim() ?: ""
        if (destroyed || uuid.isEmpty()) return
        val gen = sessionGen.get()
        submitAsync {
            if (destroyed || sessionGen.get() != gen) return@submitAsync
            val res = loadDesktopAiConfigSync(uuid)
            if (destroyed || sessionGen.get() != gen) return@submitAsync
            val curUuid = callback?.getConnectedDesktopUuid()?.trim() ?: ""
            if (curUuid.isNotEmpty() && curUuid != uuid) return@submitAsync
            callback?.onDesktopAiConfigChanged(res, false)
        }
    }

    /** Loads the connected Desktop's BYOK config asynchronously and replies via requestId callback. */
    fun loadAsync(requestId: String?) {
        val reqId = requestId ?: ""
        val uuid = callback?.getConnectedDesktopUuid()?.trim() ?: ""
        if (destroyed || uuid.isEmpty()) {
            val err = buildErrorJson("No Remote Desktop workspace is currently connected.")
            callback?.onDesktopAiConfigResult(reqId, err, false)
            return
        }
        val gen = sessionGen.get()
        submitAsync {
            val res = loadDesktopAiConfigSync(uuid)
            if (destroyed || sessionGen.get() != gen) return@submitAsync
            callback?.onDesktopAiConfigChanged(res, false)
            callback?.onDesktopAiConfigResult(reqId, res, false)
        }
    }

    /** Saves edited BYOK config to Desktop's `byok-config.json` and updates Desktop CloudCode routing. */
    fun saveAsync(requestId: String?, configJson: String?, slotMapJson: String?) {
        val reqId = requestId ?: ""
        val uuid = callback?.getConnectedDesktopUuid()?.trim() ?: ""
        if (destroyed || uuid.isEmpty()) {
            val err = buildErrorJson("No Remote Desktop workspace is currently connected.")
            callback?.onDesktopAiConfigResult(reqId, err, false)
            return
        }
        val gen = sessionGen.get()
        submitAsync {
            val res = saveDesktopAiConfigSync(uuid, configJson, slotMapJson)
            if (destroyed || sessionGen.get() != gen) return@submitAsync
            val ok = try {
                JSONObject(res).optBoolean("ok", false)
            } catch (_: Throwable) {
                false
            }
            if (ok) {
                callback?.onDesktopAiConfigChanged(res, true)
            }
            callback?.onDesktopAiConfigResult(reqId, res, ok)
        }
    }

    /** Fetches models or live-tests a profile endpoint asynchronously (blocks loopback SSRF). */
    fun testOrFetchModelsAsync(
        requestId: String?,
        providerId: String?,
        baseUrl: String?,
        apiKey: String?,
        wireProtocol: String?,
    ) {
        val reqId = requestId ?: ""
        if (destroyed) return
        submitAsync {
            val res = testOrFetchModelsSync(providerId, baseUrl, apiKey, wireProtocol)
            if (destroyed) return@submitAsync
            callback?.onDesktopAiProfileTestResult(reqId, res)
        }
    }

    /** Synchronous implementation of model fetch/test with loopback SSRF guard (unit-testable). */
    internal fun testOrFetchModelsSync(
        providerId: String?,
        baseUrl: String?,
        apiKey: String?,
        wireProtocol: String?,
    ): String {
        val trimmedUrl = baseUrl?.trim() ?: ""
        if (trimmedUrl.isNotEmpty()) {
            val blockReason = checkRemoteTestUrlBlocked(
                trimmedUrl,
                resolveDns = (providerTester === DefaultProviderTester),
            )
            if (blockReason != null) {
                return JSONObject().apply {
                    put("ok", false)
                    put("error", blockReason)
                }.toString()
            }
        }
        return try {
            val raw = providerTester.fetchModels(providerId, baseUrl, apiKey, wireProtocol)
            if (raw.isBlank()) {
                "{\"ok\":false,\"error\":\"Empty response\"}"
            } else {
                raw
            }
        } catch (t: Throwable) {
            val msg = RemoteByokCoordinator.redactDiagnosticMessage(
                t.message ?: t.javaClass.simpleName,
                null,
            )
            JSONObject().apply {
                put("ok", false)
                put("error", msg)
            }.toString()
        }
    }

    /** Synchronous discovery & read of Desktop's BYOK configuration (unit-testable). */
    internal fun loadDesktopAiConfigSync(targetUuid: String): String {
        val invoker = rpcInvoker ?: return buildErrorJson("Remote relay client unavailable.")
        val uuid = targetUuid.trim()
        if (uuid.isEmpty()) {
            return buildErrorJson("No Remote Desktop workspace is currently connected.")
        }
        val startGen = sessionGen.get()

        val discovery = discoverDesktopDescriptor(invoker, uuid)
        if (discovery.fatalError != null) {
            return buildErrorJson(discovery.fatalError)
        }
        val desc = discovery.descriptor
        if (desc == null) {
            val unsupported = CachedSessionState(
                targetUuid = uuid,
                supported = false,
                source = "upstream_desktop",
                descriptor = null,
                configJson = AiModelManager.getConfig(null).toString(),
                slotMapJson = "{}",
                error = UNSUPPORTED_DESKTOP_MSG,
                updatedAtMs = System.currentTimeMillis(),
            )
            synchronized(stateLock) {
                if (sessionGen.get() == startGen) {
                    cachedState = unsupported
                    if (cachedDescriptorUuid == uuid) {
                        cachedDescriptorUuid = ""
                        cachedDescriptor = null
                    }
                }
            }
            return formatCachedSnapshot(unsupported)
        }

        val uri = RemoteByokCoordinator.toFileUri(desc.byokConfigPath, desc.isWindows)
        val readRes = readRemoteFileBytes(invoker, uuid, uri)
        val parsedPair: Pair<JSONObject, JSONObject> = when {
            readRes.notFound -> {
                Pair(AiModelManager.getConfig(null), JSONObject())
            }
            readRes.error != null -> {
                return buildErrorJson("Failed to read Desktop BYOK config: ${readRes.error}")
            }
            else -> {
                val rawText = String(readRes.bytes, StandardCharsets.UTF_8).trim()
                if (rawText.isEmpty()) {
                    Pair(AiModelManager.getConfig(null), JSONObject())
                } else {
                    try {
                        parseStoredStatePayload(rawText)
                    } catch (e: Exception) {
                        val safeErr = RemoteByokCoordinator.redactDiagnosticMessage(e.message, null)
                        return buildErrorJson("Invalid Desktop BYOK config format: $safeErr")
                    }
                }
            }
        }

        val next = CachedSessionState(
            targetUuid = uuid,
            supported = true,
            source = "paragrav_desktop",
            descriptor = desc,
            configJson = parsedPair.first.toString(),
            slotMapJson = parsedPair.second.toString(),
            error = "",
            updatedAtMs = System.currentTimeMillis(),
        )
        synchronized(stateLock) {
            if (sessionGen.get() == startGen) {
                cachedState = next
                cachedDescriptorUuid = uuid
                cachedDescriptor = desc
            }
        }
        desc.ambientThemeJson?.let { amb ->
            callback?.onDesktopAmbientThemeDiscovered(amb)
        }
        return formatCachedSnapshot(next)
    }

    /** Synchronous save of Desktop's BYOK configuration + CloudCodeURL refresh (unit-testable). */
    internal fun saveDesktopAiConfigSync(
        targetUuid: String,
        rawConfigJson: String?,
        rawSlotMapJson: String?,
    ): String {
        val invoker = rpcInvoker ?: return buildErrorJson("Remote relay client unavailable.")
        val uuid = targetUuid.trim()
        if (uuid.isEmpty()) {
            return buildErrorJson("No Remote Desktop workspace is currently connected.")
        }
        val startGen = sessionGen.get()
        val trimmedCfg = rawConfigJson?.trim() ?: ""
        if (trimmedCfg.isEmpty()) {
            return buildErrorJson("Empty AI configuration payload.")
        }

        val normalizedCfg = try {
            val incoming = JSONObject(trimmedCfg)
            AiProfileStore.migrateAndNormalizeConfig(AiModelManager.getConfig(null), incoming)
        } catch (e: Exception) {
            val safeErr = RemoteByokCoordinator.redactDiagnosticMessage(e.message, null)
            return buildErrorJson("Invalid AI configuration JSON: $safeErr")
        }

        var existing = synchronized(stateLock) { cachedState }
        if (existing == null || existing.targetUuid != uuid || existing.descriptor == null) {
            val discovery = discoverDesktopDescriptor(invoker, uuid)
            if (discovery.fatalError != null) {
                return buildErrorJson(discovery.fatalError)
            }
            val desc = discovery.descriptor ?: return buildErrorJson(UNSUPPORTED_DESKTOP_MSG)
            // Preserve existing slotMap from Desktop if we haven't read it yet.
            var existingSlots = JSONObject()
            val curRead = readRemoteFileBytes(
                invoker,
                uuid,
                RemoteByokCoordinator.toFileUri(desc.byokConfigPath, desc.isWindows),
            )
            if (curRead.error == null && !curRead.notFound && curRead.bytes.isNotEmpty()) {
                try {
                    existingSlots = parseStoredStatePayload(
                        String(curRead.bytes, StandardCharsets.UTF_8),
                    ).second
                } catch (_: Throwable) {
                }
            }
            existing = CachedSessionState(
                targetUuid = uuid,
                supported = true,
                source = "paragrav_desktop",
                descriptor = desc,
                configJson = normalizedCfg.toString(),
                slotMapJson = existingSlots.toString(),
                error = "",
                updatedAtMs = System.currentTimeMillis(),
            )
        }

        val desc = existing.descriptor ?: return buildErrorJson(UNSUPPORTED_DESKTOP_MSG)
        val slotMapObj = mergeSlotMaps(existing.slotMapJson, rawSlotMapJson)

        val envelope = JSONObject().apply {
            put("format", LOCAL_STATE_FORMAT)
            put("version", 1)
            put("updatedAt", formatUtcIso8601(System.currentTimeMillis()))
            put("config", normalizedCfg)
            put("slotMap", slotMapObj)
        }
        val payloadBytes = (envelope.toString(2) + "\n").toByteArray(StandardCharsets.UTF_8)
        if (payloadBytes.size > MAX_REMOTE_CONFIG_BYTES) {
            return buildErrorJson("BYOK configuration exceeds maximum allowed size (2 MB).")
        }

        val writeUri = RemoteByokCoordinator.toFileUri(desc.byokConfigPath, desc.isWindows)
        val writeReq = JSONObject().apply {
            put("uri", writeUri)
            put("content", RelayCodec.base64Encode(payloadBytes))
            put("overwrite", true)
        }
        val writeRes = invoker.proxyUnary(
            uuid,
            RemoteByokCoordinator.RPC_WRITE_FILE,
            buildUnaryJsonHeaders(),
            writeReq.toString().toByteArray(StandardCharsets.UTF_8),
            RPC_TIMEOUT_MS,
        )
        if (!writeRes.ok) {
            val safeErr = RemoteByokCoordinator.redactDiagnosticMessage(
                writeRes.errorText ?: "HTTP ${writeRes.status}",
                null,
            )
            return buildErrorJson("Failed to write Desktop BYOK config: $safeErr")
        }

        val nextCached = CachedSessionState(
            targetUuid = uuid,
            supported = true,
            source = "paragrav_desktop",
            descriptor = desc,
            configJson = normalizedCfg.toString(),
            slotMapJson = slotMapObj.toString(),
            error = "",
            updatedAtMs = System.currentTimeMillis(),
        )
        synchronized(stateLock) {
            if (sessionGen.get() == startGen) {
                cachedState = nextCached
                cachedDescriptorUuid = uuid
                cachedDescriptor = desc
            }
        }

        val enabled = normalizedCfg.optBoolean("enabled", false)
        val usable = AiModelManager.filterUsableSpecs(AiProfileStore.extractSpecs(normalizedCfg))
        val wantProxy = enabled && usable.isNotEmpty()
        val targetCloudCodeUrl = if (wantProxy) {
            val epoch = cloudCodeEpoch.incrementAndGet()
            var remoteGwToken: String? = null
            if (desc.dataDir.isNotBlank()) {
                val tokPath = RemoteByokCoordinator.joinTargetPath(desc.dataDir, "logs", "gateway.token", desc.isWindows)
                val tokRead = readRemoteFileBytes(
                    invoker,
                    uuid,
                    RemoteByokCoordinator.toFileUri(tokPath, desc.isWindows),
                )
                if (tokRead.error == null && !tokRead.notFound && tokRead.bytes.isNotEmpty()) {
                    remoteGwToken = String(tokRead.bytes, StandardCharsets.UTF_8).trim().ifEmpty { null }
                }
            }
            SystemGatewayServer.buildCloudCodeEndpointUrl(desc.gatewayPort, remoteGwToken, epoch)
        } else {
            RemoteByokCoordinator.DEFAULT_CLOUDCODE_RESET_URL
        }

        val ccReq = JSONObject().apply { put("url", targetCloudCodeUrl) }
        val ccRes = invoker.proxyUnary(
            uuid,
            RemoteByokCoordinator.RPC_SET_CLOUD_CODE_URL,
            buildUnaryJsonHeaders(),
            ccReq.toString().toByteArray(StandardCharsets.UTF_8),
            SET_CLOUDCODE_TIMEOUT_MS,
        )
        val cloudCodeSynced = ccRes.ok
        val syncNote = if (cloudCodeSynced) {
            ""
        } else if (RemoteByokCoordinator.isBoqBlockedResult(ccRes)) {
            "Saved to Desktop. Paragrav Desktop will automatically apply the updated models within a few seconds."
        } else {
            val safeErr = RemoteByokCoordinator.redactDiagnosticMessage(
                ccRes.errorText ?: "HTTP ${ccRes.status}",
                null,
            )
            "Saved to Desktop, but live catalog refresh reported: $safeErr"
        }

        return buildSnapshotJson(
            ok = true,
            loaded = true,
            supported = true,
            source = "paragrav_desktop",
            product = desc.product,
            desktopName = callback?.getConnectedDesktopName() ?: "",
            gatewayPort = desc.gatewayPort,
            configJson = nextCached.configJson,
            slotMapJson = nextCached.slotMapJson,
            error = "",
            saved = true,
            cloudCodeSynced = cloudCodeSynced,
            syncNote = syncNote,
            localAiCapable = desc.localAiCapable,
            ambientThemeJson = desc.ambientThemeJson,
        )
    }

    private data class DiscoveryResult(
        val descriptor: DesktopDescriptor?,
        val fatalError: String?,
    )

    private fun discoverDesktopDescriptor(
        invoker: RelayRpcInvoker,
        targetUuid: String,
    ): DiscoveryResult {
        val dirRes = invoker.proxyUnary(
            targetUuid,
            RemoteByokCoordinator.RPC_GET_STANDALONE_DIR,
            buildUnaryJsonHeaders(),
            "{}".toByteArray(StandardCharsets.UTF_8),
            RPC_TIMEOUT_MS,
        )
        if (!dirRes.ok) {
            val safeErr = RemoteByokCoordinator.redactDiagnosticMessage(
                dirRes.errorText ?: "HTTP ${dirRes.status}",
                null,
            )
            return DiscoveryResult(null, "Failed to query Desktop directory (GetStandaloneDir): $safeErr")
        }
        val standaloneDir = RemoteByokCoordinator.parseStandaloneDir(dirRes.payload)
        if (standaloneDir.isEmpty()) {
            return DiscoveryResult(null, "Desktop returned an empty standalone directory.")
        }
        val isWindows = RemoteByokCoordinator.isWindowsPath(standaloneDir)

        // 1. Primary: read strictly secret-free paragrav-desktop-remote.json from GetStandaloneDir
        //    and its parent directories (real v2.42.0 language_server returns <AppDataDir>/scratch,
        //    while Paragrav Desktop writes paragrav-desktop-remote.json into <AppDataDir>/scratch,
        //    <AppDataDir>, and <GeminiDir>).
        var firstRpcError: String? = null
        val candidateDirs = resolveCandidateMetaDirs(standaloneDir, isWindows)
        for (dir in candidateDirs) {
            val metaPath = RemoteByokCoordinator.joinTargetPath(
                dir,
                "",
                REMOTE_META_FILENAME,
                isWindows,
            )
            val metaRead = readRemoteFileBytes(
                invoker,
                targetUuid,
                RemoteByokCoordinator.toFileUri(metaPath, isWindows),
            )
            if (metaRead.error == null && !metaRead.notFound && metaRead.bytes.isNotEmpty()) {
                val parsed = parseRemoteMetadata(
                    targetUuid,
                    String(metaRead.bytes, StandardCharsets.UTF_8),
                    isWindows,
                )
                if (parsed != null) {
                    return DiscoveryResult(parsed, null)
                }
            } else if (metaRead.error != null && firstRpcError == null) {
                firstRpcError = metaRead.error
            }
        }

        // 2. Fallback for Paragrav Desktop builds without paragrav-desktop-remote.json:
        //    <DataDir>/home/.gemini[/<appDataDir>[/scratch]] -> probe <DataDir>/logs/gateway.port,
        //    <DataDir>/logs/desktop-runtime.json, or <DataDir>/config/byok-config.json.
        val derivedDataDir = deriveParagravDataDir(standaloneDir, isWindows)
        if (derivedDataDir != null) {
            val byokPath = RemoteByokCoordinator.joinTargetPath(derivedDataDir, "config", BYOK_CONFIG_FILENAME, isWindows)

            val portPath = RemoteByokCoordinator.joinTargetPath(derivedDataDir, "logs", "gateway.port", isWindows)
            val portRead = readRemoteFileBytes(
                invoker,
                targetUuid,
                RemoteByokCoordinator.toFileUri(portPath, isWindows),
            )
            if (portRead.error == null && !portRead.notFound && portRead.bytes.isNotEmpty()) {
                val gwPort = String(portRead.bytes, StandardCharsets.UTF_8).trim().toIntOrNull()
                if (gwPort != null && gwPort in 1..65535) {
                    return DiscoveryResult(
                        DesktopDescriptor(
                            targetUuid = targetUuid,
                            product = "Paragrav Desktop",
                            version = "",
                            dataDir = derivedDataDir,
                            byokConfigPath = byokPath,
                            gatewayPort = gwPort,
                            isWindows = isWindows,
                        ),
                        null,
                    )
                }
            } else if (portRead.error != null && firstRpcError == null) {
                firstRpcError = portRead.error
            }

            // Secondary fallback: <DataDir>/logs/desktop-runtime.json (secret-free runtime status).
            val runtimePath = RemoteByokCoordinator.joinTargetPath(derivedDataDir, "logs", "desktop-runtime.json", isWindows)
            val runtimeRead = readRemoteFileBytes(
                invoker,
                targetUuid,
                RemoteByokCoordinator.toFileUri(runtimePath, isWindows),
            )
            if (runtimeRead.error == null && !runtimeRead.notFound && runtimeRead.bytes.isNotEmpty()) {
                val rtPort = parseGatewayPortFromRuntimeJson(
                    String(runtimeRead.bytes, StandardCharsets.UTF_8),
                )
                if (rtPort != null && rtPort in 1..65535) {
                    return DiscoveryResult(
                        DesktopDescriptor(
                            targetUuid = targetUuid,
                            product = "Paragrav Desktop",
                            version = "",
                            dataDir = derivedDataDir,
                            byokConfigPath = byokPath,
                            gatewayPort = rtPort,
                            isWindows = isWindows,
                        ),
                        null,
                    )
                }
            } else if (runtimeRead.error != null && firstRpcError == null) {
                firstRpcError = runtimeRead.error
            }

            // Tertiary fallback: if byok-config.json exists with canonical desktop state envelope.
            val cfgProbe = readRemoteFileBytes(
                invoker,
                targetUuid,
                RemoteByokCoordinator.toFileUri(byokPath, isWindows),
            )
            if (cfgProbe.error == null && !cfgProbe.notFound && cfgProbe.bytes.isNotEmpty()) {
                val raw = String(cfgProbe.bytes, StandardCharsets.UTF_8).trim()
                if (raw.contains(LOCAL_STATE_FORMAT)) {
                    return DiscoveryResult(
                        DesktopDescriptor(
                            targetUuid = targetUuid,
                            product = "Paragrav Desktop",
                            version = "",
                            dataDir = derivedDataDir,
                            byokConfigPath = byokPath,
                            gatewayPort = DEFAULT_DESKTOP_GATEWAY_PORT,
                            isWindows = isWindows,
                        ),
                        null,
                    )
                }
            } else if (cfgProbe.error != null && firstRpcError == null) {
                firstRpcError = cfgProbe.error
            }
        }

        // Preserve transport/RPC errors as retryable load errors instead of caching unsupported Desktop.
        if (firstRpcError != null) {
            return DiscoveryResult(null, "Failed to query Desktop BYOK metadata: $firstRpcError")
        }

        // Connected Desktop does not expose Paragrav Desktop BYOK metadata (likely upstream Antigravity).
        return DiscoveryResult(null, null)
    }

    internal data class ReadFileResult(
        val bytes: ByteArray,
        val notFound: Boolean,
        val error: String?,
    )

    internal fun readRemoteFileBytes(
        invoker: RelayRpcInvoker,
        targetUuid: String,
        uri: String,
    ): ReadFileResult {
        val out = ByteArrayOutputStream()
        var offset = 0L
        var chunks = 0
        while (chunks < 64) {
            chunks++
            val req = JSONObject().apply {
                put("uri", uri)
                if (offset > 0L) {
                    put("offset", offset)
                }
            }
            val res = invoker.proxyUnary(
                targetUuid,
                RPC_READ_FILE,
                buildUnaryJsonHeaders(),
                req.toString().toByteArray(StandardCharsets.UTF_8),
                RPC_TIMEOUT_MS,
            )
            if (!res.ok) {
                if (isFileNotFoundResult(res)) {
                    return ReadFileResult(ByteArray(0), true, null)
                }
                val safeErr = RemoteByokCoordinator.redactDiagnosticMessage(
                    res.errorText ?: "HTTP ${res.status}",
                    null,
                )
                return ReadFileResult(ByteArray(0), false, safeErr)
            }
            val parsed = try {
                JSONObject(
                    if (res.payload.isEmpty()) "{}" else String(res.payload, StandardCharsets.UTF_8),
                )
            } catch (e: Exception) {
                return ReadFileResult(ByteArray(0), false, "Malformed ReadFile response")
            }
            val contentB64 = parsed.optString("content", "")
            val chunk = if (contentB64.isNotEmpty()) RelayCodec.base64Decode(contentB64) else ByteArray(0)
            if (out.size() + chunk.size > MAX_REMOTE_CONFIG_BYTES) {
                return ReadFileResult(ByteArray(0), false, "Remote file exceeds 2 MB limit")
            }
            if (chunk.isNotEmpty()) {
                out.write(chunk)
                offset += chunk.size.toLong()
            }
            val truncated = parsed.optBoolean("truncated", false)
            if (!truncated || chunk.isEmpty()) {
                break
            }
        }
        return ReadFileResult(out.toByteArray(), false, null)
    }

    private fun formatCachedSnapshot(snap: CachedSessionState): String = buildSnapshotJson(
        ok = true,
        loaded = true,
        supported = snap.supported,
        source = snap.source,
        product = snap.descriptor?.product ?: "",
        desktopName = callback?.getConnectedDesktopName() ?: "",
        gatewayPort = snap.descriptor?.gatewayPort ?: 0,
        configJson = snap.configJson,
        slotMapJson = snap.slotMapJson,
        error = snap.error,
        saved = false,
        cloudCodeSynced = null,
        syncNote = "",
        localAiCapable = snap.descriptor?.localAiCapable ?: false,
        ambientThemeJson = snap.descriptor?.ambientThemeJson,
    )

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

    private object DefaultProviderTester : ProviderTester {
        override fun fetchModels(
            providerId: String?,
            baseUrl: String?,
            apiKey: String?,
            wireProtocol: String?,
        ): String = AiModelManager.fetchModelsFromProviderNoRedirects(providerId, baseUrl, apiKey, wireProtocol)
    }

    companion object {
        private const val TAG = "RemoteDesktopAiConfig"

        internal const val RPC_READ_FILE: String =
            "/exa.language_server_pb.LanguageServerService/ReadFile"
        internal const val REMOTE_META_FILENAME: String = "paragrav-desktop-remote.json"
        internal const val LOCAL_AI_STATE_FILENAME: String = "paragrav-desktop-localai-state.json"
        internal const val LOCAL_AI_CMD_FILENAME: String = "paragrav-desktop-localai-cmd.json"
        internal const val LOCAL_AI_RES_FILENAME: String = "paragrav-desktop-localai-res.json"
        internal const val BYOK_CONFIG_FILENAME: String = "byok-config.json"
        internal const val LOCAL_STATE_FORMAT: String = "agy-byok-desktop-state-v1"
        internal const val REMOTE_META_FORMAT: String = "paragrav-desktop-remote-v1"
        internal const val DEFAULT_DESKTOP_GATEWAY_PORT: Int = 45260
        internal const val MAX_REMOTE_CONFIG_BYTES: Int = 2 * 1024 * 1024
        private const val RPC_TIMEOUT_MS: Int = 15_000
        private const val SET_CLOUDCODE_TIMEOUT_MS: Int = 10_000

        internal const val UNSUPPORTED_DESKTOP_MSG =
            "Connected Desktop does not expose Paragrav Desktop's built-in BYOK config. " +
                "Make sure you are connected to Paragrav Desktop and tap Retry."

        internal fun buildUnaryJsonHeaders(): Map<String, String> = mapOf(
            "Content-Type" to "application/json",
            "Connect-Protocol-Version" to "1",
        )

        internal fun buildErrorJson(message: String): String = JSONObject().apply {
            put("ok", false)
            put("error", message)
        }.toString()

        internal fun buildSnapshotJson(
            ok: Boolean,
            loaded: Boolean,
            supported: Boolean,
            source: String,
            product: String,
            desktopName: String,
            gatewayPort: Int,
            configJson: String?,
            slotMapJson: String?,
            error: String,
            saved: Boolean,
            cloudCodeSynced: Boolean?,
            syncNote: String,
            localAiCapable: Boolean = false,
            ambientThemeJson: String? = null,
        ): String {
            val out = JSONObject()
            out.put("ok", ok)
            out.put("loaded", loaded)
            out.put("supported", supported)
            out.put("source", source)
            out.put("desktopProduct", product)
            out.put("desktopName", desktopName)
            out.put("gatewayPort", gatewayPort)
            out.put("hybridMode", true)
            out.put("localAiCapable", localAiCapable)
            if (!ambientThemeJson.isNullOrBlank()) {
                try {
                    out.put("ambientTheme", JSONObject(ambientThemeJson))
                } catch (_: Throwable) {
                }
            }
            if (!configJson.isNullOrBlank()) {
                try {
                    out.put("config", JSONObject(configJson))
                } catch (_: Throwable) {
                }
            }
            if (!slotMapJson.isNullOrBlank()) {
                try {
                    out.put("slotMap", JSONObject(slotMapJson))
                } catch (_: Throwable) {
                }
            }
            if (error.isNotEmpty()) {
                out.put("error", error)
            }
            if (saved) {
                out.put("saved", true)
            }
            if (cloudCodeSynced != null) {
                out.put("cloudCodeSynced", cloudCodeSynced)
            }
            if (syncNote.isNotEmpty()) {
                out.put("syncNote", syncNote)
            }
            return out.toString()
        }

        internal fun isFileNotFoundResult(res: RemoteRelayClient.UnaryResult?): Boolean {
            if (res == null || res.ok) return false
            if (res.status == 404 || res.canonicalCode == 5) return true
            val low = res.errorText?.lowercase(Locale.US) ?: ""
            if (low.contains("access is denied") || low.contains("permission denied")) {
                return false
            }
            return low.contains("not found") ||
                low.contains("no such file") ||
                low.contains("cannot find the file") ||
                low.contains("cannot find the path") ||
                low.contains("does not exist") ||
                low.contains("enoent") ||
                low.contains("failed to stat file before reading")
        }

        /**
         * Returns ordered candidate directories where `paragrav-desktop-remote.json` may live,
         * starting with `standaloneDir` (e.g. `<DataDir>/home/.gemini/antigravity-app/scratch` on
         * v2.42.0 `language_server`) and walking up at most 2 parent levels (stopping once `.gemini`
         * is reached, never escaping above filesystem root).
         */
        internal fun resolveCandidateMetaDirs(standaloneDir: String, isWindows: Boolean): List<String> {
            val out = ArrayList<String>(3)
            var cur = trimTrailingSeparators(standaloneDir, isWindows)
            if (cur.isEmpty()) return out
            for (depth in 0..2) {
                if (cur.isEmpty() || out.contains(cur)) break
                out.add(cur)
                val baseName = cur.replace('\\', '/').substringAfterLast('/')
                if (baseName.equals(".gemini", ignoreCase = isWindows)) {
                    break
                }
                val parent = parentDirectory(cur, isWindows) ?: break
                cur = parent
            }
            return out
        }

        private fun trimTrailingSeparators(path: String, isWindows: Boolean): String {
            var p = path.trim()
            if (isWindows) {
                p = p.replace('/', '\\')
            }
            while (p.length > 1 && (p.endsWith("/") || p.endsWith("\\"))) {
                if (isWindows && p.length == 3 && p[1] == ':') {
                    break
                }
                p = p.substring(0, p.length - 1)
            }
            return p
        }

        private fun parentDirectory(path: String, isWindows: Boolean): String? {
            val clean = trimTrailingSeparators(path, isWindows)
            if (clean.isEmpty() || clean == "/") return null
            if (isWindows && clean.length == 3 && clean[1] == ':' && clean[2] == '\\') {
                return null
            }
            val sep = if (isWindows) '\\' else '/'
            val idx = clean.lastIndexOf(sep)
            if (idx <= 0) {
                return if (!isWindows && idx == 0 && clean.length > 1) "/" else null
            }
            if (isWindows && idx == 2 && clean[1] == ':') {
                return null // Never walk up to bare drive root like C:\
            }
            val parent = clean.substring(0, idx)
            return if (parent.isEmpty()) null else parent
        }

        private fun parseGatewayPortFromRuntimeJson(rawJson: String): Int? = try {
            val obj = JSONObject(rawJson.trim())
            val p = obj.optInt("gatewayPort", -1)
            if (p in 1..65535) p else null
        } catch (_: Throwable) {
            null
        }

        /**
         * Validates and parses `<standaloneDir>/paragrav-desktop-remote.json`.
         * Strictly restricts `byokConfigPath` to a valid non-traversal path ending in
         * `byok-config.json` so remote ReadFile/WriteFile can never target arbitrary files.
         */
        internal fun parseRemoteMetadata(
            targetUuid: String,
            rawJson: String,
            defaultWindows: Boolean,
        ): DesktopDescriptor? {
            return try {
                val obj = JSONObject(rawJson.trim())
                val fmt = obj.optString("format", "").trim()
                if (fmt.isNotEmpty() && fmt != REMOTE_META_FORMAT) {
                    return null
                }
                val byokPath = obj.optString("byokConfigPath", "").trim()
                if (!isValidByokConfigPath(byokPath)) {
                    return null
                }
                val gwPort = obj.optInt("gatewayPort", DEFAULT_DESKTOP_GATEWAY_PORT)
                if (gwPort !in 1..65535) {
                    return null
                }
                val isWin = if (obj.has("platform")) {
                    "windows".equals(obj.optString("platform", ""), ignoreCase = true) ||
                        RemoteByokCoordinator.isWindowsPath(byokPath)
                } else {
                    defaultWindows || RemoteByokCoordinator.isWindowsPath(byokPath)
                }
                val rawStatePath = obj.optString("localAiStatePath", "").trim()
                val rawCmdPath = obj.optString("localAiCmdPath", "").trim()
                val rawResPath = obj.optString("localAiResPath", "").trim()
                val localAiCapable = obj.optBoolean("localAiCapable", false) &&
                    isValidRemoteTargetFilePath(rawStatePath, LOCAL_AI_STATE_FILENAME) &&
                    isValidRemoteTargetFilePath(rawCmdPath, LOCAL_AI_CMD_FILENAME) &&
                    isValidRemoteTargetFilePath(rawResPath, LOCAL_AI_RES_FILENAME)
                val ambientJson = parseNormalizedAmbientThemeJson(obj.optJSONObject("ambientTheme"))
                DesktopDescriptor(
                    targetUuid = targetUuid,
                    product = obj.optString("product", "Paragrav Desktop").trim().ifEmpty { "Paragrav Desktop" },
                    version = obj.optString("version", "").trim(),
                    dataDir = obj.optString("dataDir", "").trim(),
                    byokConfigPath = byokPath,
                    gatewayPort = gwPort,
                    isWindows = isWin,
                    localAiCapable = localAiCapable,
                    localAiStatePath = if (localAiCapable) rawStatePath else "",
                    localAiCmdPath = if (localAiCapable) rawCmdPath else "",
                    localAiResPath = if (localAiCapable) rawResPath else "",
                    ambientThemeJson = ambientJson,
                )
            } catch (_: Throwable) {
                null
            }
        }

        internal fun parseNormalizedAmbientThemeJson(rawObj: JSONObject?): String? {
            if (rawObj == null) return null
            if (!rawObj.has("enabled") &&
                !rawObj.has("color") &&
                !rawObj.has("glass") &&
                !rawObj.has("glow") &&
                !rawObj.has("mode") &&
                !rawObj.has("breathe")
            ) {
                return null
            }
            val normalized = AmbientThemePrefs.normalize(
                AmbientThemeConfig(
                    enabled = rawObj.optBoolean("enabled", false),
                    color = rawObj.optString("color", AmbientThemePrefs.DEFAULT_COLOR),
                    glass = rawObj.optString("glass", AmbientThemePrefs.GLASS_BALANCED),
                    glow = rawObj.optString("glow", AmbientThemePrefs.GLOW_RICH),
                    mode = rawObj.optString("mode", AmbientThemePrefs.MODE_DARK),
                    breathe = rawObj.optBoolean("breathe", false),
                ),
            )
            return normalized.toJson()
        }

        internal fun isValidRemoteTargetFilePath(path: String, expectedBaseName: String): Boolean {
            if (path.isEmpty() || path.length > 1024) return false
            for (ch in path) {
                if (ch.code < 0x20 || ch.code == 0x7f) return false
            }
            // Reject Windows UNC / device paths (\\host\share\..., //host/share/..., \\?\...)
            // to prevent outbound SMB/NTLM credential leaks or device namespace abuse.
            if (path.startsWith("\\\\") || path.startsWith("//") || path.startsWith("\\/") || path.startsWith("/\\")) {
                return false
            }
            val isWindowsAbs = path.length >= 3 &&
                ((path[0] in 'A'..'Z') || (path[0] in 'a'..'z')) &&
                path[1] == ':' &&
                (path[2] == '\\' || path[2] == '/')
            val isPosixAbs = path.startsWith("/")
            if (!isWindowsAbs && !isPosixAbs) {
                return false
            }
            val normalized = path.replace('\\', '/')
            if (normalized.split('/').any { it == ".." }) return false
            val base = normalized.substringAfterLast('/')
            return base.equals(expectedBaseName, ignoreCase = true)
        }

        internal fun isValidByokConfigPath(path: String): Boolean =
            isValidRemoteTargetFilePath(path, BYOK_CONFIG_FILENAME)

        /**
         * Derives Paragrav Desktop's `<DataDir>` from `GetStandaloneDir` (for example
         * `<DataDir>/home/.gemini/antigravity-app/scratch`, `<DataDir>/home/.gemini/antigravity-app`,
         * or `<DataDir>/home/.gemini`) for Paragrav Desktop versions without
         * `paragrav-desktop-remote.json`.
         */
        internal fun deriveParagravDataDir(standaloneDir: String, isWindows: Boolean): String? {
            val trimmed = standaloneDir.trim().trimEnd('/', '\\')
            if (trimmed.isEmpty()) return null
            val norm = trimmed.replace('\\', '/')
            val marker = "/home/.gemini"
            val idx = if (isWindows) {
                norm.lastIndexOf(marker, ignoreCase = true)
            } else {
                norm.lastIndexOf(marker)
            }
            if (idx <= 0) return null
            val tail = norm.substring(idx + marker.length)
            if (tail.isNotEmpty() && !tail.startsWith("/")) {
                return null
            }
            val tailSegments = tail.trim('/').split('/').filter { it.isNotEmpty() }
            if (tailSegments.size > 2) return null
            val prefix = norm.substring(0, idx)
            if (prefix.isEmpty()) return null
            return if (isWindows) prefix.replace('/', '\\') else prefix
        }

        /**
         * Parses Desktop's `byok-config.json` (`agy-byok-desktop-state-v1` envelope or raw config).
         */
        internal fun parseStoredStatePayload(rawJson: String): Pair<JSONObject, JSONObject> {
            val root = JSONObject(rawJson.trim())
            val innerCfg = root.optJSONObject("config")
            val rawCfg = innerCfg ?: root
            val normalizedCfg = AiProfileStore.migrateAndNormalizeConfig(AiModelManager.getConfig(null), rawCfg)
            val rawSlots = root.optJSONObject("slotMap")
            val sanitizedSlots = sanitizeSlotMap(rawSlots)
            return Pair(normalizedCfg, sanitizedSlots)
        }

        internal fun sanitizeSlotMap(raw: JSONObject?): JSONObject {
            val clean = JSONObject()
            if (raw == null) return clean
            val keys = raw.keys()
            var count = 0
            while (keys.hasNext() && count < 512) {
                val k = keys.next()
                if (k.isEmpty() || k.length > 512 || k == "__proto__" || k == "constructor" || k == "prototype") {
                    continue
                }
                val v = raw.optInt(k, -1)
                if (v in 1500..1650) {
                    clean.put(k, v)
                    count++
                }
            }
            return clean
        }

        internal fun mergeSlotMaps(existingJson: String?, overrideJson: String?): JSONObject {
            val merged = try {
                if (!existingJson.isNullOrBlank()) sanitizeSlotMap(JSONObject(existingJson)) else JSONObject()
            } catch (_: Throwable) {
                JSONObject()
            }
            if (!overrideJson.isNullOrBlank()) {
                try {
                    val ov = sanitizeSlotMap(JSONObject(overrideJson))
                    val it = ov.keys()
                    while (it.hasNext() && merged.length() < 512) {
                        val k = it.next()
                        merged.put(k, ov.getInt(k))
                    }
                } catch (_: Throwable) {
                }
            }
            return merged
        }

        /**
         * Prevents Remote WebView profile tests from probing loopback or link-local
         * services on the Android device (SSRF protection, including alternative IP
         * encodings and optional DNS resolution checks).
         */
        internal fun checkRemoteTestUrlBlocked(rawUrl: String, resolveDns: Boolean = false): String? {
            val trimmed = rawUrl.trim()
            val uri = try {
                URI(trimmed)
            } catch (_: Throwable) {
                return "Invalid Base URL."
            }
            val scheme = uri.scheme?.lowercase(Locale.US) ?: ""
            if (scheme != "http" && scheme != "https") {
                return "Base URL must start with http:// or https://."
            }
            val rawHost = uri.host?.trim()?.lowercase(Locale.US) ?: ""
            val host = rawHost.removePrefix("[").removeSuffix("]")
            if (host.isEmpty()) {
                return "Base URL is missing a hostname."
            }
            val isLexicalBlockedHost = host == "localhost" ||
                host.endsWith(".localhost") ||
                host == "0.0.0.0" ||
                host == "::1" ||
                host == "::" ||
                host.startsWith("127.") ||
                host.startsWith("10.") ||
                host.startsWith("192.168.") ||
                host.startsWith("169.254.") ||
                host.startsWith("fe80:") ||
                (host.contains(':') && (host.startsWith("fc") || host.startsWith("fd"))) ||
                host.startsWith("::ffff:") ||
                host.startsWith("2002:") ||
                host.startsWith("2001:0:") ||
                host.startsWith("2001:0000:") ||
                host.startsWith("64:ff9b:") ||
                isAlternativeNumericIpv4Blocked(host)
            if (isLexicalBlockedHost) {
                return LOOPBACK_TEST_BLOCKED_MSG
            }
            if (resolveDns) {
                try {
                    val addrs = InetAddress.getAllByName(host)
                    for (addr in addrs) {
                        if (isBlockedInetAddress(addr)) {
                            return LOOPBACK_TEST_BLOCKED_MSG
                        }
                    }
                } catch (_: Throwable) {
                    // Let provider tester report DNS/connectivity error naturally.
                }
            }
            return null
        }

        private const val LOOPBACK_TEST_BLOCKED_MSG =
            "Localhost/loopback or private-network endpoints (e.g. Desktop Ollama or llama.cpp) " +
                "cannot be tested directly from Android. Save the profile to apply it on Desktop."

        private fun isBlockedInetAddress(addr: InetAddress): Boolean {
            if (addr.isLoopbackAddress ||
                addr.isAnyLocalAddress ||
                addr.isLinkLocalAddress ||
                addr.isSiteLocalAddress ||
                addr.isMulticastAddress
            ) {
                return true
            }
            val raw = addr.address
            if (raw.size == 4) {
                val b0 = raw[0].toInt() and 0xff
                val b1 = raw[1].toInt() and 0xff
                val b2 = raw[2].toInt() and 0xff
                if (b0 == 0 || b0 == 10 || b0 == 127) return true
                if (b0 == 100 && b1 in 64..127) return true // CGNAT 100.64.0.0/10
                if (b0 == 169 && b1 == 254) return true // Link-local / IMDS
                if (b0 == 172 && b1 in 16..31) return true // RFC 1918
                if (b0 == 192 && b1 == 168) return true // RFC 1918
                if (b0 == 192 && b1 == 0 && b2 == 0) return true // IETF protocol assignments
                if (b0 == 198 && (b1 == 18 || b1 == 19)) return true // Benchmark 198.18.0.0/15
            } else if (raw.size == 16) {
                val b0 = raw[0].toInt() and 0xff
                val b1 = raw[1].toInt() and 0xff
                // ULA fc00::/7
                if ((b0 and 0xfe) == 0xfc) return true
                // IPv4-mapped ::ffff:0:0/96
                val isV4Mapped = (0..9).all { raw[it].toInt() == 0 } &&
                    (raw[10].toInt() and 0xff) == 0xff &&
                    (raw[11].toInt() and 0xff) == 0xff
                if (isV4Mapped) return true
                // 6to4 2002::/16, Teredo 2001:0000::/32, NAT64 64:ff9b::/96 & 64:ff9b:1::/48
                if (b0 == 0x20 && b1 == 0x02) return true
                if (b0 == 0x20 && b1 == 0x01 && raw[2].toInt() == 0 && raw[3].toInt() == 0) return true
                if (b0 == 0x00 && b1 == 0x64 && (raw[2].toInt() and 0xff) == 0xff && (raw[3].toInt() and 0xff) == 0x9b) return true
            }
            return false
        }

        private fun isAlternativeNumericIpv4Blocked(host: String): Boolean {
            // Reject single-integer / hex / octal IPv4 obfuscations (e.g. 2130706433, 0x7f000001, 0177.0.0.1)
            // as well as RFC 1918, CGNAT, and link-local dotted IPv4 addresses.
            if (host.startsWith("0x") || host.all { it.isDigit() }) {
                return true
            }
            val parts = host.split('.')
            if (parts.size in 2..4 && parts.all { p -> p.isNotEmpty() && (p.startsWith("0x") || p.all { it.isDigit() }) }) {
                val first = parseIpv4Part(parts[0]) ?: return true
                val second = if (parts.size >= 2) parseIpv4Part(parts[1]) else null
                if (first == 0L || first == 10L || first == 127L) return true
                if (first == 100L && second != null && second in 64L..127L) return true
                if (first == 169L && second == 254L) return true
                if (first == 172L && second != null && second in 16L..31L) return true
                if (first == 192L && second == 168L) return true
                if (first == 198L && second != null && (second == 18L || second == 19L)) return true
            }
            return false
        }

        private fun parseIpv4Part(part: String): Long? = try {
            when {
                part.startsWith("0x") -> part.substring(2).toLong(16)
                part.length > 1 && part.startsWith("0") -> part.substring(1).toLong(8)
                else -> part.toLong(10)
            }
        } catch (_: Throwable) {
            null
        }

        internal fun formatUtcIso8601(epochMs: Long): String {
            val sdf = SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss.SSS'Z'", Locale.US)
            sdf.timeZone = TimeZone.getTimeZone("UTC")
            return sdf.format(Date(epochMs))
        }
    }
}
