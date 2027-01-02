package com.paragrav.ai

import android.content.Context
import android.util.Base64
import android.util.Log
import android.widget.Toast
import com.paragrav.BuildConfig
import com.paragrav.engine.opencode.EngineManager
import com.paragrav.engine.opencode.OpenCodeSupervisor
import com.paragrav.gateway.SystemGatewayServer
import com.paragrav.oauth.GoogleAccountManager
import com.paragrav.oauth.OAuthTokenStore
import com.paragrav.ui.MainActivity
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedReader
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileInputStream
import java.io.IOException
import java.io.InputStream
import java.io.InputStreamReader
import java.io.OutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLDecoder
import java.nio.charset.StandardCharsets
import java.util.ArrayList
import java.util.Collections
import java.util.HashMap
import java.util.HashSet
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap
import java.util.regex.Pattern

/**
 * Manages AI Provider configurations, multi-profile API Keys, automatic failover,
 * and custom model catalogs. Injects `AGY_LLM_GATEWAY_*` / `GEMINI_API_KEY` environment
 * variables into `language_server` (the only channel `language_server` reads its gateway
 * configuration from; it has no settings file of its own).
 */
object AiModelManager {

    private const val TAG = "AiModelManager"
    private const val PREFS_NAME = "agy_ai_models_prefs"
    private const val KEY_CONFIG_JSON = "config_json_v1"
    private const val KEY_HEALTH_JSON = "profile_health_v1"
    private const val KEY_SLOT_MAP_JSON = "byok_slot_map_v1"

    internal const val BYOK_SETUP_MODEL_ID = "byok-setup-required"
    internal const val BYOK_ORCHESTRATOR_MODEL_ID = "gemini-pro-orchestrator-hybrid"
    internal const val GATEWAY_TOKEN_HEADER = "X-Agy-Gateway-Token"

    @JvmStatic
    internal fun isOrchestratorModelId(modelId: String?): Boolean {
        if (modelId.isNullOrBlank()) return false
        val low = modelId.trim().lowercase(Locale.US)
        return low == BYOK_ORCHESTRATOR_MODEL_ID ||
            low == "gemini-pro-orchestrator" ||
            low == "gemini-pro-coordinator" ||
            low.startsWith("gemini-pro-orchestrator-")
    }
    private const val MAX_GATEWAY_TOKEN_FILE_BYTES = 4096
    internal const val BYOK_SETUP_ERROR =
        "No API key configured yet. Open Settings -> Account -> " +
            "AI Models & API Keys to add your API key (BYOK), or sign in with Google."

    private const val MAX_STREAM_READ_BYTES = 16 * 1024 * 1024
    private const val IO_BUF_SIZE = 8192
    private const val SSE_READER_BUF_CHARS = 16 * 1024

    private val WHITESPACE_PATTERN: Pattern = Pattern.compile("\\s+")
    private val SSE_HEADERS_BYTES = (
        "HTTP/1.1 200 OK\r\n" +
            "Content-Type: text/event-stream; charset=utf-8\r\n" +
            "Transfer-Encoding: chunked\r\n" +
            "Cache-Control: no-cache\r\n" +
            "Connection: close\r\n\r\n"
        ).toByteArray(StandardCharsets.UTF_8)
    private val SSE_DONE_BYTES = "data: [DONE]\n\n".toByteArray(StandardCharsets.UTF_8)

    @Volatile private var coreRunningInGatewayMode: Boolean = false
    @Volatile private var coreGatewayWireProtocol: String = ""
    private val LAUNCH_USE_LOCAL_PROXY_OVERRIDE = ThreadLocal<Boolean?>()
    private val CONFIG_LOCK = Any()
    private val HEALTH_PREFS_LOCK = Any()
    private val SLOT_MAP_LOCK = Any()
    @Volatile private var healthLoaded: Boolean = false
    @Volatile private var lastSwitchToastMs: Long = 0L

    private val CAPABILITY_SYNCED_PROFILES: MutableSet<String> =
        Collections.newSetFromMap(ConcurrentHashMap<String, Boolean>())
    private val CAPABILITY_SYNC_IN_FLIGHT: MutableSet<String> =
        Collections.newSetFromMap(ConcurrentHashMap<String, Boolean>())
    private val DISCOVERED_EFFORT_LIST_KEYS = arrayOf(
        "supportedEfforts", "supported_efforts",
        "reasoningEfforts", "reasoning_efforts",
        "effortLevels", "effort_levels",
        "reasoningEffortLevels", "reasoning_effort_levels",
        "efforts", "effort"
    )
    private val DISCOVERED_EFFORT_LEVEL_KEYS = arrayOf("levels")

    private val CACHED_MODEL_CAPABILITIES: ConcurrentHashMap<String, Map<String, JSONObject>> =
        ConcurrentHashMap()

    internal enum class AttemptOutcome {
        SUCCEEDED,
        FAILOVER_RETRYABLE,
        TERMINAL_ERROR,
        COMMITTED_ERROR
    }

    internal class AttemptResult(
        @JvmField val outcome: AttemptOutcome,
        @JvmField val decision: AiProfileHealth.FailureDecision?,
        @JvmField val httpStatus: Int,
        @JvmField val contentType: String,
        @JvmField val errorBody: String
    ) {
        companion object {
            @JvmStatic
            fun success(): AttemptResult = AttemptResult(AttemptOutcome.SUCCEEDED, null, 200, "", "")

            @JvmStatic
            fun retryable(d: AiProfileHealth.FailureDecision?, status: Int, body: String): AttemptResult =
                AttemptResult(AttemptOutcome.FAILOVER_RETRYABLE, d, status, "application/json", body)

            @JvmStatic
            fun terminal(status: Int, contentType: String, body: String): AttemptResult =
                AttemptResult(AttemptOutcome.TERMINAL_ERROR, null, status, contentType, body)

            @JvmStatic
            fun committedError(): AttemptResult = AttemptResult(AttemptOutcome.COMMITTED_ERROR, null, 0, "", "")
        }
    }

    private fun logWarnSafe(msg: String) {
        try {
            Log.w(TAG, msg)
        } catch (_: Throwable) {
        }
    }

    private fun logInfoSafe(msg: String) {
        try {
            Log.i(TAG, msg)
        } catch (_: Throwable) {
        }
    }

    private fun logErrorSafe(msg: String) {
        try {
            Log.e(TAG, msg)
        } catch (_: Throwable) {
        }
    }

    // -------------------------------------------------------------------------
    // Config & Profile Health Persistence
    // -------------------------------------------------------------------------

    @JvmStatic
    fun getConfig(context: Context?): JSONObject {
        synchronized(CONFIG_LOCK) {
            val defaults = buildDefaultConfig()
            if (context == null) {
                return AiProfileStore.migrateAndNormalizeConfig(defaults, JSONObject())
            }
            val app = context.applicationContext ?: context
            val prefs = app.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            val raw = prefs.getString(KEY_CONFIG_JSON, null)
            if (raw.isNullOrEmpty()) {
                return AiProfileStore.migrateAndNormalizeConfig(defaults, JSONObject())
            }
            return try {
                val saved = JSONObject(raw)
                AiProfileStore.migrateAndNormalizeConfig(defaults, saved)
            } catch (e: Exception) {
                logWarnSafe("Failed to parse saved AI config, using defaults: ${e.message}")
                AiProfileStore.migrateAndNormalizeConfig(defaults, JSONObject())
            }
        }
    }

    @JvmStatic
    fun getConfigJson(context: Context?): String = getConfig(context).toString()

    /**
     * Atomically reads, transforms, and persists the AI configuration under [CONFIG_LOCK]
     * so concurrent writers (e.g. `LocalLlmManager.syncAiProfile` vs UI saves or failover)
     * cannot lose updates via TOCTOU read-modify-write races.
     */
    @JvmStatic
    internal fun updateConfigLocked(context: Context?, mutator: (JSONObject) -> JSONObject): Boolean {
        if (context == null) return false
        val appContext = context.applicationContext ?: context
        return synchronized(CONFIG_LOCK) {
            try {
                val existing = getConfig(appContext)
                val updated = mutator(existing)
                saveConfigJson(appContext, updated.toString())
            } catch (e: Exception) {
                logErrorSafe("Failed to atomically update AI config: ${e.message}")
                false
            }
        }
    }

    @JvmStatic
    fun saveConfigJson(context: Context?, jsonStr: String?): Boolean {
        if (context == null || jsonStr.isNullOrEmpty()) {
            return false
        }
        return try {
            val appContext = context.applicationContext ?: context
            ensureHealthLoaded(appContext)
            val mergedJson = synchronized(CONFIG_LOCK) {
                val oldCfg = getConfig(appContext)
                val oldById = HashMap<String, AiProfileStore.ProfileSpec>()
                for (s in AiProfileStore.extractSpecs(oldCfg)) {
                    oldById[s.id] = s
                }

                val incoming = JSONObject(jsonStr)
                val merged = AiProfileStore.migrateAndNormalizeConfig(buildDefaultConfig(), incoming)

                val health = AiProfileHealth.getInstance()
                val newSpecs = AiProfileStore.extractSpecs(merged)
                val newById = HashMap<String, AiProfileStore.ProfileSpec>(newSpecs.size * 2)
                for (n in newSpecs) {
                    newById[n.id] = n
                    val prev = oldById[n.id]
                    if (prev == null ||
                        prev.apiKey != n.apiKey ||
                        prev.baseUrl != n.baseUrl ||
                        prev.wireProtocol != n.wireProtocol ||
                        prev.enabled != n.enabled
                    ) {
                        health.clearProfile(n.id)
                        invalidateCapabilityCacheForSpec(n)
                        if (prev != null) {
                            invalidateCapabilityCacheForSpec(prev)
                        }
                    }
                }
                for ((oldId, oldSpec) in oldById) {
                    if (!newById.containsKey(oldId)) {
                        health.clearProfile(oldId)
                        invalidateCapabilityCacheForSpec(oldSpec)
                    }
                }

                val outJson = merged.toString()
                val prefs = appContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                prefs.edit().putString(KEY_CONFIG_JSON, outJson).commit()
                outJson
            }
            if (GoByokSidecar.isRunning()) {
                try {
                    GoByokSidecar.syncConfigFile(appContext.filesDir, mergedJson)
                } catch (t: Throwable) {
                    logWarnSafe("GoByokSidecar.syncConfigFile failed: ${t.message}")
                }
            }
            try {
                if (com.paragrav.engine.opencode.OpenCodePrefs.isAutoSyncByok(appContext)) {
                    OpenCodeSupervisor.syncConfigForContext(appContext)
                    if (EngineManager.isOpenCodeRunning()) {
                        EngineManager.reloadOpenCodeUpstreamAsync()
                    }
                }
            } catch (t: Throwable) {
                logWarnSafe("OpenCode config sync failed: ${t.message}")
            }
            true
        } catch (e: Exception) {
            logErrorSafe("Failed to save AI config: ${e.message}")
            false
        }
    }

    @JvmStatic
    fun ensureHealthLoaded(context: Context?) {
        if (context == null || healthLoaded) {
            return
        }
        val app = context.applicationContext ?: context
        synchronized(HEALTH_PREFS_LOCK) {
            if (healthLoaded) {
                return
            }
            try {
                val prefs = app.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                val raw = prefs.getString(KEY_HEALTH_JSON, null)
                val health = AiProfileHealth.getInstance()
                if (!raw.isNullOrEmpty()) {
                    health.loadFromPersistJson(raw, System.currentTimeMillis())
                }
                health.setPersistCallback(Runnable { persistHealthSnapshot(app) })
            } catch (e: Exception) {
                logWarnSafe("Failed to load persisted profile health: ${e.message}")
            }
            healthLoaded = true
        }
    }

    private fun persistHealthSnapshot(app: Context?) {
        if (app == null) return
        synchronized(HEALTH_PREFS_LOCK) {
            try {
                val json = AiProfileHealth.getInstance().toPersistJson(System.currentTimeMillis())
                app.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                    .edit()
                    .putString(KEY_HEALTH_JSON, json)
                    .apply()
            } catch (_: Exception) {
            }
        }
    }

    @JvmStatic
    fun getProfileHealthJson(context: Context?): String {
        ensureHealthLoaded(context)
        val cfg = getConfig(context)
        val activeId = cfg.optString("activeProfileId", "")
        return AiProfileHealth.getInstance()
            .toStatusJson(System.currentTimeMillis(), activeId)
            .toString()
    }

    @JvmStatic
    fun getTelemetryJson(context: Context?, queryJson: String?): String =
        AiTelemetryStore.queryJson(
            context,
            queryJson,
            GoByokSidecar.fetchTelemetryPayload(context?.filesDir),
        )

    @JvmStatic
    fun resetTelemetry(context: Context?) {
        AiTelemetryStore.reset(context)
        GoByokSidecar.resetTelemetry(context?.filesDir)
    }

    private fun invalidateCapabilityCacheForSpec(spec: AiProfileStore.ProfileSpec) {
        if (spec.id.isNotEmpty()) {
            CAPABILITY_SYNCED_PROFILES.remove(spec.id)
            CACHED_MODEL_CAPABILITIES.remove(spec.id)
        }
        val normUrl = normalizeBaseUrlKey(spec.baseUrl)
        if (normUrl.isNotEmpty()) {
            val proto = normalizeWireProtocol(spec.wireProtocol, spec.providerId)
            val syncKey = "$normUrl|$proto"
            CAPABILITY_SYNCED_PROFILES.remove(syncKey)
            CACHED_MODEL_CAPABILITIES.remove(syncKey)
        }
    }

    @JvmStatic
    fun resetProfileHealth(context: Context?, profileId: String?) {
        ensureHealthLoaded(context)
        if (profileId == null || profileId.trim().isEmpty()) {
            AiProfileHealth.getInstance().clearAll()
            CAPABILITY_SYNCED_PROFILES.clear()
            CACHED_MODEL_CAPABILITIES.clear()
        } else {
            val pid = profileId.trim()
            AiProfileHealth.getInstance().clearProfile(pid)
            CAPABILITY_SYNCED_PROFILES.remove(pid)
            CACHED_MODEL_CAPABILITIES.remove(pid)
            if (context != null) {
                val cfg = getConfig(context)
                for (spec in AiProfileStore.extractSpecs(cfg)) {
                    if (spec.id == pid) {
                        invalidateCapabilityCacheForSpec(spec)
                    }
                }
            }
        }
    }

    /**
     * Tests an API profile and updates [AiProfileHealth] accurately:
     * free `GET /v1/models` clears only transient errors (preserving `STATUS_EXHAUSTED`),
     * whereas live probes clear all errors and HTTP failures record typed cooldown/exhaustion.
     */
    @JvmStatic
    fun testProfileAndFetchModels(
        context: Context?,
        profileId: String?,
        providerId: String?,
        baseUrl: String?,
        apiKey: String?,
        wireProtocol: String?
    ): String {
        if (context != null) {
            ensureHealthLoaded(context)
        }
        val raw = fetchModelsFromProviderNoRedirects(providerId, baseUrl, apiKey, wireProtocol)
        if (context == null || profileId.isNullOrEmpty()) {
            return raw
        }
        try {
            val res = JSONObject(raw)
            val health = AiProfileHealth.getInstance()
            val now = System.currentTimeMillis()
            val pid = profileId.trim()
            if (res.optBoolean("ok", false)) {
                if (res.optBoolean("verifiedViaProbe", false)) {
                    health.recordSuccess(pid, now)
                } else {
                    health.clearTransientIfNotExhausted(pid)
                }
            } else {
                val status = res.optInt("status", 0)
                if (status > 0) {
                    val cfg = getConfig(context)
                    val cdMs = maxOf(
                        30L,
                        cfg.optLong("failoverCooldownSeconds", AiProfileStore.DEFAULT_COOLDOWN_SECONDS.toLong())
                    ) * 1000L
                    val err = res.optString("error", "")
                    val decision = AiProfileHealth.classifyHttpFailure(status, err, null, cdMs, now)
                    if (decision.shouldFailover) {
                        health.recordFailure(pid, decision, now)
                    }
                }
            }
        } catch (_: Exception) {
        }
        return raw
    }

    // -------------------------------------------------------------------------
    // Capabilities Sync & Stable Slot Allocation
    // -------------------------------------------------------------------------

    private fun normalizeBaseUrlKey(rawBaseUrl: String?): String {
        var s = rawBaseUrl?.trim()?.lowercase(Locale.US) ?: ""
        while (s.endsWith("/")) {
            s = s.substring(0, s.length - 1)
        }
        when {
            s.endsWith("/chat/completions") -> s = s.substring(0, s.length - "/chat/completions".length)
            s.endsWith("/messages") -> s = s.substring(0, s.length - "/messages".length)
            s.endsWith("/models") -> s = s.substring(0, s.length - "/models".length)
        }
        while (s.endsWith("/")) {
            s = s.substring(0, s.length - 1)
        }
        return s
    }

    @JvmOverloads
    @JvmStatic
    @Throws(Exception::class)
    internal fun applyCapabilitiesToModelsArray(
        profModels: JSONArray?,
        byId: Map<String, JSONObject>?,
        isManagedLocal: Boolean = false
    ): Boolean {
        if (profModels == null || byId == null) {
            return false
        }
        var changed = false
        for (i in 0 until profModels.length()) {
            val pm = profModels.optJSONObject(i) ?: continue
            val rawId = pm.optString("modelId", "").trim()
            val fm = byId[rawId.lowercase(Locale.US)]
            if (fm != null) {
                val fe = fm.optJSONArray("supportedEfforts")
                if (fe != null) {
                    pm.put("supportedEfforts", JSONArray(fe.toString()))
                    changed = true
                } else if (!pm.has("supportedEfforts")) {
                    pm.put("supportedEfforts", JSONArray())
                    changed = true
                }
                val defEf = fm.optString("defaultEffort", "")
                if (defEf.isNotEmpty()) {
                    pm.put("defaultEffort", defEf)
                }
                if (fm.has("supportsThinking")) {
                    pm.put("supportsThinking", fm.optBoolean("supportsThinking", false))
                }
                // For managedLocalLlm / local-huggingface profiles, NEVER overwrite configured
                // maxTokens with meta.n_ctx_train from /v1/models; only trust live /props n_ctx.
                val canUpdateCtx = !isManagedLocal || fm.optBoolean("liveServerCtx", false)
                if (canUpdateCtx) {
                    val curMaxTokens = pm.optLong("maxTokens", 0L)
                    val discMaxTokens = fm.optLong("maxTokens", 0L)
                    // Do not clobber a known larger configured context window with a generic 128K discovery fallback.
                    if (discMaxTokens > 0L && (curMaxTokens <= 0L || discMaxTokens > 131072L || curMaxTokens <= 131072L)) {
                        pm.put("maxTokens", discMaxTokens)
                    }
                    val discMaxOut = fm.optLong("maxOutputTokens", 0L)
                    if (discMaxOut > 0L) {
                        pm.put("maxOutputTokens", discMaxOut)
                    }
                }
            } else if (!pm.has("supportedEfforts")) {
                pm.put("supportedEfforts", JSONArray())
                changed = true
            }
        }
        return changed
    }

    /**
     * Synchronously ensures `supportedEfforts`/`defaultEffort` are populated from the
     * provider's `/models` endpoint once per normalized baseUrl/protocol per process when any
     * enabled model lacks effort metadata.
     */
    @JvmStatic
    fun ensureCapabilitiesSynced(context: Context?, spec: AiProfileStore.ProfileSpec?): Boolean {
        if (context == null || spec == null || spec.rawJson == null || spec.id.isEmpty()) {
            return false
        }
        val mArr = spec.rawJson.optJSONArray("models")
        if (mArr == null || mArr.length() == 0) {
            return false
        }
        var missingMetadata = false
        val schemaVer = spec.rawJson.optInt("capabilitiesSchemaVersion", 0)
        val isNonLocal = !CloudCodeHybridProxy.isLocalProfile(spec)
        for (i in 0 until mArr.length()) {
            val m = mArr.optJSONObject(i)
            if (m != null && m.optBoolean("enabled", true) && !m.has("supportedEfforts")) {
                missingMetadata = true
                break
            }
            if (isNonLocal && schemaVer < AiProfileStore.CAPABILITIES_SCHEMA_VERSION && m != null && m.optBoolean("enabled", true)) {
                if ("commandcode".equals(spec.providerId, ignoreCase = true)) {
                    missingMetadata = true
                    break
                }
                if (m.optBoolean("supportsThinking", false) && (m.optJSONArray("supportedEfforts")?.length() ?: 0) == 0) {
                    missingMetadata = true
                    break
                }
            }
        }
        if (!missingMetadata) {
            CAPABILITY_SYNCED_PROFILES.add(spec.id)
            return false
        }

        val normUrl = normalizeBaseUrlKey(spec.baseUrl)
        val proto = normalizeWireProtocol(spec.wireProtocol, spec.providerId)
        val syncKey = if (normUrl.isEmpty()) spec.id else "$normUrl|$proto"

        return try {
            var byId = CACHED_MODEL_CAPABILITIES[syncKey]
            if (byId == null) {
                if (CAPABILITY_SYNCED_PROFILES.contains(syncKey) || !CAPABILITY_SYNC_IN_FLIGHT.add(syncKey)) {
                    return false
                }
                try {
                    val raw = fetchModelsFromProviderInternal(
                        spec.providerId, spec.baseUrl, spec.apiKey, spec.wireProtocol, 4000, 5000, false
                    )
                    val res = JSONObject(raw)
                    if (!res.optBoolean("ok", false)) {
                        return false
                    }
                    val fetched = res.optJSONArray("models")
                    if (fetched == null || fetched.length() == 0) {
                        return false
                    }
                    val built = HashMap<String, JSONObject>(fetched.length() * 2)
                    for (i in 0 until fetched.length()) {
                        val fm = fetched.optJSONObject(i) ?: continue
                        val fid = fm.optString("modelId", "").trim()
                        if (fid.isNotEmpty()) {
                            built[fid.lowercase(Locale.US)] = fm
                        }
                    }
                    if (built.isEmpty()) {
                        return false
                    }
                    CACHED_MODEL_CAPABILITIES[syncKey] = built
                    CAPABILITY_SYNCED_PROFILES.add(syncKey)
                    byId = built
                } finally {
                    CAPABILITY_SYNC_IN_FLIGHT.remove(syncKey)
                }
            }

            val specManagedLocal = CloudCodeHybridProxy.isManagedLocalProfile(spec)
            val inPlaceUpdated = applyCapabilitiesToModelsArray(mArr, byId, specManagedLocal)
            if (spec.rawJson.optInt("capabilitiesSchemaVersion", 0) != AiProfileStore.CAPABILITIES_SCHEMA_VERSION) {
                spec.rawJson.put("capabilitiesSchemaVersion", AiProfileStore.CAPABILITIES_SCHEMA_VERSION)
            }

            val appContext = context.applicationContext ?: context
            var configChanged = false
            var syncedCfgJson: String? = null
            synchronized(CONFIG_LOCK) {
                val cfg = getConfig(appContext)
                val profiles = cfg.optJSONArray("profiles")
                if (profiles != null) {
                    for (i in 0 until profiles.length()) {
                        val p = profiles.optJSONObject(i) ?: continue
                        val pid = p.optString("id", "")
                        val pNorm = normalizeBaseUrlKey(p.optString("baseUrl", ""))
                        if (spec.id == pid || (normUrl.isNotEmpty() && normUrl == pNorm)) {
                            CAPABILITY_SYNCED_PROFILES.add(pid)
                            val pmArr = p.optJSONArray("models")
                            val pManagedLocal = CloudCodeHybridProxy.isManagedLocalProfileJson(p)
                            if (applyCapabilitiesToModelsArray(pmArr, byId, pManagedLocal)) {
                                configChanged = true
                            }
                            if (p.optInt("capabilitiesSchemaVersion", 0) != AiProfileStore.CAPABILITIES_SCHEMA_VERSION) {
                                p.put("capabilitiesSchemaVersion", AiProfileStore.CAPABILITIES_SCHEMA_VERSION)
                                configChanged = true
                            }
                        }
                    }
                }
                if (configChanged) {
                    val cfgJson = cfg.toString()
                    val prefs = appContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                    prefs.edit().putString(KEY_CONFIG_JSON, cfgJson).commit()
                    syncedCfgJson = cfgJson
                }
            }
            if (syncedCfgJson != null && GoByokSidecar.isRunning()) {
                try {
                    GoByokSidecar.syncConfigFile(appContext.filesDir, syncedCfgJson!!)
                } catch (t: Throwable) {
                    logWarnSafe("GoByokSidecar.syncConfigFile failed after capability sync: ${t.message}")
                }
            }
            CAPABILITY_SYNCED_PROFILES.add(spec.id)
            inPlaceUpdated
        } catch (_: Throwable) {
            false
        }
    }

    /**
     * Allocates a deterministic placeholder slot in `[BYOK_PLACEHOLDER_START, BYOK_PLACEHOLDER_MAX)`
     * for a given BYOK model key, persisting across catalog refreshes so active conversations
     * and Orchestrator prefs never shift slots.
     */
    @JvmStatic
    fun allocateStableByokSlot(
        context: Context?,
        modelKey: String?,
        activeKeys: Set<String>?
    ): Int {
        if (context == null || modelKey.isNullOrEmpty()) {
            return AiProfileStore.BYOK_PLACEHOLDER_START
        }
        val app = context.applicationContext ?: context
        synchronized(SLOT_MAP_LOCK) {
            return try {
                val prefs = app.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                val raw = prefs.getString(KEY_SLOT_MAP_JSON, "{}")
                val map = if (raw.isNullOrEmpty()) JSONObject() else JSONObject(raw)
                val existing = map.optInt(modelKey, -1)
                if (existing in AiProfileStore.BYOK_PLACEHOLDER_START until AiProfileStore.BYOK_PLACEHOLDER_MAX) {
                    return existing
                }

                val used = HashSet<Int>()
                val keys = map.keys()
                while (keys.hasNext()) {
                    val k = keys.next()
                    val slot = map.optInt(k, -1)
                    if (slot in AiProfileStore.BYOK_PLACEHOLDER_START until AiProfileStore.BYOK_PLACEHOLDER_MAX) {
                        used.add(slot)
                    }
                }

                var chosen = -1
                for (s in AiProfileStore.BYOK_PLACEHOLDER_START until AiProfileStore.BYOK_PLACEHOLDER_MAX) {
                    if (!used.contains(s)) {
                        chosen = s
                        break
                    }
                }

                // If all 150 slots were previously used, evict an inactive key first.
                if (chosen < 0) {
                    var victimKey: String? = null
                    var victimSlot = -1
                    val it = map.keys()
                    while (it.hasNext()) {
                        val k = it.next()
                        if (activeKeys == null || !activeKeys.contains(k)) {
                            val s = map.optInt(k, -1)
                            if (s in AiProfileStore.BYOK_PLACEHOLDER_START until AiProfileStore.BYOK_PLACEHOLDER_MAX) {
                                victimKey = k
                                victimSlot = s
                                break
                            }
                        }
                    }
                    if (victimKey != null) {
                        map.remove(victimKey)
                        chosen = victimSlot
                    } else {
                        chosen = AiProfileStore.BYOK_PLACEHOLDER_START
                        // Evict any existing occupant of BYOK_PLACEHOLDER_START so slot map stays 1:1.
                        val toRemove = ArrayList<String>()
                        val dupIt = map.keys()
                        while (dupIt.hasNext()) {
                            val k = dupIt.next()
                            if (map.optInt(k, -1) == chosen) {
                                toRemove.add(k)
                            }
                        }
                        for (k in toRemove) {
                            map.remove(k)
                        }
                    }
                }

                map.put(modelKey, chosen)
                prefs.edit().putString(KEY_SLOT_MAP_JSON, map.toString()).apply()
                chosen
            } catch (_: Exception) {
                AiProfileStore.BYOK_PLACEHOLDER_START
            }
        }
    }

    /**
     * Reverse lookup of [allocateStableByokSlot]: maps a catalog placeholder enum such as
     * `MODEL_PLACEHOLDER_M1520` back to its `agy-byok::` model key, or `null`.
     */
    @JvmStatic
    fun resolveByokModelKeyForSlot(context: Context?, slot: Int): String? {
        if (context == null || slot <= 0) {
            return null
        }
        val app = context.applicationContext ?: context
        synchronized(SLOT_MAP_LOCK) {
            try {
                val prefs = app.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                val raw = prefs.getString(KEY_SLOT_MAP_JSON, "{}")
                if (raw.isNullOrEmpty()) return null
                val map = JSONObject(raw)
                val keys = map.keys()
                while (keys.hasNext()) {
                    val k = keys.next()
                    if (map.optInt(k, -1) == slot) {
                        return k
                    }
                }
            } catch (_: Exception) {
            }
        }
        return null
    }

    // -------------------------------------------------------------------------
    // Mode Resolution & Environment Injection
    // -------------------------------------------------------------------------

    @JvmStatic
    internal fun shouldUseHybridGoogleMode(hasOAuthToken: Boolean, pendingAddAccount: Boolean): Boolean =
        hasOAuthToken || pendingAddAccount

    @JvmStatic
    internal fun shouldUseLocalGatewayMode(hasOAuthToken: Boolean, pendingAddAccount: Boolean): Boolean =
        !shouldUseHybridGoogleMode(hasOAuthToken, pendingAddAccount)

    @JvmStatic
    fun isCoreRunningInGatewayMode(): Boolean = coreRunningInGatewayMode

    @JvmStatic
    fun getCoreGatewayWireProtocol(): String = coreGatewayWireProtocol

    /**
     * Resolves the gateway wire protocol (`"genai"`) that `language_server` will boot with
     * in Pure BYOK mode (`hybridMode == false`), or `""` in Hybrid mode.
     *
     * Pure BYOK always runs on `/v1beta/models` (`genai`) so `language_server` reads
     * `inputTokenLimit` and `outputTokenLimit` for every profile instead of falling back to
     * 200,000 - 65,535 = 134,465 tokens in `/v1/models` (`openai`) mode.
     */
    @JvmStatic
    internal fun resolvePureByokGatewayWireProtocol(hybridMode: Boolean, cfg: JSONObject?): String {
        if (hybridMode) return ""
        return "genai"
    }

    /**
     * Returns `true` when the saved Pure BYOK configuration can be served live by the
     * currently running `language_server` gateway process without restarting it.
     *
     * - When `language_server` is running in `"genai"` gateway mode (`/v1beta/models`),
     *   EVERY Pure BYOK configuration is compatible live: OpenAI, Anthropic, Gemini,
     *   CommandCode, Custom, Local AI, Multi-Provider, and Setup/Disabled
     *   (`byok-setup-required`).
     * - When `language_server` was booted in legacy `"openai"` gateway mode (`/v1/models`),
     *   it is incompatible so saving triggers a one-time clean switch to `"genai"` mode.
     */
    @JvmStatic
    internal fun isPureByokConfigCompatibleWithRunningGateway(
        runningInGatewayMode: Boolean,
        runningWireProtocol: String?,
        cfg: JSONObject?,
    ): Boolean {
        if (!runningInGatewayMode) return false
        val proto = runningWireProtocol?.trim()?.lowercase(Locale.US) ?: ""
        return proto == "genai"
    }

