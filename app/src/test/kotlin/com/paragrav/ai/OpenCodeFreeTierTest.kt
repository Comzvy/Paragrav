package com.paragrav.ai

import org.junit.Test

/**
 * Pure-JVM tests for OpenCode free-tier support helpers.
 */
class OpenCodeFreeTierTest {
    private var passed = 0

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) throw AssertionError("$label: expected true")
        passed++
    }

    private fun assertFalse(label: String, cond: Boolean) {
        if (cond) throw AssertionError("$label: expected false")
        passed++
    }

    @Test
    fun testOpenCodeKeylessProviderAllowed() {
        assertTrue("opencode keyless allowed", AiProfileStore.isKeylessAllowed("opencode"))
        assertTrue("custom keyless allowed", AiProfileStore.isKeylessAllowed("custom"))
        assertFalse("openai not keyless", AiProfileStore.isKeylessAllowed("openai"))
    }

    @Test
    fun testOpenCodeHostDetection() {
        assertTrue(
            "opencode inference host",
            AiModelManager.isOpenCodeHostUrl("https://opencode.ai/inference/openai/v1/chat/completions")
        )
        assertTrue(
            "api subdomain",
            AiModelManager.isOpenCodeHostUrl("https://api.opencode.ai/v1")
        )
        assertFalse(
            "lookalike host rejected",
            AiModelManager.isOpenCodeHostUrl("https://opencode.ai.evil.com/v1")
        )
        assertFalse(
            "not opencode host",
            AiModelManager.isOpenCodeHostUrl("https://api.openai.com/v1")
        )
        assertFalse("empty", AiModelManager.isOpenCodeHostUrl(""))
    }

    @Test
    fun testOpenCodeConstants() {
        assertTrue("CLI UA", AiModelManager.OPENCODE_CLI_USER_AGENT.startsWith("opencode/"))
        assertTrue("public key", AiModelManager.OPENCODE_FREE_API_KEY == "public")
        assertTrue("client name", AiModelManager.OPENCODE_CLIENT_NAME == "opencode")
    }
}
