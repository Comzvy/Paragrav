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
        assertEquals("runtime/ai_telemetry_v1.json", GoByokSidecar.sidecarTelemetryFile(File(".")).path.removePrefix("./"))
    }
}
