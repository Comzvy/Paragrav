package com.paragrav.ai

import com.paragrav.gateway.SystemGatewayServer
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.util.LinkedHashMap

/**
 * Pure-JVM tests for Pure BYOK gateway authentication environment wiring and
 * local model-list responses served by SystemGatewayServer.
 */
class GatewayAuthEnvTest {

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
    private fun makeModel(
        modelId: String,
        enabled: Boolean,
        maxTokens: Long,
        maxOutputTokens: Long
    ): JSONObject = JSONObject().apply {
        put("modelId", modelId)
        put("displayName", modelId)
        put("enabled", enabled)
        put("maxTokens", maxTokens)
        put("maxOutputTokens", maxOutputTokens)
        put("supportsThinking", false)
    }

    @Throws(Exception::class)
    private fun makeProfile(
        id: String,
        providerId: String,
        name: String,
        apiKey: String,
        baseUrl: String,
        wireProtocol: String,
        enabled: Boolean,
        priority: Int,
        vararg models: JSONObject
    ): JSONObject = JSONObject().apply {
        put("id", id)
        put("providerId", providerId)
        put("name", name)
        put("apiKey", apiKey)
        put("baseUrl", baseUrl)
        put("wireProtocol", wireProtocol)
        put("enabled", enabled)
        put("priority", priority)
        val mArr = JSONArray()
        for (m in models) mArr.put(m)
        put("models", mArr)
    }

    @Throws(Exception::class)
    private fun makeConfig(
        enabled: Boolean,
        multiMode: Boolean,
        autoFailover: Boolean,
        activeProfileId: String,
        vararg profiles: JSONObject
    ): JSONObject = JSONObject().apply {
        put("enabled", enabled)
        put("multiProviderMode", multiMode)
        put("autoFailover", autoFailover)
        put("activeProfileId", activeProfileId)
        put("activeProvider", if (multiMode) "multi" else "custom")
        val pArr = JSONArray()
        for (p in profiles) pArr.put(p)
        put("profiles", pArr)
    }

    @Throws(Exception::class)
    private fun testReadPublishedGatewayToken() {
        val tmp = Files.createTempDirectory("agy-gw-token-test-").toFile()
        try {
            assertEq("null filesDir -> null", null, AiModelManager.readPublishedGatewayToken(null))
            assertEq("missing token file -> null", null, AiModelManager.readPublishedGatewayToken(tmp))

            val logs = File(tmp, "logs")
            assertTrue("mkdir logs", logs.mkdirs())
            val tokenFile = File(logs, "gateway.token")

            Files.write(tokenFile.toPath(), "  token-one-123 \n".toByteArray(StandardCharsets.UTF_8))
            assertEq("trims token file", "token-one-123", AiModelManager.readPublishedGatewayToken(tmp))

            // Fresh read on every call (gateway/core restart rotates the token).
            Files.write(tokenFile.toPath(), "token-two-456\n".toByteArray(StandardCharsets.UTF_8))
            assertEq("reads fresh token after overwrite", "token-two-456", AiModelManager.readPublishedGatewayToken(tmp))

            Files.write(tokenFile.toPath(), "   \n".toByteArray(StandardCharsets.UTF_8))
            assertEq("whitespace-only token -> null", null, AiModelManager.readPublishedGatewayToken(tmp))

            val oversized = ByteArray(4097) { 'a'.code.toByte() }
            Files.write(tokenFile.toPath(), oversized)
            assertEq("oversized token file -> null", null, AiModelManager.readPublishedGatewayToken(tmp))
        } finally {
            deleteRecursive(tmp)
        }
    }

    @Throws(Exception::class)
    private fun testGatewayAuthHeadersFormat() {
        val token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
        val json = AiModelManager.buildGatewayAuthHeadersJson(token)
        assertTrue("header json built", !json.isNullOrEmpty())
        val parsed = JSONObject(json!!)
        assertEq("single X-Agy-Gateway-Token header", 1, parsed.length())
        assertEq("token header value", token, parsed.optString("X-Agy-Gateway-Token", ""))
        assertFalse("header json has no Authorization", parsed.has("Authorization"))

        assertEq("null token -> null headers", null, AiModelManager.buildGatewayAuthHeadersJson(null))
        assertEq("empty token -> null headers", null, AiModelManager.buildGatewayAuthHeadersJson("   "))
        assertEq("CR token rejected", null, AiModelManager.buildGatewayAuthHeadersJson("abc\rdef"))
        assertEq("LF token rejected", null, AiModelManager.buildGatewayAuthHeadersJson("abc\ndef"))
        assertEq("space token rejected", null, AiModelManager.buildGatewayAuthHeadersJson("abc def"))

        val env = LinkedHashMap<String, String>()
        env["AGY_LLM_GATEWAY_HEADERS"] = "stale"
        AiModelManager.applyGatewayAuthHeaders(env, token)
        assertEq("headers set to auth json", json, env["AGY_LLM_GATEWAY_HEADERS"])

        // Missing/unreadable token must not leave stale headers in the child environment.
        AiModelManager.applyGatewayAuthHeaders(env, null)
        assertFalse("stale headers removed for null token", env.containsKey("AGY_LLM_GATEWAY_HEADERS"))

        env["AGY_LLM_GATEWAY_HEADERS"] = "stale"
        AiModelManager.applyGatewayAuthHeaders(env, "")
        assertFalse("stale headers removed for empty token", env.containsKey("AGY_LLM_GATEWAY_HEADERS"))
    }

    private fun envWithStaleGatewayVars(): MutableMap<String, String> = LinkedHashMap<String, String>().apply {
        put("AGY_LLM_GATEWAY_URL", "stale-url")
        put("AGY_LLM_GATEWAY_WIRE_PROTOCOL", "stale-proto")
        put("AGY_LLM_GATEWAY_API_KEY", "stale-key")
        put("AGY_LLM_GATEWAY_HEADERS", "stale-headers")
        put("AGY_LLM_GATEWAY_MODELS", "stale-models")
        put("AGY_LLM_GATEWAY_EXTRA_MODELS", "stale-extra-models")
        put("AGY_LLM_GATEWAY_TIER_PRO", "stale-tier-pro")
        put("AGY_LLM_GATEWAY_TIER_FLASH", "stale-tier-flash")
        put("AGY_LLM_GATEWAY_TIER_FLASH_LITE", "stale-tier-flash-lite")
        put("GEMINI_API_KEY", "stale-gemini")
        put("CLOUD_CODE_URL", "stale-cloudcode")
    }

