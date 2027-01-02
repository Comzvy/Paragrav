package com.paragrav.oauth

import com.paragrav.ai.AiModelManager
import com.paragrav.ai.AiProfileStore
import org.json.JSONObject
import org.junit.Test

class ClaudeAuthManagerTest {

    @Test
    fun runSuite() {
        testSaveAccountDirectMetaAndNormalization()
        testStatusJsonRedactsApiKeyAndIncludesPolicyNotice()
    }

    private fun testSaveAccountDirectMetaAndNormalization() {
        val cfg = JSONObject()
        val id = ClaudeAuthManager.saveAccountInConfig(
            cfg,
            ClaudeAuthManager.Credentials(
                apiKey = "sk-ant-api03-secret-key",
                email = "dev@example.com",
                keyName = "Work",
                orgId = "org_123",
                authenticatedAt = "2027-01-02T15:00:00Z",
            ),
            "Claude Work",
            null,
        )
        require(id.isNotEmpty()) { "Claude profile id missing" }
        val p = cfg.optJSONArray("profiles")!!.optJSONObject(0)!!
        require(p.optString("providerId") == "anthropic") { "expected anthropic providerId" }
        require(p.optString("wireProtocol") == "anthropic") { "expected anthropic wireProtocol" }
        require(p.optString("anthropicKeyName") == "Work") { "direct anthropicKeyName missing" }
        require(p.optString("anthropicEmail") == "dev@example.com") { "direct anthropicEmail missing" }
        require(p.optString("anthropicOrgId") == "org_123") { "direct anthropicOrgId missing" }

        val normalized = AiProfileStore.migrateAndNormalizeConfig(JSONObject(), cfg)
        val specs = AiProfileStore.extractSpecs(normalized).filter { "anthropic".equals(it.providerId, ignoreCase = true) }
        require(specs.size == 1) { "expected 1 anthropic profile after normalization" }
        require(specs[0].rawJson?.optString("anthropicKeyName") == "Work") { "anthropicKeyName lost in normalization" }
        require(specs[0].rawJson?.optString("anthropicOrgId") == "org_123") { "anthropicOrgId lost in normalization" }
    }

    private fun testStatusJsonRedactsApiKeyAndIncludesPolicyNotice() {
        val cfg = JSONObject()
        ClaudeAuthManager.saveAccountInConfig(
            cfg,
            ClaudeAuthManager.Credentials(apiKey = "sk-ant-SECRET_VALUE", keyName = "Personal"),
            null,
            null,
        )
        val status = ClaudeAuthManager.buildAccountsStatusJsonFromConfig(cfg)
        require(!status.contains("sk-ant-SECRET_VALUE")) { "Claude status JSON leaked API key" }
        require(status.contains("policyNotice")) { "Claude status JSON missing policyNotice" }
        require(status.contains("Personal")) { "Claude status JSON missing keyName" }
    }
}
