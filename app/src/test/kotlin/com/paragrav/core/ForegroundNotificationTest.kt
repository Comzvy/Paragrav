package com.paragrav.core

import android.app.NotificationManager
import org.junit.Test

/**
 * Pure-JVM regression tests for [ForegroundNotification] channel migration,
 * non-silent importance configuration, null-safe channel creation, and
 * [CoreServerService.ensureNotificationVisible] lifecycle guards.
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
        return alloc.invoke(unsafe, cls)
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

    @Test
    fun runSuite() {
        passed = 0
        testChannelMigrationAndImportance()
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
