package com.paragrav.ui

import org.junit.Test

/**
 * Dual-path pure-JVM + JUnit 4 unit tests for [KeepScreenOnPrefs] persistence
 * defaults, in-memory cache updates, and unified window-flag resolution
 * (`shouldKeepScreenOn` across Keep Screen On preference, Voice Mode, and
 * Activity resume/pause lifecycle).
 */
class KeepScreenOnPrefsTest {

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

    private fun testDefaultsAndCache() {
        assertEq("shared prefs name matches agy_prefs", "agy_prefs", KeepScreenOnPrefs.PREFS)
        assertEq("pref key matches keep_screen_on", "keep_screen_on", KeepScreenOnPrefs.KEY_KEEP_SCREEN_ON)

        KeepScreenOnPrefs.resetCacheForTests()
        assertFalse("defaults disabled when context is null", KeepScreenOnPrefs.isEnabled(null))

        KeepScreenOnPrefs.setEnabled(null, true)
        assertTrue("setEnabled(true) updates cache immediately", KeepScreenOnPrefs.isEnabled(null))

        KeepScreenOnPrefs.setEnabled(null, false)
        assertFalse("setEnabled(false) clears cache immediately", KeepScreenOnPrefs.isEnabled(null))

        KeepScreenOnPrefs.setEnabled(null, true)
        KeepScreenOnPrefs.resetCacheForTests()
        assertFalse("resetCacheForTests returns to false default without prefs", KeepScreenOnPrefs.isEnabled(null))
    }

    private fun testShouldKeepScreenOnTruthTable() {
        // Resumed activity
        assertFalse(
            "resumed + pref off + voice off -> false",
            KeepScreenOnPrefs.shouldKeepScreenOn(prefEnabled = false, voiceModeActive = false, activityResumed = true),
        )
        assertTrue(
            "resumed + pref on + voice off -> true",
            KeepScreenOnPrefs.shouldKeepScreenOn(prefEnabled = true, voiceModeActive = false, activityResumed = true),
        )
        assertTrue(
            "resumed + pref off + voice on -> true",
            KeepScreenOnPrefs.shouldKeepScreenOn(prefEnabled = false, voiceModeActive = true, activityResumed = true),
        )
        assertTrue(
            "resumed + pref on + voice on -> true",
            KeepScreenOnPrefs.shouldKeepScreenOn(prefEnabled = true, voiceModeActive = true, activityResumed = true),
        )

        // Paused/backgrounded activity always clears FLAG_KEEP_SCREEN_ON
        assertFalse(
            "paused + pref off + voice off -> false",
            KeepScreenOnPrefs.shouldKeepScreenOn(prefEnabled = false, voiceModeActive = false, activityResumed = false),
        )
        assertFalse(
            "paused + pref on + voice off -> false",
            KeepScreenOnPrefs.shouldKeepScreenOn(prefEnabled = true, voiceModeActive = false, activityResumed = false),
        )
        assertFalse(
            "paused + pref off + voice on -> false",
            KeepScreenOnPrefs.shouldKeepScreenOn(prefEnabled = false, voiceModeActive = true, activityResumed = false),
        )
        assertFalse(
            "paused + pref on + voice on -> false",
            KeepScreenOnPrefs.shouldKeepScreenOn(prefEnabled = true, voiceModeActive = true, activityResumed = false),
        )
    }

    @Test
    fun runSuite() {
        passed = 0
        testDefaultsAndCache()
        testShouldKeepScreenOnTruthTable()
        println("KeepScreenOnPrefsTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            KeepScreenOnPrefsTest().runSuite()
        }
    }
}
