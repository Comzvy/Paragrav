package com.paragrav.ai

import android.content.Context
import android.os.Build
import android.system.Os
import android.util.Log
import com.paragrav.util.AtomicFileWriter
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.OutputStream
import java.nio.charset.StandardCharsets
import java.text.SimpleDateFormat
import java.util.ArrayList
import java.util.Calendar
import java.util.Date
import java.util.Locale
import java.util.TimeZone
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicLong
import kotlin.math.ceil
import kotlin.math.min
import kotlin.math.roundToLong

/**
 * Thread-safe real-time and 30-day persistent AI usage telemetry store for Android.
 * Mirrors Go `internal/byok/telemetry.go` JSON schema so the WebView UI works identically
 * on Android and Windows Desktop.
 */
object AiTelemetryStore {

    private const val FILE_NAME = "ai_telemetry_v1.json"
    private const val SCHEMA_VERSION = 1
    private const val MAX_RECENT = 1000
    private const val DEFAULT_RECENT_LIMIT = 80
    private const val MAX_JSON_CAPTURE_BYTES = 4 * 1024 * 1024
    private const val RETENTION_HOURS = 48L
    private const val RETENTION_DAYS = 30L
    private const val SAVE_DEBOUNCE_MS = 1500L
    private const val MIN_STREAM_MS_FOR_TPS = 150L

    private val LOCK = Any()
    private val seq = AtomicLong(0L)
    private val activeStreams = AtomicInteger(0)
    @Volatile private var liveTokPerSec: Double = 0.0
    @Volatile private var loaded = false
    private val SAVE_IO_LOCK = Any()
    private val saveExecutor = java.util.concurrent.Executors.newSingleThreadExecutor { r ->
        Thread(r, "AiTelemetryWriter").apply { isDaemon = true }
    }
    @Volatile private var lastSaveMs = 0L
    @Volatile private var storeFile: File? = null

    data class Record(
        val id: String = "",
        val tsMs: Long = System.currentTimeMillis(),
        val modelId: String = "unknown",
        val modelLabel: String = "",
        val provider: String = "",
        val accountId: String = "",
        val accountLabel: String = "",
        val pool: String = "google", // google | byok | local
        val isHybrid: Boolean = false,
        val status: Int = 200,
        val statusCategory: String = "",
        val inputTokens: Long = 0L,
        val outputTokens: Long = 0L,
        val cachedTokens: Long = 0L,
        val totalTokens: Long = 0L,
        val reasoningTokens: Long = 0L,
        val promptIncludesCache: Boolean = false,
        val dnsAuthMs: Long = 0L,
        val uploadQueueMs: Long = 0L,
        val ttftMs: Long = 0L,
        val streamMs: Long = 0L,
        val thinkingMs: Long = 0L,
        val totalLatencyMs: Long = 0L,
        val tokPerSec: Double = 0.0,
        val decodeTokPerSec: Double = 0.0,
        val prefillTokPerSec: Double = 0.0,
        val itlMs: Double = 0.0,
        val isShortBurst: Boolean = false,
        val tpsDurMs: Long = 0L,
        val retryCount: Int = 0,
        val finishReason: String = "",
        val estCostUsd: Double = 0.0,
        val cacheSavingsUsd: Double = 0.0,
        val errorKind: String = "",
        val errorSnippet: String = "",
    )

    /** Optional external telemetry payload fetched from the Go BYOK sidecar. */
    data class SidecarTelemetryPayload(
        val rawJson: JSONObject? = null,
        val snapshotJson: JSONObject? = null,
        val activeStreams: Int = 0,
        val liveTokPerSec: Double = 0.0,
    )

    private class StatusBucketStats(
        var inputTokens: Long = 0L,
        var outputTokens: Long = 0L,
        var cachedTokens: Long = 0L,
        var totalTokens: Long = 0L,
        var cacheInputDenom: Long = 0L,
        var requestCount: Long = 0L,
        var latencySumMs: Long = 0L,
        var ttftSumMs: Long = 0L,
        var ttftCount: Long = 0L,
        var tokPerSecSum: Double = 0.0,
        var tokPerSecCount: Long = 0L,
        var tpsOutputTokens: Long = 0L,
        var tpsDurationMs: Long = 0L,
        var reasoningTokens: Long = 0L,
        var uncachedInput: Long = 0L,
        var estCostUsd: Double = 0.0,
        var cacheSavingsUsd: Double = 0.0,
        var prefillInTok: Long = 0L,
        var prefillTtftMs: Long = 0L,
        var decodeOutTok: Long = 0L,
        var decodeStreamMs: Long = 0L,
    ) {
        fun copy(): StatusBucketStats = StatusBucketStats(
            inputTokens = inputTokens,
            outputTokens = outputTokens,
            cachedTokens = cachedTokens,
            totalTokens = totalTokens,
            cacheInputDenom = cacheInputDenom,
            requestCount = requestCount,
            latencySumMs = latencySumMs,
            ttftSumMs = ttftSumMs,
            ttftCount = ttftCount,
            tokPerSecSum = tokPerSecSum,
            tokPerSecCount = tokPerSecCount,
            tpsOutputTokens = tpsOutputTokens,
            tpsDurationMs = tpsDurationMs,
            reasoningTokens = reasoningTokens,
            uncachedInput = uncachedInput,
            estCostUsd = estCostUsd,
            cacheSavingsUsd = cacheSavingsUsd,
            prefillInTok = prefillInTok,
            prefillTtftMs = prefillTtftMs,
            decodeOutTok = decodeOutTok,
            decodeStreamMs = decodeStreamMs,
        )
    }

    private class Bucket(
        val bucketKey: String,
        val tsMs: Long,
        val modelId: String,
        val modelLabel: String,
        val provider: String,
        val accountId: String,
        val accountLabel: String,
        val pool: String,
        var inputTokens: Long = 0L,
        var outputTokens: Long = 0L,
        var cachedTokens: Long = 0L,
        var totalTokens: Long = 0L,
        var cacheInputDenom: Long = 0L,
        var requestCount: Long = 0L,
        var okCount: Long = 0L,
        var errorCount: Long = 0L,
        var rateLimitCount: Long = 0L,
        var latencySumMs: Long = 0L,
        var ttftSumMs: Long = 0L,
        var ttftCount: Long = 0L,
        var tokPerSecSum: Double = 0.0,
        var tokPerSecCount: Long = 0L,
        var tpsOutputTokens: Long = 0L,
        var tpsDurationMs: Long = 0L,
        var reasoningTokens: Long = 0L,
        var uncachedInput: Long = 0L,
        var estCostUsd: Double = 0.0,
        var cacheSavingsUsd: Double = 0.0,
        var prefillInTok: Long = 0L,
        var prefillTtftMs: Long = 0L,
        var decodeOutTok: Long = 0L,
        var decodeStreamMs: Long = 0L,
        var lastStatus: Int = 200,
        var lastError: String = "",
        var lastSeenMs: Long = 0L,
        val statusStats: HashMap<String, StatusBucketStats> = HashMap(),
    )

    private val hourly = LinkedHashMap<String, Bucket>()
    private val daily = LinkedHashMap<String, Bucket>()
    private val recent = ArrayList<Record>(64)

    @JvmStatic
    fun init(context: Context?) {
        if (context == null) return
        synchronized(LOCK) {
            if (storeFile == null) {
                val logsDir = File(context.filesDir, "logs")
                if (!logsDir.exists()) logsDir.mkdirs()
                storeFile = File(logsDir, FILE_NAME)
            }
            if (!loaded) {
                loaded = true
                loadFromDiskLocked()
            }
        }
    }

    /** Pure-JVM test helper to bind an explicit file path. */
    @JvmStatic
    internal fun initForFile(file: File) {
        synchronized(LOCK) {
            storeFile = file
            hourly.clear()
            daily.clear()
            recent.clear()
            loaded = true
            loadFromDiskLocked()
        }
    }

    @JvmStatic
    fun beginStream(): () -> Unit {
        activeStreams.incrementAndGet()
        var closed = false
        return {
            synchronized(LOCK) {
                if (!closed) {
                    closed = true
                    val rem = activeStreams.decrementAndGet()
                    if (rem <= 0) {
                        activeStreams.set(0)
                        liveTokPerSec = 0.0
                    }
                }
            }
        }
    }

    @JvmStatic
    fun updateLiveTps(tps: Double) {
        if (tps >= 0.0 && !tps.isNaN() && !tps.isInfinite()) {
            liveTokPerSec = round1(tps)
        }
    }

    @JvmStatic
    fun record(context: Context?, raw: Record) {
        if (context != null && !loaded) init(context)
        val ts = if (raw.tsMs > 0L) raw.tsMs else System.currentTimeMillis()
        val id = if (raw.id.isNotEmpty()) raw.id else "req_${ts}_${seq.incrementAndGet()}"
        val modelId = raw.modelId.trim().ifEmpty { "unknown" }
        val modelLabel = raw.modelLabel.trim().ifEmpty { modelId }
        val pool = raw.pool.trim().ifEmpty { "google" }
        val provider = raw.provider.trim().ifEmpty { pool }
        val accountId = raw.accountId.trim().ifEmpty { "$pool:default" }
        val accountLabel = raw.accountLabel.trim().ifEmpty {
            when (pool) {
                "google" -> "Google Account"
                "local" -> "Local Model"
                else -> "Custom API Key"
            }
        }
        val totalTok = if (raw.totalTokens > 0L) {
            raw.totalTokens
        } else {
            raw.inputTokens + raw.outputTokens
        }
        val totalLat = raw.totalLatencyMs.coerceAtLeast(0L)
        val ttft = raw.ttftMs.coerceIn(0L, if (totalLat > 0L) totalLat else Long.MAX_VALUE)
        val dnsAuth = raw.dnsAuthMs.coerceAtLeast(0L)
        val uploadQueue = raw.uploadQueueMs.coerceAtLeast(0L)
        val streamMs = if (raw.streamMs > 0L) raw.streamMs else (totalLat - ttft).coerceAtLeast(0L)
        val reasoningTok = raw.reasoningTokens.coerceAtLeast(0L)
        val thinkingMs = raw.thinkingMs.coerceIn(0L, if (streamMs > 0L) streamMs else Long.MAX_VALUE)
        val effGenOut = raw.outputTokens + reasoningTok
        val tpsDurMs = if (raw.tpsDurMs > 0L) {
            raw.tpsDurMs
        } else if (effGenOut > 0L) {
            when {
                streamMs >= MIN_STREAM_MS_FOR_TPS -> streamMs
                totalLat > 0L -> totalLat
                raw.tokPerSec > 0.0 -> (effGenOut.toDouble() * 1000.0 / raw.tokPerSec).roundToLong().coerceAtLeast(1L)
                else -> 0L
            }
        } else {
            0L
        }
        val tps = if (raw.tokPerSec > 0.0) {
            round1(raw.tokPerSec)
        } else if (effGenOut > 0L && tpsDurMs > 0L) {
            round1(effGenOut.toDouble() / (tpsDurMs.toDouble() / 1000.0))
        } else {
            0.0
        }
        val decodeTps: Double
        val itlMs: Double
        val isShortBurst: Boolean
        if (effGenOut > 0L) {
            if (streamMs >= MIN_STREAM_MS_FOR_TPS) {
                decodeTps = if (raw.decodeTokPerSec > 0.0) round1(raw.decodeTokPerSec) else round1(effGenOut.toDouble() / (streamMs.toDouble() / 1000.0))
                itlMs = if (raw.itlMs > 0.0) round1(raw.itlMs) else round1(streamMs.toDouble() / effGenOut.toDouble())
                isShortBurst = false
            } else {
                decodeTps = 0.0
                itlMs = 0.0
                isShortBurst = true
            }
        } else {
            decodeTps = raw.decodeTokPerSec.coerceAtLeast(0.0)
            itlMs = raw.itlMs.coerceAtLeast(0.0)
            isShortBurst = raw.isShortBurst
        }
        val prefillTps = if (raw.prefillTokPerSec > 0.0) {
            round1(raw.prefillTokPerSec)
        } else if (raw.inputTokens > 0L && ttft > 0L) {
            round1(raw.inputTokens.toDouble() / (ttft.toDouble() / 1000.0))
        } else 0.0
        val statusCat = raw.statusCategory.ifEmpty { classifyStatus(raw.status, totalLat, raw.inputTokens) }
        val errSnip = if (raw.errorSnippet.isNotEmpty()) {
            truncate(redactSecrets(raw.errorSnippet), 180)
        } else {
            ""
        }
        var costUsd = raw.estCostUsd
        var savUsd = raw.cacheSavingsUsd
        if (costUsd <= 0.0 && savUsd <= 0.0) {
            val (c, sv) = computeFinOpsWithRate(
                raw.inputTokens, raw.outputTokens, raw.cachedTokens, reasoningTok,
                raw.promptIncludesCache, lookupModelPrice(raw.modelId, pool, null),
            )
            costUsd = c
            savUsd = sv
        }
        val errKind = if (raw.errorKind.isNotEmpty()) {
            raw.errorKind
        } else if (raw.status >= 400 || raw.status == 0) {
            classifyErrorKind(raw.status, statusCat, errSnip)
        } else {
            ""
        }

        val rec = raw.copy(
            id = id,
            tsMs = ts,
            modelId = modelId,
            modelLabel = modelLabel,
            provider = provider,
            accountId = accountId,
            accountLabel = accountLabel,
            pool = pool,
            statusCategory = statusCat,
            totalTokens = totalTok,
            reasoningTokens = reasoningTok,
            dnsAuthMs = dnsAuth,
            uploadQueueMs = uploadQueue,
            ttftMs = ttft,
            streamMs = streamMs,
            thinkingMs = thinkingMs,
            totalLatencyMs = totalLat,
            tokPerSec = tps,
            decodeTokPerSec = decodeTps,
            prefillTokPerSec = prefillTps,
            itlMs = itlMs,
            isShortBurst = isShortBurst,
            tpsDurMs = tpsDurMs,
            estCostUsd = costUsd,
            cacheSavingsUsd = savUsd,
            errorKind = errKind,
            errorSnippet = errSnip,
        )

        synchronized(LOCK) {
            val hourFmt = utcFormat("yyyy-MM-dd'T'HH")
            val dayFmt = utcFormat("yyyy-MM-dd")
            val date = Date(ts)
            val hourKey = hourFmt.format(date)
            val dayKey = dayFmt.format(date)
            val hourTs = (ts / 3_600_000L) * 3_600_000L
            val dayTs = (ts / 86_400_000L) * 86_400_000L

            mergeBucket(hourly, hourKey, hourTs, rec)
            mergeBucket(daily, dayKey, dayTs, rec)

            recent.add(0, rec)
            while (recent.size > MAX_RECENT) {
                recent.removeAt(recent.size - 1)
            }

            pruneLocked(ts)
            if (activeStreams.get() <= 0) {
                liveTokPerSec = 0.0
            }
            val nowWallMs = System.currentTimeMillis()
            if (storeFile != null && (nowWallMs - lastSaveMs >= SAVE_DEBOUNCE_MS || rec.statusCategory != "ok")) {
                lastSaveMs = nowWallMs
                val payload = buildDiskPayloadLocked(nowWallMs)
                val f = storeFile
                if (f != null && payload != null) {
                    saveExecutor.execute { writePayloadToDisk(f, payload) }
                }
            }
        }
    }

    @JvmStatic
    @JvmOverloads
    fun flush(context: Context? = null) {
        if (context != null && !loaded) init(context)
        synchronized(LOCK) {
            if (storeFile != null) {
                saveToDiskLocked(System.currentTimeMillis())
            }
        }
    }

    @JvmStatic
    fun reset(context: Context?) {
        if (context != null && !loaded) init(context)
        synchronized(LOCK) {
            hourly.clear()
            daily.clear()
            recent.clear()
            liveTokPerSec = 0.0
            saveToDiskLocked(System.currentTimeMillis())
        }
    }