    @Throws(Exception::class)
    private fun testPureByokEnvironmentBranches() {
        val token = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
        val expectedHeadersJson = JSONObject().put("X-Agy-Gateway-Token", token).toString()
        val port = 45678

        val openAiProfile = makeProfile(
            "p1", "openai", "OpenAI Test", "sk-test",
            "https://api.openai.com/v1", "openai", true, 0,
            makeModel("gpt-4.1", true, 128000L, 16384L)
        )

        // 1. Pure BYOK setup branch (no usable profile yet).
        val setupCfg = makeConfig(false, false, true, "", openAiProfile)
        val setupEnv = envWithStaleGatewayVars()
        AiModelManager.applyEnvironmentState(setupCfg, false, port, token, false, setupEnv)
        assertEq("setup URL (no /v1)", "http://127.0.0.1:$port", setupEnv["AGY_LLM_GATEWAY_URL"])
        assertEq("setup wire protocol", "genai", setupEnv["AGY_LLM_GATEWAY_WIRE_PROTOCOL"])
        assertEq("setup API key", "agy-local-byok-setup", setupEnv["AGY_LLM_GATEWAY_API_KEY"])
        assertEq("setup gateway auth headers", expectedHeadersJson, setupEnv["AGY_LLM_GATEWAY_HEADERS"])
        assertFalse("setup removes GEMINI_API_KEY", setupEnv.containsKey("GEMINI_API_KEY"))
        assertFalse("setup removes CLOUD_CODE_URL", setupEnv.containsKey("CLOUD_CODE_URL"))
        assertFalse("setup removes stale gateway models", setupEnv.containsKey("AGY_LLM_GATEWAY_MODELS"))
        assertFalse("setup removes stale extra models", setupEnv.containsKey("AGY_LLM_GATEWAY_EXTRA_MODELS"))
        assertFalse("setup removes stale tier override", setupEnv.containsKey("AGY_LLM_GATEWAY_TIER_PRO"))

        // 1b. Enabled but only unusable profile -> setup branch.
        val unusableProfile = makeProfile(
            "p-disabled", "openai", "Disabled", "sk-disabled",
            "https://api.openai.com/v1", "openai", false, 1,
            makeModel("gpt-4.1", true, 128000L, 16384L)
        )
        val unusableCfg = makeConfig(true, false, true, "p-disabled", unusableProfile)
        val unusableEnv = LinkedHashMap<String, String>()
        AiModelManager.applyEnvironmentState(unusableCfg, false, port, token, false, unusableEnv)
        assertEq("unusable -> setup API key", "agy-local-byok-setup", unusableEnv["AGY_LLM_GATEWAY_API_KEY"])
        assertEq("unusable -> setup headers", expectedHeadersJson, unusableEnv["AGY_LLM_GATEWAY_HEADERS"])

        // 2. Pure BYOK single OpenAI branch (unified genai wire protocol, no /v1).
        val singleCfg = makeConfig(true, false, true, "p1", openAiProfile)
        val singleEnv = envWithStaleGatewayVars()
        AiModelManager.applyEnvironmentState(singleCfg, false, port, token, false, singleEnv)
        assertEq("single URL (no /v1)", "http://127.0.0.1:$port", singleEnv["AGY_LLM_GATEWAY_URL"])
        assertEq("single wire protocol", "genai", singleEnv["AGY_LLM_GATEWAY_WIRE_PROTOCOL"])
        assertEq("single API key", "agy-local-router", singleEnv["AGY_LLM_GATEWAY_API_KEY"])
        assertEq("single gateway auth headers", expectedHeadersJson, singleEnv["AGY_LLM_GATEWAY_HEADERS"])
        assertFalse("single removes GEMINI_API_KEY", singleEnv.containsKey("GEMINI_API_KEY"))

        // 3. Pure BYOK multi OpenAI branch (unified genai wire protocol, no /v1).
        val secondProfile = makeProfile(
            "p2", "openrouter", "OpenRouter", "sk-or",
            "https://openrouter.ai/api/v1", "openai", true, 1,
            makeModel("anthropic/claude-sonnet-4", true, 200000L, 8192L)
        )
        val multiCfg = makeConfig(true, true, true, "p1", openAiProfile, secondProfile)
        val multiEnv = envWithStaleGatewayVars()
        AiModelManager.applyEnvironmentState(multiCfg, false, port, token, false, multiEnv)
        assertEq("multi URL (no /v1)", "http://127.0.0.1:$port", multiEnv["AGY_LLM_GATEWAY_URL"])
        assertEq("multi wire protocol", "genai", multiEnv["AGY_LLM_GATEWAY_WIRE_PROTOCOL"])
        assertEq("multi API key", "agy-local-multi-router", multiEnv["AGY_LLM_GATEWAY_API_KEY"])
        assertEq("multi gateway auth headers", expectedHeadersJson, multiEnv["AGY_LLM_GATEWAY_HEADERS"])
        assertFalse("multi removes GEMINI_API_KEY", multiEnv.containsKey("GEMINI_API_KEY"))

        // 4. Native GenAI branch.
        val genAiProfile = makeProfile(
            "g1", "gemini", "Gemini Test", "AIza-test",
            "https://generativelanguage.googleapis.com", "genai", true, 0,
            makeModel("gemini-2.5-pro", true, 1048576L, 65536L)
        )
        val genAiCfg = makeConfig(true, false, true, "g1", genAiProfile)
        val genAiEnv = envWithStaleGatewayVars()
        AiModelManager.applyEnvironmentState(genAiCfg, false, port, token, false, genAiEnv)
        assertEq("genai URL (no /v1)", "http://127.0.0.1:$port", genAiEnv["AGY_LLM_GATEWAY_URL"])
        assertEq("genai wire protocol", "genai", genAiEnv["AGY_LLM_GATEWAY_WIRE_PROTOCOL"])
        assertEq("genai API key", "agy-local-genai-router", genAiEnv["AGY_LLM_GATEWAY_API_KEY"])
        assertEq("genai gateway auth headers", expectedHeadersJson, genAiEnv["AGY_LLM_GATEWAY_HEADERS"])
        assertEq("genai sets GEMINI_API_KEY", "AIza-test", genAiEnv["GEMINI_API_KEY"])

        // 5. Missing/unreadable token removes stale headers in every Pure BYOK branch.
        val missingSetupEnv = envWithStaleGatewayVars()
        AiModelManager.applyEnvironmentState(setupCfg, false, port, null, false, missingSetupEnv)
        assertFalse("setup without token removes stale headers", missingSetupEnv.containsKey("AGY_LLM_GATEWAY_HEADERS"))

        val missingSingleEnv = envWithStaleGatewayVars()
        AiModelManager.applyEnvironmentState(singleCfg, false, port, null, false, missingSingleEnv)
        assertFalse("single without token removes stale headers", missingSingleEnv.containsKey("AGY_LLM_GATEWAY_HEADERS"))

        val missingMultiEnv = envWithStaleGatewayVars()
        AiModelManager.applyEnvironmentState(multiCfg, false, port, null, false, missingMultiEnv)
        assertFalse("multi without token removes stale headers", missingMultiEnv.containsKey("AGY_LLM_GATEWAY_HEADERS"))

        val missingGenAiEnv = envWithStaleGatewayVars()
        AiModelManager.applyEnvironmentState(genAiCfg, false, port, null, false, missingGenAiEnv)
        assertFalse("genai without token removes stale headers", missingGenAiEnv.containsKey("AGY_LLM_GATEWAY_HEADERS"))

        // 6. Hybrid branch strips every gateway auth env var and uses derived k<32-hex> path token.
        val hybridEnv = envWithStaleGatewayVars()
        AiModelManager.applyEnvironmentState(singleCfg, true, port, token, true, hybridEnv)
        val expectedCloudCodeUrl = SystemGatewayServer.buildCloudCodeEndpointUrl(port, token)
        assertEq("hybrid local proxy URL", expectedCloudCodeUrl, hybridEnv["CLOUD_CODE_URL"])
        assertTrue(
            "hybrid local proxy URL uses derived /cloudcode/k<32-hex> path token",
            expectedCloudCodeUrl.matches(Regex("^http://127\\.0\\.0\\.1:$port/cloudcode/k[0-9a-f]{32}$")),
        )
        assertFalse(
            "hybrid local proxy URL does not expose raw gateway token",
            expectedCloudCodeUrl.contains(token),
        )
        assertFalse("hybrid removes gateway URL", hybridEnv.containsKey("AGY_LLM_GATEWAY_URL"))
        assertFalse("hybrid removes wire protocol", hybridEnv.containsKey("AGY_LLM_GATEWAY_WIRE_PROTOCOL"))
        assertFalse("hybrid removes API key", hybridEnv.containsKey("AGY_LLM_GATEWAY_API_KEY"))
        assertFalse("hybrid removes headers", hybridEnv.containsKey("AGY_LLM_GATEWAY_HEADERS"))
        assertFalse("hybrid removes models", hybridEnv.containsKey("AGY_LLM_GATEWAY_MODELS"))
        assertFalse("hybrid removes GEMINI_API_KEY", hybridEnv.containsKey("GEMINI_API_KEY"))

        val hybridDirectEnv = envWithStaleGatewayVars()
        AiModelManager.applyEnvironmentState(singleCfg, true, port, token, false, hybridDirectEnv)
        assertFalse("hybrid direct removes CLOUD_CODE_URL", hybridDirectEnv.containsKey("CLOUD_CODE_URL"))
        assertFalse("hybrid direct keeps headers removed", hybridDirectEnv.containsKey("AGY_LLM_GATEWAY_HEADERS"))

        // 7. Rotated token is reflected on the next call (no caching).
        val rotated = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
        val rotatedHeader = JSONObject().put("X-Agy-Gateway-Token", rotated)
        val rotatedEnv = LinkedHashMap<String, String>()
        AiModelManager.applyEnvironmentState(singleCfg, false, port, rotated, false, rotatedEnv)
        assertEq("rotated headers use fresh token", rotatedHeader.toString(), rotatedEnv["AGY_LLM_GATEWAY_HEADERS"])
    }

