package com.paragrav.oauth

import org.junit.Test
import java.io.File
import java.nio.charset.StandardCharsets
import java.nio.file.Files

/**
 * Pure-JVM unit test suite for [GoogleAccountPool]: token validation,
 * email extraction, upsert/deduplication, resetTimestamp parsing, cooldown
 * recovery, anti-loop candidate selection, prompt=select_account rewriting,
 * and core log quota-exhaustion detection.
 */
class GoogleAccountPoolTest {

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

    private fun makeToken(email: String, access: String, refresh: String): String {
        return "{\"token\":{\"access_token\":\"$access\",\"token_type\":\"Bearer\"," +
            "\"refresh_token\":\"$refresh\",\"expiry\":\"2026-12-01T10:00:00Z\",\"expires_in\":3599}," +
            "\"auth_method\":\"oauth\",\"id_token_email\":\"$email\",\"writer_id\":\"ls\"}"
    }

    private fun testTokenValidationAndEmailExtraction() {
        assertFalse("null token", GoogleAccountPool.isValidTokenJson(null))
        assertFalse("empty token", GoogleAccountPool.isValidTokenJson("  "))
        assertFalse("placeholder null token", GoogleAccountPool.isValidTokenJson("""{"token":null}"""))
        assertFalse("empty access+refresh", GoogleAccountPool.isValidTokenJson("""{"token":{"access_token":""}}"""))

        val valid = makeToken("UserOne@Gmail.com", "ya29.abc", "1//ref")
        assertTrue("valid token", GoogleAccountPool.isValidTokenJson(valid))
        assertEq("email extracted", "UserOne@Gmail.com", GoogleAccountPool.extractEmailFromTokenJson(valid))
        assertEq(
            "deterministic id case-insensitive",
            GoogleAccountPool.makeAccountId("userone@gmail.com"),
            GoogleAccountPool.makeAccountId("UserOne@Gmail.com"),
        )
    }

    private fun testUpsertDeduplicationAndPriority() {
        val state = GoogleAccountPool.PoolState()
        val t0 = 1_700_000_000_000L

        val a1 = GoogleAccountPool.upsertToken(state, makeToken("alice@gmail.com", "a1", "r1"), "", t0, true)!!
        val a2 = GoogleAccountPool.upsertToken(state, makeToken("bob@gmail.com", "b1", "r2"), "", t0 + 1000L, true)!!
        assertEq("two accounts added", 2, state.accounts.size)
        assertEq("active is bob", a2.id, state.activeAccountId)

        // Re-upsert Alice with different casing should deduplicate and preserve priority 0
        a1.planName = "Pro"
        val a1Updated = GoogleAccountPool.upsertToken(
            state,
            makeToken("ALICE@gmail.com", "a2", "r1-new"),
            "",
            t0 + 2000L,
            true,
        )!!
        assertEq("deduplicated size stays 2", 2, state.accounts.size)
        assertEq("same id", a1.id, a1Updated.id)
        assertEq("priority preserved", 0, a1Updated.priority)
        assertEq("metadata preserved", "Pro", a1Updated.planName)
        assertEq("active switched back to alice", a1.id, state.activeAccountId)
    }