    @JvmStatic
    @JvmOverloads
    fun queryJson(
        context: Context?,
        queryJson: String?,
        sidecar: SidecarTelemetryPayload? = null,
    ): String {
        if (context != null && !loaded) init(context)
        val q = try {
            if (queryJson.isNullOrBlank()) JSONObject() else JSONObject(queryJson)
        } catch (_: Exception) {
            JSONObject()
        }
        val rngRaw = q.optString("range", "day").lowercase(Locale.US).trim()
        val rng = when (rngRaw) {
            "15m" -> "15m"
            "hour", "1h", "h" -> "hour"
            "6h" -> "6h"
            "week", "7d", "w" -> "week"
            "month", "30d", "m" -> "month"
            else -> "day"
        }
        val sloMode = if (q.optString("sloMode", "smart").lowercase(Locale.US).trim() == "strict") "strict" else "smart"
        val priceOverrides = parsePriceOverrides(q.optJSONObject("prices"))
        val modelFilter = q.optString("model", "").trim().let { if (it.equals("all", true)) "" else it }
        val accountFilter = q.optString("account", "").trim().let { if (it.equals("all", true)) "" else it }
        val statusFilter = q.optString("status", "").lowercase(Locale.US).trim().let { if (it == "all") "" else it }
        val recentLimit = if (q.has("limit") && !q.isNull("limit")) {
            q.optInt("limit", DEFAULT_RECENT_LIMIT).coerceIn(1, MAX_RECENT)
        } else {
            DEFAULT_RECENT_LIMIT
        }

        val nowMs = System.currentTimeMillis()
        synchronized(LOCK) {
            pruneLocked(nowMs)

            // Build non-mutating merged view combining local Kotlin telemetry (Google, local_hf,
            // OpenAI-compat gateway, Kotlin BYOK fallback) with Go BYOK sidecar telemetry
            // (xAI, CommandCode, OpenCode, BYOK API keys, and any future provider).
            val allHourly: LinkedHashMap<String, Bucket>
            val allDaily: LinkedHashMap<String, Bucket>
            val allRecent: ArrayList<Record>
            if (sidecar != null && (sidecar.rawJson != null || sidecar.snapshotJson != null)) {
                allHourly = LinkedHashMap(hourly.size)
                hourly.forEach { (k, b) -> allHourly[k] = copyBucket(b) }
                allDaily = LinkedHashMap(daily.size)
                daily.forEach { (k, b) -> allDaily[k] = copyBucket(b) }
                allRecent = ArrayList(recent.size + 64)
                val seenIds = HashSet<String>(recent.size * 2 + 64)
                for (r in recent) {
                    allRecent.add(r)
                    if (r.id.isNotEmpty()) seenIds.add(r.id)
                }
                sidecar.rawJson?.let { raw ->
                    mergeExternalBuckets(allHourly, raw.opt("hourly"))
                    mergeExternalBuckets(allDaily, raw.opt("daily"))
                    raw.optJSONArray("recent")?.let { arr ->
                        for (i in 0 until minOf(arr.length(), MAX_RECENT)) {
                            val r = decodeRecord(arr.optJSONObject(i)) ?: continue
                            if (r.id.isEmpty() || seenIds.add(r.id)) {
                                allRecent.add(r)
                            }
                        }
                    }
                }
                // Legacy prebuilt agy-svc fallback: merge any recent records not yet flushed to disk.
                sidecar.snapshotJson?.optJSONArray("recent")?.let { arr ->
                    val hourFmt = utcFormat("yyyy-MM-dd'T'HH")
                    val dayFmt = utcFormat("yyyy-MM-dd")
                    for (i in 0 until minOf(arr.length(), MAX_RECENT)) {
                        val r = decodeRecord(arr.optJSONObject(i)) ?: continue
                        if (r.id.isEmpty() || seenIds.add(r.id)) {
                            allRecent.add(r)
                            val d = Date(r.tsMs)
                            val hTs = (r.tsMs / 3_600_000L) * 3_600_000L
                            val dTs = (r.tsMs / 86_400_000L) * 86_400_000L
                            mergeBucket(allHourly, hourFmt.format(d), hTs, r)
                            mergeBucket(allDaily, dayFmt.format(d), dTs, r)
                        }
                    }
                }
                pruneBucketMap(allHourly, allDaily, nowMs)
                allRecent.sortByDescending { it.tsMs }
                if (allRecent.size > MAX_RECENT) {
                    allRecent.subList(MAX_RECENT, allRecent.size).clear()
                }
            } else {
                allHourly = hourly
                allDaily = daily
                allRecent = recent
            }

            // Filter options from full history
            val modelOptMap = LinkedHashMap<String, JSONObject>()
            val acctOptMap = LinkedHashMap<String, JSONObject>()
            fun addOpt(mid: String, mlbl: String, aid: String, albl: String, pool: String) {
                if (mid.isNotEmpty() && !modelOptMap.containsKey(mid)) {
                    modelOptMap[mid] = JSONObject().put("id", mid).put("label", mlbl.ifEmpty { mid }).put("pool", pool)
                }
                if (aid.isNotEmpty() && !acctOptMap.containsKey(aid)) {
                    acctOptMap[aid] = JSONObject().put("id", aid).put("label", albl.ifEmpty { aid }).put("pool", pool)
                }
            }
            for (b in allDaily.values) addOpt(b.modelId, b.modelLabel, b.accountId, b.accountLabel, b.pool)
            for (r in allRecent) addOpt(r.modelId, r.modelLabel, r.accountId, r.accountLabel, r.pool)

            fun matchModel(mid: String, mlbl: String): Boolean {
                if (modelFilter.isEmpty()) return true
                val low = modelFilter.lowercase(Locale.US)
                return mid.equals(modelFilter, true) ||
                    mid.lowercase(Locale.US).contains(low) ||
                    mlbl.lowercase(Locale.US).contains(low)
            }
            fun matchAccount(aid: String, albl: String, pool: String): Boolean {
                if (accountFilter.isEmpty()) return true
                val low = accountFilter.lowercase(Locale.US)
                return aid.equals(accountFilter, true) ||
                    pool.equals(accountFilter, true) ||
                    albl.lowercase(Locale.US).contains(low)
            }
            fun matchStatus(cat: String): Boolean {
                if (statusFilter.isEmpty()) return true
                return when (statusFilter) {
                    "ok" -> cat == "ok" || cat == "degraded"
                    "error" -> cat == "error" || cat == "rate_limit"
                    else -> cat == statusFilter
                }
            }

            // Build series skeleton
            class SeriesAcc(val key: String, val label: String, val tsMs: Long) {
                var inTok = 0L
                var outTok = 0L
                var cacheTok = 0L
                var totTok = 0L
                var reqCnt = 0L
                var errCnt = 0L
                var latSum = 0L
                var tpsSum = 0.0
                var tpsCnt = 0L
                var tpsOut = 0L
                var tpsDur = 0L
                var uncachedIn = 0L
                var reasTok = 0L
                var rlCnt = 0L
                var ttftSum = 0L
                var ttftCnt = 0L
                var estCost = 0.0
            }

            val seriesMap = LinkedHashMap<String, SeriesAcc>()
            val seriesOrder = ArrayList<String>()
            val cal = Calendar.getInstance(TimeZone.getTimeZone("UTC"))
            cal.timeInMillis = nowMs
            val cutoffMs: Long

            var runMs = 0L
            when (rng) {
                "15m" -> {
                    runMs = 15L * 60_000L
                    cutoffMs = nowMs - runMs
                    val slotFmt = utcFormat("HH:mm")
                    val slotEnd = (nowMs / 60_000L) * 60_000L
                    for (i in 14 downTo 0) {
                        val t = slotEnd - i * 60_000L
                        val lbl = slotFmt.format(Date(t))
                        seriesMap[lbl] = SeriesAcc(lbl, lbl, t)
                        seriesOrder.add(lbl)
                    }
                }
                "hour" -> {
                    runMs = 3_600_000L
                    cutoffMs = nowMs - runMs
                    val slotFmt = utcFormat("HH:mm")
                    val slotEnd = (nowMs / 300_000L) * 300_000L
                    for (i in 11 downTo 0) {
                        val t = slotEnd - i * 300_000L
                        val lbl = slotFmt.format(Date(t))
                        seriesMap[lbl] = SeriesAcc(lbl, lbl, t)
                        seriesOrder.add(lbl)
                    }
                }
                "6h" -> {
                    runMs = 6L * 3_600_000L
                    cutoffMs = nowMs - runMs
                    val keyFmt = utcFormat("yyyy-MM-dd'T'HH:mm")
                    val lblFmt = utcFormat("HH:mm")
                    val slotEnd = (nowMs / 1_800_000L) * 1_800_000L
                    for (i in 11 downTo 0) {
                        val t = slotEnd - i * 1_800_000L
                        val k = keyFmt.format(Date(t))
                        val lbl = lblFmt.format(Date(t))
                        seriesMap[k] = SeriesAcc(k, lbl, t)
                        seriesOrder.add(k)
                    }
                }
                "week" -> {
                    runMs = 7L * 86_400_000L
                    cutoffMs = nowMs - runMs
                    val dayFmt = utcFormat("yyyy-MM-dd")
                    val lblFmt = utcFormat("MM/dd")
                    val todayStart = (nowMs / 86_400_000L) * 86_400_000L
                    for (i in 6 downTo 0) {
                        val t = todayStart - i * 86_400_000L
                        val k = dayFmt.format(Date(t))
                        val lbl = lblFmt.format(Date(t))
                        seriesMap[k] = SeriesAcc(k, lbl, t)
                        seriesOrder.add(k)
                    }
                }
                "month" -> {
                    runMs = 30L * 86_400_000L
                    cutoffMs = nowMs - runMs
                    val dayFmt = utcFormat("yyyy-MM-dd")
                    val lblFmt = utcFormat("MM/dd")
                    val todayStart = (nowMs / 86_400_000L) * 86_400_000L
                    for (i in 29 downTo 0) {
                        val t = todayStart - i * 86_400_000L
                        val k = dayFmt.format(Date(t))
                        val lbl = lblFmt.format(Date(t))
                        seriesMap[k] = SeriesAcc(k, lbl, t)
                        seriesOrder.add(k)
                    }
                }
                else -> {
                    runMs = 24L * 3_600_000L
                    cutoffMs = nowMs - runMs
                    val hrFmt = utcFormat("yyyy-MM-dd'T'HH")
                    val lblFmt = utcFormat("HH:00")
                    val endHr = (nowMs / 3_600_000L) * 3_600_000L
                    for (i in 23 downTo 0) {
                        val t = endHr - i * 3_600_000L
                        val k = hrFmt.format(Date(t))
                        val lbl = lblFmt.format(Date(t))
                        seriesMap[k] = SeriesAcc(k, lbl, t)
                        seriesOrder.add(k)
                    }
                }
            }

            class EntityAcc(
                val id: String,
                val label: String,
                val provider: String,
                val pool: String,
            ) {
                var req = 0L
                var err = 0L
                var rl = 0L
                var inTok = 0L
                var uncachedIn = 0L
                var outTok = 0L
                var caTok = 0L
                var reasTok = 0L
                var totTok = 0L
                var cacheDenom = 0L
                var latSum = 0L
                var ttftSum = 0L
                var ttftCnt = 0L
                var tpsSum = 0.0
                var tpsCnt = 0L
                var tpsOut = 0L
                var tpsDur = 0L
                var prefillIn = 0L
                var prefillTtft = 0L
                var decodeOut = 0L
                var decodeMs = 0L
                var estCost = 0.0
                var cacheSav = 0.0
                var lastSeen = 0L
                var lastErr = ""
                val lats = ArrayList<Long>()
                val slotTps = HashMap<String, DoubleArray>() // [sum, cnt, outTok, durMs]
                val slotUptime = HashMap<String, IntArray>() // [ok, deg, err]
            }

            val modelMap = LinkedHashMap<String, EntityAcc>()
            val acctMap = LinkedHashMap<String, EntityAcc>()
            val seriesUptime = HashMap<String, IntArray>()
            var sumIn = 0L; var sumOut = 0L; var sumCa = 0L; var sumReas = 0L; var sumUncached = 0L; var sumTot = 0L; var sumCacheDenom = 0L
            var sumCost = 0.0; var sumCacheSav = 0.0
            var sumPrefillIn = 0L; var sumPrefillTtft = 0L; var sumDecodeOut = 0L; var sumDecodeMs = 0L
            var sumReq = 0L; var sumOk = 0L; var sumErr = 0L; var sumRl = 0L
            var latSum = 0L; var ttftSum = 0L; var ttftCnt = 0L
            var tpsSum = 0.0; var tpsCnt = 0L
            var tpsOutSum = 0L; var tpsDurSum = 0L
            val latSamples = ArrayList<Long>()
            val ctxHistCount = LongArray(5); val ctxHistTok = LongArray(5); val ctxHistTtft = LongArray(5)
            fun ctxBucketIndex(inTok: Long): Int = when {
                inTok < 16_000L -> 0
                inTok < 64_000L -> 1
                inTok < 256_000L -> 2
                inTok < 512_000L -> 3
                else -> 4
            }
            fun markUptime(arr: IntArray, okC: Long, errC: Long, rlC: Long, reqC: Long, latMs: Long, inTok: Long) {
                if (errC > rlC) arr[2] = 1
                if (rlC > 0L) arr[1] = 1
                if (okC > 0L) {
                    arr[0] = 1
                    if (latMs > 0L && reqC > 0L && deriveEntityStatus(okC + errC, errC, rlC, latMs / reqC, inTok / reqC, sloMode) == "degraded") {
                        arr[1] = 1
                    }
                }
            }
            fun uptimeCode(arr: IntArray?): Int =
                if (arr == null) 0
                else when { arr[2] == 1 -> 3; arr[1] == 1 -> 2; arr[0] == 1 -> 1; else -> 0 }
            fun recordCtxHist(inTok: Long, ttftMs: Long) {
                val bi = ctxBucketIndex(inTok)
                ctxHistCount[bi]++
                ctxHistTok[bi] += inTok
                if (ttftMs > 0L) ctxHistTtft[bi] += ttftMs
            }

            fun addAgg(
                slotKey: String, modelId: String, modelLabel: String, provider: String,
                accountId: String, accountLabel: String, pool: String,
                inT: Long, outT: Long, caT: Long, reasT: Long, uncInT: Long, totT: Long, cacheDenom: Long = 0L,
                reqC: Long, okC: Long, errC: Long, rlC: Long,
                latMs: Long, ttftMs: Long, ttftC: Long,
                tpsS: Double, tpsC: Long, tpsO: Long, tpsD: Long,
                prefillInT: Long, prefillTtftT: Long, decodeOutT: Long, decodeMsT: Long,
                costU: Double, cacheSavU: Double,
                lastErr: String, lastSeen: Long,
            ) {
                val effCacheDenom = if (cacheDenom > 0L) cacheDenom else (inT + caT)
                sumIn += inT; sumOut += outT; sumCa += caT; sumReas += reasT; sumUncached += uncInT; sumTot += totT
                sumCost = round6(sumCost + costU); sumCacheSav = round6(sumCacheSav + cacheSavU)
                sumCacheDenom += effCacheDenom
                sumReq += reqC; sumOk += okC; sumErr += errC; sumRl += rlC
                latSum += latMs; ttftSum += ttftMs; ttftCnt += ttftC
                sumPrefillIn += prefillInT; sumPrefillTtft += prefillTtftT
                sumDecodeOut += decodeOutT; sumDecodeMs += decodeMsT
                tpsSum += tpsS; tpsCnt += tpsC
                if (tpsO > 0L && tpsD > 0L) { tpsOutSum += tpsO; tpsDurSum += tpsD }
                markUptime(seriesUptime.getOrPut(slotKey) { IntArray(3) }, okC, errC, rlC, reqC, latMs, inT)

                seriesMap[slotKey]?.let { sp ->
                    sp.inTok += inT; sp.outTok += outT; sp.cacheTok += caT; sp.totTok += totT
                    sp.uncachedIn += uncInT; sp.reasTok += reasT; sp.rlCnt += rlC
                    sp.reqCnt += reqC; sp.errCnt += errC; sp.latSum += latMs
                    if (ttftC > 0L && ttftMs > 0L) { sp.ttftSum += ttftMs; sp.ttftCnt += ttftC }
                    sp.estCost = round6(sp.estCost + costU)
                    if (tpsC > 0L) { sp.tpsSum += tpsS; sp.tpsCnt += tpsC }
                    if (tpsO > 0L && tpsD > 0L) { sp.tpsOut += tpsO; sp.tpsDur += tpsD }
                }

                val ma = modelMap.getOrPut(modelId) { EntityAcc(modelId, modelLabel, provider, pool) }
                ma.req += reqC; ma.err += errC; ma.rl += rlC
                ma.inTok += inT; ma.uncachedIn += uncInT; ma.outTok += outT; ma.caTok += caT; ma.reasTok += reasT; ma.totTok += totT
                ma.cacheDenom += effCacheDenom; ma.latSum += latMs
                if (ttftC > 0L) { ma.ttftSum += ttftMs; ma.ttftCnt += ttftC }
                if (latMs > 0L && reqC > 0L) {
                    val avgL = latMs / reqC
                    for (k in 0 until minOf(reqC, 8L)) ma.lats.add(avgL)
                }
                ma.prefillIn += prefillInT; ma.prefillTtft += prefillTtftT
                ma.decodeOut += decodeOutT; ma.decodeMs += decodeMsT
                ma.estCost = round6(ma.estCost + costU); ma.cacheSav = round6(ma.cacheSav + cacheSavU)
                markUptime(ma.slotUptime.getOrPut(slotKey) { IntArray(3) }, okC, errC, rlC, reqC, latMs, inT)
                if (tpsC > 0L) {
                    ma.tpsSum += tpsS; ma.tpsCnt += tpsC
                    val st = ma.slotTps.getOrPut(slotKey) { DoubleArray(4) }
                    st[0] += tpsS; st[1] += tpsC.toDouble()
                }
                if (tpsO > 0L && tpsD > 0L) {
                    ma.tpsOut += tpsO; ma.tpsDur += tpsD
                    val st = ma.slotTps.getOrPut(slotKey) { DoubleArray(4) }
                    st[2] += tpsO.toDouble(); st[3] += tpsD.toDouble()
                }

                val aa = acctMap.getOrPut(accountId) { EntityAcc(accountId, accountLabel, provider, pool) }
                aa.req += reqC; aa.err += errC; aa.rl += rlC
                aa.inTok += inT; aa.uncachedIn += uncInT; aa.outTok += outT; aa.caTok += caT; aa.reasTok += reasT; aa.totTok += totT
                aa.cacheDenom += effCacheDenom; aa.latSum += latMs
                if (ttftC > 0L) { aa.ttftSum += ttftMs; aa.ttftCnt += ttftC }
                if (latMs > 0L && reqC > 0L) {
                    val avgL = latMs / reqC
                    for (k in 0 until minOf(reqC, 8L)) aa.lats.add(avgL)
                }
                aa.prefillIn += prefillInT; aa.prefillTtft += prefillTtftT
                aa.decodeOut += decodeOutT; aa.decodeMs += decodeMsT
                aa.estCost = round6(aa.estCost + costU); aa.cacheSav = round6(aa.cacheSav + cacheSavU)
                markUptime(aa.slotUptime.getOrPut(slotKey) { IntArray(3) }, okC, errC, rlC, reqC, latMs, inT)
                if (tpsC > 0L) {
                    aa.tpsSum += tpsS; aa.tpsCnt += tpsC
                    val st = aa.slotTps.getOrPut(slotKey) { DoubleArray(4) }
                    st[0] += tpsS; st[1] += tpsC.toDouble()
                }
                if (tpsO > 0L && tpsD > 0L) {
                    aa.tpsOut += tpsO; aa.tpsDur += tpsD
                    val st = aa.slotTps.getOrPut(slotKey) { DoubleArray(4) }
                    st[2] += tpsO.toDouble(); st[3] += tpsD.toDouble()
                }
                if (lastErr.isNotEmpty() && lastSeen >= aa.lastSeen) aa.lastErr = lastErr
                if (lastSeen > aa.lastSeen) aa.lastSeen = lastSeen
            }

            if (rng == "15m" || rng == "hour" || rng == "6h") {
                val slotMinFmt = utcFormat("HH:mm")
                val slot6hFmt = utcFormat("yyyy-MM-dd'T'HH:mm")
                for (r in allRecent) {
                    if (r.tsMs < cutoffMs) continue
                    if (!matchModel(r.modelId, r.modelLabel) ||
                        !matchAccount(r.accountId, r.accountLabel, r.pool) ||
                        !matchStatus(r.statusCategory)
                    ) continue
                    val slotKey = when (rng) {
                        "15m" -> slotMinFmt.format(Date((r.tsMs / 60_000L) * 60_000L))
                        "hour" -> slotMinFmt.format(Date((r.tsMs / 300_000L) * 300_000L))
                        else -> slot6hFmt.format(Date((r.tsMs / 1_800_000L) * 1_800_000L))
                    }
                    val rlC = if (r.statusCategory == "rate_limit") 1L else 0L
                    val errC = if (r.statusCategory == "error" || r.statusCategory == "rate_limit") 1L else 0L
                    val okC = if (errC == 0L) 1L else 0L
                    val effDur = if (r.tpsDurMs > 0L) {
                        r.tpsDurMs
                    } else if (r.streamMs >= MIN_STREAM_MS_FOR_TPS) {
                        r.streamMs
                    } else {
                        r.totalLatencyMs
                    }
                    val genOut = r.outputTokens + r.reasoningTokens.coerceAtLeast(0L)
                    val effOut = if (genOut > 0L && effDur > 0L) genOut else 0L
                    val recCacheDenom = if (r.promptIncludesCache) r.inputTokens else (r.inputTokens + r.cachedTokens)
                    val uncIn = computeUncachedInput(r.inputTokens, r.cachedTokens, r.promptIncludesCache)
                    val prefIn = if (r.inputTokens > 0L && r.ttftMs > 0L) r.inputTokens else 0L
                    val prefTtft = if (r.inputTokens > 0L && r.ttftMs > 0L) r.ttftMs else 0L
                    val decOut = if (r.decodeTokPerSec > 0.0 && !r.isShortBurst && r.streamMs >= MIN_STREAM_MS_FOR_TPS) genOut else 0L
                    val decMs = if (decOut > 0L) r.streamMs else 0L
                    val (cU, svU) = resolveRecordCost(r, priceOverrides)
                    addAgg(
                        slotKey, r.modelId, r.modelLabel, r.provider, r.accountId, r.accountLabel, r.pool,
                        r.inputTokens, r.outputTokens, r.cachedTokens, r.reasoningTokens, uncIn, r.totalTokens, recCacheDenom,
                        1L, okC, errC, rlC, r.totalLatencyMs, r.ttftMs, if (r.ttftMs > 0L) 1L else 0L,
                        r.tokPerSec, if (r.tokPerSec > 0.0) 1L else 0L,
                        effOut, if (effOut > 0L) effDur else 0L,
                        prefIn, prefTtft, decOut, decMs, cU, svU,
                        r.errorSnippet, r.tsMs,
                    )
                    latSamples.add(r.totalLatencyMs)
                    recordCtxHist(r.inputTokens, r.ttftMs)
                }
            } else {
                val src = if (rng == "month" || rng == "week") allDaily.values else allHourly.values
                data class StatusSlice(
                    val inT: Long,
                    val outT: Long,
                    val caT: Long,
                    val reas: Long,
                    val uncIn: Long,
                    val totT: Long,
                    val req: Long,
                    val ok: Long,
                    val err: Long,
                    val rl: Long,
                    val lat: Long,
                    val ttft: Long,
                    val tc: Long,
                    val tpsS: Double,
                    val tpsC: Long,
                    val tpsO: Long,
                    val tpsD: Long,
                    val prefIn: Long,
                    val prefTtft: Long,
                    val decOut: Long,
                    val decMs: Long,
                    val cost: Double,
                    val sav: Double,
                )

                fun extractBracketStatus(bucket: Bucket): StatusSlice? {
                    val isOkOnly = bucket.requestCount > 0L && bucket.okCount == bucket.requestCount
                    val isErrOnly = bucket.requestCount > 0L && bucket.errorCount == bucket.requestCount
                    val isRlOnly = bucket.requestCount > 0L && bucket.rateLimitCount == bucket.requestCount
                    val (cU, svU) = resolveBucketCost(bucket, priceOverrides)
                    return when (statusFilter) {
                        "ok", "degraded" -> if (isOkOnly) {
                            StatusSlice(
                                bucket.inputTokens, bucket.outputTokens, bucket.cachedTokens, bucket.reasoningTokens, bucket.uncachedInput, bucket.totalTokens,
                                bucket.okCount, bucket.okCount, 0L, 0L,
                                bucket.latencySumMs, bucket.ttftSumMs, bucket.ttftCount,
                                bucket.tokPerSecSum, bucket.tokPerSecCount, bucket.tpsOutputTokens, bucket.tpsDurationMs,
                                bucket.prefillInTok, bucket.prefillTtftMs, bucket.decodeOutTok, bucket.decodeStreamMs, cU, svU,
                            )
                        } else null
                        "error" -> if (isErrOnly) {
                            StatusSlice(
                                bucket.inputTokens, bucket.outputTokens, bucket.cachedTokens, bucket.reasoningTokens, bucket.uncachedInput, bucket.totalTokens,
                                bucket.errorCount, 0L, bucket.errorCount, bucket.rateLimitCount,
                                bucket.latencySumMs, bucket.ttftSumMs, bucket.ttftCount,
                                bucket.tokPerSecSum, bucket.tokPerSecCount, bucket.tpsOutputTokens, bucket.tpsDurationMs,
                                bucket.prefillInTok, bucket.prefillTtftMs, bucket.decodeOutTok, bucket.decodeStreamMs, cU, svU,
                            )
                        } else null
                        "rate_limit" -> if (isRlOnly) {
                            StatusSlice(
                                bucket.inputTokens, bucket.outputTokens, bucket.cachedTokens, bucket.reasoningTokens, bucket.uncachedInput, bucket.totalTokens,
                                bucket.rateLimitCount, 0L, bucket.rateLimitCount, bucket.rateLimitCount,
                                bucket.latencySumMs, bucket.ttftSumMs, bucket.ttftCount,
                                bucket.tokPerSecSum, bucket.tokPerSecCount, bucket.tpsOutputTokens, bucket.tpsDurationMs,
                                bucket.prefillInTok, bucket.prefillTtftMs, bucket.decodeOutTok, bucket.decodeStreamMs, cU, svU,
                            )
                        } else null
                        else -> null
                    }
                }

                fun statsToSlice(st: StatusBucketStats, catKey: String, modelId: String, pool: String): StatusSlice {
                    val req = st.requestCount
                    val ok = if (catKey == "ok" || catKey == "degraded") req else 0L
                    val err = if (catKey == "error" || catKey == "rate_limit") req else 0L
                    val rl = if (catKey == "rate_limit") req else 0L
                    val rate = if (priceOverrides != null) lookupModelPrice(modelId, pool, priceOverrides) else null
                    val cU = if (rate != null) computeFinOpsWithRate(st.inputTokens, st.outputTokens, st.cachedTokens, st.reasoningTokens, false, rate).first else st.estCostUsd
                    val svU = if (rate != null) computeFinOpsWithRate(st.inputTokens, st.outputTokens, st.cachedTokens, st.reasoningTokens, false, rate).second else st.cacheSavingsUsd
                    return StatusSlice(
                        st.inputTokens, st.outputTokens, st.cachedTokens, st.reasoningTokens, st.uncachedInput, st.totalTokens,
                        req, ok, err, rl,
                        st.latencySumMs, st.ttftSumMs, st.ttftCount,
                        st.tokPerSecSum, st.tokPerSecCount, st.tpsOutputTokens, st.tpsDurationMs,
                        st.prefillInTok, st.prefillTtftMs, st.decodeOutTok, st.decodeStreamMs, cU, svU,
                    )
                }

                for (b in src) {
                    if (b.tsMs < cutoffMs) continue
                    if (!matchModel(b.modelId, b.modelLabel) || !matchAccount(b.accountId, b.accountLabel, b.pool)) continue
                    if (statusFilter.isEmpty()) {
                        val (cU, svU) = resolveBucketCost(b, priceOverrides)
                        addAgg(
                            b.bucketKey, b.modelId, b.modelLabel, b.provider, b.accountId, b.accountLabel, b.pool,
                            b.inputTokens, b.outputTokens, b.cachedTokens, b.reasoningTokens, b.uncachedInput, b.totalTokens, b.cacheInputDenom,
                            b.requestCount, b.okCount, b.errorCount, b.rateLimitCount,
                            b.latencySumMs, b.ttftSumMs, b.ttftCount, b.tokPerSecSum, b.tokPerSecCount,
                            b.tpsOutputTokens, b.tpsDurationMs,
                            b.prefillInTok, b.prefillTtftMs, b.decodeOutTok, b.decodeStreamMs, cU, svU,
                            b.lastError, b.lastSeenMs,
                        )
                    } else if (b.statusStats.isNotEmpty()) {
                        val cats = when (statusFilter) {
                            "ok" -> listOf("ok", "degraded")
                            "degraded" -> listOf("degraded")
                            "error" -> listOf("error", "rate_limit")
                            "rate_limit" -> listOf("rate_limit")
                            else -> emptyList()
                        }
                        for (catKey in cats) {
                            val st = b.statusStats[catKey] ?: continue
                            if (st.requestCount <= 0L) continue
                            val sl = statsToSlice(st, catKey, b.modelId, b.pool)
                            addAgg(
                                b.bucketKey, b.modelId, b.modelLabel, b.provider, b.accountId, b.accountLabel, b.pool,
                                sl.inT, sl.outT, sl.caT, sl.reas, sl.uncIn, sl.totT, st.cacheInputDenom,
                                sl.req, sl.ok, sl.err, sl.rl,
                                sl.lat, sl.ttft, sl.tc, sl.tpsS, sl.tpsC,
                                sl.tpsO, sl.tpsD,
                                sl.prefIn, sl.prefTtft, sl.decOut, sl.decMs, sl.cost, sl.sav,
                                b.lastError, b.lastSeenMs,
                            )
                        }
                    } else {
                        val sl = extractBracketStatus(b) ?: continue
                        addAgg(
                            b.bucketKey, b.modelId, b.modelLabel, b.provider, b.accountId, b.accountLabel, b.pool,
                            sl.inT, sl.outT, sl.caT, sl.reas, sl.uncIn, sl.totT, b.cacheInputDenom,
                            sl.req, sl.ok, sl.err, sl.rl,
                            sl.lat, sl.ttft, sl.tc, sl.tpsS, sl.tpsC,
                            sl.tpsO, sl.tpsD,
                            sl.prefIn, sl.prefTtft, sl.decOut, sl.decMs, sl.cost, sl.sav,
                            b.lastError, b.lastSeenMs,
                        )
                    }
                }
                for (r in allRecent) {
                    if (r.tsMs >= cutoffMs &&
                        matchModel(r.modelId, r.modelLabel) &&
                        matchAccount(r.accountId, r.accountLabel, r.pool) &&
                        matchStatus(r.statusCategory)
                    ) {
                        latSamples.add(r.totalLatencyMs)
                        recordCtxHist(r.inputTokens, r.ttftMs)
                        modelMap[r.modelId]?.lats?.let { if (r.totalLatencyMs > 0L) it.add(r.totalLatencyMs) }
                        acctMap[r.accountId]?.lats?.let { if (r.totalLatencyMs > 0L) it.add(r.totalLatencyMs) }
                    }
                }
            }

            // Series JSON
            val seriesArr = JSONArray()
            for (k in seriesOrder) {
                val sp = seriesMap[k] ?: continue
                seriesArr.put(
                    JSONObject()
                        .put("key", sp.key)
                        .put("label", sp.label)
                        .put("tsMs", sp.tsMs)
                        .put("inputTokens", sp.inTok)
                        .put("uncachedInputTokens", sp.uncachedIn)
                        .put("outputTokens", sp.outTok)
                        .put("cachedTokens", sp.cacheTok)
                        .put("reasoningTokens", sp.reasTok)
                        .put("totalTokens", sp.totTok)
                        .put("requestCount", sp.reqCnt)
                        .put("errorCount", sp.errCnt)
                        .put("rateLimitCount", sp.rlCnt)
                        .put("avgLatencyMs", if (sp.reqCnt > 0L) sp.latSum / sp.reqCnt else 0L)
                        .put("ttftMs", if (sp.ttftCnt > 0L) sp.ttftSum / sp.ttftCnt else 0L)
                        .put("tokPerSec", computeWeightedTps(sp.tpsOut, sp.tpsDur, sp.outTok, sp.latSum, sp.tpsSum, sp.tpsCnt))
                        .put("estCostUsd", round6(sp.estCost)),
                )
            }

            // Models breakdown JSON
            val modelsArr = JSONArray()
            modelMap.values.sortedByDescending { it.totTok }.forEach { ma ->
                val avgLat = if (ma.req > 0L) ma.latSum / ma.req else 0L
                val tps = computeWeightedTps(ma.tpsOut, ma.tpsDur, ma.outTok, ma.latSum, ma.tpsSum, ma.tpsCnt)
                val cacheHit = if (ma.cacheDenom > 0L) round1(min(100.0, ma.caTok * 100.0 / ma.cacheDenom.toDouble())) else 0.0
                val stArr = JSONArray()
                for (sk in seriesOrder) {
                    val p = ma.slotTps[sk]
                    val slotTps = if (p == null) {
                        0.0
                    } else if (p[3] > 0.0 && p[2] > 0.0) {
                        round1(p[2] / (p[3] / 1000.0))
                    } else if (p[1] > 0.0) {
                        round1(p[0] / p[1])
                    } else {
                        0.0
                    }
                    stArr.put(slotTps)
                }
                val upArr = JSONArray()
                for (sk in seriesOrder) upArr.put(uptimeCode(ma.slotUptime[sk]))
                val maAvgIn = if (ma.req > 0L) ma.inTok / ma.req else 0L
                val maDecTps = if (ma.decodeOut > 0L && ma.decodeMs >= MIN_STREAM_MS_FOR_TPS) round1(ma.decodeOut.toDouble() / (ma.decodeMs.toDouble() / 1000.0)) else 0.0
                val maPrefTps = if (ma.prefillIn > 0L && ma.prefillTtft > 0L) round1(ma.prefillIn.toDouble() / (ma.prefillTtft.toDouble() / 1000.0)) else 0.0
                val maSortedLats = ma.lats.sorted()
                val maTtft = if (ma.ttftCnt > 0L) ma.ttftSum / ma.ttftCnt else 0L
                modelsArr.put(
                    JSONObject()
                        .put("modelId", ma.id)
                        .put("modelLabel", ma.label)
                        .put("provider", ma.provider)
                        .put("pool", ma.pool)
                        .put("requestCount", ma.req)
                        .put("errorCount", ma.err)
                        .put("inputTokens", ma.inTok)
                        .put("uncachedInputTokens", ma.uncachedIn)
                        .put("outputTokens", ma.outTok)
                        .put("cachedTokens", ma.caTok)
                        .put("reasoningTokens", ma.reasTok)
                        .put("totalTokens", ma.totTok)
                        .put("cacheHitRate", cacheHit)
                        .put("avgLatencyMs", avgLat)
                        .put("ttftMs", maTtft)
                        .put("p50Ms", if (maSortedLats.isNotEmpty()) percentile(maSortedLats, 0.50) else avgLat)
                        .put("p95Ms", if (maSortedLats.isNotEmpty()) percentile(maSortedLats, 0.95) else 0L)
                        .put("p99Ms", if (maSortedLats.isNotEmpty()) percentile(maSortedLats, 0.99) else 0L)
                        .put("tokPerSec", tps)
                        .put("decodeTokPerSec", maDecTps)
                        .put("prefillTokPerSec", maPrefTps)
                        .put("estCostUsd", round6(ma.estCost))
                        .put("cacheSavingsUsd", round6(ma.cacheSav))
                        .put("efficiencyScore", computeEfficiencyScore(ma.req, ma.err, cacheHit, if (maDecTps > 0.0) maDecTps else tps, avgLat, maAvgIn, sloMode))
                        .put("status", deriveEntityStatus(ma.req, ma.err, ma.rl, avgLat, maAvgIn, sloMode))
                        .put("uptimeSlots", upArr)
                        .put("seriesTps", stArr),
                )
            }

            // Accounts breakdown JSON
            val acctsArr = JSONArray()
            acctMap.values.sortedByDescending { it.totTok }.forEach { aa ->
                val avgLat = if (aa.req > 0L) aa.latSum / aa.req else 0L
                val tps = computeWeightedTps(aa.tpsOut, aa.tpsDur, aa.outTok, aa.latSum, aa.tpsSum, aa.tpsCnt)
                val cacheHit = if (aa.cacheDenom > 0L) round1(min(100.0, aa.caTok * 100.0 / aa.cacheDenom.toDouble())) else 0.0
                val stArr = JSONArray()
                for (sk in seriesOrder) {
                    val p = aa.slotTps[sk]
                    val slotTps = if (p == null) {
                        0.0
                    } else if (p[3] > 0.0 && p[2] > 0.0) {
                        round1(p[2] / (p[3] / 1000.0))
                    } else if (p[1] > 0.0) {
                        round1(p[0] / p[1])
                    } else {
                        0.0
                    }
                    stArr.put(slotTps)
                }
                val upArr = JSONArray()
                for (sk in seriesOrder) upArr.put(uptimeCode(aa.slotUptime[sk]))
                val aaAvgIn = if (aa.req > 0L) aa.inTok / aa.req else 0L
                val aaDecTps = if (aa.decodeOut > 0L && aa.decodeMs >= MIN_STREAM_MS_FOR_TPS) round1(aa.decodeOut.toDouble() / (aa.decodeMs.toDouble() / 1000.0)) else 0.0
                val aaPrefTps = if (aa.prefillIn > 0L && aa.prefillTtft > 0L) round1(aa.prefillIn.toDouble() / (aa.prefillTtft.toDouble() / 1000.0)) else 0.0
                val aaSortedLats = aa.lats.sorted()
                val aaTtft = if (aa.ttftCnt > 0L) aa.ttftSum / aa.ttftCnt else 0L
                val obj = JSONObject()
                    .put("accountId", aa.id)
                    .put("accountLabel", aa.label)
                    .put("pool", aa.pool)
                    .put("provider", aa.provider)
                    .put("requestCount", aa.req)
                    .put("errorCount", aa.err)
                    .put("rateLimitCount", aa.rl)
                    .put("inputTokens", aa.inTok)
                    .put("uncachedInputTokens", aa.uncachedIn)
                    .put("outputTokens", aa.outTok)
                    .put("cachedTokens", aa.caTok)
                    .put("reasoningTokens", aa.reasTok)
                    .put("totalTokens", aa.totTok)
                    .put("cacheHitRate", cacheHit)
                    .put("avgLatencyMs", avgLat)
                    .put("ttftMs", aaTtft)
                    .put("p50Ms", if (aaSortedLats.isNotEmpty()) percentile(aaSortedLats, 0.50) else avgLat)
                    .put("p95Ms", if (aaSortedLats.isNotEmpty()) percentile(aaSortedLats, 0.95) else 0L)
                    .put("p99Ms", if (aaSortedLats.isNotEmpty()) percentile(aaSortedLats, 0.99) else 0L)
                    .put("tokPerSec", tps)
                    .put("decodeTokPerSec", aaDecTps)
                    .put("prefillTokPerSec", aaPrefTps)
                    .put("estCostUsd", round6(aa.estCost))
                    .put("cacheSavingsUsd", round6(aa.cacheSav))
                    .put("efficiencyScore", computeEfficiencyScore(aa.req, aa.err, cacheHit, if (aaDecTps > 0.0) aaDecTps else tps, avgLat, aaAvgIn, sloMode))
                    .put("status", deriveEntityStatus(aa.req, aa.err, aa.rl, avgLat, aaAvgIn, sloMode))
                    .put("lastSeenMs", aa.lastSeen)
                    .put("uptimeSlots", upArr)
                    .put("seriesTps", stArr)
                if (aa.lastErr.isNotEmpty()) obj.put("lastError", aa.lastErr)
                acctsArr.put(obj)
            }

            // Recent feed JSON
            val recentArr = JSONArray()
            for (r in allRecent) {
                if (r.tsMs < cutoffMs) continue
                if (!matchModel(r.modelId, r.modelLabel) ||
                    !matchAccount(r.accountId, r.accountLabel, r.pool) ||
                    !matchStatus(r.statusCategory)
                ) continue
                val obj = JSONObject()
                    .put("id", r.id)
                    .put("tsMs", r.tsMs)
                    .put("modelId", r.modelId)
                    .put("modelLabel", r.modelLabel)
                    .put("provider", r.provider)
                    .put("accountId", r.accountId)
                    .put("accountLabel", r.accountLabel)
                    .put("pool", r.pool)
                    .put("isHybrid", r.isHybrid)
                    .put("status", r.status)
                    .put("statusCategory", r.statusCategory)
                    .put("inputTokens", r.inputTokens)
                    .put("outputTokens", r.outputTokens)
                    .put("cachedTokens", r.cachedTokens)
                    .put("totalTokens", r.totalTokens)
                    .put("dnsAuthMs", r.dnsAuthMs)
                    .put("ttftMs", r.ttftMs)
                    .put("streamMs", r.streamMs)
                    .put("totalLatencyMs", r.totalLatencyMs)
                    .put("tokPerSec", r.tokPerSec)
                    .put("retryCount", r.retryCount)
                if (r.reasoningTokens > 0L) obj.put("reasoningTokens", r.reasoningTokens)
                if (r.promptIncludesCache) obj.put("promptIncludesCache", true)
                if (r.uploadQueueMs > 0L) obj.put("uploadQueueMs", r.uploadQueueMs)
                if (r.thinkingMs > 0L) obj.put("thinkingMs", r.thinkingMs)
                if (r.decodeTokPerSec > 0.0) obj.put("decodeTokPerSec", r.decodeTokPerSec)
                if (r.prefillTokPerSec > 0.0) obj.put("prefillTokPerSec", r.prefillTokPerSec)
                if (r.itlMs > 0.0) obj.put("itlMs", r.itlMs)
                if (r.isShortBurst) obj.put("isShortBurst", true)
                if (r.finishReason.isNotEmpty()) obj.put("finishReason", r.finishReason)
                if (r.estCostUsd > 0.0) obj.put("estCostUsd", r.estCostUsd)
                if (r.cacheSavingsUsd > 0.0) obj.put("cacheSavingsUsd", r.cacheSavingsUsd)
                if (r.errorKind.isNotEmpty()) obj.put("errorKind", r.errorKind)
                if (r.errorSnippet.isNotEmpty()) obj.put("errorSnippet", r.errorSnippet)
                recentArr.put(obj)
                if (recentArr.length() >= recentLimit) break
            }

            // 30-day heatmap JSON
            val dayReqs = HashMap<String, Long>()
            val dayToks = HashMap<String, Long>()
            val dayErrs = HashMap<String, Long>()
            val dayCost = HashMap<String, Double>()
            var maxDayReq = 0L
            for (b in allDaily.values) {
                if (!matchModel(b.modelId, b.modelLabel) || !matchAccount(b.accountId, b.accountLabel, b.pool)) continue
                var effReq = 0L
                var effTok = 0L
                var effErr = 0L
                var effCost = 0.0
                if (statusFilter.isEmpty()) {
                    effReq = b.requestCount
                    effTok = b.totalTokens
                    effErr = b.errorCount
                    effCost = resolveBucketCost(b, priceOverrides).first
                } else if (b.statusStats.isNotEmpty()) {
                    val cats = when (statusFilter) {
                        "ok" -> listOf("ok", "degraded")
                        "degraded" -> listOf("degraded")
                        "error" -> listOf("error", "rate_limit")
                        "rate_limit" -> listOf("rate_limit")
                        else -> emptyList()
                    }
                    for (ck in cats) {
                        b.statusStats[ck]?.let { st ->
                            effReq += st.requestCount
                            effTok += st.totalTokens
                            effCost += resolveStatsCost(st, b.modelId, b.pool, priceOverrides).first
                            if (ck == "error" || ck == "rate_limit") effErr += st.requestCount
                        }
                    }
                } else {
                    val matchedReq = bucketMatchesStatusFilter(b, statusFilter)
                    if (matchedReq != null) {
                        effReq = matchedReq
                        effTok = b.totalTokens
                        effCost = resolveBucketCost(b, priceOverrides).first
                        if (statusFilter == "error" || statusFilter == "rate_limit") effErr = matchedReq
                    }
                }
                if (effReq <= 0L && effTok <= 0L) continue
                val rc = (dayReqs[b.bucketKey] ?: 0L) + effReq
                dayReqs[b.bucketKey] = rc
                dayToks[b.bucketKey] = (dayToks[b.bucketKey] ?: 0L) + effTok
                dayErrs[b.bucketKey] = (dayErrs[b.bucketKey] ?: 0L) + effErr
                dayCost[b.bucketKey] = round6((dayCost[b.bucketKey] ?: 0.0) + effCost)
                if (rc > maxDayReq) maxDayReq = rc
            }
            val heatArr = JSONArray()
            val hmFmt = utcFormat("yyyy-MM-dd")
            val todayStart = (nowMs / 86_400_000L) * 86_400_000L
            for (i in 29 downTo 0) {
                val dk = hmFmt.format(Date(todayStart - i * 86_400_000L))
                val rc = dayReqs[dk] ?: 0L
                val lvl = if (rc > 0L && maxDayReq > 0L) {
                    val ratio = rc.toDouble() / maxDayReq.toDouble()
                    when {
                        ratio >= 0.75 -> 4
                        ratio >= 0.50 -> 3
                        ratio >= 0.25 -> 2
                        else -> 1
                    }
                } else 0
                heatArr.put(
                    JSONObject()
                        .put("date", dk)
                        .put("requestCount", rc)
                        .put("totalTokens", dayToks[dk] ?: 0L)
                        .put("errorCount", dayErrs[dk] ?: 0L)
                        .put("estCostUsd", dayCost[dk] ?: 0.0)
                        .put("level", lvl),
                )
            }

            // Context histogram JSON
            val ctxLabels = arrayOf("<16K", "16K–64K", "64K–256K", "256K–512K", "512K+")
            val ctxMins = longArrayOf(0L, 16_000L, 64_000L, 256_000L, 512_000L)
            val ctxMaxs = longArrayOf(16_000L, 64_000L, 256_000L, 512_000L, 0L)
            val ctxHistArr = JSONArray()
            for (i in 0 until 5) {
                ctxHistArr.put(
                    JSONObject()
                        .put("label", ctxLabels[i]).put("minTok", ctxMins[i]).put("maxTok", ctxMaxs[i])
                        .put("count", ctxHistCount[i]).put("tokens", ctxHistTok[i])
                        .put("avgTtftMs", if (ctxHistCount[i] > 0L) ctxHistTtft[i] / ctxHistCount[i] else 0L),
                )
            }

            // Uptime slots JSON
            val globalUptimeArr = JSONArray()
            for (sk in seriesOrder) globalUptimeArr.put(uptimeCode(seriesUptime[sk]))

            // 7x24 punchcard JSON
            val pcMap = HashMap<Int, JSONObject>()
            for (b in allHourly.values) {
                if (b.tsMs < cutoffMs) continue
                if (!matchModel(b.modelId, b.modelLabel) || !matchAccount(b.accountId, b.accountLabel, b.pool)) continue
                val dc = java.util.Calendar.getInstance(TimeZone.getTimeZone("UTC")).apply { timeInMillis = b.tsMs }
                val dow = dc.get(Calendar.DAY_OF_WEEK) - 1 // 0=Sun..6=Sat
                val hr = dc.get(Calendar.HOUR_OF_DAY)
                val k = dow * 100 + hr
                val c = pcMap.getOrPut(k) {
                    JSONObject().put("dow", dow).put("hour", hr).put("requestCount", 0L).put("totalTokens", 0L).put("rateLimitCount", 0L).put("errorCount", 0L)
                }
                c.put("requestCount", c.getLong("requestCount") + b.requestCount)
                c.put("totalTokens", c.getLong("totalTokens") + b.totalTokens)
                c.put("rateLimitCount", c.getLong("rateLimitCount") + b.rateLimitCount)
                c.put("errorCount", c.getLong("errorCount") + b.errorCount)
            }
            val punchArr = JSONArray()
            pcMap.toSortedMap().values.forEach { punchArr.put(it) }

            // Error taxonomy JSON
            var taxServer5xx = 0L; var taxAuth = 0L; var taxNetwork = 0L; var taxClient4xx = 0L; var taxAborted = 0L
            for (r in allRecent) {
                if (r.tsMs < cutoffMs) continue
                if (!matchModel(r.modelId, r.modelLabel) || !matchAccount(r.accountId, r.accountLabel, r.pool) || !matchStatus(r.statusCategory)) continue
                when (r.errorKind) {
                    "server_5xx" -> taxServer5xx++
                    "auth" -> taxAuth++
                    "network" -> taxNetwork++
                    "client_4xx" -> taxClient4xx++
                    "aborted" -> taxAborted++
                }
            }
            val errTaxObj = JSONObject()
                .put("rateLimit", sumRl).put("server5xx", taxServer5xx).put("auth", taxAuth)
                .put("network", taxNetwork).put("client4xx", taxClient4xx).put("aborted", taxAborted)

            val avgLat = if (sumReq > 0L) latSum / sumReq else 0L
            val avgPromptTok = if (sumReq > 0L) sumIn / sumReq else 0L
            val successRate = if (sumReq > 0L) round1(sumOk * 100.0 / sumReq.toDouble()) else 100.0
            val cacheHitRate = if (sumCacheDenom > 0L) {
                round1(min(100.0, sumCa * 100.0 / sumCacheDenom.toDouble()))
            } else {
                0.0
            }
            val avgTtft = if (ttftCnt > 0L) ttftSum / ttftCnt else 0L
            val avgTps = computeWeightedTps(tpsOutSum, tpsDurSum, sumOut, latSum, tpsSum, tpsCnt)
            val decodeTps = if (sumDecodeOut > 0L && sumDecodeMs >= MIN_STREAM_MS_FOR_TPS) round1(sumDecodeOut.toDouble() / (sumDecodeMs.toDouble() / 1000.0)) else 0.0
            val prefillTps = if (sumPrefillIn > 0L && sumPrefillTtft > 0L) round1(sumPrefillIn.toDouble() / (sumPrefillTtft.toDouble() / 1000.0)) else 0.0
            val itlMs = if (sumDecodeOut > 0L && sumDecodeMs >= MIN_STREAM_MS_FOR_TPS) round1(sumDecodeMs.toDouble() / sumDecodeOut.toDouble()) else 0.0
            val prefillSavedMs = if (prefillTps > 0.0 && sumCa > 0L) ((sumCa.toDouble() / prefillTps) * 1000.0).roundToLong() else 0L
            latSamples.sort()
            val hasLatSamples = latSamples.isNotEmpty()
            val p50 = if (hasLatSamples) percentile(latSamples, 0.50) else avgLat
            val p95 = if (hasLatSamples) percentile(latSamples, 0.95) else 0L
            val p99 = if (hasLatSamples) percentile(latSamples, 0.99) else 0L
            val serviceStatus = deriveEntityStatus(sumReq, sumErr, sumRl, avgLat, avgPromptTok, sloMode)
            val deltaObj = computePeriodDelta(rng, cutoffMs, runMs, allHourly, deriveTps = decodeTps, curLat = avgLat, curOut = sumOut + sumReas, curCachePct = cacheHitRate)
            val insightsArr = buildInsights(
                sumReq, sumErr, sumRl, cacheHitRate, avgPromptTok, sloMode,
                modelsJson = modelsArr, ctxHistCount = ctxHistCount, sumDecodeTps = decodeTps, lessThanTps = avgTps,
            )

            val localStreams = activeStreams.get()
            val sidecarStreams = sidecar?.activeStreams?.coerceAtLeast(0) ?: 0
            val streams = localStreams + sidecarStreams
            val sidecarTps = sidecar?.liveTokPerSec?.takeIf { it.isFinite() && it >= 0.0 } ?: 0.0
            val localTps = if (localStreams > 0 && liveTokPerSec > 0.0) liveTokPerSec else 0.0
            val effectiveLiveTps = if (sidecarStreams > 0 && localStreams > 0) {
                if (localTps > 0.0 && sidecarTps > 0.0) round1(localTps + sidecarTps)
                else maxOf(localTps, sidecarTps)
            } else if (sidecarStreams > 0 && sidecarTps > 0.0) {
                sidecarTps
            } else if (localStreams > 0 && localTps > 0.0) {
                localTps
            } else {
                0.0
            }
            val liveStatus = when {
                streams > 0 -> "streaming"
                serviceStatus == "error" -> "error"
                serviceStatus == "degraded" -> "degraded"
                else -> "ok"
            }

            val filterModels = JSONArray()
            modelOptMap.values.sortedBy { it.optString("label").lowercase(Locale.US) }.forEach { filterModels.put(it) }
            val filterAccts = JSONArray()
            acctOptMap.values.sortedBy { it.optString("label").lowercase(Locale.US) }.forEach { filterAccts.put(it) }

            return JSONObject()
                .put("ok", true)
                .put("range", rng)
                .put("generatedAtMs", nowMs)
                .put(
                    "live",
                    JSONObject()
                        .put("activeStreams", streams)
                        .put("liveTokPerSec", effectiveLiveTps)
                        .put("status", liveStatus),
                )
                .put(
                    "summary",
                    JSONObject()
                        .put("tokPerSec", avgTps)
                        .put("decodeTokPerSec", decodeTps)
                        .put("prefillTokPerSec", prefillTps)
                        .put("itlMs", itlMs)
                        .put("inputTokens", sumIn)
                        .put("uncachedInputTokens", sumUncached)
                        .put("outputTokens", sumOut)
                        .put("cachedTokens", sumCa)
                        .put("reasoningTokens", sumReas)
                        .put("totalTokens", sumTot)
                        .put("estCostUsd", round6(sumCost))
                        .put("cacheSavingsUsd", round6(sumCacheSav))
                        .put("prefillSavedMs", prefillSavedMs)
                        .put("requestCount", sumReq)
                        .put("okCount", sumOk)
                        .put("errorCount", sumErr)
                        .put("rateLimitCount", sumRl)
                        .put("successRate", successRate)
                        .put("cacheHitRate", cacheHitRate)
                        .put("avgLatencyMs", avgLat)
                        .put("avgPromptTokens", avgPromptTok)
                        .put("ttftMs", avgTtft)
                        .put("p50Ms", p50)
                        .put("p95Ms", p95)
                        .put("p99Ms", p99)
                        .put("latencySampleCount", latSamples.size)
                        .put("p95Estimated", false)
                        .put("sloMode", sloMode)
                        .put("delta", deltaObj)
                        .put("serviceStatus", serviceStatus),
                )
                .put("filters", JSONObject().put("models", filterModels).put("accounts", filterAccts))
                .put("series", seriesArr)
                .put("heatmap", heatArr)
                .put("contextHistogram", ctxHistArr)
                .put("punchcard", punchArr)
                .put("errorTaxonomy", errTaxObj)
                .put("uptimeSlots", globalUptimeArr)
                .put("insights", insightsArr)
                .put("recent", recentArr)
                .put("models", modelsArr)
                .put("accounts", acctsArr)
                .toString()
        }
    }