    private fun findModelById(data: JSONArray, id: String): JSONObject? {
        for (i in 0 until data.length()) {
            val item = data.optJSONObject(i)
            if (item != null && id == item.optString("id", "")) {
                return item
            }
        }
        return null
    }

    private fun findGenAiModelByName(models: JSONArray, name: String): JSONObject? {
        for (i in 0 until models.length()) {
            val item = models.optJSONObject(i)
            if (item != null && name == item.optString("name", "")) {
                return item
            }
        }
        return null
    }

    @Throws(Exception::class)
    private fun testLocalModelListResponses() {
        val openAiProfile = makeProfile(
            "p1", "openai", "OpenAI Test", "sk-test",
            "https://api.openai.com/v1", "openai", true, 0,
            makeModel("gpt-4.1", true, 128000L, 16384L),
            makeModel("gpt-4.1-mini", false, 128000L, 16384L)
        )
        val secondProfile = makeProfile(
            "p2", "openrouter", "OpenRouter", "sk-or",
            "https://openrouter.ai/api/v1", "openai", true, 1,
            makeModel("anthropic/claude-sonnet-4", true, 200000L, 8192L)
        )

        // OpenAI single mode advertises active profile models only (enabled ones).
        val singleCfg = makeConfig(true, false, true, "p1", openAiProfile, secondProfile)
        val singleList = JSONObject(AiModelManager.buildLocalModelsListJson(singleCfg))
        assertEq("openai list object", "list", singleList.optString("object", ""))
        val singleData = singleList.optJSONArray("data")!!
        assertTrue("openai list data present", singleData.length() > 0)
        val gpt = findModelById(singleData, "gpt-4.1")
        assertTrue("openai list has configured active model", gpt != null)
        assertEq("openai model owned_by", "openai", gpt!!.optString("owned_by", ""))
        assertEq("openai list excludes disabled model", null, findModelById(singleData, "gpt-4.1-mini"))
        assertEq("openai list excludes non-active profile model", null, findModelById(singleData, "anthropic/claude-sonnet-4"))
        assertTrue("openai list advertises byok orchestrator", findModelById(singleData, AiModelManager.BYOK_ORCHESTRATOR_MODEL_ID) != null)

        // Multi mode advertises spec.id::rawId for every usable profile.
        val multiCfg = makeConfig(true, true, true, "p1", openAiProfile, secondProfile)
        val multiList = JSONObject(AiModelManager.buildLocalModelsListJson(multiCfg))
        val multiData = multiList.optJSONArray("data")!!
        assertTrue("multi list has prefixed p1 model", findModelById(multiData, "p1::gpt-4.1") != null)
        assertTrue("multi list has prefixed p2 model", findModelById(multiData, "p2::anthropic/claude-sonnet-4") != null)
        assertEq("multi list excludes disabled model", null, findModelById(multiData, "p1::gpt-4.1-mini"))

        // Disabled config advertises only setup model.
        val disabledCfg = makeConfig(false, false, true, "p1", openAiProfile)
        val disabledList = JSONObject(AiModelManager.buildLocalModelsListJson(disabledCfg))
        val disabledData = disabledList.optJSONArray("data")!!
        assertEq("disabled list has setup model", 1, disabledData.length())
        assertTrue("disabled list setup model present", findModelById(disabledData, AiModelManager.BYOK_SETUP_MODEL_ID) != null)

        // Nonselected/disabled profile must not be reported when a usable profile exists.
        val disabledProfile = makeProfile(
            "p-disabled", "openai", "Disabled", "sk-x",
            "https://api.openai.com/v1", "openai", false, 0,
            makeModel("should-not-list", true, 128000L, 16384L)
        )
        val activeDisabledCfg = makeConfig(true, false, true, "p-disabled", disabledProfile, openAiProfile)
        val activeDisabledList = JSONObject(AiModelManager.buildLocalModelsListJson(activeDisabledCfg))
        val activeDisabledData = activeDisabledList.optJSONArray("data")!!
        assertEq("disabled active profile not listed", null, findModelById(activeDisabledData, "should-not-list"))
        assertTrue("fallback usable profile listed", findModelById(activeDisabledData, "gpt-4.1") != null)

        // GenAI model list for active genai profile.
        val genAiProfile = makeProfile(
            "g1", "gemini", "Gemini Test", "AIza-test",
            "https://generativelanguage.googleapis.com", "genai", true, 0,
            makeModel("gemini-2.5-pro", true, 1048576L, 65536L),
            makeModel("gemini-disabled", false, 1048576L, 65536L)
        )
        val genAiCfg = makeConfig(true, false, true, "g1", genAiProfile)
        val genAiList = JSONObject(AiModelManager.buildLocalGenAiModelsListJson(genAiCfg))
        val genAiModels = genAiList.optJSONArray("models")!!
        assertTrue("genai list models present", genAiModels.length() > 0)
        val genAiPro = findGenAiModelByName(genAiModels, "models/gemini-2.5-pro")
        assertTrue("genai list has configured model", genAiPro != null)
        assertEq("genai displayName", "gemini-2.5-pro", genAiPro!!.optString("displayName", ""))
        assertEq("genai inputTokenLimit", 1048576L, genAiPro.optLong("inputTokenLimit", 0L))
        assertEq("genai outputTokenLimit capped", 32768L, genAiPro.optLong("outputTokenLimit", 0L))
        assertEq("genai excludes disabled model", null, findGenAiModelByName(genAiModels, "models/gemini-disabled"))
        assertTrue("genai supports generateContent", genAiPro.optJSONArray("supportedGenerationMethods")?.toString().orEmpty().contains("generateContent"))
        assertTrue(
            "genai list advertises byok orchestrator",
            findGenAiModelByName(genAiModels, "models/${AiModelManager.BYOK_ORCHESTRATOR_MODEL_ID}") != null
        )

        // GenAI multi-mode parity: every usable GenAI profile is advertised with specId::rawId.
        val genAiSecond = makeProfile(
            "g2", "gemini", "Gemini Two", "AIza-two",
            "https://generativelanguage.googleapis.com", "genai", true, 1,
            makeModel("gemini-2.5-flash", true, 1048576L, 65536L)
        )
        val genAiMultiCfg = makeConfig(true, true, true, "g1", genAiProfile, genAiSecond)
        val genAiMultiList = JSONObject(AiModelManager.buildLocalGenAiModelsListJson(genAiMultiCfg))
        val genAiMultiModels = genAiMultiList.optJSONArray("models")!!
        assertTrue("genai multi list has g1 prefixed model", findGenAiModelByName(genAiMultiModels, "models/g1::gemini-2.5-pro") != null)
        assertTrue("genai multi list has g2 prefixed model", findGenAiModelByName(genAiMultiModels, "models/g2::gemini-2.5-flash") != null)

        // Gateway GenAI path parsing/rewriting must preserve a specId:: prefix and action suffix.
        assertEq(
            "gateway genai extract prefixed model",
            "g1::gemini-2.5-pro",
            AiModelManager.extractGatewayGenAiModelFromPath("/v1beta/models/g1::gemini-2.5-pro:streamGenerateContent?alt=sse")
        )
        assertEq(
            "gateway genai rewrite replaces prefixed model only",
            "/v1beta/models/gemini-2.5-flash:generateContent",
            AiModelManager.rewriteGatewayGenAiModelInPath("/v1beta/models/g1::gemini-2.5-pro:generateContent", "gemini-2.5-flash")
        )
        assertEq(
            "gateway genai extract plain model",
            "gemini-2.5-pro",
            AiModelManager.extractGatewayGenAiModelFromPath("/v1beta/models/gemini-2.5-pro:generateContent")
        )
        assertEq(
            "gateway genai rewrite plain model",
            "/v1beta/models/gemini-2.5-flash:generateContent",
            AiModelManager.rewriteGatewayGenAiModelInPath("/v1beta/models/gemini-2.5-pro:generateContent", "gemini-2.5-flash")
        )

        // Orchestrator resolution falls back to another usable profile when active has no models.
        val emptyModelsProfile = makeProfile(
            "g-empty", "gemini", "Empty", "AIza-empty",
            "https://generativelanguage.googleapis.com", "genai", true, 0
        )
        val orchCfg = makeConfig(true, false, true, "g-empty", emptyModelsProfile, genAiSecond)
        val orchAll = AiProfileStore.extractSpecs(orchCfg)
        val orchUsable = AiModelManager.filterUsableSpecs(orchAll)
        assertEq(
            "orchestrator resolves usable profile with models",
            "gemini-2.5-flash",
            AiModelManager.resolveOrchestratorModelId(orchCfg, orchAll, orchUsable)
        )

        // Disabled config advertises setup-required sentinel on /v1beta/models.
        val genAiDisabledCfg = makeConfig(false, false, true, "g1", genAiProfile)
        val genAiDisabledList = JSONObject(AiModelManager.buildLocalGenAiModelsListJson(genAiDisabledCfg))
        val genAiDisabledModels = genAiDisabledList.optJSONArray("models")!!
        assertEq("genai disabled list has setup sentinel", 1, genAiDisabledModels.length())
        val genAiSetupModel = findGenAiModelByName(genAiDisabledModels, "models/${AiModelManager.BYOK_SETUP_MODEL_ID}")
        assertTrue("genai disabled exposes byok-setup-required", genAiSetupModel != null)
        assertEq("genai setup inputTokenLimit", 131072L, genAiSetupModel!!.optLong("inputTokenLimit", 0L))
        assertEq("genai setup outputTokenLimit", 32768L, genAiSetupModel.optLong("outputTokenLimit", 0L))

        // Unusable genai profile must also return setup sentinel.
        val genAiUnusable = makeProfile(
            "g2", "gemini", "No Key", "",
            "https://generativelanguage.googleapis.com", "genai", true, 0,
            makeModel("gemini-2.5-flash", true, 1048576L, 65536L)
        )
        val genAiUnusableCfg = makeConfig(true, false, true, "g2", genAiUnusable)
        val genAiUnusableList = JSONObject(AiModelManager.buildLocalGenAiModelsListJson(genAiUnusableCfg))
        val genAiUnusableModels = genAiUnusableList.optJSONArray("models")!!
        assertEq("genai unusable list has setup sentinel", 1, genAiUnusableModels.length())
        assertTrue(
            "genai unusable exposes byok-setup-required",
            findGenAiModelByName(genAiUnusableModels, "models/${AiModelManager.BYOK_SETUP_MODEL_ID}") != null
        )

        // Unified /v1beta/models must expose non-GenAI profiles (preserving 1.0M context
        // and real smaller cloud windows, capping outputTokenLimit <= 32768) and slash-prefixed IDs.
        val deepseekProfile = makeProfile(
            "prof_ds", "openrouter", "OpenRouter DS", "sk-or-ds",
            "https://openrouter.ai/api/v1", "openai", true, 0,
            makeModel("deepseek/deepseek-v4.1-flash", true, 1000000L, 65536L),
            makeModel("tiny-ctx-model", true, 32000L, 65536L)
        )
        val singleNonGenAiCfg = makeConfig(true, false, true, "prof_ds", deepseekProfile)
        val singleNonGenAiModels = JSONObject(AiModelManager.buildLocalGenAiModelsListJson(singleNonGenAiCfg)).optJSONArray("models")!!
        val dsModel = findGenAiModelByName(singleNonGenAiModels, "models/deepseek/deepseek-v4.1-flash")
        assertTrue("genai list exposes non-genai slash model", dsModel != null)
        assertEq("1.0M context preserved on genai list", 1000000L, dsModel!!.optLong("inputTokenLimit", 0L))
        assertEq("outputTokenLimit capped at 32768", 32768L, dsModel.optLong("outputTokenLimit", 0L))
        val tinyModel = findGenAiModelByName(singleNonGenAiModels, "models/tiny-ctx-model")
        assertTrue("tiny-ctx model present", tinyModel != null)
        assertEq("cloud sub-65536 context preserved", 32000L, tinyModel!!.optLong("inputTokenLimit", 0L))

        val mixedMultiCfg = makeConfig(true, true, true, "prof_ds", deepseekProfile, genAiProfile)
        val mixedMultiModels = JSONObject(AiModelManager.buildLocalGenAiModelsListJson(mixedMultiCfg)).optJSONArray("models")!!
        val prefixedDs = findGenAiModelByName(mixedMultiModels, "models/prof_ds::deepseek/deepseek-v4.1-flash")
        assertTrue("multi genai list exposes prefixed non-genai profile", prefixedDs != null)
        assertEq("multi 1.0M context preserved", 1000000L, prefixedDs!!.optLong("inputTokenLimit", 0L))
        assertTrue("multi genai list exposes genai profile too", findGenAiModelByName(mixedMultiModels, "models/g1::gemini-2.5-pro") != null)

        // GenAI path parsing/rewriting/action edges: slash model IDs, colon tags, percent-encoding, countTokens.
        assertEq(
            "genai extract slash model",
            "deepseek/deepseek-v4.1-flash",
            AiModelManager.extractGatewayGenAiModelFromPath("/v1beta/models/deepseek/deepseek-v4.1-flash:streamGenerateContent?alt=sse")
        )
        assertEq(
            "genai extract action slash model",
            "streamGenerateContent",
            AiModelManager.extractGatewayGenAiActionFromPath("/v1beta/models/deepseek/deepseek-v4.1-flash:streamGenerateContent?alt=sse")
        )
        assertEq(
            "genai rewrite slash model",
            "/v1beta/models/deepseek/deepseek-v4.1-flash:streamGenerateContent?alt=sse",
            AiModelManager.rewriteGatewayGenAiModelInPath("/v1beta/models/prof_ds::deepseek/deepseek-v4.1-flash:streamGenerateContent?alt=sse", "deepseek/deepseek-v4.1-flash")
        )
        assertEq(
            "genai extract ollama colon tag",
            "qwen2.5-coder:7b",
            AiModelManager.extractGatewayGenAiModelFromPath("/v1beta/models/qwen2.5-coder:7b:streamGenerateContent")
        )
        assertEq(
            "genai extract ollama action",
            "streamGenerateContent",
            AiModelManager.extractGatewayGenAiActionFromPath("/v1beta/models/qwen2.5-coder:7b:streamGenerateContent")
        )
        assertEq(
            "genai extract countTokens action",
            "countTokens",
            AiModelManager.extractGatewayGenAiActionFromPath("/v1beta/models/deepseek/deepseek-v4.1-flash:countTokens")
        )
        assertEq(
            "genai extract percent-encoded slash and action",
            "deepseek/deepseek-v4.1-flash",
            AiModelManager.extractGatewayGenAiModelFromPath("/v1beta/models/deepseek%2Fdeepseek-v4.1-flash:generateContent")
        )
    }

