package com.paragrav.ai

import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedReader
import java.io.InputStream
import java.io.InputStreamReader
import java.nio.charset.StandardCharsets
import java.util.Locale

/**
 * Translates between OpenAI Chat Completions JSON (`/v1/chat/completions`) and the
 * OpenAI Responses API (`/v1/responses`) for ChatGPT OAuth profiles.
 *
 * Always sets `stream: true` and `store: false` upstream, matching OpenAI's requirements
 * for `chatgpt.tokens.use.direct`.
 */
object OpenAiResponsesTranslator {

    private fun clampEffort(effort: String?): String {
        return when (val norm = AiProfileStore.normalizeEffortValue(effort)) {
            "", "none" -> ""
            "max" -> "xhigh"
            else -> norm
        }
    }

    @JvmStatic
    fun openAiChatToResponsesRequest(oaiReq: JSONObject, modelId: String, sessionKey: String? = null): JSONObject {
        val out = JSONObject()
            .put("model", modelId)
            .put("stream", true)
            .put("store", false)

        val instructions = StringBuilder()
        val input = JSONArray()
        val messages = oaiReq.optJSONArray("messages")
        if (messages != null) {
            for (i in 0 until messages.length()) {
                val msg = messages.optJSONObject(i) ?: continue
                val role = msg.optString("role", "user").trim().lowercase(Locale.US)
                when (role) {
                    "system", "developer" -> {
                        val txt = extractText(msg.opt("content"))
                        if (txt.isNotBlank()) {
                            if (instructions.isNotEmpty()) instructions.append("\n\n")
                            instructions.append(txt)
                        }
                    }
                    "tool" -> {
                        val callId = msg.optString("tool_call_id", "").trim().ifEmpty { "call_$i" }
                        val outStr = extractText(msg.opt("content")).ifEmpty { "{}" }
                        input.put(
                            JSONObject()
                                .put("type", "function_call_output")
                                .put("call_id", callId)
                                .put("output", outStr)
                        )
                    }
                    "assistant" -> {
                        val contentObj = msg.opt("content")
                        val text = extractText(contentObj)
                        if (text.isNotEmpty()) {
                            input.put(
                                JSONObject()
                                    .put("type", "message")
                                    .put("role", "assistant")
                                    .put("content", JSONArray().put(JSONObject().put("type", "output_text").put("text", text)))
                            )
                        }
                        val toolCalls = msg.optJSONArray("tool_calls")
                        if (toolCalls != null) {
                            for (j in 0 until toolCalls.length()) {
                                val tc = toolCalls.optJSONObject(j) ?: continue
                                val fn = tc.optJSONObject("function") ?: continue
                                val name = fn.optString("name", "").trim()
                                if (name.isEmpty()) continue
                                val callId = tc.optString("id", "").trim().ifEmpty { "call_${i}_$j" }
                                val rawArgs = fn.opt("arguments")
                                val argsStr = when (rawArgs) {
                                    is String -> rawArgs
                                    null, JSONObject.NULL -> "{}"
                                    else -> rawArgs.toString()
                                }
                                input.put(
                                    JSONObject()
                                        .put("type", "function_call")
                                        .put("call_id", callId)
                                        .put("name", name)
                                        .put("arguments", argsStr)
                                )
                            }
                        }
                    }
                    else -> {
                        val blocks = JSONArray()
                        val rawContent = msg.opt("content")
                        if (rawContent is String) {
                            if (rawContent.isNotEmpty()) {
                                blocks.put(JSONObject().put("type", "input_text").put("text", rawContent))
                            }
                        } else if (rawContent is JSONArray) {
                            for (j in 0 until rawContent.length()) {
                                val part = rawContent.optJSONObject(j) ?: continue
                                when (part.optString("type", "")) {
                                    "text", "input_text" -> {
                                        val txt = part.optString("text", "")
                                        if (txt.isNotEmpty()) {
                                            blocks.put(JSONObject().put("type", "input_text").put("text", txt))
                                        }
                                    }
                                    "image_url" -> {
                                        val imgObj = part.opt("image_url")
                                        val url = when (imgObj) {
                                            is JSONObject -> imgObj.optString("url", "")
                                            is String -> imgObj
                                            else -> ""
                                        }
                                        if (url.isNotEmpty()) {
                                            blocks.put(JSONObject().put("type", "input_image").put("image_url", url))
                                        }
                                    }
                                }
                            }
                        }
                        if (blocks.length() > 0) {
                            input.put(
                                JSONObject()
                                    .put("type", "message")
                                    .put("role", "user")
                                    .put("content", blocks)
                            )
                        }
                    }
                }
            }
        }
        if (instructions.isNotEmpty()) out.put("instructions", instructions.toString())
        out.put("input", input)

        val tools = oaiReq.optJSONArray("tools")
        if (tools != null && tools.length() > 0) {
            val flatTools = JSONArray()
            for (i in 0 until tools.length()) {
                val t = tools.optJSONObject(i) ?: continue
                val fn = t.optJSONObject("function") ?: continue
                val name = fn.optString("name", "").trim()
                if (name.isEmpty()) continue
                val ft = JSONObject().put("type", "function").put("name", name)
                val desc = fn.optString("description", "")
                if (desc.isNotEmpty()) ft.put("description", desc)
                val params = fn.optJSONObject("parameters")
                ft.put("parameters", if (params != null) GeminiWireTranslator.normalizeSchemaTypes(params) else JSONObject().put("type", "object").put("properties", JSONObject()))
                flatTools.put(ft)
            }
            if (flatTools.length() > 0) out.put("tools", flatTools)
        }

        val tc = oaiReq.opt("tool_choice")
        if (tc is JSONObject) {
            val fn = tc.optJSONObject("function")
            val name = fn?.optString("name", "").orEmpty()
            if (name.isNotEmpty()) {
                out.put("tool_choice", JSONObject().put("type", "function").put("name", name))
            }
        } else if (tc is String && tc.isNotBlank()) {
            out.put("tool_choice", tc)
        }

        val maxTok = oaiReq.optInt("max_completion_tokens", 0).takeIf { it > 0 }
            ?: oaiReq.optInt("max_tokens", 0).takeIf { it > 0 }
        if (maxTok != null) out.put("max_output_tokens", maxTok)
        if (!AiProfileStore.isReasoningModelId(modelId)) {
            if (oaiReq.has("temperature") && !oaiReq.isNull("temperature")) out.put("temperature", oaiReq.optDouble("temperature"))
            if (oaiReq.has("top_p") && !oaiReq.isNull("top_p")) out.put("top_p", oaiReq.optDouble("top_p"))
        }

        val eff = clampEffort(oaiReq.optString("reasoning_effort", ""))
        if (eff.isNotEmpty()) {
            out.put("reasoning", JSONObject().put("effort", eff).put("summary", "auto"))
        }
        val sk = sessionKey?.trim().orEmpty().take(32)
        if (sk.isNotEmpty()) out.put("prompt_cache_key", sk)
        return out
    }