    /** Transparent OutputStream wrapper that observes TTFT (first SSE token), usageMetadata, and status. */
    class CaptureOutputStream @JvmOverloads constructor(
        private val delegate: OutputStream,
        private val isStream: Boolean,
        startMsOverride: Long = 0L,
    ) : OutputStream() {
        val startMs: Long = if (startMsOverride > 0L) startMsOverride else System.currentTimeMillis()
        @Volatile var firstTokenMs: Long = 0L
        @Volatile var firstThinkingMs: Long = 0L
        @Volatile var firstVisibleMs: Long = 0L
        var finishReason: String = ""
        var inputTokens: Long = 0L
        var outputTokens: Long = 0L
        var cachedTokens: Long = 0L
        var totalTokens: Long = 0L
        var reasoningTokens: Long = 0L
        var promptIncludesCache: Boolean = false
        var modelVersion: String = ""
        private var streamedContentChars: Long = 0L
        private val endStream: (() -> Unit)? = if (isStream) beginStream() else null
        private val lineBuf = ByteArrayOutputStream(2048)
        private val jsonBuf = ByteArrayOutputStream(4096)
        private var jsonTruncatedLogged = false
        private var finished = false

        override fun write(b: Int) {
            observe(byteArrayOf(b.toByte()), 0, 1)
            delegate.write(b)
        }

        override fun write(b: ByteArray, off: Int, len: Int) {
            if (len > 0) observe(b, off, len)
            delegate.write(b, off, len)
        }

        override fun flush() {
            delegate.flush()
        }

        override fun close() {
            endStream?.invoke()
            delegate.close()
        }

        /** Observe already-decoded payload bytes (un-chunked SSE or gunzipped JSON) without forwarding. */
        fun observeRaw(buf: ByteArray, off: Int = 0, len: Int = buf.size) {
            if (len > 0 && off >= 0 && off + len <= buf.size) {
                observe(buf, off, len)
            }
        }

        /** Marks stream as completed cleanly if needed; preserved for compatibility. */
        fun markFirstTokenNowIfUnset() {
            if (firstTokenMs == 0L) {
                firstTokenMs = System.currentTimeMillis()
            }
        }

        private fun observe(buf: ByteArray, off: Int, len: Int) {
            try {
                if (isStream) {
                    for (i in off until off + len) {
                        val c = buf[i].toInt() and 0xFF
                        if (c == '\n'.code) {
                            val line = lineBuf.toString("UTF-8")
                            lineBuf.reset()
                            parseSseLine(line)
                        } else if (lineBuf.size() < 131_072) {
                            lineBuf.write(c)
                        }
                    }
                } else if (jsonBuf.size() < MAX_JSON_CAPTURE_BYTES) {
                    val rem = MAX_JSON_CAPTURE_BYTES - jsonBuf.size()
                    jsonBuf.write(buf, off, minOf(len, rem))
                    if (len > rem && !jsonTruncatedLogged) {
                        jsonTruncatedLogged = true
                        logWarn("Non-streaming response exceeded 4 MiB capture cap; token usage may be incomplete")
                    }
                } else if (!jsonTruncatedLogged) {
                    jsonTruncatedLogged = true
                    logWarn("Non-streaming response exceeded 4 MiB capture cap; token usage may be incomplete")
                }
            } catch (_: Exception) {
            }
        }

        private fun parseSseLine(raw: String) {
            val trimmed = raw.trim()
            if (!trimmed.startsWith("data:")) return
            val payload = trimmed.substring(5).trim()
            if (payload.isEmpty() || payload == "[DONE]") return
            parseJsonPayload(payload, markFirstToken = true)
            if (firstTokenMs > 0L) {
                val elapsedMs = System.currentTimeMillis() - firstTokenMs
                if (elapsedMs >= MIN_STREAM_MS_FOR_TPS) {
                    val liveOut = if (outputTokens + reasoningTokens > 0L) {
                        (outputTokens + reasoningTokens).toDouble()
                    } else if (streamedContentChars > 0L) {
                        maxOf(1.0, streamedContentChars / 4.0)
                    } else {
                        0.0
                    }
                    if (liveOut > 0.0) {
                        updateLiveTps(liveOut / (elapsedMs.toDouble() / 1000.0))
                    }
                }
            }
        }

        private fun hasTokenContent(root: JSONObject, target: JSONObject): Boolean {
            target.optJSONArray("candidates")?.let { cands ->
                for (i in 0 until cands.length()) {
                    val c = cands.optJSONObject(i) ?: continue
                    val parts = c.optJSONObject("content")?.optJSONArray("parts")
                    if (parts != null && parts.length() > 0) return true
                    if (c.optString("finishReason", "").isNotEmpty()) return true
                }
            }
            root.optJSONArray("choices")?.let { choices ->
                for (i in 0 until choices.length()) {
                    val ch = choices.optJSONObject(i) ?: continue
                    val delta = ch.optJSONObject("delta")
                    if (delta != null && (
                        delta.optString("content", "").isNotEmpty() ||
                            delta.optString("reasoning_content", "").isNotEmpty() ||
                            delta.optJSONArray("tool_calls")?.let { it.length() > 0 } == true
                        )
                    ) return true
                }
            }
            if (root.optString("type", "") == "content_block_delta") return true
            val um = target.optJSONObject("usageMetadata") ?: root.optJSONObject("usageMetadata")
            if (um != null && um.optLong("candidatesTokenCount", 0L) > 0L) return true
            val usage = target.optJSONObject("usage") ?: root.optJSONObject("usage")
            if (usage != null && (
                usage.optLong("completion_tokens", 0L) > 0L ||
                    usage.optLong("output_tokens", 0L) > 0L
                )
            ) return true
            return false
        }

        private fun extractContentChars(root: JSONObject, target: JSONObject): Long {
            var chars = 0L
            target.optJSONArray("candidates")?.let { cands ->
                for (i in 0 until cands.length()) {
                    val parts = cands.optJSONObject(i)?.optJSONObject("content")?.optJSONArray("parts") ?: continue
                    for (j in 0 until parts.length()) {
                        val part = parts.optJSONObject(j) ?: continue
                        val txt = part.optString("text", "")
                        if (txt.isNotEmpty()) chars += txt.length.toLong()
                    }
                }
            }
            root.optJSONArray("choices")?.let { choices ->
                for (i in 0 until choices.length()) {
                    val delta = choices.optJSONObject(i)?.optJSONObject("delta") ?: continue
                    val c = delta.optString("content", "")
                    if (c.isNotEmpty()) chars += c.length.toLong()
                    val r = delta.optString("reasoning_content", "")
                    if (r.isNotEmpty()) chars += r.length.toLong()
                }
            }
            if (root.optString("type", "") == "content_block_delta") {
                val d = root.optJSONObject("delta") ?: target.optJSONObject("delta")
                val txt = d?.optString("text", "") ?: ""
                if (txt.isNotEmpty()) chars += txt.length.toLong()
            }
            return chars
        }

        private fun parseJsonPayload(payload: String, markFirstToken: Boolean) {
            try {
                val root = JSONObject(payload)
                val target = root.optJSONObject("response") ?: root
                if (markFirstToken) {
                    val deltaChars = extractContentChars(root, target)
                    if (deltaChars > 0L) {
                        streamedContentChars += deltaChars
                    }
                    val nowMs = System.currentTimeMillis()
                    val (hasThink, hasVis, finReason) = inspectChunkPhases(root, target)
                    if (hasThink && firstThinkingMs == 0L) {
                        firstThinkingMs = nowMs
                        if (firstTokenMs == 0L) firstTokenMs = nowMs
                    }
                    if (hasVis && firstVisibleMs == 0L) {
                        firstVisibleMs = nowMs
                        if (firstTokenMs == 0L) firstTokenMs = nowMs
                    }
                    if (finReason.isNotEmpty()) finishReason = finReason
                    if (firstTokenMs == 0L && hasTokenContent(root, target)) {
                        firstTokenMs = nowMs
                    }
                }
                val mv = target.optString("modelVersion", "")
                    .ifEmpty { target.optString("model", "") }
                    .ifEmpty { root.optString("model", "") }
                if (mv.isNotEmpty()) modelVersion = mv
                val um = target.optJSONObject("usageMetadata") ?: root.optJSONObject("usageMetadata")
                if (um != null) {
                    val inT = um.optLong("promptTokenCount", 0L)
                    val outT = um.optLong("candidatesTokenCount", 0L)
                    val caT = um.optLong("cachedContentTokenCount", 0L)
                    val totT = um.optLong("totalTokenCount", 0L)
                    val thT = um.optLong("thoughtsTokenCount", 0L)
                    if (inT > 0L) inputTokens = inT
                    if (outT > 0L) outputTokens = outT
                    if (caT > 0L) cachedTokens = caT
                    if (totT > 0L) totalTokens = totT
                    if (thT > 0L) reasoningTokens = thT
                    promptIncludesCache = true
                } else {
                    val usage = target.optJSONObject("usage") ?: root.optJSONObject("usage")
                    if (usage != null) {
                        val hasPromptTokens = usage.has("prompt_tokens")
                        val inT = usage.optLong("prompt_tokens", 0L)
                            .let { if (it > 0L) it else usage.optLong("input_tokens", 0L) }
                        val outT = usage.optLong("completion_tokens", 0L)
                            .let { if (it > 0L) it else usage.optLong("output_tokens", 0L) }
                        val caT = GeminiWireTranslator.extractCachedTokensFromUsage(usage).toLong()
                        val reasT = usage.optLong("reasoning_tokens", 0L)
                            .let {
                                if (it > 0L) it
                                else usage.optJSONObject("completion_tokens_details")?.optLong("reasoning_tokens", 0L) ?: 0L
                            }
                        val totT = usage.optLong("total_tokens", 0L)
                        if (inT > 0L) inputTokens = inT
                        if (outT > 0L) outputTokens = outT
                        if (caT > 0L) cachedTokens = caT
                        if (reasT > 0L) reasoningTokens = reasT
                        if (totT > 0L) totalTokens = totT
                        promptIncludesCache = hasPromptTokens
                    }
                }
            } catch (_: Exception) {
            }
        }

        private fun inspectChunkPhases(root: JSONObject, target: JSONObject): Triple<Boolean, Boolean, String> {
            var hasThinking = false
            var hasVisible = false
            var fin = ""
            target.optJSONArray("candidates")?.let { cands ->
                for (i in 0 until cands.length()) {
                    val c = cands.optJSONObject(i) ?: continue
                    val fr = c.optString("finishReason", "")
                    if (fr.isNotEmpty()) fin = fr
                    val parts = c.optJSONObject("content")?.optJSONArray("parts") ?: continue
                    for (j in 0 until parts.length()) {
                        val p = parts.optJSONObject(j) ?: continue
                        if (p.optBoolean("thought", false)) { hasThinking = true; continue }
                        if (p.optString("text", "").isNotEmpty()) hasVisible = true
                        if (p.has("functionCall")) hasVisible = true
                    }
                }
            }
            root.optJSONArray("choices")?.let { choices ->
                for (i in 0 until choices.length()) {
                    val ch = choices.optJSONObject(i) ?: continue
                    val fr = ch.optString("finish_reason", "")
                    if (fr.isNotEmpty()) fin = fr
                    val delta = ch.optJSONObject("delta") ?: continue
                    if (delta.optString("reasoning_content", "").isNotEmpty() || delta.optString("reasoning", "").isNotEmpty()) hasThinking = true
                    if (delta.optString("content", "").isNotEmpty() || delta.optJSONArray("tool_calls")?.let { it.length() > 0 } == true) hasVisible = true
                }
            }
            val tp = root.optString("type", "")
            if (tp == "content_block_delta" || tp == "message_delta") {
                val d = root.optJSONObject("delta") ?: target.optJSONObject("delta")
                if (d != null) {
                    val sr = d.optString("stop_reason", "")
                    if (sr.isNotEmpty()) fin = sr
                    when (d.optString("type", "")) {
                        "thinking_delta" -> hasThinking = true
                        "text_delta", "input_json_delta" -> hasVisible = true
                    }
                }
            }
            return Triple(hasThinking, hasVisible, fin)
        }

        private fun stripHttpHeaders(raw: String): String {
            if (!raw.startsWith("HTTP/")) return raw
            val crlf = raw.indexOf("\r\n\r\n")
            if (crlf >= 0) return raw.substring(crlf + 4)
            val lf = raw.indexOf("\n\n")
            if (lf >= 0) return raw.substring(lf + 2)
            return raw
        }

        fun finish(context: Context?, base: Record) {
            if (finished) return
            finished = true
            endStream?.invoke()
            try {
                if (!isStream && jsonBuf.size() > 0 && base.status < 400) {
                    val body = stripHttpHeaders(jsonBuf.toString("UTF-8"))
                    parseJsonPayload(body, markFirstToken = false)
                } else if (lineBuf.size() > 0 && base.status < 400) {
                    parseSseLine(lineBuf.toString("UTF-8"))
                }
            } catch (_: Exception) {
            }
            val endMs = System.currentTimeMillis()
            val totalMs = (endMs - startMs).coerceAtLeast(0L)
            val ttftMs = if (isStream && firstTokenMs > 0L) (firstTokenMs - startMs).coerceAtLeast(0L) else totalMs
            val streamMs = if (isStream && firstTokenMs > 0L) (endMs - firstTokenMs).coerceAtLeast(0L) else 0L
            val thinkingMs = if (firstThinkingMs > 0L) {
                val rawThink = if (firstVisibleMs > firstThinkingMs) {
                    firstVisibleMs - firstThinkingMs
                } else if (reasoningTokens > 0L && outputTokens == 0L && streamMs > 0L) {
                    streamMs
                } else 0L
                rawThink.coerceIn(0L, if (streamMs > 0L) streamMs else Long.MAX_VALUE)
            } else 0L
            val effModel = if ((base.modelId.isEmpty() || base.modelId == "unknown") && modelVersion.isNotEmpty()) modelVersion else base.modelId
            val effLabel = if (base.modelLabel.isEmpty()) effModel else base.modelLabel
            val effErr = if (base.errorSnippet.isEmpty() && base.status >= 400 && jsonBuf.size() > 0) {
                try {
                    stripHttpHeaders(jsonBuf.toString("UTF-8")).trim()
                } catch (_: Exception) {
                    ""
                }
            } else {
                base.errorSnippet
            }
            val effOutTok = if (totalTokens > 0L) totalTokens else (inputTokens + outputTokens + reasoningTokens)
            record(
                context,
                base.copy(
                    modelId = effModel,
                    modelLabel = effLabel,
                    inputTokens = inputTokens,
                    outputTokens = outputTokens,
                    cachedTokens = cachedTokens,
                    totalTokens = effOutTok,
                    reasoningTokens = reasoningTokens,
                    promptIncludesCache = promptIncludesCache,
                    ttftMs = ttftMs,
                    streamMs = streamMs,
                    thinkingMs = thinkingMs,
                    totalLatencyMs = totalMs,
                    finishReason = if (base.finishReason.isNotEmpty()) base.finishReason else finishReason,
                    errorSnippet = effErr,
                ),
            )
        }
    }