    /**
     * Pure JVM-testable decision for `AndroidBridge.saveAiConfig` in Pure BYOK mode:
     * returns `true` when saving should refresh `language_server`'s gateway model cache
     * in-place without restarting the core or reloading the WebView.
     */
    @JvmStatic
    internal fun shouldLiveRefreshPureByokSave(
        hasOAuthToken: Boolean,
        wasPendingAddAccount: Boolean,
        coreServerUrlPresent: Boolean,
        coreRestarting: Boolean,
        coreRunningInGatewayMode: Boolean,
        runningGatewayWireProtocol: String?,
        cfg: JSONObject?,
    ): Boolean = !hasOAuthToken &&
        !wasPendingAddAccount &&
        coreServerUrlPresent &&
        !coreRestarting &&
        isPureByokConfigCompatibleWithRunningGateway(
            coreRunningInGatewayMode,
            runningGatewayWireProtocol,
            cfg,
        )

    @JvmStatic
    internal fun shouldAdvertiseByokOrchestrator(byokEnabled: Boolean, usableProfileCount: Int): Boolean =
        byokEnabled && usableProfileCount > 0

    @JvmStatic
    fun shouldUseLocalCloudCodeProxy(
        hybridMode: Boolean,
        byokEnabled: Boolean,
        usableByokProfileCount: Int,
        hasSwitchedAccountOverride: Boolean
    ): Boolean = hybridMode && ((byokEnabled && usableByokProfileCount > 0) || hasSwitchedAccountOverride)

    @JvmStatic
    fun shouldUseLocalCloudCodeProxy(
        context: Context?,
        hasSwitchedAccountOverride: Boolean
    ): Boolean {
        if (context == null) return false
        val app = context.applicationContext ?: context
        val hybridMode = isHybridModeActive(app)
        if (!hybridMode) return false
        if (hasSwitchedAccountOverride) return true
        val cfg = getConfig(app)
        if (!cfg.optBoolean("enabled", false)) return false
        val usable = filterUsableSpecs(AiProfileStore.extractSpecs(cfg))
        return shouldUseLocalCloudCodeProxy(true, true, usable.size, false)
    }

    @JvmStatic
    fun isHybridModeActive(context: Context?): Boolean {
        if (context == null) return false
        val app = context.applicationContext ?: context
        return shouldUseHybridGoogleMode(
            OAuthTokenStore.hasToken(app),
            GoogleAccountManager.isPendingAddAccount(app)
        )
    }

    @JvmStatic
    fun isPureByokMode(context: Context?): Boolean =
        !isHybridModeActive(context) && getConfig(context).optBoolean("enabled", false)

    @JvmStatic
    fun isMultiProviderMode(context: Context?): Boolean {
        val cfg = getConfig(context)
        return cfg.optBoolean("multiProviderMode", false) ||
            "multi" == cfg.optString("activeProvider", "")
    }

    @JvmStatic
    fun getUsableProfilesForHybrid(context: Context?): List<AiProfileStore.ProfileSpec> {
        ensureHealthLoaded(context)
        val cfg = getConfig(context)
        val allSpecs = AiProfileStore.extractSpecs(cfg)
        val usable = filterUsableSpecs(allSpecs)
        if (usable.isEmpty()) return usable
        val activeId = cfg.optString("activeProfileId", "")
        val multiMode = cfg.optBoolean("multiProviderMode", false) ||
            "multi" == cfg.optString("activeProvider", "")
        if (!multiMode) {
            val picked = AiProfileStore.selectFirstHealthyProfile(
                usable, activeId, AiProfileHealth.getInstance(), System.currentTimeMillis()
            )
            return if (picked != null) Collections.singletonList(picked) else Collections.emptyList()
        }
        val active = resolveActiveSpec(usable, allSpecs, activeId)
        val out = ArrayList<AiProfileStore.ProfileSpec>(usable.size)
        if (active != null) {
            out.add(active)
        }
        for (s in usable) {
            if (active == null || active.id != s.id) {
                out.add(s)
            }
        }
        return out
    }

    @JvmStatic
    fun runWithLaunchCloudCodeProxyMode(useLocalCloudCodeProxy: Boolean, action: Runnable?) {
        if (action == null) return
        val prev = LAUNCH_USE_LOCAL_PROXY_OVERRIDE.get()
        LAUNCH_USE_LOCAL_PROXY_OVERRIDE.set(useLocalCloudCodeProxy)
        try {
            action.run()
        } finally {
            if (prev == null) {
                LAUNCH_USE_LOCAL_PROXY_OVERRIDE.remove()
            } else {
                LAUNCH_USE_LOCAL_PROXY_OVERRIDE.set(prev)
            }
        }
    }

    @JvmStatic
    internal fun getLaunchCloudCodeProxyModeOverride(): Boolean? =
        LAUNCH_USE_LOCAL_PROXY_OVERRIDE.get()

    /**
     * Reads the per-boot gateway token published by `SystemGatewayServer` to
     * `<filesDir>/logs/gateway.token`.
     */
    @JvmStatic
    internal fun readPublishedGatewayToken(filesDir: File?): String? {
        if (filesDir == null) return null
        val tokenFile = File(File(filesDir, "logs"), "gateway.token")
        if (!tokenFile.isFile) return null
        return try {
            FileInputStream(tokenFile).use { input ->
                val baos = ByteArrayOutputStream(128)
                val buf = ByteArray(128)
                while (true) {
                    val n = input.read(buf)
                    if (n == -1) break
                    baos.write(buf, 0, n)
                    if (baos.size() > MAX_GATEWAY_TOKEN_FILE_BYTES) {
                        return null
                    }
                }
                val token = String(baos.toByteArray(), StandardCharsets.UTF_8).trim()
                if (token.isEmpty()) null else token
            }
        } catch (_: Throwable) {
            null
        }
    }

    /** Builds the JSON object accepted by `AGY_LLM_GATEWAY_HEADERS` for the gateway token. */
    @JvmStatic
    internal fun buildGatewayAuthHeadersJson(token: String?): String? {
        if (token == null) return null
        val trimmed = token.trim()
        if (trimmed.isEmpty()) return null
        for (i in 0 until trimmed.length) {
            val c = trimmed[i]
            if (c.code <= 0x20 || c.code == 0x7f) {
                return null
            }
        }
        return try {
            JSONObject().put(GATEWAY_TOKEN_HEADER, trimmed).toString()
        } catch (_: Exception) {
            null
        }
    }

    /** Sets or removes `AGY_LLM_GATEWAY_HEADERS` depending on whether a safe token is available. */
    @JvmStatic
    internal fun applyGatewayAuthHeaders(env: MutableMap<String, String>?, gatewayToken: String?) {
        if (env == null) return
        val headers = buildGatewayAuthHeadersJson(gatewayToken)
        if (!headers.isNullOrEmpty()) {
            env["AGY_LLM_GATEWAY_HEADERS"] = headers
        } else {
            env.remove("AGY_LLM_GATEWAY_HEADERS")
        }
    }

    /**
     * Pure JVM-testable environment injection shared by every core launch branch.
     * Returns the log message previously emitted inside the synchronized block.
     */
    @JvmStatic
    internal fun applyEnvironmentState(
        cfg: JSONObject?,
        hybridMode: Boolean,
        gwPort: Int,
        gatewayToken: String?,
        useLocalProxy: Boolean,
        env: MutableMap<String, String>?
    ): String {
        if (env == null) return ""
        env.remove("AGY_LLM_GATEWAY_MODELS")
        env.remove("AGY_LLM_GATEWAY_EXTRA_MODELS")
        env.remove("AGY_LLM_GATEWAY_TIER_PRO")
        env.remove("AGY_LLM_GATEWAY_TIER_FLASH")
        env.remove("AGY_LLM_GATEWAY_TIER_FLASH_LITE")
        if (useLocalProxy) {
            env["CLOUD_CODE_URL"] = SystemGatewayServer.buildCloudCodeEndpointUrl(gwPort, gatewayToken)
        } else {
            env.remove("CLOUD_CODE_URL")
        }
        val enabled = cfg != null && cfg.optBoolean("enabled", false)
        val allSpecs = AiProfileStore.extractSpecs(cfg)
        val usable = filterUsableSpecs(allSpecs)
        return if (hybridMode) {
            env.remove("AGY_LLM_GATEWAY_URL")
            env.remove("AGY_LLM_GATEWAY_WIRE_PROTOCOL")
            env.remove("AGY_LLM_GATEWAY_API_KEY")
            env.remove("AGY_LLM_GATEWAY_HEADERS")
            env.remove("GEMINI_API_KEY")
            if (useLocalProxy) {
                "Configured Hybrid CloudCode Proxy at http://127.0.0.1:$gwPort" +
                    "/cloudcode (BYOK coexistence=$enabled, usableProfiles=${usable.size})"
            } else {
                "Configured Direct Google HTTP/2 mode (bypassing local CloudCode proxy)"
            }
        } else if (!enabled || usable.isEmpty()) {
            val setupUrl = "http://127.0.0.1:$gwPort"
            env["AGY_LLM_GATEWAY_URL"] = setupUrl
            env["AGY_LLM_GATEWAY_WIRE_PROTOCOL"] = "genai"
            env["AGY_LLM_GATEWAY_API_KEY"] = "agy-local-byok-setup"
            applyGatewayAuthHeaders(env, gatewayToken)
            env.remove("GEMINI_API_KEY")
            "Configured No-Login BYOK Setup Gateway at $setupUrl (enabled=$enabled, usableProfiles=${usable.size})"
        } else {
            val activeSpec = resolveActiveSpec(usable, allSpecs, cfg.optString("activeProfileId", ""))
            val multiMode = cfg.optBoolean("multiProviderMode", false) ||
                "multi" == cfg.optString("activeProvider", "")
            val localGenAiUrl = "http://127.0.0.1:$gwPort"
            env["AGY_LLM_GATEWAY_URL"] = localGenAiUrl
            env["AGY_LLM_GATEWAY_WIRE_PROTOCOL"] = "genai"
            env["AGY_LLM_GATEWAY_API_KEY"] = if (multiMode) {
                "agy-local-multi-router"
            } else if (activeSpec != null && "genai" == activeSpec.wireProtocol) {
                "agy-local-genai-router"
            } else {
                "agy-local-router"
            }
            applyGatewayAuthHeaders(env, gatewayToken)
            if (activeSpec != null && "genai" == activeSpec.wireProtocol && activeSpec.apiKey.isNotEmpty()) {
                env["GEMINI_API_KEY"] = activeSpec.apiKey
            } else {
                env.remove("GEMINI_API_KEY")
            }
            "Configured Native GenAI Gateway at $localGenAiUrl (profiles=${usable.size}, multi=$multiMode)"
        }
    }

    @JvmStatic
    fun applyEnvironment(context: Context?, env: MutableMap<String, String>?) {
        applyEnvironmentInternal(context, env, LAUNCH_USE_LOCAL_PROXY_OVERRIDE.get())
    }

    @JvmStatic
    fun applyEnvironment(
        context: Context?,
        env: MutableMap<String, String>?,
        useLocalCloudCodeProxy: Boolean
    ) {
        applyEnvironmentInternal(context, env, useLocalCloudCodeProxy)
    }

    private fun applyEnvironmentInternal(
        context: Context?,
        env: MutableMap<String, String>?,
        forcedUseLocalProxy: Boolean?
    ) {
        try {
            val appContext = context?.applicationContext ?: context
            ensureHealthLoaded(appContext)
            val hybridMode = isHybridModeActive(appContext)
            coreRunningInGatewayMode = !hybridMode
            val resolvedUseLocalProxy: Boolean
            synchronized(CONFIG_LOCK) {
                val cfg = getConfig(appContext)
                coreGatewayWireProtocol = resolvePureByokGatewayWireProtocol(hybridMode, cfg)
                val gwPort = resolveGatewayPort(appContext)
                val enabled = cfg.optBoolean("enabled", false)
                val allSpecs = AiProfileStore.extractSpecs(cfg)
                val usable = filterUsableSpecs(allSpecs)
                val useLocalProxy = forcedUseLocalProxy ?: shouldUseLocalCloudCodeProxy(
                    hybridMode,
                    enabled,
                    usable.size,
                    CloudCodeHybridProxy.hasSwitchedAccountOverride()
                )
                resolvedUseLocalProxy = useLocalProxy
                val filesDir = try {
                    appContext?.filesDir
                } catch (_: Throwable) {
                    null
                }
                val gatewayToken = readPublishedGatewayToken(filesDir)
                val logMessage = applyEnvironmentState(
                    cfg, hybridMode, gwPort, gatewayToken, useLocalProxy, env
                )
                if (logMessage.isNotEmpty()) {
                    logInfoSafe(logMessage)
                }
            }
            // Record outside CONFIG_LOCK to preserve global lock order (CLOUD_CODE_URL_LOCK -> CONFIG_LOCK).
            CloudCodeHybridProxy.setCoreRoutedThroughProxy(resolvedUseLocalProxy)
            CloudCodeHybridProxy.setCoreLaunchedWithProxy(resolvedUseLocalProxy)
        } catch (e: Exception) {
            logWarnSafe("Failed to apply AI environment: ${e.message}")
        }
    }

    // -------------------------------------------------------------------------
    // Profile Filtering, Model Lists & Endpoint URL Resolution
    // -------------------------------------------------------------------------

    @JvmStatic
    fun filterUsableSpecs(allSpecs: List<AiProfileStore.ProfileSpec>?): List<AiProfileStore.ProfileSpec> {
        val out = ArrayList<AiProfileStore.ProfileSpec>()
        if (allSpecs != null) {
            for (s in allSpecs) {
                if (AiProfileStore.isUsableProfile(s)) {
                    out.add(s)
                }
            }
        }
        return out
    }

    private fun resolveActiveSpec(
        usable: List<AiProfileStore.ProfileSpec>?,
        allSpecs: List<AiProfileStore.ProfileSpec>?,
        activeProfileId: String?
    ): AiProfileStore.ProfileSpec? {
        if (!usable.isNullOrEmpty()) {
            if (!activeProfileId.isNullOrEmpty()) {
                for (s in usable) {
                    if (activeProfileId == s.id) return s
                }
            }
            return usable[0]
        }
        if (!activeProfileId.isNullOrEmpty() && allSpecs != null) {
            for (s in allSpecs) {
                if (activeProfileId == s.id && s.enabled) return s
            }
        }
        return if (!allSpecs.isNullOrEmpty()) allSpecs[0] else null
    }

    @JvmStatic
    internal fun resolveOrchestratorModelId(
        cfg: JSONObject?,
        allSpecs: List<AiProfileStore.ProfileSpec>?,
        usable: List<AiProfileStore.ProfileSpec>?
    ): String? {
        val activeId = cfg?.optString("activeProfileId", "") ?: ""
        val active = resolveActiveSpec(usable, allSpecs, activeId)
        if (active != null && active.enabledModelIds.isNotEmpty()) {
            return active.enabledModelIds[0]
        }
        if (usable != null) {
            for (s in usable) {
                if (s.enabledModelIds.isNotEmpty()) {
                    return s.enabledModelIds[0]
                }
            }
        }
        return null
    }

    @JvmStatic
    internal fun extractGatewayGenAiModelFromPath(cleanPath: String?): String {
        if (cleanPath == null) return ""
        val idx = cleanPath.indexOf("/models/")
        if (idx < 0) return ""
        var rest = cleanPath.substring(idx + "/models/".length)
        val qIdx = rest.indexOf('?')
        if (qIdx >= 0) rest = rest.substring(0, qIdx)
        // Locate the trailing :action colon BEFORE checking '/', preserving slashes
        // inside provider-prefixed model IDs like "deepseek/deepseek-v4.1-flash" and
        // colons in Ollama tags like "qwen2.5-coder:7b".
        val actionColon = findGenAiActionColon(rest)
        if (actionColon >= 0) {
            rest = rest.substring(0, actionColon)
        } else {
            val slashIdx = rest.indexOf('/')
            if (slashIdx >= 0) rest = rest.substring(0, slashIdx)
        }
        val trimmed = rest.trim()
        if (trimmed.contains('%')) {
            try {
                return URLDecoder.decode(trimmed.replace("+", "%2B"), StandardCharsets.UTF_8.name())
            } catch (_: Exception) {
                return trimmed
            }
        }
        return trimmed
    }

    @JvmStatic
    internal fun extractGatewayGenAiActionFromPath(cleanPath: String?): String {
        if (cleanPath == null) return ""
        val idx = cleanPath.indexOf("/models/")
        if (idx < 0) return ""
        var rest = cleanPath.substring(idx + "/models/".length)
        val qIdx = rest.indexOf('?')
        if (qIdx >= 0) rest = rest.substring(0, qIdx)
        val actionColon = findGenAiActionColon(rest)
        if (actionColon < 0) return ""
        val action = rest.substring(actionColon + 1).trim()
        if (action.contains('%')) {
            try {
                return URLDecoder.decode(action.replace("+", "%2B"), StandardCharsets.UTF_8.name())
            } catch (_: Exception) {
                return action
            }
        }
        return action
    }

    @JvmStatic
    internal fun rewriteGatewayGenAiModelInPath(cleanPath: String?, newModelId: String?): String? {
        if (cleanPath == null || newModelId == null || newModelId.trim().isEmpty()) {
            return cleanPath
        }
        val idx = cleanPath.indexOf("/models/")
        if (idx < 0) return cleanPath
        val modelStart = idx + "/models/".length
        val qIdx = cleanPath.indexOf('?', modelStart)
        var segmentEnd = cleanPath.length
        if (qIdx in 0 until segmentEnd) segmentEnd = qIdx
        val segment = cleanPath.substring(modelStart, segmentEnd)
        val actionColon = findGenAiActionColon(segment)
        val modelEnd = if (actionColon >= 0) {
            modelStart + actionColon
        } else {
            val slashIdx = cleanPath.indexOf('/', modelStart)
            if (slashIdx in 0 until segmentEnd) slashIdx else segmentEnd
        }
        return cleanPath.substring(0, modelStart) + newModelId.trim() + cleanPath.substring(modelEnd)
    }

    private fun findGenAiActionColon(segment: String?): Int {
        if (segment.isNullOrEmpty()) return -1
        val lastColon = segment.lastIndexOf(':')
        if (lastColon <= 0) return -1
        // A trailing ':' belonging to the '::' profile separator is not an action delimiter.
        if (segment[lastColon - 1] == ':') return -1
        return lastColon
    }

    private fun normalizeWireProtocol(rawProtocol: String?, providerId: String?): String =
        AiProfileStore.normalizeWireProtocol(rawProtocol, providerId)

    @JvmStatic
    @Throws(Exception::class)
    internal fun appendProfileModels(
        modelList: JSONArray,
        spec: AiProfileStore.ProfileSpec?,
        prefixWithProfileId: Boolean
    ) {
        val rawJson = spec?.rawJson ?: return
        val mArr = rawJson.optJSONArray("models") ?: return
        val isLocal = CloudCodeHybridProxy.isLocalProfile(spec)
        val compactLocal = CloudCodeHybridProxy.shouldCompactLocalPrompt(spec)
        for (i in 0 until mArr.length()) {
            val m = mArr.optJSONObject(i)
            if (m == null || !m.optBoolean("enabled", true)) continue
            val rawId = m.optString("modelId", "").trim()
            if (rawId.isEmpty()) continue
            val disp = m.optString("displayName", rawId).trim()
            val finalId = if (prefixWithProfileId) "${spec.id}::$rawId" else rawId
            val finalDisp = if (prefixWithProfileId) "$disp [${spec.name}]" else disp
            val realMaxTokens = m.optLong("maxTokens", if (isLocal) 8192L else 128000L)
            val catalogMaxTokens = CloudCodeHybridProxy.resolveCatalogMaxTokens(
                realMaxTokens, isLocal, compactLocal
            )
            val defaultMaxOut = if (isLocal) {
                minOf(4096L, maxOf(512L, realMaxTokens / 2L))
            } else {
                32768L
            }
            modelList.put(
                buildGatewayModelEntry(
                    finalId,
                    finalDisp,
                    m.optBoolean("supportsThinking", false),
                    catalogMaxTokens,
                    capPublishedMaxOutputTokens(m.optLong("maxOutputTokens", defaultMaxOut), catalogMaxTokens)
                )
            )
        }
    }

    /**
     * `language_server` computes `MaxTokenLimit = contextWindow - 40000` and requires
     * `MaxTokenLimit <= contextWindow - maxOutputTokens`, i.e. `maxOutputTokens <= 40000`.
     * Every published/stored `maxOutputTokens` is therefore hard-capped at 32768 and never
     * above the model's `maxTokens`; `<= 0` falls back to 32768.
     */
    @JvmStatic
    internal fun capPublishedMaxOutputTokens(maxOutputTokens: Long, maxTokens: Long): Long {
        val effectiveMaxTokens = if (maxTokens > 0L) maxTokens else 128000L
        val desired = if (maxOutputTokens > 0L) maxOutputTokens else 32768L
        return minOf(minOf(desired, effectiveMaxTokens), 32768L)
    }

    @Throws(Exception::class)
    private fun buildGatewayModelEntry(
        modelId: String,
        displayName: String,
        supportsThinking: Boolean,
        maxTokens: Long,
        maxOutputTokens: Long
    ): JSONObject {
        val entry = JSONObject()
        entry.put("modelId", modelId)
        entry.put("displayName", if (displayName.isEmpty()) modelId else displayName)
        entry.put("supportsThinking", supportsThinking)
        val effectiveMaxTokens = if (maxTokens > 0L) maxTokens else 128000L
        val effectiveMaxOut = capPublishedMaxOutputTokens(maxOutputTokens, maxTokens)
        entry.put("maxTokens", effectiveMaxTokens)
        entry.put("maxOutputTokens", effectiveMaxOut)
        if (supportsThinking) {
            val maxThinking = maxOf(1L, effectiveMaxOut / 2L)
            entry.put("thinkingBudget", minOf(16384L, maxThinking))
        }
        val mime = JSONObject().apply {
            put("text/plain", true)
            put("image/png", true)
            put("image/jpeg", true)
            put("image/webp", true)
            put("application/pdf", true)
        }
        entry.put("supportedMimeTypes", mime)
        return entry
    }

    @JvmStatic
    fun resolveGatewayPort(context: Context?): Int {
        if (context != null) {
            try {
                val pFile = File(context.filesDir, "logs/gateway.port")
                if (pFile.isFile) {
                    FileInputStream(pFile).use { fis ->
                        val buf = ByteArray(32)
                        val n = fis.read(buf)
                        if (n > 0) {
                            val parsed = String(buf, 0, n, StandardCharsets.UTF_8).trim().toInt()
                            if (parsed > 0) return parsed
                        }
                    }
                }
            } catch (_: Exception) {
            }
        }
        return BuildConfig.GATEWAY_PORT
    }

    @JvmStatic
    fun resolveModelsEndpointUrl(
        rawBaseUrl: String?,
        wireProtocol: String?,
        providerId: String?
    ): String {
        var cleanUrl = rawBaseUrl?.trim() ?: ""
        while (cleanUrl.endsWith("/")) {
            cleanUrl = cleanUrl.substring(0, cleanUrl.length - 1)
        }
        if (cleanUrl.endsWith("/chat/completions")) {
            cleanUrl = cleanUrl.substring(0, cleanUrl.length - "/chat/completions".length)
        } else if (cleanUrl.endsWith("/messages")) {
            cleanUrl = cleanUrl.substring(0, cleanUrl.length - "/messages".length)
        }
        while (cleanUrl.endsWith("/")) {
            cleanUrl = cleanUrl.substring(0, cleanUrl.length - 1)
        }
        if (cleanUrl.endsWith("/models")) {
            return cleanUrl
        }
        val proto = normalizeWireProtocol(wireProtocol, providerId)
        if ("opencode".equals(providerId, ignoreCase = true) &&
            (cleanUrl == "https://opencode.ai/inference/openai/v1" || cleanUrl == "https://opencode.ai/zen/v1")
        ) {
            return "https://opencode.ai/inference/v1/models"
        }
        if ("commandcode" == proto) {
            if (cleanUrl.endsWith("/generate")) {
                cleanUrl = cleanUrl.removeSuffix("/v1/generate").removeSuffix("/generate").trimEnd('/')
            }
            return if (cleanUrl.endsWith("/provider/v1/models")) {
                "$cleanUrl?view=client"
            } else {
                "$cleanUrl/provider/v1/models?view=client"
            }
        }
        if ("genai" == proto && !cleanUrl.endsWith("/openai")) {
            return if (cleanUrl.endsWith("/v1beta")) {
                "$cleanUrl/models?pageSize=100"
            } else {
                "$cleanUrl/v1beta/models?pageSize=100"
            }
        }
        if (cleanUrl.endsWith("/v1") || cleanUrl.endsWith("/openai") ||
            cleanUrl.endsWith("/v1beta") || cleanUrl.endsWith("/anthropic")
        ) {
            return "$cleanUrl/models"
        }
        return "$cleanUrl/v1/models"
    }

    @JvmStatic
    fun resolveOpenAiResponsesUrl(rawBaseUrl: String?): String {
        var baseUrl = rawBaseUrl?.trim() ?: ""
        if (baseUrl.isEmpty()) baseUrl = com.paragrav.oauth.ChatGptAuthManager.DEFAULT_API_BASE_URL
        while (baseUrl.endsWith("/")) {
            baseUrl = baseUrl.substring(0, baseUrl.length - 1)
        }
        if (baseUrl.endsWith("/responses")) return baseUrl
        if (baseUrl.endsWith("/chat/completions")) {
            baseUrl = baseUrl.substring(0, baseUrl.length - "/chat/completions".length)
        } else if (baseUrl.endsWith("/messages")) {
            baseUrl = baseUrl.substring(0, baseUrl.length - "/messages".length)
        }
        if (baseUrl.endsWith("/v1") || baseUrl.endsWith("/openai")) {
            return "$baseUrl/responses"
        }
        return "$baseUrl/v1/responses"
    }

    @JvmStatic
    fun resolveOpenAiChatUrl(
        rawBaseUrl: String?,
        providerId: String?,
        wireProtocol: String?
    ): String {
        var baseUrl = rawBaseUrl?.trim() ?: ""
        while (baseUrl.endsWith("/")) {
            baseUrl = baseUrl.substring(0, baseUrl.length - 1)
        }
        if (baseUrl.endsWith("/chat/completions")) {
            return baseUrl
        }
        if (baseUrl.endsWith("/messages")) {
            baseUrl = baseUrl.substring(0, baseUrl.length - "/messages".length)
        }
        if (("gemini" == providerId || "genai" == wireProtocol) && !baseUrl.contains("/openai")) {
            return if (baseUrl.endsWith("/v1beta")) {
                "$baseUrl/openai/chat/completions"
            } else {
                "$baseUrl/v1beta/openai/chat/completions"
            }
        }
        if (baseUrl.endsWith("/v1") || baseUrl.endsWith("/openai") || baseUrl.endsWith("/v1beta")) {
            return "$baseUrl/chat/completions"
        }
        return "$baseUrl/v1/chat/completions"
    }

    @JvmStatic
    fun resolveAnthropicMessagesUrl(rawBaseUrl: String?): String {
        var baseUrl = rawBaseUrl?.trim() ?: ""
        while (baseUrl.endsWith("/")) {
            baseUrl = baseUrl.substring(0, baseUrl.length - 1)
        }
        if (baseUrl.endsWith("/messages")) {
            return baseUrl
        }
        if (baseUrl.endsWith("/chat/completions")) {
            baseUrl = baseUrl.substring(0, baseUrl.length - "/chat/completions".length)
        }
        if (baseUrl.endsWith("/v1") || baseUrl.endsWith("/v1beta") || baseUrl.endsWith("/anthropic")) {
            return "$baseUrl/messages"
        }
        return "$baseUrl/v1/messages"
    }

    // -------------------------------------------------------------------------
    // Model Discovery & Endpoint Probing
    // -------------------------------------------------------------------------

    @JvmStatic
    fun fetchModelsFromProvider(
        providerId: String?,
        baseUrl: String?,
        apiKey: String?,
        wireProtocol: String?
    ): String = fetchModelsFromProviderInternal(providerId, baseUrl, apiKey, wireProtocol, 10000, 15000, true)

    /**
     * Fetches models from a provider endpoint with HTTP redirects strictly disabled
     * (`instanceFollowRedirects = false`) so a remote endpoint cannot redirect
     * requests onto local loopback/link-local services (SSRF defense).
     */
    @JvmStatic
    internal fun fetchModelsFromProviderNoRedirects(
        providerId: String?,
        baseUrl: String?,
        apiKey: String?,
        wireProtocol: String?
    ): String = fetchModelsFromProviderInternal(providerId, baseUrl, apiKey, wireProtocol, 10000, 15000, false)

