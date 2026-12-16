package com.paragrav.ai

import org.junit.Test
import java.io.IOException
import java.util.Arrays
import java.util.Collections

/**
 * Pure-JVM unit test suite for multi-profile BYOK error classification,
 * failover candidate ordering, cooldown expiry, and cross-provider model mapping.
 */
class AiFailoverTest {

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

    private fun makeProfile(
        id: String,
        name: String,
        providerId: String,
        apiKey: String,
        wireProtocol: String,
        enabled: Boolean,
        priority: Int,
        enabledModels: List<String>,
        thinkingModels: List<String>
    ): AiProfileStore.ProfileSpec = AiProfileStore.ProfileSpec(
        id,
        name,
        providerId,
        apiKey,
        "https://example.com/v1",
        wireProtocol,
        enabled,
        priority,
        false,
        enabledModels,
        enabledModels,
        thinkingModels,
        null
    )

    private fun testErrorClassification() {
        val cd = 300_000L

        val d401 = AiProfileHealth.classifyHttpFailure(
            401, "{\"error\":{\"message\":\"Invalid API key\"}}", null, cd
        )
        assertTrue("401 should failover", d401.shouldFailover)
        assertEq("401 category", AiProfileHealth.STATUS_AUTH_ERROR, d401.category)
        assertTrue("401 cooldown >= 30m", d401.cooldownMs >= 1_800_000L)

        val d402 = AiProfileHealth.classifyHttpFailure(
            402, "{\"error\":{\"message\":\"Insufficient credit\"}}", null, cd
        )
        assertTrue("402 should failover", d402.shouldFailover)
        assertEq("402 category", AiProfileHealth.STATUS_EXHAUSTED, d402.category)

        val d403 = AiProfileHealth.classifyHttpFailure(
            403, "{\"error\":{\"message\":\"Quota exceeded\"}}", null, cd
        )
        assertTrue("403 should failover", d403.shouldFailover)
        assertEq("403 category", AiProfileHealth.STATUS_EXHAUSTED, d403.category)

        val d429Quota = AiProfileHealth.classifyHttpFailure(
            429,
            "{\"error\":{\"message\":\"You exceeded your current quota, please check your billing\"}}",
            null,
            cd
        )
        assertTrue("429 quota should failover", d429Quota.shouldFailover)
        assertEq("429 quota category", AiProfileHealth.STATUS_EXHAUSTED, d429Quota.category)
        assertTrue("429 quota cooldown >= 10m", d429Quota.cooldownMs >= 600_000L)

        val d429Rate = AiProfileHealth.classifyHttpFailure(
            429, "{\"error\":{\"message\":\"Rate limit reached, slow down\"}}", "45", cd
        )
        assertTrue("429 rate should failover", d429Rate.shouldFailover)
        assertEq("429 rate category", AiProfileHealth.STATUS_RATE_LIMITED, d429Rate.category)
        assertEq("429 Retry-After 45s", 45_000L, d429Rate.cooldownMs)

        val d400Credit = AiProfileHealth.classifyHttpFailure(
            400,
            "{\"error\":{\"type\":\"invalid_request_error\",\"message\":\"Your credit balance is too low to access the Anthropic API\"}}",
            null,
            cd
        )
        assertTrue("400 Anthropic credit balance should failover", d400Credit.shouldFailover)
        assertEq("400 Anthropic credit category", AiProfileHealth.STATUS_EXHAUSTED, d400Credit.category)

        val d400Key = AiProfileHealth.classifyHttpFailure(
            400, "{\"error\":{\"message\":\"API key not valid. Please pass a valid API key.\"}}", null, cd
        )
        assertTrue("400 Gemini invalid key should failover", d400Key.shouldFailover)
        assertEq("400 Gemini key category", AiProfileHealth.STATUS_AUTH_ERROR, d400Key.category)

        val d404Model = AiProfileHealth.classifyHttpFailure(
            404, "{\"error\":{\"message\":\"model_not_found: does not exist\"}}", null, cd
        )
        assertTrue("404 model not found should failover", d404Model.shouldFailover)
        assertEq("404 model category", AiProfileHealth.STATUS_MODEL_ERROR, d404Model.category)

        val d400Normal = AiProfileHealth.classifyHttpFailure(
            400, "{\"error\":{\"message\":\"temperature must be between 0 and 2\"}}", null, cd
        )
        assertFalse("400 normal param error should NOT failover", d400Normal.shouldFailover)

        val d503 = AiProfileHealth.classifyHttpFailure(503, "Service Unavailable", null, cd)
        assertTrue("503 should failover", d503.shouldFailover)
        assertEq("503 category", AiProfileHealth.STATUS_SERVER_ERROR, d503.category)

        val dNet = AiProfileHealth.classifyNetworkFailure(IOException("Connection reset"), cd)
        assertTrue("IOException should failover", dNet.shouldFailover)
        assertEq("IOException category", AiProfileHealth.STATUS_NETWORK_ERROR, dNet.category)
    }