    private fun recCacheDenom(rec: Record): Long =
        if (rec.promptIncludesCache) rec.inputTokens else (rec.inputTokens + rec.cachedTokens)

    private fun addStatusStat(b: Bucket, cat: String, rec: Record, cacheDenom: Long) {
        val st = b.statusStats.getOrPut(cat) { StatusBucketStats() }
        st.inputTokens += rec.inputTokens
        st.outputTokens += rec.outputTokens
        st.cachedTokens += rec.cachedTokens
        st.totalTokens += rec.totalTokens
        st.reasoningTokens += rec.reasoningTokens
        st.uncachedInput += computeUncachedInput(rec.inputTokens, rec.cachedTokens, rec.promptIncludesCache)
        st.estCostUsd = round6(st.estCostUsd + rec.estCostUsd)
        st.cacheSavingsUsd = round6(st.cacheSavingsUsd + rec.cacheSavingsUsd)
        st.cacheInputDenom += cacheDenom
        st.requestCount++
        st.latencySumMs += rec.totalLatencyMs
        if (rec.ttftMs > 0L) {
            st.ttftSumMs += rec.ttftMs; st.ttftCount++
            if (rec.inputTokens > 0L) { st.prefillInTok += rec.inputTokens; st.prefillTtftMs += rec.ttftMs }
        }
        if (rec.tokPerSec > 0.0) { st.tokPerSecSum += rec.tokPerSec; st.tokPerSecCount++ }
        val genOut = rec.outputTokens + rec.reasoningTokens.coerceAtLeast(0L)
        if (genOut > 0L && rec.tpsDurMs > 0L) {
            st.tpsOutputTokens += genOut
            st.tpsDurationMs += rec.tpsDurMs
        }
        if (rec.decodeTokPerSec > 0.0 && !rec.isShortBurst && rec.streamMs >= MIN_STREAM_MS_FOR_TPS && genOut > 0L) {
            st.decodeOutTok += genOut
            st.decodeStreamMs += rec.streamMs
        }
    }

