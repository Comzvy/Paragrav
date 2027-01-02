package com.paragrav.oauth

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Test
import java.security.MessageDigest

class XaiAuthManagerTest {

    private fun xaiProfiles(cfg: JSONObject): List<JSONObject> {
        val out = ArrayList<JSONObject>()
        val arr = cfg.optJSONArray("profiles") ?: return out
        for (i in 0 until arr.length()) {
            val p = arr.optJSONObject(i) ?: continue
            if ("xai".equals(p.optString("providerId", ""), ignoreCase = true)) {
                out.add(p)
            }
        }
        return out
    }

    @Test
    fun preservesLegacyApiKeyProfileWhenAddingSecondAccount() {
        val cfg = JSONObject().put(
            "profiles",
            JSONArray().put(
                JSONObject()
                    .put("id", "prof_xai_legacy")
                    .put("name", "xAI Legacy")
                    .put("providerId", "xai")
                    .put("apiKey", "xai-legacy-key")
                    .put("baseUrl", XaiAuthManager.DEFAULT_API_BASE_URL)
                    .put("wireProtocol", "openai")
                    .put("enabled", true)
                    .put("priority", 0),
            ),
        )
        val updated = XaiAuthManager.upsertCredentialsInConfig(
            cfg,
            XaiAuthManager.Credentials(
                authMode = "oauth",
                apiKey = "xai-access-token-new",
                refreshToken = "xai-refresh-token-new",
                oauthClientId = "oauth_client_123",
                email = "alice@x.ai",
                userId = "u_alice",
            ),
        )
        val profiles = xaiProfiles(updated)
        require(profiles.size == 2) { "expected 2 xai profiles, got ${profiles.size}" }
        require(profiles[0].optString("id") == "prof_xai_legacy" && profiles[0].optString("apiKey") == "xai-legacy-key")
        require(profiles[1].optString("apiKey") == "xai-access-token-new")
        require(profiles[1].optString("xaiAuthMode") == "oauth")
        require(profiles[1].optString("xaiRefreshToken") == "xai-refresh-token-new")
        require(updated.optString("activeProvider") == "xai")
    }

    @Test
    fun matchesExistingProfileByUserIdThenEmailAndHandlesNulls() {
        val cfg = JSONObject().put(
            "profiles",
            JSONArray().put(
                JSONObject()
                    .put("id", "prof_xai_1")
                    .put("name", "xAI (old@x.ai)")
                    .put("providerId", "xai")
                    .put("apiKey", "xai-old-token")
                    .put("xaiUserId", "u_1")
                    .put("xaiEmail", "old@x.ai")
                    .put("wireProtocol", "openai")
                    .put("enabled", true),
            ),
        )
        val updated = XaiAuthManager.upsertCredentialsInConfig(
            cfg,
            XaiAuthManager.Credentials(
                authMode = "oauth",
                apiKey = "xai-rotated-token",
                refreshToken = "xai-rotated-refresh",
                oauthClientId = "oauth_client_1",
                email = "new@x.ai",
                userId = "u_1",
                userName = "null",
            ),
        )
        val profiles = xaiProfiles(updated)
        require(profiles.size == 1) { "expected in-place update, got ${profiles.size}" }
        require(profiles[0].optString("id") == "prof_xai_1")
        require(profiles[0].optString("apiKey") == "xai-rotated-token")
        require(profiles[0].optString("xaiEmail") == "new@x.ai")
    }

    @Test
    fun callbackPortValidationRejectsReservedRange() {
        require(XaiAuthManager.validateCallbackPort("").first == 0)
        require(XaiAuthManager.validateCallbackPort("0").first == 0)
        require(XaiAuthManager.validateCallbackPort("8080").first == 8080)
        for (bad in listOf("80", "45257", "45269", "45272", "45273", "45274", "70000", "abc")) {
            val (port, err) = XaiAuthManager.validateCallbackPort(bad)
            require(port == null && err != null) { "port=$bad should be rejected" }
        }
        val (okPort, okErr) = XaiAuthManager.validateCallbackPort("45275")
        require(okPort == 45275 && okErr == null)
    }

    @Test
    fun pkcePairUsesUnpaddedBase64UrlS256() {
        val (v, c) = XaiAuthManager.generatePkcePair()
        require(v.isNotEmpty() && !v.contains('+') && !v.contains('/') && !v.contains('='))
        val digest = MessageDigest.getInstance("SHA-256").digest(v.toByteArray(Charsets.UTF_8))
        val expected = java.util.Base64.getUrlEncoder().withoutPadding().encodeToString(digest)
        require(c == expected) { "challenge mismatch: $c != $expected" }
    }