    private fun testCandidateChainAndCooldown() {
        val health = AiProfileHealth()
        val t0 = 1_000_000L

        val g1 = makeProfile(
            "g1", "Gemini 1", "gemini", "k1", "genai",
            true, 0, Arrays.asList("gemini-2.5-pro", "gemini-2.5-flash"),
            Collections.singletonList("gemini-2.5-pro")
        )
        val g2 = makeProfile(
            "g2", "Gemini 2", "gemini", "k2", "genai",
            true, 1, Arrays.asList("gemini-2.5-flash"),
            Collections.singletonList("gemini-2.5-flash")
        )
        val or1 = makeProfile(
            "or1", "OpenRouter", "openrouter", "k3", "openai",
            true, 2, Arrays.asList("anthropic/claude-sonnet-4", "google/gemini-2.5-pro-preview"),
            Collections.singletonList("anthropic/claude-sonnet-4")
        )
        val disabled = makeProfile(
            "dis", "Disabled", "openai", "k4", "openai",
            false, 3, Arrays.asList("gpt-4.1"), Collections.emptyList()
        )

        val all = Arrays.asList(g1, g2, or1, disabled)

        // Healthy order: g1 -> g2 -> or1 (disabled excluded)
        val c1 = AiProfileStore.buildCandidateChain(all, "g1", null, null, true, health, t0)
        assertEq("healthy chain size", 3, c1.size)
        assertEq("chain[0]", "g1", c1[0].id)
        assertEq("chain[1] same provider", "g2", c1[1].id)
        assertEq("chain[2] cross provider", "or1", c1[2].id)

        // Fail g1 permanently (402 exhausted), fail g2 with 60s transient rate-limit cooldown
        health.recordFailure(
            "g1",
            AiProfileHealth.FailureDecision(true, AiProfileHealth.STATUS_EXHAUSTED, 1_800_000L, "exhausted", 402, true),
            t0
        )
        health.recordFailure(
            "g2",
            AiProfileHealth.FailureDecision(true, AiProfileHealth.STATUS_RATE_LIMITED, 60_000L, "429", 429, false),
            t0
        )

        // At t0+10s: or1 is healthy first, then g2 (transient cooldown), while g1 (hard-blocked) is excluded
        val c2 = AiProfileStore.buildCandidateChain(all, "g1", null, null, true, health, t0 + 10_000L)
        assertEq("cooldown chain excludes exhausted g1", 2, c2.size)
        assertEq("cooldown chain[0]", "or1", c2[0].id)
        assertEq("cooldown chain[1] transient g2", "g2", c2[1].id)

        // At t0+70s: g2 cooldown expired -> healthy again! g1 still hard-blocked
        assertFalse("g2 cooldown expired", health.isInCooldown("g2", t0 + 70_000L))
        assertTrue("g1 still in cooldown", health.isInCooldown("g1", t0 + 70_000L))
        assertTrue("g1 still hard-blocked", health.isHardBlocked("g1", t0 + 70_000L))

        // Manual clearProfile recovers g1 immediately
        health.clearProfile("g1")
        assertFalse("g1 cleared", health.isInCooldown("g1", t0 + 70_000L))
        assertFalse("g1 hard-block cleared", health.isHardBlocked("g1", t0 + 70_000L))

        // autoFailover=false returns only 1 primary when healthy, empty when hard-blocked
        val cOff = AiProfileStore.buildCandidateChain(all, "g1", null, null, false, health, t0)
        assertEq("autoFailover=false size", 1, cOff.size)
        assertEq("autoFailover=false item", "g1", cOff[0].id)

        health.recordFailure(
            "g1",
            AiProfileHealth.FailureDecision(true, AiProfileHealth.STATUS_EXHAUSTED, 1_800_000L, "exhausted", 402, true),
            t0
        )
        val cOffBlocked = AiProfileStore.buildCandidateChain(all, "g1", null, null, false, health, t0 + 1_000L)
        assertEq("autoFailover=false exhausted g1 excluded", 0, cOffBlocked.size)
    }