    private fun bucketMatchesStatusFilter(bucket: Bucket, statusFilter: String): Long? {
        if (bucket.requestCount <= 0L) return null
        val isOkOnly = bucket.okCount == bucket.requestCount
        val isErrOnly = bucket.errorCount == bucket.requestCount
        val isRlOnly = bucket.rateLimitCount == bucket.requestCount
        return when (statusFilter) {
            "ok", "degraded" -> if (isOkOnly) bucket.okCount else null
            "error" -> if (isErrOnly) bucket.errorCount else null
            "rate_limit" -> if (isRlOnly) bucket.rateLimitCount else null
            else -> null
        }
    }

    private fun mergeBucket(map: LinkedHashMap<String, Bucket>, key: String, tsMs: Long, rec: Record) {
        val mapKey = "$key\u0000${rec.modelId}\u0000${rec.accountId}\u0000${rec.pool}"
        val b = map.getOrPut(mapKey) {
            Bucket(key, tsMs, rec.modelId, rec.modelLabel, rec.provider, rec.accountId, rec.accountLabel, rec.pool)
        }
        val cacheDenom = recCacheDenom(rec)
        b.inputTokens += rec.inputTokens
        b.outputTokens += rec.outputTokens
        b.cachedTokens += rec.cachedTokens
        b.totalTokens += rec.totalTokens
        b.reasoningTokens += rec.reasoningTokens
        b.uncachedInput += computeUncachedInput(rec.inputTokens, rec.cachedTokens, rec.promptIncludesCache)
        b.estCostUsd = round6(b.estCostUsd + rec.estCostUsd)
        b.cacheSavingsUsd = round6(b.cacheSavingsUsd + rec.cacheSavingsUsd)
        b.cacheInputDenom += cacheDenom
        b.requestCount++
        val catKey = when (rec.statusCategory) {
            "rate_limit" -> { b.rateLimitCount++; b.errorCount++; "rate_limit" }
            "error" -> { b.errorCount++; "error" }
            "degraded" -> { b.okCount++; "degraded" }
            else -> { b.okCount++; "ok" }
        }
        b.latencySumMs += rec.totalLatencyMs
        if (rec.ttftMs > 0L) {
            b.ttftSumMs += rec.ttftMs; b.ttftCount++
            if (rec.inputTokens > 0L) { b.prefillInTok += rec.inputTokens; b.prefillTtftMs += rec.ttftMs }
        }
        if (rec.tokPerSec > 0.0) { b.tokPerSecSum += rec.tokPerSec; b.tokPerSecCount++ }
        val genOut = rec.outputTokens + rec.reasoningTokens.coerceAtLeast(0L)
        if (genOut > 0L && rec.tpsDurMs > 0L) {
            b.tpsOutputTokens += genOut
            b.tpsDurationMs += rec.tpsDurMs
        }
        if (rec.decodeTokPerSec > 0.0 && !rec.isShortBurst && rec.streamMs >= MIN_STREAM_MS_FOR_TPS && genOut > 0L) {
            b.decodeOutTok += genOut
            b.decodeStreamMs += rec.streamMs
        }
        addStatusStat(b, catKey, rec, cacheDenom)
        b.lastStatus = rec.status
        if (rec.errorSnippet.isNotEmpty()) b.lastError = rec.errorSnippet
        if (rec.tsMs > b.lastSeenMs) b.lastSeenMs = rec.tsMs
    }