    private fun fetchModelsFromProviderInternal(
        providerId: String?,
        baseUrl: String?,
        apiKey: String?,
        wireProtocol: String?,
        connectTimeoutMs: Int,
        readTimeoutMs: Int,
        followRedirects: Boolean = true
    ): String {
        val result = JSONObject()
        var conn: HttpURLConnection? = null
        try {
            var cleanUrl = baseUrl?.trim() ?: ""
            while (cleanUrl.endsWith("/")) {
                cleanUrl = cleanUrl.substring(0, cleanUrl.length - 1)
            }
            if (cleanUrl.isEmpty()) {
                result.put("ok", false)
                result.put("error", "Base URL cannot be empty")
                return result.toString()
            }

            val proto = normalizeWireProtocol(wireProtocol, providerId)
            val isGenAi = "genai" == proto && !cleanUrl.endsWith("/openai")
            val isAnthropic = "anthropic" == proto ||
                "anthropic".equals(providerId, ignoreCase = true) ||
                "custom_anthropic".equals(providerId, ignoreCase = true)
            val targetUrl = resolveModelsEndpointUrl(cleanUrl, proto, providerId)

            conn = (URL(targetUrl).openConnection() as HttpURLConnection).apply {
                requestMethod = "GET"
                instanceFollowRedirects = followRedirects
                connectTimeout = connectTimeoutMs
                readTimeout = readTimeoutMs
                setRequestProperty("Accept", "application/json")
                if (isOpenCodeHostUrl(targetUrl)) {
                    applyOpenCodeCompatHeaders(this, apiKey)
                } else if ("commandcode" == proto) {
                    setRequestProperty("User-Agent", "cli")
                    setRequestProperty("x-command-code-version", "1.99.0")
                    setRequestProperty("x-cli-environment", "production")
                    setRequestProperty("x-cli-surface", "desktop")
                    setRequestProperty("x-cli-surface-version", "0.2.8")
                } else {
                    setRequestProperty("User-Agent", "Paragrav-Android/2.0")
                }
            }

            val key = apiKey?.trim() ?: ""
            if (isOpenCodeHostUrl(targetUrl)) {
                // Headers (including Bearer public/key) were set above.
            } else if (isGenAi) {
                if (key.isNotEmpty()) {
                    conn.setRequestProperty("x-goog-api-key", key)
                }
            } else if (isAnthropic) {
                conn.setRequestProperty("anthropic-version", "2023-06-01")
                if (key.isNotEmpty()) {
                    conn.setRequestProperty("x-api-key", key)
                    val host = try { URL(targetUrl).host.lowercase(Locale.US) } catch (_: Exception) { "" }
                    if (host != "api.anthropic.com") {
                        conn.setRequestProperty("Authorization", "Bearer $key")
                    }
                }
            } else if (key.isNotEmpty()) {
                conn.setRequestProperty("Authorization", "Bearer $key")
            }

            val status = conn.responseCode
            val streamIn = if (status in 200..299) conn.inputStream else conn.errorStream
            val body = readStreamToString(streamIn)

            if (status !in 200..299) {
                if (!followRedirects && status in 300..399) {
                    result.put("ok", false)
                    result.put("status", status)
                    result.put("error", "Redirects are disabled for remote API endpoint tests (HTTP $status). Use the direct endpoint URL.")
                    return result.toString()
                }
                if (status != 401 && status != 403) {
                    if (isAnthropic) {
                        val probe = probeAnthropicEndpoint(cleanUrl, key, followRedirects)
                        if (probe.optBoolean("ok", false)) {
                            return probe.toString()
                        }
                    } else if (!isGenAi && ("custom".equals(providerId, ignoreCase = true) || status == 404 || status == 405)) {
                        val probe = probeOpenAiEndpoint(cleanUrl, key, providerId, proto, null, followRedirects)
                        if (probe.optBoolean("ok", false)) {
                            return probe.toString()
                        }
                    }
                }
                result.put("ok", false)
                result.put("status", status)
                result.put("error", "HTTP $status: ${formatHttpErrorPreview(body)}")
                return result.toString()
            }

            val discovered = JSONArray()
            val isLoopback = isLoopbackBaseUrl(cleanUrl)
            val liveServerCtx = if (!isGenAi && !isAnthropic && isLoopback) {
                fetchLlamaServerPropsContext(cleanUrl, key)
            } else {
                0L
            }
            val trimmedBody = body.trim()
            if (trimmedBody.startsWith("[")) {
                val rawArr = JSONArray(trimmedBody)
                parseOpenAiOrAnthropicModelArray(rawArr, discovered, isAnthropic, isLoopback, liveServerCtx)
            } else {
                val json = JSONObject(if (trimmedBody.isEmpty()) "{}" else trimmedBody)
                val modelsArr = json.optJSONArray("models")
                val dataArr = json.optJSONArray("data")
                if (json.has("models") && modelsArr != null) {
                    // Gemini /v1beta/models format
                    for (i in 0 until modelsArr.length()) {
                        val item = modelsArr.optJSONObject(i) ?: continue
                        var name = item.optString("name", item.optString("id", ""))
                        if (name.startsWith("models/")) {
                            name = name.substring("models/".length)
                        }
                        if (name.isEmpty() || isNonChatModel(name)) continue
                        val methods = item.optJSONArray("supportedGenerationMethods")
                        if (methods != null) {
                            var supportsGen = false
                            for (mIdx in 0 until methods.length()) {
                                val method = methods.optString(mIdx, "")
                                if ("generateContent" == method || "streamGenerateContent" == method) {
                                    supportsGen = true
                                    break
                                }
                            }
                            if (!supportsGen) continue
                        }
                        val disp = item.optString("displayName", item.optString("display_name", name))
                        val thinking = item.optBoolean("thinking", false) || AiProfileStore.isReasoningModelId(name)
                        val mObj = JSONObject()
                        mObj.put("modelId", name)
                        mObj.put("displayName", disp)
                        mObj.put("supportsThinking", thinking)
                        mObj.put("enabled", true)
                        val gInputLimit = item.optLong("inputTokenLimit", 1048576L)
                        mObj.put("maxTokens", gInputLimit)
                        mObj.put("maxOutputTokens", capPublishedMaxOutputTokens(
                            item.optLong("outputTokenLimit", 65536L), gInputLimit
                        ))
                        val (gExplicitEfforts, gExplicitDisabled) = extractEffortsWithDisabled(item)
                        val gEfforts = JSONArray()
                        if (gExplicitEfforts.isNotEmpty()) {
                            for (ef in gExplicitEfforts) gEfforts.put(ef)
                            val gDef = AiProfileStore.pickDefaultEffort(gExplicitEfforts, extractDefaultEffortFromModelJson(item))
                            if (gDef.isNotEmpty()) mObj.put("defaultEffort", gDef)
                        } else if (thinking && !gExplicitDisabled) {
                            val nLower = name.lowercase(Locale.US)
                            if (nLower.contains("2.5") || nLower.contains("3") || nLower.contains("flash")) {
                                gEfforts.put("none")
                            }
                            gEfforts.put("low")
                            gEfforts.put("medium")
                            gEfforts.put("high")
                            mObj.put("defaultEffort", "medium")
                        }
                        mObj.put("supportedEfforts", gEfforts)
                        discovered.put(mObj)
                    }
                } else if (json.has("data") && dataArr != null) {
                    // OpenAI & Anthropic /v1/models format
                    parseOpenAiOrAnthropicModelArray(dataArr, discovered, isAnthropic, isLoopback, liveServerCtx)
                }
            }

            result.put("ok", true)
            result.put("models", discovered)
            return result.toString()
        } catch (e: Exception) {
            try {
                result.put("ok", false)
                result.put("error", e.message ?: e.toString())
            } catch (_: Exception) {
            }
            return result.toString()
        } finally {
            conn?.disconnect()
        }
    }

    private fun extractEffortStringsFromArray(arr: JSONArray?): List<String> {
        if (arr == null || arr.length() == 0) return Collections.emptyList()
        val raw = ArrayList<String>(arr.length())
        for (i in 0 until arr.length()) {
            val el = arr.opt(i)
            when (el) {
                is String -> {
                    val v = el.trim()
                    if (v.isNotEmpty()) raw.add(v)
                }
                is JSONObject -> {
                    for (k in arrayOf("id", "value", "level", "name")) {
                        val v = el.optString(k, "").trim()
                        if (v.isNotEmpty()) {
                            raw.add(v)
                            break
                        }
                    }
                }
            }
        }
        return AiProfileStore.canonicalizeEfforts(raw)
    }

    private fun extractEffortsWithDisabled(item: JSONObject?): Pair<List<String>, Boolean> {
        if (item == null) return Pair(Collections.emptyList(), false)
        var efforts: List<String> = Collections.emptyList()
        var seenEmpty = false
        fun hasEffortListKey(obj: JSONObject?, keys: Array<String>): Boolean {
            if (obj == null) return false
            for (k in keys) if (obj.has(k)) return true
            return false
        }
        val baseKeys = DISCOVERED_EFFORT_LIST_KEYS
        val levelKeys = DISCOVERED_EFFORT_LEVEL_KEYS
        fun scan(obj: JSONObject?, keys: Array<String>) {
            if (obj == null) return
            for (k in keys) {
                if (!obj.has(k)) continue
                val v = obj.opt(k)
                if (v == null || v === JSONObject.NULL) {
                    seenEmpty = true
                    continue
                }
                val arr = obj.optJSONArray(k)
                if (arr != null) {
                    val lst = extractEffortStringsFromArray(arr)
                    if (lst.isNotEmpty() && efforts.isEmpty()) efforts = lst
                    else if (arr.length() == 0) seenEmpty = true
                }
            }
        }
        val caps = item.optJSONObject("capabilities")
        val capReasoning = caps?.optJSONObject("reasoning")
        scan(item, baseKeys)
        scan(caps, baseKeys)
        scan(capReasoning, baseKeys + levelKeys)
        scan(item.optJSONObject("reasoning"), baseKeys + levelKeys)
        scan(item.optJSONObject("thinking"), baseKeys + levelKeys)
        var explicitDisabled = false
        if (caps != null) {
            if (caps.has("reasoning") && caps.opt("reasoning") is Boolean && !caps.optBoolean("reasoning", false)) explicitDisabled = true
            if (caps.has("reasoning_text") && !caps.optBoolean("reasoning_text", false)) explicitDisabled = true
            if (capReasoning != null && capReasoning.has("supported") && !capReasoning.optBoolean("supported", true)) explicitDisabled = true
        }
        val reasoningObj = item.optJSONObject("reasoning")
        if (reasoningObj != null && reasoningObj.has("supported") && !reasoningObj.optBoolean("supported", true)) explicitDisabled = true
        if (efforts.isEmpty() && seenEmpty) {
            val anyKey = hasEffortListKey(item, baseKeys) || hasEffortListKey(caps, baseKeys) ||
                hasEffortListKey(capReasoning, baseKeys + levelKeys) ||
                hasEffortListKey(reasoningObj, baseKeys + levelKeys) ||
                hasEffortListKey(item.optJSONObject("thinking"), baseKeys + levelKeys)
            if (anyKey) explicitDisabled = true
        }
        if (efforts.isNotEmpty()) explicitDisabled = false
        return Pair(efforts, explicitDisabled)
    }

    private fun extractEffortsFromModelJson(item: JSONObject?): List<String> {
        return extractEffortsWithDisabled(item).first
    }

    private fun hasExplicitlyDisabledEfforts(item: JSONObject?): Boolean {
        return extractEffortsWithDisabled(item).second
    }

    private fun extractDefaultEffortFromModelJson(item: JSONObject?): String {
        if (item == null) return ""
        val keys = arrayOf("defaultEffort", "default_effort", "defaultReasoningEffort", "default_reasoning_effort", "default")
        fun scan(obj: JSONObject?): String {
            if (obj == null) return ""
            for (k in keys) {
                val v = obj.optString(k, "").trim()
                if (v.isNotEmpty()) return v
            }
            return ""
        }
        var d = scan(item)
        if (d.isNotEmpty()) return d
        val caps = item.optJSONObject("capabilities")
        d = scan(caps); if (d.isNotEmpty()) return d
        d = scan(caps?.optJSONObject("reasoning")); if (d.isNotEmpty()) return d
        d = scan(item.optJSONObject("reasoning")); if (d.isNotEmpty()) return d
        d = scan(item.optJSONObject("thinking")); if (d.isNotEmpty()) return d
        return ""
    }
    private fun containsStringInJsonArray(arr: JSONArray?, targetLower: String?): Boolean {
        if (arr == null || targetLower == null) return false
        for (i in 0 until arr.length()) {
            val s = arr.optString(i, "").trim().lowercase(Locale.US)
            if (targetLower == s) return true
        }
        return false
    }

    @JvmStatic
    internal fun isLoopbackBaseUrl(baseUrl: String?): Boolean {
        if (baseUrl == null) return false
        val trimmed = baseUrl.trim()
        if (trimmed.isEmpty()) return false
        val candidate = if (trimmed.contains("://")) trimmed else "http://$trimmed"
        return try {
            val u = URL(candidate)
            val proto = u.protocol
            if (!"http".equals(proto, ignoreCase = true) && !"https".equals(proto, ignoreCase = true)) {
                return false
            }
            val host = u.host
            if (host != null) {
                val h = host.trim().lowercase(Locale.US)
                "127.0.0.1" == h || "localhost" == h || "[::1]" == h || "::1" == h
            } else {
                false
            }
        } catch (_: Exception) {
            false
        }
    }

    private fun extractOriginUrl(baseUrl: String?): String {
        val raw = baseUrl?.trim() ?: ""
        return try {
            val u = URL(raw)
            val port = u.port
            "${u.protocol}://${u.host}${if (port >= 0) ":$port" else ""}"
        } catch (_: Exception) {
            raw
        }
    }

    @JvmStatic
    internal fun inferLoopbackVisionModel(modelId: String?): Boolean {
        if (modelId.isNullOrEmpty()) return false
        val lower = modelId.lowercase(Locale.US)
        // Tiny Gemma 3 variants (270M/1B) are text-only.
        if (lower.contains("gemma-3-1b") || lower.contains("gemma-3-270m")) {
            return false
        }
        val hasVlToken = lower == "vl" ||
            lower.contains("-vl") ||
            lower.contains("_vl") ||
            lower.contains("/vl") ||
            lower.startsWith("vl-") ||
            lower.startsWith("vl_") ||
            lower.contains("internvl") ||
            lower.contains("glm-4v")
        return hasVlToken ||
            lower.contains("vision") ||
            lower.contains("llava") ||
            lower.contains("minicpm-v") ||
            lower.contains("pixtral") ||
            lower.contains("gemma-3") ||
            lower.contains("gemma-4")
    }

    @JvmOverloads
    @JvmStatic
    internal fun fetchLlamaServerPropsContext(baseUrl: String?, apiKey: String? = null): Long {
        if (!isLoopbackBaseUrl(baseUrl)) return 0L
        var conn: HttpURLConnection? = null
        return try {
            val propsUrl = "${extractOriginUrl(baseUrl)}/props"
            conn = (URL(propsUrl).openConnection() as HttpURLConnection).apply {
                requestMethod = "GET"
                connectTimeout = 2000
                readTimeout = 3000
                setRequestProperty("Accept", "application/json")
                setRequestProperty("User-Agent", "Paragrav-Android/2.0")
                if (!apiKey.isNullOrBlank()) {
                    setRequestProperty("Authorization", "Bearer ${apiKey.trim()}")
                }
            }
            val status = conn.responseCode
            if (status !in 200..299) return 0L
            val body = readStreamToString(conn.inputStream, 1024 * 1024)
            if (body.trim().isEmpty()) return 0L
            val obj = JSONObject(body)
            val dgs = obj.optJSONObject("default_generation_settings")
            var ctx = dgs?.optLong("n_ctx", 0L) ?: 0L
            if (ctx <= 0L) ctx = obj.optLong("n_ctx", 0L)
            if (ctx > 0L) ctx else 0L
        } catch (_: Exception) {
            0L
        } finally {
            conn?.disconnect()
        }
    }

    private fun firstPositiveLong(obj: JSONObject?, vararg keys: String): Long {
        if (obj == null) return 0L
        for (k in keys) {
            val v = obj.optLong(k, 0L)
            if (v > 0L) return v
        }
        return 0L
    }

    @JvmOverloads
    @JvmStatic
    @Throws(Exception::class)
    internal fun parseOpenAiOrAnthropicModelArray(
        arr: JSONArray?,
        discovered: JSONArray,
        isAnthropic: Boolean,
        isLoopback: Boolean = false,
        liveServerCtx: Long = 0L
    ) {
        if (arr == null) return
        for (i in 0 until arr.length()) {
            val item = arr.optJSONObject(i) ?: continue
            if (item.has("visibility") && !item.isNull("visibility")) {
                val vis = item.optString("visibility", "").trim()
                if (vis.isNotEmpty() && vis != "list") continue
            }
            val id = item.optString("id", item.optString("modelId", "")).trim()
            if (id.isEmpty() || isNonChatModel(id)) continue
            val rawType = item.optString("type", "").trim().lowercase(Locale.US)
            if (rawType.isNotEmpty() && rawType != "chat" && rawType != "language" && rawType != "model") continue
            var disp = item.optString(
                "display_name",
                item.optString("name", item.optString("displayName", id))
            ).trim()
            if (disp.isEmpty()) disp = id

            val (rawEfforts, rawExplicitDisabled) = extractEffortsWithDisabled(item)
            var efforts = rawEfforts
            val caps = item.optJSONObject("capabilities")
            val reasoningObj = item.optJSONObject("reasoning")
            val supportedParams = item.optJSONArray("supported_parameters")

            val apiDefault = extractDefaultEffortFromModelJson(item)
            var defEffort = AiProfileStore.pickDefaultEffort(efforts, apiDefault)

            val capReasoningObj = caps?.optJSONObject("reasoning")
            val capReasoningSupported = capReasoningObj != null && capReasoningObj.optBoolean("supported", true)
            var hasNonNoneEffort = false
            for (e in efforts) {
                if ("none" != e) {
                    hasNonNoneEffort = true
                    break
                }
            }
            val apiSupportsReasoning = hasNonNoneEffort ||
                item.optBoolean("supportsThinking", false) ||
                item.optBoolean("thinking", false) ||
                (caps != null && (caps.optBoolean("reasoning_text", false) || caps.optBoolean("reasoning", false))) ||
                capReasoningSupported ||
                (reasoningObj != null && (reasoningObj.optBoolean("mandatory", false) || reasoningObj.optBoolean("supported", false))) ||
                containsStringInJsonArray(supportedParams, "reasoning") ||
                containsStringInJsonArray(supportedParams, "reasoning_effort")
            val explicitDisabled = rawExplicitDisabled && efforts.isEmpty()
            var thinking = apiSupportsReasoning || (!explicitDisabled && AiProfileStore.isReasoningModelId(id))
            if (efforts.isEmpty() && thinking && !explicitDisabled && !isLoopback) {
                val lowId = id.lowercase(Locale.US)
                val baseLowId = if (lowId.contains('/')) lowId.substringAfterLast('/') else lowId
                if (isAnthropic) {
                    efforts = if (GeminiWireTranslator.isAnthropicAdaptiveThinkingModel(id)) {
                        if (GeminiWireTranslator.mapEffortToAnthropicOutputEffort("xhigh", id) == "xhigh") {
                            listOf("none", "low", "medium", "high", "xhigh", "max")
                        } else {
                            listOf("none", "low", "medium", "high", "max")
                        }
                    } else {
                        listOf("none", "low", "medium", "high")
                    }
                } else {
                    val isKnownEffortFamily = AiProfileStore.isReasoningModelId(id) ||
                        lowId.contains("claude") ||
                        lowId.contains("gemini-2.5") ||
                        lowId.contains("gemini-3") ||
                        lowId.contains("grok-3-mini") ||
                        lowId.contains("grok-4")
                    if (isKnownEffortFamily) {
                        val rejectsNone = (!GeminiWireTranslator.isAnthropicAdaptiveThinkingModel(id) &&
                            (baseLowId.contains("deepseek-reasoner") || baseLowId.contains("deepseek-r1"))) ||
                            (baseLowId.contains("gemini-") && baseLowId.contains("pro")) ||
                            baseLowId == "o1" || baseLowId.startsWith("o1-") ||
                            baseLowId == "o3" || baseLowId.startsWith("o3-") ||
                            baseLowId == "o4" || baseLowId.startsWith("o4-") ||
                            baseLowId == "gpt-5" || baseLowId.startsWith("gpt-5-") || baseLowId.startsWith("gpt-5.") ||
                            baseLowId == "gpt-6" || baseLowId.startsWith("gpt-6-") || baseLowId.startsWith("gpt-6.")
                        efforts = if (rejectsNone) {
                            listOf("low", "medium", "high")
                        } else {
                            listOf("none", "low", "medium", "high")
                        }
                    }
                }
                defEffort = AiProfileStore.pickDefaultEffort(efforts, apiDefault)
            }

            val defaultCtx = if (isLoopback) {
                8192L
            } else if (isAnthropic || id.contains("claude")) {
                200000L
            } else {
                128000L
            }
            var defaultOut = 32768L
            if (id.contains("claude-sonnet-4") || id.contains("claude-3-7") || id.contains("claude-haiku-4")) {
                defaultOut = 64000L
            } else if (id.contains("claude-opus-4")) {
                defaultOut = 32000L
            } else if (id.contains("claude-3-5")) {
                defaultOut = 8192L
            }
            val meta = item.optJSONObject("meta")
            val limitObj = item.optJSONObject("limit")
            val maxTokens = when {
                liveServerCtx > 0L -> liveServerCtx
                item.optLong("n_ctx", 0L) > 0L -> item.optLong("n_ctx", 0L)
                meta != null && meta.optLong("n_ctx_train", 0L) > 0L -> meta.optLong("n_ctx_train", 0L)
                limitObj != null && firstPositiveLong(limitObj, "context", "input") > 0L -> firstPositiveLong(limitObj, "context", "input")
                else -> firstPositiveLong(
                    item,
                    "context_window", "contextWindow", "max_context_window",
                    "context_length", "max_context_length", "max_input_tokens", "maxTokens"
                )
            }
            val effectiveMaxTokens = if (maxTokens > 0L) maxTokens else defaultCtx
            val loopbackDefaultOut = minOf(4096L, maxOf(512L, effectiveMaxTokens / 2L))
            val fallbackOut = if (isLoopback) loopbackDefaultOut else defaultOut
            val rawMaxOut = firstPositiveLong(
                item,
                "max_output_tokens", "max_completion_tokens", "maxOutputTokens"
            ).let { if (it > 0L) it else if (limitObj != null) firstPositiveLong(limitObj, "output") else 0L }
            // language_server requires maxOutputTokens <= 40000 (MaxTokenLimit = ctx - 40000 must fit), so hard-cap at 32768.
            val effectiveMaxOut = minOf(minOf(if (rawMaxOut > 0L) rawMaxOut else fallbackOut, effectiveMaxTokens), 32768L)

            val supportsImages = when {
                item.has("supportsImages") -> item.optBoolean("supportsImages", false)
                caps != null && caps.has("vision") -> caps.optBoolean("vision", false)
                caps != null && caps.has("images") -> caps.optBoolean("images", false)
                isLoopback -> inferLoopbackVisionModel(id)
                else -> true
            }

            val mObj = JSONObject()
            mObj.put("modelId", id)
            mObj.put("displayName", disp)
            mObj.put("supportsThinking", thinking)
            mObj.put("supportsImages", supportsImages)
            mObj.put("enabled", i < 15) // enable first 15 by default so catalog isn't flooded
            mObj.put("maxTokens", effectiveMaxTokens)
            mObj.put("maxOutputTokens", effectiveMaxOut)
            if (liveServerCtx > 0L) {
                mObj.put("liveServerCtx", true)
            }
            val effortsArr = JSONArray()
            for (ef in efforts) {
                effortsArr.put(ef)
            }
            mObj.put("supportedEfforts", effortsArr)
            if (defEffort.isNotEmpty()) {
                mObj.put("defaultEffort", defEffort)
            }
            discovered.put(mObj)
        }
    }

    private fun probeAnthropicEndpoint(
        baseUrl: String,
        apiKey: String?,
        followRedirects: Boolean = true
    ): JSONObject {
        val res = JSONObject()
        var conn: HttpURLConnection? = null
        try {
            val messagesUrl = resolveAnthropicMessagesUrl(baseUrl)
            val msgs = JSONArray().put(JSONObject().put("role", "user").put("content", "ping"))
            val payload = JSONObject().apply {
                put("model", "claude-sonnet-4-20250514")
                put("max_tokens", 1)
                put("messages", msgs)
            }

            val bytes = payload.toString().toByteArray(StandardCharsets.UTF_8)
            conn = (URL(messagesUrl).openConnection() as HttpURLConnection).apply {
                requestMethod = "POST"
                instanceFollowRedirects = followRedirects
                connectTimeout = 10000
                readTimeout = 15000
                doOutput = true
                setRequestProperty("Content-Type", "application/json; charset=utf-8")
                setRequestProperty("Accept", "application/json")
                setRequestProperty("User-Agent", "Paragrav-Android/2.0")
                setRequestProperty("anthropic-version", "2023-06-01")
                if (!apiKey.isNullOrEmpty()) {
                    setRequestProperty("x-api-key", apiKey)
                    setRequestProperty("Authorization", "Bearer $apiKey")
                }
            }
            conn.outputStream.use { os ->
                os.write(bytes)
                os.flush()
            }

            val status = conn.responseCode
            val streamIn = if (status in 200..299) conn.inputStream else conn.errorStream
            val body = readStreamToString(streamIn)

            val authOk = (status in 200..299) ||
                (status == 400 && (body.contains("model") || body.contains("invalid_request_error") || body.contains("not_found")))
            if (authOk) {
                res.put("ok", true)
                res.put("verifiedViaProbe", true)
                res.put("models", buildDefaultAnthropicModelsArray())
                return res
            }
        } catch (_: Exception) {
        } finally {
            conn?.disconnect()
        }
        return res
    }

    @JvmOverloads
    @JvmStatic
    internal fun probeOpenAiEndpoint(
        baseUrl: String?,
        apiKey: String?,
        providerId: String?,
        wireProtocol: String?,
        preferredModelId: String? = null,
        followRedirects: Boolean = true
    ): JSONObject {
        val res = JSONObject()
        val isLoopback = isLoopbackBaseUrl(baseUrl)
        if (isLoopback) {
            val origin = extractOriginUrl(baseUrl)
            val healthPaths = arrayOf("/health", "/props")
            for (path in healthPaths) {
                var hConn: HttpURLConnection? = null
                try {
                    hConn = (URL(origin + path).openConnection() as HttpURLConnection).apply {
                        requestMethod = "GET"
                        instanceFollowRedirects = false
                        connectTimeout = 5000
                        readTimeout = 5000
                        setRequestProperty("Accept", "application/json")
                        setRequestProperty("User-Agent", "Paragrav-Android/2.0")
                        if (!apiKey.isNullOrBlank()) {
                            setRequestProperty("Authorization", "Bearer ${apiKey.trim()}")
                        }
                    }
                    if (hConn.responseCode == 200) {
                        try {
                            hConn.inputStream?.close()
                        } catch (_: Exception) {
                        }
                        res.put("ok", true)
                        res.put("verifiedViaProbe", true)
                        res.put("models", JSONArray())
                        return res
                    }
                } catch (_: Exception) {
                } finally {
                    hConn?.disconnect()
                }
            }
        }
        var conn: HttpURLConnection? = null
        try {
            val chatUrl = resolveOpenAiChatUrl(baseUrl, providerId, wireProtocol)
            val probeModel = if (!preferredModelId.isNullOrBlank()) preferredModelId.trim() else "gpt-4o-mini"
            val msgs = JSONArray().put(JSONObject().put("role", "user").put("content", "ping"))
            val payload = JSONObject().apply {
                put("model", probeModel)
                put("max_tokens", 1)
                put("messages", msgs)
            }

            val bytes = payload.toString().toByteArray(StandardCharsets.UTF_8)
            conn = (URL(chatUrl).openConnection() as HttpURLConnection).apply {
                requestMethod = "POST"
                instanceFollowRedirects = false
                connectTimeout = 10000
                readTimeout = if (isLoopback) 30000 else 15000
                doOutput = true
                setRequestProperty("Content-Type", "application/json; charset=utf-8")
                setRequestProperty("Accept", "application/json")
                setRequestProperty("User-Agent", "Paragrav-Android/2.0")
                if (!apiKey.isNullOrEmpty()) {
                    setRequestProperty("Authorization", "Bearer $apiKey")
                }
            }
            conn.outputStream.use { os ->
                os.write(bytes)
                os.flush()
            }

            val status = conn.responseCode
            val streamIn = if (status in 200..299) conn.inputStream else conn.errorStream
            val body = readStreamToString(streamIn)

            val authOk = (status in 200..299) ||
                (status == 400 && (body.contains("model") || body.contains("error"))) ||
                (status == 404 && body.contains("model"))
            if (authOk) {
                res.put("ok", true)
                res.put("verifiedViaProbe", true)
                res.put("models", JSONArray())
                return res
            }
        } catch (_: Exception) {
        } finally {
            conn?.disconnect()
        }
        return res
    }

    private fun formatHttpErrorPreview(body: String?): String {
        if (body == null || body.trim().isEmpty()) {
            return "(empty error response)"
        }
        try {
            val errJson = JSONObject(body)
            val errObj = errJson.optJSONObject("error")
            if (errObj != null) {
                val msg = errObj.optString("message", "")
                val type = errObj.optString("type", "")
                if (msg.isNotEmpty()) {
                    return if (type.isNotEmpty()) "$type: $msg" else msg
                }
            }
            val topMsg = errJson.optString("message", errJson.optString("detail", ""))
            if (topMsg.isNotEmpty()) {
                return topMsg
            }
        } catch (_: Exception) {
        }
        val clean = WHITESPACE_PATTERN.matcher(body.trim()).replaceAll(" ")
        return if (clean.length > 420) "${clean.substring(0, 420)}..." else clean
    }

    @JvmStatic
    fun buildExhaustedPoolErrorMessage(
        usable: List<AiProfileStore.ProfileSpec>?,
        health: AiProfileHealth?,
        nowMs: Long
    ): String {
        if (usable.isNullOrEmpty()) {
            return BYOK_SETUP_ERROR
        }
        val ids = ArrayList<String>(usable.size)
        for (s in usable) {
            ids.add(s.id)
        }
        val earliestResetMs = health?.getEarliestHardBlockResetMs(ids, nowMs) ?: 0L
        return if (earliestResetMs > 0L) {
            "All ${usable.size} enabled API key profile(s) are exhausted or invalid " +
                "(next reset in ${formatDurationHuman(earliestResetMs)}). " +
                "Add a new key or reset status in AI Models & API Keys."
        } else {
            "All ${usable.size} enabled API key profile(s) are exhausted or invalid. " +
                "Add a new key or reset status in AI Models & API Keys."
        }
    }

    @JvmStatic
    fun formatDurationHuman(ms: Long): String {
        if (ms <= 0L) return "now"
        val totalSec = maxOf(1L, (ms + 999L) / 1000L)
        val hours = totalSec / 3600L
        val mins = (totalSec % 3600L) / 60L
        val secs = totalSec % 60L
        if (hours > 0L) {
            return if (mins > 0L) "${hours}h ${mins}m" else "${hours}h"
        }
        if (mins > 0L) {
            return if (secs > 0L) "${mins}m ${secs}s" else "${mins}m"
        }
        return "${secs}s"
    }

    // -------------------------------------------------------------------------
    // Local Failover Routers (OpenAI / Anthropic / Native GenAI)
    // -------------------------------------------------------------------------