    @Test
    fun statusJsonNeverLeaksSecrets() {
        val cfg = JSONObject()
            .put("enabled", true)
            .put("activeProvider", "xai")
            .put("activeProfileId", "prof_xai_sec")
            .put(
                "profiles",
                JSONArray().put(
                    JSONObject()
                        .put("id", "prof_xai_sec")
                        .put("name", "xAI (secret@x.ai)")
                        .put("providerId", "xai")
                        .put("apiKey", "xai-SUPER-SECRET-ACCESS-TOKEN")
                        .put("xaiAuthMode", "oauth")
                        .put("xaiRefreshToken", "xai-SUPER-SECRET-REFRESH-TOKEN")
                        .put("xaiOAuthClientId", "oauth_client_123")
                        .put("xaiOAuthClientSecret", "xai-SUPER-SECRET-CLIENT-SECRET")
                        .put("xaiManagementKey", "xai-SUPER-SECRET-MGMT-KEY")
                        .put("xaiTeamId", "team_abc")
                        .put("xaiEmail", "secret@x.ai")
                        .put("baseUrl", XaiAuthManager.DEFAULT_API_BASE_URL)
                        .put("wireProtocol", "openai")
                        .put("enabled", true),
                ),
            )
        val upserted = XaiAuthManager.upsertCredentialsInConfig(
            cfg,
            XaiAuthManager.Credentials(
                authMode = "oauth",
                apiKey = "xai-SUPER-SECRET-ACCESS-TOKEN",
                refreshToken = "xai-SUPER-SECRET-REFRESH-TOKEN",
                oauthClientId = "oauth_client_123",
                oauthClientSecret = "xai-SUPER-SECRET-CLIENT-SECRET",
                email = "secret@x.ai",
            ),
        )
        val status = XaiAuthManager.buildAccountsStatusJsonFromConfig(upserted)
        require(!status.contains("xai-SUPER-SECRET")) { "secret leaked in status JSON: $status" }
        require(status.contains("\"hasRefreshToken\":true")) { "expected hasRefreshToken true: $status" }
        require(status.contains("\"hasClientSecret\":true")) { "expected hasClientSecret true: $status" }
        require(status.contains("\"hasManagementKey\":true")) { "expected hasManagementKey true: $status" }
        require(status.contains("\"teamId\":\"team_abc\"")) { "expected teamId team_abc: $status" }
        val prof = xaiProfiles(upserted).first()
        require(prof.optString("apiKey") == "xai-SUPER-SECRET-ACCESS-TOKEN")
        require(prof.optString("xaiRefreshToken") == "xai-SUPER-SECRET-REFRESH-TOKEN")
        require(prof.optString("xaiOAuthClientSecret") == "xai-SUPER-SECRET-CLIENT-SECRET")
        require(prof.optString("xaiManagementKey") == "xai-SUPER-SECRET-MGMT-KEY")
    }

    @Test
    fun validateTeamIdRules() {
        for (good in listOf("team_123", "abc-123.xyz", "A_Z09")) {
            val (clean, err) = XaiAuthManager.validateTeamId("  $good  ")
            require(clean == good && err == null) { "expected valid teamId $good, got ($clean, $err)" }
        }
        for (bad in listOf("", "   ", "../etc", "a/b", "has space", "bad\$id", "a".repeat(129))) {
            val (clean, err) = XaiAuthManager.validateTeamId(bad)
            require(clean == null && err != null) { "expected invalid teamId $bad" }
        }
    }

    @Test
    fun saveBillingConfigPreservesKeyAndClearsBoth() {
        val upserted = XaiAuthManager.upsertCredentialsInConfig(
            JSONObject(),
            XaiAuthManager.Credentials(authMode = "api_key", apiKey = "xai-bill-key-1", email = "bill@x.ai"),
        )
        val accountId = xaiProfiles(upserted).first().optString("id")
        val (ok1, err1) = XaiAuthManager.applyBillingConfigInConfig(upserted, accountId, "mgmt-secret-1", "team_one")
        require(ok1 && err1 == null) { "save mgmt key failed: $err1" }
        val status1 = XaiAuthManager.buildAccountsStatusJsonFromConfig(upserted)
        require(status1.contains("team_one")) { "expected team_one in status: $status1" }
        require(status1.contains("\"hasManagementKey\":true")) { "expected hasManagementKey true: $status1" }
        require(!status1.contains("mgmt-secret-1")) { "management key leaked in status JSON" }

        val (ok2, err2) = XaiAuthManager.applyBillingConfigInConfig(upserted, accountId, "", "team_two")
        require(ok2 && err2 == null) { "save team with blank key failed: $err2" }
        val status2 = XaiAuthManager.buildAccountsStatusJsonFromConfig(upserted)
        require(status2.contains("team_two")) { "expected team_two in status: $status2" }
        require(status2.contains("\"hasManagementKey\":true")) { "key was not preserved on blank key: $status2" }

        val (ok3, err3) = XaiAuthManager.applyBillingConfigInConfig(upserted, accountId, "", "")
        require(ok3 && err3 == null) { "clear billing failed: $err3" }
        val status3 = XaiAuthManager.buildAccountsStatusJsonFromConfig(upserted)
        require(status3.contains("\"hasManagementKey\":false")) { "expected billing cleared: $status3" }
        require(!status3.contains("team_two")) { "expected teamId cleared: $status3" }
    }
}