    private fun copyBucket(b: Bucket): Bucket {
        val copy = Bucket(
            bucketKey = b.bucketKey,
            tsMs = b.tsMs,
            modelId = b.modelId,
            modelLabel = b.modelLabel,
            provider = b.provider,
            accountId = b.accountId,
            accountLabel = b.accountLabel,
            pool = b.pool,
            inputTokens = b.inputTokens,
            outputTokens = b.outputTokens,
            cachedTokens = b.cachedTokens,
            totalTokens = b.totalTokens,
            cacheInputDenom = b.cacheInputDenom,
            requestCount = b.requestCount,
            okCount = b.okCount,
            errorCount = b.errorCount,
            rateLimitCount = b.rateLimitCount,
            latencySumMs = b.latencySumMs,
            ttftSumMs = b.ttftSumMs,
            ttftCount = b.ttftCount,
            tokPerSecSum = b.tokPerSecSum,
            tokPerSecCount = b.tokPerSecCount,
            tpsOutputTokens = b.tpsOutputTokens,
            tpsDurationMs = b.tpsDurationMs,
            lastStatus = b.lastStatus,
            lastError = b.lastError,
            lastSeenMs = b.lastSeenMs,
            reasoningTokens = b.reasoningTokens,
            uncachedInput = b.uncachedInput,
            estCostUsd = b.estCostUsd,
            cacheSavingsUsd = b.cacheSavingsUsd,
            prefillInTok = b.prefillInTok,
            prefillTtftMs = b.prefillTtftMs,
            decodeOutTok = b.decodeOutTok,
            decodeStreamMs = b.decodeStreamMs,
        )
        b.statusStats.forEach { (k, v) -> copy.statusStats[k] = v.copy() }
        return copy
    }

    private fun mergeExternalBuckets(target: LinkedHashMap<String, Bucket>, raw: Any?) {
        when (raw) {
            is JSONObject -> {
                val keys = raw.keys()
                while (keys.hasNext()) {
                    val k = keys.next()
                    val b = decodeBucket(raw.optJSONObject(k)) ?: continue
                    mergeDecodedBucket(target, b)
                }
            }
            is JSONArray -> {
                for (i in 0 until raw.length()) {
                    val b = decodeBucket(raw.optJSONObject(i)) ?: continue
                    mergeDecodedBucket(target, b)
                }
            }
        }
    }

    private fun mergeDecodedBucket(target: LinkedHashMap<String, Bucket>, inc: Bucket) {
        val mapKey = "${inc.bucketKey}\u0000${inc.modelId}\u0000${inc.accountId}\u0000${inc.pool}"
        val existing = target[mapKey]
        if (existing == null) {
            target[mapKey] = inc
            return
        }
        existing.inputTokens += inc.inputTokens
        existing.outputTokens += inc.outputTokens
        existing.cachedTokens += inc.cachedTokens
        existing.totalTokens += inc.totalTokens
        existing.cacheInputDenom += inc.cacheInputDenom
        existing.requestCount += inc.requestCount
        existing.okCount += inc.okCount
        existing.errorCount += inc.errorCount
        existing.rateLimitCount += inc.rateLimitCount
        existing.latencySumMs += inc.latencySumMs
        existing.ttftSumMs += inc.ttftSumMs
        existing.ttftCount += inc.ttftCount
        existing.tokPerSecSum += inc.tokPerSecSum
        existing.tokPerSecCount += inc.tokPerSecCount
        existing.tpsOutputTokens += inc.tpsOutputTokens
        existing.tpsDurationMs += inc.tpsDurationMs
        existing.reasoningTokens += inc.reasoningTokens
        existing.uncachedInput += inc.uncachedInput
        existing.estCostUsd = round6(existing.estCostUsd + inc.estCostUsd)
        existing.cacheSavingsUsd = round6(existing.cacheSavingsUsd + inc.cacheSavingsUsd)
        existing.prefillInTok += inc.prefillInTok
        existing.prefillTtftMs += inc.prefillTtftMs
        existing.decodeOutTok += inc.decodeOutTok
        existing.decodeStreamMs += inc.decodeStreamMs
        inc.statusStats.forEach { (k, v) ->
            val dst = existing.statusStats.getOrPut(k) { StatusBucketStats() }
            dst.inputTokens += v.inputTokens
            dst.outputTokens += v.outputTokens
            dst.cachedTokens += v.cachedTokens
            dst.totalTokens += v.totalTokens
            dst.reasoningTokens += v.reasoningTokens
            dst.uncachedInput += v.uncachedInput
            dst.estCostUsd = round6(dst.estCostUsd + v.estCostUsd)
            dst.cacheSavingsUsd = round6(dst.cacheSavingsUsd + v.cacheSavingsUsd)
            dst.cacheInputDenom += v.cacheInputDenom
            dst.requestCount += v.requestCount
            dst.latencySumMs += v.latencySumMs
            dst.ttftSumMs += v.ttftSumMs
            dst.ttftCount += v.ttftCount
            dst.tokPerSecSum += v.tokPerSecSum
            dst.tokPerSecCount += v.tokPerSecCount
            dst.tpsOutputTokens += v.tpsOutputTokens
            dst.tpsDurationMs += v.tpsDurationMs
            dst.prefillInTok += v.prefillInTok
            dst.prefillTtftMs += v.prefillTtftMs
            dst.decodeOutTok += v.decodeOutTok
            dst.decodeStreamMs += v.decodeStreamMs
        }
        if (inc.lastSeenMs >= existing.lastSeenMs) {
            existing.lastSeenMs = inc.lastSeenMs
            existing.lastStatus = inc.lastStatus
            if (inc.lastError.isNotEmpty()) existing.lastError = inc.lastError
        } else if (existing.lastError.isEmpty() && inc.lastError.isNotEmpty()) {
            existing.lastError = inc.lastError
        }
    }