    @JvmStatic
    fun proxyChatCompletions(context: Context?, requestBody: String, clientOut: OutputStream) {
        val trackedOut = CloudCodeHybridProxy.CommitTrackingOutputStream(clientOut)
        try {
            ensureHealthLoaded(context)
            val baseReq = JSONObject(requestBody)
            val requestedModel = baseReq.optString("model", "")
            val cfg = getConfig(context)

            val allSpecs = AiProfileStore.extractSpecs(cfg)
            if (!cfg.optBoolean("enabled", false) || BYOK_SETUP_MODEL_ID == requestedModel || allSpecs.isEmpty()) {
                writeHttpJsonError(trackedOut, 400, BYOK_SETUP_ERROR)
                return
            }

            var preferredProfileId: String? = null
            var preferredProviderId: String? = null
            val (cleanRequestedModel, requestedEffort) = AiProfileStore.stripEffortSuffix(requestedModel)
            var baseModelId = cleanRequestedModel

            // BYOK / Enterprise LLM Gateway Orchestrator: route orchestrator model IDs to a configured key.
            if (isOrchestratorModelId(baseModelId)) {
                val orchModelId = resolveOrchestratorModelId(cfg, allSpecs, filterUsableSpecs(allSpecs))
                if (!orchModelId.isNullOrEmpty()) {
                    baseModelId = orchModelId
                } else {
                    writeHttpJsonError(trackedOut, 400, BYOK_SETUP_ERROR)
                    return
                }
            }

            if (cleanRequestedModel.contains("::")) {
                val idx = cleanRequestedModel.indexOf("::")
                val prefix = cleanRequestedModel.substring(0, idx)
                baseModelId = cleanRequestedModel.substring(idx + 2)
                if (findSpecById(allSpecs, prefix) != null) {
                    preferredProfileId = prefix
                } else {
                    preferredProviderId = prefix
                }
            }

            val activeProfileId = cfg.optString("activeProfileId", "")
            val autoFailover = cfg.optBoolean("autoFailover", true)
            val cooldownMs = maxOf(
                30L,
                cfg.optLong("failoverCooldownSeconds", AiProfileStore.DEFAULT_COOLDOWN_SECONDS.toLong())
            ) * 1000L

            val health = AiProfileHealth.getInstance()
            val nowMs = System.currentTimeMillis()
            val explicitLocalHf = CloudCodeHybridProxy.LOCAL_HF_PROFILE_ID == preferredProfileId
            val usable = filterUsableSpecs(allSpecs)
            val chain = if (explicitLocalHf) {
                val localSpec = findSpecById(allSpecs, CloudCodeHybridProxy.LOCAL_HF_PROFILE_ID)
                if (localSpec != null && localSpec.enabled) {
                    Collections.singletonList(localSpec)
                } else {
                    Collections.emptyList()
                }
            } else {
                AiProfileStore.buildCandidateChain(
                    allSpecs, activeProfileId, preferredProfileId, preferredProviderId,
                    autoFailover, health, nowMs
                )
            }

            if (chain.isEmpty()) {
                val errStatus = if (usable.isEmpty()) 400 else 429
                writeHttpJsonError(trackedOut, errStatus, buildExhaustedPoolErrorMessage(usable, health, nowMs))
                return
            }

            sanitizeOpenAiMessages(baseReq)
            val primary = chain[0]
            val originProviderId = preferredProviderId ?: primary.providerId
            val configuredActive = findSpecById(allSpecs, activeProfileId)
            val requestedIsReasoning = (requestedEffort.isNotEmpty() && "none" != requestedEffort) ||
                AiProfileStore.isReasoningModelId(baseModelId)

            // Only serialize baseReq once when there are multiple failover candidates;
            // on the common single-candidate path, mutate baseReq in place to avoid a 2x copy.
            val baseReqSerialized = if (chain.size > 1) baseReq.toString() else null

            val failureSummary = StringBuilder()
            var lastReason = ""
            var lastStatus = 502

            val isStreamReq = baseReq.optBoolean("stream", false)
            val isHybridReq = isOrchestratorModelId(cleanRequestedModel)

            for (i in chain.indices) {
                val cand = chain[i]
                val attemptReq = if (baseReqSerialized != null) JSONObject(baseReqSerialized) else baseReq
                val actualModelId = AiProfileStore.resolveModelForProfile(
                    cand, baseModelId, originProviderId, requestedIsReasoning
                )
                attemptReq.put("model", actualModelId)
                val candEfforts = AiProfileStore.findModelSupportedEfforts(cand, actualModelId)
                val effectiveEffort = AiProfileStore.clampEffortForSupported(
                    requestedEffort,
                    candEfforts
                )
                if (effectiveEffort.isNotEmpty()) {
                    applyEffortToOpenAiRequest(attemptReq, effectiveEffort, cand.providerId, cand.wireProtocol)
                }
                if (!explicitLocalHf && !CloudCodeHybridProxy.isLocalProfile(cand)) {
                    val learnedCap = OutputLimitGuard.getLearnedCap(cand.id, actualModelId)
                    val effMaxOut = OutputLimitGuard.resolveEffectiveOutboundMaxTokens(
                        cand, actualModelId, attemptReq, learnedCap
                    )
                    if (effMaxOut > 0) {
                        if (attemptReq.has("max_completion_tokens")) {
                            attemptReq.put("max_completion_tokens", effMaxOut)
                            attemptReq.remove("max_tokens")
                        } else {
                            attemptReq.put("max_tokens", effMaxOut)
                            attemptReq.remove("max_completion_tokens")
                        }
                    }
                }

                val poolName = if (explicitLocalHf || CloudCodeHybridProxy.isLocalProfile(cand)) "local" else "byok"
                val acctLabel = cand.name.ifBlank { cand.providerId.ifBlank { "Custom API Key" } }
                val telCap = AiTelemetryStore.CaptureOutputStream(trackedOut, isStreamReq)
                val attemptOut = CloudCodeHybridProxy.CommitTrackingOutputStream(telCap)
                val res = when (cand.wireProtocol) {
                    "anthropic" -> attemptAnthropicChatViaOpenAi(cand, actualModelId, attemptReq, cooldownMs, attemptOut)
                    "commandcode" -> attemptCommandCodeChatViaOpenAi(cand, actualModelId, attemptReq, cooldownMs, attemptOut)
                    "openai_responses" -> attemptOpenAiResponsesChat(context, cand, actualModelId, attemptReq, cooldownMs, attemptOut)
                    else -> attemptOpenAiChat(context, cand, attemptReq, cooldownMs, attemptOut)
                }
                val recStatus = if (res.outcome == AttemptOutcome.SUCCEEDED) 200 else res.httpStatus
                val errSnip = if (res.outcome != AttemptOutcome.SUCCEEDED) {
                    res.decision?.shortReason ?: res.errorBody
                } else {
                    ""
                }
                telCap.finish(
                    context,
                    AiTelemetryStore.Record(
                        modelId = actualModelId,
                        modelLabel = actualModelId,
                        provider = cand.providerId,
                        accountId = "$poolName:${cand.id}",
                        accountLabel = acctLabel,
                        pool = poolName,
                        isHybrid = isHybridReq,
                        status = recStatus,
                        retryCount = i,
                        errorSnippet = errSnip,
                    ),
                )

                if (res.outcome == AttemptOutcome.SUCCEEDED) {
                    health.recordSuccess(cand.id, System.currentTimeMillis())
                    val isAutoSelection = preferredProfileId.isNullOrEmpty() || AiProfileStore.AUTO_PROFILE_ID == preferredProfileId
                    if (!explicitLocalHf && (i > 0 || (isAutoSelection && cand.id != activeProfileId))) {
                        val fromSpec = if (i > 0) primary else configuredActive
                        val reason = if (lastReason.isNotEmpty()) {
                            lastReason
                        } else {
                            "Previous active profile exhausted/blocked"
                        }
                        promoteActiveProfileOnFailover(context, fromSpec, cand, reason, actualModelId)
                    }
                    return
                }
                if (res.outcome == AttemptOutcome.COMMITTED_ERROR) {
                    return
                }
                if (res.outcome == AttemptOutcome.TERMINAL_ERROR) {
                    if (!trackedOut.isCommitted()) {
                        writeRawHttpResponse(trackedOut, res.httpStatus, res.contentType, res.errorBody)
                    }
                    return
                }

                // FAILOVER_RETRYABLE
                if (res.decision != null) {
                    health.recordFailure(cand.id, res.decision, System.currentTimeMillis())
                    lastReason = res.decision.shortReason ?: "HTTP ${res.httpStatus}"
                } else {
                    lastReason = "HTTP ${res.httpStatus}"
                }
                if (res.httpStatus > 0) lastStatus = res.httpStatus
                if (failureSummary.isNotEmpty()) failureSummary.append("; ")
                failureSummary.append(cand.name).append(": ").append(lastReason)
                logWarnSafe("BYOK profile '${cand.name}' failed ($lastReason), trying next...")
            }

            if (!trackedOut.isCommitted()) {
                writeHttpJsonError(
                    trackedOut,
                    lastStatus,
                    "All ${chain.size} BYOK profile(s) failed: $failureSummary"
                )
            }
        } catch (e: Exception) {
            logWarnSafe("proxyChatCompletions error: ${e.message}")
            if (!trackedOut.isCommitted()) {
                try {
                    writeHttpJsonError(trackedOut, 502, "Gateway proxy error: ${e.message}")
                } catch (_: Exception) {
                }
            }
        }
    }

    @JvmStatic
    internal fun attemptOpenAiChat(
        cand: AiProfileStore.ProfileSpec,
        reqJson: JSONObject,
        cooldownMs: Long,
        clientOut: CloudCodeHybridProxy.CommitTrackingOutputStream
    ): AttemptResult = attemptOpenAiChat(null, cand, reqJson, cooldownMs, clientOut)

    @JvmStatic
    internal fun attemptOpenAiChat(
        app: Context?,
        cand: AiProfileStore.ProfileSpec,
        reqJson: JSONObject,
        cooldownMs: Long,
        clientOut: CloudCodeHybridProxy.CommitTrackingOutputStream
    ): AttemptResult {
        var conn: HttpURLConnection? = null
        val isManagedLocal = CloudCodeHybridProxy.isManagedLocalProfile(cand)
        val isLocalProfile = CloudCodeHybridProxy.isLocalProfile(cand)
        val compactLocal = CloudCodeHybridProxy.shouldCompactLocalPrompt(cand)
        val activeLoader = if (isManagedLocal) CloudCodeHybridProxy.getLocalModelLoader() else null
        var requestGuardActive = false
        try {
            val actualModelId = reqJson.optString("model", "")
            if (activeLoader != null) {
                activeLoader.beginRequest()
                requestGuardActive = true
                if (!activeLoader.ensureLoaded(app, actualModelId, 90000)) {
                    val errBody = CloudCodeHybridProxy.buildLoaderFailureErrorJson(actualModelId)
                    return AttemptResult.retryable(
                        AiProfileHealth.classifyHttpFailure(503, errBody, null, cooldownMs),
                        503,
                        errBody
                    )
                }
            }
            if (!CloudCodeHybridProxy.resolveModelSupportsImages(cand, actualModelId)) {
                GeminiWireTranslator.stripUnsupportedMediaForTextOnlyModel(reqJson)
            }
            val liveLocalCtx = if (isLocalProfile) {
                CloudCodeHybridProxy.resolveLiveLocalContextTokens(app, cand, actualModelId, activeLoader)
            } else {
                0
            }
            CloudCodeHybridProxy.clampLocalMaxTokens(reqJson, cand, actualModelId, liveLocalCtx)
            if (compactLocal) {
                GeminiWireTranslator.compactOpenAiRequestForLocal(
                    reqJson,
                    CloudCodeHybridProxy.resolveMaxLocalTools(cand),
                    if (liveLocalCtx > 0) liveLocalCtx else 8192
                )
            }
            val targetEndpoint = resolveOpenAiChatUrl(cand.baseUrl, cand.providerId, cand.wireProtocol)
            val isStream = reqJson.optBoolean("stream", false)

            val effectiveApiKey = if (app != null && "xai".equals(cand.providerId, ignoreCase = true)) {
                val (freshKey, refreshErr) = com.paragrav.oauth.XaiAuthManager.ensureFreshAccessToken(app, cand)
                if (refreshErr != null) {
                    val errBody = JSONObject().put("error", JSONObject().put("message", refreshErr).put("code", 401)).toString()
                    return AttemptResult.terminal(401, "application/json; charset=utf-8", errBody)
                }
                freshKey
            } else if ("chatgpt".equals(cand.providerId, ignoreCase = true)) {
                val (freshKey, refreshErr) = com.paragrav.oauth.ChatGptAuthManager.ensureFreshAccessToken(app, cand)
                if (refreshErr != null) {
                    val errBody = JSONObject().put("error", JSONObject().put("message", refreshErr).put("code", 401)).toString()
                    return AttemptResult.terminal(401, "application/json; charset=utf-8", errBody)
                }
                freshKey
            } else {
                cand.apiKey
            }

            var localOverflowRetried = false
            var outputCapRetriesUsed = 0
            val maxAttempts = (if (isLocalProfile) 2 else 1) + (if (!isLocalProfile) 2 else 0)
            var currentCtxBudget = if (liveLocalCtx > 0) liveLocalCtx else 8192
            var finalStatus = 200
            var finalContentType = "application/json; charset=utf-8"
            for (localAttempt in 0 until maxAttempts) {
                val outBytes = reqJson.toString().toByteArray(StandardCharsets.UTF_8)

                val c = URL(targetEndpoint).openConnection() as HttpURLConnection
                conn = c
                CloudCodeHybridProxy.applyKeepAliveSslFactory(c)
                c.requestMethod = "POST"
                c.doOutput = true
                c.setFixedLengthStreamingMode(outBytes.size)
                c.connectTimeout = CloudCodeHybridProxy.CONNECT_TIMEOUT_MS
                c.readTimeout = if (isStream) {
                    CloudCodeHybridProxy.STREAM_READ_TIMEOUT_MS
                } else {
                    CloudCodeHybridProxy.GENERATE_READ_TIMEOUT_MS
                }
                c.setRequestProperty("Content-Type", "application/json; charset=utf-8")
                c.setRequestProperty("User-Agent", "Paragrav-Android/2.0")
                c.setRequestProperty("Accept", if (isStream) "text/event-stream" else "application/json")
                c.setRequestProperty("Accept-Encoding", "identity")

                if (isOpenCodeHostUrl(targetEndpoint)) {
                    applyOpenCodeCompatHeaders(c, effectiveApiKey)
                }

                if (effectiveApiKey.isNotEmpty()) {
                    if (isOpenCodeHostUrl(targetEndpoint)) {
                        // Already applied by applyOpenCodeCompatHeaders.
                    } else if ("anthropic" == cand.providerId || "custom_anthropic" == cand.providerId) {
                        c.setRequestProperty("x-api-key", effectiveApiKey)
                        c.setRequestProperty("anthropic-version", "2023-06-01")
                        val host = try { URL(targetEndpoint).host.lowercase(Locale.US) } catch (_: Exception) { "" }
                        if (host != "api.anthropic.com") {
                            c.setRequestProperty("Authorization", "Bearer $effectiveApiKey")
                        }
                    } else if ("openrouter" == cand.providerId) {
                        c.setRequestProperty("Authorization", "Bearer $effectiveApiKey")
                        c.setRequestProperty("HTTP-Referer", "https://paragrav.app")
                        c.setRequestProperty("X-Title", "Paragrav Android")
                    } else {
                        c.setRequestProperty("Authorization", "Bearer $effectiveApiKey")
                    }
                }

                cand.rawJson?.optJSONObject("customHeaders")?.let { applyCustomHeaders(c, it) }

                c.outputStream.use { os ->
                    os.write(outBytes)
                    os.flush()
                }

                val status = c.responseCode
                var contentType = c.contentType
                if (contentType.isNullOrEmpty()) {
                    contentType = "application/json; charset=utf-8"
                }
                if (status !in 200..299) {
                    val errBody = readStreamToString(c.errorStream, 65536)
                    if (status == 400 && isLocalProfile && !localOverflowRetried && localAttempt == 0) {
                        val overflow = CloudCodeHybridProxy.parseContextOverflowError(status, errBody)
                        if (overflow != null) {
                            localOverflowRetried = true
                            c.disconnect()
                            conn = null
                            val retryCtx = CloudCodeHybridProxy.computeTighterRetryContextBudget(
                                overflow, currentCtxBudget
                            )
                            currentCtxBudget = retryCtx
                            logWarnSafe(
                                "Local OpenAI chat context overflow (n_ctx=${overflow.nCtx}" +
                                    ", n_prompt=${overflow.nPromptTokens}); retrying once with tightened budget=$retryCtx"
                            )
                            CloudCodeHybridProxy.clampLocalMaxTokens(reqJson, cand, actualModelId, retryCtx)
                            GeminiWireTranslator.compactOpenAiRequestForLocal(
                                reqJson,
                                CloudCodeHybridProxy.resolveMaxLocalTools(cand),
                                retryCtx
                            )
                            continue
                        }
                    }
                    if (!isLocalProfile && outputCapRetriesUsed < 2) {
                        var curCap = OutputLimitGuard.currentMaxOutputTokens("openai", reqJson)
                        if (curCap <= 0) curCap = OutputLimitGuard.DEFAULT_CLOUD_MAX_OUTPUT_TOKENS
                        val newCap = OutputLimitGuard.parseMaxOutputTokensLimitError(status, errBody, curCap)
                        if (newCap > 0) {
                            outputCapRetriesUsed++
                            OutputLimitGuard.recordCap(cand.id, actualModelId, newCap)
                            if (OutputLimitGuard.applyMaxTokensToPayload("openai", reqJson, newCap)) {
                                c.disconnect()
                                conn = null
                                continue
                            }
                        }
                    }
                    val retryAfter = c.getHeaderField("Retry-After")
                    val decision = AiProfileHealth.classifyHttpFailure(status, errBody, retryAfter, cooldownMs)
                    if (decision.shouldFailover && !isManagedLocal) {
                        return AttemptResult.retryable(decision, status, errBody)
                    }
                    return AttemptResult.terminal(status, contentType, errBody)
                }
                finalStatus = status
                finalContentType = contentType
                break
            }

            val activeConn = conn!!
            activeConn.inputStream.use { streamIn ->
                CloudCodeHybridProxy.writeChunkedStreamResponse(
                    finalStatus, finalContentType, activeConn.contentEncoding, streamIn, clientOut
                )
            }
            return AttemptResult.success()
        } catch (err: OutOfMemoryError) {
            return handleOpenAiAttemptCriticalError(clientOut, err)
        } catch (err: StackOverflowError) {
            return handleOpenAiAttemptCriticalError(clientOut, err)
        } catch (e: Exception) {
            if (clientOut.isCommitted()) {
                return AttemptResult.committedError()
            }
            val decision = AiProfileHealth.classifyNetworkFailure(e, cooldownMs)
            return AttemptResult.retryable(decision, 502, "")
        } finally {
            conn?.disconnect()
            if (requestGuardActive && activeLoader != null) {
                try {
                    activeLoader.endRequest()
                } catch (_: Throwable) {
                }
            }
        }
    }

    private fun handleOpenAiAttemptCriticalError(
        clientOut: CloudCodeHybridProxy.CommitTrackingOutputStream,
        err: Throwable
    ): AttemptResult {
        logWarnSafe("attemptOpenAiChat critical error: ${err.javaClass.simpleName}: ${err.message}")
        if (clientOut.isCommitted()) {
            return AttemptResult.committedError()
        }
        return AttemptResult.terminal(
            503,
            "application/json; charset=utf-8",
            "{\"error\":{\"message\":\"Gateway resource limit exceeded (${err.javaClass.simpleName})\",\"code\":503}}"
        )
    }

    @JvmStatic
    fun proxyNativeAnthropicMessages(context: Context?, requestBody: String, clientOut: OutputStream) {
        val trackedOut = CloudCodeHybridProxy.CommitTrackingOutputStream(clientOut)
        try {
            ensureHealthLoaded(context)
            val baseReq = JSONObject(requestBody)
            val cfg = getConfig(context)
            if (!cfg.optBoolean("enabled", false)) {
                writeHttpJsonError(trackedOut, 400, BYOK_SETUP_ERROR)
                return
            }
            val allSpecs = AiProfileStore.extractSpecs(cfg)
            val anthSpecs = ArrayList<AiProfileStore.ProfileSpec>()
            for (s in allSpecs) {
                if ("anthropic" == s.wireProtocol) {
                    anthSpecs.add(s)
                }
            }
            val activeProfileId = cfg.optString("activeProfileId", "")
            val autoFailover = cfg.optBoolean("autoFailover", true)
            val cooldownMs = maxOf(
                30L,
                cfg.optLong("failoverCooldownSeconds", AiProfileStore.DEFAULT_COOLDOWN_SECONDS.toLong())
            ) * 1000L

            val requestedModel = baseReq.optString("model", "")
            val (cleanRequestedModel, requestedEffort) = AiProfileStore.stripEffortSuffix(requestedModel)
            var baseModelId = cleanRequestedModel
            var preferredProfileId: String? = null
            var preferredProviderId: String? = null
            if (isOrchestratorModelId(baseModelId)) {
                val orchModelId = resolveOrchestratorModelId(cfg, allSpecs, filterUsableSpecs(anthSpecs))
                if (!orchModelId.isNullOrEmpty()) {
                    baseModelId = orchModelId
                } else {
                    writeHttpJsonError(trackedOut, 400, BYOK_SETUP_ERROR)
                    return
                }
            }
            if (cleanRequestedModel.contains("::")) {
                val idx = cleanRequestedModel.indexOf("::")
                val prefix = cleanRequestedModel.substring(0, idx)
                baseModelId = cleanRequestedModel.substring(idx + 2)
                if (findSpecById(allSpecs, prefix) != null) {
                    preferredProfileId = prefix
                } else {
                    preferredProviderId = prefix
                }
            }

            val health = AiProfileHealth.getInstance()
            val nowMs = System.currentTimeMillis()
            val anthUsable = filterUsableSpecs(anthSpecs)
            val chain = AiProfileStore.buildCandidateChain(
                anthSpecs,
                activeProfileId,
                preferredProfileId,
                preferredProviderId ?: "anthropic",
                autoFailover,
                health,
                nowMs
            )

            if (chain.isEmpty()) {
                val errStatus = if (anthUsable.isEmpty()) 400 else 429
                writeHttpJsonError(
                    trackedOut,
                    errStatus,
                    if (anthUsable.isEmpty()) "No Anthropic profile configured"
                    else buildExhaustedPoolErrorMessage(anthUsable, health, nowMs)
                )
                return
            }

            val primary = chain[0]
            val configuredActive = findSpecById(anthSpecs, activeProfileId)
            val originProviderId = preferredProviderId ?: primary.providerId
            val isReasoning = (requestedEffort.isNotEmpty() && "none" != requestedEffort) ||
                AiProfileStore.isReasoningModelId(baseModelId)
            val baseReqSerialized = if (chain.size > 1) baseReq.toString() else null

            val failureSummary = StringBuilder()
            var lastReason = ""
            var lastStatus = 502

            for (i in chain.indices) {
                val cand = chain[i]
                val attemptReq = if (baseReqSerialized != null) JSONObject(baseReqSerialized) else baseReq
                val targetModel = AiProfileStore.resolveModelForProfile(
                    cand, baseModelId, originProviderId, isReasoning
                )
                if (targetModel.isNotEmpty()) {
                    attemptReq.put("model", targetModel)
                }
                val effectiveEffort = AiProfileStore.clampEffortForSupported(
                    requestedEffort,
                    AiProfileStore.findModelSupportedEfforts(cand, targetModel)
                )
                if (effectiveEffort.isNotEmpty()) {
                    applyEffortToAnthropicRequest(attemptReq, effectiveEffort, targetModel, cand.rawJson)
                }

                val res = attemptNativeAnthropic(cand, attemptReq, cooldownMs, trackedOut)
                if (res.outcome == AttemptOutcome.SUCCEEDED) {
                    health.recordSuccess(cand.id, System.currentTimeMillis())
                    val isAutoSelection = preferredProfileId.isNullOrEmpty() || AiProfileStore.AUTO_PROFILE_ID == preferredProfileId
                    if (i > 0 || (isAutoSelection && cand.id != activeProfileId)) {
                        val fromSpec = if (i > 0) primary else configuredActive
                        val reason = if (lastReason.isNotEmpty()) {
                            lastReason
                        } else {
                            "Previous active profile exhausted/blocked"
                        }
                        promoteActiveProfileOnFailover(context, fromSpec, cand, reason, targetModel)
                    }
                    return
                }
                if (res.outcome == AttemptOutcome.COMMITTED_ERROR) return
                if (res.outcome == AttemptOutcome.TERMINAL_ERROR) {
                    if (!trackedOut.isCommitted()) {
                        writeRawHttpResponse(trackedOut, res.httpStatus, res.contentType, res.errorBody)
                    }
                    return
                }
                if (res.decision != null) {
                    health.recordFailure(cand.id, res.decision, System.currentTimeMillis())
                    lastReason = res.decision.shortReason ?: "HTTP ${res.httpStatus}"
                } else {
                    lastReason = "HTTP ${res.httpStatus}"
                }
                if (res.httpStatus > 0) lastStatus = res.httpStatus
                if (failureSummary.isNotEmpty()) failureSummary.append("; ")
                failureSummary.append(cand.name).append(": ").append(lastReason)
            }

            if (!trackedOut.isCommitted()) {
                writeHttpJsonError(trackedOut, lastStatus, "All Anthropic profile(s) failed: $failureSummary")
            }
        } catch (e: Exception) {
            if (!trackedOut.isCommitted()) {
                try {
                    writeHttpJsonError(trackedOut, 502, "Anthropic proxy error: ${e.message}")
                } catch (_: Exception) {
                }
            }
        }
    }

    private fun attemptNativeAnthropic(
        cand: AiProfileStore.ProfileSpec,
        reqJson: JSONObject,
        cooldownMs: Long,
        clientOut: CloudCodeHybridProxy.CommitTrackingOutputStream
    ): AttemptResult {
        var conn: HttpURLConnection? = null
        return try {
            val baseUrl = if (cand.baseUrl.isEmpty()) "https://api.anthropic.com/v1" else cand.baseUrl
            val targetEndpoint = resolveAnthropicMessagesUrl(baseUrl)
            val outBytes = reqJson.toString().toByteArray(StandardCharsets.UTF_8)
            val isStream = reqJson.optBoolean("stream", false)

            conn = (URL(targetEndpoint).openConnection() as HttpURLConnection).apply {
                CloudCodeHybridProxy.applyKeepAliveSslFactory(this)
                requestMethod = "POST"
                doOutput = true
                connectTimeout = CloudCodeHybridProxy.CONNECT_TIMEOUT_MS
                readTimeout = if (isStream) {
                    CloudCodeHybridProxy.STREAM_READ_TIMEOUT_MS
                } else {
                    CloudCodeHybridProxy.GENERATE_READ_TIMEOUT_MS
                }
                setRequestProperty("Content-Type", "application/json; charset=utf-8")
                setRequestProperty("User-Agent", "Paragrav-Android/2.0")
                setRequestProperty("anthropic-version", "2023-06-01")
                setRequestProperty("Accept", if (isStream) "text/event-stream" else "application/json")
                if (isOpenCodeHostUrl(targetEndpoint)) {
                    applyOpenCodeCompatHeaders(this, cand.apiKey)
                }
                if (cand.apiKey.isNotEmpty()) {
                    setRequestProperty("x-api-key", cand.apiKey)
                    val host = try { URL(targetEndpoint).host.lowercase(Locale.US) } catch (_: Exception) { "" }
                    if (host != "api.anthropic.com") {
                        setRequestProperty("Authorization", "Bearer ${cand.apiKey}")
                    }
                }
            }
            cand.rawJson?.optJSONObject("customHeaders")?.let { applyCustomHeaders(conn, it) }

            conn.outputStream.use { os ->
                os.write(outBytes)
                os.flush()
            }
            val status = conn.responseCode
            var contentType = conn.contentType
            if (contentType.isNullOrEmpty()) {
                contentType = "application/json; charset=utf-8"
            }

            if (status !in 200..299) {
                val errBody = readStreamToString(conn.errorStream)
                val retryAfter = conn.getHeaderField("Retry-After")
                val decision = AiProfileHealth.classifyHttpFailure(status, errBody, retryAfter, cooldownMs)
                if (decision.shouldFailover) {
                    return AttemptResult.retryable(decision, status, errBody)
                }
                return AttemptResult.terminal(status, contentType, errBody)
            }

            conn.inputStream.use { streamIn ->
                CloudCodeHybridProxy.writeChunkedStreamResponse(
                    status, contentType, conn.contentEncoding, streamIn, clientOut
                )
            }
            AttemptResult.success()
        } catch (e: Exception) {
            if (clientOut.isCommitted()) {
                AttemptResult.committedError()
            } else {
                AttemptResult.retryable(AiProfileHealth.classifyNetworkFailure(e, cooldownMs), 502, "")
            }
        } finally {
            conn?.disconnect()
        }
    }

