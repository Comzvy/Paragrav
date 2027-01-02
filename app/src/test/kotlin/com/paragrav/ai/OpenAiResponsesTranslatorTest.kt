package com.paragrav.ai

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Test
import java.io.ByteArrayInputStream
import java.nio.charset.StandardCharsets

class OpenAiResponsesTranslatorTest {

    @Test
    fun runSuite() {
        testChatToResponsesRequest()
        testCollectResponsesSseToOpenAiChat()
    }

    private fun testChatToResponsesRequest() {
        val req = JSONObject()
            .put(
                "messages",
                JSONArray()
                    .put(JSONObject().put("role", "system").put("content", "You are helpful."))
                    .put(
                        JSONObject().put("role", "user").put(
                            "content",
                            JSONArray()
                                .put(JSONObject().put("type", "text").put("text", "Look at this"))
                                .put(JSONObject().put("type", "image_url").put("image_url", JSONObject().put("url", "data:image/png;base64,AAAA")))
                        )
                    )
                    .put(
                        JSONObject().put("role", "assistant").put(
                            "tool_calls",
                            JSONArray().put(
                                JSONObject()
                                    .put("id", "call_1")
                                    .put("type", "function")
                                    .put("function", JSONObject().put("name", "read_file").put("arguments", "{\"path\":\"a.go\"}"))
                            )
                        )
                    )
                    .put(JSONObject().put("role", "tool").put("tool_call_id", "call_1").put("content", "{\"ok\":true}"))
            )
            .put(
                "tools",
                JSONArray().put(
                    JSONObject().put("type", "function").put(
                        "function",
                        JSONObject()
                            .put("name", "read_file")
                            .put("description", "Read file")
                            .put("parameters", JSONObject().put("type", "object").put("properties", JSONObject().put("path", JSONObject().put("type", "string"))))
                    )
                )
            )
            .put("max_tokens", 4096)
            .put("reasoning_effort", "high")

        val out = OpenAiResponsesTranslator.openAiChatToResponsesRequest(req, "gpt-5.2", "session-key-123456789012345678901234567890")
        require(out.getBoolean("stream")) { "stream must be true" }
        require(!out.getBoolean("store")) { "store must be false" }
        require(out.optString("instructions").contains("You are helpful.")) { "instructions missing" }
        val tools = out.optJSONArray("tools")!!
        val t0 = tools.optJSONObject(0)!!
        require(t0.optString("type") == "function" && t0.optString("name") == "read_file" && t0.opt("function") == null) {
            "tools must be flat in Responses API: $t0"
        }
        val reasoning = out.optJSONObject("reasoning")!!
        require(reasoning.optString("effort") == "high" && reasoning.optString("summary") == "auto") {
            "unexpected reasoning: $reasoning"
        }
        require(out.optString("prompt_cache_key") == "session-key-12345678901234567890") { "prompt_cache_key mismatch" }
    }

    private fun testCollectResponsesSseToOpenAiChat() {
        val sse = listOf(
            "event: response.reasoning_summary_text.delta",
            "data: {\"type\":\"response.reasoning_summary_text.delta\",\"delta\":\"Step 1\"}",
            "",
            "event: response.output_text.delta",
            "data: {\"type\":\"response.output_text.delta\",\"delta\":\"Hello \"}",
            "event: response.output_text.delta",
            "data: {\"type\":\"response.output_text.delta\",\"delta\":\"world\"}",
            "event: response.output_item.added",
            "data: {\"type\":\"response.output_item.added\",\"output_index\":1,\"item\":{\"id\":\"fc_1\",\"type\":\"function_call\",\"call_id\":\"call_abc\",\"name\":\"read_file\"}}",
            "event: response.function_call_arguments.delta",
            "data: {\"type\":\"response.function_call_arguments.delta\",\"item_id\":\"fc_1\",\"delta\":\"{\\\"path\\\":\"}",
            "event: response.function_call_arguments.delta",
            "data: {\"type\":\"response.function_call_arguments.delta\",\"item_id\":\"fc_1\",\"delta\":\"\\\"a.go\\\"}\"}",
            "event: response.function_call_arguments.done",
            "data: {\"type\":\"response.function_call_arguments.done\",\"item_id\":\"fc_1\",\"call_id\":\"call_abc\",\"name\":\"read_file\",\"arguments\":\"{\\\"path\\\":\\\"a.go\\\"}\"}",
            "event: response.output_item.done",
            "data: {\"type\":\"response.output_item.done\",\"item\":{\"id\":\"fc_1\",\"type\":\"function_call\",\"call_id\":\"call_abc\",\"name\":\"read_file\",\"arguments\":\"{\\\"path\\\":\\\"a.go\\\"}\"}}",
            "event: response.completed",
            "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"usage\":{\"input_tokens\":100,\"output_tokens\":25,\"total_tokens\":125,\"input_tokens_details\":{\"cached_tokens\":40},\"output_tokens_details\":{\"reasoning_tokens\":10}}}}",
            "",
        ).joinToString("\n")
        val stream = ByteArrayInputStream(sse.toByteArray(StandardCharsets.UTF_8))
        val resp = OpenAiResponsesTranslator.collectResponsesSseToOpenAiChat(stream, "gpt-5.2")
        val choice = resp.optJSONArray("choices")!!.optJSONObject(0)!!
        val msg = choice.optJSONObject("message")!!
        require(msg.optString("content") == "Hello world") { "content mismatch: $msg" }
        require(msg.optString("reasoning_content") == "Step 1") { "reasoning mismatch: $msg" }
        require(msg.optJSONArray("tool_calls")!!.length() == 1) { "expected deduped 1 tool call: $msg" }
        require(choice.optString("finish_reason") == "tool_calls") { "expected tool_calls finish_reason" }
        val usage = resp.optJSONObject("usage")!!
        require(usage.optInt("prompt_tokens") == 100 && usage.optInt("completion_tokens") == 25) { "usage mismatch: $usage" }
        require(usage.optJSONObject("prompt_tokens_details")?.optInt("cached_tokens") == 40) { "cached usage missing" }
        require(usage.optJSONObject("completion_tokens_details")?.optInt("reasoning_tokens") == 10) { "reasoning usage missing" }

        val incomplete = listOf(
            "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}",
            "data: {\"type\":\"response.incomplete\",\"response\":{\"status\":\"incomplete\"}}",
            "",
        ).joinToString("\n")
        val incompleteResp = OpenAiResponsesTranslator.collectResponsesSseToOpenAiChat(
            ByteArrayInputStream(incomplete.toByteArray(StandardCharsets.UTF_8)),
            "gpt-5.2",
        )
        require(incompleteResp.optJSONArray("choices")!!.optJSONObject(0)!!.optString("finish_reason") == "length") {
            "expected length finish_reason for response.incomplete"
        }
    }
}
