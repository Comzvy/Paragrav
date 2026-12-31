package com.paragrav.ai

import android.content.Context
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
import kotlin.math.roundToLong

/**
 * Thread-safe real-time and 30-day persistent AI usage telemetry store for Android.
 * Mirrors Go `internal/byok/telemetry.go` JSON schema so the WebView UI works identically
 * on Android and Windows Desktop.
 */
object AiTelemetryStore {

    private const val FILE_NAME = "ai_telemetry_v1.json"
    private const val SCHEMA_VERSION = 1
    private const val MAX_RECENT = 250
    private const val RETENTION_HOURS = 48L
    private const val RETENTION_DAYS = 30L
    private const val SAVE_DEBOUNCE_MS = 1500L
    private const val MIN_STREAM_MS_FOR_TPS = 150L

    private val LOCK = Any()
    private val seq = AtomicLong(0L)
    private val activeStreams = AtomicInteger(0)
    @Volatile private var liveTokPerSec: Double = 0.0
    @Volatile private var loaded = false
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
        val dnsAuthMs: Long = 0L,
        val ttftMs: Long = 0L,
        val streamMs: Long = 0L,
        val totalLatencyMs: Long = 0L,
        val tokPerSec: Double = 0.0,
        val tpsDurMs: Long = 0L,
        val retryCount: Int = 0,
        val errorSnippet: String = "",
    )

    /** Optional external telemetry payload fetched from the Go BYOK sidecar. */
    data class SidecarTelemetryPayload(
        val rawJson: JSONObject? = null,
        val snapshotJson: JSONObject? = null,
        val activeStreams: Int = 0,
        val liveTokPerSec: Double = 0.0,
    )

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
        var lastStatus: Int = 200,
        var lastError: String = "",
        var lastSeenMs: Long = 0L,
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
        val streamMs = if (raw.streamMs > 0L) raw.streamMs else (totalLat - ttft).coerceAtLeast(0L)
        val tpsDurMs = if (raw.tpsDurMs > 0L) {
            raw.tpsDurMs
        } else if (raw.outputTokens > 0L) {
            when {
                streamMs >= MIN_STREAM_MS_FOR_TPS -> streamMs
                totalLat > 0L -> totalLat
                raw.tokPerSec > 0.0 -> (raw.outputTokens.toDouble() * 1000.0 / raw.tokPerSec).roundToLong().coerceAtLeast(1L)
                else -> 0L
            }
        } else {
            0L
        }
        val tps = if (raw.tokPerSec > 0.0) {
            round1(raw.tokPerSec)
        } else if (raw.outputTokens > 0L && tpsDurMs > 0L) {
            round1(raw.outputTokens.toDouble() / (tpsDurMs.toDouble() / 1000.0))
        } else {
            0.0
        }
        val statusCat = raw.statusCategory.ifEmpty { classifyStatus(raw.status, totalLat) }
        val errSnip = if (raw.errorSnippet.isNotEmpty()) {
            truncate(redactSecrets(raw.errorSnippet), 180)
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
            dnsAuthMs = dnsAuth,
            ttftMs = ttft,
            streamMs = streamMs,
            totalLatencyMs = totalLat,
            tokPerSec = tps,
            tpsDurMs = tpsDurMs,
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
            if (rec.tokPerSec > 0.0 && rec.statusCategory == "ok") {
                liveTokPerSec = rec.tokPerSec
            }
            if (storeFile != null && (ts - lastSaveMs >= SAVE_DEBOUNCE_MS || rec.statusCategory != "ok")) {
                saveToDiskLocked(ts)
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
            "hour", "1h", "h" -> "hour"
            "month", "30d", "m" -> "month"
            else -> "day"
        }
        val modelFilter = q.optString("model", "").trim().let { if (it.equals("all", true)) "" else it }
        val accountFilter = q.optString("account", "").trim().let { if (it.equals("all", true)) "" else it }
        val statusFilter = q.optString("status", "").lowercase(Locale.US).trim().let { if (it == "all") "" else it }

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
                if (statusFilter == "error") return cat == "error" || cat == "rate_limit"
                return cat == statusFilter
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
            }

            val seriesMap = LinkedHashMap<String, SeriesAcc>()
            val seriesOrder = ArrayList<String>()
            val cutoffMs: Long
            val cal = Calendar.getInstance(TimeZone.getTimeZone("UTC"))
            cal.timeInMillis = nowMs

            when (rng) {
                "hour" -> {
                    cutoffMs = nowMs - 3_600_000L
                    val slotFmt = utcFormat("HH:mm")
                    val slotEnd = (nowMs / 300_000L) * 300_000L
                    for (i in 11 downTo 0) {
                        val t = slotEnd - i * 300_000L
                        val lbl = slotFmt.format(Date(t))
                        seriesMap[lbl] = SeriesAcc(lbl, lbl, t)
                        seriesOrder.add(lbl)
                    }
                }
                "month" -> {
                    cutoffMs = nowMs - 30L * 86_400_000L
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
                    cutoffMs = nowMs - 24L * 3_600_000L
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
                var outTok = 0L
                var caTok = 0L
                var totTok = 0L
                var latSum = 0L
                var tpsSum = 0.0
                var tpsCnt = 0L
                var tpsOut = 0L
                var tpsDur = 0L
                var lastSeen = 0L
                var lastErr = ""
                val slotTps = HashMap<String, DoubleArray>() // [sum, cnt, outTok, durMs]
            }

            val modelMap = LinkedHashMap<String, EntityAcc>()
            val acctMap = LinkedHashMap<String, EntityAcc>()
            var sumIn = 0L; var sumOut = 0L; var sumCa = 0L; var sumTot = 0L
            var sumReq = 0L; var sumOk = 0L; var sumErr = 0L; var sumRl = 0L
            var latSum = 0L; var ttftSum = 0L; var ttftCnt = 0L
            var tpsSum = 0.0; var tpsCnt = 0L
            var tpsOutSum = 0L; var tpsDurSum = 0L
            val latSamples = ArrayList<Long>()

            fun addAgg(
                slotKey: String, modelId: String, modelLabel: String, provider: String,
                accountId: String, accountLabel: String, pool: String,
                inT: Long, outT: Long, caT: Long, totT: Long,
                reqC: Long, okC: Long, errC: Long, rlC: Long,
                latMs: Long, ttftMs: Long, ttftC: Long,
                tpsS: Double, tpsC: Long, tpsO: Long, tpsD: Long,
                lastErr: String, lastSeen: Long,
            ) {
                sumIn += inT; sumOut += outT; sumCa += caT; sumTot += totT
                sumReq += reqC; sumOk += okC; sumErr += errC; sumRl += rlC
                latSum += latMs; ttftSum += ttftMs; ttftCnt += ttftC
                tpsSum += tpsS; tpsCnt += tpsC
                if (tpsO > 0L && tpsD > 0L) { tpsOutSum += tpsO; tpsDurSum += tpsD }

                seriesMap[slotKey]?.let { sp ->
                    sp.inTok += inT; sp.outTok += outT; sp.cacheTok += caT; sp.totTok += totT
                    sp.reqCnt += reqC; sp.errCnt += errC; sp.latSum += latMs
                    if (tpsC > 0L) { sp.tpsSum += tpsS; sp.tpsCnt += tpsC }
                    if (tpsO > 0L && tpsD > 0L) { sp.tpsOut += tpsO; sp.tpsDur += tpsD }
                }

                val ma = modelMap.getOrPut(modelId) { EntityAcc(modelId, modelLabel, provider, pool) }
                ma.req += reqC; ma.err += errC; ma.rl += rlC
                ma.inTok += inT; ma.outTok += outT; ma.caTok += caT; ma.totTok += totT
                ma.latSum += latMs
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
                aa.inTok += inT; aa.outTok += outT; aa.caTok += caT; aa.totTok += totT
                aa.latSum += latMs
                if (tpsC > 0L) { aa.tpsSum += tpsS; aa.tpsCnt += tpsC }
                if (tpsO > 0L && tpsD > 0L) { aa.tpsOut += tpsO; aa.tpsDur += tpsD }
                if (lastErr.isNotEmpty() && lastSeen >= aa.lastSeen) aa.lastErr = lastErr
                if (lastSeen > aa.lastSeen) aa.lastSeen = lastSeen
            }

            if (rng == "hour") {
                val slotFmt = utcFormat("HH:mm")
                for (r in allRecent) {
                    if (r.tsMs < cutoffMs) continue
                    if (!matchModel(r.modelId, r.modelLabel) ||
                        !matchAccount(r.accountId, r.accountLabel, r.pool) ||
                        !matchStatus(r.statusCategory)
                    ) continue
                    val slotKey = slotFmt.format(Date((r.tsMs / 300_000L) * 300_000L))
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
                    val effOut = if (r.outputTokens > 0L && effDur > 0L) r.outputTokens else 0L
                    addAgg(
                        slotKey, r.modelId, r.modelLabel, r.provider, r.accountId, r.accountLabel, r.pool,
                        r.inputTokens, r.outputTokens, r.cachedTokens, r.totalTokens,
                        1L, okC, errC, rlC, r.totalLatencyMs, r.ttftMs, if (r.ttftMs > 0L) 1L else 0L,
                        r.tokPerSec, if (r.tokPerSec > 0.0) 1L else 0L,
                        effOut, if (effOut > 0L) effDur else 0L,
                        r.errorSnippet, r.tsMs,
                    )
                    latSamples.add(r.totalLatencyMs)
                }
            } else {
                val src = if (rng == "month") allDaily.values else allHourly.values
                for (b in src) {
                    if (b.tsMs < cutoffMs) continue
                    if (!matchModel(b.modelId, b.modelLabel) || !matchAccount(b.accountId, b.accountLabel, b.pool)) continue
                    if (statusFilter == "ok" && b.okCount == 0L) continue
                    if (statusFilter == "error" && b.errorCount == 0L) continue
                    if (statusFilter == "rate_limit" && b.rateLimitCount == 0L) continue
                    addAgg(
                        b.bucketKey, b.modelId, b.modelLabel, b.provider, b.accountId, b.accountLabel, b.pool,
                        b.inputTokens, b.outputTokens, b.cachedTokens, b.totalTokens,
                        b.requestCount, b.okCount, b.errorCount, b.rateLimitCount,
                        b.latencySumMs, b.ttftSumMs, b.ttftCount, b.tokPerSecSum, b.tokPerSecCount,
                        b.tpsOutputTokens, b.tpsDurationMs,
                        b.lastError, b.lastSeenMs,
                    )
                }
                for (r in allRecent) {
                    if (r.tsMs >= cutoffMs &&
                        matchModel(r.modelId, r.modelLabel) &&
                        matchAccount(r.accountId, r.accountLabel, r.pool) &&
                        matchStatus(r.statusCategory)
                    ) {
                        latSamples.add(r.totalLatencyMs)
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
                        .put("outputTokens", sp.outTok)
                        .put("cachedTokens", sp.cacheTok)
                        .put("totalTokens", sp.totTok)
                        .put("requestCount", sp.reqCnt)
                        .put("errorCount", sp.errCnt)
                        .put("avgLatencyMs", if (sp.reqCnt > 0L) sp.latSum / sp.reqCnt else 0L)
                        .put("tokPerSec", computeWeightedTps(sp.tpsOut, sp.tpsDur, sp.outTok, sp.latSum, sp.tpsSum, sp.tpsCnt)),
                )
            }

            // Models breakdown JSON
            val modelsArr = JSONArray()
            modelMap.values.sortedByDescending { it.totTok }.forEach { ma ->
                val avgLat = if (ma.req > 0L) ma.latSum / ma.req else 0L
                val tps = computeWeightedTps(ma.tpsOut, ma.tpsDur, ma.outTok, ma.latSum, ma.tpsSum, ma.tpsCnt)
                val cacheHit = if (ma.inTok + ma.caTok > 0L) round1(ma.caTok * 100.0 / (ma.inTok + ma.caTok).toDouble()) else 0.0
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
                modelsArr.put(
                    JSONObject()
                        .put("modelId", ma.id)
                        .put("modelLabel", ma.label)
                        .put("provider", ma.provider)
                        .put("pool", ma.pool)
                        .put("requestCount", ma.req)
                        .put("errorCount", ma.err)
                        .put("inputTokens", ma.inTok)
                        .put("outputTokens", ma.outTok)
                        .put("cachedTokens", ma.caTok)
                        .put("totalTokens", ma.totTok)
                        .put("cacheHitRate", cacheHit)
                        .put("avgLatencyMs", avgLat)
                        .put("tokPerSec", tps)
                        .put("status", deriveEntityStatus(ma.req, ma.err, ma.rl, avgLat))
                        .put("seriesTps", stArr),
                )
            }

            // Accounts breakdown JSON
            val acctsArr = JSONArray()
            acctMap.values.sortedByDescending { it.totTok }.forEach { aa ->
                val avgLat = if (aa.req > 0L) aa.latSum / aa.req else 0L
                val tps = computeWeightedTps(aa.tpsOut, aa.tpsDur, aa.outTok, aa.latSum, aa.tpsSum, aa.tpsCnt)
                val cacheHit = if (aa.inTok + aa.caTok > 0L) round1(aa.caTok * 100.0 / (aa.inTok + aa.caTok).toDouble()) else 0.0
                val obj = JSONObject()
                    .put("accountId", aa.id)
                    .put("accountLabel", aa.label)
                    .put("pool", aa.pool)
                    .put("provider", aa.provider)
                    .put("requestCount", aa.req)
                    .put("errorCount", aa.err)
                    .put("rateLimitCount", aa.rl)
                    .put("inputTokens", aa.inTok)
                    .put("outputTokens", aa.outTok)
                    .put("cachedTokens", aa.caTok)
                    .put("totalTokens", aa.totTok)
                    .put("cacheHitRate", cacheHit)
                    .put("avgLatencyMs", avgLat)
                    .put("tokPerSec", tps)
                    .put("status", deriveEntityStatus(aa.req, aa.err, aa.rl, avgLat))
                    .put("lastSeenMs", aa.lastSeen)
                if (aa.lastErr.isNotEmpty()) obj.put("lastError", aa.lastErr)
                acctsArr.put(obj)
            }

            // Recent feed JSON
            val recentArr = JSONArray()
            for (r in allRecent) {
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
                if (r.errorSnippet.isNotEmpty()) obj.put("errorSnippet", r.errorSnippet)
                recentArr.put(obj)
                if (recentArr.length() >= 80) break
            }

            // 30-day heatmap JSON
            val dayReqs = HashMap<String, Long>()
            val dayToks = HashMap<String, Long>()
            var maxDayReq = 0L
            for (b in allDaily.values) {
                if (!matchModel(b.modelId, b.modelLabel) || !matchAccount(b.accountId, b.accountLabel, b.pool)) continue
                val rc = (dayReqs[b.bucketKey] ?: 0L) + b.requestCount
                dayReqs[b.bucketKey] = rc
                dayToks[b.bucketKey] = (dayToks[b.bucketKey] ?: 0L) + b.totalTokens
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
                        .put("level", lvl),
                )
            }

            val avgLat = if (sumReq > 0L) latSum / sumReq else 0L
            val successRate = if (sumReq > 0L) round1(sumOk * 100.0 / sumReq.toDouble()) else 100.0
            val cacheHitRate = if (sumIn + sumCa > 0L) round1(sumCa * 100.0 / (sumIn + sumCa).toDouble()) else 0.0
            val avgTtft = if (ttftCnt > 0L) ttftSum / ttftCnt else 0L
            val avgTps = computeWeightedTps(tpsOutSum, tpsDurSum, sumOut, latSum, tpsSum, tpsCnt)
            latSamples.sort()
            val p50 = if (latSamples.isNotEmpty()) percentile(latSamples, 0.50) else avgLat
            val p95 = if (latSamples.isNotEmpty()) percentile(latSamples, 0.95) else (avgLat * 1.45).roundToLong()
            val serviceStatus = deriveEntityStatus(sumReq, sumErr, sumRl, avgLat)

            val localStreams = activeStreams.get()
            val sidecarStreams = sidecar?.activeStreams?.coerceAtLeast(0) ?: 0
            val streams = localStreams + sidecarStreams
            val sidecarTps = sidecar?.liveTokPerSec?.takeIf { it.isFinite() && it >= 0.0 } ?: 0.0
            val effectiveLiveTps = when {
                sidecarStreams > 0 && sidecarTps > 0.0 -> sidecarTps
                localStreams > 0 && liveTokPerSec > 0.0 -> liveTokPerSec
                else -> maxOf(liveTokPerSec, sidecarTps)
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
                        .put("inputTokens", sumIn)
                        .put("outputTokens", sumOut)
                        .put("cachedTokens", sumCa)
                        .put("totalTokens", sumTot)
                        .put("requestCount", sumReq)
                        .put("okCount", sumOk)
                        .put("errorCount", sumErr)
                        .put("rateLimitCount", sumRl)
                        .put("successRate", successRate)
                        .put("cacheHitRate", cacheHitRate)
                        .put("avgLatencyMs", avgLat)
                        .put("ttftMs", avgTtft)
                        .put("p50Ms", p50)
                        .put("p95Ms", p95)
                        .put("serviceStatus", serviceStatus),
                )
                .put("filters", JSONObject().put("models", filterModels).put("accounts", filterAccts))
                .put("series", seriesArr)
                .put("heatmap", heatArr)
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
        var inputTokens: Long = 0L
        var outputTokens: Long = 0L
        var cachedTokens: Long = 0L
        var totalTokens: Long = 0L
        var modelVersion: String = ""
        private val endStream: (() -> Unit)? = if (isStream) beginStream() else null
        private val lineBuf = ByteArrayOutputStream(2048)
        private val jsonBuf = ByteArrayOutputStream(4096)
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
                } else if (jsonBuf.size() < 524_288) {
                    val rem = 524_288 - jsonBuf.size()
                    jsonBuf.write(buf, off, minOf(len, rem))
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
            if (outputTokens > 0L && firstTokenMs > 0L) {
                val elapsedMs = System.currentTimeMillis() - firstTokenMs
                if (elapsedMs >= MIN_STREAM_MS_FOR_TPS) {
                    updateLiveTps(outputTokens.toDouble() / (elapsedMs.toDouble() / 1000.0))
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

        private fun parseJsonPayload(payload: String, markFirstToken: Boolean) {
            try {
                val root = JSONObject(payload)
                val target = root.optJSONObject("response") ?: root
                if (markFirstToken && firstTokenMs == 0L && hasTokenContent(root, target)) {
                    firstTokenMs = System.currentTimeMillis()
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
                    if (inT > 0L) inputTokens = inT
                    if (outT > 0L) outputTokens = outT
                    if (caT > 0L) cachedTokens = caT
                    if (totT > 0L) totalTokens = totT
                } else {
                    val usage = target.optJSONObject("usage") ?: root.optJSONObject("usage")
                    if (usage != null) {
                        val inT = usage.optLong("prompt_tokens", 0L)
                            .let { if (it > 0L) it else usage.optLong("input_tokens", 0L) }
                        val outT = usage.optLong("completion_tokens", 0L)
                            .let { if (it > 0L) it else usage.optLong("output_tokens", 0L) }
                        val caT = usage.optLong("cache_read_input_tokens", 0L)
                            .let {
                                if (it > 0L) it
                                else usage.optJSONObject("prompt_tokens_details")?.optLong("cached_tokens", 0L) ?: 0L
                            }
                        val totT = usage.optLong("total_tokens", 0L)
                        if (inT > 0L) inputTokens = inT
                        if (outT > 0L) outputTokens = outT
                        if (caT > 0L) cachedTokens = caT
                        if (totT > 0L) totalTokens = totT
                    }
                }
            } catch (_: Exception) {
            }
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
            record(
                context,
                base.copy(
                    modelId = effModel,
                    modelLabel = effLabel,
                    inputTokens = inputTokens,
                    outputTokens = outputTokens,
                    cachedTokens = cachedTokens,
                    totalTokens = if (totalTokens > 0L) totalTokens else (inputTokens + outputTokens),
                    ttftMs = ttftMs,
                    streamMs = streamMs,
                    totalLatencyMs = totalMs,
                    errorSnippet = effErr,
                ),
            )
        }
    }

    private fun mergeBucket(map: LinkedHashMap<String, Bucket>, key: String, tsMs: Long, rec: Record) {
        val mapKey = "$key\u0000${rec.modelId}\u0000${rec.accountId}\u0000${rec.pool}"
        val b = map.getOrPut(mapKey) {
            Bucket(key, tsMs, rec.modelId, rec.modelLabel, rec.provider, rec.accountId, rec.accountLabel, rec.pool)
        }
        b.inputTokens += rec.inputTokens
        b.outputTokens += rec.outputTokens
        b.cachedTokens += rec.cachedTokens
        b.totalTokens += rec.totalTokens
        b.requestCount++
        when (rec.statusCategory) {
            "rate_limit" -> { b.rateLimitCount++; b.errorCount++ }
            "error" -> b.errorCount++
            else -> b.okCount++
        }
        b.latencySumMs += rec.totalLatencyMs
        if (rec.ttftMs > 0L) { b.ttftSumMs += rec.ttftMs; b.ttftCount++ }
        if (rec.tokPerSec > 0.0) { b.tokPerSecSum += rec.tokPerSec; b.tokPerSecCount++ }
        if (rec.outputTokens > 0L && rec.tpsDurMs > 0L) {
            b.tpsOutputTokens += rec.outputTokens
            b.tpsDurationMs += rec.tpsDurMs
        }
        b.lastStatus = rec.status
        if (rec.errorSnippet.isNotEmpty()) b.lastError = rec.errorSnippet
        if (rec.tsMs > b.lastSeenMs) b.lastSeenMs = rec.tsMs
    }

    private fun copyBucket(b: Bucket): Bucket = Bucket(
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
    )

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
            dnsAuthMs = o.optLong("dnsAuthMs"),
            ttftMs = o.optLong("ttftMs"),
            streamMs = o.optLong("streamMs"),
            totalLatencyMs = o.optLong("totalLatencyMs"),
            tokPerSec = o.optDouble("tokPerSec", 0.0),
            tpsDurMs = o.optLong("tpsDurMs", 0L),
            retryCount = o.optInt("retryCount", 0),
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
        } catch (_: Exception) {
        }
    }

    private fun saveToDiskLocked(nowMs: Long) {
        val f = storeFile ?: return
        try {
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
                        .put("dnsAuthMs", r.dnsAuthMs).put("ttftMs", r.ttftMs)
                        .put("streamMs", r.streamMs).put("totalLatencyMs", r.totalLatencyMs)
                        .put("tokPerSec", r.tokPerSec).put("tpsDurMs", r.tpsDurMs).put("retryCount", r.retryCount)
                        .put("errorSnippet", r.errorSnippet),
                )
            }
            val payload = JSONObject()
                .put("version", SCHEMA_VERSION)
                .put("savedAtMs", nowMs)
                .put("hourly", hArr)
                .put("daily", dArr)
                .put("recent", rArr)
                .toString()
            AtomicFileWriter.writeTextIfChanged(f, payload)
            lastSaveMs = nowMs
        } catch (_: Exception) {
        }
    }

    private fun encodeBucket(b: Bucket): JSONObject = JSONObject()
        .put("b", b.bucketKey).put("t", b.tsMs).put("m", b.modelId).put("ml", b.modelLabel)
        .put("pr", b.provider).put("a", b.accountId).put("al", b.accountLabel).put("p", b.pool)
        .put("in", b.inputTokens).put("out", b.outputTokens).put("ca", b.cachedTokens).put("tot", b.totalTokens)
        .put("req", b.requestCount).put("ok", b.okCount).put("err", b.errorCount).put("rl", b.rateLimitCount)
        .put("lat", b.latencySumMs).put("ttft", b.ttftSumMs).put("tc", b.ttftCount)
        .put("tps", b.tokPerSecSum).put("tpsc", b.tokPerSecCount)
        .put("tpso", b.tpsOutputTokens).put("tpsd", b.tpsDurationMs)
        .put("ls", b.lastStatus).put("le", b.lastError).put("lm", b.lastSeenMs)

    private fun decodeBucket(o: JSONObject?): Bucket? {
        if (o == null) return null
        return Bucket(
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
            lastStatus = o.optInt("ls", 200),
            lastError = o.optString("le"),
            lastSeenMs = o.optLong("lm"),
        )
    }

    private fun classifyStatus(httpStatus: Int, latencyMs: Long): String = when {
        httpStatus == 429 -> "rate_limit"
        httpStatus >= 400 || httpStatus == 0 -> "error"
        latencyMs >= 8000L -> "degraded"
        else -> "ok"
    }

    private fun deriveEntityStatus(reqCnt: Long, errCnt: Long, rlCnt: Long, avgLatMs: Long): String {
        if (reqCnt == 0L) return "operational"
        val errRate = errCnt.toDouble() / reqCnt.toDouble()
        if (errRate >= 0.25 && errCnt > rlCnt) return "error"
        if (rlCnt > 0L || errRate >= 0.05 || avgLatMs >= 5000L) return "degraded"
        return "operational"
    }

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

    private fun redactSecrets(s: String): String {
        return s
            .replace(Regex("""(?i)bearer\s+[a-zA-Z0-9._\-+/=]{8,}"""), "Bearer [REDACTED]")
            .replace(Regex("""\bsk-[a-zA-Z0-9_\-]{12,}"""), "sk-[REDACTED]")
            .replace(Regex("""\bxai-[a-zA-Z0-9_\-]{12,}"""), "xai-[REDACTED]")
    }

    private fun utcFormat(pattern: String): SimpleDateFormat =
        SimpleDateFormat(pattern, Locale.US).apply { timeZone = TimeZone.getTimeZone("UTC") }
}