    private fun testExhaustionParsingAndAutoPool() {
        val cd = 60_000L
        val t0 = 1_700_000_000_000L

        // 1. Real-world daily exhaustion message with UTC clock + relative hours/minutes
        val coarenaMsg = "Today's free usage is used up. It resets at 00:00 UTC, in 7 h 23 min."
        val exTimed = AiProfileHealth.classifyHttpFailure(429, coarenaMsg, null, cd, t0)
        assertTrue("timed 429 exhaustion fails over", exTimed.shouldFailover)
        assertEq("timed 429 category", AiProfileHealth.STATUS_EXHAUSTED, exTimed.category)
        assertFalse("timed 429 not permanent", exTimed.permanent)
        assertEq("7 h 23 min -> 26580000ms", 26_580_000L, exTimed.cooldownMs)

        // 2. UTC wall-clock reset only ("resets at 00:00 UTC")
        val utcMs = AiProfileHealth.parseResetDurationMs(null, "Quota exhausted, resets at 00:00 UTC.", t0)
        assertTrue("UTC wall-clock reset positive and <= 24h", utcMs > 0L && utcMs <= 86_400_000L)

        // 3. Permanent exhaustion (402 / no reset hint) remains blocked 24h+ later
        val health = AiProfileHealth()
        val p1 = makeProfile(
            "p1", "Key 1", "openrouter", "k1", "openai",
            true, 0, Arrays.asList("deepseek-v4"), Collections.emptyList()
        )
        val p2 = makeProfile(
            "p2", "Key 2", "openrouter", "k2", "openai",
            true, 1, Arrays.asList("deepseek-v4"), Collections.emptyList()
        )
        val p3 = makeProfile(
            "p3", "Key 3", "openrouter", "k3", "openai",
            true, 2, Arrays.asList("deepseek-v4"), Collections.emptyList()
        )
        val pool = Arrays.asList(p1, p2, p3)

        val perm402 = AiProfileHealth.classifyHttpFailure(
            402, "{\"error\":{\"message\":\"out of credits\"}}", null, cd, t0
        )
        assertTrue("402 out of credits permanent", perm402.permanent)
        health.recordFailure("p1", perm402, t0)
        assertTrue("p1 hard-blocked after 24h", health.isHardBlocked("p1", t0 + 86_400_000L))

        // 4. Timed exhaustion excludes profile before expiry
        health.recordFailure("p2", exTimed, t0)
        assertTrue("p2 hard-blocked before 7h23m", health.isHardBlocked("p2", t0 + 26_000_000L))

        // 5. 401 auth error is permanent & excluded
        val d401Perm = AiProfileHealth.classifyHttpFailure(401, "Invalid API key", null, cd, t0)
        assertTrue("401 permanent", d401Perm.permanent)
        assertEq("401 category", AiProfileHealth.STATUS_AUTH_ERROR, d401Perm.category)

        // 6. Burst RPM 429 stays transient STATUS_RATE_LIMITED
        val rpm = AiProfileHealth.classifyHttpFailure(
            429, "{\"error\":{\"message\":\"RESOURCE_EXHAUSTED: too many requests per minute\"}}", null, cd, t0
        )
        assertEq("RPM 429 category", AiProfileHealth.STATUS_RATE_LIMITED, rpm.category)
        assertFalse("RPM 429 not permanent", rpm.permanent)
        assertFalse("RPM 429 not hard-blocked", health.isHardBlocked("p3", t0))

        // 7. clearTransientIfNotExhausted clears transient & auth probe recovery, preserves exhausted
        health.recordFailure("p3", rpm, t0)
        assertTrue("p3 initially in cooldown", health.isInCooldown("p3", t0 + 1_000L))
        health.clearTransientIfNotExhausted("p3")
        health.clearTransientIfNotExhausted("p1")
        assertFalse("p3 transient cleared", health.isInCooldown("p3", t0 + 1_000L))
        assertTrue("p1 exhausted preserved after /models 200", health.isHardBlocked("p1", t0 + 1_000L))

        // 8. AUTO_PROFILE_ID skips exhausted p1/p2 and resolves healthy p3
        val autoChain = AiProfileStore.buildCandidateChain(
            pool, "p1", AiProfileStore.AUTO_PROFILE_ID, null, true, health, t0 + 10_000L
        )
        assertEq("auto chain skips exhausted keys", 1, autoChain.size)
        assertEq("auto chain selects p3", "p3", autoChain[0].id)

        // 9. All profiles exhausted -> empty candidate chain
        health.recordFailure("p3", perm402, t0)
        val emptyChain = AiProfileStore.buildCandidateChain(pool, "p1", null, null, true, health, t0 + 10_000L)
        assertEq("all-exhausted chain empty", 0, emptyChain.size)

        // 10. Timed exhaustion recovers monotonically after reset window (7h23m)
        assertFalse("p2 unblocked after 7h23m", health.isHardBlocked("p2", t0 + 26_585_000L))
        val recoveredChain = AiProfileStore.buildCandidateChain(
            pool, "p1", AiProfileStore.AUTO_PROFILE_ID, null, true, health, t0 + 26_585_000L
        )
        assertEq("recovered chain contains only p2", 1, recoveredChain.size)
        assertEq("recovered chain selects p2", "p2", recoveredChain[0].id)
    }

