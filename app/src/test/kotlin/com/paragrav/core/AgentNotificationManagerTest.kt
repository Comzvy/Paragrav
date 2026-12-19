package com.paragrav.core

import android.app.Notification
import android.app.NotificationManager
import android.webkit.JavascriptInterface
import com.paragrav.bridge.AndroidBridge
import com.paragrav.ui.MainActivity
import com.paragrav.ui.launcher.LauncherDarkActivity
import org.junit.Test
import java.lang.reflect.Modifier

/**
 * Pure-JVM unit tests for [AgentNotificationManager] channel isolation,
 * stable per-tag ID hashing, input sanitization bounds, null-context safety,
 * and [AndroidBridge] token-gated notification contracts.
 */
class AgentNotificationManagerTest {

    private var passed = 0

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) {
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

    private fun testChannelConstantsAndIsolation() {
        assertEq("audible channel id", "agent_alerts_channel", AgentNotificationManager.CHANNEL_ID)
        assertEq("silent channel id", "agent_alerts_silent_channel", AgentNotificationManager.SILENT_CHANNEL_ID)
        assertTrue(
            "audible and silent channels differ",
            AgentNotificationManager.CHANNEL_ID != AgentNotificationManager.SILENT_CHANNEL_ID
        )
        assertTrue(
            "distinct from foreground status channel",
            AgentNotificationManager.CHANNEL_ID != ForegroundNotification.CHANNEL_ID
        )
        assertTrue(
            "distinct from legacy foreground channel",
            AgentNotificationManager.CHANNEL_ID != ForegroundNotification.LEGACY_CHANNEL_ID
        )
        assertTrue(
            "silent channel distinct from foreground status channel",
            AgentNotificationManager.SILENT_CHANNEL_ID != ForegroundNotification.CHANNEL_ID
        )

        assertEq(
            "audible channel importance is IMPORTANCE_HIGH",
            NotificationManager.IMPORTANCE_HIGH,
            AgentNotificationManager.CHANNEL_IMPORTANCE
        )
        assertEq(
            "silent channel importance is IMPORTANCE_DEFAULT",
            NotificationManager.IMPORTANCE_DEFAULT,
            AgentNotificationManager.SILENT_CHANNEL_IMPORTANCE
        )

        assertEq(
            "resolveChannelId(false) -> audible",
            AgentNotificationManager.CHANNEL_ID,
            AgentNotificationManager.resolveChannelId(false)
        )
        assertEq(
            "resolveChannelId(true) -> silent",
            AgentNotificationManager.SILENT_CHANNEL_ID,
            AgentNotificationManager.resolveChannelId(true)
        )
    }

    private fun testNotificationIdRangeAndDeterminism() {
        assertTrue(
            "ID range base is well above foreground and gateway IDs",
            AgentNotificationManager.NOTIFICATION_ID_BASE >= 300000
        )
        assertTrue(
            "ID range disjoint from ForegroundNotification.NOTIFICATION_ID",
            ForegroundNotification.NOTIFICATION_ID < AgentNotificationManager.NOTIFICATION_ID_BASE
        )

        val tagA = "agent-finished-93f0e7d0-c9ee-40ac-aa21-fcd0f643c603-5"
        val tagB = "agent-finished-11111111-2222-3333-4444-555555555555-1"
        val tagC = "7conv-action-required"

        val idA1 = AgentNotificationManager.stableNotificationId(tagA)
        val idA2 = AgentNotificationManager.stableNotificationId(tagA)
        val idB = AgentNotificationManager.stableNotificationId(tagB)
        val idC = AgentNotificationManager.stableNotificationId(tagC)
        val idNull = AgentNotificationManager.stableNotificationId(null)
        val idEmpty = AgentNotificationManager.stableNotificationId("")

        assertEq("stableNotificationId deterministic for same tag", idA1, idA2)
        assertEq("null and empty keys hash deterministically to default tag", idNull, idEmpty)
        assertTrue("different conversation tags produce distinct IDs (A vs B)", idA1 != idB)
        assertTrue("different conversation tags produce distinct IDs (A vs C)", idA1 != idC)
        assertTrue("different conversation tags produce distinct IDs (B vs C)", idB != idC)

        val allIds = intArrayOf(idA1, idB, idC, idNull, idEmpty)
        val maxExclusive = AgentNotificationManager.NOTIFICATION_ID_BASE +
            AgentNotificationManager.NOTIFICATION_ID_SPAN
        for (id in allIds) {
            assertTrue("id >= NOTIFICATION_ID_BASE ($id)", id >= AgentNotificationManager.NOTIFICATION_ID_BASE)
            assertTrue("id < base + span ($id)", id < maxExclusive)
        }

        assertTrue(
            "recognizes agy_agent: tag prefix",
            AgentNotificationManager.isAgentNotificationTag("agy_agent:agent-finished-1")
        )
        assertFalse(
            "rejects unrelated gateway tag",
            AgentNotificationManager.isAgentNotificationTag("agy_task")
        )
        assertFalse("rejects null tag", AgentNotificationManager.isAgentNotificationTag(null))
    }

    private fun testSanitizationBoundsAndControlChars() {
        // Title sanitization
        assertEq("null title defaults to Paragrav", "Paragrav", AgentNotificationManager.sanitizeTitle(null))
        assertEq(
            "blank title defaults to Paragrav",
            "Paragrav",
            AgentNotificationManager.sanitizeTitle("   \r\n\t  ")
        )
        assertEq(
            "control chars in title collapsed cleanly",
            "Paragrav Alert",
            AgentNotificationManager.sanitizeTitle("Paragrav\u0000\u0007\n\tAlert")
        )

        val longTitle = "T".repeat(200)
        val clampedTitle = AgentNotificationManager.sanitizeTitle(longTitle)
        assertEq(
            "oversized title clamped to MAX_TITLE_CHARS",
            AgentNotificationManager.MAX_TITLE_CHARS,
            clampedTitle.length
        )

        // Body sanitization
        assertEq("null body becomes empty", "", AgentNotificationManager.sanitizeBody(null))
        assertEq(
            "desktop agent-finished body preserved verbatim",
            "Agent finished: Blender MCP Server Installation",
            AgentNotificationManager.sanitizeBody("Agent finished: Blender MCP Server Installation")
        )
        assertEq(
            "CRLF normalized and unsafe control chars stripped",
            "Line 1\nLine 2 End",
            AgentNotificationManager.sanitizeBody("Line 1\r\nLine 2\u0000\u0007\tEnd")
        )

        val longBody = "B".repeat(700)
        val clampedBody = AgentNotificationManager.sanitizeBody(longBody)
        assertTrue("oversized body clamped to MAX_BODY_CHARS", clampedBody.length <= AgentNotificationManager.MAX_BODY_CHARS)
        assertTrue("oversized body ends with ellipsis", clampedBody.endsWith("..."))

        // Tag sanitization
        assertEq("blank tag falls back to cascadeId", "conv-42", AgentNotificationManager.sanitizeTag("  \n ", "conv-42"))
        assertEq("blank tag and cascadeId fall back to agent", "agent", AgentNotificationManager.sanitizeTag(null, ""))
        assertEq(
            "tag strips spaces and control chars",
            "agent-finished-abc-3",
            AgentNotificationManager.sanitizeTag(" agent-finished-\u0000abc-3 \n", "")
        )

        val longTag = "x".repeat(240)
        assertEq(
            "oversized tag clamped to MAX_TAG_CHARS",
            AgentNotificationManager.MAX_TAG_CHARS,
            AgentNotificationManager.sanitizeTag(longTag, "").length
        )

        // CascadeId sanitization
        val uuid = "93f0e7d0-c9ee-40ac-aa21-fcd0f643c603"
        assertEq("UUID cascadeId accepted", uuid, AgentNotificationManager.sanitizeCascadeId(uuid))
        assertEq("trimmed cascadeId accepted", "conv_123:sub.1", AgentNotificationManager.sanitizeCascadeId("  conv_123:sub.1  "))
        assertEq("null cascadeId -> empty", "", AgentNotificationManager.sanitizeCascadeId(null))
        assertEq("path traversal rejected", "", AgentNotificationManager.sanitizeCascadeId("../secret"))
        assertEq("slash rejected", "", AgentNotificationManager.sanitizeCascadeId("a/b"))
        assertEq("space rejected", "", AgentNotificationManager.sanitizeCascadeId("a b"))
        assertEq("quote/script injection rejected", "", AgentNotificationManager.sanitizeCascadeId("abc\");alert(1)//"))
        assertEq("oversized cascadeId rejected", "", AgentNotificationManager.sanitizeCascadeId("a".repeat(150)))
    }

    private fun testPayloadBuilding() {
        val finished = AgentNotificationManager.buildPayload(
            "agent-finished-93f0e7d0-c9ee-40ac-aa21-fcd0f643c603-14",
            "Paragrav",
            "Agent finished: Blender MCP Server Installation",
            false,
            "93f0e7d0-c9ee-40ac-aa21-fcd0f643c603"
        )
        assertEq("finished title", "Paragrav", finished.title)
        assertEq("finished body", "Agent finished: Blender MCP Server Installation", finished.body)
        assertEq("finished channel", AgentNotificationManager.CHANNEL_ID, finished.channelId)
        assertEq("finished cascadeId", "93f0e7d0-c9ee-40ac-aa21-fcd0f643c603", finished.cascadeId)
        assertEq(
            "finished androidTag",
            "agy_agent:agent-finished-93f0e7d0-c9ee-40ac-aa21-fcd0f643c603-14",
            finished.androidTag
        )
        assertFalse("finished silent=false", finished.silent)

        val silentFinished = AgentNotificationManager.buildPayload(
            "agent-finished-conv-b-2",
            "",
            "Agent finished",
            true,
            "conv-b"
        )
        assertEq("default title when empty", "Paragrav", silentFinished.title)
        assertEq("fallback body", "Agent finished", silentFinished.body)
        assertEq("silent channel selected", AgentNotificationManager.SILENT_CHANNEL_ID, silentFinished.channelId)
        assertTrue("silent=true preserved", silentFinished.silent)
        assertTrue(
            "distinct IDs for stacked conversations",
            finished.notificationId != silentFinished.notificationId
        )

        val actionReq = AgentNotificationManager.buildPayload(
            "5conv-c",
            "Requesting your permission in Terminal:",
            "Command: npm test",
            false,
            "conv-c"
        )
        assertEq("action-required title", "Requesting your permission in Terminal:", actionReq.title)
        assertEq("action-required body", "Command: npm test", actionReq.body)
        assertEq("action-required cascadeId", "conv-c", actionReq.cascadeId)
    }

    private fun testNullContextSafety() {
        assertFalse(
            "hasNotificationPermission(null) returns false",
            AgentNotificationManager.hasNotificationPermission(null)
        )
        assertFalse(
            "show(null, ...) returns false safely",
            AgentNotificationManager.show(null, "t", "Paragrav", "Agent finished", false, "c1")
        )
        AgentNotificationManager.cancel(null, "t")
        AgentNotificationManager.cancel(null, null)
        AgentNotificationManager.cancelByCascadeId(null, "c1")
        AgentNotificationManager.cancelByCascadeId(null, null)
        AgentNotificationManager.ensureChannels(null)
        AgentNotificationManager.ensureChannelsForContext(null)
        passed += 6
    }

    private fun assertBridgeMethod(name: String, returnType: Class<*>, vararg params: Class<*>) {
        val m = AndroidBridge::class.java.getMethod(name, *params)
        assertTrue(
            "AndroidBridge.$name has @JavascriptInterface",
            m.isAnnotationPresent(JavascriptInterface::class.java)
        )
        assertTrue(
            "AndroidBridge.$name returns ${returnType.simpleName}",
            returnType == m.returnType
        )
    }

    private fun assertBridgeMethodAbsent(name: String, vararg params: Class<*>) {
        var found = false
        try {
            AndroidBridge::class.java.getMethod(name, *params)
            found = true
        } catch (_: NoSuchMethodException) {
        }
        assertFalse("ungated AndroidBridge.$name must not exist", found)
    }

    private fun testAndroidBridgeNotificationContracts() {
        assertBridgeMethod("hasNotificationPermission", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertBridgeMethod("requestNotificationPermission", Boolean::class.javaPrimitiveType!!, String::class.java)
        assertBridgeMethod(
            "showAgentNotification",
            Boolean::class.javaPrimitiveType!!,
            String::class.java,
            String::class.java,
            String::class.java,
            String::class.java,
            Boolean::class.javaPrimitiveType!!,
            String::class.java
        )
        assertBridgeMethod("cancelAgentNotification", Void.TYPE, String::class.java, String::class.java)
        assertBridgeMethod("cancelAgentNotificationsForConversation", Void.TYPE, String::class.java, String::class.java)
        assertBridgeMethod("isAppInForeground", Boolean::class.javaPrimitiveType!!, String::class.java)

        // Confirm ungated signatures are absent
        assertBridgeMethodAbsent("hasNotificationPermission")
        assertBridgeMethodAbsent("requestNotificationPermission")
        assertBridgeMethodAbsent(
            "showAgentNotification",
            String::class.java,
            String::class.java,
            String::class.java,
            Boolean::class.javaPrimitiveType!!,
            String::class.java
        )
        assertBridgeMethodAbsent("cancelAgentNotification", String::class.java)
        assertBridgeMethodAbsent("cancelAgentNotificationsForConversation", String::class.java)
        assertBridgeMethodAbsent("isAppInForeground")
    }

    private fun testPrivacyTrampolineAndAntiSpoofing() {
        assertEq(
            "lockscreen visibility is VISIBILITY_PRIVATE",
            Notification.VISIBILITY_PRIVATE,
            AgentNotificationManager.LOCKSCREEN_VISIBILITY
        )
        assertEq(
            "tap target is AgentNotificationTrampolineActivity",
            AgentNotificationTrampolineActivity::class.java,
            AgentNotificationManager.TAP_TARGET_ACTIVITY
        )

        assertEq(
            "resolve prefers live LauncherDarkActivity",
            LauncherDarkActivity::class.java.name,
            AgentNotificationTrampolineActivity.resolveTargetActivityName(
                LauncherDarkActivity::class.java,
                "com.paragrav.ui.launcher.LauncherLightActivity"
            )
        )
        assertEq(
            "resolve falls back to manifest launcher when no live activity",
            "com.paragrav.ui.launcher.LauncherLightActivity",
            AgentNotificationTrampolineActivity.resolveTargetActivityName(
                null,
                "com.paragrav.ui.launcher.LauncherLightActivity"
            )
        )
        assertEq(
            "resolve falls back to MainActivity when neither present",
            MainActivity::class.java.name,
            AgentNotificationTrampolineActivity.resolveTargetActivityName(null, null)
        )

        val uriA = AgentNotificationManager.buildTapUriString("tag-alpha")
        val uriB = AgentNotificationManager.buildTapUriString("tag-beta")
        assertTrue("tap URI uses agy-notif scheme", uriA.startsWith("agy-notif:"))
        assertTrue("distinct tags produce distinct tap URIs", uriA != uriB)

        val token = AgentNotificationManager.getNotificationIntentToken()
        assertTrue("trampoline token is 64-char hex", token.matches(Regex("^[0-9a-f]{64}$")))
        assertTrue("valid trampoline token matches", AgentNotificationManager.matchesNotificationIntentToken(token))
        assertFalse("null trampoline token rejected", AgentNotificationManager.matchesNotificationIntentToken(null))
        assertFalse("empty trampoline token rejected", AgentNotificationManager.matchesNotificationIntentToken(""))
        val forged = (if (token[0] == 'f') "0" else "f") + token.substring(1)
        assertFalse("forged trampoline token rejected", AgentNotificationManager.matchesNotificationIntentToken(forged))

        assertFalse(
            "spoofed intent without token rejected",
            AgentNotificationManager.isVerifiedNotificationIntent(
                null,
                AgentNotificationManager.ACTION_OPEN_AGENT_NOTIFICATION,
                "tag-1",
                "conv-1"
            )
        )
        assertFalse(
            "spoofed intent with wrong token rejected",
            AgentNotificationManager.isVerifiedNotificationIntent(
                "0000000000000000000000000000000000000000000000000000000000000000",
                AgentNotificationManager.ACTION_OPEN_AGENT_NOTIFICATION,
                "tag-1",
                "conv-1"
            )
        )
        assertTrue(
            "verified trampoline intent accepted",
            AgentNotificationManager.isVerifiedNotificationIntent(
                token,
                AgentNotificationManager.ACTION_OPEN_AGENT_NOTIFICATION,
                "tag-1",
                "conv-1"
            )
        )
        assertFalse(
            "verified token with no notification payload ignored",
            AgentNotificationManager.isVerifiedNotificationIntent(token, "android.intent.action.MAIN", "", "")
        )
    }

    private fun testApi33PermissionStrategyAndNoOverride() {
        assertEq(
            "API 33 targetSdk 28 uses OPEN_APP_SETTINGS",
            AgentNotificationManager.PermissionRequestStrategy.OPEN_APP_SETTINGS,
            AgentNotificationManager.resolvePermissionRequestStrategy(33, 28, false)
        )
        assertEq(
            "API 35 targetSdk 28 uses OPEN_APP_SETTINGS",
            AgentNotificationManager.PermissionRequestStrategy.OPEN_APP_SETTINGS,
            AgentNotificationManager.resolvePermissionRequestStrategy(35, 28, false)
        )
        assertEq(
            "API 33 targetSdk 33 uses RUNTIME_PROMPT",
            AgentNotificationManager.PermissionRequestStrategy.RUNTIME_PROMPT,
            AgentNotificationManager.resolvePermissionRequestStrategy(33, 33, false)
        )
        assertEq(
            "already granted returns ALREADY_GRANTED",
            AgentNotificationManager.PermissionRequestStrategy.ALREADY_GRANTED,
            AgentNotificationManager.resolvePermissionRequestStrategy(33, 28, true)
        )
        assertEq(
            "API 31 disabled uses OPEN_APP_SETTINGS",
            AgentNotificationManager.PermissionRequestStrategy.OPEN_APP_SETTINGS,
            AgentNotificationManager.resolvePermissionRequestStrategy(31, 28, false)
        )
        assertEq(
            "API 25 disabled returns UNAVAILABLE",
            AgentNotificationManager.PermissionRequestStrategy.UNAVAILABLE,
            AgentNotificationManager.resolvePermissionRequestStrategy(25, 28, false)
        )

        assertFalse(
            "areNotificationsEnabled=false never overridden on API 33",
            AgentNotificationManager.resolveEffectivePermissionGranted(false, 33, true)
        )
        assertFalse(
            "areNotificationsEnabled=false never overridden on API 28",
            AgentNotificationManager.resolveEffectivePermissionGranted(false, 28, true)
        )
        assertFalse(
            "POST_NOTIFICATIONS denied on API 33 returns false",
            AgentNotificationManager.resolveEffectivePermissionGranted(true, 33, false)
        )
        assertTrue(
            "both enabled and granted on API 33 returns true",
            AgentNotificationManager.resolveEffectivePermissionGranted(true, 33, true)
        )
        assertTrue(
            "enabled on API 32 returns true",
            AgentNotificationManager.resolveEffectivePermissionGranted(true, 32, false)
        )
    }

    private fun testRateLimitingAndActiveCapEviction() {
        AgentNotificationManager.resetRateLimiterForTests()
        try {
            val t0 = 100_000L
            assertTrue("first post for tag-a allowed", AgentNotificationManager.tryAcquirePostSlot("tag-a", t0))
            assertFalse(
                "rapid duplicate for tag-a blocked by cooldown",
                AgentNotificationManager.tryAcquirePostSlot("tag-a", t0 + 500L)
            )
            assertTrue(
                "tag-a allowed again after cooldown",
                AgentNotificationManager.tryAcquirePostSlot("tag-a", t0 + AgentNotificationManager.PER_TAG_COOLDOWN_MS)
            )

            AgentNotificationManager.resetRateLimiterForTests()
            for (i in 0 until AgentNotificationManager.RATE_LIMIT_MAX_PER_WINDOW) {
                assertTrue(
                    "window slot $i allowed",
                    AgentNotificationManager.tryAcquirePostSlot("burst-$i", t0 + i * 10L)
                )
            }
            assertFalse(
                "exceeding sliding window blocked",
                AgentNotificationManager.tryAcquirePostSlot("burst-overflow", t0 + 500L)
            )
            assertTrue(
                "allowed once sliding window expires",
                AgentNotificationManager.tryAcquirePostSlot(
                    "burst-after",
                    t0 + AgentNotificationManager.RATE_LIMIT_WINDOW_MS + 1L
                )
            )
        } finally {
            AgentNotificationManager.resetRateLimiterForTests()
        }

        val active = ArrayList<AgentNotificationManager.ActiveEntry>()
        for (i in 0 until AgentNotificationManager.MAX_ACTIVE_NOTIFICATIONS) {
            val t = "agy_agent:conv-$i"
            active.add(AgentNotificationManager.ActiveEntry(t, 300000 + i, 1000L + i * 100L))
        }
        val sameUpdate = AgentNotificationManager.selectEvictionsForCap(
            active, "agy_agent:conv-5", 300005, AgentNotificationManager.MAX_ACTIVE_NOTIFICATIONS
        )
        assertEq("updating existing active tag evicts 0", 0, sameUpdate.size)

        val newEvict = AgentNotificationManager.selectEvictionsForCap(
            active, "agy_agent:conv-new", 300999, AgentNotificationManager.MAX_ACTIVE_NOTIFICATIONS
        )
        assertEq("inserting at cap evicts 1 oldest", 1, newEvict.size)
        assertEq("oldest entry evicted first", "agy_agent:conv-0", newEvict[0].androidTag)

        active.add(AgentNotificationManager.ActiveEntry("agy_agent:conv-extra", 300500, 500L))
        val multiEvict = AgentNotificationManager.selectEvictionsForCap(
            active, "agy_agent:conv-new2", 300998, AgentNotificationManager.MAX_ACTIVE_NOTIFICATIONS
        )
        assertEq("over-cap evicts 2 oldest", 2, multiEvict.size)
        assertEq("earliest postTimeMs evicted first", "agy_agent:conv-extra", multiEvict[0].androidTag)
        assertEq("second earliest evicted next", "agy_agent:conv-0", multiEvict[1].androidTag)
    }

    private fun testMainActivityPendingTtlAndVolatileFields() {
        val t0 = 50_000L
        assertFalse("fresh pending click not expired", MainActivity.isPendingNotificationExpired(t0, t0, 0))
        assertFalse(
            "within TTL and below max attempts not expired",
            MainActivity.isPendingNotificationExpired(
                t0,
                t0 + MainActivity.PENDING_NOTIFICATION_TTL_MS,
                MainActivity.PENDING_NOTIFICATION_MAX_ATTEMPTS - 1
            )
        )
        assertTrue(
            "exceeding TTL expires pending click",
            MainActivity.isPendingNotificationExpired(t0, t0 + MainActivity.PENDING_NOTIFICATION_TTL_MS + 1L, 0)
        )
        assertTrue(
            "reaching max attempts expires pending click",
            MainActivity.isPendingNotificationExpired(t0, t0 + 100L, MainActivity.PENDING_NOTIFICATION_MAX_ATTEMPTS)
        )
        assertTrue("zero capturedAt expires", MainActivity.isPendingNotificationExpired(0L, t0, 0))

        val hostField = MainActivity::class.java.getDeclaredField("remoteSessionHost")
        assertTrue("MainActivity.remoteSessionHost is volatile", Modifier.isVolatile(hostField.modifiers))
        val showingField = MainActivity::class.java.getDeclaredField("remoteDesktopShowing")
        assertTrue("MainActivity.remoteDesktopShowing is volatile", Modifier.isVolatile(showingField.modifiers))
    }

    private fun testBackgroundOnlyAgentFinishedPolicy() {
        // Agent-finished classifier matches canonical tag and body forms.
        assertTrue(
            "matches canonical agent-finished tag",
            AgentNotificationManager.isAgentFinishedNotification(
                "agent-finished-93f0e7d0-c9ee-40ac-aa21-fcd0f643c603-5",
                "Done"
            )
        )
        assertTrue(
            "matches prefixed android agent-finished tag",
            AgentNotificationManager.isAgentFinishedNotification(
                "agy_agent:agent-finished-conv-1-2",
                ""
            )
        )
        assertTrue(
            "matches exact Agent finished body",
            AgentNotificationManager.isAgentFinishedNotification("custom-tag", "Agent finished")
        )
        assertTrue(
            "matches Agent finished summary body",
            AgentNotificationManager.isAgentFinishedNotification("custom-tag", "Agent finished: Fix bug")
        )
        assertFalse(
            "action-required notification is distinct from agent-finished",
            AgentNotificationManager.isAgentFinishedNotification("5conv-c", "Command: npm test")
        )
        assertFalse(
            "remote-control session notification is distinct from agent-finished",
            AgentNotificationManager.isAgentFinishedNotification("remote-control-session-1", "Connected")
        )

        // Suppression policy: suppress agent-finished ONLY while host is foregrounded.
        assertTrue(
            "agent-finished suppressed while app is foregrounded",
            AgentNotificationManager.shouldSuppressNotification(
                "agent-finished-conv-1-4",
                "Agent finished: task",
                true
            )
        )
        assertFalse(
            "agent-finished delivered while app is backgrounded",
            AgentNotificationManager.shouldSuppressNotification(
                "agent-finished-conv-1-4",
                "Agent finished: task",
                false
            )
        )
        assertFalse(
            "action-required NOT suppressed while app is foregrounded",
            AgentNotificationManager.shouldSuppressNotification(
                "5conv-c",
                "Command: npm test",
                true
            )
        )
        assertFalse(
            "action-required delivered while app is backgrounded",
            AgentNotificationManager.shouldSuppressNotification(
                "5conv-c",
                "Command: npm test",
                false
            )
        )

        // MainActivity pure-JVM foreground visibility gate (including screen off / lockscreen).
        assertTrue(
            "active resumed interactive unlocked local workspace is foreground",
            MainActivity.resolveLocalWorkspaceForeground(
                activityResumed = true,
                isFinishing = false,
                isDestroyed = false,
                remoteDesktopShowing = false,
                screenInteractive = true,
                keyguardLocked = false,
            )
        )
        assertFalse(
            "paused activity is background",
            MainActivity.resolveLocalWorkspaceForeground(
                activityResumed = false,
                isFinishing = false,
                isDestroyed = false,
                remoteDesktopShowing = false,
                screenInteractive = true,
                keyguardLocked = false,
            )
        )
        assertFalse(
            "screen off is background even if activityResumed not yet cleared",
            MainActivity.resolveLocalWorkspaceForeground(
                activityResumed = true,
                isFinishing = false,
                isDestroyed = false,
                remoteDesktopShowing = false,
                screenInteractive = false,
                keyguardLocked = false,
            )
        )
        assertFalse(
            "locked keyguard is background even if screen is interactive",
            MainActivity.resolveLocalWorkspaceForeground(
                activityResumed = true,
                isFinishing = false,
                isDestroyed = false,
                remoteDesktopShowing = false,
                screenInteractive = true,
                keyguardLocked = true,
            )
        )
        assertFalse(
            "remote desktop overlay hides local workspace",
            MainActivity.resolveLocalWorkspaceForeground(
                activityResumed = true,
                isFinishing = false,
                isDestroyed = false,
                remoteDesktopShowing = true,
                screenInteractive = true,
                keyguardLocked = false,
            )
        )
        assertFalse(
            "finishing activity is not foreground",
            MainActivity.resolveLocalWorkspaceForeground(
                activityResumed = true,
                isFinishing = true,
                isDestroyed = false,
                remoteDesktopShowing = false,
                screenInteractive = true,
                keyguardLocked = false,
            )
        )

        // Verify MainActivity.onRemoteDesktopVisibilityChanged updates remoteDesktopShowing
        // and MainActivity.isLocalWorkspaceForeground() symmetrically across dual-WebView
        // transitions (including direct RemoteSessionHost switchToLocal/disconnectDesktop
        // callbacks and failed connectDesktop where visibility never flips true).
        val act = MainActivity()
        val actResumedField = MainActivity::class.java.getDeclaredField("activityResumed").apply { isAccessible = true }
        val showingField = MainActivity::class.java.getDeclaredField("remoteDesktopShowing").apply { isAccessible = true }
        val activeActField = MainActivity::class.java.getDeclaredField("activeActivity").apply { isAccessible = true }
        val resumedActField = MainActivity::class.java.getDeclaredField("resumedActive").apply { isAccessible = true }
        val prevActive = activeActField.get(null)
        val prevResumed = resumedActField.getBoolean(null)
        try {
            actResumedField.setBoolean(act, true)
            showingField.setBoolean(act, false)
            activeActField.set(null, act)
            resumedActField.setBoolean(null, true)

            // Initial local workspace (or after a failed remote connect that never showed remote WebView):
            assertTrue(
                "local workspace starts foreground while resumed and remote overlay not shown",
                MainActivity.isLocalWorkspaceForeground()
            )
            assertFalse("remoteDesktopShowing initially false", showingField.getBoolean(act))

            // RemoteSessionHost.showDesktopWebView() notifies visibility=true:
            act.onRemoteDesktopVisibilityChanged(true)
            assertTrue("remoteDesktopShowing becomes true when remote overlay shows", showingField.getBoolean(act))
            assertFalse(
                "isLocalWorkspaceForeground becomes false while remote overlay is showing",
                MainActivity.isLocalWorkspaceForeground()
            )

            // RemoteSessionHost.switchToLocal() / disconnectDesktop() notifies visibility=false:
            act.onRemoteDesktopVisibilityChanged(false)
            assertFalse("remoteDesktopShowing cleared when returning to local workspace", showingField.getBoolean(act))
            assertTrue(
                "isLocalWorkspaceForeground restored to true after returning to local workspace",
                MainActivity.isLocalWorkspaceForeground()
            )

            // Returning to local workspace while activity is paused stays backgrounded:
            actResumedField.setBoolean(act, false)
            resumedActField.setBoolean(null, false)
            act.onRemoteDesktopVisibilityChanged(false)
            assertFalse(
                "returning to local while paused must remain backgrounded",
                MainActivity.isLocalWorkspaceForeground()
            )
        } finally {
            activeActField.set(null, prevActive)
            resumedActField.setBoolean(null, prevResumed)
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        testChannelConstantsAndIsolation()
        testNotificationIdRangeAndDeterminism()
        testSanitizationBoundsAndControlChars()
        testPayloadBuilding()
        testNullContextSafety()
        testAndroidBridgeNotificationContracts()
        testPrivacyTrampolineAndAntiSpoofing()
        testApi33PermissionStrategyAndNoOverride()
        testRateLimitingAndActiveCapEviction()
        testMainActivityPendingTtlAndVolatileFields()
        testBackgroundOnlyAgentFinishedPolicy()
        println("AgentNotificationManagerTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            AgentNotificationManagerTest().runSuite()
        }
    }
}
