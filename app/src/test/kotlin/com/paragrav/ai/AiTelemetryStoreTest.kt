package com.paragrav.ai

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import java.io.ByteArrayOutputStream
import java.io.File
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone

class AiTelemetryStoreTest {

    private lateinit var tempFile: File

    @Before
    fun setUp() {
        tempFile = Files.createTempFile("agy-tel-test-", ".json").toFile()
        AiTelemetryStore.initForFile(tempFile)
        AiTelemetryStore.reset(null)
    }

    @Test
    fun mergeSidecarRawAndProvidersIncludesNonGoogleModels() {
        val nowMs = System.currentTimeMillis()
        val hourFmt = SimpleDateFormat("yyyy-MM-dd'T'HH", Locale.US).apply { timeZone = TimeZone.getTimeZone("UTC") }
        val dayFmt = SimpleDateFormat("yyyy-MM-dd", Locale.US).apply { timeZone = TimeZone.getTimeZone("UTC") }
        val hKey = hourFmt.format(Date(nowMs))
        val dKey = dayFmt.format(Date(nowMs))
        val hTs = (nowMs / 3_600_000L) * 3_600_000L
        val dTs = (nowMs / 86_400_000L) * 86_400_000L

        // Local Kotlin store records a Google CloudCode request.
        AiTelemetryStore.record(
            null,
            AiTelemetryStore.Record(
                id = "google_1",
                tsMs = nowMs - 20_000L,
                modelId = "gemini-3.5-flash-lite",
                modelLabel = "gemini-3.5-flash-lite",
                provider = "google",
                accountId = "google:acct_1",
                accountLabel = "user@gmail.com",
                pool = "google",
                status = 200,
                inputTokens = 100L,
                outputTokens = 10L,
                totalLatencyMs = 40L,
            ),
        )

        // Go sidecar raw JSON contains xAI, CommandCode, OpenCode, and an arbitrary future provider.
        val sidecarModels = listOf(
            Triple("grok-4.7", "xai", "byok:prof_xai"),
            Triple("claude-sonnet-4", "commandcode", "byok:prof_cc"),
            Triple("gpt-5", "opencode", "byok:prof_oc"),
            Triple("future-model-1", "future-provider", "byok:prof_future"),
        )
        val hourlyObj = JSONObject()
        val dailyObj = JSONObject()
        val recentArr = JSONArray()
        sidecarModels.forEachIndexed { idx, (modelId, provider, accountId) ->
            val recTs = nowMs - (idx + 1) * 1_000L
            val bKeyH = "$hKey\u0000$modelId\u0000$accountId\u0000byok"
            val bKeyD = "$dKey\u0000$modelId\u0000$accountId\u0000byok"
            hourlyObj.put(
                bKeyH,
                JSONObject()
                    .put("b", hKey).put("t", hTs).put("m", modelId).put("ml", modelId)
                    .put("pr", provider).put("a", accountId).put("al", "$provider Account").put("p", "byok")
                    .put("in", 200L).put("out", 50L).put("ca", 0L).put("tot", 250L)
                    .put("req", 1L).put("ok", 1L).put("err", 0L).put("rl", 0L)
                    .put("lat", 500L).put("ttft", 100L).put("tc", 1L)
                    .put("tps", 100.0).put("tpsc", 1L).put("tpso", 50L).put("tpsd", 500L)
                    .put("ls", 200).put("lm", recTs),
            )
            dailyObj.put(
                bKeyD,
                JSONObject()
                    .put("b", dKey).put("t", dTs).put("m", modelId).put("ml", modelId)
                    .put("pr", provider).put("a", accountId).put("al", "$provider Account").put("p", "byok")
                    .put("in", 200L).put("out", 50L).put("ca", 0L).put("tot", 250L)
                    .put("req", 1L).put("ok", 1L).put("err", 0L).put("rl", 0L)
                    .put("lat", 500L).put("ttft", 100L).put("tc", 1L)
                    .put("tps", 100.0).put("tpsc", 1L).put("tpso", 50L).put("tpsd", 500L)
                    .put("ls", 200).put("lm", recTs),
            )
            recentArr.put(
                JSONObject()
                    .put("id", "sc_$idx").put("tsMs", recTs)
                    .put("modelId", modelId).put("modelLabel", modelId)
                    .put("provider", provider).put("accountId", accountId)
                    .put("accountLabel", "$provider Account").put("pool", "byok")
                    .put("status", 200).put("statusCategory", "ok")
                    .put("inputTokens", 200L).put("outputTokens", 50L).put("totalTokens", 250L)
                    .put("ttftMs", 100L).put("streamMs", 400L).put("totalLatencyMs", 500L),
            )
        }

        val rawSidecar = JSONObject()
            .put("version", 1)
            .put("hourly", hourlyObj)
            .put("daily", dailyObj)
            .put("recent", recentArr)

        // Legacy snapshot also contains one duplicate (sc_0) and one unflushed new record (sc_new).
        val legacySnap = JSONObject().put(
            "recent",
            JSONArray()
                .put(recentArr.getJSONObject(0))
                .put(
                    JSONObject()
                        .put("id", "sc_new").put("tsMs", nowMs - 500L)
                        .put("modelId", "grok-4.7").put("modelLabel", "grok-4.7")
                        .put("provider", "xai").put("accountId", "byok:prof_xai")
                        .put("accountLabel", "xai Account").put("pool", "byok")
                        .put("status", 200).put("statusCategory", "ok")
                        .put("inputTokens", 100L).put("outputTokens", 20L).put("totalTokens", 120L)
                        .put("ttftMs", 50L).put("streamMs", 200L).put("totalLatencyMs", 250L),
                ),
        )

        val payload = AiTelemetryStore.SidecarTelemetryPayload(
            rawJson = rawSidecar,
            snapshotJson = legacySnap,
            activeStreams = 1,
            liveTokPerSec = 77.5,
        )
        val result = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"day"}""", payload))
        val summary = result.getJSONObject("summary")
        assertEquals(6L, summary.getLong("requestCount")) // 1 Google + 4 raw + 1 unflushed (deduped sc_0)
        assertEquals(1230L, summary.getLong("totalTokens")) // 110 + 1000 + 120
        assertEquals(1, result.getJSONObject("live").getInt("activeStreams"))
        assertEquals(77.5, result.getJSONObject("live").getDouble("liveTokPerSec"), 0.01)
        assertEquals("streaming", result.getJSONObject("live").getString("status"))

        val modelIds = mutableSetOf<String>()
        val modelsArr = result.getJSONArray("models")
        for (i in 0 until modelsArr.length()) {
            modelIds.add(modelsArr.getJSONObject(i).getString("modelId"))
        }
        assertTrue(modelIds.containsAll(setOf("gemini-3.5-flash-lite", "grok-4.7", "claude-sonnet-4", "gpt-5", "future-model-1")))

        // Local store must remain unmutated after merge query.
        val localOnly = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"day"}"""))
        assertEquals(1L, localOnly.getJSONObject("summary").getLong("requestCount"))
    }

    @Test
    fun captureOutputStreamParsesOpenAiAndAnthropicUsage() {
        val out = ByteArrayOutputStream()
        val cap = AiTelemetryStore.CaptureOutputStream(out, isStream = false)
        val body = """{"model":"grok-4.7","usage":{"prompt_tokens":150,"completion_tokens":40,"total_tokens":190,"prompt_tokens_details":{"cached_tokens":30}}}"""
        cap.write("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n$body".toByteArray(StandardCharsets.UTF_8))
        cap.finish(
            null,
            AiTelemetryStore.Record(
                modelId = "grok-4.7",
                provider = "xai",
                accountId = "byok:prof_xai",
                accountLabel = "xAI Grok",
                pool = "byok",
                status = 200,
            ),
        )
        val snap = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"hour"}"""))
        val rec = snap.getJSONArray("recent").getJSONObject(0)
        assertEquals("grok-4.7", rec.getString("modelId"))
        assertEquals(150L, rec.getLong("inputTokens"))
        assertEquals(40L, rec.getLong("outputTokens"))
        assertEquals(30L, rec.getLong("cachedTokens"))
        assertEquals(190L, rec.getLong("totalTokens"))
    }

    @Test
    fun captureOutputStreamStartMsOverridePreventsInflatedTps() {
        val out = ByteArrayOutputStream()
        val reqStartMs = System.currentTimeMillis() - 2_000L
        val cap = AiTelemetryStore.CaptureOutputStream(out, isStream = false, startMsOverride = reqStartMs)
        val json = """{"response":{"modelVersion":"gemini-helium-medium","usageMetadata":{"promptTokenCount":53000,"candidatesTokenCount":103,"cachedContentTokenCount":40000,"totalTokenCount":53103}}}"""
            .toByteArray(StandardCharsets.UTF_8)
        cap.observeRaw(json, 0, json.size)
        cap.finish(
            null,
            AiTelemetryStore.Record(
                modelId = "gemini-helium-medium",
                provider = "google",
                accountId = "google:acct_1",
                accountLabel = "user@gmail.com",
                pool = "google",
                status = 200,
                dnsAuthMs = 1_900L,
            ),
        )
        val snap = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"hour"}"""))
        val rec = snap.getJSONArray("recent").getJSONObject(0)
        assertEquals(53_000L, rec.getLong("inputTokens"))
        assertEquals(103L, rec.getLong("outputTokens"))
        assertEquals(40_000L, rec.getLong("cachedTokens"))
        assertTrue("expected totalLatencyMs >= 1900, got ${rec.getLong("totalLatencyMs")}", rec.getLong("totalLatencyMs") >= 1_900L)
        assertEquals(0L, rec.getLong("streamMs"))
        assertEquals(rec.getLong("totalLatencyMs"), rec.getLong("ttftMs"))
        assertTrue("expected realistic tok/s (< 100), got ${rec.getDouble("tokPerSec")}", rec.getDouble("tokPerSec") in 1.0..100.0)
    }

    @Test
    fun captureOutputStreamObserveRawHandlesSseBurstAndStartMsOverride() {
        val out = ByteArrayOutputStream()
        val reqStartMs = System.currentTimeMillis() - 1_500L
        val cap = AiTelemetryStore.CaptureOutputStream(out, isStream = true, startMsOverride = reqStartMs)
        val sse = (
            "data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hello\"}]}}]}}\n" +
                "data: {\"response\":{\"modelVersion\":\"gemini-helium-medium\",\"candidates\":[{\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":1000,\"candidatesTokenCount\":100,\"totalTokenCount\":1100}}}\n"
            ).toByteArray(StandardCharsets.UTF_8)
        cap.observeRaw(sse, 0, sse.size)
        cap.finish(
            null,
            AiTelemetryStore.Record(
                modelId = "gemini-helium-medium",
                provider = "google",
                accountId = "google:acct_1",
                accountLabel = "user@gmail.com",
                pool = "google",
                status = 200,
                dnsAuthMs = 1_450L,
            ),
        )
        val snap = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"hour"}"""))
        val rec = snap.getJSONArray("recent").getJSONObject(0)
        assertEquals(1_000L, rec.getLong("inputTokens"))
        assertEquals(100L, rec.getLong("outputTokens"))
        assertTrue("expected totalLatencyMs >= 1450, got ${rec.getLong("totalLatencyMs")}", rec.getLong("totalLatencyMs") >= 1_450L)
        assertTrue("expected ttftMs >= 1450, got ${rec.getLong("ttftMs")}", rec.getLong("ttftMs") >= 1_450L)
        // Burst SSE (streamMs < 150ms) must fall back to totalLatencyMs, keeping tok/s realistic.
        assertTrue("expected burst tok/s (< 100), got ${rec.getDouble("tokPerSec")}", rec.getDouble("tokPerSec") in 1.0..100.0)
    }

    @Test
    fun sidecarTelemetryUrlBuildersWorkForLoopbackInfo() {
        val info = GoByokSidecar.StartupInfo(
            ok = true,
            service = "android-byok",
            pid = 42,
            port = 45999,
            cloudCodeUrl = "http://127.0.0.1:45999/cloudcode",
            healthUrl = "http://127.0.0.1:45999/health",
        )
        assertEquals("http://127.0.0.1:45999/telemetry?raw=1", GoByokSidecar.buildTelemetryUrl(info, raw = true))
        assertEquals("http://127.0.0.1:45999/telemetry?range=month", GoByokSidecar.buildTelemetryUrl(info, raw = false))
        assertEquals("http://127.0.0.1:45999/telemetry/reset", GoByokSidecar.buildTelemetryResetUrl(info))
        assertEquals("http://127.0.0.1:45999/telemetry/reset", GoByokSidecar.buildTelemetryResetUrl(info))
        assertEquals("runtime/ai_telemetry_v1.json", GoByokSidecar.sidecarTelemetryFile(File(".")).path.removePrefix("./"))
    }

    @Test
    fun redactsExtendedCredentialsInErrorSnippet() {
        val rawErr = "auth failed Bearer ya29.a0AfH6SMB1234567890 x-goog-api-key: AIzaSyD1234567890abcdef123 api_key=mysecretvalue123?key=AIzaSyQueryKey1234567890 hf_abcd12345678 gsk_abcdefgh1234 r8_testtoken12345 sk-abcdefghij123456"
        AiTelemetryStore.record(
            null,
            AiTelemetryStore.Record(
                id = "redact_1",
                modelId = "gemini-3.5-flash-lite",
                provider = "google",
                accountId = "google:a1",
                pool = "google",
                status = 401,
                errorSnippet = rawErr,
            ),
        )
        val snap = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"hour","limit":10}"""))
        val snippet = snap.getJSONArray("recent").getJSONObject(0).getString("errorSnippet")
        assertTrue("expected ya29 redacted: $snippet", !snippet.contains("ya29.a0AfH6SMB1234567890"))
        assertTrue("expected AIza redacted: $snippet", !snippet.contains("AIzaSyD1234567890abcdef123"))
        assertTrue("expected x-goog-api-key value redacted: $snippet", !snippet.contains("mysecretvalue123"))
        assertTrue("expected query key redacted: $snippet", !snippet.contains("AIzaSyQueryKey1234567890"))
        assertTrue("expected hf_ redacted: $snippet", !snippet.contains("hf_abcd12345678"))
        assertTrue("expected gsk_ redacted: $snippet", !snippet.contains("gsk_abcdefgh1234"))
        assertTrue("expected r8_ redacted: $snippet", !snippet.contains("r8_testtoken12345"))
        assertTrue("expected sk- redacted: $snippet", !snippet.contains("sk-abcdefghij123456"))
    }

    @Test
    fun statusFilterAggregatesOnlyMatchingStatusInMixedBucketAndHeatmap() {
        val nowMs = System.currentTimeMillis()
        val hourKey = SimpleDateFormat("yyyy-MM-dd'T'HH", Locale.US)
            .apply { timeZone = TimeZone.getTimeZone("UTC") }.format(Date(nowMs))
        val hourTs = (nowMs / 3_600_000L) * 3_600_000L
        val dayKey = utcDay(nowMs)
        val dayTs = utcDayStart(nowMs)
        val mixedStatus = JSONObject()
            .put(
                "ok",
                JSONObject()
                    .put("in", 100L).put("out", 50L).put("ca", 0L).put("tot", 150L).put("cin", 100L)
                    .put("req", 1L).put("lat", 1000L).put("ttft", 50L).put("tc", 1L)
                    .put("tps", 100.0).put("tpsc", 1L).put("tpso", 50L).put("tpsd", 1000L),
            )
            .put(
                "error",
                JSONObject()
                    .put("in", 10L).put("out", 0L).put("ca", 0L).put("tot", 10L).put("cin", 10L)
                    .put("req", 1L).put("lat", 200L).put("ttft", 50L).put("tc", 1L)
                    .put("tps", 100.0).put("tpsc", 1L).put("tpso", 50L).put("tpsd", 1000L),
            )
        val bucketSuffix = JSONObject()
            .put("m", "gemini-3.5-flash-lite").put("ml", "gemini-3.5-flash-lite")
            .put("pr", "google").put("a", "google:a1").put("al", "Google").put("p", "google")
            .put("in", 110L).put("out", 50L).put("ca", 0L).put("tot", 160L)
            .put("req", 2L).put("ok", 1L).put("err", 1L).put("rl", 0L)
            .put("lat", 1200L).put("ttft", 100L).put("tc", 2L)
            .put("tps", 200.0).put("tpsc", 2L).put("tpso", 100L).put("tpsd", 2000L)
            .put("ls", 500).put("lm", nowMs - 20_000L)
            .put("s", mixedStatus)

        val hourlyRaw = JSONObject().put(
            "hourkey",
            JSONObject(bucketSuffix.toString()).put("b", hourKey).put("t", hourTs),
        )
        val dailyRaw = JSONObject().put(
            "daykey",
            JSONObject(bucketSuffix.toString()).put("b", dayKey).put("t", dayTs),
        )
        val sidecar = AiTelemetryStore.SidecarTelemetryPayload(
            rawJson = JSONObject().put("hourly", hourlyRaw).put("daily", dailyRaw).put("recent", JSONArray()),
        )

        val errDay = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"day","status":"error"}""", sidecar))
        val errSum = errDay.getJSONObject("summary")
        assertEquals(1L, errSum.getLong("requestCount"))
        assertEquals(1L, errSum.getLong("errorCount"))
        assertEquals(10L, errSum.getLong("totalTokens"))

        val heatErrToday = errDay.getJSONArray("heatmap").getJSONObject(29)
        assertEquals(1L, heatErrToday.getLong("requestCount"))
        assertEquals(10L, heatErrToday.getLong("totalTokens"))

        val okMonth = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"month","status":"ok"}""", sidecar))
        val okSum = okMonth.getJSONObject("summary")
        assertEquals(1L, okSum.getLong("requestCount"))
        assertEquals(0L, okSum.getLong("errorCount"))
        assertEquals(150L, okSum.getLong("totalTokens"))
        assertEquals(1L, okMonth.getJSONArray("heatmap").getJSONObject(29).getLong("requestCount"))
    }

    private fun utcDay(ts: Long): String =
        SimpleDateFormat("yyyy-MM-dd", Locale.US).apply { timeZone = TimeZone.getTimeZone("UTC") }.format(Date(ts))

    private fun utcDayStart(ts: Long): Long = (ts / 86_400_000L) * 86_400_000L

    @Test
    fun recentFilteredByRangeAndLimit() {
        val nowMs = System.currentTimeMillis()
        AiTelemetryStore.record(null, AiTelemetryStore.Record(id = "old_1", tsMs = nowMs - 5L * 3_600_000L, modelId = "m1"))
        AiTelemetryStore.record(null, AiTelemetryStore.Record(id = "recent_1", tsMs = nowMs - 10_000L, modelId = "m1"))
        AiTelemetryStore.record(null, AiTelemetryStore.Record(id = "recent_2", tsMs = nowMs - 5_000L, modelId = "m1"))

        val hourSnap = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"hour"}"""))
        val hourRecs = hourSnap.getJSONArray("recent")
        assertEquals(2, hourRecs.length())
        assertEquals("recent_2", hourRecs.getJSONObject(0).getString("id"))

        val limited = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"day","limit":1}"""))
        assertEquals(1, limited.getJSONArray("recent").length())
    }

    @Test
    fun reasoningTokensAndCacheHitRateAndAccountSeriesTps() {
        val out1 = ByteArrayOutputStream()
        val cap1 = AiTelemetryStore.CaptureOutputStream(out1, isStream = false, startMsOverride = System.currentTimeMillis() - 1_000L)
        val geminiBody = """{"response":{"modelVersion":"gemini-3.5-pro","usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":100,"thoughtsTokenCount":200,"cachedContentTokenCount":400,"totalTokenCount":1300}}}"""
            .toByteArray(StandardCharsets.UTF_8)
        cap1.observeRaw(geminiBody, 0, geminiBody.size)
        cap1.finish(
            null,
            AiTelemetryStore.Record(
                modelId = "gemini-3.5-pro",
                provider = "google",
                accountId = "google:acct_cache",
                pool = "google",
                status = 200,
            ),
        )

        val out2 = ByteArrayOutputStream()
        val cap2 = AiTelemetryStore.CaptureOutputStream(out2, isStream = false, startMsOverride = System.currentTimeMillis() - 1_000L)
        val anthBody = """{"model":"claude-sonnet-4","usage":{"input_tokens":600,"output_tokens":100,"cache_read_input_tokens":400}}"""
            .toByteArray(StandardCharsets.UTF_8)
        cap2.observeRaw(anthBody, 0, anthBody.size)
        cap2.finish(
            null,
            AiTelemetryStore.Record(
                modelId = "claude-sonnet-4",
                provider = "commandcode",
                accountId = "byok:acct_anth",
                pool = "byok",
                status = 200,
            ),
        )

        val snap = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"day"}"""))
        assertEquals(40.0, snap.getJSONObject("summary").getDouble("cacheHitRate"), 0.1)

        val models = snap.getJSONArray("models")
        var sawGemini = false
        for (i in 0 until models.length()) {
            val m = models.getJSONObject(i)
            if (m.getString("modelId") == "gemini-3.5-pro") {
                sawGemini = true
                assertEquals(40.0, m.getDouble("cacheHitRate"), 0.1)
            }
        }
        assertTrue("expected gemini model in breakdown", sawGemini)

        val accts = snap.getJSONArray("accounts")
        assertTrue("expected accounts breakdown", accts.length() >= 2)
        for (i in 0 until accts.length()) {
            val a = accts.getJSONObject(i)
            assertTrue("accounts entry must include seriesTps", a.has("seriesTps"))
            assertTrue("seriesTps must be non-empty", a.getJSONArray("seriesTps").length() > 0)
        }
    }

    @Test
    fun liveTpsStaysZeroIdleAndSumsLocalWithSidecarWhenBothStreaming() {
        AiTelemetryStore.record(
            null,
            AiTelemetryStore.Record(
                id = "idle_1",
                modelId = "gemini-3.5-flash-lite",
                provider = "google",
                accountId = "google:a1",
                pool = "google",
                status = 200,
                outputTokens = 100L,
                totalLatencyMs = 1000L,
                tokPerSec = 100.0,
            ),
        )
        val idleSnap = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"day"}"""))
        assertEquals(0.0, idleSnap.getJSONObject("live").getDouble("liveTokPerSec"), 0.01)

        val endLocal = AiTelemetryStore.beginStream()
        AiTelemetryStore.updateLiveTps(45.0)
        val sidecarPayload = AiTelemetryStore.SidecarTelemetryPayload(
            rawJson = JSONObject().put("hourly", JSONObject()).put("daily", JSONObject()).put("recent", JSONArray()),
            activeStreams = 1,
            liveTokPerSec = 30.0,
        )
        val bothSnap = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"day"}""", sidecarPayload))
        assertEquals(2, bothSnap.getJSONObject("live").getInt("activeStreams"))
        assertEquals(75.0, bothSnap.getJSONObject("live").getDouble("liveTokPerSec"), 0.1)
        endLocal()
    }

    @Test
    fun emptyLatencySamplesDoNotFabricateP95() {
        val nowMs = System.currentTimeMillis()
        val hourFmt = SimpleDateFormat("yyyy-MM-dd'T'HH", Locale.US).apply { timeZone = TimeZone.getTimeZone("UTC") }
        val olderTs = nowMs - 5L * 3_600_000L
        val hourBucket = JSONObject()
            .put(
                "old",
                JSONObject()
                    .put("b", hourFmt.format(Date(olderTs))).put("t", (olderTs / 3_600_000L) * 3_600_000L)
                    .put("m", "m-old").put("ml", "m-old").put("pr", "google").put("a", "google:a1").put("al", "Google").put("p", "google")
                    .put("in", 0L).put("out", 0L).put("ca", 0L).put("tot", 0L)
                    .put("req", 1L).put("ok", 1L).put("err", 0L).put("rl", 0L)
                    .put("lat", 4000L).put("ttft", 0L).put("tc", 0L)
                    .put("tps", 0.0).put("tpsc", 0L).put("tpso", 0L).put("tpsd", 0L)
                    .put("ls", 200).put("lm", olderTs),
            )
        val sidecar = AiTelemetryStore.SidecarTelemetryPayload(
            rawJson = JSONObject().put("hourly", hourBucket).put("daily", JSONObject()).put("recent", JSONArray()),
        )
        val snap = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"day"}""", sidecar))
        val sum = snap.getJSONObject("summary")
        assertEquals(4000L, sum.getLong("avgLatencyMs"))
        assertEquals(4000L, sum.getLong("p50Ms"))
        assertEquals(0L, sum.getLong("p95Ms"))
        assertEquals(0, sum.getInt("latencySampleCount"))
    }
}