    private fun testCooldownAndCandidateSelection() {
        val state = GoogleAccountPool.PoolState()
        val now = 1_796_097_600_000L // 2026-12-01T04:00:00Z approx

        val a1 = GoogleAccountPool.upsertToken(state, makeToken("a1@gmail.com", "t1", "r1"), "", now, true)!!
        val a2 = GoogleAccountPool.upsertToken(state, makeToken("a2@gmail.com", "t2", "r2"), "", now, false)!!
        val a3 = GoogleAccountPool.upsertToken(state, makeToken("a3@gmail.com", "t3", "r3"), "", now, false)!!

        // Disable a2; candidate should skip a1 (excluded) and a2 (disabled) -> pick a3
        a2.enabled = false
        val next = GoogleAccountPool.selectNextHealthyAccount(state, a1.id, now)!!
        assertEq("skips disabled a2 -> a3", a3.id, next.id)

        // Re-enable a2, mark a1 exhausted with ISO resetTimestamp 1 hour in future
        a2.enabled = true
        val futureMs = now + 3_600_000L
        val parsed = GoogleAccountPool.parseResetTimestampMs("2030-01-01T00:00:00Z", now)
        assertTrue("future ISO timestamp parsed", parsed > now)
        val parsedFrac = GoogleAccountPool.parseResetTimestampMs("2030-01-01T00:00:00.123456Z", now)
        assertEq("fractional ISO timestamp parsed", parsed + 123L, parsedFrac)
        val parsedOffset = GoogleAccountPool.parseResetTimestampMs("2030-01-01T02:00:00+02:00", now)
        assertEq("offset ISO timestamp parsed", parsed, parsedOffset)

        val cdFallback = GoogleAccountPool.computeCooldownUntilMs("", 1800, now)
        assertEq("fallback 1800s cooldown", now + 1_800_000L, cdFallback)

        a1.status = GoogleAccountPool.STATUS_EXHAUSTED
        a1.cooldownUntilMs = futureMs
        a2.status = GoogleAccountPool.STATUS_EXHAUSTED
        a2.cooldownUntilMs = now + 600_000L
        a3.status = GoogleAccountPool.STATUS_EXHAUSTED
        a3.cooldownUntilMs = now + 1_200_000L

        // Anti-loop: all accounts exhausted -> selectNextHealthyAccount returns null
        assertEq("all exhausted -> null", null, GoogleAccountPool.selectNextHealthyAccount(state, a1.id, now))
        val earliest = GoogleAccountPool.findEarliestCooldownAccount(state, now)!!
        assertEq("earliest cooldown is a2", a2.id, earliest.id)

        // Advance time past a2's cooldown -> a2 auto-recovers
        assertFalse("a2 cooldown expired", GoogleAccountPool.isInCooldown(a2, now + 600_001L))
        assertEq("a2 status recovered", GoogleAccountPool.STATUS_HEALTHY, a2.status)
        val recovered = GoogleAccountPool.selectNextHealthyAccount(state, a1.id, now + 600_001L)!!
        assertEq("recovered candidate is a2", a2.id, recovered.id)
    }

    private fun testOAuthPromptAndLogDetection() {
        val gUrl = "https://accounts.google.com/o/oauth2/v2/auth?client_id=123&prompt=consent"
        val rewritten = GoogleAccountPool.ensureSelectAccountPrompt(gUrl)
        assertTrue("select_account added", rewritten.contains("prompt=select_account%20consent"))

        val gUrlNoPrompt = "https://accounts.google.com/o/oauth2/v2/auth?client_id=123&scope=email"
        assertEq(
            "appends prompt=select_account",
            "$gUrlNoPrompt&prompt=select_account",
            GoogleAccountPool.ensureSelectAccountPrompt(gUrlNoPrompt),
        )

        val already = "https://accounts.google.com/o/oauth2/v2/auth?prompt=select_account&client_id=123"
        assertEq("already has select_account", already, GoogleAccountPool.ensureSelectAccountPrompt(already))

        val otherUrl = "https://paragrav.app/auth?foo=bar"
        assertEq("non-Google URL untouched", otherUrl, GoogleAccountPool.ensureSelectAccountPrompt(otherUrl))

        val matcher = AuthUrlMatcher()
        assertTrue("paragrav://oauth-success callback accepted", matcher.isCallbackUrl("paragrav://oauth-success?code=1"))
        assertTrue("antigravity://oauth-success callback accepted", matcher.isCallbackUrl("antigravity://oauth-success?code=1"))
        assertTrue("paragrav.app/auth initiation accepted", matcher.isAuthUrl("https://paragrav.app/auth"))
        assertTrue("upstream antigravity.google/auth initiation accepted", matcher.isAuthUrl("https://antigravity.google/auth"))

        assertTrue(
            "detects QUOTA_EXHAUSTED",
            GoogleAccountPool.isCoreLogQuotaExhaustedLine("rpc error: reason=QUOTA_EXHAUSTED reset=2026-12-01T12:00:00Z"),
        )
        assertEq(
            "extracts ISO timestamp from log",
            "2026-12-01T12:00:00Z",
            GoogleAccountPool.extractResetTimestampFromLogLine("rpc error: reason=QUOTA_EXHAUSTED reset=2026-12-01T12:00:00Z"),
        )
        assertTrue(
            "detects RESOURCE_EXHAUSTED + quota",
            GoogleAccountPool.isCoreLogQuotaExhaustedLine("code=RESOURCE_EXHAUSTED: quota exceeded for model"),
        )
        assertFalse(
            "ignores monitor log line",
            GoogleAccountPool.isCoreLogQuotaExhaustedLine("Monitor sir_flash_lite FINISHED: triggered=false QUOTA_EXHAUSTED"),
        )
        assertFalse(
            "ignores benign log line",
            GoogleAccountPool.isCoreLogQuotaExhaustedLine("Auth succeeded, refreshing features"),
        )
    }

