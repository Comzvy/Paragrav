package com.paragrav.ai

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.io.PipedInputStream
import java.io.PipedOutputStream
import java.nio.charset.StandardCharsets
import java.util.ArrayList

/**
 * Pure-JVM unit tests for [GeminiWireTranslator]: explicit JSON `null`
 * handling, zero/empty usage fallback, base64 image prompt token estimation,
 * Anthropic cache token summation and SSE `error` abort, OpenAI EOF tool-call
 * flushing, deterministic `TreeMap` tool-call ordering, Stage A/B/C compaction,
 * KV-cache prefix stability, and SSE keepalive.
 */
class GeminiWireTranslatorTest {

    private var passed = 0

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (if (expected == null) actual != null else expected != actual) {
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) {
            throw AssertionError("$label: expected true")
        }
        passed++
    }

    private fun assertFalse(label: String, cond: Boolean) {
        if (cond) {
            throw AssertionError("$label: expected false")
        }
        passed++
    }

    @Throws(Exception::class)
    private fun extractSseResponses(wire: String): List<JSONObject> {
        val out = ArrayList<JSONObject>()
        for (line in wire.split(Regex("\r?\n"))) {
            if (line.startsWith("data: ")) {
                val json = line.substring(6).trim()
                if (json.isNotEmpty()) {
                    val wrap = JSONObject(json)
                    val resp = wrap.optJSONObject("response")
                    if (resp != null) {
                        out.add(resp)
                    }
                }
            }
        }
        return out
    }

    @Throws(Exception::class)
    private fun testExplicitJsonNullFieldsNeverEmitLiteralNull() {
        val sse = "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"think1\",\"content\":null},\"finish_reason\":null}]}\n\n" +
            "data: {\"choices\":[{\"delta\":{\"reasoning_content\":null,\"reasoning\":\"think2\",\"content\":null},\"finish_reason\":null}]}\n\n" +
            "data: {\"choices\":[{\"delta\":{\"reasoning_content\":null,\"reasoning\":null,\"content\":\"hello\"},\"finish_reason\":null}]}\n\n" +
            "data: {\"choices\":[{\"delta\":{\"content\":null,\"tool_calls\":[{\"index\":0,\"id\":null,\"function\":{\"name\":\"search\",\"arguments\":null}}]},\"finish_reason\":null}]}\n\n" +
            "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_abc\",\"function\":{\"name\":null,\"arguments\":\"{\\\"q\\\":\\\"hi\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n" +
            "data: [DONE]\n\n"

        val baos = ByteArrayOutputStream()
        GeminiWireTranslator.streamOpenAiSseToCloudCode(
            ByteArrayInputStream(sse.toByteArray(StandardCharsets.UTF_8)), baos, null, 25
        )
        val wire = String(baos.toByteArray(), StandardCharsets.UTF_8)
        assertFalse("OpenAI SSE never emits literal \"null\" text", wire.contains("\"text\":\"null\""))
        assertTrue("OpenAI SSE ends with chunk terminator", wire.endsWith("0\r\n\r\n"))

        val events = extractSseResponses(wire)
        val thoughts = ArrayList<String>()
        val texts = ArrayList<String>()
        var toolCall: JSONObject? = null
        for (ev in events) {
            val cands = ev.optJSONArray("candidates")
            if (cands == null || cands.length() == 0) continue
            val parts = cands.getJSONObject(0).getJSONObject("content").getJSONArray("parts")
            for (i in 0 until parts.length()) {
                val p = parts.getJSONObject(i)
                if (p.has("text")) {
                    if (p.optBoolean("thought", false)) {
                        thoughts.add(p.getString("text"))
                    } else {
                        texts.add(p.getString("text"))
                    }
                }
                if (p.has("functionCall")) {
                    toolCall = p.getJSONObject("functionCall")
                }
            }
        }
        assertEq("exact 2 thought chunks (no literal null)", 2, thoughts.size)
        assertEq("thought[0]", "think1", thoughts[0])
        assertEq("thought[1] fell back from null reasoning_content to reasoning", "think2", thoughts[1])
        assertEq("exact 1 text chunk (no literal null)", 1, texts.size)
        assertEq("text[0]", "hello", texts[0])
        assertTrue("toolCall present", toolCall != null)
        assertEq("toolCall id", "call_abc", toolCall!!.getString("id"))
        assertEq("toolCall name preserved over later null", "search", toolCall.getString("name"))
        assertEq("toolCall args parsed cleanly", "hi", toolCall.getJSONObject("args").getString("q"))

        // OpenAI JSON with explicit null fields
        val oaiJson = JSONObject(
            "{\"choices\":[{\"finish_reason\":null,\"message\":{" +
                "\"content\":null,\"reasoning_content\":null,\"reasoning\":null," +
                "\"tool_calls\":[{\"id\":null,\"function\":{\"name\":\"ping\",\"arguments\":null}}]}}]}"
        )
        val ccJson = GeminiWireTranslator.convertOpenAiJsonToCloudCode(oaiJson, 30)
        val ccStr = ccJson.toString()
        assertFalse("OpenAI JSON never emits literal \"null\" text", ccStr.contains("\"text\":\"null\""))
        val jsonParts = ccJson.getJSONObject("response")
            .getJSONArray("candidates").getJSONObject(0)
            .getJSONObject("content").getJSONArray("parts")
        assertEq("only 1 functionCall part (no null text/thought parts)", 1, jsonParts.length())
        assertEq(
            "fallback tool id used when id is null",
            "call_0",
            jsonParts.getJSONObject(0).getJSONObject("functionCall").getString("id")
        )

        // Anthropic SSE with explicit null fields
        val anthNullSse = "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":null}}\n\n" +
            "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":null}}\n\n" +
            "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\n" +
            "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":null},\"usage\":{\"output_tokens\":1}}\n\n" +
            "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n"
        val anthOut = ByteArrayOutputStream()
        GeminiWireTranslator.streamAnthropicSseToCloudCode(
            ByteArrayInputStream(anthNullSse.toByteArray(StandardCharsets.UTF_8)), anthOut, null, 15
        )
        val anthWire = String(anthOut.toByteArray(), StandardCharsets.UTF_8)
        assertFalse("Anthropic SSE never emits literal \"null\" text", anthWire.contains("\"text\":\"null\""))
        assertTrue("Anthropic SSE kept valid text", anthWire.contains("\"text\":\"ok\""))
    }

    @Throws(Exception::class)
    private fun testZeroUsageTriggersFallbackAndPositiveUsagePreserved() {
        val zeroUsageSse = "data: {\"choices\":[{\"delta\":{\"content\":\"Hello world!\"},\"finish_reason\":null}],\"usage\":{}}\n\n" +
            "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":0,\"completion_tokens\":0,\"total_tokens\":0}}\n\n" +
            "data: [DONE]\n\n"
        val out1 = ByteArrayOutputStream()
        GeminiWireTranslator.streamOpenAiSseToCloudCode(
            ByteArrayInputStream(zeroUsageSse.toByteArray(StandardCharsets.UTF_8)), out1, null, 120
        )
        val ev1 = extractSseResponses(String(out1.toByteArray(), StandardCharsets.UTF_8))
        var finalUsage: JSONObject? = null
        var usageCount = 0
        for (ev in ev1) {
            if (ev.has("usageMetadata")) {
                usageCount++
                finalUsage = ev.getJSONObject("usageMetadata")
            }
        }
        assertEq("exactly 1 fallback usageMetadata emitted", 1, usageCount)
        assertEq("fallback promptTokenCount == 120", 120, finalUsage!!.getInt("promptTokenCount"))
        assertEq("fallback candidatesTokenCount == 3 for 12 chars", 3, finalUsage.getInt("candidatesTokenCount"))
        assertEq("fallback totalTokenCount == 123", 123, finalUsage.getInt("totalTokenCount"))

        val realUsageSse = "data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"},\"finish_reason\":\"stop\"}]}\n\n" +
            "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":80,\"completion_tokens\":12,\"total_tokens\":92,\"prompt_tokens_details\":{\"cached_tokens\":40}}}\n\n" +
            "data: [DONE]\n\n"
        val out2 = ByteArrayOutputStream()
        GeminiWireTranslator.streamOpenAiSseToCloudCode(
            ByteArrayInputStream(realUsageSse.toByteArray(StandardCharsets.UTF_8)), out2, null, 999
        )
        val ev2 = extractSseResponses(String(out2.toByteArray(), StandardCharsets.UTF_8))
        var realUm: JSONObject? = null
        var realUsageCount = 0
        for (ev in ev2) {
            if (ev.has("usageMetadata")) {
                realUsageCount++
                realUm = ev.getJSONObject("usageMetadata")
            }
        }
        assertEq("single real usageMetadata emitted", 1, realUsageCount)
        assertEq("real promptTokenCount", 80, realUm!!.getInt("promptTokenCount"))
        assertEq("real candidatesTokenCount", 12, realUm.getInt("candidatesTokenCount"))
        assertEq("real cachedContentTokenCount", 40, realUm.getInt("cachedContentTokenCount"))

        val oaiZeroJson = JSONObject(
            "{\"choices\":[{\"finish_reason\":\"stop\",\"message\":{\"content\":\"abcdefgh\"}}]," +
                "\"usage\":{\"prompt_tokens\":0,\"completion_tokens\":0}}"
        )
        val ccZero = GeminiWireTranslator.convertOpenAiJsonToCloudCode(oaiZeroJson, 64)
        val umZero = ccZero.getJSONObject("response").getJSONObject("usageMetadata")
        assertEq("JSON zero usage falls back promptTokenCount", 64, umZero.getInt("promptTokenCount"))
        assertEq("JSON zero usage falls back candidatesTokenCount", 2, umZero.getInt("candidatesTokenCount"))
    }

    @Throws(Exception::class)
    private fun testEstimatePromptTokensExcludesBase64Images() {
        val bigBase64 = "A".repeat(200_000)

        val geminiReq = JSONObject()
        val gParts = JSONArray()
        gParts.put(JSONObject().put("text", "Describe this screenshot"))
        gParts.put(
            JSONObject().put(
                "inlineData",
                JSONObject().put("mimeType", "image/png").put("data", bigBase64)
            )
        )
        geminiReq.put("contents", JSONArray().put(JSONObject().put("role", "user").put("parts", gParts)))
        val geminiEst = GeminiWireTranslator.estimatePromptTokens(geminiReq)
        assertTrue(
            "Gemini 200KB base64 image estimated near 258 + text (got $geminiEst)",
            geminiEst >= GeminiWireTranslator.VISION_TOKENS_PER_IMAGE && geminiEst < 500
        )

        val oaiReq = GeminiWireTranslator.geminiToOpenAiRequest(geminiReq, "gpt-4o", true)
        val oaiEst = GeminiWireTranslator.estimatePromptTokens(oaiReq)
        assertTrue(
            "OpenAI 200KB base64 image estimated near 258 + text (got $oaiEst)",
            oaiEst >= GeminiWireTranslator.VISION_TOKENS_PER_IMAGE && oaiEst < 500
        )

        val anthReq = GeminiWireTranslator.geminiToAnthropicRequest(geminiReq, "claude-sonnet-4", null, true)
        val anthEst = GeminiWireTranslator.estimatePromptTokens(anthReq)
        assertTrue(
            "Anthropic 200KB base64 image estimated near 258 + text (got $anthEst)",
            anthEst >= GeminiWireTranslator.VISION_TOKENS_PER_IMAGE && anthEst < 500
        )

        gParts.put(
            JSONObject().put(
                "inlineData",
                JSONObject().put("mimeType", "image/jpeg").put("data", bigBase64)
            )
        )
        val twoImgEst = GeminiWireTranslator.estimatePromptTokens(geminiReq)
        assertTrue(
            "Two images charge ~2x vision tokens (got $twoImgEst)",
            twoImgEst >= 2 * GeminiWireTranslator.VISION_TOKENS_PER_IMAGE && twoImgEst < 800
        )

        val textReq = JSONObject().put("prompt", "x".repeat(800))
        val textEst = GeminiWireTranslator.estimatePromptTokens(textReq)
        assertTrue("800-char text request ~200 tokens (got $textEst)", textEst in 190..260)
    }

    @Throws(Exception::class)
    private fun testAnthropicCacheTokensAndSseErrorAbort() {
        val anthCacheSse = "data: {\"type\":\"message_start\",\"message\":{\"usage\":{" +
            "\"input_tokens\":10,\"cache_creation_input_tokens\":100,\"cache_read_input_tokens\":250}}}\n\n" +
            "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"cached reply\"}}\n\n" +
            "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":40}}\n\n"
        val okOut = ByteArrayOutputStream()
        GeminiWireTranslator.streamAnthropicSseToCloudCode(
            ByteArrayInputStream(anthCacheSse.toByteArray(StandardCharsets.UTF_8)), okOut, null, 10
        )
        val okWire = String(okOut.toByteArray(), StandardCharsets.UTF_8)
        assertTrue("clean Anthropic stream ends with 0 terminator", okWire.endsWith("0\r\n\r\n"))
        val events = extractSseResponses(okWire)
        var um: JSONObject? = null
        for (ev in events) {
            if (ev.has("usageMetadata")) um = ev.getJSONObject("usageMetadata")
        }
        assertTrue("Anthropic SSE emitted usageMetadata", um != null)
        assertEq("Anthropic SSE summed promptTokenCount", 360, um!!.getInt("promptTokenCount"))
        assertEq("Anthropic SSE candidatesTokenCount", 40, um.getInt("candidatesTokenCount"))
        assertEq("Anthropic SSE totalTokenCount", 400, um.getInt("totalTokenCount"))
        assertEq("Anthropic SSE cachedContentTokenCount", 250, um.getInt("cachedContentTokenCount"))

        val anthJson = JSONObject(
            "{\"content\":[{\"type\":\"text\",\"text\":\"ok\"}],\"stop_reason\":\"end_turn\"," +
                "\"usage\":{\"input_tokens\":10,\"cache_creation_input_tokens\":50," +
                "\"cache_read_input_tokens\":90,\"output_tokens\":20}}"
        )
        val ccAnth = GeminiWireTranslator.convertAnthropicJsonToCloudCode(anthJson, 5)
        val anthUm = ccAnth.getJSONObject("response").getJSONObject("usageMetadata")
        assertEq("Anthropic JSON summed promptTokenCount", 150, anthUm.getInt("promptTokenCount"))
        assertEq("Anthropic JSON cachedContentTokenCount", 90, anthUm.getInt("cachedContentTokenCount"))

        val anthErrSse = "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":10}}}\n\n" +
            "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"partial\"}}\n\n" +
            "data: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n"
        val errOut = ByteArrayOutputStream()
        var caught: IOException? = null
        try {
            GeminiWireTranslator.streamAnthropicSseToCloudCode(
                ByteArrayInputStream(anthErrSse.toByteArray(StandardCharsets.UTF_8)), errOut, null, 50
            )
        } catch (e: IOException) {
            caught = e
        }
        assertTrue("Anthropic SSE error threw IOException", caught != null)
        assertTrue(
            "error message includes upstream error type",
            caught!!.message != null && caught.message!!.contains("overloaded_error")
        )
        val errWire = String(errOut.toByteArray(), StandardCharsets.UTF_8)
        assertFalse("Anthropic SSE error omits 0 terminator", errWire.contains("0\r\n\r\n"))
        assertFalse("Anthropic SSE error omits synthetic usageMetadata", errWire.contains("usageMetadata"))
    }

    @Throws(Exception::class)
    private fun testOpenAiEofToolFlushAndTreeMapOrdering() {
        val sse = "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":2,\"id\":\"c2\",\"function\":{\"name\":\"tool_two\",\"arguments\":\"{\\\"n\\\":2}\"}}]},\"finish_reason\":null}]}\n\n" +
            "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c0\",\"function\":{\"name\":\"tool_zero\",\"arguments\":\"{\\\"n\\\":0}\"}}]},\"finish_reason\":null}]}\n\n" +
            "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":1,\"id\":\"c1\",\"function\":{\"name\":\"tool_one\",\"arguments\":\"{\\\"n\\\":1}\"}}]},\"finish_reason\":null}]}\n\n"

        val out = ByteArrayOutputStream()
        GeminiWireTranslator.streamOpenAiSseToCloudCode(
            ByteArrayInputStream(sse.toByteArray(StandardCharsets.UTF_8)), out, null, 40
        )
        val wire = String(out.toByteArray(), StandardCharsets.UTF_8)
        assertTrue("clean EOF emits chunk terminator", wire.endsWith("0\r\n\r\n"))

        val events = extractSseResponses(wire)
        val names = ArrayList<String>()
        for (ev in events) {
            val cands = ev.optJSONArray("candidates")
            if (cands == null || cands.length() == 0) continue
            val parts = cands.getJSONObject(0).getJSONObject("content").getJSONArray("parts")
            for (i in 0 until parts.length()) {
                val fc = parts.getJSONObject(i).optJSONObject("functionCall")
                if (fc != null) names.add(fc.getString("name"))
            }
        }
        assertEq("all 3 pending tool calls flushed on EOF without [DONE]", 3, names.size)
        assertEq("TreeMap order [0]", "tool_zero", names[0])
        assertEq("TreeMap order [1]", "tool_one", names[1])
        assertEq("TreeMap order [2]", "tool_two", names[2])
    }

    @Throws(Exception::class)
    private fun testFifoSameNameToolCallsAndToolNameAndEmptyContent() {
        val req = JSONObject()
            .put(
                "contents",
                JSONArray()
                    .put(
                        JSONObject().put("role", "user").put(
                            "parts",
                            JSONArray().put(JSONObject().put("text", "read both"))
                        )
                    )
                    .put(
                        JSONObject().put("role", "model").put(
                            "parts",
                            JSONArray()
                                .put(
                                    JSONObject().put(
                                        "functionCall",
                                        JSONObject().put("name", "read_file").put("id", "call_first")
                                            .put("args", JSONObject().put("path", "a.txt"))
                                    )
                                )
                                .put(
                                    JSONObject().put(
                                        "functionCall",
                                        JSONObject().put("name", "read_file").put("id", "call_second")
                                            .put("args", JSONObject().put("path", "b.txt"))
                                    )
                                )
                        )
                    )
                    .put(
                        JSONObject().put("role", "user").put(
                            "parts",
                            JSONArray()
                                .put(
                                    JSONObject().put(
                                        "functionResponse",
                                        JSONObject().put("name", "read_file")
                                            .put("response", JSONObject().put("text", "A"))
                                    )
                                )
                                .put(
                                    JSONObject().put(
                                        "functionResponse",
                                        JSONObject().put("name", "read_file")
                                            .put("response", JSONObject().put("text", "B"))
                                    )
                                )
                        )
                    )
            )
        val oai = GeminiWireTranslator.geminiToOpenAiRequest(req, "local-model", false, null, "custom")
        val msgs = oai.getJSONArray("messages")
        val asst = msgs.getJSONObject(1)
        assertEq("assistant tool-call content is empty string not null", "", asst.getString("content"))
        assertFalse("assistant tool-call content is not JSONObject.NULL", asst.isNull("content"))

        val t1 = msgs.getJSONObject(2)
        val t2 = msgs.getJSONObject(3)
        assertEq("FIFO first tool_call_id", "call_first", t1.getString("tool_call_id"))
        assertEq("FIFO first tool name", "read_file", t1.getString("name"))
        assertEq("FIFO second tool_call_id", "call_second", t2.getString("tool_call_id"))
        assertEq("FIFO second tool name", "read_file", t2.getString("name"))

        val modelFrReq = JSONObject()
            .put(
                "contents",
                JSONArray().put(
                    JSONObject().put("role", "model").put(
                        "parts",
                        JSONArray()
                            .put(
                                JSONObject().put(
                                    "functionCall",
                                    JSONObject().put("name", "grep").put("id", "g1").put("args", JSONObject())
                                )
                            )
                            .put(
                                JSONObject().put(
                                    "functionResponse",
                                    JSONObject().put("name", "grep").put("response", JSONObject().put("ok", true))
                                )
                            )
                    )
                )
            )
        val mMsgs = GeminiWireTranslator.geminiToOpenAiRequest(modelFrReq, "m", false, null, "custom")
            .getJSONArray("messages")
        assertEq("model-turn tool_call_id matched FIFO", "g1", mMsgs.getJSONObject(1).getString("tool_call_id"))
        assertEq("model-turn tool msg includes name", "grep", mMsgs.getJSONObject(1).getString("name"))
    }

    @Throws(Exception::class)
    private fun testStrictMalformedToolArgsSkippedInSseAndNonStream() {
        assertTrue("null rawArgs -> empty JSONObject", GeminiWireTranslator.parseStrictToolArgs(null) != null)
        assertTrue("blank rawArgs -> empty JSONObject", GeminiWireTranslator.parseStrictToolArgs("   ") != null)
        assertTrue("malformed rawArgs -> null", GeminiWireTranslator.parseStrictToolArgs("{broken") == null)

        val resp = JSONObject().put(
            "choices",
            JSONArray().put(
                JSONObject().put("finish_reason", "tool_calls").put(
                    "message",
                    JSONObject().put(
                        "tool_calls",
                        JSONArray().put(
                            JSONObject().put("id", "tc1").put(
                                "function",
                                JSONObject().put("name", "bad_tool").put("arguments", "{not json")
                            )
                        )
                    )
                )
            )
        )
        val cc = GeminiWireTranslator.convertOpenAiJsonToCloudCode(resp)
        val parts = cc.getJSONObject("response").getJSONArray("candidates")
            .getJSONObject(0).getJSONObject("content").getJSONArray("parts")
        assertFalse("non-stream malformed args omits functionCall", parts.getJSONObject(0).has("functionCall"))
        assertEq(
            "non-stream malformed args emits skip text",
            "[Tool call 'bad_tool' skipped: malformed JSON arguments from model]",
            parts.getJSONObject(0).getString("text")
        )

        val sse = "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"tc2\",\"function\":{\"name\":\"bad_sse\",\"arguments\":\"{bad\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n" +
            "data: [DONE]\n\n"
        val out = ByteArrayOutputStream()
        GeminiWireTranslator.streamOpenAiSseToCloudCode(
            ByteArrayInputStream(sse.toByteArray(StandardCharsets.UTF_8)), out, null, 10
        )
        val events = extractSseResponses(String(out.toByteArray(), StandardCharsets.UTF_8))
        var foundSkip = false
        var foundFc = false
        for (ev in events) {
            val cands = ev.optJSONArray("candidates")
            if (cands == null || cands.length() == 0) continue
            val ep = cands.getJSONObject(0).getJSONObject("content").getJSONArray("parts")
            for (i in 0 until ep.length()) {
                val p = ep.getJSONObject(i)
                if (p.has("functionCall")) foundFc = true
                if ("[Tool call 'bad_sse' skipped: malformed JSON arguments from model]" == p.optString("text")) {
                    foundSkip = true
                }
            }
        }
        assertFalse("SSE malformed args omits functionCall", foundFc)
        assertTrue("SSE malformed args emits skip text", foundSkip)
    }

    @Throws(Exception::class)
    private fun testToolConfigAndResponseSchemaForwarding() {
        val base = JSONObject().put(
            "contents",
            JSONArray().put(
                JSONObject().put("role", "user").put(
                    "parts",
                    JSONArray().put(JSONObject().put("text", "hi"))
                )
            )
        )

        val noneReq = JSONObject(base.toString()).put(
            "toolConfig",
            JSONObject().put("functionCallingConfig", JSONObject().put("mode", "NONE"))
        )
        assertEq(
            "toolConfig NONE -> none",
            "none",
            GeminiWireTranslator.geminiToOpenAiRequest(noneReq, "m", false, null, "custom").getString("tool_choice")
        )

        val autoReq = JSONObject(base.toString()).put(
            "tool_config",
            JSONObject().put("function_calling_config", JSONObject().put("mode", "AUTO"))
        )
        assertEq(
            "tool_config AUTO -> auto",
            "auto",
            GeminiWireTranslator.geminiToOpenAiRequest(autoReq, "m", false, null, "custom").getString("tool_choice")
        )

        val anyOneReq = JSONObject(base.toString()).put(
            "toolConfig",
            JSONObject().put(
                "functionCallingConfig",
                JSONObject().put("mode", "ANY").put("allowedFunctionNames", JSONArray().put("read_file"))
            )
        )
        val choiceOne = GeminiWireTranslator.geminiToOpenAiRequest(anyOneReq, "m", false, null, "custom")
            .getJSONObject("tool_choice")
        assertEq("ANY(1) type", "function", choiceOne.getString("type"))
        assertEq("ANY(1) function name", "read_file", choiceOne.getJSONObject("function").getString("name"))

        val anyTwoReq = JSONObject(base.toString()).put(
            "toolConfig",
            JSONObject().put(
                "functionCallingConfig",
                JSONObject().put("mode", "ANY").put("allowedFunctionNames", JSONArray().put("read_file").put("grep"))
            )
        )
        assertEq(
            "ANY(2) -> required",
            "required",
            GeminiWireTranslator.geminiToOpenAiRequest(anyTwoReq, "m", false, null, "custom").getString("tool_choice")
        )

        val jsonObjReq = JSONObject(base.toString()).put(
            "generationConfig",
            JSONObject().put("responseMimeType", "application/json")
        )
        assertEq(
            "json_object format",
            "json_object",
            GeminiWireTranslator.geminiToOpenAiRequest(jsonObjReq, "m", false, null, "custom")
                .getJSONObject("response_format").getString("type")
        )

        val schemaReq = JSONObject(base.toString()).put(
            "generation_config",
            JSONObject()
                .put("response_mime_type", "application/json")
                .put(
                    "response_schema",
                    JSONObject().put("type", "OBJECT").put(
                        "properties",
                        JSONObject().put("ans", JSONObject().put("type", "STRING"))
                    )
                )
        )
        val rf = GeminiWireTranslator.geminiToOpenAiRequest(schemaReq, "m", false, null, "custom")
            .getJSONObject("response_format")
        assertEq("json_schema format type", "json_schema", rf.getString("type"))
        assertEq("json_schema name", "response", rf.getJSONObject("json_schema").getString("name"))
        assertEq(
            "normalized schema type",
            "object",
            rf.getJSONObject("json_schema").getJSONObject("schema").getString("type")
        )
        assertEq(
            "normalized nested schema type",
            "string",
            rf.getJSONObject("json_schema").getJSONObject("schema")
                .getJSONObject("properties").getJSONObject("ans").getString("type")
        )
    }

    @Throws(Exception::class)
    private fun testSanitizeOpenAiMessages() {
        val req = JSONObject().put(
            "messages",
            JSONArray()
                .put(JSONObject().put("role", "tool").put("tool_call_id", "orphan").put("content", "drop me"))
                .put(
                    JSONObject().put("role", "assistant").put("content", "").put(
                        "tool_calls",
                        JSONArray()
                            .put(
                                JSONObject().put("id", "c1").put("type", "function")
                                    .put("function", JSONObject().put("name", "a").put("arguments", "{bad"))
                            )
                            .put(
                                JSONObject().put("id", "c2").put("type", "function")
                                    .put("function", JSONObject().put("name", "b").put("arguments", ""))
                            )
                    )
                )
                .put(JSONObject().put("role", "tool").put("tool_call_id", "c1").put("content", ""))
        )
        GeminiWireTranslator.sanitizeOpenAiMessages(req)
        val msgs = req.getJSONArray("messages")
        assertEq("sanitized length (assistant + c1 + synthetic c2)", 3, msgs.length())
        val tcs = msgs.getJSONObject(0).getJSONArray("tool_calls")
        assertEq("malformed args repaired to {}", "{}", tcs.getJSONObject(0).getJSONObject("function").getString("arguments"))
        assertEq("blank args repaired to {}", "{}", tcs.getJSONObject(1).getJSONObject("function").getString("arguments"))
        assertEq("empty tool content filled", "(no output)", msgs.getJSONObject(1).getString("content"))
        assertEq("dangling tool_call gets synthetic output", "c2", msgs.getJSONObject(2).getString("tool_call_id"))
    }

    @Throws(Exception::class)
    private fun testCompactOpenAiRequestForLocal() {
        val longDesc = "x".repeat(250)
        val tools = JSONArray()
        for (i in 0 until 25) {
            tools.put(
                JSONObject().put("type", "function").put(
                    "function",
                    JSONObject()
                        .put("name", "misc_tool_$i")
                        .put("description", longDesc)
                        .put(
                            "parameters",
                            JSONObject().put("type", "object").put(
                                "properties",
                                JSONObject().put(
                                    "p",
                                    JSONObject().put("type", "string").put("description", longDesc)
                                )
                            )
                        )
                )
            )
        }
        val prio = arrayOf("read_file", "write_file", "edit_file", "run_command", "grep")
        for (name in prio) {
            tools.put(
                JSONObject().put("type", "function").put(
                    "function",
                    JSONObject().put("name", name).put("description", longDesc)
                )
            )
        }
        val req = JSONObject().put("tools", tools)
        GeminiWireTranslator.compactOpenAiRequestForLocal(req, 10)
        val outTools = req.getJSONArray("tools")
        assertEq("tools capped at 10", 10, outTools.length())
        assertEq("priority tool retained first", "read_file", outTools.getJSONObject(0).getJSONObject("function").getString("name"))
        assertEq("priority tool grep retained", "grep", outTools.getJSONObject(4).getJSONObject("function").getString("name"))
        val dLen = outTools.getJSONObject(0).getJSONObject("function").getString("description").length
        assertTrue("tool description truncated <= 160", dLen <= 160)
        val nestedLen = outTools.getJSONObject(5).getJSONObject("function")
            .getJSONObject("parameters").getJSONObject("properties").getJSONObject("p")
            .getString("description").length
        assertTrue("nested param description truncated <= 160", nestedLen <= 160)

        val reqMin = JSONObject().put("tools", tools)
        GeminiWireTranslator.compactOpenAiRequestForLocal(reqMin, 3)
        assertEq("maxTools min clamped to 8", 8, reqMin.getJSONArray("tools").length())

        val toolsWithForced = JSONArray()
        for (i in 0 until 15) {
            toolsWithForced.put(
                JSONObject().put("type", "function").put(
                    "function",
                    JSONObject().put("name", "read_file_$i").put("description", "prio")
                )
            )
        }
        toolsWithForced.put(
            JSONObject().put("type", "function").put(
                "function",
                JSONObject().put("name", "my_special_tool").put("description", "forced")
            )
        )
        val reqForced = JSONObject()
            .put("tools", toolsWithForced)
            .put(
                "tool_choice",
                JSONObject().put("type", "function").put("function", JSONObject().put("name", "my_special_tool"))
            )
        GeminiWireTranslator.compactOpenAiRequestForLocal(reqForced, 8)
        val outForced = reqForced.getJSONArray("tools")
        assertEq("forced tool_choice cap respected", 8, outForced.length())
        assertEq(
            "forced tool_choice retained at index 0",
            "my_special_tool",
            outForced.getJSONObject(0).getJSONObject("function").getString("name")
        )
    }

    @Throws(Exception::class)
    private fun testStrictToolArgsRejectsTrailingGarbageAndNonObjects() {
        assertTrue("trailing garbage rejected", GeminiWireTranslator.parseStrictToolArgs("{\"a\":1} trailing") == null)
        assertTrue("concatenated objects rejected", GeminiWireTranslator.parseStrictToolArgs("{\"a\":1}{\"b\":2}") == null)
        assertTrue("json array rejected", GeminiWireTranslator.parseStrictToolArgs("[1,2,3]") == null)
        assertTrue("json string rejected", GeminiWireTranslator.parseStrictToolArgs("\"hello\"") == null)
        val ok = GeminiWireTranslator.parseStrictToolArgs("  {\"a\":1}  ")
        assertTrue("valid object with whitespace accepted", ok != null && ok.getInt("a") == 1)
    }

    @Throws(Exception::class)
    private fun testExplicitFrIdDequeuesPendingAndNullResponseAndFileData() {
        val req = JSONObject().put(
            "contents",
            JSONArray()
                .put(
                    JSONObject().put("role", "model").put(
                        "parts",
                        JSONArray()
                            .put(
                                JSONObject().put(
                                    "functionCall",
                                    JSONObject().put("name", "read_file").put("id", "call_1")
                                        .put("args", JSONObject().put("path", "a"))
                                )
                            )
                            .put(
                                JSONObject().put(
                                    "functionCall",
                                    JSONObject().put("name", "read_file").put("id", "call_2")
                                        .put("args", JSONObject().put("path", "b"))
                                )
                            )
                    )
                )
                .put(
                    JSONObject().put("role", "user").put(
                        "parts",
                        JSONArray()
                            .put(
                                JSONObject().put(
                                    "functionResponse",
                                    JSONObject().put("name", "read_file").put("id", "call_1")
                                        .put("response", JSONObject.NULL)
                                )
                            )
                            .put(
                                JSONObject().put(
                                    "functionResponse",
                                    JSONObject().put("name", "read_file")
                                        .put("response", JSONObject().put("ok", true))
                                )
                            )
                            .put(
                                JSONObject().put(
                                    "fileData",
                                    JSONObject().put("mimeType", "application/pdf")
                                        .put("fileUri", "gs://bucket/doc.pdf")
                                )
                            )
                    )
                )
        )
        val oai = GeminiWireTranslator.geminiToOpenAiRequest(req, "m", false, null, "custom")
        val msgs = oai.getJSONArray("messages")
        assertEq("explicit call_1 matched", "call_1", msgs.getJSONObject(1).getString("tool_call_id"))
        assertEq("null response becomes {} not 'null'", "{}", msgs.getJSONObject(1).getString("content"))
        assertEq("id-less second response gets call_2 not duplicate call_1", "call_2", msgs.getJSONObject(2).getString("tool_call_id"))
        assertTrue("fileData emitted as text note", msgs.getJSONObject(3).getString("content").contains("application/pdf"))
    }

    @Throws(Exception::class)
    private fun testStripUnsupportedMediaForTextOnlyModel() {
        val req = JSONObject().put(
            "messages",
            JSONArray()
                .put(
                    JSONObject().put("role", "user").put(
                        "content",
                        JSONArray()
                            .put(JSONObject().put("type", "text").put("text", "Describe this"))
                            .put(
                                JSONObject().put("type", "image_url").put(
                                    "image_url",
                                    JSONObject().put("url", "data:image/png;base64,AAAA")
                                )
                            )
                    )
                )
                .put(
                    JSONObject().put("role", "user").put(
                        "content",
                        JSONArray().put(
                            JSONObject().put("type", "image_url").put(
                                "image_url",
                                JSONObject().put("url", "data:image/jpeg;base64,BBBB")
                            )
                        )
                    )
                )
                .put(JSONObject().put("role", "user").put("content", "Plain text stays intact"))
        )
        GeminiWireTranslator.stripUnsupportedMediaForTextOnlyModel(req)
        val msgs = req.getJSONArray("messages")
        assertTrue("mixed text+image collapsed to String", msgs.getJSONObject(0).get("content") is String)
        val c0 = msgs.getJSONObject(0).getString("content")
        assertTrue("mixed message keeps text", c0.contains("Describe this"))
        assertTrue("mixed message notes omitted image", c0.contains("Image omitted"))
        assertFalse("mixed message strips base64 payload", c0.contains("AAAA"))
        assertTrue("image-only collapsed to non-empty String", msgs.getJSONObject(1).get("content") is String)
        assertTrue("image-only has placeholder", msgs.getJSONObject(1).getString("content").contains("Image omitted"))
        assertEq("plain text unchanged", "Plain text stays intact", msgs.getJSONObject(2).getString("content"))
    }

    @Throws(Exception::class)
    private fun testSanitizeOpenAiMessagesNullAndObjectArgsHardening() {
        val req = JSONObject().put(
            "messages",
            JSONArray()
                .put(
                    JSONObject().put("role", "assistant").put("content", JSONObject.NULL).put(
                        "tool_calls",
                        JSONArray()
                            .put(
                                JSONObject().put("id", JSONObject.NULL).put("type", "function").put(
                                    "function",
                                    JSONObject().put("name", "f1").put("arguments", JSONObject().put("k", "v"))
                                )
                            )
                            .put(
                                JSONObject().put("id", "c_bad").put("type", "function").put(
                                    "function",
                                    JSONObject().put("name", "f2").put("arguments", "{\"x\":1} garbage")
                                )
                            )
                    )
                )
                .put(JSONObject().put("role", "tool").put("tool_call_id", JSONObject.NULL).put("content", "drop"))
        )
        GeminiWireTranslator.sanitizeOpenAiMessages(req)
        val msgs = req.getJSONArray("messages")
        val asst = msgs.getJSONObject(0)
        assertEq("assistant null content normalized to empty string", "", asst.getString("content"))
        val tcs = asst.getJSONArray("tool_calls")
        val genId = tcs.getJSONObject(0).getString("id")
        assertFalse("null tc id never becomes literal 'null'", "null" == genId || genId.isEmpty())
        assertTrue("JSONObject args normalized to String", tcs.getJSONObject(0).getJSONObject("function").get("arguments") is String)
        assertEq("trailing garbage args repaired to {}", "{}", tcs.getJSONObject(1).getJSONObject("function").getString("arguments"))
        assertEq("orphan null tool dropped and 2 synthetics added", 3, msgs.length())
        assertEq("synthetic for generated id", genId, msgs.getJSONObject(1).getString("tool_call_id"))
        assertEq("synthetic for c_bad", "c_bad", msgs.getJSONObject(2).getString("tool_call_id"))
    }

    @Throws(Exception::class)
    private fun testOpenAiSseErrorChunkedNameAndOverflowGuards() {
        val errSse = "data: {\"error\":{\"type\":\"exceed_context_size_error\",\"message\":\"context full\"}}\n\n"
        val errOut = ByteArrayOutputStream()
        var threw = false
        try {
            GeminiWireTranslator.streamOpenAiSseToCloudCode(
                ByteArrayInputStream(errSse.toByteArray(StandardCharsets.UTF_8)), errOut, null, 10
            )
        } catch (ioe: IOException) {
            threw = ioe.message != null && ioe.message!!.contains("exceed_context_size_error")
        }
        assertTrue("OpenAI SSE error throws IOException with detail", threw)
        assertFalse("OpenAI SSE error omits clean 0-chunk terminator", String(errOut.toByteArray(), StandardCharsets.UTF_8).endsWith("0\r\n\r\n"))

        val chunkedSse = "\uFEFFdata: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"tc_1\",\"function\":{\"name\":\"read_\",\"arguments\":\"{\\\"p\\\":\"}},{\"index\":1,\"id\":\"tc_2\",\"function\":{\"name\":\"grep\",\"arguments\":\"{\\\"q\\\":\"}}]}}]}\n\n" +
            "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"name\":\"file\",\"arguments\":\"\\\"a\\\"}\"}},{\"index\":1,\"function\":{\"name\":\"grep\",\"arguments\":\"\\\"hi\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n" +
            "data: [DONE]\n\n"
        val chunkOut = ByteArrayOutputStream()
        GeminiWireTranslator.streamOpenAiSseToCloudCode(
            ByteArrayInputStream(chunkedSse.toByteArray(StandardCharsets.UTF_8)), chunkOut, null, 10
        )
        val events = extractSseResponses(String(chunkOut.toByteArray(), StandardCharsets.UTF_8))
        val parts = events[0].getJSONArray("candidates").getJSONObject(0)
            .getJSONObject("content").getJSONArray("parts")
        assertEq("chunked tool name concatenated", "read_file", parts.getJSONObject(0).getJSONObject("functionCall").getString("name"))
        assertEq("repeated tool name not duplicated", "grep", parts.getJSONObject(1).getJSONObject("functionCall").getString("name"))

        val fragJson = "a".repeat(65536)
        val overflowSse = StringBuilder()
        overflowSse.append("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"tc_big\",\"function\":{\"name\":\"write_file\",\"arguments\":\"{\\\"s\\\":\\\"\"}}]}}]}\n\n")
        for (k in 0 until 66) {
            overflowSse.append("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"")
                .append(fragJson).append("\"}}]}}]}\n\n")
        }
        overflowSse.append("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n")
        val ovOut = ByteArrayOutputStream()
        GeminiWireTranslator.streamOpenAiSseToCloudCode(
            ByteArrayInputStream(overflowSse.toString().toByteArray(StandardCharsets.UTF_8)), ovOut, null, 10
        )
        val ovEvents = extractSseResponses(String(ovOut.toByteArray(), StandardCharsets.UTF_8))
        val ovPart = ovEvents[0].getJSONArray("candidates").getJSONObject(0)
            .getJSONObject("content").getJSONArray("parts").getJSONObject(0)
        assertFalse("overflowed tool call omits functionCall", ovPart.has("functionCall"))
        assertTrue("overflowed tool call emits size limit note", ovPart.getString("text").contains("exceeded size limit"))

        val emptyNameResp = JSONObject().put(
            "choices",
            JSONArray().put(
                JSONObject().put("finish_reason", "tool_calls").put(
                    "message",
                    JSONObject().put(
                        "tool_calls",
                        JSONArray().put(
                            JSONObject().put("id", "tc0")
                                .put("function", JSONObject().put("name", "   ").put("arguments", "{}"))
                        )
                    )
                )
            )
        )
        val emptyCc = GeminiWireTranslator.convertOpenAiJsonToCloudCode(emptyNameResp)
        assertEq(
            "empty-name tool call skipped in non-stream",
            0,
            emptyCc.getJSONObject("response").getJSONArray("candidates").getJSONObject(0)
                .getJSONObject("content").getJSONArray("parts").length()
        )
    }

    @Throws(Exception::class)
    private fun testNormalizeSchemaTypesCoercesProtoStringsAndPreservesProps() {
        val raw = JSONObject()
            .put("type", "OBJECT")
            .put("nullable", true)
            .put("propertyOrdering", JSONArray().put("steps").put("createdAt"))
            .put("minProperties", "0")
            .put("maxProperties", "-5")
            .put(
                "properties",
                JSONObject()
                    .put(
                        "steps",
                        JSONObject()
                            .put("type", "ARRAY")
                            .put("maxItems", "12")
                            .put("minItems", "1")
                            .put("format", "enum")
                            .put(
                                "items",
                                JSONObject().put("type", "STRING").put("maxLength", "256").put("minLength", "abc")
                            )
                    )
                    .put(
                        "score",
                        JSONObject()
                            .put("type", "NUMBER")
                            .put("minimum", "0")
                            .put("maximum", "100")
                            .put("multipleOf", "0.5")
                            .put("format", "float")
                    )
                    .put(
                        "badMult",
                        JSONObject().put("type", "INTEGER").put("format", "int32").put("multipleOf", "0")
                    )
                    .put("createdAt", JSONObject().put("type", "STRING").put("format", "date-time"))
                    .put("conflict", JSONObject().put("type", "ARRAY").put("minItems", "5").put("maxItems", "2"))
                    .put("nullable", JSONObject().put("type", "BOOLEAN"))
                    .put("maxItems", JSONObject().put("type", "INTEGER"))
                    .put("format", JSONObject().put("type", "STRING"))
            )

        val norm = GeminiWireTranslator.normalizeSchemaTypes(raw) as JSONObject
        assertEq("root type lowercased", "object", norm.getString("type"))
        assertFalse("root nullable omitted", norm.has("nullable"))
        assertFalse("root propertyOrdering omitted", norm.has("propertyOrdering"))
        assertTrue("minProperties coerced to Number", norm.get("minProperties") is Number)
        assertEq("minProperties value", 0L, (norm.get("minProperties") as Number).toLong())
        assertFalse("negative maxProperties omitted", norm.has("maxProperties"))

        val props = norm.getJSONObject("properties")
        val steps = props.getJSONObject("steps")
        assertTrue("maxItems coerced to Number", steps.get("maxItems") is Number)
        assertEq("maxItems value", 12L, (steps.get("maxItems") as Number).toLong())
        assertTrue("minItems coerced to Number", steps.get("minItems") is Number)
        assertEq("minItems value", 1L, (steps.get("minItems") as Number).toLong())
        assertFalse("proto format=enum omitted", steps.has("format"))
        assertEq("nested maxLength coerced", 256L, (steps.getJSONObject("items").get("maxLength") as Number).toLong())
        assertFalse("invalid minLength omitted", steps.getJSONObject("items").has("minLength"))

        val score = props.getJSONObject("score")
        assertEq("minimum coerced", 0L, (score.get("minimum") as Number).toLong())
        assertEq("maximum coerced", 100L, (score.get("maximum") as Number).toLong())
        assertEq("multipleOf coerced", 0.5, (score.get("multipleOf") as Number).toDouble())
        assertFalse("proto format=float omitted", score.has("format"))

        val badMult = props.getJSONObject("badMult")
        assertFalse("proto format=int32 omitted", badMult.has("format"))
        assertFalse("zero multipleOf omitted", badMult.has("multipleOf"))

        assertEq("standard format date-time preserved", "date-time", props.getJSONObject("createdAt").getString("format"))
        assertFalse("conflicting maxItems dropped", props.getJSONObject("conflict").has("maxItems"))
        assertEq("minItems kept on conflict", 5L, (props.getJSONObject("conflict").get("minItems") as Number).toLong())

        assertTrue("property named nullable preserved", props.has("nullable"))
        assertTrue("property named maxItems preserved", props.has("maxItems"))
        assertTrue("property named format preserved", props.has("format"))
    }

    @Throws(Exception::class)
    private fun testCompactOpenAiRequestForLocalTrimsSystemToolsAndHistoryToBudget() {
        val filler = StringBuilder()
        for (i in 0 until 400) {
            filler.append("Skill entry ").append(i).append(": detailed description of capability.\n")
        }
        val sysText = "<identity>You are Paragrav.</identity>\n" +
            "<skills>\n$filler</skills>\n" +
            "<featured_plugins>\n$filler</featured_plugins>\n" +
            "<slash_commands>/compact /plan</slash_commands>\n" +
            "<mcp_servers>server-a server-b</mcp_servers>\n" +
            "<user_rules>Always follow user rules.</user_rules>\n" +
            "<guidelines>Keep answers concise.</guidelines>"

        val tools = JSONArray()
        for (i in 0 until 20) {
            val props = JSONObject().put(
                "arg$i",
                JSONObject().put("type", "string").put("description", "desc ${filler.substring(0, 220)}")
            )
            tools.put(
                JSONObject().put("type", "function").put(
                    "function",
                    JSONObject()
                        .put("name", if (i == 0) "read_file" else "custom_tool_$i")
                        .put("description", "Tool desc ${filler.substring(0, 220)}")
                        .put("parameters", JSONObject().put("type", "object").put("properties", props))
                )
            )
        }

        val messages = JSONArray()
            .put(JSONObject().put("role", "system").put("content", sysText))
            .put(JSONObject().put("role", "user").put("content", "Old turn 1: ${filler.substring(0, 600)}"))
            .put(JSONObject().put("role", "assistant").put("content", "Old reply 1: ${filler.substring(0, 600)}"))
            .put(JSONObject().put("role", "user").put("content", "Latest user question"))

        val req = JSONObject()
            .put("model", "qwen3-1.7b")
            .put("max_tokens", 4096)
            .put("tool_choice", "auto")
            .put("messages", messages)
            .put("tools", tools)

        GeminiWireTranslator.compactOpenAiRequestForLocal(req, 24, 8192)

        val compactedSys = req.getJSONArray("messages").getJSONObject(0).getString("content")
        assertTrue("identity preserved", compactedSys.contains("You are Paragrav."))
        assertTrue("guidelines preserved", compactedSys.contains("Keep answers concise."))
        assertTrue("skills stripped", !compactedSys.contains("<skills>"))
        assertTrue("featured_plugins stripped", !compactedSys.contains("<featured_plugins>"))
        assertTrue("slash_commands stripped", !compactedSys.contains("<slash_commands>"))
        assertTrue("mcp_servers stripped", !compactedSys.contains("<mcp_servers>"))

        val lastIdx = req.getJSONArray("messages").length() - 1
        val latest = req.getJSONArray("messages").getJSONObject(lastIdx).getString("content")
        assertEq("latest user message retained", "Latest user question", latest)

        val approxTokens = (req.toString().length + 2) / 3
        assertTrue("compacted request fits under 8192 tokens: $approxTokens", approxTokens < 8192)
        assertTrue("max_tokens stays positive and safe", req.getInt("max_tokens") in 256 until 8192)

        val hugeSys = "<identity>Hi</identity>\n$filler$filler$filler$filler"
        val reqDropTools = JSONObject()
            .put("max_tokens", 2048)
            .put("tool_choice", "auto")
            .put(
                "messages",
                JSONArray()
                    .put(JSONObject().put("role", "system").put("content", hugeSys))
                    .put(JSONObject().put("role", "user").put("content", "Hello"))
            )
            .put(
                "tools",
                JSONArray().put(
                    JSONObject().put("type", "function").put(
                        "function",
                        JSONObject()
                            .put("name", "big_tool")
                            .put("description", filler.toString())
                            .put(
                                "parameters",
                                JSONObject().put("type", "object").put(
                                    "properties",
                                    JSONObject().put(
                                        "x",
                                        JSONObject().put("type", "string").put("description", filler.toString())
                                    )
                                )
                            )
                    )
                )
            )
        GeminiWireTranslator.compactOpenAiRequestForLocal(reqDropTools, 24, 2048)
        val remainingTools = reqDropTools.optJSONArray("tools")
        if (remainingTools == null || remainingTools.length() == 0) {
            assertTrue("tool_choice removed when tools emptied", !reqDropTools.has("tool_choice"))
        }

        val req2Arg = JSONObject().put(
            "messages",
            JSONArray()
                .put(JSONObject().put("role", "system").put("content", "<identity>Keep</identity><skills>Drop</skills>"))
                .put(JSONObject().put("role", "user").put("content", "Ping"))
        )
        GeminiWireTranslator.compactOpenAiRequestForLocal(req2Arg, 12)
        val sys2 = req2Arg.getJSONArray("messages").getJSONObject(0).getString("content")
        assertTrue("2-arg strips skills", !sys2.contains("<skills>") && sys2.contains("Keep"))
    }

    @Throws(Exception::class)
    private fun testStageCRoleAlternationUserRequestTailKvStabilityAndDefaultClamp() {
        val big = StringBuilder()
        for (i in 0 until 300) {
            big.append("filler context line ").append(i).append(" with json {\"k\":\"v\",\"idx\":").append(i).append("}\n")
        }

        val tc1 = JSONArray().put(
            JSONObject().put("id", "call_old_1").put("type", "function")
                .put("function", JSONObject().put("name", "read_file").put("arguments", "{\"path\":\"a.txt\"}"))
        )
        val tc2 = JSONArray().put(
            JSONObject().put("id", "call_new_2").put("type", "function")
                .put("function", JSONObject().put("name", "read_file").put("arguments", "{\"path\":\"b.txt\"}"))
        )
        val msgsMulti = JSONArray()
            .put(JSONObject().put("role", "system").put("content", "<identity>Sys</identity>"))
            .put(JSONObject().put("role", "user").put("content", "Old user 1 $big"))
            .put(JSONObject().put("role", "assistant").put("content", "").put("tool_calls", tc1))
            .put(JSONObject().put("role", "tool").put("tool_call_id", "call_old_1").put("content", "old result $big"))
            .put(JSONObject().put("role", "assistant").put("content", "old final reply $big"))
            .put(JSONObject().put("role", "user").put("content", "Current user request"))
            .put(JSONObject().put("role", "assistant").put("content", "").put("tool_calls", tc2))
            .put(JSONObject().put("role", "tool").put("tool_call_id", "call_new_2").put("content", "fresh tool result"))
        val reqMulti = JSONObject().put("model", "qwen3-1.7b").put("messages", msgsMulti)
        GeminiWireTranslator.compactOpenAiRequestForLocal(reqMulti, 16, 4096)

        val outMulti = reqMulti.getJSONArray("messages")
        assertTrue("at least system + user remain", outMulti.length() >= 2)
        assertEq("first message is system", "system", outMulti.getJSONObject(0).getString("role"))
        assertEq("first non-system message is user (never system -> assistant)", "user", outMulti.getJSONObject(1).getString("role"))
        assertTrue("current user preserved", outMulti.getJSONObject(1).getString("content").contains("Current user request"))
        assertTrue(
            "max_tokens set & bounded even when omitted",
            reqMulti.has("max_tokens") && reqMulti.getInt("max_tokens") in 128 until 4096
        )

        val msgsSingleTool = JSONArray()
            .put(JSONObject().put("role", "system").put("content", "<identity>Sys</identity>"))
            .put(JSONObject().put("role", "user").put("content", "Inspect file $big"))
            .put(JSONObject().put("role", "assistant").put("content", "").put("tool_calls", tc2))
            .put(JSONObject().put("role", "tool").put("tool_call_id", "call_new_2").put("content", "huge output $big$big"))
        val reqSingleTool = JSONObject().put("model", "qwen3-1.7b").put("messages", msgsSingleTool)
        GeminiWireTranslator.compactOpenAiRequestForLocal(reqSingleTool, 16, 4096)
        val outSingle = reqSingleTool.getJSONArray("messages")
        assertTrue("single tool turn retains >= 2 msgs (never 0 non-system)", outSingle.length() >= 2)
        assertEq("first non-system is still user", "user", outSingle.getJSONObject(1).getString("role"))

        val wrappedUser = "<ADDITIONAL_METADATA>\n$big$big$big" +
            "</ADDITIONAL_METADATA>\n<CONTEXT_SUMMARY>\n$big" +
            "</CONTEXT_SUMMARY>\n<USER_REQUEST>\nFix the login timeout bug in AuthService.java please!\n</USER_REQUEST>"
        val reqWrapped = JSONObject()
            .put("model", "qwen3-1.7b")
            .put(
                "messages",
                JSONArray()
                    .put(JSONObject().put("role", "system").put("content", "<identity>Sys</identity>"))
                    .put(JSONObject().put("role", "user").put("content", wrappedUser))
            )
        GeminiWireTranslator.compactOpenAiRequestForLocal(reqWrapped, 16, 4096)
        val keptUser = reqWrapped.getJSONArray("messages").getJSONObject(1).getString("content")
        assertTrue("<USER_REQUEST> tag preserved", keptUser.contains("<USER_REQUEST>"))
        assertTrue("actual user question preserved at tail", keptUser.contains("Fix the login timeout bug in AuthService.java please!"))
        assertTrue("huge metadata was truncated", keptUser.length < wrappedUser.length)

        val sysShared = "<identity>Paragrav Local</identity>\n" +
            "<skills>$big</skills>\n" +
            "<user_rules>$big</user_rules>\n" +
            "<guidelines>Be concise and accurate.</guidelines>"
        val toolsTemplate = JSONArray()
        for (i in 0 until 16) {
            toolsTemplate.put(
                JSONObject().put("type", "function").put(
                    "function",
                    JSONObject()
                        .put("name", if (i < 3) "read_file_$i" else "extra_tool_$i")
                        .put("description", "Long tool description ${big.substring(0, 300)}")
                        .put(
                            "parameters",
                            JSONObject().put("type", "object").put(
                                "properties",
                                JSONObject().put(
                                    "p",
                                    JSONObject().put("type", "string")
                                        .put("description", "Param desc ${big.substring(0, 200)}")
                                )
                            )
                        )
                )
            )
        }
        val turn1 = JSONObject()
            .put("model", "qwen3-1.7b")
            .put(
                "messages",
                JSONArray()
                    .put(JSONObject().put("role", "system").put("content", sysShared))
                    .put(JSONObject().put("role", "user").put("content", "Hi"))
            )
            .put("tools", JSONArray(toolsTemplate.toString()))
        val turn2 = JSONObject()
            .put("model", "qwen3-1.7b")
            .put(
                "messages",
                JSONArray()
                    .put(JSONObject().put("role", "system").put("content", sysShared))
                    .put(JSONObject().put("role", "user").put("content", "Hi"))
                    .put(JSONObject().put("role", "assistant").put("content", "Hello! $big"))
                    .put(JSONObject().put("role", "user").put("content", "Follow up $big"))
            )
            .put("tools", JSONArray(toolsTemplate.toString()))
        GeminiWireTranslator.compactOpenAiRequestForLocal(turn1, 12, 8192)
        GeminiWireTranslator.compactOpenAiRequestForLocal(turn2, 12, 8192)
        assertEq(
            "KV prefix stability: identical compacted system prompt across turns",
            turn1.getJSONArray("messages").getJSONObject(0).getString("content"),
            turn2.getJSONArray("messages").getJSONObject(0).getString("content")
        )
        assertEq(
            "KV prefix stability: identical compacted tools across turns",
            turn1.optJSONArray("tools")?.toString(),
            turn2.optJSONArray("tools")?.toString()
        )
    }

    @Throws(Exception::class)
    private fun testNormalizeSchemaTypesDeepNestingNoStackOverflow() {
        val root = JSONObject().put("type", "OBJECT")
        var cur = root
        for (i in 0 until 90) {
            val child = JSONObject().put("type", "OBJECT")
            cur.put("properties", JSONObject().put("nested_$i", child))
            cur = child
        }
        val normalized = GeminiWireTranslator.normalizeSchemaTypes(root)
        assertTrue("deeply nested schema returns JSONObject without StackOverflowError", normalized is JSONObject)
        assertEq("root type normalized", "object", (normalized as JSONObject).getString("type"))
    }

    @Throws(Exception::class)
    private fun testOpenAiSseKeepaliveAndNonThinkingFallback() {
        val prevInterval = GeminiWireTranslator.sseKeepaliveIntervalMs
        GeminiWireTranslator.sseKeepaliveIntervalMs = 50L
        try {
            val pos = PipedOutputStream()
            val pis = PipedInputStream(pos)
            val producer = Thread {
                try {
                    Thread.sleep(160L)
                    pos.write(
                        ("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_ka\",\"function\":{\"name\":\"read_file\",\"arguments\":\"{\\\"path\\\":\"}}]},\"finish_reason\":null}]}\n\n")
                            .toByteArray(StandardCharsets.UTF_8)
                    )
                    pos.flush()
                    Thread.sleep(140L)
                    pos.write(
                        ("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"\\\"a.txt\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n")
                            .toByteArray(StandardCharsets.UTF_8)
                    )
                    pos.write("data: [DONE]\n\n".toByteArray(StandardCharsets.UTF_8))
                    pos.close()
                } catch (_: Exception) {
                }
            }
            producer.start()
            val baos = ByteArrayOutputStream()
            GeminiWireTranslator.streamOpenAiSseToCloudCode(pis, baos, null, 20, true)
            producer.join(5000L)
            val wire = String(baos.toByteArray(), StandardCharsets.UTF_8)
            assertTrue("SSE keepalive comment emitted during idle prefill/buffering", wire.contains(": keepalive\n\n"))
            assertTrue("SSE stream still ends cleanly with terminator", wire.endsWith("0\r\n\r\n"))
            val events = extractSseResponses(wire)
            var sawTool = false
            for (ev in events) {
                if (ev.toString().contains("\"functionCall\"") && ev.toString().contains("read_file")) {
                    sawTool = true
                }
            }
            assertTrue("toolCall still flushed cleanly after keepalives", sawTool)
        } finally {
            GeminiWireTranslator.sseKeepaliveIntervalMs = prevInterval
        }

        val thinkOnlySse = "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"Step 1: checking...\"},\"finish_reason\":null}]}\n\n" +
            "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\" answer is 42.\"},\"finish_reason\":\"length\"}]}\n\n" +
            "data: [DONE]\n\n"
        val thinkOnlyOut = ByteArrayOutputStream()
        GeminiWireTranslator.streamOpenAiSseToCloudCode(
            ByteArrayInputStream(thinkOnlySse.toByteArray(StandardCharsets.UTF_8)),
            thinkOnlyOut, null, 15, false
        )
        val thinkOnlyWire = String(thinkOnlyOut.toByteArray(), StandardCharsets.UTF_8)
        assertFalse("supportsThinking=false does not emit hidden thought:true", thinkOnlyWire.contains("\"thought\":true"))
        assertTrue(
            "supportsThinking=false flushes fallback visible text when content empty",
            thinkOnlyWire.contains("Step 1: checking... answer is 42.")
        )

        val thinkAndAnswerSse = "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"secret thought\"},\"finish_reason\":null}]}\n\n" +
            "data: {\"choices\":[{\"delta\":{\"content\":\"Final visible answer\"},\"finish_reason\":\"stop\"}]}\n\n" +
            "data: [DONE]\n\n"
        val answerOut = ByteArrayOutputStream()
        GeminiWireTranslator.streamOpenAiSseToCloudCode(
            ByteArrayInputStream(thinkAndAnswerSse.toByteArray(StandardCharsets.UTF_8)),
            answerOut, null, 15, false
        )
        val answerWire = String(answerOut.toByteArray(), StandardCharsets.UTF_8)
        assertFalse("supportsThinking=false suppresses hidden thought when answer arrives", answerWire.contains("secret thought"))
        assertTrue("visible answer emitted promptly", answerWire.contains("Final visible answer"))
    }

    @Throws(Exception::class)
    private fun testCommandCodeWhitespaceReasoningAndSchemaNormalization() {
        val req = JSONObject()
            .put(
                "contents",
                JSONArray()
                    .put(
                        JSONObject().put("role", "user").put(
                            "parts",
                            JSONArray().put(JSONObject().put("text", "Run it"))
                        )
                    )
                    .put(
                        JSONObject().put("role", "model").put(
                            "parts",
                            JSONArray()
                                .put(JSONObject().put("thought", true).put("text", "   "))
                                .put(JSONObject().put("text", "Done"))
                        )
                    )
            )
            .put(
                "tools",
                JSONArray().put(
                    JSONObject().put(
                        "functionDeclarations",
                        JSONArray().put(
                            JSONObject()
                                .put("name", "run_command")
                                .put("description", "Execute command")
                                .put(
                                    "parametersJsonSchema",
                                    JSONObject()
                                        .put("type", "OBJECT")
                                        .put(
                                            "properties",
                                            JSONObject().put(
                                                "CommandLine",
                                                JSONObject().put("type", "STRING")
                                            )
                                        )
                                )
                        )
                    )
                )
            )

        val out = GeminiWireTranslator.geminiToCommandCodeRequest(req, "deepseek/deepseek-v4.1-flash", "high")
        val params = out.getJSONObject("params")
        val asstContent = params.getJSONArray("messages").getJSONObject(1).getJSONArray("content")
        assertTrue(
            "whitespace-only historical reasoning dropped",
            asstContent.length() == 1 && asstContent.getJSONObject(0).optString("type") == "text"
        )
        val schema = params.getJSONArray("tools").getJSONObject(0).getJSONObject("input_schema")
        assertTrue("schema type normalized", schema.optString("type") == "object")
        assertTrue(
            "CommandLine property type normalized",
            schema.getJSONObject("properties").getJSONObject("CommandLine").optString("type") == "string"
        )

        val wsOnly = listOf(
            """{"type":"reasoning-start"}""",
            """{"type":"reasoning-delta","text":" "}""",
            """{"type":"reasoning-end"}""",
            """{"type":"text-delta","text":"Hi"}""",
            """{"type":"finish","finishReason":"stop"}"""
        ).joinToString("\n")
        val wsOut = ByteArrayOutputStream()
        GeminiWireTranslator.streamCommandCodeNdjsonToCloudCode(
            ByteArrayInputStream(wsOnly.toByteArray(StandardCharsets.UTF_8)), wsOut, null, 0
        )
        val wsWire = String(wsOut.toByteArray(), StandardCharsets.UTF_8)
        assertFalse("standalone whitespace reasoning-delta suppressed", wsWire.contains("\"thought\":true"))
        assertTrue("visible text preserved", wsWire.contains("\"text\":\"Hi\""))

        val realReasoning = listOf(
            """{"type":"reasoning-delta","text":"Let"}""",
            """{"type":"reasoning-delta","text":" "}""",
            """{"type":"reasoning-delta","text":"me"}""",
            """{"type":"reasoning-end"}""",
            """{"type":"finish","finishReason":"stop"}"""
        ).joinToString("\n")
        val agg = GeminiWireTranslator.convertCommandCodeNdjsonToCloudCode(realReasoning, 0)
        val parts = agg.getJSONObject("response")
            .getJSONArray("candidates").getJSONObject(0)
            .getJSONObject("content").getJSONArray("parts")
        assertTrue(
            "internal whitespace in real reasoning preserved",
            parts.length() == 1 && parts.getJSONObject(0).optString("text") == "Let me"
        )

        // CommandCode cache token extraction (AI SDK inputTokenDetails.cacheReadTokens + fallbacks).
        val cacheNdjson = listOf(
            """{"type":"text-delta","text":"hi"}""",
            """{"type":"finish","finishReason":"stop","totalUsage":{"inputTokens":1000,"outputTokens":50,"inputTokenDetails":{"cacheReadTokens":850,"noCacheTokens":150}}}"""
        ).joinToString("\n")
        val cacheStreamOut = ByteArrayOutputStream()
        GeminiWireTranslator.streamCommandCodeNdjsonToCloudCode(
            ByteArrayInputStream(cacheNdjson.toByteArray(StandardCharsets.UTF_8)), cacheStreamOut, null, 10
        )
        val cacheEvents = extractSseResponses(String(cacheStreamOut.toByteArray(), StandardCharsets.UTF_8))
        val cacheUm = cacheEvents.last().getJSONObject("usageMetadata")
        assertEq("CommandCode stream cachedContentTokenCount", 850, cacheUm.optInt("cachedContentTokenCount", 0))
        val cacheAgg = GeminiWireTranslator.convertCommandCodeNdjsonToCloudCode(cacheNdjson, 10)
        val aggUm = cacheAgg.getJSONObject("response").getJSONObject("usageMetadata")
        assertEq("CommandCode convert cachedContentTokenCount", 850, aggUm.optInt("cachedContentTokenCount", 0))

        val fallbackUsage = JSONObject("""{"prompt_tokens":600,"completion_tokens":40,"prompt_tokens_details":{"cached_tokens":420}}""")
        assertEq("fallback prompt_tokens_details cached_tokens", 420, GeminiWireTranslator.extractCachedTokensFromUsage(fallbackUsage))
        val rawUsage = JSONObject("""{"inputTokens":600,"outputTokens":40,"raw":{"prompt_cache_hit_tokens":333}}""")
        assertEq("fallback raw prompt_cache_hit_tokens", 333, GeminiWireTranslator.extractCachedTokensFromUsage(rawUsage))
        val anthUsage = JSONObject("""{"inputTokens":600,"outputTokens":40,"cache_read_input_tokens":222}""")
        assertEq("fallback cache_read_input_tokens", 222, GeminiWireTranslator.extractCachedTokensFromUsage(anthUsage))
    }

    @Throws(Exception::class)
    private fun testDetectRepeatedInvalidToolCallLoop() {
        fun appendRound(arr: JSONArray, tool: String, argsJson: String, err: String) {
            arr.put(
                JSONObject().put("role", "model").put(
                    "parts",
                    JSONArray().put(
                        JSONObject().put(
                            "functionCall",
                            JSONObject().put("id", "c1").put("name", tool).put("args", JSONObject(argsJson))
                        )
                    )
                )
            )
            arr.put(
                JSONObject().put("role", "user").put(
                    "parts",
                    JSONArray().put(
                        JSONObject().put(
                            "functionResponse",
                            JSONObject().put("id", "c1").put("name", tool)
                                .put("response", JSONObject().put("error", err))
                        )
                    )
                )
            )
        }

        val err = "invalid arguments:\n- at '/CommandLine': got null, want string"
        val contents = JSONArray()
        appendRound(contents, "run_command", """{"CommandLine":null,"toolSummary":null}""", err)
        appendRound(contents, "run_command", """{"toolSummary":null,"CommandLine":null}""", err)
        assertTrue(
            "no loop at 2 failures",
            GeminiWireTranslator.detectRepeatedInvalidToolCallLoop(JSONObject().put("contents", contents), 3) == null
        )
        appendRound(contents, "run_command", """{"CommandLine":null,"toolSummary":null}""", err)
        val info = GeminiWireTranslator.detectRepeatedInvalidToolCallLoop(JSONObject().put("contents", contents), 3)
        assertTrue(
            "loop detected at 3 identical failures",
            info != null && info.toolName == "run_command" && info.consecutiveCount == 3
        )

        val withUser = JSONArray()
        appendRound(withUser, "run_command", """{"CommandLine":null}""", err)
        appendRound(withUser, "run_command", """{"CommandLine":null}""", err)
        withUser.put(
            JSONObject().put("role", "user").put(
                "parts",
                JSONArray().put(JSONObject().put("text", "<USER_REQUEST>\nLanjutkan\n</USER_REQUEST>"))
            )
        )
        appendRound(withUser, "run_command", """{"CommandLine":null}""", err)
        assertTrue(
            "<USER_REQUEST> resets streak",
            GeminiWireTranslator.detectRepeatedInvalidToolCallLoop(JSONObject().put("contents", withUser), 3) == null
        )

        val packed = JSONArray()
        repeat(3) {
            packed.put(
                JSONObject().put("role", "model").put(
                    "parts",
                    JSONArray()
                        .put(
                            JSONObject().put(
                                "functionCall",
                                JSONObject().put("name", "enter_plan_mode")
                                    .put("args", JSONObject().put("reason", JSONArray()))
                            )
                        )
                        .put(
                            JSONObject().put(
                                "functionResponse",
                                JSONObject().put("name", "enter_plan_mode")
                                    .put("response", JSONObject().put("error", "invalid arguments: got array, want string"))
                            )
                        )
                )
            )
        }
        val packedInfo = GeminiWireTranslator.detectRepeatedInvalidToolCallLoop(JSONObject().put("contents", packed), 3)
        assertTrue(
            "packed single-turn loop detected",
            packedInfo != null && packedInfo.toolName == "enter_plan_mode"
        )
    }

    @Test
    @Throws(Exception::class)
    fun testAdaptiveThinkingAndOpenRouterDisableCaching() {
        assertTrue("4.6 adaptive", GeminiWireTranslator.isAnthropicAdaptiveThinkingModel("claude-sonnet-4-6"))
        assertTrue("4.7 adaptive", GeminiWireTranslator.isAnthropicAdaptiveThinkingModel("claude-opus-4-7"))
        assertFalse("4.5 legacy", GeminiWireTranslator.isAnthropicAdaptiveThinkingModel("claude-sonnet-4-5-20250929"))
        assertFalse("3.7 legacy", GeminiWireTranslator.isAnthropicAdaptiveThinkingModel("claude-3-7-sonnet"))
        assertEq("4.6 clamps xhigh -> high", "high", GeminiWireTranslator.mapEffortToAnthropicOutputEffort("xhigh", "claude-sonnet-4-6"))
        assertEq("4.7 preserves xhigh", "xhigh", GeminiWireTranslator.mapEffortToAnthropicOutputEffort("xhigh", "claude-opus-4-7"))
        assertEq("minimal -> low", "low", GeminiWireTranslator.mapEffortToAnthropicOutputEffort("minimal", "claude-sonnet-4-6"))

        val req = JSONObject()
            .put("systemInstruction", JSONObject().put("parts", JSONArray().put(JSONObject().put("text", "sys"))))
            .put(
                "contents",
                JSONArray()
                    .put(JSONObject().put("role", "user").put("parts", JSONArray().put(JSONObject().put("text", "u1"))))
                    .put(JSONObject().put("role", "model").put("parts", JSONArray().put(JSONObject().put("text", "a1"))))
                    .put(JSONObject().put("role", "user").put("parts", JSONArray().put(JSONObject().put("text", "u2"))))
            )
            .put("generationConfig", JSONObject().put("maxOutputTokens", 4096).put("temperature", 0.4))

        val adaptive46 = GeminiWireTranslator.geminiToAnthropicRequest(req, "claude-sonnet-4-6", null, false, "high")
        assertEq("4.6 thinking.type", "adaptive", adaptive46.getJSONObject("thinking").getString("type"))
        assertFalse("4.6 no budget_tokens", adaptive46.getJSONObject("thinking").has("budget_tokens"))
        assertEq("4.6 output_config.effort", "high", adaptive46.getJSONObject("output_config").getString("effort"))
        assertFalse("4.6 temperature stripped", adaptive46.has("temperature"))

        val adaptive47 = GeminiWireTranslator.geminiToAnthropicRequest(req, "claude-opus-4-7", null, false, "xhigh")
        assertEq("4.7 output_config.effort", "xhigh", adaptive47.getJSONObject("output_config").getString("effort"))

        val legacy45 = GeminiWireTranslator.geminiToAnthropicRequest(req, "claude-sonnet-4-5-20250929", null, false, "high")
        assertEq("4.5 thinking.type", "enabled", legacy45.getJSONObject("thinking").getString("type"))
        assertTrue("4.5 has budget_tokens", legacy45.getJSONObject("thinking").optInt("budget_tokens", 0) > 0)

        val orReq = GeminiWireTranslator.geminiToOpenAiRequest(
            req, "anthropic/claude-sonnet-4-6", JSONObject().put("disablePromptCaching", true), false, "", "openrouter"
        )
        val sysMsg = orReq.getJSONArray("messages").getJSONObject(0)
        assertEq("disablePromptCaching=true keeps string system content", "string", sysMsg.opt("content")?.let { if (it is String) "string" else "other" })

        val gpt5Out = GeminiWireTranslator.geminiToOpenAiRequest(req, "gpt-5", false, "none", "openai")
        assertFalse("gpt-5 omits reasoning_effort none", gpt5Out.has("reasoning_effort"))
        assertFalse("gpt-5 strips temperature", gpt5Out.has("temperature"))
    }

    @Test
    @Throws(Exception::class)
    fun runSuite() {
        passed = 0
        testExplicitJsonNullFieldsNeverEmitLiteralNull()
        testZeroUsageTriggersFallbackAndPositiveUsagePreserved()
        testEstimatePromptTokensExcludesBase64Images()
        testAnthropicCacheTokensAndSseErrorAbort()
        testOpenAiEofToolFlushAndTreeMapOrdering()
        testFifoSameNameToolCallsAndToolNameAndEmptyContent()
        testStrictMalformedToolArgsSkippedInSseAndNonStream()
        testToolConfigAndResponseSchemaForwarding()
        testSanitizeOpenAiMessages()
        testCompactOpenAiRequestForLocal()
        testStrictToolArgsRejectsTrailingGarbageAndNonObjects()
        testExplicitFrIdDequeuesPendingAndNullResponseAndFileData()
        testStripUnsupportedMediaForTextOnlyModel()
        testSanitizeOpenAiMessagesNullAndObjectArgsHardening()
        testOpenAiSseErrorChunkedNameAndOverflowGuards()
        testNormalizeSchemaTypesCoercesProtoStringsAndPreservesProps()
        testCompactOpenAiRequestForLocalTrimsSystemToolsAndHistoryToBudget()
        testStageCRoleAlternationUserRequestTailKvStabilityAndDefaultClamp()
        testNormalizeSchemaTypesDeepNestingNoStackOverflow()
        testOpenAiSseKeepaliveAndNonThinkingFallback()
        testCommandCodeWhitespaceReasoningAndSchemaNormalization()
        testDetectRepeatedInvalidToolCallLoop()
        testAdaptiveThinkingAndOpenRouterDisableCaching()
        println("GeminiWireTranslatorTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        @Throws(Exception::class)
        fun main(args: Array<String>) {
            GeminiWireTranslatorTest().runSuite()
        }
    }
}