    private fun testModelResolutionAndGatewayRouting() {
        val or1 = makeProfile(
            "or1", "OpenRouter", "openrouter", "k", "openai",
            true, 0,
            Arrays.asList("google/gemini-2.5-pro-preview", "anthropic/claude-sonnet-4"),
            Arrays.asList("anthropic/claude-sonnet-4")
        )
        val oai = makeProfile(
            "oai", "OpenAI", "openai", "k2", "openai",
            true, 1,
            Arrays.asList("gpt-4.1", "o4-mini"),
            Arrays.asList("o4-mini")
        )
        val g1 = makeProfile(
            "g1", "Gemini 1", "gemini", "k3", "genai",
            true, 0, Arrays.asList("gemini-2.5-pro"), Arrays.asList("gemini-2.5-pro")
        )
        val g2 = makeProfile(
            "g2", "Gemini 2", "gemini", "k4", "genai",
            true, 1, Arrays.asList("gemini-2.5-flash"), Arrays.asList("gemini-2.5-flash")
        )

        assertEq(
            "normalized match gemini -> openrouter",
            "google/gemini-2.5-pro-preview",
            AiProfileStore.resolveModelForProfile(or1, "gemini-2.5-pro", "gemini", true)
        )
        assertEq(
            "reasoning fallback -> o4-mini",
            "o4-mini",
            AiProfileStore.resolveModelForProfile(oai, "claude-sonnet-4", "anthropic", true)
        )
        assertEq(
            "same-provider passthrough -> gpt-4o-mini",
            "gpt-4o-mini",
            AiProfileStore.resolveModelForProfile(oai, "gpt-4o-mini", "openai", false)
        )
        assertEq(
            "cross-provider non-reasoning fallback -> gpt-4.1",
            "gpt-4.1",
            AiProfileStore.resolveModelForProfile(oai, "gemini-2.0-flash", "gemini", false)
        )

        assertTrue(
            "all genai -> native genai gateway",
            AiProfileStore.shouldUseNativeGenAiGateway(Arrays.asList(g1, g2), g1, true, false)
        )
        assertFalse(
            "mixed genai + openai -> openAi gateway",
            AiProfileStore.shouldUseNativeGenAiGateway(Arrays.asList(g1, oai), g1, true, false)
        )
        assertFalse(
            "multiProviderMode -> openAi gateway",
            AiProfileStore.shouldUseNativeGenAiGateway(Arrays.asList(g1, g2), g1, true, true)
        )

        assertEq(
            "strip key param",
            "/v1beta/models/gemini-2.5-pro:streamGenerateContent?alt=sse",
            AiProfileStore.stripGenAiKeyQueryParam(
                "/v1beta/models/gemini-2.5-pro:streamGenerateContent?key=AIza123&alt=sse"
            )
        )
        assertEq(
            "rewrite genai model",
            "/v1beta/models/gemini-2.5-flash:streamGenerateContent?alt=sse",
            AiProfileStore.rewriteGenAiModelInPath(
                "/v1beta/models/gemini-2.5-pro:streamGenerateContent?alt=sse",
                "gemini-2.5-flash"
            )
        )
    }