    private fun testClaudeGuardAndPerModelSelection() {
        val state = GoogleAccountPool.PoolState()
        val now = 1_796_097_600_000L

        val a1 = GoogleAccountPool.upsertToken(state, makeToken("a1@gmail.com", "t1", "r1"), "", now, true)!!
        val a2 = GoogleAccountPool.upsertToken(state, makeToken("a2@gmail.com", "t2", "r2"), "", now, false)!!
        val a3 = GoogleAccountPool.upsertToken(state, makeToken("a3@gmail.com", "t3", "r3"), "", now, false)!!

        // a1 has Gemini exhausted (0%) but Claude Sonnet still at 60% -> hasRemainingClaudeQuota = true
        a1.quotaModels.add(GoogleAccountPool.ModelQuota("Gemini 2.5 Pro", "gemini", 0, now + 3_600_000L, false))
        a1.quotaModels.add(GoogleAccountPool.ModelQuota("Claude Sonnet 4", "claude", 60, 0L, false))
        assertTrue("Claude still has quota", GoogleAccountPool.hasRemainingClaudeQuota(a1, now))
        assertEq("maxClaudeRemainingPercent", 60, GoogleAccountPool.maxClaudeRemainingPercent(a1, now))

        // Exhaust Claude Sonnet on a1 -> now hasRemainingClaudeQuota = false
        GoogleAccountPool.markModelExhausted(a1, "Claude Sonnet 4", now + 1_800_000L)
        assertFalse("Claude now exhausted", GoogleAccountPool.hasRemainingClaudeQuota(a1, now))
        assertEq("Gemini still 0%", 0, a1.quotaModels[0].remainingPercent)
        // Once resetTime passes, Claude is available again
        assertTrue("Claude recovered after resetTime", GoogleAccountPool.hasRemainingClaudeQuota(a1, now + 1_800_001L))

        // a2 (priority 1) has Claude Sonnet 4 at 0%, Gemini at 80%
        a2.quotaModels.add(GoogleAccountPool.ModelQuota("Claude Sonnet 4", "claude", 0, now + 3_600_000L, false))
        a2.quotaModels.add(GoogleAccountPool.ModelQuota("Gemini 2.5 Pro", "gemini", 80, 0L, false))
        // a3 (priority 2) has Claude Sonnet 4 at 75%
        a3.quotaModels.add(GoogleAccountPool.ModelQuota("Claude Sonnet 4", "claude", 75, 0L, false))

        // Requesting Claude Sonnet 4 must prefer a3 (same model available) over a2 (higher priority but 0% on Claude Sonnet 4)
        val bestSame = GoogleAccountPool.selectBestAccountForModel(state, a1.id, "Claude Sonnet 4", now)!!
        assertEq("prefers a3 with same model", a3.id, bestSame.id)

        // Requesting an unavailable model (Claude Opus 4) falls back to any available account by priority (a2)
        val bestAny = GoogleAccountPool.selectBestAccountForModel(state, a1.id, "Claude Opus 4", now)!!
        assertEq("falls back to a2 with any available model", a2.id, bestAny.id)

        // stripThinkingEffort collapses effort suffixes and Orchestrator variants
        assertEq("strip Gemini effort", "Gemini 4 Neon", GoogleAccountPool.stripThinkingEffort("Gemini 4 Neon (High)"))
        assertEq("strip Claude effort", "Claude Opus 5.5", GoogleAccountPool.stripThinkingEffort("Claude Opus 5.5 (Low)"))
        assertEq("strip Orchestrator", "Orchestrator", GoogleAccountPool.stripThinkingEffort("Orchestrator (Argon)"))

        // Shared Claude / Third-party exhaustion zeroes ALL Claude models together
        val a4 = GoogleAccountPool.upsertToken(state, makeToken("a4@gmail.com", "t4", "r4"), "", now, false)!!
        a4.quotaModels.add(GoogleAccountPool.ModelQuota("Claude Opus 5.5 (Low)", "claude", 100, 0L, false))
        a4.quotaModels.add(GoogleAccountPool.ModelQuota("Claude Opus 5.5 (High)", "claude", 100, 0L, false))
        a4.quotaModels.add(GoogleAccountPool.ModelQuota("Claude Sonnet 5.5 (High)", "claude", 100, 0L, false))
        a4.quotaModels.add(GoogleAccountPool.ModelQuota("Gemini 4 Neon (High)", "gemini", 0, now + 51L * 3_600_000L, false))
        GoogleAccountPool.markModelExhausted(
            a4,
            "",
            "Error Third-party quota reached. Please switch",
            now + 3L * 3_600_000L,
        )
        assertFalse("Third-party error zeroes all Claude models", GoogleAccountPool.hasRemainingClaudeQuota(a4, now))
        assertEq("Claude Sonnet also zeroed", 0, a4.quotaModels[2].remainingPercent)

        // Nearest model reset picks 3h over 51h, and preserves 51h (>24h) when it is the only reset
        val nearest3h = GoogleAccountPool.computeNearestModelResetMs(a4, "", 1800, now)
        assertEq("nearest reset is 3h + 10s", now + 3L * 3_600_000L + 10_000L, nearest3h)
        a4.quotaModels[0].resetTimeMs = 0L
        a4.quotaModels[1].resetTimeMs = 0L
        a4.quotaModels[2].resetTimeMs = 0L
        val nearest51h = GoogleAccountPool.computeNearestModelResetMs(a4, "", 1800, now)
        assertEq("51h preserved without 24h cap", now + 51L * 3_600_000L + 10_000L, nearest51h)
        assertEq("51h formats as 2d 3h", "2d 3h", GoogleAccountPool.formatCooldownRemaining(51L * 3_600_000L))

        // Core log detection for Third-party quota reached
        assertTrue(
            "detects Third-party quota reached",
            GoogleAccountPool.isCoreLogQuotaExhaustedLine("Error: Third-party quota reached. Please switch model"),
        )
        assertEq(
            "extracts Claude hint",
            "Claude",
            GoogleAccountPool.extractModelHintFromLogLine("Error: Third-party quota reached. Please switch model"),
        )

        // Grouped "Claude and GPT models" / "Claude & GPT • 5-Hour" bucket matches Claude model lookup
        val a5 = GoogleAccountPool.upsertToken(state, makeToken("a5@gmail.com", "t5", "r5"), "", now, false)!!
        a5.quotaModels.add(GoogleAccountPool.ModelQuota("Claude & GPT \u2022 5-Hour", "claude", 80, 0L, false))
        assertTrue(
            "grouped Claude & GPT matches Claude Opus 5.5",
            GoogleAccountPool.hasModelAvailable(a5, "Claude Opus 5.5", now),
        )
        val bestGrouped = GoogleAccountPool.selectBestAccountForModel(state, a1.id, "Claude Opus 5.5", now)!!
        assertEq("selectBestAccountForModel picks grouped Claude account", a5.id, bestGrouped.id)

        // Account with all models exhausted (0% + future reset or disabled) is excluded even if not in cooldown
        val exhState = GoogleAccountPool.PoolState()
        val activeAcct = GoogleAccountPool.upsertToken(exhState, makeToken("act@gmail.com", "ta", "ra"), "", now, true)!!
        val allExh = GoogleAccountPool.upsertToken(exhState, makeToken("exh@gmail.com", "te", "re"), "", now, false)!!
        allExh.quotaModels.add(GoogleAccountPool.ModelQuota("Gemini \u2022 Weekly", "gemini", 0, now + 3_600_000L, false))
        allExh.quotaModels.add(GoogleAccountPool.ModelQuota("Claude & GPT \u2022 5-Hour", "claude", 100, 0L, true))
        assertFalse("allExh hasAnyModelAvailable is false", GoogleAccountPool.hasAnyModelAvailable(allExh, now))
        assertEq(
            "selectBestAccountForModel excludes all-exhausted account",
            null,
            GoogleAccountPool.selectBestAccountForModel(exhState, activeAcct.id, "Claude Opus 5.5", now),
        )
    }