    @JvmStatic
    fun proxyNativeGenAi(
        context: Context?,
        requestPath: String?,
        requestBody: String?,
        clientOut: OutputStream
    ) {
        val trackedOut = CloudCodeHybridProxy.CommitTrackingOutputStream(clientOut)
        try {
            ensureHealthLoaded(context)
            val cfg = getConfig(context)
            if (!cfg.optBoolean("enabled", false)) {
                writeHttpJsonError(trackedOut, 400, BYOK_SETUP_ERROR)
                return
            }
            val allSpecs = AiProfileStore.extractSpecs(cfg)

            val activeProfileId = cfg.optString("activeProfileId", "")
            val autoFailover = cfg.optBoolean("autoFailover", true)
            val cooldownMs = maxOf(
                30L,
                cfg.optLong("failoverCooldownSeconds", AiProfileStore.DEFAULT_COOLDOWN_SECONDS.toLong())
            ) * 1000L

            val cleanPath = AiProfileStore.stripGenAiKeyQueryParam(requestPath)
            val genAiAction = extractGatewayGenAiActionFromPath(cleanPath)
            val isStream = genAiAction.equals("streamGenerateContent", ignoreCase = true) ||
                cleanPath.contains(":streamGenerateContent", ignoreCase = true)
            val isCountTokens = genAiAction.equals("countTokens", ignoreCase = true) ||
                cleanPath.contains(":countTokens", ignoreCase = true)
            val rawRequestedModel = extractGatewayGenAiModelFromPath(cleanPath)
            if (BYOK_SETUP_MODEL_ID == rawRequestedModel) {
                writeHttpJsonError(trackedOut, 400, BYOK_SETUP_ERROR)
                return
            }
            val (cleanRequestedModel, requestedEffort) = AiProfileStore.stripEffortSuffix(rawRequestedModel)
            var requestedModel = cleanRequestedModel
            var preferredProfileId: String? = null
            var preferredProviderId: String? = null
            if (cleanRequestedModel.contains("::")) {
                val idx = cleanRequestedModel.indexOf("::")
                val prefix = cleanRequestedModel.substring(0, idx)
                requestedModel = cleanRequestedModel.substring(idx + 2)
                if (findSpecById(allSpecs, prefix) != null) {
                    preferredProfileId = prefix
                } else {
                    preferredProviderId = prefix
                }
            }
            if (isOrchestratorModelId(requestedModel)) {
                val usableSpecs = filterUsableSpecs(allSpecs)
                val orchModelId = resolveOrchestratorModelId(cfg, allSpecs, usableSpecs)
                if (!orchModelId.isNullOrEmpty()) {
                    requestedModel = orchModelId
                } else {
                    writeHttpJsonError(trackedOut, 400, BYOK_SETUP_ERROR)
                    return
                }
            }

            val health = AiProfileHealth.getInstance()
            val nowMs = System.currentTimeMillis()
            if (isCountTokens) {
                val parsedReq = try {
                    JSONObject(if (requestBody.isNullOrBlank()) "{}" else requestBody!!)
                } catch (_: Exception) {
                    JSONObject()
                }
                var estimate = 0
                val probeSpec = if (!preferredProfileId.isNullOrEmpty()) {
                    findSpecById(allSpecs, preferredProfileId)
                } else {
                    filterUsableSpecs(allSpecs).firstOrNull()
                }
                val isCompactedLocal = probeSpec != null &&
                    CloudCodeHybridProxy.isLocalProfile(probeSpec) &&
                    CloudCodeHybridProxy.shouldCompactLocalPrompt(probeSpec)
                if (isCompactedLocal) {
                    val localCtx = CloudCodeHybridProxy.resolveLiveLocalContextTokens(
                        context, probeSpec, requestedModel,
                        if (CloudCodeHybridProxy.isManagedLocalProfile(probeSpec)) CloudCodeHybridProxy.getLocalModelLoader() else null
                    )
                    estimate = GeminiWireTranslator.estimateCompactedLocalGeminiTokens(parsedReq, localCtx)
                } else {
                    estimate = GeminiWireTranslator.estimatePromptTokens(parsedReq)
                }
                val respBytes = JSONObject().put("totalTokens", maxOf(0, estimate)).toString().toByteArray(StandardCharsets.UTF_8)
                val hdr = "HTTP/1.1 200 OK\r\n" +
                    "Content-Type: application/json; charset=utf-8\r\n" +
                    "Content-Length: ${respBytes.size}\r\n" +
                    "Cache-Control: no-cache\r\n" +
                    "Connection: close\r\n\r\n"
                trackedOut.write(hdr.toByteArray(StandardCharsets.UTF_8))
                trackedOut.write(respBytes)
                trackedOut.flush()
                return
            }

            val allUsable = filterUsableSpecs(allSpecs)
            val chain = if (!preferredProviderId.isNullOrEmpty() && preferredProfileId != CloudCodeHybridProxy.LOCAL_HF_PROFILE_ID) {
                AiProfileStore.buildCandidateChain(
                    allSpecs, activeProfileId, preferredProfileId, preferredProviderId, autoFailover, health, nowMs
                )
            } else {
                CloudCodeHybridProxy.selectByokCandidateChain(
                    allSpecs, activeProfileId, preferredProfileId, autoFailover, health, nowMs
                )
            }

            if (chain.isEmpty()) {
                val errStatus = if (allUsable.isEmpty()) 400 else 429
                writeHttpJsonError(
                    trackedOut,
                    errStatus,
                    if (allUsable.isEmpty()) "No BYOK profile configured"
                    else buildExhaustedPoolErrorMessage(allUsable, health, nowMs)
                )
                return
            }

            val isReasoning = (requestedEffort.isNotEmpty() && "none" != requestedEffort) ||
                AiProfileStore.isReasoningModelId(requestedModel)
            val primary = chain[0]
            val originProviderId = preferredProviderId ?: primary.providerId
            val configuredActive = findSpecById(allSpecs, activeProfileId)
            val innerGeminiReq = try {
                JSONObject(if (requestBody.isNullOrBlank()) "{}" else requestBody!!)
            } catch (_: Exception) {
                JSONObject()
            }
            val isTitleReq = TitleGenOptimizer.rewriteInPlaceIfTitleRequest(innerGeminiReq)
            val effectiveRequestBody = if (isTitleReq) innerGeminiReq.toString() else requestBody

            val failureSummary = StringBuilder()
            var lastReason = ""
            var lastStatus = 502

            for (i in chain.indices) {
                val cand = chain[i]
                var targetModel = requestedModel
                var candPath = cleanPath
                val modelForEffort: String
                if (requestedModel.isNotEmpty()) {
                    targetModel = AiProfileStore.resolveModelForProfile(
                        cand, requestedModel, originProviderId, isReasoning
                    )
                    modelForEffort = targetModel
                    candPath = rewriteGatewayGenAiModelInPath(cleanPath, targetModel) ?: cleanPath
                } else {
                    modelForEffort = targetModel
                }
                val effectiveEffort = AiProfileStore.clampEffortForSupported(
                    requestedEffort,
                    AiProfileStore.findModelSupportedEfforts(cand, modelForEffort)
                )
                val poolName = if (CloudCodeHybridProxy.isLocalProfile(cand)) "local" else "byok"
                val acctLabel = cand.name.ifBlank { cand.providerId.ifBlank { "Custom API Key" } }
                if ("genai" == cand.wireProtocol) {
                    val attemptBody = applyEffortToGenAiRequestBody(effectiveRequestBody, effectiveEffort, targetModel)
                    val natTelCap = AiTelemetryStore.CaptureOutputStream(trackedOut, isStream)
                    val natOut = CloudCodeHybridProxy.CommitTrackingOutputStream(natTelCap)
                    val res = attemptNativeGenAi(cand, candPath, attemptBody, cooldownMs, natOut, isTitleReq)
                    val natStatus = if (res.outcome == AttemptOutcome.SUCCEEDED) 200 else res.httpStatus
                    val natErrSnip = if (res.outcome != AttemptOutcome.SUCCEEDED) {
                        res.decision?.shortReason ?: res.errorBody
                    } else {
                        ""
                    }
                    natTelCap.finish(
                        context,
                        AiTelemetryStore.Record(
                            modelId = modelForEffort.ifBlank { targetModel.ifBlank { "unknown" } },
                            modelLabel = modelForEffort.ifBlank { targetModel },
                            provider = cand.providerId,
                            accountId = "$poolName:${cand.id}",
                            accountLabel = acctLabel,
                            pool = poolName,
                            isHybrid = false,
                            status = natStatus,
                            retryCount = i,
                            errorSnippet = natErrSnip,
                        ),
                    )
                    if (res.outcome == AttemptOutcome.SUCCEEDED) {
                        health.recordSuccess(cand.id, System.currentTimeMillis())
                        val isAutoSelection = preferredProfileId.isNullOrEmpty() || AiProfileStore.AUTO_PROFILE_ID == preferredProfileId
                        if (i > 0 || (isAutoSelection && cand.id != activeProfileId)) {
                            val fromSpec = if (i > 0) primary else configuredActive
                            val reason = if (lastReason.isNotEmpty()) {
                                lastReason
                            } else {
                                "Previous active profile exhausted/blocked"
                            }
                            promoteActiveProfileOnFailover(context, fromSpec, cand, reason, targetModel)
                        }
                        return
                    }
                    if (res.outcome == AttemptOutcome.COMMITTED_ERROR) return
                    if (res.outcome == AttemptOutcome.TERMINAL_ERROR) {
                        if (!natOut.isCommitted()) {
                            writeRawHttpResponse(natOut, res.httpStatus, res.contentType, res.errorBody)
                        }
                        return
                    }
                    if (res.decision != null) {
                        health.recordFailure(cand.id, res.decision, System.currentTimeMillis())
                        lastReason = res.decision.shortReason ?: "HTTP ${res.httpStatus}"
                    } else {
                        lastReason = "HTTP ${res.httpStatus}"
                    }
                    if (res.httpStatus > 0) lastStatus = res.httpStatus
                    if (failureSummary.isNotEmpty()) failureSummary.append("; ")
                    failureSummary.append(cand.name).append(": ").append(lastReason)
                    logWarnSafe("GenAI profile '${cand.name}' failed ($lastReason), trying next...")
                    continue
                }
                val byokTelCap = AiTelemetryStore.CaptureOutputStream(trackedOut, isStream)
                val byokAttemptOut = CloudCodeHybridProxy.CommitTrackingOutputStream(byokTelCap)
                val res = CloudCodeHybridProxy.executeByokAttempt(
                    context, cand, modelForEffort.ifBlank { targetModel }, effectiveEffort, innerGeminiReq, isStream,
                    cooldownMs, byokAttemptOut, null, null, null, nativeGenAi = true,
                    isTitleReq = isTitleReq
                )
                val byokStatus = if (res.outcome == CloudCodeHybridProxy.AttemptOutcome.SUCCEEDED) 200 else res.httpStatus
                val byokErrSnip = if (res.outcome != CloudCodeHybridProxy.AttemptOutcome.SUCCEEDED) {
                    res.decision?.shortReason ?: res.errorBody
                } else {
                    ""
                }
                byokTelCap.finish(
                    context,
                    AiTelemetryStore.Record(
                        modelId = modelForEffort.ifBlank { targetModel.ifBlank { "unknown" } },
                        modelLabel = modelForEffort.ifBlank { targetModel },
                        provider = cand.providerId,
                        accountId = "$poolName:${cand.id}",
                        accountLabel = acctLabel,
                        pool = poolName,
                        isHybrid = false,
                        status = byokStatus,
                        retryCount = i,
                        errorSnippet = byokErrSnip,
                    ),
                )
                if (res.outcome == CloudCodeHybridProxy.AttemptOutcome.SUCCEEDED) {
                    health.recordSuccess(cand.id, System.currentTimeMillis())
                    val isAutoSelection = preferredProfileId.isNullOrEmpty() || AiProfileStore.AUTO_PROFILE_ID == preferredProfileId
                    if (i > 0 || (isAutoSelection && cand.id != activeProfileId)) {
                        val fromSpec = if (i > 0) primary else configuredActive
                        val reason = if (lastReason.isNotEmpty()) {
                            lastReason
                        } else {
                            "Previous active profile exhausted/blocked"
                        }
                        promoteActiveProfileOnFailover(context, fromSpec, cand, reason, targetModel)
                    }
                    return
                }
                if (res.outcome == CloudCodeHybridProxy.AttemptOutcome.COMMITTED_ERROR) return
                if (res.outcome == CloudCodeHybridProxy.AttemptOutcome.TERMINAL_ERROR) {
                    if (!byokAttemptOut.isCommitted()) {
                        writeRawHttpResponse(
                            byokAttemptOut, res.httpStatus,
                            res.contentType.ifEmpty { "application/json; charset=utf-8" },
                            res.errorBody
                        )
                    }
                    return
                }
                if (res.decision != null) {
                    health.recordFailure(cand.id, res.decision, System.currentTimeMillis())
                    lastReason = res.decision.shortReason ?: "HTTP ${res.httpStatus}"
                } else {
                    lastReason = "HTTP ${res.httpStatus}"
                }
                if (res.httpStatus > 0) lastStatus = res.httpStatus
                if (failureSummary.isNotEmpty()) failureSummary.append("; ")
                failureSummary.append(cand.name).append(": ").append(lastReason)
                logWarnSafe("BYOK profile '${cand.name}' failed ($lastReason), trying next...")
            }

            if (!trackedOut.isCommitted()) {
                writeHttpJsonError(trackedOut, lastStatus, "All BYOK profile(s) failed: $failureSummary")
            }
        } catch (e: Exception) {
            if (!trackedOut.isCommitted()) {
                try {
                    writeHttpJsonError(trackedOut, 502, "GenAI proxy error: ${e.message}")
                } catch (_: Exception) {
                }
            }
        }
    }

    private fun attemptNativeGenAi(
        cand: AiProfileStore.ProfileSpec,
        cleanPath: String,
        requestBody: String?,
        cooldownMs: Long,
        clientOut: CloudCodeHybridProxy.CommitTrackingOutputStream,
        isTitleReq: Boolean = false
    ): AttemptResult {
        var conn: HttpURLConnection? = null
        return try {
            var baseUrl = if (cand.baseUrl.isEmpty()) {
                "https://generativelanguage.googleapis.com"
            } else {
                cand.baseUrl
            }
            if (baseUrl.endsWith("/v1beta") && cleanPath.startsWith("/v1beta")) {
                baseUrl = baseUrl.substring(0, baseUrl.length - "/v1beta".length)
            }
            val targetUrl = baseUrl + if (cleanPath.startsWith("/")) cleanPath else "/$cleanPath"
            val outBytes = (requestBody ?: "").toByteArray(StandardCharsets.UTF_8)

            conn = (URL(targetUrl).openConnection() as HttpURLConnection).apply {
                CloudCodeHybridProxy.applyKeepAliveSslFactory(this)
                requestMethod = "POST"
                doOutput = true
                connectTimeout = CloudCodeHybridProxy.CONNECT_TIMEOUT_MS
                readTimeout = CloudCodeHybridProxy.resolveReadTimeoutMs(cleanPath, false)
                setRequestProperty("Content-Type", "application/json; charset=utf-8")
                setRequestProperty("User-Agent", "Paragrav-Android/2.0")
                if (cand.apiKey.isNotEmpty()) {
                    setRequestProperty("x-goog-api-key", cand.apiKey)
                }
            }
            cand.rawJson?.optJSONObject("customHeaders")?.let { applyCustomHeaders(conn, it) }

            conn.outputStream.use { os ->
                os.write(outBytes)
                os.flush()
            }

            val status = conn.responseCode
            var contentType = conn.contentType
            if (contentType.isNullOrEmpty()) {
                contentType = "application/json; charset=utf-8"
            }

            if (status !in 200..299) {
                val errBody = readStreamToString(conn.errorStream)
                val retryAfter = conn.getHeaderField("Retry-After")
                val decision = AiProfileHealth.classifyHttpFailure(status, errBody, retryAfter, cooldownMs)
                if (decision.shouldFailover) {
                    return AttemptResult.retryable(decision, status, errBody)
                }
                return AttemptResult.terminal(status, contentType, errBody)
            }

            val contentEncoding = conn.contentEncoding
            if (isTitleReq) {
                val isStreamPath = cleanPath.contains("streamGenerateContent", ignoreCase = true) ||
                    contentType.lowercase(Locale.US).contains("text/event-stream")
                val (prefix, eof) = TitleGenOptimizer.readBoundedPrefix(conn.inputStream)
                if (eof) {
                    val plainBuf = TitleGenOptimizer.maybeGunzipBounded(prefix, contentEncoding)
                    val sanitized = if (plainBuf != null) {
                        TitleGenOptimizer.sanitizeTranslatedBufferedBody(plainBuf, isStreamPath)
                    } else {
                        null
                    }
                    if (sanitized != null) {
                        CloudCodeHybridProxy.writeRawResponse(clientOut, status, contentType, sanitized)
                    } else {
                        CloudCodeHybridProxy.writeRawResponseWithEncoding(
                            clientOut, status, contentType, contentEncoding, prefix
                        )
                    }
                    return AttemptResult.success()
                }
                val fullStream = TitleGenOptimizer.sequenceStream(
                    prefix, conn.inputStream
                )
                CloudCodeHybridProxy.writeChunkedStreamResponse(
                    status, contentType, contentEncoding, fullStream, clientOut
                )
                return AttemptResult.success()
            }

            conn.inputStream.use { streamIn ->
                CloudCodeHybridProxy.writeChunkedStreamResponse(
                    status, contentType, contentEncoding, streamIn, clientOut
                )
            }
            AttemptResult.success()
        } catch (e: Exception) {
            if (clientOut.isCommitted()) {
                AttemptResult.committedError()
            } else {
                AttemptResult.retryable(AiProfileHealth.classifyNetworkFailure(e, cooldownMs), 502, "")
            }
        } finally {
            conn?.disconnect()
        }
    }

    private fun attemptAnthropicChatViaOpenAi(
        cand: AiProfileStore.ProfileSpec,
        actualModelId: String,
        openAiReq: JSONObject,
        cooldownMs: Long,
        clientOut: CloudCodeHybridProxy.CommitTrackingOutputStream
    ): AttemptResult {
        var conn: HttpURLConnection? = null
        return try {
            val isStream = openAiReq.optBoolean("stream", false)
            val anthropicReq = convertOpenAiToAnthropicRequest(openAiReq, actualModelId, cand.rawJson)
            var outputCapRetriesUsed = 0
            val maxAttempts = 1 + 2

            val baseUrl = if (cand.baseUrl.isEmpty()) "https://api.anthropic.com/v1" else cand.baseUrl
            val targetEndpoint = resolveAnthropicMessagesUrl(baseUrl)

            var status = 0
            for (attemptIdx in 0 until maxAttempts) {
                val outBytes = anthropicReq.toString().toByteArray(StandardCharsets.UTF_8)
                val c = (URL(targetEndpoint).openConnection() as HttpURLConnection).apply {
                    CloudCodeHybridProxy.applyKeepAliveSslFactory(this)
                    requestMethod = "POST"
                    doOutput = true
                    connectTimeout = CloudCodeHybridProxy.CONNECT_TIMEOUT_MS
                    readTimeout = if (isStream) {
                        CloudCodeHybridProxy.STREAM_READ_TIMEOUT_MS
                    } else {
                        CloudCodeHybridProxy.GENERATE_READ_TIMEOUT_MS
                    }
                    setRequestProperty("Content-Type", "application/json; charset=utf-8")
                    setRequestProperty("User-Agent", "Paragrav-Android/2.0")
                    setRequestProperty("anthropic-version", "2023-06-01")
                    setRequestProperty("Accept", if (isStream) "text/event-stream" else "application/json")
                    if (isOpenCodeHostUrl(targetEndpoint)) {
                        applyOpenCodeCompatHeaders(this, cand.apiKey)
                    }
                    if (cand.apiKey.isNotEmpty()) {
                        setRequestProperty("x-api-key", cand.apiKey)
                        if (!targetEndpoint.contains("api.anthropic.com")) {
                            setRequestProperty("Authorization", "Bearer ${cand.apiKey}")
                        }
                    }
                }
                conn = c
                cand.rawJson?.optJSONObject("customHeaders")?.let { applyCustomHeaders(c, it) }

                c.outputStream.use { os ->
                    os.write(outBytes)
                    os.flush()
                }

                status = c.responseCode
                if (status !in 200..299) {
                    val errBody = readStreamToString(c.errorStream)
                    if (outputCapRetriesUsed < 2) {
                        var curCap = OutputLimitGuard.currentMaxOutputTokens("anthropic", anthropicReq)
                        if (curCap <= 0) curCap = OutputLimitGuard.DEFAULT_CLOUD_MAX_OUTPUT_TOKENS
                        val newCap = OutputLimitGuard.parseMaxOutputTokensLimitError(status, errBody, curCap)
                        if (newCap > 0) {
                            outputCapRetriesUsed++
                            OutputLimitGuard.recordCap(cand.id, actualModelId, newCap)
                            if (OutputLimitGuard.applyMaxTokensToPayload("anthropic", anthropicReq, newCap)) {
                                c.disconnect()
                                conn = null
                                continue
                            }
                        }
                    }
                    val retryAfter = c.getHeaderField("Retry-After")
                    val decision = AiProfileHealth.classifyHttpFailure(status, errBody, retryAfter, cooldownMs)
                    if (decision.shouldFailover) {
                        return AttemptResult.retryable(decision, status, errBody)
                    }
                    val inner = JSONObject().apply {
                        put("message", "Anthropic endpoint error ($status): ${formatHttpErrorPreview(errBody)}")
                        put("type", "gateway_error")
                    }
                    val errJson = JSONObject().put("error", inner)
                    return AttemptResult.terminal(status, "application/json; charset=utf-8", errJson.toString())
                }
                break
            }

            val activeConn = conn!!
            val contentType = activeConn.contentType
            val upstreamIsSse = contentType != null && contentType.lowercase(Locale.US).contains("text/event-stream")

            if (isStream && upstreamIsSse) {
                streamAnthropicSseToOpenAi(activeConn.inputStream, actualModelId, clientOut)
            } else if (isStream) {
                val jsonBody = readStreamToString(activeConn.inputStream)
                writeAnthropicJsonAsOpenAiSse(jsonBody, actualModelId, clientOut)
            } else {
                val jsonBody = readStreamToString(activeConn.inputStream)
                val openAiResp = convertAnthropicToOpenAiResponse(JSONObject(jsonBody), actualModelId)
                val respBytes = openAiResp.toString().toByteArray(StandardCharsets.UTF_8)
                val header = "HTTP/1.1 200 OK\r\n" +
                    "Content-Type: application/json; charset=utf-8\r\n" +
                    "Content-Length: ${respBytes.size}\r\n" +
                    "Cache-Control: no-cache\r\n" +
                    "Connection: close\r\n\r\n"
                clientOut.write(header.toByteArray(StandardCharsets.UTF_8))
                clientOut.write(respBytes)
                clientOut.flush()
            }
            AttemptResult.success()
        } catch (e: Exception) {
            logWarnSafe("attemptAnthropicChatViaOpenAi error (${cand.providerId}): ${e.message}")
            if (clientOut.isCommitted()) {
                AttemptResult.committedError()
            } else {
                AttemptResult.retryable(AiProfileHealth.classifyNetworkFailure(e, cooldownMs), 502, "")
            }
        } finally {
            conn?.disconnect()
        }
    }

    private fun buildCommandCodeRequestFromOpenAi(
        openAiReq: JSONObject,
        actualModelId: String
    ): JSONObject {
        val wireMessages = JSONArray()
        var systemText = ""
        val messages = openAiReq.optJSONArray("messages")
        val callIdToName = HashMap<String, String>()
        var callSeq = 0

        if (messages != null) {
            for (i in 0 until messages.length()) {
                val m = messages.optJSONObject(i) ?: continue
                if ("assistant" == m.optString("role", "").trim().lowercase(Locale.US)) {
                    val tcs = m.optJSONArray("tool_calls") ?: continue
                    for (j in 0 until tcs.length()) {
                        val tc = tcs.optJSONObject(j) ?: continue
                        val id = tc.optString("id", "").trim()
                        val fnName = tc.optJSONObject("function")?.optString("name", "")?.trim().orEmpty()
                        if (id.isNotEmpty() && fnName.isNotEmpty()) callIdToName[id] = fnName
                    }
                }
            }
            for (i in 0 until messages.length()) {
                val m = messages.optJSONObject(i) ?: continue
                val role = m.optString("role", "user").trim().lowercase(Locale.US)
                if (role == "system") {
                    val sysText = extractOpenAiContentText(m.opt("content"))
                    if (sysText.isNotEmpty()) {
                        if (systemText.isNotEmpty()) systemText += "\n"
                        systemText += sysText
                    }
                    continue
                }
                if (role == "tool") {
                    val callId = m.optString("tool_call_id", "").trim()
                    val toolName = m.optString("name", "").trim()
                        .ifEmpty { callIdToName[callId].orEmpty() }
                        .ifEmpty { "tool" }
                    val outText = extractOpenAiContentText(m.opt("content"))
                    val toolPart = JSONObject()
                        .put("type", "tool-result")
                        .put("toolCallId", callId.ifEmpty { "call_${++callSeq}" })
                        .put("toolName", toolName)
                        .put("output", JSONObject().put("type", "text").put("value", outText))
                    wireMessages.put(
                        JSONObject().put("role", "tool").put("content", JSONArray().put(toolPart))
                    )
                    continue
                }
                val outParts = JSONArray()
                val rawContent = m.opt("content")
                if (rawContent is JSONArray) {
                    for (j in 0 until rawContent.length()) {
                        val part = rawContent.optJSONObject(j) ?: continue
                        val pType = part.optString("type", "")
                        if ("text" == pType || "input_text" == pType) {
                            val txt = part.optString("text", "")
                            if (txt.isNotEmpty()) {
                                outParts.put(JSONObject().put("type", "text").put("text", txt))
                            }
                        } else if ("image_url" == pType) {
                            val imgUrl = if (part.opt("image_url") is JSONObject) {
                                part.optJSONObject("image_url")?.optString("url", "").orEmpty()
                            } else {
                                part.optString("image_url", "")
                            }
                            val dataIdx = imgUrl.indexOf("data:")
                            val semiIdx = imgUrl.indexOf(";base64,")
                            if (dataIdx == 0 && semiIdx > 5) {
                                val mime = imgUrl.substring(5, semiIdx)
                                val b64 = imgUrl.substring(semiIdx + 8)
                                outParts.put(
                                    JSONObject()
                                        .put("type", "image")
                                        .put("image", "data:$mime;base64,$b64")
                                        .put("mimeType", mime)
                                )
                            }
                        }
                    }
                } else {
                    val txt = extractOpenAiContentText(rawContent)
                    if (txt.isNotEmpty()) {
                        outParts.put(JSONObject().put("type", "text").put("text", txt))
                    }
                }
                if (role == "assistant") {
                    val toolCalls = m.optJSONArray("tool_calls")
                    if (toolCalls != null) {
                        for (j in 0 until toolCalls.length()) {
                            val tc = toolCalls.optJSONObject(j) ?: continue
                            val fn = tc.optJSONObject("function") ?: continue
                            val fnName = fn.optString("name", "").trim()
                            if (fnName.isEmpty()) continue
                            val callId = tc.optString("id", "").trim().ifEmpty { "call_${++callSeq}" }
                            val rawArgs = fn.opt("arguments")
                            val inputObj = when (rawArgs) {
                                is JSONObject -> rawArgs
                                is String -> try { JSONObject(rawArgs) } catch (_: Exception) { JSONObject() }
                                else -> JSONObject()
                            }
                            outParts.put(
                                JSONObject()
                                    .put("type", "tool-call")
                                    .put("toolCallId", callId)
                                    .put("toolName", fnName)
                                    .put("input", inputObj)
                            )
                        }
                    }
                }
                if (outParts.length() > 0) {
                    wireMessages.put(
                        JSONObject().put("role", if (role == "assistant") "assistant" else "user").put("content", outParts)
                    )
                }
            }
        }

        val wireTools = JSONArray()
        val tools = openAiReq.optJSONArray("tools")
        if (tools != null) {
            for (i in 0 until tools.length()) {
                val toolObj = tools.optJSONObject(i) ?: continue
                val fn = toolObj.optJSONObject("function") ?: toolObj
                val name = fn.optString("name", "").trim()
                if (name.isEmpty()) continue
                val schema = fn.optJSONObject("parameters")
                    ?: JSONObject().put("type", "object").put("properties", JSONObject())
                wireTools.put(
                    JSONObject()
                        .put("name", name)
                        .put("description", fn.optString("description", ""))
                        .put("input_schema", schema)
                )
            }
        }

        val maxTokens = openAiReq.optInt("max_tokens", 0).let { mt ->
            if (mt > 0) mt else openAiReq.optInt("max_completion_tokens", 64000).let { if (it > 0) it else 64000 }
        }
        val params = JSONObject()
            .put("model", actualModelId)
            .put("messages", wireMessages)
            .put("tools", wireTools)
            .put("system", systemText)
            .put("max_tokens", maxTokens)
            .put("stream", true)
        if (openAiReq.has("temperature")) {
            params.put("temperature", openAiReq.optDouble("temperature"))
        }
        if (openAiReq.has("reasoning_effort")) {
            val eff = openAiReq.optString("reasoning_effort", "").trim().lowercase(Locale.US)
            if (eff.isNotEmpty()) params.put("reasoning_effort", if (eff == "none") "off" else eff)
        }
        val dateStr = java.text.SimpleDateFormat("yyyy-MM-dd", Locale.US).apply {
            timeZone = java.util.TimeZone.getTimeZone("UTC")
        }.format(java.util.Date())
        val config = JSONObject()
            .put("workingDir", "")
            .put("date", dateStr)
            .put("environment", "android")
            .put("structure", JSONArray())
            .put("isGitRepo", false)
            .put("currentBranch", "")
            .put("mainBranch", "")
            .put("gitStatus", "")
            .put("recentCommits", JSONArray())
        return JSONObject()
            .put("config", config)
            .put("memory", JSONObject.NULL)
            .put("taste", JSONObject.NULL)
            .put("skills", JSONObject.NULL)
            .put("permissionMode", "standard")
            .put("params", params)
    }

    private fun extractOpenAiContentText(raw: Any?): String {
        if (raw == null || raw === JSONObject.NULL) return ""
        if (raw is String) return raw
        if (raw is JSONArray) {
            val sb = StringBuilder()
            for (i in 0 until raw.length()) {
                val part = raw.optJSONObject(i) ?: continue
                val txt = part.optString("text", "")
                if (txt.isNotEmpty()) {
                    if (sb.isNotEmpty()) sb.append('\n')
                    sb.append(txt)
                }
            }
            return sb.toString()
        }
        return raw.toString()
    }

    private fun mapCommandCodeFinishReasonToOpenAi(raw: String): String {
        val r = raw.trim().lowercase(Locale.US)
        return when {
            r.contains("length") || r.contains("max_token") -> "length"
            r.contains("tool") -> "tool_calls"
            r.contains("content_filter") || r.contains("filter") -> "content_filter"
            else -> "stop"
        }
    }