    private fun decodeRecord(o: JSONObject?): Record? {
        if (o == null) return null
        val ts = o.optLong("tsMs", 0L)
        if (ts <= 0L) return null
        return Record(
            id = o.optString("id"),
            tsMs = ts,
            modelId = o.optString("modelId", "unknown"),
            modelLabel = o.optString("modelLabel"),
            provider = o.optString("provider"),
            accountId = o.optString("accountId"),
            accountLabel = o.optString("accountLabel"),
            pool = o.optString("pool", "google"),
            isHybrid = o.optBoolean("isHybrid", false),
            status = o.optInt("status", 200),
            statusCategory = o.optString("statusCategory"),
            inputTokens = o.optLong("inputTokens"),
            outputTokens = o.optLong("outputTokens"),
            cachedTokens = o.optLong("cachedTokens"),
            totalTokens = o.optLong("totalTokens"),
            reasoningTokens = o.optLong("reasoningTokens", 0L),
            promptIncludesCache = o.optBoolean("promptIncludesCache", false),
            dnsAuthMs = o.optLong("dnsAuthMs"),
            uploadQueueMs = o.optLong("uploadQueueMs", 0L),
            ttftMs = o.optLong("ttftMs"),
            streamMs = o.optLong("streamMs"),
            thinkingMs = o.optLong("thinkingMs", 0L),
            totalLatencyMs = o.optLong("totalLatencyMs"),
            tokPerSec = o.optDouble("tokPerSec", 0.0),
            decodeTokPerSec = o.optDouble("decodeTokPerSec", 0.0),
            prefillTokPerSec = o.optDouble("prefillTokPerSec", 0.0),
            itlMs = o.optDouble("itlMs", 0.0),
            isShortBurst = o.optBoolean("isShortBurst", false),
            tpsDurMs = o.optLong("tpsDurMs", 0L),
            retryCount = o.optInt("retryCount", 0),
            finishReason = o.optString("finishReason", ""),
            estCostUsd = o.optDouble("estCostUsd", 0.0),
            cacheSavingsUsd = o.optDouble("cacheSavingsUsd", 0.0),
            errorKind = o.optString("errorKind", ""),
            errorSnippet = o.optString("errorSnippet"),
        )
    }

    private fun pruneBucketMap(
        hMap: LinkedHashMap<String, Bucket>,
        dMap: LinkedHashMap<String, Bucket>,
        nowMs: Long,
    ) {
        val hCut = nowMs - RETENTION_HOURS * 3_600_000L
        val dCut = nowMs - RETENTION_DAYS * 86_400_000L
        hMap.entries.removeAll { it.value.tsMs < hCut }
        dMap.entries.removeAll { it.value.tsMs < dCut }
    }

    private fun pruneLocked(nowMs: Long) {
        pruneBucketMap(hourly, daily, nowMs)
    }

    private fun loadFromDiskLocked() {
        val f = storeFile ?: return
        if (!f.exists() || f.length() == 0L) return
        try {
            val root = JSONObject(f.readText(StandardCharsets.UTF_8))
            root.optJSONArray("hourly")?.let { arr ->
                for (i in 0 until arr.length()) {
                    decodeBucket(arr.optJSONObject(i))?.let { b ->
                        hourly["${b.bucketKey}\u0000${b.modelId}\u0000${b.accountId}\u0000${b.pool}"] = b
                    }
                }
            }
            root.optJSONArray("daily")?.let { arr ->
                for (i in 0 until arr.length()) {
                    decodeBucket(arr.optJSONObject(i))?.let { b ->
                        daily["${b.bucketKey}\u0000${b.modelId}\u0000${b.accountId}\u0000${b.pool}"] = b
                    }
                }
            }
            root.optJSONArray("recent")?.let { arr ->
                for (i in 0 until minOf(arr.length(), MAX_RECENT)) {
                    decodeRecord(arr.optJSONObject(i))?.let { recent.add(it) }
                }
            }
            pruneLocked(System.currentTimeMillis())
            lastSaveMs = root.optLong("savedAtMs", 0L)
        } catch (e: Exception) {
            logWarn("Failed to load telemetry store: ${e.message}")
        }
    }

    private fun buildDiskPayloadLocked(nowMs: Long): String? {
        return try {
            val hArr = JSONArray()
            hourly.values.forEach { hArr.put(encodeBucket(it)) }
            val dArr = JSONArray()
            daily.values.forEach { dArr.put(encodeBucket(it)) }
            val rArr = JSONArray()
            recent.forEach { r ->
                rArr.put(
                    JSONObject()
                        .put("id", r.id).put("tsMs", r.tsMs).put("modelId", r.modelId)
                        .put("modelLabel", r.modelLabel).put("provider", r.provider)
                        .put("accountId", r.accountId).put("accountLabel", r.accountLabel)
                        .put("pool", r.pool).put("isHybrid", r.isHybrid)
                        .put("status", r.status).put("statusCategory", r.statusCategory)
                        .put("inputTokens", r.inputTokens).put("outputTokens", r.outputTokens)
                        .put("cachedTokens", r.cachedTokens).put("totalTokens", r.totalTokens)
                        .put("reasoningTokens", r.reasoningTokens)
                        .put("promptIncludesCache", r.promptIncludesCache)
                        .put("dnsAuthMs", r.dnsAuthMs).put("ttftMs", r.ttftMs)
                        .put("streamMs", r.streamMs).put("totalLatencyMs", r.totalLatencyMs)
                        .put("tokPerSec", r.tokPerSec).put("decodeTokPerSec", r.decodeTokPerSec)
                        .put("prefillTokPerSec", r.prefillTokPerSec).put("itlMs", r.itlMs).put("isShortBurst", r.isShortBurst)
                        .put("uploadQueueMs", r.uploadQueueMs).put("thinkingMs", r.thinkingMs)
                        .put("finishReason", r.finishReason).put("estCostUsd", r.estCostUsd).put("cacheSavingsUsd", r.cacheSavingsUsd)
                        .put("errorKind", r.errorKind)
                        .put("tpsDurMs", r.tpsDurMs).put("retryCount", r.retryCount)
                        .put("errorSnippet", r.errorSnippet),
                )
            }
            JSONObject()
                .put("version", SCHEMA_VERSION)
                .put("savedAtMs", nowMs)
                .put("hourly", hArr)
                .put("daily", dArr)
                .put("recent", rArr)
                .toString()
        } catch (e: Exception) {
            logWarn("Failed to encode telemetry store: ${e.message}")
            null
        }
    }

    private fun writePayloadToDisk(f: File, payload: String) {
        synchronized(SAVE_IO_LOCK) {
            try {
                AtomicFileWriter.writeTextIfChanged(f, payload)
                enforcePrivateFileMode(f)
            } catch (e: Exception) {
                logWarn("Failed to save telemetry store: ${e.message}")
            }
        }
    }

    private fun saveToDiskLocked(nowMs: Long) {
        val f = storeFile ?: return
        val payload = buildDiskPayloadLocked(nowMs) ?: return
        lastSaveMs = nowMs
        writePayloadToDisk(f, payload)
    }