class AiTelemetryStoreV2Test {
    private lateinit var tempFile: File

    @Before
    fun setUp() {
        tempFile = Files.createTempFile("agy-tel-v2-", ".json").toFile()
        AiTelemetryStore.initForFile(tempFile)
        AiTelemetryStore.reset(null)
    }

    @Test
    fun smartSloLargeContextAndStrictMode() {
        val now = System.currentTimeMillis()
        AiTelemetryStore.record(
            null,
            AiTelemetryStore.Record(
                id = "ds_big_1",
                tsMs = now - 10_000L,
                modelId = "deepseek/deepseek-v4.1-flash",
                provider = "google",
                accountId = "google:acct_1",
                pool = "google",
                status = 200,
                inputTokens = 634_000L,
                outputTokens = 410L,
                totalTokens = 634_410L,
                ttftMs = 8_400L,
                streamMs = 1_000L,
                totalLatencyMs = 9_400L,
                dnsAuthMs = 48L,
            ),
        )
        val smart = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"day","sloMode":"smart"}"""))
        val sum = smart.getJSONObject("summary")
        assertEquals("operational", sum.getString("serviceStatus"))
        assertEquals(410.0, sum.getDouble("decodeTokPerSec"), 0.1)
        assertEquals(75_476.2, sum.getDouble("prefillTokPerSec"), 1.0)
        assertEquals(634_000L, sum.getLong("avgPromptTokens"))
        assertEquals(9_400L, sum.getLong("p99Ms"))

        val strict = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"day","sloMode":"strict"}"""))
        assertEquals("degraded", strict.getJSONObject("summary").getString("serviceStatus"))
    }

    @Test
    fun v2FinOpsReasoningSseThinkingRangesAndSidecarMerge() {
        val now = System.currentTimeMillis()
        // SSE thinking + visible output + finishReason capture
        val out = ByteArrayOutputStream()
        val cap = AiTelemetryStore.CaptureOutputStream(out, isStream = true, startMsOverride = now - 600L)
        val firstChunk = (
            "data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hmm\",\"thought\":true}]}}]}}\n"
            ).toByteArray(StandardCharsets.UTF_8)
        cap.observeRaw(firstChunk, 0, firstChunk.size)
        Thread.sleep(25)
        val secondChunk = (
                "data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"ok\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":100000,\"candidatesTokenCount\":200,\"thoughtsTokenCount\":500,\"cachedContentTokenCount\":40000,\"totalTokenCount\":100700}}}\n"
            ).toByteArray(StandardCharsets.UTF_8)
        cap.observeRaw(secondChunk, 0, secondChunk.size)
        Thread.sleep(25)
        cap.finish(
            null,
            AiTelemetryStore.Record(
                modelId = "gemini-helium-high",
                provider = "google",
                accountId = "google:main",
                pool = "google",
                status = 200,
            ),
        )
        val afterSse = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"hour","limit":10}"""))
        val rec = afterSse.getJSONArray("recent").getJSONObject(0)
        assertEquals("STOP", rec.getString("finishReason"))
        assertTrue(rec.optLong("thinkingMs", 0L) >= 0L)
        assertEquals(500L, afterSse.getJSONObject("summary").getLong("reasoningTokens"))
        assertEquals(60_000L, afterSse.getJSONObject("summary").getLong("uncachedInputTokens"))
        assertTrue(afterSse.getJSONObject("summary").getDouble("estCostUsd") > 0.0)
        assertTrue(afterSse.getJSONObject("summary").getDouble("cacheSavingsUsd") > 0.0)
        assertEquals(5, afterSse.getJSONArray("contextHistogram").length())
        assertTrue(afterSse.has("punchcard"))
        assertTrue(afterSse.has("errorTaxonomy"))
        assertTrue(afterSse.has("uptimeSlots"))
        assertTrue(afterSse.getJSONArray("insights").length() > 0)

        // Custom price override recomputes cost
        val origCost = afterSse.getJSONObject("summary").getDouble("estCostUsd")
        val over = JSONObject(
            AiTelemetryStore.queryJson(
                null,
                """{"range":"day","prices":{"gemini-helium-high":{"input":10,"cachedInput":1,"output":20,"reasoning":20}}}""",
            ),
        )
        assertTrue(over.getJSONObject("summary").getDouble("estCostUsd") > origCost)

        // Extended ranges
        for (rng in listOf("15m", "6h", "week")) {
            val rs = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"$rng"}"""))
            assertTrue(rs.getJSONArray("series").length() > 0)
            assertEquals(1L, rs.getJSONObject("summary").getLong("requestCount"))
        }

        // Merge v2 Go sidecar raw bucket
        val hourKey = utcDay(now).let { SimpleDateFormat("yyyy-MM-dd'T'HH", Locale.US).apply { timeZone = TimeZone.getTimeZone("UTC") }.format(Date(now)) }
        val hourlyRaw = JSONObject().put(
            "sidecar_key",
            JSONObject()
                .put("b", hourKey).put("t", (now / 3_600_000L) * 3_600_000L)
                .put("m", "deepseek-v4.1-flash").put("ml", "deepseek-v4.1-flash")
                .put("pr", "commandcode").put("a", "byok:prof_cc").put("al", "CommandCode").put("p", "byok")
                .put("in", 1000L).put("uin", 1000L).put("out", 200L).put("ca", 0L).put("re", 150L).put("tot", 1200L)
                .put("cost", 0.00025).put("csav", 0.0).put("pin", 1000L).put("pttft", 200L).put("dout", 200L).put("dstr", 1000L)
                .put("req", 1L).put("ok", 1L).put("err", 0L).put("rl", 0L)
                .put("lat", 1200L).put("ttft", 200L).put("tc", 1L)
                .put("tps", 200.0).put("tpsc", 1L).put("tpso", 200L).put("tpsd", 1000L)
                .put("ls", 200).put("lm", now - 1000L),
        )
        val sidecar = AiTelemetryStore.SidecarTelemetryPayload(
            rawJson = JSONObject().put("hourly", hourlyRaw).put("daily", JSONObject()).put("recent", JSONArray()),
        )
        val merged = JSONObject(AiTelemetryStore.queryJson(null, """{"range":"day"}""", sidecar))
        assertEquals(2L, merged.getJSONObject("summary").getLong("requestCount"))
        assertEquals(650L, merged.getJSONObject("summary").getLong("reasoningTokens"))
        assertEquals(61_000L, merged.getJSONObject("summary").getLong("uncachedInputTokens"))
    }

    private fun utcDay(ts: Long): String =
        SimpleDateFormat("yyyy-MM-dd", Locale.US).apply { timeZone = TimeZone.getTimeZone("UTC") }.format(Date(ts))
}