    private fun testResolveActiveMetadataTarget() {
        val state = GoogleAccountPool.PoolState()
        val a1 = GoogleAccountPool.AccountEntry().apply {
            id = "acc_1"
            email = "alice@gmail.com"
        }
        val a2 = GoogleAccountPool.AccountEntry().apply {
            id = "acc_2"
            email = "bob@gmail.com"
        }
        val a3 = GoogleAccountPool.AccountEntry().apply {
            id = "acc_3"
            email = ""
        }
        state.accounts.add(a1)
        state.accounts.add(a2)
        state.accounts.add(a3)

        state.activeAccountId = "acc_2"
        assertEq(
            "active match returns active",
            "acc_2",
            GoogleAccountPool.resolveActiveMetadataTarget(state, "BOB@GMAIL.COM")?.id,
        )
        assertEq(
            "non-active email rejected",
            null,
            GoogleAccountPool.resolveActiveMetadataTarget(state, "alice@gmail.com"),
        )
        assertEq(
            "empty email targets active",
            "acc_2",
            GoogleAccountPool.resolveActiveMetadataTarget(state, "")?.id,
        )

        state.activeAccountId = "acc_3"
        assertEq(
            "empty active email with unused email targets active",
            "acc_3",
            GoogleAccountPool.resolveActiveMetadataTarget(state, "carol@gmail.com")?.id,
        )
        assertEq(
            "empty active email with another account email rejected",
            null,
            GoogleAccountPool.resolveActiveMetadataTarget(state, "alice@gmail.com"),
        )
    }

