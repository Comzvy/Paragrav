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

    @Test
    fun parsesResetTimestampsInEpochIsoAndOffsets() {
        val nowMs = 1_700_000_000_000L
        assertEq("epoch seconds", 1_800_000_000_000L, CommandCodeAuthManager.parseResetTimestampMs(1_800_000_000.0, nowMs))
        assertEq("epoch millis", 1_800_000_000_123L, CommandCodeAuthManager.parseResetTimestampMs(1_800_000_000_123.0, nowMs))
        val expectedUtc = 1_800_057_600_000L
        val isoZ = "2027-01-16T00:00:00Z"
        val isoFractional = "2027-01-16T00:00:00.000Z"
        val isoPlus7 = "2027-01-16T07:00:00+07:00"
        val isoMinus5 = "2027-01-15T19:00:00-05:00"
        val isoFractionalPlus7 = "2027-01-16T07:00:00.123+07:00"
        val isoFractionalMinus5 = "2027-01-15T19:00:00.500-05:00"
        assertEq("iso Z", expectedUtc, CommandCodeAuthManager.parseResetTimestampMs(isoZ, nowMs))
        assertEq("iso fractional", expectedUtc, CommandCodeAuthManager.parseResetTimestampMs(isoFractional, nowMs))
        assertEq("iso +07:00", expectedUtc, CommandCodeAuthManager.parseResetTimestampMs(isoPlus7, nowMs))
        assertEq("iso -05:00", expectedUtc, CommandCodeAuthManager.parseResetTimestampMs(isoMinus5, nowMs))
        assertEq("iso fractional +07:00", expectedUtc, CommandCodeAuthManager.parseResetTimestampMs(isoFractionalPlus7, nowMs))
        assertEq("iso fractional -05:00", expectedUtc, CommandCodeAuthManager.parseResetTimestampMs(isoFractionalMinus5, nowMs))
    }

    @Test
    fun parsesWindowLimitsAndComputesUsedPercent() {
        val nowMs = 1_700_000_000_000L
        val w = CommandCodeAuthManager.parseWindowLimit(
            JSONObject().put("used", 2.1666).put("cap", 14.0).put("exceeded", false).put("resetAt", 1_800_003_600L),
            nowMs,
        )
        assertTrue("window parsed", w != null)
        assertEq("usedPercent", 15, w!!.usedPercent)
        assertEq("remainingPercent", 85, w.remainingPercent)
        assertEq("resetAtMs", 1_800_003_600_000L, w.resetAtMs)
        assertEq("resetRemainingMs", 1_800_003_600_000L - nowMs, w.resetRemainingMs)

        val exceeded = CommandCodeAuthManager.parseWindowLimit(
            JSONObject().put("used", 15.0).put("cap", 14.0).put("exceeded", true),
            nowMs,
        )
        assertTrue("exceeded parsed", exceeded != null)
        assertEq("exceeded usedPercent", 100, exceeded!!.usedPercent)
        assertEq("exceeded remainingPercent", 0, exceeded.remainingPercent)

        val zeroCap = CommandCodeAuthManager.parseWindowLimit(
            JSONObject().put("used", 5.0).put("cap", 0.0).put("exceeded", false),
            nowMs,
        )
        assertTrue("zero cap parsed", zeroCap != null)
        assertEq("zero cap usedPercent", -1, zeroCap!!.usedPercent)
        assertEq("zero cap remainingPercent", -1, zeroCap.remainingPercent)
    }

    @Test
    fun resolvesMonthlyWindowLimitCases() {
        val nowMs = 1_700_000_000_000L
        val periodEnd = "2027-01-16T00:00:00.000Z"
        val periodEndMs = 1_800_057_600_000L

        val derived = CommandCodeAuthManager.resolveMonthlyWindowLimit(
            explicit = null,
            hasMonthlyCredits = true,
            monthlyCredits = 26.605,
            hasTotalMonthlyCredits = true,
            totalMonthlyCredits = 43.384,
            hasRollingWindow = true,
            periodEnd = periodEnd,
            nowMs = nowMs,
        )
        assertTrue("derived monthly", derived != null)
        assertEq("derived usedPercent", 62, derived!!.usedPercent)
        assertEq("derived remainingPercent", 38, derived.remainingPercent)
        assertTrue("derived cap", kotlin.math.abs(derived.cap - (43.384 + 26.605)) < 1e-3)
        assertEq("derived resetAtMs", periodEndMs, derived.resetAtMs)

        val exhausted = CommandCodeAuthManager.resolveMonthlyWindowLimit(
            explicit = null,
            hasMonthlyCredits = true,
            monthlyCredits = 0.0,
            hasTotalMonthlyCredits = true,
            totalMonthlyCredits = 70.0,
            hasRollingWindow = true,
            periodEnd = periodEnd,
            nowMs = nowMs,
        )
        assertTrue("exhausted monthly", exhausted != null)
        assertTrue("exhausted flag", exhausted!!.exceeded)
        assertEq("exhausted usedPercent", 100, exhausted.usedPercent)
        assertEq("exhausted remainingPercent", 0, exhausted.remainingPercent)

        val explicit = CommandCodeAuthManager.WindowLimit(
            used = 30.0,
            cap = 100.0,
            remainingPercent = 70,
            exceeded = false,
            resetAtMs = 0L,
            resetRemainingMs = 0L,
            usedPercent = 30,
        )
        val overridden = CommandCodeAuthManager.resolveMonthlyWindowLimit(
            explicit = explicit,
            hasMonthlyCredits = true,
            monthlyCredits = 80.0,
            hasTotalMonthlyCredits = true,
            totalMonthlyCredits = 20.0,
            hasRollingWindow = true,
            periodEnd = periodEnd,
            nowMs = nowMs,
        )
        assertTrue("explicit monthly", overridden != null)
        assertEq("explicit usedPercent", 30, overridden!!.usedPercent)
        assertEq("explicit resetAtMs backfilled", periodEndMs, overridden.resetAtMs)
        assertEq("explicit resetRemainingMs backfilled", periodEndMs - nowMs, overridden.resetRemainingMs)

        val missingSummary = CommandCodeAuthManager.resolveMonthlyWindowLimit(
            explicit = null,
            hasMonthlyCredits = true,
            monthlyCredits = 80.0,
            hasTotalMonthlyCredits = false,
            totalMonthlyCredits = 0.0,
            hasRollingWindow = true,
            periodEnd = periodEnd,
            nowMs = nowMs,
        )
        assertTrue("missing summary returns null", missingSummary == null)

        val payg = CommandCodeAuthManager.resolveMonthlyWindowLimit(
            explicit = null,
            hasMonthlyCredits = true,
            monthlyCredits = 0.0,
            hasTotalMonthlyCredits = true,
            totalMonthlyCredits = 12.5,
            hasRollingWindow = false,
            periodEnd = periodEnd,
            nowMs = nowMs,
        )
        assertTrue("pay-as-you-go returns null", payg == null)
    }
}
