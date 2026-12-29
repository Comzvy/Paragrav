package com.paragrav.ai

import org.json.JSONObject
import org.junit.Test

/** Pure-JVM tests for BYOK usage/quota URL resolution and JSON normalization. */
class AiProfileUsageFetcherTest {
    private var passed = 0

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) throw AssertionError("$label: expected true")
        passed++
    }

    private fun assertEquals(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) throw AssertionError("$label: expected $expected but was $actual")
        passed++
    }

    @Test
    fun testSupportsProvider() {
        assertTrue("commandcode", AiProfileUsageFetcher.supportsProvider("CommandCode"))
        assertTrue("xai", AiProfileUsageFetcher.supportsProvider("xai"))
        assertTrue("openrouter", AiProfileUsageFetcher.supportsProvider(" openrouter "))
        assertTrue("deepseek", AiProfileUsageFetcher.supportsProvider("deepseek"))
        assertTrue("openai unsupported", !AiProfileUsageFetcher.supportsProvider("openai"))
        assertTrue("gemini unsupported", !AiProfileUsageFetcher.supportsProvider("gemini"))
        assertTrue("empty unsupported", !AiProfileUsageFetcher.supportsProvider(""))
        assertTrue("null unsupported", !AiProfileUsageFetcher.supportsProvider(null))
    }

    @Test
    fun testResolveOpenRouterQuotaUrls() {
        val def = AiProfileUsageFetcher.resolveOpenRouterQuotaUrls("")
        assertEquals("default key", "https://openrouter.ai/api/v1/key", def?.first)
        assertEquals("default credits", "https://openrouter.ai/api/v1/credits", def?.second)
        val v1 = AiProfileUsageFetcher.resolveOpenRouterQuotaUrls("https://openrouter.ai/api/v1/")
        assertEquals("v1 key", "https://openrouter.ai/api/v1/key", v1?.first)
        val api = AiProfileUsageFetcher.resolveOpenRouterQuotaUrls("https://openrouter.ai/api")
        assertEquals("api key", "https://openrouter.ai/api/v1/key", api?.first)
        val root = AiProfileUsageFetcher.resolveOpenRouterQuotaUrls("https://openrouter.ai")
        assertEquals("root key", "https://openrouter.ai/api/v1/key", root?.first)
        val chat = AiProfileUsageFetcher.resolveOpenRouterQuotaUrls("https://openrouter.ai/api/v1/chat/completions")
        assertEquals("chat key", "https://openrouter.ai/api/v1/key", chat?.first)
        assertEquals("chat credits", "https://openrouter.ai/api/v1/credits", chat?.second)
        assertTrue("http rejected", AiProfileUsageFetcher.resolveOpenRouterQuotaUrls("http://openrouter.ai/api/v1") == null)
    }

    @Test
    fun testResolveDeepSeekBalanceUrl() {
        assertEquals(
            "default",
            "https://api.deepseek.com/user/balance",
            AiProfileUsageFetcher.resolveDeepSeekBalanceUrl(""),
        )
        assertEquals(
            "v1 stripped",
            "https://api.deepseek.com/user/balance",
            AiProfileUsageFetcher.resolveDeepSeekBalanceUrl("https://api.deepseek.com/v1"),
        )
        assertEquals(
            "chat stripped",
            "https://api.deepseek.com/user/balance",
            AiProfileUsageFetcher.resolveDeepSeekBalanceUrl("https://api.deepseek.com/v1/chat/completions"),
        )
        assertTrue("http rejected", AiProfileUsageFetcher.resolveDeepSeekBalanceUrl("http://api.deepseek.com/v1") == null)
    }

    @Test
    fun testParseOpenRouterKeyJsonLimitedAndUnlimited() {
        val limited = AiProfileUsageFetcher.parseOpenRouterKeyJson(
            JSONObject(
                """{"data":{"label":"Work","is_free_tier":false,"usage":1.25,"usage_daily":0.1,"usage_weekly":0.4,"usage_monthly":1.25,"limit":2,"limit_remaining":0.75,"limit_reset":"2026-01-01T00:00:00Z"}}""",
            ),
            42L,
        )
        assertTrue("limited ok", limited.optBoolean("ok"))
        assertEquals("label", "Work", limited.optString("label"))
        assertTrue("has limit", limited.optBoolean("hasLimit"))
        assertEquals("percent", 38, limited.optInt("remainingPercent"))
        assertEquals("reset", "2026-01-01T00:00:00Z", limited.optString("limitReset"))
        assertEquals("usage", 1.25, limited.optDouble("usage"))

        val unlimited = AiProfileUsageFetcher.parseOpenRouterKeyJson(
            JSONObject("""{"data":{"label":"App","usage":0.5,"limit":null,"is_free_tier":true}}"""),
            7L,
        )
        assertTrue("unlimited ok", unlimited.optBoolean("ok"))
        assertTrue("no limit", !unlimited.optBoolean("hasLimit"))
        assertEquals("unlimited percent", -1, unlimited.optInt("remainingPercent"))
        assertTrue("free tier", unlimited.optBoolean("isFreeTier"))
    }

    @Test
    fun testMergeOpenRouterCreditsAndDeepSeekParse() {
        val quota = AiProfileUsageFetcher.parseOpenRouterKeyJson(
            JSONObject("""{"data":{"usage":1,"limit":null}}"""),
            1L,
        )
        AiProfileUsageFetcher.mergeOpenRouterCreditsJson(
            quota,
            JSONObject("""{"data":{"total_credits":20,"total_usage":4.5}}"""),
        )
        assertTrue("has credits", quota.optBoolean("hasCredits"))
        assertEquals("credits remaining", 15.5, quota.optDouble("creditsRemaining"))

        val ds = AiProfileUsageFetcher.parseDeepSeekBalanceJson(
            JSONObject(
                """{"is_available":false,"balance_infos":[{"currency":"CNY","total_balance":"110.00","granted_balance":"10.00","topped_up_balance":"100.00"},{"currency":"USD","total_balance":"1.50","granted_balance":"0.00","topped_up_balance":"1.50"}]}""",
            ),
            9L,
        )
        assertTrue("deepseek ok", ds.optBoolean("ok"))
        assertTrue("unavailable", !ds.optBoolean("isAvailable"))
        val rows = ds.optJSONArray("balances")
        assertEquals("row count", 2, rows?.length())
        assertEquals("currency", "CNY", rows?.optJSONObject(0)?.optString("currency"))
        assertEquals("total", "110.00", rows?.optJSONObject(0)?.optString("totalBalance"))
    }

    @Test
    fun testRedact() {
        assertEquals("redacts secret", "key=[redacted]", AiProfileUsageFetcher.redact("key=sk-secret", "sk-secret"))
        assertEquals("blank secret unchanged", "plain", AiProfileUsageFetcher.redact("plain", ""))
    }
}