    @Throws(Exception::class)
    private fun testUnifiedAndLegacyTokenStoreResolution() {
        val root = Files.createTempDirectory("agy-tokstore-")
        try {
            val filesDir = root.toFile()
            val geminiDir = File(filesDir, OAuthConstants.TOKEN_DIR)
            assertTrue("mkdir .gemini", geminiDir.mkdirs())

            val unified = File(geminiDir, OAuthConstants.TOKEN_NAME_UNIFIED)
            val legacy = File(geminiDir, OAuthConstants.TOKEN_NAME)
            val session = File(geminiDir, OAuthConstants.TOKEN_NAME_UNIFIED_SESSION)

            assertFalse("empty dir has no token", OAuthTokenStore.hasTokenInFilesDir(filesDir))
            assertEq("defaults to unified path", unified, OAuthTokenStore.resolveTokenFile(filesDir))

            // Null placeholder in unified must not count as a valid token
            Files.write(unified.toPath(), """{"token":null}""".toByteArray(StandardCharsets.UTF_8))
            assertFalse("placeholder unified token is false", OAuthTokenStore.hasTokenInFilesDir(filesDir))

            // Legacy valid token works as fallback when unified is placeholder
            val legacyTok = makeToken("legacy@gmail.com", "acc-l", "ref-l")
            Files.write(legacy.toPath(), legacyTok.toByteArray(StandardCharsets.UTF_8))
            assertTrue("legacy fallback detected", OAuthTokenStore.hasTokenInFilesDir(filesDir))
            assertEq("resolves legacy while unified is null placeholder", legacy, OAuthTokenStore.resolveTokenFile(filesDir))

            // Valid unified token without its companion -unified-session flag is NOT active for the core
            val unifiedTok =
                """{"token":{"access_token": "acc-u","refresh_token": "ref-u"},"unified":true,"id_token_email": "u@gmail.com"}"""
            Files.write(unified.toPath(), unifiedTok.toByteArray(StandardCharsets.UTF_8))
            assertFalse("unified flag absent", OAuthTokenStore.hasUnifiedSessionFlagInFilesDir(filesDir))
            assertEq("legacy stays active while unified flag absent", legacy, OAuthTokenStore.activeTokenFileInFilesDir(filesDir))
            assertTrue("legacy fallback keeps hasToken true", OAuthTokenStore.hasTokenInFilesDir(filesDir))
            Files.deleteIfExists(legacy.toPath())
            assertFalse("unified without session flag hidden by core", OAuthTokenStore.hasTokenInFilesDir(filesDir))
            assertEq("no active token when only unflagged unified exists", null, OAuthTokenStore.activeTokenFileInFilesDir(filesDir))

            // Creating the companion flag makes the unified token active and preferred
            assertTrue("ensureUnifiedSessionFlagInFilesDir succeeds", OAuthTokenStore.ensureUnifiedSessionFlagInFilesDir(filesDir))
            assertTrue("unified session flag exists", session.isFile)
            assertTrue("unified token detected with flag", OAuthTokenStore.hasTokenInFilesDir(filesDir))
            assertEq("prefers unified over legacy with flag", unified, OAuthTokenStore.resolveTokenFile(filesDir))
            assertEq("activeTokenFile returns unified with flag", unified, OAuthTokenStore.activeTokenFileInFilesDir(filesDir))
            Files.write(legacy.toPath(), legacyTok.toByteArray(StandardCharsets.UTF_8))

            // writeUnifiedToken writes both token and session flag atomically
            Files.deleteIfExists(unified.toPath())
            Files.deleteIfExists(session.toPath())
            assertTrue("writeUnifiedTokenInFilesDir succeeds", OAuthTokenStore.writeUnifiedTokenInFilesDir(filesDir, unifiedTok))
            assertTrue("writeUnifiedToken keeps unified file", unified.isFile)
            assertTrue("writeUnifiedToken creates session flag", session.isFile)
            assertTrue("hasToken true after writeUnifiedToken", OAuthTokenStore.hasTokenInFilesDir(filesDir))

            // deleteTokenFilesInFilesDir removes unified, legacy, and unified-session
            Files.write(session.toPath(), ByteArray(0))
            assertTrue("deleteTokenFilesInFilesDir succeeds", OAuthTokenStore.deleteTokenFilesInFilesDir(filesDir))
            assertFalse("unified deleted", unified.exists())
            assertFalse("legacy deleted", legacy.exists())
            assertFalse("session deleted", session.exists())
            assertFalse("hasToken false after delete", OAuthTokenStore.hasTokenInFilesDir(filesDir))
        } finally {
            val cleanup = arrayOf(
                File(root.toFile(), ".gemini/${OAuthConstants.TOKEN_NAME_UNIFIED}"),
                File(root.toFile(), ".gemini/${OAuthConstants.TOKEN_NAME}"),
                File(root.toFile(), ".gemini/${OAuthConstants.TOKEN_NAME_UNIFIED_SESSION}"),
                File(root.toFile(), ".gemini"),
                root.toFile(),
            )
            for (f in cleanup) {
                f.delete()
            }
        }
    }

