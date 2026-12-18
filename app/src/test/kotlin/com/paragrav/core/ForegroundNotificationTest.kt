package com.paragrav.core

import android.app.Notification
import android.app.NotificationManager
import android.os.Build
import org.junit.Test

/**
 * Pure-JVM regression tests for [ForegroundNotification] channel migration,
 * non-silent importance configuration, `"Paragrav Running"` title/status resolution,
 * null-safe channel creation, and [CoreServerService.ensureNotificationVisible] lifecycle guards.
 */
class ForegroundNotificationTest {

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

    private fun allocateWithoutConstructor(cls: Class<*>): Any {
        val unsafeCls = Class.forName("sun.misc.Unsafe")
        val theUnsafe = unsafeCls.getDeclaredField("theUnsafe")
        theUnsafe.isAccessible = true
        val unsafe = theUnsafe.get(null)
        val alloc = unsafeCls.getMethod("allocateInstance", Class::class.java)
        return alloc.invoke(unsafe, cls)!!
    }

    private fun testChannelMigrationAndImportance() {
        assertEq("foreground notification id", 1001, ForegroundNotification.NOTIFICATION_ID)
        assertEq("migrated channel id", "core_status_channel", ForegroundNotification.CHANNEL_ID)
        assertEq("legacy channel id", "core_channel", ForegroundNotification.LEGACY_CHANNEL_ID)
        assertTrue(
            "channel id changed from legacy silent channel",
            ForegroundNotification.CHANNEL_ID != ForegroundNotification.LEGACY_CHANNEL_ID
        )
        assertEq(
            "channel importance is IMPORTANCE_DEFAULT",
            NotificationManager.IMPORTANCE_DEFAULT,
            ForegroundNotification.CHANNEL_IMPORTANCE
        )
        assertTrue(
            "null service isNotificationPosted returns false safely",
            !ForegroundNotification.isNotificationPosted(null)
        )
        ForegroundNotification.ensureVisible(null)
        passed++

        // ensureChannel(null) must be a safe no-op
        val ensureChannel = ForegroundNotification::class.java.getDeclaredMethod(
            "ensureChannel", NotificationManager::class.java
        )
        ensureChannel.isAccessible = true
        ensureChannel.invoke(null, null)
        passed++
    }

    @Suppress("DEPRECATION")
    private fun testStatusBarVisibilityAndSafeRankingHints() {
        assertTrue(
            "channel importance stays strictly above IMPORTANCE_LOW so hideSilentStatusBar never suppresses icon",
            ForegroundNotification.CHANNEL_IMPORTANCE > NotificationManager.IMPORTANCE_LOW
        )
        assertTrue(
            "channel importance stays strictly above IMPORTANCE_MIN",
            ForegroundNotification.CHANNEL_IMPORTANCE > NotificationManager.IMPORTANCE_MIN
        )

        // Regression guard: Android 16/17 NotificationManagerService enforces NOTIFICATION_MAX_AGE_AT_POST
        // (14 days) and silently rejects notifications whose `when` is backdated (e.g. LOW_RANK_WHEN_MS = 1L)
        // with "Ignored enqueue for old 1 notification" / numTooOld++.
        val hasBackdatedWhenField = ForegroundNotification::class.java.declaredFields.any {
            it.name == "LOW_RANK_WHEN_MS"
        }
        assertTrue(
            "no backdated LOW_RANK_WHEN_MS constant exists to trigger Android 16/17 numTooOld drop",
            !hasBackdatedWhenField
        )

        assertEq(
            "LOW_RANK_SORT_KEY sorts after normal notification sort keys",
            "zzzz_core_status",
            ForegroundNotification.LOW_RANK_SORT_KEY
        )
        assertTrue(
            "LOW_RANK_SORT_KEY sorts lexicographically after typical alert keys",
            ForegroundNotification.LOW_RANK_SORT_KEY > "agent_alert_0001"
        )

        val checkedSdks = intArrayOf(
            Build.VERSION_CODES.N,
            Build.VERSION_CODES.N_MR1,
            Build.VERSION_CODES.O,
            34,
            37
        )
        for (sdk in checkedSdks) {
            val priority = ForegroundNotification.resolveNotificationPriority(sdk)
            assertEq(
                "API $sdk uses PRIORITY_DEFAULT to guarantee status bar icon visibility",
                Notification.PRIORITY_DEFAULT,
                priority
            )
            assertTrue(
                "API $sdk never uses status-bar-suppressing PRIORITY_MIN",
                priority > Notification.PRIORITY_MIN
            )
        }
    }