    private fun testEnterpriseOrchestratorModelIds() {
        assertTrue("hybrid orchestrator id", AiModelManager.isOrchestratorModelId("gemini-pro-orchestrator-hybrid"))
        assertTrue("canonical orchestrator id", AiModelManager.isOrchestratorModelId("gemini-pro-orchestrator"))
        assertTrue("coordinator orchestrator id", AiModelManager.isOrchestratorModelId("gemini-pro-coordinator"))
        assertTrue("versioned orchestrator id", AiModelManager.isOrchestratorModelId("gemini-pro-orchestrator-v2"))
        assertTrue("case-insensitive orchestrator id", AiModelManager.isOrchestratorModelId("  GEMINI-PRO-ORCHESTRATOR  "))
        assertFalse("normal gemini model is not orchestrator", AiModelManager.isOrchestratorModelId("gemini-2.5-pro"))
        assertFalse("normal claude model is not orchestrator", AiModelManager.isOrchestratorModelId("claude-sonnet-4-6"))
        assertFalse("blank id is not orchestrator", AiModelManager.isOrchestratorModelId("  "))
        assertFalse("null id is not orchestrator", AiModelManager.isOrchestratorModelId(null))
    }

    private fun deleteRecursive(f: File?) {
        if (f == null || !f.exists()) return
        if (f.isDirectory) {
            f.listFiles()?.forEach { deleteRecursive(it) }
        }
        f.delete()
    }