    private fun testLocalByokResumeAccountSelection() {
        val state = GoogleAccountPool.PoolState()
        val now = 1_796_097_600_000L
        val a1 = GoogleAccountPool.upsertToken(state, makeToken("a1@gmail.com", "t1", "r1"), "", now, true)!!
        val a2 = GoogleAccountPool.upsertToken(state, makeToken("a2@gmail.com", "t2", "r2"), "", now + 1000L, false)!!
        a1.lastUsedAtMs = now + 5000L
        a2.lastUsedAtMs = now + 2000L
        state.activeAccountId = a2.id

        // Entering local BYOK remembers the active account and clears active/pending state
        GoogleAccountPool.markLocalByokEntered(state)
        assertEq("BYOK clears activeAccountId", "", state.activeAccountId)
        assertFalse("BYOK clears pendingAddAccount", state.pendingAddAccount)
        assertEq("BYOK remembers previous account", a2.id, state.previousAccountId)

        // Returning to Google resumes the remembered account without a new OAuth login
        val resumed = GoogleAccountPool.selectRestoreAccount(state, now + 6000L)!!
        assertEq("resumes remembered previous account", a2.id, resumed.id)

        // Without a remembered id, most recently used enabled account is selected
        state.previousAccountId = ""
        val recent = GoogleAccountPool.selectRestoreAccount(state, now + 6000L)!!
        assertEq("falls back to most recently used account", a1.id, recent.id)

        // Disabled most-recent account is skipped
        a1.enabled = false
        val skippedDisabled = GoogleAccountPool.selectRestoreAccount(state, now + 6000L)!!
        assertEq("skips disabled most-recent account", a2.id, skippedDisabled.id)

        // Empty/non-canonical state returns null
        assertEq("empty pool returns null", null, GoogleAccountPool.selectRestoreAccount(GoogleAccountPool.PoolState(), now))
    }