    private fun enforcePrivateFileMode(f: File) {
        try {
            f.setReadable(false, false)
            f.setReadable(true, true)
            f.setWritable(false, false)
            f.setWritable(true, true)
            f.setExecutable(false, false)
        } catch (_: Throwable) {
        }
        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
                Os.chmod(f.absolutePath, 0x180) // 0600
            }
        } catch (_: Throwable) {
        }
    }

    private fun encodeBucket(b: Bucket): JSONObject {
        val obj = JSONObject()
            .put("b", b.bucketKey).put("t", b.tsMs).put("m", b.modelId).put("ml", b.modelLabel)
            .put("pr", b.provider).put("a", b.accountId).put("al", b.accountLabel).put("p", b.pool)
            .put("in", b.inputTokens).put("out", b.outputTokens).put("ca", b.cachedTokens).put("tot", b.totalTokens)
            .put("cin", b.cacheInputDenom)
            .put("req", b.requestCount).put("ok", b.okCount).put("err", b.errorCount).put("rl", b.rateLimitCount)
            .put("lat", b.latencySumMs).put("ttft", b.ttftSumMs).put("tc", b.ttftCount)
            .put("tps", b.tokPerSecSum).put("tpsc", b.tokPerSecCount)
            .put("tpso", b.tpsOutputTokens).put("tpsd", b.tpsDurationMs)
            .put("re", b.reasoningTokens).put("uin", b.uncachedInput)
            .put("cost", b.estCostUsd).put("csav", b.cacheSavingsUsd)
            .put("pin", b.prefillInTok).put("pttft", b.prefillTtftMs)
            .put("dout", b.decodeOutTok).put("dstr", b.decodeStreamMs)
            .put("ls", b.lastStatus).put("le", b.lastError).put("lm", b.lastSeenMs)
        if (b.statusStats.isNotEmpty()) {
            val sObj = JSONObject()
            b.statusStats.forEach { (cat, st) ->
                sObj.put(
                    cat,
                    JSONObject()
                        .put("in", st.inputTokens)
                        .put("out", st.outputTokens)
                        .put("ca", st.cachedTokens)
                        .put("tot", st.totalTokens)
                        .put("cin", st.cacheInputDenom)
                        .put("req", st.requestCount)
                        .put("lat", st.latencySumMs)
                        .put("ttft", st.ttftSumMs)
                        .put("tc", st.ttftCount)
                        .put("tps", st.tokPerSecSum)
                        .put("tpsc", st.tokPerSecCount)
                        .put("tpso", st.tpsOutputTokens)
                        .put("tpsd", st.tpsDurationMs)
                        .put("re", st.reasoningTokens)
                        .put("uin", st.uncachedInput)
                        .put("cost", st.estCostUsd)
                        .put("csav", st.cacheSavingsUsd)
                        .put("pin", st.prefillInTok)
                        .put("pttft", st.prefillTtftMs)
                        .put("dout", st.decodeOutTok)
                        .put("dstr", st.decodeStreamMs),
                )
            }
            obj.put("s", sObj)
        }
        return obj
    }

    private fun decodeBucket(o: JSONObject?): Bucket? {
        if (o == null) return null
        val b = Bucket(
            bucketKey = o.optString("b"),
            tsMs = o.optLong("t"),
            modelId = o.optString("m", "unknown"),
            modelLabel = o.optString("ml"),
            provider = o.optString("pr"),
            accountId = o.optString("a"),
            accountLabel = o.optString("al"),
            pool = o.optString("p", "google"),
            inputTokens = o.optLong("in"),
            outputTokens = o.optLong("out"),
            cachedTokens = o.optLong("ca"),
            totalTokens = o.optLong("tot"),
            cacheInputDenom = o.optLong("cin", 0L),
            requestCount = o.optLong("req"),
            okCount = o.optLong("ok"),
            errorCount = o.optLong("err"),
            rateLimitCount = o.optLong("rl"),
            latencySumMs = o.optLong("lat"),
            ttftSumMs = o.optLong("ttft"),
            ttftCount = o.optLong("tc"),
            tokPerSecSum = o.optDouble("tps", 0.0),
            tokPerSecCount = o.optLong("tpsc"),
            tpsOutputTokens = o.optLong("tpso", 0L),
            tpsDurationMs = o.optLong("tpsd", 0L),
            reasoningTokens = o.optLong("re", 0L),
            uncachedInput = o.optLong("uin", 0L),
            estCostUsd = o.optDouble("cost", 0.0),
            cacheSavingsUsd = o.optDouble("csav", 0.0),
            prefillInTok = o.optLong("pin", 0L),
            prefillTtftMs = o.optLong("pttft", 0L),
            decodeOutTok = o.optLong("dout", 0L),
            decodeStreamMs = o.optLong("dstr", 0L),
            lastStatus = o.optInt("ls", 200),
            lastError = o.optString("le"),
            lastSeenMs = o.optLong("lm"),
        )
        val sObj = o.optJSONObject("s")
        if (sObj != null) {
            val keys = sObj.keys()
            while (keys.hasNext()) {
                val cat = keys.next()
                val so = sObj.optJSONObject(cat) ?: continue
                b.statusStats[cat] = StatusBucketStats(
                    inputTokens = so.optLong("in", 0L),
                    outputTokens = so.optLong("out", 0L),
                    cachedTokens = so.optLong("ca", 0L),
                    totalTokens = so.optLong("tot", 0L),
                    cacheInputDenom = so.optLong("cin", 0L),
                    requestCount = so.optLong("req", 0L),
                    latencySumMs = so.optLong("lat", 0L),
                    ttftSumMs = so.optLong("ttft", 0L),
                    ttftCount = so.optLong("tc", 0L),
                    tokPerSecSum = so.optDouble("tps", 0.0),
                    tokPerSecCount = so.optLong("tpsc", 0L),
                    tpsOutputTokens = so.optLong("tpso", 0L),
                    tpsDurationMs = so.optLong("tpsd", 0L),
                    reasoningTokens = so.optLong("re", 0L),
                    uncachedInput = so.optLong("uin", 0L),
                    estCostUsd = so.optDouble("cost", 0.0),
                    cacheSavingsUsd = so.optDouble("csav", 0.0),
                    prefillInTok = so.optLong("pin", 0L),
                    prefillTtftMs = so.optLong("pttft", 0L),
                    decodeOutTok = so.optLong("dout", 0L),
                    decodeStreamMs = so.optLong("dstr", 0L),
                )
            }
        }
        return b
    }

    private data class PriceRate(val input: Double, val cachedInput: Double, val output: Double, val reasoning: Double)

    private fun round6(v: Double): Double = kotlin.math.round(v * 1_000_000.0) / 1_000_000.0

    private fun parsePriceOverrides(obj: JSONObject?): Map<String, PriceRate>? {
        if (obj == null || obj.length() == 0) return null
        val out = HashMap<String, PriceRate>()
        val keys = obj.keys()
        while (keys.hasNext()) {
            val k = keys.next()
            val o = obj.optJSONObject(k) ?: continue
            out[k.lowercase(Locale.US)] = PriceRate(
                input = o.optDouble("input", 0.0).coerceAtLeast(0.0),
                cachedInput = o.optDouble("cachedInput", 0.0).coerceAtLeast(0.0),
                output = o.optDouble("output", 0.0).coerceAtLeast(0.0),
                reasoning = o.optDouble("reasoning", o.optDouble("output", 0.0)).coerceAtLeast(0.0),
            )
        }
        return out.ifEmpty { null }
    }

    private fun lookupModelPrice(modelId: String, pool: String, overrides: Map<String, PriceRate>?): PriceRate {
        if (pool.equals("local", ignoreCase = true)) return PriceRate(0.0, 0.0, 0.0, 0.0)
        val low = modelId.trim().lowercase(Locale.US)
        if (overrides != null && overrides.isNotEmpty()) {
            overrides[low]?.let { return it }
            for ((k, v) in overrides) {
                if (k.isNotEmpty() && low.contains(k)) return v
            }
        }
        return when {
            low.contains("deepseek") && (low.contains("v4") || low.contains("flash")) -> PriceRate(0.14, 0.035, 0.56, 0.56)
            low.contains("deepseek") -> PriceRate(0.27, 0.07, 1.10, 1.10)
            low.contains("flash-lite") -> PriceRate(0.075, 0.019, 0.30, 0.30)
            low.contains("helium") || low.contains("gemini-2.5-pro") || low.contains("gemini-3") || low.contains("gemini-4") || low.contains("-pro") -> PriceRate(1.25, 0.31, 10.0, 10.0)
            low.contains("gemini") -> PriceRate(0.15, 0.038, 0.60, 0.60)
            low.contains("opus") -> PriceRate(15.0, 1.50, 75.0, 75.0)
            low.contains("sonnet") -> PriceRate(3.0, 0.30, 15.0, 15.0)
            low.contains("haiku") -> PriceRate(0.80, 0.08, 4.0, 4.0)
            low.contains("gpt-4o-mini") || low.contains("o3-mini") || low.contains("o4-mini") -> PriceRate(0.15, 0.075, 0.60, 0.60)
            low.contains("gpt-5") || low.contains("gpt-4o") -> PriceRate(2.50, 0.625, 10.0, 10.0)
            low.contains("grok") -> PriceRate(2.0, 0.50, 10.0, 10.0)
            low.contains("qwen") || low.contains("glm") || low.contains("kimi") || low.contains("minimax") -> PriceRate(0.30, 0.075, 1.20, 1.20)
            else -> PriceRate(0.50, 0.125, 2.0, 2.0)
        }
    }

    private fun computeUncachedInput(inputTok: Long, cachedTok: Long, promptIncludesCache: Boolean): Long {
        val inp = inputTok.coerceAtLeast(0L)
        val ca = cachedTok.coerceAtLeast(0L)
        return if (promptIncludesCache) (inp - ca).coerceAtLeast(0L) else inp
    }

    private fun computeFinOpsWithRate(
        inTok: Long, outTok: Long, cacheTok: Long, reasTok: Long, promptIncludesCache: Boolean, r: PriceRate,
    ): Pair<Double, Double> {
        val unc = computeUncachedInput(inTok, cacheTok, promptIncludesCache)
        val cost = (unc * r.input + cacheTok * r.cachedInput + outTok * r.output + reasTok * r.reasoning) / 1_000_000.0
        val sav = (cacheTok * maxOf(0.0, r.input - r.cachedInput)) / 1_000_000.0
        return Pair(round6(cost), round6(sav))
    }

    private fun resolveRecordCost(r: Record, overrides: Map<String, PriceRate>?): Pair<Double, Double> {
        if (overrides != null && overrides.isNotEmpty()) {
            return computeFinOpsWithRate(r.inputTokens, r.outputTokens, r.cachedTokens, r.reasoningTokens, r.promptIncludesCache, lookupModelPrice(r.modelId, r.pool, overrides))
        }
        if (r.estCostUsd > 0.0 || r.cacheSavingsUsd > 0.0) return Pair(r.estCostUsd, r.cacheSavingsUsd)
        if (r.pool.equals("local", ignoreCase = true) || r.totalTokens <= 0L) return Pair(0.0, 0.0)
        return computeFinOpsWithRate(r.inputTokens, r.outputTokens, r.cachedTokens, r.reasoningTokens, r.promptIncludesCache, lookupModelPrice(r.modelId, r.pool, null))
    }

    private fun resolveBucketCost(b: Bucket, overrides: Map<String, PriceRate>?): Pair<Double, Double> {
        if (overrides != null && overrides.isNotEmpty()) {
            val promptIncCache = b.cacheInputDenom <= b.inputTokens && b.cachedTokens > 0L
            return computeFinOpsWithRate(b.inputTokens, b.outputTokens, b.cachedTokens, b.reasoningTokens, promptIncCache, lookupModelPrice(b.modelId, b.pool, overrides))
        }
        if (b.estCostUsd > 0.0 || b.cacheSavingsUsd > 0.0) return Pair(b.estCostUsd, b.cacheSavingsUsd)
        if (b.pool.equals("local", ignoreCase = true) || b.totalTokens <= 0L) return Pair(0.0, 0.0)
        val promptIncCache = b.cacheInputDenom <= b.inputTokens && b.cachedTokens > 0L
        return computeFinOpsWithRate(b.inputTokens, b.outputTokens, b.cachedTokens, b.reasoningTokens, promptIncCache, lookupModelPrice(b.modelId, b.pool, null))
    }

    private fun resolveStatsCost(st: StatusBucketStats, modelId: String, pool: String, overrides: Map<String, PriceRate>?): Pair<Double, Double> {
        if (overrides != null && overrides.isNotEmpty()) {
            return computeFinOpsWithRate(st.inputTokens, st.outputTokens, st.cachedTokens, st.reasoningTokens, false, lookupModelPrice(modelId, pool, overrides))
        }
        return Pair(st.estCostUsd, st.cacheSavingsUsd)
    }

    private fun smartRecordLatThresholdMs(inputTokens: Long): Long = 8000L + (inputTokens.coerceAtLeast(0L) / 40L)

    private fun smartEntityLatThresholdMs(avgInputTokens: Long): Long = 8000L + (avgInputTokens.coerceAtLeast(0L) / 35L)

    private fun classifyStatus(httpStatus: Int, latencyMs: Long, inputTokens: Long = 0L): String = when {
        httpStatus == 429 -> "rate_limit"
        httpStatus >= 400 || httpStatus == 0 -> "error"
        latencyMs >= smartRecordLatThresholdMs(inputTokens) -> "degraded"
        else -> "ok"
    }

    private fun deriveEntityStatus(
        reqCnt: Long, errCnt: Long, rlCnt: Long, avgLatMs: Long,
        avgInputTok: Long = 0L, sloMode: String = "smart",
    ): String {
        if (reqCnt == 0L) return "operational"
        val errRate = errCnt.toDouble() / reqCnt.toDouble()
        if (errRate >= 0.25 && errCnt > rlCnt) return "error"
        if (rlCnt > 0L || errRate >= 0.05) return "degraded"
        val thresh = if (sloMode == "strict") 5000L else smartEntityLatThresholdMs(avgInputTok)
        if (avgLatMs >= thresh) return "degraded"
        return "operational"
    }

    private fun classifyErrorKind(status: Int, statusCategory: String, snippet: String): String {
        val low = snippet.lowercase(Locale.US)
        return when {
            status == 429 || statusCategory == "rate_limit" -> "rate_limit"
            status == 401 || status == 403 -> "auth"
            status == 0 -> "network"
            status in 500..599 -> when {
                low.contains("abort") || low.contains("cancel") -> "aborted"
                low.contains("network") || low.contains("dial") || low.contains("tls") || low.contains("eof") || low.contains("timeout") || low.contains("reset") -> "network"
                else -> "server_5xx"
            }
            status in 400..499 -> "client_4xx"
            else -> ""
        }
    }

    private fun computeEfficiencyScore(
        reqCnt: Long, errCnt: Long, cacheHitPct: Double, decodeTps: Double, avgLatMs: Long, avgInputTok: Long, sloMode: String,
    ): Int {
        if (reqCnt <= 0L) return 0
        val successRate = maxOf(0.0, 100.0 - (errCnt.toDouble() * 100.0 / reqCnt.toDouble()))
        val speedScore = minOf(100.0, decodeTps / 4.0)
        val latThresh = if (sloMode == "strict") 5000.0 else smartEntityLatThresholdMs(avgInputTok).toDouble()
        val latScore = if (latThresh > 0.0) maxOf(0.0, 100.0 - (avgLatMs.toDouble() / latThresh) * 60.0) else 100.0
        val score = successRate * 0.40 + minOf(100.0, cacheHitPct) * 0.25 + speedScore * 0.20 + latScore * 0.15
        return score.coerceIn(0.0, 100.0).roundToLong().toInt()
    }

    private fun computePeriodDelta(
        rng: String, cutoffMs: Long, runMs: Long, hourly: Map<String, Bucket>,
        deriveTps: Double, curLat: Long, curOut: Long, curCachePct: Double,
    ): JSONObject {
        val obj = JSONObject().put("hasPrev", false)
        if (runMs <= 0L) return obj
        val prevStart = cutoffMs - runMs
        val prevEnd = cutoffMs
        var req = 0L; var out = 0L; var cache = 0L; var cacheDenom = 0L; var latSum = 0L
        var decOut = 0L; var decMs = 0L; var tpsOut = 0L; var tpsDur = 0L
        for (b in hourly.values) {
            if (b.tsMs < prevStart || b.tsMs >= prevEnd) continue
            req += b.requestCount
            out += b.outputTokens + b.reasoningTokens
            cache += b.cachedTokens
            cacheDenom += b.cacheInputDenom
            latSum += b.latencySumMs
            decOut += b.decodeOutTok
            decMs += b.decodeStreamMs
            tpsOut += b.tpsOutputTokens
            tpsDur += b.tpsDurationMs
        }
        if (req <= 0L) return obj
        var prevTps = computeWeightedTps(tpsOut, tpsDur, 0L, 0L, 0.0, 0L)
        if (prevTps <= 0.0 && decMs > 0L && decOut > 0L) prevTps = round1(decOut.toDouble() / (decMs.toDouble() / 1000.0))
        val prevLat = latSum.toDouble() / req.toDouble()
        val prevCachePct = if (cacheDenom > 0L) round1(minOf(100.0, cache * 100.0 / cacheDenom.toDouble())) else 0.0
        obj.put("hasPrev", true)
        obj.put("tokPerSecPct", if (prevTps > 0.0) round1((deriveTps - prevTps) * 100.0 / prevTps) else 0.0)
        obj.put("latencyPct", if (prevLat > 0.0) round1((curLat - prevLat) * 100.0 / prevLat) else 0.0)
        obj.put("tokensPct", if (out > 0L) round1((curOut - out) * 100.0 / out.toDouble()) else 0.0)
        obj.put("cacheHitPct", round1(curCachePct - prevCachePct))
        return obj
    }

    private fun buildInsights(
        sumReq: Long, sumErr: Long, sumRl: Long, cacheHitRate: Double, avgPromptTok: Long, sloMode: String,
        modelsJson: JSONArray, ctxHistCount: LongArray, sumDecodeTps: Double, lessThanTps: Double,
    ): JSONArray {
        val arr = JSONArray()
        if (sumReq <= 0L) return arr
        var flaggedLowCache = false
        var flaggedHighCache = false
        for (i in 0 until modelsJson.length()) {
            val m = modelsJson.optJSONObject(i) ?: continue
            val mid = m.optString("modelId")
            val label = m.optString("modelLabel").ifEmpty { mid }
            val pool = m.optString("pool")
            val req = m.optLong("requestCount")
            val inTok = m.optLong("inputTokens")
            val caTok = m.optLong("cachedTokens")
            val hit = m.optDouble("cacheHitRate")
            if (!flaggedLowCache && req >= 3L && inTok / req >= 50_000L && hit < 5.0) {
                flaggedLowCache = true
                val avgIn = inTok / req
                val potTok = caTok + req * (avgIn * 0.5)
                val rate = lookupModelPrice(mid, pool, null)
                val potUsd = round6(potTok * maxOf(0.0, rate.input - rate.cachedInput) / 1_000_000.0)
                arr.put(
                    JSONObject().put("severity", "warn").put("code", "low_cache_large_ctx")
                        .put("title", "Low cache hit on $label ($req calls)")
                        .put("detail", "Avg prompt ${formatCompactK(avgIn)} tokens with ${hit.roundToLong()}% cache hit. Enabling stable prefix caching could save ~\$${"%.2f".format(Locale.US, potUsd)}."),
                )
            }
            if (!flaggedHighCache && req >= 3L && hit >= 50.0) {
                flaggedHighCache = true
                val sav = m.optDouble("cacheSavingsUsd")
                arr.put(
                    JSONObject().put("severity", "tip").put("code", "high_cache_efficiency")
                        .put("title", "$label caching is paying off (${hit.roundToLong()}% hit)")
                        .put("detail", "$req calls saved ~\$${"%.2f".format(Locale.US, sav)} and ${formatCompactK(caTok)} cached tokens."),
                )
            }
        }
        if (ctxHistCount.size >= 5 && ctxHistCount[3] + ctxHistCount[4] >= 3L) {
            val big = ctxHistCount[3] + ctxHistCount[4]
            val pct = round1(big * 100.0 / sumReq.toDouble())
            if (pct >= 25.0) {
                arr.put(
                    JSONObject().put("severity", "tip").put("code", "context_bloat")
                        .put("title", "Large context usage detected")
                        .put("detail", "${pct.roundToLong()}% of requests exceed 256K prompt tokens — review conversation compaction to protect prefill latency."),
                )
            }
        }
        if (sumRl > 0L) {
            arr.put(
                JSONObject().put("severity", "warn").put("code", "rate_limits")
                    .put("title", "$sumRl rate-limit response(s) recorded")
                    .put("detail", "Check Status & Failover for cooldown timers and failover switches."),
            )
        }
        if (arr.length() == 0 && sumErr == 0L) {
            arr.put(
                JSONObject().put("severity", "ok").put("code", "healthy_routes")
                    .put("title", "All active routes healthy")
                    .put("detail", "$sumReq requests succeeded with zero errors under $sloMode SLO."),
            )
        }
        return arr
    }

    private fun formatCompactK(n: Long): String = when {
        n >= 1_000_000L -> "%.2fM".format(Locale.US, n / 1_000_000.0)
        n >= 1_000L -> "%.1fK".format(Locale.US, n / 1000.0)
        else -> n.toString()
    }

    private fun classifyStatus(httpStatus: Int, latencyMs: Long): String = classifyStatus(httpStatus, latencyMs, 0L)

    private fun deriveEntityStatus(reqCnt: Long, errCnt: Long, rlCnt: Long, avgLatMs: Long): String =
        deriveEntityStatus(reqCnt, errCnt, rlCnt, avgLatMs, 0L, "smart")

    private fun percentile(sorted: List<Long>, p: Double): Long {
        if (sorted.isEmpty()) return 0L
        val idx = (ceil(p * sorted.size).toInt() - 1).coerceIn(0, sorted.size - 1)
        return sorted[idx]
    }

    private fun computeWeightedTps(
        tpsOut: Long,
        tpsDurMs: Long,
        fallbackOut: Long,
        fallbackLatMs: Long,
        fallbackSum: Double,
        fallbackCnt: Long,
    ): Double = when {
        tpsDurMs > 0L && tpsOut > 0L -> round1(tpsOut.toDouble() / (tpsDurMs.toDouble() / 1000.0))
        fallbackOut > 0L && fallbackLatMs > 0L -> round1(fallbackOut.toDouble() / (fallbackLatMs.toDouble() / 1000.0))
        fallbackCnt > 0L -> round1(fallbackSum / fallbackCnt.toDouble())
        else -> 0.0
    }

    private fun round1(v: Double): Double = (v * 10.0).roundToLong() / 10.0

    private fun truncate(s: String, max: Int): String = if (s.length <= max) s else s.substring(0, max) + "…"

    private val REDACT_BEARER_RE = Regex("""(?i)bearer\s+[A-Za-z0-9._\-+/=]{8,}""")
    private val REDACT_HEADER_KEY_RE = Regex("""(?i)((?:x-api-key|x-goog-api-key|anthropic-api-key|api[-_]?key)\s*[:=]\s*["']?)[A-Za-z0-9._~+/-]{4,}""")
    private val REDACT_KNOWN_TOKEN_RE = Regex("""\b(sk-[A-Za-z0-9_-]{8,}|AIza[0-9A-Za-z_-]{16,}|ya29\.[0-9A-Za-z._-]{10,}|gsk_[0-9A-Za-z_-]{10,}|xai-[0-9A-Za-z_-]{10,}|hf_[0-9A-Za-z_-]{10,}|r8_[0-9A-Za-z_-]{10,})\b""")
    private val REDACT_QUERY_PARAM_RE = Regex("""(?i)([?&](?:key|api_key|access_token|token)=)[^&\s"']+""")

    private fun redactSecrets(s: String): String {
        return s
            .replace(REDACT_BEARER_RE, "Bearer [REDACTED]")
            .replace(REDACT_HEADER_KEY_RE, "$1[REDACTED]")
            .replace(REDACT_KNOWN_TOKEN_RE, "[REDACTED]")
            .replace(REDACT_QUERY_PARAM_RE, "$1[REDACTED]")
    }

    private fun logWarn(msg: String) {
        try {
            Log.w("AiTelemetryStore", msg)
        } catch (_: Throwable) {
        }
    }

    private fun utcFormat(pattern: String): SimpleDateFormat =
        SimpleDateFormat(pattern, Locale.US).apply { timeZone = TimeZone.getTimeZone("UTC") }
}