    private fun testPureByokLiveRefreshCompatibilityAndDecision() {
        val openAiProfile = makeProfile(
            "p1", "openai", "OpenAI Test", "sk-test",
            "https://api.openai.com/v1", "openai", true, 0,
            makeModel("gpt-4.1", true, 128000L, 16384L)
        )
        val genAiProfile = makeProfile(
            "g1", "gemini", "Gemini One", "AIza-1",
            "https://generativelanguage.googleapis.com", "genai", true, 0,
            makeModel("gemini-2.5-pro", true, 1048576L, 65536L)
        )
        val genAiSecond = makeProfile(
            "g2", "gemini", "Gemini Two", "AIza-2",
            "https://generativelanguage.googleapis.com", "genai", true, 1,
            makeModel("gemini-2.5-flash", true, 1048576L, 65536L)
        )
        val genAiEmptyModels = makeProfile(
            "g-empty", "gemini", "Gemini Empty", "AIza-empty",
            "https://generativelanguage.googleapis.com", "genai", true, 0,
            makeModel("gemini-disabled", false, 1048576L, 65536L)
        )

        val setupCfg = makeConfig(false, false, true, "", openAiProfile)
        val openAiCfg = makeConfig(true, false, true, "p1", openAiProfile)
        val genAiCfg = makeConfig(true, false, true, "g1", genAiProfile)
        val genAiMultiCfg = makeConfig(true, true, true, "g1", genAiProfile, genAiSecond)
        val mixedMultiCfg = makeConfig(true, true, true, "g1", genAiProfile, openAiProfile)
        val genAiNoModelsCfg = makeConfig(true, false, true, "g-empty", genAiEmptyModels)

        // 1. resolvePureByokGatewayWireProtocol: Pure BYOK always uses genai.
        assertEq("hybrid protocol empty", "", AiModelManager.resolvePureByokGatewayWireProtocol(true, openAiCfg))
        assertEq("setup protocol genai", "genai", AiModelManager.resolvePureByokGatewayWireProtocol(false, setupCfg))
        assertEq("openai protocol genai", "genai", AiModelManager.resolvePureByokGatewayWireProtocol(false, openAiCfg))
        assertEq("genai-only protocol genai", "genai", AiModelManager.resolvePureByokGatewayWireProtocol(false, genAiCfg))
        assertEq("mixed multi protocol genai", "genai", AiModelManager.resolvePureByokGatewayWireProtocol(false, mixedMultiCfg))

        // 2. isPureByokConfigCompatibleWithRunningGateway: genai accepts all live Pure BYOK edits.
        assertFalse("not in gateway mode -> incompatible", AiModelManager.isPureByokConfigCompatibleWithRunningGateway(false, "genai", openAiCfg))
        assertFalse("openai gateway incompatible", AiModelManager.isPureByokConfigCompatibleWithRunningGateway(true, "openai", openAiCfg))
        assertFalse("empty gateway proto incompatible", AiModelManager.isPureByokConfigCompatibleWithRunningGateway(true, "", openAiCfg))

        assertTrue("genai gateway accepts openai edits live", AiModelManager.isPureByokConfigCompatibleWithRunningGateway(true, "genai", openAiCfg))
        assertTrue("genai gateway accepts genai edits live", AiModelManager.isPureByokConfigCompatibleWithRunningGateway(true, "genai", genAiCfg))
        assertTrue("genai gateway accepts multi-genai live", AiModelManager.isPureByokConfigCompatibleWithRunningGateway(true, "genai", genAiMultiCfg))
        assertTrue("genai gateway accepts mixed multi live", AiModelManager.isPureByokConfigCompatibleWithRunningGateway(true, "genai", mixedMultiCfg))
        assertTrue("genai gateway accepts disabled setup live", AiModelManager.isPureByokConfigCompatibleWithRunningGateway(true, "genai", setupCfg))
        assertTrue("genai gateway accepts zero enabled models live", AiModelManager.isPureByokConfigCompatibleWithRunningGateway(true, "genai", genAiNoModelsCfg))

        // 3. shouldLiveRefreshPureByokSave decision matrix
        assertTrue(
            "pure BYOK inside workbench live refreshes with zero restart",
            AiModelManager.shouldLiveRefreshPureByokSave(false, false, true, false, true, "genai", openAiCfg)
        )
        assertTrue(
            "pure BYOK openai live refreshes on genai gateway with zero restart",
            AiModelManager.shouldLiveRefreshPureByokSave(false, false, true, false, true, "genai", openAiCfg)
        )
        assertFalse(
            "old openai gateway protocol requires restart",
            AiModelManager.shouldLiveRefreshPureByokSave(false, false, true, false, true, "openai", openAiCfg)
        )
        assertFalse(
            "exiting login screen (pendingAddAccount=true) restarts core into BYOK mode",
            AiModelManager.shouldLiveRefreshPureByokSave(false, true, true, false, false, "", openAiCfg)
        )
        assertFalse(
            "core not ready falls back to restart",
            AiModelManager.shouldLiveRefreshPureByokSave(false, false, false, false, true, "openai", openAiCfg)
        )
        assertFalse(
            "core restarting does not claim live refresh",
            AiModelManager.shouldLiveRefreshPureByokSave(false, false, true, true, true, "openai", openAiCfg)
        )
        assertFalse(
            "hybrid OAuth mode handled separately",
            AiModelManager.shouldLiveRefreshPureByokSave(true, false, true, false, false, "", openAiCfg)
        )
    }