    private fun extractText(raw: Any?): String {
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

    /**
     * Translates an OpenAI Responses API SSE stream into an OpenAI Chat Completions JSON object
     * (for non-streaming downstream callers).
     */
    @JvmStatic
    fun collectResponsesSseToOpenAiChat(stream: InputStream, modelId: String): JSONObject {
        val textBuf = StringBuilder()
        val reasoningBuf = StringBuilder()
        val toolCalls = JSONArray()
        val pendingCalls = HashMap<String, JSONObject>()
        var finishReason = "stop"
        var inputTokens = 0
        var outputTokens = 0
        var cachedTokens = 0
        var reasoningTokens = 0
        val processedIds = HashSet<String>()

        fun flushCall(key: String, call: JSONObject, explicitArgs: String?) {
            if (processedIds.contains(key)) return
            processedIds.add(key)
            val args = explicitArgs?.takeIf { it.isNotBlank() } ?: call.optString("args", "{}")
            val callId = call.optString("call_id", "").ifEmpty { key }
            val name = call.optString("name", "")
            if (name.isEmpty()) return
            toolCalls.put(
                JSONObject()
                    .put("id", callId)
                    .put("type", "function")
                    .put("function", JSONObject().put("name", name).put("arguments", args.ifBlank { "{}" }))
            )
            finishReason = "tool_calls"
        }

        BufferedReader(InputStreamReader(stream, StandardCharsets.UTF_8), 16 * 1024).use { reader ->
            while (true) {
                val line = reader.readLine() ?: break
                val trimmed = line.trim()
                if (!trimmed.startsWith("data:")) continue
                val data = trimmed.substring(5).trim()
                if (data.isEmpty()) continue
                if (data == "[DONE]") break
                val ev = try { JSONObject(data) } catch (_: Exception) { continue }
                when (ev.optString("type", "")) {
                    "response.output_text.delta" -> textBuf.append(ev.optString("delta", ""))
                    "response.reasoning_summary_text.delta", "response.reasoning_text.delta" ->
                        reasoningBuf.append(ev.optString("delta", ""))
                    "response.output_item.added" -> {
                        val item = ev.optJSONObject("item") ?: continue
                        if (item.optString("type", "") == "function_call") {
                            val key = item.optString("id", "").ifEmpty { item.optString("call_id", "idx_${ev.optInt("output_index", 0)}") }
                            pendingCalls[key] = JSONObject()
                                .put("call_id", item.optString("call_id", ""))
                                .put("name", item.optString("name", ""))
                                .put("args", "")
                        }
                    }
                    "response.function_call_arguments.delta" -> {
                        val key = ev.optString("item_id", "").ifEmpty { ev.optString("call_id", "idx_${ev.optInt("output_index", 0)}") }
                        val c = pendingCalls.getOrPut(key) { JSONObject().put("call_id", ev.optString("call_id", "")).put("name", "").put("args", "") }
                        if (ev.optString("call_id", "").isNotEmpty()) c.put("call_id", ev.optString("call_id", ""))
                        c.put("args", c.optString("args", "") + ev.optString("delta", ""))
                    }
                    "response.function_call_arguments.done" -> {
                        val key = ev.optString("item_id", "").ifEmpty { ev.optString("call_id", "idx_${ev.optInt("output_index", 0)}") }
                        val c = pendingCalls.getOrPut(key) { JSONObject().put("call_id", ev.optString("call_id", "")).put("name", "").put("args", "") }
                        if (ev.optString("name", "").isNotEmpty()) c.put("name", ev.optString("name", ""))
                        if (ev.optString("call_id", "").isNotEmpty()) c.put("call_id", ev.optString("call_id", ""))
                        flushCall(key, c, ev.optString("arguments", ""))
                    }
                    "response.output_item.done" -> {
                        val item = ev.optJSONObject("item") ?: continue
                        if (item.optString("type", "") == "function_call") {
                            val key = item.optString("id", "").ifEmpty { item.optString("call_id", "idx_${ev.optInt("output_index", 0)}") }
                            val c = pendingCalls.getOrPut(key) { JSONObject() }
                            if (item.optString("call_id", "").isNotEmpty()) c.put("call_id", item.optString("call_id", ""))
                            if (item.optString("name", "").isNotEmpty()) c.put("name", item.optString("name", ""))
                            flushCall(key, c, item.optString("arguments", ""))
                        }
                    }
                    "response.completed", "response.incomplete" -> {
                        val resp = ev.optJSONObject("response")
                        val u = resp?.optJSONObject("usage")
                        if (u != null) {
                            inputTokens = u.optInt("input_tokens", inputTokens)
                            outputTokens = u.optInt("output_tokens", outputTokens)
                            cachedTokens = u.optJSONObject("input_tokens_details")?.optInt("cached_tokens", cachedTokens) ?: cachedTokens
                            reasoningTokens = u.optJSONObject("output_tokens_details")?.optInt("reasoning_tokens", reasoningTokens) ?: reasoningTokens
                        }
                        if (ev.optString("type", "") == "response.incomplete" && finishReason == "stop") {
                            finishReason = "length"
                        }
                    }
                }
            }
        }
        val message = JSONObject().apply {
            put("role", "assistant")
            put("content", textBuf.toString())
            if (reasoningBuf.isNotEmpty()) put("reasoning_content", reasoningBuf.toString())
            if (toolCalls.length() > 0) put("tool_calls", toolCalls)
        }
        val resp = JSONObject()
            .put("id", "chatcmpl-responses")
            .put("object", "chat.completion")
            .put("model", modelId)
            .put("choices", JSONArray().put(JSONObject().put("index", 0).put("message", message).put("finish_reason", finishReason)))
        if (inputTokens > 0 || outputTokens > 0) {
            val u = JSONObject()
                .put("prompt_tokens", inputTokens)
                .put("completion_tokens", outputTokens)
                .put("total_tokens", if (inputTokens + outputTokens > 0) inputTokens + outputTokens else (resp.optJSONObject("usage")?.optInt("total_tokens", 0) ?: 0))
            if (cachedTokens > 0) u.put("prompt_tokens_details", JSONObject().put("cached_tokens", cachedTokens))
            if (reasoningTokens > 0) u.put("completion_tokens_details", JSONObject().put("reasoning_tokens", reasoningTokens))
            resp.put("usage", u)
        }
        return resp
    }
}
