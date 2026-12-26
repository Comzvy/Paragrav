package com.paragrav.oauth

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Test

/**
 * Pure-JVM unit test suite for [CommandCodeAuthManager] multi-account persistence:
 * preserves existing/legacy accounts when adding new accounts, scopes matching by
 * userId before email, handles JSON null / literal "null" values safely, and
 * updates matching accounts in place on re-authentication.
 */
class CommandCodeAuthManagerTest {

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

    private fun commandCodeProfiles(cfg: JSONObject): List<JSONObject> {
        val out = ArrayList<JSONObject>()
        val arr = cfg.optJSONArray("profiles") ?: return out
        for (i in 0 until arr.length()) {
            val p = arr.optJSONObject(i) ?: continue
            if ("commandcode".equals(p.optString("providerId", ""), ignoreCase = true)) {
                out.add(p)
            }
        }
        return out
    }

    private fun legacyProfile(id: String, apiKey: String, name: String): JSONObject {
        return JSONObject()
            .put("id", id)
            .put("name", name)
            .put("providerId", "commandcode")
            .put("apiKey", apiKey)
            .put("baseUrl", CommandCodeAuthManager.DEFAULT_API_BASE_URL)
            .put("wireProtocol", "commandcode")
            .put("enabled", true)
            .put("priority", 0)
    }

    @Test
    fun preservesLegacyUntaggedProfileWhenAddingSecondAccount() {
        val cfg = JSONObject().put(
            "profiles",
            JSONArray().put(legacyProfile("prof_commandcode_legacy", "cc_legacy_key", "CommandCode Account")),
        )

        val updated = CommandCodeAuthManager.upsertCredentialsInConfig(
            cfg,
            CommandCodeAuthManager.Credentials(
                apiKey = "cc_key_new",
                userId = "u_new",
                userName = "newuser@example.com",
                keyName = "paragrav",
            ),
        )

        val profiles = commandCodeProfiles(updated)
        assertEq("account count", 2, profiles.size)
        assertEq("legacy id preserved", "prof_commandcode_legacy", profiles[0].optString("id"))
        assertEq("legacy apiKey preserved", "cc_legacy_key", profiles[0].optString("apiKey"))
        assertEq("new account apiKey", "cc_key_new", profiles[1].optString("apiKey"))
        assertEq("new account email", "newuser@example.com", profiles[1].optString("commandCodeEmail"))
        assertEq("new account active", profiles[1].optString("id"), updated.optString("activeProfileId"))
        assertEq("priority 0", 0, profiles[0].optInt("priority"))
        assertEq("priority 1", 1, profiles[1].optInt("priority"))
    }

    @Test
    fun preservesBothAccountsWithDistinctUserIdAndEmail() {
        val cfg = JSONObject()
        CommandCodeAuthManager.upsertCredentialsInConfig(
            cfg,
            CommandCodeAuthManager.Credentials(
                apiKey = "cc_key_a",
                userId = "u1",
                userName = "alice@example.com",
            ),
        )
        CommandCodeAuthManager.upsertCredentialsInConfig(
            cfg,
            CommandCodeAuthManager.Credentials(
                apiKey = "cc_key_b",
                userId = "u2",
                userName = "bob@example.com",
            ),
        )

        val profiles = commandCodeProfiles(cfg)
        assertEq("account count", 2, profiles.size)
        assertEq("first email preserved", "alice@example.com", profiles[0].optString("commandCodeEmail"))
        assertEq("second email", "bob@example.com", profiles[1].optString("commandCodeEmail"))
        assertEq("sequential priorities 0", 0, profiles[0].optInt("priority"))
        assertEq("sequential priorities 1", 1, profiles[1].optInt("priority"))
        assertEq("second active", profiles[1].optString("id"), cfg.optString("activeProfileId"))
    }

    @Test
    fun preservesBothAccountsWhenEmailMatchesButUserIdDiffers() {
        val cfg = JSONObject()
        CommandCodeAuthManager.upsertCredentialsInConfig(
            cfg,
            CommandCodeAuthManager.Credentials(
                apiKey = "cc_key_a",
                userId = "u1",
                userName = "shared@example.com",
            ),
        )
        CommandCodeAuthManager.upsertCredentialsInConfig(
            cfg,
            CommandCodeAuthManager.Credentials(
                apiKey = "cc_key_b",
                userId = "u2",
                userName = "shared@example.com",
            ),
        )

        val profiles = commandCodeProfiles(cfg)
        assertEq("account count preserved", 2, profiles.size)
        assertEq("account 1 userId", "u1", profiles[0].optString("commandCodeUserId"))
        assertEq("account 2 userId", "u2", profiles[1].optString("commandCodeUserId"))
        assertEq("account 1 apiKey preserved", "cc_key_a", profiles[0].optString("apiKey"))
        assertEq("account 2 apiKey", "cc_key_b", profiles[1].optString("apiKey"))
    }