    @JvmStatic
    @Throws(Exception::class)
    internal fun attemptCommandCodeChatViaOpenAi(
        cand: AiProfileStore.ProfileSpec,
        actualModelId: String,
        openAiReq: JSONObject,
        cooldownMs: Long,
        clientOut: CloudCodeHybridProxy.CommitTrackingOutputStream
    ): AttemptResult {
        var conn: HttpURLConnection? = null
        val isStream = openAiReq.optBoolean("stream", false)
        return try {
            val rawBase = if (cand.baseUrl.isEmpty()) "https://api.commandcode.ai" else cand.baseUrl
            val cleanBase = AiProfileStore.trimTrailingSlashes(rawBase)
            val targetEndpoint = if (cleanBase.lowercase(Locale.US).endsWith("/v1/generate")) {
                cleanBase
            } else {
                "$cleanBase/v1/generate"
            }
            val ccReq = buildCommandCodeRequestFromOpenAi(openAiReq, actualModelId)
            var outputCapRetriesUsed = 0
            val maxAttempts = 1 + 2
            var status = 0
            for (attemptIdx in 0 until maxAttempts) {
                val outBytes = ccReq.toString().toByteArray(StandardCharsets.UTF_8)
                val c = (URL(targetEndpoint).openConnection() as HttpURLConnection).apply {
                    CloudCodeHybridProxy.applyKeepAliveSslFactory(this)
                    requestMethod = "POST"
                    doOutput = true
                    connectTimeout = CloudCodeHybridProxy.CONNECT_TIMEOUT_MS
                    readTimeout = if (isStream) {
                        CloudCodeHybridProxy.STREAM_READ_TIMEOUT_MS
                    } else {
                        CloudCodeHybridProxy.GENERATE_READ_TIMEOUT_MS
                    }
                    setRequestProperty("Content-Type", "application/json; charset=utf-8")
                    setRequestProperty("User-Agent", "cli")
                    setRequestProperty("x-command-code-version", "1.99.0")
                    setRequestProperty("x-cli-environment", "production")
                    setRequestProperty("x-cli-surface", "desktop")
                    setRequestProperty("x-cli-surface-version", "0.2.8")
                    setRequestProperty("Accept", if (isStream) "application/x-ndjson, text/event-stream" else "application/json, application/x-ndjson")
                    if (cand.apiKey.isNotEmpty()) {
                        setRequestProperty("Authorization", "Bearer ${cand.apiKey}")
                    }
                }
                conn = c
                cand.rawJson?.optJSONObject("customHeaders")?.let { applyCustomHeaders(c, it) }

                c.outputStream.use { os ->
                    os.write(outBytes)
                    os.flush()
                }

                status = c.responseCode
                if (status !in 200..299) {
                    val errBody = readStreamToString(c.errorStream)
                    if (outputCapRetriesUsed < 2) {
                        var curCap = OutputLimitGuard.currentMaxOutputTokens("commandcode", ccReq)
                        if (curCap <= 0) curCap = OutputLimitGuard.DEFAULT_COMMAND_CODE_OUTPUT_TOKENS
                        val newCap = OutputLimitGuard.parseMaxOutputTokensLimitError(status, errBody, curCap)
                        if (newCap > 0) {
                            outputCapRetriesUsed++
                            OutputLimitGuard.recordCap(cand.id, actualModelId, newCap)
                            if (OutputLimitGuard.applyMaxTokensToPayload("commandcode", ccReq, newCap)) {
                                c.disconnect()
                                conn = null
                                continue
                            }
                        }
                    }
                    val retryAfter = c.getHeaderField("Retry-After")
                    val decision = AiProfileHealth.classifyHttpFailure(status, errBody, retryAfter, cooldownMs)
                    if (decision.shouldFailover) {
                        return AttemptResult.retryable(decision, status, errBody)
                    }
                    val inner = JSONObject().apply {
                        put("message", "CommandCode endpoint error ($status): ${formatHttpErrorPreview(errBody)}")
                        put("type", "gateway_error")
                    }
                    val errJson = JSONObject().put("error", inner)
                    return AttemptResult.terminal(status, "application/json; charset=utf-8", errJson.toString())
                }
                break
            }

            val activeConn = conn!!
            if (isStream) {
                clientOut.write(SSE_HEADERS_BYTES)
                clientOut.flush()
                val msgId = "chatcmpl-${System.currentTimeMillis()}"
                val created = System.currentTimeMillis() / 1000L
                var sentRole = false
                var toolIndex = -1
                var inputTokens = 0
                var outputTokens = 0
                var cachedTokens = 0
                var finishSeen = false
                var lastFinishReason = "stop"
                var emittedOutput = false

                try {
                    BufferedReader(InputStreamReader(activeConn.inputStream, StandardCharsets.UTF_8), SSE_READER_BUF_CHARS).use { reader ->
                        while (true) {
                            val line = reader.readLine() ?: break
                            val trimmed = line.trim()
                            if (trimmed.isEmpty()) continue
                            val jsonCandidate = if (trimmed.startsWith("data:")) trimmed.substring(5).trim() else trimmed
                            if (jsonCandidate.isEmpty() || "[DONE]" == jsonCandidate) continue
                            val ev = try { JSONObject(jsonCandidate) } catch (_: Exception) { continue }
                            when (ev.optString("type", "")) {
                                "text-delta" -> {
                                    val txt = ev.optString("text", "")
                                    if (txt.isNotEmpty()) {
                                        val delta = JSONObject()
                                        if (!sentRole) { sentRole = true; delta.put("role", "assistant") }
                                        delta.put("content", txt)
                                        writeOpenAiSseChunk(clientOut, msgId, created, actualModelId, delta, null, null)
                                        emittedOutput = true
                                    }
                                }
                                "reasoning-delta" -> {
                                    val txt = ev.optString("text", "")
                                    if (txt.isNotEmpty()) {
                                        val delta = JSONObject()
                                        if (!sentRole) { sentRole = true; delta.put("role", "assistant") }
                                        delta.put("reasoning_content", txt)
                                        writeOpenAiSseChunk(clientOut, msgId, created, actualModelId, delta, null, null)
                                        emittedOutput = true
                                    }
                                }
                                "tool-call" -> {
                                    val toolName = ev.optString("toolName", "").trim()
                                    if (toolName.isNotEmpty()) {
                                        toolIndex++
                                        val callId = ev.optString("toolCallId", "").trim().ifEmpty { "call_$toolIndex" }
                                        val rawArgs = ev.opt("input") ?: ev.opt("args")
                                        val argsStr = when (rawArgs) {
                                            is String -> rawArgs
                                            null, JSONObject.NULL -> "{}"
                                            else -> rawArgs.toString()
                                        }
                                        val tc = JSONObject()
                                            .put("index", toolIndex)
                                            .put("id", callId)
                                            .put("type", "function")
                                            .put("function", JSONObject().put("name", toolName).put("arguments", argsStr))
                                        val delta = JSONObject()
                                        if (!sentRole) { sentRole = true; delta.put("role", "assistant") }
                                        delta.put("tool_calls", JSONArray().put(tc))
                                        writeOpenAiSseChunk(clientOut, msgId, created, actualModelId, delta, null, null)
                                        emittedOutput = true
                                        lastFinishReason = "tool_calls"
                                    }
                                }
                                "finish" -> {
                                    finishSeen = true
                                    val rawReason = ev.optString("rawFinishReason", "").ifBlank { ev.optString("finishReason", "") }
                                    lastFinishReason = mapCommandCodeFinishReasonToOpenAi(rawReason)
                                    if (lastFinishReason == "stop" && toolIndex >= 0) lastFinishReason = "tool_calls"
                                    val total = ev.optJSONObject("totalUsage")
                                    if (total != null) {
                                        val inTok = total.optInt("inputTokens", 0)
                                        val outTok = total.optInt("outputTokens", 0)
                                        if (inTok > 0) inputTokens = inTok
                                        if (outTok > 0) outputTokens = outTok
                                        val caTok = GeminiWireTranslator.extractCachedTokensFromUsage(total)
                                        if (caTok > 0) cachedTokens = caTok
                                    }
                                }
                                "error" -> {
                                    val errObj = ev.optJSONObject("error")
                                    val msg = errObj?.optString("message", "").orEmpty().ifBlank { ev.optString("error", "CommandCode stream error") }
                                    val delta = JSONObject().put("content", "\n\n[CommandCode Error: $msg]")
                                    writeOpenAiSseChunk(clientOut, msgId, created, actualModelId, delta, "stop", null)
                                    CloudCodeHybridProxy.writeHttpChunk(clientOut, SSE_DONE_BYTES)
                                    CloudCodeHybridProxy.writeHttpChunkTerminator(clientOut)
                                    return AttemptResult.success()
                                }
                                "abort" -> {
                                    finishSeen = true
                                    lastFinishReason = "stop"
                                }
                            }
                        }
                    }
                } catch (_: Exception) {
                    if (!emittedOutput) throw Exception("CommandCode stream failed before emitting output")
                }
                val usageObj = if (inputTokens > 0 || outputTokens > 0) {
                    JSONObject().put("prompt_tokens", inputTokens)
                        .put("completion_tokens", outputTokens)
                        .put("total_tokens", inputTokens + outputTokens)
                        .apply {
                            if (cachedTokens > 0) {
                                put("prompt_tokens_details", JSONObject().put("cached_tokens", cachedTokens))
                            }
                        }
                } else null
                writeOpenAiSseChunk(clientOut, msgId, created, actualModelId, JSONObject(), if (finishSeen || emittedOutput) lastFinishReason else "stop", usageObj)
                CloudCodeHybridProxy.writeHttpChunk(clientOut, SSE_DONE_BYTES)
                CloudCodeHybridProxy.writeHttpChunkTerminator(clientOut)
            } else {
                val bodyText = readStreamToString(activeConn.inputStream)
                val textBuf = StringBuilder()
                val reasoningBuf = StringBuilder()
                val toolCalls = JSONArray()
                var toolIdx = 0
                var finishReason = "stop"
                var inputTokens = 0
                var outputTokens = 0
                var cachedTokens = 0
                if (bodyText.isNotBlank()) {
                    // Try single JSON object first; otherwise parse NDJSON lines.
                    val trimmedBody = bodyText.trim()
                    val lines = if (trimmedBody.startsWith("{") && !trimmedBody.contains("\n{")) {
                        listOf(trimmedBody)
                    } else {
                        trimmedBody.lines().map { it.trim() }.filter { it.isNotEmpty() }
                    }
                    for (ln in lines) {
                        val ev = try { JSONObject(ln) } catch (_: Exception) { continue }
                        when (ev.optString("type", "")) {
                            "text-delta" -> textBuf.append(ev.optString("text", ""))
                            "reasoning-delta" -> reasoningBuf.append(ev.optString("text", ""))
                            "tool-call" -> {
                                val toolName = ev.optString("toolName", "").trim()
                                if (toolName.isNotEmpty()) {
                                    val callId = ev.optString("toolCallId", "").trim().ifEmpty { "call_$toolIdx" }
                                    val rawArgs = ev.opt("input") ?: ev.opt("args")
                                    val argsStr = when (rawArgs) {
                                        is String -> rawArgs
                                        null, JSONObject.NULL -> "{}"
                                        else -> rawArgs.toString()
                                    }
                                    toolCalls.put(
                                        JSONObject()
                                            .put("id", callId)
                                            .put("type", "function")
                                            .put("function", JSONObject().put("name", toolName).put("arguments", argsStr))
                                    )
                                    toolIdx++
                                    finishReason = "tool_calls"
                                }
                            }
                            "finish" -> {
                                val rawReason = ev.optString("rawFinishReason", "").ifBlank { ev.optString("finishReason", "") }
                                finishReason = mapCommandCodeFinishReasonToOpenAi(rawReason)
                                if (finishReason == "stop" && toolCalls.length() > 0) finishReason = "tool_calls"
                                val total = ev.optJSONObject("totalUsage")
                                if (total != null) {
                                    inputTokens = total.optInt("inputTokens", inputTokens)
                                    outputTokens = total.optInt("outputTokens", outputTokens)
                                    val caTok = GeminiWireTranslator.extractCachedTokensFromUsage(total)
                                    if (caTok > 0) cachedTokens = caTok
                                }
                            }
                        }
                    }
                }
                val messageObj = JSONObject().apply {
                    put("role", "assistant")
                    put("content", if (textBuf.isNotEmpty()) textBuf.toString() else "")
                    if (reasoningBuf.isNotEmpty()) put("reasoning_content", reasoningBuf.toString())
                    if (toolCalls.length() > 0) put("tool_calls", toolCalls)
                }
                val oaiResp = JSONObject()
                    .put("id", "chatcmpl-${System.currentTimeMillis()}")
                    .put("object", "chat.completion")
                    .put("created", System.currentTimeMillis() / 1000L)
                    .put("model", actualModelId)
                    .put(
                        "choices",
                        JSONArray().put(
                            JSONObject()
                                .put("index", 0)
                                .put("message", messageObj)
                                .put("finish_reason", finishReason)
                        )
                    )
                if (inputTokens > 0 || outputTokens > 0) {
                    val usageObj = JSONObject()
                        .put("prompt_tokens", inputTokens)
                        .put("completion_tokens", outputTokens)
                        .put("total_tokens", inputTokens + outputTokens)
                    if (cachedTokens > 0) {
                        usageObj.put("prompt_tokens_details", JSONObject().put("cached_tokens", cachedTokens))
                    }
                    oaiResp.put("usage", usageObj)
                }
                val respBytes = oaiResp.toString().toByteArray(StandardCharsets.UTF_8)
                val header = "HTTP/1.1 200 OK\r\n" +
                    "Content-Type: application/json; charset=utf-8\r\n" +
                    "Content-Length: ${respBytes.size}\r\n" +
                    "Cache-Control: no-cache\r\n" +
                    "Connection: close\r\n\r\n"
                clientOut.write(header.toByteArray(StandardCharsets.UTF_8))
                clientOut.write(respBytes)
                clientOut.flush()
            }
            AttemptResult.success()
        } catch (e: Exception) {
            logWarnSafe("attemptCommandCodeChatViaOpenAi error: ${e.message}")
            if (clientOut.isCommitted()) {
                AttemptResult.committedError()
            } else {
                AttemptResult.retryable(AiProfileHealth.classifyNetworkFailure(e, cooldownMs), 502, "")
            }
        } finally {
            conn?.disconnect()
        }
    }

    private fun attemptOpenAiResponsesChat(
        context: Context?,
        cand: AiProfileStore.ProfileSpec,
        actualModelId: String,
        openAiReq: JSONObject,
        cooldownMs: Long,
        clientOut: CloudCodeHybridProxy.CommitTrackingOutputStream
    ): AttemptResult {
        var conn: HttpURLConnection? = null
        val isStream = openAiReq.optBoolean("stream", false)
        return try {
            val targetEndpoint = resolveOpenAiResponsesUrl(cand.baseUrl)
            val respReq = OpenAiResponsesTranslator.openAiChatToResponsesRequest(openAiReq, actualModelId)
            val effectiveApiKey = if ("chatgpt".equals(cand.providerId, ignoreCase = true)) {
                val (freshKey, refreshErr) = com.paragrav.oauth.ChatGptAuthManager.ensureFreshAccessToken(context, cand)
                if (refreshErr != null) {
                    val errBody = JSONObject().put("error", JSONObject().put("message", refreshErr).put("code", 401)).toString()
                    return AttemptResult.terminal(401, "application/json; charset=utf-8", errBody)
                }
                freshKey
            } else {
                cand.apiKey
            }
            var outputCapRetriesUsed = 0
            val maxAttempts = 1 + 2
            var status = 0
            for (attemptIdx in 0 until maxAttempts) {
                val outBytes = respReq.toString().toByteArray(StandardCharsets.UTF_8)
                val c = (URL(targetEndpoint).openConnection() as HttpURLConnection).apply {
                    CloudCodeHybridProxy.applyKeepAliveSslFactory(this)
                    requestMethod = "POST"
                    doOutput = true
                    connectTimeout = CloudCodeHybridProxy.CONNECT_TIMEOUT_MS
                    readTimeout = if (isStream) CloudCodeHybridProxy.STREAM_READ_TIMEOUT_MS else CloudCodeHybridProxy.GENERATE_READ_TIMEOUT_MS
                    setRequestProperty("Content-Type", "application/json; charset=utf-8")
                    setRequestProperty("User-Agent", "Paragrav-Android/2.0")
                    setRequestProperty("Accept", "text/event-stream")
                    if (effectiveApiKey.isNotEmpty()) {
                        setRequestProperty("Authorization", "Bearer $effectiveApiKey")
                    }
                }
                conn = c
                cand.rawJson?.optJSONObject("customHeaders")?.let { applyCustomHeaders(c, it) }
                c.outputStream.use { os -> os.write(outBytes); os.flush() }
                status = c.responseCode
                if (status !in 200..299) {
                    val errBody = readStreamToString(c.errorStream)
                    if (outputCapRetriesUsed < 2) {
                        var curCap = OutputLimitGuard.currentMaxOutputTokens("openai_responses", respReq)
                        if (curCap <= 0) curCap = OutputLimitGuard.DEFAULT_CLOUD_MAX_OUTPUT_TOKENS
                        val newCap = OutputLimitGuard.parseMaxOutputTokensLimitError(status, errBody, curCap)
                        if (newCap > 0) {
                            outputCapRetriesUsed++
                            OutputLimitGuard.recordCap(cand.id, actualModelId, newCap)
                            if (OutputLimitGuard.applyMaxTokensToPayload("openai_responses", respReq, newCap)) {
                                c.disconnect()
                                conn = null
                                continue
                            }
                        }
                    }
                    val retryAfter = c.getHeaderField("Retry-After")
                    val decision = AiProfileHealth.classifyHttpFailure(status, errBody, retryAfter, cooldownMs)
                    if (decision.shouldFailover) return AttemptResult.retryable(decision, status, errBody)
                    return AttemptResult.terminal(status, "application/json; charset=utf-8", errBody)
                }
                break
            }
            val activeConn = conn!!
            val oaiResp = OpenAiResponsesTranslator.collectResponsesSseToOpenAiChat(activeConn.inputStream, actualModelId)
            val msg = oaiResp.optJSONArray("choices")?.optJSONObject(0)?.optJSONObject("message")
            val finishReason = oaiResp.optJSONArray("choices")?.optJSONObject(0)?.optString("finish_reason", "stop") ?: "stop"
            if (isStream) {
                clientOut.write(SSE_HEADERS_BYTES)
                clientOut.flush()
                val msgId = "chatcmpl-${System.currentTimeMillis()}"
                val created = System.currentTimeMillis() / 1000L
                val delta = JSONObject().put("role", "assistant")
                val content = msg?.optString("content", "").orEmpty()
                if (content.isNotEmpty()) delta.put("content", content)
                val reasoning = msg?.optString("reasoning_content", "").orEmpty()
                if (reasoning.isNotEmpty()) delta.put("reasoning_content", reasoning)
                val tcs = msg?.optJSONArray("tool_calls")
                if (tcs != null) {
                    val outTcs = JSONArray()
                    for (i in 0 until tcs.length()) {
                        val tc = tcs.optJSONObject(i) ?: continue
                        outTcs.put(tc.put("index", i))
                    }
                    delta.put("tool_calls", outTcs)
                }
                val chunk = JSONObject()
                    .put("id", msgId)
                    .put("object", "chat.completion.chunk")
                    .put("created", created)
                    .put("model", actualModelId)
                    .put("choices", JSONArray().put(JSONObject().put("index", 0).put("delta", delta).put("finish_reason", finishReason)))
                CloudCodeHybridProxy.writeHttpChunk(clientOut, "data: ${chunk}\n\n".toByteArray(StandardCharsets.UTF_8))
                CloudCodeHybridProxy.writeHttpChunk(clientOut, SSE_DONE_BYTES)
                CloudCodeHybridProxy.writeHttpChunkTerminator(clientOut)
            } else {
                val respBytes = oaiResp.toString().toByteArray(StandardCharsets.UTF_8)
                val header = "HTTP/1.1 200 OK\r\n" +
                    "Content-Type: application/json; charset=utf-8\r\n" +
                    "Content-Length: ${respBytes.size}\r\n" +
                    "Cache-Control: no-cache\r\n" +
                    "Connection: close\r\n\r\n"
                clientOut.write(header.toByteArray(StandardCharsets.UTF_8))
                clientOut.write(respBytes)
                clientOut.flush()
            }
            AttemptResult.success()
        } catch (e: Exception) {
            logWarnSafe("attemptOpenAiResponsesChat error: ${e.message}")
            if (clientOut.isCommitted()) AttemptResult.committedError()
            else AttemptResult.retryable(AiProfileHealth.classifyNetworkFailure(e, cooldownMs), 502, "")
        } finally {
            conn?.disconnect()
        }
    }

    @JvmStatic
    internal fun promoteActiveProfileOnFailover(
        context: Context?,
        from: AiProfileStore.ProfileSpec?,
        to: AiProfileStore.ProfileSpec?,
        reason: String?,
        modelUsed: String?
    ) {
        if (context == null || to == null) return
        try {
            val appContext = context.applicationContext ?: context
            ensureHealthLoaded(appContext)
            val ev = JSONObject()
            synchronized(CONFIG_LOCK) {
                val cfg = getConfig(appContext)
                cfg.put("activeProfileId", to.id)
                if (!cfg.optBoolean("multiProviderMode", false)) {
                    cfg.put("activeProvider", to.providerId)
                }
                AiProfileStore.syncLegacyProvidersFromProfiles(cfg)

                val prefs = appContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                prefs.edit().putString(KEY_CONFIG_JSON, cfg.toString()).commit()
            }

            val nowMs = System.currentTimeMillis()
            AiProfileHealth.getInstance().recordSwitchEvent(
                AiProfileHealth.SwitchEvent(
                    nowMs,
                    from?.id ?: "",
                    from?.name ?: "",
                    to.id,
                    to.name,
                    reason,
                    modelUsed
                )
            )

            ev.put("timestampMs", nowMs)
            ev.put("fromId", from?.id ?: "")
            ev.put("fromName", from?.name ?: "")
            ev.put("toId", to.id)
            ev.put("toName", to.name)
            ev.put("reason", reason ?: "")
            ev.put("modelUsed", modelUsed ?: "")

            val act = MainActivity.activeActivity
            if (act != null) {
                val showToast = (nowMs - lastSwitchToastMs) > 5000L
                if (showToast) {
                    lastSwitchToastMs = nowMs
                }
                val toastText = "Switched API profile: ${to.name}"
                val evJson = ev.toString()
                act.runOnUiThread {
                    try {
                        if (showToast) {
                            Toast.makeText(act, toastText, Toast.LENGTH_SHORT).show()
                        }
                        val wv = act.getWebView()
                        wv?.evaluateJavascript(
                            "window.__onAgAiProfileSwitched && window.__onAgAiProfileSwitched($evJson);",
                            null
                        )
                    } catch (_: Throwable) {
                    }
                }
            }
            logInfoSafe(
                "Auto-failover switched active profile: ${from?.name ?: "?"} -> ${to.name} ($reason)"
            )
        } catch (e: Exception) {
            logWarnSafe("promoteActiveProfileOnFailover error: ${e.message}")
        }
    }

    private fun findSpecById(
        list: List<AiProfileStore.ProfileSpec>?,
        id: String?
    ): AiProfileStore.ProfileSpec? {
        if (list == null || id.isNullOrEmpty()) return null
        for (s in list) {
            if (id == s.id) return s
        }
        return null
    }

    @Throws(Exception::class)
    private fun writeRawHttpResponse(
        out: OutputStream,
        status: Int,
        contentType: String?,
        body: String?
    ) {
        val ct = if (contentType.isNullOrEmpty()) "application/json; charset=utf-8" else contentType
        val bytes = (body ?: "").toByteArray(StandardCharsets.UTF_8)
        val header = "HTTP/1.1 $status ${if (status in 200..299) "OK" else "Error"}\r\n" +
            "Content-Type: $ct\r\n" +
            "Content-Length: ${bytes.size}\r\n" +
            "Connection: close\r\n\r\n"
        out.write(header.toByteArray(StandardCharsets.UTF_8))
        out.write(bytes)
        out.flush()
    }

    private fun applyCustomHeaders(conn: HttpURLConnection?, extraHeaders: JSONObject?) {
        if (conn == null || extraHeaders == null) return
        val hKeys = extraHeaders.keys()
        while (hKeys.hasNext()) {
            val k = hKeys.next()
            val v = extraHeaders.optString(k, "").trim()
            if (k.trim().isNotEmpty() && v.isNotEmpty()) {
                conn.setRequestProperty(k.trim(), v)
            }
        }
    }

    internal const val OPENCODE_CLI_USER_AGENT = "opencode/2.6.7"
    internal const val OPENCODE_CLIENT_NAME = "opencode"

    private val openCodeSessionId: String by lazy {
        val now = System.currentTimeMillis()
        val value = now.inv()
        val timeHex = StringBuilder(12)
        for (i in 0 until 6) {
            val b = ((value ushr (40 - 8 * i)) and 0xff).toInt()
            timeHex.append(String.format(Locale.US, "%02x", b))
        }
        val alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
        val random = java.security.SecureRandom()
        val sb = StringBuilder(40)
        sb.append("ses_").append(timeHex)
        repeat(14) {
            sb.append(alphabet[random.nextInt(alphabet.length)])
        }
        sb.toString()
    }

    @JvmStatic
    internal fun isOpenCodeHostUrl(rawUrl: String?): Boolean {
        val u = rawUrl?.trim().orEmpty()
        if (u.isEmpty()) return false
        return try {
            val host = URL(u).host?.lowercase(Locale.US) ?: return false
            host == "opencode.ai" || host.endsWith(".opencode.ai")
        } catch (_: Exception) {
            false
        }
    }

    @JvmStatic
    internal fun applyOpenCodeCompatHeaders(conn: HttpURLConnection?, apiKey: String?) {
        applyOpenCodeCompatHeadersForSession(conn, apiKey, null)
    }

    @JvmStatic
    internal fun applyOpenCodeCompatHeadersForSession(conn: HttpURLConnection?, apiKey: String?, sessionKey: String?) {
        if (conn == null) return
        val key = apiKey?.trim().orEmpty()
        conn.setRequestProperty("User-Agent", OPENCODE_CLI_USER_AGENT)
        conn.setRequestProperty("x-opencode-client", OPENCODE_CLIENT_NAME)
        val trimmedSession = sessionKey?.trim().orEmpty()
        val sessId = if (trimmedSession.isNotEmpty()) {
            val digest = java.security.MessageDigest.getInstance("SHA-256").digest(trimmedSession.toByteArray(StandardCharsets.UTF_8))
            val hexPart = digest.take(6).joinToString("") { String.format(Locale.US, "%02x", it) }
            val alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
            val sb = StringBuilder(40)
            sb.append("ses_").append(hexPart)
            for (i in 0 until 14) {
                sb.append(alphabet[(digest[6 + i].toInt() and 0xff) % alphabet.length])
            }
            sb.toString()
        } else {
            openCodeSessionId
        }
        conn.setRequestProperty("x-opencode-session", sessId)
        if (key.isNotEmpty()) {
            conn.setRequestProperty("Authorization", "Bearer $key")
        }
    }

    private fun sanitizeAnthropicToolId(rawId: String?): String {
        val trimmed = rawId?.trim() ?: ""
        if (trimmed.isEmpty()) {
            return "toolu_0"
        }
        val sb = StringBuilder(trimmed.length)
        for (i in 0 until trimmed.length) {
            val c = trimmed[i]
            val ok = (c in 'a'..'z') || (c in 'A'..'Z') || (c in '0'..'9') || c == '_' || c == '-'
            sb.append(if (ok) c else '_')
        }
        val cleaned = sb.toString()
        return if (cleaned.isEmpty()) "toolu_0" else cleaned
    }

    // -------------------------------------------------------------------------
    // OpenAI <-> Anthropic Translation (Pure BYOK Gateway)
    // -------------------------------------------------------------------------

    @JvmStatic
    @Throws(Exception::class)
    fun convertOpenAiToAnthropicRequest(
        openAiReq: JSONObject,
        actualModelId: String?,
        prov: JSONObject?
    ): JSONObject {
        val out = JSONObject()
        val model = if (!actualModelId.isNullOrEmpty()) {
            actualModelId
        } else {
            openAiReq.optString("model", "claude-sonnet-4-20250514")
        }
        out.put("model", model)
        out.put("stream", openAiReq.optBoolean("stream", false))

        var maxTokens = openAiReq.optInt("max_completion_tokens", openAiReq.optInt("max_tokens", 0))
        if (maxTokens <= 0 && prov != null) {
            val mArr = prov.optJSONArray("models")
            if (mArr != null) {
                for (i in 0 until mArr.length()) {
                    val m = mArr.optJSONObject(i)
                    if (m != null && model == m.optString("modelId")) {
                        maxTokens = m.optLong("maxOutputTokens", 32768L).toInt()
                        break
                    }
                }
            }
        }
        if (maxTokens <= 0) {
            maxTokens = 32768
        }
        out.put("max_tokens", maxTokens)

        val systemBuilder = StringBuilder()
        val rawMessages = openAiReq.optJSONArray("messages")
        var anthropicMessages = JSONArray()

        if (rawMessages != null) {
            for (i in 0 until rawMessages.length()) {
                val msg = rawMessages.optJSONObject(i) ?: continue
                val role = msg.optString("role", "user")

                if ("system" == role || "developer" == role) {
                    val sysText = extractOpenAiTextContent(msg.opt("content"))
                    if (sysText.isNotEmpty()) {
                        if (systemBuilder.isNotEmpty()) systemBuilder.append("\n\n")
                        systemBuilder.append(sysText)
                    }
                    continue
                }

                if ("tool" == role) {
                    val toolCallId = sanitizeAnthropicToolId(msg.optString("tool_call_id", "call_0"))
                    var toolContent = extractOpenAiTextContent(msg.opt("content"))
                    if (toolContent.isEmpty()) toolContent = "(no output)"
                    val toolResultBlock = JSONObject().apply {
                        put("type", "tool_result")
                        put("tool_use_id", toolCallId)
                        put("content", toolContent)
                    }
                    val blocks = JSONArray().put(toolResultBlock)
                    appendOrMergeAnthropicMessage(anthropicMessages, "user", blocks)
                    continue
                }

                if ("assistant" == role) {
                    val blocks = JSONArray()
                    val thinkingBlocks = msg.optJSONArray("thinking_blocks")
                    if (thinkingBlocks != null && thinkingBlocks.length() > 0) {
                        for (tbIdx in 0 until thinkingBlocks.length()) {
                            val tb = thinkingBlocks.optJSONObject(tbIdx) ?: continue
                            val tbType = tb.optString("type", "")
                            if ("redacted_thinking" == tbType) {
                                val data = tb.optString("data", "").trim()
                                if (data.isNotEmpty()) {
                                    blocks.put(JSONObject().put("type", "redacted_thinking").put("data", data))
                                }
                            } else if ("thinking" == tbType) {
                                val sig = tb.optString("signature", "").trim()
                                if (sig.isNotEmpty()) {
                                    blocks.put(
                                        JSONObject()
                                            .put("type", "thinking")
                                            .put("thinking", tb.optString("thinking", ""))
                                            .put("signature", sig)
                                    )
                                }
                            }
                        }
                    } else {
                        val reasoningSig = msg.optString("reasoning_signature", "").trim()
                        val reasoningTxt = msg.optString("reasoning_content", "")
                        if (reasoningSig.isNotEmpty()) {
                            blocks.put(
                                JSONObject()
                                    .put("type", "thinking")
                                    .put("thinking", reasoningTxt)
                                    .put("signature", reasoningSig)
                            )
                        }
                    }
                    val text = extractOpenAiTextContent(msg.opt("content"))
                    if (text.isNotEmpty()) {
                        blocks.put(JSONObject().put("type", "text").put("text", text))
                    }
                    val toolCalls = msg.optJSONArray("tool_calls")
                    if (toolCalls != null) {
                        for (t in 0 until toolCalls.length()) {
                            val tc = toolCalls.optJSONObject(t) ?: continue
                            val fn = tc.optJSONObject("function") ?: continue
                            val fnName = fn.optString("name", "").trim()
                            if (fnName.isEmpty()) continue
                            val tcId = sanitizeAnthropicToolId(tc.optString("id", "toolu_${i}_$t"))
                            val rawArgs = fn.optString("arguments", "{}")
                            val inputObj = try {
                                JSONObject(rawArgs)
                            } catch (_: Exception) {
                                JSONObject()
                            }
                            blocks.put(
                                JSONObject().apply {
                                    put("type", "tool_use")
                                    put("id", tcId)
                                    put("name", fnName)
                                    put("input", inputObj)
                                }
                            )
                        }
                    }
                    if (blocks.length() > 0) {
                        appendOrMergeAnthropicMessage(anthropicMessages, "assistant", blocks)
                    }
                    continue
                }

                val userBlocks = convertOpenAiUserContentToAnthropicBlocks(msg.opt("content"))
                if (userBlocks.length() > 0) {
                    appendOrMergeAnthropicMessage(anthropicMessages, "user", userBlocks)
                }
            }
        }

        // Anthropic requires at least one message and the first message must have role="user"
        if (anthropicMessages.length() == 0) {
            val blocks = JSONArray().put(JSONObject().put("type", "text").put("text", "Hello"))
            anthropicMessages.put(JSONObject().put("role", "user").put("content", blocks))
        } else if ("user" != anthropicMessages.optJSONObject(0)?.optString("role")) {
            val shifted = JSONArray()
            val blocks = JSONArray().put(JSONObject().put("type", "text").put("text", "Continue."))
            shifted.put(JSONObject().put("role", "user").put("content", blocks))
            for (i in 0 until anthropicMessages.length()) {
                shifted.put(anthropicMessages.get(i))
            }
            anthropicMessages = shifted
        }

        val lowModelId = model.lowercase(Locale.US)
        val cacheEnabled = !(prov?.optBoolean("disablePromptCaching", false) ?: false) &&
            !lowModelId.contains("claude-2") && !lowModelId.contains("claude-instant")

        if (systemBuilder.isNotEmpty()) {
            if (cacheEnabled) {
                out.put(
                    "system",
                    JSONArray().put(
                        JSONObject()
                            .put("type", "text")
                            .put("text", systemBuilder.toString())
                            .put("cache_control", JSONObject().put("type", "ephemeral"))
                    )
                )
            } else {
                out.put("system", systemBuilder.toString())
            }
        }
        if (cacheEnabled && anthropicMessages.length() > 0) {
            var marked = 0
            for (mi in anthropicMessages.length() - 1 downTo 0) {
                val mObj = anthropicMessages.optJSONObject(mi) ?: continue
                val cArr = mObj.optJSONArray("content") ?: continue
                var applied = false
                for (bi in cArr.length() - 1 downTo 0) {
                    val bObj = cArr.optJSONObject(bi) ?: continue
                    val bt = bObj.optString("type", "")
                    if (bt == "text" || bt == "tool_use" || bt == "tool_result" || bt == "image" || bt == "document") {
                        bObj.put("cache_control", JSONObject().put("type", "ephemeral"))
                        applied = true
                        break
                    }
                }
                if (applied) {
                    marked++
                    if (marked >= 2) break
                }
            }
        }
        out.put("messages", anthropicMessages)

        // Convert OpenAI tools -> Anthropic tools
        val openAiTools = openAiReq.optJSONArray("tools")
        if (openAiTools != null && openAiTools.length() > 0) {
            val anthropicTools = JSONArray()
            for (i in 0 until openAiTools.length()) {
                val t = openAiTools.optJSONObject(i) ?: continue
                val fn = t.optJSONObject("function") ?: continue
                val name = fn.optString("name", "").trim()
                if (name.isEmpty()) continue

                val at = JSONObject().put("name", name)
                val desc = fn.optString("description", "")
                if (desc.isNotEmpty()) {
                    at.put("description", desc)
                }
                val params = fn.optJSONObject("parameters")
                if (params != null) {
                    val schema = JSONObject(params.toString())
                    if (!schema.has("type")) {
                        schema.put("type", "object")
                    }
                    at.put("input_schema", schema)
                } else {
                    at.put(
                        "input_schema",
                        JSONObject().put("type", "object").put("properties", JSONObject())
                    )
                }
                anthropicTools.put(at)
            }
            if (anthropicTools.length() > 0) {
                if (cacheEnabled) {
                    anthropicTools.optJSONObject(anthropicTools.length() - 1)
                        ?.put("cache_control", JSONObject().put("type", "ephemeral"))
                }
                out.put("tools", anthropicTools)

                val tcObj = openAiReq.opt("tool_choice")
                if (tcObj is String) {
                    when {
                        "auto".equals(tcObj, ignoreCase = true) ->
                            out.put("tool_choice", JSONObject().put("type", "auto"))
                        "required".equals(tcObj, ignoreCase = true) ->
                            out.put("tool_choice", JSONObject().put("type", "any"))
                        "none".equals(tcObj, ignoreCase = true) ->
                            out.put("tool_choice", JSONObject().put("type", "none"))
                    }
                } else if (tcObj is JSONObject) {
                    val fn = tcObj.optJSONObject("function")
                    val fnName = fn?.optString("name", "") ?: ""
                    if (fnName.isNotEmpty()) {
                        out.put("tool_choice", JSONObject().put("type", "tool").put("name", fnName))
                    }
                }
            }
        }

        var wroteTemperature = false
        if (openAiReq.has("temperature") && !openAiReq.isNull("temperature")) {
            val t = openAiReq.optDouble("temperature", Double.NaN)
            if (t.isFinite()) {
                out.put("temperature", t)
                wroteTemperature = true
            }
        }
        // Anthropic rejects requests specifying both temperature and top_p.
        if (!wroteTemperature && openAiReq.has("top_p") && !openAiReq.isNull("top_p")) {
            val p = openAiReq.optDouble("top_p", Double.NaN)
            if (p.isFinite()) {
                out.put("top_p", p)
            }
        }

        val normEffort = AiProfileStore.normalizeEffortValue(
            openAiReq.optString("reasoning_effort", "").ifEmpty {
                openAiReq.optJSONObject("reasoning")?.optString("effort", "").orEmpty()
            }
        )
        if (normEffort.isNotEmpty() && "none" != normEffort) {
            applyEffortToAnthropicRequest(out, normEffort, model, prov)
        }
        // Anthropic rejects thinking combined with forced tool_choice (any/tool).
        if (out.has("thinking")) {
            val tc = out.optJSONObject("tool_choice")
            val tcType = tc?.optString("type", "") ?: ""
            if (tcType == "any" || tcType == "tool") {
                out.put("tool_choice", JSONObject().put("type", "auto"))
            }
        }

        return out
    }