    private fun testSyncDiskTokenSeamlessAndQuotaDedup() {
        val state = GoogleAccountPool.PoolState()
        val t0 = 1_796_097_600_000L
        val tokA1 = makeToken("boot@gmail.com", "a1", "ra1")
        val tokA2 = makeToken("boot@gmail.com", "a2", "ra2")
        val tokB1 = makeToken("switched@gmail.com", "b1", "rb1")

        val acctA = GoogleAccountPool.upsertToken(state, tokA1, "", t0, true)!!
        val acctB = GoogleAccountPool.upsertToken(state, tokB1, "", t0 + 1000L, true)!!
        assertEq("active starts as acctB", acctB.id, state.activeAccountId)

        // 1. Exact same active token on disk -> no-op (changed = false, avoids redundant fsync)
        val noop = GoogleAccountPool.syncDiskTokenIntoPool(state, tokB1, t0 + 2000L, false)
        assertFalse("identical active disk token is no-op", noop.changed)
        assertEq("active stays acctB after no-op", acctB.id, state.activeAccountId)

        // 2. Seamless switch override active: language_server writes boot account's refreshed
        //    token to disk -> updates acctA in vault WITHOUT reverting activeAccountId!
        val seamlessSync = GoogleAccountPool.syncDiskTokenIntoPool(state, tokA2, t0 + 3000L, true)
        assertTrue("seamless boot-account refresh updates vault", seamlessSync.changed)
        assertFalse("seamless boot-account refresh does not flip active", seamlessSync.activeChanged)
        assertEq("activeAccountId stays acctB", acctB.id, state.activeAccountId)
        assertEq("acctA stored token updated", tokA2, GoogleAccountPool.findById(state, acctA.id)!!.tokenJson)

        // 3. Repeating the exact same boot-account token under seamless override is a no-op
        val seamlessRepeat = GoogleAccountPool.syncDiskTokenIntoPool(state, tokA2, t0 + 4000L, true)
        assertFalse("repeated boot-account token under seamless override is no-op", seamlessRepeat.changed)

        // 4. Pending add-account completes and activates newly signed-in account
        val tokC1 = makeToken("third@gmail.com", "c1", "rc1")
        state.pendingAddAccount = true
        state.previousAccountId = acctB.id
        val added = GoogleAccountPool.syncDiskTokenIntoPool(state, tokC1, t0 + 5000L, false)
        assertTrue("pending add completed changed=true", added.changed)
        assertTrue("pending add flag reported", added.completedPendingAdd)
        assertTrue("pending add switched active", added.activeChanged)
        assertFalse("pendingAddAccount cleared", state.pendingAddAccount)
        assertEq("previousAccountId cleared", "", state.previousAccountId)
        assertEq("active is newly added acctC", GoogleAccountPool.makeAccountId("third@gmail.com"), state.activeAccountId)

        // 5. areQuotaModelsEqual deduplicates unchanged 5s auto-refresh snapshots
        val q1 = listOf(
            GoogleAccountPool.ModelQuota("Claude Sonnet 4.6", "claude", 80, t0 + 3600_000L, false),
            GoogleAccountPool.ModelQuota("Gemini 3.1 Pro", "gemini", 100, 0L, false),
        )
        val q1Copy = listOf(
            GoogleAccountPool.ModelQuota("Claude Sonnet 4.6", "claude", 80, t0 + 3600_000L, false),
            GoogleAccountPool.ModelQuota("Gemini 3.1 Pro", "gemini", 100, 0L, false),
        )
        val qChangedPct = listOf(
            GoogleAccountPool.ModelQuota("Claude Sonnet 4.6", "claude", 60, t0 + 3600_000L, false),
            GoogleAccountPool.ModelQuota("Gemini 3.1 Pro", "gemini", 100, 0L, false),
        )
        assertTrue("identical quota snapshots equal", GoogleAccountPool.areQuotaModelsEqual(q1, q1Copy))
        assertFalse("changed percent unequal", GoogleAccountPool.areQuotaModelsEqual(q1, qChangedPct))
        assertFalse("different size unequal", GoogleAccountPool.areQuotaModelsEqual(q1, q1.subList(0, 1)))
    }

    @Test
    fun runSuite() {
        passed = 0
        testTokenValidationAndEmailExtraction()
        testUpsertDeduplicationAndPriority()
        testCooldownAndCandidateSelection()
        testOAuthPromptAndLogDetection()
        testClaudeGuardAndPerModelSelection()
        testResolveActiveMetadataTarget()
        testUnifiedAndLegacyTokenStoreResolution()
        testLocalByokResumeAccountSelection()
        testSyncDiskTokenSeamlessAndQuotaDedup()
        println("GoogleAccountPoolTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            GoogleAccountPoolTest().runSuite()
        }
    }
}