    private fun testEffortEncodingClampingAndTranslation() {
        // 1. Key encoding/decoding with and without ::effort=
        val plainKey = AiProfileStore.makeByokModelKey("p1", "gpt-6-luna")
        assertEq("plain BYOK key", "agy-byok::p1::gpt-6-luna", plainKey)
        assertEq("plain parseByokModelEffort empty", "", AiProfileStore.parseByokModelEffort(plainKey))
        val plainParsed = AiProfileStore.parseByokModelKey(plainKey)!!
        assertEq("plain parsed profile", "p1", plainParsed[0])
        assertEq("plain parsed model", "gpt-6-luna", plainParsed[1])

        val effKey = AiProfileStore.makeByokModelKey("auto", "deepseek-v4-1-flash-1017", "EXTRA_HIGH")
        assertEq("effort BYOK key", "agy-byok::auto::deepseek-v4-1-flash-1017::effort=xhigh", effKey)
        assertEq("parseByokModelEffort xhigh", "xhigh", AiProfileStore.parseByokModelEffort(effKey))
        val effParsed = AiProfileStore.parseByokModelKey(effKey)!!
        assertEq("effort parsed profile", "auto", effParsed[0])
        assertEq("effort parsed clean model", "deepseek-v4-1-flash-1017", effParsed[1])

        // 2. Canonicalization across Coarena & OpenRouter ordering
        val coarena = AiProfileStore.canonicalizeEfforts(Arrays.asList("max", "none", "high", "HIGH"))
        assertEq("coarena canonicalized size", 3, coarena.size)
        assertEq("coarena[0]", "none", coarena[0])
        assertEq("coarena[1]", "high", coarena[1])
        assertEq("coarena[2]", "max", coarena[2])

        val openrouter = AiProfileStore.canonicalizeEfforts(Arrays.asList("max", "high", "low"))
        assertEq("openrouter canonicalized order[0]", "low", openrouter[0])
        assertEq("openrouter canonicalized order[1]", "high", openrouter[1])
        assertEq("openrouter canonicalized order[2]", "max", openrouter[2])

        // 3. Default selection, formatting, and clamping
        assertEq("pickDefault coarena (none,high,max) -> high", "high", AiProfileStore.pickDefaultEffort(coarena, ""))
        assertEq("pickDefault api override -> max", "max", AiProfileStore.pickDefaultEffort(coarena, "max"))
        assertEq("formatEffortDisplayName none", "Off", AiProfileStore.formatEffortDisplayName("none"))
        assertEq("formatEffortDisplayName xhigh", "Extra High", AiProfileStore.formatEffortDisplayName("xhigh"))

        assertEq(
            "clamp medium to coarena (none,high,max) -> high",
            "high",
            AiProfileStore.clampEffortForSupported("medium", coarena)
        )
        assertEq("clamp exact match max", "max", AiProfileStore.clampEffortForSupported("max", coarena))
        assertEq(
            "clamp to empty explicit list -> empty",
            "",
            AiProfileStore.clampEffortForSupported("high", Collections.emptyList())
        )
        assertEq(
            "clamp when metadata unknown (null) -> passthrough",
            "high",
            AiProfileStore.clampEffortForSupported("high", null)
        )

        // 4. Upstream budget/level translation helpers
        assertEq("Anthropic budget high", 16384, GeminiWireTranslator.mapEffortToAnthropicBudget("high", 64000))
        assertEq("Anthropic budget clamped by maxTokens", 7168, GeminiWireTranslator.mapEffortToAnthropicBudget("max", 8192))
        assertEq("Anthropic budget none", 0, GeminiWireTranslator.mapEffortToAnthropicBudget("none", 64000))
        assertEq("Gemini level low", "LOW", GeminiWireTranslator.mapEffortToGeminiLevel("minimal"))
        assertEq("Gemini level medium", "MEDIUM", GeminiWireTranslator.mapEffortToGeminiLevel("medium"))
        assertEq("Gemini level high", "HIGH", GeminiWireTranslator.mapEffortToGeminiLevel("xhigh"))
    }