    @JvmStatic
    internal fun applyEffortToOpenAiRequest(
        req: JSONObject,
        effectiveEffort: String,
        providerId: String?,
        wireProtocol: String?
    ) {
        val eff = AiProfileStore.normalizeEffortValue(effectiveEffort)
        if (eff.isEmpty()) return
        if ("openrouter".equals(providerId, ignoreCase = true) &&
            "anthropic" != wireProtocol && "commandcode" != wireProtocol
        ) {
            req.remove("reasoning_effort")
            req.put("reasoning", JSONObject().put("effort", eff))
        } else {
            req.remove("reasoning")
            req.put("reasoning_effort", eff)
        }
    }

    @JvmStatic
    internal fun applyEffortToAnthropicRequest(
        req: JSONObject,
        effectiveEffort: String,
        modelId: String = "",
        profileJson: JSONObject? = null
    ) {
        val eff = AiProfileStore.normalizeEffortValue(effectiveEffort)
        if (eff.isEmpty()) return
        if ("none" == eff) {
            req.remove("thinking")
            req.remove("output_config")
            return
        }
        if (GeminiWireTranslator.isAnthropicAdaptiveThinkingModel(modelId)) {
            val mapped = GeminiWireTranslator.mapEffortToAnthropicOutputEffort(eff, modelId)
            if (mapped.isNotEmpty()) {
                req.put("thinking", JSONObject().put("type", "adaptive"))
                req.put("output_config", JSONObject().put("effort", mapped))
                req.remove("temperature")
                req.remove("top_p")
            }
            return
        }
        var maxTokens = req.optInt("max_tokens", 32768)
        if (maxTokens <= 0) maxTokens = 32768
        val desiredBudget = GeminiWireTranslator.mapEffortToAnthropicBudget(eff, 0)
        if (desiredBudget <= 0) return
        var modelMaxOutput = 0
        if (profileJson != null && modelId.isNotEmpty()) {
            val mArr = profileJson.optJSONArray("models")
            if (mArr != null) {
                for (i in 0 until mArr.length()) {
                    val m = mArr.optJSONObject(i)
                    if (m != null && modelId == m.optString("modelId")) {
                        modelMaxOutput = m.optLong("maxOutputTokens", 32768L).toInt()
                        break
                    }
                }
            }
        }
        val ceiling = if (modelMaxOutput > 0) modelMaxOutput else 64000
        val headroom = if (desiredBudget >= 16384 && ceiling >= desiredBudget + 8192) 8192 else 4096
        if (maxTokens < desiredBudget + headroom) {
            maxTokens = minOf(ceiling, desiredBudget + headroom)
        }
        var budget = desiredBudget
        if (maxTokens - budget < 4096) {
            val maxHeadroom = if (maxTokens / 2 in 1..4096) maxTokens / 2 else 4096
            budget = maxOf(1024, maxTokens - maxHeadroom)
        }
        if (budget > 0) {
            if (maxTokens <= budget) {
                maxTokens = budget + 4096
            }
            req.put("max_tokens", maxTokens)
            req.put(
                "thinking",
                JSONObject().put("type", "enabled").put("budget_tokens", budget)
            )
            req.remove("temperature")
            req.remove("top_p")
        }
    }

    @JvmStatic
    @JvmOverloads
    internal fun applyEffortToGenAiRequestBody(
        requestBody: String?,
        effectiveEffort: String,
        actualModelId: String = ""
    ): String? {
        val eff = AiProfileStore.normalizeEffortValue(effectiveEffort)
        if (eff.isEmpty() || requestBody.isNullOrBlank()) return requestBody
        return try {
            val genReq = JSONObject(requestBody)
            val cfgKey = if (genReq.has("generation_config") && !genReq.has("generationConfig")) {
                "generation_config"
            } else {
                "generationConfig"
            }
            var genCfg = genReq.optJSONObject(cfgKey)
            if (genCfg == null) {
                genCfg = JSONObject()
                genReq.put(cfgKey, genCfg)
            }
            var thinkCfg = genCfg.optJSONObject("thinkingConfig")
            if (thinkCfg == null) {
                thinkCfg = JSONObject()
                genCfg.put("thinkingConfig", thinkCfg)
            }
            val lowModel = actualModelId.lowercase(Locale.US).substringAfterLast('/')
            if (lowModel.startsWith("gemini-3")) {
                val level = when (eff) {
                    "minimal", "low" -> "LOW"
                    "medium" -> "MEDIUM"
                    "high", "xhigh", "max" -> "HIGH"
                    else -> "LOW"
                }
                thinkCfg.put("thinkingLevel", level)
                thinkCfg.remove("thinkingBudget")
            } else if (lowModel.contains("gemini-2.5-pro") && "none" == eff) {
                // Gemini 2.5 Pro rejects thinkingBudget=0 (HTTP 400); use minimum valid budget.
                thinkCfg.put("thinkingBudget", 128)
                thinkCfg.remove("thinkingLevel")
            } else if ("none" == eff) {
                thinkCfg.put("thinkingBudget", 0)
            } else {
                val budget = GeminiWireTranslator.mapEffortToAnthropicBudget(eff, 65536)
                if (budget > 0) {
                    thinkCfg.put("thinkingBudget", budget)
                }
            }
            genReq.toString()
        } catch (_: Exception) {
            requestBody
        }
    }

    @Throws(Exception::class)
    private fun appendOrMergeAnthropicMessage(messages: JSONArray, role: String, newBlocks: JSONArray?) {
        if (newBlocks == null || newBlocks.length() == 0) return
        if (messages.length() > 0) {
            val last = messages.optJSONObject(messages.length() - 1)
            if (last != null && role == last.optString("role")) {
                val existing = last.optJSONArray("content") ?: JSONArray()
                // Anthropic requires tool_result blocks in a user message to precede text blocks
                if ("user" == role) {
                    val toolResults = JSONArray()
                    val others = JSONArray()
                    for (i in 0 until existing.length()) {
                        val b = existing.optJSONObject(i) ?: continue
                        if ("tool_result" == b.optString("type")) toolResults.put(b) else others.put(b)
                    }
                    for (i in 0 until newBlocks.length()) {
                        val b = newBlocks.optJSONObject(i) ?: continue
                        if ("tool_result" == b.optString("type")) toolResults.put(b) else others.put(b)
                    }
                    val combined = JSONArray()
                    for (i in 0 until toolResults.length()) combined.put(toolResults.get(i))
                    for (i in 0 until others.length()) combined.put(others.get(i))
                    last.put("content", combined)
                } else {
                    for (i in 0 until newBlocks.length()) {
                        existing.put(newBlocks.get(i))
                    }
                    last.put("content", existing)
                }
                return
            }
        }
        messages.put(JSONObject().put("role", role).put("content", newBlocks))
    }

    private fun extractOpenAiTextContent(contentObj: Any?): String {
        if (contentObj == null || contentObj === JSONObject.NULL) return ""
        if (contentObj is String) return contentObj
        if (contentObj is JSONArray) {
            val sb = StringBuilder()
            for (i in 0 until contentObj.length()) {
                val elem = contentObj.opt(i)
                if (elem is String) {
                    sb.append(elem)
                } else if (elem is JSONObject) {
                    val type = elem.optString("type", "text")
                    if ("text" == type || elem.has("text")) {
                        sb.append(elem.optString("text", ""))
                    }
                }
            }
            return sb.toString()
        }
        return contentObj.toString()
    }

    @Throws(Exception::class)
    private fun convertOpenAiUserContentToAnthropicBlocks(contentObj: Any?): JSONArray {
        val blocks = JSONArray()
        if (contentObj == null || contentObj === JSONObject.NULL) {
            blocks.put(JSONObject().put("type", "text").put("text", " "))
            return blocks
        }
        if (contentObj is String) {
            blocks.put(JSONObject().put("type", "text").put("text", if (contentObj.isEmpty()) " " else contentObj))
            return blocks
        }
        if (contentObj is JSONArray) {
            for (i in 0 until contentObj.length()) {
                val part = contentObj.optJSONObject(i) ?: continue
                val type = part.optString("type", "text")
                if ("text" == type) {
                    val text = part.optString("text", "")
                    if (text.isNotEmpty()) {
                        blocks.put(JSONObject().put("type", "text").put("text", text))
                    }
                } else if ("image_url" == type) {
                    val imgUrlObj = part.optJSONObject("image_url")
                    val url = imgUrlObj?.optString("url", "") ?: part.optString("image_url", "")
                    if (url.startsWith("data:")) {
                        val commaIdx = url.indexOf(',')
                        if (commaIdx > 5) {
                            val meta = url.substring(5, commaIdx)
                            val data = url.substring(commaIdx + 1)
                            val semiIdx = meta.indexOf(';')
                            var mediaType = (if (semiIdx >= 0) meta.substring(0, semiIdx) else meta).trim()
                            if (mediaType.isEmpty()) mediaType = "image/png"
                            val src = JSONObject().apply {
                                put("type", "base64")
                                put("media_type", mediaType)
                                put("data", data)
                            }
                            blocks.put(JSONObject().put("type", "image").put("source", src))
                        }
                    } else if (url.startsWith("http://") || url.startsWith("https://")) {
                        val src = JSONObject().put("type", "url").put("url", url)
                        blocks.put(JSONObject().put("type", "image").put("source", src))
                    }
                }
            }
        }
        if (blocks.length() == 0) {
            blocks.put(JSONObject().put("type", "text").put("text", " "))
        }
        return blocks
    }

    @JvmStatic
    @Throws(Exception::class)
    fun convertAnthropicToOpenAiResponse(anthResp: JSONObject, fallbackModel: String?): JSONObject {
        val out = JSONObject()
        out.put("id", anthResp.optString("id", "chatcmpl-${System.currentTimeMillis()}"))
        out.put("object", "chat.completion")
        out.put("created", System.currentTimeMillis() / 1000L)
        out.put("model", anthResp.optString("model", fallbackModel ?: ""))

        val textContent = StringBuilder()
        val reasoningContent = StringBuilder()
        val thinkingBlocks = JSONArray()
        val toolCalls = JSONArray()

        val contentArr = anthResp.optJSONArray("content")
        if (contentArr != null) {
            for (i in 0 until contentArr.length()) {
                val block = contentArr.optJSONObject(i) ?: continue
                when (block.optString("type", "")) {
                    "text" -> textContent.append(block.optString("text", ""))
                    "thinking" -> {
                        val th = block.optString("thinking", "")
                        reasoningContent.append(th)
                        val sig = block.optString("signature", "").trim()
                        if (sig.isNotEmpty()) {
                            thinkingBlocks.put(
                                JSONObject()
                                    .put("type", "thinking")
                                    .put("thinking", th)
                                    .put("signature", sig)
                            )
                        }
                    }
                    "redacted_thinking" -> {
                        val data = block.optString("data", "").trim()
                        if (data.isNotEmpty()) {
                            thinkingBlocks.put(
                                JSONObject().put("type", "redacted_thinking").put("data", data)
                            )
                        }
                    }
                    "tool_use" -> {
                        val input = block.optJSONObject("input")
                        val fn = JSONObject().apply {
                            put("name", block.optString("name", ""))
                            put("arguments", input?.toString() ?: "{}")
                        }
                        toolCalls.put(
                            JSONObject().apply {
                                put("id", block.optString("id", "call_$i"))
                                put("type", "function")
                                put("function", fn)
                            }
                        )
                    }
                }
            }
        }

        val message = JSONObject().apply {
            put("role", "assistant")
            if (textContent.isNotEmpty() || toolCalls.length() == 0) {
                put("content", textContent.toString())
            } else {
                put("content", JSONObject.NULL)
            }
            if (reasoningContent.isNotEmpty()) {
                put("reasoning_content", reasoningContent.toString())
            }
            if (thinkingBlocks.length() > 0) {
                put("thinking_blocks", thinkingBlocks)
            }
            if (toolCalls.length() > 0) {
                put("tool_calls", toolCalls)
            }
        }

        val stopReason = if (anthResp.isNull("stop_reason")) "end_turn" else anthResp.optString("stop_reason", "end_turn")
        val finishReason = when {
            "max_tokens" == stopReason -> "length"
            "tool_use" == stopReason || toolCalls.length() > 0 -> "tool_calls"
            else -> "stop"
        }

        val choice = JSONObject().apply {
            put("index", 0)
            put("message", message)
            put("finish_reason", finishReason)
        }
        out.put("choices", JSONArray().put(choice))

        val usage = anthResp.optJSONObject("usage")
        val baseInTok = usage?.optInt("input_tokens", 0) ?: 0
        val cacheCreateTok = usage?.optInt("cache_creation_input_tokens", 0) ?: 0
        val cacheReadTok = usage?.optInt("cache_read_input_tokens", 0) ?: 0
        val inTok = baseInTok + cacheCreateTok + cacheReadTok
        val outTok = usage?.optInt("output_tokens", 0) ?: 0
        val usageJson = JSONObject().apply {
            put("prompt_tokens", inTok)
            put("completion_tokens", outTok)
            put("total_tokens", inTok + outTok)
            if (cacheReadTok > 0) {
                put("prompt_tokens_details", JSONObject().put("cached_tokens", cacheReadTok))
            }
        }
        out.put("usage", usageJson)

        return out
    }

    @JvmStatic
    @Throws(Exception::class)
    internal fun streamAnthropicSseToOpenAi(
        anthropicStream: InputStream?,
        fallbackModel: String?,
        clientOut: OutputStream
    ) {
        clientOut.write(SSE_HEADERS_BYTES)
        clientOut.flush()

        if (anthropicStream == null) {
            CloudCodeHybridProxy.writeHttpChunk(clientOut, SSE_DONE_BYTES)
            CloudCodeHybridProxy.writeHttpChunkTerminator(clientOut)
            return
        }

        var msgId = "chatcmpl-${System.currentTimeMillis()}"
        var modelName = fallbackModel ?: ""
        val created = System.currentTimeMillis() / 1000L
        var currentToolCallIndex = -1
        val blockToToolIndex = HashMap<Int, Int>()
        val toolIndexSawDelta = HashSet<Int>()
        val toolIndexInitialInput = HashMap<Int, String>()
        var inputTokens = 0
        var cachedTokens = 0
        var outputTokens = 0
        var sentRoleChunk = false
        var sawFinish = false
        var sawMessageStop = false
        var sawTerminalError = false

        BufferedReader(
            InputStreamReader(anthropicStream, StandardCharsets.UTF_8),
            SSE_READER_BUF_CHARS
        ).use { reader ->
            while (true) {
                val line = reader.readLine() ?: break
                val trimmed = line.trim()
                if (!trimmed.startsWith("data:")) continue
                val dataStr = trimmed.substring(5).trim()
                if (dataStr.isEmpty() || "[DONE]" == dataStr) continue
                val ev = try {
                    JSONObject(dataStr)
                } catch (_: Exception) {
                    continue
                }
                when (ev.optString("type", "")) {
                    "message_start" -> {
                        val msg = ev.optJSONObject("message")
                        if (msg != null) {
                            msgId = msg.optString("id", msgId)
                            modelName = msg.optString("model", modelName)
                            val usage = msg.optJSONObject("usage")
                            if (usage != null) {
                                val baseIn = usage.optInt("input_tokens", 0)
                                val cacheCreate = usage.optInt("cache_creation_input_tokens", 0)
                                val cacheRead = usage.optInt("cache_read_input_tokens", 0)
                                inputTokens = baseIn + cacheCreate + cacheRead
                                cachedTokens = cacheRead
                            }
                        }
                        if (!sentRoleChunk) {
                            sentRoleChunk = true
                            val delta = JSONObject().put("role", "assistant").put("content", "")
                            writeOpenAiSseChunk(clientOut, msgId, created, modelName, delta, null, null)
                        }
                    }

                    "content_block_start" -> {
                        val block = ev.optJSONObject("content_block")
                        val evIdx = ev.optInt("index", -1)
                        if (block != null && "tool_use" == block.optString("type")) {
                            currentToolCallIndex++
                            val tcIdx = currentToolCallIndex
                            if (evIdx >= 0) blockToToolIndex[evIdx] = tcIdx
                            val initInput = block.optJSONObject("input")
                            if (initInput != null && initInput.length() > 0) {
                                toolIndexInitialInput[tcIdx] = initInput.toString()
                            }
                            val fn = JSONObject()
                                .put("name", block.optString("name", ""))
                                .put("arguments", "")
                            val tc = JSONObject().apply {
                                put("index", tcIdx)
                                put("id", block.optString("id", "call_$tcIdx"))
                                put("type", "function")
                                put("function", fn)
                            }
                            val delta = JSONObject()
                            if (!sentRoleChunk) {
                                sentRoleChunk = true
                                delta.put("role", "assistant")
                            }
                            delta.put("tool_calls", JSONArray().put(tc))
                            writeOpenAiSseChunk(clientOut, msgId, created, modelName, delta, null, null)
                        } else if (block != null && "redacted_thinking" == block.optString("type")) {
                            val data = block.optString("data", "").trim()
                            if (data.isNotEmpty()) {
                                val delta = JSONObject().put(
                                    "thinking_blocks",
                                    JSONArray().put(JSONObject().put("type", "redacted_thinking").put("data", data))
                                )
                                writeOpenAiSseChunk(clientOut, msgId, created, modelName, delta, null, null)
                            }
                        }
                    }

                    "content_block_delta" -> {
                        val d = ev.optJSONObject("delta") ?: continue
                        val evIdx = ev.optInt("index", -1)
                        when (if (d.isNull("type")) "" else d.optString("type", "")) {
                            "text_delta" -> {
                                val text = if (d.isNull("text")) "" else d.optString("text", "")
                                if (text.isNotEmpty()) {
                                    val delta = JSONObject()
                                    if (!sentRoleChunk) {
                                        sentRoleChunk = true
                                        delta.put("role", "assistant")
                                    }
                                    delta.put("content", text)
                                    writeOpenAiSseChunk(clientOut, msgId, created, modelName, delta, null, null)
                                }
                            }

                            "thinking_delta" -> {
                                val thinking = if (d.isNull("thinking")) "" else d.optString("thinking", "")
                                if (thinking.isNotEmpty()) {
                                    val delta = JSONObject()
                                    if (!sentRoleChunk) {
                                        sentRoleChunk = true
                                        delta.put("role", "assistant")
                                    }
                                    delta.put("reasoning_content", thinking)
                                    writeOpenAiSseChunk(clientOut, msgId, created, modelName, delta, null, null)
                                }
                            }

                            "signature_delta" -> {
                                val sig = if (d.isNull("signature")) "" else d.optString("signature", "")
                                if (sig.isNotEmpty()) {
                                    val delta = JSONObject().put("reasoning_signature", sig)
                                    writeOpenAiSseChunk(clientOut, msgId, created, modelName, delta, null, null)
                                }
                            }

                            "input_json_delta" -> {
                                val partialJson = if (d.isNull("partial_json")) "" else d.optString("partial_json", "")
                                if (partialJson.isNotEmpty()) {
                                    val tcIdx = blockToToolIndex[evIdx] ?: maxOf(0, currentToolCallIndex)
                                    toolIndexSawDelta.add(tcIdx)
                                    val fn = JSONObject().put("arguments", partialJson)
                                    val tc = JSONObject()
                                        .put("index", tcIdx)
                                        .put("function", fn)
                                    val delta = JSONObject().put("tool_calls", JSONArray().put(tc))
                                    writeOpenAiSseChunk(clientOut, msgId, created, modelName, delta, null, null)
                                }
                            }
                        }
                    }

                    "content_block_stop" -> {
                        val evIdx = ev.optInt("index", -1)
                        val tcIdx = blockToToolIndex[evIdx]
                        if (tcIdx != null && !toolIndexSawDelta.contains(tcIdx)) {
                            val initJson = toolIndexInitialInput.remove(tcIdx)
                            if (!initJson.isNullOrEmpty()) {
                                val fn = JSONObject().put("arguments", initJson)
                                val tc = JSONObject().put("index", tcIdx).put("function", fn)
                                writeOpenAiSseChunk(clientOut, msgId, created, modelName, JSONObject().put("tool_calls", JSONArray().put(tc)), null, null)
                            }
                        }
                    }

                    "message_delta" -> {
                        val d = ev.optJSONObject("delta")
                        val u = ev.optJSONObject("usage")
                        if (u != null) {
                            outputTokens = u.optInt("output_tokens", outputTokens)
                        }
                        val stopReason = if (d == null || d.isNull("stop_reason")) {
                            ""
                        } else {
                            d.optString("stop_reason", "").trim()
                        }
                        if (stopReason.isNotEmpty()) {
                            sawFinish = true
                            val finishReason = when {
                                "max_tokens" == stopReason -> "length"
                                "tool_use" == stopReason || currentToolCallIndex >= 0 -> "tool_calls"
                                else -> "stop"
                            }
                            val usageObj = JSONObject().apply {
                                put("prompt_tokens", inputTokens)
                                put("completion_tokens", outputTokens)
                                put("total_tokens", inputTokens + outputTokens)
                                if (cachedTokens > 0) {
                                    put("prompt_tokens_details", JSONObject().put("cached_tokens", cachedTokens))
                                }
                            }
                            writeOpenAiSseChunk(clientOut, msgId, created, modelName, JSONObject(), finishReason, usageObj)
                        }
                    }

                    "message_stop" -> {
                        sawMessageStop = true
                    }

                    "error" -> {
                        sawTerminalError = true
                        val errObj = ev.optJSONObject("error")
                        val errMsg = errObj?.optString("message", "Anthropic stream error")
                            ?: "Anthropic stream error"
                        val errPayload = JSONObject().put(
                            "error",
                            JSONObject().put("message", errMsg).put("type", "api_error")
                        )
                        CloudCodeHybridProxy.writeHttpChunk(
                            clientOut,
                            "data: $errPayload\n\n".toByteArray(StandardCharsets.UTF_8)
                        )
                    }
                }
            }
        }

        if (!sawFinish && !sawMessageStop && !sawTerminalError) {
            throw java.io.EOFException("Truncated Anthropic SSE stream (missing message_stop)")
        }

        CloudCodeHybridProxy.writeHttpChunk(clientOut, SSE_DONE_BYTES)
        CloudCodeHybridProxy.writeHttpChunkTerminator(clientOut)
    }

    @JvmStatic
    @Throws(Exception::class)
    internal fun writeAnthropicJsonAsOpenAiSse(
        jsonBody: String,
        fallbackModel: String?,
        clientOut: OutputStream
    ) {
        val anthResp = JSONObject(jsonBody)
        val oaiResp = convertAnthropicToOpenAiResponse(anthResp, fallbackModel)
        clientOut.write(SSE_HEADERS_BYTES)
        clientOut.flush()
        val msgId = oaiResp.optString("id", "chatcmpl-${System.currentTimeMillis()}")
        val created = oaiResp.optLong("created", System.currentTimeMillis() / 1000L)
        val model = oaiResp.optString("model", fallbackModel ?: "")

        val choices = oaiResp.optJSONArray("choices")
        if (choices != null && choices.length() > 0) {
            val c0 = choices.optJSONObject(0)
            val msg = c0?.optJSONObject("message")
            val finishReason = c0?.optString("finish_reason", "stop") ?: "stop"
            if (msg != null) {
                val delta = JSONObject().put("role", "assistant")
                if (!msg.isNull("content")) {
                    delta.put("content", msg.optString("content", ""))
                }
                if (msg.has("tool_calls")) {
                    val tcs = msg.optJSONArray("tool_calls")
                    if (tcs != null) {
                        for (i in 0 until tcs.length()) {
                            tcs.optJSONObject(i)?.put("index", i)
                        }
                        delta.put("tool_calls", tcs)
                    }
                }
                writeOpenAiSseChunk(clientOut, msgId, created, model, delta, null, null)
                writeOpenAiSseChunk(
                    clientOut, msgId, created, model, JSONObject(), finishReason, oaiResp.optJSONObject("usage")
                )
            }
        }
        CloudCodeHybridProxy.writeHttpChunk(clientOut, SSE_DONE_BYTES)
        CloudCodeHybridProxy.writeHttpChunkTerminator(clientOut)
    }

    @Throws(Exception::class)
    private fun writeOpenAiSseChunk(
        clientOut: OutputStream,
        id: String,
        created: Long,
        model: String,
        delta: JSONObject?,
        finishReason: String?,
        usage: JSONObject?
    ) {
        val sb = StringBuilder(256)
            .append("data: {\"id\":").append(JSONObject.quote(id))
            .append(",\"object\":\"chat.completion.chunk\",\"created\":").append(created)
            .append(",\"model\":").append(JSONObject.quote(model))
            .append(",\"choices\":[{\"index\":0,\"delta\":")
            .append((delta ?: JSONObject()).toString())
            .append(",\"finish_reason\":")
            .append(if (finishReason != null) JSONObject.quote(finishReason) else "null")
            .append("}]")
        if (usage != null) {
            sb.append(",\"usage\":").append(usage.toString())
        }
        sb.append("}\n\n")
        CloudCodeHybridProxy.writeHttpChunk(clientOut, sb.toString().toByteArray(StandardCharsets.UTF_8))
    }

    private fun sanitizeOpenAiMessages(reqJson: JSONObject) {
        GeminiWireTranslator.sanitizeOpenAiMessages(reqJson)
    }

    // -------------------------------------------------------------------------
    // Local /v1/models & /v1beta/models Catalog Builders
    // -------------------------------------------------------------------------

    @JvmStatic
    fun buildLocalModelsListJson(context: Context?): String {
        if (context != null) {
            val initialCfg = getConfig(context)
            if (initialCfg.optBoolean("enabled", false)) {
                for (spec in filterUsableSpecs(AiProfileStore.extractSpecs(initialCfg))) {
                    ensureCapabilitiesSynced(context, spec)
                }
                return buildLocalModelsListJson(getConfig(context))
            }
            return buildLocalModelsListJson(initialCfg)
        }
        return buildLocalModelsListJson(getConfig(null))
    }

    @JvmStatic
    internal fun buildLocalModelsListJson(cfg: JSONObject?): String {
        val root = JSONObject()
        val data = JSONArray()
        try {
            root.put("object", "list")
            root.put("data", data)
            fillLocalModelsListJson(cfg, data)
        } catch (_: Exception) {
        }
        return root.toString()
    }

    @Throws(Exception::class)
    private fun fillLocalModelsListJson(cfg: JSONObject?, data: JSONArray) {
        if (cfg == null) return
        val enabled = cfg.optBoolean("enabled", false)
        val allSpecs = AiProfileStore.extractSpecs(cfg)
        var usable = filterUsableSpecs(allSpecs)
        val multiMode = cfg.optBoolean("multiProviderMode", false) ||
            "multi" == cfg.optString("activeProvider", "")
        if (!enabled) {
            usable = ArrayList()
        }
        if (shouldAdvertiseByokOrchestrator(enabled, usable.size)) {
            data.put(
                JSONObject().apply {
                    put("id", BYOK_ORCHESTRATOR_MODEL_ID)
                    put("object", "model")
                    put("owned_by", "orchestrator")
                }
            )
        }

        val seenIds = HashSet<String>()
        val targetSpecs: List<AiProfileStore.ProfileSpec> = if (multiMode) {
            usable
        } else if (usable.isNotEmpty()) {
            val activeSpec = resolveActiveSpec(usable, allSpecs, cfg.optString("activeProfileId", ""))
            if (activeSpec != null) Collections.singletonList(activeSpec) else emptyList()
        } else {
            emptyList()
        }
        for (spec in targetSpecs) {
            val prefix = if (multiMode) "${spec.id}::" else ""
            val mArr = spec.rawJson?.optJSONArray("models") ?: continue
            for (i in 0 until mArr.length()) {
                val m = mArr.optJSONObject(i) ?: continue
                if (!m.optBoolean("enabled", true)) continue
                val rawId = m.optString("modelId", "").trim()
                if (rawId.isEmpty()) continue
                val efforts = AiProfileStore.extractCanonicalEfforts(m)
                if (efforts.size >= 2) {
                    for (ef in efforts) {
                        val fullId = "$prefix$rawId${AiProfileStore.BYOK_EFFORT_MARKER}$ef"
                        if (seenIds.add(fullId)) {
                            data.put(
                                JSONObject().apply {
                                    put("id", fullId)
                                    put("object", "model")
                                    put("owned_by", spec.providerId)
                                }
                            )
                        }
                    }
                } else {
                    val fullId = "$prefix$rawId"
                    if (seenIds.add(fullId)) {
                        data.put(
                            JSONObject().apply {
                                put("id", fullId)
                                put("object", "model")
                                put("owned_by", spec.providerId)
                            }
                        )
                    }
                }
            }
        }
        if (data.length() == 0) {
            data.put(
                JSONObject().apply {
                    put("id", BYOK_SETUP_MODEL_ID)
                    put("object", "model")
                    put("owned_by", "byok")
                }
            )
        }
    }

    @JvmStatic
    fun buildLocalGenAiModelsListJson(context: Context?): String {
        if (context != null) {
            val initialCfg = getConfig(context)
            if (initialCfg.optBoolean("enabled", false)) {
                for (spec in filterUsableSpecs(AiProfileStore.extractSpecs(initialCfg))) {
                    ensureCapabilitiesSynced(context, spec)
                }
                return buildLocalGenAiModelsListJson(getConfig(context))
            }
            return buildLocalGenAiModelsListJson(initialCfg)
        }
        return buildLocalGenAiModelsListJson(getConfig(null))
    }

    @JvmStatic
    internal fun buildLocalGenAiModelsListJson(cfg: JSONObject?): String {
        val root = JSONObject()
        val models = JSONArray()
        try {
            root.put("models", models)
            fillLocalGenAiModelsListJson(cfg, models)
        } catch (_: Exception) {
        }
        return root.toString()
    }