    @Test
    @Throws(Exception::class)
    fun testPureByokEffortExpansionAndTranslation() {
        // 1. stripEffortSuffix
        assertEq("strip bare effort", Pair("deepseek-v4.1-flash", "high"), AiProfileStore.stripEffortSuffix("deepseek-v4.1-flash::effort=high"))
        assertEq("strip prefixed effort", Pair("prof_1::deepseek-v4.1-flash", "xhigh"), AiProfileStore.stripEffortSuffix("prof_1::deepseek-v4.1-flash::effort=XHIGH"))
        assertEq("strip models/ effort", Pair("models/gemini-2.5-pro", "none"), AiProfileStore.stripEffortSuffix("models/gemini-2.5-pro::effort=off"))
        assertEq("strip agy-byok effort", Pair("agy-byok::auto::deepseek-v4", "medium"), AiProfileStore.stripEffortSuffix("agy-byok::auto::deepseek-v4::effort=medium"))
        assertEq("strip no effort", Pair("deepseek-v4.1-flash", ""), AiProfileStore.stripEffortSuffix("deepseek-v4.1-flash"))
        assertEq("strip invalid effort untouched", Pair("deepseek::effort=bogus", ""), AiProfileStore.stripEffortSuffix("deepseek::effort=bogus"))

        // 2. OpenAI /v1/models expansion for single and multi mode
        val modelWithTwoEfforts = makeModel("deepseek-v4.1-flash", true, 128000L, 16384L).apply {
            put("supportedEfforts", JSONArray().put("high").put("max"))
        }
        val modelWithOneEffort = makeModel("single-effort-model", true, 128000L, 16384L).apply {
            put("supportedEfforts", JSONArray().put("high"))
        }
        val modelWithZeroEfforts = makeModel("no-effort-model", true, 128000L, 16384L).apply {
            put("supportedEfforts", JSONArray())
        }
        val pEff = makeProfile(
            "p_eff", "openai", "EffProvider", "sk-eff",
            "https://api.openai.com/v1", "openai", true, 0,
            modelWithTwoEfforts, modelWithOneEffort, modelWithZeroEfforts
        )
        val pOther = makeProfile(
            "p_other", "openrouter", "OtherProvider", "sk-other",
            "https://openrouter.ai/api/v1", "openai", true, 1,
            makeModel("other-model", true, 128000L, 16384L).apply {
                put("supportedEfforts", JSONArray().put("low").put("medium"))
            }
        )

        val singleCfg = makeConfig(true, false, true, "p_eff", pEff, pOther)
        val singleData = JSONObject(AiModelManager.buildLocalModelsListJson(singleCfg)).optJSONArray("data")!!
        assertTrue("single expands high", findModelById(singleData, "deepseek-v4.1-flash::effort=high") != null)
        assertTrue("single expands max", findModelById(singleData, "deepseek-v4.1-flash::effort=max") != null)
        assertEq("single omits bare when >=2 efforts", null, findModelById(singleData, "deepseek-v4.1-flash"))
        assertTrue("single keeps bare for 1 effort", findModelById(singleData, "single-effort-model") != null)
        assertTrue("single keeps bare for 0 efforts", findModelById(singleData, "no-effort-model") != null)

        val multiCfg = makeConfig(true, true, true, "p_eff", pEff, pOther)
        val multiData = JSONObject(AiModelManager.buildLocalModelsListJson(multiCfg)).optJSONArray("data")!!
        assertTrue("multi expands p_eff high", findModelById(multiData, "p_eff::deepseek-v4.1-flash::effort=high") != null)
        assertTrue("multi expands p_eff max", findModelById(multiData, "p_eff::deepseek-v4.1-flash::effort=max") != null)
        assertTrue("multi expands p_other low", findModelById(multiData, "p_other::other-model::effort=low") != null)
        assertTrue("multi expands p_other medium", findModelById(multiData, "p_other::other-model::effort=medium") != null)

        // 3. GenAI /v1beta/models expansion + displayName (single & multi)
        val gemModel = makeModel("gemini-2.5-pro", true, 1048576L, 65536L).apply {
            put("displayName", "Gemini 2.5 Pro")
            put("supportedEfforts", JSONArray().put("low").put("high"))
        }
        val g1 = makeProfile(
            "g1", "gemini", "GemOne", "AIza-1",
            "https://generativelanguage.googleapis.com", "genai", true, 0,
            gemModel
        )
        val g2 = makeProfile(
            "g2", "gemini", "GemTwo", "AIza-2",
            "https://generativelanguage.googleapis.com", "genai", true, 1,
            makeModel("gemini-2.5-flash", true, 1048576L, 65536L).apply {
                put("displayName", "Gemini 2.5 Flash")
                put("supportedEfforts", JSONArray().put("medium").put("high"))
            }
        )
        val genSingleCfg = makeConfig(true, false, true, "g1", g1)
        val genSingleModels = JSONObject(AiModelManager.buildLocalGenAiModelsListJson(genSingleCfg)).optJSONArray("models")!!
        val proLow = findGenAiModelByName(genSingleModels, "models/gemini-2.5-pro::effort=low")
        val proHigh = findGenAiModelByName(genSingleModels, "models/gemini-2.5-pro::effort=high")
        assertTrue("genai single expands low", proLow != null)
        assertEq("genai single low displayName", "Gemini 2.5 Pro (Low)", proLow!!.optString("displayName"))
        assertTrue("genai single expands high", proHigh != null)
        assertEq("genai single high displayName", "Gemini 2.5 Pro (High)", proHigh!!.optString("displayName"))

        val genMultiCfg = makeConfig(true, true, true, "g1", g1, g2)
        val genMultiModels = JSONObject(AiModelManager.buildLocalGenAiModelsListJson(genMultiCfg)).optJSONArray("models")!!
        val g1High = findGenAiModelByName(genMultiModels, "models/g1::gemini-2.5-pro::effort=high")
        val g2Med = findGenAiModelByName(genMultiModels, "models/g2::gemini-2.5-flash::effort=medium")
        assertTrue("genai multi expands g1 high", g1High != null)
        assertEq("genai multi g1 displayName with profile tag", "Gemini 2.5 Pro [GemOne] (High)", g1High!!.optString("displayName"))
        assertTrue("genai multi expands g2 medium", g2Med != null)
        assertEq("genai multi g2 displayName with profile tag", "Gemini 2.5 Flash [GemTwo] (Medium)", g2Med!!.optString("displayName"))

        // 4. Percent-encoded GenAI path extraction
        assertEq(
            "percent-decoded genai effort model",
            "gemini-2.5-pro::effort=high",
            AiModelManager.extractGatewayGenAiModelFromPath("/v1beta/models/gemini-2.5-pro%3A%3Aeffort%3Dhigh:generateContent")
        )

        // 5. applyEffortToOpenAiRequest (OpenAI vs OpenRouter)
        val openAiReq = JSONObject()
        AiModelManager.applyEffortToOpenAiRequest(openAiReq, "high", "openai", "openai")
        assertEq("openai sends reasoning_effort", "high", openAiReq.optString("reasoning_effort"))
        assertFalse("openai omits reasoning object", openAiReq.has("reasoning"))

        val orReq = JSONObject()
        AiModelManager.applyEffortToOpenAiRequest(orReq, "xhigh", "openrouter", "openai")
        assertEq("openrouter sends reasoning.effort", "xhigh", orReq.optJSONObject("reasoning")?.optString("effort"))
        assertFalse("openrouter omits reasoning_effort", orReq.has("reasoning_effort"))

        // 6. Anthropic effort translation
        val anthNoneReq = JSONObject()
            .put("temperature", 0.5)
            .put("thinking", JSONObject().put("type", "enabled").put("budget_tokens", 2048))
        AiModelManager.applyEffortToAnthropicRequest(anthNoneReq, "none")
        assertFalse("anthropic none removes thinking", anthNoneReq.has("thinking"))
        assertEq("anthropic none preserves temperature", 0.5, anthNoneReq.optDouble("temperature"))

        val anthConvInput = JSONObject()
            .put("model", "claude-sonnet-4")
            .put("max_tokens", 8192)
            .put("temperature", 0.7)
            .put("top_p", 0.9)
            .put("reasoning_effort", "high")
            .put("messages", JSONArray().put(JSONObject().put("role", "user").put("content", "hi")))
        val anthConvOut = AiModelManager.convertOpenAiToAnthropicRequest(anthConvInput, "claude-sonnet-4", null)
        assertTrue("anthropic thinking enabled", anthConvOut.optJSONObject("thinking") != null)
        assertEq("anthropic thinking budget", 16384, anthConvOut.optJSONObject("thinking")!!.optInt("budget_tokens"))
        assertEq("anthropic bumps max_tokens for high headroom", 24576, anthConvOut.optInt("max_tokens"))
        assertFalse("anthropic thinking strips temperature", anthConvOut.has("temperature"))
        assertFalse("anthropic thinking strips top_p", anthConvOut.has("top_p"))

        val anthTinyMax = JSONObject().put("max_tokens", 512)
        AiModelManager.applyEffortToAnthropicRequest(anthTinyMax, "medium")
        assertEq("anthropic tiny max budget_tokens", 8192, anthTinyMax.optJSONObject("thinking")!!.optInt("budget_tokens"))
        assertEq("anthropic bumps max_tokens above budget", 8192 + 4096, anthTinyMax.optInt("max_tokens"))

        // 7. applyEffortToGenAiRequestBody
        val genHigh = AiModelManager.applyEffortToGenAiRequestBody("""{"contents":[]}""", "high")
        val genHighJson = JSONObject(genHigh!!)
        assertEq(
            "genai high thinkingBudget",
            16384,
            genHighJson.optJSONObject("generationConfig")?.optJSONObject("thinkingConfig")?.optInt("thinkingBudget")
        )
        val genNone = AiModelManager.applyEffortToGenAiRequestBody("""{"contents":[]}""", "none")
        val genNoneJson = JSONObject(genNone!!)
        assertEq(
            "genai none thinkingBudget",
            0,
            genNoneJson.optJSONObject("generationConfig")?.optJSONObject("thinkingConfig")?.optInt("thinkingBudget")
        )
        assertEq(
            "genai invalid JSON passthrough",
            "{not-json",
            AiModelManager.applyEffortToGenAiRequestBody("{not-json", "high")
        )
    }