    private fun testExplicitLocalHfNeverFailsOverToCloud() {
        val health = AiProfileHealth()
        val now = 2_000_000L
        val localHf = makeProfile(
            "local-huggingface", "Local HF", "custom", "", "openai",
            true, 0, Collections.singletonList("qwen3-1.7b"), Collections.emptyList()
        )
        val cloudOpenAi = makeProfile(
            "cloud-openai", "OpenAI Cloud", "openai", "sk-live", "openai",
            true, 1, Collections.singletonList("gpt-4.1"), Collections.emptyList()
        )
        val all = Arrays.asList(localHf, cloudOpenAi)

        health.recordFailure(
            "local-huggingface",
            AiProfileHealth.classifyHttpFailure(503, "busy", null, 300_000L),
            now
        )

        val localChain = CloudCodeHybridProxy.selectByokCandidateChain(
            all, "cloud-openai", "local-huggingface", true, health, now + 1000L
        )
        assertEq("explicit local-huggingface chain size is 1", 1, localChain.size)
        assertEq("explicit local-huggingface never includes cloud profile", "local-huggingface", localChain[0].id)

        val disabledLocal = makeProfile(
            "local-huggingface", "Local HF", "custom", "", "openai",
            false, 0, Collections.singletonList("qwen3-1.7b"), Collections.emptyList()
        )
        val disabledChain = CloudCodeHybridProxy.selectByokCandidateChain(
            Arrays.asList(disabledLocal, cloudOpenAi),
            "cloud-openai",
            "local-huggingface",
            true,
            health,
            now + 1000L
        )
        assertEq("disabled local-huggingface returns empty chain instead of cloud hijack", 0, disabledChain.size)
    }

    @Test
    fun runSuite() {
        passed = 0
        testErrorClassification()
        testCandidateChainAndCooldown()
        testExhaustionParsingAndAutoPool()
        testModelResolutionAndGatewayRouting()
        testEffortEncodingClampingAndTranslation()
        testExplicitLocalHfNeverFailsOverToCloud()
        println("AiFailoverTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            AiFailoverTest().runSuite()
        }
    }
}