    @Test
    fun preservesBothAccountsWithJsonNullAndLiteralNullMetadata() {
        val cfg = JSONObject().put(
            "profiles",
            JSONArray().put(
                JSONObject()
                    .put("id", "prof_commandcode_null")
                    .put("name", "CommandCode Account")
                    .put("providerId", "commandcode")
                    .put("apiKey", "cc_key_first")
                    .put("commandCodeUserId", JSONObject.NULL)
                    .put("commandCodeEmail", JSONObject.NULL)
                    .put("enabled", true)
                    .put("priority", 0),
            ),
        )

        CommandCodeAuthManager.upsertCredentialsInConfig(
            cfg,
            CommandCodeAuthManager.Credentials(
                apiKey = "cc_key_second",
                userId = "null",
                userName = "null",
            ),
        )

        val profiles = commandCodeProfiles(cfg)
        assertEq("account count preserved with nulls", 2, profiles.size)
        assertEq("first profile id preserved", "prof_commandcode_null", profiles[0].optString("id"))
        assertTrue("first profile null metadata preserved untouched", profiles[0].isNull("commandCodeEmail"))
        assertTrue("first profile null userId preserved untouched", profiles[0].isNull("commandCodeUserId"))
        val secondEmail = profiles[1].optString("commandCodeEmail")
        assertTrue("second identity hash uses cc- prefix", secondEmail.startsWith("cc-"))
        assertTrue("second profile userId omitted for literal null", profiles[1].isNull("commandCodeUserId"))
        assertEq("first apiKey preserved", "cc_key_first", profiles[0].optString("apiKey"))
        assertEq("second apiKey", "cc_key_second", profiles[1].optString("apiKey"))
    }

    @Test
    fun reauthSameUserIdWithRotatedKeyUpdatesInPlace() {
        val cfg = JSONObject()
        CommandCodeAuthManager.upsertCredentialsInConfig(
            cfg,
            CommandCodeAuthManager.Credentials(
                apiKey = "cc_key_a_old",
                userId = "u1",
                userName = "alice@example.com",
            ),
        )
        CommandCodeAuthManager.upsertCredentialsInConfig(
            cfg,
            CommandCodeAuthManager.Credentials(
                apiKey = "cc_key_b",
                userId = "u2",
                userName = "bob@example.com",
            ),
        )
        val originalIdA = commandCodeProfiles(cfg)[0].optString("id")

        CommandCodeAuthManager.upsertCredentialsInConfig(
            cfg,
            CommandCodeAuthManager.Credentials(
                apiKey = "cc_key_a_new",
                userId = "u1",
                userName = "alice@example.com",
            ),
        )

        val profiles = commandCodeProfiles(cfg)
        assertEq("no duplicate created", 2, profiles.size)
        assertEq("profile id unchanged", originalIdA, profiles[0].optString("id"))
        assertEq("rotated apiKey updated", "cc_key_a_new", profiles[0].optString("apiKey"))
        assertEq("other account untouched", "cc_key_b", profiles[1].optString("apiKey"))
        assertEq("re-authed account active", originalIdA, cfg.optString("activeProfileId"))
    }

    @Test
    fun reauthLegacyProfileByExactApiKeyUpdatesInPlaceAndBackfillsMetadata() {
        val cfg = JSONObject().put(
            "profiles",
            JSONArray().put(legacyProfile("prof_commandcode_legacy", "cc_same_key", "CommandCode Account")),
        )

        CommandCodeAuthManager.upsertCredentialsInConfig(
            cfg,
            CommandCodeAuthManager.Credentials(
                apiKey = "cc_same_key",
                userId = "u_legacy",
                userName = "legacy@example.com",
                keyName = "cli-key",
            ),
        )

        val profiles = commandCodeProfiles(cfg)
        assertEq("updated in place without duplicate", 1, profiles.size)
        assertEq("legacy id kept", "prof_commandcode_legacy", profiles[0].optString("id"))
        assertEq("userId backfilled", "u_legacy", profiles[0].optString("commandCodeUserId"))
        assertEq("email backfilled", "legacy@example.com", profiles[0].optString("commandCodeEmail"))
        assertEq("keyName backfilled", "cli-key", profiles[0].optString("commandCodeKeyName"))
        assertEq("active profile", "prof_commandcode_legacy", cfg.optString("activeProfileId"))
    }
}