    private fun testCoreServerEnsureNotificationVisibleGuards() {
        val activeServiceField = CoreServerService::class.java.getDeclaredField("activeService")
        activeServiceField.isAccessible = true
        val destroyedField = CoreServerService::class.java.getDeclaredField("destroyed")
        destroyedField.isAccessible = true
        val stoppingField = CoreServerService::class.java.getDeclaredField("stoppingByUser")
        stoppingField.isAccessible = true

        val prevService = activeServiceField.get(null)
        try {
            activeServiceField.set(null, null)
            CoreServerService.ensureNotificationVisible()
            passed++

            // Allocate CoreServerService with null mainHandler: if guards failed, it would NPE on mainHandler.post
            val fakeSvc = allocateWithoutConstructor(CoreServerService::class.java) as CoreServerService
            activeServiceField.set(null, fakeSvc)

            destroyedField.setBoolean(fakeSvc, true)
            stoppingField.setBoolean(fakeSvc, false)
            CoreServerService.ensureNotificationVisible()
            passed++

            destroyedField.setBoolean(fakeSvc, false)
            stoppingField.setBoolean(fakeSvc, true)
            CoreServerService.ensureNotificationVisible()
            passed++
        } finally {
            activeServiceField.set(null, prevService)
        }
    }

    private fun testParagravRunningTitleAndStatusResolution() {
        assertEq(
            "default running title matches Paragrav Running",
            "Paragrav Running",
            ForegroundNotification.defaultRunningTitle("Paragrav")
        )
        assertEq(
            "dev flavor running title uses app name",
            "Paragrav Dev Running",
            ForegroundNotification.defaultRunningTitle("Paragrav Dev")
        )
        assertEq(
            "trimmed app name builds clean running title",
            "Paragrav Running",
            ForegroundNotification.defaultRunningTitle("  Paragrav  ")
        )
        assertEq(
            "null app name falls back to Paragrav Running",
            "Paragrav Running",
            ForegroundNotification.defaultRunningTitle(null)
        )
        assertEq(
            "blank app name falls back to Paragrav Running",
            "Paragrav Running",
            ForegroundNotification.defaultRunningTitle("   ")
        )

        // normalizeStatus collapses null/blank/running-label to default running state (null override)
        assertEq("null status normalizes to null", null, ForegroundNotification.normalizeStatus(null))
        assertEq("empty status normalizes to null", null, ForegroundNotification.normalizeStatus(""))
        assertEq("blank status normalizes to null", null, ForegroundNotification.normalizeStatus("   "))
        assertEq(
            "exact Paragrav Running status normalizes to default running state",
            null,
            ForegroundNotification.normalizeStatus("Paragrav Running", "Paragrav")
        )
        assertEq(
            "case-insensitive trimmed running status normalizes to default running state",
            null,
            ForegroundNotification.normalizeStatus("  paragrav running  ", "Paragrav")
        )
        assertEq(
            "dev flavor running status normalizes to default running state",
            null,
            ForegroundNotification.normalizeStatus("Paragrav Dev Running", "Paragrav Dev")
        )
        assertEq(
            "non-blank error status is preserved",
            "Core stopped — open app to retry",
            ForegroundNotification.normalizeStatus("  Core stopped — open app to retry  ")
        )

        // Active running state displays "Paragrav Running" prominently in title without duplicating contentText
        val defaultContent = ForegroundNotification.resolveContent(null, "Paragrav")
        assertEq("default title is Paragrav Running", "Paragrav Running", defaultContent.contentTitle)
        assertEq("default contentText is omitted to avoid redundant lines", null, defaultContent.contentText)
        assertEq("default ticker is Paragrav Running", "Paragrav Running", defaultContent.tickerText)

        val blankContent = ForegroundNotification.resolveContent("   ", "Paragrav")
        assertEq("blank status title is Paragrav Running", "Paragrav Running", blankContent.contentTitle)
        assertEq("blank status contentText is null", null, blankContent.contentText)

        val explicitRunning = ForegroundNotification.resolveContent("Paragrav Running", "Paragrav")
        assertEq("explicit running title is Paragrav Running", "Paragrav Running", explicitRunning.contentTitle)
        assertEq("explicit running does not duplicate text", null, explicitRunning.contentText)

        val devRunning = ForegroundNotification.resolveContent(null, "Paragrav Dev")
        assertEq("dev running title is Paragrav Dev Running", "Paragrav Dev Running", devRunning.contentTitle)
        assertEq("dev running contentText is null", null, devRunning.contentText)

        // Error/non-running statuses revert title to app name and display error text in contentText
        val stoppedContent = ForegroundNotification.resolveContent(
            "Core stopped — open app to retry",
            "Paragrav"
        )
        assertEq("stopped title reverts to app name", "Paragrav", stoppedContent.contentTitle)
        assertEq(
            "stopped contentText preserves error detail",
            "Core stopped — open app to retry",
            stoppedContent.contentText
        )
        assertEq(
            "stopped ticker uses error detail",
            "Core stopped — open app to retry",
            stoppedContent.tickerText
        )

        val failedContent = ForegroundNotification.resolveContent(
            "Core failed to start — open app to retry",
            "Paragrav"
        )
        assertEq("failed title reverts to app name", "Paragrav", failedContent.contentTitle)
        assertEq(
            "failed contentText preserves failure detail",
            "Core failed to start — open app to retry",
            failedContent.contentText
        )

        val devStopped = ForegroundNotification.resolveContent(
            "Core stopped — open app to retry",
            "Paragrav Dev"
        )
        assertEq("dev stopped title reverts to dev app name", "Paragrav Dev", devStopped.contentTitle)
        assertEq("dev stopped contentText preserved", "Core stopped — open app to retry", devStopped.contentText)

        // Default currentStatus and cancel() reset behavior
        val statusField = ForegroundNotification::class.java.getDeclaredField("currentStatus")
        statusField.isAccessible = true
        val prevStatus = statusField.get(null)
        try {
            assertEq("default currentStatus starts null (running)", null, prevStatus)
            val initialResolved = ForegroundNotification.resolveCurrentContent()
            assertEq(
                "initial resolved title matches BuildConfig running title",
                ForegroundNotification.defaultRunningTitle(),
                initialResolved.contentTitle
            )
            assertEq("initial resolved contentText is null", null, initialResolved.contentText)

            statusField.set(null, "Core stopped — open app to retry")
            val errorResolved = ForegroundNotification.resolveCurrentContent()
            assertEq("error resolved contentText matches override", "Core stopped — open app to retry", errorResolved.contentText)

            // cancel() with an uninitialized Service safely resets currentStatus back to null
            val fakeSvc = allocateWithoutConstructor(CoreServerService::class.java) as CoreServerService
            ForegroundNotification.cancel(fakeSvc)
            assertEq("cancel resets currentStatus to null", null, statusField.get(null))
            val resetResolved = ForegroundNotification.resolveCurrentContent()
            assertEq(
                "post-cancel resolved title restores running title",
                ForegroundNotification.defaultRunningTitle(),
                resetResolved.contentTitle
            )
            assertEq("post-cancel resolved contentText is null", null, resetResolved.contentText)
        } finally {
            statusField.set(null, prevStatus)
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        testChannelMigrationAndImportance()
        testStatusBarVisibilityAndSafeRankingHints()
        testParagravRunningTitleAndStatusResolution()
        testCoreServerEnsureNotificationVisibleGuards()
        println("ForegroundNotificationTest: $passed assertions passed")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            ForegroundNotificationTest().runSuite()
        }
    }
}