    @Test
    @Throws(Exception::class)
    fun testNativeGenAiUnwrappedSseAndJson() {
        // OpenAI SSE translated for native /v1beta must emit unwrapped Gemini JSON events (no outer {"response": ...}).
        val openAiSse = "data: {\"choices\":[{\"delta\":{\"content\":\"hello native\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
        val openAiOut = ByteArrayOutputStream()
        GeminiWireTranslator.streamOpenAiSseToCloudCode(
            ByteArrayInputStream(openAiSse.toByteArray(StandardCharsets.UTF_8)),
            openAiOut,
            null,
            12,
            false,
            true
        )
        val openAiWire = String(openAiOut.toByteArray(), StandardCharsets.UTF_8)
        assertTrue("native genai openai sse has text", openAiWire.contains("hello native"))
        assertFalse("native genai openai sse has no outer response wrapper", openAiWire.contains("\"response\""))
        for (line in openAiWire.split(Regex("\r?\n"))) {
            if (line.startsWith("data: ")) {
                val obj = JSONObject(line.substring(6).trim())
                assertTrue("native genai sse payload is direct Gemini candidate/usage object", obj.has("candidates") || obj.has("usageMetadata"))
            }
        }

        // Anthropic SSE translated for native /v1beta must also unwrap.
        val anthSse = "data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"claude native\"}}\n\n" +
            "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n"
        val anthOut = ByteArrayOutputStream()
        GeminiWireTranslator.streamAnthropicSseToCloudCode(
            ByteArrayInputStream(anthSse.toByteArray(StandardCharsets.UTF_8)),
            anthOut,
            null,
            12,
            true
        )
        val anthWire = String(anthOut.toByteArray(), StandardCharsets.UTF_8)
        assertTrue("native genai anthropic sse has text", anthWire.contains("claude native"))
        assertFalse("native genai anthropic sse has no outer response wrapper", anthWire.contains("\"response\""))

        // Non-streaming OpenAI JSON converted for native /v1beta must unwrap CloudCode envelope.
        val oaiJson = JSONObject("{\"choices\":[{\"finish_reason\":\"stop\",\"message\":{\"role\":\"assistant\",\"content\":\"json native\"}}]}")
        val wrapped = GeminiWireTranslator.convertOpenAiJsonToCloudCode(oaiJson, 10)
        val unwrapped = wrapped.optJSONObject("response") ?: wrapped
        assertFalse("unwrapped native genai json has no outer response key", unwrapped.has("response"))
        assertTrue("unwrapped native genai json has candidates", unwrapped.has("candidates"))
    }

    @Test
    @Throws(Exception::class)
    fun runSuite() {
        passed = 0
        testReadPublishedGatewayToken()
        testGatewayAuthHeadersFormat()
        testPureByokEnvironmentBranches()
        testLocalModelListResponses()
        testEnterpriseOrchestratorModelIds()
        testPureByokLiveRefreshCompatibilityAndDecision()
        testPureByokEffortExpansionAndTranslation()
        testNativeGenAiUnwrappedSseAndJson()
        println("GatewayAuthEnvTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        @Throws(Exception::class)
        fun main(args: Array<String>) {
            GatewayAuthEnvTest().runSuite()
        }
    }
}
