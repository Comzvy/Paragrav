package com.paragrav.oauth

import com.paragrav.ai.AiModelManager
import com.paragrav.ai.AiProfileStore
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Test

class ChatGptAuthManagerTest {

    @Test
    fun runSuite() {
        testCallbackPortValidation()
        testAuthorizeUrlParams()
        testModelsVisibilityFilter()
        testSaveAccountStoresDirectMetaAndSurvivesNormalization()
        testStatusJsonRedactsSecrets()
    }

    private fun testCallbackPortValidation() {
        val (p0, e0) = ChatGptAuthManager.validateCallbackPort("0")
        require(p0 == 0 && e0 == null) { "port 0 failed: $p0 $e0" }
        val (p1, e1) = ChatGptAuthManager.validateCallbackPort("49152")
        require(p1 == 49152 && e1 == null) { "port 49152 failed" }
        val (p2, e2) = ChatGptAuthManager.validateCallbackPort("45260")
        require(p2 == null && e2 != null) { "reserved port 45260 must be rejected" }
    }

    private fun testAuthorizeUrlParams() {
        val url = ChatGptAuthManager.buildAuthorizeUrl(
            clientId = "",
            extHostId = "urn:uuid:11111111-2222-4333-8444-555555555555",
            redirectUri = "http://127.0.0.1:49152/auth/callback",
            state = "abc",
            challenge = "chal",
        )
        require(url.contains("client_id=dynamic_agent_client")) { "missing dynamic_agent_client: $url" }
        require(url.contains("agent_name_hint=Paragrav")) { "missing agent_name_hint: $url" }
        require(url.contains("ext_agent_host_id=urn%3Auuid%3A")) { "missing ext_agent_host_id: $url" }
        require(url.contains("resource=https%3A%2F%2Fapi.openai.com%2Fv1")) { "missing resource: $url" }
        require(url.contains("chatgpt.tokens.use.direct")) { "missing direct plan scope: $url" }
        require(url.contains("code_challenge_method=S256")) { "missing S256: $url" }
        val nonDynamic = ChatGptAuthManager.buildAuthorizeUrl(
            clientId = "oaiapp_123",
            extHostId = "urn:uuid:1111",
            redirectUri = "http://127.0.0.1:49152/auth/callback",
            state = "abc",
            challenge = "chal",
        )
        require(nonDynamic.contains("client_id=oaiapp_123") && !nonDynamic.contains("agent_name_hint=")) {
            "non-dynamic client should reuse oaiapp_ without agent_name_hint"
        }
    }

    private fun testModelsVisibilityFilter() {
        val body = """{"data":[{"id":"gpt-5.2","visibility":"list"},{"id":"hidden-model","visibility":"hide"},{"id":"gpt-4.1"},{"id":"text-embedding-3-small"}]}"""
        val parsed = ChatGptAuthManager.parseModelsJson(body)
        val ids = HashSet<String>()
        for (i in 0 until parsed.length()) {
            ids.add(parsed.optJSONObject(i)!!.optString("modelId"))
        }
        require(ids.contains("gpt-5.2") && ids.contains("gpt-4.1")) { "visible models missing: $ids" }
        require(!ids.contains("hidden-model") && !ids.contains("text-embedding-3-small")) { "hidden/embedding models leaked: $ids" }
    }

    private fun testSaveAccountStoresDirectMetaAndSurvivesNormalization() {
        val cfg = JSONObject()
        val creds = ChatGptAuthManager.Credentials(
            authMode = "oauth",
            apiKey = "at-secret-123456",
            refreshToken = "rt-secret-abcdef",
            tokenExpiresAt = "2027-01-02T16:00:00Z",
            earliestRefreshAt = 1800000000L,
            oauthClientId = "oaiapp_demo",
            email = "alice@example.com",
            userId = "user_alice",
            userName = "Alice",
            planType = "plus",
            authenticatedAt = "2027-01-02T15:00:00Z",
        )
        val id = ChatGptAuthManager.saveAccountInConfig(cfg, creds, "My ChatGPT", JSONArray().put(JSONObject().put("modelId", "gpt-5.2")))
        require(id.isNotEmpty()) { "profile id missing" }
        val profiles = cfg.optJSONArray("profiles")!!
        val p = profiles.optJSONObject(0)!!
        require(p.optString("providerId") == "chatgpt") { "providerId mismatch" }
        require(p.optString("wireProtocol") == "openai_responses") { "wireProtocol mismatch" }
        require(p.optString("chatgptAuthMode") == "oauth") { "direct chatgptAuthMode missing" }
        require(p.optString("chatgptRefreshToken") == "rt-secret-abcdef") { "direct refresh token missing" }
        require(p.optString("chatgptEarliestRefreshAt") == "1800000000") { "direct earliestRefreshAt missing" }
        require(p.optString("chatgptOAuthClientId") == "oaiapp_demo") { "direct clientId missing" }

        val saved = cfg
        val normalized = AiProfileStore.migrateAndNormalizeConfig(JSONObject(), saved)
        val specs = AiProfileStore.extractSpecs(normalized).filter { "chatgpt".equals(it.providerId, ignoreCase = true) }
        require(specs.size == 1) { "expected 1 chatgpt profile after normalization" }
        val raw = specs[0].rawJson!!
        require(raw.optString("chatgptAuthMode") == "oauth") { "chatgptAuthMode lost in normalization" }
        require(raw.optString("chatgptRefreshToken") == "rt-secret-abcdef") { "chatgptRefreshToken lost in normalization" }
        require(raw.optString("chatgptEmail") == "alice@example.com") { "chatgptEmail lost in normalization" }
    }

    private fun testStatusJsonRedactsSecrets() {
        val cfg = JSONObject()
        ChatGptAuthManager.saveAccountInConfig(
            cfg,
            ChatGptAuthManager.Credentials(
                authMode = "oauth",
                apiKey = "SECRET_ACCESS_TOKEN",
                refreshToken = "SECRET_REFRESH_TOKEN",
                email = "bob@example.com",
            ),
            null,
            null,
        )
        val status = ChatGptAuthManager.buildAccountsStatusJsonFromConfig(cfg)
        require(!status.contains("SECRET_ACCESS_TOKEN") && !status.contains("SECRET_REFRESH_TOKEN")) {
            "status JSON leaked secret: $status"
        }
        require(status.contains("bob@example.com")) { "status JSON missing email" }
    }
}