    @Throws(Exception::class)
    private fun fillLocalGenAiModelsListJson(cfg: JSONObject?, models: JSONArray) {
        if (cfg == null) return
        val enabled = cfg.optBoolean("enabled", false)
        val allSpecs = AiProfileStore.extractSpecs(cfg)
        val usable = if (enabled) filterUsableSpecs(allSpecs) else emptyList()
        if (!enabled || usable.isEmpty()) {
            val methods = JSONArray().put("generateContent").put("streamGenerateContent")
            models.put(
                JSONObject().apply {
                    put("name", "models/$BYOK_SETUP_MODEL_ID")
                    put("displayName", "Configure API Key (BYOK)")
                    put("inputTokenLimit", 131072L)
                    put("outputTokenLimit", 32768L)
                    put("supportedGenerationMethods", methods)
                }
            )
            return
        }
        val multiMode = cfg.optBoolean("multiProviderMode", false) ||
            "multi" == cfg.optString("activeProvider", "")
        if (shouldAdvertiseByokOrchestrator(enabled, usable.size)) {
            val methods = JSONArray().put("generateContent").put("streamGenerateContent")
            models.put(
                JSONObject().apply {
                    put("name", "models/$BYOK_ORCHESTRATOR_MODEL_ID")
                    put("displayName", "Hybrid Orchestrator")
                    put("inputTokenLimit", 1048576L)
                    put("outputTokenLimit", 32768L)
                    put("supportedGenerationMethods", methods)
                }
            )
        }
        val activeProfileId = cfg.optString("activeProfileId", "")
        val activeSpec = resolveActiveSpec(usable, allSpecs, activeProfileId)
        val appendProfTag = multiMode && usable.size > 1
        val seenNames = HashSet<String>()
        if (multiMode) {
            for (spec in usable) {
                appendGenAiProfileModels(models, spec, "${spec.id}::", appendProfTag, seenNames)
            }
        } else {
            appendGenAiProfileModels(models, activeSpec, "", false, seenNames)
        }
    }

    @Throws(Exception::class)
    private fun appendGenAiProfileModels(
        models: JSONArray,
        spec: AiProfileStore.ProfileSpec?,
        prefix: String,
        appendProfTag: Boolean = false,
        seenNames: MutableSet<String> = HashSet()
    ) {
        val rawJson = spec?.rawJson ?: return
        val mArr = rawJson.optJSONArray("models") ?: return
        val isLocal = CloudCodeHybridProxy.isLocalProfile(spec)
        val compactLocal = CloudCodeHybridProxy.shouldCompactLocalPrompt(spec)
        val defaultCtx = if (isLocal) 8192L else 128000L
        for (i in 0 until mArr.length()) {
            val m = mArr.optJSONObject(i)
            if (m == null || !m.optBoolean("enabled", true)) continue
            var rawId = m.optString("modelId", "").trim()
            if (rawId.isEmpty()) continue
            if (rawId.startsWith("models/")) {
                rawId = rawId.substring("models/".length)
            }
            if (rawId.isEmpty()) continue
            var baseDisp = m.optString("displayName", rawId).trim().ifEmpty { rawId }
            if (appendProfTag && !baseDisp.contains(spec.name)) {
                baseDisp = "$baseDisp [${spec.name}]"
            }
            val realMaxTokens = m.optLong("maxTokens", defaultCtx).let { if (it > 0L) it else defaultCtx }
            val rawCatalogCtx = CloudCodeHybridProxy.resolveCatalogMaxTokens(
                realMaxTokens, isLocal, compactLocal
            )
            // Only keep the 131072 floor for managed local / compact mode so real smaller cloud windows stay accurate.
            val pInputLimit = if ((isLocal || compactLocal) && rawCatalogCtx < 65536L) 131072L else rawCatalogCtx
            val defaultMaxOut = if (isLocal) {
                minOf(4096L, maxOf(512L, realMaxTokens / 2L))
            } else {
                32768L
            }
            val outputTokenLimit = capPublishedMaxOutputTokens(
                m.optLong("maxOutputTokens", defaultMaxOut), pInputLimit
            )
            val efforts = AiProfileStore.extractCanonicalEfforts(m)
            val variants: List<Pair<String, String>> = if (efforts.size >= 2) {
                efforts.map { ef ->
                    val name = "models/$prefix$rawId${AiProfileStore.BYOK_EFFORT_MARKER}$ef"
                    val disp = "$baseDisp (${AiProfileStore.formatEffortDisplayName(ef)})"
                    name to disp
                }
            } else {
                listOf("models/$prefix$rawId" to baseDisp)
            }
            for ((modelName, dispName) in variants) {
                if (!seenNames.add(modelName)) continue
                val item = JSONObject()
                item.put("name", modelName)
                item.put("displayName", dispName)
                item.put("inputTokenLimit", pInputLimit)
                item.put("outputTokenLimit", outputTokenLimit)
                val methods = JSONArray().put("generateContent").put("streamGenerateContent")
                item.put("supportedGenerationMethods", methods)
                models.put(item)
            }
        }
    }

    // -------------------------------------------------------------------------
    // Audio Transcription (Gemini / Groq Whisper / OpenAI Whisper)
    // -------------------------------------------------------------------------

    @JvmStatic
    fun transcribeAudio(context: Context?, base64Audio: String?, mimeType: String?): String {
        val res = JSONObject()
        try {
            if (base64Audio.isNullOrEmpty()) {
                res.put("ok", false)
                res.put("error", "Empty audio data")
                return res.toString()
            }
            val cfg = getConfig(context)
            val allSpecs = AiProfileStore.extractSpecs(cfg)
            val health = AiProfileHealth.getInstance()
            val nowMs = System.currentTimeMillis()
            val resolvedMime = if (mimeType.isNullOrEmpty()) "audio/wav" else mimeType
            val activeProfileId = cfg.optString("activeProfileId", "")

            // 1. Try enabled healthy Gemini profiles first (then cooled-down if needed)
            val geminiChain = AiProfileStore.buildCandidateChain(
                filterByProvider(allSpecs, "gemini"),
                activeProfileId, null, "gemini", true, health, nowMs
            )
            for (p in geminiChain) {
                if (p.apiKey.isEmpty()) continue
                val base = if (p.baseUrl.isEmpty()) "https://generativelanguage.googleapis.com" else p.baseUrl
                val text = transcribeViaGemini(base, p.apiKey, base64Audio, resolvedMime)
                if (text != null) {
                    res.put("ok", true)
                    res.put("text", text)
                    return res.toString()
                }
            }

            // 2. Try enabled Groq profiles
            val groqChain = AiProfileStore.buildCandidateChain(
                filterByProvider(allSpecs, "groq"),
                activeProfileId, null, "groq", true, health, nowMs
            )
            for (p in groqChain) {
                if (p.apiKey.isEmpty()) continue
                val base = if (p.baseUrl.isEmpty()) "https://api.groq.com/openai/v1" else p.baseUrl
                val text = transcribeViaWhisper(
                    "$base/audio/transcriptions", p.apiKey, "whisper-large-v3-turbo", base64Audio, mimeType
                )
                if (text != null) {
                    res.put("ok", true)
                    res.put("text", text)
                    return res.toString()
                }
            }

            // 3. Try enabled OpenAI profiles
            val openaiChain = AiProfileStore.buildCandidateChain(
                filterByProvider(allSpecs, "openai"),
                activeProfileId, null, "openai", true, health, nowMs
            )
            for (p in openaiChain) {
                if (p.apiKey.isEmpty()) continue
                val base = if (p.baseUrl.isEmpty()) "https://api.openai.com/v1" else p.baseUrl
                val text = transcribeViaWhisper(
                    "$base/audio/transcriptions", p.apiKey, "whisper-1", base64Audio, mimeType
                )
                if (text != null) {
                    res.put("ok", true)
                    res.put("text", text)
                    return res.toString()
                }
            }

            res.put("ok", false)
            res.put(
                "error",
                "Device speech recognition is unavailable and no Gemini/Groq/OpenAI API key is configured."
            )
        } catch (e: Exception) {
            try {
                res.put("ok", false)
                res.put("error", e.message ?: "Failed to transcribe audio")
            } catch (_: Exception) {
            }
        }
        return res.toString()
    }

    private fun filterByProvider(
        allSpecs: List<AiProfileStore.ProfileSpec>?,
        providerId: String
    ): List<AiProfileStore.ProfileSpec> {
        val out = ArrayList<AiProfileStore.ProfileSpec>()
        if (allSpecs == null) return out
        for (s in allSpecs) {
            if (providerId.equals(s.providerId, ignoreCase = true)) {
                out.add(s)
            }
        }
        return out
    }

    private fun transcribeViaGemini(
        baseUrl: String,
        apiKey: String,
        base64Audio: String,
        mimeType: String
    ): String? {
        var conn: HttpURLConnection? = null
        return try {
            val endpoint = if (baseUrl.endsWith("/v1beta")) {
                "$baseUrl/models/gemini-2.5-flash:generateContent"
            } else {
                "$baseUrl/v1beta/models/gemini-2.5-flash:generateContent"
            }
            val semiIdx = mimeType.indexOf(';')
            val cleanMime = (if (semiIdx >= 0) mimeType.substring(0, semiIdx) else mimeType).trim()
            val inlineData = JSONObject().put("mimeType", cleanMime).put("data", base64Audio)
            val parts = JSONArray()
                .put(JSONObject().put("inlineData", inlineData))
                .put(
                    JSONObject().put(
                        "text",
                        "Transcribe the spoken words in this audio accurately. Output ONLY the raw transcribed text with no extra commentary, no markdown, and no quotes. If there is no speech, output an empty string."
                    )
                )
            val payload = JSONObject().put("contents", JSONArray().put(JSONObject().put("parts", parts)))

            val body = payload.toString().toByteArray(StandardCharsets.UTF_8)
            conn = (URL(endpoint).openConnection() as HttpURLConnection).apply {
                requestMethod = "POST"
                connectTimeout = 15000
                readTimeout = 30000
                doOutput = true
                setRequestProperty("Content-Type", "application/json; charset=utf-8")
                setRequestProperty("x-goog-api-key", apiKey)
            }
            conn.outputStream.use { os ->
                os.write(body)
                os.flush()
            }
            val code = conn.responseCode
            if (code in 200..299) {
                val resp = readStreamToString(conn.inputStream)
                val json = JSONObject(resp)
                val cands = json.optJSONArray("candidates")
                if (cands != null && cands.length() > 0) {
                    val content = cands.optJSONObject(0)?.optJSONObject("content")
                    val rParts = content?.optJSONArray("parts")
                    if (rParts != null && rParts.length() > 0) {
                        return rParts.optJSONObject(0)?.optString("text", "")?.trim()
                    }
                }
            }
            null
        } catch (e: Exception) {
            logWarnSafe("transcribeViaGemini failed: ${e.message}")
            null
        } finally {
            conn?.disconnect()
        }
    }

    private fun transcribeViaWhisper(
        urlStr: String,
        apiKey: String,
        model: String,
        base64Audio: String,
        mimeType: String?
    ): String? {
        var conn: HttpURLConnection? = null
        return try {
            val audioBytes = Base64.decode(base64Audio, Base64.DEFAULT)
            val boundary = "----AgyVoiceBoundary${System.currentTimeMillis()}"
            val ext = if (mimeType != null && mimeType.contains("webm")) "webm" else "wav"
            val rawMime = if (!mimeType.isNullOrEmpty()) {
                val semiIdx = mimeType.indexOf(';')
                (if (semiIdx >= 0) mimeType.substring(0, semiIdx) else mimeType)
                    .replace("\r", "")
                    .replace("\n", "")
                    .trim()
            } else {
                ""
            }
            val cleanMime = if (rawMime.matches(Regex("^[A-Za-z0-9.+_-]+/[A-Za-z0-9.+_-]+$"))) {
                rawMime
            } else {
                "audio/wav"
            }
            val safeModel = model.replace("\r", "").replace("\n", "").trim()

            val baos = ByteArrayOutputStream(audioBytes.size + 512)
            val part1 = "--$boundary\r\n" +
                "Content-Disposition: form-data; name=\"file\"; filename=\"speech.$ext\"\r\n" +
                "Content-Type: $cleanMime\r\n\r\n"
            baos.write(part1.toByteArray(StandardCharsets.UTF_8))
            baos.write(audioBytes)
            val part2 = "\r\n--$boundary\r\n" +
                "Content-Disposition: form-data; name=\"model\"\r\n\r\n" +
                "$safeModel\r\n" +
                "--$boundary--\r\n"
            baos.write(part2.toByteArray(StandardCharsets.UTF_8))

            val body = baos.toByteArray()
            conn = (URL(urlStr).openConnection() as HttpURLConnection).apply {
                requestMethod = "POST"
                connectTimeout = 15000
                readTimeout = 30000
                doOutput = true
                setRequestProperty("Authorization", "Bearer $apiKey")
                setRequestProperty("Content-Type", "multipart/form-data; boundary=$boundary")
            }
            conn.outputStream.use { os ->
                os.write(body)
                os.flush()
            }
            val code = conn.responseCode
            if (code in 200..299) {
                val resp = readStreamToString(conn.inputStream)
                JSONObject(resp).optString("text", "").trim()
            } else {
                null
            }
        } catch (e: Exception) {
            logWarnSafe("transcribeViaWhisper failed: ${e.message}")
            null
        } finally {
            conn?.disconnect()
        }
    }

    // -------------------------------------------------------------------------
    // HTTP & Stream Helpers
    // -------------------------------------------------------------------------

    @Throws(Exception::class)
    private fun writeHttpJsonError(out: OutputStream, status: Int, msg: String) {
        val inner = JSONObject().put("message", msg).put("type", "gateway_error")
        val err = JSONObject().put("error", inner)
        val bytes = err.toString().toByteArray(StandardCharsets.UTF_8)
        val header = "HTTP/1.1 $status Error\r\n" +
            "Content-Type: application/json; charset=utf-8\r\n" +
            "Content-Length: ${bytes.size}\r\n" +
            "Connection: close\r\n\r\n"
        out.write(header.toByteArray(StandardCharsets.UTF_8))
        out.write(bytes)
        out.flush()
    }

    private fun isNonChatModel(id: String): Boolean {
        val lower = id.lowercase(Locale.US)
        return lower.contains("embedding") || lower.contains("whisper") ||
            lower.contains("tts") || lower.contains("moderation") ||
            lower.contains("dall-e") || lower.contains("imagen") ||
            lower.contains("text-embedding") || lower.contains("aqa")
    }

    @Throws(Exception::class)
    private fun readStreamToString(input: InputStream?, maxBytes: Int = MAX_STREAM_READ_BYTES): String {
        if (input == null) return ""
        val limit = if (maxBytes > 0) maxBytes else MAX_STREAM_READ_BYTES
        input.use { stream ->
            val baos = ByteArrayOutputStream()
            val buf = ByteArray(IO_BUF_SIZE)
            var total = 0
            while (true) {
                val n = stream.read(buf)
                if (n == -1) break
                if (n > limit - total) {
                    throw IOException("Response body exceeds maximum size ($limit bytes)")
                }
                baos.write(buf, 0, n)
                total += n
            }
            return String(baos.toByteArray(), StandardCharsets.UTF_8)
        }
    }

    // -------------------------------------------------------------------------
    // Default Provider Catalog (10 Built-in Providers)
    // -------------------------------------------------------------------------

    @Throws(Exception::class)
    private fun buildDefaultAnthropicModelsArray(): JSONArray {
        val arr = JSONArray()
        arr.put(makeModel("claude-sonnet-4-5-20250929", "Claude 4.5 Sonnet", true, true, 200000L, 64000L, listOf("none", "low", "medium", "high"), "medium"))
        arr.put(makeModel("claude-sonnet-4-20250514", "Claude 4 Sonnet", true, true, 200000L, 64000L, listOf("none", "low", "medium", "high"), "medium"))
        arr.put(makeModel("claude-opus-4-20250514", "Claude 4 Opus", true, true, 200000L, 32000L, listOf("none", "low", "medium", "high"), "medium"))
        arr.put(makeModel("claude-3-7-sonnet-latest", "Claude 3.7 Sonnet", true, true, 200000L, 64000L, listOf("none", "low", "medium", "high"), "medium"))
        arr.put(makeModel("claude-3-5-haiku-latest", "Claude 3.5 Haiku", false, true, 200000L, 8192L))
        return arr
    }

    private fun buildDefaultConfig(): JSONObject {
        val root = JSONObject()
        try {
            root.put("enabled", false)
            root.put("activeProvider", "gemini")

            val providers = JSONObject()

            // 1. Google Gemini API
            providers.put(
                "gemini",
                makeProvider(
                    "Google Gemini API",
                    "Use an API Key from Google AI Studio (aistudio.google.com)",
                    "https://generativelanguage.googleapis.com",
                    "genai",
                    arrayOf(
                        makeModel("gemini-2.5-pro", "Gemini 2.5 Pro", true, true, 1048576L, 65536L, listOf("none", "low", "medium", "high"), "medium"),
                        makeModel("gemini-2.5-flash", "Gemini 2.5 Flash", true, true, 1048576L, 65536L, listOf("none", "low", "medium", "high"), "medium"),
                        makeModel("gemini-2.5-flash-lite-preview-06-17", "Gemini 2.5 Flash-Lite", true, true, 1048576L, 65536L, listOf("none", "low", "medium", "high"), "medium"),
                        makeModel("gemini-2.0-flash", "Gemini 2.0 Flash", false, true, 1048576L, 8192L)
                    )
                )
            )

            // 2. OpenAI
            providers.put(
                "openai",
                makeProvider(
                    "OpenAI",
                    "GPT-4.1, GPT-4o, o3, and o4-mini using your OpenAI API Key",
                    "https://api.openai.com/v1",
                    "openai",
                    arrayOf(
                        makeModel("gpt-4.1", "GPT-4.1", false, true, 1047576L, 32768L),
                        makeModel("gpt-4.1-mini", "GPT-4.1 Mini", false, true, 1047576L, 32768L),
                        makeModel("gpt-4o", "GPT-4o", false, true, 128000L, 16384L),
                        makeModel("o4-mini", "OpenAI o4-mini (Reasoning)", true, true, 200000L, 100000L, listOf("low", "medium", "high"), "medium"),
                        makeModel("o3", "OpenAI o3 (Reasoning)", true, true, 200000L, 100000L, listOf("low", "medium", "high"), "medium")
                    )
                )
            )

            // 3b. ChatGPT Account (Sign in with ChatGPT OAuth + API Key)
            providers.put(
                "chatgpt",
                makeProvider(
                    "ChatGPT Account",
                    "Sign in with ChatGPT (OAuth 2.0 + PKCE plan usage) or OpenAI API Key",
                    "https://api.openai.com/v1",
                    "openai_responses",
                    arrayOf(
                        makeModel("gpt-5.2", "GPT-5.2", true, true, 400000L, 32768L, listOf("low", "medium", "high", "xhigh"), "medium"),
                        makeModel("gpt-5", "GPT-5", true, true, 400000L, 32768L, listOf("low", "medium", "high"), "medium"),
                        makeModel("gpt-4.1", "GPT-4.1", false, true, 1047576L, 32768L),
                        makeModel("gpt-4.1-mini", "GPT-4.1 Mini", false, true, 1047576L, 32768L),
                        makeModel("o4-mini", "OpenAI o4-mini (Reasoning)", true, true, 200000L, 100000L, listOf("low", "medium", "high"), "medium"),
                        makeModel("o3", "OpenAI o3 (Reasoning)", true, true, 200000L, 100000L, listOf("low", "medium", "high"), "medium")
                    )
                )
            )

            // 3. Anthropic Claude (Native /v1/messages protocol)
            providers.put(
                "anthropic",
                makeProvider(
                    "Anthropic Claude",
                    "Claude 4.5 / 4 Sonnet, Opus 4 & Claude 3.7 via Anthropic Messages API (/v1/messages)",
                    "https://api.anthropic.com/v1",
                    "anthropic",
                    arrayOf(
                        makeModel("claude-sonnet-4-5-20250929", "Claude 4.5 Sonnet", true, true, 200000L, 64000L, listOf("none", "low", "medium", "high"), "medium"),
                        makeModel("claude-sonnet-4-20250514", "Claude 4 Sonnet", true, true, 200000L, 64000L, listOf("none", "low", "medium", "high"), "medium"),
                        makeModel("claude-opus-4-20250514", "Claude 4 Opus", true, true, 200000L, 32000L, listOf("none", "low", "medium", "high"), "medium"),
                        makeModel("claude-3-7-sonnet-latest", "Claude 3.7 Sonnet", true, true, 200000L, 64000L, listOf("none", "low", "medium", "high"), "medium"),
                        makeModel("claude-3-5-haiku-latest", "Claude 3.5 Haiku", false, true, 200000L, 8192L)
                    )
                )
            )

            // 4. Custom Anthropic Endpoint (Any Anthropic /v1/messages compatible proxy or provider)
            providers.put(
                "custom_anthropic",
                makeProvider(
                    "Custom Anthropic Endpoint",
                    "Any Anthropic Messages API (/v1/messages) compatible endpoint, proxy, or relay (Claude Proxy, LiteLLM, Bedrock Gateway, Zhipu GLM, MiniMax, etc.)",
                    "https://api.anthropic.com/v1",
                    "anthropic",
                    arrayOf(
                        makeModel("claude-sonnet-4-5-20250929", "Claude 4.5 Sonnet (Custom)", true, true, 200000L, 64000L, listOf("none", "low", "medium", "high"), "medium"),
                        makeModel("claude-sonnet-4-20250514", "Claude 4 Sonnet (Custom)", true, true, 200000L, 64000L, listOf("none", "low", "medium", "high"), "medium"),
                        makeModel("claude-opus-4-20250514", "Claude 4 Opus (Custom)", true, true, 200000L, 32000L, listOf("none", "low", "medium", "high"), "medium"),
                        makeModel("claude-3-7-sonnet-latest", "Claude 3.7 Sonnet (Custom)", true, true, 200000L, 64000L, listOf("none", "low", "medium", "high"), "medium")
                    )
                )
            )

            // 5. OpenRouter
            providers.put(
                "openrouter",
                makeProvider(
                    "OpenRouter (All AI Models)",
                    "Access hundreds of AI models (Claude, Gemini, GPT, DeepSeek, Llama, Qwen) with a single API Key",
                    "https://openrouter.ai/api/v1",
                    "openai",
                    arrayOf(
                        makeModel("anthropic/claude-sonnet-4", "Claude 4 Sonnet (OpenRouter)", true, true, 200000L, 64000L, listOf("low", "medium", "high"), "medium"),
                        makeModel("anthropic/claude-3.7-sonnet", "Claude 3.7 Sonnet (OpenRouter)", true, true, 200000L, 64000L, listOf("low", "medium", "high"), "medium"),
                        makeModel("google/gemini-2.5-pro-preview", "Gemini 2.5 Pro (OpenRouter)", true, true, 1048576L, 65536L, listOf("low", "medium", "high"), "medium"),
                        makeModel("google/gemini-2.5-flash-preview", "Gemini 2.5 Flash (OpenRouter)", true, true, 1048576L, 65536L, listOf("low", "medium", "high"), "medium"),
                        makeModel("openai/gpt-4.1", "GPT-4.1 (OpenRouter)", false, true, 1047576L, 32768L),
                        makeModel("deepseek/deepseek-r1", "DeepSeek R1 (OpenRouter)", true, true, 128000L, 32768L, listOf("low", "medium", "high"), "medium"),
                        makeModel("deepseek/deepseek-chat-v3-0324", "DeepSeek V3 (OpenRouter)", false, true, 128000L, 32768L),
                        makeModel("qwen/qwq-32b", "Qwen QwQ 32B (OpenRouter)", true, true, 128000L, 32768L, listOf("low", "medium", "high"), "medium")
                    )
                )
            )

            // 6. DeepSeek
            providers.put(
                "deepseek",
                makeProvider(
                    "DeepSeek",
                    "Official DeepSeek V3 (Chat) & DeepSeek R1 (Reasoner) API",
                    "https://api.deepseek.com/v1",
                    "openai",
                    arrayOf(
                        makeModel("deepseek-chat", "DeepSeek V3 (Chat)", false, true, 128000L, 32768L),
                        makeModel("deepseek-reasoner", "DeepSeek R1 (Reasoner)", true, true, 128000L, 65536L, listOf("low", "medium", "high"), "medium")
                    )
                )
            )

            // 7. Groq Cloud
            providers.put(
                "groq",
                makeProvider(
                    "Groq Cloud",
                    "Ultra-fast LPU inference for Llama 3.3, DeepSeek R1 Distill, and Qwen QwQ",
                    "https://api.groq.com/openai/v1",
                    "openai",
                    arrayOf(
                        makeModel("llama-3.3-70b-versatile", "Llama 3.3 70B Versatile", false, true, 128000L, 32768L),
                        makeModel("deepseek-r1-distill-llama-70b", "DeepSeek R1 Distill Llama 70B", true, true, 128000L, 32768L, listOf("low", "medium", "high"), "medium"),
                        makeModel("qwen-qwq-32b", "Qwen QwQ 32B", true, true, 128000L, 32768L, listOf("low", "medium", "high"), "medium"),
                        makeModel("llama-3.1-8b-instant", "Llama 3.1 8B Instant", false, true, 128000L, 8192L)
                    )
                )
            )

            // 8. xAI Grok
            providers.put(
                "xai",
                makeProvider(
                    "xAI (Grok)",
                    "Sign in with official xAI API key or OAuth 2.0 + PKCE (console.x.ai)",
                    "https://api.x.ai/v1",
                    "openai",
                    arrayOf(
                        makeModel("grok-4.7", "Grok 4.7", true, true, 500000L, 65536L, listOf("low", "medium", "high", "xhigh"), "high"),
                        makeModel("grok-4.20-0309-reasoning", "Grok 4.20 Reasoning", true, true, 256000L, 65536L, listOf("low", "medium", "high", "xhigh"), "high"),
                        makeModel("grok-4.20-0309-non-reasoning", "Grok 4.20 Non-Reasoning", false, true, 256000L, 65536L),
                        makeModel("grok-3-beta", "Grok 3", false, true, 131072L, 32768L),
                        makeModel("grok-3-mini-beta", "Grok 3 Mini (Reasoning)", true, true, 131072L, 32768L, listOf("low", "medium", "high"), "medium")
                    )
                )
            )

            // 9. Mistral AI
            providers.put(
                "mistral",
                makeProvider(
                    "Mistral AI / Codestral",
                    "Codestral & Mistral Large using your Mistral API Key",
                    "https://api.mistral.ai/v1",
                    "openai",
                    arrayOf(
                        makeModel("codestral-latest", "Codestral (Coding)", false, true, 256000L, 32768L),
                        makeModel("mistral-large-latest", "Mistral Large", false, true, 128000L, 32768L)
                    )
                )
            )

            // 10. CommandCode Account
            providers.put(
                "commandcode",
                makeProvider(
                    "CommandCode Account",
                    "Sign in with your CommandCode account (commandcode.ai) to use included AI models",
                    "https://api.commandcode.ai",
                    "commandcode",
                    arrayOf(
                        makeModel("deepseek/deepseek-v4.1-flash", "DeepSeek V4.1 Flash", true, true, 1048576L, 32768L, listOf("none", "low", "high", "max"), "high"),
                        makeModel("deepseek/deepseek-v4-pro", "DeepSeek V4 Pro", true, true, 1048576L, 32768L, listOf("none", "high", "max"), "high"),
                        makeModel("moonshotai/Kimi-K3.1-Pro", "Kimi K3.1 Pro", true, true, 1048576L, 32768L, listOf("low", "high", "max"), "high"),
                        makeModel("z-ai/glm-5.3-flash", "GLM-5.3 Flash", true, true, 1048576L, 32768L, listOf("low", "high", "max"), "high"),
                        makeModel("claude-sonnet-5-5", "Claude Sonnet 5.5", true, true, 1048576L, 32768L, listOf("low", "medium", "high", "xhigh", "max"), "medium"),
                        makeModel("gpt-6.2-sol", "GPT-6.2 Sol", true, true, 1048576L, 32768L, listOf("low", "medium", "high", "xhigh", "max"), "medium")
                    )
                )
            )

            // 11. OpenCode Account
            providers.put(
                "opencode",
                makeProvider(
                    "OpenCode Account",
                    "Sign in with an OpenCode Console API key (opencode.ai/console)",
                    "https://opencode.ai/inference/openai/v1",
                    "openai",
                    arrayOf(
                        // Paid Console / Go models
                        makeModel("claude-sonnet-4-6", "Claude Sonnet 4.6 (OpenCode)", true, true, 200000L, 64000L, listOf("low", "medium", "high"), "medium"),
                        makeModel("gpt-5.2", "GPT-5.2 (OpenCode)", true, true, 400000L, 32768L, listOf("low", "medium", "high"), "medium"),
                        makeModel("gemini-3.5-flash", "Gemini 3.5 Flash (OpenCode)", true, true, 1048576L, 65536L, listOf("low", "medium", "high"), "medium"),
                        makeModel("glm-5.3", "GLM-5.3 (OpenCode)", true, true, 200000L, 32768L, listOf("low", "medium", "high"), "medium")
                    )
                )
            )

            // 12. Custom OpenAI / Anthropic / Gemini Compatible Endpoint
            providers.put(
                "custom",
                makeProvider(
                    "Custom Endpoint / Local LLM",
                    "Any OpenAI-, Anthropic-, or Gemini-compatible endpoint (Ollama, vLLM, LiteLLM, Together, Fireworks, etc.)",
                    "http://127.0.0.1:11434/v1",
                    "openai",
                    arrayOf(
                        makeModel("qwen2.5-coder:7b", "Qwen 2.5 Coder 7B (Local)", false, true, 128000L, 8192L)
                    )
                )
            )

            root.put("providers", providers)
        } catch (_: Exception) {
        }
        return root
    }

    @Throws(Exception::class)
    private fun makeProvider(
        name: String,
        description: String,
        baseUrl: String,
        wireProtocol: String,
        defaultModels: Array<JSONObject>
    ): JSONObject {
        val p = JSONObject()
        p.put("name", name)
        p.put("description", description)
        p.put("apiKey", "")
        p.put("baseUrl", baseUrl)
        p.put("wireProtocol", wireProtocol)
        p.put("customHeaders", JSONObject())
        val arr = JSONArray()
        for (m in defaultModels) {
            arr.put(m)
        }
        p.put("models", arr)
        return p
    }

    @Throws(Exception::class)
    private fun makeModel(
        modelId: String,
        displayName: String,
        supportsThinking: Boolean,
        enabled: Boolean,
        maxTokens: Long,
        maxOutputTokens: Long,
        supportedEfforts: List<String>? = null,
        defaultEffort: String? = null
    ): JSONObject {
        val m = JSONObject()
        m.put("modelId", modelId)
        m.put("displayName", displayName)
        m.put("supportsThinking", supportsThinking)
        m.put("enabled", enabled)
        m.put("maxTokens", maxTokens)
        m.put("maxOutputTokens", capPublishedMaxOutputTokens(maxOutputTokens, maxTokens))
        if (!supportedEfforts.isNullOrEmpty()) {
            val arr = JSONArray()
            for (e in supportedEfforts) arr.put(e)
            m.put("supportedEfforts", arr)
            if (!defaultEffort.isNullOrEmpty()) m.put("defaultEffort", defaultEffort)
        }
        return m
    }
}
