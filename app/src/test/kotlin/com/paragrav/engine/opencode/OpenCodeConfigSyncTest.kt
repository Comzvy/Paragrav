package com.paragrav.engine.opencode

import org.json.JSONObject
import org.junit.Test
import java.io.File

class OpenCodeConfigSyncTest {

    private var passed = 0
    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) throw AssertionError("$label: expected true")
        passed++
    }
    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) throw AssertionError("$label: expected <$expected> got <$actual>")
        passed++
    }

    @Test
    fun runSuite() {
        passed = 0
        val existing = JSONObject().apply {
            put("\$schema", "https://opencode.ai/config.json")
            put("instructions", "keep-me")
            put("mcp", JSONObject().put("my-mcp", JSONObject().put("type", "local")))
            put("provider", JSONObject().put("custom-user", JSONObject().put("npm", "@foo/bar")))
        }
        val byok = listOf(
            OpenCodeConfigSync.ModelEntry("p1::gpt-4o", "OpenAI: gpt-4o"),
            OpenCodeConfigSync.ModelEntry("p2::claude-sonnet", "Anthropic: claude-sonnet")
        )
        val local = listOf(
            OpenCodeConfigSync.ModelEntry("qwen2.5-3b-instruct", "Qwen 2.5 3B")
        )
        val merged = OpenCodeConfigSync.merge(existing, 45260, 45272, byok, local)
        assertEq("preserves instructions", "keep-me", merged.optString("instructions"))
        assertTrue("preserves mcp", merged.optJSONObject("mcp")?.has("my-mcp") == true)
        val providers = merged.getJSONObject("provider")
        assertTrue("preserves user custom provider", providers.has("custom-user"))
        val byokProv = providers.getJSONObject(OpenCodeConfigSync.PROVIDER_BYOK_ID)
        assertEq(
            "gateway baseURL",
            "http://127.0.0.1:45260/v1",
            byokProv.getJSONObject("options").getString("baseURL")
        )
        assertEq(
            "apiKey uses env ref (no plaintext secret)",
            OpenCodeConfigSync.GATEWAY_TOKEN_ENV_REF,
            byokProv.getJSONObject("options").getString("apiKey")
        )
        assertTrue("byok models present", byokProv.getJSONObject("models").has("p1::gpt-4o"))
        val gptEntry = byokProv.getJSONObject("models").getJSONObject("p1::gpt-4o")
        assertEq("preserves id without slash", "p1::gpt-4o", gptEntry.getString("id"))
        assertEq("preserves display name", "OpenAI: gpt-4o", gptEntry.getString("name"))

        // Slash-containing model IDs are flattened for OpenCode's providerID/modelID map key while retaining exact upstream id
        val slashByok = listOf(
            OpenCodeConfigSync.ModelEntry("deepseek/deepseek-v4.1-flash", "CommandCode: deepseek/deepseek-v4.1-flash")
        )
        val slashMerged = OpenCodeConfigSync.merge(null, 45260, 45272, slashByok, emptyList())
        val slashModels = slashMerged.getJSONObject("provider")
            .getJSONObject(OpenCodeConfigSync.PROVIDER_BYOK_ID)
            .getJSONObject("models")
        assertTrue("slash id flattened to __ key", slashModels.has("deepseek__deepseek-v4.1-flash"))
        val slashEntry = slashModels.getJSONObject("deepseek__deepseek-v4.1-flash")
        assertEq("slash model keeps exact upstream id", "deepseek/deepseek-v4.1-flash", slashEntry.getString("id"))
        assertEq("slash model keeps display name", "CommandCode: deepseek/deepseek-v4.1-flash", slashEntry.getString("name"))
        val localProv = providers.getJSONObject(OpenCodeConfigSync.PROVIDER_LOCAL_ID)
        assertEq(
            "local baseURL",
            "http://127.0.0.1:45272/v1",
            localProv.getJSONObject("options").getString("baseURL")
        )
        assertTrue("local model present", localProv.getJSONObject("models").has("qwen2.5-3b-instruct"))

        // File write round-trip
        val tmpDir = File(System.getProperty("java.io.tmpdir"), "openCodeConfigSyncTest-" + System.nanoTime())
        tmpDir.mkdirs()
        try {
            val file = File(tmpDir, "opencode.json")
            assertTrue(
                "syncFile succeeds",
                OpenCodeConfigSync.syncFile(file, 45260, 45272, byok, local)
            )
            val parsed = JSONObject(file.readText())
            assertTrue("written file contains paragrav-byok", parsed.getJSONObject("provider").has("paragrav-byok"))
        } finally {
            tmpDir.deleteRecursively()
        }

        // Removing empty providers on re-sync
        val cleared = OpenCodeConfigSync.merge(merged, 45260, 45272, emptyList(), emptyList())
        assertTrue("byok removed when empty", !cleared.getJSONObject("provider").has("paragrav-byok"))
        assertTrue("local removed when empty", !cleared.getJSONObject("provider").has("paragrav-local"))

        // MCP merge: local + remote + preserves OpenCode-only entries
        val mcpServers = JSONObject().apply {
            put("fs-local", JSONObject().apply {
                put("command", "npx")
                put("args", org.json.JSONArray(listOf("-y", "@modelcontextprotocol/server-filesystem", ".")))
                put("env", JSONObject().put("API_KEY", "secret-val"))
                put("disabled", true)
            })
            put("remote-api", JSONObject().apply {
                put("serverUrl", "https://mcp.example.com/sse")
                put("headers", JSONObject().put("Authorization", "Bearer tok"))
            })
            put("bad-url", JSONObject().apply {
                put("serverUrl", "ftp://not-allowed.example.com")
            })
            put("bad id!", JSONObject().apply {
                put("command", "echo")
            })
        }
        val mergedWithMcp = OpenCodeConfigSync.merge(merged, 45260, 45272, byok, local, mcpServers)
        val mcpOut = mergedWithMcp.getJSONObject("mcp")
        assertTrue("preserves existing OpenCode-only MCP", mcpOut.has("my-mcp"))
        val localMcp = mcpOut.getJSONObject("fs-local")
        assertEq("local mcp type", "local", localMcp.getString("type"))
        assertEq("local mcp disabled -> enabled=false", false, localMcp.getBoolean("enabled"))
        assertEq("local mcp command[0]", "npx", localMcp.getJSONArray("command").getString(0))
        assertEq("local mcp command[1]", "-y", localMcp.getJSONArray("command").getString(1))
        assertEq("local mcp env copied", "secret-val", localMcp.getJSONObject("environment").getString("API_KEY"))
        val remoteMcp = mcpOut.getJSONObject("remote-api")
        assertEq("remote mcp type", "remote", remoteMcp.getString("type"))
        assertEq("remote mcp url", "https://mcp.example.com/sse", remoteMcp.getString("url"))
        assertEq("remote mcp enabled", true, remoteMcp.getBoolean("enabled"))
        assertEq("remote mcp header copied", "Bearer tok", remoteMcp.getJSONObject("headers").getString("Authorization"))
        assertTrue("unsafe MCP url skipped", !mcpOut.has("bad-url"))
        assertTrue("invalid MCP id skipped", !mcpOut.has("bad id!"))

        // MCP import from OpenCode -> Paragrav mcp_config.json (non-destructive)
        val ocFile = File(tmpDir, "opencode.json")
        assertTrue(
            "syncFile with mcp succeeds",
            OpenCodeConfigSync.syncFile(ocFile, 45260, 45272, byok, local, mcpServers)
        )
        val mcpCfg = File(tmpDir, "mcp_config.json")
        mcpCfg.writeText(JSONObject().put("mcpServers", JSONObject().put("existing", JSONObject().put("command", "old"))).toString())
        val ocCustom = JSONObject().put("mcp", JSONObject().apply {
            put("existing", JSONObject().put("type", "local").put("command", org.json.JSONArray(listOf("new"))))
            put("imported-remote", JSONObject().apply {
                put("type", "remote")
                put("url", "https://example.com/mcp")
                put("headers", JSONObject().put("X-Token", "abc"))
            })
            put("imported-local", JSONObject().apply {
                put("type", "local")
                put("command", org.json.JSONArray(listOf("node", "server.js")))
                put("enabled", false)
                put("environment", JSONObject().put("FOO", "bar"))
            })
            put("evil-id/../x", JSONObject().put("type", "local").put("command", org.json.JSONArray(listOf("sh"))))
            put("bad-scheme", JSONObject().put("type", "remote").put("url", "javascript:alert(1)"))
        })
        ocFile.writeText(ocCustom.toString())
        val importedCount = OpenCodeConfigSync.importMcpFromOpenCode(ocFile, mcpCfg)
        assertEq("importMcp count", 2, importedCount)
        val importedRoot = JSONObject(mcpCfg.readText()).getJSONObject("mcpServers")
        assertEq("existing entry untouched", "old", importedRoot.getJSONObject("existing").getString("command"))
        assertEq("imported remote url", "https://example.com/mcp", importedRoot.getJSONObject("imported-remote").getString("serverUrl"))
        assertEq("imported local disabled", true, importedRoot.getJSONObject("imported-local").getBoolean("disabled"))
        assertTrue("rejected evil id", !importedRoot.has("evil-id/../x"))
        assertTrue("rejected bad scheme", !importedRoot.has("bad-scheme"))

        // Multi-protocol, Active Pool vs Combine All, enabled master flag, orchestrator, and formatAiSummary
        val cfgDisabled = JSONObject().apply {
            put("enabled", false)
            put("activeProfileId", "p1")
            put("profiles", org.json.JSONArray().put(JSONObject().apply {
                put("id", "p1")
                put("name", "Primary")
                put("providerId", "openai")
                put("wireProtocol", "openai")
                put("apiKey", "sk-secret")
                put("enabled", true)
                put("models", org.json.JSONArray().put(JSONObject().put("modelId", "gpt-4o").put("enabled", true)))
            }))
        }
        assertEq("enabled=false yields empty models", 0, OpenCodeConfigSync.extractByokModelsFromConfig(cfgDisabled).size)

        val cfgPool = JSONObject().apply {
            put("enabled", true)
            put("activeProfileId", "p1")
            put("multiProviderMode", false)
            put("autoFailover", true)
            put("failoverCooldownSeconds", 300L)
            put("profiles", org.json.JSONArray().apply {
                put(JSONObject().apply {
                    put("id", "p1")
                    put("name", "CommandCode")
                    put("providerId", "commandcode")
                    put("wireProtocol", "commandcode")
                    put("apiKey", "cc-secret-key")
                    put("enabled", true)
                    put(
                        "models",
                        org.json.JSONArray()
                            .put(JSONObject().put("modelId", "cc-model-a").put("enabled", true))
                            .put(JSONObject().put("modelId", "cc-model-disabled").put("enabled", false))
                    )
                })
                put(JSONObject().apply {
                    put("id", "p2")
                    put("name", "Anthropic")
                    put("providerId", "anthropic")
                    put("wireProtocol", "anthropic")
                    put("apiKey", "sk-ant-secret")
                    put("enabled", true)
                    put("models", org.json.JSONArray().put(JSONObject().put("modelId", "claude-sonnet").put("enabled", true)))
                })
            })
        }
        val poolModels = OpenCodeConfigSync.extractByokModelsFromConfig(cfgPool)
        val poolIds = poolModels.map { it.id }
        assertTrue("pool includes orchestrator", poolIds.contains("gemini-pro-orchestrator-hybrid"))
        assertTrue("pool uses unprefixed active model", poolIds.contains("cc-model-a"))
        assertTrue("pool excludes disabled allModelIds", !poolIds.contains("cc-model-disabled"))
        assertTrue("pool does not prefix with active::", poolModels.none { it.id.startsWith("active::") })

        val cfgMulti = JSONObject(cfgPool.toString()).apply { put("multiProviderMode", true) }
        val multiIds = OpenCodeConfigSync.extractByokModelsFromConfig(cfgMulti).map { it.id }
        assertTrue("combine all includes orchestrator", multiIds.contains("gemini-pro-orchestrator-hybrid"))
        assertTrue("combine all includes commandcode prefixed", multiIds.contains("p1::cc-model-a"))
        assertTrue("combine all includes anthropic prefixed", multiIds.contains("p2::claude-sonnet"))

        // formatAiSummary: Hybrid ON, Pure BYOK, Hybrid OFF, BYOK OFF, and zero secret fields
        val sumHybrid = OpenCodeConfigSync.formatAiSummary(cfgPool, true)
        assertEq(
            "hybrid summary text",
            "Hybrid (Google + API Key): CommandCode (2 profile(s))",
            sumHybrid.getString("summaryText")
        )
        assertEq("hybrid enabledCount", 2, sumHybrid.getInt("enabledCount"))
        assertEq("hybrid totalCount", 2, sumHybrid.getInt("totalCount"))
        val rawSum = sumHybrid.toString()
        assertTrue("summary leaks no apiKey", !rawSum.contains("cc-secret-key") && !rawSum.contains("apiKey"))
        assertTrue("summary leaks no customHeaders", !rawSum.contains("customHeaders"))

        val sumPure = OpenCodeConfigSync.formatAiSummary(cfgPool, false)
        assertEq("pure byok summary text", "Active: CommandCode (2 profile(s))", sumPure.getString("summaryText"))

        val sumHybridOff = OpenCodeConfigSync.formatAiSummary(cfgDisabled, true)
        assertEq(
            "hybrid disabled summary text",
            "Google Account active — Enable Custom API Key models to use both side-by-side",
            sumHybridOff.getString("summaryText")
        )
        val sumByokOff = OpenCodeConfigSync.formatAiSummary(cfgDisabled, false)
        assertEq(
            "byok disabled summary text",
            "No-Login BYOK Mode — Tap Manage Keys to add your API key (no Google login required)",
            sumByokOff.getString("summaryText")
        )

        println("OpenCodeConfigSyncTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic fun main(args: Array<String>) { OpenCodeConfigSyncTest().runSuite() }
    }
}
